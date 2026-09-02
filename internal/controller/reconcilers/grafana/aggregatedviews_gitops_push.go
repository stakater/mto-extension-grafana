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
	"fmt"
	"sort"
	"strings"

	"github.com/spyzhov/ajson"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// gitOpsViewInput carries phase 1c's output into the per-user reconcile.
// listingOK is false when the dashboard listing itself failed, meaning the
// template set may be missing still-valid dashboards — orphan DELETION must be
// skipped, or copies whose CR was only transiently unreadable are wiped. An
// individual template's buildErr does NOT set this: that template still marks
// its own UID expected, which is precise protection rather than a global freeze.
type gitOpsViewInput struct {
	enabled    bool
	templates  []*viewDashboardTemplate
	listingOK  bool
	perDashRcv *gitOpsViewReport
}

// gitOpsViewReport accumulates the CR-level per-dashboard delivery counts across
// the per-user loop.
type gitOpsViewReport struct {
	order []string
	rows  map[string]*extv1alpha1.GitOpsViewDashboardStatus
}

// newGitOpsViewReport seeds one row per template so a dashboard nobody received
// still appears in status — "0 received" is the answer to "why can't anyone see
// it?", and an absent row would look like the dashboard was never considered.
func newGitOpsViewReport(templates []*viewDashboardTemplate) *gitOpsViewReport {
	rep := &gitOpsViewReport{rows: make(map[string]*extv1alpha1.GitOpsViewDashboardStatus, len(templates))}
	for _, t := range templates {
		if t == nil || t.crName == "" {
			continue
		}
		row := &extv1alpha1.GitOpsViewDashboardStatus{Name: t.crName, MirrorUID: t.mirrorUID}
		if t.buildErr != nil {
			row.Error = t.buildErr.Error()
		} else if t.withheldReason != "" {
			row.Error = t.withheldReason
		}
		rep.rows[t.crName] = row
		rep.order = append(rep.order, t.crName)
	}
	return rep
}

func (rep *gitOpsViewReport) recordReceived(crName string) {
	if rep == nil {
		return
	}
	if row, ok := rep.rows[crName]; ok {
		row.Received++
	}
}

func (rep *gitOpsViewReport) recordWithheld(crName string) {
	if rep == nil {
		return
	}
	if row, ok := rep.rows[crName]; ok {
		row.Withheld++
	}
}

// statuses returns the report in stable CR-name order.
func (rep *gitOpsViewReport) statuses() []extv1alpha1.GitOpsViewDashboardStatus {
	if rep == nil || len(rep.order) == 0 {
		return nil
	}
	names := make([]string, len(rep.order))
	copy(names, rep.order)
	sort.Strings(names)
	out := make([]extv1alpha1.GitOpsViewDashboardStatus, 0, len(names))
	for _, name := range names {
		if row, ok := rep.rows[name]; ok && row != nil {
			out = append(out, *row)
		}
	}
	return out
}

// gitOpsViewPushResult is one user's outcome for the whole opted-in set.
type gitOpsViewPushResult struct {
	// received counts copies expected in this user's org (pushed or protected).
	received int
	// withheld holds "<label>: <reason>" for dashboards deliberately not
	// delivered to this user. A user who is simply outside a dashboard's
	// audience is NOT listed — that is not a withholding.
	withheld []string
	// scopes holds "<label>: <tenant>|<tenant>" per delivered copy, so silent
	// narrowing (the user holds more tenants than the datasource serves) is
	// visible in status.
	scopes []string
	errs   []error
}

// gitOpsViewMessage is the save message on every view-dashboard copy, so a
// recipient reading the dashboard's version history can see where it came from.
const gitOpsViewMessage = "Managed by Grafana Extension Operator (GitOps aggregate-view dashboard)"

