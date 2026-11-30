{{/* The configuration both gotemplates read, as one object parameter. */}}
{{- define "grafana-config-mto.config" -}}
{{- $ns := .Release.Namespace -}}
{{- $mode := .Values.scaffolding | toString -}}
{{- if not (has $mode (list "OnAnnotation" "Always")) -}}
{{- fail (printf "scaffolding must be OnAnnotation or Always, got %q" $mode) -}}
{{- end -}}
{{- dict
  "grafana" (dict "name" .Values.grafana.name "namespace" $ns)
  "tenantTemplate" "grafana-config-mto-tenant"
  "tenantLabelKey" .Values.tenantLabelKey
  "scaffolding" $mode
  "annotations" .Values.annotations
  "datasources" .Values.datasources
  "dashboards" .Values.dashboards
  "sso" .Values.sso
  "aggregatedViews" (.Values.aggregatedViews | default dict)
  | toJson -}}
{{- end -}}

{{/* Template Operator sync block. Only revert: off freezes each instance after
     its first apply and ignores new tenants; strict refuses the finalizer
     grafana-config-operator puts on GrafanaOrgDatasource (design §13). */}}
{{- define "grafana-config-mto.sync" -}}
{{- $mode := (.Values.sync | default dict).mode | default "revert" | toString -}}
{{- if ne $mode "revert" -}}
{{- fail (printf "sync.mode must be revert, got %q: off freezes each instance after its first apply; strict refuses grafana-config-operator's finalizer" $mode) -}}
{{- end -}}
sync:
  mode: {{ $mode }}
{{- end -}}
