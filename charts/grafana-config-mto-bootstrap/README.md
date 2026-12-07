# `grafana-config-mto-bootstrap`

Gives every Multi-Tenant Operator `Tenant` its own Grafana organization,
sign-in mapping, data sources and shared dashboards. The chart only renders
resources; [`grafana-config-operator`](https://github.com/stakater-ab/grafana-config-operator)
turns them into Grafana objects, and
[template-operator-v2](https://github.com/stakater-ab/template-operator-v2)
renders them per tenant.

Install it once, into the namespace of the upstream `grafana-operator` `Grafana`
resource:

```bash
helm upgrade --install grafana-config-mto charts/grafana-config-mto-bootstrap \
  --namespace observability -f my-values.yaml
```

## Requirements

- `grafana-config-operator`, with its CRDs, at a version that has
  `GrafanaOrgDashboard.spec.aggregatedViewOnly` (its PR #8) when
  `aggregatedViews.gitOpsViewDashboards` is on. An older CRD drops the field,
  and a view-only dashboard then goes into every tenant organization.
- template-operator-v2 with PR #91 (no finalizer on rendered resources) — a
  build from `main` until a release contains it. `values.yaml`
  `templateOperator` names its ServiceAccount.
- The Multi-Tenant Operator `Tenant` CRD (`tenantoperator.stakater.com/v1beta3`).
- `grafana-operator` v5.26 and Kubernetes 1.31 or later: its `GrafanaDashboard`
  CRD doesn't install on Kubernetes 1.29.
- The OAuth client secret in a Secret in this namespace (`sso.clientSecretRef`).

## What it renders

| From | What |
|---|---|
| every `Tenant` | `GrafanaOrganization <tenant>`, labelled `stakater.com/tenant: <tenant>`; ConfigMap `grafana-tenant-<tenant>` with the tenant header value |
| every `Tenant` × eligible upstream `GrafanaDatasource` | `GrafanaOrgDatasource <datasource>-<tenant>-<hash>` (the hash keeps `tempo-eu` in `dev` apart from `tempo` in `eu-dev`): same UID in every organization, the tenant in the `X-Scope-OrgID` header slot, the Loki path's last segment replaced by the tenant |
| all `Tenant`s | one `GrafanaSSOSettings`: `org_mapping` from the role patterns, an exact server-admin match |
| every eligible upstream `GrafanaDashboard` | `GrafanaOrgDashboard <dashboard>`, selecting the tenants' organizations, in its folder |
| every folder those dashboards go into | `GrafanaOrgFolder`: `folder-<name>` for an upstream `GrafanaFolder` (`folderRef`), `folder-uid-<hash>` for a `folderUID` (title read from the main organization), `default-folder` for the rest; made in the tenants its dashboards go to, with `dashboards.folderPermissions` (Viewer View, Editor Edit) |

An upstream data source or dashboard is eligible when it is in this namespace
with `allowCrossNamespaceImport: true`. With `scaffolding: OnAnnotation`,
`mto.grafana/disabled: "true"` skips it and `mto.grafana/tenant: "a,b"` limits
it to those tenants. A dashboard goes into its upstream folder, as today:
`spec.folderUID`, else `spec.folderRef` when that `GrafanaFolder` exists in
this namespace, else a "Default" folder whose UID in each organization is
today's `org-<id>-default`, so existing folders are kept, not duplicated.
With `aggregatedViews.gitOpsViewDashboards`, a dashboard with
`mto.grafana/aggregate-view: "true"` never goes to tenant organizations (see
below); without it, it is placed like any other, as today. A data source needs a
`jsonData.httpHeaderName<N>: X-Scope-OrgID` slot.

## How it works

Two Template Operator `gotemplate` Templates (`files/parent.tpl`,
`files/tenant.tpl`) and one parent `TemplateInstance`. The parent lists every
`Tenant`, upstream dashboard and upstream folder and renders the sign-in
settings, the shared dashboards and their folders, and one child
`TemplateInstance` per tenant, `grafana-config-mto-tenant-<tenant>` (a name over 63
characters is cut to 56 and ends in a hash of the tenant, because Template
Operator copies it into a label); the child lists the upstream data sources
and renders that tenant's organization and data sources.
`sync.mode` is `revert`: `off` would freeze each instance after its first apply.
Template Operator renders with `missingkey=error`, so the templates read every
field of a listed object with `get`: an object without annotations, `spec` or
`jsonData` is skipped or rendered, never a failed render for every tenant.
`make test-chart` renders both templates the way Template Operator v2 does
(needs `helm`).

Role patterns are translated with Sprig, not executed: `{{ .Tenant }}`,
`{{ .Role }}`, `{{ .Tenant | upper }}`, `{{ .Tenant | lower }}`, and `||`
between alternatives. Any other template syntax fails the render.
A pattern's `role` is the role in the tenant's organization: `admin`,
`editor`, `viewer` or `none`, as the current extension names them, in any
case. `grafanaadmin` is accepted too. It is no role of an organization: the
current extension writes `GrafanaAdmin` into `org_mapping` and Grafana then
gives Viewer, so the chart writes `Viewer` and the install notes warn. Any
other role fails `helm install`. Server admins come from
`sso.serverAdminGroups`. `helm template` and GitOps tools do not show the
notes, so check the role there yourself. One difference from today: when two
patterns give one group in one tenant, `sso.onDuplicate` compares
`grafanaadmin` as Viewer; the current extension ranks it above Admin.
`sso.onDuplicate` (highest, lowest, deny), `sso.fallbackRole` (deny, allow,
viewer, editor, admin) and `aggregatedViews.folderPrefix` (only
`{{ .Tenant }}`) are checked at install: a typo fails `helm install` instead
of becoming another setting.

`sso.settings.scopes` is enforced, not a default. A fresh Grafana reports its
built-in `user:email` scope, which counts as a value, so a default would
never be written, and an OpenID Connect provider then refuses the sign-in.

## Aggregated views

With `aggregatedViews.enabled`, the parent renders one
`GrafanaAggregatedView`, with today's settings: everyone with a tenant gets an
organization `Aggregate View — <login>` showing all their tenants, as Viewer
(or the lowest of their tenant roles with `useMinTenantRole`), one top folder
per tenant titled by `folderPrefix`, and with `unionTraceDatasource.enabled`
one Tempo data source that searches all their tenants. The operator must run
with `--enable-aggregated-views`; it knows organizations and logins, not
tenants.

Each tenant's folders show as sub-folders of its top folder (every depth
flattened, as today); dashboards in a tenant's "Default" folder go straight
into the top folder. The options, all off by default, as today:

| Value | What it does |
|---|---|
| `mirrorManualDashboards` | Also mirrors dashboards made by hand in tenant organizations. A dashboard resource wins its UID. |
| `shareUserDashboards` | Copies a dashboard someone makes in their view into the views of colleagues who may read every tenant it reads, in a folder `Shared — <login>`. One that reads something they can't, uses a library panel, or a variable that is no data source variable is withheld; the author's status says why. |
| `gitOpsViewDashboards` | Upstream dashboards annotated `mto.grafana/aggregate-view: "true"` go only into views, in a folder named by `mto.grafana/aggregate-view-folder` (default "Platform Dashboards"). Each reader's copy reads their own tenant's data source, or their union data source when the dashboard's tenants give them two or more; a reference they can't read withholds the whole dashboard. `mto.grafana/tenant` and `mto.grafana/disabled` still decide whose views get it. A dashboard whose folder annotation is longer than 189 bytes is left out: Grafana refuses such a folder title. |

A person who leaves every tenant loses their view's mirrors at once; the view
itself goes after `aggregatedViews.deletionGracePeriod` (default `5m`; checked
at install, from `"0s"` to `"720h"`), unless it holds a dashboard they made by
hand. A disabled user's view is kept as it is. Turning the feature off keeps
every view (`deletionPolicy: Retain`).

## Deleting a tenant

Each `GrafanaOrganization` renders with `organizations.deletionPolicy`
(default `Delete`) and `organizations.deletionGracePeriod` (default `5m`; the
kind demo uses `1m`). When a tenant goes, its data sources go at once; its
organization, with everything in it, goes after the grace, unless the tenant
comes back first (then it keeps its ID and content). The operator never waits
less than its `--min-purge-grace` (default `1m`), and its purge record shows
what waits (`kubectl -n <operator namespace> get configmap -l
grafana.stakater.com/purge-record -o yaml`).

There is no hold on a mass deletion: deleting the parent TemplateInstance or a
Template deletes every tenant's organization after the grace. So `helm
uninstall` leaves the two Templates and the parent TemplateInstance in place
(`helm.sh/resource-policy: keep`); delete them by hand only to remove every
tenant's organization. To stop all purges of a Grafana at once, annotate its
purge record with `grafana.stakater.com/pause-purges=true`. An entry that stays
paused (or failing) more than an hour past its due time is dropped and its
organization kept; the record and a `PurgeRefused` event say so. To cancel one
purge, bring its tenant back (or claim the organization); don't edit entries.

The values are checked at install: `deletionPolicy` must be `Retain` or
`Delete` (an empty or null value is refused, never read as `Delete`), and
`deletionGracePeriod` a quoted Go duration from `"0s"` to `"720h"`.

## Switching from the current extension

On a cluster that runs the current extension, use the scripts in
[`hack/grafana-config-demo`](../../hack/grafana-config-demo/README.md). They
stop the current extension, rename its clashing data sources, install the
operator and this chart, and roll it all back again.

Known differences from the current extension:

- **No OLM bundle.** The current extension has an OLM bundle and catalog. The
  operator and this chart install with Helm only in this first version, so an
  install through OperatorHub changes to a Helm install.

### The sign-in Secret

The current extension reads every sign-in value from one Secret
(`sso.secretRef`). This chart reads only the client secret from a Secret. All
other values are chart values, because they are not confidential: the browser
shows them in each sign-in.

1. Keep the old Secret, in the namespace of this release, and point the chart
   at its key:
   `sso.clientSecretRef: {name: <the old Secret>, key: clientSecret}`. A
   change of that key is applied on the next pass.
2. Move the other keys into the chart values, as this table shows.
3. After the move, the chart reads no other key of the old Secret. A change
   of one of them has no effect.
4. Sign-in is on by default (`sso.enabled: true`). The current extension has
   it off when `sso` is not set.

| Key in the old Secret | In this chart |
|---|---|
| `clientSecret` | Stays in the Secret: `sso.clientSecretRef` |
| `clientId` | `sso.settings.clientId` |
| `issuer` | No value. Write the three URLs in full |
| `authUrl`, `tokenUrl`, `apiUrl` | `sso.settings.authUrl`, `.tokenUrl`, `.apiUrl`. The current extension fills an empty one with `<issuer>/dex/auth`, `/dex/token` and `/dex/api` |
| `scope` | `sso.settings.scopes`. It must hold `openid email profile groups`. The old default also has `offline_access`; add it if the provider needs it for refresh tokens |
| `roleAttributeName`, `orgAttributeName` | `sso.attributePath`, one value for both (default `groups`) |
| `emailAttributePath`, `loginAttributePath`, `nameAttributePath` | `sso.defaultSettings`, written only when Grafana has no value, as today. The default of `loginAttributePath` is `email` here and `preferred_username` in the current extension; a Grafana that has a value keeps it |
| `redirectUri` | No value. The current extension requires the key but does not send it to Grafana. Grafana makes the redirect address from its own `root_url`: `<root_url>/login/generic_oauth` |
| `idTokenAttributeName`, `emailAttributeName` | No value. The current extension does not send them to Grafana. To set them, use the same names under `sso.settings` |

Differences from the current extension: `sso.settings.scopes` is written on
every pass, where the current extension writes the scopes only when Grafana
has none. The login button text of a new Grafana is `OAuth`
(`sso.defaultSettings.name`), not `Sign in with OAuth2`.

## Deleted dashboards and folders

With `dashboards.deletionPolicy: Delete` (the default), the tenant
organizations follow the upstream resources, as with the current extension:

- When an upstream `GrafanaDashboard` is deleted, its copies are removed from
  every tenant organization.
- When a dashboard no longer goes to a tenant (its `mto.grafana/tenant` list
  changed, or it got `mto.grafana/disabled`), the copy is removed from that
  tenant's organization.
- A folder that no dashboard of the chart uses any more is removed only when
  it is empty. A folder that holds a dashboard made by hand stays.
- `dashboards.enabled: false` removes every copy, and each folder that is
  then empty.
- A tenant that is deleted keeps the content of its organization, when
  `organizations.deletionPolicy` keeps the organization.
- `helm uninstall` keeps the parent TemplateInstance, so it removes nothing.

`Retain` keeps the copies and the folders in Grafana.

`grafana.name` can't change for an installed release: the operator refuses a
new `instanceRef` on a dashboard or a folder resource. Uninstall the chart
and install it again for another Grafana.

Earlier versions of this chart kept the copies. An upgrade changes that to
`Delete`, also with `--reuse-values`; set `dashboards.deletionPolicy: Retain`
to keep the earlier behaviour. This needs the
`deletionPolicy` field of `GrafanaOrgDashboard` and `GrafanaOrgFolder` in
grafana-config-operator. Update the operator's CRDs before this chart
version: with an older CRD the API server refuses the field, and Template
Operator applies nothing of the parent instance.

## Not yet

Nested folders in tenant organizations, per-tenant reader tokens, secure values of
upstream data sources, the per-tenant chart over OCI.
