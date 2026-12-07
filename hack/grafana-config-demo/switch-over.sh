#!/usr/bin/env bash
# switch-over.sh — move a cluster from the current extension to
# grafana-config-operator and the bootstrap chart (design §6, D12).
#
#   1. stop the current extension;
#   2. rename the data sources it made that would clash on name, and record
#      them in a ConfigMap, so rollback.sh can name them back;
#   3. install the operator from its install manifest;
#   4. install the bootstrap chart and wait until everything is Ready.
#
# Every step is idempotent: run it again after a failure. See README.md.

# shellcheck source=lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

OPERATOR_MANIFEST=""
VALUES=""
CHART="$SCRIPT_DIR/../../charts/grafana-config-mto-bootstrap"

usage() {
	cat <<EOF
Usage: $0 --context NAME --namespace NS --operator-manifest FILE --values FILE [options]

$COMMON_USAGE
  --operator-manifest FILE  grafana-config-operator's install manifest
                            (make build-installer IMG=... writes dist/install.yaml)
  --values FILE             the bootstrap chart values
  --chart DIR               the bootstrap chart (default: charts/grafana-config-mto-bootstrap)
EOF
}

while [[ $# -gt 0 ]]; do
	parse_common_flag "$@"
	if [[ $USED -gt 0 ]]; then
		shift "$USED"
		continue
	fi
	case "$1" in
	--operator-manifest) [[ $# -ge 2 ]] || die "--operator-manifest needs a value"; OPERATOR_MANIFEST=$2; shift 2 ;;
	--values) [[ $# -ge 2 ]] || die "--values needs a value"; VALUES=$2; shift 2 ;;
	--chart) [[ $# -ge 2 ]] || die "--chart needs a value"; CHART=$2; shift 2 ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown flag $1" ;;
	esac
done
require_common
[[ -f $OPERATOR_MANIFEST ]] || die "--operator-manifest FILE is required"
[[ -f $VALUES ]] || die "--values FILE is required"
[[ -f $CHART/Chart.yaml ]] || die "no chart at $CHART"
command -v helm >/dev/null || die "helm is not installed"
command -v yq >/dev/null || die "yq is not installed"

op_ns=$(yq -r 'select(.kind == "Deployment") | .metadata.namespace' "$OPERATOR_MANIFEST" | head -1)
op_deploy=$(yq -r 'select(.kind == "Deployment") | .metadata.name' "$OPERATOR_MANIFEST" | head -1)
[[ -n $op_ns && -n $op_deploy ]] || die "no Deployment in $OPERATOR_MANIFEST"

printf 'switch-over on context %s, Grafana %s/%s%s\n' "$CTX" "$NS" "$GRAFANA_NAME" \
	"$([[ $DRY_RUN -eq 1 ]] && echo ' (dry run)')"
start=$SECONDS

# --- 1. Stop the current extension ------------------------------------------------

step "1. Stop the current extension"
stop_current_extension

# --- 2. Rename the clashing data sources -------------------------------------------

step "2. Rename the current extension's data sources that clash on name (D12)"
grafana_connect
upstream=$(upstream_datasources)
recorded=$(renames_read)
for t in $(tenant_names); do
	org=$(org_id_by_name "$t")
	[[ -n $org ]] || continue
	clashes=$(clashing_datasources "$org" "$upstream")
	while read -r row; do
		[[ -n $row ]] || continue
		uid=$(jq -r .uid <<<"$row")
		name=$(jq -r .name <<<"$row")
		# Record first: a rename that is not recorded can't be undone by rollback.sh.
		recorded=$(jq -c --argjson r "$row" 'map(select(.orgId != $r.orgId or .uid != $r.uid)) + [$r]' <<<"$recorded")
		renames_write "$recorded"
		rename_datasource "$org" "$uid" "$name$OLD_SUFFIX"
		ok "tenant $t, organization $org: $uid \"$name\" → \"$name$OLD_SUFFIX\""
	done < <(jq -c '.[]' <<<"$clashes")
done
ok "$(jq length <<<"$recorded") rename(s) recorded in configmap $NS/$RENAMES_CM"

# --- 3. Install the operator ----------------------------------------------------------

step "3. Install grafana-config-operator"
run k apply --server-side --force-conflicts -f "$OPERATOR_MANIFEST" >/dev/null
if [[ $DRY_RUN -eq 0 ]]; then
	wait_until "the operator to be available" \
		k -n "$op_ns" wait --for=condition=Available "deployment/$op_deploy" --timeout=5s ||
		die "deployment $op_ns/$op_deploy is not available"
fi
ok "$op_ns/$op_deploy available"

# --- 4. Install the chart -----------------------------------------------------------------

step "4. Install the bootstrap chart"
run helm --kube-context "$CTX" upgrade --install "$RELEASE" "$CHART" -n "$NS" -f "$VALUES" >/dev/null
ok "release $NS/$RELEASE"
if [[ $DRY_RUN -eq 1 ]]; then
	printf '\ndry run: nothing was changed\n'
	exit 0
fi

KINDS="grafanaorganizations.grafana.stakater.com grafanaorgdatasources.grafana.stakater.com grafanaorgfolders.grafana.stakater.com grafanaorgdashboards.grafana.stakater.com grafanassosettings.grafana.stakater.com grafanaaggregatedviews.grafana.stakater.com"

# all_ready succeeds when there is one GrafanaOrganization per Tenant and every
# resource of the operator's kinds in the namespace is Ready.
all_ready() {
	local want have kind
	want=$(tenant_names | wc -l | tr -d ' ')
	have=$(k -n "$NS" get grafanaorganizations.grafana.stakater.com -o name | wc -l | tr -d ' ')
	[[ $have -ge $want ]] || return 1
	for kind in $KINDS; do
		k -n "$NS" get "$kind" -o json | jq -e '[.items[]
			| (.status.conditions // [] | map(select(.type == "Ready"))[0].status) == "True"] | all' >/dev/null ||
			return 1
	done
}
if ! wait_until "every resource to be Ready" all_ready; then
	warn "not everything is Ready; the table below shows what is not"
fi

step "Result"
for kind in $KINDS; do
	k -n "$NS" get "$kind" 2>/dev/null | sed 's/^/   /'
done
gapi GET /api/v1/sso-settings/generic_oauth
info "org_mapping entries in Grafana: $(jq -r '[.settings.orgMapping // "" | scan("[^ ,]+")] | length' <<<"$GAPI_BODY")"
printf '\nswitch-over finished in %ss\n' "$((SECONDS - start))"
all_ready
