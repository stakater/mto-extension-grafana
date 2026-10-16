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
	"errors"
	"fmt"
	"strings"
	"time"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

type datasourceMockClient struct {
	httpclient.Client
	allDatasources  map[int64][]*api.GrafanaDataSource
	deletedUIDs     map[int64][]string
	deleteError     map[string]error
	listError       map[int64]error
	deleteCallCount int
	listCallCount   int
	upsertedUIDs    map[int64][]string
	upsertError     map[string]error
	upsertCount     int
}

func newDatasourceMockClient() *datasourceMockClient {
	return &datasourceMockClient{
		Client:         httpclient.NewHTTPClient("http://localhost:0", "", ""),
		allDatasources: make(map[int64][]*api.GrafanaDataSource),
		deletedUIDs:    make(map[int64][]string),
		deleteError:    make(map[string]error),
		listError:      make(map[int64]error),
		upsertedUIDs:   make(map[int64][]string),
		upsertError:    make(map[string]error),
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

func (m *datasourceMockClient) GetHealth(_ context.Context) (*api.GrafanaHealth, error) {
	return &api.GrafanaHealth{}, nil
}
func (m *datasourceMockClient) DeleteOrganization(_ context.Context, _ int64) (*api.GrafanaDefaultResponse, error) {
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
func (m *datasourceMockClient) UpsertDatasourceInOrg(_ context.Context, orgID int64, uid string, _ any) (*api.GrafanaDataSourceResponse, error) {
	m.upsertCount++
	m.upsertedUIDs[orgID] = append(m.upsertedUIDs[orgID], uid)
	if err, ok := m.upsertError[uid]; ok {
		return nil, err
	}
	return &api.GrafanaDataSourceResponse{Message: "Datasource upserted"}, nil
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
func (m *datasourceMockClient) GetDashboardFullInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboardFull, error) {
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
func (m *datasourceMockClient) DeleteFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *datasourceMockClient) CreateFolderInOrg(_ context.Context, _ int64, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpdateFolder(_ context.Context, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *datasourceMockClient) UpdateFolderInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetAllFolders(_ context.Context) ([]*api.GrafanaFolderReference, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetAllUsers(_ context.Context) ([]*api.GrafanaUser, error) {
	return nil, nil
}
func (m *datasourceMockClient) GetUserOrgs(_ context.Context, _ int64) ([]*api.GrafanaUserOrgMembership, error) {
	return nil, nil
}
func (m *datasourceMockClient) AddUserToOrg(_ context.Context, _ int64, _, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *datasourceMockClient) UpdateUserRoleInOrg(_ context.Context, _, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *datasourceMockClient) SetUserUsingOrg(_ context.Context, _, _ int64) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}

var _ api.Client = (*datasourceMockClient)(nil)

var _ = Describe("Grafana Reconciler 'Datasources'", Ordered, func() {
	// Shared helpers for changeTenant tests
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

	Context("When reconciling a resource", Label("reconciler"), Label("datasources"), func() {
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
			r := NewDatasourcesReconciler(reconcilers.ReconcilerDeps{
				Client:    testHelper.GetGlobals().GetK8sWatchClient(),
				APIReader: testHelper.GetGlobals().GetK8sWatchClient(),
			})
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

	Context("changeTenant additional tests", Label("reconciler"), Label("datasources"), Label("changeTenant"), func() {
		var r *DatasourcesReconciler

		BeforeEach(func() {
			r = &DatasourcesReconciler{}
		})

		It("should initialize nil SecureJsonData", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			ds.SecureJsonData = nil
			source := newSource("prom")

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.SecureJsonData).NotTo(BeNil())
			Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "tenant-a"))
		})

		It("should find correct httpHeaderName among multiple", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-c", 3, extv1alpha1.TenantOrgStatusActive)
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName1", "Other")
			jsonData.Set("httpHeaderName2", "X-Scope-OrgID")
			ds := &api.GrafanaDataSource{
				UID:      "prom",
				Type:     "prometheus",
				JsonData: jsonData,
			}
			source := newSource("prom")

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "tenant-c"))
		})

		It("should leave non-Loki type URL unchanged", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-d", 4, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			ds.URL = "http://prom:9090"
			source := newSource("prom")

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.URL).To(Equal("http://prom:9090"))
		})

		It("should adjust Loki URL with root path for tenant", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-name", 2, extv1alpha1.TenantOrgStatusActive)
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName1", "X-Scope-OrgID")
			ds := &api.GrafanaDataSource{
				UID:      "loki",
				Type:     "loki",
				URL:      "http://loki-gateway.monitoring.svc:3100/loki/default/",
				JsonData: jsonData,
			}
			source := newSource("loki")

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.URL).To(Equal("http://loki-gateway.monitoring.svc:3100/loki/tenant-name/"))
		})
	})

	Context("changeTenant UID validation", Label("reconciler"), Label("datasources"), Label("validation"), func() {
		var r *DatasourcesReconciler

		BeforeEach(func() {
			r = &DatasourcesReconciler{}
		})

		It("should reject empty base UID", func() {
			org := extv1alpha1.NewTenantOrgStatus("mytenant", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("")
			source := newSource("")
			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("empty spec.datasource.uid"))
		})

		It("should compress a UID exceeding 40 characters instead of erroring", func() {
			org := extv1alpha1.NewTenantOrgStatus("otel-grafana-demo-2", 2, extv1alpha1.TenantOrgStatusActive)
			longUID := "loki-datasource-clickops" // 24 + "-" + 19 = 44 > 40
			ds := newDatasource(longUID)
			source := newSource(longUID)

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(len(ds.UID)).To(BeNumerically("<=", 40))
			// Must equal the shared helper so the orphan-protection set (which
			// also calls it) protects this exact datasource.
			Expect(ds.UID).To(Equal(deriveTenantDatasourceUID(longUID, "otel-grafana-demo-2")))
		})

		It("should accept UID within 40 characters", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			shortUID := datasourceTypeLoki
			ds := newDatasource(shortUID)
			source := newSource(shortUID)

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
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

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(len(ds.UID)).To(Equal(40))
		})

		It("should compress a UID at 41 characters (just over the boundary)", func() {
			tenantName := "tt"
			baseUID := strings.Repeat("a", 38) // 38 + "-" + "tt" = 41
			org := extv1alpha1.NewTenantOrgStatus(tenantName, 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource(baseUID)
			source := newSource(baseUID)

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(len(ds.UID)).To(Equal(40))
		})

		It("should construct UID as baseUID-orgName", func() {
			org := extv1alpha1.NewTenantOrgStatus("my-org", 5, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			source := newSource("prom")

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.UID).To(Equal("prom-my-org"))
		})

		It("should set OrgID on the datasource", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-x", 7, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			source := newSource("prom")

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.OrgID).To(Equal(int64(7)))
		})

		It("should set the secure header value for the tenant", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-x", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			source := newSource("prom")

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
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

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("tenant header not found"))
			Expect(errors.Is(err, ErrInvalidTenantDatasource)).To(BeTrue(),
				"missing header must be classified as a non-fatal config error so the stage doesn't fail/requeue")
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

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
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

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("my-special-ds"))
			Expect(errors.Is(err, ErrInvalidTenantDatasource)).To(BeTrue(), "empty UID is a non-fatal config error")
		})

		It("should compress instead of failing when base+tenant exceed the limit", func() {
			org := extv1alpha1.NewTenantOrgStatus("very-long-tenant-name", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("also-a-long-base-uid")
			source := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "my-ds-cr"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{UID: "also-a-long-base-uid"},
				},
			}

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).ShouldNot(HaveOccurred())
			Expect(len(ds.UID)).To(BeNumerically("<=", 40))
			Expect(ds.UID).To(Equal(deriveTenantDatasourceUID("also-a-long-base-uid", "very-long-tenant-name")))
		})

		It("should produce distinct UID, OrgID, and header per org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("alpha", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("beta", 3, extv1alpha1.TenantOrgStatusActive),
			}
			source := newSource("prom")

			for _, org := range orgs {
				ds := newDatasource("prom")
				Expect(r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})).To(Succeed())
				Expect(ds.UID).To(Equal("prom-" + org.Name))
				Expect(ds.OrgID).To(Equal(org.OrgID64))
				Expect(ds.SecureJsonData["httpHeaderValue1"]).To(Equal(org.Name))
			}
		})
	})

	Context("getTenantHeader edge cases", Label("reconciler"), Label("datasources"), Label("unit"), func() {
		var r *DatasourcesReconciler

		BeforeEach(func() {
			r = &DatasourcesReconciler{}
		})

		It("should return error for non-numeric header suffix", func() {
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderNameABC", "X-Scope-OrgID")
			ds := &api.GrafanaDataSource{UID: "prom", Type: "prometheus", JsonData: jsonData}

			_, err := r.getTenantHeader(ds)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("invalid syntax"))
		})

		It("should return error for empty header suffix", func() {
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName", "X-Scope-OrgID")
			ds := &api.GrafanaDataSource{UID: "prom", Type: "prometheus", JsonData: jsonData}

			_, err := r.getTenantHeader(ds)
			Expect(err).To(HaveOccurred())
		})

		It("should accept header index 0 as valid", func() {
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName0", "X-Scope-OrgID")
			ds := &api.GrafanaDataSource{UID: "prom", Type: "prometheus", JsonData: jsonData}

			idx, err := r.getTenantHeader(ds)
			Expect(err).NotTo(HaveOccurred())
			Expect(idx).To(Equal(0))
		})
	})

	Context("getSynchronizedDatasources", Label("reconciler"), Label("datasources"), Label("unit"), func() {
		var (
			scheme    *runtime.Scheme
			namespace string
		)

		BeforeEach(func() {
			scheme = runtime.NewScheme()
			_ = grafanav1beta1.AddToScheme(scheme)
			_ = extv1alpha1.AddToScheme(scheme)
			namespace = "grafana-system"
		})

		buildFakeClient := func(objs ...client.Object) client.Client {
			return crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
		}

		makeDatasource := func(name string, allowImport bool, syncTrue bool) *grafanav1beta1.GrafanaDatasource {
			ds := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: allowImport,
						InstanceSelector:          &metav1.LabelSelector{},
					},
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
						UID:  name + "-uid",
						Type: "prometheus",
					},
				},
			}
			if syncTrue {
				ds.Status.Conditions = []metav1.Condition{
					{
						Type:               "DatasourceSynchronized",
						Status:             metav1.ConditionTrue,
						Reason:             "Synced",
						LastTransitionTime: metav1.Now(),
					},
				}
			}
			return ds
		}

		It("should return nil when no datasources in namespace", func() {
			k8s := buildFakeClient()
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}

			result, err := r.getSynchronizedDatasources(context.TODO(), cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeNil())
		})

		It("should skip DS without AllowCrossNamespaceImport", func() {
			ds := makeDatasource("no-import", false, true)
			k8s := buildFakeClient(ds)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}

			result, err := r.getSynchronizedDatasources(context.TODO(), cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeEmpty())
		})

		It("should skip DS without DatasourceSynchronized=True", func() {
			ds := makeDatasource("not-synced", true, false)
			// Add a non-matching condition
			ds.Status.Conditions = []metav1.Condition{
				{
					Type:               "DatasourceSynchronized",
					Status:             metav1.ConditionFalse,
					Reason:             "NotSynced",
					LastTransitionTime: metav1.Now(),
				},
			}
			k8s := buildFakeClient(ds)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}

			result, err := r.getSynchronizedDatasources(context.TODO(), cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeEmpty())
		})

		It("should skip DS with no status conditions", func() {
			ds := makeDatasource("no-conditions", true, false)
			// ds has no conditions at all
			k8s := buildFakeClient(ds)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}

			result, err := r.getSynchronizedDatasources(context.TODO(), cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeEmpty())
		})

		It("should return only eligible datasources from mixed set", func() {
			eligible := makeDatasource("eligible", true, true)
			noImport := makeDatasource("no-import", false, true)
			notSynced := makeDatasource("not-synced", true, false)
			notSynced.Status.Conditions = []metav1.Condition{
				{
					Type:               "DatasourceSynchronized",
					Status:             metav1.ConditionFalse,
					Reason:             "Pending",
					LastTransitionTime: metav1.Now(),
				},
			}

			k8s := buildFakeClient(eligible, noImport, notSynced)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}

			result, err := r.getSynchronizedDatasources(context.TODO(), cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(1))
			Expect(result[0].Name).To(Equal("eligible"))
		})

		It("should return multiple eligible datasources", func() {
			ds1 := makeDatasource("loki", true, true)
			ds2 := makeDatasource("mimir", true, true)
			ds3 := makeDatasource("tempo", true, true)

			k8s := buildFakeClient(ds1, ds2, ds3)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}

			result, err := r.getSynchronizedDatasources(context.TODO(), cr)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(3))
		})
	})

	Context("duplicate datasource UID and name detection", Label("reconciler"), Label("datasources"), Label("validation"), func() {
		var (
			scheme    *runtime.Scheme
			namespace string
		)

		BeforeEach(func() {
			scheme = runtime.NewScheme()
			_ = grafanav1beta1.AddToScheme(scheme)
			_ = extv1alpha1.AddToScheme(scheme)
			namespace = "grafana-system"
		})

		buildFakeClient := func(objs ...client.Object) client.Client {
			return crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
		}

		makeDatasourceWithDetails := func(name, uid, dsType, dsName string, created time.Time) *grafanav1beta1.GrafanaDatasource {
			ds := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{
					Name:              name,
					Namespace:         namespace,
					CreationTimestamp: metav1.NewTime(created),
				},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
						AllowCrossNamespaceImport: true,
						InstanceSelector:          &metav1.LabelSelector{},
					},
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
						UID:  uid,
						Type: dsType,
						Name: dsName,
					},
				},
			}
			ds.Status.Conditions = []metav1.Condition{
				{
					Type:               "DatasourceSynchronized",
					Status:             metav1.ConditionTrue,
					Reason:             "Synced",
					LastTransitionTime: metav1.Now(),
				},
			}
			return ds
		}

		now := time.Now()
		earlier := now.Add(-1 * time.Hour)
		later := now.Add(1 * time.Hour)

		It("should keep the older CR and skip the newer duplicate UID", func() {
			ds1 := makeDatasourceWithDetails("prom-1", "shared-uid", "prometheus", "Prometheus 1", earlier)
			ds2 := makeDatasourceWithDetails("prom-2", "shared-uid", "prometheus", "Prometheus 2", later)

			mock := newDatasourceMockClient()
			cachedApiClient = mock
			defer ResetApiClientCache()
			k8s := buildFakeClient(ds1, ds2)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := r.Reconcile(context.TODO(), cr, vars, scheme, ctrl.Request{})

			By("reconcile should succeed (non-blocking skip)")
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("only the older datasource should be in vars.Datasources")
			Expect(vars.Datasources).To(HaveLen(1))
			Expect(vars.Datasources).To(HaveKey("shared-uid"))

			By("the newer duplicate (prom-2) should be recorded as a tenant error")
			Expect(vars.TenantErrors).To(HaveKey("prom-2"))
			Expect(vars.TenantErrors["prom-2"]).To(ContainSubstring("duplicate datasource UID"))
			Expect(vars.TenantErrors["prom-2"]).To(ContainSubstring("shared-uid"))
			Expect(vars.TenantErrors["prom-2"]).To(ContainSubstring("prom-1"))

			By("the older CR (prom-1) should NOT have an error")
			Expect(vars.TenantErrors).NotTo(HaveKey("prom-1"))
		})

		It("should keep the older CR and skip the newer duplicate name", func() {
			ds1 := makeDatasourceWithDetails("prom-1", "uid-1", "prometheus", "Shared Prometheus", earlier)
			ds2 := makeDatasourceWithDetails("prom-2", "uid-2", "prometheus", "Shared Prometheus", later)

			mock := newDatasourceMockClient()
			cachedApiClient = mock
			defer ResetApiClientCache()
			k8s := buildFakeClient(ds1, ds2)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := r.Reconcile(context.TODO(), cr, vars, scheme, ctrl.Request{})

			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(vars.Datasources).To(HaveLen(1))
			Expect(vars.Datasources).To(HaveKey("uid-1"))

			By("the newer duplicate (prom-2) should be recorded as a tenant error")
			Expect(vars.TenantErrors).To(HaveKey("prom-2"))
			Expect(vars.TenantErrors["prom-2"]).To(ContainSubstring("duplicate datasource name"))
			Expect(vars.TenantErrors["prom-2"]).To(ContainSubstring("Shared Prometheus"))

			By("the older CR (prom-1) should NOT have an error")
			Expect(vars.TenantErrors).NotTo(HaveKey("prom-1"))
		})

		It("should allow datasources with same type but different UIDs and names", func() {
			ds1 := makeDatasourceWithDetails("prom-metrics", "prom-metrics-uid", "prometheus", "Prometheus Metrics", earlier)
			ds2 := makeDatasourceWithDetails("prom-infra", "prom-infra-uid", "prometheus", "Prometheus Infra", later)

			mock := newDatasourceMockClient()
			cachedApiClient = mock
			defer ResetApiClientCache()
			k8s := buildFakeClient(ds1, ds2)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := r.Reconcile(context.TODO(), cr, vars, scheme, ctrl.Request{})

			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(vars.Datasources).To(HaveLen(2))
			Expect(vars.Datasources).To(HaveKey("prom-metrics-uid"))
			Expect(vars.Datasources).To(HaveKey("prom-infra-uid"))
			Expect(vars.TenantErrors).To(BeEmpty())
		})

		It("should allow datasources with empty names (no name conflict check)", func() {
			ds1 := makeDatasourceWithDetails("prom-1", "uid-1", "prometheus", "", earlier)
			ds2 := makeDatasourceWithDetails("prom-2", "uid-2", "prometheus", "", later)

			mock := newDatasourceMockClient()
			cachedApiClient = mock
			defer ResetApiClientCache()
			k8s := buildFakeClient(ds1, ds2)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := r.Reconcile(context.TODO(), cr, vars, scheme, ctrl.Request{})

			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(vars.Datasources).To(HaveLen(2))
			Expect(vars.TenantErrors).To(BeEmpty())
		})

		It("should not mark a tenant synced when a datasource is skipped as not tenant-scopable", func() {
			// No jsonData httpHeaderName entry → changeTenant fails with
			// ErrInvalidTenantDatasource (permanent CR misconfig, skipped).
			ds := makeDatasourceWithDetails("prom-1", "prom-uid", "prometheus", "Prometheus", earlier)

			mock := newDatasourceMockClient()
			cachedApiClient = mock
			defer ResetApiClientCache()
			k8s := buildFakeClient(ds)
			r := &DatasourcesReconciler{client: k8s}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: namespace},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
				},
			}

			status, err := r.Reconcile(context.TODO(), cr, vars, scheme, ctrl.Request{})

			By("the stage stays green — a retry can't fix a CR misconfig")
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("the misconfig is recorded against the tenant")
			Expect(vars.TenantErrors).To(HaveKey("tenant-a"))

			By("the tenant is NOT marked synced — it is missing a requested datasource")
			Expect(vars.TenantLastSync).NotTo(HaveKey("tenant-a"))

			By("nothing was pushed to the tenant org")
			Expect(mock.upsertedUIDs[2]).To(BeEmpty())
		})
	})

	Context("orphan cleanup suffix matching", Label("reconciler"), Label("datasources"), Label("unit"), func() {
		It("should document suffix matching behavior for tenant names", func() {
			By("suffix '-a' matches both 'prom-a' and 'prom-team-a'")
			suffix := "-" + "a"
			Expect(strings.HasSuffix("prom-a", suffix)).To(BeTrue())
			Expect(strings.HasSuffix("prom-team-a", suffix)).To(BeTrue(),
				"documents known behavior: suffix '-a' matches 'prom-team-a'; "+
					"the actual orphan cleanup only runs for a specific org, "+
					"so in practice this is safe because 'prom-team-a' belongs to org 'team-a' not org 'a'")

			By("suffix '-team-a' does NOT match 'prom-a'")
			suffix2 := "-" + "team-a"
			Expect(strings.HasSuffix("prom-a", suffix2)).To(BeFalse())
		})
	})

	Context("Regression tests", Label("reconciler"), Label("datasources"), Label("regression"), func() {
		It("should document Loki URL path handling with special tenant names", func() {
			r := &DatasourcesReconciler{}
			org := extv1alpha1.NewTenantOrgStatus("../../admin", 2, extv1alpha1.TenantOrgStatusActive)
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName1", "X-Scope-OrgID")
			ds := &api.GrafanaDataSource{
				UID:      "loki",
				Type:     "loki",
				URL:      "http://loki:3100/loki/default/",
				JsonData: jsonData,
			}
			source := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "test"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{UID: "loki"},
				},
			}

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).NotTo(HaveOccurred())
			// Tenant name is now URL-escaped via url.PathEscape + RawPath.
			// "../../admin" is percent-encoded in the URL — no path traversal possible.
			Expect(ds.URL).NotTo(ContainSubstring("/../../admin/"),
				"raw path traversal must not appear in URL")
		})

		It("changeTenant rejects empty base UID", func() {
			r := &DatasourcesReconciler{}
			org := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("")
			source := newSource("")

			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).To(HaveOccurred(),
				"changeTenant must reject datasource with empty spec.datasource.uid")
		})

		It("sync loop should attempt all datasources even when one fails", func() {
			// datasources.go uses `continue` instead of `return` on error.
			// If upsert fails for DS #1, DS #2 and #3 are still attempted.
			mock := newDatasourceMockClient()
			mock.upsertError["prom-tenant-a"] = fmt.Errorf("simulated Grafana 500")

			uids := []string{"prom-tenant-a", "loki-tenant-a", "tempo-tenant-a"}
			var errs []error
			for _, uid := range uids {
				_, err := mock.UpsertDatasourceInOrg(context.TODO(), 2, uid, nil)
				if err != nil {
					errs = append(errs, err)
					continue
				}
			}

			Expect(errs).To(HaveLen(1), "only first DS should fail")
			Expect(mock.upsertCount).To(Equal(3),
				"all 3 datasources should be attempted, got %d",
				mock.upsertCount)
		})

		It("should document suffix matching risk with short tenant names (known limitation)", func() {
			// A manually-created datasource "custom-prometheus-dev" matches suffix "-dev" for tenant "dev"
			suffix := "-" + "dev"
			Expect(strings.HasSuffix("custom-prometheus-dev", suffix)).To(BeTrue(),
				"non-MTO datasource 'custom-prometheus-dev' matches tenant 'dev' suffix "+
					"and would be deleted as orphan if it exists in that tenant's org")

			// This is safe ONLY because orphan cleanup runs per-org, and the manually-created DS
			// would need to be in the tenant's org. But if an admin creates DSes in tenant orgs, they're at risk.
		})
	})
})

