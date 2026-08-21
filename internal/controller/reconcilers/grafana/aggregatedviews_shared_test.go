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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spyzhov/ajson"
	"k8s.io/client-go/tools/record"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

var _ = Describe("shared mirror UID derivations", Label("unit"), Label("aggregator"), func() {
	It("is deterministic, bounded, and prefix-clean", func() {
		a := deriveSharedMirrorUID("alice", "dash-1")
		b := deriveSharedMirrorUID("alice", "dash-1")
		Expect(a).To(Equal(b))
		Expect(len(a)).To(BeNumerically("<=", 40))
		Expect(isSharedMirrorUID(a)).To(BeTrue())
		Expect(isMirrorUID(a)).To(BeTrue(), "cleanup must own shared copies")
		Expect(isMirrorFolderUID(a)).To(BeFalse(), "a shared copy is not a folder-class UID")
	})

	It("is distinct across authors and sources", func() {
		Expect(deriveSharedMirrorUID("alice", "d")).NotTo(Equal(deriveSharedMirrorUID("bob", "d")))
		Expect(deriveSharedMirrorUID("alice", "d1")).NotTo(Equal(deriveSharedMirrorUID("alice", "d2")))
	})

	It("cannot collide with a per-tenant mirror of a tenant literally named s", func() {
		// Same UID SHAPE ("m-s-<hash8>-<base>"), but the salts differ so the
		// hash anchors never match.
		Expect(deriveSharedMirrorUID("alice", "prom")).NotTo(Equal(deriveMirrorUID("s", "prom")))
	})

	It("stays within 40 chars for long source UIDs", func() {
		long := "a-very-long-dashboard-uid-created-by-grafana-ui"
		Expect(len(deriveSharedMirrorUID("someone", long))).To(BeNumerically("<=", 40))
	})

	It("derives a folder-class shared folder UID distinct from tenant top folders", func() {
		f := deriveSharedFolderUID("alice")
		Expect(isMirrorFolderUID(f)).To(BeTrue(), "must be reaped by the existing folder sweep")
		Expect(f).NotTo(Equal(deriveMirrorFolderUID("alice")), "distinct salt from tenant top folders")
		Expect(len(f)).To(BeNumerically("<=", 40))
	})
})

var _ = Describe("templateVarName", Label("unit"), Label("aggregator"), func() {
	DescribeTable("extracts the variable name",
		func(ref, want string) { Expect(templateVarName(ref)).To(Equal(want)) },
		Entry("dollar form", "$ds", "ds"),
		Entry("braced form", "${ds}", "ds"),
		Entry("braced with format", "${ds:text}", "ds"),
	)
})

var _ = Describe("scanSharedDashboardRefs — ref-shape taxonomy", Label("unit"), Label("aggregator"), func() {
	var (
		payUID  = deriveMirrorUID("payments", "prom")
		chkUID  = deriveMirrorUID("checkout", "prom")
		uniUID  = deriveUnionMirrorUID("tempo")
		reverse map[string]string
		unions  map[string]struct{}
	)
	BeforeEach(func() {
		reverse = map[string]string{payUID: "payments", chkUID: "checkout"}
		unions = map[string]struct{}{uniUID: {}}
	})

	scan := func(jsonStr string) *sharedRefScan {
		root, err := ajson.Unmarshal([]byte(jsonStr))
		Expect(err).NotTo(HaveOccurred())
		s, err := scanSharedDashboardRefs(root, reverse, unions)
		Expect(err).NotTo(HaveOccurred())
		return s
	}

	It("resolves concrete mirror refs across panels, nested rows, targets, templating, and annotations", func() {
		s := scan(fmt.Sprintf(`{
			"panels":[
				{"datasource":{"type":"prometheus","uid":%q},"targets":[{"datasource":{"type":"prometheus","uid":%q}}]},
				{"type":"row","panels":[{"datasource":{"type":"prometheus","uid":%q}}]}
			],
			"templating":{"list":[{"type":"query","datasource":{"type":"prometheus","uid":%q}}]},
			"annotations":{"list":[{"datasource":{"type":"prometheus","uid":%q}}]}
		}`, payUID, chkUID, payUID, chkUID, payUID))
		Expect(s.tenants).To(HaveLen(2))
		Expect(s.tenants).To(HaveKey("payments"))
		Expect(s.tenants).To(HaveKey("checkout"))
		Expect(s.reasons).To(BeEmpty())
	})

	It("allows Grafana's auto-added built-in annotation ref (object form, the shape every UI dashboard carries)", func() {
		s := scan(`{"annotations":{"list":[{"builtIn":1,"datasource":{"type":"grafana","uid":"-- Grafana --"},"name":"Annotations & Alerts"}]},"panels":[]}`)
		Expect(s.reasons).To(BeEmpty())
		Expect(s.tenants).To(BeEmpty())
	})

	It("allows built-in refs in legacy string form", func() {
		s := scan(`{"panels":[{"datasource":"-- Grafana --"}]}`)
		Expect(s.reasons).To(BeEmpty())
	})

	It("handles mixed panels: panel-level -- Mixed -- allowed, per-target refs resolved", func() {
		s := scan(fmt.Sprintf(`{"panels":[{"datasource":{"type":"datasource","uid":"-- Mixed --"},"targets":[
			{"datasource":{"type":"prometheus","uid":%q}},
			{"datasource":{"type":"prometheus","uid":%q}}
		]}]}`, payUID, chkUID))
		Expect(s.reasons).To(BeEmpty())
		Expect(s.tenants).To(HaveLen(2))
	})

	It("allows null and omitted datasource refs (viewer org default)", func() {
		s := scan(`{"panels":[{"datasource":null},{"title":"no ds key"}]}`)
		Expect(s.reasons).To(BeEmpty())
		Expect(s.tenants).To(BeEmpty())
	})

	It("allows refs through a defined datasource-type variable and ignores its saved selection", func() {
		s := scan(fmt.Sprintf(`{
			"templating":{"list":[{"type":"datasource","name":"ds","current":{"value":%q}}]},
			"panels":[{"datasource":{"type":"prometheus","uid":"${ds}"}}]
		}`, payUID))
		Expect(s.reasons).To(BeEmpty())
		Expect(s.tenants).To(BeEmpty(), "variable refs and current.value contribute no tenants")
	})

	It("fails closed on a $var ref with no matching datasource-type variable", func() {
		s := scan(`{"panels":[{"datasource":{"type":"prometheus","uid":"${mystery}"}}]}`)
		Expect(s.reasons).To(HaveLen(1))
		Expect(s.reasons[0]).To(ContainSubstring("mystery"))
	})

	It("fails closed on string-form name refs", func() {
		s := scan(`{"panels":[{"datasource":"Prometheus (payments)"}]}`)
		Expect(s.reasons).To(HaveLen(1))
	})

	It("fails closed on unknown concrete UIDs", func() {
		s := scan(`{"panels":[{"datasource":{"type":"prometheus","uid":"hand-made-ds"}}]}`)
		Expect(s.reasons).To(HaveLen(1))
		Expect(s.reasons[0]).To(ContainSubstring("hand-made-ds"))
	})

	It("fails closed on library panels", func() {
		s := scan(`{"panels":[{"libraryPanel":{"uid":"lib-1"}}]}`)
		Expect(s.reasons).To(HaveLen(1))
		Expect(s.reasons[0]).To(ContainSubstring("library panel"))
	})

	It("collects union datasource refs separately", func() {
		s := scan(fmt.Sprintf(`{"panels":[{"datasource":{"type":"tempo","uid":%q}}]}`, uniUID))
		Expect(s.reasons).To(BeEmpty())
		Expect(s.tenants).To(BeEmpty())
		Expect(s.unionUIDs).To(HaveKey(uniUID))
	})

	It("returns empty sets for a text-only dashboard", func() {
		s := scan(`{"panels":[{"type":"text","options":{"content":"hello"}}]}`)
		Expect(s.tenants).To(BeEmpty())
		Expect(s.unionUIDs).To(BeEmpty())
		Expect(s.reasons).To(BeEmpty())
	})
})

