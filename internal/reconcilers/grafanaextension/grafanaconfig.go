package grafanaextension

import (
	"context"
	"fmt"
	"strings"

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
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/reconcilers"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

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
	grafana := &grafanav1beta1.Grafana{}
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

	mtoList, err := getTenants(r.client)
	if err != nil {
		return err
	}

	if len(mtoList.Items) == 0 {
		log.V(1).Error(err, "failed to list Tenant resources, there is no reason to continue")
		return err
	}

	if !isTruthful(sso.Settings["enabled"]) {
		sso.Settings["enabled"] = "true"
	}
	if !isTruthful(sso.Settings["allow_sign_up"]) {
		sso.Settings["allow_sign_up"] = "true"
	}
	if !isTruthful(sso.Settings["auto_login"]) {
		sso.Settings["auto_login"] = "true"
	}
	if sso.Settings["name"] == "" {
		sso.Settings["name"] = "Sign in with OAuth2"
	}
	if sso.Settings["client_id"] == "" {
		sso.Settings["client_id"] = ssoDetails.ClientID
	}
	if sso.Settings["client_secret"] != "" {
		sso.Settings["client_secret"] = ssoDetails.ClientSecret
	}
	if sso.Settings["scopes"] != "" {
		sso.Settings["scopes"] = "openid email profile groups offline_access"
	}
	if !isTruthful(sso.Settings["allow_assign_grafana_admin"]) {
		sso.Settings["allow_assign_grafana_admin"] = "true"
	}
	if !isTruthful(sso.Settings["use_refresh_token"]) {
		sso.Settings["use_refresh_token"] = "true"
	}
	if sso.Settings["email_attribute_path"] != "email" {
		sso.Settings["email_attribute_path"] = "email"
	}
	if sso.Settings["login_attribute_path"] != "preferred_username" {
		sso.Settings["login_attribute_path"] = "preferred_username"
	}
	if sso.Settings["name_attribute_path"] != "full_name" {
		sso.Settings["name_attribute_path"] = "full_name"
	}
	if sso.Settings["auth_url"] != ssoDetails.Issuer+"/dex/auth" {
		sso.Settings["auth_url"] = ssoDetails.Issuer + "/dex/auth"
	}
	if sso.Settings["token_url"] != ssoDetails.Issuer+"/dex/token" {
		sso.Settings["token_url"] = ssoDetails.Issuer + "/dex/token"
	}
	if sso.Settings["api_url"] != ssoDetails.Issuer+"/dex/api" {
		sso.Settings["api_url"] = ssoDetails.Issuer + "/dex/api"
	}
	if !isTruthful(sso.Settings["role_attribute_strict"]) {
		sso.Settings["role_attribute_strict"] = "true"
	}
	if !isTruthful(sso.Settings["auto_assign_org"]) {
		sso.Settings["auto_assign_org"] = "true"
	}
	if sso.Settings["auto_assign_org_role"] != "" {
		log.V(1).Error(nil, "'[auth.generic_auth].auto_assign_org_role' setting is known to disturb the behavior of the configuration set by the operator")
		//sso.Settings["auto_assign_org_role"] = ""
	}

	orgAttributePath := r.buildOrgAttributePath(cr)
	if sso.Settings["org_attribute_path"] != orgAttributePath && orgAttributePath != "" {
		sso.Settings["org_attribute_path"] = orgAttributePath
	}
	orgMapping := r.buildOrgMapping(ctx, cr)
	if sso.Settings["org_mapping"] != orgMapping && orgMapping != "" {
		sso.Settings["org_mapping"] = orgMapping
	}
	roleAttributePath := r.buildRoleAttributePath(cr)
	if sso.Settings["role_attribute_path"] != roleAttributePath && roleAttributePath != "" {
		sso.Settings["role_attribute_path"] = roleAttributePath
	}

	r.apiClient.UpdateSsoSettings("generic-oauth", sso)

	return nil
}

func isTruthful(v any) bool {
	switch v := v.(type) {
	case bool:
		return v
	case string:
		return v == "true"
	default:
		return false
	}
}

func (r *GrafanaConfigReconciler) buildOrgAttributePath(ext *extv1alpha1.GrafanaExtension) string {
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
	if ext.Spec.TenantRoleMapping.Admin.Pattern != "" {
		result += looper(ext.Spec.TenantRoleMapping.Admin.Pattern) + " || "
	}
	if ext.Spec.TenantRoleMapping.Owner.Pattern != "" {
		result += looper(ext.Spec.TenantRoleMapping.Owner.Pattern) + " || "
	}
	if ext.Spec.TenantRoleMapping.Editor.Pattern != "" {
		result += looper(ext.Spec.TenantRoleMapping.Editor.Pattern) + " || "
	}
	if ext.Spec.TenantRoleMapping.Viewer.Pattern != "" {
		result += looper(ext.Spec.TenantRoleMapping.Viewer.Pattern) + " || "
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
	var result string
	for _, ten := range mtoList.Items {
		if len(ten.Spec.AccessControl.Owners.Users) > 0 || len(ten.Spec.AccessControl.Owners.Groups) > 0 {
			result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-owner", ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
		}
		if len(ten.Spec.AccessControl.Editors.Users) > 0 || len(ten.Spec.AccessControl.Editors.Groups) > 0 {
			result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-editor", ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
		}
		if len(ten.Spec.AccessControl.Viewers.Users) > 0 || len(ten.Spec.AccessControl.Viewers.Groups) > 0 {
			result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-viewer", ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
		}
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
			if !strings.HasPrefix(grp.Name, ten.Name) {
				continue
			}

			if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Owner.Pattern) {
				result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
			}
			if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Editor.Pattern) {
				result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
			}
			if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Viewer.Pattern) {
				result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, utils.GrafanaRoleTypeToString(ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
			}
		}
	}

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
