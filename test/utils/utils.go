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
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"

	//lint:ignore ST1001 ignore lint error for now
	. "github.com/onsi/ginkgo/v2" //nolint:golint,revive

	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

const (
	prometheusOperatorVersion = "v0.85.0"
	prometheusOperatorURL     = "https://github.com/prometheus-operator/prometheus-operator/" +
		"releases/download/%s/bundle.yaml"

	certmanagerVersion = "v1.18.2"
	certmanagerURLTmpl = "https://github.com/cert-manager/cert-manager/" +
		"releases/download/%s/cert-manager.yaml"

	grafanaOperatorVersion = "v5.19.4"
	grafanaOperatorURL     = "https://github.com/grafana/grafana-operator/" +
		"releases/download/%s/kustomize-cluster_scoped.yaml"
	//    "releases/latest/download/kustomize-cluster_scoped.yaml"
	//    "releases/download/%s/kustomize-namespace_scoped.yaml"

	strKind = "kind"
)

// --- Prometheus related utils ---

// InstallPrometheusOperator installs the prometheus Operator to be used to export the enabled metrics.
func InstallPrometheusOperator() error {
	url := fmt.Sprintf(prometheusOperatorURL, prometheusOperatorVersion)
	cli := NewK8SCli()
	if _, err := cli.Create(url, "").Do(); err != nil {
		warnError(err)
		return err
	}
	//return cli.WaitForDeployment("prometheus-operator", "default", 5*time.Minute)
	return nil
}

// UninstallPrometheusOperator uninstalls the prometheus
func UninstallPrometheusOperator() {
	url := fmt.Sprintf(prometheusOperatorURL, prometheusOperatorVersion)
	if _, err := NewK8SCli().Delete(url, "").Do(); err != nil {
		warnError(err)
	}
}

// --- Cert Manager related utils ---

// InstallCertManager installs the cert manager bundle.
func InstallCertManager() error {
	url := fmt.Sprintf(certmanagerURLTmpl, certmanagerVersion)
	cli := NewK8SCli()
	if _, err := cli.Create(url, "").Do(); err != nil {
		warnError(err)
		return err
	}
	//cmd := exec.Command("kubectl", "apply", "-f", url)
	//if _, err := Run(cmd); err != nil {
	//	return err
	//}

	// Wait for cert-manager-webhook to be ready, which can take time if cert-manager
	// was re-installed after uninstalling on a cluster.
	if _, err := cli.Wait("deployment.apps", "cert-manager-webhook").
		For("condition=Available").
		InNamespace("cert-manager").
		WithTimeout(5 * time.Minute).
		Do(); err != nil {
		warnError(err)
		return err
	}
	//cmd = exec.Command("kubectl", "wait", "deployment.apps/cert-manager-webhook",
	//	"--for", "condition=Available",
	//	"--namespace", "cert-manager",
	//	"--timeout", "5m",
	//)
	//_, err := Run(cmd)
	//return err

	return nil
}

// UninstallCertManager uninstalls the cert manager
func UninstallCertManager() {
	url := fmt.Sprintf(certmanagerURLTmpl, certmanagerVersion)
	if _, err := NewK8SCli().Delete(url, "").Do(); err != nil {
		warnError(err)
	}
	//cmd := exec.Command("kubectl", "delete", "-f", url)
	//if _, err := Run(cmd); err != nil {
	//	warnError(err)
	//}
}

// --- KIND related utils ---

// CreateKindClusterWithName creates a kind cluster
func CreateKindClusterWithName() error {
	cluster := strKind
	clusterConfig := "kind-config"

	if v, ok := os.LookupEnv("KIND_CONFIG"); ok {
		clusterConfig = v
	} else {
		f, err := os.CreateTemp("", clusterConfig+".*")
		if err != nil {
			return err
		}
		clusterConfig = f.Name()
		configData := "" +
			"kind: Cluster\n" +
			"apiVersion: kind.x-k8s.io/v1alpha4\n" +
			"nodes:\n" +
			"- role: control-plane\n" +
			"  extraPortMappings:\n" +
			"  - containerPort: 30000\n" +
			"    hostPort: 30000\n" +
			"  - containerPort: 30001\n" +
			"    hostPort: 30001\n" +
			"  - containerPort: 30002\n" +
			"    hostPort: 30002\n" +
			"  - containerPort: 30003\n" +
			"    hostPort: 30003\n" +
			"  - containerPort: 30004\n" +
			"    hostPort: 30004\n" +
			"  - containerPort: 30005\n" +
			"    hostPort: 30005\n" +
			"- role: worker\n" +
			"- role: worker"

		// clean up
		defer func() {
			if err := os.Remove(f.Name()); err != nil {
				warnError(err)
			}
		}()

		if _, err := f.Write([]byte(configData)); err != nil {
			if err2 := f.Close(); err2 != nil {
				warnError(err2)
			}
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}

	if v, ok := os.LookupEnv("KIND_CLUSTER"); ok {
		cluster = v
	}

	kindOptions := []string{"create", "cluster", "--name", cluster, "--config", clusterConfig}
	cmd := exec.Command(strKind, kindOptions...)
	_, err := Run(cmd)
	return err
}

// DeleteKindClusterWithName deletes a kind cluster with the specified name
func DeleteKindClusterWithName() error {
	cluster := "kind"
	if v, ok := os.LookupEnv("KIND_CLUSTER"); ok {
		cluster = v
	}
	kindOptions := []string{"delete", "cluster", "--name", cluster}
	cmd := exec.Command("kind", kindOptions...)
	_, err := Run(cmd)
	return err
}

// LoadImageToKindClusterWithName loads a local docker image to the kind cluster
func LoadImageToKindClusterWithName(name string) error {
	cluster := "kind"
	if v, ok := os.LookupEnv("KIND_CLUSTER"); ok {
		cluster = v
	}
	kindOptions := []string{"load", "docker-image", name, "--name", cluster}
	cmd := exec.Command("kind", kindOptions...)
	_, err := Run(cmd)
	return err
}

// --- Other utils ---

// GetProjectDir will return the directory where the project is
func GetProjectDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return wd, err
	}
	wd = strings.Replace(wd, "/test/e2e", "", -1)
	return wd, nil
}