var _ = Describe("ensureSharedTag", Label("unit"), Label("aggregator"), func() {
	marshal := func(root *ajson.Node) string {
		b, err := ajson.Marshal(root)
		Expect(err).NotTo(HaveOccurred())
		return string(b)
	}

	It("creates the tags array when absent", func() {
		root, _ := ajson.Unmarshal([]byte(`{"title":"t"}`))
		Expect(ensureSharedTag(root)).To(Succeed())
		Expect(marshal(root)).To(ContainSubstring(`"mto-shared"`))
	})

	It("appends to existing tags and is idempotent (hash-stable)", func() {
		root, _ := ajson.Unmarshal([]byte(`{"tags":["team-a"]}`))
		Expect(ensureSharedTag(root)).To(Succeed())
		once := marshal(root)
		Expect(once).To(ContainSubstring(`"team-a"`))
		Expect(once).To(ContainSubstring(`"mto-shared"`))
		Expect(ensureSharedTag(root)).To(Succeed())
		Expect(marshal(root)).To(Equal(once), "re-tagging must not change the payload")
	})
})

var _ = Describe("sharedItemQualifies", Label("unit"), Label("aggregator"), func() {
	payments := &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: "payments"}}
	checkout := &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: "checkout"}}
	billing := &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: "billing"}}

	tenantsOf := func(bundles ...*tenantBundle) map[string]struct{} {
		out := map[string]struct{}{}
		for _, b := range bundles {
			out[b.tenant.Name] = struct{}{}
		}
		return out
	}
	item := &sharedItem{
		authorLogin:       "alice",
		referencedTenants: map[string]struct{}{"payments": {}, "checkout": {}},
	}

	It("qualifies a recipient with the exact tenant set", func() {
		Expect(sharedItemQualifies(item, "bob", tenantsOf(payments, checkout), []*tenantBundle{payments, checkout}, nil)).To(BeTrue())
	})
	It("qualifies a recipient with a superset", func() {
		Expect(sharedItemQualifies(item, "bob", tenantsOf(payments, checkout, billing), []*tenantBundle{payments, checkout, billing}, nil)).To(BeTrue())
	})
	It("rejects a recipient missing a referenced tenant", func() {
		Expect(sharedItemQualifies(item, "carol", tenantsOf(payments), []*tenantBundle{payments}, nil)).To(BeFalse())
	})
	It("never propagates back to the author", func() {
		Expect(sharedItemQualifies(item, "alice", tenantsOf(payments, checkout), []*tenantBundle{payments, checkout}, nil)).To(BeFalse())
	})
	It("rejects a zero-anchor item (no tenants, no unions)", func() {
		empty := &sharedItem{authorLogin: "alice", referencedTenants: map[string]struct{}{}}
		Expect(sharedItemQualifies(empty, "bob", tenantsOf(payments), []*tenantBundle{payments}, nil)).To(BeFalse())
	})

	Context("union datasource refs", func() {
		uni := deriveUnionMirrorUID("tempo")
		tmpl := []*unionTraceTemplate{{
			uid:            uni,
			allowedTenants: map[string]struct{}{"payments": {}, "checkout": {}},
		}}
		unionItem := &sharedItem{
			authorLogin:       "alice",
			referencedTenants: map[string]struct{}{"payments": {}},
			unionUIDs:         []string{uni},
		}

		It("qualifies a recipient with ≥2 tenants in the union's scope", func() {
			Expect(sharedItemQualifies(unionItem, "bob", tenantsOf(payments, checkout), []*tenantBundle{payments, checkout}, tmpl)).To(BeTrue())
		})
		It("rejects a recipient whose org gets no union DS (<2 in-scope tenants)", func() {
			Expect(sharedItemQualifies(unionItem, "carol", tenantsOf(payments), []*tenantBundle{payments}, tmpl)).To(BeFalse())
		})
		It("fails closed on a union ref with no template this cycle", func() {
			Expect(sharedItemQualifies(unionItem, "bob", tenantsOf(payments, checkout), []*tenantBundle{payments, checkout}, nil)).To(BeFalse())
		})
	})
})

var _ = Describe("sharedWithheldForStatus", Label("unit"), Label("aggregator"), func() {
	It("passes short lists through", func() {
		Expect(sharedWithheldForStatus([]string{"a", "b"})).To(Equal([]string{"a", "b"}))
	})
	It("bounds long lists with an overflow marker", func() {
		in := []string{"a", "b", "c", "d", "e", "f", "g"}
		out := sharedWithheldForStatus(in)
		Expect(out).To(HaveLen(6))
		Expect(out[5]).To(Equal("+2 more (see logs)"))
	})
})