// pushGitOpsViewDashboards resolves and upserts every opted-in dashboard the
// user qualifies for into their aggregate-view org.
//
// Expected UIDs (the folder and every copy) are merged into the expected sets
// BEFORE any push — the same ordering rule as pushAllBundles and
// pushSharedDashboards — so a transient push failure can never orphan-delete an
// already-good copy. A template that failed to build or is withheld also
// contributes its UID: untrustworthy or momentarily-unqualified input must never
// drive deletion.
func (r *AggregatedViewsReconciler) pushGitOpsViewDashboards(
	ctx context.Context,
	crKey string,
	orgID int64,
	login string,
	userBundles []*tenantBundle,
	input gitOpsViewInput,
	expectedDashUIDs map[string]struct{},
	expectedFolderUIDs map[string]struct{},
) gitOpsViewPushResult {
	var out gitOpsViewPushResult
	templates := input.templates
	if len(templates) == 0 {
		return out
	}
	log := logf.FromContext(ctx).WithName("AggregatedViews.gitopsPush").
		WithValues("login", login, "orgID", orgID)

	userTenants := tenantNameSet(userBundles)
	mirrorDSUIDs := bundleDatasourceUIDs(userBundles)

	// Folders are ensured lazily, once per distinct folder, and only for
	// dashboards this user actually receives.
	confirmedFolders := map[string]struct{}{}
	unresolvedFolders := map[string]struct{}{}

	for _, t := range templates {
		if !t.expected() {
			continue
		}
		label := t.statusLabel()

		if t.buildErr != nil {
			// Source unreadable, so the desired content is unknown: protect the
			// existing copy. Unknown input must never drive deletion.
			expectedDashUIDs[t.mirrorUID] = struct{}{}
			expectedFolderUIDs[t.folderUID] = struct{}{}
			continue
		}
		// Deliberately after the buildErr branch: an unreadable source makes the
		// audience untrustworthy too, and protecting the copy must not depend on it.
		if len(intersectTenants(userTenants, t.allowedTenants)) == 0 {
			continue // not this user's dashboard at all; silent by design
		}
		if t.withheldReason != "" {
			// Deterministically unshippable. NOT marked expected, so an existing copy
			// is reaped rather than left with dangling refs — a broken panel is worse
			// than an absent dashboard. Transient causes cannot reach here: they are
			// buildErrs above, or force inputsTrustworthy=false.
			out.withheld = append(out.withheld, label+": "+t.withheldReason)
			input.perDashRcv.recordWithheld(t.crName)
			continue
		}

		resolved, effective, reason, isAudience := resolveViewDashboardForUser(t, userTenants, mirrorDSUIDs, userBundles)
		if !isAudience {
			continue // outside this dashboard's audience; silent by design
		}
		if reason != "" {
			// This reader cannot be served correctly; same rule as above, so an
			// earlier copy is reaped rather than left resolving to nothing.
			out.withheld = append(out.withheld, label+": "+reason)
			input.perDashRcv.recordWithheld(t.crName)
			continue
		}

		// Expected-before-push.
		expectedDashUIDs[t.mirrorUID] = struct{}{}
		expectedFolderUIDs[t.folderUID] = struct{}{}
		out.received++
		out.scopes = append(out.scopes, label+": "+strings.Join(effective, "|"))
		input.perDashRcv.recordReceived(t.crName)

		if err := r.ensureGitOpsViewFolder(ctx, orgID, t, confirmedFolders, unresolvedFolders); err != nil {
			out.errs = append(out.errs, err)
		}

		req, err := t.renderRequest(resolved)
		if err != nil {
			out.errs = append(out.errs, fmt.Errorf("aggregate-view org %d: rendering %s: %w", orgID, t.crName, err))
			continue
		}
		item := dashboardBundleItem{
			sourceCRName: "gitopsview:" + t.crName,
			mirrorUID:    t.mirrorUID,
			req:          req,
		}
		if err := r.pushBundleDashboard(ctx, crKey, orgID, item, confirmedFolders, unresolvedFolders, ""); err != nil {
			out.errs = append(out.errs, err)
		}
	}

	sort.Strings(out.withheld)
	sort.Strings(out.scopes)
	log.V(1).Info("aggregate-view GitOps dashboards reconciled",
		"received", out.received, "withheld", len(out.withheld))
	return out
}

// ensureGitOpsViewFolder creates the destination folder once per push, recording
// it as confirmed or unresolved. An unknown folder must never be pushed as a
// folderUID — Grafana would silently place the dashboard at the org root.
func (r *AggregatedViewsReconciler) ensureGitOpsViewFolder(
	ctx context.Context,
	orgID int64,
	t *viewDashboardTemplate,
	confirmed, unresolved map[string]struct{},
) error {
	if _, done := confirmed[t.folderUID]; done {
		return nil
	}
	if _, done := unresolved[t.folderUID]; done {
		return nil
	}
	if _, err := r.dbHelper.ensureFolderInOrg(ctx, orgID, t.folderUID, t.folderTitle); err != nil {
		unresolved[t.folderUID] = struct{}{}
		return fmt.Errorf("aggregate-view org %d: GitOps view folder %q: %w", orgID, t.folderTitle, err)
	}
	confirmed[t.folderUID] = struct{}{}
	return nil
}

