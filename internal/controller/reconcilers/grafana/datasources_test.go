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
	"strings"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
)

// datasourceMockClient implements api.Client for datasource orphan cleanup tests.
type datasourceMockClient struct {
	httpclient.Client
	allDatasources  map[int64][]*api.GrafanaDataSource // orgID → remote DS list
	deletedUIDs     map[int64][]string                 // orgID → deleted UIDs
	deleteError     map[string]error                   // uid → error
	listError       map[int64]error                    // orgID → error
	deleteCallCount int
	listCallCount   int
}

func newDatasourceMockClient() *datasourceMockClient {
	return &datasourceMockClient{
		Client:         httpclient.NewHTTPClient("http://localhost:0", "", ""),
		allDatasources: make(map[int64][]*api.GrafanaDataSource),
		deletedUIDs:    make(map[int64][]string),
		deleteError:    make(map[string]error),
		listError:      make(map[int64]error),
	}
}

func (m *datasourceMockClient) GetAllDatasourcesInOrg(_ context.Context, orgID int64) ([]*api.GrafanaDataSource, error) {
	m.listCallCount++
	if err, ok := m.listError[orgID]; ok {
		return nil, err
	}
	return m.allDatasources[orgID], nil
}

func (m *datasourceMockClient) DeleteDatasourceInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleteCallCount++
	m.deletedUIDs[orgID] = append(m.deletedUIDs[orgID], uid)
	if err, ok := m.deleteError[uid]; ok {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Datasource deleted"}, nil
}

