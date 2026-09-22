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
	"strconv"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/client-go/tools/record"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// gitOpsLifecycleClient drives whole-user reconciles: it serves the user's org
// memberships and whatever content the view org currently holds, and records
// every push and delete.
type gitOpsLifecycleClient struct {
	*utils.FullMockGrafanaClient
	memberships []*api.GrafanaUserOrgMembership
	dashboards  []*api.GrafanaSearchResult
	folders     []*api.GrafanaSearchResult
	searchErr   error

	pushed      []*api.GrafanaDashboardRequest
	deletedDash []string
}

func (m *gitOpsLifecycleClient) GetUserOrgs(_ context.Context, _ int64) ([]*api.GrafanaUserOrgMembership, error) {
	return m.memberships, nil
}

func (m *gitOpsLifecycleClient) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if m.searchErr != nil {
		return nil, m.searchErr
	}
	if params.ToMap()["type"] == string(api.GrafanaSearchTypeFolder) {
		return m.folders, nil
	}
	return m.dashboards, nil
}

// CreateUpdateDashboardInOrg records the push AND reflects it in the org's
// listing. That fidelity is load-bearing: cleanupOrphanMirrorContent self-heals
// an expected-but-absent mirror by dropping its hash-cache entry, so a mock that
// accepted pushes without ever listing them would re-push every cycle and make
// the write-suppression assertions meaningless.
func (m *gitOpsLifecycleClient) CreateUpdateDashboardInOrg(_ context.Context, _ int64, payload *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	m.pushed = append(m.pushed, payload)
	uid := payload.Dashboard.Get("uid").MustString()
	for _, d := range m.dashboards {
		if d != nil && d.UID == uid {
			return &api.GrafanaDashboardResponse{Status: grafanaSuccessResponse}, nil
		}
	}
	m.dashboards = append(m.dashboards, &api.GrafanaSearchResult{
		UID: uid, Type: api.GrafanaSearchTypeDashboard, FolderUID: payload.FolderUID,
	})
	return &api.GrafanaDashboardResponse{Status: grafanaSuccessResponse}, nil
}

func (m *gitOpsLifecycleClient) DeleteDashboardInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deletedDash = append(m.deletedDash, uid)
	kept := m.dashboards[:0]
	for _, d := range m.dashboards {
		if d != nil && d.UID != uid {
			kept = append(kept, d)
		}
	}
	m.dashboards = kept
	return &api.GrafanaDefaultResponse{}, nil
}

// pushedDSRefs returns the datasource UIDs in the most recent pushed body — what
// the reader's browser would actually query.
func pushedDSRefs(req *api.GrafanaDashboardRequest) []string {
	raw, err := req.Dashboard.MarshalJSON()
	Expect(err).NotTo(HaveOccurred())
	var out []string
	for _, frag := range strings.Split(string(raw), `"uid":"`)[1:] {
		if end := strings.Index(frag, `"`); end > 0 {
			uid := frag[:end]
			if strings.HasPrefix(uid, MirrorUIDPrefix) && !strings.HasPrefix(uid, GitOpsViewUIDPrefix) {
				out = append(out, uid)
			}
		}
	}
	return out
}

