package render

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

const (
	chartDir   = "../../../charts/grafana-config-mto-bootstrap"
	kindValues = "../kind/values-kind.yaml"
)

// helmConfig returns the "config" parameter the chart gives the parent
// Template, as helm renders it with the kind demo's values.
func helmConfig(t *testing.T) map[string]any {
	t.Helper()
	out, err := exec.Command("helm", "template", "grafana-config-mto", chartDir,
		"--namespace", "observability", "-f", kindValues).CombinedOutput()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	for _, d := range splitDocs(t, string(out)) {
		if d["kind"] != "Template" || dig(d, "metadata", "name") != "grafana-config-mto-parent" {
			continue
		}
		params, _ := dig(d, "spec", "parameters").([]any)
		for _, p := range params {
			pm, _ := p.(map[string]any)
			if pm["name"] == "config" {
				cfg, ok := pm["value"].(map[string]any)
				if !ok {
					t.Fatalf("config parameter is %T, not an object", pm["value"])
				}
				return cfg
			}
		}
	}
	t.Fatal("no config parameter in the parent Template")
	return nil
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(chartDir, "files", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// splitDocs parses a multi-document YAML stream.
func splitDocs(t *testing.T, s string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, part := range strings.Split("\n"+s, "\n---") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		var m map[string]any
		if err := yaml.Unmarshal([]byte(part), &m); err != nil {
			t.Fatalf("rendered YAML doesn't parse: %v\n%s", err, part)
		}
		if m != nil {
			out = append(out, m)
		}
	}
	return out
}

func dig(m map[string]any, path ...string) any {
	var cur any = m
	for _, p := range path {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[p]
	}
	return cur
}

func ofKind(docs []map[string]any, kind string) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, d := range docs {
		if d["kind"] == kind {
			out[dig(d, "metadata", "name").(string)] = d
		}
	}
	return out
}

