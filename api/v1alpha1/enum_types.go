package v1alpha1

// SSO modes in which extension will be configured.
type ClusterModeType string

const (
	// Use a Kubernetes Secret to store the SSO configuration.
	// The secret must be in the same namespace as the Grafana Extension CR.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClusterModeSecret ClusterModeType = "secret"
	// Inline mode allows defining the SSO configuration directly within the Grafana Extension CR.
	// This mode is suitable for simple configurations or testing purposes.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClusterModeInline ClusterModeType = "inline"
	// Disabled mode means that no SSO configuration will be applied to Grafana.
	// Grafana will operate without SSO integration.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClusterModeDisabled ClusterModeType = "disabled"
)

// Defines the different Tenant Operator Roles.
//
// + kubebuilder:validation:Enum=owner;editor;viewer
// + operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:owner","urn:alm:descriptor:com.tectonic.ui:select:editor","urn:alm:descriptor:com.tectonic.ui:select:viewer"},displayName="Tenant Role"
type TenantRoleType string

const (
	// Tenant Owner
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TenantOwner TenantRoleType = "owner"
	// Tenant Editor
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TenantEditor TenantRoleType = "editor"
	// Tenant Viewer
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TenantViewer TenantRoleType = "viewer"
)

// Defines the different Grafana Roles.
type GrafanaRoleType string

const (
	// Grafana Server Admin
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	GrafanaServerAdmin GrafanaRoleType = "grafanaadmin"
	// Grafana Admin
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	GrafanaAdmin GrafanaRoleType = "admin"
	// Grafana Editor
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	GrafanaEditor GrafanaRoleType = "editor"
	// Grafana Viewer
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	GrafanaViewer GrafanaRoleType = "viewer"
	// Grafana None - no access
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	GrafanaNone GrafanaRoleType = "none"
)

// Defines the different Grafana Permissions.
type GrafanaPermissionType int

const (
	// Grafana Viewer Permission
	GrafanaPermissionTypeViewer GrafanaPermissionType = 1
	// Grafana Editor Permission
	GrafanaPermissionTypeEditor GrafanaPermissionType = 2
	// Grafana Admin Permission
	GrafanaPermissionTypeAdmin GrafanaPermissionType = 4
)

// Strategy for resolving multiple role matches.
type TieBreakStrategyType string

const (
	// TieBreakStrategyHighest priority tie-break strategy
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TieBreakStrategyHighest TieBreakStrategyType = "highest"
	// TieBreakStrategyLowest priority tie-break strategy
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TieBreakStrategyLowest TieBreakStrategyType = "lowest"
	// TieBreakStrategyFallback to deny
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TieBreakStrategyFallback TieBreakStrategyType = "deny"
)

// Strategy for resolving multiple role matches.
type FallbackStrategyType string

const (
	// Deny access if no patterns match
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	FallbackStrategyDeny FallbackStrategyType = "deny"
	// Allow access with the lowest role if no patterns match
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	FallbackStrategyAllow FallbackStrategyType = "allow"
	// Grafana Admin
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	FallbackStrategyAdmin FallbackStrategyType = FallbackStrategyType(GrafanaAdmin)
	// Grafana Editor
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	FallbackStrategyEditor FallbackStrategyType = FallbackStrategyType(GrafanaEditor)
	// Grafana Viewer
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	FallbackStrategyViewer FallbackStrategyType = FallbackStrategyType(GrafanaViewer)
)

// DeletionPolicyType defines the policy for handling resource deletion.
type DeletionPolicyType string

const (
	// Delete the resource and its children
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	DeletionPolicyDelete DeletionPolicyType = "Delete"
	// Orphan the resource's children
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	DeletionPolicyOrphan DeletionPolicyType = "Orphan"
)

// Mode for scaffolding resources.
type ScaffoldingModeType string

const (
	// Scaffolding is triggered or configured based on the presence and values of specific annotations.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ScaffoldingModeOnAnnotation ScaffoldingModeType = "OnAnnotation"
	// Scaffolding is always applied
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ScaffoldingModeAlways ScaffoldingModeType = "Always"
	// Scaffolding is never applied
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ScaffoldingModeNever ScaffoldingModeType = "Never"
	// Scaffolding is triggered or configured based on the presence and values of specific labels.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ScaffoldingModeOnLabel ScaffoldingModeType = "OnLabel"
)
