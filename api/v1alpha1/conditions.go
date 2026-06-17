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
)

// Condition types & Stages for Grafana Extension Reconciliation.
type OperatorStageName string

const (
	OperatorStageSetup           OperatorStageName = "Setup"
	OperatorStageReady           OperatorStageName = "Ready"
	OperatorStageOperatorConfig  OperatorStageName = "OperatorConfig"
	OperatorStageGrafanaConfig   OperatorStageName = "GrafanaConfig"
	OperatorStageOrganisations   OperatorStageName = "Organisations"
	OperatorStageSyncDatasources OperatorStageName = "SyncDatasources"
	OperatorStageSyncDashboards  OperatorStageName = "SyncDashboards"
	OperatorStageAggregatedViews OperatorStageName = "AggregatedViews"
	OperatorStageComplete        OperatorStageName = "Complete"
)
