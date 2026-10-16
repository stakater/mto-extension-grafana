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

	"github.com/spyzhov/ajson"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
)

// cloneDatasourceModel returns an independent copy of a base datasource model so
// per-tenant mutations (changeTenant sets UID/URL/OrgID and writes the
// X-Scope-OrgID header into SecureJsonData) don't leak across tenants that share
// the same base model. The two reference-typed fields are deep-copied:
// SecureJsonData (the map changeTenant writes into) and JsonData (mutable
// *simplejson.Json). All scalar and json:"-" fields (OrgID, IsPrunable, …) are
// preserved by the struct value copy.
func cloneDatasourceModel(src *api.GrafanaDataSource) (*api.GrafanaDataSource, error) {
	if src == nil {
		return nil, nil
	}
	dst := *src
	if src.SecureJsonData != nil {
		m := make(map[string]string, len(src.SecureJsonData)+1)
		for k, v := range src.SecureJsonData {
			m[k] = v
		}
		dst.SecureJsonData = m
	}
	if src.JsonData != nil {
		raw, err := src.JsonData.Encode()
		if err != nil {
			return nil, fmt.Errorf("encoding base datasource jsonData for clone: %w", err)
		}
		cloned, err := simplejson.NewJson(raw)
		if err != nil {
			return nil, fmt.Errorf("cloning base datasource jsonData: %w", err)
		}
		dst.JsonData = cloned
	}
	return &dst, nil
}

// searchPageSize is Grafana's per-page search cap. A single-page search of a
// larger org returns a silently truncated result, which would make the mirror
// "expected" set incomplete and delete valid mirrors — so all aggregate-view
// reads paginate via searchAllPagesInOrg.
const searchPageSize = 1000

// searchAllPagesInOrg returns every hit for params across all pages. On any
// page error it returns (nil, err) so callers treat the read as failed (and,
// in phase 1, mark the bundle incomplete) rather than acting on partial data.
func (r *AggregatedViewsReconciler) searchAllPagesInOrg(ctx context.Context, orgID int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	var all []*api.GrafanaSearchResult
	seen := make(map[string]struct{})
	for page := 1; ; page++ {
		hits, err := r.apiClient.SearchInOrg(ctx, orgID, params.WithLimit(searchPageSize).WithPage(page))
		if err != nil {
			return nil, err
		}
		added := 0
		for _, h := range hits {
			if h == nil {
				continue
			}
			if h.UID != "" {
				if _, dup := seen[h.UID]; dup {
					continue // repeated hit (server ignoring page); drop the duplicate
				}
				seen[h.UID] = struct{}{}
			}
			all = append(all, h)
			added++
		}
		if len(hits) < searchPageSize {
			return all, nil // short page → last page
		}
		if added == 0 {
			// Full page, nothing new → the server ignored `page` and repeated the
			// results. Stop rather than loop forever (see GetAllOrganizations).
			logf.FromContext(ctx).WithName("AggregatedViews.search").Info(
				"WARNING: search returned a full page with no new hits; server may not honor page pagination — results truncated",
				"orgID", orgID)
			return all, nil
		}
	}
}

