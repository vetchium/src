// Package hubfollows is the federation side of Hub follows and blocks
// (agent-guides/posts.md, Relationships, blocks, and mutes; Follows). The
// follower's tenant prepares and settles its relationship copy; the followed
// user's tenant is the authority for the follow and the block on one
// relationship row. Unfollows and block notices reach the other tenant as
// events.
package hubfollows

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/events"
)

const (
	// MaxFollowing is the most users one user follows, pending or not
	// (PST-FOL-004).
	MaxFollowing = 5000
	// DailyFollowLimit is the most follows one user sends in Window.
	DailyFollowLimit = 200
	// Window is the rolling period of DailyFollowLimit.
	Window = 24 * time.Hour
	// MaxFollowConflictRetries is how often the browser API repeats a follow
	// whose copy changed under it before it answers hub-follow-conflict
	// (PST-FOL-003).
	MaxFollowConflictRetries = 3
)

// MaxTimelineEntries is the most entries one Timeline keeps (PST-TL-005).
const MaxTimelineEntries = 1000

// AddTimelinePost inserts one Timeline entry for reader and then trims the
// Timeline to its newest MaxTimelineEntries (PST-TL-005). A repeat inserts
// nothing, and it replaces a repeat entry of the same post (PST-RPT-011). It
// runs in the caller's transaction.
func AddTimelinePost(
	ctx context.Context, q *sqlc.Queries, reader pgtype.UUID, author User,
	postID string, createdAt time.Time,
) error {
	inserted, err := q.InsertHubTimelineEntry(ctx, sqlc.InsertHubTimelineEntryParams{
		ReaderHubUserDid: reader, AuthorHubUserDid: author.DID,
		AuthorHandle: author.Handle, AuthorTenantID: author.TenantID,
		PostID: postID, EntryAt: dbvalue.Timestamp(createdAt),
	})
	if err != nil {
		return fmt.Errorf("insert timeline entry: %w", err)
	}
	if inserted == 0 {
		return nil
	}
	return trimTimeline(ctx, q, reader)
}

// AddTimelineRepeat inserts a repeat entry for reader: the original post of
// owner, shown at the Repeat's time with repeater named. An existing entry of
// either kind keeps the post as seen (PST-RPT-010).
func AddTimelineRepeat(
	ctx context.Context, q *sqlc.Queries, reader pgtype.UUID, repeater, owner User,
	originalPostID string, repeatedAt time.Time,
) error {
	inserted, err := q.InsertHubTimelineRepeatEntry(ctx,
		sqlc.InsertHubTimelineRepeatEntryParams{
			ReaderHubUserDid: reader, AuthorHubUserDid: owner.DID,
			AuthorHandle: owner.Handle, AuthorTenantID: owner.TenantID,
			PostID: originalPostID, EntryAt: dbvalue.Timestamp(repeatedAt),
			RepeaterHubUserDid: repeater.DID, RepeaterHandle: dbvalue.Text(repeater.Handle),
			RepeaterTenantID: dbvalue.Text(repeater.TenantID),
		})
	if err != nil {
		return fmt.Errorf("insert timeline repeat entry: %w", err)
	}
	if inserted == 0 {
		return nil
	}
	return trimTimeline(ctx, q, reader)
}

func trimTimeline(ctx context.Context, q *sqlc.Queries, reader pgtype.UUID) error {
	if _, err := q.TrimHubTimeline(ctx, sqlc.TrimHubTimelineParams{
		ReaderHubUserDid: reader, Keep: MaxTimelineEntries,
	}); err != nil {
		return fmt.Errorf("trim timeline: %w", err)
	}
	return nil
}

