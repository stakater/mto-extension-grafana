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
	"fmt"
	"time"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// cleanupOrphanMirrorContent reconciles a user's aggregate-view org against the
// expected sets. It ALWAYS self-heals user-deleted mirror dashboards (drops the
// hash-cache entry so the next reconcile re-pushes them) — that's safe with any
// input. It only DELETES orphan mirror content when deleteOrphans is true;
// callers pass false when the expected set may be incomplete, so a transient
// per-tenant read failure can't wipe valid mirrors. Deletion
// order matters: dashboards → datasources → sub-folders → top-level folders (so
// child folders are removed before their parent).
func (r *AggregatedViewsReconciler) cleanupOrphanMirrorContent(
	ctx context.Context,
	crKey string,
	aggregatedOrgID int64,
	expectedDSUIDs map[string]struct{},
	expectedDashUIDs map[string]struct{},
	expectedFolderUIDs map[string]struct{},
	deleteOrphans bool,
) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.orphanCleanup").
		WithValues("aggregatedOrgID", aggregatedOrgID)

	dashHits, err := r.searchAllPagesInOrg(ctx, aggregatedOrgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeDashboard))
	if err != nil {
		// A partial/failed listing must not drive deletions (a missing item would
		// look like an orphan). Skip dashboard cleanup + self-heal this pass.
		log.Error(err, "failed to list mirror dashboards; skipping mirror dashboard cleanup this pass")
	} else {
		foundDashUIDs := map[string]struct{}{}
		for _, hit := range dashHits {
			if hit == nil || !isMirrorUID(hit.UID) {
				continue
			}
			foundDashUIDs[hit.UID] = struct{}{}
			if _, ok := expectedDashUIDs[hit.UID]; ok {
				continue
			}
			// Orphan mirror — delete only when the expected set is trustworthy.
			if !deleteOrphans {
				continue
			}
			log.Info("deleting orphaned mirror dashboard", "uid", hit.UID)
			if _, err := r.apiClient.DeleteDashboardInOrg(ctx, aggregatedOrgID, hit.UID); err != nil {
				log.Error(err, "failed to delete orphaned mirror dashboard", "uid", hit.UID)
			} else {
				delete(r.dashHashCache, aggregatedDashCacheKey(crKey, aggregatedOrgID, hit.UID))
			}
		}
		// Self-heal (ALWAYS, even when deletion is skipped): if a mirror we
		// expected isn't present (user deleted it from their aggregated view),
		// the hash cache still believes it's pushed and would skip re-push
		// forever. Drop the cache entry so the next reconcile re-creates it.
		for uid := range expectedDashUIDs {
			if _, ok := foundDashUIDs[uid]; !ok {
				delete(r.dashHashCache, aggregatedDashCacheKey(crKey, aggregatedOrgID, uid))
			}
		}
	}

	// Orphan deletion of datasources/folders is gated on trustworthy input;
	// they have no hash cache, so there's nothing to self-heal here.
	if !deleteOrphans {
		return
	}

	dsList, err := r.apiClient.GetAllDatasourcesInOrg(ctx, aggregatedOrgID)
	if err != nil {
		log.Error(err, "failed to list datasources for orphan cleanup")
	} else {
		// Datasources are re-asserted every reconcile (no hash cache), so a
		// missing one is recreated automatically next cycle — only orphan
		// deletion is needed here.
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
			}
		}
	}

	folderHits, err := r.searchAllPagesInOrg(ctx, aggregatedOrgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeFolder))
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
// qualifies, scoped by AggregatedViewOrgNamePrefix. preserveOrgNames holds org
// names that must never be deleted this pass regardless of status (e.g. disabled
// users whose org and content we keep until the user is truly gone).
func (r *AggregatedViewsReconciler) cleanupOrphanAggregatedOrgs(
	ctx context.Context,
	crKey string,
	vars *extv1alpha1.OperatorReconcileVars,
	statuses []extv1alpha1.AggregatedViewStatus,
	preserveOrgNames map[string]struct{},
) []error {
	log := logf.FromContext(ctx).WithName("AggregatedViews.orgCleanup")
	keep := make(map[int64]struct{}, len(statuses))
	keepByName := make(map[string]struct{}, len(statuses)+len(preserveOrgNames))
	for _, s := range statuses {
		if s.OrgID > 0 {
			keep[s.OrgID] = struct{}{}
		}
		// Also keep by name: a user whose reconcile failed transiently (e.g. a
		// flaky GetUserOrgs) has a status with OrgName but no OrgID — their
		// existing org must be preserved, not deleted (org-level).
		if s.OrgName != "" {
			keepByName[s.OrgName] = struct{}{}
		}
	}
	// Preserve orgs of users we deliberately skipped this pass (disabled users):
	// deleting their org would destroy user content on a temporary lockout.
	for name := range preserveOrgNames {
		keepByName[name] = struct{}{}
	}
	if r.absentOrgSince == nil {
		r.absentOrgSince = map[string]time.Time{}
	}
	now := r.now()
	var errs []error
	for _, org := range vars.Organisations {
		if org == nil || org.Status != extv1alpha1.TenantOrgStatusAggregated {
			continue
		}
		if !IsAggregatedViewOrgName(org.Name) {
			continue
		}
		absKey := crKey + "/" + org.Name
		if _, ok := keep[org.OrgID64]; ok {
			delete(r.absentOrgSince, absKey) // owner present → reset the absence timer
			continue
		}
		if _, ok := keepByName[org.Name]; ok {
			delete(r.absentOrgSince, absKey)
			continue
		}
		// Deletion candidate: the owner is absent this cycle. Reap only after the
		// absence has persisted for orgAbsenceGrace of WALL-CLOCK time — not a
		// number of reconciles. During a login storm the burst window fires many
		// reconciles within seconds while GetAllUsers offsets shift, so a live
		// user can fall into the pagination crack for several consecutive
		// reconciles; a time-based grace survives that, a cycle count would not.
		since, seen := r.absentOrgSince[absKey]
		if !seen {
			since = now
			r.absentOrgSince[absKey] = since
		}
		if absent := now.Sub(since); absent < r.orgAbsenceGrace {
			log.Info("aggregate-view org owner absent; deferring deletion",
				"orgID", org.OrgID64, "name", org.Name, "absentFor", absent.String(), "grace", r.orgAbsenceGrace.String())
			continue
		}
		log.Info("deleting orphaned aggregated-view org", "orgID", org.OrgID64, "name", org.Name,
			"absentFor", now.Sub(since).String())
		if _, err := r.apiClient.DeleteOrganization(ctx, org.OrgID64); err != nil {
			if !api.IsNotFoundErr(err) {
				// A reap failure is NON-FATAL to CR readiness (the caller logs these
				// without escalating). Notably Grafana returns 400 while the org's
				// auto-added admin is still a member — the org then lingers for the
				// next cycle or manual cleanup, the same outcome the disabled path
				// accepts. Keep the absence timer (so we retry) and do NOT prune the
				// cache — the org still exists.
				errs = append(errs, fmt.Errorf("deleting aggregated-view org %q (%d): %w", org.Name, org.OrgID64, err))
				continue
			}
			// 404 → already gone (deleted manually or by the org reconciler). Fall
			// through to prune bookkeeping so the reap is idempotent.
			log.V(1).Info("aggregated-view org already absent; reap is a no-op",
				"orgID", org.OrgID64, "name", org.Name)
		}
		delete(r.absentOrgSince, absKey)
		// Prune this org's mirror hash-cache entries so they don't leak forever
		// (org IDs are never reused, so stale entries would accumulate).
		r.dropDashCacheForOrg(crKey, org.OrgID64)
	}
	return errs
}
