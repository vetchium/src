// Package commandtest runs one command family between two accounts of one
// tenant that have different numbers, in database tests
// (agent-guides/country-shards.md, CS-MSG-005).
package commandtest

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	federationspec "github.com/vetchium/src/typespec/federation"

	"backend/internal/dbvalue"
	"backend/internal/federation/commands"
	"backend/internal/shardkeys"
	"backend/internal/shardtest"
)

const tenantID = "sgp"

// Initiator and Authority are the numbers that a Case seeds its accounts in.
const (
	Initiator int32 = 104
	Authority int32 = 105
)

// Case is one request between freshly seeded accounts: Request.Owner has the
// number Initiator, and Request.Authority has the number Authority.
type Case struct {
	Request commands.Request
	// HandlerRow selects the xmin::text of each row that only the handler
	// writes, one row for one execution.
	HandlerRow  string
	HandlerArgs []any
	// HandlerTables are written by the handler in the transaction that
	// HandlerRow selects.
	HandlerTables []string
}

// Family is what Run needs about one command family.
type Family struct {
	// Owner seeds accounts; App runs the code under test.
	Owner, App *pgxpool.Pool
	Registry   *commands.Registry
	// Success seeds accounts for a command that the authority accepts.
	Success func(t *testing.T) Case
	// Refusal seeds accounts for a command that the authority rejects.
	Refusal func(t *testing.T) Case
}

// Pools returns a pool of the schema owner and one of the application role,
// and skips t without a database.
func Pools(t *testing.T) (*pgxpool.Pool, *pgxpool.Pool) {
	t.Helper()
	databaseURL := os.Getenv("TENANT_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TENANT_DATABASE_URL is not set")
	}
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	config.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE vetchium_app")
		return err
	}
	app, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	return shardtest.OwnerPool(t, databaseURL), app
}

type keys struct {
	mu    sync.Mutex
	fail  bool
	fixed shardtest.Keys
}

func (k *keys) Subkey(
	ctx context.Context, number int32, purpose string,
) ([32]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.fail {
		return [32]byte{}, errors.New("process stopped before it settled")
	}
	return k.fixed.Subkey(ctx, number, purpose)
}

func (k *keys) StoredSubkey(
	ctx context.Context, number int32, purpose string,
) ([32]byte, error) {
	return k.fixed.StoredSubkey(ctx, number, purpose)
}

func (k *keys) stop(stop bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.fail = stop
}

type noRelay struct{ t *testing.T }

func (r noRelay) Execute(
	context.Context, federationspec.RelayCommandRequest,
) (commands.Response, error) {
	r.t.Error("a local authority must not use the relay")
	return commands.Response{}, commands.ErrOutcomeUnknown
}

type runner struct {
	family Family
	keys   *keys
}

func (r runner) sender(t *testing.T) *commands.Sender {
	return commands.NewSender(commands.SenderConfig{
		Pool: r.family.App, TenantID: tenantID, Source: "hub-api",
		Executor: commands.NewExecutor(commands.ExecutorConfig{
			Pool: r.family.App, TenantID: tenantID, Registry: r.family.Registry,
			Shards: shardtest.All(tenantID),
		}),
		Relay: noRelay{t},
		ResultKeys: map[commands.OwnerType]shardkeys.Source{
			commands.OwnerHubUser: r.keys, commands.OwnerOrgUser: r.keys,
		},
		// Recovery may take an operation at once.
		FirstRecoveryDelay: time.Nanosecond,
	})
}

