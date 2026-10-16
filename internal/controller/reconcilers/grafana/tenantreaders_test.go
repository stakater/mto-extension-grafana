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
	"reflect"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
)

const readerTestNamespace = "mto-extension-grafana-system"

func readerTestTenant(name string, uid types.UID) *mto.Tenant {
	return &mto.Tenant{ObjectMeta: metav1.ObjectMeta{Name: name, UID: uid}}
}

// readerTestServiceAccount is a reader ServiceAccount as the tenant-readers
// chart creates it.
func readerTestServiceAccount(namespace, tenant string, uid types.UID) *corev1.ServiceAccount {
	return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{
		Name:      tenantReaderServiceAccountName(tenant),
		Namespace: namespace,
		UID:       uid,
	}}
}

func readerTestCR(enabled bool) *extv1alpha1.Grafana {
	return &extv1alpha1.Grafana{
		ObjectMeta: metav1.ObjectMeta{Name: "grafana", Namespace: readerTestNamespace},
		Spec: extv1alpha1.GrafanaSpec{
			TenantReaders: &extv1alpha1.TenantReadersSpec{Enabled: enabled},
		},
	}
}

func readerTestScheme() *runtime.Scheme {
	s := runtime.NewScheme()
	Expect(corev1.AddToScheme(s)).To(Succeed())
	Expect(rbacv1.AddToScheme(s)).To(Succeed())
	Expect(mto.AddToScheme(s)).To(Succeed())
	Expect(extv1alpha1.AddToScheme(s)).To(Succeed())
	return s
}

// newReaderTestReconciler does not wait for tokens: the fake client runs no
// token controller.
func newReaderTestReconciler(c client.Client, namespace string) *TenantReadersReconciler {
	r, ok := NewTenantReadersReconciler(reconcilers.ReconcilerDeps{
		Client:            c,
		APIReader:         c,
		OperatorNamespace: namespace,
	}).(*TenantReadersReconciler)
	Expect(ok).To(BeTrue())
	r.tokenWait = 0
	return r
}

// fillReaderToken does what the Kubernetes token controller does for a
// kubernetes.io/service-account-token Secret.
func fillReaderToken(ctx context.Context, c client.Client, tenant, token string) {
	GinkgoHelper()
	secret := &corev1.Secret{}
	Expect(c.Get(ctx, types.NamespacedName{Namespace: readerTestNamespace, Name: tenantReaderSecretName(tenant)}, secret)).To(Succeed())
	secret.Data = map[string][]byte{corev1.ServiceAccountTokenKey: []byte(token)}
	Expect(c.Update(ctx, secret)).To(Succeed())
}

func readerSecretVersion(ctx context.Context, c client.Client, tenant string) string {
	GinkgoHelper()
	secret := &corev1.Secret{}
	Expect(c.Get(ctx, types.NamespacedName{Namespace: readerTestNamespace, Name: tenantReaderSecretName(tenant)}, secret)).To(Succeed())
	return secret.ResourceVersion
}

