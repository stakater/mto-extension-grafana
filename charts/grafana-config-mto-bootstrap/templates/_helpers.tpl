{{/* The configuration both gotemplates read, as one object parameter. */}}
{{- define "grafana-config-mto.config" -}}
{{- $ns := .Release.Namespace -}}
{{- $mode := .Values.scaffolding | toString -}}
{{- if not (has $mode (list "OnAnnotation" "Always")) -}}
{{- fail (printf "scaffolding must be OnAnnotation or Always, got %q" $mode) -}}
{{- end -}}
{{- /* A typo must not quietly become another setting (the templates read these
       with a fallback). */ -}}
{{- $sso := .Values.sso | default dict -}}
{{- $od := get $sso "onDuplicate" | default "highest" | toString -}}
{{- if not (has (lower $od) (list "highest" "lowest" "deny")) -}}
{{- fail (printf "sso.onDuplicate must be highest, lowest or deny, got %q" $od) -}}
{{- end -}}
{{- $fr := get $sso "fallbackRole" | default "deny" | toString -}}
{{- if not (has (lower $fr) (list "deny" "allow" "viewer" "editor" "admin")) -}}
{{- fail (printf "sso.fallbackRole must be deny, allow, viewer, editor or admin, got %q" $fr) -}}
{{- end -}}
{{- $fp := get (.Values.aggregatedViews | default dict) "folderPrefix" | default "" | toString -}}
{{- if contains "{{" (regexReplaceAll `\{\{\s*\.Tenant\s*\}\}` $fp "") -}}
{{- fail (printf "aggregatedViews.folderPrefix %q may use only {{ .Tenant }}: other template syntax is not translated" $fp) -}}
{{- end -}}
{{- $orgs := .Values.organizations | default dict -}}
{{- $policy := get $orgs "deletionPolicy" | default "Delete" | toString -}}
{{- if not (has $policy (list "Retain" "Delete")) -}}
{{- fail (printf "organizations.deletionPolicy must be Retain or Delete, got %q" $policy) -}}
{{- end -}}
{{- $grace := get $orgs "deletionGracePeriod" | default "5m" | toString -}}
{{- if not (regexMatch `^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$` $grace) -}}
{{- fail (printf "organizations.deletionGracePeriod must be a duration such as 5m or 1h30m, got %q" $grace) -}}
{{- end -}}
{{- dict
  "grafana" (dict "name" .Values.grafana.name "namespace" $ns)
  "organizations" (dict "deletionPolicy" $policy "deletionGracePeriod" $grace)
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
