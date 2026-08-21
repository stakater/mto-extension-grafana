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
	full, err := r.apiClient.GetDashboardFullInOrg(ctx, orgID, uid)
	if err != nil || full == nil || len(full.Dashboard) == 0 {
		return
	}
	var body struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(full.Dashboard, &body); err != nil {
		return
	}
	if body.Version == wrote {
		return
	}
	logf.FromContext(ctx).WithName("AggregatedViews.gitopsDrift").Info(
		"GitOps view dashboard was edited in Grafana; reverting it to the source on the next reconcile",
		"aggregatedOrgID", orgID, "uid", uid, "wroteVersion", wrote, "foundVersion", body.Version)
	delete(r.dashHashCache, cacheKey)
	delete(r.dashVersionCache, cacheKey)
}
