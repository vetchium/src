package postread

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	hubspec "github.com/vetchium/src/typespec/hub"
	postsspec "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

var (
	// ErrPostNotFound reports a post that is not live, is not this owner's,
	// or whose owner this tenant does not home.
	ErrPostNotFound = errors.New("post not found")
	// ErrReplyNotFound reports a reply that is not in the post.
	ErrReplyNotFound = errors.New("reply not found")
)

// ShapeReply shapes one structure row for one viewer (PST-THR-003,
// PST-THR-004). ok is false when the page leaves the row out. A row the owner
// hid keeps its words for its author and for the post owner; a row an
// administrator hid keeps them only for its author (MOD-PST-005), and a row of
// a suspended author for nobody (MOD-USR-004).
func ShapeReply(
	postID string, owner, viewer pgtype.UUID, row sqlc.ListHubPostRepliesRow,
) (postsspec.MeshReply, bool) {
	reply := postsspec.Reply{
		ReplyID:      postsspec.PostID(row.ReplyID),
		PostID:       postsspec.PostID(postID),
		AuthorHandle: hubspec.HubHandle(row.AuthorHandle),
		ChildCount:   row.ChildCount,
		Revision:     row.Revision,
		Edited:       row.Revision > 1,
		CreatedAt:    row.CreatedAt.Time.UTC(),
	}
	if row.ParentReplyID.Valid {
		parent := postsspec.PostID(row.ParentReplyID.String)
		reply.ParentReplyID = &parent
	}
	if row.ReplyToHandle.Valid {
		handle := hubspec.HubHandle(row.ReplyToHandle.String)
		reply.ReplyToHandle = &handle
	}
	shown := row.Body.Valid && !row.AuthorSuspended &&
		(!row.HiddenByModeration || row.AuthorHubUserDid == viewer)
	switch {
	case row.State == sqlc.VetchiumHubPostReplyStateLive && shown:
		reply.State = postsspec.ThreadReplyLive
	case row.State == sqlc.VetchiumHubPostReplyStateHiddenByOwner && shown &&
		(row.AuthorHubUserDid == viewer || owner == viewer):
		reply.State = postsspec.ThreadReplyHidden
	case row.ChildRowCount > 0:
		// A placeholder holds no words, so it holds no edit state either.
		reply.State = postsspec.ThreadReplyPlaceholder
		reply.Revision, reply.Edited = 1, false
		return postsspec.MeshReply{
			Reply:            reply,
			AuthorHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(row.AuthorHubUserDid)),
		}, true
	default:
		return postsspec.MeshReply{}, false
	}
	body := row.Body.String
	reply.Body = &body
	return postsspec.MeshReply{
		Reply:            reply,
		AuthorHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(row.AuthorHubUserDid)),
	}, true
}

// livePost holds the answer to the question: is this a live post of this
// owner in this tenant, or a hidden one that viewer owns?
func (r Reader) livePost(
	ctx context.Context, viewer, owner pgtype.UUID, postID string,
) error {
	rows, err := r.Queries.GetHubPostsByIDs(ctx, sqlc.GetHubPostsByIDsParams{
		AuthorHubUserDid: owner, PostIds: []string{postID},
		IncludeHidden: viewer == owner,
	})
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return ErrPostNotFound
	}
	return nil
}

