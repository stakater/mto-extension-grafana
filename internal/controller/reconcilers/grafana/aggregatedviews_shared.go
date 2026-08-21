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
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/spyzhov/ajson"
	corev1 "k8s.io/api/core/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// buildMirrorDSReverse maps every per-tenant mirror datasource UID (from the
// phase-1 bundles) back to its tenant name. This is what turns a dashboard's
// concrete datasource refs into the set of tenants it queries.
func buildMirrorDSReverse(bundles map[string]*tenantBundle) map[string]string {
	reverse := map[string]string{}
	for _, b := range bundles {
		if b == nil {
			continue
		}
		for _, ds := range b.datasources {
			if ds != nil && ds.UID != "" {
				reverse[ds.UID] = b.tenant.Name
			}
		}
	}
	return reverse
}

// unionUIDSet returns the union datasource UIDs built this cycle, including
// protect-only templates (their UID is set even when the model is nil).
func unionUIDSet(templates []*unionTraceTemplate) map[string]struct{} {
	out := make(map[string]struct{}, len(templates))
	for _, t := range templates {
		if t != nil && t.uid != "" {
			out[t.uid] = struct{}{}
		}
	}
	return out
}

// discoverAllShared runs the shared-dashboard discovery pre-pass over every
// existing aggregate-view org in vars.Organisations (Status == Aggregated).
// Driving discovery off the org list — not the user loop — guarantees all
// authors are discovered before any recipient is pushed, and automatically
// covers disabled users' preserved orgs (their shares must survive a
// disablement). Returns the per-author bundles keyed by login and whether
// every bundle was read completely (the m-s- deletion-protection input).
func (r *AggregatedViewsReconciler) discoverAllShared(
	ctx context.Context,
	vars *extv1alpha1.OperatorReconcileVars,
	users []*api.GrafanaUser,
	tenantByOrgID map[int64]*extv1alpha1.TenantOrg,
	bundles map[string]*tenantBundle,
	unionTemplates []*unionTraceTemplate,
) (map[string]*sharedBundle, bool) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.shared")
	reverse := buildMirrorDSReverse(bundles)
	knownUnionUIDs := unionUIDSet(unionTemplates)

	userByLogin := make(map[string]*api.GrafanaUser, len(users))
	for _, u := range users {
		if u != nil && u.Login != "" {
			userByLogin[u.Login] = u
		}
	}

	out := map[string]*sharedBundle{}
	complete := true
	for _, org := range vars.Organisations {
		if org == nil || org.Status != extv1alpha1.TenantOrgStatusAggregated || org.OrgID64 <= 0 {
			continue
		}
		if !IsAggregatedViewOrgName(org.Name) {
			continue
		}
		login := strings.TrimPrefix(org.Name, AggregatedViewOrgNamePrefix)
		// The author login is recovered from a MUTABLE display name, so
		// attribution requires an exact name round-trip AND a real user in this
		// cycle's listing (disabled users are listed too); anything else is
		// skipped — its copies ride the m-s- orphan debounce meanwhile.
		// Residual: a rename to another existing org-less user's exact
		// canonical name still misattributes; access preservation is unaffected
		// (qualification derives from datasource refs, never the author).
		if login == "" || AggregatedViewOrgName(login) != org.Name {
			log.Info("skipping aggregate-view org with non-canonical name (renamed?); not treating as a shared-dashboard author",
				"orgID", org.OrgID64, "orgName", org.Name)
			continue
		}
		user := userByLogin[login]
		if user == nil {
			log.Info("skipping aggregate-view org whose owner is absent from the user listing; not attributing its content",
				"orgID", org.OrgID64, "login", login)
			continue
		}
		bundle := r.discoverSharedDashboards(ctx, org.OrgID64, login,
			reverse, knownUnionUIDs,
			authorTenantsResolver(ctx, r, user, tenantByOrgID))
		out[login] = bundle
		if !bundle.complete {
			complete = false
		}
	}
	return out, complete
}

