package render

import (
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// securePath is the CRD's pattern for a valuesFrom targetPath.
var securePath = regexp.MustCompile(`^secureJsonData\.[A-Za-z0-9_]+$`)

// datasourcesConfig returns the "datasources" part of a config, to edit.
func datasourcesConfig(t *testing.T, cfg map[string]any) map[string]any {
	t.Helper()
	ds, ok := cfg["datasources"].(map[string]any)
	if !ok {
		t.Fatalf("config datasources is %T, not an object", cfg["datasources"])
	}
	return ds
}

// withTokens is the kind demo's config with reader tokens on.
func withTokens(t *testing.T) map[string]any {
	t.Helper()
	cfg := helmConfig(t)
	datasourcesConfig(t, cfg)["readerTokens"] = map[string]any{"enabled": true, "audience": "mto-gateways", "expirationSeconds": 900}
	return cfg
}

// secureKeys returns the secure key of every valuesFrom entry of a rendered
// data source, in order. It fails on a path the CRD refuses and on a key
// named twice: valuesFrom is a list keyed by targetPath.
func secureKeys(t *testing.T, ds map[string]any) []string {
	t.Helper()
	values, _ := dig(ds, "spec", "valuesFrom").([]any)
	keys := make([]string, 0, len(values))
	for _, v := range values {
		entry, _ := v.(map[string]any)
		path, ok := entry["targetPath"].(string)
		if !ok || !securePath.MatchString(path) {
			t.Fatalf("targetPath %v doesn't match the CRD's %s", entry["targetPath"], securePath)
		}
		key := strings.TrimPrefix(path, "secureJsonData.")
		for _, k := range keys {
			if k == key {
				t.Fatalf("two valuesFrom entries fill %s", key)
			}
		}
		keys = append(keys, key)
	}
	return keys
}

// tokenSource returns the serviceAccountToken entry of a rendered data source
// and the secure key it fills, or nil.
func tokenSource(t *testing.T, ds map[string]any) (map[string]any, string) {
	t.Helper()
	keys := secureKeys(t, ds)
	values, _ := dig(ds, "spec", "valuesFrom").([]any)
	for i, v := range values {
		entry, _ := v.(map[string]any)
		if src, ok := dig(entry, "valueFrom", "serviceAccountToken").(map[string]any); ok {
			if entry["prefix"] != "Bearer " {
				t.Fatalf("prefix %q, want \"Bearer \"", entry["prefix"])
			}
			return src, keys[i]
		}
	}
	return nil, ""
}

func tempo(jsonData map[string]any) map[string]any {
	return datasource("tempo", nil, map[string]any{"uid": "tempo", "name": "Tempo", "type": "tempo", "jsonData": jsonData})
}

func TestTenantRendersNoReaderWithoutReaderTokens(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		edit func(ds map[string]any)
	}{
		{name: "off", edit: func(ds map[string]any) {
			ds["readerTokens"] = map[string]any{"enabled": false, "audience": "mto-gateways", "expirationSeconds": 900}
		}},
		// The config of a chart from before reader tokens.
		{name: "no_reader_tokens_key", edit: func(ds map[string]any) { delete(ds, "readerTokens") }},
		{name: "on_without_an_audience", edit: func(ds map[string]any) { ds["readerTokens"] = map[string]any{"enabled": true} }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := helmConfig(t)
			tc.edit(datasourcesConfig(t, cfg))
			docs := render(t, "tenant.tpl", map[string]any{"config": cfg, "tenant": "team-a",
				"datasources": []any{tempo(map[string]any{"httpHeaderName1": "X-Scope-OrgID"})}})
			if n := len(ofKind(docs, "ServiceAccount")); n != 0 {
				t.Fatalf("%d ServiceAccounts with reader tokens off", n)
			}
			sources := ofKind(docs, "GrafanaOrgDatasource")
			if len(sources) != 1 {
				t.Fatalf("data sources %v, want one", sortedKeys(sources))
			}
			for _, ds := range sources {
				if src, _ := tokenSource(t, ds); src != nil {
					t.Fatalf("a token source with reader tokens off: %v", src)
				}
				if got := dig(ds, "spec", "datasource", "jsonData"); !reflect.DeepEqual(got, map[string]any{"httpHeaderName1": "X-Scope-OrgID"}) {
					t.Fatalf("jsonData %v changed", got)
				}
			}
		})
	}
}

