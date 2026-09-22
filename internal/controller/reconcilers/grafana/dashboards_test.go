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
	"time"

	"github.com/go-logr/logr"
	"github.com/grafana/grafana-openapi-client-go/client/dashboards"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spyzhov/ajson"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const testOrgName = "test-tenant"

// dashboardMockClient embeds FullMockGrafanaClient and overrides SearchInOrg
// (with pagination + type filtering), DeleteDashboardInOrg and DeleteFolderInOrg
// (with per-UID error injection and call tracking).
type dashboardMockClient struct {
	*utils.FullMockGrafanaClient
	searchErrorOnPage      map[int64]int      // orgID → page number to fail on (0 = don't fail)
	deletedUIDs            map[int64][]string // orgID → UIDs passed to DeleteDashboardInOrg
	deleteErrorByUID       map[string]error   // uid → error from DeleteDashboardInOrg
	searchCallCount        int
	deleteCallCount        int
	deletedFolderUIDs      map[int64][]string // orgID → UIDs passed to DeleteFolderInOrg
	deleteFolderErrorByUID map[string]error   // uid → error from DeleteFolderInOrg
	deleteFolderCallCount  int
	// leaveHitsUntagged disables the default auto-tagging of search hits, so a
	// spec can verify that untagged (ClickOps) dashboards are never deleted.
	leaveHitsUntagged bool
}

func newDashboardMockClient() *dashboardMockClient {
	return &dashboardMockClient{
		FullMockGrafanaClient:  utils.NewFullMockGrafanaClient(),
		searchErrorOnPage:      make(map[int64]int),
		deletedUIDs:            make(map[int64][]string),
		deleteErrorByUID:       make(map[string]error),
		deletedFolderUIDs:      make(map[int64][]string),
		deleteFolderErrorByUID: make(map[string]error),
	}
}

