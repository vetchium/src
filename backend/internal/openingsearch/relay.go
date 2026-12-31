package openingsearch

import (
	"context"

	"github.com/vetchium/src/typespec/directory"
	openingsspec "github.com/vetchium/src/typespec/hub/openings"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/publicopeningclient"
)

// ProblemError is a relay answer that is a problem instead of a page.
type ProblemError struct{ Problem problem.Details }

func (e ProblemError) Error() string {
	return "Opening search relay problem: " + e.Problem.Type
}

// Relay reaches the other tenants through the local mesh relay.
type Relay struct{ Client *publicopeningclient.Client }

func (r Relay) Page(
	ctx context.Context, tenant directory.TenantID,
	query openingsspec.OpeningSearchQuery,
) (openingsspec.TenantSearchOpeningsResponse, error) {
	outcome, err := r.Client.RelaySearch(ctx, tenant, query)
	if err != nil {
		return openingsspec.TenantSearchOpeningsResponse{}, err
	}
	if outcome.Problem != nil {
		return openingsspec.TenantSearchOpeningsResponse{}, ProblemError{*outcome.Problem}
	}
	return *outcome.Result, nil
}

func (r Relay) Suggestions(
	ctx context.Context, tenant directory.TenantID,
	query openingsspec.SuggestOpeningOrgsQuery,
) (openingsspec.TenantSuggestOpeningOrgsResponse, error) {
	outcome, err := r.Client.RelaySuggestOrgs(ctx, tenant, query)
	if err != nil {
		return openingsspec.TenantSuggestOpeningOrgsResponse{}, err
	}
	if outcome.Problem != nil {
		return openingsspec.TenantSuggestOpeningOrgsResponse{}, ProblemError{*outcome.Problem}
	}
	return *outcome.Result, nil
}