var _ = Describe("aggregatedViewStatusEqualExceptTime — shared fields", Label("unit"), Label("aggregator"), func() {
	base := extv1alpha1.AggregatedViewStatus{Login: "a", SharedDashboardCount: 1, SharedAuthoredCount: 2, SharedWithheld: []string{"x: y"}}
	It("treats identical shared fields as equal", func() {
		Expect(aggregatedViewStatusEqualExceptTime(base, base)).To(BeTrue())
	})
	It("detects each shared-field change", func() {
		c := base
		c.SharedDashboardCount = 9
		Expect(aggregatedViewStatusEqualExceptTime(base, c)).To(BeFalse())
		c = base
		c.SharedAuthoredCount = 9
		Expect(aggregatedViewStatusEqualExceptTime(base, c)).To(BeFalse())
		c = base
		c.SharedWithheld = []string{"other"}
		Expect(aggregatedViewStatusEqualExceptTime(base, c)).To(BeFalse())
	})
})

// sharedDiscClient serves search hits and full-dashboard payloads for one
// author org, with per-UID fetch errors.
type sharedDiscClient struct {
	*commonMockClient
	hits    []*api.GrafanaSearchResult
	full    map[string]*api.GrafanaDashboardFull
	fullErr map[string]error
	searchE error
}

func (m *sharedDiscClient) SearchInOrg(_ context.Context, _ int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if m.searchE != nil {
		return nil, m.searchE
	}
	return m.hits, nil
}

func (m *sharedDiscClient) GetDashboardFullInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDashboardFull, error) {
	if err := m.fullErr[uid]; err != nil {
		return nil, err
	}
	return m.full[uid], nil
}

var _ = Describe("discoverSharedDashboards", Label("unit"), Label("aggregator"), func() {
	payUID := deriveMirrorUID("payments", "prom")
	reverse := map[string]string{payUID: "payments"}
	noTenants := func() (map[string]struct{}, error) { return map[string]struct{}{"payments": {}}, nil }

	It("builds items for user dashboards, skips mirrors, withholds unresolvable ones", func() {
		mock := &sharedDiscClient{
			commonMockClient: newCommonMockClient(),
			hits: []*api.GrafanaSearchResult{
				{UID: "user-dash", Title: "Latency", Type: api.GrafanaSearchTypeDashboard},
				{UID: deriveMirrorUID("payments", "mirrored"), Title: "Mirror", Type: api.GrafanaSearchTypeDashboard},
				{UID: "bad-ref", Title: "Broken", Type: api.GrafanaSearchTypeDashboard},
			},
			full: map[string]*api.GrafanaDashboardFull{
				"user-dash": {Dashboard: json.RawMessage(fmt.Sprintf(
					`{"uid":"user-dash","title":"Latency","panels":[{"datasource":{"type":"prometheus","uid":%q}}]}`, payUID))},
				"bad-ref": {Dashboard: json.RawMessage(
					`{"uid":"bad-ref","title":"Broken","panels":[{"datasource":{"type":"prometheus","uid":"nope"}}]}`)},
			},
		}
		r := &AggregatedViewsReconciler{apiClient: mock}
		bundle := r.discoverSharedDashboards(context.TODO(), 42, "alice", reverse, nil, noTenants)

		Expect(bundle.complete).To(BeTrue())
		Expect(bundle.items).To(HaveLen(1))
		item := bundle.items[0]
		Expect(item.mirrorUID).To(Equal(deriveSharedMirrorUID("alice", "user-dash")))
		Expect(item.referencedTenants).To(HaveKey("payments"))
		Expect(item.req.FolderUID).To(Equal(deriveSharedFolderUID("alice")))
		Expect(item.req.Message).To(ContainSubstring("alice"))
		payload, err := item.req.Dashboard.Encode()
		Expect(err).NotTo(HaveOccurred())
		Expect(string(payload)).To(ContainSubstring(`"mto-shared"`))

		Expect(bundle.withheld).To(HaveLen(1))
		Expect(bundle.withheld[0]).To(ContainSubstring("Broken"))
		Expect(bundle.withheld[0]).To(ContainSubstring("nope"))
	})

	It("marks the bundle incomplete on a fetch failure (protection input)", func() {
		mock := &sharedDiscClient{
			commonMockClient: newCommonMockClient(),
			hits:             []*api.GrafanaSearchResult{{UID: "user-dash", Type: api.GrafanaSearchTypeDashboard}},
			fullErr:          map[string]error{"user-dash": errors.New("boom")},
		}
		r := &AggregatedViewsReconciler{apiClient: mock}
		bundle := r.discoverSharedDashboards(context.TODO(), 42, "alice", reverse, nil, noTenants)
		Expect(bundle.complete).To(BeFalse())
		Expect(bundle.items).To(BeEmpty())
	})

	It("marks the bundle incomplete on a search failure", func() {
		mock := &sharedDiscClient{commonMockClient: newCommonMockClient(), searchE: errors.New("boom")}
		r := &AggregatedViewsReconciler{apiClient: mock}
		bundle := r.discoverSharedDashboards(context.TODO(), 42, "alice", reverse, nil, noTenants)
		Expect(bundle.complete).To(BeFalse())
	})

	It("uses the author's tenant set for zero-ref dashboards", func() {
		mock := &sharedDiscClient{
			commonMockClient: newCommonMockClient(),
			hits:             []*api.GrafanaSearchResult{{UID: "notes", Title: "Notes", Type: api.GrafanaSearchTypeDashboard}},
			full: map[string]*api.GrafanaDashboardFull{
				"notes": {Dashboard: json.RawMessage(`{"uid":"notes","title":"Notes","panels":[{"type":"text"}]}`)},
			},
		}
		r := &AggregatedViewsReconciler{apiClient: mock}
		bundle := r.discoverSharedDashboards(context.TODO(), 42, "alice", reverse, nil, noTenants)
		Expect(bundle.complete).To(BeTrue())
		Expect(bundle.items).To(HaveLen(1))
		Expect(bundle.items[0].referencedTenants).To(HaveKey("payments"))
	})
})

