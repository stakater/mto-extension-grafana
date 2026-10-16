# MTO Extension Grafana - User Guide

This guide covers the requirements for deploying GrafanaDatasource and GrafanaDashboard CRs with the MTO Extension Grafana operator.

## Namespace Requirement

All GrafanaDatasource and GrafanaDashboard CRs **must** be deployed in the same namespace as `spec.server.namespace` of the Grafana Extension CR. CRs in other namespaces are not managed by the operator.

---

## GrafanaDatasource

### Required Fields

| Field | Description |
|-------|-------------|
| `spec.allowCrossNamespaceImport` | Must be `true` |
| `spec.datasource.uid` | Must be non-empty. Keep it short (max 20 characters recommended) |
| `spec.datasource.type` | Datasource type (e.g., `prometheus`, `loki`) |
| `jsonData.httpHeaderName<N>` | Must include an entry with value `"X-Scope-OrgID"` |

The datasource must also have the status condition `DatasourceSynchronized=True` set by the Grafana Operator before MTO will sync it.

### UID Rules

- Must be non-empty and unique across all GrafanaDatasource CRs
- Keep it short (max 20 characters recommended)
- Duplicate UIDs across CRs will result in an error on the newer CR

### Tenant Header

Every datasource must define the `X-Scope-OrgID` header in `jsonData`. The operator uses this header to inject the tenant name. Without it, the datasource will fail to sync.

```yaml
spec:
  datasource:
    jsonData:
      httpHeaderName1: "Authorization"
      httpHeaderName2: "X-Scope-OrgID"    # Required
    secureJsonData:
      httpHeaderValue1: "Bearer ${token}"
      # httpHeaderValue2 is set automatically by the operator to the tenant name
```

For Loki datasources, the operator also adjusts the base URL path to include the tenant name.

### Annotations

Use annotations on the CR to control which tenants the datasource is synced to. The following table applies when the scaffolding mode is `OnAnnotation` (the default):

