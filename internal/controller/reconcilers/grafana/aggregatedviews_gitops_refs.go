/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0
*/

package grafana

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spyzhov/ajson"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

// planViewDashboardRefs classifies every datasource ref in the body and records
// one plan per distinct base UID. It rides walkDashboardDSRefs — the SAME
// traversal the mirror rewriter and the shared scanner use — so the planner can
// never silently diverge from them on which nodes are inspected. Returns the
// titles of panels whose legacy alert block was removed.
func (r *AggregatedViewsReconciler) planViewDashboardRefs(
	t *viewDashboardTemplate,
	root *ajson.Node,
	dsAllowed map[string]map[string]struct{},
	dsTypes map[string]string,
	unionByBaseUID map[string]*unionTraceTemplate,
	refAliases map[string]string,
) ([]string, error) {
	var strippedAlerts []string
	var reasons []string

	dsVarNames := map[string]struct{}{}
	templatingItems, err := listItems(root, "templating")
	if err != nil {
		return nil, err
	}
	for _, item := range templatingItems {
		if typ, ok := stringKey(item, "type"); ok && typ == datasourceVarType {
			if name, ok := stringKey(item, "name"); ok && name != "" {
				dsVarNames[name] = struct{}{}
			}
		}
	}

	exportInputs, err := parseExportInputs(root)
	if err != nil {
		return nil, err
	}
	resolveExportInput := exportInputResolver(exportInputs, dsTypes)

	cl := &refClassifier{
		plans:          t.refPlans,
		literals:       t.refLiterals,
		dsAllowed:      dsAllowed,
		unionByBaseUID: unionByBaseUID,
		refAliases:     refAliases,
		dsVarNames:     dsVarNames,
		resolveExport:  resolveExportInput,
	}
	classify := cl.classify

	err = walkDashboardDSRefs(root, dashboardDSRefVisitor{
		visitPanel: func(panel *ajson.Node) error {
			if panel.HasKey("libraryPanel") {
				reasons = append(reasons, "uses a library panel (not shareable across orgs)")
			}
			stripped, err := stripLegacyAlert(panel)
			if err != nil {
				return err
			}
			if stripped != "" {
				strippedAlerts = append(strippedAlerts, stripped)
			}
			return nil
		},
		visitRefNode: func(node *ajson.Node) error {
			classify(node)
			return nil
		},
		visitTemplatingItem: func(item *ajson.Node) error {
			if typ, ok := stringKey(item, "type"); ok && typ == datasourceVarType {
				return nil // policy-exempt: resolves per viewer
			}
			classify(item)
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	reasons = append(reasons, cl.reasons...)
	if len(reasons) > 0 {
		sort.Strings(reasons)
		t.withheldReason = strings.Join(dedupeStrings(reasons), "; ")
	}
	return strippedAlerts, nil
}

// dsRefForm distinguishes the shapes a "datasource" value can take.
type dsRefForm int

const (
	dsRefAbsent dsRefForm = iota
	dsRefStringForm
	dsRefObjectNoUID
	dsRefObjectUID
)

// dsRefUID extracts node.datasource's UID and the form it was written in.
// Missing and null refs report dsRefAbsent: they resolve to the viewer org's
// default datasource, which is access-preserving.
func dsRefUID(node *ajson.Node) (string, dsRefForm) {
	if node == nil || !node.HasKey("datasource") {
		return "", dsRefAbsent
	}
	ds, err := node.GetKey("datasource")
	if err != nil || ds == nil || ds.Type() == ajson.Null {
		return "", dsRefAbsent
	}
	switch ds.Type() {
	case ajson.String:
		val, err := ds.GetString()
		if err != nil || val == "" {
			return "", dsRefAbsent
		}
		if _, ok := builtinDatasourceUIDs[val]; ok {
			return val, dsRefObjectUID // builtin in string form is fine
		}
		return val, dsRefStringForm
	case ajson.Object:
		if !ds.HasKey("uid") {
			return "", dsRefObjectNoUID
		}
		uid, err := ds.MustKey("uid").GetString()
		if err != nil {
			return "", dsRefObjectNoUID
		}
		return uid, dsRefObjectUID
	default:
		return "", dsRefAbsent
	}
}

// normalizeViewDashboardBody applies the recipient-independent rewrites: the
// mirror UID, removal of volatile fields, and the ownership tag. "version" is
// deliberately left alone — the push sets Overwrite, and both existing build
// paths keep author-supplied versions.
func normalizeViewDashboardBody(root *ajson.Node, mirrorUID string) error {
	if err := root.AppendObject("uid", ajson.StringNode("", mirrorUID)); err != nil {
		return fmt.Errorf("setting uid: %w", err)
	}
	// A stale "id" must not survive: Grafana resolves id before uid.
	for _, k := range []string{"status", "id", "__inputs", "__requires"} {
		if !root.HasKey(k) {
			continue
		}
		n, err := root.GetKey(k)
		if err != nil {
			return fmt.Errorf("getting %q: %w", k, err)
		}
		if n == nil {
			continue
		}
		if err := n.Delete(); err != nil {
			return fmt.Errorf("removing %q: %w", k, err)
		}
	}
	return ensureDashboardTag(root, GitOpsViewDashboardTag)
}

// warnOnAggressiveRefresh logs and events a sub-30s refresh interval. The value
// is never rewritten: one author's setting becomes every recipient's polling
// rate against tenant-scoped backends, and they should know rather than have it
// silently changed.
func (r *AggregatedViewsReconciler) warnOnAggressiveRefresh(ctx context.Context, cr *extv1alpha1.Grafana, crKey string, t *viewDashboardTemplate, root *ajson.Node) {
	raw, ok := stringKey(root, "refresh")
	if !ok || raw == "" {
		return
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 || d >= minSafeRefreshInterval {
		return
	}
	logf.FromContext(ctx).WithName("AggregatedViews.gitopsView").Info(
		"aggregate-view dashboard has an aggressive refresh interval; every recipient's browser will poll at this rate",
		"resource", t.crName, "refresh", raw, "advisedMinimum", minSafeRefreshInterval.String())
	// Latched: this is a property of the dashboard, so it would otherwise post an
	// event on every reconcile — every 10s — for as long as the value stands.
	r.reportGitOpsViewEvent(cr, t, crKey, "GitOpsViewDashboardAggressiveRefresh",
		fmt.Sprintf("refreshes every %s; every reader's browser polls at that rate (advised minimum %s)",
			raw, minSafeRefreshInterval.String()))
}

// dedupeStrings removes duplicates from a sorted slice, preserving order.
func dedupeStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for i, v := range in {
		if i > 0 && v == in[i-1] {
			continue
		}
		out = append(out, v)
	}
	return out
}

// gitOpsViewStatusList bounds a per-user status list the same way
// sharedWithheldForStatus does, so status size stays predictable.
func gitOpsViewStatusList(items []string) []string {
	if len(items) <= gitOpsViewWithheldStatusLimit {
		return items
	}
	out := make([]string, gitOpsViewWithheldStatusLimit, gitOpsViewWithheldStatusLimit+1)
	copy(out, items[:gitOpsViewWithheldStatusLimit])
	return append(out, fmt.Sprintf("+%d more (see logs)", len(items)-gitOpsViewWithheldStatusLimit))
}

// parseExportInputs reads the __inputs block Grafana writes when a dashboard is
// exported with "Export for sharing externally". Each entry replaces a concrete
// datasource with a ${NAME} placeholder and records only its plugin type.
func parseExportInputs(root *ajson.Node) (map[string]string, error) {
	out := map[string]string{}
	if root == nil || !root.HasKey("__inputs") {
		return out, nil
	}
	inputs, err := root.GetKey("__inputs")
	if err != nil {
		return nil, fmt.Errorf("getting __inputs: %w", err)
	}
	if inputs.Type() != ajson.Array {
		return out, nil
	}
	for i := 0; i < inputs.Size(); i++ {
		item, iErr := inputs.GetIndex(i)
		if iErr != nil {
			continue
		}
		typ, _ := stringKey(item, "type")
		name, okName := stringKey(item, "name")
		plugin, okPlugin := stringKey(item, "pluginId")
		if typ == datasourceVarType && okName && okPlugin {
			out[name] = plugin
		}
	}
	return out, nil
}

// exportInputResolver maps a ${NAME} placeholder back to a real base datasource
// UID by plugin type, so the export dialog's default toggle does not produce a
// dashboard we reject. Returns ("", "") when the name is not an export input, and
// ("", reason) when it cannot be resolved unambiguously.
func exportInputResolver(exportInputs, dsTypes map[string]string) func(string) (string, string) {
	return func(varName string) (string, string) {
		plugin, isInput := exportInputs[varName]
		if !isInput {
			return "", ""
		}
		candidates := make([]string, 0, len(dsTypes))
		for uid, typ := range dsTypes {
			if typ == plugin {
				candidates = append(candidates, uid)
			}
		}
		sort.Strings(candidates)
		switch len(candidates) {
		case 1:
			return candidates[0], ""
		case 0:
			return "", fmt.Sprintf("this dashboard was exported with Grafana's %q option and expects a %q datasource for %q, but no synchronized GrafanaDatasource of that type exists",
				"Export for sharing externally", plugin, varName)
		default:
			return "", fmt.Sprintf("this dashboard was exported with Grafana's %q option; %q could be any of %v — re-export with that option OFF, or write the datasource uid directly",
				"Export for sharing externally", varName, candidates)
		}
	}
}

// stripLegacyAlert removes a panel's pre-unified-alerting "alert" block and
// returns the panel title when one was removed. Pushing the block into N orgs
// would create N sets of alert rules, and the ref traversal never descends into
// it, so its inner datasource refs would go unclassified.
func stripLegacyAlert(panel *ajson.Node) (string, error) {
	if panel == nil || !panel.HasKey("alert") {
		return "", nil
	}
	title, _ := stringKey(panel, "title")
	if title == "" {
		title = "(untitled)"
	}
	node, err := panel.GetKey("alert")
	if err != nil {
		return "", fmt.Errorf("getting panel alert block: %w", err)
	}
	if node == nil {
		return "", nil
	}
	if err := node.Delete(); err != nil {
		return "", fmt.Errorf("removing panel alert block: %w", err)
	}
	return title, nil
}

// refClassifier classifies one dashboard's datasource refs, accumulating a plan
// per referenced base datasource and a reason per ref it refuses. Extracted from
// planViewDashboardRefs so the ref-shape taxonomy lives in one testable place
// rather than inflating its caller.
type refClassifier struct {
	plans          map[string]*viewRefPlan
	literals       map[string]string // ref as written -> base UID
	dsAllowed      map[string]map[string]struct{}
	unionByBaseUID map[string]*unionTraceTemplate
	refAliases     map[string]string
	dsVarNames     map[string]struct{}
	resolveExport  func(string) (string, string)
	reasons        []string
}

func (c *refClassifier) classify(node *ajson.Node) {
	uid, form := dsRefUID(node)
	written := uid // the exact string in the body, before any normalization
	switch form {
	case dsRefAbsent:
		return
	case dsRefStringForm:
		// Legacy name/UID-as-string refs are not rewritten: we cannot tell a
		// name from a UID, and guessing would point panels at the wrong data.
		c.reasons = append(c.reasons, fmt.Sprintf("datasource ref %q uses the legacy string form; use {\"type\":…,\"uid\":…}", uid))
		return
	case dsRefObjectNoUID:
		return // nothing org-specific to resolve; Grafana falls back per-org
	}
	if uid == "" {
		return
	}
	if _, ok := builtinDatasourceUIDs[uid]; ok {
		return
	}
	if strings.HasPrefix(uid, "$") {
		name := templateVarName(uid)
		if _, ok := c.dsVarNames[name]; ok {
			return // resolves against the viewer's own org at view time
		}
		if base, problem := c.resolveExport(name); base != "" || problem != "" {
			if problem != "" {
				c.reasons = append(c.reasons, problem)
				return
			}
			uid = base // treat it as if the author had written the base UID
		} else {
			c.reasons = append(c.reasons, fmt.Sprintf("datasource ref %q names no datasource-type template variable", uid))
			return
		}
	}
	// Normalize whichever form the author wrote (base, tenant-scoped, or an
	// operator-derived mirror UID from an exported dashboard) to the base UID.
	if base, ok := c.refAliases[uid]; ok {
		uid = base
	}
	// Record any form that is not already the base, so the renderer can find and
	// rewrite the literal it will actually encounter in the body.
	if written != uid && c.literals != nil {
		c.literals[written] = uid
	}
	allowed, known := c.dsAllowed[uid]
	if !known {
		if isMirrorUID(uid) {
			c.reasons = append(c.reasons, fmt.Sprintf("datasource ref %q is an operator-derived UID that matches no known datasource; author the BASE datasource UID", uid))
			return
		}
		c.reasons = append(c.reasons, fmt.Sprintf("unresolvable datasource ref %q: no synchronized GrafanaDatasource has that UID", uid))
		return
	}
	if _, planned := c.plans[uid]; planned {
		return
	}
	plan := &viewRefPlan{
		baseUID:        uid,
		allowedTenants: allowed,
	}
	if tmpl, ok := c.unionByBaseUID[uid]; ok && tmpl != nil {
		plan.unionUID = tmpl.uid
		plan.unionAllowedTenants = tmpl.allowedTenants
	}
	c.plans[uid] = plan
}
