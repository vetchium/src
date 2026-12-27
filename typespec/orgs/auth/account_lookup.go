package auth

import (
	"github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/orgs"
)

type FindOrgRequest struct {
	Domain orgs.OrgDomain `json:"domain"`
}

func (r *FindOrgRequest) Normalize() {
	r.Domain = orgs.NormalizeOrgDomain(r.Domain)
}

func (r FindOrgRequest) Validate() []string {
	if !orgs.IsOrgDomain(r.Domain) {
		return []string{"domain"}
	}
	return []string{}
}

type FindOrgResponse struct {
	TenantID directory.TenantID `json:"tenant_id"`
}
