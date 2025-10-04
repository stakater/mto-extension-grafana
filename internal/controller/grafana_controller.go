/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"

	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	reconcilers_grafana "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers/grafana"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	"k8s.io/apimachinery/pkg/runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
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

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the Grafana object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.21.0/pkg/reconcile
func (r *GrafanaReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx).WithName("GrafanaReconciler")
	ctx = logf.IntoContext(ctx, log)

	// Record reconciliation metrics and performance if available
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

	// Record reconciliation metrics if available
	if r.Metrics != nil {
		status := "success"
		if finalErr != nil {
			status = "error"
		}
		// Use zero duration since we already timed it in PerfMonitor
		r.Metrics.RecordReconciliation("GrafanaReconciler", status, 0)
	}

	return result, finalErr
}

//nolint:unparam // Result may vary in future implementations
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

		//log.Info("getting reconciler for stage", "stage", stage)
		reconciler := GetReconcilerForStage(stage, r.Client)

		//rec := fmt.Sprintf("%+v\n", reconciler)
		if reconciler == nil {
			log.Info("no reconciler known for stage", "stage", stage)
			continue
		}

		log.V(1).Info("running stage", "stage", stage)
		//stageStatus, err := reconciler.Reconcile(ctx, ext, vars, r.Scheme)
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

	// All done.
	if err := utils.RecomputeReadyAndPatch(ctx, r.Client, req.NamespacedName); err != nil {
		log.Error(err, "failed to recompute ready and patch")
	}

	//utils.RecomputeReadyInPlace(ext)
	//r.Status().Update(ctx, ext)

	//meta.SetStatusCondition(&ext.Status.Conditions, metav1.Condition{
	//	Type:               "Grafana", // Maybe use Grafana instead to be consistent with other conditions
	//	Reason:             "GrafanaReady",
	//	Message:            "Grafana reconcile completed",
	//	ObservedGeneration: ext.Generation,
	//	Status:             metav1.ConditionTrue,
	//	LastTransitionTime: metav1.Time{Time: time.Now()},
	//})

	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *GrafanaReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&extv1alpha1.Grafana{}, builder.WithPredicates(ignoreStatusUpdates())).
		Named("grafana").
		Complete(r)
}

func ignoreStatusUpdates() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			// Ignore updates to CR status in which case metadata.Generation does not change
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
		extv1alpha1.OperatorStageGrafanaConfig,
		extv1alpha1.OperatorStageOrganisations,
		extv1alpha1.OperatorStageSyncDatasources,
		extv1alpha1.OperatorStageSyncDashboards,
		extv1alpha1.OperatorStageComplete,
	}
}