var _ = Describe("GitOps view dashboards — reconcile lifecycle", Label("unit"), Label("aggregator"), func() {
	const (
		crKey    = "ns/cr"
		aggOrgID = int64(90)
		alphaID  = int64(10)
		betaID   = int64(11)
		login    = "alice"
	)

	var (
		mock      *gitOpsLifecycleClient
		r         *AggregatedViewsReconciler
		tenants   []*extv1alpha1.TenantOrg
		byOrgID   map[int64]*extv1alpha1.TenantOrg
		bundles   map[string]*tenantBundle
		unionTmpl []*unionTraceTemplate
		template  *viewDashboardTemplate
	)

	BeforeEach(func() {
		mock = &gitOpsLifecycleClient{
			FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			memberships: []*api.GrafanaUserOrgMembership{
				{OrgID: aggOrgID, Name: AggregatedViewOrgName(login), Role: "Viewer"},
			},
		}
		r = &AggregatedViewsReconciler{
			apiClient:     mock,
			dbHelper:      &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			dashHashCache: map[string]string{},
			recorder:      record.NewFakeRecorder(20),
		}
		tenants = []*extv1alpha1.TenantOrg{
			{Name: "alpha", OrgID64: alphaID, Status: extv1alpha1.TenantOrgStatusActive},
			{Name: "beta", OrgID64: betaID, Status: extv1alpha1.TenantOrgStatusActive},
		}
		byOrgID = map[int64]*extv1alpha1.TenantOrg{alphaID: tenants[0], betaID: tenants[1]}
		bundles = map[string]*tenantBundle{
			"alpha": bundleFor("alpha", "tempo"),
			"beta":  bundleFor("beta", "tempo"),
		}
		bundles["alpha"].topFolderUID = deriveMirrorFolderUID("alpha")
		bundles["beta"].topFolderUID = deriveMirrorFolderUID("beta")
		unionTmpl = []*unionTraceTemplate{{
			uid:            deriveUnionMirrorUID("tempo"),
			model:          &api.GrafanaDataSource{UID: deriveUnionMirrorUID("tempo"), Type: "tempo"},
			headerKey:      "httpHeaderValue1",
			allowedTenants: tenantSet("alpha", "beta"),
		}}
		template = &viewDashboardTemplate{
			crName:         "traces",
			baseUID:        "traces",
			mirrorUID:      deriveGitOpsViewUID("traces"),
			title:          "Traces",
			folderTitle:    DefaultGitOpsViewFolderTitle,
			folderUID:      deriveGitOpsViewFolderUID(DefaultGitOpsViewFolderTitle),
			body:           []byte(`{"uid":"` + deriveGitOpsViewUID("traces") + `","panels":[{"datasource":{"type":"tempo","uid":"tempo"}}]}`),
			allowedTenants: tenantSet("alpha", "beta"),
			refPlans: map[string]*viewRefPlan{"tempo": {
				baseUID:             "tempo",
				unionUID:            deriveUnionMirrorUID("tempo"),
				unionAllowedTenants: tenantSet("alpha", "beta"),
				allowedTenants:      tenantSet("alpha", "beta"),
			}},
		}
	})

	// setMemberships gives the user the aggregate-view org plus the named tenants.
	// Every spec must do this: a user with zero tenants takes the zero-tenant
	// purge path instead, which is a different test.
	setMemberships := func(orgIDs ...int64) {
		mock.memberships = []*api.GrafanaUserOrgMembership{
			{OrgID: aggOrgID, Name: AggregatedViewOrgName(login), Role: "Viewer"},
		}
		for _, id := range orgIDs {
			mock.memberships = append(mock.memberships,
				&api.GrafanaUserOrgMembership{OrgID: id, Name: byOrgID[id].Name, Role: "Viewer"})
		}
	}

	// reconcileWith runs one whole per-user pass with an explicit view input.
	reconcileWith := func(input gitOpsViewInput, orgIDs ...int64) *extv1alpha1.AggregatedViewStatus {
		setMemberships(orgIDs...)
		return r.reconcileOneUser(context.TODO(), crKey, &extv1alpha1.OperatorReconcileVars{},
			&api.GrafanaUser{ID: 1, Login: login}, byOrgID, bundles, unionTmpl,
			extv1alpha1.AggregatedViewStatus{}, false,
			sharedReconcileInput{}, input)
	}

	// reconcile is the normal path: the feature on, this template offered.
	reconcile := func(orgIDs ...int64) *extv1alpha1.AggregatedViewStatus {
		return reconcileWith(gitOpsViewInput{
			enabled: true, listingOK: true,
			templates:  []*viewDashboardTemplate{template},
			perDashRcv: newGitOpsViewReport([]*viewDashboardTemplate{template}),
		}, orgIDs...)
	}

	It("flips a reader's copy from their own tenant datasource to the union when they gain a second tenant", func() {
		By("one tenant: the copy queries beta's own Tempo mirror")
		st := reconcile(betaID)
		Expect(st.Phase).To(Equal(extv1alpha1.AggregatedViewPhaseActive))
		Expect(st.GitOpsViewCount).To(Equal(1))
		Expect(st.GitOpsViewScopes).To(ConsistOf("Traces: beta"))
		Expect(mock.pushed).To(HaveLen(1))
		Expect(pushedDSRefs(mock.pushed[0])).To(ConsistOf(deriveMirrorUID("beta", "tempo")))

		By("gaining alpha: the very same file now queries the cross-tenant union")
		st = reconcile(alphaID, betaID)
		Expect(st.GitOpsViewCount).To(Equal(1))
		Expect(st.GitOpsViewScopes).To(ConsistOf("Traces: alpha|beta"))
		Expect(mock.pushed).To(HaveLen(2), "the content changed, so exactly one more push")
		Expect(pushedDSRefs(mock.pushed[1])).To(ConsistOf(deriveUnionMirrorUID("tempo")))

		By("losing alpha again: it flips back, still one push per change")
		st = reconcile(betaID)
		Expect(st.GitOpsViewScopes).To(ConsistOf("Traces: beta"))
		Expect(mock.pushed).To(HaveLen(3))
		Expect(pushedDSRefs(mock.pushed[2])).To(ConsistOf(deriveMirrorUID("beta", "tempo")))
	})

	It("issues no write at all when nothing changed", func() {
		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(1))
		reconcile(alphaID, betaID)
		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(1),
			"re-pushing an unchanged copy reloads every viewer's browser")
	})

	It("re-pushes exactly once after an operator restart drops the hash cache", func() {
		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(1))

		By("simulating a restart: in-memory caches are empty, Grafana still holds the copy")
		r.dashHashCache = map[string]string{}
		Expect(mock.dashboards).To(HaveLen(1), "the copy must still be in the org listing")
		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(2), "one re-push after a restart is expected")
		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(2), "and then it goes quiet again")
		Expect(mock.deletedDash).To(BeEmpty(), "a restart must never delete a live copy")
	})

	It("keeps two Grafana CRs from suppressing each other's pushes", func() {
		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(1))

		By("a second CR reconciling the same org must push its own copy")
		_ = r.reconcileOneUser(context.TODO(), "ns/other", &extv1alpha1.OperatorReconcileVars{},
			&api.GrafanaUser{ID: 1, Login: login}, byOrgID, bundles, unionTmpl,
			extv1alpha1.AggregatedViewStatus{}, false,
			sharedReconcileInput{}, gitOpsViewInput{
				enabled: true, listingOK: true,
				templates:  []*viewDashboardTemplate{template},
				perDashRcv: newGitOpsViewReport([]*viewDashboardTemplate{template}),
			})
		Expect(mock.pushed).To(HaveLen(2),
			"the hash cache is keyed per CR; sharing it would silently drop one CR's mirror")
	})

	It("self-heals a copy the reader deleted, without deleting anything else", func() {
		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(1))

		By("the reader deletes the copy from their view: the listing no longer has it")
		mock.dashboards = nil

		// The self-heal runs at the END of the cycle that observes the absence: it
		// drops the hash-cache entry so the NEXT reconcile re-creates the copy.
		// Without that entry being dropped the cache would claim the copy is
		// already pushed and it would never come back.
		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(1), "the cycle that notices the absence only drops the cache entry")

		reconcile(alphaID, betaID)
		Expect(mock.pushed).To(HaveLen(2), "the following cycle re-creates it")
		Expect(mock.deletedDash).To(BeEmpty(), "self-heal must never delete anything")
	})

	It("reaps the copy once its template is gone, and keeps the reader's own dashboard", func() {
		reconcile(alphaID, betaID)
		mock.dashboards = append(mock.dashboards,
			&api.GrafanaSearchResult{UID: "alices-own-dashboard", Type: api.GrafanaSearchTypeDashboard})

		By("the CR is deleted, so no template is offered this cycle")
		reconcileWith(gitOpsViewInput{enabled: true, listingOK: true}, alphaID, betaID)
		Expect(mock.deletedDash).To(ConsistOf(template.mirrorUID))
		Expect(mock.deletedDash).NotTo(ContainElement("alices-own-dashboard"),
			"the operator must never delete a reader's own content")
	})

	It("defers deletion when the dashboard listing failed, protecting copies whose CR was only unreadable", func() {
		By("a copy exists from an earlier healthy cycle")
		reconcile(alphaID, betaID)
		Expect(mock.dashboards).To(HaveLen(1))

		By("the K8s dashboard listing now fails, so the template set is unknown")
		st := reconcileWith(gitOpsViewInput{enabled: true, listingOK: false}, alphaID, betaID)

		Expect(mock.deletedDash).To(BeEmpty(),
			"an untrustworthy template set must never drive deletion")
		Expect(st.Phase).To(Equal(extv1alpha1.AggregatedViewPhasePartialMirror),
			"and the degraded state must be visible in status")
	})

	It("is inert for the same user when the feature is off", func() {
		st := reconcileWith(gitOpsViewInput{enabled: false}, alphaID, betaID)
		Expect(st).NotTo(BeNil())
		Expect(mock.pushed).To(BeEmpty())
		Expect(st.GitOpsViewCount).To(BeZero())
		Expect(st.GitOpsViewScopes).To(BeEmpty())
	})
})

