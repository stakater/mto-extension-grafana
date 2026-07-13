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
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// page2ErrSearchClient serves a full first page then errors on page 2, to prove
// searchAllPagesInOrg fails closed (discards partial data) on a mid-pagination error.
type page2ErrSearchClient struct {
	*utils.FullMockGrafanaClient
}

func (m *page2ErrSearchClient) SearchInOrg(_ context.Context, _ int64, params *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	if page, _ := strconv.Atoi(params.ToMap()["page"]); page >= 2 {
		return nil, fmt.Errorf("search failed on page 2")
	}
	full := make([]*api.GrafanaSearchResult, searchPageSize)
	for i := range full {
		full[i] = &api.GrafanaSearchResult{UID: fmt.Sprintf("d-%d", i), Type: api.GrafanaSearchTypeDashboard}
	}
	return full, nil
}

// repeatingSearchClient returns the SAME full page on every SearchInOrg call,
// ignoring the page param — simulating a Grafana build that doesn't paginate.
type repeatingSearchClient struct {
	*utils.FullMockGrafanaClient
	calls int
}

func (m *repeatingSearchClient) SearchInOrg(_ context.Context, _ int64, _ *api.GrafanaSearchParams) ([]*api.GrafanaSearchResult, error) {
	m.calls++
	page := make([]*api.GrafanaSearchResult, searchPageSize)
	for i := range page {
		page[i] = &api.GrafanaSearchResult{UID: fmt.Sprintf("d-%d", i), Type: api.GrafanaSearchTypeDashboard}
	}
	return page, nil
}

var _ = Describe("searchAllPagesInOrg — no-progress guard", Label("unit"), Label("aggregator"), func() {
	It("terminates (no infinite loop) when the server ignores page and repeats a full page", func() {
		mock := &repeatingSearchClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient()}
		r := &AggregatedViewsReconciler{apiClient: mock}

		all, err := r.searchAllPagesInOrg(context.TODO(), 2,
			api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeDashboard))

		Expect(err).NotTo(HaveOccurred())
		Expect(all).To(HaveLen(searchPageSize), "de-dup guard stops after the repeated page; no hang, no duplicates")
		Expect(mock.calls).To(Equal(2), "page 1 (all new) then page 2 (all duplicate → stop)")
	})

	It("fails closed (returns nil, err) when a later page errors — no acting on partial data", func() {
		r := &AggregatedViewsReconciler{apiClient: &page2ErrSearchClient{FullMockGrafanaClient: utils.NewFullMockGrafanaClient()}}
		all, err := r.searchAllPagesInOrg(context.TODO(), 2,
			api.NewGrafanaSearchParams().WithType(api.GrafanaSearchTypeDashboard))
		Expect(err).To(HaveOccurred())
		Expect(all).To(BeNil(), "a mid-pagination failure must discard partial data so it can't drive a mirror wipe")
	})
})
