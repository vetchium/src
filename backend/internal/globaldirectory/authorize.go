package globaldirectory

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/globaldb/sqlc"
)

// accountShard finds the country_shard of the account that a command names and
// refuses a caller whose tenant does not hold it (CS-DIR-002). It runs before
// the command ledger, so a refusal is never stored: the right tenant can send
// the same command (CS-DIR-004).
type accountShard func(
	context.Context, *sqlc.Queries,
) (int32, *problem.Details, error)

func authorizeShard(
	caller directoryspec.TenantID, shardID int32, tenantID string, err error,
	unknown problem.Details,
) (int32, *problem.Details, error) {
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, details(unknown), nil
	}
	if err != nil {
		return 0, nil, fmt.Errorf("read country_shard of the account: %w", err)
	}
	if tenantID != string(caller) {
		return 0, details(
			coordinatorproblem.DirectoryCallerTenantMismatchError,
		), nil
	}
	return shardID, nil, nil
}

// requestedShard is for a reserve, where the request names the number.
func requestedShard(
	caller directoryspec.TenantID, id directoryspec.CountryShardID,
) accountShard {
	return func(ctx context.Context, q *sqlc.Queries) (int32, *problem.Details, error) {
		row, err := q.GetCountryShard(ctx, int32(id))
		return authorizeShard(caller, row.CountryShardID, row.TenantID, err,
			coordinatorproblem.DirectoryCallerTenantMismatchError)
	}
}

func hubAccountShard(
	caller directoryspec.TenantID, did pgtype.UUID,
) accountShard {
	return func(ctx context.Context, q *sqlc.Queries) (int32, *problem.Details, error) {
		row, err := q.GetHubPrincipalShard(ctx, did)
		return authorizeShard(caller, row.CountryShardID, row.TenantID, err,
			coordinatorproblem.DirectoryStateConflictError)
	}
}

func orgAccountShard(
	caller directoryspec.TenantID, did pgtype.UUID,
) accountShard {
	return func(ctx context.Context, q *sqlc.Queries) (int32, *problem.Details, error) {
		row, err := q.GetOrgPrincipalShard(ctx, did)
		return authorizeShard(caller, row.CountryShardID, row.TenantID, err,
			coordinatorproblem.DirectoryStateConflictError)
	}
}
