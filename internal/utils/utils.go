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

package utils

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	//"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	yaml "sigs.k8s.io/yaml"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func GetCommonLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by": "grafanaextension-operator",
	}
}

// GetProjectDir will return the directory where the project is
func GetProjectDir() (string, error) {
	maxLevels := 5
	wd, err := os.Getwd()
	if err != nil {
		return wd, err
	}
	var dir string
	for i := 0; i < maxLevels; i++ {
		candidate := filepath.Join(wd, "PROJECT")
		if _, err := os.Stat(candidate); err == nil {
			dir = candidate
			break
		}
		wd = filepath.Dir(wd)
	}
	if dir == "" {
		return "", fmt.Errorf("unable to locate the root project directory after walking up %d levels", maxLevels)
	}
	return filepath.Dir(dir), nil
}

// GetManifestsDir will return the directory where the manifests are located
func GetManifestsDir() (string, error) {
	dir, err := GetProjectDir()
	if err != nil {
		return dir, err
	}
	candidate := filepath.Join(dir, "test", "manifests")
	if _, err := os.Stat(candidate); err != nil {
		return "", err
	}
	if candidate == "" {
		return "", fmt.Errorf("test/manifests directory not found after walking up 5 levels")
	}
	return candidate, nil
}

func GetValueFromSecretKey(ctx context.Context, ref *corev1.SecretKeySelector, c client.Client, namespace string) ([]byte, error) {
	if ref == nil {
		return nil, errors.New("empty secret key selector")
	}

	secret := &corev1.Secret{}
	selector := client.ObjectKey{
		Name:      ref.Name,
		Namespace: namespace,
	}

	err := c.Get(ctx, selector, secret)
	if err != nil {
		return nil, err
	}

	if secret.Data == nil {
		return nil, fmt.Errorf("empty credential secret: %v/%v", namespace, ref.Name)
	}

	if val, ok := secret.Data[ref.Key]; ok {
		return val, nil
	}

	return nil, fmt.Errorf("credentials not found in secret: %v/%v", namespace, ref.Name)
}

func CreateNamespace(k8sClient client.Client, name string) error {
	resource := &corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: name,
		},
	}
	return k8sClient.Create(context.TODO(), resource)
}

func DeleteNamespace(k8sClient client.Client, name string) error {
	log := logf.FromContext(context.TODO())
	// Server auth secret
	resource := &corev1.Namespace{}
	typeNamespacedName := types.NamespacedName{
		Name: name,
	}

	err := k8sClient.Get(context.TODO(), typeNamespacedName, resource)
	if err != nil {
		return err
	}
	log.Info("deleting namespace", "name", name)
	return k8sClient.Delete(context.TODO(), resource)
}

func GetNamespace(k8sClient client.Client, name types.NamespacedName) (*corev1.Namespace, error) {
	ns := &corev1.Namespace{}
	err := k8sClient.Get(context.TODO(), name, ns)
	if err != nil {
		return nil, err
	}
	return ns, nil
}

func CreateConfigMap(k8sClient client.Client, name types.NamespacedName, data map[string]string) error {
	resource := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
	return k8sClient.Create(context.TODO(), resource)
}

func DeleteConfigMap(k8sClient client.Client, name types.NamespacedName) error {
	log := logf.FromContext(context.TODO())
	configMap := &corev1.ConfigMap{}
	err := k8sClient.Get(context.TODO(), name, configMap)
	if err != nil {
		return err
	}
	log.Info("deleting configmap", "name", name.Name, "namespace", name.Namespace)
	return k8sClient.Delete(context.TODO(), configMap)
}

func GetConfigMap(k8sClient client.Client, name types.NamespacedName) (*corev1.ConfigMap, error) {
	configMap := &corev1.ConfigMap{}
	err := k8sClient.Get(context.TODO(), name, configMap)
	if err != nil {
		return nil, err
	}
	return configMap, nil
}

func CreateSecret(k8sClient client.Client, name types.NamespacedName, data map[string][]byte) error {
	resource := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
	return k8sClient.Create(context.TODO(), resource)
}

func CreateSecretFromFile(k8sClient client.Client, name string) error {
	resource := &corev1.Secret{}
	dir, err := GetManifestsDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(dir + "/" + name)
	if err != nil {
		return err
	}

	err = yaml.Unmarshal(data, &resource)
	if err != nil {
		return err
	}
	return k8sClient.Create(context.TODO(), resource)
}

func DeleteSecret(k8sClient client.Client, name types.NamespacedName) error {
	log := logf.FromContext(context.TODO())
	// Server auth secret
	serverSecret := &corev1.Secret{}
	err := k8sClient.Get(context.TODO(), name, serverSecret)
	if err != nil {
		return err
	}
	log.Info("deleting secret", "name", name.Name, "namespace", name.Namespace)
	return k8sClient.Delete(context.TODO(), serverSecret)
}

func GetSecret(k8sClient client.Client, name types.NamespacedName) (*corev1.Secret, error) {
	secret := &corev1.Secret{}
	err := k8sClient.Get(context.TODO(), name, secret)
	if err != nil {
		return nil, err
	}
	return secret, nil
}

func InstallGrafana(k8sClient client.WithWatch, patchFns ...func(*grafanav1beta1.Grafana)) error {
	ge := &grafanav1beta1.Grafana{}

	dir, err := GetManifestsDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(dir + "/grafana.yaml")
	if err != nil {
		return err
	}

	err = yaml.Unmarshal(data, &ge)
	if err != nil {
		return err
	}

	for _, fn := range patchFns {
		fn(ge)
	}

	return k8sClient.Create(context.TODO(), ge)
}

func UninstallGrafana(k8sClient client.WithWatch, name client.ObjectKey) error {
	log := logf.FromContext(context.TODO())
	g := &grafanav1beta1.Grafana{}
	err := k8sClient.Get(context.TODO(), name, g)
	if err != nil {
		return err
	}
	log.Info("deleting instance", "name", name.Name, "namespace", name.Namespace)
	return k8sClient.Delete(context.TODO(), g)

}

func InstallGrafanaExtension(k8sClient client.WithWatch, mode string) error {
	ge := &extv1alpha1.Grafana{}
	dir, err := GetManifestsDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(dir + "/grafana-ext-" + mode + ".yaml")
	if err != nil {
		return err
	}

	err = yaml.Unmarshal(data, &ge)
	if err != nil {
		return err
	}

	return k8sClient.Create(context.TODO(), ge)
}

func UninstallGrafanaExtension(k8sClient client.WithWatch, name client.ObjectKey) error {
	log := logf.FromContext(context.TODO())
	g := &extv1alpha1.Grafana{}
	err := k8sClient.Get(context.TODO(), name, g)
	if err != nil {
		return err
	}
	log.Info("deleting instance", "name", name.Name, "namespace", name.Namespace)
	return k8sClient.Delete(context.TODO(), g)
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
