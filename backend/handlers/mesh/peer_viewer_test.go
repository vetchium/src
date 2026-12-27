package mesh

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	blocksspec "github.com/vetchium/src/typespec/hub/blocks"
	profilespec "github.com/vetchium/src/typespec/hub/profile"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/meshapi"
	"backend/internal/meshidentity"
	"backend/internal/shardtest"
)

// gatedQueries counts the reads that a peer handler reaches behind its
// viewer check.
type gatedQueries struct {
	sqlc.Querier
	reads int
}

func (q *gatedQueries) GetHubPublicProfile(
	context.Context, pgtype.UUID,
) (sqlc.GetHubPublicProfileRow, error) {
	q.reads++
	return sqlc.GetHubPublicProfileRow{}, pgx.ErrNoRows
}

func (q *gatedQueries) HubUserBlockExists(
	context.Context, sqlc.HubUserBlockExistsParams,
) (bool, error) {
	q.reads++
	return true, nil
}

// viewerServer's directory holds the viewer in number 101 of sgp. It fails the
// test on any other question, so a handle that is looked up is a failure.
func viewerServer(t *testing.T, did string) *meshapi.Server {
	t.Helper()
	directory := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.HasSuffix(r.URL.Path, "/list-country-shards"):
				_, _ = io.WriteString(w, `{"country_shards":[{"country_shard_id":101,`+
					`"data_country":"IN","tenant_id":"sgp","version":1}]}`)
			case strings.HasSuffix(r.URL.Path, "/resolve-principal"):
				_, _ = io.WriteString(w, `{"principal_type":"hub_user",`+
					`"principal_did":"`+did+`","country_shard_id":101,`+
					`"country_shard_version":1}`)
			default:
				t.Errorf("unexpected directory call %s", r.URL.Path)
			}
		}))
	t.Cleanup(directory.Close)
	return &meshapi.Server{
		Runtime: apiserver.New(nil, slog.New(slog.DiscardHandler)),
		Directory: directoryclient.New(
			directory.URL, "", "credential", time.Second),
		Shards: shardtest.Holders{101: "sgp"},
	}
}

// The caller must hold the viewer's number; the handle is not asked about.
func TestPeerViewerChecksTheViewersNumber(t *testing.T) {
	const did = "018f7e32-7b5a-7d31-8fd0-000000000001"
	s := viewerServer(t, did)
	for caller, want := range map[directoryspec.TenantID]int{
		"sgp": http.StatusOK, "deu": http.StatusNotFound,
	} {
		request := httptest.NewRequestWithContext(
			meshidentity.WithTenant(context.Background(), caller),
			http.MethodPost, "/", nil)
		response := httptest.NewRecorder()
		if admitted := peerViewer(s, response, request, did); admitted !=
			(want == http.StatusOK) || response.Code != want {
			t.Errorf("%s: admitted = %t, status %d", caller, admitted, response.Code)
		}
	}
}

// The profile and block reads use the same check. The handle in each body is
// not the viewer's, and only the caller that holds the number reads.
func TestPeerProfileAndBlockReadsCheckTheViewerByDID(t *testing.T) {
	const did = "018f7e32-7b5a-7d31-8fd0-000000000001"
	const other = "018f7e32-7b5a-7d31-8fd0-000000000002"
	const handle = "abcde000-123456789ab"
	for name, test := range map[string]struct {
		handler func(*meshapi.Server) http.HandlerFunc
		body    any
		status  int
	}{
		"profile": {PeerReadProfile, profilespec.PeerReadProfileRequest{
			ViewerHubUserDID: did, ViewerHandle: handle, TargetHubUserDID: other,
		}, http.StatusNotFound},
		"block": {PeerCheckBlock, blocksspec.CheckBlockRequest{
			BlockerHubUserDID: other, BlockedHubUserDID: did, ViewerHandle: handle,
		}, http.StatusOK},
	} {
		body, err := json.Marshal(test.body)
		if err != nil {
			t.Fatal(err)
		}
		for caller, reads := range map[directoryspec.TenantID]int{
			"sgp": 1, "deu": 0,
		} {
			queries := &gatedQueries{}
			s := viewerServer(t, did)
			s.Queries = queries
			request := httptest.NewRequestWithContext(
				meshidentity.WithTenant(context.Background(), caller),
				http.MethodPost, "/", bytes.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			test.handler(s).ServeHTTP(response, request)
			want := test.status
			if reads == 0 {
				want = http.StatusNotFound
			}
			if response.Code != want || queries.reads != reads {
				t.Errorf("%s from %s: status %d, %d reads: %s",
					name, caller, response.Code, queries.reads, response.Body)
			}
		}
	}
}
