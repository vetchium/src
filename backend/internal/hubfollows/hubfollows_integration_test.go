package hubfollows

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"backend/internal/shardkeys"
	"backend/internal/shardtest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"
	"github.com/vetchium/src/typespec/hub"
	hubposts "github.com/vetchium/src/typespec/hub/posts"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/federation/events"
	"backend/internal/postid"
	"backend/internal/shardtx"
)

type fixture struct {
	t        *testing.T
	ctx      context.Context
	owner    *pgxpool.Pool
	app      *pgxpool.Pool
	executor *commands.Executor
	sender   *commands.Sender
	receiver *events.Receiver
	users    []pgtype.UUID
}

// refusingRelay fails the test: every authority here is local.
type refusingRelay struct{ t *testing.T }

func (r refusingRelay) Execute(
	context.Context, federationspec.RelayCommandRequest,
) (commands.Response, error) {
	r.t.Error("a local authority must not use the relay")
	return commands.Response{}, errors.New("relay used")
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
	f := &fixture{t: t, ctx: ctx, owner: owner, app: app}
	t.Cleanup(f.cleanUp)
	registry := commands.NewRegistry()
	Register(registry)
	f.executor = commands.NewExecutor(commands.ExecutorConfig{
		Pool: app, TenantID: "sgp", Registry: registry,
		Shards: shardtest.All("sgp"),
	})
	f.sender = commands.NewSender(commands.SenderConfig{
		Pool: app, TenantID: "sgp", Source: "hub-api", Executor: f.executor,
		Relay: refusingRelay{t},
		ResultKeys: map[commands.OwnerType]shardkeys.Source{
			commands.OwnerHubUser: shardtest.Keys(
				sha256.Sum256([]byte("hub follows test")),
			),
		},
	})
	eventRegistry := events.NewRegistry()
	RegisterEvents(eventRegistry)
	f.receiver = events.NewReceiver(events.ReceiverConfig{
		Pool: app, TenantID: "sgp", Source: "mesh-api", Registry: eventRegistry,
		Shards: shardtest.Holders{
			directoryspec.CountryShardID(shardtest.Number): "sgp",
			104: "sgp", 105: "sgp",
		},
	})
	return f
}

func (f *fixture) cleanUp() {
	ctx := context.Background()
	for _, did := range f.users {
		for _, sql := range []string{
			`DELETE FROM vetchium.audit_events WHERE subject_hub_user_did = $1
                OR actor_id = $1::text`,
			`DELETE FROM vetchium.federation_operations
             WHERE owner_principal_id = $1::text`,
			`DELETE FROM vetchium.federation_outbox
             WHERE destination_principal_did = $1`,
			`DELETE FROM vetchium.federation_inbox
             WHERE destination_principal_did = $1`,
			`DELETE FROM vetchium.federation_command_ledger
             WHERE aggregate_id = $1::text`,
			`DELETE FROM vetchium.federation_event_watermarks
             WHERE aggregate_id = $1::text`,
			`DELETE FROM vetchium.hub_user_count_deltas WHERE hub_user_did = $1`,
			`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1`,
		} {
			var arg any = did
			if strings.Contains(sql, "::text") {
				arg = dbvalue.FormatUUID(did)
			}
			_, _ = f.owner.Exec(ctx, sql, arg)
		}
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
            WHERE hub_user_did = ANY($2)))::text`, []string{}, f.users) == "0" {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatal("count deltas were not applied")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *fixture) newUser() User {
	f.t.Helper()
	return f.newUserIn(shardtest.Number)
}

// newUserIn is newUser for a user of the country_shard number.
func (f *fixture) newUserIn(number int32) User {
	f.t.Helper()
	did, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	raw := hex.EncodeToString(did.Bytes[10:])
	handle := raw[:8] + "-" + raw[:11]
	f.exec(`INSERT INTO vetchium.hub_users
        (hub_user_did, handle, email_address, email_digest, display_name,
         password_hash, resident_country, hub_plan_oid, country_shard_id)
        VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Follower',
                'test-hash', 'SG', 'hub-free-tier', $4)`,
		did, handle, "follows-"+dbvalue.FormatUUID(did)+"@example.com", number)
	f.users = append(f.users, did)
	return User{DID: did, Handle: handle, CountryShardID: number}
}

func mustUUID(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *fixture) key() string {
	return "hub-follows-idempotency-" + dbvalue.FormatUUID(mustUUID(f.t))
}

func (f *fixture) numberOf(user User) int32 {
	f.t.Helper()
	number, err := strconv.Atoi(f.scalar(`SELECT country_shard_id::text
        FROM vetchium.hub_users WHERE hub_user_did = $1`, user.DID))
	if err != nil {
		f.t.Fatal(err)
	}
	return int32(number)
}

// send follows with the browser API's request shape.
func (f *fixture) send(
	follower, followee User, seq int64, now time.Time,
) (commands.Outcome, error) {
	f.t.Helper()
	digest := sha256.Sum256([]byte(dbvalue.FormatUUID(followee.DID)))
	number := f.numberOf(follower)
	return f.sender.Send(f.ctx, commands.Request{
		Kind: federationspec.HubFollowSetKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalHubUser, DID: followee.DID,
		},
		AggregateID: dbvalue.FormatUUID(follower.DID),
		Owner: commands.Owner{
			CountryShardID: number,
			Type:           commands.OwnerHubUser, ID: dbvalue.FormatUUID(follower.DID),
		},
		IdempotencyKey: common.IdempotencyKey(f.key()), RequestDigest: digest[:],
		Payload: Payload(follower, followee, seq),
		Prepare: Prepare("sgp", now, follower, followee, seq),
	})
}

// follow sends the next follow and fails unless it settled as following.
func (f *fixture) follow(follower, followee User) commands.Outcome {
	f.t.Helper()
	seq := f.copySeq(follower, followee) + 1
	outcome, err := f.send(follower, followee, seq, time.Now())
	if err != nil || outcome.State != commands.StateSucceeded {
		f.t.Fatalf("follow = %+v, %v", outcome, err)
	}
	return outcome
}

func (f *fixture) copySeq(follower, followee User) int64 {
	f.t.Helper()
	var seq int64
	err := f.owner.QueryRow(f.ctx, `SELECT follow_seq
        FROM vetchium.hub_relationship_copies
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		follower.DID, followee.DID).Scan(&seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return seq
}

// copyState reads the follower's copy as "state:seq:blocked_by_remote".
func (f *fixture) copyState(follower, followee User) string {
	f.t.Helper()
	var state string
	err := f.owner.QueryRow(f.ctx, `SELECT follow_state::text || ':' || follow_seq
        || ':' || blocked_by_remote::text
        FROM vetchium.hub_relationship_copies
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		follower.DID, followee.DID).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		return "gone"
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return state
}

// authorityState reads the followed user's row as "follower:seq:blocked:count".
func (f *fixture) authorityState(followee, follower User) string {
	f.t.Helper()
	f.applyCounts()
	return f.scalar(`SELECT COALESCE((SELECT r.is_follower::text || ':' || r.follower_seq
            || ':' || r.is_blocked::text
            FROM vetchium.hub_relationships AS r
            WHERE r.local_hub_user_did = $1 AND r.remote_hub_user_did = $2),
            'none') || ':' || (SELECT COALESCE(max(follower_count), 0)
            FROM vetchium.hub_user_counters WHERE hub_user_did = $1)`, followee.DID, follower.DID)
}

func (f *fixture) auditCount(action string, entityID string) string {
	f.t.Helper()
	return f.scalar(`SELECT count(*)::text FROM vetchium.audit_events
        WHERE action = $1 AND entity_id = $2`, action, entityID)
}

func (f *fixture) inTx(run func(q *sqlc.Queries) error) {
	f.t.Helper()
	tx, err := shardtx.Begin(f.ctx, f.app, shardtest.Number)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	if err := run(sqlc.New(tx)); err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) newPost(author User, at time.Time, state string) string {
	f.t.Helper()
	id, err := postid.New()
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO vetchium.hub_posts
        (post_id, author_hub_user_did, kind, body, state, created_at, removed_at)
        VALUES ($1, $2, 'post', NULLIF($3::text, ''),
            $4::text::vetchium.hub_post_state, $5::timestamptz,
            CASE WHEN $4::text = 'removed' THEN $5::timestamptz END)`,
		id, author.DID, map[bool]string{true: "", false: "a post"}[state == "removed"],
		state, at)
	return id
}

func problemType(t *testing.T, body []byte) string {
	t.Helper()
	var problem struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &problem); err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(problem.Type, "vetchium-problem-details/")
}

func (f *fixture) deliver(
	kind federationspec.EventKind, destination pgtype.UUID,
	aggregate federationspec.AggregateType, aggregateID string, version int64,
	payload any,
) federationspec.EventDeliveryOutcome {
	f.t.Helper()
	return f.deliverID(mustUUID(f.t), kind, destination, aggregate, aggregateID,
		version, payload)
}

