# Aggregated Views — Behavior Reference

Per-branch behavior of the aggregate-view "super-org" mirror engine. Accurate to the current code on `fix/aggregate-view-mirror-fixes`.

Source: `internal/controller/reconcilers/grafana/aggregatedviews*.go`, `aggregator.go`, `instance_guard.go`.

---

## 1. Purpose

- For a user who belongs to multiple tenant orgs, create **one extra Grafana org per user** — `Aggregate View — <login>` — that **mirrors** dashboards, datasources, and folders from every tenant org they can access.
- Removes the need to switch orgs to view different tenants.
- The operator is the **source of truth** for mirror content: manual edits/deletes in a mirror org are corrected on the next reconcile.

---

## 2. Core concepts

- **Aggregate-view org**: name = `"Aggregate View — " + login`. One per enabled, non-disabled Grafana user with ≥1 tenant.
- **Mirror UID prefixes** (reserved; identify operator-managed content):
  - `m-` — mirror datasource / (base) marker (`MirrorUIDPrefix`).
  - `m-f-` — mirror top folder.
  - `m-sf-` — mirror sub-folder.
  - `m-u-` — cross-tenant **union** trace datasource.
  - `m-s-` — **shared copy** of a user-authored (ClickOps) dashboard propagated from another user's aggregate view (`SharedMirrorUIDPrefix`). Per-author container folder: `m-f-` UID with the `sharedfolder|` salt, title `Shared — <login>`.
- **`deriveMirrorUID(tenant, baseUID)`** → `m-<tenantShort(≤8)>-<hash8>-<baseUID>`, truncated to Grafana's 40-char cap. The `hash8` (SHA-256 of `tenant:baseUID`) is the uniqueness anchor and always survives truncation.
- **Two phases per reconcile**:
  - **Phase 1** (`buildTenantBundles`): read each tenant org **once**, build a reusable `tenantBundle` (folders, datasource models, dashboard payloads).
  - **Phase 2** (`reconcileOneUser` × users): for each user, ensure their org + membership, push the bundles they qualify for, then clean orphans.
- **In-memory state** on the (singleton, memoized) reconciler:
  - `dashHashCache` — skip unchanged dashboard pushes (avoid browser reloads). Keyed `crKey:aggregated:orgID:uid`.
  - `absentOrgSince` — wall-clock timer per org for the reap grace.
  - Lost on operator restart → only ever **delays** a deletion, never causes a premature one.

---

## 2a. GitOps vs ClickOps content

Two origins of content, treated very differently by the operator.

- **GitOps** = defined as a CR (`GrafanaDashboard` / `GrafanaDatasource` / `GrafanaFolder`). Operator-owned. Dashboards the operator writes carry the `mto-grafana-managed` tag.
- **ClickOps** = created by hand in the Grafana UI, with **no** CR. Untagged. Operator does **not** own it.

**In tenant orgs:**
- GitOps content:
  - Created/updated by the operator; **drift is reverted** to match the CR.
  - When its CR is deleted → **orphan-deleted** (tagged dashboards eligible; folders via `ManagedFolderUIDs`).
- ClickOps content:
  - **Never deleted** by orphan cleanup — the tag check (`hasManagedTag`) excludes untagged dashboards; a folder holding any untagged dashboard is kept.
  - **Survives operator restart** (identified by the tag/marker, not a persisted list).
  - Mirrored into aggregate views **only if** `mirrorManualDashboards: true`; otherwise a tenant's ClickOps dashboards don't appear in aggregate views.

**In aggregate-view orgs:**
- Everything the operator writes is **mirror-prefixed** (`m-` / `m-f-` / `m-sf-` / `m-u-`) and tracks the source, but the correction cadence differs by type:
  - **Datasources**: re-asserted every reconcile (no hash cache) → a manual edit is reverted within a cycle.
  - **Dashboards**: hash-skipped against the operator's *desired* payload → a manual edit **persists** until the source dashboard changes, the operator restarts, or the dashboard is deleted (then the next push overwrites it). This avoids reloading viewers' browsers each cycle.
  - **Deletes** (any type): the self-heal drops the hash-cache entry for the absent expected UID → re-pushed next reconcile.
- Orphan cleanup **only ever deletes mirror-prefixed** content (`isMirrorUID` / `isMirrorFolderUID`). So a dashboard/datasource/folder a user creates by hand **in their aggregate org** (non-mirror UID) is **never deleted** — it's their ClickOps content and persists. (Only reachable when `useMinTenantRole` grants Editor+; the default Viewer can't create.)
- A mirror-prefixed object found **in a tenant org** (the operator never writes mirrors there) is reported as **stray** (`StrayMirrorTenantOrgs`) — never mirrored, never deleted.

