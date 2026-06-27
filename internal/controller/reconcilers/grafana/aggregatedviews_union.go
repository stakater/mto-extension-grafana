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
	"sort"
	"strconv"
	"strings"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// unionTraceTemplate is the user-independent half of a union datasource: the
// resolved base model (URL, credentials, header name, UID, name) with the
// X-Scope-OrgID header *value* left blank. Phase 2 clones it per user and fills
// the value with that user's tenant set.
type unionTraceTemplate struct {
	model     *api.GrafanaDataSource
	headerKey string // secureJsonData key that holds the X-Scope-OrgID value
}

// buildUnionTraceTemplates builds one template per synchronized Tempo
// datasource. Non-Tempo datasources are ignored; a Tempo datasource without an
// X-Scope-OrgID header is skipped with a warning rather than producing a broken
// union datasource. Returns nil when the feature is off or no Tempo datasource
// qualifies.
func (r *AggregatedViewsReconciler) buildUnionTraceTemplates(
	ctx context.Context,
	datasources []*grafanav1beta1.GrafanaDatasource,
) []*unionTraceTemplate {
	log := logf.FromContext(ctx).WithName("AggregatedViews.unionTemplates")

	out := make([]*unionTraceTemplate, 0, len(datasources))
	for _, source := range datasources {
		if source.Spec.Datasource == nil || source.Spec.Datasource.Type != datasourceTypeTempo {
			continue
		}
		baseUID := source.Spec.Datasource.UID
		if baseUID == "" {
			log.Info("skipping union datasource: empty base UID", "resource", source.Name)
			continue
		}

		model, err := r.dsHelper.buildDatasourceModel(ctx, source)
		if err != nil {
			log.Error(err, "skipping union datasource: build model failed", "resource", source.Name)
			continue
		}

		headerIdx, err := r.dsHelper.getTenantHeader(model)
		if err != nil {
			log.Error(err, "skipping union datasource: no X-Scope-OrgID header", "resource", source.Name)
			continue
		}

		model.UID = deriveUnionMirrorUID(baseUID)
		if model.Name != "" {
			model.Name += " (all tenants)"
		}
		if model.SecureJsonData == nil {
			model.SecureJsonData = map[string]string{}
		}

		out = append(out, &unionTraceTemplate{
			model:     model,
			headerKey: secureJsonHeaderPrefix + strconv.Itoa(headerIdx),
		})
	}
	return out
}

// unionTenantHeader returns the pipe-joined, sorted, de-duplicated tenant names
// for a user's union datasource. It returns "" when fewer than two distinct
// tenants are present — a single-tenant union is identical to that tenant's
// per-tenant mirror, so we skip it.
func unionTenantHeader(userTenants []*tenantBundle) string {
	seen := make(map[string]struct{}, len(userTenants))
	names := make([]string, 0, len(userTenants))
	for _, b := range userTenants {
		if b == nil || b.tenant == nil || b.tenant.Name == "" {
			continue
		}
		if _, ok := seen[b.tenant.Name]; ok {
			continue
		}
		seen[b.tenant.Name] = struct{}{}
		names = append(names, b.tenant.Name)
	}
	if len(names) < 2 {
		return ""
	}
	sort.Strings(names)
	return strings.Join(names, "|")
}

// pushUnionTraceDatasources upserts one union datasource per template into the
// user's aggregated-view org, scoped to that user's tenants, and returns the
// UIDs it expects to exist so orphan cleanup protects them. It is a no-op
// (empty expected set) when there are no templates or the user has fewer than
// two tenants.
func (r *AggregatedViewsReconciler) pushUnionTraceDatasources(
	ctx context.Context,
	aggregatedOrgID int64,
	userTenants []*tenantBundle,
	templates []*unionTraceTemplate,
) (map[string]struct{}, []error) {
	expected := map[string]struct{}{}
	if len(templates) == 0 {
		return expected, nil
	}
	header := unionTenantHeader(userTenants)
	if header == "" {
		return expected, nil
	}

	var errs []error
	for _, t := range templates {
		ds := cloneDatasourceWithHeader(t.model, t.headerKey, header)
		// Mark expected before the push so a transient failure does not orphan
		// an already-good copy on the next cleanup pass.
		expected[ds.UID] = struct{}{}
		if err := r.pushBundleDatasource(ctx, aggregatedOrgID, ds); err != nil {
			errs = append(errs, err)
		}
	}
	return expected, errs
}

// cloneDatasourceWithHeader shallow-copies a datasource model and gives it a
// fresh SecureJsonData map with headerKey set to value. The JsonData pointer is
// shared (read-only after template construction); only SecureJsonData is
// per-user, so a deep copy of just that map is sufficient.
func cloneDatasourceWithHeader(model *api.GrafanaDataSource, headerKey, value string) *api.GrafanaDataSource {
	clone := *model
	clone.SecureJsonData = make(map[string]string, len(model.SecureJsonData)+1)
	for k, v := range model.SecureJsonData {
		clone.SecureJsonData[k] = v
	}
	clone.SecureJsonData[headerKey] = value
	return &clone
}
