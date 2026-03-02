package e2e

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

var _ = Describe("Datasource lifecycle (update & delete)", Ordered, func() {
	const (
		tenantAFile    = "test/manifests/tenant-a.yaml"
		tenantBFile    = "test/manifests/tenant-b.yaml"
		datasourceFile = "test/manifests/datasource-loki.yaml"

		tenantAName = "tenant-a"
		tenantBName = "tenant-b"

		baseDatasourceUID = "loki-datasource"
	)

	var (
		ctx    = context.Background()
		k8sCli = testutils.NewK8SCli()

		orgAID, orgBID int64
	)

	orgByName := func(name string) (exists bool, id int, err error) {
		orgs, err := api.GetAllOrganizations(ctx)
		if err != nil {
			return false, 0, err
		}
		for _, o := range orgs {
			if o != nil && o.Name == name {
				return true, o.Id, nil
			}
		}
		return false, 0, nil
	}

	dsByUIDInOrg := func(uid string, orgID int64) (exists bool, err error) {
		datasources, err := api.GetAllDatasourcesInOrg(ctx, orgID)
		if err != nil {
			return false, err
		}
		for _, ds := range datasources {
			if ds != nil && ds.UID == uid {
				return true, nil
			}
		}
		return false, nil
	}

	dsNameByUIDInOrg := func(uid string, orgID int64) (string, error) {
		datasources, err := api.GetAllDatasourcesInOrg(ctx, orgID)
		if err != nil {
			return "", err
		}
		for _, ds := range datasources {
			if ds != nil && ds.UID == uid {
				return ds.Name, nil
			}
		}
		return "", fmt.Errorf("datasource %s not found in org %d", uid, orgID)
	}

	BeforeAll(func() {
		_, err := api.GetHealth(ctx)
		Expect(err).NotTo(HaveOccurred())

		By("applying tenant manifests")
		applyManifest(tenantAFile)
		applyManifest(tenantBFile)

		By("waiting for tenant orgs to exist")
		Eventually(func(g Gomega) {
			ok, id, err := orgByName(tenantAName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
			orgAID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
		Eventually(func(g Gomega) {
			ok, id, err := orgByName(tenantBName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
			orgBID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("applying base datasource")
		applyManifest(datasourceFile)

		uidA := baseDatasourceUID + "-" + tenantAName
		By("waiting for datasource to appear in tenant-a org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(uidA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		DeferCleanup(func() {
			deleteManifest(datasourceFile)
			deleteManifest(tenantAFile)
			deleteManifest(tenantBFile)
			_, _ = k8sCli.Delete("tenant", tenantAName).Do()
			_, _ = k8sCli.Delete("tenant", tenantBName).Do()
		})
	})

	It("propagates datasource spec changes to tenant organizations", func() {
		uidA := baseDatasourceUID + "-" + tenantAName
		uidB := baseDatasourceUID + "-" + tenantBName

		By("patching datasource name from 'Loki' to 'Loki Updated'")
		patchCmd := exec.Command("kubectl", "patch", "grafanadatasource", "loki-datasource",
			"-n", "telemetry",
			"--type=merge",
			"-p", `{"spec":{"datasource":{"name":"Loki Updated"}}}`)
		out, err := patchCmd.CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl patch failed: %s", string(out))

		By("verifying updated name in tenant-a org")
		Eventually(func(g Gomega) {
			name, err := dsNameByUIDInOrg(uidA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(name).To(Equal("Loki Updated"))
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("verifying updated name in tenant-b org")
		Eventually(func(g Gomega) {
			name, err := dsNameByUIDInOrg(uidB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(name).To(Equal("Loki Updated"))
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("patching datasource name back to 'Loki'")
		revertCmd := exec.Command("kubectl", "patch", "grafanadatasource", "loki-datasource",
			"-n", "telemetry",
			"--type=merge",
			"-p", `{"spec":{"datasource":{"name":"Loki"}}}`)
		out, err = revertCmd.CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl patch revert failed: %s", string(out))

		By("verifying reverted name in tenant-a org")
		Eventually(func(g Gomega) {
			name, err := dsNameByUIDInOrg(uidA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(name).To(Equal("Loki"))
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	It("removes tenant-scoped datasources when the CR is deleted", func() {
		uidA := baseDatasourceUID + "-" + tenantAName
		uidB := baseDatasourceUID + "-" + tenantBName

		By("confirming datasources exist before deletion")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(uidA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(uidB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("deleting the GrafanaDatasource CR")
		deleteManifest(datasourceFile)

		By("verifying datasource removed from tenant-a org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(uidA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("verifying datasource removed from tenant-b org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(uidB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})
})
