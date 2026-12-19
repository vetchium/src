package main

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/sync/errgroup"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/hub"
	hubsubscriptions "github.com/vetchium/src/typespec/hub/subscriptions"
	"github.com/vetchium/src/typespec/orgs"
	orgsauth "github.com/vetchium/src/typespec/orgs/auth"
	orgsubscriptions "github.com/vetchium/src/typespec/orgs/subscriptions"

	"backend/cmd/profiling-seed/internal/globaldb"
	"backend/cmd/profiling-seed/internal/tenantdb"
	"backend/internal/credentials"
	"backend/internal/dbvalue"
)

// batchSize is the number of rows of one transaction (PRF-SEED-004).
const batchSize = 1000

var tokenEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

type databases struct {
	global  *pgxpool.Pool
	tenants map[string]*pgxpool.Pool
}

func run(ctx context.Context, log *slog.Logger, cfg config) error {
	passwordHash, err := credentials.HashPassword(cfg.password)
	if err != nil {
		return err
	}
	dbs, err := connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer dbs.close()
	if err := refuseSeeded(ctx, cfg, dbs); err != nil {
		return err
	}

	accounts := accountsFile{Regions: map[string]*regionAccounts{}}
	results := make([]*regionAccounts, len(cfg.regions))
	group, groupCtx := errgroup.WithContext(ctx)
	for index, region := range cfg.regions {
		group.Go(func() error {
			seeder := regionSeeder{
				cfg: cfg, region: region, passwordHash: passwordHash,
				tenant: dbs.tenants[region.id], global: dbs.global, log: log,
			}
			result, err := seeder.seed(groupCtx)
			if err != nil {
				return fmt.Errorf("seed %s: %w", region.id, err)
			}
			results[index] = result
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	for index, region := range cfg.regions {
		accounts.Regions[region.id] = results[index]
	}
	return writeAccounts(cfg.accountsFile, accounts)
}

func connect(ctx context.Context, cfg config) (databases, error) {
	dbs := databases{tenants: map[string]*pgxpool.Pool{}}
	open := func(name, dsn string) (*pgxpool.Pool, error) {
		pool, err := pgxpool.New(ctx, dsn)
		if err == nil {
			err = pool.Ping(ctx)
		}
		if err != nil {
			dbs.close()
			return nil, fmt.Errorf("connect %s: %w", name, err)
		}
		return pool, nil
	}
	var err error
	if dbs.global, err = open("PROFILING_GLOBAL_DSN", cfg.globalDSN); err != nil {
		return databases{}, err
	}
	for _, region := range cfg.regions {
		name := "PROFILING_" + strings.ToUpper(region.id) + "_DSN"
		if dbs.tenants[region.id], err = open(name, region.dsn); err != nil {
			return databases{}, err
		}
	}
	return dbs, nil
}

func (d databases) close() {
	if d.global != nil {
		d.global.Close()
	}
	for _, pool := range d.tenants {
		pool.Close()
	}
}

// refuseSeeded stops before any write when a database already holds the
// accounts of this seeder.
func refuseSeeded(
	ctx context.Context, cfg config, dbs databases,
) error {
	globalQueries := globaldb.New(dbs.global)
	for _, region := range cfg.regions {
		tenantQueries := tenantdb.New(dbs.tenants[region.id])
		prefix := handlePrefix(region.id)
		hubUsers, err := tenantQueries.CountSeededHubUsers(ctx, prefix)
		if err != nil {
			return fmt.Errorf("check %s Hub users: %w", region.id, err)
		}
		orgUsers, err := tenantQueries.CountSeededOrgUsers(
			ctx, orgDomainSuffix(region.id),
		)
		if err != nil {
			return fmt.Errorf("check %s Org users: %w", region.id, err)
		}
		handles, err := globalQueries.CountSeededHandles(ctx, prefix)
		if err != nil {
			return fmt.Errorf("check %s handles: %w", region.id, err)
		}
		domains, err := globalQueries.CountSeededOrgDomains(
			ctx, orgDomainSuffix(region.id),
		)
		if err != nil {
			return fmt.Errorf("check %s Org domains: %w", region.id, err)
		}
		if hubUsers+orgUsers+handles+domains > 0 {
			return fmt.Errorf(
				"%s already holds seeded accounts; profiling seeds once for "+
					"each deploy, so deploy again first", region.id,
			)
		}
	}
	return nil
}

type regionSeeder struct {
	cfg          config
	region       regionConfig
	passwordHash string
	tenant       *pgxpool.Pool
	global       *pgxpool.Pool
	log          *slog.Logger
}

func (s regionSeeder) seed(ctx context.Context) (*regionAccounts, error) {
	result := &regionAccounts{BaseURL: s.region.baseURL}
	if err := s.seedOrgs(ctx, result); err != nil {
		return nil, fmt.Errorf("seed Orgs: %w", err)
	}
	if err := s.seedHubUsers(ctx, result); err != nil {
		return nil, fmt.Errorf("seed Hub users: %w", err)
	}
	s.log.InfoContext(
		ctx, "seeded region", "region", s.region.id,
		"hubUsers", s.cfg.hubUsers, "orgs", s.cfg.orgs,
		"orgUsers", s.cfg.orgUsers,
	)
	return result, nil
}

func inTransaction(
	ctx context.Context, pool *pgxpool.Pool, work func(pgx.Tx) error,
) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s regionSeeder) seedHubUsers(
	ctx context.Context, result *regionAccounts,
) error {
	var interval tenantdb.NullVetchiumHubBillingInterval
	if hubsubscriptions.RequiresBillingInterval(s.region.hubPlan) {
		interval = tenantdb.NullVetchiumHubBillingInterval{
			VetchiumHubBillingInterval: tenantdb.VetchiumHubBillingIntervalYear,
			Valid:                      true,
		}
	}
	for start := 1; start <= s.cfg.hubUsers; start += batchSize {
		end := min(start+batchSize, s.cfg.hubUsers+1)
		rows := end - start
		users := tenantdb.InsertHubUsersParams{
			PasswordHash:    s.passwordHash,
			ResidentCountry: s.region.country,
			HubPlanOid:      string(s.region.hubPlan),
			BillingInterval: interval,
			TenantID:        s.region.id,
		}
		sessions := tenantdb.InsertHubSessionsParams{TenantID: s.region.id}
		principals := globaldb.InsertHubPrincipalsParams{
			HomeTenantID: s.region.id,
		}
		batch := make([]hubAccount, 0, rows)
		for number := start; number < end; number++ {
			did, err := dbvalue.NewUUIDv7(time.Now())
			if err != nil {
				return err
			}
			token, tokenHash, err := credentials.NewToken()
			if err != nil {
				return err
			}
			reserveID, err := dbvalue.NewUUID()
			if err != nil {
				return err
			}
			activateID, err := dbvalue.NewUUID()
			if err != nil {
				return err
			}
			handle := hubHandle(s.region.id, number)
			email := hubEmail(s.region.id, number)
			digest := s.cfg.digestKey.HubAccountEmail(email)
			reserved, err := s.hubPayload(did, handle, directoryspec.PrincipalProvisioning)
			if err != nil {
				return err
			}
			activated, err := s.hubPayload(did, handle, directoryspec.PrincipalActive)
			if err != nil {
				return err
			}
			users.HubUserDids = append(users.HubUserDids, did)
			users.Handles = append(users.Handles, handle)
			users.EmailAddresses = append(users.EmailAddresses, email)
			users.EmailDigests = append(users.EmailDigests, digest)
			users.DisplayNames = append(
				users.DisplayNames, hubDisplayName(s.region.id, number),
			)
			sessions.HubUserDids = append(sessions.HubUserDids, did)
			sessions.SessionTokenHashes = append(sessions.SessionTokenHashes, tokenHash)
			principals.HubUserDids = append(principals.HubUserDids, did)
			principals.Handles = append(principals.Handles, handle)
			principals.EmailDigests = append(principals.EmailDigests, digest)
			principals.ReserveCommandIds = append(principals.ReserveCommandIds, reserveID)
			principals.ActivateCommandIds = append(principals.ActivateCommandIds, activateID)
			principals.ReservedPayloads = append(principals.ReservedPayloads, reserved)
			principals.ActivatedPayloads = append(principals.ActivatedPayloads, activated)
			batch = append(batch, hubAccount{Handle: handle, Token: token})
		}
		if err := inTransaction(ctx, s.tenant, func(tx pgx.Tx) error {
			queries := tenantdb.New(tx)
			if err := queries.InsertHubUsers(ctx, users); err != nil {
				return err
			}
			return queries.InsertHubSessions(ctx, sessions)
		}); err != nil {
			return fmt.Errorf("tenant database: %w", err)
		}
		if err := inTransaction(ctx, s.global, func(tx pgx.Tx) error {
			return globaldb.New(tx).InsertHubPrincipals(ctx, principals)
		}); err != nil {
			return fmt.Errorf("global database: %w", err)
		}
		result.HubUsers = append(result.HubUsers, batch...)
	}
	return nil
}

func (s regionSeeder) hubPayload(
	did pgtype.UUID, handle string, state directoryspec.PrincipalState,
) (string, error) {
	return auditPayload(directoryspec.PrincipalCommandResponse{
		HubUserDID: hub.HubUserDID(dbvalue.FormatUUID(did)),
		Handle:     hub.HubHandle(handle), HomeTenantID: directoryspec.TenantID(s.region.id),
		RoutingVersion: 1, State: state,
	})
}

func auditPayload(principal any) (string, error) {
	encoded, err := json.Marshal(struct {
		SchemaVersion int `json:"schema_version"`
		Principal     any `json:"principal"`
	}{SchemaVersion: 1, Principal: principal})
	return string(encoded), err
}

// seedOrgs writes whole Orgs in each batch, because the terms the first user
// accepts are written once for each Org and batch.
func (s regionSeeder) seedOrgs(
	ctx context.Context, result *regionAccounts,
) error {
	var interval tenantdb.NullVetchiumOrgBillingInterval
	if orgsubscriptions.RequiresBillingInterval(s.region.orgPlan) {
		interval = tenantdb.NullVetchiumOrgBillingInterval{
			VetchiumOrgBillingInterval: tenantdb.VetchiumOrgBillingIntervalYear,
			Valid:                      true,
		}
	}
	orgsPerBatch := max(1, batchSize/s.cfg.orgUsers)
	for start := 1; start <= s.cfg.orgs; start += orgsPerBatch {
		end := min(start+orgsPerBatch, s.cfg.orgs+1)
		orgRows := tenantdb.InsertOrgsParams{
			Country: s.region.country, OrgPlanOid: string(s.region.orgPlan),
			BillingInterval: interval, TenantID: s.region.id,
		}
		userRows := tenantdb.InsertOrgUsersParams{
			PasswordHash: s.passwordHash,
			TermsVersion: string(orgsauth.CurrentTermsVersion),
			TenantID:     s.region.id,
		}
		principals := globaldb.InsertOrgPrincipalsParams{
			HomeTenantID: s.region.id,
		}
		batch := make([]orgAccount, 0, end-start)
		for number := start; number < end; number++ {
			did, err := dbvalue.NewUUIDv7(time.Now())
			if err != nil {
				return err
			}
			domain := orgDomain(s.region.id, number)
			verification := make([]byte, 16)
			if _, err := rand.Read(verification); err != nil {
				return err
			}
			reserveID, err := dbvalue.NewUUID()
			if err != nil {
				return err
			}
			activateID, err := dbvalue.NewUUID()
			if err != nil {
				return err
			}
			reserved, err := s.orgPayload(did, domain, directoryspec.PrincipalProvisioning)
			if err != nil {
				return err
			}
			activated, err := s.orgPayload(did, domain, directoryspec.PrincipalActive)
			if err != nil {
				return err
			}
			orgRows.OrgDids = append(orgRows.OrgDids, did)
			orgRows.DisplayNames = append(
				orgRows.DisplayNames, orgDisplayName(s.region.id, number),
			)
			orgRows.Domains = append(orgRows.Domains, domain)
			orgRows.VerificationTokens = append(
				orgRows.VerificationTokens,
				strings.ToLower(tokenEncoding.EncodeToString(verification)),
			)
			principals.OrgDids = append(principals.OrgDids, did)
			principals.Domains = append(principals.Domains, domain)
			principals.ReserveCommandIds = append(principals.ReserveCommandIds, reserveID)
			principals.ActivateCommandIds = append(principals.ActivateCommandIds, activateID)
			principals.ReservedPayloads = append(principals.ReservedPayloads, reserved)
			principals.ActivatedPayloads = append(principals.ActivatedPayloads, activated)

			account := orgAccount{Domain: domain}
			for user := 1; user <= s.cfg.orgUsers; user++ {
				userID, err := dbvalue.NewUUID()
				if err != nil {
					return err
				}
				token, tokenHash, err := credentials.NewToken()
				if err != nil {
					return err
				}
				email := orgUserEmail(s.region.id, number, user)
				userRows.OrgUserIds = append(userRows.OrgUserIds, userID)
				userRows.OrgDids = append(userRows.OrgDids, did)
				userRows.AcceptsTerms = append(userRows.AcceptsTerms, user == 1)
				userRows.EmailAddresses = append(userRows.EmailAddresses, email)
				userRows.SessionTokenHashes = append(userRows.SessionTokenHashes, tokenHash)
				account.Users = append(account.Users, orgUserAccount{Email: email, Token: token})
			}
			batch = append(batch, account)
		}
		if err := inTransaction(ctx, s.tenant, func(tx pgx.Tx) error {
			queries := tenantdb.New(tx)
			if err := queries.InsertOrgs(ctx, orgRows); err != nil {
				return err
			}
			return queries.InsertOrgUsers(ctx, userRows)
		}); err != nil {
			return fmt.Errorf("tenant database: %w", err)
		}
		if err := inTransaction(ctx, s.global, func(tx pgx.Tx) error {
			return globaldb.New(tx).InsertOrgPrincipals(ctx, principals)
		}); err != nil {
			return fmt.Errorf("global database: %w", err)
		}
		result.Orgs = append(result.Orgs, batch...)
	}
	return nil
}

func (s regionSeeder) orgPayload(
	did pgtype.UUID, domain string, state directoryspec.PrincipalState,
) (string, error) {
	orgDomain := orgs.OrgDomain(domain)
	return auditPayload(directoryspec.OrgPrincipalCommandResponse{
		OrgDID: orgs.OrgDID(dbvalue.FormatUUID(did)), Domain: &orgDomain,
		HomeTenantID: directoryspec.TenantID(s.region.id), RoutingVersion: 1,
		State: state,
	})
}
