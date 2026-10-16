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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/simplejson"
)

const (
	readerDSNamespace   = "grafana"
	sharedTokenSecret   = "shared-reader"
	sharedTokenValue    = "shared-token"
	sharedTokenTemplate = "Bearer ${token}"
)

// readerDataSource is a GrafanaDatasource like the docs show: X-Scope-OrgID
// in header slot 1, the shared token in the Authorization header in slot 2.
func readerDataSource(name, dsType, url string) *grafanav1beta1.GrafanaDatasource {
	ds := &grafanav1beta1.GrafanaDatasource{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: readerDSNamespace},
		Spec: grafanav1beta1.GrafanaDatasourceSpec{
			GrafanaCommonSpec: grafanav1beta1.GrafanaCommonSpec{
				AllowCrossNamespaceImport: true,
				InstanceSelector:          &metav1.LabelSelector{},
			},
			Datasource: &grafanav1beta1.GrafanaDatasourceInternal{
				UID:            name + "-uid",
				Name:           name,
				Type:           dsType,
				URL:            url,
				JSONData:       json.RawMessage(`{"httpHeaderName1":"X-Scope-OrgID","httpHeaderName2":"Authorization"}`),
				SecureJSONData: json.RawMessage(`{"httpHeaderValue2":"` + sharedTokenTemplate + `"}`),
			},
			ValuesFrom: []grafanav1beta1.ValueFrom{{
				TargetPath: "secureJsonData.httpHeaderValue2",
				ValueFrom: grafanav1beta1.ValueFromSource{SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: sharedTokenSecret},
					Key:                  "token",
				}},
			}},
		},
	}
	ds.Status.Conditions = []metav1.Condition{{
		Type: "DatasourceSynchronized", Status: metav1.ConditionTrue, Reason: "Synced", LastTransitionTime: metav1.Now(),
	}}
	return ds
}

func sharedTokenSecretObject() *corev1.Secret {
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: sharedTokenSecret, Namespace: readerDSNamespace},
		Data:       map[string][]byte{"token": []byte(sharedTokenValue)},
	}
}

func readerGrafanaCR(enabled bool) *extv1alpha1.Grafana {
	return &extv1alpha1.Grafana{Spec: extv1alpha1.GrafanaSpec{
		Server:        extv1alpha1.ServerSpec{Name: "grafana", Namespace: readerDSNamespace},
		TenantReaders: &extv1alpha1.TenantReadersSpec{Enabled: enabled},
	}}
}

func readerDSScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	Expect(corev1.AddToScheme(s)).To(Succeed())
	Expect(grafanav1beta1.AddToScheme(s)).To(Succeed())
	return s
}

// headerModel is a built data source model as changeTenant receives it.
func headerModel(dsType, url string, headers map[string]string, secure map[string]string) (*api.GrafanaDataSource, *grafanav1beta1.GrafanaDatasource) {
	jd := simplejson.New()
	for k, v := range headers {
		jd.Set(k, v)
	}
	sec := map[string]string{}
	for k, v := range secure {
		sec[k] = v
	}
	model := &api.GrafanaDataSource{UID: "base-uid", Type: dsType, URL: url, JsonData: jd, SecureJsonData: sec}
	source := &grafanav1beta1.GrafanaDatasource{
		ObjectMeta: metav1.ObjectMeta{Name: "ds"},
		Spec:       grafanav1beta1.GrafanaDatasourceSpec{Datasource: &grafanav1beta1.GrafanaDatasourceInternal{UID: "base-uid", Type: dsType}},
	}
	return model, source
}

var authHeaders = map[string]string{"httpHeaderName1": "X-Scope-OrgID", "httpHeaderName2": "Authorization"}

// capturingDSClient records every data source the reconciler upserts.
type capturingDSClient struct {
	*datasourceMockClient
	upserted map[int64][]*api.GrafanaDataSource
}

func newCapturingDSClient() *capturingDSClient {
	return &capturingDSClient{datasourceMockClient: newDatasourceMockClient(), upserted: map[int64][]*api.GrafanaDataSource{}}
}

