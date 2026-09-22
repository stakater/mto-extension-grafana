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
	"errors"
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// driftClient serves one dashboard body at a controllable version and counts the
// reads, so a spec can assert both the revert decision and its cost.
type driftClient struct {
	*utils.FullMockGrafanaClient
	version  int
	fetchErr error
	empty    bool
	fetches  int
}

func (m *driftClient) GetDashboardFullInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDashboardFull, error) {
	m.fetches++
	if m.fetchErr != nil {
		return nil, m.fetchErr
	}
	if m.empty {
		return &api.GrafanaDashboardFull{}, nil
	}
	return &api.GrafanaDashboardFull{
		Dashboard: []byte(fmt.Sprintf(`{"uid":%q,"title":"Traces","version":%d}`, uid, m.version)),
	}, nil
}

var _ = Describe("reverting reader edits to GitOps view copies", Label("unit"), Label("aggregator"), func() {
	const (
		crKey = "ns/cr"
		orgID = int64(90)
	)
	var (
		uid      string
		cacheKey string
		mock     *driftClient
		r        *AggregatedViewsReconciler
	)

	BeforeEach(func() {
		uid = deriveGitOpsViewUID("traces")
		cacheKey = aggregatedDashCacheKey(crKey, orgID, uid)
		mock = &driftClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(), version: 7}
		r = &AggregatedViewsReconciler{
			apiClient:        mock,
			dashHashCache:    map[string]string{cacheKey: "pushed-hash"},
			dashVersionCache: map[string]int{cacheKey: 7},
		}
	})

	It("leaves an untouched copy alone, and never re-pushes it", func() {
		r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, uid)
		Expect(mock.fetches).To(Equal(1))
		Expect(r.dashHashCache).To(HaveKey(cacheKey),
			"an unchanged copy must keep its cached hash, or every cycle re-pushes and reloads browsers")
		Expect(r.dashVersionCache).To(HaveKeyWithValue(cacheKey, 7))
	})

	It("reverts a copy a reader saved over", func() {
		mock.version = 8 // Grafana bumps the version on every save
		r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, uid)
		Expect(r.dashHashCache).NotTo(HaveKey(cacheKey),
			"dropping the cached hash is what makes the next reconcile re-assert the source")
		Expect(r.dashVersionCache).NotTo(HaveKey(cacheKey))
	})

	It("also reverts when a reader rolled the copy BACK to an older version", func() {
		mock.version = 3
		r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, uid)
		Expect(r.dashHashCache).NotTo(HaveKey(cacheKey),
			"any version we did not write is drift, in either direction")
	})

	It("does not touch other mirror classes, and does not even read them", func() {
		for _, other := range []string{
			deriveMirrorUID("alpha", "d1"),
			deriveUnionMirrorUID("tempo"),
			deriveSharedMirrorUID("alice", "d1"),
			"users-own-dashboard",
		} {
			key := aggregatedDashCacheKey(crKey, orgID, other)
			r.dashHashCache[key] = "h"
			r.dashVersionCache[key] = 1
			r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, other)
			Expect(r.dashHashCache).To(HaveKey(key))
		}
		Expect(mock.fetches).To(BeZero(),
			"the read costs one call per copy per cycle, so it must be scoped to the class that needs it")
	})

	It("does nothing without a baseline, so a fresh process never re-pushes everything", func() {
		delete(r.dashVersionCache, cacheKey)
		r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, uid)
		Expect(mock.fetches).To(BeZero(), "no baseline means nothing to compare; do not even read")
		Expect(r.dashHashCache).To(HaveKey(cacheKey))
	})

	It("ignores a read failure rather than re-pushing on uncertainty", func() {
		mock.fetchErr = errors.New("grafana unreachable")
		r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, uid)
		Expect(r.dashHashCache).To(HaveKey(cacheKey),
			"a flaky read must not reload every reader's browser")
	})

	It("ignores an empty or unparseable body", func() {
		mock.empty = true
		r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, uid)
		Expect(r.dashHashCache).To(HaveKey(cacheKey))
	})
})

