package globaldirectory

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/orgs"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/dbvalue"
	"backend/internal/globaldb/sqlc"
)

const (
	reserveOrgOperation  = "global-directory.reserve-org-principal.v1"
	activateOrgOperation = "global-directory.activate-org-principal.v1"
	releaseOrgOperation  = "global-directory.release-org-domain.v1"
	claimOrgOperation    = "global-directory.claim-org-domain.v1"
)

type OrgOutcome struct {
	Status  int
	Org     *directoryspec.OrgPrincipalCommandResponse
	Problem *problem.Details
}

type orgMutation = mutation[directoryspec.OrgPrincipalCommandResponse]

func changedOrgMutation(
	response directoryspec.OrgPrincipalCommandResponse, version int64,
	auditAction, eventType string,
) orgMutation {
	return orgMutation{
		response: response, changed: true, directoryVersion: version,
		entityType: "org_principal", entityID: string(response.OrgDID),
		auditAction: auditAction, eventType: eventType,
	}
}

func (s *Service) orgCommand(
	ctx context.Context, caller directoryspec.TenantID, operation string,
	commandID directoryspec.CommandID, request any, account accountShard,
	work func(*sqlc.Queries) (orgMutation, *problem.Details, error),
) (OrgOutcome, error) {
	outcome, err := runCommand(
		ctx, s.pool, caller, operation, commandID, request, account, work,
	)
	return OrgOutcome{
		Status: outcome.status, Org: outcome.body, Problem: outcome.problem,
	}, err
}

func (s *Service) ResolveOrgDomain(
	ctx context.Context, domain orgs.OrgDomain,
) (directoryspec.ResolveOrgDomainResponse, error) {
	row, err := s.queries.ResolveOrgDomain(ctx, string(domain))
	if errors.Is(err, pgx.ErrNoRows) {
		return directoryspec.ResolveOrgDomainResponse{}, ErrNotFound
	}
	if err != nil {
		return directoryspec.ResolveOrgDomainResponse{}, fmt.Errorf(
			"resolve Org domain: %w", err,
		)
	}
	return directoryspec.ResolveOrgDomainResponse{
		OrgDID:              orgs.OrgDID(dbvalue.FormatUUID(row.OrgDid)),
		Domain:              orgs.OrgDomain(row.Domain),
		CountryShardID:      directoryspec.CountryShardID(row.CountryShardID),
		CountryShardVersion: row.CountryShardVersion,
	}, nil
}

// ResolveOrgSignInDomain finds the Org that signs in with a domain, also one
// that released it and that no other active Org has replaced (CS-LOG-004).
func (s *Service) ResolveOrgSignInDomain(
	ctx context.Context, domain orgs.OrgDomain,
) (directoryspec.ResolveOrgDomainResponse, error) {
	row, err := s.queries.ResolveOrgSignInDomain(ctx, string(domain))
	if errors.Is(err, pgx.ErrNoRows) {
		return directoryspec.ResolveOrgDomainResponse{}, ErrNotFound
	}
	if err != nil {
		return directoryspec.ResolveOrgDomainResponse{}, fmt.Errorf(
			"resolve Org sign-in domain: %w", err,
		)
	}
	return directoryspec.ResolveOrgDomainResponse{
		OrgDID:              orgs.OrgDID(dbvalue.FormatUUID(row.OrgDid)),
		Domain:              orgs.OrgDomain(row.Domain),
		CountryShardID:      directoryspec.CountryShardID(row.CountryShardID),
		CountryShardVersion: row.CountryShardVersion,
	}, nil
}

