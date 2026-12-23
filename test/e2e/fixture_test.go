//go:build e2e

package e2e

// The fixture: the tenants, the people who sign in, and the platform team's
// upstream content, each with the access the chart README promises for it.
// The expected access is written here by hand from the README's rules, never
// computed by templating code; the specs compare what Grafana shows with it.
// A new tenant, person or upstream resource is one row.

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Names the stack in stack/ and values-e2e.yaml fix.
const (
	ns          = "observability"
	grafanaName = "grafana"
	release     = "grafana-config-mto"
	tenantLabel = "stakater.com/tenant"
	// mainOrg is Grafana's first organization.
	mainOrg = "Main Org."
	// tokenAudience is datasources.readerTokens.audience in values-e2e.yaml.
	tokenAudience = "e2e-gateways"
)

// startTenants exist from the suite's start. lateTenant is added, deleted and
// brought back by the lifecycle specs.
var startTenants = []string{"team-a", "team-b"}

const lateTenant = "team-c"

// person is someone who signs in through Dex.
type person struct {
	email  string
	groups []string // Dex groups
	// orgs is organization name -> the role Grafana must show, for the
	// organizations of tenants that exist; aggregated views are not listed
	// (viewOf says who gets one).
	orgs        map[string]string
	serverAdmin bool
}

// people sign in with the chart's default role patterns:
// tenant-<tenant>-owners is Admin, -editors Editor, -viewers Viewer, and
// sso.serverAdminGroups (cluster-admin) is a server admin. fallbackRole deny:
// anyone else gets no organization.
var people = []person{
	{email: "ann@e2e.test", groups: []string{"tenant-team-a-owners"},
		orgs: map[string]string{"team-a": "Admin"}},
	{email: "eli@e2e.test", groups: []string{"tenant-team-a-editors", "tenant-team-b-viewers"},
		orgs: map[string]string{"team-a": "Editor", "team-b": "Viewer"}},
	{email: "bob@e2e.test", groups: []string{"tenant-team-b-owners"},
		orgs: map[string]string{"team-b": "Admin"}},
	{email: "carol@e2e.test", groups: []string{"tenant-team-c-viewers"},
		orgs: map[string]string{"team-c": "Viewer"}},
	// Grafana makes a server admin Admin of the main organization.
	{email: "olga@e2e.test", groups: []string{"cluster-admin"},
		orgs: map[string]string{mainOrg: "Admin"}, serverAdmin: true},
	// Groups that name a tenant but match no pattern.
	{email: "nora@e2e.test", groups: []string{"tenant-team-a-guests", "team-a"},
		orgs: map[string]string{}},
	// Groups that hold the server-admin group's name but are not it:
	// sso.serverAdminGroups is an exact match.
	{email: "sam@e2e.test", groups: []string{"cluster-admins", "not-cluster-admin"},
		orgs: map[string]string{}},
	// Matches only patternValues' "{{ .Tenant | upper }}-ADMINS".
	{email: "uma@e2e.test", groups: []string{"TEAM-B-ADMINS"},
		orgs: map[string]string{}},
}

// patternValues use every documented pattern form: {{ .Tenant | upper }},
// {{ .Tenant | lower }} and "||" between alternatives.
const patternValues = `sso:
  rolePatterns:
    owner: {pattern: "{{ .Tenant | upper }}-ADMINS || tenant-{{ .Tenant }}-{{ .Role }}s", role: Admin}
    editor: {pattern: "tenant-{{ .Tenant | lower }}-{{ .Role }}s", role: editor}
    viewer: {pattern: "tenant-{{ .Tenant }}-{{ .Role }}s", role: VIEWER}
`

// underPatterns is what changes under patternValues: every other person keeps
// their row of people.
var underPatterns = map[string]map[string]string{
	"uma@e2e.test": {"team-b": "Admin"},
}

// personByEmail returns the row of people for email.
func personByEmail(email string) person {
	for _, p := range people {
		if p.email == email {
			return p
		}
	}
	panic("no person " + email + " in the fixture")
}

// orgsWith returns p's organizations and roles when exactly the tenants
// exist: an organization of a tenant that doesn't exist is left out.
func (p person) orgsWith(tenants []string) map[string]string {
	out := map[string]string{}
	for org, role := range p.orgs {
		if org == mainOrg || slices.Contains(tenants, org) {
			out[org] = role
		}
	}
	return out
}

// tenantsWith returns p's tenants, sorted, when exactly the tenants exist.
func (p person) tenantsWith(tenants []string) []string {
	var out []string
	for org := range p.orgsWith(tenants) {
		if org != mainOrg {
			out = append(out, org)
		}
	}
	sort.Strings(out)
	return out
}

