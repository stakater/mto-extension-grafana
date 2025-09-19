package utils

import (
	"context"
	"fmt"
	"os"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	yaml "sigs.k8s.io/yaml"

	"github.com/go-logr/logr"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
)

type GrafanaInstance struct {
	name   types.NamespacedName
	client client.Client
	log    logr.Logger
}

func NewGrafanaInstance(k8sClient client.Client) *GrafanaInstance {
	return &GrafanaInstance{
		name: types.NamespacedName{
			Name:      "grafana",
			Namespace: "telemetry",
		},
		client: k8sClient,
		log:    logr.FromContextOrDiscard(context.TODO()),
	}
}

func (c *GrafanaInstance) Build() (*grafanav1beta1.Grafana, error) {
	ge := &grafanav1beta1.Grafana{}

	data, err := os.ReadFile(c.GetFilePath())
	if err != nil {
		c.log.Error(err, "failed to read file")
		return nil, err
	}

	err = yaml.Unmarshal([]byte(data), &ge)
	if err != nil {
		c.log.Error(err, "failed to unmarshal grafana resource")
		return nil, err
	}
	return ge, nil
}

func (c *GrafanaInstance) Create(patchFns ...func(*grafanav1beta1.Grafana)) (*grafanav1beta1.Grafana, error) {
	ge, err := c.Build()
	if err != nil {
		return nil, err
	}

	// we need to create a namespace in the cluster
	//CreateNamespace(c.client, c.name.Namespace)

	for _, fn := range patchFns {
		fn(ge)
	}

	err = c.client.Create(context.TODO(), ge)
	if err != nil {
		return nil, err
	}
	return ge, nil
}

func (c *GrafanaInstance) Delete() error {
	g := &grafanav1beta1.Grafana{}
	err := c.client.Get(context.TODO(), c.name, g)
	if err != nil {
		return err
	}
	return c.client.Delete(context.TODO(), g)
}

func (c *GrafanaInstance) Cleanup() error {
	c.Delete()

	//DeleteNamespace(c.client, c.name.Namespace)
	return nil
}

func (c *GrafanaInstance) GetNamespacedName() types.NamespacedName {
	return c.name
}

func (c *GrafanaInstance) GetName() string {
	return c.name.Name
}

func (c *GrafanaInstance) GetNamespace() string {
	return c.name.Namespace
}

func (c *GrafanaInstance) GetHost() string {
	return fmt.Sprintf("%s.%s.svc.cluster.local", c.name.Name, c.name.Namespace)
}

func (c *GrafanaInstance) GetPort() int {
	return 3000
}

func (c *GrafanaInstance) GetUrl() string {
	return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", c.name.Name, c.name.Namespace, c.GetPort())
}

func (c *GrafanaInstance) GetSecretName() string {
	return fmt.Sprintf("%s-admin-credentials", c.name.Name)
}

func (c *GrafanaInstance) GetAdminUserKey() string {
	return "GF_SECURITY_ADMIN_USER"
}

func (c *GrafanaInstance) GetAdminPasswordKey() string {
	return "GF_SECURITY_ADMIN_PASSWORD"
}

func (c *GrafanaInstance) GetApiUsername() (string, error) {
	value, err := GetValueFromSecretKey(context.TODO(), &corev1.SecretKeySelector{
		Key: c.GetAdminPasswordKey(),
		LocalObjectReference: corev1.LocalObjectReference{
			Name: c.GetSecretName(),
		},
	}, c.client, c.name.Namespace)
	if err != nil {
		return "", err
	}
	return string(value), nil
}

func (c *GrafanaInstance) GetApiPassword() (string, error) {
	value, err := GetValueFromSecretKey(context.TODO(), &corev1.SecretKeySelector{
		Key: c.GetAdminPasswordKey(),
		LocalObjectReference: corev1.LocalObjectReference{
			Name: c.GetSecretName(),
		},
	}, c.client, c.name.Namespace)
	if err != nil {
		return "", err
	}
	return string(value), nil
}

func (c *GrafanaInstance) GetFilePath() string {
	dir, err := GetManifestsDir()
	if err != nil {
		return ""
	}

	return fmt.Sprintf("%s/grafana.yaml", dir)
}
