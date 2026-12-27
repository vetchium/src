package hubrepeats

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"

	"backend/internal/shardtest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/events"
	"backend/internal/postid"
)

type fixture struct {
	t        *testing.T
	ctx      context.Context
	owner    *pgxpool.Pool
	receiver *events.Receiver
	users    []pgtype.UUID
	postIDs  []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	owner := shardtest.OwnerPool(t, databaseURL)
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	app, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	f := &fixture{t: t, ctx: ctx, owner: owner}
	t.Cleanup(f.cleanUp)
	registry := events.NewRegistry()
	RegisterEvents(registry)
	f.receiver = events.NewReceiver(events.ReceiverConfig{
		Pool: app, TenantID: "sgp", Source: "mesh-api", Registry: registry,
		Shards: shardtest.Receiving("sgp"),
	})
	return f
}

func (f *fixture) cleanUp() {
	ctx := context.Background()
	for _, did := range f.users {
		for _, sql := range []string{
			`DELETE FROM vetchium.federation_inbox WHERE destination_principal_did = $1`,
			`DELETE FROM vetchium.hub_user_count_deltas WHERE hub_user_did = $1`,
			`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1`,
		} {
			_, _ = f.owner.Exec(ctx, sql, did)
		}
	}
	for _, id := range f.postIDs {
		_, _ = f.owner.Exec(ctx, `DELETE FROM vetchium.hub_post_count_deltas
            WHERE post_id = $1`, id)
		_, _ = f.owner.Exec(ctx, `DELETE FROM vetchium.federation_event_watermarks
            WHERE aggregate_id = $1`, id)
	}
}

func (f *fixture) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.owner.Exec(f.ctx, sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) scalar(sql string, args ...any) string {
	f.t.Helper()
	var value string
	if err := f.owner.QueryRow(f.ctx, sql, args...).Scan(&value); err != nil {
		f.t.Fatal(err)
	}
	return value
}