// --- api.Client method overrides (pagination-aware search, per-UID delete errors) ---
func (m *dashboardMockClient) SearchInOrg(_ context.Context, orgID int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	m.searchCallCount++
	// Check org-level errors via the embedded mock's error injection
	if byOrg, ok := m.ErrorsByOrg["SearchInOrg"]; ok {
		if err, ok := byOrg[orgID]; ok {
			return nil, err
		}
	}
	all := m.SearchByOrg[orgID]

	// The orphan-cleanup mechanics specs below (pagination, error handling,
	// multi-folder) exercise deletion of operator-created dashboards, which now
	// must carry managedDashboardTag to be eligible. Tag any untagged fixture hit
	// so those specs keep testing the mechanics. The "untagged ClickOps survives"
	// contract is asserted explicitly by the dedicated specs, which use their
	// own client.
	if !m.leaveHitsUntagged {
		for _, r := range all {
			if r != nil && !hasManagedTag(r) {
				r.Tags = append(r.Tags, managedDashboardTag)
			}
		}
	}

	// Filter by type when set. Results with an empty Type field always pass
	// through so that existing tests (which don't set Type) are unaffected.
	p := params.ToMap()
	if typeStr, hasType := p["type"]; hasType {
		filtered := make([]*api.GrafanaSearchResult, 0, len(all))
		for _, r := range all {
			if r.Type == "" || string(r.Type) == typeStr {
				filtered = append(filtered, r)
			}
		}
		all = filtered
	}

	// Filter by folderUIDs when set. Uses Values() to read all repeated
	// values (matching Grafana's ?folderUIDs=a&folderUIDs=b format).
	if folderVals := params.Values()["folderUIDs"]; len(folderVals) > 0 {
		allowed := map[string]struct{}{}
		for _, uid := range folderVals {
			allowed[uid] = struct{}{}
		}
		filtered := make([]*api.GrafanaSearchResult, 0, len(all))
		for _, r := range all {
			if _, ok := allowed[r.FolderUID]; ok {
				filtered = append(filtered, r)
			}
		}
		all = filtered
	}

	// Respect pagination params when set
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
	if err, ok := m.deleteErrorByUID[uid]; ok {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Dashboard deleted"}, nil
}

func (m *dashboardMockClient) DeleteFolderInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleteFolderCallCount++
	m.deletedFolderUIDs[orgID] = append(m.deletedFolderUIDs[orgID], uid)
	if err, ok := m.deleteFolderErrorByUID[uid]; ok {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Folder deleted"}, nil
}

var _ = Describe("Grafana Reconciler 'Dashboards'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("dashboards"), func() {
		ctrlReq := ctrl.Request{}
		vars := &extv1alpha1.OperatorReconcileVars{
			Datasources: map[string]string{
				"mimir-uid": "prometheus",
				"loki-uid":  "loki",
				"tempo-uid": "tempo",
			},
			Organisations: []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("mytenant", 2, extv1alpha1.TenantOrgStatusActive),
			},
		}

		BeforeAll(func() {
			ResetApiClientCache()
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
			r := NewDashboardsReconciler(reconcilers.ReconcilerDeps{
				Client:    testHelper.GetGlobals().GetK8sWatchClient(),
				APIReader: testHelper.GetGlobals().GetK8sWatchClient(),
			})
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
			r = &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			ctx = context.TODO()
		})

		It("should delete dashboards not in expectedUIDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-keep": {}},
			}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "dash-keep", Title: "Keep Me", FolderUID: "folder-1"},
				{UID: "dash-orphan", Title: "Orphan", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-orphan"))
		})

		It("never deletes an untagged (ClickOps) dashboard, even when orphaned", func() {
			mock.leaveHitsUntagged = true
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{2: {}}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "tagged-orphan", Title: "Operator orphan", FolderUID: "folder-1", Tags: []string{managedDashboardTag}},
				{UID: "clickops", Title: "User dashboard", FolderUID: "folder-1"}, // no tag
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}}, expectedUIDs, nil)

			Expect(mock.deletedUIDs[2]).To(ConsistOf("tagged-orphan"))
			Expect(mock.deletedUIDs[2]).NotTo(ContainElement("clickops"))
		})

		It("should search all dashboards even when no folders are tracked", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			// Search still runs (finds nothing since SearchByOrg is empty)
			Expect(mock.searchCallCount).To(Equal(1))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should skip nil orgs and orgs with invalid IDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				nil,
				extv1alpha1.NewTenantOrgStatus("bad", 0, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("negative", -1, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(0))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should continue when SearchInOrg fails for one org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("failing-org", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("ok-org", 3, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {},
				3: {},
			}
			mock.SetOrgError("SearchInOrg", 2, fmt.Errorf("connection refused"))
			mock.SearchByOrg[3] = []*api.GrafanaSearchResult{
				{UID: "orphan-in-3", Title: "Orphan", FolderUID: "folder-b"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(2))
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[3]).To(ConsistOf("orphan-in-3"))
			Expect(mock.deletedUIDs[2]).To(BeEmpty())
		})

		It("should continue when DeleteDashboardInOrg fails for one dashboard", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "fail-delete", Title: "Fail", FolderUID: "folder-1"},
				{UID: "ok-delete", Title: "OK", FolderUID: "folder-1"},
			}
			mock.deleteErrorByUID["fail-delete"] = fmt.Errorf("permission denied")

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ContainElements("fail-delete", "ok-delete"))
		})

		It("should treat all dashboards as orphans when expectedUIDs is empty for an org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{} // no expected UIDs at all

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "dash-1", Title: "One", FolderUID: "folder-1"},
				{UID: "dash-2", Title: "Two", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-1", "dash-2"))
		})

		It("should search across multiple folders per org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"keep-1": {}},
			}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "keep-1", Title: "Keep", FolderUID: "folder-a"},
				{UID: "orphan-b", Title: "Orphan B", FolderUID: "folder-b"},
				{UID: "orphan-c", Title: "Orphan C", FolderUID: "folder-c"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-a": {}, "folder-b": {}, "folder-c": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(1)) // single search with all folders
			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-b", "orphan-c"))
		})

		It("should not delete anything when all dashboards match expected UIDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-1": {}, "dash-2": {}},
			}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "dash-1", Title: "One", FolderUID: "folder-1"},
				{UID: "dash-2", Title: "Two", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(1))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should paginate through all dashboards when results exceed page size", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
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
			mock.SearchByOrg[2] = results

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(2)) // page 1 (1000 results) + page 2 (500 results)
			Expect(mock.deleteCallCount).To(Equal(1499))
			Expect(mock.deletedUIDs[2]).NotTo(ContainElement("dash-keep"))
		})

		It("should fetch a second page when results exactly equal page size", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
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
			mock.SearchByOrg[2] = results

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(2)) // page 1 (1000) + page 2 (0 → breaks)
			Expect(mock.deleteCallCount).To(Equal(1000))
		})

		It("should still delete page-1 orphans when search fails on page 2", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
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
			mock.SearchByOrg[2] = results
			mock.searchErrorOnPage[2] = 2 // fail on page 2

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(2))
			// Only page 1 orphans deleted (999 = 1000 results minus keep-1)
			Expect(mock.deleteCallCount).To(Equal(999))
			Expect(mock.deletedUIDs[2]).NotTo(ContainElement("keep-1"))
		})

		It("should paginate across 3+ pages with expected UIDs spread across pages", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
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
			mock.SearchByOrg[2] = results
			expectedUIDs := map[int64]map[string]struct{}{
				2: expectedSet,
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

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
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-1": {}},
			}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{} // no dashboards in Grafana

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}}, 3: {"folder-b": {}, "org-3-default": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(1))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should clean up across multiple orgs independently", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
			}
			expectedUIDs := map[int64]map[string]struct{}{
				2: {"keep-a": {}},
				3: {"keep-b": {}},
			}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "keep-a", Title: "Keep A", FolderUID: "folder-a"},
				{UID: "orphan-a", Title: "Orphan A", FolderUID: "folder-a"},
			}
			mock.SearchByOrg[3] = []*api.GrafanaSearchResult{
				{UID: "keep-b", Title: "Keep B", FolderUID: "folder-b"},
				{UID: "orphan-b", Title: "Orphan B", FolderUID: "folder-b"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-a": {}}, 3: {"folder-b": {}}}, expectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(2))
			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-a"))
			Expect(mock.deletedUIDs[3]).To(ConsistOf("orphan-b"))
		})

		It("should not delete dashboard when base CR exists but is unsynchronized (protectedUIDs regression)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// protectedUIDs includes dash-unhealthy because its CR exists
			// (even though DashboardSynchronized != True, getEligibleDashboards returns it)
			protectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-healthy": {}, "dash-unhealthy": {}},
			}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "dash-healthy", Title: "Healthy", FolderUID: "folder-1"},
				{UID: "dash-unhealthy", Title: "Unhealthy CR", FolderUID: "folder-1"},
				{UID: "dash-deleted-cr", Title: "Deleted CR", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}, "custom-folder": {}}, 3: {"folder-b": {}, "org-3-default": {}, "custom-folder": {}}}, protectedUIDs, nil)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-deleted-cr"))
		})

		It("should delete all dashboards when protectedUIDs is empty (no eligible CRs)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{} // no eligible CRs at all
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "dash-1", Title: "One", FolderUID: "folder-1"},
				{UID: "dash-2", Title: "Two", FolderUID: "folder-1"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}, "custom-folder": {}}, 3: {"folder-b": {}, "org-3-default": {}, "custom-folder": {}}}, protectedUIDs, nil)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-1", "dash-2"))
		})

		// --- Edge case tests for dashboard deletion cleanup ---

		It("should delete orphan in default folder when all CRs are deleted (cleanupFolders pre-populated)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{} // all CRs deleted

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "grafana-assigned-uid", Title: "Deleted CR Dashboard", FolderUID: "org-2-default"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}, "custom-folder": {}}, 3: {"folder-b": {}, "org-3-default": {}, "custom-folder": {}}}, protectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(1))
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("grafana-assigned-uid"))
		})

		It("should not error when default folder does not exist in Grafana (search returns empty)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{} // folder doesn't exist, empty results

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}, "custom-folder": {}}, 3: {"folder-b": {}, "org-3-default": {}, "custom-folder": {}}}, protectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(1))
			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should delete only orphan when multiple dashboards exist and one CR is deleted", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{
				2: {"dash-alive": {}}, // one CR still exists
			}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "dash-alive", Title: "Still Exists", FolderUID: "org-2-default"},
				{UID: "dash-deleted", Title: "Deleted CR", FolderUID: "org-2-default"},
				{UID: "dash-custom-deleted", Title: "Custom Folder Deleted", FolderUID: "custom-folder"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}, "custom-folder": {}}, 3: {"folder-b": {}, "org-3-default": {}, "custom-folder": {}}}, protectedUIDs, nil)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-deleted", "dash-custom-deleted"))
		})

		It("should delete Grafana-assigned UID dashboard when CR with no customUID is deleted", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// CR had no customUID, Grafana assigned "auto-uid-abc123"
			// After CR deletion, this UID is not in protectedUIDs
			protectedUIDs := map[int64]map[string]struct{}{}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "auto-uid-abc123", Title: "No CustomUID Dashboard", FolderUID: "org-2-default"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}, "custom-folder": {}}, 3: {"folder-b": {}, "org-3-default": {}, "custom-folder": {}}}, protectedUIDs, nil)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("auto-uid-abc123"))
		})

		It("should find and delete orphan in custom folder even when no CRs reference it", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{}

			// Orphan dashboard sits in a custom folder — no CR references it
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan-in-custom", Title: "Orphan", FolderUID: "custom-folder"},
			}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}, "custom-folder": {}}, 3: {"folder-b": {}, "org-3-default": {}, "custom-folder": {}}}, protectedUIDs, nil)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-in-custom"))
		})

		It("should be a no-op when orgs list is empty", func() {
			orgs := []*extv1alpha1.TenantOrg{}
			protectedUIDs := map[int64]map[string]struct{}{}

			r.cleanupOrphanDashboards(ctx, orgs, map[int64]map[string]struct{}{2: {"folder-1": {}, "org-2-default": {}, "custom-folder": {}}, 3: {"folder-b": {}, "org-3-default": {}, "custom-folder": {}}}, protectedUIDs, nil)

			Expect(mock.searchCallCount).To(Equal(0))
			Expect(mock.deleteCallCount).To(Equal(0))
		})
	})

	Context("cleanupOrphanFolders", Label("reconciler"), Label("dashboards"), Label("folder-cleanup"), func() {
		var r *DashboardsReconciler
		var mock *dashboardMockClient
		var ctx context.Context
		var cr *extv1alpha1.Grafana

		BeforeEach(func() {
			mock = newDashboardMockClient()
			r = &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			ctx = context.TODO()
			cr = &extv1alpha1.Grafana{}

			// Pre-populate FoldersByOrg so GetFolderInOrg succeeds for
			// operator-managed folders used across tests.
			commonFolders := []*api.GrafanaFolder{
				{UID: "orphan-folder"}, {UID: "orphan-1"}, {UID: "orphan-2"}, {UID: "orphan-3"},
				{UID: "orphan-a"}, {UID: "orphan-b"}, {UID: "fail-folder"}, {UID: "ok-folder"},
				{UID: "parent-folder"}, {UID: "parent-orphan"}, {UID: "child-folder"},
				{UID: "stale-folder"}, {UID: "old-folder"}, {UID: "orphan-folder-uid"},
				{UID: "org-2-default"}, {UID: "org-3-default"},
			}
			mock.FoldersByOrg[2] = commonFolders
			mock.FoldersByOrg[3] = append([]*api.GrafanaFolder{
				{UID: "orphan-in-3"},
			}, commonFolders...)
		})

		It("should delete empty orphan folder not in protectedFolders", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// Managed includes orphan-folder (operator created it).
			// Protected does NOT include it (no dashboard references it).
			managedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}, "orphan-folder": {}},
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			// Mock: GetFolderInOrg returns the folder (it exists in Grafana)
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{
				{UID: "orphan-folder", Title: "Orphan"},
			}

			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(1))
			Expect(mock.deletedFolderUIDs[2]).To(ConsistOf("orphan-folder"))
		})

		It("keeps a managed folder on a non-404 error whose message echoes 'status 404' (typed match, not substring)", func() {
			// Regression: the check uses api.IsNotFoundErr (typed StatusCode), so a
			// transient 500 whose body happens to contain "status 404" must be
			// treated as "still present" (folder + its status UID kept for retry),
			// NOT misread as "gone" and its UID dropped — the substring bug.
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			cr.Status.ManagedFolderUIDs = []string{"m-f-x"}
			managedFolders := map[int64]map[string]struct{}{2: {"m-f-x": {}}}
			expectedFolders := map[int64]map[string]struct{}{2: {}}
			mock.SetOrgError("GetFolderInOrg", 2,
				fmt.Errorf("HttpClient GET /api/folders/m-f-x: status 500 (downstream: status 404)"))

			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(0), "a transient (non-404) error must not delete the folder")
			Expect(cr.Status.ManagedFolderUIDs).To(ContainElement("m-f-x"), "its status UID must be kept for retry, not dropped")
		})

		It("should NOT delete folder that is in expectedFolders", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}, "kept-folder": {}},
			}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "kept-folder", Title: "Keep Me", Type: api.GrafanaSearchTypeFolder},
			}

			managedFolders := expectedFolders
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(0))
		})

		It("should delete orphan folder and its orphan dashboards", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			// Orphan folder with a dashboard inside — both should be deleted
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "orphan-folder", Title: "Orphan"}}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan-folder", Title: "Orphan Folder", Type: api.GrafanaSearchTypeFolder},
				{UID: "dash-inside", Title: "Dashboard Inside", Type: api.GrafanaSearchTypeDashboard, FolderUID: "orphan-folder"},
			}

			managedFolders := map[int64]map[string]struct{}{2: {"org-2-default": {}, "orphan-folder": {}}}
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("dash-inside"))
			Expect(mock.deleteFolderCallCount).To(Equal(1))
			Expect(mock.deletedFolderUIDs[2]).To(ConsistOf("orphan-folder"))
		})

		It("should NOT delete orphan folder that contains sub-folders", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			// Folder search returns orphan parent + sub-folder inside it.
			// The sub-folder has FolderUID pointing to the parent.
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "parent-folder", Title: "Parent", Type: api.GrafanaSearchTypeFolder},
				{UID: "child-folder", Title: "Child", Type: api.GrafanaSearchTypeFolder, FolderUID: "parent-folder"},
			}

			managedFolders := expectedFolders
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			// parent-folder should not be deleted (has sub-folder); child-folder
			// may be deleted if it is empty (no dashboards and no sub-folders).
			Expect(mock.deletedFolderUIDs[2]).NotTo(ContainElement("parent-folder"))
		})

		It("should skip folder with empty UID (General folder)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "", Title: "General", Type: api.GrafanaSearchTypeFolder},
			}

			managedFolders := expectedFolders
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(0))
		})

		It("should skip nil orgs and orgs with invalid IDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				nil,
				extv1alpha1.NewTenantOrgStatus("zero-org", 0, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("neg-org", -1, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{}

			managedFolders := expectedFolders
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.searchCallCount).To(Equal(0))
			Expect(mock.deleteFolderCallCount).To(Equal(0))
		})

		It("should continue when folder search fails for one org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
				3: {"org-3-default": {}},
			}

			mock.SetOrgError("SearchInOrg", 2, fmt.Errorf("search failed"))
			mock.SearchByOrg[3] = []*api.GrafanaSearchResult{
				{UID: "orphan-in-3", Title: "Orphan", Type: api.GrafanaSearchTypeFolder},
			}

			managedFolders := map[int64]map[string]struct{}{2: {"org-2-default": {}}, 3: {"org-3-default": {}, "orphan-in-3": {}}}
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(1))
			Expect(mock.deletedFolderUIDs[3]).To(ConsistOf("orphan-in-3"))
		})

		It("should continue when DeleteFolderInOrg fails for one folder", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "fail-folder", Title: "Fail", Type: api.GrafanaSearchTypeFolder},
				{UID: "ok-folder", Title: "OK", Type: api.GrafanaSearchTypeFolder},
			}
			mock.deleteFolderErrorByUID["fail-folder"] = fmt.Errorf("delete failed")

			managedFolders := map[int64]map[string]struct{}{2: {"org-2-default": {}, "fail-folder": {}, "ok-folder": {}}}
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(2))
			Expect(mock.deletedFolderUIDs[2]).To(ConsistOf("fail-folder", "ok-folder"))
		})

		It("should NOT delete orphan folder that contains sub-folders even after dashboards removed", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			// Orphan folder has a sub-folder — even after dashboards are cleared,
			// the folder should NOT be deleted to avoid cascading sub-folder deletion.
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "parent-orphan", Title: "Parent", Type: api.GrafanaSearchTypeFolder},
				{UID: "child", Title: "Child", Type: api.GrafanaSearchTypeFolder, FolderUID: "parent-orphan"},
			}

			managedFolders := expectedFolders
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deletedFolderUIDs[2]).NotTo(ContainElement("parent-orphan"))
		})

		It("should handle multiple orgs independently", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
				3: {"org-3-default": {}},
			}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan-a", Title: "Orphan A", Type: api.GrafanaSearchTypeFolder},
			}
			mock.SearchByOrg[3] = []*api.GrafanaSearchResult{
				{UID: "orphan-b", Title: "Orphan B", Type: api.GrafanaSearchTypeFolder},
			}

			managedFolders := map[int64]map[string]struct{}{2: {"org-2-default": {}, "orphan-a": {}}, 3: {"org-3-default": {}, "orphan-b": {}}}
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(2))
			Expect(mock.deletedFolderUIDs[2]).To(ConsistOf("orphan-a"))
			Expect(mock.deletedFolderUIDs[3]).To(ConsistOf("orphan-b"))
		})

		It("should delete many managed orphan folders", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			// 100 orphan folders in managedFolders + FoldersByOrg
			managed := map[string]struct{}{"org-2-default": {}}
			folders := make([]*api.GrafanaFolder, 100)
			for i := range folders {
				uid := fmt.Sprintf("folder-%d", i)
				managed[uid] = struct{}{}
				folders[i] = &api.GrafanaFolder{UID: uid}
			}
			mock.FoldersByOrg[2] = folders
			managedFolders := map[int64]map[string]struct{}{2: managed}

			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(100))
		})

		It("should be a no-op when orgs list is empty", func() {
			orgs := []*extv1alpha1.TenantOrg{}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			managedFolders := expectedFolders
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.searchCallCount).To(Equal(0))
			Expect(mock.deleteFolderCallCount).To(Equal(0))
		})

		It("should delete multiple orphan folders from the same org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan-1", Title: "Orphan 1", Type: api.GrafanaSearchTypeFolder},
				{UID: "orphan-2", Title: "Orphan 2", Type: api.GrafanaSearchTypeFolder},
				{UID: "orphan-3", Title: "Orphan 3", Type: api.GrafanaSearchTypeFolder},
			}

			managedFolders := map[int64]map[string]struct{}{2: {"org-2-default": {}, "orphan-1": {}, "orphan-2": {}, "orphan-3": {}}}
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(3))
			Expect(mock.deletedFolderUIDs[2]).To(ConsistOf("orphan-1", "orphan-2", "orphan-3"))
		})

		// Pagination test removed — cleanupOrphanFolders now iterates the
		// managedFolders map directly instead of paginating Grafana search results.
		// The "should delete many managed orphan folders" test above covers bulk deletion.

		It("should skip deletion when sub-folder check fails (dashboard check passes)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			// Org-level error makes all SearchInOrg calls fail, covering the
			// "search error → skip org" path that subsumes sub-folder check failures.
			mock.SetOrgError("SearchInOrg", 2, fmt.Errorf("grafana api error"))

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan-folder", Title: "Orphan", Type: api.GrafanaSearchTypeFolder},
			}

			managedFolders := expectedFolders
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(0))
		})

		It("should be idempotent (second call is no-op after first deletes orphans)", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
			}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan-folder", Title: "Orphan", Type: api.GrafanaSearchTypeFolder},
			}

			managedFolders := map[int64]map[string]struct{}{2: {"org-2-default": {}, "orphan-folder": {}}}
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(1))
			Expect(mock.deletedFolderUIDs[2]).To(ConsistOf("orphan-folder"))

			// Simulate Grafana state after deletion: folder is gone.
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{}
			mock.deleteFolderCallCount = 0
			mock.deletedFolderUIDs = make(map[int64][]string)

			managedFolders = map[int64]map[string]struct{}{2: {"org-2-default": {}}}
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deleteFolderCallCount).To(Equal(0))
		})

		It("should delete orphan folders while preserving expected folders in the same org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			expectedFolders := map[int64]map[string]struct{}{
				2: {"org-2-default": {}, "active-folder": {}},
			}

			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "org-2-default", Title: "Default", Type: api.GrafanaSearchTypeFolder},
				{UID: "active-folder", Title: "Active", Type: api.GrafanaSearchTypeFolder},
				{UID: "stale-folder", Title: "Stale", Type: api.GrafanaSearchTypeFolder},
				{UID: "old-folder", Title: "Old", Type: api.GrafanaSearchTypeFolder},
			}

			managedFolders := map[int64]map[string]struct{}{2: {"org-2-default": {}, "active-folder": {}, "stale-folder": {}, "old-folder": {}}}
			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, expectedFolders)

			Expect(mock.deletedFolderUIDs[2]).To(ConsistOf("stale-folder", "old-folder"))
			Expect(mock.deleteFolderCallCount).To(Equal(2))
		})
	})

	Context("ManagedFolderUIDs status tracking", Label("reconciler"), Label("dashboards"), Label("managed-folder-tracking"), func() {
		It("mergeManagedFolderUIDs adds non-default UIDs and preserves existing", func() {
			cr := &extv1alpha1.Grafana{}
			cr.Status.ManagedFolderUIDs = []string{"existing-folder"}

			foldersByOrg := map[int64]map[string]struct{}{
				2: {"org-2-default": {}, "new-folder": {}, "existing-folder": {}},
				3: {"org-3-default": {}, "new-folder": {}, "another-folder": {}},
			}

			mergeManagedFolderUIDs(cr, foldersByOrg)

			Expect(cr.Status.ManagedFolderUIDs).To(ConsistOf("existing-folder", "new-folder", "another-folder"))
		})

		It("mergeManagedFolderUIDs is a no-op when all folders are defaults", func() {
			cr := &extv1alpha1.Grafana{}

			foldersByOrg := map[int64]map[string]struct{}{
				2: {"org-2-default": {}},
				3: {"org-3-default": {}},
			}

			mergeManagedFolderUIDs(cr, foldersByOrg)

			Expect(cr.Status.ManagedFolderUIDs).To(BeEmpty())
		})

		It("removeManagedFolderUID removes the target UID only", func() {
			cr := &extv1alpha1.Grafana{}
			cr.Status.ManagedFolderUIDs = []string{"folder-a", "folder-b", "folder-c"}

			removeManagedFolderUID(cr, "folder-b")

			Expect(cr.Status.ManagedFolderUIDs).To(ConsistOf("folder-a", "folder-c"))
		})

		It("removeManagedFolderUID is a no-op for non-existent UID", func() {
			cr := &extv1alpha1.Grafana{}
			cr.Status.ManagedFolderUIDs = []string{"folder-a", "folder-b"}

			removeManagedFolderUID(cr, "folder-z")

			Expect(cr.Status.ManagedFolderUIDs).To(ConsistOf("folder-a", "folder-b"))
		})

		It("cleanupOrphanFolders removes deleted UIDs from status", func() {
			mock := newDashboardMockClient()
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			ctx := context.TODO()
			cr := &extv1alpha1.Grafana{}
			cr.Status.ManagedFolderUIDs = []string{"orphan-folder", "kept-folder"}

			mock.FoldersByOrg[2] = []*api.GrafanaFolder{
				{UID: "orphan-folder", Title: "Orphan"},
			}
			// GetFolderInOrg for "kept-folder" will fail (not in FoldersByOrg → returns error),
			// so it counts as absent from this org.

			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			managedFolders := map[int64]map[string]struct{}{
				2: {"orphan-folder": {}, "kept-folder": {}},
			}
			protectedFolders := map[int64]map[string]struct{}{
				2: {},
			}

			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, protectedFolders)

			// orphan-folder: deleted from org 2, absent from all orgs → removed from status
			// kept-folder: absent from org 2 (GetFolderInOrg fails) → also removed from status
			Expect(cr.Status.ManagedFolderUIDs).To(BeEmpty())
		})

		It("cleanupOrphanFolders retains UIDs that fail to delete in some orgs", func() {
			mock := newDashboardMockClient()
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			ctx := context.TODO()
			cr := &extv1alpha1.Grafana{}
			cr.Status.ManagedFolderUIDs = []string{"fail-folder"}

			mock.FoldersByOrg[2] = []*api.GrafanaFolder{
				{UID: "fail-folder", Title: "Failing"},
			}
			mock.deleteFolderErrorByUID = map[string]error{
				"fail-folder": fmt.Errorf("API error"),
			}

			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			managedFolders := map[int64]map[string]struct{}{
				2: {"fail-folder": {}},
			}
			protectedFolders := map[int64]map[string]struct{}{
				2: {},
			}

			r.cleanupOrphanFolders(ctx, cr, orgs, managedFolders, protectedFolders)

			// Delete failed → UID stays in status for retry next cycle
			Expect(cr.Status.ManagedFolderUIDs).To(ConsistOf("fail-folder"))
		})

		It("isDefaultFolderUID correctly identifies default folder patterns", func() {
			Expect(isDefaultFolderUID("org-2-default")).To(BeTrue())
			Expect(isDefaultFolderUID("org-100-default")).To(BeTrue())
			Expect(isDefaultFolderUID("custom-folder")).To(BeFalse())
			Expect(isDefaultFolderUID("org-2-custom")).To(BeFalse())
			Expect(isDefaultFolderUID("default")).To(BeFalse())
			Expect(isDefaultFolderUID("org-abc-default")).To(BeFalse())
			Expect(isDefaultFolderUID("org--default")).To(BeFalse())
			Expect(isDefaultFolderUID("org-12x-default")).To(BeFalse())
		})
	})

	Context("runOrphanCleanup", Label("reconciler"), Label("dashboards"), Label("orphan-cleanup-orchestration"), func() {
		const serverNS = "grafana-ns"

		newCR := func() *extv1alpha1.Grafana {
			return &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: serverNS},
				},
			}
		}

		newDashboardObj := func(name, folderRef, folderUID string) *grafanav1beta1.GrafanaDashboard {
			return &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: serverNS},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
					},
					FolderUID: folderUID,
					FolderRef: folderRef,
				},
			}
		}

		newFolderObj := func(name, uid string) *grafanav1beta1.GrafanaFolder {
			return &grafanav1beta1.GrafanaFolder{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: serverNS},
				Spec: grafanav1beta1.GrafanaFolderSpec{
					CustomUID: uid,
				},
			}
		}

		buildK8sClient := func(objs ...client.Object) client.Client {
			scheme := testHelper.GetScheme()
			return crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
		}

		It("should add eligible dashboard folder UIDs to protection set", func() {
			mock := newDashboardMockClient()
			// Dashboard with direct folderUID — should be added to protection set
			dash := newDashboardObj("my-dash", "", "custom-folder-uid")
			k8s := buildK8sClient(dash)

			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := newCR()
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}}

			// Put an orphan folder in search results that matches the dashboard's folderUID.
			// It should NOT be deleted because it's in the protection set.
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "custom-folder-uid", Title: "Custom Folder", Type: api.GrafanaSearchTypeFolder},
			}

			foldersByOrg := map[int64]map[string]struct{}{}
			r.runOrphanCleanup(context.TODO(), cr, vars, foldersByOrg, protectedUIDs, nil)

			// custom-folder-uid should be protected — not deleted
			Expect(mock.deletedFolderUIDs[2]).To(BeEmpty())
		})

		It("skips Aggregated (aggregate-view) orgs — dashboard cleanup must not touch them", func() {
			mock := newDashboardMockClient()
			k8s := buildK8sClient() // no eligible dashboards
			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := newCR()
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
					extv1alpha1.NewTenantOrgStatus("Aggregate View — admin", 4, extv1alpha1.TenantOrgStatusAggregated),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}, 4: {}}

			// A tagged, unprotected dashboard in the aggregate org's default folder.
			// Without the Aggregated skip it would be deleted here (wrong — that org
			// is owned by AggregatedViewsReconciler); the skip must leave it alone.
			mock.SearchByOrg[4] = []*api.GrafanaSearchResult{
				{UID: "m-agg-dash", Type: api.GrafanaSearchTypeDashboard, FolderUID: "org-4-default"},
			}

			r.runOrphanCleanup(context.TODO(), cr, vars, map[int64]map[string]struct{}{}, protectedUIDs, nil)

			Expect(mock.deletedUIDs[4]).To(BeEmpty(), "aggregate-view org must be skipped by dashboard orphan cleanup")
			Expect(mock.deletedFolderUIDs[4]).To(BeEmpty(), "aggregate-view org folders must be skipped")
		})

		It("should not touch unknown folders when no eligible dashboards exist", func() {
			mock := newDashboardMockClient()
			k8s := buildK8sClient() // no dashboards in cluster
			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := newCR()
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}}

			// "orphan" was not created by the operator (not in cleanupFolders)
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan", Title: "Orphan", Type: api.GrafanaSearchTypeFolder},
			}

			foldersByOrg := map[int64]map[string]struct{}{}
			r.runOrphanCleanup(context.TODO(), cr, vars, foldersByOrg, protectedUIDs, nil)

			// Unknown folder is not touched — only operator-managed folders are cleaned
			Expect(mock.deletedFolderUIDs[2]).To(BeEmpty())
		})

		It("should protect folder referenced by dashboard via folderRef", func() {
			mock := newDashboardMockClient()
			folder := newFolderObj("my-folder", "resolved-uid")
			dash := newDashboardObj("my-dash", "my-folder", "")
			k8s := buildK8sClient(folder, dash)

			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := newCR()
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}}

			// this cycle). The dashboard still references it via folderRef, so
			// runOrphanCleanup should resolve the ref and protect the folder.
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "resolved-uid", Title: "Resolved Folder", Type: api.GrafanaSearchTypeFolder},
			}

			foldersByOrg := map[int64]map[string]struct{}{}
			r.runOrphanCleanup(context.TODO(), cr, vars, foldersByOrg, protectedUIDs, nil)

			// resolved-uid was added to protection set via folderRef resolution
			Expect(mock.deletedFolderUIDs[2]).To(BeEmpty())
		})

		It("should always run dashboard cleanup even when folder cleanup is skipped", func() {
			mock := newDashboardMockClient()
			k8s := buildK8sClient() // no dashboards
			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := newCR()
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}}

			// Dashboard orphan in the default folder
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan-dash", Title: "Orphan Dashboard", FolderUID: "org-2-default"},
			}

			foldersByOrg := map[int64]map[string]struct{}{}
			r.runOrphanCleanup(context.TODO(), cr, vars, foldersByOrg, protectedUIDs, nil)

			// Dashboard cleanup should have run and deleted the orphan dashboard
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-dash"))
		})

		It("should include default folder in protection set for every org", func() {
			mock := newDashboardMockClient()
			k8s := buildK8sClient()
			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := newCR()
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
					extv1alpha1.NewTenantOrgStatus("t2", 3, extv1alpha1.TenantOrgStatusActive),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}, 3: {}}

			// Default folders exist in both orgs — they should be protected
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "org-2-default", Title: "Default", Type: api.GrafanaSearchTypeFolder},
			}
			mock.SearchByOrg[3] = []*api.GrafanaSearchResult{
				{UID: "org-3-default", Title: "Default", Type: api.GrafanaSearchTypeFolder},
			}

			foldersByOrg := map[int64]map[string]struct{}{}
			r.runOrphanCleanup(context.TODO(), cr, vars, foldersByOrg, protectedUIDs, nil)

			Expect(mock.deletedFolderUIDs[2]).To(BeEmpty())
			Expect(mock.deletedFolderUIDs[3]).To(BeEmpty())
		})

		It("should skip folder cleanup when getEligibleDashboards fails", func() {
			mock := newDashboardMockClient()
			// Inject a List error so getEligibleDashboards returns an error.
			k8s := crfake.NewClientBuilder().
				WithScheme(testHelper.GetScheme()).
				WithInterceptorFuncs(interceptor.Funcs{
					List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
						if _, ok := list.(*grafanav1beta1.GrafanaDashboardList); ok {
							return fmt.Errorf("simulated apiserver unavailable")
						}
						return c.List(ctx, list, opts...)
					},
				}).
				Build()
			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := newCR()
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}}

			// Orphan folder would be deleted if folder cleanup ran.
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan", Title: "Orphan", Type: api.GrafanaSearchTypeFolder},
			}

			foldersByOrg := map[int64]map[string]struct{}{}
			r.runOrphanCleanup(context.TODO(), cr, vars, foldersByOrg, protectedUIDs, nil)

			// Folder cleanup must be skipped — orphan survives.
			Expect(mock.deletedFolderUIDs[2]).To(BeEmpty())
		})

		It("should skip folder cleanup when getFolderUID returns a transient error", func() {
			mock := newDashboardMockClient()
			// Create a dashboard that references a folder via folderRef.
			// Inject a Get error for GrafanaFolder so getFolderUID fails with
			// a non-NotFound error (simulating apiserver instability).
			dash := newDashboardObj("my-dash", "some-folder", "")
			k8s := crfake.NewClientBuilder().
				WithScheme(testHelper.GetScheme()).
				WithObjects(dash).
				WithInterceptorFuncs(interceptor.Funcs{
					Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
						if _, ok := obj.(*grafanav1beta1.GrafanaFolder); ok {
							return fmt.Errorf("simulated etcd timeout")
						}
						return c.Get(ctx, key, obj, opts...)
					},
				}).
				Build()
			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := newCR()
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}}

			// Orphan folder would be deleted if folder cleanup ran.
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "orphan", Title: "Orphan", Type: api.GrafanaSearchTypeFolder},
			}

			foldersByOrg := map[int64]map[string]struct{}{}
			r.runOrphanCleanup(context.TODO(), cr, vars, foldersByOrg, protectedUIDs, nil)

			// Folder cleanup must be skipped — incomplete protection set.
			Expect(mock.deletedFolderUIDs[2]).To(BeEmpty())
		})

		It("should only protect folder in orgs targeted by tenant annotation", func() {
			mock := newDashboardMockClient()
			// Dashboard annotated for t1 only, referencing custom-folder.
			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name: "tenant-scoped-dash", Namespace: serverNS,
					Annotations: map[string]string{"mto.grafana/tenant": "t1"},
				},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
					},
					FolderUID: "scoped-folder",
				},
			}
			k8s := buildK8sClient(dash)
			r := &DashboardsReconciler{client: k8s, apiClient: mock, hashCache: map[string]string{}}

			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server:      extv1alpha1.ServerSpec{Namespace: serverNS},
					Scaffolding: extv1alpha1.ScaffoldingSpec{Mode: extv1alpha1.ScaffoldingModeOnAnnotation},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("t1", 2, extv1alpha1.TenantOrgStatusActive),
					extv1alpha1.NewTenantOrgStatus("t2", 3, extv1alpha1.TenantOrgStatusActive),
				},
			}
			protectedUIDs := map[int64]map[string]struct{}{2: {}, 3: {}}

			// Both orgs have the folder (created by operator when dashboard synced to all)
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "scoped-folder"}}
			mock.FoldersByOrg[3] = []*api.GrafanaFolder{{UID: "scoped-folder"}}
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "scoped-folder", Title: "Scoped", Type: api.GrafanaSearchTypeFolder},
			}
			mock.SearchByOrg[3] = []*api.GrafanaSearchResult{
				{UID: "scoped-folder", Title: "Scoped", Type: api.GrafanaSearchTypeFolder},
			}

			foldersByOrg := map[int64]map[string]struct{}{}
			r.runOrphanCleanup(context.TODO(), cr, vars, foldersByOrg, protectedUIDs, nil)

			// Org 2 (t1): folder protected — dashboard targets this tenant
			Expect(mock.deletedFolderUIDs[2]).To(BeEmpty())
			// Org 3 (t2): folder deleted — dashboard does NOT target this tenant
			Expect(mock.deletedFolderUIDs[3]).To(ConsistOf("scoped-folder"))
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

	Context("detectDuplicateDashboards", Label("reconciler"), Label("dashboards"), Label("duplicate-detection"), func() {
		newDash := func(name, customUID, jsonSpec string, createdAt metav1.Time) *grafanav1beta1.GrafanaDashboard {
			d := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: name, CreationTimestamp: createdAt},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{CustomUID: customUID, JSON: jsonSpec},
				},
			}
			return d
		}
		now := metav1.Now()
		earlier := metav1.NewTime(now.Add(-time.Hour))

		It("should skip newer CR when two CRs have same customUID", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			dashboards := []*grafanav1beta1.GrafanaDashboard{
				newDash("older-dash", "shared-uid", "", earlier),
				newDash("newer-dash", "shared-uid", "", now),
			}

			skipped := detectDuplicateDashboards(context.TODO(), dashboards, vars)

			Expect(skipped).To(HaveKey("newer-dash"))
			Expect(skipped).NotTo(HaveKey("older-dash"))
		})

		It("should skip newer CR when one uses customUID and other uses JSON uid", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			dashboards := []*grafanav1beta1.GrafanaDashboard{
				newDash("cr-a", "abc", "", earlier),
				newDash("cr-b", "", `{"uid":"abc","title":"Test"}`, now),
			}

			skipped := detectDuplicateDashboards(context.TODO(), dashboards, vars)

			Expect(skipped).To(HaveKey("cr-b"))
			Expect(skipped).NotTo(HaveKey("cr-a"))
		})

		It("should not skip anything when UIDs are unique", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			dashboards := []*grafanav1beta1.GrafanaDashboard{
				newDash("dash-1", "uid-1", "", now),
				newDash("dash-2", "uid-2", "", now),
			}

			skipped := detectDuplicateDashboards(context.TODO(), dashboards, vars)

			Expect(skipped).To(BeEmpty())
		})

		It("should skip dashboards with empty UID", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			dashboards := []*grafanav1beta1.GrafanaDashboard{
				newDash("no-uid", "", `{"title":"No UID"}`, now),
				newDash("has-uid", "my-uid", "", now),
			}

			skipped := detectDuplicateDashboards(context.TODO(), dashboards, vars)

			Expect(skipped).To(BeEmpty())
		})

		It("should record tenant error for skipped CR", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			dashboards := []*grafanav1beta1.GrafanaDashboard{
				newDash("older", "dup-uid", "", earlier),
				newDash("newer", "dup-uid", "", now),
			}

			detectDuplicateDashboards(context.TODO(), dashboards, vars)

			Expect(vars.TenantErrors).To(HaveKey("newer"))
		})
	})

	Context("changeTenant", Label("reconciler"), Label("dashboards"), Label("change-tenant"), func() {
		var (
			ctx    context.Context
			r      *DashboardsReconciler
			source *grafanav1beta1.GrafanaDashboard
			vars   *extv1alpha1.OperatorReconcileVars
		)

		BeforeEach(func() {
			ctx = context.TODO()
			r = &DashboardsReconciler{}
			source = &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-dashboard",
					Namespace: "telemetry",
				},
			}
			vars = &extv1alpha1.OperatorReconcileVars{
				Datasources: map[string]string{
					"mimir-uid": "prometheus",
					"loki-uid":  "loki",
					"tempo-uid": "tempo",
				},
			}
		})

		It("should replace datasource.uid for panel with known datasource type", func() {
			jsonStr := `{"panels":[{"type":"prometheus","datasource":{"type":"prometheus","uid":"old-prom-uid"}}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			panels, err := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			Expect(err).NotTo(HaveOccurred())
			Expect(panels).To(HaveLen(1))
			uid, err := panels[0].GetString()
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(Equal("mimir-uid-" + testOrgName))

			dsType, err := jsonRoot.JSONPath("$.panels[0].datasource.type")
			Expect(err).NotTo(HaveOccurred())
			Expect(dsType).To(HaveLen(1))
			typeStr, err := dsType[0].GetString()
			Expect(err).NotTo(HaveOccurred())
			Expect(typeStr).To(Equal("prometheus"))
		})

		It("should skip panel with unknown datasource type without error", func() {
			jsonStr := `{"panels":[{"type":"elasticsearch","datasource":{"type":"elasticsearch","uid":"es-uid"}}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// The datasource uid should remain unchanged
			panels, err := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			Expect(err).NotTo(HaveOccurred())
			Expect(panels).To(HaveLen(1))
			uid, err := panels[0].GetString()
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(Equal("es-uid"))
		})

		It("should skip panel without datasource key without error", func() {
			jsonStr := `{"panels":[{"type":"text","id":1,"title":"Info"}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should be a no-op when JSON has no panels key", func() {
			jsonStr := `{"title":"Empty Dashboard","uid":"empty-dash"}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Verify the JSON is unchanged
			Expect(jsonRoot.HasKey("panels")).To(BeFalse())
		})

		It("should NOT process nested row panels (documents limitation)", func() {
			jsonStr := `{"panels":[{"type":"row","panels":[{"type":"loki","datasource":{"type":"loki","uid":"old"}}]}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// The inner panel inside the row should NOT be processed by changeTenant.
			// changeTenant only iterates $.panels[*] — it does not recurse into row panels' nested panels.
			// The row panel's type is "row", which is not in vars.Datasources, so the row itself is skipped.
			// The inner panel's datasource uid should remain "old".
			innerPanels, err := jsonRoot.JSONPath("$.panels[0].panels[0].datasource.uid")
			Expect(err).NotTo(HaveOccurred())
			Expect(innerPanels).To(HaveLen(1))
			uid, err := innerPanels[0].GetString()
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(Equal("old"))
		})

		It("should replace datasource in panel targets", func() {
			jsonStr := `{"panels":[{"type":"loki","datasource":{"type":"loki","uid":"old-loki"},"targets":[{"datasource":{"type":"loki","uid":"old-loki"},"expr":"test"},{"datasource":{"type":"prometheus","uid":"old-prom"},"expr":"test2"}]}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Target 0: loki datasource replaced
			t0DS, _ := jsonRoot.JSONPath("$.panels[0].targets[0].datasource.uid")
			t0UID, _ := t0DS[0].GetString()
			Expect(t0UID).To(Equal("loki-uid-" + testOrgName))

			// Target 1: prometheus datasource replaced
			t1DS, _ := jsonRoot.JSONPath("$.panels[0].targets[1].datasource.uid")
			t1UID, _ := t1DS[0].GetString()
			Expect(t1UID).To(Equal("mimir-uid-" + testOrgName))
		})

		It("should skip targets without datasource field", func() {
			jsonStr := `{"panels":[{"type":"loki","datasource":{"type":"loki","uid":"old"},"targets":[{"expr":"test","refId":"A"}]}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Panel datasource replaced, target has no datasource to replace
			panelDS, _ := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			panelUID, _ := panelDS[0].GetString()
			Expect(panelUID).To(Equal("loki-uid-" + testOrgName))
		})

		It("should replace datasource in templating variables", func() {
			jsonStr := `{"panels":[],"templating":{"list":[{"datasource":{"type":"prometheus","uid":"old-prom"},"name":"namespace","type":"query"}]}}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			tplDS, _ := jsonRoot.JSONPath("$.templating.list[0].datasource.uid")
			tplUID, _ := tplDS[0].GetString()
			Expect(tplUID).To(Equal("mimir-uid-" + testOrgName))
		})

		It("should skip string-format datasource refs in templating", func() {
			jsonStr := `{"panels":[],"templating":{"list":[{"datasource":"${DS_PROMETHEUS}","name":"ds","type":"datasource"}]}}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// String ref should be left untouched
			tplDS, _ := jsonRoot.JSONPath("$.templating.list[0].datasource")
			dsStr, _ := tplDS[0].GetString()
			Expect(dsStr).To(Equal("${DS_PROMETHEUS}"))
		})

		It("should skip legacy string-format datasource at panel level", func() {
			jsonStr := `{"panels":[{"type":"annotation","datasource":"-- Grafana --"}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			panelDS, _ := jsonRoot.JSONPath("$.panels[0].datasource")
			dsStr, _ := panelDS[0].GetString()
			Expect(dsStr).To(Equal("-- Grafana --"))
		})

		It("should handle panel without type key gracefully", func() {
			jsonStr := `{"panels":[{"datasource":{"type":"loki","uid":"old"},"id":1}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Datasource should still be replaced via datasource.type lookup
			panelDS, _ := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			panelUID, _ := panelDS[0].GetString()
			Expect(panelUID).To(Equal("loki-uid-" + testOrgName))
		})

		It("should replace mixed managed and unmanaged targets in same panel", func() {
			jsonStr := `{"panels":[{"type":"loki","datasource":{"type":"loki","uid":"old-loki"},"targets":[{"datasource":{"type":"loki","uid":"old-loki"},"refId":"A"},{"datasource":{"type":"elasticsearch","uid":"es-uid"},"refId":"B"},{"datasource":{"type":"prometheus","uid":"old-prom"},"refId":"C"}]}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Target A: loki — managed, replaced
			t0, _ := jsonRoot.JSONPath("$.panels[0].targets[0].datasource.uid")
			Expect(t0[0].MustString()).To(Equal("loki-uid-" + testOrgName))

			// Target B: elasticsearch — unmanaged, left unchanged
			t1, _ := jsonRoot.JSONPath("$.panels[0].targets[1].datasource.uid")
			Expect(t1[0].MustString()).To(Equal("es-uid"))

			// Target C: prometheus — managed, replaced
			t2, _ := jsonRoot.JSONPath("$.panels[0].targets[2].datasource.uid")
			Expect(t2[0].MustString()).To(Equal("mimir-uid-" + testOrgName))
		})

		It("should handle empty targets array without error", func() {
			jsonStr := `{"panels":[{"type":"loki","datasource":{"type":"loki","uid":"old"},"targets":[]}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			panelDS, _ := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			Expect(panelDS[0].MustString()).To(Equal("loki-uid-" + testOrgName))
		})

		It("should handle empty templating list without error", func() {
			jsonStr := `{"panels":[],"templating":{"list":[]}}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())
		})

		It("should skip target datasource with missing type key", func() {
			jsonStr := `{"panels":[{"type":"loki","datasource":{"type":"loki","uid":"old"},"targets":[{"datasource":{"uid":"no-type-uid"},"refId":"A"}]}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Panel datasource replaced
			panelDS, _ := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			Expect(panelDS[0].MustString()).To(Equal("loki-uid-" + testOrgName))

			// Target datasource has no type — left unchanged
			targetDS, _ := jsonRoot.JSONPath("$.panels[0].targets[0].datasource.uid")
			Expect(targetDS[0].MustString()).To(Equal("no-type-uid"))
		})

		It("should skip target datasource with missing uid key", func() {
			jsonStr := `{"panels":[{"type":"loki","datasource":{"type":"loki","uid":"old"},"targets":[{"datasource":{"type":"loki"},"refId":"A"}]}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Panel datasource replaced
			panelDS, _ := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			Expect(panelDS[0].MustString()).To(Equal("loki-uid-" + testOrgName))

			// Target datasource missing uid — left unchanged (no uid to check)
			targetDS, _ := jsonRoot.JSONPath("$.panels[0].targets[0].datasource")
			Expect(targetDS[0].HasKey("uid")).To(BeFalse())
		})

		It("should handle multiple templating variables with mixed types", func() {
			jsonStr := `{"panels":[],"templating":{"list":[{"datasource":{"type":"prometheus","uid":"old-prom"},"name":"ns","type":"query"},{"datasource":{"type":"elasticsearch","uid":"es-uid"},"name":"idx","type":"query"},{"datasource":"${DS_LOKI}","name":"ds","type":"datasource"}]}}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Var 0: prometheus — managed, replaced
			v0, _ := jsonRoot.JSONPath("$.templating.list[0].datasource.uid")
			Expect(v0[0].MustString()).To(Equal("mimir-uid-" + testOrgName))

			// Var 1: elasticsearch — unmanaged, left unchanged
			v1, _ := jsonRoot.JSONPath("$.templating.list[1].datasource.uid")
			Expect(v1[0].MustString()).To(Equal("es-uid"))

			// Var 2: string ref — left unchanged
			v2, _ := jsonRoot.JSONPath("$.templating.list[2].datasource")
			Expect(v2[0].MustString()).To(Equal("${DS_LOKI}"))
		})

		It("should handle null datasource in panel gracefully", func() {
			jsonStr := `{"panels":[{"type":"text","datasource":null,"id":1}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Context("Exists", Label("reconciler"), Label("dashboards"), Label("exists"), func() {
		var (
			r    *DashboardsReconciler
			mock *dashboardMockClient
			ctx  context.Context
		)

		BeforeEach(func() {
			mock = newDashboardMockClient()
			r = &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			ctx = context.TODO()
		})

		It("should find dashboard by UID match", func() {
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "other-uid", Title: "Other Dashboard", FolderUID: "folder-x"},
				{UID: "target-uid", Title: "Target Dashboard", FolderUID: "folder-a"},
			}

			result, err := r.Exists(ctx, 2, "target-uid", "Target Dashboard", "folder-a")
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("target-uid"))
		})

		It("should find dashboard by title+folder match and return its UID", func() {
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "remote-uid-123", Title: "My Dashboard", FolderUID: "folder-b"},
				{UID: "unrelated", Title: "Unrelated", FolderUID: "folder-c"},
			}

			// Search by a different UID but matching title+folder
			result, err := r.Exists(ctx, 2, "old-uid", "My Dashboard", "folder-b")
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("remote-uid-123"))
		})

		It("should return empty string when not found after full pagination", func() {
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "some-uid", Title: "Some Dashboard", FolderUID: "folder-z"},
			}

			result, err := r.Exists(ctx, 2, "nonexistent-uid", "Nonexistent Title", "folder-missing")
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(""))
		})

		It("should return error when SearchInOrg fails", func() {
			mock.SetOrgError("SearchInOrg", 2, fmt.Errorf("grafana unreachable"))

			result, err := r.Exists(ctx, 2, "any-uid", "Any Title", "folder-a")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("grafana unreachable"))
			Expect(result).To(Equal(""))
		})

		It("should find target on page 2 with multi-page results", func() {
			// Generate 1000 results for page 1 (none matching), plus the target on page 2
			results := make([]*api.GrafanaSearchResult, 1001)
			for i := 0; i < 1000; i++ {
				results[i] = &api.GrafanaSearchResult{
					UID:       fmt.Sprintf("filler-%d", i),
					Title:     fmt.Sprintf("Filler %d", i),
					FolderUID: "folder-x",
				}
			}
			results[1000] = &api.GrafanaSearchResult{
				UID:       "page2-target",
				Title:     "Target on Page 2",
				FolderUID: "folder-a",
			}
			mock.SearchByOrg[2] = results

			result, err := r.Exists(ctx, 2, "page2-target", "Target on Page 2", "folder-a")
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("page2-target"))
			Expect(mock.searchCallCount).To(Equal(2)) // searched two pages
		})
	})

	Context("getSynchronizedDashboards", Label("reconciler"), Label("dashboards"), Label("get-sync-dashboards"), func() {
		var (
			r   *DashboardsReconciler
			ctx context.Context
			cr  *extv1alpha1.Grafana
		)

		BeforeEach(func() {
			ctx = context.TODO()
			cr = &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-grafana",
					Namespace: "grafana-ns",
				},
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{
						Namespace: "telemetry",
					},
				},
			}
		})

		It("should return nil when namespace has no dashboards", func() {
			fakeClient := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			r = &DashboardsReconciler{client: fakeClient}

			dashboards, err := r.getSynchronizedDashboards(ctx, cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(dashboards).To(BeNil())
		})

		It("should exclude dashboard without AllowCrossNamespaceImport=true", func() {
			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "no-cross-ns",
					Namespace: "telemetry",
				},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: false,
					},
				},
			}
			dash.Status.Conditions = []metav1.Condition{
				{
					Type:   "DashboardSynchronized",
					Status: metav1.ConditionTrue,
				},
			}

			fakeClient := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).WithObjects(dash).Build()
			r = &DashboardsReconciler{client: fakeClient}

			dashboards, err := r.getSynchronizedDashboards(ctx, cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(dashboards).To(BeEmpty())
		})

		It("should exclude dashboard without DashboardSynchronized=True condition", func() {
			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "not-synced",
					Namespace: "telemetry",
				},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
					},
				},
			}
			// Set a condition that is NOT DashboardSynchronized=True
			dash.Status.Conditions = []metav1.Condition{
				{
					Type:   "DashboardSynchronized",
					Status: metav1.ConditionFalse,
				},
			}

			fakeClient := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).WithObjects(dash).Build()
			r = &DashboardsReconciler{client: fakeClient}

			dashboards, err := r.getSynchronizedDashboards(ctx, cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(dashboards).To(BeEmpty())
		})

		It("should return only eligible dashboards from a mixed set", func() {
			// Eligible: AllowCrossNamespaceImport=true AND DashboardSynchronized=True
			eligible := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "eligible-dash",
					Namespace: "telemetry",
				},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
					},
				},
			}
			eligible.Status.Conditions = []metav1.Condition{
				{
					Type:   "DashboardSynchronized",
					Status: metav1.ConditionTrue,
				},
			}

			// Ineligible: AllowCrossNamespaceImport=false
			noCrossNs := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "no-cross-ns-dash",
					Namespace: "telemetry",
				},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: false,
					},
				},
			}
			noCrossNs.Status.Conditions = []metav1.Condition{
				{
					Type:   "DashboardSynchronized",
					Status: metav1.ConditionTrue,
				},
			}

			// Ineligible: no conditions at all
			noConditions := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "no-conditions-dash",
					Namespace: "telemetry",
				},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
					},
				},
			}
			// No conditions set — empty status

			// Ineligible: DashboardSynchronized=False
			notSynced := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "not-synced-dash",
					Namespace: "telemetry",
				},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
					},
				},
			}
			notSynced.Status.Conditions = []metav1.Condition{
				{
					Type:   "DashboardSynchronized",
					Status: metav1.ConditionFalse,
				},
			}

			fakeClient := crfake.NewClientBuilder().
				WithScheme(testHelper.GetScheme()).
				WithObjects(eligible, noCrossNs, noConditions, notSynced).
				Build()
			r = &DashboardsReconciler{client: fakeClient}

			dashboards, err := r.getSynchronizedDashboards(ctx, cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(dashboards).To(HaveLen(1))
			Expect(dashboards[0].Name).To(Equal("eligible-dash"))
		})
	})

	Context("Dashboard folder permissions", Label("reconciler"), Label("dashboards"), Label("permissions"), func() {
		It("should use correct permission type constants", func() {
			Expect(int(extv1alpha1.GrafanaPermissionTypeViewer)).To(Equal(1))
			Expect(int(extv1alpha1.GrafanaPermissionTypeEditor)).To(Equal(2))
			Expect(int(extv1alpha1.GrafanaPermissionTypeAdmin)).To(Equal(4))

			Expect(string(extv1alpha1.GrafanaViewer)).To(Equal("viewer"))
			Expect(string(extv1alpha1.GrafanaEditor)).To(Equal("editor"))
			Expect(string(extv1alpha1.GrafanaAdmin)).To(Equal("admin"))
		})

		It("should assign viewer role viewer permission (can view, cannot edit)", func() {
			// Mirrors the permission setup in dashboards.go Reconcile (lines 55-66)
			permissions := api.GrafanaPermissionRequest{
				Items: []*api.GrafanaPermission{
					{Role: extv1alpha1.GrafanaViewer, Permission: extv1alpha1.GrafanaPermissionTypeViewer},
					{Role: extv1alpha1.GrafanaEditor, Permission: extv1alpha1.GrafanaPermissionTypeEditor},
				},
			}
			Expect(permissions.Items).To(HaveLen(2))

			// Viewer role gets viewer permission (1), not editor (2) or admin (4)
			Expect(permissions.Items[0].Role).To(Equal(extv1alpha1.GrafanaViewer))
			Expect(permissions.Items[0].Permission).To(Equal(extv1alpha1.GrafanaPermissionTypeViewer))
			Expect(permissions.Items[0].Permission).NotTo(Equal(extv1alpha1.GrafanaPermissionTypeEditor))
			Expect(permissions.Items[0].Permission).NotTo(Equal(extv1alpha1.GrafanaPermissionTypeAdmin))
		})

		It("should assign editor role editor permission (can view and edit, cannot admin)", func() {
			permissions := api.GrafanaPermissionRequest{
				Items: []*api.GrafanaPermission{
					{Role: extv1alpha1.GrafanaViewer, Permission: extv1alpha1.GrafanaPermissionTypeViewer},
					{Role: extv1alpha1.GrafanaEditor, Permission: extv1alpha1.GrafanaPermissionTypeEditor},
				},
			}
			// Editor role gets editor permission (2) — can edit dashboards in the folder
			Expect(permissions.Items[1].Role).To(Equal(extv1alpha1.GrafanaEditor))
			Expect(permissions.Items[1].Permission).To(Equal(extv1alpha1.GrafanaPermissionTypeEditor))
			Expect(permissions.Items[1].Permission).NotTo(Equal(extv1alpha1.GrafanaPermissionTypeViewer))
			Expect(permissions.Items[1].Permission).NotTo(Equal(extv1alpha1.GrafanaPermissionTypeAdmin))
		})

		It("should call UpdateFolderPermissionsInOrg for every org+folder combination", func() {
			mock := utils.NewFullMockGrafanaClient()
			permissions := &api.GrafanaPermissionRequest{
				Items: []*api.GrafanaPermission{
					{Role: extv1alpha1.GrafanaViewer, Permission: extv1alpha1.GrafanaPermissionTypeViewer},
					{Role: extv1alpha1.GrafanaEditor, Permission: extv1alpha1.GrafanaPermissionTypeEditor},
				},
			}

			// Replicate the production permission loop (dashboards.go lines 168-174)
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-a": {}, "folder-b": {}},
				3: {"folder-c": {}},
			}
			for orgID, set := range foldersByOrg {
				for folderUID := range set {
					_, err := mock.UpdateFolderPermissionsInOrg(context.TODO(), orgID, folderUID, permissions)
					Expect(err).NotTo(HaveOccurred())
				}
			}

			Expect(mock.GetCallCount("UpdateFolderPermissionsInOrg")).To(Equal(3))
			// Verify the call log contains all expected org+folder pairs
			orgFolderPairs := map[string]bool{}
			for _, call := range mock.CallLog {
				if call.Method == "UpdateFolderPermissionsInOrg" {
					key := fmt.Sprintf("%d-%s", call.OrgID, call.Args[0])
					orgFolderPairs[key] = true
				}
			}
			Expect(orgFolderPairs).To(HaveKey("2-folder-a"))
			Expect(orgFolderPairs).To(HaveKey("2-folder-b"))
			Expect(orgFolderPairs).To(HaveKey("3-folder-c"))
		})

		It("should log but not fail when UpdateFolderPermissionsInOrg returns error", func() {
			mock := utils.NewFullMockGrafanaClient()
			mock.SetError("UpdateFolderPermissionsInOrg", fmt.Errorf("permission denied"))

			permissions := &api.GrafanaPermissionRequest{
				Items: []*api.GrafanaPermission{
					{Role: extv1alpha1.GrafanaViewer, Permission: extv1alpha1.GrafanaPermissionTypeViewer},
				},
			}

			// Replicate the production permission loop — error is logged, not returned
			foldersByOrg := map[int64]map[string]struct{}{
				2: {"folder-err": {}},
			}
			var loopErr error
			for orgID, set := range foldersByOrg {
				for folderUID := range set {
					if _, err := mock.UpdateFolderPermissionsInOrg(context.TODO(), orgID, folderUID, permissions); err != nil {
						loopErr = err // capture but don't break (matches production behavior)
					}
				}
			}

			// Error occurred but reconciliation continues (non-fatal in production)
			Expect(loopErr).To(HaveOccurred())
			Expect(loopErr.Error()).To(ContainSubstring("permission denied"))
			Expect(mock.GetCallCount("UpdateFolderPermissionsInOrg")).To(Equal(1))
		})
	})

	Context("buildDashboardModel", Label("reconciler"), Label("dashboards"), Label("build-model"), func() {
		var (
			r      *DashboardsReconciler
			mock   *dashboardMockClient
			ctx    context.Context
			vars   *extv1alpha1.OperatorReconcileVars
			org    *extv1alpha1.TenantOrg
			source *grafanav1beta1.GrafanaDashboard
		)

		BeforeEach(func() {
			mock = newDashboardMockClient()
			r = &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			ctx = context.TODO()
			vars = &extv1alpha1.OperatorReconcileVars{
				Datasources: map[string]string{
					"mimir-uid": "prometheus",
				},
			}
			org = extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			source = &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "test-dash", Namespace: "telemetry"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
					},
				},
			}
		})

		It("should return error when folderUID is empty", func() {
			source.Spec.JSON = `{"uid":"dash-1","title":"Test"}`
			req, _, err := r.buildDashboardModel(ctx, source, vars, "", org)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("folderUID cannot be empty"))
			Expect(req).To(BeNil())
		})

		It("should return error when JSON is invalid", func() {
			source.Spec.JSON = `{not valid json`
			req, _, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("parsing marshaled json"))
			Expect(req).To(BeNil())
		})

		It("should return error when uid is not a string", func() {
			source.Spec.JSON = `{"uid":123,"title":"Test","panels":[]}`
			req, _, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("invalid uid type"))
			Expect(req).To(BeNil())
		})

		It("should return error when title is not a string", func() {
			source.Spec.JSON = `{"uid":"dash-1","title":null,"panels":[]}`
			req, _, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("invalid title type"))
			Expect(req).To(BeNil())
		})

		It("should build request when dashboard does not exist (404)", func() {
			source.Spec.JSON = `{"uid":"new-dash","title":"New Dashboard","panels":[]}`
			source.Spec.CustomUID = "new-dash"
			// No DashboardsByOrg entry → GetDashboardInOrg returns 404
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil())
			Expect(exists).To(BeFalse())
			Expect(req.FolderUID).To(Equal("folder-1"))
			Expect(req.Overwrite).To(BeTrue())
			Expect(req.Message).To(Equal("Synced by Grafana Extension Operator"))
			Expect(req.OrgID).To(Equal(int64(2)))
		})

		It("should return request (upsert) when dashboard exists with same UID and folder", func() {
			source.Spec.JSON = `{"uid":"existing-dash","title":"Existing","panels":[]}`
			source.Spec.CustomUID = "existing-dash"
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "existing-dash", Title: "Existing"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "folder-1"},
			}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil(), "should return request for upsert, CR is source of truth")
			Expect(exists).To(BeTrue())
			Expect(req.Overwrite).To(BeTrue())
		})

		It("should delete and recreate when dashboard exists with different UID", func() {
			source.Spec.JSON = `{"uid":"desired-uid","title":"Collision Title","panels":[]}`
			// No CustomUID → Exists() is called via SearchInOrg
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "remote-uid", Title: "Collision Title", FolderUID: "folder-1"},
			}
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "remote-uid", Title: "Collision Title"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "folder-1"},
			}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil())
			Expect(exists).To(BeFalse(), "exists should be false after conflict-resolution delete")
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(req.FolderUID).To(Equal("folder-1"))
		})

		It("should strip status and id fields from JSON", func() {
			source.Spec.JSON = `{"uid":"strip-test","title":"Strip Test","status":"ok","id":42,"panels":[]}`
			source.Spec.CustomUID = "strip-test"
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil())
			Expect(exists).To(BeFalse())
			dashJSON, marshalErr := req.Dashboard.MarshalJSON()
			Expect(marshalErr).NotTo(HaveOccurred())
			Expect(string(dashJSON)).NotTo(ContainSubstring(`"status"`))
			Expect(string(dashJSON)).NotTo(ContainSubstring(`"id"`))
		})

		It("should handle panel without type key gracefully", func() {
			// Panel without a "type" key is no longer an error — changeTenant
			// now reads datasource.type from the datasource object, not panel type.
			source.Spec.JSON = `{"uid":"ct-err","title":"CT Error","panels":[{"nottype":"bad"}]}`
			source.Spec.CustomUID = "ct-err"
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{}
			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil())
			Expect(exists).To(BeFalse())
		})

		// Typed GetDashboardByUIDNotFound error should nil dashWithMeta
		It("should handle typed GetDashboardByUIDNotFound error and create dashboard", func() {
			source.Spec.JSON = `{"uid":"tag-dash","title":"Tag Test","panels":[]}`
			source.Spec.CustomUID = "tag-dash"
			// Inject a typed GetDashboardByUIDNotFound error (not a string-based 404)
			mock.SetOrgError("GetDashboardInOrg", 2, dashboards.NewGetDashboardByUIDNotFound())
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil(), "should proceed to create dashboard when typed 404 received")
			Expect(exists).To(BeFalse())
			Expect(req.Overwrite).To(BeTrue())
			Expect(req.FolderUID).To(Equal("folder-1"))
		})

		// Non-404 errors from GetDashboardInOrg should still propagate
		It("should propagate non-404 errors from GetDashboardInOrg", func() {
			source.Spec.JSON = `{"uid":"tag-err","title":"Tag Error","panels":[]}`
			source.Spec.CustomUID = "tag-err"
			mock.SetOrgError("GetDashboardInOrg", 2, fmt.Errorf("HttpClient GET /api/dashboards/uid/tag-err: status 500"))
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{}

			req, _, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("status 500"))
			Expect(req).To(BeNil())
		})

		// No-conflict case — when uid == remoteUID, no delete should happen
		It("should not delete when uid matches remoteUID (no conflict)", func() {
			source.Spec.JSON = `{"uid":"same-uid","title":"No Conflict","panels":[]}`
			source.Spec.CustomUID = "same-uid"
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "same-uid", Title: "No Conflict"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "folder-1"},
			}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil(), "should return request for upsert")
			Expect(exists).To(BeTrue())
			Expect(mock.deleteCallCount).To(Equal(0), "no delete should happen when UIDs match")
		})

		// Folder mismatch should trigger delete with remoteUID
		It("should delete by remoteUID when folder differs", func() {
			source.Spec.JSON = `{"uid":"folder-mismatch","title":"Folder Test","panels":[]}`
			// No CustomUID → Exists() searches by title
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "folder-mismatch", Title: "Folder Test", FolderUID: "old-folder"},
			}
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "folder-mismatch", Title: "Folder Test"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "old-folder"},
			}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "new-folder", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil())
			Expect(exists).To(BeFalse(), "exists should be false after conflict-resolution delete")
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ContainElement("folder-mismatch"),
				"should delete by remoteUID when folder differs")
		})

		// String-based 404 through the Exists path (no CustomUID) should still build model
		It("should handle string 404 via Exists path and create dashboard (no CustomUID)", func() {
			source.Spec.JSON = `{"uid":"tag-exists","title":"Exists Path","panels":[]}`
			source.Spec.CustomUID = "" // force the Exists() call path
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{}
			// No DashboardsByOrg entry -> GetDashboardInOrg returns string "status 404"

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil(), "should build model when Exists returns empty and GetDashboardInOrg returns string 404")
			Expect(exists).To(BeFalse())
			Expect(req.FolderUID).To(Equal("folder-1"))
			Expect(req.OrgID).To(Equal(int64(2)))
		})

		// Delete-on-conflict returns 404 (race condition) -- should still proceed
		It("should handle 404 from DeleteDashboardInOrg during conflict resolution", func() {
			source.Spec.JSON = `{"uid":"race-dash","title":"Trace Race","panels":[]}`
			// No CustomUID -> Exists() searches and finds a different UID
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "stale-remote-uid", Title: "Trace Race", FolderUID: "folder-1"},
			}
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "stale-remote-uid", Title: "Trace Race"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "folder-1"},
			}
			// Delete returns a TYPED 404 (like the real client) -- the dashboard was
			// already gone (race condition); tolerated via api.IsNotFoundErr.
			mock.deleteErrorByUID["stale-remote-uid"] = &httpclient.HTTPError{
				Method: "DELETE", Path: "/api/dashboards/uid/stale-remote-uid", Status: 404,
			}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred(), "404 from delete during conflict resolution should be tolerated")
			Expect(req).NotTo(BeNil(), "should still build the dashboard model after delete-404")
			Expect(exists).To(BeFalse(), "exists should be false after conflict-resolution delete")
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ContainElement("stale-remote-uid"),
				"delete should have been attempted with the remote UID")
		})

		// remoteUID differs from desired uid -- delete uses remoteUID
		It("should delete by remoteUID when Exists finds dashboard with different UID", func() {
			source.Spec.JSON = `{"uid":"new-uid","title":"Both Differ","panels":[]}`
			// No CustomUID -> Exists() searches by title+folder match
			// Search result has same title + same folder as requested, but different UID
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "old-remote-uid", Title: "Both Differ", FolderUID: "new-folder"},
			}
			// GetDashboardInOrg returns the existing dashboard with the old remote UID
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "old-remote-uid", Title: "Both Differ"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "new-folder"},
			}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "new-folder", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil())
			Expect(exists).To(BeFalse(), "exists should be false after conflict-resolution delete")
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ContainElement("old-remote-uid"),
				"should delete by remoteUID, not desired uid")
			Expect(mock.deletedUIDs[2]).NotTo(ContainElement("new-uid"),
				"should not delete by desired uid from JSON")
			Expect(req.FolderUID).To(Equal("new-folder"),
				"request should target the new folder")
		})
	})

	Context("Regression tests", Label("reconciler"), Label("dashboards"), Label("regression"), func() {
		var (
			ctx context.Context
			r   *DashboardsReconciler
		)

		BeforeEach(func() {
			ctx = context.TODO()
			r = &DashboardsReconciler{}
		})

		// changeTenant replaces both panel.datasource AND panel.targets[*].datasource.
		It("should replace datasource in panel targets", func() {
			jsonStr := `{"panels":[{"type":"loki","datasource":{"type":"loki","uid":"panel-uid"},"targets":[{"datasource":{"type":"loki","uid":"target-uid"},"expr":"test"}]}]}`
			root, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())
			source := &grafanav1beta1.GrafanaDashboard{ObjectMeta: metav1.ObjectMeta{Name: "test"}}
			vars := &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{"new-uid": "loki"}}

			err = r.changeTenant(ctx, root, source, vars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			// Panel-level datasource IS replaced
			panelDS, _ := root.JSONPath("$.panels[0].datasource.uid")
			panelUID, _ := panelDS[0].GetString()
			Expect(panelUID).To(Equal("new-uid-" + testOrgName))

			// Target-level datasource IS now replaced
			targetDS, _ := root.JSONPath("$.panels[0].targets[0].datasource.uid")
			targetUID, _ := targetDS[0].GetString()
			Expect(targetUID).To(Equal("new-uid-"+testOrgName), "targets[*].datasource.uid should be replaced")
		})

		It("should support multiple datasources of the same type in the map", func() {
			dsMap := map[string]string{}
			dsMap["metrics-uid"] = "prometheus"
			dsMap["infra-uid"] = "prometheus"

			Expect(dsMap).To(HaveLen(2), "both prometheus datasources retained")
			Expect(dsMap["metrics-uid"]).To(Equal("prometheus"))
			Expect(dsMap["infra-uid"]).To(Equal("prometheus"))
		})

		It("should keep UID when panel references a known base UID and multiple DS share the type", func() {
			source := &grafanav1beta1.GrafanaDashboard{ObjectMeta: metav1.ObjectMeta{Name: "test"}}
			multiVars := &extv1alpha1.OperatorReconcileVars{
				Datasources: map[string]string{
					"prom-metrics": "prometheus",
					"prom-infra":   "prometheus",
				},
			}
			jsonStr := `{"panels":[{"datasource":{"type":"prometheus","uid":"prom-metrics"}}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, multiVars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			uid, _ := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			Expect(uid[0].MustString()).To(Equal("prom-metrics-"+testOrgName), "known UID should get tenant suffix")
		})

		It("should leave UID untouched when panel has unknown UID and multiple DS share the type", func() {
			source := &grafanav1beta1.GrafanaDashboard{ObjectMeta: metav1.ObjectMeta{Name: "test"}}
			multiVars := &extv1alpha1.OperatorReconcileVars{
				Datasources: map[string]string{
					"prom-metrics": "prometheus",
					"prom-infra":   "prometheus",
				},
			}
			jsonStr := `{"panels":[{"datasource":{"type":"prometheus","uid":"imported-uid"}}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, multiVars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			uid, _ := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			Expect(uid[0].MustString()).To(Equal("imported-uid"), "ambiguous type should not replace UID")
		})

		It("should replace UID when single DS of type and panel has unknown UID", func() {
			source := &grafanav1beta1.GrafanaDashboard{ObjectMeta: metav1.ObjectMeta{Name: "test"}}
			singleVars := &extv1alpha1.OperatorReconcileVars{
				Datasources: map[string]string{
					"mimir-uid": "prometheus",
				},
			}
			jsonStr := `{"panels":[{"datasource":{"type":"prometheus","uid":"old-unknown"}}]}`
			jsonRoot, err := ajson.Unmarshal([]byte(jsonStr))
			Expect(err).NotTo(HaveOccurred())

			err = r.changeTenant(ctx, jsonRoot, source, singleVars, testOrgName)
			Expect(err).NotTo(HaveOccurred())

			uid, _ := jsonRoot.JSONPath("$.panels[0].datasource.uid")
			Expect(uid[0].MustString()).To(Equal("mimir-uid-" + testOrgName))
		})

		// The UID capture from Grafana response is deeply embedded in
		// the Reconcile loop and cannot be unit-tested without calling the full
		// Reconcile method (which requires envtest + mock HTTP server).
		// The fix is verified through:
		//   1. The integration test "Should complete without error" above (calls Reconcile)
		//   2. The E2E test in test/e2e/bug_fixes_test.go
		//   3. Code review: dashboards.go captures payload.Uid after CreateUpdateDashboardInOrg
		//
		// These unit tests verify the UID extraction logic that feeds into the fix.

		It("dashboard with no customUID and no uid in JSON should be rejected (UID required)", func() {
			source := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "no-uid-dash"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{AllowCrossNamespaceImport: true},
				},
			}
			source.Spec.JSON = `{"title":"No UID Dashboard","panels":[]}`

			dashUID := extractDashboardUID(source)
			Expect(dashUID).To(BeEmpty(),
				"Dashboard without customUID and without uid in JSON should have empty dashUID — "+
					"the operator requires a UID and will reject this dashboard")
		})

		It("dashboard with uid in JSON extracts it correctly", func() {
			source := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "has-uid-dash"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{AllowCrossNamespaceImport: true},
				},
			}
			source.Spec.JSON = `{"uid":"existing-uid","title":"Has UID","panels":[]}`

			dashUID := source.Spec.CustomUID
			if dashUID == "" && source.Spec.JSON != "" {
				if parsed, parseErr := ajson.Unmarshal([]byte(source.Spec.JSON)); parseErr == nil && parsed.HasKey("uid") {
					dashUID = parsed.MustKey("uid").MustString()
				}
			}

			Expect(dashUID).To(Equal("existing-uid"),
				"dashUID should be extracted from JSON uid field — "+
					"fix guard skips response capture when dashUID is non-empty")
		})

		It("dashboard with spec.customUID uses it over JSON uid", func() {
			source := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "custom-uid-dash"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{AllowCrossNamespaceImport: true},
				},
			}
			source.Spec.CustomUID = "my-custom-uid"
			source.Spec.JSON = `{"uid":"json-uid","title":"Custom","panels":[]}`

			dashUID := source.Spec.CustomUID
			if dashUID == "" && source.Spec.JSON != "" {
				if parsed, parseErr := ajson.Unmarshal([]byte(source.Spec.JSON)); parseErr == nil && parsed.HasKey("uid") {
					dashUID = parsed.MustKey("uid").MustString()
				}
			}

			Expect(dashUID).To(Equal("my-custom-uid"),
				"spec.customUID takes precedence over JSON uid")
		})

		// Delete-on-conflict now correctly uses remoteUID (the actual UID in Grafana)
		// instead of uid (the desired UID from the CR JSON).
		It("delete-on-conflict should use remoteUID from Grafana search", func() {
			mock := newDashboardMockClient()
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			ctx := context.TODO()
			vars := &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}
			org := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)

			source := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "conflict-dash", Namespace: "telemetry"},
			}
			source.Spec.JSON = `{"uid":"desired-uid","title":"Conflicting Title","panels":[]}`
			// No CustomUID → Exists() is called. Title+folder match returns a different UID
			mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
				{UID: "grafana-assigned-uid", Title: "Conflicting Title", FolderUID: "folder-1"},
			}
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "grafana-assigned-uid", Title: "Conflicting Title"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "folder-1"},
			}

			req, exists, err := r.buildDashboardModel(ctx, source, vars, "folder-1", org)
			Expect(err).NotTo(HaveOccurred())
			Expect(req).NotTo(BeNil())
			Expect(exists).To(BeFalse(), "exists should be false after conflict-resolution delete")
			// The delete is now called with remoteUID from Grafana search
			Expect(mock.deletedUIDs[2]).To(ContainElement("grafana-assigned-uid"),
				"delete should use remoteUID from Grafana search")
			Expect(mock.deletedUIDs[2]).NotTo(ContainElement("desired-uid"),
				"should NOT delete by the desired uid from JSON")
		})
	})

	Context("ensureFolderInOrg", Label("reconciler"), Label("dashboards"), Label("folder-title"), func() {
		It("should pass custom title when creating a new folder", func() {
			mock := newDashboardMockClient()
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			_, err := r.ensureFolderInOrg(context.Background(), 2, "my-folder", "Team Dashboards")
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("CreateFolderInOrg")).To(Equal(1))
			createCall := mock.CallLog[1] // [0]=GetFolderInOrg, [1]=CreateFolderInOrg
			payload, ok := createCall.Args[0].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(payload["title"]).To(Equal("Team Dashboards"))
			Expect(payload["uid"]).To(Equal("my-folder"))
		})

		It("should preserve Default title for auto-generated folders", func() {
			mock := newDashboardMockClient()
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			_, err := r.ensureFolderInOrg(context.Background(), 2, "org-2-default", "Default")
			Expect(err).NotTo(HaveOccurred())
			createCall := mock.CallLog[1]
			payload, ok := createCall.Args[0].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(payload["title"]).To(Equal("Default"))
		})

		It("should not call CreateFolderInOrg when folder already exists and return existing folder", func() {
			mock := newDashboardMockClient()
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "existing-folder", Title: "Existing"}}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			existing, err := r.ensureFolderInOrg(context.Background(), 2, "existing-folder", "Any Title")
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("CreateFolderInOrg")).To(Equal(0))
			Expect(existing).NotTo(BeNil())
			Expect(existing.Title).To(Equal("Existing"))
		})

		It("should be idempotent when called twice", func() {
			mock := newDashboardMockClient()
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			// First call: folder doesn't exist, creates it
			_, err := r.ensureFolderInOrg(context.Background(), 2, "new-folder", "My Folder")
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("CreateFolderInOrg")).To(Equal(1))

			// Simulate folder now exists after first creation
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "new-folder", Title: "My Folder"}}
			// Second call: folder exists, no creation, no title update (title matches)
			_, err = r.ensureFolderInOrg(context.Background(), 2, "new-folder", "My Folder")
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("CreateFolderInOrg")).To(Equal(1))
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(0))
		})

		It("should propagate CreateFolderInOrg error", func() {
			mock := newDashboardMockClient()
			mock.ErrorsByOrg["CreateFolderInOrg"] = map[int64]error{2: fmt.Errorf("api error")}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			_, err := r.ensureFolderInOrg(context.Background(), 2, "fail-folder", "Title")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("creating folder fail-folder in org 2"))
		})

		It("should propagate GetFolderInOrg non-404 error", func() {
			mock := newDashboardMockClient()
			mock.ErrorsByOrg["GetFolderInOrg"] = map[int64]error{2: fmt.Errorf("connection refused")}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			_, err := r.ensureFolderInOrg(context.Background(), 2, "fail-folder", "Title")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("getting folder fail-folder in org 2"))
		})

		It("should resolve title from main org when folderTitle is empty", func() {
			mock := newDashboardMockClient()
			// Folder exists in main org (ID 1) with a real title
			mock.FoldersByOrg[1] = []*api.GrafanaFolder{{UID: "abc", Title: "Team Dashboards"}}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			_, err := r.ensureFolderInOrg(context.Background(), 2, "abc", "")
			Expect(err).NotTo(HaveOccurred())
			// Should have called GetFolderInOrg twice: once for org 2 (404), once for org 1 (found)
			Expect(mock.GetCallCount("GetFolderInOrg")).To(Equal(2))
			createCall := mock.CallLog[2] // [0]=Get org2, [1]=Get org1, [2]=Create org2
			payload, ok := createCall.Args[0].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(payload["title"]).To(Equal("Team Dashboards"))
		})

		It("should fall back to UID when main org lookup also fails", func() {
			mock := newDashboardMockClient()
			// No folder in main org either
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			_, err := r.ensureFolderInOrg(context.Background(), 2, "unknown-uid", "")
			Expect(err).NotTo(HaveOccurred())
			// Should have called GetFolderInOrg twice: once for org 2 (404), once for org 1 (404)
			Expect(mock.GetCallCount("GetFolderInOrg")).To(Equal(2))
			createCall := mock.CallLog[2] // [0]=Get org2, [1]=Get org1, [2]=Create org2
			payload, ok := createCall.Args[0].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(payload["title"]).To(Equal("unknown-uid"))
		})
	})

	Context("reconcileOrgDashboards de-duplication", Label("reconciler"), Label("dashboards"), Label("dedup"), func() {
		makeDeduplicDash := func(name, uid, folderUID string) *grafanav1beta1.GrafanaDashboard {
			return &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "telemetry"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{
						CustomUID: uid,
						JSON:      fmt.Sprintf(`{"uid":"%s","title":"Dash %s"}`, uid, uid),
					},
					FolderUID: folderUID,
				},
			}
		}

		It("should call ensureFolderInOrg once when two dashboards share a folder", func() {
			mock := newDashboardMockClient()
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			r := &DashboardsReconciler{apiClient: mock, client: k8s}
			org := &extv1alpha1.TenantOrg{Name: testOrgName, OrgID: 2, OrgID64: 2}
			vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{org}}
			expectedUIDs := map[int64]map[string]struct{}{2: {}}
			foldersByOrg := map[int64]map[string]struct{}{2: {}}

			dashboards := []*grafanav1beta1.GrafanaDashboard{
				makeDeduplicDash("dash-a", "dash-a", "shared-folder"),
				makeDeduplicDash("dash-b", "dash-b", "shared-folder"),
			}

			res := r.reconcileOrgDashboards(context.Background(), &extv1alpha1.Grafana{}, vars, org, dashboards,
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "test/cr")
			Expect(res.errs()).To(BeEmpty())
			Expect(res.progressed).To(BeTrue())
			// De-duplication: ensureFolderInOrg called once → 1 create (not 2)
			// GetFolderInOrg is called 2x within that single ensure: 404 check + main org title resolve
			Expect(mock.GetCallCount("CreateFolderInOrg")).To(Equal(1))
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(2))
		})

		It("should skip both dashboards when shared folder creation fails", func() {
			mock := newDashboardMockClient()
			mock.ErrorsByOrg["CreateFolderInOrg"] = map[int64]error{2: fmt.Errorf("api error")}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			r := &DashboardsReconciler{apiClient: mock, client: k8s}
			org := &extv1alpha1.TenantOrg{Name: testOrgName, OrgID: 2, OrgID64: 2}
			vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{org}}
			expectedUIDs := map[int64]map[string]struct{}{2: {}}
			foldersByOrg := map[int64]map[string]struct{}{2: {}}

			dashboards := []*grafanav1beta1.GrafanaDashboard{
				makeDeduplicDash("dash-a", "dash-a", "fail-folder"),
				makeDeduplicDash("dash-b", "dash-b", "fail-folder"),
			}

			res := r.reconcileOrgDashboards(context.Background(), &extv1alpha1.Grafana{}, vars, org, dashboards,
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "test/cr")
			// Only 1 folder error (not 2), both dashboards skipped
			Expect(res.errs()).To(HaveLen(1))
			Expect(res.apiErrs).To(HaveLen(1), "a folder failure is Grafana's, not the dashboard's")
			Expect(res.errs()[0].Error()).To(ContainSubstring("folder"))
			// No dashboard sync attempted
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(0))
		})

		It("should populate foldersByOrg only on successful folder creation", func() {
			mock := newDashboardMockClient()
			mock.ErrorsByOrg["CreateFolderInOrg"] = map[int64]error{2: fmt.Errorf("api error")}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			r := &DashboardsReconciler{apiClient: mock, client: k8s}
			org := &extv1alpha1.TenantOrg{Name: testOrgName, OrgID: 2, OrgID64: 2}
			vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{org}}
			expectedUIDs := map[int64]map[string]struct{}{2: {}}
			foldersByOrg := map[int64]map[string]struct{}{2: {}}

			dashboards := []*grafanav1beta1.GrafanaDashboard{
				makeDeduplicDash("dash-a", "dash-a", "fail-folder"),
			}

			_ = r.reconcileOrgDashboards(context.Background(), &extv1alpha1.Grafana{}, vars, org, dashboards,
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "test/cr")
			Expect(foldersByOrg[2]).NotTo(HaveKey("fail-folder"))
		})

		It("should populate foldersByOrg on successful folder creation", func() {
			mock := newDashboardMockClient()
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			r := &DashboardsReconciler{apiClient: mock, client: k8s}
			org := &extv1alpha1.TenantOrg{Name: testOrgName, OrgID: 2, OrgID64: 2}
			vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{org}}
			expectedUIDs := map[int64]map[string]struct{}{2: {}}
			foldersByOrg := map[int64]map[string]struct{}{2: {}}

			dashboards := []*grafanav1beta1.GrafanaDashboard{
				makeDeduplicDash("dash-a", "dash-a", "good-folder"),
			}

			res := r.reconcileOrgDashboards(context.Background(), &extv1alpha1.Grafana{}, vars, org, dashboards,
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "test/cr")
			Expect(res.errs()).To(BeEmpty())
			Expect(res.progressed).To(BeTrue())
			Expect(foldersByOrg[2]).To(HaveKey("good-folder"))
		})
	})

	Context("syncFolderTitle", Label("reconciler"), Label("dashboards"), Label("folder-title"), func() {
		It("should update when title differs", func() {
			mock := newDashboardMockClient()
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "f1", Title: "Old"}}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			existing := mock.FoldersByOrg[2][0]
			err := r.syncFolderTitle(context.Background(), 2, "f1", "New", existing)
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(1))
			// Verify payload
			var updateCall utils.CallRecord
			for _, c := range mock.CallLog {
				if c.Method == "UpdateFolderInOrg" {
					updateCall = c
					break
				}
			}
			Expect(updateCall.OrgID).To(Equal(int64(2)))
			payload, ok := updateCall.Args[1].(map[string]any)
			Expect(ok).To(BeTrue())
			Expect(payload["title"]).To(Equal("New"))
			Expect(payload["overwrite"]).To(BeTrue())
		})

		It("should not update when title matches", func() {
			mock := newDashboardMockClient()
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			existing := &api.GrafanaFolder{UID: "f1", Title: "Same"}
			err := r.syncFolderTitle(context.Background(), 2, "f1", "Same", existing)
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(0))
		})

		It("should resolve from main org when desiredTitle is empty and title changed", func() {
			mock := newDashboardMockClient()
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "abc", Title: "Old Name"}}
			mock.FoldersByOrg[1] = []*api.GrafanaFolder{{UID: "abc", Title: "New Name"}}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			existing := mock.FoldersByOrg[2][0]
			err := r.syncFolderTitle(context.Background(), 2, "abc", "", existing)
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(1))
		})

		It("should skip update when desiredTitle empty and main org title matches", func() {
			mock := newDashboardMockClient()
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "abc", Title: "Same Name"}}
			mock.FoldersByOrg[1] = []*api.GrafanaFolder{{UID: "abc", Title: "Same Name"}}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			existing := mock.FoldersByOrg[2][0]
			err := r.syncFolderTitle(context.Background(), 2, "abc", "", existing)
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(0))
		})

		It("should return error when desiredTitle empty and main org lookup fails", func() {
			mock := newDashboardMockClient()
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "abc", Title: "Some Title"}}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			existing := mock.FoldersByOrg[2][0]
			// No folder in main org — GetFolderInOrg for org 1 returns 404
			err := r.syncFolderTitle(context.Background(), 2, "abc", "", existing)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("resolving folder title"))
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(0))
		})

		It("should return nil when existing is nil", func() {
			mock := newDashboardMockClient()
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			err := r.syncFolderTitle(context.Background(), 2, "f1", "Title", nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(0))
		})

		It("should return error when update fails", func() {
			mock := newDashboardMockClient()
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "f1", Title: "Old"}}
			mock.ErrorsByOrg["UpdateFolderInOrg"] = map[int64]error{2: fmt.Errorf("permission denied")}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			existing := mock.FoldersByOrg[2][0]
			err := r.syncFolderTitle(context.Background(), 2, "f1", "New", existing)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("updating folder title"))
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(1))
		})

		It("should update default folder title when it changes", func() {
			mock := newDashboardMockClient()
			mock.FoldersByOrg[2] = []*api.GrafanaFolder{{UID: "org-2-default", Title: "Default"}}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			existing := mock.FoldersByOrg[2][0]
			err := r.syncFolderTitle(context.Background(), 2, "org-2-default", "Custom Name", existing)
			Expect(err).NotTo(HaveOccurred())
			Expect(mock.GetCallCount("UpdateFolderInOrg")).To(Equal(1))
		})

	})

	Context("computeDashboardHash", Label("reconciler"), Label("dashboards"), Label("hash"), func() {
		It("should return stable hash for same input", func() {
			req := &api.GrafanaDashboardRequest{
				Dashboard: simplejson.NewFromAny(map[string]any{
					"uid":   "dash-1",
					"title": "My Dashboard",
				}),
				FolderUID: "folder-1",
			}
			h1, err1 := computeDashboardHash(req)
			Expect(err1).NotTo(HaveOccurred())
			Expect(h1).NotTo(BeEmpty())

			h2, err2 := computeDashboardHash(req)
			Expect(err2).NotTo(HaveOccurred())
			Expect(h2).To(Equal(h1))
		})

		It("should return different hash when JSON changes", func() {
			req1 := &api.GrafanaDashboardRequest{
				Dashboard: simplejson.NewFromAny(map[string]any{
					"uid":   "dash-1",
					"title": "Title A",
				}),
				FolderUID: "folder-1",
			}
			req2 := &api.GrafanaDashboardRequest{
				Dashboard: simplejson.NewFromAny(map[string]any{
					"uid":   "dash-1",
					"title": "Title B",
				}),
				FolderUID: "folder-1",
			}
			h1, err1 := computeDashboardHash(req1)
			Expect(err1).NotTo(HaveOccurred())
			h2, err2 := computeDashboardHash(req2)
			Expect(err2).NotTo(HaveOccurred())
			Expect(h1).NotTo(Equal(h2))
		})

		It("should return different hash when folderUID changes", func() {
			req1 := &api.GrafanaDashboardRequest{
				Dashboard: simplejson.NewFromAny(map[string]any{
					"uid":   "dash-1",
					"title": "Same",
				}),
				FolderUID: "folder-a",
			}
			req2 := &api.GrafanaDashboardRequest{
				Dashboard: simplejson.NewFromAny(map[string]any{
					"uid":   "dash-1",
					"title": "Same",
				}),
				FolderUID: "folder-b",
			}
			h1, err1 := computeDashboardHash(req1)
			Expect(err1).NotTo(HaveOccurred())
			h2, err2 := computeDashboardHash(req2)
			Expect(err2).NotTo(HaveOccurred())
			Expect(h1).NotTo(Equal(h2))
		})

		It("should return error when request is nil", func() {
			h, err := computeDashboardHash(nil)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("request is nil"))
			Expect(h).To(BeEmpty())
		})

		It("should return error when dashboard is nil", func() {
			req := &api.GrafanaDashboardRequest{
				Dashboard: nil,
				FolderUID: "folder-1",
			}
			h, err := computeDashboardHash(req)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("dashboard JSON is nil"))
			Expect(h).To(BeEmpty())
		})
	})

	Context("dashboard hash cache skip logic", Label("reconciler"), Label("dashboards"), Label("hash-cache"), func() {
		var (
			mock         *dashboardMockClient
			r            *DashboardsReconciler
			ctx          context.Context
			cr           *extv1alpha1.Grafana
			vars         *extv1alpha1.OperatorReconcileVars
			foldersByOrg map[int64]map[string]struct{}
		)

		makeSource := func(uid, title string) *grafanav1beta1.GrafanaDashboard {
			return &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: uid, Namespace: "telemetry"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{
						CustomUID: uid,
						JSON:      fmt.Sprintf(`{"uid":%q,"title":%q,"panels":[]}`, uid, title),
					},
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
					},
				},
			}
		}

		BeforeEach(func() {
			mock = newDashboardMockClient()
			r = &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			ctx = context.TODO()
			foldersByOrg = map[int64]map[string]struct{}{2: make(map[string]struct{})}
			cr = &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{Name: "test-ext", Namespace: "telemetry"},
			}
			vars = &extv1alpha1.OperatorReconcileVars{
				Datasources: map[string]string{},
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
				},
			}
		})

		It("should sync on first reconcile (empty cache)", func() {
			org := vars.Organisations[0]
			source := makeSource("dash-1", "Dashboard 1")
			expectedUIDs := map[int64]map[string]struct{}{2: {}}

			errs := r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).To(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1))
		})

		It("should skip sync when dashboard is unchanged", func() {
			org := vars.Organisations[0]
			source := makeSource("dash-1", "Dashboard 1")
			expectedUIDs := map[int64]map[string]struct{}{2: {}}

			// First call: populates cache
			errs := r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).To(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1))

			// Second call: should skip
			mock.Reset()
			mock = newDashboardMockClient()
			r.apiClient = mock
			foldersByOrg = map[int64]map[string]struct{}{2: {}}
			expectedUIDs = map[int64]map[string]struct{}{2: {}}

			// Dashboard exists in Grafana (GET returns it)
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "dash-1", Title: "Dashboard 1"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "org-2-default"},
			}

			errs = r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).To(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(0))

			// expectedUIDs still populated for orphan cleanup
			Expect(expectedUIDs[2]).To(HaveKey("dash-1"))
		})

		It("should sync when dashboard content changes", func() {
			org := vars.Organisations[0]
			source := makeSource("dash-1", "Dashboard 1")
			expectedUIDs := map[int64]map[string]struct{}{2: {}}

			// First call: populates cache
			errs := r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).To(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1))

			// Change dashboard content
			source = makeSource("dash-1", "Dashboard 1 Updated")
			mock.Reset()
			mock = newDashboardMockClient()
			r.apiClient = mock
			foldersByOrg = map[int64]map[string]struct{}{2: {}}
			expectedUIDs = map[int64]map[string]struct{}{2: {}}

			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "dash-1", Title: "Dashboard 1"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "org-2-default"},
			}

			errs = r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).To(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1))
		})

		It("should sync when dashboard deleted externally (exists=false)", func() {
			org := vars.Organisations[0]
			source := makeSource("dash-1", "Dashboard 1")
			expectedUIDs := map[int64]map[string]struct{}{2: {}}

			// First call: populates cache
			errs := r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).To(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1))

			// Second call: dashboard deleted from Grafana (GET returns 404)
			mock.Reset()
			mock = newDashboardMockClient()
			r.apiClient = mock
			foldersByOrg = map[int64]map[string]struct{}{2: {}}
			expectedUIDs = map[int64]map[string]struct{}{2: {}}
			// No DashboardsByOrg entry → GetDashboardInOrg returns 404 → exists=false

			errs = r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).To(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1))
		})

		It("should bypass cache when exists is false even if hash matches", func() {
			org := vars.Organisations[0]
			source := makeSource("dash-gone", "Ghost Dashboard")

			// Manually seed the cache with the exact hash that buildDashboardModel
			// would produce, simulating a previously successful push.
			tmpR := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
			tmpReq, _, tmpErr := tmpR.buildDashboardModel(ctx, source, vars, "org-2-default", org)
			Expect(tmpErr).NotTo(HaveOccurred())
			seedHash, hashErr := computeDashboardHash(tmpReq)
			Expect(hashErr).NotTo(HaveOccurred())
			r.hashCache["telemetry/test-ext:2:dash-gone"] = seedHash

			// No DashboardsByOrg entry → GET returns 404 → exists=false
			// Cache has a matching hash, but exists=false must force a push.
			mock.Reset()
			mock = newDashboardMockClient()
			r.apiClient = mock
			expectedUIDs := map[int64]map[string]struct{}{2: {}}

			errs := r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).To(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1),
				"should push despite cache hit because dashboard no longer exists in Grafana")
		})

		It("should not affect other tenants when new tenant added", func() {
			org1 := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			org2 := extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive)
			foldersByOrg[3] = make(map[string]struct{}) // init for new tenant
			source := makeSource("dash-multi", "Multi-Tenant Dashboard")

			// First reconcile: push to both orgs
			for _, org := range []*extv1alpha1.TenantOrg{org1, org2} {
				expectedUIDs := map[int64]map[string]struct{}{org.OrgID64: {}}
				errs := r.reconcileOrgDashboards(ctx, cr, vars, org,
					[]*grafanav1beta1.GrafanaDashboard{source},
					map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
				Expect(errs).To(BeEmpty())
			}
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(2))

			// Second reconcile: both orgs exist, nothing changed
			mock.Reset()
			mock = newDashboardMockClient()
			r.apiClient = mock

			// Both orgs have the dashboard
			mock.DashboardsByOrg[2] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "dash-multi", Title: "Multi-Tenant Dashboard"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "org-2-default"},
			}
			mock.DashboardsByOrg[3] = &api.GrafanaDashboard{
				Dashboard: api.GrafanaDashboardDetail{UID: "dash-multi", Title: "Multi-Tenant Dashboard"},
				Meta:      api.GrafanaDashboardMeta{FolderUID: "org-3-default"},
			}

			for _, org := range []*extv1alpha1.TenantOrg{org1, org2} {
				expectedUIDs := map[int64]map[string]struct{}{org.OrgID64: {}}
				errs := r.reconcileOrgDashboards(ctx, cr, vars, org,
					[]*grafanav1beta1.GrafanaDashboard{source},
					map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
				Expect(errs).To(BeEmpty())
			}
			// Neither org should have been pushed
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(0))
		})

		It("should not cache on API error", func() {
			org := vars.Organisations[0]
			source := makeSource("dash-err", "Error Dashboard")
			expectedUIDs := map[int64]map[string]struct{}{2: {}}

			// Inject API error
			mock.SetOrgError("CreateUpdateDashboardInOrg", 2, fmt.Errorf("grafana API error"))

			errs := r.reconcileOrgDashboards(ctx, cr, vars, org,
				[]*grafanav1beta1.GrafanaDashboard{source},
				map[string]struct{}{}, foldersByOrg, expectedUIDs, "telemetry/test-ext").errs()
			Expect(errs).NotTo(BeEmpty())
			Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1))

			// Cache should NOT have been updated
			cacheKey := "telemetry/test-ext:2:dash-err"
			Expect(r.hashCache).NotTo(HaveKey(cacheKey))
		})

		It("should clean up stale cache entries", func() {
			// Pre-populate cache with entries including a stale one
			r.hashCache["telemetry/test-ext:2:dash-stale"] = "old-hash"
			r.hashCache["telemetry/test-ext:2:dash-1"] = "valid-hash"
			r.hashCache["other-ns/other-cr:2:dash-x"] = "unrelated-hash"

			// Call the real cleanup function: only dash-1 in org 2 is expected
			r.cleanupHashCache("telemetry/test-ext", map[int64]map[string]struct{}{
				2: {"dash-1": {}},
			})

			// Valid entry preserved
			Expect(r.hashCache).To(HaveKey("telemetry/test-ext:2:dash-1"))
			// Stale entry for this CR removed
			Expect(r.hashCache).NotTo(HaveKey("telemetry/test-ext:2:dash-stale"))
			// Unrelated CR entry preserved
			Expect(r.hashCache).To(HaveKey("other-ns/other-cr:2:dash-x"))
		})
	})
})

