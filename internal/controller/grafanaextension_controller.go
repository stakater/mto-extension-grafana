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

	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	//"github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"

	// internal utils

	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/reconcilers"
	extreconciler "github.com/stakater-ab/mto-extension-grafana/internal/reconcilers/grafanaextension"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// GrafanaExtensionReconciler reconciles a GrafanaExtension object
type GrafanaExtensionReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanas,verbs=get;list;watch;create;update;patch
// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanas/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=telemetry.mto.stakater.com,resources=grafanaextensions,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=telemetry.mto.stakater.com,resources=grafanaextensions/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=telemetry.mto.stakater.com,resources=grafanaextensions/finalizers,verbs=update
// +kubebuilder:rbac:groups=tenantoperator.stakater.com,resources=tenants,verbs=get;list;watch
// +kubebuilder:rbac:groups=tenantoperator.stakater.com,resources=tenants/status,verbs=get;list
// +kubebuilder:rbac:groups=user.openshift.io,resources=groups,verbs=get;list
// +kubebuilder:rbac:groups="",resources=events,verbs=get;list;watch;create;patch
// +kubebuilder:rbac:groups="",resources=configmaps;secrets;serviceaccounts;services;persistentvolumeclaims,verbs=get;list;watch;create;update;patch;delete

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the GrafanaExtension object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.21.0/pkg/reconcile
func (r *GrafanaExtensionReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx).WithName("GrafanaExtensionReconciler")
	ctx = logf.IntoContext(ctx, log)

	ext := &extv1alpha1.GrafanaExtension{}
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
	stages := getInstallationStages()
	for _, stage := range stages {
		log.V(1).Info("setting conditions for stage", "stage", stage)
		utils.SetCondGen(ext, stage, metav1.ConditionUnknown, extv1alpha1.ReasonReconciling, fmt.Sprintf("%s: %s", stage, extv1alpha1.ReasonReconciling))

		//log.Info("getting reconciler for stage", "stage", stage)
		reconciler := r.getReconcilerForStage(stage)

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
	//	Type:               "GrafanaExtension", // Maybe use Grafana instead to be consistent with other conditions
	//	Reason:             "GrafanaReady",
	//	Message:            "Grafana reconcile completed",
	//	ObservedGeneration: ext.Generation,
	//	Status:             metav1.ConditionTrue,
	//	LastTransitionTime: metav1.Time{Time: time.Now()},
	//})

	return ctrl.Result{}, nil
}

// SetupWithManager sets up the controller with the Manager.
func (r *GrafanaExtensionReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&extv1alpha1.GrafanaExtension{}, builder.WithPredicates(ignoreStatusUpdates())).
		Named("grafanaextension").
		Complete(r)
}

func getInstallationStages() []extv1alpha1.OperatorStageName {
	return []extv1alpha1.OperatorStageName{
		extv1alpha1.OperatorStageOperatorConfig,
		extv1alpha1.OperatorStageGrafanaConfig,
		extv1alpha1.OperatorStageOrganisations,
		extv1alpha1.OperatorStageSyncDatasources,
		extv1alpha1.OperatorStageSyncDashboards,
		extv1alpha1.OperatorStageComplete,
	}
}

func (r *GrafanaExtensionReconciler) getReconcilerForStage(stage extv1alpha1.OperatorStageName) reconcilers.OperatorReconciler {
	switch stage {
	case extv1alpha1.OperatorStageOperatorConfig:
		return extreconciler.NewOperatorConfigReconciler(r.Client)
	case extv1alpha1.OperatorStageGrafanaConfig:
		return extreconciler.NewGrafanaConfigReconciler(r.Client)
	case extv1alpha1.OperatorStageOrganisations:
		return extreconciler.NewOrganisationsReconciler(r.Client)
	case extv1alpha1.OperatorStageSyncDatasources:
		return extreconciler.NewDatasourcesReconciler(r.Client)
	case extv1alpha1.OperatorStageSyncDashboards:
		return extreconciler.NewDashboardsReconciler(r.Client)
	case extv1alpha1.OperatorStageComplete:
		return extreconciler.NewCompleteReconciler(r.Client)
	default:
		return nil
	}
}
