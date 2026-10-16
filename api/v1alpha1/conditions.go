package v1alpha1

// Standard reasons used across controllers when setting conditions.
type OperatorReason string

const (
	ReasonSuccess             OperatorReason = "Success"
	ReasonPending             OperatorReason = "Pending"
	ReasonWaitingDependencies OperatorReason = "WaitingForDependencies"
	ReasonReconciling         OperatorReason = "Reconciling"
	ReasonError               OperatorReason = "Error"
	ReasonPartialSuccess      OperatorReason = "PartialSuccess"
	// ReasonBlocked marks a CR the operator deliberately refuses to reconcile —
	// e.g. a duplicate Grafana CR targeting an instance another CR already owns.
	ReasonBlocked OperatorReason = "Blocked"
)

// GrafanaPhase is the coarse, tooling-facing rollup of a Grafana CR's state,
// surfaced as .status.phase. Every normal reconcile derives it from the Ready
// condition (see utils.RecomputeReadyInPlace); the instance-ownership guard sets
// Blocked directly. A typed string keeps callers from inventing ad-hoc values.
type GrafanaPhase string

const (
	// GrafanaPhaseReady — all readiness-gating stages healthy (Ready=True).
	GrafanaPhaseReady GrafanaPhase = "Ready"
	// GrafanaPhaseProgressing — still settling: a stage is Unknown or waiting on
	// dependencies (Ready=Unknown, or Ready=False with a non-error reason).
	GrafanaPhaseProgressing GrafanaPhase = "Progressing"
	// GrafanaPhaseFailed — a readiness-gating stage errored (Ready=False, Error).
	GrafanaPhaseFailed GrafanaPhase = "Failed"
	// GrafanaPhaseBlocked — the operator refuses to reconcile this CR (duplicate
	// targeting an instance another CR owns). Set by the ownership guard only.
	GrafanaPhaseBlocked GrafanaPhase = "Blocked"
)

// Condition types & Stages for Grafana Extension Reconciliation.
type OperatorStageName string

const (
	OperatorStageSetup           OperatorStageName = "Setup"
	OperatorStageReady           OperatorStageName = "Ready"
	OperatorStageOperatorConfig  OperatorStageName = "OperatorConfig"
	OperatorStageGrafanaConfig   OperatorStageName = "GrafanaConfig"
	OperatorStageOrganisations   OperatorStageName = "Organisations"
	OperatorStageTenantReaders   OperatorStageName = "TenantReaders"
	OperatorStageSyncDatasources OperatorStageName = "SyncDatasources"
	OperatorStageSyncDashboards  OperatorStageName = "SyncDashboards"
	OperatorStageAggregatedViews OperatorStageName = "AggregatedViews"
	OperatorStageComplete        OperatorStageName = "Complete"
)

// ReadinessGatingStages lists every reconcile stage whose condition contributes
// to the aggregate Ready condition. It must include every stage the reconcile
// loop runs — a stage omitted here would let Ready report healthy while that
// stage is failing (AggregatedViews/Complete were previously ignored).
// Keep in sync with the controller's installation stage list.
func ReadinessGatingStages() []OperatorStageName {
	return []OperatorStageName{
		OperatorStageOperatorConfig,
		OperatorStageGrafanaConfig,
		OperatorStageOrganisations,
		OperatorStageTenantReaders,
		OperatorStageSyncDatasources,
		OperatorStageSyncDashboards,
		OperatorStageAggregatedViews,
		OperatorStageComplete,
	}
}
