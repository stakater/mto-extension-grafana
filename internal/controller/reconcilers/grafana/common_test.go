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
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"

	//logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

var _ = Describe("Grafana Reconciler 'Common'", Ordered, func() {
	//log := logf.FromContext(context.TODO()).WithName("GrafanaReconcilerCommon")
	Context("When reconciling Grafana", Label("reconciler"), Label("common"), func() {
		ctx := context.Background()
		instance := &extensionv1alpha1.Grafana{}
		grafanaInstance := &grafanav1beta1.Grafana{}

		BeforeAll(func() {
			testHelper.ContextBeforeAll()
			By("creating the custom resource for the Kind Grafana Extension")
			ge := &extensionv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sClient(), string(extensionv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
		})
		AfterAll(testHelper.ContextAfterAll)

		It("should work getting Tenants", func() {
			By("getting all instances of Tenant Operator")
			tenantList, err := getTenants(testHelper.GetGlobals().GetK8sClient())
			Expect(err).ShouldNot(HaveOccurred())
			Expect(tenantList).ShouldNot(BeNil())
			Expect(len(tenantList.Items)).Should(BeNumerically(">", 0))
		})

		It("should not find a grafana instance", func() {
			By("getting current instances of Grafana Extension Operator")
			Expect(testHelper.GetGlobals().GetK8sClient().Get(ctx, testHelper.GetExtension().GetNamespacedName(), instance)).Should(Succeed())

			By("trying to locate the Grafana instance based on the Grafana Extension instance")
			Expect(findGrafanaInstance(testHelper.GetGlobals().GetK8sClient(), instance, grafanaInstance)).ShouldNot(Succeed())
			Expect(grafanaInstance).Should(BeNil())
		})

		It("should not get an API client", func() {
			By("getting a configured API client instance")
			var apiClient api.Client
			err := getApiClient(testHelper.GetGlobals().GetK8sClient(), instance, &apiClient)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(apiClient).ShouldNot(BeNil())
		})

		It("should trim correctly", func() {
			testStrings := map[string]string{
				"test":        "test",
				" test":       "test",
				"test ":       "test",
				"  test  ":    "test",
				" test test ": "test test",
				"":            "",
				"   ":         "",
			}

			for input, expected := range testStrings {
				Expect(trimStr(input)).Should(Equal(expected))
				Expect(trimBytes([]byte(input))).Should(Equal(expected))
			}
		})
	})
})
