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
	"backend/internal/shardtx"
)

// batchSize is the number of rows of one transaction (PRF-SEED-004).
const batchSize = 1000

// invitations is the number of pending invitations of the first Org of a
// tenant, which the contention scenario accepts.
const invitations = 100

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
	found, err := findExisting(ctx, cfg, dbs)
	if err != nil {
		return err
	}

	accounts := accountsFile{
		Password: cfg.password, Regions: map[string]*regionAccounts{},
	}
	seeders := make([]regionSeeder, len(cfg.regions))
	results := make([]*regionAccounts, len(cfg.regions))
	for index, region := range cfg.regions {
		seeders[index] = regionSeeder{
			cfg: cfg, region: region, passwordHash: passwordHash,
			tenant: dbs.tenants[region.id], global: dbs.global, log: log,
			have: found[region.id],
		}
		if err := seeders[index].findCountryShards(ctx); err != nil {
			return fmt.Errorf("seed %s: %w", region.id, err)
		}
	}
	group, groupCtx := errgroup.WithContext(ctx)
	for index, region := range cfg.regions {
		group.Go(func() error {
			result, err := seeders[index].seed(groupCtx)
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
	// Every account exists only now, so each tenant can learn the numbers of
	// the accounts of the others.
	for index, region := range cfg.regions {
		for _, other := range cfg.regions {
			if other.id == region.id {
				continue
			}
			if err := seeders[index].rememberAccounts(ctx, other.id); err != nil {
				return fmt.Errorf("seed %s: numbers of %s accounts: %w",
					region.id, other.id, err)
			}
		}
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

// existing is what a tenant already holds of the seeded accounts.
type existing struct {
	hubUsers int
	orgs     int
}

// findExisting reads what each region holds and refuses, before any write,
// a database that holds more than the target, a set that is not the numbers
// 1..n, an Org with another user count, or a global directory that disagrees
// with its tenant (PRF-SEED-005).
func findExisting(
	ctx context.Context, cfg config, dbs databases,
) (map[string]existing, error) {
	globalQueries := globaldb.New(dbs.global)
	found := map[string]existing{}
	for _, region := range cfg.regions {
		tenantQueries := tenantdb.New(dbs.tenants[region.id])
		prefix := handlePrefix(region.id)
		hub, err := tenantQueries.SummarizeSeededHubUsers(ctx, prefix)
		if err != nil {
			return nil, fmt.Errorf("check %s Hub users: %w", region.id, err)
		}
		if hub.Seeded != hub.Highest {
			return nil, fmt.Errorf(
				"%s holds %d seeded Hub users that are not the numbers 1 to "+
					"%d; deploy again first", region.id, hub.Seeded, hub.Highest,
			)
		}
		if int(hub.Seeded) > cfg.hubUsers {
			return nil, fmt.Errorf(
				"%s holds %d seeded Hub users, more than HUB_USERS=%d; "+
					"deploy again first", region.id, hub.Seeded, cfg.hubUsers,
			)
		}
		handles, err := globalQueries.CountSeededHandles(ctx, prefix)
		if err != nil {
			return nil, fmt.Errorf("check %s handles: %w", region.id, err)
		}
		if handles != hub.Seeded {
			return nil, fmt.Errorf(
				"%s holds %d seeded Hub users but its global directory %d "+
					"handles; deploy again first", region.id, hub.Seeded, handles,
			)
		}
		orgs, err := tenantQueries.ListSeededOrgs(ctx, orgDomainSuffix(region.id))
		if err != nil {
			return nil, fmt.Errorf("check %s Orgs: %w", region.id, err)
		}
		if err := checkOrgs(region.id, cfg, orgs); err != nil {
			return nil, err
		}
		domains, err := globalQueries.CountSeededOrgDomains(
			ctx, orgDomainSuffix(region.id),
		)
		if err != nil {
			return nil, fmt.Errorf("check %s Org domains: %w", region.id, err)
		}
		if int(domains) != len(orgs) {
			return nil, fmt.Errorf(
				"%s holds %d seeded Orgs but its global directory %d "+
					"domains; deploy again first", region.id, len(orgs), domains,
			)
		}
		found[region.id] = existing{hubUsers: int(hub.Seeded), orgs: len(orgs)}
	}
	return found, nil
}

// checkOrgs requires the Orgs to be 1..n with ORG_USERS users each.
func checkOrgs(
	region string, cfg config, orgs []tenantdb.ListSeededOrgsRow,
) error {
	if len(orgs) > cfg.orgs {
		return fmt.Errorf(
			"%s holds %d seeded Orgs, more than ORGS=%d; deploy again first",
			region, len(orgs), cfg.orgs,
		)
	}
	have := map[string]int64{}
	for _, org := range orgs {
		have[org.Domain] = org.Users
	}
	for number := 1; number <= len(orgs); number++ {
		users, ok := have[orgDomain(region, number)]
		if !ok {
			return fmt.Errorf(
				"%s holds %d seeded Orgs that are not the numbers 1 to %d "+
					"(no %s); deploy again first",
				region, len(orgs), len(orgs), orgDomain(region, number),
			)
		}
		if int(users) != cfg.orgUsers {
			return fmt.Errorf(
				"%s: %s has %d users, not ORG_USERS=%d; ORG_USERS must not "+
					"change on one deploy", region, orgDomain(region, number),
				users, cfg.orgUsers,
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
	have         existing
	// countryShards holds the number of each country of region.countries.
	countryShards []int32
}

func (s *regionSeeder) findCountryShards(ctx context.Context) error {
	for _, country := range s.region.countries {
		number, err := globaldb.New(s.global).FindCountryShard(
			ctx, globaldb.FindCountryShardParams{
				DataCountry: country, TenantID: s.region.id,
			},
		)
		if err != nil {
			return fmt.Errorf(
				"country_shard for %s in %s: %w", country, s.region.id, err,
			)
		}
		s.countryShards = append(s.countryShards, number)
	}
	return nil
}

// countryOf is the index into countryShards of the account with this number.
func (s regionSeeder) countryOf(number int) int {
	return (number - 1) % len(s.countryShards)
}

// numbersOf lists the accounts of one country from start to before end. A
// transaction writes under one country shard number, so a batch is split.
func (s regionSeeder) numbersOf(country, start, end int) []int {
	numbers := make([]int, 0, end-start)
	for number := start; number < end; number++ {
		if s.countryOf(number) == country {
			numbers = append(numbers, number)
		}
	}
	return numbers
}

func (s regionSeeder) seed(ctx context.Context) (*regionAccounts, error) {
	result := &regionAccounts{BaseURL: s.region.baseURL}
	if err := s.seedOrgs(ctx, result); err != nil {
		return nil, fmt.Errorf("seed Orgs: %w", err)
	}
	if err := s.seedInvitations(ctx, result); err != nil {
		return nil, fmt.Errorf("seed invitations: %w", err)
	}
	if err := s.seedHubUsers(ctx, result); err != nil {
		return nil, fmt.Errorf("seed Hub users: %w", err)
	}
	s.log.InfoContext(
		ctx, "seeded region", "region", s.region.id,
		"hubUsers", s.cfg.hubUsers, "orgs", s.cfg.orgs,
		"orgUsers", s.cfg.orgUsers, "newHubUsers", s.cfg.hubUsers-s.have.hubUsers,
		"newOrgs", s.cfg.orgs-s.have.orgs,
	)
	return result, nil
}

func (s regionSeeder) token(kind string, account, user int) (string, []byte) {
	return sessionToken(s.cfg.sessionKey, s.region.id, kind, account, user)
}

//vetchium:global-database
func inGlobalTransaction(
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
	// The tokens follow from the number, so accounts that exist are listed
	// with the new ones.
	for number := 1; number <= s.cfg.hubUsers; number++ {
		token, _ := s.token("hub", number, 0)
		result.HubUsers = append(result.HubUsers, hubAccount{
			Handle: hubHandle(s.region.id, number), Token: token,
		})
	}
	for start := s.have.hubUsers + 1; start <= s.cfg.hubUsers; start += batchSize {
		end := min(start+batchSize, s.cfg.hubUsers+1)
		for country := range s.countryShards {
			numbers := s.numbersOf(country, start, end)
			if len(numbers) == 0 {
				continue
			}
			if err := s.insertHubUsers(ctx, country, numbers); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s regionSeeder) insertHubUsers(
	ctx context.Context, country int, numbers []int,
) error {
	var interval tenantdb.NullVetchiumHubBillingInterval
	if hubsubscriptions.RequiresBillingInterval(s.region.hubPlan) {
		interval = tenantdb.NullVetchiumHubBillingInterval{
			VetchiumHubBillingInterval: tenantdb.VetchiumHubBillingIntervalYear,
			Valid:                      true,
		}
	}
	countryShard := s.countryShards[country]
	users := tenantdb.InsertHubUsersParams{
		PasswordHash:    s.passwordHash,
		ResidentCountry: s.region.countries[country],
		HubPlanOid:      string(s.region.hubPlan),
		BillingInterval: interval,
		TenantID:        s.region.id,
	}
	sessions := tenantdb.InsertHubSessionsParams{TenantID: s.region.id}
	principals := globaldb.InsertHubPrincipalsParams{
		CountryShardID: countryShard, TenantID: s.region.id,
	}
	for _, number := range numbers {
		did, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			return err
		}
		_, tokenHash := s.token("hub", number, 0)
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
		reserved, err := hubPayload(
			did, handle, countryShard, directoryspec.PrincipalProvisioning,
		)
		if err != nil {
			return err
		}
		activated, err := hubPayload(
			did, handle, countryShard, directoryspec.PrincipalActive,
		)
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
	}
	if err := shardtx.Run(ctx, s.tenant, countryShard, func(tx pgx.Tx) error {
		queries := tenantdb.New(tx)
		if err := queries.InsertHubUsers(ctx, users); err != nil {
			return err
		}
		return queries.InsertHubSessions(ctx, sessions)
	}); err != nil {
		return fmt.Errorf("tenant database: %w", err)
	}
	if err := inGlobalTransaction(ctx, s.global, func(tx pgx.Tx) error {
		return globaldb.New(tx).InsertHubPrincipals(ctx, principals)
	}); err != nil {
		return fmt.Errorf("global database: %w", err)
	}
	return nil
}

func hubPayload(
	did pgtype.UUID, handle string, countryShard int32,
	state directoryspec.PrincipalState,
) (string, error) {
	return auditPayload(directoryspec.PrincipalCommandResponse{
		HubUserDID:          hub.HubUserDID(dbvalue.FormatUUID(did)),
		Handle:              hub.HubHandle(handle),
		CountryShardID:      directoryspec.CountryShardID(countryShard),
		CountryShardVersion: 1, State: state,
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
	for number := 1; number <= s.cfg.orgs; number++ {
		account := orgAccount{Domain: orgDomain(s.region.id, number)}
		for user := 1; user <= s.cfg.orgUsers; user++ {
			token, _ := s.token("org", number, user)
			account.Users = append(account.Users, orgUserAccount{
				Email: orgUserEmail(s.region.id, number, user), Token: token,
			})
		}
		result.Orgs = append(result.Orgs, account)
	}
	orgsPerBatch := max(1, batchSize/s.cfg.orgUsers)
	for start := s.have.orgs + 1; start <= s.cfg.orgs; start += orgsPerBatch {
		end := min(start+orgsPerBatch, s.cfg.orgs+1)
		for country := range s.countryShards {
			numbers := s.numbersOf(country, start, end)
			if len(numbers) == 0 {
				continue
			}
			if err := s.insertOrgs(ctx, country, numbers); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s regionSeeder) insertOrgs(
	ctx context.Context, country int, numbers []int,
) error {
	var interval tenantdb.NullVetchiumOrgBillingInterval
	if orgsubscriptions.RequiresBillingInterval(s.region.orgPlan) {
		interval = tenantdb.NullVetchiumOrgBillingInterval{
			VetchiumOrgBillingInterval: tenantdb.VetchiumOrgBillingIntervalYear,
			Valid:                      true,
		}
	}
	countryShard := s.countryShards[country]
	orgRows := tenantdb.InsertOrgsParams{
		Country:         s.region.countries[country],
		OrgPlanOid:      string(s.region.orgPlan),
		BillingInterval: interval, TenantID: s.region.id,
	}
	userRows := tenantdb.InsertOrgUsersParams{
		PasswordHash: s.passwordHash,
		TermsVersion: string(orgsauth.CurrentTermsVersion),
		TenantID:     s.region.id,
	}
	principals := globaldb.InsertOrgPrincipalsParams{
		CountryShardID: countryShard, TenantID: s.region.id,
	}
	for _, number := range numbers {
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
		reserved, err := orgPayload(
			did, domain, countryShard, directoryspec.PrincipalProvisioning,
		)
		if err != nil {
			return err
		}
		activated, err := orgPayload(
			did, domain, countryShard, directoryspec.PrincipalActive,
		)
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

		for user := 1; user <= s.cfg.orgUsers; user++ {
			userID, err := dbvalue.NewUUID()
			if err != nil {
				return err
			}
			_, tokenHash := s.token("org", number, user)
			email := orgUserEmail(s.region.id, number, user)
			userRows.OrgUserIds = append(userRows.OrgUserIds, userID)
			userRows.OrgDids = append(userRows.OrgDids, did)
			userRows.AcceptsTerms = append(userRows.AcceptsTerms, user == 1)
			userRows.EmailAddresses = append(userRows.EmailAddresses, email)
			userRows.SessionTokenHashes = append(userRows.SessionTokenHashes, tokenHash)
		}
	}
	if err := shardtx.Run(ctx, s.tenant, countryShard, func(tx pgx.Tx) error {
		queries := tenantdb.New(tx)
		if err := queries.InsertOrgs(ctx, orgRows); err != nil {
			return err
		}
		return queries.InsertOrgUsers(ctx, userRows)
	}); err != nil {
		return fmt.Errorf("tenant database: %w", err)
	}
	if err := inGlobalTransaction(ctx, s.global, func(tx pgx.Tx) error {
		return globaldb.New(tx).InsertOrgPrincipals(ctx, principals)
	}); err != nil {
		return fmt.Errorf("global database: %w", err)
	}
	return nil
}

func orgPayload(
	did pgtype.UUID, domain string, countryShard int32,
	state directoryspec.PrincipalState,
) (string, error) {
	orgDomain := orgs.OrgDomain(domain)
	return auditPayload(directoryspec.OrgPrincipalCommandResponse{
		OrgDID: orgs.OrgDID(dbvalue.FormatUUID(did)), Domain: &orgDomain,
		CountryShardID:      directoryspec.CountryShardID(countryShard),
		CountryShardVersion: 1,
		State:               state,
	})
}

// seedInvitations gives the first Org its pending invitations. A repeat run
// adds nothing: an accepted invitation keeps its token.
func (s regionSeeder) seedInvitations(
	ctx context.Context, result *regionAccounts,
) error {
	rows := tenantdb.InsertOrgInvitationsParams{
		Domain: orgDomain(s.region.id, 1), TenantID: s.region.id,
	}
	for number := 1; number <= invitations; number++ {
		token, tokenHash := s.token("invitation", 1, number)
		rows.EmailAddresses = append(
			rows.EmailAddresses, fmt.Sprintf("invitee%d@%s", number, rows.Domain),
		)
		rows.TokenHashes = append(rows.TokenHashes, tokenHash)
		result.Orgs[0].Invitations = append(result.Orgs[0].Invitations, token)
	}
	// The first Org is in the first country.
	return shardtx.Run(ctx, s.tenant, s.countryShards[0], func(tx pgx.Tx) error {
		return tenantdb.New(tx).InsertOrgInvitations(ctx, rows)
	})
}

// rememberAccounts stores, as a lookup in the directory would, the number of
// each seeded account of another tenant.
func (s regionSeeder) rememberAccounts(
	ctx context.Context, other string,
) error {
	found, err := globaldb.New(s.global).ListSeededAccountShards(
		ctx, globaldb.ListSeededAccountShardsParams{
			HandlePrefix: handlePrefix(other),
			DomainSuffix: orgDomainSuffix(other),
		},
	)
	if err != nil {
		return fmt.Errorf("global database: %w", err)
	}
	for start := 0; start < len(found); start += batchSize {
		var rows tenantdb.InsertAccountCountryShardsParams
		for _, account := range found[start:min(start+batchSize, len(found))] {
			rows.AccountDids = append(rows.AccountDids, account.AccountDid)
			rows.PrincipalTypes = append(rows.PrincipalTypes, account.PrincipalType)
			rows.CountryShardIds = append(rows.CountryShardIds, account.CountryShardID)
		}
		// The table carries no number of its own; the transaction needs one.
		if err := shardtx.Run(ctx, s.tenant, s.countryShards[0], func(tx pgx.Tx) error {
			return tenantdb.New(tx).InsertAccountCountryShards(ctx, rows)
		}); err != nil {
			return fmt.Errorf("tenant database: %w", err)
		}
	}
	return nil
}
