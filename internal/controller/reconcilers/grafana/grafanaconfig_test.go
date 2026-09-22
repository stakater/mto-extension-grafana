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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	mtocommon "github.com/stakater-ab/tenant-operator/api/common"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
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
func (m *configMockClient) DeleteOrganization(_ context.Context, _ int64) (*api.GrafanaDefaultResponse, error) {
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
func (m *configMockClient) GetDashboardFullInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboardFull, error) {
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
func (m *configMockClient) DeleteFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return nil, nil
}
func (m *configMockClient) CreateFolderInOrg(_ context.Context, _ int64, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *configMockClient) UpdateFolder(_ context.Context, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *configMockClient) UpdateFolderInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *configMockClient) GetFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaFolder, error) {
	return nil, nil
}
func (m *configMockClient) GetAllFolders(_ context.Context) ([]*api.GrafanaFolderReference, error) {
	return nil, nil
}
func (m *configMockClient) GetAllUsers(_ context.Context) ([]*api.GrafanaUser, error) {
	return nil, nil
}
func (m *configMockClient) GetUserOrgs(_ context.Context, _ int64) ([]*api.GrafanaUserOrgMembership, error) {
	return nil, nil
}
func (m *configMockClient) AddUserToOrg(_ context.Context, _ int64, _, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *configMockClient) UpdateUserRoleInOrg(_ context.Context, _, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *configMockClient) SetUserUsingOrg(_ context.Context, _, _ int64) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}

