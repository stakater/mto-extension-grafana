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
	"math"
	"slices"
	"strings"
	"unicode"

	//"k8s.io/apimachinery/pkg/runtime"

	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	grafanaapi "github.com/grafana/grafana-operator/v5/api"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	corev1 "k8s.io/api/core/v1"
	kuberr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// ---- Helper functions ----

func getTenants(k8sClient client.Client) (*mto.TenantList, error) {
	mtoList := &mto.TenantList{}
	err := k8sClient.List(context.TODO(), mtoList)
	if err != nil || len(mtoList.Items) == 0 {
		return nil, err
	}
	return mtoList, err
}

func findGrafanaInstance(k8sClient client.Client, ext *extensionv1alpha1.Grafana, grafana *grafanav1beta1.Grafana) error {
	log := logf.FromContext(context.TODO()).WithName("findGrafanaInstance")
	grafanaList := &grafanav1beta1.GrafanaList{}
	opts := []client.ListOption{
		client.InNamespace(ext.Spec.Server.Namespace),
		//client.MatchingLabels{"meta.name": ext.Spec.Server.Name},
		//client.MatchingFields{"status.phase": "Running"},
	}
	err := k8sClient.List(context.TODO(), grafanaList, opts...)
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
		if g.ObjectMeta.Name == "" || g.ObjectMeta.Namespace == "" {
			log.V(1).Info("Skipping Grafana instance with empty name or namespace", "instance", g)
			continue
		}
		if g.ObjectMeta.Name == ext.Spec.Server.Name && g.ObjectMeta.Namespace == ext.Spec.Server.Namespace {
			log.Info("Found matching Grafana instance", "instance", g)
			*grafana = g
			return nil
		}
	}

	return fmt.Errorf("grafana instance %s/%s not found", ext.Spec.Server.Namespace, ext.Spec.Server.Name)
}

func getApiClient(k8sClient client.Client, ext *extensionv1alpha1.Grafana, apiClient *api.Client) error {
	log := logf.FromContext(context.TODO()).WithName("getApiClient")
	grafana := &grafanav1beta1.Grafana{}
	err := findGrafanaInstance(k8sClient, ext, grafana)
	if err != nil {
		log.V(1).Error(err, "Grafana instances not found", "namespace", ext.Spec.Server.Namespace)
		return err
	}
	graf := utils.NewGrafanaInstance()

	credentials := &corev1.Secret{}
	nameType := client.ObjectKey{Namespace: graf.GetNamespace(), Name: graf.GetSecretName()}
	if err := k8sClient.Get(context.TODO(), nameType, credentials); err != nil {
		log.V(1).Error(err, "unable to locate Grafana admin credentials", "namespace", ext.Spec.Server.Namespace)
		return err
	}
	if len(credentials.Data) == 0 {
		return fmt.Errorf("empty Grafana admin credentials")
	}

	*apiClient = api.NewHTTPClient(
		grafana.Status.AdminURL,
		string(credentials.Data["GF_SECURITY_ADMIN_USER"]),
		string(credentials.Data["GF_SECURITY_ADMIN_PASSWORD"]),
	)

	return nil
}

func getReferencedValue(ctx context.Context, cl client.Client, cr metav1.ObjectMetaAccessor, source grafanav1beta1.ValueFromSource) (string, string, error) {
	objMeta := cr.GetObjectMeta()

	if source.SecretKeyRef != nil {
		s := &corev1.Secret{}

		err := cl.Get(ctx, client.ObjectKey{Namespace: objMeta.GetNamespace(), Name: source.SecretKeyRef.Name}, s)
		if err != nil {
			return "", "", err
		}

		if val, ok := s.Data[source.SecretKeyRef.Key]; ok {
			return string(val), source.SecretKeyRef.Key, nil
		} else {
			return "", "", fmt.Errorf("missing key %s in secret %s", source.SecretKeyRef.Key, source.SecretKeyRef.Name)
		}
	} else {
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
	}
}

func trimStr(val string) string {
	return strings.TrimFunc(val, unicode.IsSpace)
}

func trimBytes(val []byte) string {
	return trimStr(string(val))
}

// getFolderUID returns the folderUID from an existing GrafanaFolder CR within the same namespace
func getFolderUID(ctx context.Context, k8sClient client.Client, ref grafanaapi.FolderReferencer) (string, error) {
	log := logf.FromContext(ctx).WithName("getFolderUID")
	if ref.FolderUID() != "" {
		log.Info("found folderUID", "folderUID", ref.FolderUID(), "folderRef", ref.FolderRef(), "namespace", ref.FolderNamespace())
		return ref.FolderUID(), nil
	}

	if ref.FolderRef() == "" {
		log.Info("folderRef empty", "folderRef", ref.FolderRef(), "namespace", ref.FolderNamespace())
		return "", nil
	}

	folder := &grafanav1beta1.GrafanaFolder{}

	err := k8sClient.Get(ctx, client.ObjectKey{
		Namespace: ref.FolderNamespace(),
		Name:      ref.FolderRef(),
	}, folder)
	if err != nil {
		if kuberr.IsNotFound(err) {
			log.Error(err, "Folder not found", "name", ref.FolderRef(), "namespace", ref.FolderNamespace())
			return "", err
		}

		log.Error(err, "Failed to fetch folder", "name", ref.FolderRef(), "namespace", ref.FolderNamespace())
		return "", err
	}

	uid := folder.CustomUIDOrUID()
	log.Info("going with customUID or UID", "uid", uid, "folderRef", ref.FolderRef(), "namespace", ref.FolderNamespace())

	return uid, nil
}

