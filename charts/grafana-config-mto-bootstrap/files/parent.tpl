{{- /*
  Parent gotemplate, rendered by Template Operator v2 from the parent
  TemplateInstance, which lists every Tenant and every upstream GrafanaDashboard.
  Renders, in the Grafana's namespace: one child TemplateInstance per tenant,
  the GrafanaSSOSettings with every tenant's org mapping, one
  GrafanaOrgDashboard per eligible upstream dashboard and one GrafanaOrgFolder
  per folder those dashboards go into, and the
  GrafanaAggregatedView when aggregated views are on. Must render on empty
  lists: Template Operator dry-runs every Template with empty "tenants",
  "dashboards" and "folders".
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
       selecting the tenants' organizations by label (P29, P37, P42, P54).
       Each goes into a folder, as today (P32, P33): the upstream dashboard's
       folderUID, else its folderRef when that GrafanaFolder exists, else the
       "Default" folder (today's UID org-<id>-default in each organization).
       A folder is made in the tenants its dashboards go to, with Viewer View
       and Editor Edit (P34). */ -}}
{{- if $c.dashboards.enabled }}
{{- $upstreamFolders := dict }}
{{- range $f := (default list (index .parameters "folders")) }}
{{- $fm := default dict $f.metadata }}
{{- if eq (get $fm "namespace" | toString) $ns }}
{{- $_ := set $upstreamFolders (get $fm "name" | toString) true }}
{{- end }}
{{- end }}
{{- $folders := dict }}
{{- $dashes := list }}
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
{{- $fuid := get $spec "folderUID" | toString }}
{{- $fref := get $spec "folderRef" | toString }}
{{- $folder := dict "name" "folder-default" "uid" "org-$(orgId)-default" "title" "Default" }}
{{- if $fuid }}
{{- $folder = dict "name" (printf "folder-uid-%s" (sha1sum $fuid | trunc 12)) "fromOrg1" $fuid }}
{{- else if and $fref (hasKey $upstreamFolders $fref) }}
{{- $folder = dict "name" (printf "folder-%s" $fref) "ref" $fref }}
{{- end }}
{{- $fname := get $folder "name" }}
{{- if not (hasKey $folders $fname) }}
{{- $_ := set $folder "all" false }}
{{- $_ := set $folder "tenants" list }}
{{- $_ := set $folders $fname $folder }}
{{- end }}
{{- $entry := get $folders $fname }}
{{- if $restricted }}
{{- $_ := set $entry "tenants" (concat (get $entry "tenants") $allowed | uniq | sortAlpha) }}
{{- else }}
{{- $_ := set $entry "all" true }}
{{- end }}
{{- $dashes = append $dashes (dict "name" (get $meta "name") "restricted" $restricted "allowed" $allowed "folder" $fname) }}
{{- end }}
{{- end }}
{{- range $fname := keys $folders | sortAlpha }}
{{- $f := get $folders $fname }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaOrgFolder
metadata:
  name: {{ $fname }}
  namespace: {{ $ns }}
spec:
  instanceRef: {name: {{ $c.grafana.name }}}
  orgSelector:
    matchExpressions:
      - key: {{ $label | quote }}
        {{- if get $f "all" }}
        operator: Exists
        {{- else }}
        operator: In
        values: {{ toJson (get $f "tenants") }}
        {{- end }}
  {{- if hasKey $f "ref" }}
  source:
    grafanaFolderRef: {name: {{ get $f "ref" }}}
  {{- else if hasKey $f "fromOrg1" }}
  source:
    defaultOrgFolderUID: {{ get $f "fromOrg1" | quote }}
  {{- else }}
  uid: {{ get $f "uid" | quote }}
  title: {{ get $f "title" | quote }}
  {{- end }}
  {{- with $c.dashboards.folderPermissions }}
  permissions: {{ toJson . }}
  {{- end }}
{{- end }}
{{- range $d := $dashes }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaOrgDashboard
metadata:
  name: {{ get $d "name" }}
  namespace: {{ $ns }}
spec:
  instanceRef: {name: {{ $c.grafana.name }}}
  orgSelector:
    matchExpressions:
      - key: {{ $label | quote }}
        {{- if get $d "restricted" }}
        operator: In
        values: {{ toJson (get $d "allowed") }}
        {{- else }}
        operator: Exists
        {{- end }}
  source:
    grafanaDashboardRef: {name: {{ get $d "name" }}}
  folderRef: {name: {{ get $d "folder" }}}
  {{- with $c.dashboards.tags }}
  tags: {{ toJson . }}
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
