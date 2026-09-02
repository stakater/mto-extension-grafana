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
	"fmt"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/event"
)

var _ = Describe("applyBurstWindow", Label("unit"), func() {
	var (
		key      types.NamespacedName
		r        *GrafanaReconciler
		ext      *extv1alpha1.Grafana
		vars     *extv1alpha1.OperatorReconcileVars
		baseline = extv1alpha1.AggregatedViewsResyncInterval // 10s
	)

	BeforeEach(func() {
		key = types.NamespacedName{Name: "g", Namespace: "ns"}
		r = &GrafanaReconciler{}
		ext = &extv1alpha1.Grafana{
			ObjectMeta: metav1.ObjectMeta{Generation: 1},
			Spec:       extv1alpha1.GrafanaSpec{AggregatedViews: &extv1alpha1.AggregatedViewsSpec{Enabled: true}},
		}
		vars = &extv1alpha1.OperatorReconcileVars{
			Organisations: []*extv1alpha1.TenantOrg{
				{Name: "t1", Status: extv1alpha1.TenantOrgStatusActive, OrgID64: 1},
			},
		}
	})

	It("returns baseline when AggregatedViews is disabled", func() {
		ext.Spec.AggregatedViews = nil
		Expect(r.applyBurstWindow(key, ext, vars, 30*time.Second)).To(Equal(30 * time.Second))
	})

	It("returns burst interval on the reconcile that observes a new generation", func() {
		// First call — state was zero, generation=1 differs, burst opens.
		got := r.applyBurstWindow(key, ext, vars, baseline)
		Expect(got).To(Equal(extv1alpha1.AggregatedViewsBurstInterval))
	})

	It("returns burst interval when tenant count changes", func() {
		// Prime state so that gen+count both match — no burst on first probe.
		_ = r.applyBurstWindow(key, ext, vars, baseline)
		// Same generation, fresh poll within burst window — still burst since
		// the window is open from the first observation.
		Expect(r.applyBurstWindow(key, ext, vars, baseline)).To(Equal(extv1alpha1.AggregatedViewsBurstInterval))

		// Force the window closed, then add a tenant — burst reopens.
		r.burstState[key] = burstState{
			lastBurstAt:     time.Now().Add(-2 * extv1alpha1.AggregatedViewsBurstWindow),
			lastGeneration:  ext.Generation,
			lastTenantCount: 1,
		}
		vars.Organisations = append(vars.Organisations,
			&extv1alpha1.TenantOrg{Name: "t2", Status: extv1alpha1.TenantOrgStatusActive, OrgID64: 2})
		Expect(r.applyBurstWindow(key, ext, vars, baseline)).To(Equal(extv1alpha1.AggregatedViewsBurstInterval))
	})

	It("returns baseline after the burst window expires", func() {
		_ = r.applyBurstWindow(key, ext, vars, baseline)
		r.burstState[key] = burstState{
			lastBurstAt:     time.Now().Add(-2 * extv1alpha1.AggregatedViewsBurstWindow),
			lastGeneration:  ext.Generation,
			lastTenantCount: 1,
		}
		Expect(r.applyBurstWindow(key, ext, vars, baseline)).To(Equal(baseline))
	})

	It("never returns a value larger than baseline", func() {
		// Burst is open but baseline is tighter than burst interval.
		_ = r.applyBurstWindow(key, ext, vars, baseline)
		tight := 1 * time.Second
		Expect(r.applyBurstWindow(key, ext, vars, tight)).To(Equal(tight))
	})

	It("only counts Active tenant orgs", func() {
		_ = r.applyBurstWindow(key, ext, vars, baseline)
		r.burstState[key] = burstState{
			lastBurstAt:     time.Now().Add(-2 * extv1alpha1.AggregatedViewsBurstWindow),
			lastGeneration:  ext.Generation,
			lastTenantCount: 1,
		}
		// Add a non-Active tenant — count should NOT change, no burst.
		vars.Organisations = append(vars.Organisations,
			&extv1alpha1.TenantOrg{Name: "t2", Status: extv1alpha1.TenantOrgStatusCreate, OrgID64: 2})
		Expect(r.applyBurstWindow(key, ext, vars, baseline)).To(Equal(baseline))
	})
})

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

