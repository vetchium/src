package usersearch

import (
	"strings"
	"testing"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	followsspec "github.com/vetchium/src/typespec/hub/follows"
)

func TestPatternsEscapeWildcards(t *testing.T) {
	t.Parallel()
	contains, prefix := Patterns(`a%b_c\d`)
	if contains != `%a\%b\_c\\d%` || prefix != `a\%b\_c\\d%` {
		t.Fatalf("contains %q, prefix %q", contains, prefix)
	}
}

var (
	secret   = [32]byte{1}
	position = followsspec.UserSearchPosition{
		PrefixRank: 1, SortName: "ann", Handle: "abcde000-123456789ab",
	}
)

func TestKeyRoundTrips(t *testing.T) {
	t.Parallel()
	key, err := SignKey(secret, "user", "sgp", "ann", position)
	if err != nil {
		t.Fatal(err)
	}
	if !common.IsPaginationKey(key) {
		t.Fatalf("key %q is not a pagination key", key)
	}
	got, ok := VerifyKey(secret, "user", "sgp", "ann", key)
	if !ok || got != position {
		t.Fatalf("got %+v, %v", got, ok)
	}
}

func TestKeyRefusesTamperingAndOtherSearches(t *testing.T) {
	t.Parallel()
	key, err := SignKey(secret, "user", "sgp", "ann", position)
	if err != nil {
		t.Fatal(err)
	}
	payload, signature, _ := strings.Cut(string(key), ".")
	first := "A"
	if payload[0] == 'A' {
		first = "B"
	}
	flipped := first + payload[1:]
	other := [32]byte{2}
	for name, tc := range map[string]struct {
		secret [32]byte
		user   string
		region directoryspec.TenantID
		query  string
		key    string
	}{
		"payload altered": {secret, "user", "sgp", "ann", flipped + "." + signature},
		"signature altered": {secret, "user", "sgp", "ann",
			payload + "." + signature[1:]},
		"no signature": {secret, "user", "sgp", "ann", payload},
		"garbage":      {secret, "user", "sgp", "ann", "not a key"},
		"other secret": {other, "user", "sgp", "ann", string(key)},
		"other user":   {secret, "someone", "sgp", "ann", string(key)},
		"other region": {secret, "user", "usa1", "ann", string(key)},
		"other query":  {secret, "user", "sgp", "bob", string(key)},
	} {
		if _, ok := VerifyKey(tc.secret, tc.user, tc.region, tc.query,
			common.PaginationKey(tc.key)); ok {
			t.Errorf("%s: key verified", name)
		}
	}
}

func TestKeyRefusesAPositionTheDatabaseCannotCompare(t *testing.T) {
	t.Parallel()
	key, err := SignKey(secret, "user", "sgp", "ann",
		followsspec.UserSearchPosition{PrefixRank: 7, SortName: "", Handle: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := VerifyKey(secret, "user", "sgp", "ann", key); ok {
		t.Fatal("verified an invalid position")
	}
}