func sortedKeys(m map[string]map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func render(t *testing.T, file string, params map[string]any) []map[string]any {
	t.Helper()
	out, err := Template(readFile(t, file), params)
	if err != nil {
		t.Fatalf("render %s: %v", file, err)
	}
	return splitDocs(t, out)
}

// object is a cluster object as Template Operator lists it; nil fields are
// left out, as server-side apply leaves an object with no annotations.
func object(name, namespace string, annotations map[string]any, spec map[string]any) map[string]any {
	meta := map[string]any{"name": name, "namespace": namespace}
	if annotations != nil {
		meta["annotations"] = annotations
	}
	o := map[string]any{"metadata": meta}
	if spec != nil {
		o["spec"] = spec
	}
	return o
}

func tenants(names ...string) []any {
	out := make([]any, 0, len(names))
	for _, n := range names {
		out = append(out, map[string]any{"metadata": map[string]any{"name": n}})
	}
	return out
}

func TestParentRendersOnTemplateOperatorsDryRun(t *testing.T) {
	cfg := helmConfig(t)
	// The dry run passes empty lists, and an instance made before "folders"
	// existed passes none at all.
	docs := render(t, "parent.tpl", map[string]any{"config": cfg, "tenants": []any{}, "dashboards": []any{}})
	if got := len(ofKind(docs, "GrafanaSSOSettings")); got != 1 {
		t.Fatalf("want one GrafanaSSOSettings, got %d", got)
	}
	if got := len(ofKind(docs, "TemplateInstance")) + len(ofKind(docs, "GrafanaOrgDashboard")); got != 0 {
		t.Fatalf("empty lists must render no instances or dashboards, got %d", got)
	}
}

func TestParentToleratesObjectsWithMissingFields(t *testing.T) {
	cfg := helmConfig(t)
	params := map[string]any{
		"config": cfg,
		"tenants": append(tenants("team-a"), map[string]any{}, // a tenant with no metadata is left out
			map[string]any{"metadata": map[string]any{"name": "team-b"}}),
		"dashboards": []any{
			// No annotations: kubectl create, server-side apply and Flux leave none.
			object("bare", "observability", nil, map[string]any{"allowCrossNamespaceImport": true}),
			// No spec at all, and no metadata at all: both left out.
			object("no-spec", "observability", nil, nil),
			map[string]any{},
		},
		"folders": []any{map[string]any{}, object("shop", "observability", nil, nil)},
	}
	docs := render(t, "parent.tpl", params)
	if got := sortedKeys(ofKind(docs, "TemplateInstance")); !reflect.DeepEqual(got,
		[]string{"grafana-config-mto-tenant-team-a", "grafana-config-mto-tenant-team-b"}) {
		t.Fatalf("child instances %v", got)
	}
	dashes := ofKind(docs, "GrafanaOrgDashboard")
	if got := sortedKeys(dashes); !reflect.DeepEqual(got, []string{"bare"}) {
		t.Fatalf("dashboards %v, want [bare]", got)
	}
	if got := dig(dashes["bare"], "spec", "folderRef", "name"); got != "default-folder" {
		t.Fatalf("bare dashboard folder %v, want default-folder", got)
	}
	if got := dig(ofKind(docs, "GrafanaSSOSettings")["generic-oauth"], "spec", "orgMapping", "entries"); got == nil {
		t.Fatal("the sign-in mapping must still render")
	}
}

func TestParentPutsDashboardsInFoldersAsToday(t *testing.T) {
	cfg := helmConfig(t)
	dash := func(name string, ann map[string]any, extra map[string]any) map[string]any {
		spec := map[string]any{"allowCrossNamespaceImport": true}
		for k, v := range extra {
			spec[k] = v
		}
		return object(name, "observability", ann, spec)
	}
	params := map[string]any{
		"config":  cfg,
		"tenants": tenants("team-b", "team-a"),
		"dashboards": []any{
			dash("shop-logs", nil, map[string]any{"folderRef": "shop"}),
			dash("traces", nil, map[string]any{"folderRef": "shop"}),
			dash("payments", map[string]any{"mto.grafana/tenant": "team-a"}, nil),
			dash("shipping", map[string]any{"mto.grafana/tenant": "team-b"}, nil),
			dash("ops", map[string]any{"mto.grafana/tenant": "team-b"}, map[string]any{"folderUID": "Ops_1"}),
			dash("broken", map[string]any{"mto.grafana/tenant": "team-a"}, map[string]any{"folderRef": "missing"}),
			dash("named-default", map[string]any{"mto.grafana/tenant": "team-a"}, map[string]any{"folderRef": "default"}),
			dash("view-only", map[string]any{"mto.grafana/aggregate-view": "true"}, map[string]any{"folderRef": "shop"}),
			object("elsewhere", "other", nil, map[string]any{"allowCrossNamespaceImport": true, "folderRef": "shop"}),
		},
		"folders": []any{
			object("shop", "observability", nil, map[string]any{"title": "Shop"}),
			// An upstream folder named "default" must not clash with the Default folder.
			object("default", "observability", nil, nil),
			object("missing", "other", nil, nil),
		},
	}
	docs := render(t, "parent.tpl", params)
	folders := ofKind(docs, "GrafanaOrgFolder")
	uidFolder := "folder-uid-8f2d8e6dd9d7"
	if got := sortedKeys(folders); !reflect.DeepEqual(got, []string{"default-folder", "folder-default", "folder-shop", uidFolder}) {
		t.Fatalf("folders %v", got)
	}
	sel := func(name string) map[string]any {
		exprs, _ := dig(folders[name], "spec", "orgSelector", "matchExpressions").([]any)
		m, _ := exprs[0].(map[string]any)
		return m
	}
	if got := sel("default-folder"); got["operator"] != "In" || !reflect.DeepEqual(got["values"], []any{"team-a", "team-b"}) {
		t.Fatalf("Default folder selector %v: want the union of its dashboards' tenants", got)
	}
	if got := dig(folders["default-folder"], "spec", "uid"); got != "org-$(orgId)-default" {
		t.Fatalf("Default folder uid %v: want today's org-$(orgId)-default", got)
	}
	if sel("folder-shop")["operator"] != "Exists" || dig(folders["folder-shop"], "spec", "source", "grafanaFolderRef", "name") != "shop" {
		t.Fatalf("Shop folder %v", folders["folder-shop"]["spec"])
	}
	if dig(folders["folder-default"], "spec", "source", "grafanaFolderRef", "name") != "default" {
		t.Fatalf("the upstream folder named default %v", folders["folder-default"]["spec"])
	}
	if dig(folders[uidFolder], "spec", "source", "defaultOrgFolderUID") != "Ops_1" {
		t.Fatalf("folderUID folder %v", folders[uidFolder]["spec"])
	}
	perms, _ := dig(folders["default-folder"], "spec", "permissions").([]any)
	if len(perms) != 2 {
		t.Fatalf("permissions %v, want Viewer View and Editor Edit", perms)
	}
	dashes := ofKind(docs, "GrafanaOrgDashboard")
	// gitOpsViewDashboards is off in the kind values: an annotated dashboard
	// is placed like any other, as today (P42).
	want := map[string]string{"shop-logs": "folder-shop", "traces": "folder-shop", "payments": "default-folder",
		"shipping": "default-folder", "ops": uidFolder, "broken": "default-folder", "named-default": "folder-default",
		"view-only": "folder-shop"}
	if len(dashes) != len(want) {
		t.Fatalf("dashboards %v: other-namespace ones must be left out", sortedKeys(dashes))
	}
	for name, folder := range want {
		if got := dig(dashes[name], "spec", "folderRef", "name"); got != folder {
			t.Fatalf("%s goes into %v, want %s", name, got, folder)
		}
	}
}

func TestParentChildNamesCantClashWithTheParent(t *testing.T) {
	docs := render(t, "parent.tpl", map[string]any{"config": helmConfig(t), "tenants": tenants("parent"), "dashboards": []any{}})
	for name := range ofKind(docs, "TemplateInstance") {
		if name == "grafana-config-mto-parent" {
			t.Fatal("a tenant named parent must not get the parent instance's name")
		}
	}
}

// Template Operator copies the child instance's name into a label on every
// object it makes; a name over 63 characters fails every apply.
func TestParentChildNamesFitALabelValue(t *testing.T) {
	long63 := "edge-" + strings.Repeat("a", 58)
	long63b := "edge-" + strings.Repeat("a", 57) + "b"
	tests := []struct {
		name   string
		tenant string
		want   string // "" when only the length and the uniqueness matter
	}{
		{name: "short_name_is_kept", tenant: "team-a", want: "grafana-config-mto-tenant-team-a"},
		{name: "a_name_of_exactly_63_is_kept", tenant: strings.Repeat("a", 37),
			want: "grafana-config-mto-tenant-" + strings.Repeat("a", 37)},
		{name: "a_38_character_tenant_is_shortened", tenant: strings.Repeat("a", 38)},
		{name: "a_63_character_tenant_is_shortened", tenant: long63},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			docs := render(t, "parent.tpl", map[string]any{"config": helmConfig(t), "tenants": tenants(tc.tenant), "dashboards": []any{}})
			names := sortedKeys(ofKind(docs, "TemplateInstance"))
			if len(names) != 1 {
				t.Fatalf("child instances %v, want one", names)
			}
			if got := names[0]; len(got) > 63 || (tc.want != "" && got != tc.want) {
				t.Fatalf("child instance %q (%d characters), want %q and at most 63", got, len(got), tc.want)
			}
		})
	}
	t.Run("two_long_names_with_the_same_start_differ", func(t *testing.T) {
		docs := render(t, "parent.tpl", map[string]any{"config": helmConfig(t), "tenants": tenants(long63, long63b), "dashboards": []any{}})
		if names := sortedKeys(ofKind(docs, "TemplateInstance")); len(names) != 2 || names[0] == names[1] {
			t.Fatalf("child instances %v, want two different names", names)
		}
	})
}

