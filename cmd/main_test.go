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

package main

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/cache"

	reconcilers_grafana "github.com/stakater-ab/mto-extension-grafana/internal/controller/reconcilers/grafana"
)

func TestMain(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Main Suite")
}

var _ = Describe("Main", func() {
	It("should run a sample test", func() {
		Expect(true).To(BeTrue())
	})
})

var _ = Describe("operatorNamespace", func() {
	var nsFile string

	BeforeEach(func() {
		nsFile = filepath.Join(GinkgoT().TempDir(), "namespace")
		GinkgoT().Setenv("POD_NAMESPACE", "")
	})

	It("prefers POD_NAMESPACE", func() {
		GinkgoT().Setenv("POD_NAMESPACE", "from-env")
		Expect(os.WriteFile(nsFile, []byte("from-file"), 0o600)).To(Succeed())
		Expect(operatorNamespace(nsFile)).To(Equal("from-env"))
	})

	It("falls back to the ServiceAccount namespace file", func() {
		Expect(os.WriteFile(nsFile, []byte("from-file\n"), 0o600)).To(Succeed())
		Expect(operatorNamespace(nsFile)).To(Equal("from-file"))
	})

	It("returns empty without an error when neither is set", func() {
		Expect(operatorNamespace(nsFile)).To(BeEmpty())
	})

	It("returns the error when the namespace file cannot be read", func() {
		// A directory in place of the file gives a read error that is not "not exist".
		Expect(os.Mkdir(nsFile, 0o700)).To(Succeed())
		ns, err := operatorNamespace(nsFile)
		Expect(err).To(HaveOccurred())
		Expect(ns).To(BeEmpty())
	})
})

var _ = Describe("managerCache", func() {
	byKind := func(opts cache.Options) map[string]cache.ByObject {
		out := map[string]cache.ByObject{}
		for obj, by := range opts.ByObject {
			switch obj.(type) {
			case *corev1.Secret:
				out["Secret"] = by
			case *corev1.ServiceAccount:
				out["ServiceAccount"] = by
			default:
				out["other"] = by
			}
		}
		return out
	}

	It("caches only SSO Secrets, and ServiceAccounts only in the operator namespace", func() {
		got := byKind(managerCache("mto-system"))
		Expect(got).To(HaveLen(2))
		Expect(got["Secret"].Label.String()).To(Equal(reconcilers_grafana.LabelSsoSecret + "=true"))
		Expect(got["ServiceAccount"].Namespaces).To(HaveLen(1))
		Expect(got["ServiceAccount"].Namespaces).To(HaveKey("mto-system"))
	})

	It("caches no ServiceAccounts without the operator namespace", func() {
		got := byKind(managerCache(""))
		Expect(got).To(HaveLen(1))
		Expect(got).To(HaveKey("Secret"))
	})
})
