// Package moderationtest seeds targets of moderation for database tests and
// removes them, their cases, and their audit events after the test.
package moderationtest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands/commandtest"
	"backend/internal/postid"
)

// Seeder seeds accounts and their items in one country_shard.
type Seeder struct {
	t      *testing.T
	number int32
	owner  *pgxpool.Pool
}

// New returns a seeder of the number over the schema owner's pool.
func New(t *testing.T, owner *pgxpool.Pool, number int32) *Seeder {
	t.Helper()
	return &Seeder{t: t, number: number, owner: commandtest.OwnerIn(t, number)}
}

// Org is a seeded Org and its verified domain.
type Org struct {
	DID    pgtype.UUID
	Domain string
	userID pgtype.UUID
}

// UserID is the Org's one user, who created its Openings.
func (o Org) UserID() pgtype.UUID { return o.userID }

// Exec runs sql as the schema owner.
func (s *Seeder) Exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.owner.Exec(context.Background(), sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

// removeCases deletes the cases of an owner's targets and their audit events
// after the test.
func (s *Seeder) removeCases(owner pgtype.UUID) {
	s.t.Cleanup(func() {
		ctx := context.Background()
		_, _ = s.owner.Exec(ctx, `DELETE FROM vetchium.audit_events
            WHERE entity_id IN (SELECT case_id::text
                FROM vetchium.moderation_cases WHERE owner_did = $1)`, owner)
		_, _ = s.owner.Exec(ctx,
			`DELETE FROM vetchium.moderation_cases WHERE owner_did = $1`, owner)
	})
}

// HubUser seeds an active Hub user.
func (s *Seeder) HubUser() pgtype.UUID {
	s.t.Helper()
	did, _ := commandtest.SeedHubUser(s.t, s.owner, s.number)
	s.removeCases(did)
	return did
}

func (s *Seeder) newPostID() string {
	s.t.Helper()
	id, err := postid.New()
	if err != nil {
		s.t.Fatal(err)
	}
	return id
}

// Post seeds a post of a seeded author: kind `post` or `article`, in state.
// The author's removal removes it.
func (s *Seeder) Post(author pgtype.UUID, kind, state string) string {
	s.t.Helper()
	id := s.newPostID()
	s.Exec(`INSERT INTO vetchium.hub_posts
        (post_id, author_hub_user_did, kind, body, state, removed_at)
        VALUES ($1, $2, $3::text::vetchium.hub_post_kind,
            CASE WHEN $3::text = 'post' AND $4::text <> 'removed'
                THEN 'Reported words' END,
            $4::text::vetchium.hub_post_state,
            CASE WHEN $4::text = 'removed' THEN now() END)`,
		id, author, kind, state)
	return id
}

// Reply seeds the words of a reply of author to author's post, in state.
func (s *Seeder) Reply(author pgtype.UUID, postID, state string) string {
	s.t.Helper()
	id := s.newPostID()
	s.Exec(`INSERT INTO vetchium.hub_reply_texts
        (reply_id, author_hub_user_did, post_owner_hub_user_did,
         post_owner_handle, post_owner_country_shard_id, post_id, body, state)
        VALUES ($1, $2, $2, 'owner-0123456789a', $3, $4, 'A reply',
            $5::text::vetchium.hub_reply_text_state)`,
		id, author, s.number, postID, state)
	return id
}

// ThreadReply seeds the row that puts a seeded reply of author into the
// thread of a seeded post, as the post owner's tenant holds it.
func (s *Seeder) ThreadReply(author pgtype.UUID, postID, replyID string) {
	s.t.Helper()
	s.Exec(`INSERT INTO vetchium.hub_post_replies
        (post_id, reply_id, author_hub_user_did, author_handle,
         author_country_shard_id, body)
        VALUES ($1, $2, $3, 'author-0123456789a', $4, 'A reply')`,
		postID, replyID, author, s.number)
}

// Org seeds an Org in state with a verified domain and a user.
func (s *Seeder) Org(state string) Org {
	s.t.Helper()
	org := Org{DID: commandtest.NewID(s.t), userID: commandtest.NewID(s.t)}
	text := dbvalue.FormatUUID(org.DID)
	org.Domain = "mod-" + text[len(text)-12:] + ".example"
	s.t.Cleanup(func() {
		_, _ = s.owner.Exec(context.Background(),
			`DELETE FROM vetchium.orgs WHERE org_did = $1`, org.DID)
	})
	s.removeCases(org.DID)
	s.Exec(`INSERT INTO vetchium.orgs (org_did, display_name, country,
            default_language, org_state, org_plan_oid, suspended_at)
        VALUES ($1, 'Moderated Org', 'DE', 'de-DE',
            $2::text::vetchium.org_state, 'org-free-tier',
            CASE WHEN $2::text = 'suspended' THEN now() END)`, org.DID, state)
	s.Exec(`INSERT INTO vetchium.org_users (org_user_id, org_did,
            email_address, org_user_state, preferred_language)
        VALUES ($1, $2, 'owner@moderated.example', 'active', 'de-DE')`,
		org.userID, org.DID)
	s.Exec(`INSERT INTO vetchium.org_domains (org_did, domain,
            verification_token, last_verified_at, last_conclusive_at,
            next_check_at)
        VALUES ($1, $2, 'abcdefghijklmnopqrstuvwxyz', now(), now(),
            now() + interval '1 day')`, org.DID, org.Domain)
	return org
}

// The numbers of a HiringOpening's applications, by the state each starts in.
const (
	ApplicationSubmitted = iota + 1
	ApplicationInPipeline
	ApplicationOffered
	ApplicationEnded
	ApplicationAccepted
)

// HiringOpening is a seeded Opening with hiring under way.
type HiringOpening struct {
	ID      pgtype.UUID
	StageID pgtype.UUID
}

// HiringOpening seeds an Opening that was published, now in state, with live
// and working content, one review stage, a pending pause request, and one
// application in each of the states above, the offered one with an open offer.
// Grant the Org's user permissions before acting as that user.
func (s *Seeder) HiringOpening(org Org, number int, state string) HiringOpening {
	s.t.Helper()
	f := HiringOpening{ID: commandtest.NewID(s.t), StageID: commandtest.NewID(s.t)}
	s.Exec(`INSERT INTO vetchium.org_openings (org_opening_id, org_did,
            opening_number, opening_state, created_by, first_published_at,
            expires_at, ended_at)
        VALUES ($1, $2, $3, $4::text::vetchium.org_opening_state, $5, now(),
            now() + interval '180 days',
            CASE WHEN $4::text IN ('closed', 'expired') THEN now() END)`,
		f.ID, org.DID, number, state, org.userID)
	s.Exec(`UPDATE vetchium.orgs
        SET next_opening_number = greatest(next_opening_number, $2::integer + 1)
        WHERE org_did = $1`, org.DID, number)
	for _, slot := range []string{"live", "working"} {
		s.Exec(`INSERT INTO vetchium.org_opening_contents (org_opening_id, slot,
                title, description, language, employing_country,
                work_arrangement, employment_type, positions, updated_by)
            VALUES ($1, $2::text::vetchium.org_opening_content_slot,
                'Engineer', 'Build things', 'en', 'DE', 'on_site', 'full_time',
                1, $3)`, f.ID, slot, org.userID)
	}
	s.Exec(`INSERT INTO vetchium.org_opening_stages (org_opening_stage_id,
            org_opening_id, position, name, stage_kind)
        VALUES ($1, $2, 1, 'Review', 'review')`, f.StageID, f.ID)
	s.Exec(`INSERT INTO vetchium.org_opening_requests (org_opening_request_id,
            org_opening_id, request_kind, requested_by)
        VALUES (gen_random_uuid(), $1, 'pause', $2)`, f.ID, org.userID)
	for application, applicationState := range map[int]string{
		ApplicationSubmitted: "submitted", ApplicationInPipeline: "in_pipeline",
		ApplicationOffered: "offered", ApplicationEnded: "not_progressing",
		ApplicationAccepted: "offer_accepted",
	} {
		s.Exec(`WITH applicant AS (
                INSERT INTO vetchium.org_applicants (org_applicant_id, org_did,
                    applicant_kind, hub_user_did)
                VALUES (gen_random_uuid(), $1, 'hub_user', $6)
                RETURNING org_applicant_id
            )
            INSERT INTO vetchium.org_applications (org_application_id,
                org_opening_id, application_number, org_applicant_id,
                application_state, snapshot, current_stage_id,
                offer_extended_at)
            SELECT gen_random_uuid(), $2, $3, org_applicant_id,
                $4::text::vetchium.org_application_state,
                '{"display_name":"Ada Lovelace"}'::jsonb,
                CASE WHEN $4::text IN ('in_pipeline', 'offered',
                    'offer_accepted') THEN $5::uuid END,
                CASE WHEN $4::text IN ('offered', 'offer_accepted')
                    THEN now() END
            FROM applicant`,
			org.DID, f.ID, application, applicationState, f.StageID,
			commandtest.NewID(s.t))
	}
	s.Exec(`WITH letter AS (
            INSERT INTO vetchium.org_offer_letter_objects (object_id, org_did,
                byte_size, content_sha256, state)
            VALUES (gen_random_uuid(), $1, 10, sha256('letter'::bytea),
                'active')
            RETURNING object_id
        )
        INSERT INTO vetchium.org_application_offers (org_application_offer_id,
            org_application_id, offer_number, letter_object_id, respond_by,
            extended_at)
        SELECT gen_random_uuid(), a.org_application_id, 1, letter.object_id,
            now() + interval '2 days', now()
        FROM vetchium.org_applications AS a, letter
        WHERE a.org_opening_id = $2 AND a.application_number = $3`,
		org.DID, f.ID, ApplicationOffered)
	return f
}

// Opening seeds an Opening of a seeded Org in state, hidden by moderation when
// hidden is set.
func (s *Seeder) Opening(org Org, number int, state string, hidden bool) {
	s.t.Helper()
	s.Exec(`INSERT INTO vetchium.org_openings (org_opening_id, org_did,
            opening_number, opening_state, created_by, first_published_at,
            expires_at, ended_at, moderation_hidden_at)
        VALUES ($1, $2, $3, $4::text::vetchium.org_opening_state, $5,
            CASE WHEN $4::text <> 'draft' THEN now() END,
            CASE WHEN $4::text <> 'draft' THEN now() + interval '180 days' END,
            CASE WHEN $4::text IN ('closed', 'expired') THEN now() END,
            CASE WHEN $6::boolean THEN now() END)`,
		commandtest.NewID(s.t), org.DID, number, state, org.userID, hidden)
}