// insertBackfill stores the posts a follow answered as Timeline entries of
// reader for author, taking the author's handle and tenant from the reader's
// copy (PST-FOL-006).
func insertBackfill(
	ctx context.Context, q *sqlc.Queries, reader, author pgtype.UUID,
	posts []federationspec.HubFollowBackfillPost,
) error {
	if len(posts) == 0 {
		return nil
	}
	copyRow, err := q.GetHubRelationshipCopy(ctx, sqlc.GetHubRelationshipCopyParams{
		LocalHubUserDid: reader, RemoteHubUserDid: author,
	})
	if err != nil {
		return fmt.Errorf("read relationship copy: %w", err)
	}
	postIDs := make([]string, len(posts))
	createdAts := make([]pgtype.Timestamptz, len(posts))
	for index, post := range posts {
		postIDs[index] = string(post.PostID)
		createdAts[index] = dbvalue.Timestamp(post.CreatedAt)
	}
	if _, err := q.InsertHubTimelineEntries(ctx, sqlc.InsertHubTimelineEntriesParams{
		ReaderHubUserDid: reader, AuthorHubUserDid: author,
		AuthorHandle: copyRow.RemoteHandle, AuthorTenantID: copyRow.RemoteTenantID,
		PostIds: postIDs, EntryAts: createdAts,
	}); err != nil {
		return fmt.Errorf("insert timeline entries: %w", err)
	}
	return trimTimeline(ctx, q, reader)
}

// deleteTimelineEntries removes the entries of author from reader's Timeline
// (PST-TL-007).
func deleteTimelineEntries(
	ctx context.Context, q *sqlc.Queries, reader, author pgtype.UUID,
) error {
	if _, err := q.DeleteHubTimelineEntriesByAuthor(ctx,
		sqlc.DeleteHubTimelineEntriesByAuthorParams{
			ReaderHubUserDid: reader, AuthorHubUserDid: author,
		}); err != nil {
		return fmt.Errorf("delete timeline entries: %w", err)
	}
	return nil
}

// User names a Hub user as the acting tenant knows them. Handle and TenantID
// of a remote user are routing hints (federation.md).
type User struct {
	DID      pgtype.UUID
	Handle   string
	TenantID string
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func validationFailed(fields ...string) commands.Result {
	details := problem.ValidationFailedError
	details.Fields = fields
	return commands.Rejected(details)
}

// auditEvent is one audit record; it holds no words (PST-GEN-004).
type auditEvent struct {
	tenantID, action, entityID, source string
	actorDID, subjectDID               pgtype.UUID
	// actorType and actorID name a non-user actor such as the worker; both
	// empty means actorDID, a Hub user.
	actorType, actorID string
	idempotencyKey     string
	payload            map[string]any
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
	var key pgtype.Text
	if event.idempotencyKey != "" {
		key = dbvalue.Text(event.idempotencyKey)
	}
	actorType, actorID := "hub_user", dbvalue.FormatUUID(event.actorDID)
	if event.actorType != "" {
		actorType, actorID = event.actorType, event.actorID
	}
	if err := q.InsertHubPostAuditEvent(ctx, sqlc.InsertHubPostAuditEventParams{
		TenantID: event.tenantID, Action: event.action,
		EntityType: "hub_follow", EntityID: event.entityID,
		ActorType: actorType, ActorID: actorID,
		SubjectHubUserDid: event.subjectDID, Source: event.source,
		IdempotencyKey: key, Payload: encoded,
	}); err != nil {
		return fmt.Errorf("write audit event %s: %w", event.action, err)
	}
	return nil
}

// Register adds the follow command and its Settle hook to registry.
func Register(registry *commands.Registry) {
	registry.Register(federationspec.HubFollowSetKind, handleSet, Follower)
	registry.RegisterSettle(federationspec.HubFollowSetKind, settle)
}

// Follower is the initiator of hub-follow-set: the follower the payload
// names, who alone may follow in their own name.
func Follower(command commands.Command) (commands.Principal, bool) {
	var payload struct {
		FollowerHubUserDID string `json:"follower_hub_user_did"`
	}
	if json.Unmarshal(command.Payload, &payload) != nil {
		return commands.Principal{}, false
	}
	did, err := dbvalue.ParseUUID(payload.FollowerHubUserDID)
	if err != nil {
		return commands.Principal{}, false
	}
	return commands.Principal{Type: directoryspec.PrincipalHubUser, DID: did}, true
}

// lockUser serializes the relationship changes one user starts: follows,
// unfollows, blocks, unblocks, and mutes. Each takes the lock before any row
// lock, so two of one user's changes never hold the copy and the relationship
// row in opposite orders. A follow takes the copy first and the followee's
// relationship row second; a block takes them the other way round. The lock
// is advisory because a row lock on the follower's hub_users row would make
// two users who follow each other wait for each other's row. It also keeps
// the follow caps (PST-FOL-004) exact: the count and the insert run under it.
func lockUser(ctx context.Context, q *sqlc.Queries, did pgtype.UUID) error {
	if err := q.LockIdempotency(ctx, "hub-follow:"+dbvalue.FormatUUID(did)); err != nil {
		return fmt.Errorf("lock user relationship changes: %w", err)
	}
	return nil
}

// Payload is the replayable hub-follow-set payload for follower following
// followee with follow_seq seq.
func Payload(follower, followee User, seq int64) federationspec.HubFollowSetPayload {
	return federationspec.HubFollowSetPayload{
		FollowerHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(follower.DID)),
		FollowerHandle:     hub.HubHandle(follower.Handle),
		FollowerTenantID:   directoryspec.TenantID(follower.TenantID),
		FolloweeHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(followee.DID)),
		FollowSeq:          seq,
	}
}

