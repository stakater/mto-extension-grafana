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

// Exposed for specs
var (
	api         apiclient.Client
	grafana     utils.Application
	portForward testutils.K8SPortforward

	pfReady bool // set to true once /api/health succeeds at least once
)

const (
	grafanaExtManifestPath = "test/manifests/grafana-extension.yaml"
	extNamespace           = "grafana-extension-system" // must match metadata.namespace in the manifest
	extName                = "grafana-sample"
)

// Run e2e tests using the Ginkgo runner.
func TestE2E(t *testing.T) {
	RegisterFailHandler(Fail)
	_, _ = fmt.Fprintf(GinkgoWriter, "Starting grafana-tenant-extension suite\n")
	RunSpecs(t, "e2e suite")
}

var _ = BeforeSuite(func() {
	// Logger to Ginkgo
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	// Assume operator + instance are already installed by Makefile
	grafana = utils.NewGrafanaInstance()

	By("fetching admin credentials from Secret (created by operator)")
	secret, err := testutils.GetSecret(grafana.GetSecretName(), grafana.GetNamespace())
	Expect(err).ToNot(HaveOccurred(), "admin Secret must exist in %s", grafana.GetNamespace())
	Expect(secret.Data[utils.GrafanaAdminUserKey]).NotTo(BeEmpty(), "GF_SECURITY_ADMIN_USER missing")
	Expect(secret.Data[utils.GrafanaAdminPasswordKey]).NotTo(BeEmpty(), "GF_SECURITY_ADMIN_PASSWORD missing")

	By("constructing Grafana API client (localhost:13000 via port-forward)")
	api = apiclient.NewHTTPClient(
		"http://127.0.0.1:13000",
		string(secret.Data[utils.GrafanaAdminUserKey]),
		string(secret.Data[utils.GrafanaAdminPasswordKey]),
	)

	By("starting port-forward to Grafana service")
	portForward = testutils.NewK8SPortforward(
		"service/"+grafana.GetName()+"-service",
		grafana.GetNamespace(),
		13000,                    // local port
		grafana.GetServicePort(), // remote service port (usually 3000)
	)
	// Start is async/best-effort in our helper; don't assume readiness here.
	portForward.Start()

	By("waiting for Grafana API to become reachable via port-forward")
	ctx := context.Background()
	Eventually(func(g Gomega) {
		// Poll /api/health until it succeeds; tolerate transient connection errors while PF settles.
		_, err := api.GetHealth(ctx)
		if err == nil {
			pfReady = true
		}
		g.Expect(err).NotTo(HaveOccurred())
	}).WithTimeout(90*time.Second).
		WithPolling(2*time.Second).
		Should(Succeed(), "Grafana /api/health should become reachable on 127.0.0.1:13000")

	By("applying the Grafana Extension CR (telemetry.tenantoperator.stakater.com/v1alpha1, kind Grafana)")
	cmd := exec.Command("kubectl", "apply", "-f", grafanaExtManifestPath)
	_, err = testutils.Run(cmd)
	Expect(err).NotTo(HaveOccurred(), "kubectl apply failed for %s", grafanaExtManifestPath)

	By("waiting for the Grafana Extension CR to exist")
	Eventually(func() error {
		// Use the plural GVR form to avoid Kind registration issues.
		_, err := testutils.NewK8SCli().
			Get("grafanas.telemetry.tenantoperator.stakater.com", extName).
			InNamespace(extNamespace).
			Do()
		return err
	}).WithTimeout(60*time.Second).
		WithPolling(2*time.Second).
		Should(Succeed(), "expected Grafana extension CR %s/%s to be created", extNamespace, extName)
})

var _ = AfterSuite(func() {
	// No cluster teardown here; handled by Makefile if needed.
	if portForward != nil && pfReady {
		By("stopping port-forward for Grafana instance")
		// Be defensive: avoid panicking if the helper has nil internals.
		defer func() { _ = recover() }()
		_ = portForward.Stop()
	}
})
