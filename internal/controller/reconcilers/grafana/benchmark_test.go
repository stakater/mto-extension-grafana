package grafana

import (
	"context"
	"fmt"
	"strings"
	"testing"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
)

// ---------------------------------------------------------------------------
// benchMockClient -- minimal mock implementing api.Client for benchmarks.
// Only SearchInOrg and DeleteDashboardInOrg have real logic; everything else
// returns a sensible zero value.
// ---------------------------------------------------------------------------

type benchMockClient struct {
	httpclient.Client

	// dashboardsByOrg holds the search results keyed by orgID.
	dashboardsByOrg map[int64][]*api.GrafanaSearchResult
	deleteCount     int
}

func (m *benchMockClient) SearchInOrg(_ context.Context, orgID int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	all := m.dashboardsByOrg[orgID]
	if all == nil {
		return nil, nil
	}

	// Extract page and limit from params to simulate pagination.
	pMap := params.ToMap()
	page := 1
	limit := 1000
	if v, ok := pMap["page"]; ok {
		_, _ = fmt.Sscanf(v, "%d", &page)
	}
	if v, ok := pMap["limit"]; ok {
		_, _ = fmt.Sscanf(v, "%d", &limit)
	}

	start := (page - 1) * limit
	if start >= len(all) {
		return nil, nil
	}
	end := start + limit
	if end > len(all) {
		end = len(all)
	}
	return all[start:end], nil
}

func (m *benchMockClient) DeleteDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	m.deleteCount++
	return &api.GrafanaDefaultResponse{Message: "deleted"}, nil
}

// --- Stubs for the rest of the api.Client interface ---

