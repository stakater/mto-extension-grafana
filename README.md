# Tenant Operator Grafana Extension

Tenant Operator Grafana Extension

## E2E tests with `Dex` and DCO and upstream Keycloak
To run E2E tests locally, follow these steps.

```sh
make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
```

```sh
make deploy IMG="ghcr.io/stakater/mto-extension-grafana:dev" \
  GHCR_USERNAME=<YOUR_USERNAME> GHCR_TOKEN=ghp_xxxxx
```

`deploy` installs CRDs, creates the GHCR pull secret, loads the image into Kind,
installs the Tenant CRD, Prometheus Operator, cert-manager, Grafana Operator,
and a Grafana instance, deploys the controller (with roll out diagnostics), and
then runs the demo deploy (`Dex` + DCO + demo manifests):

The token needs valid pull images permission from GHCR for the user.

`make test-e2e`

## Local testing

`make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev`

`make deploy-core IMG="ghcr.io/stakater/mto-extension-grafana:dev" \
GHCR_USERNAME=<YOUR_USERNAME> GHCR_TOKEN=ghp_xxxxx`

```sh
kubectl apply -f test/manifests/grafana-extension.yaml
kubectl apply -f test/manifests/tenant.yaml
kubectl apply -f test/manifests/datasource-loki.yaml
kubectl apply -f test/manifests/dashboard-loki.yaml
```

### Log in to Grafana

`kubectl port-forward svc/grafana-service -n telemetry 3000:3000`

```sh
export GRAFANA_PASSWORD=$(
  kubectl get secret grafana-admin-credentials -n telemetry \
    -o jsonpath='{.data.GF_SECURITY_ADMIN_PASSWORD}' | base64 -D
)
```

Login URL: `http://localhost:3000/login`

Username: `admin`
Password: `$GRAFANA_PASSWORD`

## Local testing with `Dex` and DCO and upstream Keycloak

```sh
make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
```

```sh
make deploy IMG="ghcr.io/stakater/mto-extension-grafana:dev" \
  GHCR_USERNAME=<YOUR_USERNAME> GHCR_TOKEN=ghp_xxxxx
```

Port-forward Grafana and `Dex`:

```sh
kubectl port-forward -n telemetry svc/grafana-service 3000:3000
kubectl port-forward -n dex svc/dex 5556:5556
```

Add dashboards and data sources:

```sh
kubectl apply -f test/manifests/datasource-loki.yaml
kubectl apply -f test/manifests/dashboard-loki.yaml
```

Add tenants:

```sh
kubectl apply -f test/manifests/tenant-a.yaml
kubectl apply -f test/manifests/tenant-b.yaml
```

External Keycloak console:
`https://mto-demo-keycloak.apps.xy1462m7s.stakater.cloud/admin/master/console/#/mto/users`

Ask for credentials.

### Keycloak requirements

Besides the basic OIDC confidential client setup (client ID, secret,
redirect URIs, and standard scopes like roles/groups/profile/email), the
critical requirement is adding a Group Membership protocol mapper named
"Group" that maps user groups to the "groups" claim in JWT tokens (with
full path disabled and multi-valued enabled). This enables tenant-based
organization mapping in Grafana. Optionally add an email mapper for user
info, and session-based mappers (Client IP/ID/Host) for logging.

### Group name mapping

Grafana org mapping depends on group names matching `tenantRoleMapping`
patterns. The default patterns are:

- `tenant-{{ .Tenant }}-owners`
- `tenant-{{ .Tenant }}-editors`
- `tenant-{{ .Tenant }}-viewers`

For example, tenant `tenant-a` expects groups like
`tenant-tenant-a-owners`, `tenant-tenant-a-editors`, and
`tenant-tenant-a-viewers`.

## TODO

- [ ] Build manifest YAML files in `test/manifests` via Kustomize. Follow
  example from
  <https://github.com/stakater-ab/finops-operator/tree/feat-setup-e2e-test/config/mto-dependencies-operator>.
- [ ] Use `$(KUSTOMIZE) build test/manifests | $(KUBECTL) apply -f -` in
  Makefile.
- [ ] Migrate HTTP 404 handling to a typed NotFound error in the API
  client, and update all callers to rely on structured error matching
  instead of string inspection.
- [ ] Look over mappings of SSO settings in `grafanaconfig.go`.
  `SsoInlineSpec` contains values that are not used in actual mapping.
