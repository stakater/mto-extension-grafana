# Smoke test: `grafana-operator` keeps the upstream content in the main organization (issue #52)

Run on 2026-12-11 on the kind demo cluster `grafana-demo`: Kubernetes 1.33.4, Grafana 13.2.7, `grafana-operator` v5.26.0, Template Operator v2, and `grafana-config-operator` with the tenants team-a (organization 2) and team-b (organization 3).

"Without the header" is the `Grafana` resource of `main`. "With the header" is the same resource with `spec.client.headers: {X-Grafana-Org-Id: "1"}`, as this change sets it in `hack/grafana-config-demo/kind/manifests/grafana.yaml`.

In each test, the admin user first switches to a tenant organization, as the organization switcher in the UI does (`POST /api/user/using/<id>`). Then `grafana-operator` syncs the upstream objects.

## Result

| # | Check | Without the header | With the header |
|---|---|---|---|
| 1 | team-b gets no upstream dashboard or folder | Fail: Payments, Platform overview and the folder observability | Pass |
| 2 | team-b's data source Loki keeps the team-b URL | Fail: for about 3 s it reads `/api/logs/v1/application/` | Pass |
| 3 | team-b's Shipping dashboard keeps its `mto-grafana-managed` tag | Fail: overwritten | Pass |
| 4 | `./scenarios.sh pin` | Fail: finds `payments` and its folder in team-b, then removes them | Pass |
| 5 | The admin user in each of organizations 2, 3, 4 and 5, and a restart of `grafana-operator` (a full sync) after a change of Payments and Loki: only organization 1 changes | Not run | Pass, each organization |
| 6 | A library panel, an alert rule and a contact point go to organization 1 only, and their deletion removes them from it | Not run | Pass |
| 7 | `./check.sh` | Not run | Pass, 0 problems |
| 8 | `preflight.sh` | 1 blocker: the header | 0 blockers |

## Without the header: team-b holds upstream content

The admin user is in team-b. `grafana-operator` writes Payments, Platform overview and their folder observability into team-b. The Shipping dashboard of team-b lost its `mto-grafana-managed` tag.

![team-b without the header: Payments, Platform overview and the folder observability](img/issue52/before-list.png)

A team-b member can open the upstream Payments dashboard.

![team-b without the header: the upstream Payments dashboard opens](img/issue52/before-payments.png)

## With the header: team-b holds only what is meant for it

The admin user is in team-b, and `grafana-operator` syncs again. Every write goes to the main organization. team-b has only the dashboards meant for it.

![team-b with the header: Shipping, Shop logs and Traces only](img/issue52/after-list.png)

The same Payments link gives "Dashboard not found" in team-b.

![team-b with the header: Payments is not found](img/issue52/after-payments.png)

## A copy that was overwritten stays overwritten

The header stops new writes. It doesn't repair what a sync without it overwrote. Traces in the screenshot above is still the upstream version from the first step: it has no `mto-grafana-managed` tag, so `./check.sh` reported it as missing for `eli@demo.local` and `bob@demo.local`. `grafana-config-operator` puts back an overwritten data source, but it pushes a dashboard again only when the dashboard changes or is missing. After a delete of Traces in team-b, `grafana-config-operator` pushed the tenant's copy again in 18 s, and `./check.sh` passed. The chart README describes this cleanup.

## Not covered

- The other upstream kinds: mute timings, notification policies and templates, silences and service accounts. They use the same HTTP client as the kinds of test 6.
- An OpenShift cluster: the fix is the same `Grafana` resource field.
