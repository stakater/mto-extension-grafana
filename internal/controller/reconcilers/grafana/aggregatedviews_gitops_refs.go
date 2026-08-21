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
	unionByBaseUID map[string]*unionTraceTemplate,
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

	classify := func(node *ajson.Node) {
		uid, form := dsRefUID(node)
		switch form {
		case dsRefAbsent:
			return
		case dsRefStringForm:
			// Legacy name/UID-as-string refs are not rewritten: we cannot tell a
			// name from a UID, and guessing would point panels at the wrong data.
			reasons = append(reasons, fmt.Sprintf("datasource ref %q uses the legacy string form; use {\"type\":…,\"uid\":…}", uid))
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
			if _, ok := dsVarNames[templateVarName(uid)]; ok {
				return // resolves against the viewer's own org at view time
			}
			reasons = append(reasons, fmt.Sprintf("datasource ref %q names no datasource-type template variable", uid))
			return
		}
		if isMirrorUID(uid) {
			reasons = append(reasons, fmt.Sprintf("datasource ref %q is an operator-derived UID; author the BASE datasource UID instead", uid))
			return
		}
		allowed, known := dsAllowed[uid]
		if !known {
			reasons = append(reasons, fmt.Sprintf("unresolvable datasource ref %q: no synchronized GrafanaDatasource has that UID", uid))
			return
		}
		if _, planned := t.refPlans[uid]; planned {
			return
		}
		plan := &viewRefPlan{
			baseUID:        uid,
			allowedTenants: allowed,
		}
		if tmpl, ok := unionByBaseUID[uid]; ok && tmpl != nil {
			plan.unionUID = tmpl.uid
			plan.unionAllowedTenants = tmpl.allowedTenants
		}
		t.refPlans[uid] = plan
	}

	err = walkDashboardDSRefs(root, dashboardDSRefVisitor{
		visitPanel: func(panel *ajson.Node) error {
			if panel.HasKey("libraryPanel") {
				reasons = append(reasons, "uses a library panel (not shareable across orgs)")
			}
			if panel.HasKey("alert") {
				title, _ := stringKey(panel, "title")
				if title == "" {
					title = "(untitled)"
				}
				node, gErr := panel.GetKey("alert")
				if gErr != nil {
					return fmt.Errorf("getting panel alert block: %w", gErr)
				}
				if node != nil {
					if dErr := node.Delete(); dErr != nil {
						return fmt.Errorf("removing panel alert block: %w", dErr)
					}
					strippedAlerts = append(strippedAlerts, title)
				}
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
	for _, k := range []string{"status", "id"} {
		if root.HasKey(k) {
			if n, _ := root.GetKey(k); n != nil {
				_ = n.Delete()
			}
		}
	}
	return ensureDashboardTag(root, GitOpsViewDashboardTag)
}

// warnOnAggressiveRefresh logs and events a sub-30s refresh interval. The value
// is never rewritten: one author's setting becomes every recipient's polling
// rate against tenant-scoped backends, and they should know rather than have it
// silently changed.
func (r *AggregatedViewsReconciler) warnOnAggressiveRefresh(ctx context.Context, cr *extv1alpha1.Grafana, crKey, crName string, root *ajson.Node) {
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
		"resource", crName, "refresh", raw, "advisedMinimum", minSafeRefreshInterval.String())
	// Latched: this is a property of the dashboard, so it would otherwise post an
	// event on every reconcile — every 10s — for as long as the value stands.
	r.reportGitOpsViewEvent(cr, crKey, crName, "GitOpsViewDashboardAggressiveRefresh",
		fmt.Sprintf("dashboard %q refreshes every %s; every recipient's browser polls at that rate (advised minimum %s)",
			crName, raw, minSafeRefreshInterval.String()))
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
