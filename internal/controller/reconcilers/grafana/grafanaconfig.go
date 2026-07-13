package grafana

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/template"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	"github.com/stakater-ab/tenant-operator/api/v1beta3"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const strOrgMappingFormat = "%s:%s:%s,"

// defaults
const useRefreshToken = "true"
const autoLogin = "true"
const allowAssignGrafanaAdmin = "true"
const roleAttributeStrict = "false"

// secretSettingKeys names SSO settings whose values must never be written to
// logs (clientSecret was printed in plaintext every reconcile — Grafana
// redacts the remote value to "*********", so it never matches the desired value
// and the override branch below fires every cycle).
var secretSettingKeys = map[string]struct{}{
	"clientSecret": {},
}

// redactSettingValue returns a placeholder for secret-bearing setting keys and
// the value unchanged otherwise, so log lines can still show non-secret settings
// for debugging without leaking credentials.
func redactSettingValue(key, value string) string {
	if _, secret := secretSettingKeys[key]; secret {
		return "[REDACTED]"
	}
	return value
}

type GrafanaConfigReconciler struct {
	client    client.Client
	apiReader client.Reader
	apiClient api.Client
}

func NewGrafanaConfigReconciler(deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	return &GrafanaConfigReconciler{
		client:    deps.Client,
		apiReader: deps.APIReader,
	}
}

func (r *GrafanaConfigReconciler) Reconcile(
	ctx context.Context,
	cr *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
	scheme *runtime.Scheme,
	req ctrl.Request,
) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("GrafanaConfig")

	// Skip SSO management when mode is disabled; both inline and secret populate vars.Idp.
	if cr.Spec.Sso.Mode == extv1alpha1.ClusterModeDisabled {
		log.V(1).Info("SSO mode is 'disabled'; skipping GrafanaConfig stage", "mode", cr.Spec.Sso.Mode)
		return metav1.ConditionTrue, nil
	}

	// Find the backing Grafana instance (kept for completeness; not strictly needed for the HTTP call)
	grafana := &grafanav1beta1.Grafana{}
	if err := findGrafanaInstance(ctx, r.client, cr, grafana); err != nil {
		log.V(1).Error(err, "failed to find Grafana resource, there is no reason to continue")
		return metav1.ConditionFalse, err
	}

	// Initialize API client (includes health check in your implementation)
	apiClient, err := getOrInitApiClient(ctx, r.client, r.apiReader, cr)
	if err != nil {
		log.Error(err, "failed to initialize Grafana API client")
		return metav1.ConditionFalse, err
	}
	r.apiClient = apiClient

	// Apply/read SSO settings. If endpoint is missing (e.g., OSS or no fixture), do not fail the stage.
	if err := r.ssoSettings(ctx, cr, vars); err != nil {
		if isSsoEndpointNotFound(err) {
			log.V(1).Info("SSO settings endpoint not found; continuing without remote SSO sync")
			return metav1.ConditionTrue, nil
		}
		log.Error(err, "failed to sync SSO settings")
		return metav1.ConditionFalse, err
	}

	return metav1.ConditionTrue, nil
}

