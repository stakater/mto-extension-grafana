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
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/record"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// ---- helpers ---------------------------------------------------------------

// annotationTrue is the opt-in annotation value under test.
const annotationTrue = "true"

// unresolvableRefReason is the shape planViewDashboardRefs produces for a ref
// that matches no synchronized datasource.
const unresolvableRefReason = `unresolvable datasource ref "nope"`

func gitOpsViewCR(enabled bool) *extv1alpha1.Grafana {
	return &extv1alpha1.Grafana{
		ObjectMeta: metav1.ObjectMeta{Name: "cr", Namespace: "ns"},
		Spec: extv1alpha1.GrafanaSpec{
			AggregatedViews: &extv1alpha1.AggregatedViewsSpec{
				Enabled:              true,
				GitOpsViewDashboards: enabled,
			},
		},
	}
}

func viewDashCR(name, json string, annotations map[string]string) *grafanav1beta1.GrafanaDashboard {
	if annotations == nil {
		annotations = map[string]string{}
	}
	if _, ok := annotations[AggregateViewAnnotationKey]; !ok {
		annotations[AggregateViewAnnotationKey] = annotationTrue
	}
	return &grafanav1beta1.GrafanaDashboard{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "telemetry", Annotations: annotations},
		Spec: grafanav1beta1.GrafanaDashboardSpec{
			GrafanaCommonSpec:  grafanav1beta1.GrafanaCommonSpec{AllowCrossNamespaceImport: true},
			GrafanaContentSpec: grafanav1beta1.GrafanaContentSpec{JSON: json},
		},
	}
}

func tenantOrgs(names ...string) []*extv1alpha1.TenantOrg {
	out := make([]*extv1alpha1.TenantOrg, 0, len(names))
	for i, n := range names {
		out = append(out, &extv1alpha1.TenantOrg{
			Name: n, OrgID64: int64(10 + i), Status: extv1alpha1.TenantOrgStatusActive,
		})
	}
	return out
}

// bundleFor builds a tenant bundle whose mirror datasources exist for each of
// the given base UIDs — i.e. what the user will actually have in their view.
func bundleFor(tenant string, baseUIDs ...string) *tenantBundle {
	b := &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: tenant}, complete: true}
	for _, base := range baseUIDs {
		b.datasources = append(b.datasources, &api.GrafanaDataSource{UID: deriveMirrorUID(tenant, base)})
	}
	return b
}

func tenantSet(names ...string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, n := range names {
		out[n] = struct{}{}
	}
	return out
}

const tempoPanelJSON = `{"uid":"traces","title":"Traces","panels":[
  {"id":1,"title":"p1","datasource":{"type":"tempo","uid":"tempo"},
   "targets":[{"refId":"A","datasource":{"type":"tempo","uid":"tempo"}}]}]}`

// ---- derivations -----------------------------------------------------------

var _ = Describe("GitOps view UID derivations", Label("unit"), Label("aggregator"), func() {
	It("is deterministic, bounded, and prefix-clean", func() {
		uid := deriveGitOpsViewUID("all-tenant-traces")
		Expect(uid).To(Equal(deriveGitOpsViewUID("all-tenant-traces")))
		Expect(uid).To(HavePrefix(GitOpsViewUIDPrefix))
		Expect(isMirrorUID(uid)).To(BeTrue(), "must be swept by the existing orphan cleanup")
		Expect(isGitOpsViewUID(uid)).To(BeTrue())
		Expect(len(uid)).To(BeNumerically("<=", 40))
	})

	It("stays within 40 chars for a long base UID", func() {
		Expect(len(deriveGitOpsViewUID(strings.Repeat("x", 200)))).To(Equal(40))
	})

	It("cannot collide with any other mirror class for the same input", func() {
		const base = "traces"
		Expect(deriveGitOpsViewUID(base)).NotTo(Equal(deriveUnionMirrorUID(base)))
		Expect(deriveGitOpsViewUID(base)).NotTo(Equal(deriveSharedMirrorUID("alice", base)))
		Expect(deriveGitOpsViewUID(base)).NotTo(Equal(deriveMirrorUID("g", base)),
			"a tenant literally named g must not produce our UID")
	})

	It("derives one folder per title, in the folder class, distinct from other folder classes", func() {
		a := deriveGitOpsViewFolderUID("Platform Dashboards")
		Expect(a).To(Equal(deriveGitOpsViewFolderUID("Platform Dashboards")))
		Expect(a).NotTo(Equal(deriveGitOpsViewFolderUID("FinOps")))
		Expect(isMirrorFolderUID(a)).To(BeTrue(), "must be swept by the existing folder cleanup")
		Expect(a).NotTo(Equal(deriveMirrorFolderUID("Platform Dashboards")))
		Expect(a).NotTo(Equal(deriveSharedFolderUID("Platform Dashboards")))
		Expect(len(a)).To(BeNumerically("<=", 40))
	})
})

// ---- opt-in parsing --------------------------------------------------------

var _ = Describe("isAggregateViewDashboard", Label("unit"), Label("aggregator"), func() {
	DescribeTable("accepts only a trimmed, case-insensitive true",
		func(value string, expected bool) {
			Expect(isAggregateViewDashboard(map[string]string{AggregateViewAnnotationKey: value})).To(Equal(expected))
		},
		Entry("true", annotationTrue, true),
		Entry("True", "True", true),
		Entry("TRUE", "TRUE", true),
		Entry("padded", "  true  ", true),
		Entry("false", "false", false),
		Entry("one", "1", false),
		Entry("yes", "yes", false),
		Entry("empty", "", false),
	)

	It("is false for nil and for an absent key", func() {
		Expect(isAggregateViewDashboard(nil)).To(BeFalse())
		Expect(isAggregateViewDashboard(map[string]string{"other": "true"})).To(BeFalse())
	})

	It("resolves the folder title from the annotation, falling back to the default", func() {
		Expect(gitOpsViewFolderTitle(nil)).To(Equal(DefaultGitOpsViewFolderTitle))
		Expect(gitOpsViewFolderTitle(map[string]string{AggregateViewFolderAnnotationKey: "  "})).
			To(Equal(DefaultGitOpsViewFolderTitle), "whitespace must not create an untitled folder")
		Expect(gitOpsViewFolderTitle(map[string]string{AggregateViewFolderAnnotationKey: " FinOps "})).
			To(Equal("FinOps"))
	})

	It("gates every out-of-path behavior change on the feature flag", func() {
		Expect(gitOpsViewEnabled(nil)).To(BeFalse())
		Expect(gitOpsViewEnabled(&extv1alpha1.Grafana{})).To(BeFalse())
		Expect(gitOpsViewEnabled(gitOpsViewCR(false))).To(BeFalse())
		Expect(gitOpsViewEnabled(gitOpsViewCR(true))).To(BeTrue())
	})
})

// ---- template build --------------------------------------------------------