// ---- retrofit: the destructive transition is announced ---------------------

// scopeChangeClient serves one tenant-org dashboard carrying the managed tag, so
// the tenant orphan sweep has something to remove.
type scopeChangeClient struct {
	*utils.FullMockGrafanaClient
	hits    []*api.GrafanaSearchResult
	deleted []string
}

func (m *scopeChangeClient) SearchInOrg(_ context.Context, _ int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return m.hits, nil
}

func (m *scopeChangeClient) DeleteDashboardInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleted = append(m.deleted, uid)
	return &api.GrafanaDefaultResponse{}, nil
}

// newDashboardScheme builds the scheme the fake client needs for dashboards.
func newDashboardScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	Expect(grafanav1beta1.AddToScheme(scheme)).To(Succeed())
	return scheme
}

// newDashboardClient returns a fake client serving the given dashboards.
func newDashboardClient(objs ...client.Object) client.Client {
	return crfake.NewClientBuilder().WithScheme(newDashboardScheme()).WithObjects(objs...).Build()
}

// newFailingListClient returns a fake client whose List always fails, standing
// in for a transient apiserver read failure.
func newFailingListClient() client.Client {
	return crfake.NewClientBuilder().WithScheme(newDashboardScheme()).
		WithInterceptorFuncs(interceptor.Funcs{
			List: func(_ context.Context, _ client.WithWatch, _ client.ObjectList, _ ...client.ListOption) error {
				return errSearchFailed
			},
		}).Build()
}

var _ = Describe("opting a tenant dashboard into aggregate views", Label("unit"), Label("aggregator"), func() {
	const orgID int64 = 12

	orgs := []*extv1alpha1.TenantOrg{{Name: "alpha", OrgID64: orgID, Status: extv1alpha1.TenantOrgStatusActive}}
	folders := map[int64]map[string]struct{}{orgID: {"folder-1": {}}}

	It("announces aggregate-view scope once per transition, whichever cleanup path removes the copy", func() {
		rec := record.NewFakeRecorder(20)
		annotated := viewDashCR("traces", `{"uid":"traces"}`, nil)
		plain := viewDashCR("plain", `{"uid":"plain"}`, map[string]string{AggregateViewAnnotationKey: "false"})
		r := &DashboardsReconciler{recorder: rec, hashCache: map[string]string{}, scopeAnnounced: map[string]struct{}{}}
		dashes := []*grafanav1beta1.GrafanaDashboard{annotated, plain}

		By("first pass announces exactly once, and only for the opted-in dashboard")
		r.announceAggregateViewScope(context.TODO(), gitOpsViewCR(true), dashes)
		msgs := []string{}
		for len(rec.Events) > 0 {
			msgs = append(msgs, <-rec.Events)
		}
		Expect(msgs).To(HaveLen(1))
		Expect(msgs[0]).To(And(
			ContainSubstring("GitOpsViewDashboardScopeChanged"),
			ContainSubstring("traces"),
			ContainSubstring("no longer synced to tenant orgs")))

		By("later passes stay quiet — aggregated views reconcile every ~10s")
		for i := 0; i < 4; i++ {
			r.announceAggregateViewScope(context.TODO(), gitOpsViewCR(true), dashes)
		}
		Expect(rec.Events).To(BeEmpty())

		By("a transient drop-out of the listing must NOT re-announce on return")
		r.announceAggregateViewScope(context.TODO(), gitOpsViewCR(true), []*grafanav1beta1.GrafanaDashboard{plain})
		r.announceAggregateViewScope(context.TODO(), gitOpsViewCR(true), dashes)
		Expect(rec.Events).To(BeEmpty(), "absence is not un-annotation")

		By("explicitly un-annotating, then re-annotating, does announce again")
		unannotated := viewDashCR("traces", `{"uid":"traces"}`, map[string]string{AggregateViewAnnotationKey: "false"})
		r.announceAggregateViewScope(context.TODO(), gitOpsViewCR(true), []*grafanav1beta1.GrafanaDashboard{unannotated, plain})
		Expect(rec.Events).To(BeEmpty())
		r.announceAggregateViewScope(context.TODO(), gitOpsViewCR(true), dashes)
		Expect(rec.Events).To(Receive(ContainSubstring("GitOpsViewDashboardScopeChanged")))
	})

	It("says nothing at all while the feature flag is off", func() {
		rec := record.NewFakeRecorder(20)
		r := &DashboardsReconciler{recorder: rec, hashCache: map[string]string{}, scopeAnnounced: map[string]struct{}{}}
		r.announceAggregateViewScope(context.TODO(), gitOpsViewCR(false),
			[]*grafanav1beta1.GrafanaDashboard{viewDashCR("traces", `{"uid":"traces"}`, nil)})
		Expect(rec.Events).To(BeEmpty(), "with the flag off nothing changes, so nothing is announced")
	})

	It("stays silent for an orphan that was never an aggregate-view dashboard", func() {
		rec := record.NewFakeRecorder(10)
		mock := &scopeChangeClient{
			FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			hits: []*api.GrafanaSearchResult{
				{UID: "stale", Type: api.GrafanaSearchTypeDashboard, FolderUID: "folder-1",
					Tags: []string{managedDashboardTag}},
			},
		}
		r := &DashboardsReconciler{apiClient: mock, recorder: rec, hashCache: map[string]string{}}

		r.cleanupOrphanDashboards(context.TODO(), orgs, folders,
			map[int64]map[string]struct{}{orgID: {}}, nil)

		Expect(mock.deleted).To(ConsistOf("stale"))
		Expect(rec.Events).To(BeEmpty(),
			"ordinary orphan cleanup must not gain a new event; that is the common case")
	})

	It("excludes an opted-in CR from tenant-org protection only while the flag is on", func() {
		annotated := viewDashCR("traces", `{"uid":"traces"}`, nil)
		vars := &extv1alpha1.OperatorReconcileVars{Organisations: orgs}
		k8s := newDashboardClient(annotated)

		for _, tc := range []struct {
			name      string
			cr        *extv1alpha1.Grafana
			protected bool
			viewBound bool
		}{
			{"flag on: view-only, so not protected in tenant orgs", gitOpsViewCR(true), false, true},
			{"flag off: behaves exactly as today", gitOpsViewCR(false), true, false},
		} {
			By(tc.name)
			r := &DashboardsReconciler{client: k8s, apiReader: k8s, hashCache: map[string]string{}}
			protectedUIDs, viewBound, err := r.buildProtectedUIDs(context.TODO(), tc.cr, vars)
			Expect(err).NotTo(HaveOccurred())
			if tc.protected {
				Expect(protectedUIDs[orgID]).To(HaveKey("traces"))
			} else {
				Expect(protectedUIDs[orgID]).NotTo(HaveKey("traces"))
			}
			if tc.viewBound {
				Expect(viewBound).To(HaveKeyWithValue("traces", "traces"))
			} else {
				Expect(viewBound).To(BeEmpty())
			}
		}
	})
})