// resolveViewDashboardForUser picks a concrete datasource UID per ref for one
// reader. The tenant set behind a ref is the three-way intersection of the
// reader's tenants, the dashboard's, and the datasource's — every term from
// shouldSyncForTenant, so scaffolding mode is honored without a second mechanism.
// 2+ tenants resolve to the union datasource, exactly 1 to that tenant's mirror.
//
// isAudience false = the dashboard's scope excludes this reader (a silent skip,
// not a withholding). reason non-empty = an audience member whose ref would not
// resolve.
func resolveViewDashboardForUser(
	t *viewDashboardTemplate,
	userTenants map[string]struct{},
	mirrorDSUIDs map[string]struct{},
	userBundles []*tenantBundle,
) (resolved map[string]string, effective []string, reason string, isAudience bool) {
	audience := intersectTenants(userTenants, t.allowedTenants)
	if len(audience) == 0 {
		return nil, nil, "", false
	}

	resolved = make(map[string]string, len(t.refPlans))
	effectiveSet := map[string]struct{}{}

	bases := make([]string, 0, len(t.refPlans))
	for base := range t.refPlans {
		bases = append(bases, base)
	}
	sort.Strings(bases) // deterministic reason text and render signature

	for _, base := range bases {
		plan := t.refPlans[base]
		inScope := intersectTenants(audience, plan.allowedTenants)
		switch len(inScope) {
		case 0:
			return nil, nil, fmt.Sprintf("datasource %q serves none of your tenants", base), true
		case 1:
			tenant := soleTenant(inScope)
			uid := deriveMirrorUID(tenant, base)
			if _, ok := mirrorDSUIDs[uid]; !ok {
				// The datasource is scoped to a tenant this user has, but no mirror
				// of it exists in their view this cycle (a phase-1 build failure).
				// Pushing would point the panel at a UID that is not there.
				return nil, nil, fmt.Sprintf("datasource %q is not mirrored into your view yet", base), true
			}
			resolved[base] = uid
		default:
			if plan.unionUID == "" {
				return nil, nil, fmt.Sprintf("datasource %q spans %d of your tenants but has no cross-tenant union datasource; enable unionTraceDatasource or scope the dashboard to one tenant", base, len(inScope)), true
			}
			if unionTenantHeader(filterBundlesToAllowed(userBundles, plan.unionAllowedTenants)) == "" {
				return nil, nil, fmt.Sprintf("the cross-tenant union datasource for %q does not exist in your view", base), true
			}
			resolved[base] = plan.unionUID
		}
		for tenant := range inScope {
			effectiveSet[tenant] = struct{}{}
		}
	}

	// The renderer matches refs as WRITTEN, which for a normalized form is not the
	// base UID the plan is keyed by — without these entries the author's own
	// datasource survives into every reader's copy.
	for literal, base := range t.refLiterals {
		if uid, ok := resolved[base]; ok {
			resolved[literal] = uid
		}
	}

	if len(t.refPlans) == 0 {
		// No tenant-contributing refs (text-only, or variable-only): nothing to
		// resolve, and nothing tenant-specific to leak. Every audience member gets
		// it, and the effective scope is their audience.
		effectiveSet = audience
	}

	effective = make([]string, 0, len(effectiveSet))
	for tenant := range effectiveSet {
		effective = append(effective, tenant)
	}
	sort.Strings(effective)
	return resolved, effective, "", true
}