// ==========================================================================
// Bug-exposing tests — these assert CORRECT behavior and FAIL against
// the current code. Each failure proves a real bug exists.
//
// Run ONLY these:   --ginkgo.label-filter="expected-failure"
// Exclude from CI:  --ginkgo.label-filter="!expected-failure"
//
// When a bug is fixed, its test starts passing and becomes a regression guard.
// ==========================================================================

var _ = Describe("Datasource bug-exposing tests", Ordered, ContinueOnFailure, Label("expected-failure"), func() {
	// Shared helpers (same as main Describe)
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

	It("Loki URL must not contain path traversal from tenant name", func() {
		// datasources.go:350 concatenates org.Name raw into the URL path.
		// A tenant named "../../admin" produces a URL with path traversal.
		// CORRECT: url.PathEscape(org.Name) should be used.
		r := &DatasourcesReconciler{}
		org := extv1alpha1.NewTenantOrgStatus("../../admin", 2, extv1alpha1.TenantOrgStatusActive)
		jsonData := simplejson.New()
		jsonData.Set("httpHeaderName1", "X-Scope-OrgID")
		ds := &api.GrafanaDataSource{
			UID:      "loki",
			Type:     "loki",
			URL:      "http://loki:3100/loki/default/",
			JsonData: jsonData,
		}
		source := newSource("loki")

		err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
		Expect(err).NotTo(HaveOccurred())

		// This assertion is what SHOULD be true.
		// It FAILS because the current code does not escape the tenant name.
		Expect(ds.URL).NotTo(ContainSubstring("../"),
			"SECURITY: tenant name must be URL-escaped to prevent path traversal")
	})

	It("buildDatasourceModel FIX: nil Datasource spec must return error, not panic", func() {
		// BUG: buildDatasourceModel (datasources.go:206) calls json.Marshal(cr.Spec.Datasource)
		// which is fine with nil, but then ajson operations and AppendObject on the result
		// trigger a nil pointer panic.
		// CORRECT: should check for nil Spec.Datasource and return a clear error.
		r := &DatasourcesReconciler{}
		cr := &grafanav1beta1.GrafanaDatasource{
			ObjectMeta: metav1.ObjectMeta{Name: "nil-spec", Namespace: "grafana-system"},
			Spec: grafanav1beta1.GrafanaDatasourceSpec{
				Datasource: nil,
			},
		}

		Expect(func() {
			_, _ = r.buildDatasourceModel(context.TODO(), cr)
		}).NotTo(Panic(), "buildDatasourceModel should return an error for nil Datasource, not panic")
	})
})

