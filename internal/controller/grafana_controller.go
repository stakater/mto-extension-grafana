package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	krtunstructured "k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/record"
	"k8s.io/client-go/util/retry"
	"k8s.io/client-go/util/workqueue"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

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
	APIReader   client.Reader
	// OperatorNamespace is where the tenant reader ServiceAccounts live.
	OperatorNamespace string

	// burstMu guards burstState. burstState tracks, per Grafana CR, the last
	// timestamp at which a "user-predicting" event was observed (spec change
	// or tenant set change). Used to switch the requeue cadence to burst mode
	// for AggregatedViewsBurstWindow after the event so a brand-new SSO login
	// is caught within seconds instead of waiting for the baseline interval.
	burstMu    sync.Mutex
	burstState map[types.NamespacedName]burstState

	// stageMu guards stageReconcilers. Stage reconcilers are memoized across
	// reconcile cycles because they carry in-memory state — most importantly
	// the dashboard / datasource hash caches — that must persist for the
	// cache to do its job. Rebuilding them per reconcile (the previous
	// behavior of GetReconcilerForStage) silently disables hash-skipping and
	// causes every push to be re-issued, which bumps Grafana's dashboard
	// version every cycle and forces user browsers to reload.
	stageMu          sync.Mutex
	stageReconcilers map[extv1alpha1.OperatorStageName]reconcilers.OperatorReconciler
}

