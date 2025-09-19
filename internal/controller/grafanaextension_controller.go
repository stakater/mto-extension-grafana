/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	// internal utils
	userv1 "github.com/openshift/api/user/v1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// GrafanaExtensionReconciler reconciles a GrafanaExtension object
type GrafanaExtensionReconciler struct {
	client.Client
	Scheme *runtime.Scheme
	Log    logr.Logger

	apiClient api.Client
}

// +kubebuilder:rbac:groups=telemetry.mto.stakater.com,resources=grafanaextensions,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=telemetry.mto.stakater.com,resources=grafanaextensions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=telemetry.mto.stakater.com,resources=grafanaextensions/finalizers,verbs=update

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the GrafanaExtension object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.21.0/pkg/reconcile
func (r *GrafanaExtensionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := r.Log.WithValues("request", req.Name)
	log.Info("unable to reflect over type", "type", fmt.Sprintf("%T", req))

	var ext extv1alpha1.GrafanaExtension
	if err := r.Get(ctx, req.NamespacedName, &ext); err != nil {
		return ctrl.Result{}, err
	}
	var ns corev1.Namespace
	if err := r.Get(ctx, client.ObjectKey{Name: ext.Namespace}, &ns); err != nil {
		return ctrl.Result{}, err
	}

	var mtoList mto.TenantList
	err := r.List(ctx, &mtoList)
	if err != nil || len(mtoList.Items) == 0 {
		log.Error(err, "failed to list Tenant resources, there is no reason to continue")
		return ctrl.Result{}, err
	}

	// Mark TenantsReconciled as Reconciling while we work (if ext exists).
	utils.SetCondGen(&ext, extv1alpha1.CondTenantsReconciled, metav1.ConditionFalse, extv1alpha1.ReasonReconciling, "Reconciling tenants.")
	_ = r.patchStatus(ctx, &ext)

	err = r.verifyAndUpdateSSOSettings(ctx, &ext, &mtoList)
	if err != nil {
		log.Error(err, "settings update failed")

		utils.SetCondGen(&ext, extv1alpha1.CondTenantsReconciled, metav1.ConditionFalse, extv1alpha1.ReasonError, err.Error())
		_ = r.patchStatus(ctx, &ext)

		return ctrl.Result{}, err
	}

	utils.RemoveCondGen(&ext, extv1alpha1.CondTenantsReconciled)
	_ = r.patchStatus(ctx, &ext)

	utils.RemoveCondGen(&ext, extv1alpha1.CondTenantsReconciled)
	utils.SetCondGen(&ext, extv1alpha1.CondTenantsReconciled, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "All tenants reconciled.")
	_ = r.patchStatus(ctx, &ext)

	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *GrafanaExtensionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&extv1alpha1.GrafanaExtension{}).
		Named("grafanaextension").
		Complete(r)
}

// --- SSO settings ---

func (r *GrafanaExtensionReconciler) verifyAndUpdateSSOSettings(ctx context.Context, ext *extv1alpha1.GrafanaExtension, mtoList *mto.TenantList) error {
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

	ssoDetails, err := utils.GetSsoDetails(r.Client, ctx, ext)
	if err != nil {
		return err
	}

	if len(mtoList.Items) == 0 {
		r.Log.Error(err, "failed to list Tenant resources, there is no reason to continue")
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
		r.Log.Error(nil, "'[auth.generic_auth].auto_assign_org_role' setting is known to disturb the behavior of the configuration set by the operator")
		//sso.Settings["auto_assign_org_role"] = ""
	}

	orgAttributePath := r.buildOrgAttributePath(ext)
	if sso.Settings["org_attribute_path"] != orgAttributePath && orgAttributePath != "" {
		sso.Settings["org_attribute_path"] = orgAttributePath
	}
	orgMapping := r.buildOrgMapping(ctx, ext)
	if sso.Settings["org_mapping"] != orgMapping && orgMapping != "" {
		sso.Settings["org_mapping"] = orgMapping
	}
	roleAttributePath := r.buildRoleAttributePath(ext)
	if sso.Settings["role_attribute_path"] != roleAttributePath && roleAttributePath != "" {
		sso.Settings["role_attribute_path"] = roleAttributePath
	}

	return r.apiClient.UpdateSsoSettings("generic-oauth", sso)
}

