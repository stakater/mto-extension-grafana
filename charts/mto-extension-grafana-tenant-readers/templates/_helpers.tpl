{{/*
Names shared with mto-extension-grafana. The operator looks for the reader
ServiceAccount grafana-reader-<tenant> in its own namespace (see
TenantReaderServiceAccountPrefix in the operator). Change them together.
*/}}
{{- define "tenant-readers.serviceAccountPrefix" -}}grafana-reader-{{- end -}}
{{- define "tenant-readers.rolePrefix" -}}mto-grafana-reader-{{- end -}}

{{- define "tenant-readers.labels" -}}
app.kubernetes.io/part-of: mto-extension-grafana
app.kubernetes.io/component: tenant-reader
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | quote }}
{{- end -}}

{{/*
The user name of the template-operator-v2 ServiceAccount, validated: it goes
into the RBAC subjects and into the admission policy expressions.
*/}}
{{- define "tenant-readers.templateOperatorUser" -}}
{{- $ns := .Values.templateOperator.namespace | default "" | toString -}}
{{- $name := .Values.templateOperator.serviceAccountName | default "" | toString -}}
{{- if not (regexMatch "^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" $ns) -}}
{{- fail (printf "templateOperator.namespace must be the namespace of template-operator-v2; got %q" $ns) -}}
{{- end -}}
{{- if not (regexMatch "^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$" $name) -}}
{{- fail (printf "templateOperator.serviceAccountName must be the ServiceAccount of template-operator-v2; got %q" $name) -}}
{{- end -}}
system:serviceaccount:{{ $ns }}:{{ $name }}
{{- end -}}

{{/*
operatorNamespace, validated: the reader ServiceAccounts must be where the
operator looks for them.
*/}}
{{- define "tenant-readers.operatorNamespace" -}}
{{- $ns := .Values.operatorNamespace | default "" | toString -}}
{{- if not (regexMatch "^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" $ns) -}}
{{- fail (printf "operatorNamespace must be the namespace where mto-extension-grafana runs; got %q" $ns) -}}
{{- end -}}
{{- $ns -}}
{{- end -}}

{{/*
Drift protection block for every Template. revert or strict only: with off,
template-operator-v2 renders once and never applies a rules change.
*/}}
{{- define "tenant-readers.templateSync" -}}
{{- $mode := (.Values.sync | default dict).mode | default "revert" | toString -}}
{{- if not (has $mode (list "revert" "strict")) -}}
{{- fail (printf "sync.mode must be revert or strict; got %q (off would never apply a rules change to the ClusterRoles)" $mode) -}}
{{- end -}}
sync:
  mode: {{ $mode }}
{{- end -}}

{{/*
The reader rules as a JSON list, validated. Each rule reads exactly one
tenant: a rule that could read more would undo the isolation the readers
exist for.
*/}}
{{- define "tenant-readers.rules" -}}
{{- $placeholder := "{tenant}" -}}
{{- $rules := .Values.rules | default list -}}
{{- if or (eq (len $rules) 0) (gt (len $rules) 16) -}}
{{- fail "rules must list between 1 and 16 rules" -}}
{{- end -}}
{{- $out := list -}}
{{- range $i, $rule := $rules -}}
{{- $group := $rule.apiGroup | default "" | toString -}}
{{- $resource := $rule.resource | default "" | toString -}}
{{- $name := $rule.resourceName | default "" | toString -}}
{{- if or (eq $group "") (eq $resource "") (eq $name "") -}}
{{- fail (printf "rules[%d]: apiGroup, resource and resourceName must all be set" $i) -}}
{{- end -}}
{{- range $field := list $group $resource $name -}}
{{- if contains "*" $field -}}
{{- fail (printf "rules[%d]: %q must not hold a wildcard; the rule would read every tenant" $i $field) -}}
{{- end -}}
{{- end -}}
{{- if contains $placeholder $group -}}
{{- fail (printf "rules[%d]: apiGroup must not hold %s" $i $placeholder) -}}
{{- end -}}
{{- range $field := list $resource $name -}}
{{- if and (contains $placeholder $field) (ne $field $placeholder) -}}
{{- fail (printf "rules[%d]: %q must be exactly %s or not hold it; {tenant}-x would let tenant a read tenant a-x" $i $field $placeholder) -}}
{{- end -}}
{{- end -}}
{{- if and (ne $resource $placeholder) (ne $name $placeholder) -}}
{{- fail (printf "rules[%d]: resource or resourceName must be exactly %s; the rule would read every tenant" $i $placeholder) -}}
{{- end -}}
{{- $out = append $out (dict "apiGroup" $group "resource" $resource "resourceName" $name) -}}
{{- end -}}
{{- toJson $out -}}
{{- end -}}

{{/*
The reader rules without the tenant name, for template-operator-v2.
Kubernetes lets it create a ClusterRole, and bind it, only with permissions it
holds itself (RBAC escalation check). A rule with the tenant in the resource
(Tempo) needs every resource of its group.
*/}}
{{- define "tenant-readers.escalationRules" -}}
{{- range $rule := (include "tenant-readers.rules" . | fromJsonArray) }}
- apiGroups: [{{ $rule.apiGroup | quote }}]
  resources: [{{ ternary "*" $rule.resource (eq $rule.resource "{tenant}") | quote }}]
  verbs: ["get"]
{{- end }}
{{- end -}}

{{/*
Fails when the admission policy is on and the cluster cannot run it. Leaving
the policy out without a word would make the install weaker than its values
say.
*/}}
{{- define "tenant-readers.admissionPolicyEnabled" -}}
{{- $on := .Values.admissionPolicy.enabled -}}
{{- if not (kindIs "bool" $on) -}}
{{- fail (printf "admissionPolicy.enabled must be true or false; got %v" $on) -}}
{{- end -}}
{{- if and $on (not (.Capabilities.APIVersions.Has "admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy")) -}}
{{- fail "admissionPolicy.enabled is true, but the cluster has no admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy (Kubernetes 1.30, OpenShift 4.17). Set admissionPolicy.enabled=false, or with helm template pass --api-versions admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy" -}}
{{- end -}}
{{- $on -}}
{{- end -}}
