package idempotency

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"backend/internal/apiserver"
	"backend/internal/db/sqlc"
	"backend/internal/dbvalue"
)

func TestRunKeysTheLedgerByNumberIntegration(t *testing.T) {
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	id, err := dbvalue.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	binding := dbvalue.FormatUUID(id)
	const operation = "test:ledger-number"
	const key = "ledger-number-key-000000001"
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM
            vetchium.idempotency_ledger WHERE binding_id = $1`, binding)
	})
	if _, err := pool.Exec(ctx, `INSERT INTO vetchium.idempotency_ledger
        (operation, binding_id, idempotency_key, request_digest,
         created_at, expires_at, country_shard_id)
        VALUES ($1, $2, $3, sha256('old'), now() - interval '2 hours',
                now() - interval '1 hour', 5)`,
		operation, binding, key); err != nil {
		t.Fatal(err)
	}

	runtime := apiserver.New(
		pool, slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	plain := func(value []byte) ([]byte, error) { return value, nil }
	works := 0
	call := func(number int32) (int, string) {
		response := httptest.NewRecorder()
		Run(runtime, response,
			httptest.NewRequest(http.MethodPost, "/mutation", nil),
			Request{
				Operation: operation, BindingID: binding, Key: key,
				Payload: "payload", CountryShardID: number,
				ExpiresAt: time.Now().Add(time.Hour),
			},
			Cipher{Encrypt: plain, Decrypt: plain},
			func(*sqlc.Queries) (Result[int], *APIProblem, error) {
				works++
				return Result[int]{Status: http.StatusOK, Body: works}, nil, nil
			},
		)
		return response.Code, response.Body.String()
	}
	numbers := func() []int32 {
		rows, err := pool.Query(ctx, `SELECT country_shard_id
            FROM vetchium.idempotency_ledger WHERE binding_id = $1
            ORDER BY country_shard_id`, binding)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var found []int32
		for rows.Next() {
			var number int32
			if err := rows.Scan(&number); err != nil {
				t.Fatal(err)
			}
			found = append(found, number)
		}
		return found
	}

	// The expired row of another number stays for prune-idempotency.
	status, body := call(0)
	if status != http.StatusOK || body != "1" {
		t.Fatalf("first request = %d %q", status, body)
	}
	if got := numbers(); !slices.Equal(got, []int32{0, 5}) {
		t.Fatalf("ledger numbers = %v, want [0 5]", got)
	}
	// Pruning takes the expired row and not the live one of the same key.
	if _, err := sqlc.New(pool).PruneExpiredIdempotency(ctx, 5); err != nil {
		t.Fatal(err)
	}
	if got := numbers(); !slices.Equal(got, []int32{0}) {
		t.Fatalf("ledger numbers after pruning = %v, want [0]", got)
	}
	// A replay finds the row whatever number it names.
	for _, number := range []int32{0, 9} {
		status, body = call(number)
		if status != http.StatusOK || body != "1" || works != 1 {
			t.Fatalf("replay with %d = %d %q after %d runs",
				number, status, body, works)
		}
	}
}