func (f *fixture) deliverID(
	id pgtype.UUID, kind federationspec.EventKind, destination pgtype.UUID,
	aggregate federationspec.AggregateType, aggregateID string, version int64,
	payload any,
) federationspec.EventDeliveryOutcome {
	f.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	outcome, err := f.receiver.Receive(f.ctx, events.Event{
		EventID: id, SourceTenantID: "sgp", Kind: kind,
		SourceCountryShardID:      shardtest.Number,
		DestinationCountryShardID: shardtest.Number,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: destination,
		},
		AggregateType: aggregate, AggregateID: aggregateID,
		AggregateVersion: version, Payload: body,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return outcome
}

// deliverToShard delivers an event addressed to shardtest.Number.
func (f *fixture) deliverToShard(
	kind federationspec.EventKind, aggregate federationspec.AggregateType,
	aggregateID string, version int64, payload any,
) federationspec.EventDeliveryOutcome {
	f.t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatal(err)
	}
	outcome, err := f.receiver.Receive(f.ctx, events.Event{
		EventID: mustUUID(f.t), SourceTenantID: "sgp", Kind: kind,
		SourceCountryShardID:      shardtest.Number,
		DestinationCountryShardID: shardtest.Number,
		AggregateType:             aggregate, AggregateID: aggregateID,
		AggregateVersion: version, Payload: body,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return outcome
}

func didOf(user User) hub.HubUserDID { return hub.HubUserDID(dbvalue.FormatUUID(user.DID)) }

func (f *fixture) ended(
	id pgtype.UUID, follower, followee User, seq int64,
) federationspec.EventDeliveryOutcome {
	return f.deliverID(id, federationspec.HubFollowEndedKind, followee.DID,
		federationspec.AggregateHubFollow, dbvalue.FormatUUID(follower.DID), seq,
		federationspec.HubFollowEndedPayload{
			FollowerHubUserDID: didOf(follower), FolloweeHubUserDID: didOf(followee),
			FollowSeq: seq,
		})
}

// changed delivers hub-relationship-changed from an authority whose
// follower_seq for remote is followerSeq.
func (f *fixture) changed(
	owner, remote User, version int64, blocked bool, followerSeq int64,
) federationspec.EventDeliveryOutcome {
	return f.deliver(federationspec.HubRelationshipChangedKind, remote.DID,
		federationspec.AggregateHubRelationship, dbvalue.FormatUUID(owner.DID),
		version, federationspec.HubRelationshipChangedPayload{
			OwnerHubUserDID: didOf(owner), OwnerHandle: hub.HubHandle(owner.Handle),
			OwnerCountryShardID: directoryspec.CountryShardID(owner.CountryShardID),
			RemoteHubUserDID:    didOf(remote), Blocked: blocked,
			FollowerSeq: followerSeq,
		})
}

// outboxEvent is one stored event of the authority's tenant.
type outboxEvent struct {
	id      pgtype.UUID
	version int64
	payload []byte
}

// outbox lists the events of kind addressed to destination, oldest version
// first.
func (f *fixture) outbox(kind string, destination User) []outboxEvent {
	f.t.Helper()
	rows, err := f.owner.Query(f.ctx, `SELECT event_id, aggregate_version,
        payload_bytes FROM vetchium.federation_outbox
        WHERE kind = $1 AND destination_principal_did = $2
        ORDER BY aggregate_version`, kind, destination.DID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var found []outboxEvent
	for rows.Next() {
		var event outboxEvent
		if err := rows.Scan(&event.id, &event.version, &event.payload); err != nil {
			f.t.Fatal(err)
		}
		found = append(found, event)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatal(err)
	}
	return found
}

// deliverStored delivers an event the authority enqueued, as the deliverer
// would.
func (f *fixture) deliverStored(
	kind federationspec.EventKind, aggregate federationspec.AggregateType,
	aggregateID string, destination User, event outboxEvent,
) federationspec.EventDeliveryOutcome {
	f.t.Helper()
	outcome, err := f.receiver.Receive(f.ctx, events.Event{
		EventID: event.id, SourceTenantID: "sgp", Kind: kind,
		SourceCountryShardID:      shardtest.Number,
		DestinationCountryShardID: shardtest.Number,
		Destination: events.Principal{
			Type: directoryspec.PrincipalHubUser, DID: destination.DID,
		},
		AggregateType: aggregate, AggregateID: aggregateID,
		AggregateVersion: event.version, Payload: event.payload,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return outcome
}

// execute runs the follow command of seq at the authority, as the relay
// would after the follower's region recovered.
func (f *fixture) execute(follower, followee User, seq int64) commands.Response {
	f.t.Helper()
	body, err := json.Marshal(Payload(follower, followee, seq))
	if err != nil {
		f.t.Fatal(err)
	}
	id := mustUUID(f.t)
	response, err := f.executor.Execute(f.ctx, commands.Command{
		CommandID: id, CorrelationID: id, SourceTenantID: "sgp",
		InitiatorCountryShardID: f.numberOf(follower),
		Kind:                    federationspec.HubFollowSetKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalHubUser, DID: followee.DID,
		},
		AggregateID: dbvalue.FormatUUID(follower.DID), Payload: body,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return response
}

func (f *fixture) pendingCopy(follower, followee User, seq int64) {
	f.exec(`INSERT INTO vetchium.hub_relationship_copies
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         remote_country_shard_id, follow_state, follow_seq, followed_at)
        VALUES ($1, $2, $3, $5, 'pending', $4, now())`,
		follower.DID, followee.DID, followee.Handle, seq, followee.CountryShardID)
}

func (f *fixture) block(owner, other User) {
	f.t.Helper()
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Block(f.ctx, q, "sgp", "", owner, other)
		return err
	})
}

func (f *fixture) unblock(owner, other User) {
	f.t.Helper()
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unblock(f.ctx, q, "sgp", "", owner, other)
		return err
	})
}

func (f *fixture) relationshipEvent(
	kind federationspec.EventKind, owner, other User, version int64,
) outboxEvent {
	f.t.Helper()
	for _, event := range f.outbox(string(kind), other) {
		if event.version == version {
			return event
		}
	}
	f.t.Fatalf("no %s event of version %d", kind, version)
	return outboxEvent{}
}

func TestFollowCountsAnswersLatestPostsAndAuditsIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for i := 0; i < 22; i++ {
		f.newPost(followee, base.Add(time.Duration(i)*time.Minute), "live")
	}
	f.newPost(followee, base.Add(time.Hour), "removed")

	outcome := f.follow(follower, followee)
	var result federationspec.HubFollowSetResult
	if err := json.Unmarshal(outcome.Response.Body, &result); err != nil ||
		!result.Following || len(result.Posts) != 20 {
		t.Fatalf("result = %s (%v)", outcome.Response.Body, err)
	}
	for i := 1; i < len(result.Posts); i++ {
		if result.Posts[i].CreatedAt.After(result.Posts[i-1].CreatedAt) {
			t.Fatalf("posts are not newest first at %d", i)
		}
	}
	if got := f.authorityState(followee, follower); got != "true:1:false:1" {
		t.Fatalf("authority = %s", got)
	}
	if got := f.copyState(follower, followee); got != "following:1:false" {
		t.Fatalf("copy = %s", got)
	}
	for _, check := range []struct{ action, entity string }{
		{"hub.follow.requested", dbvalue.FormatUUID(followee.DID)},
		{"hub.follow.accepted", dbvalue.FormatUUID(follower.DID)},
		{"hub.follow.settled", dbvalue.FormatUUID(followee.DID)},
	} {
		if got := f.auditCount(check.action, check.entity); got != "1" {
			t.Fatalf("%s audit events = %s", check.action, got)
		}
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_follow_log
        WHERE hub_user_did = $1`, follower.DID); got != "1" {
		t.Fatalf("follow log rows = %s", got)
	}
}

func TestLowerOrEqualSequenceIsANoOpAndABlockedFollowerIsRefusedIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	execute := func(seq int64) commands.Response {
		body, err := json.Marshal(Payload(follower, followee, seq))
		if err != nil {
			t.Fatal(err)
		}
		id := mustUUID(t)
		response, err := f.executor.Execute(f.ctx, commands.Command{
			CommandID: id, CorrelationID: id, SourceTenantID: "sgp",
			InitiatorCountryShardID: f.numberOf(follower),
			Kind:                    federationspec.HubFollowSetKind,
			Authority: commands.Principal{
				Type: directoryspec.PrincipalHubUser, DID: followee.DID,
			},
			AggregateID: dbvalue.FormatUUID(follower.DID), Payload: body,
		})
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	if got := execute(3); got.Status != 200 {
		t.Fatalf("first follow = %d %s", got.Status, got.Body)
	}
	for _, seq := range []int64{1, 3} {
		if got := execute(seq); got.Status != 200 {
			t.Fatalf("seq %d = %d", seq, got.Status)
		}
	}
	if got := f.authorityState(followee, follower); got != "true:3:false:1" {
		t.Fatalf("authority after repeats = %s", got)
	}
	if got := f.auditCount("hub.follow.accepted", dbvalue.FormatUUID(follower.DID)); got != "1" {
		t.Fatalf("a no-op wrote audit events: %s", got)
	}

	f.inTx(func(q *sqlc.Queries) error {
		_, err := Block(f.ctx, q, "sgp", "", followee, follower)
		return err
	})
	if got := f.authorityState(followee, follower); got != "false:3:true:0" {
		t.Fatalf("authority after block = %s", got)
	}
	refused := execute(4)
	if refused.Status != 403 || problemType(t, refused.Body) != "hub-follow-refused" {
		t.Fatalf("blocked follow = %d %s", refused.Status, refused.Body)
	}
}

// A suspended user takes no follower (MOD-USR-003).
func TestFollowOfASuspendedUserIsRefusedIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.exec(`UPDATE vetchium.hub_users SET hub_user_state = 'disabled'
        WHERE hub_user_did = $1`, followee.DID)
	outcome, err := f.send(follower, followee, 1, time.Now())
	if err != nil || outcome.State != commands.StateFailed ||
		problemType(t, outcome.Response.Body) != "hub-follow-refused" {
		t.Fatalf("follow = %+v %s, %v", outcome, outcome.Response.Body, err)
	}
}

func TestSettleRefusalSetsRejectedAndOnlyTheEventSetsBlockedByRemoteIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Block(f.ctx, q, "sgp", "", followee, follower)
		return err
	})
	outcome, err := f.send(follower, followee, 1, time.Now())
	if err != nil || outcome.State != commands.StateFailed ||
		problemType(t, outcome.Response.Body) != "hub-follow-refused" {
		t.Fatalf("follow = %+v, %v", outcome, err)
	}
	// The stored refusal is unversioned: only the block event sets the flag.
	if got := f.copyState(follower, followee); got != "rejected:1:false" {
		t.Fatalf("copy = %s", got)
	}
	if got := f.changed(followee, follower, 2, true, 0); got != federationspec.EventApplied {
		t.Fatalf("block event = %s", got)
	}
	if got := f.copyState(follower, followee); got != "rejected:1:true" {
		t.Fatalf("copy after the block event = %s", got)
	}
}

func TestRefusalSettleAfterANewerUnblockEventLeavesBlockedByRemoteFalseIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.exec(`INSERT INTO vetchium.hub_relationship_copies
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         remote_country_shard_id, follow_state, follow_seq, followed_at)
        VALUES ($1, $2, $3, 103, 'pending', 1, now())`,
		follower.DID, followee.DID, followee.Handle)
	// The unblock event overtakes the stored refusal of the earlier block.
	if got := f.changed(followee, follower, 3, false, 0); got != federationspec.EventApplied {
		t.Fatalf("unblock event = %s", got)
	}
	f.settleOutcome(follower, followee, commands.Outcome{
		State: commands.StateFailed,
		Response: commands.Response{
			Body: []byte(`{"type":"vetchium-problem-details/hub-follow-refused"}`),
		},
	})
	if got := f.copyState(follower, followee); got != "rejected:1:false" {
		t.Fatalf("copy = %s", got)
	}
}

func TestPrepareRefusalsFollowTheDocumentedOrderIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	now := time.Now()
	refusal := func(seq int64) string {
		outcome, err := f.send(follower, followee, seq, now)
		if err != nil {
			t.Fatal(err)
		}
		if outcome.State != commands.StateFailed {
			return "state " + string(rune('0'+outcome.State))
		}
		return problemType(t, outcome.Response.Body)
	}

	// A stale sequence is a conflict even when other refusals apply.
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Block(f.ctx, q, "sgp", "", follower, followee)
		return err
	})
	if got := refusal(5); got != "hub-follow-conflict" {
		t.Fatalf("stale seq = %s", got)
	}
	if got := refusal(1); got != "hub-follow-blocked-by-you" {
		t.Fatalf("blocked followee = %s", got)
	}
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unblock(f.ctx, q, "sgp", "", follower, followee)
		return err
	})

	f.exec(`INSERT INTO vetchium.hub_follow_log (hub_user_did, followed_at)
        SELECT $1, now() - interval '1 hour' FROM generate_series(1, $2)`,
		follower.DID, DailyFollowLimit)
	if got := refusal(1); got != "hub-follow-limit-reached" {
		t.Fatalf("200 follows a day = %s", got)
	}
	f.exec(`UPDATE vetchium.hub_follow_log SET followed_at = now() - interval '25 hours'
        WHERE hub_user_did = $1`, follower.DID)

	// 5,000 follows block a new one.
	f.exec(`INSERT INTO vetchium.hub_relationship_copies
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         remote_country_shard_id, follow_state, follow_seq, followed_at)
        SELECT $1, gen_random_uuid(), 'other', 103, 'following', 1, now()
        FROM generate_series(1, $2)`, follower.DID, MaxFollowing)
	if got := refusal(1); got != "hub-follow-limit-reached" {
		t.Fatalf("5,000 follows = %s", got)
	}
	f.exec(`DELETE FROM vetchium.hub_relationship_copies
        WHERE local_hub_user_did = $1 AND remote_hub_user_did <> $2`,
		follower.DID, followee.DID)

	// A refused Prepare stores nothing.
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.federation_operations
        WHERE owner_principal_id = $1::text`, dbvalue.FormatUUID(follower.DID)); got != "0" {
		t.Fatalf("operations after refusals = %s", got)
	}

	// A follow deletes the mute of the followed user.
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Mute(f.ctx, q, "sgp", "", follower, followee)
		return err
	})
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_user_mutes
        WHERE muter_hub_user_did = $1`, follower.DID); got != "1" {
		t.Fatalf("mutes before follow = %s", got)
	}
	f.follow(follower, followee)
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_user_mutes
        WHERE muter_hub_user_did = $1`, follower.DID); got != "0" {
		t.Fatalf("mutes after follow = %s", got)
	}
}

