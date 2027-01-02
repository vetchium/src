package workers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/appconfig"
	"backend/internal/dbvalue"
	"backend/internal/email"
	"backend/internal/moderation"
	"backend/internal/shardkeys"
	"backend/internal/shardtest"
)

// inbox keeps every sent email of each recipient.
type inbox map[string][]email.Message

func (i inbox) Send(_ context.Context, message email.Message) error {
	i[message.To] = append(i[message.To], message)
	return nil
}

// failingKeys refuses the first key that is asked for.
type failingKeys struct {
	shardkeys.Source
	failed bool
}

func (k *failingKeys) Subkey(
	ctx context.Context, number int32, purpose string,
) ([32]byte, error) {
	if !k.failed {
		k.failed = true
		return [32]byte{}, errors.New("no key")
	}
	return k.Source.Subkey(ctx, number, purpose)
}

// noticeWorker sends the emails of both portals to one inbox.
func (f *postsFixture) noticeWorker(keys shardkeys.Source) (*Worker, inbox) {
	f.t.Helper()
	renderer, err := email.NewRenderer()
	if err != nil {
		f.t.Fatal(err)
	}
	orgRenderer, err := email.NewOrgRenderer()
	if err != nil {
		f.t.Fatal(err)
	}
	sent := inbox{}
	w := New(f.app, slog.New(slog.NewTextHandler(io.Discard, nil)), "sgp",
		appconfig.Workers{}, appconfig.Marketplace{}, appconfig.Retention{},
		&HubEmailDelivery{
			TenantID: "sgp", Renderer: renderer, Sender: sent,
			LeaseTTL: time.Minute, MaxAttempts: 3,
			PublicBaseURL: "https://hub.example", Location: "singapore",
			Shards: anyShard{}, Keys: keys,
		}, nil, nil)
	w.EnableOrgs(appconfig.Workers{}, OrgWork{Email: OrgEmailDelivery{
		Renderer: orgRenderer, Sender: sent, Keys: keys,
		LeaseTTL: time.Minute, MaxAttempts: 3,
		PublicBaseURL: "https://orgs.example", Location: "singapore",
		Shards: anyShard{},
	}})
	f.t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.audit_events
            WHERE action IN ('moderation.notice.queued',
                             'moderation.notice.dropped')`)
		for address := range sent {
			f.exec(`DELETE FROM vetchium.hub_email_outbox
                WHERE recipient_email_address = $1`, address)
			f.exec(`DELETE FROM vetchium.org_email_outbox
                WHERE recipient_email_address = $1`, address)
		}
	})
	return w, sent
}

// notice seeds a decision that notifies the owner of a target, and answers the
// decision's ID. Its report and internal note must reach no email.
func (f *postsFixture) notice(
	owner pgtype.UUID, targetType, action string,
) string {
	f.t.Helper()
	return f.noticeOf(owner, targetType, "", action)
}

// noticeOf is notice for the case of the item key. An empty key names no item.
func (f *postsFixture) noticeOf(
	owner pgtype.UUID, targetType, key, action string,
) string {
	f.t.Helper()
	caseID, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	if key == "" {
		key = dbvalue.FormatUUID(caseID)
	}
	decisionID, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO vetchium.moderation_cases (case_id, target_type,
            target_key, owner_did)
        VALUES ($1, $2, $3, $4)`, caseID, targetType, key, owner)
	f.t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.moderation_cases WHERE case_id = $1`,
			caseID)
	})
	var reason, text *string
	if action == "hide" || action == "delete" || action == "suspend" {
		code, words := "V201", "Words for the author"
		reason, text = &code, &words
	}
	f.exec(`INSERT INTO vetchium.moderation_decisions (decision_id, case_id,
            action, reason_code, author_text, internal_note, notify,
            decided_by_admin_user_id, decided_by_email)
        VALUES ($1, $2, $3, $4, $5, 'Secret note', true, $1,
            'decider@admin.example')`,
		decisionID, caseID, action, reason, text)
	f.exec(`INSERT INTO vetchium.moderation_notices (decision_id)
        VALUES ($1)`, decisionID)
	return dbvalue.FormatUUID(decisionID)
}

func (f *postsFixture) runNotices(w *Worker) {
	f.t.Helper()
	for _, job := range []func(context.Context) error{
		w.queueModerationEmails, w.deliverHubEmail, w.deliverOrgEmail,
	} {
		if err := job(f.ctx); err != nil {
			f.t.Fatal(err)
		}
	}
}

func checkNotice(
	t *testing.T, name string, sent []email.Message, action string,
	words ...string,
) {
	t.Helper()
	if len(sent) != 1 {
		t.Errorf("%s: %d emails", name, len(sent))
		return
	}
	text := sent[0].TextBody
	whole := sent[0].Subject + text + sent[0].HTMLBody
	withReason := action == "hide" || action == "delete" || action == "suspend"
	for _, want := range words {
		if !strings.Contains(text, want) {
			t.Errorf("%s: %q lacks %q", name, text, want)
		}
	}
	if withReason != strings.Contains(text, "V201") ||
		withReason != strings.Contains(text, "Words for the author") {
		t.Errorf("%s: wrong reason in %q", name, text)
	}
	if strings.Contains(whole, "Secret note") ||
		strings.Contains(whole, "decider@admin.example") {
		t.Errorf("%s: email holds what the author must not see", name)
	}
}

// Each action on a Hub user's target sends one email in the user's language,
// in any state of the account (MOD-NTC-001, MOD-NTC-002).
func TestModerationNoticesEmailTheHubUserIntegration(t *testing.T) {
	f := newPostsFixture(t)
	w, sent := f.noticeWorker(shardtest.Keys{})
	cases := []struct {
		locale, target, action, item, named string
	}{
		{"en-US", "post", "hide", "Your post", "Hidden"},
		{"de-DE", "reply", "delete", "Ihre Antwort", "Gelöscht"},
		{"ta", "article", "restore", "உங்கள் கட்டுரை", "மீட்டமைக்கப்பட்டது"},
		{"en-US", "hub_user", "suspend", "Your account", "Suspended"},
		{"de-DE", "hub_user", "reinstate", "Ihr Konto", "Entsperrt"},
	}
	addresses := make([]string, len(cases))
	for i, test := range cases {
		did := f.newUser()
		addresses[i] = "posts-" + dbvalue.FormatUUID(did) + "@example.com"
		f.exec(`UPDATE vetchium.hub_users SET preferred_language = $2,
                hub_user_state = CASE WHEN $3 = 'suspend' THEN 'disabled'
                    ELSE 'active' END::vetchium.hub_user_state
            WHERE hub_user_did = $1`, did, test.locale, test.action)
		f.notice(did, test.target, test.action)
	}
	f.runNotices(w)
	for i, test := range cases {
		checkNotice(t, test.target+" "+test.action, sent[addresses[i]],
			test.action, test.item, test.named)
	}
	// The notices are consumed, so a second run sends nothing more.
	f.runNotices(w)
	for _, address := range addresses {
		if len(sent[address]) != 1 {
			t.Errorf("second run: %d emails", len(sent[address]))
		}
	}
}

// Every active superadmin of the Org gets the email, each in their own
// language, and nobody else does (MOD-NTC-002).
func TestModerationNoticesEmailTheOrgSuperadminsIntegration(t *testing.T) {
	f := newPostsFixture(t)
	w, sent := f.noticeWorker(shardtest.Keys{})
	cases := []struct {
		target, action string
	}{
		{"opening", "hide"}, {"opening", "restore"}, {"opening", "delete"},
		{"org", "suspend"}, {"org", "reinstate"},
	}
	org, users := f.orgWithUsers()
	for i, test := range cases {
		t.Run(test.target+" "+test.action, func(t *testing.T) {
			clear(sent)
			key := ""
			if test.target == "opening" {
				key = moderation.OpeningKey(org, int32(i+1))
			}
			f.noticeOf(org, test.target, key, test.action)
			f.runNotices(w)
			item, german := "Your Org", "Ihre Organisation"
			if test.target == "opening" {
				item, german = "Your Opening", "Ihre Stellenanzeige"
			}
			checkNotice(t, "en-US", sent[users["first"]], test.action,
				item, noticeDomain(org))
			checkNotice(t, "de-DE", sent[users["second"]], test.action, german)
			if len(sent) != 2 {
				t.Errorf("emails went to %d addresses", len(sent))
			}
			f.exec(`DELETE FROM vetchium.org_email_outbox
                WHERE recipient_email_address = ANY($1)`,
				[]string{users["first"], users["second"]})
		})
	}
}

// orgWithUsers seeds an Org with two active superadmins, a disabled one, and an
// active user without the permission.
func (f *postsFixture) orgWithUsers() (pgtype.UUID, map[string]string) {
	f.t.Helper()
	org := f.bareOrg()
	users := map[string]string{}
	for _, user := range []struct {
		name, state, language string
		superadmin            bool
	}{
		{"first", "active", "en-US", true},
		{"second", "active", "de-DE", true},
		{"disabled", "disabled", "en-US", true},
		{"member", "active", "en-US", false},
	} {
		id, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			f.t.Fatal(err)
		}
		address := user.name + "-" + dbvalue.FormatUUID(org) + "@notice.example"
		users[user.name] = address
		f.exec(`INSERT INTO vetchium.org_users (org_user_id, org_did,
                email_address, org_user_state, preferred_language, disabled_at)
            VALUES ($1, $2, $3, $4::text::vetchium.org_user_state, $5,
                CASE WHEN $4::text = 'disabled' THEN now() END)`,
			id, org, address, user.state, user.language)
		if user.superadmin {
			f.exec(`INSERT INTO vetchium.org_user_permissions
                    (org_user_id, permission)
                VALUES ($1, 'org:superadmin')`, id)
		}
	}
	return org, users
}

func noticeDomain(org pgtype.UUID) string {
	text := dbvalue.FormatUUID(org)
	return "notice-" + text[len(text)-12:] + ".example"
}

// bareOrg seeds a suspended-by-Vetchium Org and its domain, without users.
func (f *postsFixture) bareOrg() pgtype.UUID {
	f.t.Helper()
	org, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO vetchium.orgs (org_did, display_name, country,
            default_language, org_state, org_plan_oid)
        VALUES ($1, 'Noticed Org', 'DE', 'de-DE', 'admin_suspended',
            'org-free-tier')`, org)
	f.exec(`INSERT INTO vetchium.org_domains (org_did, domain,
            verification_token, last_verified_at, last_conclusive_at,
            next_check_at)
        VALUES ($1, $2, 'abcdefghijklmnopqrstuvwxyz', now(), now(),
            now() + interval '1 day')`, org, noticeDomain(org))
	f.t.Cleanup(func() {
		f.exec(`DELETE FROM vetchium.orgs WHERE org_did = $1`, org)
	})
	return org
}

