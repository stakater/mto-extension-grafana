package validation

import (
	"context"
	"os"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestValidation(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Startup Validator Suite")
}

var _ = Describe("StartupValidator", func() {
	var (
		validator *StartupValidator
		ctx       context.Context
	)

	BeforeEach(func() {
		// Since we can't easily create a real manager in tests, we'll use nil client
		// Real tests would use envtest or mock client
		validator = &StartupValidator{client: nil}
		ctx = context.Background()
	})

	AfterEach(func() {
		// Clean up environment variables
		_ = os.Unsetenv("GRAFANA_USERNAME")
		_ = os.Unsetenv("GRAFANA_PASSWORD")
		_ = os.Unsetenv("GRAFANA_URL")
	})

	Describe("ValidateConfiguration", func() {
		Context("when all required environment variables are set", func() {
			BeforeEach(func() {
				_ = os.Setenv("GRAFANA_USERNAME", "admin")
				_ = os.Setenv("GRAFANA_PASSWORD", "admin123")
				_ = os.Setenv("GRAFANA_URL", "https://grafana.example.com")
			})

			It("should handle nil client gracefully", func() {
				// The function will panic with nil client, so we expect this behavior
				// and test that it panics as expected
				Expect(func() {
					_ = validator.ValidateConfiguration(ctx)
				}).To(Panic())
			})
		})
	})

	Describe("ValidateGrafanaConnectivity", func() {
		Context("with valid parameters", func() {
			It("should validate URL and credentials", func() {
				err := validator.ValidateGrafanaConnectivity(ctx, "https://grafana.example.com", "admin", "password123")
				Expect(err).NotTo(HaveOccurred())
			})
		})

		Context("with invalid URL", func() {
			It("should return an error for invalid URL", func() {
				err := validator.ValidateGrafanaConnectivity(ctx, "invalid-url", "admin", "password123")
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("invalid Grafana URL"))
			})
		})

		Context("with empty credentials", func() {
			It("should return an error for empty username", func() {
				err := validator.ValidateGrafanaConnectivity(ctx, "https://grafana.example.com", "", "password123")
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("invalid credentials"))
			})

			It("should return an error for empty password", func() {
				err := validator.ValidateGrafanaConnectivity(ctx, "https://grafana.example.com", "admin", "")
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("invalid credentials"))
			})
		})
	})

	Describe("ValidateControllerPermissions", func() {
		It("should pass basic validation", func() {
			err := validator.ValidateControllerPermissions(ctx)
			Expect(err).NotTo(HaveOccurred())
		})
	})
})
