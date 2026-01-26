
after make deploy

- apply `Dex` configuration
`
kubectl apply -f test/dex/dex-config.yaml
`
- apply DCO `Grafana` client
`
kubectl apply -f test/dex/dex-grafana-client.yaml
`
- apply local user
  - to create a `bcrypt` hash for the user secret:
    `htpasswd -bnBC 10 "" "<password>" | tr -d ':\n'`
`
kubectl apply -f test/dex/local-user.yaml
`
- apply connector
`
kubectl apply -f test/dex/connector.yaml
`
-- port-forward
<!-- vale off -->
```
kubectl port-forward -n telemetry svc/grafana-service 3000:3000
kubectl port-forward -n dex svc/dex 5556:5556
```
<!-- vale on -->

<!-- vale off -->
```
kubectl -n telemetry get secret grafana-admin-credentials -o jsonpath='{.data}' | jq .
```
<!-- vale on -->

---

apply tenants and `Grafana` resources:

<!-- vale off -->
``` 
kubectl apply -f test/manifests/tenant-a.yaml 
kubectl apply -f test/manifests/tenant-b.yaml 
kubectl apply -f test/manifests/datasource-loki.yaml
kubectl apply -f test/manifests/dashboard-loki.yaml
```
<!-- vale on -->

<!-- vale off -->
GRAFANA_ADMIN_PASSWORD=$(kubectl -n telemetry get secret grafana-admin-credentials -o jsonpath='{.data.GF_SECURITY_ADMIN_PASSWORD}' | base64 -d)
```
<!-- vale on -->

<!-- vale off -->
```
curl -u "admin:${GRAFANA_ADMIN_PASSWORD}" -H "Accept: application/json" http://localhost:3000/api/v1/sso-settings/generic_oauth                              
```
<!-- vale on -->

<!-- vale off -->
```
curl -u "admin:${GRAFANA_ADMIN_PASSWORD}" -H "Content-Type: application/json" -X PUT --data-binary "@${SSO_SETTINGS_PATH}" http://localhost:3000/api/v1/sso-settings/generic_oauth
```
<!-- vale on -->

---
get all users from Grafana:
<!-- vale off -->
``` 
curl -u "admin:${GRAFANA_ADMIN_PASSWORD}" -H 'Accept: application/json' http://localhost:3000/api/users
```
<!-- vale on -->

get all orgs from Grafana:

<!-- vale off -->
``` 
curl -u "admin:${GRAFANA_ADMIN_PASSWORD}" -H "Accept: application/json" http://localhost:3000/api/orgs
```
<!-- vale on -->

---

fetch SSO settings:

<!-- vale off -->
``` 

curl -u "admin:${GRAFANA_ADMIN_PASSWORD}" -H "Content-Type: application/json" http://localhost:3000/api/v1/sso-settings/generic_oauth | jq '.settings'

```
<!-- vale on -->



update SSO settings:

<!-- vale off -->
``` 

curl -u "admin:${GRAFANA_ADMIN_PASSWORD}" -H 'Content-Type: application/json' -X PUT -d @~/work/stakater/mto-extension-grafana/settings.json http://localhost:3000/api/v1/sso-settings/generic_oauth

```
<!-- vale on -->