// buildTenantBundles runs the CPU-heavy work (Secret resolution, JSON rewrites)
// once per tenant; results are reused for every user. Datasource base models are
// tenant-independent, so they are built once per datasource and cloned per
// tenant (see baseModelFor) rather than rebuilt — and their Secrets re-read —
// once per tenant×datasource.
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
	readers := tenantReaderPolicyFor(cr, vars)

	// buildDatasourceModel is tenant-INDEPENDENT (it reads only the source CR and
	// its ValuesFrom refs — one live apiserver Secret GET per ref). Build each base
	// model ONCE and clone it per tenant, instead of rebuilding (and re-reading
	// every Secret) once per tenant×datasource, which is O(tenants) redundant
	// Secret GETs at scale. The cached result carries the build error too, so every
	// tenant that would sync a failed datasource still records it (unchanged
	// completeness semantics) without re-running the failing read.
	type builtModel struct {
		model *api.GrafanaDataSource
		err   error
	}
	baseModels := make(map[string]builtModel, len(datasources))
	baseModelFor := func(source *grafanav1beta1.GrafanaDatasource) builtModel {
		key := source.Namespace + "/" + source.Name
		if b, ok := baseModels[key]; ok {
			return b
		}
		model, err := r.dsHelper.modelFor(ctx, readers, source)
		b := builtModel{model: model, err: err}
		baseModels[key] = b
		return b
	}

	for _, tenant := range tenants {
		bundle := &tenantBundle{
			tenant:               tenant,
			sourceFolderToMirror: map[string]string{},
			// Assume complete; any content-affecting read failure below flips
			// this false so cleanup is skipped for users holding this tenant.
			complete: true,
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

		hits, err := r.searchAllPagesInOrg(ctx, tenant.OrgID64,
			api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeFolder))
		if err != nil {
			e := fmt.Errorf("phase1: listing folders in tenant %s: %w", tenant.Name, err)
			errs = append(errs, e)
			hits = nil
			// Folder listing failed → sub-folder mirror set is incomplete.
			bundle.complete = false
			bundle.buildErrs = append(bundle.buildErrs, e)
		}
		for _, hit := range hits {
			if hit == nil || hit.UID == "" || isDefaultFolderUID(hit.UID) {
				continue
			}
			// A mirror-prefixed folder must never exist in a tenant org (the
			// operator only writes mirrors into aggregate-view orgs). Record it as
			// stray and skip — mirroring a mirror folder would be wrong.
			if isMirrorFolderUID(hit.UID) {
				bundle.strayMirrorUIDs = append(bundle.strayMirrorUIDs, hit.UID)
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
			base := baseModelFor(source)
			if base.err != nil {
				e := fmt.Errorf("phase1 tenant %s build ds %s: %w", tenant.Name, source.Name, base.err)
				errs = append(errs, e)
				bundle.complete = false
				bundle.buildErrs = append(bundle.buildErrs, e)
				continue
			}
			// Clone the shared base so changeTenant's per-tenant mutations (UID,
			// URL, X-Scope-OrgID header) don't leak into other tenants' copies.
			ds, cloneErr := cloneDatasourceModel(base.model)
			if cloneErr != nil {
				e := fmt.Errorf("phase1 tenant %s clone ds %s: %w", tenant.Name, source.Name, cloneErr)
				errs = append(errs, e)
				bundle.complete = false
				bundle.buildErrs = append(bundle.buildErrs, e)
				continue
			}
			// changeTenant sets ds.URL, X-Scope-OrgID headers, Loki URL, and a
			// tenant-suffixed ds.UID. We deliberately overwrite the UID below
			// with the mirror UID — keep changeTenant's call for its other
			// side effects, do not "simplify" this.
			if changeErr := r.dsHelper.changeTenant(ctx, tenant, ds, source, readers); changeErr != nil {
				e := fmt.Errorf("phase1 tenant %s changeTenant ds %s: %w", tenant.Name, source.Name, changeErr)
				errs = append(errs, e)
				if !errors.Is(changeErr, ErrTenantReaderNotReady) {
					bundle.complete = false
					bundle.buildErrs = append(bundle.buildErrs, e)
					continue
				}
				// Push the mirror with an empty Authorization value: a shared token
				// stored from before must leave the view.
				bundle.readerErrs = append(bundle.readerErrs, e)
			}
			baseUID := source.Spec.Datasource.UID
			ds.UID = deriveMirrorUID(tenant.Name, baseUID)
			if ds.Name != "" {
				ds.Name = fmt.Sprintf("%s (%s)", ds.Name, tenant.Name)
			}
			bundle.datasources = append(bundle.datasources, ds)
		}

		// Track which base UIDs are CR-backed so the manual-dashboard pass
		// below can skip them (CR wins on UID collision).
		crBackedBaseUIDs := map[string]struct{}{}
		for _, source := range dashboards {
			// Aggregate-view dashboards are view-only: mirroring one per tenant as
			// well would show the SAME dashboard twice in every view — once as
			// m-<tenant>- and once as m-g-. Phase 1c owns them.
			if gitOpsViewEnabled(cr) && isAggregateViewDashboard(source.GetAnnotations()) {
				continue
			}
			if !shouldSyncForTenant(cr, source.GetAnnotations(), tenant.Name) {
				continue
			}
			item, err := r.buildDashboardBundleItem(ctx, source, tenant, vars, bundle)
			if err != nil {
				errs = append(errs, err)
				bundle.complete = false
				bundle.buildErrs = append(bundle.buildErrs, err)
				continue
			}
			if item != nil {
				bundle.dashboards = append(bundle.dashboards, *item)
				if uid := extractDashboardUID(source); uid != "" {
					crBackedBaseUIDs[uid] = struct{}{}
				}
			}
		}

		// Optional: also mirror dashboards that exist in this tenant org but
		// have no CR backing them (manual / ClickOps content). Lets devs see
		// their in-flight work in aggregated views before promoting to GitOps.
		if cr.Spec.AggregatedViews != nil && cr.Spec.AggregatedViews.MirrorManualDashboards {
			items, manualErrs := r.discoverManualDashboards(ctx, tenant, vars, bundle, crBackedBaseUIDs)
			bundle.dashboards = append(bundle.dashboards, items...)
			errs = append(errs, manualErrs...)
			if len(manualErrs) > 0 {
				// A failed manual-dashboard read means some ClickOps mirrors may
				// be missing from the expected set — don't let cleanup delete them,
				// and surface the reason in status.
				bundle.complete = false
				bundle.buildErrs = append(bundle.buildErrs, manualErrs...)
			}
		}

		out[tenant.Name] = bundle
	}
	return out, errs
}

