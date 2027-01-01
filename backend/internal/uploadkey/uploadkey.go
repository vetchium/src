// Package uploadkey derives what makes a retried image upload find its staged
// object (agent-guides/object-storage.md).
package uploadkey

import (
	"crypto/hmac"
	"crypto/sha256"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
)

// ObjectID is a keyed, UUID-shaped identifier: a retry recovers the same
// staged object after a crash, and the storage key cannot be guessed.
func ObjectID(
	secret [32]byte, did pgtype.UUID, key common.IdempotencyKey,
) pgtype.UUID {
	mac := hmac.New(sha256.New, secret[:])
	_, _ = mac.Write(did.Bytes[:])
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(key))
	sum := mac.Sum(nil)
	var id pgtype.UUID
	copy(id.Bytes[:], sum[:16])
	id.Bytes[6] = (id.Bytes[6] & 0x0f) | 0x40
	id.Bytes[8] = (id.Bytes[8] & 0x3f) | 0x80
	id.Valid = true
	return id
}

// RequestDigest binds an idempotency key to the content type and the bytes.
func RequestDigest(contentType string, source []byte) [32]byte {
	hash := sha256.New()
	_, _ = hash.Write([]byte(contentType))
	_, _ = hash.Write([]byte{0})
	_, _ = hash.Write(source)
	var digest [32]byte
	copy(digest[:], hash.Sum(nil))
	return digest
}
