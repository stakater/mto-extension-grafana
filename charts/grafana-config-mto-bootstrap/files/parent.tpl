{{- /*
  Parent gotemplate, rendered by Template Operator v2 from the parent
  TemplateInstance, which lists every Tenant and every upstream GrafanaDashboard.
  Renders, in the Grafana's namespace: one child TemplateInstance per tenant,
  the GrafanaSSOSettings with every tenant's org mapping, and one
  GrafanaOrgDashboard per eligible upstream dashboard, and the
  GrafanaAggregatedView when aggregated views are on. Must render on empty
  lists: Template Operator dry-runs every Template with empty "tenants" and
  "dashboards".
*/ -}}
{{- $c := .parameters.config }}
{{- $ns := $c.grafana.namespace }}
{{- $label := $c.tenantLabelKey }}
{{- $ann := $c.annotations }}
{{- $tenants := list }}
{{- range $tn := (default list .parameters.tenants) }}
{{- $tenants = append $tenants (get (default dict $tn.metadata) "name" | toString) }}
{{- end }}
{{- $tenants = $tenants | sortAlpha }}

{{- /* One child instance per tenant: its organization and data sources. */ -}}
{{- range $t := $tenants }}
---
apiVersion: templates.v2.stakater.com/v2alpha1
kind: TemplateInstance
metadata:
  name: grafana-config-mto-{{ $t }}
  namespace: {{ $ns }}
  labels: {{ dict $label $t | toJson }}
spec:
  templateRef:
    name: {{ $c.tenantTemplate }}
    namespace: {{ $ns }}
  parameters:
    - name: tenant
      value: {{ $t | quote }}
    - name: datasources
      valueFrom:
        objectFieldRef:
          apiVersion: grafana.integreatly.org/v1beta1
          kind: GrafanaDatasource
          namespace: {{ $ns }}
          jsonPath: .items
{{- end }}

