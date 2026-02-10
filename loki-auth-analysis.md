# Loki Static Mode Authentication Analysis

## 1. How Loki Auth Works with Static Mode (Verified from Source Code)

### Why Bearer Token Is Used

In LokiStack static tenant mode, every client (Grafana reading logs, OTel Collector writing logs) must prove its identity. Loki uses OIDC for this. The flow:

1. A Kubernetes ServiceAccount (e.g., `grafana-instance-sa`) gets a **projected token** — a short-lived JWT signed by the kube-apiserver
2. The client sends this token as `Authorization: Bearer <token>` in every request to Loki
3. Loki's gateway validates the JWT by checking its signature against the Kubernetes OIDC provider

The token's `sub` claim contains the SA identity (e.g., `system:serviceaccount:otel-monitoring:grafana-instance-sa`). Loki matches this against its RBAC roleBindings to decide access.

```
Client (Grafana/Collector)
  |
  |  Authorization: Bearer <projected-sa-token>
  |  X-Scope-OrgID: otel-grafana-demo-1
  v
Loki Gateway
  |
  |  1. Extract Bearer token
  |  2. Validate JWT via OIDC discovery
  |  3. Check sub claim against RBAC roles
  |  4. Forward to Loki backend if authorized
  v
Loki Backend (read/write logs)
```

### How 2 Certs Get Involved

When the gateway validates the Bearer token, it makes **two HTTPS calls** to two different hosts:

```
Step 1 - OIDC Discovery:
  GET https://kubernetes.default.svc/.well-known/openid-configuration
  TLS cert signed by: service-network-signer CA
  Needs: service-network-signer in trust pool

Step 2 - Fetch JWKS (signing keys):
  GET https://api.ocpinfra01.example.com:6443/openid/v1/jwks
  TLS cert signed by: ExternalRootCA
  Needs: ExternalRootCA in trust pool
```

The gateway needs **both CAs** in its trust pool to complete token validation. But it can only load one (see Root Cause below).

### Why Two Different Hosts Need Two Different CAs

This is not a design choice. It's how Kubernetes OIDC works.

The gateway calls the issuerURL for OIDC discovery:

```
GET https://kubernetes.default.svc/.well-known/openid-configuration

Response:
{
  "issuer": "https://kubernetes.default.svc",
  "jwks_uri": "https://api.ocpinfra01.example.com:6443/openid/v1/jwks"
}
```

Kubernetes hardcodes the external API URL for `jwks_uri` in the OIDC discovery document. We don't control this.

```
kubernetes.default.svc          -> internal service -> cert signed by service-network-signer
api.ocpinfra01.example.com:6443    -> external API     -> cert signed by ExternalRootCA
```

Same kube-apiserver, two different hostnames, two different certificates, two different CAs.

### Root Cause - Why 2 CAs Fail

