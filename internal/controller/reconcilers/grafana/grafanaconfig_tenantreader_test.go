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

	jmespath "github.com/jmespath-community/go-jmespath"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// With tenant readers on, a tenant owner who becomes a Grafana server admin
// can open every org and use every tenant's token. The admin pattern must
// therefore match a whole group name: as a substring, the alternative
// "cluster-admin" also matches the owners group of a tenant named
// "cluster-admin-tools" (tenant-cluster-admin-tools-owners).
var _ = Describe("admin role match with tenant readers", Label("unit"), Label("grafanaconfig"), Label("tenantreaders"), func() {
	newCR := func(enabled bool) *extv1alpha1.Grafana {
		return &extv1alpha1.Grafana{Spec: extv1alpha1.GrafanaSpec{
			TenantRoleMapping: extv1alpha1.TenantRoleMapping{
				Admin:    extv1alpha1.TenantRoleMappingEntry{Pattern: "clusteradmin || cluster-admin", GrafanaRole: extv1alpha1.GrafanaServerAdmin},
				Fallback: extv1alpha1.FallbackStrategyDeny,
			},
			TenantReaders: &extv1alpha1.TenantReadersSpec{Enabled: enabled},
		}}
	}
	build := func(cr *extv1alpha1.Grafana, attr string) string {
		vars := &extv1alpha1.OperatorReconcileVars{Idp: extv1alpha1.SsoInlineSpec{RoleAttributeName: attr}}
		return (&GrafanaConfigReconciler{}).buildRoleAttributePath(context.TODO(), cr, vars)
	}

	DescribeTable("matches a whole group name when the feature is on",
		func(attr string) {
			Expect(build(newCR(true), attr)).To(Equal(
				"contains(to_array(" + attr + "), 'clusteradmin') && 'grafanaadmin' || " +
					"contains(to_array(" + attr + "), 'cluster-admin') && 'grafanaadmin' || " +
					"'" + utils.GrafanaRoleTypeToString(extv1alpha1.GrafanaNone) + "'"))
		},
		Entry("list attribute", "groups"),
		Entry("single-valued attribute", "role"),
	)

	// Evaluate the expression as Grafana 12.1 does, with the same library and
	// version (jmespath-community/go-jmespath v1.1.1).
	DescribeTable("gives grafanaadmin only for a whole admin group name",
		func(claims string, admin bool) {
			var data any
			Expect(json.Unmarshal([]byte(claims), &data)).To(Succeed())
			role, err := jmespath.Search(build(newCR(true), "groups"), data)
			Expect(err).NotTo(HaveOccurred(), "a failed expression would drop the role for every user")
			Expect(role == "grafanaadmin").To(Equal(admin), "role %v", role)
		},
		Entry("admin group", `{"groups":["dev","cluster-admin"]}`, true),
		Entry("other admin alternative", `{"groups":["clusteradmin"]}`, true),
		Entry("tenant group that contains an admin alternative", `{"groups":["tenant-cluster-admin-tools-owners"]}`, false),
		Entry("longer group name", `{"groups":["cluster-admins"]}`, false),
		Entry("single group as a string", `{"groups":"cluster-admin"}`, true),
		Entry("no groups claim", `{}`, false),
		Entry("null groups claim", `{"groups":null}`, false),
	)

	It("keeps the current substring match when the feature is off", func() {
		Expect(build(newCR(false), "groups")).To(ContainSubstring("contains(join(' ', groups), 'cluster-admin') && 'grafanaadmin'"))
		Expect(build(&extv1alpha1.Grafana{Spec: newCR(false).Spec}, "role")).To(ContainSubstring("contains(role, 'cluster-admin') && 'grafanaadmin'"))
	})
})
