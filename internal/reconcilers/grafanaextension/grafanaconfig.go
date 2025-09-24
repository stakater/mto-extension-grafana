package grafanaextension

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

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/reconcilers"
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

func (r *GrafanaConfigReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.GrafanaExtension, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("GrafanaConfig")
	grafana, err := findGrafanaInstance(r.client, cr)
	if grafana == nil || err != nil {
		log.V(1).Error(err, "failed to find Grafana resource, there is no reason to continue")
		return metav1.ConditionFalse, err
	}

	if r.apiClient, err = getApiClient(r.client, cr); err != nil {
		return metav1.ConditionFalse, err
	}

	if err := r.ssoSettings(ctx, cr); err != nil {
		return metav1.ConditionFalse, err
	}

	return metav1.ConditionTrue, nil
}

func (r *GrafanaConfigReconciler) ssoSettings(ctx context.Context, cr *extv1alpha1.GrafanaExtension) error {

	log := logf.FromContext(ctx)
	sso, err := r.apiClient.GetSsoSettings("generic-oauth")
	if err != nil {
		return err
	}
	if sso == nil {
		sso = &api.GrafanaSsoSettings{}
	}
	if len(sso.Settings) == 0 {
		sso.Settings = make(map[string]any)
	}

	ssoDetails, err := utils.GetSsoDetails(r.client, ctx, cr)
	if err != nil {
		return err
	}

	orgAttributePath := r.buildOrgAttributePath(ctx, cr)
	if orgAttributePath == "" {
		log.V(1).Info("no TenantOrgAttributePath defined, skipping SSO configuration")
		return nil
	}
	orgMapping := r.buildOrgMapping(ctx, cr)
	if orgMapping == "" {
		log.V(1).Info("no TenantOrgMapping defined, skipping SSO configuration")
		return nil
	}
	roleAttributePath := r.buildRoleAttributePath(cr)
	if roleAttributePath == "" {
		log.V(1).Info("no TenantRoleAttributePath defined, skipping SSO configuration")
		return nil
	}

	var settings = map[string]string{
		"enabled":                    "true",
		"allow_sign_up":              "true",
		"auto_login":                 "true",
		"name":                       "Sign in with OAuth2",
		"client_id":                  ssoDetails.ClientID,
		"client_secret":              ssoDetails.ClientSecret,
		"scopes":                     "openid email profile groups offline_access",
		"allow_assign_grafana_admin": "true",
		"use_refresh_token":          "true",
		"email_attribute_path":       "email",
		"login_attribute_path":       "preferred_username",
		"name_attribute_path":        "full_name",
		"auth_url":                   ssoDetails.Issuer + "/dex/auth",
		"token_url":                  ssoDetails.Issuer + "/dex/token",
		"api_url":                    ssoDetails.Issuer + "/dex/api",
		"role_attribute_strict":      "true",
		"auto_assign_org":            "true",
		"auto_assign_org_role":       "",
		"org_attribute_path":         orgAttributePath,
		"org_mapping":                orgMapping,
		"role_attribute_path":        roleAttributePath,
	}

	no_enforce := []string{
		"name",
		"scopes",
		"email_attribute_path",
		"login_attribute_path",
		"name_attribute_path",
	}

	for k, v := range settings {
		rawValue, ok := sso.Settings[k]
		val := fmt.Sprintf("%v", rawValue)

		if k == "auto_assign_org_role" && val != "" {
			log.V(1).Error(nil, "'[auth.generic_auth].auto_assign_org_role' setting is known to disturb the behavior of the configuration set by the operator")
		}

		if !ok || trimStr(val) == "" {
			sso.Settings[k] = v
		} else if val != v && !slices.Contains(no_enforce, k) {
			log.Info("overriding existing setting", "key", k, "old_value", val, "new_value", v)
			sso.Settings[k] = val
		}
	}

	return r.apiClient.UpdateSsoSettings("generic-oauth", sso)
}

