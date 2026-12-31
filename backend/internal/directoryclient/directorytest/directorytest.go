// Package directorytest is the country_shards table that tests of directory
// callers share: one number for each tenant.
package directorytest

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	directoryspec "github.com/vetchium/src/typespec/directory"
)

var tenants = []directoryspec.TenantID{"sgp", "usa1", "deu", "ind1"}

// ShardOf is the number of a tenant's accounts. An unknown tenant has none.
func ShardOf(tenantID directoryspec.TenantID) directoryspec.CountryShardID {
	index := slices.Index(tenants, tenantID)
	if index < 0 {
		return 0
	}
	return directoryspec.FirstCountryShardID + directoryspec.CountryShardID(index)
}

func Shards() directoryspec.ListCountryShardsResponse {
	var response directoryspec.ListCountryShardsResponse
	for _, tenantID := range tenants {
		response.CountryShards = append(response.CountryShards,
			directoryspec.CountryShard{
				CountryShardID: ShardOf(tenantID), DataCountry: "IN",
				TenantID: tenantID, Version: 1,
			})
	}
	return response
}

// Handler answers list-country-shards and leaves the rest to next.
func Handler(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/list-country-shards") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(Shards())
			return
		}
		next(w, r)
	}
}
