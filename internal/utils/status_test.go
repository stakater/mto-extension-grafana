package utils

import (
	"strings"
	"unicode/utf8"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

var _ = Describe("ComputeReady with a stage that reports failed tenants", func() {
	It("reports Ready=False with reason Error and phase Failed, not Progressing", func() {
		ext := &extv1alpha1.Grafana{}
		for _, stage := range extv1alpha1.ReadinessGatingStages() {
			SetCond(&ext.Status.Conditions, stage, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "ok")
		}
		// TenantReaders reports False without stopping the pipeline when a
		// tenant has no reader; that is a failure, not a dependency that settles.
		SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageTenantReaders, metav1.ConditionFalse,
			extv1alpha1.ReasonPartialSuccess, "tenant-a: forbidden")
		RecomputeReadyInPlace(ext)
		ready := FindCond(ext.Status.Conditions, extv1alpha1.OperatorStageReady)
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(string(extv1alpha1.ReasonError)))
		Expect(ext.Status.Phase).To(Equal(string(extv1alpha1.GrafanaPhaseFailed)))
	})
})

var _ = Describe("ComputeReady with a stage that has tenant errors but succeeded", func() {
	It("keeps Ready=True: PartialSuccess with status True is not a failure", func() {
		ext := &extv1alpha1.Grafana{}
		for _, stage := range extv1alpha1.ReadinessGatingStages() {
			SetCond(&ext.Status.Conditions, stage, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "ok")
		}
		SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageSyncDatasources, metav1.ConditionTrue,
			extv1alpha1.ReasonPartialSuccess, "tenant-a: upsert failed")
		RecomputeReadyInPlace(ext)
		Expect(FindCond(ext.Status.Conditions, extv1alpha1.OperatorStageReady).Status).To(Equal(metav1.ConditionTrue))
		Expect(ext.Status.Phase).To(Equal(string(extv1alpha1.GrafanaPhaseReady)))
	})
})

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

	It("excludes aggregate-view (Aggregated) orgs from the tenant counts", func() {
		vars := &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-a", 10, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("Aggregate View — admin", 20, extv1alpha1.TenantOrgStatusAggregated),
				extv1alpha1.NewTenantOrgStatus("Aggregate View — dev", 21, extv1alpha1.TenantOrgStatusAggregated),
			},
		}

		status := ComputeTenantStatus(vars)
		// Only the real tenant is counted; the two aggregate-view orgs are ignored.
		Expect(status.TotalTenants).To(Equal(int64(1)))
		Expect(status.Reconciled).To(Equal(int64(1)))
		Expect(status.Failed).To(Equal(int64(0)))
		Expect(status.Details).To(HaveLen(1))
		Expect(status.Details[0].Tenant).To(Equal("tenant-a"))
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

	It("returns zero counts for empty organisations", func() {
		vars := &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{},
		}
		status := ComputeTenantStatus(vars)
		Expect(status.TotalTenants).To(Equal(int64(0)))
		Expect(status.Reconciled).To(Equal(int64(0)))
		Expect(status.Failed).To(Equal(int64(0)))
		Expect(status.Details).To(BeEmpty())
	})

	It("counts all Active with no errors as reconciled", func() {
		vars := &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("t1", 1, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("t2", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("t3", 3, extv1alpha1.TenantOrgStatusActive),
			},
		}
		status := ComputeTenantStatus(vars)
		Expect(status.TotalTenants).To(Equal(int64(3)))
		Expect(status.Reconciled).To(Equal(int64(3)))
		Expect(status.Failed).To(Equal(int64(0)))
	})

	It("skips nil org entries", func() {
		vars := &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("t1", 1, extv1alpha1.TenantOrgStatusActive),
				nil,
				extv1alpha1.NewTenantOrgStatus("t2", 2, extv1alpha1.TenantOrgStatusActive),
			},
		}
		status := ComputeTenantStatus(vars)
		Expect(status.TotalTenants).To(Equal(int64(2)))
		Expect(status.Reconciled).To(Equal(int64(2)))
		Expect(status.Details).To(HaveLen(2))
	})

	It("skips Delete-status orgs", func() {
		vars := &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("t1", 1, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("t2", 2, extv1alpha1.TenantOrgStatusDelete),
			},
		}
		status := ComputeTenantStatus(vars)
		Expect(status.TotalTenants).To(Equal(int64(1)))
		Expect(status.Reconciled).To(Equal(int64(1)))
		Expect(status.Details).To(HaveLen(1))
		Expect(status.Details[0].Tenant).To(Equal("t1"))
	})

	It("returns empty TenantStatus for nil vars", func() {
		status := ComputeTenantStatus(nil)
		Expect(status).To(Equal(extv1alpha1.TenantStatus{}))
	})
})

