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
# Each dashboard as "Title [Folder]": the shared ones in the upstream "Shop"
# folder, the tenant-only ones in "Default", as the current extension places
# them.
dashboards_of() {
	case $1 in
	team-a) echo "Payments [Default], Shop logs [Shop], Traces [Shop]" ;;
	team-b) echo "Shipping [Default], Shop logs [Shop], Traces [Shop]" ;;
	*) echo "Shop logs [Shop], Traces [Shop]" ;;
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
	as "$1" GET "/api/search?type=dash-db&tag=mto-grafana-managed" |
		jq -r '[.[] | "\(.title) [\(.folderTitle // "General")]"] | sort | join(", ")'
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

# The aggregated view each person should get: data sources, the services the
# union Tempo data source finds, how many dashboards, and the data source the
# view-only "Platform overview" reads (team-a and team-b only).
view_of() {
	case $1 in
	eli@demo.local) echo "Loki (team-a), Loki (team-b), Tempo (all tenants), Tempo (team-a), Tempo (team-b)|payments,shipping|7|Tempo (all tenants)" ;;
	bob@demo.local) echo "Loki (team-b), Tempo (team-b)||4|Tempo (team-b)" ;;
	carol@demo.local) echo "Loki (team-c), Tempo (team-c)||2|" ;;
	esac
}

# check_view EMAIL ORG_ID NAME switches the user to their aggregated view and
# checks its data sources, cross-tenant traces and dashboards; it sets
# ORG_LINE.
check_view() {
	local email=$1 id=$2 name=$3 want start=$SECONDS
	want=$(view_of "$email")
	# On a new cluster the first pass adds the person before it fills the
	# view: wait for the content as for the membership.
	view_content "$email" "$id"
	while [[ $VIEW != "$want" ]] && ((SECONDS - start < 60)); do
		sleep 3
		view_content "$email" "$id"
	done
	[[ $VIEW == "$want" ]] || blocker "$email's view: $VIEW_LINE; expected $want"
	ORG_LINE="view: $VIEW_LINE"
}

# view_content EMAIL ORG_ID reads the person's view: data sources, the
# services the union Tempo data source finds, how many dashboards, and the
# data source the view-only dashboard reads. It sets VIEW
# ("ds|traces|count|platform") and VIEW_LINE.
view_content() {
	local email=$1 id=$2 list ds union traces="" boards now platform="" puid ref
	as "$email" POST "/api/user/using/$id" >/dev/null
	list=$(as "$email" GET /api/datasources)
	ds=$(jq -r '[.[].name] | sort | join(", ")' <<<"$list" 2>/dev/null)
	union=$(jq -r '.[] | select(.name | endswith("(all tenants)")) | .uid' <<<"$list" 2>/dev/null)
	if [[ -n $union ]]; then
		# The last minute only: with a small limit one tenant's traces fill the
		# whole result.
		now=$(date +%s)
		traces=$(as "$email" GET "/api/datasources/proxy/uid/$union/api/search?limit=1000&start=$((now - 60))&end=$now" |
			jq -r '[.traces[]?.rootServiceName] | unique | join(",")')
	fi
	boards=$(as "$email" GET "/api/search?type=dash-db" | jq -r 'length')
	# The view-only copy carries the tag mto-gitops-view; its panel names a
	# data source of this view by UID.
	puid=$(as "$email" GET "/api/search?type=dash-db&tag=mto-gitops-view" | jq -r '.[0].uid // empty')
	if [[ -n $puid ]]; then
		ref=$(as "$email" GET "/api/dashboards/uid/$puid" | jq -r '.dashboard.panels[0].datasource.uid // empty')
		platform=$(jq -r --arg u "$ref" '.[] | select(.uid == $u) | .name' <<<"$list" 2>/dev/null)
		platform=${platform:-"unknown data source $ref"}
	fi
	VIEW="$ds|$traces|$boards|$platform"
	VIEW_LINE="data sources [$ds], union traces [${traces:-none}], $boards dashboards, Platform overview reads [${platform:-none}]"
}

# orgs_of EMAIL prints the person's organizations with a role, "name:Role ..."
# sorted.
orgs_of() {
	local body
	body=$(as "$1" GET /api/user/orgs)
	# Grafana can answer 401 "token needs to be rotated" for a session it means
	# to renew; the UI then rotates it. A new sign-in would sync the person's
	# organizations again, so rotate as the UI does.
	if ! jq -e 'type == "array"' >/dev/null 2>&1 <<<"$body"; then
		as "$1" POST /api/user/auth-tokens/rotate >/dev/null
		body=$(as "$1" GET /api/user/orgs)
	fi
	jq -r '[.[] | select(.role != "None") | "\(.name):\(.role)"] | sort | join(" ")' <<<"$body"
}

