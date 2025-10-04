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
	"context"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

// Metrics holds all the metrics for the Grafana extension controller
type Metrics struct {
	// API call metrics
	ApiCallsTotal   *prometheus.CounterVec
	ApiCallDuration *prometheus.HistogramVec
	ApiCallErrors   *prometheus.CounterVec

	// Reconciliation metrics
	ReconciliationTotal    *prometheus.CounterVec
	ReconciliationDuration *prometheus.HistogramVec
	ReconciliationErrors   *prometheus.CounterVec

	// Resource metrics
	TenantsManaged       prometheus.Gauge
	OrganizationsManaged prometheus.Gauge
	DashboardsManaged    prometheus.Gauge
	DatasourcesManaged   prometheus.Gauge

	// Health metrics
	GrafanaHealthStatus *prometheus.GaugeVec
	LastSuccessfulSync  prometheus.Gauge
}

// NewMetrics creates and registers all metrics
func NewMetrics() *Metrics {
	m := &Metrics{
		ApiCallsTotal: promauto.NewCounterVec(
			prometheus.CounterOpts{
				Name: "grafana_extension_api_calls_total",
				Help: "Total number of API calls to Grafana",
			},
			[]string{"method", "endpoint", "status"},
		),

		ApiCallDuration: promauto.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "grafana_extension_api_call_duration_seconds",
				Help:    "Duration of API calls to Grafana",
				Buckets: []float64{0.1, 0.25, 0.5, 1, 2.5, 5, 10},
			},
			[]string{"method", "endpoint"},
		),

		ApiCallErrors: promauto.NewCounterVec(
			prometheus.CounterOpts{
				Name: "grafana_extension_api_call_errors_total",
				Help: "Total number of API call errors to Grafana",
			},
			[]string{"method", "endpoint", "error_type"},
		),

		ReconciliationTotal: promauto.NewCounterVec(
			prometheus.CounterOpts{
				Name: "grafana_extension_reconciliations_total",
				Help: "Total number of reconciliations",
			},
			[]string{"controller", "result"},
		),

		ReconciliationDuration: promauto.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "grafana_extension_reconciliation_duration_seconds",
				Help:    "Duration of reconciliation operations",
				Buckets: []float64{0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30},
			},
			[]string{"controller"},
		),

		ReconciliationErrors: promauto.NewCounterVec(
			prometheus.CounterOpts{
				Name: "grafana_extension_reconciliation_errors_total",
				Help: "Total number of reconciliation errors",
			},
			[]string{"controller", "error_type"},
		),

		TenantsManaged: promauto.NewGauge(
			prometheus.GaugeOpts{
				Name: "grafana_extension_tenants_managed",
				Help: "Number of tenants currently managed",
			},
		),

		OrganizationsManaged: promauto.NewGauge(
			prometheus.GaugeOpts{
				Name: "grafana_extension_organizations_managed",
				Help: "Number of Grafana organizations currently managed",
			},
		),

		DashboardsManaged: promauto.NewGauge(
			prometheus.GaugeOpts{
				Name: "grafana_extension_dashboards_managed",
				Help: "Number of dashboards currently managed",
			},
		),

		DatasourcesManaged: promauto.NewGauge(
			prometheus.GaugeOpts{
				Name: "grafana_extension_datasources_managed",
				Help: "Number of datasources currently managed",
			},
		),

		GrafanaHealthStatus: promauto.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "grafana_extension_grafana_health_status",
				Help: "Health status of Grafana instance (1=healthy, 0=unhealthy)",
			},
			[]string{"instance", "namespace"},
		),

		LastSuccessfulSync: promauto.NewGauge(
			prometheus.GaugeOpts{
				Name: "grafana_extension_last_successful_sync_timestamp",
				Help: "Timestamp of the last successful sync operation",
			},
		),
	}

	// Register metrics with controller-runtime metrics registry
	metrics.Registry.MustRegister(
		m.ApiCallsTotal,
		m.ApiCallDuration,
		m.ApiCallErrors,
		m.ReconciliationTotal,
		m.ReconciliationDuration,
		m.ReconciliationErrors,
		m.TenantsManaged,
		m.OrganizationsManaged,
		m.DashboardsManaged,
		m.DatasourcesManaged,
		m.GrafanaHealthStatus,
		m.LastSuccessfulSync,
	)

	return m
}

// RecordApiCall records metrics for an API call
func (m *Metrics) RecordApiCall(method, endpoint, status string, duration time.Duration) {
	m.ApiCallsTotal.WithLabelValues(method, endpoint, status).Inc()
	m.ApiCallDuration.WithLabelValues(method, endpoint).Observe(duration.Seconds())
}

