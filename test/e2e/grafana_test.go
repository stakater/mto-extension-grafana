//go:build e2e

package e2e

// The specs read Grafana through this client of their own, on raw net/http,
// as the admin or as a person signed in through Dex.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Where the suite reaches Grafana and Dex: the NodePorts kind-config.yaml maps
// to the host.
const (
	grafanaURL = "http://localhost:34000"
	dexURL     = "http://localhost:36556"
)

// grafanaAPI calls Grafana as one identity: the admin (basic auth) or a person
// signed in through Dex (a cookie jar).
type grafanaAPI struct {
	base      string
	http      *http.Client
	basicAuth *url.Userinfo
}

// newAdminAPI calls Grafana with the admin credentials.
func newAdminAPI(user, password string) *grafanaAPI {
	return &grafanaAPI{
		base:      grafanaURL,
		http:      &http.Client{Timeout: 30 * time.Second},
		basicAuth: url.UserPassword(user, password),
	}
}

// apiError is a Grafana answer outside 2xx.
type apiError struct {
	Method, Path string
	Status       int
	Body         string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("%s %s: HTTP %d: %s", e.Method, e.Path, e.Status, e.Body)
}

// isNotFound reports whether err is Grafana's 404.
func isNotFound(err error) bool {
	var apiErr *apiError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// do calls Grafana. orgID, when not 0, is sent as X-Grafana-Org-Id. body,
// when not nil, is sent as JSON; out, when not nil, receives the JSON answer.
// An answer outside 2xx is an *apiError.
func (g *grafanaAPI) do(ctx context.Context, method, path string, orgID int64, body, out any) error {
	status, raw, err := g.send(ctx, method, path, orgID, body)
	if err != nil {
		return err
	}
	// Grafana answers 401 "token needs to be rotated" for a session it means
	// to renew; the browser then rotates it, and so does the suite.
	if status == http.StatusUnauthorized && strings.Contains(string(raw), "token needs to be rotated") {
		if _, _, err := g.send(ctx, http.MethodPost, "/api/user/auth-tokens/rotate", 0, nil); err != nil {
			return fmt.Errorf("rotating the session token: %w", err)
		}
		if status, raw, err = g.send(ctx, method, path, orgID, body); err != nil {
			return err
		}
	}
	if status < 200 || status > 299 {
		return &apiError{Method: method, Path: path, Status: status, Body: string(raw)}
	}
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("%s %s: decoding %q: %w", method, path, raw, err)
		}
	}
	return nil
}

func (g *grafanaAPI) send(ctx context.Context, method, path string, orgID int64, body any) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, nil, fmt.Errorf("encoding the body of %s %s: %w", method, path, err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.base+path, reader)
	if err != nil {
		return 0, nil, fmt.Errorf("building %s %s: %w", method, path, err)
	}
	req.Header.Set("Accept", "application/json")
	// Grafana 13.2.7 otherwise answers the data source proxy from a copy of
	// the data source it caches for a few seconds, which may be one changed
	// or deleted since.
	req.Header.Set("X-Grafana-NoCache", "true")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if orgID != 0 {
		req.Header.Set("X-Grafana-Org-Id", strconv.FormatInt(orgID, 10))
	}
	if g.basicAuth != nil {
		password, _ := g.basicAuth.Password()
		req.SetBasicAuth(g.basicAuth.Username(), password)
	}
	resp, err := g.http.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, fmt.Errorf("reading the answer to %s %s: %w", method, path, err)
	}
	return resp.StatusCode, raw, nil
}

// Org is a Grafana organization.
type Org struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// orgByName reads the organization called name; isNotFound tells a missing
// one.
func (g *grafanaAPI) orgByName(ctx context.Context, name string) (Org, error) {
	var o Org
	err := g.do(ctx, http.MethodGet, "/api/orgs/name/"+url.PathEscape(name), 0, nil, &o)
	return o, err
}

// orgs lists every organization. /api/orgs pages from 0; the e2e Grafana
// holds far fewer than one page.
func (g *grafanaAPI) orgs(ctx context.Context) ([]Org, error) {
	var out []Org
	err := g.do(ctx, http.MethodGet, "/api/orgs?perpage=5000", 0, nil, &out)
	return out, err
}

