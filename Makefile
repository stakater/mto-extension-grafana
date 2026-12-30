.DEFAULT_GOAL := help

.PHONY: help
help: ## Show the targets.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-18s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

.PHONY: test-chart
test-chart: ## Render the bootstrap chart's gotemplates as Template Operator v2 does, and test the demo scripts' jq helpers (needs helm, bash, jq).
	cd hack/grafana-config-demo/render && go test -count=1 ./...

# The full-stack e2e suite (test/e2e/README.md) runs on its own kind cluster
# and never uses the current kubeconfig context: kind writes the cluster's
# kubeconfig to E2E_KUBECONFIG, not to ~/.kube/config, and the suite asks kind
# for it. The targets reuse or delete only a cluster made from
# test/e2e/kind-config.yaml (check-cluster.sh).
#
# refs.env pins the commits of grafana-config-operator and
# template-operator-v2 the suite builds: OPERATOR_REF and TOV2_REF. Set them
# on the command line to try other commits. OPERATOR_REPO and TOV2_REPO are
# the checkouts they are taken from with git archive.
include test/e2e/refs.env
OPERATOR_REPO ?= $(CURDIR)/../grafana-config-operator
TOV2_REPO ?= $(CURDIR)/../template-operator-v2
KIND ?= kind
E2E_KIND_CLUSTER ?= mto-extension-grafana-e2e
E2E_KUBECONFIG ?= $(CURDIR)/test/e2e/bin/$(E2E_KIND_CLUSTER).kubeconfig
# E2E_TIMEOUT bounds the suite, setup included: Ginkgo then stops it and still
# writes the report and the diagnostics. Keep it well below the CI job's
# timeout-minutes. GINKGO_ARGS passes Ginkgo flags, for example
# GINKGO_ARGS='-ginkgo.focus=Sign-in'.
E2E_TIMEOUT ?= 45m
GINKGO_ARGS ?=
# E2E_KEEP_CLUSTER=true keeps the cluster after the run, to debug or to run
# again; a failed spec's diagnostics and the JSON report go to
# E2E_DIAGNOSTICS_DIR.
E2E_KEEP_CLUSTER ?= false
E2E_DIAGNOSTICS_DIR ?= $(CURDIR)/test/e2e/diagnostics

.PHONY: setup-test-e2e
setup-test-e2e: ## Create the e2e kind cluster, or reuse the one test/e2e/kind-config.yaml made.
	@command -v $(KIND) >/dev/null 2>&1 || { echo "kind is not installed."; exit 1; }
	@if $(KIND) get clusters 2>/dev/null | grep -qx '$(E2E_KIND_CLUSTER)'; then \
		test/e2e/check-cluster.sh "$(KIND)" "$(E2E_KIND_CLUSTER)" && \
		echo "Kind cluster '$(E2E_KIND_CLUSTER)' already exists. Skipping creation."; \
	else \
		mkdir -p "$(dir $(E2E_KUBECONFIG))" && \
		echo "Creating Kind cluster '$(E2E_KIND_CLUSTER)'..." && \
		$(KIND) create cluster --name $(E2E_KIND_CLUSTER) --config test/e2e/kind-config.yaml --kubeconfig "$(E2E_KUBECONFIG)"; \
	fi

.PHONY: test-e2e
test-e2e: setup-test-e2e ## Run the full-stack e2e suite on the kind cluster: Tenants, Template Operator v2, the chart, grafana-config-operator, Grafana and Dex.
	@mkdir -p "$(E2E_DIAGNOSTICS_DIR)"; status=0; \
	cd test/e2e && KIND=$(KIND) E2E_KIND_CLUSTER=$(E2E_KIND_CLUSTER) E2E_DIAGNOSTICS_DIR="$(E2E_DIAGNOSTICS_DIR)" \
		OPERATOR_REPO="$(OPERATOR_REPO)" OPERATOR_REF="$(OPERATOR_REF)" TOV2_REPO="$(TOV2_REPO)" TOV2_REF="$(TOV2_REF)" \
		go test -tags=e2e . -v -count=1 -timeout 0 -ginkgo.timeout=$(E2E_TIMEOUT) -ginkgo.v \
		-ginkgo.json-report="$(E2E_DIAGNOSTICS_DIR)/report.json" $(GINKGO_ARGS) || status=$$?; \
	cd $(CURDIR); if [ "$(E2E_KEEP_CLUSTER)" != "true" ]; then $(MAKE) cleanup-test-e2e; fi; \
	exit $$status

.PHONY: test-e2e-unit
test-e2e-unit: ## Run the e2e suite's own unit tests (the cluster guard, run, the token reader); needs no cluster.
	cd test/e2e && go vet -tags=e2e ./... && test -z "$$(gofmt -l .)" && \
		go test -tags=e2e -count=1 -race -run 'TestOwnCluster|TestRunEndsTheWholeCommand|TestJWTClaims' .

.PHONY: cleanup-test-e2e
cleanup-test-e2e: ## Delete the e2e kind cluster.
	@if $(KIND) get clusters 2>/dev/null | grep -qx '$(E2E_KIND_CLUSTER)'; then \
		test/e2e/check-cluster.sh "$(KIND)" "$(E2E_KIND_CLUSTER)" && \
		$(KIND) delete cluster --name $(E2E_KIND_CLUSTER) --kubeconfig "$(E2E_KUBECONFIG)"; \
	else \
		echo "No Kind cluster '$(E2E_KIND_CLUSTER)': nothing to delete."; \
	fi
