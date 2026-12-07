# Tenant Operator Grafana Extension

This repository holds the Helm chart that gives each Multi-Tenant Operator
`Tenant` its own Grafana organization. The chart only renders resources.
[`grafana-config-operator`](https://github.com/stakater-ab/grafana-config-operator)
turns them into Grafana objects, and
[template-operator-v2](https://github.com/stakater-ab/template-operator-v2)
renders them for each tenant.

| Path | Contents |
|---|---|
| [`charts/grafana-config-mto-bootstrap`](charts/grafana-config-mto-bootstrap/README.md) | The chart. Its README gives the requirements, the values and the install steps. |
| [`hack/grafana-config-demo`](hack/grafana-config-demo/README.md) | Scripts that move a cluster from the old extension to the chart and back, a rehearsal on `kind`, and the chart render tests. |
| [`docs/smoke`](docs/smoke) | Records of smoke tests on a live cluster. |

## Test the chart

The test renders the chart's templates the way Template Operator v2 does. It
needs Go and `helm`.

```bash
make test-chart
```

## The old extension

The Go operator that this repository held before is removed. Its last commit on
`main` is `895c156`, and the tags `v0.0.1` to `v0.0.4` mark its releases. To fix
the old extension, make a branch from that commit.
