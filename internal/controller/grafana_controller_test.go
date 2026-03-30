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

package controller

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	"k8s.io/apimachinery/pkg/runtime"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
)

var _ = Describe("Grafana Controller", Ordered, func() {
	Context("GetReconcilerForStage", Label("controller"), func() {
		var fakeScheme *runtime.Scheme

		BeforeEach(func() {
			fakeScheme = runtime.NewScheme()
			_ = extv1alpha1.AddToScheme(fakeScheme)
		})

		It("should return non-nil for OperatorStageOperatorConfig", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := GetReconcilerForStage(extv1alpha1.OperatorStageOperatorConfig, fc)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageGrafanaConfig", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := GetReconcilerForStage(extv1alpha1.OperatorStageGrafanaConfig, fc)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageOrganisations", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := GetReconcilerForStage(extv1alpha1.OperatorStageOrganisations, fc)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageSyncDatasources", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := GetReconcilerForStage(extv1alpha1.OperatorStageSyncDatasources, fc)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageSyncDashboards", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := GetReconcilerForStage(extv1alpha1.OperatorStageSyncDashboards, fc)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageComplete", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := GetReconcilerForStage(extv1alpha1.OperatorStageComplete, fc)
			Expect(r).NotTo(BeNil())
		})

		It("should return nil for unknown stage", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := GetReconcilerForStage(extv1alpha1.OperatorStageName("UnknownStage"), fc)
			Expect(r).To(BeNil())
		})
	})

	Context("GetInstallationStages", Label("controller"), func() {
		It("should return exactly 6 stages", func() {
			stages := GetInstallationStages()
			Expect(stages).To(HaveLen(6))
		})

		It("should return stages in correct order", func() {
			stages := GetInstallationStages()
			Expect(stages).To(Equal([]extv1alpha1.OperatorStageName{
				extv1alpha1.OperatorStageOperatorConfig,
				extv1alpha1.OperatorStageOrganisations,
				extv1alpha1.OperatorStageGrafanaConfig,
				extv1alpha1.OperatorStageSyncDatasources,
				extv1alpha1.OperatorStageSyncDashboards,
				extv1alpha1.OperatorStageComplete,
			}))
		})
	})
})
