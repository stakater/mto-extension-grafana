package utils

import (
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	tenantv1beta3 "github.com/stakater-ab/tenant-operator/api/v1beta3"
	// +kubebuilder:scaffold:imports
)

func RegisterSchemes(customScheme *runtime.Scheme) error {
	var err error
	// Register default Kubernetes types
	if err = clientgoscheme.AddToScheme(customScheme); err != nil {
		return err
	}
	// Register Grafana CRDs
	if err = extensionv1alpha1.AddToScheme(customScheme); err != nil {
		return err
	}
	// Register TenantOperator CRDs
	if err = tenantv1beta3.AddToScheme(customScheme); err != nil {
		return err
	}
	// Register Grafana CRDs
	if err = grafanav1beta1.AddToScheme(customScheme); err != nil {
		return err
	}
	// +kubebuilder:scaffold:scheme

	return nil
}
