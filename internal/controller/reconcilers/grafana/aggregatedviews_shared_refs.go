/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package grafana

import (
	"fmt"
	"strings"

	"github.com/spyzhov/ajson"

	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// builtinDatasourceUIDs are Grafana's built-in datasource identifiers. They
// exist in every org and reference no tenant data, so refs to them are allowed
// and contribute no tenants to a shared dashboard's qualification set. The
// "-- Grafana --" entry is load-bearing: the Grafana UI auto-adds an
// "Annotations & Alerts" entry referencing it to every dashboard it creates,
// so treating it as unresolvable would make every UI-created dashboard
// unshareable.
var builtinDatasourceUIDs = map[string]struct{}{
	"grafana":         {},
	"-- Grafana --":   {},
	"-- Mixed --":     {},
	"-- Dashboard --": {},
}

// sharedWithheldStatusLimit bounds status.sharedWithheld so a pathological
// author can't bloat the CR status; overflow is summarized.
const sharedWithheldStatusLimit = 5

// sharedItem is one user-authored dashboard prepared for propagation into
// qualifying recipients' aggregate-view orgs.
type sharedItem struct {
	authorLogin string
	sourceUID   string
	mirrorUID   string
	title       string

	// referencedTenants is the set of tenant names whose mirror datasources the
	// dashboard's panels query. A recipient qualifies only when their tenant set
	// covers it. Zero-contributing-ref dashboards carry the author's full tenant
	// set (conservative default).
	referencedTenants map[string]struct{}

	// unionUIDs are cross-tenant union datasource UIDs (m-u-) the dashboard
	// references. Each is re-checked per recipient: the recipient must qualify
	// for that union datasource in their own org or the panels would break.
	unionUIDs []string

	req *api.GrafanaDashboardRequest
}

// sharedBundle is the discovery result for one author's aggregate-view org.
type sharedBundle struct {
	authorLogin string

	// complete is false when any read in this author's org failed (search, a
	// dashboard fetch, author tenant resolution), so the propagation set may be
	// missing items. While ANY bundle is incomplete, shared-copy deletion is
	// skipped everywhere (m-s- protection) — an unreadable author org must not
	// wipe their dashboards from every recipient's view.
	complete bool

	items []sharedItem

	// withheld records dashboards deterministically excluded from sharing
	// ("<title-or-uid>: <reason>"), e.g. an unresolvable datasource ref or a
	// library panel. These are surfaced in the author's status, not treated as
	// errors — they do not affect completeness.
	withheld []string

	buildErrs []error
}

// sharedRefScan accumulates the classification of every datasource reference
// in one dashboard, per the ref-shape taxonomy in the plan.
type sharedRefScan struct {
	// reverse maps mirror datasource UID → tenant name (built from the phase-1
	// bundles); knownUnionUIDs holds the union datasource UIDs built this cycle.
	reverse        map[string]string
	knownUnionUIDs map[string]struct{}

	tenants   map[string]struct{}
	unionUIDs map[string]struct{}
	// reasons are unshareable-ref findings; any entry withholds the dashboard.
	reasons []string
	// dsVarNames are templating variables of type "datasource" — refs through
	// them are access-preserving by construction (they resolve against the
	// viewer's own org at view time) and contribute no tenants.
	dsVarNames map[string]struct{}
}

// scanSharedDashboardRefs classifies every datasource ref in the dashboard per
// the ref-shape taxonomy. It rides walkDashboardDSRefs — the SAME traversal the
// mirror UID rewriter uses — so the scanner and the rewriter can never silently
// diverge on which nodes are inspected. reverse maps mirror datasource UID →
// tenant name; knownUnionUIDs holds the union datasource UIDs built this cycle.
func scanSharedDashboardRefs(root *ajson.Node, reverse map[string]string, knownUnionUIDs map[string]struct{}) (*sharedRefScan, error) {
	scan := &sharedRefScan{
		reverse:        reverse,
		knownUnionUIDs: knownUnionUIDs,
		tenants:        map[string]struct{}{},
		unionUIDs:      map[string]struct{}{},
		dsVarNames:     map[string]struct{}{},
	}
	if root == nil {
		return scan, nil
	}

	// Pass 1: collect datasource-type template variables so $var refs through
	// them classify as allowed. Their own saved selection (current.value) is
	// deliberately ignored: it resolves per-viewer, and a stale selection in a
	// recipient's org prompts a re-pick — broken selection, never foreign data.
	templatingItems, err := listItems(root, "templating")
	if err != nil {
		return nil, err
	}
	for _, item := range templatingItems {
		if typ, ok := stringKey(item, "type"); ok && typ == datasourceVarType {
			if name, ok := stringKey(item, "name"); ok && name != "" {
				scan.dsVarNames[name] = struct{}{}
			}
		}
	}

	err = walkDashboardDSRefs(root, dashboardDSRefVisitor{
		visitPanel: func(panel *ajson.Node) error {
			// Library panels are org-scoped entities that do not exist in the
			// recipient's org; propagating would render a broken panel. Fail closed.
			if panel.HasKey("libraryPanel") {
				scan.reasons = append(scan.reasons, "uses a library panel (not shareable across orgs)")
			}
			return nil
		},
		visitRefNode: func(node *ajson.Node) error {
			scan.classifyNodeRef(node)
			return nil
		},
		visitTemplatingItem: func(item *ajson.Node) error {
			// Datasource-type variables are policy-exempt: they resolve
			// per-viewer, so even a stray "datasource" key must not withhold.
			if typ, ok := stringKey(item, "type"); ok && typ == datasourceVarType {
				return nil
			}
			scan.classifyNodeRef(item)
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	return scan, nil
}

// classifyNodeRef classifies node.datasource per the ref-shape taxonomy.
// Missing and null refs are allowed (they resolve to the viewer org's default
// datasource at view time — access-preserving, no tenants contributed).
func (s *sharedRefScan) classifyNodeRef(node *ajson.Node) {
	if node == nil || !node.HasKey("datasource") {
		return
	}
	ds, err := node.GetKey("datasource")
	if err != nil || ds == nil || ds.Type() == ajson.Null {
		return
	}
	switch ds.Type() {
	case ajson.String:
		val, err := ds.GetString()
		if err != nil {
			return
		}
		s.classifyUID(val)
	case ajson.Object:
		if !ds.HasKey("uid") {
			// Object ref without a uid has nothing org-specific to resolve;
			// Grafana falls back per-org. Allowed, no tenants.
			return
		}
		uid, err := ds.MustKey("uid").GetString()
		if err != nil {
			return
		}
		s.classifyUID(uid)
	default:
	}
}

func (s *sharedRefScan) classifyUID(uid string) {
	if uid == "" {
		return
	}
	if _, ok := builtinDatasourceUIDs[uid]; ok {
		return
	}
	if strings.HasPrefix(uid, "$") {
		name := templateVarName(uid)
		if _, ok := s.dsVarNames[name]; ok {
			return // defined datasource variable — access-preserving by construction
		}
		s.reasons = append(s.reasons, fmt.Sprintf("datasource ref %q names no datasource-type template variable", uid))
		return
	}
	if _, ok := s.knownUnionUIDs[uid]; ok {
		s.unionUIDs[uid] = struct{}{}
		return
	}
	if tenant, ok := s.reverse[uid]; ok {
		s.tenants[tenant] = struct{}{}
		return
	}
	s.reasons = append(s.reasons, fmt.Sprintf("unresolvable datasource ref %q", uid))
}

// templateVarName extracts the variable name from "$name", "${name}" or
// "${name:format}" refs.
func templateVarName(ref string) string {
	name := strings.TrimPrefix(ref, "$")
	if strings.HasPrefix(name, "{") && strings.HasSuffix(name, "}") {
		name = name[1 : len(name)-1]
		if idx := strings.IndexByte(name, ':'); idx >= 0 {
			name = name[:idx]
		}
	}
	return name
}

func stringKey(node *ajson.Node, key string) (string, bool) {
	if node == nil || !node.HasKey(key) {
		return "", false
	}
	v, err := node.GetKey(key)
	if err != nil || v.Type() != ajson.String {
		return "", false
	}
	s, err := v.GetString()
	if err != nil {
		return "", false
	}
	return s, true
}
