# Local Demo Setup Guide

Full setup for mto-extension-grafana with Dex SSO, multi-tenant users, Loki, and the Loki gateway on a Kind cluster.

## Prerequisites

- Kind cluster with `deploy-core` already done (Grafana Operator, Grafana instance, cert-manager, extension controller)
- `helm`, `kubectl`, `kustomize`
- GHCR credentials (`GHCR_USERNAME`, `GHCR_TOKEN`)
- SSH agent with a key that has access to `github.com/stakater-ab/*` (for building the Loki gateway)

## 1. Dex + DCO (Dex Config Operator)

Dex provides OIDC authentication. DCO manages Dex config via CRDs (`DexConfig`, `Client`, `LocalUser`).

### Install Dex and DCO via Helm

```sh
# Login to GHCR for DCO chart
echo "$GHCR_TOKEN" | helm registry login ghcr.io --username "$GHCR_USERNAME" --password-stdin

# Create dex namespace + GHCR pull secret
kubectl create namespace dex --dry-run=client -o yaml | kubectl apply -f -
kubectl -n dex create secret docker-registry saap-dockerconfigjson \
  --docker-server=ghcr.io \
  --docker-username="$GHCR_USERNAME" \
  --docker-password="$GHCR_TOKEN" \
  --dry-run=client -o yaml | kubectl apply -f -

# Install Dex (Helm chart reads config from a secret managed by DCO)
helm repo add dex https://charts.dexidp.io
helm upgrade --install dex dex/dex \
  --namespace dex \
  --set 'configSecret.create=false' \
  --set 'configSecret.name=dex-config' \
  --set 'image.tag=latest'

# Install DCO
helm upgrade --install dco oci://ghcr.io/stakater/charts/dex-config-operator \
  --version 0.0.2 \
  --namespace dex \
  --set 'imagePullSecrets[0].name=saap-dockerconfigjson'
```

> **Important:** Use `image.tag=latest` for Dex. Version v2.44.0 has a bug where `staticPasswords.groups` is silently dropped during config parsing. The fix is on Dex master but not yet in a release.

### Apply DexConfig and Grafana Client

```sh
kubectl apply -f test/dex/dex-config.yaml
kubectl apply -f test/dex/dex-grafana-client.yaml
```

This creates:
- `DexConfig` with `issuer: http://localhost:5556`
- `Client` with id `grafana-demo-client` and redirect to `http://localhost:3000/login/generic_oauth`

DCO generates the `dex-config` secret and Dex starts.

### Wait for Dex

```sh
kubectl rollout status deployment/dex -n dex --timeout=120s
```

If Dex stays in `ContainerCreating`, ensure the `dex-config` secret exists (DCO creates it after the DexConfig CR is applied).

## 2. Users and Groups

Users are created via DCO `LocalUser` CRs. Each user has a Secret with credentials and groups.

### Group naming convention

Groups must match the `tenantRoleMapping` patterns in the Grafana extension CR:

```
tenant-{{ .Tenant }}-{{ .Role }}s
```

For tenant `tenant-a`:
| Role | Group name |
|------|-----------|
| Owner (Admin) | `tenant-tenant-a-owners` |
| Editor | `tenant-tenant-a-editors` |
| Viewer | `tenant-tenant-a-viewers` |

### Create users

```yaml
# sarah: tenant-a Owner + tenant-b Owner + tenant-c Editor
apiVersion: v1
kind: Secret
metadata:
  name: sarah-user-creds
  namespace: dex
type: Opaque
stringData:
  username: "sarah"
  email: "sarah@demo.local"
  # password: test (bcrypt hash)
  password: "$2y$10$JAFZZE70YCH4G4QxOtRkXuG6q9KdxcKIYK8wqmoqIqzU9owejWSR2"
  groups: "tenant-tenant-a-owners,tenant-tenant-b-owners,tenant-tenant-c-editors"
---
apiVersion: auth.stakater.com/v1alpha1
kind: LocalUser
metadata:
  name: sarah
  namespace: dex
spec:
  userID: "1001"
  credentialSecretRef:
    name: sarah-user-creds
    namespace: dex
---
# james: tenant-a Editor + tenant-b Owner
apiVersion: v1
kind: Secret
metadata:
  name: james-user-creds
  namespace: dex
type: Opaque
stringData:
  username: "james"
  email: "james@demo.local"
  password: "$2y$10$JAFZZE70YCH4G4QxOtRkXuG6q9KdxcKIYK8wqmoqIqzU9owejWSR2"
  groups: "tenant-tenant-a-editors,tenant-tenant-b-owners"
---
apiVersion: auth.stakater.com/v1alpha1
kind: LocalUser
metadata:
  name: james
  namespace: dex
spec:
  userID: "1002"
  credentialSecretRef:
    name: james-user-creds
    namespace: dex
```