// reach is which tenant organizations get a copy of an upstream resource.
type reach struct {
	every bool
	only  []string
}

var (
	everyTenant = reach{every: true}
	nobody      = reach{}
)

func only(tenants ...string) reach { return reach{only: tenants} }

func (r reach) has(tenant string) bool { return r.every || slices.Contains(r.only, tenant) }

// String names the tenants for a spec's name.
func (r reach) String() string {
	switch {
	case r.every:
		return "every tenant"
	case len(r.only) == 0:
		return "no tenant"
	}
	return strings.Join(r.only, " and ") + " only"
}

// upstreamDatasource is a GrafanaDatasource the platform team writes,
// pointing at the echo backend.
type upstreamDatasource struct {
	name, uid, title, typ string
	// path is the URL path on the echo backend.
	path string
	// echoPath is the path the echo backend sees from a tenant's copy, with
	// $(tenant) for the tenant: a Loki copy's last path segment is the tenant.
	echoPath    string
	annotations map[string]string
	// private leaves allowCrossNamespaceImport unset.
	private bool
	// upstreamSecret also sends X-Upstream-Secret, whose value comes from a
	// Secret through the upstream valuesFrom.
	upstreamSecret bool
	// ownHeaders gives the upstream inline values of its own in its
	// X-Scope-OrgID slot (platformTenant) and in an Authorization slot
	// (platformToken). A tenant's copy must send the tenant and the
	// tenant's reader token instead.
	ownHeaders bool
	// noTenantSlot leaves out the X-Scope-OrgID header slot.
	noTenantSlot bool
	reach        reach
	// why says, for a spec's name, what gives it its reach.
	why string
}

var upstreamDatasources = []upstreamDatasource{
	{name: "loki", uid: "loki", title: "Loki", typ: "loki", path: "/loki/application/",
		echoPath: "/loki/$(tenant)/echo", reach: everyTenant, why: "no annotation"},
	{name: "tempo", uid: "tempo", title: "Tempo", typ: "tempo", echoPath: "/echo",
		reach: everyTenant, why: "no annotation"},
	{name: "metrics", uid: "metrics", title: "Metrics", typ: "prometheus", echoPath: "/echo",
		upstreamSecret: true, reach: everyTenant, why: "no annotation; a valuesFrom Secret"},
	{name: "audit", uid: "audit", title: "Audit", typ: "prometheus", echoPath: "/echo",
		annotations: map[string]string{"mto.grafana/tenant": "team-a"}, reach: only("team-a"),
		why: "mto.grafana/tenant: team-a"},
	{name: "legacy", uid: "legacy", title: "Legacy", typ: "prometheus", echoPath: "/echo",
		annotations: map[string]string{"mto.grafana/disabled": "true"}, reach: nobody,
		why: `mto.grafana/disabled: "true"`},
	{name: "private", uid: "private", title: "Private", typ: "prometheus", echoPath: "/echo",
		private: true, reach: nobody, why: "no allowCrossNamespaceImport"},
	{name: "gateway", uid: "gateway", title: "Gateway", typ: "prometheus", echoPath: "/echo",
		ownHeaders: true, reach: everyTenant, why: "its own X-Scope-OrgID and Authorization values"},
	{name: "plain", uid: "plain", title: "Plain", typ: "prometheus", echoPath: "/echo",
		noTenantSlot: true, reach: nobody, why: "no X-Scope-OrgID header slot"},
}

// upstreamSecretValue is what the Secret behind the metrics data source
// holds: a fixture value, no credential.
const upstreamSecretValue = "e2e-upstream-value"

// The values an upstream with ownHeaders sends itself: fixture values, no
// credential.
const (
	platformTenant = "platform"
	platformToken  = "Bearer e2e-platform-token"
)

// readerSubject is the token subject of tenant's reader ServiceAccount.
func readerSubject(tenant string) string {
	return "system:serviceaccount:" + ns + ":grafana-reader-" + tenant
}

// unionTitle is the name of the union trace data source in a view; its
// X-Scope-OrgID joins the person's tenants, sorted, with unionSeparator, the
// separator the chart renders.
const (
	unionTitle     = "Tempo (all tenants)"
	unionSeparator = "|"
)

// upstreamFolders are the GrafanaFolders, name -> title.
var upstreamFolders = map[string]string{"shop": "Shop"}