// authorTenantsResolver returns a memoized lazy resolver for an author's
// current tenant-name set. It is only invoked for dashboards with zero
// tenant-contributing refs (the conservative Q1 default needs the author's
// tenant set); most cycles never pay the extra GetUserOrgs call.
func authorTenantsResolver(
	ctx context.Context,
	r *AggregatedViewsReconciler,
	user *api.GrafanaUser,
	tenantByOrgID map[int64]*extv1alpha1.TenantOrg,
) func() (map[string]struct{}, error) {
	var memo map[string]struct{}
	var memoErr error
	resolved := false
	return func() (map[string]struct{}, error) {
		if resolved {
			return memo, memoErr
		}
		resolved = true
		if user == nil {
			// Author absent from the user listing (mid-deletion or pagination
			// blip): we cannot compute the conservative recipient set.
			memoErr = fmt.Errorf("author not present in the Grafana user listing")
			return memo, memoErr
		}
		memberships, err := r.apiClient.GetUserOrgs(ctx, user.ID)
		if err != nil {
			memoErr = fmt.Errorf("resolving author tenants: %w", err)
			return memo, memoErr
		}
		memo = map[string]struct{}{}
		for _, m := range memberships {
			if t, ok := tenantByOrgID[m.OrgID]; ok {
				memo[t.Name] = struct{}{}
			}
		}
		return memo, nil
	}
}

// discoverSharedDashboards scans one author's aggregate-view org for
// user-authored (non-mirror) dashboards and builds propagation items for the
// shareable ones. Deterministic exclusions (taxonomy fail-closed rows) land in
// withheld; read failures mark the bundle incomplete so shared-copy deletion
// is deferred everywhere this cycle.
func (r *AggregatedViewsReconciler) discoverSharedDashboards(
	ctx context.Context,
	orgID int64,
	authorLogin string,
	reverse map[string]string,
	knownUnionUIDs map[string]struct{},
	authorTenants func() (map[string]struct{}, error),
) *sharedBundle {
	log := logf.FromContext(ctx).WithName("AggregatedViews.shared").
		WithValues("author", authorLogin, "orgID", orgID)
	bundle := &sharedBundle{authorLogin: authorLogin, complete: true}

	hits, err := r.searchAllPagesInOrg(ctx, orgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeDashboard))
	if err != nil {
		e := fmt.Errorf("shared discovery %s: search: %w", authorLogin, err)
		bundle.complete = false
		bundle.buildErrs = append(bundle.buildErrs, e)
		return bundle
	}
	for _, hit := range hits {
		if hit == nil || hit.UID == "" || isMirrorUID(hit.UID) {
			continue // operator-owned mirror content is never re-propagated
		}
		item, withheldReason, err := r.buildSharedItem(ctx, orgID, authorLogin, hit,
			reverse, knownUnionUIDs, authorTenants)
		if err != nil {
			bundle.complete = false
			bundle.buildErrs = append(bundle.buildErrs, err)
			continue
		}
		if withheldReason != "" {
			label := hit.Title
			if label == "" {
				label = hit.UID
			}
			bundle.withheld = append(bundle.withheld, label+": "+withheldReason)
			continue
		}
		bundle.items = append(bundle.items, *item)
	}
	sort.Strings(bundle.withheld)
	if len(bundle.buildErrs) > 0 {
		log.Error(errors.Join(bundle.buildErrs...), "shared discovery incomplete for author org")
	}
	log.V(1).Info("shared dashboards discovered",
		"candidates", len(hits), "shared", len(bundle.items), "withheld", len(bundle.withheld))
	return bundle
}

