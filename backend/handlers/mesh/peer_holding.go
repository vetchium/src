package mesh

import (
	"context"
	"errors"
	"fmt"

	directoryspec "github.com/vetchium/src/typespec/directory"
	directoryproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/federation/msgcheck"
	"backend/internal/meshapi"
)

// callerHolds reports whether the calling tenant holds the number of the
// account that a peer read is for. The number comes from the stored entry or
// the directory, never from the request. The table is loaded before a refusal,
// because the number can have moved to the caller since the copy was read
// (CS-MSG-003). False without an error is a proven refusal, also of an account
// that the directory does not know. An error means that this tenant cannot
// tell.
func callerHolds(
	ctx context.Context, s *meshapi.Server, caller directoryspec.TenantID,
	principalType directoryspec.PrincipalType, did directoryspec.PrincipalDID,
) (bool, error) {
	account, details, err := s.Directory.ResolvePrincipal(ctx,
		directoryspec.ResolvePrincipalRequest{
			PrincipalType: principalType, PrincipalDID: did,
		})
	switch {
	case err != nil:
		return false, fmt.Errorf("resolve the calling account: %w", err)
	case details != nil &&
		details.Type == directoryproblem.DirectoryEntryNotFoundError.Type:
		return false, nil
	case details != nil:
		return false, errors.New(details.Type)
	}
	return msgcheck.New(s.Shards, nil).Holds(
		ctx, int32(account.CountryShardID), string(caller),
	)
}
