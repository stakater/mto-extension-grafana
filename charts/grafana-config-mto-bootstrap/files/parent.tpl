{{- /*
  Parent gotemplate, rendered by Template Operator v2 from the parent
  TemplateInstance, which lists every Tenant and every upstream GrafanaDashboard.
  Renders, in the Grafana's namespace: one child TemplateInstance per tenant,
  the GrafanaSSOSettings with every tenant's org mapping, one
  GrafanaOrgDashboard per eligible upstream dashboard and one GrafanaOrgFolder
  per folder those dashboards go into, and the
  GrafanaAggregatedView when aggregated views are on. Must render on empty
  lists: Template Operator dry-runs every Template with empty "tenants",
  "dashboards" and "folders". Template Operator renders with
  missingkey=error, so every field of a cluster object (and every optional
  value) is read with get or index, which tolerate a missing key: one object
  without annotations must not stop every tenant's render.
*/ -}}
{{- $c := index .parameters "config" | default dict }}
{{- $grafana := get $c "grafana" | default dict }}
{{- $ns := get $grafana "namespace" | toString }}
{{- $label := get $c "tenantLabelKey" | toString }}
{{- $ann := get $c "annotations" | default dict }}
{{- $sso := get $c "sso" | default dict }}
{{- $dsh := get $c "dashboards" | default dict }}
{{- $av := get $c "aggregatedViews" | default dict }}
{{- /* Today's "Default" folder UID; the view puts that folder's dashboards
       straight into the tenant's top folder. */ -}}
{{- $defaultFolderUID := "org-$(orgId)-default" }}
{{- $tenants := list }}
{{- range $tn := (index .parameters "tenants" | default list) }}
{{- $name := get (get $tn "metadata" | default dict) "name" | toString }}
{{- if $name }}{{ $tenants = append $tenants $name }}{{ end }}
{{- end }}
{{- $tenants = $tenants | sortAlpha }}

{{- /* One child instance per tenant: its organization and data sources.
       Template Operator puts the instance name in a label on every object it
       makes, and a label value holds at most 63 characters: a longer name is
       cut to 56 and ends in a hash of the tenant, so it stays unique. Names
       that fit are kept as they are, so no existing instance is renamed. */ -}}
{{- range $t := $tenants }}
{{- $child := printf "grafana-config-mto-tenant-%s" $t }}
{{- if gt (len $child) 63 }}
{{- $child = printf "%s-%s" (trunc 56 $child) (sha1sum $t | trunc 6) }}
{{- end }}
---
apiVersion: templates.v2.stakater.com/v2alpha1
kind: TemplateInstance
metadata:
  name: {{ $child }}
  namespace: {{ $ns }}
  labels: {{ dict $label $t | toJson }}