// errSearchFailed stands in for a transient Grafana read failure.
var errSearchFailed = errors.New("search failed")

var _ = Describe("GitOps view templates — listing failures", Label("unit"), Label("aggregator"), func() {
	It("reports a protection event and untrustworthy input when the dashboard listing fails", func() {
		rec := record.NewFakeRecorder(10)
		k8s := newFailingListClient()
		r := &AggregatedViewsReconciler{
			recorder: rec,
			dbHelper: &DashboardsReconciler{client: k8s, apiReader: k8s, hashCache: map[string]string{}},
		}
		templates, listingOK := r.runGitOpsViewPhase(context.TODO(), gitOpsViewCR(true), "ns/cr",
			[]*extv1alpha1.TenantOrg{{Name: "alpha", OrgID64: 10, Status: extv1alpha1.TenantOrgStatusActive}},
			nil, nil, nil)

		Expect(templates).To(BeEmpty())
		Expect(listingOK).To(BeFalse(), "deletion must be deferred while the input is unknown")
		Expect(rec.Events).To(Receive(ContainSubstring("GitOpsViewDashboardsProtected")))
	})
})

// ---- pagination ------------------------------------------------------------

// pagedViewClient serves a view org holding more dashboards than one search page
// can return, so the cleanup sweep must paginate to see them all.
type pagedViewClient struct {
	*utils.FullMockGrafanaClient
	all         []*api.GrafanaSearchResult
	deletedDash []string
}

func (m *pagedViewClient) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	pm := params.ToMap()
	if pm["type"] == string(api.GrafanaSearchTypeFolder) {
		return nil, nil
	}
	page, limit := 1, searchPageSize
	if v, err := strconv.Atoi(pm["page"]); err == nil && v > 0 {
		page = v
	}
	if v, err := strconv.Atoi(pm["limit"]); err == nil && v > 0 {
		limit = v
	}
	start := (page - 1) * limit
	if start >= len(m.all) {
		return nil, nil
	}
	end := start + limit
	if end > len(m.all) {
		end = len(m.all)
	}
	return m.all[start:end], nil
}

func (m *pagedViewClient) DeleteDashboardInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deletedDash = append(m.deletedDash, uid)
	return &api.GrafanaDefaultResponse{}, nil
}

var _ = Describe("GitOps view copies past the first search page", Label("unit"), Label("aggregator"), func() {
	It("sees and judges copies beyond page 1 instead of treating them as absent", func() {
		// A single-page read of a large view org would miss these, which cuts both
		// ways: an expected copy past page 1 would look deleted (endless re-push),
		// and an orphan past page 1 would linger forever.
		keep := deriveGitOpsViewUID("kept")
		orphan := deriveGitOpsViewUID("orphaned")

		all := make([]*api.GrafanaSearchResult, 0, searchPageSize+2)
		for i := 0; i < searchPageSize; i++ {
			all = append(all, &api.GrafanaSearchResult{
				UID: fmt.Sprintf("m-alpha-%08d-filler", i), Type: api.GrafanaSearchTypeDashboard,
			})
		}
		all = append(all,
			&api.GrafanaSearchResult{UID: keep, Type: api.GrafanaSearchTypeDashboard},
			&api.GrafanaSearchResult{UID: orphan, Type: api.GrafanaSearchTypeDashboard},
		)

		mock := &pagedViewClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(), all: all}
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}

		expectedDash := map[string]struct{}{keep: {}}
		for i := 0; i < searchPageSize; i++ {
			expectedDash[fmt.Sprintf("m-alpha-%08d-filler", i)] = struct{}{}
		}
		r.dashHashCache[aggregatedDashCacheKey("ns/cr", 90, keep)] = "cached"

		r.cleanupOrphanMirrorContent(context.TODO(), "ns/cr", 90,
			map[string]struct{}{}, expectedDash, map[string]struct{}{}, true, false)

		Expect(mock.deletedDash).To(ConsistOf(orphan),
			"the orphan on page 2 must be reaped, and the expected copy on page 2 left alone")
		Expect(r.dashHashCache).To(HaveKey(aggregatedDashCacheKey("ns/cr", 90, keep)),
			"a copy found on page 2 must not be mistaken for absent, or it is re-pushed every cycle")
	})
})

