#!/usr/bin/env bash
# scenarios.sh — live checks of the aggregated views on the kind demo, beyond
# check.sh: isolation through every mirror, what a Viewer can't do, ClickOps
# on mirrors, hand-made content, changes upstream, churn, and the upstream
# content staying in the main organization when the admin switches (issue #52).
# Every scenario puts back what it changed. Exit code 1 when anything differs.
#
#   ./scenarios.sh                 every scenario that leaves Grafana running
#   ./scenarios.sh clickops churn  only those
#   ./scenarios.sh --disruptive    also membership, restarts and deleting the
#                                  GrafanaAggregatedView
#
# Scenarios: isolation viewer clickops handmade sources folders churn pin; disruptive:
# membership restart-operator restart-grafana view-resource.

# shellcheck source-path=SCRIPTDIR
# shellcheck source=../lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"

KIND_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CTX=kind-grafana-demo
NS=observability
G=http://localhost:3000
GF_URL=$G
DEMO_PASSWORD="${DEMO_PASSWORD:-demo}"
OPERATOR_NS=grafana-config-operator-system
OPERATOR_DEPLOY=grafana-config-operator-controller-manager
# Converging takes one poll (10 s) plus the pass; a sign-in removes the view
# membership until the next poll.
TIMEOUT=60
CHURN_SECONDS="${CHURN_SECONDS:-60}"

SAFE="isolation viewer clickops handmade sources folders churn pin"
DISRUPTIVE="membership restart-operator restart-grafana view-resource"
selected=""
for arg in "$@"; do
	case $arg in
	--disruptive) selected="$SAFE $DISRUPTIVE" ;;
	-h | --help)
		sed -n '2,15p' "$0"
		exit 0
		;;
	*) selected="$selected $arg" ;;
	esac
done
selected=${selected:-$SAFE}

secret_json=$(k -n "$NS" get secret grafana-admin-credentials -o json)
GF_USER=$(jq -r '.data.GF_SECURITY_ADMIN_USER' <<<"$secret_json" | base64 --decode)
GF_PASS=$(jq -r '.data.GF_SECURITY_ADMIN_PASSWORD' <<<"$secret_json" | base64 --decode)
secret_json=""

# --- Grafana as the admin and as a demo user ------------------------------------

# ga METHOD PATH [ORG] [BODY] prints the admin call's body.
ga() {
	gapi "$@"
	printf '%s' "$GAPI_BODY"
}

signin_once() {
	local jar="$WORK/jar-$1" form final
	rm -f "$jar"
	form=$(curl -s -L -c "$jar" -b "$jar" -o /dev/null -w '%{url_effective}' "$G/login/generic_oauth")
	[[ $form == *"/dex/auth/local"* ]] || return 1
	final=$(curl -s -L -c "$jar" -b "$jar" -o /dev/null -w '%{url_effective}' \
		--data-urlencode "login=$1" --data-urlencode "password=$DEMO_PASSWORD" "$form")
	[[ $final == "$G/" || $final == "$G/?"* ]]
}

# signin EMAIL retries: just after groups.sh restarts Dex, the first sign-in
# can fail.
signin() {
	local try
	for try in 1 2 3 4 5 6 7 8 9 10; do
		signin_once "$1" && return 0
		sleep 3
	done
	return 1
}

# as_code EMAIL METHOD PATH [BODY] prints the HTTP status of the user's call.
as_code() {
	local jar="$WORK/jar-$1"
	local args=(-s -o /dev/null -w '%{http_code}' -b "$jar" -c "$jar" -X "$2")
	[[ -n ${4:-} ]] && args+=(-H 'Content-Type: application/json' --data-binary "$4")
	curl "${args[@]}" "$G$3"
}

# --- What a view holds ------------------------------------------------------------

