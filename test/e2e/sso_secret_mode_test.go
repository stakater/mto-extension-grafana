package e2e

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	secretModeExtFile    = "test/manifests/grafana-extension-secret-e2e.yaml"
	ssoSecretValuesFile  = "test/manifests/grafana-ext-secret-values.yaml"
	demoExtFile          = "test/manifests/grafana-ext-inline-demo.yaml"
	ssoSecretTenantFile  = "test/manifests/tenant-a.yaml"
	ssoSecretTenantName  = "tenant-a"
	ssoSecretName        = "grafana-sso-credentials"
	ssoSecretNamespace   = "mto-extension-grafana-system"
	originalClientID     = "fake-client"
	updatedClientID      = "updated-client"
)

var _ = Describe("SSO secret mode reconciliation", Ordered, Label("e2e", "sso", "secret"), func() {
	ctx := context.Background()

	BeforeAll(func() {
		By("removing the demo inline-SSO extension to avoid conflicting SSO settings")
		deleteManifest(demoExtFile)

		By("applying the Tenant manifest so orgMapping is non-empty")
		applyManifest(ssoSecretTenantFile)

		By("applying the SSO credentials secret")
		applyManifest(ssoSecretValuesFile)

		By("switching extension to secret SSO mode")
		applyManifest(secretModeExtFile)

		DeferCleanup(func() {
			By("reverting extension to base (disabled) manifest")
			applyManifest(baseExtFile)

			By("deleting the SSO credentials secret")
			deleteManifest(ssoSecretValuesFile)

			By("deleting the Tenant")
			deleteManifest(ssoSecretTenantFile)

			By("restoring the demo inline-SSO extension")
			applyManifest(demoExtFile)
		})
	})

	It("applies SSO settings from the referenced secret", func() {
		Eventually(func(g Gomega) {
			settings, err := api.GetSsoSettings(ctx, "generic_oauth")
			if err != nil {
				errMsg := strings.ToLower(err.Error())
				if strings.Contains(errMsg, "status 404") ||
					strings.Contains(errMsg, "not found") {
					Skip("Grafana SSO settings endpoint not available")
				}
			}
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(settings).NotTo(BeNil())
			g.Expect(settings.Settings).NotTo(BeNil())

			clientID := fmt.Sprintf("%v", settings.Settings["clientId"])
			g.Expect(clientID).To(Equal(originalClientID),
				"SSO clientId should match the secret's value")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	It("updates SSO settings when the secret data changes", func() {
		By("patching the SSO secret with a new clientId")
		patchCmd := exec.Command("kubectl", "patch", "secret", ssoSecretName,
			"-n", ssoSecretNamespace,
			"--type=json",
			`-p=[{"op":"replace","path":"/data/clientId","value":"dXBkYXRlZC1jbGllbnQ="}]`,
		)
		out, err := patchCmd.CombinedOutput()
		Expect(err).NotTo(HaveOccurred(),
			"kubectl patch secret failed: %s", string(out))

		By("waiting for Grafana SSO settings to reflect the updated clientId")
		Eventually(func(g Gomega) {
			settings, err := api.GetSsoSettings(ctx, "generic_oauth")
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(settings).NotTo(BeNil())
			g.Expect(settings.Settings).NotTo(BeNil())

			clientID := fmt.Sprintf("%v", settings.Settings["clientId"])
			g.Expect(clientID).To(Equal(updatedClientID),
				"SSO clientId should update after secret patch")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})
})
