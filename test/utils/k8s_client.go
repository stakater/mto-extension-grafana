// test/utils/k8s_client.go
package utils

import (
	"context"

	"github.com/go-logr/logr"
	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	tenantv1beta3 "github.com/stakater-ab/tenant-operator/api/v1beta3"
	"k8s.io/apimachinery/pkg/runtime"
	schema "k8s.io/apimachinery/pkg/runtime/schema"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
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

	if err := RegisterToScheme(customScheme); err != nil {
		panic(err)
	}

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
	if err := RegisterToScheme(customScheme); err != nil {
		panic(err)
	}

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

// Deprecated: use RegisterToScheme instead
// RegisterSchemas will create a new scheme, register all the required schemas and
// return the scheme
// It can be used to create a k8s client with all the required schemas registered
func RegisterSchemas() (*runtime.Scheme, error) {
	//currentScheme := &runtime.Scheme{}
	currentScheme := runtime.NewScheme()
	if err := RegisterToScheme(currentScheme); err != nil {
		return nil, err
	}
	return currentScheme, nil
}

// RegisterToScheme will register all the required schemas to the provided scheme
// It can be used to create a k8s client with all the required schemas registered
func RegisterToScheme(customScheme *runtime.Scheme) error {
	log := logf.FromContext(context.Background())

	type pkgPathProvider struct {
		GroupVersion schema.GroupVersion
		AddSchema    func(*runtime.Scheme) error
	}

	mapper := []pkgPathProvider{
		// Core Kubernetes types
		{
			GroupVersion: schema.GroupVersion{Version: "v1"},
			AddSchema:    clientgoscheme.AddToScheme,
		},
		// Grafana Extension CRDs
		{
			GroupVersion: extensionv1alpha1.GroupVersion,
			AddSchema:    extensionv1alpha1.AddToScheme,
		},
		// Tenant Operator CRDs
		{
			GroupVersion: tenantv1beta3.GroupVersion,
			AddSchema:    tenantv1beta3.AddToScheme,
		},
		// Grafana Operator CRDs
		{
			GroupVersion: grafanav1beta1.GroupVersion,
			AddSchema:    grafanav1beta1.AddToScheme,
		},
	}
	//logf.Log.V(1).Info("Before loading scheme", "scheme", fmt.Sprintf("%+v", customScheme))
	for _, provider := range mapper {
		gv := provider.GroupVersion.String()
		if customScheme.IsVersionRegistered(provider.GroupVersion) {
			if err := provider.AddSchema(customScheme); err != nil {
				log.V(1).Error(err, "failed to register '"+gv+"' scheme")
				return err
			}
			log.V(1).Info("registering '" + gv + "' scheme")
		} else {
			log.V(1).Info("'" + gv + "' scheme is already registered")
		}
	}
	//logf.Log.V(1).Info("Loaded Scheme", "scheme", fmt.Sprintf("%+v", customScheme))

	return nil
}
