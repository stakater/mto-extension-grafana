package utils

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"

	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
)

// notFoundErr builds a TYPED 404 (like the real client's httpclient.HTTPError)
// so callers' api.IsNotFoundErr / errors.As(StatusCode()) checks work against the
// mock. Its Error() text is identical to the raw fmt.Errorf strings these mocks
// used to return, so substring-asserting tests are unaffected.
func notFoundErr(method, path string) error {
	return &httpclient.HTTPError{Method: method, Path: path, Status: 404}
}

// CallRecord tracks a single method invocation on the mock client.
type CallRecord struct {
	Method string
	OrgID  int64
	Args   []any
}

// FullMockGrafanaClient is an org-isolated mock of api.Client.
// It stores state per-org and supports per-method error injection.
type FullMockGrafanaClient struct {
	httpclient.Client

	mu sync.Mutex

	// Per-org state
	DatasourcesByOrg map[int64][]*api.GrafanaDataSource
	DashboardsByOrg  map[int64]*api.GrafanaDashboard
	FoldersByOrg     map[int64][]*api.GrafanaFolder
	SearchByOrg      map[int64][]*api.GrafanaSearchResult

	// Global state
	Organizations []*api.GrafanaOrganization
	SsoSettings   map[string]*api.GrafanaSsoSettings
	Healthy       bool

	// Call tracking
	CallLog   []CallRecord
	CallCount map[string]int

	// Error injection: method name -> error
	Errors map[string]error
	// Error injection: method name -> orgID -> error
	ErrorsByOrg map[string]map[int64]error

	// Custom response overrides
	CreateOrgResponse *api.GrafanaOrganizationResponse
	UpsertDSResponse  *api.GrafanaDataSourceResponse
	CreateDashResp    *api.GrafanaDashboardResponse
}

// NewFullMockGrafanaClient creates a new full mock with sensible defaults.
func NewFullMockGrafanaClient() *FullMockGrafanaClient {
	return &FullMockGrafanaClient{
		Client:           httpclient.NewHTTPClient("http://localhost:0", "", ""),
		DatasourcesByOrg: make(map[int64][]*api.GrafanaDataSource),
		DashboardsByOrg:  make(map[int64]*api.GrafanaDashboard),
		FoldersByOrg:     make(map[int64][]*api.GrafanaFolder),
		SearchByOrg:      make(map[int64][]*api.GrafanaSearchResult),
		Organizations:    []*api.GrafanaOrganization{},
		SsoSettings:      make(map[string]*api.GrafanaSsoSettings),
		Healthy:          true,
		CallLog:          []CallRecord{},
		CallCount:        make(map[string]int),
		Errors:           make(map[string]error),
		ErrorsByOrg:      make(map[string]map[int64]error),
	}
}

func (m *FullMockGrafanaClient) record(method string, orgID int64, args ...any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.CallCount[method]++
	m.CallLog = append(m.CallLog, CallRecord{Method: method, OrgID: orgID, Args: args})
}

func (m *FullMockGrafanaClient) getError(method string, orgID int64) error {
	if byOrg, ok := m.ErrorsByOrg[method]; ok {
		if err, ok := byOrg[orgID]; ok {
			return err
		}
	}
	if err, ok := m.Errors[method]; ok {
		return err
	}
	return nil
}

// SetError sets a global error for a method.
func (m *FullMockGrafanaClient) SetError(method string, err error) {
	m.Errors[method] = err
}

// SetOrgError sets an error for a method+org combination.
func (m *FullMockGrafanaClient) SetOrgError(method string, orgID int64, err error) {
	if m.ErrorsByOrg[method] == nil {
		m.ErrorsByOrg[method] = make(map[int64]error)
	}
	m.ErrorsByOrg[method][orgID] = err
}

// Reset clears all state.
func (m *FullMockGrafanaClient) Reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.DatasourcesByOrg = make(map[int64][]*api.GrafanaDataSource)
	m.DashboardsByOrg = make(map[int64]*api.GrafanaDashboard)
	m.FoldersByOrg = make(map[int64][]*api.GrafanaFolder)
	m.SearchByOrg = make(map[int64][]*api.GrafanaSearchResult)
	m.Organizations = []*api.GrafanaOrganization{}
	m.SsoSettings = make(map[string]*api.GrafanaSsoSettings)
	m.Healthy = true
	m.CallLog = []CallRecord{}
	m.CallCount = make(map[string]int)
	m.Errors = make(map[string]error)
	m.ErrorsByOrg = make(map[string]map[int64]error)
	m.CreateOrgResponse = nil
	m.UpsertDSResponse = nil
	m.CreateDashResp = nil
}

