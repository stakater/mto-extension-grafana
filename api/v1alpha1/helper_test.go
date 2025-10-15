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

package v1alpha1

import (
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func TestHelpers(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "API v1alpha1 Helper Suite")
}

var _ = Describe("TenantOrg Helper Functions", func() {
	var vars *OperatorReconcileVars

	BeforeEach(func() {
		vars = &OperatorReconcileVars{
			Organisations: []*TenantOrg{},
		}
	})

	Describe("NewTenantOrg", func() {
		It("should create a new TenantOrg with correct values", func() {
			tenantOrg := NewTenantOrg("test-tenant", 123)

			Expect(tenantOrg.Name).To(Equal("test-tenant"))
			Expect(tenantOrg.OrgID).To(Equal(123))
			Expect(tenantOrg.Status).To(Equal(TenantOrgStatusCreate))
		})
	})

	Describe("NewTenantOrgStatus", func() {
		It("should create a TenantOrg with specific status", func() {
			tenantOrg := NewTenantOrgStatus("test-tenant", 123, TenantOrgStatusActive)

			Expect(tenantOrg.Name).To(Equal("test-tenant"))
			Expect(tenantOrg.OrgID).To(Equal(123))
			Expect(tenantOrg.Status).To(Equal(TenantOrgStatusActive))
		})
	})

	Describe("AddOrg", func() {
		It("should add a new organization to vars", func() {
			tenantOrg := NewTenantOrg("tenant1", 100)

			vars.AddOrg(tenantOrg)

			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("tenant1"))
			Expect(vars.Organisations[0].OrgID).To(Equal(100))
		})

		It("should add multiple organizations", func() {
			tenantOrg1 := NewTenantOrg("tenant1", 100)
			tenantOrg2 := NewTenantOrg("tenant2", 200)

			vars.AddOrg(tenantOrg1)
			vars.AddOrg(tenantOrg2)

			Expect(vars.Organisations).To(HaveLen(2))
			Expect(vars.Organisations[0].Name).To(Equal("tenant1"))
			Expect(vars.Organisations[1].Name).To(Equal("tenant2"))
		})
	})

	Describe("DelOrg", func() {
		BeforeEach(func() {
			// Set up test data
			vars.Organisations = []*TenantOrg{
				NewTenantOrg("tenant1", 100),
				NewTenantOrg("tenant2", 200),
				NewTenantOrg("tenant3", 300),
			}
		})

		It("should delete organization by tenant object", func() {
			orgToDelete := NewTenantOrg("tenant2", 200)
			vars.DelOrg(orgToDelete)

			Expect(vars.Organisations).To(HaveLen(2))

			tenantNames := make([]string, len(vars.Organisations))
			for i, org := range vars.Organisations {
				tenantNames[i] = org.Name
			}
			Expect(tenantNames).To(ContainElements("tenant1", "tenant3"))
			Expect(tenantNames).NotTo(ContainElement("tenant2"))
		})

		It("should do nothing when deleting non-existent tenant", func() {
			originalLen := len(vars.Organisations)
			nonExistentOrg := NewTenantOrg("non-existent", 999)
			vars.DelOrg(nonExistentOrg)

			Expect(vars.Organisations).To(HaveLen(originalLen))
		})
	})

	Describe("UpdateOrg", func() {
		BeforeEach(func() {
			// Set up test data
			vars.Organisations = []*TenantOrg{
				NewTenantOrg("tenant1", 100),
				NewTenantOrg("tenant2", 200),
			}
		})

		It("should update existing organization", func() {
			updatedOrg := NewTenantOrgStatus("tenant1", 100, TenantOrgStatusActive)

			vars.UpdateOrg(updatedOrg)

			Expect(vars.Organisations).To(HaveLen(2))

			// Find the updated org
			var foundOrg *TenantOrg
			for _, org := range vars.Organisations {
				if org.Name == "tenant1" {
					foundOrg = org
					break
				}
			}

			Expect(foundOrg).NotTo(BeNil())
			Expect(foundOrg.OrgID).To(Equal(100))
			Expect(foundOrg.Status).To(Equal(TenantOrgStatusActive))
		})

		It("should do nothing when updating non-existent organization", func() {
			originalLen := len(vars.Organisations)
			nonExistentOrg := NewTenantOrg("non-existent", 999)

			vars.UpdateOrg(nonExistentOrg)

			Expect(vars.Organisations).To(HaveLen(originalLen))
		})
	})

	Describe("findOrg", func() {
		BeforeEach(func() {
			// Set up test data
			vars.Organisations = []*TenantOrg{
				NewTenantOrg("tenant1", 100),
				NewTenantOrg("tenant2", 200),
				NewTenantOrg("tenant3", 300),
			}
		})

		It("should find existing organization and return correct index", func() {
			orgToFind := NewTenantOrg("tenant2", 200)
			index := vars.findOrg(orgToFind)

			Expect(index).To(Equal(1))
		})

		It("should return -1 for non-existent organization", func() {
			nonExistentOrg := NewTenantOrg("non-existent", 999)
			index := vars.findOrg(nonExistentOrg)

			Expect(index).To(Equal(-1))
		})

		It("should find first organization", func() {
			orgToFind := NewTenantOrg("tenant1", 100)
			index := vars.findOrg(orgToFind)

			Expect(index).To(Equal(0))
		})

		It("should find last organization", func() {
			orgToFind := NewTenantOrg("tenant3", 300)
			index := vars.findOrg(orgToFind)

			Expect(index).To(Equal(2))
		})
	})
})
