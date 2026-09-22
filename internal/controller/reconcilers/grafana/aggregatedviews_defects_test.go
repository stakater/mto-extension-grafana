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
	"errors"
	"fmt"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spyzhov/ajson"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
)

// These specs pin the aggregate-view mirror defects found during the 2026-07-02
// investigation ("SOS dashboards missing from aggregate view"). The plain It
// blocks assert the CURRENT (defective) behaviour so any change is caught; the
// pending (PIt) blocks encode the DESIRED post-fix behaviour and should be
// un-pended by the fix that addresses them.
var _ = Describe("aggregated-views known defects (2026-07-02)", Label("unit"), Label("aggregator"), func() {

	// Mirroring manually-created folders is DESIRED. isDefaultFolderUID
	// must match ONLY the operator's own synthetic org-N-default folder, so that a
	// real user folder (even one whose UID is literally "default") is still mirrored
	// -- just nested under the [tenant] folder. The earlier "exclude
	// default/general from mirroring" idea was wrong and dropped.
	Describe("isDefaultFolderUID matches only the operator's synthetic folder", func() {
		It("recognises the operator's own org-N-default folder", func() {
			Expect(isDefaultFolderUID("org-2-default")).To(BeTrue())
			Expect(isDefaultFolderUID("org-11-default")).To(BeTrue())
		})

		It("does NOT match a real user folder named 'default' (so it still mirrors)", func() {
			Expect(isDefaultFolderUID("default")).To(BeFalse())
		})

		It("does NOT match Grafana's general/empty root (its dashboards flatten into [tenant])", func() {
			Expect(isDefaultFolderUID("general")).To(BeFalse())
			Expect(isDefaultFolderUID("")).To(BeFalse())
		})
	})

	// Defect 2: the "m-" UID prefix is a reserved operator namespace, but nothing
	// prevents a user- or import-created dashboard from wearing it. Consequences:
	//   - in a TENANT org it is skipped by manual discovery (isMirrorUID) so it is
	//     never mirrored AND never swept -> stranded forever (the m-sos-* dashboards
	//     found sitting in the sos tenant org);
	//   - in an AGGREGATE-VIEW org it is deleted by orphan cleanup on next reconcile.
	Describe("m- UID namespace is unprotected against collisions", func() {
		It("classifies any m- prefixed UID as an operator mirror", func() {
			Expect(isMirrorUID("m-sos-9addfbbe-sos-service")).To(BeTrue())
			Expect(isMirrorUID("m-f-abc")).To(BeTrue())
			Expect(isMirrorUID("m-sf-abc")).To(BeTrue())
		})

		It("treats a normal user/imported UID as non-mirror (eligible to mirror)", func() {
			Expect(isMirrorUID("sos-service")).To(BeFalse())
			Expect(isMirrorUID("")).To(BeFalse())
		})

		// FIX: phase-1 now surfaces stray m- content instead of silently
		// skipping it — covered by the "surfaces stray mirror content" Describe below.
	})

	// Defect 3: mirror sub-folder identity. A source folder named/uid'd "default"
	// still derives a distinct, valid mirror sub-folder UID today — i.e. nothing
	// stops it from being mirrored (reinforces Defect 1 at the folder-UID layer).
	Describe("default source folder still yields a mirrorable sub-folder UID", func() {
		It("derives a normal m-sf- UID for a 'default' source folder", func() {
			sub := deriveMirrorSubFolderUID("sos", "default")
			Expect(isMirrorFolderUID(sub)).To(BeTrue())
			Expect(len(sub)).To(BeNumerically("<=", grafanaUIDMaxLen))
		})
	})
})

// issue3SearchErrClient forces every SearchInOrg to fail, simulating a
// transient tenant-org read failure during phase 1.
type issue3SearchErrClient struct {
	*commonMockClient
}

func (m *issue3SearchErrClient) SearchInOrg(_ context.Context, _ int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return nil, errors.New("simulated tenant read failure")
}

// orphan cleanup deletes any mirror not in the "expected" set. When a
// tenant's phase-1 source read fails the expected set is incomplete, so running
// cleanup would wipe still-valid mirrors (the aggregate-view wipe). The fix
// flags such a bundle incomplete so cleanup is skipped for users holding it.
var _ = Describe("aggregated-views transient read failure must not wipe mirrors", Label("unit"), Label("aggregator"), func() {
	Describe("allBundlesComplete", func() {
		It("is true only when every bundle is complete", func() {
			Expect(allBundlesComplete([]*tenantBundle{{complete: true}, {complete: true}})).To(BeTrue())
		})
		It("is false when any bundle is incomplete", func() {
			Expect(allBundlesComplete([]*tenantBundle{{complete: true}, {complete: false}})).To(BeFalse())
		})
		It("is false for a nil bundle", func() {
			Expect(allBundlesComplete([]*tenantBundle{nil})).To(BeFalse())
		})
		It("is true for the empty set (reconcileOneUser returns before cleanup anyway)", func() {
			Expect(allBundlesComplete(nil)).To(BeTrue())
		})
	})

	Describe("buildTenantBundles records phase-1 completeness", func() {
		var (
			cr      *extv1alpha1.Grafana
			vars    *extv1alpha1.OperatorReconcileVars
			tenants []*extv1alpha1.TenantOrg
		)
		BeforeEach(func() {
			cr = &extv1alpha1.Grafana{}
			vars = &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}
			tenants = []*extv1alpha1.TenantOrg{{Name: "sos", OrgID64: 11}}
		})

		It("marks a bundle complete when the tenant folder listing succeeds", func() {
			r := &AggregatedViewsReconciler{apiClient: newCommonMockClient()}
			bundles, errs := r.buildTenantBundles(context.TODO(), cr, vars, tenants, nil, nil, "")
			Expect(errs).To(BeEmpty())
			Expect(bundles["sos"].complete).To(BeTrue())
		})

		It("marks a bundle INCOMPLETE when the tenant folder listing fails", func() {
			r := &AggregatedViewsReconciler{apiClient: &issue3SearchErrClient{commonMockClient: newCommonMockClient()}}
			bundles, errs := r.buildTenantBundles(context.TODO(), cr, vars, tenants, nil, nil, "")
			Expect(errs).NotTo(BeEmpty())
			Expect(bundles["sos"].complete).To(BeFalse(),
				"a transient tenant read failure must flag the bundle so cleanup is skipped")
		})
	})
})

