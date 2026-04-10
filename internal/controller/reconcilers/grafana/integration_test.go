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
	"fmt"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

// These integration tests exercise multi-stage reconciler interactions without
// envtest. They verify that status computation and OperatorReconcileVars passing
// logic work correctly across stages.
var _ = Describe("Reconciler Stage Pipeline Integration", Label("integration"), func() {

	// ---- Test 1: ComputeReady integration with stage conditions ----
	Context("ComputeReady integration with stage conditions", func() {
		It("should set Ready=True when all 5 stage conditions are True", func() {
			ext := &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-grafana",
					Namespace:  "default",
					Generation: 3,
				},
			}

			stages := []extv1alpha1.OperatorStageName{
				extv1alpha1.OperatorStageOperatorConfig,
				extv1alpha1.OperatorStageGrafanaConfig,
				extv1alpha1.OperatorStageOrganisations,
				extv1alpha1.OperatorStageSyncDatasources,
				extv1alpha1.OperatorStageSyncDashboards,
			}

			By("setting all 5 stage conditions to True")
			for _, stage := range stages {
				utils.SetCond(&ext.Status.Conditions, stage, metav1.ConditionTrue,
					extv1alpha1.ReasonSuccess, fmt.Sprintf("%s: success", stage))
			}

			By("calling RecomputeReadyInPlace")
			utils.RecomputeReadyInPlace(ext)

			By("verifying Ready condition is True")
			readyCond := utils.FindCond(ext.Status.Conditions, extv1alpha1.OperatorStageReady)
			Expect(readyCond).NotTo(BeNil())
			Expect(readyCond.Status).To(Equal(metav1.ConditionTrue))
			Expect(readyCond.Reason).To(Equal(string(extv1alpha1.ReasonSuccess)))
			Expect(readyCond.ObservedGeneration).To(Equal(int64(3)))
		})
	})

	// ---- Test 2: ComputeTenantStatus with realistic vars ----
	Context("ComputeTenantStatus with realistic vars", func() {
		It("should compute correct totals from multi-org vars", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			now := time.Now()

			By("adding multiple orgs in various states")
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("tenant-a", 2, extv1alpha1.TenantOrgStatusActive))
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("tenant-b", 3, extv1alpha1.TenantOrgStatusActive))
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("tenant-c", 0, extv1alpha1.TenantOrgStatusCreate))
			// Delete orgs should be excluded from the count
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("tenant-d", 5, extv1alpha1.TenantOrgStatusDelete))

			By("setting tenant namespaces")
			vars.SetTenantNamespace("tenant-a", "tenant-a-ns")
			vars.SetTenantNamespace("tenant-b", "tenant-b-ns")
			vars.SetTenantNamespace("tenant-c", "tenant-c-ns")

			By("marking synced tenants")
			vars.MarkTenantSynced("tenant-a", now)
			vars.MarkTenantSynced("tenant-b", now)

			By("recording an error for tenant-c")
			vars.RecordTenantError("tenant-c", fmt.Errorf("org creation failed"))

			By("computing tenant status")
			status := utils.ComputeTenantStatus(vars)

			By("verifying totals")
			// tenant-a (Active), tenant-b (Active), tenant-c (Create) = 3 total; tenant-d (Delete) is excluded
			Expect(status.TotalTenants).To(Equal(int64(3)))
			Expect(status.Reconciled).To(Equal(int64(2)))
			Expect(status.Failed).To(Equal(int64(1)))
			Expect(status.Details).To(HaveLen(3))

			By("verifying details")
			detailMap := map[string]extv1alpha1.StatusDetails{}
			for _, d := range status.Details {
				detailMap[d.Tenant] = d
			}
			Expect(detailMap["tenant-a"].Namespace).To(Equal("tenant-a-ns"))
			Expect(detailMap["tenant-a"].Error).To(BeEmpty())
			Expect(detailMap["tenant-a"].LastSyncTime).NotTo(BeEmpty())

			Expect(detailMap["tenant-b"].Namespace).To(Equal("tenant-b-ns"))
			Expect(detailMap["tenant-b"].Error).To(BeEmpty())

			Expect(detailMap["tenant-c"].Namespace).To(Equal("tenant-c-ns"))
			Expect(detailMap["tenant-c"].Error).To(ContainSubstring("org creation failed"))
		})
	})

	// ---- Test 3: Stage pipeline vars passing ----
	Context("Stage pipeline vars passing", func() {
		It("should accumulate data across simulated stages", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}

			By("simulating OperatorConfig stage populating vars.Idp")
			vars.Idp = extv1alpha1.SsoInlineSpec{
				Issuer:       "https://idp.example.com",
				ClientID:     "grafana-client",
				ClientSecret: "secret-123",
				RedirectURI:  "https://grafana.example.com/login/generic_oauth",
				Scope:        "openid email profile groups offline_access",
			}

			By("simulating Organisations stage populating vars.Organisations")
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("team-alpha", 2, extv1alpha1.TenantOrgStatusActive))
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("team-beta", 3, extv1alpha1.TenantOrgStatusActive))
			vars.SetTenantNamespace("team-alpha", "team-alpha-ns")
			vars.SetTenantNamespace("team-beta", "team-beta-ns")
			vars.MarkTenantSynced("team-alpha", time.Now())
			vars.MarkTenantSynced("team-beta", time.Now())

			By("simulating Datasources stage populating vars.Datasources")
			vars.Datasources = map[string]string{
				"prom-uid-123": "prometheus",
				"loki-uid-456": "loki",
			}

			By("simulating Dashboards stage populating vars.Dashboards")
			vars.Dashboards = map[string]string{
				"overview": "dash-uid-001",
				"alerts":   "dash-uid-002",
			}

			By("verifying all fields are correctly accumulated")
			Expect(vars.Idp.Issuer).To(Equal("https://idp.example.com"))
			Expect(vars.Idp.ClientID).To(Equal("grafana-client"))
			Expect(vars.Idp.Scope).To(ContainSubstring("openid"))

			Expect(vars.Organisations).To(HaveLen(2))
			Expect(vars.Organisations[0].Name).To(Equal("team-alpha"))
			Expect(vars.Organisations[0].OrgID).To(Equal(2))
			Expect(vars.Organisations[0].Status).To(Equal(extv1alpha1.TenantOrgStatusActive))
			Expect(vars.Organisations[1].Name).To(Equal("team-beta"))

			Expect(vars.TenantNamespaces).To(HaveLen(2))
			Expect(vars.TenantNamespaces["team-alpha"]).To(Equal("team-alpha-ns"))
			Expect(vars.TenantNamespaces["team-beta"]).To(Equal("team-beta-ns"))

			Expect(vars.TenantLastSync).To(HaveLen(2))
			Expect(vars.TenantLastSync).To(HaveKey("team-alpha"))
			Expect(vars.TenantLastSync).To(HaveKey("team-beta"))

			Expect(vars.Datasources).To(HaveLen(2))
			Expect(vars.Datasources["prom-uid-123"]).To(Equal("prometheus"))
			Expect(vars.Datasources["loki-uid-456"]).To(Equal("loki"))

			Expect(vars.Dashboards).To(HaveLen(2))
			Expect(vars.Dashboards["overview"]).To(Equal("dash-uid-001"))
			Expect(vars.Dashboards["alerts"]).To(Equal("dash-uid-002"))

			By("verifying ComputeTenantStatus sees the accumulated data")
			status := utils.ComputeTenantStatus(vars)
			Expect(status.TotalTenants).To(Equal(int64(2)))
			Expect(status.Reconciled).To(Equal(int64(2)))
			Expect(status.Failed).To(Equal(int64(0)))
		})
	})

	// ---- Test 4: Partial failure status reporting ----
	Context("Partial failure status reporting", func() {
		It("should report Ready=False when some conditions have errors", func() {
			ext := &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-grafana-partial",
					Namespace:  "default",
					Generation: 5,
				},
			}

			By("setting 3 conditions True")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageOperatorConfig,
				metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "OperatorConfig: success")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageGrafanaConfig,
				metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "GrafanaConfig: success")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageOrganisations,
				metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "Organisations: success")

			By("setting 1 condition False with Error")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageSyncDatasources,
				metav1.ConditionFalse, extv1alpha1.ReasonError, "datasource sync failed: connection refused")

			By("setting 1 condition Unknown")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageSyncDashboards,
				metav1.ConditionUnknown, extv1alpha1.ReasonReconciling, "SyncDashboards: Reconciling")

			By("calling RecomputeReadyInPlace")
			utils.RecomputeReadyInPlace(ext)

			By("verifying Ready=Unknown (because one condition is Unknown)")
			readyCond := utils.FindCond(ext.Status.Conditions, extv1alpha1.OperatorStageReady)
			Expect(readyCond).NotTo(BeNil())
			// ComputeReady checks Unknown first, so it should be Unknown
			Expect(readyCond.Status).To(Equal(metav1.ConditionUnknown))
			Expect(readyCond.Reason).To(Equal(string(extv1alpha1.ReasonWaitingDependencies)))
		})

		It("should report Ready=False with Error reason when no Unknown but has Error", func() {
			ext := &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-grafana-error",
					Namespace:  "default",
					Generation: 7,
				},
			}

			By("setting 4 conditions True and 1 False with Error")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageOperatorConfig,
				metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "success")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageGrafanaConfig,
				metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "success")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageOrganisations,
				metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "success")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageSyncDatasources,
				metav1.ConditionFalse, extv1alpha1.ReasonError, "failed to sync datasource")
			utils.SetCond(&ext.Status.Conditions, extv1alpha1.OperatorStageSyncDashboards,
				metav1.ConditionTrue, extv1alpha1.ReasonSuccess, "success")

			By("calling RecomputeReadyInPlace")
			utils.RecomputeReadyInPlace(ext)

			By("verifying Ready=False with Error reason")
			readyCond := utils.FindCond(ext.Status.Conditions, extv1alpha1.OperatorStageReady)
			Expect(readyCond).NotTo(BeNil())
			Expect(readyCond.Status).To(Equal(metav1.ConditionFalse))
			Expect(readyCond.Reason).To(Equal(string(extv1alpha1.ReasonError)))
			Expect(readyCond.ObservedGeneration).To(Equal(int64(7)))
		})
	})

	// ---- Test 4b: PartialSuccess condition message includes error details ----
	Context("PartialSuccess condition message with TenantErrors", func() {
		It("should include error details in condition message when TenantErrors exist", func() {
			ext := &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-grafana-partial-msg",
					Namespace:  "default",
					Generation: 3,
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			vars.RecordTenantError("prom-2", fmt.Errorf("duplicate datasource UID \"shared-uid\": GrafanaDatasource \"prom-2\" conflicts with \"prom-1\""))

			By("simulating what the controller does when TenantErrors is non-empty")
			stage := extv1alpha1.OperatorStageSyncDatasources
			stageStatus := metav1.ConditionTrue
			reason := extv1alpha1.ReasonPartialSuccess
			errMsgs := make([]string, 0, len(vars.TenantErrors))
			for key, msg := range vars.TenantErrors {
				errMsgs = append(errMsgs, fmt.Sprintf("%s: %s", key, msg))
			}
			stageMsg := fmt.Sprintf("%s: %s; errors: %s", stage, stageStatus, strings.Join(errMsgs, "; "))
			utils.SetCondGen(ext, stage, stageStatus, reason, stageMsg)

			By("verifying the condition has the right reason and message")
			cond := utils.FindCond(ext.Status.Conditions, stage)
			Expect(cond).NotTo(BeNil())
			Expect(cond.Reason).To(Equal(string(extv1alpha1.ReasonPartialSuccess)))
			Expect(cond.Message).To(ContainSubstring("duplicate datasource UID"))
			Expect(cond.Message).To(ContainSubstring("prom-2"))
			Expect(cond.Message).To(ContainSubstring("shared-uid"))
		})

		It("should not include errors in condition message when TenantErrors is empty", func() {
			ext := &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-grafana-clean",
					Namespace:  "default",
					Generation: 3,
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{}

			stage := extv1alpha1.OperatorStageSyncDatasources
			stageStatus := metav1.ConditionTrue
			reason := extv1alpha1.ReasonSuccess
			stageMsg := fmt.Sprintf("%s: %s", stage, stageStatus)
			if len(vars.TenantErrors) > 0 {
				reason = extv1alpha1.ReasonPartialSuccess
			}
			utils.SetCondGen(ext, stage, stageStatus, reason, stageMsg)

			cond := utils.FindCond(ext.Status.Conditions, stage)
			Expect(cond).NotTo(BeNil())
			Expect(cond.Reason).To(Equal(string(extv1alpha1.ReasonSuccess)))
			Expect(cond.Message).NotTo(ContainSubstring("errors"))
		})
	})

	// ---- Test 4c: Stage isolation — errors from one stage do not leak to the next ----
	Context("Stage isolation of TenantErrors", func() {
		It("should scope PartialSuccess to the stage that produced errors, not subsequent stages", func() {
			ext := &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-grafana-isolation",
					Namespace:  "default",
					Generation: 4,
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			allTenantErrors := map[string]string{}

			By("simulating datasource stage with an error")
			vars.TenantErrors = nil
			vars.RecordTenantError("prom-2", fmt.Errorf("duplicate datasource UID"))
			for k, v := range vars.TenantErrors {
				allTenantErrors[k] = v
			}

			dsStage := extv1alpha1.OperatorStageSyncDatasources
			dsReason := extv1alpha1.ReasonSuccess
			dsMsg := fmt.Sprintf("%s: %s", dsStage, metav1.ConditionTrue)
			if len(vars.TenantErrors) > 0 {
				dsReason = extv1alpha1.ReasonPartialSuccess
				errMsgs := make([]string, 0, len(vars.TenantErrors))
				for key, msg := range vars.TenantErrors {
					errMsgs = append(errMsgs, fmt.Sprintf("%s: %s", key, msg))
				}
				dsMsg = fmt.Sprintf("%s: %s; errors: %s", dsStage, metav1.ConditionTrue, strings.Join(errMsgs, "; "))
			}
			utils.SetCondGen(ext, dsStage, metav1.ConditionTrue, dsReason, dsMsg)

			By("simulating dashboard stage with NO errors (cleared before stage)")
			vars.TenantErrors = nil

			dashStage := extv1alpha1.OperatorStageSyncDashboards
			dashReason := extv1alpha1.ReasonSuccess
			dashMsg := fmt.Sprintf("%s: %s", dashStage, metav1.ConditionTrue)
			if len(vars.TenantErrors) > 0 {
				dashReason = extv1alpha1.ReasonPartialSuccess
			}
			utils.SetCondGen(ext, dashStage, metav1.ConditionTrue, dashReason, dashMsg)

			By("restoring all errors for final status")
			vars.TenantErrors = allTenantErrors

			By("verifying datasource stage shows PartialSuccess with error details")
			dsCond := utils.FindCond(ext.Status.Conditions, dsStage)
			Expect(dsCond).NotTo(BeNil())
			Expect(dsCond.Reason).To(Equal(string(extv1alpha1.ReasonPartialSuccess)))
			Expect(dsCond.Message).To(ContainSubstring("duplicate datasource UID"))

			By("verifying dashboard stage shows Success — no leaked errors")
			dashCond := utils.FindCond(ext.Status.Conditions, dashStage)
			Expect(dashCond).NotTo(BeNil())
			Expect(dashCond.Reason).To(Equal(string(extv1alpha1.ReasonSuccess)))
			Expect(dashCond.Message).NotTo(ContainSubstring("errors"))
			Expect(dashCond.Message).NotTo(ContainSubstring("duplicate"))

			By("verifying accumulated errors are preserved for requeue/status")
			Expect(vars.TenantErrors).To(HaveLen(1))
			Expect(vars.TenantErrors).To(HaveKey("prom-2"))
		})

		It("should accumulate errors from multiple stages without cross-contamination", func() {
			ext := &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{
					Name:       "test-grafana-multi-stage-errors",
					Namespace:  "default",
					Generation: 5,
				},
			}
			vars := &extv1alpha1.OperatorReconcileVars{}
			allTenantErrors := map[string]string{}

			By("datasource stage records a duplicate UID error")
			vars.TenantErrors = nil
			vars.RecordTenantError("prom-2", fmt.Errorf("duplicate datasource UID"))
			for k, v := range vars.TenantErrors {
				allTenantErrors[k] = v
			}
			dsStage := extv1alpha1.OperatorStageSyncDatasources
			utils.SetCondGen(ext, dsStage, metav1.ConditionTrue, extv1alpha1.ReasonPartialSuccess, "ds error")

			By("dashboard stage records a different error")
			vars.TenantErrors = nil
			vars.RecordTenantError("tenant-a", fmt.Errorf("dashboard sync timeout"))
			for k, v := range vars.TenantErrors {
				allTenantErrors[k] = v
			}
			dashStage := extv1alpha1.OperatorStageSyncDashboards
			utils.SetCondGen(ext, dashStage, metav1.ConditionTrue, extv1alpha1.ReasonPartialSuccess, "dash error")

			By("restoring all errors")
			vars.TenantErrors = allTenantErrors

			By("verifying both errors are accumulated")
			Expect(vars.TenantErrors).To(HaveLen(2))
			Expect(vars.TenantErrors).To(HaveKey("prom-2"))
			Expect(vars.TenantErrors).To(HaveKey("tenant-a"))

			By("verifying each stage has its own condition")
			dsCond := utils.FindCond(ext.Status.Conditions, dsStage)
			Expect(dsCond).NotTo(BeNil())
			Expect(dsCond.Reason).To(Equal(string(extv1alpha1.ReasonPartialSuccess)))

			dashCond := utils.FindCond(ext.Status.Conditions, dashStage)
			Expect(dashCond).NotTo(BeNil())
			Expect(dashCond.Reason).To(Equal(string(extv1alpha1.ReasonPartialSuccess)))
		})
	})

	// ---- Test 5: TenantStatus with errors recorded per tenant ----
	Context("TenantStatus with errors recorded per tenant", func() {
		It("should correctly count failed and reconciled tenants", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}
			now := time.Now()

			By("adding 3 tenants: one Active clean, one Active with error, one Create with error")
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("clean-tenant", 10, extv1alpha1.TenantOrgStatusActive))
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("error-active-tenant", 11, extv1alpha1.TenantOrgStatusActive))
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("error-create-tenant", 0, extv1alpha1.TenantOrgStatusCreate))

			By("setting namespaces for all tenants")
			vars.SetTenantNamespace("clean-tenant", "clean-ns")
			vars.SetTenantNamespace("error-active-tenant", "error-active-ns")
			vars.SetTenantNamespace("error-create-tenant", "error-create-ns")

			By("marking only the clean tenant as synced")
			vars.MarkTenantSynced("clean-tenant", now)

			By("recording errors for the two failing tenants")
			vars.RecordTenantError("error-active-tenant", fmt.Errorf("datasource sync failed for org 11"))
			vars.RecordTenantError("error-create-tenant", fmt.Errorf("org creation timed out"))

			By("computing tenant status")
			status := utils.ComputeTenantStatus(vars)

			By("verifying counts: Failed=2, Reconciled=1, Total=3")
			Expect(status.TotalTenants).To(Equal(int64(3)))
			Expect(status.Failed).To(Equal(int64(2)))
			Expect(status.Reconciled).To(Equal(int64(1)))
			Expect(status.Details).To(HaveLen(3))

			By("verifying detail content per tenant")
			detailMap := map[string]extv1alpha1.StatusDetails{}
			for _, d := range status.Details {
				detailMap[d.Tenant] = d
			}

			// Clean tenant: no error, has last sync time
			Expect(detailMap["clean-tenant"].Error).To(BeEmpty())
			Expect(detailMap["clean-tenant"].Namespace).To(Equal("clean-ns"))
			Expect(detailMap["clean-tenant"].LastSyncTime).NotTo(BeEmpty())

			// Error active tenant: has error despite being Active
			Expect(detailMap["error-active-tenant"].Error).To(ContainSubstring("datasource sync failed"))
			Expect(detailMap["error-active-tenant"].Namespace).To(Equal("error-active-ns"))

			// Error create tenant: has error, status is Create
			Expect(detailMap["error-create-tenant"].Error).To(ContainSubstring("org creation timed out"))
			Expect(detailMap["error-create-tenant"].Namespace).To(Equal("error-create-ns"))
		})

		It("should mark Create-status tenants without explicit error as failed", func() {
			vars := &extv1alpha1.OperatorReconcileVars{}

			By("adding a Create-status org without recording an error")
			vars.AddOrg(extv1alpha1.NewTenantOrgStatus("pending-tenant", 0, extv1alpha1.TenantOrgStatusCreate))

			status := utils.ComputeTenantStatus(vars)

			By("verifying it counts as failed with a descriptive error")
			Expect(status.TotalTenants).To(Equal(int64(1)))
			Expect(status.Failed).To(Equal(int64(1)))
			Expect(status.Reconciled).To(Equal(int64(0)))
			Expect(status.Details).To(HaveLen(1))
			Expect(status.Details[0].Error).To(ContainSubstring("organization status: Create"))
		})

		It("should return empty status for nil vars", func() {
			status := utils.ComputeTenantStatus(nil)
			Expect(status.TotalTenants).To(Equal(int64(0)))
			Expect(status.Reconciled).To(Equal(int64(0)))
			Expect(status.Failed).To(Equal(int64(0)))
			Expect(status.Details).To(BeEmpty())
		})
	})
})