**Summary:**

| | Tenant org | Aggregate-view org |
|---|---|---|
| GitOps / mirror (operator-owned) | drift reverted; orphan-deleted when CR gone | datasource edits reverted each cycle; dashboard edits overwritten on next source-change/restart; deletes re-pushed |
| GitOps aggregate-view dashboard (`mto.grafana/aggregate-view`, UID `m-g-`) | **not present** — view-only; pre-existing tenant copies are removed, with a `GitOpsViewDashboardScopeChanged` event | pushed to every qualifying user in the folder named by `mto.grafana/aggregate-view-folder` (default `Platform Dashboards`); refs resolved per user (union at ≥2 in-scope tenants, that tenant's datasource at exactly 1, not delivered at 0); orphan-cleaned when the CR, the annotation, or the flag goes away |
| ClickOps (user, no CR) | never deleted; survives restart; mirrored only if `mirrorManualDashboards` | never deleted (only mirror-prefixed content is reaped) |

---

## 3. Enablement & config (`spec.aggregatedViews`)

- `aggregatedViews == nil` **or** `enabled == false`:
  - Skip the whole stage. **Do NOT delete** existing aggregate orgs (Grafana 400s while the auto-added admin is a member; admins clean up manually).
  - Clear `status.AggregatedViews` and `status.StrayMirrorTenantOrgs` (no scan ran).
  - Return success (stage stays green).
- `enabled == true`: run phases 1 + 2 (below).
- `folderPrefix` (optional): template for the mirror top-folder title; `{{ .Tenant }}` is the only variable. Empty → fallback `"[<tenant>] "`. Bad template → logged, fallback used.
- `useMinTenantRole` (optional): see §7.
- `mirrorManualDashboards` (optional): see §5.
- `unionTraceDatasource.enabled` (optional): see §8.

---

## 4. Reconcile entry conditions

- Runs as the `AggregatedViews` stage, **after** `Organisations`, `GrafanaConfig`, `SyncDatasources`, `SyncDashboards`.
- **API client init fails** → stage `ConditionFalse` (fatal; controller backs off).
- **No Active tenant orgs** in `vars.Organisations` → clear both status lists, return success (nothing to mirror).
- `getSynchronizedDatasources` / `getSynchronizedDashboards` error → `ConditionFalse` (fatal).
- Only **Active** tenant orgs feed phase 1; `Aggregated`-status orgs (the mirror orgs themselves) are excluded from the tenant set.

---

## 5. Phase 1 — build tenant bundles (per Active tenant)

Per tenant, `bundle.complete` starts `true` and flips `false` on any content-affecting read failure (this gates deletion in phase 2).

- **Top folder**: `bundle.topFolderUID = deriveMirrorFolderUID(tenant)`, title from `folderPrefix`.
- **Folder listing** (`searchAllPagesInOrg`, type=folder):
  - Error → `complete = false`, record buildErr (sub-folder mirror set may be incomplete).
  - Default folder hit → skipped.
  - **Mirror-prefixed folder found in a tenant org** → recorded as **stray** (`StrayMirrorTenantOrgs`), skipped (operator never writes mirrors into a tenant org). Never mirrored, never deleted.
  - Normal folder → mapped to a `m-sf-` sub-folder.
- **Datasources** (per synchronized DS, filtered by `shouldSyncForTenant`):
  - Base model is **tenant-independent** → built **once per datasource** (`baseModelFor` memo; caches model *and* error), then **cloned per tenant** (`cloneDatasourceModel`: deep-copies `SecureJsonData` + `JsonData`) before `changeTenant`. Avoids O(tenants) redundant Secret reads.
  - Build fails (e.g. `ValuesFrom` Secret read) → cached error → **every** tenant syncing that DS records it and is marked `complete = false`; no partial DS appended.
  - Clone fails → same (incomplete + skip).
  - `changeTenant` fails → incomplete + skip; else DS gets tenant-scoped URL/header + mirror UID + name suffix `(<tenant>)`.
- **Dashboards** (CR-backed, per synchronized dashboard, filtered by `shouldSyncForTenant`):
  - No UID → error (skipped, incomplete).
  - JSON parse / `changeTenant` / DS-ref rewrite / UID-set fail → error (skipped, incomplete).
  - **Folder resolution** (`getFolderUID`):
    - No folderRef, or folder CR genuinely absent (404) → **fall back to top folder** (correct).
    - **Transient read error** (non-404) → return error → dashboard **skipped this cycle** + bundle `complete = false` (the existing mirror stays put; NOT relocated to the top folder, no browser-reload churn).
    - Resolvable sub-folder → dashboard placed under matching `m-sf-` sub-folder.
- **Manual dashboards** (only if `mirrorManualDashboards == true`):
  - Discover dashboards in the tenant org with **no CR backing**.
  - Mirror-prefixed hit → recorded stray, skipped.
  - CR already backs this UID → skipped (CR wins on collision).
  - Per-dashboard fetch/build error → collected, `complete = false` (surfaced as `PartialMirror`, not silently dropped).
- **DS ref rewrite in dashboard JSON** (`rewriteDashboardDatasourceUIDsForMirror`):
  - Resolves each panel/target/templating/annotation datasource ref against `vars.Datasources` **first** (authoritative), then rewrites to the tenant's mirror UID.
  - A base datasource whose UID **starts with `m-`** (e.g. `m-prometheus`) is still rewritten correctly (resolved as a known base, not mistaken for an already-mirrored UID).
  - Already-mirrored / string-form / unknown refs → left unchanged (idempotent).

---

## 6. Phase 1b — stray reporting

- Any mirror-prefixed content found in tenant orgs during phase 1 → tenant name added to `status.StrayMirrorTenantOrgs` (sorted). **Reported only; never deleted.**
- Disabled / no-tenant early returns clear this list (no scan ran).

---

## 7. Phase 2 — per user (`reconcileOneUser`)

Iterate **all** Grafana users (`GetAllUsers`, paginated + no-progress-guarded):

- `login == ""` → skip.
- **Disabled user** (`IsDisabled`):
  - Not reconciled, but their org **name is preserved** (`preserveOrgNames`) so a temporary lockout doesn't destroy their org + Editor-created content. Reaped only when the user is truly gone.
- **`resolveUserTenants` error** (e.g. flaky `GetUserOrgs`):
  - Status `Failed` carrying **OrgName** → org cleanup keeps it by name (transient failure must not delete the org).
- **User has 0 matching tenant orgs** → return `nil` (no aggregate view; their org, if any, becomes a reap candidate — see §9).
- **Org resolution**:
  - Existing org (by name) → reuse its ID.
  - None → `ensureAggregatedOrg` creates it. `GetAllOrganizations` is paginated + de-dup-guarded, so a >1000-org instance can't hide the org and cause a create-409 loop.
  - Create fails → status `Failed` (carries OrgName).
- **Containment guard**: if the resolved org ID is a real tenant org, or the name isn't an aggregate-view name → refuse to push; status `Failed`. (Never mirror into a tenant org.)
- **Role** (`aggregatedViewRoleFor`):
  - `useMinTenantRole == false` → **Viewer** (default; no Explore, no invite footgun).
  - `useMinTenantRole == true` → **min** of the user's tenant roles (Admin > Editor > Viewer); unknown roles treated as Viewer.
- **Membership** (`ensureUserMembershipDiff`):
  - Adds the user at the desired role; returns `justAdded`.
  - **409 (already a member)** → `justAdded = false`.
  - Default-org (`SetUserUsingOrg`) set **only** when `justAdded == true` — never on a 409 and never afterwards (so it doesn't fight a user who switched to a tenant org).
- **Push bundles** (`pushAllBundles`): expected DS/dashboard/folder UID sets are populated **before** the pushes, so a transient push failure never drops a UID into orphan range.
  - Dashboard push is **hash-skipped** when unchanged (no browser reload).
  - Datasources are **re-asserted every reconcile** (no hash cache) — manual edits corrected within a cycle.
  - Folder push: confirmed-absent folder → fallback; **unknown-state** folder → skip push (do not relocate). *(In-flight refinement in `push.go`.)*
- **Union trace datasources**: see §8.
- **Status**: `Active` (all good) / `PartialMirror` (some push failed OR inputs incomplete) / `Failed` (terminal per-user). `tenantNames` sorted for stable status; `LastSyncTime` reused when nothing else changed (no churn).
- The full `statuses` slice is **sorted by login** before assignment (stable status, no etcd churn from varying `GetAllUsers` order).

---

## 8. Union trace datasource (cross-tenant traces)

Only when `unionTraceDatasource.enabled == true`. One template per synchronized **Tempo** datasource.

- Non-Tempo datasource → ignored.
- Empty base UID → skipped.
- **Scoped to < 2 allowed tenants** (`shouldSyncForTenant` intersection) → skipped (can't form a cross-tenant union).
- **Base model build fails** (transient/Secret) → emit a **protect-only** template (`model == nil`, UID set) → the existing union DS is **kept** (not orphan-deleted), but not re-pushed.
- **`getTenantHeader` fails** (no `X-Scope-OrgID`) → same **protect-only** template (symmetric): never pushes a headerless union, but doesn't drop/delete an existing one.
- Success → template with resolved model + header key + `allowedTenants`.
- **Per user** (`pushUnionTraceDatasources`):
  - Header = `X-Scope-OrgID: <sorted, deduped intersection of (user tenants ∩ DS allowed tenants)>`.
  - < 2 in-scope tenants for this user → **no** union DS (nothing to push, nothing to protect).
  - Protect-only template + user qualifies (≥2) → UID added to the expected set (kept), **not** pushed.
  - Normal → one union DS `<name> (all tenants)` upserted; UID tracked as expected.
- **Cross-tenant leak guard**: a tenant-scoped Tempo DS can never carry another tenant's `X-Scope-OrgID` (intersection with `allowedTenants`).

---

## 8a. Shared user dashboards (`shareUserDashboards`)

Only when `shareUserDashboards == true`. Source: `aggregatedviews_shared.go`.

- **Discovery pre-pass** (before the per-user loop): every `vars.Organisations` entry with `Status == Aggregated` and an aggregate-view name is scanned (paginated search). Every **non-mirror** dashboard is a shared candidate authored by that org's owner. Disabled users' preserved orgs are scanned too — a disablement never deletes the author's copies from recipients' views.
- **Attribution is guarded**: the login is recovered from the (mutable) org name, so an org only counts as an author org when the name round-trips exactly (`AggregatedViewOrgName(login) == name`) AND the login exists in this cycle's user listing. A renamed or ownerless org is skipped (logged), never attributed.
- **Ref-shape taxonomy** (per candidate, full JSON fetched and classified):
  - Concrete per-tenant mirror ref → contributes that tenant to `referencedTenants`.
  - Union ref (`m-u-`) → recorded; each recipient must qualify for that union DS themselves.
  - Grafana built-ins (`grafana`, `-- Grafana --`, `-- Mixed --`, `-- Dashboard --`), `null`/omitted refs, and refs through a defined `type: datasource` template variable → allowed, contribute nothing (they resolve per-viewer; the auto-added "Annotations & Alerts" built-in would otherwise block every UI dashboard).
  - String-form name refs, unknown UIDs, undefined `$var` refs, `libraryPanel` → **withheld** (fail closed), surfaced in the author's `sharedWithheld` status.
  - Zero contributing refs → `referencedTenants` = the author's full tenant set (lazy `GetUserOrgs`, memoized per author).
- **Qualification** (per recipient × item): recipient ≠ author, recipient tenants ⊇ `referencedTenants`, and every union ref materializes for the recipient (`unionTenantHeader(filterBundlesToAllowed(...)) != ""`).
- **Copies** are ordinary mirrors: UID `m-s-<hash8>-<sourceUID>` (salt `shared|<login>:<uid>`), `mto-shared` tag, author-attributing save message, placed in the author's `Shared — <login>` folder, hash-skipped pushes, self-heal on delete, orphan-cleaned when the source (or qualification) goes away. Expected UIDs are merged **before** pushes. `DashboardCount` keeps its tenant-mirror-only meaning; copies are counted in `sharedDashboardCount`.
- **Deletion protection is two-layered.** (1) **Per-copy orphan debounce** (`sharedOrphanSince`, start-of-absence semantics like `absentOrgSince`): an orphaned `m-s-` copy is deleted only after being continuously orphaned for `orgAbsenceGrace` (5 min). This is the restart-fail-safe blanket guard against every transient cause — author org missing from a paginated listing, owner missing from the user listing, an org rename — an operator restart resets timers, which only ever *delays* deletion. A genuinely gone author's copies reap once the grace elapses (no livelock). (2) **Read-error hold** (`protectShared`): while any author org's discovery had actual read errors (search/fetch/author-tenant), `m-s-` deletion is skipped everywhere and affected users degrade to `PartialMirror`; the orphan clock keeps its start, so a long outage doesn't extend the grace once reads recover. One Warning event `SharedDashboardsProtected` fires on the transition into the hold, latched **per CR**. Orphan mirror **folders containing any `m-s-` copy are always kept** — the container's cascade must never pre-empt the copies' own lifecycle; the folder follows one cycle after its copies are truly gone. Flag off means no discovery *by design*: copies become orphans and reap after the debounce (rollback semantics; originals untouched).
- **Loop-free**: discovery skips all `m-` UIDs, so a copy is never re-propagated; a fork (Save As) is a new non-mirror dashboard authored by the forker and shares out under their name.

## 9. Cleanup

### 9a. Orphan mirror content within a user's org (`cleanupOrphanMirrorContent`)

- **Self-heal** (always, even when deletion is skipped): an expected mirror dashboard that's absent → drop its hash-cache entry so the next reconcile re-pushes it.
- **Deletion is gated** on `deleteOrphans = allBundlesComplete(userTenants)`:
  - Any tenant feeding this user is `complete == false` → **skip deletion** (self-heal only), status → `PartialMirror`. (Prevents wiping valid mirrors whose source read was transiently incomplete.)
- When deletion runs:
  - Mirror dashboard (`m-`) not in expected → deleted + cache key dropped.
  - Mirror datasource (`m-`) not in expected → deleted.
  - Mirror folders (`m-f-`/`m-sf-`) not in expected → **sub-folders deleted before top folders** (child-before-parent) — but a folder holding ANY non-mirror dashboard is **kept** (folder deletion cascades; user content is inviolable — parity with the tenant-org rule), a failed content read keeps the folder, and a **kept sub-folder also protects its parent** (the parent's content check sees only direct children; deleting it would cascade through the kept child). Under shared-copy protection, folders holding `m-s-` content are kept too.
- Any search/list read error mid-cleanup → that sub-step is skipped (partial data must not drive deletion).

### 9b. Orphan aggregate-view orgs (`cleanupOrphanAggregatedOrgs`)

- Keep an org if its owner produced a status this cycle (by OrgID **or** OrgName) or is in `preserveOrgNames` (disabled users).
- Otherwise it's a **deletion candidate** — but reap is **debounced by wall-clock time**:
  - First absence → record `absentOrgSince[org]`.
  - Absent for **≤ `orgAbsenceGrace` (default 5 min)** → defer (do not delete). Survives a login-storm burst of reconciles and single-snapshot `GetAllUsers` pagination misses.
  - Owner reappears → timer reset.
  - Absent **> grace** → delete the org, drop its cache entries — **unless the org contains any non-mirror (user-authored) dashboard**, in which case the reap is skipped (logged; timer kept) so the operator never destroys user content, **and the org's mirror content is purged instead**: no per-user reconcile runs for a gone owner, so without the purge the kept org would strand mirror datasources with live tenant credentials indefinitely. A failed content read defers both.
- **Delete result**:
  - **404** → treat as already-gone (idempotent; prune bookkeeping).
  - **Non-404** (e.g. Grafana 400 while admin is a member) → **non-fatal**: logged, timer kept for retry, org lingers for manual cleanup. Does **not** flap the CR to `Ready=False`.

### 9c. Tenant-org orphan cleanup (dashboards/folders — `runOrphanCleanup`)

- Operates only on **Active** tenant orgs (Aggregated orgs skipped).
- Orphan dashboards: **all pages enumerated first, then deleted** (deleting mid-pagination would shift the window and miss orphans). Only **tagged** (`mto-grafana-managed`) dashboards are eligible; untagged **ClickOps** (UI-created) content is never deleted.
- Orphan folder check uses **typed** `IsNotFoundErr` (not substring) — a transient non-404 error keeps the folder (not dropped from `ManagedFolderUIDs`).

---

## 10. Ownership guard (one CR per instance)

`instance_guard.go`, run at the **top** of every reconcile before any stage.

- Two Grafana CRs targeting the **same** instance (`spec.server.namespace`/`name`) is **unsupported** (global-per-instance discovery, no per-CR ownership → they'd delete each other's content).
- **Winner = longest-established CR** (earliest `CreationTimestamp`); tie → lexicographically smallest `<namespace>/<name>`. A newer duplicate can never seize the instance.
- Siblings with a `DeletionTimestamp` are **not** candidates (a terminating owner doesn't block the survivor).
- CR list read via **`APIReader`** (uncached) → a newcomer's first reconcile can't miss the incumbent (no cache-lag dual-writer).
- Half-specified target (name only, no namespace) → **not** a valid instance ref → owns itself, falls through to the real "namespace required" validation (no bogus collision).
- **Loser** → `Phase = Blocked`, `Ready = False` (reason `Blocked`), `DuplicateInstanceTarget` warning event, requeue (takes over if the owner is removed). No destructive work.
- List error → **fail closed** (return error, do not self-elect).
- `MaxConcurrentReconciles = 1` is pinned (the shared in-memory maps + global client are not concurrency-safe).
- Residual: controller-runtime can't preempt an in-flight reconcile, so deleting the owner mid-reconcile leaves a one-reconcile overlap — bounded by the reap grace / trustworthy-gating / union protect-only above.

---

## 11. Status & conditions

- `status.aggregatedViews[]` — per user: login, userID, orgName, orgID, tenants (sorted), phase, counts, lastSyncTime, error.
  - Per-user phase: `Active` | `PartialMirror` | `Failed`.
- `status.strayMirrorTenantOrgs[]` — tenant orgs containing stray `m-` content (reported only).
- CR-level `status.phase` (derived from Ready every reconcile): `Ready` | `Progressing` | `Failed` | `Blocked` — so a recovered CR flips out of `Blocked`.
- Reap failures are **not** escalated to `Ready=False` (logged, non-fatal).

---

## 12. Lifecycle scenarios

- **CR created, enabled** → orgs + mirrors created for all qualifying users.
- **CR updated: `enabled` false** → stage skipped; existing orgs **preserved** (not deleted); status lists cleared.
- **CR deleted** → no finalizer; orgs are left (manual cleanup). In-memory state forgotten.
- **User added to a 2nd tenant** → gains an aggregate org + mirrors on the next reconcile (burst window catches new SSO logins within seconds).
- **User loses a tenant** → that tenant's content pruned from their view (once inputs are complete).
- **User loses all tenants** → after the zero-tenant state persists for `orgAbsenceGrace` (a tenant org transiently missing from the listing must not wipe and rebuild a sole-tenant user's view), the org's mirror content — mirror datasources (live tenant credentials), tenant mirrors, shared copies — is purged; the org itself becomes a reap candidate (and is never reaped while it holds the user's own dashboards).
- **User disabled** → org preserved; not reconciled.
- **User deleted from Grafana** → org reaped after the grace (subject to the 404/non-404 delete handling).
- **Tenant added/removed** → bundles rebuilt; burst window shortens detection latency.
- **Source folder CR renamed/deleted** → mirror folders re-derived; genuine absence → top-folder fallback; transient → deferred.
- **Transient tenant read failure** → bundle incomplete → orphan deletion deferred for affected users → `PartialMirror`; self-heal still runs.
- **Operator restart** → caches/timers reset → deletions merely delayed (grace restarts), never premature.
- **Scale (>1000 orgs / users / dashboards)** → all reads paginate with a no-progress guard; org reap survives pagination-shift snapshot misses via the time-based grace.
- **Manual edit of a mirror** → datasource corrected next reconcile; dashboard re-pushed when it diverges from the cached hash; deleted mirror re-pushed via self-heal.
- **Duplicate CR on same instance** → newest blocks (`Blocked`); oldest keeps managing.

---

## 13. Invariants & guarantees

- **Uncertain input never drives deletion**: incomplete bundles → skip orphan deletion; transient reads → defer, not delete/relocate; union build failure → protect, not wipe.
- **Idempotent**: deterministic mirror UIDs; re-running rewrites is a no-op; 404 on delete is success.
- **No cross-tenant leak**: union header scoped to the DS's allowed tenants ∩ the user's tenants.
- **No browser-reload churn**: dashboard hash cache; stable sorted status; no relocation on transient folder reads.
- **Mirrors only in aggregate orgs**: containment guard refuses to write into tenant orgs; strays reported, never mirrored/deleted.
- **One CR per instance** enforced (oldest wins; duplicates blocked, non-destructively).

---

## 14. Known limitations

- Auto-reap of an aggregate org typically **fails against real Grafana** (400 while the auto-added admin is a member) → orgs linger for manual cleanup (non-fatal). Removing the admin before delete is a possible future improvement (needs live validation).
- Owner-deleted-mid-reconcile leaves a bounded one-reconcile dual-writer window (mitigated, not eliminated).
- Orphan mirror **folders** whose source disappears while the tenant is only transiently unreadable are deferred, not immediately reaped.
- SSO org-mapping for a tenant whose org is mid-creation is transiently incomplete (self-heals next cycle).
