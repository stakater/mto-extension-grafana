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

// These tests exercise gitOpsViewDashboards end-to-end against a live Grafana: a
// GrafanaDashboard annotated mto.grafana/aggregate-view is pushed into every
// qualifying user's aggregated-view org, with its BASE datasource ref resolved
// per reader — the cross-tenant union Tempo for a two-tenant user, that tenant's
// own Tempo mirror for a single-tenant user, and nothing at all for a user whose
// tenants the dashboard does not cover.
//
// It deliberately reuses the union-trace fixtures (datasource-tempo-e2e.yaml,
// scoped to tenant-a + tenant-b) rather than adding new ones.
var _ = Describe("GitOpsViewDashboards — aggregate-view dashboards as code",
	Ordered, Label("aggregated-views"), Label("gitops-view"), func() {
		const (
			viewExtFile  = "test/manifests/grafana-extension-gitops-view-e2e.yaml"
			baseExtFile  = "test/manifests/grafana-extension.yaml"
			tenantAFile  = "test/manifests/tenant-a.yaml"
			tenantBFile  = "test/manifests/tenant-b.yaml"
			tempoDSFile  = "test/manifests/datasource-tempo-e2e.yaml"
			viewDashFile = "test/manifests/dashboard-aggregate-view-e2e.yaml"

			tenantA      = "tenant-a"
			tenantB      = "tenant-b"
			tempoBaseUID = "tempo-e2e"
			dashBaseUID  = "agg-view-traces-e2e"

			multiLogin  = "e2e-gv-multi"
			singleLogin = "e2e-gv-single"
			userPass    = "E2eGitOpsView1!"
			handmadeUID = "e2e-gv-handmade"

			// Mirrors the operator's derivations; the test asserts the contract, not
			// the hash, so it recomputes prefixes rather than hardcoding digests.
			viewUIDPrefix  = "m-g-"
			unionUIDPrefix = "m-u-"
		)

		var (
			ctx       = context.Background()
			k8sCli    = testutils.NewK8SCli()
			adminUser string
			adminPass string
		)

		// --- helpers ---------------------------------------------------------

		doRaw := func(method, path string, body any) (*http.Response, []byte) {
			var rdr io.Reader
			if body != nil {
				b, err := json.Marshal(body)
				Expect(err).NotTo(HaveOccurred())
				rdr = bytes.NewReader(b)
			}
			req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1:13000"+path, rdr)
			Expect(err).NotTo(HaveOccurred())
			req.SetBasicAuth(adminUser, adminPass)
			if body != nil {
				req.Header.Set("Content-Type", "application/json")
			}
			resp, err := http.DefaultClient.Do(req)
			Expect(err).NotTo(HaveOccurred())
			defer func() { _ = resp.Body.Close() }()
			buf, _ := io.ReadAll(resp.Body)
			return resp, buf
		}

		createUser := func(login string) int64 {
			resp, body := doRaw(http.MethodPost, "/api/admin/users", map[string]string{
				"name": login, "email": login + "@example.com", "login": login, "password": userPass,
			})
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				var out struct {
					ID int64 `json:"id"`
				}
				Expect(json.Unmarshal(body, &out)).To(Succeed())
				return out.ID
			}
			users, err := api.GetAllUsers(ctx)
			Expect(err).NotTo(HaveOccurred(), "create user %d, fallback list failed: %s", resp.StatusCode, string(body))
			for _, u := range users {
				if u != nil && u.Login == login {
					return u.ID
				}
			}
			Fail(fmt.Sprintf("create user %q failed (%d): %s", login, resp.StatusCode, string(body)))
			return 0
		}

		deleteUser := func(login string) {
			users, _ := api.GetAllUsers(ctx)
			for _, u := range users {
				if u != nil && u.Login == login {
					_, _ = doRaw(http.MethodDelete, fmt.Sprintf("/api/admin/users/%d", u.ID), nil)
				}
			}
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

		addToOrg := func(orgID int64, login string) {
			_, err := api.AddUserToOrg(ctx, orgID, login, "Viewer")
			Expect(err).To(Or(BeNil(), Satisfy(apiclient.IsConflictErr)))
		}

		// viewCopyInOrg returns the m-g- dashboard UID present in the org, if any.
		viewCopyInOrg := func(orgID int64) (string, bool) {
			hits, err := api.SearchInOrg(ctx, orgID,
				apiclient.NewGrafanaSearchParams().WithType(apiclient.GrafanaSearchTypeDashboard).WithLimit(1000))
			if err != nil {
				return "", false
			}
			for _, h := range hits {
				if h != nil && strings.HasPrefix(h.UID, viewUIDPrefix) && strings.HasSuffix(h.UID, dashBaseUID) {
					return h.UID, true
				}
			}
			return "", false
		}

		// dashboardInOrg reports whether a dashboard with the given UID exists.
		dashboardInOrg := func(orgID int64, uid string) bool {
			hits, err := api.SearchInOrg(ctx, orgID,
				apiclient.NewGrafanaSearchParams().WithType(apiclient.GrafanaSearchTypeDashboard).WithLimit(1000))
			if err != nil {
				return false
			}
			for _, h := range hits {
				if h != nil && h.UID == uid {
					return true
				}
			}
			return false
		}

		// dashboardVersion returns Grafana's stored version for a dashboard.
		// Grafana increments it on every save, so it is a verbosity-independent
		// way to prove the operator is NOT re-pushing unchanged content — the
		// property that stops every viewer's browser reloading on each cycle.
		dashboardVersion := func(orgID int64, uid string) int64 {
			full, err := api.GetDashboardFullInOrg(ctx, orgID, uid)
			if err != nil || len(full.Dashboard) == 0 {
				return -1
			}
			var model struct {
				Version int64 `json:"version"`
			}
			if err := json.Unmarshal(full.Dashboard, &model); err != nil {
				return -1
			}
			return model.Version
		}

		// panelDSUIDs returns every datasource UID referenced by a dashboard's
		// panels and targets — what the reader's browser will actually query.
		panelDSUIDs := func(orgID int64, uid string) []string {
			full, err := api.GetDashboardFullInOrg(ctx, orgID, uid)
			if err != nil || len(full.Dashboard) == 0 {
				return nil
			}
			var model struct {
				Panels []struct {
					Datasource struct {
						UID string `json:"uid"`
					} `json:"datasource"`
					Targets []struct {
						Datasource struct {
							UID string `json:"uid"`
						} `json:"datasource"`
					} `json:"targets"`
				} `json:"panels"`
			}
			if err := json.Unmarshal(full.Dashboard, &model); err != nil {
				return nil
			}
			var out []string
			for _, p := range model.Panels {
				if p.Datasource.UID != "" {
					out = append(out, p.Datasource.UID)
				}
				for _, t := range p.Targets {
					if t.Datasource.UID != "" {
						out = append(out, t.Datasource.UID)
					}
				}
			}
			return out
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

			By("enabling aggregatedViews + unionTraceDatasource + gitOpsViewDashboards")
			applyManifest(viewExtFile)

			By("applying two tenants and a Tempo datasource scoped to both")
			applyManifest(tenantAFile)
			applyManifest(tenantBFile)
			applyManifest(tempoDSFile)

			By("waiting for both tenant orgs to hold their per-tenant Tempo DS")
			Eventually(func(g Gomega) {
				for _, t := range []string{tenantA, tenantB} {
					id, ok := findOrgID(t)
					g.Expect(ok).To(BeTrue(), "tenant org %q must exist", t)
					dses, dsErr := api.GetAllDatasourcesInOrg(ctx, id)
					g.Expect(dsErr).NotTo(HaveOccurred())
					found := false
					for _, ds := range dses {
						if ds != nil && ds.UID == tempoBaseUID+"-"+t {
							found = true
						}
					}
					g.Expect(found).To(BeTrue(), "per-tenant Tempo DS must exist in org %d", id)
				}
			}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

			By("applying the aggregate-view dashboard")
			applyManifest(viewDashFile)

			DeferCleanup(func() {
				By("cleaning up GitOps view-dashboard e2e resources")
				deleteManifest(viewDashFile)
				deleteUser(multiLogin)
				deleteUser(singleLogin)
				deleteManifest(tempoDSFile)
				_, _ = k8sCli.Delete("tenant", tenantA).Do()
				_, _ = k8sCli.Delete("tenant", tenantB).Do()

				// Wait for the orgs to actually go before handing the cluster on.
				// Deleting a Tenant only starts the reap, and a spec that follows
				// this one may assert on the whole instance — sso_settings_test
				// requires orgMapping to be EMPTY once its own tenant is gone, which
				// a lingering org here breaks.
				By("waiting for both tenant orgs to be reaped")
				Eventually(func(g Gomega) {
					for _, t := range []string{tenantA, tenantB} {
						_, ok := findOrgID(t)
						g.Expect(ok).To(BeFalse(), "tenant org %q must be gone", t)
					}
				}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

				By("reverting extension to base manifest")
				applyManifest(baseExtFile)

				By("removing every Aggregate View — * org this test produced")
				orgs, err := api.GetAllOrganizations(ctx)
				Expect(err).NotTo(HaveOccurred())
				for _, o := range orgs {
					if o == nil || !strings.HasPrefix(o.Name, "Aggregate View — ") {
						continue
					}
					_, _ = doRaw(http.MethodPost, "/api/users/1/using/1", nil)
					_, _ = doRaw(http.MethodDelete, fmt.Sprintf("/api/orgs/%d", o.Id), nil)
				}
			})
		})

		// --- specs -----------------------------------------------------------

		It("delivers the dashboard wired to the UNION datasource for a two-tenant reader", func() {
			Expect(createUser(multiLogin)).NotTo(BeZero())
			aID, ok := findOrgID(tenantA)
			Expect(ok).To(BeTrue())
			bID, ok := findOrgID(tenantB)
			Expect(ok).To(BeTrue())

			By("adding the reader to BOTH tenant orgs")
			addToOrg(aID, multiLogin)
			addToOrg(bID, multiLogin)

			aggName := "Aggregate View — " + multiLogin
			Eventually(func(g Gomega) {
				orgID, found := findOrgID(aggName)
				g.Expect(found).To(BeTrue(), "expected org %q", aggName)

				uid, present := viewCopyInOrg(orgID)
				g.Expect(present).To(BeTrue(), "the m-g- copy must be pushed into the view")

				refs := panelDSUIDs(orgID, uid)
				g.Expect(refs).NotTo(BeEmpty(), "the copy must carry resolved datasource refs")
				for _, ref := range refs {
					g.Expect(ref).To(HavePrefix(unionUIDPrefix),
						"a two-tenant reader's panels must query the cross-tenant union datasource, got %q", ref)
				}
			}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
		})

		It("delivers the same file wired to that tenant's own datasource for a single-tenant reader", func() {
			Expect(createUser(singleLogin)).NotTo(BeZero())
			bID, ok := findOrgID(tenantB)
			Expect(ok).To(BeTrue())

			By("adding the reader to ONE tenant org")
			addToOrg(bID, singleLogin)

			aggName := "Aggregate View — " + singleLogin
			Eventually(func(g Gomega) {
				orgID, found := findOrgID(aggName)
				g.Expect(found).To(BeTrue(), "expected org %q", aggName)

				uid, present := viewCopyInOrg(orgID)
				g.Expect(present).To(BeTrue(),
					"a single-tenant reader must still get a working dashboard, not nothing")

				refs := panelDSUIDs(orgID, uid)
				g.Expect(refs).NotTo(BeEmpty())
				for _, ref := range refs {
					g.Expect(ref).To(HavePrefix("m-"), "must be an operator-managed mirror, got %q", ref)
					g.Expect(ref).NotTo(HavePrefix(unionUIDPrefix),
						"a single-tenant reader has no union datasource; the ref must be their own tenant's mirror")
				}
			}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
		})

		It("reports per-dashboard delivery in the CR status", func() {
			Eventually(func(g Gomega) {
				out, err := testutils.NewK8SCli().
					Get("grafanas.telemetry.tenantoperator.stakater.com", "grafana-sample").
					InNamespace("mto-extension-grafana-system").
					WithFormat("json").Do()
				g.Expect(err).NotTo(HaveOccurred())

				var raw map[string]any
				g.Expect(json.Unmarshal(out.Bytes(), &raw)).To(Succeed())
				status, ok := raw["status"].(map[string]any)
				g.Expect(ok).To(BeTrue(), "status field must exist")

				// The CR must answer "who got this dashboard" without anyone
				// reading operator logs. It must also actually PERSIST: a status
				// field missing from updateStatusWithRetry's field list is silently
				// dropped, which this read-back would catch.
				reports, ok := status["gitOpsViewDashboards"].([]any)
				g.Expect(ok).To(BeTrue(), "status.gitOpsViewDashboards must be persisted")
				var found bool
				for _, r := range reports {
					row, isMap := r.(map[string]any)
					if !isMap || row["name"] != dashBaseUID {
						continue
					}
					found = true
					g.Expect(row).To(HaveKey("received"))
					g.Expect(row["received"]).To(BeNumerically(">=", 1))
				}
				g.Expect(found).To(BeTrue(), "expected a report row for %q", dashBaseUID)

				// Per-user counters must persist too, and survive the status-churn
				// equality check.
				views, ok := status["aggregatedViews"].([]any)
				g.Expect(ok).To(BeTrue())
				var sawCount bool
				for _, v := range views {
					row, isMap := v.(map[string]any)
					if !isMap || row["login"] != multiLogin {
						continue
					}
					g.Expect(row).To(HaveKey("gitOpsViewCount"))
					g.Expect(row["gitOpsViewCount"]).To(BeNumerically(">=", 1))
					sawCount = true
				}
				g.Expect(sawCount).To(BeTrue(), "expected a per-user entry for %q", multiLogin)
			}).WithTimeout(2 * time.Minute).WithPolling(5 * time.Second).Should(Succeed())
		})

		It("does not place the dashboard in tenant orgs (view-only)", func() {
			for _, tenant := range []string{tenantA, tenantB} {
				orgID, ok := findOrgID(tenant)
				Expect(ok).To(BeTrue())
				hits, err := api.SearchInOrg(ctx, orgID,
					apiclient.NewGrafanaSearchParams().WithType(apiclient.GrafanaSearchTypeDashboard).WithLimit(1000))
				Expect(err).NotTo(HaveOccurred())
				for _, h := range hits {
					Expect(h.UID).NotTo(Equal(dashBaseUID),
						"an aggregate-view dashboard must not be synced into tenant org %q", tenant)
				}
			}
		})

		It("does not re-push an unchanged copy, so viewers' browsers never reload", func() {
			orgID, ok := findOrgID("Aggregate View — " + multiLogin)
			Expect(ok).To(BeTrue())
			uid, present := viewCopyInOrg(orgID)
			Expect(present).To(BeTrue())

			before := dashboardVersion(orgID, uid)
			Expect(before).To(BeNumerically(">", 0), "the copy must have a stored version")

			// Aggregated views reconcile every ~10s, so this window covers several
			// full cycles. A version bump here means the hash cache stopped
			// suppressing unchanged pushes — the regression that makes every open
			// dashboard in every view reload on a timer.
			time.Sleep(45 * time.Second)

			Expect(dashboardVersion(orgID, uid)).To(Equal(before),
				"an unchanged aggregate-view dashboard must not be re-saved by the operator")
		})

		It("reaps every copy when the CR is deleted, leaving hand-made content alone", func() {
			orgID, ok := findOrgID("Aggregate View — " + multiLogin)
			Expect(ok).To(BeTrue())

			By("planting a hand-made dashboard INSIDE the view org")
			// /api/dashboards/db writes to the caller's CURRENT org, so the admin
			// has to be moved into the view org first — otherwise the plant lands
			// in org 1 and the assertion below would be vacuous.
			_, _ = doRaw(http.MethodPost, fmt.Sprintf("/api/orgs/%d/users", orgID),
				map[string]string{"loginOrEmail": adminUser, "role": "Admin"})
			resp, body := doRaw(http.MethodPost, fmt.Sprintf("/api/user/using/%d", orgID), nil)
			Expect(resp.StatusCode).To(BeNumerically("<", 300), "admin must be able to enter the view org: %s", string(body))

			resp, body = doRaw(http.MethodPost, "/api/dashboards/db", map[string]any{
				"dashboard": map[string]any{"uid": handmadeUID, "title": "Hand made", "panels": []any{}},
				"overwrite": true,
			})
			Expect(resp.StatusCode).To(BeNumerically("<", 300), "plant failed: %s", string(body))

			By("confirming the plant really is in the view org")
			Expect(dashboardInOrg(orgID, handmadeUID)).To(BeTrue())

			By("deleting the dashboard CR")
			deleteManifest(viewDashFile)

			Eventually(func(g Gomega) {
				_, present := viewCopyInOrg(orgID)
				g.Expect(present).To(BeFalse(), "the m-g- copy must be reaped once its CR is gone")
			}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

			Expect(dashboardInOrg(orgID, handmadeUID)).To(BeTrue(),
				"the operator must never delete a reader's own dashboard")
		})
	})