func TestFollowThenBlockEndsRejectedWhicheverArrivesFirstIntegration(t *testing.T) {
	f := newFixture(t)

	// The block event lands while the copy is still pending: the late settle
	// finds no pending copy and changes nothing.
	follower, followee := f.newUser(), f.newUser()
	f.exec(`INSERT INTO vetchium.hub_relationship_copies
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         remote_country_shard_id, follow_state, follow_seq, followed_at)
        VALUES ($1, $2, $3, 103, 'pending', 1, now())`,
		follower.DID, followee.DID, followee.Handle)
	if got := f.changed(followee, follower, 2, true, 1); got != federationspec.EventApplied {
		t.Fatalf("block event = %s", got)
	}
	// An active copy raises follow_seq so the command still on its way is a
	// no-op at the authority.
	if got := f.copyState(follower, followee); got != "rejected:2:true" {
		t.Fatalf("copy after the block event = %s", got)
	}
	f.inTx(func(q *sqlc.Queries) error {
		rows, err := q.SettleHubFollow(f.ctx, sqlc.SettleHubFollowParams{
			LocalHubUserDid: follower.DID, RemoteHubUserDid: followee.DID,
			FollowSeq: 1, FollowState: sqlc.VetchiumHubFollowStateFollowing,
		})
		if rows != 0 {
			t.Fatalf("late settle changed %d rows", rows)
		}
		return err
	})
	if got := f.copyState(follower, followee); got != "rejected:2:true" {
		t.Fatalf("copy after the late settle = %s", got)
	}

	// The settle lands first, then the block event.
	follower, followee = f.newUser(), f.newUser()
	f.follow(follower, followee)
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Block(f.ctx, q, "sgp", "", followee, follower)
		return err
	})
	if got := f.changed(followee, follower, 2, true, 1); got != federationspec.EventApplied {
		t.Fatalf("block event = %s", got)
	}
	if got := f.copyState(follower, followee); got != "rejected:2:true" {
		t.Fatalf("copy after the settle then the block = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "false:1:true:0" {
		t.Fatalf("authority = %s", got)
	}
}