// buildSharedItem fetches one candidate's full JSON, classifies its datasource
// refs per the taxonomy, and prepares the propagation payload (shared mirror
// UID, mto-shared tag, author-attributing message, per-author folder).
// A non-empty withheldReason means the dashboard is deterministically excluded
// (not an error); a non-nil error means a transient read failure.
func (r *AggregatedViewsReconciler) buildSharedItem(
	ctx context.Context,
	orgID int64,
	authorLogin string,
	hit *api.GrafanaSearchResult,
	reverse map[string]string,
	knownUnionUIDs map[string]struct{},
	authorTenants func() (map[string]struct{}, error),
) (item *sharedItem, withheldReason string, err error) {
	full, err := r.apiClient.GetDashboardFullInOrg(ctx, orgID, hit.UID)
	if err != nil {
		return nil, "", fmt.Errorf("shared %s fetch %s: %w", authorLogin, hit.UID, err)
	}
	if len(full.Dashboard) == 0 {
		return nil, "", fmt.Errorf("shared %s fetch %s: empty dashboard body", authorLogin, hit.UID)
	}
	jsonRoot, err := ajson.Unmarshal(full.Dashboard)
	if err != nil {
		return nil, "", fmt.Errorf("shared %s parse %s: %w", authorLogin, hit.UID, err)
	}

	scan, err := scanSharedDashboardRefs(jsonRoot, reverse, knownUnionUIDs)
	if err != nil {
		return nil, "", fmt.Errorf("shared %s scan %s: %w", authorLogin, hit.UID, err)
	}
	if len(scan.reasons) > 0 {
		return nil, strings.Join(scan.reasons, "; "), nil
	}

	referenced := scan.tenants
	if len(referenced) == 0 && len(scan.unionUIDs) == 0 {
		// Zero tenant-contributing refs (text-only / variable-only / default-DS
		// panels): conservative default — require the author's full tenant set.
		tenants, tErr := authorTenants()
		if tErr != nil {
			return nil, "", fmt.Errorf("shared %s %s: %w", authorLogin, hit.UID, tErr)
		}
		referenced = tenants
	}

	mirrorUID := deriveSharedMirrorUID(authorLogin, hit.UID)
	if err := jsonRoot.AppendObject("uid", ajson.StringNode("", mirrorUID)); err != nil {
		return nil, "", fmt.Errorf("shared %s set uid %s: %w", authorLogin, hit.UID, err)
	}
	for _, k := range []string{"status", "id"} {
		if jsonRoot.HasKey(k) {
			if n, _ := jsonRoot.GetKey(k); n != nil {
				_ = n.Delete()
			}
		}
	}
	if err := ensureSharedTag(jsonRoot); err != nil {
		return nil, "", fmt.Errorf("shared %s tag %s: %w", authorLogin, hit.UID, err)
	}
	newBytes, err := ajson.Marshal(jsonRoot)
	if err != nil {
		return nil, "", fmt.Errorf("shared %s marshal %s: %w", authorLogin, hit.UID, err)
	}

	req := &api.GrafanaDashboardRequest{
		Message:   fmt.Sprintf("Shared from %s by Grafana Extension Operator", AggregatedViewOrgName(authorLogin)),
		FolderUID: deriveSharedFolderUID(authorLogin),
		Overwrite: true,
	}
	if err := json.Unmarshal(newBytes, &req.Dashboard); err != nil {
		return nil, "", fmt.Errorf("shared %s unmarshal %s: %w", authorLogin, hit.UID, err)
	}

	unionUIDs := make([]string, 0, len(scan.unionUIDs))
	for uid := range scan.unionUIDs {
		unionUIDs = append(unionUIDs, uid)
	}
	sort.Strings(unionUIDs)

	return &sharedItem{
		authorLogin:       authorLogin,
		sourceUID:         hit.UID,
		mirrorUID:         mirrorUID,
		title:             hit.Title,
		referencedTenants: referenced,
		unionUIDs:         unionUIDs,
		req:               req,
	}, "", nil
}

// sharedDashboardTag marks propagated copies in the Grafana UI so recipients
// can tell a managed copy (and its author) from their own work.
const sharedDashboardTag = "mto-shared"

// ensureSharedTag marks a copy as propagated from another user's view.
func ensureSharedTag(root *ajson.Node) error { return ensureDashboardTag(root, sharedDashboardTag) }

// ensureDashboardTag appends tag to the dashboard's tags array, creating the
// array when absent. Idempotent (the tag is not duplicated), so the payload —
// and therefore the push hash — is stable across cycles.
func ensureDashboardTag(root *ajson.Node, tag string) error {
	if !root.HasKey("tags") {
		return root.AppendObject("tags", ajson.ArrayNode("", []*ajson.Node{
			ajson.StringNode("", tag),
		}))
	}
	tags, err := root.GetKey("tags")
	if err != nil {
		return fmt.Errorf("getting tags: %w", err)
	}
	if tags.Type() != ajson.Array {
		return nil // unexpected shape; leave the author's content untouched
	}
	for i := 0; i < tags.Size(); i++ {
		t, err := tags.GetIndex(i)
		if err != nil {
			return fmt.Errorf("getting tag %d: %w", i, err)
		}
		if t.Type() == ajson.String {
			if v, err := t.GetString(); err == nil && v == tag {
				return nil
			}
		}
	}
	return tags.AppendArray(ajson.StringNode("", tag))
}

