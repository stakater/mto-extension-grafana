#!/usr/bin/env bash
# check.sh — sign in as each demo user, as a browser does, and check what
# each one gets: organizations, roles, and whose logs the Loki data source
# returns in each organization. Exit code 1 when anything differs.

# shellcheck source-path=SCRIPTDIR
# shellcheck source=../lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"

CTX=kind-grafana-demo
G=http://localhost:3000
DEMO_PASSWORD="${DEMO_PASSWORD:-demo}"

# signin EMAIL leaves a signed-in cookie jar at $WORK/jar-EMAIL. Grafana
# sends the browser to Dex; with one connector Dex shows its login form, and
# the form posts back to the same URL.
signin() {
	local jar="$WORK/jar-$1" form final
	rm -f "$jar"
	form=$(curl -s -L -c "$jar" -b "$jar" -o /dev/null -w '%{url_effective}' "$G/login/generic_oauth")
	[[ $form == *"/dex/auth/local"* ]] || {
		echo "no Dex login form (ended at $form)"
		return 1
	}
	final=$(curl -s -L -c "$jar" -b "$jar" -o /dev/null -w '%{url_effective}' \
		--data-urlencode "login=$1" --data-urlencode "password=$DEMO_PASSWORD" "$form")
	[[ $final == "$G/" || $final == "$G/?"* ]] || {
		echo "sign-in ended at $final"
		return 1
	}
}

# as EMAIL METHOD PATH [BODY] calls Grafana as the signed-in user.
as() {
	local jar="$WORK/jar-$1"
	local args=(-s -b "$jar" -c "$jar" -X "$2")
	[[ -n ${4:-} ]] && args+=(-H 'Content-Type: application/json' --data-binary "$4")
	curl "${args[@]}" "$G$3"
}

# The demo's data: each tenant's app (in logs and as the traces' service) and
# the dashboards each tenant organization should hold.
service_of() {
	case $1 in
	team-a) echo payments ;;
	team-b) echo shipping ;;
	team-c) echo billing ;;
	esac
}
dashboards_of() {
	case $1 in
	team-a) echo "Payments, Shop logs, Traces" ;;
	team-b) echo "Shipping, Shop logs, Traces" ;;
	*) echo "Shop logs, Traces" ;;
	esac
}

# tenants_seen EMAIL prints the tenants whose lines the Loki data source
# returns in the user's current organization.
tenants_seen() {
	as "$1" POST /api/ds/query '{"from":"now-5m","to":"now","queries":[{"refId":"A",
		"datasource":{"type":"loki","uid":"loki"},"expr":"{app=~\".+\"}","queryType":"range","maxLines":50}]}' |
		jq -r '[.. | strings | (capture("tenant=(?<t>[a-z0-9-]+)"; "g") | .t)?] | unique | join(",")'
}

# services_seen EMAIL prints the services whose traces the Tempo data source
# returns in the user's current organization.
services_seen() {
	as "$1" GET "/api/datasources/proxy/uid/tempo/api/search?limit=50" |
		jq -r '[.traces[]?.rootServiceName] | unique | join(",")'
}

# dashboards_seen EMAIL prints the managed dashboards (tag mto-grafana-managed)
# in the user's current organization; dashboards made by hand are left out.
dashboards_seen() {
	as "$1" GET "/api/search?type=dash-db&tag=mto-grafana-managed" | jq -r '[.[].title] | sort | join(", ")'
}

# check_org EMAIL ORG_ID NAME switches the user to the organization and checks
# its logs, traces and dashboards. It sets ORG_LINE to a one-line summary (it
# runs in this shell, so the problem count holds).
ORG_LINE=""
check_org() {
	local email=$1 id=$2 name=$3 logs traces boards
	as "$email" POST "/api/user/using/$id" >/dev/null
	logs=$(tenants_seen "$email")
	traces=$(services_seen "$email")
	boards=$(dashboards_seen "$email")
	[[ $logs == "$name" ]] || blocker "$email in $name: logs of [${logs:-nobody}], expected only $name"
	[[ $traces == "$(service_of "$name")" ]] ||
		blocker "$email in $name: traces of [${traces:-nobody}], expected only $(service_of "$name")"
	[[ $boards == "$(dashboards_of "$name")" ]] ||
		blocker "$email in $name: dashboards [$boards], expected [$(dashboards_of "$name")]"
	ORG_LINE="$name: logs [$logs], traces [$traces], dashboards [$boards]"
}

# check EMAIL WANT_ORGS WANT_ADMIN: WANT_ORGS is "name:Role ..." (sorted).
check() {
	local email=$1 want=$2 want_admin=$3 got admin org_line lines=()
	if ! out=$(signin "$email"); then
		blocker "$email: $out"
		return
	fi
	admin=$(as "$email" GET /api/user | jq -r .isGrafanaAdmin)
	got=$(as "$email" GET /api/user/orgs | jq -r '[.[] | select(.role != "None") | "\(.name):\(.role)"] | sort | join(" ")')
	if [[ $got == "$want" && $admin == "$want_admin" ]]; then
		ok "$email → ${got:-no organization}$([[ $admin == true ]] && echo '; server admin')"
	else
		blocker "$email → '${got}' (server admin: $admin); expected '${want}' (server admin: $want_admin)"
	fi
	# Tenant organizations only: "Main Org." reads no tenant's data.
	while read -r id name; do
		[[ -n $id ]] || continue
		check_org "$email" "$id" "$name"
		lines+=("$ORG_LINE")
	done < <(as "$email" GET /api/user/orgs | jq -r '.[] | select(.role != "None" and .orgId != 1) | "\(.orgId) \(.name)"')
	for org_line in ${lines[@]+"${lines[@]}"}; do
		info "      $org_line"
	done
}

step "Sign in as each user"
check eli@demo.local "team-a:Editor team-b:Viewer" false
check bob@demo.local "team-b:Admin" false
if kubectl --context "$CTX" get tenants.tenantoperator.stakater.com team-c >/dev/null 2>&1; then
	check carol@demo.local "team-c:Viewer" false
else
	check carol@demo.local "" false
fi
# Grafana makes a server admin Admin of the main organization.
check olga@demo.local "Main Org.:Admin" true

printf '\n%d problem(s)\n' "$BLOCKERS"
[[ $BLOCKERS -eq 0 ]]
