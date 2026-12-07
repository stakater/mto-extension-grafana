package render

import (
	"reflect"
	"strings"
	"testing"
)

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
	t.Parallel()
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
			dash("off", map[string]any{"mto.grafana/aggregate-view": "true", "mto.grafana/disabled": " True "}),
			dash("not-view", map[string]any{"mto.grafana/aggregate-view": "yes"}),
			dash("longest-folder", map[string]any{"mto.grafana/aggregate-view": "true",
				"mto.grafana/aggregate-view-folder": strings.Repeat("f", 189)}),
			dash("folder-too-long", map[string]any{"mto.grafana/aggregate-view": "true",
				"mto.grafana/aggregate-view-folder": strings.Repeat("f", 190)}),
		},
		"folders": []any{object("shop", "observability", nil, map[string]any{"title": "Shop"})},
	}
	docs := render(t, "parent.tpl", params)
	dashes := ofKind(docs, "GrafanaOrgDashboard")
	if got := sortedKeys(dashes); !reflect.DeepEqual(got, []string{"longest-folder", "not-view", "ops-view", "platform"}) {
		t.Fatalf("dashboards %v: a disabled one and one with a folder title over 189 bytes are left out", got)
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
	t.Parallel()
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
