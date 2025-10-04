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

package utils

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// SecurityConfig holds security-related configuration
type SecurityConfig struct {
	// HTTP client timeout settings
	Timeout             time.Duration
	TLSHandshakeTimeout time.Duration
	IdleConnTimeout     time.Duration
	MaxIdleConns        int
	MaxIdleConnsPerHost int

	// TLS configuration
	TLSInsecureSkipVerify bool
	TLSMinVersion         uint16

	// Authentication
	MaskCredentialsInLogs bool
}

// DefaultSecurityConfig returns secure default configuration
func DefaultSecurityConfig() *SecurityConfig {
	return &SecurityConfig{
		Timeout:               30 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		IdleConnTimeout:       90 * time.Second,
		MaxIdleConns:          100,
		MaxIdleConnsPerHost:   10,
		TLSInsecureSkipVerify: false,            // Always verify TLS by default
		TLSMinVersion:         tls.VersionTLS12, // Minimum TLS 1.2
		MaskCredentialsInLogs: true,
	}
}

// CreateSecureHTTPClient creates an HTTP client with security best practices
func CreateSecureHTTPClient(config *SecurityConfig) *http.Client {
	if config == nil {
		config = DefaultSecurityConfig()
	}

	transport := &http.Transport{
		TLSHandshakeTimeout:   config.TLSHandshakeTimeout,
		IdleConnTimeout:       config.IdleConnTimeout,
		ResponseHeaderTimeout: 10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		MaxIdleConns:          config.MaxIdleConns,
		MaxIdleConnsPerHost:   config.MaxIdleConnsPerHost,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: config.TLSInsecureSkipVerify,
			MinVersion:         config.TLSMinVersion,
		},
	}

	return &http.Client{
		Timeout:   config.Timeout,
		Transport: transport,
	}
}

// ValidateGrafanaURL validates and sanitizes a Grafana URL
func ValidateGrafanaURL(grafanaURL string) error {
	if grafanaURL == "" {
		return fmt.Errorf("grafana URL cannot be empty")
	}

	parsedURL, err := url.Parse(grafanaURL)
	if err != nil {
		return fmt.Errorf("invalid URL format: %w", err)
	}

	// Ensure scheme is https for production
	if parsedURL.Scheme != "https" && parsedURL.Scheme != "http" {
		return fmt.Errorf("URL scheme must be http or https, got: %s", parsedURL.Scheme)
	}

	// Warn if using http (should be logged by caller)
	if parsedURL.Scheme == "http" {
		// Allow HTTP in development/test environments
		// Production deployments should enforce HTTPS
		// Log this as a security concern if needed
		return fmt.Errorf("HTTP URLs are not recommended for production use, consider using HTTPS")
	}

	// Ensure host is present
	if parsedURL.Host == "" {
		return fmt.Errorf("URL must include a host")
	}

	return nil
}

// MaskCredentials masks sensitive information for logging
func MaskCredentials(credentials map[string]string) map[string]string {
	masked := make(map[string]string)

	for key, value := range credentials {
		lowerKey := strings.ToLower(key)

		// List of sensitive keys that should be masked
		sensitiveKeys := []string{
			"password", "secret", "token", "key", "auth",
			"client_secret", "client-secret", "clientsecret",
			"api_key", "api-key", "apikey",
			"bearer", "basic",
		}

		shouldMask := false
		for _, sensitiveKey := range sensitiveKeys {
			if strings.Contains(lowerKey, sensitiveKey) {
				shouldMask = true
				break
			}
		}

		if shouldMask {
			masked[key] = MaskString(value)
		} else {
			masked[key] = value
		}
	}

	return masked
}

// MaskString masks a string for logging, showing only first and last 2 characters
func MaskString(s string) string {
	if len(s) <= 4 {
		return "****"
	}
	return s[:2] + "****" + s[len(s)-2:]
}

// ValidateBasicAuth validates basic authentication credentials
func ValidateBasicAuth(username, password string) error {
	if username == "" {
		return fmt.Errorf("username cannot be empty")
	}

	if password == "" {
		return fmt.Errorf("password cannot be empty")
	}

	// Basic password strength checks
	if len(password) < 8 {
		return fmt.Errorf("password should be at least 8 characters long")
	}

	return nil
}

// SanitizeLogMessage removes or masks sensitive information from log messages
func SanitizeLogMessage(message string, sensitiveValues []string) string {
	sanitized := message

	for _, sensitive := range sensitiveValues {
		if sensitive != "" && len(sensitive) > 0 {
			// Replace sensitive values with masked version
			masked := MaskString(sensitive)
			sanitized = strings.ReplaceAll(sanitized, sensitive, masked)
		}
	}

	return sanitized
}

// SecurityHeaders returns recommended security headers for HTTP responses
func SecurityHeaders() map[string]string {
	return map[string]string{
		"X-Content-Type-Options":    "nosniff",
		"X-Frame-Options":           "DENY",
		"X-XSS-Protection":          "1; mode=block",
		"Strict-Transport-Security": "max-age=31536000; includeSubDomains",
		"Content-Security-Policy":   "default-src 'self'",
		"Referrer-Policy":           "strict-origin-when-cross-origin",
	}
}
