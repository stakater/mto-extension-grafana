package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

const (
	inlineExtFile = "test/manifests/grafana-extension-inline-e2e.yaml"
	baseExtFile   = "test/manifests/grafana-extension.yaml"
	tenantFile    = "test/manifests/tenant-a.yaml"
	tenantName    = "tenant-a"
	dexNamespace  = "dex"
	dexService    = "dex"
	dexPort       = 5556
	grafanaPort   = 3000
	adminsUser    = "tenant-a-admins-user"
	ownersUser    = "tenant-a-owners-user"
	userPassword  = "admin1234"
	adminsUserMan = "test/dex/tenant-a-admins-user.yaml"
	ownersUserMan = "test/dex/tenant-a-owners-user.yaml"
	windowsOS     = "windows"
)

func applyManifest(relPath string) {
	path, err := safeRepoRelative(relPath)
	Expect(err).NotTo(HaveOccurred(), "cannot resolve %s", relPath)
	out, err := exec.Command("kubectl", "apply", "-f", path).CombinedOutput()
	Expect(err).NotTo(HaveOccurred(), "kubectl apply failed: %s", string(out))
}

func deleteManifest(relPath string) {
	path, err := safeRepoRelative(relPath)
	Expect(err).NotTo(HaveOccurred(), "cannot resolve %s", relPath)
	_, _ = exec.Command("kubectl", "delete", "-f", path, "--ignore-not-found=true").CombinedOutput()
}

func skipIfSSONotAvailable(err error) {
	if err == nil {
		return
	}
	errMsg := strings.ToLower(err.Error())
	if strings.Contains(errMsg, "status 404") && strings.Contains(errMsg, "sso-settings") {
		Skip("Grafana SSO settings endpoint is not available in this environment")
	}
}

func orgByName(ctx context.Context, name string) (exists bool, id int, err error) {
	orgs, err := api.GetAllOrganizations(ctx)
	if err != nil {
		return false, 0, err
	}
	for _, o := range orgs {
		if o != nil && o.Name == name {
			return true, o.Id, nil
		}
	}
	return false, 0, nil
}

func setupInlineSsoAndTenant(k8sCli testutils.K8SClient) {
	By("applying inline SSO Grafana Extension")
	applyManifest(inlineExtFile)

	By("applying Tenant manifest for org mapping")
	applyManifest(tenantFile)

	DeferCleanup(func() {
		By("reverting Grafana Extension to base manifest")
		applyManifest(baseExtFile)
	})

	DeferCleanup(func() {
		By("deleting the Tenant")
		_, _ = k8sCli.Delete("tenant", tenantName).Do()
	})
}

type portForward struct {
	cmd      *exec.Cmd
	cancel   context.CancelFunc
	drainWg  sync.WaitGroup
	lastLogs bytes.Buffer
}

func startPortForward(namespace, resource string, localPort, remotePort int) (*portForward, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", localPort))
	if err != nil {
		return nil, fmt.Errorf("local port %d busy: %w", localPort, err)
	}
	_ = ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	args := []string{
		"-n", namespace,
		"port-forward",
		resource,
		fmt.Sprintf("%d:%d", localPort, remotePort),
		"--address=127.0.0.1",
	}
	cmd := exec.CommandContext(ctx, "kubectl", args...)
	if runtime.GOOS != windowsOS {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		cancel()
		return nil, err
	}

	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}

	pf := &portForward{cmd: cmd, cancel: cancel}
	drain := func(r io.Reader) {
		defer pf.drainWg.Done()
		buf := make([]byte, 64*1024)
		for {
			n, readErr := r.Read(buf)
			if n > 0 {
				if pf.lastLogs.Len() > 4096 {
					pf.lastLogs.Reset()
				}
				pf.lastLogs.Write(buf[:n])
			}
			if readErr != nil {
				return
			}
		}
	}

	pf.drainWg.Add(2)
	go drain(stdout)
	go drain(stderr)

	return pf, nil
}