// issue4Client extends the static commonMockClient (common_test.go) with
// configurable SearchInOrg results and per-UID GetDashboardFullInOrg errors,
// so a single manual dashboard's build can be forced to fail.
type issue4Client struct {
	*commonMockClient
	hits    []*api.GrafanaSearchResult
	full    map[string]*api.GrafanaDashboardFull
	fullErr map[string]error
}

func (m *issue4Client) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if params.ToMap()["type"] == string(api.GrafanaSearchTypeFolder) {
		return nil, nil // no folders — only the dashboard search returns hits
	}
	return m.hits, nil
}

func (m *issue4Client) GetDashboardFullInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDashboardFull, error) {
	if err := m.fullErr[uid]; err != nil {
		return nil, err
	}
	return m.full[uid], nil
}

// a manual (ClickOps) dashboard whose build fails is silently dropped —
// the error is returned to buildTenantBundles but that caller only LOGS it
// (aggregatedviews.go:169-171) and never reflects it in the user's status.Phase,
// so the dashboard just vanishes with phase still "Active".
var _ = Describe("aggregated-views manual dashboard build failure is dropped", Label("unit"), Label("aggregator"), func() {
	var (
		r      *AggregatedViewsReconciler
		mock   *issue4Client
		tenant *extv1alpha1.TenantOrg
		vars   *extv1alpha1.OperatorReconcileVars
		bundle *tenantBundle
	)

	BeforeEach(func() {
		mock = &issue4Client{
			commonMockClient: newCommonMockClient(),
			hits: []*api.GrafanaSearchResult{
				{UID: "good-dash", Title: "Good", Type: api.GrafanaSearchTypeDashboard},
				{UID: "bad-dash", Title: "Bad", Type: api.GrafanaSearchTypeDashboard},
			},
			full: map[string]*api.GrafanaDashboardFull{
				"good-dash": {Dashboard: json.RawMessage(`{"uid":"good-dash","title":"Good","panels":[]}`)},
			},
			fullErr: map[string]error{
				"bad-dash": errors.New("simulated fetch failure"),
			},
		}
		r = &AggregatedViewsReconciler{apiClient: mock}
		tenant = &extv1alpha1.TenantOrg{Name: "sos", OrgID64: 11}
		vars = &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}
		bundle = &tenantBundle{tenant: tenant, topFolderUID: "m-f-sos", sourceFolderToMirror: map[string]string{}}
	})

	It("drops the failing dashboard, keeps the good one, and returns (but does not surface) the error", func() {
		items, errs := r.discoverManualDashboards(context.TODO(), tenant, vars, bundle, map[string]struct{}{})

		// The good dashboard is mirrored.
		Expect(items).To(HaveLen(1))
		Expect(items[0].mirrorUID).To(Equal(deriveMirrorUID("sos", "good-dash")))

		// The failing dashboard is silently absent from the bundle.
		for _, it := range items {
			Expect(it.mirrorUID).NotTo(Equal(deriveMirrorUID("sos", "bad-dash")))
		}

		// The error IS returned to the caller and surfaced in per-user status.
		Expect(errs).To(HaveLen(1))
		Expect(errs[0].Error()).To(ContainSubstring("bad-dash"))
	})

	It("FIX: the dropped-dashboard error is threaded into the user's PartialMirror status", func() {
		cr := &extv1alpha1.Grafana{
			Spec: extv1alpha1.GrafanaSpec{
				AggregatedViews: &extv1alpha1.AggregatedViewsSpec{Enabled: true, MirrorManualDashboards: true},
			},
		}
		bundles, _ := r.buildTenantBundles(context.TODO(), cr, vars, []*extv1alpha1.TenantOrg{tenant}, nil, nil, "")
		b := bundles["sos"]

		// Good dashboard mirrored, bad one dropped.
		Expect(b.dashboards).To(HaveLen(1))
		// The bundle is flagged incomplete and carries the concrete build error...
		Expect(b.complete).To(BeFalse())
		Expect(errors.Join(b.buildErrs...).Error()).To(ContainSubstring("bad-dash"))
		// ...which reconcileOneUser turns into a PartialMirror status message
		// (not just a log line).
		Expect(incompleteBundlesError([]*tenantBundle{b})).To(ContainSubstring("bad-dash"))
	})
})

// issue8Client records DeleteDashboardInOrg calls and returns a fixed
// SearchInOrg result, to exercise the tenant-org orphan cleanup.
type issue8Client struct {
	*commonMockClient
	hits    []*api.GrafanaSearchResult
	deleted []string
}

func (m *issue8Client) SearchInOrg(_ context.Context, _ int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return m.hits, nil
}

func (m *issue8Client) DeleteDashboardInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deleted = append(m.deleted, uid)
	return nil, nil
}