func (s *Service) ReserveOrgPrincipal(
	ctx context.Context, caller directoryspec.TenantID,
	request directoryspec.ReserveOrgPrincipalRequest,
) (OrgOutcome, error) {
	return s.orgCommand(ctx, caller, reserveOrgOperation, request.CommandID,
		request, requestedShard(caller, request.CountryShardID),
		func(q *sqlc.Queries) (orgMutation, *problem.Details, error) {
			did, _ := dbvalue.ParseUUID(string(request.OrgDID))
			commandID, _ := dbvalue.ParseUUID(string(request.CommandID))
			row, err := q.ReserveOrgPrincipal(
				ctx, sqlc.ReserveOrgPrincipalParams{
					OrgDid: did, CountryShardID: int32(request.CountryShardID),
					CommandID: commandID,
					ProvisioningExpiresAt: dbvalue.Timestamp(
						request.ProvisioningExpiresAt,
					),
					Domain: string(request.Domain),
				},
			)
			if isUniqueViolation(err) {
				return orgMutation{}, details(
					coordinatorproblem.DirectoryClaimConflictError,
				), nil
			}
			if isConstraintViolation(
				err, "23514", "org_principals_state_check",
			) {
				return orgMutation{}, details(
					coordinatorproblem.DirectoryStateConflictError,
				), nil
			}
			if err != nil {
				return orgMutation{}, nil, fmt.Errorf(
					"reserve Org principal: %w", err,
				)
			}
			domain := pgtype.Text{String: row.Domain, Valid: true}
			return changedOrgMutation(
				orgResponse(
					row.OrgDid, domain, row.CountryShardID,
					row.CountryShardVersion, row.State,
				),
				row.DirectoryVersion,
				"global_directory.org_principal_reserved",
				"org_principal_reserved.v1",
			), nil, nil
		},
	)
}

func (s *Service) ActivateOrgPrincipal(
	ctx context.Context, caller directoryspec.TenantID,
	request directoryspec.ActivateOrgPrincipalRequest,
) (OrgOutcome, error) {
	did, _ := dbvalue.ParseUUID(string(request.OrgDID))
	return s.orgCommand(ctx, caller, activateOrgOperation, request.CommandID,
		request, orgAccountShard(caller, did),
		func(q *sqlc.Queries) (orgMutation, *problem.Details, error) {
			activated, err := q.ActivateOrgPrincipal(ctx, did)
			if errors.Is(err, pgx.ErrNoRows) {
				return orgMutation{}, details(
					coordinatorproblem.DirectoryStateConflictError,
				), nil
			}
			if err != nil {
				return orgMutation{}, nil, fmt.Errorf(
					"activate Org principal: %w", err,
				)
			}
			response, err := orgCommandResponse(ctx, q, did)
			if err != nil {
				return orgMutation{}, nil, err
			}
			return changedOrgMutation(
				response, activated.DirectoryVersion,
				"global_directory.org_principal_activated",
				"org_principal_activated.v1",
			), nil, nil
		},
	)
}

func (s *Service) ReleaseOrgDomain(
	ctx context.Context, caller directoryspec.TenantID,
	request directoryspec.ReleaseOrgDomainRequest,
) (OrgOutcome, error) {
	did, _ := dbvalue.ParseUUID(string(request.OrgDID))
	return s.orgCommand(ctx, caller, releaseOrgOperation, request.CommandID,
		request, orgAccountShard(caller, did),
		func(q *sqlc.Queries) (orgMutation, *problem.Details, error) {
			locked, rejection, err := lockActiveOrg(ctx, q, did)
			if rejection != nil || err != nil {
				return orgMutation{}, rejection, err
			}
			if !locked.Domain.Valid ||
				locked.Domain.String != string(request.Domain) {
				response, err := orgCommandResponse(ctx, q, did)
				return orgMutation{response: response}, nil, err
			}
			if err := lockOrgDomain(ctx, q, request.Domain); err != nil {
				return orgMutation{}, nil, err
			}
			if _, err := q.MarkOrgDomainReleased(ctx, sqlc.MarkOrgDomainReleasedParams{
				OrgDid: did, Domain: string(request.Domain),
			}); err != nil {
				return orgMutation{}, nil, fmt.Errorf(
					"release Org domain: %w", err,
				)
			}
			return recordOrgDomainChange(
				ctx, q, did, "global_directory.org_domain_released",
				"org_domain_released.v1",
			)
		},
	)
}

