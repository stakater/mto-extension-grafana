package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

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
		log.V(1).Info("No valid dashboards found")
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

	// Build protection set from ALL eligible CRs (regardless of sync status)
	// so orphan cleanup won't delete tenant dashboards whose base CR exists
	// but is temporarily unhealthy (DashboardSynchronized != True).
	protectedUIDs := r.buildProtectedUIDs(ctx, cr, vars)

	foldersByOrg := make(map[int64]map[string]struct{})
	expectedUIDs := make(map[int64]map[string]struct{})

	for _, org := range vars.Organisations {
		if org == nil || org.OrgID64 <= 0 {
			log.Error(nil, "invalid org id; skipping", "tenant", org)
			continue
		}
		if _, ok := foldersByOrg[org.OrgID64]; !ok {
			foldersByOrg[org.OrgID64] = make(map[string]struct{})
		}
		if expectedUIDs[org.OrgID64] == nil {
			expectedUIDs[org.OrgID64] = make(map[string]struct{})
		}

		for _, source := range dashboards {
			if !shouldSyncForTenant(cr, source.GetAnnotations(), org.Name) {
				log.V(1).Info("skipping dashboard due to scaffolding annotations", "resource", source.Name, "tenant", org.Name)
				continue
			}
			folderUID, err := getFolderUID(ctx, r.client, source)
			if err != nil {
				vars.RecordTenantError(org.Name, err)
				return metav1.ConditionFalse, err
			}

			if folderUID == "" {
				folderUID = fmt.Sprintf("org-%d-default", org.OrgID64)
			}

			// Ensure the folder exists in Grafana before we try to save the dashboard into it
			if err := r.ensureFolderInOrg(ctx, org.OrgID64, folderUID); err != nil {
				log.Error(err, "failed to ensure folder in Grafana", "orgID", org.OrgID64, "folderUID", folderUID)
				vars.RecordTenantError(org.Name, err)
				return metav1.ConditionFalse, err
			}

			log.Info("build model", "resource", source.Name, "folderUID", folderUID)
			req, err := r.buildDashboardModel(ctx, source, vars, folderUID, org)

			if err != nil {
				log.Error(err, "failed to build dashboard model from GrafanaDashboard resource", "resource", source.Name)
				vars.RecordTenantError(org.Name, err)
				return metav1.ConditionFalse, err
			}

			// Track expected dashboard UID for orphan cleanup
			if dashUID := extractDashboardUID(source); dashUID != "" {
				expectedUIDs[org.OrgID64][dashUID] = struct{}{}
			}

			if req == nil {
				log.Info("dashboard already exists, skipping", "resource", source.Name, "folderUID", folderUID)
			} else {
				log.Info("sync dashboard in Grafana", "tenant", org.Name, "resource", source.Name)
				payload, err := r.apiClient.CreateUpdateDashboardInOrg(ctx, org.OrgID64, req)
				if err != nil {
					log.Error(err, "failed to sync dashboard in Grafana", "tenant", org.Name)
					vars.RecordTenantError(org.Name, err)
					return metav1.ConditionFalse, err
				}
				if payload.Status != "success" {
					e := fmt.Errorf("error creating dashboard, status was %v", payload.Status)
					log.Error(e, "failed to sync dashboard in Grafana", "tenant", org.Name)
					vars.RecordTenantError(org.Name, e)
					return metav1.ConditionFalse, e
				}
			}

			foldersByOrg[org.OrgID64][folderUID] = struct{}{}
		}
		vars.MarkTenantSynced(org.Name, time.Now())
	}

	// Apply permissions per org, per folder
	for orgID, set := range foldersByOrg {
		for folderUID := range set {
			if _, err := r.apiClient.UpdateFolderPermissionsInOrg(ctx, orgID, folderUID, &permissions); err != nil {
				log.Error(err, "failed to update folder permissions", "orgID", orgID, "folderUID", folderUID)
			}
		}
	}

	// Orphan cleanup: remove dashboards in operator-managed folders that no longer match a CR.
	// Uses protectedUIDs (built from all eligible CRs) instead of expectedUIDs
	// to avoid deleting dashboards whose base CR is temporarily unhealthy.
	r.cleanupOrphanDashboards(ctx, vars.Organisations, foldersByOrg, protectedUIDs)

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
	for i := range dashboardList.Items {
		ds := &dashboardList.Items[i]
		if !ds.Spec.AllowCrossNamespaceImport {
			log.V(1).Info("skipping dashboard without AllowCrossNamespaceImport=true", "resource", ds.Name)
			continue
		}

		// Must have condition DashboardSynchronized=True
		hasSyncTrue := false
		if len(ds.Status.Conditions) == 0 {
			log.V(1).Info("skipping dashboard: no status conditions", "resource", ds.Name)
			continue
		}
		for _, condition := range ds.Status.Conditions {
			log.V(2).Info("dashboard condition", "resource", ds.Name, "type", condition.Type, "status", condition.Status)
			if condition.Type == "DashboardSynchronized" && condition.Status == metav1.ConditionTrue {
				hasSyncTrue = true
			}
		}
		if !hasSyncTrue {
			log.V(1).Info("skipping dashboard: not synchronized", "resource", ds.Name)
			continue
		}

		log.V(1).Info("eligible dashboard", "resource", ds.Name, "status", ds.Status)
		dashboards = append(dashboards, ds)
	}
	return dashboards, nil
}

