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
