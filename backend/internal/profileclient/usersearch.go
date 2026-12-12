package profileclient

import (
	"context"
	"crypto/tls"
	"fmt"

	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	followsspec "github.com/vetchium/src/typespec/hub/follows"
	"github.com/vetchium/src/typespec/problem"
)

// SearchOutcome is a tenant's answer to a user search: the response or a
// declared Problem.
type SearchOutcome struct {
	Result  *followsspec.PeerSearchUsersResponse
	Problem *problem.Details
}

// RelaySearchUsers asks the local mesh-api to search the Hub users of one
// tenant.
func (c *Client) RelaySearchUsers(
	ctx context.Context, request followsspec.RelaySearchUsersRequest,
) (SearchOutcome, error) {
	return c.searchUsers(ctx, c.baseURL+"/mesh/users/search", request, nil, request.Search.Limit)
}

// PeerSearchUsers asks a tenant to search the Hub users it homes.
func (c *Client) PeerSearchUsers(
	ctx context.Context, tenant directoryspec.TenantID,
	request followsspec.PeerSearchUsersRequest,
) (SearchOutcome, error) {
	if !directoryspec.IsTenantID(tenant) || c.baseTLS == nil {
		return SearchOutcome{}, fmt.Errorf("%w: invalid peer configuration", ErrInvalidResponse)
	}
	name := string(tenant) + ".mesh.vetchium.com"
	tlsConfig := c.baseTLS.Clone()
	tlsConfig.ServerName = name
	return c.searchUsers(ctx,
		"https://"+name+":8443/api/mesh/users/search", request, tlsConfig,
		request.Limit)
}

func (c *Client) searchUsers(
	ctx context.Context, endpoint string, payload any, tlsConfig *tls.Config,
	limit int32,
) (SearchOutcome, error) {
	response, err := c.post(ctx, endpoint, payload, tlsConfig)
	if err != nil {
		return SearchOutcome{}, err
	}
	if response.ok() {
		var result followsspec.PeerSearchUsersResponse
		if err := decode(response.body, &result); err != nil {
			return SearchOutcome{}, err
		}
		if !validSearch(result, limit) {
			return SearchOutcome{}, fmt.Errorf("%w: invalid user search", ErrInvalidResponse)
		}
		return SearchOutcome{Result: &result}, nil
	}
	details, err := response.problem()
	return SearchOutcome{Problem: details}, err
}

// validSearch holds when the tenant answered with no more users than asked
// for, each with a usable DID, handle, and position (a position the database
// cannot compare would fail the next page as an invalid key).
func validSearch(result followsspec.PeerSearchUsersResponse, limit int32) bool {
	if result.Users == nil || int32(len(result.Users)) > limit {
		return false
	}
	for _, user := range result.Users {
		if !hubspec.IsHubUserDID(user.HubUserDID) ||
			!hubspec.IsHubHandle(user.Handle) ||
			user.DisplayName == "" ||
			len(user.Position.Validate()) > 0 ||
			user.Position.Handle != user.Handle {
			return false
		}
	}
	return true
}
