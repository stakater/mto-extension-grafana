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
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

var _ = Describe("Grafana Reconciler 'Organisations'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("organisations"), func() {
		ctrlReq := ctrl.Request{}
		vars := &extv1alpha1.OperatorReconcileVars{}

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

			secretNamespaced := client.ObjectKey{Namespace: testHelper.GetGrafana().GetNamespace(), Name: testHelper.GetGrafana().GetName() + "-admin-credentials"}
			credentials := &corev1.Secret{}
			err = testHelper.GetGlobals().GetK8sWatchClient().Get(context.TODO(), secretNamespaced, credentials)
			Expect(err).ToNot(HaveOccurred())

			r := NewOrganisationsReconciler(testHelper.GetGlobals().GetK8sWatchClient())
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			client := api.NewHTTPClient(
				testHelper.GetServer().URL,
				string(credentials.Data["GF_SECURITY_ADMIN_USER"]),
				string(credentials.Data["GF_SECURITY_ADMIN_PASSWORD"]),
			)
			Expect(client).NotTo(BeNil())
			//result, err := client.GetAllOrganizations()
			//Expect(err).ShouldNot(HaveOccurred())
			//Expect(result).NotTo(BeNil())
			//Expect(len(*result)).To(BeNumerically("==", 2)) // Default + one created for the Tenant

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})
	})
})