// GetCallCount returns the number of times a method was called.
func (m *FullMockGrafanaClient) GetCallCount(method string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.CallCount[method]
}

// --- Health ---

func (m *FullMockGrafanaClient) GetHealth(_ context.Context) (*api.GrafanaHealth, error) {
	m.record("GetHealth", 0)
	if err := m.getError("GetHealth", 0); err != nil {
		return nil, err
	}
	if !m.Healthy {
		return nil, fmt.Errorf("grafana health check failed")
	}
	return &api.GrafanaHealth{Database: "ok", Version: "mock"}, nil
}

// --- Organizations ---

func (m *FullMockGrafanaClient) GetAllOrganizations(_ context.Context) ([]*api.GrafanaOrganization, error) {
	m.record("GetAllOrganizations", 0)
	if err := m.getError("GetAllOrganizations", 0); err != nil {
		return nil, err
	}
	return m.Organizations, nil
}

func (m *FullMockGrafanaClient) CreateOrganization(_ context.Context, payload any) (*api.GrafanaOrganizationResponse, error) {
	m.record("CreateOrganization", 0, payload)
	if err := m.getError("CreateOrganization", 0); err != nil {
		return nil, err
	}
	if m.CreateOrgResponse != nil {
		return m.CreateOrgResponse, nil
	}
	m.mu.Lock()
	newID := len(m.Organizations) + 1
	// Track the new org so subsequent calls get incrementing IDs
	name := ""
	if p, ok := payload.(map[string]any); ok {
		if n, ok := p["name"].(string); ok {
			name = n
		}
	}
	m.Organizations = append(m.Organizations, &api.GrafanaOrganization{Id: newID, Name: name})
	m.mu.Unlock()
	return &api.GrafanaOrganizationResponse{
		OrgId:   json.Number(fmt.Sprintf("%d", newID)),
		Message: "Organization created",
	}, nil
}

