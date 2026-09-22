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

package grafana

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode"

	//"k8s.io/apimachinery/pkg/runtime"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	grafanaapi "github.com/grafana/grafana-operator/v5/api"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	corev1 "k8s.io/api/core/v1"
	kuberr "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// ---- Helper functions ----

const (
	defaultDisabledAnnotationKey = "mto.grafana/disabled"
	defaultTenantAnnotationKey   = "mto.grafana/tenant"

	// AggregateViewAnnotationKey opts a GrafanaDashboard into aggregate views:
	// the operator pushes it into every qualifying user's aggregate-view org
	// instead of into tenant orgs. Unlike the tenant and disabled keys it is NOT
	// renameable via spec.scaffolding.annotations — opt-in must not depend on
	// per-instance configuration, or the same manifest would mean different
	// things in different clusters.
	AggregateViewAnnotationKey = "mto.grafana/aggregate-view"

	// AggregateViewFolderAnnotationKey names the folder an aggregate-view
	// dashboard is placed in, in every recipient's org. Optional.
	AggregateViewFolderAnnotationKey = "mto.grafana/aggregate-view-folder"

	// DefaultGitOpsViewFolderTitle is the folder aggregate-view dashboards land
	// in when AggregateViewFolderAnnotationKey is absent or blank.
	DefaultGitOpsViewFolderTitle = "Platform Dashboards"

	// LabelSsoSecret is applied to SSO secrets so the manager's
	// label-filtered cache only watches relevant secrets.
	LabelSsoSecret = "mto.grafana/sso-secret"
)

// isAggregateViewDashboard reports whether a resource's annotations opt it into
// aggregate views. Parsing deliberately matches the existing disabled-key
// convention (trim + case-insensitive "true"), so "True", "TRUE", and " true "
// all opt in while "false", "1", and "yes" do not.
//
// Note this is NOT gated on spec.scaffolding.mode: the mode decides how tenant
// SCOPING is expressed, not whether a dashboard is a view dashboard. Tenant
// scoping for an opted-in CR still goes through shouldSyncForTenant, which does
// honor the mode.
func isAggregateViewDashboard(annotations map[string]string) bool {
	if annotations == nil {
		return false
	}
	return strings.EqualFold(trimStr(annotations[AggregateViewAnnotationKey]), "true")
}

// gitOpsViewFolderTitle returns the folder title an opted-in dashboard should
// land in: the annotation when it carries a non-blank value, else the default.
func gitOpsViewFolderTitle(annotations map[string]string) string {
	if annotations != nil {
		if title := trimStr(annotations[AggregateViewFolderAnnotationKey]); title != "" {
			return title
		}
	}
	return DefaultGitOpsViewFolderTitle
}

func resolveScaffoldingAnnotationKeys(ext *extensionv1alpha1.Grafana) (string, string) {
	disabledKey := defaultDisabledAnnotationKey
	tenantKey := defaultTenantAnnotationKey
	if ext == nil {
		return disabledKey, tenantKey
	}
	if val, ok := ext.Spec.Scaffolding.Annotations["enable"]; ok && trimStr(val) != "" {
		disabledKey = val
	}
	if val, ok := ext.Spec.Scaffolding.Annotations["tenant"]; ok && trimStr(val) != "" {
		tenantKey = val
	}
	return disabledKey, tenantKey
}

func parseTenantAllowList(raw string) map[string]struct{} {
	allow := map[string]struct{}{}
	for _, item := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || unicode.IsSpace(r)
	}) {
		name := strings.ToLower(strings.TrimSpace(item))
		if name == "" {
			continue
		}
		allow[name] = struct{}{}
	}
	return allow
}