func TestParentPassesAnUnknownOnDuplicateToTheCRD(t *testing.T) {
	cfg := helmConfig(t)
	sso := cfg["sso"].(map[string]any)
	sso["onDuplicate"] = "Higest"
	docs := render(t, "parent.tpl", map[string]any{"config": cfg, "tenants": []any{}, "dashboards": []any{}})
	if got := dig(ofKind(docs, "GrafanaSSOSettings")["generic-oauth"], "spec", "orgMapping", "onDuplicate"); got != "Higest" {
		t.Fatalf("onDuplicate %v: an unknown value must reach the CRD's enum, not become Highest", got)
	}
	sso["onDuplicate"] = "LOWEST"
	docs = render(t, "parent.tpl", map[string]any{"config": cfg, "tenants": []any{}, "dashboards": []any{}})
	if got := dig(ofKind(docs, "GrafanaSSOSettings")["generic-oauth"], "spec", "orgMapping", "onDuplicate"); got != "Lowest" {
		t.Fatalf("onDuplicate %v, want Lowest", got)
	}
}

func datasource(name string, ann map[string]any, ds map[string]any) map[string]any {
	return object(name, "observability", ann, map[string]any{"allowCrossNamespaceImport": true, "datasource": ds})
}

func TestTenantRendersOnTemplateOperatorsDryRun(t *testing.T) {
	docs := render(t, "tenant.tpl", map[string]any{"config": helmConfig(t), "tenant": "test-value", "datasources": []any{}})
	if len(ofKind(docs, "GrafanaOrganization")) != 1 || len(ofKind(docs, "ConfigMap")) != 1 {
		t.Fatalf("want an organization and a ConfigMap, got %d documents", len(docs))
	}
}