// burstState holds the per-CR signals needed to decide whether a reconcile
// should kick off a burst window. Only meaningful when AggregatedViews is on.
type burstState struct {
	lastBurstAt     time.Time
	lastGeneration  int64
	lastTenantCount int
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
// +kubebuilder:rbac:groups=grafana.integreatly.org,resources=grafanafolders,verbs=get;list;watch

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
		if apierrors.IsNotFound(err) {
			// CR was deleted — drop any in-memory burst-window state for it so
			// the map doesn't grow over the operator's lifetime. Returning
			// nil here also stops the existing "treat NotFound as error"
			// behavior we used to have on this path.
			r.forgetBurstState(req.NamespacedName)
			return ctrl.Result{}, nil
		}
		errorString := "failed to get current resource, there is no reason to continue"
		log.Error(err, errorString)
		return ctrl.Result{}, err
	}

	// Instance-ownership guard: refuse to reconcile when another Grafana CR
	// already targets the same Grafana instance. The instance's orgs,
	// datasources, and dashboards are discovered globally and carry no per-CR
	// ownership, so two CRs on one instance would delete each other's
	// aggregated-view orgs and mirrors forever. Exactly one CR (deterministically
	// chosen) owns the instance; the rest block here — no destructive work — with
	// a clear condition + event. Re-evaluated every requeue so ownership passes to
	// the next CR if the owner is removed.
	if result, blocked, err := r.enforceInstanceOwnership(ctx, req, ext); blocked || err != nil {
		return result, err
	}

	vars := &extv1alpha1.OperatorReconcileVars{}
	allTenantErrors := map[string]string{}
	stages := GetInstallationStages()
	for i, stage := range stages {
		log.V(1).Info("setting conditions for stage", "stage", stage)
		utils.SetCondGen(ext, stage, metav1.ConditionUnknown, extv1alpha1.ReasonReconciling, fmt.Sprintf("%s: %s", stage, extv1alpha1.ReasonReconciling))

		reconciler := r.reconcilerForStage(stage, reconcilers.ReconcilerDeps{
			Client:            r.Client,
			APIReader:         r.APIReader,
			Recorder:          r.Recorder,
			OperatorNamespace: r.OperatorNamespace,
		})
		if reconciler == nil {
			log.Info("no reconciler known for stage", "stage", stage)
			continue
		}

		// Clear TenantErrors so each stage only sees its own errors
		vars.TenantErrors = nil

		log.V(1).Info("running stage", "stage", stage)
		stageStatus, err := reconciler.Reconcile(ctx, ext, vars, r.Scheme, req)

		mergeTenantErrors(allTenantErrors, stage, vars.TenantErrors)

		if err != nil {
			log.Info("updating conditions for stage (FAIL)", "stage", stage)
			utils.SetCondGen(ext, stage, stageStatus, extv1alpha1.ReasonError, failedStageMessage(err))
			// Later stages will not run; leaving their conditions at the previous
			// pass's value makes them read healthy while doing nothing.
			for _, later := range stages[i+1:] {
				utils.SetCondGen(ext, later, metav1.ConditionUnknown, extv1alpha1.ReasonReconciling,
					fmt.Sprintf("%s: not evaluated, stage %s failed first", later, stage))
			}
			vars.TenantErrors = allTenantErrors
			ext.Status.TenantStatus = utils.ComputeTenantStatus(vars)
			setTenantReaderWarnings(ext, vars)
			ext.Status.ObservedGeneration = ext.GetGeneration()
			utils.RecomputeReadyInPlace(ext)
			if statusErr := r.updateStatusWithRetry(ctx, req.NamespacedName, ext); statusErr != nil {
				log.Error(statusErr, "failed to persist failure status; will be retried on next reconcile", "stage", stage)
			}
			if r.Recorder != nil {
				r.Recorder.Eventf(ext, corev1.EventTypeWarning, "ReconcileFailed", "Stage %s failed: %v", stage, err)
			}
			return ctrl.Result{}, fmt.Errorf("reconciler error in stage '%s': %w", stage, err)
		}
		log.V(1).Info("updating conditions for stage", "stage", stage)
		reason := extv1alpha1.ReasonSuccess
		if len(vars.TenantErrors) > 0 {
			reason = extv1alpha1.ReasonPartialSuccess
		}
		utils.SetCondGen(ext, stage, stageStatus, reason, stageMessage(stage, stageStatus, vars.TenantErrors))
	}
	// Restore all accumulated errors for final status computation and requeue check
	vars.TenantErrors = allTenantErrors

	if r.Recorder != nil {
		if len(vars.TenantErrors) > 0 {
			r.Recorder.Event(ext, corev1.EventTypeWarning, "ReconcilePartialSuccess",
				fmt.Sprintf("All stages completed with %d tenant error(s)", len(vars.TenantErrors)))
		} else {
			r.Recorder.Event(ext, corev1.EventTypeNormal, "ReconcileSuccess", "All stages completed successfully")
		}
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
	setTenantReaderWarnings(ext, vars)
	ext.Status.ObservedGeneration = ext.GetGeneration()

	// Compute Ready in-place before the single status update
	utils.RecomputeReadyInPlace(ext)

	// Use retry-on-conflict for the final status update.
	// The CR's resourceVersion may have changed since we fetched it (due to
	// OperatorConfig spec updates or external annotation patches).
	if err := r.updateStatusWithRetry(ctx, req.NamespacedName, ext); err != nil {
		log.Error(err, "failed to update status with stage conditions")
		return ctrl.Result{}, err
	}

	resync := ext.Spec.GetResyncInterval()
	if ext.Spec.ResyncInterval != nil && ext.Spec.ResyncInterval.Duration < extv1alpha1.MinResyncInterval {
		log.Info("resyncInterval too low, clamped to minimum", "requested", ext.Spec.ResyncInterval.Duration, "minimum", extv1alpha1.MinResyncInterval)
	}
	// Requeue if any tenants had errors, so they get retried
	if len(vars.TenantErrors) > 0 {
		log.Info("requeuing due to tenant errors", "count", len(vars.TenantErrors), "after", resync)
	}

	// When AggregatedViews is enabled, briefly switch to a tighter requeue
	// cadence after events that predict new SSO logins (spec change, tenant
	// add/remove). Outside the burst window the baseline (resync) is used.
	resync = r.applyBurstWindow(req.NamespacedName, ext, vars, resync)

	// Periodic requeue ensures orphan cleanup runs even when delete events
	// for GrafanaDatasource/GrafanaDashboard CRs are missed by the informer.
	return ctrl.Result{RequeueAfter: resync}, nil
}

