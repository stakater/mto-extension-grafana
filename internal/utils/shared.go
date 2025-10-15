package utils

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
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
	fakeServerState  map[string][]byte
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
		fakeServerState:  make(map[string][]byte),
	}
	helper.globals.CreateK8sClient(helper.currentScheme)
	helper.createMainOrg()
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
		fakeServerState:  make(map[string][]byte),
	}
	helper.globals.CreateK8sClient(helper.currentScheme)
	helper.createMainOrg()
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
	log := logf.FromContext(context.TODO()).WithName("ContextBeforeAll")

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

	if t.installGrafana {
		t.InstallGrafana()
	} else {
		log.Info("Skipping Grafana installation as per configuration")
	}

	By("creating namespace for extension")
	err = CreateNamespace(t.globals.GetK8sWatchClient(), t.extension.GetNamespace())
	Expect(err).ShouldNot(HaveOccurred())

	if t.installExtension {
		log.Info("Installing Grafana Extension as per configuration")
		//By("creating the custom resource for the Kind Grafana Extension")
		//err = InstallGrafanaExtension(t.globals.GetK8sWatchClient(), string(mode))
		//Expect(err).NotTo(HaveOccurred())
	}
}

func (t *TestHelper) ContextBeforeAllHttpTest() {
	log := logf.FromContext(context.TODO()).WithName("ContextBeforeAllHttpTest")
	By("starting mock HTTP server")
	if t.server != nil {
		log.Info("Mock HTTP server already running, skipping creation")
		return
	}
	t.server = httptest.NewServer(http.HandlerFunc(t.fakeHttpServer))
}

func (t *TestHelper) ContextAfterAll() {
	By("deleting namespace for grafana")
	Expect(DeleteNamespace(t.globals.GetK8sWatchClient(), t.grafana.GetNamespace())).ShouldNot(HaveOccurred())

	By("deleting namespace for extension")
	Expect(DeleteNamespace(t.globals.GetK8sWatchClient(), t.extension.GetNamespace())).ShouldNot(HaveOccurred())
}

func (t *TestHelper) ContextAfterAllHttpTest() {
	log := logf.FromContext(context.TODO()).WithName("ContextAfterAllHttpTest")
	if t.server == nil {
		log.Info("Mock HTTP server not running, skipping closure")
		return
	}
	log.Info("Mock HTTP server running, closing it")
	t.server.Close()
	t.server = nil
}

