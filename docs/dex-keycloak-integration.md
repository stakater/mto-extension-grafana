# Dex + Keycloak + Grafana Integration Guide

This document describes the issues encountered and fixes applied when integrating Grafana with Dex (using Keycloak as the upstream IdP) managed by the Dex Config Operator (DCO).

## Architecture Overview

```
User → Grafana → Dex → Keycloak
                  ↑
            DCO manages
            dex-config secret
```

## Issues and Fixes

### 1. Dex Config Secret Management

**Issue:** The Helm chart was creating the `dex-config` secret with hardcoded OpenShift connector, conflicting with DCO which should manage it dynamically.

**Fix:** Remove the `config-secret.yaml` template from the `dex-instance` Helm chart and let DCO generate the secret from DexConfig, Client, and Connector CRs.

**Files changed:**
- `plankton-catalog/dex-instance/helm/templates/config-secret.yaml` - Deleted

---

### 2. CA Certificate for Keycloak TLS

**Issue:** Dex couldn't verify Keycloak's TLS certificate:
```
failed to create connector keycloak: failed to get provider: tls: failed to verify certificate: x509: certificate signed by unknown authority
```

**Fix:** Mount the trusted CA bundle in the Dex deployment.

**Files changed:**
- `plankton-catalog/dex-instance/helm/values.yaml`:
```yaml
volumes:
  - name: ca-chain
    configMap:
      name: config-trusted-cabundle

volumeMounts:
  - name: ca-chain
    mountPath: /etc/ssl/certs/ca-certificates.crt
    subPath: ca-bundle.crt
    readOnly: true
```

---

### 3. Keycloak Connector Redirect URI

**Issue:** Callback URL mismatch:
```
expected callback URL "https://dex.../dex/callback" did not match the URL in the config "https://dex.../callback"
```

**Fix:** Add `/dex` prefix to the `redirectURI` in the Keycloak connector secret.

**Files changed:**
- `ocp-infra-gitops/.../dex-keycloak-connector.yaml`:
```yaml
redirectURI: https://dex-dex-instance.apps.ocpinfra01.csni.se/dex/callback
```

---

### 4. Duplicate OpenID Scope

**Issue:** Invalid scope error from Keycloak:
```
Invalid scopes: openid openid profile email groups offline_access
```

Dex automatically adds `openid` for OIDC connectors. If `openid` is also in the connector's scopes list, it gets duplicated.

**Fix:** Remove `openid` from the Keycloak connector scopes - Dex adds it automatically.

**Files changed:**
- `ocp-infra-gitops/.../dex-keycloak-connector.yaml`:
```yaml
scopes:
  - profile
  - email
  - offline_access
  # openid is added automatically by Dex
```

---

### 5. Client ID Mismatch

**Issue:** Grafana was configured with `client_id: grafana-otel` but Dex Client CR had `id: grafana-client`.

**Fix:** Align both to use the same client ID (`grafana-client`).

**Files changed:**
- `plankton-catalog/grafana-opentelemetry-instance/helm/values.yaml`:
```yaml
dex:
  client_id: "grafana-client"
  client_secret: "REDACTED"
```

---

### 6. Missing `/dex` Prefix in URLs

**Issue:** mto-extension-grafana CR had URLs without `/dex` prefix:
```yaml
authUrl: https://dex.../auth      # Wrong
tokenUrl: https://dex.../token    # Wrong
```

**Fix:** Add `/dex` prefix to all Dex URLs.

**Files changed:**
- `ocp-infra-gitops/.../grafana-extension-cr.yaml`:
```yaml
issuer: https://dex-dex-instance.apps.ocpinfra01.csni.se/dex
authUrl: https://dex-dex-instance.apps.ocpinfra01.csni.se/dex/auth
tokenUrl: https://dex-dex-instance.apps.ocpinfra01.csni.se/dex/token
apiUrl: https://dex-dex-instance.apps.ocpinfra01.csni.se/dex/userinfo
```

---

### 7. Grafana Admin Credentials Secret Name

**Issue:** mto-extension-grafana controller couldn't find admin credentials:
```
Secret "grafana-admin-credentials" not found
```

The controller has a hardcoded secret name `grafana-admin-credentials`, but Grafana Operator creates it as `grafana-instance-admin-credentials`.

**Fix:** Create a secret with the expected name:
```bash
kubectl create secret generic grafana-admin-credentials -n otel-monitoring \
  --from-literal=GF_SECURITY_ADMIN_USER="<user>" \
  --from-literal=GF_SECURITY_ADMIN_PASSWORD="<pass>"
```

**Note:** This should be fixed in the mto-extension-grafana code to derive the secret name from `<grafana-name>-admin-credentials`.

---

### 8. Keycloak Email Claim as Array

**Issue:** Keycloak returned email as an array instead of string:
```json
"email": ["user@example.com"]  // Wrong
"email": "user@example.com"    // Expected
```

