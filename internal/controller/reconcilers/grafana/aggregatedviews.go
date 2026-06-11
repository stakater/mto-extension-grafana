package grafana

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
)

// AggregatedViewsReconciler creates one Grafana org per user
// ("Aggregate View — <login>") mirroring dashboards and datasources from
// every tenant org the user belongs to.
type AggregatedViewsReconciler struct {
	client    client.Client
	apiReader client.Reader
	apiClient api.Client

	// Helper reconcilers expose buildDatasourceModel/changeTenant so we
	// don't duplicate Secret resolution + JSON rewrites here.
	dsHelper *DatasourcesReconciler
	dbHelper *DashboardsReconciler

	// Hash caches for mirror upserts — skip API calls when content is
	// unchanged. Single-goroutine safe under MaxConcurrentReconciles=1.
	// Keyed by "orgID:uid" (DS) and "aggregated:orgID:uid" (dashboard).
	dsHashCache   map[string]string
	dashHashCache map[string]string
}

// NewAggregatedViewsReconciler wires the per-user aggregated-view reconciler
// with its k8s + Grafana API helpers and zero-valued hash caches.
func NewAggregatedViewsReconciler(deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	return &AggregatedViewsReconciler{
		client:    deps.Client,
		apiReader: deps.APIReader,
		dsHelper: &DatasourcesReconciler{
			client:    deps.Client,
			apiReader: deps.APIReader,
		},
		dbHelper: &DashboardsReconciler{
			client:    deps.Client,
			apiReader: deps.APIReader,
			hashCache: map[string]string{},
		},
		dsHashCache:   map[string]string{},
		dashHashCache: map[string]string{},
	}
}

// tenantBundle is the pre-built mirror payload for one tenant. Reused for
// every user that has that tenant — UIDs and JSON content are user-independent.
type tenantBundle struct {
	tenant *extv1alpha1.TenantOrg

	topFolderUID   string
	topFolderTitle string
	subFolders     []folderRef

	// sourceFolderUID → mirror sub-folder UID, for routing dashboards.
	sourceFolderToMirror map[string]string

	datasources []*api.GrafanaDataSource
	dashboards  []dashboardBundleItem
}

type folderRef struct {
	uid, title, parentUID string
}

type dashboardBundleItem struct {
	sourceCRName string
	mirrorUID    string
	req          *api.GrafanaDashboardRequest
}

