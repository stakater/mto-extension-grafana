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
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ---- Types ----

type TenantOrgStatus string

const (
	TenantOrgStatusCreate TenantOrgStatus = "Create"
	TenantOrgStatusDelete TenantOrgStatus = "Delete"
	TenantOrgStatusActive TenantOrgStatus = "Active"
	// TenantOrgStatusAggregated marks an operator-managed aggregated-view
	// org — not backed by a Tenant CR, exempt from the orphan-org delete sweep.
	TenantOrgStatusAggregated TenantOrgStatus = "Aggregated"
)

type TenantOrg struct {
	Name    string          `json:"name,omitempty"`
	OrgID   int             `json:"orgId,omitempty"`
	OrgID64 int64           `json:"id,omitempty"`
	Status  TenantOrgStatus `json:"status,omitempty"`
}

type OperatorReconcileVars struct {
	Idp              SsoInlineSpec     `json:"idp,omitempty"`
	Organisations    []*TenantOrg      `json:"organisations,omitempty"`
	Datasources      map[string]string `json:"datasources,omitempty"`
	Dashboards       map[string]string `json:"dashboards,omitempty"`
	TenantNamespaces map[string]string `json:"tenantNamespaces,omitempty"`
	TenantErrors     map[string]string `json:"tenantErrors,omitempty"`
	TenantLastSync   map[string]string `json:"tenantLastSync,omitempty"`
	// TenantReaderTokens maps a tenant name to its reader token. The
	// TenantReaders stage fills it. It holds credentials, so it is never
	// serialized (vars are logged at V(1)).
	TenantReaderTokens TenantReaderTokens `json:"-"`
	// TenantReaderWarnings are the data source warnings of this reconcile,
	// each in the form "GrafanaDatasource <namespace>/<name>: <warning>".
	TenantReaderWarnings []string `json:"tenantReaderWarnings,omitempty"`
	// TenantReaderWarningsChecked is true when SyncDatasources checked the
	// data sources in this reconcile, so an empty warning list means "none".
	TenantReaderWarningsChecked bool `json:"-"`
}

// --- Operator Spec Types ---

// Reference to a Kubernetes secret in the same namespace containing one or more key/value pairs.
type SecretRef struct {
	// Name of the secret containing Grafana authentication details
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:io.kubernetes:Secret"
	Name string `json:"name,omitempty"`
}

// ServerSpec references the managed Grafana instance.
//
// Exactly one Grafana extension CR may target a given instance. The instance's
// orgs, datasources, and dashboards are discovered globally (they carry no
// per-CR ownership), so two CRs pointing at the same instance would delete each
// other's aggregated-view orgs and mirrors. When a duplicate is detected the
// operator deterministically keeps one owner CR reconciling and blocks the rest
// with a Blocked Ready condition + a DuplicateInstanceTarget event.
type ServerSpec struct {
	// Name of the Grafana instance
	// +required
	Name string `json:"name,omitempty"`
	// Namespace of the Grafana instance.
	// +required
	Namespace string `json:"namespace,omitempty"`
}

// Define the SSO configuration directly within the custom resource when mode is set to 'inline'.
type SsoInlineSpec struct {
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
	// +default=""
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	IdTokenAttributeName string `json:"idTokenAttributeName,omitempty"`
	// JMESPath expression to use for user login lookup from the user ID token.
	// Defaults to `email`, `attributes` (see `EmailAttributeName`) or `upn` field of the OAuth2 ID token.
	// +optional
	// +default=""
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	EmailAttributePath string `json:"emailAttributePath,omitempty"`
	// JMESPath expression to use for user name lookup from the user ID token.
	// Defaults to `login` or `username` field of the OAuth2 ID token.
	// +optional
	// +default="preferred_username"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	LoginAttributePath string `json:"loginAttributePath,omitempty"`
	// JMESPath expression to use for user full name lookup from the user ID token.
	// Defaults to `name` or `display_name` field of the OAuth2 ID token.
	// +optional
	// +default=""
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	NameAttributePath string `json:"nameAttributePath,omitempty"`
	// JMESPath expression to use for user email lookup from the user information.
	// By default, searches for email under `email:primary` key.
	// +optional
	// +default=""
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	EmailAttributeName string `json:"emailAttributeName,omitempty"`
	// JMESPath expression to use for user role lookup from the user information.
	// Usually either `groups` or `roles` depending on provider.
	// +optional
	// +default="groups"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	RoleAttributeName string `json:"roleAttributeName,omitempty"`
	// JMESPath expression to use for user organisation lookup from the user information.
	// Usually either `groups` or `roles` depending on provider.
	// +optional
	// +default="groups"
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	OrgAttributeName string `json:"orgAttributeName,omitempty"`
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

	// Reference to a Kubernetes secret within **the same namespace as the extension**
	// containing the configuration when mode is set to 'secret'.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:io.kubernetes:Secret","urn:alm:descriptor:com.tectonic.ui:fieldDependency:sso.mode:secret"}
	SecretRef SecretRef `json:"secretRef,omitempty"`

	// Inline IdP configuration. Present only when mode == 'inline'.
	// NOTE: pointer so it can be truly omitted; avoids empty object {} that triggers CRD "required" validation.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:fieldDependency:sso.mode:inline"}
	Idp *SsoInlineSpec `json:"idp,omitempty"`
}

