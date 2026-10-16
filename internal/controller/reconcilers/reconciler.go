package reconcilers

import (
	"context"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ReconcilerDeps holds shared dependencies injected into each stage reconciler.
type ReconcilerDeps struct {
	Client    client.Client
	APIReader client.Reader
	// Recorder emits Kubernetes events against the Grafana CR. May be nil
	// (unit tests, direct construction); stage reconcilers must nil-guard.
	Recorder record.EventRecorder
	// OperatorNamespace is the namespace the operator runs in. The tenant
	// reader ServiceAccounts live there, out of reach of tenant owners.
	OperatorNamespace string
}

type OperatorReconciler interface {
	Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error)
}
