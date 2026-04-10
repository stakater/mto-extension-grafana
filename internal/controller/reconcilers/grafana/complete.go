package grafana

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

type CompleteReconciler struct {
	client client.Client
}

func NewCompleteReconciler(deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	return &CompleteReconciler{
		client: deps.Client,
	}
}

func (r *CompleteReconciler) Reconcile(ctx context.Context, cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, scheme *runtime.Scheme, req ctrl.Request) (metav1.ConditionStatus, error) {
	log := logf.FromContext(ctx).WithName("Complete")

	log.V(1).Info("time for finishing touches")

	// place for finishing touches

	log.V(1).Info("reconciliation completed")

	return metav1.ConditionTrue, nil
}
