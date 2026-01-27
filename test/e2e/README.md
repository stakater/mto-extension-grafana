# E2E Tests

This suite validates the `Grafana` extension operator’s end-to-end
behavior against a running `Grafana` instance.

## Covered Tests

- **Tenant → `Grafana` org lifecycle**
  - Creates a Tenant CR and verifies the corresponding `Grafana` organization is created.
  - Deletes the Tenant CR and verifies the `Grafana` organization is removed.

- **Data source reconciliation**
  - Applies a `GrafanaDatasource` CR and verifies an org-scoped data source
    is created in the tenant org.

- **Dashboard reconciliation**
  - Applies a `GrafanaDashboard` CR and verifies an org-scoped dashboard
    exists in the tenant org.
  - Ensures dashboards are created in a folder (not root) and folder
    permissions are applied.

- **Scaffolding annotation filtering**
  - Verifies default provisioning to all tenants.
  - Ensures `mto.grafana/disabled` prevents provisioning to any tenant.
  - Ensures `mto.grafana/tenant` allow lists provisioning to specific tenants.

- **Org role mapping + `Dex` SSO settings**
  - Applies an inline SSO `Grafana` Extension manifest and a Tenant.
  - Verifies `orgMapping` and `roleAttributePath` are generated based on
    tenant roles.
  - Validates `Dex` SSO endpoints (`authUrl`, `tokenUrl`, `apiUrl`) in
    `Grafana` SSO settings.
  - Runs a login flow against `Dex` local users to verify org assignment
    behavior for matching and non-matching group names.

## Notes

- The SSO settings checks are skipped if Grafana’s `/api/v1/sso-settings`
  endpoint is unavailable (e.g., OSS builds without the endpoint).
- The inline SSO E2E manifest is
  `test/manifests/grafana-extension-inline-e2e.yaml`.
- Scaffolding fixtures are in `test/manifests/` with `*-disabled.yaml` and
  `*-tenant-a.yaml` suffixes.
- Login-based checks create temporary `Dex` `LocalUser` resources from
  `test/dex/tenant-a-owners-user.yaml` and `test/dex/tenant-a-admins-user.yaml`.
