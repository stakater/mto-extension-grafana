//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// viewWait bounds the wait for a person's view after a sign-in. A sign-in
// sets the person's organizations from the sign-in mapping, which can't name
// a view, so it removes the view membership; the operator adds it back at
// its next pass, every 10s (--resync-interval).
const viewWait = time.Minute

// expectView signs in as email and waits until Grafana shows the person
// their aggregated view as Viewer. It returns the person's client and the
// view's ID.
func expectView(ctx context.Context, email string) (*grafanaAPI, int64) {
	GinkgoHelper()
	g := signInAs(ctx, email)
	var id int64
	Eventually(func(gm Gomega) {
		orgs, err := g.myOrgs(ctx)
		gm.Expect(err).NotTo(HaveOccurred())
		var roles []string
		for _, o := range orgs {
			if o.Name == viewOrgName(email) {
				id = o.OrgID
				roles = append(roles, o.Role)
			}
		}
		gm.Expect(roles).To(Equal([]string{"Viewer"}), "%s's role in %s", email, viewOrgName(email))
	}).WithContext(ctx).WithTimeout(viewWait).Should(Succeed())
	return g, id
}

// viewDatasources returns the data source names the view of a person in
// tenants holds: each tenant's copies, as "<name> (<tenant>)", and with two
// tenants or more the union trace data source.
func viewDatasources(tenants []string) []string {
	var out []string
	for _, t := range tenants {
		for _, d := range upstreamDatasources {
			if d.reach.has(t) {
				out = append(out, viewCopyName(d, t))
			}
		}
	}
	if len(tenants) > 1 {
		out = append(out, unionTitle)
	}
	sort.Strings(out)
	return out
}

// datasourceNames lists the data source names of organization orgID, sorted.
// Only an organization Admin may list data sources, so the specs list them as
// the Grafana admin and query them as the person.
func datasourceNames(ctx context.Context, g *grafanaAPI, orgID int64) ([]string, error) {
	all, err := g.datasources(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(all))
	for _, d := range all {
		out = append(out, d.Name)
	}
	sort.Strings(out)
	return out, nil
}

// datasourceUID returns the UID of the data source called name in
// organization orgID.
func datasourceUID(ctx context.Context, g *grafanaAPI, orgID int64, name string) (string, error) {
	all, err := g.datasources(ctx, orgID)
	if err != nil {
		return "", err
	}
	for _, d := range all {
		if d.Name == name {
			return d.UID, nil
		}
	}
	return "", fmt.Errorf("no data source %q in organization %d", name, orgID)
}

func aggregatedViewSpecs() {
	Describe("Aggregated views", func() {
		withView := []any{func(ctx SpecContext, email string) {
			tenants := personByEmail(email).tenantsWith(startTenants)
			want := viewDashboards(tenants)
			g, id := expectView(ctx, email)
			Eventually(func(gm Gomega) {
				gm.Expect(g.dashboardPaths(ctx, id, "")).To(Equal(slices.Sorted(maps.Keys(want))), "the dashboards in the view")
				gm.Expect(datasourceNames(ctx, admin, id)).To(Equal(viewDatasources(tenants)), "the data sources in the view")
				entries, err := g.dashboardEntries(ctx, id, "")
				gm.Expect(err).NotTo(HaveOccurred())
				for _, e := range entries {
					uid, err := datasourceUID(ctx, admin, id, want[e.Path])
					gm.Expect(err).NotTo(HaveOccurred())
					model, err := g.dashboardModel(ctx, id, e.UID)
					gm.Expect(err).NotTo(HaveOccurred())
					gm.Expect(panelDatasourceUIDs(model)).To(Equal([]string{uid}),
						"the data sources %s reads: %s's UID", e.Path, want[e.Path])
				}
			}).WithContext(ctx).Should(Succeed(), "the view of %s", email)
		}}
		var without []any
		for _, p := range people {
			tenants := p.tenantsWith(startTenants)
			if len(tenants) > 0 {
				withView = append(withView, Entry(fmt.Sprintf("%s, in %s", p.email, strings.Join(tenants, " and ")), p.email))
				continue
			}
			// A person with a tenant that the specs add later may still have
			// a view from an earlier run on a kept cluster.
			if len(p.tenantsWith(append(startTenants, lateTenant))) == 0 {
				without = append(without, Entry(p.email, p.email))
			}
		}
		DescribeTable("gives everyone with a tenant a view of their tenants, as Viewer, with a folder per tenant "+
			"and each dashboard reading their own data sources", withView...)

		DescribeTable("gives no view to a person without a tenant", append([]any{func(ctx SpecContext, email string) {
			signInAs(ctx, email)
			Consistently(func() error {
				_, err := admin.orgByName(ctx, viewOrgName(email))
				return err
			}).WithContext(ctx).WithTimeout(2*resync).Should(Satisfy(isNotFound), "the view of %s", email)
		}}, without...)...)

		It("joins a person's tenants in the union trace data source's X-Scope-OrgID, with no token, and "+
			"sends each tenant's copy that tenant and its token", func(ctx SpecContext) {
			var email string
			var tenants []string
			for _, p := range people {
				if ts := p.tenantsWith(startTenants); len(ts) > 1 {
					email, tenants = p.email, ts
					break
				}
			}
			Expect(email).NotTo(BeEmpty(), "the fixture has a person in two tenants")
			g, id := expectView(ctx, email)

			Eventually(func(gm Gomega) {
				uid, err := datasourceUID(ctx, admin, id, unionTitle)
				gm.Expect(err).NotTo(HaveOccurred())
				gm.Expect(g.echo(ctx, id, uid)).To(And(
					HaveField("XScopeOrgID", strings.Join(tenants, unionSeparator)),
					HaveField("Authorization", ""),
				))
			}).WithContext(ctx).Should(Succeed(), "what %s sends in the view of %s", unionTitle, email)

			for _, t := range tenants {
				name := fmt.Sprintf("%s (%s)", datasourceByName("tempo").title, t)
				Eventually(func(gm Gomega) {
					uid, err := datasourceUID(ctx, admin, id, name)
					gm.Expect(err).NotTo(HaveOccurred())
					e, err := g.echo(ctx, id, uid)
					gm.Expect(err).NotTo(HaveOccurred())
					gm.Expect(e.XScopeOrgID).To(Equal(t))
					c, err := bearerClaims(e.Authorization)
					gm.Expect(err).NotTo(HaveOccurred())
					gm.Expect(c.Subject).To(Equal(readerSubject(t)))
				}).WithContext(ctx).Should(Succeed(), "what %s sends in the view of %s", name, email)
			}
		})
	})
}