func (t *TestHelper) InstallGrafana() {
	By("creating the custom resource for the Kind Grafana")
	err := InstallGrafana(t.globals.GetK8sWatchClient(), func(g *grafanav1beta1.Grafana) {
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

func (t *TestHelper) fakeHttpServer(w http.ResponseWriter, r *http.Request) {
	log := logf.FromContext(context.TODO()).WithName("fakeHttpServer")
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
		decoded, err := base64.StdEncoding.DecodeString(split[1])
		if err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			log.Error(err, "Error decoding 'Authorization' header")
			return
		}
		username = strings.Split(string(decoded), ":")[0]
		password = strings.Split(string(decoded), ":")[1]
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

	log.Info(
		"Serving mock response",
		"method", r.Method,
		"path", r.URL.Path,
		"username", username,
		"password", password,
	)

	content, statusCode := t.readMockDataFiles(r)
	if statusCode != http.StatusOK {
		w.WriteHeader(statusCode)
		return
	}

	w.WriteHeader(http.StatusOK)
	w.Header().Set("Content-Type", "application/json")
	bytes, err := w.Write(content)
	if err != nil {
		log.Error(err, "Error writing response", "bytesWritten", bytes)
	}
	if bytes != len(content) {
		err = fmt.Errorf("error writing full response, expected %d bytes, wrote %d bytes", len(content), bytes)
		log.Error(err, "Error writing response")
	}
}

func (t *TestHelper) createMainOrg() {
	t.fakeServerState["__orgs"] = []byte(`1`)
	t.fakeServerState["/api/orgs"] = []byte(`[{"id":1,"name":"Main Org."}]`)
}

func (t *TestHelper) readMockDataFiles(r *http.Request) ([]byte, int) {
	log := logf.FromContext(context.TODO()).WithName("readMockDataFiles")
	replacer := strings.NewReplacer(
		"/", "_",
		"?", "_",
		"&", "_",
		"=", "_")
	output := replacer.Replace(strings.TrimLeft(r.URL.Path, "/"))

	responseFile := r.Method + "_" + output + ".json"
	responseFile = strings.ToLower(responseFile)
	responseDir, err := GetProjectDir()
	if err != nil {
		log.Error(err, "could not get project directory",
			"responseFile", responseFile,
			"responseDir", responseDir,
			"error", err)
		return nil, http.StatusInternalServerError
	}
	responsesDir := filepath.Join(responseDir, "test", "http")
	responsePath := filepath.Join(responsesDir, responseFile)
	log.V(1).Info("Got path", "path", responsesDir)
	// Check if file exists, else try wildcard fallback
	if _, err := os.Stat(responsePath); err != nil {
		if os.IsNotExist(err) {
			// Try wildcard fallback
			starIdx := strings.LastIndex(responseFile, ".json")
			pattern := responseFile
			if starIdx > 0 {
				// Replace the last number before .json with *
				pattern = responseFile[:starIdx]
				pattern = regexp.MustCompile(`_[a-z0-9-]+$`).ReplaceAllString(pattern, "_*")
				pattern += ".json"
				log.Info("built wildcard pattern", "starIdx", starIdx, "pattern", pattern)
			}
			wildcardMatches, _ := filepath.Glob(filepath.Join(responsesDir, pattern))
			if len(wildcardMatches) > 0 {
				responsePath = wildcardMatches[0]
				log.Info("Serving wildcard mock response",
					"pattern", pattern,
					"responsePath", responsePath)
			} else {
				err = fmt.Errorf("response file not found: '%s' or wildcard '%s'", responsePath, pattern)
				log.Error(err, "Error checking response file",
					"responseFile", responseFile,
					"responseDir", responsesDir,
					"pattern", pattern)
				return nil, http.StatusNotFound
			}
		} else {
			// Some other error
			err = fmt.Errorf("error checking response file: %s", responsePath)
			log.Error(err, "Error checking response file")
			return nil, http.StatusInternalServerError
		}
	}

	log.V(1).Info(
		"Using mock response file",
		"responsePath", responsePath,
		"responseFile", responseFile)

	fileContents, err := os.ReadFile(responsePath)
	if err != nil {
		err = fmt.Errorf("error reading response file: %s", responsePath)
		log.Error(err, "Error reading response file")
		return nil, http.StatusInternalServerError
	}

	bodyContent := make([]byte, r.ContentLength)
	_, err = r.Body.Read(bodyContent)
	if err != nil && err.Error() != "EOF" {
		err = fmt.Errorf("error reading request body: %s", err.Error())
		log.Error(err, "Error reading request body")
		return nil, http.StatusInternalServerError
	}

	// Parse the request body as JSON for field-specific substitution
	stringContents := string(fileContents)
	if len(bodyContent) > 0 {
		var payloadData map[string]interface{}
		if err := json.Unmarshal(bodyContent, &payloadData); err == nil {
			// Support field-specific replacements like {{PAYLOAD.Dashboard}}, {{PAYLOAD.FolderUID}}
			stringContents = t.replacePayloadFields(stringContents, payloadData)
		}
	}

	// Fallback to simple payload replacement for backward compatibility
	replacer = strings.NewReplacer(
		"\"{{PAYLOAD}}\"", string(bodyContent),
	)
	stringContents = replacer.Replace(stringContents)

	return []byte(stringContents), http.StatusOK
}

// replacePayloadFields replaces {{PAYLOAD.field}} placeholders with values from the parsed JSON payload
func (t *TestHelper) replacePayloadFields(content string, payloadData map[string]interface{}) string {
	// Use regex to find all {{PAYLOAD.field}} patterns
	re := regexp.MustCompile(`\{\{PAYLOAD\.([^}]+)\}\}`)
	matches := re.FindAllStringSubmatch(content, -1)

	for _, match := range matches {
		if len(match) != 2 {
			continue
		}
		fullMatch := match[0] // {{PAYLOAD.field}}
		fieldPath := match[1] // field

		// Get the value from the payload using dot notation
		value := t.getNestedValue(payloadData, fieldPath)
		if value != nil {
			// Convert value to JSON string
			valueBytes, err := json.Marshal(value)
			if err == nil {
				content = strings.ReplaceAll(content, fullMatch, string(valueBytes))
			}
		}
	}

	return content
}

// getNestedValue retrieves a value from nested map using dot notation (e.g., "dashboard.title")
func (t *TestHelper) getNestedValue(data map[string]interface{}, path string) interface{} {
	keys := strings.Split(path, ".")
	current := data

	for i, key := range keys {
		if i == len(keys)-1 {
			// Last key, return the value
			return current[key]
		}

		// Navigate deeper
		if nextLevel, ok := current[key].(map[string]interface{}); ok {
			current = nextLevel
		} else {
			// Path doesn't exist or isn't a nested object
			return nil
		}
	}

	return nil
}
