package hubreplies

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/events"
)

// RegisterEvents adds the reply and post removal event receivers to registry.
func RegisterEvents(registry *events.Registry) {
	// The origin of an event is the Hub user it reports on: only that user's
	// home tenant may send it (PST-RPL-015).
	registry.Register(federationspec.HubReplyEditedKind, applyEdited,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubReplyEditedPayload) string {
				return string(p.AuthorHubUserDID)
			}))
	registry.Register(federationspec.HubReplyRemovedKind, applyRemoved,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubReplyRemovedPayload) string {
				return string(p.AuthorHubUserDID)
			}))
	registry.Register(federationspec.HubReplyModeratedKind, applyModerated,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubReplyModeratedPayload) string {
				return string(p.AuthorHubUserDID)
			}))
	// An edit delayed past a removal must not bring the copy back, and an
	// event delayed past a later decision must not undo it (MOD-PST-004).
	registry.ShareWatermark(federationspec.HubReplyRemovedKind,
		federationspec.HubReplyEditedKind)
	registry.ShareWatermark(federationspec.HubReplyModeratedKind,
		federationspec.HubReplyEditedKind)
	registry.Register(federationspec.HubPostRemovedKind, applyPostRemoved,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubPostRemovedPayload) string {
				return string(p.OwnerHubUserDID)
			}))
}

// DecodeEvent is events.DecodePayload for the handlers of post events.
func DecodeEvent(event events.Event, target any) error {
	return events.DecodePayload(event, target)
}

// CheckEvent refuses an event for a destination, aggregate, or payload that
// does not fit its kind. id is the aggregate ID the payload must name.
func CheckEvent(
	event events.Event, aggregate federationspec.AggregateType, id string,
	fields []string,
) error {
	if event.Destination.Type != directoryspec.PrincipalHubUser ||
		event.AggregateType != aggregate {
		return fmt.Errorf("%s for %s %s", event.Kind,
			event.Destination.Type, event.AggregateType)
	}
	if len(fields) > 0 {
		return fmt.Errorf("invalid %s payload: %v", event.Kind, fields)
	}
	if event.AggregateID != id {
		return fmt.Errorf("%s aggregate %q does not match its payload",
			event.Kind, event.AggregateID)
	}
	return nil
}

// lockReply reads the post and locks the reply copy an author event names. ok is
// false when the event changes nothing: the post or the copy is gone, the
// destination does not own the post, or the reply is not the origin's.
func lockReply(
	ctx context.Context, q *sqlc.Queries, destination, author pgtype.UUID,
	postID, replyID string,
) (sqlc.VetchiumHubPostReply, bool, error) {
	post, err := q.GetHubPostForReply(ctx, postID)
	if isNoRows(err) {
		return sqlc.VetchiumHubPostReply{}, false, nil
	}
	if err != nil {
		return sqlc.VetchiumHubPostReply{}, false, fmt.Errorf("read post: %w", err)
	}
	if post.AuthorHubUserDid != destination {
		return sqlc.VetchiumHubPostReply{}, false, nil
	}
	reply, err := q.GetHubPostReplyForUpdate(ctx,
		sqlc.GetHubPostReplyForUpdateParams{PostID: postID, ReplyID: replyID})
	if isNoRows(err) {
		return sqlc.VetchiumHubPostReply{}, false, nil
	}
	if err != nil {
		return sqlc.VetchiumHubPostReply{}, false, fmt.Errorf("lock reply: %w", err)
	}
	return reply, reply.AuthorHubUserDid == author, nil
}

