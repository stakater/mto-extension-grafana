/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package grafana

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

const (
	// TenantReaderAnnotationKey set to TenantReaderOptOutValue ("false" and
	// "off" also work) on a GrafanaDatasource keeps the token from the CR in
	// every tenant's copy. Use it for a backend that is not behind a
	// tenant-aware gateway.
	TenantReaderAnnotationKey = "mto.grafana/tenant-reader"
	TenantReaderOptOutValue   = "disabled"

	authorizationHeader = "Authorization"
	headerNamePrefix    = "httpHeaderName"

	// The Tempo gateway takes the tenant from the path segment after this
	// prefix: /api/traces/v1/<tenant>/tempo.
	tempoGatewayPathPrefix = "/api/traces/v1/"
)

// ErrTenantReaderNotReady means the tenant has no reader token. Its copies are
// written with an empty Authorization value: a shared token stored from before
// must leave the org, and must never stand in for the tenant's own token.
var ErrTenantReaderNotReady = errors.New("tenant reader token not ready")

// tenantReaderAnnotationValues are the annotation values that the operator
// knows. Any other value keeps the tenant reader on, and is logged.
var tenantReaderAnnotationValues = map[string]bool{
	TenantReaderOptOutValue: true, "false": true, "off": true,
	"enabled": false, "true": false, "on": false,
}

// tenantReaderPolicy decides, for one reconcile, whether the tenant reader
// token replaces the token from the CR in a data source, and which token each
// tenant has. The zero value means spec.tenantReaders is off.
type tenantReaderPolicy struct {
	enabled bool
	tokens  extv1alpha1.TenantReaderTokens
}

// tenantReaderPolicyFor returns the policy of this reconcile. vars may be nil
// when the caller needs only applies.
func tenantReaderPolicyFor(ext *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) tenantReaderPolicy {
	if ext == nil || !ext.Spec.TenantReadersEnabled() {
		return tenantReaderPolicy{}
	}
	policy := tenantReaderPolicy{enabled: true}
	if vars != nil {
		policy.tokens = vars.TenantReaderTokens
	}
	return policy
}

// applies reports whether the tenant reader token replaces the token from the
// CR in this data source.
func (p tenantReaderPolicy) applies(source *grafanav1beta1.GrafanaDatasource) bool {
	return p.enabled && !tenantReaderOptedOut(source)
}

// token returns the tenant's reader token, or "" when the tenant has none.
func (p tenantReaderPolicy) token(tenant string) string {
	return p.tokens[tenant]
}

func tenantReaderOptedOut(source *grafanav1beta1.GrafanaDatasource) bool {
	return tenantReaderAnnotationValues[tenantReaderAnnotation(source)]
}

func tenantReaderAnnotation(source *grafanav1beta1.GrafanaDatasource) string {
	return strings.ToLower(strings.TrimSpace(source.GetAnnotations()[TenantReaderAnnotationKey]))
}

// unknownTenantReaderAnnotation reports a value that keeps the reader on only
// because the operator does not know it, for example a typo of "disabled".
func unknownTenantReaderAnnotation(source *grafanav1beta1.GrafanaDatasource) bool {
	value := tenantReaderAnnotation(source)
	_, known := tenantReaderAnnotationValues[value]
	return value != "" && !known
}

// tenantReaderWarnings lists what an admin must check in a GrafanaDatasource
// while tenant readers are on. The operator still writes the data source.
// tempoURLWarnings checks the Tempo URL, which needs the built model.
func tenantReaderWarnings(source *grafanav1beta1.GrafanaDatasource) []string {
	if source.Spec.Datasource == nil {
		return nil
	}
	var warnings []string
	values, err := secureValuesOf(source)
	if err != nil {
		warnings = append(warnings, err.Error())
	}
	if tenantReaderOptedOut(source) {
		// The opt-out keeps the token from the CR, and every tenant org gets it.
		if shared := values.list(isTenantHeader); len(shared) > 0 {
			warnings = append(warnings, fmt.Sprintf("opted out of tenant readers (annotation %s: %s): every tenant org gets the secure values %s from the CR; an org Admin can copy them, so they must not read more than one tenant",
				TenantReaderAnnotationKey, source.GetAnnotations()[TenantReaderAnnotationKey], strings.Join(shared, ", ")))
		}
		return warnings
	}
	if unknownTenantReaderAnnotation(source) {
		// The safe default stays: the tenant token replaces the Authorization value.
		warnings = append(warnings, fmt.Sprintf("unknown value %q of annotation %s; the tenant reader stays on (opt-out values: disabled, false, off)",
			source.GetAnnotations()[TenantReaderAnnotationKey], TenantReaderAnnotationKey))
	}
	if shared := values.list(isPerTenantHeader); len(shared) > 0 {
		warnings = append(warnings, fmt.Sprintf("every tenant org gets the same secure values %s; an org Admin can copy them, so they must not read more than one tenant",
			strings.Join(shared, ", ")))
	}
	if names, ok := headerNames(source); ok && gatewayDatasourceTypes[source.Spec.Datasource.Type] &&
		!slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(name, authorizationHeader) }) {
		// A misspelled header name, such as Authorisation, gets no token either.
		warnings = append(warnings, fmt.Sprintf("no header is named %s (headers: %s), so the tenant reader token is not written; name a header %s, or set the annotation %s: %s for a backend without a gateway",
			authorizationHeader, strings.Join(names, ", "), authorizationHeader, TenantReaderAnnotationKey, TenantReaderOptOutValue))
	}
	return warnings
}