var _ = Describe("pushSharedDashboards", Label("unit"), Label("aggregator"), func() {
	var (
		mock     *utils.FullMockGrafanaClient
		r        *AggregatedViewsReconciler
		payments *tenantBundle
		checkout *tenantBundle
		bundles  map[string]*sharedBundle
	)
	const orgID int64 = 77
	const crKey = "ns/cr"

	newItem := func(author, source string, tenants ...string) sharedItem {
		ref := map[string]struct{}{}
		for _, t := range tenants {
			ref[t] = struct{}{}
		}
		req := &api.GrafanaDashboardRequest{FolderUID: deriveSharedFolderUID(author), Overwrite: true}
		raw := fmt.Sprintf(`{"uid":%q,"title":"T"}`, deriveSharedMirrorUID(author, source))
		Expect(json.Unmarshal([]byte(raw), &req.Dashboard)).To(Succeed())
		return sharedItem{
			authorLogin: author, sourceUID: source,
			mirrorUID:         deriveSharedMirrorUID(author, source),
			referencedTenants: ref,
			req:               req,
		}
	}

	BeforeEach(func() {
		mock = utils.NewFullMockGrafanaClient()
		r = &AggregatedViewsReconciler{
			apiClient:     mock,
			dbHelper:      &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			dashHashCache: map[string]string{},
		}
		payments = &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: "payments"}}
		checkout = &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: "checkout"}}
		item := newItem("alice", "d1", "payments", "checkout")
		bundles = map[string]*sharedBundle{"alice": {authorLogin: "alice", complete: true, items: []sharedItem{item}}}
	})

	It("pushes a qualifying copy into the recipient's org with expected sets populated", func() {
		expectedDash := map[string]struct{}{}
		expectedFolders := map[string]struct{}{}
		received, errs := r.pushSharedDashboards(context.TODO(), crKey, orgID, "bob",
			[]*tenantBundle{payments, checkout}, bundles, nil, expectedDash, expectedFolders)

		Expect(errs).To(BeEmpty())
		Expect(received).To(Equal(1))
		Expect(expectedDash).To(HaveKey(deriveSharedMirrorUID("alice", "d1")))
		Expect(expectedFolders).To(HaveKey(deriveSharedFolderUID("alice")))
		Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(Equal(1))
	})

	It("pushes nothing for a recipient missing a referenced tenant", func() {
		received, errs := r.pushSharedDashboards(context.TODO(), crKey, orgID, "carol",
			[]*tenantBundle{payments}, bundles, nil, map[string]struct{}{}, map[string]struct{}{})
		Expect(errs).To(BeEmpty())
		Expect(received).To(BeZero())
		Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(BeZero())
	})

	It("never pushes an author's dashboards back to the author", func() {
		received, _ := r.pushSharedDashboards(context.TODO(), crKey, orgID, "alice",
			[]*tenantBundle{payments, checkout}, bundles, nil, map[string]struct{}{}, map[string]struct{}{})
		Expect(received).To(BeZero())
		Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(BeZero())
	})

	It("keeps UIDs expected but skips pushes when the shared folder state is unknown", func() {
		mock.SetOrgError("GetFolderInOrg", orgID, errors.New("transient"))
		expectedDash := map[string]struct{}{}
		expectedFolders := map[string]struct{}{}
		received, errs := r.pushSharedDashboards(context.TODO(), crKey, orgID, "bob",
			[]*tenantBundle{payments, checkout}, bundles, nil, expectedDash, expectedFolders)

		Expect(errs).NotTo(BeEmpty())
		Expect(received).To(Equal(1), "protected, not dropped")
		Expect(expectedDash).To(HaveKey(deriveSharedMirrorUID("alice", "d1")))
		Expect(expectedFolders).To(HaveKey(deriveSharedFolderUID("alice")))
		Expect(mock.GetCallCount("CreateUpdateDashboardInOrg")).To(BeZero(),
			"never push into an unconfirmed folder (Grafana would drop it at the org root)")
	})
})

var _ = Describe("cleanupOrphanMirrorContent — shared-copy protection", Label("unit"), Label("aggregator"), func() {
	const crKey = "ns/cr"
	const orgID int64 = 7

	newMock := func() *mirrorCleanupClient {
		return &mirrorCleanupClient{
			FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			dashboards: []*api.GrafanaSearchResult{
				{UID: deriveSharedMirrorUID("alice", "d1"), Type: api.GrafanaSearchTypeDashboard},
				{UID: "m-tenant-orphan", Type: api.GrafanaSearchTypeDashboard},
			},
		}
	}

	It("defers m-s- deletion while protection is active but still cleans other mirror classes", func() {
		mock := newMock()
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}
		r.cleanupOrphanMirrorContent(context.TODO(), crKey, orgID,
			map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{},
			true, // deleteOrphans (tenant reads complete)
			true, // protectShared (an author org was unreadable)
		)
		Expect(mock.deletedDash).To(ConsistOf("m-tenant-orphan"))
	})

	It("reaps orphaned m-s- copies normally when protection is off", func() {
		mock := newMock()
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}
		r.cleanupOrphanMirrorContent(context.TODO(), crKey, orgID,
			map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{},
			true, false,
		)
		Expect(mock.deletedDash).To(ConsistOf(deriveSharedMirrorUID("alice", "d1"), "m-tenant-orphan"))
	})
})

// reapGuardClient records org deletions and serves per-org dashboard content
// for the reap-candidate user-content guard.
type reapGuardClient struct {
	*commonMockClient
	contentByOrg map[int64][]*api.GrafanaSearchResult
	deletedOrgs  []int64
}

func (m *reapGuardClient) SearchInOrg(_ context.Context, orgID int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	return m.contentByOrg[orgID], nil
}

func (m *reapGuardClient) DeleteOrganization(_ context.Context, orgID int64) (*api.GrafanaDefaultResponse, error) {
	m.deletedOrgs = append(m.deletedOrgs, orgID)
	return &api.GrafanaDefaultResponse{}, nil
}

var _ = Describe("cleanupOrphanAggregatedOrgs — user-content guard", Label("unit"), Label("aggregator"), func() {
	newVars := func(orgID int64) *extv1alpha1.OperatorReconcileVars {
		return &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{{
			Name: AggregatedViewOrgName("ghost"), OrgID64: orgID, Status: extv1alpha1.TenantOrgStatusAggregated,
		}}}
	}

	It("skips reaping an org that contains user-authored dashboards", func() {
		mock := &reapGuardClient{
			commonMockClient: newCommonMockClient(),
			contentByOrg: map[int64][]*api.GrafanaSearchResult{
				9: {{UID: "users-own-dashboard", Type: api.GrafanaSearchTypeDashboard}},
			},
		}
		r := &AggregatedViewsReconciler{apiClient: mock} // zero grace → immediate candidate
		errs := r.cleanupOrphanAggregatedOrgs(context.TODO(), "ns/cr", newVars(9), nil, nil)
		Expect(errs).To(BeEmpty())
		Expect(mock.deletedOrgs).To(BeEmpty())
	})

	It("still reaps an org containing only mirror content", func() {
		mock := &reapGuardClient{
			commonMockClient: newCommonMockClient(),
			contentByOrg: map[int64][]*api.GrafanaSearchResult{
				9: {{UID: deriveMirrorUID("payments", "d"), Type: api.GrafanaSearchTypeDashboard}},
			},
		}
		r := &AggregatedViewsReconciler{apiClient: mock}
		errs := r.cleanupOrphanAggregatedOrgs(context.TODO(), "ns/cr", newVars(9), nil, nil)
		Expect(errs).To(BeEmpty())
		Expect(mock.deletedOrgs).To(ConsistOf(int64(9)))
	})
})