// Tenant-org orphan cleanup must delete only operator-created
// dashboards (those carrying managedDashboardTag) that lost their CR. A user's
// ClickOps dashboard sharing a managed folder is untagged and must survive in
// any folder until the user deletes it themselves.
var _ = Describe("dashboards orphan cleanup only reaps tagged operator dashboards", Label("unit"), Label("dashboards"), func() {
	var (
		r    *DashboardsReconciler
		mock *issue8Client
	)

	BeforeEach(func() {
		mock = &issue8Client{
			commonMockClient: newCommonMockClient(),
			hits: []*api.GrafanaSearchResult{
				// live CR dashboard (operator-tagged, still has a CR)
				{UID: "cr-dash", Title: "GitOps dashboard", Type: api.GrafanaSearchTypeDashboard, Tags: []string{managedDashboardTag}},
				// operator dashboard whose CR was deleted (tagged, no live CR)
				{UID: "orphan-cr-dash", Title: "Deleted-CR dashboard", Type: api.GrafanaSearchTypeDashboard, Tags: []string{managedDashboardTag}},
				// user ClickOps dashboard sharing the same folder (untagged)
				{UID: "clickops-dash", Title: "User ad-hoc dashboard", Type: api.GrafanaSearchTypeDashboard},
			},
		}
		r = &DashboardsReconciler{apiClient: mock}
	})

	It("keeps untagged ClickOps content and reaps only tagged orphans", func() {
		orgs := []*extv1alpha1.TenantOrg{{Name: "sos", OrgID64: 11}}
		managedFolders := map[int64]map[string]struct{}{11: {"org-11-default": {}}}
		crProtected := map[int64]map[string]struct{}{11: {"cr-dash": {}}} // only the live CR is protected

		r.cleanupOrphanDashboards(context.TODO(), orgs, managedFolders, crProtected, nil)

		// User ClickOps dashboard is untagged -> never deleted, even sharing the folder.
		Expect(mock.deleted).NotTo(ContainElement("clickops-dash"))
		// Live CR dashboard is protected by the expected set -> kept.
		Expect(mock.deleted).NotTo(ContainElement("cr-dash"))
		// Operator dashboard whose CR was removed: tagged + no live CR -> reaped.
		Expect(mock.deleted).To(ContainElement("orphan-cr-dash"))
	})
})

// Managed-tag helpers: the marker used to distinguish operator content.
var _ = Describe("dashboards managed tag helpers", Label("unit"), Label("dashboards"), func() {
	It("hasManagedTag detects the operator tag", func() {
		Expect(hasManagedTag(&api.GrafanaSearchResult{Tags: []string{"foo", managedDashboardTag}})).To(BeTrue())
		Expect(hasManagedTag(&api.GrafanaSearchResult{Tags: []string{"foo"}})).To(BeFalse())
		Expect(hasManagedTag(&api.GrafanaSearchResult{})).To(BeFalse())
		Expect(hasManagedTag(nil)).To(BeFalse())
	})

	It("addManagedTag creates the tags array when absent", func() {
		root, err := ajson.Unmarshal([]byte(`{"uid":"d1","title":"D"}`))
		Expect(err).ToNot(HaveOccurred())
		Expect(addManagedTag(root)).To(Succeed())
		tags, err := root.GetKey("tags")
		Expect(err).ToNot(HaveOccurred())
		arr, err := tags.GetArray()
		Expect(err).ToNot(HaveOccurred())
		Expect(arr).To(HaveLen(1))
		s, _ := arr[0].GetString()
		Expect(s).To(Equal(managedDashboardTag))
	})

	It("addManagedTag preserves existing tags and is idempotent", func() {
		root, err := ajson.Unmarshal([]byte(`{"tags":["team-x"]}`))
		Expect(err).ToNot(HaveOccurred())
		Expect(addManagedTag(root)).To(Succeed())
		Expect(addManagedTag(root)).To(Succeed()) // second call must not duplicate
		tags, _ := root.GetKey("tags")
		arr, _ := tags.GetArray()
		got := make([]string, 0, len(arr))
		for _, n := range arr {
			s, _ := n.GetString()
			got = append(got, s)
		}
		Expect(got).To(ConsistOf("team-x", managedDashboardTag))
	})
})

// notFoundErr implements the StatusCode() interface api.IsNotFoundErr checks,
// so a mock can simulate a Grafana 404 without a real HTTP round-trip.
type notFoundErr struct{}

func (notFoundErr) Error() string   { return "status 404" }
func (notFoundErr) StatusCode() int { return 404 }

// issue2Client records folder create/update calls and the folder each dashboard
// is ultimately pushed to, to exercise mirror folder placement + fallback.
type issue2Client struct {
	*commonMockClient
	folders          map[string]*api.GrafanaFolder
	getErrs          map[string]error
	updateErrs       map[string]error
	createdUIDs      []string
	updated          map[string]map[string]any
	pushedFolderUIDs []string
}

func (m *issue2Client) GetFolderInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaFolder, error) {
	if err, ok := m.getErrs[uid]; ok {
		return nil, err
	}
	if f, ok := m.folders[uid]; ok {
		return f, nil
	}
	return nil, notFoundErr{}
}

func (m *issue2Client) CreateFolderInOrg(_ context.Context, _ int64, payload any) (*api.GrafanaFolder, error) {
	p, _ := payload.(map[string]any)
	uid, _ := p["uid"].(string)
	title, _ := p["title"].(string)
	m.createdUIDs = append(m.createdUIDs, uid)
	f := &api.GrafanaFolder{UID: uid, Title: title}
	m.folders[uid] = f // reflect creation so a later Get sees it
	return f, nil
}

func (m *issue2Client) UpdateFolderInOrg(_ context.Context, _ int64, uid string, payload any) (*api.GrafanaFolder, error) {
	if err, ok := m.updateErrs[uid]; ok {
		return nil, err
	}
	p, _ := payload.(map[string]any)
	m.updated[uid] = p
	return &api.GrafanaFolder{UID: uid}, nil
}

