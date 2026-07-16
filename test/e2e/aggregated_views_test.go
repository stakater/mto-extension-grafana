package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	apiclient "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

// These tests exercise the AggregatedViewsReconciler against a live Grafana
// instance. They (1) flip the extension into aggregatedViews-enabled mode,
// (2) provision a tenant with content, (3) create a Grafana user via the
// admin API, add them to the tenant, and (4) assert the per-user aggregated
// org appears with mirror content + the policy-mandated Viewer role.
var _ = Describe("AggregatedViews — per-user mirror org lifecycle", Ordered, Label("aggregated-views"), func() {
	const (
		aggregatedExtFile = "test/manifests/grafana-extension-aggregated-e2e.yaml"
		baseExtAfterFile  = "test/manifests/grafana-extension.yaml"
		aggTenantFile     = "test/manifests/tenant.yaml"
		aggTenantName     = "mytenant"
		aggDSFile         = "test/manifests/datasource-loki.yaml"
		aggDashFile       = "test/manifests/dashboard-loki.yaml"
		aggBaseDSUID      = "loki-datasource"
		aggBaseDashUID    = "loki-dashboard"

		// User created via /api/admin/users — kept inside this file to
		// avoid colliding with users any other suite might own.
		aggUserLogin = "e2e-aggview-user"
		aggUserEmail = "e2e-aggview-user@example.com"
		aggUserName  = "AggView E2E User"
		aggUserPass  = "E2eAggViewPass1!"
	)

	var (
		ctx        = context.Background()
		k8sCli     = testutils.NewK8SCli()
		adminUser  string
		adminPass  string
		aggOrgName = "Aggregate View — " + aggUserLogin
	)

	// --- helpers ---------------------------------------------------------

	doRaw := func(method, path string, body any) (*http.Response, []byte, error) {
		var rdr io.Reader
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return nil, nil, err
			}
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:13000"+path, rdr)
		if err != nil {
			return nil, nil, err
		}
		req.SetBasicAuth(adminUser, adminPass)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		buf, _ := io.ReadAll(resp.Body)
		return resp, buf, nil
	}

	// createGrafanaUser POSTs /api/admin/users; returns the new user id.
	// Idempotent: a 412/500-ish "user already exists" resolves by looking up.
	createGrafanaUser := func() int64 {
		resp, body, err := doRaw(http.MethodPost, "/api/admin/users", map[string]string{
			"name":     aggUserName,
			"email":    aggUserEmail,
			"login":    aggUserLogin,
			"password": aggUserPass,
		})
		Expect(err).NotTo(HaveOccurred())
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			var out struct {
				ID int64 `json:"id"`
			}
			Expect(json.Unmarshal(body, &out)).To(Succeed())
			return out.ID
		}
		// Fall back to lookup — re-running the suite locally re-uses the user.
		users, err := api.GetAllUsers(ctx)
		Expect(err).NotTo(HaveOccurred(), "raw create %d %s, fallback list failed", resp.StatusCode, string(body))
		for _, u := range users {
			if u != nil && u.Login == aggUserLogin {
				return u.ID
			}
		}
		Fail(fmt.Sprintf("create user failed (%d) and user not present: %s", resp.StatusCode, string(body)))
		return 0
	}

	deleteGrafanaUser := func(userID int64) {
		if userID == 0 {
			return
		}
		_, _, _ = doRaw(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", userID), nil)
	}

	findOrgID := func(name string) (int64, bool) {
		orgs, err := api.GetAllOrganizations(ctx)
		if err != nil {
			return 0, false
		}
		for _, o := range orgs {
			if o != nil && o.Name == name {
				return int64(o.Id), true
			}
		}
		return 0, false
	}

	userRoleInOrg := func(userID, orgID int64) string {
		memberships, err := api.GetUserOrgs(ctx, userID)
		if err != nil {
			return ""
		}
		for _, m := range memberships {
			if m != nil && m.OrgID == orgID {
				return m.Role
			}
		}
		return ""
	}

	dsByUIDInOrg := func(uid string, orgID int64) bool {
		dses, err := api.GetAllDatasourcesInOrg(ctx, orgID)
		if err != nil {
			return false
		}
		for _, ds := range dses {
			if ds != nil && ds.UID == uid {
				return true
			}
		}
		return false
	}

	// anyMirrorUIDInOrg looks for at least one operator-managed mirror DS
	// (prefix "m-") — used as a content-presence signal that is robust against
	// the exact UID derivation changing.
	anyMirrorUIDInOrg := func(orgID int64) bool {
		dses, err := api.GetAllDatasourcesInOrg(ctx, orgID)
		if err != nil {
			return false
		}
		for _, ds := range dses {
			if ds != nil && strings.HasPrefix(ds.UID, "m-") {
				return true
			}
		}
		return false
	}

	anyMirrorDashboardInOrg := func(orgID int64) bool {
		dashes, err := api.GetAllDashboardsInOrg(ctx, orgID, "")
		if err != nil {
			return false
		}
		for _, d := range dashes {
			if d != nil && !d.IsDeleted && strings.HasPrefix(d.UID, "m-") {
				return true
			}
		}
		return false
	}

	// --- suite setup -----------------------------------------------------

	BeforeAll(func() {
		_, err := api.GetHealth(ctx)
		Expect(err).NotTo(HaveOccurred(), "Grafana must be reachable")

		secret, err := testutils.GetSecret(grafana.GetSecretName(), grafana.GetNamespace())
		Expect(err).NotTo(HaveOccurred())
		adminUser = string(secret.Data[utils.GrafanaAdminUserKey])
		adminPass = string(secret.Data[utils.GrafanaAdminPasswordKey])
		Expect(adminUser).NotTo(BeEmpty())
		Expect(adminPass).NotTo(BeEmpty())

		By("enabling aggregatedViews via the Grafana extension CR")
		applyManifest(aggregatedExtFile)

		By("applying tenant + content CRs")
		applyManifest(aggTenantFile)
		applyManifest(aggDSFile)
		applyManifest(aggDashFile)

		By("waiting for the tenant org to exist with the source DS + dashboard")
		Eventually(func(g Gomega) {
			id, ok := findOrgID(aggTenantName)
			g.Expect(ok).To(BeTrue(), "tenant org %q must exist", aggTenantName)
			g.Expect(dsByUIDInOrg(aggBaseDSUID+"-"+aggTenantName, id)).To(BeTrue(),
				"tenant DS UID %q must exist in org %d", aggBaseDSUID+"-"+aggTenantName, id)
		}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		DeferCleanup(func() {
			By("cleaning up aggregated-views test resources")
			users, _ := api.GetAllUsers(ctx)
			for _, u := range users {
				if u != nil && u.Login == aggUserLogin {
					deleteGrafanaUser(u.ID)
				}
			}
			deleteManifest(aggDashFile)
			deleteManifest(aggDSFile)
			_, _ = k8sCli.Delete("tenant", aggTenantName).Do()

			By("reverting extension to base manifest")
			applyManifest(baseExtAfterFile)

			// Enabling aggregatedViews creates an org per qualifying Grafana
			// user — including the bootstrap admin, which auto-joins every
			// tenant org Grafana creates. The disable path intentionally
			// leaves existing orgs in place (Grafana refuses to delete orgs
			// with members), so this test must actively delete every
			// "Aggregate View — *" org it could have caused, or it pollutes
			// downstream specs that assert exact org listings.
			By("removing every Aggregate View — * org this test produced")
			orgs, err := api.GetAllOrganizations(ctx)
			Expect(err).NotTo(HaveOccurred())
			for _, o := range orgs {
				if o == nil || !strings.HasPrefix(o.Name, "Aggregate View — ") {
					continue
				}
				// Move admin off this org first if it's their active org —
				// Grafana refuses to delete an org while it's any user's
				// "current" org.
				_, _, _ = doRaw("POST", "/api/users/1/using/1", nil)
				resp, body, derr := doRaw("DELETE", fmt.Sprintf("/api/orgs/%d", o.Id), nil)
				if derr != nil {
					// resp is nil on a transport error — do not touch it.
					By(fmt.Sprintf("warning: could not delete %q: %v", o.Name, derr))
				} else if resp.StatusCode >= 300 {
					By(fmt.Sprintf("warning: could not delete %q (%d): %s", o.Name, resp.StatusCode, string(body)))
				}
			}

			Eventually(func() bool {
				orgs, err := api.GetAllOrganizations(ctx)
				if err != nil {
					return false
				}
				for _, o := range orgs {
					if o != nil && strings.HasPrefix(o.Name, "Aggregate View — ") {
						return false
					}
				}
				return true
			}).WithTimeout(2*time.Minute).WithPolling(3*time.Second).Should(BeTrue(),
				"no Aggregate View — * orgs should remain after cleanup")
		})
	})

	// --- specs -----------------------------------------------------------

	var (
		userID      int64
		tenantOrgID int64
		aggOrgID    int64
	)

	It("creates an aggregated-view org with mirror content when a user joins a tenant", func() {
		By("creating a Grafana user via the admin API")
		userID = createGrafanaUser()
		Expect(userID).NotTo(BeZero())

		By("looking up the tenant org id")
		var ok bool
		tenantOrgID, ok = findOrgID(aggTenantName)
		Expect(ok).To(BeTrue())

		By("adding the user to the tenant org as Editor")
		_, err := api.AddUserToOrg(ctx, tenantOrgID, aggUserLogin, "Editor")
		Expect(err).To(Or(BeNil(), Satisfy(func(e error) bool {
			// 409 here means a previous run left the membership in place.
			return apiclient.IsConflictErr(e)
		})))

		By("waiting for the operator to create the aggregated-view org")
		Eventually(func(g Gomega) {
			id, found := findOrgID(aggOrgName)
			g.Expect(found).To(BeTrue(), "expected org %q", aggOrgName)
			aggOrgID = id
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("asserting the owner's role in their aggregated view is Viewer (policy-mandated)")
		Eventually(func() string {
			return userRoleInOrg(userID, aggOrgID)
		}).WithTimeout(90*time.Second).WithPolling(3*time.Second).Should(Equal("Viewer"),
			"aggregated view forces Viewer regardless of tenant role (Editor here)")

		By("asserting mirror DS + dashboard arrived in the aggregated-view org")
		Eventually(func(g Gomega) {
			g.Expect(anyMirrorUIDInOrg(aggOrgID)).To(BeTrue(), "no mirror DS (m-* UID) in org %d", aggOrgID)
			g.Expect(anyMirrorDashboardInOrg(aggOrgID)).To(BeTrue(), "no mirror dashboard (m-* UID) in org %d", aggOrgID)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	It("deletes the aggregated-view org when the user loses all tenant memberships", func() {
		// Guard: prior spec must have set these.
		Expect(userID).NotTo(BeZero(), "previous spec did not create user")
		Expect(tenantOrgID).NotTo(BeZero())
		Expect(aggOrgID).NotTo(BeZero())

		By("removing the user from the tenant org")
		path := fmt.Sprintf("/api/orgs/%d/users/%d", tenantOrgID, userID)
		resp, body, err := doRaw(http.MethodDelete, path, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(resp.StatusCode).To(BeNumerically("<", 300),
			"remove-from-tenant returned %d: %s", resp.StatusCode, string(body))

		// The reap is deliberately debounced by the 5-minute org-absence grace
		// (a pagination blip must not delete a live user's org), so the window
		// must exceed the grace by a comfortable margin.
		By("waiting for the operator to delete the aggregated-view org (after the 5m absence grace)")
		Eventually(func() bool {
			_, found := findOrgID(aggOrgName)
			return found
		}).WithTimeout(8*time.Minute).WithPolling(10*time.Second).Should(BeFalse(),
			"org %q should be gone once user has no tenant memberships (post-grace)", aggOrgName)
	})
})
