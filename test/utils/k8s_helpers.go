package utils

import (
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/config"
)

// Returns a controller-runtime client.
func GetK8sClient() client.Client {
	cfg := config.GetConfigOrDie()
	c, err := client.New(cfg, client.Options{})
	if err != nil {
		panic(err)
	}
	return c
}

// Returns a dynamic client.
func GetDynamicClient() dynamic.Interface {
	cfg := config.GetConfigOrDie()
	c, err := dynamic.NewForConfig(cfg)
	if err != nil {
		panic(err)
	}
	return c
}