func (r *GrafanaConfigReconciler) ssoSettings(
	ctx context.Context,
	cr *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
) error {
	log := logf.FromContext(ctx).WithName("ssoSettings")

	ssoSettings, err := r.apiClient.GetSsoSettings(ctx, "generic_oauth")
	if err != nil {
		return fmt.Errorf("reading SSO settings for generic_oauth: %w", err)
	}
	if ssoSettings == nil {
		ssoSettings = &api.GrafanaSsoSettings{}
	}
	if len(ssoSettings.Settings) == 0 {
		ssoSettings.Settings = make(map[string]any)
	}

	orgAttributePath := r.buildOrgAttributePath(ctx, cr, vars)
	if orgAttributePath == "" {
		log.Info("no TenantOrgAttributePath defined, skipping SSO configuration")
		return nil
	}

	roleAttributePath := r.buildRoleAttributePath(ctx, cr, vars)
	if roleAttributePath == "" {
		log.Info("no TenantRoleAttributePath defined, skipping SSO configuration")
		return nil
	}

	orgIDMap := buildOrgIDMapFromVars(vars)

	orgMapping, err := r.buildOrgMapping(ctx, cr, orgIDMap)
	if err != nil {
		return fmt.Errorf("building org mapping: %w", err)
	}
	if orgMapping == "" {
		log.V(1).Info("no active tenant org mappings; orgMapping will be set to empty")
	}

	// TODO: SsoInlineSpec carries fields (e.g. AuthUrl, TokenUrl) that
	// are duplicated in the settings map below. Consolidate so the spec is the
	// single source of truth and the map is built from it.
	var settings = map[string]string{
		"enabled":                 "true",
		"allowSignUp":             "true",
		"autoLogin":               autoLogin,
		"name":                    "Sign in with OAuth2",
		"clientId":                vars.Idp.ClientID,
		"clientSecret":            vars.Idp.ClientSecret,
		"scopes":                  vars.Idp.Scope,
		"allowAssignGrafanaAdmin": allowAssignGrafanaAdmin,
		"useRefreshToken":         useRefreshToken,
		"emailAttributePath":      vars.Idp.EmailAttributePath,
		"loginAttributePath":      vars.Idp.LoginAttributePath,
		"nameAttributePath":       vars.Idp.NameAttributePath,
		"authUrl":                 vars.Idp.AuthUrl,
		"tokenUrl":                vars.Idp.TokenUrl,
		"apiUrl":                  vars.Idp.ApiUrl,
		"roleAttributeStrict":     roleAttributeStrict,
		"autoAssignOrg":           "true",
		"autoAssignOrgRole":       "",
		"orgAttributePath":        orgAttributePath,
		"roleAttributePath":       roleAttributePath,
		"orgMapping":              orgMapping,
	}

	noEnforce := []string{
		"name",
		"scopes",
		"emailAttributePath",
		"loginAttributePath",
		"nameAttributePath",
	}

	for k, v := range settings {
		rawValue, ok := ssoSettings.Settings[k]
		val := fmt.Sprintf("%v", rawValue)

		if k == "autoAssignOrgRole" && trimStr(val) != "" && val != "<nil>" {
			log.V(1).Info("'[auth.generic_auth].autoAssignOrgRole' setting is known to disturb the behavior of the configuration set by the operator", "current_value", val)
		}

		// Convert boolean strings to actual booleans so the Grafana API
		// receives JSON booleans (false) instead of JSON strings ("false").
		settingValue := toSettingValue(v)

		if !ok || trimStr(val) == "" {
			ssoSettings.Settings[k] = settingValue
		} else if val != v && !slices.Contains(noEnforce, k) {
			log.Info("overriding existing setting", "key", k,
				"old_value", redactSettingValue(k, val), "new_value", redactSettingValue(k, v))
			ssoSettings.Settings[k] = settingValue
		}
	}

	if err := r.apiClient.UpdateSsoSettings(ctx, "generic_oauth", ssoSettings); err != nil {
		return fmt.Errorf("updating SSO settings for generic_oauth: %w", err)
	}
	return nil
}

func (r *GrafanaConfigReconciler) buildOrgAttributePath(
	ctx context.Context,
	ext *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
) string {
	log := logf.FromContext(ctx)

	if ext == nil {
		log.Error(nil, "buildOrgAttributePath: ext is nil")
		return ""
	}
	if vars == nil {
		log.Error(nil, "buildOrgAttributePath: vars is nil", "grafana", ext.Name)
		return ""
	}

	attrName := vars.Idp.OrgAttributeName
	if attrName == "" {
		log.V(1).Info("OrgAttributeName is empty, skipping org attribute path build")
		return ""
	}

	// If the user has provided what already looks like a JMESPath expression,
	// don't try to be clever; just return it.
	if strings.ContainsAny(attrName, "[]().") {
		return attrName
	}

	// For plural attributes like "groups", assume it's already an array
	// claim and can be used as-is.
	if strings.HasSuffix(strings.ToLower(attrName), "s") {
		return attrName
	}

	// For scalar attributes, wrap in [attr] so that it becomes an array.
	return fmt.Sprintf("[%s]", attrName)
}

