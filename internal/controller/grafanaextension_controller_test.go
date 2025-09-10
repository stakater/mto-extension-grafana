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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	grafanav1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/test/utils"
	corev1 "k8s.io/api/core/v1"
)

func ExpectDefaultValues(ge *grafanav1alpha1.GrafanaExtension) {
	Expect(ge.Spec.Server.Url).To(Equal(utils.GrafanaURL))
	Expect(ge.Spec.Server.Namespace).To(Equal(utils.GrafanaNamespace))
	Expect(ge.Spec.Server.AuthSecretRef.Name).To(Equal(utils.GrafanaAdminCredentialsSecret))

	Expect(ge.Spec.Sso.RoleResolution.Claim).To(Equal("roles"))

	Expect(ge.Spec.Sso.RoleResolution.Patterns).To(ConsistOf(
		grafanav1alpha1.RolePattern{
			Role:  grafanav1alpha1.TenantOwner,
			Match: "tenant-{{ .tenant }}-owners",
		},
		grafanav1alpha1.RolePattern{
			Role:  grafanav1alpha1.TenantEditor,
			Match: "tenant-{{ .tenant }}-editors",
		},
		grafanav1alpha1.RolePattern{
			Role:  grafanav1alpha1.TenantViewer,
			Match: "tenant-{{ .tenant }}-viewers",
		},
	))

	Expect(ge.Spec.Sso.RoleResolution.TieBreakStrategy).To(Equal(grafanav1alpha1.TieBreakStrategyHighest))
	Expect(ge.Spec.Sso.RoleResolution.Fallback).To(Equal(grafanav1alpha1.FallbackStrategyDeny))
	Expect(ge.Spec.TenantRoleMapping.Owner).To(Equal(grafanav1alpha1.GrafanaAdmin))
	Expect(ge.Spec.TenantRoleMapping.Editor).To(Equal(grafanav1alpha1.GrafanaEditor))
	Expect(ge.Spec.TenantRoleMapping.Viewer).To(Equal(grafanav1alpha1.GrafanaViewer))
	Expect(ge.Spec.Scaffolding.Mode).To(Equal(grafanav1alpha1.ScaffoldingModeOnAnnotation))
	Expect(ge.Spec.Scaffolding.Annotations).To(BeEmpty())
}