func (s *Service) ClaimOrgDomain(
	ctx context.Context, caller directoryspec.TenantID,
	request directoryspec.ClaimOrgDomainRequest,
) (OrgOutcome, error) {
	did, _ := dbvalue.ParseUUID(string(request.OrgDID))
	return s.orgCommand(ctx, caller, claimOrgOperation, request.CommandID,
		request, orgAccountShard(caller, did),
		func(q *sqlc.Queries) (orgMutation, *problem.Details, error) {
			locked, rejection, err := lockActiveOrg(ctx, q, did)
			if rejection != nil || err != nil {
				return orgMutation{}, rejection, err
			}
			if locked.Domain.Valid {
				if locked.Domain.String == string(request.Domain) {
					response, err := orgCommandResponse(ctx, q, did)
					return orgMutation{response: response}, nil, err
				}
				return orgMutation{}, details(
					coordinatorproblem.DirectoryStateConflictError,
				), nil
			}
			if err := lockOrgDomain(ctx, q, request.Domain); err != nil {
				return orgMutation{}, nil, err
			}
			err = q.ClaimOrgDomainRow(ctx, sqlc.ClaimOrgDomainRowParams{
				Domain: string(request.Domain), OrgDid: did,
			})
			if isUniqueViolation(err) {
				return orgMutation{}, details(
					coordinatorproblem.DirectoryClaimConflictError,
				), nil
			}
			if err != nil {
				return orgMutation{}, nil, fmt.Errorf(
					"claim Org domain: %w", err,
				)
			}
			return recordOrgDomainChange(
				ctx, q, did, "global_directory.org_domain_claimed",
				"org_domain_claimed.v1",
			)
		},
	)
}

func lockActiveOrg(
	ctx context.Context, q *sqlc.Queries, did pgtype.UUID,
) (sqlc.LockOrgPrincipalRow, *problem.Details, error) {
	locked, err := q.LockOrgPrincipal(ctx, did)
	if errors.Is(err, pgx.ErrNoRows) {
		return locked, details(
			coordinatorproblem.DirectoryStateConflictError,
		), nil
	}
	if err != nil {
		return locked, nil, fmt.Errorf("lock Org principal: %w", err)
	}
	if locked.State != sqlc.VetchiumGlobalPrincipalStateActive {
		return locked, details(
			coordinatorproblem.DirectoryStateConflictError,
		), nil
	}
	return locked, nil, nil
}

// lockOrgDomain comes after lockActiveOrg in every command that needs both.
func lockOrgDomain(
	ctx context.Context, q *sqlc.Queries, domain orgs.OrgDomain,
) error {
	if err := q.LockOrgDomain(ctx, string(domain)); err != nil {
		return fmt.Errorf("lock Org domain: %w", err)
	}
	return nil
}

func recordOrgDomainChange(
	ctx context.Context, q *sqlc.Queries, did pgtype.UUID,
	auditAction, eventType string,
) (orgMutation, *problem.Details, error) {
	version, err := q.RecordOrgDomainChange(ctx, did)
	if err != nil {
		return orgMutation{}, nil, fmt.Errorf(
			"record Org domain change: %w", err,
		)
	}
	response, err := orgCommandResponse(ctx, q, did)
	if err != nil {
		return orgMutation{}, nil, err
	}
	return changedOrgMutation(response, version, auditAction, eventType),
		nil, nil
}

func orgCommandResponse(
	ctx context.Context, q *sqlc.Queries, did pgtype.UUID,
) (directoryspec.OrgPrincipalCommandResponse, error) {
	row, err := q.GetOrgPrincipalCommandView(ctx, did)
	if err != nil {
		return directoryspec.OrgPrincipalCommandResponse{}, fmt.Errorf(
			"read Org directory command response: %w", err,
		)
	}
	return orgResponse(
		row.OrgDid, row.Domain, row.CountryShardID, row.CountryShardVersion,
		row.State,
	), nil
}

func orgResponse(
	did pgtype.UUID, domain pgtype.Text, shardID int32,
	shardVersion int64, state sqlc.VetchiumGlobalPrincipalState,
) directoryspec.OrgPrincipalCommandResponse {
	response := directoryspec.OrgPrincipalCommandResponse{
		OrgDID:              orgs.OrgDID(dbvalue.FormatUUID(did)),
		CountryShardID:      directoryspec.CountryShardID(shardID),
		CountryShardVersion: shardVersion,
		State:               directoryspec.PrincipalState(state),
	}
	if domain.Valid {
		value := orgs.OrgDomain(domain.String)
		response.Domain = &value
	}
	return response
}