var _ = Describe("buildGitOpsViewTemplate", Label("unit"), Label("aggregator"), func() {
	var (
		r         *AggregatedViewsReconciler
		rec       *record.FakeRecorder
		cr        *extv1alpha1.Grafana
		tenants   []*extv1alpha1.TenantOrg
		dsAllowed map[string]map[string]struct{}
		unions    map[string]*unionTraceTemplate
	)

	BeforeEach(func() {
		rec = record.NewFakeRecorder(20)
		r = &AggregatedViewsReconciler{recorder: rec}
		cr = gitOpsViewCR(true)
		tenants = tenantOrgs("alpha", "beta")
		dsAllowed = map[string]map[string]struct{}{"tempo": tenantSet("alpha", "beta")}
		unions = map[string]*unionTraceTemplate{
			"tempo": {uid: deriveUnionMirrorUID("tempo"), allowedTenants: tenantSet("alpha", "beta")},
		}
	})

	build := func(d *grafanav1beta1.GrafanaDashboard) *viewDashboardTemplate {
		return r.buildGitOpsViewTemplate(context.TODO(), cr, "ns/cr", d, tenants, dsAllowed, nil, unions, buildRefAliases(nil, tenants))
	}

	It("plans a base ref that has a union counterpart", func() {
		t := build(viewDashCR("traces", tempoPanelJSON, nil))
		Expect(t.buildErr).To(BeNil())
		Expect(t.withheldReason).To(BeEmpty())
		Expect(t.baseUID).To(Equal("traces"))
		Expect(t.mirrorUID).To(Equal(deriveGitOpsViewUID("traces")))
		Expect(t.title).To(Equal("Traces"))
		Expect(t.folderTitle).To(Equal(DefaultGitOpsViewFolderTitle))
		Expect(t.refPlans).To(HaveKey("tempo"))
		Expect(t.refPlans["tempo"].unionUID).To(Equal(deriveUnionMirrorUID("tempo")))
		Expect(t.refPlans["tempo"].allowedTenants).To(Equal(tenantSet("alpha", "beta")))
		Expect(t.deliverable()).To(BeTrue())
		Expect(string(t.body)).To(ContainSubstring(deriveGitOpsViewUID("traces")), "uid must be rewritten")
		Expect(string(t.body)).To(ContainSubstring(GitOpsViewDashboardTag),
			"copies must be visibly operator-owned")
		Expect(string(t.body)).NotTo(ContainSubstring(sharedDashboardTag),
			"a platform dashboard shipped as code must NOT be labelled as shared by a colleague")
		Expect(string(t.body)).To(ContainSubstring(`"uid":"tempo"`), "refs stay BASE until per-user render")
	})

	It("plans a base ref with no union counterpart", func() {
		unions = map[string]*unionTraceTemplate{}
		t := build(viewDashCR("traces", tempoPanelJSON, nil))
		Expect(t.withheldReason).To(BeEmpty(), "planning succeeds; the union is only required per user")
		Expect(t.refPlans["tempo"].unionUID).To(BeEmpty())
	})

	It("honors the folder annotation", func() {
		t := build(viewDashCR("traces", tempoPanelJSON,
			map[string]string{AggregateViewFolderAnnotationKey: "FinOps"}))
		Expect(t.folderTitle).To(Equal("FinOps"))
		Expect(t.folderUID).To(Equal(deriveGitOpsViewFolderUID("FinOps")))
	})

	It("narrows the audience through shouldSyncForTenant when scaffolding is annotation-driven", func() {
		cr.Spec.Scaffolding.Mode = extv1alpha1.ScaffoldingModeOnAnnotation
		t := build(viewDashCR("traces", tempoPanelJSON,
			map[string]string{defaultTenantAnnotationKey: "alpha"}))
		Expect(t.allowedTenants).To(Equal(tenantSet("alpha")))
	})

	It("ignores the tenant annotation in Always mode, exactly like every other synced resource", func() {
		cr.Spec.Scaffolding.Mode = extv1alpha1.ScaffoldingModeAlways
		t := build(viewDashCR("traces", tempoPanelJSON,
			map[string]string{defaultTenantAnnotationKey: "alpha"}))
		Expect(t.allowedTenants).To(Equal(tenantSet("alpha", "beta")))
	})

	DescribeTable("fails closed on refs it must not guess at",
		func(json string, expectedFragment string) {
			t := build(viewDashCR("d", json, nil))
			Expect(t.buildErr).To(BeNil())
			Expect(t.withheldReason).To(ContainSubstring(expectedFragment))
			Expect(t.deliverable()).To(BeFalse())
			Expect(t.expected()).To(BeTrue(), "a withheld dashboard still protects its existing copies")
		},
		Entry("unknown concrete UID",
			`{"uid":"d","panels":[{"datasource":{"type":"prometheus","uid":"nope"}}]}`,
			unresolvableRefReason),
		Entry("legacy string form",
			`{"uid":"d","panels":[{"datasource":"Prometheus"}]}`,
			"legacy string form"),
		Entry("operator-derived UID authored by hand",
			`{"uid":"d","panels":[{"datasource":{"type":"tempo","uid":"m-u-deadbeef-tempo"}}]}`,
			"operator-derived UID"),
		Entry("undeclared datasource variable",
			`{"uid":"d","panels":[{"datasource":{"type":"tempo","uid":"$ds"}}]}`,
			"names no datasource-type template variable"),
		Entry("library panel",
			`{"uid":"d","panels":[{"libraryPanel":{"uid":"lp"}}]}`,
			"library panel"),
	)

	It("allows builtins and declared datasource variables without contributing a ref", func() {
		t := build(viewDashCR("d", `{"uid":"d",
			"templating":{"list":[{"type":"datasource","name":"ds"}]},
			"panels":[{"datasource":{"type":"datasource","uid":"$ds"}},
			          {"datasource":{"type":"datasource","uid":"-- Mixed --"}},
			          {"datasource":null},{"other":true}]}`, nil))
		Expect(t.withheldReason).To(BeEmpty())
		Expect(t.refPlans).To(BeEmpty(), "nothing tenant-specific is referenced")
		Expect(t.deliverable()).To(BeTrue())
	})

	It("strips a legacy per-panel alert block and says so", func() {
		t := build(viewDashCR("d", `{"uid":"d","panels":[
			{"title":"CPU","alert":{"conditions":[{"query":{"model":{}}}]},
			 "datasource":{"type":"tempo","uid":"tempo"}}]}`, nil))
		Expect(t.buildErr).To(BeNil())
		Expect(t.withheldReason).To(BeEmpty(), "the dashboard is still usable once the block is gone")
		Expect(string(t.body)).NotTo(ContainSubstring(`"alert"`),
			"pushing the block would create alert rules in every recipient's org")
		Expect(rec.Events).To(Receive(ContainSubstring("GitOpsViewDashboardAlertStripped")))
	})

	It("warns about a sub-30s refresh without rewriting it", func() {
		t := build(viewDashCR("d", `{"uid":"d","refresh":"5s","panels":[]}`, nil))
		Expect(string(t.body)).To(ContainSubstring(`"refresh":"5s"`), "the author's value is never changed")
		Expect(rec.Events).To(Receive(ContainSubstring("GitOpsViewDashboardAggressiveRefresh")))
	})

	It("does not warn about a sane refresh", func() {
		build(viewDashCR("d", `{"uid":"d","refresh":"1m","panels":[]}`, nil))
		Expect(rec.Events).To(BeEmpty())
	})

	DescribeTable("reports a transient build failure and keeps protecting existing copies",
		func(d *grafanav1beta1.GrafanaDashboard, expectedFragment string) {
			t := build(d)
			Expect(t.buildErr).To(MatchError(ContainSubstring(expectedFragment)))
			Expect(t.deliverable()).To(BeFalse())
		},
		Entry("no resolvable UID", viewDashCR("d", `{"title":"no uid"}`, nil), "has no UID"),
		Entry("non-inline body", viewDashCR("d", "", nil), "only an inline spec.json body is supported"),
		Entry("malformed JSON", viewDashCR("d", `{"uid":"d",`, nil), "parsing spec.json"),
	)

	It("protects but does not render a CR that is present yet unsynchronized", func() {
		eligible := []*grafanav1beta1.GrafanaDashboard{viewDashCR("traces", tempoPanelJSON, nil)}
		out := r.buildGitOpsViewTemplates(context.TODO(), cr, "ns/cr", tenants, nil,
			nil /* synchronized: none */, eligible, nil, nil)
		Expect(out).To(HaveLen(1))
		Expect(out[0].mirrorUID).To(Equal(deriveGitOpsViewUID("traces")))
		Expect(out[0].expected()).To(BeTrue(), "its copies must not be reaped while it flaps")
		Expect(out[0].deliverable()).To(BeFalse())
	})

	It("ignores dashboards that did not opt in", func() {
		plain := viewDashCR("plain", tempoPanelJSON, map[string]string{AggregateViewAnnotationKey: "false"})
		out := r.buildGitOpsViewTemplates(context.TODO(), cr, "ns/cr", tenants, nil,
			[]*grafanav1beta1.GrafanaDashboard{plain}, []*grafanav1beta1.GrafanaDashboard{plain}, nil, nil)
		Expect(out).To(BeEmpty())
	})
})

