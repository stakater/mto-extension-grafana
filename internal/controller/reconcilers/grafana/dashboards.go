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

	"github.com/go-logr/logr"
	"github.com/spyzhov/ajson"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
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

// grafanaSuccessResponse is the value Grafana returns in DashboardResponse.Status
// for a successful create/update call.
const grafanaSuccessResponse = "success"

// computeDashboardHash returns a SHA256 hex digest of the dashboard JSON model
// and its target folderUID. Returns an error if the request is nil, the
// dashboard JSON is nil, or the JSON cannot be marshaled.
func computeDashboardHash(req *api.GrafanaDashboardRequest) (string, error) {
	if req == nil {
		return "", fmt.Errorf("computing dashboard hash: request is nil")
	}
	if req.Dashboard == nil {
		return "", fmt.Errorf("computing dashboard hash: dashboard JSON is nil")
	}
	dashBytes, err := req.Dashboard.MarshalJSON()
	if err != nil {
		return "", fmt.Errorf("computing dashboard hash: marshaling JSON: %w", err)
	}
	h := sha256.New()
	h.Write(dashBytes)
	h.Write([]byte{0})
	h.Write([]byte(req.FolderUID))
	return hex.EncodeToString(h.Sum(nil)), nil
}

type DashboardsReconciler struct {
	client    client.Client
	apiReader client.Reader
	apiClient api.Client

	// recorder emits Kubernetes events against the Grafana CR (nil-safe). Used to
	// announce the one destructive transition this reconciler can perform without
	// the user asking for it: removing a dashboard from tenant orgs because it was
	// opted into aggregate views.
	recorder record.EventRecorder

	// scopeAnnounced latches the aggregate-view scope notice per "<crKey>/<crName>"
	// so it fires once per transition, not once per reconcile.
	scopeAnnounced map[string]struct{}

	// viewScopePurged latches, per "<crKey>/<orgID>/<baseUID>", that an
	// aggregate-view dashboard's tenant-org copy has been RESOLVED — deleted, or
	// found to belong to someone else. Absence is deliberately not latched: it is
	// read from the search index, which can lag behind a write, and the retrofit
	// case is exactly when a copy exists but may not be indexed yet.
	viewScopePurged map[string]struct{}

	// contentProblemSeen holds the dashboards that hit a content problem this pass.
	// Recovery is decided from it once per pass, not on a per-org success: a
	// tenant-dependent content error would otherwise let one org's success clear
	// the latch another org's failure just set, re-firing the event every cycle.
	contentProblemSeen map[string]struct{}

	// contentProblemReported latches the last DashboardNotSynced message per
	// "<namespace>/<name>". Without it a permanently broken dashboard posts an
	// identical event every reconcile (~10s) for as long as it stands.
	contentProblemReported map[string]string

	// viewScopeChecked throttles the per-org listing that backs the purge, so not
	// latching on absence costs one search per tenant org per interval rather than
	// one per reconcile.
	viewScopeChecked map[string]time.Time

	// hashCache stores SHA256 hashes of the last successfully pushed
	// dashboard request, keyed by "namespace/name:orgID:dashboardUID".
	// Persists across reconcile cycles to skip unnecessary Grafana API
	// calls when content is unchanged. Single-goroutine safe under
	// MaxConcurrentReconciles=1.
	hashCache map[string]string
}

func NewDashboardsReconciler(deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	return &DashboardsReconciler{
		client:                 deps.Client,
		apiReader:              deps.APIReader,
		recorder:               deps.Recorder,
		hashCache:              map[string]string{},
		scopeAnnounced:         map[string]struct{}{},
		viewScopePurged:        map[string]struct{}{},
		viewScopeChecked:       map[string]time.Time{},
		contentProblemReported: map[string]string{},
	}
}

func (r *DashboardsReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("Dashboards")

	apiClient, err := getOrInitApiClient(ctx, r.client, r.apiReader, cr)
	if err != nil {
		return metav1.ConditionFalse, err
	}
	r.apiClient = apiClient

	dashboards, err := r.getSynchronizedDashboards(ctx, cr)
	if err != nil {
		log.Error(err, "failed to list synchronized dashboards")
		return metav1.ConditionFalse, err
	}
	// warn about dashboards in non-server namespaces with MTO annotations.
	// These are NOT managed by MTO but may be synced by the Grafana Operator independently.
	{
		allDashboards := &grafanav1beta1.GrafanaDashboardList{}
		if listErr := r.client.List(ctx, allDashboards); listErr != nil {
			log.Error(listErr, "failed to list all GrafanaDashboards for the advisory check")
		} else {
			for i := range allDashboards.Items {
				d := &allDashboards.Items[i]
				if d.Namespace != cr.Spec.Server.Namespace {
					ann := d.GetAnnotations()
					if ann != nil && ann[defaultTenantAnnotationKey] != "" {
						log.Info("GrafanaDashboard CR in non-server namespace has MTO annotation but will NOT be managed by MTO; "+
							"Grafana Operator may sync it independently, bypassing tenant filtering",
							"name", d.Name, "namespace", d.Namespace,
							"mto.grafana/tenant", ann[defaultTenantAnnotationKey],
							"serverNamespace", cr.Spec.Server.Namespace)
					}
				}
			}
		}
	}

	vars.Dashboards = map[string]string{}
	for _, source := range dashboards {
		vars.Dashboards[source.GetObjectMeta().GetName()] = source.Spec.CustomUID
	}

	skippedCRs := detectDuplicateDashboards(ctx, dashboards, vars)
	r.pruneContentProblems(dashboards)
	r.contentProblemSeen = map[string]struct{}{}

	// Announced at decision time, not at deletion time: a tenant-org copy can be
	// removed by more than one cleanup path, and hooking only one left the
	// transition silent.
	r.announceAggregateViewScope(ctx, cr, dashboards)

	permissions := api.GrafanaPermissionRequest{
		Items: []*api.GrafanaPermission{
			{
				Role:       extv1alpha1.GrafanaViewer,
				Permission: extv1alpha1.GrafanaPermissionTypeViewer,
			},
			{
				Role:       extv1alpha1.GrafanaEditor,
				Permission: extv1alpha1.GrafanaPermissionTypeEditor,
			},
		},
	}

	log.V(1).Info("vars", "vars", vars)

	// Build protection set from ALL eligible CRs (regardless of sync status)
	// so orphan cleanup won't delete tenant dashboards whose base CR exists
	// but is temporarily unhealthy (DashboardSynchronized != True).
	protectedUIDs, viewBoundUIDs, protectedErr := r.buildProtectedUIDs(ctx, cr, vars)
	if protectedErr != nil {
		log.Error(protectedErr, "skipping orphan cleanup to avoid mass deletion")
	}

	if protectedErr == nil {
		r.purgeViewBoundTenantCopies(ctx, cr, vars, viewBoundUIDs)
	}

	foldersByOrg := make(map[int64]map[string]struct{})
	expectedUIDs := make(map[int64]map[string]struct{})
	crKey := fmt.Sprintf("%s/%s", cr.Namespace, cr.Name)

	var errs []error
	apiErrCount := 0
	var succeededOrgs int
	for _, org := range vars.Organisations {
		if org == nil {
			log.Error(nil, "nil org entry; skipping")
			continue
		}
		if org.OrgID64 <= 0 {
			log.Error(nil, "invalid org id; skipping", "tenant", org.Name)
			continue
		}
		// Aggregated-view orgs are handled by AggregatedViewsReconciler.
		if org.Status == extv1alpha1.TenantOrgStatusAggregated {
			continue
		}
		if _, ok := foldersByOrg[org.OrgID64]; !ok {
			foldersByOrg[org.OrgID64] = make(map[string]struct{})
		}
		if expectedUIDs[org.OrgID64] == nil {
			expectedUIDs[org.OrgID64] = make(map[string]struct{})
		}

		res := r.reconcileOrgDashboards(ctx, cr, vars, org, dashboards, skippedCRs, foldersByOrg, expectedUIDs, crKey)
		errs = append(errs, res.errs()...)
		apiErrCount += len(res.apiErrs)
		// Strict, so tenant status keeps its existing meaning.
		if len(res.contentErrs) == 0 && len(res.apiErrs) == 0 {
			vars.MarkTenantSynced(org.Name, time.Now())
		}
		// Weaker claim than synced: enough to rule out a systemic outage.
		if res.progressed {
			succeededOrgs++
		}
	}
	r.clearRecoveredContentProblems()

	// Apply permissions per org, per folder
	for orgID, set := range foldersByOrg {
		for folderUID := range set {
			if _, err := r.apiClient.UpdateFolderPermissionsInOrg(ctx, orgID, folderUID, &permissions); err != nil {
				log.Error(err, "failed to update folder permissions", "orgID", orgID, "folderUID", folderUID)
			}
		}
	}

	mergeManagedFolderUIDs(cr, foldersByOrg)
	if protectedErr == nil {
		r.runOrphanCleanup(ctx, cr, vars, foldersByOrg, protectedUIDs, viewBoundUIDs)
	}

	r.cleanupHashCache(crKey, expectedUIDs)

	// Only Grafana/cluster failures fail the stage, and only when nothing worked
	// anywhere. Failing on a broken dashboard definition would abort the reconcile
	// and skip every later stage for every tenant.
	if apiErrCount > 0 && succeededOrgs == 0 {
		return metav1.ConditionFalse, errors.Join(errs...)
	}
	if len(errs) > 0 {
		logf.FromContext(ctx).WithName("Dashboards").Info(
			"some dashboards could not be synced; continuing with the remaining stages",
			"problems", len(errs), "firstProblem", errs[0].Error())
	}
	return metav1.ConditionTrue, nil
}

