package controller

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	krtunstructured "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"

	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	reconcilers_grafana "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers/grafana"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// GrafanaReconciler reconciles a Grafana object
type GrafanaReconciler struct {
	client.Client
	Scheme      *runtime.Scheme
	Metrics     *utils.Metrics
	PerfMonitor *utils.PerformanceMonitor
}

// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanas,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanas/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=telemetry.tenantoperator.stakater.com,resources=grafanas,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=telemetry.tenantoperator.stakater.com,resources=grafanas/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=telemetry.tenantoperator.stakater.com,resources=grafanas/finalizers,verbs=update
// +kubebuilder:rbac:groups=tenantoperator.stakater.com,resources=tenants,verbs=get;list;watch
// +kubebuilder:rbac:groups=tenantoperator.stakater.com,resources=tenants/status,verbs=get;list
// +kubebuilder:rbac:groups=user.openshift.io,resources=groups,verbs=get;list
// +kubebuilder:rbac:groups="",resources=events,verbs=get;list;watch;create;patch
// +kubebuilder:rbac:groups="",resources=configmaps;secrets;serviceaccounts;services;persistentvolumeclaims,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanadatasources,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanadatasources/status;grafanadatasources/finalizers,verbs=get;update;patch
// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanadashboards,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanadashboards/status;grafanadashboards/finalizers,verbs=get;update;patch

func (r *GrafanaReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx).WithName("GrafanaReconciler")
	ctx = logf.IntoContext(ctx, log)

	var result ctrl.Result
	var finalErr error

	if r.PerfMonitor != nil {
		finalErr = r.PerfMonitor.TimedOperation("reconcile", func() error {
			var err error
			result, err = r.doReconcile(ctx, req)
			return err
		})
	} else {
		result, finalErr = r.doReconcile(ctx, req)
	}

	if r.Metrics != nil {
		status := "success"
		if finalErr != nil {
			status = "error"
		}
		r.Metrics.RecordReconciliation("GrafanaReconciler", status, 0)
	}

	return result, finalErr
}

//nolint:unparam
func (r *GrafanaReconciler) doReconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx).WithName("GrafanaReconciler")

	ext := &extv1alpha1.Grafana{}
	if err := r.Get(ctx, req.NamespacedName, ext); err != nil {
		errorString := "failed to get current resource, there is no reason to continue"
		log.Error(err, errorString)
		utils.SetCondGen(ext, extv1alpha1.OperatorStageSetup, metav1.ConditionUnknown, extv1alpha1.ReasonError, errorString)
		if err2 := r.Status().Update(ctx, ext); err2 != nil {
			log.Error(err2, "failed to update status")
		}
		return ctrl.Result{}, err
	}

	vars := &extv1alpha1.OperatorReconcileVars{}
	stages := GetInstallationStages()
	for _, stage := range stages {
		log.V(1).Info("setting conditions for stage", "stage", stage)
		utils.SetCondGen(ext, stage, metav1.ConditionUnknown, extv1alpha1.ReasonReconciling, fmt.Sprintf("%s: %s", stage, extv1alpha1.ReasonReconciling))

		reconciler := GetReconcilerForStage(stage, r.Client)
		if reconciler == nil {
			log.Info("no reconciler known for stage", "stage", stage)
			continue
		}

		log.V(1).Info("running stage", "stage", stage)
		stageStatus, err := reconciler.Reconcile(ctx, ext, vars, r.Scheme, req)
		if err != nil {
			log.Info("updating conditions for stage (FAIL)", "stage", stage)
			utils.SetCondGen(ext, stage, stageStatus, extv1alpha1.ReasonError, err.Error())
			if err2 := r.Status().Update(ctx, ext); err2 != nil {
				log.Error(err2, "failed to update status")
			}
			return ctrl.Result{}, fmt.Errorf("reconciler error in stage '%s': %w", stage, err)
		}
		log.V(1).Info("updating conditions for stage", "stage", stage)
		utils.SetCondGen(ext, stage, stageStatus, extv1alpha1.ReasonSuccess, fmt.Sprintf("%s: %s", stage, stageStatus))
	}

	if err := utils.RecomputeReadyAndPatch(ctx, r.Client, req.NamespacedName); err != nil {
		log.Error(err, "failed to recompute ready and patch")
	}

	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
