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

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
)

var _ = Describe("Grafana Reconciler 'Datasources'", Ordered, func() {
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

	Context("changeTenant UID validation", Label("reconciler"), Label("datasources"), Label("validation"), func() {
		var r *DatasourcesReconciler

		BeforeEach(func() {
			r = &DatasourcesReconciler{}
		})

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
			shortUID := "loki"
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
	})
})
