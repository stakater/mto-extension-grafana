package utils

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/types"
)

const (
	IdpSecretName = "grafana-sso-credentials"
	IdpURL        = "https://fake-issuer.com"
	ClientId      = "fake-client"
	ClientSecret  = "fake-secret"
	RedirectURI   = "https://grafana.external.url/login/generic_oauth"

	GrafanaAdminUserKey     = "GF_SECURITY_ADMIN_USER"
	GrafanaAdminPasswordKey = "GF_SECURITY_ADMIN_PASSWORD"
	GrafanaPort             = 3000
)

type Application interface {
	GetNamespacedName() types.NamespacedName
	GetName() string
	GetNamespace() string
	GetServiceUrl() string
	GetServicePort() int
	GetSecretName() string
	GetFilePath(file string) string
}

type appInstance struct {
	name           types.NamespacedName
	servicePort    int
	secretName     string
	filePathPrefix string
	filePathSuffix string
}

func NewGrafanaExtensionInstance() *appInstance {
	return &appInstance{
		name: types.NamespacedName{
			Name:      "grafana-extension",
			Namespace: "mto-system",
		},
		servicePort:    65355,
		secretName:     "",
		filePathPrefix: "grafana-ext-",
		filePathSuffix: ".yaml",
	}
}

func NewGrafanaInstance() *appInstance {
	return &appInstance{
		name: types.NamespacedName{
			Name:      "grafana",
			Namespace: "telemetry",
		},
		servicePort:    GrafanaPort,
		secretName:     "{{ name }}-admin-credentials",
		filePathPrefix: "grafana",
		filePathSuffix: ".yaml",
	}
}

func (c *appInstance) GetNamespacedName() types.NamespacedName {
	return c.name
}

func (c *appInstance) GetName() string {
	return c.name.Name
}

func (c *appInstance) GetNamespace() string {
	return c.name.Namespace
}

func (c *appInstance) GetServicePort() int {
	return c.servicePort
}

func (c *appInstance) GetServiceUrl() string {
	return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", c.name.Name, c.name.Namespace, c.servicePort)
}

func (c *appInstance) GetSecretName() string {
	str := strings.ReplaceAll(c.secretName, "{{ name }}", c.name.Name)
	str = strings.ReplaceAll(str, "{{ namespace }}", c.name.Namespace)
	return str
}

func (c *appInstance) GetFilePath(file string) string {
	dir, err := GetManifestsDir()
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s/%s%s%s", dir, c.filePathPrefix, file, c.filePathSuffix)
}