// dashboardContentError marks a failure caused by the dashboard's own definition
// rather than by Grafana. Only positively-identified content failures are
// wrapped; anything unwrapped counts as an API failure, since mistaking an
// outage for a content problem would report the stage healthy and drop backoff.
type dashboardContentError struct{ err error }

func (e dashboardContentError) Error() string { return e.err.Error() }
func (e dashboardContentError) Unwrap() error { return e.err }

func contentErr(format string, args ...any) error {
	return dashboardContentError{err: fmt.Errorf(format, args...)}
}

func isDashboardContentError(err error) bool {
	var c dashboardContentError
	return errors.As(err, &c)
}

// reportDashboardContentProblem tells the author on their own GrafanaDashboard —
// the object they will `kubectl describe` — that this operator could not use it.
func (r *DashboardsReconciler) reportDashboardContentProblem(source *grafanav1beta1.GrafanaDashboard, err error) {
	if source == nil || err == nil {
		return
	}
	if r.contentProblemReported == nil {
		r.contentProblemReported = map[string]string{}
	}
	key := source.Namespace + "/" + source.Name
	if r.contentProblemSeen != nil {
		r.contentProblemSeen[key] = struct{}{}
	}
	msg := fmt.Sprintf("not synced to tenant orgs: %v", err)
	if r.contentProblemReported[key] == msg {
		return
	}
	r.contentProblemReported[key] = msg
	if r.recorder == nil {
		return
	}
	r.recorder.Event(source, corev1.EventTypeWarning, "DashboardNotSynced", msg)
}

// pruneContentProblems drops latched problems for dashboards the listing no
// longer contains, so the map cannot grow for the operator's lifetime. Safe
// against a flap: the lister is authoritative.
func (r *DashboardsReconciler) pruneContentProblems(dashboards []*grafanav1beta1.GrafanaDashboard) {
	if len(r.contentProblemReported) == 0 {
		return
	}
	live := make(map[string]struct{}, len(dashboards))
	for _, d := range dashboards {
		if d != nil {
			live[d.Namespace+"/"+d.Name] = struct{}{}
		}
	}
	for key := range r.contentProblemReported {
		if _, ok := live[key]; !ok {
			delete(r.contentProblemReported, key)
		}
	}
}

// clearRecoveredContentProblems forgets the latched problem of every dashboard
// that hit none this pass, so a recurrence is reported again.
func (r *DashboardsReconciler) clearRecoveredContentProblems() {
	for key := range r.contentProblemReported {
		if _, stillBroken := r.contentProblemSeen[key]; !stillBroken {
			delete(r.contentProblemReported, key)
		}
	}
}

// orgDashboardResult splits failures that need opposite handling: a contentErr is
// the dashboard definition's own fault, an apiErr means Grafana misbehaved and
// the stage should back off. progressed means at least one dashboard landed —
// evidence Grafana is healthy, so another dashboard's failure is its own.
type orgDashboardResult struct {
	progressed  bool
	contentErrs []error
	apiErrs     []error
}

func (o orgDashboardResult) errs() []error {
	return append(append([]error{}, o.apiErrs...), o.contentErrs...)
}