// buildOrgMapping builds the org_mapping string for Grafana SSO settings.
//
// With group-based org mapping, the first field in each entry is the group
// name from the IdP token (e.g. "tenant-<tenant>-owners"), the second is
// the numeric Grafana org ID, and the third is the Grafana role.
//
// Example (for tenant "tenant-a"):
//
//	tenant-tenant-a-owners:2:GrafanaAdmin,
//	tenant-tenant-a-editors:2:Editor,
//	tenant-tenant-a-viewers:2:Viewer
func (r *GrafanaConfigReconciler) buildOrgMapping(ctx context.Context, ext *extv1alpha1.Grafana, orgIDMap map[string]string) (string, error) {
	log := logf.FromContext(ctx)

	mtoList, err := getTenants(ctx, r.client)
	if err != nil {
		return "", fmt.Errorf("failed to list Tenant resources: %w", err)
	}
	if len(mtoList.Items) == 0 {
		log.V(1).Info("no Tenant resources found, skipping org mapping")
		return "", nil
	}
	log.V(1).Info("got Tenant resources", "tenants", mtoList.Items)

	strategy := ext.Spec.TenantRoleMapping.TieBreakStrategy
	switch strategy {
	case extv1alpha1.TieBreakStrategyHighest,
		extv1alpha1.TieBreakStrategyLowest,
		extv1alpha1.TieBreakStrategyFallback:
		// known value
	case "":
		strategy = extv1alpha1.TieBreakStrategyHighest
	default:
		log.Info("unrecognized tieBreakStrategy; falling back to highest",
			"strategy", string(strategy))
		strategy = extv1alpha1.TieBreakStrategyHighest
	}
	if strategy != extv1alpha1.TieBreakStrategyHighest {
		log.Info("tieBreakStrategy only controls resolution of duplicate "+
			"(pattern, orgID) entries; Grafana's own resolution rules apply "+
			"when a user belongs to multiple distinct IDP groups for the same org",
			"strategy", strategy)
	}

	type orgMappingKey struct {
		pattern string
		orgID   string
	}

	var entries []string
	seen := make(map[orgMappingKey]int)     // key → index in entries
	roles := make(map[orgMappingKey]string) // key → role string
	denied := make(map[orgMappingKey]bool)  // keys removed by deny strategy

	appendMapping := func(group, orgID, role, tenantName string) {
		group = strings.TrimSpace(group)
		if group == "" {
			return
		}
		key := orgMappingKey{pattern: group, orgID: orgID}

		if denied[key] {
			log.Info("org mapping pattern denied by tieBreakStrategy; skipping",
				"pattern", group, "orgID", orgID, "role", role, "tenant", tenantName)
			return
		}

		existingRole, dup := roles[key]
		if !dup {
			seen[key] = len(entries)
			roles[key] = role
			entries = append(entries, fmt.Sprintf(strOrgMappingFormat, group, orgID, role))
			return
		}

		// Duplicate (pattern, orgID) — apply strategy
		newRank := utils.GrafanaRoleRank(role)
		existingRank := utils.GrafanaRoleRank(existingRole)

		log.Info("duplicate org mapping pattern",
			"pattern", group, "orgID", orgID,
			"existingRole", existingRole, "newRole", role,
			"strategy", string(strategy), "tenant", tenantName)

		// Guard: never let an unrecognized role win a comparison
		if newRank < 0 || existingRank < 0 {
			log.Info("skipping tie-break for unrecognized role",
				"newRole", role, "newRank", newRank,
				"existingRole", existingRole, "existingRank", existingRank)
			return
		}

		switch strategy {
		case extv1alpha1.TieBreakStrategyLowest:
			if newRank < existingRank {
				idx := seen[key]
				entries[idx] = fmt.Sprintf(strOrgMappingFormat, group, orgID, role)
				roles[key] = role
			}

		case extv1alpha1.TieBreakStrategyFallback: // "deny"
			idx := seen[key]
			entries[idx] = "" // blank; filtered during join
			denied[key] = true
			delete(seen, key)
			delete(roles, key)

		default: // highest (strategy is normalized above)
			if newRank > existingRank {
				idx := seen[key]
				entries[idx] = fmt.Sprintf(strOrgMappingFormat, group, orgID, role)
				roles[key] = role
			}
		}
	}

	for _, ten := range mtoList.Items {
		orgID, ok := orgIDMap[ten.Name]
		if !ok {
			log.Info("tenant has no corresponding Grafana org; SSO mapping will be incomplete", "tenant", ten.Name)
			continue
		}

		trm := ext.Spec.TenantRoleMapping

		ownerGroup := r.rolePatternTemplate(ctx, ten, "owner", trm.Owner)
		appendMapping(ownerGroup, orgID, utils.GrafanaRoleTypeToString(trm.Owner.GrafanaRole), ten.Name)

		editorGroup := r.rolePatternTemplate(ctx, ten, "editor", trm.Editor)
		appendMapping(editorGroup, orgID, utils.GrafanaRoleTypeToString(trm.Editor.GrafanaRole), ten.Name)

		viewerGroup := r.rolePatternTemplate(ctx, ten, "viewer", trm.Viewer)
		appendMapping(viewerGroup, orgID, utils.GrafanaRoleTypeToString(trm.Viewer.GrafanaRole), ten.Name)
	}

	var filtered []string
	for _, e := range entries {
		if e != "" {
			filtered = append(filtered, strings.TrimSuffix(e, ","))
		}
	}

	if len(filtered) == 0 && len(entries) > 0 {
		log.Info("all org mapping entries were removed by tieBreakStrategy; "+
			"no SSO org assignments will be configured",
			"strategy", string(strategy), "entriesBefore", len(entries))
	}

	return strings.Join(filtered, ","), nil
}

