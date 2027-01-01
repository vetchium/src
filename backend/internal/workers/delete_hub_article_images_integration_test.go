package workers

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/dbvalue"
)

type articleImageStoreStub struct {
	deleted []string
	fail    bool
}

func (s *articleImageStoreStub) DeleteArticleImage(
	_ context.Context, id pgtype.UUID,
) error {
	if s.fail {
		return errors.New("object store is down")
	}
	s.deleted = append(s.deleted, dbvalue.FormatUUID(id))
	return nil
}

// An image that no Article referenced for more than an hour loses its row and
// its bytes; a used or a recently dropped one stays (ART-IMG-004).
func TestDeleteHubArticleImagesIntegration(t *testing.T) {
	f := newPostsFixture(t)
	user := f.newUser()
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.hub_article_image_objects
            WHERE hub_user_did = $1`, user)
	})
	image := func(state, unreferencedAt, expiresAt string) string {
		return f.scalar(`INSERT INTO vetchium.hub_article_image_objects
                (hub_user_did, format, byte_size, width, height,
                 content_sha256, state, unreferenced_at, upload_expires_at)
            VALUES ($1, 'png', 1, 16, 16, sha256('x'::bytea), $2,
                now() + $3::interval, now() + $4::interval)
            RETURNING object_id::text`,
			user, state, nullable(unreferencedAt), nullable(expiresAt))
	}
	used := image("active", "", "")
	recent := image("active", "-59 minutes", "")
	unused := image("active", "-61 minutes", "")
	abandoned := image("uploading", "", "-1 second")
	staging := image("uploading", "", "14 minutes")

	store := &articleImageStoreStub{fail: true}
	worker := f.worker()
	worker.articleImageStore = store
	worker.articleImageQueries = worker.queries
	worker.articleImageWrite = poolWrite[articleImageDeletionQueries](f.app)
	run := func() {
		t.Helper()
		if err := worker.deleteHubArticleImages(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	due := func() {
		f.exec(`UPDATE vetchium.hub_article_image_objects
            SET next_attempt_at = now()
            WHERE hub_user_did = $1 AND state = 'pending_delete'`, user)
	}
	state := func(id string) string {
		return f.scalar(`SELECT COALESCE((SELECT state::text
            FROM vetchium.hub_article_image_objects
            WHERE object_id = $1::uuid), 'gone')`, id)
	}

	run()
	for id, want := range map[string]string{
		used: "active", recent: "active", unused: "pending_delete",
		abandoned: "pending_delete", staging: "uploading",
	} {
		if got := state(id); got != want {
			t.Errorf("after queueing, image = %s, want %s", got, want)
		}
	}

	// The object store fails: the rows stay and back off.
	due()
	run()
	if got := f.count(`SELECT count(*) FROM vetchium.hub_article_image_objects
        WHERE hub_user_did = $1 AND state = 'pending_delete'
          AND last_error IS NOT NULL AND lease_token IS NULL
          AND next_attempt_at > now()`, user); got != 2 {
		t.Fatalf("rows awaiting a retry = %d, want 2", got)
	}

	store.fail = false
	due()
	run()
	for id, want := range map[string]string{
		used: "active", recent: "active", unused: "gone",
		abandoned: "gone", staging: "uploading",
	} {
		if got := state(id); got != want {
			t.Errorf("after deletion, image = %s, want %s", got, want)
		}
	}
	if len(store.deleted) != 2 {
		t.Fatalf("deleted objects = %v", store.deleted)
	}
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}
