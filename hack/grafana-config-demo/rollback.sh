#!/usr/bin/env bash
# rollback.sh — undo switch-over.sh and start the current extension again
# (design §6, AC-MIG-3).
#
#   1. switch the chart to deletionPolicy Retain and wait until no organization
#      has the purge finalizer, so no organization is purged; then delete the
#      parent TemplateInstance and wait until Template Operator has deleted
#      what it rendered: the data source finalizer deletes the new data sources
#      in Grafana, and organizations stay;
#   2. uninstall the chart (and the Templates it keeps) and stop the operator;
#   3. name the recorded data sources back;
#   4. start the current extension.
#
# The new data sources must be gone before the current extension starts: its
# 409 handling deletes any data source with the same name (P28). Every step is
# idempotent: run it again after a failure. See README.md.

# shellcheck source=lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/lib.sh"

OP_NS="grafana-config-operator-system"
OP_DEPLOY="grafana-config-operator-controller-manager"
PARENT="grafana-config-mto-parent"
TENANT_TEMPLATE="grafana-config-mto-tenant"
CHART="$(dirname "${BASH_SOURCE[0]}")/../../charts/grafana-config-mto-bootstrap"

usage() {
	cat <<EOF
Usage: $0 --context NAME --namespace NS [options]

$COMMON_USAGE
  --operator-namespace NS    (default: $OP_NS)
  --operator-deployment NAME (default: $OP_DEPLOY)
  --chart DIR                the bootstrap chart (default: $CHART)
EOF
}

