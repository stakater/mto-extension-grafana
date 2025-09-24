package v1alpha1

// Standard reasons used across controllers when setting conditions.
type OperatorReason string

const (
	ReasonSuccess             OperatorReason = "Success"
	ReasonPending             OperatorReason = "Pending"
	ReasonWaitingDependencies OperatorReason = "WaitingForDependencies"
	ReasonReconciling         OperatorReason = "Reconciling"
	ReasonError               OperatorReason = "Error"
)

// Condition types & Stages for GrafanaExtension Reconciliation.
type OperatorStageName string

const (
	OperatorStageSetup           OperatorStageName = "Setup"
	OperatorStageReady           OperatorStageName = "Ready"
	OperatorStageOperatorConfig  OperatorStageName = "OperatorConfig"
	OperatorStageGrafanaConfig   OperatorStageName = "GrafanaConfig"
	OperatorStageOrganisations   OperatorStageName = "Organisations"
	OperatorStageSyncDatasources OperatorStageName = "SyncDatasources"
	OperatorStageSyncDashboards  OperatorStageName = "SyncDashboards"
	OperatorStageComplete        OperatorStageName = "Complete"
)

/*
  conditions:
    - type: Ready
      status: "True"
      reason: AllTenantsReconciled
      message: 15/15 tenants reconciled
      lastTransitionTime: "2025-09-02T20:00:00Z"
    - type: GrafanaConnectionEstablished
      status: "True"
      reason: ConnectionSuccessful
      message: Connected to Grafana at http://grafana.telemetry.svc.cluster.local
    - type: SSOConfigured
      status: "True"
      reason: AuthEnabled
      message: OIDC authentication configured
*/