func (m *FullMockGrafanaClient) DeleteOrganization(_ context.Context, orgID int64) (*api.GrafanaDefaultResponse, error) {
	m.record("DeleteOrganization", orgID)
	if err := m.getError("DeleteOrganization", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Organization deleted"}, nil
}

func (m *FullMockGrafanaClient) UpdateOrganization(_ context.Context, orgId int, payload any) (*api.GrafanaDefaultResponse, error) {
	m.record("UpdateOrganization", int64(orgId), payload)
	if err := m.getError("UpdateOrganization", int64(orgId)); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Organization updated"}, nil
}

func (m *FullMockGrafanaClient) GetOrganization(_ context.Context, orgId int) (*api.GrafanaOrganization, error) {
	m.record("GetOrganization", int64(orgId))
	if err := m.getError("GetOrganization", int64(orgId)); err != nil {
		return nil, err
	}
	for _, org := range m.Organizations {
		if org != nil && org.Id == orgId {
			return org, nil
		}
	}
	return nil, notFoundErr("GET", fmt.Sprintf("/api/orgs/%d", orgId))
}

// --- SSO Settings ---

func (m *FullMockGrafanaClient) UpdateSsoSettings(_ context.Context, provider string, payload any) error {
	m.record("UpdateSsoSettings", 0, provider, payload)
	if err := m.getError("UpdateSsoSettings", 0); err != nil {
		return err
	}
	return nil
}

func (m *FullMockGrafanaClient) GetSsoSettings(_ context.Context, provider string) (*api.GrafanaSsoSettings, error) {
	m.record("GetSsoSettings", 0, provider)
	if err := m.getError("GetSsoSettings", 0); err != nil {
		return nil, err
	}
	if sso, ok := m.SsoSettings[provider]; ok {
		return sso, nil
	}
	return &api.GrafanaSsoSettings{Settings: make(map[string]any)}, nil
}

func (m *FullMockGrafanaClient) ListSsoSettings(_ context.Context) ([]*api.GrafanaSsoSettings, error) {
	m.record("ListSsoSettings", 0)
	if err := m.getError("ListSsoSettings", 0); err != nil {
		return nil, err
	}
	result := make([]*api.GrafanaSsoSettings, 0, len(m.SsoSettings))
	for _, sso := range m.SsoSettings {
		result = append(result, sso)
	}
	return result, nil
}

// --- Admin ---

func (m *FullMockGrafanaClient) GetAdminStats(_ context.Context) (*api.GrafanaAdminStats, error) {
	m.record("GetAdminStats", 0)
	if err := m.getError("GetAdminStats", 0); err != nil {
		return nil, err
	}
	return &api.GrafanaAdminStats{}, nil
}

// --- Datasources ---

func (m *FullMockGrafanaClient) DeleteDatasource(_ context.Context, uid string) (*api.GrafanaDefaultResponse, error) {
	m.record("DeleteDatasource", 0, uid)
	if err := m.getError("DeleteDatasource", 0); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Datasource deleted"}, nil
}

func (m *FullMockGrafanaClient) CreateDatasource(_ context.Context, payload any) (*api.GrafanaDataSourceResponse, error) {
	m.record("CreateDatasource", 0, payload)
	if err := m.getError("CreateDatasource", 0); err != nil {
		return nil, err
	}
	return &api.GrafanaDataSourceResponse{Message: "Datasource created"}, nil
}

func (m *FullMockGrafanaClient) UpdateDatasource(_ context.Context, uid string, payload any) (*api.GrafanaDataSourceResponse, error) {
	m.record("UpdateDatasource", 0, uid, payload)
	if err := m.getError("UpdateDatasource", 0); err != nil {
		return nil, err
	}
	return &api.GrafanaDataSourceResponse{Message: "Datasource updated"}, nil
}

func (m *FullMockGrafanaClient) GetDatasource(_ context.Context, uid string) (*api.GrafanaDataSource, error) {
	m.record("GetDatasource", 0, uid)
	if err := m.getError("GetDatasource", 0); err != nil {
		return nil, err
	}
	return nil, notFoundErr("GET", "/api/datasources/uid/"+uid)
}

func (m *FullMockGrafanaClient) GetAllDatasources(_ context.Context) ([]*api.GrafanaDataSource, error) {
	m.record("GetAllDatasources", 0)
	if err := m.getError("GetAllDatasources", 0); err != nil {
		return nil, err
	}
	return []*api.GrafanaDataSource{}, nil
}

func (m *FullMockGrafanaClient) GetAllDatasourcesInOrg(_ context.Context, orgID int64) ([]*api.GrafanaDataSource, error) {
	m.record("GetAllDatasourcesInOrg", orgID)
	if err := m.getError("GetAllDatasourcesInOrg", orgID); err != nil {
		return nil, err
	}
	return m.DatasourcesByOrg[orgID], nil
}

func (m *FullMockGrafanaClient) DeleteDatasourceInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.record("DeleteDatasourceInOrg", orgID, uid)
	if err := m.getError("DeleteDatasourceInOrg", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Datasource deleted"}, nil
}

func (m *FullMockGrafanaClient) UpsertDatasourceInOrg(_ context.Context, orgID int64, uid string, payload any) (*api.GrafanaDataSourceResponse, error) {
	m.record("UpsertDatasourceInOrg", orgID, uid, payload)
	if err := m.getError("UpsertDatasourceInOrg", orgID); err != nil {
		return nil, err
	}
	if m.UpsertDSResponse != nil {
		return m.UpsertDSResponse, nil
	}
	return &api.GrafanaDataSourceResponse{Message: "Datasource upserted"}, nil
}

// --- Dashboards ---

func (m *FullMockGrafanaClient) DeleteDashboard(_ context.Context, uid string) (*api.GrafanaDefaultResponse, error) {
	m.record("DeleteDashboard", 0, uid)
	if err := m.getError("DeleteDashboard", 0); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Dashboard deleted"}, nil
}

func (m *FullMockGrafanaClient) DeleteDashboardInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.record("DeleteDashboardInOrg", orgID, uid)
	if err := m.getError("DeleteDashboardInOrg", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Dashboard deleted"}, nil
}

func (m *FullMockGrafanaClient) CreateUpdateDashboards(_ context.Context, payload any) (*api.GrafanaDashboardResponse, error) {
	m.record("CreateUpdateDashboards", 0, payload)
	if err := m.getError("CreateUpdateDashboards", 0); err != nil {
		return nil, err
	}
	return &api.GrafanaDashboardResponse{Status: "success"}, nil
}

func (m *FullMockGrafanaClient) CreateUpdateDashboardInOrg(_ context.Context, orgID int64, payload *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	m.record("CreateUpdateDashboardInOrg", orgID, payload)
	if err := m.getError("CreateUpdateDashboardInOrg", orgID); err != nil {
		return nil, err
	}
	if m.CreateDashResp != nil {
		return m.CreateDashResp, nil
	}
	return &api.GrafanaDashboardResponse{Status: "success"}, nil
}

func (m *FullMockGrafanaClient) GetDashboard(_ context.Context, uid string) (*api.GrafanaDashboard, error) {
	m.record("GetDashboard", 0, uid)
	if err := m.getError("GetDashboard", 0); err != nil {
		return nil, err
	}
	return nil, notFoundErr("GET", "/api/dashboards/uid/"+uid)
}

func (m *FullMockGrafanaClient) GetDashboardInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDashboard, error) {
	m.record("GetDashboardInOrg", orgID, uid)
	if err := m.getError("GetDashboardInOrg", orgID); err != nil {
		return nil, err
	}
	if dash, ok := m.DashboardsByOrg[orgID]; ok {
		return dash, nil
	}
	return nil, notFoundErr("GET", "/api/dashboards/uid/"+uid)
}

