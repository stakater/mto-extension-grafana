# MTO Loki Gateway — Architecture

## The Problem

Loki's multi-tenancy relies entirely on a single HTTP header: `X-Scope-OrgID`. Loki **trusts the caller completely** — it has no built-in authentication or authorization. Anyone with network access to Loki can set this header to any value and read or write any tenant's logs.

Loki does ship a built-in gateway, but it has a critical bug: it uses `pem.Decode` to read CA certificates, which **loads only the first certificate** from a PEM bundle. In environments where the OIDC issuer (e.g., `kubernetes.default.svc`) and the JWKS endpoint (e.g., `api.ocpinfra01.csni.se`) are signed by different CAs, the built-in gateway cannot verify tokens.

This gateway replaces Loki's built-in gateway to fix both problems.

---

## How Loki Handles Tenants

### Write Path (Log Ingestion)

```
Client (Promtail / OTel Collector)
  │
  │  POST /loki/api/v1/push
  │  X-Scope-OrgID: team-a
  │  Body: { streams: [{ labels, entries }] }
  │
  ▼
Distributor
  │  reads X-Scope-OrgID → tags all streams with "team-a"
  │  hashes labels → picks ingesters
  │
  ▼
Ingester
  │  holds log streams in memory, per tenant
  │  flushes compressed chunks to storage
  │
  ▼
Object Storage (S3 / GCS / MinIO)
  ├── team-a/chunks/...     ← team-a's compressed log data
  ├── team-a/index/...      ← team-a's label index
  ├── team-b/chunks/...     ← completely separate
  └── team-b/index/...
```

The tenant ID from `X-Scope-OrgID` becomes the top-level storage prefix. Same label `{app="web"}` in two tenants produces completely separate data.

### Read Path (Log Queries)

```
Client (Grafana)
  │
  │  GET /loki/api/v1/query_range?query={app="web"}
  │  X-Scope-OrgID: team-a
  │
  ▼
Query Frontend
  │  caches results per tenant
  │  splits large time ranges into smaller sub-queries
  │
  ▼
Querier
  │  opens team-a's index ONLY
  │  finds chunks matching {app="web"} for team-a
  │  reads only team-a/chunks/...
  │  NEVER touches team-b's data
  │
  ▼
Returns only team-a's logs
```

The querier physically cannot return another tenant's data because it only opens that tenant's index.

---

## Gateway Architecture

```
                          ┌──────────────────────────────────────────────┐
                          │              MTO Loki Gateway                │
                          │                                              │
  Client Request          │  ┌──────────┐  ┌───────────────┐            │
  ──────────────────────► │  │          │  │               │            │
  Bearer: <SA token>      │  │ Handler  │──│ Authenticator │            │
  /api/logs/v1/{tenant}/… │  │          │  │               │            │
                          │  │ extracts │  │ OIDC verify   │            │
                          │  │ tenant   │  │ SA allowlist  │            │
                          │  │ from URL │  │               │            │
                          │  └────┬─────┘  └───────────────┘            │
                          │       │                                      │
                          │  ┌────▼──────────────────────┐              │
                          │  │   Tenant Authorizer        │              │
                          │  │                            │              │
                          │  │  Can this SA access this   │              │
                          │  │  tenant?                   │              │
                          │  │  - Static config mapping   │              │
                          │  │  - OR SubjectAccessReview  │              │
                          │  │  Denied? → 403             │              │
                          │  └────┬───────────────────────┘              │
                          │       │                                      │
                          │       │ sets X-Scope-OrgID = {tenant}        │
                          │       │ strips Authorization header          │
                          │       │                                      │
                          │  ┌────▼──────────────────────┐              │
                          │  │         Proxy              │              │
                          │  │                            │              │
                          │  │  /loki/api/v1/push ──► Distributor       │
                          │  │  everything else   ──► Query Frontend    │
                          │  │                            │              │
                          │  │  mTLS (client certs)       │              │
                          │  └────────────────────────────┘              │
                          └──────────────────────────────────────────────┘
```

### Components

