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

/*
import (
	//"context"
	//"path/filepath"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	//grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	//extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	helper "github.com/stakater-ab/mto-extension-grafana/internal/helper"
	//tenantv1beta3 "github.com/stakater-ab/tenant-operator/api/v1beta3"
	"k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/scheme"
	//clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	//ctrl "sigs.k8s.io/controller-runtime"
	//"sigs.k8s.io/controller-runtime/pkg/client"
	//"sigs.k8s.io/controller-runtime/pkg/envtest"
	//logf "sigs.k8s.io/controller-runtime/pkg/log"
	//"sigs.k8s.io/controller-runtime/pkg/log/zap"
	//"sigs.k8s.io/controller-runtime/pkg/manager"
	// +kubebuilder:scaffold:imports
)
*/
// These tests use Ginkgo (BDD-style Go testing framework). Refer to
// http://onsi.github.io/ginkgo/ to learn more about Ginkgo.

/*
var (
	testHelper = helper.NewTestHelper()
)

func TestControllers(t *testing.T) {
	testHelper.SetCurrentScheme(scheme.Scheme).SetInstallGrafana(false) // Avoid installing Grafana for controller tests
	RegisterFailHandler(Fail)

	RunSpecs(t, "Controller Suite")
}

var _ = BeforeSuite(testHelper.CommonBeforeSuite)

var _ = AfterSuite(testHelper.CommonAfterSuite)
*/

/*
var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))
	rootPath, err := utils.GetProjectDir()
	Expect(err).NotTo(HaveOccurred())

	ctx, cancel := context.WithCancel(context.TODO())
	Expect(ctx).NotTo(BeNil())
	Expect(cancel).NotTo(BeNil())

	err = clientgoscheme.AddToScheme(currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = extensionv1alpha1.AddToScheme(currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = tenantv1beta3.AddToScheme(currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = grafanav1beta1.AddToScheme(currentScheme)
	Expect(err).NotTo(HaveOccurred())

	By("bootstrapping test environment")
	testEnv := &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join(rootPath, "config", "crd", "bases")},
		BinaryAssetsDirectory: filepath.Join(rootPath, "bin", "k8s"),
		ErrorIfCRDPathMissing: true,
	}

	// cfg is defined in this file globally.
	cfg, err := testEnv.Start()
	Expect(cfg).NotTo(BeNil())
	Expect(err).NotTo(HaveOccurred())

	globals.CreateK8sWatchClient(currentScheme, []client.Object{})

	//k8sClient := testutils.GetFakeK8sClient(currentScheme)
	k8sClient := globals.GetK8sWatchClient()
	Expect(k8sClient).NotTo(BeNil())

	k8sManager, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: currentScheme,
	})
	Expect(err).ToNot(HaveOccurred())

	err = (&GrafanaReconciler{
		Client: k8sManager.GetClient(),
		Scheme: k8sManager.GetScheme(),
	}).SetupWithManager(k8sManager)
	Expect(err).ToNot(HaveOccurred())

	globals.SetContext(ctx).
		SetCancelFunc(cancel).
		SetTestEnv(testEnv).
		SetConfig(cfg).
		SetScheme(currentScheme)

	go func() {
		defer GinkgoRecover()
		err = k8sManager.Start(ctx)
		Expect(err).ToNot(HaveOccurred(), "failed to run manager")
	}()
})
*/

/*
var _ = AfterSuite(func() {
	By("tearing down the test environment")
	(globals.GetCancelFunc())()
	err := globals.GetTestEnv().Stop()
	Expect(err).NotTo(HaveOccurred())
})
*/
