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
	"encoding/json"

	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

// revertGitOpsViewDrift restores a view copy a reader edited in the Grafana UI.
//
// Grafana's search listing carries no version, so drift costs one read per copy —
// hence the m-g--only scope. The revert drops the hash-cache entry so the ordinary
// push path re-asserts the source next cycle, keeping one writer of copies.
// A read failure is ignored on purpose: not knowing whether a copy drifted must
// never trigger a re-push, or a flaky Grafana reloads every reader's browser.
func (r *AggregatedViewsReconciler) revertGitOpsViewDrift(ctx context.Context, crKey string, orgID int64, uid string) {
	if !isGitOpsViewUID(uid) {
		return
	}
	cacheKey := aggregatedDashCacheKey(crKey, orgID, uid)
	wrote, known := r.dashVersionCache[cacheKey]
	if !known || wrote <= 0 {
		return // no baseline in this process; the next push establishes one
	}
	log := logf.FromContext(ctx).WithName("AggregatedViews.gitopsDrift")
	full, err := r.apiClient.GetDashboardFullInOrg(ctx, orgID, uid)
	if err != nil {
		// Not an error return: not knowing whether a copy drifted must never
		// trigger a re-push. Logged so a persistent read failure stays visible.
		log.V(1).Info("could not read a view copy to check for drift; leaving it alone this pass",
			"aggregatedOrgID", orgID, "uid", uid, "err", err.Error())
		return
	}
	if full == nil || len(full.Dashboard) == 0 {
		log.V(1).Info("view copy read returned no body; skipping the drift check",
			"aggregatedOrgID", orgID, "uid", uid)
		return
	}
	var body struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(full.Dashboard, &body); err != nil {
		log.V(1).Info("could not parse a view copy's body while checking for drift",
			"aggregatedOrgID", orgID, "uid", uid, "err", err.Error())
		return
	}
	if body.Version == wrote {
		return
	}
	log.Info(
		"GitOps view dashboard was edited in Grafana; reverting it to the source on the next reconcile",
		"aggregatedOrgID", orgID, "uid", uid, "wroteVersion", wrote, "foundVersion", body.Version)
	delete(r.dashHashCache, cacheKey)
	delete(r.dashVersionCache, cacheKey)
}

// storedDashboardVersion reads the version Grafana currently holds for a
// dashboard, or 0 when it cannot be determined. Callers must treat 0 as "no
// baseline" rather than as a version, so an unreadable dashboard never looks
// like a drifted one.
func (r *AggregatedViewsReconciler) storedDashboardVersion(ctx context.Context, orgID int64, uid string) int {
	log := logf.FromContext(ctx).WithName("AggregatedViews.gitopsDrift")
	full, err := r.apiClient.GetDashboardFullInOrg(ctx, orgID, uid)
	if err != nil {
		// No baseline is safe (see the caller), but a silent one would hide that
		// drift detection never armed.
		log.V(1).Info("could not read back the version just written; drift detection has no baseline for this copy",
			"aggregatedOrgID", orgID, "uid", uid, "err", err.Error())
		return 0
	}
	if full == nil || len(full.Dashboard) == 0 {
		log.V(1).Info("version read-back returned no body; no drift baseline for this copy",
			"aggregatedOrgID", orgID, "uid", uid)
		return 0
	}
	var body struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(full.Dashboard, &body); err != nil {
		log.V(1).Info("could not parse the version read-back; no drift baseline for this copy",
			"aggregatedOrgID", orgID, "uid", uid, "err", err.Error())
		return 0
	}
	return body.Version
}
