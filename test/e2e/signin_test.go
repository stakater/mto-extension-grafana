//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"sort"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// signInAs signs in through Dex as the person with email.
func signInAs(ctx context.Context, email string) *grafanaAPI {
	GinkgoHelper()
	g, err := signIn(ctx, email, password)
	Expect(err).NotTo(HaveOccurred(), "signing in as %s", email)
	return g
}

// memberships returns the organizations Grafana shows the person, with their
// role, except a role of None and the person's aggregated view: Grafana
// sets a person's organizations from the sign-in mapping at each sign-in, and
// the operator adds the view back after it (aggregatedViewSpecs).
func memberships(ctx context.Context, g *grafanaAPI) (map[string]string, error) {
	orgs, err := g.myOrgs(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, o := range orgs {
		if o.Role != "None" && !strings.HasPrefix(o.Name, viewOrgName("")) {
			out[o.Name] = o.Role
		}
	}
	return out, nil
}

// expectAccess signs in as p and checks that Grafana shows exactly the
// organizations and roles of want, and the server-admin flag of p.
func expectAccess(ctx context.Context, p person, want map[string]string) *grafanaAPI {
	GinkgoHelper()
	g := signInAs(ctx, p.email)
	u, err := g.user(ctx)
	Expect(err).NotTo(HaveOccurred())
	Expect(u.IsGrafanaAdmin).To(Equal(p.serverAdmin), "%s is a Grafana server admin", p.email)
	Expect(memberships(ctx, g)).To(Equal(want), "the organizations and roles of %s", p.email)
	return g
}

// describeOrgs prints organizations and roles for a spec's name.
func describeOrgs(orgs map[string]string) string {
	if len(orgs) == 0 {
		return "no organization"
	}
	parts := make([]string, 0, len(orgs))
	for org, role := range orgs {
		parts = append(parts, org+" as "+role)
	}
	sort.Strings(parts)
	return strings.Join(parts, ", ")
}

func signInSpecs() {
	Describe("Sign-in", func() {
		table := []any{func(ctx SpecContext, email string) {
			p := personByEmail(email)
			g := expectAccess(ctx, p, p.orgsWith(startTenants))

			By("browsing each tenant organization as " + email)
			for _, t := range p.tenantsWith(startTenants) {
				id := orgID(ctx, t)
				Expect(g.dashboardPaths(ctx, id, managedTag)).To(Equal(tenantDashboards(t)),
					"the dashboards %s sees in %s", email, t)
				e, err := g.echo(ctx, id, "tempo")
				Expect(err).NotTo(HaveOccurred())
				Expect(e.XScopeOrgID).To(Equal(t), "the tenant Tempo gets when %s queries it in %s", email, t)
			}
		}}
		for _, p := range people {
			table = append(table, Entry(fmt.Sprintf("%s (%s): %s", p.email, strings.Join(p.groups, ", "),
				describeOrgs(p.orgsWith(startTenants))), p.email))
		}
		DescribeTable("shows each person exactly the organizations and roles their Dex groups give", table...)

		It("maps groups with {{ .Tenant | upper }}, {{ .Tenant | lower }}, || and role names in any case "+
			"after a helm upgrade", func(ctx SpecContext) {
			helmUpgrade(ctx, valuesFile("patterns", patternValues))
			DeferCleanup(func(ctx SpecContext) {
				helmUpgrade(ctx)
				By("waiting until the default patterns are back in Grafana")
				for email := range underPatterns {
					p := personByEmail(email)
					expectAccessEventually(ctx, p, p.orgsWith(startTenants))
				}
				// A view pass that ran under the new patterns may have given a
				// changed person a view. With no tenant left, it goes at the
				// next pass (aggregatedViews.deletionGracePeriod in
				// values-e2e.yaml).
				By("waiting until no one without a tenant keeps a view")
				for email := range underPatterns {
					if len(personByEmail(email).tenantsWith(startTenants)) > 0 {
						continue
					}
					Eventually(func() error {
						_, err := admin.orgByName(ctx, viewOrgName(email))
						return err
					}).WithContext(ctx).Should(Satisfy(isNotFound), "the view of %s", email)
				}
			})

			By("waiting until the new patterns are in Grafana")
			for email, want := range underPatterns {
				expectAccessEventually(ctx, personByEmail(email), want)
			}
			By("keeping everyone else's access")
			for _, p := range people {
				if _, changed := underPatterns[p.email]; !changed {
					expectAccess(ctx, p, p.orgsWith(startTenants))
				}
			}
		})
	})
}

// expectAccessEventually signs in as p until Grafana shows exactly want: the
// sign-in mapping is pushed to Grafana a moment after the chart changes it.
func expectAccessEventually(ctx context.Context, p person, want map[string]string) {
	GinkgoHelper()
	Eventually(func(g Gomega) {
		person, err := signIn(ctx, p.email, password)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(memberships(ctx, person)).To(Equal(want), "the organizations and roles of %s", p.email)
	}).WithContext(ctx).WithTimeout(settleTimeout).WithPolling(5 * pollInterval).Should(Succeed())
}
