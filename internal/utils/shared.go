package utils

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"

	//lint:ignore ST1001 ignore lint error for now
	. "github.com/onsi/ginkgo/v2"
	//lint:ignore ST1001 ignore lint error for now
	. "github.com/onsi/gomega"

	grafanav1beta1 "github.com/grafana/grafana-operator/v5/api/v1beta1"
	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"

	mtocommon "github.com/stakater-ab/tenant-operator/api/common"
	tenantv1beta3 "github.com/stakater-ab/tenant-operator/api/v1beta3"

	//"k8s.io/apiextensions-apiserver/pkg/client/clientset/clientset/scheme"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/manager"
)

type ReconcilerRegistrar func(manager.Manager) error

type TestHelper struct {
	globals          *GlobalType
	currentScheme    *runtime.Scheme
	server           *httptest.Server
	extension        Application
	grafana          Application
	tenantName       string
	defaultName      string
	installGrafana   bool
	installExtension bool
	registrars       []ReconcilerRegistrar
}

func NewTestHelper() *TestHelper {
	g := NewGlobals()
	helper := &TestHelper{
		globals:          g,
		currentScheme:    clientgoscheme.Scheme,
		tenantName:       "mytenant",
		defaultName:      "default",
		installGrafana:   true,
		installExtension: false,
		registrars:       []ReconcilerRegistrar{},
	}
	helper.globals.CreateK8sClient(helper.currentScheme)
	return helper
}

func NewTestHelperFromGlobals(globals *GlobalType) *TestHelper {
	helper := &TestHelper{
		globals:          globals,
		currentScheme:    clientgoscheme.Scheme,
		tenantName:       "mytenant",
		defaultName:      "default",
		installGrafana:   true,
		installExtension: false,
		registrars:       []ReconcilerRegistrar{},
	}
	helper.globals.CreateK8sClient(helper.currentScheme)
	return helper
}

func (t *TestHelper) GetGlobals() *GlobalType {
	return t.globals
}

func (t *TestHelper) GetScheme() *runtime.Scheme {
	return t.currentScheme
}

func (t *TestHelper) GetServer() *httptest.Server {
	return t.server
}

func (t *TestHelper) GetExtension() Application {
	return t.extension
}

func (t *TestHelper) GetGrafana() Application {
	return t.grafana
}

func (t *TestHelper) GetTenantName() string {
	return t.tenantName
}

func (t *TestHelper) GetDefaultName() string {
	return t.defaultName
}

func (t *TestHelper) ShouldInstallGrafana() bool {
	return t.installGrafana
}

func (t *TestHelper) SetInstallGrafana(install bool) *TestHelper {
	t.installGrafana = install
	return t
}

func (t *TestHelper) ShouldInstallExtension() bool {
	return t.installExtension
}

func (t *TestHelper) SetInstallExtension(install bool) *TestHelper {
	t.installExtension = install
	return t
}

func (t *TestHelper) SetCurrentScheme(current *runtime.Scheme) *TestHelper {
	t.currentScheme = current
	return t
}

func (t *TestHelper) RegisterReconcilers(k8sManager manager.Manager, registrar ReconcilerRegistrar) {
	err := registrar(k8sManager)
	Expect(err).ToNot(HaveOccurred())
}

func (t *TestHelper) CommonBeforeSuite() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))
	rootPath, err := GetProjectDir()
	Expect(err).NotTo(HaveOccurred())

	ctx, cancel := context.WithCancel(context.TODO())
	Expect(ctx).NotTo(BeNil())
	Expect(cancel).NotTo(BeNil())

	err = clientgoscheme.AddToScheme(t.currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = extensionv1alpha1.AddToScheme(t.currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = tenantv1beta3.AddToScheme(t.currentScheme)
	Expect(err).NotTo(HaveOccurred())
	err = grafanav1beta1.AddToScheme(t.currentScheme)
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

	//t.globals.CreateK8sClient(t.currentScheme)
	t.globals.CreateK8sWatchClient(t.currentScheme, []client.Object{})

	//k8sClient := testGetFakeK8sClient(currentScheme)
	//k8sClient := t.globals.GetK8sWatchClient()
	k8sClient := t.globals.GetK8sClient()
	Expect(k8sClient).NotTo(BeNil())

	k8sManager, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: t.currentScheme,
	})
	Expect(err).ToNot(HaveOccurred())

	if len(t.registrars) > 0 {
		for _, fn := range t.registrars {
			err := fn(k8sManager)
			Expect(err).ToNot(HaveOccurred())
		}
	}

	//err = (&controller.GrafanaReconciler{
	//	Client: k8sManager.GetClient(),
	//	Scheme: k8sManager.GetScheme(),
	//}).SetupWithManager(k8sManager)
	//Expect(err).ToNot(HaveOccurred())

	t.globals.SetContext(ctx).
		SetCancelFunc(cancel).
		SetTestEnv(testEnv).
		SetConfig(cfg).
		SetScheme(t.currentScheme)

	go func() {
		defer GinkgoRecover()
		err = k8sManager.Start(ctx)
		Expect(err).ToNot(HaveOccurred(), "failed to run manager")
	}()
}

func (t *TestHelper) CommonAfterSuite() {
	By("tearing down the test environment")
	(t.globals.GetCancelFunc())()
	err := t.globals.GetTestEnv().Stop()
	Expect(err).NotTo(HaveOccurred())
}

