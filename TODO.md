# What is left to do

- [x] End-to-end test [see E2E](#e2e)


- [x] Datasources sync to organisations/tenants
- [x] Dashboard sync to organisations/tenants
- [ ] Scaffolding according to [docs](https://github.com/stakater/mto-docs/blob/grafana-extension/content/integrations/grafana/readme.md)


## E2E
- [x] Should communicate with Grafana (over api)
- [x] Creates grafana organization per tenant
- [ ] Organization members


- [ ] Should provision expected datasources on all tenants
- [ ] Should provision expected datasources on limited tenants


- [ ] Should provision expected dashboards on all tenants
- [ ] Should provision expected dashboards on limited tenants


- [ ] Should set correct settings (per mode)
- [ ] A user **should** be able to login
- [ ] A user **should** be able to browse around
- [ ] A user **should** have correct permissions
- [ ] A non-tenant user **should not** be able to login
- [ ] A user **should not** see other tenants
- [ ] A user **should not** create datasource
- [ ] A user **should not** create dashboard
- [ ] A user **should not** edit dashboard
- [ ] A user **should not** edit datasources
...

---

### Minor
- [ ] Review reconcile.
- [ ] Log when creating org in grafana.
- [ ] Build manifest YAML files in test/manifests via kustomize. Follow example from [FinOps Dependencies Manifests](https://github.com/stakater-ab/finops-operator/tree/feat-setup-e2e-test/config/mto-dependencies-operator)
  * Use `$(KUSTOMIZE) build test/manifests | $(KUBECTL) apply -f -` in makefile
- [ ] Migrate HTTP 404 handling to a typed NotFound error in the API client, and update all callers to rely on structured error matching instead of string inspection.

---

### Datasources
- [ ] Removing Grafana Datasource CR is not reconciling
- [ ] Fix invalid Loki Datasource URL in Grafana 

---

### Organizations

- [ ] THe operator-created org has no admin user. Creating org in Grafana comes with non-deletable admin user.
