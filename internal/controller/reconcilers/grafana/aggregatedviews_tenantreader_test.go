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

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// recordingMirrorClient records the data sources pushed into a view org.
type recordingMirrorClient struct {
	*commonMockClient
	upserted []string
	payloads map[string]*api.GrafanaDataSource
}

func (m *recordingMirrorClient) UpsertDatasourceInOrg(_ context.Context, _ int64, uid string, payload any) (*api.GrafanaDataSourceResponse, error) {
	m.upserted = append(m.upserted, uid)
	if ds, ok := payload.(*api.GrafanaDataSource); ok {
		if m.payloads == nil {
			m.payloads = map[string]*api.GrafanaDataSource{}
		}
		m.payloads[uid] = ds
	}
	return &api.GrafanaDataSourceResponse{}, nil
}

var _ = Describe("aggregated views with tenant reader tokens", Label("unit"), Label("aggregator"), Label("tenantreaders"), func() {
	var tenants []*extv1alpha1.TenantOrg

	BeforeEach(func() {
		tenants = []*extv1alpha1.TenantOrg{{Name: "tenant-a", OrgID64: 11}, {Name: "tenant-b", OrgID64: 12}}
	})

	newReconciler := func(objs ...client.Object) *AggregatedViewsReconciler {
		reader := crfake.NewClientBuilder().WithScheme(readerDSScheme()).WithObjects(objs...).Build()
		return &AggregatedViewsReconciler{
			apiClient: newCommonMockClient(),
			dsHelper:  &DatasourcesReconciler{apiReader: reader},
		}
	}

	Context("mirrors", func() {
		It("gives each mirror its own tenant's token, and a mirror without a token gets no token at all", func() {
			r := newReconciler()
			vars := &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}
			vars.SetTenantReaderToken("tenant-a", "tok-a")

			bundles, errs := r.buildTenantBundles(context.TODO(), readerGrafanaCR(true), vars, tenants,
				[]*grafanav1beta1.GrafanaDatasource{readerDataSource("loki", "loki", "http://gateway/api/logs/v1/x/")}, nil, "")

			a := bundles["tenant-a"]
			Expect(a.complete).To(BeTrue())
			Expect(a.datasources).To(HaveLen(1))
			Expect(a.datasources[0].SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer tok-a"))
			Expect(a.datasources[0].SecureJsonData).To(HaveKeyWithValue("httpHeaderValue1", "tenant-a"))
			Expect(a.readerErrs).To(BeEmpty())

			b := bundles["tenant-b"]
			// The mirror is pushed with an empty value, so a shared token stored
			// from before the setting was on leaves the view.
			Expect(b.datasources).To(HaveLen(1))
			Expect(b.datasources[0].UID).To(Equal(deriveMirrorUID("tenant-b", "loki-uid")))
			Expect(b.datasources[0].SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", ""))
			// A reader that stays broken must not stop orphan cleanup, and so mirror
			// revocation, for every user who holds this tenant.
			Expect(b.complete).To(BeTrue())
			Expect(b.readerErrs).To(HaveLen(1))
			Expect(errors.Is(b.readerErrs[0], ErrTenantReaderNotReady)).To(BeTrue())
			Expect(errors.Is(errors.Join(errs...), ErrTenantReaderNotReady)).To(BeTrue())
		})

		It("reports a mirror without a token in the user's status", func() {
			mock := &recordingMirrorClient{commonMockClient: newCommonMockClient()}
			r := &AggregatedViewsReconciler{
				apiClient: mock,
				dbHelper:  &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			}
			readerErr := fmt.Errorf("phase1 tenant tenant-b: %w", ErrTenantReaderNotReady)
			bundle := &tenantBundle{
				tenant:               tenants[1],
				topFolderUID:         deriveMirrorFolderUID("tenant-b"),
				sourceFolderToMirror: map[string]string{},
				complete:             true,
				readerErrs:           []error{readerErr},
			}

			bundle.readerErrs = append(bundle.readerErrs, fmt.Errorf("phase1 tenant tenant-b ds 2: %w", ErrTenantReaderNotReady))

			_, _, _, pushErrs := r.pushAllBundles(context.TODO(), "ns/cr", 99, []*tenantBundle{bundle})
			// reconcileOneUser turns any push error into PartialMirror with the message.
			// One line per tenant: a line per data source would grow the status
			// with every tenant and data source of the user.
			Expect(pushErrs).To(ConsistOf(SatisfyAll(
				MatchError(ErrTenantReaderNotReady),
				MatchError(ContainSubstring("tenant tenant-b: 2 mirror data source(s) written without a token")),
			)))
		})

		DescribeTable("keeps every cause in the user's status, so a tenant without a token does not hide skipped cleanup",
			func(pushErrs []error, trustworthy, protectShared bool, want []string) {
				incomplete := &tenantBundle{tenant: tenants[0], buildErrs: []error{errors.New("list dashboards: 502")}}
				shared := map[string]*sharedBundle{"alice": {buildErrs: []error{errors.New("search: 503")}}}
				phase, msg := viewPhase(pushErrs, trustworthy, []*tenantBundle{incomplete}, protectShared, shared)
				if len(want) == 0 {
					Expect(phase).To(Equal(extv1alpha1.AggregatedViewPhaseActive))
					Expect(msg).To(BeEmpty())
					return
				}
				Expect(phase).To(Equal(extv1alpha1.AggregatedViewPhasePartialMirror))
				for _, part := range want {
					Expect(msg).To(ContainSubstring(part))
				}
			},
			Entry("nothing wrong", nil, true, false, nil),
			Entry("a tenant without a token and an incomplete read",
				[]error{fmt.Errorf("tenant-b: %w", ErrTenantReaderNotReady)}, false, false,
				[]string{ErrTenantReaderNotReady.Error(), "cleanup skipped", "list dashboards: 502"}),
			Entry("a tenant without a token and incomplete shared discovery",
				[]error{fmt.Errorf("tenant-b: %w", ErrTenantReaderNotReady)}, true, true,
				[]string{ErrTenantReaderNotReady.Error(), "copy cleanup deferred", "search: 503"}),
			Entry("an incomplete read alone", nil, false, false, []string{"cleanup skipped"}),
		)

		It("keeps the user's error short, whatever the number of causes", func() {
			pushErrs := make([]error, 0, 300)
			for i := range 300 {
				pushErrs = append(pushErrs, fmt.Errorf("tenant tenant-%03d: 3 mirror data source(s) written without a token: %w", i, ErrTenantReaderNotReady))
			}
			phase, msg := viewPhase(pushErrs, true, nil, false, nil)
			Expect(phase).To(Equal(extv1alpha1.AggregatedViewPhasePartialMirror))
			Expect(len(msg)).To(BeNumerically("<=", maxViewErrorLength))
			Expect(msg).To(HavePrefix("tenant tenant-000"))
			Expect(msg).To(HaveSuffix(utils.TruncatedNote))
		})

		It("still pushes the mirror of a tenant without a token, with an empty Authorization value", func() {
			// Skipping it would leave a stored shared token in every view org.
			vars := &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}
			vars.SetTenantReaderToken("tenant-a", "tok-a")
			bundles, _ := newReconciler().buildTenantBundles(context.TODO(), readerGrafanaCR(true), vars, tenants,
				[]*grafanav1beta1.GrafanaDatasource{readerDataSource("loki", "loki", "http://gateway/api/logs/v1/x/")}, nil, "")
			b := bundles["tenant-b"]
			Expect(b.readerErrs).NotTo(BeEmpty())

			mock := &recordingMirrorClient{commonMockClient: newCommonMockClient()}
			r := &AggregatedViewsReconciler{
				apiClient: mock,
				dbHelper:  &DashboardsReconciler{apiClient: mock, hashCache: map[string]string{}},
			}
			_, _, _, pushErrs := r.pushAllBundles(context.TODO(), "ns/cr", 99, []*tenantBundle{b})
			Expect(pushErrs).To(ContainElement(MatchError(ErrTenantReaderNotReady)))
			mirror := deriveMirrorUID("tenant-b", "loki-uid")
			Expect(mock.upserted).To(ContainElement(mirror))
			Expect(mock.payloads[mirror].SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", ""))
		})

		It("keeps the shared token in mirrors when the feature is off", func() {
			r := newReconciler(sharedTokenSecretObject())
			vars := &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}

			bundles, errs := r.buildTenantBundles(context.TODO(), readerGrafanaCR(false), vars, tenants,
				[]*grafanav1beta1.GrafanaDatasource{readerDataSource("loki", "loki", "http://gateway/api/logs/v1/x/")}, nil, "")
			Expect(errs).To(BeEmpty())
			for _, t := range tenants {
				Expect(bundles[t.Name].datasources[0].SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer "+sharedTokenValue))
			}
		})
	})

	Context("trace union", func() {
		tempo := func() *grafanav1beta1.GrafanaDatasource {
			return readerDataSource("tempo", datasourceTypeTempo, "http://tempo-tempo.tempo.svc:3200")
		}

		It("carries no token when the feature is on, and builds without the shared-token Secret", func() {
			r := newReconciler()
			tmpls := r.buildUnionTraceTemplates(context.TODO(), readerGrafanaCR(true), tenants, []*grafanav1beta1.GrafanaDatasource{tempo()})
			Expect(tmpls).To(HaveLen(1))
			Expect(tmpls[0].model).NotTo(BeNil(), "a missing shared-token Secret must not turn the union into protect-only")
			// The key stays, with an empty value, so Grafana replaces the stored
			// shared token instead of keeping it.
			Expect(tmpls[0].model.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", ""))
			Expect(tmpls[0].model.URL).To(Equal("http://tempo-tempo.tempo.svc:3200"))
		})

		It("is unchanged when the feature is off", func() {
			r := newReconciler(sharedTokenSecretObject())
			tmpls := r.buildUnionTraceTemplates(context.TODO(), readerGrafanaCR(false), tenants, []*grafanav1beta1.GrafanaDatasource{tempo()})
			Expect(tmpls).To(HaveLen(1))
			Expect(tmpls[0].model.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer "+sharedTokenValue))
		})

		It("keeps the shared token for an opted-out Tempo data source", func() {
			r := newReconciler(sharedTokenSecretObject())
			source := tempo()
			source.Annotations = map[string]string{TenantReaderAnnotationKey: TenantReaderOptOutValue}
			tmpls := r.buildUnionTraceTemplates(context.TODO(), readerGrafanaCR(true), tenants, []*grafanav1beta1.GrafanaDatasource{source})
			Expect(tmpls).To(HaveLen(1))
			Expect(tmpls[0].model.SecureJsonData).To(HaveKeyWithValue("httpHeaderValue2", "Bearer "+sharedTokenValue))
		})
	})
})