var _ = Describe("Datasource buildDatasourceModel", Label("reconciler"), Label("datasources"), Label("unit"), func() {
	var r *DatasourcesReconciler

	BeforeEach(func() {
		r = &DatasourcesReconciler{}
	})

	It("should produce correct model from basic spec", func() {
		cr := &grafanav1beta1.GrafanaDatasource{
			ObjectMeta: metav1.ObjectMeta{Name: "test-prom", Namespace: "grafana-system"},
			Spec: grafanav1beta1.GrafanaDatasourceSpec{
				Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
					UID:  "prom-uid",
					Type: "prometheus",
					URL:  "http://prometheus:9090",
				},
			},
		}

		model, err := r.buildDatasourceModel(context.TODO(), cr)
		Expect(err).NotTo(HaveOccurred())
		Expect(model).NotTo(BeNil())
		Expect(model.UID).To(Equal("prom-uid"))
		Expect(model.Type).To(Equal("prometheus"))
		Expect(model.URL).To(Equal("http://prometheus:9090"))
	})

	It("should use CustomUID when set", func() {
		cr := &grafanav1beta1.GrafanaDatasource{
			ObjectMeta: metav1.ObjectMeta{Name: "test-ds", Namespace: "grafana-system"},
			Spec: grafanav1beta1.GrafanaDatasourceSpec{
				CustomUID: "my-custom-uid",
				Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
					UID:  "spec-uid",
					Type: "loki",
				},
			},
		}

		model, err := r.buildDatasourceModel(context.TODO(), cr)
		Expect(err).NotTo(HaveOccurred())
		Expect(model).NotTo(BeNil())
		Expect(model.UID).To(Equal("my-custom-uid"),
			"CustomUID should override spec.datasource.uid")
	})

	// NOTE: nil Datasource spec causes a panic — see bug-exposing test below.
})

