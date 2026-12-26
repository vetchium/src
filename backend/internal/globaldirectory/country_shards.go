package globaldirectory

import (
	"cmp"
	"context"
	"slices"

	"backend/internal/countrytable"
	"backend/internal/globaldb/sqlc"
	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
)

// CountryShardPair is what a country_shard number stands for.
type CountryShardPair struct {
	Country  common.CountryCode
	TenantID string
}

// CountryShardDiff is how the directory differs from the country table.
type CountryShardDiff struct {
	// Missing pairs are in the table and not in the directory; Extra the reverse.
	Missing []CountryShardPair
	Extra   []CountryShardPair
}

func tablePairs(table *countrytable.Table) []CountryShardPair {
	pairs := []CountryShardPair{}
	for _, country := range table.Countries {
		for _, tenantID := range country.Tenants {
			pairs = append(pairs, CountryShardPair{country.Country, tenantID})
		}
	}
	return pairs
}

// ApplyCountryShards adds a row, in table order, for each pair of the table
// that has none, and returns how many it added. It never changes a row.
func (s *Service) ApplyCountryShards(
	ctx context.Context, table *countrytable.Table,
) (int64, error) {
	var params sqlc.AddCountryShardsParams
	for _, pair := range tablePairs(table) {
		params.DataCountries = append(params.DataCountries, string(pair.Country))
		params.TenantIds = append(params.TenantIds, pair.TenantID)
	}
	return s.queries.AddCountryShards(ctx, params)
}

func (s *Service) CheckCountryShards(
	ctx context.Context, table *countrytable.Table,
) (CountryShardDiff, error) {
	rows, err := s.queries.ListCountryShards(ctx)
	if err != nil {
		return CountryShardDiff{}, err
	}
	present := map[CountryShardPair]bool{}
	for _, row := range rows {
		present[CountryShardPair{
			common.CountryCode(row.DataCountry), row.TenantID,
		}] = true
	}
	var diff CountryShardDiff
	for _, pair := range tablePairs(table) {
		if !present[pair] {
			diff.Missing = append(diff.Missing, pair)
		}
		delete(present, pair)
	}
	for pair := range present {
		diff.Extra = append(diff.Extra, pair)
	}
	slices.SortFunc(diff.Extra, func(a, b CountryShardPair) int {
		return cmp.Or(
			cmp.Compare(a.Country, b.Country),
			cmp.Compare(a.TenantID, b.TenantID),
		)
	})
	return diff, nil
}

func (s *Service) ListCountryShards(
	ctx context.Context,
) (directoryspec.ListCountryShardsResponse, error) {
	rows, err := s.queries.ListCountryShards(ctx)
	if err != nil {
		return directoryspec.ListCountryShardsResponse{}, err
	}
	var response directoryspec.ListCountryShardsResponse
	for _, row := range rows {
		response.CountryShards = append(response.CountryShards,
			directoryspec.CountryShard{
				CountryShardID: directoryspec.CountryShardID(row.CountryShardID),
				DataCountry:    common.CountryCode(row.DataCountry),
				TenantID:       directoryspec.TenantID(row.TenantID),
				Version:        row.Version,
			})
	}
	return response, nil
}
