#!/usr/bin/env bash
# Checks the tenant-readers chart with helm: lint, a default render, and the
# values that the chart must refuse. Needs helm 3; HELM names the binary
# (make test-chart sets it). The template bodies that template-operator-v2
# renders are tested in Go (tenantreaders_chart_test.go).
set -euo pipefail

helm="${HELM:-helm}"

chart="$(cd "$(dirname "$0")/.." && pwd)/charts/mto-extension-grafana-tenant-readers"
vap=(--api-versions admissionregistration.k8s.io/v1/ValidatingAdmissionPolicy)
failures=0

render() { "$helm" template t "$chart" "$@" 2>&1; }

# expect_ok NAME ARGS...: the render must succeed.
expect_ok() {
  local name=$1; shift
  if out=$(render "$@"); then
    echo "ok      $name"
  else
    echo "FAIL    $name: $out"; failures=$((failures + 1))
  fi
}

# expect_refused NAME TEXT ARGS...: the render must fail with TEXT.
expect_refused() {
  local name=$1 text=$2; shift 2
  if out=$(render "$@"); then
    echo "FAIL    $name: rendered, but must be refused"; failures=$((failures + 1))
  elif [[ "$out" != *"$text"* ]]; then
    echo "FAIL    $name: refused, but without \"$text\": $out"; failures=$((failures + 1))
  else
    echo "ok      $name"
  fi
}

rules() { printf -- '--set-json=rules=%s' "$1"; }

"$helm" lint "$chart" --set operatorNamespace=mto-system --set admissionPolicy.enabled=false >/dev/null
echo "ok      lint"

expect_ok "default" --set operatorNamespace=mto-system "${vap[@]}"
expect_ok "strict sync" --set operatorNamespace=mto-system --set sync.mode=strict "${vap[@]}"
expect_ok "no admission policy on an older cluster" --set operatorNamespace=mto-system --set admissionPolicy.enabled=false
expect_refused "admission policy without the API" "has no admissionregistration.k8s.io/v1 ValidatingAdmissionPolicy" \
  --set operatorNamespace=mto-system
expect_refused "no operatorNamespace" "operatorNamespace must be" "${vap[@]}"
expect_refused "bad operatorNamespace" "operatorNamespace must be" --set operatorNamespace=Bad_NS "${vap[@]}"
expect_refused "sync off" "sync.mode must be revert or strict" --set operatorNamespace=mto-system --set sync.mode=off "${vap[@]}"
expect_refused "admission policy as a string" "admissionPolicy.enabled must be true or false" \
  --set operatorNamespace=mto-system --set-string admissionPolicy.enabled=yes "${vap[@]}"
expect_refused "quote in the TO v2 namespace" "templateOperator.namespace must be" \
  --set operatorNamespace=mto-system --set "templateOperator.namespace=a'b" "${vap[@]}"
expect_refused "no rules" "between 1 and 16 rules" --set operatorNamespace=mto-system "$(rules '[]')" "${vap[@]}"
expect_refused "wildcard" "must not hold a wildcard" --set operatorNamespace=mto-system \
  "$(rules '[{"apiGroup":"loki.grafana.com","resource":"logs","resourceName":"*"}]')" "${vap[@]}"
expect_refused "{tenant} with a suffix" "must be exactly {tenant} or not hold it" --set operatorNamespace=mto-system \
  "$(rules '[{"apiGroup":"loki.grafana.com","resource":"logs","resourceName":"{tenant}-x"}]')" "${vap[@]}"
expect_refused "{tenant} in apiGroup" "apiGroup must not hold {tenant}" --set operatorNamespace=mto-system \
  "$(rules '[{"apiGroup":"{tenant}.example.com","resource":"logs","resourceName":"{tenant}"}]')" "${vap[@]}"
expect_refused "no {tenant}" "resource or resourceName must be exactly {tenant}" --set operatorNamespace=mto-system \
  "$(rules '[{"apiGroup":"loki.grafana.com","resource":"logs","resourceName":"tenant-x"}]')" "${vap[@]}"
expect_refused "missing field" "must all be set" --set operatorNamespace=mto-system \
  "$(rules '[{"apiGroup":"loki.grafana.com","resource":"logs"}]')" "${vap[@]}"

if [ "$failures" -gt 0 ]; then
  echo "$failures chart check(s) failed"
  exit 1
fi
echo "all chart checks passed"
