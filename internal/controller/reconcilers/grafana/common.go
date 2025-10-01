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
	"strings"
	"unicode"

	//"k8s.io/apimachinery/pkg/runtime"

	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
)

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
	if err != nil || len(grafanaList.Items) == 0 {
		log.V(1).Error(err, "Grafana instances not found", "namespace", ext.Spec.Server.Namespace, "opts", opts)
		return err
	}

	//dbg := fmt.Sprintf("Found %d Grafana instances in namespace %s: %#v\n", len(grafanaList.Items), ext.Spec.Server.Namespace, grafanaList.Items)
	//log.V(1).Info(dbg)
	for _, g := range grafanaList.Items {
		if g.ObjectMeta.Name == "" || g.ObjectMeta.Namespace == "" {
			log.V(1).Info("Skipping Grafana instance with empty name or namespace", "instance", g)
			continue
		}
		if g.ObjectMeta.Name == ext.Spec.Server.Name && g.ObjectMeta.Namespace == ext.Spec.Server.Namespace {
			//log.Info("Found matching Grafana instance", "instance", g)
			*grafana = g
			return nil
		}
	}

	return fmt.Errorf("grafana instance %s/%s not found", ext.Spec.Server.Namespace, ext.Spec.Server.Name)
}

func getApiClient(k8sClient client.Client, ext *extensionv1alpha1.Grafana, apiClient *api.Client) error {
	log := logf.FromContext(context.TODO()).WithName("findGrafanaInstance")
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
