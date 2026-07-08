package utils

import (
	"context"
	"fmt"
	"strings"

	meta "k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

// recomputes the aggregate Ready condition from current Status.Conditions,
// sets it, and stamps ObservedGeneration.
func RecomputeReadyInPlace(ext *extv1alpha1.Grafana) {
	s, reason, msg := ComputeReady(ext.Status.Conditions)
	SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageReady, s, reason, msg)
	if c := FindCond(ext.Status.Conditions, extv1alpha1.OperatorStageReady); c != nil {
		c.ObservedGeneration = ext.GetGeneration()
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

func ComputeReady(conds []metav1.Condition) (metav1.ConditionStatus, extv1alpha1.OperatorReason, string) {
	operatorConfig := FindCond(conds, extv1alpha1.OperatorStageOperatorConfig)
	grafanaConfig := FindCond(conds, extv1alpha1.OperatorStageGrafanaConfig)
	orgs := FindCond(conds, extv1alpha1.OperatorStageOrganisations)
	dash := FindCond(conds, extv1alpha1.OperatorStageSyncDatasources)
	data := FindCond(conds, extv1alpha1.OperatorStageSyncDashboards)

	if operatorConfig == nil || grafanaConfig == nil || orgs == nil || dash == nil || data == nil {
		return metav1.ConditionUnknown, extv1alpha1.ReasonWaitingDependencies, "Waiting for sub-conditions."
	}
	if operatorConfig.Status == metav1.ConditionUnknown || grafanaConfig.Status == metav1.ConditionUnknown || orgs.Status == metav1.ConditionUnknown || dash.Status == metav1.ConditionUnknown || data.Status == metav1.ConditionUnknown {
		return metav1.ConditionUnknown, extv1alpha1.ReasonWaitingDependencies, "Waiting for sub-conditions."
	}
	if operatorConfig.Status == metav1.ConditionTrue && grafanaConfig.Status == metav1.ConditionTrue && orgs.Status == metav1.ConditionTrue && dash.Status == metav1.ConditionTrue && data.Status == metav1.ConditionTrue {
		return metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "All dependencies healthy."
	}
	if operatorConfig.Reason == string(extv1alpha1.ReasonError) || grafanaConfig.Reason == string(extv1alpha1.ReasonError) || orgs.Reason == string(extv1alpha1.ReasonError) || dash.Reason == string(extv1alpha1.ReasonError) || data.Reason == string(extv1alpha1.ReasonError) {
		return metav1.ConditionFalse, extv1alpha1.ReasonError, "Dependency error."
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
		// counting them would inflate the failed count with bogus errors (Issue 7).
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
