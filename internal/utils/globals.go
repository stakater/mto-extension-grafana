package utils

import (
	"context"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
)

var Global *GlobalType

type GlobalType struct {
	ctx            context.Context
	cancel         context.CancelFunc
	testEnv        *envtest.Environment
	cfg            *rest.Config
	currentScheme  *runtime.Scheme
	k8sWatchClient client.WithWatch
	k8sClient      client.Client
}

func NewGlobals() *GlobalType {
	Global = &GlobalType{}
	return Global
}

func (g *GlobalType) CreateK8sWatchClient(scheme *runtime.Scheme, obj []client.Object) *GlobalType {
	// Create client with the enriched scheme
	f := crfake.NewClientBuilder().WithScheme(scheme)

	if len(obj) > 0 {
		f.WithObjects(obj...)
	}
	g.k8sWatchClient = f.Build()

	return g
}

func (g *GlobalType) GetK8sWatchClient() client.WithWatch {
	return g.k8sWatchClient
}

func (g *GlobalType) SetK8sWatchClient(k8sWatchClient client.WithWatch) *GlobalType {
	g.k8sWatchClient = k8sWatchClient
	return g
}

func (g *GlobalType) CreateK8sClient(scheme *runtime.Scheme) *GlobalType {
	log := logf.FromContext(context.TODO())
	// Try in-cluster config, fallback to local kubeconfig
	cfg, err := rest.InClusterConfig()
	if err != nil {
		log.Info("Falling back to local kubeconfig as in-cluster config not found")
		// Fallback to kubeconfig
		kubeconfig := clientcmd.RecommendedHomeFile
		cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
		if err != nil {
			// In test environments or CI, kubeconfig might not exist
			// We'll skip creating the client and it will be set up later by the test environment
			log.Info("No kubeconfig found, skipping k8s client creation (likely in test environment)")
			return g
		}
	}
	// Create client with the enriched scheme
	c, err := client.New(cfg, client.Options{Scheme: scheme})
	if err != nil {
		panic(err)
	}
	g.k8sClient = c

	return g
}

func (g *GlobalType) GetK8sClient() client.Client {
	if g.k8sClient == nil {
		return g.k8sWatchClient
	}
	return g.k8sClient
}

func (g *GlobalType) SetK8sClient(k8sClient client.Client) *GlobalType {
	g.k8sClient = k8sClient
	return g
}

func (g *GlobalType) GetScheme() *runtime.Scheme {
	return g.currentScheme
}

func (g *GlobalType) SetScheme(scheme *runtime.Scheme) *GlobalType {
	g.currentScheme = scheme
	return g
}

func (g *GlobalType) GetConfig() *rest.Config {
	return g.cfg
}

func (g *GlobalType) SetConfig(cfg *rest.Config) *GlobalType {
	g.cfg = cfg
	return g
}

func (g *GlobalType) GetContext() context.Context {
	return g.ctx
}

func (g *GlobalType) SetContext(ctx context.Context) *GlobalType {
	g.ctx = ctx
	return g
}

func (g *GlobalType) GetCancelFunc() context.CancelFunc {
	return g.cancel
}

func (g *GlobalType) SetCancelFunc(cancel context.CancelFunc) *GlobalType {
	g.cancel = cancel
	return g
}

func (g *GlobalType) GetTestEnv() *envtest.Environment {
	return g.testEnv
}

func (g *GlobalType) SetTestEnv(testEnv *envtest.Environment) *GlobalType {
	g.testEnv = testEnv
	return g
}
