.DEFAULT_GOAL := help

.PHONY: help
help: ## Show the targets.
	@awk 'BEGIN {FS = ":.*##"; printf "\nUsage:\n  make \033[36m<target>\033[0m\n"} /^[a-zA-Z_0-9-]+:.*?##/ { printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

.PHONY: test-chart
test-chart: ## Render the bootstrap chart's gotemplates as Template Operator v2 does (needs helm).
	cd hack/grafana-config-demo/render && go test -count=1 ./...
