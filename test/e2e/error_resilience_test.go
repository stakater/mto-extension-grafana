package e2e

import (
	"context"
	"os/exec"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Error resilience: healthy tenants survive disruptions", Ordered, Label("e2e"), func() {
	var (
		ctx = context.Background()
	)

	const (
		tenantAFile    = "test/manifests/tenant-a.yaml"
		tenantBFile    = "test/manifests/tenant-b.yaml"
		datasourceFile = "test/manifests/datasource-loki.yaml"
		baseDSUID      = "loki-datasource"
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

	It("tenant-b datasources survive when tenant-a is deleted", func() {
		By("applying both tenants")
		out, err := exec.Command("kubectl", "apply", "-f", repoRelative(tenantAFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "apply tenant-a: %s", string(out))
		out, err = exec.Command("kubectl", "apply", "-f", repoRelative(tenantBFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "apply tenant-b: %s", string(out))

		var orgAID, orgBID int64

		By("waiting for tenant-a org to exist")
		Eventually(func(g Gomega) {
			ok, id, err := orgByName("tenant-a")
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
			orgAID = int64(id)
		}).WithTimeout(90 * time.Second).WithPolling(2 * time.Second).Should(Succeed())

		By("waiting for tenant-b org to exist")
		Eventually(func(g Gomega) {
			ok, id, err := orgByName("tenant-b")
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
			orgBID = int64(id)
		}).WithTimeout(90 * time.Second).WithPolling(2 * time.Second).Should(Succeed())

		By("applying datasource CR")
		out, err = exec.Command("kubectl", "apply", "-f", repoRelative(datasourceFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "apply datasource: %s", string(out))

		expectedUIDB := baseDSUID + "-tenant-b"

		By("waiting for datasource to appear in tenant-b org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedUIDB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("deleting tenant-a")
		out, err = exec.Command("kubectl", "delete",
			"-f", repoRelative(tenantAFile), "--ignore-not-found=true").CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "delete tenant-a: %s", string(out))

		By("waiting for tenant-a org to be removed")
		Eventually(func(g Gomega) {
			ok, _, err := orgByName("tenant-a")
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		// Suppress the unused variable warning — orgAID is captured in the Eventually
		// closure above to confirm the org existed before deletion.
		_ = orgAID

		By("verifying tenant-b datasource is still present (not disrupted)")
		Consistently(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedUIDB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "tenant-b datasource must survive tenant-a deletion")
		}).WithTimeout(30 * time.Second).WithPolling(5 * time.Second).Should(Succeed())
	})
})
