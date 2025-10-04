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
	"sync"
	"time"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// Cache provides caching functionality to reduce API calls
type Cache struct {
	mu            sync.RWMutex
	organizations map[string]*CachedOrganizations
	ttl           time.Duration
}

// CachedOrganizations holds cached organization data
type CachedOrganizations struct {
	Data      []*api.GrafanaOrganization
	Timestamp time.Time
}

// NewCache creates a new cache with the specified TTL
func NewCache(ttl time.Duration) *Cache {
	return &Cache{
		organizations: make(map[string]*CachedOrganizations),
		ttl:           ttl,
	}
}

// GetOrganizations returns cached organizations or nil if expired/not found
func (c *Cache) GetOrganizations(grafanaInstance string) []*api.GrafanaOrganization {
	c.mu.RLock()
	defer c.mu.RUnlock()

	cached, exists := c.organizations[grafanaInstance]
	if !exists {
		return nil
	}

	// Check if cache has expired
	if time.Since(cached.Timestamp) > c.ttl {
		return nil
	}

	return cached.Data
}

// SetOrganizations caches organization data
func (c *Cache) SetOrganizations(grafanaInstance string, organizations []*api.GrafanaOrganization) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.organizations[grafanaInstance] = &CachedOrganizations{
		Data:      organizations,
		Timestamp: time.Now(),
	}
}

// InvalidateOrganizations removes cached organization data
func (c *Cache) InvalidateOrganizations(grafanaInstance string) {
	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.organizations, grafanaInstance)
}

// Clear removes all cached data
func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.organizations = make(map[string]*CachedOrganizations)
}

// BatchProcessor provides efficient batch processing for resources
type BatchProcessor struct {
	batchSize int
	timeout   time.Duration
}

// NewBatchProcessor creates a new batch processor
func NewBatchProcessor(batchSize int, timeout time.Duration) *BatchProcessor {
	return &BatchProcessor{
		batchSize: batchSize,
		timeout:   timeout,
	}
}

// ProcessTenantOrgs processes tenant organizations in batches for better performance
func (bp *BatchProcessor) ProcessTenantOrgs(ctx context.Context, orgs []*extensionv1alpha1.TenantOrg,
	processor func(context.Context, []*extensionv1alpha1.TenantOrg) error) error {

	for i := 0; i < len(orgs); i += bp.batchSize {
		// Create batch context with timeout
		batchCtx, cancel := context.WithTimeout(ctx, bp.timeout)

		// Calculate end index for this batch
		end := i + bp.batchSize
		if end > len(orgs) {
			end = len(orgs)
		}

		// Process batch
		batch := orgs[i:end]
		err := processor(batchCtx, batch)
		cancel() // Always cancel the context

		if err != nil {
			return err
		}

		// Check if main context was cancelled
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}

	return nil
}

// OptimizedMapper provides optimized mapping functions with better performance
type OptimizedMapper struct {
	cache *Cache
}

// NewOptimizedMapper creates a new optimized mapper
func NewOptimizedMapper(cache *Cache) *OptimizedMapper {
	return &OptimizedMapper{
		cache: cache,
	}
}