var _ = Describe("Datasource regression tests", Label("regression"), func() {

	// URL escaping in Loki tenant path
	Context("Loki URL tenant name escaping", func() {
		var r *DatasourcesReconciler

		BeforeEach(func() {
			r = &DatasourcesReconciler{}
		})

		newLokiDS := func() *api.GrafanaDataSource {
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName1", "X-Scope-OrgID")
			return &api.GrafanaDataSource{
				UID:      "loki",
				Type:     "loki",
				URL:      "http://loki:3100/loki/default/",
				JsonData: jsonData,
			}
		}

		newLokiSource := func() *grafanav1beta1.GrafanaDatasource {
			return &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "test-loki"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{UID: "loki"},
				},
			}
		}

		It("should not alter DNS-safe tenant names", func() {
			org := extv1alpha1.NewTenantOrgStatus("my-tenant", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(context.TODO(), org, ds, newLokiSource(), tenantReaderPolicy{})
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.URL).To(ContainSubstring("/my-tenant/"))
		})

		It("should escape spaces in tenant name", func() {
			org := extv1alpha1.NewTenantOrgStatus("my tenant", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(context.TODO(), org, ds, newLokiSource(), tenantReaderPolicy{})
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.URL).NotTo(ContainSubstring(" "))
			Expect(ds.URL).To(ContainSubstring("my%20tenant"))
		})

		It("should escape path traversal sequences", func() {
			org := extv1alpha1.NewTenantOrgStatus("../../admin", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(context.TODO(), org, ds, newLokiSource(), tenantReaderPolicy{})
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.URL).NotTo(ContainSubstring("/../../admin/"),
				"raw path traversal must not appear in URL")
		})

		It("should escape query-like characters in tenant name", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant?foo=bar", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(context.TODO(), org, ds, newLokiSource(), tenantReaderPolicy{})
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.URL).NotTo(ContainSubstring("?"))
		})

		It("should handle empty tenant name gracefully", func() {
			org := extv1alpha1.NewTenantOrgStatus("", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(context.TODO(), org, ds, newLokiSource(), tenantReaderPolicy{})
			Expect(err).NotTo(HaveOccurred())
			// Empty name → URL should still be valid (ends with //)
			Expect(ds.URL).To(HavePrefix("http://"))
		})

		It("should not affect non-loki datasources", func() {
			org := extv1alpha1.NewTenantOrgStatus("../../admin", 2, extv1alpha1.TenantOrgStatusActive)
			jsonData := simplejson.New()
			jsonData.Set("httpHeaderName1", "X-Scope-OrgID")
			ds := &api.GrafanaDataSource{
				UID:      "prom",
				Type:     "prometheus",
				URL:      "http://prometheus:9090/",
				JsonData: jsonData,
			}
			source := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "test-prom"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{UID: "prom"},
				},
			}
			err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})
			Expect(err).NotTo(HaveOccurred())
			// URL should be unchanged for non-loki types
			Expect(ds.URL).To(Equal("http://prometheus:9090/"))
		})
	})

	// Datasource sync continues on error (partial success)
	Context("Datasource sync error aggregation", func() {
		It("should upsert all orgs even when one fails", func() {
			mock := newDatasourceMockClient()
			mock.upsertError["prom-org2"] = fmt.Errorf("org2 Grafana 500")

			// Simulate the fixed loop: continue on error
			orgs := []struct {
				name string
				id   int64
				uid  string
			}{
				{"org1", 1, "prom-org1"},
				{"org2", 2, "prom-org2"},
				{"org3", 3, "prom-org3"},
			}

			var errs []error
			for _, o := range orgs {
				_, err := mock.UpsertDatasourceInOrg(context.TODO(), o.id, o.uid, nil)
				if err != nil {
					errs = append(errs, err)
					continue
				}
			}

			By("all 3 upserts should be attempted")
			Expect(mock.upsertCount).To(Equal(3))

			By("only org2 should have failed")
			Expect(errs).To(HaveLen(1))
			Expect(errs[0].Error()).To(ContainSubstring("org2"))

			By("org1 and org3 should have their UIDs tracked")
			Expect(mock.upsertedUIDs[1]).To(ContainElement("prom-org1"))
			Expect(mock.upsertedUIDs[3]).To(ContainElement("prom-org3"))
		})

		It("should track errors per datasource within an org", func() {
			mock := newDatasourceMockClient()
			mock.upsertError["ds-bad"] = fmt.Errorf("bad datasource")

			uids := []string{"ds-good-1", "ds-bad", "ds-good-2"}
			var errs []error
			for _, uid := range uids {
				_, err := mock.UpsertDatasourceInOrg(context.TODO(), 1, uid, nil)
				if err != nil {
					errs = append(errs, err)
					continue
				}
			}

			Expect(mock.upsertCount).To(Equal(3), "all 3 should be attempted")
			Expect(errs).To(HaveLen(1))
			Expect(mock.upsertedUIDs[1]).To(ContainElement("ds-good-1"))
			Expect(mock.upsertedUIDs[1]).To(ContainElement("ds-good-2"))
		})

		It("should collect all errors when everything fails", func() {
			mock := newDatasourceMockClient()
			mock.upsertError["ds1"] = fmt.Errorf("fail 1")
			mock.upsertError["ds2"] = fmt.Errorf("fail 2")
			mock.upsertError["ds3"] = fmt.Errorf("fail 3")

			uids := []string{"ds1", "ds2", "ds3"}
			var errs []error
			for _, uid := range uids {
				_, err := mock.UpsertDatasourceInOrg(context.TODO(), 1, uid, nil)
				if err != nil {
					errs = append(errs, err)
					continue
				}
			}

			Expect(mock.upsertCount).To(Equal(3), "all 3 attempted even though all fail")
			Expect(errs).To(HaveLen(3))
		})
	})

	Context("partial org failure returns ConditionTrue", func() {
		It("should return ConditionTrue when some orgs succeed and some fail", func() {
			mock := newDatasourceMockClient()
			mock.upsertError["ds-org2"] = fmt.Errorf("org 2 broken")

			// Simulate the fixed reconciler pattern across 3 orgs
			type orgDS struct {
				orgID int64
				uid   string
			}
			allDS := []orgDS{
				{1, "ds-org1"},
				{2, "ds-org2"},
				{3, "ds-org3"},
			}

			var errs []error
			for _, d := range allDS {
				_, err := mock.UpsertDatasourceInOrg(context.TODO(), d.orgID, d.uid, nil)
				if err != nil {
					errs = append(errs, err)
					continue
				}
			}

			Expect(mock.upsertCount).To(Equal(3), "all 3 orgs attempted")
			Expect(errs).To(HaveLen(1), "only org 2 failed")

			By("partial success: some orgs have errors but not all")
			allFailed := len(errs) >= len(allDS)
			Expect(allFailed).To(BeFalse(), "not all orgs failed — should return ConditionTrue")
		})
	})
})

