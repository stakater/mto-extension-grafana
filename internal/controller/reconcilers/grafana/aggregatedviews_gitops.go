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

	"github.com/spyzhov/ajson"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// datasourceVarType is the templating-variable type whose refs resolve against
// the viewer's own org at view time, making them access-preserving by
// construction and exempt from ref classification.
const datasourceVarType = "datasource"

// GitOpsViewDashboardTag marks a pushed view-dashboard copy. Distinct from the
// ClickOps sharing tag so a reader can tell a platform dashboard shipped as code
// from a colleague's dashboard propagated out of their own view.
const GitOpsViewDashboardTag = "mto-gitops-view"

// errDashboardNotSynchronized is the ordinary race where this operator sees a
// GrafanaDashboard before the Grafana Operator has synchronized it. It protects
// existing copies like any build failure, but is not event-worthy: it fires for
// every newly created dashboard and clears itself within a cycle or two.
var errDashboardNotSynchronized = errors.New("not synchronized by the Grafana Operator this cycle")

// minSafeRefreshInterval is the refresh below which an opted-in dashboard earns a
// warning: a view dashboard's refresh is paid by EVERY reader's browser. The
// author's value is never rewritten — telling them beats changing it silently.
const minSafeRefreshInterval = 30 * time.Second

// gitOpsViewWithheldStatusLimit bounds the per-user withheld/scope status lists
// so a pathological set of dashboards can't bloat the CR status.
const gitOpsViewWithheldStatusLimit = 5

// gitOpsViewEnabled reports whether GitOps aggregate-view dashboards are turned
// on. Every behavior change this feature makes OUTSIDE its own code path — the
// tenant-org push exclusion, the tenant-mirror exclusion, the orphan-protection
// carve-out — must be gated on it, so that with the flag off an annotated
// dashboard behaves exactly as it does today.
func gitOpsViewEnabled(cr *extv1alpha1.Grafana) bool {
	return cr != nil && cr.Spec.AggregatedViews != nil && cr.Spec.AggregatedViews.GitOpsViewDashboards
}

// viewRefPlan is how one referenced base datasource resolves for a recipient.
// It is computed once per reconcile; the choice between union and per-tenant is
// made per user in aggregatedviews_gitops_push.go.
type viewRefPlan struct {
	// baseUID is the datasource UID as authored in the CR (e.g. "tempo").
	baseUID string
	// unionUID is the cross-tenant union datasource UID for this base, or ""
	// when no union datasource is built for it this cycle.
	unionUID string
	// unionAllowedTenants is the union template's own tenant scope, needed to
	// re-check per recipient that their union datasource actually materializes.
	unionAllowedTenants map[string]struct{}
	// allowedTenants is the tenant set this datasource syncs to, from
	// shouldSyncForTenant — so a tenant-scoped datasource can never be resolved
	// against a tenant it does not serve.
	allowedTenants map[string]struct{}
}

// viewDashboardTemplate is one opted-in GrafanaDashboard prepared for push into
// aggregate-view orgs. Everything recipient-INDEPENDENT is resolved here; the
// per-user step only picks a concrete UID per ref and renders.
type viewDashboardTemplate struct {
	crName    string
	baseUID   string
	mirrorUID string
	title     string

	folderTitle string
	folderUID   string

	// body is the normalized dashboard JSON: id/status stripped, legacy alert
	// blocks removed, ownership tag applied, uid set to mirrorUID. Datasource
	// refs are still the authored BASE UIDs — they are rewritten per resolved
	// UID set at render time.
	body []byte

	// refPlans is keyed by base datasource UID, one entry per distinct
	// referenced datasource.
	refPlans map[string]*viewRefPlan

	// allowedTenants is the dashboard's own audience, from shouldSyncForTenant.
	// A user with no tenant in this set is not an audience member and is skipped
	// silently — that is not a withholding.
	allowedTenants map[string]struct{}

	// withheldReason is a deterministic, everyone-affecting exclusion (an
	// unresolvable ref, a library panel). Non-empty means the dashboard is not
	// delivered to anybody, and the reason is reported.
	withheldReason string

	// renderCache memoizes the push payload per resolved UID set, so users whose
	// tenants resolve identically share one marshal. Per-reconcile by
	// construction: templates are rebuilt every cycle, so this needs no crKey
	// namespacing and cannot leak across CRs.
	renderCache map[string]*api.GrafanaDashboardRequest

	// buildErr is a transient failure (unparseable body, non-inline source).
	// Existing copies are RETAINED when it is set — an unreadable source must
	// never drive deletion.
	buildErr error
}