view_id() {
	org_id_by_name "Aggregate View — $1"
}
ds_uid() { ga GET /api/datasources "$1" | jq -r --arg n "$2" '.[] | select(.name == $n) | .uid'; }
folder_uid() { ga GET '/api/search?type=dash-folder' "$1" | jq -r --arg t "$2" '.[] | select(.title == $t) | .uid'; }
dash_uid() {
	ga GET '/api/search?type=dash-db' "$1" |
		jq -r --arg t "$2" --arg f "$3" '.[] | select(.title == $t and .folderUid == $f) | .uid'
}
ds_exists() { gapi GET "/api/datasources/uid/$2" "$1" && [[ $GAPI_CODE == 200 ]]; }
ds_missing() { gapi GET "/api/datasources/uid/$2" "$1" && [[ $GAPI_CODE == 404 ]]; }
ds_url_is() { [[ $(ga GET "/api/datasources/uid/$2" "$1" | jq -r .url) == "$3" ]]; }
dash_exists() { gapi GET "/api/dashboards/uid/$2" "$1" && [[ $GAPI_CODE == 200 ]]; }
dash_missing() { gapi GET "/api/dashboards/uid/$2" "$1" && [[ $GAPI_CODE == 404 ]]; }
dash_folder_is() { [[ $(ga GET "/api/dashboards/uid/$2" "$1" | jq -r '.meta.folderUid // ""') == "$3" ]]; }
dash_title_is() { [[ $(ga GET "/api/dashboards/uid/$2" "$1" | jq -r .dashboard.title) == "$3" ]]; }
folder_title_is() { [[ $(ga GET "/api/folders/$2" "$1" | jq -r .title) == "$3" ]]; }
search_count_is() { [[ $(ga GET "/api/search?type=dash-db&query=$2" "$1" | jq length) == "$3" ]]; }

# loki_tenants ORG UID prints the tenants whose lines the data source returns.
loki_tenants() {
	ga POST /api/ds/query "$1" "$(jq -cn --arg uid "$2" '{from: "now-5m", to: "now", queries: [{refId: "A",
		datasource: {type: "loki", uid: $uid}, expr: "{app=~\".+\"}", queryType: "range", maxLines: 200}]}')" |
		jq -r '[.. | strings | (capture("tenant=(?<t>[a-z0-9-]+)"; "g") | .t)?] | unique | join(",")'
}

# tempo_services ORG UID prints the services whose traces of the last minute
# the data source finds.
tempo_services() {
	local now
	now=$(date +%s)
	ga GET "/api/datasources/proxy/uid/$2/api/search?limit=1000&start=$((now - 60))&end=$now" "$1" |
		jq -r '[.traces[]?.rootServiceName] | unique | join(",")'
}

# converge DESCRIPTION CMD... waits for CMD and reports how long it took.
converge() {
	local what=$1 start=$SECONDS
	shift
	if wait_until "$what" "$@"; then
		ok "$what ($((SECONDS - start)) s)"
	else
		blocker "$what: not within $TIMEOUT s"
	fi
}

expect() {
	local what=$1 got=$2 want=$3
	if [[ $got == "$want" ]]; then
		ok "$what: $got"
	else
		blocker "$what: got [$got], expected [$want]"
	fi
}

ELI=eli@demo.local
BOB=bob@demo.local
service_of() {
	case $1 in
	team-a) echo payments ;;
	team-b) echo shipping ;;
	team-c) echo billing ;;
	esac
}

# --- Scenarios ----------------------------------------------------------------------

scenario_isolation() {
	step "Isolation: each mirror reads only its tenant"
	local email view tenant uid
	for email in $ELI $BOB; do
		view=$(view_id "$email")
		[[ -n $view ]] || {
			blocker "$email has no view"
			continue
		}
		for tenant in team-a team-b team-c; do
			uid=$(ds_uid "$view" "Loki ($tenant)")
			[[ -n $uid ]] || continue
			expect "$email's view, Loki ($tenant)" "$(loki_tenants "$view" "$uid")" "$tenant"
			uid=$(ds_uid "$view" "Tempo ($tenant)")
			expect "$email's view, Tempo ($tenant)" "$(tempo_services "$view" "$uid")" "$(service_of "$tenant")"
		done
	done
	view=$(view_id $ELI)
	expect "$ELI's view, Tempo (all tenants)" "$(tempo_services "$view" "$(ds_uid "$view" "Tempo (all tenants)")")" \
		"payments,shipping"
	expect "$BOB's view, union data sources" "$(ds_uid "$(view_id $BOB)" "Tempo (all tenants)")" ""
}

