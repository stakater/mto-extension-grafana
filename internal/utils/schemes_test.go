package utils

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"k8s.io/client-go/kubernetes/scheme"
)

var _ = Describe("GrafanaExtension Utils", func() {
	Context("When trying to register schemes", func() {
		It("Should happen without any errors", func() {
			Expect(RegisterSchemes(scheme.Scheme)).To(BeNil())
		})
	})
})
