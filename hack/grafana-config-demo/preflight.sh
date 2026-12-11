#!/usr/bin/env bash
# preflight.sh — read-only checks before switching a cluster from the current
# extension to grafana-config-operator and the bootstrap chart.
#
# Makes no change: it reads the cluster, reads Grafana through a port-forward,
# and sends one server-side dry run of a Tenant. Exit code 1 when a blocker is
# found. See README.md in this directory.

# shellcheck source=lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

VALUES=""

usage() {
	cat <<EOF
Usage: $0 --context NAME --namespace NS [--values FILE] [options]

Checks a cluster before switch-over.sh. Writes nothing.

$COMMON_USAGE
  --values FILE          the bootstrap chart values to check against the cluster
EOF
}

while [[ $# -gt 0 ]]; do
	parse_common_flag "$@"
	if [[ $USED -gt 0 ]]; then
		shift "$USED"
		continue
	fi
	case "$1" in
	--values) [[ $# -ge 2 ]] || die "--values needs a value"; VALUES=$2; shift 2 ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown flag $1" ;;
	esac
done
require_common
[[ -z $VALUES || -f $VALUES ]] || die "values file $VALUES not found"

printf 'preflight for context %s, Grafana %s/%s\n' "$CTX" "$NS" "$GRAFANA_NAME"

# --- Kubernetes (Q14) -----------------------------------------------------------

step "Kubernetes"
version_json=$(k version -o json 2>/dev/null)
server_version=$(jq -r '.serverVersion.gitVersion' <<<"$version_json")
minor=$(jq -r '.serverVersion.minor' <<<"$version_json" | tr -dc '0-9')
info "server $server_version"
if [[ -n $minor && $minor -lt 31 ]]; then
	warn "Kubernetes 1.$minor: grafana-operator v5.26's GrafanaDashboard CRD needs 1.31 or later (CEL format library)"
fi

# --- CRDs ---------------------------------------------------------------------------

step "Custom resource definitions"
check_crd() {
	local crd=$1 version=$2 need=$3 served
	served=$(k get crd "$crd" -o json 2>/dev/null |
		jq -r --arg v "$version" '.spec.versions[] | select(.name == $v and .served) | .name' || true)
	if [[ -n $served ]]; then
		ok "$crd $version"
	elif [[ $need == required ]]; then
		blocker "$crd $version is not served"
	else
		info "$crd $version is not installed ($need)"
	fi
}
check_crd grafanas.grafana.integreatly.org v1beta1 required
# The API server drops a field its CRD doesn't know: a patch of the header
# would succeed and change nothing.
headers_served=yes
if grafana_crd=$(k get crd grafanas.grafana.integreatly.org -o json 2>/dev/null); then
	headers_type=$(jq -r '.spec.versions[] | select(.name == "v1beta1")
		| .schema.openAPIV3Schema.properties.spec.properties.client.properties.headers.type // ""' <<<"$grafana_crd")
	if [[ $headers_type != object ]]; then
		headers_served=no
		blocker "the Grafana CRD has no spec.client.headers (issue #52): apply the CRDs of grafana-operator v5.26; its Helm chart doesn't update CRDs"
	fi
fi
check_crd grafanadatasources.grafana.integreatly.org v1beta1 required
check_crd grafanadashboards.grafana.integreatly.org v1beta1 required
check_crd tenants.tenantoperator.stakater.com v1beta3 required
check_crd templates.templates.v2.stakater.com v2alpha1 required
check_crd templateinstances.templates.v2.stakater.com v2alpha1 required
check_crd grafanaorganizations.grafana.stakater.com v1alpha1 "switch-over.sh installs it"

# --- Operators ----------------------------------------------------------------------

step "Operators"
deployments_json=$(k get deployments -A -o json)
image_of() {
	jq -r --arg m "$1" '.items[] | . as $d | .spec.template.spec.containers[]
		| select(.image | contains($m))
		| "\($d.metadata.namespace) \($d.metadata.name) \(.image) \($d.spec.template.spec.serviceAccountName // "default") \($d.status.availableReplicas // 0)"' <<<"$deployments_json"
}
while read -r ns name image _ avail; do
	[[ -n $ns ]] && info "grafana-operator $ns/$name $image (available: $avail)"
done < <(image_of grafana-operator)

tov2=$(image_of "$TOV2_IMAGE_MATCH" | head -1)
if [[ -z $tov2 ]]; then
	blocker "Template Operator v2 is not running"
else
	read -r tov2_ns tov2_name tov2_image tov2_sa tov2_avail <<<"$tov2"
	info "Template Operator v2 $tov2_ns/$tov2_name $tov2_image (available: $tov2_avail)"
	info "  its ServiceAccount: $tov2_ns/$tov2_sa (chart values templateOperator.namespace and .serviceAccountName)"
	tag=${tov2_image##*:}
	if [[ $tag =~ ^v0\.0\.[0-8]$ ]]; then
		blocker "Template Operator $tag predates PR #91: it puts its own finalizer on every rendered object (Q13). Run main (a07748b) or a release after v0.0.8"
	elif [[ $tag =~ ^v[0-9] ]]; then
		ok "Template Operator $tag is newer than v0.0.8"
	else
		warn "Template Operator tag '$tag': check that it contains PR #91 (main a07748b or later)"
	fi
	[[ $tov2_avail -ge 1 ]] || blocker "Template Operator v2 has no available replica"
fi

gco=$(image_of grafana-config-operator | head -1)
if [[ -n $gco ]]; then
	read -r gco_ns gco_name gco_image _ gco_avail <<<"$gco"
	info "grafana-config-operator $gco_ns/$gco_name $gco_image (available: $gco_avail)"
else
	info "grafana-config-operator is not installed (switch-over.sh installs it)"
fi

# --- The current extension ------------------------------------------------------------

step "Current extension"
ext_count=0
ext_list=$(current_extension_or_die)
while read -r ns name; do
	[[ -n $ns ]] || continue
	ext_count=$((ext_count + 1))
	csv=$(csv_of "$ns" "$name")
	replicas=$(k -n "$ns" get deployment "$name" -o jsonpath='{.spec.replicas}')
	info "$ns/$name, replicas $replicas, ${csv:+installed by OLM (CSV $csv)}${csv:-not OLM-managed}"
done <<<"$ext_list"
[[ $ext_count -gt 0 ]] || info "none running"

ext_crs='{"items":[]}'
if k get crd grafanas.telemetry.tenantoperator.stakater.com >/dev/null 2>&1; then
	ext_crs=$(k get grafanas.telemetry.tenantoperator.stakater.com -A -o json)
fi
cr_count=$(jq '.items | length' <<<"$ext_crs")
info "$cr_count current-extension Grafana resource(s)"
if [[ $cr_count -gt 1 ]]; then
	blocker "more than one current-extension resource; the switch-over handles one"
fi
if [[ $cr_count -ge 1 ]]; then
	# Every field but the client secret, which is never printed.
	jq '.items[0] | {name: .metadata.name, namespace: .metadata.namespace,
		server: .spec.server, deletionPolicy: .spec.deletionPolicy,
		sso: (.spec.sso | if .idp then .idp |= del(.clientSecret) else . end),
		tenantRoleMapping: .spec.tenantRoleMapping, scaffolding: .spec.scaffolding,
		aggregatedViews: (.spec.aggregatedViews.enabled // false)}' <<<"$ext_crs" | sed 's/^/   /'
	srv_ns=$(jq -r '.items[0].spec.server.namespace // ""' <<<"$ext_crs")
	srv_name=$(jq -r '.items[0].spec.server.name // ""' <<<"$ext_crs")
	if [[ $srv_ns != "$NS" || $srv_name != "$GRAFANA_NAME" ]]; then
		blocker "the current extension targets $srv_ns/$srv_name, not $NS/$GRAFANA_NAME"
	fi
	if [[ $(jq -r '.items[0].spec.aggregatedViews.enabled // false' <<<"$ext_crs") == true ]]; then
		warn "aggregated views are on: their organizations stay but get no mapping during the demo"
	fi

	step "Suggested chart values, from the current extension (check before use)"
	jq '.items[0].spec as $s
		| def cap: if . == null then null else (.[0:1] | ascii_upcase) + .[1:] end;
		  def pat($r): {pattern: $s.tenantRoleMapping[$r].pattern, role: ($s.tenantRoleMapping[$r].grafanaRole | cap)};
		{grafana: {name: $s.server.name},
		 scaffolding: ($s.scaffolding.mode // "OnAnnotation"),
		 sso: ({
		   onDuplicate: ($s.tenantRoleMapping.tieBreakStrategy // "highest" | cap),
		   fallbackRole: ($s.tenantRoleMapping.fallback // "deny"),
		   serverAdminGroups: ($s.tenantRoleMapping.admin.pattern // "" | split("||") | map(gsub("^\\s+|\\s+$"; "")) | map(select(. != ""))),
		   rolePatterns: {owner: pat("owner"), editor: pat("editor"), viewer: pat("viewer")},
		   clientSecretRef: {name: "grafana-oauth", key: "client-secret"}
		 } + (if $s.sso.idp then {
		   settings: ({clientId: $s.sso.idp.clientId, authUrl: $s.sso.idp.authUrl,
		              tokenUrl: $s.sso.idp.tokenUrl, apiUrl: $s.sso.idp.apiUrl, scopes: $s.sso.idp.scope}
		              | with_entries(select(.value != null and .value != ""))),
		   defaultSettings: ({emailAttributePath: $s.sso.idp.emailAttributePath,
		              loginAttributePath: $s.sso.idp.loginAttributePath, nameAttributePath: $s.sso.idp.nameAttributePath}
		              | with_entries(select(.value != null and .value != "")))} else {} end))}' <<<"$ext_crs" |
		{ if command -v yq >/dev/null; then yq -P; else cat; fi; } | sed 's/^/   /'
	sso_mode=$(jq -r '.items[0].spec.sso.mode // ""' <<<"$ext_crs")
	info "the client secret is not shown. Put it in Secret $NS/grafana-oauth, key client-secret (sso.mode is '$sso_mode')"
fi

# --- Grafana (Q14, X6) -------------------------------------------------------------------

step "Grafana"
if ! k -n "$NS" get grafanas.grafana.integreatly.org "$GRAFANA_NAME" >/dev/null 2>&1; then
	blocker "Grafana resource $NS/$GRAFANA_NAME not found"
	printf '\n%d blocker(s)\n' "$BLOCKERS"
	exit 1
fi
grafana_cr=$(k -n "$NS" get grafanas.grafana.integreatly.org "$GRAFANA_NAME" -o json)
info "adminUrl $(jq -r '.status.adminUrl // "-"' <<<"$grafana_cr"), version $(jq -r '.status.version // "-"' <<<"$grafana_cr")"
db_type=$(jq -r '.spec.config.database.type // "sqlite3"' <<<"$grafana_cr")
data_volume=$(k -n "$NS" get deployment "${GRAFANA_NAME}-deployment" -o json 2>/dev/null |
	jq -r '.spec.template.spec.volumes[]? | select(.name == "grafana-data") | keys - ["name"] | .[0]' || true)
if [[ $db_type == sqlite3 && $data_volume != persistentVolumeClaim ]]; then
	warn "Grafana keeps its database (sqlite3) on ${data_volume:-an unknown volume}: a pod restart loses every organization, user and setting. grafana-operator v5.26 restarts the Grafana pod each time it restarts itself"
else
	ok "Grafana database: $db_type, data volume: ${data_volume:-unknown}"
fi
org_pinned=$(grafana_org_pinned <<<"$grafana_cr")
if [[ $org_pinned == yes ]]; then
	ok "Grafana $NS/$GRAFANA_NAME sets spec.client.headers X-Grafana-Org-Id: \"1\""
elif [[ $headers_served == yes ]]; then
	pin='{"spec":{"client":{"headers":{"X-Grafana-Org-Id":"1"}}}}'
	printf -v fix "kubectl --context %q -n %q patch grafanas.grafana.integreatly.org %q --type merge -p '%s'" \
		"$CTX" "$NS" "$GRAFANA_NAME" "$pin"
	blocker "spec.client.headers of Grafana $NS/$GRAFANA_NAME must send X-Grafana-Org-Id: \"1\", or grafana-operator writes the upstream content into the admin user's current organization (issue #52, see the chart README). Set it where the resource comes from (Git, Helm values), or with: $fix. Remove any other spelling of the header"
fi
grafana_connect
gapi GET /api/health
if [[ $GAPI_CODE != 200 ]]; then
	blocker "Grafana /api/health: HTTP $GAPI_CODE"
	printf '\n%d blocker(s)\n' "$BLOCKERS"
	exit 1
fi
info "Grafana $(jq -r '.version' <<<"$GAPI_BODY")"
gapi GET /api/user
if [[ $GAPI_CODE == 200 && $(jq -r '.isGrafanaAdmin' <<<"$GAPI_BODY") == true ]]; then
	ok "the admin credentials work and are a server admin"
	current_org=$(jq -r '.orgId' <<<"$GAPI_BODY")
	if [[ $current_org != 1 ]]; then
		info "the admin user's current organization is $current_org: grafana-operator may have written upstream copies into it (see the chart README)"
	fi
else
	blocker "the credentials in $NS/$ADMIN_SECRET are refused or not a server admin (HTTP $GAPI_CODE)"
fi
gapi GET /api/v1/sso-settings/generic_oauth
if [[ $GAPI_CODE == 200 ]]; then
	ok "SSO settings API answers; generic_oauth source: $(jq -r '.source // "?"' <<<"$GAPI_BODY")"
else
	blocker "SSO settings API: HTTP $GAPI_CODE"
fi

# --- Tenants and organizations -------------------------------------------------------------

step "Tenants, organizations and data sources that would clash (D12)"
upstream=$(upstream_datasources)
info "upstream data sources in $NS: $(jq -r 'map("\(.name) (\(.uid))") | join(", ")' <<<"$upstream")"
tenants=$(tenant_names)
tenant_count=0
clash_total=0
for t in $tenants; do
	tenant_count=$((tenant_count + 1))
	org=$(org_id_by_name "$t")
	if [[ -z $org ]]; then
		info "tenant $t: no organization yet (the operator creates it)"
		continue
	fi
	clashes=$(clashing_datasources "$org" "$upstream")
	n=$(jq length <<<"$clashes")
	clash_total=$((clash_total + n))
	if [[ $n -gt 0 ]]; then
		info "tenant $t: organization $org; switch-over.sh renames: $(jq -r 'map("\(.name) [\(.uid)]") | join(", ")' <<<"$clashes")"
	else
		info "tenant $t: organization $org; no clash"
	fi
done
info "$tenant_count tenant(s); $clash_total data source(s) to rename"
recorded=$(renames_read)
if [[ $(jq length <<<"$recorded") -gt 0 ]]; then
	warn "configmap $NS/$RENAMES_CM already records $(jq length <<<"$recorded") rename(s): a switch-over ran before"
fi

# --- Admission for a new tenant -------------------------------------------------------------

step "A new Tenant passes admission (server-side dry run, nothing is stored)"
first=$(echo "$tenants" | head -1)
if [[ -z $first ]]; then
	warn "no Tenant to copy"
else
	k get tenants.tenantoperator.stakater.com "$first" -o json |
		jq '{apiVersion, kind, metadata: {name: "grafana-config-preflight"}, spec}' >"$WORK/tenant.json"
	if out=$(k create --dry-run=server -f "$WORK/tenant.json" 2>&1); then
		ok "a Tenant copied from $first is accepted"
	else
		warn "a Tenant copied from $first is refused: $out"
		info "  (a third tenant during the demo needs this to pass; the free tier allows two)"
	fi
fi

# --- Chart values ---------------------------------------------------------------------------

if [[ -n $VALUES ]]; then
	step "Chart values $VALUES"
	command -v yq >/dev/null || die "yq is needed to read --values"
	# The chart's own values under the given ones, as Helm merges them.
	# shellcheck disable=SC2016 # $item is yq's variable, not the shell's
	yq eval-all '. as $item ireduce ({}; . * $item)' \
		"$SCRIPT_DIR/../../charts/grafana-config-mto-bootstrap/values.yaml" "$VALUES" >"$WORK/values.yaml"
	v() { yq -r "$1 // \"\"" "$WORK/values.yaml"; }
	vg=$(v .grafana.name)
	if [[ -z $vg || $vg == "$GRAFANA_NAME" ]]; then
		ok "grafana.name"
	else
		blocker "grafana.name is $vg, not $GRAFANA_NAME"
	fi
	if [[ -n ${tov2_sa:-} ]]; then
		vsa=$(v .templateOperator.serviceAccountName)
		vns=$(v .templateOperator.namespace)
		if [[ $vsa == "$tov2_sa" && $vns == "$tov2_ns" ]]; then
			ok "templateOperator $vns/$vsa"
		else
			blocker "templateOperator is ${vns:-<default>}/${vsa:-<default>}; Template Operator runs as $tov2_ns/$tov2_sa"
		fi
	fi
	# Not v: yq's // treats false as missing, which would read "off" as "on".
	if [[ $(yq -r '.sso.enabled' "$WORK/values.yaml") != false ]]; then
		sname=$(v .sso.clientSecretRef.name)
		skey=$(v .sso.clientSecretRef.key)
		has=$(k -n "$NS" get secret "${sname:-grafana-oauth}" -o json 2>/dev/null |
			jq -r --arg k "${skey:-client-secret}" '.data | has($k)' || echo false)
		if [[ $has == true ]]; then
			ok "Secret $NS/${sname:-grafana-oauth} has key ${skey:-client-secret}"
		else
			blocker "Secret $NS/${sname:-grafana-oauth} with key ${skey:-client-secret} not found"
		fi
	fi
fi

printf '\n%d blocker(s)\n' "$BLOCKERS"
[[ $BLOCKERS -eq 0 ]]