// Only matching instances in the scope of the resource are returned
// Resources with allowCrossNamespaceImport expands the scope to the entire cluster
// Intended to be used in reconciler functions
func GetScopedMatchingInstances(ctx context.Context, k8sClient client.Client, cr grafanav1beta1.CommonResource) ([]grafanav1beta1.Grafana, error) {
	log := logf.FromContext(ctx)
	instanceSelector := cr.MatchLabels()

	// Should never happen, sanity check
	if instanceSelector == nil {
		return []grafanav1beta1.Grafana{}, nil
	}

	opts := []client.ListOption{
		// Matches all instances when MatchLabels is undefined
		client.MatchingLabels(instanceSelector.MatchLabels),
	}

	if !cr.AllowCrossNamespace() {
		// Only query resource namespace
		opts = append(opts, client.InNamespace(cr.MatchNamespace()))
	}

	var list grafanav1beta1.GrafanaList

	err := k8sClient.List(ctx, &list, opts...)
	if err != nil {
		return []grafanav1beta1.Grafana{}, err
	}

	if len(list.Items) == 0 {
		return []grafanav1beta1.Grafana{}, nil
	}

	selectedList := make([]grafanav1beta1.Grafana, 0, len(list.Items))

	var unreadyInstances []string

	for _, instance := range list.Items {
		// Matches all instances when MatchExpressions is undefined
		selected := labelsSatisfyMatchExpressions(instance.Labels, instanceSelector.MatchExpressions)
		if !selected {
			continue
		}

		// admin url is required to interact with Grafana
		// the instance or route might not yet be ready
		if instance.Status.Stage != grafanav1beta1.OperatorStageComplete || instance.Status.StageStatus != grafanav1beta1.OperatorStageResultSuccess {
			unreadyInstances = append(unreadyInstances, instance.Name)
			continue
		}

		selectedList = append(selectedList, instance)
	}

	if len(unreadyInstances) > 0 {
		log.Info("Grafana instances not ready, excluded from matching", "instances", unreadyInstances)
	}

	if len(selectedList) == 0 {
		log.Info("None of the available Grafana instances matched the selector, skipping reconciliation", "AllowCrossNamespaceImport", cr.AllowCrossNamespace())
	}

	return selectedList, nil
}

func labelsSatisfyMatchExpressions(labels map[string]string, matchExpressions []metav1.LabelSelectorRequirement) bool {
	// To preserve support for scenario with instanceSelector: {}
	if len(labels) == 0 {
		return true
	}

	for _, matchExpression := range matchExpressions {
		selected := false

		if label, ok := labels[matchExpression.Key]; ok {
			switch matchExpression.Operator {
			case metav1.LabelSelectorOpDoesNotExist:
				selected = false
			case metav1.LabelSelectorOpExists:
				selected = true
			case metav1.LabelSelectorOpIn:
				selected = slices.Contains(matchExpression.Values, label)
			case metav1.LabelSelectorOpNotIn:
				selected = !slices.Contains(matchExpression.Values, label)
			}
		}

		// All matchExpressions must evaluate to true in order to satisfy the conditions
		if !selected {
			return false
		}
	}

	return true
}

func removeSuspended(conditions *[]metav1.Condition) {
	meta.RemoveStatusCondition(conditions, "Suspended")
}

func getTenantsAndOrgs(client client.Client, apiClient api.Client) ([]*extensionv1alpha1.TenantOrg, error) {
	log := logf.FromContext(context.TODO()).WithName("getTenantsAndOrgs")
	mtoList, err := getTenants(client)
	if err != nil || len(mtoList.Items) == 0 {
		log.V(1).Info("failed to get Tenant resources")
	}

	orgs, err := apiClient.GetAllOrganizations()
	if err != nil {
		log.Error(err, "failed to get organizations from Grafana")
		return nil, err
	}
	noOfTenants := len(mtoList.Items)
	noOfOrgs := len(orgs)

	m := math.Max(float64(noOfTenants), float64(noOfOrgs))
	if m == 0 {
		log.Info("No Tenants and Organizations found")
		return nil, nil
	}

	findOrg := func(orgs []*extensionv1alpha1.TenantOrg, org *extensionv1alpha1.TenantOrg) int {
		return slices.IndexFunc(orgs, func(e *extensionv1alpha1.TenantOrg) bool {
			if v := (e.Name != "" && org.Name != "" && org.Name == e.Name); v {
				return v
			}
			if v := e.OrgID == org.OrgID; v {
				return v
			}
			if v := e.OrgID64 == org.OrgID64; v {
				return v
			}
			return false
		})
	}

	// We do it this way, so tenants without orgs and orgs without tenants are also included
	// If an org has 0 as value, it means it is shall be created (should not happen)
	// If an org has -n as value, it means it is should be deleted (n = org id)
	mappedOrg := []*extensionv1alpha1.TenantOrg{}
	for _, tenant := range mtoList.Items {
		mappedOrg = append(mappedOrg, extensionv1alpha1.NewTenantOrgStatus(tenant.Name, 0, extensionv1alpha1.TenantOrgStatusCreate))
	}
	for _, org := range orgs {
		// The default org (Main org.) has Id 1, skip it
		if org.Id == 1 {
			continue
		}
		idx := findOrg(mappedOrg, extensionv1alpha1.NewTenantOrg(org.Name, org.Id))
		if idx < 0 {
			mappedOrg = append(mappedOrg, extensionv1alpha1.NewTenantOrgStatus(org.Name, org.Id, extensionv1alpha1.TenantOrgStatusDelete))
			continue
		}
		mappedOrg[idx] = extensionv1alpha1.NewTenantOrgStatus(org.Name, org.Id, extensionv1alpha1.TenantOrgStatusActive)
	}
	return mappedOrg, nil
}
