package grafanaextension

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/reconcilers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type OperatorConfigReconciler struct {
	client client.Client
}

func NewOperatorConfigReconciler(client client.Client) reconcilers.OperatorReconciler {
	return &OperatorConfigReconciler{
		client: client,
	}
}

func (r *OperatorConfigReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.GrafanaExtension, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("OperatorConfig")

	if r.trimStr(cr.Spec.Server.Name) == "" || r.trimStr(cr.Spec.Server.Namespace) == "" {
		return metav1.ConditionFalse, fmt.Errorf("`spec.server.name` and/or `spec.server.namespace` must be set")
	}

	if r.trimStr(string(cr.Spec.Sso.Mode)) == "" {
		cr.Spec.Sso.Mode = extv1alpha1.ClusterModeDisabled
	}

	switch cr.Spec.Sso.Mode {
	case extv1alpha1.ClusterModeDisabled:
		log.V(1).Info("SSO Mode Disabled, no action taken for configuration")

	case extv1alpha1.ClusterModeInline:
		err := r.reconcileClusterModeInline(ctx, cr, vars, scheme, req)
		if err != nil {
			log.V(1).Error(err, "Got error when Reconciling SSO Mode Inline")
			return metav1.ConditionFalse, err
		}
	case extv1alpha1.ClusterModeSecret:
		err := r.reconcileClusterModeSecret(ctx, cr, vars, scheme, req)
		if err != nil {
			log.V(1).Error(err, "Got error when Reconciling SSO Mode Secret")
			return metav1.ConditionFalse, err
		}
	}

	err := r.reconcileRoleMapping(ctx, cr, scheme, req)
	if err != nil {
		log.V(1).Error(err, "Got error when Reconciling Role Mappings")
		return metav1.ConditionFalse, err
	}

	if r.trimStr(string(cr.Spec.Scaffolding.Mode)) != string(extv1alpha1.ScaffoldingModeOnAnnotation) {
		cr.Spec.Scaffolding.Mode = extv1alpha1.ScaffoldingModeOnAnnotation
	}

	if len(cr.Spec.Scaffolding.Annotations) <= 0 {
		cr.Spec.Scaffolding.Annotations = map[string]string{}
	}

	if r.trimStr(string(cr.Spec.DeletionPolicy)) == "" {
		cr.Spec.DeletionPolicy = extv1alpha1.DeletionPolicyDelete
	}

	err = r.client.Update(ctx, cr)
	if err != nil {
		log.V(1).Error(err, "failed to update resource with default values")
		return metav1.ConditionFalse, err
	}

	return metav1.ConditionTrue, nil
}

func (r *OperatorConfigReconciler) reconcileClusterModeInline(_ context.Context, cr *extv1alpha1.GrafanaExtension, vars *extv1alpha1.OperatorReconcileVars, _ *runtime.Scheme, _ ctrl.Request) error {
	switch "" {
	case r.trimStr(cr.Spec.Sso.Idp.Issuer):
		return fmt.Errorf("missing 'sso.idp.issuer'")
	case r.trimStr(cr.Spec.Sso.Idp.ClientID):
		return fmt.Errorf("missing 'sso.idp.clientId'")
	case r.trimStr(cr.Spec.Sso.Idp.ClientSecret):
		return fmt.Errorf("missing 'sso.idp.clientSecret'")
	case r.trimStr(cr.Spec.Sso.Idp.RedirectURI):
		return fmt.Errorf("missing 'sso.idp.redirectUri'")
	case r.trimStr(cr.Spec.Sso.Idp.Scope):
		cr.Spec.Sso.Idp.Scope = "openid email profile groups offline_access"
	case r.trimStr(cr.Spec.Sso.Idp.IdTokenAttributeName):
		cr.Spec.Sso.Idp.IdTokenAttributeName = "id_token"
	case r.trimStr(cr.Spec.Sso.Idp.EmailAttributePath):
		cr.Spec.Sso.Idp.EmailAttributePath = "email"
	case r.trimStr(cr.Spec.Sso.Idp.LoginAttributePath):
		cr.Spec.Sso.Idp.LoginAttributePath = "preferred_username"
	case r.trimStr(cr.Spec.Sso.Idp.NameAttributePath):
		cr.Spec.Sso.Idp.NameAttributePath = "full_name"
	case r.trimStr(cr.Spec.Sso.Idp.EmailAttributeName):
		cr.Spec.Sso.Idp.EmailAttributeName = "email:primary"
	case r.trimStr(cr.Spec.Sso.Idp.AuthUrl):
		cr.Spec.Sso.Idp.AuthUrl = cr.Spec.Sso.Idp.Issuer + "/dex/auth"
	case r.trimStr(cr.Spec.Sso.Idp.TokenUrl):
		cr.Spec.Sso.Idp.TokenUrl = cr.Spec.Sso.Idp.Issuer + "/dex/token"
	case r.trimStr(cr.Spec.Sso.Idp.ApiUrl):
		cr.Spec.Sso.Idp.ApiUrl = cr.Spec.Sso.Idp.Issuer + "/dex/api"
	}

	vars.Idp = cr.Spec.Sso.Idp

	return nil
}

