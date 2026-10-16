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
	"errors"
	"fmt"
	"strings"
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
		It("should return exactly 8 stages", func() {
			stages := GetInstallationStages()
			Expect(stages).To(HaveLen(8))
		})

		It("should return stages in correct order", func() {
			stages := GetInstallationStages()
			Expect(stages).To(Equal([]extv1alpha1.OperatorStageName{
				extv1alpha1.OperatorStageOperatorConfig,
				extv1alpha1.OperatorStageOrganisations,
				extv1alpha1.OperatorStageGrafanaConfig,
				// TenantReaders fills the tokens that SyncDatasources and
				// AggregatedViews write, so it must run before both.
				extv1alpha1.OperatorStageTenantReaders,
				extv1alpha1.OperatorStageSyncDatasources,
				extv1alpha1.OperatorStageSyncDashboards,
				extv1alpha1.OperatorStageAggregatedViews,
				extv1alpha1.OperatorStageComplete,
			}))
		})

		It("gates Ready on every stage it runs", func() {
			Expect(extv1alpha1.ReadinessGatingStages()).To(ConsistOf(GetInstallationStages()))
		})

		It("has a reconciler for every stage", func() {
			for _, stage := range GetInstallationStages() {
				Expect(GetReconcilerForStage(stage, reconcilers.ReconcilerDeps{})).NotTo(BeNil(), "stage %s", stage)
			}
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

var _ = Describe("readerServiceAccountPredicate", Label("controller"), Label("watcher"), func() {
	pred := readerServiceAccountPredicate("mto-system")
	sa := func(namespace, name string) *corev1.ServiceAccount {
		return &corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace}}
	}

	DescribeTable("passes the creation and deletion of a reader ServiceAccount in the operator namespace only",
		func(obj *corev1.ServiceAccount, want bool) {
			Expect(pred.Create(event.CreateEvent{Object: obj})).To(Equal(want))
			Expect(pred.Delete(event.DeleteEvent{Object: obj})).To(Equal(want))
		},
		Entry("reader in the operator namespace", sa("mto-system", "grafana-reader-tenant-a"), true),
		Entry("reader name in another namespace", sa("tenant-a-dev", "grafana-reader-tenant-a"), false),
		Entry("other ServiceAccount in the operator namespace", sa("mto-system", "mto-extension-grafana"), false),
	)

	It("ignores updates and generic events: they do not change the token", func() {
		obj := sa("mto-system", "grafana-reader-tenant-a")
		Expect(pred.Update(event.UpdateEvent{ObjectOld: obj, ObjectNew: obj})).To(BeFalse())
		Expect(pred.Generic(event.GenericEvent{Object: obj})).To(BeFalse())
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

var _ = Describe("tenant reader warnings in status", Label("unit"), func() {
	It("are sorted, de-duplicated, and persisted by updateStatusWithRetry", func() {
		scheme := runtime.NewScheme()
		Expect(extv1alpha1.AddToScheme(scheme)).To(Succeed())
		cr := &extv1alpha1.Grafana{ObjectMeta: metav1.ObjectMeta{Name: "g", Namespace: "ns"}}
		fc := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(cr).WithStatusSubresource(cr).Build()
		r := &GrafanaReconciler{Client: fc, Scheme: scheme}

		desired := cr.DeepCopy()
		setTenantReaderWarnings(desired, &extv1alpha1.OperatorReconcileVars{
			TenantReaderWarningsChecked: true,
			TenantReaderWarnings:        []string{"GrafanaDatasource ns/b: x", "GrafanaDatasource ns/a: y", "GrafanaDatasource ns/b: x"},
		})
		Expect(r.updateStatusWithRetry(context.TODO(), types.NamespacedName{Name: "g", Namespace: "ns"}, desired)).To(Succeed())

		got := &extv1alpha1.Grafana{}
		Expect(fc.Get(context.TODO(), types.NamespacedName{Name: "g", Namespace: "ns"}, got)).To(Succeed())
		Expect(got.Status.TenantReaderWarnings).To(Equal([]string{"GrafanaDatasource ns/a: y", "GrafanaDatasource ns/b: x"}))
	})

	It("are bounded, and stay a set when cut entries become equal", func() {
		vars := &extv1alpha1.OperatorReconcileVars{TenantReaderWarningsChecked: true}
		for i := range maxTenantReaderWarnings + 20 {
			vars.TenantReaderWarnings = append(vars.TenantReaderWarnings, fmt.Sprintf("GrafanaDatasource ns/ds-%03d: x", i))
		}
		// Two long warnings that differ only after the cut.
		long := strings.Repeat("y", 2*maxTenantErrorLength)
		vars.TenantReaderWarnings = append(vars.TenantReaderWarnings, "A "+long+"1", "A "+long+"2")
		ext := &extv1alpha1.Grafana{}
		setTenantReaderWarnings(ext, vars)

		got := ext.Status.TenantReaderWarnings
		Expect(got).To(HaveLen(maxTenantReaderWarnings + 1))
		// 70 short warnings and the one cut long warning: 71 entries, 21 left out.
		Expect(got[maxTenantReaderWarnings]).To(Equal("... and 21 more warnings; the operator log has every warning"))
		Expect(got[0]).To(HaveSuffix(utils.TruncatedNote), "the two long warnings are cut and kept once")
		Expect(got[1]).To(Equal("GrafanaDatasource ns/ds-000: x"))
		seen := map[string]bool{}
		for _, warning := range got {
			Expect(len(warning)).To(BeNumerically("<=", maxTenantErrorLength))
			Expect(seen[warning]).To(BeFalse(), "listType=set: no duplicates")
			seen[warning] = true
		}
	})

	It("are cleared when SyncDatasources found none", func() {
		ext := &extv1alpha1.Grafana{Status: extv1alpha1.GrafanaStatus{TenantReaderWarnings: []string{"old"}}}
		setTenantReaderWarnings(ext, &extv1alpha1.OperatorReconcileVars{TenantReaderWarningsChecked: true})
		Expect(ext.Status.TenantReaderWarnings).To(BeNil())
	})

	It("are kept when SyncDatasources did not check the data sources", func() {
		// For example an earlier stage failed: no check is not the same as no warning.
		ext := &extv1alpha1.Grafana{Status: extv1alpha1.GrafanaStatus{TenantReaderWarnings: []string{"old"}}}
		setTenantReaderWarnings(ext, &extv1alpha1.OperatorReconcileVars{})
		Expect(ext.Status.TenantReaderWarnings).To(Equal([]string{"old"}))
	})
})

var _ = Describe("stageMessage", Label("unit"), func() {
	It("stays short, and stable between reconciles, with many tenant errors", func() {
		errs := map[string]string{}
		for i := range 300 {
			errs[fmt.Sprintf("tenant-%03d", i)] = strings.Repeat("x", 380)
		}
		first := stageMessage(extv1alpha1.OperatorStageTenantReaders, metav1.ConditionFalse, errs)
		Expect(len(first)).To(BeNumerically("<=", maxStageMessageLength))
		Expect(first).To(ContainSubstring("tenant-000"))
		Expect(first).To(MatchRegexp(`and \d+ more`))
		for range 5 {
			Expect(stageMessage(extv1alpha1.OperatorStageTenantReaders, metav1.ConditionFalse, errs)).To(Equal(first))
		}
	})

	It("lists every error when they fit", func() {
		msg := stageMessage(extv1alpha1.OperatorStageSyncDatasources, metav1.ConditionTrue, map[string]string{"b": "two", "a": "one"})
		Expect(msg).To(Equal("SyncDatasources: True; errors: a: one; b: two"))
	})

	It("cuts one very long error, and still names the other errors", func() {
		msg := stageMessage(extv1alpha1.OperatorStageSyncDatasources, metav1.ConditionFalse, map[string]string{
			"a": strings.Repeat("x", 3*maxStageMessageLength),
			"b": "two",
		})
		Expect(len(msg)).To(BeNumerically("<=", maxStageMessageLength))
		Expect(msg).To(ContainSubstring("(cut; the operator log has the full message)"))
		Expect(msg).To(HaveSuffix("; b: two"))
	})

	It("points to the operator log, which has every error, when it leaves errors out", func() {
		errs := map[string]string{}
		for i := range 50 {
			errs[fmt.Sprintf("GrafanaDatasource ns/ds-%02d", i)] = strings.Repeat("y", 200)
		}
		msg := stageMessage(extv1alpha1.OperatorStageSyncDatasources, metav1.ConditionFalse, errs)
		Expect(msg).To(MatchRegexp(`and \d+ more \(the operator log has every error\)$`))
		Expect(msg).NotTo(ContainSubstring("tenantStatus"), "tenantStatus does not show errors that no org has")
	})
})

const cutNote = utils.TruncatedNote

// failingStage is a stage that always fails with err.
type failingStage struct{ err error }

func (s failingStage) Reconcile(context.Context, *extv1alpha1.Grafana, *extv1alpha1.OperatorReconcileVars, *runtime.Scheme, ctrl.Request) (metav1.ConditionStatus, error) {
	return metav1.ConditionFalse, s.err
}

// countingStage succeeds and counts its runs.
type countingStage struct{ runs int }

func (s *countingStage) Reconcile(context.Context, *extv1alpha1.Grafana, *extv1alpha1.OperatorReconcileVars, *runtime.Scheme, ctrl.Request) (metav1.ConditionStatus, error) {
	s.runs++
	return metav1.ConditionTrue, nil
}

// readerStage is a TenantReaders stage whose tenant-a has no token until fixed.
type readerStage struct{ fixed bool }

func (s *readerStage) Reconcile(_ context.Context, _ *extv1alpha1.Grafana, vars *extv1alpha1.OperatorReconcileVars, _ *runtime.Scheme, _ ctrl.Request) (metav1.ConditionStatus, error) {
	if s.fixed {
		return metav1.ConditionTrue, nil
	}
	vars.RecordTenantError("tenant-a", errors.New("tenant reader token not ready; the tenant has no token"))
	return metav1.ConditionFalse, nil
}

var _ = Describe("a tenant without a reader token", Label("unit"), func() {
	It("does not stop the pipeline, makes Ready False, and clears once the token is there", func() {
		scheme := runtime.NewScheme()
		Expect(extv1alpha1.AddToScheme(scheme)).To(Succeed())
		key := types.NamespacedName{Name: "g", Namespace: "ns"}
		cr := &extv1alpha1.Grafana{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Generation: 1},
			Spec:       extv1alpha1.GrafanaSpec{Server: extv1alpha1.ServerSpec{Namespace: "gns", Name: "grafana"}},
		}
		fc := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(cr).WithStatusSubresource(cr).Build()
		r := &GrafanaReconciler{Client: fc, APIReader: fc, Scheme: scheme}
		readers := &readerStage{}
		stages := map[extv1alpha1.OperatorStageName]*countingStage{}
		r.stageReconcilers = map[extv1alpha1.OperatorStageName]reconcilers.OperatorReconciler{}
		for _, stage := range GetInstallationStages() {
			if stage == extv1alpha1.OperatorStageTenantReaders {
				r.stageReconcilers[stage] = readers
				continue
			}
			stages[stage] = &countingStage{}
			r.stageReconcilers[stage] = stages[stage]
		}
		conditions := func() map[extv1alpha1.OperatorStageName]string {
			GinkgoHelper()
			got := &extv1alpha1.Grafana{}
			Expect(fc.Get(context.TODO(), key, got)).To(Succeed())
			out := map[extv1alpha1.OperatorStageName]string{}
			for _, c := range got.Status.Conditions {
				out[extv1alpha1.OperatorStageName(c.Type)] = string(c.Status) + "/" + c.Reason
			}
			return out
		}

		_, err := r.doReconcile(context.TODO(), ctrl.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred(), "a tenant without a token must not fail the reconcile")
		got := conditions()
		Expect(got).To(HaveKeyWithValue(extv1alpha1.OperatorStageTenantReaders, "False/PartialSuccess"))
		Expect(got).To(HaveKeyWithValue(extv1alpha1.OperatorStageSyncDatasources, "True/Success"))
		Expect(got).To(HaveKeyWithValue(extv1alpha1.OperatorStageAggregatedViews, "True/Success"))
		Expect(got).To(HaveKeyWithValue(extv1alpha1.OperatorStageReady, "False/Error"))
		Expect(stages[extv1alpha1.OperatorStageSyncDatasources].runs).To(Equal(1), "SyncDatasources must run, to remove the shared token")
		Expect(stages[extv1alpha1.OperatorStageAggregatedViews].runs).To(Equal(1))

		readers.fixed = true
		_, err = r.doReconcile(context.TODO(), ctrl.Request{NamespacedName: key})
		Expect(err).NotTo(HaveOccurred())
		got = conditions()
		Expect(got).To(HaveKeyWithValue(extv1alpha1.OperatorStageTenantReaders, "True/Success"))
		Expect(got).To(HaveKeyWithValue(extv1alpha1.OperatorStageReady, "True/Success"))
	})
})

var _ = Describe("a stage that fails with a long error", Label("unit"), func() {
	It("gets a cut condition message, so the status update is not refused", func() {
		scheme := runtime.NewScheme()
		Expect(extv1alpha1.AddToScheme(scheme)).To(Succeed())
		key := types.NamespacedName{Name: "g", Namespace: "ns"}
		cr := &extv1alpha1.Grafana{
			ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Generation: 1},
			Spec:       extv1alpha1.GrafanaSpec{Server: extv1alpha1.ServerSpec{Namespace: "gns", Name: "grafana"}},
		}
		fc := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(cr).WithStatusSubresource(cr).Build()
		long := errors.New(strings.Repeat("x", 3*maxStageMessageLength))
		r := &GrafanaReconciler{Client: fc, APIReader: fc, Scheme: scheme}
		r.stageReconcilers = map[extv1alpha1.OperatorStageName]reconcilers.OperatorReconciler{
			extv1alpha1.OperatorStageOperatorConfig: failingStage{err: long},
		}

		_, err := r.doReconcile(context.TODO(), ctrl.Request{NamespacedName: key})
		Expect(err).To(MatchError(long))

		got := &extv1alpha1.Grafana{}
		Expect(fc.Get(context.TODO(), key, got)).To(Succeed())
		cond := utils.FindCond(got.Status.Conditions, extv1alpha1.OperatorStageOperatorConfig)
		Expect(cond).NotTo(BeNil())
		Expect(cond.Status).To(Equal(metav1.ConditionFalse))
		Expect(len(cond.Message)).To(BeNumerically("<=", maxStageMessageLength))
		Expect(cond.Message).To(HaveSuffix(utils.TruncatedNote))
	})
})

var _ = Describe("failedStageMessage", Label("unit"), func() {
	It("keeps a short error as it is", func() {
		Expect(failedStageMessage(errors.New("boom"))).To(Equal("boom"))
	})

	It("cuts a long error, so the status update is not refused", func() {
		errs := make([]error, 0, 400)
		for i := range 400 {
			errs = append(errs, fmt.Errorf("tenant-%03d: %s", i, strings.Repeat("z", 200)))
		}
		msg := failedStageMessage(errors.Join(errs...))
		Expect(len(msg)).To(BeNumerically("<=", maxStageMessageLength))
		Expect(msg).To(HavePrefix("tenant-000"))
		Expect(msg).To(HaveSuffix(cutNote))
	})
})

var _ = Describe("mergeTenantErrors", Label("unit"), func() {
	It("keeps the cause from every stage, with the stage name", func() {
		// Without the merge, a later stage's error hid the cause from an earlier
		// stage, for example TenantReaders: forbidden.
		all := map[string]string{}
		mergeTenantErrors(all, extv1alpha1.OperatorStageTenantReaders, map[string]string{"tenant-a": "serviceaccounts is forbidden"})
		mergeTenantErrors(all, extv1alpha1.OperatorStageSyncDatasources, map[string]string{
			"tenant-a": "upsert failed",
			"tenant-b": "upsert failed",
		})
		Expect(all).To(Equal(map[string]string{
			"tenant-a": "TenantReaders: serviceaccounts is forbidden; SyncDatasources: upsert failed",
			"tenant-b": "SyncDatasources: upsert failed",
		}))
	})

	It("changes nothing for a stage without errors", func() {
		all := map[string]string{"tenant-a": "Organisations: boom"}
		mergeTenantErrors(all, extv1alpha1.OperatorStageSyncDashboards, nil)
		Expect(all).To(Equal(map[string]string{"tenant-a": "Organisations: boom"}))
	})
})
