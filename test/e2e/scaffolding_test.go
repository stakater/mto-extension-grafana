package e2e

import (
	"context"
	"os/exec"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

var _ = Describe("Scaffolding annotation filtering", Ordered, func() {
	const (
		tenantAFile = "test/manifests/tenant-a.yaml"
		tenantBFile = "test/manifests/tenant-b.yaml"

		datasourceBaseFile     = "test/manifests/datasource-loki.yaml"
		dashboardBaseFile      = "test/manifests/dashboard-loki.yaml"
		datasourceDisabledFile = "test/manifests/datasource-loki-disabled.yaml"
		dashboardDisabledFile  = "test/manifests/dashboard-loki-disabled.yaml"
		datasourceTenantFile   = "test/manifests/datasource-loki-tenant-a.yaml"
		dashboardTenantFile    = "test/manifests/dashboard-loki-tenant-a.yaml"

		tenantAName = "tenant-a"
		tenantBName = "tenant-b"

		baseDatasourceUID     = "loki-datasource"
		baseDashboardUID      = "loki-dashboard"
		disabledDatasourceUID = "loki-datasource-disabled"
		disabledDashboardUID  = "loki-dashboard-disabled"
		tenantDatasourceUID   = "loki-datasource-tenant"
		tenantDashboardUID    = "loki-dashboard-tenant"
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

	dashboardByUIDInOrg := func(uid string, orgID int64) (exists bool, err error) {
		results, err := api.GetAllDashboardsInOrg(ctx, orgID, "")
		if err != nil {
			return false, err
		}
		for _, r := range results {
			if r != nil && !r.IsDeleted && r.UID == uid {
				return true, nil
			}
		}
		return false, nil
	}

	BeforeAll(func() {
		_, err := api.GetHealth(ctx)
		Expect(err).NotTo(HaveOccurred())

		By("applying tenant manifests")
		applyManifest(tenantAFile)
		applyManifest(tenantBFile)

		DeferCleanup(func() {
			deleteManifest(tenantAFile)
			deleteManifest(tenantBFile)
			_, _ = k8sCli.Delete("tenant", tenantAName).Do()
			_, _ = k8sCli.Delete("tenant", tenantBName).Do()
		})
	})

	It("provisions dashboards and datasources to all tenants by default", func() {
		By("ensuring tenant orgs exist")
		var orgAID, orgBID int64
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

		By("applying base datasource and dashboard")
		applyManifest(datasourceBaseFile)
		applyManifest(dashboardBaseFile)

		expectedUIDA := baseDatasourceUID + "-" + tenantAName
		expectedUIDB := baseDatasourceUID + "-" + tenantBName

		By("waiting for datasource to appear in both orgs")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedUIDA, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedUIDB, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("waiting for dashboard to appear in both orgs")
		Eventually(func(g Gomega) {
			ok, err := dashboardByUIDInOrg(baseDashboardUID, orgAID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
		Eventually(func(g Gomega) {
			ok, err := dashboardByUIDInOrg(baseDashboardUID, orgBID)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	It("skips dashboards and datasources when disabled annotation is set", func() {
		By("applying disabled datasource and dashboard")
		applyManifest(datasourceDisabledFile)
		applyManifest(dashboardDisabledFile)

		okA, orgAID, err := orgByName(tenantAName)
		Expect(err).NotTo(HaveOccurred())
		Expect(okA).To(BeTrue())
		okB, orgBID, err := orgByName(tenantBName)
		Expect(err).NotTo(HaveOccurred())
		Expect(okB).To(BeTrue())

		By("ensuring disabled datasource is not created in any org")
		Consistently(func(g Gomega) {
			ok, err := dsByUIDInOrg(disabledDatasourceUID+"-"+tenantAName, int64(orgAID))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(45 * time.Second).WithPolling(5 * time.Second).Should(Succeed())
		Consistently(func(g Gomega) {
			ok, err := dsByUIDInOrg(disabledDatasourceUID+"-"+tenantBName, int64(orgBID))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(45 * time.Second).WithPolling(5 * time.Second).Should(Succeed())

		By("ensuring disabled dashboard is not created in any org")
		Consistently(func(g Gomega) {
			ok, err := dashboardByUIDInOrg(disabledDashboardUID, int64(orgAID))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(45 * time.Second).WithPolling(5 * time.Second).Should(Succeed())
		Consistently(func(g Gomega) {
			ok, err := dashboardByUIDInOrg(disabledDashboardUID, int64(orgBID))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(45 * time.Second).WithPolling(5 * time.Second).Should(Succeed())
	})

	It("provisions dashboards and datasources only to allowed tenants", func() {
		By("applying tenant-scoped datasource and dashboard")
		applyManifest(datasourceTenantFile)
		applyManifest(dashboardTenantFile)

		okA, orgAID, err := orgByName(tenantAName)
		Expect(err).NotTo(HaveOccurred())
		Expect(okA).To(BeTrue())
		okB, orgBID, err := orgByName(tenantBName)
		Expect(err).NotTo(HaveOccurred())
		Expect(okB).To(BeTrue())

		expectedUIDA := tenantDatasourceUID + "-" + tenantAName

		By("waiting for datasource in allowed org")
		Eventually(func(g Gomega) {
			ok, err := dsByUIDInOrg(expectedUIDA, int64(orgAID))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("ensuring datasource is not created in disallowed org")
		Consistently(func(g Gomega) {
			ok, err := dsByUIDInOrg(tenantDatasourceUID+"-"+tenantBName, int64(orgBID))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(45 * time.Second).WithPolling(5 * time.Second).Should(Succeed())

		By("waiting for dashboard in allowed org")
		Eventually(func(g Gomega) {
			ok, err := dashboardByUIDInOrg(tenantDashboardUID, int64(orgAID))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue())
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("ensuring dashboard is not created in disallowed org")
		Consistently(func(g Gomega) {
			ok, err := dashboardByUIDInOrg(tenantDashboardUID, int64(orgBID))
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse())
		}).WithTimeout(45 * time.Second).WithPolling(5 * time.Second).Should(Succeed())
	})

	AfterAll(func() {
		By("cleaning up scaffolding test manifests")
		apply := func(path string) {
			p, err := safeRepoRelative(path)
			if err != nil {
				return
			}
			_, _ = exec.Command("kubectl", "delete", "-f", p, "--ignore-not-found=true").CombinedOutput()
		}
		apply(datasourceBaseFile)
		apply(dashboardBaseFile)
		apply(datasourceDisabledFile)
		apply(dashboardDisabledFile)
		apply(datasourceTenantFile)
		apply(dashboardTenantFile)
	})
})
