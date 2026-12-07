{{- /*
  Per-tenant gotemplate, rendered by Template Operator v2 once per Tenant
  through a child TemplateInstance the parent emits. Renders, in the Grafana's
  namespace: the tenant's GrafanaOrganization, a ConfigMap with the tenant's
  header value, the tenant's reader ServiceAccount (with readerTokens), and
  one GrafanaOrgDatasource per eligible upstream GrafanaDatasource. Must
  render on empty lists: Template Operator dry-runs every Template with an
  empty "datasources" and "test-value" as the tenant.
  Template Operator renders with missingkey=error, so every field of a
  cluster object is read with get or index, which tolerate a missing key.
*/ -}}
{{- $c := index .parameters "config" | default dict }}
{{- $grafana := get $c "grafana" | default dict }}
{{- $orgs := get $c "organizations" | default dict }}
{{- $ns := get $grafana "namespace" | toString }}
{{- $t := index .parameters "tenant" | toString }}
{{- $ann := get $c "annotations" | default dict }}
{{- $label := get $c "tenantLabelKey" | toString }}
{{- $dsc := get $c "datasources" | default dict }}
{{- $rt := get $dsc "readerTokens" | default dict }}
{{- $tokens := and (get $rt "enabled") (get $rt "audience") }}
{{- $reader := printf "grafana-reader-%s" $t }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaOrganization
metadata:
  name: {{ $t }}
  namespace: {{ $ns }}
  labels: {{ dict $label $t | toJson }}
spec:
  instanceRef: {name: {{ get $grafana "name" }}}
  {{- /* Retain when the chart sends nothing: the fail-safe direction. */}}
  deletionPolicy: {{ get $orgs "deletionPolicy" | default "Retain" }}
  deletionGracePeriod: {{ get $orgs "deletionGracePeriod" | default "5m" | quote }}
{{- if get $dsc "enabled" }}
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: grafana-tenant-{{ $t }}
  namespace: {{ $ns }}
  labels: {{ dict $label $t | toJson }}
data:
  tenant: {{ $t | quote }}
{{- if $tokens }}
---
{{- /* The tenant's own reader: grafana-config-operator makes its data sources
       a token of it, so no two tenants hold the same token. The annotation is
       this ServiceAccount's consent to tokens for that audience only. */}}
apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{ $reader }}
  namespace: {{ $ns }}
  labels: {{ dict $label $t | toJson }}
  annotations:
    grafana.stakater.com/token-audiences: {{ get $rt "audience" | toString | quote }}