func warnError(err error) {
	_, _ = fmt.Fprintf(GinkgoWriter, "warning: %v\n", err)
}

// Run executes the provided command within this context
func Run(cmd *exec.Cmd) ([]byte, error) {
	dir, _ := GetProjectDir()
	cmd.Dir = dir

	if err := os.Chdir(cmd.Dir); err != nil {
		_, _ = fmt.Fprintf(GinkgoWriter, "chdir dir: %s\n", err)
	}

	cmd.Env = append(os.Environ(), "GO111MODULE=on")
	command := strings.Join(cmd.Args, " ")
	_, _ = fmt.Fprintf(GinkgoWriter, "running: %s\n", command)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s failed with error: (%v) %s", command, err, string(output))
	}

	return output, nil
}

// --- Grafana related utils ---

// InstallGrafanaOperator installs the operator bundle.
func InstallGrafanaOperator() error {
	url := fmt.Sprintf(grafanaOperatorURL, grafanaOperatorVersion)
	cli := NewK8SCli().Create(url, "")
	//cli := NewK8SCli().Apply(url, "")

	if strings.HasSuffix(url, "kustomize-namespace_scoped.yaml") {
		cli.InNamespace("grafana-operator")
	}

	if _, err := cli.Do(); err != nil {
		warnError(err)
		return err
	}
	if _, err := NewK8SCli().Wait("deployment.apps", "grafana-operator-controller-manager").
		For("condition=Available").
		InNamespace("grafana").
		WithTimeout(5 * time.Minute).
		Do(); err != nil {
		warnError(err)
		return err
	}
	return nil
}

// UninstallGrafanaOperator uninstalls the operator bundle.
func UninstallGrafanaOperator() {
	url := fmt.Sprintf(grafanaOperatorURL, grafanaOperatorVersion)
	cli := NewK8SCli().Delete(url, "")
	if strings.HasSuffix(url, "kustomize-namespace_scoped.yaml") {
		cli.InNamespace("grafana-operator")
	}

	if _, err := cli.Do(); err != nil {
		warnError(err)
	}
}

// InstallGrafana installs the grafana bundle.
func InstallGrafana() error {
	g := utils.NewGrafanaInstance()
	cli := NewK8SCli()
	if _, err := cli.Create(g.GetFilePath(""), "").InNamespace(g.GetNamespace()).Do(); err != nil {
		warnError(err)
		return err
	}

	if _, err := cli.Wait("deployment.apps", g.GetName()+"-deployment").
		For("create").
		InNamespace(g.GetNamespace()).
		WithTimeout(5 * time.Minute).
		Do(); err != nil {
		warnError(err)
		return err
	}
	if _, err := cli.Wait("deployment.apps", g.GetName()+"-deployment").
		For("condition=Available").
		InNamespace(g.GetNamespace()).
		WithTimeout(5 * time.Minute).
		Do(); err != nil {
		warnError(err)
		return err
	}
	return nil
}

// UninstallGrafana uninstalls the grafana bundle.
func UninstallGrafana() {
	g := utils.NewGrafanaInstance()
	if _, err := NewK8SCli().Delete(g.GetFilePath(""), "").InNamespace(g.GetNamespace()).Do(); err != nil {
		warnError(err)
	}
}

// --- Grafana Extension related utils ---

// InstallGrafanaExtension installs the extension bundle.
func InstallGrafanaExtension(mode string) error {
	g := utils.NewGrafanaExtensionInstance()
	cli := NewK8SCli()
	if _, err := cli.Create(g.GetFilePath(mode), "").InNamespace(g.GetNamespace()).Do(); err != nil {
		warnError(err)
		return err
	}
	//return cli.WaitForDeployment(g.GetName()+"-deployment", g.GetNamespace(), 5*time.Minute)
	return nil
}

// UninstallGrafanaExtension uninstalls the extension bundle.
func UninstallGrafanaExtension(mode string) {
	g := utils.NewGrafanaExtensionInstance()
	if _, err := NewK8SCli().Delete(g.GetFilePath(mode), "").InNamespace(g.GetNamespace()).Do(); err != nil {
		warnError(err)
	}
}

func GetSecret(name, namespace string) (*corev1.Secret, error) {
	response, err := NewK8SCli().Get("secret", name).InNamespace(namespace).Do()
	if err != nil {
		warnError(err)
		return nil, err
	}
	var secret corev1.Secret
	err = response.Object(&secret)
	if err != nil {
		warnError(err)
		return nil, err
	}
	return &secret, nil
}
