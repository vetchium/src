package directoryclient

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/countryshards"
)

// The directory answers with a country_shard number, never a tenant. Each
// answer below adds the tenant that holds the number, from the tenant's copy
// of the table. The added field is not part of the wire answer, so a relay that
// passes one on sends what the directory sent.

type ProfileSlugRoute struct {
	directoryspec.ResolveProfileSlugResponse
	HomeTenantID directoryspec.TenantID `json:"-"`
}

type PrincipalRoute struct {
	directoryspec.ResolvePrincipalResponse
	HomeTenantID directoryspec.TenantID `json:"-"`
}

type OrgDomainRoute struct {
	directoryspec.ResolveOrgDomainResponse
	HomeTenantID directoryspec.TenantID `json:"-"`
}

type AccountEmailRoute struct {
	directoryspec.ResolveHubAccountEmailResponse
	HomeTenantID directoryspec.TenantID `json:"-"`
}

type HubPrincipal struct {
	directoryspec.PrincipalCommandResponse
	HomeTenantID directoryspec.TenantID `json:"-"`
}

type OrgPrincipal struct {
	directoryspec.OrgPrincipalCommandResponse
	HomeTenantID directoryspec.TenantID `json:"-"`
}

// AccountCache holds the numbers the directory answered for accounts of other
// tenants.
type AccountCache interface {
	Number(
		context.Context, directoryspec.PrincipalType, string,
	) (countryshards.ID, bool, error)
	Remember(
		context.Context, directoryspec.PrincipalType, string,
		countryshards.ID,
	) error
}

// UseTenantCopy keeps the country_shards table and the looked-up accounts in
// the tenant database, and returns the table so the process can start it.
// Call it before the client is used.
func (c *Client) UseTenantCopy(
	db countryshards.Database, tenantID, process string, log *slog.Logger,
) *countryshards.Table {
	c.tenantID = directoryspec.TenantID(tenantID)
	accounts := countryshards.NewAccounts(db)
	c.accounts, c.local = accounts, accounts
	c.shards = countryshards.NewTable(
		c, countryshards.NewStore(db, tenantID, process), c.tenantID,
	)
	c.log = log
	return c.shards
}

// tenantOf returns the tenant that holds a country_shard.
func (c *Client) tenantOf(
	ctx context.Context, id directoryspec.CountryShardID, version int64,
) (directoryspec.TenantID, error) {
	if !directoryspec.IsCountryShardID(id) || version < 1 {
		return "", fmt.Errorf("%w: invalid country_shard", ErrInvalidResponse)
	}
	shard, err := c.shards.Observe(ctx, id, version)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidResponse, err)
	}
	return shard.TenantID, nil
}

// CountryShardID returns the number of a data country's accounts in a tenant.
func (c *Client) CountryShardID(
	ctx context.Context, country common.CountryCode,
	tenantID directoryspec.TenantID,
) (directoryspec.CountryShardID, error) {
	if id, found := c.shards.Find(country, tenantID); found {
		return id, nil
	}
	if err := c.shards.Refresh(ctx); err != nil {
		return 0, err
	}
	if id, found := c.shards.Find(country, tenantID); found {
		return id, nil
	}
	return 0, fmt.Errorf(
		"the directory has no country_shard for %s in %s", country, tenantID,
	)
}

// CountryShard returns the data country and tenant of a number.
func (c *Client) CountryShard(
	ctx context.Context, id directoryspec.CountryShardID,
) (directoryspec.CountryShard, error) {
	if shard, found := c.shards.Info(id); found {
		return shard, nil
	}
	if err := c.shards.Refresh(ctx); err != nil {
		return directoryspec.CountryShard{}, err
	}
	if shard, found := c.shards.Info(id); found {
		return shard, nil
	}
	return directoryspec.CountryShard{}, fmt.Errorf(
		"the directory has no country_shard %d", id,
	)
}

// cachedPrincipal answers resolve-principal from the stored copy. Any failure
// to read it falls back to the directory.
func (c *Client) cachedPrincipal(
	ctx context.Context, request directoryspec.ResolvePrincipalRequest,
) (PrincipalRoute, bool) {
	if c.accounts == nil {
		return PrincipalRoute{}, false
	}
	id, known, err := c.accounts.Number(
		ctx, request.PrincipalType, string(request.PrincipalDID),
	)
	if err != nil {
		c.log.Warn("read stored account country_shard", "error", err)
		return PrincipalRoute{}, false
	}
	shard, inTable := c.shards.Info(id)
	if !known || !inTable {
		return PrincipalRoute{}, false
	}
	return PrincipalRoute{
		ResolvePrincipalResponse: directoryspec.ResolvePrincipalResponse{
			PrincipalType:       request.PrincipalType,
			PrincipalDID:        request.PrincipalDID,
			CountryShardID:      id,
			CountryShardVersion: shard.Version,
		},
		HomeTenantID: shard.TenantID,
	}, true
}

// remember stores the number of an account of another tenant. The answer is
// good without it, so a failure is only logged.
func (c *Client) remember(
	ctx context.Context, principalType directoryspec.PrincipalType,
	did string, id directoryspec.CountryShardID,
	home directoryspec.TenantID,
) {
	if c.accounts == nil || home == c.tenantID {
		return
	}
	if err := c.accounts.Remember(ctx, principalType, did, id); err != nil {
		c.log.Warn("store account country_shard", "error", err)
	}
}
