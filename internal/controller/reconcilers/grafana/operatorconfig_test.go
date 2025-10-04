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
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

var _ = Describe("Grafana Reconciler 'OperatorConfig'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("operatorconfig"), Label("config"), func() {
		ctx := context.Background()
		log := logf.FromContext(ctx).WithName("OperatorConfig")
		//r := NewOperatorConfigReconciler(testHelper.GetGlobals().GetK8sWatchClient())
		ctrlReq := ctrl.Request{}
		//ctrlReq.NamespacedName = testHelper.GetExtension().GetNamespacedName()

		vars := &extv1alpha1.OperatorReconcileVars{}

		BeforeAll(func() {
			if Label("reconciler").MatchesLabelFilter(GinkgoLabelFilter()) || Label("operatorconfig").MatchesLabelFilter(GinkgoLabelFilter()) ||
				Label("config").MatchesLabelFilter(GinkgoLabelFilter()) {
				testHelper.ContextBeforeAllHttpTest()
				testHelper.ContextBeforeAll()
				// Add Custom BeforeAll steps here
				//By("creating the custom resource for the Kind Grafana Extension")
				//err := utils.InstallGrafanaExtension(globals.GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeDisabled))
				//Expect(err).NotTo(HaveOccurred())
			}
		})
		AfterAll(func() {
			if Label("reconciler").MatchesLabelFilter(GinkgoLabelFilter()) || Label("operatorconfig").MatchesLabelFilter(GinkgoLabelFilter()) ||
				Label("config").MatchesLabelFilter(GinkgoLabelFilter()) {
				// Add Custom AfterAll steps here
				// But keep these last, since they tear down the test environment
				testHelper.ContextAfterAllHttpTest()
				testHelper.ContextAfterAll()
			}
		})

		It("should successfully reconcile the resource with sso mode = disabled", Label("mode:disabled"), func() {
			var err error
			r := &OperatorConfigReconciler{client: testHelper.GetGlobals().GetK8sWatchClient()}
			Expect(r).NotTo(BeNil())

			By("creating the custom resource for the Kind Grafana Extension")
			ge := &extensionv1alpha1.Grafana{}
			err = utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			log.Info("Grafana Extension found", "name", ge.Name, "namespace", ge.Namespace, "ge", ge)

			log.Info("Grafana Extension found", "ge", ge, "vars", vars, "scheme", testHelper.GetScheme(), "req", ctrlReq)
			err = r.reconcileResource(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).NotTo(HaveOccurred())

			Expect(ge.Spec.Sso.Mode).To(Equal(extensionv1alpha1.ClusterModeDisabled))
			Expect(ge.Spec.Sso.SecretRef.Name).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.ClientSecret).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.Issuer).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.RedirectURI).To(Equal(""))
			ExpectDefaultValues(ge)

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})

		It("should successfully reconcile the resource when using sso mode = secret", Label("mode:secret"), func() {
			r := &OperatorConfigReconciler{client: testHelper.GetGlobals().GetK8sWatchClient()}
			By("creating the secret for sso settings " + utils.IdpSecretName)
			ssoSecretName := types.NamespacedName{
				Name:      utils.IdpSecretName,
				Namespace: testHelper.GetExtension().GetNamespace(),
			}
			err := utils.CreateSecretFromFile(testHelper.GetGlobals().GetK8sWatchClient(), "grafana-ext-secret-values.yaml")
			Expect(err).Should(Succeed())
			Expect(r).NotTo(BeNil())

			By("creating the Grafana Extension resource with sso mode = secret")
			//ge, _ := utils.GetGrafanaExtensionCR(string(extensionv1alpha1.ClusterModeSecret))
			ge := &extensionv1alpha1.Grafana{}
			err = utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeSecret), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			log.Info("Grafana Extension found", "ge", ge, "vars", vars, "scheme", testHelper.GetScheme(), "req", ctrlReq)
			err = r.reconcileResource(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).NotTo(HaveOccurred())

			By("verifying the reconciled resource fields")
			ssoSecret := &corev1.Secret{}
			Expect(testHelper.GetGlobals().GetK8sWatchClient().Get(ctx, ssoSecretName, ssoSecret)).Should(Succeed())

			Expect(ge.Spec.Sso.Mode).To(Equal(extensionv1alpha1.ClusterModeSecret))
			Expect(ge.Spec.Sso.SecretRef.Name).To(Equal(utils.IdpSecretName))
			Expect(ge.Spec.Sso.Idp.Issuer).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.ClientID).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.ClientSecret).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.RedirectURI).To(Equal(""))
			ExpectDefaultValues(ge)

			Expect(vars.Idp.Issuer).To(Equal(utils.IdpURL))
			Expect(vars.Idp.ClientID).To(Equal(utils.ClientId))
			Expect(vars.Idp.ClientSecret).To(Equal(utils.ClientSecret))
			Expect(vars.Idp.RedirectURI).To(Equal(utils.RedirectURI))
			Expect(vars.Idp.Scope).To(Equal("openid email profile groups offline_access"))
			Expect(vars.Idp.IdTokenAttributeName).To(Equal("id_token"))
			Expect(vars.Idp.EmailAttributePath).To(Equal("email"))
			Expect(vars.Idp.LoginAttributePath).To(Equal("preferred_username"))
			Expect(vars.Idp.NameAttributePath).To(Equal("name"))
			Expect(vars.Idp.EmailAttributeName).To(Equal("email:primary"))
			Expect(vars.Idp.AuthUrl).To(Equal(vars.Idp.Issuer + "/dex/auth"))
			Expect(vars.Idp.TokenUrl).To(Equal(vars.Idp.Issuer + "/dex/token"))
			Expect(vars.Idp.ApiUrl).To(Equal(vars.Idp.Issuer + "/dex/api"))

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})

		It("should successfully reconcile the resource when using sso mode = inline", Label("mode:inline"), func() {
			log := logf.FromContext(ctx).WithName("reconcileClusterModeSecret")
			r := &OperatorConfigReconciler{client: testHelper.GetGlobals().GetK8sWatchClient()}
			Expect(r).NotTo(BeNil())
			//ge, _ := utils.GetGrafanaExtensionCR(string(extensionv1alpha1.ClusterModeSecret))
			ge := &extensionv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeInline), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			err = r.reconcileResource(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).NotTo(HaveOccurred())

			Expect(ge.Spec.Sso.Mode).To(Equal(extensionv1alpha1.ClusterModeInline))
			Expect(ge.Spec.Sso.SecretRef.Name).To(Equal(""))
			Expect(ge.Spec.Sso.Idp.Issuer).To(Equal(utils.IdpURL))
			Expect(ge.Spec.Sso.Idp.ClientID).To(Equal(utils.ClientId))
			Expect(ge.Spec.Sso.Idp.ClientSecret).To(Equal(utils.ClientSecret))
			Expect(ge.Spec.Sso.Idp.RedirectURI).To(Equal(utils.RedirectURI))
			ExpectDefaultValues(ge)

			log.V(1).Info("Checking vars", "vars", vars)
			Expect(vars.Idp.Issuer).To(Equal(utils.IdpURL))
			Expect(vars.Idp.ClientID).To(Equal(utils.ClientId))
			Expect(vars.Idp.ClientSecret).To(Equal(utils.ClientSecret))
			Expect(vars.Idp.RedirectURI).To(Equal(utils.RedirectURI))
			Expect(vars.Idp.Scope).To(Equal("openid email profile groups offline_access"))
			Expect(vars.Idp.IdTokenAttributeName).To(Equal("id_token"))
			Expect(vars.Idp.EmailAttributePath).To(Equal("email"))
			Expect(vars.Idp.LoginAttributePath).To(Equal("preferred_username"))
			Expect(vars.Idp.NameAttributePath).To(Equal("name"))
			Expect(vars.Idp.EmailAttributeName).To(Equal("email:primary"))
			Expect(vars.Idp.AuthUrl).To(Equal(vars.Idp.Issuer + "/dex/auth"))
			Expect(vars.Idp.TokenUrl).To(Equal(vars.Idp.Issuer + "/dex/token"))
			Expect(vars.Idp.ApiUrl).To(Equal(vars.Idp.Issuer + "/dex/api"))

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})

		It("Should complete with error", func() {
			r := NewOperatorConfigReconciler(testHelper.GetGlobals().GetK8sWatchClient())
			ge := &extensionv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).ToNot(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
	})
})

