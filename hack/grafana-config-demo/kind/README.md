# The demo on kind

One command builds the whole demo on a kind cluster. You can open it in a
browser on your laptop:

- Grafana at <http://localhost:3000>, with sign-in through Dex;
- Loki and Tempo, with a generator that writes logs and traces for `team-a`,
  `team-b` and `team-c`;
- `grafana-operator`, Template Operator v2 (`main`), `grafana-config-operator`,
  and the `grafana-config-mto-bootstrap` chart;
- two `Tenant`s, `team-a` and `team-b`;
- aggregated views: everyone with a tenant also gets an organization
  `Aggregate View — <login>` that shows all their tenants, with a Tempo data
  source that searches them all at once.

Only the `Tenant`s and the platform team's upstream content are written by
hand. Template Operator renders everything else from the `Tenant`s, and
`grafana-config-operator` writes it to Grafana. The upstream content, and
what each tenant organization gets from it:

| Upstream resource | Goes to | Why |
|---|---|---|
| Data source `Loki` (uid `loki`) | every tenant | the URL path carries the tenant |
| Data source `Tempo` (uid `tempo`) | every tenant | the `X-Scope-OrgID` header carries the tenant |
| Dashboard "Shop logs" | every tenant | no annotation |
| Dashboard "Traces" | every tenant | no annotation |
| Dashboard "Payments" | `team-a` only | `mto.grafana/tenant: team-a` |
| Dashboard "Shipping" | `team-b` only | `mto.grafana/tenant: team-b` |

| User | Groups in Dex | Lands in |
|---|---|---|
| `eli@demo.local` | `tenant-team-a-editors`, `tenant-team-b-viewers` | `team-a`, Editor, and `team-b`, Viewer; her view shows both |
| `bob@demo.local` | `tenant-team-b-owners` | `team-b`, Admin |
| `carol@demo.local` | `tenant-team-c-viewers` | `team-c`, Viewer, once `Tenant team-c` exists |
| `olga@demo.local` | `cluster-admin` | Grafana server admin |

The password of every user is `demo`, or `$DEMO_PASSWORD` when you set it
before `up.sh`.

## Start, check, stop

You need Docker, `kind`, `kubectl`, `helm`, `jq`, `yq`, `git` and `openssl`,
and about 4 GB of free disk. You also need checkouts of
`grafana-config-operator` and `template-operator-v2` next to this repository,
or you give their paths:

```sh
./up.sh --operator-repo ../../../../grafana-config-operator \
        --tov2-repo ../../../../template-operator-v2
./check.sh     # signs in as each user; checks organizations, roles, logs, traces, dashboards
./scenarios.sh # aggregated views: isolation, Viewer limits, ClickOps, hand-made content, churn
./scenarios.sh --disruptive   # also membership changes, restarts, deleting the view resource
./down.sh      # deletes the cluster
```

Each scenario puts back what it changed. The disruptive ones restart the
operator and Grafana, so don't run them during a demo.

The operator checks Grafana every 30 seconds, as the current extension does,
so changes made in Grafana's UI are put back within about 30 seconds. The first run builds both
images and takes a few minutes. `up.sh` is safe to
run again, and it does not change your current Kubernetes context. Use
`kubectl --context kind-grafana-demo` for the commands below.

## The demo script

Use one private browser window per user: Grafana keeps one session per
browser.

1. **What the platform team writes.** Show the two `Tenant`s and what was
   rendered from them:

   ```sh
   kubectl --context kind-grafana-demo get tenants
   kubectl --context kind-grafana-demo -n observability get \
     grafanaorganizations,grafanaorgdatasources,grafanaorgfolders,grafanaorgdashboards,grafanassosettings,grafanaaggregatedviews
   ```

1. **`eli` signs in**: Grafana goes straight to Dex (`autoLogin`, as today;
   the admin form is at `/login?disableAutoLogin=true`). She is in two tenants. In
   `team-a` she is Editor; open Dashboards → "Shop logs": only `tenant=team-a`
   lines ("payment accepted"). Switch organization (top left) to `team-b`:
   she is Viewer there, and the same dashboard shows only `tenant=team-b`
   lines ("parcel shipped"). It is the same dashboard and the same data source
   UID, but each organization's copy reads its own tenant. "Traces" does the
   same with Tempo: `payments` traces in `team-a`, `shipping` in `team-b`.
   `team-a` also has "Payments", and `team-b` has "Shipping": each was
   limited to one tenant with an annotation.
