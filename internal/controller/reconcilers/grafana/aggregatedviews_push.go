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
	"strings"
	"time"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// reconcileOneUser ensures one user's aggregated-view org, membership,
// default-org, and pushes every tenant bundle they qualify for.
func (r *AggregatedViewsReconciler) reconcileOneUser(
	ctx context.Context,
	vars *extv1alpha1.OperatorReconcileVars,
	user *api.GrafanaUser,
	tenantByOrgID map[int64]*extv1alpha1.TenantOrg,
	bundles map[string]*tenantBundle,
	unionTemplates []*unionTraceTemplate,
	prev extv1alpha1.AggregatedViewStatus,
	useMinTenantRole bool,
) *extv1alpha1.AggregatedViewStatus {
	log := logf.FromContext(ctx).WithName("AggregatedViews").
		WithValues("login", user.Login, "userID", user.ID)

	orgName := AggregatedViewOrgName(user.Login)

	userTenants, tenantRoles, currentRole, currentOrgID, err := r.resolveUserTenants(ctx, user, orgName, tenantByOrgID, bundles)
	if err != nil {
		log.Error(err, "failed to list user orgs")
		return &extv1alpha1.AggregatedViewStatus{
			Login: user.Login, UserID: user.ID, Phase: extv1alpha1.AggregatedViewPhaseFailed, Error: err.Error(),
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
				Login: user.Login, UserID: user.ID, OrgName: orgName, Phase: extv1alpha1.AggregatedViewPhaseFailed,
				Error: err.Error(),
			}
		}
		aggregatedOrgID = id
	}

	// Containment guard (Issue 5): only ever write into an aggregate-view org.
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

	// Detect the "just added" transition before ensureUserMembershipDiff
	// flips the state. Used below to set the default org exactly once per
	// user — never on subsequent reconciles, so the user owns their org
	// choice after the initial landing.
	justAddedToAggregatedOrg := currentRole == ""

	desiredRole := aggregatedViewRoleFor(tenantRoles, useMinTenantRole)
	if err := r.ensureUserMembershipDiff(ctx, aggregatedOrgID, user, desiredRole, currentRole); err != nil {
		log.Error(err, "failed to ensure user membership in aggregated-view org")
		return &extv1alpha1.AggregatedViewStatus{
			Login: user.Login, UserID: user.ID, OrgName: orgName, OrgID: aggregatedOrgID,
			Phase: extv1alpha1.AggregatedViewPhaseFailed, Error: err.Error(),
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

	// Cross-tenant union datasource(s): one per Tempo template, scoped to this
	// user's tenants. Add their UIDs to the expected set *before* cleanup so the
	// existing m--prefix orphan sweep keeps them.
	unionUIDs, unionErrs := r.pushUnionTraceDatasources(ctx, aggregatedOrgID, userTenants, unionTemplates)
	for uid := range unionUIDs {
		expectedDSUIDs[uid] = struct{}{}
	}
	pushErrs = append(pushErrs, unionErrs...)

	// Only prune orphans when every tenant feeding this user's expected set was
	// read completely in phase 1. If any tenant's source read failed, the
	// expected set may be missing still-valid mirrors, and deleting them is the
	// aggregate-view wipe (Issue 3). Skip cleanup and degrade to PartialMirror.
	inputsTrustworthy := allBundlesComplete(userTenants)
	if inputsTrustworthy {
		r.cleanupOrphanMirrorContent(ctx, aggregatedOrgID, expectedDSUIDs, expectedDashUIDs, expectedFolderUIDs)
	} else {
		log.Info("skipping orphan mirror cleanup: incomplete phase-1 tenant reads; not trustworthy to delete")
	}

	phase := extv1alpha1.AggregatedViewPhaseActive
	var errMsg string
	if len(pushErrs) > 0 {
		phase = extv1alpha1.AggregatedViewPhasePartialMirror
		errMsg = errors.Join(pushErrs...).Error()
	}
	if !inputsTrustworthy {
		phase = extv1alpha1.AggregatedViewPhasePartialMirror
		if errMsg == "" {
			errMsg = incompleteBundlesError(userTenants)
		}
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

// allBundlesComplete reports whether every tenant bundle feeding a user's
// aggregated view was built from complete phase-1 source reads. When false, the
// expected-content set may be missing still-valid mirrors, so orphan cleanup
// must be skipped (see tenantBundle.complete / Issue 3).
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
// up as PartialMirror with a concrete reason instead of just a log line (Issue 4).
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
		// confirmedFolders holds the mirror folders that actually exist after the
		// folder push. A dashboard whose target folder isn't confirmed falls back
		// to the tenant top folder (or root) so Grafana can't silently drop it at
		// the org root (Issue 2).
		confirmedFolders, err := r.pushBundleFolders(ctx, aggregatedOrgID, b)
		if err != nil {
			// Non-fatal: unconfirmed folders trigger dashboard fallback below,
			// they don't block this user's DS/dashboard push.
			pushErrs = append(pushErrs, err)
		}
		for _, ds := range b.datasources {
			if err := r.pushBundleDatasource(ctx, aggregatedOrgID, ds); err != nil {
				pushErrs = append(pushErrs, err)
			}
		}
		for _, d := range b.dashboards {
			if err := r.pushBundleDashboard(ctx, aggregatedOrgID, d, confirmedFolders, b.topFolderUID); err != nil {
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

// pushBundleFolders ensures the bundle's top-level + sub-folders exist in orgID
// and returns the set of folder UIDs confirmed present afterwards. A folder is
// "confirmed" when its ensure call returns no error (it existed or was created);
// dashboards targeting an unconfirmed folder fall back at push time (Issue 2).
// Sub-folder failures are collected, not fatal — other folders still get created.
func (r *AggregatedViewsReconciler) pushBundleFolders(ctx context.Context, orgID int64, b *tenantBundle) (map[string]struct{}, error) {
	confirmed := map[string]struct{}{}
	var errs []error

	existing, err := r.dbHelper.ensureFolderInOrg(ctx, orgID, b.topFolderUID, b.topFolderTitle)
	if err != nil {
		errs = append(errs, fmt.Errorf("aggregated-view org %d tenant %s top folder: %w", orgID, b.tenant.Name, err))
	} else {
		confirmed[b.topFolderUID] = struct{}{}
		if syncErr := r.dbHelper.syncFolderTitle(ctx, orgID, b.topFolderUID, b.topFolderTitle, existing); syncErr != nil {
			logf.FromContext(ctx).WithName("AggregatedViews.folders").
				Error(syncErr, "top folder title sync failed (non-blocking)", "folderUID", b.topFolderUID)
		}
	}

	for _, sf := range b.subFolders {
		if err := r.ensureMirrorSubFolder(ctx, orgID, sf.uid, sf.title, sf.parentUID); err != nil {
			errs = append(errs, fmt.Errorf("aggregated-view org %d tenant %s sub folder %s: %w",
				orgID, b.tenant.Name, sf.uid, err))
			continue
		}
		confirmed[sf.uid] = struct{}{}
	}
	return confirmed, errors.Join(errs...)
}

// ensureMirrorSubFolder idempotently creates a nested folder under parentUID and
// repairs title/parent drift on an existing one (instead of blindly skipping).
// Title repair is reliable via the folder update API; parentUid is included
// best-effort (a flat-folders Grafana may ignore it, in which case the Issue 2
// dashboard fallback still keeps dashboards visible under the tenant top folder).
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
				return fmt.Errorf("repairing sub-folder %s under %s: %w", folderUID, parentUID, uErr)
			}
		}
		return nil
	}
	if !api.IsNotFoundErr(err) {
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
	// Always re-assert: the operator's model is the source of truth, so manual
	// edits or deletes are corrected next reconcile. Re-pushing a datasource
	// (unlike a dashboard) doesn't reload browsers, so no hash-skip is needed.
	if _, err := r.apiClient.UpsertDatasourceInOrg(ctx, orgID, ds.UID, ds); err != nil {
		return fmt.Errorf("aggregated-view org %d: upsert mirror DS %s: %w", orgID, ds.UID, err)
	}
	return nil
}

// pushBundleDashboard pushes a mirror dashboard, hash-skipping unchanged ones.
// If the dashboard's target folder isn't in confirmedFolders it falls back to
// the tenant top folder (when confirmed), else to the org root — never pushing
// an unresolved folder UID, which Grafana would silently place at root (Issue 2).
func (r *AggregatedViewsReconciler) pushBundleDashboard(
	ctx context.Context,
	orgID int64,
	d dashboardBundleItem,
	confirmedFolders map[string]struct{},
	topFolderUID string,
) error {
	log := logf.FromContext(ctx).WithName("AggregatedViews.push").
		WithValues("aggregatedOrgID", orgID, "mirrorUID", d.mirrorUID)

	req := *d.req
	req.OrgID = orgID
	if req.FolderUID != "" {
		if _, ok := confirmedFolders[req.FolderUID]; !ok {
			fallback := ""
			if _, ok := confirmedFolders[topFolderUID]; ok {
				fallback = topFolderUID
			}
			log.Info("mirror folder unconfirmed; falling back",
				"wantFolderUID", req.FolderUID, "useFolderUID", fallback)
			req.FolderUID = fallback
		}
	}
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
