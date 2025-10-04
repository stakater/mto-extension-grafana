package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/grafana/grafana-openapi-client-go/client/folders"
	"github.com/grafana/grafana-openapi-client-go/models"
	"github.com/spyzhov/ajson"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"github.com/grafana/grafana-openapi-client-go/client/dashboards"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type DashboardsReconciler struct {
	client    client.Client
	apiClient api.Client
}

func NewDashboardsReconciler(client client.Client) reconcilers.OperatorReconciler {
	return &DashboardsReconciler{
		client: client,
	}
}

func (r *DashboardsReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("Dashboards")

	var err error
	if err = getApiClient(ctx, r.client, cr, &r.apiClient); err != nil {
		return metav1.ConditionFalse, err
	}

	dashboards, err := r.getSynchronizedDashboards(ctx, cr)
	if err != nil || len(dashboards) == 0 {
		log.V(1).Info("No valid datasources found")
		return metav1.ConditionTrue, nil
	}
	vars.Dashboards = map[string]string{}
	for _, source := range dashboards {
		vars.Dashboards[source.GetObjectMeta().GetName()] = source.Spec.CustomUID
	}

	permissions := api.GrafanaPermissionRequest{
		Items: []*api.GrafanaPermission{
			{
				Role:       extv1alpha1.GrafanaViewer,
				Permission: extv1alpha1.GrafanaPermissionTypeViewer,
			},
			{
				Role:       extv1alpha1.GrafanaEditor,
				Permission: extv1alpha1.GrafanaPermissionTypeViewer,
			},
		},
	}

	log.Info("vars", "vars", vars)
	folders := []string{}
	for _, org := range vars.Organisations {
		for _, source := range dashboards {
			folderUID, err := getFolderUID(ctx, r.client, source)
			if err != nil {
				return metav1.ConditionFalse, err
			}

			log.Info("build model", "resource", source.Name, "folderUID", folderUID)
			req, err := r.buildDashboardModel(ctx, source, vars, folderUID, org)
			if err != nil {
				log.Error(err, "failed to build dashboard model from GrafanaDashboard resource", "resource", source.Name)
				return metav1.ConditionFalse, err
			}
			if req == nil {
				log.Info("dashboard already exists, skipping", "resource", source.Name, "folderUID", folderUID)
				continue
				//return metav1.ConditionFalse, fmt.Errorf("dashboard payload is nil. %+v", req)
			}

			folders = append(folders, folderUID)

			log.Info("sync dashboard in Grafana", "tenant", org.Name, "resource", source.Name)
			payload, err := r.apiClient.CreateUpdateDashboards(ctx, req)
			if err != nil {
				log.Error(err, "failed to sync dashboard in Grafana", "tenant", org.Name)
				return metav1.ConditionFalse, err
			}
			if payload.Status != "success" {
				e := fmt.Errorf("error creating dashboard, status was %v", payload.Status)
				log.Error(e, "failed to sync dashboard in Grafana", "tenant", org.Name)
				return metav1.ConditionFalse, e
			}
		}
	}

	for _, folderUID := range folders {
		_, err = r.apiClient.UpdateFolderPermissions(ctx, folderUID, &permissions)
		if err != nil {
			log.Error(err, "failed to update folder permissions", "folderUID", folderUID)
		}
	}
	return metav1.ConditionTrue, nil
}

func (r *DashboardsReconciler) getSynchronizedDashboards(ctx context.Context, cr *extv1alpha1.Grafana) ([]*grafanav1beta1.GrafanaDashboard, error) {
	log := logf.FromContext(ctx).WithName("getSynchronizedDashboards")
	var err error

	dashboardList := &grafanav1beta1.GrafanaDashboardList{}
	opts := []client.ListOption{
		client.InNamespace(cr.Spec.Server.Namespace),
	}
	err = r.client.List(context.TODO(), dashboardList, opts...)
	if err != nil || len(dashboardList.Items) == 0 {
		return nil, err
	}

	dashboards := []*grafanav1beta1.GrafanaDashboard{}
	for _, ds := range dashboardList.Items {
		if !ds.Spec.AllowCrossNamespaceImport {
			log.V(1).Info("skipping dashboard without AllowCrossNamespaceImport=true", "resource", ds.Name)
			continue
		}
		cond := false
		for _, condition := range ds.Status.Conditions {
			if condition.Type != "DashboardSynchronized" || condition.Status != metav1.ConditionTrue {
				log.V(1).Info("skipping dashboard that is not synchronized", "resource", ds.Name)
				continue
			}
			cond = true
		}
		log.V(1).Info("dashboard cond", "cond", cond, "resource", ds.Name, "status", ds.Status)
		//if !cond {
		//	log.V(1).Info("skipping dashboard without status conditions", "resource", ds.Name, "status", ds.Status)
		//	continue
		//}
		dashboards = append(dashboards, &ds)
	}
	return dashboards, nil
}