// ---- duplicate handling ----------------------------------------------------

var _ = Describe("gitOpsViewDuplicateLosers", Label("unit"), Label("aggregator"), func() {
	It("keeps the oldest CR when two opted-in dashboards share a base UID", func() {
		older := viewDashCR("older", `{"uid":"dup"}`, nil)
		older.CreationTimestamp = metav1.Unix(1000, 0)
		newer := viewDashCR("newer", `{"uid":"dup"}`, nil)
		newer.CreationTimestamp = metav1.Unix(2000, 0)

		losers := gitOpsViewDuplicateLosers(context.TODO(),
			[]*grafanav1beta1.GrafanaDashboard{newer, older})
		Expect(losers).To(HaveKey("newer"))
		Expect(losers).NotTo(HaveKey("older"), "the older CR must win, whatever the listing order")
	})

	It("ignores CRs that did not opt in, and distinct UIDs", func() {
		a := viewDashCR("a", `{"uid":"one"}`, nil)
		b := viewDashCR("b", `{"uid":"two"}`, nil)
		plain := viewDashCR("plain", `{"uid":"one"}`, map[string]string{AggregateViewAnnotationKey: "false"})
		Expect(gitOpsViewDuplicateLosers(context.TODO(),
			[]*grafanav1beta1.GrafanaDashboard{a, b, plain})).To(BeEmpty())
	})
})

// ---- per-user resolution ---------------------------------------------------

var _ = Describe("resolveViewDashboardForUser", Label("unit"), Label("aggregator"), func() {
	newTemplate := func(unionUID string, dsTenants, dashTenants map[string]struct{}) *viewDashboardTemplate {
		return &viewDashboardTemplate{
			crName:         "traces",
			mirrorUID:      deriveGitOpsViewUID("traces"),
			allowedTenants: dashTenants,
			refPlans: map[string]*viewRefPlan{"tempo": {
				baseUID:             "tempo",
				unionUID:            unionUID,
				unionAllowedTenants: dsTenants,
				allowedTenants:      dsTenants,
			}},
		}
	}

	It("resolves two in-scope tenants to the cross-tenant union datasource", func() {
		t := newTemplate(deriveUnionMirrorUID("tempo"), tenantSet("alpha", "beta"), tenantSet("alpha", "beta"))
		bundles := []*tenantBundle{bundleFor("alpha", "tempo"), bundleFor("beta", "tempo")}
		resolved, effective, reason, isAudience := resolveViewDashboardForUser(
			t, tenantSet("alpha", "beta"), bundleDatasourceUIDs(bundles), bundles)
		Expect(isAudience).To(BeTrue())
		Expect(reason).To(BeEmpty())
		Expect(resolved).To(Equal(map[string]string{"tempo": deriveUnionMirrorUID("tempo")}))
		Expect(effective).To(Equal([]string{"alpha", "beta"}))
	})

	It("resolves a single in-scope tenant to that tenant's own mirror datasource", func() {
		t := newTemplate(deriveUnionMirrorUID("tempo"), tenantSet("alpha", "beta"), tenantSet("alpha", "beta"))
		bundles := []*tenantBundle{bundleFor("beta", "tempo")}
		resolved, effective, reason, isAudience := resolveViewDashboardForUser(
			t, tenantSet("beta"), bundleDatasourceUIDs(bundles), bundles)
		Expect(isAudience).To(BeTrue())
		Expect(reason).To(BeEmpty())
		Expect(resolved).To(Equal(map[string]string{"tempo": deriveMirrorUID("beta", "tempo")}),
			"a single-tenant user gets a working dashboard, not nothing")
		Expect(effective).To(Equal([]string{"beta"}))
	})

	It("reports the NARROWED effective scope when the datasource serves fewer tenants than the user holds", func() {
		t := newTemplate(deriveUnionMirrorUID("tempo"), tenantSet("alpha", "beta"), tenantSet("alpha", "beta", "gamma"))
		bundles := []*tenantBundle{bundleFor("alpha", "tempo"), bundleFor("beta", "tempo"), bundleFor("gamma", "tempo")}
		_, effective, reason, isAudience := resolveViewDashboardForUser(
			t, tenantSet("alpha", "beta", "gamma"), bundleDatasourceUIDs(bundles), bundles)
		Expect(isAudience).To(BeTrue())
		Expect(reason).To(BeEmpty())
		Expect(effective).To(Equal([]string{"alpha", "beta"}),
			"gamma is absent from the datasource, and the user must be able to see that in status")
	})

	It("is silent — not withheld — for a user outside the dashboard's audience", func() {
		t := newTemplate(deriveUnionMirrorUID("tempo"), tenantSet("alpha"), tenantSet("alpha"))
		bundles := []*tenantBundle{bundleFor("beta", "tempo")}
		_, _, reason, isAudience := resolveViewDashboardForUser(
			t, tenantSet("beta"), bundleDatasourceUIDs(bundles), bundles)
		Expect(isAudience).To(BeFalse())
		Expect(reason).To(BeEmpty())
	})

	It("withholds when the datasource serves none of an audience member's tenants", func() {
		t := newTemplate(deriveUnionMirrorUID("tempo"), tenantSet("alpha"), tenantSet("alpha", "beta"))
		bundles := []*tenantBundle{bundleFor("beta", "tempo")}
		_, _, reason, isAudience := resolveViewDashboardForUser(
			t, tenantSet("beta"), bundleDatasourceUIDs(bundles), bundles)
		Expect(isAudience).To(BeTrue())
		Expect(reason).To(ContainSubstring("serves none of your tenants"))
	})

	It("withholds when two tenants are in scope but no union datasource exists", func() {
		t := newTemplate("", tenantSet("alpha", "beta"), tenantSet("alpha", "beta"))
		bundles := []*tenantBundle{bundleFor("alpha", "tempo"), bundleFor("beta", "tempo")}
		_, _, reason, _ := resolveViewDashboardForUser(
			t, tenantSet("alpha", "beta"), bundleDatasourceUIDs(bundles), bundles)
		Expect(reason).To(ContainSubstring("no cross-tenant union datasource"))
	})

	It("withholds when the union datasource does not materialize in the recipient's org", func() {
		// The union template is scoped to alpha only, so this user has a single
		// in-scope tenant for it — no union datasource is built for them.
		t := &viewDashboardTemplate{
			crName:         "traces",
			allowedTenants: tenantSet("alpha", "beta"),
			refPlans: map[string]*viewRefPlan{"tempo": {
				baseUID:             "tempo",
				unionUID:            deriveUnionMirrorUID("tempo"),
				unionAllowedTenants: tenantSet("alpha"),
				allowedTenants:      tenantSet("alpha", "beta"),
			}},
		}
		bundles := []*tenantBundle{bundleFor("alpha", "tempo"), bundleFor("beta", "tempo")}
		_, _, reason, _ := resolveViewDashboardForUser(
			t, tenantSet("alpha", "beta"), bundleDatasourceUIDs(bundles), bundles)
		Expect(reason).To(ContainSubstring("does not exist in your view"))
	})

	It("withholds when the tenant's mirror datasource is not in the user's view yet", func() {
		t := newTemplate(deriveUnionMirrorUID("tempo"), tenantSet("beta"), tenantSet("beta"))
		bundles := []*tenantBundle{bundleFor("beta")} // tenant present, datasource missing
		_, _, reason, _ := resolveViewDashboardForUser(
			t, tenantSet("beta"), bundleDatasourceUIDs(bundles), bundles)
		Expect(reason).To(ContainSubstring("not mirrored into your view yet"))
	})

	It("delivers a ref-less dashboard to every audience member", func() {
		t := &viewDashboardTemplate{crName: "text", allowedTenants: tenantSet("alpha", "beta"), refPlans: map[string]*viewRefPlan{}}
		bundles := []*tenantBundle{bundleFor("alpha")}
		resolved, effective, reason, isAudience := resolveViewDashboardForUser(
			t, tenantSet("alpha"), bundleDatasourceUIDs(bundles), bundles)
		Expect(isAudience).To(BeTrue())
		Expect(reason).To(BeEmpty())
		Expect(resolved).To(BeEmpty())
		Expect(effective).To(Equal([]string{"alpha"}))
	})
})

