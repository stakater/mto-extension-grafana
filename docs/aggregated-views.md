# Aggregated Views — User Guide

A guide for platform admins and end users. For the engineering/per-branch internals, see [aggregated-views-behavior.md](./aggregated-views-behavior.md).

---

## What it is

If you have access to more than one tenant in Grafana, an **Aggregated View** gives you a single extra Grafana organization — named **`Aggregate View — <your-login>`** — that shows the dashboards, datasources, and folders from **all** your tenants in one place. No more switching orgs to compare tenants.

The operator keeps this view in sync automatically. You don't create anything in it — it's a read-oriented mirror.

---

## Who gets an aggregated view

- Any Grafana user who belongs to **at least one tenant org** (once the feature is enabled). Multi-tenant users get the full benefit; a single-tenant user's view simply mirrors that one tenant.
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
    shareUserDashboards: false                 # optional
    unionTraceDatasource:                      # optional
      enabled: false
```

### Configuration options

| Field | Default | What it does |
|-------|---------|--------------|
| `enabled` | `false` | Turns the feature on. When off, **existing views are left as-is** (not deleted). |
| `folderPrefix` | `[<tenant>] ` | Title prefix for each tenant's folder inside the view. `{{ .Tenant }}` is the tenant name. |
| `useMinTenantRole` | `false` | Role you get in your view — see **Permissions** below. |
| `mirrorManualDashboards` | `false` | Also mirror dashboards created by hand in a **tenant org** (not just GitOps `GrafanaDashboard` CRs). |
| `shareUserDashboards` | `false` | Share dashboards created by hand **inside an aggregated view** with colleagues who can access the same data — see **Sharing dashboards you create in your view**. |
| `unionTraceDatasource.enabled` | `false` | Add a cross-tenant "all tenants" trace datasource — see **Cross-tenant traces**. |
| `gitOpsViewDashboards` | `false` | Let a `GrafanaDashboard` resource define a dashboard **for aggregated views** — see **Aggregate-view dashboards as code**. |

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

- The operator is the **source of truth**. What "restored" means depends on what you touch:
  - **Deleted** mirror content (dashboard/datasource/folder) is **re-created** on the next sync.
  - Mirror **datasources** are re-asserted **every** reconcile (~10–30s), so a manual edit to one is undone within a cycle.
  - A saved edit to a mirror **dashboard** is **not** reverted immediately — it sticks until the **source** dashboard changes, the operator restarts, or the dashboard is deleted (then it's overwritten). (Dashboard pushes are skipped while the source is unchanged, to avoid reloading everyone's browser each cycle.)
- The view is meant for **viewing**, not editing (by default your role is Viewer, so Grafana won't let you save edits anyway). Make changes in the tenant org (or via GitOps); they flow into the aggregated view automatically.

---

## GitOps vs ClickOps content

Grafana content comes from two places, and the operator treats them very differently:

- **GitOps content** — dashboards, datasources, and folders defined "as code" (via `GrafanaDashboard` / `GrafanaDatasource` / `GrafanaFolder` resources). The operator **owns** these: it creates them, undoes manual changes made to them, and removes them when their definition is deleted.
- **ClickOps content** — anything created **by hand in the Grafana UI**, with no backing resource. The operator does **not** manage these: it never deletes them, and they survive operator restarts.

What this means for your aggregated view:

- **GitOps dashboards** from your tenants are **always** mirrored into your view.
- A GitOps dashboard can also be written **for the view itself** rather than for a tenant — see **Aggregate-view dashboards as code**. That is the only way to put the cross-tenant "all tenants" datasource on a dashboard as code.
- **ClickOps dashboards** in your tenants are mirrored **only if** the admin sets `mirrorManualDashboards: true`. Otherwise they stay in the tenant org and don't show up in your view.
- The **mirrors** in your view are operator-owned — don't rely on editing them: a **deleted** mirror is re-created, mirror **datasources** are re-asserted every cycle, and a saved **dashboard** edit is overwritten once the source changes (or on operator restart). Change the source instead.
- Anything **you** create by hand in your aggregated view (if your role allows editing) is **your** ClickOps content — the operator leaves it alone and won't delete it. With `shareUserDashboards: true` it is also shared with colleagues who can access the same data — see **Sharing dashboards you create in your view**.

| Content | In the tenant org | In your aggregated view |
|---------|-------------------|-------------------------|
| **GitOps** (as code) | managed; manual edits reverted; removed when the definition is | mirrored; a deleted mirror is re-created, datasource edits reverted each cycle, dashboard edits overwritten when the source changes |
| **ClickOps** (UI, by hand) | kept; never deleted by the operator | mirrored only if `mirrorManualDashboards: true`; anything you make in the view yourself is kept |

---

## Aggregate-view dashboards as code

Some dashboards only make sense inside an aggregated view. The clearest example is the cross-tenant trace datasource: it exists **only** in views, so a dashboard querying it cannot live in a tenant org — which used to mean building it by hand, in one person's view, with no review history and nothing to recreate it from if Grafana was rebuilt.

With `gitOpsViewDashboards: true`, one annotation makes a normal `GrafanaDashboard` an aggregate-view dashboard:

```yaml
apiVersion: grafana.integreatly.org/v1beta1
kind: GrafanaDashboard
metadata:
  name: all-tenant-traces
  namespace: grafana                      # the Grafana Extension's server namespace
  annotations:
    mto.grafana/aggregate-view: "true"
