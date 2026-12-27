package auth

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	hubruntime "backend/internal/hub"
	"backend/internal/identitydigest"
)

// registeredQueries answers only the lookup of an account of this tenant.
type registeredQueries struct {
	sqlc.Querier
	number int32
}

func (q registeredQueries) GetHubRegisteredAccountShard(
	context.Context, string,
) (int32, error) {
	if q.number == 0 {
		return 0, pgx.ErrNoRows
	}
	return q.number, nil
}

// The directory is asked about every address, so the time a signup takes does
// not tell whether it has an account here, and its answer never replaces the
// account here (GU-SIG-002).
func TestFindRegisteredAccountAlwaysAsksTheDirectory(t *testing.T) {
	const elsewhere = `{"country_shard_id":103,"country_shard_version":1}`
	const shards = `{"country_shards":[{"country_shard_id":103,` +
		`"data_country":"IN","tenant_id":"deu","version":1}]}`
	for _, test := range []struct {
		name   string
		local  int32
		status int
		want   registeredAccount
	}{
		{"local, directory names another", 101, http.StatusOK,
			registeredAccount{shardID: 101}},
		{"local, directory fails", 101, http.StatusBadGateway,
			registeredAccount{shardID: 101}},
		{"unknown, directory names another", 0, http.StatusOK,
			registeredAccount{shardID: 103, elsewhere: true}},
		{"unknown, directory fails", 0, http.StatusBadGateway,
			registeredAccount{}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			directory := httptest.NewServer(http.HandlerFunc(
				func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					if strings.HasSuffix(r.URL.Path, "/list-country-shards") {
						_, _ = io.WriteString(w, shards)
						return
					}
					calls.Add(1)
					w.WriteHeader(test.status)
					_, _ = io.WriteString(w, elsewhere)
				}))
			defer directory.Close()
			s := &hubruntime.Server{
				TenantID: "sgp",
				Queries:  registeredQueries{number: test.local},
				Directory: directoryclient.New(
					directory.URL, "", "credential", time.Second),
				DigestKey: identitydigest.NewKey("test secret"),
			}
			account, err := findRegisteredAccount(s,
				httptest.NewRequest(http.MethodPost, "/", nil),
				"person@example.com")
			if err != nil || account != test.want {
				t.Fatalf("account = %+v, %v", account, err)
			}
			if calls.Load() == 0 {
				t.Fatal("the directory was not asked")
			}
		})
	}
}