// getEligibleDashboards returns all GrafanaDashboard CRs that have
// AllowCrossNamespaceImport=true, regardless of their sync status.
// Used to build the orphan-protection set so that temporarily-unhealthy
// CRs don't have their tenant dashboards deleted.
func (r *DashboardsReconciler) getEligibleDashboards(ctx context.Context, cr *extv1alpha1.Grafana) ([]*grafanav1beta1.GrafanaDashboard, error) {
	log := logf.FromContext(ctx).WithName("getEligibleDashboards")

	dashboardList := &grafanav1beta1.GrafanaDashboardList{}
	opts := []client.ListOption{
		client.InNamespace(cr.Spec.Server.Namespace),
	}
	if err := r.client.List(ctx, dashboardList, opts...); err != nil {
		log.Error(err, "failed listing GrafanaDashboard objects", "namespace", cr.Spec.Server.Namespace)
		return nil, err
	}
	if len(dashboardList.Items) == 0 {
		return nil, nil
	}

	dashboards := make([]*grafanav1beta1.GrafanaDashboard, 0, len(dashboardList.Items))
	for i := range dashboardList.Items {
		ds := &dashboardList.Items[i]
		if !ds.Spec.AllowCrossNamespaceImport {
			log.V(2).Info("skipping: AllowCrossNamespaceImport=false", "resource", ds.Name)
			continue
		}
		dashboards = append(dashboards, ds)
	}

	log.V(1).Info("eligible dashboards (any sync status)", "count", len(dashboards))
	return dashboards, nil
}

// buildProtectedUIDs returns a per-org set of dashboard UIDs that must not be
// deleted during orphan cleanup.  It considers ALL eligible CRs (regardless of
// sync status) so that temporarily-unhealthy CRs keep their tenant dashboards.
func (r *DashboardsReconciler) buildProtectedUIDs(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) map[int64]map[string]struct{} {
	log := logf.FromContext(ctx).WithName("buildProtectedUIDs")

	eligibleDash, eligibleErr := r.getEligibleDashboards(ctx, cr)
	if eligibleErr != nil {
		log.Error(eligibleErr, "failed to list eligible dashboards for orphan protection; orphan cleanup will use synced set only")
	}

	protectedUIDs := make(map[int64]map[string]struct{})
	for _, org := range vars.Organisations {
		if org == nil || org.OrgID64 <= 0 {
			continue
		}
		protectedUIDs[org.OrgID64] = make(map[string]struct{})
		for _, source := range eligibleDash {
			if !shouldSyncForTenant(cr, source.GetAnnotations(), org.Name) {
				continue
			}
			if uid := extractDashboardUID(source); uid != "" {
				protectedUIDs[org.OrgID64][uid] = struct{}{}
			}
		}
	}
	log.V(1).Info("built dashboard orphan protection set", "orgCount", len(protectedUIDs))
	return protectedUIDs
}

// ensureFolderInOrg checks whether the given folder exists in the Grafana org
// and creates it when missing.
func (r *DashboardsReconciler) ensureFolderInOrg(ctx context.Context, orgID int64, folderUID string) error {
	if _, err := r.apiClient.GetFolderInOrg(ctx, orgID, folderUID); err != nil {
		if strings.Contains(err.Error(), "status 404") {
			payload := map[string]any{
				"uid":   folderUID,
				"title": "Default",
			}
			if _, err := r.apiClient.CreateFolderInOrg(ctx, orgID, payload); err != nil {
				return fmt.Errorf("creating folder %s in org %d: %w", folderUID, orgID, err)
			}
			return nil
		}
		return fmt.Errorf("getting folder %s in org %d: %w", folderUID, orgID, err)
	}
	return nil
}

// extractDashboardUID returns the dashboard UID from a GrafanaDashboard CR,
// preferring CustomUID and falling back to the uid field in the JSON spec.
func extractDashboardUID(source *grafanav1beta1.GrafanaDashboard) string {
	if source.Spec.CustomUID != "" {
		return source.Spec.CustomUID
	}
	if source.Spec.JSON != "" {
		if parsed, err := ajson.Unmarshal([]byte(source.Spec.JSON)); err == nil && parsed.HasKey("uid") {
			return parsed.MustKey("uid").MustString()
		}
	}
	return ""
}