func (r *DashboardsReconciler) reconcileOrgDashboards(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, org *extv1alpha1.TenantOrg, dashboards []*grafanav1beta1.GrafanaDashboard, skippedCRs map[string]struct{}, foldersByOrg map[int64]map[string]struct{}, expectedUIDs map[int64]map[string]struct{}, crKey string) orgDashboardResult {
	log := logf.FromContext(ctx).WithName("Dashboards")
	var res orgDashboardResult
	eligible := 0
	processedFolders := make(map[string]struct{})
	failedFolders := make(map[string]struct{})

	for _, source := range dashboards {
		if _, skipped := skippedCRs[source.Name]; skipped {
			log.Info("skipping duplicate dashboard", "resource", source.Name, "tenant", org.Name)
			continue
		}
		if gitOpsViewEnabled(cr) && isAggregateViewDashboard(source.GetAnnotations()) {
			// Opted into aggregate views: AggregatedViewsReconciler owns it, and it
			// is view-ONLY. Gated on the feature flag so that with the flag off an
			// annotated dashboard keeps behaving exactly as it does today.
			log.V(1).Info("skipping dashboard: opted into aggregate views (view-only)",
				"resource", source.Name, "tenant", org.Name)
			continue
		}
		if !shouldSyncForTenant(cr, source.GetAnnotations(), org.Name) {
			log.V(1).Info("skipping dashboard due to scaffolding annotations", "resource", source.Name, "tenant", org.Name)
			continue
		}
		folderUID, folderTitle, err := getFolderUID(ctx, r.client, source)
		if err != nil {
			vars.RecordTenantError(org.Name, err)
			res.apiErrs = append(res.apiErrs, fmt.Errorf("org %s: getFolderUID: %w", org.Name, err))
			continue
		}

		if folderUID == "" {
			folderUID = fmt.Sprintf("org-%d-default", org.OrgID64)
			folderTitle = "Default"
			if source.Spec.FolderRef != "" {
				e := fmt.Errorf("folderRef %q not found, dashboard %s placed in default folder", source.Spec.FolderRef, source.Name)
				log.Error(e, "folderRef CR missing, using default folder",
					"resource", source.Name, "tenant", org.Name, "folderRef", source.Spec.FolderRef)
				vars.RecordTenantError(org.Name, e)
			}
		}

		if _, done := processedFolders[folderUID]; !done {
			processedFolders[folderUID] = struct{}{}
			existing, err := r.ensureFolderInOrg(ctx, org.OrgID64, folderUID, folderTitle)
			if err != nil {
				log.Error(err, "folder setup failed", "orgID", org.OrgID64, "folderUID", folderUID)
				vars.RecordTenantError(org.Name, err)
				res.apiErrs = append(res.apiErrs, fmt.Errorf("org %s: folder: %w", org.Name, err))
				failedFolders[folderUID] = struct{}{}
			} else {
				foldersByOrg[org.OrgID64][folderUID] = struct{}{}
				if syncErr := r.syncFolderTitle(ctx, org.OrgID64, folderUID, folderTitle, existing); syncErr != nil {
					log.Error(syncErr, "folder title sync failed (non-blocking)",
						"orgID", org.OrgID64, "folderUID", folderUID)
					vars.RecordTenantError(org.Name, syncErr)
				}
			}
		}
		if _, failed := failedFolders[folderUID]; failed {
			continue
		}

		eligible++

		// Claim the UID for orphan protection BEFORE the model is built: the sweep
		// runs regardless of these errors, so a build failure would otherwise make
		// this dashboard's live copy look like an orphan.
		dashUID := extractDashboardUID(source)
		if dashUID != "" {
			expectedUIDs[org.OrgID64][dashUID] = struct{}{}
		}

		log.Info("build model", "resource", source.Name, "folderUID", folderUID)
		req, dashExists, err := r.buildDashboardModel(ctx, source, vars, folderUID, org)

		if err != nil {
			log.Error(err, "failed to build dashboard model from GrafanaDashboard resource", "resource", source.Name)
			vars.RecordTenantError(org.Name, err)
			wrapped := fmt.Errorf("org %s: buildModel: %w", org.Name, err)
			// buildDashboardModel also reads from Grafana, so only a definitional
			// failure may be treated as non-fatal.
			if isDashboardContentError(err) {
				res.contentErrs = append(res.contentErrs, wrapped)
				r.reportDashboardContentProblem(source, err)
			} else {
				res.apiErrs = append(res.apiErrs, wrapped)
			}
			continue
		}

		if dashUID == "" {
			e := fmt.Errorf("dashboard %s has no UID; set spec.customUID or add a uid field in spec.json", source.Name)
			log.Error(e, "skipping dashboard without UID", "resource", source.Name, "tenant", org.Name)
			vars.RecordTenantError(org.Name, e)
			res.contentErrs = append(res.contentErrs, fmt.Errorf("org %s: %w", org.Name, e))
			r.reportDashboardContentProblem(source, e)
			continue
		}

		hash, hashErr := computeDashboardHash(req)
		if hashErr != nil {
			log.Error(hashErr, "failed to compute dashboard hash, will sync anyway",
				"resource", source.Name, "tenant", org.Name)
		}

		cacheKey := fmt.Sprintf("%s:%d:%s", crKey, org.OrgID64, dashUID)
		if hashErr == nil && dashExists && r.hashCache[cacheKey] == hash {
			log.V(1).Info("dashboard unchanged, skipping sync",
				"resource", source.Name, "tenant", org.Name)
			res.progressed = true // already current: proof the org is reachable
			continue
		}

		log.Info("sync dashboard in Grafana", "tenant", org.Name, "resource", source.Name)
		payload, err := r.apiClient.CreateUpdateDashboardInOrg(ctx, org.OrgID64, req)
		if err != nil {
			log.Error(err, "failed to sync dashboard in Grafana", "tenant", org.Name)
			vars.RecordTenantError(org.Name, err)
			res.apiErrs = append(res.apiErrs, fmt.Errorf("org %s: syncDashboard: %w", org.Name, err))
			continue
		}
		if payload.Status != grafanaSuccessResponse {
			e := fmt.Errorf("error creating dashboard, status was %v", payload.Status)
			log.Error(e, "failed to sync dashboard in Grafana", "tenant", org.Name)
			vars.RecordTenantError(org.Name, e)
			res.apiErrs = append(res.apiErrs, fmt.Errorf("org %s: %w", org.Name, e))
			continue
		}
		res.progressed = true

		if hashErr == nil {
			if r.hashCache == nil {
				r.hashCache = map[string]string{}
			}
			r.hashCache[cacheKey] = hash
		}
	}
	// Nothing to push is not a failure — but a folder error skips its dashboards
	// before they are counted, so it must not be mistaken for an idle org.
	if eligible == 0 && len(res.apiErrs) == 0 {
		res.progressed = true
	}
	return res
}

// viewScopeRecheckInterval bounds how often the purge re-lists a tenant org.
// Absence of a copy is never latched (the search index can lag), so this is what
// keeps "keep looking" from meaning "look every 10 seconds".
const viewScopeRecheckInterval = time.Minute

// purgeViewBoundTenantCopies deletes the tenant-org copy of each aggregate-view
// dashboard, addressed directly by UID. The orphan sweep cannot do it: that sweep
// searches only folders still managed this cycle, so excluding the last managed
// dashboard from an org hides its stale copy entirely.
//
// Deletes only dashboards carrying the operator's managed tag, so a hand-made
// dashboard sharing the UID is never touched. Latched per (org, UID), so the cost
// is one read per transition rather than one per reconcile.
func (r *DashboardsReconciler) purgeViewBoundTenantCopies(
	ctx context.Context,
	cr *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
	viewBoundUIDs map[string]string,
) {
	if len(viewBoundUIDs) == 0 {
		return
	}
	log := logf.FromContext(ctx).WithName("Dashboards.viewScopePurge")
	// Zero-value safe: this type is also built bare, and a nil map write panics.
	if r.viewScopePurged == nil {
		r.viewScopePurged = map[string]struct{}{}
	}
	if r.viewScopeChecked == nil {
		r.viewScopeChecked = map[string]time.Time{}
	}
	crKey := cr.Namespace + "/" + cr.Name
	for _, org := range vars.Organisations {
		if org == nil || org.OrgID64 <= 0 || org.Status == extv1alpha1.TenantOrgStatusAggregated {
			continue
		}
		// Presence comes from the org LISTING, never a GET-by-UID: the shared client
		// logs every non-2xx as an ERROR with a stack trace, so probing made the
		// normal case ("no copy exists") look like a failure in the log.
		pending := false
		for uid := range viewBoundUIDs {
			if _, done := r.viewScopePurged[fmt.Sprintf("%s/%d/%s", crKey, org.OrgID64, uid)]; !done {
				pending = true
				break
			}
		}
		if !pending {
			continue
		}
		orgKey := fmt.Sprintf("%s/%d", crKey, org.OrgID64)
		if last, seen := r.viewScopeChecked[orgKey]; seen && time.Since(last) < viewScopeRecheckInterval {
			continue
		}
		present, listErr := r.listDashboardUIDsInOrg(ctx, org.OrgID64)
		if listErr == nil {
			r.viewScopeChecked[orgKey] = time.Now()
		}
		if listErr != nil {
			log.Error(listErr, "could not list dashboards while checking for tenant-org copies; retrying next cycle",
				"tenant", org.Name)
			continue
		}
		for uid, crName := range viewBoundUIDs {
			key := fmt.Sprintf("%s/%d/%s", crKey, org.OrgID64, uid)
			if _, done := r.viewScopePurged[key]; done {
				continue
			}
			if _, there := present[uid]; !there {
				// NOT latched: the listing comes from Grafana's search index, which
				// can lag a write. Re-checked on the next interval.
				continue
			}
			// Present, so this GET returns 200 — the tag check stays authoritative
			// (search hits do not always carry tags) without ever provoking a 404.
			existing, err := r.apiClient.GetDashboardInOrg(ctx, org.OrgID64, uid)
			if err != nil {
				log.Error(err, "could not read a tenant-org copy of an aggregate-view dashboard; retrying next cycle",
					"resource", crName, "tenant", org.Name)
				continue
			}
			if existing == nil || !detailHasManagedTag(existing) {
				log.Info("leaving a tenant-org dashboard alone: it is not operator-managed",
					"resource", crName, "tenant", org.Name, "uid", uid)
				r.viewScopePurged[key] = struct{}{}
				continue
			}
			if _, err := r.apiClient.DeleteDashboardInOrg(ctx, org.OrgID64, uid); err != nil && !api.IsNotFoundErr(err) {
				log.Error(err, "failed to remove the tenant-org copy of an aggregate-view dashboard; retrying next cycle",
					"resource", crName, "tenant", org.Name)
				continue
			}
			log.Info("removed the tenant-org copy of an aggregate-view dashboard (view-only scope)",
				"resource", crName, "tenant", org.Name, "uid", uid)
			r.viewScopePurged[key] = struct{}{}
		}
	}
}

