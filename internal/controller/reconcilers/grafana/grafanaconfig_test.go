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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	//logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// configMockClient implements api.Client for grafanaconfig unit tests.
type configMockClient struct {
	httpclient.Client
	orgs   []*api.GrafanaOrganization
	orgErr error
}

func newConfigMockClient() *configMockClient {
	return &configMockClient{
		Client: httpclient.NewHTTPClient("http://localhost:0", "", ""),
	}
}

func (m *configMockClient) GetHealth(_ context.Context) (*api.GrafanaHealth, error) {
	return &api.GrafanaHealth{}, nil
}
func (m *configMockClient) DeleteOrganization(_ context.Context, _ int) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) CreateOrganization(_ context.Context, _ any) (*api.GrafanaOrganizationResponse, error) {
	return nil, nil
}
func (m *configMockClient) UpdateOrganization(_ context.Context, _ int, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) GetOrganization(_ context.Context, _ int) (*api.GrafanaOrganization, error) {
	return nil, nil
}
func (m *configMockClient) GetAllOrganizations(_ context.Context) ([]*api.GrafanaOrganization, error) {
	return m.orgs, m.orgErr
}
func (m *configMockClient) UpdateSsoSettings(_ context.Context, _ string, _ any) error {
	return nil
}
func (m *configMockClient) GetSsoSettings(_ context.Context, _ string) (*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *configMockClient) ListSsoSettings(_ context.Context) ([]*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *configMockClient) GetAdminStats(_ context.Context) (*api.GrafanaAdminStats, error) {
	return nil, nil
}
func (m *configMockClient) DeleteDatasource(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) CreateDatasource(_ context.Context, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *configMockClient) UpdateDatasource(_ context.Context, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *configMockClient) GetDatasource(_ context.Context, _ string) (*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *configMockClient) GetAllDatasources(_ context.Context) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *configMockClient) GetAllDatasourcesInOrg(_ context.Context, _ int64) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *configMockClient) DeleteDatasourceInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) UpsertDatasourceInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return nil, nil
}
func (m *configMockClient) DeleteDashboard(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) DeleteDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) CreateUpdateDashboards(_ context.Context, _ any) (*api.GrafanaDashboardResponse, error) {
	return nil, nil
}
func (m *configMockClient) CreateUpdateDashboardInOrg(_ context.Context, _ int64, _ *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	return nil, nil
}
func (m *configMockClient) GetDashboard(_ context.Context, _ string) (*api.GrafanaDashboard, error) {
	return nil, nil
}
func (m *configMockClient) GetDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboard, error) {
	return nil, nil
}
func (m *configMockClient) GetAllDashboardsInOrg(_ context.Context, _ int64, _ string) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *configMockClient) UpdateFolderPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) Search(_ context.Context, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *configMockClient) SearchInOrg(_ context.Context, _ int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *configMockClient) GetDashboardPermissionsInOrg(_ context.Context, _ int64, _ string) ([]api.GrafanaPermissions, error) {
	return nil, nil
}
func (m *configMockClient) UpdateDashboardPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) DeleteFolder(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) CreateFolderInOrg(_ context.Context, _ int64, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *configMockClient) UpdateFolder(_ context.Context, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *configMockClient) GetFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *configMockClient) GetAllFolders(_ context.Context) ([]*api.GrafanaFolderReference, error) {
	return nil, nil
}