func TestTenantToleratesObjectsWithMissingFields(t *testing.T) {
	slot := map[string]any{"httpHeaderName1": "X-Scope-OrgID"}
	params := map[string]any{"config": helmConfig(t), "tenant": "team-a", "datasources": []any{
		datasource("loki", nil, map[string]any{"uid": "loki", "name": "Loki", "type": "loki",
			"url": "http://gw/api/logs/v1/application/", "jsonData": slot}),
		datasource("no-json-data", nil, map[string]any{"uid": "x", "name": "X", "type": "prometheus"}),
		object("no-spec", "observability", nil, nil),
		map[string]any{},
	}}
	docs := render(t, "tenant.tpl", params)
	ds := ofKind(docs, "GrafanaOrgDatasource")
	if len(ds) != 1 {
		t.Fatalf("data sources %v: only loki has the header slot", sortedKeys(ds))
	}
	for name, d := range ds {
		if !strings.HasPrefix(name, "loki-team-a-") {
			t.Fatalf("name %s", name)
		}
		if got := dig(d, "spec", "datasource", "url"); got != "http://gw/api/logs/v1/team-a/" {
			t.Fatalf("Loki URL %v", got)
		}
	}
}

func TestTenantDatasourceNamesDontClash(t *testing.T) {
	cfg := helmConfig(t)
	slot := map[string]any{"httpHeaderName1": "X-Scope-OrgID"}
	nameIn := func(dsName, tenant string) string {
		docs := render(t, "tenant.tpl", map[string]any{"config": cfg, "tenant": tenant, "datasources": []any{
			datasource(dsName, nil, map[string]any{"uid": "tempo", "name": "Tempo", "type": "tempo", "jsonData": slot})}})
		names := sortedKeys(ofKind(docs, "GrafanaOrgDatasource"))
		if len(names) != 1 {
			t.Fatalf("want one data source, got %v", names)
		}
		return names[0]
	}
	a, b := nameIn("tempo-eu", "dev"), nameIn("tempo", "eu-dev")
	if a == b {
		t.Fatalf("tempo-eu in dev and tempo in eu-dev both render %s", a)
	}
}

// helmTemplate renders the chart with the chart's own values plus sets.
func helmTemplate(sets ...string) (string, error) {
	args := []string{"template", "grafana-config-mto", chartDir, "--namespace", "observability"}
	for _, s := range sets {
		args = append(args, "--set", s)
	}
	out, err := exec.Command("helm", args...).CombinedOutput()
	return string(out), err
}

func TestTenantOrganizationCarriesTheDeletionPolicyAndGrace(t *testing.T) {
	org := func(cfg map[string]any) map[string]any {
		t.Helper()
		docs := render(t, "tenant.tpl", map[string]any{"config": cfg, "tenant": "team-a", "datasources": []any{}})
		orgs := ofKind(docs, "GrafanaOrganization")
		if len(orgs) != 1 {
			t.Fatalf("want one organization, got %v", sortedKeys(orgs))
		}
		return orgs["team-a"]
	}
	kind := org(helmConfig(t))
	if dig(kind, "spec", "deletionPolicy") != "Delete" || dig(kind, "spec", "deletionGracePeriod") != "1m" {
		t.Fatalf("kind demo: got %v and %v, want Delete and 1m", dig(kind, "spec", "deletionPolicy"), dig(kind, "spec", "deletionGracePeriod"))
	}
	cfg := helmConfig(t)
	delete(cfg, "organizations")
	bare := org(cfg)
	if dig(bare, "spec", "deletionPolicy") != "Retain" || dig(bare, "spec", "deletionGracePeriod") != "5m" {
		t.Fatalf("without the setting: got %v and %v, want the fail-safe Retain and 5m",
			dig(bare, "spec", "deletionPolicy"), dig(bare, "spec", "deletionGracePeriod"))
	}
}

