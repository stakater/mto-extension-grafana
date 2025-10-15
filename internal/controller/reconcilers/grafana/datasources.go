package grafana

import (
	"context"
	"encoding/json"
	"fmt"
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

const (
	datasourceTypeLoki     = "loki"
	secureJsonHeaderPrefix = "httpHeaderValue"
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
	if err = getApiClient(ctx, r.client, cr, &r.apiClient); err != nil {
		return metav1.ConditionFalse, err
	}

	datasources, err := r.getSynchronizedDatasources(ctx, cr)
	if err != nil || len(datasources) == 0 {
		log.V(1).Info("No valid datasources found")
		return metav1.ConditionTrue, nil
	}
	vars.Datasources = map[string]string{}
	for _, source := range datasources {
		vars.Datasources[source.Spec.Datasource.Type] = source.Spec.Datasource.UID
	}

	for _, org := range vars.Organisations {
		for _, source := range datasources {
			datasource, err := r.buildDatasourceModel(ctx, source)
			if err != nil {
				log.Error(err, "failed to build datasource model from GrafanaDatasource resource", "resource", source.Name)
				return metav1.ConditionFalse, err
			}

			err = r.changeTenant(org, datasource, source)
			if err != nil {
				log.Error(err, "failed to update datasource for tenant", "tenant", org.Name, "resource", source.Name)
				return metav1.ConditionFalse, err
			}

			_, err = r.apiClient.UpdateDatasource(ctx, datasource.UID, datasource)
			if err != nil {
				log.Error(err, "failed to sync datasource in Grafana", "tenant", org.Name)
				return metav1.ConditionFalse, err
			}
		}
	}

	return metav1.ConditionTrue, nil
}

func (r *DatasourcesReconciler) getSynchronizedDatasources(ctx context.Context, cr *extv1alpha1.Grafana) ([]*grafanav1beta1.GrafanaDatasource, error) {
	log := logf.FromContext(ctx).WithName("getSynchronizedDatasources")
	var err error

	datasourceList := &grafanav1beta1.GrafanaDatasourceList{}
	opts := []client.ListOption{
		client.InNamespace(cr.Spec.Server.Namespace),
	}
	err = r.client.List(context.TODO(), datasourceList, opts...)
	if err != nil || len(datasourceList.Items) == 0 {
		return nil, err
	}

	datasources := []*grafanav1beta1.GrafanaDatasource{}
	for _, ds := range datasourceList.Items {
		if !ds.Spec.AllowCrossNamespaceImport {
			log.V(1).Info("skipping datasource without AllowCrossNamespaceImport=true", "resource", ds.Name)
			continue
		}
		cond := false
		for _, condition := range ds.Status.Conditions {
			if condition.Type != "DatasourceSynchronized" || condition.Status != metav1.ConditionTrue {
				log.V(1).Info("skipping datasource that is not synchronized", "resource", ds.Name)
				continue
			}
			cond = true
		}
		if !cond {
			log.V(1).Info("skipping datasource without status conditions", "resource", ds.Name)
			continue
		}
		datasources = append(datasources, &ds)
	}
	return datasources, nil
}

func (r *DatasourcesReconciler) buildDatasourceModel(ctx context.Context, cr *grafanav1beta1.GrafanaDatasource) (*api.GrafanaDataSource, error) {
	log := logf.FromContext(ctx).WithName("buildDatasourceModel")
	// Overwrite OrgID to ensure the field is useless
	//cr.Spec.Datasource.OrgID = nil

	initialBytes, err := json.Marshal(cr.Spec.Datasource)
	if err != nil {
		e := fmt.Errorf("encoding existing datasource model as json: %w", err)
		log.Error(e, "failed to encode existing datasource model as json", "resource", cr.Name)
		return nil, e
	}

	jsonRoot, err := ajson.Unmarshal(initialBytes)
	if err != nil {
		e := fmt.Errorf("parsing marshaled json as abstract json: %w", err)
		log.Error(e, "failed to parse marshaled json as abstract json", "resource", cr.Name)
		return nil, e
	}

	if err := jsonRoot.AppendObject("uid", ajson.StringNode("", cr.CustomUIDOrUID())); err != nil {
		e := fmt.Errorf("overriding uid: %w", err)
		log.Error(e, "failed to override uid", "resource", cr.Name)
		return nil, e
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
	if jsonRoot.HasKey("status") {
		status, err := jsonRoot.GetKey("status")
		if err != nil {
			e := fmt.Errorf("getting status field: %w", err)
			log.Error(e, "failed to get status field", "resource", cr.Name)
			return nil, e
		}
		if err = status.Delete(); err != nil {
			log.Error(err, "failed to delete status field", "resource", cr.Name)
		}
	}

	newBytes, err := ajson.Marshal(jsonRoot)
	if err != nil {
		e := fmt.Errorf("encoding expanded datasource model as json: %w", err)
		log.Error(e, "failed to encode expanded datasource model as json", "resource", cr.Name)
		return nil, e
	}

	// TODO models.DataSource has SecureJsonData field now, verify if below is still true
	// We use UpdateDataSourceCommand here because models.DataSource lacks the SecureJsonData field
	//var res models.UpdateDataSourceCommand
	//var res models.DataSource
	var res api.GrafanaDataSource
	if err = json.Unmarshal(newBytes, &res); err != nil {
		e := fmt.Errorf("deserializing expanded datasource model from json: %w", err)
		log.Error(e, "failed to deserialize expanded datasource model from json", "resource", cr.Name)
		return nil, e
	}

	// TODO Remove hashing along with the Status.Hash field
	//hash := sha256.New()
	//hash.Write(newBytes)

	return &res, nil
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

func (r *DatasourcesReconciler) changeTenant(org *extv1alpha1.TenantOrg, datasource *api.GrafanaDataSource, source *grafanav1beta1.GrafanaDatasource) error {
	log := logf.FromContext(context.TODO()).WithName("Datasources")

	datasource.OrgID = org.OrgID64
	datasource.UID = fmt.Sprintf("%s-%s", source.Spec.Datasource.UID, org.Name)
	headerId, err := r.getTenantHeader(datasource)
	if err != nil {
		log.Error(err, "failed to get tenant header from datasource", "resource", source.Name)
		return err
	}
	datasource.SecureJsonData[secureJsonHeaderPrefix+strconv.Itoa(headerId)] = org.Name
	if datasource.Type == datasourceTypeLoki {
		url := datasource.URL
		url = filepath.Dir(filepath.Dir(url)) + "/" + org.Name + "/"
		datasource.URL = url
	}
	return nil
}
