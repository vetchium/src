// Package hubreplies is the federation side of Hub post replies
// (agent-guides/posts.md, Replies). The replier's tenant prepares and settles
// the pending reply text; the post owner's tenant registers the reply in the
// post's structure and keeps the reply copy. Edits, removals, and post
// cleanup reach the other tenant as events.
package hubreplies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	hubspec "github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
)

const (
	// DailyLimit is the most replies of any state one user writes in a
	// rolling 24 hours (PST-RPL-001).
	DailyLimit = 500
	// Window is the rolling period of DailyLimit.
	Window = 24 * time.Hour
)

// Register adds the reply command and its Settle hook to registry.
func Register(registry *commands.Registry) {
	registry.Register(federationspec.HubPostReplyRegisterKind, handleRegister,
		Replier)
	registry.RegisterSettle(federationspec.HubPostReplyRegisterKind, settle)
}

// Replier is the initiator of hub-post-reply-register: the replier the
// payload names, who alone may write a reply in their own name.
func Replier(command commands.Command) (commands.Principal, bool) {
	var payload struct {
		ReplierHubUserDID string `json:"replier_hub_user_did"`
	}
	if json.Unmarshal(command.Payload, &payload) != nil {
		return commands.Principal{}, false
	}
	did, err := dbvalue.ParseUUID(payload.ReplierHubUserDID)
	if err != nil {
		return commands.Principal{}, false
	}
	return commands.Principal{Type: directoryspec.PrincipalHubUser, DID: did}, true
}