// A notice with nobody to tell is consumed and audited, and a failed one stays
// for the next run.
func TestModerationNoticesDropAndRetryIntegration(t *testing.T) {
	f := newPostsFixture(t)
	w, sent := f.noticeWorker(&failingKeys{Source: shardtest.Keys{}})

	did := f.newUser()
	address := "posts-" + dbvalue.FormatUUID(did) + "@example.com"
	decision := f.notice(did, "post", "hide")
	remaining := func(id string) string {
		return f.scalar(`SELECT count(*)::text FROM vetchium.moderation_notices
            WHERE decision_id = $1`, id)
	}
	if err := w.queueModerationEmails(f.ctx); err == nil {
		t.Fatal("a run without a key succeeded")
	}
	if got := remaining(decision); got != "1" {
		t.Fatalf("notices after the failure = %s", got)
	}
	f.runNotices(w)
	if got := remaining(decision); got != "0" || len(sent[address]) != 1 {
		t.Fatalf("after the retry: %s notices, %d emails",
			got, len(sent[address]))
	}

	gone, err := dbvalue.NewUUIDv7(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dropped := []string{
		f.notice(gone, "hub_user", "suspend"),
		f.notice(f.bareOrg(), "org", "suspend"),
	}
	clear(sent)
	f.runNotices(w)
	for _, id := range dropped {
		audited := f.scalar(`SELECT string_agg(action || ' ' ||
                (payload->>'emails'), ',')
            FROM vetchium.audit_events WHERE entity_id = $1`, id)
		if remaining(id) != "0" || audited != "moderation.notice.dropped 0" {
			t.Errorf("notice %s: %s, audit %q", id, remaining(id), audited)
		}
	}
	if len(sent) != 0 {
		t.Errorf("emails about dropped notices = %d", len(sent))
	}
}
