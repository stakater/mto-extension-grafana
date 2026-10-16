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
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
)

// Objects that change under the stage, and reads that must not go through the
// manager cache.
var _ = Describe("TenantReaders stage when the reader objects change under it", Label("unit"), Label("tenantreaders"), func() {
	var (
		ctx context.Context
		k8s client.Client
	)

	BeforeEach(func() {
		ctx = context.TODO()
		k8s = newReaderTestClient()
	})

	// reconcileWithTokens runs against a client that fills new token Secrets.
	reconcileWithTokens := func(cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) (metav1.ConditionStatus, error) {
		r := newReaderTestReconciler(instantTokenClient{Client: k8s}, readerTestNamespace)
		r.tokenWait, r.tokenPoll = time.Second, time.Millisecond
		return r.Reconcile(ctx, cr, vars, nil, ctrl.Request{})
	}

	It("says that a replaced token Secret is still being deleted, not that a hand-made Secret holds the name", func() {
		wrong := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: tenantReaderSecretName("tenant-a"), Namespace: readerTestNamespace, Labels: map[string]string{
				"app.kubernetes.io/managed-by": "mto-extension-grafana", "app.kubernetes.io/component": "tenant-reader",
			}},
			Type: corev1.SecretTypeOpaque,
		}
		Expect(k8s.Create(ctx, wrong)).To(Succeed())
		// A finalizer keeps the deleted Secret: the create that follows fails.
		finalizer := interceptor.NewClient(k8s.(client.WithWatch), interceptor.Funcs{
			Delete: func(context.Context, client.WithWatch, client.Object, ...client.DeleteOption) error { return nil },
		})
		vars := &extv1alpha1.OperatorReconcileVars{}
		_, err := newReaderTestReconciler(finalizer, readerTestNamespace).Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
		Expect(err).NotTo(HaveOccurred())
		Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-a"))
		Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", And(
			ContainSubstring("is still being deleted"), Not(ContainSubstring("without the tenant-reader labels")))))
	})

	It("gives no token when the Secret it waits for is replaced by one of another ServiceAccount", func() {
		swapped := interceptor.NewClient(k8s.(client.WithWatch), interceptor.Funcs{
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				if err := c.Get(ctx, key, obj, opts...); err != nil {
					return err
				}
				if secret, ok := obj.(*corev1.Secret); ok {
					secret.Annotations[corev1.ServiceAccountNameKey] = tenantReaderServiceAccountName("tenant-b")
					secret.Data = map[string][]byte{corev1.ServiceAccountTokenKey: []byte("tok-of-b")}
				}
				return nil
			},
		})
		r := newReaderTestReconciler(swapped, readerTestNamespace)
		r.tokenWait, r.tokenPoll = time.Second, time.Millisecond
		vars := &extv1alpha1.OperatorReconcileVars{}
		_, err := r.Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
		Expect(err).NotTo(HaveOccurred())
		Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-a"), "tenant-b's token must never reach tenant-a")
		Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", ContainSubstring("changed while the operator waited")))
	})

	It("reads the reader objects through the API reader: the manager cache holds no token Secret", func() {
		_, err := reconcileWithTokens(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
		Expect(err).NotTo(HaveOccurred())

		// Like the manager cache: it holds only SSO Secrets, so it sees no token
		// Secret, and it may not see a ServiceAccount that was just created.
		creates := 0
		cache := interceptor.NewClient(k8s.(client.WithWatch), interceptor.Funcs{
			List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
				switch list.(type) {
				case *corev1.SecretList, *corev1.ServiceAccountList:
					return nil
				}
				return c.List(ctx, list, opts...)
			},
			Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
				switch obj.(type) {
				case *corev1.Secret, *corev1.ServiceAccount:
					return apierrors.NewNotFound(corev1.Resource("secrets"), key.Name)
				}
				return c.Get(ctx, key, obj, opts...)
			},
			Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
				creates++
				return c.Create(ctx, obj, opts...)
			},
		})
		r, ok := NewTenantReadersReconciler(reconcilers.ReconcilerDeps{
			Client: cache, APIReader: k8s, OperatorNamespace: readerTestNamespace,
		}).(*TenantReadersReconciler)
		Expect(ok).To(BeTrue())
		vars := &extv1alpha1.OperatorReconcileVars{}
		status, err := r.Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
		Expect(err).NotTo(HaveOccurred())
		Expect(status).To(Equal(metav1.ConditionTrue))
		Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-a", "tok-grafana-reader-tenant-a"))
		Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-b", "tok-grafana-reader-tenant-b"))
		Expect(creates).To(BeZero(), "a read through the cache would miss the Secrets and fail to create them again")
	})
})
