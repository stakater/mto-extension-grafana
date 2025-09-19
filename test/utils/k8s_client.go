// test/utils/k8s_client.go
package utils

import (
	"github.com/go-logr/logr"
	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// GetK8sClient returns a controller-runtime client bound to the current cluster.
// It registers core + custom schemes before creating the client.
func GetK8sClient(customScheme *runtime.Scheme) client.Client {
	log := logr.Logger{}
	// Try in-cluster config, fallback to local kubeconfig
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Info("Falling back to local kubeconfig as in-cluster config not found")
		// Fallback to kubeconfig
		kubeconfig := clientcmd.RecommendedHomeFile
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
		if err != nil {
			panic(err)
		}
	}

	utils.RegisterSchemes(customScheme)

	// Create client with the enriched scheme
	c, err := client.New(cfg, client.Options{Scheme: customScheme})
	if err != nil {
		panic(err)
	}

	return c
}
