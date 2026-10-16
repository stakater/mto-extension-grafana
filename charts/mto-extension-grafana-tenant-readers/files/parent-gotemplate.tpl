{{- /*
Rendered by template-operator-v2, not by Helm. For each Tenant: the reader
ClusterRole, then the child TemplateInstance that renders the ServiceAccount
and the ClusterRoleBinding. The ClusterRole is here, and comes first, because
Kubernetes refuses a ClusterRoleBinding whose ClusterRole does not exist, and
template-operator-v2 dry-runs a whole render before it applies any of it. So
the role and its binding cannot be in one render.
*/ -}}
{{- $ns := .instance.namespace }}
{{- range $t := .parameters.tenants }}
{{- $tenant := $t.metadata.name }}
{{- /* TO v2 writes the TemplateInstance name into label values of every object
       it renders, and a label value has at most 63 characters. A long tenant
       name gets a cut name with a 32-bit hash: two long names clash only when
       their first 35 characters and their hashes are the same. */}}
{{- $instance := printf "mto-grafana-reader-%s" $tenant }}
{{- if gt (len $instance) 63 }}
{{- $instance = printf "mto-grafana-reader-%s-%s" (trunc 35 $tenant) (trunc 8 (sha256sum $tenant)) }}
{{- end }}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: {{ printf "mto-grafana-reader-%s" $tenant | quote }}
  labels:
    app.kubernetes.io/part-of: mto-extension-grafana
    app.kubernetes.io/component: tenant-reader
rules:
{{- range $r := $.parameters.readerRules }}
  - apiGroups: [{{ $r.apiGroup | quote }}]
    resources: [{{ $r.resource | replace "{tenant}" $tenant | quote }}]
    resourceNames: [{{ $r.resourceName | replace "{tenant}" $tenant | quote }}]
    verbs: ["get"]
{{- end }}
---
apiVersion: templates.v2.stakater.com/v2alpha1
kind: TemplateInstance
metadata:
  name: {{ $instance | quote }}
  namespace: {{ $ns | quote }}
  labels:
    app.kubernetes.io/part-of: mto-extension-grafana
    app.kubernetes.io/component: tenant-reader
spec:
  templateRef:
    name: {{ $.parameters.childTemplateName | quote }}
    namespace: {{ $ns | quote }}
  parameters:
    - name: tenant
      value: {{ $tenant | quote }}
{{- end }}
