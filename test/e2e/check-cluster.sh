#!/usr/bin/env bash
# Usage: check-cluster.sh KIND CLUSTER
#
# Exits 0 only when every node of the kind cluster CLUSTER carries the label
# that test/e2e/kind-config.yaml sets. The Makefile runs it before it reuses
# or deletes the e2e cluster, so it never touches a cluster of the same name
# that was made for something else. It only reads the cluster.
set -euo pipefail

kind=$1
cluster=$2
label=mto-extension-grafana.stakater.com/e2e=true

refuse() {
	echo "Refusing kind cluster '$cluster': $1." >&2
	echo "The e2e targets use only a cluster made from test/e2e/kind-config.yaml, whose nodes have the label $label." >&2
	echo "If '$cluster' is an old e2e cluster, delete it yourself: $kind delete cluster --name $cluster" >&2
	exit 1
}

kubeconfig=$(mktemp)
trap 'rm -f "$kubeconfig"' EXIT
"$kind" get kubeconfig --name "$cluster" >"$kubeconfig" 2>/dev/null || refuse "kind has no kubeconfig for it"
kubectl=(kubectl --kubeconfig "$kubeconfig" --context "kind-$cluster" --request-timeout=30s)
all=$("${kubectl[@]}" get nodes -o name) || refuse "its nodes cannot be read"
marked=$("${kubectl[@]}" get nodes -l "$label" -o name) || refuse "its nodes cannot be read"
[ -n "$all" ] || refuse "it has no nodes"
[ "$all" = "$marked" ] || refuse "not every node has the label $label"