// renderRequest returns the push payload for one resolved UID set, memoized per
// signature: users whose tenants resolve identically share one marshal, so cost
// tracks distinct audience signatures rather than user count.
func (t *viewDashboardTemplate) renderRequest(resolved map[string]string) (*api.GrafanaDashboardRequest, error) {
	sig := renderSignature(resolved)
	if t.renderCache == nil {
		t.renderCache = map[string]*api.GrafanaDashboardRequest{}
	}
	if cached, ok := t.renderCache[sig]; ok {
		return cached, nil
	}

	root, err := ajson.Unmarshal(t.body)
	if err != nil {
		return nil, fmt.Errorf("re-parsing normalized body: %w", err)
	}
	if err := rewriteViewDSRefs(root, resolved); err != nil {
		return nil, fmt.Errorf("rewriting datasource refs: %w", err)
	}
	body, err := ajson.Marshal(root)
	if err != nil {
		return nil, fmt.Errorf("marshaling rendered body: %w", err)
	}
	req := &api.GrafanaDashboardRequest{
		Message:   gitOpsViewMessage,
		FolderUID: t.folderUID,
		Overwrite: true,
	}
	if err := json.Unmarshal(body, &req.Dashboard); err != nil {
		return nil, fmt.Errorf("decoding rendered body: %w", err)
	}
	t.renderCache[sig] = req
	return req, nil
}

// renderSignature is a stable key for one resolved UID set.
func renderSignature(resolved map[string]string) string {
	if len(resolved) == 0 {
		return ""
	}
	pairs := make([]string, 0, len(resolved))
	for base, uid := range resolved {
		pairs = append(pairs, base+"=>"+uid)
	}
	sort.Strings(pairs)
	return strings.Join(pairs, ",")
}

// rewriteViewDSRefs rewrites every object-form datasource ref whose UID is in
// resolved, leaving builtins, template-variable refs, and uid-less refs alone.
// It rides the same traversal as the planner, so the two cannot disagree about
// which nodes exist. Idempotent: a UID already rewritten is not a key in
// resolved, so a second pass is a no-op.
func rewriteViewDSRefs(root *ajson.Node, resolved map[string]string) error {
	if len(resolved) == 0 {
		return nil
	}
	rewrite := func(node *ajson.Node) error {
		if node == nil || !node.HasKey("datasource") {
			return nil
		}
		ds, err := node.GetKey("datasource")
		if err != nil {
			return fmt.Errorf("getting datasource: %w", err)
		}
		if ds == nil || ds.Type() != ajson.Object || !ds.HasKey("uid") {
			return nil
		}
		uid, err := ds.MustKey("uid").GetString()
		if err != nil {
			return nil
		}
		target, ok := resolved[uid]
		if !ok {
			return nil
		}
		fields := map[string]*ajson.Node{"uid": ajson.StringNode("", target)}
		if typ, ok := stringKey(ds, "type"); ok {
			fields["type"] = ajson.StringNode("", typ)
		}
		return ds.SetObject(fields)
	}
	return walkDashboardDSRefs(root, dashboardDSRefVisitor{
		visitRefNode: rewrite,
		visitTemplatingItem: func(item *ajson.Node) error {
			if typ, ok := stringKey(item, "type"); ok && typ == datasourceVarType {
				return nil
			}
			return rewrite(item)
		},
	})
}

// statusLabel is how a dashboard is named in status lists: its title when it has
// one, else the CR name.
func (t *viewDashboardTemplate) statusLabel() string {
	if t.title != "" {
		return t.title
	}
	return t.crName
}

// tenantNameSet is the set of tenant names behind a user's bundles.
func tenantNameSet(bundles []*tenantBundle) map[string]struct{} {
	out := make(map[string]struct{}, len(bundles))
	for _, b := range bundles {
		if b != nil && b.tenant != nil && b.tenant.Name != "" {
			out[b.tenant.Name] = struct{}{}
		}
	}
	return out
}

// bundleDatasourceUIDs is the set of mirror datasource UIDs that will exist in
// this user's view, used to refuse a ref whose datasource is not actually there.
func bundleDatasourceUIDs(bundles []*tenantBundle) map[string]struct{} {
	out := map[string]struct{}{}
	for _, b := range bundles {
		if b == nil {
			continue
		}
		for _, ds := range b.datasources {
			if ds != nil && ds.UID != "" {
				out[ds.UID] = struct{}{}
			}
		}
	}
	return out
}

// intersectTenants returns the tenants present in both sets.
func intersectTenants(a, b map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(a))
	for name := range a {
		if _, ok := b[name]; ok {
			out[name] = struct{}{}
		}
	}
	return out
}

// soleTenant returns the only member of a single-element set.
func soleTenant(set map[string]struct{}) string {
	for name := range set {
		return name
	}
	return ""
}
