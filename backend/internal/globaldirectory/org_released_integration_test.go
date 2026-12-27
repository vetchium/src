package globaldirectory

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/orgs"

	"backend/internal/dbvalue"
	"backend/internal/directoryclient/directorytest"
	"backend/internal/globaldb/sqlc"
)

const claimConflict = "vetchium-problem-details/directory-claim-conflict"

type releasedDomains struct {
	t       *testing.T
	ctx     context.Context
	pool    *pgxpool.Pool
	service *Service
}

type testOrg struct {
	did    orgs.OrgDID
	tenant directoryspec.TenantID
}

var (
	releaser  = testOrg{"018f7e32-7b5a-7d31-8fd0-f7e2a852f151", "deu"}
	successor = testOrg{"018f7e32-7b5a-7d31-8fd0-f7e2a852f152", "sgp"}
	third     = testOrg{"018f7e32-7b5a-7d31-8fd0-f7e2a852f153", "usa1"}
	fourth    = testOrg{"018f7e32-7b5a-7d31-8fd0-f7e2a852f154", "ind1"}
)

func newReleasedDomains(t *testing.T) *releasedDomains {
	t.Helper()
	databaseURL := os.Getenv("GLOBAL_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("GLOBAL_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	seedShards(t, pool)
	reset := func() {
		t.Helper()
		if _, err := pool.Exec(ctx, `TRUNCATE
            vetchium.global_outbox_events,
            vetchium.global_command_ledger,
            vetchium.global_audit_events,
            vetchium.org_domains,
            vetchium.org_principals`); err != nil {
			t.Fatal(err)
		}
	}
	reset()
	// Cleanups run last first, so this runs before the pool closes.
	t.Cleanup(reset)
	return &releasedDomains{
		t: t, ctx: ctx, pool: pool,
		service: New(pool, "909577e87ebd5395"),
	}
}

func (d *releasedDomains) commandID() directoryspec.CommandID {
	id, err := dbvalue.NewUUID()
	if err != nil {
		d.t.Error(err)
	}
	return directoryspec.CommandID(dbvalue.FormatUUID(id))
}

func (d *releasedDomains) reserve(org testOrg, domain orgs.OrgDomain) (OrgOutcome, error) {
	return d.service.ReserveOrgPrincipal(d.ctx, org.tenant,
		directoryspec.ReserveOrgPrincipalRequest{
			CommandID: d.commandID(), OrgDID: org.did, Domain: domain,
			CountryShardID:        directorytest.ShardOf(org.tenant),
			ProvisioningExpiresAt: time.Now().UTC().Add(time.Hour),
		})
}

func (d *releasedDomains) activate(org testOrg) {
	d.t.Helper()
	outcome, err := d.service.ActivateOrgPrincipal(d.ctx, org.tenant,
		directoryspec.ActivateOrgPrincipalRequest{
			CommandID: d.commandID(), OrgDID: org.did,
		})
	if err != nil || outcome.Status != 200 {
		d.t.Fatalf("activate = %+v, %v", outcome, err)
	}
}

func (d *releasedDomains) signUp(org testOrg, domain orgs.OrgDomain) {
	d.t.Helper()
	outcome, err := d.reserve(org, domain)
	assertOrgSuccess(d.t, outcome, err, directoryspec.PrincipalProvisioning, domain)
	d.activate(org)
}

func (d *releasedDomains) release(org testOrg, domain orgs.OrgDomain) {
	d.t.Helper()
	outcome, err := d.service.ReleaseOrgDomain(d.ctx, org.tenant,
		directoryspec.ReleaseOrgDomainRequest{
			CommandID: d.commandID(), OrgDID: org.did, Domain: domain,
		})
	assertOrgSuccess(d.t, outcome, err, directoryspec.PrincipalActive, "")
}

func (d *releasedDomains) claim(org testOrg, domain orgs.OrgDomain) (OrgOutcome, error) {
	return d.service.ClaimOrgDomain(d.ctx, org.tenant,
		directoryspec.ClaimOrgDomainRequest{
			CommandID: d.commandID(), OrgDID: org.did, Domain: domain,
		})
}

// assertOwners checks both reads. An empty DID means that the read finds none.
func (d *releasedDomains) assertOwners(domain orgs.OrgDomain, owner, signIn orgs.OrgDID) {
	d.t.Helper()
	for name, read := range map[string]struct {
		do   func(context.Context, orgs.OrgDomain) (directoryspec.ResolveOrgDomainResponse, error)
		want orgs.OrgDID
	}{
		"owner":   {d.service.ResolveOrgDomain, owner},
		"sign-in": {d.service.ResolveOrgSignInDomain, signIn},
	} {
		got, err := read.do(d.ctx, domain)
		if read.want == "" {
			if !errors.Is(err, ErrNotFound) {
				d.t.Fatalf("%s read = %+v, %v; want not found", name, got, err)
			}
		} else if err != nil || got.OrgDID != read.want {
			d.t.Fatalf("%s read = %+v, %v; want %s", name, got, err, read.want)
		}
	}
}

func (d *releasedDomains) assertRows(domain orgs.OrgDomain, want int) {
	d.t.Helper()
	var rows int
	if err := d.pool.QueryRow(d.ctx,
		`SELECT count(*) FROM vetchium.org_domains WHERE domain = $1`,
		string(domain)).Scan(&rows); err != nil || rows != want {
		d.t.Fatalf("rows of %s = %d, %v; want %d", domain, rows, err, want)
	}
}

// expireReservation backdates a reservation and reaps it. The transition
// trigger refuses the backdate, so this setup alone skips triggers.
func (d *releasedDomains) expireReservation(org testOrg) {
	d.t.Helper()
	tx, err := d.pool.Begin(d.ctx)
	if err != nil {
		d.t.Fatal(err)
	}
	if _, err := tx.Exec(d.ctx, "SET LOCAL session_replication_role = replica"); err != nil {
		d.t.Fatal(err)
	}
	if _, err := tx.Exec(d.ctx, `UPDATE vetchium.org_principals
        SET created_at = now() - interval '2 hours',
            updated_at = now() - interval '2 hours',
            provisioning_expires_at = now() - interval '1 hour'
        WHERE org_did = $1`, string(org.did)); err != nil {
		d.t.Fatal(err)
	}
	if err := tx.Commit(d.ctx); err != nil {
		d.t.Fatal(err)
	}
	if reaped, err := d.service.ReapExpiredReservations(d.ctx); err != nil || reaped != 1 {
		d.t.Fatalf("reaped = %d, %v", reaped, err)
	}
}

func TestReleasedOrgDomainIntegration(t *testing.T) {
	d := newReleasedDomains(t)
	const domain orgs.OrgDomain = "released.example.com"

	d.signUp(releaser, domain)
	d.assertOwners(domain, releaser.did, releaser.did)
	d.release(releaser, domain)
	d.assertOwners(domain, "", releaser.did)

	// A reservation takes the free domain without ending the last Org's
	// sign-in, and so does its expiry.
	outcome, err := d.reserve(successor, domain)
	assertOrgSuccess(t, outcome, err, directoryspec.PrincipalProvisioning, domain)
	d.assertOwners(domain, "", releaser.did)
	d.assertRows(domain, 2)
	reclaim, err := d.claim(releaser, domain)
	assertOrgProblem(t, reclaim, err, claimConflict)
	d.assertOwners(domain, "", releaser.did)
	d.expireReservation(successor)
	d.assertOwners(domain, "", releaser.did)
	d.assertRows(domain, 1)

	// The Org's own reclaim uses its row again.
	reclaim, err = d.claim(releaser, domain)
	assertOrgSuccess(t, reclaim, err, directoryspec.PrincipalActive, domain)
	d.assertOwners(domain, releaser.did, releaser.did)
	d.assertRows(domain, 1)
	d.release(releaser, domain)

	// Activation of another Org ends the released row.
	d.signUp(successor, domain)
	d.assertOwners(domain, successor.did, successor.did)
	d.assertRows(domain, 1)
	reclaim, err = d.claim(releaser, domain)
	assertOrgProblem(t, reclaim, err, claimConflict)

	// So does a claim by another active Org.
	d.release(successor, domain)
	d.signUp(third, "third.example.com")
	d.release(third, "third.example.com")
	claimed, err := d.claim(third, domain)
	assertOrgSuccess(t, claimed, err, directoryspec.PrincipalActive, domain)
	d.assertOwners(domain, third.did, third.did)
	d.assertOwners("third.example.com", "", "")
	d.assertRows(domain, 1)
}

// A claim that waits for a release still deletes the released row, so that the
// new owner can release the domain later.
func TestOrgDomainClaimDuringReleaseIntegration(t *testing.T) {
	d := newReleasedDomains(t)
	const domain orgs.OrgDomain = "handed-over.example.com"
	const previous orgs.OrgDomain = "previous.example.com"

	d.signUp(releaser, domain)
	d.signUp(successor, previous)
	d.release(successor, previous)

	tx, err := d.pool.Begin(d.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(d.ctx) }()
	releaserDID, err := dbvalue.ParseUUID(string(releaser.did))
	if err != nil {
		t.Fatal(err)
	}
	q := sqlc.New(tx)
	if err := lockOrgDomain(d.ctx, q, domain); err != nil {
		t.Fatal(err)
	}
	if rows, err := q.MarkOrgDomainReleased(d.ctx, sqlc.MarkOrgDomainReleasedParams{
		OrgDid: releaserDID, Domain: string(domain),
	}); err != nil || rows != 1 {
		t.Fatalf("released rows = %d, %v", rows, err)
	}

	type result struct {
		outcome OrgOutcome
		err     error
	}
	done := make(chan result, 1)
	go func() {
		outcome, err := d.claim(successor, domain)
		done <- result{outcome, err}
	}()
	pid := int32(tx.Conn().PgConn().PID())
	for waiting := false; !waiting; {
		if err := d.pool.QueryRow(d.ctx, `SELECT EXISTS (
            SELECT 1 FROM pg_stat_activity
            WHERE $1 = ANY (pg_blocking_pids(pid)))`, pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		select {
		case early := <-done:
			t.Fatalf("the claim did not wait: %+v, %v", early.outcome, early.err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := tx.Commit(d.ctx); err != nil {
		t.Fatal(err)
	}

	claimed := <-done
	assertOrgSuccess(t, claimed.outcome, claimed.err,
		directoryspec.PrincipalActive, domain)
	d.assertRows(domain, 1)
	d.release(successor, domain)
	d.assertOwners(domain, "", successor.did)
}

func TestReleasedOrgDomainRaceIntegration(t *testing.T) {
	d := newReleasedDomains(t)
	const domain orgs.OrgDomain = "raced.example.com"

	d.signUp(releaser, domain)
	d.release(releaser, domain)
	for _, org := range []testOrg{successor, third} {
		previous := orgs.OrgDomain(string(org.tenant) + ".example.com")
		d.signUp(org, previous)
		d.release(org, previous)
	}
	race := func(first, second func() (OrgOutcome, error)) {
		t.Helper()
		var outcomes [2]OrgOutcome
		var failures [2]error
		var group sync.WaitGroup
		start := make(chan struct{})
		for index, command := range []func() (OrgOutcome, error){first, second} {
			group.Go(func() {
				<-start
				outcomes[index], failures[index] = command()
			})
		}
		close(start)
		group.Wait()
		won := 0
		for index := range outcomes {
			if failures[index] == nil && outcomes[index].Status == 200 {
				won++
				continue
			}
			assertOrgProblem(t, outcomes[index], failures[index], claimConflict)
		}
		if won != 1 {
			t.Fatalf("winners = %d: %+v", won, outcomes)
		}
	}

	race(
		func() (OrgOutcome, error) { return d.claim(successor, domain) },
		func() (OrgOutcome, error) { return d.claim(third, domain) },
	)
	d.assertRows(domain, 1)
	owner, err := d.service.ResolveOrgDomain(d.ctx, domain)
	if err != nil || (owner.OrgDID != successor.did && owner.OrgDID != third.did) {
		t.Fatalf("owner = %+v, %v", owner, err)
	}

	winner := successor
	if owner.OrgDID == third.did {
		winner = third
	}
	d.release(winner, domain)
	d.assertOwners(domain, "", winner.did)
	race(
		func() (OrgOutcome, error) { return d.reserve(fourth, domain) },
		func() (OrgOutcome, error) { return d.claim(releaser, domain) },
	)
	// One released row and one unreleased row at most.
	var owners, released int
	if err := d.pool.QueryRow(d.ctx, `SELECT
            count(*) FILTER (WHERE released_at IS NULL),
            count(*) FILTER (WHERE released_at IS NOT NULL)
        FROM vetchium.org_domains WHERE domain = $1`,
		string(domain)).Scan(&owners, &released); err != nil ||
		owners != 1 || released > 1 {
		t.Fatalf("owners = %d, released = %d, %v", owners, released, err)
	}
}