func (r *DashboardsReconciler) buildDashboardModel(ctx context.Context, cr *grafanav1beta1.GrafanaDashboard, vars *extv1alpha1.OperatorReconcileVars, folderUID string, org *extv1alpha1.TenantOrg) (*api.GrafanaDashboardRequest, error) {
	log := logf.FromContext(ctx).WithName("buildDatasourceModel")

	/*
		initialBytes, err := json.Marshal(cr.Spec.JSON)
		if err != nil {
			e := fmt.Errorf("encoding existing datasource model as json: %w", err)
			log.Error(e, "failed to encode existing datasource model as json", "resource", cr.Name)
			return nil, e
		}
		log.V(1).Info("json.Marshal", "bytes1", []byte(cr.Spec.JSON), "bytes2", initialBytes)
	*/

	//jsonRoot, err := ajson.Unmarshal(initialBytes)
	jsonRoot, err := ajson.Unmarshal([]byte(cr.Spec.JSON))
	if err != nil {
		e := fmt.Errorf("parsing marshaled json as abstract json: %w", err)
		log.Error(e, "failed to parse marshaled json as abstract json", "resource", cr.Name)
		return nil, e
	}

	log.Info("update model for tenant", "org", org, "resource", cr.Name, "folderUID", folderUID)
	err = r.changeTenant(jsonRoot, cr, vars)
	if err != nil {
		log.Error(err, "failed to update dashboard for tenant", "tenant", org.Name, "resource", cr.Name)
		return nil, err
	}

	var (
		uid       string
		remoteUID string
		title     string
	)
	if jsonRoot.HasKey("uid") {
		uid = jsonRoot.MustKey("uid").MustString()
		remoteUID = uid
	}
	if jsonRoot.HasKey("title") {
		title = jsonRoot.MustKey("title").MustString()
	}

	if cr.Spec.CustomUID == "" {
		log.V(1).Info(".spec.uid empty, verifying uid has not changed using search")

		remoteUID, err = r.Exists(ctx, uid, title, folderUID)
		if err != nil {
			return nil, err
		}
	}

	dashWithMeta, err := r.apiClient.GetDashboard(ctx, remoteUID)
	if err != nil {
		var notFound *dashboards.GetDashboardByUIDNotFound
		if !errors.As(err, &notFound) {
			return nil, err
		}
	}

	log.Info("checking if dashboard exists", "uid", uid, "remoteUID", remoteUID, "title", title, "folderUID", folderUID, "dashWithMeta", dashWithMeta)
	exists := dashWithMeta != nil
	if exists && (remoteUID != uid || dashWithMeta.Meta.FolderUID != folderUID) {
		// If there's already a dashboard with the same title in the same folder, grafana preserves that dashboard's uid, so we should remove it first
		log.Info(
			"found dashboard with the same title (in the same folder) but different uid, "+
				"removing the dashboard before recreating it with a new uid",
			"remoteUID", remoteUID,
			"uid", uid,
			"title", title,
			"folderUID", folderUID,
		)

		_, err := r.apiClient.DeleteDashboard(ctx, uid)
		if err != nil {
			var notFound *dashboards.DeleteDashboardByUIDNotFound
			if !errors.As(err, &notFound) {
				return nil, err
			}
		}

		exists = false
	}

	log.Info("checking exists flag", "exists", exists)
	// Some check here if dashboard has changed or not
	if exists {
		log.Info("dashboard already exists, skipping", "resource", cr.Name, "remoteUID", remoteUID, "uid", uid, "folderUID", folderUID, "dashWithMeta", dashWithMeta)
		return nil, nil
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
		e := fmt.Errorf("encoding expanded dashboard model as json: %w", err)
		log.Error(e, "failed to encode expanded dashboard model as json", "resource", cr.Name)
		return nil, e
	}

	res := &api.GrafanaDashboardRequest{}
	if err = json.Unmarshal(newBytes, res.Dashboard); err != nil {
		e := fmt.Errorf("deserializing expanded dashboard model from json: %w", err)
		log.Error(e, "failed to deserialize expanded dashboard model from json", "resource", cr.Name)
		return nil, e
	}

	res.Message = "Synced by Grafana Extension Operator"
	res.FolderUID = folderUID
	res.Overwrite = true
	res.OrgID = org.OrgID64

	return res, nil
}

