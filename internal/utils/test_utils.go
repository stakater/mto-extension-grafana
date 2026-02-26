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
	"encoding/json"
	"fmt"
	"testing"
	"time"

	extensionv1alpha1 "github.com/stakater-ab/mto-extension-grafana/api/v1alpha1"
	api "github.com/stakater-ab/mto-extension-grafana/internal/client"
	mtocommon "github.com/stakater-ab/tenant-operator/api/common"
	mto "github.com/stakater-ab/tenant-operator/api/v1beta3"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// TestUtils provides utilities for testing
type TestUtils struct {
	scheme *runtime.Scheme
}

// NewTestUtils creates new test utilities
func NewTestUtils() *TestUtils {
	scheme := runtime.NewScheme()
	_ = corev1.AddToScheme(scheme)
	_ = mto.AddToScheme(scheme)
	_ = extensionv1alpha1.AddToScheme(scheme)

	return &TestUtils{
		scheme: scheme,
	}
}

// CreateTestTenant creates a test tenant for testing
func (tu *TestUtils) CreateTestTenant(name, namespace string) *mto.Tenant {
	return &mto.Tenant{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: mto.TenantSpec{
			AccessControl: mto.AccessControl{
				Owners: mtocommon.Members{
					Users: []string{"owner1", "owner2"},
				},
				Editors: mtocommon.Members{
					Users: []string{"edituser1", "edituser2"},
				},
				Viewers: mtocommon.Members{
					Users: []string{"viewuser1", "viewuser2"},
				},
			},
			Namespaces: &mto.Namespaces{
				WithTenantPrefix: []mtocommon.Namespace{"namespace1", "namespace2"},
			},
		},
	}
}

// CreateTestGrafanaExtension creates a test Grafana extension
func (tu *TestUtils) CreateTestGrafanaExtension(name, namespace, grafanaName, grafanaNamespace string) *extensionv1alpha1.Grafana {
	return &extensionv1alpha1.Grafana{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: extensionv1alpha1.GrafanaSpec{
			Server: extensionv1alpha1.ServerSpec{
				Name:      grafanaName,
				Namespace: grafanaNamespace,
			},
		},
	}
}

// CreateTestOrganizations creates test Grafana organizations
func (tu *TestUtils) CreateTestOrganizations() []*api.GrafanaOrganization {
	return []*api.GrafanaOrganization{
		{Id: 1, Name: "Main Org."}, // Default org, should be skipped
		{Id: 2, Name: "tenant1"},
		{Id: 3, Name: "tenant2"},
		{Id: 4, Name: "orphan-org"}, // Org without corresponding tenant
	}
}

// CreateFakeClient creates a fake Kubernetes client for testing
func (tu *TestUtils) CreateFakeClient(objects ...runtime.Object) *fake.ClientBuilder {
	return fake.NewClientBuilder().WithScheme(tu.scheme).WithRuntimeObjects(objects...)
}

// CreateTestContext creates a test context with timeout
func (tu *TestUtils) CreateTestContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// MockGrafanaClient creates a mock Grafana API client for testing
type MockGrafanaClient struct {
	Organizations []*api.GrafanaOrganization
	CallCount     map[string]int
	ShouldError   bool
	ErrorMessage  string
}

// NewMockGrafanaClient creates a new mock Grafana client
func NewMockGrafanaClient() *MockGrafanaClient {
	return &MockGrafanaClient{
		Organizations: []*api.GrafanaOrganization{},
		CallCount:     make(map[string]int),
		ShouldError:   false,
	}
}

// GetAllOrganizations mocks the GetAllOrganizations method
func (m *MockGrafanaClient) GetAllOrganizations(ctx context.Context) ([]*api.GrafanaOrganization, error) {
	m.CallCount["GetAllOrganizations"]++
	if m.ShouldError {
		return nil, fmt.Errorf("%s", m.ErrorMessage)
	}
	return m.Organizations, nil
}

// CreateOrganization mocks the CreateOrganization method
func (m *MockGrafanaClient) CreateOrganization(ctx context.Context, payload any) (*api.GrafanaOrganizationResponse, error) {
	m.CallCount["CreateOrganization"]++
	if m.ShouldError {
		return nil, fmt.Errorf("%s", m.ErrorMessage)
	}

	// Simulate creating organization
	newId := len(m.Organizations) + 1
	newOrg := &api.GrafanaOrganization{
		Id:   newId,
		Name: fmt.Sprintf("org-%d", newId), // Simple name since payload is any
	}
	m.Organizations = append(m.Organizations, newOrg)

	return &api.GrafanaOrganizationResponse{
		OrgId:   json.Number(fmt.Sprintf("%d", newId)),
		Message: "Organization created",
	}, nil
}

// GetHealth mocks the GetHealth method
func (m *MockGrafanaClient) GetHealth(ctx context.Context) (*api.GrafanaHealth, error) {
	m.CallCount["GetHealth"]++
	if m.ShouldError {
		return nil, fmt.Errorf("%s", m.ErrorMessage)
	}
	return &api.GrafanaHealth{
		Database: "ok",
		Version:  "test-version",
	}, nil
}

// DeleteDatasourceInOrg mocks the DeleteDatasourceInOrg method
func (m *MockGrafanaClient) DeleteDatasourceInOrg(ctx context.Context, orgID int64, uid string) (*api.GrafanaDefaultResponse, error) {
	m.CallCount["DeleteDatasourceInOrg"]++
	if m.ShouldError {
		return nil, fmt.Errorf("%s", m.ErrorMessage)
	}
	return &api.GrafanaDefaultResponse{Message: "Datasource deleted"}, nil
}

// AssertCallCount asserts that a method was called the expected number of times
func (m *MockGrafanaClient) AssertCallCount(t *testing.T, method string, expected int) {
	actual := m.CallCount[method]
	if actual != expected {
		t.Errorf("Expected %s to be called %d times, but was called %d times", method, expected, actual)
	}
}

// SetError configures the mock to return errors
func (m *MockGrafanaClient) SetError(shouldError bool, message string) {
	m.ShouldError = shouldError
	m.ErrorMessage = message
}

// Reset resets the mock state
func (m *MockGrafanaClient) Reset() {
	m.Organizations = []*api.GrafanaOrganization{}
	m.CallCount = make(map[string]int)
	m.ShouldError = false
	m.ErrorMessage = ""
}
