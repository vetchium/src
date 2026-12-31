package agencyconversations

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"backend/internal/shardtest"
	"backend/internal/shardtx"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"

	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/agencycontacts"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
)

// listed gives the agency the sourcing Listing that a first note needs.
func (f *fixture) listed(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO vetchium.org_listings (org_listing_id, org_did,
            capability_oid, listing_state, headline, description,
            service_worldwide, service_countries, languages, check_types)
        VALUES (gen_random_uuid(), $1, 'sourcing', 'listed', 'Scouting',
            'We scout.', true, '{}', '{en}', '{}')`, f.orgDID)
}

// addNote writes a note on the person as the Orgs portal does, in tx.
func (f *fixture) addNote(ctx context.Context, tx pgx.Tx, hubDID pgtype.UUID) (bool, error) {
	q := sqlc.New(tx)
	year, month, day := time.Now().UTC().Date()
	_, created, err := agencycontacts.LockForNote(ctx, q, sqlc.CreateOrgContactParams{
		OrgDid: f.orgDID, HubUserDid: hubDID, DisplayName: "Ada King",
		Handle: handleOf(hubDID), ActorID: f.userID,
		Day: pgtype.Date{
			Time: time.Date(year, month, day, 0, 0, 0, 0, time.UTC), Valid: true,
		},
		TenantID: "usa1",
	})
	if err != nil {
		return false, err
	}
	row, err := q.AddOrgContactNote(ctx, sqlc.AddOrgContactNoteParams{
		NoteLimit: 200, HubUserDid: hubDID, ActorID: f.userID,
		NoteText: "Met at a meetup", TenantID: "usa1", OrgDid: f.orgDID,
	})
	if err == nil && !row.NoteNumber.Valid {
		err = fmt.Errorf("no note written")
	}
	return created, err
}

func (f *fixture) note(ctx context.Context, hubDID pgtype.UUID) (bool, error) {
	tx, err := shardtx.Begin(ctx, f.app, shardtest.Number)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	created, err := f.addNote(ctx, tx, hubDID)
	if err != nil {
		return false, err
	}
	return created, tx.Commit(ctx)
}

// chatRequest is hubRequest for a goroutine: it returns its failure.
func (f *fixture) chatRequest(ctx context.Context, hubDID, commandID pgtype.UUID) error {
	body, err := json.Marshal(federationspec.HubChatRequestPayload{
		AgencyOrgDID: f.agencyDID(), HubUserDID: hubUser(hubDID),
		HubUserDisplayName: "Ada King",
		HubUserHandle:      hub.HubHandle(handleOf(hubDID)),
		ConsumerDomain:     "client.example", OpeningNumber: 7,
		WindowSeconds: ninetyDays,
	})
	if err != nil {
		return err
	}
	response, err := f.executor.Execute(ctx, commands.Command{
		CommandID: commandID, CorrelationID: commandID, SourceTenantID: "sgp",
		InitiatorCountryShardID: shardtest.Sender,
		AuthorityCountryShardID: shardtest.Number,
		Kind:                    federationspec.HubChatRequestKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalOrg, DID: f.orgDID,
		},
		AggregateID: f.aggregate(hubDID), Payload: body,
	})
	if err == nil && response.Status != http.StatusOK {
		err = fmt.Errorf("status %d: %s", response.Status, response.Body)
	}
	return err
}

// holdOrg keeps the Org lock until the test ends.
func (f *fixture) holdOrg(t *testing.T, ctx context.Context) {
	t.Helper()
	tx, err := shardtx.Begin(ctx, f.app, shardtest.Number)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := sqlc.New(tx).LockOrgForContacts(ctx, f.orgDID); err != nil {
		t.Fatal(err)
	}
}

// waiter runs work, which uses tx, and returns once tx waits for a lock.
func (f *fixture) waiter(t *testing.T, tx pgx.Tx, work func() error) <-chan error {
	t.Helper()
	pid := int32(tx.Conn().PgConn().PID())
	done := make(chan error, 1)
	go func() { done <- work() }()
	for {
		var waiting bool
		if err := f.owner.QueryRow(context.Background(), `SELECT EXISTS (
                SELECT 1 FROM pg_stat_activity
                WHERE pid = $1 AND wait_event_type = 'Lock')`, pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return done
		}
		select {
		case err := <-done:
			t.Fatalf("the statement did not wait: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (f *fixture) contactCounts(t *testing.T, hubDID pgtype.UUID) string {
	t.Helper()
	return f.scalar(t, `SELECT concat_ws(' ',
        (SELECT count(*) FROM vetchium.org_contacts
         WHERE org_did = $1 AND hub_user_did = $2),
        (SELECT COALESCE(sum(created), 0) FROM vetchium.org_contact_creations
         WHERE org_did = $1))`, f.orgDID, hubDID)
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func TestAContactThatExistsTakesNoOrgLockIntegration(t *testing.T) {
	f := newFixture(t)
	f.sourcing(t)
	ctx := testContext(t)
	noted, asking := newID(t), newID(t)
	f.contact(t, noted, 0, false)
	f.holdOrg(t, ctx)
	if created, err := f.note(ctx, noted); err != nil || created {
		t.Fatalf("note on an existing Contact = %t, %v", created, err)
	}
	// A Hub user's chat request takes no Org lock, with or without a Contact.
	if err := f.chatRequest(ctx, asking, newID(t)); err != nil {
		t.Fatalf("chat request = %v", err)
	}
	if err := f.chatRequest(ctx, noted, newID(t)); err != nil {
		t.Fatalf("chat request to an existing Contact = %v", err)
	}
}

func TestTwoFirstNotesCreateOneContactIntegration(t *testing.T) {
	f := newFixture(t)
	f.listed(t)
	ctx := testContext(t)
	hubDID := newID(t)
	first, err := shardtx.Begin(ctx, f.app, shardtest.Number)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(ctx) }()
	second, err := shardtx.Begin(ctx, f.app, shardtest.Number)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = second.Rollback(ctx) }()
	if created, err := f.addNote(ctx, first, hubDID); err != nil || !created {
		t.Fatalf("first note = %t, %v", created, err)
	}
	var created bool
	done := f.waiter(t, second, func() (err error) {
		created, err = f.addNote(ctx, second, hubDID)
		return err
	})
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || created {
		t.Fatalf("second note = %t, %v", created, err)
	}
	if err := second.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.contactCounts(t, hubDID); got != "1 1" {
		t.Fatalf("Contacts and counted creations = %s, want 1 1", got)
	}
}

// A note whose Contact a chat request is creating counts nothing toward the
// daily cap.
func TestANoteBehindAChatRequestCountsNothingIntegration(t *testing.T) {
	f := newFixture(t)
	f.listed(t)
	ctx := testContext(t)
	hubDID := newID(t)
	request, err := shardtx.Begin(ctx, f.app, shardtest.Number)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = request.Rollback(ctx) }()
	row, err := sqlc.New(request).CreateOrgContactForHubRequest(ctx,
		sqlc.CreateOrgContactForHubRequestParams{
			OrgDid: f.orgDID, HubUserDid: hubDID, DisplayName: "Ada King",
			Handle: handleOf(hubDID), TenantID: "usa1", Source: "test",
			IdempotencyKey: dbvalue.Text("chat-request"),
		})
	if err != nil || row.CreatedRows != 1 {
		t.Fatalf("chat request Contact = %+v, %v", row, err)
	}
	noting, err := shardtx.Begin(ctx, f.app, shardtest.Number)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = noting.Rollback(ctx) }()
	var created bool
	done := f.waiter(t, noting, func() (err error) {
		created, err = f.addNote(ctx, noting, hubDID)
		return err
	})
	if err := request.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil || created {
		t.Fatalf("note = %t, %v", created, err)
	}
	if err := noting.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := f.contactCounts(t, hubDID); got != "1 0" {
		t.Fatalf("Contacts and counted creations = %s, want 1 0", got)
	}
}

func TestANoteAndAChatRequestDoNotDeadlockIntegration(t *testing.T) {
	f := newFixture(t)
	f.sourcing(t)
	f.listed(t)
	ctx := testContext(t)
	for range 20 {
		hubDID, commandID := newID(t), newID(t)
		errs := make(chan error, 2)
		go func() {
			_, err := f.note(ctx, hubDID)
			errs <- err
		}()
		go func() { errs <- f.chatRequest(ctx, hubDID, commandID) }()
		for range 2 {
			if err := <-errs; err != nil {
				t.Fatal(err)
			}
		}
		if got := f.scalar(t, `SELECT concat_ws(' ', last_note_number,
                last_request_number) FROM vetchium.org_contacts
            WHERE org_did = $1 AND hub_user_did = $2`, f.orgDID, hubDID); got != "1 1" {
			t.Fatalf("note and request numbers = %s", got)
		}
	}
}
