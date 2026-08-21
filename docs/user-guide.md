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
