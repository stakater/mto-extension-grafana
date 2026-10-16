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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// tenantListingClient serves Tenant CRs from memory. envtest has no Tenant
// CRD; every other object goes to the real API server.
type tenantListingClient struct {
	client.Client
	tenants []mto.Tenant
}

func (c *tenantListingClient) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	if tl, ok := list.(*mto.TenantList); ok {
		tl.Items = c.tenants
		return nil
	}
	return c.Client.List(ctx, list, opts...)
}

var _ = Describe("TenantReaders stage against a real API server", Label("envtest"), Label("tenantreaders"), func() {
	It("creates a token Secret that the API server accepts, and reads the token back", func() {
		ctx := context.TODO()
		// Build the client from the envtest config. utils.Global.GetK8sClient()
		// falls back to ~/.kube/config, which can point at a real cluster.
		cfg := utils.Global.GetConfig()
		Expect(cfg).NotTo(BeNil())
		Expect(cfg.Host).To(MatchRegexp(`^https?://(127\.0\.0\.1|localhost)[:/]`), "this spec must run against envtest only")
		envClient, err := client.New(cfg, client.Options{Scheme: readerTestScheme()})
		Expect(err).NotTo(HaveOccurred())
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "readers-"}}
		Expect(envClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(envClient.Delete(ctx, ns))).To(Succeed()) })

		tenantName := "envtest-" + ns.Name
		sa := readerTestServiceAccount(ns.Name, tenantName, "")
		Expect(envClient.Create(ctx, sa)).To(Succeed())
		c := &tenantListingClient{Client: envClient, tenants: []mto.Tenant{*readerTestTenant(tenantName, "5c3a1f0e-0000-4000-8000-000000000001")}}

		// envtest runs no token controller, so waiting for the token is useless.
		r := newReaderTestReconciler(c, ns.Name)
		cr := readerTestCR(true)
		_, err = r.Reconcile(ctx, cr, &extv1alpha1.OperatorReconcileVars{}, nil, ctrl.Request{})
		Expect(err).NotTo(HaveOccurred())

		// Fill the token as Kubernetes would.
		secret := &corev1.Secret{}
		Expect(envClient.Get(ctx, types.NamespacedName{Namespace: ns.Name, Name: tenantReaderSecretName(tenantName)}, secret)).To(Succeed())
		Expect(secret.Type).To(Equal(corev1.SecretTypeServiceAccountToken))
		secret.Data = map[string][]byte{corev1.ServiceAccountTokenKey: []byte("env-token")}
		secret.Annotations[corev1.ServiceAccountUIDKey] = string(sa.UID)
		Expect(envClient.Update(ctx, secret)).To(Succeed())

		vars := &extv1alpha1.OperatorReconcileVars{}
		status, err := r.Reconcile(ctx, cr, vars, nil, ctrl.Request{})
		Expect(err).NotTo(HaveOccurred())
		Expect(status).To(Equal(metav1.ConditionTrue))
		Expect(vars.TenantReaderTokens).To(HaveKeyWithValue(tenantName, "env-token"))
	})
})

var _ = Describe("grafanaadmin with tenant readers in the CRD", Label("envtest"), Label("tenantreaders"), func() {
	var (
		ctx       context.Context
		envClient client.Client
		namespace string
	)

	BeforeEach(func() {
		ctx = context.TODO()
		// The envtest config, never ~/.kube/config (see the spec above).
		cfg := utils.Global.GetConfig()
		Expect(cfg).NotTo(BeNil())
		Expect(cfg.Host).To(MatchRegexp(`^https?://(127\.0\.0\.1|localhost)[:/]`), "this spec must run against envtest only")
		var err error
		envClient, err = client.New(cfg, client.Options{Scheme: readerTestScheme()})
		Expect(err).NotTo(HaveOccurred())
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "readers-cel-"}}
		Expect(envClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
		DeferCleanup(func() { Expect(client.IgnoreNotFound(envClient.Delete(ctx, ns))).To(Succeed()) })
	})

	grafanaCR := func(enabled bool, mapping extv1alpha1.TenantRoleMapping) *extv1alpha1.Grafana {
		return &extv1alpha1.Grafana{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "g-", Namespace: namespace},
			Spec: extv1alpha1.GrafanaSpec{
				Server:            extv1alpha1.ServerSpec{Name: "grafana", Namespace: "telemetry"},
				Sso:               extv1alpha1.SsoSpec{Mode: extv1alpha1.ClusterModeDisabled},
				TenantRoleMapping: mapping,
				TenantReaders:     &extv1alpha1.TenantReadersSpec{Enabled: enabled},
			},
		}
	}
	role := func(r extv1alpha1.GrafanaRoleType) extv1alpha1.TenantRoleMappingEntry {
		return extv1alpha1.TenantRoleMappingEntry{GrafanaRole: r}
	}

	DescribeTable("refuses grafanaadmin for a tenant role while tenant readers are on",
		func(mapping extv1alpha1.TenantRoleMapping) {
			err := envClient.Create(ctx, grafanaCR(true, mapping))
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%v", err)
			Expect(err.Error()).To(ContainSubstring("must not be grafanaadmin"))
		},
		Entry("owner", extv1alpha1.TenantRoleMapping{Owner: role(extv1alpha1.GrafanaServerAdmin)}),
		Entry("editor", extv1alpha1.TenantRoleMapping{Editor: role(extv1alpha1.GrafanaServerAdmin)}),
		Entry("viewer", extv1alpha1.TenantRoleMapping{Viewer: role(extv1alpha1.GrafanaServerAdmin)}),
	)

	DescribeTable("accepts a mapping that gives no tenant role grafanaadmin, or the setting off",
		func(enabled bool, mapping extv1alpha1.TenantRoleMapping) {
			Expect(envClient.Create(ctx, grafanaCR(enabled, mapping))).To(Succeed())
		},
		Entry("cluster admins keep grafanaadmin", true, extv1alpha1.TenantRoleMapping{
			Admin: role(extv1alpha1.GrafanaServerAdmin), Owner: role(extv1alpha1.GrafanaAdmin),
			Editor: role(extv1alpha1.GrafanaEditor), Viewer: role(extv1alpha1.GrafanaViewer),
		}),
		Entry("no mapping", true, extv1alpha1.TenantRoleMapping{}),
		Entry("setting off", false, extv1alpha1.TenantRoleMapping{Owner: role(extv1alpha1.GrafanaServerAdmin)}),
	)

	It("refuses turning the setting on while an owner is grafanaadmin", func() {
		cr := grafanaCR(false, extv1alpha1.TenantRoleMapping{Owner: role(extv1alpha1.GrafanaServerAdmin)})
		Expect(envClient.Create(ctx, cr)).To(Succeed())
		cr.Spec.TenantReaders.Enabled = true
		err := envClient.Update(ctx, cr)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%v", err)
	})
})
