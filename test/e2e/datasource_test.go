//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// datasourceByName returns the row of upstreamDatasources called name.
func datasourceByName(name string) upstreamDatasource {
	for _, d := range upstreamDatasources {
		if d.name == name {
			return d
		}
	}
	panic("no upstream data source " + name + " in the fixture")
}

// orgDatasource returns the data source uid of organization orgID, and
// whether it is there.
func orgDatasource(ctx context.Context, orgID int64, uid string) (Datasource, bool, error) {
	all, err := admin.datasources(ctx, orgID)
	if err != nil {
		return Datasource{}, false, err
	}
	for _, d := range all {
		if d.UID == uid {
			return d, true, nil
		}
	}
	return Datasource{}, false, nil
}

// expectEcho waits until data source uid of organization orgID, called by
// the admin through Grafana's proxy, sends the echo backend what check wants.
func expectEcho(ctx context.Context, orgID int64, uid string, check OmegaMatcher) Echo {
	GinkgoHelper()
	var e Echo
	Eventually(func() (Echo, error) {
		var err error
		e, err = admin.echo(ctx, orgID, uid)
		return e, err
	}).WithContext(ctx).Should(check, "what data source %s of organization %d sends", uid, orgID)
	return e
}

// expectRecorded waits until grafana-config-operator records each
// GrafanaOrgDatasource's copy in its status. A GrafanaOrgDatasource deleted
// before that leaves its copy in Grafana (grafana-config-operator issue #19),
// so a spec that deletes copies waits for this first.
func expectRecorded(ctx context.Context) {
	GinkgoHelper()
	Eventually(func() ([]string, error) {
		all, err := list(ctx, gcoGroup, "GrafanaOrgDatasource", ns)
		var unrecorded []string
		for _, u := range all {
			if str(u, "status", "uid") != str(u, "spec", "datasource", "uid") {
				unrecorded = append(unrecorded, u.GetName())
			}
		}
		return unrecorded, err
	}).WithContext(ctx).Should(BeEmpty(), "GrafanaOrgDatasources whose copy the operator hasn't recorded")
}

// tempName returns a name no fixture row and no earlier run uses.
func tempName(prefix string) string { return prefix + "-" + randomHex(3) }

