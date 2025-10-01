package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	//"net/http/httptest"
	"strings"

	"github.com/go-logr/logr"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// ---- Public interface ----

type Client interface {
	GetHealth() error

	// Organizations
	DeleteOrganization(orgId int) error
	CreateOrganization(payload any) error
	UpdateOrganization(orgId int) error
	GetOrganization(orgId int) (*GrafanaOrganization, error)
	GetAllOrganizations() (*[]GrafanaOrganization, error)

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
	GetAllDashboards(query string) (*[]GrafanaSearchResult, error)

	// Folders
	GetAllFolders(query string) (*[]GrafanaSearchResult, error)

	// Search
	Search(searchType GrafanaSearchType, query string) (*[]GrafanaSearchResult, error)
}

// ---- HTTP client (Grafana HTTP API) ----

type httpClient struct {
	base     string
	hc       *http.Client
	username string
	password string
	log      logr.Logger
}

func NewHTTPClient(baseUrl, username, password string) *httpClient {
	return &httpClient{
		base:     strings.TrimRight(baseUrl, "/"),
		hc:       &http.Client{},
		log:      logf.Log.WithName("httpClient"),
		username: username,
		password: password,
	}
}

func (c *httpClient) authReq(method, path string, body any) (*http.Request, error) {
	req, err := c.req(method, path, body)
	if err != nil {
		c.log.Error(err, "failed to create request")
		return nil, err
	}

	req.SetBasicAuth(c.username, c.password)
	c.log.Info("set basic auth", "user", c.username)
	return req, nil
}

func (c *httpClient) req(method, path string, body any) (*http.Request, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			c.log.Error(err, "failed to marshal body")
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(context.TODO(), method, c.base+path, r)
	if err != nil {
		c.log.Error(err, "failed to create request", "method", method, "base", c.base, "path", path)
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
	defer func() {
		if err := resp.Body.Close(); err != nil {
			c.log.Error(err, "http response body close")
		}
	}()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		c.log.Error(err, "failed to read response body", "method", req.Method, "base", c.base, "path", req.URL.Path)
		return nil, err
	}
	if want2xx && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, fmt.Errorf("HttpClient %s %s: %s", req.Method, req.URL.Path, strings.TrimSpace(string(b)))
	}
	return b, nil
}

// test/http/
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
func (c *httpClient) GetAllOrganizations() (*[]GrafanaOrganization, error) {
	req, err := c.authReq("GET", "/api/orgs", nil)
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
	c.log.V(1).Info("updating SSO settings", "provider", provider, "payload", payload)
	req, err := c.authReq("PUT", "/api/v1/sso-settings/"+provider, payload)
	if err != nil {
		c.log.Error(err, "failed to create request")
		return err
	}
	response, err := c.do(req, true)
	if err != nil {
		c.log.Error(err, "failed to do request")
		return err
	}
	var settings GrafanaSsoSettings
	err = json.Unmarshal(response, &settings)
	if err != nil {
		return err
	}
	return nil
}

// GET /api/v1/sso-settings/:provider
func (c *httpClient) GetSsoSettings(provider string) (*GrafanaSsoSettings, error) {
	c.log.V(1).Info("getting SSO settings", "provider", provider)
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
func (c *httpClient) GetAllDashboards(query string) (*[]GrafanaSearchResult, error) {
	return c.Search(GrafanaSearchTypeDashboard, query)
}
func (c *httpClient) GetAllFolders(query string) (*[]GrafanaSearchResult, error) {
	return c.Search(GrafanaSearchTypeFolder, query)
}

func (c *httpClient) Search(searchType GrafanaSearchType, query string) (*[]GrafanaSearchResult, error) {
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
	var results []GrafanaSearchResult
	err = json.Unmarshal(resp, &results)
	if err != nil {
		return nil, err
	}
	return &results, nil
}