var _ = Describe("TenantReaders stage", Label("unit"), Label("tenantreaders"), func() {
	var (
		ctx context.Context
		k8s client.Client
	)

	BeforeEach(func() {
		ctx = context.TODO()
		k8s = newReaderTestClient()
	})

	reconcile := func(cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) (metav1.ConditionStatus, error) {
		return newReaderTestReconciler(k8s, readerTestNamespace).Reconcile(ctx, cr, vars, nil, ctrl.Request{})
	}
	// reconcileWithTokens runs against a client that fills new token Secrets.
	reconcileWithTokens := func(cr *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars) (metav1.ConditionStatus, error) {
		r := newReaderTestReconciler(instantTokenClient{Client: k8s}, readerTestNamespace)
		r.tokenWait, r.tokenPoll = time.Second, time.Millisecond
		return r.Reconcile(ctx, cr, vars, nil, ctrl.Request{})
	}
	tokenSecrets := func() []corev1.Secret {
		GinkgoHelper()
		list := &corev1.SecretList{}
		Expect(k8s.List(ctx, list)).To(Succeed())
		return list.Items
	}

	Context("when spec.tenantReaders is off", func() {
		DescribeTable("creates no Secrets and records no tokens",
			func(cr *extv1alpha1.Grafana) {
				vars := &extv1alpha1.OperatorReconcileVars{}
				status, err := reconcile(cr, vars)
				Expect(err).NotTo(HaveOccurred())
				Expect(status).To(Equal(metav1.ConditionTrue))
				Expect(vars.TenantReaderTokens).To(BeNil())
				Expect(tokenSecrets()).To(BeEmpty())
			},
			Entry("tenantReaders not set", &extv1alpha1.Grafana{}),
			Entry("tenantReaders.enabled false", readerTestCR(false)),
		)

		It("keeps the token Secrets, unchanged, when the setting goes off after it was on", func() {
			_, err := reconcileWithTokens(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
			Expect(err).NotTo(HaveOccurred())
			beforeA := readerSecretVersion(ctx, k8s, "tenant-a")
			beforeB := readerSecretVersion(ctx, k8s, "tenant-b")

			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := reconcile(readerTestCR(false), vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(vars.TenantReaderTokens).To(BeNil())
			Expect(readerSecretVersion(ctx, k8s, "tenant-a")).To(Equal(beforeA), "a token in a data source must stay valid")
			Expect(readerSecretVersion(ctx, k8s, "tenant-b")).To(Equal(beforeB))
		})

		It("does not need the operator namespace", func() {
			r := newReaderTestReconciler(k8s, "")
			status, err := r.Reconcile(ctx, readerTestCR(false), &extv1alpha1.OperatorReconcileVars{}, nil, ctrl.Request{})
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
		})
	})

	Context("when spec.tenantReaders is on", func() {
		It("creates a labelled token Secret for each reader ServiceAccount, and records the tokens", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := reconcileWithTokens(readerTestCR(true), vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-a", "tok-grafana-reader-tenant-a"))
			Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-b", "tok-grafana-reader-tenant-b"))
			Expect(vars.TenantErrors).To(BeEmpty())

			for _, tenant := range []string{"tenant-a", "tenant-b"} {
				secret := &corev1.Secret{}
				Expect(k8s.Get(ctx, types.NamespacedName{Namespace: readerTestNamespace, Name: tenantReaderSecretName(tenant)}, secret)).To(Succeed())
				Expect(secret.Type).To(Equal(corev1.SecretTypeServiceAccountToken))
				Expect(secret.Annotations).To(HaveKeyWithValue(corev1.ServiceAccountNameKey, tenantReaderServiceAccountName(tenant)))
				Expect(secret.Labels).To(HaveKeyWithValue("app.kubernetes.io/managed-by", "mto-extension-grafana"))
				Expect(secret.Labels).To(HaveKeyWithValue("app.kubernetes.io/component", "tenant-reader"))
				// Kubernetes deletes the Secret with its ServiceAccount.
				Expect(secret.OwnerReferences).To(BeEmpty())
			}
		})

		It("creates no ServiceAccount, ClusterRole or ClusterRoleBinding: the chart owns them", func() {
			_, err := reconcileWithTokens(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
			Expect(err).NotTo(HaveOccurred())

			sas := &corev1.ServiceAccountList{}
			Expect(k8s.List(ctx, sas)).To(Succeed())
			Expect(sas.Items).To(HaveLen(2))
			roles := &rbacv1.ClusterRoleList{}
			Expect(k8s.List(ctx, roles)).To(Succeed())
			Expect(roles.Items).To(BeEmpty())
			bindings := &rbacv1.ClusterRoleBindingList{}
			Expect(k8s.List(ctx, bindings)).To(Succeed())
			Expect(bindings.Items).To(BeEmpty())
		})

		It("reports a tenant without a reader ServiceAccount, names it, and still serves the other tenants", func() {
			Expect(k8s.Delete(ctx, readerTestServiceAccount(readerTestNamespace, "tenant-a", ""))).To(Succeed())

			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := reconcileWithTokens(readerTestCR(true), vars)
			Expect(err).NotTo(HaveOccurred(), "a tenant problem must not stop the pipeline")
			Expect(status).To(Equal(metav1.ConditionFalse))
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", And(
				ContainSubstring(ErrTenantReaderNotReady.Error()),
				ContainSubstring("ServiceAccount "+readerTestNamespace+"/grafana-reader-tenant-a not found"),
				ContainSubstring("tenant-readers chart"),
				ContainSubstring("the tenant has no token"),
			)))
			Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-a"))
			Expect(vars.TenantReaderTokens).To(HaveKey("tenant-b"))
			secret := &corev1.Secret{}
			err = k8s.Get(ctx, types.NamespacedName{Namespace: readerTestNamespace, Name: tenantReaderSecretName("tenant-a")}, secret)
			Expect(apierrors.IsNotFound(err)).To(BeTrue(), "Kubernetes would delete a token Secret without its ServiceAccount")
		})

		DescribeTable("counts only a ServiceAccount with the reader's name in the operator namespace",
			func(sa *corev1.ServiceAccount) {
				Expect(k8s.Delete(ctx, readerTestServiceAccount(readerTestNamespace, "tenant-a", ""))).To(Succeed())
				Expect(k8s.Create(ctx, sa)).To(Succeed())

				vars := &extv1alpha1.OperatorReconcileVars{}
				_, err := reconcileWithTokens(readerTestCR(true), vars)
				Expect(err).NotTo(HaveOccurred())
				Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-a"))
				Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", ContainSubstring("not found")))
			},
			Entry("same name in another namespace", readerTestServiceAccount("other-namespace", "tenant-a", "x")),
			Entry("another name in the operator namespace",
				&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: "reader-tenant-a", Namespace: readerTestNamespace}}),
		)

		It("reports a tenant whose token Secret is empty, and records the token once it is filled", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := reconcile(readerTestCR(true), vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionFalse), "Ready must show that a tenant has no token")
			Expect(vars.TenantReaderTokens).To(BeEmpty())
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", ContainSubstring(ErrTenantReaderNotReady.Error())))
			Expect(vars.TenantErrors).To(HaveKey("tenant-b"))

			fillReaderToken(ctx, k8s, "tenant-a", "tok-a")

			vars = &extv1alpha1.OperatorReconcileVars{}
			status, err = reconcile(readerTestCR(true), vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionFalse))
			Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-a", "tok-a"))
			Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-b"))
			Expect(vars.TenantErrors).NotTo(HaveKey("tenant-a"))
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-b", ContainSubstring("has no token")))
		})

		It("waits for a token Secret it has just created", func() {
			c := &slowTokenClient{Client: k8s}
			r := newReaderTestReconciler(c, readerTestNamespace)
			r.tokenWait, r.tokenPoll = 5*time.Second, time.Millisecond
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := r.Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-a", "late-token"))
			Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-b", "late-token"))
		})

		It("does not wait for a token Secret that existed before this reconcile", func() {
			_, err := reconcile(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
			Expect(err).NotTo(HaveOccurred())

			c := &slowTokenClient{Client: k8s}
			r := newReaderTestReconciler(c, readerTestNamespace)
			r.tokenWait, r.tokenPoll = 5*time.Second, time.Millisecond
			vars := &extv1alpha1.OperatorReconcileVars{}
			_, err = r.Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
			Expect(err).NotTo(HaveOccurred())
			Expect(c.secretGets).To(BeZero(), "an old empty Secret means a broken token controller; waiting would slow every reconcile")
			Expect(vars.TenantErrors).To(HaveKey("tenant-a"))
		})

		It("does not adopt or change an unlabelled Secret that holds the name, and still serves the other tenants", func() {
			foreign := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: tenantReaderSecretName("tenant-a"), Namespace: readerTestNamespace},
				Data:       map[string][]byte{corev1.ServiceAccountTokenKey: []byte("hand-made")},
			}
			Expect(k8s.Create(ctx, foreign)).To(Succeed())
			before := foreign.ResourceVersion

			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := reconcileWithTokens(readerTestCR(true), vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionFalse))
			Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-a"), "a hand-made Secret's token must never be used")
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", ContainSubstring("without the tenant-reader labels")))
			Expect(vars.TenantReaderTokens).To(HaveKey("tenant-b"))
			Expect(k8s.Get(ctx, client.ObjectKeyFromObject(foreign), foreign)).To(Succeed())
			Expect(foreign.ResourceVersion).To(Equal(before))
		})

		It("replaces a token Secret of a ServiceAccount that was deleted and created again", func() {
			_, err := reconcileWithTokens(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
			Expect(err).NotTo(HaveOccurred())
			key := types.NamespacedName{Namespace: readerTestNamespace, Name: tenantReaderSecretName("tenant-a")}
			secret := &corev1.Secret{}
			Expect(k8s.Get(ctx, key, secret)).To(Succeed())
			secret.Annotations[corev1.ServiceAccountUIDKey] = "old-sa-uid"
			Expect(k8s.Update(ctx, secret)).To(Succeed())

			vars := &extv1alpha1.OperatorReconcileVars{}
			_, err = reconcile(readerTestCR(true), vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-a"), "the old token belongs to the deleted ServiceAccount")
			Expect(k8s.Get(ctx, key, secret)).To(Succeed())
			Expect(secret.Annotations).NotTo(HaveKey(corev1.ServiceAccountUIDKey), "a new Secret replaces the old one")
		})

		It("keeps a token Secret whose ServiceAccount UID matches", func() {
			_, err := reconcileWithTokens(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
			Expect(err).NotTo(HaveOccurred())
			key := types.NamespacedName{Namespace: readerTestNamespace, Name: tenantReaderSecretName("tenant-a")}
			secret := &corev1.Secret{}
			Expect(k8s.Get(ctx, key, secret)).To(Succeed())
			secret.Annotations[corev1.ServiceAccountUIDKey] = "sa-uid-a"
			Expect(k8s.Update(ctx, secret)).To(Succeed())

			vars := &extv1alpha1.OperatorReconcileVars{}
			_, err = reconcile(readerTestCR(true), vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-a", "tok-grafana-reader-tenant-a"))
		})

		DescribeTable("replaces a labelled token Secret that does not belong to the reader",
			func(change func(*corev1.Secret)) {
				_, err := reconcileWithTokens(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
				Expect(err).NotTo(HaveOccurred())
				key := types.NamespacedName{Namespace: readerTestNamespace, Name: tenantReaderSecretName("tenant-a")}
				secret := &corev1.Secret{}
				Expect(k8s.Get(ctx, key, secret)).To(Succeed())
				Expect(k8s.Delete(ctx, secret)).To(Succeed())
				secret.ResourceVersion = ""
				change(secret)
				Expect(k8s.Create(ctx, secret)).To(Succeed())

				vars := &extv1alpha1.OperatorReconcileVars{}
				_, err = reconcile(readerTestCR(true), vars)
				Expect(err).NotTo(HaveOccurred())
				Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-a"))
				Expect(k8s.Get(ctx, key, secret)).To(Succeed())
				Expect(secret.Type).To(Equal(corev1.SecretTypeServiceAccountToken))
				Expect(secret.Annotations).To(HaveKeyWithValue(corev1.ServiceAccountNameKey, "grafana-reader-tenant-a"))
				Expect(secret.Data).To(BeEmpty(), "the replacement waits for the token controller")
			},
			Entry("wrong type", func(s *corev1.Secret) { s.Type = corev1.SecretTypeOpaque }),
			Entry("token of another ServiceAccount", func(s *corev1.Secret) {
				s.Annotations[corev1.ServiceAccountNameKey] = "grafana-reader-tenant-b"
			}),
		)

		It("gives no token when it cannot delete a token Secret that does not belong to the reader", func() {
			_, err := reconcileWithTokens(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
			Expect(err).NotTo(HaveOccurred())
			key := types.NamespacedName{Namespace: readerTestNamespace, Name: tenantReaderSecretName("tenant-a")}
			secret := &corev1.Secret{}
			Expect(k8s.Get(ctx, key, secret)).To(Succeed())
			secret.Annotations[corev1.ServiceAccountNameKey] = "grafana-reader-tenant-b"
			Expect(k8s.Update(ctx, secret)).To(Succeed())

			failing := interceptor.NewClient(k8s.(client.WithWatch), interceptor.Funcs{
				Delete: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
					return errors.New("secrets is forbidden")
				},
			})
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := newReaderTestReconciler(failing, readerTestNamespace).Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionFalse))
			Expect(vars.TenantReaderTokens).NotTo(HaveKey("tenant-a"), "the token belongs to tenant-b's reader")
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", ContainSubstring("deleting mismatched token Secret")))
			Expect(vars.TenantReaderTokens).To(HaveKey("tenant-b"))
		})

		It("names a deleted token Secret as the cause, and does not wait for it", func() {
			gone := interceptor.NewClient(k8s.(client.WithWatch), interceptor.Funcs{
				Get: func(ctx context.Context, cl client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					if _, ok := obj.(*corev1.Secret); ok {
						return apierrors.NewNotFound(corev1.Resource("secrets"), key.Name)
					}
					return cl.Get(ctx, key, obj, opts...)
				},
			})
			r := newReaderTestReconciler(gone, readerTestNamespace)
			r.tokenWait, r.tokenPoll = time.Second, time.Millisecond
			vars := &extv1alpha1.OperatorReconcileVars{}
			start := time.Now()
			_, err := r.Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
			Expect(err).NotTo(HaveOccurred())
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", ContainSubstring("was deleted")))
			Expect(time.Since(start)).To(BeNumerically("<", 500*time.Millisecond), "a deleted Secret will not fill; do not wait for it")
		})

		It("reports every tenant when all fail, and does not stop the pipeline", func() {
			failing := interceptor.NewClient(k8s.(client.WithWatch), interceptor.Funcs{
				Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
					if _, ok := obj.(*corev1.Secret); ok {
						return errors.New("secrets is forbidden")
					}
					return c.Create(ctx, obj, opts...)
				},
			})
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := newReaderTestReconciler(failing, readerTestNamespace).Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
			Expect(err).NotTo(HaveOccurred(), "the data source stages must still run, to remove the shared token")
			Expect(status).To(Equal(metav1.ConditionFalse))
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-a", ContainSubstring("forbidden")))
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-b", ContainSubstring("forbidden")))
			Expect(vars.TenantReaderTokens).To(BeEmpty())
		})

		DescribeTable("stops the pipeline when it cannot list the reader objects",
			func(failOn client.ObjectList) {
				failing := interceptor.NewClient(k8s.(client.WithWatch), interceptor.Funcs{
					List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
						if reflect.TypeOf(list) == reflect.TypeOf(failOn) {
							return errors.New("list is forbidden")
						}
						return c.List(ctx, list, opts...)
					},
				})
				vars := &extv1alpha1.OperatorReconcileVars{}
				status, err := newReaderTestReconciler(failing, readerTestNamespace).Reconcile(ctx, readerTestCR(true), vars, nil, ctrl.Request{})
				Expect(err).To(MatchError(ContainSubstring("list is forbidden")))
				Expect(status).To(Equal(metav1.ConditionFalse))
				Expect(vars.TenantReaderTokens).To(BeEmpty())
			},
			Entry("ServiceAccounts", &corev1.ServiceAccountList{}),
			Entry("Secrets", &corev1.SecretList{}),
		)

		It("is idempotent: another reconcile changes nothing", func() {
			_, err := reconcileWithTokens(readerTestCR(true), &extv1alpha1.OperatorReconcileVars{})
			Expect(err).NotTo(HaveOccurred())
			before := readerSecretVersion(ctx, k8s, "tenant-a")

			for range 2 {
				vars := &extv1alpha1.OperatorReconcileVars{}
				status, err := reconcile(readerTestCR(true), vars)
				Expect(err).NotTo(HaveOccurred())
				Expect(status).To(Equal(metav1.ConditionTrue))
				Expect(vars.TenantReaderTokens).To(HaveKeyWithValue("tenant-a", "tok-grafana-reader-tenant-a"))
			}
			Expect(readerSecretVersion(ctx, k8s, "tenant-a")).To(Equal(before))
		})

		It("fails when the operator namespace is unknown", func() {
			r := newReaderTestReconciler(k8s, "")
			status, err := r.Reconcile(ctx, readerTestCR(true), &extv1alpha1.OperatorReconcileVars{}, nil, ctrl.Request{})
			Expect(err).To(MatchError(ContainSubstring("POD_NAMESPACE")))
			Expect(status).To(Equal(metav1.ConditionFalse))
		})
	})
})
