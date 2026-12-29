# Full-stack e2e suite

This suite proves the promises of the
[`grafana-config-mto-bootstrap` chart](../../charts/grafana-config-mto-bootstrap/README.md)
on a real cluster, through the whole chain:

1. A platform team writes a Multi-Tenant Operator `Tenant` and upstream
   grafana-operator content (data sources, a folder, dashboards).
1. Template Operator v2 renders the chart's Templates for each tenant.
1. `grafana-config-operator` writes the rendered resources to Grafana.
1. People sign in to Grafana through Dex and see their organizations, roles,
   data sources and dashboards.

The suite tests what the chart promises, as a user sees it. It doesn't test
the operator's internals again: the operator has its own real-Grafana suite.

## What the specs prove

| Group | Promise | File |
|---|---|---|
| Install | Both Templates and the parent TemplateInstance are applied; one child TemplateInstance per tenant; every rendered resource is `Ready`; each tenant has an organization from a `GrafanaOrganization` labelled `stakater.com/tenant` | `install_test.go` |
| Sign-in | Each person sees exactly the organizations and roles that their Dex groups give, and browses each tenant's dashboards and data; an exact server-admin match (`cluster-admins` is no server admin); `upper`, `lower`, `\|\|` and role names in any case after a `helm upgrade` | `signin_test.go` |
| Data sources | A copy of each eligible upstream data source in each tenant it names, with the same UID; `mto.grafana/tenant`, `mto.grafana/disabled`, `allowCrossNamespaceImport` and the `X-Scope-OrgID` slot; the tenant's `X-Scope-OrgID` and Loki path; an upstream `valuesFrom` Secret value; the tenant and the reader token win over an upstream's own values in their slots; deleting the upstream removes the copies | `datasource_test.go` |
| Reader tokens | Each tenant's data sources send `Authorization: Bearer` with a token of `grafana-reader-<tenant>` for the gateways' audience only; no two tenants share a subject | `datasource_test.go` |
| Dashboards and folders | A copy in each tenant it names, in its upstream folder or in "Default" (`org-<id>-default`); `dashboards.folderPermissions` replaces each folder's list, also after a `helm upgrade` to a list Grafana never makes by itself; deleting the upstream removes the copies and keeps a folder that holds a hand-made dashboard | `dashboard_test.go` |
| Aggregated views | `Aggregate View — <login>` as Viewer, with a folder per tenant, the view-only dashboards, the mirrored data sources and the union trace data source; each dashboard in a view reads the reader's copy, or the union data source; no view without a tenant | `view_test.go` |
| Template Operator sync | `sync.mode: revert` puts back a hand edit of a rendered resource | `sync_test.go` |
| Tenant lifecycle | A new tenant gets its organization, content and a working sign-in within a measured bound; a deleted tenant's data sources go at once and its organization after the grace; a tenant that comes back before the grace keeps its organization ID and content | `lifecycle_test.go` |
| `helm uninstall` | The Templates and the parent TemplateInstance stay, so no organization or data source goes | `sync_test.go` |

The suite has 46 specs and 1 pending spec. They run in this order. Each one
puts back what it changes. A spec that needs other chart values runs `helm
upgrade` with them, as a user does, and puts the suite's values back when it
ends. [`values-e2e.yaml`](values-e2e.yaml) sets
`aggregatedViews.deletionGracePeriod` to `"0s"`, so a view that a spec gives
someone for a moment goes at the operator's next pass.

## The fixture

[`fixture_test.go`](fixture_test.go) holds the tenants, the people and the
upstream content, each with the access the chart README promises for it. The
expected access is written by hand from the README's rules. The specs never
compute it with templating code, and compare what Grafana shows with it.

To add a person, a tenant, a data source or a dashboard, add one row:

- A `person` has an email, Dex groups, and the organizations and roles Grafana
  must show. The suite writes every person into Dex's configuration.
- An upstream data source or dashboard has a `reach`: every tenant, some
  tenants, or nobody.

The data sources point at an nginx echo backend, not at Loki or Tempo. The echo
answers with the path and the headers that Grafana sent, so a spec reads
the tenant header, the token and the upstream secure value of each copy
through Grafana's data source proxy.

## Run it locally

You need Docker with about 1.5 GB of free memory, `kind`, `kubectl`, `helm`,
`git` and Go 1.27. You also need checkouts of `grafana-config-operator` and
`template-operator-v2` next to this repository, or their paths in
`OPERATOR_REPO` and `TOV2_REPO`.

```sh
make test-e2e
```

The target creates the kind cluster `mto-extension-grafana-e2e`, runs the
suite, and deletes the cluster. The suite builds both operators' images from
the pinned commits, installs `grafana-operator` v5.26.0, Grafana 13.2.7, Dex,
the echo backend, Template Operator v2, `grafana-config-operator`, the chart
with [`values-e2e.yaml`](values-e2e.yaml), and the tenants.

