package workers

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/dbvalue"
	"backend/internal/email"
	"backend/internal/moderation"
	"backend/internal/postid"
	"backend/internal/shardtest"
)

// The words of the seeded items, which no email may hold.
const itemWords = "Unsent item words"

var noticeLocales = []struct {
	locale, published, opening, date string
}{
	{"en-US", "Published: ", "Opening number: ", "04 Mar 2026"},
	{"de-DE", "Veröffentlicht am: ", "Stellennummer: ", "04.03.2026"},
	{"ta", "வெளியிடப்பட்ட நாள்: ", "வேலை வாய்ப்பு எண்: ", "04 Mar 2026"},
}

var contentActions = []string{"hide", "restore", "delete"}

// A stored post, reply, or Article is named by its link, and a deleted one by
// its date of publication (MOD-NTC-002).
func TestModerationNoticesNameTheContentIntegration(t *testing.T) {
	f := newPostsFixture(t)
	w, sent := f.noticeWorker(shardtest.Keys{})
	for _, locale := range noticeLocales {
		for _, kind := range []string{"post", "reply", "article"} {
			for _, action := range contentActions {
				name := locale.locale + " " + kind + " " + action
				t.Run(name, func(t *testing.T) {
					clear(sent)
					author, owner := f.newUser(), f.newUser()
					f.exec(`UPDATE vetchium.hub_users SET preferred_language = $2
                        WHERE hub_user_did = $1`, author, locale.locale)
					key, path := f.moderatedContent(author, owner, kind, action)
					f.noticeOf(author, kind, key, action)
					f.runNotices(w)
					link := "https://hub.example" + path +
						"?country=SG&location=singapore"
					dated := locale.published + locale.date
					address := "posts-" + dbvalue.FormatUUID(author) +
						"@example.com"
					checkItem(t, sent[address], action == "delete", link, dated)
				})
			}
		}
	}
}

// Only its editor shows an Article that a restore leaves unpublished.
func TestModerationNoticeLinksAnUnpublishedArticleToItsEditorIntegration(
	t *testing.T,
) {
	f := newPostsFixture(t)
	w, sent := f.noticeWorker(shardtest.Keys{})
	author := f.newUser()
	id, err := postid.New()
	if err != nil {
		t.Fatal(err)
	}
	f.exec(`INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did, kind,
            state)
        VALUES ($1, $2, 'article', 'unpublished')`, id, author)
	f.noticeOf(author, "article", id, "restore")
	f.runNotices(w)
	got := sent["posts-"+dbvalue.FormatUUID(author)+"@example.com"]
	want := "https://hub.example/articles/" + id +
		"/edit?country=SG&location=singapore"
	if len(got) != 1 || !strings.Contains(got[0].TextBody, want) {
		t.Fatalf("emails = %+v, want %q", got, want)
	}
}

// An Opening keeps its number, and a stored one also has its link in the Orgs
// portal (MOD-NTC-002).
func TestModerationNoticesNameTheOpeningIntegration(t *testing.T) {
	f := newPostsFixture(t)
	w, sent := f.noticeWorker(shardtest.Keys{})
	org := f.bareOrg()
	var creator pgtype.UUID
	addresses := map[string]string{}
	for _, locale := range noticeLocales {
		id, err := dbvalue.NewUUIDv7(time.Now())
		if err != nil {
			t.Fatal(err)
		}
		address := strings.ToLower(locale.locale) + "-" +
			dbvalue.FormatUUID(org) + "@notice.example"
		addresses[locale.locale], creator = address, id
		f.exec(`INSERT INTO vetchium.org_users (org_user_id, org_did,
                email_address, org_user_state, preferred_language)
            VALUES ($1, $2, $3, 'active', $4)`, id, org, address, locale.locale)
		f.exec(`INSERT INTO vetchium.org_user_permissions
                (org_user_id, permission) VALUES ($1, 'org:superadmin')`, id)
	}
	for i, action := range contentActions {
		number := int32(i + 3)
		t.Run(action, func(t *testing.T) {
			clear(sent)
			opening, err := dbvalue.NewUUIDv7(time.Now())
			if err != nil {
				t.Fatal(err)
			}
			f.exec(`INSERT INTO vetchium.org_openings (org_opening_id, org_did,
                    opening_number, opening_state, created_by,
                    first_published_at, expires_at, moderation_hidden_at,
                    moderation_deleted_at)
                VALUES ($1, $2, $3, 'published', $4, now(),
                    now() + interval '180 days',
                    CASE WHEN $5::text <> 'restore' THEN now() END,
                    CASE WHEN $5::text = 'delete' THEN now() END)`,
				opening, org, number, creator, action)
			f.noticeOf(org, "opening", moderation.OpeningKey(org, number), action)
			f.runNotices(w)
			digits := string(rune('0' + number))
			link := "https://orgs.example/openings/" + digits +
				"?country=SG&location=singapore"
			for _, locale := range noticeLocales {
				named := locale.opening + digits
				got := sent[addresses[locale.locale]]
				if len(got) != 1 {
					t.Fatalf("%s: %d emails", locale.locale, len(got))
				}
				text := got[0].TextBody
				if !strings.Contains(text, named) {
					t.Errorf("%s: %q lacks %q", locale.locale, text, named)
				}
				linked := strings.Contains(text, link)
				if linked == (action == "delete") ||
					(!linked && strings.Contains(text, "https://")) {
					t.Errorf("%s: wrong link in %q", locale.locale, text)
				}
			}
		})
	}
}

