# shellcheck shell=bash
# The variables below are read by the scripts that source this file.
# shellcheck disable=SC2034
# Shared helpers for preflight.sh, switch-over.sh and rollback.sh.
#
# Works with the bash 3.2 that macOS ships: no associative arrays, no mapfile.
# Never prints a credential: Grafana's admin user and password are read into
# variables and given to curl on standard input (-K -), never on its command
# line, where `ps` would show them.

set -euo pipefail

# --- Defaults, overridden by flags -------------------------------------------

CTX=""
NS=""
GRAFANA_NAME="grafana"
ADMIN_SECRET=""
RELEASE="grafana-config-mto"
DRY_RUN=0
TIMEOUT=300
RENAMES_CM="grafana-config-demo-renames"
OLD_SUFFIX=" (old)"
STATE_ANNOTATION="grafana-config-demo/replicas"
EXT_IMAGE_MATCH="mto-extension-grafana"
TOV2_IMAGE_MATCH="template-operator-v2"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WORK="$(mktemp -d)"
PF_PID=""

cleanup() {
	if [[ -n $PF_PID ]]; then
		kill "$PF_PID" 2>/dev/null || true
	fi
	rm -rf "$WORK"
}
trap cleanup EXIT

# --- Output -------------------------------------------------------------------

BLOCKERS=0
step() { printf '\n== %s\n' "$*"; }
info() { printf '   %s\n' "$*"; }
ok() { printf '   ok    %s\n' "$*"; }
warn() { printf '   WARN  %s\n' "$*"; }
blocker() {
	printf '   FAIL  %s\n' "$*"
	BLOCKERS=$((BLOCKERS + 1))
}
die() {
	printf 'error: %s\n' "$*" >&2
	exit 1
}

# --- Flags ----------------------------------------------------------------------

# parse_common_flag handles one flag shared by every script and sets USED to
# the number of arguments it took: 0 (not a common flag), 1 or 2.
USED=0
parse_common_flag() {
	USED=2
	case "$1" in
	--dry-run) DRY_RUN=1; USED=1; return 0 ;;
	--context | --namespace | --grafana-name | --admin-secret | --release | --timeout)
		[[ $# -ge 2 ]] || die "$1 needs a value" ;;
	*) USED=0; return 0 ;;
	esac
	case "$1" in
	--context) CTX=$2 ;;
	--namespace) NS=$2 ;;
	--grafana-name) GRAFANA_NAME=$2 ;;
	--admin-secret) ADMIN_SECRET=$2 ;;
	--release) RELEASE=$2 ;;
	--timeout) TIMEOUT=$2 ;;
	esac
}

COMMON_USAGE='  --context NAME         kube context (required; the current context is never used)
  --namespace NS         namespace of the upstream Grafana resource (required)
  --grafana-name NAME    the upstream Grafana resource (default: grafana)
  --admin-secret NAME    Secret with GF_SECURITY_ADMIN_USER and _PASSWORD
                         (default: <grafana-name>-admin-credentials)
  --release NAME         Helm release of the bootstrap chart (default: grafana-config-mto)
  --timeout SECONDS      wait per step (default: 300)
  --dry-run              print the writes, make none'

require_common() {
	[[ -n $CTX ]] || die "--context is required; the scripts never use the current context"
	[[ -n $NS ]] || die "--namespace (the upstream Grafana's namespace) is required"
	local tool
	for tool in kubectl jq curl; do
		command -v "$tool" >/dev/null || die "$tool is not installed"
	done
	kubectl config get-contexts "$CTX" >/dev/null 2>&1 || die "no kube context named $CTX"
	[[ -n $ADMIN_SECRET ]] || ADMIN_SECRET="${GRAFANA_NAME}-admin-credentials"
}

k() { kubectl --context "$CTX" "$@"; }

# run prints a write and, unless --dry-run, makes it.
run() {
	if [[ $DRY_RUN -eq 1 ]]; then
		printf '   [dry-run] %s\n' "$*" >&2
		return 0
	fi
	"$@"
}

# wait_until runs a command every 3 seconds until it succeeds or TIMEOUT
# seconds pass. The description says what is awaited.
wait_until() {
	local what=$1
	shift
	local deadline=$((SECONDS + TIMEOUT))
	while ! "$@" >/dev/null 2>&1; do
		if ((SECONDS >= deadline)); then
			printf '   timed out after %ss waiting for: %s\n' "$TIMEOUT" "$what" >&2
			return 1
		fi
		sleep 3
	done
}