// driftSweepClient drives the whole cleanup sweep: it lists a present, expected
// copy and serves it at a drifted version.
type driftSweepClient struct {
	*utils.FullMockGrafanaClient
	hits    []*api.GrafanaSearchResult
	version int
	deleted []string
}

func (m *driftSweepClient) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if params.ToMap()["type"] == string(api.GrafanaSearchTypeFolder) {
		return nil, nil
	}
	return m.hits, nil
}

func (m *driftSweepClient) GetDashboardFullInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDashboardFull, error) {
	return &api.GrafanaDashboardFull{
		Dashboard: []byte(fmt.Sprintf(`{"uid":%q,"version":%d}`, uid, m.version)),
	}, nil
}

func (m *driftSweepClient) DeleteDashboardInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleted = append(m.deleted, uid)
	return &api.GrafanaDefaultResponse{}, nil
}

var _ = Describe("drift detection inside the orphan sweep", Label("unit"), Label("aggregator"), func() {
	const crKey, orgID = "ns/cr", int64(90)

	It("reverts a drifted copy without deleting it", func() {
		uid := deriveGitOpsViewUID("traces")
		key := aggregatedDashCacheKey(crKey, orgID, uid)
		mock := &driftSweepClient{
			FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			hits:                  []*api.GrafanaSearchResult{{UID: uid, Type: api.GrafanaSearchTypeDashboard}},
			version:               99, // a reader saved over it
		}
		r := &AggregatedViewsReconciler{
			apiClient:        mock,
			dashHashCache:    map[string]string{key: "pushed-hash"},
			dashVersionCache: map[string]int{key: 7},
		}

		r.cleanupOrphanMirrorContent(context.TODO(), crKey, orgID,
			map[string]struct{}{}, map[string]struct{}{uid: {}}, map[string]struct{}{}, true, false)

		Expect(mock.deleted).To(BeEmpty(), "a drifted copy is re-asserted, never deleted")
		Expect(r.dashHashCache).NotTo(HaveKey(key), "the next reconcile re-pushes the source content")
	})
})

// reconcileDriftClient drives whole reconciles and models Grafana's version
// bump on save, so a spec can watch a reader's edit get reverted end to end.
type reconcileDriftClient struct {
	*utils.FullMockGrafanaClient
	memberships []*api.GrafanaUserOrgMembership
	stored      map[string]string // uid -> title currently in Grafana
	versions    map[string]int
	pushes      int
}

func (m *reconcileDriftClient) GetUserOrgs(_ context.Context, _ int64) ([]*api.GrafanaUserOrgMembership, error) {
	return m.memberships, nil
}

func (m *reconcileDriftClient) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if params.ToMap()["type"] == string(api.GrafanaSearchTypeFolder) {
		return nil, nil
	}
	out := make([]*api.GrafanaSearchResult, 0, len(m.stored))
	for uid := range m.stored {
		out = append(out, &api.GrafanaSearchResult{UID: uid, Type: api.GrafanaSearchTypeDashboard})
	}
	return out, nil
}

func (m *reconcileDriftClient) GetDashboardFullInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDashboardFull, error) {
	title, ok := m.stored[uid]
	if !ok {
		return nil, errors.New("dashboard not found")
	}
	return &api.GrafanaDashboardFull{
		Dashboard: []byte(fmt.Sprintf(`{"uid":%q,"title":%q,"version":%d}`, uid, title, m.versions[uid])),
	}, nil
}

func (m *reconcileDriftClient) CreateUpdateDashboardInOrg(_ context.Context, _ int64, payload *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	m.pushes++
	uid := payload.Dashboard.Get("uid").MustString()
	m.stored[uid] = payload.Dashboard.Get("title").MustString()
	m.versions[uid]++
	return &api.GrafanaDashboardResponse{Status: grafanaSuccessResponse, Version: m.versions[uid]}, nil
}