// Patterns is a list of role patterns to match against the claim value.
type TenantRoleMappingEntry struct {
	// The Grafana role to assign to users with this Tenant Operator role.
	// +optional
	// +kubebuilder:validation:Enum=grafanaadmin;admin;editor;viewer;none
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:grafanaadmin","urn:alm:descriptor:com.tectonic.ui:select:admin","urn:alm:descriptor:com.tectonic.ui:select:editor","urn:alm:descriptor:com.tectonic.ui:select:viewer","urn:alm:descriptor:com.tectonic.ui:select:none"},displayName="Grafana Role"
	GrafanaRole GrafanaRoleType `json:"grafanaRole,omitempty"`
	// The pattern to match against the claim value. The match is if any of the group claims contains the value it will be a match.
	//
	// Several alternatives can be separated by `||`; each alternative is matched on its own,
	// e.g. `clusteradmin || cluster-admin`.
	//
	// For the owner, editor and viewer roles the pattern is a Go template rendered once per tenant:
	// - `{{ .Tenant }}`: The tenant name.
	// - `{{ .Role }}`: The role name (owner, editor, viewer).
	// - `upper` and `lower` functions, e.g. `{{ .Tenant | upper }}`.
	// Example: `dlg-{{ .Tenant | upper }}-owner || dlg-{{ .Tenant }}-owner` maps both spellings to the tenant's org.
	// An alternative without `{{ .Tenant }}` matches the same group in every tenant org.
	// A rendered group must not contain whitespace, commas, colons, pipes, braces, quotes, brackets or asterisks,
	// and must not end with a backslash; such alternatives are dropped and logged. A literal colon can be
	// written as `\:`, which Grafana reads as an escaped colon.
	//
	// The admin pattern is matched literally. Alternatives containing template syntax, quotes, backslashes or
	// pipes are dropped and logged.
	//
	// When omitted, the operator defaults the admin pattern to `clusteradmin || cluster-admin` and the
	// tenant role patterns to `tenant-{{ .Tenant }}-{{ .Role }}s`.
	//
	// +optional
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
	// +kubebuilder:validation:Enum=OnAnnotation;Always;Never;OnLabel
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="Scaffolding Mode"
	Mode ScaffoldingModeType `json:"mode,omitempty"`
	// Annotations to add help with how resources are provisioned to organisations/tenants.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors="urn:alm:descriptor:com.tectonic.ui:text",displayName="Namespace Annotations"
	Annotations map[string]string `json:"annotations,omitempty"`
}