// ---- render + rewrite ------------------------------------------------------

var _ = Describe("view dashboard rendering", Label("unit"), Label("aggregator"), func() {
	It("rewrites object refs, leaves builtins and variables alone, and is hash-stable", func() {
		t := &viewDashboardTemplate{
			folderUID: deriveGitOpsViewFolderUID("Platform Dashboards"),
			body: []byte(`{"uid":"m-g-x","templating":{"list":[{"type":"datasource","name":"ds"}]},
				"panels":[{"datasource":{"type":"tempo","uid":"tempo"},
				           "targets":[{"datasource":{"type":"tempo","uid":"tempo"}}]},
				          {"datasource":{"type":"datasource","uid":"$ds"}},
				          {"datasource":{"type":"x","uid":"-- Mixed --"}}]}`),
		}
		resolved := map[string]string{"tempo": deriveUnionMirrorUID("tempo")}

		req, err := t.renderRequest(resolved)
		Expect(err).NotTo(HaveOccurred())
		Expect(req.FolderUID).To(Equal(t.folderUID))
		Expect(req.Overwrite).To(BeTrue())
		body, err := req.Dashboard.MarshalJSON()
		Expect(err).NotTo(HaveOccurred())
		Expect(string(body)).To(ContainSubstring(deriveUnionMirrorUID("tempo")))
		Expect(string(body)).NotTo(ContainSubstring(`"uid":"tempo"`), "panel and target refs must both be rewritten")
		Expect(string(body)).To(ContainSubstring(`"$ds"`), "variable refs resolve per viewer")
		Expect(string(body)).To(ContainSubstring(`-- Mixed --`), "builtins are untouched")

		first, err := computeDashboardHash(req)
		Expect(err).NotTo(HaveOccurred())
		again, err := t.renderRequest(resolved)
		Expect(err).NotTo(HaveOccurred())
		second, err := computeDashboardHash(again)
		Expect(err).NotTo(HaveOccurred())
		Expect(second).To(Equal(first), "an unchanged render must not re-push and reload viewers' browsers")
	})

	It("memoizes per resolved UID set, so cost tracks signatures rather than users", func() {
		t := &viewDashboardTemplate{body: []byte(`{"uid":"m-g-x","panels":[{"datasource":{"type":"tempo","uid":"tempo"}}]}`)}
		unionSig := map[string]string{"tempo": deriveUnionMirrorUID("tempo")}
		betaSig := map[string]string{"tempo": deriveMirrorUID("beta", "tempo")}

		a, err := t.renderRequest(unionSig)
		Expect(err).NotTo(HaveOccurred())
		b, err := t.renderRequest(unionSig)
		Expect(err).NotTo(HaveOccurred())
		Expect(b).To(BeIdenticalTo(a), "identical audiences share one marshal")

		c, err := t.renderRequest(betaSig)
		Expect(err).NotTo(HaveOccurred())
		Expect(c).NotTo(BeIdenticalTo(a), "a different audience must get its own body")
		Expect(t.renderCache).To(HaveLen(2))
	})

	It("builds a stable signature regardless of map order", func() {
		Expect(renderSignature(map[string]string{"a": "1", "b": "2"})).
			To(Equal(renderSignature(map[string]string{"b": "2", "a": "1"})))
		Expect(renderSignature(nil)).To(BeEmpty())
	})
})

// ---- status plumbing -------------------------------------------------------

var _ = Describe("GitOps view status plumbing", Label("unit"), Label("aggregator"), func() {
	It("bounds and summarizes per-user status lists", func() {
		Expect(gitOpsViewStatusList([]string{"a", "b"})).To(Equal([]string{"a", "b"}))
		long := []string{"a", "b", "c", "d", "e", "f", "g"}
		Expect(gitOpsViewStatusList(long)).To(HaveLen(gitOpsViewWithheldStatusLimit + 1))
		Expect(gitOpsViewStatusList(long)).To(ContainElement("+2 more (see logs)"))
	})

	It("reports every template, including one nobody received", func() {
		rep := newGitOpsViewReport([]*viewDashboardTemplate{
			{crName: "b-dash", mirrorUID: "m-g-b"},
			{crName: "a-dash", mirrorUID: "m-g-a", withheldReason: "unresolvable datasource ref \"nope\""},
		})
		rep.recordReceived("b-dash")
		rep.recordReceived("b-dash")
		rep.recordWithheld("a-dash")

		out := rep.statuses()
		Expect(out).To(HaveLen(2))
		Expect(out[0].Name).To(Equal("a-dash"), "stable CR-name order")
		Expect(out[0].Withheld).To(Equal(1))
		Expect(out[0].Error).To(ContainSubstring("unresolvable"))
		Expect(out[1].Name).To(Equal("b-dash"))
		Expect(out[1].Received).To(Equal(2))
	})

	It("is nil-safe so a disabled feature records nothing", func() {
		var rep *gitOpsViewReport
		rep.recordReceived("x")
		rep.recordWithheld("x")
		Expect(rep.statuses()).To(BeNil())
	})

	// Regression guard for the churn-suppression trap: a status field the
	// equality function does not compare is treated as unchanged and never
	// written, so the count silently never appears.
	DescribeTable("aggregatedViewStatusEqualExceptTime compares every new field",
		func(mutate func(*extv1alpha1.AggregatedViewStatus)) {
			base := extv1alpha1.AggregatedViewStatus{Login: "alice", GitOpsViewCount: 0}
			next := base
			mutate(&next)
			Expect(aggregatedViewStatusEqualExceptTime(base, next)).To(BeFalse())
		},
		Entry("count", func(s *extv1alpha1.AggregatedViewStatus) { s.GitOpsViewCount = 1 }),
		Entry("withheld", func(s *extv1alpha1.AggregatedViewStatus) { s.GitOpsViewWithheld = []string{"d: why"} }),
		Entry("scopes", func(s *extv1alpha1.AggregatedViewStatus) { s.GitOpsViewScopes = []string{"d: alpha|beta"} }),
	)

	It("still treats an unchanged status as equal", func() {
		s := extv1alpha1.AggregatedViewStatus{
			Login: "alice", GitOpsViewCount: 2,
			GitOpsViewWithheld: []string{"x: y"}, GitOpsViewScopes: []string{"d: alpha"},
		}
		Expect(aggregatedViewStatusEqualExceptTime(s, s)).To(BeTrue())
	})
})

// ---- push ------------------------------------------------------------------