func validationFailed(fields ...string) commands.Result {
	details := problem.ValidationFailedError
	details.Fields = fields
	return commands.Rejected(details)
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// auditEvent is one audit record. It never holds words (PST-GEN-004).
type auditEvent struct {
	tenantID, action, replyID, source string
	actorDID, subjectDID              pgtype.UUID
	idempotencyKey                    string
	payload                           map[string]any
}

func writeAudit(ctx context.Context, q *sqlc.Queries, event auditEvent) error {
	payload := map[string]any{"schema_version": 1}
	for key, value := range event.payload {
		payload[key] = value
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	actorType, actorID := "hub_user", dbvalue.FormatUUID(event.actorDID)
	if !event.actorDID.Valid {
		actorType, actorID = "worker", "workers"
	}
	var key pgtype.Text
	if event.idempotencyKey != "" {
		key = dbvalue.Text(event.idempotencyKey)
	}
	if err := q.InsertHubPostAuditEvent(ctx, sqlc.InsertHubPostAuditEventParams{
		TenantID: event.tenantID, Action: event.action, EntityType: "hub_reply",
		EntityID: event.replyID, ActorType: actorType, ActorID: actorID,
		SubjectHubUserDid: event.subjectDID, Source: event.source,
		IdempotencyKey: key, Payload: encoded,
	}); err != nil {
		return fmt.Errorf("write audit event %s: %w", event.action, err)
	}
	return nil
}

// PostRef names the post a reply answers, as the replier's tenant resolved
// it. The owner's handle and number are routing hints only (PST-OWN-003).
type PostRef struct {
	OwnerDID            pgtype.UUID
	OwnerHandle         string
	OwnerCountryShardID int32
	PostID              string
}

// NewReply is what Prepare stores for a reply that is about to be sent.
type NewReply struct {
	ReplierDID    pgtype.UUID
	ReplyID       string
	Post          PostRef
	ParentReplyID *string
	// ParentAuthorDID is set exactly when ParentReplyID is (PST-RPL-016).
	ParentAuthorDID pgtype.UUID
	// ReplyToAuthorDID is the author of the sub-reply this reply answers,
	// for the same edit check (PST-RPL-017). Invalid when the reply answers
	// its parent.
	ReplyToAuthorDID pgtype.UUID
	Body             string
}

// Prepare returns the hook that stores the pending reply text in the
// transaction that creates the command operation (PST-RPL-001, PST-RPL-006).
// A replay of the same operation never runs it again. now fixes the start of
// the 24-hour count.
func Prepare(tenantID string, now time.Time, reply NewReply) commands.PrepareFunc {
	return func(
		ctx context.Context, tx pgx.Tx, operationID pgtype.UUID,
	) (*problem.Details, error) {
		q := sqlc.New(tx)
		var parent pgtype.Text
		if reply.ParentReplyID != nil {
			parent = dbvalue.Text(*reply.ParentReplyID)
		}
		// The statement counts the replier's replies and inserts below the
		// cap with no lock; parallel replies of one replier can overshoot it
		// by the number in flight (PST-RPL-001).
		inserted, err := q.InsertPendingHubReplyText(ctx, sqlc.InsertPendingHubReplyTextParams{
			ReplyID: reply.ReplyID, AuthorHubUserDid: reply.ReplierDID,
			PostOwnerHubUserDid:     reply.Post.OwnerDID,
			PostOwnerHandle:         reply.Post.OwnerHandle,
			PostOwnerCountryShardID: reply.Post.OwnerCountryShardID,
			PostID:                  reply.Post.PostID, ParentReplyID: parent,
			ParentAuthorHubUserDid:  reply.ParentAuthorDID,
			ReplyToAuthorHubUserDid: reply.ReplyToAuthorDID,
			OperationID:             operationID, Body: dbvalue.Text(reply.Body),
			Since: dbvalue.Timestamp(now.Add(-Window)), CapLimit: DailyLimit,
		})
		if err != nil {
			return nil, fmt.Errorf("insert pending reply text: %w", err)
		}
		if inserted == 0 {
			refusal := hubproblem.HubPostLimitReachedError
			return &refusal, nil
		}
		return nil, writeAudit(ctx, q, auditEvent{
			tenantID: tenantID, action: "hub.reply.created",
			replyID: reply.ReplyID, source: "hub-api",
			actorDID: reply.ReplierDID, subjectDID: reply.ReplierDID,
			idempotencyKey: dbvalue.FormatUUID(operationID),
			payload:        map[string]any{"has_parent": reply.ParentReplyID != nil},
		})
	}
}

// settle turns the pending reply text live on success and deletes it on a
// rejection or an abandon (PST-RPL-008). It changes no row in another state,
// and audits only when a row changed.
func settle(
	ctx context.Context, tx pgx.Tx, command commands.Command,
	operationID pgtype.UUID, outcome commands.Outcome,
) error {
	var payload federationspec.HubPostReplyRegisterPayload
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		return fmt.Errorf("decode reply payload: %w", err)
	}
	replier, err := dbvalue.ParseUUID(string(payload.ReplierHubUserDID))
	if err != nil {
		return fmt.Errorf("parse replier: %w", err)
	}
	q := sqlc.New(tx)
	var rows int64
	var action string
	switch outcome.State {
	case commands.StateSucceeded:
		var result federationspec.HubPostReplyRegisterResult
		if err := json.Unmarshal(outcome.Response.Body, &result); err != nil {
			return fmt.Errorf("decode reply result: %w", err)
		}
		rows, err = q.SettleHubReplyTextLive(ctx,
			sqlc.SettleHubReplyTextLiveParams{
				OnArticle: result.OnArticle, OperationID: operationID,
			})
		action = "hub.reply.settled"
	case commands.StateFailed, commands.StateUnavailable:
		rows, err = q.DeletePendingHubReplyText(ctx, operationID)
		action = "hub.reply.discarded"
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("settle pending reply text: %w", err)
	}
	if rows == 0 {
		return nil
	}
	return writeAudit(ctx, q, auditEvent{
		tenantID: command.SourceTenantID, action: action,
		replyID: string(payload.ReplyID), source: "hub-api",
		actorDID: replier, subjectDID: replier,
		idempotencyKey: dbvalue.FormatUUID(operationID),
	})
}

// postForeignKey is the constraint that rejects a reply to a post with no row.
const postForeignKey = "hub_post_replies_post_id_fkey"

// insertReply inserts the structure row, which the statement itself refuses
// while the post, or for a sub-reply the parent, is not live: a removal that
// commits after the receiver's reads then leaves a race window of one
// statement, shorter than the cleanup delay (PST-RPL-013). The refusal is the
// not-found answer to give, nil when the row was inserted or was already there.
// The savepoint covers a purge that deletes the post or the parent inside that
// window: the foreign key then rejects the row, which answers not found and
// leaves the transaction usable.
func insertReply(
	ctx context.Context, tx pgx.Tx, params sqlc.InsertHubPostReplyParams,
) (inserted int64, refused problem.Body, err error) {
	savepoint, err := tx.Begin(ctx)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = savepoint.Rollback(ctx) }()
	row, err := sqlc.New(savepoint).InsertHubPostReply(ctx, params)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		if pgErr.ConstraintName == postForeignKey {
			return 0, hubproblem.HubPostNotFoundError, nil
		}
		return 0, hubproblem.HubReplyNotFoundError, nil
	}
	if err != nil {
		return 0, nil, err
	}
	switch {
	case !row.PostLive:
		return 0, hubproblem.HubPostNotFoundError, nil
	case !row.ParentLive:
		return 0, hubproblem.HubReplyNotFoundError, nil
	}
	return row.Inserted, nil, savepoint.Commit(ctx)
}

