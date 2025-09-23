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
	//"bytes"
	//"context"
	//"encoding/json"
	//"fmt"
	//"slices"
	//"strings"
	//"time"

	//mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	//extv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	//"k8s.io/apimachinery/pkg/api/errors"
	//"k8s.io/apimachinery/pkg/api/meta"
	//corev1 "k8s.io/api/core/v1"
	//metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	//"k8s.io/apimachinery/pkg/runtime"
	//"k8s.io/apimachinery/pkg/types"
	//"k8s.io/client-go/util/workqueue"
	//controllerruntime "sigs.k8s.io/controller-runtime"
	//"sigs.k8s.io/controller-runtime/pkg/client"
	//"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/event"
	//logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	//"sigs.k8s.io/controller-runtime/pkg/reconcile"
	//// internal utils
	//grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	//userv1 "github.com/openshift/api/user/v1"
	//api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	//utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
)

func ignoreStatusUpdates() predicate.Predicate {
	return predicate.Funcs{
		UpdateFunc: func(e event.UpdateEvent) bool {
			// Ignore updates to CR status in which case metadata.Generation does not change
			return e.ObjectOld.GetGeneration() != e.ObjectNew.GetGeneration()
		},
	}
}