| Variable | Default | What it does |
|---|---|---|
| `E2E_KIND_CLUSTER` | `mto-extension-grafana-e2e` | The kind cluster |
| `E2E_TIMEOUT` | `45m` | Stops the suite, setup included |
| `E2E_KEEP_CLUSTER` | `false` | `true` keeps the cluster after the run |
| `E2E_DIAGNOSTICS_DIR` | `test/e2e/diagnostics` | Logs, resources and Grafana's content of each failed spec, and `report.json` |
| `GINKGO_ARGS` | | Ginkgo flags, such as `-ginkgo.focus=Sign-in` |
| `OPERATOR_REPO`, `TOV2_REPO` | `../grafana-config-operator`, `../template-operator-v2` | The checkouts the images are built from |
| `OPERATOR_REF`, `TOV2_REF` | [`refs.env`](refs.env) | The commits to build |

To debug one spec, keep the cluster and focus on the spec:

```sh
make test-e2e E2E_KEEP_CLUSTER=true GINKGO_ARGS='-ginkgo.focus=Aggregated views'
```

A run on a kept cluster installs everything again. It skips an image build
when an image of that commit is in your local Docker. The people's Dex
password and the OAuth client secret are random values that the suite makes
once per cluster. The suite never prints them.

Grafana is at <http://localhost:34000> and Dex at <http://localhost:36556>.
The ports differ from the operator suite's (33000, 35556) and the kind demo's
(3000, 5556), so the three clusters can run at the same time.

`make test-e2e-unit` runs the suite's own unit tests without a cluster: the
cluster guard, the command runner and the token reader.

### The cluster guard

The suite and the Makefile install into, and delete, only a cluster that
[`kind-config.yaml`](kind-config.yaml) made. Its node carries the label
`mto-extension-grafana.stakater.com/e2e=true`. The suite checks the label
before it writes anything (`ownCluster` in `guard_test.go`), and
`check-cluster.sh` checks it before the Makefile reuses or deletes a cluster.
The suite never uses your current kubeconfig context: it asks kind for the
cluster's kubeconfig.

## Measured times

From a CI run of the first version of the suite, with 41 specs (GitHub's
`ubuntu-latest`, no image cache); all 41 passed:

| Step | Time |
|---|---|
| Both operator image builds and loads | 7m55s |
| The rest of the setup (grafana-operator, the stack, both operators, the chart) | 1m50s |
| The 41 specs | 7m35s |
| The suite, setup included | 17m21s |
| The whole CI job | 24m53s |

| Bound the specs check | Bound | Measured |
|---|---|---|
| A new tenant to a working sign-in | 1m | 13s, 16s, 16s |
| Template Operator puts back a hand edit | 1m | 1s |
| A deleted tenant's data sources go | 1m | 9s |
| A deleted tenant's organization goes, with a grace of 1m | 1m to 1m + 3m | 1m3s |

A local run builds the images only once per commit, so later runs skip the
builds.

## The pinned commits

[`refs.env`](refs.env) pins the commits of `grafana-config-operator` and
`template-operator-v2`. The Makefile includes it, and the CI workflow appends
it to `$GITHUB_ENV`. No other file names a commit. The suite extracts each
commit with `git archive`, so a dirty checkout never leaks into the images.
The images are tagged `e2e-<first 12 characters of the commit>`.

To move a pin, change `refs.env` and run the suite. To try other commits once,
set them on the command line:

```sh
make test-e2e OPERATOR_REF=<commit> TOV2_REF=<commit>
```

## CI

[`.github/workflows/test-e2e.yaml`](../../.github/workflows/test-e2e.yaml) runs
the suite on each pull request that changes `charts/`, `test/e2e/`, the
`Makefile` or the workflow, for every base branch. It checks out both
operators at the pinned commits with the secret `STAKATER_AB_REPOS`, because
both repositories are private in `stakater-ab`. When the repository has no
such secret, the workflow skips the suite and writes a notice: run the suite
locally (see [Run it locally](#run-it-locally)). Run it by hand (workflow_dispatch) with `operator_ref`
and `tov2_ref` to try other commits. Each must be a full 40-character commit
SHA, as in `refs.env`: the workflow passes no other value on. Every action is
pinned to a commit, and Helm to v4.3.3. A failed or cancelled run uploads the
diagnostics as the artifact `e2e-diagnostics`.

## Known operator issues

- `grafana-config-operator` issue #16: the chart's default
  `aggregatedViews.folderPrefix` ends in a space. Grafana trims folder titles,
  so the operator writes the view folders again on every pass. The suite
  doesn't assert that views are written once.
- `grafana-config-operator` issue #19: a data source deleted before the
  operator records it in its status stays in Grafana. The delete specs
  wait until the operator records each copy that they delete. The pending
  spec "removes the data sources of a tenant deleted as soon as they are in
  Grafana" checks the promise itself. Make it an `It` when #19 is fixed.
- `mto-extension-grafana` issue #54: a tenant that comes back gets a new,
  empty organization when Template Operator renders it after the grace. The
  suite brings the tenant back with a grace of 10 minutes.
