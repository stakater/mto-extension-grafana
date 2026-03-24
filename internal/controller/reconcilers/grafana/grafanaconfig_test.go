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
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	//logf "sigs.k8s.io/controller-runtime/pkg/log"
)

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

			r := NewGrafanaConfigReconciler(testHelper.GetGlobals().GetK8sWatchClient())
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
})