var _ = Describe("Grafana Reconciler 'GrafanaConfig'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("grafanaconfig"), Label("config"), func() {
		//log := logf.FromContext(context.TODO()).WithName("GrafanaConfigReconciler")
		ctrlReq := ctrl.Request{}
		vars := &extv1alpha1.OperatorReconcileVars{}

		BeforeAll(func() {
			ResetApiClientCache()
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

			r := NewGrafanaConfigReconciler(reconcilers.ReconcilerDeps{Client: testHelper.GetGlobals().GetK8sWatchClient(), APIReader: testHelper.GetGlobals().GetK8sWatchClient()})
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
		It("Should complete without error", Label("mode:secret"), func() {
			By("creating the secret for sso settings " + utils.IdpSecretName)
			err := utils.CreateSecretFromFile(testHelper.GetGlobals().GetK8sWatchClient(), "grafana-ext-secret-values.yaml")
			Expect(err).Should(Succeed())

			By("creating the Grafana Extension resource with sso mode = secret")
			ge := &extv1alpha1.Grafana{}
			err = utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extv1alpha1.ClusterModeSecret), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			By("populating vars.Idp as the OperatorConfig stage would for secret mode")
			secretVars := &extv1alpha1.OperatorReconcileVars{}
			secretVars.Idp = extv1alpha1.SsoInlineSpec{
				Issuer:            utils.IdpURL,
				ClientID:          utils.ClientId,
				ClientSecret:      utils.ClientSecret,
				RedirectURI:       utils.RedirectURI,
				Scope:             "openid email profile groups offline_access",
				OrgAttributeName:  "groups",
				RoleAttributeName: "groups",
				AuthUrl:           utils.IdpURL + "/dex/auth",
				TokenUrl:          utils.IdpURL + "/dex/token",
				ApiUrl:            utils.IdpURL + "/dex/api",
			}

			r := NewGrafanaConfigReconciler(reconcilers.ReconcilerDeps{Client: testHelper.GetGlobals().GetK8sWatchClient(), APIReader: testHelper.GetGlobals().GetK8sWatchClient()})
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, secretVars, testHelper.GetScheme(), ctrlReq)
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

			r := NewGrafanaConfigReconciler(reconcilers.ReconcilerDeps{Client: testHelper.GetGlobals().GetK8sWatchClient(), APIReader: testHelper.GetGlobals().GetK8sWatchClient()})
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

		DescribeTable("drops admin alternatives that would break the JMESPath literal and keeps the valid ones",
			func(pattern, dropped string) {
				ext := &extv1alpha1.Grafana{
					Spec: extv1alpha1.GrafanaSpec{
						TenantRoleMapping: extv1alpha1.TenantRoleMapping{
							Admin: extv1alpha1.TenantRoleMappingEntry{
								Pattern:     pattern,
								GrafanaRole: extv1alpha1.GrafanaServerAdmin,
							},
						},
					},
				}
				vars := &extv1alpha1.OperatorReconcileVars{
					Idp: extv1alpha1.SsoInlineSpec{RoleAttributeName: "groups"},
				}

				result := r.buildRoleAttributePath(context.TODO(), ext, vars)

				Expect(result).To(ContainSubstring("'clusteradmin'"))
				Expect(result).NotTo(ContainSubstring(dropped))
			},
			Entry("template syntax is never rendered for admin, so it is dropped rather than sent as a dead literal",
				"{{ .Tenant | upper }}-admins || clusteradmin", "{{"),
			Entry("a single quote would terminate the JMESPath string",
				"O'Brien-admins || clusteradmin", "O'Brien"),
			Entry("a backslash would escape inside the JMESPath string",
				`domain\admins || clusteradmin`, `domain\admins`),
		)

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

	// ---- buildOrgIDMapFromVars tests ----
	Context("buildOrgIDMapFromVars", Label("unit"), Label("grafanaconfig"), func() {
		It("should return map of name->ID for valid orgs from vars", func() {
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					{Name: "tenant-a", OrgID64: 2},
					{Name: "tenant-b", OrgID64: 3},
				},
			}

			result := buildOrgIDMapFromVars(vars)
			Expect(result).To(HaveLen(2))
			Expect(result["tenant-a"]).To(Equal("2"))
			Expect(result["tenant-b"]).To(Equal("3"))
		})

		It("should skip nil entries", func() {
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					nil,
					{Name: "valid", OrgID64: 5},
					nil,
				},
			}

			result := buildOrgIDMapFromVars(vars)
			Expect(result).To(HaveLen(1))
			Expect(result["valid"]).To(Equal("5"))
		})

		It("should skip orgs with OrgID64 <= 0", func() {
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					{Name: "zero-id", OrgID64: 0},
					{Name: "negative-id", OrgID64: -1},
					{Name: "valid", OrgID64: 7},
				},
			}

			result := buildOrgIDMapFromVars(vars)
			Expect(result).To(HaveLen(1))
			Expect(result["valid"]).To(Equal("7"))
		})

		It("should return empty map for empty org list", func() {
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{},
			}

			result := buildOrgIDMapFromVars(vars)
			Expect(result).NotTo(BeNil())
			Expect(result).To(HaveLen(0))
		})

		It("should return empty map when Organisations is nil", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}

			result := buildOrgIDMapFromVars(vars)
			Expect(result).NotTo(BeNil())
			Expect(result).To(HaveLen(0))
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

	// ---- Regression tests ----
	Context("Regression tests", Label("reconciler"), Label("grafanaconfig"), Label("regression"), func() {
		It("should document that scope validation uses substring matching (known limitation)", func() {
			// verifyScope in operatorconfig.go uses strings.Contains which matches substrings
			r := &OperatorConfigReconciler{}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					Scope: "myopenid noemail profile groups offline_access",
				},
			}
			// "myopenid" contains "openid" as substring, passes validation
			// "noemail" contains "email" as substring, passes validation
			err := r.verifyScope(vars)
			Expect(err).NotTo(HaveOccurred(),
				"'myopenid' passes 'openid' check and 'noemail' passes 'email' check via substring match")
			// After fix: should return error because "openid" and "email" are not standalone scope tokens
		})

		It("should document that issuer with trailing slash creates double-slash in token URL", func() {
			issuer := "https://idp.example.com/"
			tokenUrl := issuer + "/token"
			apiUrl := issuer + "/userinfo"

			Expect(tokenUrl).To(Equal("https://idp.example.com//token"),
				"trailing slash on issuer + '/token' creates double-slash")
			Expect(apiUrl).To(Equal("https://idp.example.com//userinfo"),
				"trailing slash on issuer + '/userinfo' creates double-slash")
			// After fix: should trim trailing slash from issuer before concatenation
		})

		It("should document that tokenUrl and apiUrl are always derived from issuer (known limitation)", func() {
			// In ssoSettings() at grafanaconfig.go:144-145, tokenUrl and apiUrl are hardcoded:
			//   "tokenUrl": vars.Idp.Issuer + "/token",
			//   "apiUrl":   vars.Idp.Issuer + "/userinfo",
			// User-configured TokenUrl/ApiUrl from the CRD spec are ignored.
			issuer := "https://idp.example.com"
			hardcodedTokenUrl := issuer + "/token"
			customTokenUrl := "https://idp.example.com/oauth/token"

			Expect(hardcodedTokenUrl).NotTo(Equal(customTokenUrl),
				"user-configured tokenUrl is ignored, always derived from issuer+'/token'")
		})

		It("buildOrgIDMapFromVars builds correct map from vars", func() {
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					{Name: "tenant-a", OrgID64: 2},
					{Name: "tenant-b", OrgID64: 3},
				},
			}
			orgIDMap := buildOrgIDMapFromVars(vars)
			Expect(orgIDMap).To(HaveLen(2))
			Expect(orgIDMap["tenant-a"]).To(Equal("2"))
			Expect(orgIDMap["tenant-b"]).To(Equal("3"))
		})

		It("buildOrgIDMapFromVars skips nil and zero-ID orgs", func() {
			vars := &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					nil,
					{Name: "valid", OrgID64: 5},
					{Name: "zero-id", OrgID64: 0},
					{Name: "negative", OrgID64: -1},
				},
			}
			orgIDMap := buildOrgIDMapFromVars(vars)
			Expect(orgIDMap).To(HaveLen(1))
			Expect(orgIDMap["valid"]).To(Equal("5"))
		})

		It("buildOrgIDMapFromVars returns empty map for nil Organisations", func() {
			vars := &extv1alpha1.OperatorReconcileVars{Organisations: nil}
			orgIDMap := buildOrgIDMapFromVars(vars)
			Expect(orgIDMap).NotTo(BeNil())
			Expect(orgIDMap).To(BeEmpty())
		})

		It("ssoSettings does NOT call GetAllOrganizations", func() {
			// The fix replaces r.buildOrgIDMap(ctx) (which calls GetAllOrganizations)
			// with buildOrgIDMapFromVars(vars). If the old code path were still used,
			// the sentinel error from the mock would propagate and fail ssoSettings.
			mock := newConfigMockClient()
			mock.orgErr = fmt.Errorf("SENTINEL: GetAllOrganizations should not be called")
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					Sso: extv1alpha1.SsoSpec{Mode: extv1alpha1.ClusterModeInline},
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{
				Idp: extv1alpha1.SsoInlineSpec{
					OrgAttributeName:  "groups",
					RoleAttributeName: "groups",
				},
				Organisations: []*extv1alpha1.TenantOrg{
					{Name: testHelper.GetTenantName(), OrgID64: 2},
				},
			}
			// ssoSettings will call GetSsoSettings which returns nil from mock —
			// that's fine, it initializes a default. The key assertion is that
			// it does NOT call GetAllOrganizations (which would return the sentinel error).
			err := r.ssoSettings(context.TODO(), cr, vars)
			// ssoSettings may return nil (no orgMapping for test tenant if pattern is empty)
			// or an SSO update error — but it must NOT return the sentinel error.
			if err != nil {
				Expect(err.Error()).NotTo(ContainSubstring("SENTINEL"),
					"ssoSettings must not call GetAllOrganizations")
			}
		})

		It("should deduplicate org mapping when owner and editor patterns resolve to the same group", func() {
			// When owner and editor patterns both resolve to "same-group" for the same org,
			// Admin (owner) outranks Editor; the duplicate editor entry is skipped.
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			// "mytenant" already exists in the test env (created by ContextBeforeAll)
			orgIDMap := map[string]string{testHelper.GetTenantName(): "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group", // duplicate pattern
							GrafanaRole: extv1alpha1.GrafanaEditor,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "viewer-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			// "same-group" must appear exactly once (the owner entry wins)
			Expect(strings.Count(result, "same-group")).To(Equal(1),
				"duplicate pattern+orgID pair should be deduplicated")
			Expect(result).To(ContainSubstring("same-group:2:Admin"),
				"the highest-ranked role (Admin from owner) should be kept")
			Expect(result).NotTo(ContainSubstring("same-group:2:Editor"),
				"the duplicate Editor mapping should be skipped")
			Expect(result).To(ContainSubstring("viewer-group:2:Viewer"),
				"non-duplicate patterns should still appear")
		})

		It("should emit one org mapping entry per || alternative in a tenant role pattern", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			tenantName := testHelper.GetTenantName()
			orgIDMap := map[string]string{tenantName: "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "dlg-{{ .Tenant | upper }}-owner || dlg-{{ .Tenant }}-owner",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "dlg-{{ .Tenant }}-viewer",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal(
				"dlg-" + strings.ToUpper(tenantName) + "-owner:2:Admin," +
					"dlg-" + tenantName + "-owner:2:Admin," +
					"dlg-" + tenantName + "-viewer:2:Viewer"))
		})

		It("should not deny a mapping when || alternatives of one role render identically under deny strategy", func() {
			// lower and plain collide on a lower-case name; deny must not blank them.
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			tenantName := testHelper.GetTenantName()
			orgIDMap := map[string]string{tenantName: "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "dlg-{{ .Tenant | lower }}-owner || dlg-{{ .Tenant }}-owner",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						TieBreakStrategy: extv1alpha1.TieBreakStrategyFallback,
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(tenantName).To(Equal(strings.ToLower(tenantName)),
				"fixture must be lower case, or lower and plain do not collide")
			Expect(result).To(Equal("dlg-" + tenantName + "-owner:2:Admin"))
		})

		DescribeTable("resolves a cross-role collision between alternatives per tieBreakStrategy",
			func(strategy extv1alpha1.TieBreakStrategyType, expected string) {
				mock := newConfigMockClient()
				r := &GrafanaConfigReconciler{
					client:    testHelper.GetGlobals().GetK8sWatchClient(),
					apiClient: mock,
				}
				tenantName := testHelper.GetTenantName()
				orgIDMap := map[string]string{tenantName: "2"}
				ext := &extv1alpha1.Grafana{
					Spec: extv1alpha1.GrafanaSpec{
						TenantRoleMapping: extv1alpha1.TenantRoleMapping{
							Owner: extv1alpha1.TenantRoleMappingEntry{
								Pattern:     "shared-{{ .Tenant }} || dlg-{{ .Tenant }}-owner",
								GrafanaRole: extv1alpha1.GrafanaAdmin,
							},
							Editor: extv1alpha1.TenantRoleMappingEntry{
								Pattern:     "shared-{{ .Tenant }}",
								GrafanaRole: extv1alpha1.GrafanaEditor,
							},
							Viewer: extv1alpha1.TenantRoleMappingEntry{
								Pattern:     "dlg-{{ .Tenant }}-viewer",
								GrafanaRole: extv1alpha1.GrafanaViewer,
							},
							TieBreakStrategy: strategy,
						},
					},
				}

				result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(Equal(strings.ReplaceAll(expected, "<t>", tenantName)))
			},
			Entry("highest keeps Admin for the shared group; the owner's other spelling is untouched",
				extv1alpha1.TieBreakStrategyHighest,
				"shared-<t>:2:Admin,dlg-<t>-owner:2:Admin,dlg-<t>-viewer:2:Viewer"),
			Entry("lowest gives the two owner spellings different Grafana roles",
				extv1alpha1.TieBreakStrategyLowest,
				"shared-<t>:2:Editor,dlg-<t>-owner:2:Admin,dlg-<t>-viewer:2:Viewer"),
			Entry("deny drops only the shared group; the owner's other spelling survives",
				extv1alpha1.TieBreakStrategyFallback,
				"dlg-<t>-owner:2:Admin,dlg-<t>-viewer:2:Viewer"),
		)

		It("drops a role whose every alternative is broken and keeps the other roles", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}
			tenantName := testHelper.GetTenantName()
			orgIDMap := map[string]string{tenantName: "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "bad-{{ .Missing || dlg-{{ .Nope }}-owner",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "tenant-{{ .Tenant }}-{{ .Role }}s",
							GrafanaRole: extv1alpha1.GrafanaEditor,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "tenant-{{ .Tenant }}-{{ .Role }}s",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("tenant-" + tenantName + "-editors:2:Editor,tenant-" + tenantName + "-viewers:2:Viewer"))
		})

		It("emits tenants in name order and maps a static alternative into every tenant org", func() {
			ctx := context.TODO()
			k8s := testHelper.GetGlobals().GetK8sWatchClient()
			for _, name := range []string{"zz-sort-tenant", "aa-sort-tenant"} {
				ten := &mto.Tenant{
					ObjectMeta: metav1.ObjectMeta{Name: name},
					Spec: mto.TenantSpec{
						AccessControl: mto.AccessControl{Owners: mtocommon.Members{Users: []string{"owner1"}}},
					},
				}
				DeferCleanup(func() { Expect(client.IgnoreNotFound(k8s.Delete(ctx, ten))).To(Succeed()) })
				Expect(k8s.Create(ctx, ten)).To(Succeed())
			}

			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{client: k8s, apiClient: mock}
			tenantName := testHelper.GetTenantName()
			orgIDMap := map[string]string{"zz-sort-tenant": "9", tenantName: "2", "aa-sort-tenant": "7"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "platform-admins || tenant-{{ .Tenant }}-{{ .Role }}s",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
					},
				},
			}

			result, err := r.buildOrgMapping(ctx, ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			// The dedup key is (group, orgID), so the static group repeats per org.
			Expect(result).To(Equal(
				"platform-admins:7:Admin,tenant-aa-sort-tenant-owners:7:Admin," +
					"platform-admins:2:Admin,tenant-" + tenantName + "-owners:2:Admin," +
					"platform-admins:9:Admin,tenant-zz-sort-tenant-owners:9:Admin"))
		})

		It("should keep all distinct patterns for one org", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			// Use the existing "mytenant" from the test environment
			orgIDMap := map[string]string{testHelper.GetTenantName(): "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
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
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			// All three patterns are distinct, so all should appear
			Expect(strings.Count(result, testHelper.GetTenantName())).To(Equal(3),
				"distinct patterns for the same org should all appear")
		})

		It("should deduplicate when all three roles resolve to the same pattern", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "5"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaEditor,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(strings.Count(result, "all-roles-group")).To(Equal(1),
				"triple-duplicate pattern should appear only once")
			Expect(result).To(Equal("all-roles-group:5:Admin"),
				"highest-ranked role (Admin) should survive deduplication")
		})

		It("should default to highest strategy when tieBreakStrategy is empty", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "viewer-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						// TieBreakStrategy intentionally omitted
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("same-group:2:Admin,viewer-group:2:Viewer"),
				"empty strategy should default to highest, replacing first-seen Viewer with Admin")
		})

		It("should keep the higher role with highest strategy when owner has lower role than editor", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "viewer-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						TieBreakStrategy: extv1alpha1.TieBreakStrategyHighest,
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("same-group:2:Admin,viewer-group:2:Viewer"),
				"highest strategy should keep Admin over Viewer")
		})

		It("should keep the lower role with lowest strategy", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaEditor,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "viewer-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						TieBreakStrategy: extv1alpha1.TieBreakStrategyLowest,
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("same-group:2:Editor,viewer-group:2:Viewer"),
				"lowest strategy should keep Editor over Admin")
		})

		It("should keep the lowest role when all three patterns match with lowest strategy", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "5"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaEditor,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						TieBreakStrategy: extv1alpha1.TieBreakStrategyLowest,
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("all-roles-group:5:Viewer"),
				"lowest strategy should keep Viewer when all three resolve to same pattern")
		})

		It("should remove conflicting entries with deny strategy", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaEditor,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "viewer-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						TieBreakStrategy: extv1alpha1.TieBreakStrategyFallback,
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).NotTo(ContainSubstring("same-group"),
				"deny strategy should remove all entries for conflicting pattern")
			Expect(result).To(Equal("viewer-group:2:Viewer"),
				"non-conflicting pattern should remain")
		})

		It("should return empty string when deny strategy removes all entries", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "5"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaEditor,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "all-roles-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						TieBreakStrategy: extv1alpha1.TieBreakStrategyFallback,
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(BeEmpty(),
				"deny strategy should produce empty output when all patterns conflict")
		})

		It("should keep single entry when highest strategy has equal roles", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "viewer-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						TieBreakStrategy: extv1alpha1.TieBreakStrategyHighest,
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("same-group:2:Admin,viewer-group:2:Viewer"),
				"equal-role duplicates should be deduplicated to one entry")
		})

		It("should fall back to highest when tieBreakStrategy is unrecognized", func() {
			mock := newConfigMockClient()
			r := &GrafanaConfigReconciler{
				client:    testHelper.GetGlobals().GetK8sWatchClient(),
				apiClient: mock,
			}

			orgIDMap := map[string]string{testHelper.GetTenantName(): "2"}
			ext := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					TenantRoleMapping: extv1alpha1.TenantRoleMapping{
						Owner: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						Editor: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "same-group",
							GrafanaRole: extv1alpha1.GrafanaAdmin,
						},
						Viewer: extv1alpha1.TenantRoleMappingEntry{
							Pattern:     "viewer-group",
							GrafanaRole: extv1alpha1.GrafanaViewer,
						},
						TieBreakStrategy: extv1alpha1.TieBreakStrategyType("bogus"),
					},
				},
			}

			result, err := r.buildOrgMapping(context.TODO(), ext, orgIDMap)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(Equal("same-group:2:Admin,viewer-group:2:Viewer"),
				"unrecognized strategy should fall back to highest")
		})
	})
})