func (m *benchMockClient) GetHealth(_ context.Context) (*api.GrafanaHealth, error) {
	return &api.GrafanaHealth{}, nil
}
func (m *benchMockClient) DeleteOrganization(_ context.Context, _ int64) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) CreateOrganization(_ context.Context, _ any) (*api.GrafanaOrganizationResponse, error) {
	return &api.GrafanaOrganizationResponse{}, nil
}
func (m *benchMockClient) UpdateOrganization(_ context.Context, _ int, _ any) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) GetOrganization(_ context.Context, _ int) (*api.GrafanaOrganization, error) {
	return &api.GrafanaOrganization{}, nil
}
func (m *benchMockClient) GetAllOrganizations(_ context.Context) ([]*api.GrafanaOrganization, error) {
	return nil, nil
}
func (m *benchMockClient) UpdateSsoSettings(_ context.Context, _ string, _ any) error {
	return nil
}
func (m *benchMockClient) GetSsoSettings(_ context.Context, _ string) (*api.GrafanaSsoSettings, error) {
	return &api.GrafanaSsoSettings{}, nil
}
func (m *benchMockClient) ListSsoSettings(_ context.Context) ([]*api.GrafanaSsoSettings, error) {
	return nil, nil
}
func (m *benchMockClient) GetAdminStats(_ context.Context) (*api.GrafanaAdminStats, error) {
	return &api.GrafanaAdminStats{}, nil
}
func (m *benchMockClient) DeleteDatasource(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) CreateDatasource(_ context.Context, _ any) (*api.GrafanaDataSourceResponse, error) {
	return &api.GrafanaDataSourceResponse{}, nil
}
func (m *benchMockClient) UpdateDatasource(_ context.Context, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return &api.GrafanaDataSourceResponse{}, nil
}
func (m *benchMockClient) GetDatasource(_ context.Context, _ string) (*api.GrafanaDataSource, error) {
	return nil, fmt.Errorf("status 404")
}
func (m *benchMockClient) GetAllDatasources(_ context.Context) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *benchMockClient) GetAllDatasourcesInOrg(_ context.Context, _ int64) ([]*api.GrafanaDataSource, error) {
	return nil, nil
}
func (m *benchMockClient) DeleteDatasourceInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) UpsertDatasourceInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDataSourceResponse, error) {
	return &api.GrafanaDataSourceResponse{}, nil
}
func (m *benchMockClient) DeleteDashboard(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) CreateUpdateDashboards(_ context.Context, _ any) (*api.GrafanaDashboardResponse, error) {
	return &api.GrafanaDashboardResponse{}, nil
}
func (m *benchMockClient) CreateUpdateDashboardInOrg(_ context.Context, _ int64, _ *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	return &api.GrafanaDashboardResponse{}, nil
}
func (m *benchMockClient) GetDashboard(_ context.Context, _ string) (*api.GrafanaDashboard, error) {
	return nil, fmt.Errorf("status 404")
}
func (m *benchMockClient) GetDashboardInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboard, error) {
	return nil, fmt.Errorf("status 404")
}
func (m *benchMockClient) GetDashboardFullInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDashboardFull, error) {
	return nil, fmt.Errorf("status 404")
}
func (m *benchMockClient) GetAllDashboardsInOrg(_ context.Context, _ int64, _ string) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *benchMockClient) UpdateFolderPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) Search(_ context.Context, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, nil
}
func (m *benchMockClient) GetDashboardPermissionsInOrg(_ context.Context, _ int64, _ string) ([]api.GrafanaPermissions, error) {
	return nil, nil
}
func (m *benchMockClient) UpdateDashboardPermissionsInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) DeleteFolder(_ context.Context, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) DeleteFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) CreateFolderInOrg(_ context.Context, _ int64, _ any) (*api.GrafanaFolder, error) {
	return &api.GrafanaFolder{}, nil
}
func (m *benchMockClient) UpdateFolder(_ context.Context, _ string, _ any) (*api.GrafanaFolder, error) {
	return &api.GrafanaFolder{}, nil
}
func (m *benchMockClient) UpdateFolderInOrg(_ context.Context, _ int64, _ string, _ any) (*api.GrafanaFolder, error) {
	return &api.GrafanaFolder{}, nil
}
func (m *benchMockClient) GetFolderInOrg(_ context.Context, _ int64, _ string) (*api.GrafanaFolder, error) {
	return &api.GrafanaFolder{}, nil
}
func (m *benchMockClient) GetAllFolders(_ context.Context) ([]*api.GrafanaFolderReference, error) {
	return nil, nil
}
func (m *benchMockClient) GetAllUsers(_ context.Context) ([]*api.GrafanaUser, error) {
	return nil, nil
}
func (m *benchMockClient) GetUserOrgs(_ context.Context, _ int64) ([]*api.GrafanaUserOrgMembership, error) {
	return nil, nil
}
func (m *benchMockClient) AddUserToOrg(_ context.Context, _ int64, _, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) UpdateUserRoleInOrg(_ context.Context, _, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}
func (m *benchMockClient) SetUserUsingOrg(_ context.Context, _, _ int64) (*api.GrafanaDefaultResponse, error) {
	return &api.GrafanaDefaultResponse{}, nil
}

// Compile-time check that benchMockClient satisfies api.Client.
var _ api.Client = (*benchMockClient)(nil)

// ---------------------------------------------------------------------------
// BenchmarkCleanupOrphanDashboards
// Setup: 5000 dashboards across 5 orgs (1000 each), 10% are expected (kept),
// the remaining 90% are orphans that will be deleted.
// ---------------------------------------------------------------------------
func BenchmarkCleanupOrphanDashboards(b *testing.B) {
	const (
		numOrgs          = 5
		dashboardsPerOrg = 1000
		expectedPercent  = 10 // percent of dashboards that are "expected" (not orphans)
	)

	mock := &benchMockClient{
		Client:          httpclient.NewHTTPClient("http://localhost:0", "", ""),
		dashboardsByOrg: make(map[int64][]*api.GrafanaSearchResult),
	}

	orgs := make([]*extv1alpha1.TenantOrg, numOrgs)
	foldersByOrg := make(map[int64]map[string]struct{}, numOrgs)
	expectedUIDs := make(map[int64]map[string]struct{}, numOrgs)

	for i := 0; i < numOrgs; i++ {
		orgID := int64(i + 2) // skip org 1 (default Grafana org)
		tenantName := fmt.Sprintf("tenant-%d", i)

		orgs[i] = extv1alpha1.NewTenantOrgStatus(tenantName, int(orgID), extv1alpha1.TenantOrgStatusActive)

		folderUID := fmt.Sprintf("folder-org-%d", orgID)
		foldersByOrg[orgID] = map[string]struct{}{folderUID: {}}
		expectedUIDs[orgID] = make(map[string]struct{})

		results := make([]*api.GrafanaSearchResult, dashboardsPerOrg)
		for j := 0; j < dashboardsPerOrg; j++ {
			uid := fmt.Sprintf("dash-%d-%d", orgID, j)
			results[j] = &api.GrafanaSearchResult{
				UID:       uid,
				Title:     fmt.Sprintf("Dashboard %d", j),
				FolderUID: folderUID,
			}
			// Mark the first expectedPercent% as expected
			if j < dashboardsPerOrg*expectedPercent/100 {
				expectedUIDs[orgID][uid] = struct{}{}
			}
		}
		mock.dashboardsByOrg[orgID] = results
	}

	r := &DashboardsReconciler{
		apiClient: mock,
	}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mock.deleteCount = 0
		r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs, nil)
	}
}

