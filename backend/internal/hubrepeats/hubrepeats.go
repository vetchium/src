// Package hubrepeats is the federation side of Hub Repeats
// (agent-guides/posts.md, Repeats). The repeater's tenant holds the Repeat
// and enqueues an event; the original owner's tenant keeps the Repeat index
// and the repeat count.
package hubrepeats

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/events"
	"backend/internal/hubreplies"
)

// RegisterEvents adds the two Repeat event receivers to registry. Their
// origin is the repeater, so only the repeater's home tenant reports on a
// Repeat.
func RegisterEvents(registry *events.Registry) {
	registry.Register(federationspec.HubPostRepeatedKind, applyRepeated,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubPostRepeatedPayload) string {
				return string(p.RepeaterHubUserDID)
			}))
	registry.Register(federationspec.HubPostUnrepeatedKind, applyUnrepeated,
		events.PayloadOrigin(directoryspec.PrincipalHubUser,
			func(p *federationspec.HubPostUnrepeatedPayload) string {
				return string(p.RepeaterHubUserDID)
			}))
	// A repeated event delayed past an unrepeated one must not record the
	// Repeat again (PST-RPT-007).
	registry.ShareWatermark(federationspec.HubPostUnrepeatedKind,
		federationspec.HubPostRepeatedKind)
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

// applyRepeated records one Repeat under the original and counts it
// (PST-RPT-007). An original that is missing or not live, or whose owner now
// blocks a repeater other than the owner, records nothing.
func applyRepeated(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubPostRepeatedPayload
	if err := hubreplies.DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := hubreplies.CheckEvent(event, federationspec.AggregateHubPost,
		string(payload.RepeatPostID), payload.Validate()); err != nil {
		return err
	}
	repeater, err := dbvalue.ParseUUID(string(payload.RepeaterHubUserDID))
	if err != nil {
		return err
	}
	q := sqlc.New(tx)
	original, err := q.GetHubPostForQuote(ctx, string(payload.OriginalPostID))
	if isNoRows(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read repeated post: %w", err)
	}
	if original.AuthorHubUserDid != event.Destination.DID ||
		original.State != sqlc.VetchiumHubPostStateLive {
		return nil
	}
	if repeater != original.AuthorHubUserDid {
		blocked, err := q.HubUserBlockExists(ctx, sqlc.HubUserBlockExistsParams{
			BlockerHubUserDid: original.AuthorHubUserDid, BlockedHubUserDid: repeater,
		})
		if err != nil {
			return fmt.Errorf("read repeater block: %w", err)
		}
		if blocked {
			return nil
		}
	}
	inserted, err := q.InsertHubPostRepeat(ctx, sqlc.InsertHubPostRepeatParams{
		TargetPostID: string(payload.OriginalPostID), RepeaterHubUserDid: repeater,
		RepeaterHandle:         string(payload.RepeaterHandle),
		RepeaterCountryShardID: event.SourceCountryShardID,
		RepeatPostID:           string(payload.RepeatPostID),
	})
	if err != nil {
		return fmt.Errorf("insert repeat: %w", err)
	}
	if inserted == 1 {
		if err := q.InsertHubPostRepeatDelta(ctx, sqlc.InsertHubPostRepeatDeltaParams{
			PostID: string(payload.OriginalPostID), Delta: 1,
		}); err != nil {
			return fmt.Errorf("record repeat count: %w", err)
		}
	}
	return nil
}