spec:
  templateRef:
    name: {{ get $c "tenantTemplate" }}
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
{{- if get $sso "enabled" }}
{{- /* The current extension's role names, in any case. It writes GrafanaAdmin
       for grafanaadmin, which is no organization role: Grafana then gives
       Viewer, so Viewer is written here (P18; the chart's notes warn). A
       value the chart let through goes on as written, for the CRD to refuse. */ -}}
{{- $roleNames := dict "none" "None" "viewer" "Viewer" "editor" "Editor" "admin" "Admin" "grafanaadmin" "Viewer" }}
{{- $entries := list }}
{{- range $t := $tenants }}
{{- range $roleName, $rp := (get $sso "rolePatterns" | default dict) }}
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
{{- $role := get $rp "role" | toString }}
{{- $entries = append $entries (dict "group" $g "org" $t "role" (get $roleNames (lower $role) | default $role)) }}
{{- end }}
{{- end }}
{{- end }}
{{- end }}
{{- $fallback := get (dict "deny" "None" "allow" "Viewer" "viewer" "Viewer" "editor" "Editor" "admin" "Admin") (get $sso "fallbackRole" | default "deny" | toString | lower) }}
{{- $attributePath := get $sso "attributePath" | default "groups" | toString }}
{{- $checks := list }}
{{- range $g := (get $sso "serverAdminGroups" | default list) }}
{{- $checks = append $checks (printf "contains(%s[*], '%s')" $attributePath $g) }}
{{- end }}
{{- $rap := printf "'%s'" (default "None" $fallback) }}
{{- if $checks }}
{{- $rap = printf "(%s) && 'GrafanaAdmin' || '%s'" (join " || " $checks) (default "None" $fallback) }}
{{- end }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaSSOSettings
metadata:
  name: {{ get $sso "name" | default "generic-oauth" }}
  namespace: {{ $ns }}
spec:
  instanceRef: {name: {{ get $grafana "name" }}}
  provider: generic_oauth
  settings: {{ merge (deepCopy (get $sso "settings" | default dict)) (dict "roleAttributePath" $rap) | toJson }}
  {{- with get $sso "defaultSettings" }}
  defaultSettings: {{ toJson . }}
  {{- end }}
  {{- with get $sso "clientSecretRef" }}
  secretRefs:
    clientSecret: {{ toJson . }}
  {{- end }}
  orgMapping:
    attributePath: {{ $attributePath | quote }}
    {{- /* The chart refuses an unknown value at install; one that slips past
           goes through as written, and the CRD's enum refuses it, instead of
           becoming the most permissive choice. */}}
    {{- $od := get $sso "onDuplicate" | default "highest" | toString }}
    onDuplicate: {{ get (dict "highest" "Highest" "lowest" "Lowest" "deny" "Deny") (lower $od) | default $od | quote }}
    entries: {{ toJson $entries }}
{{- end }}

{{- /* Shared dashboards: one resource per eligible upstream GrafanaDashboard,
       selecting the tenants' organizations by label (P29, P37, P42, P54).
       Each goes into a folder, as today (P32, P33): the upstream dashboard's
       folderUID, else its folderRef when that GrafanaFolder exists, else the
       "Default" folder (today's UID org-<id>-default in each organization).
       A folder is made in the tenants its dashboards go to, with Viewer View
       and Editor Edit (P34). */ -}}
{{- if get $dsh "enabled" }}
{{- $upstreamFolders := dict }}
{{- range $f := (index .parameters "folders" | default list) }}
{{- $fm := get $f "metadata" | default dict }}
{{- if eq (get $fm "namespace" | toString) $ns }}
{{- $_ := set $upstreamFolders (get $fm "name" | toString) true }}
{{- end }}
{{- end }}
{{- $folders := dict }}
{{- $dashes := list }}
{{- range $d := (index .parameters "dashboards" | default list) }}
{{- $meta := get $d "metadata" | default dict }}
{{- $spec := get $d "spec" | default dict }}
{{- $a := get $meta "annotations" | default dict }}
{{- /* View-only: annotated "true" (trimmed, any case, as today) while
       gitOpsViewDashboards is on; otherwise placed like any other (P42). */ -}}
{{- $viewOnly := and (get $av "gitOpsViewDashboards") (eq (get $a (get $ann "aggregateView" | toString) | toString | trim | lower) "true") }}
{{- $eligible := and (get $meta "name") (eq (get $meta "namespace" | toString) $ns) (eq (get $spec "allowCrossNamespaceImport" | toString) "true") }}
{{- $allowed := list }}
{{- $restricted := false }}
{{- if and $eligible (eq (get $c "scaffolding" | toString) "OnAnnotation") }}
{{- if eq (get $a (get $ann "disabled" | toString) | toString | trim | lower) "true" }}{{ $eligible = false }}{{ end }}
{{- if hasKey $a (get $ann "tenant" | toString) }}
{{- $restricted = true }}
{{- range $x := regexSplit `[\s,]+` (get $a (get $ann "tenant" | toString) | toString | lower | trim) -1 }}
{{- if $x }}{{ $allowed = append $allowed $x }}{{ end }}
{{- end }}
{{- if not $allowed }}{{ $eligible = false }}{{ end }}
{{- end }}
{{- end }}
{{- if and $eligible $viewOnly }}
{{- $vf := get $a (get $ann "aggregateViewFolder" | toString) | toString | trim }}
{{- /* Grafana refuses a longer title, and so does the CRD. Refused, the
       resource would stop this whole instance, so the dashboard is left out:
       today too it reaches nobody, and the others are not affected. */ -}}
{{- if le (len $vf) 189 }}
{{- $dashes = append $dashes (dict "name" (get $meta "name") "restricted" $restricted "allowed" $allowed "viewFolder" ($vf | default "Platform Dashboards")) }}
{{- end }}
{{- else if $eligible }}
{{- $fuid := get $spec "folderUID" | toString }}
{{- $fref := get $spec "folderRef" | toString }}
{{- /* default-folder can't clash with folder-<name> or folder-uid-<hash>. */ -}}
{{- $folder := dict "name" "default-folder" "uid" $defaultFolderUID "title" "Default" }}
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
  instanceRef: {name: {{ get $grafana "name" }}}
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
  {{- with get $dsh "folderPermissions" }}
  permissions: {{ toJson . }}
  {{- end }}
  deletionPolicy: {{ get $dsh "deletionPolicy" | default "Delete" }}
{{- end }}
{{- range $d := $dashes }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaOrgDashboard
metadata:
  name: {{ get $d "name" }}
  namespace: {{ $ns }}
spec:
  instanceRef: {name: {{ get $grafana "name" }}}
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
  {{- if hasKey $d "viewFolder" }}
  aggregatedViewOnly: {folderTitle: {{ get $d "viewFolder" | quote }}}
  {{- else }}
  folderRef: {name: {{ get $d "folder" }}}
  {{- end }}
  {{- with get $dsh "tags" }}
  tags: {{ toJson . }}
  {{- end }}
  deletionPolicy: {{ get $dsh "deletionPolicy" | default "Delete" }}
{{- end }}
{{- end }}

{{- /* Aggregated views (P38–P43): one resource; the operator finds the people.
       Today's settings: everyone with a tenant gets a view, Viewer unless
       useMinTenantRole, the view becomes the current organization once. */ -}}
{{- if get $av "enabled" }}
---
apiVersion: grafana.stakater.com/v1alpha1
kind: GrafanaAggregatedView
metadata:
  name: aggregated-views
  namespace: {{ $ns }}
spec:
  instanceRef: {name: {{ get $grafana "name" }}}
  orgSelector:
    matchExpressions:
      - {key: {{ $label | quote }}, operator: Exists}
  dataTenantFrom: {organizationLabel: {{ $label | quote }}}
  minimumMemberships: 1
  role: {{ if get $av "useMinTenantRole" }}MinimumOfMemberships{{ else }}Viewer{{ end }}
  orgFolderTitle: {{ regexReplaceAllLiteral `\{\{\s*\.Tenant\s*\}\}` (get $av "folderPrefix" | default "[{{ .Tenant }}] " | toString) "$(org)" | quote }}
  landOnSignIn: true
  {{- /* As today: removing the feature keeps every view (P60). A leaver's
         view goes after the grace, unless it holds work made by hand (P44). */}}
  deletionPolicy: Retain
  deletionGracePeriod: {{ get $av "deletionGracePeriod" | default "5m" | toString | quote }}
  sourceDefaultFolderUID: {{ $defaultFolderUID | quote }}
  mirrorUnmanagedDashboards: {{ get $av "mirrorManualDashboards" | default false }}
  shareAuthoredDashboards: {{ get $av "shareUserDashboards" | default false }}
  {{- if get (get $av "unionTraceDatasource" | default dict) "enabled" }}
  unionDatasources:
    - {type: tempo, header: {{ get (get $c "datasources" | default dict) "tenantHeader" | toString | quote }}, separator: "|"}
  {{- end }}
{{- end }}
