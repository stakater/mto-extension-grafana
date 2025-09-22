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

package controller

import (
	"context"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"

	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
	mtocommon "github.com/stakater-ab/tenant-operator/api/common"
	mtov1beta3 "github.com/stakater-ab/tenant-operator/api/v1beta3"
	corev1 "k8s.io/api/core/v1"
)

func ExpectDefaultValues(ge *extensionv1alpha1.GrafanaExtension) {
	grafana := utils.NewGrafanaInstance(k8sClient)

	Expect(ge.Spec.Server.Name).To(Equal(grafana.GetName()))
	Expect(ge.Spec.Server.Namespace).To(Equal(grafana.GetNamespace()))

	Expect(ge.Spec.TenantRoleMapping.Owner.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaAdmin))
	Expect(ge.Spec.TenantRoleMapping.Owner.Pattern).To(Equal("owners-group"))
	Expect(ge.Spec.TenantRoleMapping.Editor.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaEditor))
	Expect(ge.Spec.TenantRoleMapping.Editor.Pattern).To(Equal("editors-group"))
	Expect(ge.Spec.TenantRoleMapping.Viewer.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaViewer))
	Expect(ge.Spec.TenantRoleMapping.Viewer.Pattern).To(Equal("viewers-group"))
	Expect(ge.Spec.TenantRoleMapping.TieBreakStrategy).To(Equal(extensionv1alpha1.TieBreakStrategyHighest))
	Expect(ge.Spec.TenantRoleMapping.Fallback).To(Equal(extensionv1alpha1.FallbackStrategyDeny))
	Expect(ge.Spec.Scaffolding.Mode).To(Equal(extensionv1alpha1.ScaffoldingModeOnAnnotation))
	Expect(ge.Spec.Scaffolding.Annotations).To(BeEmpty())
}