| Annotation | Effect |
|------------|--------|
| `mto.grafana/tenant: "tenant-a,tenant-b"` | Sync only to the listed tenants (comma-separated, case-insensitive) |
| `mto.grafana/disabled: "true"` | Skip this datasource entirely, do not sync to any tenant |
| `mto.grafana/aggregate-view: "true"` | *(dashboards only)* Push to aggregated views instead of tenant orgs — see [aggregated-views.md](aggregated-views.md#aggregate-view-dashboards-as-code) |
| `mto.grafana/aggregate-view-folder: "FinOps"` | *(dashboards only)* Folder title for an aggregate-view dashboard; defaults to `Platform Dashboards` |
| `mto.grafana/tenant-reader: "disabled"` | *(datasources only)* Keep the token from the CR in every tenant's copy when tenant reader tokens are on — see [Tenant Reader Tokens](#tenant-reader-tokens). This annotation applies in every scaffolding mode |
| *(no annotation)* | Datasource is synced to **all** tenants |

In `Always` mode, annotations are ignored and all datasources sync to all tenants regardless of annotations.

If you deploy a GrafanaDatasource in the same namespace as the Grafana Extension but do **not** want MTO to manage it, set `spec.allowCrossNamespaceImport: false` and omit the tenant annotation. The operator skips any datasource that does not have `allowCrossNamespaceImport` set to `true`.

### Lifecycle

The CR is the **source of truth**. The operator syncs the CR content to Grafana on every reconcile cycle.

- **Create CR**: Datasource is synced to the applicable tenant organizations
- **Update via CR (kubectl edit / GitOps)**: Changes are applied to Grafana on the next reconcile
- **Update via Grafana UI**: Changes are saved immediately but will be overwritten by the CR on the next reconcile
- **Delete CR**: Datasource is removed from all tenant organizations on the next reconcile

### Example

```yaml
apiVersion: grafana.integreatly.org/v1beta1
kind: GrafanaDatasource
metadata:
  name: loki-datasource
  namespace: telemetry        # Must match spec.server.namespace
  annotations:
    mto.grafana/tenant: "tenant-a,tenant-b"
spec:
  allowCrossNamespaceImport: true
  resyncPeriod: 10m
  valuesFrom:
    - targetPath: "secureJsonData.httpHeaderValue1"
      valueFrom:
        secretKeyRef:
          name: grafana-auth-token
          key: token
  datasource:
    uid: loki-ds               # Required, keep short
    name: Loki
    type: loki
    access: proxy
    url: https://loki-gateway:8080/api/logs/v1/application/
    jsonData:
      httpHeaderName1: "Authorization"
      httpHeaderName2: "X-Scope-OrgID"
    secureJsonData:
      httpHeaderValue1: "Bearer ${token}"
```

---

## GrafanaDashboard

### Required Fields

| Field | Description |
|-------|-------------|
| `spec.allowCrossNamespaceImport` | Must be `true` |
| `spec.json` | Valid Grafana dashboard JSON |
| Dashboard UID | Set via `spec.customUID` or `"uid"` field in the JSON (at least one required) |

The dashboard must also have the status condition `DashboardSynchronized=True` set by the Grafana Operator.

### UID Rules

- Every dashboard **must** have a UID, either via `spec.customUID` or the `"uid"` field in the JSON body
- `spec.customUID` takes priority over JSON `uid`
- Dashboards without a UID will be rejected with an error

### Folder Placement

| Option | Description |
|--------|-------------|
| `spec.folderRef` **(recommended)** | Reference a GrafanaFolder CR by name (must be in the same namespace). The Grafana Operator creates the folder in the main org, then the extension replicates it with the correct title into each tenant org automatically. |
| `spec.folderUID` | Use a specific folder UID directly. A GrafanaFolder CR with a matching `spec.customUID` must exist so the Grafana Operator can sync the dashboard. The extension resolves the folder title from the main org and replicates it into tenant orgs. |
| Neither | Dashboard is placed in a per-org default folder named "Default". |

Both `folderRef` and `folderUID` require a GrafanaFolder CR — the Grafana Operator
will not set `DashboardSynchronized=True` until the referenced folder exists. The
extension creates the folder (with its title) in a tenant org only when a dashboard
referencing that folder is synced to that org.

> **Tip:** Prefer `spec.folderRef` — it references the GrafanaFolder CR by name, making
> the dependency explicit. With `spec.folderUID` the link is implicit (matched by UID),
> which is harder to trace in large deployments.

### Datasource UID Rewriting

The operator automatically rewrites datasource references in dashboard panels, targets, and templating variables to point to the correct tenant-scoped datasource.

Datasource references must use the object format:

```json
{
  "datasource": {
    "type": "loki",
    "uid": "loki-ds"
  }
}
```

**Best practice**: Use the same base UID in your dashboard JSON as the `spec.datasource.uid` of your GrafanaDatasource CR. When UIDs match, the operator resolves the reference directly — no ambiguity.

If the UID in the dashboard doesn't match any managed datasource, the operator falls back to matching by `type`. This fallback only works when exactly one managed datasource of that type exists. If multiple datasources share the same type, the operator cannot determine which one to use and leaves the reference unchanged.

String references like `"-- Grafana --"` or `"${DS_...}"` are left unchanged.

### Lifecycle

The CR is the **source of truth**. The operator detects changes by comparing a hash of the dashboard content. Unchanged dashboards are not re-pushed to Grafana, so users viewing a dashboard will not experience page reloads.

- **Create CR**: Dashboard is synced to the applicable tenant organizations
- **Update via CR (kubectl edit / GitOps)**: Changes are applied to Grafana on the next reconcile
- **Update via Grafana UI**: Changes are saved immediately. Because the operator only pushes when the CR content changes, UI edits will persist until the next CR update, operator pod restart, or until the dashboard is deleted from the Grafana UI (which triggers re-creation). If you want to experiment in the UI, duplicate the dashboard and work on the copy. When satisfied, update the CR
- **Delete CR**: Dashboard is removed from all tenant organizations on the next reconcile

### Example

```yaml
apiVersion: grafana.integreatly.org/v1beta1
kind: GrafanaDashboard
metadata:
  name: loki-dashboard
  namespace: telemetry        # Must match spec.server.namespace
  annotations:
    mto.grafana/tenant: "tenant-a,tenant-b"
spec:
  allowCrossNamespaceImport: true
  resyncPeriod: 10m
  json: |
    {
      "uid": "loki-dashboard",
      "title": "Loki Dashboard",
      "editable": true,
      "panels": [
        {
          "title": "Log Volume",
          "type": "timeseries",
          "datasource": {
            "type": "loki",
            "uid": "loki-ds"
          },
          "targets": [
            {
              "datasource": {
                "type": "loki",
                "uid": "loki-ds"
              },
              "expr": "sum(rate({job=\"app\"}[5m]))"
            }
          ]
        }
      ]
    }
```

---

## Scaffolding Annotations

Control which tenants receive a datasource or dashboard using annotations on the CR. The following table applies when the scaffolding mode is `OnAnnotation` (the default):

| Annotation | Effect |
|------------|--------|
| `mto.grafana/tenant: "tenant-a,tenant-b"` | Sync only to the listed tenants (comma-separated, case-insensitive) |
| `mto.grafana/disabled: "true"` | Skip this resource entirely, do not sync to any tenant |
| *(no annotation)* | Resource is synced to **all** tenants |

In `Always` mode, annotations are ignored and all resources sync to all tenants regardless of annotations.

The annotation keys can be customized via `spec.scaffolding.annotations` on the Grafana Extension CR.

---

## Tenant Reader Tokens

Tenant owners are Grafana org Admins. An org Admin can edit a data source in their org: the URL, the headers, everything except reading back secure values. If every tenant's data source carries the same shared token, an org Admin can point it at another tenant and read that tenant's data.

With `spec.tenantReaders.enabled: true`, each tenant's data sources get a token that reads only that tenant. The gateways ([`mto-loki-gateway`](https://github.com/stakater-ab/mto-loki-gateway), [`mto-mimir-gateway`](https://github.com/stakater-ab/mto-mimir-gateway)) in `AUTHZ_MODE=rbac` refuse that token for any other tenant (403). The setting is off by default. When it is off, the data sources do not change.

```yaml
apiVersion: telemetry.tenantoperator.stakater.com/v1alpha1
kind: Grafana
spec:
  tenantReaders:
    enabled: true
```

### The reader objects

The tenant-readers chart ([`charts/mto-extension-grafana-tenant-readers`](../charts/mto-extension-grafana-tenant-readers/README.md)) creates the reader identity of each tenant through template-operator-v2 (TO v2), in the same way as the OpenBao extension. The operator creates only the token Secret.

| Object | Name | Created by |
|--------|------|------------|
| ClusterRole, with `get` on that tenant only | `mto-grafana-reader-<tenant>` | the chart, through TO v2 |
| ServiceAccount, in the operator namespace | `grafana-reader-<tenant>` | the chart, through TO v2 |
| ClusterRoleBinding, subject: the ServiceAccount | `mto-grafana-reader-<tenant>` | the chart, through TO v2 |
| Secret, type `kubernetes.io/service-account-token` | `grafana-reader-<tenant>-token` | the operator |

TO v2 creates the objects of a new tenant, deletes the objects of a deleted tenant, and puts back a hand edit of a field that it rendered. The chart's admission policy (on by default, `admissionPolicy.enabled`) refuses every other user's create or update of a reader role or binding. A delete passes: that tenant then fails closed until TO v2 creates the object again. The chart README describes the permissions that TO v2 gets, and the policy.

The operator looks for the ServiceAccount `grafana-reader-<tenant>` in its own namespace, where tenant owners cannot create tokens. When the ServiceAccount exists, the operator creates its token Secret, waits up to 5 seconds until Kubernetes fills it, and uses the token. The operator watches these ServiceAccounts, so a new tenant gets its token a few seconds after TO v2 creates the ServiceAccount. Kubernetes deletes the token Secret together with its ServiceAccount.

The operator reads and changes only token Secrets with its labels (`app.kubernetes.io/managed-by=mto-extension-grafana`, `app.kubernetes.io/component=tenant-reader`). A Secret with the same name but without these labels (made by hand, or with its labels removed) stops the reader of that tenant, and the `TenantReaders` condition says so. The operator replaces a token Secret that has the wrong type, belongs to another ServiceAccount, or belongs to a deleted ServiceAccount with the same name.

When you turn the setting off, the operator keeps the token Secrets, so a token that is already in a data source stays valid.

The default rules in the chart match the gateways' default flags:

| Backend | `apiGroups` | `resources` | `resourceNames` |
|---------|-----------|-----------|---------------|
| Loki | `loki.grafana.com` | `logs` | `<tenant>` |
| Mimir | `mimir.grafana.com` | `metrics` | `<tenant>` |
| Tempo (native gateway, OpenShift mode) | `tempo.grafana.com` | `<tenant>` | `traces` |

If you run a gateway with other `RBAC_API_GROUP` or `RBAC_RESOURCE_NAME` values, set `rules` in the chart values. The chart README gives the rules for a valid rule.

The operator finds its namespace from the `POD_NAMESPACE` environment variable, or else from its ServiceAccount. When you run it outside a cluster (`make run`), set `POD_NAMESPACE`. The chart value `operatorNamespace` must be the same namespace.

### Permissions of the operator

The setting needs no permission that the operator does not already have: it reads ServiceAccounts and creates Secrets in its own namespace. TO v2 holds the RBAC permissions.

### What changes in the data sources

- **Token:** every header slot named `Authorization` (`jsonData.httpHeaderName<N>`) gets `Bearer <tenant token>`. This applies to tenant orgs and to aggregated-view mirrors.
- **Shared token:** the extension does not read the `valuesFrom` entry that fills that slot. The Grafana Operator still reads it: if its Secret is missing, the Grafana Operator marks the CR as not synchronized, and the extension then skips the CR. Step 4 of the rollout removes the entry first for this reason.
- **New token Secret:** Kubernetes fills a new token Secret within about a second. The operator waits up to 5 seconds for it.
- **No token:** if a tenant has no token, for example because TO v2 has not created its ServiceAccount yet, the operator writes that tenant's data sources with an empty `Authorization` value. A shared token stored from before is then removed, and that tenant's reads get 401. The `TenantReaders` condition is `False`, `Ready` is `False` with reason `Error`, the phase is `Failed`, and `status.tenantStatus` shows the cause under `TenantReaders:`. The other stages still run. This differs when the whole `TenantReaders` stage fails (the operator namespace is unknown, or the list of the tenants or the reader objects fails): the reconcile then stops, so that a short API failure cannot remove every tenant's token. While the stage fails, `SyncDatasources` and `AggregatedViews` do not run: the copies keep their current values (on the first enable, that is still the shared token), and aggregated views keep their mirrors, also the mirrors of a tenant that a user has left. Fix the cause shown in the `TenantReaders` condition.
- **Skipped data source:** the operator skips a data source that it cannot build or adjust, for example one without `X-Scope-OrgID`, or one whose other `valuesFrom` Secret is missing. Its old copies stay unchanged and can still hold the shared token until step 4 of the rollout revokes it.
- **No `Authorization` slot:** the data source keeps its headers, and gets no token. For a Loki, Prometheus or Tempo data source, the operator adds a warning that lists its header names, so that a misspelled name such as `Authorisation` is easy to see.
- **Tempo gateway URL:** in a URL that contains `/api/traces/v1/<tenant>/`, the operator sets the tenant segment. Other Tempo URLs do not change. The operator writes a Tempo URL that does not parse unchanged, with the tenant token, and adds a warning. It checks the URL after `valuesFrom`, which can set it.
- **Opt-out:** a data source with the annotation `mto.grafana/tenant-reader: "disabled"` (or `"false"`, or `"off"`) keeps the token from the CR. Use it for a backend that is not behind a tenant-aware gateway and has its own key. Every tenant org then gets that key, so the operator adds a warning that names the secure values of the data source (never their content); accept it when the key reads no more than one tenant. Any other value keeps the reader on; a value that the operator does not know (for example `disable`) also adds a warning.
- **Other shared secure values:** the operator copies the other `secureJsonData` values of the CR, for example `basicAuthPassword` or an `X-Api-Key` header, unchanged into every tenant org, and an org Admin can copy them. The operator adds a warning that names such values (never their content). Make sure that none of them can read more than one tenant. TLS keys are not reported: they secure the connection, and the gateway authorizes reads by the token.
- **Warnings:** `status.tenantReaderWarnings` on the Grafana CR lists each data source to check, in the form `GrafanaDatasource <namespace>/<name>: <warning>`. Fix or accept each one. Warnings do not change `Ready`. Only the `SyncDatasources` stage updates the list: while its condition is not `True`, the list can be out of date. The list holds at most 50 entries and one entry that counts the rest; the operator log has every warning.

### Aggregated views

Each mirror in an aggregated view gets the token of its own tenant. A user who can copy that token can read only a tenant that they can already read. A mirror whose tenant has no token is written without one, and the user's view shows `PartialMirror`.

The trace union data source carries no token when the setting is on (unless its Tempo data source opts out), because one tenant's token cannot read several tenants. The union works only when the Tempo data source goes straight to Tempo (`X-Scope-OrgID: tenant-a|tenant-b`), because Tempo checks no token. Behind the Tempo gateway, the union gets 401: the gateway reads one tenant per request. The operator then adds a warning, if `spec.aggregatedViews.unionTraceDatasource.enabled` is on. Before this setting, such a union returned only the tenant in its URL.

### Role mapping

When the setting is on, `owner`, `editor` and `viewer` in `spec.tenantRoleMapping` must not be `grafanaadmin`. A Grafana server admin can open every org, and with it every tenant's token. The API server refuses such a spec (a validation rule in the CRD), and the `OperatorConfig` stage checks it again. The `admin` entry (cluster admins, `grafanaadmin` by default) stays allowed.

When the setting is on, each alternative of the `admin` pattern must also equal a whole group name. When the setting is off, the operator matches it as part of a group name. With that partial match, `cluster-admin` also matches the owners group of a tenant named `cluster-admin-tools` (`tenant-cluster-admin-tools-owners`), and those owners would become server admins. Before you turn the setting on, check that the `admin` pattern lists the full names of your admin groups, for example `cluster-admins` and not only `cluster-admin`.

### Rollout order

The readers must exist, and the gateways must accept them, **before** you turn on the setting. In `sa-allowlist` mode the gateways refuse the readers, and reads fail.

1. **Install the readers.** Install template-operator-v2 (0.0.8 or later; its CRDs need Kubernetes 1.32, OpenShift 4.19), then the tenant-readers chart with `operatorNamespace` set to the operator namespace. Check that each tenant has its ServiceAccount: `kubectl -n <operator-namespace> get serviceaccounts -l app.kubernetes.io/component=tenant-reader`. Nothing changes in the data sources yet.
2. **Switch the gateways to `rbac`.** Give the current shared reader ServiceAccount a temporary ClusterRole with `get` on `logs` (Loki) and `metrics` (Mimir), with no `resourceNames`. Bind it with a ClusterRoleBinding. Set `AUTHZ_MODE=rbac` and roll out the gateways. The current data sources still work. The README files of the gateways show these steps in detail.
3. **Turn on `spec.tenantReaders.enabled`.** Wait until the `TenantReaders` condition on the Grafana CR is `True` with reason `Success`, and no error in `status.tenantStatus` contains `TenantReaders:`. Each `TenantReaders:` error ends with "the tenant has no token": that tenant gets 401 until you fix the cause. Then fix or accept each entry in `status.tenantReaderWarnings`.
   Also remove server admin rights that the old partial `admin` match gave. Grafana keeps a user's server admin flag until that user logs in again, and a session can last 30 days. In Grafana, list the users with server admin rights; for each one that is not a cluster admin, remove the flag, revoke the sessions, and check the service accounts that the user may have created in tenant orgs.
4. **Remove the shared token.**
   1. In each GrafanaDatasource CR, remove the shared-token `valuesFrom` entry and the `secureJsonData.httpHeaderValue<N>` value of the `Authorization` slot. Keep `jsonData.httpHeaderName<N>: Authorization`: it tells the operator where to write the tenant token. Do this first, because the Grafana Operator stops syncing a CR whose `valuesFrom` Secret is missing.
   2. Delete the temporary ClusterRole and ClusterRoleBinding of the shared reader.
   3. Delete the shared ServiceAccount and its token Secret. This makes all of its tokens invalid.

Until step 4, the copy of each data source in the main org still holds the shared token, and an Admin of the main org can use it to read every tenant. Do step 4 soon after step 3, and make sure tenant users are not Admins of the main org (for example, do not set `tenantRoleMapping.fallback: admin`). After step 4, the copy in the main org keeps the old shared token, which no longer works. Tenant users read from their own orgs.

```yaml
# GrafanaDatasource after step 4
spec:
  datasource:
    jsonData:
      httpHeaderName1: "Authorization"   # the operator writes the tenant token here
      httpHeaderName2: "X-Scope-OrgID"
    secureJsonData: {}                   # no shared token
```

### Turn the setting off

After step 4, the current tenants keep their token when you turn the setting off: the CR sends no `Authorization` value, so Grafana keeps the stored one. A tenant created after that gets no token. Tempo gateway URLs go back to the tenant written in the CR.

To go back to a shared token:

1. Create the shared reader ServiceAccount and its token Secret again.
2. Give it the temporary ClusterRole and ClusterRoleBinding from step 2 of the rollout.
3. In each GrafanaDatasource CR, restore the `valuesFrom` entry and the `secureJsonData.httpHeaderValue<N>` value, for example `Bearer ${token}`.
4. Turn the setting off.

If the CR holds `Bearer ${token}` but no `valuesFrom` entry, turning the setting off writes that text into every tenant org, and reads fail with 401. (If the entry exists but its Secret is missing, the Grafana Operator marks the CR as not synchronized, and the extension skips it.)

### Delete the Grafana CR

The chart owns the readers, not the Grafana CR. When you delete the Grafana CR, the readers and their tokens stay valid, and the tokens stay in the Grafana data sources. To remove them, uninstall the chart as its README describes. Kubernetes deletes each token Secret together with its ServiceAccount.

### Network policy

An org Admin can also create a new data source that points straight at a backend, with any `X-Scope-OrgID`. Make Loki and Mimir accept traffic only from their gateway (and from their own components) with a NetworkPolicy. For example:

```yaml
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: loki-from-gateway-only
  namespace: loki
spec:
  podSelector: {}                 # every Loki pod
  policyTypes: [Ingress]
  ingress:
    - from:
        - podSelector: {}         # Loki's own components
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: mto-loki-gateway
```

Do not apply such a policy to Tempo while Tempo data sources and the trace union go straight to Tempo: it would break them.

### Limits

- **Tempo stays unprotected** when its data sources go straight to Tempo (for example `http://tempo-tempo.tempo.svc:3200`). An org Admin can change `X-Scope-OrgID` and read another tenant's traces. With `useMinTenantRole`, an Admin in an aggregated view can do the same with the trace union. This feature does not change that.
- **Rotate a tenant's token** when an owner leaves the tenant: an org Admin can copy the token (for example, they point the data source URL at a server they control), and the token stays valid after they leave. Delete the Secret `grafana-reader-<tenant>-token`. The gateways refuse the old token within their `TOKEN_CACHE_TTL`. The operator does not watch token Secrets: it creates a new Secret and writes the new token in the next reconcile, which comes within the resync interval (`spec.resyncInterval`, 30 seconds by default). Until then, the tenant's reads get 401.
- **Hand edits of the reader RBAC:** TO v2 and the chart's admission policy guard the reader roles and bindings. A cluster admin who deletes the policy binding can still give a reader more rights. Keep the right to change cluster RBAC for cluster admins only.
- **TO v2 holds `get` on every tenant:** Kubernetes requires it before TO v2 can create and bind the reader roles. So the gateways accept the TO v2 token for every tenant, and every TO v2 Template author can have TO v2 bind such a role to any subject. Let only cluster admins create or change TO v2 Templates and TemplateInstances, and protect the TO v2 ServiceAccount like a cluster-admin credential. The chart README has the details.

---

## Resync Interval

The operator reconciles periodically (default: 30 seconds, configurable via `spec.resyncInterval` on the Grafana Extension CR). This means:

- Deleted CRs are cleaned up within one reconcile cycle
- CR changes are applied within one reconcile cycle
- Grafana UI edits on managed datasources are reverted within one reconcile cycle
- Grafana UI edits on managed dashboards persist until the CR changes or the operator pod restarts (the operator skips unchanged dashboards to avoid browser page reloads)

---

## Troubleshooting

| Symptom | Cause |
|---------|-------|
| Datasource not appearing in Grafana | Check `allowCrossNamespaceImport: true`, CR is in server namespace, `DatasourceSynchronized=True` condition exists |
| Datasource sync fails with header error | `jsonData` must include `httpHeaderName<N>: "X-Scope-OrgID"` |
| Dashboard not appearing | Check `allowCrossNamespaceImport: true`, CR is in server namespace, `DashboardSynchronized=True` condition, UID is set |
| Dashboard edits from UI keep reverting | CR is the source of truth. Update the CR instead, or duplicate the dashboard for experimentation |
| Dashboard datasource references broken | Use the same base UID in dashboard JSON as the datasource CR's `spec.datasource.uid`. If using type-based fallback, ensure only one datasource of that type is managed |
| Resource only syncs to some tenants | Check `mto.grafana/tenant` annotation and scaffolding mode |
| Tenant error `TenantReaders: ... ServiceAccount <namespace>/grafana-reader-<tenant> not found` | The tenant-readers chart is not installed, its `operatorNamespace` is not the operator namespace, or TO v2 has not rendered the tenant yet. Check `kubectl -n <operator-namespace> get templateinstances` and their conditions |
| Tenant error `TenantReaders: ...; the tenant has no token` | The tenant's data sources have no token (401). The text before it gives the cause, for example "a Secret without the tenant-reader labels holds this name", `forbidden`, or a token Secret that is empty or was not filled in 5 seconds. Also check the Secret `grafana-reader-<tenant>-token` in the operator namespace |
| A TO v2 TemplateInstance of the chart is `Failed` with `forbidden` or a policy denial | `templateOperator.serviceAccountName` or `templateOperator.namespace` in the chart values does not name the TO v2 ServiceAccount |
| Entries in `status.tenantReaderWarnings` | A data source needs a check while tenant readers are on. The entry names the data source and the reason |
| `TenantReaders` condition fails with `operator namespace is unknown` | Set `POD_NAMESPACE` when the operator runs outside a cluster |
| Data sources get 401 or 403 after enabling tenant readers | The gateway is not in `AUTHZ_MODE=rbac`, or its group and resource differ from the `rules` of the tenant-readers chart |