automountServiceAccountToken: false
{{- end }}
{{- range $u := (index .parameters "datasources" | default list) }}
{{- $meta := get $u "metadata" | default dict }}
{{- $spec := get $u "spec" | default dict }}
{{- $a := get $meta "annotations" | default dict }}
{{- $ds := get $spec "datasource" | default dict }}
{{- $jd := get $ds "jsonData" | default dict }}
{{- $uid := default (get $ds "uid") (get $spec "uid") | toString }}
{{- /* Eligible: in the Grafana's namespace and opted in to cross-namespace
       import (P22, P54); with OnAnnotation, not disabled and — when the
       allow-list annotation is present — listed in it (P37). */ -}}
{{- $eligible := and (get $meta "name") (eq (get $meta "namespace" | toString) $ns) (eq (get $spec "allowCrossNamespaceImport" | toString) "true") }}
{{- if and $eligible (eq (get $c "scaffolding" | toString) "OnAnnotation") }}
{{- if eq (get $a (get $ann "disabled" | toString) | toString | trim | lower) "true" }}{{ $eligible = false }}{{ end }}
{{- if hasKey $a (get $ann "tenant" | toString) }}
{{- $listed := false }}
{{- range $x := regexSplit `[\s,]+` (get $a (get $ann "tenant" | toString) | toString | lower | trim) -1 }}
{{- if eq $x $t }}{{ $listed = true }}{{ end }}
{{- end }}
{{- if not $listed }}{{ $eligible = false }}{{ end }}
{{- end }}
{{- end }}
{{- /* The header slot that carries the tenant (P23): no slot, no copy. */ -}}
{{- $slot := "" }}
{{- range $k, $v := $jd }}
{{- if and (hasPrefix "httpHeaderName" $k) (eq (toString $v) (get $dsc "tenantHeader" | toString)) }}{{ $slot = trimPrefix "httpHeaderName" $k }}{{ end }}
{{- end }}
{{- $url := get $ds "url" | toString }}
{{- /* A Loki url that takes a value from valuesFrom gets no copy: the tenant
       must replace the last path segment of the final url, which only
       grafana-config-operator knows. urlParse fails on a placeholder in the
       host, and that would stop every resource of the tenant. */ -}}
{{- if eq (get $ds "type" | toString) "loki" }}
{{- range $v := (get $spec "valuesFrom" | default list) }}
{{- if and (kindIs "map" $v) (eq (get $v "targetPath" | toString) "url") }}{{ $eligible = false }}{{ end }}
{{- end }}
{{- end }}
{{- if and $eligible $slot $uid }}
{{- if and $url (eq (get $ds "type" | toString) "loki") }}
{{- /* Loki: the tenant replaces the last path segment (P24). */ -}}
{{- $p := urlParse $url }}
{{- $url = urlJoin (set $p "path" (printf "%s/%s/" (dir (clean (get $p "path" | toString))) $t)) }}
{{- end }}
{{- /* <data source>-<tenant> alone can clash (tempo-eu in dev, tempo in
       eu-dev): a short hash of both keeps every name its own. */ -}}
{{- $dsName := get $meta "name" | toString }}
{{- /* The token goes in the Authorization header: in the slot that names it
       already, else in the first free slot. Grafana reads slots 1, 2, 3 and
       so on and stops at the first one without a name, so a slot past a gap,
       or one whose suffix isn't such a number, is never sent. The tenant's
       slot is never the token's: two values for one slot are refused. */ -}}
{{- $authSlot := "" }}
{{- if $tokens }}
{{- range $k, $v := $jd }}
{{- $n := trimPrefix "httpHeaderName" $k }}
{{- if and (hasPrefix "httpHeaderName" $k) (ne $n $slot) (regexMatch "^[1-9][0-9]*$" $n) (eq (toString $v | lower) "authorization") }}{{ $authSlot = $n }}{{ end }}
{{- end }}
{{- if not $authSlot }}
{{- /* At most len($jd) slots are taken, so that many steps reach a free one. */ -}}
{{- $free := 1 }}
{{- range until (len $jd) }}
{{- if or (get $jd (printf "httpHeaderName%d" $free)) (eq (toString $free) $slot) }}{{ $free = add1 $free }}{{ end }}
{{- end }}
{{- $authSlot = toString $free }}
{{- $jd = set (deepCopy $jd) (printf "httpHeaderName%s" $authSlot) "Authorization" }}
{{- end }}
{{- end }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaOrgDatasource
metadata:
  name: {{ $dsName }}-{{ $t }}-{{ printf "%s/%s" $dsName $t | sha1sum | trunc 6 }}
  namespace: {{ $ns }}
  labels: {{ dict $label $t | toJson }}
spec:
  instanceRef: {name: {{ get $grafana "name" }}}
  orgRef: {name: {{ $t }}}
  datasource:
    uid: {{ $uid | quote }}
    name: {{ get $ds "name" | toString | quote }}
    type: {{ get $ds "type" | toString | quote }}
    {{- if $url }}
    url: {{ $url | quote }}
    {{- end }}
    access: {{ default "proxy" (get $ds "access") | toString | quote }}
    isDefault: {{ eq (get $ds "isDefault" | toString) "true" }}
    basicAuth: {{ eq (get $ds "basicAuth" | toString) "true" }}
    {{- with get $ds "basicAuthUser" }}
    basicAuthUser: {{ toString . | quote }}
    {{- end }}
    {{- with get $ds "user" }}
    user: {{ toString . | quote }}
    {{- end }}
    {{- with get $ds "database" }}
    database: {{ toString . | quote }}
    {{- end }}
    jsonData: {{ toJson $jd }}
  {{- /* The upstream data source's own secure values and valuesFrom (P26):
         grafana-config-operator reads them from it, so no secret passes
         through this template. The entries below win over them. */}}
  {{- if or (get $ds "secureJsonData") (get $spec "valuesFrom") }}
  grafanaDatasourceRef: {name: {{ $dsName | quote }}}
  {{- end }}
  valuesFrom:
    - targetPath: secureJsonData.httpHeaderValue{{ $slot }}
      valueFrom:
        configMapKeyRef: {name: grafana-tenant-{{ $t }}, key: tenant}
    {{- if $tokens }}
    - targetPath: secureJsonData.httpHeaderValue{{ $authSlot }}
      prefix: "Bearer "
      valueFrom:
        serviceAccountToken:
          name: {{ $reader }}
          audience: {{ get $rt "audience" | toString | quote }}
          expirationSeconds: {{ get $rt "expirationSeconds" | default 3600 | int }}
    {{- end }}
{{- end }}
{{- end }}
{{- end }}
