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
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/format"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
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

	Describe("SetTenantNamespace", func() {
		It("should create TenantNamespaces map if nil", func() {
			vars.TenantNamespaces = nil
			vars.SetTenantNamespace("tenant1", "ns-1")

			Expect(vars.TenantNamespaces).NotTo(BeNil())
			Expect(vars.TenantNamespaces).To(HaveKeyWithValue("tenant1", "ns-1"))
		})

		It("should skip empty tenant name", func() {
			vars.TenantNamespaces = nil
			vars.SetTenantNamespace("", "ns-1")

			Expect(vars.TenantNamespaces).To(BeNil())
		})

		It("should skip empty namespace", func() {
			vars.TenantNamespaces = nil
			vars.SetTenantNamespace("tenant1", "")

			Expect(vars.TenantNamespaces).To(BeNil())
		})

		It("should overwrite existing entry", func() {
			vars.TenantNamespaces = map[string]string{"tenant1": "old-ns"}
			vars.SetTenantNamespace("tenant1", "new-ns")

			Expect(vars.TenantNamespaces).To(HaveKeyWithValue("tenant1", "new-ns"))
			Expect(vars.TenantNamespaces).To(HaveLen(1))
		})
	})

	Describe("RecordTenantError", func() {
		It("should create TenantErrors map if nil", func() {
			vars.TenantErrors = nil
			vars.RecordTenantError("tenant1", errors.New("some error"))

			Expect(vars.TenantErrors).NotTo(BeNil())
			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant1", "some error"))
		})

		It("should skip nil error", func() {
			vars.TenantErrors = nil
			vars.RecordTenantError("tenant1", nil)

			Expect(vars.TenantErrors).To(BeNil())
		})

		It("should record error message correctly", func() {
			vars.TenantErrors = map[string]string{}
			testErr := errors.New("datasource sync failed")
			vars.RecordTenantError("tenant-x", testErr)

			Expect(vars.TenantErrors).To(HaveKeyWithValue("tenant-x", "datasource sync failed"))
		})
	})

	Describe("MarkTenantSynced", func() {
		It("should create TenantLastSync map if nil", func() {
			vars.TenantLastSync = nil
			syncTime := time.Date(2026, 3, 26, 12, 0, 0, 0, time.UTC)
			vars.MarkTenantSynced("tenant1", syncTime)

			Expect(vars.TenantLastSync).NotTo(BeNil())
			Expect(vars.TenantLastSync).To(HaveKeyWithValue("tenant1", "2026-03-26T12:00:00Z"))
		})

		It("should skip empty tenant name", func() {
			vars.TenantLastSync = nil
			vars.MarkTenantSynced("", time.Now())

			Expect(vars.TenantLastSync).To(BeNil())
		})

		It("should record correct time in RFC3339 UTC", func() {
			vars.TenantLastSync = map[string]string{}
			// Use a non-UTC timezone to verify conversion to UTC
			loc := time.FixedZone("EST", -5*60*60)
			syncTime := time.Date(2026, 3, 26, 7, 30, 0, 0, loc) // 07:30 EST = 12:30 UTC
			vars.MarkTenantSynced("tenant-y", syncTime)

			Expect(vars.TenantLastSync).To(HaveKeyWithValue("tenant-y", "2026-03-26T12:30:00Z"))
		})
	})

	Describe("GetResyncInterval", func() {
		It("should return default when ResyncInterval is nil", func() {
			spec := &GrafanaSpec{}
			Expect(spec.GetResyncInterval()).To(Equal(DefaultResyncInterval))
		})

		It("should return the configured value when above minimum", func() {
			d := metav1.Duration{Duration: 60 * time.Second}
			spec := &GrafanaSpec{ResyncInterval: &d}
			Expect(spec.GetResyncInterval()).To(Equal(60 * time.Second))
		})

		It("should clamp to minimum when configured value is below minimum", func() {
			d := metav1.Duration{Duration: 2 * time.Second}
			spec := &GrafanaSpec{ResyncInterval: &d}
			Expect(spec.GetResyncInterval()).To(Equal(MinResyncInterval))
		})

		It("should clamp zero to minimum", func() {
			d := metav1.Duration{Duration: 0}
			spec := &GrafanaSpec{ResyncInterval: &d}
			Expect(spec.GetResyncInterval()).To(Equal(MinResyncInterval))
		})

		It("should return exact minimum when configured at minimum", func() {
			d := metav1.Duration{Duration: MinResyncInterval}
			spec := &GrafanaSpec{ResyncInterval: &d}
			Expect(spec.GetResyncInterval()).To(Equal(MinResyncInterval))
		})

		It("should return AggregatedViewsResyncInterval when AggregatedViews is enabled and no explicit value", func() {
			spec := &GrafanaSpec{
				AggregatedViews: &AggregatedViewsSpec{Enabled: true},
			}
			Expect(spec.GetResyncInterval()).To(Equal(AggregatedViewsResyncInterval))
		})

		It("should fall back to default when AggregatedViews is configured but disabled", func() {
			spec := &GrafanaSpec{
				AggregatedViews: &AggregatedViewsSpec{Enabled: false},
			}
			Expect(spec.GetResyncInterval()).To(Equal(DefaultResyncInterval))
		})

		It("should honor an explicit ResyncInterval even when AggregatedViews is enabled", func() {
			d := metav1.Duration{Duration: 60 * time.Second}
			spec := &GrafanaSpec{
				ResyncInterval:  &d,
				AggregatedViews: &AggregatedViewsSpec{Enabled: true},
			}
			Expect(spec.GetResyncInterval()).To(Equal(60 * time.Second))
		})
	})

	Describe("DelOrg additional tests", func() {
		It("should remove matching org from Organisations", func() {
			vars.Organisations = []*TenantOrg{
				NewTenantOrg("alpha", 10),
				NewTenantOrg("beta", 20),
			}
			vars.DelOrg(NewTenantOrg("alpha", 10))

			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("beta"))
		})

		It("should be no-op for non-existent org", func() {
			vars.Organisations = []*TenantOrg{
				NewTenantOrg("alpha", 10),
			}
			vars.DelOrg(NewTenantOrg("ghost", 999))

			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("alpha"))
		})
	})

	Describe("UpdateOrg additional tests", func() {
		It("should replace matching entry", func() {
			vars.Organisations = []*TenantOrg{
				NewTenantOrg("alpha", 10),
				NewTenantOrg("beta", 20),
			}
			updated := NewTenantOrgStatus("beta", 20, TenantOrgStatusActive)
			vars.UpdateOrg(updated)

			Expect(vars.Organisations).To(HaveLen(2))
			var found *TenantOrg
			for _, o := range vars.Organisations {
				if o.Name == "beta" {
					found = o
					break
				}
			}
			Expect(found).NotTo(BeNil())
			Expect(found.Status).To(Equal(TenantOrgStatusActive))
		})

		It("should append nothing if not found", func() {
			vars.Organisations = []*TenantOrg{
				NewTenantOrg("alpha", 10),
			}
			notFound := NewTenantOrg("missing", 999)
			vars.UpdateOrg(notFound)

			Expect(vars.Organisations).To(HaveLen(1))
			Expect(vars.Organisations[0].Name).To(Equal("alpha"))
		})
	})
})

