package countryshards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/shardtx"
)

// Database is the tenant pool. The copy's tables have no number, so its writes
// name 0.
type Database interface {
	sqlc.DBTX
	shardtx.Beginner
}

type postgresStore struct {
	db       Database
	queries  *sqlc.Queries
	tenantID string
	process  string
}

// NewStore keeps the copy in the tenant database. A change is audited in the
// name of the process.
func NewStore(db Database, tenantID, process string) Store {
	return &postgresStore{
		db: db, queries: sqlc.New(db), tenantID: tenantID, process: process,
	}
}

func (s *postgresStore) Load(
	ctx context.Context,
) ([]directoryspec.CountryShard, error) {
	rows, err := s.queries.ListStoredCountryShards(ctx)
	if err != nil {
		return nil, err
	}
	shards := make([]directoryspec.CountryShard, len(rows))
	for i, row := range rows {
		shards[i] = directoryspec.CountryShard{
			CountryShardID: ID(row.CountryShardID),
			DataCountry:    common.CountryCode(row.DataCountry),
			TenantID:       directoryspec.TenantID(row.TenantID),
			Version:        row.Version,
		}
	}
	return shards, nil
}

func (s *postgresStore) Save(
	ctx context.Context, shards []directoryspec.CountryShard,
) error {
	encoded, err := json.Marshal(shards)
	if err != nil {
		return fmt.Errorf("encode country_shards: %w", err)
	}
	return shardtx.Run(ctx, s.db, 0, func(tx pgx.Tx) error {
		_, err := sqlc.New(tx).StoreCountryShards(ctx,
			sqlc.StoreCountryShardsParams{
				Shards: encoded, TenantID: s.tenantID, Process: s.process,
			})
		return err
	})
}

// Accounts is the stored numbers of accounts of other tenants. Only a
// directory answer may be given to Remember: a number named by a message or by
// a peer tenant is not evidence of where an account is.
//
// TEMPORARY(T18): the local account tables have no valid number yet, so a
// local account is asked of the directory and not stored here.
type Accounts struct {
	db      Database
	queries *sqlc.Queries
}

func NewAccounts(db Database) *Accounts {
	return &Accounts{db: db, queries: sqlc.New(db)}
}

// Number returns the stored number of an account.
func (a *Accounts) Number(
	ctx context.Context, principalType directoryspec.PrincipalType,
	did string,
) (ID, bool, error) {
	parsed, err := dbvalue.ParseUUID(did)
	if err != nil {
		return 0, false, fmt.Errorf("parse account DID: %w", err)
	}
	id, err := a.queries.GetAccountCountryShard(ctx,
		sqlc.GetAccountCountryShardParams{
			AccountDid: parsed, PrincipalType: string(principalType),
		})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("get account country_shard: %w", err)
	}
	return ID(id), true, nil
}

// Remember stores the number the directory answered for an account.
func (a *Accounts) Remember(
	ctx context.Context, principalType directoryspec.PrincipalType,
	did string, id ID,
) error {
	parsed, err := dbvalue.ParseUUID(did)
	if err != nil {
		return fmt.Errorf("parse account DID: %w", err)
	}
	err = shardtx.Run(ctx, a.db, 0, func(tx pgx.Tx) error {
		return sqlc.New(tx).RememberAccountCountryShard(ctx,
			sqlc.RememberAccountCountryShardParams{
				AccountDid: parsed, PrincipalType: string(principalType),
				CountryShardID: int32(id),
			})
	})
	if err != nil {
		return fmt.Errorf("store account country_shard: %w", err)
	}
	return nil
}
