{{- /*
Rendered by template-operator-v2, not by Helm, once per tenant. The parent
renders the ClusterRole before this TemplateInstance, so the binding's role
exists when Kubernetes checks it. mto-extension-grafana finds the
ServiceAccount by its name and creates its token Secret.
*/ -}}
{{- $tenant := .parameters.tenant }}
{{- $ns := .instance.namespace }}
---
apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{ printf "grafana-reader-%s" $tenant | quote }}
  namespace: {{ $ns | quote }}
  labels:
    app.kubernetes.io/part-of: mto-extension-grafana
    app.kubernetes.io/component: tenant-reader
# No pod runs as the reader, so no pod may mount its token.
automountServiceAccountToken: false
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: {{ printf "mto-grafana-reader-%s" $tenant | quote }}
  labels:
    app.kubernetes.io/part-of: mto-extension-grafana
    app.kubernetes.io/component: tenant-reader
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: {{ printf "mto-grafana-reader-%s" $tenant | quote }}
# The gateways send no groups in their SubjectAccessReview, so the subject
# must be the ServiceAccount itself.
subjects:
  - kind: ServiceAccount
    name: {{ printf "grafana-reader-%s" $tenant | quote }}
    namespace: {{ $ns | quote }}
