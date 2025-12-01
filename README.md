# Tenant Operator Grafana Extension
Tenant Operator Grafana Extension

### Implementation Details

#### allowCrossNamespaceImport 

Datasources are only synchronized if their GrafanaDatasource resource includes spec.allowCrossNamespaceImport: true; this opt-in flag permits cross-namespace synchronization, and any datasource without it will be ignored by the operator.

### E2E tests

To run E2E tests locally, follow these steps.

`make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev`

`make deploy IMG="ghcr.io/stakater/mto-extension-grafana:dev" GHCR_USERNAME=<YOUR_USERNAME> GHCR_TOKEN=ghp_xxxxx`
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
