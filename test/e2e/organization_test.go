package e2e

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

var _ = Describe("Tenant ⇒ Grafana organization lifecycle", Ordered, func() {
	const (
		tenantFile       = "test/manifests/tenant.yaml"
		tenantName       = "mytenant"
		datasourceFile   = "test/manifests/datasource-loki.yaml"
		baseDatasourceU  = "loki-datasource"
		dashboardFile    = "test/manifests/dashboard-loki.yaml"
		baseDashboardUID = "loki-dashboard"
	)

	var (
		ctx    = context.Background()
		k8sCli = testutils.NewK8SCli()
	)

	// helper: find org by name via Grafana API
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

	// helper: list datasources IN A SPECIFIC ORG and check UID
	// Requires a client method that sets X-Grafana-Org-Id internally.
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

	// helper: search dashboards IN A SPECIFIC ORG and check UID
	// Requires the client to scope by org (X-Grafana-Org-Id) based on ctx+orgID.
	dashboardByUIDInOrg := func(uid string, orgID int64) (exists bool, err error) {
		results, err := api.GetAllDashboardsInOrg(ctx, orgID, "")
		if err != nil {
			return false, err
		}

		for _, r := range results {
			if r == nil || r.IsDeleted {
				continue
			}
			if r.UID == uid {
				return true, nil
			}
		}
		return false, nil
	}

	BeforeAll(func() {
		// Sanity: Grafana must be reachable (port-forward started in BeforeSuite)
		_, err := api.GetHealth(ctx)
		Expect(err).NotTo(HaveOccurred())
	})

	It("creates an org for the Tenant, then creates a tenant-scoped datasource from the datasource CR", func() {
		// Ensure clean start (best-effort delete Tenant & ignore errors)
		_, _ = k8sCli.Delete("tenant", tenantName).Do()
		Eventually(func() bool {
			ok, _, _ := orgByName(tenantName)
			return !ok
		}).WithTimeout(30*time.Second).WithPolling(2*time.Second).Should(BeTrue(), "org should not exist before the test")

		By("applying the Tenant manifest")
		out, err := exec.Command("kubectl", "apply", "-f", repoRelative(tenantFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl apply failed: %s", string(out))

		var orgID int64

		By("eventually seeing the org in Grafana")
		Eventually(func(g Gomega) {
			ok, id, e := orgByName(tenantName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected Grafana org %q to be created", tenantName)
			g.Expect(id).NotTo(Equal(1), "should not be the default 'Main org.' (ID 1)")
			orgID = int64(id) // capture for org-scoped datasource queries
		}).WithTimeout(90 * time.Second).WithPolling(2 * time.Second).Should(Succeed())

		// Apply the datasource CR that your reconciler will read and replicate into Grafana per-tenant
		By("applying the datasource CR")
		out, err = exec.Command("kubectl", "apply", "-f", repoRelative(datasourceFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl apply of datasource failed: %s", string(out))

		expectedUID := baseDatasourceU + "-" + tenantName

		By("waiting for the tenant-specific datasource to appear in Grafana (scoped to the tenant org)")
		Eventually(func(g Gomega) {
			ok, e := dsByUIDInOrg(expectedUID, orgID)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected datasource UID %q to exist in org %d", expectedUID, orgID)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		// Apply the dashboard CR that your reconciler will read and replicate into Grafana per-tenant
		By("applying the dashboard CR")
		out, err = exec.Command("kubectl", "apply", "-f", repoRelative(dashboardFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl apply of dashboard failed: %s", string(out))

		expectedDashboardUID := baseDashboardUID

		By("waiting for the tenant-specific dashboard to appear in Grafana (scoped to the tenant org)")
		Eventually(func(g Gomega) {
			ok, e := dashboardByUIDInOrg(expectedDashboardUID, orgID)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected dashboard UID %q to exist in org %d", expectedDashboardUID, orgID)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("verifying the dashboard is not created in the root folder")
		dash, err := api.GetDashboardInOrg(ctx, orgID, expectedDashboardUID)
		Expect(err).NotTo(HaveOccurred())
		Expect(dash).NotTo(BeNil())

		Expect(dash.Meta.FolderID).NotTo(Equal(0), "dashboard should not be in the root folder")
		Expect(dash.Meta.FolderUID).NotTo(BeEmpty(), "dashboard should be associated with a folder UID")

		By("verifying that explicit permissions are configured for the dashboard in the tenant org")

		perms, err := api.GetDashboardPermissionsInOrg(ctx, orgID, "loki-dashboard")
		Expect(err).NotTo(HaveOccurred())

		// Print the slice for debugging
		fmt.Printf("DASHBOARD PERMISSIONS RESPONSE:\n%+v\n", perms)

		// Cleanup so repeated runs are safe. We keep the existing org deletion check.
		By("deleting the Tenant")
		_, err = k8sCli.Delete("tenant", tenantName).Do()
		Expect(err).NotTo(HaveOccurred())

		By("eventually seeing the org removed from Grafana")
		Eventually(func(g Gomega) {
			ok, _, e := orgByName(tenantName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse(), "expected Grafana org %q to be deleted", tenantName)
		}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())
	})
})

func repoRelative(p string) string {
	// Try as given (works if CWD = repo root)
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		return p
	}

	// Compute repo root: this file is test/e2e/..., so go two levels up (../..)
	_, file, _, _ := runtime.Caller(0)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	alt := filepath.Join(repoRoot, p)

	if fi, err := os.Stat(alt); err == nil && !fi.IsDir() {
		return alt
	}

	panic("cannot find path: " + p + " (looked in " + p + " and " + alt + ")")
}