// enforceInstanceOwnership blocks this CR when another Grafana CR owns its
// target instance. blocked=true means the caller must stop reconciling. On a
// block it persists a Ready=False/Blocked condition, sets Phase=Blocked, and
// emits a Warning event. A List error is returned (fail closed) so we never run
// destructive work without knowing whether a sibling CR owns the instance.
func (r *GrafanaReconciler) enforceInstanceOwnership(ctx context.Context, req ctrl.Request, ext *extv1alpha1.Grafana) (result ctrl.Result, blocked bool, err error) {
	log := logf.FromContext(ctx).WithName("instanceOwnership")

	// List from the API server directly (APIReader), not the informer cache: on a
	// newly-created duplicate's very first reconcile the cache may not yet show the
	// established sibling, which would let the newcomer wrongly self-elect and run
	// concurrently with the real owner — the exact dual-writer window the guard
	// exists to close. An authoritative read removes that race. (Ownership itself
	// is stable: it goes to the oldest CR, so a younger newcomer always loses once
	// it can see the incumbent — see designatedInstanceOwner.)
	reader := client.Reader(r.Client)
	if r.APIReader != nil {
		reader = r.APIReader
	}
	var all extv1alpha1.GrafanaList
	if err := reader.List(ctx, &all); err != nil {
		log.Error(err, "failed to list Grafana CRs for instance-ownership guard")
		return ctrl.Result{}, false, fmt.Errorf("listing Grafana CRs for ownership guard: %w", err)
	}
	owner, isOwner := designatedInstanceOwner(ext, all.Items)
	if isOwner {
		return ctrl.Result{}, false, nil
	}

	msg := fmt.Sprintf(
		"blocked: Grafana CR %q already manages instance %q; only one Grafana CR may target an instance (two would delete each other's aggregated-view orgs and mirrors)",
		owner, instanceServerKey(ext))
	log.Info("duplicate Grafana CR for instance; blocking", "owner", owner, "instance", instanceServerKey(ext))

	ext.Status.Phase = string(extv1alpha1.GrafanaPhaseBlocked)
	ext.Status.ObservedGeneration = ext.GetGeneration()
	utils.SetCondGen(ext, extv1alpha1.OperatorStageReady, metav1.ConditionFalse, extv1alpha1.ReasonBlocked, msg)
	if statusErr := r.updateStatusWithRetry(ctx, req.NamespacedName, ext); statusErr != nil {
		log.Error(statusErr, "failed to persist blocked status; will retry next reconcile")
	}
	if r.Recorder != nil {
		r.Recorder.Eventf(ext, corev1.EventTypeWarning, "DuplicateInstanceTarget", "%s", msg)
	}
	// Requeue so ownership transfers to this CR if the current owner is removed.
	return ctrl.Result{RequeueAfter: ext.Spec.GetResyncInterval()}, true, nil
}

// maxStageMessageLength keeps a condition message far below the CRD limit of
// 32768 characters: above it, the API server refuses the whole status update.
// maxTenantErrorLength keeps one tenant's error from filling the message.
const (
	maxStageMessageLength = 4096
	maxTenantErrorLength  = 1024
)

// stageMessage builds a stage condition message. The tenant errors are sorted,
// so the message does not change between reconciles while the errors stay the
// same, and cut at maxStageMessageLength. The operator log has every error;
// status.tenantStatus has only the errors of tenant orgs.
func stageMessage(stage extv1alpha1.OperatorStageName, status metav1.ConditionStatus, tenantErrors map[string]string) string {
	msg := fmt.Sprintf("%s: %s", stage, status)
	if len(tenantErrors) == 0 {
		return msg
	}
	keys := slices.Sorted(maps.Keys(tenantErrors))
	var b strings.Builder
	b.WriteString(msg + "; errors: ")
	for i, key := range keys {
		entry := utils.TruncateMessage(fmt.Sprintf("%s: %s", key, tenantErrors[key]), maxTenantErrorLength)
		if i > 0 {
			entry = "; " + entry
		}
		more := fmt.Sprintf("; and %d more (the operator log has every error)", len(keys)-i)
		if b.Len()+len(entry)+len(more) > maxStageMessageLength {
			b.WriteString(more)
			break
		}
		b.WriteString(entry)
	}
	return b.String()
}