# --- Grafana access ---------------------------------------------------------------

GF_URL=""
GF_USER=""
GF_PASS=""
GAPI_CODE=""
GAPI_BODY=""

# grafana_connect reads the admin credentials and starts a port-forward to the
# Grafana service (grafana-operator names it <grafana>-service, port 3000).
grafana_connect() {
	local secret_json
	secret_json=$(k -n "$NS" get secret "$ADMIN_SECRET" -o json 2>/dev/null) ||
		die "secret $NS/$ADMIN_SECRET not found; pass --admin-secret"
	GF_USER=$(jq -r '.data.GF_SECURITY_ADMIN_USER // empty' <<<"$secret_json" | base64 --decode)
	GF_PASS=$(jq -r '.data.GF_SECURITY_ADMIN_PASSWORD // empty' <<<"$secret_json" | base64 --decode)
	secret_json=""
	[[ -n $GF_USER && -n $GF_PASS ]] ||
		die "secret $NS/$ADMIN_SECRET has no GF_SECURITY_ADMIN_USER or GF_SECURITY_ADMIN_PASSWORD"

	local log="$WORK/port-forward.log"
	k -n "$NS" port-forward "svc/${GRAFANA_NAME}-service" :3000 >"$log" 2>&1 &
	PF_PID=$!
	# Not a job of this shell: no "Terminated" notice when cleanup kills it.
	disown "$PF_PID"
	local port=""
	for _ in $(seq 1 40); do
		port=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\) .*/\1/p' "$log" | head -1)
		[[ -n $port ]] && break
		kill -0 "$PF_PID" 2>/dev/null || die "port-forward to svc/${GRAFANA_NAME}-service failed: $(cat "$log")"
		sleep 0.25
	done
	[[ -n $port ]] || die "port-forward to svc/${GRAFANA_NAME}-service did not start"
	GF_URL="http://127.0.0.1:$port"
}

# curl_auth writes curl's config line for the admin user. Quotes and
# backslashes are escaped, as curl's config format needs.
curl_auth() {
	local u=${GF_USER//\\/\\\\} p=${GF_PASS//\\/\\\\}
	u=${u//\"/\\\"}
	p=${p//\"/\\\"}
	printf 'user = "%s:%s"\n' "$u" "$p"
}

# gapi METHOD PATH [ORG_ID] [JSON_BODY] sets GAPI_CODE and GAPI_BODY.
gapi() {
	local method=$1 path=$2 org=${3:-} body=${4:-}
	local args=(-sS -o "$WORK/resp" -w '%{http_code}' -X "$method" -H 'Accept: application/json')
	if [[ -n $org ]]; then
		args+=(-H "X-Grafana-Org-Id: $org")
	fi
	if [[ -n $body ]]; then
		args+=(-H 'Content-Type: application/json' --data-binary "$body")
	fi
	GAPI_CODE=$(curl_auth | curl "${args[@]}" -K - "$GF_URL$path") || GAPI_CODE="000"
	GAPI_BODY=$(cat "$WORK/resp" 2>/dev/null || true)
}

# org_id_by_name prints the organization's ID, or nothing when Grafana says
# it is missing (404). Any other answer stops the script: a 401 or a 500 read
# as "missing" would skip the organization.
org_id_by_name() {
	local name=$1 enc
	enc=$(jq -rn --arg n "$name" '$n|@uri')
	gapi GET "/api/orgs/name/$enc"
	case $GAPI_CODE in
	200) jq -r '.id' <<<"$GAPI_BODY" ;;
	404) ;;
	*) die "looking up organization $name: HTTP $GAPI_CODE" ;;
	esac
}

# --- The organization grafana-operator writes into ------------------------------

# grafana_org_pinned reads a Grafana resource on standard input and prints yes
# or no. Header names are case-insensitive and grafana-operator sends every
# spelling in spec.client.headers, so each spelling must say "1".
grafana_org_pinned() {
	jq -r '[.spec.client.headers // {} | to_entries[]
		| select(.key | ascii_downcase == "x-grafana-org-id") | .value]
		| if length > 0 and all(. == "1") then "yes" else "no" end'
}

# --- Cluster facts -------------------------------------------------------------

# tenant_names prints one Tenant name per line.
tenant_names() {
	k get tenants.tenantoperator.stakater.com -o json | jq -r '.items[].metadata.name' | sort
}

