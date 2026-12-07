# Smoke test: one reader token per tenant, from the chart (G.12)

Run on 2026-12-06 on the kind cluster `gco-dm1` (Kubernetes 1.33.4, Grafana
13.2.7, Template Operator v2, Multi-Tenant Operator with tenants team-x,
team-y and team-z). The chart is this branch's. The operator is the build of
grafana-config-operator PR #11.

Each block is the command and its output, as the terminal printed it. `k` is
`kubectl --context kind-gco-dm1` and `h` is `helm --kube-context kind-gco-dm1`.
Long lines are cut with `...`. No token is in this document.

## Result

| # | Check | Result |
|---|---|---|
| 1 | With `readerTokens` on, each tenant gets its own ServiceAccount with the consent annotation and no mounted token | Pass (3 tenants, 3 readers) |
| 2 | Each tenant's data sources take their token from that tenant's reader only | Pass (5 data sources) |
| 3 | The data sources stay `Reconciled`, and the status shows when the token expires | Pass |
| 4 | Grafana holds the `Authorization` header name and a secure value for it, in each organization | Pass |
| 5 | No token is in a resource, an event or the operator's log; no token Secret exists | Pass |
| 6 | With `readerTokens` off again, the readers are deleted, the data sources name no token, and every TemplateInstance is `Reconciled` | Pass |

That the token Grafana sends is the ServiceAccount's, that the API server
accepts it for the gateway audience only, and that it is replaced before it
expires, is shown in the operator's smoke test (grafana-config-operator,
`docs/smoke/G12-reader-tokens.md`).

## Step 0: before

```console
$ h list -n observability
NAME              	NAMESPACE    	REVISION	UPDATED                             	STATUS  	CHART                             	APP VERSION
grafana-config-mto	observability	10      	2026-12-04 14:10:34.195364 +0100 CET	deployed	grafana-config-mto-bootstrap-0.1.0	0.1.0      
[exit 0]
$ k -n observability get serviceaccount
NAME         SECRETS   AGE
default      0         9d
grafana-sa   0         9d
[exit 0]
$ k -n observability get grafanaorgdatasource -o custom-columns=NAME:.metadata.name,ORG:.spec.orgRef.name,READY:.status.conditions[?(@.type=="Ready")].status,REASON:.status.conditions[?(@.type=="Ready")].reason,TOKEN_OF:.spec.v...
NAME                  ORG      READY   REASON       TOKEN_OF   TOKEN_EXPIRES
loki-team-x-3da388    team-x   True    Reconciled   <none>     <none>
loki-team-y-352a4f    team-y   True    Reconciled   <none>     <none>
loki-team-z-d75531    team-z   True    Reconciled   <none>     <none>
tempo-team-x-ea4f3b   team-x   True    Reconciled   <none>     <none>
tempo-team-y-d1c6fb   team-y   True    Reconciled   <none>     <none>
[exit 0]
```

## Step 1: the operator of PR #11, with the audience allowed

```console
$ k -n grafana-config-operator-system get deploy grafana-config-operator-controller-manager -o jsonpath={.spec.template.spec.containers[0].image}{"\n"}{.spec.template.spec.containers[0].args}{"\n"}
docker.io/library/grafana-config-operator:g12
["--metrics-bind-address=:8443","--leader-elect","--health-probe-bind-address=:8081","--enable-aggregated-views","--min-purge-grace=15s","--allowed-token-audiences=mto-gateways"]
[exit 0]
# The two rules PR #11 adds to the operator's role; this cluster's operator was installed from the chart of PR #9.
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: smoke-token-rbac}
rules:
  - {apiGroups: [""], resources: [serviceaccounts], verbs: [get]}
  - {apiGroups: [""], resources: [serviceaccounts/token], verbs: [create]}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata: {name: smoke-token-rbac}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: smoke-token-rbac}
subjects: [{kind: ServiceAccount, name: grafana-config-operator, namespace: grafana-config-operator-system}]
clusterrole.rbac.authorization.k8s.io/smoke-token-rbac created
clusterrolebinding.rbac.authorization.k8s.io/smoke-token-rbac created
```

## Step 2: turn reader tokens on in the chart

