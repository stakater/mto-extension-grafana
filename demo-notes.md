
after make deploy

- apply dexconfig
`
kubectl apply -f test/dex/dex-config.yaml
`
- apply dco Grafana Client
`
kubectl apply -f test/dex/dex-grafana-client.yaml
`
- apply local user
  - to create bcrypt hash for the user secret:
    `htpasswd -bnBC 10 "" "<password>" | tr -d ':\n'`
`
kubectl apply -f test/dex/local-user.yaml
`
- apply connector
`
kubectl apply -f test/dex/connector.yaml
`
- port-forward
```
kubectl port-forward -n telemetry svc/grafana-service 3000:3000
kubectl port-forward -n dex svc/dex 5556:5556
```

```
kubectl -n telemetry get secret grafana-admin-credentials -o jsonpath='{.data}' | jq .
```

```
kubectl apply -f test/manifests/datasource-loki.yaml
kubectl apply -f test/manifests/dashboard-loki.yaml
```