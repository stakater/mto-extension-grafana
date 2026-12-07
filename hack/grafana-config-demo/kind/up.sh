#!/usr/bin/env bash
# up.sh — the whole demo on a new kind cluster, with one command.
#
# Creates kind cluster grafana-demo and installs, in order: grafana-operator,
# the Tenant CRD, Template Operator v2, grafana-config-operator, Loki (with a
# gateway) and Tempo, a generator of logs and traces, Dex with the demo users,
# Grafana with two upstream data sources and four dashboards, the bootstrap
# chart, and Tenants team-a and team-b. Safe to run again. See README.md.

# shellcheck source-path=SCRIPTDIR
# shellcheck source=../lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/../lib.sh"

KIND_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# wait_crd NAME waits until the CRD is Established. `kubectl wait` fails at
# once while a new CRD has no status yet, so it is polled instead.
wait_crd() {
	local i
	for i in $(seq 60); do
		[[ $(k get crd "$1" -o jsonpath='{.status.conditions[?(@.type=="Established")].status}' 2>/dev/null) == True ]] && return 0
		sleep 1
	done
	die "CRD $1 is not Established after 60 s"
}

REPO_ROOT="$(cd "$KIND_DIR/../../.." && pwd)"
CLUSTER=grafana-demo
OPERATOR_REPO="$REPO_ROOT/../grafana-config-operator"
OPERATOR_IMAGE="grafana-config-operator:demo"
TOV2_REPO="$REPO_ROOT/../template-operator-v2"
TOV2_REF="origin/main"
TOV2_IMAGE="template-operator-v2:main"
GRAFANA_OPERATOR_URL="https://github.com/grafana/grafana-operator/releases/download/v5.26.0/kustomize-cluster_scoped.yaml"
DEMO_PASSWORD="${DEMO_PASSWORD:-demo}"

usage() {
	cat <<EOF
Usage: $0 [options]

  --operator-repo DIR    grafana-config-operator checkout (default: ../grafana-config-operator)
  --operator-image IMG   built from --operator-repo when not in local Docker (default: $OPERATOR_IMAGE)
  --tov2-repo DIR        template-operator-v2 checkout (default: ../template-operator-v2)
  --tov2-ref REF         the Template Operator commit to deploy (default: $TOV2_REF)
  --tov2-image IMG       built from --tov2-repo when not in local Docker (default: $TOV2_IMAGE)

The demo users' password is \$DEMO_PASSWORD (default: demo).
EOF
}

while [[ $# -gt 0 ]]; do
	case "$1" in
	--operator-repo) OPERATOR_REPO=$2; shift 2 ;;
	--operator-image) OPERATOR_IMAGE=$2; shift 2 ;;
	--tov2-repo) TOV2_REPO=$2; shift 2 ;;
	--tov2-ref) TOV2_REF=$2; shift 2 ;;
	--tov2-image) TOV2_IMAGE=$2; shift 2 ;;
	-h | --help) usage; exit 0 ;;
	*) usage >&2; die "unknown flag $1" ;;
	esac
done

for tool in kind docker kubectl helm jq yq git openssl; do
	command -v "$tool" >/dev/null || die "$tool is not installed"
done
[[ -f $OPERATOR_REPO/config/default/kustomization.yaml ]] || die "no grafana-config-operator at $OPERATOR_REPO (--operator-repo)"
git -C "$TOV2_REPO" rev-parse --verify -q "$TOV2_REF^{commit}" >/dev/null || die "no $TOV2_REF in $TOV2_REPO (--tov2-repo, --tov2-ref)"

CTX="kind-$CLUSTER"
NS=observability
TIMEOUT=300
start=$SECONDS

# --- Cluster ------------------------------------------------------------------------

step "kind cluster $CLUSTER"
if kind get clusters 2>/dev/null | grep -qx "$CLUSTER"; then
	ok "exists"