scenario_viewer() {
	step "A Viewer can't change their view"
	local view
	view=$(view_id $ELI)
	signin $ELI || {
		blocker "$ELI could not sign in"
		return
	}
	viewer_again() { [[ $(as_code $ELI POST "/api/user/using/$view") == 200 ]]; }
	converge "$ELI back in her view after the sign-in" viewer_again
	expect "create a dashboard" "$(as_code $ELI POST /api/dashboards/db '{"dashboard":{"title":"try"}}')" 403
	expect "delete a mirror dashboard" \
		"$(as_code $ELI DELETE "/api/dashboards/uid/$(dash_uid "$view" "Shop logs" "$(folder_uid "$view" "[team-a]")")")" 403
	expect "create a data source" \
		"$(as_code $ELI POST /api/datasources '{"name":"x","type":"loki","url":"http://x","access":"proxy"}')" 403
	expect "delete a mirror data source" \
		"$(as_code $ELI DELETE "/api/datasources/uid/$(ds_uid "$view" "Loki (team-a)")")" 403
	expect "create a folder" "$(as_code $ELI POST /api/folders '{"title":"try"}')" 403
	local secure
	secure=$(curl -s -b "$WORK/jar-$ELI" "$G/api/datasources/uid/$(ds_uid "$view" "Tempo (all tenants)")")
	expect "the union's header value in what she reads" "$(grep -c 'team-a|team-b' <<<"$secure" || true)" 0
}

scenario_clickops() {
	step "ClickOps on mirrors in $ELI's view (as the admin)"
	local view a b uid body url
	view=$(view_id $ELI)
	a=$(folder_uid "$view" "[team-a]")
	b=$(folder_uid "$view" "[team-b]")

	uid=$(ds_uid "$view" "Loki (team-b)")
	if [[ -z $view || -z $uid ]]; then
		blocker "no Loki (team-b) in $ELI's view (organization '${view}') to delete"
	else
		gapi DELETE "/api/datasources/uid/$uid" "$view"
		expect "deleting $uid" "$GAPI_CODE" 200
		converge "a deleted mirror data source comes back" ds_exists "$view" "$uid"
	fi

	uid=$(ds_uid "$view" "Loki (team-a)")
	url=$(ga GET "/api/datasources/uid/$uid" "$view" | jq -r .url)
	body=$(ga GET "/api/datasources/uid/$uid" "$view" | jq -c '.url = "http://changed.example/"')
	gapi PUT "/api/datasources/uid/$uid" "$view" "$body"
	converge "a changed mirror data source URL is put back" ds_url_is "$view" "$uid" "$url"

	uid=$(dash_uid "$view" "Shop logs" "$a")
	gapi DELETE "/api/dashboards/uid/$uid" "$view"
	converge "a deleted mirror dashboard comes back" dash_exists "$view" "$uid"

	uid=$(dash_uid "$view" "Traces" "$b")
	body=$(ga GET "/api/dashboards/uid/$uid" "$view" | jq -c '{dashboard, folderUid: "", overwrite: true}')
	gapi POST /api/dashboards/db "$view" "$body"
	converge "a mirror dashboard moved to General goes back to [team-b]" dash_folder_is "$view" "$uid" "$b"

	body=$(ga GET "/api/folders/$a" "$view" | jq -c '{title: "renamed by hand", version}')
	gapi PUT "/api/folders/$a" "$view" "$body"
	converge "a renamed mirror folder gets its title back" folder_title_is "$view" "$a" "[team-a]"

	# An edited mirror dashboard stays edited until its source changes or the
	# operator restarts, as the current extension does: pushing an unchanged
	# dashboard would reload every viewer's browser.
	uid=$(dash_uid "$view" "Traces" "$a")
	body=$(ga GET "/api/dashboards/uid/$uid" "$view" | jq -c '{dashboard: (.dashboard | .title = "Traces (edited)"),
		folderUid: .meta.folderUid, overwrite: true}')
	gapi POST /api/dashboards/db "$view" "$body"
	sleep 25
	if dash_title_is "$view" "$uid" "Traces (edited)"; then
		ok "an edited mirror dashboard stays edited (until the source changes or a restart)"
	else
		warn "an edited mirror dashboard was put back"
	fi
	gapi DELETE "/api/dashboards/uid/$uid" "$view"
	converge "deleting the edited one brings the source's version back" dash_title_is "$view" "$uid" "Traces"
}

