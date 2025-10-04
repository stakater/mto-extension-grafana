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
	"time"

	//"k8s.io/apimachinery/pkg/runtime"
	//lint:ignore ST1001 ignore lint error for now
	//. "github.com/onsi/ginkgo/v2" //nolint:golint,revive
	//lint:ignore ST1001 ignore lint error for now
	. "github.com/onsi/gomega" //nolint:golint,revive
	"k8s.io/apimachinery/pkg/types"
	controllerruntime "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	yaml "sigs.k8s.io/yaml"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	grafanacontroller "github.com/grafana/grafana-operator/v5/controllers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func GetCommonLabels() map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by": "grafana-tenant-extension-operator",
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
		return client.IgnoreNotFound(err)
	}
	log.V(1).Info("deleting namespace", "name", name)
	err = k8sClient.Delete(context.TODO(), resource)
	if err != nil {
		return client.IgnoreNotFound(err)
	}

	Eventually(func() error {
		ns := &corev1.Namespace{}
		err := k8sClient.Get(context.TODO(), typeNamespacedName, ns)
		if err == nil {
			return fmt.Errorf("namespace %s still exists", typeNamespacedName.Name)
		}
		return client.IgnoreNotFound(err)
	}).
		WithTimeout(30 * time.Second).
		WithPolling(2 * time.Second).
		ShouldNot(HaveOccurred())
	return nil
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
	log.V(1).Info("deleting configmap", "name", name.Name, "namespace", name.Namespace)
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
	log := logf.FromContext(context.TODO()).WithName("CreateSecret")
	resource := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name.Name,
			Namespace: name.Namespace,
		},
		Data: data,
	}
	//log.V(1).Info("creating secret", "name", name.Name, "namespace", name.Namespace, "dataKeys", data)
	log.V(1).Info("creating secret", "name", name.Name, "namespace", name.Namespace)
	return k8sClient.Create(context.TODO(), resource)
}

func CreateSecretFromFile(k8sClient client.Client, name string) error {
	log := logf.FromContext(context.TODO()).WithName("CreateSecretFromFile")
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
	typedName := types.NamespacedName{
		Name:      resource.GetObjectMeta().GetName(),
		Namespace: resource.GetObjectMeta().GetNamespace(),
	}
	//log.V(1).Info("creating secret", "name", typedName.Name, "namespace", typedName.Namespace, "dataKeys", resource.Data)
	log.V(1).Info("creating secret from file", "file", name, "name", typedName.Name, "namespace", typedName.Namespace)
	return CreateSecret(k8sClient, typedName, resource.Data)
}

func DeleteSecret(k8sClient client.Client, name types.NamespacedName) error {
	log := logf.FromContext(context.TODO())
	// Server auth secret
	serverSecret := &corev1.Secret{}
	err := k8sClient.Get(context.TODO(), name, serverSecret)
	if err != nil {
		return err
	}
	log.V(1).Info("deleting secret", "name", name.Name, "namespace", name.Namespace)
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

func InstallGrafana(k8sClient client.Client, patchFns ...func(*grafanav1beta1.Grafana)) error {
	//log := logf.FromContext(context.TODO())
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

	err = k8sClient.Create(context.TODO(), ge)
	if err != nil {
		return err
	}

	err = CreateSecretFromFile(k8sClient, "grafana-admin-credentials.yaml")
	if err != nil {
		return err
	}

	err = CreateSecretFromFile(k8sClient, "grafana-service-account-token.yaml")
	if err != nil {
		return err
	}

	return nil
}

func ReconcileGrafana(k8sClient client.Client) error {
	ge := &grafanav1beta1.Grafana{}
	n := types.NamespacedName{
		Namespace: ge.GetObjectMeta().GetNamespace(),
		Name:      ge.GetObjectMeta().GetName(),
	}
	recon := grafanacontroller.GrafanaReconciler{
		Client:        k8sClient,
		Scheme:        k8sClient.Scheme(),
		IsOpenShift:   false,
		ClusterDomain: "cluster.local",
	}
	res, err := recon.Reconcile(context.TODO(), controllerruntime.Request{
		NamespacedName: n,
	})
	Expect(err).ShouldNot(HaveOccurred())
	Expect(res.RequeueAfter).Should(BeNumerically("==", 0))
	Eventually(func() error {
		g := &grafanav1beta1.Grafana{}
		err := k8sClient.Get(context.TODO(), n, g)

		if err != nil {
			return err
		}
		if g.Status.AdminURL == "" || g.Status.StageStatus != grafanav1beta1.OperatorStageResultSuccess {
			return fmt.Errorf("grafana resource '%s' not running", n.String())
		}
		return nil
	}).
		//WithTimeout(90 * time.Second).
		WithTimeout(30 * time.Second).
		WithPolling(2 * time.Second).
		ShouldNot(HaveOccurred())
	return nil
}

func UninstallGrafana(k8sClient client.Client, name client.ObjectKey) error {
	log := logf.FromContext(context.TODO())
	g := &grafanav1beta1.Grafana{}
	err := k8sClient.Get(context.TODO(), name, g)
	if err != nil {
		return err
	}
	log.V(1).Info("deleting instance", "name", name.Name, "namespace", name.Namespace)
	err = k8sClient.Delete(context.TODO(), g)
	if err != nil {
		return err
	}
	Eventually(func() error {
		g := &grafanav1beta1.Grafana{}
		err := k8sClient.Get(context.TODO(), name, g)
		if err == nil {
			return fmt.Errorf("grafana resource %s still exists", name.String())
		}
		return client.IgnoreNotFound(err)
	}).
		WithTimeout(90 * time.Second).
		WithPolling(2 * time.Second).
		ShouldNot(HaveOccurred())

	err = DeleteSecret(k8sClient, client.ObjectKey{Name: name.Name + "-admin-credentials", Namespace: name.Namespace})
	if err != nil {
		return err
	}

	return nil
}

func InstallGrafanaDashboards(k8sClient client.Client) error {
	log := logf.FromContext(context.TODO()).WithName("InstallGrafanaDashboards")
	dir, err := GetManifestsDir()
	if err != nil {
		return err
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "dashboard-*.yaml"))

	for _, match := range matches {
		log.Info("processing file", "file", match)
		data, err := os.ReadFile(match)
		if err != nil {
			return err
		}
		ds := &grafanav1beta1.GrafanaDashboard{}
		err = yaml.Unmarshal(data, ds)
		if err != nil {
			return err
		}
		err = k8sClient.Create(context.TODO(), ds)
		if err != nil {
			log.Error(err, "failed to create Grafana dashboard", "name", ds.Name)
			return err
		}
	}

	return nil
}