// readerEdits models a reader saving over the copy in the Grafana UI.
func (m *reconcileDriftClient) readerEdits(uid, title string) {
	m.stored[uid] = title
	m.versions[uid]++
}

var _ = Describe("a reader's edit is reverted on the next reconcile", Label("unit"), Label("aggregator"), func() {
	const (
		crKey    = "ns/cr"
		aggOrgID = int64(90)
		alphaID  = int64(10)
	)

	It("re-asserts the source content, and only when the copy actually drifted", func() {
		uid := deriveGitOpsViewUID("traces")
		mock := &reconcileDriftClient{
			FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			stored:                map[string]string{},
			versions:              map[string]int{},
			memberships: []*api.GrafanaUserOrgMembership{
				{OrgID: aggOrgID, Name: AggregatedViewOrgName("alice"), Role: "Editor"},
				{OrgID: alphaID, Name: "alpha", Role: "Editor"},
			},
		}
		r := &AggregatedViewsReconciler{
			apiClient:        mock,
			dbHelper:         &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			dashHashCache:    map[string]string{},
			dashVersionCache: map[string]int{},
		}
		tenants := map[int64]*extv1alpha1.TenantOrg{
			alphaID: {Name: "alpha", OrgID64: alphaID, Status: extv1alpha1.TenantOrgStatusActive},
		}
		bundles := map[string]*tenantBundle{"alpha": bundleFor("alpha")}
		bundles["alpha"].topFolderUID = deriveMirrorFolderUID("alpha")
		template := &viewDashboardTemplate{
			crName: "traces", mirrorUID: uid, title: "Traces",
			folderTitle:    DefaultGitOpsViewFolderTitle,
			folderUID:      deriveGitOpsViewFolderUID(DefaultGitOpsViewFolderTitle),
			body:           []byte(`{"uid":"` + uid + `","title":"Traces","panels":[]}`),
			allowedTenants: tenantSet("alpha"),
			refPlans:       map[string]*viewRefPlan{},
		}
		reconcile := func() {
			r.reconcileOneUser(context.TODO(), crKey, &extv1alpha1.OperatorReconcileVars{},
				&api.GrafanaUser{ID: 1, Login: "alice"}, tenants, bundles, nil,
				extv1alpha1.AggregatedViewStatus{}, true, sharedReconcileInput{},
				gitOpsViewInput{
					enabled: true, listingOK: true,
					templates:  []*viewDashboardTemplate{template},
					perDashRcv: newGitOpsViewReport([]*viewDashboardTemplate{template}),
				})
		}

		By("first reconcile delivers the copy")
		reconcile()
		Expect(mock.pushes).To(Equal(1))
		Expect(mock.stored[uid]).To(Equal("Traces"))

		By("steady state issues no further writes")
		reconcile()
		reconcile()
		Expect(mock.pushes).To(Equal(1), "an untouched copy must never be re-pushed")

		By("a reader saves over it in the Grafana UI")
		mock.readerEdits(uid, "VANDALISED BY READER")
		Expect(mock.stored[uid]).To(Equal("VANDALISED BY READER"))

		By("the next reconcile notices and reverts it")
		reconcile() // observes the drift, drops the cached hash
		reconcile() // re-asserts the source
		Expect(mock.stored[uid]).To(Equal("Traces"), "the reader's edit must be reverted")
		Expect(mock.pushes).To(Equal(2), "exactly one corrective push")

		By("and it goes quiet again afterwards")
		reconcile()
		reconcile()
		Expect(mock.pushes).To(Equal(2))
		Expect(mock.stored[uid]).To(Equal("Traces"))
	})
})

// grafanaLikeClient reproduces the quirk behind a live re-push loop: on an
// OVERWRITE, Grafana's save response reports the PREVIOUS version while the
// stored version increments. Verified against a real Grafana.
type grafanaLikeClient struct {
	*utils.FullMockGrafanaClient
	stored map[string]int // uid -> stored version
	writes int
}

