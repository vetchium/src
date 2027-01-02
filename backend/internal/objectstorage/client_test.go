package objectstorage

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"backend/internal/answercache"
)

func TestSignGetUsesBrowserOriginAndTenMinuteExpiry(t *testing.T) {
	client, err := New(
		"http://seaweedfs-sgp:8333", "https://media.sgp.vetchium.com",
		"testaccesskey1234", "testsecretkey1234567890123456789012",
	)
	if err != nil {
		t.Fatal(err)
	}
	id := pgtype.UUID{Bytes: [16]byte{1, 2, 3}, Valid: true}
	signed, err := client.SignGet(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	if u.Scheme != "https" || u.Host != "media.sgp.vetchium.com" ||
		u.Path != "/hub-profile-pictures/01020300-0000-0000-0000-000000000000" ||
		u.Query().Get("X-Amz-Expires") != "600" ||
		u.Query().Get("X-Amz-Signature") == "" ||
		!strings.Contains(u.Query().Get("X-Amz-Credential"), "testaccesskey1234") ||
		strings.Contains(signed, "testsecretkey") {
		t.Fatalf("invalid signed media URL: %s", signed)
	}
}

// A logo link can be used from a cached Opening search answer as late as the
// cache time after it was signed, and must then stay valid for that long again.
func TestLogoLinksOutliveCachedAnswers(t *testing.T) {
	if logoURLTTL <= 2*answercache.MaxTTL {
		t.Fatalf("logo links last %s, answers up to %s", logoURLTTL, answercache.MaxTTL)
	}
	client, err := New(
		"http://seaweedfs-sgp:8333", "https://media.sgp.vetchium.com",
		"testaccesskey1234", "testsecretkey1234567890123456789012",
	)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := client.SignLogoGet(context.Background(),
		pgtype.UUID{Bytes: [16]byte{1}, Valid: true})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(signed)
	if err != nil || u.Query().Get("X-Amz-Expires") != "900" {
		t.Fatalf("signed logo URL: %s, %v", signed, err)
	}
}

func TestSignOfferLetterGetUsesItsOwnBucket(t *testing.T) {
	client, err := New(
		"http://seaweedfs-sgp:8333", "https://media.sgp.vetchium.com",
		"testaccesskey1234", "testsecretkey1234567890123456789012",
	)
	if err != nil {
		t.Fatal(err)
	}
	id := pgtype.UUID{Bytes: [16]byte{1, 2, 3}, Valid: true}
	signed, err := client.SignOfferLetterGet(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "media.sgp.vetchium.com" ||
		u.Path != "/org-offer-letters/01020300-0000-0000-0000-000000000000" ||
		u.Query().Get("X-Amz-Expires") != "600" {
		t.Fatalf("invalid signed offer letter URL: %s", signed)
	}
	if _, err := client.SignOfferLetterGet(
		context.Background(), pgtype.UUID{},
	); err == nil {
		t.Fatal("signed an invalid object id")
	}
}

// An Article image is read for longer than other media (ART-IMG-007).
func TestSignArticleImageGetLastsAnHour(t *testing.T) {
	client, err := New(
		"http://seaweedfs-sgp:8333", "https://media.sgp.vetchium.com",
		"testaccesskey1234", "testsecretkey1234567890123456789012",
	)
	if err != nil {
		t.Fatal(err)
	}
	id := pgtype.UUID{Bytes: [16]byte{1, 2, 3}, Valid: true}
	signed, err := client.SignArticleImageGet(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(signed)
	if err != nil || u.Host != "media.sgp.vetchium.com" ||
		u.Path != "/hub-article-images/01020300-0000-0000-0000-000000000000" ||
		u.Query().Get("X-Amz-Expires") != "3600" {
		t.Fatalf("signed Article image URL: %s, %v", signed, err)
	}
}

func TestClientRejectsMissingCredentialsAndUnsafeOrigins(t *testing.T) {
	for _, tc := range []struct {
		private string
		media   string
		key     string
		secret  string
	}{
		{"http://s3:8333", "https://media.example.com", "", ""},
		{"http://s3:8333/path", "https://media.example.com", "testaccesskey1234", "testsecretkey1234567890123456789012"},
		{"http://s3:8333", "https://media.example.com/?bucket=all", "testaccesskey1234", "testsecretkey1234567890123456789012"},
		{"http://s3:8333", "https://user@media.example.com", "testaccesskey1234", "testsecretkey1234567890123456789012"},
	} {
		if _, err := New(tc.private, tc.media, tc.key, tc.secret); err == nil {
			t.Errorf("accepted unsafe object-storage configuration: %+v", tc)
		}
	}
}
