package hub_test

import (
	"context"
	"crypto/sha256"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"backend/handlers/hub/auth"
	"backend/handlers/hub/blocks"
	"backend/handlers/hub/follows"
	"backend/handlers/hub/messages"
	"backend/handlers/hub/posts"
	"backend/handlers/hub/profile"
	"backend/handlers/hub/users"
	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	"backend/internal/middleware"
	"backend/internal/postid"
)

// Every handler package writes for one account whose number is not the column
// default, so a write that names no number shows.
func TestHandlersNameTheAccountsNumberIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	const number = 71
	newUUID := func() string {
		id, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return dbvalue.FormatUUID(id)
	}
	did, other, agency := newUUID(), newUUID(), newUUID()
	suffix := did[len(did)-12:]
	token := "session-" + did
	tokenHash := sha256.Sum256([]byte(token))
	post, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, sql := range []string{
			`DELETE FROM vetchium.federation_outbox
                WHERE country_shard_id = $2 AND $1::text <> ''`,
			`DELETE FROM vetchium.audit_events
                WHERE country_shard_id = $2 AND $1::text <> ''`,
			`DELETE FROM vetchium.idempotency_ledger
                WHERE country_shard_id = $2 AND $1::text <> ''`,
			`DELETE FROM vetchium.hub_users
                WHERE hub_user_did = $1::uuid AND country_shard_id = $2`,
		} {
			if _, err := pool.Exec(ctx, sql, did, number); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	exec(`INSERT INTO vetchium.hub_users (hub_user_did, handle, email_address,
            email_digest, display_name, password_hash, resident_country,
            hub_plan_oid, country_shard_id)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Grace Hopper',
            'test-hash', 'DE', 'hub-free-tier', $4)`,
		did, "shard000-"+suffix[:11], "shard-"+suffix+"@shard.example", number)
	exec(`INSERT INTO vetchium.hub_sessions (hub_user_did, session_token_hash,
            expires_at, country_shard_id)
        VALUES ($1, $2, now() + interval '1 hour', $3)`,
		did, tokenHash[:], number)
	exec(`INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did, kind,
            body, country_shard_id)
        VALUES ($1, $2, 'post', 'Numbered', $3)`, post, did, number)
	exec(`INSERT INTO vetchium.hub_user_mutes (muter_hub_user_did,
            muted_hub_user_did, muted_handle, muted_tenant_id, country_shard_id)
        VALUES ($1, $2, 'muted000-00000000000', 'usa1', $3)`, did, other, number)
	exec(`INSERT INTO vetchium.hub_relationship_copies (local_hub_user_did,
            remote_hub_user_did, remote_handle, remote_tenant_id,
            follow_state, followed_at, country_shard_id)
        VALUES ($1, $2, 'followed-00000000000', 'usa1', 'following', now(), $3)`,
		did, other, number)
	exec(`INSERT INTO vetchium.hub_agency_pointers (hub_user_did,
            agency_org_did, agency_domain, has_conversation, unread_count,
            country_shard_id)
        VALUES ($1, $2, 'agency.example', true, 3, $3)`, did, agency, number)

	s := &hubruntime.Server{
		Runtime: apiserver.New(
			pool, slog.New(slog.NewTextHandler(io.Discard, nil))),
		Queries:  sqlc.New(pool),
		TenantID: "sgp",
	}
	calls := []struct {
		handler http.HandlerFunc
		body    string
		status  int
	}{
		{users.SetPreferredLanguage(s), `{"preferred_language":"de-DE"}`, 204},
		{profile.SetPublicFields(s), `{"display_name":"Grace Brewster"}`, 204},
		{posts.Remove(s), `{"post_id":"` + post + `"}`, 204},
		{blocks.Unmute(s), `{"user":"muted000-00000000000"}`, 204},
		{follows.Unfollow(s), `{"user":"followed-00000000000"}`, 204},
		{messages.MarkConversationRead(s), `{"agency_domain":"agency.example"}`, 200},
		// Last: it ends the session that the others use.
		{auth.Logout(s), ``, 204},
	}
	for i, call := range calls {
		request := httptest.NewRequest(http.MethodPost, "/",
			strings.NewReader(call.body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Idempotency-Key", "country-shard-"+did)
		response := httptest.NewRecorder()
		middleware.HubAuth(s)(call.handler).ServeHTTP(response, request)
		if response.Code != call.status {
			t.Fatalf("call %d = %d %s", i, response.Code, response.Body)
		}
	}

	rows, err := pool.Query(ctx, `SELECT action, country_shard_id
        FROM vetchium.audit_events
        WHERE actor_id = $1 ORDER BY action`, did)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var actions []string
	for rows.Next() {
		var action string
		var got int
		if err := rows.Scan(&action, &got); err != nil {
			t.Fatal(err)
		}
		actions = append(actions, action)
		if got != number {
			t.Errorf("%s has number %d, want %d", action, got, number)
		}
	}
	if len(slices.Compact(actions)) < len(calls) {
		t.Errorf("audited actions = %v, want one for each of %d calls",
			actions, len(calls))
	}
	for _, table := range []string{"idempotency_ledger", "federation_outbox"} {
		var total, named int
		if err := pool.QueryRow(ctx, `SELECT count(*),
                count(*) FILTER (WHERE country_shard_id = $1)
            FROM vetchium.`+table+`
            WHERE created_at > now() - interval '1 minute'`, number,
		).Scan(&total, &named); err != nil {
			t.Fatal(err)
		}
		if named == 0 {
			t.Errorf("no %s row has number %d", table, number)
		}
	}
}
