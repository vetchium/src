package workers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/vetchium/src/typespec/common"

	"backend/internal/credentials"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/orgs/orgmail"
	"backend/internal/shardtx"
)

const maxModerationNoticeBatchSize = 100

// queueModerationEmails turns the notices that decisions with notify wrote
// into outbox emails (MOD-NTC-001). Each notice commits on its own, with every
// email it owes.
func (w *Worker) queueModerationEmails(ctx context.Context) error {
	numbers, err := sqlc.New(w.applicationDB).ListModerationNoticeShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards with moderation notices: %w", err)
	}
	return eachCountryShard(ctx, numbers, maxModerationNoticeBatchSize,
		func(number int32) (bool, error) {
			queued, err := w.queueModerationNotice(ctx, number)
			if err != nil {
				return false, fmt.Errorf("queue moderation email: %w", err)
			}
			return queued, nil
		})
}

// queueModerationNotice reports false once the queue is empty.
func (w *Worker) queueModerationNotice(
	ctx context.Context, number int32,
) (bool, error) {
	tx, err := shardtx.Begin(ctx, w.applicationDB, number)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := sqlc.New(tx)
	notice, err := q.ClaimModerationNotice(ctx, number)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var emails int
	switch common.ModerationTargetType(notice.TargetType) {
	case common.ModerationTargetOpening, common.ModerationTargetOrg:
		emails, err = w.queueOrgModerationEmails(ctx, q, number, notice)
	default:
		emails, err = w.queueHubModerationEmail(ctx, q, number, notice)
	}
	if err != nil {
		return false, err
	}
	action := "moderation.notice.queued"
	if emails == 0 {
		action = "moderation.notice.dropped"
	}
	if err := q.AuditModerationNotice(ctx, sqlc.AuditModerationNoticeParams{
		TenantID: w.tenantID, Action: action,
		DecisionID: dbvalue.FormatUUID(notice.DecisionID),
		Emails:     int32(emails),
	}); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// queueHubModerationEmail answers how many emails it queued: none once the
// account is gone.
func (w *Worker) queueHubModerationEmail(
	ctx context.Context, q *sqlc.Queries, number int32,
	notice sqlc.ClaimModerationNoticeRow,
) (int, error) {
	recipient, err := q.GetModerationNoticeHubRecipient(ctx, notice.OwnerDid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	item, err := w.hubNoticeItem(ctx, q, number, notice)
	if err != nil {
		return 0, err
	}
	payload, err := json.Marshal(hubEmailPayload{
		ModerationItem: notice.TargetType, ModerationAction: notice.Action,
		ReasonCode:    notice.ReasonCode.String,
		AuthorText:    notice.AuthorText.String,
		ModerationURL: item.link, PublishedAt: item.publishedAt,
	})
	if err != nil {
		return 0, err
	}
	key, err := w.hubEmailDelivery.Keys.Subkey(ctx, number, "outbox")
	if err != nil {
		return 0, err
	}
	ciphertext, err := credentials.Encrypt(key, payload)
	if err != nil {
		return 0, err
	}
	queued, err := q.QueueModerationHubEmail(ctx,
		sqlc.QueueModerationHubEmailParams{
			RecipientEmailAddress: recipient.EmailAddress,
			PreferredLanguage:     recipient.PreferredLanguage,
			PayloadCiphertext:     ciphertext,
		})
	if err != nil {
		return 0, err
	}
	if queued != 1 {
		return 0, fmt.Errorf("moderation email was not queued")
	}
	return 1, nil
}

// queueOrgModerationEmails queues one email for each active superadmin.
func (w *Worker) queueOrgModerationEmails(
	ctx context.Context, q *sqlc.Queries, number int32,
	notice sqlc.ClaimModerationNoticeRow,
) (int, error) {
	recipients, err := q.ListModerationNoticeOrgRecipients(ctx, notice.OwnerDid)
	if err != nil || len(recipients) == 0 {
		return 0, err
	}
	item, err := w.orgNoticeItem(ctx, q, number, notice)
	if err != nil {
		return 0, err
	}
	key, err := w.orgs.work.Email.Keys.Subkey(ctx, number, "outbox")
	if err != nil {
		return 0, err
	}
	ciphertext, err := orgmail.Encrypt(key, orgmail.Payload{
		Domain:         recipients[0].Domain,
		ModerationItem: notice.TargetType, ModerationAction: notice.Action,
		ReasonCode:    notice.ReasonCode.String,
		AuthorText:    notice.AuthorText.String,
		OpeningNumber: item.openingNumber, ActionURL: item.link,
	})
	if err != nil {
		return 0, err
	}
	for _, recipient := range recipients {
		queued, err := q.QueueModerationOrgEmail(ctx,
			sqlc.QueueModerationOrgEmailParams{
				RecipientEmailAddress: recipient.EmailAddress,
				PreferredLanguage:     recipient.PreferredLanguage,
				PayloadCiphertext:     ciphertext,
			})
		if err != nil {
			return 0, err
		}
		if queued != 1 {
			return 0, fmt.Errorf("moderation email was not queued")
		}
	}
	return len(recipients), nil
}
