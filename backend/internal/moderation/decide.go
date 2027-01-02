package moderation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	adminauthz "github.com/vetchium/src/typespec/admin/authorization"
	moderationspec "github.com/vetchium/src/typespec/admin/moderation"
	"github.com/vetchium/src/typespec/common"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/shardtx"
)

// The refusals of a decision.
var (
	ErrCaseNotFound       = errors.New("moderation case not found")
	ErrVersionConflict    = errors.New("moderation case version conflict")
	ErrStateConflict      = errors.New("moderation state conflict")
	ErrPermissionRequired = errors.New("admin permission required")
)

// Decision is one administrator's action on a case.
type Decision struct {
	CaseID  pgtype.UUID
	Version int32
	Action  moderationspec.Action
	// ReasonCode and AuthorText are set only for hide, delete, and suspend.
	ReasonCode   *common.ModerationReasonCode
	AuthorText   *common.ModerationAuthorText
	InternalNote *common.ModerationInternalNote
	Notify       bool

	AdminUserID pgtype.UUID
	Permissions []string
	TenantID    string
}

// transition is what an action needs and what it makes of a case.
type transition struct {
	permission adminauthz.AdminPermission
	// from is the status the action starts from; "" allows any.
	from, to    moderationspec.Status
	reportState moderationspec.ReportState
}

// transitions is the Decisions table of agent-guides/moderation.md.
var transitions = map[moderationspec.Action]transition{
	moderationspec.ActionDismissReports: {
		permission:  adminauthz.ModerateContent,
		reportState: moderationspec.ReportDismissed,
	},
	moderationspec.ActionHide: {
		permission: adminauthz.ModerateContent,
		from:       moderationspec.StatusVisible, to: moderationspec.StatusHidden,
		reportState: moderationspec.ReportActioned,
	},
	moderationspec.ActionRestore: {
		permission: adminauthz.ModerateContent,
		from:       moderationspec.StatusHidden, to: moderationspec.StatusVisible,
		reportState: moderationspec.ReportDismissed,
	},
	moderationspec.ActionDelete: {
		permission: adminauthz.DeleteContent,
		from:       moderationspec.StatusHidden, to: moderationspec.StatusDeleted,
		reportState: moderationspec.ReportActioned,
	},
	moderationspec.ActionSuspend: {
		permission: adminauthz.SuspendAccounts,
		from:       moderationspec.StatusVisible, to: moderationspec.StatusSuspended,
		reportState: moderationspec.ReportActioned,
	},
	moderationspec.ActionReinstate: {
		permission: adminauthz.SuspendAccounts,
		from:       moderationspec.StatusSuspended, to: moderationspec.StatusVisible,
		reportState: moderationspec.ReportDismissed,
	},
}

// effect applies an action to the target of a locked case through q. It returns
// ErrStateConflict when the stored item is not in the state the action needs:
// its author may have removed it.
type effect func(
	ctx context.Context, q *sqlc.Queries,
	target sqlc.LockModerationCaseByIDRow, d Decision,
) error

// effects names the effect of each target type that hide, restore, and delete
// apply to, and accountEffects that of suspend and reinstate. An action that
// has no effect for the case's type is a state conflict.
var (
	effects = map[common.ModerationTargetType]effect{
		common.ModerationTargetPost:    postEffect,
		common.ModerationTargetArticle: postEffect,
		common.ModerationTargetReply:   replyEffect,
		common.ModerationTargetOpening: openingEffect,
	}
	accountEffects = map[common.ModerationTargetType]effect{
		common.ModerationTargetHubUser: hubUserEffect,
		common.ModerationTargetOrg:     orgEffect,
	}
)

func effectsOf(
	action moderationspec.Action,
) map[common.ModerationTargetType]effect {
	if action == moderationspec.ActionSuspend ||
		action == moderationspec.ActionReinstate {
		return accountEffects
	}
	return effects
}

// Decide makes one decision and commits its row, effect, events, notice, ended
// reports, and audit event together (MOD-GEN-003). It locks the case before the
// content, and no transaction locks them in the other order. q reads the
// case's country_shard number, which the transaction names.
func Decide(
	ctx context.Context, db shardtx.Beginner, q sqlc.Querier, d Decision,
) error {
	next, ok := transitions[d.Action]
	if !ok {
		return fmt.Errorf("unknown moderation action %q", d.Action)
	}
	if !slices.Contains(d.Permissions, string(next.permission)) {
		return ErrPermissionRequired
	}
	found, err := q.GetModerationCase(ctx, d.CaseID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCaseNotFound
	}
	if err != nil {
		return fmt.Errorf("read moderation case: %w", err)
	}
	decisionID, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		return err
	}
	return shardtx.Run(ctx, db, found.CountryShardID, func(tx pgx.Tx) error {
		return decide(ctx, sqlc.New(tx), d, next, decisionID)
	})
}

func decide(
	ctx context.Context, q *sqlc.Queries, d Decision, next transition,
	decisionID pgtype.UUID,
) error {
	locked, err := q.LockModerationCaseByID(ctx, d.CaseID)
	// The retention job can delete a case after the read of its number.
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCaseNotFound
	}
	if err != nil {
		return fmt.Errorf("lock moderation case: %w", err)
	}
	if locked.Version != d.Version {
		return ErrVersionConflict
	}
	status := moderationspec.Status(locked.Status)
	if next.from != "" && status != next.from {
		return ErrStateConflict
	}
	to := next.to
	if d.Action == moderationspec.ActionDismissReports {
		if locked.OpenReports == 0 {
			return ErrStateConflict
		}
		to = status
	} else {
		apply, ok := effectsOf(d.Action)[common.ModerationTargetType(
			locked.TargetType)]
		if !ok {
			return ErrStateConflict
		}
		if err := apply(ctx, q, locked, d); err != nil {
			return err
		}
	}
	params := sqlc.RecordModerationDecisionParams{
		ReportState: string(next.reportState), CaseID: locked.CaseID,
		DecisionID: decisionID, Action: string(d.Action), Notify: d.Notify,
		ActorAdminUserID: d.AdminUserID, Status: string(to),
		TenantID: d.TenantID,
	}
	if d.ReasonCode != nil {
		params.ReasonCode = dbvalue.Text(string(*d.ReasonCode))
	}
	if d.AuthorText != nil {
		params.AuthorText = dbvalue.Text(string(*d.AuthorText))
	}
	if d.InternalNote != nil {
		params.InternalNote = dbvalue.Text(string(*d.InternalNote))
	}
	recorded, err := q.RecordModerationDecision(ctx, params)
	if err != nil {
		return fmt.Errorf("record moderation decision: %w", err)
	}
	if recorded.UpdatedRows != 1 || recorded.AuditRows != 1 {
		return errors.New("incomplete moderation decision")
	}
	return nil
}
