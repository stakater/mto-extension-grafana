# Aggregated Views — User Guide

A guide for platform admins and end users. For the engineering/per-branch internals, see [aggregated-views-behavior.md](./aggregated-views-behavior.md).

---

## What it is

If you have access to more than one tenant in Grafana, an **Aggregated View** gives you a single extra Grafana organization — named **`Aggregate View — <your-login>`** — that shows the dashboards, datasources, and folders from **all** your tenants in one place. No more switching orgs to compare tenants.

The operator keeps this view in sync automatically. You don't create anything in it — it's a read-oriented mirror.

---

## Who gets an aggregated view

- Any Grafana user who belongs to **2 or more tenant orgs** (once the feature is enabled).
- Users in a single tenant do **not** get one (there'd be nothing to aggregate).
- **Disabled** users keep their existing view (it's not touched while they're disabled) but it isn't updated.

---

## Enabling it (admins)

Add `aggregatedViews` to the `Grafana` CR:

```yaml
apiVersion: telemetry.tenantoperator.stakater.com/v1alpha1
kind: Grafana
metadata:
  name: grafana-ext
  namespace: grafana
spec:
  server:
    name: grafana          # the managed Grafana instance
    namespace: grafana
  aggregatedViews:
    enabled: true
    folderPrefix: "Tenant {{ .Tenant }} — "   # optional
    useMinTenantRole: false                    # optional
    mirrorManualDashboards: false              # optional
    unionTraceDatasource:                      # optional
      enabled: false
```

### Configuration options

| Field | Default | What it does |
|-------|---------|--------------|
| `enabled` | `false` | Turns the feature on. When off, **existing views are left as-is** (not deleted). |
| `folderPrefix` | `[<tenant>] ` | Title prefix for each tenant's folder inside the view. `{{ .Tenant }}` is the tenant name. |
| `useMinTenantRole` | `false` | Role you get in your view — see **Permissions** below. |
| `mirrorManualDashboards` | `false` | Also mirror dashboards created by hand in the Grafana UI (not just GitOps `GrafanaDashboard` CRs). |
| `unionTraceDatasource.enabled` | `false` | Add a cross-tenant "all tenants" trace datasource — see **Cross-tenant traces**. |

> **One CR per instance.** Only one `Grafana` CR may manage a given Grafana instance. If a duplicate is created, the operator keeps the original one working and marks the duplicate `Blocked`.

---

## What you'll see in your view

- **Folders** — one per tenant you belong to (titled via `folderPrefix`), plus mirrored sub-folders.
- **Dashboards** — every dashboard from your tenants, placed in its tenant's folder.
- **Datasources** — a copy of each tenant's datasources, correctly scoped so each dashboard queries the right tenant's data.
- **(Optional) a cross-tenant trace datasource** — `<name> (all tenants)`.

Everything is named/organized per tenant so it's clear which tenant a dashboard or datasource belongs to.

---

## Permissions (your role in the view)

- **Default (`useMinTenantRole: false`)** — you are a **Viewer** in your aggregated view, regardless of your roles in the underlying tenants.
  - Safe: no privilege escalation, and you can't accidentally invite others (which would leak cross-tenant content).
  - Trade-off: Grafana **Explore** (ad-hoc queries / trace exploration) needs Editor+, so it's unavailable from the aggregated view — switch to a tenant org for Explore.
- **`useMinTenantRole: true`** — you get the **lowest** of your tenant roles (Admin > Editor > Viewer).
  - Editor+ in **every** tenant → Editor in the view → Explore works.
  - Viewer in **any** tenant → Viewer in the view (most restrictive tenant wins).
  - Pair this with `unionTraceDatasource` if you want cross-tenant tracing via Explore.

---

## How it stays in sync

- The operator is the **source of truth**. If you edit or delete something in your aggregated view, it is **restored** on the next sync (typically within ~10–30s; faster right after tenant/login changes).
- Deleting a mirrored dashboard from your view → it comes back.
- The view is meant for **viewing**, not editing. Make changes in the tenant org (or via GitOps); they flow into the aggregated view automatically.

---

## GitOps vs ClickOps content

Grafana content comes from two places, and the operator treats them very differently:

- **GitOps content** — dashboards, datasources, and folders defined "as code" (via `GrafanaDashboard` / `GrafanaDatasource` / `GrafanaFolder` resources). The operator **owns** these: it creates them, undoes manual changes made to them, and removes them when their definition is deleted.
- **ClickOps content** — anything created **by hand in the Grafana UI**, with no backing resource. The operator does **not** manage these: it never deletes them, and they survive operator restarts.

What this means for your aggregated view:

- **GitOps dashboards** from your tenants are **always** mirrored into your view.
- **ClickOps dashboards** in your tenants are mirrored **only if** the admin sets `mirrorManualDashboards: true`. Otherwise they stay in the tenant org and don't show up in your view.
- The **mirrors** in your view are operator-owned: if you edit or delete a mirrored dashboard, it's **restored** on the next sync — so don't edit mirrors, change the source instead.
- Anything **you** create by hand in your aggregated view (if your role allows editing) is **your** ClickOps content — the operator leaves it alone and won't delete it.

| Content | In the tenant org | In your aggregated view |
|---------|-------------------|-------------------------|
| **GitOps** (as code) | managed; manual edits reverted; removed when the definition is | mirrored; edits/deletes to the mirror are restored |
| **ClickOps** (UI, by hand) | kept; never deleted by the operator | mirrored only if `mirrorManualDashboards: true`; anything you make in the view yourself is kept |

---

## When your view appears, changes, or disappears

- **You gain access to a 2nd tenant** → your aggregated view is created (usually within seconds).
- **A tenant adds/removes dashboards** → they appear/disappear in your view on the next sync.
- **You lose access to a tenant** → that tenant's content is removed from your view.
- **You lose access to all-but-one tenant** → your aggregated view is removed (after a short grace period).
- **You're disabled in Grafana** → your view is preserved but not updated; re-enabling resumes sync.
- **You're removed from Grafana entirely** → your view is cleaned up after a grace period.

> A brief blip (e.g. a transient API error) will **not** wipe your view — the operator defers changes when it isn't sure, and self-corrects on the next sync.

---

## Cross-tenant traces (`unionTraceDatasource`)

- Multi-tenant Tempo isolates traces per tenant, so a normal per-tenant datasource only ever shows one tenant's spans — you can't follow a request that crosses tenants.
- Enable `unionTraceDatasource` to also get a **union** Tempo datasource (`<name> (all tenants)`) in your view, scoped to exactly the tenants you can access. Tempo merges those partitions on read, so a single trace shows the full cross-tenant flow.
- It is **access-preserving** (only spans tenants already in your view) and **additive** (per-tenant datasources stay).
- Requirements/notes:
  - Tempo only, and the datasource must carry an `X-Scope-OrgID` header (a datasource without one is skipped).
  - Users in a single tenant get no union datasource (it would duplicate their per-tenant copy).
  - Querying it in Explore needs Editor+, so pair with `useMinTenantRole: true`.

---

## Troubleshooting / FAQ

- **"I don't have an aggregated view."** → You need access to ≥2 tenants, the feature must be enabled, and you must not be a disabled user. Single-tenant users don't get one.
- **"My view is empty / missing a tenant."** → The operator may be mid-sync after a change, or a tenant source was briefly unreadable — it fills in on the next sync. Persistent gaps: check the `Grafana` CR status.
- **"A panel says 'datasource not found' / shows no data."** → Should self-heal on the next sync. If it persists, the source tenant's datasource may be misconfigured.
- **"My edit / new dashboard in the view disappeared."** → Expected. The view is a managed mirror; make changes in the tenant org or via GitOps.
- **"I don't see manually-created (UI) dashboards."** → Set `mirrorManualDashboards: true`; otherwise only GitOps (`GrafanaDashboard` CR) dashboards are mirrored.
- **"Explore is greyed out."** → You're a Viewer in the view. Use `useMinTenantRole: true` (and be Editor+ in all your tenants), or switch to a tenant org.
- **"My cross-tenant trace datasource keeps needing a refresh."** → Ensure the Tempo datasource has an `X-Scope-OrgID` header and you belong to ≥2 tenants it serves.

### Admin status checks

- Per-user state is in the `Grafana` CR status under `aggregatedViews` (each user's org, tenants, phase, counts, last sync).
  - Phase `Active` = fully mirrored; `PartialMirror` = some content deferred (transient); `Failed` = a per-user error this cycle.
- `strayMirrorTenantOrgs` lists tenant orgs that contain leftover mirror content (informational — the operator never deletes it).

---

## Limitations

- Aggregated-view orgs are **not auto-deleted** when the feature is turned off or when the whole instance is torn down — admins remove them manually if desired (a Grafana safeguard prevents automatic deletion while the admin is still a member).
- The aggregated view is per-user; it is **read-oriented** — changes made inside it don't propagate anywhere and are reverted.
- Only **one** `Grafana` CR may manage a given Grafana instance.
