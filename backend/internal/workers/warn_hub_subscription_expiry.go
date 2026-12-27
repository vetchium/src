package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	subscriptionspec "github.com/vetchium/src/typespec/hub/subscriptions"

	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

const subscriptionExpiryBatchSize = 100

// subscriptionExpiryLeads is ordered from the tightest window outward. The
// worker picks the first (smallest) lead whose window is open and stops:
// once the shorter window has opened, the longer lead's own moment has
// already passed and must never fire alongside or after it. This is what
// turns a short-notice cancellation (scheduled with under a day left) into
// exactly one 1-day warning instead of also sending a stale 7-day one.
// ListHubUsersWithEndingSubscriptions names the same windows.
var subscriptionExpiryLeads = []struct {
	lead     sqlc.VetchiumHubSubscriptionNoticeLead
	duration time.Duration
	days     int
}{
	{sqlc.VetchiumHubSubscriptionNoticeLeadOneDay, 24 * time.Hour, 1},
	{sqlc.VetchiumHubSubscriptionNoticeLeadSevenDay, 7 * 24 * time.Hour, 7},
}

type subscriptionExpiryQueries interface {
	ListEndingHubSubscriptionShards(
		context.Context, pgtype.Timestamptz,
	) ([]int32, error)
	ListHubUsersWithEndingSubscriptions(
		context.Context, sqlc.ListHubUsersWithEndingSubscriptionsParams,
	) ([]sqlc.ListHubUsersWithEndingSubscriptionsRow, error)
	RecordHubSubscriptionExpiryNotice(
		context.Context, sqlc.RecordHubSubscriptionExpiryNoticeParams,
	) (bool, error)
}

// subscriptionExpiryPayload is the outbox payload for email.SubscriptionEnding,
// decrypted and decoded by deliverHubEmail.
type subscriptionExpiryPayload struct {
	DisplayName string    `json:"display_name"`
	ExpiresAt   time.Time `json:"expires_at"`
	LeadDays    int       `json:"lead_days"`
}

func (w *Worker) warnHubSubscriptionExpiry(ctx context.Context) error {
	now := time.Now
	if w.hubSubscriptionExpiryNow != nil {
		now = w.hubSubscriptionExpiryNow
	}
	// The database keeps microseconds.
	at := now().UTC().Truncate(time.Microsecond)

	numbers, err := w.subscriptionExpiryQueries.ListEndingHubSubscriptionShards(
		ctx, dbvalue.Timestamp(at))
	if err != nil {
		return fmt.Errorf("list country shards with ending subscriptions: %w", err)
	}
	// Each number is walked from its last row, so a renewal or a row that
	// fails is passed once in a run and the run ends.
	type cursor struct {
		periodEnd pgtype.Timestamptz
		did       pgtype.UUID
	}
	cursors := make(map[int32]cursor, len(numbers))
	var failures []error
	err = eachCountryShard(ctx, numbers, drainShards,
		func(number int32) (bool, error) {
			after, started := cursors[number]
			if !started {
				after = cursor{dbvalue.Timestamp(at), pgtype.UUID{Valid: true}}
			}
			rows, err := w.subscriptionExpiryQueries.ListHubUsersWithEndingSubscriptions(
				ctx, sqlc.ListHubUsersWithEndingSubscriptionsParams{
					CountryShardID:  number,
					At:              dbvalue.Timestamp(at),
					AfterPeriodEnd:  after.periodEnd,
					AfterHubUserDid: after.did,
					BatchSize:       subscriptionExpiryBatchSize,
				},
			)
			if err != nil {
				return false, fmt.Errorf("list ending Hub subscriptions: %w", err)
			}
			var failed []error
			for _, row := range rows {
				cursors[number] = cursor{row.SubscriptionPeriodEnd, row.HubUserDid}
				if err := w.warnOneHubSubscription(ctx, row, at); err != nil {
					failed = append(failed, err)
				}
			}
			if len(failed) > 0 {
				failures = append(failures, fmt.Errorf(
					"country shard %d: %d warnings failed, first: %w",
					number, len(failed), failed[0]))
			}
			return len(rows) >= subscriptionExpiryBatchSize, nil
		})
	return errors.Join(append(failures, err)...)
}

func (w *Worker) warnOneHubSubscription(
	ctx context.Context,
	row sqlc.ListHubUsersWithEndingSubscriptionsRow,
	at time.Time,
) error {
	current := subscriptionspec.Plan(row.HubPlanOid)
	scheduled := subscriptionspec.Plan(row.ScheduledHubPlanOid.String)
	// A scheduled change that holds or raises rank is a renewal (an interval
	// change or a same-plan reselection), not an ending entitlement.
	if subscriptionspec.Rank(scheduled) >= subscriptionspec.Rank(current) {
		return nil
	}

	periodEnd := row.SubscriptionPeriodEnd.Time
	remaining := periodEnd.Sub(at)
	var lead sqlc.VetchiumHubSubscriptionNoticeLead
	var leadDays int
	var due bool
	for _, candidate := range subscriptionExpiryLeads {
		if remaining <= candidate.duration {
			lead, leadDays, due = candidate.lead, candidate.days, true
			break
		}
	}
	if !due {
		return nil
	}

	payload, err := json.Marshal(subscriptionExpiryPayload{
		DisplayName: row.DisplayName,
		ExpiresAt:   periodEnd,
		LeadDays:    leadDays,
	})
	if err != nil {
		return err
	}
	key, err := w.hubEmailDelivery.Keys.Subkey(
		ctx, row.CountryShardID, "outbox",
	)
	if err != nil {
		return err
	}
	ciphertext, err := credentials.Encrypt(key, payload)
	if err != nil {
		return err
	}
	if err := w.subscriptionExpiryWrite(ctx, row.CountryShardID,
		func(q subscriptionExpiryQueries) error {
			_, err := q.RecordHubSubscriptionExpiryNotice(ctx,
				sqlc.RecordHubSubscriptionExpiryNoticeParams{
					HubUserDid:            row.HubUserDid,
					PeriodEnd:             row.SubscriptionPeriodEnd,
					LeadTime:              lead,
					RecipientEmailAddress: row.EmailAddress,
					PreferredLanguage:     row.PreferredLanguage,
					PayloadCiphertext:     ciphertext,
					TenantID:              w.tenantID,
					ScheduledHubPlanOid:   row.ScheduledHubPlanOid.String,
				})
			return err
		}); err != nil {
		return fmt.Errorf("record Hub subscription expiry notice: %w", err)
	}
	return nil
}