// GrafanaSpec is the desired state of the Grafana extension. The OperatorConfig
// stage checks the grafanaadmin rule again, for a CRD without this rule.
// +kubebuilder:validation:XValidation:rule="!has(self.tenantReaders) || !has(self.tenantReaders.enabled) || !self.tenantReaders.enabled || !has(self.tenantRoleMapping) || ((!has(self.tenantRoleMapping.owner) || !has(self.tenantRoleMapping.owner.grafanaRole) || self.tenantRoleMapping.owner.grafanaRole != 'grafanaadmin') && (!has(self.tenantRoleMapping.editor) || !has(self.tenantRoleMapping.editor.grafanaRole) || self.tenantRoleMapping.editor.grafanaRole != 'grafanaadmin') && (!has(self.tenantRoleMapping.viewer) || !has(self.tenantRoleMapping.viewer.grafanaRole) || self.tenantRoleMapping.viewer.grafanaRole != 'grafanaadmin'))",message="with tenantReaders.enabled, tenantRoleMapping owner, editor and viewer must not be grafanaadmin: a Grafana server admin can open every tenant's org, and with it every tenant's reader token"
type GrafanaSpec struct {
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Server ServerSpec `json:"server,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Sso SsoSpec `json:"sso,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	TenantRoleMapping TenantRoleMapping `json:"tenantRoleMapping,omitempty"`
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Scaffolding ScaffoldingSpec `json:"scaffolding,omitempty"`
	// +optional
	// +default="Delete"
	// +kubebuilder:validation:Enum=Delete;Orphan
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:select:Delete","urn:alm:descriptor:com.tectonic.ui:select:Orphan"},displayName="Deletion Policy"
	DeletionPolicy DeletionPolicyType `json:"deletionPolicy,omitempty"`
	// ResyncInterval is the periodic reconciliation interval. Defaults to 30s.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Resync Interval"
	ResyncInterval *metav1.Duration `json:"resyncInterval,omitempty"`
	// AggregatedViews enables per-user aggregated-view orgs.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Aggregated Views"
	AggregatedViews *AggregatedViewsSpec `json:"aggregatedViews,omitempty"`
	// TenantReaders gives each tenant its own reader token in its data sources.
	// Disabled by default.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Tenant Readers"
	TenantReaders *TenantReadersSpec `json:"tenantReaders,omitempty"`
}

// AggregatedViewsSpec creates one "Aggregate View — <login>" org per Grafana
// user, mirroring read-only copies of dashboards + datasources from every
// tenant org the user belongs to. Users always land in their aggregated view
// on login. Disabled by default for upgrade safety.
type AggregatedViewsSpec struct {
	// +optional
	Enabled bool `json:"enabled,omitempty"`

	// FolderPrefix is a Go template applied to each mirrored folder title.
	// Available variables: {{ .Tenant }}.
	// +kubebuilder:default="[{{ .Tenant }}] "
	// +optional
	FolderPrefix string `json:"folderPrefix,omitempty"`

	// MirrorManualDashboards, when true, also mirrors dashboards that exist
	// in a tenant org but are NOT backed by a GrafanaDashboard CR (i.e.,
	// created manually via the Grafana UI / API).
	//
	// Use case: developers iterate dashboards in ClickOps style before
	// committing to GitOps. Without this flag, those in-flight dashboards
	// are invisible in aggregated views; only GitOps-deployed dashboards
	// appear.
	//
	// Trade-off: more API calls per reconcile (one Search + one GET per
	// manual dashboard per tenant). Hash-caches short-circuit unchanged
	// content so steady-state cost is modest.
	// +optional
	MirrorManualDashboards bool `json:"mirrorManualDashboards,omitempty"`

	// UseMinTenantRole controls the owner's role in their aggregated-view org.
	//
	//   false (default) — every owner is Viewer in their aggregated view.
	//     Safe: no privilege escalation, but Grafana Explore (incl. traces)
	//     requires Editor+ and is therefore unavailable from the aggregated
	//     view. Users switch to a tenant org for Explore.
	//
	//   true — the owner is granted the MIN of their tenant org roles
	//     (Admin > Editor > Viewer). If they are Editor+ in every tenant
	//     they belong to, they get Editor in the aggregated view and can
	//     use Explore. If ANY tenant restricts them to Viewer, the
	//     aggregated view is Viewer too — preserving the most restrictive
	//     tenant's intent.
	//
	// Org membership management remains the operator's. Editor in Grafana
	// cannot invite other users, so this does not enable cross-tenant
	// content leakage via membership manipulation.
	// +optional
	UseMinTenantRole bool `json:"useMinTenantRole,omitempty"`

	// ShareUserDashboards, when true, mirrors dashboards created by hand
	// INSIDE an aggregate-view org (ClickOps, non-mirror UID) into the
	// aggregate-view org of every user whose tenant memberships cover all
	// tenants the dashboard's datasources query. Sharing is access-preserving:
	// a user never receives a dashboard that queries a tenant they don't
	// belong to. Copies are operator-owned mirrors ("m-s-" UIDs, tagged
	// mto-shared) placed in a per-author "Shared — <login>" folder: author
	// edits propagate, author deletion removes the copies, and recipients'
	// local edits are overwritten when the source changes.
	//
	// Disabling the flag reaps all copies on the next reconcile; authors'
	// originals are never touched.
	//
	// Only meaningful alongside useMinTenantRole: true (the default Viewer
	// role cannot create dashboards). Default false.
	// +optional
	ShareUserDashboards bool `json:"shareUserDashboards,omitempty"`

	// GitOpsViewDashboards, when true, pushes GrafanaDashboard CRs annotated
	// "mto.grafana/aggregate-view: true" into the aggregate-view org of every
	// user who qualifies for them, instead of into tenant orgs.
	//
	// Use case: a dashboard that queries the cross-tenant union datasource can
	// only exist inside an aggregate-view org — the union datasource has no
	// counterpart in any tenant org — so today such a dashboard must be built by
	// hand and lives only in Grafana's database. This flag makes it expressible
	// as code.
	//
	// Datasource refs in the CR are written as plain BASE UIDs (e.g. "tempo").
	// The operator resolves each one per recipient: the union datasource when the
	// recipient has two or more in-scope tenants for it, that recipient's own
	// tenant datasource when they have exactly one, and the dashboard is skipped
	// for a user with none. Refs that cannot be resolved withhold the dashboard
	// with a reason rather than shipping a broken panel.
	//
	// An opted-in CR is aggregate-view ONLY: it is excluded from the tenant-org
	// push and from tenant-mirror bundles, so exactly one copy exists per view.
	// Annotating a CR that previously synced to tenant orgs therefore REMOVES its
	// tenant-org dashboards; a GitOpsViewDashboardScopeChanged event is emitted
	// before that deletion.
	//
	// Only inline spec.json is supported. Copies are operator-owned mirrors
	// ("m-g-" UIDs) in a folder named by "mto.grafana/aggregate-view-folder"
	// (default "Platform Dashboards"): author edits propagate, recipients' local
	// edits are overwritten on the next source change, and disabling the flag
	// reaps every copy. Default false.
	// +optional
	GitOpsViewDashboards bool `json:"gitOpsViewDashboards"` // no omitempty: see OperatorConfigReconciler.Reconcile

	// UnionTraceDatasource adds a single cross-tenant Tempo datasource to each
	// aggregated-view org, so a distributed trace can be followed across the
	// tenants in that view. Its X-Scope-OrgID is the pipe-joined set of the
	// tenants mirrored into the view (i.e. the user's own tenants); Tempo
	// merges those partitions on read and returns the full stitched trace.
	//
	// It is access-preserving by construction: an aggregated-view org only
	// contains the user's own tenants, so the union can never reference a
	// tenant the user is not a member of.
	//
	// Requires a synchronized Tempo GrafanaDatasource (type=tempo) carrying an
	// X-Scope-OrgID header. Disabled by default.
	// +optional
	UnionTraceDatasource *UnionTraceDatasourceSpec `json:"unionTraceDatasource,omitempty"`
}