// extractSsoPayload finds the first UpdateSsoSettings call in the mock's
// call log and returns the payload that was sent to the Grafana API.
func extractSsoPayload(mock *utils.FullMockGrafanaClient) *api.GrafanaSsoSettings {
	for _, call := range mock.CallLog {
		if call.Method == "UpdateSsoSettings" && len(call.Args) > 1 {
			if p, ok := call.Args[1].(*api.GrafanaSsoSettings); ok {
				return p
			}
		}
	}
	return nil
}

var _ = Describe("SSO orgMapping cleanup", Ordered, Label("unit", "grafanaconfig", "cleanup"), func() {
	// These tests verify that ssoSettings() correctly clears stale orgMapping
	// when all tenants are deleted, and that the legitimate early-return guards
	// (orgAttributePath/roleAttributePath empty) still work.

	newReconciler := func(k8sClient ...mto.Tenant) (*GrafanaConfigReconciler, *utils.FullMockGrafanaClient) {
		mock := utils.NewFullMockGrafanaClient()
		mock.SsoSettings["generic_oauth"] = &api.GrafanaSsoSettings{
			Settings: make(map[string]any),
		}
		r := &GrafanaConfigReconciler{
			client:    buildFakeK8sClient(k8sClient...),
			apiClient: mock,
		}
		return r, mock
	}

	newCR := func() *extv1alpha1.Grafana {
		return &extv1alpha1.Grafana{
			Spec: extv1alpha1.GrafanaSpec{
				TenantRoleMapping: extv1alpha1.TenantRoleMapping{
					Owner: extv1alpha1.TenantRoleMappingEntry{
						Pattern:     "tenant-{{ .Tenant }}-{{ .Role }}s",
						GrafanaRole: extv1alpha1.GrafanaAdmin,
					},
					Editor: extv1alpha1.TenantRoleMappingEntry{
						Pattern:     "tenant-{{ .Tenant }}-{{ .Role }}s",
						GrafanaRole: extv1alpha1.GrafanaEditor,
					},
					Viewer: extv1alpha1.TenantRoleMappingEntry{
						Pattern:     "tenant-{{ .Tenant }}-{{ .Role }}s",
						GrafanaRole: extv1alpha1.GrafanaViewer,
					},
					TieBreakStrategy: extv1alpha1.TieBreakStrategyHighest,
					Fallback:         extv1alpha1.FallbackStrategyDeny,
				},
			},
		}
	}

	newVars := func(orgs ...*extv1alpha1.TenantOrg) *extv1alpha1.OperatorReconcileVars {
		return &extv1alpha1.OperatorReconcileVars{
			Idp: extv1alpha1.SsoInlineSpec{
				OrgAttributeName:  "groups",
				RoleAttributeName: "groups",
			},
			Organisations: orgs,
		}
	}

	It("should clear stale orgMapping when all tenants are deleted", func() {
		By("setting up reconciler with zero tenants and stale SSO settings")
		r, mock := newReconciler() // no tenants
		mock.SsoSettings["generic_oauth"].Settings["orgMapping"] = "old-tenant-owners:2:Admin"
		cr := newCR()
		vars := newVars() // empty orgs

		By("calling ssoSettings")
		err := r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).NotTo(HaveOccurred())

		By("verifying UpdateSsoSettings was called")
		Expect(mock.GetCallCount("UpdateSsoSettings")).To(Equal(1))

		By("verifying orgMapping was cleared in the payload")
		payload := extractSsoPayload(mock)
		Expect(payload).NotTo(BeNil(), "UpdateSsoSettings payload should be captured")
		Expect(fmt.Sprintf("%v", payload.Settings["orgMapping"])).To(Equal(""),
			"orgMapping should be empty string after all tenants deleted")
	})

	It("should set orgMapping when tenants exist", func() {
		By("setting up reconciler with one tenant")
		r, mock := newReconciler(newTenantObj("team-a"))
		cr := newCR()
		vars := newVars(&extv1alpha1.TenantOrg{Name: "team-a", OrgID: 2, OrgID64: 2, Status: extv1alpha1.TenantOrgStatusActive})

		By("calling ssoSettings")
		err := r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).NotTo(HaveOccurred())

		By("verifying UpdateSsoSettings was called")
		Expect(mock.GetCallCount("UpdateSsoSettings")).To(Equal(1))

		By("verifying orgMapping contains the tenant org ID")
		payload := extractSsoPayload(mock)
		Expect(payload).NotTo(BeNil())
		orgMapping := fmt.Sprintf("%v", payload.Settings["orgMapping"])
		Expect(orgMapping).To(ContainSubstring(":2:"),
			"orgMapping should reference org ID 2")
	})

	It("should NOT call UpdateSsoSettings when OrgAttributeName is empty", func() {
		By("setting up reconciler with empty OrgAttributeName (IdP config incomplete)")
		r, mock := newReconciler()
		cr := newCR()
		vars := &extv1alpha1.OperatorReconcileVars{
			Idp: extv1alpha1.SsoInlineSpec{
				OrgAttributeName:  "", // empty — buildOrgAttributePath returns ""
				RoleAttributeName: "groups",
			},
		}

		By("calling ssoSettings")
		err := r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).NotTo(HaveOccurred())

		By("verifying UpdateSsoSettings was NOT called")
		Expect(mock.GetCallCount("UpdateSsoSettings")).To(Equal(0),
			"SSO update should be skipped when OrgAttributeName is empty")
	})

	It("should NOT call UpdateSsoSettings when RoleAttributeName is empty", func() {
		By("setting up reconciler with empty RoleAttributeName (IdP config incomplete)")
		r, mock := newReconciler()
		cr := newCR()
		vars := &extv1alpha1.OperatorReconcileVars{
			Idp: extv1alpha1.SsoInlineSpec{
				OrgAttributeName:  "groups",
				RoleAttributeName: "", // empty — buildRoleAttributePath returns ""
			},
		}

		By("calling ssoSettings")
		err := r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).NotTo(HaveOccurred())

		By("verifying UpdateSsoSettings was NOT called")
		Expect(mock.GetCallCount("UpdateSsoSettings")).To(Equal(0),
			"SSO update should be skipped when RoleAttributeName is empty")
	})

	It("should preserve orgAttributePath and roleAttributePath when clearing orgMapping", func() {
		By("setting up reconciler with stale SSO settings and zero tenants")
		r, mock := newReconciler() // no tenants
		mock.SsoSettings["generic_oauth"].Settings["orgMapping"] = "stale:99:Admin"
		cr := newCR()
		vars := newVars() // empty orgs

		By("calling ssoSettings")
		err := r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).NotTo(HaveOccurred())

		By("verifying orgMapping is cleared but other paths are preserved")
		payload := extractSsoPayload(mock)
		Expect(payload).NotTo(BeNil())
		Expect(fmt.Sprintf("%v", payload.Settings["orgMapping"])).To(Equal(""))
		Expect(fmt.Sprintf("%v", payload.Settings["orgAttributePath"])).NotTo(BeEmpty(),
			"orgAttributePath should still be set")
		Expect(fmt.Sprintf("%v", payload.Settings["roleAttributePath"])).NotTo(BeEmpty(),
			"roleAttributePath should still be set")
	})

	It("clearing orgMapping is idempotent", func() {
		By("setting up reconciler with zero tenants")
		r, mock := newReconciler()
		cr := newCR()
		vars := newVars()

		// Snapshot orgMapping after each call because the mock stores
		// the same *GrafanaSsoSettings pointer — inspecting the log
		// post-hoc would read the final state for both entries.
		var orgMappingSnapshots []string

		By("calling ssoSettings the first time")
		err := r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).NotTo(HaveOccurred())
		p1 := extractSsoPayload(mock)
		Expect(p1).NotTo(BeNil())
		orgMappingSnapshots = append(orgMappingSnapshots, fmt.Sprintf("%v", p1.Settings["orgMapping"]))

		By("calling ssoSettings the second time")
		err = r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).NotTo(HaveOccurred())

		By("verifying UpdateSsoSettings was called twice with identical empty orgMapping")
		Expect(mock.GetCallCount("UpdateSsoSettings")).To(Equal(2))
		// Second snapshot: read current state (reflects the second call)
		p2 := extractSsoPayload(mock)
		Expect(p2).NotTo(BeNil())
		orgMappingSnapshots = append(orgMappingSnapshots, fmt.Sprintf("%v", p2.Settings["orgMapping"]))

		for i, val := range orgMappingSnapshots {
			Expect(val).To(Equal(""), "call %d: orgMapping should be empty string", i+1)
		}
	})

	It("should return error when UpdateSsoSettings fails during cleanup", func() {
		By("setting up reconciler with injected UpdateSsoSettings error")
		r, mock := newReconciler()
		mock.SetError("UpdateSsoSettings", fmt.Errorf("grafana API unreachable"))
		cr := newCR()
		vars := newVars()

		By("calling ssoSettings")
		err := r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("updating SSO settings for generic_oauth"),
			"error should include wrapping context")
		Expect(err.Error()).To(ContainSubstring("grafana API unreachable"),
			"error should include root cause")

		By("verifying the call was attempted")
		Expect(mock.GetCallCount("UpdateSsoSettings")).To(Equal(1))
	})

	It("should return wrapped error when GetSsoSettings returns 404", func() {
		By("setting up reconciler with GetSsoSettings returning 404")
		r, mock := newReconciler()
		mock.SetError("GetSsoSettings",
			fmt.Errorf("HttpClient GET /api/v1/sso-settings/generic_oauth: status 404"))
		cr := newCR()
		vars := newVars()

		By("calling ssoSettings")
		err := r.ssoSettings(context.TODO(), cr, vars)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("reading SSO settings for generic_oauth"),
			"error should include wrapping context from GetSsoSettings")
		Expect(err.Error()).To(ContainSubstring("status 404"),
			"error should preserve the HTTP status")

		By("verifying the error is detected by isSsoEndpointNotFound")
		Expect(isSsoEndpointNotFound(err)).To(BeTrue(),
			"this is the most common real-world case (Grafana OSS without SSO endpoint)")

		By("verifying UpdateSsoSettings was NOT called")
		Expect(mock.GetCallCount("UpdateSsoSettings")).To(Equal(0))
	})
})