func UninstallGrafanaDashboards(k8sClient client.Client, namespace string) error {
	log := logf.FromContext(context.TODO()).WithName("UninstallGrafanaDashboards")
	dashboardList := &grafanav1beta1.GrafanaDashboardList{}
	opts := []client.ListOption{
		client.InNamespace(namespace),
	}
	err := k8sClient.List(context.TODO(), dashboardList, opts...)
	if err != nil || len(dashboardList.Items) == 0 {
		log.V(1).Info("no GrafanaDashboard resources found", "namespace", namespace)
		return nil
	}

	for _, ds := range dashboardList.Items {
		log.V(1).Info("deleting GrafanaDashboard resource", "name", ds.Name, "namespace", ds.Namespace)
		err = k8sClient.Delete(context.TODO(), &ds)
		if err != nil {
			log.Error(err, "failed to delete GrafanaDashboard resource", "name", ds.Name)
		}
	}

	return nil
}

func InstallGrafanaDashboard(k8sClient client.Client, name string) error {
	log := logf.FromContext(context.TODO())
	ds := &grafanav1beta1.GrafanaDashboard{}

	dir, err := GetManifestsDir()
	if err != nil {
		return err
	}
	log.Info("processing file", "file", "dashboard-"+name+".yaml")
	data, err := os.ReadFile(fmt.Sprintf(dir+"/dashboard-%s.yaml", name))
	if err != nil {
		return err
	}

	err = yaml.Unmarshal(data, &ds)
	if err != nil {
		return err
	}

	err = k8sClient.Create(context.TODO(), ds)
	if err != nil {
		return err
	}
	return nil
}

func UninstallGrafanaDashboard(k8sClient client.Client, name types.NamespacedName) error {
	log := logf.FromContext(context.TODO())
	ds := &grafanav1beta1.GrafanaDashboard{}
	err := k8sClient.Get(context.TODO(), name, ds)
	if err != nil {
		return err
	}
	log.V(1).Info("deleting instance", "name", name.Name, "namespace", name.Namespace)
	err = k8sClient.Delete(context.TODO(), ds)
	if err != nil {
		return err
	}
	Eventually(func() error {
		ds := &grafanav1beta1.GrafanaDashboard{}
		err := k8sClient.Get(context.TODO(), name, ds)
		if err == nil {
			return fmt.Errorf("grafana resource %s still exists", name.String())
		}
		return client.IgnoreNotFound(err)
	}).
		WithTimeout(90 * time.Second).
		WithPolling(2 * time.Second).
		ShouldNot(HaveOccurred())

	return nil
}