// listDashboardUIDsInOrg returns the UIDs of every dashboard in an org, paging
// through the search API so a large org is not silently truncated.
func (r *DashboardsReconciler) listDashboardUIDsInOrg(ctx context.Context, orgID int64) (map[string]struct{}, error) {
	out := map[string]struct{}{}
	const limit = 1000
	for page := 1; ; page++ {
		hits, err := r.apiClient.SearchInOrg(ctx, orgID, api.NewGrafanaSearchParams().
			WithType(api.GrafanaSearchTypeDashboard).WithLimit(limit).WithPage(page))
		if err != nil {
			return nil, err
		}
		added := 0
		for _, h := range hits {
			if h != nil && h.UID != "" {
				if _, seen := out[h.UID]; !seen {
					added++
				}
				out[h.UID] = struct{}{}
			}
		}
		if len(hits) < limit {
			return out, nil
		}
		if added == 0 {
			// Full page, nothing new → the server ignored `page`. Stop rather than
			// loop forever (same guard as searchAllPagesInOrg).
			logf.FromContext(ctx).WithName("Dashboards.viewScope").Info(
				"WARNING: search returned a full page with no new hits; server may not honor page pagination — results truncated",
				"orgID", orgID)
			return out, nil
		}
	}
}

// announceAggregateViewScope emits one latched Warning per opted-in dashboard.
// Latched per (CR, dashboard) so it fires on the transition rather than every
// reconcile; un-annotating clears the latch so a re-annotation re-announces.
func (r *DashboardsReconciler) announceAggregateViewScope(ctx context.Context, cr *extv1alpha1.Grafana, dashboards []*grafanav1beta1.GrafanaDashboard) {
	if !gitOpsViewEnabled(cr) {
		return
	}
	log := logf.FromContext(ctx).WithName("Dashboards")
	if r.scopeAnnounced == nil {
		r.scopeAnnounced = map[string]struct{}{}
	}
	crKey := cr.Namespace + "/" + cr.Name
	for _, source := range dashboards {
		if source == nil {
			continue
		}
		key := crKey + "/" + source.Name
		if !isAggregateViewDashboard(source.GetAnnotations()) {
			// Present and explicitly NOT opted in: forget the announcement so
			// re-annotating announces again. Absence is NOT un-annotation — a CR that
			// transiently drops out of the listing would re-announce on every flap.
			delete(r.scopeAnnounced, key)
			// Forget the purge too, so re-annotating removes the copies the tenant
			// path has just recreated.
			if uid := extractDashboardUID(source); uid != "" {
				prefix := crKey + "/"
				suffix := "/" + uid
				for k := range r.viewScopePurged {
					if strings.HasPrefix(k, prefix) && strings.HasSuffix(k, suffix) {
						delete(r.viewScopePurged, k)
					}
				}
			}
			continue
		}
		if _, done := r.scopeAnnounced[key]; done {
			continue
		}
		r.scopeAnnounced[key] = struct{}{}
		log.Info("dashboard is aggregate-view scoped; not synced to tenant orgs, and any copy there is removed",
			"resource", source.Name)
		if r.recorder != nil {
			r.recorder.Eventf(cr, corev1.EventTypeWarning, "GitOpsViewDashboardScopeChanged",
				"dashboard %q is annotated for aggregate views (view-only): it is no longer synced to tenant orgs, and any copy already there is removed",
				source.Name)
		}
	}
}

