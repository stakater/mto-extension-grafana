package grafana

import (
	"context"
	"fmt"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type OperatorConfigReconciler struct {
	client    client.Client
	apiReader client.Reader
}

func NewOperatorConfigReconciler(deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	return &OperatorConfigReconciler{
		client:    deps.Client,
		apiReader: deps.APIReader,
	}
}

func (r *OperatorConfigReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("OperatorConfig")

	err := r.reconcileResource(ctx, cr, vars, scheme, req)
	if err != nil {
		log.V(1).Error(err, "failed to reconcile resource")
		return metav1.ConditionFalse, err
	}

	// Persists the defaults applied above, but rewrites the WHOLE spec from the
	// in-memory struct — so any bool tagged `omitempty` loses an explicit false
	// within a second of the user setting it. GitOpsViewDashboards therefore has
	// no omitempty; the other bools in that struct still do.
	err = r.client.Update(ctx, cr)
	if err != nil {
		if apierrors.IsConflict(err) {
			// Someone else updated the CR; defaults are applied in memory for
			// downstream stages, persist will succeed on the next reconcile.
			log.V(1).Info("conflict updating resource with default values; will retry on next reconcile",
				"name", cr.Name, "namespace", cr.Namespace)
			return metav1.ConditionTrue, nil
		}

		log.V(1).Error(err, "failed to update resource with default values")
		return metav1.ConditionFalse, err
	}

	return metav1.ConditionTrue, nil
}

func (r *OperatorConfigReconciler) reconcileResource(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) error {
	log := logf.FromContext(ctx).WithName("OperatorConfig")

	if trimStr(cr.Spec.Server.Name) == "" || trimStr(cr.Spec.Server.Namespace) == "" {
		return fmt.Errorf("`server.name` and/or `server.namespace` must be set")
	}

	// Default SSO mode if unset
	if trimStr(string(cr.Spec.Sso.Mode)) == "" {
		cr.Spec.Sso.Mode = extv1alpha1.ClusterModeDisabled
	}

	// Ensure idp presence only when mode == inline; otherwise remove it to satisfy CRD
	switch cr.Spec.Sso.Mode {
	case extv1alpha1.ClusterModeInline:
		if cr.Spec.Sso.Idp == nil {
			cr.Spec.Sso.Idp = &extv1alpha1.SsoInlineSpec{}
		}
	default:
		// secret/disabled -> must not carry an empty {} which would trigger required-field validation
		cr.Spec.Sso.Idp = nil
	}

	switch cr.Spec.Sso.Mode {
	case extv1alpha1.ClusterModeDisabled:
		log.V(1).Info("SSO Mode Disabled, no action taken for configuration")

	case extv1alpha1.ClusterModeInline:
		err := r.reconcileClusterModeInline(ctx, cr, vars, scheme, req)
		if err != nil {
			log.V(1).Error(err, "Got error when Reconciling SSO Mode Inline")
			return err
		}
		if err = r.verifyScope(vars); err != nil {
			log.V(1).Error(err, "Got error when verifying scope")
			return err
		}

	case extv1alpha1.ClusterModeSecret:
		// hard-ensure idp stays nil in secret mode
		cr.Spec.Sso.Idp = nil

		err := r.reconcileClusterModeSecret(ctx, cr, vars, scheme, req)
		if err != nil {
			log.V(1).Error(err, "Got error when Reconciling SSO Mode Secret")
			return err
		}
		if err = r.verifyScope(vars); err != nil {
			log.V(1).Error(err, "Got error when verifying scope")
			return err
		}
	}

	r.reconcileRoleMapping(ctx, cr, scheme, req)
	if err := validateTenantReaderRoleMapping(cr); err != nil {
		return err
	}

	if trimStr(string(cr.Spec.Scaffolding.Mode)) == "" {
		cr.Spec.Scaffolding.Mode = extv1alpha1.ScaffoldingModeOnAnnotation
	}

	if len(cr.Spec.Scaffolding.Annotations) <= 0 {
		cr.Spec.Scaffolding.Annotations = map[string]string{}
	}

	if trimStr(string(cr.Spec.DeletionPolicy)) == "" {
		cr.Spec.DeletionPolicy = extv1alpha1.DeletionPolicyDelete
	}
	return nil
}

func (r *OperatorConfigReconciler) reconcileClusterModeInline(_ context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, _ *runtime.Scheme, _ ctrl.Request) error {
	// Ensure pointer is present (defensive; also handled in reconcileResource)
	if cr.Spec.Sso.Idp == nil {
		cr.Spec.Sso.Idp = &extv1alpha1.SsoInlineSpec{}
	}

	idp := cr.Spec.Sso.Idp

	if trimStr(idp.Issuer) == "" {
		return fmt.Errorf("empty value on 'sso.idp.issuer'-key on spec")
	}
	if trimStr(idp.ClientID) == "" {
		return fmt.Errorf("empty value on 'sso.idp.clientId'-key on spec")
	}
	if trimStr(idp.ClientSecret) == "" {
		return fmt.Errorf("empty value on 'sso.idp.clientSecret'-key on spec")
	}
	if trimStr(idp.RedirectURI) == "" {
		return fmt.Errorf("empty value on 'sso.idp.redirectUri'-key on spec")
	}

	if trimStr(idp.Scope) == "" {
		idp.Scope = "openid email profile groups offline_access"
	}
	if trimStr(idp.IdTokenAttributeName) == "" {
		idp.IdTokenAttributeName = "id_token"
	}
	if trimStr(idp.EmailAttributePath) == "" {
		idp.EmailAttributePath = "email"
	}
	if trimStr(idp.RoleAttributeName) == "" {
		idp.RoleAttributeName = "groups"
	}
	if trimStr(idp.OrgAttributeName) == "" {
		idp.OrgAttributeName = "groups"
	}
	if trimStr(idp.LoginAttributePath) == "" {
		idp.LoginAttributePath = "preferred_username"
	}
	if trimStr(idp.NameAttributePath) == "" {
		idp.NameAttributePath = "name"
	}
	if trimStr(idp.EmailAttributeName) == "" {
		idp.EmailAttributeName = "email:primary"
	}
	if trimStr(idp.AuthUrl) == "" {
		idp.AuthUrl = idp.Issuer + "/dex/auth"
	}
	if trimStr(idp.TokenUrl) == "" {
		idp.TokenUrl = idp.Issuer + "/dex/token"
	}
	if trimStr(idp.ApiUrl) == "" {
		idp.ApiUrl = idp.Issuer + "/dex/api"
	}

	// Export a concrete copy into vars for downstream use
	vars.Idp = *idp

	return nil
}

func (r *OperatorConfigReconciler) reconcileClusterModeSecret(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, _ *runtime.Scheme, req ctrl.Request) error {
	objectKey := client.ObjectKey{
		Namespace: cr.GetObjectMeta().GetNamespace(),
		Name:      cr.Spec.Sso.SecretRef.Name,
	}

	secretGetter := secretReaderOrFallback(r.apiReader, r.client)
	s := &corev1.Secret{}
	if err := secretGetter.Get(ctx, objectKey, s); err != nil {
		return fmt.Errorf("unable to locate SSO settings, verify that they exists, key: %+v: %w", objectKey, err)
	}

	if len(s.Data) <= 0 {
		return fmt.Errorf("empty Grafana SSO settings, verify that the secret exists in namespace '%s'", req.Namespace)
	}

	// Validate required fields
	if err := r.validateRequiredSecretFields(s); err != nil {
		return err
	}

	// Set default values for optional fields
	r.setDefaultSecretValues(s)

	// Populate vars.Idp from secret data
	vars.Idp = r.buildIdpSpecFromSecret(s)

	// Label the secret so the manager's filtered cache includes it
	if err := ensureSsoSecretLabel(ctx, r.client, s); err != nil {
		return fmt.Errorf("ensuring SSO secret label: %w", err)
	}

	return nil
}

// validateRequiredSecretFields validates that all required fields are present and non-empty
func (r *OperatorConfigReconciler) validateRequiredSecretFields(s *corev1.Secret) error {
	requiredFields := []string{"issuer", "clientId", "clientSecret", "redirectUri"}

	for _, field := range requiredFields {
		if val, ok := s.Data[field]; !ok || trimBytes(val) == "" {
			return fmt.Errorf("empty value on '%s'-key in Secret", field)
		}
	}

	return nil
}

// setDefaultSecretValues sets default values for optional secret fields
func (r *OperatorConfigReconciler) setDefaultSecretValues(s *corev1.Secret) {
	defaults := map[string]string{
		"scope":                "openid email profile groups offline_access",
		"idTokenAttributeName": "id_token",
		"roleAttributeName":    "groups",
		"orgAttributeName":     "groups",
		"emailAttributePath":   "email",
		"loginAttributePath":   "preferred_username",
		"nameAttributePath":    "name",
		"emailAttributeName":   "email:primary",
	}

	// Set defaults for simple fields
	for field, defaultValue := range defaults {
		if val, ok := s.Data[field]; !ok || trimBytes(val) == "" {
			s.Data[field] = []byte(defaultValue)
		}
	}

	// Set defaults for URL fields that depend on issuer
	issuer := string(s.Data["issuer"])
	urlDefaults := map[string]string{
		"authUrl":  issuer + "/dex/auth",
		"tokenUrl": issuer + "/dex/token",
		"apiUrl":   issuer + "/dex/api",
	}

	for field, defaultValue := range urlDefaults {
		if val, ok := s.Data[field]; !ok || trimBytes(val) == "" {
			s.Data[field] = []byte(defaultValue)
		}
	}
}

// buildIdpSpecFromSecret creates an SsoInlineSpec from secret data
func (r *OperatorConfigReconciler) buildIdpSpecFromSecret(s *corev1.Secret) extv1alpha1.SsoInlineSpec {
	return extv1alpha1.SsoInlineSpec{
		Issuer:               string(s.Data["issuer"]),
		ClientID:             string(s.Data["clientId"]),
		ClientSecret:         string(s.Data["clientSecret"]),
		RedirectURI:          string(s.Data["redirectUri"]),
		Scope:                string(s.Data["scope"]),
		IdTokenAttributeName: string(s.Data["idTokenAttributeName"]),
		RoleAttributeName:    string(s.Data["roleAttributeName"]),
		OrgAttributeName:     string(s.Data["orgAttributeName"]),
		EmailAttributePath:   string(s.Data["emailAttributePath"]),
		LoginAttributePath:   string(s.Data["loginAttributePath"]),
		NameAttributePath:    string(s.Data["nameAttributePath"]),
		EmailAttributeName:   string(s.Data["emailAttributeName"]),
		AuthUrl:              string(s.Data["authUrl"]),
		TokenUrl:             string(s.Data["tokenUrl"]),
		ApiUrl:               string(s.Data["apiUrl"]),
	}
}

func (r *OperatorConfigReconciler) reconcileRoleMapping(_ context.Context, cr *extv1alpha1.Grafana, _ *runtime.Scheme, _ ctrl.Request) {
	const strDefaultPattern = "tenant-{{ .Tenant }}-{{ .Role }}s"

	if trimStr(string(cr.Spec.TenantRoleMapping.Admin.GrafanaRole)) == "" {
		cr.Spec.TenantRoleMapping.Admin.GrafanaRole = extv1alpha1.GrafanaServerAdmin
	}

	if trimStr(cr.Spec.TenantRoleMapping.Admin.Pattern) == "" {
		cr.Spec.TenantRoleMapping.Admin.Pattern = "clusteradmin || cluster-admin"
	}

	if trimStr(string(cr.Spec.TenantRoleMapping.Owner.GrafanaRole)) == "" {
		cr.Spec.TenantRoleMapping.Owner.GrafanaRole = extv1alpha1.GrafanaAdmin
	}

	if trimStr(cr.Spec.TenantRoleMapping.Owner.Pattern) == "" {
		cr.Spec.TenantRoleMapping.Owner.Pattern = strDefaultPattern
	}

	if trimStr(string(cr.Spec.TenantRoleMapping.Editor.GrafanaRole)) == "" {
		cr.Spec.TenantRoleMapping.Editor.GrafanaRole = extv1alpha1.GrafanaEditor
	}

	if trimStr(cr.Spec.TenantRoleMapping.Editor.Pattern) == "" {
		cr.Spec.TenantRoleMapping.Editor.Pattern = strDefaultPattern
	}

	if trimStr(string(cr.Spec.TenantRoleMapping.Viewer.GrafanaRole)) == "" {
		cr.Spec.TenantRoleMapping.Viewer.GrafanaRole = extv1alpha1.GrafanaViewer
	}

	if trimStr(cr.Spec.TenantRoleMapping.Viewer.Pattern) == "" {
		cr.Spec.TenantRoleMapping.Viewer.Pattern = strDefaultPattern
	}

	if trimStr(string(cr.Spec.TenantRoleMapping.TieBreakStrategy)) == "" {
		cr.Spec.TenantRoleMapping.TieBreakStrategy = extv1alpha1.TieBreakStrategyHighest
	}

	if trimStr(string(cr.Spec.TenantRoleMapping.Fallback)) == "" {
		cr.Spec.TenantRoleMapping.Fallback = extv1alpha1.FallbackStrategyDeny
	}
}

func (r *OperatorConfigReconciler) verifyScope(vars *extv1alpha1.OperatorReconcileVars) error {
	// Required scope for all login requests.
	if !strings.Contains(vars.Idp.Scope, "openid") {
		return fmt.Errorf("the scope 'openid' is required for all login requests, please add it to the scope")
	}

	// ID token claims should include the end user’s email and if that email was verified by an upstream provider.
	if !strings.Contains(vars.Idp.Scope, "email") {
		return fmt.Errorf("the scope 'email' is required for email to work properly with application, please add it to the scope")
	}

	// ID token claims should include the username of the end user.
	if !strings.Contains(vars.Idp.Scope, "profile") {
		return fmt.Errorf("the scope 'profile' is required for username to work properly with application, please add it to the scope")
	}

	// ID token claims should include a list of groups the end user is a member of.
	if !strings.Contains(vars.Idp.Scope, "groups") {
		return fmt.Errorf("the scope 'groups' is required for groups to work properly with application, please add it to the scope")
	}

	// Token response should include a refresh token.
	//if !strings.Contains(vars.Idp.Scope, "offline_access") {
	//	return fmt.Errorf("the scope 'offline_access' is required for refresh tokens to work properly with application, please add it to the scope")
	//}
	return nil
}

// validateTenantReaderRoleMapping refuses grafanaadmin for a tenant role while
// tenant readers are on. A Grafana server admin can open every org and use
// every tenant's reader token, which undoes the per-tenant isolation. The
// admin entry stays allowed: it maps cluster admins, who can read every
// tenant anyway.
func validateTenantReaderRoleMapping(cr *extv1alpha1.Grafana) error {
	if !cr.Spec.TenantReadersEnabled() {
		return nil
	}
	m := cr.Spec.TenantRoleMapping
	for _, entry := range []struct {
		role  string
		value extv1alpha1.GrafanaRoleType
	}{
		{"owner", m.Owner.GrafanaRole},
		{"editor", m.Editor.GrafanaRole},
		{"viewer", m.Viewer.GrafanaRole},
	} {
		if entry.value == extv1alpha1.GrafanaServerAdmin {
			return fmt.Errorf("tenantRoleMapping.%s.grafanaRole is %s, which tenantReaders does not allow: a Grafana server admin can open every tenant's org", entry.role, extv1alpha1.GrafanaServerAdmin)
		}
	}
	return nil
}
