package utils

import (
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Security Utils", func() {
	Describe("ValidateGrafanaURL", func() {
		It("should accept valid HTTPS URLs", func() {
			err := ValidateGrafanaURL("https://grafana.example.com")
			Expect(err).NotTo(HaveOccurred())
		})

		It("should reject HTTP URLs for security", func() {
			err := ValidateGrafanaURL("http://grafana.example.com")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("HTTPS"))
		})

		It("should reject invalid URLs", func() {
			err := ValidateGrafanaURL("not-a-url")
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("ValidateBasicAuth", func() {
		It("should accept valid credentials", func() {
			err := ValidateBasicAuth("admin", "password123")
			Expect(err).NotTo(HaveOccurred())
		})

		It("should reject empty username", func() {
			err := ValidateBasicAuth("", "password123")
			Expect(err).To(HaveOccurred())
		})
	})
})

var _ = Describe("Performance Utils", func() {
	Describe("NewCache", func() {
		It("should create a new cache", func() {
			cache := NewCache(5 * time.Minute)
			Expect(cache).NotTo(BeNil())
		})
	})
})
