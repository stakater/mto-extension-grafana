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
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// unionTraceTemplate is the user-independent half of a union datasource: the
// resolved base model (URL, credentials, header name, UID, name) with the
// X-Scope-OrgID header *value* left blank. Phase 2 clones it per user and fills
// the value with that user's tenant set.
type unionTraceTemplate struct {
	// uid is the union datasource UID this template manages
	// (deriveUnionMirrorUID(baseUID)). Always set — including on a protect-only
	// template (model == nil) so orphan cleanup can still be told to keep it.
	uid string
	// model is the resolved base datasource. It is nil on a protect-only template:
	// the base build failed transiently this cycle, so we can neither push nor
	// update the union datasource, but its UID must still be protected from the
	// orphan sweep (incomplete inputs must not drive deletion).
	model     *api.GrafanaDataSource
	headerKey string // secureJsonData key that holds the X-Scope-OrgID value
	// allowedTenants is the set of tenant names this datasource is scoped to
	// (via shouldSyncForTenant). The per-user X-Scope-OrgID header is the
	// intersection of the user's tenants with this set, so a tenant-scoped Tempo
	// datasource can never carry another tenant's ID (cross-tenant trace leak).
	allowedTenants map[string]struct{}
}

// buildUnionTraceTemplates builds one template per synchronized Tempo
// datasource. Non-Tempo datasources are ignored; a Tempo datasource without an
// X-Scope-OrgID header is skipped with a warning rather than producing a broken
// union datasource. Returns nil when the feature is off or no Tempo datasource
// qualifies.
func (r *AggregatedViewsReconciler) buildUnionTraceTemplates(
	ctx context.Context,
	cr *extv1alpha1.Grafana,
	tenants []*extv1alpha1.TenantOrg,
	datasources []*grafanav1beta1.GrafanaDatasource,
) []*unionTraceTemplate {
	log := logf.FromContext(ctx).WithName("AggregatedViews.unionTemplates")
	// The union carries no tenant token, so it needs only applies.
	readers := tenantReaderPolicyFor(cr, nil)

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

		// Only tenants this datasource is actually scoped to may appear in its
		// union header — the same shouldSyncForTenant filter the per-tenant mirror
		// path applies. Without this, a Tempo DS scoped to one tenant would carry
		// every tenant in X-Scope-OrgID and expose their traces (cross-tenant leak).
		allowed := map[string]struct{}{}
		for _, t := range tenants {
			if t != nil && shouldSyncForTenant(cr, source.GetAnnotations(), t.Name) {
				allowed[t.Name] = struct{}{}
			}
		}
		if len(allowed) < 2 {
			// A union needs ≥2 tenants; a datasource scoped to fewer can't form
			// a cross-tenant union at all, so skip it.
			log.V(1).Info("skipping union datasource: scoped to fewer than two tenants",
				"resource", source.Name, "allowedTenants", len(allowed))
			continue
		}

		unionUID := deriveUnionMirrorUID(baseUID)

		model, err := r.dsHelper.modelFor(ctx, readers, source)
		if err != nil {
			// Transient (e.g. a Secret-GET blip): we can neither push nor update
			// the union datasource this cycle. Emit a protect-only template so the
			// orphan sweep keeps the existing copy instead of deleting it from every
			// user's org — the union analogue of the tenant-bundle Issue-3 guard.
			log.Error(err, "union datasource build failed; protecting existing copy this cycle", "resource", source.Name)
			out = append(out, &unionTraceTemplate{uid: unionUID, model: nil, allowedTenants: allowed})
			continue
		}

		headerIdx, err := r.dsHelper.getTenantHeader(model)
		if err != nil {
			// No X-Scope-OrgID header resolved this cycle. Symmetric with the build
			// failure above: emit a protect-only template rather than dropping it, so
			// a previously-created union DS (which carries the header baked in at
			// creation) isn't orphan-deleted. A source that never had a header has no
			// union DS to protect, making this a harmless no-op there; we still never
			// PUSH a headerless union (pushUnionTraceDatasources skips model==nil).
			log.Error(err, "union datasource header unresolved; protecting existing copy this cycle", "resource", source.Name)
			out = append(out, &unionTraceTemplate{uid: unionUID, model: nil, allowedTenants: allowed})
			continue
		}

		// One tenant's reader token cannot read several tenants, so the union
		// carries no token, and the shared token leaves the aggregated-view
		// orgs. The union then works only when it goes straight to Tempo, which
		// checks no token; behind the Tempo gateway it gets 401 (and a warning).
		if readers.applies(source) {
			clearSharedAuthorization(model)
		}

		model.UID = unionUID
		if model.Name != "" {
			model.Name += " (all tenants)"
		}
		if model.SecureJsonData == nil {
			model.SecureJsonData = map[string]string{}
		}

		out = append(out, &unionTraceTemplate{
			uid:            unionUID,
			model:          model,
			headerKey:      secureJsonHeaderPrefix + strconv.Itoa(headerIdx),
			allowedTenants: allowed,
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

	var errs []error
	for _, t := range templates {
		// Scope the header to tenants that are BOTH the user's and in this
		// datasource's allowed set — never the user's full tenant list — so a
		// tenant-scoped Tempo DS can't expose another tenant's traces.
		header := unionTenantHeader(filterBundlesToAllowed(userTenants, t.allowedTenants))
		if header == "" {
			// Fewer than two in-scope tenants for this user → no cross-tenant
			// union to build (and nothing to leak). Nothing to push or protect:
			// this user has no union datasource for this template.
			continue
		}
		if t.model == nil {
			// Protect-only: the base build failed transiently this cycle. This user
			// qualifies for the union DS (header != ""), so keep the existing copy
			// (mark expected) but don't push — an incomplete input must not drive
			// deletion, and pushing without a model is impossible.
			expected[t.uid] = struct{}{}
			continue
		}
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

// filterBundlesToAllowed returns the subset of userTenants whose tenant name is
// in allowed. Used to scope a union datasource's X-Scope-OrgID header to the
// tenants that datasource is actually permitted to serve.
func filterBundlesToAllowed(userTenants []*tenantBundle, allowed map[string]struct{}) []*tenantBundle {
	out := make([]*tenantBundle, 0, len(userTenants))
	for _, b := range userTenants {
		if b == nil || b.tenant == nil {
			continue
		}
		if _, ok := allowed[b.tenant.Name]; ok {
			out = append(out, b)
		}
	}
	return out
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