func (m *issue2Client) CreateUpdateDashboardInOrg(_ context.Context, _ int64, payload *api.GrafanaDashboardRequest) (*api.GrafanaDashboardResponse, error) {
	m.pushedFolderUIDs = append(m.pushedFolderUIDs, payload.FolderUID)
	return &api.GrafanaDashboardResponse{Status: grafanaSuccessResponse}, nil
}

// mirrored dashboards must land under their [tenant] folder, not the
// org root. ensureMirrorSubFolder must repair drift (not blindly skip), and a
// dashboard whose target folder isn't confirmed present must fall back to the
// tenant top folder (then root) instead of being pushed to an unresolved folder.
var _ = Describe("aggregated-views mirror folder placement + fallback", Label("unit"), Label("aggregator"), func() {
	var (
		r    *AggregatedViewsReconciler
		mock *issue2Client
		ctx  context.Context
	)

	BeforeEach(func() {
		mock = &issue2Client{
			commonMockClient: newCommonMockClient(),
			folders:          map[string]*api.GrafanaFolder{},
			updated:          map[string]map[string]any{},
		}
		r = &AggregatedViewsReconciler{
			apiClient:     mock,
			dbHelper:      &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			dashHashCache: map[string]string{},
		}
		ctx = context.TODO()
	})

	Describe("ensureMirrorSubFolder", func() {
		It("repairs a sub-folder whose title/parent drifted", func() {
			mock.folders["m-sf-x"] = &api.GrafanaFolder{UID: "m-sf-x", Title: "old", ParentUID: "wrong", Version: 3}
			Expect(r.ensureMirrorSubFolder(ctx, 5, "m-sf-x", "new-title", "m-f-parent")).To(Succeed())
			Expect(mock.updated).To(HaveKey("m-sf-x"))
			Expect(mock.updated["m-sf-x"]["title"]).To(Equal("new-title"))
			Expect(mock.updated["m-sf-x"]["parentUid"]).To(Equal("m-f-parent"))
		})

		It("does not update a sub-folder already matching desired title/parent", func() {
			mock.folders["m-sf-x"] = &api.GrafanaFolder{UID: "m-sf-x", Title: "t", ParentUID: "p"}
			Expect(r.ensureMirrorSubFolder(ctx, 5, "m-sf-x", "t", "p")).To(Succeed())
			Expect(mock.updated).NotTo(HaveKey("m-sf-x"))
		})

		It("creates the sub-folder when absent", func() {
			Expect(r.ensureMirrorSubFolder(ctx, 5, "m-sf-new", "T", "m-f-p")).To(Succeed())
			Expect(mock.createdUIDs).To(ContainElement("m-sf-new"))
		})

		It("treats a failed drift repair as non-blocking (the folder exists)", func() {
			mock.folders["m-sf-x"] = &api.GrafanaFolder{UID: "m-sf-x", Title: "old", ParentUID: "wrong", Version: 3}
			mock.updateErrs = map[string]error{"m-sf-x": errors.New("boom: grafana 500")}
			Expect(r.ensureMirrorSubFolder(ctx, 5, "m-sf-x", "new-title", "m-f-parent")).To(Succeed(),
				"an existing folder must not be demoted to missing over a failed repair")
		})

		It("returns errFolderStateUnknown on a transient read failure", func() {
			mock.getErrs = map[string]error{"m-sf-x": errors.New("boom: grafana 500")}
			err := r.ensureMirrorSubFolder(ctx, 5, "m-sf-x", "t", "p")
			Expect(err).To(HaveOccurred())
			Expect(errors.Is(err, errFolderStateUnknown)).To(BeTrue())
			Expect(mock.createdUIDs).To(BeEmpty(), "must not attempt creation when existence is unknown")
		})
	})

	Describe("pushBundleDashboard folder fallback", func() {
		newItem := func(folderUID string) dashboardBundleItem {
			return dashboardBundleItem{
				sourceCRName: "d",
				mirrorUID:    "m-d",
				req:          &api.GrafanaDashboardRequest{FolderUID: folderUID},
			}
		}

		It("keeps the target folder when it is confirmed present", func() {
			Expect(r.pushBundleDashboard(ctx, "ns/cr", 5, newItem("m-sf-x"), map[string]struct{}{"m-sf-x": {}}, nil, "m-f-top")).To(Succeed())
			Expect(mock.pushedFolderUIDs).To(ConsistOf("m-sf-x"))
		})

		It("falls back to the tenant top folder when the target is confirmed absent", func() {
			Expect(r.pushBundleDashboard(ctx, "ns/cr", 5, newItem("m-sf-missing"), map[string]struct{}{"m-f-top": {}}, nil, "m-f-top")).To(Succeed())
			Expect(mock.pushedFolderUIDs).To(ConsistOf("m-f-top"))
		})

		It("falls back to root when neither target nor top folder is confirmed", func() {
			Expect(r.pushBundleDashboard(ctx, "ns/cr", 5, newItem("m-sf-missing"), map[string]struct{}{}, nil, "m-f-top")).To(Succeed())
			Expect(mock.pushedFolderUIDs).To(ConsistOf(""))
		})

		It("skips the push (no relocation) when the target folder's state is unknown", func() {
			unresolved := map[string]struct{}{"m-sf-x": {}}
			Expect(r.pushBundleDashboard(ctx, "ns/cr", 5, newItem("m-sf-x"), map[string]struct{}{"m-f-top": {}}, unresolved, "m-f-top")).To(Succeed())
			Expect(mock.pushedFolderUIDs).To(BeEmpty(), "a read blip must not re-push the dashboard into a fallback folder")
			Expect(r.dashHashCache).To(BeEmpty(), "a skipped push must not cache a hash")
		})

		It("skips the push when the target is absent and the top folder's state is unknown", func() {
			unresolved := map[string]struct{}{"m-f-top": {}}
			Expect(r.pushBundleDashboard(ctx, "ns/cr", 5, newItem("m-sf-missing"), map[string]struct{}{}, unresolved, "m-f-top")).To(Succeed())
			Expect(mock.pushedFolderUIDs).To(BeEmpty(), "must not dump the dashboard at the org root over a read blip")
		})
	})

	Describe("pushBundleFolders", func() {
		It("returns the set of confirmed folders (top + created sub-folders)", func() {
			b := &tenantBundle{
				tenant:         &extv1alpha1.TenantOrg{Name: "sos"},
				topFolderUID:   "m-f-sos",
				topFolderTitle: "[sos] ",
				subFolders:     []folderRef{{uid: "m-sf-a", title: "A", parentUID: "m-f-sos"}},
			}
			confirmed, unresolved, err := r.pushBundleFolders(ctx, 5, b)
			Expect(err).ToNot(HaveOccurred())
			Expect(confirmed).To(HaveKey("m-f-sos"))
			Expect(confirmed).To(HaveKey("m-sf-a"))
			Expect(unresolved).To(BeEmpty())
		})

		It("marks a sub-folder unresolved (not absent) on a transient read failure", func() {
			mock.getErrs = map[string]error{"m-sf-a": errors.New("boom: grafana 500")}
			b := &tenantBundle{
				tenant:         &extv1alpha1.TenantOrg{Name: "sos"},
				topFolderUID:   "m-f-sos",
				topFolderTitle: "[sos] ",
				subFolders:     []folderRef{{uid: "m-sf-a", title: "A", parentUID: "m-f-sos"}},
			}
			confirmed, unresolved, err := r.pushBundleFolders(ctx, 5, b)
			Expect(err).To(HaveOccurred())
			Expect(confirmed).To(HaveKey("m-f-sos"))
			Expect(confirmed).NotTo(HaveKey("m-sf-a"))
			Expect(unresolved).To(HaveKey("m-sf-a"))
		})

		It("marks the top folder unresolved on a transient read failure", func() {
			mock.getErrs = map[string]error{"m-f-sos": errors.New("boom: grafana 500")}
			b := &tenantBundle{
				tenant:         &extv1alpha1.TenantOrg{Name: "sos"},
				topFolderUID:   "m-f-sos",
				topFolderTitle: "[sos] ",
			}
			confirmed, unresolved, err := r.pushBundleFolders(ctx, 5, b)
			Expect(err).To(HaveOccurred())
			Expect(confirmed).NotTo(HaveKey("m-f-sos"))
			Expect(unresolved).To(HaveKey("m-f-sos"))
		})
	})
})