// applyEdited updates the reply copy (PST-RPL-010).
func applyEdited(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubReplyEditedPayload
	if err := DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := CheckEvent(event, federationspec.AggregateHubReply,
		string(payload.ReplyID), payload.Validate()); err != nil {
		return err
	}
	author, err := dbvalue.ParseUUID(string(payload.AuthorHubUserDID))
	if err != nil {
		return err
	}
	q := sqlc.New(tx)
	_, ok, err := lockReply(ctx, q, event.Destination.DID, author,
		string(payload.PostID), string(payload.ReplyID))
	if err != nil || !ok {
		return err
	}
	if _, err := q.UpdateHubPostReplyCopy(ctx, sqlc.UpdateHubPostReplyCopyParams{
		Body: dbvalue.Text(payload.Body), Revision: payload.Revision,
		PostID: string(payload.PostID), ReplyID: string(payload.ReplyID),
	}); err != nil {
		return fmt.Errorf("update reply copy: %w", err)
	}
	return nil
}

// applyModerated hides or restores the reply copy and keeps its words
// (MOD-PST-004). The count rule applies only to a reply that is otherwise live.
func applyModerated(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubReplyModeratedPayload
	if err := DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := CheckEvent(event, federationspec.AggregateHubReply,
		string(payload.ReplyID), payload.Validate()); err != nil {
		return err
	}
	author, err := dbvalue.ParseUUID(string(payload.AuthorHubUserDID))
	if err != nil {
		return err
	}
	q := sqlc.New(tx)
	reply, ok, err := lockReply(ctx, q, event.Destination.DID, author,
		string(payload.PostID), string(payload.ReplyID))
	if err != nil || !ok {
		return err
	}
	changed, err := q.SetHubPostReplyModeration(ctx,
		sqlc.SetHubPostReplyModerationParams{
			Hidden: payload.Hidden, PostID: string(payload.PostID),
			ReplyID: string(payload.ReplyID),
		})
	if err != nil {
		return fmt.Errorf("moderate reply copy: %w", err)
	}
	if changed == 0 || reply.State != sqlc.VetchiumHubPostReplyStateLive {
		return nil
	}
	delta := int32(1)
	if payload.Hidden {
		delta = -1
	}
	return recordCount(ctx, q, string(payload.PostID), reply.ParentReplyID, delta)
}

// recordCount records that one reply began or stopped being counted.
func recordCount(
	ctx context.Context, q *sqlc.Queries, postID string, parent pgtype.Text,
	delta int32,
) error {
	var childDelta int32
	if parent.Valid {
		childDelta = delta
	}
	if err := q.InsertHubPostReplyDelta(ctx, sqlc.InsertHubPostReplyDeltaParams{
		ReplyDelta: delta, PostID: postID,
		ChildDelta: childDelta, ParentReplyID: parent,
	}); err != nil {
		return fmt.Errorf("record reply count: %w", err)
	}
	return nil
}

// applyRemoved clears the reply copy and applies the count rule
// (PST-OWN-002, PST-RPL-014): only a reply that leaves live lowers a count, and
// a reply an administrator hid is not counted.
func applyRemoved(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubReplyRemovedPayload
	if err := DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := CheckEvent(event, federationspec.AggregateHubReply,
		string(payload.ReplyID), payload.Validate()); err != nil {
		return err
	}
	author, err := dbvalue.ParseUUID(string(payload.AuthorHubUserDID))
	if err != nil {
		return err
	}
	q := sqlc.New(tx)
	_, ok, err := lockReply(ctx, q, event.Destination.DID, author,
		string(payload.PostID), string(payload.ReplyID))
	if err != nil || !ok {
		return err
	}
	cleared, err := q.ClearHubPostReplyCopy(ctx, sqlc.ClearHubPostReplyCopyParams{
		PostID: string(payload.PostID), ReplyID: string(payload.ReplyID),
	})
	if isNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("clear reply copy: %w", err)
	}
	if cleared.OldState != sqlc.VetchiumHubPostReplyStateLive ||
		cleared.WasHidden {
		return nil
	}
	return recordCount(
		ctx, q, string(payload.PostID), cleared.ParentReplyID, -1)
}

