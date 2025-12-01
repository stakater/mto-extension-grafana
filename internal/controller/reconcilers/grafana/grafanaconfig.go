package grafana

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"text/template"

	userv1 "github.com/openshift/api/user/v1"
	//mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	"github.com/stakater-ab/tenant-operator/api/v1beta3"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

const strOrgMappingFormat = "%s:%s:%s,"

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

func (r *GrafanaConfigReconciler) ssoSettings(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) error {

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
	roleAttributePath := r.buildRoleAttributePath(cr, vars)
	if roleAttributePath == "" {
		log.V(1).Error(nil, "no TenantRoleAttributePath defined, skipping SSO configuration")
		return nil
	}
	orgMapping := r.buildOrgMapping(ctx, cr, vars)
	if orgMapping == "" {
		log.V(1).Error(nil, "no TenantOrgMapping defined, skipping SSO configuration")
		return nil
	}

	var settings = map[string]string{
		"enabled":                 "true",
		"allowSignUp":             "true",
		"autoLogin":               "true",
		"name":                    "Sign in with OAuth2",
		"clientId":                vars.Idp.ClientID,
		"clientSecret":            vars.Idp.ClientSecret,
		"scopes":                  vars.Idp.Scope,
		"allowAssignGrafanaAdmin": "true",
		"useRefreshToken":         "true",
		"emailAttributePath":      vars.Idp.EmailAttributePath,
		"loginAttributePath":      vars.Idp.LoginAttributePath,
		"nameAttributePath":       vars.Idp.NameAttributePath,
		"authUrl":                 vars.Idp.AuthUrl,
		"tokenUrl":                vars.Idp.Issuer,
		"apiUrl":                  vars.Idp.Issuer,
		"roleAttributeStrict":     "true",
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
			ssoSettings.Settings[k] = val
		}
	}

	return r.apiClient.UpdateSsoSettings(ctx, "generic_oauth", ssoSettings)
}

// The resulting JMESPath must return an array/list/slice
func (r *GrafanaConfigReconciler) buildOrgAttributePath(ctx context.Context, ext *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) string {
	log := logf.FromContext(ctx)
	mtoList, err := getTenants(ctx, r.client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
		return ""
	}

	// Simple pluralization check
	if !strings.HasSuffix(strings.ToLower(vars.Idp.OrgAttributeName), "s") {
		return fmt.Sprintf("[%s]", vars.Idp.OrgAttributeName)
	}

	looper := func(pattern string) string {
		var result string
		if strings.Contains(pattern, "||") {
			for part := range strings.SplitSeq(pattern, "||") {
				result += fmt.Sprintf("contains(@, '%s') || ", strings.TrimSpace(part))
			}
		} else {
			result += fmt.Sprintf("contains(@, '%s') || ", pattern)
		}
		return strings.TrimSuffix(result, " || ")
	}

	var result string
	result = fmt.Sprintf("(%s[?", vars.Idp.OrgAttributeName)
	for _, ten := range mtoList.Items {
		strAdmin := r.rolePatternTemplate(ten, "admin", ext.Spec.TenantRoleMapping.Admin)
		strOwner := r.rolePatternTemplate(ten, "owner", ext.Spec.TenantRoleMapping.Owner)
		strEditor := r.rolePatternTemplate(ten, "editor", ext.Spec.TenantRoleMapping.Editor)
		strViewer := r.rolePatternTemplate(ten, "viewer", ext.Spec.TenantRoleMapping.Viewer)

		if strAdmin != "" {
			result += looper(strAdmin) + " || "
		}
		if strOwner != "" {
			result += looper(strOwner) + " || "
		}
		if strEditor != "" {
			result += looper(strEditor) + " || "
		}
		if strViewer != "" {
			result += looper(strViewer) + " || "
		}
	}
	result = strings.TrimSuffix(result, " || ")
	result += "])"
	return result
}