// benchMockWithErrors wraps benchMockClient to inject search errors for one org.
type benchMockWithErrors struct {
	benchMockClient
	searchErrorOrg int64
}

func (m *benchMockWithErrors) SearchInOrg(ctx context.Context, orgID int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if orgID == m.searchErrorOrg {
		return nil, fmt.Errorf("simulated search error for org %d", orgID)
	}
	return m.benchMockClient.SearchInOrg(ctx, orgID, params)
}

// Compile-time check that benchMockWithErrors satisfies api.Client.
var _ api.Client = (*benchMockWithErrors)(nil)

// BenchmarkCleanupOrphanDashboardsWithErrors measures cleanup overhead when
// some orgs return search errors. The reconciler should skip errored orgs
// and continue cleanup for healthy ones.
func BenchmarkCleanupOrphanDashboardsWithErrors(b *testing.B) {
	const (
		numOrgs          = 5
		dashboardsPerOrg = 1000
		expectedPercent  = 10
		errorOrgID       = int64(4) // org 4 will fail search
	)

	mock := &benchMockWithErrors{
		benchMockClient: benchMockClient{
			Client:          httpclient.NewHTTPClient("http://localhost:0", "", ""),
			dashboardsByOrg: make(map[int64][]*api.GrafanaSearchResult),
		},
		searchErrorOrg: errorOrgID,
	}

	orgs := make([]*extv1alpha1.TenantOrg, numOrgs)
	foldersByOrg := make(map[int64]map[string]struct{}, numOrgs)
	expectedUIDs := make(map[int64]map[string]struct{}, numOrgs)

	for i := 0; i < numOrgs; i++ {
		orgID := int64(i + 2)
		tenantName := fmt.Sprintf("tenant-%d", i)
		orgs[i] = extv1alpha1.NewTenantOrgStatus(tenantName, int(orgID), extv1alpha1.TenantOrgStatusActive)

		folderUID := fmt.Sprintf("folder-org-%d", orgID)
		foldersByOrg[orgID] = map[string]struct{}{folderUID: {}}
		expectedUIDs[orgID] = make(map[string]struct{})

		results := make([]*api.GrafanaSearchResult, dashboardsPerOrg)
		for j := 0; j < dashboardsPerOrg; j++ {
			uid := fmt.Sprintf("dash-%d-%d", orgID, j)
			results[j] = &api.GrafanaSearchResult{
				UID:       uid,
				Title:     fmt.Sprintf("Dashboard %d", j),
				FolderUID: folderUID,
			}
			if j < dashboardsPerOrg*expectedPercent/100 {
				expectedUIDs[orgID][uid] = struct{}{}
			}
		}
		mock.dashboardsByOrg[orgID] = results
	}

	r := &DashboardsReconciler{apiClient: mock}
	ctx := context.Background()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		mock.deleteCount = 0
		r.cleanupOrphanDashboards(ctx, orgs, foldersByOrg, expectedUIDs, nil)
	}
}

// ---------------------------------------------------------------------------
// BenchmarkParseTenantAllowList
// ---------------------------------------------------------------------------
func BenchmarkParseTenantAllowList(b *testing.B) {
	input := "tenant-a, tenant-b, tenant-c, tenant-d, tenant-e"

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		parseTenantAllowList(input)
	}
}