// Prepare returns the hook that records a follow request in the transaction
// that creates the command operation (PST-FOL-003, PST-FOL-004). A replay of
// the same operation never runs it again. seq is the copy's follow_seq plus
// one, as the browser API read it; now fixes the start of the 24-hour count.
func Prepare(
	tenantID string, now time.Time, follower, followee User, seq int64,
) commands.PrepareFunc {
	return func(
		ctx context.Context, tx pgx.Tx, operationID pgtype.UUID,
	) (*problem.Details, error) {
		q := sqlc.New(tx)
		// One user's follows serialize here, so the caps and the insert agree.
		if err := lockUser(ctx, q, follower.DID); err != nil {
			return nil, err
		}
		active, err := q.HubUserIsActive(ctx, follower.DID)
		if err != nil {
			return nil, fmt.Errorf("read follower state: %w", err)
		}
		if !active {
			return nil, errors.New("follower is not active")
		}
		if err := q.EnsureHubRelationshipCopy(ctx, sqlc.EnsureHubRelationshipCopyParams{
			LocalHubUserDid: follower.DID, RemoteHubUserDid: followee.DID,
			RemoteHandle: followee.Handle, RemoteTenantID: followee.TenantID,
		}); err != nil {
			return nil, fmt.Errorf("ensure relationship copy: %w", err)
		}
		copyRow, err := q.LockHubRelationshipCopy(ctx, sqlc.LockHubRelationshipCopyParams{
			LocalHubUserDid: follower.DID, RemoteHubUserDid: followee.DID,
		})
		if err != nil {
			return nil, fmt.Errorf("lock relationship copy: %w", err)
		}
		// A second follow that overtook this one finds the copy settled in
		// its own transaction; it sends no command and logs no follow.
		if copyRow.FollowState == sqlc.VetchiumHubFollowStatePending ||
			copyRow.FollowState == sqlc.VetchiumHubFollowStateFollowing {
			return nil, commands.ErrNothingToSend
		}
		if copyRow.FollowSeq+1 != seq {
			refusal := hubproblem.HubFollowConflictError
			return &refusal, nil
		}
		blocked, err := q.HubUserBlockExists(ctx, sqlc.HubUserBlockExistsParams{
			BlockerHubUserDid: follower.DID, BlockedHubUserDid: followee.DID,
		})
		if err != nil {
			return nil, fmt.Errorf("check block of followee: %w", err)
		}
		if blocked {
			refusal := hubproblem.HubFollowBlockedByYouError
			return &refusal, nil
		}
		following, err := q.CountHubFollowing(ctx, follower.DID)
		if err != nil {
			return nil, fmt.Errorf("count following: %w", err)
		}
		sent, err := q.CountHubFollowLogSince(ctx, sqlc.CountHubFollowLogSinceParams{
			HubUserDid: follower.DID, Since: dbvalue.Timestamp(now.Add(-Window)),
		})
		if err != nil {
			return nil, fmt.Errorf("count recent follows: %w", err)
		}
		if following >= MaxFollowing || sent >= DailyFollowLimit {
			refusal := hubproblem.HubFollowLimitReachedError
			return &refusal, nil
		}
		operationKey := dbvalue.FormatUUID(operationID)
		// Following a muted user unmutes them (PST-FOL-004).
		if _, err := q.DeleteHubUserMute(ctx, sqlc.DeleteHubUserMuteParams{
			MuterHubUserDid: follower.DID, MutedHubUserDid: followee.DID,
			TenantID: tenantID, IdempotencyKey: dbvalue.Text(operationKey),
		}); err != nil {
			return nil, fmt.Errorf("delete mute: %w", err)
		}
		if err := q.SetHubRelationshipCopyFollow(ctx, sqlc.SetHubRelationshipCopyFollowParams{
			LocalHubUserDid: follower.DID, RemoteHubUserDid: followee.DID,
			FollowState: sqlc.VetchiumHubFollowStatePending, FollowSeq: seq,
			FollowedAt: dbvalue.Timestamp(now),
		}); err != nil {
			return nil, fmt.Errorf("set copy pending: %w", err)
		}
		if err := q.InsertHubFollowLog(ctx, follower.DID); err != nil {
			return nil, fmt.Errorf("insert follow log: %w", err)
		}
		return nil, writeAudit(ctx, q, auditEvent{
			tenantID: tenantID, action: "hub.follow.requested",
			entityID: dbvalue.FormatUUID(followee.DID), source: "hub-api",
			actorDID: follower.DID, subjectDID: follower.DID,
			idempotencyKey: operationKey,
			payload:        map[string]any{"follow_seq": seq},
		})
	}
}

