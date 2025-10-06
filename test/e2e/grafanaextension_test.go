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

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/client-go/kubernetes/scheme"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	apiclient "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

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

func init() {
	if err := extensionv1alpha1.AddToScheme(scheme.Scheme); err != nil {
		panic(err)
	}
}

const (
	// namespace is the namespace where the controller-manager pod will be deployed
	namespace string = "grafana-tenant-extension-system"
)

var _ = Describe("Grafana Extension E2E", Ordered, func() {
	var (
		log       = logf.Log.WithName("e2e-grafanaextension")
		k8sCli    testutils.K8SClient
		extension utils.Application
		grafana   utils.Application
	)

	BeforeAll(func() {
		k8sCli = testutils.NewK8SCli()

		By("creating manager namespace")
		cmd := exec.Command("kubectl", "create", "ns", namespace)
		_, _ = testutils.Run(cmd)
	})

	AfterAll(func() {
		By("removing manager namespace")
		cmd := exec.Command("kubectl", "delete", "ns", namespace)
		_, _ = testutils.Run(cmd)
	})

	//BeforeAll(func() {})
	//AfterAll(func() {})
	//BeforeEach(func() {})
	//AfterEach(func() {})

	Context("Operator", Ordered, Label("operator"), func() {
		var (
			controllerPodName string
			//err               error
			//cmd *exec.Cmd
		)

		It("should be running as expected", func() {
			By("validating that the controller-manager pod is running as expected")
			verifyControllerUp := func() error {
				// Get pods using Go client API
				cli := testutils.NewK8SCli()
				query := cli.Get("pods", "").WithSelector("control-plane", "controller-manager").InNamespace(namespace)
				podOutput, err := query.Do()
				if err != nil {
					return fmt.Errorf("failed to get pods: %w", err)
				}

				// Parse the response to get pod items
				res := map[string]interface{}{}
				err = podOutput.Object(&res)
				if err != nil {
					return fmt.Errorf("failed to parse pod response: %w", err)
				}

				// Filter pods that don't have deletionTimestamp (equivalent to go-template logic)
				var activePodNames []string
				if items, ok := res["items"].([]any); ok {
					for _, item := range items {
						log.Info("POD ITEM", "item", item)
						if podItem, ok := item.(map[string]any); ok {
							metadata, hasMetadata := podItem["metadata"].(map[string]any)
							if hasMetadata {
								// Check if deletionTimestamp exists
								if _, hasDeletionTimestamp := metadata["deletionTimestamp"]; !hasDeletionTimestamp {
									if name, hasName := metadata["name"].(string); hasName {
										activePodNames = append(activePodNames, name)
									}
								}
							}
						}
					}
				}

				log.V(1).Info("Got Pods", "pods", activePodNames)

				if len(activePodNames) != 1 {
					log.V(1).Info("pod names", "podNames", activePodNames)
					return fmt.Errorf("expect 1 controller pods running, but got %d", len(activePodNames))
				}
				controllerPodName = activePodNames[0]
				//ExpectWithOffset(2, controllerPodName).Should(ContainSubstring("controller-manager"))
				Expect(controllerPodName).Should(ContainSubstring("controller-manager"))

				log.Info("Got ControllerName", "name", controllerPodName)
				// Get pod status using Go client API
				query = cli.Get("pods", controllerPodName).InNamespace(namespace).WithFormat("json")
				podStatusOutput, err := query.Do()
				if err != nil {
					return fmt.Errorf("failed to get pod status: %w", err)
				}

				podStatus := map[string]any{}
				err = podStatusOutput.Object(&podStatus)
				if err != nil {
					return fmt.Errorf("failed to parse pod status: %w", err)
				}

				log.Info("Got Pod Status", "status", podStatus)
				// Check pod phase (equivalent to jsonpath {.status.phase})
				if status, ok := podStatus["status"].(map[string]any); ok {
					log.Info("POD STATUS", "status", status)
					if phase, ok := status["phase"].(string); ok {
						if phase != "Running" {
							return fmt.Errorf("controller pod in %s status", phase)
						}
					} else {
						return fmt.Errorf("unable to get pod phase")
					}
				} else {
					return fmt.Errorf("unable to get pod status")
				}
				return nil
			}
			//EventuallyWithOffset(1, verifyControllerUp, time.Minute, time.Second).Should(Succeed())
			Eventually(verifyControllerUp).
				//WithTimeout(time.Minute).
				WithTimeout(15 * time.Second).
				WithPolling(time.Second).
				Should(Succeed())
		})
		/*
			It("should be running as expected - alternative way", func() {
				By("validating that the controller-manager pod is running as expected - alternative way")
				verifyControllerUp := func() error {
					// Get pod name

					cmd = exec.Command("kubectl", "get",
						"pods", "-l", "control-plane=controller-manager",
						"-o", "go-template={{ range .items }}"+
							"{{ if not .metadata.deletionTimestamp }}"+
							"{{ .metadata.name }}"+
							"{{ \"\\n\" }}{{ end }}{{ end }}",
						"-n", namespace,
					)

					podOutput, err := testutils.Run(cmd)
					ExpectWithOffset(2, err).NotTo(HaveOccurred())
					podNames := k8sCli.GetNonEmptyLines(string(podOutput))
					if len(podNames) != 1 {
						log.V(1).Info("pod names", "podNames", podNames)
						return fmt.Errorf("expect 1 controller pods running, but got %d", len(podNames))
					}
					controllerPodName = podNames[0]
					ExpectWithOffset(2, controllerPodName).Should(ContainSubstring("controller-manager"))

					// Validate pod status
					cmd = exec.Command(
						"kubectl",
						"get",
						"pods", controllerPodName,
						"-o", "jsonpath={.status.phase}",
						"-n", namespace,
					)
					status, err := testutils.Run(cmd)
					ExpectWithOffset(2, err).NotTo(HaveOccurred())
					if string(status) != "Running" {
						return fmt.Errorf("controller pod in %s status", status)
					}
					return nil
				}
				EventuallyWithOffset(1, verifyControllerUp, time.Minute, time.Second).Should(Succeed())
			})
		*/
	})

	Context("Extension", Ordered, Label("extension"), func() {
		var (
			portForward testutils.K8SPortforward
			api         apiclient.Client
			namespaces  []string
		)
		localPort := 13000
		//ctx := testEnv.Context()

		BeforeAll(func() {
			extension = utils.NewGrafanaExtensionInstance()
			grafana = utils.NewGrafanaInstance()

			By("creating grafana operator namespace")
			Expect(testutils.CreateGrafanaOperatorNamespace()).NotTo(HaveOccurred())

			By("getting all namespaces")
			res, err := testutils.NewK8SCli().
				Get("ns", "").
				WithFormat("jsonpath", "range .items[*]", ".metadata.name", "\"\\n\"", "end").
				Do()
			Expect(err).ToNot(HaveOccurred())
			err = res.Object(&namespaces)
			Expect(err).ToNot(HaveOccurred())
			log.V(1).Info("Namespaces", "namespaces", namespaces)

			By("checking namespaces")
			Expect(namespaces).ShouldNot(ContainElement(extension.GetNamespace()))
			Expect(namespaces).ShouldNot(ContainElement(grafana.GetNamespace()))

			By("creating grafana namespace")
			_, err = testutils.NewK8SCli().Create("ns", grafana.GetNamespace()).Do()
			Expect(err).NotTo(HaveOccurred())

			By("installing Grafana Operator")
			Expect(testutils.InstallGrafanaOperator()).Should(Succeed())

			By("Creating a Grafana instance")
			Expect(testutils.InstallGrafana()).Should(Succeed())

			By("setting up API client")
			secret, err := testutils.GetSecret(grafana.GetSecretName(), grafana.GetNamespace())
			Expect(err).NotTo(HaveOccurred())
			Expect(secret.Data[utils.GrafanaAdminUserKey]).NotTo(BeEmpty())
			Expect(secret.Data[utils.GrafanaAdminPasswordKey]).NotTo(BeEmpty())
			api = apiclient.NewHTTPClient(
				//fmt.Sprintf("http://localhost:%d", localPort),
				fmt.Sprintf("http://127.0.0.1:%d", localPort),
				string(secret.Data[utils.GrafanaAdminUserKey]),
				string(secret.Data[utils.GrafanaAdminPasswordKey]))

			By("see if Grafana service is up")
			_, err = testutils.NewK8SCli().
				Wait("service", grafana.GetName()+"-service").
				For("jsonpath={.status.loadBalancer}").
				InNamespace(grafana.GetNamespace()).
				WithTimeout(5 * time.Minute).
				Do()
			Expect(err).NotTo(HaveOccurred())

			By("starting port-forward for Grafana instance")
			portForward = testutils.NewK8SPortforward(
				"service/"+grafana.GetName()+"-service",
				grafana.GetNamespace(),
				13000,
				grafana.GetServicePort(),
			)
			portForward.Start()
		})

		BeforeEach(func() {
			By("creating extension namespace")
			cmd := exec.Command("kubectl", "create", "ns", extension.GetNamespace())
			_, _ = testutils.Run(cmd)
		})

		AfterAll(func() {
			if portForward != nil {
				By("stopping port-forward for Grafana instance")
				Expect(portForward.Stop()).ToNot(Panic())
			}

			By("deleting Grafana instance")
			testutils.UninstallGrafana()

			By("uninstalling Grafana operator")
			testutils.UninstallGrafanaOperator()

			By("deleting grafana namespace")
			cmd := exec.Command("kubectl", "delete", "ns", grafana.GetNamespace())
			_, _ = testutils.Run(cmd)

			By("deleting grafana operator namespace")
			Expect(testutils.DeleteGrafanaOperatorNamespace()).NotTo(HaveOccurred())
		})

		AfterEach(func() {
			By("deleting extension namespace")
			cmd := exec.Command("kubectl", "delete", "ns", extension.GetNamespace())
			_, _ = testutils.Run(cmd)
		})

		It("should be able to communicate with Grafana", func() {
			ctx := context.Background()
			By("checking if Grafana is healthy")
			Expect(api.GetHealth(ctx)).Should(Succeed())

			By("checking if it is possible read admin stats")
			Expect(api.GetAdminStats(ctx)).Should(Succeed())

			By("checking if it is possible read sso settings")
			Expect(api.ListSsoSettings(ctx)).Should(Succeed())
		})

		It("should set correct settings in Grafana when sso mode = disabled", func() {
			By("Creating a Grafana Extension instance")
			err := testutils.InstallGrafanaExtension("disabled")
			Expect(err).NotTo(HaveOccurred())

			By("Getting Grafana Extension instance")
			reconciled := &extensionv1alpha1.Grafana{}
			Expect(func() error {
				result, err := k8sCli.Get("Grafana", grafana.GetSecretName()).InNamespace(grafana.GetNamespace()).Do()
				if err != nil {
					return err
				}
				err = result.Object(reconciled)
				if err != nil {
					return err
				}
				return nil
			}).Should(Succeed())

			By("Tearing down the GrafanaExtension instance")
			testutils.UninstallGrafanaExtension("disabled")
		})

		It("should set correct settings in Grafana when sso mode = secret", func() {
			By("Creating a Grafana Extension instance")
			err := testutils.InstallGrafanaExtension("secret")
			Expect(err).NotTo(HaveOccurred())

			By("Updating GrafanaInstance to trigger a reconciliation")
			reconciled := &extensionv1alpha1.Grafana{}
			Expect(func() error {
				result, err := k8sCli.Get("Grafana", grafana.GetSecretName()).InNamespace(grafana.GetNamespace()).Do()
				if err != nil {
					return err
				}
				err = result.Object(reconciled)
				if err != nil {
					return err
				}
				return nil
			}).Should(Succeed())

			By("Tearing down the Grafana Extension instance")
			testutils.UninstallGrafanaExtension("secret")
		})

		It("should set correct settings in Grafana when sso mode = inline", func() {
			By("Creating a Grafana Extension instance")
			err := testutils.InstallGrafanaExtension("inline")
			Expect(err).NotTo(HaveOccurred())

			By("Updating GrafanaInstance to trigger a reconciliation")
			reconciled := &extensionv1alpha1.Grafana{}
			Expect(func() error {
				result, err := k8sCli.Get("Grafana", grafana.GetSecretName()).InNamespace(grafana.GetNamespace()).Do()
				if err != nil {
					return err
				}
				err = result.Object(reconciled)
				if err != nil {
					return err
				}
				return nil
			}).Should(Succeed())

			By("Tearing down the Grafana Extension instance")
			testutils.UninstallGrafanaExtension("inline")
		})

		It("should set expected datasources on all tenants", func() {
			By("Updating GrafanaInstance to trigger a reconciliation")
		})

		It("should set expected dashboards on all tenants", func() {
			By("Updating GrafanaInstance to trigger a reconciliation")
		})

		It("should set expected datasources on limited tenants", func() {
			By("Updating GrafanaInstance to trigger a reconciliation")
		})

		It("should set expected dashboards on limited tenants", func() {
			By("Updating GrafanaInstance to trigger a reconciliation")
		})
	})
})
