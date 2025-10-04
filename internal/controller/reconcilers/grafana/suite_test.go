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
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	//grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	//extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	//tenantv1beta3 "github.com/stakater-ab/tenant-operator/api/v1beta3"

	utils "github.com/stakater-ab/mto-extension-grafana/internal/utils"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
)

// These tests use Ginkgo (BDD-style Go testing framework). Refer to
// http://onsi.github.io/ginkgo/ to learn more about Ginkgo.

var (
	testHelper = utils.NewTestHelper()
)

func TestReconcilerGrafana(t *testing.T) {
	/*
		// Create a new scheme with all required types
		scheme := clientgoscheme.Scheme

		// Add extension types
		err := extensionv1alpha1.AddToScheme(scheme)
		Expect(err).NotTo(HaveOccurred())

		// Add tenant operator types
		err = tenantv1beta3.AddToScheme(scheme)
		Expect(err).NotTo(HaveOccurred())

		// Add grafana operator types
		err = grafanav1beta1.AddToScheme(scheme)
		Expect(err).NotTo(HaveOccurred())

		testHelper.SetCurrentScheme(scheme)
	*/
	testHelper.SetCurrentScheme(clientgoscheme.Scheme)
	RegisterFailHandler(Fail)

	RunSpecs(t, "Grafana Reconciler Suite")
}

var _ = BeforeSuite(testHelper.CommonBeforeSuite)

var _ = AfterSuite(testHelper.CommonAfterSuite)

//func registerGrafanaReconciler(mgr manager.Manager) error {
//	return (&controller.GrafanaReconciler{
//		Client: mgr.GetClient(),
//		Scheme: mgr.GetScheme(),
//	}).SetupWithManager(mgr)
//}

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

	//err = (&controller.GrafanaReconciler{
	//	Client: k8sManager.GetClient(),
	//	Scheme: k8sManager.GetScheme(),
	//}).SetupWithManager(k8sManager)
	//Expect(err).ToNot(HaveOccurred())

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