// ---- event latching --------------------------------------------------------

var _ = Describe("GitOpsViewDashboardInvalid event latching", Label("unit"), Label("aggregator"), func() {
	// Aggregated views reconcile every 10s. An event per cycle per broken
	// dashboard buries everything else in `kubectl describe`, so the event must
	// fire once per transition — the same rule SharedDashboardsProtected follows.
	tenants := []*extv1alpha1.TenantOrg{{Name: "alpha", OrgID64: 10, Status: extv1alpha1.TenantOrgStatusActive}}

	syncedConditions := []metav1.Condition{
		{Type: "DashboardSynchronized", Status: metav1.ConditionTrue, Reason: "Synced",
			LastTransitionTime: metav1.Now(), Message: "ok"},
	}

	// dash returns a synchronized opted-in CR with the given body, always under
	// the same name so successive cycles describe the SAME dashboard.
	dash := func(json string) *grafanav1beta1.GrafanaDashboard {
		d := viewDashCR("subject", json, nil)
		d.Status.Conditions = syncedConditions
		return d
	}
	brokenBody := `{"uid":"subject","panels":[{"datasource":{"type":"x","uid":"nope"}}]}`
	healthyBody := `{"uid":"subject","panels":[]}`

	var (
		rec   *record.FakeRecorder
		latch map[string]string
	)

	BeforeEach(func() {
		rec = record.NewFakeRecorder(20)
		latch = map[string]string{}
	})

	// runPhase reconciles one cycle over exactly the given CR. The reconciler is
	// rebuilt per cycle (the CR content changes between cycles) but the latch and
	// recorder are shared, which is what the latch semantics depend on.
	runPhase := func(crKey string, d *grafanav1beta1.GrafanaDashboard) []*viewDashboardTemplate {
		k8s := newDashboardClient(d)
		r := &AggregatedViewsReconciler{
			recorder:           rec,
			gitOpsViewReported: latch,
			dbHelper:           &DashboardsReconciler{client: k8s, apiReader: k8s, hashCache: map[string]string{}},
		}
		templates, ok := r.runGitOpsViewPhase(context.TODO(), gitOpsViewCR(true), crKey, tenants, nil,
			[]*grafanav1beta1.GrafanaDashboard{d}, nil)
		Expect(ok).To(BeTrue())
		return templates
	}

	// Counts the author-facing copy only; the Grafana CR gets the same notice
	// prefixed `dashboard "<name>"`.
	drain := func() []string {
		var out []string
		for len(rec.Events) > 0 {
			m := <-rec.Events
			if !strings.Contains(m, `dashboard "`) {
				out = append(out, m)
			}
		}
		return out
	}

	It("fires once per transition, not once per reconcile", func() {
		By("first cycle: the problem is new, so it is reported")
		templates := runPhase("ns/cr", dash(brokenBody))
		Expect(templates).To(HaveLen(1))
		Expect(templates[0].withheldReason).NotTo(BeEmpty())
		Expect(drain()).To(HaveLen(1))

		By("subsequent cycles: same problem, no repeat event")
		for i := 0; i < 3; i++ {
			runPhase("ns/cr", dash(brokenBody))
		}
		Expect(drain()).To(BeEmpty(),
			"a broken dashboard must not post an event every 10s")
	})

	It("keeps the latch per CR, so alternating reconciles do not clobber each other", func() {
		runPhase("ns/a", dash(brokenBody))
		Expect(drain()).To(HaveLen(1))
		runPhase("ns/b", dash(brokenBody))
		Expect(drain()).To(HaveLen(1), "a second CR reports its own state")
		runPhase("ns/a", dash(brokenBody))
		Expect(drain()).To(BeEmpty(), "CR A's latch must survive CR B's cycle")
	})

	It("re-reports after the dashboard is fixed and breaks again", func() {
		runPhase("ns/cr", dash(brokenBody))
		Expect(drain()).To(HaveLen(1))

		By("fixed: the latch is cleared")
		templates := runPhase("ns/cr", dash(healthyBody))
		Expect(templates[0].withheldReason).To(BeEmpty())
		Expect(drain()).To(BeEmpty())

		By("broken again: the operator says so rather than staying silent")
		runPhase("ns/cr", dash(brokenBody))
		Expect(drain()).To(HaveLen(1))
	})
})

// ---- fixes found by adversarial smoke testing on a live cluster ------------

var _ = Describe("GitOps view copies carry their own tag", Label("unit"), Label("aggregator"), func() {
	It("is tagged as GitOps-managed, never as colleague-shared", func() {
		r := &AggregatedViewsReconciler{recorder: record.NewFakeRecorder(10)}
		t := r.buildGitOpsViewTemplate(context.TODO(), gitOpsViewCR(true), "ns/cr",
			viewDashCR("traces", `{"uid":"traces","panels":[]}`, nil),
			[]*extv1alpha1.TenantOrg{{Name: "alpha", OrgID64: 10, Status: extv1alpha1.TenantOrgStatusActive}},
			map[string]map[string]struct{}{}, nil, nil, nil)
		Expect(t.buildErr).To(BeNil())
		Expect(string(t.body)).To(ContainSubstring(GitOpsViewDashboardTag))
		Expect(string(t.body)).NotTo(ContainSubstring(sharedDashboardTag))
		Expect(GitOpsViewDashboardTag).NotTo(Equal(sharedDashboardTag))
	})

	It("tells the author how to set a UID in a way their CRD accepts", func() {
		r := &AggregatedViewsReconciler{recorder: record.NewFakeRecorder(10)}
		t := r.buildGitOpsViewTemplate(context.TODO(), gitOpsViewCR(true), "ns/cr",
			viewDashCR("nouid", `{"title":"no uid"}`, nil), nil, nil, nil, nil, nil)
		Expect(t.buildErr).To(MatchError(ContainSubstring(`set "uid" inside spec.json`)))
	})
})

