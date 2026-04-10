package reconcilers

import (
	"context"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ReconcilerDeps holds shared dependencies injected into each stage reconciler.
type ReconcilerDeps struct {
	Client    client.Client
	APIReader client.Reader
}

type OperatorReconciler interface {
	Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error)
}
