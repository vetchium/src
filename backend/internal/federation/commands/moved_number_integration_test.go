package commands

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"backend/internal/dbvalue"
	"backend/internal/shardtest"
)

// An account's rows stay behind when its number moves. A command for such a
// number goes to the relay and is not applied to them (CS-MSG-001,
// CS-MSG-002), while a command for held numbers runs in process without the
// directory.
func TestSenderRunsInProcessOnlyForHeldNumbers(t *testing.T) {
	owner, app := integrationPools(t)
	const initiatorNumber, authorityNumber = 2, 3
	ctx := context.Background()

	for name, test := range map[string]struct {
		// authority is the number of the renamed account.
		authority int32
		holders   shardtest.Holders
		relayed   bool
	}{
		"both in one number, which moved": {
			authority: initiatorNumber,
			holders:   shardtest.Holders{initiatorNumber: "deu"},
			relayed:   true,
		},
		"the authority's number moved": {
			authority: authorityNumber,
			holders: shardtest.Holders{
				initiatorNumber: "sgp", authorityNumber: "deu",
			},
			relayed: true,
		},
		"the sender's number moved": {
			authority: authorityNumber,
			holders: shardtest.Holders{
				initiatorNumber: "deu", authorityNumber: "sgp",
			},
			relayed: true,
		},
		"both in one held number": {
			authority: initiatorNumber,
			holders:   shardtest.Holders{initiatorNumber: "sgp"},
		},
		"two held numbers": {
			authority: authorityNumber,
			holders: shardtest.Holders{
				initiatorNumber: "sgp", authorityNumber: "sgp",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			initiator := seedHubUserIn(t, owner, initiatorNumber)
			authority := seedHubUserIn(t, owner, test.authority)
			var calls atomic.Int32
			registry := NewRegistry()
			registry.Register(testKind, renameHandler(&calls),
				func(Command) (Principal, bool) { return initiator, true })
			// The directory is down: the copy cannot be loaded.
			table := &shardtest.Stale{
				Old: test.holders, Err: errors.New("directory down"),
			}
			relay := &scriptedRelay{}
			sender := newTestSender(app, NewExecutor(ExecutorConfig{
				Pool: app, TenantID: "sgp", Registry: registry, Shards: table,
			}), relay)
			request := renameRequest(authority, "After",
				"moved-number-"+dbvalue.FormatUUID(authority.DID))
			request.Owner = Owner{
				Type: OwnerHubUser, ID: dbvalue.FormatUUID(initiator.DID),
				CountryShardID: initiatorNumber,
			}
			// The second call replays the pending operation of a relayed
			// command, and the stored outcome of another.
			wantState, wantRelayed, wantRuns, wantName :=
				StateSucceeded, 0, int32(1), "After"
			if test.relayed {
				wantState, wantRelayed, wantRuns, wantName =
					StatePending, 2, 0, "Before"
			}
			for range 2 {
				outcome, err := sender.Send(ctx, request)
				if err != nil || outcome.State != wantState {
					t.Fatalf("outcome = %+v, err = %v", outcome, err)
				}
			}
			if len(relay.sent()) != wantRelayed || calls.Load() != wantRuns ||
				displayName(t, owner, authority) != wantName ||
				table.Loads.Load() != 0 {
				t.Fatalf("relayed = %d, runs = %d, name = %q, loads = %d",
					len(relay.sent()), calls.Load(),
					displayName(t, owner, authority), table.Loads.Load())
			}
		})
	}
}

// The executor checks the numbers of a command of its own tenant too: the
// relay runs such a command here.
func TestExecutorChecksTheNumbersOfALocalCommand(t *testing.T) {
	owner, app := integrationPools(t)
	const number = 3
	principal := seedHubUserIn(t, owner, number)
	var calls atomic.Int32
	registry := NewRegistry()
	registry.Register(testKind, renameHandler(&calls), authorityInitiator)
	ctx := context.Background()
	here := shardtest.Holders{number: "sgp"}
	away := shardtest.Holders{number: "deu"}
	execute := func(
		table *shardtest.Stale, initiatorNumber, authorityNumber int32,
	) (Command, Response, error) {
		t.Helper()
		commandID, err := dbvalue.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		command := Command{
			CommandID: commandID, CorrelationID: commandID,
			SourceTenantID: "sgp", Kind: testKind, Authority: principal,
			InitiatorCountryShardID: initiatorNumber,
			AuthorityCountryShardID: authorityNumber,
			AggregateID:             dbvalue.FormatUUID(principal.DID),
			Payload:                 json.RawMessage(`{"display_name":"Local"}`),
		}
		response, err := NewExecutor(ExecutorConfig{
			Pool: app, TenantID: "sgp", Registry: registry, Shards: table,
		}).Execute(ctx, command)
		return command, response, err
	}
	ledgerRows := func(command Command) int {
		return countRows(t, owner, `SELECT count(*)
            FROM vetchium.federation_command_ledger WHERE command_id = $1`,
			command.CommandID)
	}

	t.Run("the authority's number moved", func(t *testing.T) {
		held := shardtest.Holders{number: "deu", 101: "sgp"}
		command, _, err := execute(
			&shardtest.Stale{Old: held, Fresh: held}, 101, number)
		if !errors.Is(err, ErrMisdirected) || ledgerRows(command) != 0 {
			t.Fatalf("err = %v, rows = %d", err, ledgerRows(command))
		}
	})
	t.Run("the sender's number moved", func(t *testing.T) {
		held := shardtest.Holders{number: "sgp", 101: "deu"}
		table := &shardtest.Stale{Old: held, Fresh: held}
		command, response, err := execute(table, 101, number)
		if err != nil || response.Status != 403 || ledgerRows(command) != 0 ||
			table.Loads.Load() != 1 {
			t.Fatalf("response = %+v, err = %v, loads = %d",
				response, err, table.Loads.Load())
		}
	})
	t.Run("nothing is refused while the table cannot be loaded", func(t *testing.T) {
		command, _, err := execute(&shardtest.Stale{
			Old: shardtest.Holders{number: "sgp"},
			Err: errors.New("directory down"),
		}, 101, number)
		if err == nil || ledgerRows(command) != 0 {
			t.Fatalf("err = %v, rows = %d", err, ledgerRows(command))
		}
	})
	if calls.Load() != 0 || displayName(t, owner, principal) != "Before" {
		t.Fatalf("a refused command was applied: %d runs", calls.Load())
	}
	t.Run("a number that moved here since the copy was read", func(t *testing.T) {
		table := &shardtest.Stale{Old: away, Fresh: here}
		command, response, err := execute(table, number, number)
		if err != nil || response.Status != 201 || ledgerRows(command) != 1 ||
			table.Loads.Load() != 1 {
			t.Fatalf("response = %+v, err = %v, loads = %d",
				response, err, table.Loads.Load())
		}
	})
}