// Reconcile builds per-tenant mirror bundles once, then for every enabled
// Grafana user creates / updates their "Aggregate View — <login>" org,
// membership, content (folders + datasources + dashboards), and prunes
// orphans. Returns ConditionFalse on terminal failures so controller-runtime
// backs off; ConditionTrue with statuses populated otherwise.
func (r *AggregatedViewsReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("AggregatedViews")

	pv := cr.Spec.AggregatedViews
	// When disabled we don't sweep existing aggregated-view orgs — Grafana's
	// DELETE /api/orgs returns 400 while the auto-added admin is a member.
	// Admins do manual cleanup if they want orgs gone.
	if pv == nil || !pv.Enabled {
		log.V(1).Info("aggregatedViews disabled; skipping (existing orgs preserved)")
		cr.Status.AggregatedViews = nil
		return metav1.ConditionTrue, nil
	}

	apiClient, err := getOrInitApiClient(ctx, r.client, r.apiReader, cr)
	if err != nil {
		log.Error(err, "failed to get API client")
		return metav1.ConditionFalse, err
	}
	r.apiClient = apiClient
	r.dsHelper.apiClient = apiClient
	r.dbHelper.apiClient = apiClient

	tenantByOrgID := make(map[int64]*extv1alpha1.TenantOrg, len(vars.Organisations))
	tenantOrgs := make([]*extv1alpha1.TenantOrg, 0, len(vars.Organisations))
	for _, org := range vars.Organisations {
		if org == nil || org.OrgID64 <= 0 {
			continue
		}
		if org.Status != extv1alpha1.TenantOrgStatusActive {
			continue
		}
		tenantByOrgID[org.OrgID64] = org
		tenantOrgs = append(tenantOrgs, org)
	}
	if len(tenantOrgs) == 0 {
		log.V(1).Info("no tenant orgs available; nothing to mirror")
		cr.Status.AggregatedViews = nil
		return metav1.ConditionTrue, nil
	}

	datasources, err := r.dsHelper.getSynchronizedDatasources(ctx, cr)
	if err != nil {
		log.Error(err, "failed to list synchronized datasources")
		return metav1.ConditionFalse, err
	}
	dashboards, err := r.dbHelper.getSynchronizedDashboards(ctx, cr)
	if err != nil {
		log.Error(err, "failed to list synchronized dashboards")
		return metav1.ConditionFalse, err
	}
	if vars.Datasources == nil {
		vars.Datasources = map[string]string{}
	}
	for _, ds := range datasources {
		baseUID := ds.Spec.Datasource.UID
		if baseUID != "" {
			vars.Datasources[baseUID] = ds.Spec.Datasource.Type
		}
	}

	// Phase 1: build one bundle per tenant (DS models, dashboard requests,
	// folder layout). Reused by every user that has that tenant in phase 2.
	bundles, phase1Errs := r.buildTenantBundles(ctx, cr, vars, tenantOrgs, datasources, dashboards, pv.FolderPrefix)
	for _, e := range phase1Errs {
		log.Error(e, "phase-1 prep error (non-fatal)")
	}

	// Phase 2: per-user push.
	users, err := r.apiClient.GetAllUsers(ctx)
	if err != nil {
		log.Error(err, "failed to list Grafana users")
		return metav1.ConditionFalse, err
	}
	log.Info("discovered Grafana users", "count", len(users))

	prevByLogin := make(map[string]extv1alpha1.AggregatedViewStatus, len(cr.Status.AggregatedViews))
	for _, prev := range cr.Status.AggregatedViews {
		prevByLogin[prev.Login] = prev
	}

	statuses := make([]extv1alpha1.AggregatedViewStatus, 0, len(users))
	for _, u := range users {
		if u == nil || u.Login == "" || u.IsDisabled {
			continue
		}
		st := r.reconcileOneUser(ctx, vars, u, tenantByOrgID, bundles, prevByLogin[u.Login])
		if st != nil {
			statuses = append(statuses, *st)
		}
	}

	cr.Status.AggregatedViews = statuses

	if cleanupErrs := r.cleanupOrphanAggregatedOrgs(ctx, vars, statuses); len(cleanupErrs) > 0 {
		return metav1.ConditionFalse, errors.Join(cleanupErrs...)
	}
	return metav1.ConditionTrue, nil
}

// buildTenantBundles runs the CPU-heavy work (Secret resolution, JSON
// rewrites) exactly once per tenant; results are reused for every user.
func (r *AggregatedViewsReconciler) buildTenantBundles(
	ctx context.Context,
	cr *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
	tenants []*extv1alpha1.TenantOrg,
	datasources []*grafanav1beta1.GrafanaDatasource,
	dashboards []*grafanav1beta1.GrafanaDashboard,
	folderPrefix string,
) (map[string]*tenantBundle, []error) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.phase1")
	out := map[string]*tenantBundle{}
	var errs []error

	for _, tenant := range tenants {
		bundle := &tenantBundle{
			tenant:               tenant,
			sourceFolderToMirror: map[string]string{},
		}

		bundle.topFolderUID = deriveMirrorFolderUID(tenant.Name)
		title, err := renderFolderTitle(folderPrefix, tenant.Name)
		if err != nil {
			log.Error(err, "rendering folder title; using fallback", "tenant", tenant.Name)
		}
		if title == "" {
			title = "[" + tenant.Name + "] "
		}
		bundle.topFolderTitle = title

		hits, err := r.apiClient.SearchInOrg(ctx, tenant.OrgID64,
			api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeFolder).WithLimit(1000))
		if err != nil {
			errs = append(errs, fmt.Errorf("phase1: listing folders in tenant %s: %w", tenant.Name, err))
			hits = nil
		}
		for _, hit := range hits {
			if hit == nil || hit.UID == "" || isDefaultFolderUID(hit.UID) {
				continue
			}
			subUID := deriveMirrorSubFolderUID(tenant.Name, hit.UID)
			bundle.subFolders = append(bundle.subFolders, folderRef{
				uid: subUID, title: hit.Title, parentUID: bundle.topFolderUID,
			})
			bundle.sourceFolderToMirror[hit.UID] = subUID
		}

		for _, source := range datasources {
			if !shouldSyncForTenant(cr, source.GetAnnotations(), tenant.Name) {
				continue
			}
			ds, buildErr := r.dsHelper.buildDatasourceModel(ctx, source)
			if buildErr != nil {
				errs = append(errs, fmt.Errorf("phase1 tenant %s build ds %s: %w",
					tenant.Name, source.Name, buildErr))
				continue
			}
			if changeErr := r.dsHelper.changeTenant(ctx, tenant, ds, source); changeErr != nil {
				errs = append(errs, fmt.Errorf("phase1 tenant %s changeTenant ds %s: %w",
					tenant.Name, source.Name, changeErr))
				continue
			}
			baseUID := source.Spec.Datasource.UID
			ds.UID = deriveMirrorUID(tenant.Name, baseUID)
			if ds.Name != "" {
				ds.Name = fmt.Sprintf("%s (%s)", ds.Name, tenant.Name)
			}
			bundle.datasources = append(bundle.datasources, ds)
		}

		for _, source := range dashboards {
			if !shouldSyncForTenant(cr, source.GetAnnotations(), tenant.Name) {
				continue
			}
			item, err := r.buildDashboardBundleItem(ctx, source, tenant, vars, bundle)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if item != nil {
				bundle.dashboards = append(bundle.dashboards, *item)
			}
		}

		out[tenant.Name] = bundle
	}
	return out, errs
}