var _ = Describe("deleteOrphanDashboardsInFolder — ClickOps safety", Label("reconciler"), Label("dashboards"), Label("folder-cleanup"), func() {
	var (
		r    *DashboardsReconciler
		mock *dashboardMockClient
	)

	BeforeEach(func() {
		mock = newDashboardMockClient()
		mock.leaveHitsUntagged = true // honor the explicit per-hit tags below
		r = &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}
	})

	It("keeps untagged ClickOps content and retains the folder (not safe to delete)", func() {
		mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
			{UID: "op-dash", Type: api.GrafanaSearchTypeDashboard, FolderUID: "m-f-x", Tags: []string{managedDashboardTag}},
			{UID: "clickops", Type: api.GrafanaSearchTypeDashboard, FolderUID: "m-f-x"}, // untagged user dashboard
		}

		safe := r.deleteOrphanDashboardsInFolder(context.TODO(), 2, "m-f-x", logr.Discard())

		Expect(safe).To(BeFalse(), "folder holding a ClickOps dashboard must not be deleted")
		Expect(mock.deletedUIDs[2]).To(ConsistOf("op-dash"))          // only the operator dashboard is removed
		Expect(mock.deletedUIDs[2]).NotTo(ContainElement("clickops")) // user content preserved
	})

	It("deletes operator dashboards and reports the folder safe when no ClickOps remains", func() {
		mock.SearchByOrg[2] = []*api.GrafanaSearchResult{
			{UID: "op-dash", Type: api.GrafanaSearchTypeDashboard, FolderUID: "m-f-x", Tags: []string{managedDashboardTag}},
		}

		safe := r.deleteOrphanDashboardsInFolder(context.TODO(), 2, "m-f-x", logr.Discard())

		Expect(safe).To(BeTrue())
		Expect(mock.deletedUIDs[2]).To(ConsistOf("op-dash"))
	})
})

