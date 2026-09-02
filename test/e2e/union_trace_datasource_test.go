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

// These tests exercise the unionTraceDatasource feature end-to-end against a
// live Grafana: with aggregatedViews + unionTraceDatasource enabled, a user who
// belongs to TWO tenants gets a single cross-tenant Tempo datasource ("m-u-…")
// in their aggregated-view org, while a user in ONE tenant does not (a union
// over a single tenant would just duplicate the per-tenant copy).
var _ = Describe("UnionTraceDatasource — cross-tenant Tempo DS in aggregated views",
	Ordered, Label("aggregated-views"), Label("union"), func() {
		const (
			unionExtFile = "test/manifests/grafana-extension-aggregated-union-e2e.yaml"
			baseExtFile  = "test/manifests/grafana-extension.yaml"
			tenantAFile  = "test/manifests/tenant-a.yaml"
			tenantBFile  = "test/manifests/tenant-b.yaml"
			tempoDSFile  = "test/manifests/datasource-tempo-e2e.yaml"
			tenantA      = "tenant-a"
			tenantB      = "tenant-b"
			tempoBaseUID = "tempo-e2e"

			multiLogin  = "e2e-union-multi"
			singleLogin = "e2e-union-single"
			userPass    = "E2eUnionPass1!"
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

		createUser := func(login, email string) int64 {
			resp, body := doRaw(http.MethodPost, "/api/admin/users", map[string]string{
				"name": login, "email": email, "login": login, "password": userPass,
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

		// unionTempoInOrg reports whether an operator-built UNION Tempo datasource
		// (type tempo, "m-u-" mirror prefix) exists in the org.
		unionTempoInOrg := func(orgID int64) bool {
			dses, err := api.GetAllDatasourcesInOrg(ctx, orgID)
			if err != nil {
				return false
			}
			for _, ds := range dses {
				if ds != nil && ds.Type == "tempo" && strings.HasPrefix(ds.UID, "m-u-") {
					return true
				}
			}
			return false
		}

		// perTenantTempoMirrorInOrg reports whether a per-tenant Tempo mirror
		// (type tempo, "m-" prefix but NOT the "m-u-" union) exists in the org.
		perTenantTempoMirrorInOrg := func(orgID int64) bool {
			dses, err := api.GetAllDatasourcesInOrg(ctx, orgID)
			if err != nil {
				return false
			}
			for _, ds := range dses {
				if ds != nil && ds.Type == "tempo" &&
					strings.HasPrefix(ds.UID, "m-") && !strings.HasPrefix(ds.UID, "m-u-") {
					return true
				}
			}
			return false
		}

		addToOrg := func(orgID int64, login string) {
			_, err := api.AddUserToOrg(ctx, orgID, login, "Editor")
			Expect(err).To(Or(BeNil(), Satisfy(apiclient.IsConflictErr)))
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

			By("enabling aggregatedViews + unionTraceDatasource via the extension CR")
			applyManifest(unionExtFile)

			By("applying two tenants + a Tempo datasource scoped to both")
			applyManifest(tenantAFile)
			applyManifest(tenantBFile)
			applyManifest(tempoDSFile)

			By("waiting for both tenant orgs to have their per-tenant Tempo DS")
			Eventually(func(g Gomega) {
				for _, t := range []string{tenantA, tenantB} {
					id, ok := findOrgID(t)
					g.Expect(ok).To(BeTrue(), "tenant org %q must exist", t)
					g.Expect(dsByUIDInOrg(tempoBaseUID+"-"+t, id)).To(BeTrue(),
						"per-tenant Tempo DS %q must exist in org %d", tempoBaseUID+"-"+t, id)
				}
			}).WithTimeout(3 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

			DeferCleanup(func() {
				By("cleaning up union-trace e2e resources")
				deleteUser(multiLogin)
				deleteUser(singleLogin)
				deleteManifest(tempoDSFile)
				_, _ = k8sCli.Delete("tenant", tenantA).Do()
				_, _ = k8sCli.Delete("tenant", tenantB).Do()

				// Deleting a Tenant only starts the reap; a spec that follows may
				// assert on the whole instance, so wait for the orgs to be gone.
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
					// Grafana refuses to delete a user's current org; move admin off first.
					_, _ = doRaw(http.MethodPost, "/api/users/1/using/1", nil)
					_, _ = doRaw(http.MethodDelete, fmt.Sprintf("/api/orgs/%d", o.Id), nil)
				}
			})
		})

		// --- specs -----------------------------------------------------------

		It("provisions a union Tempo datasource for a user in TWO tenants", func() {
			userID := createUser(multiLogin, multiLogin+"@example.com")
			Expect(userID).NotTo(BeZero())

			aID, ok := findOrgID(tenantA)
			Expect(ok).To(BeTrue())
			bID, ok := findOrgID(tenantB)
			Expect(ok).To(BeTrue())

			By("adding the user to BOTH tenant orgs")
			addToOrg(aID, multiLogin)
			addToOrg(bID, multiLogin)

			By("waiting for the aggregated-view org to appear with the union Tempo DS")
			aggName := "Aggregate View — " + multiLogin
			Eventually(func(g Gomega) {
				id, found := findOrgID(aggName)
				g.Expect(found).To(BeTrue(), "expected org %q", aggName)
				g.Expect(unionTempoInOrg(id)).To(BeTrue(),
					"union Tempo DS (m-u-… ) must exist in %q for a 2-tenant user", aggName)
			}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
		})

		It("does NOT provision a union DS for a user in ONE tenant (single-tenant skip)", func() {
			userID := createUser(singleLogin, singleLogin+"@example.com")
			Expect(userID).NotTo(BeZero())

			aID, ok := findOrgID(tenantA)
			Expect(ok).To(BeTrue())

			By("adding the user to ONE tenant org only")
			addToOrg(aID, singleLogin)

			aggName := "Aggregate View — " + singleLogin
			By("waiting for the aggregated-view org with its per-tenant Tempo mirror")
			var aggID int64
			Eventually(func(g Gomega) {
				id, found := findOrgID(aggName)
				g.Expect(found).To(BeTrue(), "expected org %q", aggName)
				g.Expect(perTenantTempoMirrorInOrg(id)).To(BeTrue(),
					"per-tenant Tempo mirror must exist in %q", aggName)
				aggID = id
			}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

			By("asserting NO union DS is present (and stays absent)")
			Consistently(func() bool {
				return unionTempoInOrg(aggID)
			}).WithTimeout(20*time.Second).WithPolling(4*time.Second).Should(BeFalse(),
				"a single-tenant user must not get a union Tempo DS in %q", aggName)
		})
	})