// Adds a watch on Tenants so Tenant changes enqueue the extension Grafana CR(s).
func (r *GrafanaReconciler) SetupWithManager(mgr ctrl.Manager) error {
	mapTenantToExtGrafana := handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
		log := logf.FromContext(ctx).WithName("mapTenantToExtGrafana")

		var extList extv1alpha1.GrafanaList
		if err := r.Client.List(ctx, &extList); err != nil {
			log.Error(err, "failed to list extension Grafana CRs")
			return nil
		}
		reqs := make([]ctrl.Request, 0, len(extList.Items))
		for i := range extList.Items {
			g := &extList.Items[i]
			reqs = append(reqs, ctrl.Request{
				NamespacedName: types.NamespacedName{Namespace: g.Namespace, Name: g.Name},
			})
		}
		return reqs
	})

	ignoreStatus := predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			// ignore status-only updates
			return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration()
		},
	}

	// Target GVK for Tenant
	tenantGVK := schema.GroupVersionKind{
		Group:   "tenantoperator.stakater.com",
		Version: "v1beta3",
		Kind:    "Tenant",
	}

	// Build a prototype object for Watches(); prefer typed if already registered.
	var tenantProto client.Object
	if r.Scheme != nil {
		if obj, err := r.Scheme.New(tenantGVK); err == nil {
			// Typed Tenant is already in the scheme (e.g., via tenant-operator import)
			if co, ok := obj.(client.Object); ok {
				tenantProto = co
			}
		}
	}
	if tenantProto == nil {
		// Fall back to unstructured without re-registering (avoid double-registration)
		tu := &krtunstructured.Unstructured{}
		tu.SetGroupVersionKind(tenantGVK)
		tenantProto = tu
	}

	return ctrl.NewControllerManagedBy(mgr).
		For(&extv1alpha1.Grafana{}, builder.WithPredicates(ignoreStatus)).
		Watches(tenantProto, mapTenantToExtGrafana, builder.WithPredicates(ignoreStatus)).
		Named("grafana").
		Complete(r)
}

func ignoreStatusUpdates() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration()
		},
	}
}

var stageFactories = map[extv1alpha1.OperatorStageName]func(client.Client) reconcilers.OperatorReconciler{
	extv1alpha1.OperatorStageOperatorConfig:  reconcilers_grafana.NewOperatorConfigReconciler,
	extv1alpha1.OperatorStageGrafanaConfig:   reconcilers_grafana.NewGrafanaConfigReconciler,
	extv1alpha1.OperatorStageOrganisations:   reconcilers_grafana.NewOrganisationsReconciler,
	extv1alpha1.OperatorStageSyncDatasources: reconcilers_grafana.NewDatasourcesReconciler,
	extv1alpha1.OperatorStageSyncDashboards:  reconcilers_grafana.NewDashboardsReconciler,
	extv1alpha1.OperatorStageComplete:        reconcilers_grafana.NewCompleteReconciler,
}

func GetReconcilerForStage(stage extv1alpha1.OperatorStageName, client client.Client) reconcilers.OperatorReconciler {
	if factory, ok := stageFactories[stage]; ok {
		return factory(client)
	}
	return nil
}

func GetInstallationStages() []extv1alpha1.OperatorStageName {
	return []extv1alpha1.OperatorStageName{
		extv1alpha1.OperatorStageOperatorConfig,
		//extv1alpha1.OperatorStageGrafanaConfig,
		extv1alpha1.OperatorStageOrganisations,
		extv1alpha1.OperatorStageSyncDatasources,
		extv1alpha1.OperatorStageSyncDashboards,
		extv1alpha1.OperatorStageComplete,
	}
}
