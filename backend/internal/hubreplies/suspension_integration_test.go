package hubreplies

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	directory "github.com/vetchium/src/typespec/directory"
	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/federation/events"
	"backend/internal/shardtest"
)

// suspended delivers what the account's tenant says of user. The event names
// a `country_shard` and no principal.
func (f *fixture) suspended(
	user pgtype.UUID, version int64, suspended bool,
) federationspec.EventDeliveryOutcome {
	f.t.Helper()
	body, err := json.Marshal(federationspec.HubAccountModeratedPayload{
		HubUserDID: didOf(user), Handle: handleOf(user),
		CountryShardID: directory.CountryShardID(shardtest.Number),
		Suspended:      suspended,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	outcome, err := f.receiver.Receive(f.ctx, events.Event{
		EventID: mustUUID(f.t), SourceTenantID: "sgp",
		Kind:                      federationspec.HubAccountModeratedKind,
		SourceCountryShardID:      shardtest.Number,
		DestinationCountryShardID: shardtest.Number,
		AggregateType:             federationspec.AggregateHubAccountModeration,
		AggregateID:               dbvalue.FormatUUID(user),
		AggregateVersion:          version, Payload: body,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return outcome
}

func TestSuspendedAuthorsRepliesAreLeftOutIntegration(t *testing.T) {
	f := newFixture(t)
	owner, replier, stranger := f.newUser(), f.newUser(), f.newUser()
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.hub_suspended_accounts
            WHERE hub_user_did = $1`, replier)
	})
	post, top, _ := f.thread(owner, replier)
	// A placeholder needs the child row count.
	f.applyCounts()
	before := f.shown(owner, stranger, post)

	if got := f.suspended(replier, 10, true); got != federationspec.EventApplied {
		t.Fatalf("suspend = %s", got)
	}
	// The sub-reply leaves, and the reply above it is a placeholder, even to
	// its author (PST-THR-004).
	for _, viewer := range []pgtype.UUID{owner, replier, stranger} {
		if got := f.shown(owner, viewer, post); got != "placeholder:-;" {
			t.Errorf("viewer sees %q", got)
		}
	}
	// Nobody answers a reply that is not shown.
	response := f.register(owner, f.payload(post, f.newID(), top, stranger))
	if response.Status != http.StatusNotFound {
		t.Errorf("answer to a suspended author = %d %s",
			response.Status, response.Body)
	}
	// An event older than the recorded one changes nothing.
	f.suspended(replier, 5, false)
	if got := f.shown(owner, stranger, post); got != "placeholder:-;" {
		t.Errorf("after an older event: %q", got)
	}
	f.suspended(replier, 11, false)
	if got := f.shown(owner, stranger, post); got != before {
		t.Errorf("after reinstatement: %q, want %q", got, before)
	}
}

func TestSuspendedOwnersPostTakesNoReplyIntegration(t *testing.T) {
	f := newFixture(t)
	owner, replier := f.newUser(), f.newUser()
	post := f.newPost(owner, "")
	f.exec(`UPDATE vetchium.hub_users SET hub_user_state = 'disabled'
        WHERE hub_user_did = $1`, owner)
	response := f.register(owner, f.payload(post, f.newID(), "", replier))
	if response.Status != http.StatusNotFound {
		t.Fatalf("reply to a suspended owner = %d %s",
			response.Status, response.Body)
	}
}

func TestSuspendedRepeatersEntryLeavesTheTimelineIntegration(t *testing.T) {
	f := newFixture(t)
	reader, author, repeater := f.newUser(), f.newUser(), f.newUser()
	t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.hub_suspended_accounts
            WHERE hub_user_did = $1`, repeater)
		f.exec(`DELETE FROM vetchium.hub_timeline_entries
            WHERE reader_hub_user_did = $1`, reader)
	})
	post := f.newPost(author, "")
	f.exec(`INSERT INTO vetchium.hub_timeline_entries (reader_hub_user_did,
            author_hub_user_did, author_handle, author_country_shard_id,
            post_id, entry_at, repeater_hub_user_did, repeater_handle,
            repeater_country_shard_id)
        VALUES ($1, $2, $3, $5, $4, now(), $6, $7, $5)`,
		reader, author, string(handleOf(author)), post, shardtest.Number,
		repeater, string(handleOf(repeater)))
	entries := func() int {
		rows, err := sqlc.New(f.app).ListHubTimelineEntries(f.ctx,
			sqlc.ListHubTimelineEntriesParams{
				ReaderHubUserDid: reader, PageLimit: 10,
			})
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	if got := entries(); got != 1 {
		t.Fatalf("entries = %d", got)
	}
	f.suspended(repeater, 1, true)
	if got := entries(); got != 0 {
		t.Errorf("entries of a suspended repeater = %d", got)
	}
	f.suspended(repeater, 2, false)
	if got := entries(); got != 1 {
		t.Errorf("entries after reinstatement = %d", got)
	}
}
