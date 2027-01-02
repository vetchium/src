package workers

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"

	"backend/internal/db/sqlc"
	"backend/internal/handlerauth"
	"backend/internal/moderation"
)

// noticeItem is how a notice names the item of its case (MOD-NTC-002): a link
// while the content is stored, else its date of publication. An Opening keeps
// its number in both cases. An account has neither.
type noticeItem struct {
	link          string
	publishedAt   time.Time
	openingNumber int32
}

// hubNoticeItem names a post, reply, or Article. A retention job can have
// removed the row, and then the notice names only the kind.
func (w *Worker) hubNoticeItem(
	ctx context.Context, q *sqlc.Queries, number int32,
	notice sqlc.ClaimModerationNoticeRow,
) (noticeItem, error) {
	var path string
	var publishedAt time.Time
	var gone bool
	var err error
	switch common.ModerationTargetType(notice.TargetType) {
	case common.ModerationTargetPost, common.ModerationTargetArticle:
		var post sqlc.GetModerationNoticePostRow
		// The post page of an Article goes on to the Article's own page.
		post, err = q.GetModerationNoticePost(ctx,
			sqlc.GetModerationNoticePostParams{
				PostID: notice.TargetKey, OwnerDid: notice.OwnerDid,
			})
		path = "/u/" + post.Handle + "/posts/" + notice.TargetKey
		if post.Unpublished {
			// Only its editor shows an unpublished Article (ART-PUB-005).
			path = "/articles/" + notice.TargetKey + "/edit"
		}
		publishedAt, gone = post.CreatedAt.Time, post.Gone
	case common.ModerationTargetReply:
		var reply sqlc.GetModerationNoticeReplyRow
		reply, err = q.GetModerationNoticeReply(ctx,
			sqlc.GetModerationNoticeReplyParams{
				ReplyID: notice.TargetKey, OwnerDid: notice.OwnerDid,
			})
		path = "/u/" + reply.PostOwnerHandle + "/posts/" + reply.PostID +
			"/replies/" + notice.TargetKey
		publishedAt, gone = reply.CreatedAt.Time, reply.Gone
	default:
		return noticeItem{}, nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return noticeItem{}, nil
	}
	if err != nil {
		return noticeItem{}, fmt.Errorf("read the item of a notice: %w", err)
	}
	if gone || deletes(notice) {
		return noticeItem{publishedAt: publishedAt}, nil
	}
	delivery := w.hubEmailDelivery
	country, err := delivery.dataCountry(number)
	if err != nil {
		return noticeItem{}, err
	}
	return noticeItem{link: handlerauth.EmailLink(
		delivery.PublicBaseURL, path, country, delivery.Location, "")}, nil
}

// orgNoticeItem names an Opening.
func (w *Worker) orgNoticeItem(
	ctx context.Context, q *sqlc.Queries, number int32,
	notice sqlc.ClaimModerationNoticeRow,
) (noticeItem, error) {
	if common.ModerationTargetType(notice.TargetType) !=
		common.ModerationTargetOpening {
		return noticeItem{}, nil
	}
	openingNumber, err := moderation.OpeningNumber(notice.TargetKey)
	if err != nil {
		return noticeItem{}, err
	}
	item := noticeItem{openingNumber: openingNumber}
	gone, err := q.GetModerationNoticeOpening(ctx,
		sqlc.GetModerationNoticeOpeningParams{
			OrgDid: notice.OwnerDid, OpeningNumber: openingNumber,
		})
	if errors.Is(err, pgx.ErrNoRows) {
		return item, nil
	}
	if err != nil {
		return noticeItem{}, fmt.Errorf("read the Opening of a notice: %w", err)
	}
	if gone || deletes(notice) {
		return item, nil
	}
	delivery := w.orgs.work.Email
	shard, err := dataCountry(delivery.Shards, number)
	if err != nil {
		return noticeItem{}, err
	}
	item.link = handlerauth.EmailLink(delivery.PublicBaseURL,
		"/openings/"+strconv.Itoa(int(openingNumber)),
		shard, delivery.Location, "")
	return item, nil
}

func deletes(notice sqlc.ClaimModerationNoticeRow) bool {
	return moderationspec.Action(notice.Action) == moderationspec.ActionDelete
}