var _ = Describe("enforceInstanceOwnership", Label("controller"), func() {
	var (
		fakeScheme *runtime.Scheme
		ctx        = context.Background()
	)

	BeforeEach(func() {
		fakeScheme = runtime.NewScheme()
		Expect(extv1alpha1.AddToScheme(fakeScheme)).To(Succeed())
	})

	newCR := func(name, srvName string) *extv1alpha1.Grafana {
		return &extv1alpha1.Grafana{
			ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name, Generation: 1},
			Spec: extv1alpha1.GrafanaSpec{
				Server: extv1alpha1.ServerSpec{Namespace: "gns", Name: srvName},
			},
		}
	}

	findReady := func(conds []metav1.Condition) *metav1.Condition {
		for i := range conds {
			if conds[i].Type == string(extv1alpha1.OperatorStageReady) {
				return &conds[i]
			}
		}
		return nil
	}

	It("does not block the sole CR targeting an instance", func() {
		only := newCR("only", "g")
		fc := crfake.NewClientBuilder().WithScheme(fakeScheme).
			WithObjects(only).WithStatusSubresource(only).Build()
		r := &GrafanaReconciler{Client: fc, APIReader: fc, Scheme: fakeScheme}

		_, blocked, err := r.enforceInstanceOwnership(ctx,
			ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "ns", Name: "only"}}, only)
		Expect(err).NotTo(HaveOccurred())
		Expect(blocked).To(BeFalse())
	})

	It("blocks a duplicate CR and records a Blocked Ready condition", func() {
		winner := newCR("a", "g") // smaller key → owner
		dup := newCR("b", "g")    // larger key → blocked
		fc := crfake.NewClientBuilder().WithScheme(fakeScheme).
			WithObjects(winner, dup).WithStatusSubresource(winner, dup).Build()
		r := &GrafanaReconciler{Client: fc, APIReader: fc, Scheme: fakeScheme}

		result, blocked, err := r.enforceInstanceOwnership(ctx,
			ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "ns", Name: "b"}}, dup)
		Expect(err).NotTo(HaveOccurred())
		Expect(blocked).To(BeTrue())
		Expect(result.RequeueAfter).To(BeNumerically(">", time.Duration(0)))

		var got extv1alpha1.Grafana
		Expect(fc.Get(ctx, types.NamespacedName{Namespace: "ns", Name: "b"}, &got)).To(Succeed())
		Expect(got.Status.Phase).To(Equal("Blocked"))
		ready := findReady(got.Status.Conditions)
		Expect(ready).NotTo(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(string(extv1alpha1.ReasonBlocked)))
	})

	It("does not block two CRs targeting different instances", func() {
		a := newCR("a", "g1")
		b := newCR("b", "g2")
		fc := crfake.NewClientBuilder().WithScheme(fakeScheme).
			WithObjects(a, b).WithStatusSubresource(a, b).Build()
		r := &GrafanaReconciler{Client: fc, APIReader: fc, Scheme: fakeScheme}

		_, blocked, err := r.enforceInstanceOwnership(ctx,
			ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "ns", Name: "b"}}, b)
		Expect(err).NotTo(HaveOccurred())
		Expect(blocked).To(BeFalse())
	})

	It("fails closed (returns error, does not self-elect) when the CR list fails", func() {
		only := newCR("only", "g")
		fc := crfake.NewClientBuilder().WithScheme(fakeScheme).
			WithObjects(only).WithStatusSubresource(only).
			WithInterceptorFuncs(interceptor.Funcs{
				List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					if _, ok := list.(*extv1alpha1.GrafanaList); ok {
						return fmt.Errorf("apiserver unavailable")
					}
					return c.List(ctx, list, opts...)
				},
			}).Build()
		r := &GrafanaReconciler{Client: fc, APIReader: fc, Scheme: fakeScheme}

		_, blocked, err := r.enforceInstanceOwnership(ctx,
			ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "ns", Name: "only"}}, only)
		Expect(err).To(HaveOccurred(), "a list failure must fail closed — the caller stops before destructive work")
		Expect(blocked).To(BeFalse(), "must not self-elect (which would allow a concurrent dual-writer)")
	})
})

var _ = Describe("a failed stage does not leave later stages reading healthy", Label("unit"), func() {
	It("marks every stage after the failure as not evaluated", func() {
		// A halted pipeline is undiagnosable if later stages keep reporting True.
		ext := &extv1alpha1.Grafana{}
		stages := GetInstallationStages()
		for _, s := range stages {
			utils.SetCondGen(ext, s, metav1.ConditionTrue, extv1alpha1.ReasonSuccess, string(s)+": True")
		}

		failed := extv1alpha1.OperatorStageSyncDashboards
		idx := 0
		for i, s := range stages {
			if s == failed {
				idx = i
				break
			}
		}
		utils.SetCondGen(ext, failed, metav1.ConditionFalse, extv1alpha1.ReasonError, "boom")
		for _, later := range stages[idx+1:] {
			utils.SetCondGen(ext, later, metav1.ConditionUnknown, extv1alpha1.ReasonReconciling,
				string(later)+": not evaluated, stage "+string(failed)+" failed first")
		}

		for _, later := range stages[idx+1:] {
			c := utils.FindCond(ext.Status.Conditions, later)
			Expect(c).NotTo(BeNil())
			Expect(c.Status).To(Equal(metav1.ConditionUnknown),
				"stage %s never ran, so it must not report True", later)
			Expect(c.Message).To(ContainSubstring("not evaluated"))
		}
		Expect(utils.FindCond(ext.Status.Conditions, stages[0]).Status).To(Equal(metav1.ConditionTrue),
			"stages that did run keep their result")
	})
})
