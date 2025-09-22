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
	"strings"

	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	yaml "sigs.k8s.io/yaml"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// GetProjectDir will return the directory where the project is
func GetProjectDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return wd, err
	}
	wd = strings.ReplaceAll(wd, "/internal/utils", "")
	return wd, nil
}

// GetManifestsDir will return the directory where the manifests are located
func GetManifestsDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return dir, err
	}
	var manifestsDir string
	for i := 0; i < 5; i++ {
		candidate := filepath.Join(dir, "test", "manifests")
		if _, err := os.Stat(candidate); err == nil {
			manifestsDir = candidate
			break
		}
		dir = filepath.Dir(dir)
	}
	if manifestsDir == "" {
		return "", fmt.Errorf("test/manifests directory not found after walking up 5 levels")
	}
	return manifestsDir, nil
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
	// Server auth secret
	resource := &corev1.Namespace{}
	typeNamespacedName := types.NamespacedName{
		Name: name,
	}

	err := k8sClient.Get(context.TODO(), typeNamespacedName, resource)
	if err != nil {
		return err
	}
	return k8sClient.Delete(context.TODO(), resource)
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
	configMap := &corev1.ConfigMap{}
	err := k8sClient.Get(context.TODO(), name, configMap)
	if err != nil {
		return err
	}
	return k8sClient.Delete(context.TODO(), configMap)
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

func DeleteSecret(k8sClient client.Client, name types.NamespacedName) error {
	// Server auth secret
	serverSecret := &corev1.Secret{}
	err := k8sClient.Get(context.TODO(), name, serverSecret)
	if err != nil {
		return err
	}
	return k8sClient.Delete(context.TODO(), serverSecret)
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

	err = yaml.Unmarshal([]byte(data), &ge)
	if err != nil {
		return err
	}

	for _, fn := range patchFns {
		fn(ge)
	}

	err = k8sClient.Create(context.TODO(), ge)
	if err != nil {
		return err
	}
	return nil
}

func UninstallGrafana(k8sClient client.WithWatch, name client.ObjectKey) error {
	g := &grafanav1beta1.Grafana{}
	err := k8sClient.Get(context.TODO(), name, g)
	if err != nil {
		return err
	}
	return k8sClient.Delete(context.TODO(), g)

}

func InstallGrafanaExtension(k8sClient client.WithWatch, mode string) error {
	ge := &extensionv1alpha1.GrafanaExtension{}
	dir, err := GetManifestsDir()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(dir + "/grafana-ext-" + mode + ".yaml")
	if err != nil {
		return err
	}

	err = yaml.Unmarshal([]byte(data), &ge)
	if err != nil {
		return err
	}

	err = k8sClient.Create(context.TODO(), ge)
	if err != nil {
		return err
	}
	return nil
}

func UninstallGrafanaExtension(k8sClient client.WithWatch, name client.ObjectKey) error {
	g := &extensionv1alpha1.GrafanaExtension{}
	err := k8sClient.Get(context.TODO(), name, g)
	if err != nil {
		return err
	}
	return k8sClient.Delete(context.TODO(), g)
}
