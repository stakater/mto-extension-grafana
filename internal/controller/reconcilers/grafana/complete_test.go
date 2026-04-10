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

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	//"sigs.k8s.io/controller-runtime/pkg/reconcile"
	ctrl "sigs.k8s.io/controller-runtime"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	reconcilers "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	//logf "sigs.k8s.io/controller-runtime/pkg/log"
	//api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

var _ = Describe("Grafana Reconciler 'Complete'", Ordered, func() {
	Context("When reconciling a resource", Label("reconciler"), Label("complete"), func() {
		It("Should complete without error", func() {
			r := NewCompleteReconciler(reconcilers.ReconcilerDeps{
				Client:    utils.Global.GetK8sClient(),
				APIReader: utils.Global.GetK8sClient(),
			})
			Expect(r).NotTo(BeNil())
			req := ctrl.Request{
				NamespacedName: types.NamespacedName{
					Namespace: utils.ExtNamespace,
					Name:      utils.ExtName,
				},
			}
			status, err := r.Reconcile(context.TODO(), &extensionv1alpha1.Grafana{}, &extensionv1alpha1.OperatorReconcileVars{}, &runtime.Scheme{}, req)
			Expect(err).NotTo(HaveOccurred())
			Expect(status).To(Equal(metav1.ConditionTrue))
		})
	})
})