func (r *OperatorConfigReconciler) reconcileClusterModeSecret(ctx context.Context, cr *extv1alpha1.GrafanaExtension, vars *extv1alpha1.OperatorReconcileVars, _ *runtime.Scheme, req ctrl.Request) error {
	log := logf.FromContext(ctx).WithName("reconcileClusterModeSecret")
	s := &corev1.Secret{}
	if err := r.client.Get(ctx, client.ObjectKey{Namespace: req.Namespace, Name: string(cr.Spec.Sso.SecretRef.Name)}, s); err != nil {
		return fmt.Errorf("unable to locate Grafana admin credentials, verify that they exists")
	}
	sss := fmt.Sprintf("%+v", s)
	log.V(1).Info(sss)
	if len(s.Data) <= 0 {
		return fmt.Errorf("empty Grafana SSO settings, verify that the secret exists in namespace '%s'", req.Namespace)
	}

	if val, ok := s.Data["issuer"]; !ok || r.trimBytes(val) == "" {
		return fmt.Errorf("empty value on 'issuer'-key in Secret")
	}

	if val, ok := s.Data["clientId"]; !ok || r.trimBytes(val) == "" {
		return fmt.Errorf("empty value on 'clientId'-key in Secret")
	}

	if val, ok := s.Data["clientSecret"]; !ok || r.trimBytes(val) == "" {
		return fmt.Errorf("empty value on 'clientSecret'-key in Secret")
	}

	if val, ok := s.Data["redirectUri"]; !ok || r.trimBytes(val) == "" {
		return fmt.Errorf("empty value on 'redirectUri'-key in Secret")
	}

	if val, ok := s.Data["scope"]; !ok || r.trimBytes(val) == "" {
		s.Data["scope"] = []byte("openid email profile groups offline_access")
	}

	if val, ok := s.Data["idTokenAttributeName"]; !ok || r.trimBytes(val) == "" {
		s.Data["idTokenAttributeName"] = []byte("id_token")
	}

	if val, ok := s.Data["emailAttributePath"]; !ok || r.trimBytes(val) == "" {
		s.Data["emailAttributePath"] = []byte("email")
	}

	if val, ok := s.Data["loginAttributePath"]; !ok || r.trimBytes(val) == "" {
		s.Data["loginAttributePath"] = []byte("preferred_username")
	}

	if val, ok := s.Data["nameAttributePath"]; !ok || r.trimBytes(val) == "" {
		s.Data["nameAttributePath"] = []byte("full_name")
	}

	if val, ok := s.Data["emailAttributeName"]; !ok || r.trimBytes(val) == "" {
		s.Data["emailAttributeName"] = []byte("email:primary")
	}

	if val, ok := s.Data["authUrl"]; !ok || r.trimBytes(val) == "" {
		s.Data["authUrl"] = []byte(string(s.Data["issuer"]) + "/dex/auth")
	}

	if val, ok := s.Data["tokenUrl"]; !ok || r.trimBytes(val) == "" {
		s.Data["tokenUrl"] = []byte(string(s.Data["issuer"]) + "/dex/token")
	}

	if val, ok := s.Data["apiUrl"]; !ok || r.trimBytes(val) == "" {
		s.Data["apiUrl"] = []byte(string(s.Data["issuer"]) + "/dex/api")
	}

	vars.Idp = extv1alpha1.Inline{
		Issuer:               string(s.Data["issuer"]),
		ClientID:             string(s.Data["clientId"]),
		ClientSecret:         string(s.Data["clientSecret"]),
		RedirectURI:          string(s.Data["redirectUri"]),
		Scope:                string(s.Data["scope"]),
		IdTokenAttributeName: string(s.Data["idTokenAttributeName"]),
		EmailAttributePath:   string(s.Data["emailAttributePath"]),
		LoginAttributePath:   string(s.Data["loginAttributePath"]),
		NameAttributePath:    string(s.Data["nameAttributePath"]),
		EmailAttributeName:   string(s.Data["emailAttributeName"]),
		AuthUrl:              string(s.Data["authUrl"]),
		TokenUrl:             string(s.Data["tokenUrl"]),
		ApiUrl:               string(s.Data["apiUrl"]),
	}

	return nil
}

