# Tenant Operator Grafana Extension
Tenant Operator Grafana Extension

### E2E tests

To run E2E tests locally, follow these steps.

`make docker-build IMG=ghcr.io/stakater-ab/grafana-extension:dev`

`make deploy IMG="ghcr.io/stakater-ab/grafana-extension:dev" GHCR_USERNAME=erik-lindeborg-stakater GHCR_TOKEN=ghp_xxxxx`

`make test-e2e`