// failedStageMessage is the condition message of a stage that returned an
// error. A joined error of many tenants can be long, and above the CRD limit
// the API server refuses the whole status update.
func failedStageMessage(err error) string {
	return utils.TruncateMessage(err.Error(), maxStageMessageLength)
}

// maxTenantReaderWarnings bounds status.tenantReaderWarnings; each entry is
// cut at maxTenantErrorLength. The operator log has every warning.
const maxTenantReaderWarnings = 50

// setTenantReaderWarnings copies this reconcile's data source warnings into the
// status, sorted, without duplicates and bounded, so the list is stable
// between reconciles and is a valid set. When SyncDatasources did not check
// the data sources (an earlier stage failed), the last list stays: no check is
// not the same as no warning.
func setTenantReaderWarnings(ext *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) {
	if !vars.TenantReaderWarningsChecked {
		return
	}
	if len(vars.TenantReaderWarnings) == 0 {
		ext.Status.TenantReaderWarnings = nil
		return
	}
	warnings := make([]string, 0, len(vars.TenantReaderWarnings))
	for _, warning := range vars.TenantReaderWarnings {
		warnings = append(warnings, utils.TruncateMessage(warning, maxTenantErrorLength))
	}
	// Cut entries can become equal, so sort and compact after the cut.
	slices.Sort(warnings)
	warnings = slices.Compact(warnings)
	if more := len(warnings) - maxTenantReaderWarnings; more > 0 {
		warnings = append(warnings[:maxTenantReaderWarnings],
			fmt.Sprintf("... and %d more warnings; the operator log has every warning", more))
	}
	ext.Status.TenantReaderWarnings = warnings
}

// mergeTenantErrors adds one stage's tenant errors to all, with the stage name
// in front. A tenant can fail in several stages; keeping every cause matters
// because a later stage's error must not hide an earlier one (for example
// TenantReaders: forbidden, then SyncDatasources: upsert failed).
func mergeTenantErrors(all map[string]string, stage extv1alpha1.OperatorStageName, stageErrs map[string]string) {
	for tenant, msg := range stageErrs {
		entry := fmt.Sprintf("%s: %s", stage, msg)
		if prev, ok := all[tenant]; ok {
			entry = prev + "; " + entry
		}
		all[tenant] = entry
	}
}

// forgetBurstState removes any tracked burst state for a deleted CR. Called
// from the NotFound path of Reconcile so the in-memory map doesn't accumulate
// stale keys over the operator's lifetime.
func (r *GrafanaReconciler) forgetBurstState(key types.NamespacedName) {
	r.burstMu.Lock()
	defer r.burstMu.Unlock()
	delete(r.burstState, key)
}

// reconcilerForStage returns the memoized stage reconciler, building it
// once and reusing it across reconcile cycles so per-reconciler in-memory
// state (notably the dashboard/datasource hash caches) survives. The free
// GetReconcilerForStage helper remains for unit tests that need a fresh
// instance per call.
func (r *GrafanaReconciler) reconcilerForStage(stage extv1alpha1.OperatorStageName, deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	r.stageMu.Lock()
	defer r.stageMu.Unlock()
	if r.stageReconcilers == nil {
		r.stageReconcilers = map[extv1alpha1.OperatorStageName]reconcilers.OperatorReconciler{}
	}
	if rc, ok := r.stageReconcilers[stage]; ok {
		return rc
	}
	rc := GetReconcilerForStage(stage, deps)
	if rc != nil {
		r.stageReconcilers[stage] = rc
	}
	return rc
}

