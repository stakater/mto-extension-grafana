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
	"fmt"
)

// TenantReadersSpec makes each tenant's data sources use that tenant's own
// reader token.
//
// The tenant-readers chart (charts/mto-extension-grafana-tenant-readers)
// creates a reader ServiceAccount, a ClusterRole and a ClusterRoleBinding for
// each tenant through template-operator-v2. When enabled, the operator creates
// a token Secret for each reader ServiceAccount and writes "Bearer <token>"
// into the Authorization header of that tenant's data sources and
// aggregated-view mirrors. A tenant org Admin who edits a data source to read
// another tenant through a gateway then gets 403.
//
// Install the chart, and run the gateways with AUTHZ_MODE=rbac, before you
// enable this. See "Tenant reader tokens" in docs/user-guide.md for the
// rollout order.
type TenantReadersSpec struct {
	// Enabled turns on per-tenant reader tokens.
	// +optional
	Enabled bool `json:"enabled,omitempty"`
}

// TenantReaderTokens maps a tenant name to its reader token. fmt (%v, %+v,
// %#v, %s), encoding/json and Gomega print the map redacted. Code that reads a
// token by its key still gets the token.
type TenantReaderTokens map[string]string

// String redacts the tokens.
func (t TenantReaderTokens) String() string {
	return fmt.Sprintf("TenantReaderTokens{%d redacted}", len(t))
}

// GoString redacts the tokens for %#v.
func (t TenantReaderTokens) GoString() string { return t.String() }

// GomegaString redacts the tokens in Gomega failure messages.
func (t TenantReaderTokens) GomegaString() string { return t.String() }

// MarshalJSON redacts the tokens, also when the map is marshalled alone.
func (t TenantReaderTokens) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.String())
}

// TenantReadersEnabled reports whether per-tenant reader tokens are on.
func (s *GrafanaSpec) TenantReadersEnabled() bool {
	return s.TenantReaders != nil && s.TenantReaders.Enabled
}
