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

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// countingSecretReader is a client.Reader that serves one fixed Secret and
// counts how many times it is fetched — used to prove the per-tenant×datasource
// Secret GET was hoisted to once-per-datasource.
type countingSecretReader struct {
	gets int
	data map[string][]byte
}

func (c *countingSecretReader) Get(_ context.Context, _ client.ObjectKey, obj client.Object, _ ...client.GetOption) error {
	s, ok := obj.(*corev1.Secret)
	if !ok {
		return nil
	}
	c.gets++
	s.Data = c.data
	return nil
}

func (c *countingSecretReader) List(context.Context, client.ObjectList, ...client.ListOption) error {
	return nil
}

func mapHasValue(m map[string]string, want string) bool {
	for _, v := range m {
		if v == want {
			return true
		}
	}
	return false
}

var _ = Describe("cloneDatasourceModel", Label("unit"), Label("datasources"), func() {
	It("returns an independent copy — mutating the clone never touches the base", func() {
		jd := simplejson.New()
		jd.Set("httpHeaderName1", "X-Scope-OrgID")
		base := &api.GrafanaDataSource{
			Name: "Prom", Type: "prometheus", URL: "http://prom", UID: "prom-uid",
			OrgID: 7, IsPrunable: true, // json:"-" fields must survive the copy
			SecureJsonData: map[string]string{"httpHeaderValue1": "base-secret"},
			JsonData:       jd,
		}

		clone, err := cloneDatasourceModel(base)
		Expect(err).NotTo(HaveOccurred())

		// Mutate every reference-typed + scalar field on the clone.
		clone.UID = "mutated"
		clone.SecureJsonData["httpHeaderValue1"] = "tenant-A"
		clone.SecureJsonData["httpHeaderValue2"] = "added"
		clone.JsonData.Set("added", "x")

		// Base is untouched.
		Expect(base.UID).To(Equal("prom-uid"))
		Expect(base.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "base-secret"))
		Expect(base.SecureJsonData).NotTo(HaveKey("httpHeaderValue2"))
		_, added := base.JsonData.MustMap()["added"]
		Expect(added).To(BeFalse(), "clone's JsonData mutation must not leak to base")

		// json:"-" fields are preserved on the clone (a JSON round-trip would drop them).
		Expect(clone.OrgID).To(Equal(int64(7)))
		Expect(clone.IsPrunable).To(BeTrue())
	})

	It("handles nil input and a nil JsonData", func() {
		got, err := cloneDatasourceModel(nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(BeNil())

		got, err = cloneDatasourceModel(&api.GrafanaDataSource{UID: "x"})
		Expect(err).NotTo(HaveOccurred())
		Expect(got.UID).To(Equal("x"))
		Expect(got.JsonData).To(BeNil())
	})
})

var _ = Describe("buildTenantBundles hoists the per-datasource Secret read", Label("unit"), Label("aggregator"), func() {
	It("builds each datasource model once across tenants, with independent per-tenant copies", func() {
		reader := &countingSecretReader{data: map[string][]byte{"TOKEN": []byte("abc123")}}
		r := &AggregatedViewsReconciler{
			apiClient: newCommonMockClient(), // folder search returns empty
			dsHelper:  &DatasourcesReconciler{apiReader: reader},
		}

		source := &grafanav1beta1.GrafanaDatasource{
			ObjectMeta: metav1.ObjectMeta{Name: "prom", Namespace: "ns"},
			Spec: grafanav1beta1.GrafanaDatasourceSpec{
				Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
					UID:      "prom-uid",
					Name:     "Prometheus",
					Type:     "prometheus",
					URL:      "http://prom/${TOKEN}", // substituted from the Secret
					JSONData: json.RawMessage(`{"httpHeaderName1":"X-Scope-OrgID"}`),
				},
				ValuesFrom: []grafanav1beta1.ValueFrom{{
					TargetPath: "url",
					ValueFrom: grafanav1beta1.ValueFromSource{
						SecretKeyRef: &corev1.SecretKeySelector{
							LocalObjectReference: corev1.LocalObjectReference{Name: "prom-secret"},
							Key:                  "TOKEN",
						},
					},
				}},
			},
		}

		tenants := []*extv1alpha1.TenantOrg{
			{Name: "tenant-a", OrgID64: 11},
			{Name: "tenant-b", OrgID64: 12},
			{Name: "tenant-c", OrgID64: 13},
		}

		cr := &extv1alpha1.Grafana{}
		vars := &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}

		bundles, errs := r.buildTenantBundles(context.TODO(), cr, vars,
			tenants, []*grafanav1beta1.GrafanaDatasource{source}, nil, "")
		Expect(errs).To(BeEmpty())

		// The Secret was fetched ONCE for the datasource, not once per tenant.
		Expect(reader.gets).To(Equal(1), "the tenant-independent Secret read must be hoisted, not repeated per tenant")

		// Each tenant still gets its own independent, correctly-scoped model.
		Expect(bundles).To(HaveLen(3))
		for _, t := range tenants {
			b := bundles[t.Name]
			Expect(b.datasources).To(HaveLen(1))
			ds := b.datasources[0]
			Expect(ds.UID).To(Equal(deriveMirrorUID(t.Name, "prom-uid")))
			// changeTenant wrote this tenant's name into its own SecureJsonData copy.
			Expect(mapHasValue(ds.SecureJsonData, t.Name)).To(BeTrue(),
				"this tenant's X-Scope-OrgID header value must be present")
			// ...and no other tenant's value leaked into it (shared-map corruption).
			for _, other := range tenants {
				if other.Name != t.Name {
					Expect(mapHasValue(ds.SecureJsonData, other.Name)).To(BeFalse(),
						"another tenant's header value must not leak via a shared map")
				}
			}
		}
	})

	It("marks EVERY tenant's bundle incomplete when a datasource build fails (wipe guard)", func() {
		// A cached build error must propagate to all tenants sharing the datasource:
		// if a tenant were wrongly left complete, allBundlesComplete → deleteOrphans
		// → the still-valid mirror datasource would be orphan-deleted.
		r := &AggregatedViewsReconciler{
			apiClient: newCommonMockClient(),
			dsHelper:  &DatasourcesReconciler{}, // no reader: build fails before any Secret read
		}
		source := &grafanav1beta1.GrafanaDatasource{
			ObjectMeta: metav1.ObjectMeta{Name: "prom", Namespace: "ns"},
			Spec: grafanav1beta1.GrafanaDatasourceSpec{
				Datasource: &grafanav1beta1.GrafanaDatasourceInternal{UID: "prom-uid", Type: "prometheus"},
				ValuesFrom: []grafanav1beta1.ValueFrom{{
					TargetPath: "url",
					ValueFrom:  grafanav1beta1.ValueFromSource{}, // neither ref → buildDatasourceModel errors
				}},
			},
		}
		tenants := []*extv1alpha1.TenantOrg{{Name: "t1", OrgID64: 11}, {Name: "t2", OrgID64: 12}}

		bundles, errs := r.buildTenantBundles(context.TODO(), &extv1alpha1.Grafana{},
			&extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}},
			tenants, []*grafanav1beta1.GrafanaDatasource{source}, nil, "")

		Expect(errs).NotTo(BeEmpty())
		for _, t := range tenants {
			b := bundles[t.Name]
			Expect(b.complete).To(BeFalse(), "tenant %s must be incomplete so orphan cleanup is deferred", t.Name)
			Expect(b.datasources).To(BeEmpty(), "a failed build must not append a nil/partial datasource")
		}
	})
})