// issue5Client returns folder hits for a folder-type search and dashboard hits
// for a dashboard-type search, so phase-1 stray-mirror detection can be exercised.
type issue5Client struct {
	*commonMockClient
	folderHits []*api.GrafanaSearchResult
	dashHits   []*api.GrafanaSearchResult
}

func (m *issue5Client) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if params.ToMap()["type"] == string(api.GrafanaSearchTypeFolder) {
		return m.folderHits, nil
	}
	return m.dashHits, nil
}

// mirror-prefixed content must never live in a tenant org. Phase 1 now
// records such content as stray (for status/log visibility) and refuses to
// mirror it — a stray m-f- folder is not re-mirrored, a stray m- dashboard is
// not discovered as a manual dashboard.
var _ = Describe("aggregated-views surfaces stray mirror content in tenant orgs", Label("unit"), Label("aggregator"), func() {
	It("records stray m- folders/dashboards and does not mirror them", func() {
		mock := &issue5Client{
			commonMockClient: newCommonMockClient(),
			folderHits: []*api.GrafanaSearchResult{
				{UID: "real-folder", Title: "Team A", Type: api.GrafanaSearchTypeFolder},
				{UID: "m-f-stray", Title: "Stray mirror folder", Type: api.GrafanaSearchTypeFolder},
			},
			dashHits: []*api.GrafanaSearchResult{
				{UID: "m-sos-deadbeef-svc", Title: "Stray mirror dash", Type: api.GrafanaSearchTypeDashboard},
			},
		}
		r := &AggregatedViewsReconciler{apiClient: mock}
		cr := &extv1alpha1.Grafana{
			Spec: extv1alpha1.GrafanaSpec{
				AggregatedViews: &extv1alpha1.AggregatedViewsSpec{Enabled: true, MirrorManualDashboards: true},
			},
		}
		vars := &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}
		tenants := []*extv1alpha1.TenantOrg{{Name: "sos", OrgID64: 11}}

		bundles, _ := r.buildTenantBundles(context.TODO(), cr, vars, tenants, nil, nil, "")
		b := bundles["sos"]

		// Both stray items are surfaced.
		Expect(b.strayMirrorUIDs).To(ConsistOf("m-f-stray", "m-sos-deadbeef-svc"))
		// The stray folder is NOT mirrored; only the real folder is.
		Expect(b.sourceFolderToMirror).To(HaveKey("real-folder"))
		Expect(b.sourceFolderToMirror).NotTo(HaveKey("m-f-stray"))
		Expect(b.subFolders).To(HaveLen(1))
		// The stray dashboard is NOT mirrored.
		Expect(b.dashboards).To(BeEmpty())
	})
})

// orgCleanupClient records DeleteOrganization calls to exercise the aggregate-view
// org sweep.
type orgCleanupClient struct {
	*commonMockClient
	deletedOrgs []int64
}

func (m *orgCleanupClient) DeleteOrganization(_ context.Context, orgID int64) (*api.GrafanaDefaultResponse, error) {
	m.deletedOrgs = append(m.deletedOrgs, orgID)
	return nil, nil
}

