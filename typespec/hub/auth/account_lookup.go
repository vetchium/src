package auth

import (
	"github.com/vetchium/src/typespec/common"
	"github.com/vetchium/src/typespec/directory"
)

type FindHubAccountRequest struct {
	EmailAddress common.EmailAddress `json:"email_address"`
}

func (r *FindHubAccountRequest) Normalize() {
	r.EmailAddress = common.NormalizeEmailAddress(r.EmailAddress)
}

func (r FindHubAccountRequest) Validate() []string {
	if !common.IsEmailAddress(r.EmailAddress) {
		return []string{"email_address"}
	}
	return []string{}
}

type FindHubAccountResponse struct {
	TenantID directory.TenantID `json:"tenant_id"`
}
