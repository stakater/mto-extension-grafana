package e2e

import (
	"context"
	"os/exec"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

var _ = Describe("Complete tenant lifecycle", Ordered, Label("e2e"), func() {
	const (
		tenantAFile = "test/manifests/tenant-a.yaml"
		tenantBFile = "test/manifests/tenant-b.yaml"

		tenantAName = "tenant-a"
		tenantBName = "tenant-b"
	)

	var (
		ctx    = context.Background()
		k8sCli = testutils.NewK8SCli()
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

	orgCount := func() (int, error) {
		orgs, err := api.GetAllOrganizations(ctx)
		if err != nil {
			return 0, err
		}
		return len(orgs), nil
	}

	BeforeAll(func() {
		_, err := api.GetHealth(ctx)
		Expect(err).NotTo(HaveOccurred())

		By("ensuring clean state: removing any leftover tenants")
		_, _ = k8sCli.Delete("tenant", tenantAName).Do()
		_, _ = k8sCli.Delete("tenant", tenantBName).Do()
		// Also clean up mytenant which may be orphaned from a previous organization_test failure
		_, _ = k8sCli.Delete("tenant", "mytenant").Do()

		Eventually(func(g Gomega) {
			okA, _, _ := orgByName(tenantAName)
			okB, _, _ := orgByName(tenantBName)
			okM, _, _ := orgByName("mytenant")
			g.Expect(okA).To(BeFalse(), "org %q should not exist before test", tenantAName)
			g.Expect(okB).To(BeFalse(), "org %q should not exist before test", tenantBName)
			g.Expect(okM).To(BeFalse(), "org %q should not exist before test", "mytenant")
		}).WithTimeout(60 * time.Second).WithPolling(2 * time.Second).Should(Succeed())
	})

	It("creates an org when tenant-a is applied", func() {
		By("applying tenant-a manifest")
		out, err := exec.Command("kubectl", "apply", "-f", repoRelative(tenantAFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl apply failed: %s", string(out))

		By("eventually seeing the org for tenant-a in Grafana")
		Eventually(func(g Gomega) {
			ok, id, e := orgByName(tenantAName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected Grafana org %q to be created", tenantAName)
			g.Expect(id).NotTo(Equal(1), "should not be the default 'Main Org.' (ID 1)")
		}).WithTimeout(90 * time.Second).WithPolling(2 * time.Second).Should(Succeed())
	})

	It("creates an org when tenant-b is applied alongside tenant-a", func() {
		By("applying tenant-b manifest")
		out, err := exec.Command("kubectl", "apply", "-f", repoRelative(tenantBFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl apply failed: %s", string(out))

		By("eventually seeing the org for tenant-b in Grafana")
		Eventually(func(g Gomega) {
			ok, id, e := orgByName(tenantBName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected Grafana org %q to be created", tenantBName)
			g.Expect(id).NotTo(Equal(1), "should not be the default 'Main Org.' (ID 1)")
		}).WithTimeout(90 * time.Second).WithPolling(2 * time.Second).Should(Succeed())

		By("verifying both orgs co-exist")
		okA, _, errA := orgByName(tenantAName)
		Expect(errA).NotTo(HaveOccurred())
		Expect(okA).To(BeTrue(), "tenant-a org should still exist")

		okB, _, errB := orgByName(tenantBName)
		Expect(errB).NotTo(HaveOccurred())
		Expect(okB).To(BeTrue(), "tenant-b org should exist")
	})

	It("removes only tenant-a org when tenant-a is deleted", func() {
		By("recording org count before deletion")
		countBefore, err := orgCount()
		Expect(err).NotTo(HaveOccurred())

		By("deleting tenant-a")
		_, err = k8sCli.Delete("tenant", tenantAName).Do()
		Expect(err).NotTo(HaveOccurred())

		By("eventually seeing tenant-a org removed from Grafana")
		Eventually(func(g Gomega) {
			ok, _, e := orgByName(tenantAName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse(), "expected Grafana org %q to be deleted", tenantAName)
		}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())

		By("verifying tenant-b org is still present")
		okB, _, errB := orgByName(tenantBName)
		Expect(errB).NotTo(HaveOccurred())
		Expect(okB).To(BeTrue(), "tenant-b org should not be affected by tenant-a deletion")

		By("verifying org count decreased by exactly one")
		Eventually(func(g Gomega) {
			countAfter, e := orgCount()
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(countAfter).To(Equal(countBefore - 1))
		}).WithTimeout(30 * time.Second).WithPolling(2 * time.Second).Should(Succeed())
	})

	It("removes tenant-b org leaving only Main Org", func() {
		By("deleting tenant-b")
		_, err := k8sCli.Delete("tenant", tenantBName).Do()
		Expect(err).NotTo(HaveOccurred())

		By("eventually seeing tenant-b org removed from Grafana")
		Eventually(func(g Gomega) {
			ok, _, e := orgByName(tenantBName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse(), "expected Grafana org %q to be deleted", tenantBName)
		}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())

		By("verifying only Main Org. remains")
		Eventually(func(g Gomega) {
			orgs, e := api.GetAllOrganizations(ctx)
			g.Expect(e).NotTo(HaveOccurred())
			// Filter out nil entries
			var names []string
			for _, o := range orgs {
				if o != nil {
					names = append(names, o.Name)
				}
			}
			g.Expect(names).To(ConsistOf("Main Org."), "only Main Org. should remain, got: %v", names)
		}).WithTimeout(30 * time.Second).WithPolling(2 * time.Second).Should(Succeed())
	})

	AfterAll(func() {
		By("cleaning up any leftover tenant resources")
		deleteManifest(tenantAFile)
		deleteManifest(tenantBFile)
		_, _ = k8sCli.Delete("tenant", tenantAName).Do()
		_, _ = k8sCli.Delete("tenant", tenantBName).Do()
	})
})