func TestChartDeletionValues(t *testing.T) {
	tests := []struct {
		name    string
		sets    []string
		want    string
		wantErr string
	}{
		{name: "defaults", want: `"organizations":{"deletionGracePeriod":"5m","deletionPolicy":"Delete"}`},
		{name: "retain", sets: []string{"organizations.deletionPolicy=Retain"},
			want: `"organizations":{"deletionGracePeriod":"5m","deletionPolicy":"Retain"}`},
		{name: "mixed_units", sets: []string{"organizations.deletionGracePeriod=1h30m"},
			want: `"organizations":{"deletionGracePeriod":"1h30m","deletionPolicy":"Delete"}`},
		{name: "policy_case_matters", sets: []string{"organizations.deletionPolicy=delete"},
			wantErr: `organizations.deletionPolicy must be one of the following: "Retain", "Delete"`},
		{name: "words_are_no_duration", sets: []string{"organizations.deletionGracePeriod=5 minutes"},
			wantErr: "organizations.deletionGracePeriod: Does not match pattern"},
		{name: "negative", sets: []string{"organizations.deletionGracePeriod=-1s"},
			wantErr: "organizations.deletionGracePeriod: Does not match pattern"},
		{name: "the_crd_maximum", sets: []string{"organizations.deletionGracePeriod=720h"},
			want: `"organizations":{"deletionGracePeriod":"720h","deletionPolicy":"Delete"}`},
		{name: "over_the_crd_maximum", sets: []string{"organizations.deletionGracePeriod=800h"},
			wantErr: "must be at most 720h"},
		{name: "over_the_maximum_in_minutes", sets: []string{"organizations.deletionGracePeriod=43201m"},
			wantErr: "must be at most 720h"},
		{name: "empty_policy_is_no_delete", sets: []string{"organizations.deletionPolicy="},
			wantErr: `organizations.deletionPolicy must be one of the following: "Retain", "Delete"`},
		{name: "misspelled_key", sets: []string{"organizations.deletionpolicy=Retain"},
			wantErr: "Additional property deletionpolicy is not allowed"},
		{name: "null_organizations", sets: []string{"organizations=null"},
			wantErr: "organizations must set deletionPolicy"},
		{name: "uk_spelling", sets: []string{"organisations.deletionPolicy=Retain"},
			wantErr: "not organisations"},
		{name: "a_number_is_no_duration", sets: []string{"organizations.deletionGracePeriod=0"},
			wantErr: "organizations.deletionGracePeriod: Invalid type. Expected: string"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := helmTemplate(tc.sets...)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(out, tc.wantErr) {
					t.Fatalf("want %q, got %v:\n%s", tc.wantErr, err, out)
				}
				return
			}
			if err != nil || !strings.Contains(out, tc.want) {
				t.Fatalf("want %s in the output (%v)", tc.want, err)
			}
		})
	}
}

func TestHelmUninstallKeepsWhatWouldDeleteEveryOrganization(t *testing.T) {
	out, err := helmTemplate()
	if err != nil {
		t.Fatalf("helm template: %v\n%s", err, out)
	}
	kept := map[string]bool{}
	for _, d := range splitDocs(t, out) {
		if dig(d, "metadata", "annotations", "helm.sh/resource-policy") == "keep" {
			kept[fmt.Sprint(d["kind"], "/", dig(d, "metadata", "name"))] = true
		}
	}
	for _, want := range []string{"Template/grafana-config-mto-tenant", "Template/grafana-config-mto-parent",
		"TemplateInstance/grafana-config-mto-parent"} {
		if !kept[want] {
			t.Fatalf("%s has no helm.sh/resource-policy: keep (kept: %v)", want, kept)
		}
	}
}

// withViews returns the kind config with aggregatedViews changed by edit.
func withViews(t *testing.T, edit func(av map[string]any)) map[string]any {
	t.Helper()
	cfg := helmConfig(t)
	av, _ := cfg["aggregatedViews"].(map[string]any)
	if av == nil {
		t.Fatal("no aggregatedViews in the config")
	}
	edit(av)
	return cfg
}