// Issue (org-level analogue of): a transient per-user failure
// (resolveUserTenants error) yields a Failed status; cleanupOrphanAggregatedOrgs
// must NOT delete that user's existing aggregate-view org just because it has no
// OrgID. It keeps orgs by name for any status naming one; only orgs with no
// backing user status at all are reaped.
var _ = Describe("aggregated-views org cleanup — transient failure must not delete the org", Label("unit"), Label("aggregator"), func() {
	var (
		r    *AggregatedViewsReconciler
		mock *orgCleanupClient
		vars *extv1alpha1.OperatorReconcileVars
	)

	BeforeEach(func() {
		mock = &orgCleanupClient{commonMockClient: newCommonMockClient()}
		r = &AggregatedViewsReconciler{apiClient: mock}
		vars = &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{
				{Name: AggregatedViewOrgName("alice"), OrgID64: 5, Status: extv1alpha1.TenantOrgStatusAggregated},
				{Name: AggregatedViewOrgName("bob"), OrgID64: 6, Status: extv1alpha1.TenantOrgStatusAggregated},
			},
		}
	})

	It("keeps a failed user's org (OrgName set, OrgID 0) and reaps a genuinely orphaned org", func() {
		statuses := []extv1alpha1.AggregatedViewStatus{
			// alice's reconcile failed transiently: OrgName set, no OrgID.
			{Login: "alice", OrgName: AggregatedViewOrgName("alice"), Phase: extv1alpha1.AggregatedViewPhaseFailed},
			// bob has no status at all (e.g. user removed) -> his org is a true orphan.
		}
		errs := r.cleanupOrphanAggregatedOrgs(context.TODO(), "ns/cr", vars, statuses, nil)
		Expect(errs).To(BeEmpty())
		Expect(mock.deletedOrgs).NotTo(ContainElement(int64(5)), "alice's org must survive a transient failure")
		Expect(mock.deletedOrgs).To(ConsistOf(int64(6)), "only the truly-orphaned org is deleted")
	})

	It("still keeps orgs by OrgID for healthy (Active) users", func() {
		statuses := []extv1alpha1.AggregatedViewStatus{
			{Login: "alice", OrgName: AggregatedViewOrgName("alice"), OrgID: 5, Phase: extv1alpha1.AggregatedViewPhaseActive},
			{Login: "bob", OrgName: AggregatedViewOrgName("bob"), OrgID: 6, Phase: extv1alpha1.AggregatedViewPhaseActive},
		}
		errs := r.cleanupOrphanAggregatedOrgs(context.TODO(), "ns/cr", vars, statuses, nil)
		Expect(errs).To(BeEmpty())
		Expect(mock.deletedOrgs).To(BeEmpty())
	})

	It("preserves a disabled user's org (preserveOrgNames) and reaps a truly-gone user's org", func() {
		// alice is disabled → no status, but her org name is preserved.
		// bob is gone entirely → no status, not preserved → reaped.
		preserve := map[string]struct{}{AggregatedViewOrgName("alice"): {}}
		errs := r.cleanupOrphanAggregatedOrgs(context.TODO(), "ns/cr", vars, nil, preserve)
		Expect(errs).To(BeEmpty())
		Expect(mock.deletedOrgs).NotTo(ContainElement(int64(5)), "disabled user's org must be preserved")
		Expect(mock.deletedOrgs).To(ConsistOf(int64(6)), "only the truly-gone user's org is deleted")
	})

	It("prunes the hash cache for a deleted org, keeps a surviving org's entries (no leak on churn)", func() {
		const crKey = "ns/cr"
		r.dashHashCache = map[string]string{
			aggregatedDashCacheKey(crKey, 5, "m-a"): "h", // alice's org — kept
			aggregatedDashCacheKey(crKey, 6, "m-b"): "h", // bob's org — reaped
		}
		// alice (org 5) has a status → kept; bob (org 6) has none → deleted.
		statuses := []extv1alpha1.AggregatedViewStatus{
			{Login: "alice", OrgName: AggregatedViewOrgName("alice"), OrgID: 5, Phase: extv1alpha1.AggregatedViewPhaseActive},
		}

		errs := r.cleanupOrphanAggregatedOrgs(context.TODO(), crKey, vars, statuses, nil)
		Expect(errs).To(BeEmpty())
		Expect(mock.deletedOrgs).To(ConsistOf(int64(6)))
		Expect(r.dashHashCache).To(HaveKey(aggregatedDashCacheKey(crKey, 5, "m-a")), "surviving org's cache kept")
		Expect(r.dashHashCache).NotTo(HaveKey(aggregatedDashCacheKey(crKey, 6, "m-b")), "deleted org's cache pruned")
	})
})

// paginateClient serves search results per page keyed by the "page" param, so
// pagination behaviour can be exercised.
type paginateClient struct {
	*commonMockClient
	pages map[int][]*api.GrafanaSearchResult
	calls int
}

func (m *paginateClient) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	m.calls++
	page, _ := strconv.Atoi(params.ToMap()["page"])
	return m.pages[page], nil
}