func (m *FullMockGrafanaClient) GetDashboardFullInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDashboardFull, error) {
	m.record("GetDashboardFullInOrg", orgID, uid)
	if err := m.getError("GetDashboardFullInOrg", orgID); err != nil {
		return nil, err
	}
	// Tests that need a real payload should preload it via a custom mock —
	// the default returns 404 since no Grafana exists behind this mock.
	return nil, notFoundErr("GET", "/api/dashboards/uid/"+uid)
}

func (m *FullMockGrafanaClient) GetAllDashboardsInOrg(_ context.Context, orgID int64, query string) ([]*api.GrafanaSearchResult, error) {
	m.record("GetAllDashboardsInOrg", orgID, query)
	if err := m.getError("GetAllDashboardsInOrg", orgID); err != nil {
		return nil, err
	}
	return m.SearchByOrg[orgID], nil
}

// --- Folder Permissions ---

func (m *FullMockGrafanaClient) UpdateFolderPermissionsInOrg(_ context.Context, orgID int64, uid string, payload any) (*api.GrafanaDefaultResponse, error) {
	m.record("UpdateFolderPermissionsInOrg", orgID, uid, payload)
	if err := m.getError("UpdateFolderPermissionsInOrg", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Permissions updated"}, nil
}

// --- Search ---

func (m *FullMockGrafanaClient) Search(_ context.Context, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	m.record("Search", 0, params)
	if err := m.getError("Search", 0); err != nil {
		return nil, err
	}
	return []*api.GrafanaSearchResult{}, nil
}

func (m *FullMockGrafanaClient) SearchInOrg(_ context.Context, orgID int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	m.record("SearchInOrg", orgID, params)
	if err := m.getError("SearchInOrg", orgID); err != nil {
		return nil, err
	}
	return m.SearchByOrg[orgID], nil
}

// --- Dashboard Permissions ---

func (m *FullMockGrafanaClient) GetDashboardPermissionsInOrg(_ context.Context, orgID int64, uid string) ([]api.GrafanaPermissions, error) {
	m.record("GetDashboardPermissionsInOrg", orgID, uid)
	if err := m.getError("GetDashboardPermissionsInOrg", orgID); err != nil {
		return nil, err
	}
	return []api.GrafanaPermissions{}, nil
}

func (m *FullMockGrafanaClient) UpdateDashboardPermissionsInOrg(_ context.Context, orgID int64, uid string, payload any) (*api.GrafanaDefaultResponse, error) {
	m.record("UpdateDashboardPermissionsInOrg", orgID, uid, payload)
	if err := m.getError("UpdateDashboardPermissionsInOrg", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Permissions updated"}, nil
}

// --- Folders ---

func (m *FullMockGrafanaClient) DeleteFolder(_ context.Context, uid string) (*api.GrafanaDefaultResponse, error) {
	m.record("DeleteFolder", 0, uid)
	if err := m.getError("DeleteFolder", 0); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Folder deleted"}, nil
}

func (m *FullMockGrafanaClient) DeleteFolderInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.record("DeleteFolderInOrg", orgID, uid)
	if err := m.getError("DeleteFolderInOrg", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{Message: "Folder deleted"}, nil
}

func (m *FullMockGrafanaClient) CreateFolderInOrg(_ context.Context, orgID int64, payload any) (*api.GrafanaFolder, error) {
	m.record("CreateFolderInOrg", orgID, payload)
	if err := m.getError("CreateFolderInOrg", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaFolder{UID: "created-folder", Title: "Created"}, nil
}

func (m *FullMockGrafanaClient) UpdateFolder(_ context.Context, uid string, payload any) (*api.GrafanaFolder, error) {
	m.record("UpdateFolder", 0, uid, payload)
	if err := m.getError("UpdateFolder", 0); err != nil {
		return nil, err
	}
	return &api.GrafanaFolder{UID: uid, Title: "Updated"}, nil
}

func (m *FullMockGrafanaClient) UpdateFolderInOrg(_ context.Context, orgID int64, uid string, payload any) (*api.GrafanaFolder, error) {
	m.record("UpdateFolderInOrg", orgID, uid, payload)
	if err := m.getError("UpdateFolderInOrg", orgID); err != nil {
		return nil, err
	}
	for _, f := range m.FoldersByOrg[orgID] {
		if f != nil && f.UID == uid {
			if p, ok := payload.(map[string]any); ok {
				if title, ok := p["title"].(string); ok {
					f.Title = title
				}
			}
			return f, nil
		}
	}
	return nil, notFoundErr("PUT", "/api/folders/"+uid)
}

func (m *FullMockGrafanaClient) GetFolderInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaFolder, error) {
	m.record("GetFolderInOrg", orgID, uid)
	if err := m.getError("GetFolderInOrg", orgID); err != nil {
		return nil, err
	}
	for _, f := range m.FoldersByOrg[orgID] {
		if f != nil && f.UID == uid {
			return f, nil
		}
	}
	return nil, notFoundErr("GET", "/api/folders/"+uid)
}

func (m *FullMockGrafanaClient) GetAllFolders(_ context.Context) ([]*api.GrafanaFolderReference, error) {
	m.record("GetAllFolders", 0)
	if err := m.getError("GetAllFolders", 0); err != nil {
		return nil, err
	}
	return []*api.GrafanaFolderReference{}, nil
}

// --- Users (admin scope) ---

func (m *FullMockGrafanaClient) GetAllUsers(_ context.Context) ([]*api.GrafanaUser, error) {
	m.record("GetAllUsers", 0)
	if err := m.getError("GetAllUsers", 0); err != nil {
		return nil, err
	}
	return []*api.GrafanaUser{}, nil
}

func (m *FullMockGrafanaClient) GetUserOrgs(_ context.Context, userID int64) ([]*api.GrafanaUserOrgMembership, error) {
	m.record("GetUserOrgs", userID)
	if err := m.getError("GetUserOrgs", userID); err != nil {
		return nil, err
	}
	return []*api.GrafanaUserOrgMembership{}, nil
}

func (m *FullMockGrafanaClient) AddUserToOrg(_ context.Context, orgID int64, _, _ string) (*api.GrafanaDefaultResponse, error) {
	m.record("AddUserToOrg", orgID)
	if err := m.getError("AddUserToOrg", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{}, nil
}

func (m *FullMockGrafanaClient) UpdateUserRoleInOrg(_ context.Context, orgID, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	m.record("UpdateUserRoleInOrg", orgID)
	if err := m.getError("UpdateUserRoleInOrg", orgID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{}, nil
}

func (m *FullMockGrafanaClient) SetUserUsingOrg(_ context.Context, userID, orgID int64) (*api.GrafanaDefaultResponse, error) {
	m.record("SetUserUsingOrg", orgID)
	if err := m.getError("SetUserUsingOrg", userID); err != nil {
		return nil, err
	}
	return &api.GrafanaDefaultResponse{}, nil
}

// Compile-time check that FullMockGrafanaClient implements api.Client.
var _ api.Client = (*FullMockGrafanaClient)(nil)