1. **`bob` signs in** from a second window: only `team-b`, as Admin. He sees
   "Shipping" but not "Payments", and has no way into `team-a`.
1. **Tenants keep what they make.** As `eli` in `team-a`, make a dashboard by
   hand (New → Dashboard → Save). It stays: the operator changes only the
   dashboards and data sources it owns.
1. **Managed content comes back.** As `eli` in `team-a`, delete "Shop logs".
   It is back within about 30 seconds. As `bob` in `team-b`, delete a data
   source (Connections → Data sources; only Admins see this menu): it is back
   within about 30 seconds too. If `bob` changes the Tempo data source's
   header value to `team-a`, he sees `team-a`'s traces until the operator's
   next pass: it notices the changed version and writes the right value back
   within about 30 seconds.
1. **`eli`'s aggregated view.** After about 10 seconds, `eli` is also in
   `Aggregate View — eli@demo.local`, as Viewer, and it becomes her current
   organization (reload the page). It has a folder `[team-a]` and a folder
   `[team-b]`, each with that tenant's dashboards, reading that tenant's
   copies of Loki and Tempo. In Explore, "Tempo (all tenants)" finds
   `payments` and `shipping` traces in one search. `bob`'s view shows only
   `team-b`, and has no union data source.

   A sign-in sets a person's organizations to what the sign-in mapping
   names, and a per-person view can't be named there. So each sign-in
   removes the view membership, and the operator adds it back at its next
   check, within about 10 seconds, as the current extension does.
1. **`olga` signs in:** Administration → Organizations lists `team-a` and
   `team-b`. She is server admin through the `cluster-admin` group.
1. **A new tenant.** Add `team-c`:

   ```sh
   kubectl --context kind-grafana-demo apply -f - <<'EOF'
   apiVersion: tenantoperator.stakater.com/v1beta3
   kind: Tenant
   metadata: {name: team-c}
   spec: {quota: small}
   EOF
   ```

   Its organization, data source and dashboard are there within seconds.
   `carol` signs in and lands in `team-c` as Viewer, with "invoice created"
   lines.
1. **Who gets a data source.** Limit the Loki data source to `team-a`:

   ```sh
   kubectl --context kind-grafana-demo -n observability annotate \
     grafanadatasource loki mto.grafana/tenant=team-a
   ```

   The copies in `team-b` and `team-c` go, and `team-a` keeps its copy.
   Remove the annotation (`mto.grafana/tenant-`), and the copies come back.
1. **Access comes from groups.** `eli` is in `team-b` only because the
   identity provider gives her the group `tenant-team-b-viewers`. Take it
   away, as the identity provider's admin would:

   ```sh
   ./groups.sh eli@demo.local tenant-team-a-editors
   ```

   `eli` signs out and in again: `team-b` is gone, and `team-a` stays.
   Nothing changed in Grafana or Kubernetes: the mapping has an entry for
   every tenant and role, and Grafana takes a person's organizations from
   their groups at each sign-in. A membership added by hand in Grafana's UI
   goes at the next sign-in. Give the group back with
   `./groups.sh eli@demo.local tenant-team-a-editors,tenant-team-b-viewers`.

## If something goes wrong

| Symptom | Action |
|---|---|
| `up.sh`: port 3000 or 5556 is in use | Stop what listens there; the cluster maps both ports to `127.0.0.1` |
| The sign-in shows "Login failed" | Run `./check.sh`. Check the Dex log: `kubectl --context kind-grafana-demo -n observability logs deploy/dex` |
| The dashboard shows no lines | Check that the log generator runs: `kubectl --context kind-grafana-demo -n observability logs deploy/log-generator` |
| The aggregated view comes back slowly, or checks time out | The Mac slept, and Docker stopped with it. Keep it awake during the demo: `caffeinate -d` in a spare terminal |
| Anything else | `./down.sh && ./up.sh` gives a clean demo in a few minutes |

## Not in the demo

These are left out of the demo:

- deleting a tenant's organization (a deleted `Tenant`'s organization stays);
- folders (dashboards land in the General folder);
- shared, view-only and hand-made dashboards in aggregated views, and
  removing views of people who left (their mirrors are removed; the
  organization stays);
- per-tenant reader tokens.

To switch a cluster that runs the current extension, see
[`../README.md`](../README.md).