### Generate a bcrypt hash for a custom password

```sh
htpasswd -nbBC 10 "" yourpassword | tr -d ':\n' | sed 's/$2b/$2y/'
```

### Updating a user's groups

When you change the Secret, trigger a DCO reconcile and restart Dex:

```sh
kubectl patch secret sarah-user-creds -n dex --type merge \
  -p '{"stringData":{"groups":"tenant-tenant-a-owners,tenant-tenant-b-viewers"}}'
kubectl annotate localuser sarah -n dex --overwrite reconcile-trigger="$(date +%s)"
kubectl rollout restart deployment/dex -n dex
```

Users must **log out and back in** to Grafana for group changes to take effect (orgMapping is evaluated at login time).

## 3. Grafana Extension CR (Inline SSO)

Update the Grafana extension CR to use inline SSO pointing to Dex:

```yaml
apiVersion: telemetry.tenantoperator.stakater.com/v1alpha1
kind: Grafana
metadata:
  name: grafana-sample
  namespace: mto-extension-grafana-system
spec:
  server:
    name: grafana
    namespace: telemetry
  sso:
    mode: inline
    idp:
      issuer: http://dex.dex.svc.cluster.local:5556
      clientId: grafana-demo-client
      clientSecret: REDACTED
      redirectUri: http://localhost:3000/login/generic_oauth
      scope: openid email profile groups offline_access
      authUrl: http://localhost:5556/auth          # browser-facing (port-forward)
      tokenUrl: http://dex.dex.svc.cluster.local:5556/token   # in-cluster
      apiUrl: http://dex.dex.svc.cluster.local:5556/userinfo  # in-cluster
      loginAttributePath: preferred_username
      orgAttributeName: groups
      roleAttributeName: groups
  tenantRoleMapping:
    admin:
      grafanaRole: grafanaadmin
      pattern: clusteradmin || cluster-admin
    owner:
      grafanaRole: admin
      pattern: "tenant-{{ .Tenant }}-{{ .Role }}s"
    editor:
      grafanaRole: editor
      pattern: "tenant-{{ .Tenant }}-{{ .Role }}s"
    viewer:
      grafanaRole: viewer
      pattern: "tenant-{{ .Tenant }}-{{ .Role }}s"
    tieBreakStrategy: highest
    fallback: deny
  scaffolding:
    mode: OnAnnotation
  deletionPolicy: Delete
```

Key points:
- `authUrl` uses `localhost:5556` (browser reaches Dex via port-forward)
- `tokenUrl` and `apiUrl` use `dex.dex.svc.cluster.local:5556` (Grafana pod reaches Dex in-cluster)
- `clientId` and `clientSecret` must match the DCO `Client` CR

## 4. Loki

Deploy Loki in monolithic mode with multi-tenancy enabled (`auth_enabled: true`):

```sh
kubectl apply -f /path/to/blogpost/manifests/loki/loki.yaml
kubectl -n loki-system rollout status deployment/loki --timeout=120s
```

This creates a Loki instance at `http://loki.loki-system.svc:3100` with in-memory storage.

## 5. Loki Gateway

The Loki gateway is required for Loki datasources. The extension rewrites Loki URLs to include the tenant name in the path (e.g., `/api/logs/v1/tenant-a/`), which the gateway routes to Loki with the correct `X-Scope-OrgID` header.

### Build and load the image

```sh
# Build from the mto-loki-gateway repo (requires SSH agent for private deps)
cd ~/Documents/Stakater/GitHub/mto-loki-gateway
make docker-build   # uses local.Dockerfile with --ssh default

# Load into Kind
kind load docker-image ghcr.io/stakater/mto-loki-gateway:v0.0.1 --name e2e-test-cluster
```

If `kind load` fails with "failed to detect containerd snapshotter":
```sh
docker save ghcr.io/stakater/mto-loki-gateway:v0.0.1 -o /tmp/loki-gw.tar
docker exec -i e2e-test-cluster-control-plane \
  ctr --namespace=k8s.io images import - < /tmp/loki-gw.tar
```

### Deploy via kustomize

```sh
cd ~/Documents/Stakater/Blogpost
kustomize build --load-restrictor LoadRestrictionsNone manifests/loki-gw/ | kubectl apply --server-side -f -
```

### Set imagePullPolicy and configure args

