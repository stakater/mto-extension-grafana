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
	"github.com/onsi/gomega/types"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	corev1 "k8s.io/api/core/v1"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

var _ = Describe("tenant reader warnings for a data source", Label("unit"), Label("datasources"), Label("tenantreaders"), func() {
	DescribeTable("warns that the trace union cannot work behind the Tempo gateway, only when the union exists",
		func(views *extv1alpha1.AggregatedViewsSpec, warn bool) {
			cr := readerGrafanaCR(true)
			cr.Spec.AggregatedViews = views
			warnings := tempoURLWarnings("https://gw:8080/api/traces/v1/x/tempo", cr)
			if warn {
				Expect(warnings).To(ConsistOf(ContainSubstring("trace union")))
			} else {
				Expect(warnings).To(BeEmpty())
			}
		},
		Entry("union on", &extv1alpha1.AggregatedViewsSpec{Enabled: true, UnionTraceDatasource: &extv1alpha1.UnionTraceDatasourceSpec{Enabled: true}}, true),
		Entry("aggregated views on, union off", &extv1alpha1.AggregatedViewsSpec{Enabled: true}, false),
		Entry("no aggregated views", nil, false),
	)

	It("warns about a Tempo URL that does not parse, without the URL, which can hold a password", func() {
		warnings := tempoURLWarnings("http://reader:p%zz@[::1", readerGrafanaCR(true))
		Expect(warnings).To(ConsistOf("the Tempo URL does not parse; the operator writes it unchanged"))
	})

	It("does not warn about a Tempo URL that goes straight to Tempo", func() {
		cr := readerGrafanaCR(true)
		cr.Spec.AggregatedViews = &extv1alpha1.AggregatedViewsSpec{Enabled: true, UnionTraceDatasource: &extv1alpha1.UnionTraceDatasourceSpec{Enabled: true}}
		Expect(tempoURLWarnings("http://tempo.observability.svc:3200", cr)).To(BeEmpty())
	})

	DescribeTable("warns that an opted-out data source gives every tenant org the secure values of the CR",
		func(value, secure string, want types.GomegaMatcher) {
			source := readerDataSource("ds", "loki", "http://loki")
			source.Annotations = map[string]string{TenantReaderAnnotationKey: value}
			source.Spec.Datasource.SecureJSONData = json.RawMessage(secure)
			source.Spec.ValuesFrom = nil
			Expect(tenantReaderWarnings(source)).To(want)
		},
		Entry("token and password", TenantReaderOptOutValue, `{"httpHeaderValue1":"placeholder","httpHeaderValue2":"Bearer key","basicAuthPassword":"pw"}`,
			ConsistOf(SatisfyAll(
				ContainSubstring("opted out of tenant readers (annotation mto.grafana/tenant-reader: disabled)"),
				ContainSubstring("basicAuthPassword, httpHeaderValue2 (Authorization)"),
				Not(ContainSubstring("httpHeaderValue1")),
				Not(ContainSubstring("Bearer key")),
			))),
		Entry("other opt-out value", "off", `{"httpHeaderValue2":"Bearer key"}`, ConsistOf(ContainSubstring("(annotation mto.grafana/tenant-reader: off)"))),
		Entry("only the tenant header", TenantReaderOptOutValue, `{"httpHeaderValue1":"placeholder"}`, BeEmpty()),
		Entry("no secure values", TenantReaderOptOutValue, `{}`, BeEmpty()),
	)

	It("warns about a shared secure value from valuesFrom, but not about the tenant header value", func() {
		source := readerDataSource("prom", "prometheus", "http://gateway")
		source.Spec.Datasource.SecureJSONData = json.RawMessage(`{"httpHeaderValue1":"placeholder","httpHeaderValue2":"Bearer ${token}"}`)
		source.Spec.ValuesFrom = append(source.Spec.ValuesFrom, grafanav1beta1.ValueFrom{
			TargetPath: "secureJsonData.basicAuthPassword",
			ValueFrom:  grafanav1beta1.ValueFromSource{SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: "pw"}, Key: "pw"}},
		})
		warnings := tenantReaderWarnings(source)
		Expect(warnings).To(ConsistOf(SatisfyAll(ContainSubstring("basicAuthPassword"), Not(ContainSubstring("httpHeaderValue1")))))
	})

	It("warns about secure values that are not valid JSON", func() {
		source := readerDataSource("prom", "prometheus", "http://gateway")
		source.Spec.Datasource.SecureJSONData = json.RawMessage(`{not json`)
		Expect(tenantReaderWarnings(source)).To(ContainElement(ContainSubstring("not valid JSON")))
	})

	DescribeTable("warns when a gateway data source has no header named Authorization, and names its headers",
		func(dsType, jsonData string, annotations map[string]string, want types.GomegaMatcher) {
			source := readerDataSource("ds", dsType, "http://gateway")
			source.Annotations = annotations
			source.Spec.Datasource.JSONData = json.RawMessage(jsonData)
			source.Spec.Datasource.SecureJSONData = nil
			source.Spec.ValuesFrom = nil
			Expect(tenantReaderWarnings(source)).To(want)
		},
		Entry("misspelled header", "loki", `{"httpHeaderName1":"X-Scope-OrgID","httpHeaderName2":"Authorisation"}`, nil,
			ConsistOf(SatisfyAll(ContainSubstring("no header is named Authorization"), ContainSubstring("headers: Authorisation, X-Scope-OrgID")))),
		Entry("no headers", "prometheus", `{}`, nil, ConsistOf(ContainSubstring("no header is named Authorization"))),
		Entry("Tempo", "tempo", `{"httpHeaderName1":"X-Scope-OrgID"}`, nil, ConsistOf(ContainSubstring("not written"))),
		Entry("Authorization in another case", "loki", `{"httpHeaderName1":"authorization"}`, nil, BeEmpty()),
		Entry("a value Authorization outside the header keys does not count", "loki",
			`{"httpHeaderName1":"X-Scope-OrgID","httpMethod":"Authorization"}`, nil, ConsistOf(ContainSubstring("headers: X-Scope-OrgID)"))),
		Entry("a type no gateway serves", "postgres", `{}`, nil, BeEmpty()),
		Entry("opted out", "loki", `{}`, map[string]string{TenantReaderAnnotationKey: TenantReaderOptOutValue}, BeEmpty()),
		Entry("jsonData that does not parse: reported once, as bad JSON", "loki", `{not json`, nil,
			ConsistOf(ContainSubstring("not valid JSON"))),
	)
})

