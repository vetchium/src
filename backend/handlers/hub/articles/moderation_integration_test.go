package articles

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	adminauthz "github.com/vetchium/src/typespec/admin/authorization"
	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	articlesspec "github.com/vetchium/src/typespec/hub/articles"
	postsspec "github.com/vetchium/src/typespec/hub/posts"
	profilespec "github.com/vetchium/src/typespec/hub/profile"

	"backend/handlers/hub/posts"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/middleware"
	"backend/internal/moderation"
	"backend/internal/postid"
	"backend/internal/shardtx"
)

// moderator decides on the content of seeded authors.
type moderator struct {
	h     *readHarness
	admin pgtype.UUID
}

func newModerator(h *readHarness, authors ...account) *moderator {
	h.t.Helper()
	m := &moderator{h: h}
	if err := h.owner.QueryRow(h.ctx, `INSERT INTO vetchium.admin_users
        (email_address, display_name, password_hash)
        VALUES (gen_random_uuid()::text || '@example.com', 'Moderator', 'x')
        RETURNING admin_user_id`).Scan(&m.admin); err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() {
		ctx := context.Background()
		for _, author := range authors {
			for _, sql := range []string{
				`DELETE FROM vetchium.audit_events WHERE entity_id IN (
                    SELECT case_id::text FROM vetchium.moderation_cases
                    WHERE owner_did = $1::uuid)`,
				`DELETE FROM vetchium.moderation_cases WHERE owner_did = $1::uuid`,
				`DELETE FROM vetchium.federation_outbox WHERE aggregate_id IN (
                    SELECT reply_id FROM vetchium.hub_reply_texts
                    WHERE author_hub_user_did = $1::uuid)`,
			} {
				if _, err := h.owner.Exec(ctx, sql, author.did); err != nil {
					h.t.Errorf("clean up: %v", err)
				}
			}
		}
		_, _ = h.owner.Exec(ctx,
			`DELETE FROM vetchium.admin_users WHERE admin_user_id = $1`, m.admin)
	})
	return m
}

// hide opens a case for the author's item and hides it.
func (m *moderator) hide(
	author account, targetType common.ModerationTargetType, key string,
) {
	m.h.t.Helper()
	did, err := dbvalue.ParseUUID(author.did)
	if err != nil {
		m.h.t.Fatal(err)
	}
	caseID, err := dbvalue.NewUUIDv7(m.h.server.CurrentTime())
	if err != nil {
		m.h.t.Fatal(err)
	}
	if err := shardtx.Run(m.h.ctx, m.h.app, authorNumber, func(tx pgx.Tx) error {
		_, err := sqlc.New(tx).OpenModerationCase(m.h.ctx,
			sqlc.OpenModerationCaseParams{
				CaseID: caseID, TargetType: string(targetType), TargetKey: key,
				OwnerDid: did, TenantID: "sgp", ActorAdminUserID: m.admin,
			})
		return err
	}); err != nil {
		m.h.t.Fatal(err)
	}
	reason := common.ModerationReasonCode("V201")
	text := common.ModerationAuthorText("Please be kind")
	if err := moderation.Decide(m.h.ctx, m.h.app, sqlc.New(m.h.app),
		moderation.Decision{
			CaseID: caseID, Version: 1, Action: moderationspec.ActionHide,
			ReasonCode: &reason, AuthorText: &text, AdminUserID: m.admin,
			Permissions: []string{string(adminauthz.ModerateContent)},
			TenantID:    "sgp",
		}); err != nil {
		m.h.t.Fatal(err)
	}
}

func labelled(label *common.ModerationLabel) bool {
	return label != nil && label.ReasonCode == "V201" &&
		label.AuthorText != nil && *label.AuthorText == "Please be kind" &&
		!label.DecidedAt.IsZero()
}