var _ = Describe("GrafanaExtension Controller", func() {
	Context("When reconciling a resource", func() {
		const resourceName = "test-resource"

		ctx := context.Background()

		extNamespacedName := types.NamespacedName{
			Name:      resourceName,
			Namespace: "default", // TODO(user):Modify as needed
		}

		IssuerMap := map[string]string{
			"issuerUrl":    "https://fake-issuer.com",
			"clientId":     "fake-client",
			"clientSecret": "fake-secret",
			"redirectUri":  "https://fake-redirect-uri.com",
		}

		BeforeEach(func() {
			utils.CreateGrafanaResource(k8sClient)

		})

		AfterEach(func() {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			resource := &grafanav1alpha1.GrafanaExtension{}
			err := k8sClient.Get(ctx, extNamespacedName, resource)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance GrafanaExtension")
			Expect(k8sClient.Delete(ctx, resource)).Should(Succeed())

			utils.CleanupGrafanaResources(k8sClient)
		})
		It("should successfully reconcile the resource with sso mode = disabled", func() {
			By("creating the custom resource for the Kind GrafanaExtension")
			utils.CreateGrafanaExtension(
				k8sClient, extNamespacedName,
				func(ge *grafanav1alpha1.GrafanaExtension) {
					ge.Spec.Sso.RoleResolution.Patterns = []grafanav1alpha1.RolePattern{}
				})

			By("Reconciling the created resource")
			controllerReconciler := &GrafanaExtensionReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: extNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying the reconciled resource fields")
			reconciled := &grafanav1alpha1.GrafanaExtension{}
			Expect(k8sClient.Get(ctx, extNamespacedName, reconciled)).Should(Succeed())

			Expect(reconciled.Spec.Server.Url).To(Equal(utils.GrafanaURL))
			Expect(reconciled.Spec.Server.Namespace).To(Equal(utils.GrafanaNamespace))
			Expect(reconciled.Spec.Server.AuthSecretRef.Name).To(Equal(utils.GrafanaAdminCredentialsSecret))
			Expect(reconciled.Spec.Sso.Mode).To(Equal(grafanav1alpha1.ClusterModeDisabled))
			Expect(reconciled.Spec.Sso.ClusterRef.Name).To(Equal(""))
			Expect(reconciled.Spec.Sso.SecretRef.Name).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientSecret).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.Issuer).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.RedirectURI).To(Equal(""))
			Expect(reconciled.Spec.Sso.RoleResolution.Claim).To(Equal("roles"))
			Expect(reconciled.Spec.Sso.RoleResolution.Patterns).To(BeEmpty())
			Expect(reconciled.Spec.Sso.RoleResolution.TieBreakStrategy).To(Equal(grafanav1alpha1.TieBreakStrategyHighest))
			Expect(reconciled.Spec.Sso.RoleResolution.Fallback).To(Equal(grafanav1alpha1.FallbackStrategyDeny))
			Expect(reconciled.Spec.TenantRoleMapping.Owner).To(Equal(grafanav1alpha1.GrafanaAdmin))
			Expect(reconciled.Spec.TenantRoleMapping.Editor).To(Equal(grafanav1alpha1.GrafanaEditor))
			Expect(reconciled.Spec.TenantRoleMapping.Viewer).To(Equal(grafanav1alpha1.GrafanaViewer))
			Expect(reconciled.Spec.Scaffolding.Mode).To(Equal(grafanav1alpha1.ScaffoldingModeOnAnnotation))
			Expect(reconciled.Spec.Scaffolding.Annotations).To(BeEmpty())
		})

		It("should successfully reconcile the resource when using sso mode = cluster", func() {
			By("creating the custom resource for the Kind GrafanaExtension")
			clusterRefName := "dummy-cluster-ref"
			utils.CreateGrafanaExtension(
				k8sClient, extNamespacedName,
				func(ge *grafanav1alpha1.GrafanaExtension) {
					ge.Spec.Sso.Mode = grafanav1alpha1.ClusterModeCluster
					ge.Spec.Sso.ClusterRef.Name = clusterRefName
				})

			By("Reconciling the created resource")
			controllerReconciler := &GrafanaExtensionReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: extNamespacedName,
			})
			// Functionality not implemented yet
			//Expect(err).To(HaveOccurred())
			Expect(err).NotTo(HaveOccurred())

			By("verifying the reconciled resource fields")
			reconciled := &grafanav1alpha1.GrafanaExtension{}
			Expect(k8sClient.Get(ctx, extNamespacedName, reconciled)).To(Succeed())

			Expect(reconciled.Spec.Sso.Mode).To(Equal(grafanav1alpha1.ClusterModeCluster))
			Expect(reconciled.Spec.Sso.ClusterRef.Name).To(Equal(clusterRefName))
			Expect(reconciled.Spec.Sso.SecretRef.Name).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.ClientSecret).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.Issuer).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.RedirectURI).To(Equal(""))

			ExpectDefaultValues(reconciled)
		})

		It("should successfully reconcile the resource when using sso mode = secret", func() {
			secretName := "dummy-sso-secret"
			ssoSecretName := types.NamespacedName{
				Name:      secretName,
				Namespace: extNamespacedName.Namespace,
			}
			utils.CreateSecret(
				k8sClient, ssoSecretName,
				map[string][]byte{
					"issuerUrl":    []byte(IssuerMap["issuerUrl"]),
					"clientId":     []byte(IssuerMap["clientId"]),
					"clientSecret": []byte(IssuerMap["clientSecret"]),
					"redirectUri":  []byte(IssuerMap["redirectUri"]),
				})

			utils.CreateGrafanaExtension(
				k8sClient, extNamespacedName,
				func(ge *grafanav1alpha1.GrafanaExtension) {
					ge.Spec.Sso.Mode = grafanav1alpha1.ClusterModeSecret
					ge.Spec.Sso.SecretRef.Name = secretName
				})

			By("Reconciling the created resource")
			controllerReconciler := &GrafanaExtensionReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: extNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying the reconciled resource fields")
			ssoSecret := &corev1.Secret{}
			Expect(k8sClient.Get(ctx, ssoSecretName, ssoSecret)).Should(Succeed())

			reconciled := &grafanav1alpha1.GrafanaExtension{}
			Expect(k8sClient.Get(ctx, extNamespacedName, reconciled)).Should(Succeed())

			Expect(reconciled.Spec.Sso.Mode).To(Equal(grafanav1alpha1.ClusterModeSecret))
			Expect(reconciled.Spec.Sso.ClusterRef.Name).To(Equal(""))
			Expect(reconciled.Spec.Sso.SecretRef.Name).To(Equal(secretName))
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
			utils.CreateGrafanaExtension(
				k8sClient, extNamespacedName,
				func(ge *grafanav1alpha1.GrafanaExtension) {
					ge.Spec.Sso.Mode = grafanav1alpha1.ClusterModeInline
					ge.Spec.Sso.Idp.Issuer = IssuerMap["issuerUrl"]
					ge.Spec.Sso.Idp.ClientID = IssuerMap["clientId"]
					ge.Spec.Sso.Idp.ClientSecret = IssuerMap["clientSecret"]
					ge.Spec.Sso.Idp.RedirectURI = IssuerMap["redirectUri"]
				})

			By("Reconciling the created resource")
			controllerReconciler := &GrafanaExtensionReconciler{
				Client: k8sClient,
				Scheme: k8sClient.Scheme(),
			}

			_, err := controllerReconciler.Reconcile(ctx, reconcile.Request{
				NamespacedName: extNamespacedName,
			})
			Expect(err).NotTo(HaveOccurred())

			By("verifying the reconciled resource fields")
			reconciled := &grafanav1alpha1.GrafanaExtension{}
			Expect(k8sClient.Get(ctx, extNamespacedName, reconciled)).Should(Succeed())

			Expect(reconciled.Spec.Sso.Mode).To(Equal(grafanav1alpha1.ClusterModeInline))
			Expect(reconciled.Spec.Sso.ClusterRef.Name).To(Equal(""))
			Expect(reconciled.Spec.Sso.SecretRef.Name).To(Equal(""))
			Expect(reconciled.Spec.Sso.Idp.Issuer).To(Equal(IssuerMap["issuerUrl"]))
			Expect(reconciled.Spec.Sso.Idp.ClientID).To(Equal(IssuerMap["clientId"]))
			Expect(reconciled.Spec.Sso.Idp.ClientSecret).To(Equal(IssuerMap["clientSecret"]))
			Expect(reconciled.Spec.Sso.Idp.RedirectURI).To(Equal(IssuerMap["redirectUri"]))

			ExpectDefaultValues(reconciled)
		})
	})
})