func (m *capturingDSClient) UpsertDatasourceInOrg(ctx context.Context, orgID int64, uid string, payload any) (*api.GrafanaDataSourceResponse, error) {
	if ds, ok := payload.(*api.GrafanaDataSource); ok {
		m.upserted[orgID] = append(m.upserted[orgID], ds)
	}
	return m.datasourceMockClient.UpsertDatasourceInOrg(ctx, orgID, uid, payload)
}

var _ = Describe("building a data source model with tenant readers", Label("unit"), Label("datasources"), Label("tenantreaders"), func() {
	ctx := context.TODO()

	It("does not read the shared-token Secret when the feature is on", func() {
		reader := &countingSecretReader{data: map[string][]byte{"token": []byte(sharedTokenValue)}}
		r := &DatasourcesReconciler{apiReader: reader}
		model, err := r.modelFor(ctx, tenantReaderPolicyFor(readerGrafanaCR(true), nil), readerDataSource("loki", "loki", "http://gateway/api/logs/v1/x/"))
		Expect(err).NotTo(HaveOccurred())
		Expect(reader.gets).To(BeZero())
		Expect(model.SecureJsonData["httpHeaderValue2"]).NotTo(ContainSubstring(sharedTokenValue))
	})

	It("still applies other valuesFrom entries when the feature is on", func() {
		source := readerDataSource("loki", "loki", "http://gateway/api/logs/v1/${host}/")
		source.Spec.ValuesFrom = append(source.Spec.ValuesFrom, grafanav1beta1.ValueFrom{
			TargetPath: "url",
			ValueFrom: grafanav1beta1.ValueFromSource{ConfigMapKeyRef: &corev1.ConfigMapKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "endpoints"}, Key: "host",
			}},
		})
		cm := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: "endpoints", Namespace: readerDSNamespace}, Data: map[string]string{"host": "x"}}
		k8s := crfake.NewClientBuilder().WithScheme(readerDSScheme()).WithObjects(cm).Build()
		r := &DatasourcesReconciler{client: k8s, apiReader: k8s}
		model, err := r.modelFor(ctx, tenantReaderPolicyFor(readerGrafanaCR(true), nil), source)
		Expect(err).NotTo(HaveOccurred())
		Expect(model.URL).To(Equal("http://gateway/api/logs/v1/x/"))
	})

	It("still fails on a missing shared-token Secret when the feature is off", func() {
		r := &DatasourcesReconciler{apiReader: crfake.NewClientBuilder().WithScheme(readerDSScheme()).Build()}
		_, err := r.modelFor(ctx, tenantReaderPolicyFor(readerGrafanaCR(false), nil), readerDataSource("loki", "loki", "http://gateway/api/logs/v1/x/"))
		Expect(err).To(HaveOccurred())
	})

	It("still reads the shared token for an opted-out data source", func() {
		source := readerDataSource("loki", "loki", "http://gateway/api/logs/v1/x/")
		source.Annotations = map[string]string{TenantReaderAnnotationKey: TenantReaderOptOutValue}
		r := &DatasourcesReconciler{apiReader: crfake.NewClientBuilder().WithScheme(readerDSScheme()).WithObjects(sharedTokenSecretObject()).Build()}
		model, err := r.modelFor(ctx, tenantReaderPolicyFor(readerGrafanaCR(true), nil), source)
		Expect(err).NotTo(HaveOccurred())
		Expect(model.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer "+sharedTokenValue))
	})
})

