package utils

import (
	"context"
	"fmt"

	"github.com/go-logr/logr"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type GrafanaExtension struct {
	name   types.NamespacedName
	client client.Client
	log    logr.Logger
}

func NewGrafanaExtensionInstance(k8sClient client.Client) *GrafanaExtension {
	return &GrafanaExtension{
		name: types.NamespacedName{
			Name:      "grafana-extension",
			Namespace: "mto-system",
		},
		client: k8sClient,
		log:    logr.FromContextOrDiscard(context.TODO()),
	}
}

/*
	func (c *GrafanaExtension) Build(name string) (*extensionv1alpha1.GrafanaExtension, error) {
		ge := &extensionv1alpha1.GrafanaExtension{}
		filePath := c.GetFilePath(name)
		data, err := os.ReadFile(filePath)
		if err != nil {
			c.log.Error(err, "failed to read file")
			return nil, err
		}

		err = yaml.Unmarshal([]byte(data), &ge)
		if err != nil {
			c.log.Error(err, "failed to unmarshal extension resource")
			return nil, err
		}
		return ge, nil
	}

	func (c *GrafanaExtension) Create(name string) (*extensionv1alpha1.GrafanaExtension, error) {
		ge, err := c.Build(name)
		if err != nil {
			return nil, err
		}

		// we need to create a namespace in the cluster
		//CreateNamespace(c.client, c.name.Namespace)

		err = c.client.Create(context.TODO(), ge)
		if err != nil {
			return nil, err
		}
		return ge, nil
	}

	func (c *GrafanaExtension) CreateWithPatch(patchFns ...func(*extensionv1alpha1.GrafanaExtension)) (*extensionv1alpha1.GrafanaExtension, error) {
		ge, err := c.Build("")
		if err != nil {
			return nil, err
		}

		for _, fn := range patchFns {
			fn(ge)
		}

		// we need to create a namespace in the cluster
		//CreateNamespace(c.client, c.name.Namespace)

		err = c.client.Create(context.TODO(), ge)
		if err != nil {
			return nil, err
		}
		return ge, nil
	}

	func (c *GrafanaExtension) Delete() error {
		g := &extensionv1alpha1.GrafanaExtension{}
		err := c.client.Get(context.TODO(), c.name, g)
		if err != nil {
			return err
		}
		return c.client.Delete(context.TODO(), g)
	}

	func (c *GrafanaExtension) Cleanup() error {
		c.Delete()

		//DeleteNamespace(c.client, c.name.Namespace)
		return nil
	}
*/
func (c *GrafanaExtension) GetNamespacedName() types.NamespacedName {
	return c.name
}

func (c *GrafanaExtension) GetName() string {
	return c.name.Name
}

func (c *GrafanaExtension) GetNamespace() string {
	return c.name.Namespace
}

func (c *GrafanaExtension) GetFilePath(file string) string {
	if file == "" {
		file = "disabled"
	}
	dir, err := GetManifestsDir()
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s/grafana-ext-%s.yaml", dir, file)
}