func TestTenantRendersItsOwnReaderAndToken(t *testing.T) {
	t.Parallel()
	cfg := withTokens(t)
	readers := map[string]string{}
	for _, tenant := range []string{"team-a", "team-b"} {
		docs := render(t, "tenant.tpl", map[string]any{"config": cfg, "tenant": tenant,
			"datasources": []any{tempo(map[string]any{"httpHeaderName1": "X-Scope-OrgID"})}})
		accounts := ofKind(docs, "ServiceAccount")
		sa, ok := accounts["grafana-reader-"+tenant]
		if !ok || len(accounts) != 1 {
			t.Fatalf("%s: ServiceAccounts %v", tenant, sortedKeys(accounts))
		}
		if got := dig(sa, "metadata", "annotations", "grafana.stakater.com/token-audiences"); got != "mto-gateways" {
			t.Fatalf("%s: consent annotation %v", tenant, got)
		}
		if sa["automountServiceAccountToken"] != false || dig(sa, "metadata", "namespace") != "observability" {
			t.Fatalf("%s: the reader must be in the Grafana's namespace and mount no token: %v", tenant, sa)
		}
		sources := ofKind(docs, "GrafanaOrgDatasource")
		if len(sources) != 1 {
			t.Fatalf("%s: data sources %v", tenant, sortedKeys(sources))
		}
		for _, ds := range sources {
			src, key := tokenSource(t, ds)
			// YAML numbers come back as int or float64: compare their text.
			if src["name"] != "grafana-reader-"+tenant || src["audience"] != "mto-gateways" ||
				fmt.Sprint(src["expirationSeconds"]) != "900" || len(src) != 3 || key != "httpHeaderValue2" {
				t.Fatalf("%s: token source %v in %s", tenant, src, key)
			}
			if got := dig(ds, "spec", "datasource", "jsonData", "httpHeaderName2"); got != "Authorization" {
				t.Fatalf("%s: header name %v", tenant, got)
			}
			readers[tenant] = src["name"].(string)
		}
	}
	if readers["team-a"] == readers["team-b"] {
		t.Fatalf("two tenants share the reader %s", readers["team-a"])
	}
}

func TestTenantPutsTheTokenInTheRightHeaderSlot(t *testing.T) {
	t.Parallel()
	const x = "X-Scope-OrgID"
	authorization, empty := "Authorization", ""
	tests := []struct {
		name string
		// tenantHeader replaces the chart's X-Scope-OrgID when not nil.
		tenantHeader *string
		jsonData     map[string]any
		// want is the token's slot, tenant the tenant's, and added whether
		// the template names Authorization in the token's slot itself.
		want, tenant string
		added        bool
	}{
		{name: "the_next_slot", jsonData: map[string]any{"httpHeaderName1": x}, want: "2", tenant: "1", added: true},
		// Grafana stops reading at the first slot without a name: a slot
		// past the gap would never be sent.
		{name: "the_first_gap", jsonData: map[string]any{"httpHeaderName1": x, "httpHeaderName7": "X-Other"},
			want: "2", tenant: "1", added: true},
		{name: "a_gap_before_the_tenant", jsonData: map[string]any{"httpHeaderName2": x}, want: "1", tenant: "2", added: true},
		{name: "a_slot_with_an_empty_name_is_free", jsonData: map[string]any{"httpHeaderName1": x, "httpHeaderName2": ""},
			want: "2", tenant: "1", added: true},
		{name: "a_slot_that_names_authorization_already", jsonData: map[string]any{"httpHeaderName3": x,
			"httpHeaderName5": "authorization"}, want: "5", tenant: "3"},
		{name: "authorization_in_a_slot_grafana_never_reads", jsonData: map[string]any{"httpHeaderName1": x,
			"httpHeaderNameX": "Authorization"}, want: "2", tenant: "1", added: true},
		{name: "authorization_in_a_slot_the_crd_refuses", jsonData: map[string]any{"httpHeaderName1": x,
			"httpHeaderName-1": "Authorization"}, want: "2", tenant: "1", added: true},
		{name: "authorization_in_slot_zero", jsonData: map[string]any{"httpHeaderName1": x,
			"httpHeaderName0": "Authorization"}, want: "2", tenant: "1", added: true},
		// The chart refuses this at install; the template still keeps the
		// two values apart.
		{name: "the_tenant_header_is_authorization", tenantHeader: &authorization,
			jsonData: map[string]any{"httpHeaderName1": "Authorization"}, want: "2", tenant: "1", added: true},
		// No tenant header makes the slot without a name the tenant's: it
		// looks free, and still is not the token's.
		{name: "the_tenant_header_is_empty", tenantHeader: &empty,
			jsonData: map[string]any{"httpHeaderName1": ""}, want: "2", tenant: "1", added: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := withTokens(t)
			if tc.tenantHeader != nil {
				datasourcesConfig(t, cfg)["tenantHeader"] = *tc.tenantHeader
			}
			upstream := maps.Clone(tc.jsonData)
			docs := render(t, "tenant.tpl", map[string]any{"config": cfg, "tenant": "team-a", "datasources": []any{tempo(tc.jsonData)}})
			if !reflect.DeepEqual(tc.jsonData, upstream) {
				t.Fatalf("the render changed the upstream jsonData to %v", tc.jsonData)
			}
			sources := ofKind(docs, "GrafanaOrgDatasource")
			if len(sources) != 1 {
				t.Fatalf("data sources %v, want one", sortedKeys(sources))
			}
			for _, ds := range sources {
				_, key := tokenSource(t, ds)
				if key != "httpHeaderValue"+tc.want {
					t.Fatalf("token in %q, want slot %s", key, tc.want)
				}
				if keys := secureKeys(t, ds); !reflect.DeepEqual(keys, []string{"httpHeaderValue" + tc.tenant, key}) {
					t.Fatalf("secure keys %v, want the tenant in slot %s and the token in slot %s", keys, tc.tenant, tc.want)
				}
				wantJSON := maps.Clone(upstream)
				if tc.added {
					wantJSON["httpHeaderName"+tc.want] = "Authorization"
				}
				if got := dig(ds, "spec", "datasource", "jsonData"); !reflect.DeepEqual(got, wantJSON) {
					t.Fatalf("jsonData %v, want %v", got, wantJSON)
				}
			}
		})
	}
}