func (p *portForward) stop() {
	if p == nil {
		return
	}
	if p.cancel != nil {
		p.cancel()
	}
	if p.cmd != nil && p.cmd.Process != nil && runtime.GOOS != windowsOS {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	} else if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	p.drainWg.Wait()
	if p.cmd != nil {
		_ = p.cmd.Wait()
	}
}

func ensureDexPrereqs() {
	if _, err := exec.Command("kubectl", "get", "crd", "localusers.auth.stakater.com").CombinedOutput(); err != nil {
		Skip("Dex LocalUser CRD not found; skipping login-based test")
	}
	if _, err := exec.Command("kubectl", "get", "svc", "-n", dexNamespace, dexService).CombinedOutput(); err != nil {
		Skip("Dex service not found; skipping login-based test")
	}
}

func waitForHTTP(url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		resp, err := http.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 500 {
				return nil
			}
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("timeout waiting for %s", url)
}

func resolveURL(base string, action string) string {
	if strings.HasPrefix(action, "http://") || strings.HasPrefix(action, "https://") {
		return action
	}
	return strings.TrimRight(base, "/") + action
}

func parseForm(body string, actionContains string) (string, string, error) {
	reForm := regexp.MustCompile(`(?i)<form[^>]*action="([^"]+)"`)
	reReq := regexp.MustCompile(`name="req"\s+value="([^"]+)"`)

	actions := reForm.FindAllStringSubmatch(body, -1)
	reqMatch := reReq.FindStringSubmatch(body)
	req := ""
	if len(reqMatch) > 1 {
		req = reqMatch[1]
	}
	for _, match := range actions {
		if len(match) < 2 {
			continue
		}
		action := match[1]
		if !strings.Contains(action, actionContains) {
			continue
		}
		if req == "" {
			if u, err := url.Parse(action); err == nil {
				req = u.Query().Get("req")
			}
		}
		return action, req, nil
	}
	return "", "", errors.New("form action not found")
}

func loginViaDex(client *http.Client, grafanaLoginURL, dexBaseURL, username, password string) error {
	resp, err := client.Get(grafanaLoginURL)
	if err != nil {
		return err
	}
	bodyBytes, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return err
	}
	body := string(bodyBytes)

	action, req, err := parseForm(body, "/auth/")
	if err != nil {
		// Dex shows a connector selection page with <a> links instead of
		// a <form> when multiple connectors are configured. Follow the
		// local connector link to reach the actual login form.
		reLink := regexp.MustCompile(`href="(/auth/local[^"]*)"`)
		linkMatch := reLink.FindStringSubmatch(body)
		if len(linkMatch) < 2 {
			return fmt.Errorf("dex login form not found (finalURL=%s, bodySnippet=%.500s): %w",
				resp.Request.URL.String(), body, err)
		}
		resp, err = client.Get(resolveURL(dexBaseURL, linkMatch[1]))
		if err != nil {
			return fmt.Errorf("failed to follow local connector link: %w", err)
		}
		bodyBytes, err = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return err
		}
		body = string(bodyBytes)
		action, req, err = parseForm(body, "/auth/")
		if err != nil {
			return fmt.Errorf("dex login form not found after following local connector (finalURL=%s, bodySnippet=%.500s): %w",
				resp.Request.URL.String(), body, err)
		}
	}

	form := url.Values{}
	form.Set("login", username)
	form.Set("password", password)
	if req != "" {
		form.Set("req", req)
	}

	resp, err = client.PostForm(resolveURL(dexBaseURL, action), form)
	if err != nil {
		return err
	}
	bodyBytes, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return err
	}
	body = string(bodyBytes)

	if strings.Contains(body, "approval") || strings.Contains(body, "/approval") {
		approvalAction, approvalReq, err := parseForm(body, "/approval")
		if err != nil {
			return fmt.Errorf("dex approval form not found: %w", err)
		}
		approvalForm := url.Values{}
		approvalForm.Set("approval", "approve")
		if approvalReq != "" {
			approvalForm.Set("req", approvalReq)
		}
		resp, err = client.PostForm(resolveURL(dexBaseURL, approvalAction), approvalForm)
		if err != nil {
			return err
		}
		_, _ = io.ReadAll(resp.Body)
		_ = resp.Body.Close()
	}

	return nil
}

