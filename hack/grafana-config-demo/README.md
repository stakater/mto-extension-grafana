# Switch a cluster to `grafana-config-operator`, and back

Three scripts move a cluster that runs the current extension to
`grafana-config-operator` and the `grafana-config-mto-bootstrap` chart, and back
again. They follow the design's migration order (design §6, D12): stop the
current extension, rename its data sources that clash on name, install the
new parts. The rollback runs the reverse order.

| Script | Changes | What it does |
|---|---|---|
| `preflight.sh` | nothing | Checks versions, CRDs, Template Operator (PR #91), Grafana access and storage, and that the `Grafana` resource sets `spec.client.headers` `X-Grafana-Org-Id: "1"` (issue #52). It lists the data sources to rename, sends a server-side dry run of a new `Tenant`, and prints chart values made from the current extension's settings. It exits with 1 when it finds a blocker |
| `switch-over.sh` | cluster, Grafana | Stops the current extension. Renames each clashing data source to `<name> (old)` and records the rename in ConfigMap `grafana-config-demo-renames`. Installs the operator, installs the chart, and waits until every resource is `Ready` |
| `rollback.sh` | cluster, Grafana | Deletes the parent `TemplateInstance` and waits until the new data sources are gone. Uninstalls the chart and scales the operator to 0. Names the recorded data sources back, then starts the current extension |

Each script requires `--context` and never uses the current Kubernetes context.
Each script also has `--dry-run`. The scripts never print a credential: they
send the Grafana admin password to `curl` on standard input. Each step is
idempotent, so after a failure you run the same script again. The scripts
need `kubectl`, `jq`, `curl`, `helm` and `yq`, and work with the bash 3.2
that macOS ships.

## Before demo day

1. **The operator image and install manifest.** In `grafana-config-operator`:

   ```sh
   make docker-build docker-push IMG=<registry>/grafana-config-operator:<tag>
   make build-installer IMG=<registry>/grafana-config-operator:<tag>   # writes dist/install.yaml
   ```

1. **Template Operator v2 at `main` (a07748b) or later.** Release v0.0.8
   puts its own finalizer on every rendered object (Q13), and `preflight.sh`
   reports that as a blocker. Build `main`, then deploy `config/crd`,
   `config/rbac` and `config/manager` with an image override for
   `ghcr.io/stakater/template-operator-v2`.
1. **The values file.** `preflight.sh` prints a suggestion that it makes from
   the current extension's resource. Check:
   - `templateOperator` (the ServiceAccount that preflight finds);
   - the role patterns;
   - `sso.settings`, including `scopes`.

   Then create the client secret in the Grafana's namespace. Do not put the
   secret in a file:

   ```sh
   kubectl -n <ns> create secret generic grafana-oauth --from-file=client-secret=/dev/stdin
   ```

1. **Run the preflight** and fix every `FAIL`:

   ```sh
   ./preflight.sh --context <ctx> --namespace <grafana-ns> --values values.yaml
   ```

## On demo day

```sh
./switch-over.sh --context <ctx> --namespace <grafana-ns> \
  --operator-manifest dist/install.yaml --values values.yaml --dry-run
./switch-over.sh --context <ctx> --namespace <grafana-ns> \
  --operator-manifest dist/install.yaml --values values.yaml
```

Then show the demo:

1. Sign in: each tenant member lands in the tenant's organization.
1. Show the data source and the dashboard in each organization.
1. Add a third `Tenant`. Its organization, data source and dashboard appear
   in a few seconds, and the next sign-in lands in its organization too.

To go back to the current extension:

```sh
./rollback.sh --context <ctx> --namespace <grafana-ns>
```

The script ends when the current extension's Deployment is available. The
current extension needs about one more minute to write its mapping, data
sources and dashboards again.

## If a step fails

| Symptom | Cause and action |
|---|---|
| A `GrafanaOrgDatasource` reports `Conflict` | A data source that `switch-over.sh` did not rename has the name, for example a hand-made one. Rename it in Grafana, or run step 2 again |
| `rollback.sh` stops with "still has data source(s) … named" | A new data source still exists. The current extension would delete it (P28). Check that the operator runs and that its finalizer can reach Grafana, then run `rollback.sh` again |
| `rollback.sh` times out in step 1 | The operator is not available, or Template Operator cannot delete what it rendered. See `kubectl -n <ns> get templateinstances.templates.v2.stakater.com,grafanaorgdatasources` |
| A sign-in fails with "Missing required scope openid" in the IdP log | Grafana still has its built-in `scopes: user:email`. Put `scopes` under `sso.settings`, which is enforced, not under `defaultSettings`. The chart's default already does this. The current extension has the same defect on a fresh Grafana |

## What stays as it is

- **Organizations keep their IDs** in both directions. An organization made
  during the demo, for a third tenant, stays after the rollback, and the
  current extension adopts it.
- **The renamed data sources keep their UIDs and secure values,** so
  dashboards that were made by hand and use the suffixed UIDs keep working.
- **The current extension's empty "Default" folders stay.** The chart puts
  its dashboards in Grafana's General folder.
- **Aggregated views stay.** Their organizations stay, but no mapping points
  to them while the chart runs.

## Rehearsal on kind (2026-11-27)

The rehearsal used kind 1.33, `grafana-operator` v5.26.0, Grafana 13.2.7,
Template Operator `main` (a07748b), and the current extension at `main`
(00550d3). The current extension started with two tenants.

| Step | Result |
|---|---|
| `preflight.sh` | 0 blockers; 2 data sources to rename; a third `Tenant` passes admission |
| `switch-over.sh` | 28 s. Organizations kept IDs 2 and 3. `loki` was created next to `Loki (old)`, and the dashboard points at `loki`. A sign-in lands as Editor in both organizations |
| A third tenant | Its organization, data source and dashboard came in 4 s, and the next sign-in landed in all three organizations |
| `rollback.sh` | 17 s. After 47 s more, the current extension had named the data sources back and moved the dashboards back to "Default", with suffixed references. It adopted the third tenant's organization and wrote its own mapping. A sign-in still lands in all three organizations |
| `switch-over.sh` again | 32 s, 3 renames, the same result. A run after that changes nothing (2 s) |
