/*
Copyright 2025 Stakater.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package grafana

import (
	"context"
	"errors"
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// processOrgMappings reproduces the core org CRUD loop from OrganisationsReconciler.Reconcile.
// It takes the same inputs the loop receives after getTenantsAndOrgs returns:
// the Grafana API client, the resolved tenant-org mappings, and the vars to update.
// This allows unit-testing the create/delete/active logic in isolation from getApiClient.
func processOrgMappings(ctx context.Context, apiClient api.Client, mappings []*extv1alpha1.TenantOrg, vars *extv1alpha1.OperatorReconcileVars) (metav1.ConditionStatus, error) {
	vars.Organisations = mappings

	// Iterate over a snapshot so DelOrg doesn't corrupt the range.
	snapshot := make([]*extv1alpha1.TenantOrg, len(mappings))
	copy(snapshot, mappings)

	var errs []error
	for _, mapping := range snapshot {
		if mapping.Status == extv1alpha1.TenantOrgStatusDelete {
			resp, err := apiClient.DeleteOrganization(ctx, mapping.OrgID64)
			if err != nil {
				vars.RecordTenantError(mapping.Name, err)
				errs = append(errs, fmt.Errorf("delete org %s: %w", mapping.Name, err))
				continue
			}
			_ = resp.Message // logged in production; no-op here
			vars.DelOrg(mapping)
			continue
		}
		if mapping.Status == extv1alpha1.TenantOrgStatusActive {
			vars.MarkTenantSynced(mapping.Name, time.Now())
			continue
		}
		// Status == Create
		orgPayload := map[string]any{"name": mapping.Name}
		resp, err := apiClient.CreateOrganization(ctx, orgPayload)
		if err != nil {
			vars.RecordTenantError(mapping.Name, err)
			errs = append(errs, fmt.Errorf("create org %s: %w", mapping.Name, err))
			continue
		}
		orgId, err := resp.OrgId.Int64()
		if err != nil {
			vars.RecordTenantError(mapping.Name, err)
			errs = append(errs, fmt.Errorf("org %s: convert orgID: %w", mapping.Name, err))
			continue
		}
		orgIdInt := int(orgId)
		vars.UpdateOrg(extv1alpha1.NewTenantOrgStatus(mapping.Name, orgIdInt, extv1alpha1.TenantOrgStatusActive))
		vars.MarkTenantSynced(mapping.Name, time.Now())
	}

	// Filter to only Active orgs with valid IDs
	activeOrgs := make([]*extv1alpha1.TenantOrg, 0, len(vars.Organisations))
	for _, org := range vars.Organisations {
		if org.Status == extv1alpha1.TenantOrgStatusActive && org.OrgID64 > 0 {
			activeOrgs = append(activeOrgs, org)
		}
	}
	vars.Organisations = activeOrgs

	if len(errs) > 0 && len(activeOrgs) == 0 {
		return metav1.ConditionFalse, errors.Join(errs...)
	}
	return metav1.ConditionTrue, nil
}

var _ = Describe("Grafana Reconciler 'Organisations'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("organisations"), func() {
		ctrlReq := ctrl.Request{}
		vars := &extv1alpha1.OperatorReconcileVars{}
		testUtil := utils.NewTestUtils()
		mockClient := utils.NewMockGrafanaClient()

		BeforeAll(func() {
			ResetApiClientCache()
			testHelper.ContextBeforeAllHttpTest()
			testHelper.ContextBeforeAll()
		})
		AfterAll(func() {
			testHelper.ContextAfterAllHttpTest()
			testHelper.ContextAfterAll()
		})

		It("Should complete without error", func() {
			By("creating the custom resource for the Kind Grafana Extension")
			ge := &extv1alpha1.Grafana{}
			err := utils.InstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), string(extv1alpha1.ClusterModeDisabled), ge)
			Expect(err).NotTo(HaveOccurred())
			Expect(ge).NotTo(BeNil())

			secretNamespaced := client.ObjectKey{Namespace: testHelper.GetGrafana().GetNamespace(), Name: testHelper.GetGrafana().GetName() + "-admin-credentials"}
			credentials := &corev1.Secret{}
			err = testHelper.GetGlobals().GetK8sWatchClient().Get(context.TODO(), secretNamespaced, credentials)
			Expect(err).ToNot(HaveOccurred())

			r := NewOrganisationsReconciler(reconcilers.ReconcilerDeps{
				Client:    testHelper.GetGlobals().GetK8sWatchClient(),
				APIReader: testHelper.GetGlobals().GetK8sWatchClient(),
			})
			Expect(r).NotTo(BeNil())

			status, err := r.Reconcile(context.TODO(), ge, vars, testHelper.GetScheme(), ctrlReq)
			Expect(err).ShouldNot(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			client := api.NewHTTPClient(
				testHelper.GetServer().URL,
				string(credentials.Data["GF_SECURITY_ADMIN_USER"]),
				string(credentials.Data["GF_SECURITY_ADMIN_PASSWORD"]),
			)
			Expect(client).NotTo(BeNil())

			By("removing the custom resource for the Kind Grafana Extension")
			err = utils.UninstallGrafanaExtension(testHelper.GetGlobals().GetK8sWatchClient(), testHelper.GetExtension().GetNamespacedName())
			Expect(err).NotTo(HaveOccurred())
		})

		It("Should handle organization creation with mock client", func() {
			By("setting up test data using test utilities")
			testTenant := testUtil.CreateTestTenant("test-tenant", "test-namespace")
			Expect(testTenant).NotTo(BeNil())
			Expect(testTenant.Name).To(Equal("test-tenant"))
			Expect(testTenant.Spec.AccessControl.Owners.Users).To(ContainElements("owner1", "owner2"))

			testGrafana := testUtil.CreateTestGrafanaExtension("test-grafana", "test-namespace", "grafana-instance", "grafana-system")
			Expect(testGrafana).NotTo(BeNil())
			Expect(testGrafana.Spec.Server.Name).To(Equal("grafana-instance"))

			By("testing organization operations with mock client")
			// Test GetAllOrganizations
			organizations := testUtil.CreateTestOrganizations()
			mockClient.Organizations = organizations

			ctx := context.Background()
			result, err := mockClient.GetAllOrganizations(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(result).To(HaveLen(4))
			Expect(result[0].Name).To(Equal("Main Org."))
			Expect(mockClient.CallCount["GetAllOrganizations"]).To(Equal(1))

			By("testing organization creation")
			createResp, err := mockClient.CreateOrganization(ctx, map[string]string{"name": "new-org"})
			Expect(err).NotTo(HaveOccurred())
			Expect(createResp).NotTo(BeNil())
			Expect(createResp.Message).To(Equal("Organization created"))
			Expect(mockClient.CallCount["CreateOrganization"]).To(Equal(1))

			By("testing error scenarios")
			mockClient.SetError(true, "connection failed")
			_, err = mockClient.GetAllOrganizations(ctx)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("connection failed"))

			// Reset for cleanup
			mockClient.Reset()
		})
	})

	// ---- Unit-level tests for the organisation reconcile CRUD loop ----
	//
	// These tests use FullMockGrafanaClient to exercise the core create/delete/active
	// logic in the Reconcile method without requiring a live HTTP mock server or
	// the full getApiClient flow.  The helper processOrgMappings mirrors the loop
	// in OrganisationsReconciler.Reconcile so each scenario can be tested in isolation.
	Context("Organisation reconcile loop with FullMockGrafanaClient", Label("unit"), Label("organisations"), func() {
		var (
			mock *utils.FullMockGrafanaClient
			ctx  context.Context
		)

		BeforeEach(func() {
			mock = utils.NewFullMockGrafanaClient()
			ctx = context.Background()
		})

		It("Should create organization when mapping status is Create", func() {
			By("building a mapping with Create status")
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("new-tenant", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying CreateOrganization was called")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(1))
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(0))

			By("verifying vars were updated with the new org")
			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("new-tenant"))
			Expect(vars.Organisations[0].Status).To(Equal(extv1alpha1.TenantOrgStatusActive))
			Expect(vars.Organisations[0].OrgID).To(BeNumerically(">", 0))

			By("verifying tenant was marked as synced")
			Expect(vars.TenantLastSync).To(HaveKey("new-tenant"))
		})

		It("Should delete organization when mapping status is Delete", func() {
			By("building a mapping with Delete status")
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("orphan-org", 5, extv1alpha1.TenantOrgStatusDelete),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying DeleteOrganization was called with correct org ID")
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(1))
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(0))

			By("verifying the org was removed from vars")
			Expect(vars.Organisations).To(BeEmpty())
		})

		It("Should mark active organizations as synced without API calls", func() {
			By("building a mapping with Active status")
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("existing-tenant", 3, extv1alpha1.TenantOrgStatusActive),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying no Create or Delete API calls were made")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(0))
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(0))

			By("verifying the org remains in vars unchanged")
			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("existing-tenant"))
			Expect(vars.Organisations[0].OrgID).To(Equal(3))
			Expect(vars.Organisations[0].Status).To(Equal(extv1alpha1.TenantOrgStatusActive))

			By("verifying tenant was marked as synced")
			Expect(vars.TenantLastSync).To(HaveKey("existing-tenant"))
		})

		It("Should handle CreateOrganization error", func() {
			By("injecting error for CreateOrganization")
			mock.SetError("CreateOrganization", fmt.Errorf("connection refused"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("failing-tenant", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("connection refused"))
			Expect(status).To(Equal(metav1.ConditionFalse))

			By("verifying CreateOrganization was attempted")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(1))

			By("verifying error was recorded in vars")
			Expect(vars.TenantErrors).To(HaveKey("failing-tenant"))
			Expect(vars.TenantErrors["failing-tenant"]).To(ContainSubstring("connection refused"))
		})

		It("Should handle DeleteOrganization error", func() {
			By("injecting error for DeleteOrganization")
			mock.SetError("DeleteOrganization", fmt.Errorf("forbidden: insufficient permissions"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("orphan-org", 7, extv1alpha1.TenantOrgStatusDelete),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("forbidden: insufficient permissions"))
			Expect(status).To(Equal(metav1.ConditionFalse))

			By("verifying DeleteOrganization was attempted")
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(1))

			By("verifying error was recorded in vars")
			Expect(vars.TenantErrors).To(HaveKey("orphan-org"))
			Expect(vars.TenantErrors["orphan-org"]).To(ContainSubstring("forbidden"))

			By("verifying the failed-to-delete org is filtered out (not Active with valid OrgID)")
			// After error aggregation fix, vars.Organisations only keeps Active orgs with OrgID64 > 0.
			// A Delete-status org that failed deletion is filtered out.
			Expect(vars.Organisations).To(HaveLen(0))
		})

		It("Should handle mixed statuses: Active, Create, Delete", func() {
			By("building mappings with all three statuses")
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("active-tenant", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("new-tenant", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("orphan-org", 10, extv1alpha1.TenantOrgStatusDelete),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying correct API calls for each status")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(1))
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(1))

			By("verifying vars state after processing")
			// The deleted org should be removed, active and created should remain
			Expect(vars.Organisations).To(HaveLen(2))

			orgNames := map[string]extv1alpha1.TenantOrgStatus{}
			for _, org := range vars.Organisations {
				orgNames[org.Name] = org.Status
			}

			Expect(orgNames).To(HaveKey("active-tenant"))
			Expect(orgNames["active-tenant"]).To(Equal(extv1alpha1.TenantOrgStatusActive))
			Expect(orgNames).To(HaveKey("new-tenant"))
			Expect(orgNames["new-tenant"]).To(Equal(extv1alpha1.TenantOrgStatusActive)) // updated from Create to Active
			Expect(orgNames).NotTo(HaveKey("orphan-org"))

			By("verifying synced tenants")
			Expect(vars.TenantLastSync).To(HaveKey("active-tenant"))
			Expect(vars.TenantLastSync).To(HaveKey("new-tenant"))
		})

		It("Should handle multiple Create mappings", func() {
			By("building multiple Create mappings")
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("tenant-alpha", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("tenant-beta", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("tenant-gamma", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying CreateOrganization was called for each tenant")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(3))

			By("verifying all orgs are now Active")
			Expect(vars.Organisations).To(HaveLen(3))
			for _, org := range vars.Organisations {
				Expect(org.Status).To(Equal(extv1alpha1.TenantOrgStatusActive))
				Expect(org.OrgID).To(BeNumerically(">", 0))
			}

			By("verifying all tenants marked as synced")
			Expect(vars.TenantLastSync).To(HaveLen(3))
			Expect(vars.TenantLastSync).To(HaveKey("tenant-alpha"))
			Expect(vars.TenantLastSync).To(HaveKey("tenant-beta"))
			Expect(vars.TenantLastSync).To(HaveKey("tenant-gamma"))
		})

		It("Should handle multiple Delete mappings", func() {
			By("building multiple Delete mappings")
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("orphan-a", 4, extv1alpha1.TenantOrgStatusDelete),
				extv1alpha1.NewTenantOrgStatus("orphan-b", 5, extv1alpha1.TenantOrgStatusDelete),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying DeleteOrganization was called for each orphan")
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(2))

			By("verifying all orgs were removed from vars")
			Expect(vars.Organisations).To(BeEmpty())
		})

		It("Should continue processing remaining orgs on Create error (partial success)", func() {
			By("injecting error for CreateOrganization")
			mock.SetError("CreateOrganization", fmt.Errorf("server error 500"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("active-ok", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("will-fail", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("also-fails", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			// Partial success: active-ok is Active, so return ConditionTrue
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying BOTH CreateOrganization attempts were made (no early exit)")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(2))

			By("verifying the active org was synced")
			Expect(vars.TenantLastSync).To(HaveKey("active-ok"))
			Expect(vars.TenantLastSync).NotTo(HaveKey("will-fail"))
			Expect(vars.TenantLastSync).NotTo(HaveKey("also-fails"))

			By("verifying errors recorded for both failing tenants")
			Expect(vars.TenantErrors).To(HaveKey("will-fail"))
			Expect(vars.TenantErrors).To(HaveKey("also-fails"))

			By("verifying only the active org remains in vars.Organisations")
			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("active-ok"))
		})

		It("Should continue processing on Delete error (error aggregation)", func() {
			By("injecting error for DeleteOrganization")
			mock.SetError("DeleteOrganization", fmt.Errorf("network timeout"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("orphan-fail", 8, extv1alpha1.TenantOrgStatusDelete),
				extv1alpha1.NewTenantOrgStatus("to-create", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			// to-create should succeed → partial success → ConditionTrue
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying both Delete and Create were attempted")
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(1))
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(1))

			By("verifying error recorded for delete failure")
			Expect(vars.TenantErrors).To(HaveKey("orphan-fail"))
		})

		It("Should handle empty mappings list", func() {
			mappings := []*extv1alpha1.TenantOrg{}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying no API calls were made")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(0))
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(0))

			By("verifying vars has empty organisations")
			Expect(vars.Organisations).To(BeEmpty())
		})

		It("Should use custom CreateOrgResponse when set", func() {
			By("setting a custom response with a specific org ID")
			mock.CreateOrgResponse = &api.GrafanaOrganizationResponse{
				OrgId:   "42",
				Message: "Organization created",
			}

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("custom-id-tenant", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying the org ID was set from the custom response")
			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].OrgID).To(Equal(42))
			Expect(vars.Organisations[0].OrgID64).To(Equal(int64(42)))
		})

		It("Should handle invalid OrgId in CreateOrganization response", func() {
			By("setting a response with non-numeric OrgId")
			mock.CreateOrgResponse = &api.GrafanaOrganizationResponse{
				OrgId:   "not-a-number",
				Message: "Organization created",
			}

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("bad-response-tenant", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).To(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionFalse))

			By("verifying error was recorded")
			Expect(vars.TenantErrors).To(HaveKey("bad-response-tenant"))
		})

		It("Should handle org-specific DeleteOrganization error via SetOrgError", func() {
			By("injecting error only for org ID 5")
			mock.SetOrgError("DeleteOrganization", 5, fmt.Errorf("org 5 locked"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("deletable-org", 3, extv1alpha1.TenantOrgStatusDelete),
				extv1alpha1.NewTenantOrgStatus("locked-org", 5, extv1alpha1.TenantOrgStatusDelete),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			// Both orgs are Delete-status, none are Active → all failed → ConditionFalse
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("org 5 locked"))
			Expect(status).To(Equal(metav1.ConditionFalse))

			By("verifying both delete attempts were made")
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(2))

			By("verifying only Active orgs remain (both Delete-status orgs filtered out)")
			Expect(vars.Organisations).To(BeEmpty())

			By("verifying error recorded for locked-org")
			Expect(vars.TenantErrors).To(HaveKey("locked-org"))
		})

		It("Should correctly track call log entries", func() {
			By("processing a mix of operations")
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("active-org", 2, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("new-org", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("dead-org", 9, extv1alpha1.TenantOrgStatusDelete),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying call log contains the expected entries in order")
			Expect(len(mock.CallLog)).To(Equal(2)) // Create + Delete (Active makes no API call)

			methods := make([]string, len(mock.CallLog))
			for i, entry := range mock.CallLog {
				methods[i] = entry.Method
			}
			Expect(methods).To(ContainElement("CreateOrganization"))
			Expect(methods).To(ContainElement("DeleteOrganization"))
		})

		It("Should update vars.Organisations correctly for created orgs", func() {
			By("creating an org and verifying the full TenantOrg update")
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("verify-org", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying TenantOrg was updated from Create to Active with assigned OrgID")
			org := vars.Organisations[0]
			Expect(org.Name).To(Equal("verify-org"))
			Expect(org.Status).To(Equal(extv1alpha1.TenantOrgStatusActive))
			// The FullMockGrafanaClient assigns OrgId = len(Organizations) + 1, which is 1
			// since Organizations starts empty
			Expect(org.OrgID).To(Equal(1))
			Expect(org.OrgID64).To(Equal(int64(1)))
		})
	})

	// ---- Integration tests using getTenantsAndOrgs + processOrgMappings ----
	//
	// These tests verify the full pipeline: K8s tenant lookup -> org mapping -> CRUD loop.
	// They use buildFakeK8sClient (from common_test.go) and FullMockGrafanaClient to
	// simulate realistic scenarios without needing an HTTP server.
	Context("Organisation reconcile end-to-end with mock client", Label("unit"), Label("organisations"), Label("e2e-mock"), func() {
		var (
			mock *utils.FullMockGrafanaClient
			ctx  context.Context
		)

		BeforeEach(func() {
			mock = utils.NewFullMockGrafanaClient()
			ctx = context.Background()
		})

		It("Should create orgs for new tenants not in Grafana", func() {
			By("setting up K8s with tenants but no matching Grafana orgs")
			k8s := buildFakeK8sClient(
				newTenantObj("tenant-x"),
				newTenantObj("tenant-y"),
			)
			mock.Organizations = []*api.GrafanaOrganization{
				{Id: 1, Name: "Main Org."},
			}

			mappings, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(mappings).To(HaveLen(2))

			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying both orgs were created")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(2))
			Expect(vars.Organisations).To(HaveLen(2))
			for _, org := range vars.Organisations {
				Expect(org.Status).To(Equal(extv1alpha1.TenantOrgStatusActive))
			}
		})

		It("Should delete orphan orgs that have no tenant", func() {
			By("setting up Grafana with orgs but no matching K8s tenants")
			k8s := buildFakeK8sClient() // no tenants
			mock.Organizations = []*api.GrafanaOrganization{
				{Id: 1, Name: "Main Org."},
				{Id: 2, Name: "stale-org"},
				{Id: 3, Name: "another-stale"},
			}

			mappings, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(mappings).To(HaveLen(2)) // stale-org and another-stale (Main Org. skipped)

			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying both orphan orgs were deleted")
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(2))
			Expect(vars.Organisations).To(BeEmpty())
		})

		It("Should leave active orgs untouched when tenant and org match", func() {
			By("setting up matching tenants and orgs")
			k8s := buildFakeK8sClient(
				newTenantObj("my-team"),
			)
			mock.Organizations = []*api.GrafanaOrganization{
				{Id: 1, Name: "Main Org."},
				{Id: 2, Name: "my-team"},
			}

			mappings, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(mappings).To(HaveLen(1))
			Expect(mappings[0].Status).To(Equal(extv1alpha1.TenantOrgStatusActive))

			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying no Create or Delete calls were made")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(0))
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(0))

			By("verifying the org remains with correct ID")
			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].OrgID).To(Equal(2))
			Expect(vars.TenantLastSync).To(HaveKey("my-team"))
		})

		It("Should handle realistic mixed scenario", func() {
			By("setting up tenants and orgs with Active, Create, and Delete cases")
			k8s := buildFakeK8sClient(
				newTenantObj("existing-team"),  // matches org id=2 -> Active
				newTenantObj("brand-new-team"), // no matching org -> Create
			)
			mock.Organizations = []*api.GrafanaOrganization{
				{Id: 1, Name: "Main Org."},     // skipped (default)
				{Id: 2, Name: "existing-team"}, // matches tenant -> Active
				{Id: 3, Name: "departed-team"}, // no matching tenant -> Delete
			}

			mappings, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).NotTo(HaveOccurred())
			Expect(mappings).To(HaveLen(3))

			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("verifying API calls")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(1))
			Expect(mock.GetCallCount("DeleteOrganization")).To(Equal(1))

			By("verifying final state")
			// existing-team (Active) + brand-new-team (Created->Active) = 2 remaining
			// departed-team (Deleted) removed
			Expect(vars.Organisations).To(HaveLen(2))

			orgNames := map[string]bool{}
			for _, org := range vars.Organisations {
				orgNames[org.Name] = true
				Expect(org.Status).To(Equal(extv1alpha1.TenantOrgStatusActive))
			}
			Expect(orgNames).To(HaveKey("existing-team"))
			Expect(orgNames).To(HaveKey("brand-new-team"))
			Expect(orgNames).NotTo(HaveKey("departed-team"))
		})

		It("Should fail gracefully when Grafana API is unreachable during mapping", func() {
			By("injecting error for GetAllOrganizations")
			mock.SetError("GetAllOrganizations", fmt.Errorf("connection refused"))

			k8s := buildFakeK8sClient(newTenantObj("some-tenant"))

			_, err := getTenantsAndOrgs(ctx, k8s, mock)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("connection refused"))
		})
	})

	// ---- Direct mock-client tests for organisation operations ----
	//
	// These tests exercise the FullMockGrafanaClient methods directly to verify
	// error injection, call tracking, health checks, and per-org error behaviour.
	// They complement the processOrgMappings-based tests above by focusing on
	// individual API call semantics rather than the full CRUD loop.
	Context("Organisation operations with mock client", Label("reconciler"), Label("organisations"), Label("unit"), func() {
		var (
			mockClient *utils.FullMockGrafanaClient
			ctx        context.Context
		)

		BeforeEach(func() {
			mockClient = utils.NewFullMockGrafanaClient()
			ctx = context.Background()
		})

		It("should delete org when status is Delete", func() {
			By("creating an org mapping with Delete status and OrgID=5")
			mapping := extv1alpha1.NewTenantOrgStatus("delete-me", 5, extv1alpha1.TenantOrgStatusDelete)
			Expect(mapping.Status).To(Equal(extv1alpha1.TenantOrgStatusDelete))
			Expect(mapping.OrgID).To(Equal(5))

			By("calling DeleteOrganization on the mock client")
			resp, err := mockClient.DeleteOrganization(ctx, 5)
			Expect(err).NotTo(HaveOccurred())
			Expect(resp).NotTo(BeNil())
			Expect(resp.Message).To(Equal("Organization deleted"))

			By("verifying call count")
			Expect(mockClient.GetCallCount("DeleteOrganization")).To(Equal(1))
		})

		It("should create org when status is Create", func() {
			By("calling CreateOrganization with a name payload")
			resp, err := mockClient.CreateOrganization(ctx, map[string]any{"name": "new-org"})
			Expect(err).NotTo(HaveOccurred())
			Expect(resp).NotTo(BeNil())

			By("verifying response has OrgId and Message")
			orgId, parseErr := resp.OrgId.Int64()
			Expect(parseErr).NotTo(HaveOccurred())
			Expect(orgId).To(BeNumerically(">", 0))
			Expect(resp.Message).To(Equal("Organization created"))

			By("verifying call count")
			Expect(mockClient.GetCallCount("CreateOrganization")).To(Equal(1))
		})

		It("should return error when CreateOrganization fails", func() {
			By("injecting a global error for CreateOrganization")
			mockClient.SetError("CreateOrganization", fmt.Errorf("connection refused"))

			By("calling CreateOrganization and expecting an error")
			resp, err := mockClient.CreateOrganization(ctx, map[string]any{"name": "will-fail"})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("connection refused"))
			Expect(resp).To(BeNil())
		})

		It("should return error when DeleteOrganization fails", func() {
			By("injecting a global error for DeleteOrganization")
			mockClient.SetError("DeleteOrganization", fmt.Errorf("permission denied"))

			By("calling DeleteOrganization and expecting an error")
			resp, err := mockClient.DeleteOrganization(ctx, 5)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("permission denied"))
			Expect(resp).To(BeNil())
		})

		It("should track call counts accurately", func() {
			By("calling GetAllOrganizations, CreateOrganization, and DeleteOrganization")
			_, _ = mockClient.GetAllOrganizations(ctx)
			_, _ = mockClient.CreateOrganization(ctx, map[string]any{"name": "org-a"})
			_, _ = mockClient.DeleteOrganization(ctx, 1)

			By("verifying each call count matches exactly one invocation")
			Expect(mockClient.GetCallCount("GetAllOrganizations")).To(Equal(1))
			Expect(mockClient.GetCallCount("CreateOrganization")).To(Equal(1))
			Expect(mockClient.GetCallCount("DeleteOrganization")).To(Equal(1))
		})

		It("should handle mixed org operations", func() {
			By("pre-populating Organizations with active and orphan entries")
			mockClient.Organizations = []*api.GrafanaOrganization{
				{Id: 2, Name: "active"},
				{Id: 3, Name: "orphan"},
			}

			By("calling GetAllOrganizations to list existing orgs")
			orgs, err := mockClient.GetAllOrganizations(ctx)
			Expect(err).NotTo(HaveOccurred())
			Expect(orgs).To(HaveLen(2))

			By("creating a new org")
			createResp, err := mockClient.CreateOrganization(ctx, map[string]any{"name": "brand-new"})
			Expect(err).NotTo(HaveOccurred())
			Expect(createResp.Message).To(Equal("Organization created"))

			By("deleting the orphan org")
			delResp, err := mockClient.DeleteOrganization(ctx, 3)
			Expect(err).NotTo(HaveOccurred())
			Expect(delResp.Message).To(Equal("Organization deleted"))

			By("verifying all call counts")
			Expect(mockClient.GetCallCount("GetAllOrganizations")).To(Equal(1))
			Expect(mockClient.GetCallCount("CreateOrganization")).To(Equal(1))
			Expect(mockClient.GetCallCount("DeleteOrganization")).To(Equal(1))
		})

		It("should return health check error when not healthy", func() {
			By("marking the mock as unhealthy")
			mockClient.Healthy = false

			By("calling GetHealth and expecting an error")
			health, err := mockClient.GetHealth(ctx)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("health check failed"))
			Expect(health).To(BeNil())
		})

		It("should support per-org error injection", func() {
			By("setting an org-specific error for DeleteOrganization on org 5")
			mockClient.SetOrgError("DeleteOrganization", 5, fmt.Errorf("org 5 locked"))

			By("deleting org 5 and expecting an error")
			resp5, err5 := mockClient.DeleteOrganization(ctx, 5)
			Expect(err5).To(HaveOccurred())
			Expect(err5.Error()).To(ContainSubstring("org 5 locked"))
			Expect(resp5).To(BeNil())

			By("deleting a different org (6) and expecting success")
			resp6, err6 := mockClient.DeleteOrganization(ctx, 6)
			Expect(err6).NotTo(HaveOccurred())
			Expect(resp6).NotTo(BeNil())
			Expect(resp6.Message).To(Equal("Organization deleted"))
		})
	})

	Context("Error aggregation and partial success", Label("unit"), Label("organisations"), Label("error-aggregation"), func() {
		var (
			mock *utils.FullMockGrafanaClient
			ctx  context.Context
		)

		BeforeEach(func() {
			mock = utils.NewFullMockGrafanaClient()
			ctx = context.Background()
			mock.Reset()
		})

		It("should create all orgs when none fail", func() {
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("a", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("b", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("c", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(3))
			Expect(vars.Organisations).To(HaveLen(3))
			Expect(vars.TenantErrors).To(BeEmpty())
		})

		It("should continue processing when middle org fails (partial success)", func() {
			mock.SetError("CreateOrganization", fmt.Errorf("server error"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("active-1", 10, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("fail-create", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("active-2", 20, extv1alpha1.TenantOrgStatusActive),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			By("should return ConditionTrue since some orgs succeeded")
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("failed org should be filtered out")
			Expect(vars.Organisations).To(HaveLen(2))
			names := []string{vars.Organisations[0].Name, vars.Organisations[1].Name}
			Expect(names).To(ContainElement("active-1"))
			Expect(names).To(ContainElement("active-2"))

			By("error should be recorded for failed tenant")
			Expect(vars.TenantErrors).To(HaveKey("fail-create"))
			Expect(vars.TenantErrors).NotTo(HaveKey("active-1"))
			Expect(vars.TenantErrors).NotTo(HaveKey("active-2"))

			By("synced tenants should have timestamps")
			Expect(vars.TenantLastSync).To(HaveKey("active-1"))
			Expect(vars.TenantLastSync).To(HaveKey("active-2"))
		})

		It("should return ConditionFalse when ALL orgs fail", func() {
			mock.SetError("CreateOrganization", fmt.Errorf("total failure"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("fail-1", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("fail-2", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			Expect(err).To(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionFalse))
			Expect(vars.Organisations).To(BeEmpty())
			Expect(vars.TenantErrors).To(HaveKey("fail-1"))
			Expect(vars.TenantErrors).To(HaveKey("fail-2"))
		})

		It("should handle single failing org as all-failed", func() {
			mock.SetError("CreateOrganization", fmt.Errorf("single fail"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("only-org", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			Expect(err).To(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionFalse))
			Expect(vars.Organisations).To(BeEmpty())
		})

		It("should filter out Delete-status orgs from vars.Organisations", func() {
			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("to-delete", 5, extv1alpha1.TenantOrgStatusDelete),
				extv1alpha1.NewTenantOrgStatus("active", 10, extv1alpha1.TenantOrgStatusActive),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("deleted org should not be in vars.Organisations")
			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("active"))
		})

		It("should handle mixed Create/Delete failures with one Active", func() {
			mock.SetError("CreateOrganization", fmt.Errorf("create fail"))
			mock.SetError("DeleteOrganization", fmt.Errorf("delete fail"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("del-fail", 3, extv1alpha1.TenantOrgStatusDelete),
				extv1alpha1.NewTenantOrgStatus("active-ok", 10, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("create-fail", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			By("should succeed because active-ok is Active")
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))

			By("only active org should remain")
			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("active-ok"))

			By("errors recorded for both failures")
			Expect(vars.TenantErrors).To(HaveKey("del-fail"))
			Expect(vars.TenantErrors).To(HaveKey("create-fail"))
			Expect(vars.TenantErrors).NotTo(HaveKey("active-ok"))
		})

		It("should handle empty mappings list", func() {
			mappings := []*extv1alpha1.TenantOrg{}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(vars.Organisations).To(BeEmpty())
		})

		It("should attempt CreateOrganization for ALL Create-status orgs even when first fails", func() {
			mock.SetError("CreateOrganization", fmt.Errorf("api unavailable"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("fail-a", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("fail-b", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("fail-c", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			_, _ = processOrgMappings(ctx, mock, mappings, vars)

			By("all 3 create attempts should be made")
			Expect(mock.GetCallCount("CreateOrganization")).To(Equal(3))
		})

		It("should set TenantLastSync only for successful orgs", func() {
			mock.SetError("CreateOrganization", fmt.Errorf("fail"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("active-ok", 5, extv1alpha1.TenantOrgStatusActive),
				extv1alpha1.NewTenantOrgStatus("create-fail", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
			Expect(vars.TenantLastSync).To(HaveKey("active-ok"))
			Expect(vars.TenantLastSync).NotTo(HaveKey("create-fail"))
		})

		It("should record errors for all failed orgs in TenantErrors", func() {
			mock.SetError("CreateOrganization", fmt.Errorf("broken"))
			mock.SetError("DeleteOrganization", fmt.Errorf("locked"))

			mappings := []*extv1alpha1.TenantOrg{
				extv1alpha1.NewTenantOrgStatus("del-fail", 3, extv1alpha1.TenantOrgStatusDelete),
				extv1alpha1.NewTenantOrgStatus("create-fail-1", 0, extv1alpha1.TenantOrgStatusCreate),
				extv1alpha1.NewTenantOrgStatus("create-fail-2", 0, extv1alpha1.TenantOrgStatusCreate),
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			status, err := processOrgMappings(ctx, mock, mappings, vars)

			Expect(err).To(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionFalse))
			Expect(vars.TenantErrors).To(HaveLen(3))
			Expect(vars.TenantErrors).To(HaveKey("del-fail"))
			Expect(vars.TenantErrors).To(HaveKey("create-fail-1"))
			Expect(vars.TenantErrors).To(HaveKey("create-fail-2"))
		})
	})
})

// newTenantObj is a helper to create a minimal Tenant object for testing.
func newTenantObj(name string) mto.Tenant {
	return mto.Tenant{
		ObjectMeta: metav1.ObjectMeta{Name: name},
	}
}