func InstallGrafanaDatasources(k8sClient client.Client) error {
	log := logf.FromContext(context.TODO()).WithName("InstallGrafanaDatasources")
	dir, err := GetManifestsDir()
	if err != nil {
		return err
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "datasource-*.yaml"))

	for _, match := range matches {
		log.Info("processing file", "file", match)
		data, err := os.ReadFile(match)
		if err != nil {
			return err
		}
		ds := &grafanav1beta1.GrafanaDatasource{}
		err = yaml.Unmarshal(data, ds)
		if err != nil {
			return err
		}
		err = k8sClient.Create(context.TODO(), ds)
		if err != nil {
			log.Error(err, "failed to create Grafana datasource", "name", ds.Name)
			return err
		}
	}

	return nil
}

func UninstallGrafanaDatasources(k8sClient client.Client, namespace string) error {
	log := logf.FromContext(context.TODO()).WithName("UninstallGrafanaDatasources")
	datasourceList := &grafanav1beta1.GrafanaDatasourceList{}
	opts := []client.ListOption{
		client.InNamespace(namespace),
	}
	err := k8sClient.List(context.TODO(), datasourceList, opts...)
	if err != nil || len(datasourceList.Items) == 0 {
		log.V(1).Info("no GrafanaDatasource resources found", "namespace", namespace)
		return nil
	}

	for _, ds := range datasourceList.Items {
		log.V(1).Info("deleting GrafanaDatasource resource", "name", ds.Name, "namespace", ds.Namespace)
		err = k8sClient.Delete(context.TODO(), &ds)
		if err != nil {
			log.Error(err, "failed to delete GrafanaDatasource resource", "name", ds.Name)
		}
	}

	return nil
}

func InstallGrafanaDatasource(k8sClient client.Client, name string) error {
	log := logf.FromContext(context.TODO())
	ds := &grafanav1beta1.GrafanaDatasource{}

	dir, err := GetManifestsDir()
	if err != nil {
		return err
	}
	log.Info("processing file", "file", "datasource-"+name+".yaml")
	data, err := os.ReadFile(fmt.Sprintf(dir+"/datasource-%s.yaml", name))
	if err != nil {
		return err
	}

	err = yaml.Unmarshal(data, &ds)
	if err != nil {
		return err
	}

	err = k8sClient.Create(context.TODO(), ds)
	if err != nil {
		return err
	}
	return nil
}

func UninstallGrafanaDatasource(k8sClient client.Client, name types.NamespacedName) error {
	log := logf.FromContext(context.TODO())
	ds := &grafanav1beta1.GrafanaDatasource{}
	err := k8sClient.Get(context.TODO(), name, ds)
	if err != nil {
		return err
	}
	log.V(1).Info("deleting instance", "name", name.Name, "namespace", name.Namespace)
	err = k8sClient.Delete(context.TODO(), ds)
	if err != nil {
		return err
	}
	Eventually(func() error {
		ds := &grafanav1beta1.GrafanaDatasource{}
		err := k8sClient.Get(context.TODO(), name, ds)
		if err == nil {
			return fmt.Errorf("grafana resource %s still exists", name.String())
		}
		return client.IgnoreNotFound(err)
	}).
		WithTimeout(90 * time.Second).
		WithPolling(2 * time.Second).
		ShouldNot(HaveOccurred())

	return nil
}

func GetGrafanaExtensionCR(mode string) (*extv1alpha1.Grafana, error) {
	ge := &extv1alpha1.Grafana{}
	dir, err := GetManifestsDir()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(dir + "/grafana-ext-" + mode + ".yaml")
	if err != nil {
		return nil, err
	}

	err = yaml.Unmarshal(data, &ge)
	if err != nil {
		return nil, err
	}
	return ge, nil
}

func InstallGrafanaExtension(k8sClient client.Client, mode string, ge *extv1alpha1.Grafana) error {
	log := logf.FromContext(context.TODO()).WithName("InstallGrafanaExtension")
	log.Info("Getting Grafana Extension CR", "mode", mode)
	g, err := GetGrafanaExtensionCR(mode)
	if err != nil {
		return err
	}

	// Copy the contents of g into ge
	*ge = *g

	log.Info("Creating Grafana Extension CR", "name", ge.Name, "namespace", ge.Namespace)
	err = k8sClient.Create(context.TODO(), ge)
	if err != nil {
		log.Error(err, "failed to create Grafana Extension CR", "name", ge.Name, "namespace", ge.Namespace)
		return err
	}

	//err = CreateSecretFromFile(k8sClient, "grafana-admin-credentials.yaml")
	//if err != nil {
	//	return err
	//}

	return nil
}

func UninstallGrafanaExtension(k8sClient client.Client, name client.ObjectKey) error {
	log := logf.FromContext(context.TODO())
	g := &extv1alpha1.Grafana{}
	err := k8sClient.Get(context.TODO(), name, g)
	if err != nil {
		return err
	}
	log.V(1).Info("deleting instance", "name", name.Name, "namespace", name.Namespace)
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