func (r *GrafanaExtensionReconciler) buildOrgAttributePath(ext *extv1alpha1.GrafanaExtension) string {
	if ext.Spec.TenantRoleMapping == nil {
		return ""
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
	if ext.Spec.TenantRoleMapping.Admin != nil {
		result += looper(ext.Spec.TenantRoleMapping.Admin.Pattern) + " || "
	}
	if ext.Spec.TenantRoleMapping.Owner != nil {
		result += looper(ext.Spec.TenantRoleMapping.Owner.Pattern) + " || "
	}
	if ext.Spec.TenantRoleMapping.Editor != nil {
		result += looper(ext.Spec.TenantRoleMapping.Editor.Pattern) + " || "
	}
	if ext.Spec.TenantRoleMapping.Viewer != nil {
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
func (r *GrafanaExtensionReconciler) buildOrgMapping(ctx context.Context, ext *extv1alpha1.GrafanaExtension) string {
	if ext.Spec.TenantRoleMapping == nil {
		return ""
	}

	var mtoList mto.TenantList
	err := r.List(ctx, &mtoList)
	if err != nil || len(mtoList.Items) == 0 {
		r.Log.Error(err, "failed to list Tenant resources, there is no reason to continue")
		return ""
	}
	var groupList userv1.GroupList
	err = r.List(ctx, &groupList)
	if err != nil || len(groupList.Items) == 0 {
		r.Log.Info("failed to list OpenShift Group resources")
	}

	if len(groupList.Items) > 0 {
		return r.buildOrgMappingOpenShift(ext, &mtoList, &groupList)
	}

	var result string
	for _, ten := range mtoList.Items {
		if len(ten.Spec.AccessControl.Owners.Users) > 0 || len(ten.Spec.AccessControl.Owners.Groups) > 0 {
			result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-owner", ten.Name, GrafanaRoleTypeToString(*ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
		}
		if len(ten.Spec.AccessControl.Editors.Users) > 0 || len(ten.Spec.AccessControl.Editors.Groups) > 0 {
			result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-editor", ten.Name, GrafanaRoleTypeToString(*ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
		}
		if len(ten.Spec.AccessControl.Viewers.Users) > 0 || len(ten.Spec.AccessControl.Viewers.Groups) > 0 {
			result += fmt.Sprintf("%s:%s:%s,", ten.Name+"-viewer", ten.Name, GrafanaRoleTypeToString(*ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
		}
	}

	return strings.TrimSuffix(result, ",")
}

func (r *GrafanaExtensionReconciler) buildOrgMappingOpenShift(ext *extv1alpha1.GrafanaExtension, mtoList *mto.TenantList, groupList *userv1.GroupList) string {
	var result string
	for _, ten := range mtoList.Items {
		for _, grp := range groupList.Items {
			if strings.HasPrefix(grp.Name, ten.Name) == false {
				continue
			}

			if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Owner.Pattern) {
				result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, GrafanaRoleTypeToString(*ext.Spec.TenantRoleMapping.Admin.GrafanaRole))
			}
			if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Editor.Pattern) {
				result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, GrafanaRoleTypeToString(*ext.Spec.TenantRoleMapping.Editor.GrafanaRole))
			}
			if strings.Contains(grp.Name, ext.Spec.TenantRoleMapping.Viewer.Pattern) {
				result += fmt.Sprintf("%s:%s:%s,", grp.Name, ten.Name, GrafanaRoleTypeToString(*ext.Spec.TenantRoleMapping.Viewer.GrafanaRole))
			}
		}
	}

	return result
}

func (r *GrafanaExtensionReconciler) buildRoleAttributePath(ext *extv1alpha1.GrafanaExtension) string {
	if ext.Spec.TenantRoleMapping == nil {
		return ""
	}

	looper := func(entry *extv1alpha1.TenantRoleMappingEntry) string {
		var result string
		if strings.Contains(entry.Pattern, "||") {
			result += "("
			for _, part := range strings.Split(entry.Pattern, "||") {
				result += fmt.Sprintf("contains(join(' ', groups), '%s') || ", strings.TrimSpace(part))
			}
			result += fmt.Sprintf(") && '%s'", entry.GrafanaRole)
		} else {
			result += fmt.Sprintf("contains(join(' ', groups), '%s') && '%s'", strings.TrimSpace(entry.Pattern), entry.GrafanaRole)
		}
		return result + " || "
	}

	var result string
	if ext.Spec.TenantRoleMapping.Admin != nil {
		result += looper(ext.Spec.TenantRoleMapping.Admin)
	}
	if ext.Spec.TenantRoleMapping.Owner != nil {
		result += looper(ext.Spec.TenantRoleMapping.Owner)
	}
	if ext.Spec.TenantRoleMapping.Editor != nil {
		result += looper(ext.Spec.TenantRoleMapping.Editor)
	}
	if ext.Spec.TenantRoleMapping.Viewer != nil {
		result += looper(ext.Spec.TenantRoleMapping.Viewer)
	}

	result += "'"
	switch *ext.Spec.TenantRoleMapping.Fallback {
	case extv1alpha1.FallbackStrategyDeny:
		result += GrafanaRoleTypeToString(extv1alpha1.GrafanaNone)
	case extv1alpha1.FallbackStrategyAllow:
		result += GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	case extv1alpha1.FallbackStrategyAdmin:
		result += GrafanaRoleTypeToString(extv1alpha1.GrafanaAdmin)
	case extv1alpha1.FallbackStrategyEditor:
		result += GrafanaRoleTypeToString(extv1alpha1.GrafanaEditor)
	case extv1alpha1.FallbackStrategyViewer:
		result += GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	default:
		result += GrafanaRoleTypeToString(extv1alpha1.GrafanaViewer)
	}
	result += "'"

	return result
}

// --- Utils ---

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

func (r *GrafanaExtensionReconciler) firstExtension(list *extv1alpha1.GrafanaExtensionList) *extv1alpha1.GrafanaExtension {
	if list == nil || len(list.Items) == 0 {
		return nil
	}
	return &list.Items[0]
}

func (r *GrafanaExtensionReconciler) patchStatus(ctx context.Context, ext *extv1alpha1.GrafanaExtension) error {
	return r.Status().Update(ctx, ext)
}

func GrafanaRoleTypeToString(role extv1alpha1.GrafanaRoleType) string {
	switch role {
	case extv1alpha1.GrafanaAdmin:
		return "Admin"
	case extv1alpha1.GrafanaEditor:
		return "Editor"
	case extv1alpha1.GrafanaViewer:
		return "Viewer"
	case extv1alpha1.GrafanaNone:
		return "None"
	case extv1alpha1.GrafanaServerAdmin:
		return "GrafanaAdmin"
	default:
		return "Viewer"
	}
}
