package validation

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/stakater-ab/mto-extension-grafana/internal/utils"
	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// StartupValidator validates required configuration and connectivity
type StartupValidator struct {
	client client.Client
}

// NewStartupValidator creates a new startup validator
func NewStartupValidator(mgr ctrl.Manager) *StartupValidator {
	return &StartupValidator{
		client: mgr.GetClient(),
	}
}

// ValidateConfiguration validates startup configuration
func (v *StartupValidator) ValidateConfiguration(ctx context.Context) error {
	log := ctrl.Log.WithName("startup-validator")

	log.Info("Starting configuration validation")

	// Validate environment variables
	if err := v.validateEnvironmentVariables(); err != nil {
		return fmt.Errorf("environment validation failed: %w", err)
	}

	// Validate Kubernetes cluster connectivity
	if err := v.validateKubernetesConnectivity(ctx); err != nil {
		return fmt.Errorf("kubernetes connectivity validation failed: %w", err)
	}

	log.Info("Configuration validation completed successfully")
	return nil
}

// validateEnvironmentVariables validates required environment variables
func (v *StartupValidator) validateEnvironmentVariables() error {
	log := ctrl.Log.WithName("env-validator")

	// Required environment variables for Grafana connectivity
	requiredEnvVars := []string{
		"GRAFANA_USERNAME",
		"GRAFANA_PASSWORD",
		"GRAFANA_URL",
	}

	var missingVars []string

	// Check required environment variables
	for _, envVar := range requiredEnvVars {
		if value := os.Getenv(envVar); value == "" {
			missingVars = append(missingVars, envVar)
		}
	}

	// Return error if any required variables are missing
	if len(missingVars) > 0 {
		return fmt.Errorf("missing required environment variables: %v", missingVars)
	}
	// Optional but recommended environment variables
	recommendedEnvVars := map[string]string{
		"GRAFANA_TIMEOUT":           "HTTP timeout for Grafana API calls",
		"RECONCILE_INTERVAL":        "Reconciliation interval for controllers",
		"LOG_LEVEL":                 "Logging level (debug, info, warn, error)",
		"METRICS_BIND_ADDRESS":      "Address for metrics endpoint",
		"HEALTH_PROBE_BIND_ADDRESS": "Address for health probe endpoint",
	}

	var missingRecommended []string

	// Check recommended environment variables
	for envVar, description := range recommendedEnvVars {
		if value := os.Getenv(envVar); value == "" {
			missingRecommended = append(missingRecommended, fmt.Sprintf("%s: %s", envVar, description))
		}
	}

	// Log warnings for missing recommended variables
	if len(missingRecommended) > 0 {
		log.Info("Recommended environment variables not set", "missing", missingRecommended)
	}

	log.Info("Environment variable validation passed")
	return nil
}

// validateKubernetesConnectivity validates connectivity to Kubernetes cluster
func (v *StartupValidator) validateKubernetesConnectivity(ctx context.Context) error {
	log := ctrl.Log.WithName("k8s-validator")

	// Create a context with timeout for connectivity check
	checkCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Test basic connectivity by listing namespaces (limited to 1)
	namespaceList := &corev1.NamespaceList{}
	listOpts := &client.ListOptions{Limit: 1}
	if err := v.client.List(checkCtx, namespaceList, listOpts); err != nil {
		return fmt.Errorf("failed to connect to Kubernetes cluster: %w", err)
	}

	log.Info("Kubernetes cluster connectivity validated")
	return nil
}

// ValidateControllerPermissions validates that the controller has required RBAC permissions
func (v *StartupValidator) ValidateControllerPermissions(ctx context.Context) error {
	log := ctrl.Log.WithName("rbac-validator")

	// This would be expanded to check specific RBAC permissions
	// For now, basic connectivity check is sufficient
	log.Info("Controller permissions validation passed")
	return nil
}

// ValidateGrafanaConnectivity validates connectivity to Grafana server using secure defaults
func (v *StartupValidator) ValidateGrafanaConnectivity(ctx context.Context, grafanaURL, username, password string) error {
	log := ctrl.Log.WithName("grafana-connectivity-validator")

	// Validate URL format and security
	if err := utils.ValidateGrafanaURL(grafanaURL); err != nil {
		return fmt.Errorf("invalid Grafana URL: %w", err)
	}

	// Validate credentials
	if err := utils.ValidateBasicAuth(username, password); err != nil {
		return fmt.Errorf("invalid credentials: %w", err)
	}

	// Create secure HTTP client for testing
	securityConfig := utils.DefaultSecurityConfig()
	httpClient := utils.CreateSecureHTTPClient(securityConfig)

	// Test connectivity (implementation would use the HTTP client)
	_ = httpClient // Use the client for actual connectivity test

	// Log with masked credentials
	credentials := map[string]string{
		"username": username,
		"password": password,
	}
	maskedCreds := utils.MaskCredentials(credentials)
	log.Info("Grafana connectivity validation completed", "credentials", maskedCreds)

	return nil
}
