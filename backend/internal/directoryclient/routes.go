package directoryclient

import (
	"context"
	"fmt"
	"sync"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
)

// The directory answers with a country_shard number, never a tenant. Each
// answer below adds the tenant that holds the number, from this process's copy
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

type shardCache struct {
	mu   sync.Mutex
	byID map[directoryspec.CountryShardID]directoryspec.CountryShard
}

// tenantOf returns the tenant that holds a country_shard. It loads the table on
// first use, and again for an unknown number or a version newer than its copy.
func (c *Client) tenantOf(
	ctx context.Context, id directoryspec.CountryShardID, version int64,
) (directoryspec.TenantID, error) {
	if !directoryspec.IsCountryShardID(id) || version < 1 {
		return "", fmt.Errorf("%w: invalid country_shard", ErrInvalidResponse)
	}
	c.shards.mu.Lock()
	defer c.shards.mu.Unlock()
	shard, known := c.shards.byID[id]
	if !known || shard.Version < version {
		if err := c.loadShards(ctx); err != nil {
			return "", err
		}
		shard, known = c.shards.byID[id]
	}
	if !known || shard.Version < version {
		return "", fmt.Errorf(
			"%w: country_shard %d version %d is not in the table",
			ErrInvalidResponse, id, version,
		)
	}
	return shard.TenantID, nil
}

// CountryShardID returns the number of a data country's accounts in a tenant.
func (c *Client) CountryShardID(
	ctx context.Context, country common.CountryCode,
	tenantID directoryspec.TenantID,
) (directoryspec.CountryShardID, error) {
	c.shards.mu.Lock()
	defer c.shards.mu.Unlock()
	find := func() (directoryspec.CountryShardID, bool) {
		for id, shard := range c.shards.byID {
			if shard.DataCountry == country && shard.TenantID == tenantID {
				return id, true
			}
		}
		return 0, false
	}
	if id, found := find(); found {
		return id, nil
	}
	if err := c.loadShards(ctx); err != nil {
		return 0, err
	}
	if id, found := find(); found {
		return id, nil
	}
	return 0, fmt.Errorf(
		"the directory has no country_shard for %s in %s", country, tenantID,
	)
}

// loadShards replaces the copy. The caller holds the lock, so concurrent
// misses make one request.
func (c *Client) loadShards(ctx context.Context) error {
	response, details, err := c.ListCountryShards(
		ctx, directoryspec.ListCountryShardsRequest{},
	)
	if err != nil {
		return fmt.Errorf("load country_shards: %w", err)
	}
	if details != nil {
		return fmt.Errorf("load country_shards: %s", details.Type)
	}
	byID := make(
		map[directoryspec.CountryShardID]directoryspec.CountryShard,
		len(response.CountryShards),
	)
	for _, shard := range response.CountryShards {
		byID[shard.CountryShardID] = shard
	}
	c.shards.byID = byID
	return nil
}