func (r *OperatorConfigReconciler) reconcileRoleMapping(_ context.Context, cr *extv1alpha1.GrafanaExtension, _ *runtime.Scheme, _ ctrl.Request) error {
	if r.trimStr(string(cr.Spec.TenantRoleMapping.Admin.GrafanaRole)) == "" {
		cr.Spec.TenantRoleMapping.Admin.GrafanaRole = extv1alpha1.GrafanaServerAdmin
	}

	if r.trimStr(cr.Spec.TenantRoleMapping.Admin.Pattern) == "" {
		cr.Spec.TenantRoleMapping.Admin.Pattern = "clusteradmin || cluster-admin"
	}

	if r.trimStr(string(cr.Spec.TenantRoleMapping.Owner.GrafanaRole)) == "" {
		cr.Spec.TenantRoleMapping.Owner.GrafanaRole = extv1alpha1.GrafanaAdmin
	}

	if r.trimStr(cr.Spec.TenantRoleMapping.Owner.Pattern) == "" {
		cr.Spec.TenantRoleMapping.Owner.Pattern = "owners-group"
	}

	if r.trimStr(string(cr.Spec.TenantRoleMapping.Editor.GrafanaRole)) == "" {
		cr.Spec.TenantRoleMapping.Editor.GrafanaRole = extv1alpha1.GrafanaEditor
	}

	if r.trimStr(cr.Spec.TenantRoleMapping.Editor.Pattern) == "" {
		cr.Spec.TenantRoleMapping.Editor.Pattern = "editors-group"
	}

	if r.trimStr(string(cr.Spec.TenantRoleMapping.Viewer.GrafanaRole)) == "" {
		cr.Spec.TenantRoleMapping.Viewer.GrafanaRole = extv1alpha1.GrafanaViewer
	}

	if r.trimStr(cr.Spec.TenantRoleMapping.Viewer.Pattern) == "" {
		cr.Spec.TenantRoleMapping.Viewer.Pattern = "viewers-group"
	}

	if r.trimStr(string(cr.Spec.TenantRoleMapping.TieBreakStrategy)) == "" {
		cr.Spec.TenantRoleMapping.TieBreakStrategy = extv1alpha1.TieBreakStrategyHighest
	}

	if r.trimStr(string(cr.Spec.TenantRoleMapping.Fallback)) == "" {
		cr.Spec.TenantRoleMapping.Fallback = extv1alpha1.FallbackStrategyDeny
	}

	return nil
}

func (r *OperatorConfigReconciler) trimStr(val string) string {
	return strings.TrimFunc(val, unicode.IsSpace)
}

func (r *OperatorConfigReconciler) trimBytes(val []byte) string {
	return r.trimStr(string(val))
}