var _ = Describe("discoverAllShared — attribution guards", Label("unit"), Label("aggregator"), func() {
	var (
		r       *AggregatedViewsReconciler
		mock    *sharedDiscClient
		users   []*api.GrafanaUser
		byOrgID map[int64]*extv1alpha1.TenantOrg
	)
	aliceOrg := func() *extv1alpha1.TenantOrg {
		return &extv1alpha1.TenantOrg{
			Name: AggregatedViewOrgName("alice"), OrgID64: 40, Status: extv1alpha1.TenantOrgStatusAggregated,
		}
	}
	varsWith := func(orgs ...*extv1alpha1.TenantOrg) *extv1alpha1.OperatorReconcileVars {
		return &extv1alpha1.OperatorReconcileVars{Organisations: orgs}
	}

	BeforeEach(func() {
		mock = &sharedDiscClient{commonMockClient: newCommonMockClient()} // empty org: no hits
		r = &AggregatedViewsReconciler{apiClient: mock}
		users = []*api.GrafanaUser{{ID: 1, Login: "alice"}}
		byOrgID = map[int64]*extv1alpha1.TenantOrg{}
	})

	It("discovers a fully-present author", func() {
		out, complete := r.discoverAllShared(context.TODO(), varsWith(aliceOrg()), users, byOrgID, nil, nil)
		Expect(out).To(HaveKey("alice"))
		Expect(complete).To(BeTrue())
	})

	It("skips an ownerless org (owner absent from the user listing) without holding protection", func() {
		out, complete := r.discoverAllShared(context.TODO(), varsWith(aliceOrg()), nil, byOrgID, nil, nil)
		Expect(out).To(BeEmpty(), "an ownerless org must not be attributed")
		Expect(complete).To(BeTrue(),
			"no livelock by construction: the copies ride the m-s- orphan debounce in cleanup instead")
	})

	It("skips an org whose display name does not round-trip (rename with kept prefix)", func() {
		renamed := &extv1alpha1.TenantOrg{
			Name: AggregatedViewOrgNamePrefix + "alice ", OrgID64: 41, Status: extv1alpha1.TenantOrgStatusAggregated,
		}
		out, complete := r.discoverAllShared(context.TODO(), varsWith(renamed), users, byOrgID, nil, nil)
		Expect(out).To(BeEmpty(), "a non-canonical name must not mint copies under a parsed author")
		Expect(complete).To(BeTrue())
	})
})

var _ = Describe("runSharedDiscovery — per-CR protection latch", Label("unit"), Label("aggregator"), func() {
	newCR := func(name string) *extv1alpha1.Grafana {
		cr := &extv1alpha1.Grafana{
			Spec: extv1alpha1.GrafanaSpec{AggregatedViews: &extv1alpha1.AggregatedViewsSpec{
				Enabled: true, ShareUserDashboards: true,
			}},
		}
		cr.Name = name
		cr.Namespace = "ns"
		return cr
	}

	It("fires the protection event once per CR transition, uninfluenced by other CRs' cycles", func() {
		rec := record.NewFakeRecorder(10)
		now := time.Unix(1_000_000, 0)
		mock := &sharedDiscClient{commonMockClient: newCommonMockClient(), searchE: errors.New("boom")}
		r := &AggregatedViewsReconciler{
			apiClient:       mock,
			recorder:        rec,
			orgAbsenceGrace: 5 * time.Minute,
			nowFn:           func() time.Time { return now },
		}
		users := []*api.GrafanaUser{{ID: 1, Login: "alice"}}
		varsA := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{{
			Name: AggregatedViewOrgName("alice"), OrgID64: 40, Status: extv1alpha1.TenantOrgStatusAggregated,
		}}}
		varsB := &extv1alpha1.OperatorReconcileVars{} // CR B: nothing to discover → always complete

		By("CR A enters protection → one event")
		_, complete := r.runSharedDiscovery(context.TODO(), "ns/a", newCR("a"), varsA, users, nil, nil, nil)
		Expect(complete).To(BeFalse())
		Expect(rec.Events).To(HaveLen(1))
		<-rec.Events

		By("CR B reconciles clean in between — must not clobber A's latch")
		_, complete = r.runSharedDiscovery(context.TODO(), "ns/b", newCR("b"), varsB, users, nil, nil, nil)
		Expect(complete).To(BeTrue())
		Expect(rec.Events).To(BeEmpty())

		By("CR A still protecting → no re-fire")
		_, complete = r.runSharedDiscovery(context.TODO(), "ns/a", newCR("a"), varsA, users, nil, nil, nil)
		Expect(complete).To(BeFalse())
		Expect(rec.Events).To(BeEmpty(), "the latch must be per-CR: alternating cycles must not re-fire the event")
	})
})

// zeroTenantClient serves the memberships + org content needed to exercise the
// zero-tenant mirror purge in reconcileOneUser.
type zeroTenantClient struct {
	*mirrorCleanupClient
	memberships []*api.GrafanaUserOrgMembership
}

func (m *zeroTenantClient) GetUserOrgs(_ context.Context, _ int64) ([]*api.GrafanaUserOrgMembership, error) {
	return m.memberships, nil
}

