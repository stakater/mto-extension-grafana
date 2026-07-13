/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

// Package grafana — AggregatedViewsReconciler is split across four files
// to keep each under the 500-line guideline:
//
//	aggregatedviews.go          — types, constructor, top-level Reconcile
//	aggregatedviews_bundles.go  — phase 1: per-tenant bundle building
//	aggregatedviews_push.go     — phase 2: per-user org/membership/push
//	aggregatedviews_cleanup.go  — orphan content + orphan org cleanup
package grafana

import (
	"context"
	"errors"
	"sort"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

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

	// Hash cache for mirror DASHBOARD upserts — skips unchanged pushes so users'
	// browsers don't reload every reconcile. Keyed by "aggregated:orgID:uid".
	// Datasources are intentionally not cached: they're re-asserted every
	// reconcile (operator stays the source of truth) and re-pushing one doesn't
	// reload browsers.
	dashHashCache map[string]string

	// absentOrgSince records, per aggregate-view org, the wall-clock time it FIRST
	// became a deletion candidate (its owner absent from GetAllUsers). Keyed by
	// "<crKey>/<orgName>". Reset when the owner reappears; dropped when the org is
	// reaped. In-memory (like dashHashCache): an operator restart resets the
	// timers, which only ever DELAYS a legitimate deletion — never causes a
	// premature one.
	//
	// The grace is measured in WALL-CLOCK TIME, not reconcile cycles: reconciles
	// fire far faster than once per cycle-worth-of-time during a burst window
	// (AggregatedViewsBurstInterval, ~2s) and on every watched-resource event, so
	// a cycle count would be burned in seconds — exactly during the user-churn
	// window (a login storm on a >1000-user instance keeps shifting GetAllUsers
	// offsets) that the grace exists to survive.
	absentOrgSince map[string]time.Time

	// orgAbsenceGrace is how long an aggregate-view org's owner must be
	// continuously absent from GetAllUsers before the org is reaped. It must
	// comfortably exceed AggregatedViewsBurstWindow so a login storm can't burn it.
	// The zero value (directly-constructed reconciler, e.g. in unit tests) means no
	// grace — reap on first absence; production always goes through
	// NewAggregatedViewsReconciler, which sets the default.
	orgAbsenceGrace time.Duration

	// nowFn is the clock (time.Now in production; overridable in tests).
	nowFn func() time.Time
}

// defaultOrgAbsenceGrace is how long an aggregate-view org's owner may be absent
// from GetAllUsers before the org is reaped. Comfortably larger than
// AggregatedViewsBurstWindow (60s) so a burst of reconciles during a login storm
// can't exhaust the grace and delete a live user's org + content.
const defaultOrgAbsenceGrace = 5 * time.Minute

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
		dashHashCache:   map[string]string{},
		absentOrgSince:  map[string]time.Time{},
		orgAbsenceGrace: defaultOrgAbsenceGrace,
		nowFn:           time.Now,
	}
}

