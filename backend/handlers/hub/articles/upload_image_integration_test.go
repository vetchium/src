package articles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	hubruntime "backend/internal/hub"
	"backend/internal/imagesanitize"
	"backend/internal/middleware"
	"backend/internal/shardtest"
)

type imageStoreStub struct {
	puts int
	fail bool
}

func (s *imageStoreStub) PutArticleImage(
	context.Context, pgtype.UUID, imagesanitize.Image,
) error {
	s.puts++
	if s.fail {
		return errors.New("object store is down")
	}
	return nil
}

func (s *imageStoreStub) SignArticleImageGet(
	_ context.Context, id pgtype.UUID,
) (string, error) {
	return "https://media.example/" + dbvalue.FormatUUID(id), nil
}

func TestUploadImageIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := shardtest.OwnerPool(t, databaseURL)

	const number = 72
	id, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	did := dbvalue.FormatUUID(id)
	suffix := did[len(did)-12:]
	token := "session-" + did
	tokenHash := sha256.Sum256([]byte(token))
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, sql, did).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	t.Cleanup(func() {
		ctx := context.Background()
		for _, sql := range []string{
			`DELETE FROM vetchium.audit_events WHERE actor_id = $1`,
			`DELETE FROM vetchium.idempotency_ledger WHERE binding_id = $1`,
			`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1::uuid`,
		} {
			if _, err := pool.Exec(ctx, sql, did); err != nil {
				t.Errorf("clean up: %v", err)
			}
		}
	})
	exec(`INSERT INTO vetchium.hub_users (hub_user_did, handle, email_address,
            email_digest, display_name, password_hash, resident_country,
            hub_plan_oid, country_shard_id)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Ada Lovelace',
            'test-hash', 'DE', 'hub-free-tier', $4)`,
		did, "image000-"+suffix[:11], "image-"+suffix+"@shard.example", number)
	exec(`INSERT INTO vetchium.hub_sessions (hub_user_did, session_token_hash,
            expires_at, country_shard_id)
        VALUES ($1, $2, now() + interval '1 hour', $3)`,
		did, tokenHash[:], number)

	store := &imageStoreStub{}
	s := &hubruntime.Server{
		Runtime: apiserver.New(
			pool, slog.New(slog.NewTextHandler(io.Discard, nil))),
		Queries:       sqlc.New(pool),
		TenantID:      "sgp",
		Keys:          shardtest.Keys{},
		ArticleImages: store,
	}
	handler := middleware.HubAuth(s)(UploadImage(s))
	upload := func(key string, body []byte) *httptest.ResponseRecorder {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost,
			"/api/hub/articles/upload-image", bytes.NewReader(body))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "image/png")
		request.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		return response
	}
	expect := func(name string, response *httptest.ResponseRecorder, status int) {
		t.Helper()
		if response.Code != status {
			t.Fatalf("%s = %d %s", name, response.Code, response.Body)
		}
	}
	image := pngImage(t, 20, 16)
	const images = `SELECT count(*) FROM vetchium.hub_article_image_objects
        WHERE hub_user_did = $1::uuid`

	expect("free plan", upload("image-key-free-plan-0001", image), 403)
	if store.puts != 0 || count(images) != 0 {
		t.Fatal("a refused plan stored an image")
	}
	exec(`UPDATE vetchium.hub_users SET hub_plan_oid = 'hub-silver-tier',
            subscription_billing_interval = 'month',
            subscription_anchor_at = now(), subscription_period_start = now(),
            subscription_period_end = now() + interval '1 month'
        WHERE hub_user_did = $1`, did)

	// A failed Put keeps the staged row, and the retry finishes it.
	const key = "image-key-first-upload-1"
	store.fail = true
	expect("store failure", upload(key, image), 500)
	if count(images+` AND state = 'uploading'`) != 1 {
		t.Fatal("the staged row is gone")
	}
	store.fail = false
	first := upload(key, image)
	expect("retry", first, 201)
	var stored articlesspec.ArticleImage
	if err := json.Unmarshal(first.Body.Bytes(), &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Width != 20 || stored.Height != 16 || stored.URL == "" ||
		first.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("image = %+v", stored)
	}
	// A new image starts unused (ART-IMG-003).
	if count(images+` AND state = 'active' AND unreferenced_at IS NOT NULL`) != 1 {
		t.Fatal("the image is not active and unused")
	}

	puts := store.puts
	replay := upload(key, image)
	expect("replay", replay, 201)
	if replay.Body.String() != first.Body.String() || store.puts != puts ||
		count(images) != 1 {
		t.Fatalf("replay = %s", replay.Body)
	}
	expect("key conflict", upload(key, pngImage(t, 16, 20)), 409)

	// A staged upload that expired cannot be finished with its key.
	const expired = "image-key-expired-upload"
	store.fail = true
	expect("store failure", upload(expired, image), 500)
	store.fail = false
	exec(`UPDATE vetchium.hub_article_image_objects
        SET upload_expires_at = now() - interval '1 second'
        WHERE hub_user_did = $1 AND state = 'uploading'`, did)
	expect("expired retry", upload(expired, image), 409)
	exec(`DELETE FROM vetchium.hub_article_image_objects
        WHERE hub_user_did = $1 AND state = 'uploading'`, did)

	// Forty-eight more rows make 49 unused images; the 50th is the last.
	exec(`INSERT INTO vetchium.hub_article_image_objects (hub_user_did, format,
            byte_size, width, height, content_sha256, state, unreferenced_at,
            country_shard_id)
        SELECT $1, 'png', 1, 16, 16, sha256('x'::bytea), 'active', now(), $2
        FROM generate_series(1, 48)`, did, number)
	expect("fiftieth", upload("image-key-fiftieth-00001", image), 201)
	puts = store.puts
	expect("fifty-first", upload("image-key-fifty-first-01", image), 429)
	if store.puts != puts || count(images) != articlesspec.MaxUnusedImages {
		t.Fatal("the fifty-first image was stored")
	}
	if got := count(`SELECT count(*) FROM vetchium.audit_events
        WHERE actor_id = $1 AND country_shard_id <> 72`); got != 0 {
		t.Fatalf("%d audit events of another number", got)
	}
}