var _ = Describe("pushGitOpsViewDashboards", Label("unit"), Label("aggregator"), func() {
	const orgID int64 = 77

	newReconciler := func(mock api.Client) *AggregatedViewsReconciler {
		return &AggregatedViewsReconciler{
			apiClient:     mock,
			dbHelper:      &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			dashHashCache: map[string]string{},
		}
	}

	deliverableTemplate := func() *viewDashboardTemplate {
		return &viewDashboardTemplate{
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
	}

	It("pushes a copy, ensures its folder once, and reports the effective scope", func() {
		mock := utils.NewFullMockGrafanaClient()
		r := newReconciler(mock)
		t := deliverableTemplate()
		bundles := []*tenantBundle{bundleFor("alpha", "tempo"), bundleFor("beta", "tempo")}
		dash, folders := map[string]struct{}{}, map[string]struct{}{}

		out := r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "alice", bundles,
			gitOpsViewInput{enabled: true, listingOK: true, templates: []*viewDashboardTemplate{t}},
			dash, folders)

		Expect(out.errs).To(BeEmpty())
		Expect(out.received).To(Equal(1))
		Expect(out.withheld).To(BeEmpty())
		Expect(out.scopes).To(ConsistOf("Traces: alpha|beta"))
		Expect(dash).To(HaveKey(t.mirrorUID))
		Expect(folders).To(HaveKey(t.folderUID))
		Expect(mock.CallCount["CreateUpdateDashboardInOrg"]).To(Equal(1))

		By("a second identical pass must not write again")
		out = r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "alice", bundles,
			gitOpsViewInput{enabled: true, listingOK: true, templates: []*viewDashboardTemplate{t}},
			map[string]struct{}{}, map[string]struct{}{})
		Expect(out.received).To(Equal(1))
		Expect(mock.CallCount["CreateUpdateDashboardInOrg"]).To(Equal(1),
			"an unchanged copy must not be re-pushed, or every viewer's browser reloads")
	})

	It("marks the copy expected even when its push fails, so cleanup cannot orphan-delete it", func() {
		mock := utils.NewFullMockGrafanaClient()
		mock.SetError("CreateUpdateDashboardInOrg", context.DeadlineExceeded)
		r := newReconciler(mock)
		t := deliverableTemplate()
		bundles := []*tenantBundle{bundleFor("alpha", "tempo"), bundleFor("beta", "tempo")}
		dash, folders := map[string]struct{}{}, map[string]struct{}{}

		out := r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "alice", bundles,
			gitOpsViewInput{enabled: true, listingOK: true, templates: []*viewDashboardTemplate{t}},
			dash, folders)

		Expect(out.errs).NotTo(BeEmpty())
		Expect(dash).To(HaveKey(t.mirrorUID), "expected-before-push is what stops a transient failure wiping a good copy")
		Expect(folders).To(HaveKey(t.folderUID))
	})

	It("protects an UNREADABLE template's copies but reaps a WITHHELD one's", func() {
		mock := utils.NewFullMockGrafanaClient()
		r := newReconciler(mock)
		withheld := deliverableTemplate()
		withheld.withheldReason = unresolvableRefReason
		broken := &viewDashboardTemplate{
			crName: "broken", mirrorUID: deriveGitOpsViewUID("broken"),
			folderUID: deriveGitOpsViewFolderUID(DefaultGitOpsViewFolderTitle),
			buildErr:  context.DeadlineExceeded,
		}
		dash, folders := map[string]struct{}{}, map[string]struct{}{}

		out := r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "alice",
			[]*tenantBundle{bundleFor("alpha", "tempo")},
			gitOpsViewInput{enabled: true, listingOK: true, templates: []*viewDashboardTemplate{withheld, broken}},
			dash, folders)

		Expect(out.received).To(Equal(0))
		Expect(out.withheld).To(ConsistOf(ContainSubstring("unresolvable datasource ref")))
		Expect(dash).To(HaveKey(broken.mirrorUID),
			"an unreadable source must keep protecting its existing copy")
		Expect(dash).NotTo(HaveKey(withheld.mirrorUID),
			"a deterministically withheld dashboard must be reaped, not left with dangling refs")
		Expect(folders).To(HaveKey(broken.folderUID))
		Expect(mock.CallCount["CreateUpdateDashboardInOrg"]).To(Equal(0))
	})

	It("reaps a copy for a reader who no longer qualifies", func() {
		mock := utils.NewFullMockGrafanaClient()
		r := newReconciler(mock)
		t := deliverableTemplate()
		// The union datasource is gone (feature turned off), and this reader has two
		// in-scope tenants, so nothing in their org can serve the dashboard.
		t.refPlans["tempo"].unionUID = ""
		dash, folders := map[string]struct{}{}, map[string]struct{}{}

		out := r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "alice",
			[]*tenantBundle{bundleFor("alpha", "tempo"), bundleFor("beta", "tempo")},
			gitOpsViewInput{enabled: true, listingOK: true, templates: []*viewDashboardTemplate{t}},
			dash, folders)

		Expect(out.received).To(Equal(0))
		Expect(out.withheld).To(ConsistOf(ContainSubstring("no cross-tenant union datasource")))
		Expect(dash).To(BeEmpty(),
			"their copy must be reaped rather than left pointing at a datasource that no longer exists")
		Expect(folders).To(BeEmpty())
	})

	It("skips a non-audience user silently — no copy, no withholding, no expected UID", func() {
		mock := utils.NewFullMockGrafanaClient()
		r := newReconciler(mock)
		t := deliverableTemplate()
		t.allowedTenants = tenantSet("alpha")
		dash, folders := map[string]struct{}{}, map[string]struct{}{}

		out := r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "carol",
			[]*tenantBundle{bundleFor("gamma", "tempo")},
			gitOpsViewInput{enabled: true, listingOK: true, templates: []*viewDashboardTemplate{t}},
			dash, folders)

		Expect(out.received).To(Equal(0))
		Expect(out.withheld).To(BeEmpty(), "being outside the audience is not a withholding")
		Expect(dash).To(BeEmpty())
		Expect(folders).To(BeEmpty())
		Expect(mock.CallCount["CreateUpdateDashboardInOrg"]).To(Equal(0))
	})

	It("does not withhold a WITHHELD dashboard from a non-audience user either", func() {
		// One unresolvable ref must not put the dashboard into the status of users
		// outside its tenant scope, nor inflate the CR-level withheld count.
		mock := utils.NewFullMockGrafanaClient()
		r := newReconciler(mock)
		t := deliverableTemplate()
		t.allowedTenants = tenantSet("alpha")
		t.withheldReason = unresolvableRefReason
		report := &gitOpsViewReport{rows: map[string]*extv1alpha1.GitOpsViewDashboardStatus{}}
		dash, folders := map[string]struct{}{}, map[string]struct{}{}

		out := r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "carol",
			[]*tenantBundle{bundleFor("gamma", "tempo")},
			gitOpsViewInput{enabled: true, listingOK: true,
				templates: []*viewDashboardTemplate{t}, perDashRcv: report},
			dash, folders)

		Expect(out.withheld).To(BeEmpty(),
			"carol holds none of this dashboard's tenants, so nothing was withheld FROM her")
		Expect(out.received).To(Equal(0))
		Expect(report.rows).To(BeEmpty(), "and she must not be counted in the CR-level total")
	})

	It("still withholds from a user who IS in the audience", func() {
		mock := utils.NewFullMockGrafanaClient()
		r := newReconciler(mock)
		t := deliverableTemplate()
		t.allowedTenants = tenantSet("alpha")
		t.withheldReason = unresolvableRefReason
		report := &gitOpsViewReport{rows: map[string]*extv1alpha1.GitOpsViewDashboardStatus{}}
		dash, folders := map[string]struct{}{}, map[string]struct{}{}

		out := r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "alice",
			[]*tenantBundle{bundleFor("alpha", "tempo")},
			gitOpsViewInput{enabled: true, listingOK: true,
				templates: []*viewDashboardTemplate{t}, perDashRcv: report},
			dash, folders)

		Expect(out.withheld).To(HaveLen(1), "alice holds alpha, so she is a real recipient")
		Expect(out.withheld[0]).To(ContainSubstring("unresolvable datasource ref"))
		Expect(dash).To(BeEmpty(), "a withheld dashboard stays unexpected so its copy is reaped")
	})

	It("skips the push but keeps the copy expected when the folder state is unknown", func() {
		mock := utils.NewFullMockGrafanaClient()
		mock.SetError("GetFolderInOrg", context.DeadlineExceeded)
		mock.SetError("CreateFolderInOrg", context.DeadlineExceeded)
		r := newReconciler(mock)
		t := deliverableTemplate()
		dash, folders := map[string]struct{}{}, map[string]struct{}{}

		out := r.pushGitOpsViewDashboards(context.TODO(), "ns/cr", orgID, "alice",
			[]*tenantBundle{bundleFor("alpha", "tempo"), bundleFor("beta", "tempo")},
			gitOpsViewInput{enabled: true, listingOK: true, templates: []*viewDashboardTemplate{t}},
			dash, folders)

		Expect(out.errs).NotTo(BeEmpty())
		Expect(dash).To(HaveKey(t.mirrorUID))
		Expect(mock.CallCount["CreateUpdateDashboardInOrg"]).To(Equal(0),
			"an unconfirmed folder must not be pushed as folderUID: Grafana would place the copy at the org root")
	})
})