// UnionTraceDatasourceSpec controls the cross-tenant ("all tenants in the
// aggregated view") Tempo datasource. See
// AggregatedViewsSpec.UnionTraceDatasource for behavior.
type UnionTraceDatasourceSpec struct {
	// Enabled turns on the union Tempo datasource in each aggregated-view org.
	// +optional
	Enabled bool `json:"enabled,omitempty"`
}

const (
	DefaultResyncInterval = 30 * time.Second
	MinResyncInterval     = 10 * time.Second
	// AggregatedViewsResyncInterval is the default resync cadence used when
	// AggregatedViews is enabled. New SSO users only appear via polling, so
	// a tighter baseline bounds the worst-case "cold login" latency. Hash
	// caches absorb the extra reconciles when nothing changed.
	AggregatedViewsResyncInterval = 10 * time.Second
	// AggregatedViewsBurstInterval is the requeue cadence used briefly after
	// an event that predicts new logins (CR spec change, tenant added).
	AggregatedViewsBurstInterval = 2 * time.Second
	// AggregatedViewsBurstWindow caps how long burst polling stays active
	// after a triggering event before falling back to the baseline.
	AggregatedViewsBurstWindow = 60 * time.Second
)

// GetResyncInterval returns the configured resync interval, clamped to MinResyncInterval.
// Returns DefaultResyncInterval (30s) when not explicitly set, except when
// AggregatedViews is enabled — in that case the default tightens to
// AggregatedViewsResyncInterval (10s) so new SSO logins are detected quickly.
// An explicit spec.resyncInterval always wins over this default.
func (s *GrafanaSpec) GetResyncInterval() time.Duration {
	if s.ResyncInterval != nil {
		if s.ResyncInterval.Duration < MinResyncInterval {
			return MinResyncInterval
		}
		return s.ResyncInterval.Duration
	}
	if s.AggregatedViews != nil && s.AggregatedViews.Enabled {
		return AggregatedViewsResyncInterval
	}
	return DefaultResyncInterval
}