// applyBurstWindow returns the requeue interval to use, applying a tighter
// "burst" cadence when AggregatedViews is enabled and a user-predicting
// event was just observed. Stateful across reconciles via r.burstState so
// the window closes after AggregatedViewsBurstWindow of quiet.
func (r *GrafanaReconciler) applyBurstWindow(
	key types.NamespacedName,
	ext *extv1alpha1.Grafana,
	vars *extv1alpha1.OperatorReconcileVars,
	baseline time.Duration,
) time.Duration {
	if ext.Spec.AggregatedViews == nil || !ext.Spec.AggregatedViews.Enabled {
		return baseline
	}

	activeTenantCount := 0
	for _, org := range vars.Organisations {
		if org != nil && org.Status == extv1alpha1.TenantOrgStatusActive {
			activeTenantCount++
		}
	}

	r.burstMu.Lock()
	defer r.burstMu.Unlock()
	if r.burstState == nil {
		r.burstState = map[types.NamespacedName]burstState{}
	}
	state := r.burstState[key]

	// Open / refresh the burst window when the CR's generation changed
	// (spec edit) or the active tenant set changed.
	if state.lastGeneration != ext.Generation || state.lastTenantCount != activeTenantCount {
		state.lastBurstAt = time.Now()
		state.lastGeneration = ext.Generation
		state.lastTenantCount = activeTenantCount
	}
	r.burstState[key] = state

	if time.Since(state.lastBurstAt) < extv1alpha1.AggregatedViewsBurstWindow &&
		extv1alpha1.AggregatedViewsBurstInterval < baseline {
		return extv1alpha1.AggregatedViewsBurstInterval
	}
	return baseline
}

// aggregateViewAnnotationsChanged reports whether either aggregate-view
// annotation's VALUE differs between two versions of an object. Comparing values
// rather than presence means a rewrite to the same value is correctly treated as
// no change.
func aggregateViewAnnotationsChanged(oldObj, newObj client.Object) bool {
	if oldObj == nil || newObj == nil {
		return false
	}
	oldAnn, newAnn := oldObj.GetAnnotations(), newObj.GetAnnotations()
	for _, key := range []string{
		reconcilers_grafana.AggregateViewAnnotationKey,
		reconcilers_grafana.AggregateViewFolderAnnotationKey,
	} {
		if oldAnn[key] != newAnn[key] {
			return true
		}
	}
	return false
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
		latest.Status.ManagedFolderUIDs = desired.Status.ManagedFolderUIDs
		latest.Status.AggregatedViews = desired.Status.AggregatedViews
		latest.Status.StrayMirrorTenantOrgs = desired.Status.StrayMirrorTenantOrgs
		latest.Status.GitOpsViewDashboards = desired.Status.GitOpsViewDashboards
		latest.Status.TenantReaderWarnings = desired.Status.TenantReaderWarnings
		if err := r.Status().Update(ctx, latest); err != nil {
			log.V(1).Info("status update conflict, retrying", "error", err)
			return err
		}
		return nil
	})
}

