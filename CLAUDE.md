# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

This is the **Tenant Operator Grafana Extension** - a Kubernetes operator that manages multi-tenant Grafana instances. It creates Grafana organizations per tenant and provisions datasources/dashboards across tenant organizations using Grafana Operator v5 CRDs.

## Build and Test Commands

```bash
# Build
make build                    # Build manager binary
make docker-build IMG=<tag>   # Build container image (uses local.Dockerfile)

# Test
make test                     # Run unit tests with envtest
make test VERBOSE=1           # Verbose Ginkgo output
make test LABEL="unit"        # Filter by Ginkgo label
make test-e2e                 # Run E2E tests (requires deployed stack)

# Lint
make lint                     # Run golangci-lint
make lint-fix                 # Auto-fix lint issues

# Code generation
make generate                 # Generate DeepCopy methods
make manifests                # Generate CRDs, RBAC, webhooks
```

## Local Development

```bash
# Deploy minimal stack to Kind
make deploy-core IMG="ghcr.io/stakater/mto-extension-grafana:dev"

# Deploy full stack with Dex SSO
make deploy IMG="ghcr.io/stakater/mto-extension-grafana:dev"

# Run controller locally (against cluster in kubeconfig)
make run
```

Requires `GHCR_USERNAME` and `GHCR_TOKEN` environment variables for image pulls.

## Architecture

### Reconciliation Pipeline

The controller uses a staged reconciliation pattern. Each stage has a dedicated reconciler:

1. **OperatorConfig** (`operatorconfig.go`) - Validates extension CR, resolves SSO configuration
2. **GrafanaConfig** (`grafanaconfig.go`) - Configures Grafana instance SSO settings via API
3. **Organisations** (`organisations.go`) - Creates/deletes Grafana orgs for each Tenant CR
4. **SyncDatasources** (`datasources.go`) - Provisions GrafanaDatasource CRs to tenant orgs
5. **SyncDashboards** (`dashboards.go`) - Provisions GrafanaDashboard CRs to tenant orgs
6. **Complete** (`complete.go`) - Final status computation

Stages are defined in `internal/controller/grafana_controller.go:GetInstallationStages()`.

### Key Components

| Path | Purpose |
|------|---------|
| `api/v1alpha1/` | CRD types (`Grafana` extension spec/status) |
| `internal/controller/` | Main reconciler, watches Tenant/Datasource/Dashboard CRs |
| `internal/controller/reconcilers/grafana/` | Stage-specific reconcilers |
| `internal/client/` | Grafana HTTP API client |
| `internal/utils/` | Status helpers, role mapping templates |

### Custom Resource

The extension is configured via `Grafana` CR (`telemetry.tenantoperator.stakater.com/v1alpha1`):

- `spec.server` - Reference to Grafana instance (name/namespace)
- `spec.sso` - SSO mode (inline, secret, disabled) and OIDC config
- `spec.tenantRoleMapping` - Maps Tenant roles to Grafana org roles via patterns
- `spec.scaffolding` - Controls how datasources/dashboards are provisioned

### Tenant Integration

The controller watches `Tenant` CRs (`tenantoperator.stakater.com/v1beta3`) and creates corresponding Grafana organizations. Datasources and dashboards with matching annotations are provisioned to tenant orgs.

Scaffolding annotations on GrafanaDatasource/GrafanaDashboard:
- `mto.grafana/disabled: "true"` - Skip provisioning
- `mto.grafana/tenant: "tenant-a,tenant-b"` - Provision only to listed tenants

## Testing

Tests use Ginkgo/Gomega with controller-runtime's envtest for unit tests. E2E tests run against a deployed Kind cluster with the full stack.

Test fixtures are in `test/manifests/` and `test/http/` (mock API responses).
