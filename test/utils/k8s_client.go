// test/utils/k8s_client.go
package utils

import (
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
)

// GetK8sClient returns a controller-runtime client bound to the current cluster.
// It registers core + custom schemes before creating the client.
func GetK8sClient(customScheme *runtime.Scheme) client.Client {
	// Try in-cluster config, fallback to local kubeconfig
	cfg, err := rest.InClusterConfig()
	if err != nil {
		kubeconfig := clientcmd.RecommendedHomeFile
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
		if err != nil {
			panic(err)
		}
	}

	// Register default Kubernetes types
	if err := scheme.AddToScheme(customScheme); err != nil {
		panic(err)
	}

	// Register TenantOperator CRDs
	if err := mto.AddToScheme(customScheme); err != nil {
		panic(err)
	}

	// Create client with the enriched scheme
	c, err := client.New(cfg, client.Options{Scheme: customScheme})
	if err != nil {
		panic(err)
	}

	return c
}