type grafanaUser struct {
	OrgID int64 `json:"orgId"`
}

type grafanaOrg struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func getGrafanaUser(client *http.Client, baseURL string) (*grafanaUser, error) {
	resp, err := client.Get(baseURL + "/api/user")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected /api/user status: %d", resp.StatusCode)
	}
	var user grafanaUser
	if err := json.NewDecoder(resp.Body).Decode(&user); err != nil {
		return nil, err
	}
	return &user, nil
}

func getGrafanaOrg(client *http.Client, baseURL string) (*grafanaOrg, error) {
	resp, err := client.Get(baseURL + "/api/org")
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected /api/org status: %d", resp.StatusCode)
	}
	var org grafanaOrg
	if err := json.NewDecoder(resp.Body).Decode(&org); err != nil {
		return nil, err
	}
	return &org, nil
}

func loginAndFetchOrg(baseURL, dexBaseURL, username, password string) (*grafanaOrg, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 10 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}

	if err := loginViaDex(client, baseURL+"/login/generic_oauth", dexBaseURL, username, password); err != nil {
		return nil, err
	}
	if _, err := getGrafanaUser(client, baseURL); err != nil {
		return nil, err
	}
	return getGrafanaOrg(client, baseURL)
}

var _ = Describe("SSO org role mapping and Dex integration", Ordered, func() {
	var (
		ctx    = context.Background()
		k8sCli = testutils.NewK8SCli()
		orgID  int64
	)

	BeforeAll(func() {
		setupInlineSsoAndTenant(k8sCli)
	})

	It("configures orgMapping and roleAttributePath based on tenants", func() {
		By("waiting for the Grafana org to be created")
		Eventually(func(g Gomega) {
			ok, id, err := orgByName(ctx, tenantName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected org for tenant %q", tenantName)
			orgID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("waiting for SSO settings to be reconciled with tenant-a org mapping")
		Eventually(func(g Gomega) {
			settings, err := api.GetSsoSettings(ctx, "generic_oauth")
			skipIfSSONotAvailable(err)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(settings).NotTo(BeNil())
			g.Expect(settings.Settings).NotTo(BeNil())

			orgMappingRaw, ok := settings.Settings["orgMapping"]
			g.Expect(ok).To(BeTrue(), "orgMapping must be present in SSO settings")
			orgMapping := fmt.Sprintf("%v", orgMappingRaw)

			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-owners:%d:Admin", tenantName, orgID),
			))
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-editors:%d:Editor", tenantName, orgID),
			))
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-viewers:%d:Viewer", tenantName, orgID),
			))

			roleAttributeRaw, ok := settings.Settings["roleAttributePath"]
			g.Expect(ok).To(BeTrue(), "roleAttributePath must be present in SSO settings")
			roleAttributePath := fmt.Sprintf("%v", roleAttributeRaw)

			g.Expect(roleAttributePath).To(ContainSubstring("contains(join(' ', groups), 'clusteradmin') && 'grafanaadmin'"))
			g.Expect(roleAttributePath).To(ContainSubstring("contains(join(' ', groups), 'cluster-admin') && 'grafanaadmin'"))

			g.Expect(roleAttributePath).NotTo(ContainSubstring("owners"))
			g.Expect(roleAttributePath).NotTo(ContainSubstring("editors"))
			g.Expect(roleAttributePath).NotTo(ContainSubstring("viewers"))
			g.Expect(roleAttributePath).NotTo(ContainSubstring(fmt.Sprintf("tenant-%s", tenantName)))

			g.Expect(roleAttributePath).To(ContainSubstring("'None'"))

			strictRaw, ok := settings.Settings["roleAttributeStrict"]
			g.Expect(ok).To(BeTrue(), "roleAttributeStrict must be present in SSO settings")
			g.Expect(fmt.Sprintf("%v", strictRaw)).To(Equal("false"),
				"roleAttributeStrict must be false; tenant users get 'None' from roleAttributePath "+
					"but orgMapping assigns their per-org roles")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	It("includes all tenants in orgMapping and excludes tenant roles from roleAttributePath", func() {
		const tenantBFile = "test/manifests/tenant-b.yaml"
		const tenantBName = "tenant-b"

		By("applying tenant-b manifest")
		applyManifest(tenantBFile)
		DeferCleanup(func() {
			By("deleting tenant-b")
			_, _ = k8sCli.Delete("tenant", tenantBName).Do()
		})

		By("waiting for the Grafana org for tenant-b to be created")
		var orgBID int64
		Eventually(func(g Gomega) {
			ok, id, err := orgByName(ctx, tenantBName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected org for tenant %q", tenantBName)
			orgBID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("waiting for SSO settings to include both tenants")
		Eventually(func(g Gomega) {
			settings, err := api.GetSsoSettings(ctx, "generic_oauth")
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(settings).NotTo(BeNil())
			g.Expect(settings.Settings).NotTo(BeNil())

			orgMapping := fmt.Sprintf("%v", settings.Settings["orgMapping"])
			roleAttributePath := fmt.Sprintf("%v", settings.Settings["roleAttributePath"])

			// tenant-a must be present (orgID from outer scope)
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-owners:%d:Admin", tenantName, orgID),
			), "orgMapping missing tenant-a owners")
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-editors:%d:Editor", tenantName, orgID),
			), "orgMapping missing tenant-a editors")
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-viewers:%d:Viewer", tenantName, orgID),
			), "orgMapping missing tenant-a viewers")

			// tenant-b must be present
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-owners:%d:Admin", tenantBName, orgBID),
			), "orgMapping missing tenant-b owners")
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-editors:%d:Editor", tenantBName, orgBID),
			), "orgMapping missing tenant-b editors")
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tenant-%s-viewers:%d:Viewer", tenantBName, orgBID),
			), "orgMapping missing tenant-b viewers")

			// roleAttributePath must NOT include tenant patterns — tenant roles handled by orgMapping only
			g.Expect(roleAttributePath).NotTo(ContainSubstring("owners"),
				"roleAttributePath must not contain tenant owner patterns")
			g.Expect(roleAttributePath).NotTo(ContainSubstring("editors"),
				"roleAttributePath must not contain tenant editor patterns")
			g.Expect(roleAttributePath).NotTo(ContainSubstring("viewers"),
				"roleAttributePath must not contain tenant viewer patterns")

			// roleAttributePath should only have cluster-admin patterns + fallback
			g.Expect(roleAttributePath).To(ContainSubstring("clusteradmin"),
				"roleAttributePath missing cluster-admin pattern")
			g.Expect(roleAttributePath).To(ContainSubstring("'None'"),
				"roleAttributePath missing fallback")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	It("applies Dex-specific SSO endpoints", func() {
		settings, err := api.GetSsoSettings(ctx, "generic_oauth")
		skipIfSSONotAvailable(err)
		Expect(err).NotTo(HaveOccurred())
		Expect(settings).NotTo(BeNil())
		Expect(settings.Settings).NotTo(BeNil())

		Expect(fmt.Sprintf("%v", settings.Settings["authUrl"])).To(Equal("http://localhost:5556/auth"))
		Expect(fmt.Sprintf("%v", settings.Settings["tokenUrl"])).To(Equal("http://dex.dex.svc.cluster.local:5556/token"))
		Expect(fmt.Sprintf("%v", settings.Settings["apiUrl"])).To(Equal("http://dex.dex.svc.cluster.local:5556/userinfo"))
		Expect(fmt.Sprintf("%v", settings.Settings["orgAttributePath"])).To(Equal("groups"))
	})

	It("does not map tenant admin groups to org assignment", func() {
		settings, err := api.GetSsoSettings(ctx, "generic_oauth")
		skipIfSSONotAvailable(err)
		Expect(err).NotTo(HaveOccurred())
		Expect(settings).NotTo(BeNil())
		Expect(settings.Settings).NotTo(BeNil())

		orgMappingRaw, ok := settings.Settings["orgMapping"]
		Expect(ok).To(BeTrue(), "orgMapping must be present in SSO settings")
		orgMapping := fmt.Sprintf("%v", orgMappingRaw)
		Expect(orgMapping).NotTo(ContainSubstring("tenant-tenant-a-admins"))

		roleAttributeRaw, ok := settings.Settings["roleAttributePath"]
		Expect(ok).To(BeTrue(), "roleAttributePath must be present in SSO settings")
		roleAttributePath := fmt.Sprintf("%v", roleAttributeRaw)
		Expect(roleAttributePath).NotTo(ContainSubstring("tenant-tenant-a-admins"))
	})

	It("assigns org based on group naming during login", func() {
		ensureDexPrereqs()

		By("creating Dex local users with admin and owner groups")
		applyManifest(adminsUserMan)
		applyManifest(ownersUserMan)
		DeferCleanup(func() {
			deleteManifest(adminsUserMan)
			deleteManifest(ownersUserMan)
		})

		By("starting port-forward for Dex and Grafana (login)")
		dexPF, err := startPortForward(dexNamespace, "service/"+dexService, dexPort, dexPort)
		if err != nil {
			Skip(fmt.Sprintf("Dex port-forward unavailable: %v", err))
		}
		DeferCleanup(dexPF.stop)

		grafanaPF, err := startPortForward(grafanaSvcNamespace, "service/"+grafanaSvcName, grafanaPort, grafanaSvcPort)
		if err != nil {
			Skip(fmt.Sprintf("Grafana port-forward unavailable: %v", err))
		}
		DeferCleanup(grafanaPF.stop)

		if err := waitForHTTP("http://localhost:5556/.well-known/openid-configuration", 60*time.Second); err != nil {
			Skip(fmt.Sprintf("Dex OIDC endpoint not reachable: %v", err))
		}
		if err := waitForHTTP("http://localhost:3000/login", 60*time.Second); err != nil {
			Skip(fmt.Sprintf("Grafana login not reachable: %v", err))
		}

		By("ensuring tenant org exists")
		Eventually(func(g Gomega) {
			ok, id, e := orgByName(ctx, tenantName)
			g.Expect(e).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected org for tenant %q", tenantName)
			orgID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("logging in with admin-named group (should land in Main Org)")
		var adminOrg *grafanaOrg
		Eventually(func() error {
			var e error
			adminOrg, e = loginAndFetchOrg("http://localhost:3000", "http://localhost:5556", adminsUser, userPassword)
			return e
		}).WithTimeout(60 * time.Second).WithPolling(5 * time.Second).Should(Succeed())
		Expect(adminOrg).NotTo(BeNil())
		Expect(adminOrg.Name).To(Equal("Main Org."))

		By("logging in with owners group (should land in tenant org)")
		var ownerOrg *grafanaOrg
		Eventually(func() error {
			var e error
			ownerOrg, e = loginAndFetchOrg("http://localhost:3000", "http://localhost:5556", ownersUser, userPassword)
			return e
		}).WithTimeout(60 * time.Second).WithPolling(5 * time.Second).Should(Succeed())
		Expect(ownerOrg).NotTo(BeNil())
		Expect(ownerOrg.ID).To(Equal(orgID))
	})
})