// ----- ComputeReady tests -----

var _ = Describe("ComputeReady", func() {
	// helper to build a full set of gating conditions with the same status
	makeConditions := func(statuses map[extv1alpha1.OperatorStageName]metav1.ConditionStatus, reasons map[extv1alpha1.OperatorStageName]string) []metav1.Condition {
		stages := extv1alpha1.ReadinessGatingStages()
		var conds []metav1.Condition
		for _, s := range stages {
			st, ok := statuses[s]
			if !ok {
				continue // skip to simulate missing condition
			}
			reason := "Success"
			if reasons != nil {
				if r, found := reasons[s]; found {
					reason = r
				}
			}
			conds = append(conds, metav1.Condition{
				Type:   string(s),
				Status: st,
				Reason: reason,
			})
		}
		return conds
	}

	allStages := extv1alpha1.ReadinessGatingStages()

	It("returns ConditionTrue and ReasonSuccess when all gating conditions are True", func() {
		statuses := make(map[extv1alpha1.OperatorStageName]metav1.ConditionStatus)
		for _, s := range allStages {
			statuses[s] = metav1.ConditionTrue
		}
		conds := makeConditions(statuses, nil)

		status, reason, _ := ComputeReady(conds)
		Expect(status).To(Equal(metav1.ConditionTrue))
		Expect(reason).To(Equal(extv1alpha1.ReasonSuccess))
	})

	It("returns ConditionUnknown and ReasonWaitingDependencies when 4 True + 1 Unknown", func() {
		statuses := make(map[extv1alpha1.OperatorStageName]metav1.ConditionStatus)
		for _, s := range allStages {
			statuses[s] = metav1.ConditionTrue
		}
		statuses[extv1alpha1.OperatorStageSyncDashboards] = metav1.ConditionUnknown
		conds := makeConditions(statuses, nil)

		status, reason, _ := ComputeReady(conds)
		Expect(status).To(Equal(metav1.ConditionUnknown))
		Expect(reason).To(Equal(extv1alpha1.ReasonWaitingDependencies))
	})

	It("returns ConditionFalse and ReasonError when 4 True + 1 False with Reason=Error", func() {
		statuses := make(map[extv1alpha1.OperatorStageName]metav1.ConditionStatus)
		for _, s := range allStages {
			statuses[s] = metav1.ConditionTrue
		}
		statuses[extv1alpha1.OperatorStageOrganisations] = metav1.ConditionFalse

		reasons := map[extv1alpha1.OperatorStageName]string{
			extv1alpha1.OperatorStageOrganisations: string(extv1alpha1.ReasonError),
		}
		conds := makeConditions(statuses, reasons)

		status, reason, _ := ComputeReady(conds)
		Expect(status).To(Equal(metav1.ConditionFalse))
		Expect(reason).To(Equal(extv1alpha1.ReasonError))
	})

	It("returns ConditionUnknown when only 4 of 5 conditions are present", func() {
		statuses := make(map[extv1alpha1.OperatorStageName]metav1.ConditionStatus)
		// Omit SyncDashboards
		for _, s := range allStages[:4] {
			statuses[s] = metav1.ConditionTrue
		}
		conds := makeConditions(statuses, nil)

		status, reason, _ := ComputeReady(conds)
		Expect(status).To(Equal(metav1.ConditionUnknown))
		Expect(reason).To(Equal(extv1alpha1.ReasonWaitingDependencies))
	})

	It("returns ConditionUnknown when all conditions are Unknown", func() {
		statuses := make(map[extv1alpha1.OperatorStageName]metav1.ConditionStatus)
		for _, s := range allStages {
			statuses[s] = metav1.ConditionUnknown
		}
		conds := makeConditions(statuses, nil)

		status, reason, _ := ComputeReady(conds)
		Expect(status).To(Equal(metav1.ConditionUnknown))
		Expect(reason).To(Equal(extv1alpha1.ReasonWaitingDependencies))
	})

	It("returns ConditionUnknown for empty conditions", func() {
		status, reason, _ := ComputeReady(nil)
		Expect(status).To(Equal(metav1.ConditionUnknown))
		Expect(reason).To(Equal(extv1alpha1.ReasonWaitingDependencies))
	})

	It("returns ConditionFalse/Error when AggregatedViews fails though core stages are True", func() {
		statuses := make(map[extv1alpha1.OperatorStageName]metav1.ConditionStatus)
		for _, s := range allStages {
			statuses[s] = metav1.ConditionTrue
		}
		statuses[extv1alpha1.OperatorStageAggregatedViews] = metav1.ConditionFalse
		reasons := map[extv1alpha1.OperatorStageName]string{
			extv1alpha1.OperatorStageAggregatedViews: string(extv1alpha1.ReasonError),
		}

		status, reason, _ := ComputeReady(makeConditions(statuses, reasons))
		Expect(status).To(Equal(metav1.ConditionFalse))
		Expect(reason).To(Equal(extv1alpha1.ReasonError))
	})

	It("surfaces an AggregatedViews error even when Complete has not recorded yet (early-return)", func() {
		// The reconcile loop returns early on a stage error, so later stages
		// (Complete) have no condition. The error must still win over "missing".
		statuses := map[extv1alpha1.OperatorStageName]metav1.ConditionStatus{
			extv1alpha1.OperatorStageOperatorConfig:  metav1.ConditionTrue,
			extv1alpha1.OperatorStageGrafanaConfig:   metav1.ConditionTrue,
			extv1alpha1.OperatorStageOrganisations:   metav1.ConditionTrue,
			extv1alpha1.OperatorStageSyncDatasources: metav1.ConditionTrue,
			extv1alpha1.OperatorStageSyncDashboards:  metav1.ConditionTrue,
			extv1alpha1.OperatorStageAggregatedViews: metav1.ConditionFalse,
			// Complete omitted → absent
		}
		reasons := map[extv1alpha1.OperatorStageName]string{
			extv1alpha1.OperatorStageAggregatedViews: string(extv1alpha1.ReasonError),
		}

		status, reason, _ := ComputeReady(makeConditions(statuses, reasons))
		Expect(status).To(Equal(metav1.ConditionFalse))
		Expect(reason).To(Equal(extv1alpha1.ReasonError))
	})
})

