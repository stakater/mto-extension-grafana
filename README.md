<!-- vale off -->
# Tenant Operator Grafana Extension
<!-- vale on -->

This repository provides the `Grafana` extension for the Tenant Operator, plus
local tooling and test manifests for running the controller and validating
multi-tenant behavior.

<!-- vale off -->
## Table of contents

- [Prerequisites](#prerequisites)
- [Build and deploy locally](#build-and-deploy-locally)
- [Log in to Grafana](#log-in-to-grafana)
- [Local testing with Dex, DCO, and upstream Keycloak](#local-testing-with-dex-dco-and-upstream-keycloak)
- [E2E tests with Dex, DCO, and upstream Keycloak](#e2e-tests-with-dex-dco-and-upstream-keycloak)
- [Make deploy details](#make-deploy-details)
- [Keycloak setup](#keycloak-setup)
    - [Why the MTO extension uses Keycloak](#why-the-mto-extension-uses-keycloak)
    - [Expectations and customization](#expectations-and-customization)
    - [External Keycloak console](#external-keycloak-console)
    - [Keycloak requirements](#keycloak-requirements)
    - [Group name mapping](#group-name-mapping)
- [Useful repository locations](#useful-repository-locations)
- [Common make targets](#common-make-targets)
<!-- vale on -->

## Prerequisites

`make` does not install system tools. You need these installed on your machine:

    - `go` (used to bootstrap tools into `./bin`)
    - `docker` (builds images and runs Kind)
    - `kubectl` (applies manifests and inspects the cluster)
    - `make` (runs the repository automation targets)

These are bootstrapped into `./bin` by the `Makefile` when needed:

- `kind` (downloaded via Go and used for the local cluster)
- `kustomize` (downloaded via Go for manifest generation)

Optional but helpful:

- `helm` (for debugging charts under `helm/`)

### GHCR credentials

1. Create a GHCR token with `read:packages` (and `write:packages` if you plan to
   push). This is needed to pull images from GHCR.
1. Export these environment variables (used by `make deploy*` and the
   `make deploy` details section below):

   ```sh
   export GHCR_USERNAME=<YOUR_USERNAME>
   export GHCR_TOKEN=ghp_xxxxx
   ```

## Build and deploy locally

1. Build the controller image locally:

   ```sh
   make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
   ```

   What it does:
     - Builds the controller image locally.
     - Tags it as `ghcr.io/stakater/mto-extension-grafana:dev`.
1. Deploy the core stack to Kind:

   ```sh
   make deploy-core IMG="ghcr.io/stakater/mto-extension-grafana:dev"
   ```

   What it does:
     - Installs custom resource definitions and core dependencies.
     - Creates the GHCR pull secret in the cluster.
     - Loads the local image into Kind.
     - Deploys the controller and a `Grafana` instance.
1. Apply sample manifests:

   ```sh
   kubectl apply -f test/manifests/grafana-extension.yaml
   kubectl apply -f test/manifests/tenant.yaml
   kubectl apply -f test/manifests/datasource-loki.yaml
   kubectl apply -f test/manifests/dashboard-loki.yaml
   ```

<!-- vale off -->
## Log in to Grafana
<!-- vale on -->

```sh
kubectl port-forward svc/grafana-service -n telemetry 3000:3000
```

```sh
export GRAFANA_PASSWORD=$(
  kubectl get secret grafana-admin-credentials -n telemetry \
    -o jsonpath='{.data.GF_SECURITY_ADMIN_PASSWORD}' | base64 -D
)
```

Login URL: `http://localhost:3000/login`  
Username: `admin`  
Password: `$GRAFANA_PASSWORD`

<!-- vale off -->
## Local testing with Dex, DCO, and upstream Keycloak
<!-- vale on -->

Use this section to validate SSO and tenant mapping locally.

1. Deploy the demo stack (installs `Dex`, DCO, and `Grafana`). See
   [Make deploy details](#make-deploy-details).

   ```sh
   make deploy
   ```

1. Ensure `Keycloak` is reachable and configured with the required OIDC client
   and group mappings (see [the setup section](#keycloak-setup)).
1. Port-forward `Grafana` and `Dex`:

   ```sh
   kubectl port-forward -n telemetry svc/grafana-service 3000:3000
   kubectl port-forward -n dex svc/dex 5556:5556
   ```

1. Apply test data:

   ```sh
   kubectl apply -f test/manifests/datasource-loki.yaml
   kubectl apply -f test/manifests/dashboard-loki.yaml
   kubectl apply -f test/manifests/tenant-a.yaml
   kubectl apply -f test/manifests/tenant-b.yaml
   ```

Expected results:

- You can log in to `Grafana` via `Dex` (auth backed by `Keycloak`).
- `Grafana` organizations are auto-created per tenant.
- The sample dashboards and data sources are visible in the correct organizations.

<!-- vale off -->
## E2E tests with Dex, DCO, and upstream Keycloak
<!-- vale on -->

Run the full demo stack plus tests:

1. Build the controller image locally:

   ```sh
   make docker-build IMG=ghcr.io/stakater/mto-extension-grafana:dev
   ```

1. Deploy the full demo stack:

   ```sh
   make deploy IMG="ghcr.io/stakater/mto-extension-grafana:dev"
   ```

   See [Make deploy details](#make-deploy-details) for what this installs.
1. Run the E2E tests:

   ```sh
   make test-e2e
   ```

See [E2E suite coverage](test/e2e/README.md) for what the E2E suite covers and its assumptions.

Notes:

- The GHCR token must have permission to pull images.
- `Keycloak` requirements: see [the setup section](#keycloak-setup).

## Make deploy details

<!-- vale off -->
`make deploy` runs two phases: **deploy-core** then **deploy-demo**.

### Phase 1: deploy-core

This phase ensures a Kind cluster exists, loads the controller image (if built locally), creates a GHCR pull secret in the operator namespace, installs runtime dependencies, then installs the extension and controller:

1. **Cluster** – Creates or updates a Kind cluster via the Stakater `setup-kind-cluster.sh` script (driven by `make cluster`).
1. **Load image** – If the image given by `IMG` exists locally, it is loaded into Kind; otherwise the cluster will pull from the registry.
1. **Pull secret** – Creates a `saap-dockerconfigjson` secret in the operator namespace so the cluster can pull from GHCR.
1. **Dependencies** – Installs, in order:
   - Tenant CRD (`hack/e2e/tenant-crd.yaml`)
   - Prometheus Operator (bundle YAML)
   - cert-manager (bundle YAML)
   - Grafana Operator (Helm, from Grafana’s Helm repo)
   - A `Grafana` instance in the `telemetry` namespace (from `test/manifests/grafana.yaml`)
1. **Extension CRDs** – Applies the Grafana Extension CRDs from `config/crd` and waits for them to be established.
1. **Controller** – Builds manifests from `config/default` with the selected `IMG` and namespace, applies them, and waits for the controller deployment to roll out.

### Phase 2: deploy-demo

This phase adds SSO and the demo Grafana instance used by E2E tests:

1. **DCO pull secret** – Creates a GHCR pull secret in the `dex` namespace for Dex Config Operator (DCO).
1. **Dex** – Installs Dex via Helm (`helm/dex/values.yaml`) into the `dex` namespace.
1. **DCO** – Installs Dex Config Operator from `ghcr.io/stakater/charts/dex-config-operator` into the `dex` namespace.
1. **Demo manifests** – Applies Dex–Keycloak connector, Dex–Grafana client, Dex config, and the mto-extension-grafana demo instance (`test/manifests/grafana-ext-inline-demo.yaml`).
1. **Wait** – Waits for the `mto-extension-grafana` Grafana instance to become Ready and for the Grafana deployment in `telemetry` to be available.

Together, these steps give you the Grafana Extension controller, a Kind cluster with Prometheus Operator, cert-manager, Grafana Operator, a Grafana instance, Dex, DCO, and the demo Grafana instance used by the E2E suite.
<!-- vale on -->

<!-- vale off -->
## Keycloak setup

### Why the MTO extension uses Keycloak

The extension creates Grafana organizations per tenant and assigns users to those orgs based on **group membership in the identity provider**. It does not perform authentication itself: Grafana is wired to Dex for OIDC, and Dex is wired to an upstream IdP. That IdP must issue tokens that include a `groups` claim so the extension’s `tenantRoleMapping` can map users into the correct tenant orgs (e.g. `tenant-tenant-a-owners`, `tenant-tenant-a-editors`).

In this repository’s demo and E2E setup, **Keycloak** is that upstream IdP. The extension “uses” Keycloak only indirectly: Keycloak holds users and groups, Dex reads them via OIDC and passes a `groups` claim to Grafana, and the extension’s reconciliation logic (and Grafana’s org/role handling) relies on those groups to place users in the right tenant orgs. Keycloak is used because it supports realms, confidential OIDC clients, and group mappers out of the box, so the full flow—IdP → Dex → Grafana → extension-driven org/role mapping—can be validated locally and in E2E. 
<!-- vale on -->

### Expectations and customization

`Dex` uses `Keycloak` as the upstream OIDC provider. `Grafana` talks to `Dex`, and `Dex`
talks to `Keycloak`. `Keycloak` is expected to provide:

- A realm with an OIDC confidential client for `Dex`.
- Valid redirect URLs (for local port-forward, this includes
  `http://localhost:5556/callback`).
- Users with email + group membership so `Grafana` organization mapping can work.

If you use a different `Keycloak` instance or realm, update:

- The connector secret in `test/dex/dex-keycloak-connector.yaml` (base64
  `config` contains `issuer`, `clientID`, `clientSecret`, `redirectURIs`,
  `logoutURL`, and `scopes`).
- Any references to the external `Keycloak` console URL below.
- Group/role mapping in `Keycloak` to ensure the `groups` claim is present in the
  ID token (see requirements below).

<!-- vale off -->
### External Keycloak console
<!-- vale on -->

`https://mto-demo-keycloak.apps.xy1462m7s.stakater.cloud/admin/master/console/#/mto/users`

Ask for credentials.

<!-- vale off -->
### Keycloak requirements
<!-- vale on -->

Besides the basic OIDC confidential client setup (client ID, secret, redirect
URLs, and standard scopes like roles/groups/profile/email), the critical
requirement is adding a Group Membership protocol mapper named "Group" that
maps user groups to the "groups" claim in JWT tokens (with full path disabled
and multi-valued enabled). This enables tenant-based organization mapping in
`Grafana`. Optionally add an email mapper for user info, and session-based mappers
(Client IP/ID/Host) for logging.

### Group name mapping

`Grafana` organization mapping depends on group names matching `tenantRoleMapping`
patterns. The default patterns are:

- `tenant-{{ .Tenant }}-owners`
- `tenant-{{ .Tenant }}-editors`
- `tenant-{{ .Tenant }}-viewers`

For example, tenant `tenant-a` expects groups like `tenant-tenant-a-owners`,
`tenant-tenant-a-editors`, and `tenant-tenant-a-viewers`.

## Useful repository locations

- `cmd/`: controller entrypoint
- `internal/controller/`: reconciliation logic
- `internal/client/`: `Grafana` API client
- `config/`: custom resource definitions, RBAC, and `Kustomize` setup
- `test/`: E2E scaffolding, manifests, and fixtures

## Common make targets

- `make docker-build`: builds the controller image locally
- `make deploy-core`: deploys minimal stack to Kind (core dependencies + controller)
- `make deploy`: deploys full demo stack (see
  [Make deploy details](#make-deploy-details))
- `make test-e2e`: runs the end-to-end tests