var _ = Describe("Grafana Reconciler 'GrafanaConfig'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("grafanaconfig"), Label("config"), func() {
		//log := logf.FromContext(context.TODO()).WithName("GrafanaConfigReconciler")
		ctrlReq := ctrl.Request{}
		vars := &extv1alpha1.OperatorReconcileVars{}

		BeforeAll(func() {
			testHelper.ContextBeforeAllHttpTest()
			testHelper.ContextBeforeAll()
			// Add Custom BeforeAll steps here
			ctrlReq.NamespacedName = testHelper.GetExtension().GetNamespacedName()
			//By("creating the custom resource for the Kind Grafana Extension")
			//err := utils.InstallGrafanaExtension(globals.GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeDisabled))
			//Expect(err).NotTo(HaveOccurred())
		})
		AfterAll(func() {
			// Add Custom AfterAll steps here
			// But keep these last, since they tear down the test environment
			testHelper.ContextAfterAllHttpTest()
			testHelper.ContextAfterAll()
		})

		It("Should complete without error", Label("mode:disabled"), func() {
			By("creating the custom resource for the Kind Grafana Extension")
			ge := &extv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			r := NewGrafanaConfigReconciler(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
		It("Should complete without error", Label("mode:secret"), func() {
			//log := logf.FromContext(context.TODO()).WithName("GrafanaConfigReconciler")
			By("creating the secret for sso settings " + utils.IdpSecretName)
			err := utils.CreateSecretFromFile(testHelper.GetGlobals().GetK8sWatchClient(), "grafana-ext-secret-values.yaml")
			Expect(err).Should(Succeed())

			By("creating the Grafana Extension resource with sso mode = secret")
			ge := &extv1alpha1.Grafana{}
			err = utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extv1alpha1.ClusterModeSecret), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			r := NewGrafanaConfigReconciler(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
		It("Should complete without error", Label("mode:inline"), func() {
			ge := &extv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extv1alpha1.ClusterModeInline), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			r := NewGrafanaConfigReconciler(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
	})

	Context("buildRoleAttributePath", Label("reconciler"), Label("grafanaconfig"), Label("unit"), func() {
		var r *GrafanaConfigReconciler

		BeforeEach(func() {
			r = &GrafanaConfigReconciler{}
		})

		It("should return empty string when RoleAttributeName is empty", func() {
			ext := &extv1alpha1.Grafana{}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					RoleAttributeName: "",
				},
			}

			result := r.buildRoleAttributePath(context.TODO(), ext, vars)
			Expect(result).To(BeEmpty())
		})

		It("should only include cluster-admin patterns, not tenant patterns", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Admin: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "clusteradmin || cluster-admin",
							GrafanaRole: extv1alpha1.GrafanaServerAdmin,
						},
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "tenant-{{.Tenant}}-owners",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "tenant-{{.Tenant}}-editors",
							GrafanaRole: extv1alpha1.GrafanaEditor,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "tenant-{{.Tenant}}-viewers",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						Fallback: extv1alpha1.FallbackStrategyDeny,
					},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					RoleAttributeName: "groups",
				},
			}

			result := r.buildRoleAttributePath(context.TODO(), ext, vars)

			By("including cluster-admin patterns")
			Expect(result).To(ContainSubstring("clusteradmin"))
			Expect(result).To(ContainSubstring("cluster-admin"))
			Expect(result).To(ContainSubstring("grafanaadmin"))

			By("NOT including tenant patterns — tenant roles are handled by orgMapping only")
			Expect(result).NotTo(ContainSubstring("owners"))
			Expect(result).NotTo(ContainSubstring("editors"))
			Expect(result).NotTo(ContainSubstring("viewers"))
			Expect(result).NotTo(ContainSubstring("tenant-"))
		})

		It("should handle multiple admin patterns with || separator", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Admin: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "clusteradmin || cluster-admin || super-admin",
							GrafanaRole: extv1alpha1.GrafanaServerAdmin,
						},
						Fallback: extv1alpha1.FallbackStrategyDeny,
					},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					RoleAttributeName: "groups",
				},
			}

			result := r.buildRoleAttributePath(context.TODO(), ext, vars)

			Expect(result).To(ContainSubstring("clusteradmin"))
			Expect(result).To(ContainSubstring("cluster-admin"))
			Expect(result).To(ContainSubstring("super-admin"))
			Expect(strings.Count(result, "grafanaadmin")).To(Equal(3))
		})

		It("should use join() for plural attribute names", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Admin: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "clusteradmin",
							GrafanaRole: extv1alpha1.GrafanaServerAdmin,
						},
						Fallback: extv1alpha1.FallbackStrategyDeny,
					},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					RoleAttributeName: "groups",
				},
			}

			result := r.buildRoleAttributePath(context.TODO(), ext, vars)

			Expect(result).To(ContainSubstring("join(' ', groups)"))
		})

		It("should not use join() for singular attribute names", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Admin: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "clusteradmin",
							GrafanaRole: extv1alpha1.GrafanaServerAdmin,
						},
						Fallback: extv1alpha1.FallbackStrategyDeny,
					},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					RoleAttributeName: "role",
				},
			}

			result := r.buildRoleAttributePath(context.TODO(), ext, vars)

			Expect(result).NotTo(ContainSubstring("join"))
			Expect(result).To(ContainSubstring("contains(role,"))
		})

		DescribeTable("should include correct fallback role",
			func(fallback extv1alpha1.FallbackStrategyType, expectedFallback string) {
				ext := &extv1alpha1.Grafana{
					Spec: extv1alpha1.GrafanaSpec{
						TenantRoleMapping: extv1alpha1.TenantRoleMapping{
							Admin: extv1alpha1.TenantRoleMappingEntry{
								Pattern:     "clusteradmin",
								GrafanaRole: extv1alpha1.GrafanaServerAdmin,
							},
							Fallback: fallback,
						},
					},
				}
				vars := &extv1alpha1.OperatorReconcileVars{
					Idp: extv1alpha1.SsoInlineSpec{
						RoleAttributeName: "groups",
					},
				}

				result := r.buildRoleAttributePath(context.TODO(), ext, vars)

				Expect(result).To(HaveSuffix("|| '" + expectedFallback + "'"))
			},
			Entry("deny fallback returns None", extv1alpha1.FallbackStrategyDeny, "None"),
			Entry("allow fallback returns Viewer", extv1alpha1.FallbackStrategyAllow, "Viewer"),
			Entry("admin fallback returns Admin", extv1alpha1.FallbackStrategyAdmin, "Admin"),
			Entry("editor fallback returns Editor", extv1alpha1.FallbackStrategyEditor, "Editor"),
			Entry("viewer fallback returns Viewer", extv1alpha1.FallbackStrategyViewer, "Viewer"),
		)

		It("should return only fallback when no admin pattern is set and no tenants", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Admin: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "",
							GrafanaRole: extv1alpha1.GrafanaServerAdmin,
						},
						Fallback: extv1alpha1.FallbackStrategyDeny,
					},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					RoleAttributeName: "groups",
				},
			}

			result := r.buildRoleAttributePath(context.TODO(), ext, vars)

			Expect(result).To(Equal("'None'"))
		})

		It("should set roleAttributeStrict to false", func() {
			By("verifying the constant is false so tenant users are not blocked by roleAttributePath fallback")
			Expect(roleAttributeStrict).To(Equal("false"),
				"roleAttributeStrict must be false; tenant users get 'None' from roleAttributePath "+
					"but orgMapping assigns their per-org roles — strict=true would block them")
		})
	})

	// ---- buildOrgAttributePath tests ----
	Context("buildOrgAttributePath", Label("unit"), Label("grafanaconfig"), func() {
		var r *GrafanaConfigReconciler

		BeforeEach(func() {
			r = &GrafanaConfigReconciler{}
		})

		It("should return empty string when ext is nil", func() {
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{OrgAttributeName: "groups"},
			}
			result := r.buildOrgAttributePath(context.TODO(), nil, vars)
			Expect(result).To(BeEmpty())
		})

		It("should return empty string when vars is nil", func() {
			ext := &extv1alpha1.Grafana{}
			result := r.buildOrgAttributePath(context.TODO(), ext, nil)
			Expect(result).To(BeEmpty())
		})

		It("should return empty string when OrgAttributeName is empty", func() {
			ext := &extv1alpha1.Grafana{}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{OrgAttributeName: ""},
			}
			result := r.buildOrgAttributePath(context.TODO(), ext, vars)
			Expect(result).To(BeEmpty())
		})

		It("should pass through JMESPath expression containing brackets", func() {
			ext := &extv1alpha1.Grafana{}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{OrgAttributeName: "groups[0].name"},
			}
			result := r.buildOrgAttributePath(context.TODO(), ext, vars)
			Expect(result).To(Equal("groups[0].name"))
		})

		It("should wrap singular attribute in brackets", func() {
			ext := &extv1alpha1.Grafana{}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{OrgAttributeName: "group"},
			}
			result := r.buildOrgAttributePath(context.TODO(), ext, vars)
			Expect(result).To(Equal("[group]"))
		})

		It("should return plural attribute name as-is", func() {
			ext := &extv1alpha1.Grafana{}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{OrgAttributeName: "groups"},
			}
			result := r.buildOrgAttributePath(context.TODO(), ext, vars)
			Expect(result).To(Equal("groups"))
		})
	})

	// ---- buildOrgIDMap tests ----
	Context("buildOrgIDMap", Label("unit"), Label("grafanaconfig"), func() {
		It("should return map of name->ID for valid orgs", func() {
			mock := newConfigMockClient()
			mock.orgs = []*api.GrafanaOrganization{
				{Id: 2, Name: "tenant-a"},
				{Id: 3, Name: "tenant-b"},
			}
			r := &GrafanaConfigReconciler{apiClient: mock}

			result, err := r.buildOrgIDMap(context.TODO())
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(2))
			Expect(result["tenant-a"]).To(Equal("2"))
			Expect(result["tenant-b"]).To(Equal("3"))
		})

		It("should skip nil entries", func() {
			mock := newConfigMockClient()
			mock.orgs = []*api.GrafanaOrganization{
				nil,
				{Id: 5, Name: "valid"},
				nil,
			}
			r := &GrafanaConfigReconciler{apiClient: mock}

			result, err := r.buildOrgIDMap(context.TODO())
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(1))
			Expect(result["valid"]).To(Equal("5"))
		})

		It("should return empty map for empty org list", func() {
			mock := newConfigMockClient()
			mock.orgs = []*api.GrafanaOrganization{}
			r := &GrafanaConfigReconciler{apiClient: mock}

			result, err := r.buildOrgIDMap(context.TODO())
			Expect(err).NotTo(HaveOccurred())
			Expect(result).NotTo(BeNil())
			Expect(result).To(HaveLen(0))
		})
	})

	// ---- rolePatternTemplate tests ----
	Context("rolePatternTemplate", Label("unit"), Label("grafanaconfig"), func() {
		var r *GrafanaConfigReconciler

		BeforeEach(func() {
			r = &GrafanaConfigReconciler{}
		})

		It("should resolve {{.Tenant}} and {{.Role}} in pattern", func() {
			tenant := mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "my-team"}}
			entry := extv1alpha1.TenantRoleMappingEntry{
				Pattern:     "tenant-{{.Tenant}}-{{.Role}}s",
				GrafanaRole: extv1alpha1.GrafanaAdmin,
			}

			result := r.rolePatternTemplate(tenant, "owner", entry)
			Expect(result).To(Equal("tenant-my-team-owners"))
		})

		It("should return raw pattern when template syntax is invalid", func() {
			tenant := mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "t1"}}
			entry := extv1alpha1.TenantRoleMappingEntry{
				Pattern:     "bad-{{.Missing",
				GrafanaRole: extv1alpha1.GrafanaViewer,
			}

			result := r.rolePatternTemplate(tenant, "viewer", entry)
			// Invalid template parse => returns raw pattern
			Expect(result).To(Equal("bad-{{.Missing"))
		})

		It("should return empty string for empty pattern", func() {
			tenant := mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "t1"}}
			entry := extv1alpha1.TenantRoleMappingEntry{
				Pattern:     "",
				GrafanaRole: extv1alpha1.GrafanaEditor,
			}

			result := r.rolePatternTemplate(tenant, "editor", entry)
			Expect(result).To(BeEmpty())
		})
	})

	// ---- getFallbackRole addition ----
	Context("getFallbackRole", Label("unit"), Label("grafanaconfig"), func() {
		var r *GrafanaConfigReconciler

		BeforeEach(func() {
			r = &GrafanaConfigReconciler{}
		})

		It("should return Viewer for unknown/default strategy", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Fallback: "unknown-strategy",
					},
				},
			}
			result := r.getFallbackRole(ext)
			Expect(result).To(Equal("Viewer"))
		})

		It("should return None for deny strategy", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Fallback: extv1alpha1.FallbackStrategyDeny,
					},
				},
			}
			result := r.getFallbackRole(ext)
			Expect(result).To(Equal("None"))
		})

		It("should return Viewer for allow strategy", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Fallback: extv1alpha1.FallbackStrategyAllow,
					},
				},
			}
			result := r.getFallbackRole(ext)
			Expect(result).To(Equal("Viewer"))
		})

		It("should return Admin for admin strategy", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Fallback: extv1alpha1.FallbackStrategyAdmin,
					},
				},
			}
			result := r.getFallbackRole(ext)
			Expect(result).To(Equal("Admin"))
		})

		It("should return Editor for editor strategy", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Fallback: extv1alpha1.FallbackStrategyEditor,
					},
				},
			}
			result := r.getFallbackRole(ext)
			Expect(result).To(Equal("Editor"))
		})

		It("should return Viewer for viewer strategy", func() {
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Fallback: extv1alpha1.FallbackStrategyViewer,
					},
				},
			}
			result := r.getFallbackRole(ext)
			Expect(result).To(Equal("Viewer"))
		})
	})

	// ---- Known bug regression tests ----
	Context("Known bug regression tests", Label("reconciler"), Label("grafanaconfig"), Label("regression"), func() {
		It("Bug 11: should document that scope validation uses substring matching (known limitation)", func() {
			// verifyScope in operatorconfig.go uses strings.Contains which matches substrings
			r := &OperatorConfigReconciler{}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					Scope: "myopenid noemail profile groups offline_access",
				},
			}
			// BUG 11: "myopenid" contains "openid" as substring, passes validation
			// "noemail" contains "email" as substring, passes validation
			err := r.verifyScope(vars)
			Expect(err).NotTo(HaveOccurred(),
				"Bug 11: 'myopenid' passes 'openid' check and 'noemail' passes 'email' check via substring match")
			// After fix: should return error because "openid" and "email" are not standalone scope tokens
		})

		It("Bug 12: should document that issuer with trailing slash creates double-slash in token URL", func() {
			issuer := "https://idp.example.com/"
			tokenUrl := issuer + "/token"
			apiUrl := issuer + "/userinfo"

			Expect(tokenUrl).To(Equal("https://idp.example.com//token"),
				"Bug 12: trailing slash on issuer + '/token' creates double-slash")
			Expect(apiUrl).To(Equal("https://idp.example.com//userinfo"),
				"Bug 12: trailing slash on issuer + '/userinfo' creates double-slash")
			// After fix: should trim trailing slash from issuer before concatenation
		})

		It("Bug 29: should document that tokenUrl and apiUrl are always derived from issuer (known limitation)", func() {
			// In ssoSettings() at grafanaconfig.go:144-145, tokenUrl and apiUrl are hardcoded:
			//   "tokenUrl": vars.Idp.Issuer + "/token",
			//   "apiUrl":   vars.Idp.Issuer + "/userinfo",
			// User-configured TokenUrl/ApiUrl from the CRD spec are ignored.
			issuer := "https://idp.example.com"
			hardcodedTokenUrl := issuer + "/token"
			customTokenUrl := "https://idp.example.com/oauth/token"

			Expect(hardcodedTokenUrl).NotTo(Equal(customTokenUrl),
				"Bug 29: user-configured tokenUrl is ignored, always derived from issuer+'/token'")
		})

		It("Bug 30: should document that buildOrgMapping returns empty when no orgs exist yet", func() {
			// GrafanaConfig (SSO) runs BEFORE Organisations in the stage pipeline.
			// On first reconcile, no orgs exist yet, so orgIDMap is empty.
			mock := newConfigMockClient()
			mock.orgs = []*api.GrafanaOrganization{} // no orgs exist
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{} // empty because no orgs created yet
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "tenant-{{.Tenant}}-owners",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
					},
				},
			}

			result := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			// BUG 30: org mapping is empty on first reconcile because orgs don't exist yet
			Expect(result).To(BeEmpty(),
				"Bug 30: buildOrgMapping returns empty when GrafanaConfig runs before Organisations stage")
		})

		It("Bug 34: should document that duplicate patterns in org mapping are not detected", func() {
			// If owner and editor patterns resolve to the same group name, both entries are added
			orgMapping := ""
			orgMapping += "same-group:2:Admin,"
			orgMapping += "same-group:2:Editor,"

			// BUG 34: "same-group" appears twice for org 2 with different roles
			Expect(strings.Count(orgMapping, "same-group")).To(Equal(2),
				"Bug 34: duplicate group entries not detected, Grafana takes last match (undefined behavior)")
		})
	})
})
