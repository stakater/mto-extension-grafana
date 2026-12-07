package render

import (
	"strings"
	"testing"
)

// The copies of a dashboard and its folders carry the chart's deletion policy,
// so the operator removes them when the upstream resource goes (parity P58).
func TestParentRendersTheDeletionPolicyOfDashboardsAndFolders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		set  func(dsh map[string]any)
		want string
	}{
		{name: "the_chart_default", set: func(map[string]any) {}, want: "Delete"},
		{name: "retain", set: func(dsh map[string]any) { dsh["deletionPolicy"] = "Retain" }, want: "Retain"},
		{name: "a_config_without_the_setting_is_todays_behaviour",
			set: func(dsh map[string]any) { delete(dsh, "deletionPolicy") }, want: "Delete"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := helmConfig(t)
			dsh, ok := cfg["dashboards"].(map[string]any)
			if !ok {
				t.Fatal("no dashboards in the config")
			}
			tc.set(dsh)
			docs := render(t, "parent.tpl", map[string]any{
				"config":  cfg,
				"tenants": tenants("team-a", "team-b"),
				"dashboards": []any{object("shop", "observability", nil,
					map[string]any{"allowCrossNamespaceImport": true, "folderRef": "shop"})},
				"folders": []any{object("shop", "observability", nil, map[string]any{"title": "Shop"})},
			})
			for _, kind := range []string{"GrafanaOrgDashboard", "GrafanaOrgFolder"} {
				objs := ofKind(docs, kind)
				if len(objs) == 0 {
					t.Fatalf("no %s rendered", kind)
				}
				for name, o := range objs {
					if got := dig(o, "spec", "deletionPolicy"); got != tc.want {
						t.Fatalf("%s %s deletionPolicy %v, want %s", kind, name, got, tc.want)
					}
				}
			}
		})
	}
}

func TestChartDashboardDeletionPolicyValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		sets    []string
		want    string
		wantErr string
	}{
		{name: "default", want: `"deletionPolicy":"Delete","enabled":true`},
		{name: "retain", sets: []string{"dashboards.deletionPolicy=Retain"}, want: `"deletionPolicy":"Retain","enabled":true`},
		{name: "null_is_the_default", sets: []string{"dashboards.deletionPolicy=null"},
			want: `"deletionPolicy":"Delete","enabled":true`},
		{name: "case_matters", sets: []string{"dashboards.deletionPolicy=delete"},
			wantErr: `dashboards.deletionPolicy must be Retain or Delete, got "delete"`},
		{name: "empty_is_refused", sets: []string{"dashboards.deletionPolicy="},
			wantErr: `dashboards.deletionPolicy must be Retain or Delete, got ""`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := helmTemplate(tc.sets...)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(out, tc.wantErr) {
					t.Fatalf("want the error %q, got err=%v\n%s", tc.wantErr, err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("the config has no %s", tc.want)
			}
		})
	}
}
