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
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

var _ = Describe("Grafana Reconciler 'Dashboards'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("datasources"), func() {
		BeforeAll(func() {
			if Label("reconciler").MatchesLabelFilter(GinkgoLabelFilter()) || Label("datasources").MatchesLabelFilter(GinkgoLabelFilter()) {
				testHelper.ContextBeforeAllHttpTest()
				testHelper.ContextBeforeAll()
				// Add Custom BeforeAll steps here

				By("creating the custom resource for the Kind Grafana Extension")
				ge := &extensionv1alpha1.Grafana{}
				err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sClient(), string(extensionv1alpha1.ClusterModeDisabled), ge)
				Expect(err).NotTo(HaveOccurred())
			}
		})
		AfterAll(func() {
			if Label("reconciler").MatchesLabelFilter(GinkgoLabelFilter()) || Label("datasources").MatchesLabelFilter(GinkgoLabelFilter()) {
				// Add Custom AfterAll steps here
				// But keep these last, since they tear down the test environment
				testHelper.ContextAfterAllHttpTest()
				testHelper.ContextAfterAll()
			}
		})

		It("Should complete without error", func() {
			Expect(true).To(BeTrue())
		})
	})
})
