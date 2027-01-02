package workers

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	hubspec "github.com/vetchium/src/typespec/hub"
	"github.com/vetchium/src/typespec/orgs/applications"
	"github.com/vetchium/src/typespec/orgs/openings"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
)

const suspendedApplicationPageSize = 100

// CommandSender starts a cross-tenant command.
type CommandSender interface {
	Send(context.Context, commands.Request) (commands.Outcome, error)
}

// withdrawSuspendedApplications withdraws every open Application of a
// suspended Hub user with the hub-withdraw command (MOD-USR-005). An
// Application stays on the list until its Org's event closes it, and a
// repeated send replays the stored operation.
func (w *Worker) withdrawSuspendedApplications(ctx context.Context) error {
	q := sqlc.New(w.applicationDB)
	shards, err := q.ListStoredCountryShards(ctx)
	if err != nil {
		return fmt.Errorf("list country shards: %w", err)
	}
	var failures []error
	for _, shard := range shards {
		after := pgtype.UUID{Valid: true}
		for {
			rows, err := q.ListSuspendedHubApplications(ctx,
				sqlc.ListSuspendedHubApplicationsParams{
					CountryShardID:    shard.CountryShardID,
					AfterProjectionID: after,
					PageLimit:         suspendedApplicationPageSize,
				})
			if err != nil {
				return fmt.Errorf("list suspended applications: %w", err)
			}
			for _, row := range rows {
				after = row.ProjectionID
				// One Org that cannot be reached holds up no other.
				if err := w.withdrawApplication(
					ctx, shard.CountryShardID, row); err != nil {
					failures = append(failures, fmt.Errorf(
						"withdraw application %s: %w",
						dbvalue.FormatUUID(row.ProjectionID), err))
				}
			}
			if len(rows) < suspendedApplicationPageSize || ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(failures...)
}

func (w *Worker) withdrawApplication(
	ctx context.Context, countryShardID int32,
	row sqlc.ListSuspendedHubApplicationsRow,
) error {
	applicant := dbvalue.FormatUUID(row.HubUserDid)
	// One key for each suspension and Application: a later suspension is a
	// new decision and withdraws what is open then.
	key := "mod-withdraw-" + dbvalue.FormatUUID(row.DecisionID) + "-" +
		dbvalue.FormatUUID(row.ProjectionID)
	digest := sha256.Sum256([]byte(key))
	_, err := w.withdrawals.Send(ctx, commands.Request{
		Kind: federationspec.HubWithdrawKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: row.OrgDid,
		},
		AggregateID: strconv.Itoa(int(row.OpeningNumber)),
		Owner: commands.Owner{
			Type: commands.OwnerHubUser, ID: applicant,
			CountryShardID: countryShardID,
		},
		IdempotencyKey: common.IdempotencyKey(key),
		RequestDigest:  digest[:],
		Payload: federationspec.HubWithdrawPayload{
			OpeningNumber:     openings.OpeningNumber(row.OpeningNumber),
			ApplicationNumber: applications.ApplicationNumber(row.ApplicationNumber),
			ApplicantDID:      hubspec.HubUserDID(applicant),
		},
		Prepare: func(
			ctx context.Context, tx pgx.Tx, _ pgtype.UUID,
		) (*problem.Details, error) {
			state, err := sqlc.New(tx).LockHubUserForWithdrawal(
				ctx, row.HubUserDid)
			if err != nil {
				return nil, fmt.Errorf("lock Hub user: %w", err)
			}
			if state != sqlc.VetchiumHubUserStateDisabled {
				return nil, commands.ErrNothingToSend
			}
			return nil, nil
		},
	})
	return err
}
