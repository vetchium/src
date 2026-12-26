package mesh

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"backend/internal/directoryclient"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	profilespec "github.com/vetchium/src/typespec/hub/profile"

	"backend/internal/db/sqlc"
)

type pictureSignerStub struct {
	url string
}

func (s pictureSignerStub) SignGet(context.Context, pgtype.UUID) (string, error) {
	return s.url, nil
}

func TestPublicProfileProjectionExcludesPrivateData(t *testing.T) {
	row := sqlc.GetHubPublicProfileRow{
		DisplayName: "Ada", Handle: "abcde000-123456789ab",
		ResidentCountry: "SG",
		Websites: []byte(`[{"id":"01987aef-1234-7abc-8abc-123456789abd",` +
			`"url":"https://github.com/ada"}]`),
		WorkExperiences: []byte(`[{"id":"01987aef-1234-7abc-8abc-123456789abc",` +
			`"employer_domain":"example.com","job_title":"Engineer",` +
			`"start_month":"2020-06"}]`),
		Certifications:            []byte(`[]`),
		LanguageAbilities:         []byte(`[]`),
		EducationalQualifications: []byte(`[]`),
	}
	profile, err := publicProfileFromRow(context.Background(), row, nil)
	if err != nil || len(profile.WorkExperiences) != 1 ||
		profile.WorkExperiences[0].StartMonth != "2020-06" ||
		len(profile.Websites) != 1 ||
		profile.Websites[0].URL != "https://github.com/ada" {
		t.Fatalf("projection = %+v, %v", profile, err)
	}
	encoded, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, privateField := range []string{
		"hub_user_did", "email_address", "first_verified_at",
		"last_verified_at", "profile_version",
	} {
		if strings.Contains(string(encoded), privateField) {
			t.Fatalf("private field %s leaked: %s", privateField, encoded)
		}
	}
	row.ProfilePictureObjectID = pgtype.UUID{Valid: true}
	if _, err := publicProfileFromRow(context.Background(), row, nil); err == nil {
		t.Fatal("picture without a signed URL was silently omitted")
	}
	const signedURL = "https://media.sgp.vetchium.com/hub-profile-pictures/object?X-Amz-Signature=abc"
	profile, err = publicProfileFromRow(context.Background(), row,
		pictureSignerStub{url: signedURL})
	if err != nil || profile.ProfilePictureURL == nil ||
		*profile.ProfilePictureURL != signedURL {
		t.Fatalf("signed profile picture projection = %+v, %v", profile, err)
	}
}

func TestPeerViewerMustBeHomedByCertificateTenant(t *testing.T) {
	const viewer = "01987aef-1234-7abc-8abc-123456789abc"
	const handle = "abcde000-123456789ab"
	request := profilespec.PeerReadProfileRequest{
		ViewerHubUserDID: viewer,
		ViewerHandle:     handle,
	}
	resolved := directoryclient.ProfileSlugRoute{
		ResolveProfileSlugResponse: directoryspec.ResolveProfileSlugResponse{
			HubUserDID: viewer,
			Slug:       handle,
			Kind:       directoryspec.ProfileSlugKindHandle,
		},
		HomeTenantID: "sgp",
	}
	if !viewerBelongsToCaller(resolved, request, "sgp") {
		t.Fatal("correct tenant and permanent identity were denied")
	}
	if viewerBelongsToCaller(resolved, request, "deu") {
		t.Fatal("wrong caller tenant was accepted")
	}
	resolved.Kind = directoryspec.ProfileSlugKindAlias
	if viewerBelongsToCaller(resolved, request, "sgp") {
		t.Fatal("alias was accepted as permanent viewer handle")
	}
	resolved.Kind = directoryspec.ProfileSlugKindHandle
	resolved.HubUserDID = "01987aef-1234-7abc-8abc-123456789abd"
	if viewerBelongsToCaller(resolved, request, "sgp") {
		t.Fatal("mismatched viewer DID was accepted")
	}
}

func TestResolvedAliasMustMatchEffectiveHomeProfile(t *testing.T) {
	alias := directoryspec.HubAlias("friendly-name")
	profile := profilespec.PublicProfile{
		Handle: "abcde000-123456789ab", ProfileAlias: &alias,
	}
	resolved := directoryclient.ProfileSlugRoute{
		ResolveProfileSlugResponse: directoryspec.ResolveProfileSlugResponse{
			Slug: string(alias),
			Kind: directoryspec.ProfileSlugKindAlias,
		},
	}
	if !profileMatchesResolvedSlug(profile, resolved) {
		t.Fatal("effective alias was rejected")
	}
	profile.ProfileAlias = nil
	if profileMatchesResolvedSlug(profile, resolved) {
		t.Fatal("directory-only alias survived local entitlement removal")
	}
	resolved.Kind = directoryspec.ProfileSlugKindHandle
	resolved.Slug = string(profile.Handle)
	if !profileMatchesResolvedSlug(profile, resolved) {
		t.Fatal("permanent handle was rejected")
	}
	resolved.Slug = "other000-123456789ab"
	if profileMatchesResolvedSlug(profile, resolved) {
		t.Fatal("stale directory handle was accepted")
	}
}

func TestFollowerRangeBoundaries(t *testing.T) {
	t.Parallel()
	for count, want := range map[int32]profilespec.FollowerRange{
		0: profilespec.FollowerRangeNone, 1: profilespec.FollowerRange1,
		9: profilespec.FollowerRange1, 10: profilespec.FollowerRange10,
		99: profilespec.FollowerRange10, 100: profilespec.FollowerRange100,
		999: profilespec.FollowerRange100, 1000: profilespec.FollowerRange1000,
		9999: profilespec.FollowerRange1000, 10000: profilespec.FollowerRange10000,
		99999: profilespec.FollowerRange10000, 100000: profilespec.FollowerRange100000,
		1 << 30: profilespec.FollowerRange100000,
	} {
		if got := FollowerRange(count); got != want {
			t.Errorf("FollowerRange(%d) = %q, want %q", count, got, want)
		}
	}
}

func TestPublicProfileCarriesTheFollowerRange(t *testing.T) {
	t.Parallel()
	row := sqlc.GetHubPublicProfileRow{
		DisplayName: "Ada", Handle: "abcde000-123456789ab", ResidentCountry: "SG",
		FollowerCount: 42, Websites: []byte(`[]`), WorkExperiences: []byte(`[]`),
		Certifications: []byte(`[]`), LanguageAbilities: []byte(`[]`),
		EducationalQualifications: []byte(`[]`),
	}
	profile, err := publicProfileFromRow(context.Background(), row, nil)
	if err != nil || profile.FollowerRange != profilespec.FollowerRange10 {
		t.Fatalf("range = %q, %v", profile.FollowerRange, err)
	}
	encoded, err := json.Marshal(profile)
	if err != nil || strings.Contains(string(encoded), "42") {
		t.Fatalf("the count leaked: %s, %v", encoded, err)
	}
}
