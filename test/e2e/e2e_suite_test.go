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
	"fmt"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiclient "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"

	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

// Expose these for specs
var (
	api         apiclient.Client
	grafana     utils.Application
	portForward testutils.K8SPortforward
)

// Run e2e tests using the Ginkgo runner.
func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	_, _ = fmt.Fprintf(GinkgoWriter, "Starting grafana-tenant-extension suite\n")
	RunSpecs(t, "e2e suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	grafana = utils.NewGrafanaInstance()

	By("creating grafana operator namespace")
	Expect(testutils.CreateGrafanaOperatorNamespace()).To(Succeed())

	By("asserting grafana namespace does not exist yet")
	var namespaces []string
	res, err := testutils.NewK8SCli().
		Get("ns", "").
		WithFormat("jsonpath", "range .items[*]", ".metadata.name", "\"\\n\"", "end").
		Do()
	Expect(err).ToNot(HaveOccurred())
	err = res.Object(&namespaces)
	Expect(err).ToNot(HaveOccurred())
	Expect(namespaces).ShouldNot(ContainElement(grafana.GetNamespace()))

	By("creating grafana namespace")
	_, err = testutils.NewK8SCli().Create("ns", grafana.GetNamespace()).Do()
	Expect(err).NotTo(HaveOccurred())

	By("installing Grafana Operator")
	Expect(testutils.InstallGrafanaOperator()).To(Succeed())

	By("creating a Grafana instance")
	Expect(testutils.InstallGrafana()).To(Succeed())

	By("waiting for Grafana service to be up")
	_, err = testutils.NewK8SCli().
		Wait("service", grafana.GetName()+"-service").
		For("jsonpath={.status.loadBalancer}").
		InNamespace(grafana.GetNamespace()).
		WithTimeout(5 * time.Minute).
		Do()
	Expect(err).NotTo(HaveOccurred())

	By("setting up API client from admin Secret")
	secret, err := testutils.GetSecret(grafana.GetSecretName(), grafana.GetNamespace())
	Expect(err).NotTo(HaveOccurred())
	Expect(secret.Data[utils.GrafanaAdminUserKey]).NotTo(BeEmpty())
	Expect(secret.Data[utils.GrafanaAdminPasswordKey]).NotTo(BeEmpty())
	api = apiclient.NewHTTPClient(
		"http://127.0.0.1:13000",
		string(secret.Data[utils.GrafanaAdminUserKey]),
		string(secret.Data[utils.GrafanaAdminPasswordKey]),
	)

	By("starting port-forward for Grafana instance")
	portForward = testutils.NewK8SPortforward(
		"service/"+grafana.GetName()+"-service",
		grafana.GetNamespace(),
		13000,
		grafana.GetServicePort(),
	)
	portForward.Start()
})

var _ = AfterSuite(func() {
	if portForward != nil {
		By("stopping port-forward for Grafana instance")
		_ = portForward.Stop()
	}

	By("deleting Grafana instance")
	testutils.UninstallGrafana()

	By("uninstalling Grafana operator")
	testutils.UninstallGrafanaOperator()

	By("deleting grafana namespace")
	_, _ = testutils.NewK8SCli().Delete("ns", grafana.GetNamespace()).Do()

	By("deleting grafana operator namespace")
	_ = testutils.DeleteGrafanaOperatorNamespace()
})
