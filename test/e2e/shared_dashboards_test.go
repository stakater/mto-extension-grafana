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

// These tests exercise shareUserDashboards against a live Grafana: a dashboard
// created by hand inside one user's aggregate view must appear as an m-s-
// mirror copy (tagged mto-shared, in a "Shared — <author>" folder) in the view
// of a second user with the same tenant access, follow source deletion, and
// never boomerang into the author's own view.
var _ = Describe("AggregatedViews — shared user dashboards", Ordered,
	Label("aggregated-views"), Label("shared-dashboards"), func() {
		const (
			sharedExtFile    = "test/manifests/grafana-extension-aggregated-shared-e2e.yaml"
			baseExtAfterFile = "test/manifests/grafana-extension.yaml"
			shTenantFile     = "test/manifests/tenant.yaml"
			shTenantName     = "mytenant"
			shDSFile         = "test/manifests/datasource-loki.yaml"
			shDashFile       = "test/manifests/dashboard-loki.yaml"
			shBaseDSUID      = "loki-datasource"

			authorLogin = "e2e-share-author"
			authorEmail = "e2e-share-author@example.com"
			authorPass  = "E2eShareAuthor1!"

			recipientLogin = "e2e-share-recipient"
			recipientEmail = "e2e-share-recipient@example.com"
			recipientPass  = "E2eShareRecipient1!"

			authoredUID   = "e2e-shared-latency"
			authoredTitle = "E2E Shared Latency"
		)

		var (
			ctx       = context.Background()
			k8sCli    = testutils.NewK8SCli()
			adminUser string
			adminPass string

			authorOrgName    = "Aggregate View — " + authorLogin
			recipientOrgName = "Aggregate View — " + recipientLogin
		)

		// --- helpers ---------------------------------------------------------

		// doRawInOrg issues an admin-authenticated request; orgID > 0 scopes it to
		// that org via the X-Grafana-Org-Id header (how content is created inside a
		// specific aggregate-view org).
		doRawInOrg := func(method, path string, orgID int64, body any) (*http.Response, []byte, error) {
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
			if orgID > 0 {
				req.Header.Set("X-Grafana-Org-Id", fmt.Sprintf("%d", orgID))
			}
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

		ensureGrafanaUser := func(login, email, name, pass string) int64 {
			resp, body, err := doRawInOrg(http.MethodPost, "/api/admin/users", 0, map[string]string{
				"name": name, "email": email, "login": login, "password": pass,
			})
			Expect(err).NotTo(HaveOccurred())
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				var out struct {
					ID int64 `json:"id"`
				}
				Expect(json.Unmarshal(body, &out)).To(Succeed())
				return out.ID
			}
			users, err := api.GetAllUsers(ctx)
			Expect(err).NotTo(HaveOccurred(), "raw create %d %s, fallback list failed", resp.StatusCode, string(body))
			for _, u := range users {
				if u != nil && u.Login == login {
					return u.ID
				}
			}
			Fail(fmt.Sprintf("create user %q failed (%d) and user not present: %s", login, resp.StatusCode, string(body)))
			return 0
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

		// firstMirrorDSInOrg returns UID+type of one operator-managed mirror
		// datasource (m- prefix) in the org — the ref a user would pick from the
		// datasource dropdown when authoring in their view.
		firstMirrorDSInOrg := func(orgID int64) (uid, dsType string, ok bool) {
			dses, err := api.GetAllDatasourcesInOrg(ctx, orgID)
			if err != nil {
				return "", "", false
			}
			for _, ds := range dses {
				if ds != nil && strings.HasPrefix(ds.UID, "m-") {
					return ds.UID, ds.Type, true
				}
			}
			return "", "", false
		}

		// sharedCopyInOrg returns the m-s- copy hit in orgID, if present.
		sharedCopyInOrg := func(orgID int64) (*apiclient.GrafanaSearchResult, bool) {
			dashes, err := api.GetAllDashboardsInOrg(ctx, orgID, "")
			if err != nil {
				return nil, false
			}
			for _, d := range dashes {
				if d != nil && !d.IsDeleted && strings.HasPrefix(d.UID, "m-s-") {
					return d, true
				}
			}
			return nil, false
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

			By("enabling aggregatedViews with useMinTenantRole + shareUserDashboards")
			applyManifest(sharedExtFile)

			By("applying tenant + content CRs")
			applyManifest(shTenantFile)
			applyManifest(shDSFile)
			applyManifest(shDashFile)

			By("waiting for the tenant org with the source DS")
			Eventually(func(g Gomega) {
				id, ok := findOrgID(shTenantName)
				g.Expect(ok).To(BeTrue(), "tenant org %q must exist", shTenantName)
				dses, derr := api.GetAllDatasourcesInOrg(ctx, id)
				g.Expect(derr).NotTo(HaveOccurred())
				found := false
				for _, ds := range dses {
					if ds != nil && strings.HasPrefix(ds.UID, shBaseDSUID) {
						found = true
					}
				}
				g.Expect(found).To(BeTrue(), "tenant DS %q* must exist in org %d", shBaseDSUID, id)
			}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

			DeferCleanup(func() {
				By("cleaning up shared-dashboards test resources")
				users, _ := api.GetAllUsers(ctx)
				for _, u := range users {
					if u == nil {
						continue
					}
					if u.Login == authorLogin || u.Login == recipientLogin {
						_, _, _ = doRawInOrg(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", u.ID), 0, nil)
					}
				}
				deleteManifest(shDashFile)
				deleteManifest(shDSFile)
				_, _ = k8sCli.Delete("tenant", shTenantName).Do()

				By("reverting extension to base manifest")
				applyManifest(baseExtAfterFile)

				// Same rationale as the aggregated-views suite: the disable path
				// leaves orgs in place, and the author's org now even contains a
				// user-created dashboard (which the operator deliberately never
				// deletes), so every "Aggregate View — *" org must be removed by
				// hand or it pollutes downstream specs.
				By("removing every Aggregate View — * org this test produced")
				orgs, err := api.GetAllOrganizations(ctx)
				Expect(err).NotTo(HaveOccurred())
				for _, o := range orgs {
					if o == nil || !strings.HasPrefix(o.Name, "Aggregate View — ") {
						continue
					}
					_, _, _ = doRawInOrg("POST", "/api/users/1/using/1", 0, nil)
					resp, body, derr := doRawInOrg("DELETE", fmt.Sprintf("/api/orgs/%d", o.Id), 0, nil)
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
			authorID       int64
			recipientID    int64
			tenantOrgID    int64
			authorOrgID    int64
			recipientOrgID int64
		)

		It("provisions Editor-capable aggregate views for two users of the same tenant", func() {
			authorID = ensureGrafanaUser(authorLogin, authorEmail, "Share E2E Author", authorPass)
			recipientID = ensureGrafanaUser(recipientLogin, recipientEmail, "Share E2E Recipient", recipientPass)
			Expect(authorID).NotTo(BeZero())
			Expect(recipientID).NotTo(BeZero())

			var ok bool
			tenantOrgID, ok = findOrgID(shTenantName)
			Expect(ok).To(BeTrue())

			for _, login := range []string{authorLogin, recipientLogin} {
				_, err := api.AddUserToOrg(ctx, tenantOrgID, login, "Editor")
				Expect(err).To(Or(BeNil(), Satisfy(apiclient.IsConflictErr)),
					"adding %q to tenant org", login)
			}

			By("waiting for both aggregate-view orgs with mirror content")
			Eventually(func(g Gomega) {
				var found bool
				authorOrgID, found = findOrgID(authorOrgName)
				g.Expect(found).To(BeTrue(), "expected org %q", authorOrgName)
				recipientOrgID, found = findOrgID(recipientOrgName)
				g.Expect(found).To(BeTrue(), "expected org %q", recipientOrgName)
				_, _, hasDS := firstMirrorDSInOrg(authorOrgID)
				g.Expect(hasDS).To(BeTrue(), "author org %d must hold a mirror DS", authorOrgID)
			}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
		})

		It("propagates a ClickOps dashboard from the author's view to the recipient's view", func() {
			Expect(authorOrgID).NotTo(BeZero(), "previous spec did not resolve orgs")
			Expect(recipientOrgID).NotTo(BeZero())

			By("creating a dashboard by hand in the author's aggregate view, referencing their mirror DS")
			dsUID, dsType, ok := firstMirrorDSInOrg(authorOrgID)
			Expect(ok).To(BeTrue())
			resp, body, err := doRawInOrg(http.MethodPost, "/api/dashboards/db", authorOrgID, map[string]any{
				"dashboard": map[string]any{
					"uid":   authoredUID,
					"title": authoredTitle,
					"panels": []map[string]any{{
						"type":       "timeseries",
						"title":      "latency",
						"datasource": map[string]any{"type": dsType, "uid": dsUID},
					}},
				},
				"overwrite": true,
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode).To(BeNumerically("<", 300), "create dashboard: %d %s", resp.StatusCode, string(body))

			By("waiting for the m-s- copy in the recipient's view")
			Eventually(func(g Gomega) {
				hit, found := sharedCopyInOrg(recipientOrgID)
				g.Expect(found).To(BeTrue(), "no m-s- copy in recipient org %d yet", recipientOrgID)
				g.Expect(hit.Title).To(Equal(authoredTitle))
				g.Expect(hit.Tags).To(ContainElement("mto-shared"), "copies must be visibly marked")
				g.Expect(hit.FolderTitle).To(Equal("Shared — "+authorLogin), "copies live in the per-author folder")
			}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

			By("asserting the author's own view never receives a copy of their dashboard")
			_, boomerang := sharedCopyInOrg(authorOrgID)
			Expect(boomerang).To(BeFalse(), "an author must not receive an m-s- copy of their own dashboard")
		})

		It("defers the copy's removal for the orphan-absence grace when the author deletes the original", func() {
			Expect(authorOrgID).NotTo(BeZero())
			Expect(recipientOrgID).NotTo(BeZero())

			By("deleting the author's original")
			resp, body, err := doRawInOrg(http.MethodDelete, "/api/dashboards/uid/"+authoredUID, authorOrgID, nil)
			Expect(err).NotTo(HaveOccurred())
			Expect(resp.StatusCode).To(BeNumerically("<", 300), "delete dashboard: %d %s", resp.StatusCode, string(body))

			// Full removal happens only after the 5-minute orphan-absence grace
			// (deliberate: a transient listing blip must not wipe copies), which
			// is too slow to block the suite on. Assert the designed behavior
			// instead: the copy is deliberately KEPT while the grace runs.
			By("asserting the copy is deferred (still present) across several reconciles within the grace")
			Consistently(func() bool {
				_, found := sharedCopyInOrg(recipientOrgID)
				return found
			}).WithTimeout(90*time.Second).WithPolling(10*time.Second).Should(BeTrue(),
				"the m-s- copy must survive the grace window, not vanish on the first cycle")
		})
	})