var _ = Describe("reconcileOneUser — zero-tenant mirror purge", Label("unit"), Label("aggregator"), func() {
	const aggOrgID int64 = 50

	It("purges mirror content (incl. m-s- copies and mirror datasources) when the user has no tenants left", func() {
		staleShared := deriveSharedMirrorUID("alice", "d1")
		mock := &zeroTenantClient{
			mirrorCleanupClient: &mirrorCleanupClient{
				FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
				dashboards: []*api.GrafanaSearchResult{
					{UID: staleShared, Type: api.GrafanaSearchTypeDashboard},
					{UID: "m-tenant-mirror", Type: api.GrafanaSearchTypeDashboard},
					{UID: "users-own-dashboard", Type: api.GrafanaSearchTypeDashboard},
				},
				datasources: []*api.GrafanaDataSource{{UID: "m-payment0-ds"}},
			},
			memberships: []*api.GrafanaUserOrgMembership{
				{OrgID: aggOrgID, Name: AggregatedViewOrgName("bob"), Role: "Viewer"},
			},
		}
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}
		st := r.reconcileOneUser(context.TODO(), "ns/cr", &extv1alpha1.OperatorReconcileVars{},
			&api.GrafanaUser{ID: 2, Login: "bob"},
			map[int64]*extv1alpha1.TenantOrg{}, // no tenant orgs → zero tenants
			map[string]*tenantBundle{}, nil, extv1alpha1.AggregatedViewStatus{}, false,
			sharedReconcileInput{enabled: true, complete: true}, gitOpsViewInput{})

		Expect(st).To(BeNil(), "zero-tenant users still produce no status (org handled by the reap path)")
		Expect(mock.deletedDash).To(ConsistOf(staleShared, "m-tenant-mirror"),
			"stale copies and tenant mirrors must not outlive the user's access")
		Expect(mock.deletedDS).To(ConsistOf("m-payment0-ds"),
			"mirror datasources carry live tenant credentials and must be revoked")
	})

	It("defers m-s- deletion (but still revokes datasources) while shared protection is active", func() {
		staleShared := deriveSharedMirrorUID("alice", "d1")
		mock := &zeroTenantClient{
			mirrorCleanupClient: &mirrorCleanupClient{
				FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
				dashboards: []*api.GrafanaSearchResult{
					{UID: staleShared, Type: api.GrafanaSearchTypeDashboard},
				},
				datasources: []*api.GrafanaDataSource{{UID: "m-payment0-ds"}},
			},
			memberships: []*api.GrafanaUserOrgMembership{
				{OrgID: aggOrgID, Name: AggregatedViewOrgName("bob"), Role: "Viewer"},
			},
		}
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}
		_ = r.reconcileOneUser(context.TODO(), "ns/cr", &extv1alpha1.OperatorReconcileVars{},
			&api.GrafanaUser{ID: 2, Login: "bob"},
			map[int64]*extv1alpha1.TenantOrg{},
			map[string]*tenantBundle{}, nil, extv1alpha1.AggregatedViewStatus{}, false,
			sharedReconcileInput{enabled: true, complete: false}, gitOpsViewInput{}) // protection active

		Expect(mock.deletedDash).To(BeEmpty(), "m-s- deletion defers while author discovery is untrustworthy")
		Expect(mock.deletedDS).To(ConsistOf("m-payment0-ds"), "datasource revocation is not gated on shared protection")
	})

	It("skips the purge entirely when the user has no aggregate org", func() {
		mock := &zeroTenantClient{
			mirrorCleanupClient: &mirrorCleanupClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient()},
			memberships:         nil, // member of nothing
		}
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}
		st := r.reconcileOneUser(context.TODO(), "ns/cr", &extv1alpha1.OperatorReconcileVars{},
			&api.GrafanaUser{ID: 2, Login: "bob"},
			map[int64]*extv1alpha1.TenantOrg{}, map[string]*tenantBundle{}, nil,
			extv1alpha1.AggregatedViewStatus{}, false, sharedReconcileInput{}, gitOpsViewInput{})
		Expect(st).To(BeNil())
		Expect(mock.deletedDash).To(BeEmpty())
		Expect(mock.deletedDS).To(BeEmpty())
	})
})

// failingFolderDeleteClient injects per-UID folder-delete failures on top of
// the mirror cleanup mock.
type failingFolderDeleteClient struct {
	*mirrorCleanupClient
	failUIDs map[string]error
}

func (m *failingFolderDeleteClient) DeleteFolderInOrg(ctx context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	if err := m.failUIDs[uid]; err != nil {
		return nil, err
	}
	return m.mirrorCleanupClient.DeleteFolderInOrg(ctx, orgID, uid)
}