func TestParentRendersViewOnlyDashboardsWhenGitOpsViewIsOn(t *testing.T) {
	cfg := withViews(t, func(av map[string]any) { av["gitOpsViewDashboards"] = true })
	dash := func(name string, ann map[string]any) map[string]any {
		return object(name, "observability", ann, map[string]any{"allowCrossNamespaceImport": true, "folderRef": "shop"})
	}
	params := map[string]any{
		"config":  cfg,
		"tenants": tenants("team-a", "team-b"),
		"dashboards": []any{
			dash("platform", map[string]any{"mto.grafana/aggregate-view": " TRUE "}),
			dash("ops-view", map[string]any{"mto.grafana/aggregate-view": "true", "mto.grafana/aggregate-view-folder": "Ops",
				"mto.grafana/tenant": "team-b"}),
			dash("off", map[string]any{"mto.grafana/aggregate-view": "true", "mto.grafana/disabled": "true"}),
			dash("not-view", map[string]any{"mto.grafana/aggregate-view": "yes"}),
		},
		"folders": []any{object("shop", "observability", nil, map[string]any{"title": "Shop"})},
	}
	docs := render(t, "parent.tpl", params)
	dashes := ofKind(docs, "GrafanaOrgDashboard")
	if got := sortedKeys(dashes); !reflect.DeepEqual(got, []string{"not-view", "ops-view", "platform"}) {
		t.Fatalf("dashboards %v: a disabled one is left out", got)
	}
	for name, title := range map[string]string{"platform": "Platform Dashboards", "ops-view": "Ops"} {
		spec := dashes[name]["spec"].(map[string]any)
		if got := dig(spec, "aggregatedViewOnly", "folderTitle"); got != title {
			t.Fatalf("%s view folder %v, want %q", name, got, title)
		}
		if _, ok := spec["folderRef"]; ok {
			t.Fatalf("%s: a view-only dashboard has no folderRef (the CRD refuses both)", name)
		}
	}
	exprs, _ := dig(dashes["ops-view"], "spec", "orgSelector", "matchExpressions").([]any)
	if got := exprs[0].(map[string]any); got["operator"] != "In" || !reflect.DeepEqual(got["values"], []any{"team-b"}) {
		t.Fatalf("ops-view audience %v, want team-b only", got)
	}
	if got := dig(dashes["not-view"], "spec", "folderRef", "name"); got != "folder-shop" {
		t.Fatalf("a value other than true is no view-only dashboard; got folder %v", got)
	}
}

func TestParentRendersTheViewResourceAsToday(t *testing.T) {
	cfg := withViews(t, func(av map[string]any) {
		av["mirrorManualDashboards"] = true
		av["shareUserDashboards"] = true
		av["deletionGracePeriod"] = "10m"
	})
	docs := render(t, "parent.tpl", map[string]any{"config": cfg, "tenants": tenants("team-a"), "dashboards": []any{}})
	view, ok := ofKind(docs, "GrafanaAggregatedView")["aggregated-views"]
	if !ok {
		t.Fatal("no GrafanaAggregatedView")
	}
	spec := view["spec"].(map[string]any)
	want := map[string]any{"deletionPolicy": "Retain", "deletionGracePeriod": "10m", "sourceDefaultFolderUID": "org-$(orgId)-default",
		"mirrorUnmanagedDashboards": true, "shareAuthoredDashboards": true, "minimumMemberships": float64(1), "landOnSignIn": true}
	for k, v := range want {
		if !reflect.DeepEqual(spec[k], v) {
			t.Fatalf("spec.%s = %#v, want %#v", k, spec[k], v)
		}
	}

	defaults := render(t, "parent.tpl", map[string]any{"config": helmConfig(t), "tenants": tenants("team-a"), "dashboards": []any{}})
	spec = ofKind(defaults, "GrafanaAggregatedView")["aggregated-views"]["spec"].(map[string]any)
	if spec["deletionGracePeriod"] != "5m" || spec["mirrorUnmanagedDashboards"] != false || spec["shareAuthoredDashboards"] != false {
		t.Fatalf("defaults %v", spec)
	}
}