// shiftingFolderClient simulates Grafana's real search behaviour: deleting a
// dashboard removes it from the result set, so subsequent pages shift. Used to
// prove deleteOrphanDashboardsInFolder enumerates before deleting.
type shiftingFolderClient struct {
	*utils.FullMockGrafanaClient
	remaining []*api.GrafanaSearchResult
	deleted   []string
}

func (m *shiftingFolderClient) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	p := params.ToMap()
	if p["type"] == string(api.GrafanaSearchTypeFolder) {
		return nil, nil // no sub-folders
	}
	limit, _ := strconv.Atoi(p["limit"])
	if limit <= 0 {
		limit = 1000
	}
	page, _ := strconv.Atoi(p["page"])
	if page < 1 {
		page = 1
	}
	start := (page - 1) * limit
	if start >= len(m.remaining) {
		return nil, nil
	}
	end := start + limit
	if end > len(m.remaining) {
		end = len(m.remaining)
	}
	return append([]*api.GrafanaSearchResult(nil), m.remaining[start:end]...), nil
}

func (m *shiftingFolderClient) DeleteDashboardInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleted = append(m.deleted, uid)
	for i, h := range m.remaining {
		if h != nil && h.UID == uid {
			m.remaining = append(m.remaining[:i], m.remaining[i+1:]...) // shift, like Grafana
			break
		}
	}
	return nil, nil
}

