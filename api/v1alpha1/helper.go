package v1alpha1

import (
	"time"

	"slices"
)

func NewTenantOrg(name string, orgId int) *TenantOrg {
	return &TenantOrg{Name: name, OrgID: orgId, OrgID64: int64(orgId), Status: TenantOrgStatusCreate}
}
func NewTenantOrgStatus(name string, orgId int, status TenantOrgStatus) *TenantOrg {
	return &TenantOrg{Name: name, OrgID: orgId, OrgID64: int64(orgId), Status: status}
}

// ---- Methods on OperatorReconcileVars ----

func (o *OperatorReconcileVars) AddOrg(org *TenantOrg) *OperatorReconcileVars {
	o.Organisations = append(o.Organisations, org)
	return o
}

func (o *OperatorReconcileVars) DelOrg(org *TenantOrg) *OperatorReconcileVars {
	idx := o.findOrg(org)
	if idx < 0 {
		return o
	}
	o.Organisations = slices.Delete(o.Organisations, idx, idx+1)
	return o
}

func (o *OperatorReconcileVars) UpdateOrg(org *TenantOrg) *OperatorReconcileVars {
	idx := o.findOrg(org)
	if idx < 0 {
		return o
	}
	o.Organisations[idx] = org
	return o
}

func (o *OperatorReconcileVars) findOrg(org *TenantOrg) int {
	return slices.IndexFunc(o.Organisations, func(e *TenantOrg) bool {
		if v := (e.Name != "" && org.Name != "" && org.Name == e.Name); v {
			return v
		}
		if v := e.OrgID == org.OrgID; v {
			return v
		}
		if v := e.OrgID64 == org.OrgID64; v {
			return v
		}
		return false
	})
}

func (o *OperatorReconcileVars) SetTenantNamespace(tenantName, namespace string) {
	if tenantName == "" || namespace == "" {
		return
	}
	if o.TenantNamespaces == nil {
		o.TenantNamespaces = map[string]string{}
	}
	o.TenantNamespaces[tenantName] = namespace
}

func (o *OperatorReconcileVars) RecordTenantError(tenantName string, err error) {
	if tenantName == "" || err == nil {
		return
	}
	if o.TenantErrors == nil {
		o.TenantErrors = map[string]string{}
	}
	o.TenantErrors[tenantName] = err.Error()
}

func (o *OperatorReconcileVars) MarkTenantSynced(tenantName string, at time.Time) {
	if tenantName == "" {
		return
	}
	if o.TenantLastSync == nil {
		o.TenantLastSync = map[string]string{}
	}
	o.TenantLastSync[tenantName] = at.UTC().Format(time.RFC3339)
}

// SetTenantReaderToken records the reader token for a tenant. An empty token
// is not recorded, so a missing entry always means "not ready".
func (o *OperatorReconcileVars) SetTenantReaderToken(tenantName, token string) {
	if tenantName == "" || token == "" {
		return
	}
	if o.TenantReaderTokens == nil {
		o.TenantReaderTokens = TenantReaderTokens{}
	}
	o.TenantReaderTokens[tenantName] = token
}
