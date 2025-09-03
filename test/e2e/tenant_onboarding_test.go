package e2e

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	utils "github.com/stakater-ab/mto-extension-grafana/test/utils"
	mtocommon "github.com/stakater-ab/tenant-operator/api/common"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
)

var _ = Describe("Tenant Onboarding", Ordered, func() {
	var k8sClient client.Client
	var grafanaAPI string

	BeforeAll(func() {
		k8sClient = utils.GetK8sClient()
		_ = utils.GetDynamicClient() // not used yet
		grafanaAPI = "http://grafana.mto-system.svc.cluster.local:3000/api"
	})

	It("should create a Grafana org when a Tenant CR is created", func(ctx SpecContext) {
		tenant := &mto.Tenant{
			ObjectMeta: metav1.ObjectMeta{
				Name: "tenant-red",
			},
			Spec: mto.TenantSpec{
				AccessControl: mto.AccessControl{
					Owners: mtocommon.Members{
						Users: []string{"Red", "Green"},
					},
				},
			},
		}

		By("applying the Tenant CR")
		Expect(k8sClient.Create(ctx, tenant)).To(Succeed())

		By("verifying Grafana org is created via API")
		Eventually(func() int {
			orgID, _ := utils.FetchOrgIDByName(grafanaAPI, "tenant-red")
			return orgID
		}).WithTimeout(60 * time.Second).WithPolling(5 * time.Second).Should(BeNumerically(">", 0))

		By("checking default datasource exists in that org")
		Eventually(func() bool {
			ok, _ := utils.OrgHasDatasource(grafanaAPI, "tenant-red", "Prometheus")
			return ok
		}).WithTimeout(60 * time.Second).Should(BeTrue())
	})
})
