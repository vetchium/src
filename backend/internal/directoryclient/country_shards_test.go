package directoryclient

import (
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
)

func TestValidCountryShards(t *testing.T) {
	valid := directoryspec.CountryShard{
		CountryShardID: 101, DataCountry: "IN", TenantID: "ind1", Version: 1,
	}
	if !validCountryShards([]directoryspec.CountryShard{valid}) {
		t.Fatal("refused a valid list")
	}
	broken := map[string]func(*directoryspec.CountryShard){
		"number":  func(s *directoryspec.CountryShard) { s.CountryShardID = 100 },
		"country": func(s *directoryspec.CountryShard) { s.DataCountry = "XX1" },
		"tenant":  func(s *directoryspec.CountryShard) { s.TenantID = "" },
		"version": func(s *directoryspec.CountryShard) { s.Version = 0 },
	}
	for name, change := range broken {
		shard := valid
		change(&shard)
		if validCountryShards([]directoryspec.CountryShard{shard}) {
			t.Errorf("accepted a bad %s", name)
		}
	}
	if validCountryShards([]directoryspec.CountryShard{valid, valid}) {
		t.Error("accepted one number twice")
	}
}