// buildDashboardBundleItem produces a pre-built upsert request for a single
// dashboard CR, with the two-pass DS UID rewrite (tenant suffix → mirror UID)
// applied so the same payload can be pushed into every user's aggregated-view org.
func (r *AggregatedViewsReconciler) buildDashboardBundleItem(
	ctx context.Context,
	source *grafanav1beta1.GrafanaDashboard,
	tenant *extv1alpha1.TenantOrg,
	vars *extv1alpha1.OperatorReconcileVars,
	bundle *tenantBundle,
) (*dashboardBundleItem, error) {
	sourceUID := extractDashboardUID(source)
	if sourceUID == "" {
		return nil, fmt.Errorf("phase1 tenant %s: dashboard %s has no UID",
			tenant.Name, source.Name)
	}
	mirrorUID := deriveMirrorUID(tenant.Name, sourceUID)

	jsonRoot, err := ajson.Unmarshal([]byte(source.Spec.JSON))
	if err != nil {
		return nil, fmt.Errorf("phase1 tenant %s parse %s: %w", tenant.Name, source.Name, err)
	}
	if err := r.dbHelper.changeTenant(ctx, jsonRoot, source, vars, tenant.Name); err != nil {
		return nil, fmt.Errorf("phase1 tenant %s changeTenant %s: %w", tenant.Name, source.Name, err)
	}
	if err := rewriteDashboardDatasourceUIDsForMirror(jsonRoot, vars, tenant.Name); err != nil {
		return nil, fmt.Errorf("phase1 tenant %s rewrite %s: %w", tenant.Name, source.Name, err)
	}
	if err := jsonRoot.AppendObject("uid", ajson.StringNode("", mirrorUID)); err != nil {
		return nil, fmt.Errorf("phase1 tenant %s set uid %s: %w", tenant.Name, source.Name, err)
	}
	if jsonRoot.HasKey("status") {
		if node, _ := jsonRoot.GetKey("status"); node != nil {
			_ = node.Delete()
		}
	}
	if jsonRoot.HasKey("id") {
		if node, _ := jsonRoot.GetKey("id"); node != nil {
			_ = node.Delete()
		}
	}
	newBytes, err := ajson.Marshal(jsonRoot)
	if err != nil {
		return nil, fmt.Errorf("phase1 tenant %s marshal %s: %w", tenant.Name, source.Name, err)
	}

	srcFolderUID, _, folderErr := getFolderUID(ctx, r.client, source)
	if folderErr != nil {
		// Non-fatal: dashboard falls back to the tenant's top folder. Log so
		// silent folder-resolution failures don't become invisible drift.
		logf.FromContext(ctx).WithName("AggregatedViews.phase1").
			Error(folderErr, "resolving source dashboard folder; falling back to top folder",
				"tenant", tenant.Name, "dashboard", source.Name)
	}
	targetFolderUID := bundle.topFolderUID
	if mirrorSub, ok := bundle.sourceFolderToMirror[srcFolderUID]; ok {
		targetFolderUID = mirrorSub
	}

	req := &api.GrafanaDashboardRequest{
		Message:   "Mirrored by Grafana Extension Operator (aggregated view)",
		FolderUID: targetFolderUID,
		Overwrite: true,
	}
	if err := json.Unmarshal(newBytes, &req.Dashboard); err != nil {
		return nil, fmt.Errorf("phase1 tenant %s unmarshal %s: %w", tenant.Name, source.Name, err)
	}
	return &dashboardBundleItem{
		sourceCRName: source.Name,
		mirrorUID:    mirrorUID,
		req:          req,
	}, nil
}

