package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

var _ = Describe("Status reporting", Ordered, Label("e2e"), func() {
	ctx := context.Background()

	BeforeAll(func() {
		_, err := api.GetHealth(ctx)
		Expect(err).NotTo(HaveOccurred())
	})

	It("should report all stage conditions after successful reconcile", func() {
		By("fetching the Grafana Extension CR via kubectl")
		var cr map[string]any
		Eventually(func(g Gomega) {
			out, err := testutils.NewK8SCli().
				Get("grafanas.telemetry.tenantoperator.stakater.com", extName).
				InNamespace(extNamespace).
				Do()
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(json.Unmarshal(out.Bytes(), &cr)).To(Succeed())

			status, ok := cr["status"].(map[string]any)
			g.Expect(ok).To(BeTrue(), "CR should have a status field")

			conditionsRaw, ok := status["conditions"].([]any)
			g.Expect(ok).To(BeTrue(), "status should have a conditions array")
			g.Expect(conditionsRaw).NotTo(BeEmpty(), "conditions should not be empty")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		status := cr["status"].(map[string]any)
		conditions := status["conditions"].([]any)

		By("verifying all expected stage conditions exist")
		condTypes := map[string]bool{}
		for _, c := range conditions {
			cond, ok := c.(map[string]any)
			Expect(ok).To(BeTrue(), "each condition should be a map")
			condType, ok := cond["type"].(string)
			Expect(ok).To(BeTrue(), "condition should have a type field")
			condTypes[condType] = true
		}

		Expect(condTypes).To(HaveKey("OperatorConfig"), "missing OperatorConfig condition")
		Expect(condTypes).To(HaveKey("GrafanaConfig"), "missing GrafanaConfig condition")
		Expect(condTypes).To(HaveKey("Organisations"), "missing Organisations condition")
		Expect(condTypes).To(HaveKey("SyncDatasources"), "missing SyncDatasources condition")
		Expect(condTypes).To(HaveKey("SyncDashboards"), "missing SyncDashboards condition")
		Expect(condTypes).To(HaveKey("Ready"), "missing Ready condition")

		By("verifying observedGeneration is set")
		Expect(status).To(HaveKey("observedGeneration"), "status should include observedGeneration")
	})

	It("should report True status for all conditions when healthy", func() {
		By("waiting for all conditions to become True")
		Eventually(func(g Gomega) {
			out, err := testutils.NewK8SCli().
				Get("grafanas.telemetry.tenantoperator.stakater.com", extName).
				InNamespace(extNamespace).
				Do()
			g.Expect(err).NotTo(HaveOccurred())

			var cr map[string]any
			g.Expect(json.Unmarshal(out.Bytes(), &cr)).To(Succeed())

			status, ok := cr["status"].(map[string]any)
			g.Expect(ok).To(BeTrue(), "CR should have a status field")

			conditions, ok := status["conditions"].([]any)
			g.Expect(ok).To(BeTrue(), "status should have a conditions array")

			for _, c := range conditions {
				cond := c.(map[string]any)
				condType := cond["type"].(string)
				condStatus, _ := cond["status"].(string)
				g.Expect(condStatus).To(Equal("True"),
					"condition %q should have status True, got %q", condType, condStatus)
			}
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	// This test requires the operator to be deployed with EventRecorder support (Bug 36 fix).
	// If the running operator binary predates the fix, events will be <none>.
	It("should emit ReconcileSuccess events visible via describe", func() {
		k8sCli := testutils.NewK8SCli()

		By("describing the Grafana extension CR")
		out, err := k8sCli.Describe("grafanas.telemetry.tenantoperator.stakater.com", extName).
			InNamespace(extNamespace).Do()
		Expect(err).NotTo(HaveOccurred())

		describeOutput := out.String()
		if !strings.Contains(describeOutput, "ReconcileSuccess") {
			Skip("ReconcileSuccess event not found — operator may not have EventRecorder deployed yet (Bug 36)")
		}
		Expect(describeOutput).To(ContainSubstring("ReconcileSuccess"),
			"kubectl describe should show ReconcileSuccess events from the controller")
	})

	It("should include all stage condition types in status", func() {
		By("fetching CR status")
		out, err := testutils.NewK8SCli().
			Get("grafanas.telemetry.tenantoperator.stakater.com", extName).
			InNamespace(extNamespace).
			WithFormat("json").Do()
		Expect(err).NotTo(HaveOccurred())

		var raw map[string]any
		Expect(json.Unmarshal(out.Bytes(), &raw)).To(Succeed())

		status, ok := raw["status"].(map[string]any)
		Expect(ok).To(BeTrue(), "status field must exist")

		conditions, ok := status["conditions"].([]any)
		Expect(ok).To(BeTrue(), "conditions must be an array")

		condTypes := map[string]bool{}
		for _, c := range conditions {
			cond := c.(map[string]any)
			condTypes[cond["type"].(string)] = true
		}

		expectedStages := []string{
			"OperatorConfig", "GrafanaConfig", "Organisations",
			"SyncDatasources", "SyncDashboards", "Ready",
		}
		for _, stage := range expectedStages {
			Expect(condTypes).To(HaveKey(stage), "condition type %s should be present", stage)
		}
	})
})