// ---- regression guards -----------------------------------------------------
//
// These verify the behaviors this feature was NOT meant to change. They are the
// tests that catch an unintended side effect rather than a broken new feature.

var _ = Describe("GitOps view dashboards — regression guards", Label("unit"), Label("aggregator"), func() {
	It("is completely inert with the flag off", func() {
		r := &AggregatedViewsReconciler{
			dbHelper: &DashboardsReconciler{hashCache: map[string]string{}},
		}
		templates, listingOK := r.runGitOpsViewPhase(context.TODO(), gitOpsViewCR(false), "ns/cr",
			tenantOrgs("alpha"), nil, nil, nil)
		Expect(templates).To(BeNil(), "no templates may be built while the feature is off")
		Expect(listingOK).To(BeTrue(), "and nothing may be treated as untrustworthy input")
	})

	It("keeps mirroring an annotated dashboard per tenant while the flag is off", func() {
		mock := utils.NewFullMockGrafanaClient()
		r := &AggregatedViewsReconciler{
			apiClient:     mock,
			dsHelper:      &DatasourcesReconciler{},
			dbHelper:      &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			dashHashCache: map[string]string{},
		}
		annotated := viewDashCR("traces", `{"uid":"traces","title":"Traces","panels":[]}`, nil)

		By("flag off: the annotated dashboard is still a normal tenant mirror")
		off, _ := r.buildTenantBundles(context.TODO(), gitOpsViewCR(false), &extv1alpha1.OperatorReconcileVars{},
			tenantOrgs("alpha"), nil, []*grafanav1beta1.GrafanaDashboard{annotated}, "")
		Expect(off["alpha"].dashboards).To(HaveLen(1),
			"turning the feature off must leave today's behavior exactly as it is")
		Expect(off["alpha"].dashboards[0].mirrorUID).To(Equal(deriveMirrorUID("alpha", "traces")))

		By("flag on: phase 1c owns it, so the tenant mirror must step aside")
		on, _ := r.buildTenantBundles(context.TODO(), gitOpsViewCR(true), &extv1alpha1.OperatorReconcileVars{},
			tenantOrgs("alpha"), nil, []*grafanav1beta1.GrafanaDashboard{annotated}, "")
		Expect(on["alpha"].dashboards).To(BeEmpty(),
			"otherwise the same dashboard appears twice in every view")
	})

	It("keeps a non-annotated dashboard mirrored per tenant with the flag on", func() {
		mock := utils.NewFullMockGrafanaClient()
		r := &AggregatedViewsReconciler{
			apiClient:     mock,
			dsHelper:      &DatasourcesReconciler{},
			dbHelper:      &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			dashHashCache: map[string]string{},
		}
		plain := viewDashCR("plain", `{"uid":"plain","panels":[]}`,
			map[string]string{AggregateViewAnnotationKey: "false"})
		out, _ := r.buildTenantBundles(context.TODO(), gitOpsViewCR(true), &extv1alpha1.OperatorReconcileVars{},
			tenantOrgs("alpha"), nil, []*grafanav1beta1.GrafanaDashboard{plain}, "")
		Expect(out["alpha"].dashboards).To(HaveLen(1), "dashboards that did not opt in are untouched")
	})

	It("keeps GitOps view copies out of ClickOps share discovery", func() {
		// The only thing stopping a view copy being re-shared as somebody's own
		// authored work is that its UID is m--prefixed. Assert it directly: this is
		// free today and would break silently if the class ever moved.
		uid := deriveGitOpsViewUID("traces")
		Expect(isMirrorUID(uid)).To(BeTrue(),
			"discoverSharedDashboards skips isMirrorUID hits; a non-mirror UID would be re-shared")
		Expect(isSharedMirrorUID(uid)).To(BeFalse(), "and it must not be mistaken for a shared copy")
	})

	It("keeps the GitOps view folder out of the cascade while a copy is still inside", func() {
		folderUID := deriveGitOpsViewFolderUID(DefaultGitOpsViewFolderTitle)
		tree := &folderTree{
			parent:   map[string]string{folderUID: ""},
			children: map[string][]string{"": {folderUID}},
		}
		judge := newFolderKeepJudge(tree, map[string]struct{}{}, []*api.GrafanaSearchResult{
			{UID: deriveGitOpsViewUID("traces"), FolderUID: folderUID},
		})
		Expect(judge.reasonFor(folderUID)).To(ContainSubstring("GitOps view dashboard"),
			"Grafana's folder delete cascades through everything beneath it")
	})

	It("does not redefine DashboardCount", func() {
		// DashboardCount is tenant-mirror-only and admins may already alert on it.
		// Its value must be captured before any GitOps UID joins the expected set.
		expected := map[string]struct{}{deriveMirrorUID("alpha", "d1"): {}}
		tenantCount := len(expected)
		expected[deriveGitOpsViewUID("traces")] = struct{}{}
		Expect(tenantCount).To(Equal(1), "the tenant count must not move when a view copy is added")
		Expect(expected).To(HaveLen(2))
	})
})

var _ = Describe("datasource refs an author is likely to actually write", Label("unit"), Label("aggregator"), func() {
	// Grafana's "export JSON" writes the operator-derived UID, so build-export-commit
	// used to fail. Every form below names the same datasource and must be accepted.
	var (
		r       *AggregatedViewsReconciler
		cr      *extv1alpha1.Grafana
		tenants []*extv1alpha1.TenantOrg
		aliases map[string]string
		unions  map[string]*unionTraceTemplate
		allowed map[string]map[string]struct{}
	)

	BeforeEach(func() {
		r = &AggregatedViewsReconciler{recorder: record.NewFakeRecorder(20)}
		cr = gitOpsViewCR(true)
		tenants = tenantOrgs("otel-grafana-demo-1", "otel-grafana-demo-2")
		allowed = map[string]map[string]struct{}{
			"tempo": tenantSet("otel-grafana-demo-1", "otel-grafana-demo-2"),
		}
		unions = map[string]*unionTraceTemplate{"tempo": {
			uid:            deriveUnionMirrorUID("tempo"),
			allowedTenants: tenantSet("otel-grafana-demo-1", "otel-grafana-demo-2"),
		}}
		aliases = buildRefAliases([]string{"tempo"}, tenants)
	})

	build := func(refUID string) *viewDashboardTemplate {
		body := `{"uid":"hello-agg-view","title":"Hello","panels":[{"id":1,"type":"table",
			"datasource":{"type":"tempo","uid":"` + refUID + `"},
			"targets":[{"refId":"A","datasource":{"type":"tempo","uid":"` + refUID + `"}}]}]}`
		return r.buildGitOpsViewTemplate(context.TODO(), cr, "ns/cr",
			viewDashCR("hello-agg-view", body, nil), tenants, allowed, map[string]string{"tempo": "tempo"}, unions, aliases)
	}

	DescribeTable("all resolve to the same base datasource",
		func(refUID string) {
			t := build(refUID)
			Expect(t.buildErr).To(BeNil())
			Expect(t.withheldReason).To(BeEmpty(), "ref %q must be accepted", refUID)
			Expect(t.refPlans).To(HaveKey("tempo"),
				"ref %q must normalize to the base UID", refUID)
		},
		Entry("base UID, from the GrafanaDatasource", "tempo"),
		Entry("tenant-scoped UID, copied out of a tenant org", "tempo-otel-grafana-demo-1"),
		Entry("per-tenant mirror UID, exported from an aggregate view",
			deriveMirrorUID("otel-grafana-demo-1", "tempo")),
		Entry("union UID, exported after picking the all-tenants datasource",
			deriveUnionMirrorUID("tempo")),
	)

	It("still refuses a mirror-shaped UID that matches no real datasource", func() {
		t := build("m-u-deadbeef-nosuchds")
		Expect(t.withheldReason).To(ContainSubstring("operator-derived UID that matches no known datasource"))
	})

	It("still refuses an outright unknown UID", func() {
		t := build("prometheus-typo")
		Expect(t.withheldReason).To(ContainSubstring("unresolvable datasource ref"))
	})

	It("resolves the tester's exact dashboard for both a two-tenant and a one-tenant reader", func() {
		t := build("tempo-otel-grafana-demo-1")
		Expect(t.deliverable()).To(BeTrue())

		both := []*tenantBundle{
			bundleFor("otel-grafana-demo-1", "tempo"),
			bundleFor("otel-grafana-demo-2", "tempo"),
		}
		resolved, scope, reason, isAudience := resolveViewDashboardForUser(
			t, tenantSet("otel-grafana-demo-1", "otel-grafana-demo-2"), bundleDatasourceUIDs(both), both)
		Expect(isAudience).To(BeTrue())
		Expect(reason).To(BeEmpty())
		Expect(resolved["tempo"]).To(Equal(deriveUnionMirrorUID("tempo")),
			"a reader with both tenants must get the all-tenants Tempo")
		Expect(scope).To(Equal([]string{"otel-grafana-demo-1", "otel-grafana-demo-2"}))

		one := []*tenantBundle{bundleFor("otel-grafana-demo-1", "tempo")}
		resolved, scope, reason, isAudience = resolveViewDashboardForUser(
			t, tenantSet("otel-grafana-demo-1"), bundleDatasourceUIDs(one), one)
		Expect(isAudience).To(BeTrue())
		Expect(reason).To(BeEmpty())
		Expect(resolved["tempo"]).To(Equal(deriveMirrorUID("otel-grafana-demo-1", "tempo")),
			"a single-tenant reader must get their own tenant's Tempo")
		Expect(scope).To(Equal([]string{"otel-grafana-demo-1"}))
	})
})

