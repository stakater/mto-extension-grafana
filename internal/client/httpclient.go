package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/go-logr/logr"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type GrafanaSearchType string

const (
	GrafanaSearchTypeFolder    GrafanaSearchType = "dash-folder"
	GrafanaSearchTypeDashboard GrafanaSearchType = "dash-db"
)

type GrafanaHealth struct {
	Database string `json:"database,omitempty"`
	Commit   string `json:"commit,omitempty"`
	Version  string `json:"version,omitempty"`
}

type GrafanaBasicResponse struct {
	Message string `json:"message,omitempty"`
	OrgId   int    `json:"orgId,omitempty"`
	Id      int    `json:"id,omitempty"`
}

type GrafanaDashboard struct {
	Dashboard GrafanaDashboardDetail `json:"dashboard,omitempty"`
	Meta      GrafanaDashboardMeta   `json:"meta,omitempty"`
}

type GrafanaDashboardDetail struct {
	Id            int      `json:"id,omitempty"`
	Uid           string   `json:"uid,omitempty"`
	Title         string   `json:"title,omitempty"`
	Tags          []string `json:"tags,omitempty"`
	Timezone      string   `json:"timezone,omitempty"`
	SchemaVersion int      `json:"schemaVersion,omitempty"`
	Version       int      `json:"version,omitempty"`
	// More fields can be added as needed
}

type GrafanaDashboardMeta struct {
	IsStarred bool   `json:"isStarred,omitempty"`
	Url       string `json:"url,omitempty"`
	FolderId  int    `json:"folderId,omitempty"`
	FolderUid string `json:"folderUid,omitempty"`
	Slug      string `json:"slug,omitempty"` // deprecated in Grafana v5.0
}

type GrafanaDashboardResponse struct {
	Id      int    `json:"id,omitempty"`
	Uid     string `json:"uid,omitempty"`
	Url     string `json:"url,omitempty"`
	Status  string `json:"status,omitempty"`
	Version int    `json:"version,omitempty"`
	Slug    string `json:"slug,omitempty"` // deprecated in Grafana v5.0
}

type GrafanaSearchResult struct {
	Id        int               `json:"id,omitempty"`
	Uid       string            `json:"uid,omitempty"`
	Title     string            `json:"title,omitempty"`
	Url       string            `json:"url,omitempty"`
	Type      GrafanaSearchType `json:"type,omitempty"`
	Tags      []string          `json:"tags,omitempty"`
	IsStarred bool              `json:"isStarred,omitempty"`
	Uri       string            `json:"uri,omitempty"` // deprecated in Grafana v5.0
}

type GrafanaDataSource struct {
	Id                int            `json:"id,omitempty"`
	OrgId             int            `json:"orgId,omitempty"`
	Uid               string         `json:"uid,omitempty"`
	Name              string         `json:"name,omitempty"`
	Type              string         `json:"type,omitempty"`
	TypeLogoUrl       string         `json:"typeLogoUrl,omitempty"`
	Access            string         `json:"access,omitempty"`
	Url               string         `json:"url,omitempty"`
	Password          string         `json:"password,omitempty"`
	User              string         `json:"user,omitempty"`
	Database          string         `json:"database,omitempty"`
	BasicAuth         bool           `json:"basicAuth,omitempty"`
	BasicAuthUser     string         `json:"basicAuthUser,omitempty"`
	BasicAuthPassword string         `json:"basicAuthPassword,omitempty"`
	WithCredentials   bool           `json:"withCredentials,omitempty"`
	IsDefault         bool           `json:"isDefault,omitempty"`
	JsonData          map[string]any `json:"jsonData"`
	SecureJsonFields  map[string]any `json:"secureJsonFields"`
	ReadOnly          bool           `json:"readOnly,omitempty"`
	Version           int            `json:"version,omitempty"`
}

type GrafanaDataSourceResponse struct {
	Datasource GrafanaDataSource `json:"datasource"`
	Message    string            `json:"message,omitempty"`
	OrgId      int               `json:"orgId,omitempty"`
	Id         int               `json:"id,omitempty"`
}

type GrafanaOrganization struct {
	Id      int            `json:"id,omitempty"`
	Name    string         `json:"name,omitempty"`
	Address map[string]any `json:"address,omitempty"`
}