// moderatedContent seeds the author's item as the action leaves it, published
// on 4 March 2026, and answers its case key and its path in the Hub portal.
func (f *postsFixture) moderatedContent(
	author, owner pgtype.UUID, kind, action string,
) (string, string) {
	f.t.Helper()
	state := map[string]string{
		"hide": "hidden", "restore": "live", "delete": "taken_down",
	}[action]
	published := time.Date(2026, time.March, 4, 12, 0, 0, 0, time.UTC)
	handle := func(did pgtype.UUID) string {
		return f.scalar(`SELECT handle FROM vetchium.hub_users
            WHERE hub_user_did = $1`, did)
	}
	id, err := postid.New()
	if err != nil {
		f.t.Fatal(err)
	}
	if kind == "reply" {
		post := f.newPost(owner, false)
		f.exec(`INSERT INTO vetchium.hub_reply_texts (reply_id,
                author_hub_user_did, post_owner_hub_user_did, post_owner_handle,
                post_owner_country_shard_id, post_id, body, state, removed_at,
                created_at)
            VALUES ($1, $2, $3, $4, 103, $5,
                CASE WHEN $6::text <> 'taken_down' THEN $7::text END,
                $6::text::vetchium.hub_reply_text_state,
                CASE WHEN $6::text = 'taken_down' THEN now() END, $8)`,
			id, author, owner, handle(owner), post, state, itemWords, published)
		return id, "/u/" + handle(owner) + "/posts/" + post + "/replies/" + id
	}
	// An Article post has no body of its own.
	f.exec(`INSERT INTO vetchium.hub_posts (post_id, author_hub_user_did, kind,
            body, state, removed_at, created_at)
        VALUES ($1, $2, $3::text::vetchium.hub_post_kind,
            CASE WHEN $3::text = 'post' AND $4::text <> 'taken_down'
                THEN $5::text END,
            $4::text::vetchium.hub_post_state,
            CASE WHEN $4::text = 'taken_down' THEN now() END, $6)`,
		id, author, kind, state, itemWords, published)
	return id, "/u/" + handle(author) + "/posts/" + id
}

// checkItem checks that the one email names its content by link, or by date
// once the content is deleted, and never by its words.
func checkItem(
	t *testing.T, sent []email.Message, deleted bool, link, dated string,
) {
	t.Helper()
	if len(sent) != 1 {
		t.Fatalf("%d emails", len(sent))
	}
	text := sent[0].TextBody
	whole := sent[0].Subject + text + sent[0].HTMLBody
	if strings.Contains(text, link) == deleted ||
		strings.Contains(text, dated) != deleted ||
		(deleted && strings.Contains(whole, "https://")) {
		t.Errorf("wrong item in %q", text)
	}
	if strings.Contains(whole, itemWords) {
		t.Errorf("email holds words of the item: %q", whole)
	}
}