// Verify SSO org mapping correctness: valid org IDs and no duplicates.
// Skips automatically when SSO is not configured (no Dex).
var _ = Describe("SSO org mapping correctness", Label("e2e", "bugfix", "sso"), func() {
	ctx := context.Background()

	ssoOrgMapping := func() (string, bool) {
		settings, err := api.GetSsoSettings(ctx, "generic_oauth")
		if err != nil || settings == nil || settings.Settings == nil {
			return "", false
		}
		raw, ok := settings.Settings["orgMapping"]
		if !ok {
			return "", false
		}
		s := fmt.Sprintf("%v", raw)
		if s == "" || s == "<nil>" || s == "[]" {
			return "", false
		}
		return s, true
	}

	It("should reference active tenant org IDs in orgMapping", func() {
		orgMapping, available := ssoOrgMapping()
		if !available {
			Skip("SSO orgMapping not configured (requires Dex + inline SSO mode)")
		}
		Expect(orgMapping).To(MatchRegexp(`:\d+:`),
			"orgMapping entries should contain numeric org IDs")
	})

	It("should have no duplicate (pattern:orgID) pairs in orgMapping", func() {
		orgMapping, available := ssoOrgMapping()
		if !available {
			Skip("SSO orgMapping not configured (requires Dex + inline SSO mode)")
		}

		cleaned := strings.TrimPrefix(orgMapping, "[")
		cleaned = strings.TrimSuffix(cleaned, "]")

		var entries []string
		for _, part := range strings.FieldsFunc(cleaned, func(r rune) bool {
			return r == ',' || r == ' '
		}) {
			if t := strings.TrimSpace(part); t != "" {
				entries = append(entries, t)
			}
		}

		seen := make(map[string]bool, len(entries))
		for _, entry := range entries {
			parts := strings.SplitN(entry, ":", 3)
			key := entry
			if len(parts) >= 2 {
				key = parts[0] + ":" + parts[1]
			}
			Expect(seen[key]).To(BeFalse(),
				"duplicate orgMapping entry: %q (full: %s)", entry, orgMapping)
			seen[key] = true
		}
		Expect(entries).NotTo(BeEmpty())
	})
})

