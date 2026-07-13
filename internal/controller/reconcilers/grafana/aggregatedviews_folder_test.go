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
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// A TRANSIENT failure resolving a dashboard's source folder must NOT silently
// relocate the mirror to the tenant top folder (which reloads viewers' browsers
// and flaps back next cycle). getFolderUID returns a nil error for every
// legitimate "no folder → top folder" case, so a non-nil error is genuinely
// transient and buildDashboardBundleItem must surface it (caller then defers
// cleanup + skips the dashboard this cycle).
var _ = Describe("buildDashboardBundleItem — folder resolution", Label("unit"), Label("aggregator"), func() {
	var scheme *runtime.Scheme

	tenant := &extv1alpha1.TenantOrg{Name: "sos", OrgID64: 11}
	vars := &extv1alpha1.OperatorReconcileVars{Datasources: map[string]string{}}

	newSource := func() *grafanav1beta1.GrafanaDashboard {
		s := &grafanav1beta1.GrafanaDashboard{
			ObjectMeta: metav1.ObjectMeta{Name: "d1", Namespace: "ns"},
			Spec: grafanav1beta1.GrafanaDashboardSpec{
				FolderRef: "team-folder", // FolderUID empty → getFolderUID reads the CR
			},
		}
		s.Spec.JSON = `{"uid":"d1","title":"D","panels":[]}` // promoted from embedded GrafanaContentSpec
		return s
	}
	newBundle := func() *tenantBundle {
		return &tenantBundle{tenant: tenant, topFolderUID: "m-f-sos", sourceFolderToMirror: map[string]string{}, complete: true}
	}

	BeforeEach(func() {
		scheme = runtime.NewScheme()
		Expect(grafanav1beta1.AddToScheme(scheme)).To(Succeed())
	})

	It("surfaces an error (no relocation) on a TRANSIENT folder-read failure", func() {
		fc := crfake.NewClientBuilder().WithScheme(scheme).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, ok := obj.(*grafanav1beta1.GrafanaFolder); ok {
						return fmt.Errorf("simulated transient apiserver error")
					}
					return c.Get(ctx, key, obj, opts...)
				},
			}).Build()
		r := &AggregatedViewsReconciler{client: fc, dbHelper: &DashboardsReconciler{}}

		item, err := r.buildDashboardBundleItem(context.TODO(), newSource(), tenant, vars, newBundle())
		Expect(err).To(HaveOccurred(), "a transient folder read must surface an error, not silently relocate")
		Expect(item).To(BeNil())
	})

	It("still falls back to the top folder (no error) when the folder CR is genuinely absent", func() {
		fc := crfake.NewClientBuilder().WithScheme(scheme).Build() // no GrafanaFolder → Get returns NotFound
		r := &AggregatedViewsReconciler{client: fc, dbHelper: &DashboardsReconciler{}}

		item, err := r.buildDashboardBundleItem(context.TODO(), newSource(), tenant, vars, newBundle())
		Expect(err).NotTo(HaveOccurred())
		Expect(item).NotTo(BeNil())
		Expect(item.req.FolderUID).To(Equal("m-f-sos"), "an absent folder legitimately falls back to the tenant top folder")
	})
})
