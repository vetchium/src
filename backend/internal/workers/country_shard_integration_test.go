package workers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"

	"backend/internal/appconfig"
	"backend/internal/countryshards"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
	"backend/internal/email"
	"backend/internal/shardtest"
	"backend/internal/shardtx"
)

type discardBlobs struct{}

func (discardBlobs) Delete(context.Context, pgtype.UUID) error     { return nil }
func (discardBlobs) DeleteLogo(context.Context, pgtype.UUID) error { return nil }

type anyShard struct{}

func (anyShard) Info(id countryshards.ID) (directoryspec.CountryShard, bool) {
	return directoryspec.CountryShard{
		CountryShardID: id, DataCountry: "SG", TenantID: "sgp",
	}, true
}

// Every job takes the due rows of each country_shard in a transaction that
// names that number (CS-WRT-005). The rows of number 1 and of number 2 are
// both handled.
func TestWorkerJobsHandleDueRowsOfTwoNumbersIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	owner := shardtest.OwnerPool(t, databaseURL)
	_, app := integrationPools(t)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%v: %s", err, sql)
		}
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var value int
		if err := owner.QueryRow(ctx, sql, args...).Scan(&value); err != nil {
			t.Fatalf("%v: %s", err, sql)
		}
		return value
	}
	newID := func() pgtype.UUID {
		t.Helper()
		id, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	type account struct {
		number                                       int32
		org, provider, orgUser, hub, warned, contact pgtype.UUID
		opening, engagement, operation               pgtype.UUID
		suffix                                       string
	}
	accounts := []account{{number: 1}, {number: 2}}
	for i := range accounts {
		a := &accounts[i]
		a.org, a.provider, a.orgUser = newID(), newID(), newID()
		a.hub, a.warned, a.contact = newID(), newID(), newID()
		a.opening, a.engagement, a.operation = newID(), newID(), newID()
		text := dbvalue.FormatUUID(a.org)
		a.suffix = text[len(text)-12:]
	}
	t.Cleanup(func() {
		for _, a := range accounts {
			for _, did := range []pgtype.UUID{a.org, a.provider, a.hub, a.warned} {
				text := dbvalue.FormatUUID(did)
				for _, sql := range []string{
					`DELETE FROM vetchium.federation_outbox
                     WHERE position($1 IN convert_from(payload_bytes, 'UTF8')) > 0`,
					`DELETE FROM vetchium.federation_operations
                     WHERE aggregate_id = $1`,
					`DELETE FROM vetchium.audit_events
                     WHERE subject_org_did = $1::uuid
                         OR subject_hub_user_did = $1::uuid`,
					`DELETE FROM vetchium.org_engagements
                     WHERE consumer_org_did = $1::uuid`,
					`DELETE FROM vetchium.orgs WHERE org_did = $1::uuid`,
					`DELETE FROM vetchium.hub_users WHERE hub_user_did = $1::uuid`,
				} {
					if _, err := owner.Exec(ctx, sql, text); err != nil {
						t.Errorf("clean up: %v", err)
					}
				}
			}
			for _, did := range []pgtype.UUID{a.hub, a.warned} {
				if _, err := owner.Exec(ctx, `DELETE FROM vetchium.audit_events
                    WHERE entity_id = $1`, dbvalue.FormatUUID(did)); err != nil {
					t.Errorf("clean up: %v", err)
				}
			}
			for _, sql := range []string{
				`DELETE FROM vetchium.hub_email_outbox
                 WHERE position($1 IN recipient_email_address) > 0`,
				`DELETE FROM vetchium.org_email_outbox
                 WHERE position($1 IN recipient_email_address) > 0`,
			} {
				if _, err := owner.Exec(ctx, sql, a.suffix); err != nil {
					t.Errorf("clean up: %v", err)
				}
			}
		}
	})

	for _, a := range accounts {
		n := a.number
		for _, org := range []pgtype.UUID{a.org, a.provider} {
			exec(`INSERT INTO vetchium.orgs (org_did, display_name, country,
                    default_language, org_state, org_plan_oid,
                    org_billing_interval, country_shard_id)
                VALUES ($1, 'Two Numbers', 'DE', 'de-DE', 'active',
                    'org-gold-tier', 'month', $2)`, org, n)
		}
		exec(`INSERT INTO vetchium.org_domains (org_did, domain,
                verification_token, last_verified_at, last_conclusive_at,
                next_check_at, country_shard_id)
            VALUES ($1, $2, 'abcdefghijklmnopqrstuvwxyz', now(), now(),
                now() + interval '1 day', $3)`, a.org, a.suffix+".example", n)
		exec(`INSERT INTO vetchium.org_users (org_user_id, org_did,
                email_address, org_user_state, preferred_language,
                country_shard_id)
            VALUES ($1, $2, $3, 'active', 'de-DE', $4)`,
			a.orgUser, a.org, a.suffix+"@two.example", n)
		exec(`INSERT INTO vetchium.org_sessions (org_user_id,
                session_token_hash, authenticated_at, created_at, expires_at,
                country_shard_id)
            VALUES ($1, sha256(convert_to($2, 'UTF8')),
                now() - interval '2 hours', now() - interval '2 hours',
                now() - interval '1 hour', $3)`, a.orgUser, a.suffix, n)
		for _, hubUser := range []struct {
			did pgtype.UUID
			// age places the anchor, so the period ends a month after it.
			age       string
			scheduled pgtype.Text
		}{
			{did: a.hub, age: "40 days"},
			{did: a.warned, age: "27 days", scheduled: dbvalue.Text("hub-free-tier")},
		} {
			text := dbvalue.FormatUUID(hubUser.did)
			exec(`INSERT INTO vetchium.hub_users (hub_user_did, handle,
                    email_address, email_digest, display_name, password_hash,
                    resident_country, hub_plan_oid,
                    subscription_billing_interval, subscription_anchor_at,
                    subscription_period_start, subscription_period_end,
                    scheduled_hub_plan_oid, country_shard_id)
                VALUES ($1, $2, $3, sha256(convert_to($3, 'UTF8')), 'Ada',
                    'test-hash', 'DE', 'hub-silver-tier', 'month',
                    now() - $4::interval, now() - $4::interval,
                    now() - $4::interval + interval '1 month', $5, $6)`,
				hubUser.did, contactHandle(hubUser.did),
				text+"-"+a.suffix+"@two.example", hubUser.age,
				hubUser.scheduled, n)
		}
		exec(`INSERT INTO vetchium.org_openings (org_opening_id, org_did,
                opening_number, opening_state, created_by, created_at,
                updated_at, first_published_at, expires_at, country_shard_id)
            VALUES ($1, $2, 1, 'published', $3, now() - interval '182 days',
                now() - interval '181 days', now() - interval '181 days',
                now() - interval '1 day', $4)`, a.opening, a.org, a.orgUser, n)
		exec(`INSERT INTO vetchium.org_engagements (engagement_id,
                consumer_org_did, provider_org_did, provider_domain,
                provider_display_name, capability_oid, proposed_at, expires_at,
                country_shard_id)
            SELECT $1, $2, $3, 'agency.example', 'Agency', capability_oid,
                now() - interval '30 days', now() - interval '1 day', $4
            FROM vetchium.capabilities ORDER BY capability_oid LIMIT 1`,
			a.engagement, a.org, a.provider, n)
		exec(`INSERT INTO vetchium.org_contacts (org_did, hub_user_did,
                display_name, handle, created_by, created_at, last_activity_at,
                country_shard_id)
            VALUES ($1, $2, 'Ada', $3, $4, now() - interval '800 days',
                now() - interval '800 days', $5)`,
			a.org, a.contact, contactHandle(a.contact), a.orgUser, n)
		exec(`INSERT INTO vetchium.idempotency_ledger (operation, binding_id,
                idempotency_key, request_digest, created_at, expires_at,
                country_shard_id)
            VALUES ('two-numbers', $1, 'key', sha256(''),
                now() - interval '2 days', now() - interval '1 day', $2)`,
			a.suffix, n)
		exec(`INSERT INTO vetchium.hub_email_outbox (kind,
                recipient_email_address, preferred_language,
                payload_ciphertext, country_shard_id)
            VALUES ('signup', $1, 'en-US', '\x00', $2)`,
			"due-"+a.suffix+"@two.example", n)
		exec(`INSERT INTO vetchium.org_email_outbox (kind,
                recipient_email_address, preferred_language,
                payload_ciphertext, country_shard_id)
            VALUES ('password-reset', $1, 'en-US', '\x00', $2)`,
			"due-"+a.suffix+"@two.example", n)
		exec(`INSERT INTO vetchium.hub_application_notices (hub_user_did,
                notice, org_display_name, opening_title, country_shard_id)
            VALUES ($1, 'status_changed', 'Org', 'Opening', $2)`, a.hub, n)
		exec(`INSERT INTO vetchium.hub_message_notices (hub_user_did,
                agency_display_name, country_shard_id)
            VALUES ($1, 'Agency', $2)`, a.hub, n)
		exec(`INSERT INTO vetchium.hub_profile_picture_objects (hub_user_did,
                format, byte_size, width, height, content_sha256,
                upload_expires_at, next_attempt_at, country_shard_id)
            VALUES ($1, 'png', 1, 400, 400, sha256(''),
                now() - interval '1 minute', now(), $2)`, a.hub, n)
		exec(`INSERT INTO vetchium.org_logo_objects (org_did, format,
                byte_size, width, height, content_sha256, state,
                delete_requested_at, next_attempt_at, country_shard_id)
            VALUES ($1, 'png', 1, 128, 128, sha256(''), 'pending_delete',
                now(), now(), $2)`, a.org, n)
		if _, err := shardtx.Statement(ctx, app, n,
			func(q *sqlc.Queries) (sqlc.CreateFederationOperationRow, error) {
				payload := []byte(`{"hub_user_did":"` + dbvalue.FormatUUID(a.hub) +
					`","profile_alias":null,"downgrade_release_if_alias":"old-alias"}`)
				return q.CreateFederationOperation(ctx,
					sqlc.CreateFederationOperationParams{
						TenantID: "sgp", ActorType: "worker", Source: "workers",
						OperationID: a.operation, CommandID: newID(),
						Kind: "hub-alias-release", TargetAuthority: "global-directory",
						AggregateID:        dbvalue.FormatUUID(a.hub),
						OwnerPrincipalType: "hub_user",
						OwnerPrincipalID:   dbvalue.FormatUUID(a.hub),
						IdempotencyKey:     a.suffix,
						RequestDigest:      digestAliasRelease(payload),
						PayloadBytes:       payload,
						ExpiresAt:          dbvalue.Timestamp(time.Now().Add(time.Hour)),
					})
			}); err != nil {
			t.Fatal(err)
		}
	}

	renderer, err := email.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	orgRenderer, err := email.NewOrgRenderer()
	if err != nil {
		t.Fatal(err)
	}
	worker := New(app, slog.New(slog.NewTextHandler(io.Discard, nil)), "sgp",
		appconfig.Workers{}, appconfig.Marketplace{
			DeletedPartyConversationRetention: time.Hour,
		}, appconfig.Retention{}, &HubEmailDelivery{
			TenantID: "sgp", Renderer: renderer, Sender: &emailSenderStub{},
			LeaseTTL: time.Minute, MaxAttempts: 3,
			PublicBaseURL: "https://hub.example",
			Location:      "singapore", Shards: anyShard{},
			Keys: shardtest.Keys{},
		}, nil, nil)
	worker.EnableOrgs(appconfig.Workers{}, OrgWork{Email: OrgEmailDelivery{
		Renderer: orgRenderer, Sender: &emailSenderStub{},
		LeaseTTL: time.Minute, MaxAttempts: 3, Keys: shardtest.Keys{},
	}})
	worker.EnableOrgAI(appconfig.AI{ReservationTimeout: time.Hour})
	worker.EnablePictureDeletion(discardBlobs{})
	worker.logoStore = discardBlobs{}
	worker.EnableAliasOperations(&aliasReleaseDirectoryStubAny{
		status: http.StatusConflict,
	})

	// Queued mail is delivered last, so that the notices and warnings that
	// the jobs before it queue are not counted as failures.
	for _, job := range []func(context.Context) error{
		worker.deliverHubEmail, worker.deliverOrgEmail,
		worker.advanceHubSubscriptions, worker.warnHubSubscriptionExpiry,
		worker.expireOrgOpenings, worker.expireOrgEngagements,
		worker.retainOrgContacts, worker.pruneIdempotency,
		worker.pruneOrgEphemeralData, worker.grantOrgAICredits,
		worker.abandonOrgAIReservations, worker.deleteOrgAIUsageTexts,
		worker.queueHubApplicationEmails, worker.queueHubMessageEmails,
		worker.deleteHubProfilePictures, worker.deleteOrgLogos,
		worker.deleteOfferLetters, worker.releaseDowngradedHubAliases,
		worker.completeHubAliasChanges, worker.expireApplicationOffers,
		worker.refreshHubApplications, worker.retainApplications,
		worker.expireChatRequests, worker.reapHubPendingReplies,
		worker.reapHubPendingFollows, worker.cleanRemovedHubPosts,
		worker.purgeHubPosts, worker.fanOutHubPosts, worker.applyHubCounts,
		worker.trimHubTimelines, worker.reapHubRelationships,
		worker.pruneAdminSessions, worker.pruneAdminEphemeralData,
		worker.ensurePartitions,
	} {
		if err := job(ctx); err != nil {
			t.Fatal(err)
		}
	}

	for _, a := range accounts {
		for name, check := range map[string]struct {
			sql  string
			arg  any
			want int
		}{
			"Hub email attempted": {`SELECT count(*) FROM vetchium.hub_email_outbox
                WHERE position($1 IN recipient_email_address) = 5
                    AND attempt_count = 1`, a.suffix, 1},
			"Org email attempted": {`SELECT count(*) FROM vetchium.org_email_outbox
                WHERE position($1 IN recipient_email_address) = 5
                    AND attempt_count = 1`, a.suffix, 1},
			"subscription advanced": {`SELECT count(*) FROM vetchium.hub_users
                WHERE hub_user_did = $1 AND subscription_period_end > now()`,
				a.hub, 1},
			"expiry warned": {`SELECT count(*) FROM vetchium.audit_events
                WHERE entity_type = 'hub_subscription' AND entity_id = $1
                    AND action = 'hub.subscription.expiry-notice-queued'`,
				dbvalue.FormatUUID(a.warned), 1},
			"opening expired": {`SELECT count(*) FROM vetchium.org_openings
                WHERE org_opening_id = $1 AND opening_state = 'expired'`,
				a.opening, 1},
			"engagement expired": {`SELECT count(*) FROM vetchium.org_engagements
                WHERE engagement_id = $1 AND engagement_state = 'expired'`,
				a.engagement, 1},
			"contact removed": {`SELECT count(*) FROM vetchium.org_contacts
                WHERE hub_user_did = $1`, a.contact, 0},
			"idempotency pruned": {`SELECT count(*) FROM vetchium.idempotency_ledger
                WHERE binding_id = $1`, a.suffix, 0},
			"session pruned": {`SELECT count(*) FROM vetchium.org_sessions
                WHERE org_user_id = $1`, a.orgUser, 0},
			"AI credits granted": {`SELECT count(*) FROM vetchium.org_ai_credit_lots
                WHERE org_did = $1`, a.org, 1},
			"application notice queued": {`SELECT count(*)
                FROM vetchium.hub_application_notices
                WHERE hub_user_did = $1`, a.hub, 0},
			"message notice queued": {`SELECT count(*)
                FROM vetchium.hub_message_notices
                WHERE hub_user_did = $1`, a.hub, 0},
			"picture deleted": {`SELECT count(*)
                FROM vetchium.hub_profile_picture_objects
                WHERE hub_user_did = $1 AND next_attempt_at <= now()`, a.hub, 0},
			"logo deleted": {`SELECT count(*) FROM vetchium.org_logo_objects
                WHERE org_did = $1`, a.org, 0},
			"alias release resolved": {`SELECT count(*)
                FROM vetchium.federation_operations
                WHERE operation_id = $1 AND state = 'failed'`, a.operation, 1},
		} {
			if got := count(check.sql, check.arg); got != check.want {
				t.Errorf("number %d: %s: %d rows, want %d",
					a.number, name, got, check.want)
			}
		}
	}
}