func TestFollowEndedClearsOnceAndOlderOrRepeatedEventsDoNothingIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.follow(follower, followee)
	if got := f.authorityState(followee, follower); got != "true:1:false:1" {
		t.Fatalf("authority = %s", got)
	}

	id := mustUUID(t)
	if got := f.ended(id, follower, followee, 2); got != federationspec.EventApplied {
		t.Fatalf("unfollow event = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "false:2:false:0" {
		t.Fatalf("authority after unfollow = %s", got)
	}
	if got := f.ended(id, follower, followee, 2); got != federationspec.EventDuplicate {
		t.Fatalf("redelivery = %s", got)
	}
	if got := f.ended(mustUUID(t), follower, followee, 1); got != federationspec.EventSuperseded {
		t.Fatalf("older event = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "false:2:false:0" {
		t.Fatalf("authority after repeats = %s", got)
	}
	// Another event above the sequence changes nothing: the count was
	// already reduced.
	if got := f.ended(mustUUID(t), follower, followee, 4); got != federationspec.EventApplied {
		t.Fatalf("later event = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "false:4:false:0" {
		t.Fatalf("authority after a later unfollow = %s", got)
	}
}

func TestFollowEndedBeforeItsFollowCommandLeavesTheCommandANoOpIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	if got := f.ended(mustUUID(t), follower, followee, 2); got != federationspec.EventApplied {
		t.Fatalf("unfollow event = %s", got)
	}
	body, err := json.Marshal(Payload(follower, followee, 1))
	if err != nil {
		t.Fatal(err)
	}
	id := mustUUID(t)
	response, err := f.executor.Execute(f.ctx, commands.Command{
		CommandID: id, CorrelationID: id, SourceTenantID: "sgp",
		InitiatorCountryShardID: f.numberOf(follower),
		Kind:                    federationspec.HubFollowSetKind,
		Authority: commands.Principal{
			Type: directoryspec.PrincipalHubUser, DID: followee.DID,
		},
		AggregateID: dbvalue.FormatUUID(follower.DID), Payload: body,
	})
	if err != nil || response.Status != 200 {
		t.Fatalf("late follow = %+v, %v", response, err)
	}
	if got := f.authorityState(followee, follower); got != "false:2:false:0" {
		t.Fatalf("authority = %s", got)
	}
}

func TestScrubClearsTheRowAnEndedEventCreatedBeforeItsCommandIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	if got := f.ended(mustUUID(t), follower, followee, 2); got != federationspec.EventApplied {
		t.Fatalf("unfollow event = %s", got)
	}
	f.age("hub_relationships", followee.DID, follower.DID)
	if _, err := sqlc.New(f.owner).ScrubIdleHubRelationships(f.ctx,
		sqlc.ScrubIdleHubRelationshipsParams{CountryShardID: shardtest.Number, Batch: 1000}); err != nil {
		t.Fatal(err)
	}
	got := f.scalar(`SELECT remote_handle || '|' || remote_country_shard_id
        FROM vetchium.hub_relationships
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		followee.DID, follower.DID)
	if got != "|0" {
		t.Fatalf("handle and number after the scrub = %q, want empty and 0", got)
	}
}

func TestUnfollowEndsTheCopyAndEnqueuesTheEventIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()

	// A user with no copy changes nothing and writes nothing.
	f.inTx(func(q *sqlc.Queries) error {
		changed, err := Unfollow(f.ctx, q, "sgp", follower.DID, followee.DID)
		if changed {
			t.Fatal("unfollow of an unknown user changed something")
		}
		return err
	})
	f.follow(follower, followee)
	f.inTx(func(q *sqlc.Queries) error {
		changed, err := Unfollow(f.ctx, q, "sgp", follower.DID, followee.DID)
		if !changed {
			t.Fatal("unfollow changed nothing")
		}
		return err
	})
	if got := f.copyState(follower, followee); got != "none:2:false" {
		t.Fatalf("copy = %s", got)
	}
	if got := f.scalar(`SELECT count(*)::text || ':' || max(aggregate_version)::text
        FROM vetchium.federation_outbox
        WHERE kind = 'hub-follow-ended' AND destination_principal_did = $1`,
		followee.DID); got != "1:2" {
		t.Fatalf("outbox = %s", got)
	}
	// A second unfollow is a no-op.
	f.inTx(func(q *sqlc.Queries) error {
		changed, err := Unfollow(f.ctx, q, "sgp", follower.DID, followee.DID)
		if changed {
			t.Fatal("repeat unfollow changed something")
		}
		return err
	})
	if got := f.auditCount("hub.follow.ended", dbvalue.FormatUUID(followee.DID)); got != "1" {
		t.Fatalf("hub.follow.ended events = %s", got)
	}
}

func TestBlockEndsFollowsBothWaysAndUnblockRestoresNoneIntegration(t *testing.T) {
	f := newFixture(t)
	blocker, other := f.newUser(), f.newUser()
	f.follow(other, blocker)
	f.follow(blocker, other)
	if got := f.authorityState(blocker, other); got != "true:1:false:1" {
		t.Fatalf("authority = %s", got)
	}

	f.inTx(func(q *sqlc.Queries) error {
		changed, err := Block(f.ctx, q, "sgp", "", blocker, other)
		if !changed {
			t.Fatal("block changed nothing")
		}
		return err
	})
	if got := f.authorityState(blocker, other); got != "false:1:true:0" {
		t.Fatalf("authority after block = %s", got)
	}
	if got := f.copyState(blocker, other); got != "none:2:false" {
		t.Fatalf("blocker's own follow = %s", got)
	}
	if got := f.scalar(`SELECT string_agg(kind, ',' ORDER BY kind)
        FROM vetchium.federation_outbox WHERE destination_principal_did = $1`,
		other.DID); got != "hub-follow-ended,hub-relationship-changed" {
		t.Fatalf("events to the blocked user = %s", got)
	}
	// A repeat block changes nothing.
	f.inTx(func(q *sqlc.Queries) error {
		changed, err := Block(f.ctx, q, "sgp", "", blocker, other)
		if changed {
			t.Fatal("repeat block changed something")
		}
		return err
	})

	f.inTx(func(q *sqlc.Queries) error {
		changed, err := Unblock(f.ctx, q, "sgp", "", blocker, other)
		if !changed {
			t.Fatal("unblock changed nothing")
		}
		return err
	})
	if got := f.authorityState(blocker, other); got != "false:1:false:0" {
		t.Fatalf("authority after unblock = %s", got)
	}
	if got := f.changed(blocker, other, 2, true, 1); got != federationspec.EventApplied {
		t.Fatalf("block event = %s", got)
	}
	if got := f.copyState(other, blocker); got != "rejected:2:true" {
		t.Fatalf("other's copy after block = %s", got)
	}
	if got := f.changed(blocker, other, 3, false, 1); got != federationspec.EventApplied {
		t.Fatalf("unblock event = %s", got)
	}
	if got := f.copyState(other, blocker); got != "none:2:false" {
		t.Fatalf("other's copy after unblock = %s", got)
	}
}

func TestUnblockEventMovesRejectedToNoneIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.follow(follower, followee)
	f.changed(followee, follower, 2, true, 1)
	if got := f.copyState(follower, followee); got != "rejected:2:true" {
		t.Fatalf("copy = %s", got)
	}
	f.changed(followee, follower, 3, false, 1)
	if got := f.copyState(follower, followee); got != "none:2:false" {
		t.Fatalf("copy after unblock = %s", got)
	}
}

func TestMuteEndsTheMutersFollowIntegration(t *testing.T) {
	f := newFixture(t)
	muter, muted := f.newUser(), f.newUser()
	f.follow(muter, muted)
	f.inTx(func(q *sqlc.Queries) error {
		created, err := Mute(f.ctx, q, "sgp", "", muter, muted)
		if !created {
			t.Fatal("mute was not new")
		}
		return err
	})
	if got := f.copyState(muter, muted); got != "none:2:false" {
		t.Fatalf("copy after mute = %s", got)
	}
	f.inTx(func(q *sqlc.Queries) error {
		created, err := Mute(f.ctx, q, "sgp", "", muter, muted)
		if created {
			t.Fatal("repeat mute was new")
		}
		return err
	})
}

func (f *fixture) timelineCount(reader, author User) int {
	f.t.Helper()
	var n int
	if err := f.owner.QueryRow(f.ctx, `SELECT count(*)
        FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1 AND author_hub_user_did = $2`,
		reader.DID, author.DID).Scan(&n); err != nil {
		f.t.Fatal(err)
	}
	return n
}

func (f *fixture) postAdded(
	author User, postID string, at time.Time, version int64,
) federationspec.EventDeliveryOutcome {
	return f.deliverToShard(federationspec.HubTimelinePostAddedKind,
		federationspec.AggregateHubPost, postID, version,
		federationspec.HubTimelinePostAddedPayload{
			AuthorHubUserDID: didOf(author), AuthorHandle: hub.HubHandle(author.Handle),
			AuthorCountryShardID: directoryspec.CountryShardID(author.CountryShardID),
			PostID:               hubposts.PostID(postID), PostCreatedAt: at,
		})
}

func TestFollowBackfillUnfollowAndBlockEventManageTimelineEntriesIntegration(t *testing.T) {
	f := newFixture(t)
	reader, author, other := f.newUser(), f.newUser(), f.newUser()
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for i := 0; i < 22; i++ {
		f.newPost(author, base.Add(time.Duration(i)*time.Minute), "live")
	}
	f.newPost(other, base, "live")

	f.follow(reader, author)
	if got := f.timelineCount(reader, author); got != 20 {
		t.Fatalf("backfilled entries = %d, want 20", got)
	}
	if got := f.scalar(`SELECT DISTINCT author_handle || ':' || author_country_shard_id
        FROM vetchium.hub_timeline_entries WHERE reader_hub_user_did = $1`,
		reader.DID); got != author.Handle+":103" {
		t.Fatalf("entry author = %s", got)
	}

	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unfollow(f.ctx, q, "sgp", reader.DID, author.DID)
		return err
	})
	if got := f.timelineCount(reader, author); got != 0 {
		t.Fatalf("entries after unfollow = %d", got)
	}

	// The block receiver deletes the blocker's entries for the blocked user.
	f.follow(reader, author)
	if got := f.timelineCount(reader, author); got != 20 {
		t.Fatalf("entries after refollow = %d", got)
	}
	f.changed(author, reader, 2, true, 1)
	if got := f.timelineCount(reader, author); got != 0 {
		t.Fatalf("entries after block = %d", got)
	}
}

func TestTimelinePostAddedInsertsOnlyForAFollowingCopyIntegration(t *testing.T) {
	f := newFixture(t)
	reader, author := f.newUser(), f.newUser()
	postID := f.newPost(author, time.Now().UTC(), "live")
	at := time.Now().UTC().Truncate(time.Second)

	// No copy at all.
	if got := f.postAdded(author, postID, at, 1); got != federationspec.EventApplied {
		t.Fatalf("outcome = %s", got)
	}
	if got := f.timelineCount(reader, author); got != 0 {
		t.Fatalf("entries without a copy = %d", got)
	}

	f.follow(reader, author)
	f.exec(`DELETE FROM vetchium.hub_timeline_entries WHERE reader_hub_user_did = $1`,
		reader.DID)
	second := f.newPost(author, time.Now().UTC(), "live")
	f.postAdded(author, second, at, 1)
	if got := f.timelineCount(reader, author); got != 1 {
		t.Fatalf("entries for a following copy = %d", got)
	}
	// A repeat of the same post is a no-op.
	f.postAdded(author, second, at, 2)
	if got := f.timelineCount(reader, author); got != 1 {
		t.Fatalf("entries after a repeat = %d", got)
	}

	// A none copy takes no entry.
	f.exec(`UPDATE vetchium.hub_relationship_copies
        SET follow_state = 'none', followed_at = NULL
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		reader.DID, author.DID)
	third := f.newPost(author, time.Now().UTC(), "live")
	f.postAdded(author, third, at, 1)
	if got := f.timelineCount(reader, author); got != 1 {
		t.Fatalf("entries after the follow ended = %d", got)
	}
	// A rejected copy takes no entry either.
	f.exec(`UPDATE vetchium.hub_relationship_copies
        SET follow_state = 'rejected', followed_at = NULL
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		reader.DID, author.DID)
	fourth := f.newPost(author, time.Now().UTC(), "live")
	f.postAdded(author, fourth, at, 1)
	if got := f.timelineCount(reader, author); got != 1 {
		t.Fatalf("entries for a rejected copy = %d", got)
	}
}

// One event addressed to a number reaches every reader of the number whose
// copy of the author is following or pending, and nobody else (PST-TL-005).
func TestTimelinePostAddedReachesEveryFollowingAndPendingReaderIntegration(t *testing.T) {
	f := newFixture(t)
	author := f.newUser()
	postID := f.newPost(author, time.Now().UTC(), "live")
	at := time.Now().UTC().Truncate(time.Second)
	following, pending := f.newUser(), f.newUser()
	none, rejected, blocked, stranger := f.newUser(), f.newUser(), f.newUser(), f.newUser()
	for _, reader := range []User{following, pending, none, rejected} {
		f.follow(reader, author)
	}
	for state, reader := range map[string]User{"pending": pending, "none": none, "rejected": rejected} {
		f.exec(`UPDATE vetchium.hub_relationship_copies
            SET follow_state = $3::vetchium.hub_follow_state,
                followed_at = CASE WHEN $3 = 'pending' THEN now() END
            WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
			reader.DID, author.DID, state)
	}
	// A reader the author blocked has no active copy.
	f.follow(blocked, author)
	f.changed(author, blocked, 2, true, 1)
	f.exec(`DELETE FROM vetchium.hub_timeline_entries WHERE author_hub_user_did = $1`,
		author.DID)

	body, err := json.Marshal(federationspec.HubTimelinePostAddedPayload{
		AuthorHubUserDID: didOf(author), AuthorHandle: hub.HubHandle(author.Handle),
		AuthorCountryShardID: directoryspec.CountryShardID(author.CountryShardID),
		PostID:               hubposts.PostID(postID), PostCreatedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	event := events.Event{
		EventID: mustUUID(t), SourceTenantID: "sgp",
		SourceCountryShardID:      shardtest.Number,
		Kind:                      federationspec.HubTimelinePostAddedKind,
		DestinationCountryShardID: shardtest.Number,
		AggregateType:             federationspec.AggregateHubPost,
		AggregateID:               postID, AggregateVersion: 1, Payload: body,
	}
	outcome, err := f.receiver.Receive(f.ctx, event)
	if err != nil || outcome != federationspec.EventApplied {
		t.Fatalf("outcome = %s, %v", outcome, err)
	}
	for name, test := range map[string]struct {
		reader User
		want   int
	}{
		"following": {following, 1}, "pending": {pending, 1}, "none": {none, 0},
		"rejected": {rejected, 0}, "blocked": {blocked, 0}, "stranger": {stranger, 0},
	} {
		if got := f.timelineCount(test.reader, author); got != test.want {
			t.Errorf("%s reader has %d entries, want %d", name, got, test.want)
		}
	}
	// A second delivery of the event, and a new event of the same version
	// for the same post, change nothing.
	if outcome, err := f.receiver.Receive(f.ctx, event); err != nil ||
		outcome != federationspec.EventDuplicate {
		t.Fatalf("second delivery = %s, %v", outcome, err)
	}
	event.EventID = mustUUID(t)
	if outcome, err := f.receiver.Receive(f.ctx, event); err != nil ||
		outcome != federationspec.EventSuperseded {
		t.Fatalf("same version again = %s, %v", outcome, err)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_timeline_entries
        WHERE author_hub_user_did = $1`, author.DID); got != "2" {
		t.Fatalf("entries = %s, want 2", got)
	}
	// One watermark for the post and the number, not one for each reader.
	if got := f.scalar(`SELECT string_agg(country_shard_id::text, ',')
        FROM vetchium.federation_shard_event_watermarks
        WHERE kind = 'hub-timeline-post-added' AND aggregate_id = $1`,
		postID); got != strconv.Itoa(int(shardtest.Number)) {
		t.Fatalf("watermarks = %s, want 1", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.federation_event_watermarks
        WHERE kind = 'hub-timeline-post-added' AND aggregate_id = $1`, postID); got != "0" {
		t.Fatalf("principal watermarks = %s, want 0", got)
	}
}

// Each number gets its own event of one post: each reaches its own readers
// only, once, and a redelivery changes nothing.
func TestTimelinePostAddedReachesTheReadersOfItsNumberOnlyIntegration(t *testing.T) {
	f := newFixture(t)
	author := f.newUser()
	postID := f.newPost(author, time.Now().UTC(), "live")
	readers := map[int32]User{104: f.newUserIn(104), 105: f.newUserIn(105)}
	for number, reader := range readers {
		f.exec(`INSERT INTO vetchium.hub_relationship_copies
            (local_hub_user_did, remote_hub_user_did, remote_handle,
             remote_country_shard_id, follow_state, follow_seq, followed_at,
             country_shard_id)
            VALUES ($1, $2, $3, 103, 'following', 1, now(), $4)`,
			reader.DID, author.DID, author.Handle, number)
	}
	body, err := json.Marshal(federationspec.HubTimelinePostAddedPayload{
		AuthorHubUserDID: didOf(author), AuthorHandle: hub.HubHandle(author.Handle),
		AuthorCountryShardID: directoryspec.CountryShardID(author.CountryShardID),
		PostID:               hubposts.PostID(postID),
		PostCreatedAt:        time.Now().UTC().Truncate(time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	entries := func(reader User) string {
		return f.scalar(`SELECT COALESCE(
                string_agg(country_shard_id::text, ','), '')
            FROM vetchium.hub_timeline_entries WHERE reader_hub_user_did = $1`,
			reader.DID)
	}
	for _, number := range []int32{104, 105} {
		event := events.Event{
			EventID: mustUUID(t), SourceTenantID: "sgp",
			SourceCountryShardID:      shardtest.Number,
			Kind:                      federationspec.HubTimelinePostAddedKind,
			DestinationCountryShardID: number,
			AggregateType:             federationspec.AggregateHubPost,
			AggregateID:               postID, AggregateVersion: 1, Payload: body,
		}
		outcome, err := f.receiver.Receive(f.ctx, event)
		if err != nil || outcome != federationspec.EventApplied {
			t.Fatalf("number %d: outcome = %s, %v", number, outcome, err)
		}
		if number == 104 && entries(readers[105]) != "" {
			t.Fatal("an event reached a reader of another number")
		}
		outcome, err = f.receiver.Receive(f.ctx, event)
		if err != nil || outcome != federationspec.EventDuplicate {
			t.Fatalf("number %d: redelivery = %s, %v", number, outcome, err)
		}
	}
	for number, reader := range readers {
		if got := entries(reader); got != strconv.Itoa(int(number)) {
			t.Errorf("reader of number %d has entries of %q", number, got)
		}
	}
}

// A follower's relationship holds the follower's number, where the fan-out
// sends the author's posts.
func TestFollowStoresTheFollowersNumberIntegration(t *testing.T) {
	f := newFixture(t)
	reader, author := f.newUserIn(104), f.newUser()
	f.follow(reader, author)
	if got := f.scalar(`SELECT remote_country_shard_id::text
        FROM vetchium.hub_relationships
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		author.DID, reader.DID); got != "104" {
		t.Fatalf("follower number = %s, want 104", got)
	}
}

// An unfollow commits its copy change and entry delete in one transaction,
// so an event received after it adds nothing (PST-TL-007).
func TestTimelinePostAddedAfterAnUnfollowAddsNothingIntegration(t *testing.T) {
	f := newFixture(t)
	reader, author := f.newUser(), f.newUser()
	f.follow(reader, author)
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unfollow(f.ctx, q, "sgp", reader.DID, author.DID)
		return err
	})
	postID := f.newPost(author, time.Now().UTC(), "live")
	f.postAdded(author, postID, time.Now().UTC().Truncate(time.Second), 1)
	if got := f.timelineCount(reader, author); got != 0 {
		t.Fatalf("entries after an unfollow = %d", got)
	}
}

// settleOutcome runs the Settle hook for the follower's pending follow with
// follow_seq 1.
func (f *fixture) settleOutcome(follower, followee User, outcome commands.Outcome) {
	f.t.Helper()
	payload, err := json.Marshal(Payload(follower, followee, 1))
	if err != nil {
		f.t.Fatal(err)
	}
	tx, err := shardtx.Begin(f.ctx, f.app, shardtest.Number)
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	if err := settle(f.ctx, tx, commands.Command{
		SourceTenantID: "sgp", Payload: payload,
	}, mustUUID(f.t), outcome); err != nil {
		f.t.Fatal(err)
	}
	if err := tx.Commit(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func TestTimelinePostAddedWhilePendingIsKeptOnSettleAndDeletedWhenTheFollowEndsIntegration(t *testing.T) {
	f := newFixture(t)
	at := time.Now().UTC().Truncate(time.Second)
	pending := func(reader, author User) {
		f.exec(`INSERT INTO vetchium.hub_relationship_copies
            (local_hub_user_did, remote_hub_user_did, remote_handle,
             remote_country_shard_id, follow_state, follow_seq, followed_at)
            VALUES ($1, $2, $3, 103, 'pending', 1, now())`,
			reader.DID, author.DID, author.Handle)
	}
	succeeded := func(posts ...federationspec.HubFollowBackfillPost) commands.Outcome {
		body, err := json.Marshal(federationspec.HubFollowSetResult{
			Following: true, Posts: posts,
		})
		if err != nil {
			t.Fatal(err)
		}
		return commands.Outcome{
			State: commands.StateSucceeded, Response: commands.Response{Body: body},
		}
	}

	// The post made after the accept arrives before the settle and stays.
	reader, author := f.newUser(), f.newUser()
	pending(reader, author)
	postID := f.newPost(author, at, "live")
	if got := f.postAdded(author, postID, at, 1); got != federationspec.EventApplied {
		t.Fatalf("outcome = %s", got)
	}
	if got := f.timelineCount(reader, author); got != 1 {
		t.Fatalf("entries while pending = %d", got)
	}
	f.settleOutcome(reader, author, succeeded())
	if got := f.copyState(reader, author); got != "following:1:false" {
		t.Fatalf("copy = %s", got)
	}
	if got := f.timelineCount(reader, author); got != 1 {
		t.Fatalf("entries after a successful settle = %d", got)
	}

	// A follow that settles as none or rejected removes the entry.
	for name, outcome := range map[string]commands.Outcome{
		"unavailable": {State: commands.StateUnavailable},
		"refused": {
			State: commands.StateFailed,
			Response: commands.Response{
				Body: []byte(`{"type":"vetchium-problem-details/hub-follow-refused"}`),
			},
		},
	} {
		reader, author := f.newUser(), f.newUser()
		pending(reader, author)
		other := f.newPost(author, at, "live")
		f.postAdded(author, other, at, 1)
		if got := f.timelineCount(reader, author); got != 1 {
			t.Fatalf("%s: entries while pending = %d", name, got)
		}
		f.settleOutcome(reader, author, outcome)
		if got := f.timelineCount(reader, author); got != 0 {
			t.Fatalf("%s: entries after the follow ended = %d", name, got)
		}
	}
}

func TestTimelinePostAddedDoesNotTrimIntegration(t *testing.T) {
	f := newFixture(t)
	reader, author := f.newUser(), f.newUser()
	f.follow(reader, author)
	base := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	f.exec(`INSERT INTO vetchium.hub_timeline_entries
        (reader_hub_user_did, author_hub_user_did, author_handle,
         author_country_shard_id, post_id, entry_at)
        SELECT $1, $2, 'author', 103,
            substr(md5(g::text) || md5('x' || g::text), 1, 40),
            $3::timestamptz + g * interval '1 second'
        FROM generate_series(1, $4::int) AS g`,
		reader.DID, author.DID, base, MaxTimelineEntries)
	if got := f.timelineCount(reader, author); got != MaxTimelineEntries {
		t.Fatalf("entries = %d", got)
	}
	oldest := f.scalar(`SELECT post_id FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1 ORDER BY entry_at, post_id LIMIT 1`,
		reader.DID)
	newest := f.newPost(author, time.Now().UTC(), "live")
	f.postAdded(author, newest, time.Now().UTC().Truncate(time.Second), 1)
	// The trim-hub-timelines job enforces the bound (PST-TL-008).
	if got := f.timelineCount(reader, author); got != MaxTimelineEntries+1 {
		t.Fatalf("entries after the newest = %d", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1 AND post_id IN ($2, $3)`,
		reader.DID, oldest, newest); got != "2" {
		t.Fatalf("oldest and newest kept = %s, want both", got)
	}
}

func TestUnblockThatOvertakesItsBlockLeavesNoStaleFollowIntegration(t *testing.T) {
	f := newFixture(t)
	follower, owner := f.newUser(), f.newUser()
	f.newPost(owner, time.Now().UTC().Add(-time.Minute), "live")
	f.follow(follower, owner)
	if got := f.timelineCount(follower, owner); got != 1 {
		t.Fatalf("backfilled entries = %d", got)
	}
	f.block(owner, follower)
	f.unblock(owner, follower)
	block := f.relationshipEvent(federationspec.HubRelationshipChangedKind, owner, follower, 2)
	unblock := f.relationshipEvent(federationspec.HubRelationshipChangedKind, owner, follower, 3)

	// The unblock lands first; the block is then dropped as superseded.
	deliver := func(event outboxEvent) federationspec.EventDeliveryOutcome {
		return f.deliverStored(federationspec.HubRelationshipChangedKind,
			federationspec.AggregateHubRelationship, dbvalue.FormatUUID(owner.DID),
			follower, event)
	}
	if got := deliver(unblock); got != federationspec.EventApplied {
		t.Fatalf("unblock = %s", got)
	}
	if got := deliver(block); got != federationspec.EventSuperseded {
		t.Fatalf("block = %s", got)
	}
	if got := f.copyState(follower, owner); got != "none:1:false" {
		t.Fatalf("copy = %s, want none:1:false", got)
	}
	if got := f.timelineCount(follower, owner); got != 0 {
		t.Fatalf("entries of an author who no longer fans out = %d", got)
	}
	// The follower can follow again at once.
	f.follow(follower, owner)
	if got := f.copyState(follower, owner); got != "following:2:false" {
		t.Fatalf("copy after the refollow = %s", got)
	}
}

func TestUnblockConvergesAPendingCopyTheAuthorityAlreadyAcceptedIntegration(t *testing.T) {
	f := newFixture(t)
	follower, owner := f.newUser(), f.newUser()
	// The authority accepted seq 1, then blocked; the settle is late.
	f.pendingCopy(follower, owner, 1)
	if got := f.execute(follower, owner, 1); got.Status != 200 {
		t.Fatalf("follow = %d", got.Status)
	}
	f.block(owner, follower)
	f.unblock(owner, follower)
	unblock := f.relationshipEvent(federationspec.HubRelationshipChangedKind, owner, follower, 3)
	if got := f.deliverStored(federationspec.HubRelationshipChangedKind,
		federationspec.AggregateHubRelationship, dbvalue.FormatUUID(owner.DID),
		follower, unblock); got != federationspec.EventApplied {
		t.Fatalf("unblock = %s", got)
	}
	if got := f.copyState(follower, owner); got != "none:1:false" {
		t.Fatalf("copy = %s", got)
	}
	// The accepted outcome arrives afterwards and finds no pending copy.
	f.settleOutcome(follower, owner, commands.Outcome{
		State: commands.StateSucceeded,
		Response: commands.Response{
			Body: []byte(`{"following":true,"posts":[]}`),
		},
	})
	if got := f.copyState(follower, owner); got != "none:1:false" {
		t.Fatalf("copy after the late settle = %s", got)
	}
}

func TestRelationshipEventLeavesANewerFollowAloneIntegration(t *testing.T) {
	f := newFixture(t)
	follower, owner := f.newUser(), f.newUser()
	f.follow(follower, owner)
	f.block(owner, follower)
	f.unblock(owner, follower)
	deliver := func(version int64) {
		event := f.relationshipEvent(federationspec.HubRelationshipChangedKind, owner, follower, version)
		if got := f.deliverStored(federationspec.HubRelationshipChangedKind,
			federationspec.AggregateHubRelationship, dbvalue.FormatUUID(owner.DID),
			follower, event); got != federationspec.EventApplied {
			t.Fatalf("version %d = %s", version, got)
		}
	}
	// The block arrives and ends the copy at seq 2. The follower follows
	// again at seq 3, and the old unblock carries follower_seq 1: the newer
	// follow stays.
	deliver(2)
	f.follow(follower, owner)
	if got := f.copyState(follower, owner); got != "following:3:true" {
		t.Fatalf("copy after the refollow = %s", got)
	}
	deliver(3)
	if got := f.copyState(follower, owner); got != "following:3:false" {
		t.Fatalf("copy = %s", got)
	}
}

// deliverRelationship delivers the stored hub-relationship-changed event of
// version to the follower.
func (f *fixture) deliverRelationship(owner, follower User, version int64) {
	f.t.Helper()
	event := f.relationshipEvent(federationspec.HubRelationshipChangedKind, owner, follower, version)
	if got := f.deliverStored(federationspec.HubRelationshipChangedKind,
		federationspec.AggregateHubRelationship, dbvalue.FormatUUID(owner.DID),
		follower, event); got != federationspec.EventApplied {
		f.t.Fatalf("version %d = %s", version, got)
	}
}

// The owner's region was down: the follow is pending at seq 1 and the owner
// has not seen it. The block and unblock events carry follower_seq 0, so the
// pending follow is not theirs to end; the owner judges the late command.
func TestBlockAndUnblockEventsKeepAPendingFollowTheOwnerHasNotSeenIntegration(t *testing.T) {
	f := newFixture(t)
	follower, owner := f.newUser(), f.newUser()
	f.pendingCopy(follower, owner, 1)
	f.block(owner, follower)
	f.unblock(owner, follower)
	f.deliverRelationship(owner, follower, 2)
	if got := f.copyState(follower, owner); got != "pending:1:true" {
		t.Fatalf("copy after the block = %s", got)
	}
	f.deliverRelationship(owner, follower, 3)
	if got := f.copyState(follower, owner); got != "pending:1:false" {
		t.Fatalf("copy after the unblock = %s", got)
	}
	if ended := f.outbox("hub-follow-ended", owner); len(ended) != 0 {
		t.Fatalf("hub-follow-ended events = %+v", ended)
	}
	if got := f.execute(follower, owner, 1); got.Status != 200 {
		t.Fatalf("recovered follow = %d", got.Status)
	}
	f.settleOutcome(follower, owner, commands.Outcome{
		State: commands.StateSucceeded,
		Response: commands.Response{
			Body: []byte(`{"following":true,"follower_seq":1,"posts":[]}`),
		},
	})
	if got := f.authorityState(owner, follower); got != "true:1:false:1" {
		t.Fatalf("authority = %s", got)
	}
	if got := f.copyState(follower, owner); got != "following:1:false" {
		t.Fatalf("copy after the settle = %s", got)
	}
}

// The owner accepted the follow, then blocked and unblocked. The events carry
// follower_seq 1, so the pending copy ends, and its ended event keeps the
// follower count right whether or not it meets a replayed command.
func TestBlockEventEndsAPendingFollowTheOwnerAcceptedIntegration(t *testing.T) {
	f := newFixture(t)
	follower, owner := f.newUser(), f.newUser()
	f.pendingCopy(follower, owner, 1)
	if got := f.execute(follower, owner, 1); got.Status != 200 {
		t.Fatalf("follow = %d", got.Status)
	}
	f.block(owner, follower)
	f.unblock(owner, follower)
	f.deliverRelationship(owner, follower, 2)
	if got := f.copyState(follower, owner); got != "rejected:2:true" {
		t.Fatalf("copy after the block = %s", got)
	}
	f.deliverRelationship(owner, follower, 3)
	if got := f.copyState(follower, owner); got != "none:2:false" {
		t.Fatalf("copy after the unblock = %s", got)
	}
	ended := f.outbox("hub-follow-ended", owner)
	if len(ended) != 1 || ended[0].version != 2 {
		t.Fatalf("hub-follow-ended events = %+v", ended)
	}
	if got := f.deliverStored(federationspec.HubFollowEndedKind,
		federationspec.AggregateHubFollow, dbvalue.FormatUUID(follower.DID),
		owner, ended[0]); got != federationspec.EventApplied {
		t.Fatalf("hub-follow-ended = %s", got)
	}
	if got := f.execute(follower, owner, 1); got.Status != 200 {
		t.Fatalf("replayed follow = %d", got.Status)
	}
	if got := f.authorityState(owner, follower); got != "false:2:false:0" {
		t.Fatalf("authority = %s, want false:2:false:0", got)
	}
}

func TestPrepareIsANoOpForAnAlreadyFollowedUserIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.follow(follower, followee)
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_follow_log
        WHERE hub_user_did = $1`, follower.DID); got != "1" {
		t.Fatalf("follow log = %s", got)
	}
	// A second request read the copy before the first committed: its seq is
	// stale. A second request with the next seq is the retry after the
	// conflict. Neither sends a command or logs a follow.
	for _, seq := range []int64{1, 2} {
		outcome, err := f.send(follower, followee, seq, time.Now())
		if err != nil || outcome.State != commands.StateSucceeded {
			t.Fatalf("seq %d = %+v, %v", seq, outcome, err)
		}
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.hub_follow_log
        WHERE hub_user_did = $1`, follower.DID); got != "1" {
		t.Fatalf("follow log after the repeats = %s", got)
	}
	if got := f.copyState(follower, followee); got != "following:1:false" {
		t.Fatalf("copy = %s", got)
	}
	if got := f.scalar(`SELECT count(*)::text FROM vetchium.federation_operations
        WHERE owner_principal_id = $1`, dbvalue.FormatUUID(follower.DID)); got != "1" {
		t.Fatalf("operations = %s", got)
	}
	if got := f.auditCount("hub.follow.requested", dbvalue.FormatUUID(followee.DID)); got != "1" {
		t.Fatalf("requested audit events = %s", got)
	}
}

// endedAt follows and unfollows until the pair's sequences reach seq, and
// delivers the last unfollow, so the followed user's row keeps follower_seq
// seq and is not a follower.
func (f *fixture) endedAt(follower, followee User, seq int64) {
	f.t.Helper()
	for f.copySeq(follower, followee) < seq {
		f.follow(follower, followee)
		f.inTx(func(q *sqlc.Queries) error {
			_, err := Unfollow(f.ctx, q, "sgp", follower.DID, followee.DID)
			return err
		})
	}
	if got := f.ended(mustUUID(f.t), follower, followee, seq); got != federationspec.EventApplied {
		f.t.Fatalf("unfollow event = %s", got)
	}
	// The delivery above stands for the outbox's: the reaper keeps a copy
	// while an event of the pair is undelivered, and a delivered event
	// leaves the outbox.
	f.exec(`DELETE FROM vetchium.federation_outbox
        WHERE kind = 'hub-follow-ended' AND destination_principal_did = $1`,
		followee.DID)
}

// The reaper removed the follower's copy while the followed user's row kept
// follower_seq 4. The new follow sends seq 1, which the authority cannot
// apply: it answers its sequence, the settle raises the copy to it, and the
// next attempt follows (PST-REL-015).
func TestFollowAfterTheCopyWasReapedConvergesThroughAConflictIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.endedAt(follower, followee, 4)
	if got := f.authorityState(followee, follower); got != "false:4:false:0" {
		t.Fatalf("authority = %s", got)
	}
	f.exec(`DELETE FROM vetchium.hub_relationship_copies
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		follower.DID, followee.DID)

	outcome, err := f.send(follower, followee, 1, time.Now())
	if err != nil || outcome.State != commands.StateSucceeded {
		t.Fatalf("first attempt = %+v, %v", outcome, err)
	}
	var result federationspec.HubFollowSetResult
	if err := json.Unmarshal(outcome.Response.Body, &result); err != nil ||
		result.Following || result.FollowerSeq != 4 {
		t.Fatalf("result = %+v, %v", result, err)
	}
	if got := f.copyState(follower, followee); got != "none:4:false" {
		t.Fatalf("copy after the stale attempt = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "false:4:false:0" {
		t.Fatalf("authority after the stale attempt = %s", got)
	}

	f.follow(follower, followee)
	if got := f.copyState(follower, followee); got != "following:5:false" {
		t.Fatalf("copy after the second attempt = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "true:5:false:1" {
		t.Fatalf("authority after the second attempt = %s", got)
	}
	// The unfollow after it is above the authority's sequence.
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unfollow(f.ctx, q, "sgp", follower.DID, followee.DID)
		return err
	})
	if got := f.ended(mustUUID(t), follower, followee, 6); got != federationspec.EventApplied {
		t.Fatalf("unfollow event = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "false:6:false:0" {
		t.Fatalf("authority after the unfollow = %s", got)
	}
}

// The reaper removed the followed user's row while the follower's copy kept
// follow_seq 4: the next follow sends seq 5, above the new row's 0.
func TestFollowAfterTheAuthorityRowWasReapedIsAcceptedIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.endedAt(follower, followee, 4)
	f.exec(`DELETE FROM vetchium.hub_relationships
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		followee.DID, follower.DID)

	f.follow(follower, followee)
	if got := f.copyState(follower, followee); got != "following:5:false" {
		t.Fatalf("copy = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "true:5:false:1" {
		t.Fatalf("authority = %s", got)
	}
}

// A relationship row that held a block keeps its version when the reaper
// scrubs it, so the next block is a newer event and the other tenant applies
// it (PST-REL-015).
func TestBlockAfterAScrubbedRowKeepsTheEventVersionsRisingIntegration(t *testing.T) {
	f := newFixture(t)
	owner, other := f.newUser(), f.newUser()
	f.block(owner, other)
	f.unblock(owner, other)
	f.exec(`UPDATE vetchium.hub_relationships SET remote_handle = '', remote_country_shard_id = 0
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		owner.DID, other.DID)
	f.block(owner, other)
	versions := []int64{}
	for _, event := range f.outbox("hub-relationship-changed", other) {
		versions = append(versions, event.version)
	}
	if len(versions) != 3 || versions[0] != 2 || versions[1] != 3 || versions[2] != 4 {
		t.Fatalf("event versions = %v, want 2 3 4", versions)
	}
	if got := f.scalar(`SELECT remote_handle FROM vetchium.hub_relationships
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`,
		owner.DID, other.DID); got != other.Handle {
		t.Fatalf("handle after the new block = %q", got)
	}
}

// age sets the updated_at of the pair's row 31 days back. The touch trigger
// would reset it, so it is off for the update.
func (f *fixture) age(table string, local, remote pgtype.UUID) {
	f.t.Helper()
	trigger := map[string]string{
		"hub_relationships":       "hub_relationships_touch",
		"hub_relationship_copies": "hub_relationship_copies_touch",
	}[table]
	f.exec("ALTER TABLE vetchium." + table + " DISABLE TRIGGER " + trigger)
	defer f.exec("ALTER TABLE vetchium." + table + " ENABLE TRIGGER " + trigger)
	f.exec("UPDATE vetchium."+table+` SET updated_at = now() - interval '31 days'
        WHERE local_hub_user_did = $1 AND remote_hub_user_did = $2`, local, remote)
}

// reap runs the reaper's statements for a pair that has been idle (PST-REL-015).
func (f *fixture) reap(follower, followee User) {
	f.t.Helper()
	f.age("hub_relationships", followee.DID, follower.DID)
	f.age("hub_relationship_copies", follower.DID, followee.DID)
	// The owner role is exempt from the audit trigger; the worker audits.
	q := sqlc.New(f.owner)
	if _, err := q.ScrubIdleHubRelationships(f.ctx,
		sqlc.ScrubIdleHubRelationshipsParams{CountryShardID: shardtest.Number, Batch: 1000}); err != nil {
		f.t.Fatal(err)
	}
	if _, err := q.DeleteIdleHubRelationshipCopies(f.ctx,
		sqlc.DeleteIdleHubRelationshipCopiesParams{CountryShardID: shardtest.Number, Batch: 1000}); err != nil {
		f.t.Fatal(err)
	}
}

// B follows A and unfollows, so A's watermark for B's follow commands is 2.
// The reaper then runs in both tenants. B follows again from sequence 0 and
// unfollows: A must still apply the unfollow, so the reaper keeps the row
// that holds follower_seq (PST-REL-015).
func TestFollowAndUnfollowAfterBothSidesWereReapedEndTheFollowIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.endedAt(follower, followee, 2)
	if got := f.authorityState(followee, follower); got != "false:2:false:0" {
		t.Fatalf("authority = %s", got)
	}
	f.reap(follower, followee)
	if got := f.copyState(follower, followee); got != "gone" {
		t.Fatalf("copy after the reaper = %s", got)
	}

	// The conflict answer raises the copy, so the second attempt follows.
	for attempt := 0; attempt < 3 && !strings.HasPrefix(f.copyState(follower, followee), "following"); attempt++ {
		f.follow(follower, followee)
	}
	if got := f.authorityState(followee, follower); got != "true:3:false:1" {
		t.Fatalf("authority after the new follow = %s", got)
	}
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unfollow(f.ctx, q, "sgp", follower.DID, followee.DID)
		return err
	})
	sent := f.outbox("hub-follow-ended", followee)
	last := sent[len(sent)-1]
	if got := f.deliverStored(federationspec.HubFollowEndedKind,
		federationspec.AggregateHubFollow, dbvalue.FormatUUID(follower.DID),
		followee, last); got != federationspec.EventApplied {
		t.Fatalf("unfollow event = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "false:4:false:0" {
		t.Fatalf("authority after the unfollow = %s", got)
	}
}

// A blocks B (v2) and unblocks (v3); both events are still in A's outbox. B
// follows, and A accepts, because the block is lifted. The late block carries
// follower_seq 0, below B's follow, so B keeps the follow and both tenants
// agree, in either order of the two events.
func TestLateBlockEventKeepsAFollowAcceptedAfterTheUnblockIntegration(t *testing.T) {
	for _, blockFirst := range []bool{true, false} {
		name := "block first"
		if !blockFirst {
			name = "unblock first"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			follower, owner := f.newUser(), f.newUser()
			f.block(owner, follower)
			f.unblock(owner, follower)
			f.follow(follower, owner)
			if got := f.authorityState(owner, follower); got != "true:1:false:1" {
				t.Fatalf("authority after the follow = %s", got)
			}
			deliver := func(version int64) {
				event := f.relationshipEvent(federationspec.HubRelationshipChangedKind, owner, follower, version)
				got := f.deliverStored(federationspec.HubRelationshipChangedKind,
					federationspec.AggregateHubRelationship, dbvalue.FormatUUID(owner.DID),
					follower, event)
				// An unblock that arrives first supersedes its block.
				superseded := version == 2 && got == federationspec.EventSuperseded
				if got != federationspec.EventApplied && !superseded {
					t.Fatalf("version %d = %s", version, got)
				}
			}
			if blockFirst {
				deliver(2)
				deliver(3)
			} else {
				deliver(3)
				deliver(2)
			}
			// Deliver what the receiver sent back to the owner.
			for _, event := range f.outbox("hub-follow-ended", owner) {
				f.deliverStored(federationspec.HubFollowEndedKind,
					federationspec.AggregateHubFollow, dbvalue.FormatUUID(follower.DID),
					owner, event)
			}
			copyState := f.copyState(follower, owner)
			authority := f.authorityState(owner, follower)
			following := strings.HasPrefix(copyState, "following")
			isFollower := strings.HasPrefix(authority, "true")
			if following != isFollower {
				t.Fatalf("copy = %s but authority = %s", copyState, authority)
			}
			// The block event's follower_seq (0) is below the follow's
			// sequence, so the follow made after the unblock stays.
			if !following {
				t.Fatalf("copy = %s, want the follow to stay", copyState)
			}
		})
	}
}

// runTogether starts every task after all of them are ready, so their
// transactions overlap, and returns each task's error.
func runTogether(tasks []func() error) []error {
	errs := make([]error, len(tasks))
	ready := make(chan struct{})
	var wg sync.WaitGroup
	for i, task := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ready
			errs[i] = task()
		}()
	}
	close(ready)
	wg.Wait()
	return errs
}

// Users of one tenant follow each other at once. Each follow locks its
// follower and, through the in-process authority, updates the followee's
// follower count, so a row lock on the follower deadlocks a crossed pair or
// a cycle (PST-FOL-004).
func TestSameTenantFollowsThatCrossOrCycleDoNotDeadlockIntegration(t *testing.T) {
	f := newFixture(t)
	type pair struct{ follower, followee User }
	var follows []pair
	for range 40 {
		a, b := f.newUser(), f.newUser()
		follows = append(follows, pair{a, b}, pair{b, a})
	}
	for range 10 {
		a, b, c := f.newUser(), f.newUser(), f.newUser()
		follows = append(follows, pair{a, b}, pair{b, c}, pair{c, a})
	}
	tasks := make([]func() error, len(follows))
	for i, follow := range follows {
		tasks[i] = func() error {
			outcome, err := f.send(follow.follower, follow.followee, 1, time.Now())
			if err == nil && outcome.State != commands.StateSucceeded {
				err = fmt.Errorf("outcome = %+v", outcome)
			}
			return err
		}
	}
	for i, err := range runTogether(tasks) {
		if err != nil {
			t.Errorf("follow %d: %v", i, err)
		}
	}
	for _, follow := range follows {
		if got := f.authorityState(follow.followee, follow.follower); !strings.HasPrefix(got, "true:1:false:") {
			t.Errorf("authority = %s", got)
		}
		if got := f.copyState(follow.follower, follow.followee); got != "following:1:false" {
			t.Errorf("copy = %s", got)
		}
	}
	f.applyCounts()
	for _, user := range f.users {
		if got := f.scalar(`SELECT COALESCE(max(follower_count), 0)::text
            FROM vetchium.hub_user_counters WHERE hub_user_did = $1`, user); got != "1" {
			t.Errorf("follower count = %s", got)
		}
	}
}

// errTx runs run in one transaction, as a handler does, and returns its
// error; the task helpers of the concurrent tests cannot call t.Fatal.
func (f *fixture) errTx(run func(q *sqlc.Queries) error) error {
	tx, err := shardtx.Begin(f.ctx, f.app, shardtest.Number)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(f.ctx) }()
	if err := run(sqlc.New(tx)); err != nil {
		return err
	}
	return tx.Commit(f.ctx)
}

// Follows, unfollows, blocks, unblocks, and mutes between the same two users
// run together. A follow locks the follower's copy and then the followee's
// relationship row; a block locks the relationship row and then the copy.
// Without one lock per acting user, two follows and two blocks of a pair wait
// for each other in a ring.
func TestSameTenantFollowsBlocksAndMutesOfAPairDoNotDeadlockIntegration(t *testing.T) {
	f := newFixture(t)
	for round := range 3 {
		var tasks []func() error
		for range 15 {
			a, b := f.newUser(), f.newUser()
			follow := func(follower, followee User) func() error {
				return func() error {
					_, err := f.send(follower, followee, f.copySeq(follower, followee)+1, time.Now())
					return err
				}
			}
			change := func(run func(*sqlc.Queries, User, User) error, actor, other User) func() error {
				return func() error {
					return f.errTx(func(q *sqlc.Queries) error { return run(q, actor, other) })
				}
			}
			block := func(q *sqlc.Queries, actor, other User) error {
				_, err := Block(f.ctx, q, "sgp", "", actor, other)
				return err
			}
			unblock := func(q *sqlc.Queries, actor, other User) error {
				_, err := Unblock(f.ctx, q, "sgp", "", actor, other)
				return err
			}
			mute := func(q *sqlc.Queries, actor, other User) error {
				_, err := Mute(f.ctx, q, "sgp", "", actor, other)
				return err
			}
			unfollow := func(q *sqlc.Queries, actor, other User) error {
				_, err := Unfollow(f.ctx, q, "sgp", actor.DID, other.DID)
				return err
			}
			// Both users already follow each other, so every block and
			// unfollow has rows to lock.
			f.follow(a, b)
			f.follow(b, a)
			tasks = append(tasks,
				follow(a, b), follow(b, a),
				change(block, a, b), change(block, b, a),
				change(mute, a, b), change(unblock, a, b),
				change(unblock, b, a), change(unfollow, b, a))
		}
		for i, err := range runTogether(tasks) {
			if err != nil {
				t.Errorf("round %d task %d: %v", round, i, err)
			}
		}
	}
}

// agedCopy follows and unfollows, so the copy is none at seq 2 and the
// authority's hub-follow-ended event is in the outbox, then ages the copy.
func (f *fixture) agedCopy(follower, followee User) outboxEvent {
	f.t.Helper()
	f.follow(follower, followee)
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unfollow(f.ctx, q, "sgp", follower.DID, followee.DID)
		return err
	})
	ended := f.outbox("hub-follow-ended", followee)
	if len(ended) != 1 || ended[0].version != 2 {
		f.t.Fatalf("hub-follow-ended events = %+v", ended)
	}
	f.reap(follower, followee)
	return ended[0]
}

// B follows A and unfollows, but A's region is unreachable, so the ended event
// stays undelivered. The reaper keeps B's copy: a copy that restarted at
// follow_seq 0 would follow again with seq 1, and the late ended event (seq 2)
// would then end that follow at A while B shows following (PST-REL-015).
func TestReaperKeepsACopyWhoseEndedEventIsUndeliveredIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	ended := f.agedCopy(follower, followee)
	if got := f.copyState(follower, followee); got != "none:2:false" {
		t.Fatalf("copy after the reaper = %s", got)
	}

	// The follow takes seq 3, above the late event, so both tenants agree.
	f.follow(follower, followee)
	if got := f.deliverStored(federationspec.HubFollowEndedKind,
		federationspec.AggregateHubFollow, dbvalue.FormatUUID(follower.DID),
		followee, ended); got != federationspec.EventApplied {
		t.Fatalf("late ended event = %s", got)
	}
	if got := f.authorityState(followee, follower); got != "true:3:false:1" {
		t.Fatalf("authority = %s", got)
	}
	if got := f.copyState(follower, followee); got != "following:3:false" {
		t.Fatalf("copy = %s", got)
	}
}

func TestReaperDeletesACopyOnceTheEndedEventIsDeliveredOrFailedIntegration(t *testing.T) {
	for name, settle := range map[string]string{
		"delivered": `DELETE FROM vetchium.federation_outbox`,
		"failed":    `UPDATE vetchium.federation_outbox SET failed_at = now()`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			follower, followee := f.newUser(), f.newUser()
			f.agedCopy(follower, followee)
			f.exec(settle+` WHERE kind = 'hub-follow-ended'
                AND destination_principal_did = $1`, followee.DID)
			f.reap(follower, followee)
			if got := f.copyState(follower, followee); got != "gone" {
				t.Fatalf("copy = %s", got)
			}
		})
	}
}

func TestReaperKeepsACopyWhileAFollowOperationIsPendingIntegration(t *testing.T) {
	f := newFixture(t)
	follower, followee := f.newUser(), f.newUser()
	f.exec(`INSERT INTO vetchium.hub_relationship_copies
        (local_hub_user_did, remote_hub_user_did, remote_handle,
         remote_country_shard_id, follow_seq)
        VALUES ($1, $2, $3, 103, 2)`, follower.DID, followee.DID, followee.Handle)
	operation := func(expiresIn string) {
		f.exec(`INSERT INTO vetchium.federation_operations
            (operation_id, command_id, kind, target_authority, aggregate_id,
             owner_principal_type, owner_principal_id, idempotency_key,
             request_digest, payload_bytes, created_at, updated_at, expires_at,
             authority_principal_type, authority_principal_did)
            VALUES (gen_random_uuid(), gen_random_uuid(), 'hub-follow-set',
                'tenant', $1::text, 'hub_user', $1::text, $3, sha256('x'),
                '{}', now() - interval '40 days', now() - interval '40 days',
                now() + $4::interval, 'hub_user', $2)`,
			dbvalue.FormatUUID(follower.DID), followee.DID, f.key(), expiresIn)
	}
	operation("1 day")
	f.reap(follower, followee)
	if got := f.copyState(follower, followee); got != "none:2:false" {
		t.Fatalf("copy with a pending operation = %s", got)
	}
	// An attempt that began before the expiry may still answer.
	expire := func(ago string) {
		f.exec(`UPDATE vetchium.federation_operations
            SET expires_at = now() - $2::interval
            WHERE owner_principal_id = $1::text`,
			dbvalue.FormatUUID(follower.DID), ago)
	}
	expire("1 hour")
	f.reap(follower, followee)
	if got := f.copyState(follower, followee); got != "none:2:false" {
		t.Fatalf("copy just after the operation expired = %s", got)
	}
	expire("2 days")
	f.reap(follower, followee)
	if got := f.copyState(follower, followee); got != "gone" {
		t.Fatalf("copy long after the operation expired = %s", got)
	}
}

// repeatAdded delivers hub-timeline-post-added to this tenant for a Repeat by
// repeater of the original post of owner.
func (f *fixture) repeatAdded(
	repeater, owner User, original string, at time.Time,
) federationspec.EventDeliveryOutcome {
	f.t.Helper()
	repeatID := f.newPost(repeater, at, "live")
	return f.deliverToShard(federationspec.HubTimelinePostAddedKind,
		federationspec.AggregateHubPost, repeatID, 1,
		federationspec.HubTimelinePostAddedPayload{
			AuthorHubUserDID:     didOf(repeater),
			AuthorHandle:         hub.HubHandle(repeater.Handle),
			AuthorCountryShardID: directoryspec.CountryShardID(repeater.CountryShardID),
			PostID:               hubposts.PostID(repeatID),
			PostCreatedAt:        at,
			RepeatOf: &federationspec.HubTimelineRepeatOf{
				OwnerHubUserDID: didOf(owner), OwnerHandle: hub.HubHandle(owner.Handle),
				OwnerCountryShardID: directoryspec.CountryShardID(owner.CountryShardID),
				PostID:              hubposts.PostID(original),
			},
		})
}

// entry reads the reader's Timeline entry for a post as
// "owner|repeater|entry_at epoch"; the repeater is empty for a direct entry.
func (f *fixture) entry(reader User, post string) string {
	f.t.Helper()
	var owner pgtype.UUID
	var repeater pgtype.UUID
	var entryAt time.Time
	err := f.owner.QueryRow(f.ctx, `SELECT author_hub_user_did, repeater_hub_user_did,
        entry_at FROM vetchium.hub_timeline_entries
        WHERE reader_hub_user_did = $1 AND post_id = $2`, reader.DID, post).
		Scan(&owner, &repeater, &entryAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	if err != nil {
		f.t.Fatal(err)
	}
	return fmt.Sprintf("%s|%s|%d", dbvalue.FormatUUID(owner),
		map[bool]string{true: dbvalue.FormatUUID(repeater)}[repeater.Valid],
		entryAt.Unix())
}

func TestTimelineRepeatEntriesFollowTheSeenAndSkipRulesIntegration(t *testing.T) {
	f := newFixture(t)
	reader, repeater, other, owner := f.newUser(), f.newUser(), f.newUser(), f.newUser()
	f.follow(reader, repeater)
	f.follow(reader, other)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)

	// A follower of the repeater gets a repeat entry at the Repeat's time.
	original := f.newPost(owner, base.Add(-24*time.Hour), "live")
	repeatAt := base.Add(10 * time.Minute)
	f.repeatAdded(repeater, owner, original, repeatAt)
	want := fmt.Sprintf("%s|%s|%d", dbvalue.FormatUUID(owner.DID),
		dbvalue.FormatUUID(repeater.DID), repeatAt.Unix())
	if got := f.entry(reader, original); got != want {
		t.Fatalf("entry = %q, want %q", got, want)
	}

	// A second Repeat by another followee changes nothing.
	f.repeatAdded(other, owner, original, base.Add(20*time.Minute))
	if got := f.entry(reader, original); got != want {
		t.Fatalf("entry after a second Repeat = %q, want %q", got, want)
	}

	// A reader who already holds the post directly gets nothing new.
	held := f.newPost(other, base, "live")
	f.postAdded(other, held, base, 1)
	directWant := f.entry(reader, held)
	f.repeatAdded(repeater, other, held, base.Add(30*time.Minute))
	if got := f.entry(reader, held); got != directWant || strings.Contains(got, "||") == false {
		t.Fatalf("entry of a held post = %q, want %q", got, directWant)
	}

	// The original owner gets nothing, even when the owner follows the
	// repeater.
	f.follow(owner, repeater)
	f.repeatAdded(repeater, owner, original, repeatAt)
	if got := f.entry(owner, original); got != "" {
		t.Fatalf("owner entry = %q, want none", got)
	}

	// A reader who muted or blocked the original owner gets nothing.
	muter, blocker := f.newUser(), f.newUser()
	f.follow(muter, repeater)
	f.follow(blocker, repeater)
	f.exec(`INSERT INTO vetchium.hub_user_mutes
        (muter_hub_user_did, muted_hub_user_did, muted_handle,
         muted_country_shard_id)
        VALUES ($1, $2, $3, 103)`, muter.DID, owner.DID, owner.Handle)
	f.block(blocker, owner)
	f.repeatAdded(repeater, owner, original, repeatAt)
	f.repeatAdded(repeater, owner, original, repeatAt)
	if got := f.entry(muter, original) + f.entry(blocker, original); got != "" {
		t.Fatalf("entries of muted or blocked owner = %q, want none", got)
	}
}

func TestDirectEventReplacesARepeatEntryIntegration(t *testing.T) {
	f := newFixture(t)
	reader, repeater, owner := f.newUser(), f.newUser(), f.newUser()
	f.follow(reader, repeater)
	f.follow(reader, owner)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	original := f.newPost(owner, base, "live")
	f.repeatAdded(repeater, owner, original, base.Add(10*time.Minute))
	if got := f.entry(reader, original); !strings.Contains(got, dbvalue.FormatUUID(repeater.DID)) {
		t.Fatalf("repeat entry = %q", got)
	}
	f.postAdded(owner, original, base, 1)
	want := fmt.Sprintf("%s||%d", dbvalue.FormatUUID(owner.DID), base.Unix())
	if got := f.entry(reader, original); got != want {
		t.Fatalf("entry after the direct event = %q, want %q", got, want)
	}
}

func TestUnfollowDeletesRepeatEntriesOfTheRepeaterOnlyIntegration(t *testing.T) {
	f := newFixture(t)
	reader, repeater, owner := f.newUser(), f.newUser(), f.newUser()
	f.follow(reader, repeater)
	f.follow(reader, owner)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	original := f.newPost(owner, base.Add(-time.Hour), "live")
	f.repeatAdded(repeater, owner, original, base)

	// Unfollowing the original owner keeps the repeat entry of the third
	// user (PST-TL-007).
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unfollow(f.ctx, q, "sgp", reader.DID, owner.DID)
		return err
	})
	if got := f.entry(reader, original); got == "" {
		t.Fatal("unfollowing the owner deleted the repeater's entry")
	}
	// Unfollowing the repeater deletes it.
	f.inTx(func(q *sqlc.Queries) error {
		_, err := Unfollow(f.ctx, q, "sgp", reader.DID, repeater.DID)
		return err
	})
	if got := f.entry(reader, original); got != "" {
		t.Fatalf("entry after unfollowing the repeater = %q", got)
	}
}