var _ = Describe("GrafanaExtension Controller", Ordered, func() {
	Context("When reconciling a resource", func() {
		ctx := context.Background()

		var (
			extension *utils.GrafanaExtension
			grafana   *utils.GrafanaInstance
		)

		const (
			testTenantName  = "mytenant"
			testDefaultName = "default"
		)

		IssuerMap := map[string]string{
			"issuerUrl":    utils.IdpURL,
			"clientId":     utils.ClientId,
			"clientSecret": utils.ClientSecret,
			"redirectUri":  utils.RedirectURI,
		}

		BeforeAll(func() {
			By("creating tenant in MTO")
			ten := &mtov1beta3.Tenant{}
			ten.Name = testTenantName
			ten.Spec = mtov1beta3.TenantSpec{
				Namespaces: &mtov1beta3.Namespaces{
					WithTenantPrefix: []mtocommon.Namespace{"namespace1", "namespace2"},
				},
			}
			k8sClient = testutils.GetFakeK8sClientWithObjects(k8sClient.Scheme(), []client.Object{
				ten,
			})
			extension = utils.NewGrafanaExtensionInstance(k8sClient)
			grafana = utils.NewGrafanaInstance(k8sClient)

			By("creating namespace for grafana")
			err := utils.CreateNamespace(k8sClient, grafana.GetNamespace())
			Expect(err).ShouldNot(HaveOccurred())

			By("creating namespace for extension")
			err = utils.CreateNamespace(k8sClient, extension.GetNamespace())
			Expect(err).ShouldNot(HaveOccurred())
		})

		AfterAll(func() {
			By("deleting namespace for grafana")
			utils.DeleteNamespace(k8sClient, grafana.GetNamespace())

			By("deleting namespace for extension")
			utils.DeleteNamespace(k8sClient, extension.GetNamespace())
		})

		/*
			BeforeEach(func() {
				By("creating namespace for extension")
				err := utils.CreateNamespace(k8sClient, extension.GetNamespace())
				Expect(err).ShouldNot(HaveOccurred())

				By("creating tenant in MTO")
				ten := &mtov1beta3.Tenant{}
				ten.Name = testTenantName
				ten.Spec = mtov1beta3.TenantSpec{
					Namespaces: &mtov1beta3.Namespaces{
						WithTenantPrefix: []mtocommon.Namespace{"namespace1", "namespace2"},
					},
				}

				k8sClient = testutils.GetFakeK8sClientWithObjects(k8sClient.Scheme(), []client.Object{
					ten,
				})
			})
		*/

		/*
			AfterEach(func() {
				By("deleting namespace for extension")
				err := utils.DeleteNamespace(k8sClient, extension.GetNamespace())
				Expect(err).ShouldNot(HaveOccurred())
			})
		*/

		It("should successfully reconcile the resource with sso mode = disabled", func() {
			By("creating the custom resource for the Kind GrafanaExtension")
			creationError := utils.InstallGrafanaExtension(k8sClient, string(extensionv1alpha1.ClusterModeDisabled))
			Expect(creationError).NotTo(HaveOccurred())

			By("verifying the resource is created")
			Eventually(func() error {
				return k8sClient.Get(ctx, extension.GetNamespacedName(), &extensionv1alpha1.GrafanaExtension{})
			}).
				WithTimeout(30 * time.Second).
				WithPolling(2 * time.Second).
				Should(Succeed())

			By("Reconciling the created resource")
			controllerReconciler := &GrafanaExtensionReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: extension.GetNamespacedName(),
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying the reconciled resource fields")
			reconciled := &extensionv1alpha1.GrafanaExtension{}
			Expect(k8sClient.Get(ctx, extension.GetNamespacedName(), reconciled)).Should(Succeed())

			fmt.Fprintf(GinkgoWriter, "RECONCILED:\n%+v\n", *reconciled)

			Expect(reconciled.Spec.Server.Name).To(Equal(grafana.GetName()))
			Expect(reconciled.Spec.Server.Namespace).To(Equal(grafana.GetNamespace()))
			Expect(reconciled.Spec.Sso.Mode).To(Equal(extensionv1alpha1.ClusterModeDisabled))
			Expect(reconciled.Spec.Sso.SecretRef.Name).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientSecret).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.Issuer).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.RedirectURI).To(Equal(""))
			Expect(reconciled.Spec.TenantRoleMapping.Owner.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaAdmin))
			Expect(reconciled.Spec.TenantRoleMapping.Owner.Pattern).To(Equal("owners-group"))
			Expect(reconciled.Spec.TenantRoleMapping.Editor.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaEditor))
			Expect(reconciled.Spec.TenantRoleMapping.Editor.Pattern).To(Equal("editors-group"))
			Expect(reconciled.Spec.TenantRoleMapping.Viewer.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaViewer))
			Expect(reconciled.Spec.TenantRoleMapping.Viewer.Pattern).To(Equal("viewers-group"))
			Expect(reconciled.Spec.TenantRoleMapping.TieBreakStrategy).To(Equal(extensionv1alpha1.TieBreakStrategyHighest))
			Expect(reconciled.Spec.TenantRoleMapping.Fallback).To(Equal(extensionv1alpha1.FallbackStrategyDeny))
			Expect(reconciled.Spec.TenantRoleMapping.Owner).To(Equal(extensionv1alpha1.GrafanaAdmin))
			Expect(reconciled.Spec.TenantRoleMapping.Editor).To(Equal(extensionv1alpha1.GrafanaEditor))
			Expect(reconciled.Spec.TenantRoleMapping.Viewer).To(Equal(extensionv1alpha1.GrafanaViewer))
			Expect(reconciled.Spec.Scaffolding.Mode).To(Equal(extensionv1alpha1.ScaffoldingModeOnAnnotation))
			Expect(reconciled.Spec.Scaffolding.Annotations).To(BeEmpty())
		})

		It("should successfully reconcile the resource when using sso mode = secret", func() {
			ssoSecretName := types.NamespacedName{
				Name:      utils.IdpSecretName,
				Namespace: extension.GetNamespace(),
			}
			utils.CreateSecret(
				k8sClient, ssoSecretName,
				map[string][]byte{
					"issuerUrl":    []byte(IssuerMap["issuerUrl"]),
					"clientId":     []byte(IssuerMap["clientId"]),
					"clientSecret": []byte(IssuerMap["clientSecret"]),
					"redirectUri":  []byte(IssuerMap["redirectUri"]),
				})

			creationError := utils.InstallGrafanaExtension(k8sClient, string(extensionv1alpha1.ClusterModeSecret))
			Expect(creationError).Should(Succeed())

			By("verifying the resource is created")
			created := &extensionv1alpha1.GrafanaExtension{}
			Eventually(func() error {
				return k8sClient.Get(ctx, extension.GetNamespacedName(), created)
			}).
				WithTimeout(30 * time.Second).
				WithPolling(2 * time.Second).
				Should(Succeed())

			By("verifying the created resource fields")
			Expect(created.Spec.Sso.Mode).To(Equal(extensionv1alpha1.ClusterModeSecret))
			Expect(created.Spec.Sso.SecretRef.Name).To(Equal(utils.IdpSecretName))
			Expect(created.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(created.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(created.Spec.Sso.Idp.ClientSecret).To(Equal(""))
			Expect(created.Spec.Sso.Idp.Issuer).To(Equal(""))
			ExpectDefaultValues(created)

			By("Reconciling the created resource")
			controllerReconciler := &GrafanaExtensionReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: extension.GetNamespacedName(),
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying the reconciled resource fields")
			ssoSecret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, ssoSecretName, ssoSecret)).Should(Succeed())

			reconciled := &extensionv1alpha1.GrafanaExtension{}
			Expect(k8sClient.Get(ctx, extension.GetNamespacedName(), reconciled)).Should(Succeed())

			Expect(reconciled.Spec.Sso.Mode).To(Equal(extensionv1alpha1.ClusterModeSecret))
			Expect(reconciled.Spec.Sso.SecretRef.Name).To(Equal(utils.IdpSecretName))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientSecret).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.Issuer).To(Equal(""))
			ExpectDefaultValues(reconciled)

			Expect(ssoSecret.Data["issuerUrl"]).To(Equal([]byte(IssuerMap["issuerUrl"])))
			Expect(ssoSecret.Data["clientId"]).To(Equal([]byte(IssuerMap["clientId"])))
			Expect(ssoSecret.Data["clientSecret"]).To(Equal([]byte(IssuerMap["clientSecret"])))
			Expect(ssoSecret.Data["redirectUri"]).To(Equal([]byte(IssuerMap["redirectUri"])))

			//ns := &corev1.Namespace{}
			err = k8sClient.Get(ctx, ssoSecretName, ssoSecret)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup removing the specific resource instance GrafanaExtension SSO Secret")
			Expect(k8sClient.Delete(ctx, ssoSecret)).Should(Succeed())
		})

		It("should successfully reconcile the resource when using sso mode = inline", func() {
			creationError := utils.InstallGrafanaExtension(k8sClient, string(extensionv1alpha1.ClusterModeInline))
			Expect(creationError).NotTo(HaveOccurred())

			By("verifying the resource is created")
			created := &extensionv1alpha1.GrafanaExtension{}
			Eventually(func() error {
				return k8sClient.Get(ctx, extension.GetNamespacedName(), created)
			}).
				WithTimeout(30 * time.Second).
				WithPolling(2 * time.Second).
				Should(Succeed())

			By("verifying the created resource fields")
			Expect(created.Spec.Sso.Mode).To(Equal(extensionv1alpha1.ClusterModeInline))
			Expect(created.Spec.Sso.SecretRef.Name).To(Equal(""))
			Expect(created.Spec.Sso.Idp.Issuer).To(Equal(IssuerMap["issuerUrl"]))
			Expect(created.Spec.Sso.Idp.ClientID).To(Equal(IssuerMap["clientId"]))
			Expect(created.Spec.Sso.Idp.ClientSecret).To(Equal(IssuerMap["clientSecret"]))
			Expect(created.Spec.Sso.Idp.RedirectURI).To(Equal(IssuerMap["redirectUri"]))
			ExpectDefaultValues(created)

			By("Reconciling the created resource")
			controllerReconciler := &GrafanaExtensionReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: extension.GetNamespacedName(),
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying the reconciled resource fields")
			reconciled := &extensionv1alpha1.GrafanaExtension{}
			Expect(k8sClient.Get(ctx, extension.GetNamespacedName(), reconciled)).Should(Succeed())

			Expect(reconciled.Spec.Sso.Mode).To(Equal(extensionv1alpha1.ClusterModeInline))
			Expect(reconciled.Spec.Sso.SecretRef.Name).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.Issuer).To(Equal(IssuerMap["issuerUrl"]))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(IssuerMap["clientId"]))
			Expect(reconciled.Spec.Sso.Idp.ClientSecret).To(Equal(IssuerMap["clientSecret"]))
			Expect(reconciled.Spec.Sso.Idp.RedirectURI).To(Equal(IssuerMap["redirectUri"]))

			ExpectDefaultValues(reconciled)
		})
	})
})