func TestTenantWithReaderTokensRendersOnTemplateOperatorsDryRun(t *testing.T) {
	t.Parallel()
	docs := render(t, "tenant.tpl", map[string]any{"config": withTokens(t), "tenant": "test-value", "datasources": []any{}})
	if _, ok := ofKind(docs, "ServiceAccount")["grafana-reader-test-value"]; !ok {
		t.Fatalf("no reader in the dry run: %d documents", len(docs))
	}
}

func TestChartReaderTokenValues(t *testing.T) {
	t.Parallel()
	const (
		rbacList  = "resources: [\"configmaps\", \"serviceaccounts\"]\n    verbs: [\"list\"]"
		rbacWrite = "resources: [\"configmaps\", \"serviceaccounts\"]\n    verbs: [\"get\", \"list\", \"watch\", \"create\", \"update\", \"patch\", \"delete\"]"
	)
	tests := []struct {
		name    string
		sets    []string
		want    []string
		wantErr string
	}{
		// Template Operator keeps listing ServiceAccounts once an instance
		// rendered one: its rules must outlive the option.
		{name: "off_by_default_and_template_operator_keeps_the_service_accounts",
			want: []string{rbacList, rbacWrite, `"readerTokens":{"audience":"","enabled":false,"expirationSeconds":3600}`}},
		{name: "on", sets: []string{"datasources.readerTokens.enabled=true", "datasources.readerTokens.audience=mto-gateways"},
			want: []string{rbacList, rbacWrite, `"readerTokens":{"audience":"mto-gateways","enabled":true,"expirationSeconds":3600}`}},
		{name: "on_needs_an_audience", sets: []string{"datasources.readerTokens.enabled=true"},
			wantErr: "datasources.readerTokens.audience must name the audience"},
		{name: "a_lifetime_under_ten_minutes", sets: []string{"datasources.readerTokens.expirationSeconds=60"},
			wantErr: "expirationSeconds"},
		{name: "a_misspelled_option", sets: []string{"datasources.readerTokens.audiences=x"},
			// The schema refuses it. Helm words a schema error differently
			// from version to version, so only the parts every version
			// prints are compared, here and for two_audiences.
			wantErr: "audiences"},
		// A comma separates audiences in the operator's flag and in the
		// ServiceAccount's annotation: such an audience is never allowed.
		{name: "two_audiences", sets: []string{`datasources.readerTokens.audience=a\,b`},
			wantErr: "oes not match pattern"},
		{name: "on_with_authorization_as_the_tenant_header",
			sets: []string{"datasources.readerTokens.enabled=true", "datasources.readerTokens.audience=mto-gateways",
				"datasources.tenantHeader=authorization"},
			wantErr: "datasources.tenantHeader can't be Authorization when readerTokens is enabled"},
		{name: "off_with_authorization_as_the_tenant_header", sets: []string{"datasources.tenantHeader=Authorization"},
			want: []string{`"tenantHeader":"Authorization"`}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := helmTemplate(tc.sets...)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(out, tc.wantErr) {
					t.Fatalf("want error %q, got %v\n%s", tc.wantErr, err, out)
				}
				return
			}
			if err != nil {
				t.Fatalf("helm template: %v\n%s", err, out)
			}
			for _, w := range tc.want {
				if !strings.Contains(out, w) {
					t.Fatalf("output lacks %q", w)
				}
			}
		})
	}
}