// tempoURLWarnings checks the URL of a built Tempo model: after valuesFrom,
// which can set the URL.
func tempoURLWarnings(rawURL string, ext *extv1alpha1.Grafana) []string {
	parsed, err := url.Parse(rawURL)
	switch {
	case err != nil:
		// Not the error: it holds the raw URL, which can hold a password.
		return []string{"the Tempo URL does not parse; the operator writes it unchanged"}
	case strings.Contains(parsed.Path, tempoGatewayPathPrefix) && unionTraceEnabled(ext):
		return []string{"the trace union of this Tempo data source gets 401: it carries no token, and the Tempo gateway reads one tenant per request"}
	}
	return nil
}

// gatewayDatasourceTypes are the data source types that the Loki, Mimir and
// Tempo gateways serve.
var gatewayDatasourceTypes = map[string]bool{datasourceTypeLoki: true, "prometheus": true, datasourceTypeTempo: true}

// headerNames returns the sorted custom header names of a data source. ok is
// false when jsonData does not parse; sharedSecureKeys reports that.
func headerNames(source *grafanav1beta1.GrafanaDatasource) (names []string, ok bool) {
	if len(source.Spec.Datasource.JSONData) == 0 {
		return nil, true
	}
	var jsonData map[string]any
	if err := json.Unmarshal(source.Spec.Datasource.JSONData, &jsonData); err != nil {
		return nil, false
	}
	for key, value := range jsonData {
		if name, isString := value.(string); isString && strings.HasPrefix(key, headerNamePrefix) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, true
}

// unionTraceEnabled reports whether the operator builds the trace union.
func unionTraceEnabled(ext *extv1alpha1.Grafana) bool {
	views := ext.Spec.AggregatedViews
	return views != nil && views.Enabled && views.UnionTraceDatasource != nil && views.UnionTraceDatasource.Enabled
}

// secureValues maps the secure values of a data source, as the CR sets them
// in secureJsonData or fills them through valuesFrom, to their header name
// ("" for a value that is not a header). It holds names only, never values.
type secureValues map[string]string

func isTenantHeader(header string) bool { return strings.EqualFold(header, "X-Scope-OrgID") }

// isPerTenantHeader reports the header slots that the operator sets per
// tenant while the tenant reader applies.
func isPerTenantHeader(header string) bool {
	return isTenantHeader(header) || strings.EqualFold(header, authorizationHeader)
}

// list returns the sorted names of the values that every tenant org gets
// unchanged, with their header name. It leaves out the values whose header
// skip reports, and the TLS keys, which secure the connection while the
// gateway authorizes reads by the token.
func (v secureValues) list(skip func(header string) bool) []string {
	out := make([]string, 0, len(v))
	for key, header := range v {
		if skip(header) || strings.HasPrefix(key, "tls") {
			continue
		}
		if header != "" {
			key += " (" + header + ")"
		}
		out = append(out, key)
	}
	slices.Sort(out)
	return out
}

// secureValuesOf returns the secure values of a data source. The error
// reports JSON that does not parse.
func secureValuesOf(source *grafanav1beta1.GrafanaDatasource) (secureValues, error) {
	var parseErrs []error
	headers := map[string]string{}
	if len(source.Spec.Datasource.JSONData) > 0 {
		var jsonData map[string]any
		if err := json.Unmarshal(source.Spec.Datasource.JSONData, &jsonData); err != nil {
			parseErrs = append(parseErrs, fmt.Errorf("jsonData is not valid JSON: %w", err))
		}
		for key, value := range jsonData {
			if name, ok := value.(string); ok && strings.HasPrefix(key, headerNamePrefix) {
				headers[secureJsonHeaderPrefix+strings.TrimPrefix(key, headerNamePrefix)] = name
			}
		}
	}
	values := secureValues{}
	if len(source.Spec.Datasource.SecureJSONData) > 0 {
		var secure map[string]any
		if err := json.Unmarshal(source.Spec.Datasource.SecureJSONData, &secure); err != nil {
			parseErrs = append(parseErrs, fmt.Errorf("secureJsonData is not valid JSON: %w", err))
		}
		for key := range secure {
			values[key] = headers[key]
		}
	}
	for _, override := range source.Spec.ValuesFrom {
		if key, ok := strings.CutPrefix(override.TargetPath, "secureJsonData."); ok {
			values[key] = headers[key]
		}
	}
	return values, errors.Join(parseErrs...)
}

// modelFor builds the base model of a data source. When the tenant reader
// token replaces the shared token, the valuesFrom entry that fills the
// Authorization header is skipped, so the extension does not read that Secret.
// The Grafana Operator still needs it: it marks a CR whose valuesFrom Secret
// is missing as not synchronized, and the extension then skips the CR. So the
// rollout removes the valuesFrom entry before it deletes the Secret.
func (r *DatasourcesReconciler) modelFor(ctx context.Context, readers tenantReaderPolicy, source *grafanav1beta1.GrafanaDatasource) (*api.GrafanaDataSource, error) {
	if !readers.applies(source) {
		return r.buildDatasourceModel(ctx, source)
	}
	return r.buildModel(ctx, source, sharedAuthorizationTargets(source))
}

// sharedAuthorizationTargets returns the valuesFrom target paths that fill an
// Authorization header value, for example secureJsonData.httpHeaderValue2.
func sharedAuthorizationTargets(source *grafanav1beta1.GrafanaDatasource) map[string]struct{} {
	if source.Spec.Datasource == nil || len(source.Spec.Datasource.JSONData) == 0 {
		return nil
	}
	var jsonData map[string]any
	if err := json.Unmarshal(source.Spec.Datasource.JSONData, &jsonData); err != nil {
		// buildModel reports the bad JSON. With nothing to skip, it applies
		// every entry.
		return nil
	}
	targets := map[string]struct{}{}
	for key, value := range jsonData {
		name, ok := value.(string)
		if !ok || !strings.HasPrefix(key, headerNamePrefix) || !strings.EqualFold(name, authorizationHeader) {
			continue
		}
		targets["secureJsonData."+secureJsonHeaderPrefix+strings.TrimPrefix(key, headerNamePrefix)] = struct{}{}
	}
	return targets
}

// authorizationHeaderKeys returns the secureJsonData keys of every header
// slot named Authorization. Every slot gets the tenant token: a second slot
// left with the shared token would still leak it.
func authorizationHeaderKeys(ds *api.GrafanaDataSource) []string {
	if ds.JsonData == nil {
		return nil
	}
	var keys []string
	for key, value := range ds.JsonData.MustMap() {
		name, ok := value.(string)
		if ok && strings.HasPrefix(key, headerNamePrefix) && strings.EqualFold(name, authorizationHeader) {
			keys = append(keys, secureJsonHeaderPrefix+strings.TrimPrefix(key, headerNamePrefix))
		}
	}
	return keys
}

// applyTenantReader writes "Bearer <token>" into every Authorization header
// slot. A data source without such a slot keeps its headers. Without a token,
// every slot gets an empty value and ErrTenantReaderNotReady is returned; the
// caller still writes the copy, so a stored shared token is removed. It
// returns no other error.
func applyTenantReader(ds *api.GrafanaDataSource, tenant, token string) error {
	if ds.Type == datasourceTypeTempo {
		setTempoGatewayTenant(ds, tenant)
	}
	keys := authorizationHeaderKeys(ds)
	if len(keys) == 0 {
		return nil
	}
	if token == "" {
		clearSharedAuthorization(ds)
		return ErrTenantReaderNotReady
	}
	if ds.SecureJsonData == nil {
		ds.SecureJsonData = map[string]string{}
	}
	for _, key := range keys {
		ds.SecureJsonData[key] = "Bearer " + token
	}
	return nil
}

// clearSharedAuthorization empties every Authorization header value. The key
// stays, so Grafana replaces the stored value instead of keeping it.
func clearSharedAuthorization(ds *api.GrafanaDataSource) {
	keys := authorizationHeaderKeys(ds)
	if len(keys) > 0 && ds.SecureJsonData == nil {
		ds.SecureJsonData = map[string]string{}
	}
	for _, key := range keys {
		ds.SecureJsonData[key] = ""
	}
}

// setTempoGatewayTenant puts the tenant into a Tempo gateway URL. The gateway
// reads the tenant from the path, so without this every tenant org would read
// the tenant written in the CR. A URL that does not point at the gateway, or
// does not parse, is left as it is; tenantReaderWarnings reports the second.
// Skipping the copy instead would keep a stored shared token in the org.
func setTempoGatewayTenant(ds *api.GrafanaDataSource, tenant string) {
	parsed, err := url.Parse(ds.URL)
	if err != nil {
		return
	}
	i := strings.Index(parsed.Path, tempoGatewayPathPrefix)
	if i < 0 {
		return
	}
	head := parsed.Path[:i+len(tempoGatewayPathPrefix)]
	_, rest, hasRest := strings.Cut(parsed.Path[i+len(tempoGatewayPathPrefix):], "/")
	parsed.Path = head + tenant
	if hasRest {
		parsed.Path += "/" + rest
	}
	parsed.RawPath = ""
	ds.URL = parsed.String()
}

// redactedURL hides the password of a URL for a log line. It leaves out a URL
// that does not parse: its text, and the parse error, can hold the password.
func redactedURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "<URL that does not parse>"
	}
	return parsed.Redacted()
}
