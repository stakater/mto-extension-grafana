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
| **Combined OIDC CA ConfigMap** | PEM with both `service-network-signer` and `CSNCA10-CA` for OIDC validation |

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

The gateway does NOT need per-tenant RBAC. Tenant authorization is already handled by other layers:

```
Layer 1 - Grafana (who sees what):
  User logs in via SSO -> assigned to org otel-grafana-demo-1 with role Viewer/Editor/Admin
  User can only see datasources in their org

Layer 2 - mto-extension-grafana (which tenant each org queries):
  Creates per-org Loki datasources with correct tenant in URL and X-Scope-OrgID header
  org otel-grafana-demo-1 -> X-Scope-OrgID: otel-grafana-demo-1

Layer 3 - Loki (storage-level isolation):
  Data is stored and queried per X-Scope-OrgID, tenants can't see each other's logs
```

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
| **Combined CA ConfigMap** | New | PEM with both `service-network-signer` and `CSNCA10-CA` for OIDC |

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