# check EMAIL WANT_ORGS WANT_ADMIN: WANT_ORGS is "name:Role ..." (sorted).
check() {
	local email=$1 want=$2 want_admin=$3 got admin org_line lines=()
	if ! out=$(signin "$email"); then
		blocker "$email: $out"
		return
	fi
	admin=$(as "$email" GET /api/user | jq -r .isGrafanaAdmin)
	got=$(orgs_of "$email")
	# A sign-in syncs the person's organizations to the sign-in mapping, which
	# can't name per-person views: the view membership goes, and the operator
	# adds it back at its next poll (10 s), as the current extension does.
	local back=""
	if [[ $want == *"Aggregate View — "* && $got != *"Aggregate View — "* ]]; then
		local start=$SECONDS
		# 60 s: one poll is 10 s, but just after the operator restarts (up.sh
		# restarts it on a new image) the new pod waits up to about 30 s for
		# the leader lease, as the current extension's does.
		while [[ $got != *"Aggregate View — "* ]] && ((SECONDS - start < 60)); do
			sleep 2
			got=$(orgs_of "$email")
		done
		back=" (view membership back $((SECONDS - start)) s after sign-in)"
	fi
	if [[ $got == "$want" && $admin == "$want_admin" ]]; then
		ok "$email → ${got:-no organization}$([[ $admin == true ]] && echo '; server admin')$back"
	else
		blocker "$email → '${got}' (server admin: $admin); expected '${want}' (server admin: $want_admin)"
	fi
	# Tenant organizations only: "Main Org." reads no tenant's data.
	while read -r id name; do
		[[ -n $id ]] || continue
		if [[ $name == "Aggregate View — "* ]]; then
			check_view "$email" "$id" "$name"
		else
			check_org "$email" "$id" "$name"
		fi
		lines+=("$ORG_LINE")
	done < <(as "$email" GET /api/user/orgs | jq -r '.[] | select(.role != "None" and .orgId != 1) | "\(.orgId) \(.name)"')
	for org_line in ${lines[@]+"${lines[@]}"}; do
		info "      $org_line"
	done
}

step "Sign in as each user"
# Everyone with a tenant also has their aggregated view, as Viewer.
check eli@demo.local "Aggregate View — eli@demo.local:Viewer team-a:Editor team-b:Viewer" false
check bob@demo.local "Aggregate View — bob@demo.local:Viewer team-b:Admin" false
if kubectl --context "$CTX" get tenants.tenantoperator.stakater.com team-c >/dev/null 2>&1; then
	check carol@demo.local "Aggregate View — carol@demo.local:Viewer team-c:Viewer" false
else
	check carol@demo.local "" false
fi
# Grafana makes a server admin Admin of the main organization.
check olga@demo.local "Main Org.:Admin" true

step "Folders in each tenant organization (as the admin)"
# Today's extension gives every folder it fills Viewer View and Editor Edit,
# and the "Default" folder the UID org-<id>-default.
secret_json=$(kubectl --context "$CTX" -n observability get secret grafana-admin-credentials -o json)
GF_USER=$(jq -r '.data.GF_SECURITY_ADMIN_USER' <<<"$secret_json" | base64 --decode)
GF_PASS=$(jq -r '.data.GF_SECURITY_ADMIN_PASSWORD' <<<"$secret_json" | base64 --decode)
secret_json=""
GF_URL=$G
tenant_orgs=""
gapi GET /api/orgs
if [[ $GAPI_CODE != 200 ]]; then
	blocker "listing organizations as the admin: HTTP $GAPI_CODE"
else
	tenant_orgs=$(jq -r '.[] | select(.name | test("^team-")) | "\(.id) \(.name)"' <<<"$GAPI_BODY")
	[[ -n $tenant_orgs ]] || blocker "no tenant organization (team-*) in Grafana"
fi
while read -r id name; do
	[[ -n $id ]] || continue
	gapi GET /api/folders "$id"
	if [[ $GAPI_CODE != 200 ]]; then
		blocker "$name: listing folders: HTTP $GAPI_CODE"
		continue
	fi
	folders_json=$GAPI_BODY
	folders=$(jq -r '[.[] | "\(.title)=\(.uid)"] | sort | join(" ")' <<<"$folders_json")
	want="Default=org-$id-default"
	[[ $name == team-c ]] && want=""
	for f in $folders; do
		title=${f%%=*} uid=${f#*=}
		gapi GET "/api/folders/$uid/permissions" "$id"
		perms=$(jq -r '[.[] | select(.inherited | not) | "\(.role // ("user" + (.userId | tostring))):\(.permission)"] | sort | join(",")' <<<"$GAPI_BODY")
		[[ $perms == "Editor:2,Viewer:1" ]] || blocker "$name: folder $title has permissions [$perms], expected [Editor:2,Viewer:1]"
	done
	# jq, not grep -v: grep fails when Shop is the only folder (team-c),
	# which stops the script under set -e.
	got=$(jq -r '[.[] | select(.title != "Shop") | "\(.title)=\(.uid)"] | sort | join(" ")' <<<"$folders_json")
	[[ $got == "$want" ]] || blocker "$name: folders other than Shop [$got], expected [$want]"
	[[ $folders == *"Shop="* ]] || blocker "$name: no Shop folder"
	ok "$name: folders $folders"
done <<<"$tenant_orgs"

printf '\n%d problem(s)\n' "$BLOCKERS"
[[ $BLOCKERS -eq 0 ]]
