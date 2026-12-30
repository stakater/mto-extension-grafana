//go:build e2e

package e2e

import (
	"context"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/yaml"
)

// newTenantBound bounds the time from a new Tenant to its organization, data
// sources, dashboards and a working sign-in for its people
// (test/e2e/README.md has the times measured).
const newTenantBound = time.Minute

// The organizations' grace periods the lifecycle specs set with helm upgrade:
// a short one to see the organization go, and a long one to bring the tenant
// back in time.
const (
	shortGrace = time.Minute
	longGrace  = 10 * time.Minute
)

// quickTenant is made and deleted at once by the spec of
// stakater-ab/grafana-config-operator#19.
const quickTenant = "team-q"

// graceValues sets organizations.deletionGracePeriod.
func graceValues(grace time.Duration) string {
	return valuesFile("grace-"+grace.String(), "organizations:\n  deletionGracePeriod: \""+grace.String()+"\"\n")
}

// expectGrace waits until the tenant's GrafanaOrganization has the grace
// period: the chart's change reaches it through Template Operator.
func expectGrace(ctx context.Context, tenant string, grace time.Duration) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		o := object(gcoGroup, "GrafanaOrganization", ns, tenant)
		g.Expect(get(ctx, o)).To(Succeed())
		got, err := time.ParseDuration(str(*o, "spec", "deletionGracePeriod"))
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(Equal(grace))
		g.Expect(readiness(*o, "Ready")).To(Equal("True"))
	}).WithContext(ctx).Should(Succeed(), "the grace period of GrafanaOrganization %s", tenant)
}

// expectTenantReady waits until tenant's organization holds its data sources
// and dashboards, and returns the organization's ID.
func expectTenantReady(ctx context.Context, tenant string, timeout time.Duration) int64 {
	GinkgoHelper()
	var id int64
	Eventually(func(g Gomega) {
		o, err := admin.orgByName(ctx, tenant)
		g.Expect(err).NotTo(HaveOccurred())
		id = o.ID
		var uids []string
		all, err := admin.datasources(ctx, id)
		g.Expect(err).NotTo(HaveOccurred())
		for _, d := range all {
			uids = append(uids, d.UID)
		}
		g.Expect(uids).To(ConsistOf(datasourceUIDs(tenant)), "the data sources of %s", tenant)
		g.Expect(admin.dashboardPaths(ctx, id, managedTag)).To(Equal(tenantDashboards(tenant)), "the dashboards of %s", tenant)
	}).WithContext(ctx).WithTimeout(timeout).Should(Succeed())
	return id
}

