package mesh

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"backend/internal/directoryclient/directorytest"
	"backend/internal/shardtest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
	"backend/internal/meshapi"
	"backend/internal/postid"
	"backend/internal/postsclient"
)

// Local authoritative reads continue during a global outage (federation.md):
// the relay reads the posts of the users this tenant homes from its own
// database while the directory is down, and only a post of another tenant's
// user is unavailable (PST-RD-002).
func TestRelayGetManyReadsLocalOwnersWhileTheDirectoryIsDownIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	owner := shardtest.OwnerPool(t, databaseURL)
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	app, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	newUser := func() (pgtype.UUID, string) {
		did, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		raw := hex.EncodeToString(did.Bytes[10:])
		handle := raw[:8] + "-" + raw[:11]
		if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_users
            (hub_user_did, handle, email_address, email_digest, display_name,
             password_hash, resident_country, hub_plan_oid)
            VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Reader',
                    'test-hash', 'SG', 'hub-free-tier')`,
			did, handle, "relay-"+dbvalue.FormatUUID(did)+"@example.com"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = owner.Exec(ctx, `DELETE FROM vetchium.audit_events
                WHERE subject_hub_user_did = $1`, did)
			_, _ = owner.Exec(ctx, `DELETE FROM vetchium.hub_users
                WHERE hub_user_did = $1`, did)
		})
		return did, handle
	}
	viewer, viewerName := newUser()
	author, _ := newUser()
	newPost := func(by pgtype.UUID) string {
		id, err := postid.New()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_posts
            (post_id, author_hub_user_did, kind, body, state, created_at)
            VALUES ($1, $2, 'post', 'a post', 'live', now())`, id, by); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ownPost, authorPost := newPost(viewer), newPost(author)
	// A suspended author is homed here still, so their post is missing and
	// nobody looks for it elsewhere (MOD-USR-003).
	suspended, _ := newUser()
	suspendedPost := newPost(suspended)
	if _, err := owner.Exec(ctx, `UPDATE vetchium.hub_users
        SET hub_user_state = 'disabled' WHERE hub_user_did = $1`,
		suspended); err != nil {
		t.Fatal(err)
	}

	// Every directory call fails, as in a coordinator outage.
	directory := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "down", http.StatusServiceUnavailable)
		}))
	defer directory.Close()
	s := &meshapi.Server{
		Runtime:    apiserver.New(app, slog.New(slog.NewTextHandler(io.Discard, nil))),
		TenantID:   "sgp",
		Credential: testCredential,
		Queries:    sqlc.New(app),
		Directory: directoryclient.New(
			directory.URL, "/directory", "", time.Second),
		Posts: postsclient.NewPeer(nil, time.Second),
	}
	viewerDID := hubspec.HubUserDID(dbvalue.FormatUUID(viewer))
	authorDID := hubspec.HubUserDID(dbvalue.FormatUUID(author))
	stranger := hubspec.HubUserDID("01987aef-1234-7abc-8abc-123456789ad9")
	references := []postsspec.MeshPostReference{
		{OwnerHubUserDID: viewerDID, PostID: postsspec.PostID(ownPost)},
		{OwnerHubUserDID: stranger, PostID: postsspec.PostID(ownPost)},
		{OwnerHubUserDID: authorDID, PostID: postsspec.PostID(authorPost)},
		{
			OwnerHubUserDID: hubspec.HubUserDID(
				dbvalue.FormatUUID(suspended)),
			PostID: postsspec.PostID(suspendedPost),
		},
	}
	body, err := json.Marshal(postsspec.MeshGetManyPostsRequest{
		ViewerHubUserDID: viewerDID, ViewerHandle: hubspec.HubHandle(viewerName),
		Posts: references,
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/mesh/posts/get-many",
		strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+testCredential)
	response := httptest.NewRecorder()
	started := time.Now()
	RelayGetManyPosts(s).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status %d: %s", response.Code, response.Body)
	}
	var answer postsspec.MeshGetManyPostsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	want := []postsspec.MeshPostStatus{
		postsspec.MeshPostFound, postsspec.MeshPostUnavailable,
		postsspec.MeshPostFound, postsspec.MeshPostNotFound,
	}
	if len(answer.Results) != len(want) {
		t.Fatalf("results = %+v", answer.Results)
	}
	for index, result := range answer.Results {
		if result.Status != want[index] {
			t.Errorf("result %d = %s, want %s", index, result.Status, want[index])
		}
	}
	if answer.Results[0].Post == nil || answer.Results[2].Post == nil {
		t.Fatalf("local posts missing: %+v", answer.Results)
	}
	if time.Since(started) > 1900*time.Millisecond {
		t.Errorf("answered in %s, over the relay budget", time.Since(started))
	}
}

