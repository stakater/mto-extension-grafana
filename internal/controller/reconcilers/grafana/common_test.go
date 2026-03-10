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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	common "github.com/stakater-ab/tenant-operator/api/common"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"

	//logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

var _ = Describe("Grafana Reconciler 'Common'", Ordered, func() {
	//log := logf.FromContext(context.TODO()).WithName("GrafanaReconcilerCommon")
	Context("When reconciling Grafana", Label("reconciler"), Label("common"), func() {
		instance := &extensionv1alpha1.Grafana{}
		grafanaInstance := &grafanav1beta1.Grafana{}
		testUtil := utils.NewTestUtils()
		mockClient := utils.NewMockGrafanaClient()

		BeforeAll(func() {
			testHelper.SetInstallGrafana(false)
			testHelper.ContextBeforeAllHttpTest()
			testHelper.ContextBeforeAll()
		})
		AfterAll(func() {
			// Add Custom AfterAll steps here
			// But keep these last, since they tear down the test environment
			testHelper.ContextAfterAllHttpTest()
			testHelper.ContextAfterAll()
			testHelper.SetInstallGrafana(true)
		})

		BeforeEach(func() {
			By("creating the custom resource for the Kind Grafana Extension")
			ge := &extensionv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extensionv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
		})
		AfterEach(func() {
			By("removing the custom resource for the Kind Grafana Extension")
			err := utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})

		It("should work getting Tenants", func() {
			ctx := context.Background()
			By("getting all instances of Tenant Operator")
			tenantList, err := getTenants(ctx, testHelper.GetGlobals().GetK8sWatchClient())
			Expect(err).ShouldNot(HaveOccurred())
			Expect(tenantList).ShouldNot(BeNil())
			Expect(len(tenantList.Items)).Should(BeNumerically(">", 0))
		})

		It("should work with test tenant utilities", func() {
			By("creating test tenant using utilities")
			testTenant := testUtil.CreateTestTenant("utility-tenant", "test-namespace")
			Expect(testTenant).NotTo(BeNil())
			Expect(testTenant.Name).To(Equal("utility-tenant"))
			Expect(testTenant.Spec.AccessControl.Owners.Users).To(ContainElements("owner1", "owner2"))
			Expect(testTenant.Spec.AccessControl.Editors.Users).To(ContainElements("edituser1", "edituser2"))
			Expect(testTenant.Spec.AccessControl.Viewers.Users).To(ContainElements("viewuser1", "viewuser2"))

			// Convert namespace types to strings for comparison
			namespaceStrings := make([]string, len(testTenant.Spec.Namespaces.WithTenantPrefix))
			for i, ns := range testTenant.Spec.Namespaces.WithTenantPrefix {
				namespaceStrings[i] = string(ns)
			}
			Expect(namespaceStrings).To(ContainElements("namespace1", "namespace2"))

			By("testing mock Grafana client health check")
			ctx := context.Background()
			health, err := mockClient.GetHealth(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(health.Database).To(Equal("ok"))
			Expect(health.Version).To(Equal("test-version"))
			Expect(mockClient.CallCount["GetHealth"]).To(Equal(1))
		})

		It("should not find a grafana instance", func() {
			ctx := context.Background()
			By("getting current instances of Grafana Extension Operator")
			Expect(testHelper.GetGlobals().GetK8sWatchClient().Get(ctx, testHelper.GetExtension().GetNamespacedName(), instance)).Should(Succeed())

			By("trying to locate the Grafana instance based on the Grafana Extension instance")
			err := findGrafanaInstance(ctx, testHelper.GetGlobals().GetK8sWatchClient(), instance, grafanaInstance)
			Expect(err).ShouldNot(Succeed())
			Expect(grafanaInstance).ShouldNot(BeNil())
		})

		It("should not get an API client", func() {
			ctx := context.Background()
			By("trying to get a configured API client instance")
			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), instance, &apiClient)
			Expect(err).Should(HaveOccurred())
			Expect(apiClient).Should(BeNil())
		})

		It("should get an API client", func() {
			ctx := context.Background()
			testHelper.InstallGrafana()
			By("trying to get a configured API client instance")
			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), instance, &apiClient)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(apiClient).ShouldNot(BeNil())
		})

		It("should derive admin secret name from Grafana instance name", func() {
			ctx := context.Background()
			By("verifying getApiClient uses <server.name>-admin-credentials convention")
			// The extension CR has server.name=grafana, so it should look for "grafana-admin-credentials"
			// which was already installed by the prior test. This confirms the derivation works.
			Expect(testHelper.GetGlobals().GetK8sWatchClient().Get(ctx, testHelper.GetExtension().GetNamespacedName(), instance)).Should(Succeed())
			Expect(instance.Spec.Server.Name).To(Equal("grafana"))

			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), instance, &apiClient)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(apiClient).ShouldNot(BeNil())
		})

		It("should fail when derived admin secret does not exist", func() {
			ctx := context.Background()
			By("creating a Grafana extension with a non-matching server name")
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Server: extensionv1alpha1.ServerSpec{
						Name:      "nonexistent",
						Namespace: testHelper.GetGrafana().GetNamespace(),
					},
				},
			}
			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), ext, &apiClient)
			Expect(err).Should(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("nonexistent"))
		})

		It("should fail when server name is empty", func() {
			ctx := context.Background()
			By("creating a Grafana extension with an empty server name")
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Server: extensionv1alpha1.ServerSpec{
						Name:      "",
						Namespace: testHelper.GetGrafana().GetNamespace(),
					},
				},
			}
			var apiClient api.Client
			err := getApiClient(ctx, testHelper.GetGlobals().GetK8sWatchClient(), ext, &apiClient)
			Expect(err).Should(HaveOccurred())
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

		It("should resolve tenant namespaces", func() {
			cases := []struct {
				name     string
				tenant   mto.Tenant
				expected string
			}{
				{
					name: "uses deployed namespaces",
					tenant: mto.Tenant{
						ObjectMeta: metav1.ObjectMeta{Name: "tenant-a"},
						Status: mto.TenantStatus{
							DeployedNamespaces: []string{"tenant-a-ns"},
						},
					},
					expected: "tenant-a-ns",
				},
				{
					name: "uses without tenant prefix",
					tenant: mto.Tenant{
						ObjectMeta: metav1.ObjectMeta{Name: "tenant-b"},
						Spec: mto.TenantSpec{
							Namespaces: &mto.Namespaces{
								WithoutTenantPrefix: []common.Namespace{"ns-b"},
							},
						},
					},
					expected: "ns-b",
				},
				{
					name: "uses with tenant prefix",
					tenant: mto.Tenant{
						ObjectMeta: metav1.ObjectMeta{Name: "tenant-c"},
						Spec: mto.TenantSpec{
							Namespaces: &mto.Namespaces{
								WithTenantPrefix: []common.Namespace{"ns-c"},
							},
						},
					},
					expected: "tenant-c-ns-c",
				},
				{
					name:     "no namespaces",
					tenant:   mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: "tenant-d"}},
					expected: "",
				},
			}

			for _, tc := range cases {
				By(tc.name)
				Expect(getPrimaryTenantNamespace(tc.tenant)).To(Equal(tc.expected))
			}
		})

		It("should apply scaffolding annotation filters", func() {
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Scaffolding: extensionv1alpha1.ScaffoldingSpec{
						Mode: extensionv1alpha1.ScaffoldingModeOnAnnotation,
						Annotations: map[string]string{
							"enable": defaultDisabledAnnotationKey,
							"tenant": defaultTenantAnnotationKey,
						},
					},
				},
			}

			By("allowing when no annotations set")
			Expect(shouldSyncForTenant(ext, map[string]string{}, "tenant-a")).To(BeTrue())

			By("blocking when disabled annotation is true")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultDisabledAnnotationKey: "true"}, "tenant-a")).To(BeFalse())

			By("allowing when tenant allowlist includes tenant")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultTenantAnnotationKey: "tenant-a,tenant-b"}, "tenant-a")).To(BeTrue())

			By("blocking when tenant allowlist excludes tenant")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultTenantAnnotationKey: "tenant-b"}, "tenant-a")).To(BeFalse())

			By("blocking when tenant allowlist is present but empty")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultTenantAnnotationKey: "   "}, "tenant-a")).To(BeFalse())

			By("disabled annotation takes precedence over tenant allowlist")
			Expect(shouldSyncForTenant(
				ext,
				map[string]string{
					defaultDisabledAnnotationKey: "true",
					defaultTenantAnnotationKey:   "tenant-a,tenant-b",
				},
				"tenant-a",
			)).To(BeFalse())
		})

		It("should respect custom scaffolding keys", func() {
			ext := &extensionv1alpha1.Grafana{
				Spec: extensionv1alpha1.GrafanaSpec{
					Scaffolding: extensionv1alpha1.ScaffoldingSpec{
						Mode: extensionv1alpha1.ScaffoldingModeOnAnnotation,
						Annotations: map[string]string{
							"enable": "custom/disabled",
							"tenant": "custom/tenant",
						},
					},
				},
			}

			By("ignoring default keys when custom keys are set")
			Expect(shouldSyncForTenant(ext, map[string]string{defaultDisabledAnnotationKey: "true"}, "tenant-a")).To(BeTrue())

			By("using custom keys for deny/allow")
			Expect(shouldSyncForTenant(ext, map[string]string{"custom/disabled": "true"}, "tenant-a")).To(BeFalse())
			Expect(shouldSyncForTenant(ext, map[string]string{"custom/tenant": "tenant-a"}, "tenant-a")).To(BeTrue())
		})
	})
})