// buildRoleAttributePath builds the role_attribute_path for Grafana SSO settings.
//
// This function only handles cluster-admin patterns, NOT tenant-specific roles.
// Tenant roles (owner/editor/viewer) are handled exclusively by orgMapping,
// which assigns the correct role per org. Including tenant roles here would
// cause Grafana to take the HIGHEST of roleAttributePath and orgMapping,
// breaking per-org role assignment.
//
// roleAttributeStrict is set to false so that tenant users whose
// roleAttributePath evaluates to the fallback (e.g. 'None') are not blocked
// from logging in — orgMapping still assigns their per-org roles.
func (r *GrafanaConfigReconciler) buildRoleAttributePath(
	ctx context.Context,
	ext *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
) string {
	log := logf.FromContext(ctx)

	attrName := vars.Idp.RoleAttributeName
	if attrName == "" {
		log.V(1).Info("RoleAttributeName is empty, skipping roleAttributePath build")
		return ""
	}

	// Build a single "contains(...) && 'role'" expression
	buildExpr := func(pattern string, grafanaRole extv1alpha1.GrafanaRoleType) string {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			return ""
		}

		// If attribute looks plural (e.g. "groups"), use join()
		if strings.HasSuffix(strings.ToLower(attrName), "s") {
			return fmt.Sprintf(
				"contains(join(' ', %s), '%s') && '%s'",
				attrName,
				pattern,
				string(grafanaRole),
			)
		}

		// Otherwise assume a single-valued attribute
		return fmt.Sprintf(
			"contains(%s, '%s') && '%s'",
			attrName,
			pattern,
			string(grafanaRole),
		)
	}

	// Handle "pattern1 || pattern2" for a single Grafana role
	looper := func(pattern string, grafanaRole extv1alpha1.GrafanaRoleType) []string {
		var exprs []string
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			return exprs
		}

		if strings.Contains(pattern, "||") {
			for part := range strings.SplitSeq(pattern, "||") {
				e := buildExpr(part, grafanaRole)
				if e != "" {
					exprs = append(exprs, e)
				}
			}
		} else {
			e := buildExpr(pattern, grafanaRole)
			if e != "" {
				exprs = append(exprs, e)
			}
		}
		return exprs
	}

	var exprs []string

	// Only cluster-wide admin patterns (no tenant templating).
	adminEntry := ext.Spec.TenantRoleMapping.Admin
	exprs = append(exprs, looper(adminEntry.Pattern, adminEntry.GrafanaRole)...)

	// Fallback role for users who don't match any pattern
	fallback := r.getFallbackRole(ext)

	if len(exprs) == 0 {
		// no conditions at all, just fallback
		return fmt.Sprintf("'%s'", fallback)
	}

	return fmt.Sprintf("%s || '%s'", strings.Join(exprs, " || "), fallback)
}