func (r *DashboardsReconciler) getSynchronizedDashboards(ctx context.Context, cr *extv1alpha1.Grafana) ([]*grafanav1beta1.GrafanaDashboard, error) {
	log := logf.FromContext(ctx).WithName("getSynchronizedDashboards")
	var err error

	dashboardList := &grafanav1beta1.GrafanaDashboardList{}
	opts := []client.ListOption{
		client.InNamespace(cr.Spec.Server.Namespace),
	}
	err = r.client.List(ctx, dashboardList, opts...)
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
			syncMsg := ""
			syncReason := ""
			for _, condition := range ds.Status.Conditions {
				if condition.Type == "DashboardSynchronized" {
					syncMsg = condition.Message
					syncReason = condition.Reason
					break
				}
			}
			log.Info("skipping dashboard: not synchronized by Grafana Operator",
				"resource", ds.Name,
				"reason", syncReason,
				"message", syncMsg,
				"folderUID", ds.Spec.FolderUID,
				"folderRef", ds.Spec.FolderRef,
			)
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
func (r *DashboardsReconciler) buildProtectedUIDs(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) (map[int64]map[string]struct{}, map[string]string, error) {
	log := logf.FromContext(ctx).WithName("buildProtectedUIDs")

	eligibleDash, eligibleErr := r.getEligibleDashboards(ctx, cr)
	if eligibleErr != nil {
		return nil, nil, fmt.Errorf("failed to list eligible dashboards for orphan protection: %w", eligibleErr)
	}

	// viewBoundUIDs maps a base dashboard UID to the CR name of an aggregate-view
	// dashboard. Those CRs are deliberately NOT protected in tenant orgs — being
	// view-only, their tenant-org copies must go — but the removal is announced
	// rather than silent, so a retrofit does not look like data loss.
	viewBoundUIDs := map[string]string{}
	protectedUIDs := make(map[int64]map[string]struct{})
	for _, org := range vars.Organisations {
		if org == nil || org.OrgID64 <= 0 {
			continue
		}
		protectedUIDs[org.OrgID64] = make(map[string]struct{})
		for _, source := range eligibleDash {
			uid := extractDashboardUID(source)
			if gitOpsViewEnabled(cr) && isAggregateViewDashboard(source.GetAnnotations()) {
				if uid != "" {
					viewBoundUIDs[uid] = source.Name
				}
				continue
			}
			if !shouldSyncForTenant(cr, source.GetAnnotations(), org.Name) {
				continue
			}
			if uid != "" {
				protectedUIDs[org.OrgID64][uid] = struct{}{}
			}
		}
	}
	log.V(1).Info("built dashboard orphan protection set", "orgCount", len(protectedUIDs), "viewBound", len(viewBoundUIDs))
	return protectedUIDs, viewBoundUIDs, nil
}

// ensureFolderInOrg checks whether the given folder exists in the Grafana org
// and creates it when missing. Returns the existing folder when found so the
// caller can pass it to syncFolderTitle; returns nil when newly created (the
// creation path already sets the correct title). When folderTitle is empty
// (FolderUID path), the title is expected to exist in the main Grafana org
// (ID 1); falls back to the folder UID as title if not found.
func (r *DashboardsReconciler) ensureFolderInOrg(ctx context.Context, orgID int64, folderUID, folderTitle string) (*api.GrafanaFolder, error) {
	log := logf.FromContext(ctx).WithName("ensureFolderInOrg")
	existing, err := r.apiClient.GetFolderInOrg(ctx, orgID, folderUID)
	if err != nil {
		if api.IsNotFoundErr(err) {
			if folderTitle == "" {
				if mainFolder, mErr := r.apiClient.GetFolderInOrg(ctx, 1, folderUID); mErr == nil {
					folderTitle = mainFolder.Title
				} else {
					log.Info("folder not found in main org, using UID as title", "folderUID", folderUID)
					folderTitle = folderUID
				}
			}
			payload := map[string]any{
				"uid":   folderUID,
				"title": folderTitle,
			}
			if _, err := r.apiClient.CreateFolderInOrg(ctx, orgID, payload); err != nil {
				return nil, fmt.Errorf("creating folder %s in org %d: %w", folderUID, orgID, err)
			}
			return nil, nil
		}
		return nil, fmt.Errorf("getting folder %s in org %d: %w", folderUID, orgID, err)
	}
	return existing, nil
}

// syncFolderTitle compares the existing folder title with the desired title and
// updates via API if they differ. Returns an error on failure so the caller can
// record it as a non-fatal tenant warning.
func (r *DashboardsReconciler) syncFolderTitle(ctx context.Context, orgID int64, folderUID, desiredTitle string, existing *api.GrafanaFolder) error {
	log := logf.FromContext(ctx).WithName("syncFolderTitle")
	if existing == nil {
		return nil
	}
	if desiredTitle == "" {
		mainFolder, err := r.apiClient.GetFolderInOrg(ctx, 1, folderUID)
		if err != nil {
			return fmt.Errorf("resolving folder title from main org for %s: %w", folderUID, err)
		}
		desiredTitle = mainFolder.Title
	}
	if existing.Title == desiredTitle {
		return nil
	}
	log.Info("folder title changed, updating",
		"orgID", orgID, "folderUID", folderUID,
		"oldTitle", existing.Title, "newTitle", desiredTitle)
	payload := map[string]any{
		"title":     desiredTitle,
		"version":   existing.Version,
		"overwrite": true,
	}
	if _, err := r.apiClient.UpdateFolderInOrg(ctx, orgID, folderUID, payload); err != nil {
		return fmt.Errorf("updating folder title %s in org %d: %w", folderUID, orgID, err)
	}
	return nil
}

// cleanupHashCache removes stale entries from the reconciler's hashCache
// for orgs/dashboards that were not seen during this reconcile cycle.
// Only entries belonging to the given crKey are considered; other CRs'
// entries are preserved.
func (r *DashboardsReconciler) cleanupHashCache(crKey string, expectedUIDs map[int64]map[string]struct{}) {
	validKeys := make(map[string]struct{})
	for orgID, uidSet := range expectedUIDs {
		for uid := range uidSet {
			validKeys[fmt.Sprintf("%s:%d:%s", crKey, orgID, uid)] = struct{}{}
		}
	}
	prefix := crKey + ":"
	for key := range r.hashCache {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if _, ok := validKeys[key]; !ok {
			delete(r.hashCache, key)
		}
	}
}

// isDefaultFolderUID returns true if the folder UID matches the operator's
// auto-generated default folder pattern (org-N-default) where N is numeric.
func isDefaultFolderUID(uid string) bool {
	if !strings.HasPrefix(uid, "org-") || !strings.HasSuffix(uid, "-default") {
		return false
	}
	mid := uid[4 : len(uid)-8] // strip "org-" and "-default"
	if mid == "" {
		return false
	}
	for _, c := range mid {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// mergeManagedFolderUIDs adds non-default folder UIDs into cr.Status.ManagedFolderUIDs.
func mergeManagedFolderUIDs(cr *extv1alpha1.Grafana, foldersByOrg map[int64]map[string]struct{}) {
	existing := make(map[string]struct{}, len(cr.Status.ManagedFolderUIDs))
	for _, uid := range cr.Status.ManagedFolderUIDs {
		existing[uid] = struct{}{}
	}
	for _, folders := range foldersByOrg {
		for uid := range folders {
			if isDefaultFolderUID(uid) {
				continue
			}
			if _, ok := existing[uid]; !ok {
				existing[uid] = struct{}{}
				cr.Status.ManagedFolderUIDs = append(cr.Status.ManagedFolderUIDs, uid)
			}
		}
	}
}

// removeManagedFolderUID removes a single folder UID from cr.Status.ManagedFolderUIDs.
func removeManagedFolderUID(cr *extv1alpha1.Grafana, uid string) {
	for i, existing := range cr.Status.ManagedFolderUIDs {
		if existing == uid {
			cr.Status.ManagedFolderUIDs = append(cr.Status.ManagedFolderUIDs[:i], cr.Status.ManagedFolderUIDs[i+1:]...)
			return
		}
	}
}

// extractDashboardUID returns the dashboard UID from a GrafanaDashboard CR,
// preferring CustomUID and falling back to the uid field in the JSON spec.
func extractDashboardUID(source *grafanav1beta1.GrafanaDashboard) string {
	if source.Spec.CustomUID != "" {
		return source.Spec.CustomUID
	}
	if source.Spec.JSON != "" {
		if parsed, err := ajson.Unmarshal([]byte(source.Spec.JSON)); err == nil && parsed.HasKey("uid") {
			if uidNode, err := parsed.GetKey("uid"); err == nil {
				if uid, err := uidNode.GetString(); err == nil {
					return uid
				}
			}
		}
	}
	return ""
}

func (r *DashboardsReconciler) buildDashboardModel(ctx context.Context, cr *grafanav1beta1.GrafanaDashboard, vars *extv1alpha1.OperatorReconcileVars, folderUID string, org *extv1alpha1.TenantOrg) (*api.GrafanaDashboardRequest, bool, error) {
	log := logf.FromContext(ctx).WithName("buildDashboardModel")

	if folderUID == "" {
		return nil, false, fmt.Errorf("folderUID cannot be empty for dashboard %s", cr.Name)
	}

	jsonRoot, err := ajson.Unmarshal([]byte(cr.Spec.JSON))
	if err != nil {
		e := contentErr("parsing marshaled json as abstract json: %w", err)
		log.Error(e, "failed to parse marshaled json as abstract json", "resource", cr.Name)
		return nil, false, e
	}

	log.Info("update model for tenant", "org", org, "resource", cr.Name, "folderUID", folderUID)
	err = r.changeTenant(ctx, jsonRoot, cr, vars, org.Name)
	if err != nil {
		log.Error(err, "failed to update dashboard for tenant", "tenant", org.Name, "resource", cr.Name)
		// changeTenant only walks and rewrites the dashboard JSON — it makes no
		// Grafana calls — so a failure here is the definition's, not the server's.
		return nil, false, dashboardContentError{err: err}
	}

	var (
		uid       string
		remoteUID string
		title     string
	)
	if jsonRoot.HasKey("uid") {
		uidStr, err := jsonRoot.MustKey("uid").GetString()
		if err != nil {
			return nil, false, contentErr("dashboard %s has invalid uid type: %w", cr.Name, err)
		}
		uid = uidStr
		remoteUID = uid
	}
	if jsonRoot.HasKey("title") {
		titleStr, err := jsonRoot.MustKey("title").GetString()
		if err != nil {
			return nil, false, contentErr("dashboard %s has invalid title type: %w", cr.Name, err)
		}
		title = titleStr
	}

	if cr.Spec.CustomUID == "" {
		log.V(1).Info(".spec.uid empty, verifying uid has not changed using search")

		remoteUID, err = r.Exists(ctx, org.OrgID64, uid, title, folderUID)
		if err != nil {
			return nil, false, err
		}
	}

	dashWithMeta, err := r.apiClient.GetDashboardInOrg(ctx, org.OrgID64, remoteUID)
	if err != nil {
		if api.IsNotFoundErr(err) {
			log.Info("dashboard not found in org, will create", "orgID", org.OrgID64, "uid", remoteUID)
			dashWithMeta = nil
		} else {
			// fall back to openapi-style error handling
			var notFound *dashboards.GetDashboardByUIDNotFound
			if !errors.As(err, &notFound) {
				return nil, false, err
			}
			log.Info("dashboard not found in org (openapi error), will create", "orgID", org.OrgID64, "uid", remoteUID)
			dashWithMeta = nil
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

		_, err := r.apiClient.DeleteDashboardInOrg(ctx, org.OrgID64, remoteUID)
		if err != nil {
			if api.IsNotFoundErr(err) {
				// not found is fine; nothing to delete
				log.Info("dashboard not found during delete; ignoring", "uid", uid, "orgID", org.OrgID64)
			} else {
				return nil, false, err
			}
		}
		exists = false
	}

	// Remove status field if exists
	// as it is not part of the models.DataSource
	// and will cause deserialization to fail
	if jsonRoot.HasKey("status") {
		status, err := jsonRoot.GetKey("status")
		if err != nil {
			e := fmt.Errorf("getting status field: %w", err)
			log.Error(e, "failed to get status field", "resource", cr.Name)
			return nil, false, e
		}
		if err = status.Delete(); err != nil {
			e := fmt.Errorf("deleting status field from dashboard model: %w", err)
			log.Error(e, "failed to delete status field", "resource", cr.Name)
			return nil, false, e
		}
	}

	// remove id field so Grafana creates a new dashboard in the tenant org
	if jsonRoot.HasKey("id") {
		idNode, err := jsonRoot.GetKey("id")
		if err != nil {
			e := fmt.Errorf("getting id field: %w", err)
			log.Error(e, "failed to get id field", "resource", cr.Name)
			return nil, false, e
		}
		if err = idNode.Delete(); err != nil {
			log.Error(err, "failed to delete id field", "resource", cr.Name)
			return nil, false, err
		}
	}

	// Tag as operator-managed so tenant-org orphan cleanup can tell this
	// dashboard apart from user ClickOps content (which is never tagged and
	// therefore never deleted). See cleanupOrphanDashboards.
	if err := addManagedTag(jsonRoot); err != nil {
		e := fmt.Errorf("tagging dashboard as operator-managed: %w", err)
		log.Error(e, "failed to add managed tag", "resource", cr.Name)
		return nil, false, e
	}

	newBytes, err := ajson.Marshal(jsonRoot)
	if err != nil {
		e := fmt.Errorf("encoding expanded dashboard model as json: %w", err)
		log.Error(e, "failed to encode expanded dashboard model as json", "resource", cr.Name)
		return nil, false, e
	}

	res := &api.GrafanaDashboardRequest{}
	if err := json.Unmarshal(newBytes, &res.Dashboard); err != nil {
		e := fmt.Errorf("deserializing expanded dashboard model from json: %w", err)
		log.Error(e, "failed to deserialize expanded dashboard model from json", "resource", cr.Name)
		return nil, false, e
	}

	res.Message = "Synced by Grafana Extension Operator"
	res.FolderUID = folderUID
	res.Overwrite = true
	res.OrgID = org.OrgID64

	return res, exists, nil
}

func (r *DashboardsReconciler) changeTenant(ctx context.Context, jsonRoot *ajson.Node, source *grafanav1beta1.GrafanaDashboard, vars *extv1alpha1.OperatorReconcileVars, orgName string) error {
	// 1. Process panels and their targets
	if jsonRoot.HasKey("panels") {
		panels, err := jsonRoot.JSONPath("$.panels[*]")
		if err != nil {
			return fmt.Errorf("getting panels from json: %w", err)
		}
		for _, panel := range panels {
			if err := r.replaceDatasourceRef(ctx, panel, vars, orgName); err != nil {
				return fmt.Errorf("replacing panel datasource for %s: %w", source.Name, err)
			}
			if panel.HasKey("targets") {
				targetsNode, err := panel.GetKey("targets")
				if err != nil {
					return fmt.Errorf("getting targets from panel: %w", err)
				}
				if targetsNode.Type() == ajson.Array {
					for i := 0; i < targetsNode.Size(); i++ {
						target, err := targetsNode.GetIndex(i)
						if err != nil {
							return fmt.Errorf("getting target %d: %w", i, err)
						}
						if err := r.replaceDatasourceRef(ctx, target, vars, orgName); err != nil {
							return fmt.Errorf("replacing target datasource for %s: %w", source.Name, err)
						}
					}
				}
			}
		}
	}

	// 2. Process templating variable datasources
	if jsonRoot.HasKey("templating") {
		templating, err := jsonRoot.GetKey("templating")
		if err != nil {
			return fmt.Errorf("getting templating: %w", err)
		}
		if templating.HasKey("list") {
			listNode, err := templating.GetKey("list")
			if err != nil {
				return fmt.Errorf("getting templating list: %w", err)
			}
			if listNode.Type() == ajson.Array {
				for i := 0; i < listNode.Size(); i++ {
					item, err := listNode.GetIndex(i)
					if err != nil {
						return fmt.Errorf("getting templating item %d: %w", i, err)
					}
					if err := r.replaceDatasourceRef(ctx, item, vars, orgName); err != nil {
						return fmt.Errorf("replacing templating datasource for %s: %w", source.Name, err)
					}
				}
			}
		}
	}

	return nil
}

// replaceDatasourceRef replaces the datasource UID in a node's "datasource" field
// with the tenant-scoped UID (baseUID-orgName).
// Skips string-format refs ("-- Grafana --", "${DS_...}", etc).
func (r *DashboardsReconciler) replaceDatasourceRef(ctx context.Context, node *ajson.Node, vars *extv1alpha1.OperatorReconcileVars, orgName string) error {
	if !node.HasKey("datasource") {
		return nil
	}
	ds, err := node.GetKey("datasource")
	if err != nil {
		return fmt.Errorf("getting datasource: %w", err)
	}
	// Skip string-format refs ("-- Grafana --", "${DS_PROMETHEUS}", etc.)
	if ds.Type() != ajson.Object {
		return nil
	}
	if !ds.HasKey("type") || !ds.HasKey("uid") {
		return nil
	}
	log := logf.FromContext(ctx).WithName("replaceDatasourceRef")
	typeNode, err := ds.GetKey("type")
	if err != nil {
		log.V(1).Info("skipping datasource ref: failed to get type key", "error", err)
		return nil
	}
	typeStr, err := typeNode.GetString()
	if err != nil {
		log.V(1).Info("skipping datasource ref: type is not a string", "error", err)
		return nil
	}
	uidNode, err := ds.GetKey("uid")
	if err != nil {
		log.V(1).Info("skipping datasource ref: failed to get uid key", "error", err)
		return nil
	}
	uidStr, err := uidNode.GetString()
	if err != nil {
		log.V(1).Info("skipping datasource ref: uid is not a string", "error", err)
		return nil
	}

	// Already tenant-scoped — nothing to do. Natural clones carry the
	// "-<tenant>" suffix; the hash-compressed clone (long tenant names) is
	// recognised by matching it back to a known base datasource.
	if strings.HasSuffix(uidStr, "-"+orgName) {
		return nil
	}
	if base, ok := tenantDatasourceBaseUID(uidStr, orgName, vars.Datasources); ok && base != uidStr {
		return nil
	}

	// Direct match: base UID is a managed datasource — apply tenant scope.
	if _, ok := vars.Datasources[uidStr]; ok {
		tenantUID := deriveTenantDatasourceUID(uidStr, orgName)
		return ds.SetObject(map[string]*ajson.Node{
			"type": ajson.StringNode("", typeStr),
			"uid":  ajson.StringNode("", tenantUID),
		})
	}

	// Fallback: match by type when UID is unknown
	var candidates []string
	for uid, dsType := range vars.Datasources {
		if dsType == typeStr {
			candidates = append(candidates, uid)
		}
	}

	if len(candidates) != 1 {
		if len(candidates) > 1 {
			log.Info("multiple datasources match type, skipping UID replacement — dashboard may reference wrong datasource", "type", typeStr, "originalUID", uidStr, "candidates", candidates)
		}
		return nil
	}

	tenantUID := deriveTenantDatasourceUID(candidates[0], orgName)
	return ds.SetObject(map[string]*ajson.Node{
		"type": ajson.StringNode("", typeStr),
		"uid":  ajson.StringNode("", tenantUID),
	})
}

// detectDuplicateDashboards finds dashboards with duplicate UIDs,
// keeps the oldest CR (by CreationTimestamp), and records errors for newer duplicates.
// Returns a set of CR names that should be skipped during sync.
func detectDuplicateDashboards(ctx context.Context, dashboards []*grafanav1beta1.GrafanaDashboard, vars *extv1alpha1.OperatorReconcileVars) map[string]struct{} {
	log := logf.FromContext(ctx).WithName("detectDuplicateDashboards")

	type seenEntry struct {
		crName    string
		createdAt metav1.Time
	}
	seenUIDs := map[string]seenEntry{}
	skippedCRs := map[string]struct{}{}

	for _, source := range dashboards {
		uid := extractDashboardUID(source)
		if uid == "" {
			continue
		}
		if existing, ok := seenUIDs[uid]; ok {
			older, newer := existing.crName, source.Name
			if source.CreationTimestamp.Before(&existing.createdAt) {
				older, newer = source.Name, existing.crName
				seenUIDs[uid] = seenEntry{crName: source.Name, createdAt: source.CreationTimestamp}
			}
			skippedCRs[newer] = struct{}{}
			dupErr := fmt.Errorf("duplicate dashboard UID %q: GrafanaDashboard %q conflicts with older %q — skipping the newer CR", uid, newer, older)
			log.Error(dupErr, "duplicate dashboard UID detected")
			vars.RecordTenantError(newer, dupErr)
		} else {
			seenUIDs[uid] = seenEntry{crName: source.Name, createdAt: source.CreationTimestamp}
		}
	}

	return skippedCRs
}

// runOrphanCleanup builds the expected-folder set, runs dashboard orphan
// cleanup, then runs folder orphan cleanup.
func (r *DashboardsReconciler) runOrphanCleanup(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, foldersByOrg map[int64]map[string]struct{}, protectedUIDs map[int64]map[string]struct{}, viewBoundUIDs map[string]string) {
	log := logf.FromContext(ctx).WithName("Dashboards")

	// Aggregate-view orgs are owned by AggregatedViewsReconciler; skip them here
	// (matches the sync loop and datasource cleanup). Otherwise we waste O(users ×
	// folders) API probes and, worse, strip live tenant folder UIDs out of
	// ManagedFolderUIDs when they're probed in the wrong (aggregate) org.
	tenantOrgs := make([]*extv1alpha1.TenantOrg, 0, len(vars.Organisations))
	for _, org := range vars.Organisations {
		if org == nil || org.OrgID64 <= 0 || org.Status == extv1alpha1.TenantOrgStatusAggregated {
			continue
		}
		tenantOrgs = append(tenantOrgs, org)
	}

	cleanupFolders := make(map[int64]map[string]struct{})
	protectedFolders := make(map[int64]map[string]struct{})
	for _, org := range tenantOrgs {
		defaultUID := fmt.Sprintf("org-%d-default", org.OrgID64)
		cleanupFolders[org.OrgID64] = map[string]struct{}{defaultUID: {}}
		protectedFolders[org.OrgID64] = map[string]struct{}{defaultUID: {}}
		for uid := range foldersByOrg[org.OrgID64] {
			cleanupFolders[org.OrgID64][uid] = struct{}{}
			protectedFolders[org.OrgID64][uid] = struct{}{}
		}
		for _, uid := range cr.Status.ManagedFolderUIDs {
			cleanupFolders[org.OrgID64][uid] = struct{}{}
		}
	}

	// Enhance both sets from ALL eligible dashboards (even temporarily
	// unhealthy ones). cleanupFolders gets every folder UID for every org
	// (broad dashboard search). protectedFolders only adds the folder for
	// orgs where the dashboard is targeted (per scaffolding annotations).
	// If any folder UID resolution fails, skip folder cleanup entirely.
	skipFolderCleanup := false
	if eligibleDash, eligErr := r.getEligibleDashboards(ctx, cr); eligErr == nil {
		for _, source := range eligibleDash {
			uid, _, folderErr := getFolderUID(ctx, r.client, source)
			if folderErr != nil {
				log.Error(folderErr, "skipping folder orphan cleanup: transient error resolving folder UID",
					"dashboard", source.Name)
				skipFolderCleanup = true
				break
			}
			if uid != "" {
				for _, org := range tenantOrgs {
					cleanupFolders[org.OrgID64][uid] = struct{}{}
					if shouldSyncForTenant(cr, source.GetAnnotations(), org.Name) {
						protectedFolders[org.OrgID64][uid] = struct{}{}
					}
				}
			}
		}
	} else {
		log.Error(eligErr, "skipping folder orphan cleanup: cannot build folder protection set")
		skipFolderCleanup = true
	}

	r.cleanupOrphanDashboards(ctx, tenantOrgs, cleanupFolders, protectedUIDs, viewBoundUIDs)

	if !skipFolderCleanup {
		r.cleanupOrphanFolders(ctx, cr, tenantOrgs, cleanupFolders, protectedFolders)
	}
}

// managedDashboardTag marks a dashboard as operator-created. Tenant-org orphan
// cleanup only deletes dashboards carrying this tag, so a user's ClickOps
// dashboards — which never carry it — are never removed by the operator, in any
// folder. The marker lives on the dashboard in Grafana (returned by
// search), so it needs no state in the CR status and survives operator restarts.
const managedDashboardTag = "mto-grafana-managed"

// addManagedTag ensures the dashboard JSON's "tags" array contains
// managedDashboardTag: it creates the array when absent, replaces a malformed
// (non-array) tags value, and is a no-op when the tag is already present.
// The existing array is rebuilt from freshly materialised nodes rather than
// appended in place — appending to a lazily-parsed ajson array does not persist.
func addManagedTag(root *ajson.Node) error {
	if !root.HasKey("tags") {
		return root.AppendObject("tags",
			ajson.ArrayNode("", []*ajson.Node{ajson.StringNode("", managedDashboardTag)}))
	}
	tags, err := root.GetKey("tags")
	if err != nil {
		return fmt.Errorf("getting tags field: %w", err)
	}
	var values []*ajson.Node
	if tags.IsArray() {
		existing, arrErr := tags.GetArray()
		if arrErr != nil {
			return fmt.Errorf("reading tags array: %w", arrErr)
		}
		values = make([]*ajson.Node, 0, len(existing)+1)
		for _, t := range existing {
			s, sErr := t.GetString()
			if sErr != nil {
				continue // skip non-string entries (not valid Grafana tags)
			}
			if s == managedDashboardTag {
				return nil // already tagged — no-op
			}
			values = append(values, ajson.StringNode("", s))
		}
	}
	values = append(values, ajson.StringNode("", managedDashboardTag))
	if err := tags.Delete(); err != nil {
		return fmt.Errorf("replacing tags field: %w", err)
	}
	return root.AppendObject("tags", ajson.ArrayNode("", values))
}

// hasManagedTag reports whether a search hit carries the operator's managed tag,
// i.e. whether the operator created the dashboard. Untagged hits are user
// ClickOps content and must never be orphan-deleted.
// detailHasManagedTag is hasManagedTag for a fetched dashboard rather than a
// search hit. Both must agree on what "ours" means, or the purge could delete a
// user's own dashboard.
func detailHasManagedTag(d *api.GrafanaDashboard) bool {
	if d == nil {
		return false
	}
	for _, t := range d.Dashboard.Tags {
		if t == managedDashboardTag {
			return true
		}
	}
	return false
}

func hasManagedTag(hit *api.GrafanaSearchResult) bool {
	if hit == nil {
		return false
	}
	for _, t := range hit.Tags {
		if t == managedDashboardTag {
			return true
		}
	}
	return false
}

// cleanupOrphanDashboards removes dashboards from operator-managed folders
// that no longer correspond to any protected GrafanaDashboard CR. Only
// operator-created dashboards (carrying managedDashboardTag) are eligible for
// deletion; untagged ClickOps content is always preserved.
func (r *DashboardsReconciler) cleanupOrphanDashboards(ctx context.Context, orgs []*extv1alpha1.TenantOrg, foldersByOrg map[int64]map[string]struct{}, expectedUIDs map[int64]map[string]struct{}, viewBoundUIDs map[string]string) {
	log := logf.FromContext(ctx).WithName("cleanupOrphanDashboards")

	var deleted, failed int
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

		// Enumerate ALL pages first, then delete. Deleting inside the page loop
		// shifts the result window — each delete pulls later hits back into an
		// already-scanned offset range — so orphans past page 1 would be skipped
		// and linger (indefinitely under steady churn). Same delete-while-paginating
		// trap deleteOrphanDashboardsInFolder avoids.
		var all []*api.GrafanaSearchResult
		limit := 1000
		for page := 1; ; page++ {
			params := api.NewGrafanaSearchParams().
				WithType(api.GrafanaSearchTypeDashboard).
				WithFolderUIDs(folderList...).
				WithLimit(limit).
				WithPage(page)

			hits, err := r.apiClient.SearchInOrg(ctx, org.OrgID64, params)
			if err != nil {
				// Stop paginating and act on the pages read so far. Missing hits
				// simply defer to a later cycle — this sweep only ever deletes hits
				// it actually saw, so a partial read can under-delete but never
				// wrongly delete.
				orgLog.Error(err, "failed to search dashboards for orphan cleanup; acting on pages read so far")
				break
			}
			all = append(all, hits...)
			if len(hits) < limit {
				break
			}
		}

		for _, hit := range all {
			if _, ok := expected[hit.UID]; ok {
				continue
			}
			// Only reap operator-created dashboards. An untagged hit is user
			// ClickOps content that merely shares a managed folder — keep it
			// until the user deletes it themselves.
			if !hasManagedTag(hit) {
				continue
			}
			if crName, viewBound := viewBoundUIDs[hit.UID]; viewBound {
				// The user-facing announcement is made once per dashboard at decision
				// time (announceAggregateViewScope); this is the audit trail for the
				// specific org, and it must NOT re-event or the same transition is
				// reported twice — and only for whichever cleanup path happens to run.
				orgLog.Info("removing dashboard from tenant org: it is now an aggregate-view (view-only) dashboard",
					"resource", crName, "uid", hit.UID)
			}
			orgLog.Info("deleting orphaned dashboard", "uid", hit.UID, "title", hit.Title, "folderUID", hit.FolderUID)
			if _, err := r.apiClient.DeleteDashboardInOrg(ctx, org.OrgID64, hit.UID); err != nil {
				orgLog.Error(err, "failed to delete orphaned dashboard", "uid", hit.UID)
				failed++
			} else {
				deleted++
			}
		}
	}

	if deleted > 0 || failed > 0 {
		log.Info("orphan dashboard cleanup complete", "deleted", deleted, "failed", failed)
	}
}

// deleteOrphanDashboardsInFolder removes operator-created dashboards from an
// orphan folder and checks for sub-folders. Returns true if the folder is safe
// to delete. Untagged (user ClickOps) dashboards are never deleted; if any
// remain, the folder holds user content and must be kept too — so the
// function returns false without deleting the folder.
func (r *DashboardsReconciler) deleteOrphanDashboardsInFolder(ctx context.Context, orgID int64, folderUID string, orgLog logr.Logger) bool {
	// Enumerate ALL dashboards first, then act. Deleting while paginating shifts
	// the result window, so past one page an untagged (ClickOps) dashboard could
	// be skipped and the folder wrongly deleted with the user's content in it.
	var all []*api.GrafanaSearchResult
	page := 1
	limit := 1000
	for {
		params := api.NewGrafanaSearchParams().
			WithType(api.GrafanaSearchTypeDashboard).
			WithFolderUIDs(folderUID).
			WithLimit(limit).
			WithPage(page)
		hits, err := r.apiClient.SearchInOrg(ctx, orgID, params)
		if err != nil {
			orgLog.Error(err, "failed to search dashboards in orphan folder, skipping", "folderUID", folderUID)
			return false
		}
		all = append(all, hits...)
		if len(hits) < limit {
			break
		}
		page++
	}

	foundClickOps := false
	for _, hit := range all {
		// Never delete user ClickOps content (untagged). Its presence means the
		// folder is not the operator's to remove.
		if !hasManagedTag(hit) {
			orgLog.V(1).Info("keeping untagged (ClickOps) dashboard in orphan folder; folder retained",
				"uid", hit.UID, "title", hit.Title, "folderUID", folderUID)
			foundClickOps = true
			continue
		}
		orgLog.Info("deleting orphaned dashboard in orphan folder",
			"uid", hit.UID, "title", hit.Title, "folderUID", folderUID)
		if _, delErr := r.apiClient.DeleteDashboardInOrg(ctx, orgID, hit.UID); delErr != nil {
			orgLog.Error(delErr, "failed to delete dashboard in orphan folder, aborting folder deletion",
				"uid", hit.UID, "folderUID", folderUID)
			return false
		}
	}

	// A folder that still holds user ClickOps dashboards must not be deleted.
	if foundClickOps {
		return false
	}

	subParams := api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeFolder).
		WithFolderUIDs(folderUID).
		WithLimit(1)
	subHits, subErr := r.apiClient.SearchInOrg(ctx, orgID, subParams)
	if subErr != nil {
		orgLog.Error(subErr, "failed to check sub-folders, skipping deletion", "folderUID", folderUID)
		return false
	}
	if len(subHits) > 0 {
		orgLog.V(1).Info("orphan folder has sub-folders, skipping",
			"folderUID", folderUID)
		return false
	}
	return true
}

// cleanupOrphanFolders removes operator-managed folders that are no longer
// referenced. Folders in protectedFolders are skipped. After a folder is
// confirmed absent from all orgs, its UID is removed from status.
func (r *DashboardsReconciler) cleanupOrphanFolders(ctx context.Context, cr *extv1alpha1.Grafana, orgs []*extv1alpha1.TenantOrg, managedFolders, protectedFolders map[int64]map[string]struct{}) {
	log := logf.FromContext(ctx).WithName("cleanupOrphanFolders")

	type folderState struct {
		stillPresent bool
	}
	candidates := map[string]*folderState{}

	var deleted, failed int
	for _, org := range orgs {
		if org == nil || org.OrgID64 <= 0 {
			continue
		}
		orgLog := log.WithValues("tenant", org.Name, "orgID", org.OrgID64)

		managed := managedFolders[org.OrgID64]
		protected := protectedFolders[org.OrgID64]
		if protected == nil {
			protected = map[string]struct{}{}
		}

		for folderUID := range managed {
			if isDefaultFolderUID(folderUID) {
				continue
			}
			if _, ok := protected[folderUID]; ok {
				continue
			}

			if _, seen := candidates[folderUID]; !seen {
				candidates[folderUID] = &folderState{}
			}

			if _, err := r.apiClient.GetFolderInOrg(ctx, org.OrgID64, folderUID); err != nil {
				if !api.IsNotFoundErr(err) {
					orgLog.Error(err, "transient error checking folder, assuming still present", "folderUID", folderUID)
					candidates[folderUID].stillPresent = true
				}
				continue
			}

			// Delete orphan dashboards inside, check for sub-folders.
			if !r.deleteOrphanDashboardsInFolder(ctx, org.OrgID64, folderUID, orgLog) {
				candidates[folderUID].stillPresent = true
				continue // error or sub-folders present
			}

			orgLog.Info("deleting orphaned folder", "folderUID", folderUID)
			if _, delErr := r.apiClient.DeleteFolderInOrg(ctx, org.OrgID64, folderUID); delErr != nil {
				orgLog.Error(delErr, "failed to delete orphaned folder", "folderUID", folderUID)
				candidates[folderUID].stillPresent = true
				failed++
			} else {
				deleted++
			}
		}
	}

	// Remove fully-cleaned folder UIDs from the persistent status field.
	for uid, state := range candidates {
		if !state.stillPresent {
			removeManagedFolderUID(cr, uid)
		}
	}

	if deleted > 0 || failed > 0 {
		log.Info("orphan folder cleanup complete", "deleted", deleted, "failed", failed)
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
				return hit.UID, nil
			}
		}

		if len(hits) < limit {
			break
		}

		page++
	}

	return "", nil
}
