package e2e

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/controller-runtime/pkg/client"

	mto "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
)

var _ = Describe("Tenant Onboarding", Ordered, func() {
	var k8sClient client.Client
	var dynamicClient dynamic.Interface
	var grafanaAPI string

	BeforeAll(func() {
		k8sClient = getK8sClient()
		dynamicClient = getDynamicClient()
		grafanaAPI = "http://grafana.mto-system.svc.cluster.local:3000/api"
	})

	It("should create a Grafana org when a Tenant CR is created", func(ctx SpecContext) {
		tenant := &mto.Tenant{
			ObjectMeta: metav1.ObjectMeta{
				Name: "tenant-red",
			},
			Spec: mto.TenantSpec{
				DisplayName: "Tenant Red",
			},
		}

		By("applying the Tenant CR")
		Expect(k8sClient.Create(ctx, tenant)).To(Succeed())

		By("verifying Grafana org is created via API")
		Eventually(func() int {
			orgID, err := fetchOrgIDByName(grafanaAPI, "tenant-red")
			if err != nil {
				return -1
			}
			return orgID
		}).WithTimeout(60 * time.Second).WithPolling(5 * time.Second).Should(BeNumerically(">", 0))

		By("checking default datasource exists in that org")
		Eventually(func() bool {
			ok, _ := orgHasDatasource(grafanaAPI, "tenant-red", "Prometheus")
			return ok
		}).WithTimeout(60 * time.Second).Should(BeTrue())
	})
})