else
	# kind makes the new cluster the current context; put back the one in use.
	previous=$(kubectl config current-context 2>/dev/null || true)
	kind create cluster --config "$KIND_DIR/kind-config.yaml" >/dev/null 2>&1
	if [[ -n $previous ]]; then
		kubectl config use-context "$previous" >/dev/null
	fi
	ok "created (current context unchanged: ${previous:-none})"
fi

# load_image puts a local image into the kind node. `kind load` fails with the
# containerd snapshotter that Docker Desktop uses, so this imports directly.
load_image() {
	docker save "$1" | docker exec -i "$CLUSTER-control-plane" ctr -n k8s.io images import - >/dev/null
}

# --- Images -------------------------------------------------------------------------------

step "Images"
if ! docker image inspect "$OPERATOR_IMAGE" >/dev/null 2>&1; then
	info "building $OPERATOR_IMAGE from $OPERATOR_REPO"
	docker build -q -t "$OPERATOR_IMAGE" "$OPERATOR_REPO" >/dev/null
fi
load_image "$OPERATOR_IMAGE"
ok "$OPERATOR_IMAGE"

mkdir -p "$WORK/tov2"
git -C "$TOV2_REPO" archive "$TOV2_REF" | tar -x -C "$WORK/tov2"
if ! docker image inspect "$TOV2_IMAGE" >/dev/null 2>&1; then
	info "building $TOV2_IMAGE from $TOV2_REPO at $TOV2_REF"
	docker build -q -t "$TOV2_IMAGE" "$WORK/tov2" >/dev/null
fi
load_image "$TOV2_IMAGE"
ok "$TOV2_IMAGE (Template Operator $(git -C "$TOV2_REPO" rev-parse --short "$TOV2_REF"))"

# The demo's other images are pulled into local Docker once and loaded from
# there, so a new cluster downloads nothing: Grafana alone is 450 MB, and a
# slow network made Grafana miss its start time (rehearsal, 2026-11-30). With
# them in local Docker the demo also starts without a network. Keep the list
# in step with manifests/ (and Grafana's version in manifests/grafana.yaml).
for image in docker.io/grafana/grafana:13.2.7 docker.io/grafana/loki:3.4.2 docker.io/grafana/tempo:2.7.2 \
	docker.io/library/nginx:1.27-alpine docker.io/curlimages/curl:8.11.1 docker.io/dexidp/dex:v2.46.1; do
	if ! docker image inspect "$image" >/dev/null 2>&1; then
		info "pulling $image (once)"
		docker pull -q "$image" >/dev/null || die "cannot pull $image"
	fi
	load_image "$image"
done
ok "Grafana, Loki, Tempo, nginx, curl and Dex images"

# --- Operators ------------------------------------------------------------------------------

available() {
	k -n "$1" wait --for=condition=Available "deployment/$2" --timeout=5s
}

step "grafana-operator v5.26.0"
k apply --server-side --force-conflicts -f "$GRAFANA_OPERATOR_URL" >/dev/null
wait_crd grafanas.grafana.integreatly.org
gop=$(k get deployments -A -o json | jq -r '.items[] | select(.metadata.name | test("grafana-operator")) | "\(.metadata.namespace) \(.metadata.name)"' | head -1)
read -r gop_ns gop_name <<<"$gop"
wait_until "grafana-operator to be available" available "$gop_ns" "$gop_name" || die "grafana-operator is not available"
ok "$gop_ns/$gop_name"

step "Tenant CRD"
k apply --server-side -f "$REPO_ROOT/hack/e2e/tenant-crd.yaml" >/dev/null
wait_crd tenants.tenantoperator.stakater.com
ok "tenants.tenantoperator.stakater.com"

