# Tenant Operator Grafana Extension
Tenant Operator Grafana Extension

### Implementation Details

#### allowCrossNamespaceImport 

Datasources are only synchronized if their GrafanaDatasource resource includes spec.allowCrossNamespaceImport: true; this opt-in flag permits cross-namespace synchronization, and any datasource without it will be ignored by the operator.

### E2E tests

To run E2E tests locally, follow these steps.

```
make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
```

```
make deploy IMG="ghcr.io/stakater/mto-extension-grafana:dev" GHCR_USERNAME=<YOUR_USERNAME> GHCR_TOKEN=ghp_xxxxx
```

The token needs valid pull images permission from GHCR for the user.

`make test-e2e`

### Local testing

`make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev`

`make deploy IMG="ghcr.io/stakater/mto-extension-grafana:dev" GHCR_USERNAME=<YOUR_USERNAME> GHCR_TOKEN=ghp_xxxxx`

```
kubectl apply -f test/manifests/grafana-extension.yaml

kubectl apply -f test/manifests/tenant.yaml

kubectl apply -f test/manifests/datasource-loki.yaml

kubectl apply -f test/manifests/dashboard-loki.yaml

```

#### Log in to Grafana

`kubectl port-forward svc/grafana-service -n telemetry 3000:3000`

```
export GRAFANA_PASSWORD=$(kubectl get secret grafana-admin-credentials -n telemetry -o jsonpath='{.data.GF_SECURITY_ADMIN_PASSWORD}' | base64 -D)
```

http://localhost:3000/login

username: admin
password: $GRAFANA_PASSWORD

### Local testing with Dex and Dco and upstream Keycloak

```
make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
```

```
make demo-deploy IMG="ghcr.io/stakater/mto-extension-grafana:dev" GHCR_USERNAME=<YOUR_USERNAME> GHCR_TOKEN=ghp_xxxxx
```

(!) Note, the deployment of mto-extension instance times out, never reaching a ready state.
Confirm with `kubectl get pods -A` that everything is up and running.

port-forward Grafana and Dex:
```
kubectl port-forward -n telemetry svc/grafana-service 3000:3000
kubectl port-forward -n dex svc/dex 5556:5556
```

add dashboard and datasource:
```
kubectl apply -f test/manifests/datasource-loki.yaml
kubectl apply -f test/manifests/dashboard-loki.yaml
```

add tenants:
```
kubectl apply -f test/manifests/tenant-a.yaml
kubectl apply -f test/manifests/tenant-b.yaml
```

the external keycloak used is here:
https://mto-demo-keycloak.apps.xy1462m7s.stakater.cloud/admin/master/console/#/mto/users
ask for credentials.

Issue:
Users are assigned to Main org, even though the mapping done by the operator seems correct, and matching with the token claim from Keycloak.
Possible limitation in Grafana, such as discussed here for example: https://community.grafana.com/t/cannot-map-a-generic-oauth-user-to-an-organization/125852/2


### TODO

- [ ] Build manifest YAML files in test/manifests via kustomize. Follow example from [FinOps Dependencies Manifests](https://github.com/stakater-ab/finops-operator/tree/feat-setup-e2e-test/config/mto-dependencies-operator)
    * Use `$(KUSTOMIZE) build test/manifests | $(KUBECTL) apply -f -` in makefile
- [ ] Migrate HTTP 404 handling to a typed NotFound error in the API client, and update all callers to rely on structured error matching instead of string inspection.
- [ ] Look over mappings of SSO settings in grafanaconfig.go. SsoInlineSpec contains values that are not used in actual mapping.