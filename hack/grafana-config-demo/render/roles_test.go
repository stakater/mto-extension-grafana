package render

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"

	"sigs.k8s.io/yaml"
)

// ownerRole renders the parent with one tenant and the owner pattern's role
// set to role, and returns the role of the tenant's owner entry.
func ownerRole(t *testing.T, role any) any {
	t.Helper()
	cfg := helmConfig(t)
	cfg["sso"].(map[string]any)["rolePatterns"] = map[string]any{
		"owner": map[string]any{"pattern": "tenant-{{ .Tenant }}-owners", "role": role},
	}
	docs := render(t, "parent.tpl", map[string]any{"config": cfg, "tenants": tenants("team-a"), "dashboards": []any{}})
	entries, _ := dig(ofKind(docs, "GrafanaSSOSettings")["generic-oauth"], "spec", "orgMapping", "entries").([]any)
	if len(entries) != 1 {
		t.Fatalf("entries %v, want one", entries)
	}
	entry := entries[0].(map[string]any)
	if entry["group"] != "tenant-team-a-owners" || entry["org"] != "team-a" {
		t.Fatalf("entry %v", entry)
	}
	return entry["role"]
}

// The current extension's role names are admin, editor, viewer, none and
// grafanaadmin, in lower case; the CRD's are None, Viewer, Editor and Admin.
func TestParentWritesTheCurrentExtensionsRoleNames(t *testing.T) {
	for _, tc := range []struct{ name, role, want string }{
		{"admin", "admin", "Admin"},
		{"editor", "editor", "Editor"},
		{"viewer", "viewer", "Viewer"},
		{"none", "none", "None"},
		{"the_crd_spelling_stays", "Admin", "Admin"},
		{"upper_case", "EDITOR", "Editor"},
		// GrafanaAdmin is no organization role: Grafana gives Viewer for it
		// today, and the CRD would refuse the whole resource (P18).
		{"grafanaadmin_is_viewer", "grafanaadmin", "Viewer"},
		{"grafanaadmin_in_any_case", "GrafanaAdmin", "Viewer"},
		{"an_unknown_role_reaches_the_crd_as_written", "superuser", "superuser"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ownerRole(t, tc.role); got != tc.want {
				t.Fatalf("role %q rendered %v, want %q", tc.role, got, tc.want)
			}
		})
	}
}

func TestChartChecksPatternRolesAtInstall(t *testing.T) {
	for _, tc := range []struct {
		name string
		sets []string
		want string // "" = the install is accepted
	}{
		{"the_defaults", nil, ""},
		{"lower_case", []string{"sso.rolePatterns.owner.role=admin"}, ""},
		{"none", []string{"sso.rolePatterns.viewer.role=none"}, ""},
		{"grafanaadmin", []string{"sso.rolePatterns.owner.role=grafanaadmin"}, ""},
		{"a_pattern_alone_keeps_the_default_role", []string{"sso.rolePatterns.owner.pattern=dlg-{{ .Tenant }}-owner"}, ""},
		{"unknown_role", []string{"sso.rolePatterns.owner.role=superuser"},
			`sso.rolePatterns.owner.role must be none, viewer, editor, admin or grafanaadmin, got "superuser"`},
		{"empty_role", []string{"sso.rolePatterns.owner.role="},
			`sso.rolePatterns.owner.role must be none, viewer, editor, admin or grafanaadmin, got ""`},
		{"a_new_pattern_without_a_role", []string{"sso.rolePatterns.auditor.pattern=audit-{{ .Tenant }}"},
			`sso.rolePatterns.auditor.role must be none, viewer, editor, admin or grafanaadmin, got ""`},
		{"a_pattern_that_is_no_map", []string{"sso.rolePatterns.auditor=audit"},
			"sso.rolePatterns.auditor must have a pattern and a role"},
		{"patterns_as_a_string", []string{"sso.rolePatterns=audit"}, "sso.rolePatterns must be a map"},
		{"patterns_as_a_list", []string{"sso.rolePatterns[0].role=admin"}, "sso.rolePatterns must be a map"},
		{"not_checked_with_sign_in_off_but_still_refused", []string{"sso.enabled=false", "sso.rolePatterns.owner.role=superuser"},
			"sso.rolePatterns.owner.role must be"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := helmTemplate(tc.sets...)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("helm template: %v\n%s", err, out)
				}
				return
			}
			if err == nil || !strings.Contains(out, tc.want) {
				t.Fatalf("want %q, got %v:\n%s", tc.want, err, out)
			}
		})
	}
}

// notes renders the chart's NOTES.txt with the chart's values, changed by
// edit. Helm prints the notes only on an install, which needs a cluster; the
// file uses Sprig functions only, so it renders here as Helm renders it.
func notes(t *testing.T, edit func(sso map[string]any)) string {
	t.Helper()
	values := map[string]any{}
	if err := yaml.Unmarshal([]byte(readChartFile(t, "values.yaml")), &values); err != nil {
		t.Fatalf("values.yaml: %v", err)
	}
	if edit != nil {
		edit(values["sso"].(map[string]any))
	}
	tpl, err := template.New("notes").Funcs(funcs()).Parse(readChartFile(t, "templates/NOTES.txt"))
	if err != nil {
		t.Fatalf("parsing NOTES.txt: %v", err)
	}
	var out bytes.Buffer
	if err := tpl.Execute(&out, map[string]any{"Values": values}); err != nil {
		t.Fatalf("rendering NOTES.txt: %v", err)
	}
	return out.String()
}

func readChartFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(chartDir, name))
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return string(b)
}

func setRole(pattern, role string) func(map[string]any) {
	return func(sso map[string]any) {
		sso["rolePatterns"].(map[string]any)[pattern].(map[string]any)["role"] = role
	}
}

func TestChartWarnsAboutAGrafanaAdminPatternRole(t *testing.T) {
	if out := notes(t, nil); out != "" {
		t.Fatalf("the default values must print no notes, got %q", out)
	}
	out := notes(t, setRole("owner", "GrafanaAdmin"))
	if !strings.Contains(out, "WARNING: sso.rolePatterns.owner.role is grafanaadmin") {
		t.Fatalf("no warning for the owner pattern:\n%s", out)
	}
	if strings.Count(out, "WARNING:") != 1 {
		t.Fatalf("want one warning, for the owner pattern only:\n%s", out)
	}
	off := notes(t, func(sso map[string]any) {
		setRole("owner", "grafanaadmin")(sso)
		sso["enabled"] = false
	})
	if off != "" {
		t.Fatalf("sign-in is off, so nothing gets a role; got %q", off)
	}
	gone := notes(t, func(sso map[string]any) { sso["rolePatterns"] = nil })
	if gone != "" {
		t.Fatalf("no patterns, no notes; got %q", gone)
	}
}