// Aggregate-view reads must paginate: a single WithLimit(1000) call silently
// truncates a >1000-item org, making the mirror expected-set incomplete and
// deleting valid mirrors (wipe/flap). searchAllPagesInOrg fetches every page.
var _ = Describe("aggregated-views searches paginate (no 1000-item truncation)", Label("unit"), Label("aggregator"), func() {
	It("fetches all pages until a short page and stops", func() {
		full := make([]*api.GrafanaSearchResult, searchPageSize)
		for i := range full {
			full[i] = &api.GrafanaSearchResult{UID: fmt.Sprintf("d%d", i)}
		}
		mock := &paginateClient{
			commonMockClient: newCommonMockClient(),
			pages: map[int][]*api.GrafanaSearchResult{
				1: full,
				2: {{UID: "tail-1"}, {UID: "tail-2"}},
			},
		}
		r := &AggregatedViewsReconciler{apiClient: mock}

		all, err := r.searchAllPagesInOrg(context.TODO(), 11,
			api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeDashboard))
		Expect(err).ToNot(HaveOccurred())
		Expect(all).To(HaveLen(searchPageSize + 2))
		Expect(mock.calls).To(Equal(2)) // page 1 (full) + page 2 (short) → stop
	})

	It("makes a single call when the first page is short", func() {
		mock := &paginateClient{
			commonMockClient: newCommonMockClient(),
			pages:            map[int][]*api.GrafanaSearchResult{1: {{UID: "a"}, {UID: "b"}}},
		}
		r := &AggregatedViewsReconciler{apiClient: mock}

		all, err := r.searchAllPagesInOrg(context.TODO(), 11,
			api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeFolder))
		Expect(err).ToNot(HaveOccurred())
		Expect(all).To(HaveLen(2))
		Expect(mock.calls).To(Equal(1))
	})
})

// A transient cleanup search failure must NOT wipe the dashboard hash cache —
// otherwise every mirror re-pushes next cycle and every user's browser reloads
// (the exact churn the hash cache prevents).
var _ = Describe("aggregated-views cleanup — search failure preserves the hash cache", Label("unit"), Label("aggregator"), func() {
	It("leaves the hash cache intact when the mirror dashboard search errors", func() {
		mock := &issue3SearchErrClient{commonMockClient: newCommonMockClient()} // all SearchInOrg fail
		const crKey = "ns/cr"
		r := &AggregatedViewsReconciler{
			apiClient: mock,
			dashHashCache: map[string]string{
				aggregatedDashCacheKey(crKey, 4, "m-pe-abc"):  "hash1",
				aggregatedDashCacheKey(crKey, 4, "m-sos-def"): "hash2",
			},
		}
		expectedDash := map[string]struct{}{"m-pe-abc": {}, "m-sos-def": {}}

		r.cleanupOrphanMirrorContent(context.TODO(), crKey, 4, map[string]struct{}{}, expectedDash, map[string]struct{}{}, true, false)

		// Self-heal is skipped on error → no cache entries dropped → no mass re-push.
		Expect(r.dashHashCache).To(HaveLen(2))
		Expect(r.dashHashCache).To(HaveKey(aggregatedDashCacheKey(crKey, 4, "m-pe-abc")))
		Expect(r.dashHashCache).To(HaveKey(aggregatedDashCacheKey(crKey, 4, "m-sos-def")))
	})
})

// The mirror hash cache is shared across all Grafana CRs (memoized stage
// reconciler). Its key must be CR-namespaced, or two CRs with the same tenant
// org IDs + deterministic mirror UIDs collide: one CR's push suppresses the
// other's, whose mirror never appears.
var _ = Describe("aggregated-views hash cache is CR-namespaced", Label("unit"), Label("aggregator"), func() {
	It("distinguishes cache keys per CR", func() {
		a := aggregatedDashCacheKey("ns/cr-a", 4, "m-shared")
		b := aggregatedDashCacheKey("ns/cr-b", 4, "m-shared")
		Expect(a).NotTo(Equal(b))
		Expect(aggregatedDashCacheKey("ns/cr-a", 4, "m-shared")).To(Equal(a)) // deterministic
	})

	It("pushes an identical mirror for two CRs, but hash-skips a same-CR re-push", func() {
		mock := &issue2Client{
			commonMockClient: newCommonMockClient(),
			folders:          map[string]*api.GrafanaFolder{},
			updated:          map[string]map[string]any{},
		}
		r := &AggregatedViewsReconciler{
			apiClient:     mock,
			dbHelper:      &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			dashHashCache: map[string]string{},
		}
		item := dashboardBundleItem{
			sourceCRName: "d",
			mirrorUID:    "m-shared",
			req:          &api.GrafanaDashboardRequest{FolderUID: "", Dashboard: simplejson.New()},
		}
		confirmed := map[string]struct{}{}

		// Two CRs, same org ID + same mirror UID + same content.
		Expect(r.pushBundleDashboard(context.TODO(), "ns/cr-a", 4, item, confirmed, nil, "")).To(Succeed())
		Expect(r.pushBundleDashboard(context.TODO(), "ns/cr-b", 4, item, confirmed, nil, "")).To(Succeed())
		Expect(mock.pushedFolderUIDs).To(HaveLen(2), "each CR must push its own mirror; no cross-CR suppression")

		// A same-CR re-push of the unchanged mirror is still hash-skipped.
		Expect(r.pushBundleDashboard(context.TODO(), "ns/cr-a", 4, item, confirmed, nil, "")).To(Succeed())
		Expect(mock.pushedFolderUIDs).To(HaveLen(2), "unchanged same-CR mirror is cache-skipped")
	})
})