**Fix:** In Keycloak, update the email mapper:
1. Go to **Client scopes** → `email` → **Mappers**
2. Edit the email mapper
3. Set **Multivalued**: OFF

---

### 9. Keycloak Redirect URI Not Configured

**Issue:** Keycloak rejected the redirect URI:
```
Invalid parameter: redirect_uri
```

**Fix:** In Keycloak Admin Console:
1. Go to **Clients** → `grafana-demo-client`
2. Add to **Valid redirect URIs**:
   ```
   https://dex-dex-instance.apps.ocpinfra01.csni.se/dex/callback
   ```

---

### 10. Groups Scope Not Available

**Issue:** Keycloak didn't have a `groups` scope configured, causing:
```
Invalid scopes: openid profile email groups offline_access
```

**Fix (Option A):** Create `groups` scope in Keycloak:
1. Go to **Client scopes** → **Create client scope**
2. Name: `groups`, Type: Default
3. Add mapper: **Group Membership**
   - Token Claim Name: `groups`
   - Add to ID token: ON
   - Add to userinfo: ON
4. Assign to the client

**Fix (Option B):** Remove `groups` from Dex connector scopes if not needed immediately.

---

### 11. User Assigned Admin Role for All Tenants

**Issue:** After successful login, users were assigned Admin role in all tenant organizations instead of their correct per-tenant roles.

User with groups:
- `tenant-otel-grafana-demo-1-owners` → Should be Admin in `otel-grafana-demo-1`
- `tenant-otel-grafana-demo-2-editors` → Should be Editor in `otel-grafana-demo-2`

**Root cause:** The `groups` scope was removed from the Dex connector (to fix issue #10), so Keycloak wasn't returning group claims. Without groups:
1. Grafana's `role_attribute_path` couldn't evaluate group membership
2. The `org_mapping` (managed by sidecar) couldn't match users to orgs
3. Users fell back to `auto_assign_org_role: Admin` (default in grafana.yaml)

**Fix:**
1. Create `groups` scope in Keycloak (see issue #10)
2. Add `groups` back to Dex connector scopes:
```yaml
scopes:
  - profile
  - email
  - groups
  - offline_access
```

**Files changed:**
- `ocp-infra-gitops/.../dex-keycloak-connector.yaml`

**Important:** The `groups` scope MUST be configured in Keycloak before adding it to the Dex connector, otherwise login will fail with "Invalid scopes" error.

---

## Configuration Checklist

### Dex Connector (Keycloak)
- [ ] `redirectURI` includes `/dex/callback`
- [ ] `scopes` does NOT include `openid` (Dex adds it automatically)
- [ ] `scopes` includes `groups` for proper role/org mapping
- [ ] CA certificate mounted for TLS verification
- [ ] `insecureEnableGroups: true` set to pass groups to Grafana

### Grafana
- [ ] `client_id` matches Dex Client CR
- [ ] `client_secret` matches Dex Client CR
- [ ] All URLs include `/dex` prefix

### mto-extension-grafana CR
- [ ] `issuer` includes `/dex` suffix
- [ ] `authUrl`, `tokenUrl`, `apiUrl` include `/dex` prefix
- [ ] `grafana-admin-credentials` secret exists in Grafana namespace

### Keycloak
- [ ] Client has valid redirect URI with `/dex/callback`
- [ ] Email mapper returns string (not array)
- [ ] Required scopes assigned to client (profile, email, offline_access, groups)
- [ ] Groups scope created with Group Membership mapper:
  - Token Claim Name: `groups`
  - Full group path: OFF
  - Add to ID token: ON
  - Add to access token: ON
  - Add to userinfo: ON

---

## Useful Commands

### Trigger DCO Reconcile
```bash
kubectl annotate dexconfig dex-instance -n dex-instance reconcile="$(date +%s)" --overwrite
kubectl annotate connector keycloak-connector -n dex-instance reconcile="$(date +%s)" --overwrite
```

### Regenerate Dex Config
```bash
kubectl delete secret dex-config -n dex-instance
kubectl annotate dexconfig dex-instance -n dex-instance reconcile="$(date +%s)" --overwrite
```

### Restart Dex
```bash
kubectl rollout restart deployment/dex-instance -n dex-instance
```

### Check Dex Logs
```bash
kubectl logs -n dex-instance -l app.kubernetes.io/name=dex --tail=50
```

### Trigger mto-extension-grafana Reconcile
```bash
kubectl annotate grafana.telemetry.tenantoperator.stakater.com mto-extension-grafana \
  -n mto-extension-grafana-system reconcile="$(date +%s)" --overwrite
```

### Check mto-extension-grafana Logs
```bash
kubectl logs -n mto-extension-grafana-system -l control-plane=controller-manager --tail=50
```