var _ = Describe("GitOps view event noise control", Label("unit"), Label("aggregator"), func() {
	tenants := []*extv1alpha1.TenantOrg{{Name: "alpha", OrgID64: 10, Status: extv1alpha1.TenantOrgStatusActive}}
	synced := []metav1.Condition{{Type: "DashboardSynchronized", Status: metav1.ConditionTrue,
		Reason: "Synced", LastTransitionTime: metav1.Now(), Message: "ok"}}

	dash := func(name, body string, ann map[string]string) *grafanav1beta1.GrafanaDashboard {
		d := viewDashCR(name, body, ann)
		d.Status.Conditions = synced
		return d
	}

	// Each notice lands twice on purpose: on the GrafanaDashboard for its author
	// and on the Grafana CR for the operator. These specs count the former.
	drain := func(rec *record.FakeRecorder) []string {
		var out []string
		for len(rec.Events) > 0 {
			m := <-rec.Events
			if !strings.Contains(m, `dashboard "`) {
				out = append(out, m)
			}
		}
		return out
	}

	runCycles := func(rec *record.FakeRecorder, latch map[string]string, d *grafanav1beta1.GrafanaDashboard, n int) {
		for i := 0; i < n; i++ {
			k8s := newDashboardClient(d)
			r := &AggregatedViewsReconciler{
				recorder: rec, gitOpsViewReported: latch,
				dbHelper: &DashboardsReconciler{client: k8s, apiReader: k8s, hashCache: map[string]string{}},
			}
			_, _ = r.runGitOpsViewPhase(context.TODO(), gitOpsViewCR(true), "ns/cr", tenants, nil,
				[]*grafanav1beta1.GrafanaDashboard{d}, nil)
		}
	}

	It("does not warn about the ordinary not-yet-synchronized race", func() {
		rec := record.NewFakeRecorder(20)
		unsynced := viewDashCR("fresh", `{"uid":"fresh","panels":[]}`, nil) // no conditions
		k8s := newDashboardClient(unsynced)
		r := &AggregatedViewsReconciler{
			recorder: rec, gitOpsViewReported: map[string]string{},
			dbHelper: &DashboardsReconciler{client: k8s, apiReader: k8s, hashCache: map[string]string{}},
		}
		templates, ok := r.runGitOpsViewPhase(context.TODO(), gitOpsViewCR(true), "ns/cr", tenants, nil, nil, nil)
		Expect(ok).To(BeTrue())
		Expect(templates).To(HaveLen(1))
		Expect(templates[0].expected()).To(BeTrue(), "its copies must still be protected")
		Expect(errors.Is(templates[0].buildErr, errDashboardNotSynchronized)).To(BeTrue())
		Expect(drain(rec)).To(BeEmpty(), "a self-clearing race is not event-worthy")
	})

	It("latches the alert-stripped notice instead of repeating it every cycle", func() {
		rec := record.NewFakeRecorder(30)
		latch := map[string]string{}
		body := `{"uid":"al","panels":[{"title":"CPU","alert":{"conditions":[]},"datasource":{"type":"tempo","uid":"$ds"}}],
		          "templating":{"list":[{"type":"datasource","name":"ds"}]}}`
		runCycles(rec, latch, dash("al", body, nil), 4)
		msgs := drain(rec)
		stripped := 0
		for _, m := range msgs {
			if strings.Contains(m, "GitOpsViewDashboardAlertStripped") {
				stripped++
			}
		}
		Expect(stripped).To(Equal(1), "got %d alert-stripped events across 4 cycles: %v", stripped, msgs)
	})

	It("latches the aggressive-refresh warning instead of repeating it every cycle", func() {
		rec := record.NewFakeRecorder(30)
		latch := map[string]string{}
		body := `{"uid":"rf","refresh":"5s","panels":[]}`
		runCycles(rec, latch, dash("rf", body, nil), 4)
		msgs := drain(rec)
		refresh := 0
		for _, m := range msgs {
			if strings.Contains(m, "GitOpsViewDashboardAggressiveRefresh") {
				refresh++
			}
		}
		Expect(refresh).To(Equal(1), "got %d refresh warnings across 4 cycles: %v", refresh, msgs)
	})

	It("keeps different reasons for one dashboard independent", func() {
		// An "alert stripped" notice must not suppress an unrelated "invalid" one
		// for the same dashboard, which a per-dashboard-only latch would do.
		rec := record.NewFakeRecorder(30)
		latch := map[string]string{}
		body := `{"uid":"both","refresh":"5s","panels":[{"title":"p","alert":{"conditions":[]}}]}`
		runCycles(rec, latch, dash("both", body, nil), 3)
		msgs := drain(rec)
		var stripped, refresh int
		for _, m := range msgs {
			if strings.Contains(m, "AlertStripped") {
				stripped++
			}
			if strings.Contains(m, "AggressiveRefresh") {
				refresh++
			}
		}
		Expect(stripped).To(Equal(1))
		Expect(refresh).To(Equal(1))
	})
})

// ---- targeted purge of tenant-org copies -----------------------------------

// purgeClient serves per-org dashboards by UID and records deletes.
type purgeClient struct {
	*utils.FullMockGrafanaClient
	present   map[string]*api.GrafanaDashboard // "org/uid" -> dashboard
	getErr    error
	searchErr error
	gets      int
	searches  int
	deleted   []string
}