The LokiStack gateway uses the [Observatorium API](https://github.com/observatorium/api) which uses [`coreos/go-oidc`](https://github.com/coreos/go-oidc).

#### Step 1: CA is loaded from `issuerCAPath`

From [observatorium/api authentication/oidc.go](https://github.com/observatorium/api/blob/main/authentication/oidc.go):

```go
// Reads the CA file you specified in LokiStack CR
IssuerRawCA, err := os.ReadFile(config.IssuerCAPath)

// Creates a TLS config with ONLY this CA
if config.issuerCA != nil {
    t.TLSClientConfig = &tls.Config{
        RootCAs: x509.NewCertPool(),   // NEW empty pool
    }
    t.TLSClientConfig.RootCAs.AddCert(config.issuerCA)
}
```

**Critical detail:** `x509.NewCertPool()` creates an **empty** certificate pool. Only the CA from `issuerCAPath` is added. System CAs are NOT included.

#### Step 2: One HTTP client for everything

```go
client := &http.Client{
    Timeout:   5 * time.Second,
    Transport: t,   // Transport with the single-CA TLS config
}
```

This client is passed to `go-oidc` via `oidc.ClientContext()`.

#### Step 3: go-oidc stores and reuses this client

From [coreos/go-oidc oidc.go](https://github.com/coreos/go-oidc/blob/v3/oidc/oidc.go):

```go
// NewProvider stores the custom client
func NewProvider(ctx context.Context, issuer string) (*Provider, error) {
    return &Provider{
        client: getClient(ctx),  // Stores YOUR custom client
    }, nil
}

// remoteKeySet reuses it for JWKS
func (p *Provider) remoteKeySet() KeySet {
    if p.client != nil {
        ctx = ClientContext(ctx, p.client)  // Same client -> same TLS config
    }
    p.commonRemoteKeySet = NewRemoteKeySet(ctx, p.jwksURL)
}
```

**The same HTTP client** (with the same CA pool) is used for both OIDC discovery AND JWKS fetching.

#### Step 4: Only first PEM block is parsed

```go
block, _ := pem.Decode(config.IssuerRawCA)
config.issuerCA, err = x509.ParseCertificate(block.Bytes)
```

**`pem.Decode` reads only the FIRST PEM block.** Only the first certificate in the combined CA file is loaded. The second certificate is ignored.

#### Your Setup

```
loki-manual-ca contains:
  +---------------------------+
  | service-network-signer    |  <- pem.Decode reads THIS (first block)
  | (for kubernetes.default)  |
  +---------------------------+
  | ExternalRootCA                |  <- IGNORED (second PEM block)
  | (for api.ocpinfra01)      |
  +---------------------------+

Result:
  CertPool contains: [service-network-signer]

  Discovery -> kubernetes.default.svc    -> OK (CA in pool)
  JWKS      -> api.ocpinfra01.example.com    -> FAIL (ExternalRootCA NOT in pool)
```

---

## 2. Dex Approach - Complete Change List

### Why Dex Solves the CA Problem

```
Current (Kubernetes OIDC):
  issuerURL:  https://kubernetes.default.svc        -> CA: service-network-signer
  jwks_uri:   https://api.ocpinfra01.example.com:6443   -> CA: ExternalRootCA
  Two different hosts, two CAs, but gateway only loads first CA from PEM

With Dex:
  issuerURL:  https://dex-dex-instance.apps.ocpinfra01.example.com/dex
  jwks_uri:   https://dex-dex-instance.apps.ocpinfra01.example.com/dex/keys
  Same host, one CA covers both endpoints
```

### The Problem with Dex for Service-to-Service

LokiStack static mode has **one OIDC config per tenant**:

```yaml
authentication:
  - tenantId: otel-grafana-demo-1
    oidc:
      issuerURL: ...   # ALL clients for this tenant must use this issuer
```

If you switch to Dex, **every client** must authenticate with Dex tokens:

| Client | Current (K8s OIDC) | With Dex |
|--------|-------------------|----------|
| Grafana (reads logs) | SA projected token | Needs Dex token |
| OTel Collector (writes logs) | SA projected token | Needs Dex token |

Dex does **not** support OAuth2 client credentials grant (machine-to-machine). This means the collector has no way to get a Dex token programmatically.

### Changes Required

#### 1. New Dex Client CR

```yaml
apiVersion: auth.stakater.com/v1alpha1
kind: Client
metadata:
  name: loki
  namespace: dex-instance
spec:
  enabled: true
  id: loki-client
  name: Loki
  public: false
  secretRef:
    name: dex-loki-client-secret
    key: client-secret
    namespace: dex-instance
```

#### 2. Dex Client Secret

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: dex-loki-client-secret
  namespace: dex-instance
stringData:
  client-secret: "<random>"
```

#### 3. Loki OIDC Secret (update)

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: loki-oidc-secret
  namespace: loki-instance
stringData:
  clientID: loki-client
  clientSecret: "<same as above>"
  issuerCAPath: ""   # Not needed, Dex uses public/OpenShift trusted CA
```

#### 4. LokiStack CR (update OIDC section)

```yaml
authentication:
  - tenantId: otel-grafana-demo-1
    tenantName: otel-grafana-demo-1
    oidc:
      issuerURL: https://dex-dex-instance.apps.ocpinfra01.example.com/dex
      usernameClaim: email
      groupClaim: groups
      secret:
        name: loki-oidc-secret
```

#### 5. LokiStack roleBindings (update subjects)

```yaml
# Current: matches Kubernetes SA identity
subjects:
  - kind: user
    name: "system:serviceaccount:otel-monitoring:grafana-instance-sa"

# New: matches Keycloak/Dex user groups
subjects:
  - kind: group
    name: "tenant-otel-grafana-demo-1-owners"
  - kind: group
    name: "tenant-otel-grafana-demo-1-editors"
  - kind: group
    name: "tenant-otel-grafana-demo-1-viewers"
```

#### 6. GrafanaDatasource CR (update auth method)

```yaml
# Current: SA token injected
jsonData:
  httpHeaderName1: "Authorization"
secureJsonData:
  httpHeaderValue1: "Bearer ${token}"

# New: Forward user's OAuth token
jsonData:
  oauthPassThru: true
```

### Summary of Files

| # | File | Action | Purpose |
|---|------|--------|---------|
| 1 | dex-loki-client.yaml | Create | New Dex Client CR |
| 2 | dex-loki-client-secret | Create | Client secret |
| 3 | loki-oidc-secret | Update | Dex client credentials |
| 4 | lokistack.yaml (OIDC section) | Update | issuerURL to Dex |
| 5 | lokistack.yaml (roleBindings) | Update | Match Keycloak groups |
| 6 | loki-datasource.yaml | Update | oauthPassThru: true |

### Honest Assessment

| Aspect | Dex | CA Injection |
|--------|-----|--------------|
| Solves Grafana -> Loki reads | Yes | Yes |
| Solves Collector -> Loki writes | **No** (Dex has no machine auth) | Yes |
| Files to change | 6-7 | 1 |
| Auth model change | Yes (service -> user-based) | No |
| New dependencies | Dex client, secrets | ConfigMap mount |
| Risk | Medium-High | Low |

---

## 3. Can We Write with Dex?

**No.** With Dex as the **only** OIDC provider for a tenant:

- **Reads (Grafana -> Loki):** Work - user's Dex token forwarded via `oauthPassThru`
- **Writes (Collector -> Loki):** **Don't work** - collector is a service, not a user

The collector runs as a pod with a ServiceAccount. It has no browser, no user session, no way to do a Dex login flow. Dex requires a browser redirect to authenticate.

```
Collector Pod -> needs to push logs -> Loki Gateway
                                          |
                                "Show me a Dex token"
                                          |
                                Collector has no Dex token
                                Collector can't do browser login
                                          |
                                     403 Forbidden
```

### Unless

You split tenants into separate auth configs - one for reads (Dex) and one for writes (K8s OIDC). But LokiStack static mode has **one OIDC config per tenant**. You can't have two OIDC providers for the same tenant.

### Recommendation

The CA injection fix is the straightforward path. It fixes both reads and writes without changing anything about how authentication works today.

---

## 4. Applied Fix: CA Injection via SSL_CERT_FILE

### Approach

Bypass the gateway's broken single-cert CA reader. Instead, use Go's built-in system CA loader which reads ALL certs from a PEM file.

### How It Works

```
Before (broken):
  issuerCAPath set
    -> observatorium/api reads file
    -> pem.Decode loads FIRST PEM block only
    -> x509.NewCertPool() creates EMPTY pool
    -> AddCert adds ONE cert
    -> One endpoint always fails

After (fix):
  No issuerCA, no issuerCAPath
    -> gateway creates transport WITHOUT custom TLS config
    -> Go falls back to x509.SystemCertPool()
    -> SystemCertPool reads SSL_CERT_FILE env var
    -> Uses AppendCertsFromPEM (reads ALL PEM blocks)
    -> Both CAs in pool
    -> Both endpoints work
```

### Changes Made

#### 1. Created combined CA ConfigMap on cluster

```bash
cat /tmp/service-network-ca.crt /tmp/external-root-ca-clean.crt > /tmp/loki-combined-system-ca.crt

oc create configmap loki-system-ca \
  --from-file=ca-bundle.crt=/tmp/loki-combined-system-ca.crt \
  -n loki-instance
```

#### 2. Removed `issuerCA` from LokiStack CR

File: `plankton-catalog/rh-loki-instance/helm/templates/_helpers.tpl`

```yaml
# Before
oidc:
  issuerURL: https://kubernetes.default.svc
  issuerCA:
    caName: loki-manual-ca
    caKey: ca-bundle.crt
  usernameClaim: sub

# After
oidc:
  issuerURL: https://kubernetes.default.svc
  usernameClaim: sub
```

#### 3. Removed `issuerCAPath` from OIDC secret

File: `plankton-catalog/rh-loki-instance/helm/templates/loki-oidc-secret.yaml`

```yaml
# Before
stringData:
  clientID: "https://kubernetes.default.svc"
  clientSecret: ""
  issuerCAPath: /var/run/secrets/kubernetes.io/serviceaccount/ca.crt

# After
stringData:
  clientID: "https://kubernetes.default.svc"
  clientSecret: ""
```

#### 4. Patched gateway deployment

```bash
oc -n loki-instance patch deployment loki-gateway --type=json -p '[
  {
    "op": "add",
    "path": "/spec/template/spec/volumes/-",
    "value": {
      "name": "loki-system-ca",
      "configMap": {
        "name": "loki-system-ca"
      }
    }
  },
  {
    "op": "add",
    "path": "/spec/template/spec/containers/0/volumeMounts/-",
    "value": {
      "name": "loki-system-ca",
      "mountPath": "/var/run/loki-ca",
      "readOnly": true
    }
  },
  {
    "op": "add",
    "path": "/spec/template/spec/containers/0/env/-",
    "value": {
      "name": "SSL_CERT_FILE",
      "value": "/var/run/loki-ca/ca-bundle.crt"
    }
  }
]'
```

### Caveat

The Loki operator manages the gateway deployment. It may revert the patch on reconciliation. If that happens, re-apply the patch or use one of:

- ArgoCD post-sync hook
- MutatingWebhookConfiguration
- CronJob that re-patches

### Summary of All Changes

| Where | What | Action |
|-------|------|--------|
| Cluster | `loki-system-ca` ConfigMap | Created with both CAs |
| `_helpers.tpl` | `issuerCA` block | Removed |
| `loki-oidc-secret.yaml` | `issuerCAPath` | Removed |
| Cluster | Gateway deployment | Patched: mount CA + set SSL_CERT_FILE |

### Why This Fix Failed

The Loki Operator manages the gateway deployment and **reverts any manual patches** on reconciliation. The patched env vars, volume mounts, and volumes were removed within seconds. Verified:

```bash
oc get deployment loki-gateway -o jsonpath='{.spec.template.spec.containers[0].env}'
# Returns empty - operator reverted the patch
```

Without the SSL_CERT_FILE patch, and without issuerCA, the gateway has **no custom CAs at all**. The container's system trust store contains only 148 standard public CAs - neither `service-network-signer` nor `ExternalRootCA` is included. Result: `x509: certificate signed by unknown authority` for both endpoints.

**All changes were reverted on the cluster.** issuerCA and issuerCAPath were restored via `oc patch`.

### Alternatives Considered and Rejected

| Approach | Why It Fails |
|----------|-------------|
| MutatingWebhookConfiguration | Works (modifies Pods, not Deployment, so operator doesn't revert). But too much infrastructure for a CA workaround. |
| Reverse proxy before gateway | Can't control `jwks_uri` in OIDC discovery response. Token issuer mismatch if we rewrite issuerURL. |
| ArgoCD post-sync hook / CronJob | Race condition with operator reconciliation. Fragile. |

---

## 5. Solutions Tried So Far

| # | Approach | Result | Why |
|---|----------|--------|-----|
| 1 | **Dex as OIDC provider** | Not viable | Dex puts issuer and JWKS on same host (fixes CA problem), but has no client credentials grant. OTel Collectors can't get a Dex token — they're services, not users. Breaks log writes. |
| 2 | **CA injection via SSL_CERT_FILE** | Failed | Removed `issuerCA`/`issuerCAPath`, created ConfigMap with both CAs, patched gateway deployment with `SSL_CERT_FILE`. Go's `AppendCertsFromPEM` loads all PEM blocks. **Loki Operator reverted the deployment patch within seconds.** |
| 3 | **MutatingWebhookConfiguration** | Rejected | Intercepts Pod creation (not Deployment), so operator can't revert. But deploying webhook + TLS certs + RBAC just to inject one env var is over-engineered. |
| 4 | **Reverse proxy before gateway** | Not viable | Can't control `jwks_uri` in OIDC discovery — hardcoded by kube-apiserver. Rewriting `issuerURL` causes token `iss` claim mismatch. |
| 5 | **ArgoCD post-sync hook / CronJob** | Rejected | Race condition with operator reconciliation. Fragile. |
| 6 | **Forward through Loki gateway** | Not viable | Even if mto-loki-gateway validates the token first, Loki gateway still does its own OIDC validation and fails with the same CA issue. No way to tell it "trust upstream". |
| 7 | **Switch to openshift-logging mode** | Rejected | Loki gateway trusts upstream proxy (solves CA issue), but forces fixed tenants (`application`, `infrastructure`, `audit`). Loses custom tenants (`otel-grafana-demo-1`, `otel-grafana-demo-2`) and custom RBAC roleBindings. |

---

## 6. RBAC: Loki CR vs MTO Extension Grafana

Two separate RBAC systems operate at different layers. They don't overlap.

### Loki CR RBAC — Infrastructure-Level (SA → Tenant)

Controls which Kubernetes ServiceAccounts can read/write logs to which Loki tenants. Configured in LokiStack CR `spec.tenants.authorization`. Enforced by the Loki gateway's OPA policy.

**Subjects:** Machines (ServiceAccounts), not humans.

```
ServiceAccount                                              Loki Tenant            Permission
──────────────────────────────────────────────────────────  ───────────────────    ──────────
system:serviceaccount:opentelemetry:otel-collector-collector  otel-grafana-demo-1    write
system:serviceaccount:opentelemetry:otel-collector-collector  otel-grafana-demo-2    write
system:serviceaccount:otel-monitoring:grafana-instance-sa     otel-grafana-demo-1    read
system:serviceaccount:otel-monitoring:grafana-instance-sa     otel-grafana-demo-2    read
system:serviceaccount:poc-grafana:grafana-instance-sa         otel-poc               read
```

From the live LokiStack CR:

```yaml
authorization:
  roles:
    - name: writer-all-tenants
      permissions: [write]
      resources: [logs]
      tenants: [otel-grafana-demo-1, otel-grafana-demo-2]
    - name: reader-all-tenants
      permissions: [read]
      resources: [logs]
      tenants: [otel-grafana-demo-1, otel-grafana-demo-2]
  roleBindings:
    - name: bind-collector-as-writer
      roles: [writer-all-tenants]
      subjects:
        - kind: user
          name: "system:serviceaccount:opentelemetry:opentelemetry-collector-collector"
    - name: bind-grafana-as-reader
      roles: [reader-all-tenants]
      subjects:
        - kind: user
          name: "system:serviceaccount:otel-monitoring:grafana-instance-sa"
```

Note: Subjects use `kind: "user"` with `system:serviceaccount:<ns>:<name>` format because the SA token's `sub` claim is the SA's full identity string.

### MTO Extension Grafana RBAC — User-Level (IdP Group → Grafana Org Role)

Controls which human users see which Grafana organizations and with what role. Configured in `Grafana` CR `spec.tenantRoleMapping`. Enforced by Grafana SSO (`org_mapping` + `role_attribute_path`).

**Subjects:** Humans (via IdP group claims), not machines.

```
IdP Group                        Grafana Org (= Tenant)     Grafana Role
──────────────────────────────  ──────────────────────────  ────────────
tenant-tenant-a-owners           tenant-a (org 2)            GrafanaAdmin
tenant-tenant-a-editors          tenant-a (org 2)            Editor
tenant-tenant-a-viewers          tenant-a (org 2)            Viewer
```

MTO extension generates two Grafana SSO settings:

1. **`org_mapping`** — maps IdP groups to Grafana org IDs and roles:
   ```
   tenant-tenant-a-owners:2:GrafanaAdmin, tenant-tenant-a-editors:2:Editor, ...
   ```

2. **`role_attribute_path`** — JMESPath expression that evaluates the user's group claims:
   ```
   contains(join(' ', groups), 'tenant-tenant-a-owners') && 'admin' || ...
   ```

### How They Connect

```
                      Loki CR RBAC                      MTO Extension RBAC
                      ────────────                      ──────────────────
What it controls:     SA → Loki tenant access            User → Grafana org role
Who it gates:         Machines (ServiceAccounts)          Humans (IdP users)
Enforces at:          Loki API level (log read/write)     Grafana UI level (dashboard access)
Source of truth:      LokiStack CR authorization           Tenant CR + IdP groups
Role granularity:     read / write                        viewer / editor / admin / grafanaadmin
Configured in:        LokiStack CR spec.tenants            Grafana CR spec.tenantRoleMapping
```

### End-to-End Flow

```
Human user
  |
  | 1. Logs into Grafana via SSO (Dex/Keycloak)
  |    IdP returns groups: ["tenant-tenant-a-editors"]
  |    MTO Extension maps: group → org 2 → Editor role
  v
Grafana (org: tenant-a, role: Editor)
  |
  | 2. User opens Loki datasource (configured by MTO Extension)
  |    Datasource URL has tenant in path + X-Scope-OrgID header
  |    Auth: Bearer token from Grafana SA (not user's token)
  v
Loki Gateway / mto-loki-gateway
  |
  | 3. Validates SA token (system:serviceaccount:otel-monitoring:grafana-instance-sa)
  |    Checks Loki CR RBAC: this SA has "read" on tenant otel-grafana-demo-1
  v
Loki Backend
  |
  | 4. Returns logs for X-Scope-OrgID: otel-grafana-demo-1
  v
User sees logs in Grafana dashboard
```

Both RBAC layers are needed:
- **Loki CR RBAC** ensures only authorized SAs can access the Loki API
- **MTO Extension RBAC** ensures only authorized users see the right tenant data in Grafana

---

## 7. CR Verification (Verified Against API Types)

The LokiStack CR was verified against the [Go types in grafana/loki](https://github.com/grafana/loki/blob/main/operator/api/loki/v1/lokistack_types.go) and the [API docs](https://github.com/grafana/loki/blob/main/operator/docs/operator/api.md).

### Authentication — Correct

| Field | Expected (API) | Actual (Live CR) | Status |
|-------|----------------|-------------------|--------|
| `mode` | `ModeType` (static/dynamic/openshift-logging/openshift-network) | `static` | Correct |
| `tenantName` | `string` (mandatory) | Set per tenant | Correct |
| `tenantId` | `string` (mandatory) | Auto-set to match tenantName | Correct |
| `oidc.issuerURL` | `string` (mandatory) | `https://kubernetes.default.svc` | Correct |
| `oidc.secret.name` | `string` (mandatory) | `loki-oidc-secret` | Correct |
| `oidc.issuerCA.caName` | `string` (mandatory) | `loki-manual-ca` | Correct |
| `oidc.issuerCA.caKey` | `string` (optional, defaults to `service-ca.crt`) | `ca-bundle.crt` | Correct |
| `oidc.usernameClaim` | `string` (optional) | `sub` | Correct |
| `oidc.groupClaim` | `string` (optional) | `groups` | Correct |
| `oidc.redirectURL` | `string` (optional) | Per-tenant callback URL | Correct |

### Authorization — Correct

| Field | Expected (API) | Actual (Live CR) | Status |
|-------|----------------|-------------------|--------|
| `roles[].name` | `string` (mandatory) | Set | Correct |
| `roles[].permissions` | `[]PermissionType` (read/write) | Set | Correct |
| `roles[].resources` | `[]string` (mandatory) | `["logs"]` | Correct |
| `roles[].tenants` | `[]string` (mandatory) | Set per role | Correct |
| `roleBindings[].subjects[].kind` | `SubjectKind` (user/group) | `user` | Correct |
| `roleBindings[].subjects[].name` | `string` | `system:serviceaccount:<ns>:<name>` | Correct |

### How the Operator Processes the CR

Verified from the live gateway pod:

1. Operator reads `issuerCA.caName` ConfigMap and mounts it at `/var/run/tenants-ca/<tenant-name>/`
2. Operator generates `tenants.yaml` with `issuerCAPath: /var/run/tenants-ca/<tenant>/ca-bundle.crt`
3. The `issuerCAPath` field in the OIDC secret is **ignored** when `issuerCA` is set in the CRD — the operator overrides it with the ConfigMap mount path
4. The `clientID` from the OIDC secret (`https://kubernetes.default.svc`) is used as the OIDC client ID

### Why No CR Change Can Fix the Issue

The ConfigMap `loki-manual-ca` already has **both CAs**. The operator correctly mounts it into the gateway pod. The CR is configured correctly per the API spec.

The bug is in the gateway code (`observatorium/api`):

```go
block, _ := pem.Decode(config.IssuerRawCA)  // reads ONLY first PEM block
```

| Approach | Works? | Why |
|----------|--------|-----|
| Swap CA order in ConfigMap (put ExternalRootCA first) | No | Discovery to `kubernetes.default.svc` fails instead |
| Change `issuerURL` to external API URL | No | Token `iss` claim and discovery `issuer` both say `https://kubernetes.default.svc` — mismatch |
| Remove `issuerCA`, use system CAs | No | Container system trust has 148 public CAs — neither internal CA is included |
| Change cluster `serviceAccountIssuer` | **Yes** | See Alternative Approach below |

### Alternative Approach

The `serviceAccountIssuer` change is the recommended fix — see Section 8 for full details.

---

## 8. Recommended Fix: Change serviceAccountIssuer (Cluster-Wide)

### Why This Works

The root cause is that `pem.Decode` loads only one CA, but two CAs are needed because `issuerURL` and `jwks_uri` point to different hosts. If we make them point to the **same host**, only one CA is needed.

The `jwks_uri` is hardcoded by the kube-apiserver to `https://api.ocpinfra01.example.com:6443`. We can't change it. But we CAN change `issuerURL` to match — if we also change the cluster's `serviceAccountIssuer` so that token `iss` claims and discovery `issuer` match.

### Before (Broken)

```
issuerURL: https://kubernetes.default.svc
                    │
                    ▼
    ┌─ Discovery ─────────────────────────────────────────┐
    │ GET https://kubernetes.default.svc/.well-known/...  │
    │ TLS cert signed by: service-network-signer          │
    │ Needs CA #1 in pool ✓ (first PEM block, loaded)     │
    └─────────────────────────────────────────────────────┘
                    │
                    ▼ response contains:
              jwks_uri: https://api.ocpinfra01.example.com:6443/openid/v1/jwks
                    │
                    ▼
    ┌─ JWKS fetch ────────────────────────────────────────────┐
    │ GET https://api.ocpinfra01.example.com:6443/openid/...  │
    │ TLS cert signed by: ExternalRootCA                      │
    │ Needs CA #2 in pool ✗ (second PEM block, IGNORED)       │
    └─────────────────────────────────────────────────────────┘
                    │
                    ▼
            x509: certificate signed by unknown authority
```

Two hosts, two CAs, `pem.Decode` loads only one. Broken.

### After (Fixed)

```
issuerURL: https://api.ocpinfra01.example.com:6443
                    │
                    ▼
    ┌─ Discovery ─────────────────────────────────────────────────┐
    │ GET https://api.ocpinfra01.example.com:6443/.well-known/... │
    │ TLS cert signed by: ExternalRootCA                          │
    │ Needs CA #1 in pool ✓ (first PEM block, loaded)             │
    └─────────────────────────────────────────────────────────────┘
                    │
                    ▼ response contains:
              jwks_uri: https://api.ocpinfra01.example.com:6443/openid/v1/jwks
                    │
                    ▼
    ┌─ JWKS fetch ────────────────────────────────────────────────┐
    │ GET https://api.ocpinfra01.example.com:6443/openid/v1/jwks  │
    │ TLS cert signed by: ExternalRootCA                           │
    │ Same CA #1 in pool ✓ (already loaded)                        │
    └─────────────────────────────────────────────────────────────┘
                    │
                    ▼
            Token validated successfully ✓
```

One host, one CA, `pem.Decode` loads it. Fixed.

### What Changes (3 Things)

#### 1. Cluster Authentication CR

```bash
oc patch authentication.config.openshift.io cluster --type=merge \
  -p '{"spec":{"serviceAccountIssuer":"https://api.ocpinfra01.example.com:6443"}}'
```

```yaml
# Before
apiVersion: config.openshift.io/v1
kind: Authentication
metadata:
  name: cluster
spec:
  serviceAccountIssuer: ""    # defaults to https://kubernetes.default.svc

# After
spec:
  serviceAccountIssuer: "https://api.ocpinfra01.example.com:6443"
```

**What happens:**
- kube-apiserver rolling restart (~5 min, OpenShift handles automatically)
- New SA tokens get `iss: https://api.ocpinfra01.example.com:6443`
- Old tokens with `iss: https://kubernetes.default.svc` **stay valid** (kube-apiserver accepts both during transition)
- Discovery at the external URL now returns `issuer: https://api.ocpinfra01.example.com:6443`

#### 2. LokiStack CR — issuerURL + issuerCA

```yaml
# Before
authentication:
  - tenantName: otel-grafana-demo-1
    oidc:
      issuerURL: https://kubernetes.default.svc
      issuerCA:
        caName: loki-manual-ca           # contains 2 CAs (only 1st loaded)
        caKey: ca-bundle.crt

# After
authentication:
  - tenantName: otel-grafana-demo-1
    oidc:
      issuerURL: https://api.ocpinfra01.example.com:6443
      issuerCA:
        caName: loki-external-ca         # contains only ExternalRootCA (1 CA)
        caKey: ca-bundle.crt
```

Same change for `otel-grafana-demo-2`.

**What happens:**
- Loki operator regenerates gateway `tenants.yaml` with new issuerURL
- Gateway fetches discovery from external API URL (same host as jwks_uri)
- Only ExternalRootCA needed → `pem.Decode` reads it → both endpoints work

#### 3. Loki OIDC Secret — clientID

```yaml
# Before
stringData:
  clientID: "https://kubernetes.default.svc"
  clientSecret: ""

# After
stringData:
  clientID: "https://api.ocpinfra01.example.com:6443"
  clientSecret: ""
```

**What happens:**
- Gateway uses the new clientID when validating tokens
- Matches the new `iss` claim in SA tokens

### What Does NOT Change

| Thing | Why |
|-------|-----|
| Tenants (`otel-grafana-demo-1`, `otel-grafana-demo-2`) | Unchanged |
| Authorization (roles, roleBindings) | Unchanged |
| SA names in roleBindings | Unchanged — `sub` claim is still `system:serviceaccount:ns:name` |
| GrafanaDatasource CRs | Unchanged — still point to Loki gateway |
| OTel Collector config | Unchanged — still pushes to Loki gateway |
| MTO Extension Grafana | Unchanged — operates on Grafana orgs, not Loki auth |
| OpenShift OAuth / LDAP | Unchanged — uses LDAP, not SA tokens |
| ArgoCD / Dex | Unchanged — uses OpenShift OAuth |
| Webhooks (82 validating, 18 mutating) | Unchanged — use TokenReview API |
| Istio, Ceph CSI, Sigstore | Unchanged — use custom token audiences + TokenReview |

### Verification After Apply

The token validation chain should be:

```
1. SA token iss claim:  https://api.ocpinfra01.example.com:6443  ✓
2. Gateway issuerURL:   https://api.ocpinfra01.example.com:6443  ✓  (matches iss)
3. Discovery issuer:    https://api.ocpinfra01.example.com:6443  ✓  (matches issuerURL)
4. Discovery fetch:     https://api.ocpinfra01.example.com:6443  →  ExternalRootCA  ✓
5. JWKS fetch:          https://api.ocpinfra01.example.com:6443  →  ExternalRootCA  ✓
6. Token signature:     verified against JWKS keys               ✓
7. sub claim:           system:serviceaccount:otel-monitoring:grafana-instance-sa
8. RBAC check:          bind-grafana-as-reader → read on tenant  ✓
```

### Impact Analysis (Verified on Cluster)

Only **LokiStack** uses external OIDC validation against `https://kubernetes.default.svc` on this cluster. Everything else uses TokenReview API (internal validation that works regardless of issuer) or doesn't validate SA tokens at all.

| Consumer | Validation Method | Affected? |
|----------|-------------------|-----------|
| LokiStack gateway | External OIDC (fetches .well-known) | **Yes — must update** |
| OpenShift OAuth | LDAP (no SA tokens) | No |
| ArgoCD | OpenShift OAuth delegation | No |
| Dex | Own connectors (LDAP/OIDC) | No |
| 82 Validating webhooks | TokenReview API | No |
| 18 Mutating webhooks | TokenReview API | No |
| 13 API Services | TokenReview API | No |
| Istio (`istio-ca` audience) | TokenReview API | No |
| Ceph CSI (`ceph-csi-kms` audience) | TokenReview API | No |
| Sigstore | TokenReview API | No |

### Risks

- **Cluster-wide change** — requires cluster admin approval
- **kube-apiserver restart** — ~5 min rolling restart, handled automatically by OpenShift
- **Token transition** — old tokens stay valid, pods gradually get new tokens as they restart
- **Rollback** — set `serviceAccountIssuer` back to `""` to revert (another apiserver restart)

### Summary

| | Before | After |
|-|--------|-------|
| Changes | 0 | 3 (Authentication CR, LokiStack CR, OIDC Secret) |
| New components | 0 | 0 |
| CAs needed | 2 (broken) | 1 (works) |
| Clients affected | N/A | None (Grafana, Collector unchanged) |
| Risk | N/A | Low (only LokiStack uses external OIDC) |

---

## 9. Fallback Solution: mto-loki-gateway (Bypass Loki Gateway)

### What It Is

A standalone Go reverse proxy that bypasses the Loki gateway entirely. It handles OIDC token validation with multi-CA support and forwards authenticated requests directly to Loki's internal services (query-frontend for reads, distributor for writes).

### Why Bypass Loki Gateway

The Loki gateway (Observatorium API) does two things: OIDC auth and request routing. Its OIDC auth is broken for our setup (single CA). We can't fix it, can't patch it, can't disable it.

But the internal Loki services behind the gateway **don't do OIDC**. They trust any request that reaches them and use the `X-Scope-OrgID` header for tenant isolation. If we handle auth ourselves and talk directly to these services, the CA problem disappears.

```
Why forwarding to Loki gateway doesn't work:

  Client -> mto-loki-gateway -> Loki Gateway -> Loki Backend
                 |                    |
           validates token     ALSO validates token
           (works, both CAs)   (fails, single CA bug)

Why bypassing works:

  Client -> mto-loki-gateway -> Loki internal services (no OIDC)
                 |                    |
           validates token     trusts X-Scope-OrgID header
           (works, both CAs)   no token validation
```

### Architecture

```
  ┌─────────────────────────────────────────────────────────────────────────────┐
  │                          RBAC Layer 1: MTO Extension                        │
  │  User logs in via SSO → IdP groups → mapped to Grafana org + role           │
  │  (tenant-tenant-a-editors → org otel-grafana-demo-1 → Editor)               │
  └───────────────────────────────────┬─────────────────────────────────────────┘
                                      │ User sees dashboard in Grafana org
                                      ▼
  ┌───────────────┐          ┌───────────────────┐
  │   Grafana     │          │  OTel Collector    │
  │ (reads logs)  │          │  (writes logs)     │
  │               │          │                    │
  │ SA: grafana-  │          │ SA: otel-collector │
  │ instance-sa   │          │ -collector         │
  └───────┬───────┘          └────────┬───────────┘
          │ Bearer <sa-token>         │ Bearer <sa-token>
          │ X-Scope-OrgID: tenant     │ X-Scope-OrgID: tenant
          ▼                           ▼
  ┌──────────────────────────────────────────────────────────────────┐
  │                       mto-loki-gateway                           │
  │                                                                  │
  │  1. Validate Bearer token via Kubernetes OIDC                    │
  │     (uses AppendCertsFromPEM — loads ALL CAs from PEM bundle)    │
  │  2. Extract sub claim (SA identity)                              │
  │  3. Check SA against allowlist                                   │
  │  4. Strip /api/logs/v1/<tenant> path prefix                      │
  │  5. Route: /loki/api/v1/push → distributor, else → query-frontend│
  │  6. Set X-Scope-OrgID header, forward with mTLS client cert      │
  │                                                                  │
  │  TLS In:  OpenShift service-serving cert (trusted by clients)    │
  │  TLS Out: loki-gateway-client-http cert (mTLS to Loki backends)  │
  │  OIDC CA: loki-combined-ca (service-network-signer + ExternalRootCA) │
  └──────────┬────────────────────────────────┬──────────────────────┘
             │                                │
  ┌──────────────────────────────────────────────────────────────────┐
  │                    RBAC Layer 2: SA Allowlist                     │
  │  Is SA in allowlist? Yes → forward. No → 403.                    │
  │  (replaces Loki CR RBAC since gateway bypasses Loki gateway)     │
  └──────────┬────────────────────────────────┬──────────────────────┘
             │ reads (mTLS)                   │ writes (mTLS)
             ▼                                ▼
  ┌────────────────────┐          ┌──────────────────────┐
  │  query-frontend    │          │  distributor          │
  │  :3100 (HTTPS)     │          │  :3100 (HTTPS)        │
  │  RequireClientCert │          │  RequireClientCert    │
  └────────┬───────────┘          └──────────┬────────────┘
           │                                 │
           ▼                                 ▼
  ┌──────────────────────────────────────────────────────────────────┐
  │                    Loki Storage                                   │
  │  Tenant-isolated by X-Scope-OrgID header                         │
  │  otel-grafana-demo-1 and otel-grafana-demo-2 are separate stores │
  └──────────────────────────────────────────────────────────────────┘

  Loki Gateway (Observatorium API) still exists but is NOT in the request path.
  LokiStack CR stays in static mode. Tenants, roles, roleBindings unchanged.
```

### Request Flow

**Read request (Grafana querying logs):**

```
1. Grafana sends:
   GET https://mto-loki-gateway:8080/api/logs/v1/otel-grafana-demo-1/loki/api/v1/query_range?query=...
   Authorization: Bearer <sa-token>
   X-Scope-OrgID: otel-grafana-demo-1

2. mto-loki-gateway:
   - Validates Bearer token against Kubernetes OIDC (both CAs loaded)
   - Extracts sub: system:serviceaccount:otel-monitoring:grafana-instance-sa
   - Checks: is this SA allowed to read from otel-grafana-demo-1? -> yes
   - Strips path prefix: /api/logs/v1/otel-grafana-demo-1
   - Forwards to: http://loki-query-frontend-http.loki-instance.svc:3100/loki/api/v1/query_range?query=...
   - Sets header: X-Scope-OrgID: otel-grafana-demo-1

3. query-frontend processes the query, returns results
```

**Write request (OTel Collector pushing logs):**

```
1. Collector sends:
   POST https://mto-loki-gateway:8080/api/logs/v1/otel-grafana-demo-1/loki/api/v1/push
   Authorization: Bearer <sa-token>
   X-Scope-OrgID: otel-grafana-demo-1

2. mto-loki-gateway:
   - Validates Bearer token (same flow)
   - Checks: is this SA allowed to write to otel-grafana-demo-1? -> yes
   - Strips path prefix: /api/logs/v1/otel-grafana-demo-1
   - Forwards to: http://loki-distributor-http.loki-instance.svc:3100/loki/api/v1/push
   - Sets header: X-Scope-OrgID: otel-grafana-demo-1

3. distributor ingests the logs under tenant otel-grafana-demo-1
```

### What Changes in LokiStack CR

**Nothing is removed.** The LokiStack CR stays in `static` mode with all existing tenants, roles, and roleBindings. The Loki gateway still runs — it's just not in the request path anymore.

```yaml
# lokistack.yaml - NO CHANGES needed
spec:
  tenants:
    mode: static                    # stays static
    authentication:                 # stays as-is
      - tenantId: otel-grafana-demo-1
        tenantName: otel-grafana-demo-1
        oidc:
          issuerURL: https://kubernetes.default.svc
          issuerCA:                  # stays (Loki gateway still uses it, just not in our path)
            caName: loki-manual-ca
            caKey: ca-bundle.crt
          usernameClaim: sub
          groupClaim: groups
          secret:
            name: loki-oidc-secret
    authorization:                  # stays as-is
      roles: [...]
      roleBindings: [...]
```

### What Changes Outside LokiStack (Verified on Cluster)

#### 1. GrafanaDatasource CR

**CR:** `GrafanaDatasource/loki-datasource` in `otel-monitoring` namespace
**Managed by:** ArgoCD from plankton-catalog Helm chart
**Change:** URL only — one line

```yaml
# Current
url: https://loki-gateway-http.loki-instance.svc:8080/api/logs/v1/application

# New
url: https://mto-loki-gateway.loki-instance.svc:8080/api/logs/v1/application
```

Auth token stays the same — Grafana injects `Bearer ${token}` from `grafana-sa-projected-token` secret. mto-loki-gateway validates this same Kubernetes SA projected token.

Also applies to `GrafanaDatasource/loki` in `poc-grafana` namespace (same URL pattern).

#### 2. OTel Collector

**CR:** `OpenTelemetryCollector/opentelemetry-collector` in `opentelemetry` namespace
**Change:** endpoint URL and TLS CA

```json
// Current
"otlphttp/lokistack": {
  "endpoint": "https://loki-gateway-http.loki-instance.svc:8080/api/logs/v1/otlp/",
  "auth": { "authenticator": "bearertokenauth" },
  "headers": { "X-Scope-OrgID": "application" },
  "tls": {
    "ca_file": "/var/run/secrets/kubernetes.io/serviceaccount/service-ca.crt"
  }
}

// New
"otlphttp/lokistack": {
  "endpoint": "https://mto-loki-gateway.loki-instance.svc:8080/api/logs/v1/otlp/",
  "auth": { "authenticator": "bearertokenauth" },
  "headers": { "X-Scope-OrgID": "application" },
  "tls": {
    "ca_file": "/var/run/secrets/kubernetes.io/serviceaccount/service-ca.crt"
  }
}
```

Auth stays the same — collector uses `bearertokenauth` extension that reads SA token from `/var/run/secrets/kubernetes.io/serviceaccount/token`.

CA stays the same **IF** we use OpenShift service-serving-signer for mto-loki-gateway's TLS cert (see below).

#### 3. mto-loki-gateway Serving Certificate

Clients (Grafana, OTel Collector) already trust OpenShift's `service-ca.crt`. If mto-loki-gateway's Service is annotated with `service.beta.openshift.io/serving-cert-secret-name`, OpenShift auto-generates a cert signed by `service-ca`. Zero CA changes on client side.

```yaml
apiVersion: v1
kind: Service
metadata:
  name: mto-loki-gateway
  namespace: loki-instance
  annotations:
    service.beta.openshift.io/serving-cert-secret-name: mto-loki-gateway-tls
spec:
  ports:
    - port: 8080
      targetPort: 8080
  selector:
    app: mto-loki-gateway
```

OpenShift creates `mto-loki-gateway-tls` secret automatically with a cert valid for `mto-loki-gateway.loki-instance.svc`.

#### 4. New Resources

| Resource | Purpose |
|----------|---------|
| **mto-loki-gateway Deployment** | Gateway pod with volume mounts for client cert, CA bundles |
| **mto-loki-gateway Service** | ClusterIP with service-serving-signer annotation |
| **mto-loki-gateway ConfigMap** | SA allowlist, backend URLs, cert paths |
| **Combined OIDC CA ConfigMap** | PEM with both `service-network-signer` and `ExternalRootCA` for OIDC validation |

#### Summary of All Changes

| Change | Where | Managed By | Effort |
|--------|-------|------------|--------|
| Datasource URL | `loki-datasource` CR in `otel-monitoring` | ArgoCD / Helm | One-line change |
| Datasource URL | `loki` CR in `poc-grafana` | ArgoCD / Helm | One-line change |
| Collector endpoint | `opentelemetry-collector` CR in `opentelemetry` | CR config | One-line change |
| Collector TLS CA | Same CR | CR config | No change (service-ca.crt still works) |
| Auth tokens | Grafana + Collector | Unchanged | No change |
| mto-loki-gateway | New Deployment + Service + ConfigMap | New Helm chart | New component |
| OIDC CA bundle | New ConfigMap | New | Combined PEM file |

### Key Implementation Detail

```go
// The fix: load ALL CAs, not just the first one
caData, _ := os.ReadFile(caFilePath)
certPool := x509.NewCertPool()
certPool.AppendCertsFromPEM(caData)  // Reads ALL PEM blocks

transport := &http.Transport{
    TLSClientConfig: &tls.Config{
        RootCAs: certPool,
    },
}
```

### URL Rewriting

The gateway strips the tenant path prefix and routes to the correct internal service:

```
Incoming:  /api/logs/v1/<tenant>/loki/api/v1/query_range  (read)
Outgoing:  /loki/api/v1/query_range  -> loki-query-frontend-http:3100

Incoming:  /api/logs/v1/<tenant>/loki/api/v1/push          (write)
Outgoing:  /loki/api/v1/push          -> loki-distributor-http:3100

Incoming:  /api/logs/v1/<tenant>/loki/api/v1/tail           (read/websocket)
Outgoing:  /loki/api/v1/tail           -> loki-query-frontend-http:3100
```

Routing rule: `/loki/api/v1/push` goes to distributor, everything else goes to query-frontend.

### Authorization in mto-loki-gateway

The gateway does NOT need per-tenant RBAC. Tenant authorization is already handled at other layers (see Section 6 for the full RBAC comparison):

- **MTO Extension RBAC (Layer 1):** Controls which human users see which Grafana org (= tenant). Maps IdP groups to Grafana org roles via `spec.tenantRoleMapping`.
- **Grafana Datasource Config (Layer 2):** MTO extension creates per-org Loki datasources with the correct tenant in URL and `X-Scope-OrgID` header.
- **Loki Storage Isolation (Layer 3):** Loki stores and queries data per `X-Scope-OrgID`. Tenants can't see each other's logs.

The Bearer token sent to Loki is always the **Grafana ServiceAccount** token, not the user's token. mto-loki-gateway sees `sub: system:serviceaccount:otel-monitoring:grafana-instance-sa` for every request regardless of which user made it. Per-tenant SA mapping would just list the same SA under every tenant — redundant.

The gateway only needs a simple SA allowlist:

```yaml
# mto-loki-gateway ConfigMap
allowedServiceAccounts:
  - "system:serviceaccount:otel-monitoring:grafana-instance-sa"
  - "system:serviceaccount:opentelemetry:opentelemetry-collector"

backends:
  queryFrontend: https://loki-query-frontend-http.loki-instance.svc:3100
  distributor: https://loki-distributor-http.loki-instance.svc:3100

tls:
  clientCertPath: /var/run/tls/client/tls.crt
  clientKeyPath: /var/run/tls/client/tls.key
  lokiCAPath: /var/run/ca/loki/service-ca.crt
  oidcCAPath: /var/run/ca/oidc/ca-bundle.crt
```

The gateway validates:
1. Is the token a valid Kubernetes SA token? (OIDC with both CAs)
2. Is this SA in the allowlist?
3. Forward with whatever `X-Scope-OrgID` the client sent

### Cluster Verification (Verified on loki-instance namespace)

#### No NetworkPolicies

```bash
oc get networkpolicy -n loki-instance
# No resources found
```

No network-level restrictions on which pods can reach internal Loki services.

#### mTLS Is Required on Internal Services

The Loki config (`loki-config` ConfigMap) enforces mutual TLS on all internal services:

```yaml
server:
  http_tls_config:
    cert_file: /var/run/tls/http/server/tls.crt
    key_file: /var/run/tls/http/server/tls.key
    client_auth_type: RequireAndVerifyClientCert
    client_ca_file: /var/run/ca/service-ca.crt
  grpc_tls_config:
    cert_file: /var/run/tls/grpc/server/tls.crt
    key_file: /var/run/tls/grpc/server/tls.key
    client_auth_type: RequireAndVerifyClientCert
    client_ca_file: /var/run/ca/service-ca.crt
```

`RequireAndVerifyClientCert` means every request to distributor/query-frontend must present a **client certificate** signed by the Loki signing CA. Without it, the TLS handshake fails before `X-Scope-OrgID` is even checked.

#### Certificate Chain

All internal certs are issued by the Loki Operator's own CA (`loki-signing-ca`), NOT by OpenShift's `service-ca`:

```
CA:     loki-signing-ca (CN=loki-instance_loki-signing-ca@1770411681)
        self-signed, stored in secret loki-signing-ca
        also in configmap loki-ca-bundle as service-ca.crt

Server certs (signed by loki-signing-ca):
  loki-distributor-http       -> hostnames: loki-distributor-http.loki-instance.svc
  loki-query-frontend-http    -> hostnames: loki-query-frontend-http.loki-instance.svc

Client cert (signed by loki-signing-ca):
  loki-gateway-client-http    -> used by Loki gateway to call internal services

Gateway external cert (signed by OpenShift service-ca, different chain):
  loki-gateway-http           -> hostnames: loki-gateway-http.loki-instance.svc
```

#### What mto-loki-gateway Needs for mTLS

To talk to internal Loki services, our gateway needs:

1. **Client cert + key** signed by `loki-signing-ca` — for the mTLS handshake
2. **CA cert** (`loki-ca-bundle` configmap) — to verify the server certs of distributor/query-frontend
3. **`X-Scope-OrgID` header** — required because `auth_enabled: true`

Simplest approach: mount the existing `loki-gateway-client-http` secret and `loki-ca-bundle` configmap in our pod.

```yaml
# mto-loki-gateway Deployment volumes
volumes:
  - name: loki-client-cert
    secret:
      secretName: loki-gateway-client-http    # client cert for mTLS
  - name: loki-ca-bundle
    configMap:
      name: loki-ca-bundle                    # CA to verify server certs
  - name: oidc-ca-bundle
    configMap:
      name: loki-combined-ca                  # both CAs for OIDC validation
```

```go
// mTLS transport for internal Loki services
clientCert, _ := tls.LoadX509KeyPair(certPath, keyPath)
caData, _ := os.ReadFile(caPath)
caCertPool := x509.NewCertPool()
caCertPool.AppendCertsFromPEM(caData)

lokiTransport := &http.Transport{
    TLSClientConfig: &tls.Config{
        Certificates: []tls.Certificate{clientCert},  // client cert
        RootCAs:      caCertPool,                      // server CA
    },
}
```

#### Updated Request Flow with mTLS

```
1. Grafana sends:
   GET https://mto-loki-gateway:8080/api/logs/v1/otel-grafana-demo-1/loki/api/v1/query_range
   Authorization: Bearer <sa-token>

2. mto-loki-gateway:
   - Validates Bearer token via OIDC (uses oidc-ca-bundle with both CAs)
   - Checks tenant RBAC
   - Strips /api/logs/v1/<tenant> prefix
   - Forwards to: https://loki-query-frontend-http.loki-instance.svc:3100/loki/api/v1/query_range
     - TLS with client cert from loki-gateway-client-http (mTLS)
     - Header: X-Scope-OrgID: otel-grafana-demo-1

3. query-frontend:
   - Verifies client cert against loki-signing-ca -> OK
   - Reads X-Scope-OrgID header -> otel-grafana-demo-1
   - Processes query, returns results
```

Note: internal Loki services use **https** (port 3100 with TLS), not http.

### Updated What Changes Outside LokiStack

| Where | What | Change |
|-------|------|--------|
| **GrafanaDatasource CR** | `url` field | Point to `https://mto-loki-gateway.loki-instance.svc:8080/...` |
| **OTel Collector config** | Loki exporter endpoint | Point to mto-loki-gateway URL |
| **mto-loki-gateway Deployment** | New | Gateway pod with 3 volume mounts (client cert, CA bundle, OIDC CAs) |
| **mto-loki-gateway Service** | New | ClusterIP service exposing port 8080 |
| **mto-loki-gateway ConfigMap** | New | Tenant-to-SA mappings, backend URLs, cert paths |
| **Combined CA ConfigMap** | New | PEM with both `service-network-signer` and `ExternalRootCA` for OIDC |

### Files to Create

| Path | Purpose |
|------|---------|
| `cmd/gateway/main.go` | Entry point |
| `internal/gateway/config.go` | Configuration loading |
| `internal/gateway/auth.go` | OIDC token validation with multi-CA |
| `internal/gateway/authz.go` | Per-tenant authorization |
| `internal/gateway/proxy.go` | Reverse proxy with mTLS and URL rewriting |
| `internal/gateway/handler.go` | HTTP handler combining auth + proxy |
| `internal/gateway/metrics.go` | Prometheus metrics |
| `gateway.Dockerfile` | Container image |
| `helm/mto-loki-gateway/` | Helm chart for deployment |

---

## 10. Generic Multi-Tenant Gateway Design (mto-gateway)

### What It Is

A config-driven reverse proxy that authenticates requests via OIDC, validates tenant access, and forwards to any multi-tenant backend that uses HTTP path-based routing. Unlike the Loki-specific gateway in Section 9, this design is **backend-agnostic** — the same binary handles Loki, Mimir, or any service that uses a tenant header and serves reads/writes on the same HTTP port. New backends are added via configuration, not code. Tempo reads also work, but Tempo writes use protocol-specific ports that require separate handling (see Tempo Write Path Limitation below).

### Input / Output

```
Input (from client):
  - Bearer token (Kubernetes SA projected token)
  - Tenant identifier in URL path (e.g., /api/logs/v1/<tenant>/...)
  - Backend-specific payload (log query, trace push, etc.)

Output (to backend):
  - mTLS client certificate (backend-specific)
  - Tenant header (X-Scope-OrgID — used by Loki, Mimir, and Tempo)
  - Stripped URL path (tenant prefix removed)
  - Original payload forwarded unchanged
```

### Request Flow

```
  Client (Grafana / OTel Collector)
    │
    │  Authorization: Bearer <sa-token>
    │  GET /api/logs/v1/tenant-a/loki/api/v1/query_range
    │
    ▼
┌─────────────────────────────────────────────────────┐
│                    mto-gateway                       │
│                                                     │
│  1. Extract tenant from URL path                    │
│     URL: /api/logs/v1/<tenant>/...                  │
│     Extracted: tenant-a                             │
│                                                     │
│  2. OIDC authentication                             │
│     Validate Bearer token against Kubernetes OIDC   │
│     Uses AppendCertsFromPEM (loads ALL CAs)         │
│     Extract sub claim → SA identity                 │
│                                                     │
│  3. Validate tenant                                 │
│     Is "tenant-a" a known tenant?                   │
│     Query TenantStore (watches MTO Tenant CRs)      │
│                                                     │
│  4. Match route                                     │
│     URL matches backend "loki" routes               │
│     /loki/api/v1/push → distributor                 │
│     everything else → query-frontend                │
│                                                     │
│  5. Forward request                                 │
│     Strip tenant prefix from path                   │
│     Set tenant header (X-Scope-OrgID: tenant-a)     │
│     Forward with mTLS client cert for this backend  │
└──────────────────────┬──────────────────────────────┘
                       │
                       │  mTLS + X-Scope-OrgID: tenant-a
                       │  /loki/api/v1/query_range
                       ▼
               Backend (Loki query-frontend)
```

### Config-Driven Design

The gateway reads a single YAML config file. All behavior — tenant header names, URL prefixes, backend addresses, routing rules, TLS settings — comes from config. No backend-specific code exists in the gateway.

```yaml
# mto-gateway-config.yaml

# Header name used to pass tenant identity to backends
tenantHeader: "X-Scope-OrgID"

# Optional prefix added to tenant name before setting the header
# e.g., tenant "team-a" becomes "mto-team-a" in the header
tenantPrefix: ""

# Named backends with their own routes and TLS settings
backends:
  loki:
    pathPrefix: "/api/logs/v1"
    routes:
      - match: "/loki/api/v1/push"
        upstream: "https://loki-distributor-http.loki-instance.svc:3100"
      - match: "/"
        upstream: "https://loki-query-frontend-http.loki-instance.svc:3100"
    tls:
      clientCert: "/var/run/tls/loki/tls.crt"
      clientKey: "/var/run/tls/loki/tls.key"
      caCert: "/var/run/ca/loki/service-ca.crt"

  # Mimir: reads and writes both use HTTP on port 8080, path-based routing works.
  # Service names depend on Helm release name. Pattern: {release}-mimir-{component}.
  # With fullnameOverride: "mimir", names simplify to mimir-distributor, mimir-query-frontend.
  mimir:
    pathPrefix: "/api/metrics/v1"
    routes:
      - match: "/api/v1/push"
        upstream: "https://mimir-distributor.mimir-instance.svc:8080"
      - match: "/otlp/v1/metrics"
        upstream: "https://mimir-distributor.mimir-instance.svc:8080"
      - match: "/"
        upstream: "https://mimir-query-frontend.mimir-instance.svc:8080"
    tls:
      clientCert: "/var/run/tls/mimir/tls.crt"
      clientKey: "/var/run/tls/mimir/tls.key"
      caCert: "/var/run/ca/mimir/service-ca.crt"

  # Tempo reads: query-frontend serves all read APIs on port 3200.
  # Tempo writes: NOT routable here — see "Tempo Write Path Limitation" below.
  # Tempo's distributor uses protocol-specific receiver ports (4318 for OTLP HTTP,
  # 14268 for Jaeger, 9411 for Zipkin), not the Tempo API port.
  tempo-reads:
    pathPrefix: "/api/traces/v1"
    routes:
      - match: "/"
        upstream: "https://tempo-query-frontend.tempo-instance.svc:3200"
    tls:
      clientCert: "/var/run/tls/tempo/tls.crt"
      clientKey: "/var/run/tls/tempo/tls.key"
      caCert: "/var/run/ca/tempo/service-ca.crt"

# OIDC settings for token validation
oidc:
  issuerURL: "https://kubernetes.default.svc"
  caPath: "/var/run/ca/oidc/ca-bundle.crt"

# Authorization (see "Authorization Model" section for rbac mode)
authorization:
  mode: allowlist
  allowedServiceAccounts:
    - "system:serviceaccount:otel-monitoring:grafana-instance-sa"
    - "system:serviceaccount:opentelemetry:opentelemetry-collector"
```

### Example: Adding a Backend with Zero Code Changes

**Loki only** (current need):

```yaml
backends:
  loki:
    pathPrefix: "/api/logs/v1"
    routes:
      - match: "/loki/api/v1/push"
        upstream: "https://loki-distributor-http.loki-instance.svc:3100"
      - match: "/"
        upstream: "https://loki-query-frontend-http.loki-instance.svc:3100"
    tls:
      clientCert: "/var/run/tls/loki/tls.crt"
      clientKey: "/var/run/tls/loki/tls.key"
      caCert: "/var/run/ca/loki/service-ca.crt"
```

**Add Mimir later** — append to config, restart gateway:

```yaml
backends:
  loki:
    # ... same as above ...

  mimir:
    pathPrefix: "/api/metrics/v1"
    routes:
      - match: "/api/v1/push"
        upstream: "https://mimir-distributor.mimir-instance.svc:8080"
      - match: "/otlp/v1/metrics"
        upstream: "https://mimir-distributor.mimir-instance.svc:8080"
      - match: "/"
        upstream: "https://mimir-query-frontend.mimir-instance.svc:8080"
    tls:
      clientCert: "/var/run/tls/mimir/tls.crt"
      clientKey: "/var/run/tls/mimir/tls.key"
      caCert: "/var/run/ca/mimir/service-ca.crt"
```

Same binary, same image, same deployment. Both Loki and Mimir use `X-Scope-OrgID` for tenant isolation, path-based routing between distributor (writes) and query-frontend (reads), and the same port for both read and write APIs. The gateway doesn't know or care what each backend does with the request.

### Tempo Write Path Limitation

Tempo **reads** work through the gateway — the query-frontend serves all read APIs (`/api/traces/<traceID>`, `/api/search`, etc.) on a single HTTP port (3200), same as Loki and Mimir.

Tempo **writes** do NOT fit this model. Unlike Loki and Mimir where writes go to a single HTTP endpoint on the same port as reads, Tempo's distributor uses **protocol-specific receiver ports** inherited from the OpenTelemetry Collector:

| Protocol | Port | Path | Notes |
|----------|------|------|-------|
| OTLP HTTP | 4318 | `/v1/traces` | Most common for OTel Collectors |
| OTLP gRPC | 4317 | N/A (gRPC) | Not HTTP — can't route by path |
| Jaeger Thrift HTTP | 14268 | `/api/traces` | Legacy Jaeger clients |
| Jaeger gRPC | 14250 | N/A (gRPC) | Legacy Jaeger clients |
| Zipkin | 9411 | `/api/v2/spans` | Legacy Zipkin clients |

These are **separate ports on the distributor**, not URL paths on the Tempo API port (3200). The gateway's path-based routing can't distinguish between these — it would need to listen on multiple ports and forward to the corresponding distributor port.

**Practical impact:** For Tempo writes, clients would either:
- Talk directly to the Tempo distributor (bypassing the gateway for writes)
- Use a separate gateway listener per ingest protocol

Tempo reads through the gateway work fine with the standard config pattern.

### Backend Compatibility Summary

| Backend | Tenant Header | Reads via Gateway | Writes via Gateway | Write Endpoint | Read Endpoint | Notes |
|---------|--------------|-------------------|-------------------|----------------|---------------|-------|
| **Loki** | `X-Scope-OrgID` | Yes | Yes | `/loki/api/v1/push` → distributor :3100 | `/loki/api/v1/query_range` etc. → query-frontend :3100 | Verified on cluster |
| **Mimir** | `X-Scope-OrgID` | Yes | Yes | `/api/v1/push` → distributor :8080 | `/prometheus/api/v1/query_range` etc. → query-frontend :8080 | Service names depend on Helm release |
| **Tempo reads** | `X-Scope-OrgID` | Yes | N/A | N/A | `/api/traces/<traceID>`, `/api/search` → query-frontend :3200 | |
| **Tempo writes** | `X-Scope-OrgID` | N/A | **No** | OTLP HTTP :4318, Jaeger :14268, Zipkin :9411 | N/A | Uses protocol-specific receiver ports, not path-based routing |

### Authorization Model

#### Why There's No Per-Tenant RBAC Today

The gateway currently uses a flat SA allowlist — any allowed SA can access any tenant. This is not an oversight. It reflects how the system actually works:

```
Grafana (reads):
  Every request uses the SAME ServiceAccount: grafana-instance-sa
  The SA doesn't change based on which tenant the user is viewing.
  Grafana sends Bearer <grafana-sa-token> + X-Scope-OrgID: <tenant>
  for ALL tenants.

  Per-tenant SA mapping would be:
    grafana-instance-sa → [tenant-a, tenant-b, tenant-c, ...]  (= all tenants)
  This is just an allowlist with extra steps.

OTel Collector (writes):
  Every request uses the SAME ServiceAccount: otel-collector
  The collector writes to ALL tenants from a single pipeline.

  Per-tenant SA mapping would be:
    otel-collector → [tenant-a, tenant-b, tenant-c, ...]  (= all tenants)
  Same thing — an allowlist.
```

Tenant isolation happens at other layers, not at the gateway:

| Layer | What It Does | Where |
|-------|-------------|-------|
| **MTO Extension RBAC** | Maps IdP groups → Grafana orgs. User in `tenant-a-editors` group only sees org `tenant-a`. | Grafana SSO config |
| **Grafana Datasource Config** | MTO extension creates per-org datasources with the correct tenant in URL and `X-Scope-OrgID`. | GrafanaDatasource CRs |
| **Backend Storage Isolation** | Loki/Mimir/Tempo store and query data per `X-Scope-OrgID`. Tenants can't see each other's data. | Backend internal |

The gateway sits between Grafana/Collector and the backend. It sees the same SA for every request. The tenant in the request is already determined by the layers above.

#### Optional Per-Tenant RBAC

If the deployment model changes (e.g., different SAs per tenant, third-party clients with limited tenant access), the gateway supports optional per-tenant RBAC via config:

```yaml
# Default mode: flat allowlist (no per-tenant restrictions)
authorization:
  mode: allowlist
  allowedServiceAccounts:
    - "system:serviceaccount:otel-monitoring:grafana-instance-sa"
    - "system:serviceaccount:opentelemetry:opentelemetry-collector"

# Optional mode: per-tenant RBAC
# authorization:
#   mode: rbac
#   rules:
#     - sa: "system:serviceaccount:otel-monitoring:grafana-instance-sa"
#       tenants: ["*"]           # all tenants
#       permissions: [read]
#     - sa: "system:serviceaccount:opentelemetry:opentelemetry-collector"
#       tenants: ["*"]           # all tenants
#       permissions: [write]
#     - sa: "system:serviceaccount:team-a:team-a-grafana-sa"
#       tenants: ["tenant-a"]    # only tenant-a
#       permissions: [read]
```

In `rbac` mode, the gateway checks three things per request:
1. Is this SA in the rules at all? (authentication)
2. Does this SA have access to the requested tenant? (tenant authorization)
3. Does this SA have the right permission — read or write — for this request? (operation authorization)

Write vs. read is determined by the matched route: if the route points to a distributor, it's a write. Everything else is a read.

#### Authorizer Interface

Authorization is pluggable, same pattern as `TenantValidator`:

```go
// Authorizer checks whether a subject can perform an action on a tenant.
type Authorizer interface {
    Authorize(sa string, tenant string, action Action) bool
}

type Action string

const (
    ActionRead  Action = "read"
    ActionWrite Action = "write"
)
```

Implementations:

| Implementation | Config Mode | Behavior |
|----------------|------------|----------|
| `AllowlistAuthorizer` | `allowlist` | SA in list → allow all tenants, all actions |
| `RBACAuthorizer` | `rbac` | SA must match a rule for this tenant + action |

```go
type Handler struct {
    auth       *OIDCAuthenticator
    tenants    TenantValidator
    authorizer Authorizer
    backends   map[string]*BackendProxy
}
```

The handler calls `authorizer.Authorize(sa, tenant, action)` after authentication and tenant validation. In `allowlist` mode this is just a set lookup. In `rbac` mode it evaluates the rules.

### Dynamic Tenant Discovery

Instead of a static tenant list in config, the gateway watches MTO Tenant CRs in the cluster and builds a live set of valid tenants.

```
┌─────────────────────────────────────┐
│           TenantStore               │
│                                     │
│  Polls Kubernetes API every 30s     │
│  (or watches with informer)         │
│                                     │
│  Lists: tenantoperator.stakater.com │
│         /v1beta3 Tenant CRs         │
│                                     │
│  Builds: Set{"tenant-a", "tenant-b"}│
│                                     │
│  Exposes: IsValid(name) bool        │
└─────────────────────────────────────┘
```

When a request arrives with tenant `tenant-a`, the gateway calls `TenantStore.IsValid("tenant-a")`. If no Tenant CR with that name exists, the request is rejected with 403.

This means:
- **New tenant created** → gateway picks it up on next poll, no restart needed
- **Tenant deleted** → gateway stops accepting requests for it
- **No manual tenant lists** to maintain in config

### Components

```
cmd/gateway/
  main.go              Load config, start TenantStore, start HTTP server

internal/gateway/
  config.go            Parse YAML config, validate backend/route definitions
  proxy.go             Build per-backend reverse proxies with mTLS transports
  handler.go           HTTP handler: extract tenant → auth → authorize → route → forward
  auth.go              OIDC token validation with multi-CA support
  authz.go             Authorizer interface + allowlist/RBAC implementations
  tenantstore.go       Watch/poll Tenant CRs, expose IsValid(name) bool
```

**config.go** — Reads the YAML config, returns typed structs for backends, routes, TLS paths, OIDC settings.

**proxy.go** — For each backend in config, creates an `httputil.ReverseProxy` with a dedicated `http.Transport` configured with that backend's mTLS client cert and CA. Routes within a backend are matched in order (first match wins).

**handler.go** — The main `ServeHTTP` entrypoint. Extracts tenant from URL, calls auth, calls tenant store, finds matching backend by path prefix, delegates to the backend's proxy.

**auth.go** — Validates Bearer tokens via OIDC discovery. Loads all CAs from the configured PEM file using `AppendCertsFromPEM`. Returns the token's `sub` claim (SA identity).

**tenantstore.go** — Maintains an in-memory set of valid tenant names. Periodically lists Tenant CRs from the Kubernetes API using a typed or dynamic client. Thread-safe reads via `sync.RWMutex`.

### TenantValidator Interface

Tenant validation is pluggable. The gateway depends on an interface, not on the Kubernetes-specific implementation.

```go
// TenantValidator checks whether a tenant name is valid.
type TenantValidator interface {
    IsValid(tenant string) bool
}
```

Implementations:

| Implementation | Source | Use case |
|----------------|--------|----------|
| `KubeTenantStore` | Watches MTO Tenant CRs | Production — tenants from cluster |
| `StaticTenantList` | Reads from config YAML | Testing or non-MTO setups |
| `AllowAll` | Returns true | Development / debugging |

The handler receives a `TenantValidator` at construction. In production, it's a `KubeTenantStore`. In tests, it's a `StaticTenantList` or `AllowAll`.

This separation means:
- Unit tests don't need a Kubernetes cluster
- The gateway can run standalone with a static tenant list
- Alternative tenant sources (e.g., a database, an API) can be added without changing the handler

---

## Sources

- [Observatorium API - main.go](https://github.com/observatorium/api/blob/main/main.go)
- [Observatorium API - authentication/oidc.go](https://github.com/observatorium/api/blob/main/authentication/oidc.go)
- [coreos/go-oidc - oidc.go](https://github.com/coreos/go-oidc/blob/v3/oidc/oidc.go)
- [coreos/go-oidc - jwks.go](https://github.com/coreos/go-oidc/blob/v3/oidc/jwks.go)
- [LokiStack Gateway Enhancement Proposal](https://github.com/openshift/enhancements/blob/master/enhancements/cluster-logging/loki-gateway-configuration.md)
- [Loki Operator API Docs](https://loki-operator.dev/docs/api.md/)
- [go-oidc Issue #273 - Certificate signed by unknown authority](https://github.com/coreos/go-oidc/issues/273)
- [Loki Multi-Tenancy Docs](https://grafana.com/docs/loki/latest/operations/multi-tenancy/)
- [Loki Authentication Docs](https://grafana.com/docs/loki/latest/operations/authentication/)
- [Netobserv Loki Hack Guide - Direct Access](https://github.com/netobserv/documents/blob/main/hack_loki.md)
- [Loki Issue #7081 - no org id](https://github.com/grafana/loki/issues/7081)
- [Loki Issue #2652 - readiness probe with auth](https://github.com/grafana/loki/issues/2652)
- [Forwarding Logs to LokiStack](https://loki-operator.dev/docs/forwarding_logs_to_gateway.md/)
- [Loki Operator API Types - lokistack_types.go](https://github.com/grafana/loki/blob/main/operator/api/loki/v1/lokistack_types.go)
- [ViaQ/loki-operator PR #77 - Add lokistack-gateway configuration (static mode)](https://github.com/ViaQ/loki-operator/pull/77)
- [ViaQ/loki-operator PR #65 - Add lokistack-gateway deployment](https://github.com/ViaQ/loki-operator/pull/65)
- [OpenShift Authentication Config - serviceAccountIssuer](https://docs.openshift.com/container-platform/4.14/authentication/bound-service-account-tokens.html)