func shouldSyncForTenant(ext *extensionv1alpha1.Grafana, annotations map[string]string, tenantName string) bool {
	if ext == nil {
		return true
	}
	if ext.Spec.Scaffolding.Mode != extensionv1alpha1.ScaffoldingModeOnAnnotation {
		return true
	}
	disabledKey, tenantKey := resolveScaffoldingAnnotationKeys(ext)
	if disabledKey != "" {
		if val, ok := annotations[disabledKey]; ok && strings.EqualFold(trimStr(val), "true") {
			return false
		}
	}
	if tenantKey == "" {
		return true
	}
	raw, ok := annotations[tenantKey]
	if !ok {
		return true
	}
	allow := parseTenantAllowList(raw)
	if len(allow) == 0 {
		return false
	}
	_, ok = allow[strings.ToLower(tenantName)]
	return ok
}

func getTenants(ctx context.Context, k8sClient client.Client) (*mto.TenantList, error) {
	mtoList := &mto.TenantList{}
	err := k8sClient.List(ctx, mtoList)
	if err != nil {
		return nil, err
	}
	return mtoList, nil
}

func getPrimaryTenantNamespace(tenant mto.Tenant) string {
	if len(tenant.Status.DeployedNamespaces) > 0 {
		return tenant.Status.DeployedNamespaces[0]
	}
	if tenant.Spec.Namespaces == nil {
		return ""
	}
	if len(tenant.Spec.Namespaces.WithoutTenantPrefix) > 0 {
		return string(tenant.Spec.Namespaces.WithoutTenantPrefix[0])
	}
	if len(tenant.Spec.Namespaces.WithTenantPrefix) > 0 {
		return fmt.Sprintf("%s-%s", tenant.Name, tenant.Spec.Namespaces.WithTenantPrefix[0])
	}
	return ""
}

func findGrafanaInstance(ctx context.Context, k8sClient client.Client, ext *extensionv1alpha1.Grafana, grafana *grafanav1beta1.Grafana) error {
	log := logf.FromContext(ctx).WithName("findGrafanaInstance")
	grafanaList := &grafanav1beta1.GrafanaList{}
	opts := []client.ListOption{
		client.InNamespace(ext.Spec.Server.Namespace),
		//client.MatchingLabels{"meta.name": ext.Spec.Server.Name},
		//client.MatchingFields{"status.phase": "Running"},
	}
	err := k8sClient.List(ctx, grafanaList, opts...)
	if err != nil {
		log.V(1).Error(err, "Failed to list Grafana instances", "namespace", ext.Spec.Server.Namespace, "opts", opts)
		return err
	}
	if len(grafanaList.Items) == 0 {
		err := fmt.Errorf("no Grafana instances found in namespace %s", ext.Spec.Server.Namespace)
		log.V(1).Error(err, "Grafana instances not found", "namespace", ext.Spec.Server.Namespace, "opts", opts)
		return err
	}

	dbg := fmt.Sprintf("Found %d Grafana instances in namespace %s: %#v\n", len(grafanaList.Items), ext.Spec.Server.Namespace, grafanaList.Items)
	log.V(1).Info(dbg)
	for _, g := range grafanaList.Items {
		if g.Name == "" || g.Namespace == "" {
			log.V(1).Info("Skipping Grafana instance with empty name or namespace", "instance", g)
			continue
		}
		if g.Name == ext.Spec.Server.Name && g.Namespace == ext.Spec.Server.Namespace {
			log.Info(
				"Found matching Grafana instance",
				"name", g.Name,
				"namespace", g.Namespace,
				"version", g.Spec.Version,
				"stage", g.Status.Stage,
			)
			*grafana = g
			return nil
		}
	}

	return fmt.Errorf("grafana instance %s/%s not found", ext.Spec.Server.Namespace, ext.Spec.Server.Name)
}