type GrafanaSsoSettings struct {
	Id       string         `json:"id,omitempty"`
	Provider string         `json:"provider,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
	Source   string         `json:"source,omitempty"`
}

type GrafanaAdminStats struct {
	Users       int `json:"users,omitempty"`
	Orgs        int `json:"orgs,omitempty"`
	Dashboards  int `json:"dashboards,omitempty"`
	Snapshots   int `json:"snapshots,omitempty"`
	Tags        int `json:"tags,omitempty"`
	Datasources int `json:"datasources,omitempty"`
	Playlists   int `json:"playlists,omitempty"`
	Stars       int `json:"stars,omitempty"`
	Alerts      int `json:"alerts,omitempty"`
	ActiveUsers int `json:"activeUsers,omitempty"`
}

// ---- Public interface ----

type Client interface {
	GetHealth() error

	// Organizations
	DeleteOrganization(orgId int) error
	CreateOrganization(payload any) error
	UpdateOrganization(orgId int) error
	GetOrganization(orgId int) (*GrafanaOrganization, error)
	GetAllOrganizations(provider string) (*[]GrafanaOrganization, error)

	// SSO Settings
	CheckSsoSettings(provider string) (bool, error)
	UpdateSsoSettings(provider string, payload any) error
	GetSsoSettings(provider string) (*GrafanaSsoSettings, error)
	ListSsoSettings() (*[]GrafanaSsoSettings, error)

	// Admin
	GetAdminStats() (*GrafanaAdminStats, error)

	// Data sources
	DeleteDatasource(uid string) error
	UpdateDatasource(uid string, payload any) error
	GetDatasource(uid string) (*GrafanaDataSource, error)
	GetAllDatasources() (*[]GrafanaDataSource, error)

	// Dashboards
	DeleteDashboard(uid string) error
	CreateUpdateDashboards(payload any) error
	GetDashboard(uid string) (*GrafanaDashboard, error)
	GetAllDashboards(searchType GrafanaSearchType, query string) (*[]GrafanaDashboard, error)
}

// ---- HTTP client (Grafana HTTP API) ----

type httpClient struct {
	base     string // e.g. https://grafana.example:3000
	hc       *http.Client
	username string
	password string
	log      logr.Logger
}

func NewHTTPClientFromGrafana(g *utils.GrafanaInstance) *httpClient {
	username, err := g.GetApiUsername()
	if err != nil {
		panic(err)
	}
	password, err := g.GetApiPassword()
	if err != nil {
		panic(err)
	}
	return NewHTTPClient(g.GetUrl(), username, password)
}

func NewHTTPClient(baseUrl, username, password string) *httpClient {
	return &httpClient{
		base: strings.TrimRight(baseUrl, "/"),
		hc:   &http.Client{},
		log:  logf.Log.WithName("httpClient"),
	}
}

func (c *httpClient) authReq(method, path string, body any) (*http.Request, error) {
	req, err := c.req(method, path, body)
	if err != nil {
		return nil, err
	}

	req.SetBasicAuth(c.username, c.password)
	return req, nil
}

func (c *httpClient) req(method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(context.TODO(), method, c.base+path, r)
	if err != nil {
		return nil, err
	}

	req.Close = true
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c *httpClient) do(req *http.Request, want2xx bool) ([]byte, error) {
	c.log.Info("Doing request", "url", req.URL.String(), "method", req.Method, "headers", req.Header, "body", req.Body)
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	c.log.Info("Got response", "headers", resp.Header, "body", resp.Body)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if want2xx && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, fmt.Errorf("HttpClient %s %s: %s", req.Method, req.URL.Path, strings.TrimSpace(string(b)))
	}
	return b, nil
}

/*
func (c *httpClient) authReq(ctx context.Context, method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Vault-Token", c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}
*/

/*
func (c *httpClient) do(req *http.Request, want2xx bool) ([]byte, error) {
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if want2xx && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, fmt.Errorf("bao %s %s: %s", req.Method, req.URL.Path, strings.TrimSpace(string(b)))
	}
	return b, nil
}
*/

func (c *httpClient) GetHealth() error {
	req, err := c.req("GET", "/api/health", nil)
	if err != nil {
		c.log.Error(err, "failed to create request")
		return err
	}
	response, err := c.do(req, true)
	if err != nil {
		c.log.Error(err, "failed to do request")
		return err
	}
	var health GrafanaHealth
	err = json.Unmarshal(response, &health)
	if err != nil {
		c.log.Error(err, "failed to unmarshal response")
		return err
	}
	if health.Database != "ok" {
		c.log.Error(fmt.Errorf("invalid health response: %s", string(response)), "invalid response", "response", string(response))
		return fmt.Errorf("invalid health response: %s", string(response))
	}
	return nil
}

// --- Organizations

// DELETE /api/orgs/:orgId
func (c *httpClient) DeleteOrganization(orgId int) error {
	req, err := c.authReq("DELETE", fmt.Sprintf("/api/orgs/%d", orgId), nil)
	if err != nil {
		return err
	}
	_, err = c.do(req, true)
	return err
}

// POST /api/orgs
func (c *httpClient) CreateOrganization(payload any) error {
	req, err := c.authReq("POST", "/api/orgs", payload)
	if err != nil {
		return err
	}
	_, err = c.do(req, true)
	return err
}

// PUT /api/orgs/:orgId
func (c *httpClient) UpdateOrganization(orgId int) error {
	// This method should accept a payload, but the signature does not. Add if needed.
	req, err := c.authReq("PUT", fmt.Sprintf("/api/orgs/%d", orgId), nil)
	if err != nil {
		return err
	}
	_, err = c.do(req, true)
	return err
}

// GET /api/org/:orgId
func (c *httpClient) GetOrganization(orgId int) (*GrafanaOrganization, error) {
	req, err := c.authReq("GET", fmt.Sprintf("/api/org/%d", orgId), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var org GrafanaOrganization
	err = json.Unmarshal(resp, &org)
	if err != nil {
		return nil, err
	}
	return &org, nil
}

// GET /api/orgs?perpage=10&page=1
func (c *httpClient) GetAllOrganizations(provider string) (*[]GrafanaOrganization, error) {
	// provider is not used in the API path, but could be used for filtering if needed
	req, err := c.authReq("GET", "/api/orgs?perpage=100&page=1", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var orgs []GrafanaOrganization
	err = json.Unmarshal(resp, &orgs)
	if err != nil {
		return nil, err
	}
	return &orgs, nil
}

// --- SSO Settings ---

// CheckSsoSettings returns true if single-sign on settings with given name exists and has somewhat sane values.
func (c *httpClient) CheckSsoSettings(provider string) (bool, error) {
	return false, nil
}

// PUT /api/v1/sso-settings/:provider
func (c *httpClient) UpdateSsoSettings(provider string, payload any) error {
	req, err := c.req("PUT", "/api/v1/sso-settings/"+provider, payload)
	if err != nil {
		c.log.Error(err, "failed to create request")
		return err
	}
	response, err := c.do(req, true)
	if err != nil {
		c.log.Error(err, "failed to do request")
		return err
	}
	var health GrafanaHealth
	err = json.Unmarshal(response, &health)
	if err != nil {
		c.log.Error(err, "failed to unmarshal response")
		return err
	}
	if health.Database != "ok" {
		c.log.Error(fmt.Errorf("invalid health response: %s", string(response)), "invalid response", "response", string(response))
		return fmt.Errorf("invalid health response: %s", string(response))
	}
	return nil
}

// GET /api/v1/sso-settings/:provider
func (c *httpClient) GetSsoSettings(provider string) (*GrafanaSsoSettings, error) {
	req, err := c.authReq("GET", "/api/v1/sso-settings/"+provider, nil)
	if err != nil {
		return nil, err
	}
	response, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var settings GrafanaSsoSettings
	err = json.Unmarshal(response, &settings)
	if err != nil {
		return nil, err
	}
	return &settings, nil
}

// GET /api/v1/sso-settings
func (c *httpClient) ListSsoSettings() (*[]GrafanaSsoSettings, error) {
	req, err := c.authReq("GET", "/api/v1/sso-settings", nil)
	if err != nil {
		return nil, err
	}
	response, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var settings []GrafanaSsoSettings
	err = json.Unmarshal(response, &settings)
	if err != nil {
		return nil, err
	}
	return &settings, nil
}

// GET /api/admin/stats
func (c *httpClient) GetAdminStats() (*GrafanaAdminStats, error) {
	req, err := c.authReq("GET", "/api/admin/stats", nil)
	if err != nil {
		return nil, err
	}
	response, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var stats GrafanaAdminStats
	err = json.Unmarshal(response, &stats)
	if err != nil {
		return nil, err
	}
	return &stats, nil
}

// --- Data sources ---

// DELETE /api/datasources/uid/:uid
func (c *httpClient) DeleteDatasource(uid string) error {
	req, err := c.authReq("DELETE", "/api/datasources/uid/"+uid, nil)
	if err != nil {
		return err
	}
	_, err = c.do(req, true)
	return err
}

// PUT /api/datasources/uid/:uid
func (c *httpClient) UpdateDatasource(uid string, payload any) error {
	var (
		req *http.Request
		err error
	)
	if uid == "" {
		// Create new datasource
		req, err = c.authReq("POST", "/api/datasources", payload)
	} else {
		// Update existing datasource
		req, err = c.authReq("PUT", "/api/datasources/uid/"+uid, payload)
	}
	if err != nil {
		return err
	}
	_, err = c.do(req, true)
	return err
}

// GET /api/datasources/uid/:uid
func (c *httpClient) GetDatasource(uid string) (*GrafanaDataSource, error) {
	req, err := c.authReq("GET", "/api/datasources/uid/"+uid, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var ds GrafanaDataSource
	err = json.Unmarshal(resp, &ds)
	if err != nil {
		return nil, err
	}
	return &ds, nil
}

// GET /api/datasources
func (c *httpClient) GetAllDatasources() (*[]GrafanaDataSource, error) {
	req, err := c.authReq("GET", "/api/datasources", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var datasources []GrafanaDataSource
	err = json.Unmarshal(resp, &datasources)
	if err != nil {
		return nil, err
	}
	return &datasources, nil
}

// --- Dashboards ---

// DELETE /api/dashboards/uid/:uid
func (c *httpClient) DeleteDashboard(uid string) error {
	req, err := c.authReq("DELETE", "/api/dashboards/uid/"+uid, nil)
	if err != nil {
		return err
	}
	_, err = c.do(req, true)
	return err
}

// POST /api/dashboards/db
// Creates a new dashboard or updates an existing dashboard.
func (c *httpClient) CreateUpdateDashboards(payload any) error {
	req, err := c.authReq("POST", "/api/dashboards/db", payload)
	if err != nil {
		return err
	}
	_, err = c.do(req, true)
	return err
}

// GET /api/dashboards/uid/:uid
func (c *httpClient) GetDashboard(uid string) (*GrafanaDashboard, error) {
	req, err := c.authReq("GET", "/api/dashboards/uid/"+uid, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var dashboard GrafanaDashboard
	err = json.Unmarshal(resp, &dashboard)
	if err != nil {
		return nil, err
	}
	return &dashboard, nil
}

// GET /api/search/
// Query parameters:
//   - query				Search Query
//   - tag				List of tags to search for
//   - type				Type to search for, `dash-folder` or `dash-db“
//   - dashboardIds		List of dashboard id’s to search for
//   - dashboardUIDs		List of dashboard uid’s to search for
//   - folderUIDs		List of folder UIDs to search in
//   - starred			Flag indicating if only starred Dashboards should be returned
//   - limit				Limit the number of returned results (max is 5000; default is 1000)
//   - page				Use this parameter to access hits beyond limit.
//     Numbering starts at 1.
//     limit param acts as page size.
//     Only available in Grafana v6.2+.
func (c *httpClient) GetAllDashboards(searchType GrafanaSearchType, query string) (*[]GrafanaDashboard, error) {
	// Compose query string
	q := fmt.Sprintf("/api/search/?type=%s", string(searchType))
	if query != "" {
		q += "&query=" + query
	}
	req, err := c.authReq("GET", q, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req, true)
	if err != nil {
		return nil, err
	}
	var dashboards []GrafanaDashboard
	err = json.Unmarshal(resp, &dashboards)
	if err != nil {
		return nil, err
	}
	return &dashboards, nil
}
