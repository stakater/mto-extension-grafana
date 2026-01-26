package utils

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

var _ = Describe("ComputeTenantStatus", func() {
	It("computes totals, reconciled, failed, and details", func() {
		vars := &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 10, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("tenant-b", 11, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("tenant-c", 12, extv1alpha1.TenantOrgStatusDelete),
			},
			TenantNamespaces: map[string]string{
				"tenant-a": "tenant-a-ns",
				"tenant-b": "tenant-b-ns",
			},
			TenantLastSync: map[string]string{
				"tenant-a": "2026-01-24T13:22:38Z",
				"tenant-b": "2026-01-24T13:25:00Z",
			},
		}

		status := ComputeTenantStatus(vars)
		Expect(status.TotalTenants).To(Equal(int64(2)))
		Expect(status.Reconciled).To(Equal(int64(1)))
		Expect(status.Failed).To(Equal(int64(1)))
		Expect(status.Details).To(HaveLen(2))

		Expect(status.Details[0]).To(Equal(extv1alpha1.StatusDetails{
			Tenant:       "tenant-a",
			Namespace:    "tenant-a-ns",
			LastSyncTime: "2026-01-24T13:22:38Z",
			Error:        "",
		}))
		Expect(status.Details[1].Tenant).To(Equal("tenant-b"))
		Expect(status.Details[1].Namespace).To(Equal("tenant-b-ns"))
		Expect(status.Details[1].LastSyncTime).To(Equal("2026-01-24T13:25:00Z"))
		Expect(status.Details[1].Error).To(ContainSubstring("organization status"))
	})

	It("marks tenant error as failed", func() {
		vars := &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 10, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("tenant-b", 11, extv1alpha1.TenantOrgStatusCreate),
			},
			TenantErrors: map[string]string{
				"tenant-a": "boom",
			},
		}

		status := ComputeTenantStatus(vars)
		Expect(status.TotalTenants).To(Equal(int64(2)))
		Expect(status.Reconciled).To(Equal(int64(0)))
		Expect(status.Failed).To(Equal(int64(2)))
		Expect(status.Details[0].Error).To(Equal("boom"))
	})

	It("returns empty status when vars nil", func() {
		status := ComputeTenantStatus(nil)
		Expect(status.TotalTenants).To(Equal(int64(0)))
		Expect(status.Reconciled).To(Equal(int64(0)))
		Expect(status.Failed).To(Equal(int64(0)))
		Expect(status.Details).To(BeNil())
	})
})