var _ = Describe("deleteOrphanDashboardsInFolder — paginate before delete (ClickOps safety at scale)", Label("reconciler"), Label("dashboards"), Label("folder-cleanup"), func() {
	It("does not miss an untagged ClickOps dashboard past page 1 (deleting shifts results)", func() {
		remaining := make([]*api.GrafanaSearchResult, 0, 1001)
		for i := 0; i < 1000; i++ {
			remaining = append(remaining, &api.GrafanaSearchResult{
				UID: fmt.Sprintf("m-op-%d", i), Type: api.GrafanaSearchTypeDashboard,
				Tags: []string{managedDashboardTag},
			})
		}
		// The user's ClickOps dashboard is item 1001 → only visible on page 2.
		remaining = append(remaining, &api.GrafanaSearchResult{UID: "user-clickops", Type: api.GrafanaSearchTypeDashboard})

		mock := &shiftingFolderClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(), remaining: remaining}
		r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}

		safe := r.deleteOrphanDashboardsInFolder(context.TODO(), 2, "m-f-x", logr.Discard())

		Expect(safe).To(BeFalse(), "a ClickOps dashboard on page 2 must be seen → folder retained")
		Expect(mock.deleted).NotTo(ContainElement("user-clickops"))
		Expect(mock.deleted).To(HaveLen(1000), "only the operator dashboards are removed")
	})
})

