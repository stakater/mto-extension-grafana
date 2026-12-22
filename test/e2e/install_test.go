//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"sort"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// The names the chart gives what it renders (chart README, "What it renders"
// and "How it works").
const (
	parentTemplate = "grafana-config-mto-parent"
	tenantTemplate = "grafana-config-mto-tenant"
	parentInstance = "grafana-config-mto-parent"
)

// childInstance is the child TemplateInstance of tenant t.
func childInstance(t string) string { return "grafana-config-mto-tenant-" + t }

// gcoKinds are the kinds the chart renders for grafana-config-operator.
var gcoKinds = []string{
	"GrafanaOrganization", "GrafanaOrgDatasource", "GrafanaOrgFolder", "GrafanaOrgDashboard",
	"GrafanaSSOSettings", "GrafanaAggregatedView",
}

// expectedResources returns the names of what the chart renders for the
// fixture with tenants, by kind. Data source copies are counted, not named:
// a hash of the upstream name and the tenant ends their names.
func expectedResources(tenants []string) map[string][]string {
	var orgs, dashboards []string
	datasources := 0
	folders := map[string]bool{}
	for _, t := range tenants {
		orgs = append(orgs, t)
		datasources += len(datasourceUIDs(t))
	}
	for _, d := range upstreamDashboards {
		if !slicesAny(tenants, d.reach.has) {
			continue
		}
		dashboards = append(dashboards, d.name)
		switch {
		case d.viewOnly:
		case d.folder != "":
			folders["folder-"+d.folder] = true
		default:
			folders["default-folder"] = true
		}
	}
	folderNames := make([]string, 0, len(folders))
	for f := range folders {
		folderNames = append(folderNames, f)
	}
	sort.Strings(orgs)
	sort.Strings(dashboards)
	sort.Strings(folderNames)
	return map[string][]string{
		"GrafanaOrganization":  orgs,
		"GrafanaOrgDatasource": make([]string, datasources),
		"GrafanaOrgFolder":     folderNames,
		"GrafanaOrgDashboard":  dashboards,
		"GrafanaSSOSettings":   {"generic-oauth"},
		// One for everyone: the operator finds the people.
		"GrafanaAggregatedView": {"aggregated-views"},
	}
}

func slicesAny(tenants []string, has func(string) bool) bool {
	for _, t := range tenants {
		if has(t) {
			return true
		}
	}
	return false
}

// expectAllReady waits until the chart has rendered exactly what the fixture
// with tenants asks for, and every one of it is Ready.
func expectAllReady(ctx context.Context, tenants []string) {
	GinkgoHelper()
	want := expectedResources(tenants)
	Eventually(func(g Gomega) {
		for _, kind := range gcoKinds {
			items, err := list(ctx, gcoGroup, kind, ns)
			g.Expect(err).NotTo(HaveOccurred())
			if kind == "GrafanaOrgDatasource" {
				g.Expect(items).To(HaveLen(len(want[kind])), "%s copies", kind)
			} else {
				got := names(items)
				sort.Strings(got)
				g.Expect(got).To(Equal(want[kind]), "%s resources", kind)
			}
			g.Expect(notReady(items, "Ready")).To(BeEmpty(), "%s resources that are not Ready", kind)
		}
	}).WithContext(ctx).WithTimeout(2 * settleTimeout).Should(Succeed())
}

func installSpecs() {
	Describe("Install", func() {
		It("installs both Templates and the parent TemplateInstance, and Template Operator applies them",
			func(ctx SpecContext) {
				for _, name := range []string{parentTemplate, tenantTemplate} {
					Eventually(func(g Gomega) string {
						t := object(tov2Group, "Template", ns, name)
						g.Expect(get(ctx, t)).To(Succeed())
						return readiness(*t, "Valid")
					}).WithContext(ctx).Should(Equal("True"), "Template %s", name)
				}
				Eventually(func(g Gomega) string {
					ti := object(tov2Group, "TemplateInstance", ns, parentInstance)
					g.Expect(get(ctx, ti)).To(Succeed())
					return readiness(*ti, "Applied")
				}).WithContext(ctx).Should(Equal("True"), "TemplateInstance %s", parentInstance)
			})

		It("renders one child TemplateInstance per tenant, each applied", func(ctx SpecContext) {
			want := make([]string, 0, len(startTenants))
			for _, t := range startTenants {
				want = append(want, childInstance(t))
			}
			Eventually(func(g Gomega) {
				items, err := list(ctx, tov2Group, "TemplateInstance", ns, client.HasLabels{tenantLabel})
				g.Expect(err).NotTo(HaveOccurred())
				got := names(items)
				sort.Strings(got)
				g.Expect(got).To(Equal(want))
				g.Expect(notReady(items, "Applied")).To(BeEmpty())
			}).WithContext(ctx).Should(Succeed())
		})

		It("renders every resource the fixture asks for, and grafana-config-operator makes each Ready",
			func(ctx SpecContext) {
				expectAllReady(ctx, startTenants)
			})

		It("gives each tenant an organization in Grafana, from a GrafanaOrganization labelled with the tenant",
			func(ctx SpecContext) {
				for _, t := range startTenants {
					o := object(gcoGroup, "GrafanaOrganization", ns, t)
					Expect(get(ctx, o)).To(Succeed())
					Expect(o.GetLabels()).To(HaveKeyWithValue(tenantLabel, t), "labels of GrafanaOrganization %s", t)
					got, err := admin.orgByName(ctx, t)
					Expect(err).NotTo(HaveOccurred(), "organization %s in Grafana", t)
					Expect(num(*o, "status", "orgId")).To(Equal(got.ID), "status.orgId of GrafanaOrganization %s", t)
				}
			})
	})
}

// orgID returns the ID of the organization called name in Grafana.
func orgID(ctx context.Context, name string) int64 {
	GinkgoHelper()
	o, err := admin.orgByName(ctx, name)
	Expect(err).NotTo(HaveOccurred(), fmt.Sprintf("organization %s in Grafana", name))
	return o.ID
}
