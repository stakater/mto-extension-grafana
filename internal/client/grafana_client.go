package client

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
)

// httpClient implements the Client interface and embeds httpclient.Client.
type httpClient struct {
	httpclient.Client
}

func NewHTTPClient(baseUrl, username, password string) *httpClient {
	return &httpClient{
		Client: httpclient.NewHTTPClient(baseUrl, username, password),
	}
}

// ---- Public interface ----

type Client interface {
	httpclient.Client
	GetHealth(ctx context.Context) (*GrafanaHealth, error)

	// Organizations
	DeleteOrganization(ctx context.Context, orgID int64) (*GrafanaDefaultResponse, error)
	CreateOrganization(ctx context.Context, payload any) (*GrafanaOrganizationResponse, error)
	UpdateOrganization(ctx context.Context, orgId int, payload any) (*GrafanaDefaultResponse, error)
	GetOrganization(ctx context.Context, orgId int) (*GrafanaOrganization, error)
	GetAllOrganizations(ctx context.Context) ([]*GrafanaOrganization, error)

	// SSO Settings
	UpdateSsoSettings(ctx context.Context, provider string, payload any) error
	GetSsoSettings(ctx context.Context, provider string) (*GrafanaSsoSettings, error)
	ListSsoSettings(ctx context.Context) ([]*GrafanaSsoSettings, error)

	// Admin
	GetAdminStats(ctx context.Context) (*GrafanaAdminStats, error)

	// Data sources
	DeleteDatasource(ctx context.Context, uid string) (*GrafanaDefaultResponse, error)
	CreateDatasource(ctx context.Context, payload any) (*GrafanaDataSourceResponse, error)
	UpdateDatasource(ctx context.Context, uid string, payload any) (*GrafanaDataSourceResponse, error)
	GetDatasource(ctx context.Context, uid string) (*GrafanaDataSource, error)
	GetAllDatasources(ctx context.Context) ([]*GrafanaDataSource, error)
	GetAllDatasourcesInOrg(ctx context.Context, orgId int64) ([]*GrafanaDataSource, error)
	DeleteDatasourceInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDefaultResponse, error)
	UpsertDatasourceInOrg(ctx context.Context, orgID int64, uid string, payload any) (*GrafanaDataSourceResponse, error)

	// Dashboards
	DeleteDashboard(ctx context.Context, uid string) (*GrafanaDefaultResponse, error)
	DeleteDashboardInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDefaultResponse, error)
	CreateUpdateDashboards(ctx context.Context, payload any) (*GrafanaDashboardResponse, error)
	CreateUpdateDashboardInOrg(ctx context.Context, orgID int64, payload *GrafanaDashboardRequest) (*GrafanaDashboardResponse, error)
	GetDashboard(ctx context.Context, uid string) (*GrafanaDashboard, error)
	GetDashboardInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDashboard, error)
	GetDashboardFullInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDashboardFull, error)
	GetAllDashboardsInOrg(ctx context.Context, orgID int64, query string) ([]*GrafanaSearchResult, error)

	// Folder Permissions
	UpdateFolderPermissionsInOrg(ctx context.Context, orgID int64, uid string, payload any) (*GrafanaDefaultResponse, error)

	// Search
	Search(ctx context.Context, params *GrafanaSearchParams) ([]*GrafanaSearchResult, error)
	SearchInOrg(ctx context.Context, orgID int64, params *GrafanaSearchParams) ([]*GrafanaSearchResult, error)

	// Dashboard Permissions
	GetDashboardPermissionsInOrg(ctx context.Context, orgID int64, uid string) ([]GrafanaPermissions, error)
	UpdateDashboardPermissionsInOrg(ctx context.Context, orgID int64, uid string, payload any) (*GrafanaDefaultResponse, error)

	// Folders
	DeleteFolder(ctx context.Context, uid string) (*GrafanaDefaultResponse, error)
	DeleteFolderInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDefaultResponse, error)
	CreateFolderInOrg(ctx context.Context, orgID int64, payload any) (*GrafanaFolder, error)
	UpdateFolder(ctx context.Context, uid string, payload any) (*GrafanaFolder, error)
	UpdateFolderInOrg(ctx context.Context, orgID int64, uid string, payload any) (*GrafanaFolder, error)
	GetFolderInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaFolder, error)
	GetAllFolders(ctx context.Context) ([]*GrafanaFolderReference, error)

	// Users (admin scope)
	GetAllUsers(ctx context.Context) ([]*GrafanaUser, error)
	GetUserOrgs(ctx context.Context, userID int64) ([]*GrafanaUserOrgMembership, error)
	AddUserToOrg(ctx context.Context, orgID int64, loginOrEmail, role string) (*GrafanaDefaultResponse, error)
	UpdateUserRoleInOrg(ctx context.Context, orgID, userID int64, role string) (*GrafanaDefaultResponse, error)
	SetUserUsingOrg(ctx context.Context, userID, orgID int64) (*GrafanaDefaultResponse, error)
}