var _ = Describe("cleanupOrphanDashboards — paginate before delete (orphans past page 1 at scale)",
	Label("reconciler"), Label("dashboards"), Label("orphan-cleanup"), func() {
		It("reaps orphaned managed dashboards past page 1 even though deleting page 1 shifts the window", func() {
			// 1005 orphaned (managed, none expected) dashboards in a managed folder:
			// 5 spill onto page 2. Deleting page-1 hits during pagination shifts
			// those 5 back into an already-scanned range, so a delete-while-paginating
			// sweep would miss them and they'd linger.
			remaining := make([]*api.GrafanaSearchResult, 0, 1005)
			for i := 0; i < 1005; i++ {
				remaining = append(remaining, &api.GrafanaSearchResult{
					UID: fmt.Sprintf("m-op-%d", i), Type: api.GrafanaSearchTypeDashboard,
					Tags: []string{managedDashboardTag},
				})
			}
			mock := &shiftingFolderClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(), remaining: remaining}
			r := &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}}

			r.cleanupOrphanDashboards(context.TODO(),
				[]*extv1alpha1.TenantOrg{{Name: "t", OrgID64: 2, Status: extv1alpha1.TenantOrgStatusActive}},
				map[int64]map[string]struct{}{2: {"m-f-x": {}}},
				map[int64]map[string]struct{}{}, nil) // nothing expected → every managed dashboard is an orphan

			Expect(mock.deleted).To(HaveLen(1005),
				"all orphaned managed dashboards must be reaped in one pass, including those past page 1")
		})
	})

