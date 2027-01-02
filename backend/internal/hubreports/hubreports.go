// Package hubreports is the federation side of reports
// (agent-guides/moderation.md, Reports). The reporter's tenant counts the
// report against its daily limit; the tenant that holds the target stores it
// in the target's case. The reporter's tenant, which may be the same one,
// sends it through federation/commands.
package hubreports

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/problem"
	hubproblem "github.com/vetchium/src/typespec/problem/hub"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/moderation"
)

const (
	// DailyLimit is the most reports one user makes in a rolling 24 hours
	// (MOD-REP-005).
	DailyLimit = 20
	// Window is the rolling period of DailyLimit.
	Window = 24 * time.Hour
)

// Register adds the report command and its Settle hook to registry.
func Register(registry *commands.Registry) {
	registry.Register(federationspec.HubReportSubmitKind, handle, Reporter)
	registry.RegisterSettle(federationspec.HubReportSubmitKind, settle)
}

// Reporter is the initiator of hub-report-submit: the reporter the payload
// names, so that no tenant reports in the name of another tenant's user.
func Reporter(command commands.Command) (commands.Principal, bool) {
	var payload struct {
		ReporterHubUserDID string `json:"reporter_hub_user_did"`
	}
	if json.Unmarshal(command.Payload, &payload) != nil {
		return commands.Principal{}, false
	}
	did, err := dbvalue.ParseUUID(payload.ReporterHubUserDID)
	if err != nil {
		return commands.Principal{}, false
	}
	return commands.Principal{Type: directoryspec.PrincipalHubUser, DID: did}, true
}

// Prepare returns the hook that counts the report against the reporter's limit
// in the transaction that creates the command operation, whose ID names the
// count's row. A replay never runs it again.
func Prepare(reporter pgtype.UUID, now time.Time) commands.PrepareFunc {
	return func(
		ctx context.Context, tx pgx.Tx, operationID pgtype.UUID,
	) (*problem.Details, error) {
		inserted, err := sqlc.New(tx).InsertHubSentReport(ctx,
			sqlc.InsertHubSentReportParams{
				SentReportID: operationID, HubUserDid: reporter,
				Since: dbvalue.Timestamp(now.Add(-Window)), CapLimit: DailyLimit,
			})
		if err != nil {
			return nil, fmt.Errorf("count sent report: %w", err)
		}
		if inserted == 0 {
			refusal := hubproblem.ReportLimitReachedError
			return &refusal, nil
		}
		return nil, nil
	}
}

// settle gives the reporter's count back when no report was taken.
func settle(
	ctx context.Context, tx pgx.Tx, _ commands.Command,
	operationID pgtype.UUID, outcome commands.Outcome,
) error {
	if outcome.State != commands.StateFailed &&
		outcome.State != commands.StateUnavailable {
		return nil
	}
	if _, err := sqlc.New(tx).DeleteHubSentReport(ctx, operationID); err != nil {
		return fmt.Errorf("delete sent report: %w", err)
	}
	return nil
}

// handle runs at the tenant that holds the target (MOD-REP-007).
func handle(
	ctx context.Context, tx pgx.Tx, command commands.Command,
) (commands.Result, error) {
	var payload federationspec.HubReportSubmitPayload
	decoder := json.NewDecoder(bytes.NewReader(command.Payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil ||
		decoder.Decode(&struct{}{}) != io.EOF {
		return validationFailed("payload"), nil
	}
	payload.Normalize()
	if fields := payload.Validate(); len(fields) > 0 {
		return validationFailed(fields...), nil
	}
	if command.Authority.Type != authorityType(payload.Target.Type) {
		return validationFailed("authority_principal_type"), nil
	}
	if command.AggregateID != string(payload.ReporterHubUserDID) {
		return validationFailed("aggregate_id"), nil
	}
	reporter, err := dbvalue.ParseUUID(string(payload.ReporterHubUserDID))
	if err != nil {
		return commands.Result{}, err
	}
	q := sqlc.New(tx)
	target, err := moderation.FindReportable(
		ctx, q, command.Authority.DID, payload.Target)
	if errors.Is(err, moderation.ErrTargetNotFound) {
		return commands.Rejected(hubproblem.ReportTargetNotFoundError), nil
	}
	if err != nil {
		return commands.Result{}, err
	}
	if err := moderation.SubmitReport(ctx, q, target, moderation.Report{
		ReporterDID:            reporter,
		ReporterHandle:         string(payload.ReporterHandle),
		ReporterCountryShardID: command.InitiatorCountryShardID,
		ReasonCode:             payload.ReasonCode, Note: payload.Note,
		TenantID: command.TenantID, Source: "federation-command",
		IdempotencyKey: dbvalue.FormatUUID(command.CommandID),
	}); err != nil {
		return commands.Result{}, err
	}
	return commands.Succeeded(
		http.StatusOK, federationspec.HubReportSubmitResult{}), nil
}

// authorityType is the kind of account that owns a target of the type.
func authorityType(
	target common.ModerationTargetType,
) directoryspec.PrincipalType {
	if target == common.ModerationTargetOpening ||
		target == common.ModerationTargetOrg {
		return directoryspec.PrincipalOrg
	}
	return directoryspec.PrincipalHubUser
}

func validationFailed(fields ...string) commands.Result {
	details := problem.ValidationFailedError
	details.Fields = fields
	return commands.Rejected(details)
}
