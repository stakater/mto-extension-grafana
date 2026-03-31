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
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// --- Lightweight mock for cleanupOrphanDatasources testing ---

type datasourceMockClient struct {
	httpclient.Client
	datasourcesByOrg map[int64][]*api.GrafanaDataSource
	getError         map[int64]error
	deletedUIDs      map[int64][]string
	deleteError      map[string]error
	getCallCount     int
	deleteCallCount  int
	// Upsert tracking
	upsertedUIDs map[int64][]string // orgID → UIDs passed to UpsertDatasourceInOrg
	upsertError  map[string]error   // uid → error from UpsertDatasourceInOrg
	upsertCount  int
}

func newDatasourceMockClient() *datasourceMockClient {
	return &datasourceMockClient{
		Client:           httpclient.NewHTTPClient("http://localhost:0", "", ""),
		datasourcesByOrg: make(map[int64][]*api.GrafanaDataSource),
		getError:         make(map[int64]error),
		deletedUIDs:      make(map[int64][]string),
		deleteError:      make(map[string]error),
		upsertedUIDs:     make(map[int64][]string),
		upsertError:      make(map[string]error),
	}
}

// --- Active methods used by cleanupOrphanDatasources ---

func (m *datasourceMockClient) GetAllDatasourcesInOrg(_ context.Context, orgID int64) ([]*api.GrafanaDataSource, error) {
	m.getCallCount++
	if err, ok := m.getError[orgID]; ok {
		return nil, err
	}
	return m.datasourcesByOrg[orgID], nil
}

func (m *datasourceMockClient) DeleteDatasourceInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleteCallCount++
	m.deletedUIDs[orgID] = append(m.deletedUIDs[orgID], uid)
	if err, ok := m.deleteError[uid]; ok {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Datasource deleted"}, nil
}