// expected reports whether this template's UIDs should be protected from the
// orphan sweep. A template that failed to build, or is deterministically
// withheld, still protects its existing copies: the first because the input is
// untrustworthy, the second because withholding is re-evaluated every cycle and
// a transient datasource absence must not wipe copies that will qualify again.
func (t *viewDashboardTemplate) expected() bool { return t != nil && t.mirrorUID != "" }

// deliverable reports whether the template can actually be pushed to anyone.
func (t *viewDashboardTemplate) deliverable() bool {
	return t != nil && t.buildErr == nil && t.withheldReason == "" && len(t.body) > 0
}

// buildGitOpsViewTemplates is phase 1c: it turns every opted-in GrafanaDashboard
// CR into a recipient-independent template. It runs after the union templates
// (phase 1b) because ref planning needs to know which base datasources have a
// union counterpart this cycle, and before any per-user push so every user sees
// the same set.
//
// eligible carries CRs regardless of their DashboardSynchronized condition: a CR
// that flaps unhealthy must keep protecting its existing copies rather than have
// them reaped as orphans. skippedCRs holds duplicate-UID losers (oldest wins).
func (r *AggregatedViewsReconciler) buildGitOpsViewTemplates(
	ctx context.Context,
	cr *extv1alpha1.Grafana,
	crKey string,
	tenants []*extv1alpha1.TenantOrg,
	datasources []*grafanav1beta1.GrafanaDatasource,
	synchronized []*grafanav1beta1.GrafanaDashboard,
	eligible []*grafanav1beta1.GrafanaDashboard,
	skippedCRs map[string]struct{},
	unionTemplates []*unionTraceTemplate,
) []*viewDashboardTemplate {
	log := logf.FromContext(ctx).WithName("AggregatedViews.gitopsView")

	// One allowed-tenant set per base datasource UID, resolved once per reconcile
	// through shouldSyncForTenant. Presence in this map is also the "is this a
	// known synchronized datasource" test the ref planner needs.
	dsAllowed := make(map[string]map[string]struct{}, len(datasources))
	for _, ds := range datasources {
		if ds != nil && ds.Spec.Datasource != nil && ds.Spec.Datasource.UID != "" {
			dsAllowed[ds.Spec.Datasource.UID] = allowedTenantSet(cr, ds.GetAnnotations(), tenants)
		}
	}
	unionByBaseUID := unionTemplatesByBaseUID(dsAllowed, unionTemplates)

	// Renderable CRs come from the synchronized listing; the eligible listing
	// only contributes UID protection for CRs we cannot render this cycle.
	synchronizedByName := make(map[string]struct{}, len(synchronized))
	for _, d := range synchronized {
		if d != nil {
			synchronizedByName[d.Name] = struct{}{}
		}
	}

	out := make([]*viewDashboardTemplate, 0, len(eligible))
	for _, source := range eligible {
		if source == nil || !isAggregateViewDashboard(source.GetAnnotations()) {
			continue
		}
		if _, skipped := skippedCRs[source.Name]; skipped {
			log.Info("skipping aggregate-view dashboard: duplicate dashboard UID (older CR wins)",
				"resource", source.Name)
			continue
		}
		if _, ok := synchronizedByName[source.Name]; !ok {
			// Present in the cluster but not synchronized this cycle: protect its
			// copies, do not render. Rendering from an unsynchronized CR would push
			// content the Grafana Operator has not accepted.
			if uid := extractDashboardUID(source); uid != "" {
				out = append(out, &viewDashboardTemplate{
					crName:    source.Name,
					baseUID:   uid,
					mirrorUID: deriveGitOpsViewUID(uid),
					buildErr:  fmt.Errorf("dashboard %s: %w", source.Name, errDashboardNotSynchronized),
				})
			}
			continue
		}
		out = append(out, r.buildGitOpsViewTemplate(ctx, cr, crKey, source, tenants, dsAllowed, unionByBaseUID))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].crName < out[j].crName })
	log.V(1).Info("aggregate-view dashboard templates built", "count", len(out))
	return out
}

