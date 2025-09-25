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
	"path/filepath"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	testutils "github.com/stakater-ab/mto-extension-grafana/test/utils"
	tenantv1beta3 "github.com/stakater-ab/tenant-operator/api/v1beta3"
	"k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/scheme"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	// +kubebuilder:scaffold:imports
)

// These tests use Ginkgo (BDD-style Go testing framework). Refer to
// http://onsi.github.io/ginkgo/ to learn more about Ginkgo.

var (
	ctx           context.Context
	cancel        context.CancelFunc
	testEnv       *envtest.Environment
	cfg           *rest.Config
	currentScheme *runtime.Scheme
	//k8sClient   client.Client
	k8sClient client.WithWatch
)

func TestControllers(t *testing.T) {
	currentScheme = scheme.Scheme
	RegisterFailHandler(Fail)

	RunSpecs(t, "Controller Suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))
	rootPath, err := utils.GetProjectDir()
	Expect(err).NotTo(HaveOccurred())

	ctx, cancel = context.WithCancel(context.TODO())

	err = clientgoscheme.AddToScheme(currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = extensionv1alpha1.AddToScheme(currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = tenantv1beta3.AddToScheme(currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = grafanav1beta1.AddToScheme(currentScheme)
	Expect(err).NotTo(HaveOccurred())

	By("bootstrapping test environment")
	testEnv = &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join(rootPath, "config", "crd", "bases")},
		BinaryAssetsDirectory: filepath.Join(rootPath, "bin", "k8s"),
		ErrorIfCRDPathMissing: true,
	}

	// cfg is defined in this file globally.
	cfg, err = testEnv.Start()
	Expect(err).NotTo(HaveOccurred())
	Expect(cfg).NotTo(BeNil())

	k8sClient = testutils.GetFakeK8sClient(currentScheme)
	Expect(k8sClient).NotTo(BeNil())

	ctx, cancel = context.WithCancel(context.TODO())

	k8sManager, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: currentScheme,
	})
	Expect(err).ToNot(HaveOccurred())

	err = (&GrafanaReconciler{
		Client: k8sManager.GetClient(),
		Scheme: k8sManager.GetScheme(),
	}).SetupWithManager(k8sManager)
	Expect(err).ToNot(HaveOccurred())

	go func() {
		defer GinkgoRecover()
		err = k8sManager.Start(ctx)
		Expect(err).ToNot(HaveOccurred(), "failed to run manager")
	}()
})

var _ = AfterSuite(func() {
	By("tearing down the test environment")
	cancel()
	err := testEnv.Stop()
	Expect(err).NotTo(HaveOccurred())
})
