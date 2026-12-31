package directoryclient

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/countryshards"
)

type oneShard struct{}

func (oneShard) ListCountryShards(
	context.Context, directoryspec.ListCountryShardsRequest,
) (directoryspec.ListCountryShardsResponse, *problem.Details, error) {
	return directoryspec.ListCountryShardsResponse{
		CountryShards: []directoryspec.CountryShard{{
			CountryShardID: 101, DataCountry: "SG", TenantID: "sgp", Version: 3,
		}},
	}, nil, nil
}

type localAccounts struct{ slug string }

func (l localAccounts) ProfileSlug(
	_ context.Context, slug string,
) (directoryspec.ResolveProfileSlugResponse, bool, error) {
	return directoryspec.ResolveProfileSlugResponse{
		Slug: slug, CountryShardID: 101,
	}, slug == l.slug, nil
}

func (localAccounts) OrgDomain(
	context.Context, string,
) (directoryspec.ResolveOrgDomainResponse, bool, error) {
	return directoryspec.ResolveOrgDomainResponse{}, false, nil
}

func TestLocalAccountsResolveOnlyWhenTheDirectoryDoesNotAnswer(t *testing.T) {
	status := http.StatusInternalServerError
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(`{"type":"x","title":"x","status":` +
				map[int]string{500: "500", 404: "404"}[status] + `}`))
		}))
	defer server.Close()
	client := New(server.URL, "/", "credential", time.Second)
	client.tenantID, client.local = "sgp", localAccounts{slug: "local"}
	client.log = slog.New(slog.DiscardHandler)
	client.shards = countryshards.NewTable(oneShard{}, nil, "sgp")
	if err := client.shards.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	resolve := func(slug string) (ProfileSlugRoute, *problem.Details, error) {
		return client.ResolveProfileSlug(t.Context(),
			directoryspec.ResolveProfileSlugRequest{Slug: slug})
	}

	route, details, err := resolve("local")
	if err != nil || details != nil || route.HomeTenantID != "sgp" ||
		route.CountryShardVersion != 3 {
		t.Fatalf("directory down = %+v, %v, %v", route, details, err)
	}
	if _, details, err := resolve("remote"); answered(details, err) {
		t.Fatalf("a remote name resolved: %v, %v", details, err)
	}
	status = http.StatusNotFound
	if _, details, _ := resolve("local"); details == nil || details.Status != 404 {
		t.Fatalf("the directory's answer was replaced: %v", details)
	}
}