// MapTenantsToOrgsOptimized provides an optimized version of tenant-to-organization mapping
// This uses maps for O(1) lookups instead of O(n) linear searches
func (om *OptimizedMapper) MapTenantsToOrgsOptimized(
	tenants []string,
	organizations []*api.GrafanaOrganization,
) []*extensionv1alpha1.TenantOrg {

	// Build organization lookup maps for O(1) access
	orgByName := make(map[string]*api.GrafanaOrganization, len(organizations))
	orgById := make(map[int]*api.GrafanaOrganization, len(organizations))

	for _, org := range organizations {
		// Skip default org (ID 1)
		if org.Id == 1 {
			continue
		}
		orgByName[org.Name] = org
		orgById[org.Id] = org
	}

	// Build tenant lookup map
	tenantSet := make(map[string]bool, len(tenants))
	for _, tenant := range tenants {
		tenantSet[tenant] = true
	}

	// Pre-allocate result slice with estimated capacity
	result := make([]*extensionv1alpha1.TenantOrg, 0, len(tenants)+len(organizations))

	// Process tenants first
	for _, tenant := range tenants {
		if org, exists := orgByName[tenant]; exists {
			// Tenant has matching organization
			result = append(result, extensionv1alpha1.NewTenantOrgStatus(
				tenant, org.Id, extensionv1alpha1.TenantOrgStatusActive))
			// Remove from map to avoid duplicate processing
			delete(orgByName, tenant)
		} else {
			// Tenant needs organization creation
			result = append(result, extensionv1alpha1.NewTenantOrgStatus(
				tenant, 0, extensionv1alpha1.TenantOrgStatusCreate))
		}
	}

	// Process remaining organizations (orphaned ones)
	for _, org := range orgByName {
		if !tenantSet[org.Name] {
			// Organization without corresponding tenant - mark for deletion
			result = append(result, extensionv1alpha1.NewTenantOrgStatus(
				org.Name, org.Id, extensionv1alpha1.TenantOrgStatusDelete))
		}
	}

	return result
}

// RateLimiter provides rate limiting functionality
type RateLimiter struct {
	ticker   *time.Ticker
	requests chan struct{}
}

// NewRateLimiter creates a new rate limiter with specified requests per second
func NewRateLimiter(requestsPerSecond int) *RateLimiter {
	if requestsPerSecond <= 0 {
		requestsPerSecond = 10 // Default to 10 requests per second
	}

	interval := time.Second / time.Duration(requestsPerSecond)
	ticker := time.NewTicker(interval)
	requests := make(chan struct{}, requestsPerSecond)

	// Pre-fill the channel
	for i := 0; i < requestsPerSecond; i++ {
		requests <- struct{}{}
	}

	rl := &RateLimiter{
		ticker:   ticker,
		requests: requests,
	}

	// Start the ticker goroutine
	go func() {
		for range ticker.C {
			select {
			case requests <- struct{}{}:
				// Token added
			default:
				// Channel full, skip
			}
		}
	}()

	return rl
}

// Wait blocks until a request token is available
func (rl *RateLimiter) Wait(ctx context.Context) error {
	select {
	case <-rl.requests:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Stop stops the rate limiter
func (rl *RateLimiter) Stop() {
	if rl.ticker != nil {
		rl.ticker.Stop()
	}
}

// PerformanceMonitor tracks performance metrics
type PerformanceMonitor struct {
	operationTimes map[string][]time.Duration
	mu             sync.RWMutex
}

// NewPerformanceMonitor creates a new performance monitor
func NewPerformanceMonitor() *PerformanceMonitor {
	return &PerformanceMonitor{
		operationTimes: make(map[string][]time.Duration),
	}
}

// RecordOperation records the duration of an operation
func (pm *PerformanceMonitor) RecordOperation(operation string, duration time.Duration) {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	if pm.operationTimes[operation] == nil {
		pm.operationTimes[operation] = make([]time.Duration, 0)
	}

	pm.operationTimes[operation] = append(pm.operationTimes[operation], duration)

	// Keep only last 100 measurements to prevent memory growth
	if len(pm.operationTimes[operation]) > 100 {
		pm.operationTimes[operation] = pm.operationTimes[operation][1:]
	}
}

// GetAverageTime returns the average time for an operation
func (pm *PerformanceMonitor) GetAverageTime(operation string) time.Duration {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	times, exists := pm.operationTimes[operation]
	if !exists || len(times) == 0 {
		return 0
	}

	var total time.Duration
	for _, t := range times {
		total += t
	}

	return total / time.Duration(len(times))
}

// TimedOperation wraps an operation with performance monitoring
func (pm *PerformanceMonitor) TimedOperation(operation string, fn func() error) error {
	start := time.Now()
	err := fn()
	duration := time.Since(start)

	pm.RecordOperation(operation, duration)
	return err
}