func (m *purgeClient) GetDashboardInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDashboard, error) {
	m.gets++
	if m.getErr != nil {
		return nil, m.getErr
	}
	d, ok := m.present[fmt.Sprintf("%d/%s", orgID, uid)]
	if !ok {
		return nil, notFound{}
	}
	return d, nil
}

// SearchInOrg is how the purge establishes presence, so it must reflect the same
// contents as GetDashboardInOrg.
func (m *purgeClient) SearchInOrg(_ context.Context, orgID int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	m.searches++
	if m.searchErr != nil {
		return nil, m.searchErr
	}
	var out []*api.GrafanaSearchResult
	prefix := fmt.Sprintf("%d/", orgID)
	for k := range m.present {
		if strings.HasPrefix(k, prefix) {
			out = append(out, &api.GrafanaSearchResult{UID: strings.TrimPrefix(k, prefix), Type: api.GrafanaSearchTypeDashboard})
		}
	}
	return out, nil
}

func (m *purgeClient) DeleteDashboardInOrg(_ context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleted = append(m.deleted, fmt.Sprintf("%d/%s", orgID, uid))
	delete(m.present, fmt.Sprintf("%d/%s", orgID, uid))
	return &api.GrafanaDefaultResponse{}, nil
}

// notFound satisfies the client's 404 detection.
type notFound struct{}

func (notFound) Error() string   { return "status: 404" }
func (notFound) StatusCode() int { return 404 }

var _ = Describe("purging tenant-org copies of aggregate-view dashboards", Label("unit"), Label("aggregator"), func() {
	orgs := []*extv1alpha1.TenantOrg{
		{Name: "alpha", OrgID64: 10, Status: extv1alpha1.TenantOrgStatusActive},
		{Name: "beta", OrgID64: 11, Status: extv1alpha1.TenantOrgStatusActive},
		{Name: "Aggregate View — alice", OrgID64: 90, Status: extv1alpha1.TenantOrgStatusAggregated},
	}
	vars := func() *extv1alpha1.OperatorReconcileVars {
		return &extv1alpha1.OperatorReconcileVars{Organisations: orgs}
	}
	managed := &api.GrafanaDashboard{Dashboard: api.GrafanaDashboardDetail{UID: "traces", Tags: []string{managedDashboardTag}}}
	handMade := &api.GrafanaDashboard{Dashboard: api.GrafanaDashboardDetail{UID: "traces", Tags: []string{"someone-elses"}}}
	newR := func(mock *purgeClient) *DashboardsReconciler {
		return &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{},
			viewScopePurged: map[string]struct{}{}, viewScopeChecked: map[string]time.Time{}}
	}

	It("removes the operator's own copy from every tenant org", func() {
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			present: map[string]*api.GrafanaDashboard{"10/traces": managed, "11/traces": managed}}
		r := newR(mock)
		r.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		Expect(mock.deleted).To(ConsistOf("10/traces", "11/traces"))
	})

	It("never touches a dashboard that is not operator-managed", func() {
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			present: map[string]*api.GrafanaDashboard{"10/traces": handMade}}
		r := newR(mock)
		r.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		Expect(mock.deleted).To(BeEmpty(),
			"a hand-made dashboard sharing the UID must survive")
	})

	It("skips aggregate-view orgs entirely", func() {
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			present: map[string]*api.GrafanaDashboard{"90/traces": managed}}
		r := newR(mock)
		r.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		Expect(mock.deleted).To(BeEmpty(), "the view copy is the whole point of the feature")
	})

	It("costs one read per transition, not one per reconcile", func() {
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			present: map[string]*api.GrafanaDashboard{"10/traces": managed}}
		r := newR(mock)
		for i := 0; i < 5; i++ {
			r.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		}
		Expect(mock.deleted).To(ConsistOf("10/traces"))
		Expect(mock.gets).To(Equal(1),
			"a GET happens only for a copy that actually exists — never as a 404 probe")
		Expect(mock.searches).To(Equal(2),
			"one listing per tenant org, then throttled for the recheck interval")
	})

	It("keeps re-checking an org where nothing was found, because the index can lag", func() {
		// The retrofit case is exactly when a copy exists but may not be indexed
		// yet. Latching on absence there would leave the stale copy forever.
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			present: map[string]*api.GrafanaDashboard{}}
		r := newR(mock)
		r.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		Expect(r.viewScopePurged).To(BeEmpty(), "absence must not be recorded as resolved")

		By("the copy shows up once the index catches up")
		mock.present["10/traces"] = managed
		r.viewScopeChecked = map[string]time.Time{} // simulate the recheck interval elapsing
		r.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		Expect(mock.deleted).To(ConsistOf("10/traces"))
	})

	It("retries after a failed read instead of latching", func() {
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			present: map[string]*api.GrafanaDashboard{}, searchErr: errors.New("grafana unreachable")}
		r := newR(mock)
		r.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		Expect(r.viewScopePurged).To(BeEmpty(), "an unknown state must not be latched as done")
	})

	It("survives a zero-value reconciler instead of panicking on a nil map", func() {
		// The type is also constructed bare, and a nil map write panics.
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			present: map[string]*api.GrafanaDashboard{"10/traces": managed}}
		bare := &DashboardsReconciler{apiClient: mock}
		Expect(func() {
			bare.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		}).NotTo(Panic())
		Expect(mock.deleted).To(ConsistOf("10/traces"))
	})

	It("stops paging when the server ignores ?page= instead of looping forever", func(ctx SpecContext) {
		// A server that repeats page 1 would spin forever, so a regression hangs
		// rather than fails — hence the node timeout.
		present := map[string]*api.GrafanaDashboard{}
		for i := 0; i < 1000; i++ { // exactly one full page
			present[fmt.Sprintf("10/d%d", i)] = managed
		}
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(), present: present}
		r := newR(mock)
		r.purgeViewBoundTenantCopies(ctx, gitOpsViewCR(true), vars(), map[string]string{"traces": "traces"})
		Expect(mock.searches).To(BeNumerically("<=", 4),
			"one repeated full page must end the walk, not restart it")
	}, NodeTimeout(10*time.Second))

	It("does nothing at all with no view-bound dashboards", func() {
		mock := &purgeClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient(), present: map[string]*api.GrafanaDashboard{}}
		r := newR(mock)
		r.purgeViewBoundTenantCopies(context.TODO(), gitOpsViewCR(true), vars(), nil)
		Expect(mock.gets).To(BeZero())
	})
})

