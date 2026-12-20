package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"backend/internal/credentials"
)

// sessionToken derives the session token of one account from the per-deploy
// key, so that every run reproduces the tokens of the accounts it seeded
// before. A login issues 32 random bytes as 64 hex characters
// (credentials.NewToken); the HMAC output has the same shape. Kind is "hub"
// or "org"; the user is 0 for a Hub user.
func sessionToken(
	key []byte, region, kind string, account, user int,
) (token string, hash []byte) {
	mac := hmac.New(sha256.New, key)
	_, _ = fmt.Fprintf(mac, "%s|%s|%d|%d", region, kind, account, user)
	token = hex.EncodeToString(mac.Sum(nil))
	return token, credentials.TokenHash(token)
}