```console
$ h upgrade grafana-config-mto charts/grafana-config-mto-bootstrap -n observability --reset-then-reuse-values --wait --timeout 300s --set datasources.readerTokens.enabled=true --set datasources.readerTokens.audience=mto-gateway...
Release "grafana-config-mto" has been upgraded. Happy Helming!
NAME: grafana-config-mto
LAST DEPLOYED: Sun Dec  6 10:01:36 2026
NAMESPACE: observability
STATUS: deployed
REVISION: 11
TEST SUITE: None
[exit 0]
after 10 s: 5 data sources hold a token
```

## Step 3: one reader ServiceAccount per tenant

```console
$ k -n observability get serviceaccount -o custom-columns=NAME:.metadata.name,TENANT:.metadata.labels.stakater\.com/tenant,AUDIENCES:.metadata.annotations.grafana\.stakater\.com/token-audiences,AUTOMOUNT:.automountServiceAccoun...
NAME                    TENANT   AUDIENCES      AUTOMOUNT
default                 <none>   <none>         <none>
grafana-reader-team-x   team-x   mto-gateways   false
grafana-reader-team-y   team-y   mto-gateways   false
grafana-reader-team-z   team-z   mto-gateways   false
grafana-sa              <none>   <none>         <none>
[exit 0]
```

## Step 4: each tenant's data sources use its own reader

`TOKEN_OF` is the ServiceAccount whose token the operator makes for the data source. team-z has no Tempo data source in this cluster.

```console
$ k -n observability get grafanaorgdatasource -o custom-columns=NAME:.metadata.name,ORG:.spec.orgRef.name,READY:.status.conditions[?(@.type=="Ready")].status,REASON:.status.conditions[?(@.type=="Ready")].reason,TOKEN_OF:.spec.v...
NAME                  ORG      READY   REASON       TOKEN_OF                TOKEN_EXPIRES
loki-team-x-3da388    team-x   True    Reconciled   grafana-reader-team-x   2026-12-06T09:16:36Z
loki-team-y-352a4f    team-y   True    Reconciled   grafana-reader-team-y   2026-12-06T09:16:37Z
loki-team-z-d75531    team-z   True    Reconciled   grafana-reader-team-z   2026-12-06T09:16:37Z
tempo-team-x-ea4f3b   team-x   True    Reconciled   grafana-reader-team-x   2026-12-06T09:16:36Z
tempo-team-y-d1c6fb   team-y   True    Reconciled   grafana-reader-team-y   2026-12-06T09:16:37Z
[exit 0]
$ k -n observability get grafanaorgdatasource -l stakater.com/tenant=team-x -o jsonpath={range .items[*]}{.metadata.name}{"  jsonData="}{.spec.datasource.jsonData}{"\n  valuesFrom="}{.spec.valuesFrom}{"\n"}{end}
loki-team-x-3da388  jsonData={"httpHeaderName1":"X-Scope-OrgID","httpHeaderName2":"Authorization","timeout":60}
  valuesFrom=[{"targetPath":"secureJsonData.httpHeaderValue1","valueFrom":{"configMapKeyRef":{"key":"tenant","name":"grafana-tenant-team-x"}}},{"prefix":"Bearer ","targetPath":"secureJsonData.httpHeaderValue2","valueFrom":{"ser...
tempo-team-x-ea4f3b  jsonData={"httpHeaderName1":"X-Scope-OrgID","httpHeaderName2":"Authorization"}
  valuesFrom=[{"targetPath":"secureJsonData.httpHeaderValue1","valueFrom":{"configMapKeyRef":{"key":"tenant","name":"grafana-tenant-team-x"}}},{"prefix":"Bearer ","targetPath":"secureJsonData.httpHeaderValue2","valueFrom":{"ser...
[exit 0]
```

## Step 5: what Grafana holds

Grafana never returns a secure value; `secureJsonFields` shows that `httpHeaderValue2`, the token, is set in each organization.

```console
$ curl -u <admin> -H 'X-Grafana-Org-Id: 18' http://grafana-service:3000/api/datasources/uid/loki | jq '{orgId, uid, jsonData, secureJsonFields}'
{"orgId": 18, "uid": "loki", "jsonData": {"httpHeaderName1": "X-Scope-OrgID", "httpHeaderName2": "Authorization", "timeout": 60}, "secureJsonFields": {"httpHeaderValue1": true, "httpHeaderValue2": true}}
$ curl -u <admin> -H 'X-Grafana-Org-Id: 3' http://grafana-service:3000/api/datasources/uid/loki | jq '{orgId, uid, jsonData, secureJsonFields}'
{"orgId": 3, "uid": "loki", "jsonData": {"httpHeaderName1": "X-Scope-OrgID", "httpHeaderName2": "Authorization", "timeout": 60}, "secureJsonFields": {"httpHeaderValue1": true, "httpHeaderValue2": true}}
```

