package utils

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	meta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

// recomputes the aggregate Ready condition from current Status.Conditions,
// sets it, stamps ObservedGeneration, and derives Status.Phase from it. Deriving
// Phase here (rather than only setting "Blocked" in the ownership guard) means
// every normal reconcile overwrites a stale phase — e.g. a CR that was blocked
// and later regained ownership flips back out of "Blocked".
func RecomputeReadyInPlace(ext *extv1alpha1.Grafana) {
	s, reason, msg := ComputeReady(ext.Status.Conditions)
	SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageReady, s, reason, msg)
	if c := FindCond(ext.Status.Conditions, extv1alpha1.OperatorStageReady); c != nil {
		c.ObservedGeneration = ext.GetGeneration()
	}
	ext.Status.Phase = string(phaseForReady(s, reason))
}

// phaseForReady maps a computed Ready condition to the coarse Status.Phase.
func phaseForReady(s metav1.ConditionStatus, reason extv1alpha1.OperatorReason) extv1alpha1.GrafanaPhase {
	switch {
	case s == metav1.ConditionTrue:
		return extv1alpha1.GrafanaPhaseReady
	case s == metav1.ConditionFalse && reason == extv1alpha1.ReasonError:
		return extv1alpha1.GrafanaPhaseFailed
	default:
		return extv1alpha1.GrafanaPhaseProgressing
	}
}

// RecomputeReadyAndPatch fetches latest, recomputes Ready, and patches /status.
func RecomputeReadyAndPatch(ctx context.Context, c client.Client, key types.NamespacedName) error {
	var cur extv1alpha1.Grafana
	if err := c.Get(ctx, key, &cur); err != nil {
		return client.IgnoreNotFound(err)
	}
	orig := cur.DeepCopy()
	RecomputeReadyInPlace(&cur)
	return c.Status().Patch(ctx, &cur, client.MergeFrom(orig))
}

// SetCond updates or inserts a metav1.Condition.
func SetCond(conds *[]metav1.Condition, conditionType extv1alpha1.OperatorStageName, st metav1.ConditionStatus, reasonType extv1alpha1.OperatorReason, msg string) bool {
	return meta.SetStatusCondition(conds, metav1.Condition{
		Type:    string(conditionType),
		Status:  st,
		Reason:  string(reasonType),
		Message: msg,
	})
}

func FindCond(conds []metav1.Condition, conditionType extv1alpha1.OperatorStageName) *metav1.Condition {
	return meta.FindStatusCondition(conds, string(conditionType))
}

func RemoveCond(conds *[]metav1.Condition, conditionType extv1alpha1.OperatorStageName) bool {
	return meta.RemoveStatusCondition(conds, string(conditionType))
}

// ComputeReady derives the aggregate Ready condition from every readiness-gating
// stage condition (extv1alpha1.ReadinessGatingStages). A stage in Error makes
// Ready false even if later stages haven't recorded a condition yet (the loop
// returns early on a stage error), so a failing feature like AggregatedViews can
// never be masked as healthy.
func ComputeReady(conds []metav1.Condition) (metav1.ConditionStatus, extv1alpha1.OperatorReason, string) {
	stages := extv1alpha1.ReadinessGatingStages()
	present := make([]*metav1.Condition, 0, len(stages))
	missing := false
	for _, stage := range stages {
		if c := FindCond(conds, stage); c != nil {
			present = append(present, c)
		} else {
			missing = true
		}
	}

	// Any stage in error → not ready, regardless of stages that haven't run yet.
	// A stage that reports False with failed tenants (TenantReaders, which
	// does not stop the pipeline) is an error too, not a dependency that settles.
	for _, c := range present {
		failedTenants := c.Status == metav1.ConditionFalse && c.Reason == string(extv1alpha1.ReasonPartialSuccess)
		if c.Reason == string(extv1alpha1.ReasonError) || failedTenants {
			return metav1.ConditionFalse, extv1alpha1.ReasonError, "Dependency error."
		}
	}
	// Stages not yet recorded → still settling.
	if missing {
		return metav1.ConditionUnknown, extv1alpha1.ReasonWaitingDependencies, "Waiting for sub-conditions."
	}
	// A recorded-but-unresolved stage → still settling.
	for _, c := range present {
		if c.Status == metav1.ConditionUnknown {
			return metav1.ConditionUnknown, extv1alpha1.ReasonWaitingDependencies, "Waiting for sub-conditions."
		}
	}
	// All gating stages present and healthy.
	allTrue := true
	for _, c := range present {
		if c.Status != metav1.ConditionTrue {
			allTrue = false
			break
		}
	}
	if allTrue {
		return metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "All dependencies healthy."
	}

	return metav1.ConditionFalse, extv1alpha1.ReasonWaitingDependencies, "Dependencies not ready."
}

func ComputeTenantStatus(vars *extv1alpha1.OperatorReconcileVars) extv1alpha1.TenantStatus {
	if vars == nil {
		return extv1alpha1.TenantStatus{}
	}
	orgs := vars.Organisations
	var total int64
	var reconciled int64
	var failed int64
	details := make([]extv1alpha1.StatusDetails, 0, len(orgs))

	for _, org := range orgs {
		// Skip orgs that aren't tenants: pending-delete, and aggregate-view orgs
		// (status Aggregated) which are operator-created outputs, not tenants —
		// counting them would inflate the failed count with bogus errors.
		if org == nil ||
			org.Status == extv1alpha1.TenantOrgStatusDelete ||
			org.Status == extv1alpha1.TenantOrgStatusAggregated {
			continue
		}
		total++

		detail := extv1alpha1.StatusDetails{
			Tenant:       org.Name,
			Namespace:    vars.TenantNamespaces[org.Name],
			LastSyncTime: vars.TenantLastSync[org.Name],
		}

		errMsg := ""
		if vars.TenantErrors != nil {
			errMsg = strings.TrimSpace(vars.TenantErrors[org.Name])
		}
		if errMsg != "" {
			detail.Error = errMsg
			failed++
		} else if org.Status != extv1alpha1.TenantOrgStatusActive {
			detail.Error = fmt.Sprintf("organization status: %s", org.Status)
			failed++
		} else {
			reconciled++
		}
		details = append(details, detail)
	}

	return extv1alpha1.TenantStatus{
		TotalTenants: total,
		Reconciled:   reconciled,
		Failed:       failed,
		Details:      details,
	}
}

// TruncatedNote ends a message that TruncateMessage cut.
const TruncatedNote = " ... (cut; the operator log has the full message)"

// TruncateMessage cuts msg to at most limit bytes, at a rune boundary, and
// says that it was cut. Status messages need a limit: when one field is longer
// than its CRD limit, or the whole object is larger than the request size
// limit, the API server refuses the whole status update.
func TruncateMessage(msg string, limit int) string {
	if len(msg) <= limit {
		return msg
	}
	n := max(limit-len(TruncatedNote), 0)
	for n > 0 && !utf8.RuneStart(msg[n]) {
		n--
	}
	return msg[:n] + TruncatedNote
}