// reconcileOneUser ensures one user's aggregated-view org, membership,
// default-org, and pushes every tenant bundle they qualify for.
func (r *AggregatedViewsReconciler) reconcileOneUser(
	ctx context.Context,
	vars *extv1alpha1.OperatorReconcileVars,
	user *api.GrafanaUser,
	tenantByOrgID map[int64]*extv1alpha1.TenantOrg,
	bundles map[string]*tenantBundle,
	prev extv1alpha1.AggregatedViewStatus,
) *extv1alpha1.AggregatedViewStatus {
	log := logf.FromContext(ctx).WithName("AggregatedViews").
		WithValues("login", user.Login, "userID", user.ID)

	orgName := AggregatedViewOrgName(user.Login)

	userTenants, currentRole, currentOrgID, err := r.resolveUserTenants(ctx, user, orgName, tenantByOrgID, bundles)
	if err != nil {
		log.Error(err, "failed to list user orgs")
		return &extv1alpha1.AggregatedViewStatus{
			Login: user.Login, UserID: user.ID, Phase: "Failed", Error: err.Error(),
		}
	}
	if len(userTenants) == 0 {
		log.V(1).Info("user has no tenant org memberships; skipping aggregated view")
		return nil
	}

	aggregatedOrgID := currentOrgID
	if aggregatedOrgID == 0 {
		id, err := r.ensureAggregatedOrg(ctx, orgName, vars)
		if err != nil {
			log.Error(err, "failed to ensure aggregated-view org")
			return &extv1alpha1.AggregatedViewStatus{
				Login: user.Login, UserID: user.ID, OrgName: orgName, Phase: "Failed",
				Error: err.Error(),
			}
		}
		aggregatedOrgID = id
	}

	// Detect the "just added" transition before ensureUserMembershipDiff
	// flips the state. Used below to set the default org exactly once per
	// user — never on subsequent reconciles, so the user owns their org
	// choice after the initial landing.
	justAddedToAggregatedOrg := currentRole == ""

	if err := r.ensureUserMembershipDiff(ctx, aggregatedOrgID, user, AggregatedViewRole, currentRole); err != nil {
		log.Error(err, "failed to ensure user membership in aggregated-view org")
		return &extv1alpha1.AggregatedViewStatus{
			Login: user.Login, UserID: user.ID, OrgName: orgName, OrgID: aggregatedOrgID,
			Phase: "Failed", Error: err.Error(),
		}
	}

	// Set the aggregated-view as default org only on the reconcile that
	// adds the user. Never afterwards: doing so on every reconcile fights
	// the user when they manually switch to a tenant org (a refresh would
	// snap them back).
	if justAddedToAggregatedOrg {
		if _, err := r.apiClient.SetUserUsingOrg(ctx, user.ID, aggregatedOrgID); err != nil {
			log.Error(err, "failed to set default org on first add (non-fatal)")
		}
	}

	expectedDSUIDs, expectedDashUIDs, expectedFolderUIDs, pushErrs := r.pushAllBundles(ctx, aggregatedOrgID, userTenants)

	r.cleanupOrphanMirrorContent(ctx, aggregatedOrgID, expectedDSUIDs, expectedDashUIDs, expectedFolderUIDs)

	phase := "Active"
	var errMsg string
	if len(pushErrs) > 0 {
		phase = "PartialMirror"
		errMsg = errors.Join(pushErrs...).Error()
	}

	tenantNames := make([]string, 0, len(userTenants))
	for _, t := range userTenants {
		tenantNames = append(tenantNames, t.tenant.Name)
	}

	next := extv1alpha1.AggregatedViewStatus{
		Login:           user.Login,
		UserID:          user.ID,
		OrgName:         orgName,
		OrgID:           aggregatedOrgID,
		Tenants:         tenantNames,
		Phase:           phase,
		DashboardCount:  len(expectedDashUIDs),
		DatasourceCount: len(expectedDSUIDs),
		Error:           errMsg,
	}
	// Reuse the prior LastSyncTime when nothing else changed — avoids
	// status-subresource churn (and an etcd write) every reconcile cycle.
	if aggregatedViewStatusEqualExceptTime(prev, next) && prev.LastSyncTime != "" {
		next.LastSyncTime = prev.LastSyncTime
	} else {
		next.LastSyncTime = time.Now().UTC().Format(time.RFC3339)
	}
	return &next
}