#### 1. Handler — Entry point and router

*Why*: Loki has no concept of URL-based tenant routing. Someone needs to look at the incoming URL, figure out which tenant the request is for, and coordinate auth + authorization + forwarding in the right order.

- Extracts tenant from URL path `/api/logs/v1/{tenant}/...`
- Serves health endpoints (`/healthz`, `/readyz`) without authentication
- Rejects requests with no tenant in the path (400)
- Coordinates the pipeline: authenticate → authorize tenant → forward

#### 2. Authenticator — Identity verification

*Why*: Loki accepts any request with an `X-Scope-OrgID` header with no authentication whatsoever. Without this component, any pod with network access to Loki can read or write any tenant's logs.

- **OIDC token verification**: Validates the Bearer token against a Kubernetes OIDC provider, proving the caller is a real service account
- **Service account allowlist**: Checks the token's subject (e.g., `system:serviceaccount:ns:sa`) against a configured list
- Uses a custom TLS transport supporting multi-CA PEM bundles

#### 3. Tenant Authorizer — Tenant-namespace access control

*Why*: Authentication alone only confirms *who* the caller is. Without this component, any allowed service account can access *any* tenant's logs by changing the URL path. This component ensures a SA can only access tenants it has been explicitly granted permission for — the same isolation the built-in Red Hat gateway provides via SubjectAccessReview.

Two approaches:

**Option A — Static config mapping:**

```yaml
tenantAccess:
  "system:serviceaccount:otel-monitoring:grafana-instance-sa":
    - "team-a"
    - "team-b"
    - "application"
  "system:serviceaccount:opentelemetry:opentelemetry-collector":
    - "otel-grafana-demo-1"
    - "otel-grafana-demo-2"
```

After authentication, the authorizer checks:

```
authenticated subject = "system:serviceaccount:otel-monitoring:grafana-instance-sa"
requested tenant      = "team-b"  → in permitted list? → yes → forward
requested tenant      = "team-c"  → in permitted list? → no  → 403
```

- Simple, no external dependency
- Requires config update when tenants change

**Option B — SubjectAccessReview (Kubernetes RBAC):**

For every request, call the Kubernetes API:

```
POST /apis/authorization.k8s.io/v1/subjectaccessreviews
{
  "spec": {
    "user": "system:serviceaccount:otel-monitoring:grafana-sa",
    "resourceAttributes": {
      "namespace": "team-a",
      "verb": "get",
      "resource": "pods",
      "subresource": "logs"
    }
  }
}
```

- Dynamic — honors RBAC changes immediately without gateway restart
- Full parity with the built-in Red Hat gateway's security model
- Adds latency (~1-5ms per request, mitigated with caching)
- Requires the gateway's own SA to have permission to create SubjectAccessReviews

**Comparison:**

| | Static Config | SubjectAccessReview |
|---|---|---|
| Complexity | Low | Medium |
| Reacts to RBAC changes | No (needs restart) | Yes (immediate) |
| External dependency | None | Kubernetes API |
| Latency | None | ~1-5ms (cacheable) |
| Parity with built-in gateway | Partial | Full |

#### 4. Proxy — Tenant-scoped forwarding with mTLS

*Why*: Loki's distributor (writes) and query-frontend (reads) are separate services. Clients should not need to know which backend handles which request. The original Bearer token and tenant prefix in the URL are meaningless to Loki — something needs to translate the client-facing API into what Loki expects (`X-Scope-OrgID` header + native Loki paths).

Before forwarding:
- Strips tenant prefix: `/api/logs/v1/team-a/loki/api/v1/query` → `/loki/api/v1/query`
- Sets `X-Scope-OrgID: team-a`
- Removes `Authorization` header (backend doesn't need it, shouldn't see it)

Routing:
- `/loki/api/v1/push` → **Distributor**
- Everything else → **Query Frontend**

#### 5. TLS — Two separate trust domains

