package commands

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"backend/internal/dbvalue"
	"backend/internal/shardtest"

	directoryspec "github.com/vetchium/src/typespec/directory"
)

// staleTable answers from old until it is loaded, then from fresh, or keeps
// old when the load fails.
type staleTable struct {
	old, fresh shardtest.Holders
	err        error
	loads      atomic.Int32
}

func (s *staleTable) Tenant(
	number directoryspec.CountryShardID,
) (directoryspec.TenantID, bool) {
	if s.loads.Load() > 0 && s.err == nil {
		return s.fresh.Tenant(number)
	}
	return s.old.Tenant(number)
}

func (s *staleTable) Refresh(context.Context) error {
	s.loads.Add(1)
	return s.err
}

// The receiver of a command checks both numbers against a table that it loaded
// for the command before it refuses one (CS-MSG-002, CS-MSG-003).
func TestExecutorChecksTheNumbersOfARemoteCommand(t *testing.T) {
	owner, app := integrationPools(t)
	principal := seedHubUser(t, owner)
	var calls atomic.Int32
	registry := NewRegistry()
	registry.Register(testKind, renameHandler(&calls), authorityInitiator)
	ctx := context.Background()
	const authority, sender = 1, 101
	current := shardtest.Holders{authority: "usa1", sender: "sgp"}
	moved := shardtest.Holders{authority: "usa1", sender: "deu"}
	newCommand := func(source string) Command {
		commandID, err := dbvalue.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		return Command{
			CommandID: commandID, CorrelationID: commandID,
			SourceTenantID: source, Kind: testKind, Authority: principal,
			InitiatorCountryShardID: sender,
			AuthorityCountryShardID: authority,
			AggregateID:             dbvalue.FormatUUID(principal.DID),
			Payload:                 json.RawMessage(`{"display_name":"Checked"}`),
		}
	}
	execute := func(
		table *staleTable, command Command,
	) (Response, error) {
		return NewExecutor(ExecutorConfig{
			Pool: app, TenantID: "usa1", Registry: registry, Shards: table,
			Directory: fixedDirectory{number: sender},
		}).Execute(ctx, command)
	}
	ledgerRows := func(command Command) int {
		return countRows(t, owner, `SELECT count(*)
            FROM vetchium.federation_command_ledger WHERE command_id = $1`,
			command.CommandID)
	}

	t.Run("an old copy that lacks the sender is loaded first", func(t *testing.T) {
		table := &staleTable{old: moved, fresh: current}
		response, err := execute(table, newCommand("sgp"))
		if err != nil || response.Status != 201 || table.loads.Load() != 1 {
			t.Fatalf("response = %+v, err = %v, loads = %d",
				response, err, table.loads.Load())
		}
	})
	t.Run("an old copy that lacks the destination is loaded first", func(t *testing.T) {
		table := &staleTable{
			old:   shardtest.Holders{sender: "sgp"},
			fresh: current,
		}
		response, err := execute(table, newCommand("sgp"))
		if err != nil || response.Status != 201 || table.loads.Load() != 1 {
			t.Fatalf("response = %+v, err = %v, loads = %d",
				response, err, table.loads.Load())
		}
	})
	t.Run("a destination that is not held is misdirected", func(t *testing.T) {
		away := shardtest.Holders{authority: "deu", sender: "sgp"}
		table := &staleTable{old: away, fresh: away}
		command := newCommand("sgp")
		if _, err := execute(table, command); !errors.Is(err, ErrMisdirected) {
			t.Fatalf("err = %v", err)
		}
		if table.loads.Load() != 1 || ledgerRows(command) != 0 {
			t.Fatalf("loads = %d, rows = %d",
				table.loads.Load(), ledgerRows(command))
		}
	})
	t.Run("the account does not have the destination number", func(t *testing.T) {
		held := shardtest.Holders{authority: "usa1", 3: "usa1", sender: "sgp"}
		command := newCommand("sgp")
		command.AuthorityCountryShardID = 3
		table := &staleTable{old: held, fresh: held}
		if _, err := execute(table, command); !errors.Is(err, ErrMisdirected) {
			t.Fatalf("err = %v", err)
		}
		if ledgerRows(command) != 0 {
			t.Fatal("a misdirected command was recorded")
		}
	})
	t.Run("a number of another tenant is refused", func(t *testing.T) {
		before := calls.Load()
		table := &staleTable{old: current, fresh: current}
		command := newCommand("deu")
		response, err := execute(table, command)
		if err != nil || response.Status != 403 || calls.Load() != before {
			t.Fatalf("response = %+v, err = %v", response, err)
		}
		if table.loads.Load() != 1 || ledgerRows(command) != 1 {
			t.Fatalf("loads = %d, rows = %d",
				table.loads.Load(), ledgerRows(command))
		}
	})
	t.Run("nothing is refused while the table cannot be loaded", func(t *testing.T) {
		table := &staleTable{old: moved, err: errors.New("directory down")}
		command := newCommand("sgp")
		if _, err := execute(table, command); err == nil {
			t.Fatal("expected an error")
		}
		if ledgerRows(command) != 0 {
			t.Fatal("a refusal was stored from an old copy")
		}
	})
	t.Run("the new holder of the number repeats a command", func(t *testing.T) {
		command := newCommand("sgp")
		first, err := execute(&staleTable{old: current, fresh: current}, command)
		if err != nil || first.Status != 201 {
			t.Fatalf("first = %+v, err = %v", first, err)
		}
		before := calls.Load()
		repeated := command
		repeated.SourceTenantID = "deu"
		again, err := execute(&staleTable{old: current, fresh: moved}, repeated)
		if err != nil || again.Status != 201 ||
			string(again.Body) != string(first.Body) || calls.Load() != before {
			t.Fatalf("repeat = %+v, err = %v", again, err)
		}
		// The old holder no longer gets the stored result.
		refused, err := execute(&staleTable{old: moved, fresh: moved}, command)
		if err != nil || refused.Status != 403 || calls.Load() != before {
			t.Fatalf("old holder = %+v, err = %v", refused, err)
		}
	})
}