// mapResourceToExtGrafana maps any watched resource event to all Grafana
// extension CRs so that each CR's reconciler can decide relevance internally.
// This avoids namespace-mismatch issues when the watched resource (e.g.
// GrafanaDatasource, GrafanaDashboard) lives in a different namespace than the
// extension CR.
func (r *GrafanaReconciler) mapResourceToExtGrafana(ctx context.Context, obj client.Object) []ctrl.Request {
	log := logf.FromContext(ctx).WithName("mapResourceToExtGrafana")
	var gl extv1alpha1.GrafanaList
	if err := r.List(ctx, &gl); err != nil {
		log.Error(err, "failed to list Grafana extension CRs",
			"resourceName", obj.GetName(),
			"resourceNamespace", obj.GetNamespace())
		return nil
	}
	if len(gl.Items) == 0 {
		log.Info("no Grafana extension CRs found",
			"resourceName", obj.GetName(),
			"resourceNamespace", obj.GetNamespace())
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
	log.V(1).Info("enqueuing Grafana extension CRs",
		"resourceName", obj.GetName(),
		"resourceNamespace", obj.GetNamespace(),
		"matchedCRs", len(reqs))
	return reqs
}

// mapSecretToExtGrafana maps SSO secret changes to the Grafana CRs that
// reference them via Spec.Sso.SecretRef.Name. Only returns requests for CRs
// whose SecretRef name matches the changed secret and that live in the same
// namespace.
func (r *GrafanaReconciler) mapSecretToExtGrafana(ctx context.Context, obj client.Object) []ctrl.Request {
	log := logf.FromContext(ctx).WithName("mapSecretToExtGrafana")
	secret, ok := obj.(*corev1.Secret)
	if !ok {
		log.Error(fmt.Errorf("expected *corev1.Secret, got %T", obj), "unexpected object type")
		return nil
	}
	var extList extv1alpha1.GrafanaList
	if err := r.List(ctx, &extList); err != nil {
		log.Error(err, "failed to list Grafana extension CRs",
			"secretName", secret.Name,
			"secretNamespace", secret.Namespace)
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
	log.V(1).Info("enqueuing Grafana extension CRs for secret change",
		"secretName", secret.Name,
		"secretNamespace", secret.Namespace,
		"matchedCRs", len(reqs))
	return reqs
}

// secretPredicate filters Secret events for the SSO secret watcher.
// GenericEvents are suppressed because they originate from external event
// sources, not from Kubernetes API watches.
var secretPredicate = predicate.Funcs{
	CreateFunc:  func(event.CreateEvent) bool { return true },
	UpdateFunc:  func(event.UpdateEvent) bool { return true },
	DeleteFunc:  func(event.DeleteEvent) bool { return true },
	GenericFunc: func(event.GenericEvent) bool { return false },
}

// readerServiceAccountPredicate passes the creation and deletion of a tenant
// reader ServiceAccount in the operator namespace. Updates do not change the
// token, and other controllers update ServiceAccounts often (OpenShift adds
// pull secrets).
func readerServiceAccountPredicate(namespace string) predicate.Funcs {
	isReader := func(obj client.Object) bool {
		return obj.GetNamespace() == namespace && strings.HasPrefix(obj.GetName(), reconcilers_grafana.TenantReaderServiceAccountPrefix)
	}
	return predicate.Funcs{
		CreateFunc:  func(e event.CreateEvent) bool { return isReader(e.Object) },
		UpdateFunc:  func(event.UpdateEvent) bool { return false },
		DeleteFunc:  func(e event.DeleteEvent) bool { return isReader(e.Object) },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}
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
			if e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration() {
				return true
			}
			// Annotations do NOT bump metadata.generation, so opting a dashboard
			// into (or out of) aggregate views is invisible to the generation
			// check above and would only be noticed at the next resync.
			//
			// Deliberately narrower than predicate.AnnotationChangedPredicate: only
			// the values of THIS feature's own annotations are compared. ArgoCD
			// rewrites tracking and last-applied annotations on every sync, and a
			// blanket annotation predicate would enqueue on all of that churn.
			return aggregateViewAnnotationsChanged(e.ObjectOld, e.ObjectNew)
		},
		DeleteFunc: func(e event.DeleteEvent) bool { return true }, // optional
	}

	// folderPred fires on spec changes (generation bump) and deletes so that
	// orphan folder cleanup can remove tenant-org folders when a GrafanaFolder
	// CR is deleted.
	folderPred := predicate.Funcs{
		CreateFunc: func(event.CreateEvent) bool { return false },
		UpdateFunc: func(e event.UpdateEvent) bool {
			return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration()
		},
		DeleteFunc:  func(event.DeleteEvent) bool { return true },
		GenericFunc: func(event.GenericEvent) bool { return false },
	}

	b := ctrl.NewControllerManagedBy(mgr).
		For(&extv1alpha1.Grafana{}, builder.WithPredicates(ignoreStatus)).
		Watches(tenantProto, mapTenantToExtGrafana, builder.WithPredicates(ignoreStatus)).
		// fire reconcile when a GrafanaDatasource is synchronized, updated, or deleted
		Watches(&grafanav1beta1.GrafanaDatasource{}, handler.EnqueueRequestsFromMapFunc(r.mapResourceToExtGrafana), builder.WithPredicates(dsSyncPredicate)).
		// fire reconcile when a GrafanaDashboard is created, updated, or deleted
		Watches(&grafanav1beta1.GrafanaDashboard{}, handler.EnqueueRequestsFromMapFunc(r.mapResourceToExtGrafana), builder.WithPredicates(dsPred)).
		// fire reconcile when a GrafanaFolder spec changes (e.g. title rename) or is deleted (orphan cleanup)
		Watches(&grafanav1beta1.GrafanaFolder{}, handler.EnqueueRequestsFromMapFunc(r.mapResourceToExtGrafana), builder.WithPredicates(folderPred)).
		// fire reconcile when an SSO secret referenced by a Grafana CR changes
		Watches(&corev1.Secret{}, handler.EnqueueRequestsFromMapFunc(r.mapSecretToExtGrafana), builder.WithPredicates(secretPredicate))
	if r.OperatorNamespace != "" {
		// Reconcile at once when the tenant-readers chart creates or deletes a
		// reader ServiceAccount, so its tenant gets or loses its token now, not
		// at the next resync. The manager caches ServiceAccounts of this
		// namespace only (cmd/main.go).
		b = b.Watches(&corev1.ServiceAccount{}, mapTenantToExtGrafana,
			builder.WithPredicates(readerServiceAccountPredicate(r.OperatorNamespace)))
	}
	return b.
		// Pin single-flight reconciles. The stage reconcilers are memoized
		// singletons carrying UNSYNCHRONIZED in-memory state (dashHashCache,
		// absentOrgSince) plus a package-global API client (cachedApiClient) reset
		// per cycle and reassigned on each stage. Concurrent reconciles would race
		// those maps (panic: concurrent map read/write) and route mirror writes /
		// org deletes to the wrong Grafana instance. The whole engine assumes
		// one-reconcile-at-a-time; make that explicit rather than leaning on the
		// controller-runtime default. Raising this requires making that state
		// concurrency-safe first.
		WithOptions(controller.Options{
			MaxConcurrentReconciles: 1,
			// Cap the error-retry backoff at 30s (default max is 1000s). This
			// operator's reconcile errors are transient Grafana-API failures —
			// most commonly while the managed Grafana restarts after an SSO
			// change — and each outage lasts long enough for the default
			// exponential backoff to schedule the NEXT retry 10+ minutes out.
			// With no watch event to shortcut it, provisioning then stalls for
			// that long after Grafana is already healthy again.
			RateLimiter: workqueue.NewTypedItemExponentialFailureRateLimiter[reconcile.Request](
				5*time.Millisecond, 30*time.Second),
		}).
		Named("grafana").
		Complete(r)
}