// Thread reads one page of replies of a live post of an owner this tenant
// homes, oldest first (PST-THR-002), or newest first (PST-THR-011). The page
// starts after key, or at the reply from (PST-THR-009), which must be in the
// same list; otherwise it returns ErrReplyNotFound. A top-level page carries
// the first subReplyLimit sub-replies of each reply: the oldest, or with
// newestFirst the newest, in the order of the list (PST-THR-013). A row the
// viewer may not see is left out, so a page can be short; the next key follows
// the last row read.
func (r Reader) Thread(
	ctx context.Context, owner pgtype.UUID, postID string,
	parent, from *postsspec.PostID, viewer pgtype.UUID,
	newestFirst bool, key *common.PaginationKey, limit, subReplyLimit int32,
) ([]postsspec.MeshReply, *common.PaginationKey, error) {
	params := sqlc.ListHubPostRepliesParams{PostID: postID, PageLimit: limit + 1}
	if parent != nil {
		params.ParentReplyID = pgtype.Text{String: string(*parent), Valid: true}
	}
	if key != nil {
		c, err := decodeKey(*key)
		if err != nil {
			return nil, nil, err
		}
		params.AfterCreatedAt = pgtype.Timestamptz{Time: c.At, Valid: true}
		params.AfterReplyID = pgtype.Text{String: c.PostID, Valid: true}
	}
	if err := r.livePost(ctx, viewer, owner, postID); err != nil {
		return nil, nil, err
	}
	if from != nil {
		start, err := r.Queries.GetHubPostReply(ctx, sqlc.GetHubPostReplyParams{
			PostID: postID, ReplyID: string(*from),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, ErrReplyNotFound
		}
		if err != nil {
			return nil, nil, err
		}
		if start.ParentReplyID != params.ParentReplyID {
			return nil, nil, ErrReplyNotFound
		}
		params.FromCreatedAt = start.CreatedAt
		params.FromReplyID = pgtype.Text{String: start.ReplyID, Valid: true}
	}
	rows, err := r.threadRows(ctx, params, newestFirst)
	if err != nil {
		return nil, nil, err
	}
	replies := []postsspec.MeshReply{}
	var next *common.PaginationKey
	for index, row := range rows {
		if index == int(limit) {
			last := rows[index-1]
			encoded, err := encodeKey(cursor{
				At: last.CreatedAt.Time.UTC(), PostID: last.ReplyID,
			})
			if err != nil {
				return nil, nil, err
			}
			next = &encoded
			break
		}
		if reply, ok := ShapeReply(postID, owner, viewer, row); ok {
			replies = append(replies, reply)
		}
	}
	if parent == nil && subReplyLimit > 0 {
		if err := r.attachSubReplies(
			ctx, owner, postID, viewer, newestFirst, subReplyLimit, replies); err != nil {
			return nil, nil, err
		}
	}
	return replies, next, nil
}

// attachSubReplies sets the first sub-replies of every top-level reply of the
// page, in the order of the list, read in one statement (PST-THR-013,
// PST-RD-002).
func (r Reader) attachSubReplies(
	ctx context.Context, owner pgtype.UUID, postID string, viewer pgtype.UUID,
	newestFirst bool, limit int32, replies []postsspec.MeshReply,
) error {
	if len(replies) == 0 {
		return nil
	}
	parentIDs := make([]string, len(replies))
	position := make(map[string]int, len(replies))
	for index, reply := range replies {
		parentIDs[index] = string(reply.ReplyID)
		position[parentIDs[index]] = index
	}
	rows, err := r.subReplyRows(
		ctx, owner, postID, viewer, newestFirst, limit, parentIDs)
	if err != nil {
		return err
	}
	for _, row := range rows {
		sub, ok := ShapeReply(postID, owner, viewer, row)
		if !ok {
			continue
		}
		index := position[row.ParentReplyID.String]
		replies[index].SubReplies = append(replies[index].SubReplies, sub)
	}
	return nil
}

func (r Reader) subReplyRows(
	ctx context.Context, owner pgtype.UUID, postID string, viewer pgtype.UUID,
	newestFirst bool, limit int32, parentIDs []string,
) ([]sqlc.ListHubPostRepliesRow, error) {
	if !newestFirst {
		oldest, err := r.Queries.ListHubPostSubReplies(ctx,
			sqlc.ListHubPostSubRepliesParams{
				PostID: postID, ParentReplyIds: parentIDs,
				ViewerHubUserDid: viewer, OwnerHubUserDid: owner,
				PerParent: limit,
			})
		if err != nil {
			return nil, err
		}
		rows := make([]sqlc.ListHubPostRepliesRow, len(oldest))
		for index, row := range oldest {
			rows[index] = sqlc.ListHubPostRepliesRow(row)
		}
		return rows, nil
	}
	newest, err := r.Queries.ListHubPostNewestSubReplies(ctx,
		sqlc.ListHubPostNewestSubRepliesParams{
			PostID: postID, ParentReplyIds: parentIDs,
			ViewerHubUserDid: viewer, OwnerHubUserDid: owner, PerParent: limit,
		})
	if err != nil {
		return nil, err
	}
	rows := make([]sqlc.ListHubPostRepliesRow, len(newest))
	for index, row := range newest {
		rows[index] = sqlc.ListHubPostRepliesRow(row)
	}
	return rows, nil
}

func (r Reader) threadRows(
	ctx context.Context, params sqlc.ListHubPostRepliesParams, newestFirst bool,
) ([]sqlc.ListHubPostRepliesRow, error) {
	if !newestFirst {
		return r.Queries.ListHubPostReplies(ctx, params)
	}
	newest, err := r.Queries.ListHubPostRepliesNewestFirst(ctx,
		sqlc.ListHubPostRepliesNewestFirstParams{
			PostID: params.PostID, ParentReplyID: params.ParentReplyID,
			AfterCreatedAt: params.AfterCreatedAt,
			AfterReplyID:   params.AfterReplyID, PageLimit: params.PageLimit,
		})
	if err != nil {
		return nil, err
	}
	rows := make([]sqlc.ListHubPostRepliesRow, len(newest))
	for index, row := range newest {
		rows[index] = sqlc.ListHubPostRepliesRow(row)
	}
	return rows, nil
}

func threadState(state sqlc.VetchiumHubPostReplyState) postsspec.ThreadReplyState {
	switch state {
	case sqlc.VetchiumHubPostReplyStateLive:
		return postsspec.ThreadReplyLive
	case sqlc.VetchiumHubPostReplyStateHiddenByOwner:
		return postsspec.ThreadReplyHidden
	default:
		return postsspec.ThreadReplyPlaceholder
	}
}

// Reply reads who wrote one reply of a live post of an owner this tenant
// homes (PST-RPL-004). It holds no words.
func (r Reader) Reply(
	ctx context.Context, owner pgtype.UUID, postID, replyID string,
) (postsspec.MeshGetReplyResponse, error) {
	// Nobody replies to, reports, or quotes a hidden post through this read.
	if err := r.livePost(ctx, pgtype.UUID{}, owner, postID); err != nil {
		return postsspec.MeshGetReplyResponse{}, err
	}
	row, err := r.Queries.GetHubPostReply(ctx, sqlc.GetHubPostReplyParams{
		PostID: postID, ReplyID: replyID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return postsspec.MeshGetReplyResponse{}, ErrReplyNotFound
	}
	if err != nil {
		return postsspec.MeshGetReplyResponse{}, err
	}
	response := postsspec.MeshGetReplyResponse{
		ReplyID: postsspec.PostID(row.ReplyID), PostID: postsspec.PostID(postID),
		AuthorHubUserDID: hubspec.HubUserDID(dbvalue.FormatUUID(row.AuthorHubUserDid)),
		AuthorCountryShardID: directoryspec.CountryShardID(
			row.AuthorCountryShardID),
		AuthorHandle: hubspec.HubHandle(row.AuthorHandle),
		State:        threadState(row.State),
	}
	// A reply an administrator hid, or of a suspended author, takes no answer
	// and no report.
	if row.HiddenByModeration || row.AuthorSuspended {
		response.State = postsspec.ThreadReplyPlaceholder
	}
	if row.ParentReplyID.Valid {
		parent := postsspec.PostID(row.ParentReplyID.String)
		response.ParentReplyID = &parent
	}
	return response, nil
}

// AuthorReplies reads one page of the replies of an author this tenant
// homes, newest first (PST-TAB-001). The author as viewer also gets the hidden
// ones, with their label (MOD-PST-006). It returns pgx.ErrNoRows when the
// tenant does not home the author. A removed post leaves the item without
// words (PST-TAB-003).
func (r Reader) AuthorReplies(
	ctx context.Context, viewer, author pgtype.UUID,
	key *common.PaginationKey, limit int32,
) ([]postsspec.AuthorReply, *common.PaginationKey, error) {
	params := sqlc.ListHubReplyTextsByAuthorParams{
		AuthorHubUserDid: author, PageLimit: limit + 1,
		IncludeHidden: viewer == author,
	}
	if key != nil {
		c, err := decodeKey(*key)
		if err != nil {
			return nil, nil, err
		}
		params.BeforeCreatedAt = pgtype.Timestamptz{Time: c.At, Valid: true}
		params.BeforeReplyID = pgtype.Text{String: c.PostID, Valid: true}
	}
	if _, err := r.Queries.GetHubCardByDID(ctx, author); err != nil {
		return nil, nil, err
	}
	rows, err := r.Queries.ListHubReplyTextsByAuthor(ctx, params)
	if err != nil {
		return nil, nil, err
	}
	replies := []postsspec.AuthorReply{}
	var next *common.PaginationKey
	hidden := []string{}
	for index, row := range rows {
		if index == int(limit) {
			last := rows[index-1]
			encoded, err := encodeKey(cursor{
				At: last.CreatedAt.Time.UTC(), PostID: last.ReplyID,
			})
			if err != nil {
				return nil, nil, err
			}
			next = &encoded
			break
		}
		if row.State == sqlc.VetchiumHubReplyTextStateHidden {
			hidden = append(hidden, row.ReplyID)
		}
		replies = append(replies, authorReply(row))
	}
	labels, err := Labels(
		ctx, r.Queries, author, hidden, common.ModerationTargetReply)
	if err != nil {
		return nil, nil, err
	}
	for index := range replies {
		replies[index].Moderation = labels[string(replies[index].ReplyID)]
	}
	return replies, next, nil
}

func authorReply(row sqlc.ListHubReplyTextsByAuthorRow) postsspec.AuthorReply {
	item := postsspec.AuthorReply{
		ReplyID: postsspec.PostID(row.ReplyID), PostID: postsspec.PostID(row.PostID),
		PostOwnerHandle: hubspec.HubHandle(row.PostOwnerHandle),
		State:           postsspec.AuthorReplyPostRemoved,
		Edited:          row.Revision > 1,
		CreatedAt:       row.CreatedAt.Time.UTC(),
	}
	// A hidden row is listed only for its author, who reads it as before.
	if row.State == sqlc.VetchiumHubReplyTextStateLive ||
		row.State == sqlc.VetchiumHubReplyTextStateHidden {
		item.State = postsspec.AuthorReplyLive
		body := row.Body.String
		item.Body = &body
	}
	return item
}
