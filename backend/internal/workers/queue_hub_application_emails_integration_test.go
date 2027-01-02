package workers

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"backend/internal/appconfig"
	"backend/internal/dbvalue"
	"backend/internal/email"
	"backend/internal/shardtest"
)

// mailbox keeps the text of each sent email by its recipient.
type mailbox map[string]string

func (m mailbox) Send(_ context.Context, message email.Message) error {
	m[message.To] = message.Subject + "\n" + message.TextBody
	return nil
}

// An email names a deleted Opening in the applicant's language, and another
// Opening by its own title (MOD-OPN-007).
func TestApplicationEmailNamesADeletedOpeningInTheReadersLanguageIntegration(
	t *testing.T,
) {
	f := newPostsFixture(t)
	told := map[bool]string{}
	for _, deleted := range []bool{false, true} {
		did := f.newUser()
		address := "posts-" + dbvalue.FormatUUID(did) + "@example.com"
		told[deleted] = address
		f.exec(`UPDATE vetchium.hub_users SET preferred_language = 'de-DE'
            WHERE hub_user_did = $1`, did)
		f.exec(`INSERT INTO vetchium.hub_application_notices (hub_user_did,
                notice, org_display_name, opening_title, opening_deleted)
            VALUES ($1, 'status_changed', 'Org', 'Stored title', $2)`,
			did, deleted)
		t.Cleanup(func() {
			f.exec(`DELETE FROM vetchium.hub_email_outbox
                WHERE recipient_email_address = $1`, address)
		})
	}

	renderer, err := email.NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	sent := mailbox{}
	worker := New(f.app, slog.New(slog.NewTextHandler(io.Discard, nil)), "sgp",
		appconfig.Workers{}, appconfig.Marketplace{}, appconfig.Retention{},
		&HubEmailDelivery{
			TenantID: "sgp", Renderer: renderer, Sender: sent,
			LeaseTTL: time.Minute, MaxAttempts: 3,
			PublicBaseURL: "https://hub.example", Location: "singapore",
			Shards: anyShard{}, Keys: shardtest.Keys{},
		}, nil, nil)
	if err := worker.queueHubApplicationEmails(f.ctx); err != nil {
		t.Fatal(err)
	}
	if err := worker.deliverHubEmail(f.ctx); err != nil {
		t.Fatal(err)
	}

	if text := sent[told[false]]; !strings.Contains(text, "Stored title") {
		t.Errorf("email about an Opening = %q", text)
	}
	if text := sent[told[true]]; strings.Contains(text, "Stored title") ||
		!strings.Contains(text, "Entfernte Stellenanzeige") {
		t.Errorf("email about a deleted Opening = %q", text)
	}
}
