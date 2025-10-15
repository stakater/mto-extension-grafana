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
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
)

var _ = Describe("Grafana Reconciler 'Dashboards'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("dashboards"), func() {
		ctrlReq := ctrl.Request{}
		vars := &extv1alpha1.OperatorReconcileVars{
			Datasources: map[string]string{
				"prometheus": "mimir-uid",
				"loki":       "loki-uid",
				"tempo":      "tempo-uid",
			},
			Organisations: []*extensionv1alpha1.TenantOrg{
				extensionv1alpha1.NewTenantOrgStatus("mytenant", 2, extensionv1alpha1.TenantOrgStatusActive),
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
			ge := &extensionv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			By("installing all datasources for Grafana")
			err = utils.InstallGrafanaDatasources(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(err).NotTo(HaveOccurred())

			By("installing all dashboards for Grafana")
			err = utils.InstallGrafanaDashboards(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(err).NotTo(HaveOccurred())

			By("calling the reconciler")
			r := NewDashboardsReconciler(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("removing all the dashboards for Grafana")
			err = utils.UninstallGrafanaDashboards(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGrafana().GetNamespace())
			Expect(err).NotTo(HaveOccurred())

			By("removing all the datasources for Grafana")
			err = utils.UninstallGrafanaDatasources(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetGrafana().GetNamespace())
			Expect(err).NotTo(HaveOccurred())

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
	})
})
