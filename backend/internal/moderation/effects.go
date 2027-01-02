package moderation

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"

	"backend/internal/articles"
	"backend/internal/db/sqlc"
	"backend/internal/hubquotes"
	"backend/internal/hubreplies"
)

// postEffect hides, restores, or deletes a post, a quote post, or an Article
// (MOD-PST-001 to MOD-PST-003).
func postEffect(
	ctx context.Context, q *sqlc.Queries,
	target sqlc.LockModerationCaseByIDRow, d Decision,
) error {
	action := d.Action
	article := common.ModerationTargetType(target.TargetType) ==
		common.ModerationTargetArticle
	var published bool
	if article {
		// The lock of every write to an Article comes before its post's
		// (ART-VER-006).
		locked, err := q.LockHubArticle(ctx, sqlc.LockHubArticleParams{
			ArticleID: target.TargetKey, AuthorHubUserDid: target.OwnerDid,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrStateConflict
		}
		if err != nil {
			return fmt.Errorf("lock article: %w", err)
		}
		published = locked.State == sqlc.VetchiumHubArticleStatePublished
	}
	post, err := q.LockModerationPost(ctx, sqlc.LockModerationPostParams{
		PostID: target.TargetKey, OwnerDid: target.OwnerDid,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrStateConflict
	}
	if err != nil {
		return fmt.Errorf("lock post: %w", err)
	}
	switch action {
	case moderationspec.ActionHide:
		if post.State != sqlc.VetchiumHubPostStateLive &&
			(!article || post.State != sqlc.VetchiumHubPostStateUnpublished) {
			return ErrStateConflict
		}
		return setPostState(
			ctx, q, post.PostID, sqlc.VetchiumHubPostStateHidden)
	case moderationspec.ActionRestore:
		if post.State != sqlc.VetchiumHubPostStateHidden {
			return ErrStateConflict
		}
		state := sqlc.VetchiumHubPostStateLive
		if article && !published {
			state = sqlc.VetchiumHubPostStateUnpublished
		}
		return setPostState(ctx, q, post.PostID, state)
	case moderationspec.ActionDelete:
		if post.State != sqlc.VetchiumHubPostStateHidden {
			return ErrStateConflict
		}
		return deletePost(ctx, q, target, post, article)
	default:
		return fmt.Errorf("unknown content action %q", action)
	}
}

func setPostState(
	ctx context.Context, q *sqlc.Queries, postID string,
	state sqlc.VetchiumHubPostState,
) error {
	changed, err := q.SetModerationPostState(ctx,
		sqlc.SetModerationPostStateParams{State: state, PostID: postID})
	if err != nil {
		return fmt.Errorf("set post state: %w", err)
	}
	if changed != 1 {
		return errors.New("locked post not changed")
	}
	return nil
}

// deletePost takes the post down so post cleanup runs, and removes what hangs
// on it outside that cleanup.
func deletePost(
	ctx context.Context, q *sqlc.Queries,
	target sqlc.LockModerationCaseByIDRow, post sqlc.LockModerationPostRow,
	article bool,
) error {
	version, err := q.TakeDownModerationPost(ctx, post.PostID)
	if err != nil {
		return fmt.Errorf("take down post: %w", err)
	}
	if article {
		// The references end first, so that their images are marked unused
		// (ART-PUB-008).
		if err := articles.ReplaceImageRefs(
			ctx, q, target.OwnerDid, post.PostID); err != nil {
			return err
		}
		if _, err := q.DeleteModerationArticle(ctx,
			sqlc.DeleteModerationArticleParams{
				ArticleID: post.PostID, OwnerDid: target.OwnerDid,
			}); err != nil {
			return fmt.Errorf("delete article: %w", err)
		}
		return nil
	}
	if post.Kind == sqlc.VetchiumHubPostKindQuote &&
		post.QuoteTargetType.Valid &&
		post.QuoteTargetType.VetchiumHubQuoteTargetType ==
			sqlc.VetchiumHubQuoteTargetTypeTimelinePost {
		if err := hubquotes.EnqueueUnquoted(ctx, q, hubquotes.Unquoted{
			TargetOwnerDID: post.QuoteOwnerDid,
			TargetPostID:   post.QuoteTargetID.String,
			QuotePostID:    post.PostID,
			QuoterDID:      target.OwnerDid, Version: version,
		}); err != nil {
			return fmt.Errorf("enqueue unquote: %w", err)
		}
	}
	return nil
}

// replyEffect hides, restores, or deletes a reply and tells the post owner's
// tenant (MOD-PST-003, MOD-PST-004).
func replyEffect(
	ctx context.Context, q *sqlc.Queries,
	target sqlc.LockModerationCaseByIDRow, d Decision,
) error {
	action := d.Action
	reply, err := q.LockModerationReply(ctx, sqlc.LockModerationReplyParams{
		ReplyID: target.TargetKey, OwnerDid: target.OwnerDid,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrStateConflict
	}
	if err != nil {
		return fmt.Errorf("lock reply: %w", err)
	}
	from, to := sqlc.VetchiumHubReplyTextStateHidden,
		sqlc.VetchiumHubReplyTextStateLive
	if action == moderationspec.ActionHide {
		from, to = to, from
	}
	if reply.State != from {
		return ErrStateConflict
	}
	if action == moderationspec.ActionDelete {
		version, err := q.TakeDownModerationReply(ctx, reply.ReplyID)
		if err != nil {
			return fmt.Errorf("take down reply: %w", err)
		}
		return hubreplies.EnqueueRemoved(ctx, q, hubreplies.Removed{
			PostID: reply.PostID, ReplyID: reply.ReplyID,
			PostOwnerDID: reply.PostOwnerHubUserDid,
			AuthorDID:    target.OwnerDid, Version: version,
		})
	}
	version, err := q.SetModerationReplyState(ctx,
		sqlc.SetModerationReplyStateParams{State: to, ReplyID: reply.ReplyID})
	if err != nil {
		return fmt.Errorf("set reply state: %w", err)
	}
	return hubreplies.EnqueueModerated(ctx, q, hubreplies.Moderated{
		PostID: reply.PostID, ReplyID: reply.ReplyID,
		PostOwnerDID: reply.PostOwnerHubUserDid, AuthorDID: target.OwnerDid,
		Hidden: action == moderationspec.ActionHide, Version: version,
	})
}