// gitOpsViewDuplicateLosers returns the names of opted-in CRs that lose a
// duplicate-base-UID contest, oldest CR winning — the same rule
// detectDuplicateDashboards applies on the tenant path. Scoped to opted-in CRs
// only, because that is where a collision actually matters: two view dashboards
// sharing a base UID derive the SAME m-g- UID and would overwrite each other
// every cycle, reloading every viewer's browser on each flip. A view CR and a
// tenant CR sharing a base UID derive different UIDs and do not collide.
func gitOpsViewDuplicateLosers(ctx context.Context, sources []*grafanav1beta1.GrafanaDashboard) map[string]struct{} {
	log := logf.FromContext(ctx).WithName("AggregatedViews.gitopsView")
	type winner struct {
		name      string
		createdAt metav1.Time
	}
	seen := map[string]winner{}
	losers := map[string]struct{}{}
	for _, source := range sources {
		if source == nil || !isAggregateViewDashboard(source.GetAnnotations()) {
			continue
		}
		uid := extractDashboardUID(source)
		if uid == "" {
			continue
		}
		held, ok := seen[uid]
		if !ok {
			seen[uid] = winner{name: source.Name, createdAt: source.CreationTimestamp}
			continue
		}
		older, newer := held.name, source.Name
		if source.CreationTimestamp.Before(&held.createdAt) {
			older, newer = source.Name, held.name
			seen[uid] = winner{name: source.Name, createdAt: source.CreationTimestamp}
		}
		losers[newer] = struct{}{}
		log.Error(fmt.Errorf("duplicate aggregate-view dashboard UID %q: %q conflicts with older %q", uid, newer, older),
			"skipping the newer aggregate-view dashboard CR")
	}
	return losers
}

// runGitOpsViewPhase is the flag-gated phase 1c entry point: it lists the
// dashboard CRs, builds a template per opted-in one, and reports every
// deterministic problem as an event. It returns the templates and whether the
// LISTING succeeded — a failed listing means the template set may be missing
// still-valid dashboards, so their copies would look like orphans and deletion
// must be deferred. An individual template's build error needs no such global
// freeze: that template still marks its own UID expected.
func (r *AggregatedViewsReconciler) runGitOpsViewPhase(
	ctx context.Context,
	cr *extv1alpha1.Grafana,
	crKey string,
	tenantOrgs []*extv1alpha1.TenantOrg,
	datasources []*grafanav1beta1.GrafanaDatasource,
	synchronized []*grafanav1beta1.GrafanaDashboard,
	unionTemplates []*unionTraceTemplate,
) ([]*viewDashboardTemplate, bool) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.gitopsView")
	if !gitOpsViewEnabled(cr) {
		return nil, true
	}

	// The eligible listing ignores the DashboardSynchronized condition on purpose:
	// a CR that flaps unhealthy must keep protecting its existing copies instead
	// of having them reaped as orphans.
	eligible, err := r.dbHelper.getEligibleDashboards(ctx, cr)
	if err != nil {
		log.Error(err, "failed to list eligible dashboards for aggregate-view templates; deferring orphan deletion")
		if r.recorder != nil {
			r.recorder.Event(cr, corev1.EventTypeWarning, "GitOpsViewDashboardsProtected",
				"could not list GrafanaDashboard resources; GitOps view-dashboard copy cleanup is deferred until the read succeeds")
		}
		return nil, false
	}

	templates := r.buildGitOpsViewTemplates(ctx, cr, crKey, tenantOrgs, datasources,
		synchronized, eligible, gitOpsViewDuplicateLosers(ctx, eligible), unionTemplates)
	for _, t := range templates {
		switch {
		case errors.Is(t.buildErr, errDashboardNotSynchronized):
			// Expected on every newly created dashboard: we saw the CR before the
			// Grafana Operator finished with it. Copies are protected; nobody needs
			// a warning event for a race that clears itself.
			log.V(1).Info("aggregate-view dashboard not synchronized yet; existing copies retained",
				"resource", t.crName)
		case t.buildErr != nil:
			log.Error(t.buildErr, "aggregate-view dashboard could not be prepared; existing copies retained",
				"resource", t.crName)
			r.reportGitOpsViewEvent(cr, crKey, t.crName, "GitOpsViewDashboardInvalid",
				fmt.Sprintf("dashboard %q: %v", t.crName, t.buildErr))
		case t.withheldReason != "":
			// V(1): a standing condition, re-evaluated every ~10s. The latched event
			// below carries the signal and the CR status carries the detail; logging
			// it at INFO every cycle buried real activity during smoke testing.
			log.V(1).Info("aggregate-view dashboard withheld from every user",
				"resource", t.crName, "reason", t.withheldReason)
			r.reportGitOpsViewEvent(cr, crKey, t.crName, "GitOpsViewDashboardInvalid",
				fmt.Sprintf("dashboard %q withheld: %s", t.crName, t.withheldReason))
		default:
			// Healthy again: forget the last problem so a recurrence re-reports.
			r.clearGitOpsViewEvent(crKey, t.crName, "GitOpsViewDashboardInvalid")
		}
	}
	return templates, true
}

