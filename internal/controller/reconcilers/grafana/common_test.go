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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	common "github.com/stakater-ab/tenant-operator/api/common"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"

	//logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// commonMockClient implements api.Client for getTenantsAndOrgs tests.
type commonMockClient struct {
	httpclient.Client
	orgs   []*api.GrafanaOrganization
	orgErr error
}

func newCommonMockClient() *commonMockClient {
	return &commonMockClient{
		Client: httpclient.NewHTTPClient("http://localhost:0", "", ""),
	}
}

func (m *commonMockClient) GetHealth(_ context.Context) (*api.GrafanaHealth, error) {
	return &api.GrafanaHealth{}, nil
}
func (m *commonMockClient) DeleteOrganization(_ context.Context, _ int64) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) CreateOrganization(_ context.Context, _ any) (*api.GrafanaOrganizationResponse, error) {
	return nil, nil
}
func (m *commonMockClient) UpdateOrganization(_ context.Context, _ int, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) GetOrganization(_ context.Context, _ int) (*api.GrafanaOrganization, error) {
	return nil, nil
}
func (m *commonMockClient) GetAllOrganizations(_ context.Context) ([]*api.GrafanaOrganization, error) {
	return m.orgs, m.orgErr
}
func (m *commonMockClient) UpdateSsoSettings(_ context.Context, _ string, _ any) error {
	return nil
}
func (m *commonMockClient) GetSsoSettings(_ context.Context, _ string) (*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *commonMockClient) ListSsoSettings(_ context.Context) ([]*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *commonMockClient) GetAdminStats(_ context.Context) (*api.GrafanaAdminStats, error) {
	return nil, nil
}
func (m *commonMockClient) DeleteDatasource(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) CreateDatasource(_ context.Context, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *commonMockClient) UpdateDatasource(_ context.Context, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *commonMockClient) GetDatasource(_ context.Context, _ string) (*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *commonMockClient) GetAllDatasources(_ context.Context) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *commonMockClient) GetAllDatasourcesInOrg(_ context.Context, _ int64) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *commonMockClient) DeleteDatasourceInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) UpsertDatasourceInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *commonMockClient) DeleteDashboard(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) DeleteDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) CreateUpdateDashboards(_ context.Context, _ any) (*api.GrafanaDashboardResponse, error) {
	return nil, nil
}
func (m *commonMockClient) CreateUpdateDashboardInOrg(_ context.Context, _ int64, _ *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	return nil, nil
}
func (m *commonMockClient) GetDashboard(_ context.Context, _ string) (*api.GrafanaDashboard, error) {
	return nil, nil
}
func (m *commonMockClient) GetDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboard, error) {
	return nil, nil
}
func (m *commonMockClient) GetDashboardFullInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboardFull, error) {
	return nil, nil
}
func (m *commonMockClient) GetAllDashboardsInOrg(_ context.Context, _ int64, _ string) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *commonMockClient) UpdateFolderPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) Search(_ context.Context, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *commonMockClient) SearchInOrg(_ context.Context, _ int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *commonMockClient) GetDashboardPermissionsInOrg(_ context.Context, _ int64, _ string) ([]api.GrafanaPermissions, error) {
	return nil, nil
}
func (m *commonMockClient) UpdateDashboardPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) DeleteFolder(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) DeleteFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *commonMockClient) CreateFolderInOrg(_ context.Context, _ int64, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *commonMockClient) UpdateFolder(_ context.Context, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *commonMockClient) UpdateFolderInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *commonMockClient) GetFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *commonMockClient) GetAllFolders(_ context.Context) ([]*api.GrafanaFolderReference, error) {
	return nil, nil
}
func (m *commonMockClient) GetAllUsers(_ context.Context) ([]*api.GrafanaUser, error) {
	return nil, nil
}
func (m *commonMockClient) GetUserOrgs(_ context.Context, _ int64) ([]*api.GrafanaUserOrgMembership, error) {
	return nil, nil
}
func (m *commonMockClient) AddUserToOrg(_ context.Context, _ int64, _, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *commonMockClient) UpdateUserRoleInOrg(_ context.Context, _, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *commonMockClient) SetUserUsingOrg(_ context.Context, _, _ int64) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}

