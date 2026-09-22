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
	"sort"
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
// protectShared additionally holds shared-copy (m-s-) deletion: while any
// author org's discovery is incomplete, the expected set may be missing that
// author's still-valid copies.
func (r *AggregatedViewsReconciler) cleanupOrphanMirrorContent(
	ctx context.Context,
	crKey string,
	aggregatedOrgID int64,
	expectedDSUIDs map[string]struct{},
	expectedDashUIDs map[string]struct{},
	expectedFolderUIDs map[string]struct{},
	deleteOrphans bool,
	protectShared bool,
) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.orphanCleanup").
		WithValues("aggregatedOrgID", aggregatedOrgID)

	dashHits, err := r.searchAllPagesInOrg(ctx, aggregatedOrgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeDashboard))
	dashListingOK := err == nil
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
				// Present AND expected: if it was ever timed as an orphan, the
				// absence was transient — reset the debounce.
				if isSharedMirrorUID(hit.UID) {
					delete(r.sharedOrphanSince, sharedOrphanKey(crKey, aggregatedOrgID, hit.UID))
				}
				// A copy that is PRESENT can still be WRONG: a reader with edit rights
				// can save over it, and the hash cache would go on skipping the push
				// because the source never changed. Revert that.
				r.revertGitOpsViewDrift(ctx, crKey, aggregatedOrgID, hit.UID)
				continue
			}
			// Orphan mirror — delete only when the expected set is trustworthy.
			if !deleteOrphans {
				continue
			}
			if isSharedMirrorUID(hit.UID) && !r.sharedOrphanDeletable(crKey, aggregatedOrgID, hit.UID, protectShared) {
				log.V(1).Info("shared-copy deletion deferred (orphan-absence grace)", "uid", hit.UID)
				continue
			}
			log.Info("deleting orphaned mirror dashboard", "uid", hit.UID)
			if _, err := r.apiClient.DeleteDashboardInOrg(ctx, aggregatedOrgID, hit.UID); err != nil {
				log.Error(err, "failed to delete orphaned mirror dashboard", "uid", hit.UID)
			} else {
				delete(r.dashHashCache, aggregatedDashCacheKey(crKey, aggregatedOrgID, hit.UID))
				delete(r.sharedOrphanSince, sharedOrphanKey(crKey, aggregatedOrgID, hit.UID))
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

	if !dashListingOK {
		// Folder keep/delete decisions are judged from the org-wide dashboard
		// listing; without a trustworthy one, a folder full of content would
		// look empty and its deletion would cascade. Skip folder cleanup this
		// pass (transient; retried next cycle).
		log.Info("skipping mirror folder cleanup: dashboard listing unavailable this pass")
		return
	}
	r.cleanupOrphanMirrorFolders(ctx, aggregatedOrgID, expectedFolderUIDs, dashHits)
}

// cleanupOrphanMirrorFolders deletes orphan mirror folders. Grafana's folder
// delete cascades through EVERYTHING beneath — nested folders included — so
// keep/delete is decided per SUBTREE, not per folder: an orphan is deleted only
// when nothing anywhere under it is protected. Protected content is any
// non-mirror (user-created) folder or dashboard, any expected mirror folder,
// and any m-s- shared copy still present — copies have their own orphan-grace
// lifecycle in the dashboard sweep, and their container must never pre-empt it
// via cascade; the folder simply follows one cycle after its copies are truly
// gone. Deletion runs children-before-parents; a kept descendant keeps every
// ancestor by construction (its content is in their subtrees too). dashHits is
// the org-wide dashboard listing already taken this pass (its trustworthiness
// is the caller's gate); the folder tree is resolved live, and only when
// orphans actually exist.
func (r *AggregatedViewsReconciler) cleanupOrphanMirrorFolders(
	ctx context.Context,
	aggregatedOrgID int64,
	expectedFolderUIDs map[string]struct{},
	dashHits []*api.GrafanaSearchResult,
) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.orphanCleanup").
		WithValues("aggregatedOrgID", aggregatedOrgID)
	folderHits, err := r.searchAllPagesInOrg(ctx, aggregatedOrgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeFolder))
	if err != nil {
		log.Error(err, "failed to search folders for orphan cleanup")
		return
	}
	orphans := make([]string, 0, len(folderHits))
	for _, hit := range folderHits {
		if hit == nil || !isMirrorFolderUID(hit.UID) {
			continue
		}
		if _, ok := expectedFolderUIDs[hit.UID]; ok {
			continue
		}
		orphans = append(orphans, hit.UID)
	}
	if len(orphans) == 0 {
		return
	}

	tree, ok := r.resolveFolderTree(ctx, aggregatedOrgID, folderHits)
	if !ok {
		log.Info("skipping mirror folder cleanup: folder tree could not be resolved this pass")
		return
	}
	keep := newFolderKeepJudge(tree, expectedFolderUIDs, dashHits)

	// Children before parents: deeper orphans first. A delete failure needs no
	// parent-protection bookkeeping — the parent's own subtree verdict already
	// proved nothing protected lives below it, so its cascade is safe even over
	// an undeletable child; 404 means someone else already removed it.
	sort.Slice(orphans, func(i, j int) bool {
		di, dj := tree.depth(orphans[i]), tree.depth(orphans[j])
		if di != dj {
			return di > dj
		}
		return orphans[i] < orphans[j] // deterministic order among siblings
	})
	for _, uid := range orphans {
		if reason := keep.reasonFor(uid); reason != "" {
			log.Info("keeping orphan mirror folder", "folderUID", uid, "reason", reason)
			continue
		}
		log.Info("deleting orphaned mirror folder", "folderUID", uid)
		if _, err := r.apiClient.DeleteFolderInOrg(ctx, aggregatedOrgID, uid); err != nil && !api.IsNotFoundErr(err) {
			log.Error(err, "failed to delete orphaned mirror folder (retried next cycle)", "folderUID", uid)
		}
	}
}

