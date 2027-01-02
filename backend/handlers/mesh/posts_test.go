package mesh

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backend/internal/directoryclient/directorytest"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/problem"
	directoryproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/db/sqlc"
	"backend/internal/directoryclient"
	"backend/internal/meshapi"
	"backend/internal/postsclient"
)

func postsServer(t *testing.T) *meshapi.Server {
	t.Helper()
	coordinator := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(coordinator.Close)
	return &meshapi.Server{
		Runtime:    relayServer(coordinator.URL, nil).Runtime,
		TenantID:   "sgp",
		Credential: testCredential,
		Directory: directoryclient.New(
			coordinator.URL, "/directory", "", time.Second),
	}
}

func listBody(t *testing.T) string {
	t.Helper()
	body, err := json.Marshal(postsspec.MeshListPostsRequest{
		OwnerHubUserDID: blockBlocker, ViewerHubUserDID: blockViewer,
		ViewerHandle: viewerHandle,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestRelayPostsRejectCredentialAndInvalidBody(t *testing.T) {
	s := postsServer(t)
	for _, test := range []struct {
		name, auth, body string
		want             int
	}{
		{"no credential", "", listBody(t), http.StatusUnauthorized},
		{"wrong credential", "Bearer wrong", listBody(t), http.StatusUnauthorized},
		{"invalid field", "Bearer " + testCredential,
			`{"owner_hub_user_did":"x","viewer_hub_user_did":"y","viewer_handle":"z"}`,
			http.StatusBadRequest},
	} {
		for name, handler := range map[string]http.HandlerFunc{
			"list": RelayListPosts(s), "get-many": RelayGetManyPosts(s),
		} {
			request := httptest.NewRequest(
				http.MethodPost, "/mesh/posts/"+name, strings.NewReader(test.body))
			request.Header.Set("Content-Type", "application/json")
			if test.auth != "" {
				request.Header.Set("Authorization", test.auth)
			}
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.want {
				t.Errorf("%s %s: status %d: %s",
					name, test.name, response.Code, response.Body)
			}
		}
	}
}

// A peer call without a verified tenant certificate never reads a post.
func TestPeerPostsRefuseUnidentifiedCaller(t *testing.T) {
	s := postsServer(t)
	request := httptest.NewRequest(
		http.MethodPost, "/api/mesh/posts/list", strings.NewReader(listBody(t)))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	PeerListPosts(s).ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Errorf("status %d: %s", response.Code, response.Body)
	}
}

const (
	getManyUnknownOwner = "01987aef-1234-7abc-8abc-123456789ac1"
	getManyRemoteOwner  = "01987aef-1234-7abc-8abc-123456789ac2"
	getManyBrokenOwner  = "01987aef-1234-7abc-8abc-123456789ac3"
)

type viewerQueries struct{ sqlc.Querier }

// This tenant homes none of the owners the test names.
func (viewerQueries) GetHomedHubUserDIDs(
	context.Context, []pgtype.UUID,
) ([]pgtype.UUID, error) {
	return nil, nil
}

func (viewerQueries) GetHubCardsByDIDs(
	context.Context, []pgtype.UUID,
) ([]sqlc.GetHubCardsByDIDsRow, error) {
	return nil, nil
}

func (viewerQueries) GetHubLivePostsByIDs(
	context.Context, sqlc.GetHubLivePostsByIDsParams,
) ([]sqlc.GetHubLivePostsByIDsRow, error) {
	return nil, nil
}

func (viewerQueries) GetHubProfileViewer(
	context.Context, pgtype.UUID,
) (string, error) {
	return viewerHandle, nil
}

// One owner's failure leaves only that owner's posts unavailable (PST-RD-002):
// an owner the directory does not know is not-found, an owner whose region
// cannot be reached and an owner whose lookup fails are unavailable, and the
// request still answers 200 with one result per reference.
func TestRelayGetManyAnswersPerItemWhenOneOwnerIsUnreachable(t *testing.T) {
	t.Parallel()
	coordinator := httptest.NewServer(directorytest.Handler(
		func(w http.ResponseWriter, r *http.Request) {
			var request directoryspec.ResolvePrincipalRequest
			if json.NewDecoder(r.Body).Decode(&request) != nil {
				t.Errorf("coordinator request %s", r.URL.Path)
			}
			switch string(request.PrincipalDID) {
			case getManyRemoteOwner:
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(directoryspec.ResolvePrincipalResponse{
					PrincipalType:       request.PrincipalType,
					PrincipalDID:        request.PrincipalDID,
					CountryShardID:      directorytest.ShardOf("ind1"),
					CountryShardVersion: 1,
				})
			case getManyBrokenOwner:
				http.Error(w, "down", http.StatusServiceUnavailable)
			default:
				w.Header().Set("Content-Type", problem.MediaType)
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(
					directoryproblem.DirectoryEntryNotFoundError)
			}
		}))
	t.Cleanup(coordinator.Close)
	s := postsServer(t)
	s.Directory = directoryclient.New(coordinator.URL, "/directory", "", time.Second)
	s.Queries = viewerQueries{}
	// A peer client without TLS cannot reach any tenant.
	s.Posts = postsclient.NewPeer(nil, time.Second)

	post := "0123456789abcdefghij0123456789abcdefghij"
	references := []postsspec.MeshPostReference{
		{OwnerHubUserDID: getManyUnknownOwner, PostID: postsspec.PostID(post)},
		{OwnerHubUserDID: getManyRemoteOwner, PostID: postsspec.PostID(post)},
		{OwnerHubUserDID: getManyBrokenOwner, PostID: postsspec.PostID(post)},
		{OwnerHubUserDID: getManyRemoteOwner, PostID: postsspec.PostID(post[:39] + "k")},
	}
	body, err := json.Marshal(postsspec.MeshGetManyPostsRequest{
		ViewerHubUserDID: blockViewer, ViewerHandle: viewerHandle,
		Posts: references,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(
		http.MethodPost, "/mesh/posts/get-many", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+testCredential)
	response := httptest.NewRecorder()
	RelayGetManyPosts(s).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status %d: %s", response.Code, response.Body)
	}
	var answer postsspec.MeshGetManyPostsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	want := []postsspec.MeshPostStatus{
		postsspec.MeshPostNotFound, postsspec.MeshPostUnavailable,
		postsspec.MeshPostUnavailable, postsspec.MeshPostUnavailable,
	}
	if len(answer.Results) != len(want) {
		t.Fatalf("results = %+v", answer.Results)
	}
	for index, result := range answer.Results {
		if result.Status != want[index] ||
			result.OwnerHubUserDID != references[index].OwnerHubUserDID ||
			result.PostID != references[index].PostID || result.Post != nil {
			t.Errorf("result %d = %+v, want %s", index, result, want[index])
		}
	}
}