# upstream_datasources prints the upstream GrafanaDatasources in the Grafana's
# namespace as a JSON array of {name, uid} (the data source's name and UID).
upstream_datasources() {
	k -n "$NS" get grafanadatasources.grafana.integreatly.org -o json |
		jq -c '[.items[] | {name: .spec.datasource.name, uid: (.spec.uid // .spec.datasource.uid)}
		        | select(.name != null and .uid != null)]'
}

# clashing_datasources ORG_ID UPSTREAM_JSON prints, as a JSON array, the data
# sources in the organization that have an upstream data source's name but not
# its UID: the copies the current extension made with a suffixed UID. A new
# GrafanaOrgDatasource would report Conflict on each of them (P57).
clashing_datasources() {
	local org=$1 upstream=$2
	gapi GET /api/datasources "$org"
	[[ $GAPI_CODE == 200 ]] || die "listing data sources in organization $org: HTTP $GAPI_CODE"
	jq -c --argjson up "$upstream" \
		'[.[] | . as $d | select(any($up[]; .name == $d.name and .uid != $d.uid))
		 | {orgId: .orgId, uid: .uid, name: .name}]' <<<"$GAPI_BODY"
}

# rename_datasource ORG_ID UID NEW_NAME renames one data source. The update
# carries no secureJsonData, so Grafana keeps the stored secure values.
rename_datasource() {
	local org=$1 uid=$2 new=$3 body
	gapi GET "/api/datasources/uid/$uid" "$org"
	[[ $GAPI_CODE == 200 ]] || die "reading data source $uid in organization $org: HTTP $GAPI_CODE"
	body=$(jq -c --arg n "$new" '{uid, name: $n, type, access, url, user, database, basicAuth,
		basicAuthUser, withCredentials, isDefault, jsonData, version}' <<<"$GAPI_BODY")
	if [[ $DRY_RUN -eq 1 ]]; then
		printf '   [dry-run] rename data source %s in organization %s to "%s"\n' "$uid" "$org" "$new" >&2
		return 0
	fi
	gapi PUT "/api/datasources/uid/$uid" "$org" "$body"
	[[ $GAPI_CODE == 200 ]] || die "renaming data source $uid in organization $org: HTTP $GAPI_CODE: $GAPI_BODY"
}

# --- The current extension ----------------------------------------------------

# current_extension prints "namespace name" for each Deployment that runs the
# current extension's image.
current_extension() {
	local json
	json=$(k get deployments -A -o json) || return 1
	jq -r --arg m "$EXT_IMAGE_MATCH" '.items[]
	  | select(any(.spec.template.spec.containers[]; .image | contains($m)))
	  | "\(.metadata.namespace) \(.metadata.name)"' <<<"$json"
}

# current_extension_or_die prints current_extension's lines, or stops the
# script when the Deployments can't be listed: reading that as "no current
# extension" would run the new stack beside the old one.
current_extension_or_die() {
	local list
	list=$(current_extension) || die "listing Deployments to find the current extension failed"
	printf '%s\n' "$list"
}

# csv_of NAMESPACE DEPLOYMENT prints the ClusterServiceVersion that owns the
# Deployment, when OLM installed it.
csv_of() {
	k -n "$1" get deployment "$2" -o json |
		jq -r '.metadata.labels["olm.owner"] // empty
		       | select(. != "")' 2>/dev/null || true
}

# stop_current_extension scales every current-extension Deployment to 0 and
# records the replicas it had. OLM puts a Deployment back from its CSV, so for
# an OLM install the CSV is changed instead.
stop_current_extension() {
	local found=0 ns name csv replicas idx list
	list=$(current_extension_or_die)
	while read -r ns name; do
		[[ -n $ns ]] || continue
		found=1
		csv=$(csv_of "$ns" "$name")
		if [[ -n $csv ]]; then
			idx=$(k -n "$ns" get csv "$csv" -o json |
				jq --arg d "$name" '[.spec.install.spec.deployments[].name] | index($d)')
			[[ $idx != null ]] || die "CSV $ns/$csv has no deployment $name"
			replicas=$(k -n "$ns" get csv "$csv" -o json |
				jq -r --argjson i "$idx" '.spec.install.spec.deployments[$i].spec.replicas // 1')
			if [[ $replicas == 0 ]]; then
				ok "current extension $ns/$name already stopped (CSV $csv)"
				continue
			fi
			run k -n "$ns" annotate csv "$csv" --overwrite "$STATE_ANNOTATION=$replicas" >/dev/null
			run k -n "$ns" patch csv "$csv" --type=json \
				-p "[{\"op\":\"replace\",\"path\":\"/spec/install/spec/deployments/$idx/spec/replicas\",\"value\":0}]" >/dev/null
		else
			replicas=$(k -n "$ns" get deployment "$name" -o jsonpath='{.spec.replicas}')
			if [[ $replicas == 0 ]]; then
				ok "current extension $ns/$name already stopped"
				continue
			fi
			run k -n "$ns" annotate deployment "$name" --overwrite "$STATE_ANNOTATION=$replicas" >/dev/null
			run k -n "$ns" scale deployment "$name" --replicas=0 >/dev/null
		fi
		if [[ $DRY_RUN -eq 0 ]]; then
			wait_until "pods of $ns/$name to stop" deployment_has_no_pods "$ns" "$name" ||
				die "the current extension $ns/$name did not stop"
		fi
		ok "current extension $ns/$name stopped (had $replicas replicas${csv:+, CSV $csv})"
	done <<<"$list"
	[[ $found -eq 1 ]] || ok "no current extension found"
}