func (t *TestHelper) ContextBeforeAll() {

	By("creating tenant in Tenant Operator")
	ten := &tenantv1beta3.Tenant{
		ObjectMeta: metav1.ObjectMeta{
			Name: t.tenantName,
		},
		Spec: tenantv1beta3.TenantSpec{
			AccessControl: tenantv1beta3.AccessControl{
				Owners: mtocommon.Members{
					Users: []string{"owner1", "owner2"},
				},
				Editors: mtocommon.Members{
					Users: []string{"edituser1", "edituser2"},
				},
				Viewers: mtocommon.Members{
					Users: []string{"viewuser1", "viewuser2"},
				},
			},
			Namespaces: &tenantv1beta3.Namespaces{
				WithTenantPrefix: []mtocommon.Namespace{"namespace1", "namespace2"},
			},
		},
	}

	t.globals.CreateK8sWatchClient(t.currentScheme, []client.Object{
		ten,
	})
	t.extension = NewGrafanaExtensionInstance()
	t.grafana = NewGrafanaInstance()

	By("creating namespace for grafana")
	err := CreateNamespace(t.globals.GetK8sWatchClient(), t.grafana.GetNamespace())
	Expect(err).ShouldNot(HaveOccurred())

	By("creating the custom resource for the Kind Grafana")
	if t.installGrafana {
		err = InstallGrafana(t.globals.GetK8sWatchClient(), func(g *grafanav1beta1.Grafana) {
			if t.server != nil && t.server.URL != "" {
				g.Status = grafanav1beta1.GrafanaStatus{
					AdminURL:    t.server.URL,
					Stage:       grafanav1beta1.OperatorStageComplete,
					StageStatus: grafanav1beta1.OperatorStageResultSuccess,
					Dashboards:  grafanav1beta1.NamespacedResourceList{},
					Datasources: grafanav1beta1.NamespacedResourceList{
						"grafana/loki/loki-datasource",
						"grafana/mimir/mimir-datasource",
						"grafana/tempo/tempo-datasource",
					},
					Version: "11.3.0",
				}
			}
		})
		Expect(err).NotTo(HaveOccurred())
	}

	By("creating namespace for extension")
	err = CreateNamespace(t.globals.GetK8sWatchClient(), t.extension.GetNamespace())
	Expect(err).ShouldNot(HaveOccurred())

	//By("creating the custom resource for the Kind Grafana Extension")
	//err = InstallGrafanaExtension(globals.GetK8sWatchClient(), string(mode))
	//Expect(err).NotTo(HaveOccurred())
}

func (t *TestHelper) ContextBeforeAllHttpTest() {
	log := logf.FromContext(context.TODO()).WithName("ContextBeforeAllHttpTest")
	By("starting mock HTTP server")
	if t.server != nil {
		log.Info("Mock HTTP server already running, skipping creation")
		return
	}
	t.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var (
			err      error
			username string
			password string
		)
		if r.Header.Get("Authorization") != "" && strings.HasPrefix(r.Header.Get("Authorization"), "Basic") {
			split := strings.Split(r.Header.Get("Authorization"), " ")
			if len(split) != 2 || split[1] == "" {
				w.WriteHeader(http.StatusUnauthorized)
				err := fmt.Errorf("invalid 'Authorization' header format")
				log.Error(err, "Error checking response file")
				return
			}
		} else {
			err = fmt.Errorf("expected 'Authorization' header, got: %s", r.Header.Get("Authorization"))
			log.Error(err, "Authorization header missing or invalid")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		if r.Header.Get("Accept") != "application/json" {
			err = fmt.Errorf("expected 'Accept: application/json' header, got: %s", r.Header.Get("Accept"))
			log.Error(err, "Error checking response file")
			w.WriteHeader(http.StatusNotAcceptable)
			return
		}

		responseFile := r.Method + "_" + strings.ReplaceAll(strings.TrimLeft(r.URL.Path, "/"), "/", "_") + ".json"
		responseFile = strings.ToLower(responseFile)
		responseDir, err := GetProjectDir()
		if err != nil {
			log.Error(err, "could not get project directory", "responseFile", responseFile, "responseDir", responseDir, "error", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		responsePath := filepath.Join(responseDir, "test", "http", responseFile)
		log.V(1).Info("Got path", "path", responsePath)
		// Check if file exists
		if _, err := os.Stat(responsePath); err != nil {
			if os.IsNotExist(err) {
				err = fmt.Errorf("response file not found: %s", responsePath)
				log.Error(err, "Error checking response file")
				w.WriteHeader(http.StatusNotFound)
				return
			}
			// Some other error
			err = fmt.Errorf("error checking response file: %s", responsePath)
			log.Error(err, "Error checking response file")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		log.Info(
			"Serving mock response",
			"method", r.Method,
			"path", r.URL.Path,
			"responseFile", responseFile,
			"responsePath", responsePath,
			"username", username,
			"password", password,
		)

		fileContents, err := os.ReadFile(responsePath)
		if err != nil {
			err = fmt.Errorf("error reading response file: %s", responsePath)
			log.Error(err, "Error reading response file")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		w.Header().Set("Content-Type", "application/json")
		w.Write(fileContents)
	}))
}

func (t *TestHelper) ContextAfterAll() {
	By("deleting namespace for grafana")
	Expect(DeleteNamespace(t.globals.GetK8sWatchClient(), t.grafana.GetNamespace())).ShouldNot(HaveOccurred())

	By("deleting namespace for extension")
	Expect(DeleteNamespace(t.globals.GetK8sWatchClient(), t.extension.GetNamespace())).ShouldNot(HaveOccurred())
}

func (t *TestHelper) ContextAfterAllHttpTest() {
	if t.server != nil {
		t.server.Close()
	}
}
