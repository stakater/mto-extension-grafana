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

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	"github.com/stakater-ab/mto-extension-grafana/internal/components/httpclient"
)

// reapDeleteErrClient returns a configurable error from DeleteOrganization so the
// reap path's error handling (404-idempotent vs non-404-non-fatal) can be tested.
type reapDeleteErrClient struct {
	*commonMockClient
	delErr  error
	deleted []int64
}

func (m *reapDeleteErrClient) DeleteOrganization(_ context.Context, orgID int64) (*api.GrafanaDefaultResponse, error) {
	if m.delErr != nil {
		return nil, m.delErr
	}
	m.deleted = append(m.deleted, orgID)
	return nil, nil
}

// A user transiently missing from paginated GetAllUsers snapshots (offset shift
// at >1000 users) must not lose their aggregate-view org. cleanupOrphanAggregatedOrgs
// reaps an org only after its owner is absent for a WALL-CLOCK grace duration —
// not a number of reconcile cycles, which a burst window would burn in seconds.
var _ = Describe("aggregated-views org cleanup — wall-clock absence grace before reaping",
	Label("unit"), Label("aggregator"), func() {
		const crKey = "ns/cr"
		var (
			r    *AggregatedViewsReconciler
			mock *orgCleanupClient
			vars *extv1alpha1.OperatorReconcileVars
			now  time.Time
		)

		BeforeEach(func() {
			mock = &orgCleanupClient{commonMockClient: newCommonMockClient()}
			now = time.Unix(1_000_000, 0)
			r = &AggregatedViewsReconciler{
				apiClient:       mock,
				orgAbsenceGrace: 5 * time.Minute,
				nowFn:           func() time.Time { return now },
			}
			vars = &extv1alpha1.OperatorReconcileVars{
				Organisations: []*extv1alpha1.TenantOrg{
					{Name: AggregatedViewOrgName("alice"), OrgID64: 5, Status: extv1alpha1.TenantOrgStatusAggregated},
				},
			}
		})

		reap := func() { Expect(r.cleanupOrphanAggregatedOrgs(context.TODO(), crKey, vars, nil, nil)).To(BeEmpty()) }

		It("does not reap across a burst of rapid reconciles inside the grace window", func() {
			// Simulate a login-storm burst: many reconciles within a few seconds
			// (AggregatedViewsBurstInterval is 2s). A cycle-count grace would be
			// burned here; the wall-clock grace must not be.
			for i := 0; i < 10; i++ {
				reap()
				now = now.Add(2 * time.Second) // ~20s total elapsed, well under 5m
			}
			Expect(mock.deletedOrgs).To(BeEmpty(), "rapid reconciles must not exhaust a time-based grace")
		})

		It("reaps once the owner has been absent longer than the grace", func() {
			reap() // first absence recorded at `now`
			Expect(mock.deletedOrgs).To(BeEmpty())
			now = now.Add(5*time.Minute + time.Second)
			reap()
			Expect(mock.deletedOrgs).To(ConsistOf(int64(5)), "reaped after the wall-clock grace elapsed")
		})

		It("resets the timer when the owner reappears, so a flap never reaps", func() {
			present := []extv1alpha1.AggregatedViewStatus{
				{Login: "alice", OrgName: AggregatedViewOrgName("alice"), OrgID: 5, Phase: extv1alpha1.AggregatedViewPhaseActive},
			}
			reap() // absent at T0 (timer starts)
			now = now.Add(4 * time.Minute)
			// Owner reappears → timer reset.
			Expect(r.cleanupOrphanAggregatedOrgs(context.TODO(), crKey, vars, present, nil)).To(BeEmpty())
			now = now.Add(4 * time.Minute) // 8m since T0, but only 0s since the reset
			reap()
			Expect(mock.deletedOrgs).To(BeEmpty(), "a reappearance restarts the grace; total elapsed is irrelevant")
		})

		It("reaps immediately when grace is zero (directly-constructed reconciler default)", func() {
			bare := &AggregatedViewsReconciler{apiClient: mock} // orgAbsenceGrace == 0, nowFn nil → time.Now
			Expect(bare.cleanupOrphanAggregatedOrgs(context.TODO(), crKey, vars, nil, nil)).To(BeEmpty())
			Expect(mock.deletedOrgs).To(ConsistOf(int64(5)), "zero grace preserves legacy immediate-reap behavior")
		})

		It("treats a 404 on delete as a completed reap (idempotent, no error)", func() {
			absKey := crKey + "/" + AggregatedViewOrgName("alice")
			r404 := &AggregatedViewsReconciler{
				apiClient:      &reapDeleteErrClient{commonMockClient: newCommonMockClient(), delErr: &httpclient.HTTPError{Status: 404}},
				dashHashCache:  map[string]string{aggregatedDashCacheKey(crKey, 5, "m-x"): "h"},
				absentOrgSince: map[string]time.Time{},
			} // orgAbsenceGrace 0 → reap on first pass

			errs := r404.cleanupOrphanAggregatedOrgs(context.TODO(), crKey, vars, nil, nil)
			Expect(errs).To(BeEmpty(), "an already-gone org (404) must not be reported as an error")
			Expect(r404.absentOrgSince).NotTo(HaveKey(absKey), "bookkeeping pruned on idempotent reap")
			Expect(r404.dashHashCache).NotTo(HaveKey(aggregatedDashCacheKey(crKey, 5, "m-x")), "cache pruned")
		})

		It("keeps a non-404 delete failure non-fatal and retries next cycle (timer kept)", func() {
			absKey := crKey + "/" + AggregatedViewOrgName("alice")
			r400 := &AggregatedViewsReconciler{
				apiClient:      &reapDeleteErrClient{commonMockClient: newCommonMockClient(), delErr: &httpclient.HTTPError{Status: 400}},
				absentOrgSince: map[string]time.Time{},
			}

			errs := r400.cleanupOrphanAggregatedOrgs(context.TODO(), crKey, vars, nil, nil)
			Expect(errs).NotTo(BeEmpty(), "a non-404 failure is surfaced (Reconcile logs it, does not escalate to Ready=False)")
			Expect(r400.absentOrgSince).To(HaveKey(absKey), "absence timer kept so the reap retries next cycle")
		})
	})