// buildFakeK8sClient creates a fake K8s client pre-loaded with the given Tenant objects.
func buildFakeK8sClient(tenants ...mto.Tenant) client.Client {
	scheme := testHelper.GetScheme()
	objs := make([]client.Object, 0, len(tenants))
	for i := range tenants {
		objs = append(objs, &tenants[i])
	}
	return crfake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

var _ = Describe("Grafana Reconciler 'Common'", Ordered, func() {
	//log := logf.FromContext(context.TODO()).WithName("GrafanaReconcilerCommon")
	Context("When reconciling Grafana", Label("reconciler"), Label("common"), func() {
		instance := &extensionv1alpha1.Grafana{}
		grafanaInstance := &grafanav1beta1.Grafana{}
		testUtil := utils.NewTestUtils()
		mockClient := utils.NewMockGrafanaClient()

		BeforeAll(func() {
			ResetApiClientCache()
			testHelper.SetInstallGrafana(false)
			testHelper.ContextBeforeAllHttpTest()
			testHelper.ContextBeforeAll()
		})
		AfterAll(func() {
			// Add Custom AfterAll steps here
			// But keep these last, since they tear down the test environment
			testHelper.ContextAfterAllHttpTest()
			testHelper.ContextAfterAll()
			testHelper.SetInstallGrafana(true)
		})

		BeforeEach(func() {
			By("creating the custom resource for the Kind Grafana Extension")
			ge := &extensionv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
		})
		AfterEach(func() {
			By("removing the custom resource for the Kind Grafana Extension")
			err := utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})

		It("should work getting Tenants", func() {
			ctx := context.Background()
			By("getting all instances of Tenant Operator")
			tenantList, err := getTenants(ctx, testHelper.GetGlobals().GetK8sWatchClient())
			Expect(err).ShouldNot(HaveOccurred())
			Expect(tenantList).ShouldNot(BeNil())
			Expect(len(tenantList.Items)).Should(BeNumerically(">", 0))
		})

		It("should work with test tenant utilities", func() {
			By("creating test tenant using utilities")
			testTenant := testUtil.CreateTestTenant("utility-tenant", "test-namespace")
			Expect(testTenant).NotTo(BeNil())
			Expect(testTenant.Name).To(Equal("utility-tenant"))
			Expect(testTenant.Spec.AccessControl.Owners.Users).To(ContainElements("owner1", "owner2"))
			Expect(testTenant.Spec.AccessControl.Editors.Users).To(ContainElements("edituser1", "edituser2"))
			Expect(testTenant.Spec.AccessControl.Viewers.Users).To(ContainElements("viewuser1", "viewuser2"))

			// Convert namespace types to strings for comparison
			namespaceStrings := make([]string, len(testTenant.Spec.Namespaces.WithTenantPrefix))
			for i, ns := range testTenant.Spec.Namespaces.WithTenantPrefix {
				namespaceStrings[i] = string(ns)
			}
			Expect(namespaceStrings).To(ContainElements("namespace1", "namespace2"))

			By("testing mock Grafana client health check")
			ctx := context.Background()
			health, err := mockClient.GetHealth(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(health.Database).To(Equal("ok"))
			Expect(health.Version).To(Equal("test-version"))
			Expect(mockClient.CallCount["GetHealth"]).To(Equal(1))
		})

		It("should not find a grafana instance", func() {
			ctx := context.Background()
			By("getting current instances of Grafana Extension Operator")
			Expect(testHelper.GetGlobals().GetK8sWatchClient().Get(ctx, testHelper.GetExtension().GetNamespacedName(), instance)).Should(Succeed())

			By("trying to locate the Grafana instance based on the Grafana Extension instance")
			err := findGrafanaInstance(ctx, testHelper.GetGlobals().GetK8sWatchClient(), instance, grafanaInstance)
			Expect(err).ShouldNot(Succeed())
			Expect(grafanaInstance).ShouldNot(BeNil())
		})

		It("should not get an API client", func() {
			ctx := context.Background()
			By("trying to get a configured API client instance")
			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGlobals().GetK8sWatchClient(), instance, &apiClient)
			Expect(err).Should(HaveOccurred())
			Expect(apiClient).Should(BeNil())
		})

		It("should get an API client", func() {
			ctx := context.Background()
			testHelper.InstallGrafana()
			By("trying to get a configured API client instance")
			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGlobals().GetK8sWatchClient(), instance, &apiClient)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(apiClient).ShouldNot(BeNil())
		})

		It("should derive admin secret name from Grafana instance name", func() {
			ctx := context.Background()
			By("verifying getApiClient uses <server.name>-admin-credentials convention")
			// The extension CR has server.name=grafana, so it should look for "grafana-admin-credentials"
			// which was already installed by the prior test. This confirms the derivation works.
			Expect(testHelper.GetGlobals().GetK8sWatchClient().Get(ctx, testHelper.GetExtension().GetNamespacedName(), instance)).Should(Succeed())
			Expect(instance.Spec.Server.Name).To(Equal("grafana"))

			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGlobals().GetK8sWatchClient(), instance, &apiClient)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(apiClient).ShouldNot(BeNil())
		})

		It("should fail when derived admin secret does not exist", func() {
			ctx := context.Background()
			By("creating a Grafana extension with a non-matching server name")
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Server: extensionv1alpha1.ServerSpec{
						Name:      "nonexistent",
						Namespace: testHelper.GetGrafana().GetNamespace(),
					},
				},
			}
			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGlobals().GetK8sWatchClient(), ext, &apiClient)
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("nonexistent"))
		})

		It("should fail when server name is empty", func() {
			ctx := context.Background()
			By("creating a Grafana extension with an empty server name")
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Server: extensionv1alpha1.ServerSpec{
						Name:      "",
						Namespace: testHelper.GetGrafana().GetNamespace(),
					},
				},
			}
			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGlobals().GetK8sWatchClient(), ext, &apiClient)
			Expect(err).Should(HaveOccurred())
		})

		It("should trim correctly", func() {
			testStrings := map[string]string{
				"test":        "test",
				" test":       "test",
				"test ":       "test",
				"  test  ":    "test",
				" test test ": "test test",
				"":            "",
				"   ":         "",
			}

			for input, expected := range testStrings {
				Expect(trimStr(input)).Should(Equal(expected))
				Expect(trimBytes([]byte(input))).Should(Equal(expected))
			}
		})

		It("should resolve tenant namespaces", func() {
			cases := []struct {
				name     string
				tenant   mto.Tenant
				expected string
			}{
				{
					name: "uses deployed namespaces",
					tenant: mto.Tenant{
						ObjectMeta: metav1.ObjectMeta{Name: "tenant-a"},
						Status: mto.TenantStatus{
							DeployedNamespaces: []string{"tenant-a-ns"},
						},
					},
					expected: "tenant-a-ns",
				},
				{
					name: "uses without tenant prefix",
					tenant: mto.Tenant{
						ObjectMeta: metav1.ObjectMeta{Name: "tenant-b"},
						Spec: mto.TenantSpec{
							Namespaces: &mto.Namespaces{
								WithoutTenantPrefix: []common.Namespace{"ns-b"},
							},
						},
					},
					expected: "ns-b",
				},
				{
					name: "uses with tenant prefix",
					tenant: mto.Tenant{
						ObjectMeta: metav1.ObjectMeta{Name: "tenant-c"},
						Spec: mto.TenantSpec{
							Namespaces: &mto.Namespaces{
								WithTenantPrefix: []common.Namespace{"ns-c"},
							},
						},
					},
					expected: "tenant-c-ns-c",
				},
				{
					name:     "no namespaces",
					tenant:   mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "tenant-d"}},
					expected: "",
				},
			}

			for _, tc := range cases {
				By(tc.name)
				Expect(getPrimaryTenantNamespace(tc.tenant)).To(Equal(tc.expected))
			}
		})

		It("should apply scaffolding annotation filters", func() {
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Scaffolding: extensionv1alpha1.ScaffoldingSpec{
						Mode: extensionv1alpha1.ScaffoldingModeOnAnnotation,
						Annotations: map[string]string{
							"enable": defaultDisabledAnnotationKey,
							"tenant": defaultTenantAnnotationKey,
						},
					},
				},
			}

			By("allowing when no annotations set")
			Expect(shouldSyncForTenant(ext, map[string]string{}, "tenant-a")).To(BeTrue())

			By("blocking when disabled annotation is true")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultDisabledAnnotationKey: "true"}, "tenant-a")).To(BeFalse())

			By("allowing when tenant allowlist includes tenant")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultTenantAnnotationKey: "tenant-a,tenant-b"}, "tenant-a")).To(BeTrue())

			By("blocking when tenant allowlist excludes tenant")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultTenantAnnotationKey: "tenant-b"}, "tenant-a")).To(BeFalse())

			By("blocking when tenant allowlist is present but empty")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultTenantAnnotationKey: "   "}, "tenant-a")).To(BeFalse())

			By("disabled annotation takes precedence over tenant allowlist")
			Expect(shouldSyncForTenant(
				ext,
				map[string]string{
					defaultDisabledAnnotationKey: "true",
					defaultTenantAnnotationKey:   "tenant-a,tenant-b",
				},
				"tenant-a",
			)).To(BeFalse())
		})

		It("should respect custom scaffolding keys", func() {
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Scaffolding: extensionv1alpha1.ScaffoldingSpec{
						Mode: extensionv1alpha1.ScaffoldingModeOnAnnotation,
						Annotations: map[string]string{
							"enable": "custom/disabled",
							"tenant": "custom/tenant",
						},
					},
				},
			}

			By("ignoring default keys when custom keys are set")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultDisabledAnnotationKey: "true"}, "tenant-a")).To(BeTrue())

			By("using custom keys for deny/allow")
			Expect(shouldSyncForTenant(ext, map[string]string{"custom/disabled": "true"}, "tenant-a")).To(BeFalse())
			Expect(shouldSyncForTenant(ext, map[string]string{"custom/tenant": "tenant-a"}, "tenant-a")).To(BeTrue())
		})
	})

	// ---- parseTenantAllowList tests ----
	Context("parseTenantAllowList", Label("unit"), Label("common"), func() {
		DescribeTable("parses allow-list strings correctly",
			func(input string, expectedCount int, expectedKeys []string) {
				result := parseTenantAllowList(input)
				Expect(result).To(HaveLen(expectedCount))
				for _, k := range expectedKeys {
					Expect(result).To(HaveKey(k))
				}
			},
			Entry("comma-separated: 2 entries",
				"tenant-a,tenant-b", 2, []string{"tenant-a", "tenant-b"}),
			Entry("space-separated: 2 entries",
				"tenant-a tenant-b", 2, []string{"tenant-a", "tenant-b"}),
			Entry("mixed comma and space: 3 entries",
				"tenant-a, tenant-b tenant-c", 3, []string{"tenant-a", "tenant-b", "tenant-c"}),
			Entry("uppercased names are lowercased",
				"Tenant-A,TENANT-B", 2, []string{"tenant-a", "tenant-b"}),
			Entry("double comma yields 2 entries (empty token skipped)",
				"tenant-a,,tenant-b", 2, []string{"tenant-a", "tenant-b"}),
			Entry("whitespace-only string yields empty map",
				"   ", 0, []string{}),
			Entry("empty string yields empty map",
				"", 0, []string{}),
			Entry("substring safety: 'team' and 'team-alpha' are distinct entries",
				"team,team-alpha", 2, []string{"team", "team-alpha"}),
		)
	})

	// ---- shouldSyncForTenant additions ----
	Context("shouldSyncForTenant additional cases", Label("unit"), Label("common"), func() {
		It("should return true when Mode=Always regardless of annotations", func() {
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Scaffolding: extensionv1alpha1.ScaffoldingSpec{
						Mode: extensionv1alpha1.ScaffoldingModeAlways,
					},
				},
			}
			Expect(shouldSyncForTenant(ext, map[string]string{defaultDisabledAnnotationKey: "true"}, "any-tenant")).To(BeTrue())
			Expect(shouldSyncForTenant(ext, map[string]string{}, "any-tenant")).To(BeTrue())
			Expect(shouldSyncForTenant(ext, nil, "")).To(BeTrue())
		})

		It("should return true when ext is nil", func() {
			Expect(shouldSyncForTenant(nil, map[string]string{"anything": "true"}, "tenant-x")).To(BeTrue())
			Expect(shouldSyncForTenant(nil, nil, "")).To(BeTrue())
		})

		It("should treat case-insensitive disabled annotation values", func() {
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Scaffolding: extensionv1alpha1.ScaffoldingSpec{
						Mode: extensionv1alpha1.ScaffoldingModeOnAnnotation,
						Annotations: map[string]string{
							"enable": defaultDisabledAnnotationKey,
							"tenant": defaultTenantAnnotationKey,
						},
					},
				},
			}

			By("uppercase TRUE should disable sync")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultDisabledAnnotationKey: "TRUE"}, "t")).To(BeFalse())

			By("mixed-case True should disable sync")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultDisabledAnnotationKey: "True"}, "t")).To(BeFalse())

			By("false should NOT disable sync")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultDisabledAnnotationKey: "false"}, "t")).To(BeTrue())
		})

		It("should match tenant allowlist case-insensitively", func() {
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Scaffolding: extensionv1alpha1.ScaffoldingSpec{
						Mode: extensionv1alpha1.ScaffoldingModeOnAnnotation,
						Annotations: map[string]string{
							"enable": defaultDisabledAnnotationKey,
							"tenant": defaultTenantAnnotationKey,
						},
					},
				},
			}

			By("uppercase TENANT-A in allowlist should match lowercase tenant-a")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultTenantAnnotationKey: "TENANT-A"}, "tenant-a")).To(BeTrue())

			By("lowercase tenant-a in allowlist should match uppercase TENANT-A")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultTenantAnnotationKey: "tenant-a"}, "TENANT-A")).To(BeTrue())
		})
	})

	// ---- toSettingValue tests ----
	Context("toSettingValue", Label("unit"), Label("common"), func() {
		DescribeTable("converts strings to correct typed values",
			func(input string, expected any) {
				result := toSettingValue(input)
				Expect(result).To(Equal(expected))
			},
			Entry(`"true" -> bool true`, "true", true),
			Entry(`"false" -> bool false`, "false", false),
			Entry(`"True" -> bool true`, "True", true),
			Entry(`"1" -> bool true`, "1", true),
			Entry(`"0" -> bool false`, "0", false),
			Entry(`"not-a-bool" -> string "not-a-bool"`, "not-a-bool", "not-a-bool"),
			Entry(`"" -> string ""`, "", ""),
			Entry(`"3000" -> string "3000"`, "3000", "3000"),
		)
	})

	// ---- getTenantsAndOrgs tests ----
	Context("getTenantsAndOrgs", Label("unit"), Label("common"), func() {
		var (
			mock *commonMockClient
			ctx  context.Context
		)

		BeforeEach(func() {
			mock = newCommonMockClient()
			ctx = context.Background()
		})

		It("should mark matching tenant+org as Active", func() {
			k8s := buildFakeK8sClient(mto.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: "alpha"},
			})
			mock.orgs = []*api.GrafanaOrganization{
				{Id: 2, Name: "alpha"},
			}

			result, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(1))
			Expect(result[0].Name).To(Equal("alpha"))
			Expect(result[0].OrgID).To(Equal(2))
			Expect(result[0].Status).To(Equal(extensionv1alpha1.TenantOrgStatusActive))
		})

		It("should mark unmatched tenant as Create", func() {
			k8s := buildFakeK8sClient(mto.Tenant{
				ObjectMeta: metav1.ObjectMeta{Name: "new-tenant"},
			})
			mock.orgs = []*api.GrafanaOrganization{}

			result, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(1))
			Expect(result[0].Name).To(Equal("new-tenant"))
			Expect(result[0].OrgID).To(Equal(0))
			Expect(result[0].Status).To(Equal(extensionv1alpha1.TenantOrgStatusCreate))
		})

		It("should mark orphan org as Delete", func() {
			k8s := buildFakeK8sClient() // no tenants
			mock.orgs = []*api.GrafanaOrganization{
				{Id: 5, Name: "orphan-org"},
			}

			result, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(1))
			Expect(result[0].Name).To(Equal("orphan-org"))
			Expect(result[0].OrgID).To(Equal(5))
			Expect(result[0].Status).To(Equal(extensionv1alpha1.TenantOrgStatusDelete))
		})

		It("should skip default org id=1", func() {
			k8s := buildFakeK8sClient() // no tenants
			mock.orgs = []*api.GrafanaOrganization{
				{Id: 1, Name: "Main Org."},
				{Id: 2, Name: "real-org"},
			}

			result, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			// org id=1 should be skipped; only "real-org" (orphan) should appear
			Expect(result).To(HaveLen(1))
			Expect(result[0].Name).To(Equal("real-org"))
		})

		It("should skip nil org entries", func() {
			k8s := buildFakeK8sClient() // no tenants
			mock.orgs = []*api.GrafanaOrganization{
				nil,
				{Id: 3, Name: "valid-org"},
				nil,
			}

			result, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(1))
			Expect(result[0].Name).To(Equal("valid-org"))
		})

		It("should return non-nil empty slice when both lists are empty", func() {
			k8s := buildFakeK8sClient()
			mock.orgs = []*api.GrafanaOrganization{}

			result, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).NotTo(BeNil())
			Expect(result).To(HaveLen(0))
		})

		It("should return error when apiClient is nil", func() {
			k8s := buildFakeK8sClient()
			result, err := getTenantsAndOrgs(ctx, k8s, nil)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("nil"))
			Expect(result).To(BeNil())
		})

		It("should handle mixed statuses correctly", func() {
			k8s := buildFakeK8sClient(
				mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "matched"}},
				mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "unmatched"}},
			)
			mock.orgs = []*api.GrafanaOrganization{
				{Id: 1, Name: "Main Org."},   // skipped (default)
				{Id: 2, Name: "matched"},     // Active
				{Id: 3, Name: "orphan-only"}, // Delete
			}

			result, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(3))

			statusMap := map[string]extensionv1alpha1.TenantOrgStatus{}
			orgIDMap := map[string]int{}
			for _, r := range result {
				statusMap[r.Name] = r.Status
				orgIDMap[r.Name] = r.OrgID
			}
			Expect(statusMap["matched"]).To(Equal(extensionv1alpha1.TenantOrgStatusActive))
			Expect(orgIDMap["matched"]).To(Equal(2))
			Expect(statusMap["unmatched"]).To(Equal(extensionv1alpha1.TenantOrgStatusCreate))
			Expect(orgIDMap["unmatched"]).To(Equal(0))
			Expect(statusMap["orphan-only"]).To(Equal(extensionv1alpha1.TenantOrgStatusDelete))
			Expect(orgIDMap["orphan-only"]).To(Equal(3))
		})

		It("should handle tenant name substring collision safely", func() {
			k8s := buildFakeK8sClient(
				mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "team"}},
				mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "team-alpha"}},
			)
			mock.orgs = []*api.GrafanaOrganization{
				{Id: 2, Name: "team"},
				{Id: 3, Name: "team-alpha"},
			}

			result, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(2))

			statusMap := map[string]extensionv1alpha1.TenantOrgStatus{}
			orgIDMap := map[string]int{}
			for _, r := range result {
				statusMap[r.Name] = r.Status
				orgIDMap[r.Name] = r.OrgID
			}
			// Both should be Active with correct org IDs
			Expect(statusMap["team"]).To(Equal(extensionv1alpha1.TenantOrgStatusActive))
			Expect(orgIDMap["team"]).To(Equal(2))
			Expect(statusMap["team-alpha"]).To(Equal(extensionv1alpha1.TenantOrgStatusActive))
			Expect(orgIDMap["team-alpha"]).To(Equal(3))
		})
	})

	// ---- getFolderUID tests ----
	Context("getFolderUID", Label("unit"), Label("common"), func() {
		ctx := context.Background()

		It("returns folderUID directly with empty title when set on dashboard", func() {
			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "test-dash", Namespace: "default"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					FolderUID: "my-folder-uid",
				},
			}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			uid, title, err := getFolderUID(ctx, k8s, dash)
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(Equal("my-folder-uid"))
			Expect(title).To(BeEmpty())
		})

		It("returns empty string and empty title when no folder reference provided", func() {
			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "test-dash", Namespace: "default"},
				Spec:       grafanav1beta1.GrafanaDashboardSpec{},
			}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			uid, title, err := getFolderUID(ctx, k8s, dash)
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(BeEmpty())
			Expect(title).To(BeEmpty())
		})

		It("returns folder CustomUIDOrUID and ObjectMeta.Name when FolderRef points to existing folder", func() {
			folder := &grafanav1beta1.GrafanaFolder{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-folder",
					Namespace: "grafana-ns",
				},
				Spec: grafanav1beta1.GrafanaFolderSpec{
					CustomUID: "custom-folder-uid",
				},
			}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).WithObjects(folder).Build()

			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "test-dash", Namespace: "grafana-ns"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					FolderRef: "test-folder",
				},
			}
			uid, title, err := getFolderUID(ctx, k8s, dash)
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(Equal("custom-folder-uid"))
			Expect(title).To(Equal("test-folder"))
		})

		It("returns Spec.Title when set on GrafanaFolder", func() {
			folder := &grafanav1beta1.GrafanaFolder{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-folder",
					Namespace: "grafana-ns",
				},
				Spec: grafanav1beta1.GrafanaFolderSpec{
					CustomUID: "custom-folder-uid",
					Title:     "My Custom Folder",
				},
			}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).WithObjects(folder).Build()

			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "test-dash", Namespace: "grafana-ns"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					FolderRef: "test-folder",
				},
			}
			uid, title, err := getFolderUID(ctx, k8s, dash)
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(Equal("custom-folder-uid"))
			Expect(title).To(Equal("My Custom Folder"))
		})

		It("returns ObjectMeta.Name when Spec.Title is empty", func() {
			folder := &grafanav1beta1.GrafanaFolder{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "infra-dashboards",
					Namespace: "grafana-ns",
				},
				Spec: grafanav1beta1.GrafanaFolderSpec{
					CustomUID: "infra-uid",
				},
			}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).WithObjects(folder).Build()

			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "test-dash", Namespace: "grafana-ns"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					FolderRef: "infra-dashboards",
				},
			}
			uid, title, err := getFolderUID(ctx, k8s, dash)
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(Equal("infra-uid"))
			Expect(title).To(Equal("infra-dashboards"))
		})

		It("falls back to default when FolderRef points to nonexistent folder", func() {
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "test-dash", Namespace: "default"},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					FolderRef: "nonexistent-folder",
				},
			}
			uid, title, err := getFolderUID(ctx, k8s, dash)
			Expect(err).NotTo(HaveOccurred())
			Expect(uid).To(BeEmpty())
			Expect(title).To(BeEmpty())
		})
	})

	// ---- findGrafanaInstance tests ----
	Context("findGrafanaInstance", Label("unit"), Label("common"), func() {
		ctx := context.Background()

		It("returns error when no Grafana instances exist", func() {
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).Build()
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Server: extensionv1alpha1.ServerSpec{
						Name:      "grafana",
						Namespace: "telemetry",
					},
				},
			}
			grafana := &grafanav1beta1.Grafana{}
			err := findGrafanaInstance(ctx, k8s, ext, grafana)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("no Grafana instances found"))
		})

		It("returns error when name does not match any instance", func() {
			existing := &grafanav1beta1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "other-grafana",
					Namespace: "telemetry",
				},
			}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).WithObjects(existing).Build()
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Server: extensionv1alpha1.ServerSpec{
						Name:      "my-grafana",
						Namespace: "telemetry",
					},
				},
			}
			grafana := &grafanav1beta1.Grafana{}
			err := findGrafanaInstance(ctx, k8s, ext, grafana)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not found"))
		})

		It("populates grafana pointer when matching instance found", func() {
			existing := &grafanav1beta1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "my-grafana",
					Namespace: "telemetry",
				},
			}
			k8s := crfake.NewClientBuilder().WithScheme(testHelper.GetScheme()).WithObjects(existing).Build()
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Server: extensionv1alpha1.ServerSpec{
						Name:      "my-grafana",
						Namespace: "telemetry",
					},
				},
			}
			grafana := &grafanav1beta1.Grafana{}
			err := findGrafanaInstance(ctx, k8s, ext, grafana)
			Expect(err).NotTo(HaveOccurred())
			Expect(grafana.Name).To(Equal("my-grafana"))
			Expect(grafana.Namespace).To(Equal("telemetry"))
		})
	})

	// ---- getApiClient edge tests ----
	Context("getApiClient edge cases", Label("unit"), Label("common"), func() {
		It("returns error when extension is nil", func() {
			var apiClient api.Client
			err := getApiClient(context.Background(), nil, nil, nil, &apiClient)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("extension cannot be nil"))
		})

		It("returns error when apiClient pointer is nil", func() {
			ext := &extensionv1alpha1.Grafana{}
			err := getApiClient(context.Background(), nil, nil, ext, nil)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("apiClient cannot be nil"))
		})
	})
})