{{- /* Sign-in: the org mapping for every tenant (P18), and an exact
       server-admin match (P16). Patterns are translated with Sprig; any
       template syntax beyond the documented forms fails the render (X8). */ -}}
{{- if $c.sso.enabled }}
{{- $sso := $c.sso }}
{{- $entries := list }}
{{- range $t := $tenants }}
{{- range $roleName, $rp := (default dict $sso.rolePatterns) }}
{{- range $alt := splitList "||" (get $rp "pattern" | toString) }}
{{- $g := trim $alt }}
{{- $g = regexReplaceAllLiteral `\{\{-?\s*\.Tenant\s*\|\s*upper\s*-?\}\}` $g (upper $t) }}
{{- $g = regexReplaceAllLiteral `\{\{-?\s*\.Tenant\s*\|\s*lower\s*-?\}\}` $g (lower $t) }}
{{- $g = regexReplaceAllLiteral `\{\{-?\s*\.Tenant\s*-?\}\}` $g $t }}
{{- $g = regexReplaceAllLiteral `\{\{-?\s*\.Role\s*-?\}\}` $g $roleName }}
{{- if contains "{{" $g }}
{{- fail (printf "role pattern %q uses template syntax other than {{ .Tenant }}, {{ .Role }}, upper and lower" (get $rp "pattern")) }}
{{- end }}
{{- if $g }}
{{- $entries = append $entries (dict "group" $g "org" $t "role" (get $rp "role")) }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- $fallback := get (dict "deny" "None" "allow" "Viewer" "viewer" "Viewer" "editor" "Editor" "admin" "Admin") (default "deny" $sso.fallbackRole | toString | lower) }}
{{- $checks := list }}
{{- range $g := (default list $sso.serverAdminGroups) }}
{{- $checks = append $checks (printf "contains(%s[*], '%s')" $sso.attributePath $g) }}
{{- end }}
{{- $rap := printf "'%s'" (default "None" $fallback) }}
{{- if $checks }}
{{- $rap = printf "(%s) && 'GrafanaAdmin' || '%s'" (join " || " $checks) (default "None" $fallback) }}
{{- end }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaSSOSettings
metadata:
  name: {{ default "generic-oauth" $sso.name }}
  namespace: {{ $ns }}
spec:
  instanceRef: {name: {{ $c.grafana.name }}}
  provider: generic_oauth
  settings: {{ merge (deepCopy (default dict $sso.settings)) (dict "roleAttributePath" $rap) | toJson }}
  {{- with $sso.defaultSettings }}
  defaultSettings: {{ toJson . }}
  {{- end }}
  {{- with $sso.clientSecretRef }}
  secretRefs:
    clientSecret: {{ toJson . }}
  {{- end }}
  orgMapping:
    attributePath: {{ $sso.attributePath | quote }}
    onDuplicate: {{ get (dict "highest" "Highest" "lowest" "Lowest" "deny" "Deny") (default "highest" $sso.onDuplicate | toString | lower) | default "Highest" }}
    entries: {{ toJson $entries }}
{{- end }}

{{- /* Shared dashboards: one resource per eligible upstream GrafanaDashboard,
       selecting the tenants' organizations by label (P29, P37, P42, P54). */ -}}
{{- if $c.dashboards.enabled }}
{{- range $d := (default list .parameters.dashboards) }}
{{- $meta := default dict $d.metadata }}
{{- $spec := default dict $d.spec }}
{{- $a := default dict $meta.annotations }}
{{- $eligible := and (eq (get $meta "namespace" | toString) $ns) (eq (get $spec "allowCrossNamespaceImport" | toString) "true") (ne (get $a $ann.aggregateView | toString | lower) "true") }}
{{- $allowed := list }}
{{- $restricted := false }}
{{- if and $eligible (eq $c.scaffolding "OnAnnotation") }}
{{- if eq (get $a $ann.disabled | toString | lower) "true" }}{{ $eligible = false }}{{ end }}
{{- if hasKey $a $ann.tenant }}
{{- $restricted = true }}
{{- range $x := regexSplit `[\s,]+` (get $a $ann.tenant | toString | lower | trim) -1 }}
{{- if $x }}{{ $allowed = append $allowed $x }}{{ end }}
{{- end }}
{{- if not $allowed }}{{ $eligible = false }}{{ end }}
{{- end }}
{{- end }}
{{- if $eligible }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaOrgDashboard
metadata:
  name: {{ get $meta "name" }}
  namespace: {{ $ns }}
spec:
  instanceRef: {name: {{ $c.grafana.name }}}
  orgSelector:
    matchExpressions:
      - key: {{ $label | quote }}
        {{- if $restricted }}
        operator: In
        values: {{ toJson $allowed }}
        {{- else }}
        operator: Exists
        {{- end }}
  source:
    grafanaDashboardRef: {name: {{ get $meta "name" }}}
  {{- with $c.dashboards.tags }}
  tags: {{ toJson . }}
  {{- end }}
{{- end }}
{{- end }}
{{- end }}

{{- /* Aggregated views (P38–P43): one resource; the operator finds the people.
       Today's settings: everyone with a tenant gets a view, Viewer unless
       useMinTenantRole, the view becomes the current organization once. */ -}}
{{- $av := default dict $c.aggregatedViews }}
{{- if $av.enabled }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaAggregatedView
metadata:
  name: aggregated-views
  namespace: {{ $ns }}
spec:
  instanceRef: {name: {{ $c.grafana.name }}}
  orgSelector:
    matchExpressions:
      - {key: {{ $label | quote }}, operator: Exists}
  dataTenantFrom: {organizationLabel: {{ $label | quote }}}
  minimumMemberships: 1
  role: {{ if $av.useMinTenantRole }}MinimumOfMemberships{{ else }}Viewer{{ end }}
  orgFolderTitle: {{ regexReplaceAllLiteral `\{\{\s*\.Tenant\s*\}\}` (default "[{{ .Tenant }}] " $av.folderPrefix | toString) "$(org)" | quote }}
  landOnSignIn: true
  {{- if (default dict $av.unionTraceDatasource).enabled }}
  unionDatasources:
    - {type: tempo, header: {{ $c.datasources.tenantHeader | quote }}, separator: "|"}
  {{- end }}
{{- end }}
