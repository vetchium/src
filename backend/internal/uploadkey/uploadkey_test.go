package uploadkey

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vetchium/src/typespec/common"
)

func TestObjectIDAndRequestDigest(t *testing.T) {
	secret := [32]byte{1, 2, 3}
	did := pgtype.UUID{Bytes: [16]byte{4, 5, 6}, Valid: true}
	key := common.IdempotencyKey("upload-key")
	id := ObjectID(secret, did, key)
	if !id.Valid || id.Bytes[6]>>4 != 4 || id.Bytes[8]>>6 != 2 ||
		id != ObjectID(secret, did, key) {
		t.Fatalf("object id is not stable and UUID-shaped: %+v", id)
	}
	if id == ObjectID(secret, did, "other-key") {
		t.Fatal("different idempotency keys share an object id")
	}
	if id == ObjectID([32]byte{9}, did, key) {
		t.Fatal("changing the secret did not change the object id")
	}
	digest := RequestDigest("image/jpeg", []byte("bytes"))
	if digest == RequestDigest("image/png", []byte("bytes")) ||
		digest == RequestDigest("image/jpeg", []byte("other")) {
		t.Fatal("request digest did not bind content type and bytes")
	}
}
