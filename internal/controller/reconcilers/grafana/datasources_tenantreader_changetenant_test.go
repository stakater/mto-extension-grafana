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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

var _ = Describe("changeTenant with tenant reader tokens", Label("unit"), Label("datasources"), Label("tenantreaders"), func() {
	org := &extv1alpha1.TenantOrg{Name: "tenant-a", OrgID64: 2}
	on := tenantReaderPolicy{enabled: true, tokens: extv1alpha1.TenantReaderTokens{"tenant-a": "tok-a"}}

	DescribeTable("writes the tenant token into the Authorization header slot",
		func(dsType string) {
			r := &DatasourcesReconciler{}
			ds, source := headerModel(dsType, "http://gateway", authHeaders, map[string]string{"httpHeaderValue2": "Bearer shared-token"})
			Expect(r.changeTenant(context.TODO(), org, ds, source, on)).To(Succeed())
			Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer tok-a"))
			Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "tenant-a"))
		},
		Entry("Loki", "loki"),
		Entry("Mimir (prometheus)", "prometheus"),
		Entry("Tempo", "tempo"),
	)

	It("finds the Authorization header whatever its case", func() {
		r := &DatasourcesReconciler{}
		ds, source := headerModel("loki", "http://gateway/api/logs/v1/x/",
			map[string]string{"httpHeaderName1": "X-Scope-OrgID", "httpHeaderName3": "authorization"}, nil)
		Expect(r.changeTenant(context.TODO(), org, ds, source, on)).To(Succeed())
		Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue3", "Bearer tok-a"))
	})

	It("writes the token into every Authorization slot, so no slot keeps the shared token", func() {
		r := &DatasourcesReconciler{}
		ds, source := headerModel("prometheus", "http://gateway",
			map[string]string{"httpHeaderName1": "X-Scope-OrgID", "httpHeaderName2": "Authorization", "httpHeaderName4": "Authorization"},
			map[string]string{"httpHeaderValue2": "Bearer shared-token", "httpHeaderValue4": "Bearer shared-token"})
		Expect(r.changeTenant(context.TODO(), org, ds, source, on)).To(Succeed())
		Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer tok-a"))
		Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue4", "Bearer tok-a"))
	})

	It("keeps the header from the CR when the feature is off", func() {
		r := &DatasourcesReconciler{}
		ds, source := headerModel("loki", "http://gateway/api/logs/v1/x/", authHeaders, map[string]string{"httpHeaderValue2": "Bearer shared-token"})
		Expect(r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{})).To(Succeed())
		Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer shared-token"))
	})

	It("removes the shared token when the tenant token is not ready, and still adjusts the copy", func() {
		r := &DatasourcesReconciler{}
		ds, source := headerModel("loki", "http://gateway/api/logs/v1/placeholder/", authHeaders, map[string]string{"httpHeaderValue2": "Bearer shared-token"})
		err := r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{enabled: true})
		Expect(errors.Is(err, ErrTenantReaderNotReady)).To(BeTrue(), "got %v", err)
		Expect(errors.Is(err, ErrInvalidTenantDatasource)).To(BeFalse(), "a missing token is not an error in the CR")
		// The key stays with an empty value, so Grafana replaces the stored shared token.
		Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", ""))
		Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "tenant-a"))
		Expect(ds.URL).To(Equal("http://gateway/api/logs/v1/tenant-a/"))
	})

	It("writes a data source without an Authorization header unchanged", func() {
		r := &DatasourcesReconciler{}
		ds, source := headerModel("tempo", "http://tempo:3200", map[string]string{"httpHeaderName1": "X-Scope-OrgID"}, nil)
		Expect(r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{enabled: true})).To(Succeed())
		Expect(ds.SecureJsonData).To(Equal(map[string]string{"httpHeaderValue1": "tenant-a"}))
		Expect(ds.URL).To(Equal("http://tempo:3200"))
	})

	It("keeps the shared token for an opted-out data source", func() {
		r := &DatasourcesReconciler{}
		ds, source := headerModel("prometheus", "https://external-mimir", authHeaders, map[string]string{"httpHeaderValue2": "Bearer external-key"})
		source.Annotations = map[string]string{TenantReaderAnnotationKey: TenantReaderOptOutValue}
		Expect(r.changeTenant(context.TODO(), org, ds, source, tenantReaderPolicy{enabled: true})).To(Succeed())
		Expect(ds.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer external-key"))
	})

	DescribeTable("opt-out annotation values",
		func(value string, optedOut bool) {
			source := &grafanav1beta1.GrafanaDatasource{ObjectMeta: metav1.ObjectMeta{
				Annotations: map[string]string{TenantReaderAnnotationKey: value},
			}}
			Expect(tenantReaderOptedOut(source)).To(Equal(optedOut))
		},
		Entry("disabled", "disabled", true),
		Entry("false", "false", true),
		Entry("off", "off", true),
		Entry("case and spaces", " Disabled ", true),
		Entry("enabled", "enabled", false),
		Entry("true", "true", false),
		Entry("unknown value keeps the reader on", "nope", false),
	)

	DescribeTable("Tempo gateway URL",
		func(reader tenantReaderPolicy, url, want string) {
			r := &DatasourcesReconciler{}
			ds, source := headerModel("tempo", url, authHeaders, nil)
			Expect(r.changeTenant(context.TODO(), org, ds, source, reader)).To(Succeed())
			Expect(ds.URL).To(Equal(want))
		},
		Entry("puts the tenant into the gateway path when on",
			on, "https://tempo-gateway:8080/api/traces/v1/placeholder/tempo", "https://tempo-gateway:8080/api/traces/v1/tenant-a/tempo"),
		Entry("leaves the gateway path unchanged when off",
			tenantReaderPolicy{}, "https://tempo-gateway:8080/api/traces/v1/placeholder/tempo", "https://tempo-gateway:8080/api/traces/v1/placeholder/tempo"),
		Entry("leaves a direct Tempo URL unchanged when on",
			on, "http://tempo-tempo.tempo.svc:3200", "http://tempo-tempo.tempo.svc:3200"),
		// The warnings report the bad URL; the token logic must still run.
		Entry("leaves a URL that does not parse unchanged when on",
			on, "http://[::1/api/traces/v1/x/tempo", "http://[::1/api/traces/v1/x/tempo"),
	)
})