// resolveUserTenants lists the user's memberships and resolves them against
// the active tenant set. Returns the tenant bundles the user qualifies for,
// their role in the aggregated-view org if any ("" otherwise), and the
// aggregated org ID if it already exists (0 otherwise).
func (r *AggregatedViewsReconciler) resolveUserTenants(
	ctx context.Context,
	user *api.GrafanaUser,
	orgName string,
	tenantByOrgID map[int64]*extv1alpha1.TenantOrg,
	bundles map[string]*tenantBundle,
) (userTenants []*tenantBundle, currentRole string, currentOrgID int64, err error) {
	memberships, err := r.apiClient.GetUserOrgs(ctx, user.ID)
	if err != nil {
		return nil, "", 0, err
	}
	userTenants = make([]*tenantBundle, 0, len(memberships))
	for _, m := range memberships {
		if t, ok := tenantByOrgID[m.OrgID]; ok {
			if b, ok2 := bundles[t.Name]; ok2 {
				userTenants = append(userTenants, b)
			}
		}
		if m.Name == orgName {
			currentRole = m.Role
			currentOrgID = m.OrgID
		}
	}
	return userTenants, currentRole, currentOrgID, nil
}

// pushAllBundles upserts every tenant bundle's folders, datasources, and
// dashboards into the user's aggregated-view org. Per-item errors accumulate
// into pushErrs; the caller decides whether they degrade the user's status to
// PartialMirror or pass through cleanly.
func (r *AggregatedViewsReconciler) pushAllBundles(
	ctx context.Context,
	aggregatedOrgID int64,
	userTenants []*tenantBundle,
) (expectedDSUIDs, expectedDashUIDs, expectedFolderUIDs map[string]struct{}, pushErrs []error) {
	expectedDSUIDs = map[string]struct{}{}
	expectedDashUIDs = map[string]struct{}{}
	expectedFolderUIDs = map[string]struct{}{}
	// Mark every UID we intend to mirror as "expected" up front. Cleanup
	// runs unconditionally after this returns and deletes any mirror-prefixed
	// item not in the expected set — so a transient push failure must not
	// remove a UID from the set, or it would orphan-delete an already-good
	// mirror copy on the next cleanup pass.
	for _, b := range userTenants {
		expectedFolderUIDs[b.topFolderUID] = struct{}{}
		for _, sf := range b.subFolders {
			expectedFolderUIDs[sf.uid] = struct{}{}
		}
		for _, ds := range b.datasources {
			expectedDSUIDs[ds.UID] = struct{}{}
		}
		for _, d := range b.dashboards {
			expectedDashUIDs[d.mirrorUID] = struct{}{}
		}
	}
	for _, b := range userTenants {
		if err := r.pushBundleFolders(ctx, aggregatedOrgID, b); err != nil {
			// Non-fatal: missing folders surface as orphaned content but
			// don't block this user's DS/dashboard push.
			pushErrs = append(pushErrs, err)
		}
		for _, ds := range b.datasources {
			if err := r.pushBundleDatasource(ctx, aggregatedOrgID, ds); err != nil {
				pushErrs = append(pushErrs, err)
			}
		}
		for _, d := range b.dashboards {
			if err := r.pushBundleDashboard(ctx, aggregatedOrgID, d); err != nil {
				pushErrs = append(pushErrs, err)
			}
		}
	}
	return expectedDSUIDs, expectedDashUIDs, expectedFolderUIDs, pushErrs
}

