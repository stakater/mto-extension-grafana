# mto-extension-grafana-tenant-readers

This chart gives each MTO tenant its own reader identity for the Loki, Mimir and Tempo gateways. It uses template-operator-v2 (TO v2), in the same way as the OpenBao extension.

For each tenant, TO v2 renders:

| Object | Name | Rendered by |
|---|---|---|
| ClusterRole with `get` on that tenant only | `mto-grafana-reader-<tenant>` | the parent Template |
| ServiceAccount, `automountServiceAccountToken: false` | `grafana-reader-<tenant>`, in `operatorNamespace` | the child Template |
| ClusterRoleBinding of the role to the ServiceAccount | `mto-grafana-reader-<tenant>` | the child Template |

mto-extension-grafana then creates the token Secret `grafana-reader-<tenant>-token` for each ServiceAccount, and writes the token into the tenant's data sources (`spec.tenantReaders.enabled`). TO v2 renders no Secret, so it needs no access to Secrets.

The role and its binding are in two renders because TO v2 dry-runs a whole render before it applies any of it, and Kubernetes refuses a binding whose role does not exist yet.

## Requirements

- multi-tenant-operator (Tenant CRD `tenantoperator.stakater.com/v1beta3`).
- template-operator-v2 0.0.8 or later. Its CRDs need Kubernetes 1.32 or later (OpenShift 4.19).
- mto-extension-grafana with `spec.tenantReaders`.
- The admission policy needs `ValidatingAdmissionPolicy` (Kubernetes 1.30). Set `admissionPolicy.enabled=false` if the cluster does not have it.

## Install

```sh
helm install mto-grafana-tenant-readers charts/mto-extension-grafana-tenant-readers \
  --namespace <operator-namespace> \
  --set operatorNamespace=<operator-namespace>
```

`operatorNamespace` must be the namespace where mto-extension-grafana runs: the operator looks for the reader ServiceAccounts there only. Then follow the rollout order in `docs/user-guide.md` ("Tenant Reader Tokens").

To check the result:

```sh
kubectl -n <operator-namespace> get templateinstances
kubectl get clusterroles,clusterrolebindings -l app.kubernetes.io/component=tenant-reader
kubectl -n <operator-namespace> get serviceaccounts -l app.kubernetes.io/component=tenant-reader
```

## Values

| Value | Default | Description |
|---|---|---|
| `operatorNamespace` | `""` (required) | Namespace of mto-extension-grafana. |
| `templateOperator.serviceAccountName` | `template-operator-template-operator-v2` | ServiceAccount of TO v2. The RBAC binds to it, and the admission policy lets only it change the reader RBAC. |
| `templateOperator.namespace` | `stakater-template-operator` | Namespace of TO v2. |
| `sync.mode` | `revert` | TO v2 drift protection: `revert` or `strict`. `off` is refused, because a rules change would then never reach the ClusterRoles. `strict` also refuses updates by other controllers, for example OpenShift adding pull secrets to a ServiceAccount. |
| `rules` | Loki, Mimir and Tempo gateway rules | The read rules of each reader ClusterRole, all with the verb `get`. `{tenant}` is replaced by the tenant name. `resource` or `resourceName` must be exactly `{tenant}`. Neither may contain `{tenant}` with other text. `apiGroup` must not contain it, and no field may contain `*`. The chart refuses any other rule. |
| `admissionPolicy.enabled` | `true` | Install the admission policy described below. |

## Permissions given to TO v2

- Read Tenants.
- Full access to ClusterRoles and ClusterRoleBindings. Their names come from the tenants, so RBAC cannot limit these verbs to them.
- Read ServiceAccounts in the whole cluster, and write them in `operatorNamespace`.
- `get` on the reader rules without the tenant name, for example `get` on `loki.grafana.com/logs`. Kubernetes lets TO v2 create a role, and bind it, only with permissions that TO v2 holds itself. The Loki and Mimir rules name no Kubernetes object. The Tempo rule has the tenant in the resource, so TO v2 needs `get` on every resource of `tempo.grafana.com`: this also lets it read the objects of the Tempo Operator, such as TempoStack and TempoMonolithic.

This has two effects that you must control:

- **The TO v2 token reads every tenant.** The gateways check a token with a SubjectAccessReview, and TO v2 holds `get` on every tenant. Protect the TO v2 ServiceAccount and its tokens like a cluster-admin credential.
- **Every Template author has this power.** TO v2 applies all objects with its own ServiceAccount, for every Template. A Template can bind a reader role, or a role with `get` on every tenant, to any subject, and the admission policy lets TO v2 through. Let only cluster admins create or change TO v2 Templates and TemplateInstances, in every namespace. This is the same trust model as for every other permission that TO v2 holds.

To check the TO v2 ServiceAccount of your install (for the `templateOperator` values):

```sh
kubectl get deployments -A -l app.kubernetes.io/name=template-operator-v2 \
  -o jsonpath='{range .items[*]}{.metadata.namespace}{" "}{.spec.template.spec.serviceAccountName}{"\n"}{end}'
```

The defaults are the same as in the OpenBao bootstrap chart. If they are wrong, the TemplateInstances fail with `forbidden` or a policy denial, and every tenant stays without a token.

## Admission policy

TO v2 puts back a changed field that it rendered. It does not remove a field that it did not render, for example an `aggregationRule` added to a reader role, and it does not see a second binding of a reader. The admission policy refuses both, for every user other than TO v2. It checks creates and updates only:

- a create or update of a ClusterRole named `mto-grafana-reader-*`;
- a create or update of a ClusterRoleBinding of a reader role, or with a reader ServiceAccount as subject (by kind `ServiceAccount`, in any namespace, or by its user name).

The gateways send no groups and no namespace in their SubjectAccessReview. So a RoleBinding, or a binding to a group, gives a reader no access, and the policy does not check them.

A delete passes: a deleted reader role or binding makes that tenant fail closed (401) until TO v2 creates it again. A cluster admin can still delete the policy binding. The policy prevents mistakes, not a determined cluster admin.

## Uninstall

1. Go back to a shared token and turn `spec.tenantReaders.enabled` off ("Turn the setting off" in `docs/user-guide.md`). The reader tokens stop working when their ServiceAccounts go.
2. Delete the parent TemplateInstance, and wait until TO v2 has deleted the readers:
   `kubectl -n <operator-namespace> delete templateinstance mto-grafana-tenant-readers --wait`
3. `helm uninstall`. If you uninstall first, Helm can remove the TO v2 RBAC before TO v2 has deleted the readers.

Kubernetes deletes each token Secret with its ServiceAccount.
