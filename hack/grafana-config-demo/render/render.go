// Package render executes the bootstrap chart's gotemplates the way Template
// Operator v2 does, so the chart's templates can be tested without a cluster.
// Its tests also run the demo scripts' jq helpers in lib.sh (bash and jq).
package render

import (
	"bytes"
	"fmt"
	"text/template"

	"github.com/Masterminds/sprig/v3"
)

// funcs is Template Operator v2's function map: Sprig without the functions
// it removes (internal/controller/controller_utils.go, SafeSprigFuncs).
func funcs() template.FuncMap {
	m := sprig.TxtFuncMap()
	delete(m, "env")
	delete(m, "expandenv")
	delete(m, "getHostByName")
	return m
}

// Template renders a gotemplate with parameters, with missingkey=error and
// the context Template Operator v2 builds (buildTemplateContext).
func Template(text string, parameters map[string]any) (string, error) {
	t, err := template.New("template").Funcs(funcs()).Option("missingkey=error").Parse(text)
	if err != nil {
		return "", fmt.Errorf("parsing the template: %w", err)
	}
	ctx := map[string]any{
		"parameters": parameters,
		"instance":   map[string]any{"name": "grafana-config-mto-parent", "namespace": "observability", "labels": map[string]any{}},
	}
	var out bytes.Buffer
	if err := t.Execute(&out, ctx); err != nil {
		return "", fmt.Errorf("executing the template: %w", err)
	}
	return out.String(), nil
}