// ---- the author must be told, on their own object -------------------------

var _ = Describe("problems are reported on the GrafanaDashboard itself", Label("unit"), Label("aggregator"), func() {
	// A tester whose dashboard never appeared found nothing on their own CR: every
	// signal went to the Grafana CR in the operator's namespace. They went digging
	// in operator logs and reported an unrelated line as the bug.
	tenants := []*extv1alpha1.TenantOrg{{Name: "alpha", OrgID64: 10, Status: extv1alpha1.TenantOrgStatusActive}}
	synced := []metav1.Condition{{Type: "DashboardSynchronized", Status: metav1.ConditionTrue,
		Reason: "Synced", LastTransitionTime: metav1.Now(), Message: "ok"}}

	dash := func(name, json string) *grafanav1beta1.GrafanaDashboard {
		d := viewDashCR(name, json, nil)
		d.Status.Conditions = synced
		return d
	}

	// eventsFor splits the fake recorder's stream by which object it targeted.
	// FakeRecorder does not record the object, so the two are distinguished by the
	// message shape: the Grafana CR copy is prefixed with `dashboard "<name>"`.
	drain := func(rec *record.FakeRecorder) (onDashboard, onGrafanaCR []string) {
		for len(rec.Events) > 0 {
			m := <-rec.Events
			if strings.Contains(m, `dashboard "`) {
				onGrafanaCR = append(onGrafanaCR, m)
			} else {
				onDashboard = append(onDashboard, m)
			}
		}
		return
	}

	It("reports an unresolvable datasource ref on both objects", func() {
		rec := record.NewFakeRecorder(20)
		d := dash("broken", `{"uid":"broken","panels":[{"datasource":{"type":"x","uid":"nope"}}]}`)
		k8s := newDashboardClient(d)
		r := &AggregatedViewsReconciler{
			recorder: rec, gitOpsViewReported: map[string]string{},
			dbHelper: &DashboardsReconciler{client: k8s, apiReader: k8s, hashCache: map[string]string{}},
		}
		templates, _ := r.runGitOpsViewPhase(context.TODO(), gitOpsViewCR(true), "ns/cr", tenants, nil,
			[]*grafanav1beta1.GrafanaDashboard{d}, nil)
		Expect(templates).To(HaveLen(1))

		onDash, onCR := drain(rec)
		Expect(onDash).To(HaveLen(1), "the author's own object must carry the reason")
		Expect(onDash[0]).To(And(
			ContainSubstring("GitOpsViewDashboardInvalid"),
			ContainSubstring("not delivered to aggregate views"),
			ContainSubstring(`unresolvable datasource ref "nope"`)))
		Expect(onCR).To(HaveLen(1), "and the operator still sees it on the Grafana CR")
		Expect(onCR[0]).To(ContainSubstring(`dashboard "broken"`))
	})

	It("warns when a perfectly valid dashboard reached nobody", func() {
		// The worst case to debug: no error, no dashboard.
		rec := record.NewFakeRecorder(20)
		t := &viewDashboardTemplate{
			source:    dash("lonely", `{"uid":"lonely","panels":[]}`),
			crName:    "lonely",
			mirrorUID: deriveGitOpsViewUID("lonely"),
			body:      []byte(`{"uid":"x"}`),
			refPlans:  map[string]*viewRefPlan{},
		}
		r := &AggregatedViewsReconciler{recorder: rec, gitOpsViewReported: map[string]string{}}
		report := newGitOpsViewReport([]*viewDashboardTemplate{t})

		r.reportGitOpsViewRecipients(gitOpsViewCR(true), "ns/cr", []*viewDashboardTemplate{t}, report)
		onDash, _ := drain(rec)
		Expect(onDash).To(HaveLen(1))
		Expect(onDash[0]).To(And(
			ContainSubstring("GitOpsViewDashboardNoRecipients"),
			ContainSubstring("not delivered to any aggregate view")))

		By("and it says where the per-user reasons are when some were withheld")
		rec2 := record.NewFakeRecorder(20)
		r2 := &AggregatedViewsReconciler{recorder: rec2, gitOpsViewReported: map[string]string{}}
		report2 := newGitOpsViewReport([]*viewDashboardTemplate{t})
		report2.recordWithheld("lonely")
		r2.reportGitOpsViewRecipients(gitOpsViewCR(true), "ns/cr", []*viewDashboardTemplate{t}, report2)
		onDash2, _ := drain(rec2)
		Expect(onDash2[0]).To(ContainSubstring("gitOpsViewWithheld"))
	})

	It("goes quiet once the dashboard is delivered", func() {
		rec := record.NewFakeRecorder(20)
		t := &viewDashboardTemplate{
			source: dash("fine", `{"uid":"fine","panels":[]}`), crName: "fine",
			mirrorUID: deriveGitOpsViewUID("fine"), body: []byte(`{"uid":"x"}`),
			refPlans: map[string]*viewRefPlan{},
		}
		r := &AggregatedViewsReconciler{recorder: rec, gitOpsViewReported: map[string]string{}}
		report := newGitOpsViewReport([]*viewDashboardTemplate{t})
		report.recordReceived("fine")
		r.reportGitOpsViewRecipients(gitOpsViewCR(true), "ns/cr", []*viewDashboardTemplate{t}, report)
		Expect(rec.Events).To(BeEmpty())
	})
})