// now returns the current time via the injected clock, defaulting to time.Now
// for directly-constructed reconcilers (e.g. unit tests).
func (r *AggregatedViewsReconciler) now() time.Time {
	if r.nowFn != nil {
		return r.nowFn()
	}
	return time.Now()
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

	// complete is false when any phase-1 source read for this tenant failed
	// (folder listing, datasource build, dashboard build, manual discovery), so
	// the mirror content — and therefore the "expected" set derived from it — may
	// be missing entries. Orphan cleanup must be skipped for any user holding an
	// incomplete tenant, or it would delete still-valid mirrors whose source was
	// only transiently unreadable (the aggregate-view wipe).
	complete bool

	// strayMirrorUIDs are mirror-prefixed ("m-") dashboard/folder UIDs found in
	// this tenant org during phase 1. The operator never writes mirrors into a
	// tenant org, so their presence means manual import or an older aggregator
	// version. Reported for visibility; never mirrored, never deleted.
	strayMirrorUIDs []string

	// buildErrs holds this tenant's phase-1 build/discovery errors (the same ones
	// that set complete=false). reconcileOneUser surfaces them in the user's
	// status message so a dropped dashboard shows up as PartialMirror with a
	// reason, not just a log line.
	buildErrs []error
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
		cr.Status.StrayMirrorTenantOrgs = nil // no phase-1 scan ran; don't leave a stale report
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
		cr.Status.StrayMirrorTenantOrgs = nil // no tenant orgs scanned; clear any stale report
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

	// Report (do not delete) any stray mirror content found in tenant orgs during
	// phase 1 — the operator never writes mirrors there, so its presence means a
	// manual import or an older aggregator version.
	var strayOrgs []string
	for _, b := range bundles {
		if len(b.strayMirrorUIDs) > 0 {
			strayOrgs = append(strayOrgs, b.tenant.Name)
			log.Info("stray mirror content in tenant org (operator never writes mirrors here; investigate)",
				"tenant", b.tenant.Name, "count", len(b.strayMirrorUIDs), "uids", b.strayMirrorUIDs)
		}
	}
	sort.Strings(strayOrgs)
	cr.Status.StrayMirrorTenantOrgs = strayOrgs

	// Phase 1b: when enabled, build a cross-tenant ("all tenants in the view")
	// union Tempo datasource template per synchronized Tempo datasource. The
	// per-user header value is filled in phase 2 from each user's tenant set.
	var unionTemplates []*unionTraceTemplate
	if pv.UnionTraceDatasource != nil && pv.UnionTraceDatasource.Enabled {
		unionTemplates = r.buildUnionTraceTemplates(ctx, cr, tenantOrgs, datasources)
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

	// crKey namespaces the shared reconciler's mirror hash cache per CR, so two
	// Grafana CRs with overlapping tenant org IDs don't collide (see
	// aggregatedDashCacheKey).
	crKey := cr.Namespace + "/" + cr.Name

	statuses := make([]extv1alpha1.AggregatedViewStatus, 0, len(users))
	preserveOrgNames := map[string]struct{}{}
	for _, u := range users {
		if u == nil || u.Login == "" {
			continue
		}
		if u.IsDisabled {
			// Don't reconcile a disabled user (they can't use the org), but
			// preserve their existing aggregate-view org so a temporary lockout
			// doesn't destroy their org + Editor-created content. It's reaped only
			// when the user is truly gone (absent from GetAllUsers).
			preserveOrgNames[AggregatedViewOrgName(u.Login)] = struct{}{}
			continue
		}
		st := r.reconcileOneUser(ctx, crKey, vars, u, tenantByOrgID, bundles, unionTemplates, prevByLogin[u.Login], pv.UseMinTenantRole)
		if st != nil {
			statuses = append(statuses, *st)
		}
	}
	// Sort by login for a stable status: GetAllUsers order can vary between
	// reconciles (pagination merges), and an unsorted slice would rewrite
	// /status (an etcd write) every cycle with identical content — the same
	// churn the per-user tenantNames sort avoids.
	sort.Slice(statuses, func(i, j int) bool { return statuses[i].Login < statuses[j].Login })

	cr.Status.AggregatedViews = statuses

	if cleanupErrs := r.cleanupOrphanAggregatedOrgs(ctx, crKey, vars, statuses, preserveOrgNames); len(cleanupErrs) > 0 {
		// Non-fatal: a failed orphan-org reap (e.g. Grafana returns 400 while the
		// org's auto-added admin is still a member) must NOT flap the whole CR to
		// Ready=False when every live user's mirror is healthy. Log and continue;
		// the org lingers for the next cycle or manual cleanup. Live users' content
		// is unaffected, so the stage stays successful.
		log.Error(errors.Join(cleanupErrs...), "orphan aggregated-view org cleanup had non-fatal errors")
	}
	return metav1.ConditionTrue, nil
}
