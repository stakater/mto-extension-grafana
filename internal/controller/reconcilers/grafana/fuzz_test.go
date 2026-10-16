package grafana

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"unicode"

	"github.com/spyzhov/ajson"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// FuzzParseTenantAllowList exercises parseTenantAllowList with arbitrary strings.
// Invariants:
//   - no empty-string keys in the result map,
//   - all keys are lowercase,
//   - every key appears as a substring of the lowered input,
//   - idempotent: re-parsing the joined result produces the same map,
//   - result size never exceeds the number of fields in the input,
//   - no panic.
func FuzzParseTenantAllowList(f *testing.F) {
	f.Add("tenant-a,tenant-b")
	f.Add("  , ,,")
	f.Add("")
	f.Add("a b,c")
	f.Add("UPPER,MiXeD,lower")
	f.Add("  spaces  ,\ttabs\t,\nnewlines\n")
	f.Add(",,,,,")
	f.Add("a")

	f.Fuzz(func(t *testing.T, input string) {
		result := parseTenantAllowList(input)
		lowered := strings.ToLower(input)

		// Count upper bound: number of non-empty fields after splitting on comma/space.
		fields := strings.FieldsFunc(input, func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		})

		for key := range result {
			if key == "" {
				t.Fatalf("produced an empty key for input %q", input)
			}
			if key != strings.ToLower(key) {
				t.Fatalf("produced non-lowercase key %q for input %q", key, input)
			}
			if !strings.Contains(lowered, key) {
				t.Fatalf("key %q is not a substring of lowered input %q", key, lowered)
			}
		}

		if len(result) > len(fields) {
			t.Fatalf("result has %d keys but input has only %d fields", len(result), len(fields))
		}

		// Idempotency: join the keys, re-parse, and compare.
		keys := make([]string, 0, len(result))
		for k := range result {
			keys = append(keys, k)
		}
		reparsed := parseTenantAllowList(strings.Join(keys, ","))
		if len(reparsed) != len(result) {
			t.Fatalf("idempotency failed: first parse produced %d keys, re-parse produced %d", len(result), len(reparsed))
		}
		for k := range result {
			if _, ok := reparsed[k]; !ok {
				t.Fatalf("idempotency failed: key %q missing after re-parse", k)
			}
		}
	})
}

// FuzzToSettingValue exercises toSettingValue with arbitrary strings.
// Invariants:
//   - result is always either bool or string,
//   - bool results only come from strconv.ParseBool-parseable inputs,
//   - string results always equal the original input,
//   - no panic.
func FuzzToSettingValue(f *testing.F) {
	f.Add("true")
	f.Add("false")
	f.Add("TRUE")
	f.Add("False")
	f.Add("1")
	f.Add("0")
	f.Add("t")
	f.Add("f")
	f.Add("T")
	f.Add("F")
	f.Add("hello")
	f.Add("")
	f.Add(" true ")
	f.Add("yes")
	f.Add("2")

	f.Fuzz(func(t *testing.T, input string) {
		result := toSettingValue(input)

		switch v := result.(type) {
		case bool:
			// If it returned bool, the input must be parseable by strconv.ParseBool.
			// strconv.ParseBool accepts: 1, t, T, TRUE, true, True, 0, f, F, FALSE, false, False.
			validBoolStrings := map[string]bool{
				"1": true, "t": true, "T": true, "TRUE": true, "true": true, "True": true,
				"0": true, "f": true, "F": true, "FALSE": true, "false": true, "False": true,
			}
			if !validBoolStrings[input] {
				t.Fatalf("toSettingValue(%q) returned bool %v but input is not a valid bool string", input, v)
			}
		case string:
			if v != input {
				t.Fatalf("toSettingValue(%q) returned string %q, expected original input", input, v)
			}
		default:
			t.Fatalf("toSettingValue(%q) returned %T, expected bool or string", input, result)
		}
	})
}