// Datasource is a Grafana data source as the API reads it.
type Datasource struct {
	UID      string         `json:"uid"`
	Name     string         `json:"name"`
	Type     string         `json:"type"`
	URL      string         `json:"url"`
	JSONData map[string]any `json:"jsonData"`
}

// datasources lists the data sources of organization orgID (0: the caller's
// current organization).
func (g *grafanaAPI) datasources(ctx context.Context, orgID int64) ([]Datasource, error) {
	var out []Datasource
	err := g.do(ctx, http.MethodGet, "/api/datasources", orgID, nil, &out)
	return out, err
}

// Echo is what the echo backend answers: the request a data source sent it.
type Echo struct {
	Path           string `json:"path"`
	XScopeOrgID    string `json:"xScopeOrgID"`
	Authorization  string `json:"authorization"`
	UpstreamSecret string `json:"upstreamSecret"`
}

// echo sends a request through Grafana's data source proxy to data source
// uid in organization orgID (0: the caller's current one), which must point
// at the echo backend, and returns what the backend received.
func (g *grafanaAPI) echo(ctx context.Context, orgID int64, uid string) (Echo, error) {
	var e Echo
	err := g.do(ctx, http.MethodGet, "/api/datasources/proxy/uid/"+url.PathEscape(uid)+"/echo", orgID, nil, &e)
	return e, err
}

// SearchHit is one entry of /api/search.
type SearchHit struct {
	UID         string   `json:"uid"`
	Title       string   `json:"title"`
	Type        string   `json:"type"`
	Tags        []string `json:"tags"`
	FolderUID   string   `json:"folderUid"`
	FolderTitle string   `json:"folderTitle"`
}

// managedTag is the tag the chart gives every dashboard copy
// (dashboards.tags); dashboards made by hand don't have it.
const managedTag = "mto-grafana-managed"

// dashboards lists the dashboards of organization orgID (0: the caller's
// current organization), only those with tag unless it is "".
func (g *grafanaAPI) dashboards(ctx context.Context, orgID int64, tag string) ([]SearchHit, error) {
	path := "/api/search?type=dash-db&limit=5000"
	if tag != "" {
		path += "&tag=" + url.QueryEscape(tag)
	}
	var out []SearchHit
	err := g.do(ctx, http.MethodGet, path, orgID, nil, &out)
	return out, err
}

// createDashboard makes a dashboard by hand in folderUID ("" is the top).
func (g *grafanaAPI) createDashboard(ctx context.Context, orgID int64, uid, title, folderUID string) error {
	body := map[string]any{"dashboard": map[string]any{"uid": uid, "title": title}, "overwrite": true}
	if folderUID != "" {
		body["folderUid"] = folderUID
	}
	return g.do(ctx, http.MethodPost, "/api/dashboards/db", orgID, body, nil)
}

// deleteDashboard deletes a dashboard by hand.
func (g *grafanaAPI) deleteDashboard(ctx context.Context, orgID int64, uid string) error {
	return g.do(ctx, http.MethodDelete, "/api/dashboards/uid/"+url.PathEscape(uid), orgID, nil, nil)
}

// Folder is a Grafana folder.
type Folder struct {
	UID       string `json:"uid"`
	Title     string `json:"title"`
	ParentUID string `json:"parentUid"`
}

// folder reads folder uid in organization orgID.
func (g *grafanaAPI) folder(ctx context.Context, orgID int64, uid string) (Folder, error) {
	var f Folder
	err := g.do(ctx, http.MethodGet, "/api/folders/"+url.PathEscape(uid), orgID, nil, &f)
	return f, err
}

// deleteFolder deletes a folder, and what it holds, by hand.
func (g *grafanaAPI) deleteFolder(ctx context.Context, orgID int64, uid string) error {
	return g.do(ctx, http.MethodDelete, "/api/folders/"+url.PathEscape(uid), orgID, nil, nil)
}

