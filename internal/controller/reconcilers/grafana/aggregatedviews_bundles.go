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
			errs = append(errs, fmt.Errorf("phase1: listing folders in tenant %s: %w", tenant.Name, err))
			hits = nil
		}
		for _, hit := range hits {
			if hit == nil || hit.UID == "" || isDefaultFolderUID(hit.UID) {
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
				errs = append(errs, fmt.Errorf("phase1 tenant %s build ds %s: %w",
					tenant.Name, source.Name, buildErr))
				continue
			}
			// changeTenant sets ds.URL, X-Scope-OrgID headers, Loki URL, and a
			// tenant-suffixed ds.UID. We deliberately overwrite the UID below
			// with the mirror UID — keep changeTenant's call for its other
			// side effects, do not "simplify" this.
			if changeErr := r.dsHelper.changeTenant(ctx, tenant, ds, source); changeErr != nil {
				errs = append(errs, fmt.Errorf("phase1 tenant %s changeTenant ds %s: %w",
					tenant.Name, source.Name, changeErr))
				continue
			}
			baseUID := source.Spec.Datasource.UID
			ds.UID = deriveMirrorUID(tenant.Name, baseUID)
			if ds.Name != "" {
				ds.Name = fmt.Sprintf("%s (%s)", ds.Name, tenant.Name)
			}
			bundle.datasources = append(bundle.datasources, ds)
		}

		for _, source := range dashboards {
			if !shouldSyncForTenant(cr, source.GetAnnotations(), tenant.Name) {
				continue
			}
			item, err := r.buildDashboardBundleItem(ctx, source, tenant, vars, bundle)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			if item != nil {
				bundle.dashboards = append(bundle.dashboards, *item)
			}
		}

		out[tenant.Name] = bundle
	}
	return out, errs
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