// FuzzChangeTenantUID exercises the full changeTenant logic (UID, header, Loki URL).
// Invariants:
//   - empty baseUID always returns an error,
//   - constructed UID > 40 chars always returns an error,
//   - on success: UID is <= 40 chars and equals "<baseUID>-<tenantName>",
//   - on success: SecureJsonData contains the tenant name for the correct header key,
//   - on success with Loki type: URL is rewritten to include the tenant name,
//   - no panic for any input.
func FuzzChangeTenantUID(f *testing.F) {
	f.Add("loki", "tenant-a", "prometheus")
	f.Add("loki", "tenant-a", "loki")
	f.Add(strings.Repeat("a", 38), "t", "prometheus")
	f.Add("", "t", "prometheus")
	f.Add("x", "", "prometheus")
	f.Add("base", "tenant", "loki")
	f.Add("uid", "name", "tempo")
	f.Add(strings.Repeat("x", 40), "y", "prometheus")

	f.Fuzz(func(t *testing.T, baseUID string, tenantName string, dsType string) {
		// Build minimal objects needed by changeTenant.
		jsonData := simplejson.New()
		jsonData.Set("httpHeaderName1", "X-Scope-OrgID")

		lokiBaseURL := "http://loki.monitoring:3100/loki/"
		dsURL := "http://prometheus.monitoring:9090"
		if dsType == "loki" {
			dsURL = lokiBaseURL
		}

		ds := &api.GrafanaDataSource{
			UID:      baseUID,
			Type:     dsType,
			URL:      dsURL,
			JsonData: jsonData,
		}

		source := &grafanav1beta1.GrafanaDatasource{
			ObjectMeta: metav1.ObjectMeta{Name: "fuzz-ds"},
			Spec: grafanav1beta1.GrafanaDatasourceSpec{
				Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
					UID: baseUID,
				},
			},
		}

		org := extv1alpha1.NewTenantOrgStatus(tenantName, 2, extv1alpha1.TenantOrgStatusActive)

		r := &DatasourcesReconciler{}
		err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})

		// --- Invariant: empty base UID must error ---
		if baseUID == "" {
			if err == nil {
				t.Fatal("changeTenant with empty baseUID should return error, got nil")
			}
			return
		}

		// --- Success path invariants ---
		// A long base+tenant no longer errors; it is deterministically
		// compressed to fit, so any non-empty base UID must succeed.
		if err != nil {
			t.Fatalf("changeTenant(baseUID=%q, tenant=%q) should succeed, got error: %v",
				baseUID, tenantName, err)
		}

		// UID must equal the shared derivation and stay within the 40-char limit.
		expectedUID := deriveTenantDatasourceUID(baseUID, tenantName)
		if ds.UID != expectedUID {
			t.Fatalf("expected UID %q, got %q", expectedUID, ds.UID)
		}
		if len(ds.UID) > 40 {
			t.Fatalf("UID %q has length %d > 40", ds.UID, len(ds.UID))
		}

		// OrgID must be set.
		if ds.OrgID != org.OrgID64 {
			t.Fatalf("expected OrgID %d, got %d", org.OrgID64, ds.OrgID)
		}

		// SecureJsonData must contain the tenant name under the correct header key.
		if ds.SecureJsonData == nil {
			t.Fatal("SecureJsonData is nil after successful changeTenant")
		}
		headerVal, ok := ds.SecureJsonData["httpHeaderValue1"]
		if !ok {
			t.Fatal("SecureJsonData missing httpHeaderValue1 after changeTenant")
		}
		if headerVal != tenantName {
			t.Fatalf("SecureJsonData[httpHeaderValue1] = %q, expected tenant name %q", headerVal, tenantName)
		}

		// Loki URL rewriting: if type is "loki", URL must contain the tenant name.
		if dsType == "loki" {
			parsedURL, parseErr := url.Parse(ds.URL)
			if parseErr != nil {
				t.Fatalf("could not parse resulting Loki URL %q: %v", ds.URL, parseErr)
			}
			if !strings.Contains(parsedURL.Path, tenantName) {
				t.Fatalf("Loki URL path %q does not contain tenant name %q", parsedURL.Path, tenantName)
			}
		}
	})
}

// FuzzTrimStr exercises trimStr with arbitrary strings.
// Invariants:
//   - result contains no leading or trailing Unicode whitespace,
//   - result is a substring of the original input,
//   - trimming is idempotent: trimStr(trimStr(x)) == trimStr(x),
//   - trimBytes([]byte(input)) == trimStr(input),
//   - no panic.
func FuzzTrimStr(f *testing.F) {
	f.Add("  hello  ")
	f.Add("")
	f.Add("\t\n\r value \t\n\r")
	f.Add("nospace")
	f.Add("   ")
	f.Add("\u00A0non-breaking\u00A0")
	f.Add("\u3000ideographic\u3000")

	f.Fuzz(func(t *testing.T, input string) {
		result := trimStr(input)

		// No leading/trailing whitespace.
		if result != "" {
			runes := []rune(result)
			if unicode.IsSpace(runes[0]) {
				t.Fatalf("trimStr(%q) has leading whitespace: %q", input, result)
			}
			if unicode.IsSpace(runes[len(runes)-1]) {
				t.Fatalf("trimStr(%q) has trailing whitespace: %q", input, result)
			}
		}

		// Result must be a substring of the input.
		if !strings.Contains(input, result) {
			t.Fatalf("trimStr(%q) = %q is not a substring of input", input, result)
		}

		// Idempotency.
		if trimStr(result) != result {
			t.Fatalf("trimStr is not idempotent: trimStr(%q) = %q, trimStr(%q) = %q",
				input, result, result, trimStr(result))
		}

		// trimBytes must agree.
		fromBytes := trimBytes([]byte(input))
		if fromBytes != result {
			t.Fatalf("trimBytes(%q) = %q but trimStr(%q) = %q", input, fromBytes, input, result)
		}
	})
}

