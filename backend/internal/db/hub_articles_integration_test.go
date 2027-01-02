package db

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/postid"
	"backend/internal/shardtest"
)

func (h *postsHarness) newArticleID() string {
	h.t.Helper()
	id, err := postid.New()
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *postsHarness) createArticle(author pgtype.UUID, limit int64) (string, sqlc.InsertHubArticleRow) {
	h.t.Helper()
	id := h.newArticleID()
	row, err := h.q.InsertHubArticle(h.ctx, sqlc.InsertHubArticleParams{
		ArticleID: id, AuthorHubUserDid: author, Title: "",
		EntitledPlanOids: silverPlans, CapLimit: limit, TenantID: "tenant-a",
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if row.TextRows != row.InsertedRows || row.AuditRows != row.InsertedRows {
		h.t.Fatalf("create = %+v", row)
	}
	return id, row
}

func (h *postsHarness) saveVersion(author pgtype.UUID, id string) int32 {
	h.t.Helper()
	row, err := h.q.InsertHubArticleVersion(h.ctx, sqlc.InsertHubArticleVersionParams{
		ArticleID: id, AuthorHubUserDid: author, EntitledPlanOids: silverPlans,
		Excerpt: "excerpt", ReadingMinutes: 1, TenantID: "tenant-a",
	})
	if err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.q.PruneHubArticleVersions(h.ctx, sqlc.PruneHubArticleVersionsParams{
		ArticleID: id, Keep: 10,
	}); err != nil {
		h.t.Fatal(err)
	}
	return row.Version
}

func (h *postsHarness) image(author pgtype.UUID) pgtype.UUID {
	h.t.Helper()
	id := h.newUUID()
	staged, err := h.q.StageHubArticleImage(h.ctx, sqlc.StageHubArticleImageParams{
		ObjectID: id, HubUserDid: author,
		Format:   sqlc.VetchiumHubArticleImageFormatPng,
		ByteSize: 1, Width: 16, Height: 16, ContentSha256: make([]byte, 32),
		EntitledPlanOids: silverPlans, CapLimit: 50, TenantID: "tenant-a",
	})
	if err != nil || staged.InsertedRows != 1 || staged.AuditRows != 1 {
		h.t.Fatalf("stage = %+v, %v", staged, err)
	}
	if _, err := h.q.ActivateHubArticleImage(h.ctx, sqlc.ActivateHubArticleImageParams{
		ObjectID: id, HubUserDid: author, EntitledPlanOids: silverPlans,
		TenantID: "tenant-a",
	}); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *postsHarness) newUUID() pgtype.UUID {
	h.t.Helper()
	var id pgtype.UUID
	if err := h.tx.QueryRow(h.ctx, `SELECT gen_random_uuid()`).Scan(&id); err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *postsHarness) setRefs(
	author pgtype.UUID, article string, ids ...pgtype.UUID,
) sqlc.ReplaceHubArticleImageRefsRow {
	h.t.Helper()
	if _, err := h.q.LockHubArticleImagesForRefs(h.ctx, sqlc.LockHubArticleImagesForRefsParams{
		AuthorHubUserDid: author, ObjectIds: ids, ArticleID: article,
	}); err != nil {
		h.t.Fatal(err)
	}
	row, err := h.q.ReplaceHubArticleImageRefs(h.ctx, sqlc.ReplaceHubArticleImageRefsParams{
		AuthorHubUserDid: author, ObjectIds: ids, ArticleID: article,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return row
}

func (h *postsHarness) unused(id pgtype.UUID) bool {
	h.t.Helper()
	var unused bool
	if err := h.tx.QueryRow(h.ctx, `SELECT unreferenced_at IS NOT NULL
        FROM vetchium.hub_article_image_objects WHERE object_id = $1`,
		id).Scan(&unused); err != nil {
		h.t.Fatal(err)
	}
	return unused
}

// The plan gates the insert, which counts the author's Articles itself
// (ART-GEN-002, ART-LIM-002).
func TestHubArticleCreatePlanGateAndCap(t *testing.T) {
	h := newPostsHarness(t)
	u := h.user("article-cap")
	if _, row := h.createArticle(u, 2); row.InsertedRows != 0 || row.LimitReached || !row.UserActive {
		t.Fatalf("free tier = %+v", row)
	}
	h.setPlan(u, "hub-silver-tier")
	for range 2 {
		if _, row := h.createArticle(u, 2); row.InsertedRows != 1 || row.LimitReached {
			t.Fatalf("below the cap = %+v", row)
		}
	}
	if _, row := h.createArticle(u, 2); row.InsertedRows != 0 || !row.LimitReached {
		t.Fatalf("at the cap = %+v", row)
	}
	counts, err := h.q.CountMyHubArticles(h.ctx, u)
	if err != nil || counts.Draft != 2 || counts.Published != 0 {
		t.Fatalf("counts = %+v, %v", counts, err)
	}
}

// A slug is unique over one author's Articles, not over all (ART-SLG-002).
func TestHubArticleSlugIsUniqueByAuthor(t *testing.T) {
	h := newPostsHarness(t)
	first, second := h.user("slug-a"), h.user("slug-b")
	h.setPlan(first, "hub-silver-tier")
	h.setPlan(second, "hub-silver-tier")
	one, _ := h.createArticle(first, 10)
	two, _ := h.createArticle(first, 10)
	other, _ := h.createArticle(second, 10)
	set := func(q *sqlc.Queries, author pgtype.UUID, id string) error {
		_, err := q.SetHubArticleSlug(h.ctx, sqlc.SetHubArticleSlugParams{
			Slug: "same", ArticleID: id, AuthorHubUserDid: author,
			EntitledPlanOids: silverPlans, TenantID: "tenant-a",
		})
		return err
	}
	if err := set(h.q, first, one); err != nil {
		t.Fatal(err)
	}
	if err := set(h.q, second, other); err != nil {
		t.Fatalf("another author's slug: %v", err)
	}
	savepoint, err := h.tx.Begin(h.ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = set(sqlc.New(savepoint), first, two)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "hub_articles_author_slug_idx" {
		t.Fatalf("duplicate slug = %v", err)
	}
	if err := savepoint.Rollback(h.ctx); err != nil {
		t.Fatal(err)
	}
}

// The 11th version deletes the oldest (ART-VER-004).
func TestHubArticleKeepsTenVersions(t *testing.T) {
	h := newPostsHarness(t)
	u := h.user("article-versions")
	h.setPlan(u, "hub-silver-tier")
	id, _ := h.createArticle(u, 10)
	for i := 1; i <= 11; i++ {
		updated, err := h.q.UpdateHubArticleWorkingCopy(h.ctx, sqlc.UpdateHubArticleWorkingCopyParams{
			Title: fmt.Sprintf("title %d", i), Body: fmt.Sprintf("body %d", i),
			ArticleID: id, AuthorHubUserDid: u, Revision: int32(i),
			EntitledPlanOids: silverPlans, TenantID: "tenant-a",
		})
		if err != nil || updated.Revision != int32(i+1) {
			t.Fatalf("autosave %d = %+v, %v", i, updated, err)
		}
		if got := h.saveVersion(u, id); got != int32(i) {
			t.Fatalf("version = %d, want %d", got, i)
		}
	}
	versions, err := h.q.ListHubArticleVersions(h.ctx, sqlc.ListHubArticleVersionsParams{
		ArticleID: id, AuthorHubUserDid: u,
	})
	if err != nil || len(versions) != 10 || versions[0].Version != 11 ||
		versions[9].Version != 2 || versions[0].Title != "title 11" {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
	locked, err := h.q.LockHubArticle(h.ctx, sqlc.LockHubArticleParams{
		ArticleID: id, AuthorHubUserDid: u,
	})
	if err != nil || locked.Revision != 12 || locked.SavedRevision != 12 ||
		locked.LatestVersion != 11 {
		t.Fatalf("article = %+v, %v", locked, err)
	}
	content, err := h.q.GetHubArticleContent(h.ctx, sqlc.GetHubArticleContentParams{
		EntitledPlanOids: silverPlans, ArticleID: id, AuthorHubUserDid: u,
	})
	if err != nil || content.Body != "body 11" || content.LatestBody != "body 11" ||
		!content.PlanEntitled {
		t.Fatalf("content = %+v, %v", content, err)
	}
}

// An image is unused only once no Article references it (ART-IMG-003).
func TestHubArticleImageReferencesOverTwoArticles(t *testing.T) {
	h := newPostsHarness(t)
	u := h.user("article-images")
	h.setPlan(u, "hub-silver-tier")
	first, _ := h.createArticle(u, 10)
	second, _ := h.createArticle(u, 10)
	shared, own := h.image(u), h.image(u)
	if !h.unused(shared) {
		t.Fatal("an uploaded image starts unused")
	}
	stranger := h.user("article-images-other")
	h.setPlan(stranger, "hub-silver-tier")
	foreign := h.image(stranger)

	if row := h.setRefs(u, first, shared, own, foreign); row.AddedRows != 2 {
		t.Fatalf("first = %+v", row)
	}
	h.setRefs(u, second, shared)
	if row := h.setRefs(u, first, shared, own); row.AddedRows != 0 || row.DroppedRows != 0 {
		t.Fatalf("unchanged refs wrote %+v", row)
	}
	if row := h.setRefs(u, first); row.DroppedRows != 2 || row.UnusedRows != 1 {
		t.Fatalf("dropped = %+v", row)
	}
	if h.unused(shared) || !h.unused(own) || !h.unused(foreign) {
		t.Fatalf("unused = shared %v own %v foreign %v",
			h.unused(shared), h.unused(own), h.unused(foreign))
	}
	if row := h.setRefs(u, second); row.UnusedRows != 1 || !h.unused(shared) {
		t.Fatalf("last reference = %+v", row)
	}

	// Only an image unused for an hour is queued (ART-IMG-004).
	if _, err := h.tx.Exec(h.ctx, `UPDATE vetchium.hub_article_image_objects
        SET unreferenced_at = now() - interval '61 minutes'
        WHERE object_id = $1`, shared); err != nil {
		t.Fatal(err)
	}
	queued, err := h.q.QueueUnusedHubArticleImages(h.ctx, sqlc.QueueUnusedHubArticleImagesParams{
		CountryShardID: shardtest.Number, Batch: 100, TenantID: "tenant-a",
	})
	if err != nil || queued != 1 {
		t.Fatalf("queued = %d, %v", queued, err)
	}
	stored, err := h.q.ListActiveHubArticleImages(h.ctx, sqlc.ListActiveHubArticleImagesParams{
		HubUserDid: u, ObjectIds: []pgtype.UUID{shared, own, foreign},
	})
	if err != nil || len(stored) != 1 ||
		dbvalue.FormatUUID(stored[0].ObjectID) != dbvalue.FormatUUID(own) {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
}

// An Article post has no age limit, and an unpublished one is not cleaned up
// (ART-PUB-006, ART-RET-001). A removed one is treated as any removed post.
func TestHubArticlePostIsNeitherRetiredNorCleaned(t *testing.T) {
	h := newPostsHarness(t)
	u := h.user("article-retention")
	h.setPlan(u, "hub-silver-tier")
	id, _ := h.createArticle(u, 10)
	row, err := h.q.InsertHubArticlePost(h.ctx, sqlc.InsertHubArticlePostParams{
		PostID: id, AuthorHubUserDid: u, AllowReplies: true,
		EntitledPlanOids: silverPlans, CapLimit: 100,
		Since: pgtype.Timestamptz{Valid: true},
	})
	if err != nil || row.InsertedRows != 1 || row.FanoutRows != 1 {
		t.Fatalf("post = %+v, %v", row, err)
	}
	h.backdate(id, 6*365*24*60*60*1e9)
	cutoff := pgtype.Timestamptz{}
	if err := h.tx.QueryRow(h.ctx, `SELECT now() - interval '5 years'`).Scan(&cutoff); err != nil {
		t.Fatal(err)
	}
	retired := func() int {
		rows, err := h.q.RetireHubPosts(h.ctx, sqlc.RetireHubPostsParams{
			Cutoff: cutoff, CountryShardID: shardtest.Number, Batch: 100,
		})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	if n := retired(); n != 0 {
		t.Fatalf("retired %d Article posts", n)
	}
	author := sqlc.SetHubArticlePostUnpublishedParams{PostID: id, AuthorHubUserDid: u}
	if n, err := h.q.SetHubArticlePostUnpublished(h.ctx, author); err != nil || n != 1 {
		t.Fatalf("unpublish = %d, %v", n, err)
	}
	listed, err := h.q.ListRemovedHubPostsForCleanup(h.ctx,
		sqlc.ListRemovedHubPostsForCleanupParams{CountryShardID: shardtest.Number, PageLimit: 10})
	if err != nil || len(listed) != 0 {
		t.Fatalf("cleanup list = %+v, %v", listed, err)
	}
	if n, err := h.q.MarkHubPostCleanupDone(h.ctx, id); err != nil || n != 0 {
		t.Fatalf("mark unpublished done = %d, %v", n, err)
	}
	if n, err := h.q.RemoveHubArticlePost(h.ctx, sqlc.RemoveHubArticlePostParams{
		PostID: id, AuthorHubUserDid: u,
	}); err != nil || n != 1 {
		t.Fatalf("remove = %d, %v", n, err)
	}
	if n, err := h.q.MarkHubPostCleanupDone(h.ctx, id); err != nil || n != 1 {
		t.Fatalf("mark removed done = %d, %v", n, err)
	}
}

// The list of published Articles leaves out posts and unpublished Articles
// (ART-RD-006).
func TestListHubArticlePostsByAuthor(t *testing.T) {
	h := newPostsHarness(t)
	u := h.user("article-list")
	h.setPlan(u, "hub-silver-tier")
	h.create(u, "a post")
	var ids []string
	for range 2 {
		id, _ := h.createArticle(u, 10)
		if row, err := h.q.InsertHubArticlePost(h.ctx, sqlc.InsertHubArticlePostParams{
			PostID: id, AuthorHubUserDid: u, EntitledPlanOids: silverPlans,
			CapLimit: 100, Since: pgtype.Timestamptz{Valid: true},
		}); err != nil || row.InsertedRows != 1 {
			t.Fatalf("post = %+v, %v", row, err)
		}
		ids = append(ids, id)
	}
	if _, err := h.q.SetHubArticlePostUnpublished(h.ctx, sqlc.SetHubArticlePostUnpublishedParams{
		PostID: ids[0], AuthorHubUserDid: u,
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := h.q.ListHubArticlePostsByAuthor(h.ctx, sqlc.ListHubArticlePostsByAuthorParams{
		AuthorHubUserDid: u, PageLimit: 10,
	})
	if err != nil || len(rows) != 1 || rows[0].PostID != ids[1] {
		t.Fatalf("list = %+v, %v", rows, err)
	}
}
