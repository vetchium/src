// Package moderation is what the tenant that owns a target does with it
// (agent-guides/moderation.md): it finds what a Hub user can report and stores
// reports and their cases.
package moderation

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	hubmoderation "github.com/vetchium/src/typespec/hub/moderation"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

// ErrTargetNotFound reports a target that is missing or not visible.
var ErrTargetNotFound = errors.New("moderation target not found")

// Target is one item or account, as its case names it.
type Target struct {
	Type common.ModerationTargetType
	// Key is the post or reply ID, OpeningKey, or the account's DID.
	Key      string
	OwnerDID pgtype.UUID
	// CountryShardID is the owner's number, which the case takes.
	CountryShardID int32
}

// OpeningKey is the case key of an Opening, whose number is unique only in
// its Org.
func OpeningKey(orgDID pgtype.UUID, number int32) string {
	return dbvalue.FormatUUID(orgDID) + ":" + strconv.Itoa(int(number))
}

// OpeningNumber reads the number back from an OpeningKey.
func OpeningNumber(key string) (int32, error) {
	_, text, ok := strings.Cut(key, ":")
	number, err := strconv.ParseInt(text, 10, 32)
	if !ok || err != nil {
		return 0, fmt.Errorf("malformed Opening key %q", key)
	}
	return int32(number), nil
}

// FindReportable finds the valid, normalized target among what owner owns in
// this tenant, and only while others can read it (MOD-REP-001). The post
// owner's address of the target is not read: a reply belongs to its author.
func FindReportable(
	ctx context.Context, q *sqlc.Queries, owner pgtype.UUID,
	target hubmoderation.ReportTarget,
) (Target, error) {
	found := Target{Type: target.Type, OwnerDID: owner}
	var err error
	switch target.Type {
	case common.ModerationTargetPost, common.ModerationTargetArticle:
		found.Key = string(*target.PostID)
		found.CountryShardID, err = q.FindReportablePost(ctx,
			sqlc.FindReportablePostParams{
				PostID: found.Key, OwnerDid: owner,
				Article: target.Type == common.ModerationTargetArticle,
			})
	case common.ModerationTargetReply:
		found.Key = string(*target.ReplyID)
		found.CountryShardID, err = q.FindReportableReply(ctx,
			sqlc.FindReportableReplyParams{
				ReplyID: found.Key, PostID: string(*target.PostID),
				OwnerDid: owner,
			})
	case common.ModerationTargetOpening:
		number := int32(*target.OpeningNumber)
		found.Key = OpeningKey(owner, number)
		found.CountryShardID, err = q.FindReportableOpening(ctx,
			sqlc.FindReportableOpeningParams{
				OwnerDid: owner, OpeningNumber: number,
				Domain: string(*target.Domain),
			})
	case common.ModerationTargetOrg:
		found.Key = dbvalue.FormatUUID(owner)
		found.CountryShardID, err = q.FindReportableOrg(ctx,
			sqlc.FindReportableOrgParams{
				OwnerDid: owner, Domain: string(*target.Domain),
			})
	case common.ModerationTargetHubUser:
		found.Key = dbvalue.FormatUUID(owner)
		found.CountryShardID, err = q.FindReportableHubUser(ctx, owner)
	default:
		return Target{}, fmt.Errorf("unknown target type %q", target.Type)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return Target{}, ErrTargetNotFound
	}
	if err != nil {
		return Target{}, fmt.Errorf("find %s target: %w", target.Type, err)
	}
	return found, nil
}

// Report is one Hub user's report of a target.
type Report struct {
	ReporterDID            pgtype.UUID
	ReporterHandle         string
	ReporterCountryShardID int32
	ReasonCode             common.ModerationReasonCode
	Note                   *common.ModerationReportNote
	// TenantID, Source, and IdempotencyKey go into the audit event.
	TenantID, Source, IdempotencyKey string
}

// SubmitReport stores the report and, once, the target's case in q's
// transaction, which names the target's number (MOD-GEN-002). A second report
// of one reporter while the first is open adds nothing (MOD-REP-008).
func SubmitReport(
	ctx context.Context, q *sqlc.Queries, target Target, report Report,
) error {
	now := time.Now()
	caseID, err := dbvalue.NewUUIDv7(now)
	if err != nil {
		return err
	}
	reportID, err := dbvalue.NewUUIDv7(now)
	if err != nil {
		return err
	}
	if err := q.EnsureModerationCase(ctx, sqlc.EnsureModerationCaseParams{
		CaseID: caseID, TargetType: string(target.Type),
		TargetKey: target.Key, OwnerDid: target.OwnerDID,
	}); err != nil {
		return fmt.Errorf("ensure moderation case: %w", err)
	}
	locked, err := q.LockModerationCase(ctx, sqlc.LockModerationCaseParams{
		TargetType: string(target.Type), TargetKey: target.Key,
		CountryShardID: target.CountryShardID,
	})
	if err != nil {
		return fmt.Errorf("lock moderation case: %w", err)
	}
	var note pgtype.Text
	if report.Note != nil {
		note = dbvalue.Text(string(*report.Note))
	}
	added, err := q.AddModerationReport(ctx, sqlc.AddModerationReportParams{
		ReportID: reportID, CaseID: locked.CaseID,
		ReporterHubUserDid:     report.ReporterDID,
		ReporterHandle:         report.ReporterHandle,
		ReporterCountryShardID: report.ReporterCountryShardID,
		ReasonCode:             string(report.ReasonCode), Note: note,
		TenantID: report.TenantID, ActorType: "hub_user",
		ActorID: dbvalue.FormatUUID(report.ReporterDID), Source: report.Source,
		IdempotencyKey: dbvalue.Text(report.IdempotencyKey),
	})
	if err != nil {
		return fmt.Errorf("add moderation report: %w", err)
	}
	if added.AuditRows != added.InsertedRows {
		return fmt.Errorf("incomplete moderation report")
	}
	return nil
}
