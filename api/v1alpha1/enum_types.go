package v1alpha1

// SSO modes in which extension will be configured.
//
// +kubebuilder:validation:Enum=cluster;secret;inline;disabled
// "urn:alm:descriptor:com.tectonic.ui:select:cluster","urn:alm:descriptor:com.tectonic.ui:select:secret","urn:alm:descriptor:com.tectonic.ui:select:inline","urn:alm:descriptor:com.tectonic.ui:select:disabled"},displayName="SSO Mode"
type ClusterModeType string

const (
	// The extension will look for a SSOExtension CR in the cluster with the name defined in the `clusterRef` field.
	// If found, it will configure Grafana to use the SSO provider defined in that CR.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClusterModeCluster ClusterModeType = "cluster"
	// Use a Kubernetes Secret to store the SSO configuration.
	// The secret must be in the same namespace as the GrafanaExtension CR.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClusterModeSecret ClusterModeType = "secret"
	// Inline mode allows defining the SSO configuration directly within the GrafanaExtension CR.
	// This mode is suitable for simple configurations or testing purposes.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClusterModeInline ClusterModeType = "inline"
	// Disabled mode means that no SSO configuration will be applied to Grafana.
	// Grafana will operate without SSO integration.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClusterModeDisabled ClusterModeType = "disabled"
)

// Defines the different MTO Roles.
//
// +kubebuilder:validation:Enum=owner;editor;viewer
// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:owner","urn:alm:descriptor:com.tectonic.ui:select:editor","urn:alm:descriptor:com.tectonic.ui:select:viewer"},displayName="Tenant Role"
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
//
// +kubebuilder:validation:Enum=grafanaadmin;admin;editor;viewer;none
// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:grafanaadmin","urn:alm:descriptor:com.tectonic.ui:select:admin","urn:alm:descriptor:com.tectonic.ui:select:editor","urn:alm:descriptor:com.tectonic.ui:select:viewer","urn:alm:descriptor:com.tectonic.ui:select:none"},displayName="Grafana Role"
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

// Strategy for resolving multiple role matches.
//
// +kubebuilder:validation:Enum=highest;lowest;deny
// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:highest","urn:alm:descriptor:com.tectonic.ui:select:lowest","urn:alm:descriptor:com.tectonic.ui:select:deny"},displayName="Tie Break Strategy"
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
//
// +kubebuilder:validation:Enum=deny;allow;viewer;editor;admin
// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:deny","urn:alm:descriptor:com.tectonic.ui:select:allow","urn:alm:descriptor:com.tectonic.ui:select:viewer","urn:alm:descriptor:com.tectonic.ui:select:editor","urn:alm:descriptor:com.tectonic.ui:select:admin"},displayName="Fallback Strategy"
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
// +kubebuilder:validation:Enum=Delete;Orphan
// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:Delete","urn:alm:descriptor:com.tectonic.ui:select:Orphan"},displayName="Deletion Policy"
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
//
// +kubebuilder:validation:Enum=OnAnnotation;Always;Never;OnLabel
// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:OnAnnotation","urn:alm:descriptor:com.tectonic.ui:select:Always","urn:alm:descriptor:com.tectonic.ui:select:Never","urn:alm:descriptor:com.tectonic.ui:select:OnLabel"},displayName="Scaffolding Mode"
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
