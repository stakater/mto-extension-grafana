package utils

import (
	"fmt"
)

type RoleMappingTemplate struct {
	Tenant string
	Role   string
}

func NewRoleMappingTemplate(tenant string, role string) *RoleMappingTemplate {
	return &RoleMappingTemplate{
		Tenant: tenant,
		Role:   role,
	}
}

func (r *RoleMappingTemplate) String() string {
	return fmt.Sprintf("%s_%s", r.Tenant, r.Role)
}
