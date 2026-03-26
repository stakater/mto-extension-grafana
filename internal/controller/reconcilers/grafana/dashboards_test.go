/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package grafana

import (
	"context"
	"fmt"
	"strconv"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
)

// dashboardMockClient implements api.Client for dashboard orphan cleanup tests.
// It embeds a real httpclient.Client to satisfy the interface's unexported-type methods.
type dashboardMockClient struct {
	httpclient.Client                                      // satisfies Request/RequestWithHeaders/RequestWithOrgID
	searchResults     map[int64][]*api.GrafanaSearchResult // orgID → search hits
	searchError       map[int64]error                      // orgID → error from SearchInOrg
	searchErrorOnPage map[int64]int                        // orgID → page number to fail on (0 = don't fail)
	deletedUIDs       map[int64][]string                   // orgID → UIDs passed to DeleteDashboardInOrg
	deleteError       map[string]error                     // uid → error from DeleteDashboardInOrg
	searchCallCount   int
	deleteCallCount   int
}

func newDashboardMockClient() *dashboardMockClient {
	return &dashboardMockClient{
		Client:            httpclient.NewHTTPClient("http://localhost:0", "", ""),
		searchResults:     make(map[int64][]*api.GrafanaSearchResult),
		searchError:       make(map[int64]error),
		searchErrorOnPage: make(map[int64]int),
		deletedUIDs:       make(map[int64][]string),
		deleteError:       make(map[string]error),
	}
}

// --- api.Client methods used by cleanupOrphanDashboards ---
func (m *dashboardMockClient) SearchInOrg(_ context.Context, orgID int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	m.searchCallCount++
	if err, ok := m.searchError[orgID]; ok {
		return nil, err
	}
	all := m.searchResults[orgID]

	// Respect pagination params when set
	p := params.ToMap()
	limitStr, hasLimit := p["limit"]
	pageStr, hasPage := p["page"]
	if hasLimit && hasPage {
		limit, _ := strconv.Atoi(limitStr)
		page, _ := strconv.Atoi(pageStr)

		// Fail on a specific page if configured
		if failPage, ok := m.searchErrorOnPage[orgID]; ok && failPage == page {
			return nil, fmt.Errorf("search failed on page %d", page)
		}

		start := (page - 1) * limit
		if start >= len(all) {
			return nil, nil
		}
		end := start + limit
		if end > len(all) {
			end = len(all)
		}
		return all[start:end], nil
	}

	return all, nil
}

func (m *dashboardMockClient) DeleteDashboardInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleteCallCount++
	m.deletedUIDs[orgID] = append(m.deletedUIDs[orgID], uid)
	if err, ok := m.deleteError[uid]; ok {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Dashboard deleted"}, nil
}