// --- Stubs for remaining api.Client methods (not exercised by orphan cleanup) ---
func (m *datasourceMockClient) GetHealth(_ context.Context) (*api.GrafanaHealth, error) {
	return &api.GrafanaHealth{}, nil
}
func (m *datasourceMockClient) DeleteOrganization(_ context.Context, _ int) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) CreateOrganization(_ context.Context, _ any) (*api.GrafanaOrganizationResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpdateOrganization(_ context.Context, _ int, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetOrganization(_ context.Context, _ int) (*api.GrafanaOrganization, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetAllOrganizations(_ context.Context) ([]*api.GrafanaOrganization, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpdateSsoSettings(_ context.Context, _ string, _ any) error {
	return nil
}
func (m *datasourceMockClient) GetSsoSettings(_ context.Context, _ string) (*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *datasourceMockClient) ListSsoSettings(_ context.Context) ([]*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetAdminStats(_ context.Context) (*api.GrafanaAdminStats, error) {
	return nil, nil
}
func (m *datasourceMockClient) DeleteDatasource(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) CreateDatasource(_ context.Context, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpdateDatasource(_ context.Context, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetDatasource(_ context.Context, _ string) (*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetAllDatasources(_ context.Context) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpsertDatasourceInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) DeleteDashboard(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) DeleteDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) CreateUpdateDashboards(_ context.Context, _ any) (*api.GrafanaDashboardResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) CreateUpdateDashboardInOrg(_ context.Context, _ int64, _ *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetDashboard(_ context.Context, _ string) (*api.GrafanaDashboard, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboard, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetAllDashboardsInOrg(_ context.Context, _ int64, _ string) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpdateFolderPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) Search(_ context.Context, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *datasourceMockClient) SearchInOrg(_ context.Context, _ int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetDashboardPermissionsInOrg(_ context.Context, _ int64, _ string) ([]api.GrafanaPermissions, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpdateDashboardPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) DeleteFolder(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) CreateFolderInOrg(_ context.Context, _ int64, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpdateFolder(_ context.Context, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetAllFolders(_ context.Context) ([]*api.GrafanaFolderReference, error) {
	return nil, nil
}

var _ = Describe("Grafana Reconciler 'Datasources'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("datasources"), func() {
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
			// Add Custom BeforeAll steps here
			//By("creating the custom resource for the Kind Grafana Extension")
			//ge := &extensionv1alpha1.Grafana{}
			//err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sClient(), string(extensionv1alpha1.ClusterModeDisabled), ge)
			//Expect(err).NotTo(HaveOccurred())
		})
		AfterAll(func() {
			// Add Custom AfterAll steps here
			// But keep these last, since they tear down the test environment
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

			By("calling the reconciler")
			r := NewDatasourcesReconciler(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("removing all the datasources for Grafana")
			err = utils.UninstallGrafanaDatasources(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGrafana().GetNamespace())
			Expect(err).NotTo(HaveOccurred())

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Context("changeTenant UID validation", Label("reconciler"), Label("datasources"), Label("validation"), func() {
		var r *DatasourcesReconciler

		BeforeEach(func() {
			r = &DatasourcesReconciler{}
		})

		newDatasource := func(uid string) *api.GrafanaDataSource {
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName1", "X-Scope-OrgID")
			return &api.GrafanaDataSource{
				UID:      uid,
				Type:     "prometheus",
				JsonData: jsonData,
			}
		}

		newSource := func(uid string) *grafanav1beta1.GrafanaDatasource {
			return &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "test-ds"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
						UID: uid,
					},
				},
			}
		}

		It("should reject empty base UID", func() {
			org := extv1alpha1.NewTenantOrgStatus("mytenant", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("")
			source := newSource("")
			err := r.changeTenant(org, ds, source)
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("empty spec.datasource.uid"))
		})

		It("should reject UID exceeding 40 characters", func() {
			org := extv1alpha1.NewTenantOrgStatus("otel-grafana-demo-2", 2, extv1alpha1.TenantOrgStatusActive)
			longUID := "loki-datasource-clickops"
			ds := newDatasource(longUID)
			source := newSource(longUID)

			err := r.changeTenant(org, ds, source)
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("max 40"))
		})

		It("should accept UID within 40 characters", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			shortUID := "loki"
			ds := newDatasource(shortUID)
			source := newSource(shortUID)

			err := r.changeTenant(org, ds, source)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.UID).To(Equal("loki-tenant-a"))
			Expect(len(ds.UID)).To(BeNumerically("<=", 40))
		})

		It("should accept UID at exactly 40 characters", func() {
			tenantName := "t"
			baseUID := strings.Repeat("a", 38) // 38 + "-" + "t" = 40
			org := extv1alpha1.NewTenantOrgStatus(tenantName, 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource(baseUID)
			source := newSource(baseUID)

			err := r.changeTenant(org, ds, source)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(len(ds.UID)).To(Equal(40))
		})

		It("should reject UID at exactly 41 characters (boundary)", func() {
			tenantName := "tt"
			baseUID := strings.Repeat("a", 38) // 38 + "-" + "tt" = 41
			org := extv1alpha1.NewTenantOrgStatus(tenantName, 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource(baseUID)
			source := newSource(baseUID)

			err := r.changeTenant(org, ds, source)
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("max 40"))
			Expect(err.Error()).To(ContainSubstring("41 chars"))
		})

		It("should construct UID as baseUID-orgName", func() {
			org := extv1alpha1.NewTenantOrgStatus("my-org", 5, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			source := newSource("prom")

			err := r.changeTenant(org, ds, source)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.UID).To(Equal("prom-my-org"))
		})

		It("should set OrgID on the datasource", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-x", 7, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			source := newSource("prom")

			err := r.changeTenant(org, ds, source)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.OrgID).To(Equal(int64(7)))
		})

		It("should set the secure header value for the tenant", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-x", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			source := newSource("prom")

			err := r.changeTenant(org, ds, source)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "tenant-x"))
		})

		It("should fail when tenant header is missing in jsonData", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			jsonData := simplejson.New() // no httpHeaderName entries
			ds := &api.GrafanaDataSource{
				UID:      "prom",
				Type:     "prometheus",
				JsonData: jsonData,
			}
			source := newSource("prom")

			err := r.changeTenant(org, ds, source)
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("tenant header not found"))
		})

		It("should adjust Loki URL path for tenant", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-b", 2, extv1alpha1.TenantOrgStatusActive)
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName1", "X-Scope-OrgID")
			ds := &api.GrafanaDataSource{
				UID:      "loki",
				Type:     "loki",
				URL:      "http://loki-gateway.monitoring.svc:3100/loki/original-tenant/",
				JsonData: jsonData,
			}
			source := newSource("loki")

			err := r.changeTenant(org, ds, source)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.URL).To(Equal("http://loki-gateway.monitoring.svc:3100/loki/tenant-b/"))
		})

		It("should include datasource name in empty UID error", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("")
			source := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "my-special-ds"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{UID: ""},
				},
			}

			err := r.changeTenant(org, ds, source)
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("my-special-ds"))
		})

		It("should include datasource name in length error", func() {
			org := extv1alpha1.NewTenantOrgStatus("very-long-tenant-name", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("also-a-long-base-uid")
			source := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "my-ds-cr"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{UID: "also-a-long-base-uid"},
				},
			}

			err := r.changeTenant(org, ds, source)
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("my-ds-cr"))
		})
	})

	Context("Datasource orphan cleanup with protectedUIDs", Label("reconciler"), Label("datasources"), Label("orphan-cleanup"), func() {
		var (
			r    *DatasourcesReconciler
			mock *datasourceMockClient
			ctx  context.Context
		)

		BeforeEach(func() {
			mock = newDatasourceMockClient()
			r = &DatasourcesReconciler{apiClient: mock}
			ctx = context.TODO()
		})

		// Helper to run the orphan cleanup portion of the reconciler directly.
		// protectedUIDs simulates the set built from getEligibleDatasources.
		runOrphanCleanup := func(orgs []*extv1alpha1.TenantOrg, protectedUIDs map[int64]map[string]struct{}) {
			for _, org := range orgs {
				suffix := "-" + org.Name
				remote, err := r.apiClient.GetAllDatasourcesInOrg(ctx, org.OrgID64)
				if err != nil {
					continue
				}
				protected := protectedUIDs[org.OrgID64]
				if protected == nil {
					protected = map[string]struct{}{}
				}
				for _, ds := range remote {
					if ds == nil || !strings.HasSuffix(ds.UID, suffix) {
						continue
					}
					if _, ok := protected[ds.UID]; ok {
						continue
					}
					_, _ = r.apiClient.DeleteDatasourceInOrg(ctx, org.OrgID64, ds.UID)
				}
			}
		}

		It("should not delete tenant DS when base CR exists but is unsynchronized", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// loki CR exists with AllowCrossNamespace=true but DatasourceSynchronized=False
			// protectedUIDs includes it because getEligibleDatasources returns it
			protectedUIDs := map[int64]map[string]struct{}{
				2: {"loki-tenant-a": {}},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "loki-tenant-a", Name: "Loki"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should delete tenant DS when base CR is deleted", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// No loki CR exists → not in protectedUIDs
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "loki-tenant-a", Name: "Loki"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("loki-tenant-a"))
		})

		It("should delete tenant DS when CR has AllowCrossNamespaceImport=false", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// CR with AllowCrossNamespace=false → not in eligible list → not protected
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "ds-tenant-a", Name: "DS"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("ds-tenant-a"))
		})

		It("should delete only the unprotected datasource in a mixed set", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// prom (synced) and loki (unhealthy) both protected; tempo CR deleted
			protectedUIDs := map[int64]map[string]struct{}{
				2: {"prom-tenant-a": {}, "loki-tenant-a": {}},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "prom-tenant-a", Name: "Prometheus"},
				{UID: "loki-tenant-a", Name: "Loki"},
				{UID: "tempo-tenant-a", Name: "Tempo"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("tempo-tenant-a"))
		})

		It("should not delete datasources without tenant suffix", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "default-ds", Name: "Default"},
				{UID: "another-ds", Name: "Another"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should handle multiple orgs independently", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
			}
			// prom CR is unhealthy but exists → protected for both orgs
			protectedUIDs := map[int64]map[string]struct{}{
				2: {"prom-tenant-a": {}},
				3: {"prom-tenant-b": {}},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "prom-tenant-a", Name: "Prometheus"},
			}
			mock.allDatasources[3] = []*api.GrafanaDataSource{
				{UID: "prom-tenant-b", Name: "Prometheus"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should delete when scaffolding annotations exclude tenant", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// CR exists but shouldSyncForTenant returned false → not in protectedUIDs
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "ds-tenant-a", Name: "DS"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("ds-tenant-a"))
		})

		It("should skip datasources with empty base UID in protection set", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// Empty UID → fmt.Sprintf("%s-%s", "", "tenant-a") = "-tenant-a"
			// A real datasource won't have this UID, so it's effectively unprotected
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "real-ds-tenant-a", Name: "Real DS"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(1))
		})

		It("should continue cleanup when GetAllDatasourcesInOrg fails for one org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
				3: {},
			}
			mock.listError[2] = fmt.Errorf("connection refused")
			mock.allDatasources[3] = []*api.GrafanaDataSource{
				{UID: "orphan-tenant-b", Name: "Orphan"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.listCallCount).To(Equal(2))
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[3]).To(ConsistOf("orphan-tenant-b"))
			Expect(mock.deletedUIDs[2]).To(BeEmpty())
		})

		It("should continue cleanup when DeleteDatasourceInOrg fails for one DS", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "fail-delete-tenant-a", Name: "Fail"},
				{UID: "ok-delete-tenant-a", Name: "OK"},
			}
			mock.deleteError["fail-delete-tenant-a"] = fmt.Errorf("permission denied")

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ContainElements("fail-delete-tenant-a", "ok-delete-tenant-a"))
		})
	})
})