// --- Other APIs

func (c *httpClient) GetHealth(ctx context.Context) (*GrafanaHealth, error) {
	var health GrafanaHealth
	err := c.Request(ctx, httpclient.GET, "/api/health", nil, &health, true)
	if err != nil {
		return nil, err
	}
	return &health, nil
}

// --- Organizations

// DELETE /api/orgs/:orgId
func (c *httpClient) DeleteOrganization(ctx context.Context, orgID int64) (*GrafanaDefaultResponse, error) {
	var org GrafanaDefaultResponse
	err := c.Request(ctx, httpclient.DELETE, fmt.Sprintf("/api/orgs/%d", orgID), nil, &org, true)
	if err != nil {
		return nil, err
	}
	return &org, nil
}

// POST /api/orgs
func (c *httpClient) CreateOrganization(ctx context.Context, payload any) (*GrafanaOrganizationResponse, error) {
	var org GrafanaOrganizationResponse
	err := c.Request(ctx, httpclient.POST, "/api/orgs", payload, &org, true)
	if err != nil {
		return nil, err
	}
	return &org, nil
}

// PUT /api/orgs/:orgId
func (c *httpClient) UpdateOrganization(ctx context.Context, orgId int, payload any) (*GrafanaDefaultResponse, error) {
	var org GrafanaDefaultResponse
	err := c.Request(ctx, httpclient.PUT, fmt.Sprintf("/api/orgs/%d", orgId), payload, &org, true)
	if err != nil {
		return nil, err
	}
	return &org, nil
}

// GET /api/org/:orgId
func (c *httpClient) GetOrganization(ctx context.Context, orgId int) (*GrafanaOrganization, error) {
	var org GrafanaOrganization
	err := c.Request(ctx, httpclient.GET, fmt.Sprintf("/api/orgs/%d", orgId), nil, &org, true)
	if err != nil {
		return nil, err
	}
	return &org, nil
}

// GetAllOrganizations returns every Grafana org, paginating GET /api/orgs with
// explicit numeric perpage+page. /api/orgs caps a page at 1000; a single bare
// page silently truncates on large installs, so a caller scanning for an org by
// name (e.g. ensureAggregatedOrg) could miss it and then 409-loop trying to
// create it.
//
// IMPORTANT: /api/orgs `page` is 0-indexed on Grafana 12.x — page 1 is the
// *second* page, so starting at page 1 returns nothing on any install with
// ≤perPage orgs (empirically confirmed on 12.3.0: `?perpage=1000&page=1` → []).
// Start at page 0. This is also robust across versions: a 1-indexed server that
// clamps page<1 to the first page still returns the first page for page 0.
// NOTE: /api/users is 1-indexed instead — do NOT copy this start value into
// GetAllUsers (it starts at page 1 and is correct as-is).
//
// The de-dup + no-progress guard bounds the loop even against a hypothetical
// Grafana build that ignored `page` and repeated the first page forever: pages
// are merged by org id, and a full page that yields nothing new stops the loop
// (with a warning) rather than hanging the reconcile.
func (c *httpClient) GetAllOrganizations(ctx context.Context) ([]*GrafanaOrganization, error) {
	const perPage = 1000
	var out []*GrafanaOrganization
	seen := make(map[int]struct{})
	for page := 0; ; page++ {
		var batch []*GrafanaOrganization
		path := fmt.Sprintf("/api/orgs?perpage=%d&page=%d", perPage, page)
		if err := c.Request(ctx, httpclient.GET, path, nil, &batch, true); err != nil {
			return nil, err
		}
		added := 0
		for _, o := range batch {
			if o == nil {
				continue
			}
			if _, dup := seen[o.Id]; dup {
				continue
			}
			seen[o.Id] = struct{}{}
			out = append(out, o)
			added++
		}
		if len(batch) < perPage {
			return out, nil // short page → last page
		}
		if added == 0 {
			// A full page with no new orgs means the server ignored `page` and
			// repeated results. Stop rather than loop forever; the org list is
			// truncated at perPage, so surface it instead of failing silently.
			logf.FromContext(ctx).WithName("GetAllOrganizations").Info(
				"WARNING: /api/orgs returned a full page with no new orgs; server may not honor page pagination — org list truncated",
				"perPage", perPage)
			return out, nil
		}
	}
}