// --- Stubs for remaining api.Client methods (not exercised by cleanup) ---
func (m *dashboardMockClient) GetHealth(_ context.Context) (*api.GrafanaHealth, error) {
	return &api.GrafanaHealth{}, nil
}
func (m *dashboardMockClient) DeleteOrganization(_ context.Context, _ int) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) CreateOrganization(_ context.Context, _ any) (*api.GrafanaOrganizationResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) UpdateOrganization(_ context.Context, _ int, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetOrganization(_ context.Context, _ int) (*api.GrafanaOrganization, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetAllOrganizations(_ context.Context) ([]*api.GrafanaOrganization, error) {
	return nil, nil
}
func (m *dashboardMockClient) UpdateSsoSettings(_ context.Context, _ string, _ any) error {
	return nil
}
func (m *dashboardMockClient) GetSsoSettings(_ context.Context, _ string) (*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *dashboardMockClient) ListSsoSettings(_ context.Context) ([]*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetAdminStats(_ context.Context) (*api.GrafanaAdminStats, error) {
	return nil, nil
}
func (m *dashboardMockClient) DeleteDatasource(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) CreateDatasource(_ context.Context, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) UpdateDatasource(_ context.Context, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetDatasource(_ context.Context, _ string) (*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetAllDatasources(_ context.Context) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetAllDatasourcesInOrg(_ context.Context, _ int64) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *dashboardMockClient) DeleteDatasourceInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) UpsertDatasourceInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) DeleteDashboard(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) CreateUpdateDashboards(_ context.Context, _ any) (*api.GrafanaDashboardResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) CreateUpdateDashboardInOrg(_ context.Context, _ int64, _ *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetDashboard(_ context.Context, _ string) (*api.GrafanaDashboard, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboard, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetAllDashboardsInOrg(_ context.Context, _ int64, _ string) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *dashboardMockClient) UpdateFolderPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) Search(_ context.Context, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetDashboardPermissionsInOrg(_ context.Context, _ int64, _ string) ([]api.GrafanaPermissions, error) {
	return nil, nil
}
func (m *dashboardMockClient) UpdateDashboardPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) DeleteFolder(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *dashboardMockClient) CreateFolderInOrg(_ context.Context, _ int64, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *dashboardMockClient) UpdateFolder(_ context.Context, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *dashboardMockClient) GetAllFolders(_ context.Context) ([]*api.GrafanaFolderReference, error) {
	return nil, nil
}

var _ = Describe("Grafana Reconciler 'Dashboards'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("dashboards"), func() {
		ctrlReq := ctrl.Request{}
		vars := &extv1alpha1.OperatorReconcileVars{
			Datasources: map[string]string{
				"prometheus": "mimir-uid",
				"loki":       "loki-uid",
				"tempo":      "tempo-uid",
			},
			Organisations: []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("mytenant", 2, extv1alpha1.TenantOrgStatusActive),
			},
		}

		BeforeAll(func() {
			testHelper.ContextBeforeAllHttpTest()
			testHelper.ContextBeforeAll()
		})
		AfterAll(func() {
			testHelper.ContextAfterAllHttpTest()
			testHelper.ContextAfterAll()
		})

		It("Should complete without error", func() {
			By("creating the custom resource for the Kind Grafana Extension")
			ge := &extv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			By("installing all datasources for Grafana")
			err = utils.InstallGrafanaDatasources(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(err).NotTo(HaveOccurred())

			By("installing all dashboards for Grafana")
			err = utils.InstallGrafanaDashboards(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(err).NotTo(HaveOccurred())

			By("calling the reconciler")
			r := NewDashboardsReconciler(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("removing all the dashboards for Grafana")
			err = utils.UninstallGrafanaDashboards(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGrafana().GetNamespace())
			Expect(err).NotTo(HaveOccurred())

			By("removing all the datasources for Grafana")
			err = utils.UninstallGrafanaDatasources(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGrafana().GetNamespace())
			Expect(err).NotTo(HaveOccurred())

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Context("cleanupOrphanDashboards", Label("reconciler"), Label("dashboards"), Label("orphan-cleanup"), func() {
		var (
			r    *DashboardsReconciler
			mock *dashboardMockClient
			ctx  context.Context
		)

		BeforeEach(func() {
			mock = newDashboardMockClient()
			r = &DashboardsReconciler{apiClient: mock}
			ctx = context.TODO()
		})

		It("should delete dashboards not in expectedUIDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-keep": {}},
			}
			mock.searchResults[2] = []*api.GrafanaSearchResult{
				{UID: "dash-keep", Title: "Keep Me", FolderUID: "folder-1"},
				{UID: "dash-orphan", Title: "Orphan", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-orphan"))
		})

		It("should skip orgs with no folders", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{} // no folders for org 2
			expectedUIDs := map[int64]map[string]struct{}{}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(0))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should skip nil orgs and orgs with invalid IDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				nil,
				extv1alpha1.NewTenantOrgStatus("bad", 0, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("negative", -1, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				0:  {"f": {}},
				-1: {"f": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(0))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should continue when SearchInOrg fails for one org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("failing-org", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("ok-org", 3, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-a": {}},
				3: {"folder-b": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {},
				3: {},
			}
			mock.searchError[2] = fmt.Errorf("connection refused")
			mock.searchResults[3] = []*api.GrafanaSearchResult{
				{UID: "orphan-in-3", Title: "Orphan", FolderUID: "folder-b"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(2))
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[3]).To(ConsistOf("orphan-in-3"))
			Expect(mock.deletedUIDs[2]).To(BeEmpty())
		})

		It("should continue when DeleteDashboardInOrg fails for one dashboard", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.searchResults[2] = []*api.GrafanaSearchResult{
				{UID: "fail-delete", Title: "Fail", FolderUID: "folder-1"},
				{UID: "ok-delete", Title: "OK", FolderUID: "folder-1"},
			}
			mock.deleteError["fail-delete"] = fmt.Errorf("permission denied")

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ContainElements("fail-delete", "ok-delete"))
		})

		It("should treat all dashboards as orphans when expectedUIDs is empty for an org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{} // no expected UIDs at all

			mock.searchResults[2] = []*api.GrafanaSearchResult{
				{UID: "dash-1", Title: "One", FolderUID: "folder-1"},
				{UID: "dash-2", Title: "Two", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-1", "dash-2"))
		})

		It("should search across multiple folders per org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-a": {}, "folder-b": {}, "folder-c": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"keep-1": {}},
			}
			mock.searchResults[2] = []*api.GrafanaSearchResult{
				{UID: "keep-1", Title: "Keep", FolderUID: "folder-a"},
				{UID: "orphan-b", Title: "Orphan B", FolderUID: "folder-b"},
				{UID: "orphan-c", Title: "Orphan C", FolderUID: "folder-c"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(1)) // single search with all folders
			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-b", "orphan-c"))
		})

		It("should not delete anything when all dashboards match expected UIDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-1": {}, "dash-2": {}},
			}
			mock.searchResults[2] = []*api.GrafanaSearchResult{
				{UID: "dash-1", Title: "One", FolderUID: "folder-1"},
				{UID: "dash-2", Title: "Two", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(1))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should paginate through all dashboards when results exceed page size", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-keep": {}},
			}

			// Generate 1500 dashboards (more than one page of 1000)
			results := make([]*api.GrafanaSearchResult, 1500)
			results[0] = &api.GrafanaSearchResult{UID: "dash-keep", Title: "Keep", FolderUID: "folder-1"}
			for i := 1; i < 1500; i++ {
				results[i] = &api.GrafanaSearchResult{
					UID:       fmt.Sprintf("orphan-%d", i),
					Title:     fmt.Sprintf("Orphan %d", i),
					FolderUID: "folder-1",
				}
			}
			mock.searchResults[2] = results

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(2)) // page 1 (1000 results) + page 2 (500 results)
			Expect(mock.deleteCallCount).To(Equal(1499))
			Expect(mock.deletedUIDs[2]).NotTo(ContainElement("dash-keep"))
		})

		It("should fetch a second page when results exactly equal page size", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}

			// Exactly 1000 results — page 1 returns 1000 (full), so page 2 is fetched and returns 0
			results := make([]*api.GrafanaSearchResult, 1000)
			for i := 0; i < 1000; i++ {
				results[i] = &api.GrafanaSearchResult{
					UID:       fmt.Sprintf("dash-%d", i),
					Title:     fmt.Sprintf("Dash %d", i),
					FolderUID: "folder-1",
				}
			}
			mock.searchResults[2] = results

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(2)) // page 1 (1000) + page 2 (0 → breaks)
			Expect(mock.deleteCallCount).To(Equal(1000))
		})

		It("should still delete page-1 orphans when search fails on page 2", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"keep-1": {}},
			}

			// 1200 results but page 2 will fail
			results := make([]*api.GrafanaSearchResult, 1200)
			results[0] = &api.GrafanaSearchResult{UID: "keep-1", Title: "Keep", FolderUID: "folder-1"}
			for i := 1; i < 1200; i++ {
				results[i] = &api.GrafanaSearchResult{
					UID:       fmt.Sprintf("orphan-%d", i),
					Title:     fmt.Sprintf("Orphan %d", i),
					FolderUID: "folder-1",
				}
			}
			mock.searchResults[2] = results
			mock.searchErrorOnPage[2] = 2 // fail on page 2

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(2))
			// Only page 1 orphans deleted (999 = 1000 results minus keep-1)
			Expect(mock.deleteCallCount).To(Equal(999))
			Expect(mock.deletedUIDs[2]).NotTo(ContainElement("keep-1"))
		})

		It("should paginate across 3+ pages with expected UIDs spread across pages", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}

			// 2500 dashboards across 3 pages, with expected UIDs on each page
			results := make([]*api.GrafanaSearchResult, 2500)
			expectedSet := map[string]struct{}{
				"keep-0":    {}, // page 1
				"keep-999":  {}, // page 1
				"keep-1000": {}, // page 2
				"keep-1500": {}, // page 2
				"keep-2499": {}, // page 3
			}
			for i := 0; i < 2500; i++ {
				uid := fmt.Sprintf("keep-%d", i)
				if _, ok := expectedSet[uid]; !ok {
					uid = fmt.Sprintf("orphan-%d", i)
				}
				results[i] = &api.GrafanaSearchResult{
					UID:       uid,
					Title:     fmt.Sprintf("Dash %d", i),
					FolderUID: "folder-1",
				}
			}
			mock.searchResults[2] = results
			expectedUIDs := map[int64]map[string]struct{}{
				2: expectedSet,
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(3)) // pages: 1000 + 1000 + 500
			Expect(mock.deleteCallCount).To(Equal(2500 - len(expectedSet)))
			for uid := range expectedSet {
				Expect(mock.deletedUIDs[2]).NotTo(ContainElement(uid))
			}
		})

		It("should handle empty search results gracefully", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-1": {}},
			}
			mock.searchResults[2] = []*api.GrafanaSearchResult{} // no dashboards in Grafana

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(1))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should clean up across multiple orgs independently", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-a": {}},
				3: {"folder-b": {}},
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"keep-a": {}},
				3: {"keep-b": {}},
			}
			mock.searchResults[2] = []*api.GrafanaSearchResult{
				{UID: "keep-a", Title: "Keep A", FolderUID: "folder-a"},
				{UID: "orphan-a", Title: "Orphan A", FolderUID: "folder-a"},
			}
			mock.searchResults[3] = []*api.GrafanaSearchResult{
				{UID: "keep-b", Title: "Keep B", FolderUID: "folder-b"},
				{UID: "orphan-b", Title: "Orphan B", FolderUID: "folder-b"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs)

			Expect(mock.searchCallCount).To(Equal(2))
			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-a"))
			Expect(mock.deletedUIDs[3]).To(ConsistOf("orphan-b"))
		})

		It("should not delete dashboard when base CR exists but is unsynchronized (protectedUIDs regression)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			// protectedUIDs includes dash-unhealthy because its CR exists
			// (even though DashboardSynchronized != True, getEligibleDashboards returns it)
			protectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-healthy": {}, "dash-unhealthy": {}},
			}
			mock.searchResults[2] = []*api.GrafanaSearchResult{
				{UID: "dash-healthy", Title: "Healthy", FolderUID: "folder-1"},
				{UID: "dash-unhealthy", Title: "Unhealthy CR", FolderUID: "folder-1"},
				{UID: "dash-deleted-cr", Title: "Deleted CR", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-deleted-cr"))
		})

		It("should delete all dashboards when protectedUIDs is empty (no eligible CRs)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-1": {}},
			}
			protectedUIDs := map[int64]map[string]struct{}{} // no eligible CRs at all
			mock.searchResults[2] = []*api.GrafanaSearchResult{
				{UID: "dash-1", Title: "One", FolderUID: "folder-1"},
				{UID: "dash-2", Title: "Two", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-1", "dash-2"))
		})
	})

	Context("extractDashboardUID", Label("reconciler"), Label("dashboards"), Label("uid-extraction"), func() {
		newDashboard := func(customUID string, jsonSpec string) *grafanav1beta1.GrafanaDashboard {
			return &grafanav1beta1.GrafanaDashboard{
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{
						CustomUID: customUID,
						JSON:      jsonSpec,
					},
				},
			}
		}

		It("should return CustomUID when set", func() {
			Expect(extractDashboardUID(newDashboard("my-dash", ""))).To(Equal("my-dash"))
		})

		It("should extract UID from JSON when CustomUID is empty", func() {
			Expect(extractDashboardUID(newDashboard("", `{"uid":"json-uid","title":"Test"}`))).To(Equal("json-uid"))
		})

		It("should return empty when both CustomUID and JSON UID are absent", func() {
			Expect(extractDashboardUID(newDashboard("", `{"title":"no uid here"}`))).To(Equal(""))
		})

		It("should return empty when JSON is empty", func() {
			Expect(extractDashboardUID(newDashboard("", ""))).To(Equal(""))
		})

		It("should return empty when JSON is malformed", func() {
			Expect(extractDashboardUID(newDashboard("", `not{valid json`))).To(Equal(""))
		})

		It("should prefer CustomUID over JSON UID", func() {
			Expect(extractDashboardUID(newDashboard("custom", `{"uid":"json-uid","title":"Test"}`))).To(Equal("custom"))
		})
	})
})
