// test/utils/k8s_client.go
package utils

import (
	"github.com/go-logr/logr"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	tenantv1beta3 "github.com/stakater-ab/tenant-operator/api/v1beta3"
	"k8s.io/apimachinery/pkg/runtime"
	schema "k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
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

	registerSchema(customScheme)

	// Create client with the enriched scheme
	c, err := client.New(cfg, client.Options{Scheme: customScheme})
	if err != nil {
		panic(err)
	}

	return c
}

// GeFaketK8sClient returns a controller-runtime client bound to the current cluster.
// It registers core + custom schemes before creating the client.
func GetFakeK8sClient(customScheme *runtime.Scheme) client.WithWatch {
	return GetFakeK8sClientWithObjects(customScheme, []client.Object{})
}

func GetFakeK8sClientWithObjects(customScheme *runtime.Scheme, obj []client.Object) client.WithWatch {
	registerSchema(customScheme)
	// Create client with the enriched scheme
	f := crfake.NewClientBuilder().WithScheme(customScheme)

	if len(obj) > 0 {
		f.WithObjects(obj...)
	}
	c := f.Build()

	//c, err := client.New(cfg, client.Options{Scheme: customScheme})
	//if err != nil {
	//	panic(err)
	//}

	return c
}

func registerSchema(customScheme *runtime.Scheme) {
	// Register default Kubernetes types
	if customScheme.IsVersionRegistered(schema.GroupVersion{Version: "v1"}) {
		if err := scheme.AddToScheme(customScheme); err != nil {
			panic(err)
		}
	}

	// Register Extension CRDs
	if customScheme.IsVersionRegistered(extensionv1alpha1.GroupVersion) {
		if err := extensionv1alpha1.AddToScheme(customScheme); err != nil {
			panic(err)
		}
	}

	// Register TenantOperator CRDs
	if customScheme.IsVersionRegistered(tenantv1beta3.GroupVersion) {
		if err := tenantv1beta3.AddToScheme(customScheme); err != nil {
			panic(err)
		}
	}

	// Register GrafanaOperator CRDs
	if customScheme.IsVersionRegistered(grafanav1beta1.GroupVersion) {
		if err := grafanav1beta1.AddToScheme(customScheme); err != nil {
			panic(err)
		}
	}

}