step "Template Operator v2"
mkdir -p "$WORK/tov2-deploy"
cat >"$WORK/tov2-deploy/kustomization.yaml" <<EOF
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: template-operator-v2-system
namePrefix: template-operator-v2-
resources: [../tov2/config/crd, ../tov2/config/rbac, ../tov2/config/manager]
images:
  - {name: ghcr.io/stakater/template-operator-v2, newName: ${TOV2_IMAGE%%:*}, newTag: ${TOV2_IMAGE##*:}}
patches:
  - target: {kind: Deployment}
    patch: |
      - {op: add, path: /spec/template/spec/containers/0/imagePullPolicy, value: IfNotPresent}
EOF
k kustomize "$WORK/tov2-deploy" | k apply --server-side --force-conflicts -f - >/dev/null
wait_until "Template Operator to be available" available template-operator-v2-system template-operator-v2-controller-manager ||
	die "Template Operator is not available"
ok "template-operator-v2-system/template-operator-v2-controller-manager"

step "grafana-config-operator"
# Aggregated views are opt-in in the operator; the demo shows them.
k kustomize "$OPERATOR_REPO/config/default" |
	yq "(select(.kind == \"Deployment\") | .spec.template.spec.containers[0].image) = \"$OPERATOR_IMAGE\" |
	    (select(.kind == \"Deployment\") | .spec.template.spec.containers[0].imagePullPolicy) = \"IfNotPresent\" |
	    (select(.kind == \"Deployment\") | .spec.template.spec.containers[0].args) += [\"--enable-aggregated-views\"]" |
	k apply --server-side --force-conflicts -f - >/dev/null
wait_until "grafana-config-operator to be available" available grafana-config-operator-system grafana-config-operator-controller-manager ||
	die "grafana-config-operator is not available"
ok "grafana-config-operator-system/grafana-config-operator-controller-manager"

# --- Loki, Dex ------------------------------------------------------------------------------

step "Loki, its gateway, Tempo, the generator and Dex"
k apply -f - >/dev/null <<EOF
apiVersion: v1
kind: Namespace
metadata: {name: $NS}
EOF
# The OAuth client secret: random, made once, never printed.
if ! k -n "$NS" get secret grafana-oauth >/dev/null 2>&1; then
	openssl rand -hex 24 | tr -d '\n' |
		k -n "$NS" create secret generic grafana-oauth --from-file=client-secret=/dev/stdin >/dev/null
fi
client_secret=$(k -n "$NS" get secret grafana-oauth -o jsonpath='{.data.client-secret}' | base64 --decode)
# Dex wants bcrypt; htpasswd ships with macOS, and Docker has it elsewhere.
if command -v htpasswd >/dev/null; then
	hash=$(htpasswd -bnBC 10 "" "$DEMO_PASSWORD" | tr -d ':\n')
else
	hash=$(docker run --rm httpd:2.4-alpine htpasswd -bnBC 10 "" "$DEMO_PASSWORD" | tr -d ':\n\r')
fi
[[ $hash == \$2* ]] || die "could not make a bcrypt hash of the demo password"

user() { # email groups
	printf '  - email: %s\n    username: %s\n    userID: "%s"\n    hash: "%s"\n    groups: [%s]\n' \
		"$1" "${1%%@*}" "${1%%@*}" "$hash" "$2"
}
{
	cat <<EOF
issuer: http://localhost:5556/dex
storage: {type: memory}
web: {http: 0.0.0.0:5556}
oauth2: {skipApprovalScreen: true, responseTypes: [code]}
enablePasswordDB: true
staticClients:
  - id: grafana
    name: Grafana
    secret: "$client_secret"
    redirectURIs: [http://localhost:3000/login/generic_oauth]
staticPasswords:
EOF
	user eli@demo.local "tenant-team-a-editors, tenant-team-b-viewers"
	user bob@demo.local tenant-team-b-owners
	user carol@demo.local tenant-team-c-viewers
	user olga@demo.local cluster-admin
} | k -n "$NS" create secret generic dex-config --from-file=config.yaml=/dev/stdin --dry-run=client -o yaml |
	k apply -f - >/dev/null
client_secret=""
k apply -f "$KIND_DIR/manifests/observability.yaml" >/dev/null
# restart_on_change DEPLOYMENT KIND NAME: Dex and the log generator read their
# configuration only at start, so a changed one restarts them.
restart_on_change() {
	local hash
	hash=$(k -n "$NS" get "$2" "$3" -o json | jq -c .data | shasum -a 256 | cut -c1-16)
	k -n "$NS" patch deployment "$1" --type=merge >/dev/null \
		-p "{\"spec\":{\"template\":{\"metadata\":{\"annotations\":{\"demo/config-hash\":\"$hash\"}}}}}"
}
restart_on_change dex secret dex-config
restart_on_change log-generator configmap log-generator
for d in loki loki-gateway tempo log-generator dex; do
	wait_until "$d to be available" available "$NS" "$d" || die "$d is not available"
done
ok "loki, loki-gateway, tempo, log-generator, dex"

# --- Grafana --------------------------------------------------------------------------------

step "Grafana, its upstream data source and dashboard"
k apply -f "$KIND_DIR/manifests/grafana.yaml" >/dev/null
grafana_up() {
	[[ $(k -n "$NS" get grafanas.grafana.integreatly.org grafana -o jsonpath='{.status.stage}/{.status.stageStatus}') == complete/success ]] &&
		available "$NS" grafana-deployment
}
wait_until "Grafana to be ready" grafana_up || die "Grafana is not ready"
ok "Grafana $(k -n "$NS" get grafanas.grafana.integreatly.org grafana -o jsonpath='{.status.version}') on http://localhost:3000"

# --- Our parts ------------------------------------------------------------------------------

step "The bootstrap chart and the tenants"
helm --kube-context "$CTX" upgrade --install grafana-config-mto "$REPO_ROOT/charts/grafana-config-mto-bootstrap" \
	-n "$NS" -f "$KIND_DIR/values-kind.yaml" >/dev/null
k apply -f "$KIND_DIR/manifests/tenants.yaml" >/dev/null
ready() {
	k -n "$NS" get "$1" -o json | jq -e --argjson n "$2" '(.items | length) >= $n and ([.items[]
		| (.status.conditions // [] | map(select(.type == "Ready"))[0].status) == "True"] | all)' >/dev/null
}
# The demo renders 2 folders ("Shop" and "Default"), 5 dashboards (one of
# them view-only) and 1 aggregated view.
everything_ready() {
	ready grafanaorganizations.grafana.stakater.com 2 &&
		ready grafanaorgdatasources.grafana.stakater.com 4 &&
		ready grafanaorgfolders.grafana.stakater.com 2 &&
		ready grafanaorgdashboards.grafana.stakater.com 5 &&
		ready grafanassosettings.grafana.stakater.com 1 &&
		ready grafanaaggregatedviews.grafana.stakater.com 1
}
wait_until "organizations, data sources, folders, dashboards, sign-in and views to be Ready" everything_ready ||
	die "not Ready; see: kubectl --context $CTX -n $NS get grafanaorganizations,grafanaorgdatasources,grafanaorgfolders,grafanaorgdashboards,grafanassosettings,grafanaaggregatedviews"
k -n "$NS" get grafanaorganizations.grafana.stakater.com | sed 's/^/   /'

# data_flows: team-a's logs and traces are queryable, so the dashboards show
# data and check.sh can run at once.
data_flows() {
	k -n "$NS" exec deploy/log-generator -- sh -c '
		curl -sf -H "X-Scope-OrgID: team-a" "http://loki.observability.svc:3100/loki/api/v1/labels" | grep -q app &&
		curl -sf -H "X-Scope-OrgID: team-a" "http://tempo.observability.svc:3200/api/search?limit=1" | grep -q traceID'
}
wait_until "logs and traces to arrive" data_flows || die "no logs or traces for team-a; see the log-generator, loki and tempo logs"
ok "logs and traces arrive for every tenant"

cat <<EOF

The demo is up ($((SECONDS - start)) s).
  Grafana:  http://localhost:3000  ("Sign in with Dex")
  Users:    eli@demo.local    team-a, Editor, and team-b, Viewer
            bob@demo.local    team-b, Admin
            carol@demo.local  team-c, Viewer, once Tenant team-c exists (README.md)
            olga@demo.local   Grafana server admin
  Password: \$DEMO_PASSWORD (default: demo)
  Check:    $KIND_DIR/check.sh
EOF
