//go:build e2e

package e2e

// The fixture as Kubernetes objects: Dex's people, the Tenants and the
// upstream grafana-operator content.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/crypto/bcrypt"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

// tempLabel marks an upstream resource a spec made for itself. The next run
// on a kept cluster deletes what an interrupted run left with it.
const tempLabel = "mto-extension-grafana.stakater.com/e2e-temp"

// echoURL is the echo backend, in the cluster.
const echoURL = "http://echo." + ns + ".svc:8080"

// upstreamSecretName holds the value the metrics data source sends as
// X-Upstream-Secret.
const upstreamSecretName = "upstream-credentials"

// instanceSelector selects the upstream Grafana, as grafana-operator content
// does.
var instanceSelector = map[string]any{"matchLabels": map[string]any{"dashboards": grafanaName}}

// bcryptHash hashes a Dex password.
func bcryptHash(password string) string {
	GinkgoHelper()
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	Expect(err).NotTo(HaveOccurred())
	return string(h)
}

// dexConfig is Dex's configuration: Grafana as the one client, and every
// person of the fixture with their groups and the run's password hash.
func dexConfig(clientSecret, hash string) string {
	GinkgoHelper()
	users := make([]map[string]any, 0, len(people))
	for _, p := range people {
		login, _, _ := strings.Cut(p.email, "@")
		users = append(users, map[string]any{
			"email": p.email, "username": login, "userID": login, "hash": hash, "groups": p.groups,
		})
	}
	config := map[string]any{
		"issuer":           dexURL + "/dex",
		"storage":          map[string]any{"type": "memory"},
		"web":              map[string]any{"http": "0.0.0.0:5556"},
		"oauth2":           map[string]any{"skipApprovalScreen": true},
		"enablePasswordDB": true,
		"staticClients": []any{map[string]any{
			"id": "grafana", "name": "Grafana", "secret": clientSecret,
			"redirectURIs": []string{grafanaURL + "/login/generic_oauth"},
		}},
		"staticPasswords": users,
	}
	out, err := yaml.Marshal(config)
	Expect(err).NotTo(HaveOccurred())
	return string(out)
}

// tenant returns the Multi-Tenant Operator Tenant name.
func tenant(name string) *unstructured.Unstructured {
	t := object(tenantGroup, "Tenant", "", name)
	t.Object["spec"] = map[string]any{"quota": "small"}
	return t
}

// applyUpstreamContent applies the platform team's upstream data sources,
// folders and dashboards, and the Secret the metrics data source reads.
func applyUpstreamContent(ctx context.Context) {
	s := object(coreGroup, "Secret", ns, upstreamSecretName)
	s.Object["stringData"] = map[string]any{"UPSTREAM_KEY": upstreamSecretValue}
	apply(ctx, s)
	for _, d := range upstreamDatasources {
		apply(ctx, datasourceObject(d))
	}
	for name, title := range upstreamFolders {
		apply(ctx, folderObject(name, title))
	}
	for _, d := range upstreamDashboards {
		apply(ctx, dashboardObject(d))
	}
}

// datasourceObject is the GrafanaDatasource of d.
func datasourceObject(d upstreamDatasource) *unstructured.Unstructured {
	u := object(upstreamGroup, "GrafanaDatasource", ns, d.name)
	u.SetAnnotations(d.annotations)
	jsonData, secure := map[string]any{}, map[string]any{}
	// header puts a header into the next slot, 1, 2, 3: Grafana stops at the
	// first missing one. value, when not "", is the upstream's own value.
	header := func(name, value string) string {
		slot := fmt.Sprint(len(jsonData) + 1)
		jsonData["httpHeaderName"+slot] = name
		if value != "" {
			secure["httpHeaderValue"+slot] = value
		}
		return slot
	}
	ds := map[string]any{
		"uid": d.uid, "name": d.title, "type": d.typ, "access": "proxy", "url": echoURL + d.path,
		"jsonData": jsonData,
	}
	spec := map[string]any{"instanceSelector": instanceSelector, "datasource": ds}
	if !d.private {
		spec["allowCrossNamespaceImport"] = true
	}
	if !d.noTenantSlot {
		value := ""
		if d.ownHeaders {
			value = platformTenant
		}
		header("X-Scope-OrgID", value)
	}
	if d.ownHeaders {
		header("Authorization", platformToken)
	}
	if d.upstreamSecret {
		slot := header("X-Upstream-Secret", "${UPSTREAM_KEY}")
		spec["valuesFrom"] = []any{map[string]any{
			"targetPath": "secureJsonData.httpHeaderValue" + slot,
			"valueFrom":  map[string]any{"secretKeyRef": map[string]any{"name": upstreamSecretName, "key": "UPSTREAM_KEY"}},
		}}
	}
	if len(secure) > 0 {
		ds["secureJsonData"] = secure
	}
	u.Object["spec"] = spec
	return u
}

// folderObject is the GrafanaFolder name with title.
func folderObject(name, title string) *unstructured.Unstructured {
	u := object(upstreamGroup, "GrafanaFolder", ns, name)
	u.Object["spec"] = map[string]any{"instanceSelector": instanceSelector, "allowCrossNamespaceImport": true,
		"title": title}
	return u
}

// dashboardObject is the GrafanaDashboard of d: one panel that reads the
// panelDatasource data source.
func dashboardObject(d upstreamDashboard) *unstructured.Unstructured {
	u := object(upstreamGroup, "GrafanaDashboard", ns, d.name)
	u.SetAnnotations(d.annotations)
	source := datasourceByName(panelDatasource)
	ref := func() map[string]any { return map[string]any{"type": source.typ, "uid": source.uid} }
	model, err := json.Marshal(map[string]any{
		"uid": d.uid, "title": d.title, "schemaVersion": 39,
		"panels": []any{map[string]any{
			"type": "table", "title": "Traces", "gridPos": map[string]any{"x": 0, "y": 0, "w": 24, "h": 8},
			"datasource": ref(),
			"targets":    []any{map[string]any{"refId": "A", "datasource": ref(), "queryType": "traceql", "query": "{}"}},
		}},
	})
	if err != nil {
		Fail(fmt.Sprintf("encoding dashboard %s: %v", d.name, err))
	}
	spec := map[string]any{"instanceSelector": instanceSelector, "allowCrossNamespaceImport": true, "json": string(model)}
	if d.folder != "" {
		spec["folderRef"] = d.folder
	}
	u.Object["spec"] = spec
	return u
}