func ExpectDefaultValues(ge *extensionv1alpha1.Grafana) {
	grafana := utils.NewGrafanaInstance()

	Expect(ge.Spec.Server.Name).To(Equal(grafana.GetName()))
	Expect(ge.Spec.Server.Namespace).To(Equal(grafana.GetNamespace()))

	Expect(ge.Spec.TenantRoleMapping.Admin.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaServerAdmin))
	Expect(ge.Spec.TenantRoleMapping.Admin.Pattern).To(Equal("clusteradmin || cluster-admin"))
	Expect(ge.Spec.TenantRoleMapping.Owner.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaAdmin))
	Expect(ge.Spec.TenantRoleMapping.Owner.Pattern).To(Equal("tenant-{{ .Tenant }}-{{ .Role }}s"))
	Expect(ge.Spec.TenantRoleMapping.Editor.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaEditor))
	Expect(ge.Spec.TenantRoleMapping.Editor.Pattern).To(Equal("tenant-{{ .Tenant }}-{{ .Role }}s"))
	Expect(ge.Spec.TenantRoleMapping.Viewer.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaViewer))
	Expect(ge.Spec.TenantRoleMapping.Viewer.Pattern).To(Equal("tenant-{{ .Tenant }}-{{ .Role }}s"))
	Expect(ge.Spec.TenantRoleMapping.TieBreakStrategy).To(Equal(extensionv1alpha1.TieBreakStrategyHighest))
	Expect(ge.Spec.TenantRoleMapping.Fallback).To(Equal(extensionv1alpha1.FallbackStrategyDeny))
	Expect(ge.Spec.Scaffolding.Mode).To(Equal(extensionv1alpha1.ScaffoldingModeOnAnnotation))
	Expect(ge.Spec.Scaffolding.Annotations).To(BeEmpty())
}
