package v1alpha1

import (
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