func TestTenantNamesTheUpstreamDatasourceForItsSecureValues(t *testing.T) {
	t.Parallel()
	slot := map[string]any{"httpHeaderName1": "X-Scope-OrgID"}
	secret := map[string]any{"targetPath": "secureJsonData.password",
		"valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "pg-creds", "key": "PASSWORD"}}}
	withValuesFrom := datasource("with-values-from", nil, map[string]any{"uid": "a", "name": "A", "type": "postgres", "jsonData": slot})
	withValuesFrom["spec"].(map[string]any)["valuesFrom"] = []any{secret}
	tests := []struct {
		name     string
		upstream map[string]any
		wantRef  any
	}{
		{name: "inline_secure_values", upstream: datasource("with-inline", nil, map[string]any{"uid": "a", "name": "A", "type": "postgres",
			"jsonData": slot, "secureJsonData": map[string]any{"password": "${PASSWORD}"}}), wantRef: "with-inline"},
		{name: "values_from", upstream: withValuesFrom, wantRef: "with-values-from"},
		{name: "neither_names_nothing", upstream: datasource("plain", nil, map[string]any{"uid": "a", "name": "A", "type": "postgres",
			"jsonData": slot})},
		{name: "empty_secure_values_name_nothing", upstream: datasource("empty", nil, map[string]any{"uid": "a", "name": "A",
			"type": "postgres", "jsonData": slot, "secureJsonData": map[string]any{}})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			docs := render(t, "tenant.tpl", map[string]any{"config": helmConfig(t), "tenant": "team-a", "datasources": []any{tc.upstream}})
			sources := ofKind(docs, "GrafanaOrgDatasource")
			if len(sources) != 1 {
				t.Fatalf("data sources %v", sortedKeys(sources))
			}
			for _, ds := range sources {
				if got := dig(ds, "spec", "grafanaDatasourceRef", "name"); got != tc.wantRef {
					t.Fatalf("grafanaDatasourceRef %v, want %v", got, tc.wantRef)
				}
				if raw := fmt.Sprint(ds); strings.Contains(raw, "PASSWORD") || strings.Contains(raw, "pg-creds") {
					t.Fatalf("the copy holds a part of the upstream secure values: %s", raw)
				}
			}
		})
	}
}

func TestTenantMakesNoCopyOfALokiWhoseURLComesFromValuesFrom(t *testing.T) {
	t.Parallel()
	slot := map[string]any{"httpHeaderName1": "X-Scope-OrgID"}
	urlFrom := func(target string) []any {
		return []any{map[string]any{"targetPath": target,
			"valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "loki-creds", "key": "HOST"}}}}
	}
	upstream := func(kind, url string, valuesFrom []any) map[string]any {
		u := datasource("logs", nil, map[string]any{"uid": "a", "name": "A", "type": kind, "url": url, "jsonData": slot})
		if valuesFrom != nil {
			u["spec"].(map[string]any)["valuesFrom"] = valuesFrom
		}
		return u
	}
	tests := []struct {
		name     string
		upstream map[string]any
		wantURL  any
	}{
		// urlParse refuses this url: without the rule the tenant renders nothing.
		{name: "loki_with_a_placeholder_in_the_host", upstream: upstream("loki", "http://${HOST}:3100/loki/main", urlFrom("url"))},
		{name: "loki_with_the_whole_url_from_a_secret", upstream: upstream("loki", "${HOST}", urlFrom("url"))},
		{name: "loki_with_another_target_keeps_its_copy",
			upstream: upstream("loki", "http://loki:3100/loki/main", urlFrom("secureJsonData.password")), wantURL: "http://loki:3100/loki/team-a/"},
		{name: "another_type_keeps_its_copy_and_its_placeholder",
			upstream: upstream("tempo", "http://${HOST}:3200", urlFrom("url")), wantURL: "http://${HOST}:3200"},
		{name: "a_values_from_entry_that_is_no_object_is_passed_over",
			upstream: upstream("loki", "http://loki:3100/loki/main", []any{"text"}), wantURL: "http://loki:3100/loki/team-a/"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			docs := render(t, "tenant.tpl", map[string]any{"config": helmConfig(t), "tenant": "team-a", "datasources": []any{tc.upstream}})
			if len(ofKind(docs, "GrafanaOrganization")) != 1 {
				t.Fatal("the tenant's organization must render whatever its data sources hold")
			}
			sources := ofKind(docs, "GrafanaOrgDatasource")
			if tc.wantURL == nil {
				if len(sources) != 0 {
					t.Fatalf("data sources %v, want none", sortedKeys(sources))
				}
				return
			}
			if len(sources) != 1 {
				t.Fatalf("data sources %v, want one", sortedKeys(sources))
			}
			for _, ds := range sources {
				if got := dig(ds, "spec", "datasource", "url"); got != tc.wantURL {
					t.Fatalf("url %v, want %v", got, tc.wantURL)
				}
			}
		})
	}
}