// handleSet runs at the followed user's tenant (PST-FOL-005).
func handleSet(
	ctx context.Context, tx pgx.Tx, command commands.Command,
) (commands.Result, error) {
	var payload federationspec.HubFollowSetPayload
	decoder := json.NewDecoder(bytes.NewReader(command.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil ||
		decoder.Decode(&struct{}{}) != io.EOF {
		return validationFailed("payload"), nil
	}
	if command.Authority.Type != directoryspec.PrincipalHubUser {
		return validationFailed("authority_principal_type"), nil
	}
	if fields := payload.Validate(); len(fields) > 0 {
		return validationFailed(fields...), nil
	}
	follower, err := dbvalue.ParseUUID(string(payload.FollowerHubUserDID))
	if err != nil {
		return commands.Result{}, err
	}
	followee, err := dbvalue.ParseUUID(string(payload.FolloweeHubUserDID))
	if err != nil {
		return commands.Result{}, err
	}
	switch {
	case followee != command.Authority.DID || follower == followee:
		return validationFailed("followee_hub_user_did"), nil
	case command.AggregateID != string(payload.FollowerHubUserDID):
		return validationFailed("aggregate_id"), nil
	}
	q := sqlc.New(tx)
	row, err := q.LockHubRelationship(ctx, sqlc.LockHubRelationshipParams{
		LocalHubUserDid: followee, RemoteHubUserDid: follower,
	})
	if isNoRows(err) {
		// A first follow changes the row and audits below.
		if err := q.EnsureHubRelationship(ctx, sqlc.EnsureHubRelationshipParams{
			LocalHubUserDid: followee, RemoteHubUserDid: follower,
			RemoteHandle:   string(payload.FollowerHandle),
			RemoteTenantID: command.SourceTenantID,
		}); err != nil {
			return commands.Result{}, fmt.Errorf("ensure relationship: %w", err)
		}
		row, err = q.LockHubRelationship(ctx, sqlc.LockHubRelationshipParams{
			LocalHubUserDid: followee, RemoteHubUserDid: follower,
		})
	}
	if err != nil {
		return commands.Result{}, fmt.Errorf("lock relationship: %w", err)
	}
	if row.IsBlocked {
		return commands.Rejected(hubproblem.HubFollowRefusedError), nil
	}
	following := row.IsFollower
	followerSeq := row.FollowerSeq
	if payload.FollowSeq > row.FollowerSeq {
		set, err := q.SetHubFollower(ctx, sqlc.SetHubFollowerParams{
			LocalHubUserDid: followee, RemoteHubUserDid: follower,
			FollowerSeq: payload.FollowSeq, RemoteHandle: string(payload.FollowerHandle),
			RemoteTenantID: command.SourceTenantID,
		})
		if err != nil {
			return commands.Result{}, fmt.Errorf("set follower: %w", err)
		}
		if set.BecameFollower {
			if err := q.InsertHubFollowerDelta(ctx, sqlc.InsertHubFollowerDeltaParams{
				HubUserDid: followee, Delta: 1,
			}); err != nil {
				return commands.Result{}, fmt.Errorf("record follower count: %w", err)
			}
		}
		following = following || set.UpdatedRows > 0
		if set.UpdatedRows > 0 {
			followerSeq = payload.FollowSeq
		}
		if set.UpdatedRows > 0 {
			if err := writeAudit(ctx, q, auditEvent{
				tenantID: command.TenantID, action: "hub.follow.accepted",
				entityID: string(payload.FollowerHubUserDID), source: "federation-command",
				actorDID: follower, subjectDID: followee,
				idempotencyKey: dbvalue.FormatUUID(command.CommandID),
				payload:        map[string]any{"follow_seq": payload.FollowSeq},
			}); err != nil {
				return commands.Result{}, err
			}
		}
	}
	posts, err := q.ListHubLatestLivePosts(ctx, sqlc.ListHubLatestLivePostsParams{
		AuthorHubUserDid: followee, PageLimit: federationspec.MaxFollowBackfillPosts,
	})
	if err != nil {
		return commands.Result{}, fmt.Errorf("list latest posts: %w", err)
	}
	result := federationspec.HubFollowSetResult{
		Following: following, FollowerSeq: followerSeq,
		Posts: make([]federationspec.HubFollowBackfillPost, 0, len(posts)),
	}
	for _, post := range posts {
		result.Posts = append(result.Posts, federationspec.HubFollowBackfillPost{
			PostID: hubposts.PostID(post.PostID), CreatedAt: post.CreatedAt.Time,
		})
	}
	return commands.Succeeded(200, result), nil
}

// settle moves the pending copy to the answered state (PST-FOL-006). It
// changes no copy that already moved on, and audits only when a row changed.
func settle(
	ctx context.Context, tx pgx.Tx, command commands.Command,
	operationID pgtype.UUID, outcome commands.Outcome,
) error {
	var payload federationspec.HubFollowSetPayload
	if err := json.Unmarshal(command.Payload, &payload); err != nil {
		return fmt.Errorf("decode follow payload: %w", err)
	}
	follower, err := dbvalue.ParseUUID(string(payload.FollowerHubUserDID))
	if err != nil {
		return fmt.Errorf("parse follower: %w", err)
	}
	followee, err := dbvalue.ParseUUID(string(payload.FolloweeHubUserDID))
	if err != nil {
		return fmt.Errorf("parse followee: %w", err)
	}
	state := sqlc.VetchiumHubFollowStateNone
	// followerSeq is the authority's sequence for this follower. A copy that
	// lost its sequence (the reaper removed it) learns it here, so the next
	// follow and the unfollow after it are above it (PST-FOL-006).
	var followerSeq int64
	var result federationspec.HubFollowSetResult
	switch outcome.State {
	case commands.StateSucceeded:
		if err := json.Unmarshal(outcome.Response.Body, &result); err != nil {
			return fmt.Errorf("decode follow result: %w", err)
		}
		followerSeq = result.FollowerSeq
		if result.Following {
			state = sqlc.VetchiumHubFollowStateFollowing
		}
	case commands.StateFailed:
		var refusal struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(outcome.Response.Body, &refusal) == nil &&
			refusal.Type == hubproblem.HubFollowRefusedError.Type {
			state = sqlc.VetchiumHubFollowStateRejected
		}
	case commands.StateUnavailable:
	default:
		return nil
	}
	q := sqlc.New(tx)
	rows, err := q.SettleHubFollow(ctx, sqlc.SettleHubFollowParams{
		LocalHubUserDid: follower, RemoteHubUserDid: followee,
		FollowSeq: payload.FollowSeq, FollowState: state,
		FollowerSeq: followerSeq,
	})
	if err != nil {
		return fmt.Errorf("settle follow: %w", err)
	}
	if rows == 0 {
		return nil
	}
	if state == sqlc.VetchiumHubFollowStateFollowing {
		if err := insertBackfill(ctx, q, follower, followee, result.Posts); err != nil {
			return err
		}
	} else if err := deleteTimelineEntries(ctx, q, follower, followee); err != nil {
		// A post that arrived while the copy was pending (PST-TL-005) stays
		// away when the follow ends in none or rejected.
		return err
	}
	return writeAudit(ctx, q, auditEvent{
		tenantID: command.SourceTenantID, action: "hub.follow.settled",
		entityID: string(payload.FolloweeHubUserDID), source: "hub-api",
		actorDID: follower, subjectDID: follower,
		idempotencyKey: dbvalue.FormatUUID(operationID),
		payload:        map[string]any{"state": string(state)},
	})
}

// Unfollow ends follower's follow of followee in the caller's transaction
// (PST-FOL-007). It reports whether anything changed; a copy that is already
// none or rejected, or missing, changes nothing and audits nothing.
func Unfollow(
	ctx context.Context, q *sqlc.Queries, tenantID string, follower, followee pgtype.UUID,
) (bool, error) {
	if err := lockUser(ctx, q, follower); err != nil {
		return false, err
	}
	row, err := q.LockHubRelationshipCopy(ctx, sqlc.LockHubRelationshipCopyParams{
		LocalHubUserDid: follower, RemoteHubUserDid: followee,
	})
	if isNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock relationship copy: %w", err)
	}
	if row.FollowState != sqlc.VetchiumHubFollowStatePending &&
		row.FollowState != sqlc.VetchiumHubFollowStateFollowing {
		return false, nil
	}
	seq := row.FollowSeq + 1
	if err := q.SetHubRelationshipCopyFollow(ctx, sqlc.SetHubRelationshipCopyFollowParams{
		LocalHubUserDid: follower, RemoteHubUserDid: followee,
		FollowState: sqlc.VetchiumHubFollowStateNone, FollowSeq: seq,
	}); err != nil {
		return false, fmt.Errorf("set copy none: %w", err)
	}
	if err := announceUnfollow(ctx, q, follower, followee, seq); err != nil {
		return false, err
	}
	return true, writeAudit(ctx, q, auditEvent{
		tenantID: tenantID, action: "hub.follow.ended",
		entityID: dbvalue.FormatUUID(followee), source: "hub-api",
		actorDID: follower, subjectDID: follower,
		payload: map[string]any{"follow_seq": seq},
	})
}

// announceUnfollow deletes the followed user's Timeline entries and enqueues
// hub-follow-ended with version seq (PST-FOL-007).
func announceUnfollow(
	ctx context.Context, q *sqlc.Queries, follower, followee pgtype.UUID, seq int64,
) error {
	if err := deleteTimelineEntries(ctx, q, follower, followee); err != nil {
		return err
	}
	followerDID := dbvalue.FormatUUID(follower)
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind: federationspec.HubFollowEndedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: followee,
		},
		AggregateType: federationspec.AggregateHubFollow, AggregateID: followerDID,
		AggregateVersion: seq,
		Payload: federationspec.HubFollowEndedPayload{
			FollowerHubUserDID: hub.HubUserDID(followerDID),
			FolloweeHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(followee)),
			FollowSeq:          seq,
		},
	})
	return err
}