var _ = Describe("RecomputeReadyInPlace derives Status.Phase", func() {
	allStages := extv1alpha1.ReadinessGatingStages()

	condsWith := func(override extv1alpha1.OperatorStageName, st metav1.ConditionStatus, reason string) []metav1.Condition {
		var conds []metav1.Condition
		for _, s := range allStages {
			c := metav1.Condition{Type: string(s), Status: metav1.ConditionTrue, Reason: "Success"}
			if s == override {
				c.Status = st
				c.Reason = reason
			}
			conds = append(conds, c)
		}
		return conds
	}

	It("clears a stale Blocked phase once the CR is healthy again", func() {
		// Regression: enforceInstanceOwnership set Phase=Blocked; after the
		// duplicate owner is gone the normal path must flip Phase back.
		ext := &extv1alpha1.Grafana{}
		ext.Status.Phase = string(extv1alpha1.GrafanaPhaseBlocked)
		ext.Status.Conditions = condsWith("", metav1.ConditionTrue, "Success") // all True

		RecomputeReadyInPlace(ext)
		Expect(ext.Status.Phase).To(Equal(string(extv1alpha1.GrafanaPhaseReady)))
	})

	It("reports Failed when a gating stage errored", func() {
		ext := &extv1alpha1.Grafana{}
		ext.Status.Conditions = condsWith(extv1alpha1.OperatorStageOrganisations,
			metav1.ConditionFalse, string(extv1alpha1.ReasonError))

		RecomputeReadyInPlace(ext)
		Expect(ext.Status.Phase).To(Equal(string(extv1alpha1.GrafanaPhaseFailed)))
	})

	It("reports Progressing while a stage is still settling", func() {
		ext := &extv1alpha1.Grafana{}
		ext.Status.Conditions = condsWith(extv1alpha1.OperatorStageSyncDashboards,
			metav1.ConditionUnknown, string(extv1alpha1.ReasonReconciling))

		RecomputeReadyInPlace(ext)
		Expect(ext.Status.Phase).To(Equal(string(extv1alpha1.GrafanaPhaseProgressing)))
	})

	It("reports Progressing (not Failed) for a non-error Ready=False", func() {
		// Ready can be False with WaitingForDependencies (e.g. a stage not yet
		// recorded); that's still settling, not a hard failure.
		ext := &extv1alpha1.Grafana{}
		ext.Status.Conditions = condsWith(extv1alpha1.OperatorStageComplete,
			metav1.ConditionFalse, string(extv1alpha1.ReasonWaitingDependencies))

		RecomputeReadyInPlace(ext)
		Expect(ext.Status.Phase).To(Equal(string(extv1alpha1.GrafanaPhaseProgressing)))
	})
})