```sh
# Use local image (don't pull from registry)
kubectl -n mto-loki-gateway-system patch deployment mto-loki-gateway-controller-manager \
  --type json -p '[{"op":"add","path":"/spec/template/spec/containers/0/imagePullPolicy","value":"Never"}]'

# Configure gateway: SA-allowlist mode, plain HTTP to Loki
kubectl -n mto-loki-gateway-system patch deployment mto-loki-gateway-controller-manager \
  --type json -p '[{"op":"replace","path":"/spec/template/spec/containers/0/args","value":[
    "--leader-elect",
    "--listen-address=:8080",
    "--health-probe-bind-address=:8081",
    "--metrics-bind-address=:8443",
    "--authz-mode=sa-allowlist",
    "--token-cache-ttl=60s",
    "--token-cache-max=1000",
    "--loki-distributor=http://loki.loki-system.svc:3100",
    "--loki-query-frontend=http://loki.loki-system.svc:3100",
    "--loki-querier=http://loki.loki-system.svc:3100",
    "--loki-ruler=http://loki.loki-system.svc:3100",
    "--loki-compactor=http://loki.loki-system.svc:3100"
  ]}]'
```

### Configure SA allowlist

Add the Grafana reader SA so the gateway accepts its requests:

```sh
kubectl patch configmap mto-loki-gateway-sa-allowlist -n mto-loki-gateway-system \
  --type merge -p '{"data":{"read-sas":"system:serviceaccount:telemetry:reader"}}'

# Restart to pick up the ConfigMap change
kubectl rollout restart deployment/mto-loki-gateway-controller-manager -n mto-loki-gateway-system
```

### Fix network policy

The default network policy only allows ingress from the `grafana` namespace. If Grafana is in `telemetry`, add it:

```sh
kubectl patch networkpolicy mto-loki-gateway-gateway-ingress -n mto-loki-gateway-system \
  --type json -p '[{"op":"add","path":"/spec/ingress/-","value":{
    "from":[{"namespaceSelector":{"matchLabels":{"kubernetes.io/metadata.name":"telemetry"}}}],
    "ports":[{"port":8080,"protocol":"TCP"}]
  }}]'
```

## 6. Loki Datasource

### Create reader ServiceAccount and token

```sh
kubectl create serviceaccount reader -n telemetry
TOKEN=$(kubectl create token reader -n telemetry --duration=87600h)
kubectl -n telemetry create secret generic reader-token \
  --from-literal=token="Bearer ${TOKEN}" \
  --dry-run=client -o yaml | kubectl apply -f -
```

### Create GrafanaDatasource CR

The datasource URL must use the **gateway** URL with a `placeholder` path segment that the extension replaces with the tenant name:

```yaml
apiVersion: grafana.integreatly.org/v1beta1
kind: GrafanaDatasource
metadata:
  name: loki-datasource
  namespace: telemetry                              # must match spec.server.namespace
  annotations:
    mto.grafana/tenant: "tenant-a, tenant-b, tenant-c"
spec:
  instanceSelector:
    matchLabels:
      datasource: grafana
  allowCrossNamespaceImport: true
  resyncPeriod: 10m0s
  valuesFrom:
    - targetPath: "secureJsonData.httpHeaderValue1"
      valueFrom:
        secretKeyRef:
          name: reader-token
          key: token
  datasource:
    uid: loki-ds
    name: Loki
    type: loki
    access: proxy
    url: "http://mto-loki-gateway-controller-manager.mto-loki-gateway-system.svc:80/api/logs/v1/placeholder"
    isDefault: false
    editable: false
    secureJsonData:
      httpHeaderValue1: "${token}"
    jsonData:
      httpHeaderName1: "Authorization"
      httpHeaderName2: "X-Scope-OrgID"
      httpMethod: POST
      timeout: "60"
      maxLines: 1000
```

The extension will create per-tenant copies:
- tenant-a: `uid=loki-ds-tenant-a`, url=`.../api/logs/v1/tenant-a/`
- tenant-b: `uid=loki-ds-tenant-b`, url=`.../api/logs/v1/tenant-b/`

> **Do not point Loki datasources directly at Loki** (without the gateway). The extension always rewrites the URL path for Loki-type datasources, which produces broken URLs without a gateway in front.

## 7. Port-forwarding and access

```sh
# Grafana
kubectl port-forward -n telemetry svc/grafana-service 3000:3000

# Dex (required for SSO login)
kubectl port-forward -n dex svc/dex 5556:5556
```

Open `http://localhost:3000` and click "Sign in with Dex".

## Troubleshooting

| Problem | Cause | Fix |
|---------|-------|-----|
| User only in Main Org after login | Stale session from before groups were configured | Delete user via API, log in again |
| Groups empty in Dex logs (`groups=[]`) | Dex v2.44.0 bug drops `staticPasswords.groups` | Use `image.tag=latest` in Helm |
| DCO doesn't pick up Secret changes | Secret change doesn't trigger LocalUser reconcile | Annotate the LocalUser CR + restart Dex |
| Gateway denies all requests | SA allowlist ConfigMap is empty | Patch ConfigMap with reader SA, restart gateway |
| Grafana can't reach gateway | NetworkPolicy blocks traffic from Grafana namespace | Add Grafana's namespace to ingress policy |
| `kind load` fails with snapshotter error | Kind/containerd version mismatch | Use `docker save` + `ctr images import` |
