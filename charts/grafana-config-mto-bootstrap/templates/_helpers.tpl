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
{{- /* The current extension's role names, in any case. A role that is not one
       of them would make the CRD refuse the whole sign-in resource, which
       holds every tenant's mapping (P18). */ -}}
{{- $patterns := get $sso "rolePatterns" -}}
{{- if and $patterns (not (kindIs "map" $patterns)) -}}
{{- fail "sso.rolePatterns must be a map of names to a pattern and a role, such as owner: {pattern: ..., role: admin}" -}}
{{- end -}}
{{- range $name, $rp := ($patterns | default dict) -}}
{{- if not (kindIs "map" $rp) -}}
{{- fail (printf "sso.rolePatterns.%s must have a pattern and a role" $name) -}}
{{- end -}}
{{- $role := get $rp "role" | default "" | toString -}}
{{- if not (has (lower $role) (list "none" "viewer" "editor" "admin" "grafanaadmin")) -}}
{{- fail (printf "sso.rolePatterns.%s.role must be none, viewer, editor, admin or grafanaadmin, got %q" $name $role) -}}
{{- end -}}
{{- end -}}
{{- $fp := get (.Values.aggregatedViews | default dict) "folderPrefix" | default "" | toString -}}
{{- if contains "{{" (regexReplaceAll `\{\{\s*\.Tenant\s*\}\}` $fp "") -}}
{{- fail (printf "aggregatedViews.folderPrefix %q may use only {{ .Tenant }}: other template syntax is not translated" $fp) -}}
{{- end -}}
{{- /* Deleting a tenant deletes data: an empty, null or misspelled setting
       must stop the install, never quietly become Delete. */ -}}
{{- if hasKey .Values "organisations" -}}
{{- fail "the setting is organizations (with a z), not organisations" -}}
{{- end -}}
{{- $orgs := .Values.organizations -}}
{{- if not (kindIs "map" $orgs) -}}
{{- fail "organizations must set deletionPolicy (Retain or Delete) and deletionGracePeriod (such as 5m)" -}}
{{- end -}}
{{- $policy := get $orgs "deletionPolicy" | toString -}}
{{- if not (has $policy (list "Retain" "Delete")) -}}
{{- fail (printf "organizations.deletionPolicy must be Retain or Delete, got %q" $policy) -}}
{{- end -}}
{{- $grace := get $orgs "deletionGracePeriod" -}}
{{- $_ := include "grafana-config-mto.checkGrace" (dict "name" "organizations.deletionGracePeriod" "value" $grace) -}}
{{- /* The view's grace has the same CRD limit; a refused view stops the
       parent's clean-up of deleted tenants. Null keeps the default. */ -}}
{{- $views := .Values.aggregatedViews | default dict -}}
{{- if and (hasKey $views "deletionGracePeriod") (not (kindIs "invalid" (get $views "deletionGracePeriod"))) -}}
{{- $_ := include "grafana-config-mto.checkGrace" (dict "name" "aggregatedViews.deletionGracePeriod" "value" (get $views "deletionGracePeriod")) -}}
{{- end -}}
{{- /* A misspelled policy must stop the install. An absent one (values kept
       from an older chart, which kept the copies) becomes Delete, the current
       extension's behaviour; the README says so. */ -}}
{{- $dashboards := .Values.dashboards | default dict -}}
{{- $contentPolicy := "Delete" -}}
{{- if and (hasKey $dashboards "deletionPolicy") (not (kindIs "invalid" (get $dashboards "deletionPolicy"))) -}}
{{- $contentPolicy = get $dashboards "deletionPolicy" | toString -}}
{{- end -}}
{{- if not (has $contentPolicy (list "Retain" "Delete")) -}}
{{- fail (printf "dashboards.deletionPolicy must be Retain or Delete, got %q" $contentPolicy) -}}
{{- end -}}
{{- $dashboards = set (deepCopy $dashboards) "deletionPolicy" $contentPolicy -}}
{{- $rt := get (.Values.datasources | default dict) "readerTokens" | default dict -}}
{{- if and (get $rt "enabled") (not (get $rt "audience")) -}}
{{- fail "datasources.readerTokens.audience must name the audience the gateways check when readerTokens is enabled" -}}
{{- end -}}
{{- /* The token is sent as Authorization: a tenant header of that name would
       be sent twice, once with the tenant and once with the token. */ -}}
{{- if and (get $rt "enabled") (eq (get (.Values.datasources | default dict) "tenantHeader" | toString | lower) "authorization") -}}
{{- fail "datasources.tenantHeader can't be Authorization when readerTokens is enabled: the token is sent in that header" -}}
{{- end -}}
{{- dict
  "grafana" (dict "name" .Values.grafana.name "namespace" $ns)
  "organizations" (dict "deletionPolicy" $policy "deletionGracePeriod" $grace)
  "tenantTemplate" "grafana-config-mto-tenant"
  "tenantLabelKey" .Values.tenantLabelKey
  "scaffolding" $mode
  "annotations" .Values.annotations
  "datasources" .Values.datasources
  "dashboards" $dashboards
  "sso" .Values.sso
  "aggregatedViews" (.Values.aggregatedViews | default dict)
  | toJson -}}
{{- end -}}

{{/* checkGrace fails the install unless .value is a quoted Go duration from
     0s to 720h; .name names the value in the message. */}}
{{- define "grafana-config-mto.checkGrace" -}}
{{- $name := .name -}}
{{- $grace := .value -}}
{{- if not (kindIs "string" $grace) -}}
{{- fail (printf "%s must be a quoted duration such as \"5m\" or \"0s\", got %v" $name $grace) -}}
{{- end -}}
{{- if not (regexMatch `^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$` $grace) -}}
{{- fail (printf "%s must be a duration such as 5m or 1h30m, got %q" $name $grace) -}}
{{- end -}}
{{- /* The CRD allows at most 720h; past it the resource is refused. */ -}}
{{- $seconds := 0.0 -}}
{{- $unit := dict "h" 3600.0 "m" 60.0 "s" 1.0 "ms" 0.001 "us" 0.000001 "µs" 0.000001 "ns" 0.000000001 -}}
{{- range regexFindAll `[0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h)` $grace -1 -}}
{{- $seconds = addf $seconds (mulf (regexFind `^[0-9]+(\.[0-9]+)?` . | float64) (get $unit (regexFind `(ns|us|µs|ms|s|m|h)$` .))) -}}
{{- end -}}
{{- if gt $seconds 2592000.0 -}}
{{- fail (printf "%s must be at most 720h, got %q" $name $grace) -}}
{{- end -}}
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