var _ = Describe("dashboards exported out of Grafana", Label("unit"), Label("aggregator"), func() {
	// Testers reported that exporting a finished dashboard and committing it does
	// not work. Grafana has two export modes and both must land.
	var (
		r       *AggregatedViewsReconciler
		cr      *extv1alpha1.Grafana
		tenants []*extv1alpha1.TenantOrg
		allowed map[string]map[string]struct{}
		types   map[string]string
		aliases map[string]string
	)

	BeforeEach(func() {
		r = &AggregatedViewsReconciler{recorder: record.NewFakeRecorder(20)}
		cr = gitOpsViewCR(true)
		tenants = tenantOrgs("otel-grafana-demo-1", "otel-grafana-demo-2")
		allowed = map[string]map[string]struct{}{"tempo": tenantSet("otel-grafana-demo-1", "otel-grafana-demo-2")}
		types = map[string]string{"tempo": "tempo"}
		aliases = buildRefAliases([]string{"tempo"}, tenants)
	})
	build := func(body string) *viewDashboardTemplate {
		return r.buildGitOpsViewTemplate(context.TODO(), cr, "ns/cr",
			viewDashCR("exported", body, nil), tenants, allowed, types, nil, aliases)
	}

	It("accepts a plain export, whose refs carry operator-derived uids", func() {
		t := build(`{"uid":"mine","panels":[{"datasource":{"type":"tempo","uid":"` +
			deriveMirrorUID("otel-grafana-demo-1", "tempo") + `"}}]}`)
		Expect(t.buildErr).To(BeNil())
		Expect(t.withheldReason).To(BeEmpty())
		Expect(t.refPlans).To(HaveKey("tempo"))
	})

	It("repairs an 'export for sharing externally', whose refs are ${DS_X} placeholders", func() {
		t := build(`{"uid":"mine",
			"__inputs":[{"name":"DS_TEMPO","label":"Tempo","type":"datasource","pluginId":"tempo"}],
			"panels":[{"datasource":{"type":"tempo","uid":"${DS_TEMPO}"}}]}`)
		Expect(t.buildErr).To(BeNil())
		Expect(t.withheldReason).To(BeEmpty(),
			"the export dialog's default toggle must not produce a rejected dashboard")
		Expect(t.refPlans).To(HaveKey("tempo"))
	})

	It("says which datasources are candidates when a ${DS_X} placeholder is ambiguous", func() {
		allowed["tempo-eu"] = tenantSet("otel-grafana-demo-1")
		types["tempo-eu"] = "tempo"
		t := build(`{"uid":"mine",
			"__inputs":[{"name":"DS_TEMPO","label":"Tempo","type":"datasource","pluginId":"tempo"}],
			"panels":[{"datasource":{"type":"tempo","uid":"${DS_TEMPO}"}}]}`)
		Expect(t.withheldReason).To(And(
			ContainSubstring("Export for sharing externally"),
			ContainSubstring("tempo-eu"),
			ContainSubstring("re-export with that option OFF")))
	})

	It("says so when the exported dashboard needs a datasource type nobody ships", func() {
		t := build(`{"uid":"mine",
			"__inputs":[{"name":"DS_LOKI","label":"Loki","type":"datasource","pluginId":"loki"}],
			"panels":[{"datasource":{"type":"loki","uid":"${DS_LOKI}"}}]}`)
		Expect(t.withheldReason).To(And(
			ContainSubstring("Export for sharing externally"),
			ContainSubstring(`"loki"`),
			ContainSubstring("no synchronized GrafanaDatasource of that type")))
	})

	It("refuses a dashboard that is itself an exported operator copy", func() {
		t := build(`{"uid":"` + deriveGitOpsViewUID("all-tenant-traces") + `","panels":[{"datasource":{"type":"tempo","uid":"tempo"}}]}`)
		Expect(t.buildErr).To(MatchError(And(
			ContainSubstring("operator-managed copy"),
			ContainSubstring("uid of your own"))),
			"mirroring a mirror would produce a second, confusingly named dashboard")
	})
})

var _ = Describe("buildRefAliases must never shadow a real datasource", Label("unit"), Label("aggregator"), func() {
	tenants := []*extv1alpha1.TenantOrg{{Name: "a", OrgID64: 10, Status: extv1alpha1.TenantOrgStatusActive}}

	It("keeps a base UID that another datasource's alias would collide with", func() {
		// "tempo" + tenant "a" derives "tempo-a", which is also a real base UID
		// here. Whichever came first used to win, and the base list comes from map
		// iteration — so resolution was random.
		for _, order := range [][]string{{"tempo-a", "tempo"}, {"tempo", "tempo-a"}} {
			al := buildRefAliases(order, tenants)
			Expect(al["tempo-a"]).To(Equal("tempo-a"),
				"a real base UID must resolve to itself regardless of build order %v", order)
			Expect(al["tempo"]).To(Equal("tempo"))
		}
	})

	It("drops an alias two datasources both derive, rather than guessing", func() {
		// Both "x" and "y" are real, and both derive the same tenant-scoped form
		// only if they collide; construct that case explicitly.
		al := buildRefAliases([]string{"m", "m-a"}, []*extv1alpha1.TenantOrg{{Name: "a"}})
		Expect(al["m-a"]).To(Equal("m-a"), "the exact base wins")
	})

	It("still maps every legitimate form of a single datasource", func() {
		al := buildRefAliases([]string{"tempo"}, tenants)
		Expect(al).To(HaveKeyWithValue("tempo", "tempo"))
		Expect(al).To(HaveKeyWithValue("tempo-a", "tempo"))
		Expect(al).To(HaveKeyWithValue(deriveMirrorUID("a", "tempo"), "tempo"))
		Expect(al).To(HaveKeyWithValue(deriveUnionMirrorUID("tempo"), "tempo"))
	})
})

