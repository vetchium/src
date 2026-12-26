package db

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/postid"
)

// The tests here need two connections that see each other's commits, so their
// rows are committed and removed again.
type lockFixture struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
}

func newLockFixture(t *testing.T) *lockFixture {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &lockFixture{t: t, ctx: ctx, pool: pool}
}

func (f *lockFixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *lockFixture) count(sql string, args ...any) int {
	f.t.Helper()
	var n int
	if err := f.pool.QueryRow(f.ctx, sql, args...).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *lockFixture) begin() pgx.Tx {
	f.t.Helper()
	tx, err := f.pool.Begin(f.ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	return tx
}

func (f *lockFixture) commit(tx pgx.Tx) {
	f.t.Helper()
	if err := tx.Commit(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

// waiter starts work on tx in the background and returns once the statement
// that work runs waits for a lock. The channel carries its result.
func (f *lockFixture) waiter(tx pgx.Tx, work func() error) <-chan error {
	f.t.Helper()
	pid := tx.Conn().PgConn().PID()
	done := make(chan error, 1)
	go func() { done <- work() }()
	for {
		if f.count(`SELECT count(*)::int FROM pg_stat_activity
            WHERE pid = $1 AND wait_event_type = 'Lock'`, int32(pid)) == 1 {
			return done
		}
		select {
		case err := <-done:
			f.t.Fatalf("the statement did not wait: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (f *lockFixture) uuid() pgtype.UUID {
	f.t.Helper()
	id, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	return id
}

func (f *lockFixture) user() pgtype.UUID {
	f.t.Helper()
	did := f.uuid()
	text := dbvalue.FormatUUID(did)
	raw := text[len(text)-12:] + text[:8]
	f.exec(`INSERT INTO vetchium.hub_users
        (hub_user_did, handle, email_address, email_digest, display_name,
         password_hash, resident_country, hub_plan_oid)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Lock Test',
                'old-hash', 'SG', 'hub-free-tier')`,
		did, raw[:8]+"-"+raw[8:19], "lock-"+text+"@example.com")
	f.t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.pool.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE actor_id = $1::text OR entity_id = $1::text
               OR subject_hub_user_did = $2`, text, did)
		_, _ = f.pool.Exec(ctx, `DELETE FROM vetchium.hub_users
            WHERE hub_user_did = $1`, did)
	})
	return did
}

// org seeds an active Org with one active user, who owns its invitations and
// Contacts.
func (f *lockFixture) org() (orgDID, userID pgtype.UUID) {
	f.t.Helper()
	orgDID, userID = f.uuid(), f.uuid()
	text := dbvalue.FormatUUID(orgDID)
	domain := "lock-" + text[len(text)-12:] + ".example"
	f.exec(`INSERT INTO vetchium.orgs (org_did, display_name, country,
            default_language, org_state, org_plan_oid)
        VALUES ($1, 'Lock Test', 'DE', 'de-DE', 'active', 'org-free-tier')`, orgDID)
	f.exec(`INSERT INTO vetchium.org_users (org_user_id, org_did, email_address,
            org_user_state, preferred_language)
        VALUES ($1, $2, $3, 'active', 'de-DE')`, userID, orgDID, "owner@"+domain)
	f.exec(`INSERT INTO vetchium.org_domains (org_did, domain,
            verification_token, last_verified_at, last_conclusive_at,
            next_check_at)
        VALUES ($1, $2, 'abcdefghijklmnopqrstuvwxyz', now(), now(),
            now() + interval '1 day')`, orgDID, domain)
	f.t.Cleanup(func() {
		ctx := context.Background()
		_, _ = f.pool.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE subject_org_did = $1 OR actor_id = $2::text
               OR entity_id = $1::text`, orgDID, userID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM vetchium.org_email_outbox
            WHERE recipient_email_address LIKE '%@' || $1`, domain)
		for _, table := range []string{
			"org_user_invitations", "org_contacts", "org_contact_creations",
			"org_domains", "org_users", "orgs",
		} {
			_, _ = f.pool.Exec(ctx,
				"DELETE FROM vetchium."+table+" WHERE org_did = $1", orgDID)
		}
	})
	return orgDID, userID
}

// A parent row locked for a count or a non-key change takes new children, and
// still admits only one holder.
func TestRowLocksAdmitChildInsertsIntegration(t *testing.T) {
	tests := []struct {
		parent string
		setup  func(*lockFixture) (
			lock func(*sqlc.Queries) error, child string, args []any,
		)
	}{
		{parent: "orgs", setup: func(f *lockFixture) (func(*sqlc.Queries) error, string, []any) {
			orgDID, _ := f.org()
			return func(q *sqlc.Queries) error {
					_, err := q.LockOrgForContacts(f.ctx, orgDID)
					return err
				}, `INSERT INTO vetchium.org_contact_creations
                    (org_did, created_on, created) VALUES ($1, '2026-01-01', 1)`,
				[]any{orgDID}
		}},
		{parent: "hub_users", setup: func(f *lockFixture) (func(*sqlc.Queries) error, string, []any) {
			did := f.user()
			return func(q *sqlc.Queries) error {
					_, err := q.LockHubUserCredentialMutation(f.ctx, did)
					return err
				}, `INSERT INTO vetchium.hub_sessions
                    (session_token_hash, hub_user_did, expires_at)
                    VALUES (sha256(gen_random_uuid()::text::bytea), $1,
                        now() + interval '1 hour')`,
				[]any{did}
		}},
		{parent: "hub_posts", setup: func(f *lockFixture) (func(*sqlc.Queries) error, string, []any) {
			author := f.user()
			postID, err := postid.New()
			if err != nil {
				f.t.Fatal(err)
			}
			replyID, err := postid.New()
			if err != nil {
				f.t.Fatal(err)
			}
			f.exec(`INSERT INTO vetchium.hub_posts
                (post_id, author_hub_user_did, kind, body)
                VALUES ($1, $2, 'post', 'a post')`, postID, author)
			return func(q *sqlc.Queries) error {
					_, err := q.RemoveHubPost(f.ctx, sqlc.RemoveHubPostParams{
						PostID: postID, AuthorHubUserDid: author, TenantID: "sgp",
					})
					return err
				}, `INSERT INTO vetchium.hub_post_replies
                    (post_id, reply_id, author_hub_user_did, author_handle,
                     author_tenant_id, body)
                    VALUES ($1, $2, $3, 'abcdefgh-12345678901', 'sgp', 'reply')`,
				[]any{postID, replyID, author}
		}},
	}
	for _, test := range tests {
		t.Run(test.parent, func(t *testing.T) {
			f := newLockFixture(t)
			lock, child, args := test.setup(f)
			holder := f.begin()
			if err := lock(sqlc.New(holder)); err != nil {
				t.Fatal(err)
			}
			for _, step := range []struct {
				name string
				run  func(pgx.Tx) error
				wait bool
			}{
				{name: "child insert", run: func(tx pgx.Tx) error {
					_, err := tx.Exec(f.ctx, child, args...)
					return err
				}},
				{name: "second holder", run: func(tx pgx.Tx) error {
					return lock(sqlc.New(tx))
				}, wait: true},
			} {
				tx := f.begin()
				if _, err := tx.Exec(f.ctx, `SET LOCAL lock_timeout = '500ms'`); err != nil {
					t.Fatal(err)
				}
				err := step.run(tx)
				var pgErr *pgconn.PgError
				timedOut := errors.As(err, &pgErr) && pgErr.Code == "55P03"
				if timedOut != step.wait || (!step.wait && err != nil) {
					t.Fatalf("%s: waits = %t (%v), want %t",
						step.name, timedOut, err, step.wait)
				}
				_ = tx.Rollback(f.ctx)
			}
		})
	}
}

// A sign-in that races a password change leaves no session made with the old
// credential, whichever of the two reaches the user's row first
// (docs/query-locking.md Q3).
func TestPasswordChangeLeavesNoRacingSessionIntegration(t *testing.T) {
	paths := []struct {
		name  string
		login func(f *lockFixture, did pgtype.UUID) func(pgx.Tx) error
	}{
		{name: "password", login: func(f *lockFixture, did pgtype.UUID) func(pgx.Tx) error {
			return func(tx pgx.Tx) error {
				_, err := sqlc.New(tx).CreateHubSession(f.ctx, sqlc.CreateHubSessionParams{
					HubUserDid: did, VerifiedPasswordHash: "old-hash",
					SessionTokenHash: randomHash(f),
					ExpiresAt:        dbvalue.Timestamp(time.Now().Add(time.Hour)),
					TenantID:         "sgp",
				})
				return err
			}
		}},
		{name: "totp", login: func(f *lockFixture, did pgtype.UUID) func(pgx.Tx) error {
			token := f.challenge(did)
			return func(tx pgx.Tx) error {
				q := sqlc.New(tx)
				challenge, err := q.GetHubLoginChallenge(f.ctx, token)
				if err != nil {
					return err
				}
				_, err = q.CompleteHubTOTPLogin(f.ctx, sqlc.CompleteHubTOTPLoginParams{
					LastTotpTimestep: pgtype.Int8{Int64: 100, Valid: true}, HubUserDid: did,
					HubLoginChallengeID: challenge.HubLoginChallengeID,
					SessionTokenHash:    randomHash(f),
					ExpiresAt:           dbvalue.Timestamp(time.Now().Add(time.Hour)),
					TenantID:            "sgp",
				})
				return err
			}
		}},
		{name: "recovery code", login: func(f *lockFixture, did pgtype.UUID) func(pgx.Tx) error {
			token := f.challenge(did)
			code := randomHash(f)
			f.exec(`INSERT INTO vetchium.hub_totp_recovery_codes
                (hub_user_did, code_hash) VALUES ($1, $2)`, did, code)
			return func(tx pgx.Tx) error {
				q := sqlc.New(tx)
				challenge, err := q.GetHubLoginChallenge(f.ctx, token)
				if err != nil {
					return err
				}
				_, err = q.CompleteHubRecoveryCodeLogin(f.ctx, sqlc.CompleteHubRecoveryCodeLoginParams{
					HubUserDid: did, RecoveryCodeHash: code,
					HubLoginChallengeID: challenge.HubLoginChallengeID,
					SessionTokenHash:    randomHash(f),
					ExpiresAt:           dbvalue.Timestamp(time.Now().Add(time.Hour)),
					TenantID:            "sgp",
				})
				return err
			}
		}},
	}
	// The sequence of the change-password handler: lock the user, then change.
	change := func(f *lockFixture, tx pgx.Tx, did pgtype.UUID) error {
		q := sqlc.New(tx)
		if _, err := q.LockHubUserCredentialMutation(f.ctx, did); err != nil {
			return err
		}
		changed, err := q.ChangeHubPassword(f.ctx, sqlc.ChangeHubPasswordParams{
			PasswordHash: "new-hash", HubUserDid: did,
			CurrentHubSessionID: f.uuid(), TenantID: "sgp",
		})
		if err == nil && !changed {
			err = errors.New("password not changed")
		}
		return err
	}
	sessions := func(f *lockFixture, did pgtype.UUID) int {
		return f.count(`SELECT count(*)::int FROM vetchium.hub_sessions
            WHERE hub_user_did = $1`, did)
	}
	for _, path := range paths {
		t.Run(path.name+"/change first", func(t *testing.T) {
			f := newLockFixture(t)
			did := f.user()
			login := path.login(f, did)
			changing, signingIn := f.begin(), f.begin()
			if err := change(f, changing, did); err != nil {
				t.Fatal(err)
			}
			done := f.waiter(signingIn, func() error { return login(signingIn) })
			f.commit(changing)
			if err := <-done; !errors.Is(err, pgx.ErrNoRows) {
				t.Fatalf("sign-in with the old credential = %v", err)
			}
			f.commit(signingIn)
			if n := sessions(f, did); n != 0 {
				t.Fatalf("sessions = %d, want 0", n)
			}
		})
		t.Run(path.name+"/sign-in first", func(t *testing.T) {
			f := newLockFixture(t)
			did := f.user()
			login := path.login(f, did)
			signingIn, changing := f.begin(), f.begin()
			if err := login(signingIn); err != nil {
				t.Fatal(err)
			}
			done := f.waiter(changing, func() error { return change(f, changing, did) })
			f.commit(signingIn)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			f.commit(changing)
			if n := sessions(f, did); n != 0 {
				t.Fatalf("sessions = %d, want 0", n)
			}
		})
	}
}

func randomHash(f *lockFixture) []byte {
	id := f.uuid()
	sum := sha256.Sum256(id.Bytes[:])
	return sum[:]
}

// challenge turns on TOTP for the user and returns the token hash of a login
// challenge that the old password created.
func (f *lockFixture) challenge(did pgtype.UUID) []byte {
	f.t.Helper()
	token := randomHash(f)
	f.exec(`UPDATE vetchium.hub_users SET totp_enabled = true,
        totp_secret_ciphertext = '\x00' WHERE hub_user_did = $1`, did)
	f.exec(`INSERT INTO vetchium.hub_login_challenges
        (hub_user_did, token_hash, expires_at)
        VALUES ($1, $2, now() + interval '5 minutes')`, did, token)
	return token
}

// Counted limits stay exact: the second of two requests for the last place
// waits for the first and then finds no place.
func TestCountedLimitsStayExactIntegration(t *testing.T) {
	t.Run("seats", func(t *testing.T) {
		f := newLockFixture(t)
		orgDID, userID := f.org()
		invite := func(tx pgx.Tx) (string, error) {
			q := sqlc.New(tx)
			policy, err := q.LockOrgSeatPolicy(f.ctx, orgDID)
			if err != nil {
				return "", err
			}
			id := f.uuid()
			rows, err := q.InviteOrgUsers(f.ctx, sqlc.InviteOrgUsersParams{
				OrgDid: orgDID, InvitedBy: userID, SeatLimit: 2,
				EmailAddresses: []string{fmt.Sprintf("u%s@%s",
					dbvalue.FormatUUID(id)[24:], policy.Domain)},
				InvitationIds: []pgtype.UUID{id}, TokenHashes: [][]byte{randomHash(f)},
				PayloadCiphertexts: [][]byte{[]byte("payload")},
				Permissions:        []string{}, TenantID: "sgp",
				ExpiresAt: dbvalue.Timestamp(time.Now().Add(time.Hour)),
			})
			if err != nil || len(rows) != 1 {
				return "", fmt.Errorf("invite: %d rows, %w", len(rows), err)
			}
			return rows[0].Outcome, nil
		}
		first, second := f.begin(), f.begin()
		if outcome, err := invite(first); err != nil || outcome != "invited" {
			t.Fatalf("first = %q, %v", outcome, err)
		}
		var outcome string
		done := f.waiter(second, func() (err error) {
			outcome, err = invite(second)
			return err
		})
		f.commit(first)
		if err := <-done; err != nil || outcome != "limit-reached" {
			t.Fatalf("second = %q, %v", outcome, err)
		}
	})

	t.Run("Contacts of the day", func(t *testing.T) {
		f := newLockFixture(t)
		orgDID, userID := f.org()
		day := pgtype.Date{Time: time.Now().UTC().Truncate(24 * time.Hour), Valid: true}
		counted := func(tx pgx.Tx, person pgtype.UUID) (int32, error) {
			q := sqlc.New(tx)
			if _, err := q.LockOrgForContacts(f.ctx, orgDID); err != nil {
				return 0, err
			}
			before, err := q.CountOrgContactsCreatedOn(f.ctx, sqlc.CountOrgContactsCreatedOnParams{
				OrgDid: orgDID, Day: day,
			})
			if err != nil {
				return 0, err
			}
			_, err = q.CreateOrgContact(f.ctx, sqlc.CreateOrgContactParams{
				OrgDid: orgDID, HubUserDid: person, DisplayName: "Person",
				Handle: "abcdefgh-" + dbvalue.FormatUUID(person)[25:], ActorID: userID, Day: day,
				TenantID: "sgp",
			})
			return before, err
		}
		first, second := f.begin(), f.begin()
		if before, err := counted(first, f.uuid()); err != nil || before != 0 {
			t.Fatalf("first = %d, %v", before, err)
		}
		var before int32
		person := f.uuid()
		done := f.waiter(second, func() (err error) {
			before, err = counted(second, person)
			return err
		})
		f.commit(first)
		if err := <-done; err != nil || before != 1 {
			t.Fatalf("count the second request sees = %d, %v", before, err)
		}
	})

	t.Run("profile entries", func(t *testing.T) {
		f := newLockFixture(t)
		did := f.user()
		add := func(tx pgx.Tx, n int) error {
			_, err := tx.Exec(f.ctx, `INSERT INTO vetchium.hub_websites
                (hub_user_did, website_url) VALUES ($1, $2)`,
				did, fmt.Sprintf("https://example.com/%d", n))
			return err
		}
		setup := f.begin()
		for n := range 9 {
			if err := add(setup, n); err != nil {
				t.Fatal(err)
			}
		}
		f.commit(setup)
		first, second := f.begin(), f.begin()
		if err := add(first, 9); err != nil {
			t.Fatal(err)
		}
		done := f.waiter(second, func() error { return add(second, 10) })
		f.commit(first)
		var pgErr *pgconn.PgError
		if err := <-done; !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("eleventh website = %v", err)
		}
	})
}
