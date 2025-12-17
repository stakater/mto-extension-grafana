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
const roleAttributeStrict = "true"

type GrafanaConfigReconciler struct {
	client    client.Client
	apiClient api.Client
}

func NewGrafanaConfigReconciler(client client.Client) reconcilers.OperatorReconciler {
	return &GrafanaConfigReconciler{
		client: client,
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

	// Only manage SSO here when mode is inline. Otherwise skip.
	if cr.Spec.Sso.Mode != extv1alpha1.ClusterModeInline {
		log.V(1).Info("SSO mode is not 'inline'; skipping GrafanaConfig stage", "mode", cr.Spec.Sso.Mode)
		return metav1.ConditionTrue, nil
	}

	// Find the backing Grafana instance (kept for completeness; not strictly needed for the HTTP call)
	grafana := &grafanav1beta1.Grafana{}
	if err := findGrafanaInstance(ctx, r.client, cr, grafana); err != nil {
		log.V(1).Error(err, "failed to find Grafana resource, there is no reason to continue")
		return metav1.ConditionFalse, err
	}

	// Initialize API client (includes health check in your implementation)
	if err := getApiClient(ctx, r.client, cr, &r.apiClient); err != nil {
		log.Error(err, "failed to initialize Grafana API client")
		return metav1.ConditionFalse, err
	}

	// Apply/read SSO settings. If endpoint is missing (e.g., OSS or no fixture), do not fail the stage.
	if err := r.ssoSettings(ctx, cr, vars); err != nil {
		// Treat HTTP 404 as non-fatal
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "status 404") || strings.Contains(msg, "not found") {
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
		return err
	}
	if ssoSettings == nil {
		ssoSettings = &api.GrafanaSsoSettings{}
	}
	if len(ssoSettings.Settings) == 0 {
		ssoSettings.Settings = make(map[string]any)
	}

	orgAttributePath := r.buildOrgAttributePath(ctx, cr, vars)
	if orgAttributePath == "" {
		log.V(1).Error(nil, "no TenantOrgAttributePath defined, skipping SSO configuration")
		return nil
	}

	roleAttributePath := r.buildRoleAttributePath(ctx, cr, vars)
	if roleAttributePath == "" {
		log.V(1).Error(nil, "no TenantRoleAttributePath defined, skipping SSO configuration")
		return nil
	}

	orgIDMap, err := r.buildOrgIDMap(ctx)
	if err != nil {
		log.Error(err, "failed to build Grafana org ID map")
		return err
	}

	orgMapping := r.buildOrgMapping(ctx, cr, vars, orgIDMap)
	if orgMapping == "" {
		log.V(1).Error(nil, "no TenantOrgMapping defined, skipping SSO configuration")
		return nil
	}

	// TODO: remove unused mappings from SsoInlineSpec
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
		"tokenUrl":                vars.Idp.Issuer + "/token",
		"apiUrl":                  vars.Idp.Issuer + "/userinfo",
		"roleAttributeStrict":     roleAttributeStrict,
		"autoAssignOrg":           "true",
		"autoAssignOrgRole":       "",
		"orgAttributePath":        orgAttributePath,
		"roleAttributePath":       roleAttributePath,
		"orgMapping":              orgMapping,
	}

	no_enforce := []string{
		"name",
		"scopes",
		"email_attribute_path",
		"login_attribute_path",
		"name_attribute_path",
	}

	for k, v := range settings {
		rawValue, ok := ssoSettings.Settings[k]
		val := fmt.Sprintf("%v", rawValue)

		if k == "autoAssignOrgRole" && trimStr(val) != "" && val != "<nil>" {
			log.V(1).Error(nil, "'[auth.generic_auth].autoAssignOrgRole' setting is known to disturb the behavior of the configuration set by the operator", "current_value", val)
		}

		if !ok || trimStr(val) == "" {
			ssoSettings.Settings[k] = v
		} else if val != v && !slices.Contains(no_enforce, k) {
			log.Info("overriding existing setting", "key", k, "old_value", val, "new_value", v)
			ssoSettings.Settings[k] = v
		}
	}

	return r.apiClient.UpdateSsoSettings(ctx, "generic_oauth", ssoSettings)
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
func (r *GrafanaConfigReconciler) buildOrgMapping(
	ctx context.Context,
	ext *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
	orgIDMap map[string]string,
) string {
	log := logf.FromContext(ctx)

	mtoList, err := getTenants(ctx, r.client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
		return ""
	}
	log.V(1).Info("got Tenant resources", "tenants", mtoList.Items)

	var result string

	for _, ten := range mtoList.Items {
		orgID, ok := orgIDMap[ten.Name]
		if !ok {
			log.V(1).Info("no Grafana org found for tenant", "tenant", ten.Name)
			continue
		}

		trm := ext.Spec.TenantRoleMapping

		// Owner group → orgID → owner role
		ownerGroup := r.rolePatternTemplate(ten, "owner", trm.Owner)
		if strings.TrimSpace(ownerGroup) != "" {
			result += fmt.Sprintf(
				strOrgMappingFormat,
				ownerGroup,
				orgID,
				utils.GrafanaRoleTypeToString(trm.Owner.GrafanaRole),
			)
		}

		// Editor group → orgID → editor role
		editorGroup := r.rolePatternTemplate(ten, "editor", trm.Editor)
		if strings.TrimSpace(editorGroup) != "" {
			result += fmt.Sprintf(
				strOrgMappingFormat,
				editorGroup,
				orgID,
				utils.GrafanaRoleTypeToString(trm.Editor.GrafanaRole),
			)
		}

		// Viewer group → orgID → viewer role
		viewerGroup := r.rolePatternTemplate(ten, "viewer", trm.Viewer)
		if strings.TrimSpace(viewerGroup) != "" {
			result += fmt.Sprintf(
				strOrgMappingFormat,
				viewerGroup,
				orgID,
				utils.GrafanaRoleTypeToString(trm.Viewer.GrafanaRole),
			)
		}
	}

	return strings.TrimSuffix(result, ",")
}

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

	// Get tenants (same pattern as buildOrgAttributePath)
	mtoList, err := getTenants(ctx, r.client)
	if err != nil {
		log.Error(err, "failed to get Tenant resources for roleAttributePath")
		return ""
	}
	// If there are no tenants, we will still allow cluster-wide admin rules below.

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

	// 1) Cluster-wide admin patterns: use Admin.Pattern as-is (no tenant templating)
	adminEntry := ext.Spec.TenantRoleMapping.Admin
	exprs = append(exprs, looper(adminEntry.Pattern, adminEntry.GrafanaRole)...)

	// 2) Tenant-dependent roles: owner/editor/viewer, with template expansion
	for _, ten := range mtoList.Items {
		ownerEntry := ext.Spec.TenantRoleMapping.Owner
		editorEntry := ext.Spec.TenantRoleMapping.Editor
		viewerEntry := ext.Spec.TenantRoleMapping.Viewer

		if ownerEntry.Pattern != "" {
			ownerPat := r.rolePatternTemplate(ten, "owner", ownerEntry)
			if ownerPat != "" {
				exprs = append(exprs, looper(ownerPat, ownerEntry.GrafanaRole)...)
			}
		}

		if editorEntry.Pattern != "" {
			editorPat := r.rolePatternTemplate(ten, "editor", editorEntry)
			if editorPat != "" {
				exprs = append(exprs, looper(editorPat, editorEntry.GrafanaRole)...)
			}
		}

		if viewerEntry.Pattern != "" {
			viewerPat := r.rolePatternTemplate(ten, "viewer", viewerEntry)
			if viewerPat != "" {
				exprs = append(exprs, looper(viewerPat, viewerEntry.GrafanaRole)...)
			}
		}
	}

	// 3) Fallback
	fallback := r.getFallbackRole(ext)

	if len(exprs) == 0 {
		// no conditions at all, just fallback
		return fmt.Sprintf("'%s'", fallback)
	}

	return fmt.Sprintf("%s || '%s'", strings.Join(exprs, " || "), fallback)
}

func (r *GrafanaConfigReconciler) rolePatternTemplate(
	tenant v1beta3.Tenant,
	role string,
	entry extv1alpha1.TenantRoleMappingEntry,
) string {
	log := logf.FromContext(context.TODO())
	tmpl := utils.NewRoleMappingTemplate(tenant.Name, role)
	t, err := template.New(tenant.Name + "_" + role).Parse(entry.Pattern)
	if err != nil {
		log.V(1).Info("failed to parse role pattern template", "tenant", tenant.Name, "pattern", entry.Pattern, "error", err.Error())
		return entry.Pattern
	}

	builder := &strings.Builder{}
	if err := t.Execute(builder, tmpl); err != nil {
		log.V(1).Info("failed to execute role pattern template", "tenant", tenant.Name, "pattern", entry.Pattern, "error", err.Error())
		return entry.Pattern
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