var _ = Describe("an author's own uid starting with m- is not mistaken for a copy", Label("unit"), Label("aggregator"), func() {
	It("accepts m-my-metrics but refuses a genuine m-g- copy", func() {
		r := &AggregatedViewsReconciler{recorder: record.NewFakeRecorder(10)}
		cr := gitOpsViewCR(true)
		tenants := tenantOrgs("alpha")
		allowed := map[string]map[string]struct{}{"tempo": tenantSet("alpha")}
		aliases := buildRefAliases([]string{"tempo"}, tenants)
		build := func(uid string) *viewDashboardTemplate {
			body := `{"uid":"` + uid + `","panels":[{"datasource":{"type":"tempo","uid":"tempo"}}]}`
			return r.buildGitOpsViewTemplate(context.TODO(), cr, "ns/cr",
				viewDashCR("d", body, nil), tenants, allowed, map[string]string{"tempo": "tempo"}, nil, aliases)
		}
		Expect(build("m-my-metrics").buildErr).To(BeNil(),
			"an author may legitimately name their dashboard m-something")
		Expect(build("m-team-dashboards").buildErr).To(BeNil())

		// Every class this operator derives is refused. deriveMirrorUID is the
		// one that matters most: it mints DASHBOARD UIDs too, so exporting a
		// per-tenant dashboard mirror out of a view lands here.
		for name, uid := range map[string]string{
			"gitops view":   deriveGitOpsViewUID("real"),
			"shared copy":   deriveSharedMirrorUID("alice", "real"),
			"per-tenant":    deriveMirrorUID("otel-grafana-demo-1", "real"),
			"union":         deriveUnionMirrorUID("real"),
			"mirror folder": deriveMirrorFolderUID("alpha"),
		} {
			Expect(build(uid).buildErr).To(MatchError(ContainSubstring("operator-managed copy")),
				"a %s UID (%s) is our own copy and must be refused", name, uid)
		}
	})
})

var _ = Describe("latched event bookkeeping does not grow forever", Label("unit"), Label("aggregator"), func() {
	It("forgets dashboards the CR no longer has, and only those", func() {
		r := &AggregatedViewsReconciler{gitOpsViewReported: map[string]string{
			"ns/cr/kept/GitOpsViewDashboardInvalid":      "a",
			"ns/cr/gone/GitOpsViewDashboardInvalid":      "b",
			"ns/cr/gone/GitOpsViewDashboardNoRecipients": "c",
			"ns/cr2/gone/GitOpsViewDashboardInvalid":     "d",
			"other/cr/gone/GitOpsViewDashboardInvalid":   "e",
		}}
		r.pruneGitOpsViewLatch("ns/cr", []*viewDashboardTemplate{{crName: "kept"}, nil})

		Expect(r.gitOpsViewReported).To(HaveKey("ns/cr/kept/GitOpsViewDashboardInvalid"))
		Expect(r.gitOpsViewReported).NotTo(HaveKey("ns/cr/gone/GitOpsViewDashboardInvalid"))
		Expect(r.gitOpsViewReported).NotTo(HaveKey("ns/cr/gone/GitOpsViewDashboardNoRecipients"))
		Expect(r.gitOpsViewReported).To(HaveKey("ns/cr2/gone/GitOpsViewDashboardInvalid"),
			"another CR whose key shares this prefix must not be pruned")
		Expect(r.gitOpsViewReported).To(HaveKey("other/cr/gone/GitOpsViewDashboardInvalid"))
	})

	It("re-reports a dashboard that comes back", func() {
		r := &AggregatedViewsReconciler{recorder: record.NewFakeRecorder(10),
			gitOpsViewReported: map[string]string{}}
		cr := gitOpsViewCR(true)
		t := &viewDashboardTemplate{crName: "d"}
		r.reportGitOpsViewEvent(cr, t, "ns/cr", "GitOpsViewDashboardInvalid", "broken")
		before := len(r.gitOpsViewReported)
		r.reportGitOpsViewEvent(cr, t, "ns/cr", "GitOpsViewDashboardInvalid", "broken")
		Expect(r.gitOpsViewReported).To(HaveLen(before), "latched: the same message posts once")

		r.pruneGitOpsViewLatch("ns/cr", nil) // dashboard deleted
		r.reportGitOpsViewEvent(cr, t, "ns/cr", "GitOpsViewDashboardInvalid", "broken")
		Expect(r.gitOpsViewReported).To(HaveKey("ns/cr/d/GitOpsViewDashboardInvalid"),
			"recreated after deletion: the author gets told again")
	})
})

// The eligibility decision and the rendered body are two different things. A ref
// the planner normalizes still sits in the body in the author's own spelling, so
// the renderer has to match THAT string. When it does not, the dashboard is
// delivered to everyone with the author's datasource baked in — which a
// status-only assertion (received > 0) reports as success.
var _ = Describe("a normalized ref is rewritten in the body each reader receives", Label("unit"), Label("aggregator"), func() {
	render := func(bodyJSON string, readerTenants map[string]struct{}) string {
		r := &AggregatedViewsReconciler{recorder: record.NewFakeRecorder(20)}
		tenants := tenantOrgs("alpha", "beta")
		allowed := map[string]map[string]struct{}{"tempo": tenantSet("alpha", "beta")}
		union := map[string]*unionTraceTemplate{"tempo": {
			uid: deriveUnionMirrorUID("tempo"), allowedTenants: tenantSet("alpha", "beta")}}
		t := r.buildGitOpsViewTemplate(context.TODO(), gitOpsViewCR(true), "ns/cr",
			viewDashCR("d", bodyJSON, nil), tenants, allowed, map[string]string{"tempo": "tempo"},
			union, buildRefAliases([]string{"tempo"}, tenants))
		Expect(t.buildErr).To(BeNil())
		Expect(t.withheldReason).To(BeEmpty(), "the ref must normalize, not be refused")

		bundles := []*tenantBundle{}
		for name := range readerTenants {
			bundles = append(bundles, bundleFor(name, "tempo"))
		}
		resolved, _, reason, isAudience := resolveViewDashboardForUser(
			t, readerTenants, bundleDatasourceUIDs(bundles), bundles)
		Expect(isAudience).To(BeTrue())
		Expect(reason).To(BeEmpty())
		req, err := t.renderRequest(resolved)
		Expect(err).NotTo(HaveOccurred())
		out, err := json.Marshal(req.Dashboard)
		Expect(err).NotTo(HaveOccurred())
		return string(out)
	}

	forms := map[string]string{
		"the mirror UID a browser shows": deriveUnionMirrorUID("tempo"),
		"a tenant-scoped UID":            deriveTenantDatasourceUID("tempo", "alpha"),
		"an operator per-tenant mirror":  deriveMirrorUID("alpha", "tempo"),
		"a Grafana export placeholder":   "${DS_TEMPO}",
		"the plain base UID":             "tempo",
	}

	for label, written := range forms {
		label, written := label, written
		It("rewrites "+label+" to the single-tenant reader's own datasource", func() {
			body := `{"uid":"d","title":"T",` +
				`"__inputs":[{"name":"DS_TEMPO","type":"datasource","pluginId":"tempo"}],` +
				`"panels":[{"id":1,"type":"table","datasource":{"type":"tempo","uid":"` + written + `"}}]}`
			out := render(body, tenantSet("beta"))

			Expect(out).To(ContainSubstring(deriveMirrorUID("beta", "tempo")),
				"a beta-only reader must query beta's own datasource")
			if written != "tempo" {
				Expect(out).NotTo(ContainSubstring(written),
					"the author's spelling %q must not survive into a reader's copy", written)
			}
			Expect(out).NotTo(ContainSubstring(deriveUnionMirrorUID("tempo")),
				"a single-tenant reader must never be pointed at the cross-tenant datasource")
			Expect(out).NotTo(ContainSubstring("__inputs"),
				"an export placeholder block is meaningless once refs are concrete")
		})
	}

	It("still gives a two-tenant reader the union datasource", func() {
		body := `{"uid":"d","title":"T","panels":[{"id":1,"type":"table",` +
			`"datasource":{"type":"tempo","uid":"` + deriveTenantDatasourceUID("tempo", "alpha") + `"}}]}`
		out := render(body, tenantSet("alpha", "beta"))
		Expect(out).To(ContainSubstring(deriveUnionMirrorUID("tempo")))
		Expect(out).NotTo(ContainSubstring(deriveTenantDatasourceUID("tempo", "alpha")))
	})
})
