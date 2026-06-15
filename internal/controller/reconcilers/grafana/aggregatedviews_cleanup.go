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

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// cleanupOrphanMirrorContent deletes mirror-prefixed items not in the
// expected sets. Order matters: dashboards → datasources → sub-folders →
// top-level folders (so child folders are deleted before their parent).
func (r *AggregatedViewsReconciler) cleanupOrphanMirrorContent(
	ctx context.Context,
	aggregatedOrgID int64,
	expectedDSUIDs map[string]struct{},
	expectedDashUIDs map[string]struct{},
	expectedFolderUIDs map[string]struct{},
) {
	log := logf.FromContext(ctx).WithName("AggregatedViews.orphanCleanup").
		WithValues("aggregatedOrgID", aggregatedOrgID)

	dashHits, err := r.apiClient.SearchInOrg(ctx, aggregatedOrgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeDashboard).
		WithLimit(1000))
	if err != nil {
		log.Error(err, "failed to search dashboards for orphan cleanup")
	}
	foundDashUIDs := map[string]struct{}{}
	for _, hit := range dashHits {
		if hit == nil || !isMirrorUID(hit.UID) {
			continue
		}
		foundDashUIDs[hit.UID] = struct{}{}
		if _, ok := expectedDashUIDs[hit.UID]; ok {
			continue
		}
		log.Info("deleting orphaned mirror dashboard", "uid", hit.UID)
		if _, err := r.apiClient.DeleteDashboardInOrg(ctx, aggregatedOrgID, hit.UID); err != nil {
			log.Error(err, "failed to delete orphaned mirror dashboard", "uid", hit.UID)
		} else {
			delete(r.dashHashCache, fmt.Sprintf("aggregated:%d:%s", aggregatedOrgID, hit.UID))
		}
	}
	// Self-heal: if a mirror we expected isn't present (user deleted it
	// from their aggregated view), the hash cache still believes it's
	// pushed and would skip re-push forever. Drop the cache entry so the
	// next reconcile's pushBundleDashboard re-creates it.
	for uid := range expectedDashUIDs {
		if _, ok := foundDashUIDs[uid]; !ok {
			delete(r.dashHashCache, fmt.Sprintf("aggregated:%d:%s", aggregatedOrgID, uid))
		}
	}

	dsList, err := r.apiClient.GetAllDatasourcesInOrg(ctx, aggregatedOrgID)
	if err != nil {
		log.Error(err, "failed to list datasources for orphan cleanup")
	} else {
		foundDSUIDs := map[string]struct{}{}
		for _, ds := range dsList {
			if ds == nil || !isMirrorUID(ds.UID) {
				continue
			}
			foundDSUIDs[ds.UID] = struct{}{}
			if _, ok := expectedDSUIDs[ds.UID]; ok {
				continue
			}
			log.Info("deleting orphaned mirror datasource", "uid", ds.UID)
			if _, err := r.apiClient.DeleteDatasourceInOrg(ctx, aggregatedOrgID, ds.UID); err != nil {
				log.Error(err, "failed to delete orphaned mirror datasource", "uid", ds.UID)
			} else {
				// Drop the cache entry so a future re-mirror isn't suppressed.
				delete(r.dsHashCache, fmt.Sprintf("%d:%s", aggregatedOrgID, ds.UID))
			}
		}
		// Self-heal: same as dashboards — if an expected mirror DS is
		// missing, drop the cache so it gets re-pushed.
		for uid := range expectedDSUIDs {
			if _, ok := foundDSUIDs[uid]; !ok {
				delete(r.dsHashCache, fmt.Sprintf("%d:%s", aggregatedOrgID, uid))
			}
		}
	}

	folderHits, err := r.apiClient.SearchInOrg(ctx, aggregatedOrgID, api.NewGrafanaSearchParams().
		WithType(api.GrafanaSearchTypeFolder).
		WithLimit(1000))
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
// qualifies, scoped by AggregatedViewOrgNamePrefix.
func (r *AggregatedViewsReconciler) cleanupOrphanAggregatedOrgs(
	ctx context.Context,
	vars *extv1alpha1.OperatorReconcileVars,
	statuses []extv1alpha1.AggregatedViewStatus,
) []error {
	log := logf.FromContext(ctx).WithName("AggregatedViews.orgCleanup")
	keep := make(map[int64]struct{}, len(statuses))
	for _, s := range statuses {
		if s.OrgID > 0 {
			keep[s.OrgID] = struct{}{}
		}
	}
	var errs []error
	for _, org := range vars.Organisations {
		if org == nil || org.Status != extv1alpha1.TenantOrgStatusAggregated {
			continue
		}
		if !IsAggregatedViewOrgName(org.Name) {
			continue
		}
		if _, ok := keep[org.OrgID64]; ok {
			continue
		}
		log.Info("deleting orphaned aggregated-view org", "orgID", org.OrgID64, "name", org.Name)
		if _, err := r.apiClient.DeleteOrganization(ctx, org.OrgID64); err != nil {
			errs = append(errs, fmt.Errorf("deleting aggregated-view org %q (%d): %w", org.Name, org.OrgID64, err))
		}
	}
	return errs
}
