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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

var _ = Describe("aggregated-views union trace datasource", Label("unit"), Label("aggregator"), func() {

	Describe("deriveUnionMirrorUID", func() {
		It("is deterministic", func() {
			Expect(deriveUnionMirrorUID("tempo")).To(Equal(deriveUnionMirrorUID("tempo")))
		})

		It("carries the union mirror prefix and is recognized as a mirror", func() {
			uid := deriveUnionMirrorUID("tempo")
			Expect(uid).To(HavePrefix(UnionMirrorUIDPrefix))
			Expect(isMirrorUID(uid)).To(BeTrue())
		})

		It("stays within Grafana's 40-char UID limit", func() {
			long := "tempo-datasource-with-a-very-long-base-uid-exceeding-the-limit"
			Expect(len(deriveUnionMirrorUID(long))).To(BeNumerically("<=", grafanaUIDMaxLen))
		})

		It("differs across base UIDs", func() {
			Expect(deriveUnionMirrorUID("tempo-a")).NotTo(Equal(deriveUnionMirrorUID("tempo-b")))
		})

		It("never collides with a per-tenant mirror UID (distinct salt)", func() {
			// Even for a tenant literally named so its per-tenant mirror could
			// look union-like, the salts keep the namespaces disjoint.
			Expect(deriveUnionMirrorUID("tempo")).NotTo(Equal(deriveMirrorUID("u", "tempo")))
			Expect(deriveUnionMirrorUID("tempo")).NotTo(Equal(deriveMirrorUID("union", "tempo")))
		})
	})

	Describe("unionTenantHeader", func() {
		bundle := func(name string) *tenantBundle {
			return &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: name}}
		}

		It("joins two tenants sorted and pipe-separated", func() {
			Expect(unionTenantHeader([]*tenantBundle{bundle("sos"), bundle("pe")})).To(Equal("pe|sos"))
		})

		It("sorts three tenants deterministically", func() {
			Expect(unionTenantHeader([]*tenantBundle{bundle("sos"), bundle("pe"), bundle("dev")})).
				To(Equal("dev|pe|sos"))
		})

		It("de-duplicates repeated tenants", func() {
			Expect(unionTenantHeader([]*tenantBundle{bundle("sos"), bundle("sos"), bundle("pe")})).
				To(Equal("pe|sos"))
		})

		It("returns empty for a single tenant (redundant with per-tenant copy)", func() {
			Expect(unionTenantHeader([]*tenantBundle{bundle("sos")})).To(Equal(""))
		})

		It("returns empty when duplicates collapse to one distinct tenant", func() {
			Expect(unionTenantHeader([]*tenantBundle{bundle("sos"), bundle("sos")})).To(Equal(""))
		})

		It("returns empty for no tenants", func() {
			Expect(unionTenantHeader(nil)).To(Equal(""))
		})

		It("tolerates nil bundles and nil tenants without panicking", func() {
			in := []*tenantBundle{nil, {tenant: nil}, bundle("sos"), bundle("pe")}
			Expect(unionTenantHeader(in)).To(Equal("pe|sos"))
		})
	})

	Describe("buildUnionTraceTemplates", func() {
		var r *AggregatedViewsReconciler
		var cr *extv1alpha1.Grafana
		var tenants []*extv1alpha1.TenantOrg
		BeforeEach(func() {
			r = &AggregatedViewsReconciler{dsHelper: &DatasourcesReconciler{}}
			// Non-annotation scaffolding mode → every datasource syncs to all
			// tenants, so an unannotated Tempo DS is allowed for both.
			cr = &extv1alpha1.Grafana{}
			tenants = []*extv1alpha1.TenantOrg{{Name: "pe"}, {Name: "sos"}}
		})

		tempoSource := func(uid, jsonData string) *grafanav1beta1.GrafanaDatasource {
			ds := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "tempo"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
						UID:  uid,
						Name: "Tempo",
						Type: datasourceTypeTempo,
					},
				},
			}
			if jsonData != "" {
				ds.Spec.Datasource.JSONData = json.RawMessage(jsonData)
			}
			return ds
		}

		It("builds one template per Tempo datasource with the X-Scope-OrgID header", func() {
			src := tempoSource("tempo-uid", `{"httpHeaderName1":"X-Scope-OrgID"}`)
			tmpls := r.buildUnionTraceTemplates(context.TODO(), cr, tenants, []*grafanav1beta1.GrafanaDatasource{src})
			Expect(tmpls).To(HaveLen(1))
			Expect(tmpls[0].model.UID).To(Equal(deriveUnionMirrorUID("tempo-uid")))
			Expect(tmpls[0].model.Name).To(Equal("Tempo (all tenants)"))
			Expect(tmpls[0].headerKey).To(Equal("httpHeaderValue1"))
			Expect(tmpls[0].allowedTenants).To(HaveKey("pe"))
			Expect(tmpls[0].allowedTenants).To(HaveKey("sos"))
		})

		It("uses the correct header index when X-Scope-OrgID is not first", func() {
			src := tempoSource("tempo-uid",
				`{"httpHeaderName1":"Authorization","httpHeaderName2":"X-Scope-OrgID"}`)
			tmpls := r.buildUnionTraceTemplates(context.TODO(), cr, tenants, []*grafanav1beta1.GrafanaDatasource{src})
			Expect(tmpls).To(HaveLen(1))
			Expect(tmpls[0].headerKey).To(Equal("httpHeaderValue2"))
		})

		It("ignores non-Tempo datasources", func() {
			src := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "prom"},
				Spec: grafanav1beta1.GrafanaDatasourceSpec{
					Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
						UID: "prom-uid", Type: "prometheus",
						JSONData: json.RawMessage(`{"httpHeaderName1":"X-Scope-OrgID"}`),
					},
				},
			}
			Expect(r.buildUnionTraceTemplates(context.TODO(), cr, tenants, []*grafanav1beta1.GrafanaDatasource{src})).To(BeEmpty())
		})

		It("emits a protect-only template (never a headerless union) when no X-Scope-OrgID header resolves", func() {
			// Guardrail: a headerless Tempo DS must never produce a pushed union
			// (model==nil → pushUnionTraceDatasources skips the push), but it emits a
			// protect-only template so an existing union DS isn't orphan-deleted —
			// symmetric with the build-failure path.
			src := tempoSource("tempo-uid", `{"httpMethod":"POST"}`)
			tmpls := r.buildUnionTraceTemplates(context.TODO(), cr, tenants, []*grafanav1beta1.GrafanaDatasource{src})
			Expect(tmpls).To(HaveLen(1))
			Expect(tmpls[0].model).To(BeNil(), "no header → protect-only, never a pushed headerless union")
			Expect(tmpls[0].uid).To(Equal(deriveUnionMirrorUID("tempo-uid")))
		})

		It("skips a Tempo datasource with an empty base UID", func() {
			src := tempoSource("", `{"httpHeaderName1":"X-Scope-OrgID"}`)
			Expect(r.buildUnionTraceTemplates(context.TODO(), cr, tenants, []*grafanav1beta1.GrafanaDatasource{src})).To(BeEmpty())
		})

		It("emits a protect-only template (model nil, uid set) when the base build fails", func() {
			// A build failure — here a misconfigured valueFrom; in production a
			// transient Secret-GET blip — must NOT silently drop the union. Dropping
			// it would let orphan cleanup delete the union datasource from every
			// user's org. Instead the UID is protected this cycle.
			src := tempoSource("tempo-uid", `{"httpHeaderName1":"X-Scope-OrgID"}`)
			src.Spec.ValuesFrom = []grafanav1beta1.ValueFrom{{
				TargetPath: "url",
				ValueFrom:  grafanav1beta1.ValueFromSource{}, // neither ref set → build errors
			}}
			tmpls := r.buildUnionTraceTemplates(context.TODO(), cr, tenants, []*grafanav1beta1.GrafanaDatasource{src})
			Expect(tmpls).To(HaveLen(1))
			Expect(tmpls[0].model).To(BeNil(), "a build failure must protect, not drop, the union")
			Expect(tmpls[0].uid).To(Equal(deriveUnionMirrorUID("tempo-uid")))
			Expect(tmpls[0].allowedTenants).To(HaveLen(2))
		})

		It("skips a Tempo datasource scoped to fewer than two tenants (no cross-tenant union)", func() {
			src := tempoSource("tempo-uid", `{"httpHeaderName1":"X-Scope-OrgID"}`)
			// Only one active tenant → a union can't span two tenants.
			Expect(r.buildUnionTraceTemplates(context.TODO(), cr,
				[]*extv1alpha1.TenantOrg{{Name: "pe"}},
				[]*grafanav1beta1.GrafanaDatasource{src})).To(BeEmpty())
		})
	})

	Describe("cloneDatasourceWithHeader", func() {
		It("sets the header value on a fresh copy without mutating the original", func() {
			orig := &api.GrafanaDataSource{
				UID:            "m-u-abc-tempo",
				SecureJsonData: map[string]string{"httpHeaderValue1": "placeholder"},
			}
			clone := cloneDatasourceWithHeader(orig, "httpHeaderValue1", "pe|sos")
			Expect(clone.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "pe|sos"))
			Expect(orig.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "placeholder"),
				"original must not be mutated")
			Expect(clone.UID).To(Equal(orig.UID))
		})

		It("handles a nil SecureJsonData on the source", func() {
			orig := &api.GrafanaDataSource{UID: "m-u-abc-tempo"}
			clone := cloneDatasourceWithHeader(orig, "httpHeaderValue1", "pe|sos")
			Expect(clone.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "pe|sos"))
		})
	})

	Describe("source-of-truth: datasources are re-asserted every reconcile", func() {
		It("pushBundleDatasource upserts on EVERY call (no hash-skip), so manual edits are corrected", func() {
			mock := newDatasourceMockClient()
			r := &AggregatedViewsReconciler{apiClient: mock}
			ds := &api.GrafanaDataSource{
				UID: "m-u-abc-tempo", Type: datasourceTypeTempo,
				SecureJsonData: map[string]string{"httpHeaderValue1": "pe|sos"},
			}
			for i := 0; i < 3; i++ {
				Expect(r.pushBundleDatasource(context.TODO(), 5, ds)).To(Succeed())
			}
			Expect(mock.upsertCount).To(Equal(3),
				"an unchanged datasource must still be re-pushed each reconcile")
		})
	})

	Describe("pushUnionTraceDatasources", func() {
		bundle := func(name string) *tenantBundle {
			return &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: name}}
		}
		tmpl := func() *unionTraceTemplate {
			return &unionTraceTemplate{
				model:          &api.GrafanaDataSource{UID: "m-u-x-tempo", Type: datasourceTypeTempo, SecureJsonData: map[string]string{}},
				headerKey:      "httpHeaderValue1",
				allowedTenants: map[string]struct{}{"sos": {}, "pe": {}},
			}
		}

		It("pushes one union datasource for a ≥2-tenant user and tracks its UID as expected", func() {
			mock := newDatasourceMockClient()
			r := &AggregatedViewsReconciler{apiClient: mock}
			exp, errs := r.pushUnionTraceDatasources(context.TODO(), 5,
				[]*tenantBundle{bundle("sos"), bundle("pe")}, []*unionTraceTemplate{tmpl()})
			Expect(errs).To(BeEmpty())
			Expect(exp).To(HaveKey("m-u-x-tempo"))
			Expect(mock.upsertedUIDs[5]).To(ConsistOf("m-u-x-tempo"))
		})

		It("pushes nothing for a single-tenant user (union would duplicate the per-tenant copy)", func() {
			mock := newDatasourceMockClient()
			r := &AggregatedViewsReconciler{apiClient: mock}
			exp, errs := r.pushUnionTraceDatasources(context.TODO(), 5,
				[]*tenantBundle{bundle("sos")}, []*unionTraceTemplate{tmpl()})
			Expect(errs).To(BeEmpty())
			Expect(exp).To(BeEmpty())
			Expect(mock.upsertCount).To(Equal(0))
		})

		It("is a no-op when there are no templates", func() {
			mock := newDatasourceMockClient()
			r := &AggregatedViewsReconciler{apiClient: mock}
			exp, errs := r.pushUnionTraceDatasources(context.TODO(), 5,
				[]*tenantBundle{bundle("sos"), bundle("pe")}, nil)
			Expect(errs).To(BeEmpty())
			Expect(exp).To(BeEmpty())
			Expect(mock.upsertCount).To(Equal(0))
		})

		It("does NOT build a union for a DS scoped to one tenant, even if the user has more (no cross-tenant leak)", func() {
			mock := newDatasourceMockClient()
			r := &AggregatedViewsReconciler{apiClient: mock}
			scoped := &unionTraceTemplate{
				model:          &api.GrafanaDataSource{UID: "m-u-a-tempo", Type: datasourceTypeTempo, SecureJsonData: map[string]string{}},
				headerKey:      "httpHeaderValue1",
				allowedTenants: map[string]struct{}{"team-a": {}}, // DS scoped to team-a only
			}
			// User is in both team-a and team-b.
			exp, errs := r.pushUnionTraceDatasources(context.TODO(), 5,
				[]*tenantBundle{bundle("team-a"), bundle("team-b")}, []*unionTraceTemplate{scoped})
			Expect(errs).To(BeEmpty())
			Expect(exp).To(BeEmpty(), "team-b must not be reachable via team-a's datasource")
			Expect(mock.upsertCount).To(Equal(0))
		})

		It("protects the union UID without pushing when the model build failed (≥2-tenant user)", func() {
			mock := newDatasourceMockClient()
			r := &AggregatedViewsReconciler{apiClient: mock}
			protectOnly := &unionTraceTemplate{
				uid:            "m-u-x-tempo",
				model:          nil, // build failed this cycle
				allowedTenants: map[string]struct{}{"sos": {}, "pe": {}},
			}
			exp, errs := r.pushUnionTraceDatasources(context.TODO(), 5,
				[]*tenantBundle{bundle("sos"), bundle("pe")}, []*unionTraceTemplate{protectOnly})
			Expect(errs).To(BeEmpty())
			Expect(exp).To(HaveKey("m-u-x-tempo"), "the existing union DS must be kept, not orphan-deleted")
			Expect(mock.upsertCount).To(Equal(0), "a failed build can't push — only protect")
		})

		It("does not protect the union UID for a user who no longer qualifies (<2 in-scope tenants)", func() {
			mock := newDatasourceMockClient()
			r := &AggregatedViewsReconciler{apiClient: mock}
			protectOnly := &unionTraceTemplate{
				uid:            "m-u-x-tempo",
				model:          nil,
				allowedTenants: map[string]struct{}{"sos": {}, "pe": {}},
			}
			exp, errs := r.pushUnionTraceDatasources(context.TODO(), 5,
				[]*tenantBundle{bundle("sos")}, []*unionTraceTemplate{protectOnly})
			Expect(errs).To(BeEmpty())
			Expect(exp).To(BeEmpty(), "no union DS in a single-tenant user's org → nothing to protect")
			Expect(mock.upsertCount).To(Equal(0))
		})
	})

	Describe("union header scoping (cross-tenant leak guard)", func() {
		bundle := func(name string) *tenantBundle {
			return &tenantBundle{tenant: &extv1alpha1.TenantOrg{Name: name}}
		}

		It("keeps only the DS's in-scope tenants in the header", func() {
			allowed := map[string]struct{}{"team-a": {}, "team-b": {}}
			scoped := filterBundlesToAllowed([]*tenantBundle{bundle("team-a"), bundle("team-b"), bundle("team-c")}, allowed)
			Expect(unionTenantHeader(scoped)).To(Equal("team-a|team-b")) // team-c excluded
		})

		It("yields no header when only one of the user's tenants is in scope", func() {
			allowed := map[string]struct{}{"team-a": {}}
			scoped := filterBundlesToAllowed([]*tenantBundle{bundle("team-a"), bundle("team-b")}, allowed)
			Expect(unionTenantHeader(scoped)).To(Equal(""))
		})
	})
})
