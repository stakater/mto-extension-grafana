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
	"sync"
	"time"

	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
)

// Cache provides caching functionality to reduce API calls
type Cache struct {
	// nolint:unused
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

// TimedOperation wraps an operation with performance monitoring
func (pm *PerformanceMonitor) TimedOperation(operation string, fn func() error) error {
	start := time.Now()
	err := fn()
	duration := time.Since(start)

	pm.RecordOperation(operation, duration)
	return err
}
