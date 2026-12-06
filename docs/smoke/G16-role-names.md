# Smoke test: the current extension's role names in tenant role patterns (parity P18)

Run on 2026-12-06 on the kind cluster `gco-dm1` (Kubernetes 1.33.4, Grafana 13.2.7, Template Operator v2, Multi-Tenant Operator with tenants team-x, team-y and team-z, Dex as the identity provider). The cluster runs one operator image with all open operator branches. The chart is this branch merged with the other open chart branches; "chart-before" is the same chart without this change.

The images are screenshots: the terminal output of each step, and the sign-in settings that Grafana holds, opened in a browser as the admin (`/api/v1/sso-settings/generic_oauth`; Grafana hides the client secret). `k` is `kubectl --context kind-gco-dm1` and `h` is `helm --kube-context kind-gco-dm1`.

Not tested here: a sign-in through Dex as a member of a group. That Grafana gives Viewer for an `org_mapping` role that is no organization role comes from the Grafana 13.2.7 source (`pkg/login/social/connectors/org_role_mapper.go`, lines 249-255).

## Result

| # | Check | Result |
|---|---|---|
| 1 | Before this change, the role `grafanaadmin` makes the CRD refuse the `GrafanaSSOSettings` of every tenant | Shown |
| 2 | With this change, `grafanaadmin` is accepted and written as `Viewer`, in the resource and in Grafana | Pass |
| 3 | The upgrade prints a warning for the pattern with `grafanaadmin` | Pass |
| 4 | The lower-case names `admin`, `editor` and `none` are written as `Admin`, `Editor` and `None` | Pass |
| 5 | An unknown role fails `helm upgrade` with the chart's message, and nothing changes | Pass |
| 6 | The start values give the start mapping again | Pass |

## Step 1: Start: the roles are Admin, Editor and Viewer, and Grafana has them

team-x is organization 18. Grafana's `org_mapping` has one `group:organization:role` entry per line here.

![Terminal output of step 1](img/g16/01-terminal.png)

## Step 2: Before this change: the role grafanaadmin stops the sign-in resource of every tenant

`Applied=False`: Template Operator's dry-run fails on the role, for all three tenants in one resource. The resource in the cluster keeps the old entries.

![Terminal output of step 2](img/g16/02-terminal.png)

## Step 3: This change: grafanaadmin is accepted, gives Viewer, and the install warns

The `NOTES` of the upgrade hold the warning. The owners group of team-x now has `Viewer`, in the resource and in Grafana.

![Terminal output of step 3](img/g16/03-terminal.png)

**Grafana UI: the settings Grafana holds; `orgMapping` has `tenant-team-x-owners:18:Viewer`**

![the settings Grafana holds; `orgMapping` has `tenant-team-x-owners:18:Viewer`](img/g16/03-grafana-org-mapping-grafanaadmin.png)

## Step 4: The current extension's lower-case names: admin, editor, none

No warning is printed: no pattern has `grafanaadmin`.

![Terminal output of step 4](img/g16/04-terminal.png)

## Step 5: An unknown role fails the upgrade; the release and the cluster stay as they are

The newest revision of the release is still the upgrade of step 4, and the entries are the entries of step 4.

![Terminal output of step 5](img/g16/05-terminal.png)

## Step 6: Back to the start values

The mapping is the mapping of step 1.

![Terminal output of step 6](img/g16/06-terminal.png)

**Grafana UI: the settings Grafana holds; `orgMapping` has `tenant-team-x-owners:18:Admin` again**

![the settings Grafana holds; `orgMapping` has `tenant-team-x-owners:18:Admin` again](img/g16/06-grafana-org-mapping-restored.png)

## After the test

The release has the start values again: the owner, editor and viewer patterns have the roles `Admin`, `Editor` and `Viewer`, the parent instance is `Reconciled`, and the sign-in resource is Ready.