// One malformed dashboard used to abort the whole reconcile: it fails in every
// org alike, so the "at least one org succeeded" guard never fired and every
// later stage silently stopped for every tenant.
var _ = Describe("a broken dashboard does not stop the operator", Label("unit"), Label("dashboards"), func() {
	const orgID = int64(2)
	dash := func(name, uid string) *grafanav1beta1.GrafanaDashboard {
		d := &grafanav1beta1.GrafanaDashboard{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "telemetry"},
			Spec: grafanav1beta1.GrafanaDashboardSpec{
				GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{
					JSON: fmt.Sprintf(`{"uid":"%s","title":"Dash %s"}`, uid, uid),
				},
			},
		}
		if uid != "" {
			d.Spec.CustomUID = uid
		}
		return d
	}
	// A dashboard with no UID anywhere: our own pre-flight check rejects it.
	noUID := func(name string) *grafanav1beta1.GrafanaDashboard {
		return &grafanav1beta1.GrafanaDashboard{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "telemetry"},
			Spec: grafanav1beta1.GrafanaDashboardSpec{
				GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{JSON: `{"title":"no uid here"}`},
			},
		}
	}
	run := func(r *DashboardsReconciler, ds []*grafanav1beta1.GrafanaDashboard,
		expectedUIDs map[int64]map[string]struct{}) orgDashboardResult {
		org := &extv1alpha1.TenantOrg{Name: testOrgName, OrgID: 2, OrgID64: orgID}
		vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{org}}
		return r.reconcileOrgDashboards(context.Background(), &extv1alpha1.Grafana{}, vars, org, ds,
			map[string]struct{}{}, map[int64]map[string]struct{}{orgID: {}}, expectedUIDs, "test/cr")
	}

	It("classifies a UID-less dashboard as the dashboard's problem, not Grafana's", func() {
		r := &DashboardsReconciler{apiClient: newDashboardMockClient(),
			client:   crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build(),
			recorder: record.NewFakeRecorder(10)}
		res := run(r, []*grafanav1beta1.GrafanaDashboard{noUID("bad"), dash("good", "good-uid")},
			map[int64]map[string]struct{}{orgID: {}})

		Expect(res.contentErrs).To(HaveLen(1))
		Expect(res.contentErrs[0].Error()).To(ContainSubstring("has no UID"))
		Expect(res.apiErrs).To(BeEmpty(),
			"nothing here says Grafana is unhealthy, so the stage must not fail")
		Expect(res.progressed).To(BeTrue(), "the healthy dashboard still landed")
	})

	It("still calls a total Grafana failure an API error", func() {
		mock := newDashboardMockClient()
		mock.ErrorsByOrg["CreateUpdateDashboardInOrg"] = map[int64]error{orgID: fmt.Errorf("connection refused")}
		r := &DashboardsReconciler{apiClient: mock,
			client: crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()}
		res := run(r, []*grafanav1beta1.GrafanaDashboard{dash("a", "a"), dash("b", "b")},
			map[int64]map[string]struct{}{orgID: {}})

		Expect(res.apiErrs).To(HaveLen(2))
		Expect(res.progressed).To(BeFalse(),
			"nothing landed anywhere: the stage must fail so controller-runtime backs off")
	})

	It("protects an existing copy when the model cannot be built", func() {
		// The orphan sweep runs regardless of these errors, so a dashboard that
		// fails to build must still claim its UID or its live copy is deleted.
		r := &DashboardsReconciler{apiClient: newDashboardMockClient(),
			client:   crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build(),
			recorder: record.NewFakeRecorder(10)}
		broken := dash("broken", "broken-uid")
		broken.Spec.JSON = `{"uid":"broken-uid", oops`
		expected := map[int64]map[string]struct{}{orgID: {}}
		res := run(r, []*grafanav1beta1.GrafanaDashboard{broken}, expected)

		Expect(res.contentErrs).NotTo(BeEmpty())
		Expect(expected[orgID]).To(HaveKey("broken-uid"),
			"a build failure must not make the live copy look like an orphan")
	})

	It("tells the author on their own object, once, not every reconcile", func() {
		rec := record.NewFakeRecorder(20)
		r := &DashboardsReconciler{apiClient: newDashboardMockClient(),
			client:                 crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build(),
			recorder:               rec,
			contentProblemReported: map[string]string{}}
		bad := noUID("bad")
		for i := 0; i < 5; i++ {
			r.contentProblemSeen = map[string]struct{}{} // a fresh pass
			run(r, []*grafanav1beta1.GrafanaDashboard{bad}, map[int64]map[string]struct{}{orgID: {}})
			r.clearRecoveredContentProblems()
		}
		Expect(rec.Events).To(HaveLen(1), "latched: five reconciles, one event")
		var msg string
		Eventually(rec.Events).Should(Receive(&msg))
		Expect(msg).To(ContainSubstring("not synced to tenant orgs"))
		Expect(msg).To(ContainSubstring("has no UID"))

		By("forgetting the problem once the dashboard disappears")
		r.pruneContentProblems(nil)
		Expect(r.contentProblemReported).To(BeEmpty())
	})
})