# org_id NAME prints an organization's ID.
org_id() { ga GET /api/orgs | jq -r --arg n "$1" '.[] | select(.name == $n) | .id'; }
folder_dashboards_are() { [[ $(ga GET "/api/search?type=dash-db&folderUIDs=$2" "$1" | jq -r '[.[].title] | sort | join(",")') == "$3" ]]; }

scenario_folders() {
	step "Folders in tenant organizations: changes in Grafana and upstream"
	local a shop v
	a=$(org_id team-a)
	shop=$(k -n "$NS" get grafanaorgfolders.grafana.stakater.com folder-shop -o jsonpath='{.status.uid}')
	if [[ -z $a || -z $shop ]]; then
		blocker "no team-a organization ($a) or Shop folder ($shop)"
		return
	fi
	v=$(ga GET "/api/folders/$shop" "$a" | jq -r .version)
	gapi PUT "/api/folders/$shop" "$a" "{\"title\":\"renamed by hand\",\"version\":$v}"
	converge "a folder renamed by hand gets its title back" folder_title_is "$a" "$shop" "Shop"
	gapi DELETE "/api/folders/$shop" "$a"
	expect "deleting Shop by hand (its dashboards go with it)" "$GAPI_CODE" 200
	converge "the folder comes back" folder_title_is "$a" "$shop" "Shop"
	converge "its dashboards come back into it" folder_dashboards_are "$a" "$shop" "Shop logs,Traces"
	k -n "$NS" patch grafanafolders.grafana.integreatly.org shop --type merge -p '{"spec":{"title":"Shop v2"}}' >/dev/null
	converge "an upstream rename reaches the tenant folder" folder_title_is "$a" "$shop" "Shop v2"
	k -n "$NS" patch grafanafolders.grafana.integreatly.org shop --type merge -p '{"spec":{"title":"Shop"}}' >/dev/null
	converge "and the old title comes back" folder_title_is "$a" "$shop" "Shop"
}

scenario_handmade() {
	step "Dashboards made by hand in a view stay"
	local view b
	view=$(view_id $ELI)
	b=$(folder_uid "$view" "[team-b]")
	gapi POST /api/dashboards/db "$view" "$(jq -cn --arg f "$b" '{dashboard: {uid: "scenario-in-b", title: "Made by hand in team-b"},
		folderUid: $f}')"
	gapi POST /api/dashboards/db "$view" '{"dashboard":{"uid":"scenario-general","title":"Made by hand in General"}}'
	info "waiting three polls"
	sleep 35
	dash_exists "$view" scenario-in-b && ok "one in a mirror folder stays" || blocker "the one in [team-b] is gone"
	dash_exists "$view" scenario-general && ok "one in General stays" || blocker "the one in General is gone"
	gapi DELETE /api/dashboards/uid/scenario-in-b "$view"
	gapi DELETE /api/dashboards/uid/scenario-general "$view"
}

