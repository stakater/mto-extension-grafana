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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// mirrorCleanupClient serves type-filtered search results + datasources and
// records every delete, so the ORPHAN-DELETION path of cleanupOrphanMirrorContent
// (not just its guard modes) can be asserted.
type mirrorCleanupClient struct {
	*utils.FullMockGrafanaClient
	dashboards    []*api.GrafanaSearchResult
	folders       []*api.GrafanaSearchResult
	datasources   []*api.GrafanaDataSource
	deletedDash   []string
	deletedDS     []string
	deletedFolder []string
}

func (m *mirrorCleanupClient) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if params.ToMap()["type"] == string(api.GrafanaSearchTypeFolder) {
		return m.folders, nil
	}
	return m.dashboards, nil
}

func (m *mirrorCleanupClient) GetAllDatasourcesInOrg(_ context.Context, _ int64) ([]*api.GrafanaDataSource, error) {
	return m.datasources, nil
}

func (m *mirrorCleanupClient) DeleteDashboardInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deletedDash = append(m.deletedDash, uid)
	return &api.GrafanaDefaultResponse{}, nil
}

func (m *mirrorCleanupClient) DeleteDatasourceInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deletedDS = append(m.deletedDS, uid)
	return &api.GrafanaDefaultResponse{}, nil
}

func (m *mirrorCleanupClient) DeleteFolderInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deletedFolder = append(m.deletedFolder, uid)
	return &api.GrafanaDefaultResponse{}, nil
}

var _ = Describe("cleanupOrphanMirrorContent — orphan deletion path", Label("unit"), Label("aggregator"), func() {
	const crKey = "ns/cr"
	const orgID int64 = 7

	It("deletes only orphan mirrors, drops their cache keys, and removes folders child-before-parent", func() {
		mock := &mirrorCleanupClient{
			FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			dashboards: []*api.GrafanaSearchResult{
				{UID: "m-dash-keep", Type: api.GrafanaSearchTypeDashboard},
				{UID: "m-dash-orphan", Type: api.GrafanaSearchTypeDashboard},
			},
			datasources: []*api.GrafanaDataSource{
				{UID: "m-ds-keep"}, {UID: "m-ds-orphan"},
			},
			folders: []*api.GrafanaSearchResult{
				{UID: "m-f-top", Type: api.GrafanaSearchTypeFolder},    // top-level (m-f-)
				{UID: "m-sf-child", Type: api.GrafanaSearchTypeFolder}, // sub-folder (m-sf-)
			},
		}
		// Seed folder parentage: the subtree-model cleanup resolves the real
		// tree (child depth > parent depth drives child-before-parent order).
		mock.FoldersByOrg[orgID] = []*api.GrafanaFolder{
			{UID: "m-f-top"},
			{UID: "m-sf-child", ParentUID: "m-f-top"},
		}
		r := &AggregatedViewsReconciler{
			apiClient: mock,
			dashHashCache: map[string]string{
				aggregatedDashCacheKey(crKey, orgID, "m-dash-keep"):   "h",
				aggregatedDashCacheKey(crKey, orgID, "m-dash-orphan"): "h",
			},
		}

		r.cleanupOrphanMirrorContent(context.TODO(), crKey, orgID,
			map[string]struct{}{"m-ds-keep": {}},   // expected datasources
			map[string]struct{}{"m-dash-keep": {}}, // expected dashboards
			map[string]struct{}{},                  // no expected folders → both are orphans
			true,                                   // deleteOrphans
			false,                                  // protectShared off
		)

		Expect(mock.deletedDash).To(ConsistOf("m-dash-orphan"), "only the unexpected mirror dashboard is deleted")
		Expect(mock.deletedDS).To(ConsistOf("m-ds-orphan"), "only the unexpected mirror datasource is deleted")
		// Sub-folder must be deleted before its parent top-folder.
		Expect(mock.deletedFolder).To(Equal([]string{"m-sf-child", "m-f-top"}))

		// The reaped dashboard's hash-cache key is pruned; the kept one survives.
		Expect(r.dashHashCache).NotTo(HaveKey(aggregatedDashCacheKey(crKey, orgID, "m-dash-orphan")))
		Expect(r.dashHashCache).To(HaveKey(aggregatedDashCacheKey(crKey, orgID, "m-dash-keep")))
	})
})