while [[ $# -gt 0 ]]; do
	parse_common_flag "$@"
	if [[ $USED -gt 0 ]]; then
		shift "$USED"
		continue
	fi
	case "$1" in
	--operator-namespace) [[ $# -ge 2 ]] || die "--operator-namespace needs a value"; OP_NS=$2; shift 2 ;;
	--operator-deployment) [[ $# -ge 2 ]] || die "--operator-deployment needs a value"; OP_DEPLOY=$2; shift 2 ;;
	--chart) [[ $# -ge 2 ]] || die "--chart needs a value"; CHART=$2; shift 2 ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown flag $1" ;;
	esac
done
require_common
command -v helm >/dev/null || die "helm is not installed"

printf 'rollback on context %s, Grafana %s/%s%s\n' "$CTX" "$NS" "$GRAFANA_NAME" \
	"$([[ $DRY_RUN -eq 1 ]] && echo ' (dry run)')"
start=$SECONDS
TI=templateinstances.templates.v2.stakater.com
DS=grafanaorgdatasources.grafana.stakater.com

# --- 1. Remove what the chart rendered -----------------------------------------------

step "1. Delete the parent TemplateInstance and what it rendered"
if k -n "$OP_NS" get deployment "$OP_DEPLOY" >/dev/null 2>&1; then
	# The data source finalizer needs the operator running.
	if [[ $(k -n "$OP_NS" get deployment "$OP_DEPLOY" -o jsonpath='{.spec.replicas}') == 0 ]]; then
		run k -n "$OP_NS" scale deployment "$OP_DEPLOY" --replicas=1 >/dev/null
	fi
	if [[ $DRY_RUN -eq 0 ]]; then
		wait_until "the operator to be available" \
			k -n "$OP_NS" wait --for=condition=Available "deployment/$OP_DEPLOY" --timeout=5s ||
			die "the operator $OP_NS/$OP_DEPLOY is not available; its finalizers can't delete the new data sources"
	fi
elif [[ -n $(k -n "$NS" get "$DS" -o name 2>/dev/null) ]]; then
	die "GrafanaOrgDatasources exist but the operator $OP_NS/$OP_DEPLOY does not; pass --operator-namespace and --operator-deployment"
fi

# Under Delete, removing the parent would purge every tenant's organization
# after the grace: switch the release to Retain first, and wait until no
# organization carries the operator's purge finalizer.
PURGE_FINALIZER="grafana.stakater.com/finalizer"
# with_purge_finalizer prints the GrafanaOrganizations in NS that carry the
# purge finalizer. It fails when they can't be listed: a failed kubectl must
# never read as "none" (that would delete the parent under Delete).
with_purge_finalizer() {
	local out name finalizers
	out=$(k -n "$NS" get grafanaorganizations.grafana.stakater.com \
		-o jsonpath='{range .items[*]}{.metadata.name}{" "}{.metadata.finalizers}{"\n"}{end}') || return 1
	while read -r name finalizers; do
		[[ -n $name && $finalizers == *"$PURGE_FINALIZER"* ]] && echo "$name"
	done <<<"$out"
	return 0
}
no_purge_finalizer() {
	local left
	left=$(with_purge_finalizer) || return 1
	[[ -z $left ]]
}
crd_out=$(k get crd grafanaorganizations.grafana.stakater.com -o name 2>&1) || {
	[[ $crd_out == *NotFound* || $crd_out == *"not found"* ]] ||
		die "can't check the GrafanaOrganization CRD: $crd_out"
	crd_out=""
}
if [[ -z $crd_out ]]; then
	ok "the GrafanaOrganization CRD isn't installed: no organization to keep"
else
	pending=$(with_purge_finalizer) || die "can't list the GrafanaOrganizations in $NS"
	if [[ -z $pending ]]; then
		ok "no organization has the purge finalizer: every organization is kept"
	else
		helm --kube-context "$CTX" -n "$NS" status "$RELEASE" >/dev/null 2>&1 ||
			die "these organizations have the purge finalizer, but release $NS/$RELEASE isn't installed: $(echo "$pending" | tr '\n' ' ')- set their deletionPolicy to Retain first"
		[[ -f $CHART/Chart.yaml ]] || die "no chart at $CHART (--chart)"
		# The grace is set too: a release installed from an earlier chart has
		# none, and --reuse-values would then fail the chart's checks.
		run helm --kube-context "$CTX" -n "$NS" upgrade "$RELEASE" "$CHART" --reuse-values \
			--set organizations.deletionPolicy=Retain --set-string organizations.deletionGracePeriod=5m >/dev/null
		ok "release $NS/$RELEASE switched to deletionPolicy Retain (switch-over.sh installs the values file again)"
		if [[ $DRY_RUN -eq 0 ]]; then
			wait_until "every organization to drop the purge finalizer (Retain)" no_purge_finalizer ||
				die "organizations still have the purge finalizer: $(with_purge_finalizer | tr '\n' ' ')"
			ok "every organization is kept (Retain)"
		else
			ok "(dry run) would wait until no organization has the purge finalizer"
		fi
	fi
fi

run k -n "$NS" delete "$TI" "$PARENT" --ignore-not-found --wait=false >/dev/null

rendered_gone() {
	[[ -z $(k -n "$NS" get "$TI" -o name | grep "/grafana-config-mto-" || true) ]] &&
		[[ -z $(k -n "$NS" get "$DS" -o name) ]]
}
if [[ $DRY_RUN -eq 0 ]]; then
	wait_until "the child TemplateInstances and the GrafanaOrgDatasources to be gone" rendered_gone ||
		die "rendered objects are left; see: kubectl -n $NS get $TI,$DS"
fi
ok "the parent, the child instances and the GrafanaOrgDatasources are gone"

# --- 2. Uninstall the chart, stop the operator -----------------------------------------

step "2. Uninstall the chart and stop the operator"
if helm --kube-context "$CTX" -n "$NS" status "$RELEASE" >/dev/null 2>&1; then
	run helm --kube-context "$CTX" -n "$NS" uninstall "$RELEASE" >/dev/null
fi
# helm uninstall keeps the Templates (helm.sh/resource-policy: keep); nothing
# renders from them any more, so they go too.
run k -n "$NS" delete templates.templates.v2.stakater.com "$PARENT" "$TENANT_TEMPLATE" --ignore-not-found >/dev/null
ok "release $NS/$RELEASE removed"
if k -n "$OP_NS" get deployment "$OP_DEPLOY" >/dev/null 2>&1; then
	run k -n "$OP_NS" scale deployment "$OP_DEPLOY" --replicas=0 >/dev/null
	ok "operator $OP_NS/$OP_DEPLOY scaled to 0 (still installed; switch-over.sh starts it again)"
fi
for kind in grafanaorganizations grafanaorgfolders grafanaorgdashboards grafanassosettings grafanaaggregatedviews; do
	[[ $DRY_RUN -eq 0 ]] || break
	left=$(k -n "$NS" get "$kind.grafana.stakater.com" -o name 2>/dev/null || true)
	[[ -z $left ]] || warn "left in $NS (not made by the chart?): $(echo "$left" | tr '\n' ' ')"
done

# --- 3. Name the data sources back ---------------------------------------------------------

step "3. Name the current extension's data sources back"
grafana_connect
recorded=$(renames_read)
while read -r row; do
	[[ -n $row ]] || continue
	org=$(jq -r .orgId <<<"$row")
	uid=$(jq -r .uid <<<"$row")
	name=$(jq -r .name <<<"$row")
	gapi GET /api/datasources "$org"
	[[ $GAPI_CODE == 200 ]] || die "listing data sources in organization $org: HTTP $GAPI_CODE"
	other=$(jq -r --arg n "$name" --arg u "$uid" '[.[] | select(.name == $n and .uid != $u) | .uid] | join(",")' <<<"$GAPI_BODY")
	[[ -z $other ]] || die "organization $org still has data source(s) $other named \"$name\"; the current extension would delete them (P28)"
	current=$(jq -r --arg u "$uid" '.[] | select(.uid == $u) | .name' <<<"$GAPI_BODY")
	if [[ -z $current ]]; then
		warn "organization $org: data source $uid is gone; nothing to name back"
	elif [[ $current == "$name" ]]; then
		ok "organization $org: $uid is already \"$name\""
	else
		rename_datasource "$org" "$uid" "$name"
		ok "organization $org: $uid \"$current\" → \"$name\""
	fi
done < <(jq -c '.[]' <<<"$recorded")
run k -n "$NS" delete configmap "$RENAMES_CM" --ignore-not-found >/dev/null
ok "record $NS/$RENAMES_CM removed"

# --- 4. Start the current extension -----------------------------------------------------------

step "4. Start the current extension"
start_current_extension
printf '\nrollback finished in %ss\n' "$((SECONDS - start))"