// ensureUserMembershipDiff calls AddUserToOrg / UpdateUserRoleInOrg only when
// the observed role differs from desired. currentRole comes from GetUserOrgs
// ("" when the user is not yet a member of orgID).
func (r *AggregatedViewsReconciler) ensureUserMembershipDiff(
	ctx context.Context,
	orgID int64,
	user *api.GrafanaUser,
	desiredRole, currentRole string,
) error {
	loginOrEmail := user.Login
	if loginOrEmail == "" {
		loginOrEmail = user.Email
	}
	if currentRole == "" {
		if _, err := r.apiClient.AddUserToOrg(ctx, orgID, loginOrEmail, desiredRole); err != nil {
			// 409 means the user is already a member — fall through to PATCH.
			if !api.IsConflictErr(err) {
				return fmt.Errorf("adding user %q to org %d: %w", loginOrEmail, orgID, err)
			}
			currentRole = desiredRole
		} else {
			return nil
		}
	}
	if !strings.EqualFold(currentRole, desiredRole) {
		if _, err := r.apiClient.UpdateUserRoleInOrg(ctx, orgID, user.ID, desiredRole); err != nil {
			// Propagate: stale role in the aggregated-view org is a real drift
			// caller must see in status, not just in logs.
			return fmt.Errorf("updating user %q role in org %d from %s to %s: %w",
				loginOrEmail, orgID, currentRole, desiredRole, err)
		}
	}
	return nil
}

// pushBundleFolders ensures the bundle's top-level + sub-folders exist in
// orgID. Sub-folder title-sync is intentionally omitted (top-level only).
func (r *AggregatedViewsReconciler) pushBundleFolders(ctx context.Context, orgID int64, b *tenantBundle) error {
	existing, err := r.dbHelper.ensureFolderInOrg(ctx, orgID, b.topFolderUID, b.topFolderTitle)
	if err != nil {
		return fmt.Errorf("aggregated-view org %d tenant %s top folder: %w", orgID, b.tenant.Name, err)
	}
	if syncErr := r.dbHelper.syncFolderTitle(ctx, orgID, b.topFolderUID, b.topFolderTitle, existing); syncErr != nil {
		logf.FromContext(ctx).WithName("AggregatedViews.folders").
			Error(syncErr, "top folder title sync failed (non-blocking)", "folderUID", b.topFolderUID)
	}
	for _, sf := range b.subFolders {
		if err := r.ensureMirrorSubFolder(ctx, orgID, sf.uid, sf.title, sf.parentUID); err != nil {
			return fmt.Errorf("aggregated-view org %d tenant %s sub folder %s: %w",
				orgID, b.tenant.Name, sf.uid, err)
		}
	}
	return nil
}

// ensureMirrorSubFolder idempotently creates a nested folder under parentUID.
func (r *AggregatedViewsReconciler) ensureMirrorSubFolder(
	ctx context.Context,
	orgID int64,
	folderUID, title, parentUID string,
) error {
	if _, err := r.apiClient.GetFolderInOrg(ctx, orgID, folderUID); err == nil {
		return nil
	} else if !api.IsNotFoundErr(err) {
		return fmt.Errorf("checking sub-folder %s: %w", folderUID, err)
	}
	payload := map[string]any{"uid": folderUID, "title": title, "parentUid": parentUID}
	if _, err := r.apiClient.CreateFolderInOrg(ctx, orgID, payload); err != nil {
		return fmt.Errorf("creating sub-folder %s under %s: %w", folderUID, parentUID, err)
	}
	return nil
}

// pushBundleDatasource upserts a mirror DS, hash-skipping unchanged ones.
func (r *AggregatedViewsReconciler) pushBundleDatasource(
	ctx context.Context,
	orgID int64,
	ds *api.GrafanaDataSource,
) error {
	cacheKey := fmt.Sprintf("%d:%s", orgID, ds.UID)
	hash, hashErr := computeDatasourceHash(ds)
	if hashErr == nil && r.dsHashCache[cacheKey] == hash {
		return nil
	}
	if _, err := r.apiClient.UpsertDatasourceInOrg(ctx, orgID, ds.UID, ds); err != nil {
		return fmt.Errorf("aggregated-view org %d: upsert mirror DS %s: %w", orgID, ds.UID, err)
	}
	if hashErr == nil {
		r.dsHashCache[cacheKey] = hash
	}
	return nil
}