func getApiClient(ctx context.Context, k8sClient client.Client, apiReader client.Reader, ext *extensionv1alpha1.Grafana, apiClient *api.Client) error {
	log := logf.FromContext(ctx).WithName("getApiClient")

	// Validate inputs
	if ext == nil {
		return fmt.Errorf("extension cannot be nil")
	}
	if apiClient == nil {
		return fmt.Errorf("apiClient cannot be nil")
	}

	// Locate the managed Grafana instance (external CR)
	graf := &grafanav1beta1.Grafana{}
	if err := findGrafanaInstance(ctx, k8sClient, ext, graf); err != nil {
		log.Error(err, "failed to find Grafana instance", "namespace", ext.Spec.Server.Namespace, "name", ext.Spec.Server.Name)
		return fmt.Errorf("failed to find Grafana instance %s/%s: %w", ext.Spec.Server.Namespace, ext.Spec.Server.Name, err)
	}

	// Determine base URL: prefer status.AdminURL, else fall back to service URL used by e2e
	baseURL := strings.TrimSpace(graf.Status.AdminURL)
	if baseURL == "" {
		baseURL = fmt.Sprintf("http://%s-service.%s.svc:3000", graf.Name, graf.Namespace)
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if baseURL == "" {
		return fmt.Errorf("no usable Grafana base URL (empty adminUrl and no fallback)")
	}

	// Derive admin credentials secret name from the actual Grafana CR name,
	// following the grafana-operator convention: <grafana-cr-name>-admin-credentials
	adminSecretName := fmt.Sprintf("%s-admin-credentials", graf.Name)
	secretKey := types.NamespacedName{Namespace: graf.Namespace, Name: adminSecretName}

	secretGetter := secretReaderOrFallback(apiReader, k8sClient)
	var credentials corev1.Secret
	if err := secretGetter.Get(ctx, secretKey, &credentials); err != nil {
		log.Error(err, "failed to retrieve Grafana admin credentials", "namespace", secretKey.Namespace, "secretName", secretKey.Name)
		return fmt.Errorf("failed to retrieve Grafana admin credentials %s/%s: %w", secretKey.Namespace, secretKey.Name, err)
	}
	if len(credentials.Data) == 0 {
		return fmt.Errorf("grafana admin credentials secret %s/%s is empty", secretKey.Namespace, secretKey.Name)
	}

	user := strings.TrimSpace(string(credentials.Data["GF_SECURITY_ADMIN_USER"]))
	pass := strings.TrimSpace(string(credentials.Data["GF_SECURITY_ADMIN_PASSWORD"]))
	if user == "" || pass == "" {
		return fmt.Errorf("missing required Grafana admin credentials (GF_SECURITY_ADMIN_USER/GF_SECURITY_ADMIN_PASSWORD) in %s/%s", secretKey.Namespace, secretKey.Name)
	}

	cli := api.NewHTTPClient(baseURL, user, pass)
	if cli == nil {
		return fmt.Errorf("failed to initialize Grafana API client (baseURL=%q, user set=%t)", baseURL, user != "")
	}

	// health check to ensure URL/creds work (fail fast)
	if _, err := cli.GetHealth(ctx); err != nil {
		return fmt.Errorf("grafana health check failed for %q: %w", baseURL, err)
	}

	*apiClient = cli
	return nil
}

// cachedApiClient holds the API client for the current reconcile cycle,
// initialized once and reused by all stages.
var cachedApiClient api.Client

// ResetApiClientCache clears the cached API client. Call at the start of each reconcile cycle.
func ResetApiClientCache() {
	cachedApiClient = nil
}

// getOrInitApiClient returns the cached API client if available,
// or initializes a new one and caches it for subsequent stages.
func getOrInitApiClient(ctx context.Context, k8sClient client.Client, apiReader client.Reader, ext *extensionv1alpha1.Grafana) (api.Client, error) {
	if cachedApiClient != nil {
		return cachedApiClient, nil
	}
	var c api.Client
	if err := getApiClient(ctx, k8sClient, apiReader, ext, &c); err != nil {
		return nil, err
	}
	cachedApiClient = c
	return c, nil
}

func getReferencedValue(ctx context.Context, cl client.Client, apiReader client.Reader, cr metav1.ObjectMetaAccessor, source grafanav1beta1.ValueFromSource) (string, string, error) {
	objMeta := cr.GetObjectMeta()

	if source.SecretKeyRef != nil {
		s := &corev1.Secret{}

		secretGetter := secretReaderOrFallback(apiReader, cl)
		err := secretGetter.Get(ctx, client.ObjectKey{Namespace: objMeta.GetNamespace(), Name: source.SecretKeyRef.Name}, s)
		if err != nil {
			return "", "", err
		}

		if val, ok := s.Data[source.SecretKeyRef.Key]; ok {
			return string(val), source.SecretKeyRef.Key, nil
		} else {
			return "", "", fmt.Errorf("missing key %s in secret %s", source.SecretKeyRef.Key, source.SecretKeyRef.Name)
		}
	} else if source.ConfigMapKeyRef != nil {
		s := &corev1.ConfigMap{}

		err := cl.Get(ctx, client.ObjectKey{Namespace: objMeta.GetNamespace(), Name: source.ConfigMapKeyRef.Name}, s)
		if err != nil {
			return "", "", err
		}

		if val, ok := s.Data[source.ConfigMapKeyRef.Key]; ok {
			return val, source.ConfigMapKeyRef.Key, nil
		} else {
			return "", "", fmt.Errorf("missing key %s in configmap %s", source.ConfigMapKeyRef.Key, source.ConfigMapKeyRef.Name)
		}
	} else {
		return "", "", fmt.Errorf("valueFrom source has neither secretKeyRef nor configMapKeyRef set")
	}
}

func trimStr(val string) string {
	return strings.TrimFunc(val, unicode.IsSpace)
}

// toSettingValue converts boolean strings ("true"/"false") to actual booleans
// so the Grafana API receives proper JSON booleans instead of strings.
func toSettingValue(v string) any {
	if b, err := strconv.ParseBool(v); err == nil {
		return b
	}
	return v
}

func trimBytes(val []byte) string {
	return trimStr(string(val))
}

// secretReaderOrFallback returns apiReader if non-nil, otherwise falls back to fallback.
func secretReaderOrFallback(apiReader client.Reader, fallback client.Reader) client.Reader {
	if apiReader != nil {
		return apiReader
	}
	return fallback
}

// ensureSsoSecretLabel patches the LabelSsoSecret label onto the secret
// so the manager's label-filtered cache includes it in future watch events.
func ensureSsoSecretLabel(ctx context.Context, cl client.Client, secret *corev1.Secret) error {
	if secret == nil {
		return fmt.Errorf("cannot label nil secret")
	}
	if secret.Labels != nil && secret.Labels[LabelSsoSecret] == "true" {
		return nil
	}
	patch := client.MergeFrom(secret.DeepCopy())
	if secret.Labels == nil {
		secret.Labels = make(map[string]string)
	}
	secret.Labels[LabelSsoSecret] = "true"
	if err := cl.Patch(ctx, secret, patch); err != nil {
		return fmt.Errorf("labeling SSO secret %s/%s: %w", secret.Namespace, secret.Name, err)
	}
	return nil
}

// getFolderUID returns the folderUID and folder title from a GrafanaFolder CR
// within the same namespace. The title is non-empty only for the FolderRef path;
// for direct FolderUID the caller must resolve the title separately.
func getFolderUID(ctx context.Context, k8sClient client.Client, ref grafanaapi.FolderReferencer) (string, string, error) {
	log := logf.FromContext(ctx).WithName("getFolderUID")

	// Return existing folderUID if available (title resolved later by caller)
	if ref.FolderUID() != "" {
		log.V(1).Info("using existing folderUID", "folderUID", ref.FolderUID(), "folderRef", ref.FolderRef(), "namespace", ref.FolderNamespace())
		return ref.FolderUID(), "", nil
	}

	// Return empty string if no folder reference is provided
	if ref.FolderRef() == "" {
		log.V(1).Info("no folderRef provided, using default folder", "namespace", ref.FolderNamespace())
		return "", "", nil
	}

	folder := &grafanav1beta1.GrafanaFolder{}

	err := k8sClient.Get(ctx, client.ObjectKey{
		Namespace: ref.FolderNamespace(),
		Name:      ref.FolderRef(),
	}, folder)
	if err != nil {
		if kuberr.IsNotFound(err) {
			log.Error(err, "folderRef CR not found, caller will use default folder",
				"folderRef", ref.FolderRef(), "namespace", ref.FolderNamespace())
			return "", "", nil
		}

		log.Error(err, "Failed to fetch folder", "name", ref.FolderRef(), "namespace", ref.FolderNamespace())
		return "", "", err
	}

	uid := folder.CustomUIDOrUID()
	title := folder.GetTitle()
	log.Info("going with customUID or UID", "uid", uid, "title", title, "folderRef", ref.FolderRef(), "namespace", ref.FolderNamespace())

	return uid, title, nil
}

func getTenantsAndOrgs(ctx context.Context, k8sClient client.Client, apiClient api.Client) ([]*extensionv1alpha1.TenantOrg, error) {
	log := logf.FromContext(ctx).WithName("getTenantsAndOrgs")

	// guard against nil apiClient to prevent panic
	if apiClient == nil {
		return nil, fmt.Errorf("api client is nil")
	}

	// --- Tenants from MTO ---
	mtoList, err := getTenants(ctx, k8sClient)
	if err != nil {
		log.Error(err, "failed to get Tenant resources")
		return nil, fmt.Errorf("failed to get Tenant resources: %w", err)
	}
	tenantItems := mtoList.Items
	if len(tenantItems) == 0 {
		log.V(1).Info("no Tenant resources found")
	}

	// --- Orgs from Grafana ---
	orgs, err := apiClient.GetAllOrganizations(ctx)
	if err != nil {
		log.Error(err, "failed to get organizations from Grafana")
		return nil, err
	}
	if orgs == nil {
		orgs = []*api.GrafanaOrganization{}
	}

	if len(tenantItems) == 0 && len(orgs) == 0 {
		log.V(1).Info("No Tenants and Organizations found")
		// return empty slice (not nil) to keep callers safe to range over it
		return []*extensionv1alpha1.TenantOrg{}, nil
	}

	tenantMap := make(map[string]*extensionv1alpha1.TenantOrg, len(tenantItems))
	orgMap := make(map[string]*api.GrafanaOrganization, len(orgs))

	// Build tenant map
	for _, t := range tenantItems {
		tenantMap[t.Name] = extensionv1alpha1.NewTenantOrgStatus(t.Name, 0, extensionv1alpha1.TenantOrgStatusCreate)
	}

	// Build org map (skip default id=1 and nil entries)
	for _, org := range orgs {
		if org == nil {
			continue
		}
		if org.Id == 1 {
			continue
		}
		orgMap[org.Name] = org
	}

	// Compose mapping
	mapped := make([]*extensionv1alpha1.TenantOrg, 0, len(tenantMap)+len(orgMap))

	// Match tenants to orgs
	for name, to := range tenantMap {
		if org, ok := orgMap[name]; ok && org != nil {
			mapped = append(mapped, extensionv1alpha1.NewTenantOrgStatus(name, org.Id, extensionv1alpha1.TenantOrgStatusActive))
			delete(orgMap, name)
		} else {
			mapped = append(mapped, to) // needs creation
		}
	}

	// Orgs without tenants → delete
	for _, org := range orgMap {
		if org == nil {
			continue
		}
		mapped = append(mapped, extensionv1alpha1.NewTenantOrgStatus(org.Name, org.Id, extensionv1alpha1.TenantOrgStatusDelete))
	}

	return mapped, nil
}
