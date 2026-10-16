/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package grafana

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// sharedReconcileInput carries the shared-dashboard discovery results into the
// per-user reconcile. bundles is keyed by author login; complete is false when
// any author org was not fully read this cycle (activates m-s- deletion
// protection); enabled mirrors spec.aggregatedViews.shareUserDashboards.
type sharedReconcileInput struct {
	enabled  bool
	bundles  map[string]*sharedBundle
	complete bool
}

// reconcileOneUser ensures one user's aggregated-view org, membership,
// default-org, and pushes every tenant bundle they qualify for.
func (r *AggregatedViewsReconciler) reconcileOneUser(
	ctx context.Context,
	crKey string,
	vars *extv1alpha1.OperatorReconcileVars,
	user *api.GrafanaUser,
	tenantByOrgID map[int64]*extv1alpha1.TenantOrg,
	bundles map[string]*tenantBundle,
	unionTemplates []*unionTraceTemplate,
	prev extv1alpha1.AggregatedViewStatus,
	useMinTenantRole bool,
	shared sharedReconcileInput,
	viewInput gitOpsViewInput,
) *extv1alpha1.AggregatedViewStatus {
	log := logf.FromContext(ctx).WithName("AggregatedViews").
		WithValues("login", user.Login, "userID", user.ID)

	orgName := AggregatedViewOrgName(user.Login)

	userTenants, tenantRoles, currentRole, currentOrgID, err := r.resolveUserTenants(ctx, user, orgName, tenantByOrgID, bundles)
	if err != nil {
		log.Error(err, "failed to list user orgs")
		// Carry OrgName so org cleanup keeps this user's existing aggregate-view
		// org despite the transient failure — a flaky GetUserOrgs must not cause
		// the org (and its user content) to be deleted (org-level).
		return &extv1alpha1.AggregatedViewStatus{
			Login: user.Login, UserID: user.ID, OrgName: orgName,
			Phase: extv1alpha1.AggregatedViewPhaseFailed, Error: err.Error(),
		}
	}
	if len(userTenants) == 0 {
		if currentOrgID != 0 {
			r.purgeZeroTenantOrg(ctx, crKey, user.Login, currentOrgID, tenantByOrgID, shared)
		} else {
			delete(r.zeroTenantSince, zeroTenantKey(crKey, user.Login))
		}
		log.V(1).Info("user has no tenant org memberships; skipping aggregated view")
		return nil
	}
	// The user has tenants again — any zero-tenant observation was transient.
	delete(r.zeroTenantSince, zeroTenantKey(crKey, user.Login))

	aggregatedOrgID := currentOrgID
	if aggregatedOrgID == 0 {
		id, err := r.ensureAggregatedOrg(ctx, orgName, vars)
		if err != nil {
			log.Error(err, "failed to ensure aggregated-view org")
			return &extv1alpha1.AggregatedViewStatus{
				Login: user.Login, UserID: user.ID, OrgName: orgName, Phase: extv1alpha1.AggregatedViewPhaseFailed,
				Error: err.Error(),
			}
		}
		aggregatedOrgID = id
	}

	// Containment guard: only ever write into an aggregate-view org.
	// aggregatedOrgID is resolved by the "Aggregate View — <login>" name, so this
	// should always hold — but refuse loudly if a tenant org id ever slips through
	// rather than mirror content into (or add members to) a real tenant org.
	if _, isTenant := tenantByOrgID[aggregatedOrgID]; isTenant || !IsAggregatedViewOrgName(orgName) {
		err := fmt.Errorf("refusing to push mirrors: org %d (%q) is not an aggregate-view org", aggregatedOrgID, orgName)
		log.Error(err, "mirror containment guard tripped")
		return &extv1alpha1.AggregatedViewStatus{
			Login: user.Login, UserID: user.ID, OrgName: orgName, OrgID: aggregatedOrgID,
			Phase: extv1alpha1.AggregatedViewPhaseFailed, Error: err.Error(),
		}
	}

	desiredRole := aggregatedViewRoleFor(tenantRoles, useMinTenantRole)
	// justAdded is true ONLY when AddUserToOrg genuinely created the membership.
	// A 409 (the user is already a member — our currentRole read was stale)
	// reports false, so we never reset an existing member's chosen default org.
	justAdded, err := r.ensureUserMembershipDiff(ctx, aggregatedOrgID, user, desiredRole, currentRole)
	if err != nil {
		log.Error(err, "failed to ensure user membership in aggregated-view org")
		return &extv1alpha1.AggregatedViewStatus{
			Login: user.Login, UserID: user.ID, OrgName: orgName, OrgID: aggregatedOrgID,
			Phase: extv1alpha1.AggregatedViewPhaseFailed, Error: err.Error(),
		}
	}

	// Set the aggregated-view as default org only on the reconcile that actually
	// adds the user. Never afterwards (and never on a 409): doing so fights the
	// user when they manually switch to a tenant org (a refresh would snap back).
	if justAdded {
		if _, err := r.apiClient.SetUserUsingOrg(ctx, user.ID, aggregatedOrgID); err != nil {
			log.Error(err, "failed to set default org on first add (non-fatal)")
		}
	}

	expectedDSUIDs, expectedDashUIDs, expectedFolderUIDs, pushErrs := r.pushAllBundles(ctx, crKey, aggregatedOrgID, userTenants)

	// DashboardCount keeps its tenant-mirror-only meaning: capture it BEFORE
	// shared-copy UIDs merge into the expected set, so enabling
	// shareUserDashboards never redefines an existing status field.
	tenantDashboardCount := len(expectedDashUIDs)

	// Cross-tenant union datasource(s): one per Tempo template, scoped to this
	// user's tenants. Add their UIDs to the expected set *before* cleanup so the
	// existing m--prefix orphan sweep keeps them.
	unionUIDs, unionErrs := r.pushUnionTraceDatasources(ctx, aggregatedOrgID, userTenants, unionTemplates)
	for uid := range unionUIDs {
		expectedDSUIDs[uid] = struct{}{}
	}
	pushErrs = append(pushErrs, unionErrs...)

	sharedReceived := 0
	if shared.enabled {
		var sharedErrs []error
		sharedReceived, sharedErrs = r.pushSharedDashboards(ctx, crKey, aggregatedOrgID, user.Login,
			userTenants, shared.bundles, unionTemplates, expectedDashUIDs, expectedFolderUIDs)
		pushErrs = append(pushErrs, sharedErrs...)
	}

	// GitOps-defined view dashboards: resolved per user (union when they have two
	// or more in-scope tenants for a datasource, their own tenant's mirror when
	// they have one) and merged into the expected sets before cleanup runs.
	var viewResult gitOpsViewPushResult
	if viewInput.enabled {
		viewResult = r.pushGitOpsViewDashboards(ctx, crKey, aggregatedOrgID, user.Login,
			userTenants, viewInput, expectedDashUIDs, expectedFolderUIDs)
		pushErrs = append(pushErrs, viewResult.errs...)
	}

	// Only prune orphans when every tenant feeding this user's expected set was
	// read completely in phase 1. If any tenant's source read failed, the
	// expected set may be missing still-valid mirrors, and deleting them is the
	// aggregate-view wipe. Skip cleanup and degrade to PartialMirror.
	// Always reconcile mirror content: the self-heal (re-push of user-deleted
	// mirrors) is safe with any input. Only orphan DELETION is gated on complete
	// phase-1 reads — otherwise an incomplete expected set could wipe valid
	// mirrors, and skipping the whole pass would also disable self-heal
	// for every tenant on a single incomplete bundle.
	inputsTrustworthy := allBundlesComplete(userTenants)
	if !inputsTrustworthy {
		log.Info("incomplete phase-1 tenant reads: self-healing only, skipping orphan deletion")
	}
	// A failed dashboard LISTING (not an individual dashboard's build error) means
	// the view-template set may be missing still-valid entries, so their copies
	// would look like orphans. An individual build error needs no global freeze:
	// that template still marks its own UID expected.
	if viewInput.enabled && !viewInput.listingOK {
		inputsTrustworthy = false
		log.Info("dashboard listing unavailable for GitOps view templates: skipping orphan deletion this pass")
	}
	// protectShared defers deletion of the m-s- class only: an unreadable author
	// org must not wipe that author's copies from every recipient's view. Only
	// meaningful while the feature is on — with the flag off, m-s- orphans are
	// reaped by design (rollback semantics).
	protectShared := shared.enabled && !shared.complete
	r.cleanupOrphanMirrorContent(ctx, crKey, aggregatedOrgID, expectedDSUIDs, expectedDashUIDs, expectedFolderUIDs, inputsTrustworthy, protectShared)

	phase, errMsg := viewPhase(pushErrs, inputsTrustworthy, userTenants, protectShared, shared.bundles)

	tenantNames := make([]string, 0, len(userTenants))
	for _, t := range userTenants {
		tenantNames = append(tenantNames, t.tenant.Name)
	}
	// Sort for a stable status: userTenants follows GetUserOrgs order, which can
	// vary between reconciles; the element-wise status comparison would otherwise
	// see a "change" and churn LastSyncTime (and an etcd write) every cycle.
	sort.Strings(tenantNames)

	next := extv1alpha1.AggregatedViewStatus{
		Login:           user.Login,
		UserID:          user.ID,
		OrgName:         orgName,
		OrgID:           aggregatedOrgID,
		Tenants:         tenantNames,
		Phase:           phase,
		DashboardCount:  tenantDashboardCount,
		DatasourceCount: len(expectedDSUIDs),
		Error:           errMsg,
	}
	if viewInput.enabled {
		next.GitOpsViewCount = viewResult.received
		next.GitOpsViewWithheld = gitOpsViewStatusList(viewResult.withheld)
		next.GitOpsViewScopes = gitOpsViewStatusList(viewResult.scopes)
	}
	if shared.enabled {
		next.SharedDashboardCount = sharedReceived
		if authored := shared.bundles[user.Login]; authored != nil {
			next.SharedAuthoredCount = len(authored.items)
			next.SharedWithheld = sharedWithheldForStatus(authored.withheld)
		}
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

// allBundlesComplete reports whether every tenant bundle feeding a user's
// aggregated view was built from complete phase-1 source reads. When false, the
// expected-content set may be missing still-valid mirrors, so orphan cleanup
// must be skipped (see tenantBundle.complete /).
func allBundlesComplete(userTenants []*tenantBundle) bool {
	for _, b := range userTenants {
		if b == nil || !b.complete {
			return false
		}
	}
	return true
}

// incompleteBundlesError joins the phase-1 build errors from a user's incomplete
// tenant bundles into a status message, so a dropped dashboard/datasource shows
// up as PartialMirror with a concrete reason instead of just a log line.
func incompleteBundlesError(userTenants []*tenantBundle) string {
	var errs []error
	for _, b := range userTenants {
		if b != nil && !b.complete {
			errs = append(errs, b.buildErrs...)
		}
	}
	if len(errs) == 0 {
		return "incomplete tenant source reads; skipped orphan cleanup to protect existing mirrors"
	}
	return "incomplete tenant source reads (cleanup skipped): " + errors.Join(errs...).Error()
}

// viewPhase returns the phase and error message of a user's aggregated view.
// Every cause goes into the message: a push error, for example a tenant
// without a reader token, must not hide that orphan cleanup was skipped, and
// why.
func viewPhase(
	pushErrs []error,
	inputsTrustworthy bool,
	userTenants []*tenantBundle,
	protectShared bool,
	sharedBundles map[string]*sharedBundle,
) (extv1alpha1.AggregatedViewPhase, string) {
	var causes []string
	if len(pushErrs) > 0 {
		causes = append(causes, errors.Join(pushErrs...).Error())
	}
	if !inputsTrustworthy {
		causes = append(causes, incompleteBundlesError(userTenants))
	}
	if protectShared {
		causes = append(causes, incompleteSharedError(sharedBundles))
	}
	if len(causes) == 0 {
		return extv1alpha1.AggregatedViewPhaseActive, ""
	}
	return extv1alpha1.AggregatedViewPhasePartialMirror, utils.TruncateMessage(strings.Join(causes, "; "), maxViewErrorLength)
}

// maxViewErrorLength bounds the error of one user's aggregated view. The status
// holds one entry per user, and the API server refuses a status update above
// its request size limit.
const maxViewErrorLength = 1024

// zeroTenantKey namespaces the zero-tenant debounce timers per CR and login.
func zeroTenantKey(crKey, login string) string {
	return crKey + "/" + login
}

// purgeZeroTenantOrg removes mirror content from the aggregate-view org of a
// user with no tenant memberships, once the state has persisted for
// orgAbsenceGrace: mirror datasources carry live tenant-scoped credentials and
// must not outlive access, while a transient org-listing blip must equally not
// wipe and rebuild a sole-tenant user's view in one cycle. User content
// survives via the content/folder guards.
func (r *AggregatedViewsReconciler) purgeZeroTenantOrg(
	ctx context.Context,
	crKey, login string,
	orgID int64,
	tenantByOrgID map[int64]*extv1alpha1.TenantOrg,
	shared sharedReconcileInput,
) {
	log := logf.FromContext(ctx).WithName("AggregatedViews").WithValues("login", login, "orgID", orgID)
	if _, isTenant := tenantByOrgID[orgID]; isTenant {
		log.Error(nil, "refusing zero-tenant purge: resolved org is a tenant org")
		return
	}
	if r.zeroTenantSince == nil {
		r.zeroTenantSince = map[string]time.Time{}
	}
	key := zeroTenantKey(crKey, login)
	now := r.now()
	since, seen := r.zeroTenantSince[key]
	if !seen {
		since = now
		r.zeroTenantSince[key] = since
	}
	if absent := now.Sub(since); absent < r.orgAbsenceGrace {
		log.Info("user has no tenant memberships; deferring mirror purge for the absence grace",
			"absentFor", absent.String(), "grace", r.orgAbsenceGrace.String())
		return
	}
	log.Info("user has had no tenant memberships beyond the grace; purging mirror content from their aggregated view")
	r.cleanupOrphanMirrorContent(ctx, crKey, orgID,
		map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{},
		true, shared.enabled && !shared.complete)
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
) (userTenants []*tenantBundle, tenantRoles []string, currentRole string, currentOrgID int64, err error) {
	memberships, err := r.apiClient.GetUserOrgs(ctx, user.ID)
	if err != nil {
		return nil, nil, "", 0, err
	}
	userTenants = make([]*tenantBundle, 0, len(memberships))
	tenantRoles = make([]string, 0, len(memberships))
	for _, m := range memberships {
		if t, ok := tenantByOrgID[m.OrgID]; ok {
			if b, ok2 := bundles[t.Name]; ok2 {
				userTenants = append(userTenants, b)
				tenantRoles = append(tenantRoles, m.Role)
			}
		}
		if m.Name == orgName {
			currentRole = m.Role
			currentOrgID = m.OrgID
		}
	}
	return userTenants, tenantRoles, currentRole, currentOrgID, nil
}

// pushAllBundles upserts every tenant bundle's folders, datasources, and
// dashboards into the user's aggregated-view org. Per-item errors accumulate
// into pushErrs; the caller decides whether they degrade the user's status to
// PartialMirror or pass through cleanly.
func (r *AggregatedViewsReconciler) pushAllBundles(
	ctx context.Context,
	crKey string,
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
	// One line per tenant: a user in many tenants would otherwise get one line
	// per tenant and data source in the status. The stage log has each one.
	for _, b := range userTenants {
		if len(b.readerErrs) > 0 {
			pushErrs = append(pushErrs, fmt.Errorf("tenant %s: %d mirror data source(s) written without a token: %w",
				b.tenant.Name, len(b.readerErrs), ErrTenantReaderNotReady))
		}
	}
	for _, b := range userTenants {
		// confirmedFolders holds the mirror folders that actually exist after the
		// folder push; unresolvedFolders those whose state is unknown (read
		// failure). A dashboard whose target folder is confirmed-absent falls
		// back to the tenant top folder (or root) so Grafana can't silently drop
		// it at the org root; one whose target is unresolved skips its
		// push for the cycle instead of being relocated.
		confirmedFolders, unresolvedFolders, err := r.pushBundleFolders(ctx, aggregatedOrgID, b)
		if err != nil {
			// Non-fatal: unconfirmed folders trigger dashboard fallback/skip
			// below, they don't block this user's DS/dashboard push.
			pushErrs = append(pushErrs, err)
		}
		for _, ds := range b.datasources {
			if err := r.pushBundleDatasource(ctx, aggregatedOrgID, ds); err != nil {
				pushErrs = append(pushErrs, err)
			}
		}
		for _, d := range b.dashboards {
			if err := r.pushBundleDashboard(ctx, crKey, aggregatedOrgID, d, confirmedFolders, unresolvedFolders, b.topFolderUID); err != nil {
				pushErrs = append(pushErrs, err)
			}
		}
	}
	return expectedDSUIDs, expectedDashUIDs, expectedFolderUIDs, pushErrs
}

// ensureUserMembershipDiff calls AddUserToOrg / UpdateUserRoleInOrg only when
// the observed role differs from desired. currentRole comes from GetUserOrgs
// ("" when the user is not yet a member of orgID). It returns added=true only
// when AddUserToOrg genuinely created the membership — a 409 (already a member,
// stale currentRole) returns added=false so callers don't treat it as a first
// landing (which would reset the user's chosen default org); the actual role is
// unknown on that path, so it is repaired unconditionally.
func (r *AggregatedViewsReconciler) ensureUserMembershipDiff(
	ctx context.Context,
	orgID int64,
	user *api.GrafanaUser,
	desiredRole, currentRole string,
) (added bool, err error) {
	loginOrEmail := user.Login
	if loginOrEmail == "" {
		loginOrEmail = user.Email
	}
	roleUnknown := false
	if currentRole == "" {
		if _, addErr := r.apiClient.AddUserToOrg(ctx, orgID, loginOrEmail, desiredRole); addErr != nil {
			if !api.IsConflictErr(addErr) {
				return false, fmt.Errorf("adding user %q to org %d: %w", loginOrEmail, orgID, addErr)
			}
			// 409: already a member (stale GetUserOrgs read) holding an unknown —
			// possibly elevated — role. PATCH below regardless of desiredRole.
			roleUnknown = true
		} else {
			return true, nil // genuinely added this reconcile
		}
	}
	if roleUnknown || !strings.EqualFold(currentRole, desiredRole) {
		if _, updErr := r.apiClient.UpdateUserRoleInOrg(ctx, orgID, user.ID, desiredRole); updErr != nil {
			// Propagate: stale role in the aggregated-view org is a real drift
			// caller must see in status, not just in logs.
			return false, fmt.Errorf("updating user %q role in org %d to %s: %w",
				loginOrEmail, orgID, desiredRole, updErr)
		}
	}
	return false, nil
}

// errFolderStateUnknown marks a folder whose existence could not be determined
// this cycle (transient read failure). It most likely still exists with its
// dashboards correctly inside, so dashboards targeting it skip their push
// instead of falling back — relocating already-correct content is worse than
// waiting one cycle.
var errFolderStateUnknown = errors.New("folder state unknown")

// pushBundleFolders ensures the bundle's top-level + sub-folders exist in orgID.
// It returns the folder UIDs confirmed present afterwards (existed or created)
// and the UIDs whose state is unknown (read failure). Dashboards targeting an
// unknown folder skip their push; ones targeting a confirmed-absent folder fall
// back at push time. Sub-folder failures are collected, not fatal —
// other folders still get created.
func (r *AggregatedViewsReconciler) pushBundleFolders(ctx context.Context, orgID int64, b *tenantBundle) (confirmed, unresolved map[string]struct{}, err error) {
	confirmed = map[string]struct{}{}
	unresolved = map[string]struct{}{}
	var errs []error

	existing, topErr := r.dbHelper.ensureFolderInOrg(ctx, orgID, b.topFolderUID, b.topFolderTitle)
	if topErr != nil {
		// Whether the read or the create failed, dashboards must not fall back
		// to the org root over it — mark unresolved so their push is skipped.
		unresolved[b.topFolderUID] = struct{}{}
		errs = append(errs, fmt.Errorf("aggregated-view org %d tenant %s top folder: %w", orgID, b.tenant.Name, topErr))
	} else {
		confirmed[b.topFolderUID] = struct{}{}
		if syncErr := r.dbHelper.syncFolderTitle(ctx, orgID, b.topFolderUID, b.topFolderTitle, existing); syncErr != nil {
			logf.FromContext(ctx).WithName("AggregatedViews.folders").
				Error(syncErr, "top folder title sync failed (non-blocking)", "folderUID", b.topFolderUID)
		}
	}

	for _, sf := range b.subFolders {
		if sfErr := r.ensureMirrorSubFolder(ctx, orgID, sf.uid, sf.title, sf.parentUID); sfErr != nil {
			errs = append(errs, fmt.Errorf("aggregated-view org %d tenant %s sub folder %s: %w",
				orgID, b.tenant.Name, sf.uid, sfErr))
			if errors.Is(sfErr, errFolderStateUnknown) {
				unresolved[sf.uid] = struct{}{}
			}
			continue
		}
		confirmed[sf.uid] = struct{}{}
	}
	return confirmed, unresolved, errors.Join(errs...)
}

// ensureMirrorSubFolder idempotently creates a nested folder under parentUID and
// repairs title/parent drift on an existing one (instead of blindly skipping).
// Title repair is reliable via the folder update API; parentUid is included
// best-effort (a flat-folders Grafana may ignore it, in which case the
// dashboard fallback still keeps dashboards visible under the tenant top folder).
// A read failure returns errFolderStateUnknown; a failed drift repair is
// non-blocking (the folder exists — demoting it to "missing" would relocate its
// dashboards at push time).
func (r *AggregatedViewsReconciler) ensureMirrorSubFolder(
	ctx context.Context,
	orgID int64,
	folderUID, title, parentUID string,
) error {
	existing, err := r.apiClient.GetFolderInOrg(ctx, orgID, folderUID)
	if err == nil {
		if existing != nil && (existing.Title != title || existing.ParentUID != parentUID) {
			payload := map[string]any{
				"title":     title,
				"parentUid": parentUID,
				"version":   existing.Version,
				"overwrite": true,
			}
			if _, uErr := r.apiClient.UpdateFolderInOrg(ctx, orgID, folderUID, payload); uErr != nil {
				logf.FromContext(ctx).WithName("AggregatedViews.folders").
					Error(uErr, "sub-folder drift repair failed (non-blocking, retried next cycle)",
						"folderUID", folderUID, "parentUID", parentUID)
			}
		}
		return nil
	}
	if !api.IsNotFoundErr(err) {
		return fmt.Errorf("checking sub-folder %s: %w: %w", folderUID, errFolderStateUnknown, err)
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
	// Always re-assert: the operator's model is the source of truth, so manual
	// edits or deletes are corrected next reconcile. Re-pushing a datasource
	// (unlike a dashboard) doesn't reload browsers, so no hash-skip is needed.
	if _, err := r.apiClient.UpsertDatasourceInOrg(ctx, orgID, ds.UID, ds); err != nil {
		return fmt.Errorf("aggregated-view org %d: upsert mirror DS %s: %w", orgID, ds.UID, err)
	}
	return nil
}

// aggregatedDashCacheKey namespaces the mirror-dashboard hash cache by CR, org,
// and mirror UID. The stage reconciler is memoized and shared across all Grafana
// CRs, so without the CR key two CRs that share tenant org IDs + deterministic
// mirror UIDs would collide in the cache — one CR's push would suppress the
// other's, so its mirror never appears.
func aggregatedDashCacheKey(crKey string, orgID int64, mirrorUID string) string {
	return aggregatedDashCacheOrgPrefix(crKey, orgID) + mirrorUID
}

// aggregatedDashCacheOrgPrefix is the shared prefix of every hash-cache key for
// one (CR, aggregated org). Deleting an aggregated-view org prunes all keys with
// this prefix so the cache doesn't leak entries as users churn (org IDs are
// never reused, so stale entries would otherwise accumulate forever).
func aggregatedDashCacheOrgPrefix(crKey string, orgID int64) string {
	return fmt.Sprintf("%s:aggregated:%d:", crKey, orgID)
}

// dropDashCacheForOrg removes all hash-cache entries — and m-s- orphan-absence
// timers — for one (CR, aggregated org), so a reaped org's bookkeeping doesn't
// leak forever (org IDs are never reused).
func (r *AggregatedViewsReconciler) dropDashCacheForOrg(crKey string, orgID int64) {
	prefix := aggregatedDashCacheOrgPrefix(crKey, orgID)
	for k := range r.dashHashCache {
		if strings.HasPrefix(k, prefix) {
			delete(r.dashHashCache, k)
		}
	}
	orphanPrefix := fmt.Sprintf("%s/%d/", crKey, orgID)
	for k := range r.sharedOrphanSince {
		if strings.HasPrefix(k, orphanPrefix) {
			delete(r.sharedOrphanSince, k)
		}
	}
}

// pushBundleDashboard pushes a mirror dashboard, hash-skipping unchanged ones.
// If the dashboard's target folder is confirmed absent it falls back to the
// tenant top folder (when confirmed), else to the org root — never pushing an
// unconfirmed folder UID, which Grafana would silently place at root.
// If the target (or fallback) folder's state is merely unknown — a transient
// read failure — the push is skipped for the cycle: the folder most likely
// still exists with this dashboard correctly inside, and pushing a fallback
// UID would physically relocate it (and reload viewers' browsers) on a blip.
func (r *AggregatedViewsReconciler) pushBundleDashboard(
	ctx context.Context,
	crKey string,
	orgID int64,
	d dashboardBundleItem,
	confirmedFolders map[string]struct{},
	unresolvedFolders map[string]struct{},
	topFolderUID string,
) error {
	log := logf.FromContext(ctx).WithName("AggregatedViews.push").
		WithValues("aggregatedOrgID", orgID, "mirrorUID", d.mirrorUID)

	req := *d.req
	req.OrgID = orgID
	if req.FolderUID != "" {
		if _, ok := confirmedFolders[req.FolderUID]; !ok {
			if _, unknown := unresolvedFolders[req.FolderUID]; unknown {
				log.V(1).Info("mirror folder state unknown; skipping dashboard push this cycle",
					"folderUID", req.FolderUID)
				return nil
			}
			fallback := ""
			if _, ok := confirmedFolders[topFolderUID]; ok {
				fallback = topFolderUID
			} else if _, unknown := unresolvedFolders[topFolderUID]; unknown {
				log.V(1).Info("tenant top folder state unknown; skipping dashboard push this cycle",
					"wantFolderUID", req.FolderUID, "topFolderUID", topFolderUID)
				return nil
			}
			log.Info("mirror folder missing; falling back",
				"wantFolderUID", req.FolderUID, "useFolderUID", fallback)
			req.FolderUID = fallback
		}
	}
	cacheKey := aggregatedDashCacheKey(crKey, orgID, d.mirrorUID)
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
	// Read the stored version back rather than trusting payload.Version: on an
	// overwrite Grafana's response reports the PREVIOUS version, which would leave
	// the drift baseline one behind and re-push this copy every reconcile forever.
	// Only the m-g- class has a drift check, so only it pays for the read. A failed
	// read stores no baseline, which defers drift detection instead of faking it.
	if isGitOpsViewUID(d.mirrorUID) {
		if r.dashVersionCache == nil {
			r.dashVersionCache = map[string]int{}
		}
		if stored := r.storedDashboardVersion(ctx, orgID, d.mirrorUID); stored > 0 {
			r.dashVersionCache[cacheKey] = stored
		} else {
			delete(r.dashVersionCache, cacheKey)
		}
	}
	log.V(1).Info("dashboard pushed")
	return nil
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
