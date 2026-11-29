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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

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
	owner, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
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
		postsspec.MeshPostFound,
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