// sharedItemQualifies reports whether one recipient should receive one shared
// dashboard: never the author themself; the recipient's tenant set must cover
// every tenant the dashboard queries; and every referenced union datasource
// must itself materialize in the recipient's org (≥2 in-scope tenants), or the
// copy's union panels would point at a datasource that doesn't exist there.
func sharedItemQualifies(
	item *sharedItem,
	recipientLogin string,
	recipientTenants map[string]struct{},
	recipientBundles []*tenantBundle,
	unionTemplates []*unionTraceTemplate,
) bool {
	if item == nil || recipientLogin == item.authorLogin {
		return false
	}
	if len(item.referencedTenants) == 0 && len(item.unionUIDs) == 0 {
		// Zero-ref dashboard whose author tenant set was empty: nothing to
		// anchor access on; do not propagate.
		return false
	}
	for tenant := range item.referencedTenants {
		if _, ok := recipientTenants[tenant]; !ok {
			return false
		}
	}
	for _, uid := range item.unionUIDs {
		var tmpl *unionTraceTemplate
		for _, t := range unionTemplates {
			if t != nil && t.uid == uid {
				tmpl = t
				break
			}
		}
		if tmpl == nil {
			return false // unknown union ref — fail closed
		}
		if unionTenantHeader(filterBundlesToAllowed(recipientBundles, tmpl.allowedTenants)) == "" {
			return false // recipient has no union DS for this template
		}
	}
	return true
}

// sharedWithheldForStatus bounds an author's withheld list for the CR status.
func sharedWithheldForStatus(withheld []string) []string {
	if len(withheld) <= sharedWithheldStatusLimit {
		return withheld
	}
	out := make([]string, sharedWithheldStatusLimit, sharedWithheldStatusLimit+1)
	copy(out, withheld[:sharedWithheldStatusLimit])
	return append(out, fmt.Sprintf("+%d more (see logs)", len(withheld)-sharedWithheldStatusLimit))
}

// incompleteSharedError joins the concrete discovery errors from incomplete
// author bundles into a status message, so a protection state is debuggable
// from the CR instead of only saying "discovery incomplete".
func incompleteSharedError(bundles map[string]*sharedBundle) string {
	var errs []error
	logins := make([]string, 0, len(bundles))
	for login, b := range bundles {
		if b != nil && !b.complete {
			logins = append(logins, login)
		}
	}
	sort.Strings(logins)
	for _, login := range logins {
		errs = append(errs, bundles[login].buildErrs...)
	}
	if len(errs) == 0 {
		return "shared-dashboard discovery incomplete; shared-copy cleanup deferred to protect existing copies"
	}
	return "shared-dashboard discovery incomplete (copy cleanup deferred): " + errors.Join(errs...).Error()
}