// PendingFollow names one copy that may be past its 30 days.
type PendingFollow struct{ Follower, Followee pgtype.UUID }

// ExpirePendingFollow ends a follow whose copy is still pending 30 days after
// the request, as an unfollow does, with an audit event of the worker
// (PST-FOL-014). It reports whether it changed the copy. It runs in the
// caller's transaction.
func ExpirePendingFollow(
	ctx context.Context, q *sqlc.Queries, tenantID string, pending PendingFollow,
) (bool, error) {
	seq, err := q.ExpirePendingHubFollow(ctx, sqlc.ExpirePendingHubFollowParams{
		LocalHubUserDid: pending.Follower, RemoteHubUserDid: pending.Followee,
	})
	if isNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("expire pending follow: %w", err)
	}
	if err := announceUnfollow(ctx, q, pending.Follower, pending.Followee, seq); err != nil {
		return false, err
	}
	return true, writeAudit(ctx, q, auditEvent{
		tenantID: tenantID, action: "hub.follow.expired",
		entityID: dbvalue.FormatUUID(pending.Followee), source: "workers",
		actorType: "worker", actorID: "workers",
		actorDID: pending.Follower, subjectDID: pending.Follower,
		payload: map[string]any{"follow_seq": seq},
	})
}

func enqueueRelationshipChanged(
	ctx context.Context, q *sqlc.Queries, tenantID string, owner, remote User,
	blocked bool, row sqlc.LockHubRelationshipRow, version int64,
) error {
	ownerDID := dbvalue.FormatUUID(owner.DID)
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind: federationspec.HubRelationshipChangedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: remote.DID,
		},
		AggregateType: federationspec.AggregateHubRelationship, AggregateID: ownerDID,
		AggregateVersion: version,
		Payload: federationspec.HubRelationshipChangedPayload{
			OwnerHubUserDID:  hub.HubUserDID(ownerDID),
			OwnerHandle:      hub.HubHandle(owner.Handle),
			OwnerTenantID:    directoryspec.TenantID(tenantID),
			RemoteHubUserDID: hub.HubUserDID(dbvalue.FormatUUID(remote.DID)),
			Blocked:          blocked,
			// The sequence the receiver converges on when this event
			// overtakes an older one (PST-REL-006).
			FollowerSeq: row.FollowerSeq,
		},
	})
	return err
}