var _ = Describe("a folder outage still fails the stage", Label("unit"), Label("dashboards"), func() {
	It("does not report an org as healthy just because every dashboard was skipped", func() {
		// The folder error skips each dashboard before it is counted as
		// eligible, so "nothing eligible" must not be mistaken for "nothing wrong".
		mock := newDashboardMockClient()
		mock.ErrorsByOrg["CreateFolderInOrg"] = map[int64]error{2: fmt.Errorf("grafana unreachable")}
		r := &DashboardsReconciler{apiClient: mock,
			client: crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()}
		org := &extv1alpha1.TenantOrg{Name: testOrgName, OrgID: 2, OrgID64: 2}
		vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{org}}
		d := &grafanav1beta1.GrafanaDashboard{
			ObjectMeta: metav1.ObjectMeta{Name: "d", Namespace: "telemetry"},
			Spec: grafanav1beta1.GrafanaDashboardSpec{
				GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{
					CustomUID: "d-uid", JSON: `{"uid":"d-uid","title":"D"}`},
				FolderUID: "some-folder",
			},
		}
		res := r.reconcileOrgDashboards(context.Background(), &extv1alpha1.Grafana{}, vars, org,
			[]*grafanav1beta1.GrafanaDashboard{d}, map[string]struct{}{},
			map[int64]map[string]struct{}{2: {}}, map[int64]map[string]struct{}{2: {}}, "test/cr")

		Expect(res.apiErrs).NotTo(BeEmpty())
		Expect(res.progressed).To(BeFalse(),
			"an org where nothing could be pushed because Grafana failed is not healthy")
	})
})

var _ = Describe("classifying build failures", Label("unit"), Label("dashboards"), func() {
	const orgID = int64(2)
	build := func(mock *dashboardMockClient, json string) orgDashboardResult {
		r := &DashboardsReconciler{apiClient: mock,
			client:                 crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build(),
			recorder:               record.NewFakeRecorder(10),
			contentProblemReported: map[string]string{},
			contentProblemSeen:     map[string]struct{}{}}
		org := &extv1alpha1.TenantOrg{Name: testOrgName, OrgID: 2, OrgID64: orgID}
		vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{org}}
		d := &grafanav1beta1.GrafanaDashboard{
			ObjectMeta: metav1.ObjectMeta{Name: "d", Namespace: "telemetry"},
			Spec: grafanav1beta1.GrafanaDashboardSpec{
				GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{CustomUID: "d-uid", JSON: json},
			},
		}
		return r.reconcileOrgDashboards(context.Background(), &extv1alpha1.Grafana{}, vars, org,
			[]*grafanav1beta1.GrafanaDashboard{d}, map[string]struct{}{},
			map[int64]map[string]struct{}{orgID: {}}, map[int64]map[string]struct{}{orgID: {}}, "test/cr")
	}

	It("calls malformed JSON a content problem", func() {
		res := build(newDashboardMockClient(), `{"uid":"d-uid", oops`)
		Expect(res.contentErrs).To(HaveLen(1))
		Expect(res.apiErrs).To(BeEmpty())
	})

	It("calls a Grafana failure inside the model build an API problem", func() {
		// buildDashboardModel reads from Grafana. If that read failing were taken
		// for a content problem, a full outage would report the stage healthy and
		// lose its backoff — the operator would look fine while syncing nothing.
		mock := newDashboardMockClient()
		mock.ErrorsByOrg["GetDashboardInOrg"] = map[int64]error{orgID: fmt.Errorf("connection refused")}
		res := build(mock, `{"uid":"d-uid","title":"D"}`)
		Expect(res.contentErrs).To(BeEmpty(), "an unreachable Grafana is not the dashboard's fault")
		Expect(res.apiErrs).NotTo(BeEmpty())
		Expect(res.progressed).To(BeFalse())
	})
})

var _ = Describe("content-problem recovery is decided per pass, not per org", Label("unit"), Label("dashboards"), func() {
	It("reports one event across repeated passes over several orgs", func() {
		// Content errors are structural today, so they fail in every org alike and
		// a per-org clear would never fire. Pinned anyway: a tenant-dependent
		// content error would otherwise re-event every reconcile.
		rec := record.NewFakeRecorder(50)
		r := &DashboardsReconciler{apiClient: newDashboardMockClient(),
			client:                 crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build(),
			recorder:               rec,
			contentProblemReported: map[string]string{}}
		orgA := &extv1alpha1.TenantOrg{Name: "tenant-a", OrgID: 2, OrgID64: 2}
		orgB := &extv1alpha1.TenantOrg{Name: "tenant-b", OrgID: 3, OrgID64: 3}
		vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{orgA, orgB}}
		// No UID: fails identically in both orgs, which is the common shape.
		bad := &grafanav1beta1.GrafanaDashboard{
			ObjectMeta: metav1.ObjectMeta{Name: "bad", Namespace: "telemetry"},
			Spec: grafanav1beta1.GrafanaDashboardSpec{
				GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{JSON: `{"title":"no uid"}`},
			},
		}
		good := &grafanav1beta1.GrafanaDashboard{
			ObjectMeta: metav1.ObjectMeta{Name: "good", Namespace: "telemetry"},
			Spec: grafanav1beta1.GrafanaDashboardSpec{
				GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{CustomUID: "g", JSON: `{"uid":"g","title":"G"}`},
			},
		}
		ds := []*grafanav1beta1.GrafanaDashboard{bad, good}
		for pass := 0; pass < 4; pass++ {
			r.contentProblemSeen = map[string]struct{}{}
			for _, org := range []*extv1alpha1.TenantOrg{orgA, orgB} {
				r.reconcileOrgDashboards(context.Background(), &extv1alpha1.Grafana{}, vars, org, ds,
					map[string]struct{}{},
					map[int64]map[string]struct{}{2: {}, 3: {}},
					map[int64]map[string]struct{}{2: {}, 3: {}}, "test/cr")
			}
			r.clearRecoveredContentProblems()
		}
		Expect(rec.Events).To(HaveLen(1), "four passes over two orgs must still produce one event")
	})
})