spec:
  allowCrossNamespaceImport: true
  instanceSelector:
    matchLabels:
      dashboards: grafana
  json: |
    {
      "title": "All Tenant Traces",
      "uid": "all-tenant-traces",
      "panels": [
        { "type": "traces", "title": "Recent traces",
          "datasource": { "type": "tempo", "uid": "tempo" } }
      ]
    }
```

Give the dashboard a stable **`uid` inside the JSON body** (as above). Older grafana-operator CRDs also accept `spec.customUID`, but newer ones renamed that field to `spec.uid` and reject the old spelling — a `uid` in the body works on every version, and it is what the operator reads either way.

**Prefer the plain base UID for datasource refs** — `tempo`, the UID from your `GrafanaDatasource`. That is the clearest thing to commit, because the operator swaps in the right per-reader UID anyway.

You do not have to hand-edit an export, though. A dashboard built in the UI and exported works as-is: the operator normalizes every UID it recognizes back to the base before deciding who gets the dashboard, including

- the per-view `m-u-…` / `m-…` UIDs a browser shows you,
- the per-tenant `tempo-<tenant>` form,
- the `${DS_TEMPO}` placeholders Grafana writes when you export with **Export for sharing externally** (resolved by plugin type, as long as exactly one managed datasource has that type).

Two things are refused, with the reason on the dashboard's own events: the legacy string form (`"datasource": "Tempo"` — a name and a UID are indistinguishable, so guessing could point a panel at the wrong data), and a dashboard whose **own** `uid` is one of the operator's copies, which means an operator-managed copy was exported instead of the dashboard you authored.

### Who gets it, and what they see

The operator resolves each datasource ref from the reader's point of view:

| Tenants the reader has, for that datasource | What their copy queries |
|---|---|
| two or more | the cross-tenant "all tenants" datasource — one merged view across those tenants |
| exactly one | that tenant's own datasource |
| none | the dashboard is not delivered to them |

So one file gives a two-tenant reader a merged cross-tenant dashboard and a single-tenant reader the same dashboard scoped to their tenant. Nobody ever receives a dashboard that queries a tenant they don't belong to.

`mto.grafana/tenant` works here exactly as it does elsewhere: in `OnAnnotation` mode it limits which tenants — and therefore which readers — the dashboard applies to. The tenant set behind any panel is the overlap of *your* tenants, the *dashboard's* tenants, and the *datasource's* tenants.

### Options and limits

| Annotation | Effect |
|---|---|
| `mto.grafana/aggregate-view: "true"` | Makes this an aggregate-view dashboard. |
| `mto.grafana/aggregate-view-folder: "FinOps"` | Folder title in each reader's view. Defaults to `Platform Dashboards`. |
| `mto.grafana/tenant: "alpha,beta"` | Limits the dashboard to those tenants (in `OnAnnotation` mode). |

- **Aggregate views only.** An opted-in dashboard is no longer synced to tenant orgs. If it was there before, **its tenant-org copies are removed** — the operator records a `GitOpsViewDashboardScopeChanged` event when that happens.
- **Inline `json` only.** `gzipJson`, `configMapRef`, `url`, and `grafanaCom` bodies are rejected with an event, because the operator never sees their content.
- **Copies are operator-owned**, tagged `mto-gitops-view` so they are distinguishable from dashboards colleagues share out of their own views (`mto-shared`).
- **These copies are not yours to change.** Delete one and it comes back within a cycle or two; edit and save one and the operator restores the version from Git, also within a cycle or two. If you want your own version, use Grafana's **Save as…** into a folder of your own — that copy is yours and the operator leaves it alone.
- **Legacy alerting inside a panel** (`"alert": {…}`) is stripped from the copy, so one file cannot create alert rules in everyone's org.
- **A refresh under 30s** is warned about but not changed — remember every reader's browser polls at that rate.
- Delete the resource, remove the annotation, or turn the flag off, and the copies are cleaned up. Dashboards people made by hand are never touched.
- If a dashboard stops being deliverable to someone — you disabled the cross-tenant datasource, or they lost the tenant it needs — their copy is **removed**, not left behind with panels pointing at something that no longer exists. The reason appears in `gitOpsViewWithheld`. A dashboard the operator merely could not *read* this cycle (bad JSON, CR not yet synced) keeps its existing copies instead.

### Checking what happened

```console
$ kubectl get grafana grafana -n grafana -o jsonpath='{.status.gitOpsViewDashboards}' | jq
[{"name":"all-tenant-traces","mirrorUID":"m-g-9f3a1c2b-all-tenant-traces","received":3}]
```

Per person, `status.aggregatedViews[]` carries `gitOpsViewCount`, `gitOpsViewWithheld` (what they didn't get and why), and `gitOpsViewScopes` — the tenants actually behind their copy, so a dashboard narrowed by a tenant-scoped datasource is visible rather than mysterious.

---

## When your view appears, changes, or disappears

- **You gain access to a tenant** → your aggregated view is created (usually within seconds) or gains that tenant's content.
- **A tenant adds/removes dashboards** → they appear/disappear in your view on the next sync.
- **You lose access to a tenant** → that tenant's content is removed from your view; dashboards shared with you that query it are removed too.
- **You lose access to every tenant** → your view becomes removable (after a short grace period) — but it is **never deleted while it contains dashboards you created yourself**.
- **You're disabled in Grafana** → your view is preserved but not updated; dashboards you shared stay visible to colleagues; re-enabling resumes sync.
- **You're removed from Grafana entirely** → your view is cleaned up after a grace period, unless it contains dashboards you created (then it is kept for manual review).

> A brief blip (e.g. a transient API error) will **not** wipe your view — the operator defers changes when it isn't sure, and self-corrects on the next sync.

---

## Sharing dashboards you create in your view (`shareUserDashboards`)

By default a dashboard you build by hand **inside your aggregated view** is visible only to you — your view is your own org. With `shareUserDashboards: true`, the operator automatically shares it:

- **Who sees it:** every user whose tenant access covers **all** the tenants your dashboard queries. Someone missing even one of those tenants never receives it — sharing is access-preserving by construction, and the copy's panels always query the *viewer's own* datasources.
- **Where it appears:** in a `Shared — <your-login>` folder in each recipient's view, tagged `mto-shared`, so managed copies are easy to tell apart from personal work.
- **How it stays in sync:** your original is the source of truth. Your edits reach the copies within a sync cycle; deleting your original removes all copies. A recipient's edit to a copy is overwritten when your original next changes (copies are mirrors — same rules as all mirrored content). To build on a colleague's shared dashboard, use **Save As**: the fork becomes *your* dashboard and shares out under your name.
- **What is not shared** (you'll see the reason under `sharedWithheld` in the CR status): dashboards using library panels, old-style by-name datasource references, or references to datasources the operator doesn't manage. Text-only dashboards are shared with users who have **all** of your tenants.
- **Requirements:** `useMinTenantRole: true` (the default Viewer role can't create dashboards in the first place).
- **Turning it off** removes all shared **copies** on the next sync; everyone's originals are untouched.

> **Before enabling for the first time:** if people previously shared dashboards via export/import, ask them to delete their manual imports first — otherwise each import is treated as its importer's own dashboard and shares back out, producing near-duplicates.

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
- **"My aggregate-view dashboard didn't reach someone."** → Check `gitOpsViewWithheld` in their entry under `status.aggregatedViews`. Common reasons: the datasource serves none of their tenants, or they have two tenants in scope but the cross-tenant datasource is off (`unionTraceDatasource.enabled: false`).
- **"It shows fewer tenants than I expected."** → Check `gitOpsViewScopes`. A tenant-scoped datasource narrows the dashboard to the tenants it actually serves.
- **"Explore is greyed out."** → You're a Viewer in the view. Use `useMinTenantRole: true` (and be Editor+ in all your tenants), or switch to a tenant org.
- **"My cross-tenant trace datasource keeps needing a refresh."** → Ensure the Tempo datasource has an `X-Scope-OrgID` header and you belong to ≥2 tenants it serves.

### Admin status checks

- Per-user state is in the `Grafana` CR status under `aggregatedViews` (each user's org, tenants, phase, counts, last sync).
  - Phase `Active` = fully mirrored; `PartialMirror` = some content deferred (transient); `Failed` = a per-user error this cycle.
- `strayMirrorTenantOrgs` lists tenant orgs that contain leftover mirror content (informational — the operator never deletes it).

---

## Limitations

- Aggregated-view orgs are **not auto-deleted** when the feature is turned off or when the whole instance is torn down — admins remove them manually if desired (a Grafana safeguard prevents automatic deletion while the admin is still a member).
- The aggregated view is per-user; mirror content is **read-oriented** — edits to mirrors are reverted. Dashboards you create yourself stay put, and propagate to colleagues only with `shareUserDashboards: true`.
- Only **one** `Grafana` CR may manage a given Grafana instance.