// BenchmarkGitOpsViewTemplateBuild measures phase 1c's per-dashboard cost: parse
// the body, plan every datasource ref, normalize, marshal. This runs once per
// opted-in dashboard per reconcile, at the aggregate-view cadence (10s), so a
// regression here is paid continuously.
func BenchmarkGitOpsViewTemplateBuild(b *testing.B) {
	for _, panels := range []int{40, 400} {
		b.Run(fmt.Sprintf("panels=%d", panels), func(b *testing.B) {
			r := &AggregatedViewsReconciler{}
			cr := &extv1alpha1.Grafana{
				Spec: extv1alpha1.GrafanaSpec{
					AggregatedViews: &extv1alpha1.AggregatedViewsSpec{Enabled: true, GitOpsViewDashboards: true},
				},
			}
			tenants := []*extv1alpha1.TenantOrg{
				{Name: "alpha", OrgID64: 10, Status: extv1alpha1.TenantOrgStatusActive},
				{Name: "beta", OrgID64: 11, Status: extv1alpha1.TenantOrgStatusActive},
			}
			dsAllowed := map[string]map[string]struct{}{
				"tempo": {"alpha": {}, "beta": {}},
			}
			unions := map[string]*unionTraceTemplate{
				"tempo": {uid: deriveUnionMirrorUID("tempo"), allowedTenants: map[string]struct{}{"alpha": {}, "beta": {}}},
			}

			var sb strings.Builder
			sb.WriteString(`{"uid":"bench","title":"Bench","panels":[`)
			for i := 0; i < panels; i++ {
				if i > 0 {
					sb.WriteString(",")
				}
				fmt.Fprintf(&sb, `{"id":%d,"title":"p%d","datasource":{"type":"tempo","uid":"tempo"},`+
					`"targets":[{"refId":"A","datasource":{"type":"tempo","uid":"tempo"}}]}`, i, i)
			}
			sb.WriteString(`]}`)
			source := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{
					Name:        "bench",
					Annotations: map[string]string{AggregateViewAnnotationKey: "true"},
				},
				Spec: grafanav1beta1.GrafanaDashboardSpec{
					GrafanaCommonSpec:  grafanav1beta1.GrafanaCommonSpec{AllowCrossNamespaceImport: true},
					GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{JSON: sb.String()},
				},
			}

			// Built once per phase in production, so it must not be measured
			// per iteration.
			aliases := buildRefAliases(dsBaseUIDs(dsAllowed), tenants)

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				t := r.buildGitOpsViewTemplate(context.TODO(), cr, "ns/bench", source, tenants, dsAllowed, nil, unions, aliases)
				if t.buildErr != nil || t.withheldReason != "" {
					b.Fatalf("template must build: err=%v withheld=%q", t.buildErr, t.withheldReason)
				}
			}
		})
	}
}

// BenchmarkGitOpsViewRenderFanout measures the render path across many readers.
// The point of the memo is that marshals track DISTINCT audience signatures, not
// user count: with two signatures, 500 readers must cost two marshals.
func BenchmarkGitOpsViewRenderFanout(b *testing.B) {
	const readers = 500
	body := []byte(`{"uid":"m-g-bench","panels":[{"datasource":{"type":"tempo","uid":"tempo"},` +
		`"targets":[{"datasource":{"type":"tempo","uid":"tempo"}}]}]}`)
	unionSig := map[string]string{"tempo": deriveUnionMirrorUID("tempo")}
	singleSig := map[string]string{"tempo": deriveMirrorUID("beta", "tempo")}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := &viewDashboardTemplate{body: body}
		for r := 0; r < readers; r++ {
			sig := unionSig
			if r%2 == 0 {
				sig = singleSig
			}
			if _, err := t.renderRequest(sig); err != nil {
				b.Fatalf("render failed: %v", err)
			}
		}
		if len(t.renderCache) != 2 {
			b.Fatalf("expected 2 cached renders for 500 readers, got %d", len(t.renderCache))
		}
	}
}

// dsBaseUIDs lists the datasource UIDs in an allow-map, so a benchmark builds
// the same alias table size the reconciler would.
func dsBaseUIDs(dsAllowed map[string]map[string]struct{}) []string {
	out := make([]string, 0, len(dsAllowed))
	for uid := range dsAllowed {
		out = append(out, uid)
	}
	return out
}