func TestHiddenContentIsReadOnlyByItsAuthorIntegration(t *testing.T) {
	h := newReadHarness(t)
	author := h.user("hub-silver-tier")
	reader := h.user("hub-silver-tier")
	owner := h.user("hub-silver-tier")
	authorHandle, ownerHandle := h.handle(author), h.handle(owner)
	h.handle(reader)
	for name, handler := range map[string]http.HandlerFunc{
		"new-post": posts.Create(h.server), "edit-post": posts.Edit(h.server),
		"set-replies": posts.SetReplies(h.server),
		"remove-post": posts.Remove(h.server),
		"tab":         posts.ListAuthorReplies(h.server),
		"replies":     posts.ListReplies(h.server),
		"edit-reply":  posts.EditReply(h.server),
		"drop-reply":  posts.RemoveReply(h.server),
	} {
		h.handler[name] = middleware.HubAuth(h.server)(handler)
	}
	m := newModerator(h, author)
	address := profilespec.ProfileAddress(authorHandle)

	var post postsspec.Post
	h.call(author, "new-post", h.key(),
		postsspec.CreatePostRequest{Body: "Secret post words"}, 201, &post)
	article := h.create(author, "Secret title").ArticleID
	h.autosave(author, article, 1, "Secret title", "Secret article words", "golang")
	h.save(author, article, 2)
	h.setSlug(author, article, "secret")
	h.publish(author, article, 2)

	// A reply of the author on another user's post.
	ownerPost, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	replyID, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	h.exec(`INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did, kind,
            body, country_shard_id)
        VALUES ($1, $2, 'post', 'Open words', $3)`, ownerPost, owner.did, authorNumber)
	h.exec(`INSERT INTO vetchium.hub_reply_texts (reply_id,
            author_hub_user_did, post_owner_hub_user_did, post_owner_handle,
            post_owner_country_shard_id, post_id, body, state, country_shard_id)
        VALUES ($1, $2, $3, $4, $5, $6, 'Secret reply words', 'live', $5)`,
		replyID, author.did, owner.did, ownerHandle, authorNumber, ownerPost)
	h.exec(`INSERT INTO vetchium.hub_post_replies (post_id, reply_id,
            author_hub_user_did, author_handle, author_country_shard_id, body,
            country_shard_id)
        VALUES ($1, $2, $3, $4, $5, 'Secret reply words', $5)`,
		ownerPost, replyID, author.did, authorHandle, authorNumber)

	m.hide(author, common.ModerationTargetPost, string(post.PostID))
	m.hide(author, common.ModerationTargetArticle, string(article))
	m.hide(author, common.ModerationTargetReply, replyID)

	// The author's own reads hold the words and the label (MOD-PST-006).
	var one postsspec.Post
	h.call(author, "post", "", postsspec.GetPostRequest{
		Owner: address, PostID: post.PostID,
	}, 200, &one)
	if one.Body != "Secret post words" || !labelled(one.Moderation) {
		t.Errorf("author's posts/get = %+v", one)
	}
	var list postsspec.ListPostsResponse
	h.call(author, "posts", "",
		postsspec.ListPostsRequest{Owner: address}, 200, &list)
	if len(list.Posts) != 2 || !labelled(list.Posts[0].Moderation) ||
		!labelled(list.Posts[1].Moderation) {
		t.Errorf("author's posts/list = %+v", list.Posts)
	}
	var full articlesspec.Article
	get := articlesspec.GetArticleRequest{Owner: address, Slug: "secret"}
	h.call(author, "get", "", get, 200, &full)
	if full.Body != "Secret article words" || !labelled(full.Post.Moderation) {
		t.Errorf("author's articles/get = %+v", full)
	}
	var mine articlesspec.MyArticle
	h.call(author, "get-mine", "",
		articlesspec.GetMyArticleRequest{ArticleID: article}, 200, &mine)
	var summaries articlesspec.ListMyArticlesResponse
	h.call(author, "list-mine", "",
		articlesspec.ListMyArticlesRequest{}, 200, &summaries)
	if !labelled(mine.Moderation) || len(summaries.Articles) != 1 ||
		!labelled(summaries.Articles[0].Moderation) {
		t.Errorf("author's get-mine %+v, list-mine %+v",
			mine.Moderation, summaries.Articles)
	}
	var tab postsspec.ListAuthorRepliesResponse
	h.call(author, "tab", "",
		postsspec.ListAuthorRepliesRequest{Owner: address}, 200, &tab)
	if len(tab.Replies) != 1 || tab.Replies[0].Body == nil ||
		!labelled(tab.Replies[0].Moderation) {
		t.Errorf("author's Replies tab = %+v", tab.Replies)
	}
	thread := postsspec.ListRepliesRequest{
		Owner:  profilespec.ProfileAddress(ownerHandle),
		PostID: postsspec.PostID(ownerPost),
	}
	var replies postsspec.ListRepliesResponse
	h.call(author, "replies", "", thread, 200, &replies)
	if len(replies.Replies) != 1 || !labelled(replies.Replies[0].Moderation) {
		t.Errorf("author's list-replies = %+v", replies.Replies)
	}

	// Nobody else gets a word or a label, in this region or another.
	for _, home := range []directoryspec.TenantID{"sgp", "deu"} {
		h.home, h.mesh.TenantID = home, string(home)
		for operation, body := range map[string]any{
			"post": postsspec.GetPostRequest{Owner: address, PostID: post.PostID},
			"get":  get,
		} {
			response := h.send(reader, operation, "", body)
			if response.Code != http.StatusNotFound ||
				strings.Contains(response.Body.String(), "Secret") {
				t.Errorf("%s at %s = %d %s",
					operation, home, response.Code, response.Body)
			}
		}
		for operation, body := range map[string]any{
			"posts": postsspec.ListPostsRequest{Owner: address},
			"tab":   postsspec.ListAuthorRepliesRequest{Owner: address},
		} {
			response := h.send(reader, operation, "", body)
			if strings.Contains(response.Body.String(), "Secret") ||
				strings.Contains(response.Body.String(), "moderation") {
				t.Errorf("%s at %s = %s", operation, home, response.Body)
			}
		}
	}
	h.home, h.mesh.TenantID = "sgp", "sgp"

	// get-many answers the author alone.
	references := []postsspec.MeshPostReference{}
	for _, id := range []postsspec.PostID{post.PostID, postsspec.PostID(article)} {
		references = append(references, postsspec.MeshPostReference{
			OwnerHubUserDID: hubspec.HubUserDID(author.did), PostID: id,
		})
	}
	for _, viewer := range []account{author, reader} {
		found, err := h.client.GetMany(h.ctx, postsspec.MeshGetManyPostsRequest{
			ViewerHubUserDID: hubspec.HubUserDID(viewer.did),
			ViewerHandle:     hubspec.HubHandle(h.handle(viewer)),
			Posts:            references,
		})
		if err != nil || found.Problem != nil {
			t.Fatalf("get-many = %+v, %v", found, err)
		}
		for _, result := range found.Results.Results {
			mine := viewer == author
			got := result.Status == postsspec.MeshPostFound &&
				labelled(result.Post.Moderation)
			if got != mine || (!mine && result.Status != postsspec.MeshPostNotFound) {
				t.Errorf("get-many, author %v = %+v", mine, result)
			}
		}
	}

	// While hidden, every write but removal is refused (MOD-PST-007).
	const hidden = "vetchium-problem-details/hub-content-hidden"
	h.refused(author, "edit-post", "", postsspec.EditPostRequest{
		PostID: post.PostID, Revision: 1, Body: "New words",
	}, 409, hidden)
	for _, id := range []postsspec.PostID{post.PostID, postsspec.PostID(article)} {
		h.refused(author, "set-replies", "", postsspec.SetPostRepliesRequest{
			PostID: id, AllowReplies: false,
		}, 409, hidden)
	}
	h.refused(author, "autosave", "", articlesspec.AutosaveArticleRequest{
		ArticleID: article, Revision: 2, Title: "x", Body: "y",
	}, 409, hidden)
	h.refused(author, "save-version", h.key(), articlesspec.SaveArticleVersionRequest{
		ArticleID: article, Revision: 2,
	}, 409, hidden)
	h.refused(author, "publish", "", articlesspec.PublishArticleRequest{
		ArticleID: article, Revision: 2,
	}, 409, hidden)
	h.refused(author, "unpublish", "", articlesspec.UnpublishArticleRequest{
		ArticleID: article,
	}, 409, hidden)
	h.refused(author, "set-slug", "", articlesspec.SetArticleSlugRequest{
		ArticleID: article, Slug: "other",
	}, 409, hidden)
	h.refused(author, "edit-reply", "", postsspec.EditReplyRequest{
		ReplyID: postsspec.PostID(replyID), Revision: 1, Body: "New words",
	}, 409, hidden)

	// The author removes what is hidden.
	h.call(author, "remove-post", "",
		postsspec.RemovePostRequest{PostID: post.PostID}, 204, nil)
	h.call(author, "delete", "",
		articlesspec.DeleteArticleRequest{ArticleID: article}, 204, nil)
	h.call(author, "drop-reply", "", postsspec.RemoveReplyRequest{
		ReplyID: postsspec.PostID(replyID),
	}, 204, nil)
	if got := h.count(`SELECT count(*) FROM vetchium.hub_posts
        WHERE author_hub_user_did = $1 AND state = 'removed'
            AND removed_at IS NOT NULL`, author.did); got != 2 {
		t.Errorf("removed posts = %d", got)
	}
	var none postsspec.ListAuthorRepliesResponse
	h.call(author, "tab", "",
		postsspec.ListAuthorRepliesRequest{Owner: address}, 200, &none)
	if len(none.Replies) != 0 {
		t.Errorf("tab after removal = %+v", none.Replies)
	}
}