func (r *GrafanaConfigReconciler) buildOrgAttributePath(ctx context.Context, ext *extv1alpha1.GrafanaExtension) string {
	log := logf.FromContext(ctx)
	mtoList, err := getTenants(r.client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
	}

	looper := func(pattern string) string {
		var result string
		if strings.Contains(pattern, "||") {
			for _, part := range strings.Split(pattern, "||") {
				result += fmt.Sprintf("contains(@, '%s') || ", strings.TrimSpace(part))
			}
		} else {
			result += fmt.Sprintf("contains(@, '%s') || ", pattern)
		}
		return strings.TrimSuffix(result, " || ")
	}

	var result string
	result += "(groups[?"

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

// buildOrgMapping builds the org_mapping string for Grafana SSO settings based on the TenantRoleMapping in the GrafanaExtension spec.
// It returns a string in the format expected by Grafana, mapping groups to roles.
// If no TenantRoleMapping is defined, it returns an empty string.
// Wildcard '*' can be used to assign a role to all users not matched by other mappings.
// The format is: "<user_group>:<org_name>:<Role>,<user_group>:<org_name>:<Role>,*:<org_name>:<Role>"
// Example output:
// org_foo:org_foo:Viewer,org_bar:org_bar:Editor,*:org_baz:Editor
func (r *GrafanaConfigReconciler) buildOrgMapping(ctx context.Context, ext *extv1alpha1.GrafanaExtension) string {
	log := logf.FromContext(ctx)
	groupList := userv1.GroupList{}
	if err := r.client.List(ctx, &groupList); err != nil || len(groupList.Items) == 0 {
		log.V(1).Info("failed to list OpenShift Group resources")
	}

	if len(groupList.Items) > 0 {
		return r.buildOrgMappingOpenShift(ctx, ext, &groupList)
	}

	mtoList, err := getTenants(r.client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
	}
	var (
		result    string
		groupName string
	)
	for _, ten := range mtoList.Items {

		strOwner := r.rolePatternTemplate(ten, "owner", ext.Spec.TenantRoleMapping.Owner)
		if strOwner != "" && strings.Contains(groupName, strOwner) {
			result += fmt.Sprintf(strOrgMappingFormat, groupName, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
			continue
		}

		strEditor := r.rolePatternTemplate(ten, "editor", ext.Spec.TenantRoleMapping.Editor)
		if strEditor != "" && strings.Contains(groupName, strEditor) {
			result += fmt.Sprintf(strOrgMappingFormat, groupName, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
			continue
		}

		strViewer := r.rolePatternTemplate(ten, "viewer", ext.Spec.TenantRoleMapping.Viewer)
		if strViewer != "" && strings.Contains(groupName, strViewer) {
			result += fmt.Sprintf(strOrgMappingFormat, groupName, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
			continue
		}

		//if len(ten.Spec.AccessControl.Owners.Users) > 0 || len(ten.Spec.AccessControl.Owners.Groups) > 0 {
		//	result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-owner", ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
		//}
		//if len(ten.Spec.AccessControl.Editors.Users) > 0 || len(ten.Spec.AccessControl.Editors.Groups) > 0 {
		//	result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-editor", ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
		//}
		//if len(ten.Spec.AccessControl.Viewers.Users) > 0 || len(ten.Spec.AccessControl.Viewers.Groups) > 0 {
		//	result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-viewer", ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
		//}
	}

	return strings.TrimSuffix(result, ",")
}

func (r *GrafanaConfigReconciler) buildOrgMappingOpenShift(ctx context.Context, ext *extv1alpha1.GrafanaExtension, groupList *userv1.GroupList) string {
	log := logf.FromContext(ctx)
	mtoList, err := getTenants(r.client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
	}

	var result string
	for _, ten := range mtoList.Items {
		for _, grp := range groupList.Items {
			if !strings.HasPrefix(strings.ToLower(grp.Name), strings.ToLower(ten.Name)) {
				continue
			}

			strOwner := r.rolePatternTemplate(ten, "owner", ext.Spec.TenantRoleMapping.Owner)
			if strOwner != "" && strings.Contains(grp.Name, strOwner) {
				result += fmt.Sprintf(strOrgMappingFormat, grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
				continue
			}

			strEditor := r.rolePatternTemplate(ten, "editor", ext.Spec.TenantRoleMapping.Editor)
			if strEditor != "" && strings.Contains(grp.Name, strEditor) {
				result += fmt.Sprintf(strOrgMappingFormat, grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
				continue
			}

			strViewer := r.rolePatternTemplate(ten, "viewer", ext.Spec.TenantRoleMapping.Viewer)
			if strViewer != "" && strings.Contains(grp.Name, strViewer) {
				result += fmt.Sprintf(strOrgMappingFormat, grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
				continue
			}

			//if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Owner.Pattern) {
			//	result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
			//}
			//if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Editor.Pattern) {
			//	result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
			//}
			//if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Viewer.Pattern) {
			//	result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
			//}
		}
	}
	result = strings.TrimSuffix(result, ",")

	return result
}

func (r *GrafanaConfigReconciler) buildRoleAttributePath(ext *extv1alpha1.GrafanaExtension) string {
	looper := func(entry *extv1alpha1.TenantRoleMappingEntry) string {
		var result string
		if strings.Contains(entry.Pattern, "||") {
			result += "("
			for _, part := range strings.Split(entry.Pattern, "||") {
				result += fmt.Sprintf("contains(join(' ', groups), '%s') || ", strings.TrimSpace(part))
			}
			result += fmt.Sprintf(") && '%s'", string(entry.GrafanaRole))
		} else {
			result += fmt.Sprintf("contains(join(' ', groups), '%s') && '%s'", strings.TrimSpace(entry.Pattern), string(entry.GrafanaRole))
		}
		return result + " || "
	}

	var result string
	result += looper(&ext.Spec.TenantRoleMapping.Admin)
	result += looper(&ext.Spec.TenantRoleMapping.Owner)
	result += looper(&ext.Spec.TenantRoleMapping.Editor)
	result += looper(&ext.Spec.TenantRoleMapping.Viewer)

	result += "'"
	switch ext.Spec.TenantRoleMapping.Fallback {
	case extv1alpha1.FallbackStrategyDeny:
		result += utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaNone)
	case extv1alpha1.FallbackStrategyAllow:
		result += utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	case extv1alpha1.FallbackStrategyAdmin:
		result += utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaAdmin)
	case extv1alpha1.FallbackStrategyEditor:
		result += utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaEditor)
	case extv1alpha1.FallbackStrategyViewer:
		result += utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	default:
		result += utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	}
	result += "'"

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