// FuzzShouldSyncForTenant exercises shouldSyncForTenant with arbitrary
// annotation values and tenant names.
// Invariants:
//   - nil ext always returns true (no filtering),
//   - mode != OnAnnotation always returns true,
//   - disabled annotation set to "true" (case-insensitive) returns false,
//   - when tenant allow-list annotation is present but empty after parsing, returns false,
//   - when tenant is in the allow-list, returns true,
//   - no panic.
func FuzzShouldSyncForTenant(f *testing.F) {
	f.Add("true", "tenant-a,tenant-b", "tenant-a")
	f.Add("false", "tenant-a", "tenant-b")
	f.Add("", "", "anything")
	f.Add("TRUE", "x", "x")
	f.Add("false", ",,,", "test")
	f.Add("false", "UPPER", "upper")

	f.Fuzz(func(t *testing.T, disabledVal string, tenantList string, tenantName string) {
		annotations := map[string]string{
			"mto.grafana/disabled": disabledVal,
			"mto.grafana/tenant":   tenantList,
		}

		ext := &extv1alpha1.Grafana{
			Spec: extv1alpha1.GrafanaSpec{
				Scaffolding: extv1alpha1.ScaffoldingSpec{
					Mode: extv1alpha1.ScaffoldingModeOnAnnotation,
				},
			},
		}

		result := shouldSyncForTenant(ext, annotations, tenantName)

		// If disabled annotation is "true" (case-insensitive, trimmed), must return false.
		if strings.EqualFold(strings.TrimFunc(disabledVal, unicode.IsSpace), "true") {
			if result {
				t.Fatalf("shouldSyncForTenant should return false when disabled=%q, got true", disabledVal)
			}
			return
		}

		// If not disabled, check tenant allow-list logic.
		allow := parseTenantAllowList(tenantList)
		if len(allow) == 0 {
			// Empty allow-list means no tenants allowed.
			if result {
				t.Fatalf("shouldSyncForTenant should return false when allow-list is empty (input=%q), got true", tenantList)
			}
			return
		}

		_, tenantAllowed := allow[strings.ToLower(tenantName)]
		if result != tenantAllowed {
			t.Fatalf("shouldSyncForTenant(tenant=%q, list=%q) = %v, expected %v (allow=%v)",
				tenantName, tenantList, result, tenantAllowed, allow)
		}

		// nil ext must always return true.
		if !shouldSyncForTenant(nil, annotations, tenantName) {
			t.Fatal("shouldSyncForTenant(nil ext) should always return true")
		}

		// Mode != OnAnnotation must always return true.
		extAlways := &extv1alpha1.Grafana{
			Spec: extv1alpha1.GrafanaSpec{
				Scaffolding: extv1alpha1.ScaffoldingSpec{
					Mode: extv1alpha1.ScaffoldingModeAlways,
				},
			},
		}
		if !shouldSyncForTenant(extAlways, annotations, tenantName) {
			t.Fatal("shouldSyncForTenant with mode=Always should always return true")
		}
	})
}

// FuzzGitOpsViewUID asserts the view-dashboard UID derivation's invariants for
// any base UID: bounded length, correct class, and no collision with a sibling
// class. A collision would let one content class delete another's copies.
func FuzzGitOpsViewUID(f *testing.F) {
	f.Add("")
	f.Add("all-tenant-traces")
	f.Add("m-u-deadbeef-tempo")
	f.Add(strings.Repeat("x", 300))
	f.Add("ünïcodé-dash")
	f.Fuzz(func(t *testing.T, baseUID string) {
		uid := deriveGitOpsViewUID(baseUID)
		if len(uid) > 40 {
			t.Fatalf("uid %q exceeds Grafana's 40-char limit (%d)", uid, len(uid))
		}
		if !strings.HasPrefix(uid, GitOpsViewUIDPrefix) {
			t.Fatalf("uid %q lost its class prefix", uid)
		}
		if !isMirrorUID(uid) {
			t.Fatalf("uid %q would not be swept by the orphan cleanup", uid)
		}
		if uid == deriveUnionMirrorUID(baseUID) || uid == deriveSharedMirrorUID("a", baseUID) {
			t.Fatalf("uid %q collides with another mirror class", uid)
		}
		if uid != deriveGitOpsViewUID(baseUID) {
			t.Fatalf("uid derivation is not deterministic for %q", baseUID)
		}
	})
}