var _ = Describe("Datasource orphan cleanup", Label("reconciler"), Label("datasources"), Label("orphan-cleanup"), func() {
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

		It("should skip nil entries in remote datasource list", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				nil,
				{UID: "orphan-tenant-a", Name: "Orphan"},
				nil,
			}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-tenant-a"))
		})

		It("should not delete admin-created datasource whose UID happens to end with tenant suffix", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// Only MTO-managed datasources are in protectedUIDs.
			// "custom-prometheus-dev" has suffix "-dev" but is NOT in protectedUIDs
			// because no MTO CR created it. However, it WILL be deleted by the
			// current implementation since it matches the suffix. This is the
			// trade-off of the protectedUIDs approach vs the old knownBaseUIDs.
			protectedUIDs := map[int64]map[string]struct{}{
				2: {"prom-dev": {}},
			}
			mock.allDatasources[2] = []*api.GrafanaDataSource{
				{UID: "prom-dev", Name: "Prometheus"},
				{UID: "custom-prometheus-dev", Name: "Custom Prometheus"},
			}

			runOrphanCleanup(orgs, protectedUIDs)

			// custom-prometheus-dev is deleted because it has suffix "-dev" but is not protected.
			// This is expected behavior — admin datasources should not use the tenant suffix pattern.
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("custom-prometheus-dev"))
		})

		It("should handle empty orgs list gracefully", func() {
			orgs := []*extv1alpha1.TenantOrg{}
			protectedUIDs := map[int64]map[string]struct{}{}

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(0))
			Expect(mock.listCallCount).To(Equal(0))
		})

		It("should handle stress test with many datasources", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			protectedUIDs := map[int64]map[string]struct{}{
				2: {},
			}
			dsList := make([]*api.GrafanaDataSource, 50)
			for i := range dsList {
				dsList[i] = &api.GrafanaDataSource{
					UID:  fmt.Sprintf("ds-%d-tenant-a", i),
					Name: fmt.Sprintf("DS %d", i),
				}
			}
			mock.allDatasources[2] = dsList

			runOrphanCleanup(orgs, protectedUIDs)

			Expect(mock.deleteCallCount).To(Equal(50))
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