var _ = Describe("SSO 404 error filter", Label("unit", "grafanaconfig", "error-filter"), func() {
	// These tests exercise the production isSsoEndpointNotFound function
	// (grafanaconfig.go) to verify it only catches Grafana SSO API 404s.

	It("should match a Grafana SSO GET 404", func() {
		err := fmt.Errorf("HttpClient GET /api/v1/sso-settings/generic_oauth: status 404")
		Expect(isSsoEndpointNotFound(err)).To(BeTrue())
	})

	It("should match a wrapped SSO GET 404 from GetSsoSettings", func() {
		inner := fmt.Errorf("HttpClient GET /api/v1/sso-settings/generic_oauth: status 404")
		err := fmt.Errorf("reading SSO settings for generic_oauth: %w", inner)
		Expect(isSsoEndpointNotFound(err)).To(BeTrue())
	})

	It("should match a Grafana SSO PUT 404", func() {
		err := fmt.Errorf("HttpClient PUT /api/v1/sso-settings/generic_oauth: status 404")
		Expect(isSsoEndpointNotFound(err)).To(BeTrue())
	})

	It("should match a wrapped SSO 404 from UpdateSsoSettings", func() {
		inner := fmt.Errorf("HttpClient PUT /api/v1/sso-settings/generic_oauth: status 404")
		err := fmt.Errorf("updating SSO settings for generic_oauth: %w", inner)
		Expect(isSsoEndpointNotFound(err)).To(BeTrue())
	})

	It("should NOT match a K8s CRD-not-found error", func() {
		err := fmt.Errorf("building org mapping: failed to list Tenant resources: tenants.tenantoperator.stakater.com not found")
		Expect(isSsoEndpointNotFound(err)).To(BeFalse(),
			"K8s CRD-not-found should not be treated as SSO endpoint missing")
	})

	It("should NOT match a Grafana org 404", func() {
		err := fmt.Errorf("HttpClient GET /api/orgs/99: status 404")
		Expect(isSsoEndpointNotFound(err)).To(BeFalse(),
			"non-SSO Grafana 404s should not be swallowed")
	})

	It("should NOT match a Grafana datasource 404", func() {
		err := fmt.Errorf("HttpClient GET /api/datasources/uid/foo: status 404")
		Expect(isSsoEndpointNotFound(err)).To(BeFalse())
	})

	It("should NOT match a generic 'not found' without status code", func() {
		err := fmt.Errorf("grafana instance default/grafana not found")
		Expect(isSsoEndpointNotFound(err)).To(BeFalse())
	})

	It("should NOT match a 500 from the SSO endpoint", func() {
		err := fmt.Errorf("HttpClient GET /api/v1/sso-settings/generic_oauth: status 500")
		Expect(isSsoEndpointNotFound(err)).To(BeFalse(),
			"only 404 should be treated as endpoint-missing")
	})

	It("should NOT match nil error", func() {
		Expect(isSsoEndpointNotFound(nil)).To(BeFalse())
	})

	It("should match case-insensitively", func() {
		err := fmt.Errorf("HTTPCLIENT GET /API/V1/SSO-SETTINGS/GENERIC_OAUTH: STATUS 404")
		Expect(isSsoEndpointNotFound(err)).To(BeTrue())
	})
})

var _ = Describe("redactSettingValue (never log the clientSecret)", Label("unit", "grafanaconfig", "security"), func() {
	It("redacts the clientSecret value", func() {
		Expect(redactSettingValue("clientSecret", "super-secret-value")).To(Equal("[REDACTED]"))
		Expect(redactSettingValue("clientSecret", "super-secret-value")).
			NotTo(ContainSubstring("super-secret-value"))
	})

	It("leaves non-secret settings untouched for debugging", func() {
		Expect(redactSettingValue("clientId", "my-client")).To(Equal("my-client"))
		Expect(redactSettingValue("orgMapping", "team:1:Admin,")).To(Equal("team:1:Admin,"))
		Expect(redactSettingValue("scopes", "openid email")).To(Equal("openid email"))
	})

	It("lists clientSecret in the redact set", func() {
		_, ok := secretSettingKeys["clientSecret"]
		Expect(ok).To(BeTrue(), "clientSecret must be redacted")
	})
})