func lifecycleSpecs() {
	Describe("Tenant lifecycle", Ordered, func() {
		allTenants := append(append([]string(nil), startTenants...), lateTenant)
		var newcomers []person
		for _, p := range people {
			if _, ok := p.orgs[lateTenant]; ok {
				newcomers = append(newcomers, p)
			}
		}

		AfterAll(func(ctx SpecContext) {
			deleteAndWait(ctx, tenant(lateTenant))
			helmUpgrade(ctx)
		})

		It("gives a new tenant its organization, data sources, dashboards and a working sign-in within "+
			newTenantBound.String(), func(ctx SpecContext) {
			Expect(newcomers).NotTo(BeEmpty(), "the fixture has a person of %s", lateTenant)
			start := time.Now()
			apply(ctx, tenant(lateTenant))
			expectTenantReady(ctx, lateTenant, newTenantBound)
			for _, p := range newcomers {
				left := newTenantBound - time.Since(start)
				Expect(left).To(BeNumerically(">", 0), "the time left of %s for the sign-in", newTenantBound)
				Eventually(func(g Gomega) {
					person, err := signIn(ctx, p.email, password)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(memberships(ctx, person)).To(Equal(p.orgsWith(allTenants)))
				}).WithContext(ctx).WithTimeout(left).WithPolling(5*pollInterval).
					Should(Succeed(), "the organizations of %s", p.email)
			}
			took := time.Since(start).Round(time.Second)
			AddReportEntry("new tenant to working sign-in", took.String())
			GinkgoWriter.Printf("tenant %s: organization, content and sign-in after %s\n", lateTenant, took)
		})

		It("removes a deleted tenant's data sources at once, and its organization after the grace period",
			func(ctx SpecContext) {
				helmUpgrade(ctx, graceValues(shortGrace))
				expectGrace(ctx, lateTenant, shortGrace)
				id := orgID(ctx, lateTenant)

				expectRecorded(ctx, len(datasourceUIDs(lateTenant)), ofTenant(lateTenant))
				deleted := time.Now()
				deleteAndWait(ctx, tenant(lateTenant))
				Eventually(func() ([]Datasource, error) {
					return admin.datasources(ctx, id)
				}).WithContext(ctx).WithTimeout(shortGrace).Should(BeEmpty(), "the data sources of %s", lateTenant)
				dsGone := time.Since(deleted).Round(time.Second)
				_, err := admin.orgByName(ctx, lateTenant)
				Expect(err).NotTo(HaveOccurred(), "the organization of %s, %s after the delete, before the grace period", lateTenant, dsGone)

				Eventually(func() error {
					_, err := admin.orgByName(ctx, lateTenant)
					return err
				}).WithContext(ctx).WithTimeout(shortGrace+settleTimeout).WithPolling(2*pollInterval).
					Should(Satisfy(isNotFound), "the organization of %s", lateTenant)
				orgGone := time.Since(deleted).Round(time.Second)
				Expect(orgGone).To(BeNumerically(">=", shortGrace), "the organization went before the grace period")
				AddReportEntry("deleted tenant", "data sources gone after "+dsGone.String()+
					", organization after "+orgGone.String())
			})

		It("keeps the organization ID and content of a tenant that comes back before the grace period",
			func(ctx SpecContext) {
				helmUpgrade(ctx, graceValues(longGrace))
				apply(ctx, tenant(lateTenant))
				id := expectTenantReady(ctx, lateTenant, newTenantBound)
				expectGrace(ctx, lateTenant, longGrace)
				hand := tempName("hand")
				Expect(admin.createDashboard(ctx, id, hand, "Made by hand "+hand, "")).To(Succeed())

				By("deleting the tenant until its GrafanaOrganization is gone")
				expectRecorded(ctx, len(datasourceUIDs(lateTenant)), ofTenant(lateTenant))
				deleteAndWait(ctx, tenant(lateTenant))
				Eventually(func() (bool, error) {
					return gone(ctx, object(gcoGroup, "GrafanaOrganization", ns, lateTenant))
				}).WithContext(ctx).Should(BeTrue(), "GrafanaOrganization %s", lateTenant)
				expectPurgeScheduled(ctx, id)

				By("bringing the tenant back")
				apply(ctx, tenant(lateTenant))
				Expect(expectTenantReady(ctx, lateTenant, newTenantBound)).To(Equal(id), "the organization ID of %s", lateTenant)
				Expect(orgHasDashboard(ctx, id, "Made by hand "+hand)).To(BeTrue(), "the dashboard made by hand in %s", lateTenant)
			})

		// Pending until the operator fixes #19: a GrafanaOrgDatasource deleted
		// before the operator records its copy in its status leaves the copy
		// in Grafana, and the other specs wait for that record before they
		// delete. Make it an It when #19 is fixed.
		PIt("removes the data sources of a tenant deleted as soon as they are in Grafana "+
			"(stakater-ab/grafana-config-operator#19)", func(ctx SpecContext) {
			apply(ctx, tenant(quickTenant))
			DeferCleanup(deleteAndWait, tenant(quickTenant))
			var id int64
			Eventually(func(g Gomega) {
				o, err := admin.orgByName(ctx, quickTenant)
				g.Expect(err).NotTo(HaveOccurred())
				id = o.ID
				all, err := admin.datasources(ctx, id)
				g.Expect(err).NotTo(HaveOccurred())
				uids := make([]string, 0, len(all))
				for _, d := range all {
					uids = append(uids, d.UID)
				}
				g.Expect(uids).To(ConsistOf(datasourceUIDs(quickTenant)), "the data sources of %s", quickTenant)
			}).WithContext(ctx).WithTimeout(newTenantBound).WithPolling(pollInterval / 4).Should(Succeed())

			By("deleting the tenant at once")
			deleteAndWait(ctx, tenant(quickTenant))
			Eventually(func() ([]Datasource, error) {
				return admin.datasources(ctx, id)
			}).WithContext(ctx).WithTimeout(shortGrace).Should(BeEmpty(), "the data sources of %s", quickTenant)
		})
	})
}

// purgeEntry is one organization in a purge record's pending list.
type purgeEntry struct {
	OrgID int64  `json:"orgId"`
	State string `json:"state"`
}

// expectPurgeScheduled waits until a purge record of grafana-config-operator
// lists organization id as pending.
func expectPurgeScheduled(ctx context.Context, id int64) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		records, err := list(ctx, coreGroup, "ConfigMap", operatorNS, client.HasLabels{"grafana.stakater.com/purge-record"})
		g.Expect(err).NotTo(HaveOccurred())
		var pending []purgeEntry
		for _, r := range records {
			text, _, err := unstructured.NestedString(r.Object, "data", "pending")
			g.Expect(err).NotTo(HaveOccurred())
			var entries []purgeEntry
			g.Expect(yaml.Unmarshal([]byte(text), &entries)).To(Succeed(), "the pending list of %s", r.GetName())
			pending = append(pending, entries...)
		}
		g.Expect(pending).To(ContainElement(purgeEntry{OrgID: id, State: "pending"}))
	}).WithContext(ctx).Should(Succeed(), "a purge record of organization %d", id)
}