// folders lists the top-level folders of organization orgID.
func (g *grafanaAPI) folders(ctx context.Context, orgID int64) ([]Folder, error) {
	var out []Folder
	err := g.do(ctx, http.MethodGet, "/api/folders?limit=1000", orgID, nil, &out)
	return out, err
}

// FolderPermission is one entry of a folder's permission list: for a role,
// a user or a team.
type FolderPermission struct {
	Role       string `json:"role"`
	UserID     int64  `json:"userId"`
	UserLogin  string `json:"userLogin"`
	TeamID     int64  `json:"teamId"`
	Permission int    `json:"permission"`
	Inherited  bool   `json:"inherited"`
}

// folderPermissions reads a folder's permission list.
func (g *grafanaAPI) folderPermissions(ctx context.Context, orgID int64, uid string) ([]FolderPermission, error) {
	var out []FolderPermission
	err := g.do(ctx, http.MethodGet, "/api/folders/"+url.PathEscape(uid)+"/permissions", orgID, nil, &out)
	return out, err
}

// dashboardPaths lists the dashboards of organization orgID (0: the caller's
// current one), only those with tag unless it is "", as
// "folder/sub-folder/title", sorted, with every folder on the way: what a
// person sees when they browse. A dashboard at the top is just its title.
func (g *grafanaAPI) dashboardPaths(ctx context.Context, orgID int64, tag string) ([]string, error) {
	entries, err := g.dashboardEntries(ctx, orgID, tag)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Path)
	}
	sort.Strings(out)
	return out, nil
}

// DashboardEntry is a dashboard's path, as dashboardPaths prints it, and its
// UID.
type DashboardEntry struct {
	Path, UID string
}

// dashboardEntries lists the dashboards of organization orgID as
// dashboardPaths does, each with its UID.
func (g *grafanaAPI) dashboardEntries(ctx context.Context, orgID int64, tag string) ([]DashboardEntry, error) {
	hits, err := g.dashboards(ctx, orgID, tag)
	if err != nil {
		return nil, err
	}
	titles := map[string]Folder{}
	path := func(uid string) (string, error) {
		var parts []string
		for uid != "" {
			f, ok := titles[uid]
			if !ok {
				if f, err = g.folder(ctx, orgID, uid); err != nil {
					return "", err
				}
				titles[uid] = f
			}
			parts = append([]string{f.Title}, parts...)
			uid = f.ParentUID
		}
		return strings.Join(parts, "/"), nil
	}
	out := make([]DashboardEntry, 0, len(hits))
	for _, h := range hits {
		p, err := path(h.FolderUID)
		if err != nil {
			return nil, err
		}
		if p != "" {
			p += "/"
		}
		out = append(out, DashboardEntry{Path: p + h.Title, UID: h.UID})
	}
	return out, nil
}

// dashboardModel reads the model of dashboard uid in organization orgID.
func (g *grafanaAPI) dashboardModel(ctx context.Context, orgID int64, uid string) (map[string]any, error) {
	var out struct {
		Dashboard map[string]any `json:"dashboard"`
	}
	err := g.do(ctx, http.MethodGet, "/api/dashboards/uid/"+url.PathEscape(uid), orgID, nil, &out)
	return out.Dashboard, err
}

// panelDatasourceUIDs returns the data source UIDs that the panels of a
// dashboard model, and their queries, read: each once, sorted.
func panelDatasourceUIDs(model map[string]any) []string {
	uids := map[string]bool{}
	ref := func(node any) {
		m, _ := node.(map[string]any)
		ds, _ := m["datasource"].(map[string]any)
		if uid, _ := ds["uid"].(string); uid != "" {
			uids[uid] = true
		}
	}
	panels, _ := model["panels"].([]any)
	for _, p := range panels {
		ref(p)
		panel, _ := p.(map[string]any)
		targets, _ := panel["targets"].([]any)
		for _, t := range targets {
			ref(t)
		}
	}
	return slices.Sorted(maps.Keys(uids))
}

// OrgMembership is one organization a user belongs to.
type OrgMembership struct {
	OrgID int64  `json:"orgId"`
	Name  string `json:"name"`
	Role  string `json:"role"`
}

