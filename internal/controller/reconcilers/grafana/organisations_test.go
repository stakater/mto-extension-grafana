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
		testUtil := utils.NewTestUtils()
		mockClient := utils.NewMockGrafanaClient()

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

		It("Should handle organization creation with mock client", func() {
			By("setting up test data using test utilities")
			testTenant := testUtil.CreateTestTenant("test-tenant", "test-namespace")
			Expect(testTenant).NotTo(BeNil())
			Expect(testTenant.Name).To(Equal("test-tenant"))
			Expect(testTenant.Spec.AccessControl.Owners.Users).To(ContainElements("owner1", "owner2"))

			testGrafana := testUtil.CreateTestGrafanaExtension("test-grafana", "test-namespace", "grafana-instance", "grafana-system")
			Expect(testGrafana).NotTo(BeNil())
			Expect(testGrafana.Spec.Server.Name).To(Equal("grafana-instance"))

			By("testing organization operations with mock client")
			// Test GetAllOrganizations
			organizations := testUtil.CreateTestOrganizations()
			mockClient.Organizations = organizations

			ctx := context.Background()
			result, err := mockClient.GetAllOrganizations(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(4))
			Expect(result[0].Name).To(Equal("Main Org."))
			Expect(mockClient.CallCount["GetAllOrganizations"]).To(Equal(1))

			By("testing organization creation")
			createResp, err := mockClient.CreateOrganization(ctx, map[string]string{"name": "new-org"})
			Expect(err).NotTo(HaveOccurred())
			Expect(createResp).NotTo(BeNil())
			Expect(createResp.Message).To(Equal("Organization created"))
			Expect(mockClient.CallCount["CreateOrganization"]).To(Equal(1))

			By("testing error scenarios")
			mockClient.SetError(true, "connection failed")
			_, err = mockClient.GetAllOrganizations(ctx)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("connection failed"))

			// Reset for cleanup
			mockClient.Reset()
		})
	})
})
