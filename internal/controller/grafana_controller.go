package controller

import (
	"context"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	krtunstructured "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"k8s.io/client-go/util/retry"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	logf "sigs.k8s.io/controller-runtime/pkg/log"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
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
	Recorder    record.EventRecorder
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

	start := time.Now()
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
		duration := time.Since(start)
		status := "success"
		if finalErr != nil {
			status = "error"
			r.Metrics.RecordReconciliationError("GrafanaReconciler", "reconcile")
		}
		r.Metrics.RecordReconciliation("GrafanaReconciler", status, duration)
	}

	return result, finalErr
}

//nolint:unparam
func (r *GrafanaReconciler) doReconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := logf.FromContext(ctx).WithName("GrafanaReconciler")
	reconcilers_grafana.ResetApiClientCache()

	ext := &extv1alpha1.Grafana{}
	if err := r.Get(ctx, req.NamespacedName, ext); err != nil {
		errorString := "failed to get current resource, there is no reason to continue"
		log.Error(err, errorString)
		return ctrl.Result{}, err
	}

	vars := &extv1alpha1.OperatorReconcileVars{}
	allTenantErrors := map[string]string{}
	stages := GetInstallationStages()
	for _, stage := range stages {
		log.V(1).Info("setting conditions for stage", "stage", stage)
		utils.SetCondGen(ext, stage, metav1.ConditionUnknown, extv1alpha1.ReasonReconciling, fmt.Sprintf("%s: %s", stage, extv1alpha1.ReasonReconciling))

		reconciler := GetReconcilerForStage(stage, r.Client)
		if reconciler == nil {
			log.Info("no reconciler known for stage", "stage", stage)
			continue
		}

		// Clear TenantErrors so each stage only sees its own errors
		vars.TenantErrors = nil

		log.V(1).Info("running stage", "stage", stage)
		stageStatus, err := reconciler.Reconcile(ctx, ext, vars, r.Scheme, req)

		// Accumulate this stage's errors into the global map
		for k, v := range vars.TenantErrors {
			allTenantErrors[k] = v
		}

		if err != nil {
			log.Info("updating conditions for stage (FAIL)", "stage", stage)
			utils.SetCondGen(ext, stage, stageStatus, extv1alpha1.ReasonError, err.Error())
			vars.TenantErrors = allTenantErrors
			ext.Status.TenantStatus = utils.ComputeTenantStatus(vars)
			ext.Status.ObservedGeneration = ext.GetGeneration()
			utils.RecomputeReadyInPlace(ext)
			_ = r.updateStatusWithRetry(ctx, req.NamespacedName, ext)
			if r.Recorder != nil {
				r.Recorder.Eventf(ext, corev1.EventTypeWarning, "ReconcileFailed", "Stage %s failed: %v", stage, err)
			}
			return ctrl.Result{}, fmt.Errorf("reconciler error in stage '%s': %w", stage, err)
		}
		log.V(1).Info("updating conditions for stage", "stage", stage)
		reason := extv1alpha1.ReasonSuccess
		stageMsg := fmt.Sprintf("%s: %s", stage, stageStatus)
		if len(vars.TenantErrors) > 0 {
			reason = extv1alpha1.ReasonPartialSuccess
			errMsgs := make([]string, 0, len(vars.TenantErrors))
			for key, msg := range vars.TenantErrors {
				errMsgs = append(errMsgs, fmt.Sprintf("%s: %s", key, msg))
			}
			stageMsg = fmt.Sprintf("%s: %s; errors: %s", stage, stageStatus, strings.Join(errMsgs, "; "))
		}
		utils.SetCondGen(ext, stage, stageStatus, reason, stageMsg)
	}
	// Restore all accumulated errors for final status computation and requeue check
	vars.TenantErrors = allTenantErrors

	if r.Recorder != nil {
		r.Recorder.Event(ext, corev1.EventTypeNormal, "ReconcileSuccess", "All stages completed successfully")
	}

	// Update resource metrics
	if r.Metrics != nil {
		r.Metrics.UpdateResourceCounts(
			len(vars.Organisations),
			len(vars.Organisations),
			len(vars.Dashboards),
			len(vars.Datasources),
		)
		r.Metrics.RecordSuccessfulSync()
	}

	// Compute TenantStatus from reconcile vars
	ext.Status.TenantStatus = utils.ComputeTenantStatus(vars)
	ext.Status.ObservedGeneration = ext.GetGeneration()

	// Compute Ready in-place before the single status update
	utils.RecomputeReadyInPlace(ext)

	// Bug 15 fix: use retry-on-conflict for the final status update.
	// The CR's resourceVersion may have changed since we fetched it (due to
	// OperatorConfig spec updates or external annotation patches).
	if err := r.updateStatusWithRetry(ctx, req.NamespacedName, ext); err != nil {
		log.Error(err, "failed to update status with stage conditions")
		return ctrl.Result{}, err
	}

	// Requeue if any tenants had errors, so they get retried
	if len(vars.TenantErrors) > 0 {
		log.Info("requeuing due to tenant errors", "count", len(vars.TenantErrors))
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

// updateStatusWithRetry re-fetches the latest CR, copies the desired status
// conditions onto it, and updates /status with retry on conflict. This avoids
// failures when the CR's resourceVersion changes during the reconcile cycle
// (e.g., OperatorConfig spec defaults, external annotation patches).
func (r *GrafanaReconciler) updateStatusWithRetry(ctx context.Context, key types.NamespacedName, desired *extv1alpha1.Grafana) error {
	log := logf.FromContext(ctx).WithName("updateStatusWithRetry")
	return retry.RetryOnConflict(retry.DefaultRetry, func() error {
		latest := &extv1alpha1.Grafana{}
		if err := r.Get(ctx, key, latest); err != nil {
			return err
		}
		// Apply our desired status onto the fresh copy
		latest.Status.Conditions = desired.Status.Conditions
		latest.Status.TenantStatus = desired.Status.TenantStatus
		latest.Status.ObservedGeneration = desired.Status.ObservedGeneration
		latest.Status.Phase = desired.Status.Phase
		if err := r.Status().Update(ctx, latest); err != nil {
			log.V(1).Info("status update conflict, retrying", "error", err)
			return err
		}
		return nil
	})
}

// SetupWithManager sets up the controller with the Manager.
// Adds a watch on Tenants so Tenant changes enqueue the extension Grafana CR(s).
func (r *GrafanaReconciler) SetupWithManager(mgr ctrl.Manager) error {
	mapTenantToExtGrafana := handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
		log := logf.FromContext(ctx).WithName("mapTenantToExtGrafana")

		var extList extv1alpha1.GrafanaList
		if err := r.List(ctx, &extList); err != nil {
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

	// Ignore status-only updates on Grafana CR
	ignoreStatus := predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration()
		},
	}

	grafanaNs := ""
	{
		var list extv1alpha1.GrafanaList
		if err := r.List(context.Background(), &list); err == nil && len(list.Items) > 0 {
			grafanaNs = list.Items[0].Spec.Server.Namespace
		}
	}
	nsFilter := predicate.NewPredicateFuncs(func(o client.Object) bool {
		return grafanaNs == "" || o.GetNamespace() == grafanaNs
	})

	// Target GVK for Tenant (unchanged)
	tenantGVK := schema.GroupVersionKind{
		Group:   "tenantoperator.stakater.com",
		Version: "v1beta3",
		Kind:    "Tenant",
	}

	var tenantProto client.Object
	if r.Scheme != nil {
		if obj, err := r.Scheme.New(tenantGVK); err == nil {
			if co, ok := obj.(client.Object); ok {
				tenantProto = co
			}
		}
	}
	if tenantProto == nil {
		tu := &krtunstructured.Unstructured{}
		tu.SetGroupVersionKind(tenantGVK)
		tenantProto = tu
	}

	// index Grafana by spec.server.namespace to map DS.namespace -> matching Grafana CR(s)
	if err := mgr.GetFieldIndexer().IndexField(context.Background(),
		&extv1alpha1.Grafana{}, "spec.serverNamespace",
		func(obj client.Object) []string {
			g := obj.(*extv1alpha1.Grafana)
			if g.Spec.Server.Namespace == "" {
				return nil
			}
			return []string{g.Spec.Server.Namespace}
		},
	); err != nil {
		return err
	}

	// map GrafanaDatasource -> Grafana CR(s) whose spec.server.namespace == DS namespace
	mapDsToExtByServerNs := handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
		ds, ok := obj.(*grafanav1beta1.GrafanaDatasource)
		if !ok {
			return nil
		}
		var gl extv1alpha1.GrafanaList
		if err := r.List(ctx, &gl, client.MatchingFields{
			"spec.serverNamespace": ds.GetNamespace(),
		}); err != nil {
			return nil
		}
		reqs := make([]ctrl.Request, 0, len(gl.Items))
		for i := range gl.Items {
			reqs = append(reqs, ctrl.Request{
				NamespacedName: types.NamespacedName{
					Namespace: gl.Items[i].Namespace,
					Name:      gl.Items[i].Name,
				},
			})
		}
		return reqs
	})

	// predicate that fires when a GrafanaDatasource becomes synchronized
	// OR when an already-synchronized datasource's spec changes (generation bump).
	hasSyncTrue := func(conds []metav1.Condition) bool {
		for _, c := range conds {
			if c.Type == "DatasourceSynchronized" && c.Status == metav1.ConditionTrue {
				return true
			}
		}
		return false
	}
	dsSyncPredicate := predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool {
			ds, ok := e.Object.(*grafanav1beta1.GrafanaDatasource)
			return ok && hasSyncTrue(ds.Status.Conditions)
		},
		UpdateFunc: func(e event.UpdateEvent) bool {
			oldDS, ok1 := e.ObjectOld.(*grafanav1beta1.GrafanaDatasource)
			newDS, ok2 := e.ObjectNew.(*grafanav1beta1.GrafanaDatasource)
			if !ok1 || !ok2 {
				return false
			}
			// Initial sync: DatasourceSynchronized flipped to True
			if !hasSyncTrue(oldDS.Status.Conditions) && hasSyncTrue(newDS.Status.Conditions) {
				return true
			}
			// Spec update on an already-synchronized datasource
			return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() && hasSyncTrue(newDS.Status.Conditions)
		},
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}

	dsPred := predicate.Funcs{
		CreateFunc: func(e event.CreateEvent) bool { return true },
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration()
		},
		DeleteFunc: func(e event.DeleteEvent) bool { return true }, // optional
	}

	// Map SSO secret changes to the Grafana CRs that reference them
	mapSecretToExtGrafana := handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {
		secret := obj.(*corev1.Secret)
		var extList extv1alpha1.GrafanaList
		if err := r.List(ctx, &extList); err != nil {
			return nil
		}
		var reqs []ctrl.Request
		for i := range extList.Items {
			g := &extList.Items[i]
			if g.Spec.Sso.SecretRef.Name == secret.Name &&
				g.Namespace == secret.Namespace {
				reqs = append(reqs, ctrl.Request{
					NamespacedName: types.NamespacedName{Namespace: g.Namespace, Name: g.Name},
				})
			}
		}
		return reqs
	})

	return ctrl.NewControllerManagedBy(mgr).
		For(&extv1alpha1.Grafana{}, builder.WithPredicates(ignoreStatus)).
		Watches(tenantProto, mapTenantToExtGrafana, builder.WithPredicates(ignoreStatus)).
		// fire reconcile when a GrafanaDatasource becomes Synchronized=True in the server namespace of a Grafana CR
		Watches(&grafanav1beta1.GrafanaDatasource{}, mapDsToExtByServerNs, builder.WithPredicates(dsSyncPredicate)).
		Watches(&grafanav1beta1.GrafanaDashboard{}, handler.EnqueueRequestsFromMapFunc(func(ctx context.Context, obj client.Object) []ctrl.Request {

			var list extv1alpha1.GrafanaList
			if err := r.Client.List(ctx, &list); err != nil {
				return nil
			}
			reqs := make([]ctrl.Request, 0, len(list.Items))
			for i := range list.Items {
				reqs = append(reqs, ctrl.Request{
					NamespacedName: types.NamespacedName{
						Namespace: list.Items[i].Namespace,
						Name:      list.Items[i].Name,
					},
				})
			}
			return reqs
		}), builder.WithPredicates(dsPred, nsFilter)).
		// fire reconcile when an SSO secret referenced by a Grafana CR changes
		Watches(&corev1.Secret{}, mapSecretToExtGrafana).
		Named("grafana").
		Complete(r)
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
		extv1alpha1.OperatorStageOrganisations,
		extv1alpha1.OperatorStageGrafanaConfig,
		extv1alpha1.OperatorStageSyncDatasources,
		extv1alpha1.OperatorStageSyncDashboards,
		extv1alpha1.OperatorStageComplete,
	}
}