*Why*: The gateway talks to two completely different systems (Kubernetes OIDC and Loki backends) signed by different CAs. The OIDC side needs to trust multiple CAs in one PEM bundle (the bug upstream Loki gateway gets wrong with `pem.Decode`), while the Loki side needs mutual TLS with client certificates to prove the gateway's identity.

```
┌─────────────────────┐         ┌──────────────────────┐
│ OIDC Trust Domain   │         │ Loki Trust Domain     │
│                     │         │                       │
│ CA bundle (multi)   │         │ Client cert + key     │
│ ├── K8s service CA  │         │ Loki CA               │
│ └── External CA     │         │                       │
│                     │         │ Used for mTLS to      │
│ Used to verify      │         │ distributor +         │
│ OIDC discovery +    │         │ query-frontend        │
│ JWKS endpoints      │         │                       │
└─────────────────────┘         └──────────────────────┘
```

---

## What This Gateway Solves

| Problem | How |
|---------|-----|
| **No auth on Loki** — any pod can read/write any tenant | OIDC authentication + SA allowlist |
| **Header spoofing** — clients set `X-Scope-OrgID` to any value | Gateway overwrites the header from URL path; client value is ignored |
| **Direct backend access** — bypassing auth entirely | mTLS on Loki backends; only the gateway has the client cert |
| **Multi-CA OIDC trust** — built-in gateway's `pem.Decode` reads only first cert | Uses `AppendCertsFromPEM` to load all CAs from combined PEM bundle |
| **Write/Read routing** — distributor and query-frontend are separate | Gateway routes `/push` to distributor, everything else to query-frontend |

---

## Additional Considerations

**Rate limiting**: Per-tenant ingestion rate limits to prevent one tenant from overwhelming shared Loki resources. Per-SA request rate limits to prevent abuse.

**Audit logging**: Logging response status, bytes transferred, latency per request for compliance and debugging.

**Tenant validation**: Verifying the tenant in the URL path actually exists (e.g., checking against known tenants or Kubernetes namespaces). Currently any string is accepted.

**Observability**: Prometheus metrics for request count, latency histograms, error rates — broken down by tenant and SA. Health probes could check backend connectivity instead of returning static 200.

**Token caching**: OIDC verification hits the provider on every request. A short-lived cache (keyed by token hash) reduces latency and load on the OIDC provider.

**Graceful shutdown**: Draining in-flight requests on SIGTERM before stopping. Important in Kubernetes rolling deployments.

**Configuration reloading**: Hot-reloading the config file (or SIGHUP) to update SA allowlist or backends without restarts.

---

## Bypassing Loki's Built-in Gateway

Loki Operator deploys a LokiStack with a built-in gateway (`lokistack-gateway`) that handles authentication via OpenShift. To replace it with this custom gateway, the key change is **routing clients to the custom gateway instead of the built-in one, and pointing the custom gateway directly at Loki's internal services**.

### What changes

```
BEFORE (built-in gateway):

  Grafana/OTel → lokistack-gateway (built-in) → query-frontend / distributor
                 ├── OpenShift auth
                 └── pem.Decode bug (single CA only)

AFTER (custom gateway):

  Grafana/OTel → mto-loki-gateway (this project) → query-frontend / distributor
                 ├── OIDC auth + SA allowlist          (direct, bypassing built-in)
                 ├── AppendCertsFromPEM (multi-CA)
                 └── mTLS to backends
```

The custom gateway connects directly to Loki's **internal** HTTP services, bypassing the built-in gateway entirely:

- `https://loki-query-frontend-http.<namespace>.svc:3100` (reads)
- `https://loki-distributor-http.<namespace>.svc:3100` (writes)

### LokiStack CR

The LokiStack CR itself does not need changes. The internal services (query-frontend, distributor) are created regardless of gateway configuration. The custom gateway talks to these internal services directly.

```yaml
apiVersion: loki.grafana.com/v1
kind: LokiStack
metadata:
  name: loki-instance
  namespace: loki-instance
spec:
  size: 1x.small
  storage:
    schemas:
      - version: v13
        effectiveDate: "2024-01-01"
    secret:
      name: loki-s3
      type: s3
  tenants:
    mode: openshift-logging
```

