package mesh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	federationspec "github.com/vetchium/src/typespec/federation"
	hubapplicationsspec "github.com/vetchium/src/typespec/hub/applications"
	profilespec "github.com/vetchium/src/typespec/hub/profile"
	"github.com/vetchium/src/typespec/orgs/marketplace"
	"github.com/vetchium/src/typespec/orgs/marketplace/contacts"
	"github.com/vetchium/src/typespec/orgs/marketplace/work"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/listings"
	"backend/internal/meshapi"
	"backend/internal/meshidentity"
	"backend/internal/providerwork"
	"backend/internal/shardtest"
)

// reachedQueries counts the first read behind each peer handler's check and
// finds nothing. Any other query panics.
type reachedQueries struct {
	sqlc.Querier
	reads int
}

func (q *reachedQueries) GetHubPublicProfile(
	context.Context, pgtype.UUID,
) (sqlc.GetHubPublicProfileRow, error) {
	q.reads++
	return sqlc.GetHubPublicProfileRow{}, pgx.ErrNoRows
}

func (q *reachedQueries) GetPendingOrgChatRequest(
	context.Context, sqlc.GetPendingOrgChatRequestParams,
) (sqlc.GetPendingOrgChatRequestRow, error) {
	q.reads++
	return sqlc.GetPendingOrgChatRequestRow{}, pgx.ErrNoRows
}

func (q *reachedQueries) GetOrgConversation(
	context.Context, sqlc.GetOrgConversationParams,
) (sqlc.GetOrgConversationRow, error) {
	return sqlc.GetOrgConversationRow{}, pgx.ErrNoRows
}

func (q *reachedQueries) GetOrgApplicationForApplicant(
	context.Context, sqlc.GetOrgApplicationForApplicantParams,
) (sqlc.GetOrgApplicationForApplicantRow, error) {
	q.reads++
	return sqlc.GetOrgApplicationForApplicantRow{}, pgx.ErrNoRows
}

func (q *reachedQueries) GetEngagementListingForConsumer(
	context.Context, sqlc.GetEngagementListingForConsumerParams,
) (sqlc.GetEngagementListingForConsumerRow, error) {
	q.reads++
	return sqlc.GetEngagementListingForConsumerRow{}, pgx.ErrNoRows
}

func (q *reachedQueries) GetProviderWork(
	context.Context, sqlc.GetProviderWorkParams,
) (sqlc.GetProviderWorkRow, error) {
	q.reads++
	return sqlc.GetProviderWorkRow{}, pgx.ErrNoRows
}

func (q *reachedQueries) GetOrgEngagementSnapshot(
	context.Context, pgtype.UUID,
) (sqlc.VetchiumOrgEngagementSnapshot, error) {
	q.reads++
	return sqlc.VetchiumOrgEngagementSnapshot{}, pgx.ErrNoRows
}

// echoDirectory puts every account that it is asked about in number 101.
func echoDirectory(t *testing.T) *directoryclient.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if strings.HasSuffix(r.URL.Path, "/list-country-shards") {
				_, _ = io.WriteString(w, `{"country_shards":[{"country_shard_id":101,`+
					`"data_country":"IN","tenant_id":"sgp","version":1}]}`)
				return
			}
			var request directoryspec.ResolvePrincipalRequest
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("directory request: %v", err)
			}
			_ = json.NewEncoder(w).Encode(directoryspec.ResolvePrincipalResponse{
				PrincipalType:  request.PrincipalType,
				PrincipalDID:   request.PrincipalDID,
				CountryShardID: 101, CountryShardVersion: 1,
			})
		}))
	t.Cleanup(server.Close)
	return directoryclient.New(server.URL, "", "credential", time.Second)
}

// A peer read refuses a caller only from a table that it loaded for the read
// (CS-MSG-003): the number may have moved to the caller since the copy was
// read.
func TestPeerReadsLoadTheTableBeforeARefusal(t *testing.T) {
	const did = "018f7e32-7b5a-7d31-8fd0-000000000001"
	const other = "018f7e32-7b5a-7d31-8fd0-000000000002"
	const caller = directoryspec.TenantID("deu")
	before := shardtest.Holders{101: "sgp"}
	after := shardtest.Holders{101: "deu"}

	for name, test := range map[string]struct {
		handler func(*meshapi.Server) http.HandlerFunc
		body    any
	}{
		"profile": {PeerReadProfile, profilespec.PeerReadProfileRequest{
			ViewerHubUserDID: did, ViewerHandle: "abcde000-123456789ab",
			TargetHubUserDID: other,
		}},
		"agency profile": {PeerReadAgencyProfile,
			contacts.PeerReadAgencyProfileRequest{
				AgencyOrgDID: did, TargetHubUserDID: other,
			}},
		"conversation": {PeerReadConversation,
			federationspec.MeshReadConversationRequest{
				HubUserDID: did, AgencyOrgDID: other,
			}},
		"application": {PeerGetHubApplication,
			hubapplicationsspec.MeshGetApplicationRequest{
				ApplicationReference: hubapplicationsspec.ApplicationReference{
					Domain: "acme.example", OpeningNumber: 1,
					ApplicationNumber: 1,
				},
				ApplicantDID: did,
			}},
		"engagement listing": {PeerEngagementListing,
			marketplace.PeerEngagementListingRequest{
				EngagementID: other, ConsumerOrgDID: did,
			}},
		"provider work": {PeerGetWork, work.PeerGetWorkRequest{
			ProviderOrgDID: did, EngagementID: other, WorkID: other,
		}},
		"activity statement": {PeerGetActivityStatement,
			work.PeerGetActivityStatementRequest{
				ProviderOrgDID: did, EngagementID: other,
				Month: "2026-01", Limit: 10,
			}},
	} {
		t.Run(name, func(t *testing.T) {
			body, err := json.Marshal(test.body)
			if err != nil {
				t.Fatal(err)
			}
			read := func(table *shardtest.Stale) (int, int) {
				queries := &reachedQueries{}
				s := &meshapi.Server{
					Runtime: apiserver.New(nil,
						slog.New(slog.DiscardHandler)),
					Directory:      echoDirectory(t),
					Shards:         table,
					Queries:        queries,
					PublicListings: listings.Reader{Queries: queries},
					ProviderWork:   providerwork.Reader{Queries: queries},
				}
				request := httptest.NewRequestWithContext(
					meshidentity.WithTenant(context.Background(), caller),
					http.MethodPost, "/", bytes.NewReader(body))
				request.Header.Set("Content-Type", "application/json")
				response := httptest.NewRecorder()
				test.handler(s).ServeHTTP(response, request)
				return response.Code, queries.reads
			}

			moved := &shardtest.Stale{Old: before, Fresh: after}
			status, reads := read(moved)
			if reads != 1 || status != http.StatusNotFound ||
				moved.Loads.Load() != 1 {
				t.Errorf("moved to the caller: status %d, %d reads, %d loads",
					status, reads, moved.Loads.Load())
			}
			elsewhere := &shardtest.Stale{Old: before, Fresh: before}
			status, reads = read(elsewhere)
			if reads != 0 || status != http.StatusNotFound ||
				elsewhere.Loads.Load() != 1 {
				t.Errorf("not the caller's: status %d, %d reads, %d loads",
					status, reads, elsewhere.Loads.Load())
			}
			unloadable := &shardtest.Stale{
				Old: before, Err: errors.New("directory down"),
			}
			status, reads = read(unloadable)
			if reads != 0 || status != http.StatusServiceUnavailable {
				t.Errorf("table not loadable: status %d, %d reads", status, reads)
			}
		})
	}
}