// ----- SetCond / FindCond / RemoveCond tests -----

var _ = Describe("SetCond / FindCond / RemoveCond", func() {
	It("SetCond inserts into empty conditions slice", func() {
		var conds []metav1.Condition
		changed := SetCond(&conds, extv1alpha1.OperatorStageOperatorConfig, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "all good")
		Expect(changed).To(BeTrue())
		Expect(conds).To(HaveLen(1))
		Expect(conds[0].Type).To(Equal(string(extv1alpha1.OperatorStageOperatorConfig)))
		Expect(conds[0].Status).To(Equal(metav1.ConditionTrue))
		Expect(conds[0].Reason).To(Equal(string(extv1alpha1.ReasonSuccess)))
		Expect(conds[0].Message).To(Equal("all good"))
	})

	It("SetCond updates existing condition of same type", func() {
		var conds []metav1.Condition
		SetCond(&conds, extv1alpha1.OperatorStageGrafanaConfig, metav1.ConditionUnknown, extv1alpha1.ReasonPending, "waiting")
		Expect(conds).To(HaveLen(1))
		Expect(conds[0].Status).To(Equal(metav1.ConditionUnknown))

		SetCond(&conds, extv1alpha1.OperatorStageGrafanaConfig, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "done")
		Expect(conds).To(HaveLen(1))
		Expect(conds[0].Status).To(Equal(metav1.ConditionTrue))
		Expect(conds[0].Reason).To(Equal(string(extv1alpha1.ReasonSuccess)))
		Expect(conds[0].Message).To(Equal("done"))
	})

	It("FindCond returns nil for missing condition type", func() {
		conds := []metav1.Condition{
			{Type: string(extv1alpha1.OperatorStageOperatorConfig), Status: metav1.ConditionTrue, Reason: "Success"},
		}
		result := FindCond(conds, extv1alpha1.OperatorStageSyncDashboards)
		Expect(result).To(BeNil())
	})

	It("FindCond returns the matching condition", func() {
		conds := []metav1.Condition{
			{Type: string(extv1alpha1.OperatorStageOperatorConfig), Status: metav1.ConditionTrue, Reason: "Success"},
			{Type: string(extv1alpha1.OperatorStageGrafanaConfig), Status: metav1.ConditionFalse, Reason: "Error"},
		}
		result := FindCond(conds, extv1alpha1.OperatorStageGrafanaConfig)
		Expect(result).NotTo(BeNil())
		Expect(result.Status).To(Equal(metav1.ConditionFalse))
	})

	It("RemoveCond removes existing condition", func() {
		var conds []metav1.Condition
		SetCond(&conds, extv1alpha1.OperatorStageOperatorConfig, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "ok")
		SetCond(&conds, extv1alpha1.OperatorStageGrafanaConfig, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "ok")
		Expect(conds).To(HaveLen(2))

		removed := RemoveCond(&conds, extv1alpha1.OperatorStageOperatorConfig)
		Expect(removed).To(BeTrue())
		Expect(conds).To(HaveLen(1))
		Expect(conds[0].Type).To(Equal(string(extv1alpha1.OperatorStageGrafanaConfig)))
	})

	It("RemoveCond returns false for non-existent condition", func() {
		var conds []metav1.Condition
		SetCond(&conds, extv1alpha1.OperatorStageOperatorConfig, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "ok")

		removed := RemoveCond(&conds, extv1alpha1.OperatorStageSyncDashboards)
		Expect(removed).To(BeFalse())
		Expect(conds).To(HaveLen(1))
	})
})