// pushSharedDashboards upserts every qualifying shared copy into one
// recipient's aggregate-view org. Expected UIDs (per-author folder + copies)
// are merged into the expected sets BEFORE any push — the same ordering rule
// as pushAllBundles — so a transient push failure can never orphan-delete an
// already-good copy. Returns the number of copies expected in this org (pushed
// or protected) and per-item errors.
func (r *AggregatedViewsReconciler) pushSharedDashboards(
	ctx context.Context,
	crKey string,
	orgID int64,
	recipientLogin string,
	recipientBundles []*tenantBundle,
	sharedBundles map[string]*sharedBundle,
	unionTemplates []*unionTraceTemplate,
	expectedDashUIDs map[string]struct{},
	expectedFolderUIDs map[string]struct{},
) (received int, errs []error) {
	if len(sharedBundles) == 0 {
		return 0, nil
	}
	log := logf.FromContext(ctx).WithName("AggregatedViews.sharedPush").
		WithValues("recipient", recipientLogin, "orgID", orgID)

	recipientTenants := make(map[string]struct{}, len(recipientBundles))
	for _, b := range recipientBundles {
		if b != nil && b.tenant != nil {
			recipientTenants[b.tenant.Name] = struct{}{}
		}
	}

	authors := make([]string, 0, len(sharedBundles))
	for login := range sharedBundles {
		authors = append(authors, login)
	}
	sort.Strings(authors)

	for _, author := range authors {
		bundle := sharedBundles[author]
		if bundle == nil {
			continue
		}
		var qualifying []*sharedItem
		for i := range bundle.items {
			item := &bundle.items[i]
			if sharedItemQualifies(item, recipientLogin, recipientTenants, recipientBundles, unionTemplates) {
				qualifying = append(qualifying, item)
			}
		}
		if len(qualifying) == 0 {
			continue
		}

		folderUID := deriveSharedFolderUID(author)
		// Expected-before-push: the folder and every qualifying copy are marked
		// expected even if the pushes below fail this cycle.
		expectedFolderUIDs[folderUID] = struct{}{}
		for _, item := range qualifying {
			expectedDashUIDs[item.mirrorUID] = struct{}{}
		}
		received += len(qualifying)

		confirmed := map[string]struct{}{}
		unresolved := map[string]struct{}{}
		if _, fErr := r.dbHelper.ensureFolderInOrg(ctx, orgID, folderUID, "Shared — "+author); fErr != nil {
			// Folder state unknown: skip this author's pushes rather than let
			// Grafana silently place copies at the org root. Retried next cycle.
			unresolved[folderUID] = struct{}{}
			errs = append(errs, fmt.Errorf("shared folder for author %s in org %d: %w", author, orgID, fErr))
		} else {
			confirmed[folderUID] = struct{}{}
		}

		for _, item := range qualifying {
			d := dashboardBundleItem{
				sourceCRName: "shared:" + author + "/" + item.sourceUID,
				mirrorUID:    item.mirrorUID,
				req:          item.req,
			}
			if err := r.pushBundleDashboard(ctx, crKey, orgID, d, confirmed, unresolved, folderUID); err != nil {
				errs = append(errs, err)
			}
		}
		log.V(1).Info("shared copies reconciled", "author", author, "count", len(qualifying))
	}
	return received, errs
}

// runSharedDiscovery is the flag-gated shared-dashboard discovery pre-pass:
// it scans every existing aggregate-view org (disabled users' preserved orgs
// included, so a disablement never wipes an author's dashboards from
// teammates' views), tracks the m-s- deletion-protection state, and emits the
// SharedDashboardsProtected warning event once per transition into protection.
// With the flag off it returns (nil, true) and clears the protection state:
// m-s- copies then become orphans and are reaped — the documented rollback
// semantics.
func (r *AggregatedViewsReconciler) runSharedDiscovery(
	ctx context.Context,
	crKey string,
	cr *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
	users []*api.GrafanaUser,
	tenantByOrgID map[int64]*extv1alpha1.TenantOrg,
	bundles map[string]*tenantBundle,
	unionTemplates []*unionTraceTemplate,
) (map[string]*sharedBundle, bool) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.shared")
	if r.sharedProtectionActive == nil {
		r.sharedProtectionActive = map[string]bool{}
	}
	if cr.Spec.AggregatedViews == nil || !cr.Spec.AggregatedViews.ShareUserDashboards {
		delete(r.sharedProtectionActive, crKey)
		return nil, true
	}
	sharedBundles, sharedComplete := r.discoverAllShared(ctx, vars, users, tenantByOrgID, bundles, unionTemplates)
	protecting := !sharedComplete
	if protecting && !r.sharedProtectionActive[crKey] {
		log.Info("shared-copy deletion deferred: one or more author orgs unreadable or recently missing this cycle")
		if r.recorder != nil {
			r.recorder.Event(cr, corev1.EventTypeWarning, "SharedDashboardsProtected",
				"one or more aggregate-view orgs could not be fully read; shared-dashboard copy cleanup is deferred until reads succeed")
		}
	}
	if !protecting && r.sharedProtectionActive[crKey] {
		log.Info("shared-copy cleanup resumed: all author orgs read completely")
	}
	r.sharedProtectionActive[crKey] = protecting
	return sharedBundles, sharedComplete
}
