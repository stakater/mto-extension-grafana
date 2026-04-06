package e2e

import (
	"context"
	"encoding/json"
	"os/exec"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
)

var _ = Describe("Dashboard datasource reference replacement", Ordered, Label("e2e"), func() {
	const (
		tenantFile     = "test/manifests/tenant.yaml"
		tenantName     = "mytenant"
		datasourceFile = "test/manifests/datasource-loki.yaml"
		dashboardFile  = "test/manifests/dashboard-loki.yaml"
		dashboardUID   = "loki-dashboard"
		baseDSUID      = "loki-datasource"
	)

	var (
		ctx   = context.Background()
		orgID int64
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

	BeforeAll(func() {
		_, err := api.GetHealth(ctx)
		Expect(err).NotTo(HaveOccurred())

		By("applying tenant (idempotent)")
		out, err := exec.Command("kubectl", "apply", "-f", repoRelative(tenantFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl apply tenant failed: %s", string(out))

		By("waiting for tenant org to exist")
		Eventually(func(g Gomega) {
			ok, id, e := orgByName(tenantName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected org %q to be created", tenantName)
			orgID = int64(id)
		}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("applying datasource CR (idempotent)")
		out, err = exec.Command("kubectl", "apply", "-f", repoRelative(datasourceFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl apply datasource failed: %s", string(out))

		By("waiting for tenant-scoped datasource")
		expectedDSUID := baseDSUID + "-" + tenantName
		Eventually(func(g Gomega) {
			datasources, e := api.GetAllDatasourcesInOrg(ctx, orgID)
			g.Expect(e).NotTo(HaveOccurred())
			found := false
			for _, ds := range datasources {
				if ds != nil && ds.UID == expectedDSUID {
					found = true
					break
				}
			}
			g.Expect(found).To(BeTrue(), "expected datasource %q in org %d", expectedDSUID, orgID)
		}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("applying dashboard CR (idempotent)")
		out, err = exec.Command("kubectl", "apply", "-f", repoRelative(dashboardFile)).CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "kubectl apply dashboard failed: %s", string(out))

		By("waiting for dashboard to appear in tenant org")
		Eventually(func(g Gomega) {
			dash, e := api.GetDashboardInOrg(ctx, orgID, dashboardUID)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(dash).NotTo(BeNil())
		}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	AfterAll(func() {
		// Resources are left in place — other e2e tests may depend on them.
		// The cluster is ephemeral (Kind), so cleanup is not required.
	})

	// Bug 19: verify target-level datasource UIDs are replaced in tenant org
	It("should replace datasource UIDs in panel targets (Bug 19)", func() {
		var raw map[string]interface{}
		err := api.RequestWithOrgID(ctx, httpclient.GET, "/api/dashboards/uid/"+dashboardUID, orgID, nil, &raw, true)
		Expect(err).NotTo(HaveOccurred())

		dashMap, ok := raw["dashboard"].(map[string]interface{})
		Expect(ok).To(BeTrue(), "response should contain 'dashboard' object")

		panels, ok := dashMap["panels"].([]interface{})
		Expect(ok).To(BeTrue(), "dashboard should contain 'panels' array")
		Expect(panels).NotTo(BeEmpty())

		expectedUID := baseDSUID + "-" + tenantName // tenant-scoped UID: loki-datasource-mytenant

		for _, p := range panels {
			panel, ok := p.(map[string]interface{})
			if !ok {
				continue
			}

			// Check panel-level datasource
			if ds, ok := panel["datasource"].(map[string]interface{}); ok {
				if dsType, _ := ds["type"].(string); dsType == "loki" {
					Expect(ds["uid"]).To(Equal(expectedUID),
						"panel-level datasource UID should be %q, got %q", expectedUID, ds["uid"])
				}
			}

			// Check target-level datasources (Bug 19)
			targets, ok := panel["targets"].([]interface{})
			if !ok {
				continue
			}
			for _, t := range targets {
				target, ok := t.(map[string]interface{})
				if !ok {
					continue
				}
				ds, ok := target["datasource"].(map[string]interface{})
				if !ok {
					continue
				}
				dsType, _ := ds["type"].(string)
				if dsType == "loki" {
					Expect(ds["uid"]).To(Equal(expectedUID),
						"Bug 19: target datasource UID should be %q, got %q", expectedUID, ds["uid"])
				}
			}
		}
	})

	// Verify panel and target datasource types are preserved
	It("should preserve datasource type in both panels and targets", func() {
		var raw map[string]interface{}
		err := api.RequestWithOrgID(ctx, httpclient.GET, "/api/dashboards/uid/"+dashboardUID, orgID, nil, &raw, true)
		Expect(err).NotTo(HaveOccurred())

		dashBytes, err := json.Marshal(raw["dashboard"])
		Expect(err).NotTo(HaveOccurred())

		var dashMap map[string]interface{}
		err = json.Unmarshal(dashBytes, &dashMap)
		Expect(err).NotTo(HaveOccurred())

		panels, _ := dashMap["panels"].([]interface{})
		for _, p := range panels {
			panel, ok := p.(map[string]interface{})
			if !ok {
				continue
			}

			// Panel datasource should have type
			if ds, ok := panel["datasource"].(map[string]interface{}); ok {
				if _, hasUID := ds["uid"]; hasUID {
					Expect(ds).To(HaveKey("type"), "panel datasource should have 'type' field")
				}
			}

			// Target datasources should have type
			targets, _ := panel["targets"].([]interface{})
			for _, t := range targets {
				target, ok := t.(map[string]interface{})
				if !ok {
					continue
				}
				if ds, ok := target["datasource"].(map[string]interface{}); ok {
					if _, hasUID := ds["uid"]; hasUID {
						Expect(ds).To(HaveKey("type"), "target datasource should have 'type' field")
					}
				}
			}
		}
	})

	// Verify dashboard is in a managed folder, not root
	It("should place dashboard in org-scoped folder", func() {
		dash, err := api.GetDashboardInOrg(ctx, orgID, dashboardUID)
		Expect(err).NotTo(HaveOccurred())
		Expect(dash).NotTo(BeNil())
		Expect(dash.Meta.FolderUID).NotTo(BeEmpty(), "dashboard should be in a folder")
		Expect(dash.Meta.FolderUID).To(HavePrefix("org-"), "folder should be org-scoped")
	})
})
