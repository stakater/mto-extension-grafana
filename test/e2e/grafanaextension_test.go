package e2e

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"

	grafanav1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	utils "github.com/stakater-ab/mto-extension-grafana/test/utils"
)

func init() {
	if err := grafanav1alpha1.AddToScheme(scheme.Scheme); err != nil {
		panic(err)
	}
}

var _ = Describe("GrafanaExtension controller", Ordered, func() {
	var (
		k8sClient client.Client
	)

	BeforeAll(func() {
		k8sClient = utils.GetK8sClient(scheme.Scheme)
	})

	It("should create Deployment and Service when GrafanaExtension is applied", func(ctx SpecContext) {
		typeNamespacedName := types.NamespacedName{
			Name:      "example-grafana",
			Namespace: "default", // TODO(user):Modify as needed
		}

		cr := utils.CreateGrafanaExtension(typeNamespacedName)

		Expect(k8sClient.Create(ctx, cr)).To(Succeed())

		Eventually(func() error {
			dep := &appsv1.Deployment{}
			return k8sClient.Get(ctx, client.ObjectKey{
				Namespace: typeNamespacedName.Namespace,
				Name:      typeNamespacedName.Name + "-deployment",
			}, dep)
		}).WithTimeout(30 * time.Second).WithPolling(2 * time.Second).Should(Succeed())

		Eventually(func() error {
			svc := &corev1.Service{}
			return k8sClient.Get(ctx, client.ObjectKey{
				Namespace: "default",
				Name:      "example-grafana-service",
			}, svc)
		}).WithTimeout(30 * time.Second).WithPolling(2 * time.Second).Should(Succeed())
	})
})
