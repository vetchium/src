package main

import (
	"regexp"
	"testing"

	"backend/internal/credentials"
)

func TestSessionTokenIsDeterministicAndLoginShaped(t *testing.T) {
	t.Parallel()
	key := []byte("key")
	token, hash := sessionToken(key, "sgp", "hub", 7, 0)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(token) {
		t.Fatalf("token %q is not 64 hex characters", token)
	}
	again, _ := sessionToken(key, "sgp", "hub", 7, 0)
	if token != again {
		t.Fatal("the same account got two tokens")
	}
	if string(hash) != string(credentials.TokenHash(token)) {
		t.Fatal("hash is not the SHA-256 of the token")
	}
	seen := map[string]bool{token: true}
	for _, other := range [][2]any{
		{"deu", "hub"}, {"sgp", "org"},
	} {
		got, _ := sessionToken(key, other[0].(string), other[1].(string), 7, 0)
		if seen[got] {
			t.Fatalf("%v collides", other)
		}
		seen[got] = true
	}
	for _, got := range []string{
		func() string { v, _ := sessionToken(key, "sgp", "hub", 8, 0); return v }(),
		func() string { v, _ := sessionToken(key, "sgp", "hub", 7, 1); return v }(),
		func() string { v, _ := sessionToken([]byte("other"), "sgp", "hub", 7, 0); return v }(),
	} {
		if seen[got] {
			t.Fatal("a different input gave an equal token")
		}
		seen[got] = true
	}
}
