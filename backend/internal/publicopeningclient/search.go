package publicopeningclient

import (
	"cmp"
	"context"
	"crypto/tls"
	"time"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/problem"
)

type SearchOutcome struct {
	Result  *openingsspec.TenantSearchOpeningsResponse
	Problem *problem.Details
}

type SuggestOrgsOutcome struct {
	Result  *openingsspec.TenantSuggestOpeningOrgsResponse
	Problem *problem.Details
}

// RelaySearch asks the local relay to search tenant. The request carries
// only the query, never the viewer (OPN-SRCH-002).
func (c *Client) RelaySearch(
	ctx context.Context, tenant directoryspec.TenantID,
	query openingsspec.OpeningSearchQuery,
) (SearchOutcome, error) {
	return c.search(ctx, c.baseURL+"/mesh/opening-search/search", nil,
		openingsspec.RelaySearchOpeningsRequest{TenantID: tenant, Query: query},
		query)
}

func (c *Client) RelaySuggestOrgs(
	ctx context.Context, tenant directoryspec.TenantID,
	query openingsspec.SuggestOpeningOrgsQuery,
) (SuggestOrgsOutcome, error) {
	return c.suggestOrgs(ctx, c.baseURL+"/mesh/opening-search/suggest-orgs", nil,
		openingsspec.RelaySuggestOpeningOrgsRequest{TenantID: tenant, Query: query})
}

func (c *Client) PeerSearch(
	ctx context.Context, tenant directoryspec.TenantID,
	query openingsspec.PeerSearchOpeningsRequest,
) (SearchOutcome, error) {
	endpoint, tlsConfig, err := c.peerEndpoint(tenant, "opening-search/search")
	if err != nil {
		return SearchOutcome{}, err
	}
	return c.search(ctx, endpoint, tlsConfig, query, query)
}

func (c *Client) PeerSuggestOrgs(
	ctx context.Context, tenant directoryspec.TenantID,
	query openingsspec.PeerSuggestOpeningOrgsRequest,
) (SuggestOrgsOutcome, error) {
	endpoint, tlsConfig, err := c.peerEndpoint(tenant, "opening-search/suggest-orgs")
	if err != nil {
		return SuggestOrgsOutcome{}, err
	}
	return c.suggestOrgs(ctx, endpoint, tlsConfig, query)
}

func (c *Client) search(
	ctx context.Context, endpoint string, tlsConfig *tls.Config, payload any,
	query openingsspec.OpeningSearchQuery,
) (SearchOutcome, error) {
	var result openingsspec.TenantSearchOpeningsResponse
	details, err := c.read(ctx, endpoint, payload, tlsConfig, &result)
	if err != nil || details != nil {
		return SearchOutcome{Problem: details}, err
	}
	if err := validateSearch(result, query); err != nil {
		return SearchOutcome{}, err
	}
	return SearchOutcome{Result: &result}, nil
}

func (c *Client) suggestOrgs(
	ctx context.Context, endpoint string, tlsConfig *tls.Config, payload any,
) (SuggestOrgsOutcome, error) {
	var result openingsspec.TenantSuggestOpeningOrgsResponse
	details, err := c.read(ctx, endpoint, payload, tlsConfig, &result)
	if err != nil || details != nil {
		return SuggestOrgsOutcome{Problem: details}, err
	}
	if err := validateSuggestions(result); err != nil {
		return SuggestOrgsOutcome{}, err
	}
	return SuggestOrgsOutcome{Result: &result}, nil
}

func validPublicOrg(org openingsspec.PublicOrg) bool {
	return orgs.IsOrgDomain(org.Domain) && common.IsDisplayName(org.DisplayName) &&
		common.IsCountryCode(org.Country) && (org.LogoURL == nil || *org.LogoURL != "")
}

// maxClockSkew is how far another tenant's clock may run ahead of this one.
const maxClockSkew = 5 * time.Minute

// validateSearch holds the answer to what the merge relies on: results in the
// order of the query, after the asked position, more results only after a full
// page, and no publication in the future, which would sort first and could
// replace another tenant's copy of an Opening.
func validateSearch(
	result openingsspec.TenantSearchOpeningsResponse, query openingsspec.OpeningSearchQuery,
) error {
	limit := int(query.EffectiveLimit())
	if result.Results == nil || len(result.Results) > limit ||
		(result.HasMore && len(result.Results) != limit) {
		return ErrInvalidResponse
	}
	last := query.After
	latest := time.Now().Add(maxClockSkew)
	for _, item := range result.Results {
		opening := item.Opening
		position := item.Position()
		if !validPublicOrg(item.Org) ||
			(query.OrgDomain != nil && item.Org.Domain != *query.OrgDomain) ||
			!position.Valid() || opening.Title == "" ||
			position.FirstPublishedAt.After(latest) ||
			!common.IsCountryCode(opening.EmployingCountry) ||
			opening.WorkArrangement == "" || opening.EmploymentType == "" ||
			opening.Tags == nil || (last != nil && last.Compare(position) >= 0) {
			return ErrInvalidResponse
		}
		if opening.Salary != nil && !common.IsCurrencyCode(opening.Salary.Currency) {
			return ErrInvalidResponse
		}
		last = &position
	}
	return nil
}

func validateSuggestions(result openingsspec.TenantSuggestOpeningOrgsResponse) error {
	if result.Orgs == nil || len(result.Orgs) > openingsspec.MaxOpeningOrgSuggestions {
		return ErrInvalidResponse
	}
	for i, item := range result.Orgs {
		if !validPublicOrg(item.Org) || item.SortName == "" {
			return ErrInvalidResponse
		}
		if i > 0 && cmp.Or(cmp.Compare(result.Orgs[i-1].SortName, item.SortName),
			cmp.Compare(result.Orgs[i-1].Org.Domain, item.Org.Domain)) >= 0 {
			return ErrInvalidResponse
		}
	}
	return nil
}