func (m *grafanaLikeClient) CreateUpdateDashboardInOrg(_ context.Context, _ int64, req *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	m.writes++
	uid, _ := req.Dashboard.Get("uid").String()
	prev := m.stored[uid]
	m.stored[uid] = prev + 1
	reported := prev // the lag: what Grafana actually returns on an overwrite
	if prev == 0 {
		reported = 1 // a first save does report its own version
	}
	return &api.GrafanaDashboardResponse{Status: grafanaSuccessResponse, Version: reported}, nil
}

func (m *grafanaLikeClient) GetDashboardFullInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDashboardFull, error) {
	v, ok := m.stored[uid]
	if !ok {
		return &api.GrafanaDashboardFull{}, nil
	}
	return &api.GrafanaDashboardFull{
		Dashboard: []byte(fmt.Sprintf(`{"uid":%q,"title":"Traces","version":%d}`, uid, v)),
	}, nil
}

var _ = Describe("a settled view copy is not re-pushed every reconcile", Label("unit"), Label("aggregator"), func() {
	const crKey = "ns/cr"
	const orgID = int64(90)

	It("stays quiet across many cycles even though the save response lags", func() {
		uid := deriveGitOpsViewUID("traces")
		// The copy already exists — an operator restart against a warm Grafana.
		// Only an overwrite lags, so the loop needs this.
		mock := &grafanaLikeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			stored: map[string]int{uid: 40}}
		r := &AggregatedViewsReconciler{
			apiClient:        mock,
			dashHashCache:    map[string]string{},
			dashVersionCache: map[string]int{},
		}
		body, err := simplejson.NewJson([]byte(`{"uid":"` + uid + `","title":"Traces"}`))
		Expect(err).NotTo(HaveOccurred())
		item := dashboardBundleItem{sourceCRName: "traces", mirrorUID: uid,
			req: &api.GrafanaDashboardRequest{Dashboard: body, Overwrite: true}}

		// Ten reconciles: push (hash-suppressed after the first) then the drift check.
		for i := 0; i < 10; i++ {
			Expect(r.pushBundleDashboard(context.TODO(), crKey, orgID, item,
				map[string]struct{}{}, map[string]struct{}{}, "")).To(Succeed())
			r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, uid)
		}

		Expect(mock.writes).To(Equal(1),
			"the copy is written once and then left alone; a write per cycle reloads every reader's browser")
		Expect(mock.stored[uid]).To(Equal(41), "the stored version must stop climbing")
	})

	It("still reverts a copy a reader really did edit", func() {
		uid := deriveGitOpsViewUID("traces")
		mock := &grafanaLikeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			stored: map[string]int{uid: 40}}
		r := &AggregatedViewsReconciler{
			apiClient:        mock,
			dashHashCache:    map[string]string{},
			dashVersionCache: map[string]int{},
		}
		body, err := simplejson.NewJson([]byte(`{"uid":"` + uid + `","title":"Traces"}`))
		Expect(err).NotTo(HaveOccurred())
		item := dashboardBundleItem{sourceCRName: "traces", mirrorUID: uid,
			req: &api.GrafanaDashboardRequest{Dashboard: body, Overwrite: true}}

		Expect(r.pushBundleDashboard(context.TODO(), crKey, orgID, item,
			map[string]struct{}{}, map[string]struct{}{}, "")).To(Succeed())
		mock.stored[uid] = 99 // a reader saves over it in the UI

		r.revertGitOpsViewDrift(context.TODO(), crKey, orgID, uid)
		Expect(r.dashHashCache).NotTo(HaveKey(aggregatedDashCacheKey(crKey, orgID, uid)),
			"a real edit must drop the cached hash so the source is re-asserted")

		Expect(r.pushBundleDashboard(context.TODO(), crKey, orgID, item,
			map[string]struct{}{}, map[string]struct{}{}, "")).To(Succeed())
		Expect(mock.writes).To(Equal(2), "the reverting push must actually happen")
	})
})