// applyPostRemoved marks the destination author's pending and live replies on
// the removed post (PST-RPL-013).
func applyPostRemoved(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubPostRemovedPayload
	if err := DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := CheckEvent(event, federationspec.AggregateHubPost,
		string(payload.PostID), payload.Validate()); err != nil {
		return err
	}
	owner, err := dbvalue.ParseUUID(string(payload.OwnerHubUserDID))
	if err != nil {
		return err
	}
	if _, err := sqlc.New(tx).MarkHubRepliesPostRemoved(ctx,
		sqlc.MarkHubRepliesPostRemovedParams{
			AuthorHubUserDid: event.Destination.DID, PostOwnerHubUserDid: owner,
			PostID: string(payload.PostID),
		}); err != nil {
		return fmt.Errorf("mark replies post removed: %w", err)
	}
	return nil
}

// Edited is a reply edit the post owner's tenant must copy. Version is the
// reply text's version after the edit.
type Edited struct {
	PostID, ReplyID string
	PostOwnerDID    pgtype.UUID
	AuthorDID       pgtype.UUID
	Body            string
	Revision        int32
	Version         int64
}

// EnqueueEdited enqueues hub-reply-edited to the post owner. Call it through
// the transaction that commits the edit (PST-RPL-010).
func EnqueueEdited(ctx context.Context, q sqlc.Querier, edit Edited) error {
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind: federationspec.HubReplyEditedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: edit.PostOwnerDID,
		},
		AggregateType:    federationspec.AggregateHubReply,
		AggregateID:      edit.ReplyID,
		AggregateVersion: edit.Version,
		Payload: federationspec.HubReplyEditedPayload{
			PostID: hubposts.PostID(edit.PostID), ReplyID: hubposts.PostID(edit.ReplyID),
			Body: edit.Body, Revision: edit.Revision,
			AuthorHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(edit.AuthorDID)),
		},
	})
	return err
}

// Moderated is a hide or restore of a reply that the post owner's tenant must
// apply. Version is the reply text's version after the decision.
type Moderated struct {
	PostID, ReplyID string
	PostOwnerDID    pgtype.UUID
	AuthorDID       pgtype.UUID
	Hidden          bool
	Version         int64
}

// EnqueueModerated enqueues hub-reply-moderated to the post owner. Call it
// through the transaction that commits the decision (MOD-PST-004).
func EnqueueModerated(
	ctx context.Context, q sqlc.Querier, moderated Moderated,
) error {
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind: federationspec.HubReplyModeratedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: moderated.PostOwnerDID,
		},
		AggregateType:    federationspec.AggregateHubReply,
		AggregateID:      moderated.ReplyID,
		AggregateVersion: moderated.Version,
		Payload: federationspec.HubReplyModeratedPayload{
			PostID:  hubposts.PostID(moderated.PostID),
			ReplyID: hubposts.PostID(moderated.ReplyID),
			Hidden:  moderated.Hidden,
			AuthorHubUserDID: hub.HubUserDID(
				dbvalue.FormatUUID(moderated.AuthorDID)),
		},
	})
	return err
}

// Removed is a reply removal the post owner's tenant must apply. Version is
// the reply text's version after the removal.
type Removed struct {
	PostID, ReplyID string
	PostOwnerDID    pgtype.UUID
	AuthorDID       pgtype.UUID
	Version         int64
}

// EnqueueRemoved enqueues hub-reply-removed to the post owner. Call it
// through the transaction that commits the removal (PST-RPL-011).
func EnqueueRemoved(ctx context.Context, q sqlc.Querier, removal Removed) error {
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind: federationspec.HubReplyRemovedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: removal.PostOwnerDID,
		},
		AggregateType:    federationspec.AggregateHubReply,
		AggregateID:      removal.ReplyID,
		AggregateVersion: removal.Version,
		Payload: federationspec.HubReplyRemovedPayload{
			PostID: hubposts.PostID(removal.PostID), ReplyID: hubposts.PostID(removal.ReplyID),
			AuthorHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(removal.AuthorDID)),
		},
	})
	return err
}
