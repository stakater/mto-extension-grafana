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

	"github.com/spyzhov/ajson"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// buildTenantBundles runs the CPU-heavy work (Secret resolution, JSON
// rewrites) exactly once per tenant; results are reused for every user.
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

		hits, err := r.apiClient.SearchInOrg(ctx, tenant.OrgID64,
			api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeFolder).WithLimit(1000))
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
			// stray and skip — mirroring a mirror folder would be wrong (Issue 5).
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
			ds, buildErr := r.dsHelper.buildDatasourceModel(ctx, source)
			if buildErr != nil {
				e := fmt.Errorf("phase1 tenant %s build ds %s: %w", tenant.Name, source.Name, buildErr)
				errs = append(errs, e)
				bundle.complete = false
				bundle.buildErrs = append(bundle.buildErrs, e)
				continue
			}
			// changeTenant sets ds.URL, X-Scope-OrgID headers, Loki URL, and a
			// tenant-suffixed ds.UID. We deliberately overwrite the UID below
			// with the mirror UID — keep changeTenant's call for its other
			// side effects, do not "simplify" this.
			if changeErr := r.dsHelper.changeTenant(ctx, tenant, ds, source); changeErr != nil {
				e := fmt.Errorf("phase1 tenant %s changeTenant ds %s: %w", tenant.Name, source.Name, changeErr)
				errs = append(errs, e)
				bundle.complete = false
				bundle.buildErrs = append(bundle.buildErrs, e)
				continue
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
				// and surface the reason in status (Issue 4).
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

	hits, err := r.apiClient.SearchInOrg(ctx, tenant.OrgID64,
		api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeDashboard).WithLimit(1000))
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
		// stray (Issue 5) and skip — it is neither mirrored nor deleted.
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
		// Non-fatal: dashboard falls back to the tenant's top folder. Log so
		// silent folder-resolution failures don't become invisible drift.
		logf.FromContext(ctx).WithName("AggregatedViews.phase1").
			Error(folderErr, "resolving source dashboard folder; falling back to top folder",
				"tenant", tenant.Name, "dashboard", source.Name)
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
