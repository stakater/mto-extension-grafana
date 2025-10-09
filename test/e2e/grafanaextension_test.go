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

package e2e

//import (
//	"context"
//	"fmt"
//
//	. "github.com/onsi/ginkgo/v2"
//	. "github.com/onsi/gomega"
//	"k8s.io/client-go/kubernetes/scheme"
//
//	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
//	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
//	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
//	logf "sigs.k8s.io/controller-runtime/pkg/log"
//)
//
//// NOTE: `api` and `grafana` are provided by the suite's BeforeSuite (see e2e suite file).
//// We only use them; we do NOT provision cluster resources here.
//
//func ExpectDefaultValues(ge *extensionv1alpha1.Grafana) {
//	grafana := utils.NewGrafanaInstance()
//
//	Expect(ge.Spec.Server.Name).To(Equal(grafana.GetName()))
//	Expect(ge.Spec.Server.Namespace).To(Equal(grafana.GetNamespace()))
//
//	Expect(ge.Spec.TenantRoleMapping.Admin.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaServerAdmin))
//	Expect(ge.Spec.TenantRoleMapping.Admin.Pattern).To(Equal("clusteradmin || cluster-admin"))
//	Expect(ge.Spec.TenantRoleMapping.Owner.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaAdmin))
//	Expect(ge.Spec.TenantRoleMapping.Owner.Pattern).To(Equal("tenant-{{ .Tenant }}-{{ .Role }}s"))
//	Expect(ge.Spec.TenantRoleMapping.Editor.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaEditor))
//	Expect(ge.Spec.TenantRoleMapping.Editor.Pattern).To(Equal("tenant-{{ .Tenant }}-{{ .Role }}s"))
//	Expect(ge.Spec.TenantRoleMapping.Viewer.GrafanaRole).To(Equal(extensionv1alpha1.GrafanaViewer))
//	Expect(ge.Spec.TenantRoleMapping.Viewer.Pattern).To(Equal("tenant-{{ .Tenant }}-{{ .Role }}s"))
//	Expect(ge.Spec.TenantRoleMapping.TieBreakStrategy).To(Equal(extensionv1alpha1.TieBreakStrategyHighest))
//	Expect(ge.Spec.TenantRoleMapping.Fallback).To(Equal(extensionv1alpha1.FallbackStrategyDeny))
//
//	Expect(ge.Spec.Scaffolding.Mode).To(Equal(extensionv1alpha1.ScaffoldingModeOnAnnotation))
//	Expect(ge.Spec.Scaffolding.Annotations).To(BeEmpty())
//}
//
//func init() {
//	// Register our API so the client can decode objects we read.
//	Must := func(err error) {
//		if err != nil {
//			panic(err)
//		}
//	}
//	Must(extensionv1alpha1.AddToScheme(scheme.Scheme))
//}
//
//var _ = Describe("Grafana Extension E2E", Ordered, func() {
//	var (
//		//log       = logf.Log.WithName("e2e-grafanaextension")
//		k8sCli    testutils.K8SClient
//		extension utils.Application
//		// `grafana` is provided by the suite setup
//	)
//
//	BeforeAll(func() {
//		k8sCli = testutils.NewK8SCli()
//		extension = utils.NewGrafanaExtensionInstance()
//
//		// No namespace creation/deletion here. The controller and Grafana instance
//		// are assumed to be provisioned by Makefile targets prior to running tests.
//	})
//
//	Context("Smoke checks against operator-managed Grafana", Ordered, Label("grafana"), func() {
//		It("can talk to Grafana API (health, admin stats, SSO settings)", func() {
//			ctx := context.Background()
//
//			By("checking Grafana health")
//			Expect(api.GetHealth(ctx)).To(Succeed())
//
//			By("reading admin stats")
//			Expect(api.GetAdminStats(ctx)).To(Succeed())
//
//			By("reading SSO settings")
//			Expect(api.ListSsoSettings(ctx)).To(Succeed())
//		})
//	})
//
//	Context("Extension behavior", Ordered, Label("extension"), func() {
//		// NOTE: These tests assume your testutils helpers create/delete the CR that YOUR operator watches.
//		// They do not touch cluster bootstrap (operator/Grafana instance).
//
//		It("sets correct settings when sso mode = disabled", func() {
//			By("Creating a GrafanaExtension with sso=disabled")
//			err := testutils.InstallGrafanaExtension("disabled")
//			Expect(err).NotTo(HaveOccurred())
//
//			By("Verifying the Grafana CR exists and is readable")
//			reconciled := &extensionv1alpha1.Grafana{}
//			Expect(func() error {
//				// We read the *Grafana* CR that the Grafana Operator manages.
//				// If your Get helper expects resource kind 'Grafana' and name, use grafana.GetName().
//				// (Old code used the Secret name by mistake.)
//				result, err := k8sCli.Get("Grafana", grafana.GetName()).
//					InNamespace(grafana.GetNamespace()).
//					Do()
//				if err != nil {
//					return err
//				}
//				return result.Object(reconciled)
//			}).To(Succeed())
//
//			// TODO(you): assert actual fields impacted by your extension
//			// ExpectDefaultValues(reconciled) // uncomment if those defaults are indeed expected
//
//			By("Deleting the GrafanaExtension (teardown for this case)")
//			testutils.UninstallGrafanaExtension("disabled")
//		})
//
//		It("sets correct settings when sso mode = secret", func() {
//			By("Creating a GrafanaExtension with sso=secret")
//			err := testutils.InstallGrafanaExtension("secret")
//			Expect(err).NotTo(HaveOccurred())
//
//			reconciled := &extensionv1alpha1.Grafana{}
//			By("Reading current Grafana CR to ensure reconciliation occurred")
//			Expect(func() error {
//				result, err := k8sCli.Get("Grafana", grafana.GetName()).
//					InNamespace(grafana.GetNamespace()).
//					Do()
//				if err != nil {
//					return err
//				}
//				return result.Object(reconciled)
//			}).To(Succeed())
//
//			// TODO(you): assert that secret-driven SSO settings are reflected in Grafana config
//
//			By("Deleting the GrafanaExtension")
//			testutils.UninstallGrafanaExtension("secret")
//		})
//
//		It("sets correct settings when sso mode = inline", func() {
//			By("Creating a GrafanaExtension with sso=inline")
//			err := testutils.InstallGrafanaExtension("inline")
//			Expect(err).NotTo(HaveOccurred())
//
//			reconciled := &extensionv1alpha1.Grafana{}
//			By("Reading current Grafana CR to ensure reconciliation occurred")
//			Expect(func() error {
//				result, err := k8sCli.Get("Grafana", grafana.GetName()).
//					InNamespace(grafana.GetNamespace()).
//					Do()
//				if err != nil {
//					return err
//				}
//				return result.Object(reconciled)
//			}).To(Succeed())
//
//			// TODO(you): assert that inline SSO config landed in the right place (env/configmap/etc.)
//
//			By("Deleting the GrafanaExtension")
//			testutils.UninstallGrafanaExtension("inline")
//		})
//
//		PIt("sets expected datasources on all tenants", func() {
//			// TODO(you): create tenants, wait for reconciliation, then assert datasources via Grafana API.
//			// Example: api.ListDatasources(ctx) and compare against expected set.
//			_ = fmt.Sprintf("") // keep import happy if you start filling this out later
//		})
//
//		PIt("sets expected dashboards on all tenants", func() {
//			// TODO(you): assert dashboards exist in folders per-tenant, using folders/dashboards APIs.
//		})
//
//		PIt("sets expected datasources on a limited set of tenants", func() {
//			// TODO(you): seed only some tenants; assert only those get datasources.
//		})
//
//		PIt("sets expected dashboards on a limited set of tenants", func() {
//			// TODO(you): as above, for dashboards.
//		})
//	})
//})