func (r *GrafanaConfigReconciler) rolePatternTemplate(
	ctx context.Context,
	tenant v1beta3.Tenant,
	role string,
	entry extv1alpha1.TenantRoleMappingEntry,
) string {
	log := logf.FromContext(ctx)
	tmpl := utils.NewRoleMappingTemplate(tenant.Name, role)
	t, err := template.New(tenant.Name + "_" + role).Parse(entry.Pattern)
	if err != nil {
		log.Error(err, "failed to parse role pattern template", "tenant", tenant.Name, "pattern", entry.Pattern)
		// Return "" (appendMapping skips empty) rather than the raw pattern: a
		// broken template must NOT be baked into org_mapping as a dead literal that
		// never matches, which would silently deny the tenant's users their role.
		return ""
	}

	builder := &strings.Builder{}
	if err := t.Execute(builder, tmpl); err != nil {
		log.Error(err, "failed to execute role pattern template", "tenant", tenant.Name, "pattern", entry.Pattern)
		return "" // see parse-error note above: skip, don't emit a dead literal
	}
	return builder.String()
}

func (r *GrafanaConfigReconciler) getFallbackRole(ext *extv1alpha1.Grafana) string {
	// Set to true to deny user login if the Grafana org role cannot be
	// extracted using `role_attribute_path` or `org_mapping`.
	switch ext.Spec.TenantRoleMapping.Fallback {
	case extv1alpha1.FallbackStrategyDeny:
		return utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaNone)
	case extv1alpha1.FallbackStrategyAllow:
		return utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	case extv1alpha1.FallbackStrategyAdmin:
		return utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaAdmin)
	case extv1alpha1.FallbackStrategyEditor:
		return utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaEditor)
	case extv1alpha1.FallbackStrategyViewer:
		return utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	default:
		return utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	}
}

// buildOrgIDMapFromVars builds an org name → org ID map from the
// reconcile vars populated by the Organisations stage. This avoids
// a redundant Grafana API call and ensures consistency with the
// orgs that were actually created/verified in the current cycle.
func buildOrgIDMapFromVars(vars *extv1alpha1.OperatorReconcileVars) map[string]string {
	result := make(map[string]string, len(vars.Organisations))
	for _, org := range vars.Organisations {
		if org == nil || org.OrgID64 <= 0 {
			continue
		}
		result[org.Name] = strconv.FormatInt(org.OrgID64, 10)
	}
	return result
}

// Deprecated: use buildOrgIDMapFromVars for SSO settings.
// Kept for potential debugging use cases that need a fresh API query.
//
// buildOrgIDMap fetches all Grafana orgs and returns a map: orgName -> orgID
func (r *GrafanaConfigReconciler) buildOrgIDMap(ctx context.Context) (map[string]string, error) {
	log := logf.FromContext(ctx).WithName("buildOrgIDMap")

	orgs, err := r.apiClient.GetAllOrganizations(ctx)
	if err != nil {
		log.Error(err, "failed to fetch organizations from Grafana")
		return nil, err
	}

	result := make(map[string]string, len(orgs))
	for _, o := range orgs {
		if o == nil {
			continue
		}
		result[o.Name] = strconv.Itoa(o.Id)

		log.Info("discovered Grafana org",
			"orgName", o.Name,
			"orgID", o.Id)
	}

	return result, nil
}

// isSsoEndpointNotFound returns true when err represents an HTTP 404 from
// the Grafana SSO settings endpoint (/api/v1/sso-settings/...). It matches
// both the status code and the endpoint path to avoid swallowing unrelated
// "not found" errors (e.g., Tenant CRD missing from the cluster).
func isSsoEndpointNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "status 404") && strings.Contains(msg, "sso-settings")
}