type StatusDetails struct {
	Tenant       string `json:"tenant,omitempty"`
	Namespace    string `json:"namespace,omitempty"`
	LastSyncTime string `json:"lastSyncTime,omitempty"`
	Error        string `json:"error,omitempty"`
}

type TenantStatus struct {
	TotalTenants int64           `json:"totalTenants,omitempty"`
	Reconciled   int64           `json:"reconciled,omitempty"`
	Failed       int64           `json:"failed,omitempty"`
	Details      []StatusDetails `json:"details,omitempty"`
}

// GrafanaStatus defines the observed state of Grafana Extension.
type GrafanaStatus struct {
	// ObservedGeneration is the most recent generation observed for this Grafana Extension.
	// It corresponds to the Grafana Extension's generation, which is updated on mutation by the API Server.
	//
	// +operator-sdk:csv:customresourcedefinitions:type=status
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Phase represents the current phase of the Grafana Extension.
	//
	// +operator-sdk:csv:customresourcedefinitions:type=status,xDescriptors={"urn:alm:descriptor:io.kubernetes.phase"}
	Phase string `json:"phase,omitempty"`
	// Conditions represent the latest available observations of the Grafana Extension's state.
	//
	// +operator-sdk:csv:customresourcedefinitions:type=status,xDescriptors="urn:alm:descriptor:io.kubernetes.conditions"
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// TenantStatus provides detailed status information for each tenant managed by the Grafana Extension.
	//
	// +operator-sdk:csv:customresourcedefinitions:type=status
	TenantStatus TenantStatus `json:"tenantStatus,omitempty"`
	// ManagedFolderUIDs tracks folder UIDs created by the operator in tenant orgs.
	//
	// +listType=set
	// +operator-sdk:csv:customresourcedefinitions:type=status
	ManagedFolderUIDs []string `json:"managedFolderUIDs,omitempty"`
	// AggregatedViews reports per-user aggregated-view state.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=status
	AggregatedViews []AggregatedViewStatus `json:"aggregatedViews,omitempty"`
	// StrayMirrorTenantOrgs lists tenant orgs that contain mirror-prefixed
	// ("m-") content the operator never writes there — a sign of manual import
	// or an older aggregator version. Reported for visibility only; the operator
	// does not delete it. Bounded by the number of tenant orgs (usually empty).
	//
	// +listType=set
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=status
	StrayMirrorTenantOrgs []string `json:"strayMirrorTenantOrgs,omitempty"`
	// GitOpsViewDashboards reports, per opted-in GrafanaDashboard, how many
	// users received a copy and how many were withheld — the "who got this
	// dashboard?" question answered without reading operator logs. Populated
	// only while spec.aggregatedViews.gitOpsViewDashboards is enabled.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=status
	GitOpsViewDashboards []GitOpsViewDashboardStatus `json:"gitOpsViewDashboards,omitempty"`
	// TenantReaderWarnings lists GrafanaDatasources that need a check while
	// spec.tenantReaders is on, for example an unknown opt-out value or a
	// secure value that every tenant org gets. Fix or accept each one; they
	// do not change Ready. Only the SyncDatasources stage updates the list:
	// while its condition is not True, the list can be out of date. It holds at
	// most 50 entries and an entry that counts the rest.
	// +optional
	// +listType=set
	// +operator-sdk:csv:customresourcedefinitions:type=status
	TenantReaderWarnings []string `json:"tenantReaderWarnings,omitempty"`
}

// GitOpsViewDashboardStatus is the per-dashboard delivery report for one
// opted-in GrafanaDashboard CR.
type GitOpsViewDashboardStatus struct {
	// Name is the GrafanaDashboard CR name.
	Name string `json:"name"`
	// MirrorUID is the deterministic "m-g-" UID its copies carry in every
	// aggregate-view org.
	MirrorUID string `json:"mirrorUID,omitempty"`
	// Received is the number of users whose aggregate view holds a copy.
	Received int `json:"received,omitempty"`
	// Withheld is the number of users for whom the dashboard was deliberately
	// not delivered (an unresolvable ref, or no datasource covering the tenants
	// it needs). Users who are simply outside the dashboard's audience are not
	// counted here.
	Withheld int `json:"withheld,omitempty"`
	// Error is set when the dashboard could not be prepared at all this cycle
	// (unparseable body, non-inline source, no resolvable UID), in which case
	// existing copies are retained rather than deleted.
	Error string `json:"error,omitempty"`
}

