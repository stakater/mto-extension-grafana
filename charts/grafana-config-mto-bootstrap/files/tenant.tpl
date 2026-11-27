{{- /*
  Per-tenant gotemplate, rendered by Template Operator v2 once per Tenant
  through a child TemplateInstance the parent emits. Renders, in the Grafana's
  namespace: the tenant's GrafanaOrganization, a ConfigMap with the tenant's
  header value, and one GrafanaOrgDatasource per eligible upstream
  GrafanaDatasource. Must render on empty lists: Template Operator dry-runs
  every Template with an empty "datasources" and "test-value" as the tenant.
*/ -}}
{{- $c := .parameters.config }}
{{- $ns := $c.grafana.namespace }}
{{- $t := .parameters.tenant }}
{{- $ann := $c.annotations }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaOrganization
metadata:
  name: {{ $t }}
  namespace: {{ $ns }}
  labels: {{ dict $c.tenantLabelKey $t | toJson }}
spec:
  instanceRef: {name: {{ $c.grafana.name }}}
{{- if $c.datasources.enabled }}
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: grafana-tenant-{{ $t }}
  namespace: {{ $ns }}
  labels: {{ dict $c.tenantLabelKey $t | toJson }}
data:
  tenant: {{ $t | quote }}
{{- range $u := (default list .parameters.datasources) }}
{{- $meta := default dict $u.metadata }}
{{- $spec := default dict $u.spec }}
{{- $a := default dict $meta.annotations }}
{{- $ds := default dict $spec.datasource }}
{{- $jd := default dict $ds.jsonData }}
{{- $uid := default (get $ds "uid") (get $spec "uid") | toString }}
{{- /* Eligible: in the Grafana's namespace and opted in to cross-namespace
       import (P22, P54); with OnAnnotation, not disabled and — when the
       allow-list annotation is present — listed in it (P37). */ -}}
{{- $eligible := and (eq (get $meta "namespace" | toString) $ns) (eq (get $spec "allowCrossNamespaceImport" | toString) "true") }}
{{- if and $eligible (eq $c.scaffolding "OnAnnotation") }}
{{- if eq (get $a $ann.disabled | toString | lower) "true" }}{{ $eligible = false }}{{ end }}
{{- if hasKey $a $ann.tenant }}
{{- $listed := false }}
{{- range $x := regexSplit `[\s,]+` (get $a $ann.tenant | toString | lower | trim) -1 }}
{{- if eq $x $t }}{{ $listed = true }}{{ end }}
{{- end }}
{{- if not $listed }}{{ $eligible = false }}{{ end }}
{{- end }}
{{- end }}
{{- /* The header slot that carries the tenant (P23): no slot, no copy. */ -}}
{{- $slot := "" }}
{{- range $k, $v := $jd }}
{{- if and (hasPrefix "httpHeaderName" $k) (eq (toString $v) $c.datasources.tenantHeader) }}{{ $slot = trimPrefix "httpHeaderName" $k }}{{ end }}
{{- end }}
{{- if and $eligible $slot $uid }}
{{- $url := get $ds "url" | toString }}
{{- if and $url (eq (get $ds "type" | toString) "loki") }}
{{- /* Loki: the tenant replaces the last path segment (P24). */ -}}
{{- $p := urlParse $url }}
{{- $url = urlJoin (set $p "path" (printf "%s/%s/" (dir (clean (get $p "path" | toString))) $t)) }}
{{- end }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaOrgDatasource
metadata:
  name: {{ get $meta "name" }}-{{ $t }}
  namespace: {{ $ns }}
  labels: {{ dict $c.tenantLabelKey $t | toJson }}
spec:
  instanceRef: {name: {{ $c.grafana.name }}}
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
  valuesFrom:
    - targetPath: secureJsonData.httpHeaderValue{{ $slot }}
      valueFrom:
        configMapKeyRef: {name: grafana-tenant-{{ $t }}, key: tenant}
{{- end }}
{{- end }}
{{- end }}