// discoverManualDashboards lists dashboards present in tenant.OrgID64 via the
// Grafana Search API and builds mirror bundle items for any not already
// backed by a CR and not themselves mirror-prefixed. Errors per dashboard
// are collected but don't abort the whole tenant.
func (r *AggregatedViewsReconciler) discoverManualDashboards(
	ctx context.Context,
	tenant *extv1alpha1.TenantOrg,
	vars *extv1alpha1.OperatorReconcileVars,
	bundle *tenantBundle,
	crBackedBaseUIDs map[string]struct{},
) ([]dashboardBundleItem, []error) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.phase1.manual").
		WithValues("tenant", tenant.Name)

	hits, err := r.searchAllPagesInOrg(ctx, tenant.OrgID64,
		api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeDashboard))
	if err != nil {
		return nil, []error{fmt.Errorf("phase1 manual-discover tenant %s: search: %w", tenant.Name, err)}
	}

	var items []dashboardBundleItem
	var errs []error
	for _, hit := range hits {
		if hit == nil || hit.UID == "" {
			continue
		}
		// A mirror-prefixed dashboard must never be in a tenant org. Record it as
		// stray and skip — it is neither mirrored nor deleted.
		if isMirrorUID(hit.UID) {
			bundle.strayMirrorUIDs = append(bundle.strayMirrorUIDs, hit.UID)
			continue
		}
		// CR wins on collision — if a CR already produced a mirror for this
		// base UID, the manual one is the same dashboard.
		if _, isCR := crBackedBaseUIDs[hit.UID]; isCR {
			continue
		}

		item, err := r.buildManualDashboardBundleItem(ctx, tenant, vars, bundle, hit)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if item != nil {
			items = append(items, *item)
		}
	}
	log.V(1).Info("manual dashboards discovered", "count", len(items))
	return items, errs
}