Internal services created by the operator (these are the backends the custom gateway targets):

```
loki-instance-query-frontend-http.loki-instance.svc:3100
loki-instance-distributor-http.loki-instance.svc:3100
```

### Gateway Config

```yaml
listenAddr: ":8080"

oidc:
  issuerURL: https://kubernetes.default.svc
  clientID: https://kubernetes.default.svc
  caPath: /var/run/ca/oidc/ca-bundle.crt        # combined PEM: K8s service CA + external CA

tls:
  servingCertPath: /var/run/tls/serving/tls.crt  # gateway's own serving cert
  servingKeyPath: /var/run/tls/serving/tls.key
  clientCertPath: /var/run/tls/client/tls.crt    # mTLS client cert for Loki
  clientKeyPath: /var/run/tls/client/tls.key
  lokiCAPath: /var/run/ca/loki/service-ca.crt    # CA that signed Loki's serving certs

backends:
  queryFrontend: https://loki-instance-query-frontend-http.loki-instance.svc:3100
  distributor: https://loki-instance-distributor-http.loki-instance.svc:3100

allowedServiceAccounts:
  - "system:serviceaccount:otel-monitoring:grafana-instance-sa"
  - "system:serviceaccount:opentelemetry:opentelemetry-collector"
```

### GrafanaDatasource CR

The datasource points to the custom gateway instead of the built-in `lokistack-gateway`. The URL uses the tenant-scoped path format that this gateway expects.

```yaml
apiVersion: grafana.integreatly.org/v1beta1
kind: GrafanaDatasource
metadata:
  name: loki-logs
  namespace: otel-monitoring
spec:
  instanceSelector:
    matchLabels:
      app: grafana
  datasource:
    name: Loki
    type: loki
    access: proxy
    # Points to custom gateway, NOT the built-in lokistack-gateway
    # Tenant name is embedded in the URL path
    url: https://mto-loki-gateway.loki-instance.svc:8080/api/logs/v1/${tenant}
    jsonData:
      httpHeaderName1: Authorization
      tlsAuth: false
      tlsAuthWithCACert: true
    secureJsonData:
      httpHeaderValue1: "Bearer ${token}"
      tlsCACert: "${loki_ca_cert}"
```

For each tenant, the datasource URL changes:

```
# tenant: otel-grafana-demo-1
url: https://mto-loki-gateway.loki-instance.svc:8080/api/logs/v1/otel-grafana-demo-1

# tenant: application
url: https://mto-loki-gateway.loki-instance.svc:8080/api/logs/v1/application
```

### OTel Collector Config

The OTel Collector's Loki exporter also points to the custom gateway with the tenant in the path:

```yaml
exporters:
  loki:
    endpoint: https://mto-loki-gateway.loki-instance.svc:8080/api/logs/v1/otel-grafana-demo-1/loki/api/v1/push
    auth:
      authenticator: bearertokenauth
    tls:
      ca_file: /var/run/ca/loki/service-ca.crt
```

### Network Policies

If the cluster has network policies restricting pod-to-pod traffic, add rules to allow:

```
mto-loki-gateway  →  loki-instance-query-frontend-http:3100  (reads)
mto-loki-gateway  →  loki-instance-distributor-http:3100      (writes)
grafana           →  mto-loki-gateway:8080                    (datasource)
otel-collector    →  mto-loki-gateway:8080                    (log push)
```

### Certificates Required

| Secret/Mount | What | Source |
|-------------|------|--------|
| `oidc/ca-bundle.crt` | Combined PEM with K8s service CA + external JWKS CA | Manually assembled or via ConfigMap |
| `serving/tls.crt + tls.key` | Gateway's own TLS serving cert | cert-manager or OpenShift service-ca |
| `client/tls.crt + tls.key` | mTLS client cert that Loki backends trust | Signed by the same CA Loki uses |
| `loki/service-ca.crt` | CA that signed Loki's internal serving certs | OpenShift service-ca or Loki Operator CA |