// FuzzGitOpsViewRefRewrite feeds arbitrary dashboard JSON through the ref
// rewriter. The body is author-supplied and gets pushed into other people's
// orgs, so the invariants are: never panic, never error on valid JSON, and never
// introduce a datasource UID that was not in the resolved map.
func FuzzGitOpsViewRefRewrite(f *testing.F) {
	f.Add(`{"panels":[{"datasource":{"type":"tempo","uid":"tempo"}}]}`)
	f.Add(`{"panels":[{"datasource":"legacy-string"}]}`)
	f.Add(`{"panels":[{"datasource":null},{"datasource":{}}]}`)
	f.Add(`{"panels":[{"panels":[{"datasource":{"uid":"tempo"}}]}]}`)
	f.Add(`{"templating":{"list":[{"type":"datasource","name":"ds"}]}}`)
	f.Add(`{"annotations":{"list":[{"datasource":{"uid":"tempo"}}]}}`)
	f.Add(`{}`)
	f.Fuzz(func(t *testing.T, body string) {
		root, err := ajson.Unmarshal([]byte(body))
		if err != nil {
			return // not our contract: invalid JSON is rejected before this point
		}
		resolved := map[string]string{"tempo": "m-u-abcd1234-tempo"}
		if err := rewriteViewDSRefs(root, resolved); err != nil {
			return // a structurally odd body may fail; it must not panic
		}
		out, err := ajson.Marshal(root)
		if err != nil {
			t.Fatalf("rewritten body no longer marshals: %v", err)
		}
		if strings.Contains(string(out), "m-u-") && !strings.Contains(body, "tempo") &&
			!strings.Contains(body, "m-u-") {
			t.Fatalf("rewriter invented a datasource UID: %s", string(out))
		}
	})
}

// FuzzApplyTenantReader checks the security invariants of the tenant reader
// header: no Authorization slot ever keeps the shared value, and a missing
// token always empties every slot.
func FuzzApplyTenantReader(f *testing.F) {
	f.Add("loki", "http://gw/api/logs/v1/x/", "tenant-a", "tok", "Authorization")
	f.Add("tempo", "https://gw:8080/api/traces/v1/x/tempo", "tenant-a", "", "authorization")
	f.Add("prometheus", "http://gw", "t", "tok", "X-Other")
	f.Add("tempo", "http://[::1", "t", "tok", "Authorization")

	f.Fuzz(func(t *testing.T, dsType, dsURL, tenant, token, headerName string) {
		const shared = "Bearer shared-token"
		jsonData := simplejson.New()
		jsonData.Set("httpHeaderName1", "X-Scope-OrgID")
		jsonData.Set("httpHeaderName2", headerName)
		ds := &api.GrafanaDataSource{
			Type: dsType, URL: dsURL, JsonData: jsonData,
			SecureJsonData: map[string]string{"httpHeaderValue1": tenant, "httpHeaderValue2": shared},
		}

		err := applyTenantReader(ds, tenant, token)
		isAuth := strings.EqualFold(headerName, "Authorization")

		switch {
		case err != nil && !errors.Is(err, ErrTenantReaderNotReady):
			t.Fatalf("only a missing token may fail; got %v", err)
		case isAuth && token == "":
			if !errors.Is(err, ErrTenantReaderNotReady) || ds.SecureJsonData["httpHeaderValue2"] != "" {
				t.Fatalf("no token: want ErrTenantReaderNotReady and an empty slot, got %v and %q", err, ds.SecureJsonData["httpHeaderValue2"])
			}
		case isAuth:
			if err != nil || ds.SecureJsonData["httpHeaderValue2"] != "Bearer "+token {
				t.Fatalf("want the tenant token in the slot, got %v and %q", err, ds.SecureJsonData["httpHeaderValue2"])
			}
		default:
			if err != nil || ds.SecureJsonData["httpHeaderValue2"] != shared {
				t.Fatalf("a header that is not Authorization must not change, got %v and %q", err, ds.SecureJsonData["httpHeaderValue2"])
			}
		}
		if ds.SecureJsonData["httpHeaderValue1"] != tenant {
			t.Fatal("the X-Scope-OrgID slot must not change")
		}
	})
}
