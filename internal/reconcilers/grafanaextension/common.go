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

package grafanaextension

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	//"k8s.io/apimachinery/pkg/runtime"

	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	corev1 "k8s.io/api/core/v1"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

func getTenants(k8sClient client.Client) (*mto.TenantList, error) {
	mtoList := &mto.TenantList{}
	err := k8sClient.List(context.TODO(), mtoList)
	if err != nil || len(mtoList.Items) == 0 {
		return nil, err
	}
	return mtoList, err
}

func findGrafanaInstance(k8sClient client.Client, ext *extensionv1alpha1.GrafanaExtension) (*grafanav1beta1.Grafana, error) {
	grafana := &grafanav1beta1.Grafana{}
	grafanaList := &grafanav1beta1.GrafanaList{}
	opts := []client.ListOption{
		client.InNamespace(ext.Spec.Server.Namespace),
		client.MatchingLabels{"meta.name": ext.Spec.Server.Name},
		//client.MatchingFields{"status.phase": "Running"},
	}
	err := k8sClient.List(context.TODO(), grafanaList, opts...)
	if err != nil || len(grafanaList.Items) == 0 {
		return nil, err
	}

	for _, g := range grafanaList.Items {
		if g.Name == ext.Spec.Server.Name && g.Namespace == ext.Spec.Server.Namespace {
			grafana = &g
		}
	}
	if grafana.Name == "" || grafana.Namespace == "" {
		return nil, err
	}

	return grafana, nil
}

func getApiClient(k8sClient client.Client, ext *extensionv1alpha1.GrafanaExtension) (api.Client, error) {
	grafana, err := findGrafanaInstance(k8sClient, ext)
	if grafana == nil || err != nil {
		return nil, err
	}

	credentials := &corev1.Secret{}
	nameType := client.ObjectKey{Namespace: grafana.Namespace, Name: grafana.Name + "-admin-credentials"}
	if err := k8sClient.Get(context.TODO(), nameType, credentials); err != nil {
		return nil, err
	}
	if len(credentials.Data) == 0 && len(credentials.StringData) == 0 {
		return nil, fmt.Errorf("empty Grafana admin credentials")
	}
	apiClient := api.NewHTTPClient(
		grafana.Status.AdminURL,
		string(credentials.Data["GF_SECURITY_ADMIN_USER"]),
		string(credentials.Data["GF_SECURITY_ADMIN_PASSWORD"]),
	)

	if apiClient != nil {
		return nil, fmt.Errorf("go empty api client")
	}
	return apiClient, nil
}

func trimStr(val string) string {
	return strings.TrimFunc(val, unicode.IsSpace)
}

func trimBytes(val []byte) string {
	return trimStr(string(val))
}