func (r *DashboardsReconciler) changeTenant(jsonRoot *ajson.Node, source *grafanav1beta1.GrafanaDashboard, vars *extv1alpha1.OperatorReconcileVars) error {
	log := logf.FromContext(context.TODO()).WithName("changeTenant")

	if jsonRoot.HasKey("panels") {
		nodes, err := jsonRoot.JSONPath("$.panels[*]")
		if err != nil {
			e := fmt.Errorf("getting panels from json: %w", err)
			log.Error(e, "failed to get panels from json", "resource", source.Name)
			return e
		}
		for _, n := range nodes {
			typeObj, err := n.GetKey("type")
			if err != nil {
				e := fmt.Errorf("getting type from panel: %w", err)
				log.Error(e, "failed to get type from panel", "resource", source.Name)
				return e
			}
			typeStr, err := typeObj.GetString()
			if err != nil {
				e := fmt.Errorf("getting type string from panel: %w", err)
				log.Error(e, "failed to get type string from panel", "resource", source.Name)
				return e
			}

			if _, ok := vars.Datasources[typeStr]; !ok {
				log.Info("could not find datasource of type "+typeStr, "resource", source.Name)
				continue
			}

			if n.HasKey("datasource") {
				ds, err := n.GetKey("datasource")
				if err != nil {
					e := fmt.Errorf("getting datasource from panel: %w", err)
					log.Error(e, "failed to get datasource from panel", "resource", source.Name)
					return e
				}
				datasource := map[string]*ajson.Node{
					"type": ajson.StringNode("", typeStr),
					"uid":  ajson.StringNode("", vars.Datasources[typeStr]),
				}
				if err := ds.SetObject(datasource); err != nil {
					log.Error(err, "failed to set datasource", "resource", source.Name)
					return err
				}
			}
		}
	}

	return nil
}

func (r *DashboardsReconciler) Exists(ctx context.Context, uid string, title string, folderUID string) (string, error) {
	page := 1
	limit := 1000
	for {
		params := api.NewGrafanaSearchParams().
			WithType(api.GrafanaSearchTypeDashboard).
			WithLimit(limit).
			WithPage(page)

		hits, err := r.apiClient.Search(ctx, params)
		if err != nil {
			return "", err
		}

		for _, hit := range hits {
			if hit.UID == uid || (hit.Title == title && hit.FolderUID == folderUID) {
				return hit.UID, err
			}
		}

		if len(hits) < limit {
			break
		}

		page++
	}

	return "", nil
}

func (r *DashboardsReconciler) GetOrCreateFolder(ctx context.Context, cr *grafanav1beta1.GrafanaDashboard) (string, error) {
	title := cr.Namespace
	if cr.Spec.FolderTitle != "" {
		title = cr.Spec.FolderTitle
	}

	exists, folderUID, err := r.GetFolderUID(ctx, title)
	if err != nil {
		return "", err
	}

	if exists {
		return folderUID, nil
	}

	// Folder wasn't found, let's create it
	body := &models.CreateFolderCommand{
		Title: title,
	}

	resp, err := r.apiClient.CreateFolder(ctx, body)
	if err != nil {
		return "", err
	}

	if resp == nil {
		return "", fmt.Errorf("invalid payload returned")
	}

	return resp.UID, nil
}

func (r *DashboardsReconciler) GetFolderUID(ctx context.Context, title string) (bool, string, error) {
	// Pre-existing folder that is not returned in Folder API
	if strings.EqualFold(title, "General") {
		return true, "", nil
	}

	page := 1

	limit := 1000
	for {
		params := api.NewGrafanaSearchParams().
			WithType(api.GrafanaSearchTypeFolder).
			WithLimit(limit).
			WithPage(page)

		folders, err := r.apiClient.Search(ctx, params)
		if err != nil {
			return false, "", err
		}

		for _, remoteFolder := range folders {
			if strings.EqualFold(remoteFolder.Title, title) {
				return true, remoteFolder.UID, nil
			}
		}

		if len(folders) < limit {
			break
		}

		page++
	}

	return false, "", nil
}

func (r *DashboardsReconciler) DeleteFolderIfEmpty(ctx context.Context, folderUID string) error {
	params := api.NewGrafanaSearchParams().WithFolderUIDs(folderUID)

	results, err := r.apiClient.Search(ctx, params)
	if err != nil {
		return err
	}

	if len(results) > 0 {
		return fmt.Errorf("resource is still in use")
	}

	if _, err = r.apiClient.DeleteFolder(ctx, folderUID); err != nil {
		var notFound *folders.DeleteFolderNotFound
		if !errors.As(err, &notFound) {
			return err
		}
	}

	return nil
}
