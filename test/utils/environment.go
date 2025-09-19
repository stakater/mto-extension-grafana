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

package utils

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"

	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
)

type K8SController struct {
	client.Client
	Scheme           *runtime.Scheme
	SetupWithManager func(mgr ctrl.Manager) error
	Reconcile        func(ctx context.Context, req ctrl.Request) (ctrl.Result, error)
}

type TestEnvironment interface {
	//SetUp(managerFn func(*ctrl.Manager) *K8SController) error
	SetUp(managerFn func() []any) error
	TearDown() error

	Config() *rest.Config
	TestEnvironment() *envtest.Environment
	Client() client.Client
	Context() context.Context
	Logger() logr.Logger
	Manager() *ctrl.Manager
}

type testEnvironment struct {
	isSetup    bool
	ctx        context.Context
	cancel     context.CancelFunc
	testEnv    *envtest.Environment
	cfg        *rest.Config
	k8sClient  client.Client
	k8sManager ctrl.Manager
	log        logr.Logger
}

func NewTestEnvironment() *testEnvironment {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))
	return &testEnvironment{
		isSetup: false,
		log:     logf.Log,
	}
}

func (te *testEnvironment) SetUp(managerFn func() []any) error {
	te.ctx, te.cancel = context.WithCancel(context.TODO())

	utils.RegisterSchemes(scheme.Scheme)

	var err error

	te.log.Info("bootstrapping test environment")
	te.testEnv = &envtest.Environment{
		CRDDirectoryPaths:     []string{filepath.Join("..", "..", "config", "crd", "bases")},
		ErrorIfCRDPathMissing: true,
	}

	// Retrieve the first found binary directory to allow running tests from IDEs
	if te.getFirstFoundEnvTestBinaryDir() != "" {
		te.testEnv.BinaryAssetsDirectory = te.getFirstFoundEnvTestBinaryDir()
	}

	// cfg is defined in this file globally.
	te.cfg, err = te.testEnv.Start()
	if err != nil {
		te.log.Error(err, "Failed to start test environment")
		return err
	}

	te.k8sClient, err = client.New(te.cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		te.log.Error(err, "Failed to create k8s client")
		return err
	}

	te.ctx, te.cancel = context.WithCancel(context.TODO())

	te.k8sManager, err = ctrl.NewManager(te.cfg, ctrl.Options{
		Scheme: scheme.Scheme,
	})
	if err != nil {
		te.log.Error(err, "Failed to create k8s manager")
		return err
	}

	mngrs := managerFn()
	te.registerControllerWithManager(mngrs)

	go func() {
		defer GinkgoRecover()
		err = te.k8sManager.Start(te.ctx)
		if err != nil {
			te.log.Error(err, "failed to run manager")
		}
	}()

	te.isSetup = true
	return nil
}

func (te *testEnvironment) TearDown() error {
	if !te.isSetup {
		return fmt.Errorf("environment is not set up")
	}
	te.log.Info("tearing down the test environment")
	te.cancel()
	err := te.testEnv.Stop()
	if err != nil {
		te.log.Error(err, "Failed to stop test environment")
		return err
	}

	te.isSetup = false
	return nil
}

func (te *testEnvironment) registerControllerWithManager(mngrs []any) error {
	if len(mngrs) == 0 {
		return fmt.Errorf("no managers provided")
	}

	for _, mngr := range mngrs {
		ft := reflect.TypeOf(mngr)

		// check SetupWithManager is a func
		_, ok := ft.MethodByName("SetupWithManager")

		if !ok {
			return fmt.Errorf("manager '%s' is missing SetupWithManager method", ft.Name())
		}
		// first argument is the receiver, second is *ctrl.Manager
		if ft.NumIn() != 2 {
			return fmt.Errorf("%s::SetupWithManager must have exactly one argument", ft.Name())
		}
		if ft.In(1) != reflect.TypeOf(&te.k8sManager) {
			return fmt.Errorf("%s::SetupWithManager argument must be of type *ctrl.Manager", ft.Name())
		}
		// one return value of type error
		if ft.NumOut() != 1 {
			return fmt.Errorf("%s::SetupWithManager must have exactly one return value", ft.Name())
		}
		if ft.Out(0) != reflect.TypeOf((*error)(nil)).Elem() {
			return fmt.Errorf("%s::SetupWithManager return value must be of type error", ft.Name())
		}

		reflect.ValueOf(mngr).MethodByName("SetupWithManager").Call([]reflect.Value{
			reflect.ValueOf(&te.k8sManager),
		})
	}

	return nil
}

// getFirstFoundEnvTestBinaryDir locates the first binary in the specified path.
// ENVTEST-based tests depend on specific binaries, usually located in paths set by
// controller-runtime. When running tests directly (e.g., via an IDE) without using
// Makefile targets, the 'BinaryAssetsDirectory' must be explicitly configured.
//
// This function streamlines the process by finding the required binaries, similar to
// setting the 'KUBEBUILDER_ASSETS' environment variable. To ensure the binaries are
// properly set up, run 'make setup-envtest' beforehand.
func (te *testEnvironment) getFirstFoundEnvTestBinaryDir() string {
	basePath := filepath.Join("..", "..", "bin", "k8s")
	entries, err := os.ReadDir(basePath)
	if err != nil {
		te.log.Error(err, "Failed to read directory", "path", basePath)
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return filepath.Join(basePath, entry.Name())
		}
	}
	return ""
}

func (te *testEnvironment) Config() *rest.Config {
	if !te.isSetup {
		panic("environment is not set up")
	}
	return te.cfg
}

func (te *testEnvironment) TestEnvironment() *envtest.Environment {
	if !te.isSetup {
		panic("environment is not set up")
	}
	return te.testEnv
}

func (te *testEnvironment) Client() client.Client {
	if !te.isSetup {
		panic("environment is not set up")
	}
	return te.k8sClient
}

func (te *testEnvironment) Context() context.Context {
	if !te.isSetup {
		panic("environment is not set up")
	}
	return te.ctx
}

func (te *testEnvironment) Logger() logr.Logger {
	if !te.isSetup {
		panic("environment is not set up")
	}
	return te.log
}

func (te *testEnvironment) Manager() *ctrl.Manager {
	if !te.isSetup {
		panic("environment is not set up")
	}
	return &te.k8sManager
}
