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

type OperatorReconcileVars struct {
	Idp Inline `json:"idp,omitempty"`
}

// --- Operator Spec Types ---

// Reference to a Kubernetes secret in the same namespace containing one or more key/value pairs.
type SecretRef struct {
	// Name of the secret containing Grafana authentication details
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:io.kubernetes:Secret"
	Name string `json:"name,omitempty"`
}

// Reference to the Grafana server details
type ServerSpec struct {
	// Name of the Grafana instance
	// +required
	Name string `json:"name,omitempty"`
	// Namespace of the Grafana instance.
	// +required
	Namespace string `json:"namespace,omitempty"`
}

// Define the SSO configuration directly within the custom resource when mode is set to 'inline'.
type Inline struct {
	// URL to OIDC provider
	// +required
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Issuer string `json:"issuer,omitempty"`
	// Client Id for OIDC/OAuth2
	// +required
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClientID string `json:"clientId,omitempty"`
	// Client Secret for OIDC/OAuth2
	// +required
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ClientSecret string `json:"clientSecret,omitempty"`
	// Public acccessible URL to Grafana instance with the appended path `/login/generic_oauth`
	// +required
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	RedirectURI string `json:"redirectUri,omitempty"`

	// List of comma- or space-separated OAuth2 scopes.
	// +optional
	// +default="openid email profile groups offline_access"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Scope string `json:"scope,omitempty"`
	// The name of the key used to extract the ID token from the returned OAuth2 token.
	// +optional
	// +default="id_token"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	IdTokenAttributeName string `json:"idTokenAttributeName,omitempty"`
	// JMESPath expression to use for user login lookup from the user ID token.
	// +optional
	// +default="email"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	EmailAttributePath string `json:"emailAttributePath,omitempty"`
	// JMESPath expression to use for user name lookup from the user ID token.
	// +optional
	// +default="preferred_username"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	LoginAttributePath string `json:"loginAttributePath,omitempty"`
	// JMESPath expression to use for user full name lookup from the user ID token.
	// +optional
	// +default="full_name"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	NameAttributePath string `json:"nameAttributePath,omitempty"`
	// JMESPath expression to use for user email lookup from the user information.
	// +optional
	// +default="email:primary"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	EmailAttributeName string `json:"emailAttributeName,omitempty"`
	// Name of the key to use for user email lookup within the attributes map of OAuth2 ID token.
	// +optional
	// +default="{{ issuer }}/dex/auth"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	AuthUrl string `json:"authUrl,omitempty"`
	// +optional
	// +default="{{ issuer }}/dex/token"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TokenUrl string `json:"tokenUrl,omitempty"`
	// +optional
	// +default="{{ issuer }}/dex/api"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ApiUrl string `json:"apiUrl,omitempty"`
}

// Defines the Single Sign-On configuration for the Grafana extension.
type SsoSpec struct {
	// +optional
	// +default="secret"
	// +kubebuilder:validation:Enum=secret;inline;disabled
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:secret","urn:alm:descriptor:com.tectonic.ui:select:inline","urn:alm:descriptor:com.tectonic.ui:select:disabled"},displayName="SSO Mode"
	Mode ClusterModeType `json:"mode"`
	// Reference to a Kubernetes secret within **the same namespace as the extension** containing the configuration when mode is set to 'secret'.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:io.kubernetes:Secret","urn:alm:descriptor:com.tectonic.ui:fieldDependency:sso.mode:secret"}
	SecretRef SecretRef `json:"secretRef,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:fieldDependency:sso.mode:inline"}
	Idp Inline `json:"idp,omitempty"`
}

// Patterns is a list of role patterns to match against the claim value.
type TenantRoleMappingEntry struct {
	// The Grafana role to assign to users with this MTO role.
	// +optional
	// +kubebuilder:validation:Enum=grafanaadmin;admin;editor;viewer;none
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:grafanaadmin","urn:alm:descriptor:com.tectonic.ui:select:admin","urn:alm:descriptor:com.tectonic.ui:select:editor","urn:alm:descriptor:com.tectonic.ui:select:viewer","urn:alm:descriptor:com.tectonic.ui:select:none"},displayName="Grafana Role"
	GrafanaRole GrafanaRoleType `json:"grafanaRole,omitempty"`
	// The pattern to match against the claim value. The match is if any of the group claims contains the value it will be a match.
	//
	// The pattern supports Go templating and the following variables are available:
	// - `{{ .Tenant }}`: The tenant name.
	// - `{{ .Role }}`: The role name (admin, owner, editor, viewer).
	//
	// +optional
	// +default="tenant-{{ .Tenant }}-{{ .Role }}s"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="Role Mapping Pattern"
	Pattern string `json:"pattern,omitempty"`
}

// Mapping of Tenant roles to Grafana roles.
type TenantRoleMapping struct {
	// Admin is where you assign which users that shall receive the Grafana 'GrafanaAdmin' role.
	//
	// +optional
	// +default={"grafanaRole": "grafanaadmin", "pattern": "clusteradmin || cluster-admin"}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="Server Admin Role Mapping"
	Admin TenantRoleMappingEntry `json:"admin,omitempty"`
	// Owner is where you assign which users that shall receive the Grafana 'Admin' role.
	//
	// +optional
	Owner TenantRoleMappingEntry `json:"owner,omitempty"`
	// Editor is is where you assign which users that shall receive the Grafana 'Editor' role.
	//
	// +optional
	Editor TenantRoleMappingEntry `json:"editor,omitempty"`
	// Viewer is where you assign which users that shall receive the Grafana 'Viewer' role.
	//
	// +optional
	Viewer TenantRoleMappingEntry `json:"viewer,omitempty"`

	// +default="highest"
	// +kubebuilder:validation:Enum=highest;lowest;deny
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:highest","urn:alm:descriptor:com.tectonic.ui:select:lowest","urn:alm:descriptor:com.tectonic.ui:select:deny"},displayName="Tie Break Strategy"
	TieBreakStrategy TieBreakStrategyType `json:"tieBreakStrategy,omitempty"`
	// +default="deny"
	// +kubebuilder:validation:Enum=deny;allow;viewer;editor;admin
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:deny","urn:alm:descriptor:com.tectonic.ui:select:allow","urn:alm:descriptor:com.tectonic.ui:select:viewer","urn:alm:descriptor:com.tectonic.ui:select:editor","urn:alm:descriptor:com.tectonic.ui:select:admin"},displayName="Fallback Strategy"
	Fallback FallbackStrategyType `json:"fallback,omitempty"`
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
	TenantRoleMapping TenantRoleMapping `json:"tenantRoleMapping,omitempty"`
	// +kubebuilder:validation:Enum=OnAnnotation;Always;Never;OnLabel
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:OnAnnotation","urn:alm:descriptor:com.tectonic.ui:select:Always","urn:alm:descriptor:com.tectonic.ui:select:Never","urn:alm:descriptor:com.tectonic.ui:select:OnLabel"},displayName="Scaffolding Mode"
	Scaffolding ScaffoldingSpec `json:"scaffolding,omitempty"`
	// +optional
	// +default="Delete"
	// +kubebuilder:validation:Enum=Delete;Orphan
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:Delete","urn:alm:descriptor:com.tectonic.ui:select:Orphan"},displayName="Deletion Policy"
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
