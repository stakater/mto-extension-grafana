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

	ctrl "sigs.k8s.io/controller-runtime"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

var _ = Describe("OperatorConfig with tenant readers", Label("unit"), Label("tenantreaders"), func() {
	newCR := func(enabled bool, mapping extv1alpha1.TenantRoleMapping) *extv1alpha1.Grafana {
		return &extv1alpha1.Grafana{Spec: extv1alpha1.GrafanaSpec{
			Server:            extv1alpha1.ServerSpec{Name: "grafana", Namespace: "grafana"},
			Sso:               extv1alpha1.SsoSpec{Mode: extv1alpha1.ClusterModeDisabled},
			TenantRoleMapping: mapping,
			TenantReaders:     &extv1alpha1.TenantReadersSpec{Enabled: enabled},
		}}
	}
	serverAdmin := extv1alpha1.TenantRoleMappingEntry{GrafanaRole: extv1alpha1.GrafanaServerAdmin}

	reconcileResource := func(cr *extv1alpha1.Grafana) error {
		r := &OperatorConfigReconciler{}
		return r.reconcileResource(context.TODO(), cr, &extv1alpha1.OperatorReconcileVars{}, nil, ctrl.Request{})
	}

	DescribeTable("rejects grafanaadmin for a tenant role when the feature is on",
		func(mapping extv1alpha1.TenantRoleMapping, role string) {
			err := reconcileResource(newCR(true, mapping))
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(role))
			Expect(err.Error()).To(ContainSubstring("grafanaadmin"))
		},
		Entry("owner", extv1alpha1.TenantRoleMapping{Owner: serverAdmin}, "owner"),
		Entry("editor", extv1alpha1.TenantRoleMapping{Editor: serverAdmin}, "editor"),
		Entry("viewer", extv1alpha1.TenantRoleMapping{Viewer: serverAdmin}, "viewer"),
	)

	It("accepts the default mapping, where cluster admins are grafanaadmin", func() {
		cr := newCR(true, extv1alpha1.TenantRoleMapping{})
		Expect(reconcileResource(cr)).To(Succeed())
		Expect(cr.Spec.TenantRoleMapping.Admin.GrafanaRole).To(Equal(extv1alpha1.GrafanaServerAdmin))
	})

	It("accepts grafanaadmin for a tenant role when the feature is off", func() {
		Expect(reconcileResource(newCR(false, extv1alpha1.TenantRoleMapping{Owner: serverAdmin}))).To(Succeed())
	})
})
