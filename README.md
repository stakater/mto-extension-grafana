# Tenant Operator Grafana Extension
Tenant Operator Grafana Extension

### Implementation Details

#### allowCrossNamespaceImport 

Datasources are only synchronized if their GrafanaDatasource resource includes spec.allowCrossNamespaceImport: true; this opt-in flag permits cross-namespace synchronization, and any datasource without it will be ignored by the operator.

### E2E tests

To run E2E tests locally, follow these steps.

`make docker-build IMG=ghcr.io/stakater-ab/mto-extension-grafana:dev`

`make deploy IMG="ghcr.io/stakater-ab/mto-extension-grafana:dev" GHCR_USERNAME=erik-lindeborg-stakater GHCR_TOKEN=ghp_xxxxx`

`make test-e2e`

