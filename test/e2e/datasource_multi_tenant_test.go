package e2e

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

var _ = Describe("Datasource multi-tenant scoping", Ordered, Label("e2e"), func() {
	const (
		tenantAFile = "test/manifests/tenant-a.yaml"
		tenantBFile = "test/manifests/tenant-b.yaml"

		datasourceLokiFile  = "test/manifests/datasource-loki.yaml"
		datasourceMimirFile = "test/manifests/datasource-mimir.yaml"

		tenantAName = "tenant-a"
		tenantBName = "tenant-b"

		lokiBaseUID  = "loki-datasource"
		mimirBaseUID = "mimir-datasource"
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

	dsCountInOrg := func(orgID int64) (int, error) {
		datasources, err := api.GetAllDatasourcesInOrg(ctx, orgID)
		if err != nil {
			return 0, err
		}
		return len(datasources), nil
	}

	BeforeAll(func() {
		_, err := api.GetHealth(ctx)
		Expect(err).NotTo(HaveOccurred())

		By("applying tenant manifests")
		applyManifest(tenantAFile)
		applyManifest(tenantBFile)

		By("waiting for tenant-a org to exist")
		Eventually(func(g Gomega) {
			ok, id, err := orgByName(tenantAName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected org for %q", tenantAName)
			orgAID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("waiting for tenant-b org to exist")
		Eventually(func(g Gomega) {
			ok, id, err := orgByName(tenantBName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected org for %q", tenantBName)
			orgBID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		DeferCleanup(func() {
			deleteManifest(datasourceLokiFile)
			deleteManifest(datasourceMimirFile)
			deleteManifest(tenantAFile)
			deleteManifest(tenantBFile)
			_, _ = k8sCli.Delete("tenant", tenantAName).Do()
			_, _ = k8sCli.Delete("tenant", tenantBName).Do()
		})
	})

	It("creates tenant-scoped Loki datasources in both orgs", func() {
		By("applying Loki datasource CR")
		applyManifest(datasourceLokiFile)

		expectedUIDA := lokiBaseUID + "-" + tenantAName
		expectedUIDB := lokiBaseUID + "-" + tenantBName

		By("waiting for Loki datasource to appear in tenant-a org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedUIDA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected datasource UID %q in org %d", expectedUIDA, orgAID)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("waiting for Loki datasource to appear in tenant-b org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedUIDB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected datasource UID %q in org %d", expectedUIDB, orgBID)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("verifying tenant-a UID does not appear in tenant-b org")
		ok, err := dsByUIDInOrg(expectedUIDA, orgBID)
		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeFalse(), "tenant-a scoped UID %q should not exist in tenant-b org", expectedUIDA)

		By("verifying tenant-b UID does not appear in tenant-a org")
		ok, err = dsByUIDInOrg(expectedUIDB, orgAID)
		Expect(err).NotTo(HaveOccurred())
		Expect(ok).To(BeFalse(), "tenant-b scoped UID %q should not exist in tenant-a org", expectedUIDB)
	})

	It("creates tenant-scoped Mimir datasources in both orgs alongside Loki", func() {
		By("applying Mimir datasource CR")
		applyManifest(datasourceMimirFile)

		expectedMimirA := mimirBaseUID + "-" + tenantAName
		expectedMimirB := mimirBaseUID + "-" + tenantBName

		By("waiting for Mimir datasource to appear in tenant-a org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedMimirA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected datasource UID %q in org %d", expectedMimirA, orgAID)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("waiting for Mimir datasource to appear in tenant-b org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedMimirB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected datasource UID %q in org %d", expectedMimirB, orgBID)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("verifying both Loki and Mimir datasources coexist in tenant-a org")
		expectedLokiA := lokiBaseUID + "-" + tenantAName
		okLoki, err := dsByUIDInOrg(expectedLokiA, orgAID)
		Expect(err).NotTo(HaveOccurred())
		Expect(okLoki).To(BeTrue(), "Loki datasource should still exist in tenant-a org")

		okMimir, err := dsByUIDInOrg(expectedMimirA, orgAID)
		Expect(err).NotTo(HaveOccurred())
		Expect(okMimir).To(BeTrue(), "Mimir datasource should exist in tenant-a org")
	})

	It("removes datasources from tenant orgs when a datasource CR is deleted", func() {
		expectedMimirA := mimirBaseUID + "-" + tenantAName
		expectedMimirB := mimirBaseUID + "-" + tenantBName

		By("recording datasource count in tenant-a before deletion")
		countBefore, err := dsCountInOrg(orgAID)
		Expect(err).NotTo(HaveOccurred())
		Expect(countBefore).To(BeNumerically(">=", 2), "should have at least Loki + Mimir datasources")

		By("deleting the Mimir datasource CR")
		deleteManifest(datasourceMimirFile)

		By("verifying Mimir datasource removed from tenant-a org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedMimirA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse(), "Mimir datasource should be removed from tenant-a org")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("verifying Mimir datasource removed from tenant-b org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedMimirB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse(), "Mimir datasource should be removed from tenant-b org")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("verifying Loki datasource is unaffected in both orgs")
		expectedLokiA := lokiBaseUID + "-" + tenantAName
		expectedLokiB := lokiBaseUID + "-" + tenantBName

		okA, err := dsByUIDInOrg(expectedLokiA, orgAID)
		Expect(err).NotTo(HaveOccurred())
		Expect(okA).To(BeTrue(), "Loki datasource should still exist in tenant-a org")

		okB, err := dsByUIDInOrg(expectedLokiB, orgBID)
		Expect(err).NotTo(HaveOccurred())
		Expect(okB).To(BeTrue(), "Loki datasource should still exist in tenant-b org")
	})

	It("removes tenant-scoped datasources when a tenant is deleted", func() {
		expectedLokiB := lokiBaseUID + "-" + tenantBName

		By("confirming Loki datasource exists in tenant-b org before deletion")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedLokiB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(30 * time.Second).WithPolling(3 * time.Second).Should(Succeed())

		By("deleting tenant-b")
		_, err := k8sCli.Delete("tenant", tenantBName).Do()
		Expect(err).NotTo(HaveOccurred())

		By("verifying tenant-b org is removed from Grafana")
		Eventually(func(g Gomega) {
			ok, _, e := orgByName(tenantBName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse(), "tenant-b org should be deleted")
		}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())

		By("verifying Loki datasource still exists in tenant-a org")
		expectedLokiA := lokiBaseUID + "-" + tenantAName
		okA, err := dsByUIDInOrg(expectedLokiA, orgAID)
		Expect(err).NotTo(HaveOccurred())
		Expect(okA).To(BeTrue(), "Loki datasource in tenant-a should not be affected by tenant-b deletion")
	})
})