var _ = Describe("data source URLs in logs and errors", Label("unit"), Label("datasources"), Label("tenantreaders"), func() {
	DescribeTable("redactedURL hides the password",
		func(raw, want string) {
			Expect(redactedURL(raw)).To(Equal(want))
		},
		Entry("password", "http://reader:s3cret@loki:3100/api/logs/v1/a/", "http://reader:xxxxx@loki:3100/api/logs/v1/a/"),
		Entry("no password", "http://loki:3100/x", "http://loki:3100/x"),
		Entry("does not parse: left out, with the password", "http://reader:p%zz@loki", "<URL that does not parse>"),
	)

	It("reports a Loki URL that does not parse without the URL, which can hold a password", func() {
		r := &DatasourcesReconciler{}
		ds, source := headerModel("loki", "http://reader:p%zz@loki:3100/x/", authHeaders, nil)
		err := r.changeTenant(context.TODO(), &extv1alpha1.TenantOrg{Name: "tenant-a", OrgID64: 2}, ds, source, tenantReaderPolicy{})
		Expect(err).To(MatchError(ContainSubstring("the Loki URL does not parse")))
		Expect(err.Error()).NotTo(ContainSubstring("p%zz"))
		Expect(err.Error()).NotTo(ContainSubstring("reader:"))
	})
})