// gitOpsViewReportKey namespaces the per-dashboard event latch by CR and reason.
// Per-CR because the stage reconciler is memoized across every Grafana CR;
// per-reason so an "alert stripped" notice cannot suppress an unrelated
// "invalid" one for the same dashboard.
func gitOpsViewReportKey(crKey, crName, reason string) string {
	return crKey + "/" + crName + "/" + reason
}

// reportGitOpsViewEvent emits a Warning only when this (dashboard, reason)
// message is new or changed. Every condition here is a standing property of a
// dashboard, so an unlatched event would post every reconcile and drown the CR's
// event list.
func (r *AggregatedViewsReconciler) reportGitOpsViewEvent(cr *extv1alpha1.Grafana, crKey, crName, reason, message string) {
	if r.gitOpsViewReported == nil {
		r.gitOpsViewReported = map[string]string{}
	}
	key := gitOpsViewReportKey(crKey, crName, reason)
	if r.gitOpsViewReported[key] == message {
		return
	}
	r.gitOpsViewReported[key] = message
	if r.recorder != nil && cr != nil {
		r.recorder.Event(cr, corev1.EventTypeWarning, reason, message)
	}
}

// clearGitOpsViewEvent forgets a latched condition so a recurrence re-reports.
func (r *AggregatedViewsReconciler) clearGitOpsViewEvent(crKey, crName, reason string) {
	delete(r.gitOpsViewReported, gitOpsViewReportKey(crKey, crName, reason))
}

// unionTemplatesByBaseUID maps a base datasource UID to the union template built
// for it this cycle, by re-deriving the union UID from the base rather than
// storing a back-reference on the template.
func unionTemplatesByBaseUID(
	dsAllowed map[string]map[string]struct{},
	unionTemplates []*unionTraceTemplate,
) map[string]*unionTraceTemplate {
	out := make(map[string]*unionTraceTemplate, len(unionTemplates))
	if len(unionTemplates) == 0 {
		return out
	}
	byUID := make(map[string]*unionTraceTemplate, len(unionTemplates))
	for _, t := range unionTemplates {
		if t != nil && t.uid != "" {
			byUID[t.uid] = t
		}
	}
	for baseUID := range dsAllowed {
		if t, ok := byUID[deriveUnionMirrorUID(baseUID)]; ok {
			out[baseUID] = t
		}
	}
	return out
}