// applyUnrepeated deletes the Repeat row and reduces the count when a row was
// deleted (PST-RPT-007). A row of another repeater stays.
func applyUnrepeated(ctx context.Context, tx pgx.Tx, event events.Event) error {
	var payload federationspec.HubPostUnrepeatedPayload
	if err := hubreplies.DecodeEvent(event, &payload); err != nil {
		return err
	}
	if err := hubreplies.CheckEvent(event, federationspec.AggregateHubPost,
		string(payload.RepeatPostID), payload.Validate()); err != nil {
		return err
	}
	repeater, err := dbvalue.ParseUUID(string(payload.RepeaterHubUserDID))
	if err != nil {
		return err
	}
	q := sqlc.New(tx)
	original, err := q.GetHubPostForQuote(ctx, string(payload.OriginalPostID))
	if isNoRows(err) || (err == nil &&
		original.AuthorHubUserDid != event.Destination.DID) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read repeated post: %w", err)
	}
	row, err := q.GetHubPostRepeat(ctx, sqlc.GetHubPostRepeatParams{
		TargetPostID: string(payload.OriginalPostID),
		RepeatPostID: string(payload.RepeatPostID),
	})
	if isNoRows(err) || (err == nil && row != repeater) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read repeat: %w", err)
	}
	deleted, err := q.DeleteHubPostRepeat(ctx, sqlc.DeleteHubPostRepeatParams{
		TargetPostID: string(payload.OriginalPostID),
		RepeatPostID: string(payload.RepeatPostID),
	})
	if err != nil {
		return fmt.Errorf("delete repeat: %w", err)
	}
	if deleted == 1 {
		if err := q.InsertHubPostRepeatDelta(ctx, sqlc.InsertHubPostRepeatDeltaParams{
			PostID: string(payload.OriginalPostID), Delta: -1,
		}); err != nil {
			return fmt.Errorf("record repeat count: %w", err)
		}
	}
	return nil
}

// Repeated is a Repeat whose original owner's tenant must count it. Version
// is the Repeat's version.
type Repeated struct {
	OriginalOwnerDID pgtype.UUID
	OriginalPostID   string
	RepeatPostID     string
	RepeaterDID      pgtype.UUID
	RepeaterHandle   string
	CreatedAt        time.Time
	Version          int64
}

// EnqueueRepeated enqueues hub-post-repeated to the original owner. Call it
// through the transaction that inserts the Repeat (PST-RPT-004).
func EnqueueRepeated(ctx context.Context, q sqlc.Querier, repeat Repeated) error {
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind: federationspec.HubPostRepeatedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: repeat.OriginalOwnerDID,
		},
		AggregateType:    federationspec.AggregateHubPost,
		AggregateID:      repeat.RepeatPostID,
		AggregateVersion: repeat.Version,
		Payload: federationspec.HubPostRepeatedPayload{
			OriginalPostID: hubposts.PostID(repeat.OriginalPostID),
			RepeatPostID:   hubposts.PostID(repeat.RepeatPostID),
			RepeaterHubUserDID: hub.HubUserDID(
				dbvalue.FormatUUID(repeat.RepeaterDID)),
			RepeaterHandle: hub.HubHandle(repeat.RepeaterHandle),
			CreatedAt:      repeat.CreatedAt.UTC(),
		},
	})
	return err
}

// Unrepeated is a removed Repeat whose original owner's tenant must drop its
// row. Version is the Repeat's version after the removal.
type Unrepeated struct {
	OriginalOwnerDID pgtype.UUID
	OriginalPostID   string
	RepeatPostID     string
	RepeaterDID      pgtype.UUID
	Version          int64
}

// EnqueueUnrepeated enqueues hub-post-unrepeated to the original owner. Call
// it through the transaction that removes the Repeat (PST-RPT-005).
func EnqueueUnrepeated(ctx context.Context, q sqlc.Querier, removal Unrepeated) error {
	_, err := events.Enqueue(ctx, q, events.Outgoing{
		Kind: federationspec.HubPostUnrepeatedKind,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: removal.OriginalOwnerDID,
		},
		AggregateType:    federationspec.AggregateHubPost,
		AggregateID:      removal.RepeatPostID,
		AggregateVersion: removal.Version,
		Payload: federationspec.HubPostUnrepeatedPayload{
			OriginalPostID: hubposts.PostID(removal.OriginalPostID),
			RepeatPostID:   hubposts.PostID(removal.RepeatPostID),
			RepeaterHubUserDID: hub.HubUserDID(
				dbvalue.FormatUUID(removal.RepeaterDID)),
		},
	})
	return err
}