// Block blocks blocked for blocker in the caller's transaction (PST-REL-005).
// It reports whether anything changed; a repeat block changes nothing.
// idempotencyKey names the request in the audit event; it may be empty.
func Block(
	ctx context.Context, q *sqlc.Queries, tenantID, idempotencyKey string,
	blocker, blocked User,
) (bool, error) {
	if err := lockUser(ctx, q, blocker.DID); err != nil {
		return false, err
	}
	if err := q.EnsureHubRelationship(ctx, sqlc.EnsureHubRelationshipParams{
		LocalHubUserDid: blocker.DID, RemoteHubUserDid: blocked.DID,
		RemoteHandle: blocked.Handle, RemoteTenantID: blocked.TenantID,
	}); err != nil {
		return false, fmt.Errorf("ensure relationship: %w", err)
	}
	locked, err := q.LockHubRelationship(ctx, sqlc.LockHubRelationshipParams{
		LocalHubUserDid: blocker.DID, RemoteHubUserDid: blocked.DID,
	})
	if err != nil {
		return false, fmt.Errorf("lock relationship: %w", err)
	}
	var key pgtype.Text
	if idempotencyKey != "" {
		key = dbvalue.Text(idempotencyKey)
	}
	row, err := q.InsertHubUserBlock(ctx, sqlc.InsertHubUserBlockParams{
		BlockerHubUserDid: blocker.DID, BlockedHubUserDid: blocked.DID,
		BlockedHandle: blocked.Handle, BlockedTenantID: blocked.TenantID,
		TenantID: tenantID, IdempotencyKey: key,
	})
	if err != nil {
		return false, fmt.Errorf("insert block: %w", err)
	}
	if row.InsertedRows == 0 {
		return false, nil
	}
	if row.WasFollower {
		if err := q.InsertHubFollowerDelta(ctx, sqlc.InsertHubFollowerDeltaParams{
			HubUserDid: blocker.DID, Delta: -1,
		}); err != nil {
			return false, fmt.Errorf("record follower count: %w", err)
		}
	}
	if err := enqueueRelationshipChanged(ctx, q, tenantID, blocker, blocked,
		true, locked, row.Version); err != nil {
		return false, err
	}
	if _, err := Unfollow(ctx, q, tenantID, blocker.DID, blocked.DID); err != nil {
		return false, err
	}
	return true, nil
}