var _ = Describe("Datasources stage with tenant readers", Label("unit"), Label("datasources"), Label("tenantreaders"), func() {
	var (
		mock *capturingDSClient
		orgs []*extv1alpha1.TenantOrg
	)

	BeforeEach(func() {
		mock = newCapturingDSClient()
		cachedApiClient = mock
		DeferCleanup(ResetApiClientCache)
		orgs = []*extv1alpha1.TenantOrg{
			extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive),
			extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive),
		}
	})

	run := func(cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, objs ...client.Object) (metav1.ConditionStatus, error) {
		k8s := crfake.NewClientBuilder().WithScheme(readerDSScheme()).WithObjects(objs...).
			WithStatusSubresource(&grafanav1beta1.GrafanaDatasource{}).Build()
		r := &DatasourcesReconciler{client: k8s, apiReader: k8s}
		vars.Organisations = orgs
		return r.Reconcile(context.TODO(), cr, vars, nil, ctrl.Request{})
	}

	authValue := func(orgID int64) string {
		GinkgoHelper()
		Expect(mock.upserted[orgID]).To(HaveLen(1))
		return mock.upserted[orgID][0].SecureJsonData["httpHeaderValue2"]
	}

	It("writes the shared token into every tenant org when the feature is off", func() {
		status, err := run(readerGrafanaCR(false), &extv1alpha1.OperatorReconcileVars{},
			readerDataSource("loki", "loki", "http://gateway/api/logs/v1/x/"), sharedTokenSecretObject())
		Expect(err).NotTo(HaveOccurred())
		Expect(status).To(Equal(metav1.ConditionTrue))
		Expect(authValue(2)).To(Equal("Bearer " + sharedTokenValue))
		Expect(authValue(3)).To(Equal("Bearer " + sharedTokenValue))
	})

	It("writes each tenant's own token, and writes a tenant without a token with no token at all", func() {
		vars := &extv1alpha1.OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		status, err := run(readerGrafanaCR(true), vars,
			readerDataSource("loki", "loki", "http://gateway/api/logs/v1/x/"), sharedTokenSecretObject())
		Expect(err).NotTo(HaveOccurred())
		Expect(status).To(Equal(metav1.ConditionTrue))

		Expect(authValue(2)).To(Equal("Bearer tok-a"))
		// The copy in tenant-b's org may still hold the shared token from before
		// the setting was on. Writing it with an empty value removes that token.
		Expect(authValue(3)).To(BeEmpty())
		// The TenantReaders stage records the cause; a second record here would
		// overwrite another error of the same org.
		Expect(vars.TenantErrors).NotTo(HaveKey("tenant-b"))
	})

	It("keeps another error of an org that also has no token", func() {
		invalid := readerDataSource("bad", "prometheus", "http://gateway")
		invalid.Spec.Datasource.JSONData = json.RawMessage(`{"httpHeaderName2":"Authorization"}`) // no X-Scope-OrgID
		vars := &extv1alpha1.OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		_, err := run(readerGrafanaCR(true), vars, invalid, readerDataSource("prom", "prometheus", "http://gateway"))
		Expect(err).NotTo(HaveOccurred())
		Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-b", ContainSubstring("tenant header not found")))
	})

	It("does not stop the pipeline when no tenant has a token", func() {
		vars := &extv1alpha1.OperatorReconcileVars{}
		status, err := run(readerGrafanaCR(true), vars, readerDataSource("prom", "prometheus", "http://gateway"))
		Expect(err).NotTo(HaveOccurred(), "a stage error would stop Dashboards and AggregatedViews")
		Expect(status).To(Equal(metav1.ConditionTrue))
		Expect(authValue(2)).To(BeEmpty())
		Expect(authValue(3)).To(BeEmpty())
	})

	It("does not stop the pipeline for one Grafana error when no tenant has a token", func() {
		mock.upsertError[deriveTenantDatasourceUID("prom-uid", "tenant-b")] = errors.New("grafana: 502 bad gateway")
		DeferCleanup(func() { delete(mock.upsertError, deriveTenantDatasourceUID("prom-uid", "tenant-b")) })
		vars := &extv1alpha1.OperatorReconcileVars{}
		status, err := run(readerGrafanaCR(true), vars, readerDataSource("prom", "prometheus", "http://gateway"))
		Expect(err).NotTo(HaveOccurred(), "tenant-a was written; one failed write must not stop Dashboards and AggregatedViews")
		Expect(status).To(Equal(metav1.ConditionTrue))
		Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-b", ContainSubstring("502")))
	})

	It("writes a Tempo copy whose URL does not parse with the tenant token, and warns", func() {
		// Skipping the copy would keep a stored shared token in the org.
		vars := &extv1alpha1.OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		vars.SetTenantReaderToken("tenant-b", "tok-b")
		status, err := run(readerGrafanaCR(true), vars, readerDataSource("tempo", datasourceTypeTempo, "http://[::1"))
		Expect(err).NotTo(HaveOccurred())
		Expect(status).To(Equal(metav1.ConditionTrue))
		Expect(authValue(2)).To(Equal("Bearer tok-a"))
		Expect(vars.TenantReaderWarnings).To(ContainElement(SatisfyAll(ContainSubstring("grafana/tempo"), ContainSubstring("does not parse"))))
	})

	It("reports an unknown opt-out value in the status", func() {
		source := readerDataSource("prom", "prometheus", "http://gateway")
		source.Annotations = map[string]string{TenantReaderAnnotationKey: "disable"}
		vars := &extv1alpha1.OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		vars.SetTenantReaderToken("tenant-b", "tok-b")
		_, err := run(readerGrafanaCR(true), vars, source)
		Expect(err).NotTo(HaveOccurred())
		Expect(vars.TenantReaderWarnings).To(ContainElement(SatisfyAll(
			HavePrefix("GrafanaDatasource grafana/prom: "), ContainSubstring(`unknown value "disable"`))))
		// A warning is not a tenant error: a CR named like a tenant must not mark it Failed.
		Expect(vars.TenantErrors).To(BeEmpty())
	})

	It("reports other secure values that every tenant org gets, without their values", func() {
		source := readerDataSource("prom", "prometheus", "http://gateway")
		source.Spec.Datasource.BasicAuth = ptr.To(true)
		source.Spec.Datasource.JSONData = json.RawMessage(`{"httpHeaderName1":"X-Scope-OrgID","httpHeaderName2":"Authorization","httpHeaderName3":"X-Api-Key"}`)
		source.Spec.Datasource.SecureJSONData = json.RawMessage(`{"httpHeaderValue2":"Bearer ${token}","httpHeaderValue3":"api-key-value","basicAuthPassword":"pw-value","tlsClientKey":"key-value"}`)
		vars := &extv1alpha1.OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		vars.SetTenantReaderToken("tenant-b", "tok-b")
		_, err := run(readerGrafanaCR(true), vars, source)
		Expect(err).NotTo(HaveOccurred())
		Expect(vars.TenantErrors).To(BeEmpty())
		Expect(vars.TenantReaderWarnings).To(HaveLen(1))
		msg := vars.TenantReaderWarnings[0]
		Expect(msg).To(ContainSubstring("basicAuthPassword"))
		Expect(msg).To(ContainSubstring("httpHeaderValue3 (X-Api-Key)"))
		for _, secret := range []string{"api-key-value", "pw-value", "key-value"} {
			Expect(msg).NotTo(ContainSubstring(secret))
		}
		Expect(msg).NotTo(ContainSubstring("tlsClientKey"), "TLS keys secure the connection; the gateway authorizes by the token")
		Expect(msg).NotTo(ContainSubstring("httpHeaderValue2"), "the tenant token replaces the Authorization value")
	})

	DescribeTable("reports nothing for a data source with only the tenant header and the token",
		func(cr *extv1alpha1.Grafana, annotations map[string]string) {
			source := readerDataSource("prom", "prometheus", "http://gateway")
			source.Annotations = annotations
			vars := &extv1alpha1.OperatorReconcileVars{}
			vars.SetTenantReaderToken("tenant-a", "tok-a")
			vars.SetTenantReaderToken("tenant-b", "tok-b")
			_, err := run(cr, vars, source, sharedTokenSecretObject())
			Expect(err).NotTo(HaveOccurred())
			Expect(vars.TenantReaderWarningsChecked).To(BeTrue(), "an empty list must clear old warnings")
			Expect(vars.TenantReaderWarnings).To(BeEmpty())
			Expect(vars.TenantErrors).To(BeEmpty())
		},
		Entry("feature on", readerGrafanaCR(true), nil),
		Entry("feature off", readerGrafanaCR(false), map[string]string{TenantReaderAnnotationKey: "typo"}),
	)

	It("reports an opted-out data source, whose token from the CR every tenant org gets", func() {
		source := readerDataSource("prom", "prometheus", "http://gateway")
		source.Annotations = map[string]string{TenantReaderAnnotationKey: TenantReaderOptOutValue}
		vars := &extv1alpha1.OperatorReconcileVars{}
		_, err := run(readerGrafanaCR(true), vars, source, sharedTokenSecretObject())
		Expect(err).NotTo(HaveOccurred())
		Expect(authValue(2)).To(Equal("Bearer "+sharedTokenValue), "the opt-out keeps the token from the CR")
		Expect(vars.TenantReaderWarnings).To(ConsistOf(SatisfyAll(
			HavePrefix("GrafanaDatasource grafana/prom: opted out of tenant readers"),
			ContainSubstring("httpHeaderValue2 (Authorization)"),
			Not(ContainSubstring(sharedTokenValue)),
		)))
	})

	It("gives an opted-out Tempo data source no union warning: its union keeps the token from the CR", func() {
		cr := readerGrafanaCR(true)
		cr.Spec.AggregatedViews = &extv1alpha1.AggregatedViewsSpec{Enabled: true, UnionTraceDatasource: &extv1alpha1.UnionTraceDatasourceSpec{Enabled: true}}
		source := readerDataSource("tempo", datasourceTypeTempo, "https://gw:8080/api/traces/v1/x/tempo")
		source.Annotations = map[string]string{TenantReaderAnnotationKey: TenantReaderOptOutValue}
		vars := &extv1alpha1.OperatorReconcileVars{}
		_, err := run(cr, vars, source, sharedTokenSecretObject())
		Expect(err).NotTo(HaveOccurred())
		Expect(vars.TenantReaderWarnings).To(ConsistOf(ContainSubstring("opted out of tenant readers")))
	})

	It("checks the Tempo URL after valuesFrom, which can set it", func() {
		cr := readerGrafanaCR(true)
		cr.Spec.AggregatedViews = &extv1alpha1.AggregatedViewsSpec{Enabled: true, UnionTraceDatasource: &extv1alpha1.UnionTraceDatasourceSpec{Enabled: true}}
		source := readerDataSource("tempo", datasourceTypeTempo, "${tempoURL}")
		source.Spec.ValuesFrom = []grafanav1beta1.ValueFrom{{
			TargetPath: "url",
			ValueFrom: grafanav1beta1.ValueFromSource{SecretKeyRef: &corev1.SecretKeySelector{
				LocalObjectReference: corev1.LocalObjectReference{Name: "tempo-url"}, Key: "tempoURL",
			}},
		}}
		urlSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: "tempo-url", Namespace: readerDSNamespace},
			Data:       map[string][]byte{"tempoURL": []byte("https://gw:8080/api/traces/v1/x/tempo")},
		}
		vars := &extv1alpha1.OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		vars.SetTenantReaderToken("tenant-b", "tok-b")
		_, err := run(cr, vars, source, urlSecret)
		Expect(err).NotTo(HaveOccurred())
		// Once, although two orgs get a copy.
		Expect(vars.TenantReaderWarnings).To(ConsistOf(SatisfyAll(
			HavePrefix("GrafanaDatasource grafana/tempo: "), ContainSubstring("trace union"))))
	})

	It("syncs after rollout step 4: no shared-token valuesFrom, no shared value, no shared-token Secret", func() {
		source := readerDataSource("prom", "prometheus", "http://gateway")
		source.Spec.ValuesFrom = nil
		source.Spec.Datasource.SecureJSONData = nil
		vars := &extv1alpha1.OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		vars.SetTenantReaderToken("tenant-b", "tok-b")
		status, err := run(readerGrafanaCR(true), vars, source)
		Expect(err).NotTo(HaveOccurred())
		Expect(status).To(Equal(metav1.ConditionTrue))
		Expect(authValue(2)).To(Equal("Bearer tok-a"))
		Expect(authValue(3)).To(Equal("Bearer tok-b"))
		Expect(vars.TenantErrors).To(BeEmpty())
	})

	It("skips a data source that the Grafana Operator marks not synchronized, for example after its valuesFrom Secret is gone", func() {
		// The reason rollout step 4 removes the valuesFrom entry before the Secret.
		source := readerDataSource("prom", "prometheus", "http://gateway")
		source.Status.Conditions = []metav1.Condition{{
			Type: "DatasourceSynchronized", Status: metav1.ConditionFalse, Reason: "InvalidSpec", LastTransitionTime: metav1.Now(),
		}}
		vars := &extv1alpha1.OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		_, err := run(readerGrafanaCR(true), vars, source)
		Expect(err).NotTo(HaveOccurred())
		Expect(mock.upserted[2]).To(BeEmpty(), "the copies keep their current values")
	})
})