// Verify tieBreakStrategy is consumed by the reconciler and reflected
// in the orgMapping sent to Grafana. Skips when SSO is not configured.
var _ = Describe("SSO tieBreakStrategy", Ordered, Label("e2e", "sso", "tiebreak"), func() {
	var (
		ctx    = context.Background()
		k8sCli = testutils.NewK8SCli()
		orgID  int64
	)

	const crdResource = "grafanas.telemetry.tenantoperator.stakater.com"
	const crName = "grafana-sample"
	const crNamespace = "mto-extension-grafana-system"

	// The CI deploys a demo CR named "mto-extension-grafana" that also
	// manages SSO on the same Grafana instance. Disable its SSO so it
	// does not overwrite the settings configured by grafana-sample.
	const demoCRName = "mto-extension-grafana"

	BeforeAll(func() {
		setupInlineSsoAndTenant(k8sCli)

		By("disabling SSO on the demo CR to prevent conflicting SSO writes")
		out, err := exec.Command("kubectl", "patch", crdResource, demoCRName,
			"-n", crNamespace, "--type=merge",
			"-p", `{"spec":{"sso":{"mode":"disabled"}}}`).CombinedOutput()
		if err == nil {
			DeferCleanup(func() {
				By("restoring demo CR SSO mode")
				applyManifest("test/manifests/grafana-ext-inline-demo.yaml")
			})
		} else {
			_, _ = fmt.Fprintf(GinkgoWriter, "demo CR patch skipped (may not exist): %s\n", string(out))
		}

		Eventually(func(g Gomega) {
			ok, id, err := orgByName(ctx, tenantName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected org for tenant %q", tenantName)
			orgID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	patchTenantRoleMapping := func(patchJSON string) {
		out, err := exec.Command("kubectl", "patch", crdResource, crName,
			"-n", crNamespace, "--type=merge", "-p", patchJSON).CombinedOutput()
		ExpectWithOffset(1, err).NotTo(HaveOccurred(),
			"kubectl patch failed: %s", string(out))
	}

	It("should keep the lower role with tieBreakStrategy=lowest", func() {
		patchJSON := `{"spec":{"tenantRoleMapping":{` +
			`"owner":{"pattern":"tie-break-{{.Tenant}}","grafanaRole":"admin"},` +
			`"editor":{"pattern":"tie-break-{{.Tenant}}","grafanaRole":"editor"},` +
			`"viewer":{"pattern":"viewer-{{.Tenant}}","grafanaRole":"viewer"},` +
			`"tieBreakStrategy":"lowest"}}}`
		patchTenantRoleMapping(patchJSON)

		DeferCleanup(func() {
			By("restoring inline SSO manifest")
			applyManifest(inlineExtFile)
		})

		Eventually(func(g Gomega) {
			settings, err := api.GetSsoSettings(ctx, "generic_oauth")
			skipIfSSONotAvailable(err)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(settings).NotTo(BeNil())
			g.Expect(settings.Settings).NotTo(BeNil())

			orgMappingRaw, ok := settings.Settings["orgMapping"]
			g.Expect(ok).To(BeTrue(), "orgMapping must be present")
			orgMapping := fmt.Sprintf("%v", orgMappingRaw)

			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("tie-break-%s:%d:Editor", tenantName, orgID)),
				"lowest strategy should keep Editor over Admin for duplicate pattern")
			g.Expect(orgMapping).NotTo(ContainSubstring(
				fmt.Sprintf("tie-break-%s:%d:Admin", tenantName, orgID)),
				"Admin should be replaced by Editor with lowest strategy")
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("viewer-%s:%d:Viewer", tenantName, orgID)),
				"non-duplicate viewer pattern should remain")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	It("should remove conflicting entries with tieBreakStrategy=deny", func() {
		patchJSON := `{"spec":{"tenantRoleMapping":{` +
			`"owner":{"pattern":"deny-test-{{.Tenant}}","grafanaRole":"admin"},` +
			`"editor":{"pattern":"deny-test-{{.Tenant}}","grafanaRole":"editor"},` +
			`"viewer":{"pattern":"viewer-{{.Tenant}}","grafanaRole":"viewer"},` +
			`"tieBreakStrategy":"deny"}}}`
		patchTenantRoleMapping(patchJSON)

		DeferCleanup(func() {
			By("restoring inline SSO manifest")
			applyManifest(inlineExtFile)
		})

		Eventually(func(g Gomega) {
			settings, err := api.GetSsoSettings(ctx, "generic_oauth")
			skipIfSSONotAvailable(err)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(settings).NotTo(BeNil())
			g.Expect(settings.Settings).NotTo(BeNil())

			orgMappingRaw, ok := settings.Settings["orgMapping"]
			g.Expect(ok).To(BeTrue(), "orgMapping must be present")
			orgMapping := fmt.Sprintf("%v", orgMappingRaw)

			g.Expect(orgMapping).NotTo(ContainSubstring("deny-test-"),
				"deny strategy should remove all entries for conflicting pattern")
			g.Expect(orgMapping).To(ContainSubstring(
				fmt.Sprintf("viewer-%s:%d:Viewer", tenantName, orgID)),
				"non-conflicting viewer pattern should remain")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})
})

// Verify that orgMapping is cleared from SSO settings when all tenants
// are deleted, preventing stale org ID references from breaking SSO login.
var _ = Describe("SSO orgMapping cleanup on tenant deletion", Ordered, Label("e2e", "sso", "cleanup"), func() {
	var (
		ctx    = context.Background()
		k8sCli = testutils.NewK8SCli()
	)

	const (
		cleanupTenantFile = "test/manifests/tenant-a.yaml"
		cleanupTenantName = "tenant-a"
	)

	BeforeAll(func() {
		By("checking SSO endpoint availability before any setup")
		_, ssoErr := api.GetSsoSettings(ctx, "generic_oauth")
		skipIfSSONotAvailable(ssoErr)

		// This spec asserts orgMapping is EMPTY once its own tenant is gone, so no
		// other tenant may exist when it starts. Specs run in random order and some
		// keep their tenant on purpose (dashboard_datasource_refs keeps mytenant),
		// so a fixed list of names failed twice: first on tenant-b, then on mytenant.
		By("ensuring clean state: removing every tenant")
		out, err := exec.Command("kubectl", "get", "tenants",
			"-o", "jsonpath={.items[*].metadata.name}").CombinedOutput()
		Expect(err).NotTo(HaveOccurred(), "listing tenants: %s", out)
		leftover := strings.Fields(string(out))
		for _, t := range leftover {
			_, _ = k8sCli.Delete("tenant", t).Do()
		}
		Eventually(func(g Gomega) {
			for _, t := range append(leftover, cleanupTenantName) {
				ok, _, err := orgByName(ctx, t)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(ok).To(BeFalse(), "org %q should not exist before test", t)
			}
		}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())

		By("applying inline SSO Grafana Extension")
		applyManifest(inlineExtFile)
	})

	It("sets orgMapping when tenant exists", func() {
		By("applying tenant manifest")
		applyManifest(cleanupTenantFile)

		By("waiting for the Grafana org to be created")
		var orgID int64
		Eventually(func(g Gomega) {
			ok, id, err := orgByName(ctx, cleanupTenantName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeTrue(), "expected org for tenant %q", cleanupTenantName)
			orgID = int64(id)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())

		By("verifying SSO orgMapping contains the tenant org ID")
		Eventually(func(g Gomega) {
			settings, err := api.GetSsoSettings(ctx, "generic_oauth")
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(settings).NotTo(BeNil())
			g.Expect(settings.Settings).NotTo(BeNil())

			orgMapping := fmt.Sprintf("%v", settings.Settings["orgMapping"])
			g.Expect(orgMapping).To(ContainSubstring(fmt.Sprintf(":%d:", orgID)),
				"orgMapping should reference the tenant org ID")
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	It("clears orgMapping when all tenants are deleted", func() {
		By("deleting the tenant")
		_, err := k8sCli.Delete("tenant", cleanupTenantName).Do()
		Expect(err).NotTo(HaveOccurred())

		By("waiting for the Grafana org to be removed")
		Eventually(func(g Gomega) {
			ok, _, err := orgByName(ctx, cleanupTenantName)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(ok).To(BeFalse(), "expected org %q to be deleted", cleanupTenantName)
		}).WithTimeout(2 * time.Minute).WithPolling(2 * time.Second).Should(Succeed())

		By("verifying orgMapping is cleared in SSO settings")
		Eventually(func(g Gomega) {
			settings, err := api.GetSsoSettings(ctx, "generic_oauth")
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(settings).NotTo(BeNil())
			g.Expect(settings.Settings).NotTo(BeNil())

			raw := settings.Settings["orgMapping"]
			orgMapping := fmt.Sprintf("%v", raw)
			g.Expect(orgMapping).To(SatisfyAny(Equal(""), Equal("<nil>")),
				"orgMapping should be empty after all tenants deleted, got: %s", orgMapping)
		}).WithTimeout(2 * time.Minute).WithPolling(3 * time.Second).Should(Succeed())
	})

	AfterAll(func() {
		By("cleaning up tenant resources")
		deleteManifest(cleanupTenantFile)
		_, _ = k8sCli.Delete("tenant", cleanupTenantName).Do()
		By("reverting Grafana Extension to base manifest")
		applyManifest(baseExtFile)
	})
})
