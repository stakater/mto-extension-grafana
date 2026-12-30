//go:build e2e

package e2e

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// revertBound bounds the time Template Operator takes to put back a hand edit
// of what it rendered.
const revertBound = time.Minute

func syncSpecs() {
	Describe("Template Operator sync", func() {
		It("puts back a hand edit of a rendered resource (sync.mode: revert)", func(ctx SpecContext) {
			t, other := startTenants[0], startTenants[1]
			cm := &corev1.ConfigMap{}
			key := client.ObjectKey{Namespace: ns, Name: "grafana-tenant-" + t}
			Expect(k8s.Get(ctx, key, cm)).To(Succeed())
			Expect(cm.Data).To(HaveKeyWithValue("tenant", t), "the tenant header value of %s", t)

			By("changing " + t + "'s tenant header value to " + other + " by hand")
			edit := client.MergeFrom(cm.DeepCopy())
			cm.Data["tenant"] = other
			Expect(k8s.Patch(ctx, cm, edit, client.FieldOwner("e2e-hand-edit"))).To(Succeed())
			edited := time.Now()

			Eventually(func(g Gomega) map[string]string {
				g.Expect(k8s.Get(ctx, key, cm)).To(Succeed())
				return cm.Data
			}).WithContext(ctx).WithTimeout(revertBound).Should(HaveKeyWithValue("tenant", t),
				"the tenant header value of %s", t)
			AddReportEntry("hand edit put back after", time.Since(edited).Round(time.Second).String())

			By("sending " + t + " again from " + t + "'s data sources")
			expectEcho(ctx, orgID(ctx, t), "tempo", HaveField("XScopeOrgID", t))
		})
	})
}

func uninstallSpecs() {
	Describe("helm uninstall", func() {
		It("keeps the Templates and the parent TemplateInstance, so no organization or data source goes",
			func(ctx SpecContext) {
				before := map[string][]Datasource{}
				ids := map[string]int64{}
				for _, t := range startTenants {
					ids[t] = orgID(ctx, t)
					ds, err := admin.datasources(ctx, ids[t])
					Expect(err).NotTo(HaveOccurred())
					Expect(ds).NotTo(BeEmpty(), "the data sources of %s", t)
					before[t] = ds
				}

				_, err := helm(ctx, "uninstall", release, "--namespace", ns, "--wait", "--timeout", helmWaitTimeout.String())
				Expect(err).NotTo(HaveOccurred())
				DeferCleanup(func(ctx SpecContext) {
					helmUpgrade(ctx)
					expectAllReady(ctx, startTenants)
				})

				for _, kind := range []string{"Template", "TemplateInstance"} {
					names := []string{parentTemplate, tenantTemplate}
					if kind == "TemplateInstance" {
						names = []string{parentInstance}
					}
					for _, name := range names {
						Expect(get(ctx, object(tov2Group, kind, ns, name))).To(Succeed(), "%s %s after helm uninstall", kind, name)
					}
				}
				// Template Operator looks again every 30s or sooner; two of its
				// periods and several of the operator's.
				Consistently(func(g Gomega) {
					for _, t := range startTenants {
						o := object(gcoGroup, "GrafanaOrganization", ns, t)
						g.Expect(get(ctx, o)).To(Succeed(), "GrafanaOrganization %s", t)
						g.Expect(o.GetDeletionTimestamp()).To(BeNil(), "GrafanaOrganization %s is being deleted", t)
						got, err := admin.orgByName(ctx, t)
						g.Expect(err).NotTo(HaveOccurred(), "the organization of %s", t)
						g.Expect(got.ID).To(Equal(ids[t]))
						ds, err := admin.datasources(ctx, ids[t])
						g.Expect(err).NotTo(HaveOccurred())
						g.Expect(ds).To(HaveLen(len(before[t])), "the data sources of %s", t)
					}
				}).WithContext(ctx).WithTimeout(time.Minute + 5*time.Second).WithPolling(5 * pollInterval).Should(Succeed())
			})
	})
}