// folderTree is the org's folder parentage resolved for one cleanup pass.
type folderTree struct {
	parent   map[string]string   // folderUID → parent folderUID ("" = root)
	children map[string][]string // parent folderUID → child folderUIDs
}

// resolveFolderTree fetches each listed folder's parent. A hard read error
// returns ok=false — partial parentage must not drive cascading deletions. A
// 404 (folder vanished since the listing) simply drops that folder. An empty
// ParentUID from a successful read is a legitimate root-level folder (also the
// only answer on flat-folder Grafana), NOT a failure.
func (r *AggregatedViewsReconciler) resolveFolderTree(ctx context.Context, orgID int64, folderHits []*api.GrafanaSearchResult) (*folderTree, bool) {
	t := &folderTree{parent: map[string]string{}, children: map[string][]string{}}
	for _, hit := range folderHits {
		if hit == nil || hit.UID == "" {
			continue
		}
		folder, err := r.apiClient.GetFolderInOrg(ctx, orgID, hit.UID)
		if err != nil {
			if api.IsNotFoundErr(err) {
				continue // gone since the listing — nothing to place in the tree
			}
			return nil, false
		}
		parentUID := ""
		if folder != nil {
			parentUID = folder.ParentUID
		}
		t.parent[hit.UID] = parentUID
		t.children[parentUID] = append(t.children[parentUID], hit.UID)
	}
	return t, true
}

// depth returns a folder's nesting depth (root = 0), with a visited guard so a
// corrupt parent cycle cannot loop forever.
func (t *folderTree) depth(uid string) int {
	d := 0
	seen := map[string]struct{}{}
	for uid != "" {
		if _, cyc := seen[uid]; cyc {
			break
		}
		seen[uid] = struct{}{}
		uid = t.parent[uid]
		d++
	}
	return d
}

// folderKeepJudge answers, per folder, whether anything in its SUBTREE forbids
// deletion, memoized across the pass.
type folderKeepJudge struct {
	tree         *folderTree
	expected     map[string]struct{}
	dashByFolder map[string][]*api.GrafanaSearchResult
	memo         map[string]string
}

func newFolderKeepJudge(tree *folderTree, expected map[string]struct{}, dashHits []*api.GrafanaSearchResult) *folderKeepJudge {
	byFolder := map[string][]*api.GrafanaSearchResult{}
	for _, hit := range dashHits {
		if hit != nil && hit.UID != "" {
			byFolder[hit.FolderUID] = append(byFolder[hit.FolderUID], hit)
		}
	}
	return &folderKeepJudge{tree: tree, expected: expected, dashByFolder: byFolder, memo: map[string]string{}}
}

