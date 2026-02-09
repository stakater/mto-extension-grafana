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
  GET https://api.ocpinfra01.csni.se:6443/openid/v1/jwks
  TLS cert signed by: CSNCA10-CA
  Needs: CSNCA10-CA in trust pool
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
  "jwks_uri": "https://api.ocpinfra01.csni.se:6443/openid/v1/jwks"
}
```

Kubernetes hardcodes the external API URL for `jwks_uri` in the OIDC discovery document. We don't control this.

```
kubernetes.default.svc          -> internal service -> cert signed by service-network-signer
api.ocpinfra01.csni.se:6443    -> external API     -> cert signed by CSNCA10-CA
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
  | CSNCA10-CA                |  <- IGNORED (second PEM block)
  | (for api.ocpinfra01)      |
  +---------------------------+

Result:
  CertPool contains: [service-network-signer]

  Discovery -> kubernetes.default.svc    -> OK (CA in pool)
  JWKS      -> api.ocpinfra01.csni.se    -> FAIL (CSNCA10-CA NOT in pool)
```

---

## 2. Dex Approach - Complete Change List

### Why Dex Solves the CA Problem

```
Current (Kubernetes OIDC):
  issuerURL:  https://kubernetes.default.svc        -> CA: service-network-signer
  jwks_uri:   https://api.ocpinfra01.csni.se:6443   -> CA: CSNCA10-CA
  Two different hosts, two CAs, but gateway only loads first CA from PEM

With Dex:
  issuerURL:  https://dex-dex-instance.apps.ocpinfra01.csni.se/dex
  jwks_uri:   https://dex-dex-instance.apps.ocpinfra01.csni.se/dex/keys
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
      issuerURL: https://dex-dex-instance.apps.ocpinfra01.csni.se/dex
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
cat /tmp/service-network-ca.crt /tmp/csnca10-clean.crt > /tmp/loki-combined-system-ca.crt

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

Without the SSL_CERT_FILE patch, and without issuerCA, the gateway has **no custom CAs at all**. The container's system trust store contains only 148 standard public CAs - neither `service-network-signer` nor `CSNCA10-CA` is included. Result: `x509: certificate signed by unknown authority` for both endpoints.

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

## 6. Proposed Solution: mto-loki-gateway (Bypass Loki Gateway)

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
                    ┌──────────────────────────────┐
                    │       mto-loki-gateway        │
                    │                                │
  Grafana ──────────►  1. Extract Bearer token       │
  (reads)           │  2. Validate JWT (both CAs)    │
                    │  3. Extract sub claim           │
  OTel Collector ───►  4. Check tenant RBAC           │
  (writes)          │  5. Route request               │
                    │                                │
                    └─────────┬──────────┬───────────┘
                              │          │
                     reads    │          │  writes
                              ▼          ▼
                    ┌──────────┐  ┌──────────────┐
                    │  query-  │  │ distributor   │
                    │ frontend │  │              │
                    │ :3100    │  │  :3100       │
                    └────┬─────┘  └──────┬───────┘
                         │               │
                         ▼               ▼
                    ┌────────────────────────┐
                    │    Loki Storage         │
                    │  (tenant-isolated by    │
                    │   X-Scope-OrgID)        │
                    └────────────────────────┘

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

### What Changes Outside LokiStack

| Where | What | Change |
|-------|------|--------|
| **GrafanaDatasource CR** | `url` field | Change from `https://loki-gateway-http.loki-instance.svc:8080/api/logs/v1/...` to `https://mto-loki-gateway.loki-instance.svc:8080/api/logs/v1/...` |
| **OTel Collector config** | Loki exporter endpoint | Change from Loki gateway URL to mto-loki-gateway URL |
| **mto-loki-gateway ConfigMap** | New | Tenant-to-SA mappings, CA file paths, Loki backend service URLs |
| **mto-loki-gateway Deployment** | New | The gateway pod itself |
| **mto-loki-gateway Service** | New | ClusterIP service exposing port 8080 |
| **CA ConfigMap** | New | Combined PEM with both `service-network-signer` and `CSNCA10-CA` |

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

### Tenant RBAC in mto-loki-gateway

The gateway loads tenant access rules from a ConfigMap:

```yaml
tenants:
  otel-grafana-demo-1:
    readers:
      - "system:serviceaccount:otel-monitoring:grafana-instance-sa"
    writers:
      - "system:serviceaccount:otel-monitoring:otel-collector-sa"
  otel-grafana-demo-2:
    readers:
      - "system:serviceaccount:otel-monitoring:grafana-instance-sa"
    writers:
      - "system:serviceaccount:otel-monitoring:otel-collector-sa"
```

### Files to Create

| Path | Purpose |
|------|---------|
| `cmd/gateway/main.go` | Entry point |
| `internal/gateway/config.go` | Configuration loading |
| `internal/gateway/auth.go` | OIDC token validation with multi-CA |
| `internal/gateway/authz.go` | Per-tenant authorization |
| `internal/gateway/proxy.go` | Reverse proxy with URL rewriting |
| `internal/gateway/handler.go` | HTTP handler combining auth + proxy |
| `internal/gateway/metrics.go` | Prometheus metrics |
| `gateway.Dockerfile` | Container image |
| `helm/mto-loki-gateway/` | Helm chart for deployment |

---

## Sources

- [Observatorium API - main.go](https://github.com/observatorium/api/blob/main/main.go)
- [Observatorium API - authentication/oidc.go](https://github.com/observatorium/api/blob/main/authentication/oidc.go)
- [coreos/go-oidc - oidc.go](https://github.com/coreos/go-oidc/blob/v3/oidc/oidc.go)
- [coreos/go-oidc - jwks.go](https://github.com/coreos/go-oidc/blob/v3/oidc/jwks.go)
- [LokiStack Gateway Enhancement Proposal](https://github.com/openshift/enhancements/blob/master/enhancements/cluster-logging/loki-gateway-configuration.md)
- [Loki Operator API Docs](https://loki-operator.dev/docs/api.md/)
- [go-oidc Issue #273 - Certificate signed by unknown authority](https://github.com/coreos/go-oidc/issues/273)
