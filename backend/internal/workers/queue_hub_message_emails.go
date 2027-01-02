package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/agencycontacts"
	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/email"
	"backend/internal/handlerauth"
	"backend/internal/shardtx"
)

const maxHubMessageNoticeBatchSize = 100

var noticeEmailKinds = map[string]email.Kind{
	agencycontacts.NoticeKindMessage:         email.AgencyMessageReceived,
	agencycontacts.NoticeKindRequest:         email.AgencyChatRequestReceived,
	agencycontacts.NoticeKindRequestAccepted: email.AgencyChatRequestAccepted,
}

// queueHubMessageEmails turns agency message and chat request notices
// (MKT-CNV-008, MKT-REQ-010) into outbox emails.
func (w *Worker) queueHubMessageEmails(ctx context.Context) error {
	numbers, err := sqlc.New(w.applicationDB).ListHubMessageNoticeShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with message notices: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxHubMessageNoticeBatchSize,
		func(number int32) (bool, error) {
			queued, err := queueHubMessageEmail(
				ctx, w.applicationDB, w.hubEmailDelivery, w.tenantID, number)
			if err != nil {
				return false, fmt.Errorf("queue Hub message email: %w", err)
			}
			return queued, nil
		})
}

// queueHubMessageEmail reports false once the queue is empty.
func queueHubMessageEmail(
	ctx context.Context, db *pgxpool.Pool, delivery *HubEmailDelivery,
	tenantID string, number int32,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, db, number)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	row, err := q.ClaimHubMessageNotice(ctx, number)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if row.HubUserState != sqlc.VetchiumHubUserStateActive {
		if err := q.AuditDroppedHubMessageNotice(ctx,
			sqlc.AuditDroppedHubMessageNoticeParams{
				TenantID:   tenantID,
				HubUserDid: dbvalue.FormatUUID(row.HubUserDid),
			}); err != nil {
			return false, err
		}
		return true, tx.Commit(ctx)
	}
	kind, ok := noticeEmailKinds[row.Kind]
	if !ok {
		return false, fmt.Errorf("unknown message notice kind %q", row.Kind)
	}
	country, err := delivery.dataCountry(number)
	if err != nil {
		return false, err
	}
	payload, err := json.Marshal(hubEmailPayload{
		DisplayName: row.DisplayName,
		AgencyName:  row.AgencyDisplayName,
		MessagesURL: handlerauth.EmailLink(
			delivery.PublicBaseURL, "/messages", country, delivery.Location, ""),
	})
	if err != nil {
		return false, err
	}
	key, err := delivery.Keys.Subkey(ctx, number, "outbox")
	if err != nil {
		return false, err
	}
	ciphertext, err := credentials.Encrypt(key, payload)
	if err != nil {
		return false, err
	}
	queued, err := q.QueueHubMessageEmail(ctx,
		sqlc.QueueHubMessageEmailParams{
			Kind:                  string(kind),
			RecipientEmailAddress: row.EmailAddress,
			PreferredLanguage:     row.PreferredLanguage,
			PayloadCiphertext:     ciphertext,
			TenantID:              tenantID,
			HubUserDid:            dbvalue.FormatUUID(row.HubUserDid),
		})
	if err != nil {
		return false, err
	}
	if queued != 1 {
		return false, fmt.Errorf("message email was not queued")
	}
	return true, tx.Commit(ctx)
}
