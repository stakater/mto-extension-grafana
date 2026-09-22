<!-- vale off -->
# Tenant Operator Grafana Extension
<!-- vale on -->

This repository provides the `Grafana` extension for the Tenant Operator, enabling
multi-tenant Grafana organizations with SSO integration.

<!-- vale off -->
## Table of contents

- [Quick start](#quick-start)
- [Architecture](#architecture)
- [Development](#development)
    - [Code changes](#code-changes)
    - [Running locally](#running-locally)
    - [Testing](#testing)
    - [Debugging](#debugging)
- [SSO configuration](#sso-configuration)
    - [Overview](#overview)
    - [SSO modes](#sso-modes)
    - [Group-to-role mapping](#group-to-role-mapping)
    - [Testing SSO locally](#testing-sso-locally)
- [Aggregated views](#aggregated-views)
- [Reference](#reference)
    - [CRD specification](#crd-specification)
    - [Example configurations](#example-configurations)
    - [Make targets](#make-targets)
    - [Repository structure](#repository-structure)
- [Troubleshooting](#troubleshooting)
    - [SSO issues](#sso-issues)
    - [Controller issues](#controller-issues)
    - [Common issues](#common-issues)
<!-- vale on -->

---

## Quick start

### Prerequisites

- `go`, `docker`, `kubectl`, `make`
- `helm` (optional)

### Setup

```sh
# 1. Set GHCR credentials (token needs read:packages scope)
export GHCR_USERNAME=<your-github-username>
export GHCR_TOKEN=<your-github-token>

# 2. Build and deploy to Kind
make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
make deploy-core IMG=ghcr.io/stakater/mto-extension-grafana:dev

# 3. Apply sample resources
kubectl apply -f test/manifests/grafana-extension.yaml
kubectl apply -f test/manifests/tenant.yaml
kubectl apply -f test/manifests/datasource-loki.yaml
kubectl apply -f test/manifests/dashboard-loki.yaml
```

### Access Grafana

```sh
kubectl port-forward svc/grafana-service -n telemetry 3000:3000
```

```sh
# Get admin password
kubectl get secret grafana-admin-credentials -n telemetry \
  -o jsonpath='{.data.GF_SECURITY_ADMIN_PASSWORD}' | base64 -d
```

Open `http://localhost:3000` (user: `admin`)

---

## Architecture

```text
┌─────────────────────────────────────────────────────────────────────────────┐
│                              Kubernetes Cluster                             │
├─────────────────────────────────────────────────────────────────────────────┤
│                                                                             │
│  ┌─────────────────┐       ┌──────────────────┐       ┌──────────────────┐  │
│  │   Tenant CRs    │       │  Grafana CR (MTO │       │ GrafanaDashboard │  │
│  │ (tenant-a, b..) │       │    Extension)    │       │ GrafanaDataSource│  │
│  └────────┬────────┘       └────────┬─────────┘       └────────┬─────────┘  │
│           │                         │                          │            │
│           └─────────────┬───────────┴──────────────────────────┘            │
│                         ▼                                                   │
│           ┌─────────────────────────────┐                                   │
│           │  MTO Extension Controller   │                                   │
│           └─────────────┬───────────────┘                                   │
│                         │                                                   │
│           ┌─────────────┼───────────────┐                                   │
│           ▼             ▼               ▼                                   │
│  ┌────────────┐  ┌────────────┐  ┌─────────────┐                            │
│  │ Create Org │  │   Sync     │  │  Configure  │                            │
│  │ per Tenant │  │ Dashboards │  │  SSO (Dex)  │                            │
│  └────────────┘  │ DataSources│  └──────┬──────┘                            │
│                  └────────────┘         │                                   │
│                                         ▼                                   │
│                               ┌──────────────────┐                          │
│                               │     Grafana      │◄── Users via Dex/Keycloak│
│                               └──────────────────┘                          │
└─────────────────────────────────────────────────────────────────────────────┘
```

### Components

| Component | Description |
|-----------|-------------|
| **MTO Extension Controller** | Watches `Tenant` and `Grafana` CRs, creates Grafana orgs per tenant, syncs dashboards/datasources |
| **Grafana Operator** | Manages Grafana instance lifecycle |
| **Grafana** | Visualization platform with org-based tenant isolation |
| **Dex** | OIDC provider federating to upstream IDP |
| **Keycloak** | Identity provider for users/groups |

### Reconciliation flow

1. `Tenant` CR created (e.g., `tenant-a`)
1. Controller creates corresponding Grafana organization
1. `GrafanaDashboard`/`GrafanaDataSource` CRs with matching annotations sync to tenant org
1. Users logging in via SSO map to organizations based on group membership

---

## Development

### Code changes

```sh
# 1. Edit code in internal/controller/ or internal/client/

# 2. Regenerate manifests (if API types changed)
make manifests generate

# 3. Lint and format
make fmt vet lint

# 4. Run unit tests
make test

# 5. Rebuild and redeploy
make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
make deploy-core IMG=ghcr.io/stakater/mto-extension-grafana:dev
```

### Running locally

Run the controller on your machine (faster iteration):

```sh
make install-dependencies install
make run
```

### Testing

#### Unit tests

```sh
make test                    # Standard output
make test VERBOSE=1          # Verbose
make test VERY_VERBOSE=1     # Very verbose (ginkgo -vv)
make test LABEL="unit"       # Filter by label
```

#### E2E tests

```sh
# Deploy full stack with SSO
make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
make deploy IMG=ghcr.io/stakater/mto-extension-grafana:dev

# Run E2E tests
make test-e2e
```

See [test/e2e/README.md](test/e2e/README.md) for E2E coverage details.

### Debugging

```sh
# Controller logs
kubectl logs -n mto-extension-grafana-system \
  deploy/mto-extension-grafana-controller-manager -f

# Extension CR status
kubectl get grafana -A
kubectl describe grafana <name> -n mto-extension-grafana-system

# Tenant resources
kubectl get tenants -A

# Grafana Operator resources
kubectl get grafanas,grafanadashboards,grafanadatasources -A

# Events
kubectl get events -n mto-extension-grafana-system --sort-by='.lastTimestamp'
```

---

## SSO configuration

### Overview

The extension maps users to tenant-specific Grafana organizations based on IDP group membership.

**Authentication flow:**

```text
┌──────────┐      ┌─────┐      ┌─────────┐      ┌───────────────────┐
│   IDP    │ ───► │ Dex │ ───► │ Grafana │ ───► │ MTO Extension     │
│(Keycloak)│      │     │      │         │      │ (org/role mapper) │
└──────────┘      └─────┘      └─────────┘      └───────────────────┘
     │                              │                    │
     │                              │                    │
     ▼                              ▼                    ▼
  users & groups             OIDC login with       maps groups to
  with `groups` claim        `groups` claim        tenant orgs & roles
```

**How it works:**

- The extension does not perform authentication - it configures Grafana's OAuth
- IDP (e.g., Keycloak) must issue tokens with a `groups` claim
- The extension's `tenantRoleMapping` maps groups like `tenant-myapp-owners` to Grafana org roles

### SSO modes

Configure SSO via `spec.sso.mode` in the Grafana CR:

| Mode | Use case |
|------|----------|
| `disabled` | No SSO - use Grafana's built-in auth only |
| `inline` | SSO config defined directly in the CR (good for development) |
| `secret` | SSO config stored in a Kubernetes Secret (recommended for production) |

#### SSO secret reference

When using `mode: secret`, create a Kubernetes Secret in the **same namespace** as the
Grafana extension CR. The secret must contain the following keys:

| Key | Required | Description |
|-----|----------|-------------|
| `issuer` | yes | OIDC provider URL |
| `clientId` | yes | OAuth2 client ID |
| `clientSecret` | yes | OAuth2 client secret |
| `redirectUri` | yes | Grafana OAuth callback URL |
| `scope` | no | OAuth2 scopes (default: `openid email profile groups offline_access`) |
| `authUrl` | no | Authorization endpoint (default: `{issuer}/dex/auth`) |
| `tokenUrl` | no | Token endpoint (default: `{issuer}/dex/token`) |
| `apiUrl` | no | UserInfo endpoint (default: `{issuer}/dex/api`) |

Example secret:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: grafana-sso-credentials
  namespace: mto-extension-grafana-system
type: Opaque
stringData:
  issuer: https://dex.example.com
  clientId: grafana-client
  clientSecret: my-client-secret
  redirectUri: https://grafana.example.com/login/generic_oauth
```

Then reference it in the Grafana CR:

```yaml
spec:
  sso:
    mode: secret
    secretRef:
      name: grafana-sso-credentials
```

**Cache labeling:** The controller automatically adds the label `mto.grafana/sso-secret: "true"`
to referenced SSO secrets on first reconcile. This label scopes the Secret informer cache so that
only SSO secrets are watched, reducing memory overhead in large clusters. No manual labeling is
required.

### Group-to-role mapping

The extension maps IDP groups to Grafana organization roles using two Grafana SSO settings:

| Setting | Purpose |
|---------|---------|
| `orgMapping` | Maps groups to specific orgs with roles: `group:orgID:role` |
| `roleAttributePath` | JMESPath for cluster-admin detection only |

**How roles are assigned:**

1. `orgMapping` handles per-tenant role assignment (owner→Admin, editor→Editor, viewer→Viewer)
1. `roleAttributePath` only detects cluster admins (returns `grafanaadmin` or `None`)
1. Users get roles from `orgMapping` for each organization they belong to

Default patterns use the format `tenant-{{ .Tenant }}-{{ .Role }}s`:

| Tenant Role | Default Pattern | Grafana Role |
|-------------|-----------------|--------------|
| `owner` | `tenant-{tenant}-owners` | Admin |
| `editor` | `tenant-{tenant}-editors` | Editor |
| `viewer` | `tenant-{tenant}-viewers` | Viewer |

**Example:** For tenant `myapp`, a user in group `tenant-myapp-editors` gets **Editor** role in the **myapp** organization.

**Cluster admins** are mapped using the `admin` role with pattern `clusteradmin || cluster-admin` (assigns GrafanaAdmin server-wide privileges).

**Template functions and alternatives (owner, editor, viewer):** these patterns support `upper` and `lower` (for example `{{ .Tenant | upper }}`), and several alternatives can be separated by `||`. Each alternative becomes its own `org_mapping` entry, so one role can match IDP groups with different naming conventions:

```yaml
spec:
  tenantRoleMapping:
    owner:
      grafanaRole: admin
      pattern: "dlg-tier2-{{ .Tenant | upper }}-owner || dlg-tier2-{{ .Tenant }}-owner"
```

For tenant `plankton`, both `dlg-tier2-PLANKTON-owner` and `dlg-tier2-plankton-owner` map to **Admin** in the **plankton** organization. Grafana matches group names case-sensitively, so the spelling in the pattern must match the IDP group exactly.

Three rules apply:

- An alternative without `{{ .Tenant }}` (for example `platform-admins`) matches that group in **every** tenant organization.
- A rendered group must not contain whitespace, commas, colons, pipes, braces, quotes, brackets or asterisks, and must not end with a backslash. Grafana uses those to tokenize `org_mapping`, so such an alternative is dropped and logged as an error instead of being sent. A literal colon can be written as `\:`, which Grafana reads as an escaped colon.
- The `admin` pattern is matched literally and supports `||`. Alternatives containing template syntax, quotes, backslashes or pipes are dropped and logged, because they would break the `role_attribute_path` expression for every login.

**Upgrade note:** before `||` support for tenant roles, a tenant pattern that contained `||` was sent to Grafana as one literal, and Grafana split it so that only the last alternative could match. Every alternative now matches, so review any existing tenant pattern that contains `||` before upgrading.

#### Role hierarchy

```text
GrafanaAdmin  (server-wide admin, access to all orgs)
     │
   Admin      (org-level, full control within org)
     │
   Editor     (org-level, can edit dashboards/alerts)
     │
   Viewer     (org-level, read-only access)
     │
   None       (no access, login denied if fallback=deny)
```

#### Multi-org role assignment

Users can have different roles in different organizations based on their group membership:

```text
User with groups: [tenant-app1-owners, tenant-app2-editors]
  → app1 org: Admin (from tenant-app1-owners)
  → app2 org: Editor (from tenant-app2-editors)
```

### Testing SSO locally

The demo stack includes a pre-configured Dex instance connected to an external Keycloak.

1. Deploy with SSO enabled:

   ```sh
   make deploy
   ```

1. Port-forward services:

   ```sh
   kubectl port-forward -n telemetry svc/grafana-service 3000:3000
   kubectl port-forward -n dex svc/dex 5556:5556
   ```

1. Create test tenants:

   ```sh
   kubectl apply -f test/manifests/tenant-a.yaml
   kubectl apply -f test/manifests/tenant-b.yaml
   ```

1. Open `http://localhost:3000` and click "Sign in with Dex"

**Keycloak configuration:**

The demo uses an external Keycloak instance configured in `test/dex/dex-keycloak-connector.yaml`. To use a different Keycloak:

1. Update the secret config in `test/dex/keycloak-connector-secret.yaml` with your Keycloak details
1. Base64 encode and update the `config` field in `test/dex/dex-keycloak-connector.yaml`
1. Redeploy with `make deploy`

---

## Datasources and dashboards

For detailed guidance on deploying `GrafanaDatasource` and `GrafanaDashboard` CRs — including required fields, UID rules, tenant header setup, datasource UID rewriting, folder placement, scaffolding annotations, and lifecycle behavior — see the [User Guide](docs/user-guide.md).

---

<!-- vale off -->
## Aggregated views

For users that belong to multiple tenant orgs, the controller can create one extra Grafana org per user — `Aggregate View — <login>` — that mirrors the dashboards, datasources, and folders from every tenant org they have access to. Removes the need to switch orgs to look at different tenants.

Enable via the `Grafana` CR:

```yaml
spec:
  aggregatedViews:
    enabled: true
    folderPrefix: "Tenant {{ .Tenant }} — "   # optional; {{ .Tenant }} is the only variable
    useMinTenantRole: false                   # optional; see "Role policy" below
    mirrorManualDashboards: false             # optional; see "Manual dashboards" below
    gitOpsViewDashboards: false               # optional; see "View dashboards as code" below
    unionTraceDatasource:                     # optional; see "Cross-tenant traces" below
      enabled: false
```

**Role policy (`useMinTenantRole`).** Default `false`: every owner is **Viewer** in their aggregated view, regardless of their role in the underlying tenants. Safe (no privilege escalation) but Grafana Explore — needed for ad-hoc queries and traces — requires Editor+ and is therefore unavailable from the aggregated view; users switch to a tenant org for Explore.

Set `useMinTenantRole: true` to grant the owner the **minimum** of their tenant org roles (Admin > Editor > Viewer). If they are Editor+ in every tenant they belong to, they get Editor in their aggregated view and can use Explore. If ANY tenant restricts them to Viewer, the aggregated view is Viewer too — preserving the most restrictive tenant's intent. Editor in Grafana cannot manage org membership, so this does not enable cross-tenant content leakage via invites.

**Manual dashboards (`mirrorManualDashboards`).** Default `false`: only `GrafanaDashboard` CRs are mirrored — dashboards created manually via the Grafana UI/API are invisible in aggregated views until promoted to GitOps. Set `true` to also discover and mirror manual (ClickOps) dashboards in each tenant org. Use case: developers iterate dashboards in the UI before committing to GitOps and want their in-flight work visible in the aggregated view immediately. CR-backed dashboards win on UID conflict. Cost: one extra `/api/search` + one `/api/dashboards/uid/...` GET per manual dashboard per tenant per reconcile — short-circuited by hash caches when nothing changed.

**Cross-tenant traces (`unionTraceDatasource`).** Default `false`. Multi-tenant Tempo isolates trace data per tenant via the `X-Scope-OrgID` header, so a per-tenant datasource only ever returns one tenant's spans — a request that crosses tenants can't be followed end-to-end. Set `unionTraceDatasource.enabled: true` to additionally provision one **union** Tempo datasource (`<name> (all tenants)`) in each aggregated-view org, scoped to that user's tenants (`X-Scope-OrgID: tenantA|tenantB|…`). Tempo merges those partitions on read, so a single trace shows the full cross-tenant flow. It is **access-preserving** (the union only spans tenants already in the user's view) and **additive** (per-tenant datasources stay). Tempo only — it requires a synchronized Tempo `GrafanaDatasource` carrying an `X-Scope-OrgID` header; a datasource without one is skipped with a warning. A user in a single tenant gets no union datasource (it would duplicate their per-tenant copy). Grafana Explore needs Editor+, so pair with `useMinTenantRole: true` to query it from Explore.

**View dashboards as code (`gitOpsViewDashboards`).** Default `false`. Some dashboards only make sense inside an aggregated view — most obviously one querying the union Tempo datasource, which has no counterpart in any tenant org and so could previously only be built by hand. Set `true` and a `GrafanaDashboard` annotated `mto.grafana/aggregate-view: "true"` is pushed into the aggregated-view org of every user who qualifies for it, instead of into tenant orgs. Datasource refs are authored as the plain **base** UID (`tempo`); the operator substitutes, per reader, the union datasource when they have two or more in-scope tenants for it, that tenant's own datasource when they have exactly one, and delivers nothing when they have none — so one file gives each reader a dashboard covering exactly the tenants they are entitled to. Copies are operator-owned (`m-g-` UIDs, tagged `mto-gitops-view`) in a folder set by `mto.grafana/aggregate-view-folder` (default `Platform Dashboards`); a reader's edit is reverted on the next reconcile and a deleted copy is re-pushed. Opting a dashboard in makes it **view-only** — it is removed from tenant orgs, announced with a `GitOpsViewDashboardScopeChanged` event. Only inline `spec.json` is supported. Per-dashboard delivery and per-reader withheld reasons are in `status.gitOpsViewDashboards` and `status.aggregatedViews[]`.

**Mirror self-heal.** Mirror **datasources** are re-asserted on every reconcile, so any manual edit or deletion is corrected within one cycle (~10s) — the operator's model is the source of truth. Mirror **dashboards** are hash-cached to avoid reloading users' browsers; a deleted one is detected (expected UID absent) and re-pushed on the next reconcile.

Lifecycle: removing a user from a tenant prunes that tenant's content from their view; losing all tenant memberships deletes the org. Per-user state is in `status.aggregatedViews`.

For the full user/admin guide (config, GitOps vs ClickOps, permissions, troubleshooting), see [docs/aggregated-views.md](docs/aggregated-views.md); for the per-branch engineering reference, see [docs/aggregated-views-behavior.md](docs/aggregated-views-behavior.md).
<!-- vale on -->

---

## Reference

### CRD specification

The extension is configured via `Grafana` CR (`grafanas.telemetry.tenantoperator.stakater.com`).

#### Core fields

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `spec.server.name` | string | required | Grafana instance name |
| `spec.server.namespace` | string | required | Grafana instance namespace |
| `spec.deletionPolicy` | enum | `Delete` | `Delete` or `Orphan` |
| `spec.scaffolding.mode` | enum | `OnAnnotation` | `OnAnnotation`, `Always`, `Never`, `OnLabel` |
| `spec.sso.mode` | enum | `secret` | `secret`, `inline`, or `disabled` |

> **One CR per instance.** Exactly one `Grafana` CR may target a given Grafana instance (`spec.server.name`/`spec.server.namespace`). The instance's orgs, datasources, and dashboards are discovered globally and carry no per-CR ownership, so two CRs on the same instance would delete each other's aggregated-view orgs and mirrors. If a duplicate is created, the operator keeps the **longest-established** CR reconciling (earliest `metadata.creationTimestamp`; ties break on `<namespace>/<name>`) and blocks the newcomer with a `Blocked` Ready condition and a `DuplicateInstanceTarget` event — so an accidental duplicate can never seize the instance from the CR already managing it.

#### SSO IDP configuration (`spec.sso.idp`)

| Field | Default | Description |
|-------|---------|-------------|
| `issuer` | required | OIDC provider URL |
| `clientId` | required | OAuth2 client ID |
| `clientSecret` | required | OAuth2 client secret |
| `redirectUri` | required | Grafana callback URL |
| `scope` | `openid email profile groups offline_access` | OAuth2 scopes |
| `authUrl` | `{{ issuer }}/dex/auth` | Authorization endpoint |
| `tokenUrl` | `{{ issuer }}/dex/token` | Token endpoint |
| `apiUrl` | `{{ issuer }}/dex/api` | UserInfo endpoint |
| `loginAttributePath` | `preferred_username` | JMESPath for username |
| `orgAttributeName` | `groups` | Claim for org mapping |
| `roleAttributeName` | `groups` | Claim for role mapping |

#### Tenant role mapping (`spec.tenantRoleMapping`)

Each role (`admin`, `owner`, `editor`, `viewer`) has two fields:

| Field | Description |
|-------|-------------|
| `pattern` | Group name to match against IDP group claims; `\|\|` separates alternatives. For `owner`, `editor` and `viewer` it is a Go template with `{{ .Tenant }}`, `{{ .Role }}` and the `upper` / `lower` functions. The `admin` pattern is matched literally |
| `grafanaRole` | Grafana role to assign: `grafanaadmin`, `admin`, `editor`, `viewer`, `none` |

**Defaults:**

| Role | Default Pattern | Default Grafana Role |
|------|-----------------|----------------------|
| `admin` | `clusteradmin \|\| cluster-admin` | `grafanaadmin` |
| `owner` | `tenant-{{ .Tenant }}-{{ .Role }}s` | `admin` |
| `editor` | `tenant-{{ .Tenant }}-{{ .Role }}s` | `editor` |
| `viewer` | `tenant-{{ .Tenant }}-{{ .Role }}s` | `viewer` |

**Additional fields:**

| Field | Default | Description |
|-------|---------|-------------|
| `tieBreakStrategy` | `highest` | When two roles map the same group to the same org: `highest`, `lowest`, `deny`. Alternatives of one role that render to the same group are merged first and never trigger the strategy |
| `fallback` | `deny` | When no role matches: `deny`, `allow`, `viewer`, `editor`, `admin` |

### Example configurations

#### Minimal (SSO disabled)

```yaml
apiVersion: telemetry.tenantoperator.stakater.com/v1alpha1
kind: Grafana
metadata:
  name: grafana-extension
  namespace: mto-extension-grafana-system
spec:
  server:
    name: grafana
    namespace: telemetry
  sso:
    mode: disabled
  scaffolding:
    mode: OnAnnotation
  deletionPolicy: Delete
```

#### With inline SSO

```yaml
apiVersion: telemetry.tenantoperator.stakater.com/v1alpha1
kind: Grafana
metadata:
  name: mto-extension-grafana
  namespace: mto-extension-grafana-system
spec:
  server:
    name: grafana
    namespace: telemetry
  sso:
    mode: inline
    idp:
      issuer: http://dex.dex.svc.cluster.local:5556
      clientId: grafana-client
      clientSecret: <your-secret>
      redirectUri: http://localhost:3000/login/generic_oauth
      authUrl: http://localhost:5556/auth
      tokenUrl: http://dex.dex.svc.cluster.local:5556/token
      apiUrl: http://dex.dex.svc.cluster.local:5556/userinfo
      loginAttributePath: preferred_username
      orgAttributeName: groups
      roleAttributeName: groups
  tenantRoleMapping:
    admin:
      grafanaRole: grafanaadmin
      pattern: clusteradmin || cluster-admin
    owner:
      grafanaRole: admin
      pattern: tenant-{{ .Tenant }}-{{ .Role }}s
    editor:
      grafanaRole: editor
      pattern: tenant-{{ .Tenant }}-{{ .Role }}s
    viewer:
      grafanaRole: viewer
      pattern: tenant-{{ .Tenant }}-{{ .Role }}s
    tieBreakStrategy: highest
    fallback: deny
  scaffolding:
    mode: OnAnnotation
  deletionPolicy: Delete
```

#### With secret reference

```yaml
apiVersion: telemetry.tenantoperator.stakater.com/v1alpha1
kind: Grafana
metadata:
  name: mto-extension-grafana
  namespace: mto-extension-grafana-system
spec:
  server:
    name: grafana
    namespace: telemetry
  sso:
    mode: secret
    secretRef:
      name: grafana-sso-credentials
  tenantRoleMapping:
    admin:
      grafanaRole: grafanaadmin
      pattern: clusteradmin || cluster-admin
    owner:
      grafanaRole: admin
      pattern: tenant-{{ .Tenant }}-{{ .Role }}s
    editor:
      grafanaRole: editor
      pattern: tenant-{{ .Tenant }}-{{ .Role }}s
    viewer:
      grafanaRole: viewer
      pattern: tenant-{{ .Tenant }}-{{ .Role }}s
    tieBreakStrategy: highest
    fallback: deny
  scaffolding:
    mode: OnAnnotation
  deletionPolicy: Delete
```

### Make targets

| Target | Description |
|--------|-------------|
| `make docker-build` | Build controller image |
| `make deploy-core` | Deploy minimal stack (dependencies + controller) |
| `make deploy` | Deploy full stack with SSO (core + Dex + DCO) |
| `make test` | Run unit tests |
| `make test-e2e` | Run E2E tests |
| `make run` | Run controller locally |
| `make manifests` | Generate CRDs and RBAC |
| `make fmt vet lint` | Format and lint code |

#### Deploy phases

`make deploy` runs two phases: `deploy-core` then `deploy-demo`.

##### Phase 1: deploy-core

This phase sets up the Kind cluster, dependencies, and controller:

1. **Cluster** - Creates or updates a Kind cluster via `make cluster`
1. **Load image** - If `IMG` exists locally, loads it into Kind; otherwise pulls from registry
1. **Pull secret** - Creates `saap-dockerconfigjson` secret for GHCR access
1. **Dependencies** - Installs in order:
   - Tenant CRD (`hack/e2e/tenant-crd.yaml`)
   - Prometheus Operator (bundle YAML)
   - cert-manager (bundle YAML)
   - Grafana Operator (Helm)
   - Grafana instance in `telemetry` namespace (`test/manifests/grafana.yaml`)
1. **Extension CRDs** - Applies CRDs from `config/crd` and waits for establishment
1. **Controller** - Builds and applies manifests from `config/default`, waits for rollout

##### Phase 2: deploy-demo

This phase adds SSO and the demo instance for E2E tests:

1. **DCO pull secret** - Creates GHCR pull secret in `dex` namespace
1. **Dex** - Installs via Helm (`helm/dex/values.yaml`) into `dex` namespace
1. **DCO** - Installs Dex Config Operator from `ghcr.io/stakater/charts/dex-config-operator`
1. **Demo manifests** - Applies Dex-Keycloak connector, Dex-Grafana client, Dex config, and demo instance (`test/manifests/grafana-ext-inline-demo.yaml`)
1. **Wait** - Waits for Grafana extension and deployment to be ready

**Result:** A Kind cluster with Prometheus Operator, cert-manager, Grafana Operator, Grafana instance, Dex, DCO, and the MTO extension controller.

### Repository structure

```text
api/v1alpha1/           # CRD Go types
cmd/                    # Controller entrypoint
internal/
  controller/           # Reconciliation logic
  client/               # Grafana API client
  utils/                # Shared utilities
config/
  crd/                  # Custom Resource Definitions
  rbac/                 # RBAC manifests
  default/              # Kustomize deployment base
  manager/              # Controller manager config
test/
  manifests/            # Sample CRs for testing
  e2e/                  # E2E test suite
  dex/                  # Dex configuration
helm/                   # Helm value files for dependencies
```

---

## Troubleshooting

### SSO issues

#### Check current SSO settings

```sh
# Get Grafana pod
kubectl get pods -n <grafana-namespace> -l app.kubernetes.io/name=grafana

# Check SSO settings via API
kubectl exec -n <grafana-namespace> <grafana-pod> -- \
  wget -q -O - --header="Authorization: Basic $(echo -n admin:<password> | base64)" \
  http://localhost:3000/api/v1/sso-settings/generic_oauth
```

#### Verify roleAttributePath

Should only contain cluster-admin patterns:

```text
contains(join(' ', groups), 'clusteradmin') && 'grafanaadmin' || 'None'
```

Should NOT contain tenant-specific patterns (those are handled by orgMapping).

#### Verify orgMapping

Should contain entries for each tenant:

```text
tenant-myapp-owners:2:Admin,
tenant-myapp-editors:2:Editor,
tenant-myapp-viewers:2:Viewer
```

#### User gets wrong role

If a user gets the same role in all orgs instead of per-org roles:

1. Check that `roleAttributePath` doesn't include tenant patterns
1. Verify `orgMapping` has correct `group:orgID:role` entries
1. Check controller logs for SSO configuration errors

```sh
kubectl logs -n mto-extension-grafana-system \
  deploy/mto-extension-grafana-controller-manager | grep -i sso
```

### Controller issues

#### Extension not reconciling

```sh
# Check extension status
kubectl get grafana -A
kubectl describe grafana <name> -n mto-extension-grafana-system

# Check for errors
kubectl logs -n mto-extension-grafana-system \
  deploy/mto-extension-grafana-controller-manager --tail=100 | grep -i error
```

#### Tenant orgs not created

```sh
# Verify tenants exist
kubectl get tenants -A

# Check Grafana orgs via API
kubectl exec -n <grafana-namespace> <grafana-pod> -- \
  wget -q -O - --header="Authorization: Basic $(echo -n admin:<password> | base64)" \
  http://localhost:3000/api/orgs
```

### Common issues

| Issue | Cause | Solution |
|-------|-------|----------|
| User can't login | `fallback: deny` and no matching groups | Add user to correct IDP groups or change fallback |
| User is Admin everywhere | Tenant patterns in `roleAttributePath` | Upgrade to latest version (fixed in 0.0.3+) |
| Dashboards not syncing | Missing annotations | Add `mto.grafana/tenant` annotation to dashboard |
| SSO not working | Wrong issuer/callback URLs | Verify `authUrl`, `tokenUrl` match Dex/IDP config |