var _ = Describe("SetTenantReaderToken", func() {
	It("records a token for a tenant", func() {
		vars := &OperatorReconcileVars{}
		vars.SetTenantReaderToken("tenant-a", "tok-a")
		Expect(vars.TenantReaderTokens).To(Equal(TenantReaderTokens{"tenant-a": "tok-a"}))
	})

	DescribeTable("records nothing for an empty tenant or token, so a missing entry means not ready",
		func(tenant, token string) {
			vars := &OperatorReconcileVars{}
			vars.SetTenantReaderToken(tenant, token)
			Expect(vars.TenantReaderTokens).To(BeEmpty())
		},
		Entry("empty token", "tenant-a", ""),
		Entry("empty tenant", "", "tok-a"),
	)
})

var _ = Describe("TenantReaders spec helpers", func() {
	It("is off by default", func() {
		Expect((&GrafanaSpec{}).TenantReadersEnabled()).To(BeFalse())
		Expect((&GrafanaSpec{TenantReaders: &TenantReadersSpec{}}).TenantReadersEnabled()).To(BeFalse())
		Expect((&GrafanaSpec{TenantReaders: &TenantReadersSpec{Enabled: true}}).TenantReadersEnabled()).To(BeTrue())
	})
})

var _ = Describe("TenantReaderTokens never print the tokens", func() {
	vars := &OperatorReconcileVars{}
	vars.SetTenantReaderToken("tenant-a", "secret-token-value")

	It("are left out of JSON, which the V(1) vars log line uses", func() {
		raw, err := json.Marshal(vars)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(raw)).NotTo(ContainSubstring("secret-token-value"))
	})

	DescribeTable("are redacted by fmt",
		func(format string) {
			Expect(fmt.Sprintf(format, vars)).NotTo(ContainSubstring("secret-token-value"))
			Expect(fmt.Sprintf(format, *vars)).NotTo(ContainSubstring("secret-token-value"))
		},
		Entry("%v", "%v"),
		Entry("%+v", "%+v"),
		Entry("%#v", "%#v"),
		Entry("%s", "%s"),
	)

	It("are redacted when the map itself is printed, marshalled or shown by Gomega", func() {
		raw, err := json.Marshal(vars.TenantReaderTokens)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(raw)).NotTo(ContainSubstring("secret-token-value"))
		Expect(format.Object(vars.TenantReaderTokens, 0)).NotTo(ContainSubstring("secret-token-value"))
		Expect(format.Object(vars, 0)).NotTo(ContainSubstring("secret-token-value"))
	})

	It("still return the token to the code that needs it", func() {
		Expect(vars.TenantReaderTokens["tenant-a"]).To(Equal("secret-token-value"))
	})
})