// --- SSO Settings ---

// PUT /api/v1/sso-settings/:provider
func (c *httpClient) UpdateSsoSettings(ctx context.Context, provider string, payload any) error {
	return c.Request(ctx, httpclient.PUT, "/api/v1/sso-settings/"+provider, payload, nil, true)
}

// GET /api/v1/sso-settings/:provider
func (c *httpClient) GetSsoSettings(ctx context.Context, provider string) (*GrafanaSsoSettings, error) {
	var sso GrafanaSsoSettings
	err := c.Request(ctx, httpclient.GET, "/api/v1/sso-settings/"+provider, nil, &sso, true)
	if err != nil {
		return nil, err
	}
	return &sso, nil
}

// GET /api/v1/sso-settings
func (c *httpClient) ListSsoSettings(ctx context.Context) ([]*GrafanaSsoSettings, error) {
	var sso []*GrafanaSsoSettings
	err := c.Request(ctx, httpclient.GET, "/api/v1/sso-settings", nil, &sso, true)
	if err != nil {
		return nil, err
	}
	return sso, nil
}

// GET /api/admin/stats
func (c *httpClient) GetAdminStats(ctx context.Context) (*GrafanaAdminStats, error) {
	var stats GrafanaAdminStats
	err := c.Request(ctx, httpclient.GET, "/api/admin/stats", nil, &stats, true)
	if err != nil {
		return nil, err
	}
	return &stats, nil
}

// --- Data sources ---