// myOrgs lists the organizations of the signed-in person, as they see them.
func (g *grafanaAPI) myOrgs(ctx context.Context) ([]OrgMembership, error) {
	var out []OrgMembership
	err := g.do(ctx, http.MethodGet, "/api/user/orgs", 0, nil, &out)
	return out, err
}

// User is the signed-in person as Grafana sees them.
type User struct {
	Login          string `json:"login"`
	OrgID          int64  `json:"orgId"`
	IsGrafanaAdmin bool   `json:"isGrafanaAdmin"`
}

// user reads the signed-in person.
func (g *grafanaAPI) user(ctx context.Context) (User, error) {
	var u User
	err := g.do(ctx, http.MethodGet, "/api/user", 0, nil, &u)
	return u, err
}

// switchOrg makes organization id the caller's current organization, as the
// organization switcher does.
func (g *grafanaAPI) switchOrg(ctx context.Context, id int64) error {
	return g.do(ctx, http.MethodPost, fmt.Sprintf("/api/user/using/%d", id), 0, nil, nil)
}

// formAction finds the action of the Dex login form.
var formAction = regexp.MustCompile(`<form[^>]*action="([^"]+)"`)

// signIn signs in to Grafana through Dex the way a browser does: Grafana's
// generic_oauth login sends it to Dex's login form, the form posts the
// password, and Dex sends it back to Grafana with a code. It returns a client
// that calls Grafana as that person.
func signIn(ctx context.Context, login, password string) (*grafanaAPI, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("making a cookie jar: %w", err)
	}
	hc := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	page, landed, err := fetch(ctx, hc, http.MethodGet, grafanaURL+"/login/generic_oauth", nil)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(landed, dexURL) {
		return nil, fmt.Errorf("signing in: Grafana sent the browser to %s, not to Dex", landed)
	}
	m := formAction.FindSubmatch(page)
	if m == nil {
		return nil, fmt.Errorf("signing in: no login form at %s", landed)
	}
	action := strings.ReplaceAll(string(m[1]), "&amp;", "&")
	form := url.Values{"login": {login}, "password": {password}}
	_, landed, err = fetch(ctx, hc, http.MethodPost, dexURL+action, form)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(landed, grafanaURL) {
		return nil, fmt.Errorf("signing in: the browser ended at %s, not in Grafana", landed)
	}
	g := &grafanaAPI{base: grafanaURL, http: hc}
	if _, err := g.user(ctx); err != nil {
		return nil, fmt.Errorf("signing in: Grafana has no session after the login: %w", err)
	}
	return g, nil
}

// fetch follows redirects and returns the final page and its URL. A form is
// posted as application/x-www-form-urlencoded.
func fetch(ctx context.Context, hc *http.Client, method, target string, form url.Values) ([]byte, string, error) {
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, "", fmt.Errorf("building %s %s: %w", method, target, err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("%s %s: %w", method, target, err)
	}
	defer func() { _ = resp.Body.Close() }()
	page, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("reading %s: %w", resp.Request.URL, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s %s ended at %s with HTTP %d: %.300s",
			method, target, resp.Request.URL, resp.StatusCode, page)
	}
	return page, resp.Request.URL.String(), nil
}

// claims are the JWT claims the reader-token specs read.
type claims struct {
	Subject  string   `json:"sub"`
	Audience []string `json:"aud"`
}

// bearerClaims decodes the payload of the JWT in an "Authorization: Bearer"
// header value. It checks no signature: the spec asks whose token Grafana
// sent, not whether the token is valid.
func bearerClaims(header string) (claims, error) {
	token, ok := strings.CutPrefix(header, "Bearer ")
	if !ok {
		return claims{}, fmt.Errorf("%q is no Bearer token", header)
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return claims{}, fmt.Errorf("the token has %d parts, a JWT has 3", len(parts))
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return claims{}, fmt.Errorf("decoding the token's payload: %w", err)
	}
	var c claims
	if err := json.Unmarshal(raw, &c); err != nil {
		return claims{}, fmt.Errorf("reading the token's payload: %w", err)
	}
	return c, nil
}