# start_current_extension puts back the replicas stop_current_extension
# recorded and waits until the Deployment is available.
start_current_extension() {
	local found=0 ns name csv replicas idx list
	list=$(current_extension_or_die)
	while read -r ns name; do
		[[ -n $ns ]] || continue
		found=1
		csv=$(csv_of "$ns" "$name")
		if [[ -n $csv ]]; then
			replicas=$(k -n "$ns" get csv "$csv" -o json |
				jq -r --arg a "$STATE_ANNOTATION" '.metadata.annotations[$a] // "1"')
			idx=$(k -n "$ns" get csv "$csv" -o json |
				jq --arg d "$name" '[.spec.install.spec.deployments[].name] | index($d)')
			run k -n "$ns" patch csv "$csv" --type=json \
				-p "[{\"op\":\"replace\",\"path\":\"/spec/install/spec/deployments/$idx/spec/replicas\",\"value\":$replicas}]" >/dev/null
			run k -n "$ns" annotate csv "$csv" "$STATE_ANNOTATION-" >/dev/null
		else
			replicas=$(k -n "$ns" get deployment "$name" -o json |
				jq -r --arg a "$STATE_ANNOTATION" '.metadata.annotations[$a] // "1"')
			run k -n "$ns" scale deployment "$name" --replicas="$replicas" >/dev/null
			run k -n "$ns" annotate deployment "$name" "$STATE_ANNOTATION-" >/dev/null
		fi
		if [[ $DRY_RUN -eq 0 ]]; then
			wait_until "$ns/$name to be available" \
				k -n "$ns" wait --for=condition=Available "deployment/$name" --timeout=5s ||
				die "the current extension $ns/$name did not become available"
		fi
		ok "current extension $ns/$name started ($replicas replicas)"
	done <<<"$list"
	[[ $found -eq 1 ]] || ok "no current extension found"
}

deployment_has_no_pods() {
	local sel
	sel=$(k -n "$1" get deployment "$2" -o json |
		jq -r '.spec.selector.matchLabels | to_entries | map("\(.key)=\(.value)") | join(",")')
	[[ -z $(k -n "$1" get pods -l "$sel" -o name) ]]
}

# --- The rename record ---------------------------------------------------------

# renames_read prints the recorded renames as a JSON array: [] only when the
# record doesn't exist. Any other failure stops the script, since an empty
# record read by mistake would let the record be overwritten or deleted.
renames_read() {
	local json
	if ! json=$(k -n "$NS" get configmap "$RENAMES_CM" -o json 2>"$WORK/renames.err"); then
		if grep -q "NotFound\|not found" "$WORK/renames.err"; then
			echo '[]'
			return 0
		fi
		die "reading ConfigMap $NS/$RENAMES_CM: $(cat "$WORK/renames.err")"
	fi
	jq -ce '.data["renames.json"] // "[]" | fromjson' <<<"$json" ||
		die "ConfigMap $NS/$RENAMES_CM holds no valid rename record"
}

# renames_write JSON_ARRAY stores the record (created or replaced).
renames_write() {
	local json=$1
	if [[ $DRY_RUN -eq 1 ]]; then
		printf '   [dry-run] record %s rename(s) in configmap %s/%s\n' "$(jq length <<<"$json")" "$NS" "$RENAMES_CM" >&2
		return 0
	fi
	k -n "$NS" create configmap "$RENAMES_CM" --from-literal=renames.json="$json" \
		--dry-run=client -o yaml | k apply -f - >/dev/null
}