var _ = Describe("GrafanaRoleRank", func() {
	DescribeTable("returns correct rank",
		func(role string, expected int) {
			Expect(GrafanaRoleRank(role)).To(Equal(expected))
		},
		Entry("GrafanaAdmin", "GrafanaAdmin", 4),
		Entry("Admin", "Admin", 3),
		Entry("Editor", "Editor", 2),
		Entry("Viewer", "Viewer", 1),
		Entry("None", "None", 0),
		Entry("unknown string", "Bogus", -1),
		Entry("empty string", "", -1),
		Entry("lowercase admin", "admin", -1),
	)

	DescribeTable("GrafanaRoleTypeToString output is always recognized by GrafanaRoleRank",
		func(role extv1alpha1.GrafanaRoleType) {
			Expect(GrafanaRoleRank(GrafanaRoleTypeToString(role))).To(BeNumerically(">=", 0),
				"GrafanaRoleRank must recognize every string produced by GrafanaRoleTypeToString")
		},
		Entry("GrafanaServerAdmin", extv1alpha1.GrafanaServerAdmin),
		Entry("GrafanaAdmin", extv1alpha1.GrafanaAdmin),
		Entry("GrafanaEditor", extv1alpha1.GrafanaEditor),
		Entry("GrafanaViewer", extv1alpha1.GrafanaViewer),
		Entry("GrafanaNone", extv1alpha1.GrafanaNone),
	)

	It("GrafanaRoleTypeToString defaults to Viewer for unknown GrafanaRoleType values", func() {
		unknown := extv1alpha1.GrafanaRoleType("future-role")
		Expect(GrafanaRoleTypeToString(unknown)).To(Equal(RoleStringViewer),
			"unknown GrafanaRoleType should silently default to Viewer")
	})
})

var _ = Describe("TruncateMessage", Label("unit"), func() {
	DescribeTable("keeps a message within the limit, and cuts at a rune boundary",
		func(msg string, limit int, want string) {
			got := TruncateMessage(msg, limit)
			Expect(len(got)).To(BeNumerically("<=", max(limit, len(want))))
			Expect(utf8.ValidString(got)).To(BeTrue())
			Expect(got).To(Equal(want))
		},
		Entry("short message", "abc", 100, "abc"),
		Entry("exactly the limit", strings.Repeat("a", 60), 60, strings.Repeat("a", 60)),
		// The note is 49 bytes, so a limit of 60 keeps 11 bytes of the message.
		Entry("long message", strings.Repeat("a", 100), 60, strings.Repeat("a", 11)+TruncatedNote),
		// "é" takes bytes 10 and 11; a cut after byte 11 would split it.
		Entry("multi-byte rune at the cut", strings.Repeat("a", 10)+"é"+strings.Repeat("a", 100), 60, strings.Repeat("a", 10)+TruncatedNote),
		Entry("limit below the note", strings.Repeat("a", 100), 10, TruncatedNote),
	)
})