// buildOrgMapping builds the org_mapping string for Grafana SSO settings based on the TenantRoleMapping in the Grafana spec.
// It returns a string in the format expected by Grafana, mapping groups to roles.
// If no TenantRoleMapping is defined, it returns an empty string.
// Wildcard '*' can be used to assign a role to all users not matched by other mappings.
// The format is: "<user_group>:<org_name>:<Role>,<user_group>:<org_name>:<Role>,*:<org_name>:<Role>"
// Example output:
// org_foo:org_foo:Viewer,org_bar:org_bar:Editor,*:org_baz:Editor
func (r *GrafanaConfigReconciler) buildOrgMapping(ctx context.Context, ext *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) string {
	log := logf.FromContext(ctx)
	groupList := userv1.GroupList{}
	if err := r.client.List(ctx, &groupList); err != nil || len(groupList.Items) == 0 {
		log.V(1).Info("failed to list OpenShift Group resources")
	}

	if len(groupList.Items) > 0 {
		return r.buildOrgMappingOpenShift(ctx, ext, &groupList)
	}

	mtoList, err := getTenants(ctx, r.client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
	}
	log.V(1).Info("got Tenant resources", "tenants", mtoList.Items)
	var (
		result    string
		groupName string
	)
	isPlural := strings.HasSuffix(strings.ToLower(vars.Idp.OrgAttributeName), "s")

	for _, ten := range mtoList.Items {
		if isPlural && groupName != "" {
			result += r.orgMap(groupName, ten, ext)
			continue
		}

		for _, user := range ten.Spec.AccessControl.Owners.Users {
			result += fmt.Sprintf(strOrgMappingFormat, user, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
		}
		for _, user := range ten.Spec.AccessControl.Editors.Users {
			result += fmt.Sprintf(strOrgMappingFormat, user, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
		}
		for _, user := range ten.Spec.AccessControl.Viewers.Users {
			result += fmt.Sprintf(strOrgMappingFormat, user, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
		}
	}

	return strings.TrimSuffix(result, ",")
}

func (r *GrafanaConfigReconciler) buildOrgMappingOpenShift(ctx context.Context, ext *extv1alpha1.Grafana, groupList *userv1.GroupList) string {
	log := logf.FromContext(ctx)
	mtoList, err := getTenants(ctx, r.client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
	}

	var result string
	for _, ten := range mtoList.Items {
		for _, grp := range groupList.Items {
			//if !strings.HasPrefix(strings.ToLower(grp.Name), strings.ToLower(ten.Name)) {
			//	continue
			//}

			result += r.orgMap(grp.Name, ten, ext)
		}
	}
	result = strings.TrimSuffix(result, ",")

	return result
}

func (r *GrafanaConfigReconciler) buildRoleAttributePath(ext *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) string {
	looper := func(entry *extv1alpha1.TenantRoleMappingEntry) string {
		var result string
		if strings.HasSuffix(strings.ToLower(vars.Idp.RoleAttributeName), "s") {
			if strings.Contains(entry.Pattern, "||") {
				result += "("
				for part := range strings.SplitSeq(entry.Pattern, "||") {
					result += fmt.Sprintf(
						"contains(join(' ', %s), '%s') || ",
						vars.Idp.RoleAttributeName,
						strings.TrimSpace(part),
					)
				}
				result += fmt.Sprintf(") && '%s'", string(entry.GrafanaRole))
			} else {
				result += fmt.Sprintf(
					"contains(join(' ', %s), '%s') && '%s'",
					vars.Idp.RoleAttributeName,
					strings.TrimSpace(entry.Pattern),
					string(entry.GrafanaRole),
				)
			}
		} else {
			if strings.Contains(entry.Pattern, "||") {
				result += "("
				for part := range strings.SplitSeq(entry.Pattern, "||") {
					result += fmt.Sprintf(
						"contains(%s, '%s') || ",
						vars.Idp.RoleAttributeName,
						strings.TrimSpace(part),
					)
				}
				result += fmt.Sprintf(") && '%s'", string(entry.GrafanaRole))
			} else {
				result += fmt.Sprintf(
					"contains(%s, '%s') && '%s'",
					vars.Idp.RoleAttributeName,
					strings.TrimSpace(entry.Pattern),
					string(entry.GrafanaRole),
				)
			}
		}
		return result + " || "
	}

	var result string
	result += looper(&ext.Spec.TenantRoleMapping.Admin)
	result += looper(&ext.Spec.TenantRoleMapping.Owner)
	result += looper(&ext.Spec.TenantRoleMapping.Editor)
	result += looper(&ext.Spec.TenantRoleMapping.Viewer)
	result += fmt.Sprintf("'%s'", r.getFallbackRole(ext))

	return result
}

func (r *GrafanaConfigReconciler) rolePatternTemplate(tenant v1beta3.Tenant, role string, entry extv1alpha1.TenantRoleMappingEntry) string {
	log := logf.FromContext(context.TODO())
	tmpl := utils.NewRoleMappingTemplate(tenant.Name, role)
	t, err := template.New(tenant.Name + "_" + role).Parse(entry.Pattern)
	if err != nil {
		log.V(1).Info("failed to parse owner pattern template", "tenant", tenant.Name, "pattern", entry.Pattern, "error", err.Error())
		return entry.Pattern
	}

	builder := &strings.Builder{}
	if err := t.Execute(builder, tmpl); err != nil {
		log.V(1).Info("failed to parse owner pattern template", "tenant", tenant.Name, "pattern", entry.Pattern, "error", err.Error())
		return entry.Pattern
	}
	return builder.String()
}

func (r *GrafanaConfigReconciler) orgMap(groupName string, ten v1beta3.Tenant, ext *extv1alpha1.Grafana) string {
	log := logf.FromContext(context.TODO()).WithName("orgMap")

	strOwner := r.rolePatternTemplate(ten, "owner", ext.Spec.TenantRoleMapping.Owner)
	if strOwner != "" && strings.Contains(groupName, strOwner) {
		return fmt.Sprintf(strOrgMappingFormat, groupName, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Owner.GrafanaRole))
	} else {
		log.V(1).Info("Skipping group for owner role", "pattern", strOwner, "tenant", ten, "ext", ext.Spec.TenantRoleMapping.Owner)
	}

	strEditor := r.rolePatternTemplate(ten, "editor", ext.Spec.TenantRoleMapping.Editor)
	if strEditor != "" && strings.Contains(groupName, strEditor) {
		return fmt.Sprintf(strOrgMappingFormat, groupName, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
	} else {
		log.V(1).Info("Skipping group for editor role", "pattern", strEditor, "tenant", ten, "ext", ext.Spec.TenantRoleMapping.Editor)
	}

	strViewer := r.rolePatternTemplate(ten, "viewer", ext.Spec.TenantRoleMapping.Viewer)
	if strViewer != "" && strings.Contains(groupName, strViewer) {
		return fmt.Sprintf(strOrgMappingFormat, groupName, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
	} else {
		log.V(1).Info("Skipping group for viewer role", "pattern", strViewer, "tenant", ten, "ext", ext.Spec.TenantRoleMapping.Viewer)
	}

	log.V(1).Error(nil, "No match found", "tenant", ten)
	return ""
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