scenario_sources() {
	step "Changes upstream reach the views"
	local view bob mirror
	view=$(view_id $ELI)
	bob=$(view_id $BOB)
	dashboard_yaml() {
		cat <<EOF
apiVersion: grafana.integreatly.org/v1beta1
kind: GrafanaDashboard
metadata:
  name: scenario-refunds
  namespace: $NS
  annotations:
    mto.grafana/tenant: team-a
spec:
  allowCrossNamespaceImport: true
  instanceSelector:
    matchLabels:
      dashboards: grafana
  json: |
    {"uid": "scenario-refunds", "title": "$1", "panels": [{"type": "logs", "title": "Refunds",
      "gridPos": {"x": 0, "y": 0, "w": 24, "h": 8}, "datasource": {"type": "loki", "uid": "loki"},
      "targets": [{"refId": "A", "datasource": {"type": "loki", "uid": "loki"}, "expr": "{app=\"payments\"}"}]}]}
EOF
	}
	dashboard_yaml "Refunds" | k apply -f - >/dev/null
	converge "a new team-a dashboard reaches $ELI's view" search_count_is "$view" "Refunds" 1
	mirror=$(ga GET '/api/search?type=dash-db&query=Refunds' "$view" | jq -r '.[0].uid')
	expect "its data source references" \
		"$(ga GET "/api/dashboards/uid/$mirror" "$view" | jq -r '[.. | objects | select(has("uid") and .type == "loki") | .uid] | unique | join(",")')" \
		"$(ds_uid "$view" "Loki (team-a)")"
	expect "in $BOB's view" "$(ga GET '/api/search?type=dash-db&query=Refunds' "$bob" | jq length)" 0
	dashboard_yaml "Refunds v2" | k apply -f - >/dev/null
	converge "a new title reaches the mirror" dash_title_is "$view" "$mirror" "Refunds v2"
	k -n "$NS" delete grafanadashboard scenario-refunds >/dev/null
	converge "a deleted upstream dashboard leaves the view" dash_missing "$view" "$mirror"
	# The tenant organization keeps its copy until deletionPolicy reaches
	# dashboards (parity P58).
	local team_a
	team_a=$(org_id_by_name team-a)
	if dash_exists "$team_a" scenario-refunds; then
		warn "the copy in organization team-a stays (deletionPolicy for dashboards is not built yet); removed by hand"
		gapi DELETE /api/dashboards/uid/scenario-refunds "$team_a"
	fi

	cat <<EOF | k apply -f - >/dev/null
apiVersion: grafana.integreatly.org/v1beta1
kind: GrafanaDatasource
metadata:
  name: scenario-audit
  namespace: $NS
  annotations:
    mto.grafana/tenant: team-a
spec:
  allowCrossNamespaceImport: true
  instanceSelector:
    matchLabels:
      dashboards: grafana
  datasource:
    access: proxy
    jsonData:
      httpHeaderName1: X-Scope-OrgID
    name: Audit
    type: loki
    uid: scenario-audit
    url: http://loki-gateway.observability.svc/api/logs/v1/application/
EOF
	audit_in_view() { [[ -n $(ds_uid "$view" "Audit (team-a)") ]]; }
	converge "a new team-a data source reaches $ELI's view" audit_in_view
	mirror=$(ds_uid "$view" "Audit (team-a)")
	expect "it reads" "$(loki_tenants "$view" "$mirror")" "team-a"
	k -n "$NS" delete grafanadatasource scenario-audit >/dev/null
	converge "a deleted upstream data source leaves the view" ds_missing "$view" "$mirror"
}