// applyCounts runs the count job's statements until the deltas of this
// fixture's posts and users are gone, as the worker does (PST-RPL-014). Tests
// share one database, so another test's apply can hold some of the rows for a
// moment; the loop waits for them.
func (f *fixture) applyCounts() {
	f.t.Helper()
	q := sqlc.New(f.owner)
	deadline := time.Now().Add(10 * time.Second)
	for {
		numbers, err := q.ListHubCountDeltaShards(f.ctx)
		if err != nil {
			f.t.Fatal(err)
		}
		for _, number := range numbers {
			if _, err := q.ApplyHubPostCountDeltas(f.ctx,
				sqlc.ApplyHubPostCountDeltasParams{
					CountryShardID: number, Batch: 1000,
				}); err != nil {
				f.t.Fatal(err)
			}
			if _, err := q.ApplyHubUserCountDeltas(f.ctx,
				sqlc.ApplyHubUserCountDeltasParams{
					CountryShardID: number, Batch: 1000,
				}); err != nil {
				f.t.Fatal(err)
			}
		}
		if f.scalar(`SELECT ((SELECT count(*) FROM vetchium.hub_post_count_deltas
            WHERE post_id = ANY($1)) + (SELECT count(*)
            FROM vetchium.hub_user_count_deltas
            WHERE hub_user_did = ANY($2)))::text`, f.postIDs, f.users) == "0" {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatal("count deltas were not applied")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fixture) newUser() pgtype.UUID {
	f.t.Helper()
	did, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	raw := hex.EncodeToString(did.Bytes[10:])
	f.exec(`INSERT INTO vetchium.hub_users
        (hub_user_did, handle, email_address, email_digest, display_name,
         password_hash, resident_country, hub_plan_oid)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Repeater',
                'test-hash', 'SG', 'hub-free-tier')`,
		did, raw[:8]+"-"+raw[:11], "repeats-"+dbvalue.FormatUUID(did)+"@example.com")
	f.users = append(f.users, did)
	return did
}

func (f *fixture) newID() string {
	f.t.Helper()
	id, err := postid.New()
	if err != nil {
		f.t.Fatal(err)
	}
	f.postIDs = append(f.postIDs, id)
	return id
}

// newPost inserts a live post of owner; set adds a SQL assignment list.
func (f *fixture) newPost(owner pgtype.UUID, set string) string {
	f.t.Helper()
	id := f.newID()
	f.exec(`INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did, kind, body)
        VALUES ($1, $2, 'post', 'a post')`, id, owner)
	if set != "" {
		f.exec(`UPDATE vetchium.hub_posts SET `+set+` WHERE post_id = $1`, id)
	}
	return id
}

func handleOf(did pgtype.UUID) hub.HubHandle {
	raw := hex.EncodeToString(did.Bytes[10:])
	return hub.HubHandle(raw[:8] + "-" + raw[:11])
}

func didOf(did pgtype.UUID) hub.HubUserDID { return hub.HubUserDID(dbvalue.FormatUUID(did)) }

func (f *fixture) deliver(
	kind federationspec.EventKind, destination pgtype.UUID, quote string,
	version int64, payload any,
) federationspec.EventDeliveryOutcome {
	f.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	eventID, err := dbvalue.NewUUID()
	if err != nil {
		f.t.Fatal(err)
	}
	outcome, err := f.receiver.Receive(f.ctx, events.Event{
		EventID: eventID, SourceTenantID: "sgp", Kind: kind,
		SourceCountryShardID:      shardtest.Number,
		DestinationCountryShardID: shardtest.Number,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: destination,
		},
		AggregateType: federationspec.AggregateHubPost, AggregateID: quote,
		AggregateVersion: version, Payload: body,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return outcome
}

func (f *fixture) repeated(
	owner, repeater pgtype.UUID, original, repeat string, version int64,
) federationspec.EventDeliveryOutcome {
	return f.deliver(federationspec.HubPostRepeatedKind, owner, repeat, version,
		federationspec.HubPostRepeatedPayload{
			OriginalPostID: hubposts.PostID(original), RepeatPostID: hubposts.PostID(repeat),
			RepeaterHubUserDID: didOf(repeater), RepeaterHandle: handleOf(repeater),
			CreatedAt: time.Now().UTC(),
		})
}

func (f *fixture) unrepeated(
	owner, repeater pgtype.UUID, original, repeat string, version int64,
) federationspec.EventDeliveryOutcome {
	return f.deliver(federationspec.HubPostUnrepeatedKind, owner, repeat, version,
		federationspec.HubPostUnrepeatedPayload{
			OriginalPostID: hubposts.PostID(original), RepeatPostID: hubposts.PostID(repeat),
			RepeaterHubUserDID: didOf(repeater),
		})
}

func (f *fixture) count(post string) string {
	f.applyCounts()
	return f.scalar(`SELECT COALESCE(max(repeat_count), 0)::text
        FROM vetchium.hub_post_counters WHERE post_id = $1`, post)
}

func (f *fixture) rows(post string) string {
	return f.scalar(`SELECT count(*)::text
        FROM vetchium.hub_post_repeats WHERE target_post_id = $1`, post)
}

func TestRepeatedInsertsAndCountsOnceIntegration(t *testing.T) {
	f := newFixture(t)
	owner, repeater := f.newUser(), f.newUser()
	original := f.newPost(owner, "")
	repeat := f.newID()
	if got := f.repeated(owner, repeater, original, repeat, 1); got != federationspec.EventApplied {
		t.Fatalf("repeated: %s", got)
	}
	if got := f.count(original) + " " + f.rows(original); got != "1 1" {
		t.Fatalf("count and rows = %s", got)
	}
	if got := f.scalar(`SELECT repeater_country_shard_id::text
        FROM vetchium.hub_post_repeats WHERE repeat_post_id = $1`,
		repeat); got != "103" {
		t.Fatalf("repeater number = %s", got)
	}
	// A replay of the same Repeat counts nothing more.
	f.repeated(owner, repeater, original, repeat, 1)
	if got := f.count(original) + " " + f.rows(original); got != "1 1" {
		t.Fatalf("after replay = %s", got)
	}
}

func TestRepeatedRecordsNothingForAMissingOrRemovedOriginalIntegration(t *testing.T) {
	f := newFixture(t)
	owner, repeater := f.newUser(), f.newUser()
	removed := f.newPost(owner, `state = 'removed', body = NULL, removed_at = now()`)
	f.repeated(owner, repeater, removed, f.newID(), 1)
	if got := f.rows(removed); got != "0" {
		t.Fatalf("removed original rows = %s", got)
	}
	f.repeated(owner, repeater, f.newID(), f.newID(), 1)
	elsewhere := f.newPost(f.newUser(), "")
	f.repeated(owner, repeater, elsewhere, f.newID(), 1)
	if got := f.rows(elsewhere); got != "0" {
		t.Fatalf("another owner's post rows = %s", got)
	}
}

func TestBlockedRepeaterRecordsNothingIntegration(t *testing.T) {
	f := newFixture(t)
	owner, repeater := f.newUser(), f.newUser()
	f.exec(`INSERT INTO vetchium.hub_relationships (local_hub_user_did, remote_hub_user_did,
            remote_handle, remote_country_shard_id, is_blocked, blocked_at)
        VALUES ($1, $2, 'repeater', 103, true, now())`, owner, repeater)
	original := f.newPost(owner, "")
	f.repeated(owner, repeater, original, f.newID(), 1)
	if got := f.count(original) + " " + f.rows(original); got != "0 0" {
		t.Fatalf("block refusal = %s", got)
	}
}

func TestTheOwnerRepeatingTheirOwnPostIsCountedIntegration(t *testing.T) {
	f := newFixture(t)
	owner := f.newUser()
	original := f.newPost(owner, "")
	if got := f.repeated(owner, owner, original, f.newID(), 1); got != federationspec.EventApplied {
		t.Fatalf("repeated: %s", got)
	}
	if got := f.count(original) + " " + f.rows(original); got != "1 1" {
		t.Fatalf("own repeat = %s", got)
	}
}

func TestUnrepeatedLowersTheCountOnceIntegration(t *testing.T) {
	f := newFixture(t)
	owner, repeater := f.newUser(), f.newUser()
	original := f.newPost(owner, "")
	repeat := f.newID()
	f.repeated(owner, repeater, original, repeat, 1)
	if got := f.unrepeated(owner, repeater, original, repeat, 2); got != federationspec.EventApplied {
		t.Fatalf("unrepeated: %s", got)
	}
	if got := f.count(original) + " " + f.rows(original); got != "0 0" {
		t.Fatalf("after unrepeat = %s", got)
	}
	// A second unrepeated, with a later version, lowers nothing.
	other := f.newID()
	f.repeated(owner, f.newUser(), original, other, 1)
	f.unrepeated(owner, repeater, original, repeat, 3)
	if got := f.count(original) + " " + f.rows(original); got != "1 1" {
		t.Fatalf("second unrepeat changed %s", got)
	}
}

func TestUnrepeatedIgnoresAnotherRepeatersRowIntegration(t *testing.T) {
	f := newFixture(t)
	owner, repeater, stranger := f.newUser(), f.newUser(), f.newUser()
	original := f.newPost(owner, "")
	repeat := f.newID()
	f.repeated(owner, repeater, original, repeat, 1)
	f.unrepeated(owner, stranger, original, repeat, 2)
	if got := f.count(original) + " " + f.rows(original); got != "1 1" {
		t.Fatalf("a stranger's unrepeat changed %s", got)
	}
}

func TestALateRepeatedAfterUnrepeatedIsSupersededIntegration(t *testing.T) {
	f := newFixture(t)
	owner, repeater := f.newUser(), f.newUser()
	original := f.newPost(owner, "")
	repeat := f.newID()
	if got := f.unrepeated(owner, repeater, original, repeat, 2); got != federationspec.EventApplied {
		t.Fatalf("unrepeated: %s", got)
	}
	if got := f.repeated(owner, repeater, original, repeat, 1); got != federationspec.EventSuperseded {
		t.Fatalf("late repeated: %s", got)
	}
	if got := f.count(original) + " " + f.rows(original); got != "0 0" {
		t.Fatalf("late repeated changed %s", got)
	}
}

// A removal that commits after the receiver read the original live, but
// before the insert, leaves no Repeat row (PST-RPL-013).
func TestRepeatInsertRefusesAnOriginalRemovedAfterTheReadIntegration(t *testing.T) {
	f := newFixture(t)
	owner, repeater := f.newUser(), f.newUser()
	original := f.newPost(owner, "")
	tx, err := f.owner.Begin(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	q := sqlc.New(tx)
	read, err := q.GetHubPostForQuote(f.ctx, original)
	if err != nil || read.State != sqlc.VetchiumHubPostStateLive {
		t.Fatalf("read = %+v, %v", read, err)
	}
	f.exec(`UPDATE vetchium.hub_posts SET state = 'removed', body = NULL,
        removed_at = now() WHERE post_id = $1`, original)
	inserted, err := q.InsertHubPostRepeat(f.ctx, sqlc.InsertHubPostRepeatParams{
		TargetPostID: original, RepeaterHubUserDid: repeater,
		RepeaterHandle: string(handleOf(repeater)), RepeaterCountryShardID: shardtest.Number,
		RepeatPostID: f.newID(),
	})
	if err != nil || inserted != 0 {
		t.Fatalf("insert = %d, %v, want 0 rows", inserted, err)
	}
}
