package directoryclient

import (
	"context"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"
)

// LocalAccounts answers a lookup from the tenant's own accounts.
type LocalAccounts interface {
	ProfileSlug(
		context.Context, string,
	) (directoryspec.ResolveProfileSlugResponse, bool, error)
	OrgDomain(
		context.Context, string,
	) (directoryspec.ResolveOrgDomainResponse, bool, error)
}

// ResolveProfileSlug asks the directory. When it does not answer, a local
// account still resolves, so work inside one tenant continues without it.
func (c *Client) ResolveProfileSlug(
	ctx context.Context, request directoryspec.ResolveProfileSlugRequest,
) (ProfileSlugRoute, *problem.Details, error) {
	route, details, err := c.askProfileSlug(ctx, request)
	if answered(details, err) || c.local == nil {
		return route, details, err
	}
	found, ok, localErr := c.local.ProfileSlug(ctx, request.Slug)
	if localErr != nil {
		c.log.Warn("local profile slug not read", "error", localErr)
		return route, details, err
	}
	shard, known := c.shards.Info(found.CountryShardID)
	if !ok || !known || shard.TenantID != c.tenantID {
		return route, details, err
	}
	found.CountryShardVersion = shard.Version
	return ProfileSlugRoute{
		ResolveProfileSlugResponse: found, HomeTenantID: shard.TenantID,
	}, nil, nil
}

// ResolveOrgDomain is ResolveProfileSlug for an Org's domain.
func (c *Client) ResolveOrgDomain(
	ctx context.Context, request directoryspec.ResolveOrgDomainRequest,
) (OrgDomainRoute, *problem.Details, error) {
	route, details, err := c.resolveOrgDomain(ctx, "resolve-org-domain", request)
	if answered(details, err) || c.local == nil {
		return route, details, err
	}
	found, ok, localErr := c.local.OrgDomain(ctx, string(request.Domain))
	if localErr != nil {
		c.log.Warn("local Org domain not read", "error", localErr)
		return route, details, err
	}
	shard, known := c.shards.Info(found.CountryShardID)
	if !ok || !known || shard.TenantID != c.tenantID {
		return route, details, err
	}
	found.CountryShardVersion = shard.Version
	return OrgDomainRoute{
		ResolveOrgDomainResponse: found, HomeTenantID: shard.TenantID,
	}, nil, nil
}

// answered reports whether the directory gave a definite answer.
func answered(details *problem.Details, err error) bool {
	return err == nil && (details == nil || details.Status < 500)
}