var _ = Describe("orphan mirror folder cleanup — subtree cascade guards", Label("unit"), Label("aggregator"), func() {
	const crKey = "ns/cr"
	const orgID int64 = 7

	// newTreeMock seeds folder search hits, org-wide dashboard hits (FolderUID =
	// direct parent), and the parentage used for tree resolution.
	newTreeMock := func(folders []*api.GrafanaFolder, dashboards []*api.GrafanaSearchResult) *mirrorCleanupClient {
		mock := &mirrorCleanupClient{
			FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			dashboards:            dashboards,
		}
		for _, f := range folders {
			mock.folders = append(mock.folders, &api.GrafanaSearchResult{UID: f.UID, Type: api.GrafanaSearchTypeFolder})
		}
		mock.FoldersByOrg[orgID] = folders
		return mock
	}
	run := func(mock api.Client) {
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}
		r.cleanupOrphanMirrorContent(context.TODO(), crKey, orgID,
			map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}, true, false)
	}

	It("keeps an orphan folder whose DIRECT child dashboard is user content", func() {
		mock := newTreeMock(
			[]*api.GrafanaFolder{{UID: "m-f-orphan"}},
			[]*api.GrafanaSearchResult{{UID: "users-own", FolderUID: "m-f-orphan", Type: api.GrafanaSearchTypeDashboard}})
		run(mock)
		Expect(mock.deletedFolder).To(BeEmpty())
	})

	It("deletes an orphan folder whose subtree holds only mirror content", func() {
		mock := newTreeMock(
			[]*api.GrafanaFolder{{UID: "m-f-orphan"}},
			[]*api.GrafanaSearchResult{{UID: deriveMirrorUID("payments", "d"), FolderUID: "m-f-orphan", Type: api.GrafanaSearchTypeDashboard}})
		run(mock)
		Expect(mock.deletedFolder).To(ConsistOf("m-f-orphan"))
	})

	It("keeps a USER FOLDER's ancestor: a non-mirror folder nested in an orphan protects it", func() {
		mock := newTreeMock(
			[]*api.GrafanaFolder{
				{UID: "m-f-orphan"},
				{UID: "users-folder", ParentUID: "m-f-orphan"},
			},
			nil) // the user's dashboards may be anywhere below; the folder alone protects
		run(mock)
		Expect(mock.deletedFolder).To(BeEmpty(),
			"deleting the mirror parent would cascade through the user's own folder")
	})

	It("keeps an orphan m-sf- that parents a kept m-sf- child (protection is transitive)", func() {
		mock := newTreeMock(
			[]*api.GrafanaFolder{
				{UID: "m-f-top"},
				{UID: "m-sf-a", ParentUID: "m-f-top"},
				{UID: "m-sf-b", ParentUID: "m-sf-a"},
			},
			[]*api.GrafanaSearchResult{{UID: "users-own", FolderUID: "m-sf-b", Type: api.GrafanaSearchTypeDashboard}})
		run(mock)
		Expect(mock.deletedFolder).To(BeEmpty(),
			"user content at any depth must keep the entire ancestor chain")
	})

	It("never deletes a folder still holding m-s- copies; the folder follows one cycle after they are truly gone", func() {
		shared := deriveSharedMirrorUID("alice", "d1")
		folders := []*api.GrafanaFolder{{UID: deriveSharedFolderUID("alice")}}
		dash := []*api.GrafanaSearchResult{{UID: shared, FolderUID: deriveSharedFolderUID("alice"), Type: api.GrafanaSearchTypeDashboard}}

		By("cycle 1: the copy is orphaned and (grace elapsed) deleted, but the container is kept this pass")
		mock := newTreeMock(folders, dash)
		run(mock)
		Expect(mock.deletedDash).To(ConsistOf(shared), "the copy itself is reaped via the dashboard sweep")
		Expect(mock.deletedFolder).To(BeEmpty(),
			"the container cascade must never pre-empt the copies' own lifecycle")

		By("cycle 2: with the copies gone from the listing, the empty folder is reaped")
		next := newTreeMock(folders, nil)
		run(next)
		Expect(next.deletedFolder).To(ConsistOf(deriveSharedFolderUID("alice")))
	})

	It("does not wedge on flat-folder (root-level) layouts: a kept folder never blocks unrelated orphans", func() {
		mock := newTreeMock(
			[]*api.GrafanaFolder{
				{UID: "m-f-keep"}, // root-level, holds user content
				{UID: "m-f-del"},  // root-level, empty
			},
			[]*api.GrafanaSearchResult{{UID: "users-own", FolderUID: "m-f-keep", Type: api.GrafanaSearchTypeDashboard}})
		run(mock)
		Expect(mock.deletedFolder).To(ConsistOf("m-f-del"),
			"root-level parentage is legitimate, not a lookup failure — no blanket protection")
	})

	It("does not wedge on an undeletable child: the parent's own subtree verdict still applies", func() {
		base := newTreeMock(
			[]*api.GrafanaFolder{
				{UID: "m-f-top"},
				{UID: "m-sf-stuck", ParentUID: "m-f-top"},
			},
			nil) // nothing protected anywhere below
		mock := &failingFolderDeleteClient{
			mirrorCleanupClient: base,
			failUIDs:            map[string]error{"m-sf-stuck": errors.New("400: folder has alert rules")},
		}
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}
		r.cleanupOrphanMirrorContent(context.TODO(), crKey, orgID,
			map[string]struct{}{}, map[string]struct{}{}, map[string]struct{}{}, true, false)
		Expect(base.deletedFolder).To(ConsistOf("m-f-top"),
			"the parent is safe to delete (verdict covered the whole subtree); no permanent wedge")
	})

	It("skips all folder deletion when the tree cannot be resolved", func() {
		mock := newTreeMock([]*api.GrafanaFolder{{UID: "m-f-orphan"}}, nil)
		mock.SetError("GetFolderInOrg", errors.New("boom"))
		run(mock)
		Expect(mock.deletedFolder).To(BeEmpty(),
			"partial parentage must not drive cascading deletions")
	})
})

var _ = Describe("m-s- orphan-absence debounce", Label("unit"), Label("aggregator"), func() {
	const crKey = "ns/cr"
	const orgID int64 = 7
	shared := deriveSharedMirrorUID("alice", "d1")

	newMock := func() *mirrorCleanupClient {
		return &mirrorCleanupClient{
			FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
			dashboards: []*api.GrafanaSearchResult{
				{UID: shared, Type: api.GrafanaSearchTypeDashboard},
			},
		}
	}
	runCleanup := func(r *AggregatedViewsReconciler, mock *mirrorCleanupClient, expected map[string]struct{}) {
		r.apiClient = mock
		r.cleanupOrphanMirrorContent(context.TODO(), crKey, orgID,
			map[string]struct{}{}, expected, map[string]struct{}{}, true, false)
	}

	It("defers deletion within the grace, deletes after it, restart-safe (timers only ever delay)", func() {
		now := time.Unix(1_000_000, 0)
		r := &AggregatedViewsReconciler{
			dashHashCache:   map[string]string{},
			orgAbsenceGrace: 5 * time.Minute,
			nowFn:           func() time.Time { return now },
		}

		By("cycle 1: freshly orphaned → deferred (this is the restart case too: an empty map delays, never wipes)")
		mock := newMock()
		runCleanup(r, mock, map[string]struct{}{})
		Expect(mock.deletedDash).To(BeEmpty(), "a one-cycle blip must not wipe copies")

		By("cycle 2: still orphaned within the grace → still deferred")
		now = now.Add(30 * time.Second)
		mock = newMock()
		runCleanup(r, mock, map[string]struct{}{})
		Expect(mock.deletedDash).To(BeEmpty())

		By("cycle 3: continuously orphaned past the grace → deleted")
		now = now.Add(10 * time.Minute)
		mock = newMock()
		runCleanup(r, mock, map[string]struct{}{})
		Expect(mock.deletedDash).To(ConsistOf(shared))
		Expect(r.sharedOrphanSince).To(BeEmpty(), "timer pruned after deletion")
	})

	It("resets the timer when the copy re-enters the expected set (transient absence)", func() {
		now := time.Unix(1_000_000, 0)
		r := &AggregatedViewsReconciler{
			dashHashCache:   map[string]string{},
			orgAbsenceGrace: 5 * time.Minute,
			nowFn:           func() time.Time { return now },
		}

		By("orphaned once")
		runCleanup(r, newMock(), map[string]struct{}{})
		Expect(r.sharedOrphanSince).To(HaveLen(1))

		By("expected again (author blip resolved) → timer cleared")
		now = now.Add(time.Minute)
		runCleanup(r, newMock(), map[string]struct{}{shared: {}})
		Expect(r.sharedOrphanSince).To(BeEmpty())

		By("orphaned again much later → grace starts over")
		now = now.Add(time.Hour)
		mock := newMock()
		runCleanup(r, mock, map[string]struct{}{})
		Expect(mock.deletedDash).To(BeEmpty(), "a fresh absence gets a fresh grace")
	})
})

