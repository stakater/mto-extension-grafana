package v1alpha1

// Condition types for OpenBaoExtension.
const (
	CondInvalid               = "Error"
	CondReconciled            = "Reconciled"
	CondReady                 = "Ready"
	CondAuthConfigured        = "AuthConfigured"
	CondOrgsConfigured        = "OrganisationsConfigured"
	CondDatasourcesConfigured = "DatasourcesConfigured"
	CondDashboardsConfigured  = "DashboardsConfigured"
)

// Standard reasons used across controllers when setting conditions.
const (
	ReasonSuccess             = "Success"
	ReasonWaitingDependencies = "WaitingForDependencies"
	ReasonReconciling         = "Reconciling"
	ReasonError               = "Error"
)