// The relay lists a local owner's posts and Repeats; a Repeat is a `repeat`
// item that names its original and holds no words, and an undone Repeat is
// missing (PST-RPT-014).
func TestRelayListPostsAnswersRepeatItemsIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	// Created first, so it closes after the cleanups that use it.
	owner := shardtest.OwnerPool(t, databaseURL)
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	app, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)

	newUser := func() (pgtype.UUID, string) {
		did, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		raw := hex.EncodeToString(did.Bytes[10:])
		handle := raw[:8] + "-" + raw[:11]
		if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_users
            (hub_user_did, handle, email_address, email_digest, display_name,
             password_hash, resident_country, hub_plan_oid)
            VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Lister',
                    'test-hash', 'SG', 'hub-free-tier')`,
			did, handle, "list-"+dbvalue.FormatUUID(did)+"@example.com"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = owner.Exec(ctx, `DELETE FROM vetchium.audit_events
                WHERE subject_hub_user_did = $1`, did)
			_, _ = owner.Exec(ctx, `DELETE FROM vetchium.hub_users
                WHERE hub_user_did = $1`, did)
		})
		return did, handle
	}
	repeater, repeaterHandle := newUser()
	originalOwner, originalHandle := newUser()
	newID := func() string {
		id, err := postid.New()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	original, undone := newID(), newID()
	own, repeat, undoneRepeat := newID(), newID(), newID()
	if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_posts
        (post_id, author_hub_user_did, kind, body, state, created_at)
        VALUES ($1, $2, 'post', 'own words', 'live', now() - interval '3 minutes')`,
		own, repeater); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		id, target, state string
		age               string
	}{
		{repeat, original, "live", "2 minutes"},
		{undoneRepeat, undone, "removed", "1 minute"},
	} {
		if _, err := owner.Exec(ctx, `INSERT INTO vetchium.hub_posts
            (post_id, author_hub_user_did, kind, allow_replies, quote_target_type,
             quote_owner_principal_type, quote_owner_did, quote_owner_address,
             quote_owner_country_shard_id, quote_target_id, state, removed_at,
             created_at)
            VALUES ($1, $2, 'repeat', false, 'timeline_post', 'hub_user', $3, $4,
                102, $5, $6::text::vetchium.hub_post_state,
                CASE WHEN $6::text = 'removed' THEN now() END,
                now() - $7::interval)`,
			row.id, repeater, originalOwner, originalHandle, row.target, row.state,
			row.age); err != nil {
			t.Fatal(err)
		}
	}

	// The directory homes every principal at this tenant.
	directory := httptest.NewServer(directorytest.Handler(
		func(w http.ResponseWriter, r *http.Request) {
			var lookup directoryspec.ResolvePrincipalRequest
			if err := json.NewDecoder(r.Body).Decode(&lookup); err != nil {
				t.Errorf("decode lookup: %v", err)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(directoryspec.ResolvePrincipalResponse{
				PrincipalType:       lookup.PrincipalType,
				PrincipalDID:        lookup.PrincipalDID,
				CountryShardID:      directorytest.ShardOf("sgp"),
				CountryShardVersion: 1,
			})
		}))
	t.Cleanup(directory.Close)
	s := &meshapi.Server{
		Runtime:    apiserver.New(app, slog.New(slog.NewTextHandler(io.Discard, nil))),
		TenantID:   "sgp",
		Credential: testCredential,
		Queries:    sqlc.New(app),
		Directory: directoryclient.New(
			directory.URL, "/directory", "", time.Second),
		Posts: postsclient.NewPeer(nil, time.Second),
	}
	repeaterDID := hubspec.HubUserDID(dbvalue.FormatUUID(repeater))
	body, err := json.Marshal(postsspec.MeshListPostsRequest{
		OwnerHubUserDID: repeaterDID, ViewerHubUserDID: repeaterDID,
		ViewerHandle: hubspec.HubHandle(repeaterHandle),
	})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/mesh/posts/list",
		strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+testCredential)
	response := httptest.NewRecorder()
	RelayListPosts(s).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status %d: %s", response.Code, response.Body)
	}
	var answer postsspec.MeshListPostsResponse
	if err := json.Unmarshal(response.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}
	if len(answer.Items) != 2 {
		t.Fatalf("items = %+v, want the Repeat then the post", answer.Items)
	}
	first, second := answer.Items[0], answer.Items[1]
	if !first.Valid() || first.Type != postsspec.MeshPostListItemRepeat ||
		first.Repeat.RepeatPostID != postsspec.PostID(repeat) ||
		first.Repeat.OriginalPostID != postsspec.PostID(original) ||
		first.Repeat.OriginalOwnerHubUserDID != hubspec.HubUserDID(dbvalue.FormatUUID(originalOwner)) ||
		string(first.Repeat.OriginalOwnerHandle) != originalHandle ||
		first.Repeat.OriginalOwnerCountryShardID != 102 {
		t.Fatalf("repeat item = %+v", first)
	}
	if !second.Valid() || second.Type != postsspec.MeshPostListItemPost ||
		second.Post.PostID != postsspec.PostID(own) ||
		second.Post.OwnerHubUserDID != repeaterDID {
		t.Fatalf("post item = %+v", second)
	}
}
