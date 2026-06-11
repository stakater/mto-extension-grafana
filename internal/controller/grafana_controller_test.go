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
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/event"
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
			deps := reconcilers.ReconcilerDeps{Client: fc, APIReader: fc}
			r := GetReconcilerForStage(extv1alpha1.OperatorStageOperatorConfig, deps)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageGrafanaConfig", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			deps := reconcilers.ReconcilerDeps{Client: fc, APIReader: fc}
			r := GetReconcilerForStage(extv1alpha1.OperatorStageGrafanaConfig, deps)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageOrganisations", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			deps := reconcilers.ReconcilerDeps{Client: fc, APIReader: fc}
			r := GetReconcilerForStage(extv1alpha1.OperatorStageOrganisations, deps)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageSyncDatasources", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			deps := reconcilers.ReconcilerDeps{Client: fc, APIReader: fc}
			r := GetReconcilerForStage(extv1alpha1.OperatorStageSyncDatasources, deps)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageSyncDashboards", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			deps := reconcilers.ReconcilerDeps{Client: fc, APIReader: fc}
			r := GetReconcilerForStage(extv1alpha1.OperatorStageSyncDashboards, deps)
			Expect(r).NotTo(BeNil())
		})

		It("should return non-nil for OperatorStageComplete", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			deps := reconcilers.ReconcilerDeps{Client: fc, APIReader: fc}
			r := GetReconcilerForStage(extv1alpha1.OperatorStageComplete, deps)
			Expect(r).NotTo(BeNil())
		})

		It("should return nil for unknown stage", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			deps := reconcilers.ReconcilerDeps{Client: fc, APIReader: fc}
			r := GetReconcilerForStage(extv1alpha1.OperatorStageName("UnknownStage"), deps)
			Expect(r).To(BeNil())
		})
	})

	Context("GetInstallationStages", Label("controller"), func() {
		It("should return exactly 7 stages", func() {
			stages := GetInstallationStages()
			Expect(stages).To(HaveLen(7))
		})

		It("should return stages in correct order", func() {
			stages := GetInstallationStages()
			Expect(stages).To(Equal([]extv1alpha1.OperatorStageName{
				extv1alpha1.OperatorStageOperatorConfig,
				extv1alpha1.OperatorStageOrganisations,
				extv1alpha1.OperatorStageGrafanaConfig,
				extv1alpha1.OperatorStageSyncDatasources,
				extv1alpha1.OperatorStageSyncDashboards,
				extv1alpha1.OperatorStageAggregatedViews,
				extv1alpha1.OperatorStageComplete,
			}))
		})
	})

	Context("mapResourceToExtGrafana", Label("controller"), Label("watcher"), func() {
		var (
			fakeScheme *runtime.Scheme
			ctx        context.Context
		)

		BeforeEach(func() {
			fakeScheme = runtime.NewScheme()
			_ = extv1alpha1.AddToScheme(fakeScheme)
			_ = grafanav1beta1.AddToScheme(fakeScheme)
			ctx = context.TODO()
		})

		newExtCR := func(name, namespace, serverNs string) *extv1alpha1.Grafana {
			return &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
				Spec:       extv1alpha1.GrafanaSpec{Server: extv1alpha1.ServerSpec{Namespace: serverNs}},
			}
		}

		It("should return requests for extension CR when DS is in a different namespace", func() {
			extCR := newExtCR("grafana-ext", "ext-ns", "grafana-server-ns")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(extCR).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			ds := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "loki-ds", Namespace: "otel-monitoring"},
			}
			reqs := r.mapResourceToExtGrafana(ctx, ds)
			Expect(reqs).To(HaveLen(1))
			Expect(reqs[0].NamespacedName).To(Equal(types.NamespacedName{Namespace: "ext-ns", Name: "grafana-ext"}))
		})

		It("should return requests for extension CR when DS is in the same namespace", func() {
			extCR := newExtCR("grafana-ext", "ext-ns", "otel-monitoring")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(extCR).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			ds := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "loki-ds", Namespace: "otel-monitoring"},
			}
			reqs := r.mapResourceToExtGrafana(ctx, ds)
			Expect(reqs).To(HaveLen(1))
			Expect(reqs[0].NamespacedName).To(Equal(types.NamespacedName{Namespace: "ext-ns", Name: "grafana-ext"}))
		})

		It("should return requests for multiple extension CRs", func() {
			ext1 := newExtCR("grafana-1", "ns-a", "server-ns-a")
			ext2 := newExtCR("grafana-2", "ns-b", "server-ns-b")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(ext1, ext2).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			ds := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "ds", Namespace: "other-ns"},
			}
			reqs := r.mapResourceToExtGrafana(ctx, ds)
			Expect(reqs).To(HaveLen(2))
			names := []types.NamespacedName{reqs[0].NamespacedName, reqs[1].NamespacedName}
			Expect(names).To(ContainElements(
				types.NamespacedName{Namespace: "ns-a", Name: "grafana-1"},
				types.NamespacedName{Namespace: "ns-b", Name: "grafana-2"},
			))
		})

		It("should return empty when no extension CRs exist", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			ds := &grafanav1beta1.GrafanaDatasource{
				ObjectMeta: metav1.ObjectMeta{Name: "ds", Namespace: "some-ns"},
			}
			reqs := r.mapResourceToExtGrafana(ctx, ds)
			Expect(reqs).To(BeEmpty())
		})

		It("should return requests for extension CR when dashboard is in a different namespace", func() {
			extCR := newExtCR("grafana-ext", "ext-ns", "grafana-server-ns")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(extCR).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			dash := &grafanav1beta1.GrafanaDashboard{
				ObjectMeta: metav1.ObjectMeta{Name: "my-dash", Namespace: "app-ns"},
			}
			reqs := r.mapResourceToExtGrafana(ctx, dash)
			Expect(reqs).To(HaveLen(1))
			Expect(reqs[0]).To(Equal(ctrl.Request{
				NamespacedName: types.NamespacedName{Namespace: "ext-ns", Name: "grafana-ext"},
			}))
		})
	})

	Context("mapSecretToExtGrafana", Label("controller"), Label("watcher"), func() {
		var (
			fakeScheme *runtime.Scheme
			ctx        context.Context
		)

		BeforeEach(func() {
			fakeScheme = runtime.NewScheme()
			_ = extv1alpha1.AddToScheme(fakeScheme)
			_ = corev1.AddToScheme(fakeScheme)
			ctx = context.TODO()
		})

		newExtCRWithSecret := func(name, namespace, secretRefName string) *extv1alpha1.Grafana {
			return &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: "server-ns"},
					Sso: extv1alpha1.SsoSpec{
						Mode:      extv1alpha1.ClusterModeSecret,
						SecretRef: extv1alpha1.SecretRef{Name: secretRefName},
					},
				},
			}
		}

		It("should return request when secret matches CR's SecretRef name and namespace", func() {
			extCR := newExtCRWithSecret("grafana-ext", "ns-a", "my-sso-secret")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(extCR).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "my-sso-secret", Namespace: "ns-a"},
			}
			reqs := r.mapSecretToExtGrafana(ctx, secret)
			Expect(reqs).To(HaveLen(1))
			Expect(reqs[0].NamespacedName).To(Equal(types.NamespacedName{Namespace: "ns-a", Name: "grafana-ext"}))
		})

		It("should return empty when secret name matches but namespace differs", func() {
			extCR := newExtCRWithSecret("grafana-ext", "ns-a", "my-sso-secret")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(extCR).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "my-sso-secret", Namespace: "ns-b"},
			}
			reqs := r.mapSecretToExtGrafana(ctx, secret)
			Expect(reqs).To(BeEmpty())
		})

		It("should return empty when namespace matches but secret name differs", func() {
			extCR := newExtCRWithSecret("grafana-ext", "ns-a", "my-sso-secret")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(extCR).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "other-secret", Namespace: "ns-a"},
			}
			reqs := r.mapSecretToExtGrafana(ctx, secret)
			Expect(reqs).To(BeEmpty())
		})

		It("should return only matching CR when multiple CRs exist", func() {
			ext1 := newExtCRWithSecret("grafana-1", "ns-a", "sso-cred")
			ext2 := newExtCRWithSecret("grafana-2", "ns-b", "other-cred")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(ext1, ext2).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "sso-cred", Namespace: "ns-a"},
			}
			reqs := r.mapSecretToExtGrafana(ctx, secret)
			Expect(reqs).To(HaveLen(1))
			Expect(reqs[0].NamespacedName).To(Equal(types.NamespacedName{Namespace: "ns-a", Name: "grafana-1"}))
		})

		It("should return all matching CRs when multiple CRs reference the same secret", func() {
			ext1 := newExtCRWithSecret("grafana-1", "ns-a", "shared-secret")
			ext2 := newExtCRWithSecret("grafana-2", "ns-a", "shared-secret")
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(ext1, ext2).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "shared-secret", Namespace: "ns-a"},
			}
			reqs := r.mapSecretToExtGrafana(ctx, secret)
			Expect(reqs).To(HaveLen(2))
			names := []types.NamespacedName{reqs[0].NamespacedName, reqs[1].NamespacedName}
			Expect(names).To(ContainElements(
				types.NamespacedName{Namespace: "ns-a", Name: "grafana-1"},
				types.NamespacedName{Namespace: "ns-a", Name: "grafana-2"},
			))
		})

		It("should return empty when no Grafana CRs exist", func() {
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "any-secret", Namespace: "any-ns"},
			}
			reqs := r.mapSecretToExtGrafana(ctx, secret)
			Expect(reqs).To(BeEmpty())
		})

		It("should return empty when CR has empty SecretRef (inline/disabled mode)", func() {
			extCR := &extv1alpha1.Grafana{
				ObjectMeta: metav1.ObjectMeta{Name: "grafana-ext", Namespace: "ns-a"},
				Spec: extv1alpha1.GrafanaSpec{
					Server: extv1alpha1.ServerSpec{Namespace: "server-ns"},
					Sso: extv1alpha1.SsoSpec{
						Mode: extv1alpha1.ClusterModeInline,
					},
				},
			}
			fc := crfake.NewClientBuilder().WithScheme(fakeScheme).WithObjects(extCR).Build()
			r := &GrafanaReconciler{Client: fc, Scheme: fakeScheme}

			secret := &corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{Name: "some-secret", Namespace: "ns-a"},
			}
			reqs := r.mapSecretToExtGrafana(ctx, secret)
			Expect(reqs).To(BeEmpty())
		})
	})

	Context("secretPredicate", Label("controller"), Label("watcher"), func() {
		It("should accept CreateEvent", func() {
			result := secretPredicate.Create(event.CreateEvent{
				Object: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "ns"}},
			})
			Expect(result).To(BeTrue())
		})

		It("should accept UpdateEvent", func() {
			result := secretPredicate.Update(event.UpdateEvent{
				ObjectOld: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "ns"}},
				ObjectNew: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "ns"}},
			})
			Expect(result).To(BeTrue())
		})

		It("should accept DeleteEvent", func() {
			result := secretPredicate.Delete(event.DeleteEvent{
				Object: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "ns"}},
			})
			Expect(result).To(BeTrue())
		})

		It("should reject GenericEvent", func() {
			result := secretPredicate.Generic(event.GenericEvent{
				Object: &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "s", Namespace: "ns"}},
			})
			Expect(result).To(BeFalse())
		})
	})
})