func datasourceSpecs() {
	Describe("Data sources", func() {
		table := []any{func(ctx SpecContext, name string) {
			d := datasourceByName(name)
			for _, t := range startTenants {
				got, found, err := orgDatasource(ctx, orgID(ctx, t), d.uid)
				Expect(err).NotTo(HaveOccurred())
				Expect(found).To(Equal(d.reach.has(t)), "%s has a copy of %s", t, d.name)
				if found {
					Expect(got.Name).To(Equal(d.title), "the name of the copy of %s in %s", d.name, t)
					Expect(got.Type).To(Equal(d.typ), "the type of the copy of %s in %s", d.name, t)
				}
			}
		}}
		for _, d := range upstreamDatasources {
			table = append(table, Entry(fmt.Sprintf("%s (%s) goes to %s, with its UID", d.name, d.why, d.reach), d.name))
		}
		DescribeTable("copies each eligible upstream data source into the organizations of the tenants it names",
			table...)

		It("sends each tenant's own X-Scope-OrgID, and the tenant in a Loki copy's path", func(ctx SpecContext) {
			for _, t := range startTenants {
				id := orgID(ctx, t)
				for _, d := range upstreamDatasources {
					if !d.reach.has(t) {
						continue
					}
					expectEcho(ctx, id, d.uid, And(
						HaveField("XScopeOrgID", t),
						HaveField("Path", strings.ReplaceAll(d.echoPath, "$(tenant)", t)),
					))
				}
			}
		})

		It("sends the value an upstream valuesFrom takes from a Secret, next to the tenant header",
			func(ctx SpecContext) {
				for _, t := range startTenants {
					for _, d := range upstreamDatasources {
						if d.upstreamSecret && d.reach.has(t) {
							expectEcho(ctx, orgID(ctx, t), d.uid, And(
								HaveField("UpstreamSecret", upstreamSecretValue),
								HaveField("XScopeOrgID", t),
							))
						}
					}
				}
			})

		It("sends the tenant and the tenant's reader token in place of an upstream's own values in those header slots",
			func(ctx SpecContext) {
				checked := 0
				for _, d := range upstreamDatasources {
					if !d.ownHeaders {
						continue
					}
					for _, t := range startTenants {
						if !d.reach.has(t) {
							continue
						}
						checked++
						e := expectEcho(ctx, orgID(ctx, t), d.uid, And(
							HaveField("XScopeOrgID", t),
							HaveField("Authorization", Not(Equal(platformToken))),
						))
						c, err := bearerClaims(e.Authorization)
						Expect(err).NotTo(HaveOccurred(), "the token %s sends in %s", d.name, t)
						Expect(c.Subject).To(Equal(readerSubject(t)), "whose token %s sends in %s", d.name, t)
					}
				}
				Expect(checked).To(BeNumerically(">", 0), "copies of an upstream with its own header values")
			})

		It("removes every copy from Grafana when the upstream data source is deleted", func(ctx SpecContext) {
			name := tempName("temp-ds")
			up := datasourceObject(upstreamDatasource{name: name, uid: name, title: name, typ: "prometheus"})
			up.SetLabels(map[string]string{tempLabel: "true"})
			create(ctx, up)

			By("waiting for a copy in every tenant organization")
			for _, t := range startTenants {
				id := orgID(ctx, t)
				Eventually(func() (bool, error) {
					_, found, err := orgDatasource(ctx, id, name)
					return found, err
				}).WithContext(ctx).Should(BeTrue(), "a copy of %s in %s", name, t)
			}

			// A copy deleted before the operator records it in its status
			// stays in Grafana (grafana-config-operator issue #19).
			expectRecorded(ctx)

			By("deleting the upstream data source")
			deleteAndWait(ctx, up)
			for _, t := range startTenants {
				id := orgID(ctx, t)
				Eventually(func() (bool, error) {
					_, found, err := orgDatasource(ctx, id, name)
					return found, err
				}).WithContext(ctx).Should(BeFalse(), "the copy of %s in %s", name, t)
			}
		})
	})
}

func readerTokenSpecs() {
	Describe("Reader tokens", func() {
		It("sends each tenant's data sources a token of that tenant's own reader, for the gateways' audience only",
			func(ctx SpecContext) {
				subjects := map[string]string{}
				for _, t := range startTenants {
					reader := "grafana-reader-" + t
					sa := object(coreGroup, "ServiceAccount", ns, reader)
					Expect(get(ctx, sa)).To(Succeed(), "the reader ServiceAccount of %s", t)
					Expect(sa.GetAnnotations()).To(HaveKeyWithValue("grafana.stakater.com/token-audiences", tokenAudience))

					id := orgID(ctx, t)
					for _, d := range upstreamDatasources {
						if !d.reach.has(t) {
							continue
						}
						e := expectEcho(ctx, id, d.uid, HaveField("Authorization", HavePrefix("Bearer ")))
						c, err := bearerClaims(e.Authorization)
						Expect(err).NotTo(HaveOccurred(), "the token %s sends in %s", d.name, t)
						Expect(c.Subject).To(Equal(readerSubject(t)), "whose token %s sends in %s", d.name, t)
						// Only the gateways' audience: a token that also named the
						// API server's would work against it too.
						Expect(c.Audience).To(Equal([]string{tokenAudience}),
							"the audience of the token %s sends in %s", d.name, t)
						if other, seen := subjects[c.Subject]; seen && other != t {
							Fail(fmt.Sprintf("tenants %s and %s send the same subject %s", other, t, c.Subject))
						}
						subjects[c.Subject] = t
					}
				}
				Expect(subjects).To(HaveLen(len(startTenants)), "one subject per tenant")
			})
	})
}