// RecordApiError records an API error
func (m *Metrics) RecordApiError(method, endpoint, errorType string) {
	m.ApiCallErrors.WithLabelValues(method, endpoint, errorType).Inc()
}

// RecordReconciliation records reconciliation metrics
func (m *Metrics) RecordReconciliation(controller, result string, duration time.Duration) {
	m.ReconciliationTotal.WithLabelValues(controller, result).Inc()
	m.ReconciliationDuration.WithLabelValues(controller).Observe(duration.Seconds())
}

// RecordReconciliationError records a reconciliation error
func (m *Metrics) RecordReconciliationError(controller, errorType string) {
	m.ReconciliationErrors.WithLabelValues(controller, errorType).Inc()
}

// UpdateResourceCounts updates the resource count metrics
func (m *Metrics) UpdateResourceCounts(tenants, orgs, dashboards, datasources int) {
	m.TenantsManaged.Set(float64(tenants))
	m.OrganizationsManaged.Set(float64(orgs))
	m.DashboardsManaged.Set(float64(dashboards))
	m.DatasourcesManaged.Set(float64(datasources))
}

// RecordGrafanaHealth records Grafana health status
func (m *Metrics) RecordGrafanaHealth(instance, namespace string, healthy bool) {
	value := 0.0
	if healthy {
		value = 1.0
	}
	m.GrafanaHealthStatus.WithLabelValues(instance, namespace).Set(value)
}

// RecordSuccessfulSync records timestamp of successful sync
func (m *Metrics) RecordSuccessfulSync() {
	m.LastSuccessfulSync.Set(float64(time.Now().Unix()))
}

// MetricsMiddleware provides observability for functions
type MetricsMiddleware struct {
	metrics *Metrics
}

// NewMetricsMiddleware creates a new metrics middleware
func NewMetricsMiddleware(metrics *Metrics) *MetricsMiddleware {
	return &MetricsMiddleware{
		metrics: metrics,
	}
}

// WithApiMetrics wraps an API call with metrics collection
func (mm *MetricsMiddleware) WithApiMetrics(method, endpoint string, fn func() error) error {
	start := time.Now()
	err := fn()
	duration := time.Since(start)

	status := "success"
	if err != nil {
		status = "error"
		// Categorize error types
		errorType := "unknown"
		if isTimeoutError(err) {
			errorType = "timeout"
		} else if isConnectionError(err) {
			errorType = "connection"
		} else if isAuthError(err) {
			errorType = "authentication"
		}
		mm.metrics.RecordApiError(method, endpoint, errorType)
	}

	mm.metrics.RecordApiCall(method, endpoint, status, duration)
	return err
}

// WithReconciliationMetrics wraps a reconciliation operation with metrics
func (mm *MetricsMiddleware) WithReconciliationMetrics(controller string, fn func() error) error {
	start := time.Now()
	err := fn()
	duration := time.Since(start)

	result := "success"
	if err != nil {
		result = "error"
		// Categorize error types for reconciliation
		errorType := "unknown"
		if isResourceConflict(err) {
			errorType = "conflict"
		} else if isNotFound(err) {
			errorType = "not_found"
		} else if isValidationError(err) {
			errorType = "validation"
		}
		mm.metrics.RecordReconciliationError(controller, errorType)
	}

	mm.metrics.RecordReconciliation(controller, result, duration)
	return err
}

// Helper functions to categorize errors
func isTimeoutError(err error) bool {
	// Implement timeout error detection logic
	return false // Placeholder
}

func isConnectionError(err error) bool {
	// Implement connection error detection logic
	return false // Placeholder
}

func isAuthError(err error) bool {
	// Implement authentication error detection logic
	return false // Placeholder
}

func isResourceConflict(err error) bool {
	// Implement resource conflict detection logic
	return false // Placeholder
}

func isNotFound(err error) bool {
	// Implement not found error detection logic
	return false // Placeholder
}

func isValidationError(err error) bool {
	// Implement validation error detection logic
	return false // Placeholder
}

// HealthChecker provides health check functionality
type HealthChecker struct {
	metrics *Metrics
}

// NewHealthChecker creates a new health checker
func NewHealthChecker(metrics *Metrics) *HealthChecker {
	return &HealthChecker{
		metrics: metrics,
	}
}

// CheckHealth performs a health check and records metrics
func (hc *HealthChecker) CheckHealth(ctx context.Context, instance, namespace string, checkFunc func(context.Context) error) bool {
	err := checkFunc(ctx)
	healthy := err == nil
	hc.metrics.RecordGrafanaHealth(instance, namespace, healthy)
	return healthy
}