// defaultFolder is where a dashboard without a folder goes, as today: the
// title "Default" and the UID org-<id>-default in each organization.
const defaultFolder = "Default"

// upstreamDashboard is a GrafanaDashboard the platform team writes.
type upstreamDashboard struct {
	name, uid, title string
	// folder is the upstream GrafanaFolder in folderRef, "" for none.
	folder      string
	annotations map[string]string
	// reach is the tenant organizations that get a copy; for a view-only
	// dashboard, the tenants whose people's views get it.
	reach    reach
	viewOnly bool
	// why says, for a spec's name, what gives it its reach.
	why string
}

// viewOnlyFolder is the folder of a view-only dashboard without the
// aggregate-view-folder annotation.
const viewOnlyFolder = "Platform Dashboards"

// panelDatasource is the upstream data source the one panel of every
// upstream dashboard reads.
const panelDatasource = "tempo"

var upstreamDashboards = []upstreamDashboard{
	{name: "shop-logs", uid: "shop-logs", title: "Shop logs", folder: "shop", reach: everyTenant,
		why: "no annotation"},
	{name: "payments", uid: "payments", title: "Payments",
		annotations: map[string]string{"mto.grafana/tenant": "team-a"}, reach: only("team-a"),
		why: "mto.grafana/tenant: team-a"},
	{name: "billing", uid: "billing", title: "Billing",
		annotations: map[string]string{"mto.grafana/disabled": "true"}, reach: nobody,
		why: `mto.grafana/disabled: "true"`},
	{name: "platform-overview", uid: "platform-overview", title: "Platform overview",
		annotations: map[string]string{"mto.grafana/aggregate-view": "true", "mto.grafana/tenant": "team-a,team-b"},
		reach:       only("team-a", "team-b"), viewOnly: true,
		why: `mto.grafana/aggregate-view: "true": views only`},
}

// datasourceUIDs returns the UIDs of the upstream data sources whose copy
// tenant's organization holds, sorted.
func datasourceUIDs(tenant string) []string {
	var out []string
	for _, d := range upstreamDatasources {
		if d.reach.has(tenant) {
			out = append(out, d.uid)
		}
	}
	sort.Strings(out)
	return out
}

// tenantDashboards returns the dashboards tenant's organization holds, as
// dashboardPaths prints them.
func tenantDashboards(tenant string) []string {
	var out []string
	for _, d := range upstreamDashboards {
		if d.viewOnly || !d.reach.has(tenant) {
			continue
		}
		folder := defaultFolder
		if d.folder != "" {
			folder = upstreamFolders[d.folder]
		}
		out = append(out, folder+"/"+d.title)
	}
	sort.Strings(out)
	return out
}

// viewDashboards returns what the aggregated view of a person in tenants
// holds, as dashboardPaths prints it, each with the name of the data source
// its panel reads there (chart README, "Aggregated views"):
//   - one top folder per tenant, titled "[<tenant>]" (folderPrefix with
//     Grafana's trim), holding that tenant's dashboards: one of the "Default"
//     folder straight in it, one of another folder in a sub-folder of that
//     title. Each reads that tenant's copy.
//   - the view-only dashboards of those tenants in their own folder. Each
//     reads the person's copy when its tenants give them one tenant, and the
//     union data source when they give two or more.
func viewDashboards(tenants []string) map[string]string {
	source := datasourceByName(panelDatasource)
	out := map[string]string{}
	for _, t := range tenants {
		for _, d := range upstreamDashboards {
			if d.viewOnly || !d.reach.has(t) {
				continue
			}
			p := "[" + t + "]/"
			if d.folder != "" {
				p += upstreamFolders[d.folder] + "/"
			}
			out[p+d.title] = viewCopyName(source, t)
		}
	}
	for _, d := range upstreamDashboards {
		if !d.viewOnly {
			continue
		}
		var audience []string
		for _, t := range tenants {
			if d.reach.has(t) {
				audience = append(audience, t)
			}
		}
		switch len(audience) {
		case 0:
		case 1:
			out[viewOnlyFolder+"/"+d.title] = viewCopyName(source, audience[0])
		default:
			out[viewOnlyFolder+"/"+d.title] = unionTitle
		}
	}
	return out
}

// viewCopyName is the name of tenant's copy of d in an aggregated view.
func viewCopyName(d upstreamDatasource, tenant string) string {
	return fmt.Sprintf("%s (%s)", d.title, tenant)
}

// viewOrgName is the name of the aggregated view of the person who signs in
// as login (sso.defaultSettings.loginAttributePath: email).
func viewOrgName(login string) string { return "Aggregate View — " + login }
