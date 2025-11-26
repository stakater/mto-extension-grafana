
after make deploy

- load image manually
```
kind load docker-image ghcr.io/stakater/dex-config-operator:v0.0.2-SNAPSHOT-PR-5-18026f93 --name e2e-test-cluster
```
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
- 