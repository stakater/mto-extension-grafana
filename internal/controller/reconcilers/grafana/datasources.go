package grafana

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spyzhov/ajson"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type DatasourcesReconciler struct {
	client    client.Client
	apiClient api.Client
}

func NewDatasourcesReconciler(client client.Client) reconcilers.OperatorReconciler {
	return &DatasourcesReconciler{
		client: client,
	}
}

func (r *DatasourcesReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("Datasources")

	var err error
	if err = getApiClient(r.client, cr, &r.apiClient); err != nil {
		return metav1.ConditionFalse, err
	}

	datasourceList := &grafanav1beta1.GrafanaDatasourceList{}
	opts := []client.ListOption{
		client.InNamespace(cr.Spec.Server.Namespace),
		//client.MatchingLabels{"meta.name": cr.Spec.Server.Name},
		//client.MatchingFields{"status.phase": "Running"},
	}
	err = r.client.List(context.TODO(), datasourceList, opts...)
	if err != nil || len(datasourceList.Items) == 0 {
		return metav1.ConditionFalse, err
	}

	tenantOrg, err := r.getTenantsAndOrgs()
	if err != nil {
		return metav1.ConditionFalse, err
	}

	datasources := []*grafanav1beta1.GrafanaDatasource{}
	for i := range datasourceList.Items {
		if !datasourceList.Items[i].Spec.AllowCrossNamespaceImport {
			log.V(1).Info("skipping datasource without AllowCrossNamespaceImport=true", "resource", datasourceList.Items[i].Name)
			continue
		}
		datasources = append(datasources, &datasourceList.Items[i])
	}

	for tenantName, id := range tenantOrg {
		orgId := int64(id)
		for _, source := range datasources {
			datasource, err := r.buildDatasourceModel(ctx, source)
			if err != nil {
				log.Error(err, "failed to build datasource model from GrafanaDatasource resource", "resource", source.Name)
				return metav1.ConditionFalse, err
			}

			datasource.OrgID = orgId
			datasource.UID = fmt.Sprintf("%s-%s", source.Spec.Datasource.UID, tenantName)
			headerId, err := r.getTenantHeader(datasource)
			if err != nil {
				log.Error(err, "failed to get tenant header from datasource", "resource", source.Name)
				return metav1.ConditionFalse, err
			}
			datasource.SecureJsonData["httpHeaderValue"+strconv.Itoa(headerId)] = tenantName
			if datasource.Type == "loki" {
				url := datasource.URL
				url = filepath.Dir(filepath.Dir(url)) + "/" + tenantName + "/"
				datasource.URL = url
			}

			err = r.apiClient.UpdateDatasource(datasource.UID, datasource)
			if err != nil {
				log.Error(err, "failed to sync datasource in Grafana", "tenant", tenantName)
				return metav1.ConditionFalse, err
			}
		}
	}

	return metav1.ConditionTrue, nil
}

func (r *DatasourcesReconciler) buildDatasourceModel(ctx context.Context, cr *grafanav1beta1.GrafanaDatasource) (*api.GrafanaDataSource, error) {
	log := logf.FromContext(ctx).WithName("buildDatasourceModel")
	// Overwrite OrgID to ensure the field is useless
	//cr.Spec.Datasource.OrgID = nil

	initialBytes, err := json.Marshal(cr.Spec.Datasource)
	if err != nil {
		return nil, fmt.Errorf("encoding existing datasource model as json: %w", err)
	}

	jsonRoot, err := ajson.Unmarshal(initialBytes)
	if err != nil {
		return nil, fmt.Errorf("parsing marshaled json as abstract json: %w", err)
	}

	if err := jsonRoot.AppendObject("uid", ajson.StringNode("", cr.CustomUIDOrUID())); err != nil {
		return nil, fmt.Errorf("overriding uid: %w", err)
	}

	for _, override := range cr.Spec.ValuesFrom {
		val, key, err := getReferencedValue(ctx, r.client, cr, override.ValueFrom)
		if err != nil {
			return nil, fmt.Errorf("getting referenced value: %w", err)
		}

		nodes, err := jsonRoot.JSONPath("$." + override.TargetPath)
		if err != nil {
			return nil, fmt.Errorf("getting nodes to override: %w", err)
		}

		for _, n := range nodes {
			currentValue, err := n.GetString()
			if err != nil {
				return nil, fmt.Errorf("cannot replace non string field: %w", err)
			}

			substitution := strings.ReplaceAll(currentValue, fmt.Sprintf("${%v}", key), val)
			substitution = strings.ReplaceAll(substitution, fmt.Sprintf("$%v", key), val)
			log.V(1).Info("overriding value", "key", override.TargetPath, "value", val)

			if err := n.SetString(substitution); err != nil {
				return nil, fmt.Errorf("setting new value for field: %w", err)
			}
		}
	}

	// Remove status field if exists
	// as it is not part of the models.DataSource
	// and will cause deserialization to fail
	status, err := jsonRoot.GetKey("status")
	if err != nil {
		return nil, fmt.Errorf("getting status field: %w", err)
	}
	status.Delete()

	newBytes, err := ajson.Marshal(jsonRoot)
	if err != nil {
		return nil, fmt.Errorf("encoding expanded datasource model as json: %w", err)
	}

	// TODO models.DataSource has SecureJsonData field now, verify if below is still true
	// We use UpdateDataSourceCommand here because models.DataSource lacks the SecureJsonData field
	//var res models.UpdateDataSourceCommand
	//var res models.DataSource
	var res api.GrafanaDataSource
	if err = json.Unmarshal(newBytes, &res); err != nil {
		return nil, fmt.Errorf("deserializing expanded datasource model from json: %w", err)
	}

	// TODO Remove hashing along with the Status.Hash field
	//hash := sha256.New()
	//hash.Write(newBytes)

	return &res, nil
}

func (r *DatasourcesReconciler) getTenantsAndOrgs() (map[string]int, error) {
	log := logf.FromContext(context.TODO()).WithName("getTenantsAndOrgs")
	mtoList, err := getTenants(r.client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
	}

	orgs, err := r.apiClient.GetAllOrganizations()
	if err != nil {
		log.Error(err, "failed to get organizations from Grafana")
		return nil, err
	}
	noOfTenants := len(mtoList.Items)
	noOfOrgs := len(*orgs)

	m := math.Max(float64(noOfTenants), float64(noOfOrgs))
	if m == 0 {
		log.Info("No Tenants and Organizations found")
		return nil, nil
	}

	// We do it this way, so tenants without orgs and orgs without tenants are also included
	// If an org has 0 as value, it means it is shall be created (should not happen)
	// If an org has -n as value, it means it is should be deleted (n = org id)
	mappedOrg := make(map[string]int)
	for _, tenant := range mtoList.Items {
		mappedOrg[tenant.Name] = 0
	}
	for _, org := range *orgs {
		// The default org (Main org.) has Id 1, skip it
		if org.Id == 1 {
			continue
		}
		val, err := mappedOrg[org.Name]
		if err == false || val == 0 {
			mappedOrg[org.Name] = org.Id
			continue
		}
		mappedOrg[org.Name] = -org.Id
	}
	return mappedOrg, nil
}

func (r *DatasourcesReconciler) getTenantHeader(datasource *api.GrafanaDataSource) (int, error) {
	for k, v := range datasource.JsonData.MustMap() {
		if strings.HasPrefix(k, "httpHeaderName") && v == "X-Scope-OrgID" {
			headerId := strings.TrimPrefix(k, "httpHeaderName")
			return strconv.Atoi(headerId)
		}
	}
	return 0, fmt.Errorf("tenant header not found")
}