# versions ORG prints "kind/uid version" for each mirror in the organization.
versions() {
	local o=$1 u
	for u in $(ga GET '/api/search?type=dash-db' "$o" | jq -r '.[] | select(.uid | startswith("m-")) | .uid'); do
		echo "dashboard/$o/$u $(ga GET "/api/dashboards/uid/$u" "$o" | jq -r .dashboard.version)"
	done
	for u in $(ga GET '/api/search?type=dash-folder' "$o" | jq -r '.[] | select(.uid | startswith("m-f-")) | .uid'); do
		echo "folder/$o/$u $(ga GET "/api/folders/$u" "$o" | jq -r .version)"
	done
	# The list leaves the version out.
	for u in $(ga GET /api/datasources "$o" | jq -r '.[] | select(.uid | startswith("m-")) | .uid'); do
		echo "datasource/$o/$u $(ga GET "/api/datasources/uid/$u" "$o" | jq -r .version)"
	done
}
all_versions() {
	local email view
	for email in $ELI $BOB carol@demo.local; do
		view=$(view_id "$email")
		if [[ -n $view ]]; then
			versions "$view"
		fi
	done | sort
}

scenario_churn() {
	step "No churn: nothing is pushed again in $CHURN_SECONDS quiet seconds"
	all_versions >"$WORK/before"
	sleep "$CHURN_SECONDS"
	all_versions >"$WORK/after"
	local changed writes
	changed=$(join "$WORK/before" "$WORK/after" | awk '$1 !~ /^datasource/ && $2 != $3 {print $1 " " $2 "->" $3}')
	[[ -z $changed ]] && ok "no mirror dashboard or folder changed" || blocker "pushed again: $changed"
	writes=$(join "$WORK/before" "$WORK/after" | awk '$1 ~ /^datasource/ {n++; d += $3 - $2} END {printf "%.1f", n ? d / n : 0}')
	info "each mirror data source was written $writes times (written every poll, as today)"
	local errors logs
	if ! logs=$(k -n "$OPERATOR_NS" logs "deploy/$OPERATOR_DEPLOY" --since="$((CHURN_SECONDS + 5))s"); then
		blocker "reading the operator's log failed"
		return
	fi
	# The operator logs in console format (zap's development mode): the level
	# is a tab-separated ERROR field. "level":"error" covers --zap-encoder=json.
	errors=$(grep -cE $'\tERROR\t|"level":"error"' <<<"$logs" || true)
	expect "operator errors in the window" "$errors" 0
}

scenario_membership() {
	step "Leaving a tenant empties that part of the view; coming back fills it"
	local view groups
	view=$(view_id $ELI)
	groups=$(k -n "$NS" get secret dex-config -o jsonpath='{.data.config\.yaml}' | base64 --decode |
		yq '.staticPasswords[] | select(.email == "eli@demo.local") | .groups | join(",")')
	local b_loki union
	b_loki=$(ds_uid "$view" "Loki (team-b)")
	union=$(ds_uid "$view" "Tempo (all tenants)")
	"$KIND_DIR/groups.sh" $ELI tenant-team-a-editors >/dev/null
	signin $ELI || blocker "$ELI could not sign in"
	converge "team-b's mirrors leave the view" ds_missing "$view" "$b_loki"
	converge "the union leaves the view" ds_missing "$view" "$union"
	"$KIND_DIR/groups.sh" $ELI "$groups" >/dev/null
	signin $ELI || blocker "$ELI could not sign in"
	converge "team-b's mirrors come back" ds_exists "$view" "$b_loki"
	converge "the union comes back" ds_exists "$view" "$union"
}

