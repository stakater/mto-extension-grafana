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

	grafanav1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

var _ = Describe("GrafanaExtension Controller", func() {
	Context("When reconciling a resource", func() {
		const resourceName = "test-resource"

		ctx := context.Background()

		extNamespacedName := types.NamespacedName{
			Name:      resourceName,
			Namespace: "default", // TODO(user):Modify as needed
		}

		BeforeEach(func() {
			utils.CreateGrafanaResource(k8sClient, ctx)

		})

		AfterEach(func() {
			// TODO(user): Cleanup logic after each test, like removing the resource instance.
			resource := &grafanav1alpha1.GrafanaExtension{}
			err := k8sClient.Get(ctx, extNamespacedName, resource)
			Expect(err).NotTo(HaveOccurred())

			By("Cleanup the specific resource instance GrafanaExtension")
			Expect(k8sClient.Delete(ctx, resource)).Should(Succeed())

			utils.CleanupGrafanaResources(k8sClient, ctx)
		})
		It("should successfully reconcile the resource with sso mode = disabled", func() {
		})

		It("should successfully reconcile the resource when using sso mode = cluster", func() {
		})

		It("should successfully reconcile the resource when using sso mode = secret", func() {
		})

		It("should successfully reconcile the resource when using sso mode = inline", func() {
		})
	})
})