// AggregatedViewPhase is the lifecycle state of a single user's aggregated
// view. Kept as a typed string so callers can't pass arbitrary literals.
type AggregatedViewPhase string

const (
	// AggregatedViewPhaseActive — org exists, all content mirrored.
	AggregatedViewPhaseActive AggregatedViewPhase = "Active"
	// AggregatedViewPhasePartialMirror — org exists, some bundle pushes failed.
	// Set on a transient/per-item failure; next reconcile may recover.
	AggregatedViewPhasePartialMirror AggregatedViewPhase = "PartialMirror"
	// AggregatedViewPhaseFailed — terminal failure for this user this cycle
	// (membership resolution, org creation, etc.). No content was pushed.
	AggregatedViewPhaseFailed AggregatedViewPhase = "Failed"
)

// AggregatedViewStatus describes one user's aggregated-view org.
type AggregatedViewStatus struct {
	Login           string              `json:"login"`
	UserID          int64               `json:"userID,omitempty"`
	OrgName         string              `json:"orgName"`
	OrgID           int64               `json:"orgID,omitempty"`
	Tenants         []string            `json:"tenants,omitempty"`
	Phase           AggregatedViewPhase `json:"phase,omitempty"`
	LastSyncTime    string              `json:"lastSyncTime,omitempty"`
	DashboardCount  int                 `json:"dashboardCount,omitempty"`
	DatasourceCount int                 `json:"datasourceCount,omitempty"`
	// SharedDashboardCount is the number of shared-dashboard copies (m-s-)
	// present in this user's aggregate view this cycle. Kept separate from
	// DashboardCount, which retains its tenant-mirror-only meaning.
	SharedDashboardCount int `json:"sharedDashboardCount,omitempty"`
	// SharedAuthoredCount is the number of SHAREABLE dashboards discovered in
	// this user's aggregate view — candidates for propagation. Whether each one
	// actually reaches anybody depends on every colleague's own tenant access,
	// which is evaluated per recipient; a candidate with zero qualifying
	// recipients still counts here.
	SharedAuthoredCount int `json:"sharedAuthoredCount,omitempty"`
	// SharedWithheld lists (bounded to 5, sorted) this author's dashboards
	// that were NOT propagated, as "<title-or-UID>: <reason>" — e.g. an
	// unresolvable datasource ref or a library panel. Overflow is noted as
	// "+N more (see logs)".
	SharedWithheld []string `json:"sharedWithheld,omitempty"`
	// GitOpsViewCount is the number of GitOps-defined view dashboard copies
	// (m-g-) present in this user's aggregate view this cycle. Kept separate
	// from DashboardCount, which retains its tenant-mirror-only meaning.
	GitOpsViewCount int `json:"gitOpsViewCount,omitempty"`
	// GitOpsViewWithheld lists (bounded to 5, sorted) opted-in dashboards NOT
	// delivered to this user, as "<title-or-name>: <reason>" — e.g. an
	// unresolvable datasource ref, or two or more required tenants with no union
	// datasource to cover them. Overflow is noted as "+N more (see logs)".
	GitOpsViewWithheld []string `json:"gitOpsViewWithheld,omitempty"`
	// GitOpsViewScopes reports the EFFECTIVE tenant set behind each delivered
	// copy, as "<title-or-name>: <tenant>|<tenant>". It exists because narrowing
	// is otherwise invisible: a user holding three tenants who receives a
	// dashboard whose datasource serves two gets a correct but narrower
	// dashboard, and nothing else would tell them the third tenant's data is
	// absent. Bounded and summarized like GitOpsViewWithheld.
	GitOpsViewScopes []string `json:"gitOpsViewScopes,omitempty"`
	Error            string   `json:"error,omitempty"`
}

// Grafana is the Schema for the Grafana Extensions API.
// +operator-sdk:csv:customresourcedefinitions:displayName="Grafana Extension"
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
type Grafana struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   GrafanaSpec   `json:"spec,omitempty"`
	Status GrafanaStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// GrafanaList contains a list of Grafana Extension.
type GrafanaList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []Grafana `json:"items"`
}

func init() {
	SchemeBuilder.Register(&Grafana{}, &GrafanaList{})
}