var stageFactories = map[extv1alpha1.OperatorStageName]func(reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler{
	extv1alpha1.OperatorStageOperatorConfig:  reconcilers_grafana.NewOperatorConfigReconciler,
	extv1alpha1.OperatorStageGrafanaConfig:   reconcilers_grafana.NewGrafanaConfigReconciler,
	extv1alpha1.OperatorStageOrganisations:   reconcilers_grafana.NewOrganisationsReconciler,
	extv1alpha1.OperatorStageTenantReaders:   reconcilers_grafana.NewTenantReadersReconciler,
	extv1alpha1.OperatorStageSyncDatasources: reconcilers_grafana.NewDatasourcesReconciler,
	extv1alpha1.OperatorStageSyncDashboards:  reconcilers_grafana.NewDashboardsReconciler,
	extv1alpha1.OperatorStageAggregatedViews: reconcilers_grafana.NewAggregatedViewsReconciler,
	extv1alpha1.OperatorStageComplete:        reconcilers_grafana.NewCompleteReconciler,
}

func GetReconcilerForStage(stage extv1alpha1.OperatorStageName, deps reconcilers.ReconcilerDeps) reconcilers.OperatorReconciler {
	if factory, ok := stageFactories[stage]; ok {
		return factory(deps)
	}
	return nil
}

func GetInstallationStages() []extv1alpha1.OperatorStageName {
	return []extv1alpha1.OperatorStageName{
		extv1alpha1.OperatorStageOperatorConfig,
		extv1alpha1.OperatorStageOrganisations,
		extv1alpha1.OperatorStageGrafanaConfig,
		// Fills the reader tokens that SyncDatasources and AggregatedViews write.
		extv1alpha1.OperatorStageTenantReaders,
		extv1alpha1.OperatorStageSyncDatasources,
		extv1alpha1.OperatorStageSyncDashboards,
		extv1alpha1.OperatorStageAggregatedViews,
		extv1alpha1.OperatorStageComplete,
	}
}