var _ = Describe("zero-tenant purge grace", Label("unit"), Label("aggregator"), func() {
	const aggOrgID int64 = 50

	newMock := func() *zeroTenantClient {
		return &zeroTenantClient{
			mirrorCleanupClient: &mirrorCleanupClient{
				FullMockGrafanaClient: utils.NewFullMockGrafanaClient(),
				datasources:           []*api.GrafanaDataSource{{UID: "m-payment0-ds"}},
			},
			memberships: []*api.GrafanaUserOrgMembership{
				{OrgID: aggOrgID, Name: AggregatedViewOrgName("bob"), Role: "Viewer"},
			},
		}
	}
	reconcileBob := func(r *AggregatedViewsReconciler, mock *zeroTenantClient) {
		r.apiClient = mock
		_ = r.reconcileOneUser(context.TODO(), "ns/cr", &extv1alpha1.OperatorReconcileVars{},
			&api.GrafanaUser{ID: 2, Login: "bob"},
			map[int64]*extv1alpha1.TenantOrg{}, map[string]*tenantBundle{}, nil,
			extv1alpha1.AggregatedViewStatus{}, false, sharedReconcileInput{}, gitOpsViewInput{})
	}

	It("defers the purge while the zero-tenant state is within the grace, purges after it persists", func() {
		now := time.Unix(1_000_000, 0)
		r := &AggregatedViewsReconciler{
			dashHashCache:   map[string]string{},
			orgAbsenceGrace: 5 * time.Minute,
			nowFn:           func() time.Time { return now },
		}

		By("cycle 1: tenant org missing from the listing (blip) → no wipe")
		mock := newMock()
		reconcileBob(r, mock)
		Expect(mock.deletedDS).To(BeEmpty(),
			"a sole-tenant user's view must not be wiped and rebuilt on a listing blip")

		By("cycle 2: state persists past the grace → credentials revoked")
		now = now.Add(10 * time.Minute)
		mock = newMock()
		reconcileBob(r, mock)
		Expect(mock.deletedDS).To(ConsistOf("m-payment0-ds"))
	})
})

// reapPurgeClient extends the reap-guard mock with datasource content and
// deletion recording, to assert credential revocation inside kept orgs.
type reapPurgeClient struct {
	*reapGuardClient
	datasources []*api.GrafanaDataSource
	deletedDS   []string
	deletedDash []string
}

func (m *reapPurgeClient) GetAllDatasourcesInOrg(_ context.Context, _ int64) ([]*api.GrafanaDataSource, error) {
	return m.datasources, nil
}

func (m *reapPurgeClient) DeleteDatasourceInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deletedDS = append(m.deletedDS, uid)
	return &api.GrafanaDefaultResponse{}, nil
}

func (m *reapPurgeClient) DeleteDashboardInOrg(_ context.Context, _ int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.deletedDash = append(m.deletedDash, uid)
	return &api.GrafanaDefaultResponse{}, nil
}

var _ = Describe("cleanupOrphanAggregatedOrgs — kept orgs are purged of mirror content", Label("unit"), Label("aggregator"), func() {
	It("revokes mirror datasources and mirrors inside an org kept for its user content", func() {
		mock := &reapPurgeClient{
			reapGuardClient: &reapGuardClient{
				commonMockClient: newCommonMockClient(),
				contentByOrg: map[int64][]*api.GrafanaSearchResult{
					9: {
						{UID: "users-own-dashboard", Type: api.GrafanaSearchTypeDashboard},
						{UID: "m-tenant-mirror", Type: api.GrafanaSearchTypeDashboard},
					},
				},
			},
			datasources: []*api.GrafanaDataSource{{UID: "m-payment0-ds"}},
		}
		r := &AggregatedViewsReconciler{apiClient: mock, dashHashCache: map[string]string{}}
		vars := &extv1alpha1.OperatorReconcileVars{Organisations: []*extv1alpha1.TenantOrg{{
			Name: AggregatedViewOrgName("ghost"), OrgID64: 9, Status: extv1alpha1.TenantOrgStatusAggregated,
		}}}

		errs := r.cleanupOrphanAggregatedOrgs(context.TODO(), "ns/cr", vars, nil, nil)
		Expect(errs).To(BeEmpty())
		Expect(mock.deletedOrgs).To(BeEmpty(), "the org itself is kept (user content)")
		Expect(mock.deletedDS).To(ConsistOf("m-payment0-ds"),
			"stranded orgs must not retain live tenant credentials")
		Expect(mock.deletedDash).To(ConsistOf("m-tenant-mirror"),
			"mirror dashboards are removed; the user's own dashboard is untouched")
	})
})

var _ = Describe("taxonomy exemption for datasource-type variables with stray refs", Label("unit"), Label("aggregator"), func() {
	It("does not withhold a dashboard whose datasource-type variable carries a stray datasource key", func() {
		root, err := ajson.Unmarshal([]byte(
			`{"templating":{"list":[{"type":"datasource","name":"ds","datasource":{"type":"prometheus","uid":"stray-unknown"}}]},"panels":[]}`))
		Expect(err).NotTo(HaveOccurred())
		s, err := scanSharedDashboardRefs(root, map[string]string{}, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(s.reasons).To(BeEmpty(),
			"datasource-type variables are policy-exempt; a stray key on one must not fail the dashboard closed")
	})

	It("still classifies refs on query-type variables", func() {
		root, err := ajson.Unmarshal([]byte(
			`{"templating":{"list":[{"type":"query","datasource":{"type":"prometheus","uid":"unknown-ds"}}]},"panels":[]}`))
		Expect(err).NotTo(HaveOccurred())
		s, err := scanSharedDashboardRefs(root, map[string]string{}, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(s.reasons).To(HaveLen(1))
	})
})

var _ = Describe("incompleteSharedError", Label("unit"), Label("aggregator"), func() {
	It("surfaces the concrete discovery errors, deterministically ordered by author", func() {
		msg := incompleteSharedError(map[string]*sharedBundle{
			"zoe":   {complete: false, buildErrs: []error{errors.New("fetch zoe-dash: 500")}},
			"alice": {complete: false, buildErrs: []error{errors.New("search: timeout")}},
			"bob":   {complete: true},
		})
		Expect(msg).To(ContainSubstring("search: timeout"))
		Expect(msg).To(ContainSubstring("fetch zoe-dash: 500"))
		Expect(msg).To(ContainSubstring("cleanup deferred"))
	})

	It("falls back to the generic message when incomplete bundles carry no errors", func() {
		Expect(incompleteSharedError(nil)).To(ContainSubstring("discovery incomplete"))
	})
})