## Step 6: no token is stored

```console
JWT-shaped strings (eyJ...) in the data source resources: 0
JWT-shaped strings in the events of the namespace:        0
JWT-shaped strings in the operator's log:                 0
token Secrets of the readers:                             0
```

## Step 7: turn reader tokens off again

The readers are deleted and the data sources name no token. One row still shows the old expiry time: its resource had not been reconciled again after 10 seconds. The check after this block shows it empty.

```console
$ h upgrade grafana-config-mto charts/grafana-config-mto-bootstrap -n observability --reset-then-reuse-values --wait --timeout 300s --set datasources.readerTokens.enabled=false
Release "grafana-config-mto" has been upgraded. Happy Helming!
NAME: grafana-config-mto
LAST DEPLOYED: Sun Dec  6 10:01:42 2026
NAMESPACE: observability
STATUS: deployed
REVISION: 12
TEST SUITE: None
[exit 0]
after 10 s:
$ k -n observability get serviceaccount
NAME         SECRETS   AGE
default      0         9d
grafana-sa   0         9d
[exit 0]
$ k -n observability get grafanaorgdatasource -o custom-columns=NAME:.metadata.name,ORG:.spec.orgRef.name,READY:.status.conditions[?(@.type=="Ready")].status,REASON:.status.conditions[?(@.type=="Ready")].reason,TOKEN_OF:.spec.v...
NAME                  ORG      READY   REASON       TOKEN_OF   TOKEN_EXPIRES
loki-team-x-3da388    team-x   True    Reconciled   <none>     <none>
loki-team-y-352a4f    team-y   True    Reconciled   <none>     <none>
loki-team-z-d75531    team-z   True    Reconciled   <none>     2026-12-06T09:16:37Z
tempo-team-x-ea4f3b   team-x   True    Reconciled   <none>     <none>
tempo-team-y-d1c6fb   team-y   True    Reconciled   <none>     <none>
[exit 0]
$ k -n observability get templateinstance -o custom-columns=NAME:.metadata.name,READY:.status.conditions[?(@.type=="Ready")].status,REASON:.status.conditions[?(@.type=="Ready")].reason
NAME                               READY   REASON
grafana-config-mto-parent          True    Reconciled
grafana-config-mto-tenant-team-x   True    Reconciled
grafana-config-mto-tenant-team-y   True    Reconciled
grafana-config-mto-tenant-team-z   True    Reconciled
[exit 0]
```

A minute later:

```console
$ k -n observability get grafanaorgdatasource -o custom-columns=NAME:.metadata.name,TOKEN_EXPIRES:.status.tokenExpirationTime
NAME                  TOKEN_EXPIRES
loki-team-x-3da388    <none>
loki-team-y-352a4f    <none>
loki-team-z-d75531    <none>
tempo-team-x-ea4f3b   <none>
tempo-team-y-d1c6fb   <none>
```

## Step 8: clean up

```console
$ k delete clusterrole/smoke-token-rbac clusterrolebinding/smoke-token-rbac
clusterrole.rbac.authorization.k8s.io "smoke-token-rbac" deleted
clusterrolebinding.rbac.authorization.k8s.io "smoke-token-rbac" deleted
[exit 0]
$ k -n observability get grafanaorganization
NAME     INSTANCE   ORGID   READY   REASON       POLICY   AGE
team-x   grafana    18      True    Reconciled   Delete   4d21h
team-y   grafana    3       True    Reconciled   Delete   4d21h
team-z   grafana    15      True    Reconciled   Delete   4d21h
[exit 0]
```

## Not covered

- A real gateway that checks the token and refuses another tenant.
- Deleting a tenant with reader tokens on (the reader goes with the tenant's TemplateInstance).
- What Grafana keeps after the turn-off: it keeps the header name and the last token, which then expires. The chart README says so.