// DELETE /api/datasources/uid/:uid
func (c *httpClient) DeleteDatasource(ctx context.Context, uid string) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	err := c.Request(ctx, httpclient.DELETE, "/api/datasources/uid/"+uid, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// POST /api/datasources
func (c *httpClient) CreateDatasource(ctx context.Context, payload any) (*GrafanaDataSourceResponse, error) {
	res := GrafanaDataSourceResponse{}
	err := c.Request(ctx, httpclient.POST, "/api/datasources", payload, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// PUT /api/datasources/uid/:uid
func (c *httpClient) UpdateDatasource(ctx context.Context, uid string, payload any) (*GrafanaDataSourceResponse, error) {
	res := GrafanaDataSourceResponse{}
	err := c.Request(ctx, httpclient.PUT, "/api/datasources/uid/"+uid, payload, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GET /api/datasources/uid/:uid
func (c *httpClient) GetDatasource(ctx context.Context, uid string) (*GrafanaDataSource, error) {
	var res GrafanaDataSource
	err := c.Request(ctx, httpclient.GET, "/api/datasources/uid/"+uid, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GET /api/datasources
func (c *httpClient) GetAllDatasources(ctx context.Context) ([]*GrafanaDataSource, error) {
	var res []*GrafanaDataSource
	err := c.Request(ctx, httpclient.GET, "/api/datasources", nil, &res, true)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// --- Dashboards ---

// DELETE /api/dashboards/uid/:uid
func (c *httpClient) DeleteDashboard(ctx context.Context, uid string) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	err := c.Request(ctx, httpclient.DELETE, "/api/dashboards/uid/"+uid, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// DELETE /api/dashboards/uid/:uid
func (c *httpClient) DeleteDashboardInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	err := c.RequestWithOrgID(ctx, httpclient.DELETE, "/api/dashboards/uid/"+uid, orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// POST /api/dashboards/db
// Creates a new dashboard or updates an existing dashboard.
func (c *httpClient) CreateUpdateDashboards(ctx context.Context, payload any) (*GrafanaDashboardResponse, error) {
	var res GrafanaDashboardResponse
	err := c.Request(ctx, httpclient.POST, "/api/dashboards/db", payload, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// POST /api/dashboards/db
// Creates or updates a dashboard in the specified org.
func (c *httpClient) CreateUpdateDashboardInOrg(ctx context.Context, orgID int64, payload *GrafanaDashboardRequest) (*GrafanaDashboardResponse, error) {
	var res GrafanaDashboardResponse

	headers := map[string]string{
		"X-Grafana-Org-Id": strconv.FormatInt(orgID, 10),
	}

	err := c.RequestWithHeaders(ctx, httpclient.POST, "/api/dashboards/db", payload, &res, true, headers)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GET /api/dashboards/uid/:uid
func (c *httpClient) GetDashboard(ctx context.Context, uid string) (*GrafanaDashboard, error) {
	var res GrafanaDashboard
	err := c.Request(ctx, httpclient.GET, "/api/dashboards/uid/"+uid, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GET /api/dashboards/uid/:uid
func (c *httpClient) GetDashboardInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDashboard, error) {
	var res GrafanaDashboard
	err := c.RequestWithOrgID(ctx, httpclient.GET, "/api/dashboards/uid/"+uid, orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GetDashboardFullInOrg returns the full-fidelity dashboard payload (raw JSON
// for the dashboard body). Use this when you need to preserve panels /
// templating / queries — e.g., to mirror a manually-created dashboard into
// another org without losing fields the typed struct doesn't model.
func (c *httpClient) GetDashboardFullInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDashboardFull, error) {
	var res GrafanaDashboardFull
	err := c.RequestWithOrgID(ctx, httpclient.GET, "/api/dashboards/uid/"+uid, orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GET /api/search/?type=dash-db&query=...
func (c *httpClient) GetAllDashboardsInOrg(ctx context.Context, orgID int64, query string) ([]*GrafanaSearchResult, error) {
	params := NewGrafanaSearchParams().
		WithType(GrafanaSearchTypeDashboard).
		WithQuery(query)
	return c.SearchInOrg(ctx, orgID, params)
}

// --- Dashboard Permissions ---

func (c *httpClient) GetDashboardPermissionsInOrg(
	ctx context.Context,
	orgID int64,
	uid string,
) ([]GrafanaPermissions, error) {
	var res []GrafanaPermissions

	path := "/api/dashboards/uid/" + uid + "/permissions"
	err := c.RequestWithOrgID(ctx, httpclient.GET, path, orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}

	return res, nil
}

func (c *httpClient) UpdateDashboardPermissionsInOrg(
	ctx context.Context,
	orgID int64,
	uid string,
	payload any,
) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	path := "/api/dashboards/uid/" + uid + "/permissions"
	err := c.RequestWithOrgID(ctx, httpclient.POST, path, orgID, payload, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// --- Folders ---

// DELETE /api/folders/:uid
func (c *httpClient) DeleteFolder(ctx context.Context, uid string) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	err := c.Request(ctx, httpclient.DELETE, "/api/folders/"+uid, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *httpClient) DeleteFolderInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	err := c.RequestWithOrgID(ctx, httpclient.DELETE, "/api/folders/"+uid, orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// POST /api/folders
// Creates a new folder.
func (c *httpClient) CreateFolderInOrg(ctx context.Context, orgID int64, payload any) (*GrafanaFolder, error) {
	var res GrafanaFolder
	err := c.RequestWithOrgID(ctx, httpclient.POST, "/api/folders", orgID, payload, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// PUT /api/folders/:uid
// Updates an existing folder.
func (c *httpClient) UpdateFolder(ctx context.Context, uid string, payload any) (*GrafanaFolder, error) {
	var res GrafanaFolder
	err := c.Request(ctx, httpclient.PUT, "/api/folders/"+uid, payload, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// PUT /api/folders/:uid (org-scoped)
// Updates an existing folder in the specified org.
func (c *httpClient) UpdateFolderInOrg(ctx context.Context, orgID int64, uid string, payload any) (*GrafanaFolder, error) {
	var res GrafanaFolder
	err := c.RequestWithOrgID(ctx, httpclient.PUT, "/api/folders/"+uid, orgID, payload, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GET /api/folders/:uid
func (c *httpClient) GetFolderInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaFolder, error) {
	var res GrafanaFolder
	err := c.RequestWithOrgID(ctx, httpclient.GET, "/api/folders/"+uid, orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// GET /api/folders
func (c *httpClient) GetAllFolders(ctx context.Context) ([]*GrafanaFolderReference, error) {
	var res []*GrafanaFolderReference
	err := c.Request(ctx, httpclient.GET, "/api/folders", nil, &res, true)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// --- Folder Permissions ---

// GET /api/folders/:uid/permissions
func (c *httpClient) GetFolderPermissions(ctx context.Context, uid string) (*GrafanaPermissions, error) {
	var res GrafanaPermissions
	err := c.Request(ctx, httpclient.GET, "/api/folders/"+uid+"/permissions", nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// POST /api/folders/:uid/permissions
func (c *httpClient) UpdateFolderPermissions(ctx context.Context, uid string, payload any) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	err := c.Request(ctx, httpclient.POST, "/api/folders/"+uid+"/permissions", payload, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// POST /api/folders/:uid/permissions
// Updates permissions for a folder in a specific org.
func (c *httpClient) UpdateFolderPermissionsInOrg(ctx context.Context, orgID int64, uid string, payload any) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse

	headers := map[string]string{"X-Grafana-Org-Id": strconv.FormatInt(orgID, 10)}

	err := c.RequestWithHeaders(ctx, httpclient.POST, "/api/folders/"+uid+"/permissions", payload, &res, true, headers)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// --- Search ---

// GET /api/search/
func (c *httpClient) Search(ctx context.Context, params *GrafanaSearchParams) ([]*GrafanaSearchResult, error) {
	var res []*GrafanaSearchResult
	err := c.Request(ctx, httpclient.GET, "/api/search/?"+params.ToQueryString(), nil, &res, true)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// GET /api/search/
func (c *httpClient) SearchInOrg(ctx context.Context, orgID int64, params *GrafanaSearchParams) ([]*GrafanaSearchResult, error) {
	var res []*GrafanaSearchResult
	err := c.RequestWithOrgID(ctx, httpclient.GET, "/api/search/?"+params.ToQueryString(), orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// --- Per Org ---

// Retrieves all datasources belonging to a specific Grafana organization.
// It behaves like GetAllDatasources but adds the X-Grafana-Org-Id header.
func (c *httpClient) GetAllDatasourcesInOrg(ctx context.Context, orgID int64) ([]*GrafanaDataSource, error) {
	var res []*GrafanaDataSource

	err := c.RequestWithOrgID(ctx, httpclient.GET, "/api/datasources", orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return res, nil
}

// DELETE /api/datasources/uid/:uid (org-scoped)
func (c *httpClient) DeleteDatasourceInOrg(ctx context.Context, orgID int64, uid string) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	err := c.RequestWithOrgID(ctx, httpclient.DELETE, "/api/datasources/uid/"+uid, orgID, nil, &res, true)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *httpClient) UpsertDatasourceInOrg(ctx context.Context, orgID int64, uid string, payload any) (*GrafanaDataSourceResponse, error) {
	pathUID := "/api/datasources/uid/" + url.PathEscape(uid)

	// 1) Probe existence via GET
	var probe GrafanaDataSource
	getErr := c.RequestWithOrgID(ctx, httpclient.GET, pathUID, orgID, nil, &probe, true)
	if getErr != nil {
		if IsNotFoundErr(getErr) {
			return c.createOrResolveConflict(ctx, orgID, payload)
		}
		return nil, getErr
	}

	// 2) Exists → update
	var res GrafanaDataSourceResponse
	if err := c.RequestWithOrgID(ctx, httpclient.PUT, pathUID, orgID, payload, &res, true); err != nil {
		return nil, err
	}
	return &res, nil
}

// createOrResolveConflict attempts POST; on 409 (name conflict) it finds the
// conflicting datasource, deletes it, and retries the POST.
func (c *httpClient) createOrResolveConflict(ctx context.Context, orgID int64, payload any) (*GrafanaDataSourceResponse, error) {
	var res GrafanaDataSourceResponse
	if err := c.RequestWithOrgID(ctx, httpclient.POST, "/api/datasources", orgID, payload, &res, true); err != nil {
		if !IsConflictErr(err) {
			return nil, err
		}
		return c.resolveConflictByName(ctx, orgID, payload)
	}
	return &res, nil
}

// resolveConflictByName finds a datasource with a matching Name in the org,
// deletes it, and retries POST with the correct payload (including new UID).
// Grafana does not allow changing a datasource UID via PUT, so delete+create
// is the only way to fix a stale UID.
func (c *httpClient) resolveConflictByName(ctx context.Context, orgID int64, payload any) (*GrafanaDataSourceResponse, error) {
	ds, ok := payload.(*GrafanaDataSource)
	if !ok || ds.Name == "" {
		return nil, fmt.Errorf("409 conflict but cannot extract datasource name from payload")
	}
	all, err := c.GetAllDatasourcesInOrg(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("409 conflict, failed to list datasources: %w", err)
	}
	for _, existing := range all {
		if existing != nil && existing.Name == ds.Name {
			if _, err := c.DeleteDatasourceInOrg(ctx, orgID, existing.UID); err != nil {
				return nil, fmt.Errorf("409 conflict, failed to delete stale datasource %q: %w", existing.UID, err)
			}
			var res GrafanaDataSourceResponse
			if err := c.RequestWithOrgID(ctx, httpclient.POST, "/api/datasources", orgID, payload, &res, true); err != nil {
				return nil, err
			}
			return &res, nil
		}
	}
	return nil, fmt.Errorf("409 conflict but no datasource with name %q found in org %d", ds.Name, orgID)
}

// IsNotFoundErr returns true if err represents HTTP 404.
// Works with multiple possible error shapes to avoid brittle matching.
func IsNotFoundErr(err error) bool {
	return IsHTTPStatus(err, 404)
}

// IsConflictErr returns true if err represents HTTP 409.
func IsConflictErr(err error) bool {
	return IsHTTPStatus(err, 409)
}

// IsHTTPStatus reports whether err wraps a response with the given status code.
// Uses errors.As against the StatusCode() interface — no substring matching,
// so JSON bodies / wrapped messages containing literal "status 409" can't
// produce a false positive.
func IsHTTPStatus(err error, code int) bool {
	type statusCoder interface{ StatusCode() int }
	var sc statusCoder
	return errors.As(err, &sc) && sc.StatusCode() == code
}

// --- Users (admin scope) ---

// GetAllUsers walks /api/users pages until a short page is returned. Without
// pagination, Grafana's default page (1000) silently truncates large instances
// and any user beyond it never gets an aggregated-view org.
func (c *httpClient) GetAllUsers(ctx context.Context) ([]*GrafanaUser, error) {
	const perPage = 1000
	var out []*GrafanaUser
	seen := make(map[int64]struct{})
	for page := 1; ; page++ {
		var batch []*GrafanaUser
		path := fmt.Sprintf("/api/users?perpage=%d&page=%d", perPage, page)
		if err := c.Request(ctx, httpclient.GET, path, nil, &batch, true); err != nil {
			return nil, err
		}
		added := 0
		for _, u := range batch {
			if u == nil {
				continue
			}
			if _, dup := seen[u.ID]; dup {
				continue
			}
			seen[u.ID] = struct{}{}
			out = append(out, u)
			added++
		}
		if len(batch) < perPage {
			return out, nil // short page → last page
		}
		if added == 0 {
			// Full page, nothing new → the server ignored `page` and repeated
			// results. Stop rather than loop forever (see GetAllOrganizations).
			logf.FromContext(ctx).WithName("GetAllUsers").Info(
				"WARNING: /api/users returned a full page with no new users; server may not honor page pagination — user list truncated",
				"perPage", perPage)
			return out, nil
		}
	}
}

func (c *httpClient) GetUserOrgs(ctx context.Context, userID int64) ([]*GrafanaUserOrgMembership, error) {
	var res []*GrafanaUserOrgMembership
	path := fmt.Sprintf("/api/users/%d/orgs", userID)
	if err := c.Request(ctx, httpclient.GET, path, nil, &res, true); err != nil {
		return nil, err
	}
	return res, nil
}

// AddUserToOrg returns 409 when the user is already a member; callers
// typically follow up with UpdateUserRoleInOrg.
func (c *httpClient) AddUserToOrg(ctx context.Context, orgID int64, loginOrEmail, role string) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	payload := map[string]string{"loginOrEmail": loginOrEmail, "role": role}
	path := fmt.Sprintf("/api/orgs/%d/users", orgID)
	if err := c.Request(ctx, httpclient.POST, path, payload, &res, true); err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *httpClient) UpdateUserRoleInOrg(ctx context.Context, orgID, userID int64, role string) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	payload := map[string]string{"role": role}
	path := fmt.Sprintf("/api/orgs/%d/users/%d", orgID, userID)
	if err := c.Request(ctx, httpclient.PATCH, path, payload, &res, true); err != nil {
		return nil, err
	}
	return &res, nil
}

// SetUserUsingOrg sets the user's default org. Next session lands there.
func (c *httpClient) SetUserUsingOrg(ctx context.Context, userID, orgID int64) (*GrafanaDefaultResponse, error) {
	var res GrafanaDefaultResponse
	path := fmt.Sprintf("/api/users/%d/using/%d", userID, orgID)
	if err := c.Request(ctx, httpclient.POST, path, nil, &res, true); err != nil {
		return nil, err
	}
	return &res, nil
}
