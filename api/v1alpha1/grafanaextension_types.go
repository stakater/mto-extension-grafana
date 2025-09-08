/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Reference to a Kubernetes secret in the same namespace containing one or more key/value pairs.
type SecretRef struct {
	// Name of the secret containing Grafana authentication details
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:io.kubernetes:Secret"
	Name string `json:"name,omitempty"`
}

// Reference to the Grafana server details
type ServerSpec struct {
	// Url of the Grafana server
	// +required
	Url string `json:"url,omitempty"`
	// Namespace where the secret containing Grafana authentication details is located
	// +required
	Namespace string `json:"namespace,omitempty"`
	// Reference to the secret containing Grafana authentication details
	// +required
	AuthSecretRef SecretRef `json:"authSecretRef,omitempty"`
}

// The the custom resource will fetch the configuration from the SSOExtension from within the 'cluster'.
type ClusterRef struct {
	// Reference to the custom resource that is containing the configuration.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:io.kubernetes:SSOExtension"
	Name string `json:"name,omitempty"`
}

// Define the SSO configuration directly within the custom resource when mode is set to 'inline'.
type Inline struct {
	Issuer       string `json:"issuer,omitempty"`
	ClientID     string `json:"clientId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	RedirectURI  string `json:"redirectUri,omitempty"`
}

// RoleResolution defines how user roles are determined from SSO claims.
type RoleResolution struct {
	// Claim is the name of the claim in the SSO token to use for role resolution.
	// +default="roles"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="SSO Role Claim"
	Claim string `json:"claim,omitempty"`
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=10
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="SSO Role Patterns"
	Patterns []RolePattern `json:"patterns,omitempty"`
	// +default="highest"
	TieBreakStrategy TieBreakStrategyType `json:"tieBreakStrategy,omitempty"`
	// +default="deny"
	Fallback FallbackStrategyType `json:"fallback,omitempty"`
}

// Patterns is a list of role patterns to match against the claim value.
type RolePattern struct {
	// The TenantRole to match if the pattern matches.
	// +optional
	Role TenantRoleType `json:"role,omitempty"`
	// The pattern to match against the claim value.
	// +optional
	// +default="tenant-{{ .tenant }}-{{ .role }}s"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="SSO Role Match Pattern"
	Match string `json:"match,omitempty"`
}

// Defines the Single Sign-On configuration for the Grafana extension.
type SsoSpec struct {
	// +optional
	// +default="cluster"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Mode ClusterModeType `json:"mode,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:fieldDependency:sso.mode:cluster"
	ClusterRef ClusterRef `json:"clusterRef,omitempty"`
	// Reference to a Kubernetes secret within the same namespace containing the configuration when mode is set to 'secret'.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:io.kubernetes:Secret","urn:alm:descriptor:com.tectonic.ui:fieldDependency:sso.mode:secret"}
	SecretRef SecretRef `json:"secretRef,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:fieldDependency:sso.mode:inline"}
	Idp Inline `json:"idp,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="SSO Role Resolution"
	RoleResolution RoleResolution `json:"roleResolution,omitempty"`
}

// Mapping of Tenant roles to Grafana roles.
type TenantRoleMappingEntry struct {
	// Owner is the Grafana role to assign to users with the 'owner' MTO role.
	//
	// +optional
	// +default="admin"
	Owner GrafanaRoleType `json:"owner,omitempty"`
	// Editor is the Grafana role to assign to users with the 'editor' MTO role.
	//
	// +optional
	// +default="editor"
	Editor GrafanaRoleType `json:"editor,omitempty"`
	// Viewer is the Grafana role to assign to users with the 'viewer' MTO role.
	//
	// +optional
	// +default="viewer"
	Viewer GrafanaRoleType `json:"viewer,omitempty"`
}

// Additional configuration for scaffolding resources.
type ScaffoldingSpec struct {
	// +optional
	// +default="OnAnnotation"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="Scaffolding Mode"
	Mode ScaffoldingModeType `json:"mode,omitempty"`
	// Annotations to add to the namespaces created for tenants when scaffolding mode is set to 'scaffold-with-tenant' or 'scaffold-with-tenant-and-role-mapping'.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="Namespace Annotations"
	Annotations map[string]string `json:"annotations,omitempty"`
}

type GrafanaExtensionSpec struct {
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Server ServerSpec `json:"server,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Sso SsoSpec `json:"sso,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TenantRoleMapping TenantRoleMappingEntry `json:"tenantRoleMapping,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="Scaffolding Configuration"
	Scaffolding ScaffoldingSpec `json:"scaffolding,omitempty"`
	// +optional
	// +default="Delete"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	DeletionPolicy DeletionPolicyType `json:"deletionPolicy,omitempty"`
}

type StatusDetails struct {
	Tenant       string `json:"tenant,omitempty"`
	Namespace    string `json:"namespace,omitempty"`
	LastSyncTime string `json:"lastSyncTime,omitempty"`
	Error        string `json:"error,omitempty"`
}

type GrafanaStatus struct {
	TotalTenants int64           `json:"totalTenants,omitempty"`
	Reconciled   int64           `json:"reconciled,omitempty"`
	Failed       int64           `json:"failed,omitempty"`
	Details      []StatusDetails `json:"details,omitempty"`
}

// GrafanaExtensionStatus defines the observed state of GrafanaExtension.
type GrafanaExtensionStatus struct {
	// ObservedGeneration is the most recent generation observed for this GrafanaExtension.
	// It corresponds to the GrafanaExtension's generation, which is updated on mutation by the API Server.
	//
	// +operator-sdk:csv:customresourcedefinitions:type=status
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Phase represents the current phase of the GrafanaExtension.
	//
	// +operator-sdk:csv:customresourcedefinitions:type=status,xDescriptors={"urn:alm:descriptor:io.kubernetes.phase"}
	Phase string `json:"phase,omitempty"`
	// Conditions represent the latest available observations of the GrafanaExtension's state.
	//
	// +operator-sdk:csv:customresourcedefinitions:type=status,xDescriptors="urn:alm:descriptor:io.kubernetes.conditions"
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// TenantStatus provides detailed status information for each tenant managed by the GrafanaExtension.
	//
	// +operator-sdk:csv:customresourcedefinitions:type=status
	TenantStatus GrafanaStatus `json:"tenantStatus,omitempty"`
}

// GrafanaExtension is the Schema for the grafanaextensions API.
// +operator-sdk:csv:customresourcedefinitions:displayName="Grafana Extension"
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
type GrafanaExtension struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   GrafanaExtensionSpec   `json:"spec,omitempty"`
	Status GrafanaExtensionStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// GrafanaExtensionList contains a list of GrafanaExtension.
type GrafanaExtensionList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []GrafanaExtension `json:"items"`
}

func init() {
	SchemeBuilder.Register(&GrafanaExtension{}, &GrafanaExtensionList{})
}