scenario_restart-operator() {
	step "Restarting the operator"
	all_versions >"$WORK/before"
	k -n "$OPERATOR_NS" delete pod -l control-plane=controller-manager --wait=false >/dev/null
	k -n "$OPERATOR_NS" rollout status "deploy/$OPERATOR_DEPLOY" --timeout=120s >/dev/null
	sleep 30
	all_versions >"$WORK/after"
	local more
	more=$(join "$WORK/before" "$WORK/after" | awk '$1 ~ /^dashboard/ && $3 - $2 > 1 {print $1}')
	[[ -z $more ]] && ok "each mirror dashboard pushed at most once" || blocker "pushed more than once: $more"
	view_ready() { [[ $(k -n "$NS" get gav aggregated-views -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}') == True ]]; }
	converge "the views are Ready" view_ready
}

# mirror_ids prints "kind/org/uid id" for each mirror in every view: a mirror
# deleted and made again gets a new ID.
mirror_ids() {
	local email view
	for email in $ELI $BOB carol@demo.local; do
		view=$(view_id "$email")
		[[ -n $view ]] || continue
		ga GET /api/datasources "$view" | jq -r --arg o "$view" '.[] | select(.uid | startswith("m-")) | "datasource/\($o)/\(.uid) \(.id)"'
		ga GET '/api/search?type=dash-db' "$view" | jq -r --arg o "$view" '.[] | select(.uid | startswith("m-")) | "dashboard/\($o)/\(.uid) \(.id)"'
	done | sort
}

# mapping_entries prints how many org_mapping entries Grafana holds.
mapping_entries() {
	ga GET /api/v1/sso-settings/generic_oauth | jq -r '.settings.orgMapping // "" | split(",") | map(select(. != "")) | length'
}

scenario_restart-grafana() {
	step "Restarting Grafana"
	local before entries least n
	before=$(ga GET /api/orgs | jq -c '[.[] | select(.name | startswith("Aggregate View")) | {id, name}] | sort_by(.id)')
	mirror_ids >"$WORK/ids-before"
	entries=$(mapping_entries)
	k -n "$NS" delete pod -l app=grafana >/dev/null
	k -n "$NS" rollout status deploy/grafana-deployment --timeout=180s >/dev/null
	grafana_up() { gapi GET /api/health && [[ $GAPI_CODE == 200 ]]; }
	converge "Grafana answers" grafana_up
	# The statuses stay "unavailable" for up to one backoff (30 s) after Grafana
	# is back; watch the mapping through that window.
	least=$entries
	for _ in $(seq 45); do
		n=$(mapping_entries 2>/dev/null || echo "$entries")
		[[ -n $n && $n -lt $least ]] && least=$n
		sleep 1
	done
	expect "the fewest org_mapping entries while statuses were stale" "$least" "$entries"
	mirror_ids >"$WORK/ids-after"
	if cmp -s "$WORK/ids-before" "$WORK/ids-after"; then
		ok "no mirror was deleted and made again"
	else
		blocker "mirrors made again: $(join "$WORK/ids-before" "$WORK/ids-after" | awk '$2 != $3 {print $1}' | tr '\n' ' ')$(join -v1 "$WORK/ids-before" "$WORK/ids-after" | awk '{print $1 " (gone)"}' | tr '\n' ' ')"
	fi
	expect "the views" "$(ga GET /api/orgs | jq -c '[.[] | select(.name | startswith("Aggregate View")) | {id, name}] | sort_by(.id)')" "$before"
	union_reads() { [[ $(tempo_services "$(view_id $ELI)" "$(ds_uid "$(view_id $ELI)" "Tempo (all tenants)")") == "payments,shipping" ]]; }
	converge "the union reads both tenants" union_reads
}

scenario_view-resource() {
	step "Deleting the GrafanaAggregatedView leaves the views; a new one adopts them"
	local before
	before=$(ga GET /api/orgs | jq -c '[.[] | select(.name | startswith("Aggregate View")) | {id, name}] | sort_by(.id)')
	all_versions | grep -v '^datasource' >"$WORK/before"
	helm --kube-context "$CTX" -n "$NS" upgrade grafana-config-mto "$KIND_DIR/../../../charts/grafana-config-mto-bootstrap" \
		--reuse-values --set aggregatedViews.enabled=false >/dev/null
	view_gone() { ! k -n "$NS" get gav aggregated-views >/dev/null 2>&1; }
	converge "the GrafanaAggregatedView is gone" view_gone
	sleep 25
	all_versions | grep -v '^datasource' >"$WORK/after"
	expect "the views' organizations" "$(ga GET /api/orgs | jq -c '[.[] | select(.name | startswith("Aggregate View")) | {id, name}] | sort_by(.id)')" "$before"
	cmp -s "$WORK/before" "$WORK/after" && ok "their dashboards and folders are untouched" || blocker "the views changed"
	helm --kube-context "$CTX" -n "$NS" upgrade grafana-config-mto "$KIND_DIR/../../../charts/grafana-config-mto-bootstrap" \
		--reuse-values --set aggregatedViews.enabled=true >/dev/null
	view_ready() { [[ $(k -n "$NS" get gav aggregated-views -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null) == True ]]; }
	converge "a new GrafanaAggregatedView is Ready" view_ready
	expect "it uses the same organizations" \
		"$(ga GET /api/orgs | jq -c '[.[] | select(.name | startswith("Aggregate View")) | {id, name}] | sort_by(.id)')" "$before"
}

search_uids() { ga GET '/api/search?limit=5000' "$1" | jq -r '[.[].uid] | sort | join(",")'; }
# dashboard_synced_after NAME TIME: grafana-operator synced the dashboard's
# current generation after TIME (its status.lastResync then).
dashboard_synced_after() {
	k -n "$NS" get grafanadashboards.grafana.integreatly.org "$1" -o json | jq -e --arg t "$2" '
		.metadata.generation as $g | .status.lastResync != $t
		and any(.status.conditions[]?; .type == "DashboardSynchronized" and .observedGeneration == $g)' >/dev/null
}

# grafana-operator skips every dashboard while its Grafana is not ready, for
# example for a minute or two after the Grafana pod restarted.
grafana_instance_ready() {
	[[ $(k -n "$NS" get grafanas.grafana.integreatly.org grafana -o jsonpath='{.status.stageStatus}') == success ]]
}

# The admin user switches to team-b, as in the UI, and grafana-operator then
# syncs Payments (team-a only). With spec.client.headers X-Grafana-Org-Id: "1"
# on the Grafana resource it writes into the main organization; without it,
# into team-b. Anything that appears in team-b is removed again.
scenario_pin() {
	step "Upstream content stays in the main organization when the admin switches (issue #52)"
	local b before after last uid
	converge "grafana-operator has the Grafana ready" grafana_instance_ready
	b=$(org_id team-b)
	before=$(search_uids "$b")
	last=$(k -n "$NS" get grafanadashboards.grafana.integreatly.org payments -o jsonpath='{.status.lastResync}')
	gapi POST "/api/user/using/$b"
	expect "the admin user switches to team-b" "$GAPI_CODE" 200
	k -n "$NS" patch grafanadashboards.grafana.integreatly.org payments --type merge -p '{"spec":{"resyncPeriod":"9m"}}' >/dev/null
	converge "grafana-operator syncs Payments" dashboard_synced_after payments "$last"
	info "waiting 20 s for a late write"
	sleep 20
	after=$(search_uids "$b")
	expect "team-b's dashboards and folders are as before" "$after" "$before"
	k -n "$NS" patch grafanadashboards.grafana.integreatly.org payments --type json \
		-p '[{"op":"remove","path":"/spec/resyncPeriod"}]' >/dev/null
	gapi POST /api/user/using/1
	expect "the admin user switches back to the main organization" "$GAPI_CODE" 200
	for uid in $(comm -13 <(tr ',' '\n' <<<"$before") <(tr ',' '\n' <<<"$after")); do
		gapi DELETE "/api/dashboards/uid/$uid" "$b"
		[[ $GAPI_CODE == 200 ]] || gapi DELETE "/api/folders/$uid" "$b"
		if [[ $GAPI_CODE == 200 ]]; then
			info "removed $uid from team-b"
		else
			info "$uid is gone from team-b (HTTP $GAPI_CODE: its folder went first)"
		fi
	done
}

for s in $selected; do
	case " $SAFE $DISRUPTIVE " in
	*" $s "*) "scenario_$s" ;;
	*) die "no scenario $s (choose from: $SAFE $DISRUPTIVE)" ;;
	esac
done

printf '\n%d problem(s)\n' "$BLOCKERS"
[[ $BLOCKERS -eq 0 ]]
