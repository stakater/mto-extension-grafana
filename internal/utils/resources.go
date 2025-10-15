package utils

import (
	"context"
	"fmt"
	"strings"
	"text/template"

	"k8s.io/apimachinery/pkg/types"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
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
			Name:      "mto-extension-grafana",
			Namespace: "mto-extension-grafana-system",
		},
		servicePort:    65355,
		secretName:     "",
		filePathPrefix: "grafana-ext-",
		filePathSuffix: ".yaml",
	}
}

/*
Wait("endpoints", grafana.GetName()+"-service").
For("jsonpath={.subsets[0].addresses[0].ip}").
InNamespace(grafana.GetNamespace()).
WithTimeout(5 * time.Minute).
Do()
*/
func NewGrafanaInstance() *appInstance {
	return &appInstance{
		name: types.NamespacedName{
			Name:      "grafana",
			Namespace: "telemetry",
		},
		servicePort:    GrafanaPort,
		secretName:     "{{ .Name }}-admin-credentials",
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
	//return fmt.Sprintf("http://%s.%s.svc.cluster.local:%d", c.name.Name, c.name.Namespace, c.servicePort)
	return fmt.Sprintf("http://%s.%s.svc:%d", c.name.Name, c.name.Namespace, c.servicePort)
}

func (c *appInstance) GetSecretName() string {
	if c.secretName == "" {
		return ""
	}
	return c.namespacedNameTemplate(c.secretName)
}

func (c *appInstance) GetFilePath(file string) string {
	dir, err := GetManifestsDir()
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s/%s%s%s", dir, c.filePathPrefix, file, c.filePathSuffix)
}

func (c *appInstance) namespacedNameTemplate(entry string) string {
	log := logf.FromContext(context.TODO())
	t, err := template.New(c.name.Name + "_" + c.name.Namespace).Parse(entry)
	if err != nil {
		log.V(1).Info("failed to parse namespaced name template", "name", c.name.Name, "namespace", c.name.Namespace, "error", err.Error())
		return entry
	}

	builder := &strings.Builder{}
	if err := t.Execute(builder, c.name); err != nil {
		log.V(1).Info("failed to parse namespaced name template", "name", c.name.Name, "namespace", c.name.Namespace, "error", err.Error())
		return entry
	}
	return builder.String()
}