// buildGitOpsViewTemplate prepares one CR: validates the source, normalizes the
// body, and plans every datasource ref. Deterministic exclusions land in
// withheldReason; transient failures in buildErr. Both keep the mirror UID set
// so existing copies stay protected.
func (r *AggregatedViewsReconciler) buildGitOpsViewTemplate(
	ctx context.Context,
	cr *extv1alpha1.Grafana,
	crKey string,
	source *grafanav1beta1.GrafanaDashboard,
	tenants []*extv1alpha1.TenantOrg,
	dsAllowed map[string]map[string]struct{},
	unionByBaseUID map[string]*unionTraceTemplate,
) *viewDashboardTemplate {
	log := logf.FromContext(ctx).WithName("AggregatedViews.gitopsView").WithValues("resource", source.Name)

	baseUID := extractDashboardUID(source)
	t := &viewDashboardTemplate{
		crName:         source.Name,
		baseUID:        baseUID,
		folderTitle:    gitOpsViewFolderTitle(source.GetAnnotations()),
		allowedTenants: allowedTenantSet(cr, source.GetAnnotations(), tenants),
		refPlans:       map[string]*viewRefPlan{},
	}
	t.folderUID = deriveGitOpsViewFolderUID(t.folderTitle)

	// Set the mirror UID as early as one is known, so a template that fails below
	// still protects its existing copies from the orphan sweep.
	if baseUID != "" {
		t.mirrorUID = deriveGitOpsViewUID(baseUID)
	}

	// Body checks come BEFORE the UID check, and the order is load-bearing for
	// the message the user sees. A gzipJson/configMapRef/url/grafanaCom dashboard
	// has no inline body, so extractDashboardUID finds no uid either — reporting
	// "no UID" there would send the author looking for the wrong problem.
	if strings.TrimSpace(source.Spec.JSON) == "" {
		t.buildErr = fmt.Errorf("aggregate-view dashboard %s: only an inline spec.json body is supported (gzipJson, configMapRef, url, and grafanaCom sources are not)", source.Name)
		return t
	}

	root, err := ajson.Unmarshal([]byte(source.Spec.JSON))
	if err != nil {
		t.buildErr = fmt.Errorf("aggregate-view dashboard %s: parsing spec.json: %w", source.Name, err)
		return t
	}
	if baseUID == "" {
		t.buildErr = fmt.Errorf(`aggregate-view dashboard %s has no UID: set "uid" inside spec.json (or spec.customUID where your GrafanaDashboard CRD still has that field)`, source.Name)
		return t
	}
	if title, ok := stringKey(root, "title"); ok {
		t.title = title
	}

	strippedAlerts, planErr := r.planViewDashboardRefs(t, root, dsAllowed, unionByBaseUID)
	if planErr != nil {
		t.buildErr = fmt.Errorf("aggregate-view dashboard %s: scanning datasource refs: %w", source.Name, planErr)
		return t
	}
	if len(strippedAlerts) > 0 {
		// Legacy per-panel alert blocks would create alert rules in EVERY
		// recipient's org. The traversal never descends into them, so their inner
		// refs are unclassified — removing the block wholesale is the only safe
		// treatment. The author's source is untouched.
		log.Info("removed legacy per-panel alert block(s) from an aggregate-view dashboard copy; migrate to unified alerting",
			"panels", strippedAlerts)
		r.reportGitOpsViewEvent(cr, crKey, source.Name, "GitOpsViewDashboardAlertStripped",
			fmt.Sprintf("dashboard %q: removed legacy alert block(s) from panel(s) %s before pushing to aggregate views",
				source.Name, strings.Join(strippedAlerts, ", ")))
	}
	if t.withheldReason != "" {
		return t
	}

	r.warnOnAggressiveRefresh(ctx, cr, crKey, source.Name, root)

	if err := normalizeViewDashboardBody(root, t.mirrorUID); err != nil {
		t.buildErr = fmt.Errorf("aggregate-view dashboard %s: normalizing body: %w", source.Name, err)
		return t
	}
	body, err := ajson.Marshal(root)
	if err != nil {
		t.buildErr = fmt.Errorf("aggregate-view dashboard %s: marshaling body: %w", source.Name, err)
		return t
	}
	t.body = body
	return t
}

// allowedTenantSet resolves which tenants a resource syncs to, through the same
// shouldSyncForTenant the tenant-org path and the union datasource templates
// use — so spec.scaffolding.mode is honored and there is no second scoping
// mechanism to keep in sync.
func allowedTenantSet(cr *extv1alpha1.Grafana, annotations map[string]string, tenants []*extv1alpha1.TenantOrg) map[string]struct{} {
	out := make(map[string]struct{}, len(tenants))
	for _, tenant := range tenants {
		if tenant == nil || tenant.Name == "" {
			continue
		}
		if shouldSyncForTenant(cr, annotations, tenant.Name) {
			out[tenant.Name] = struct{}{}
		}
	}
	return out
}
