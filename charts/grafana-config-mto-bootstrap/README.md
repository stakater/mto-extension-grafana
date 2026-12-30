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
  `aggregatedViews.gitOpsViewDashboards` is on. With an older CRD the API
  server refuses the field, and Template Operator applies nothing of the
  parent instance until the CRD is updated. Update the operator's CRDs first.
- `grafana-config-operator`'s CRDs with
  `GrafanaOrgDatasource.spec.grafanaDatasourceRef` (its PR #12), installed
  before this chart: see "Secure values of upstream data sources".
- template-operator-v2 with PR #91 (no finalizer on rendered resources) — a
  build from `main` until a release contains it. `values.yaml`
  `templateOperator` names its ServiceAccount.
- The Multi-Tenant Operator `Tenant` CRD (`tenantoperator.stakater.com/v1beta3`).
- `grafana-operator` v5.26 and Kubernetes 1.31 or later: its `GrafanaDashboard`
  CRD doesn't install on Kubernetes 1.29.
- The upstream `Grafana` resource with `spec.client.headers` set to
  `X-Grafana-Org-Id: "1"`: see "Keep the upstream content in the main
  organization".
- The OAuth client secret in a Secret in this namespace (`sso.clientSecretRef`).

## Keep the upstream content in the main organization

The chart expects the upstream dashboards, folders and data sources in the
main organization. `grafana-operator` signs in to Grafana as the admin user and
names no organization, so Grafana writes into the admin user's current
organization. When someone signs in as that user and switches to a tenant's
organization, the next sync of `grafana-operator` writes all upstream content
into that organization. The tenant then sees dashboards meant for other
tenants, and data sources that point at the upstream targets.
`grafana-config-operator` puts back the tenant's own copy of a data source
within seconds, until the next sync overwrites it again. A data source that the
tenant has no copy of stays.

Give `grafana-operator` the organization in a header:

```yaml
apiVersion: grafana.integreatly.org/v1beta1
kind: Grafana
spec:
  client:
    headers:
      X-Grafana-Org-Id: "1"
```

The header changes nobody's current organization, so the admin user can still
switch organization in the UI. Header names are case-insensitive, so every
spelling of it in `spec.client.headers` must say `"1"`. Set it where the
`Grafana` resource comes from, such as Git or Helm values: a GitOps tool
reverts a change made with `kubectl patch`. The chart doesn't check the header. A Helm
`lookup` returns nothing under Argo CD, and a refused one stops the install.
`hack/grafana-config-demo/preflight.sh` reports a missing or wrong header as a
blocker.

If it already happened, set the header first: until then each sync writes the
copies again. `grafana-operator` does not remove what it wrote into the
tenant's organization. Where the tenant has its own copy, with the same UID,
`grafana-operator` overwrote that copy. `grafana-config-operator` puts back a
data source, but not a dashboard: it pushes a dashboard again only when the
dashboard changes or is missing. An overwritten dashboard has the UID of an
upstream dashboard, but not the chart's `dashboards.tags`
(`mto-grafana-managed` by default). Delete it, and `grafana-config-operator`
pushes the tenant's copy again at its next pass (30 seconds by default). Don't
delete a dashboard only because it doesn't have the tag: the dashboards that
the tenant's users made don't have it either. Also delete by hand what the
tenant has no copy of:

- dashboards, folders and data sources meant for other tenants;
- everything else that `grafana-operator` syncs: alert rules, contact points,
  notification policies, notification templates, mute timings, silences,
  library panels and service accounts.

Don't delete a folder that the tenant has a copy of: it can hold dashboards
that the tenant's users made. Deleting a folder deletes the dashboards in it.
A notification policy replaces the organization's whole policy tree, and a
silence mutes the tenant's alerts, so set the tenant's alerting up again. Treat
as exposed every token of a leaked service account, and every secret that a
leaked data source or contact point held: an Admin of that organization can
change its URL and so send the secret elsewhere. A dashboard that is the
upstream home dashboard also became the organization's home dashboard.

## What it renders

| From | What |
|---|---|
| every `Tenant` | `GrafanaOrganization <tenant>`, labelled `stakater.com/tenant: <tenant>`; ConfigMap `grafana-tenant-<tenant>` with the tenant header value; with `datasources.readerTokens`, ServiceAccount `grafana-reader-<tenant>` |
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

## Secure values of upstream data sources

A tenant's copy of an upstream `GrafanaDatasource` gets that data source's
secure values, as grafana-operator computes them and as the current extension
copies them:

- its inline `secureJsonData`;
- its `valuesFrom`: the value of a Secret or ConfigMap key replaces `${KEY}`
  or `$KEY` in the target field (`secureJsonData.<key>`, `jsonData.<key>`,
  `url`, `user`, `basicAuthUser` or `database`).

The chart copies no secret. It names the upstream data source in the copy
(`grafanaDatasourceRef`), and `grafana-config-operator` reads the values from
it and from its Secrets, which are in this namespace.

This needs the CRDs of `grafana-config-operator` with `grafanaDatasourceRef`
(its PR #12). Install them before this chart version. An older CRD doesn't
know the field, and Template Operator's server-side apply then refuses the
copy (`field not declared in schema`). Template Operator checks every
resource of a tenant before it applies one, so it applies nothing of that
tenant until the CRD is there. What the tenant has already stays. Only a
tenant that gets a copy of an upstream data source with `secureJsonData` or
`valuesFrom` is held up. An older operator with the new CRD ignores the field,
and the copies have no upstream secure values.

The tenant header, and the reader token when it is on, win over an upstream
value in the same header slot.

Limits:

- A Loki data source whose `valuesFrom` has the target `url` gets no copy. The
  tenant replaces the last path segment of the final `url`, and the chart
  can't know that `url`. The current extension makes such a copy.
- A target `name`, `type`, `uid`, `access`, or a nested `jsonData` path is
  not supported: the copy reports `InvalidSpec` and is not written.
- A key with an empty value is `CredentialsMissing`.
- A change of the upstream data source's Secret or ConfigMap reaches Grafana
  within the operator's resync interval, not at once. A copy that is not
  `Ready` looks again after one minute (`CredentialsMissing`) or five minutes
  (`SourceNotFound`, `InvalidSpec`).

## One reader token per tenant

With `datasources.readerTokens.enabled: true`, every tenant gets its own
ServiceAccount, `grafana-reader-<tenant>`, in this namespace. Each data source
of the tenant then sends `Authorization: Bearer <token>`, with a short-lived
token of that ServiceAccount. No two tenants hold the same token. A gateway
that checks tokens can so refuse a data source whose tenant header someone
changed to another tenant.

```yaml
datasources:
  readerTokens:
    enabled: true
    audience: mto-gateways     # the audience the gateways check
    expirationSeconds: 3600    # 600 to 86400; a new token after 80% of it
```

What it needs:

- `grafana-config-operator` with `valuesFrom.serviceAccountToken` (its PR
  #11), running with `--allowed-token-audiences=<audience>`. Without the flag
  the operator makes no token, and the tenant's data sources report
  `CredentialsMissing` and are not written.
- The gateways must allow each reader to read its own tenant only. This chart
  doesn't render that RBAC: it belongs to the gateways.

The token goes into the header slot that already names `Authorization`, or
into the first free slot. Grafana reads the slots `httpHeaderName1`, `2`, `3`
and stops at the first one that is missing, so a gap is filled first.
`datasources.tenantHeader` can't be `Authorization` with reader tokens: the
install fails.

In an aggregated view, the copy of a tenant's data source carries that
tenant's token. The union data source reads several tenants, so it carries no
token: a gateway that requires a token refuses it.

Template Operator may list ServiceAccounts in the cluster and write them in
this namespace, also with reader tokens off. It keeps listing a kind that it
rendered once, and needs the rights to delete the readers again.

Turning reader tokens off deletes the reader ServiceAccounts, and the API
server then refuses their tokens. `grafana-config-operator` keeps what a
resource no longer names: each data source in Grafana keeps the
`Authorization` header name and the last token until someone removes them
there. A gateway that still checks tokens refuses that token.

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

Nested folders in tenant organizations, the per-tenant chart over OCI.