// pushBundleDashboard pushes a mirror dashboard, hash-skipping unchanged ones.
func (r *AggregatedViewsReconciler) pushBundleDashboard(
	ctx context.Context,
	orgID int64,
	d dashboardBundleItem,
) error {
	log := logf.FromContext(ctx).WithName("AggregatedViews.push").
		WithValues("aggregatedOrgID", orgID, "mirrorUID", d.mirrorUID)

	req := *d.req
	req.OrgID = orgID
	cacheKey := fmt.Sprintf("aggregated:%d:%s", orgID, d.mirrorUID)
	hash, hashErr := computeDashboardHash(&req)
	if hashErr == nil && r.dashHashCache[cacheKey] == hash {
		return nil
	}
	payload, err := r.apiClient.CreateUpdateDashboardInOrg(ctx, orgID, &req)
	if err != nil {
		return fmt.Errorf("aggregated-view org %d: push %s: %w", orgID, d.sourceCRName, err)
	}
	if payload == nil {
		return fmt.Errorf("aggregated-view org %d: push %s: nil response payload", orgID, d.sourceCRName)
	}
	if payload.Status != grafanaSuccessResponse {
		return fmt.Errorf("aggregated-view org %d: push %s: status %q", orgID, d.sourceCRName, payload.Status)
	}
	// Cache the hash only after the push genuinely succeeded — otherwise a
	// transient failure would poison the cache and silently skip retries.
	if hashErr == nil {
		r.dashHashCache[cacheKey] = hash
	}
	log.V(1).Info("dashboard pushed")
	return nil
}

// computeDatasourceHash returns a SHA256 hex digest of the serialised DS model.
func computeDatasourceHash(ds *api.GrafanaDataSource) (string, error) {
	if ds == nil {
		return "", fmt.Errorf("computing datasource hash: nil datasource")
	}
	bytes, err := json.Marshal(ds)
	if err != nil {
		return "", fmt.Errorf("computing datasource hash: marshal: %w", err)
	}
	sum := sha256.Sum256(bytes)
	return hex.EncodeToString(sum[:]), nil
}

// ensureAggregatedOrg returns the user's aggregated-view org ID, creating the org if
// missing. The result is recorded in vars.Organisations with Status=Aggregated.
func (r *AggregatedViewsReconciler) ensureAggregatedOrg(ctx context.Context, orgName string, vars *extv1alpha1.OperatorReconcileVars) (int64, error) {
	for _, o := range vars.Organisations {
		if o != nil && o.Name == orgName && o.Status == extv1alpha1.TenantOrgStatusAggregated && o.OrgID64 > 0 {
			return o.OrgID64, nil
		}
	}
	orgs, err := r.apiClient.GetAllOrganizations(ctx)
	if err != nil {
		return 0, fmt.Errorf("listing orgs: %w", err)
	}
	for _, o := range orgs {
		if o != nil && o.Name == orgName {
			vars.Organisations = append(vars.Organisations, &extv1alpha1.TenantOrg{
				Name: orgName, OrgID: o.Id, OrgID64: int64(o.Id), Status: extv1alpha1.TenantOrgStatusAggregated,
			})
			return int64(o.Id), nil
		}
	}
	resp, err := r.apiClient.CreateOrganization(ctx, map[string]any{"name": orgName})
	if err != nil {
		return 0, fmt.Errorf("creating aggregated-view org %q: %w", orgName, err)
	}
	id64, err := resp.OrgId.Int64()
	if err != nil {
		return 0, fmt.Errorf("parsing aggregated-view org id %v: %w", resp.OrgId, err)
	}
	vars.Organisations = append(vars.Organisations, &extv1alpha1.TenantOrg{
		Name: orgName, OrgID: int(id64), OrgID64: id64, Status: extv1alpha1.TenantOrgStatusAggregated,
	})
	return id64, nil
}