// handleRegister runs at the post owner's tenant (PST-RPL-003, PST-RPL-007).
func handleRegister(
	ctx context.Context, tx pgx.Tx, command commands.Command,
) (commands.Result, error) {
	var payload federationspec.HubPostReplyRegisterPayload
	decoder := json.NewDecoder(bytes.NewReader(command.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil ||
		decoder.Decode(&struct{}{}) != io.EOF {
		return validationFailed("payload"), nil
	}
	if command.Authority.Type != directoryspec.PrincipalHubUser {
		return validationFailed("authority_principal_type"), nil
	}
	payload.Normalize()
	if fields := payload.Validate(); len(fields) > 0 {
		return validationFailed(fields...), nil
	}
	if command.AggregateID != string(payload.PostID) {
		return validationFailed("aggregate_id"), nil
	}
	replier, err := dbvalue.ParseUUID(string(payload.ReplierHubUserDID))
	if err != nil {
		return commands.Result{}, err
	}
	q := sqlc.New(tx)

	post, err := q.GetHubPostForReply(ctx, string(payload.PostID))
	if isNoRows(err) {
		return commands.Rejected(hubproblem.HubPostNotFoundError), nil
	}
	if err != nil {
		return commands.Result{}, fmt.Errorf("read post: %w", err)
	}
	switch {
	case post.AuthorHubUserDid != command.Authority.DID ||
		post.State != sqlc.VetchiumHubPostStateLive || !post.OwnerActive:
		return commands.Rejected(hubproblem.HubPostNotFoundError), nil
	case !post.AllowReplies && replier != post.AuthorHubUserDid:
		return commands.Rejected(hubproblem.HubPostRepliesClosedError), nil
	}
	blocked, err := q.HubUserBlockExists(ctx, sqlc.HubUserBlockExistsParams{
		BlockerHubUserDid: post.AuthorHubUserDid, BlockedHubUserDid: replier,
	})
	if err != nil {
		return commands.Result{}, fmt.Errorf("check owner block: %w", err)
	}
	if blocked {
		return commands.Rejected(hubproblem.HubPostReplyRefusedError), nil
	}

	var parent pgtype.Text
	if payload.ParentReplyID != nil {
		parentRow, err := q.GetHubPostReply(ctx, sqlc.GetHubPostReplyParams{
			PostID: string(payload.PostID), ReplyID: string(*payload.ParentReplyID),
		})
		if isNoRows(err) {
			return commands.Rejected(hubproblem.HubReplyNotFoundError), nil
		}
		if err != nil {
			return commands.Result{}, fmt.Errorf("read parent reply: %w", err)
		}
		if parentRow.State != sqlc.VetchiumHubPostReplyStateLive ||
			parentRow.HiddenByModeration || parentRow.AuthorSuspended {
			return commands.Rejected(hubproblem.HubReplyNotFoundError), nil
		}
		// A parent that is a sub-reply is refused (PST-RPL-002).
		if parentRow.ParentReplyID.Valid {
			return validationFailed("parent_reply_id"), nil
		}
		parent = dbvalue.Text(string(*payload.ParentReplyID))
	}

	// The target is a live sub-reply of the parent; its author's handle is
	// stored so a later change to the target changes nothing (PST-RPL-017).
	var replyTo, replyToHandle pgtype.Text
	if payload.ReplyToReplyID != nil {
		targetRow, err := q.GetHubPostReply(ctx, sqlc.GetHubPostReplyParams{
			PostID: string(payload.PostID), ReplyID: string(*payload.ReplyToReplyID),
		})
		if isNoRows(err) {
			return commands.Rejected(hubproblem.HubReplyNotFoundError), nil
		}
		if err != nil {
			return commands.Result{}, fmt.Errorf("read reply target: %w", err)
		}
		if targetRow.State != sqlc.VetchiumHubPostReplyStateLive ||
			targetRow.HiddenByModeration || targetRow.AuthorSuspended ||
			targetRow.ParentReplyID != parent {
			return commands.Rejected(hubproblem.HubReplyNotFoundError), nil
		}
		replyTo = dbvalue.Text(string(*payload.ReplyToReplyID))
		replyToHandle = dbvalue.Text(targetRow.AuthorHandle)
	}

	inserted, refused, err := insertReply(ctx, tx, sqlc.InsertHubPostReplyParams{
		PostID: string(payload.PostID), ReplyID: string(payload.ReplyID),
		ParentReplyID: parent, ReplyToReplyID: replyTo,
		ReplyToHandle: replyToHandle, AuthorHubUserDid: replier,
		AuthorHandle:         string(payload.ReplierHandle),
		AuthorCountryShardID: command.InitiatorCountryShardID,
		Body:                 dbvalue.Text(payload.Body),
	})
	if err != nil {
		return commands.Result{}, fmt.Errorf("insert reply: %w", err)
	}
	if refused != nil {
		return commands.Rejected(refused), nil
	}
	// A redelivered command inserts nothing and changes no count. The
	// count job applies the delta (PST-RPL-014).
	if inserted > 0 {
		var childDelta int32
		if parent.Valid {
			childDelta = 1
		}
		if err := q.InsertHubPostReplyDelta(ctx, sqlc.InsertHubPostReplyDeltaParams{
			PostID: string(payload.PostID), ParentReplyID: parent,
			ReplyDelta: 1, ChildDelta: childDelta, ChildRowDelta: childDelta,
		}); err != nil {
			return commands.Result{}, fmt.Errorf("record reply count: %w", err)
		}
		if err := writeAudit(ctx, q, auditEvent{
			tenantID: command.TenantID, action: "hub.post.reply-registered",
			replyID: string(payload.ReplyID), source: "federation-command",
			actorDID: replier, subjectDID: command.Authority.DID,
			idempotencyKey: dbvalue.FormatUUID(command.CommandID),
			payload: map[string]any{
				"post_id": string(payload.PostID), "has_parent": parent.Valid,
				"has_reply_target": replyTo.Valid,
			},
		}); err != nil {
			return commands.Result{}, err
		}
	}
	result := federationspec.HubPostReplyRegisterResult{
		ReplyID: payload.ReplyID, CreatedAt: payload.CreatedAt,
		OnArticle: post.Kind == sqlc.VetchiumHubPostKindArticle,
	}
	if replyToHandle.Valid {
		handle := hubspec.HubHandle(replyToHandle.String)
		result.ReplyToHandle = &handle
	}
	return commands.Succeeded(200, result), nil
}