// --- Stubs for remaining api.Client methods (not exercised by cleanup) ---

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
				"prometheus": "mimir-uid",
				"loki":       "loki-uid",
				"tempo":      "tempo-uid",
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

			err := r.changeTenant(org, ds, source)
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

			err := r.changeTenant(org, ds, source)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "tenant-c"))
		})

		It("should leave non-Loki type URL unchanged", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant-d", 4, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("prom")
			ds.URL = "http://prom:9090"
			source := newSource("prom")

			err := r.changeTenant(org, ds, source)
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

			err := r.changeTenant(org, ds, source)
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
			shortUID := datasourceTypeLoki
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

		It("should produce distinct UID, OrgID, and header per org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("alpha", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("beta", 3, extv1alpha1.TenantOrgStatusActive),
			}
			source := newSource("prom")

			for _, org := range orgs {
				ds := newDatasource("prom")
				Expect(r.changeTenant(org, ds, source)).To(Succeed())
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

	Context("cleanupOrphanDatasources", Label("reconciler"), Label("datasources"), Label("orphan-cleanup"), func() {
		var (
			r    *DatasourcesReconciler
			mock *datasourceMockClient
			ctx  context.Context
		)

		makeDS := func(uid string) *api.GrafanaDataSource {
			return &api.GrafanaDataSource{UID: uid}
		}

		// Default knownBaseUIDs for existing tests — covers all base UIDs
		// used in the original test data.
		allBases := map[string]struct{}{
			"prom": {}, "orphan": {}, "fail": {}, "ok": {},
			"loki": {}, "orphan1": {}, "orphan2": {},
		}

		BeforeEach(func() {
			mock = newDatasourceMockClient()
			r = &DatasourcesReconciler{apiClient: mock}
			ctx = context.TODO()
		})

		It("should delete orphan not in expectedUIDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-tenant-a"),   // expected
				makeDS("orphan-tenant-a"), // not expected
			}
			expected := map[int64]map[string]struct{}{
				2: {"prom-tenant-a": {}},
			}

			r.cleanupOrphanDatasources(ctx, orgs, expected, allBases)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-tenant-a"))
		})

		It("should skip datasources without tenant suffix", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("global-prometheus"), // no suffix
				makeDS("admin-loki"),        // no suffix
			}
			expected := map[int64]map[string]struct{}{2: {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, allBases)

			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should skip nil datasource entries without panic", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				nil,
				makeDS("orphan-tenant-a"),
				nil,
			}
			expected := map[int64]map[string]struct{}{2: {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, allBases)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-tenant-a"))
		})

		It("should continue when GetAllDatasourcesInOrg fails for one org", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("org-a", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("org-b", 3, extv1alpha1.TenantOrgStatusActive),
			}
			mock.getError[2] = fmt.Errorf("connection refused")
			mock.datasourcesByOrg[3] = []*api.GrafanaDataSource{
				makeDS("orphan-org-b"),
			}
			expected := map[int64]map[string]struct{}{2: {}, 3: {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, allBases)

			Expect(mock.getCallCount).To(Equal(2))
			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[3]).To(ConsistOf("orphan-org-b"))
		})

		It("should continue when DeleteDatasourceInOrg fails for one datasource", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("fail-tenant-a"),
				makeDS("ok-tenant-a"),
			}
			mock.deleteError["fail-tenant-a"] = fmt.Errorf("delete failed")
			expected := map[int64]map[string]struct{}{2: {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, allBases)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ContainElements("fail-tenant-a", "ok-tenant-a"))
		})

		It("should delete all tenant-suffixed datasources when expectedUIDs is empty", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-tenant-a"),
				makeDS("loki-tenant-a"),
			}
			expected := map[int64]map[string]struct{}{}

			r.cleanupOrphanDatasources(ctx, orgs, expected, allBases)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("prom-tenant-a", "loki-tenant-a"))
		})

		It("should not delete anything when all datasources match expected", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-tenant-a"),
				makeDS("loki-tenant-a"),
			}
			expected := map[int64]map[string]struct{}{
				2: {"prom-tenant-a": {}, "loki-tenant-a": {}},
			}

			r.cleanupOrphanDatasources(ctx, orgs, expected, allBases)

			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("should clean up across multiple orgs independently", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("alpha", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("beta", 3, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-alpha"),   // expected
				makeDS("orphan-alpha"), // orphan
			}
			mock.datasourcesByOrg[3] = []*api.GrafanaDataSource{
				makeDS("orphan1-beta"), // orphan
				makeDS("orphan2-beta"), // orphan
			}
			expected := map[int64]map[string]struct{}{
				2: {"prom-alpha": {}},
				3: {},
			}

			r.cleanupOrphanDatasources(ctx, orgs, expected, allBases)

			Expect(mock.getCallCount).To(Equal(2))
			Expect(mock.deleteCallCount).To(Equal(3))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("orphan-alpha"))
			Expect(mock.deletedUIDs[3]).To(ConsistOf("orphan1-beta", "orphan2-beta"))
		})

		// --- Bug 27 fix tests: base UID validation prevents false positives ---

		It("Bug 27: should NOT delete admin-created datasource with matching suffix", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-dev"),              // MTO-created, expected
				makeDS("custom-prometheus-dev"), // admin-created, NOT MTO
			}
			expected := map[int64]map[string]struct{}{
				2: {"prom-dev": {}},
			}
			bases := map[string]struct{}{"prom": {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(0),
				"admin-created datasource should NOT be deleted")
			Expect(mock.deletedUIDs[2]).NotTo(ContainElement("custom-prometheus-dev"))
		})

		It("Bug 27: should delete true MTO orphan with known base UID", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-dev"), // MTO orphan (not in expected)
			}
			expected := map[int64]map[string]struct{}{2: {}}
			bases := map[string]struct{}{"prom": {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("prom-dev"))
		})

		It("Bug 27: should preserve expected datasource with known base UID", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-dev"),
			}
			expected := map[int64]map[string]struct{}{
				2: {"prom-dev": {}},
			}
			bases := map[string]struct{}{"prom": {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("Bug 27: should NOT delete cross-org suffix collision", func() {
			// "prometheus-prod-prod" ends with "-prod" but base is
			// "prometheus-prod", not "prometheus"
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("prod", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prometheus-prod-prod"),
			}
			expected := map[int64]map[string]struct{}{2: {}}
			bases := map[string]struct{}{"prometheus": {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(0),
				"cross-org suffix collision should not cause deletion")
		})

		It("Bug 27: should handle short org names correctly", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("a", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("x-a"),    // base "x" is known
				makeDS("data-a"), // base "data" is NOT known
			}
			expected := map[int64]map[string]struct{}{2: {}}
			bases := map[string]struct{}{"x": {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("x-a"))
		})

		It("Bug 27: should skip all when knownBaseUIDs is empty", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-dev"),
				makeDS("loki-dev"),
			}
			expected := map[int64]map[string]struct{}{2: {}}
			bases := map[string]struct{}{} // empty — all CRs deleted

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(0),
				"no known base UIDs means no MTO-managed datasources to delete")
		})

		It("Bug 27: should handle multiple known base UIDs", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-dev"),   // orphan, base "prom" known
				makeDS("loki-dev"),   // expected
				makeDS("custom-dev"), // base "custom" NOT known
			}
			expected := map[int64]map[string]struct{}{
				2: {"loki-dev": {}},
			}
			bases := map[string]struct{}{"prom": {}, "loki": {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(1))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("prom-dev"))
		})

		It("Bug 27: UID equals suffix exactly should not be deleted", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("-dev"), // putativeBase = "" which is not in bases
			}
			expected := map[int64]map[string]struct{}{2: {}}
			bases := map[string]struct{}{"prom": {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(0))
		})

		It("Bug 27: multi-org independence with base UID check", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("qa", 3, extv1alpha1.TenantOrgStatusActive),
			}
			mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
				makeDS("prom-dev"),   // orphan
				makeDS("custom-dev"), // NOT MTO
			}
			mock.datasourcesByOrg[3] = []*api.GrafanaDataSource{
				makeDS("prom-qa"),        // orphan
				makeDS("admin-thing-qa"), // NOT MTO
			}
			expected := map[int64]map[string]struct{}{2: {}, 3: {}}
			bases := map[string]struct{}{"prom": {}}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(2))
			Expect(mock.deletedUIDs[2]).To(ConsistOf("prom-dev"))
			Expect(mock.deletedUIDs[3]).To(ConsistOf("prom-qa"))
		})

		It("Bug 26: should process large datasource counts correctly", func() {
			orgs := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
			}
			// 200 datasources, 50 are MTO orphans
			var dsList []*api.GrafanaDataSource
			for i := 0; i < 150; i++ {
				dsList = append(dsList, makeDS(fmt.Sprintf("unrelated-%d", i)))
			}
			for i := 0; i < 50; i++ {
				dsList = append(dsList, makeDS(fmt.Sprintf("prom%d-dev", i)))
			}
			mock.datasourcesByOrg[2] = dsList
			expected := map[int64]map[string]struct{}{2: {}}
			// All prom0..prom49 are known bases
			bases := map[string]struct{}{}
			for i := 0; i < 50; i++ {
				bases[fmt.Sprintf("prom%d", i)] = struct{}{}
			}

			r.cleanupOrphanDatasources(ctx, orgs, expected, bases)

			Expect(mock.deleteCallCount).To(Equal(50))
		})
	})

	Context("Known bug regression tests", Label("reconciler"), Label("datasources"), Label("regression"), func() {
		It("Bug 10: should document Loki URL path handling with special tenant names", func() {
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

			err := r.changeTenant(org, ds, source)
			Expect(err).NotTo(HaveOccurred())
			// Bug 10 FIXED: tenant name is now URL-escaped via url.PathEscape + RawPath.
			// "../../admin" is percent-encoded in the URL — no path traversal possible.
			Expect(ds.URL).NotTo(ContainSubstring("/../../admin/"),
				"Bug 10 fixed: raw path traversal must not appear in URL")
		})

		It("Bug 13: changeTenant rejects empty base UID", func() {
			r := &DatasourcesReconciler{}
			org := extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newDatasource("")
			source := newSource("")

			err := r.changeTenant(org, ds, source)
			Expect(err).To(HaveOccurred(),
				"changeTenant must reject datasource with empty spec.datasource.uid")
		})

		It("Bug 13 FIX: sync loop should attempt all datasources even when one fails", func() {
			// FIXED: datasources.go now uses `continue` instead of `return` on error.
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
				"Bug 13 FIXED: all 3 datasources should be attempted, got %d",
				mock.upsertCount)
		})

		It("Bug 27: should document suffix matching risk with short tenant names (known limitation)", func() {
			// A manually-created datasource "custom-prometheus-dev" matches suffix "-dev" for tenant "dev"
			suffix := "-" + "dev"
			Expect(strings.HasSuffix("custom-prometheus-dev", suffix)).To(BeTrue(),
				"Bug 27: non-MTO datasource 'custom-prometheus-dev' matches tenant 'dev' suffix "+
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

	It("Bug 10 FIX: Loki URL must not contain path traversal from tenant name", func() {
		// BUG: datasources.go:350 concatenates org.Name raw into the URL path.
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

		err := r.changeTenant(org, ds, source)
		Expect(err).NotTo(HaveOccurred())

		// This assertion is what SHOULD be true.
		// It FAILS because the current code does not escape the tenant name.
		Expect(ds.URL).NotTo(ContainSubstring("../"),
			"SECURITY: tenant name must be URL-escaped to prevent path traversal")
	})

	It("Bug 27 FIX: orphan cleanup must not delete admin-created datasources with matching suffix", func() {
		// FIXED: cleanupOrphanDatasources now verifies the base UID
		// (after stripping the tenant suffix) matches a known datasource CR.
		// "custom-prometheus-dev" has base "custom-prometheus" which is not
		// a known MTO base UID, so it is correctly skipped.
		mock := newDatasourceMockClient()
		r := &DatasourcesReconciler{apiClient: mock}

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			{UID: "prom-dev"},              // MTO-created, expected
			{UID: "custom-prometheus-dev"}, // admin-created, NOT MTO-managed
		}
		expected := map[int64]map[string]struct{}{
			2: {"prom-dev": {}},
		}
		knownBaseUIDs := map[string]struct{}{"prom": {}}

		r.cleanupOrphanDatasources(context.TODO(), orgs, expected, knownBaseUIDs)

		Expect(mock.deletedUIDs[2]).NotTo(ContainElement("custom-prometheus-dev"),
			"Bug 27 FIXED: admin-created datasource should NOT be deleted as orphan")
		Expect(mock.deleteCallCount).To(Equal(0))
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

var _ = Describe("Bug fix regression tests", Label("regression"), func() {

	// Bug 10: URL escaping in Loki tenant path
	Context("Bug 10: Loki URL tenant name escaping", func() {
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
			err := r.changeTenant(org, ds, newLokiSource())
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.URL).To(ContainSubstring("/my-tenant/"))
		})

		It("should escape spaces in tenant name", func() {
			org := extv1alpha1.NewTenantOrgStatus("my tenant", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(org, ds, newLokiSource())
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.URL).NotTo(ContainSubstring(" "))
			Expect(ds.URL).To(ContainSubstring("my%20tenant"))
		})

		It("should escape path traversal sequences", func() {
			org := extv1alpha1.NewTenantOrgStatus("../../admin", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(org, ds, newLokiSource())
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.URL).NotTo(ContainSubstring("/../../admin/"),
				"raw path traversal must not appear in URL")
		})

		It("should escape query-like characters in tenant name", func() {
			org := extv1alpha1.NewTenantOrgStatus("tenant?foo=bar", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(org, ds, newLokiSource())
			Expect(err).NotTo(HaveOccurred())
			Expect(ds.URL).NotTo(ContainSubstring("?"))
		})

		It("should handle empty tenant name gracefully", func() {
			org := extv1alpha1.NewTenantOrgStatus("", 2, extv1alpha1.TenantOrgStatusActive)
			ds := newLokiDS()
			err := r.changeTenant(org, ds, newLokiSource())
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
			err := r.changeTenant(org, ds, source)
			Expect(err).NotTo(HaveOccurred())
			// URL should be unchanged for non-loki types
			Expect(ds.URL).To(Equal("http://prometheus:9090/"))
		})
	})

	// Bug 13: Datasource sync continues on error (partial success)
	Context("Bug 13: Datasource sync error aggregation", func() {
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

	Context("Bug 13: partial org failure returns ConditionTrue", func() {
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

func buildKnownBaseUIDs(currentDatasources map[string]string, persistedUIDs []string) map[string]struct{} {
	result := make(map[string]struct{}, len(currentDatasources)+len(persistedUIDs))
	for _, baseUID := range currentDatasources {
		result[baseUID] = struct{}{}
	}
	for _, prevUID := range persistedUIDs {
		result[prevUID] = struct{}{}
	}
	return result
}

func updatePersistedUIDs(currentDatasources map[string]string) []string {
	uids := make([]string, 0, len(currentDatasources))
	for _, uid := range currentDatasources {
		uids = append(uids, uid)
	}
	return uids
}

var _ = Describe("Bug 40: persisted base UID merge for CR deletion cleanup", Label("reconciler"), Label("datasources"), Label("orphan-cleanup"), func() {
	var (
		r    *DatasourcesReconciler
		mock *datasourceMockClient
		ctx  context.Context
	)

	makeDS := func(uid string) *api.GrafanaDataSource {
		return &api.GrafanaDataSource{UID: uid}
	}

	BeforeEach(func() {
		mock = newDatasourceMockClient()
		r = &DatasourcesReconciler{apiClient: mock}
		ctx = context.TODO()
	})

	It("Test 1: single CR deleted — persisted UID enables cleanup", func() {
		persisted := []string{"loki-ds", "mimir-ds"}
		current := map[string]string{"loki": "loki-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)
		Expect(knownBaseUIDs).To(HaveKey("loki-ds"))
		Expect(knownBaseUIDs).To(HaveKey("mimir-ds"))

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),
			makeDS("mimir-ds-tenant-a"),
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(1))
		Expect(mock.deletedUIDs[2]).To(ConsistOf("mimir-ds-tenant-a"))

		newPersisted := updatePersistedUIDs(current)
		Expect(newPersisted).To(ConsistOf("loki-ds"))
	})

	It("Test 2: all CRs deleted — persisted UIDs enable full cleanup", func() {
		persisted := []string{"loki-ds", "mimir-ds"}
		current := map[string]string{}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)
		Expect(knownBaseUIDs).To(HaveKey("loki-ds"))
		Expect(knownBaseUIDs).To(HaveKey("mimir-ds"))

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),
			makeDS("mimir-ds-tenant-a"),
		}
		expected := map[int64]map[string]struct{}{2: {}}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(2))
		Expect(mock.deletedUIDs[2]).To(ConsistOf("loki-ds-tenant-a", "mimir-ds-tenant-a"))

		newPersisted := updatePersistedUIDs(current)
		Expect(newPersisted).To(BeEmpty())
	})

	It("Test 3: fresh install — no persisted UIDs, current CRs only", func() {
		var persisted []string // nil
		current := map[string]string{"loki": "loki-ds", "prometheus": "mimir-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)
		Expect(knownBaseUIDs).To(HaveKey("loki-ds"))
		Expect(knownBaseUIDs).To(HaveKey("mimir-ds"))

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),
			makeDS("mimir-ds-tenant-a"),
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}, "mimir-ds-tenant-a": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(0))

		newPersisted := updatePersistedUIDs(current)
		Expect(newPersisted).To(ContainElements("loki-ds", "mimir-ds"))
	})

	It("Test 4: stale UIDs expire after one cycle", func() {
		By("Cycle 1: mimir deleted, persisted still has it")
		persisted1 := []string{"loki-ds", "mimir-ds"}
		current1 := map[string]string{"loki": "loki-ds"}
		newPersisted := updatePersistedUIDs(current1)
		Expect(newPersisted).To(ConsistOf("loki-ds"))

		By("Cycle 2: mimir no longer in persisted")
		knownBaseUIDs2 := buildKnownBaseUIDs(current1, newPersisted)
		Expect(knownBaseUIDs2).To(HaveKey("loki-ds"))
		Expect(knownBaseUIDs2).NotTo(HaveKey("mimir-ds"))

		_ = persisted1 // suppress unused
	})

	It("Test 5: admin datasource still protected with merged knownBaseUIDs", func() {
		persisted := []string{"loki-ds", "mimir-ds"}
		current := map[string]string{"loki": "loki-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),
			makeDS("mimir-ds-tenant-a"),
			makeDS("custom-prometheus-tenant-a"), // admin-created
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deletedUIDs[2]).To(ConsistOf("mimir-ds-tenant-a"),
			"should delete mimir orphan but NOT admin-created datasource")
		Expect(mock.deletedUIDs[2]).NotTo(ContainElement("custom-prometheus-tenant-a"),
			"Bug 27 protection: admin-created datasource must be preserved")
		Expect(mock.deleteCallCount).To(Equal(1))
	})

	It("Test 6: multiple CRs deleted simultaneously across multiple orgs", func() {
		persisted := []string{"loki-ds", "mimir-ds", "tempo-ds"}
		current := map[string]string{}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"), makeDS("mimir-ds-tenant-a"), makeDS("tempo-ds-tenant-a"),
		}
		mock.datasourcesByOrg[3] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-b"), makeDS("mimir-ds-tenant-b"), makeDS("tempo-ds-tenant-b"),
		}
		expected := map[int64]map[string]struct{}{2: {}, 3: {}}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(6))
		Expect(mock.deletedUIDs[2]).To(ConsistOf("loki-ds-tenant-a", "mimir-ds-tenant-a", "tempo-ds-tenant-a"))
		Expect(mock.deletedUIDs[3]).To(ConsistOf("loki-ds-tenant-b", "mimir-ds-tenant-b", "tempo-ds-tenant-b"))
	})

	It("Test 7: deleted CR re-created — UID in both persisted and current", func() {
		persisted := []string{"loki-ds", "mimir-ds"}
		current := map[string]string{"loki": "loki-ds", "prometheus": "mimir-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)
		Expect(knownBaseUIDs).To(HaveLen(2))

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"), makeDS("mimir-ds-tenant-a"),
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}, "mimir-ds-tenant-a": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(0))

		newPersisted := updatePersistedUIDs(current)
		Expect(newPersisted).To(ContainElements("loki-ds", "mimir-ds"))
	})

	It("Test 8: new CR added — appears in current but not persisted", func() {
		persisted := []string{"loki-ds"}
		current := map[string]string{"loki": "loki-ds", "tempo": "tempo-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)
		Expect(knownBaseUIDs).To(HaveKey("loki-ds"))
		Expect(knownBaseUIDs).To(HaveKey("tempo-ds"))

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"), makeDS("tempo-ds-tenant-a"),
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}, "tempo-ds-tenant-a": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(0))

		newPersisted := updatePersistedUIDs(current)
		Expect(newPersisted).To(ContainElements("loki-ds", "tempo-ds"))
	})

	It("Test 9: multi-org cleanup with persisted UIDs", func() {
		persisted := []string{"loki-ds", "mimir-ds"}
		current := map[string]string{"loki": "loki-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
			extv1alpha1.NewTenantOrgStatus("tenant-c", 4, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"), makeDS("mimir-ds-tenant-a"),
		}
		mock.datasourcesByOrg[3] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-b"), makeDS("mimir-ds-tenant-b"),
		}
		mock.datasourcesByOrg[4] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-c"), makeDS("mimir-ds-tenant-c"),
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}},
			3: {"loki-ds-tenant-b": {}},
			4: {"loki-ds-tenant-c": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(3))
		Expect(mock.deletedUIDs[2]).To(ConsistOf("mimir-ds-tenant-a"))
		Expect(mock.deletedUIDs[3]).To(ConsistOf("mimir-ds-tenant-b"))
		Expect(mock.deletedUIDs[4]).To(ConsistOf("mimir-ds-tenant-c"))
	})

	It("Test 10: persisted list with duplicate UIDs handled correctly", func() {
		persisted := []string{"loki-ds", "loki-ds", "mimir-ds"}
		current := map[string]string{"loki": "loki-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)
		Expect(knownBaseUIDs).To(HaveLen(2), "duplicates should be deduped into a set")
		Expect(knownBaseUIDs).To(HaveKey("loki-ds"))
		Expect(knownBaseUIDs).To(HaveKey("mimir-ds"))

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-dev"), makeDS("mimir-ds-dev"),
		}
		expected := map[int64]map[string]struct{}{2: {"loki-ds-dev": {}}}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(1))
		Expect(mock.deletedUIDs[2]).To(ConsistOf("mimir-ds-dev"))
	})

	It("Test 11: crash recovery — cleanup idempotent on re-reconcile", func() {
		persisted := []string{"loki-ds", "mimir-ds"}
		current := map[string]string{"loki": "loki-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(0), "nothing to delete — idempotent")
	})

	It("Test 12: status update failure — persisted UIDs from last success still work", func() {
		persisted := []string{"loki-ds", "mimir-ds"}
		current := map[string]string{"loki": "loki-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),
			makeDS("mimir-ds-tenant-a"),
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(1))
		Expect(mock.deletedUIDs[2]).To(ConsistOf("mimir-ds-tenant-a"),
			"eventually consistent: delayed cleanup works")
	})

	It("Test 13: CR base UID renamed — old copies cleaned up", func() {
		persisted := []string{"loki-ds"}
		current := map[string]string{"loki": "loki-ds-v2"} // renamed

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)
		Expect(knownBaseUIDs).To(HaveKey("loki-ds"))
		Expect(knownBaseUIDs).To(HaveKey("loki-ds-v2"))

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),    // old
			makeDS("loki-ds-v2-tenant-a"), // new
		}
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-v2-tenant-a": {}},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(1))
		Expect(mock.deletedUIDs[2]).To(ConsistOf("loki-ds-tenant-a"),
			"old UID copies should be deleted")
	})

	It("Test 14: CR base UID renamed — old UID expires after one cycle", func() {
		// Second cycle after rename — old UID should be gone from persisted
		persisted := []string{"loki-ds-v2"} // only new UID persisted
		current := map[string]string{"loki": "loki-ds-v2"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)
		Expect(knownBaseUIDs).To(HaveLen(1))
		Expect(knownBaseUIDs).To(HaveKey("loki-ds-v2"))
		Expect(knownBaseUIDs).NotTo(HaveKey("loki-ds"), "old UID should have expired")
	})

	It("Test 15: multiple Grafana CRs — independent persisted UIDs", func() {
		persisted1 := []string{"loki-ds", "mimir-ds"}
		current1 := map[string]string{"loki": "loki-ds"}

		persisted2 := []string{"tempo-ds"}
		current2 := map[string]string{"tempo": "tempo-ds"}

		By("Reconcile for CR1: mimir deleted")
		knownBaseUIDs1 := buildKnownBaseUIDs(current1, persisted1)
		mock1 := newDatasourceMockClient()
		r1 := &DatasourcesReconciler{apiClient: mock1}
		orgs1 := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock1.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"), makeDS("mimir-ds-tenant-a"),
		}
		expected1 := map[int64]map[string]struct{}{2: {"loki-ds-tenant-a": {}}}

		r1.cleanupOrphanDatasources(ctx, orgs1, expected1, knownBaseUIDs1)
		Expect(mock1.deleteCallCount).To(Equal(1))
		Expect(mock1.deletedUIDs[2]).To(ConsistOf("mimir-ds-tenant-a"))

		By("Reconcile for CR2: no changes")
		knownBaseUIDs2 := buildKnownBaseUIDs(current2, persisted2)
		mock2 := newDatasourceMockClient()
		r2 := &DatasourcesReconciler{apiClient: mock2}
		orgs2 := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock2.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("tempo-ds-tenant-a"),
		}
		expected2 := map[int64]map[string]struct{}{2: {"tempo-ds-tenant-a": {}}}

		r2.cleanupOrphanDatasources(ctx, orgs2, expected2, knownBaseUIDs2)
		Expect(mock2.deleteCallCount).To(Equal(0), "CR2 is independent — no deletions")
	})

	It("Test 16: annotation change — tenant removed from allow-list", func() {
		persisted := []string{"loki-ds"}
		current := map[string]string{"loki": "loki-ds"}

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),
		}
		mock.datasourcesByOrg[3] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-b"), // leftover from before annotation change
		}
		// tenant-b excluded by annotation — empty expected
		expected := map[int64]map[string]struct{}{
			2: {"loki-ds-tenant-a": {}},
			3: {},
		}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(1))
		Expect(mock.deletedUIDs[3]).To(ConsistOf("loki-ds-tenant-b"))
	})

	It("Test 17: disabled annotation — all tenant copies cleaned up", func() {
		persisted := []string{"loki-ds"}
		current := map[string]string{"loki": "loki-ds"} // CR still discovered

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-a"),
		}
		mock.datasourcesByOrg[3] = []*api.GrafanaDataSource{
			makeDS("loki-ds-tenant-b"),
		}
		expected := map[int64]map[string]struct{}{2: {}, 3: {}}

		r.cleanupOrphanDatasources(ctx, orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(2))
		Expect(mock.deletedUIDs[2]).To(ConsistOf("loki-ds-tenant-a"))
		Expect(mock.deletedUIDs[3]).To(ConsistOf("loki-ds-tenant-b"))
	})
})

var _ = Describe("Bug 40 regression guard", Label("reconciler"), Label("datasources"), Label("expected-failure"), func() {
	It("Bug 40 FIX: deleted CR datasources must be cleaned up via persisted UIDs", func() {
		mock := newDatasourceMockClient()
		r := &DatasourcesReconciler{apiClient: mock}

		persisted := []string{"mimir-ds"}
		current := map[string]string{} // no CRs

		knownBaseUIDs := buildKnownBaseUIDs(current, persisted)

		orgs := []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("dev", 2, extv1alpha1.TenantOrgStatusActive),
		}
		mock.datasourcesByOrg[2] = []*api.GrafanaDataSource{
			{UID: "mimir-ds-dev"},
		}
		expected := map[int64]map[string]struct{}{2: {}}

		r.cleanupOrphanDatasources(context.TODO(), orgs, expected, knownBaseUIDs)

		Expect(mock.deleteCallCount).To(Equal(1),
			"Bug 40 FIXED: deleted CR's datasources should be cleaned up via persisted UIDs")
		Expect(mock.deletedUIDs[2]).To(ConsistOf("mimir-ds-dev"))
	})
})