// reasonFor returns a non-empty human-readable reason when the folder's
// subtree contains protected content, "" when the whole subtree is deletable.
func (j *folderKeepJudge) reasonFor(uid string) string {
	if reason, ok := j.memo[uid]; ok {
		return reason
	}
	j.memo[uid] = "" // pre-seed so a corrupt parent cycle terminates
	reason := ""
	for _, hit := range j.dashByFolder[uid] {
		if !isMirrorUID(hit.UID) {
			reason = "contains user dashboard " + hit.UID
			break
		}
		if isSharedMirrorUID(hit.UID) {
			// Shared copies have their own orphan-grace lifecycle in the
			// dashboard sweep; the container must not pre-empt it via cascade.
			reason = "contains shared copy " + hit.UID
			break
		}
		if isGitOpsViewUID(hit.UID) {
			// GitOps view copies are judged from the dashboard listing taken
			// earlier THIS pass, so a copy deleted moments ago still shows up
			// here. Keeping the folder means it is removed one cycle later,
			// once the listing agrees the copies are gone — never by cascade
			// while a live copy is still inside.
			reason = "contains GitOps view dashboard " + hit.UID
			break
		}
	}
	if reason == "" {
		for _, child := range j.tree.children[uid] {
			if !isMirrorFolderUID(child) {
				reason = "contains user folder " + child
				break
			}
			if _, ok := j.expected[child]; ok {
				reason = "contains expected mirror folder " + child
				break
			}
			if childReason := j.reasonFor(child); childReason != "" {
				reason = childReason
				break
			}
		}
	}
	j.memo[uid] = reason
	return reason
}

// sharedOrphanKey namespaces the m-s- orphan-absence timers per CR, org, and copy.
func sharedOrphanKey(crKey string, orgID int64, uid string) string {
	return fmt.Sprintf("%s/%d/%s", crKey, orgID, uid)
}

// sharedOrphanDeletable reports whether an orphaned m-s- shared copy has been
// continuously orphaned for longer than orgAbsenceGrace (start-of-absence
// semantics, like absentOrgSince) — the restart-fail-safe guard against every
// transient cause of a copy leaving the expected set. protectShared
// additionally holds deletion; the orphan clock keeps its start, so a long
// outage doesn't extend the grace once reads recover.
func (r *AggregatedViewsReconciler) sharedOrphanDeletable(crKey string, orgID int64, uid string, protectShared bool) bool {
	if r.sharedOrphanSince == nil {
		r.sharedOrphanSince = map[string]time.Time{}
	}
	key := sharedOrphanKey(crKey, orgID, uid)
	now := r.now()
	since, seen := r.sharedOrphanSince[key]
	if !seen {
		since = now
		r.sharedOrphanSince[key] = since
	}
	if protectShared {
		return false
	}
	return now.Sub(since) >= r.orgAbsenceGrace
}

// firstNonMirrorUID returns the first user-created (non-mirror) dashboard UID
// among the hits, or "" when everything is operator-owned mirror content.
func firstNonMirrorUID(hits []*api.GrafanaSearchResult) string {
	for _, hit := range hits {
		if hit != nil && hit.UID != "" && !isMirrorUID(hit.UID) {
			return hit.UID
		}
	}
	return ""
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
		// User-content guard: deleting an org destroys everything inside it,
		// including dashboards its owner authored by hand — content the operator
		// promises never to destroy (and, with shareUserDashboards, the source
		// feeding every recipient's copy). Skip the reap while any non-mirror
		// dashboard exists; a failed read also skips (uncertain input must not
		// drive an org-wide deletion). The absence timer is kept so the reap
		// resumes if the content disappears.
		if contentHits, cErr := r.searchAllPagesInOrg(ctx, org.OrgID64, api.NewGrafanaSearchParams().
			WithType(api.GrafanaSearchTypeDashboard)); cErr != nil {
			log.Error(cErr, "failed to inspect reap-candidate org for user content; deferring deletion",
				"orgID", org.OrgID64, "name", org.Name)
			continue
		} else if uid := firstNonMirrorUID(contentHits); uid != "" {
			// No per-user reconcile runs for an owner gone from GetAllUsers, and
			// this guard can keep the org forever — the mirror content must be
			// revoked here or its datasources would strand live tenant-scoped
			// credentials indefinitely. User content survives the purge via the
			// content/folder guards.
			log.Info("keeping orphaned aggregated-view org (contains user-authored content); purging its mirror content",
				"orgID", org.OrgID64, "name", org.Name, "userDashboardUID", uid)
			r.cleanupOrphanMirrorContent(ctx, crKey, org.OrgID64,
				map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{},
				true, false)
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