func (r *DashboardsReconciler) buildDashboardModel(ctx context.Context, cr *grafanav1beta1.GrafanaDashboard, vars *extv1alpha1.OperatorReconcileVars, folderUID string, org *extv1alpha1.TenantOrg) (*api.GrafanaDashboardRequest, error) {
	log := logf.FromContext(ctx).WithName("buildDatasourceModel")

	if folderUID == "" {
		return nil, fmt.Errorf("folderUID cannot be empty for dashboard %s", cr.Name)
	}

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

		remoteUID, err = r.Exists(ctx, org.OrgID64, uid, title, folderUID)
		if err != nil {
			return nil, err
		}
	}

	dashWithMeta, err := r.apiClient.GetDashboardInOrg(ctx, org.OrgID64, remoteUID)
	if err != nil {
		if strings.Contains(err.Error(), "status 404") {
			log.Info("dashboard not found in org, will create", "orgID", org.OrgID64, "uid", remoteUID)
			dashWithMeta = nil
		} else {
			// fall back to openapi-style error handling
			var notFound *dashboards.GetDashboardByUIDNotFound
			if !errors.As(err, &notFound) {
				return nil, err
			}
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

		_, err := r.apiClient.DeleteDashboardInOrg(ctx, org.OrgID64, uid)
		if err != nil {
			if strings.Contains(err.Error(), "status 404") {
				// not found is fine; nothing to delete
				log.Info("dashboard not found during delete; ignoring", "uid", uid, "orgID", org.OrgID64)
			} else {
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

	// remove id field so Grafana creates a new dashboard in the tenant org
	if jsonRoot.HasKey("id") {
		idNode, err := jsonRoot.GetKey("id")
		if err != nil {
			e := fmt.Errorf("getting id field: %w", err)
			log.Error(e, "failed to get id field", "resource", cr.Name)
			return nil, e
		}
		if err = idNode.Delete(); err != nil {
			log.Error(err, "failed to delete id field", "resource", cr.Name)
			return nil, err
		}
	}

	newBytes, err := ajson.Marshal(jsonRoot)
	if err != nil {
		e := fmt.Errorf("encoding expanded dashboard model as json: %w", err)
		log.Error(e, "failed to encode expanded dashboard model as json", "resource", cr.Name)
		return nil, e
	}

	res := &api.GrafanaDashboardRequest{}
	if err := json.Unmarshal(newBytes, &res.Dashboard); err != nil {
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

// cleanupOrphanDashboards removes dashboards from operator-managed folders that
// no longer correspond to any GrafanaDashboard CR. It iterates over all orgs so
// that orgs where every CR was removed still get cleaned up.
func (r *DashboardsReconciler) cleanupOrphanDashboards(ctx context.Context, orgs []*extv1alpha1.TenantOrg, foldersByOrg map[int64]map[string]struct{}, expectedUIDs map[int64]map[string]struct{}) {
	log := logf.FromContext(ctx).WithName("cleanupOrphanDashboards")

	for _, org := range orgs {
		if org == nil || org.OrgID64 <= 0 {
			continue
		}
		orgLog := log.WithValues("tenant", org.Name, "orgID", org.OrgID64)

		folders := foldersByOrg[org.OrgID64]
		if len(folders) == 0 {
			continue
		}

		folderList := make([]string, 0, len(folders))
		for uid := range folders {
			folderList = append(folderList, uid)
		}

		expected := expectedUIDs[org.OrgID64]
		if expected == nil {
			expected = map[string]struct{}{}
		}

		page := 1
		limit := 1000
		for {
			params := api.NewGrafanaSearchParams().
				WithType(api.GrafanaSearchTypeDashboard).
				WithFolderUIDs(folderList...).
				WithLimit(limit).
				WithPage(page)

			hits, err := r.apiClient.SearchInOrg(ctx, org.OrgID64, params)
			if err != nil {
				orgLog.Error(err, "failed to search dashboards for orphan cleanup")
				break
			}

			for _, hit := range hits {
				if _, ok := expected[hit.UID]; ok {
					continue
				}
				orgLog.Info("deleting orphaned dashboard", "uid", hit.UID, "title", hit.Title, "folderUID", hit.FolderUID)
				if _, err := r.apiClient.DeleteDashboardInOrg(ctx, org.OrgID64, hit.UID); err != nil {
					orgLog.Error(err, "failed to delete orphaned dashboard", "uid", hit.UID)
				}
			}

			if len(hits) < limit {
				break
			}
			page++
		}
	}
}

func (r *DashboardsReconciler) Exists(ctx context.Context, orgID int64, uid string, title string, folderUID string) (string, error) {
	page := 1
	limit := 1000
	for {
		params := api.NewGrafanaSearchParams().
			WithType(api.GrafanaSearchTypeDashboard).
			WithLimit(limit).
			WithPage(page)

		hits, err := r.apiClient.SearchInOrg(ctx, orgID, params)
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