// buildManualDashboardBundleItem fetches a manually-created dashboard's full
// JSON and rewrites it for the aggregated view (mirror UID + DS UID rewrite +
// folder placement). Mirrors the CR-backed buildDashboardBundleItem but skips
// changeTenant because the manual dashboard already has tenant-suffixed DS UIDs.
func (r *AggregatedViewsReconciler) buildManualDashboardBundleItem(
	ctx context.Context,
	tenant *extv1alpha1.TenantOrg,
	vars *extv1alpha1.OperatorReconcileVars,
	bundle *tenantBundle,
	hit *api.GrafanaSearchResult,
) (*dashboardBundleItem, error) {
	full, err := r.apiClient.GetDashboardFullInOrg(ctx, tenant.OrgID64, hit.UID)
	if err != nil {
		return nil, fmt.Errorf("phase1 manual tenant %s fetch %s: %w", tenant.Name, hit.UID, err)
	}
	if len(full.Dashboard) == 0 {
		return nil, fmt.Errorf("phase1 manual tenant %s fetch %s: empty dashboard body", tenant.Name, hit.UID)
	}

	jsonRoot, err := ajson.Unmarshal(full.Dashboard)
	if err != nil {
		return nil, fmt.Errorf("phase1 manual tenant %s parse %s: %w", tenant.Name, hit.UID, err)
	}
	if err := rewriteDashboardDatasourceUIDsForMirror(jsonRoot, vars, tenant.Name); err != nil {
		return nil, fmt.Errorf("phase1 manual tenant %s rewrite %s: %w", tenant.Name, hit.UID, err)
	}

	mirrorUID := deriveMirrorUID(tenant.Name, hit.UID)
	if err := jsonRoot.AppendObject("uid", ajson.StringNode("", mirrorUID)); err != nil {
		return nil, fmt.Errorf("phase1 manual tenant %s set uid %s: %w", tenant.Name, hit.UID, err)
	}
	// Strip volatile / id fields just like the CR path.
	for _, k := range []string{"status", "id"} {
		if jsonRoot.HasKey(k) {
			if n, _ := jsonRoot.GetKey(k); n != nil {
				_ = n.Delete()
			}
		}
	}
	newBytes, err := ajson.Marshal(jsonRoot)
	if err != nil {
		return nil, fmt.Errorf("phase1 manual tenant %s marshal %s: %w", tenant.Name, hit.UID, err)
	}

	// Place under the matching mirror sub-folder if the source's folder is
	// one we mirrored; else under the tenant's top folder.
	targetFolderUID := bundle.topFolderUID
	if mirrorSub, ok := bundle.sourceFolderToMirror[full.Meta.FolderUID]; ok {
		targetFolderUID = mirrorSub
	}

	req := &api.GrafanaDashboardRequest{
		Message:   "Mirrored by Grafana Extension Operator (aggregated view, manual source)",
		FolderUID: targetFolderUID,
		Overwrite: true,
	}
	if err := json.Unmarshal(newBytes, &req.Dashboard); err != nil {
		return nil, fmt.Errorf("phase1 manual tenant %s unmarshal %s: %w", tenant.Name, hit.UID, err)
	}
	return &dashboardBundleItem{
		sourceCRName: "manual:" + hit.UID,
		mirrorUID:    mirrorUID,
		req:          req,
	}, nil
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
		// getFolderUID returns a nil error for every legitimate "no folder → use
		// the top folder" case (no folderRef, or the GrafanaFolder CR is absent);
		// a non-nil error is a TRANSIENT read failure. Do NOT fall back to the top
		// folder on a transient error: that would physically relocate an existing
		// mirror (reloading every viewer's browser) and, since the bundle would
		// still look complete, flap it back next cycle. Return the error so the
		// caller marks the bundle incomplete (deferring orphan cleanup) and skips
		// this dashboard this cycle — the existing mirror stays put and correct
		// placement resumes once the read succeeds.
		return nil, fmt.Errorf("phase1 tenant %s resolve folder for %s: %w", tenant.Name, source.Name, folderErr)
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