// Unblock removes the block of blocked by blocker in the caller's
// transaction and restores no follow (PST-REL-007). It reports whether
// anything changed.
func Unblock(
	ctx context.Context, q *sqlc.Queries, tenantID, idempotencyKey string,
	blocker, blocked User,
) (bool, error) {
	if err := lockUser(ctx, q, blocker.DID); err != nil {
		return false, err
	}
	locked, err := q.LockHubRelationship(ctx, sqlc.LockHubRelationshipParams{
		LocalHubUserDid: blocker.DID, RemoteHubUserDid: blocked.DID,
	})
	if isNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("lock relationship: %w", err)
	}
	var key pgtype.Text
	if idempotencyKey != "" {
		key = dbvalue.Text(idempotencyKey)
	}
	row, err := q.DeleteHubUserBlock(ctx, sqlc.DeleteHubUserBlockParams{
		BlockerHubUserDid: blocker.DID, BlockedHubUserDid: blocked.DID,
		TenantID: tenantID, IdempotencyKey: key,
	})
	if err != nil {
		return false, fmt.Errorf("delete block: %w", err)
	}
	if row.DeletedRows == 0 {
		return false, nil
	}
	return true, enqueueRelationshipChanged(ctx, q, tenantID, blocker, blocked,
		false, locked, row.Version)
}

// Mute mutes muted for muter and ends muter's follow of muted in the
// caller's transaction (PST-REL-012). It reports whether the mute was new.
func Mute(
	ctx context.Context, q *sqlc.Queries, tenantID, idempotencyKey string,
	muter, muted User,
) (bool, error) {
	if err := lockUser(ctx, q, muter.DID); err != nil {
		return false, err
	}
	var key pgtype.Text
	if idempotencyKey != "" {
		key = dbvalue.Text(idempotencyKey)
	}
	row, err := q.InsertHubUserMute(ctx, sqlc.InsertHubUserMuteParams{
		MuterHubUserDid: muter.DID, MutedHubUserDid: muted.DID,
		MutedHandle: muted.Handle, MutedTenantID: muted.TenantID,
		TenantID: tenantID, IdempotencyKey: key,
	})
	if err != nil {
		return false, fmt.Errorf("insert mute: %w", err)
	}
	if _, err := Unfollow(ctx, q, tenantID, muter.DID, muted.DID); err != nil {
		return false, err
	}
	return row.InsertedRows > 0, nil
}