// the self-heal for user-deleted mirrors must run even when orphan
// deletion is skipped (incomplete phase-1 input). Otherwise one incomplete
// tenant bundle would freeze self-heal for every tenant, and a mirror a user
// deleted would never be re-created (hash cache still believes it's pushed).
var _ = Describe("aggregated-views self-heal runs even when orphan deletion is skipped", Label("unit"), Label("aggregator"), func() {
	It("drops the cache for a user-deleted mirror but deletes no orphans when deleteOrphans=false", func() {
		mock := &issue8Client{
			commonMockClient: newCommonMockClient(),
			hits: []*api.GrafanaSearchResult{
				// An orphan mirror is present; the expected mirror m-expected is
				// absent (the user deleted it from their aggregated view).
				{UID: "m-orphan", Type: api.GrafanaSearchTypeDashboard},
			},
		}
		const crKey = "ns/cr"
		r := &AggregatedViewsReconciler{
			apiClient: mock,
			dashHashCache: map[string]string{
				aggregatedDashCacheKey(crKey, 4, "m-expected"): "h1",
				aggregatedDashCacheKey(crKey, 4, "m-orphan"):   "h2",
			},
		}
		expectedDash := map[string]struct{}{"m-expected": {}} // m-orphan is NOT expected

		// deleteOrphans=false → untrustworthy input (an incomplete bundle).
		r.cleanupOrphanMirrorContent(context.TODO(), crKey, 4, map[string]struct{}{}, expectedDash, map[string]struct{}{}, false, false)

		// Self-heal ran: the user-deleted mirror's cache entry is dropped so it
		// re-pushes next reconcile.
		Expect(r.dashHashCache).NotTo(HaveKey(aggregatedDashCacheKey(crKey, 4, "m-expected")))
		// Orphan deletion was correctly skipped: nothing deleted, orphan cache kept.
		Expect(mock.deleted).To(BeEmpty())
		Expect(r.dashHashCache).To(HaveKey(aggregatedDashCacheKey(crKey, 4, "m-orphan")))
	})
})

// When the feature is disabled (or there are no tenant orgs), the early returns
// clear Status.AggregatedViews; they must also clear Status.StrayMirrorTenantOrgs
// so a stale report doesn't linger after the feature is turned off.
var _ = Describe("aggregated-views disabled clears stale status", Label("unit"), Label("aggregator"), func() {
	It("clears StrayMirrorTenantOrgs when aggregatedViews is disabled", func() {
		r := &AggregatedViewsReconciler{}
		cr := &extv1alpha1.Grafana{} // Spec.AggregatedViews == nil → disabled
		cr.Status.AggregatedViews = []extv1alpha1.AggregatedViewStatus{{Login: "x"}}
		cr.Status.StrayMirrorTenantOrgs = []string{"sos"}

		st, err := r.Reconcile(context.TODO(), cr, &extv1alpha1.OperatorReconcileVars{}, nil, ctrl.Request{})
		Expect(err).ToNot(HaveOccurred())
		Expect(st).To(Equal(metav1.ConditionTrue))
		Expect(cr.Status.AggregatedViews).To(BeNil())
		Expect(cr.Status.StrayMirrorTenantOrgs).To(BeNil(), "stale stray report must be cleared when disabled")
	})
})

// conflictErr implements the StatusCode() interface api.IsConflictErr checks,
// simulating a Grafana 409 (user already a member).
type conflictErr struct{}

func (conflictErr) Error() string   { return "status 409" }
func (conflictErr) StatusCode() int { return 409 }

// membershipClient records membership calls for ensureUserMembershipDiff.
type membershipClient struct {
	*commonMockClient
	addErr      error
	addCalls    int
	updateCalls int
}

func (m *membershipClient) AddUserToOrg(_ context.Context, _ int64, _, _ string) (*api.GrafanaDefaultResponse, error) {
	m.addCalls++
	return nil, m.addErr
}

func (m *membershipClient) UpdateUserRoleInOrg(_ context.Context, _, _ int64, _ string) (*api.GrafanaDefaultResponse, error) {
	m.updateCalls++
	return nil, nil
}

// ensureUserMembershipDiff must report added=true only when it genuinely creates
// the membership. A 409 (already a member) must report added=false so the caller
// does not reset an existing member's chosen default org (SetUserUsingOrg).
var _ = Describe("aggregated-views membership — added flag vs 409", Label("unit"), Label("aggregator"), func() {
	user := &api.GrafanaUser{ID: 7, Login: "alice"}

	It("reports added=true when the user is genuinely added", func() {
		mock := &membershipClient{commonMockClient: newCommonMockClient()}
		r := &AggregatedViewsReconciler{apiClient: mock}
		added, err := r.ensureUserMembershipDiff(context.TODO(), 5, user, "Editor", "")
		Expect(err).ToNot(HaveOccurred())
		Expect(added).To(BeTrue())
		Expect(mock.addCalls).To(Equal(1))
	})

	It("reports added=false on a 409 (already a member) — default org must not be reset", func() {
		mock := &membershipClient{commonMockClient: newCommonMockClient(), addErr: conflictErr{}}
		r := &AggregatedViewsReconciler{apiClient: mock}
		added, err := r.ensureUserMembershipDiff(context.TODO(), 5, user, "Editor", "")
		Expect(err).ToNot(HaveOccurred(), "409 is not a failure")
		Expect(added).To(BeFalse(), "a 409 is not a first landing")
	})

	It("repairs the role on a 409 — the actual role is unknown and may be elevated", func() {
		mock := &membershipClient{commonMockClient: newCommonMockClient(), addErr: conflictErr{}}
		r := &AggregatedViewsReconciler{apiClient: mock}
		_, err := r.ensureUserMembershipDiff(context.TODO(), 5, user, "Viewer", "")
		Expect(err).ToNot(HaveOccurred())
		Expect(mock.updateCalls).To(Equal(1),
			"a 409 means the membership exists with an unknown role; it must be PATCHed to the desired role, not assumed correct")
	})

	It("reports added=false when the user is already a member and only the role changes", func() {
		mock := &membershipClient{commonMockClient: newCommonMockClient()}
		r := &AggregatedViewsReconciler{apiClient: mock}
		added, err := r.ensureUserMembershipDiff(context.TODO(), 5, user, "Editor", "Viewer")
		Expect(err).ToNot(HaveOccurred())
		Expect(added).To(BeFalse())
		Expect(mock.addCalls).To(Equal(0))
		Expect(mock.updateCalls).To(Equal(1))
	})
})