// cleanupOrphanMirrorContent deletes mirror-prefixed items not in the
// expected sets. Order matters: dashboards → datasources → sub-folders →
// top-level folders (so child folders are deleted before their parent).
func (r *AggregatedViewsReconciler) cleanupOrphanMirrorContent(
	ctx context.Context,
	aggregatedOrgID int64,
	expectedDSUIDs map[string]struct{},
	expectedDashUIDs map[string]struct{},
	expectedFolderUIDs map[string]struct{},
) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.orphanCleanup").
		WithValues("aggregatedOrgID", aggregatedOrgID)

	dashHits, err := r.apiClient.SearchInOrg(ctx, aggregatedOrgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeDashboard).
		WithLimit(1000))
	if err != nil {
		log.Error(err, "failed to search dashboards for orphan cleanup")
	}
	for _, hit := range dashHits {
		if hit == nil || !isMirrorUID(hit.UID) {
			continue
		}
		if _, ok := expectedDashUIDs[hit.UID]; ok {
			continue
		}
		log.Info("deleting orphaned mirror dashboard", "uid", hit.UID)
		if _, err := r.apiClient.DeleteDashboardInOrg(ctx, aggregatedOrgID, hit.UID); err != nil {
			log.Error(err, "failed to delete orphaned mirror dashboard", "uid", hit.UID)
		} else {
			delete(r.dashHashCache, fmt.Sprintf("aggregated:%d:%s", aggregatedOrgID, hit.UID))
		}
	}

	dsList, err := r.apiClient.GetAllDatasourcesInOrg(ctx, aggregatedOrgID)
	if err != nil {
		log.Error(err, "failed to list datasources for orphan cleanup")
	} else {
		for _, ds := range dsList {
			if ds == nil || !isMirrorUID(ds.UID) {
				continue
			}
			if _, ok := expectedDSUIDs[ds.UID]; ok {
				continue
			}
			log.Info("deleting orphaned mirror datasource", "uid", ds.UID)
			if _, err := r.apiClient.DeleteDatasourceInOrg(ctx, aggregatedOrgID, ds.UID); err != nil {
				log.Error(err, "failed to delete orphaned mirror datasource", "uid", ds.UID)
			} else {
				// Drop the cache entry so a future re-mirror isn't suppressed.
				delete(r.dsHashCache, fmt.Sprintf("%d:%s", aggregatedOrgID, ds.UID))
			}
		}
	}

	folderHits, err := r.apiClient.SearchInOrg(ctx, aggregatedOrgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeFolder).
		WithLimit(1000))
	if err != nil {
		log.Error(err, "failed to search folders for orphan cleanup")
		return
	}
	var orphanSubFolders, orphanTopFolders []string
	for _, hit := range folderHits {
		if hit == nil || !isMirrorFolderUID(hit.UID) {
			continue
		}
		if _, ok := expectedFolderUIDs[hit.UID]; ok {
			continue
		}
		if isMirrorSubFolderUID(hit.UID) {
			orphanSubFolders = append(orphanSubFolders, hit.UID)
		} else {
			orphanTopFolders = append(orphanTopFolders, hit.UID)
		}
	}
	for _, uid := range orphanSubFolders {
		log.Info("deleting orphaned mirror sub-folder", "uid", uid)
		if _, err := r.apiClient.DeleteFolderInOrg(ctx, aggregatedOrgID, uid); err != nil {
			log.Error(err, "failed to delete orphaned mirror sub-folder", "uid", uid)
		}
	}
	for _, uid := range orphanTopFolders {
		log.Info("deleting orphaned mirror top folder", "uid", uid)
		if _, err := r.apiClient.DeleteFolderInOrg(ctx, aggregatedOrgID, uid); err != nil {
			log.Error(err, "failed to delete orphaned mirror top folder", "uid", uid)
		}
	}
}

// cleanupOrphanAggregatedOrgs deletes aggregated-view orgs whose user no longer
// qualifies, scoped by AggregatedViewOrgNamePrefix.
func (r *AggregatedViewsReconciler) cleanupOrphanAggregatedOrgs(
	ctx context.Context,
	vars *extv1alpha1.OperatorReconcileVars,
	statuses []extv1alpha1.AggregatedViewStatus,
) []error {
	log := logf.FromContext(ctx).WithName("AggregatedViews.orgCleanup")
	keep := make(map[int64]struct{}, len(statuses))
	for _, s := range statuses {
		if s.OrgID > 0 {
			keep[s.OrgID] = struct{}{}
		}
	}
	var errs []error
	for _, org := range vars.Organisations {
		if org == nil || org.Status != extv1alpha1.TenantOrgStatusAggregated {
			continue
		}
		if !IsAggregatedViewOrgName(org.Name) {
			continue
		}
		if _, ok := keep[org.OrgID64]; ok {
			continue
		}
		log.Info("deleting orphaned aggregated-view org", "orgID", org.OrgID64, "name", org.Name)
		if _, err := r.apiClient.DeleteOrganization(ctx, org.OrgID64); err != nil {
			errs = append(errs, fmt.Errorf("deleting aggregated-view org %q (%d): %w", org.Name, org.OrgID64, err))
		}
	}
	return errs
}