// Run proves success, a deterministic refusal, a duplicate click, and the
// recovery of a stop between execute and settle, and that no transaction has
// rows of both numbers.
func Run(t *testing.T, family Family) {
	t.Helper()
	r := runner{family: family, keys: &keys{
		fixed: shardtest.Keys(sha256.Sum256([]byte("command family test"))),
	}}
	ctx := context.Background()
	// Other tests share the database and claim every due event.
	var started time.Time
	if err := family.Owner.QueryRow(ctx, `SELECT now()`).Scan(&started); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = family.Owner.Exec(context.Background(),
			`DELETE FROM vetchium.federation_outbox WHERE created_at >= $1`,
			started)
	})

	t.Run("success and a repeat", func(t *testing.T) {
		c := family.Success(t)
		sender := r.sender(t)
		first, err := sender.Send(ctx, c.Request)
		if err != nil || first.State != commands.StateSucceeded {
			t.Fatalf("outcome = %+v (%s), %v", first, first.Response.Body, err)
		}
		again, err := sender.Send(ctx, c.Request)
		if err != nil || again.State != commands.StateSucceeded ||
			again.OperationID != first.OperationID {
			t.Fatalf("repeat = %+v, %v", again, err)
		}
		r.check(t, c, first.OperationID, 1)
	})

	t.Run("two clicks at once", func(t *testing.T) {
		c := family.Success(t)
		sender := r.sender(t)
		var group sync.WaitGroup
		outcomes := make([]commands.Outcome, 2)
		failures := make([]error, 2)
		for i := range outcomes {
			group.Add(1)
			go func() {
				defer group.Done()
				outcomes[i], failures[i] = sender.Send(ctx, c.Request)
			}()
		}
		group.Wait()
		settled, err := sender.Send(ctx, c.Request)
		if err != nil || settled.State != commands.StateSucceeded {
			t.Fatalf("after both = %+v, %v", settled, err)
		}
		for i, outcome := range outcomes {
			if failures[i] != nil || outcome.OperationID != settled.OperationID ||
				(outcome.State != commands.StateSucceeded &&
					outcome.State != commands.StatePending) {
				t.Fatalf("click %d = %+v, %v", i, outcome, failures[i])
			}
		}
		r.check(t, c, settled.OperationID, 1)
	})

	t.Run("stop between execute and settle", func(t *testing.T) {
		c := family.Success(t)
		sender := r.sender(t)
		r.keys.stop(true)
		_, err := sender.Send(ctx, c.Request)
		r.keys.stop(false)
		if err == nil {
			t.Fatal("the stopped send answered")
		}
		var operation pgtype.UUID
		var state string
		query := `SELECT operation_id, state::text
            FROM vetchium.federation_operations
            WHERE aggregate_id = $1 AND idempotency_key = $2`
		if err := family.Owner.QueryRow(ctx, query, c.Request.AggregateID,
			string(c.Request.IdempotencyKey)).Scan(&operation, &state); err != nil {
			t.Fatal(err)
		}
		if state != "pending" {
			t.Fatalf("state after the stop = %s", state)
		}
		// Recovery takes every due operation; another test's can fail.
		_, recoverErr := sender.Recover(ctx)
		recovered, err := sender.Send(ctx, c.Request)
		if err != nil || recovered.State != commands.StateSucceeded ||
			recovered.OperationID != operation {
			t.Fatalf("recovered = %+v, %v (recover: %v)", recovered, err, recoverErr)
		}
		r.check(t, c, operation, 1)
	})

	t.Run("refusal", func(t *testing.T) {
		c := family.Refusal(t)
		sender := r.sender(t)
		first, err := sender.Send(ctx, c.Request)
		if err != nil || first.State != commands.StateFailed {
			t.Fatalf("outcome = %+v (%s), %v", first, first.Response.Body, err)
		}
		again, err := sender.Send(ctx, c.Request)
		if err != nil || again.State != commands.StateFailed ||
			string(again.Response.Body) != string(first.Response.Body) {
			t.Fatalf("repeat = %+v, %v", again, err)
		}
		r.check(t, c, first.OperationID, 0)
	})
}

// check reads which transaction wrote each row by its xmin, and fails when one
// of them has rows of another number.
func (r runner) check(
	t *testing.T, c Case, operation pgtype.UUID, executions int,
) {
	t.Helper()
	owner := r.family.Owner
	operationID := dbvalue.FormatUUID(operation)
	t.Cleanup(func() {
		for _, sql := range []string{
			`DELETE FROM vetchium.federation_command_ledger WHERE command_id IN (
                 SELECT command_id FROM vetchium.federation_operations
                 WHERE operation_id::text = $1)`,
			`DELETE FROM vetchium.audit_events WHERE entity_id = $1`,
			`DELETE FROM vetchium.federation_operations
             WHERE operation_id::text = $1`,
		} {
			_, _ = owner.Exec(context.Background(), sql, operationID)
		}
	})
	shardtest.RequireWritten(t, owner, Initiator,
		[]string{"federation_operations"},
		`SELECT xmin::text FROM vetchium.federation_operations
        WHERE operation_id = $1`, operation)
	ledger := `SELECT l.xmin::text FROM vetchium.federation_command_ledger AS l
        JOIN vetchium.federation_operations AS o USING (command_id)
        WHERE o.operation_id = $1`
	shardtest.RequireWritten(t, owner, Authority,
		[]string{"federation_command_ledger"}, ledger, operation)
	var count, foreign int
	if err := owner.QueryRow(context.Background(), `SELECT
            (SELECT count(*) FROM (`+ledger+`) AS executed),
            (SELECT count(*) FROM vetchium.audit_events
             WHERE entity_id = $2 AND country_shard_id <> $3)`,
		operation, operationID, Initiator).Scan(&count, &foreign); err != nil {
		t.Fatal(err)
	}
	if count != 1 || foreign != 0 {
		t.Fatalf("ledger rows = %d, operation audits of another number = %d",
			count, foreign)
	}
	if executions == 0 {
		return
	}
	var written int
	if err := owner.QueryRow(context.Background(),
		`SELECT count(*) FROM (`+c.HandlerRow+`) AS handled`,
		c.HandlerArgs...).Scan(&written); err != nil {
		t.Fatal(err)
	}
	if written != executions {
		t.Fatalf("handler rows = %d, want %d", written, executions)
	}
	shardtest.RequireWritten(t, owner, Authority, c.HandlerTables,
		c.HandlerRow, c.HandlerArgs...)
}
