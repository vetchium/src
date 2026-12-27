// Package msgcheck holds the checks that the receiver of a command or an event
// makes on the country_shard numbers in it (country-shards.md CS-MSG-002 and
// CS-MSG-003). A number in a message is a claim: only the mTLS certificate says
// which tenant is calling.
package msgcheck

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"
	coordinatorproblem "github.com/vetchium/src/typespec/problem/global-coordinator"

	"backend/internal/dbvalue"
	"backend/internal/directoryclient"
)

// Table is the tenant's copy of the country_shards table;
// countryshards.Table satisfies it.
type Table interface {
	Tenant(directoryspec.CountryShardID) (directoryspec.TenantID, bool)
	Refresh(context.Context) error
}

// Directory answers for an account from the stored entry of a looked-up
// account, else from the global directory; directoryclient.Client satisfies it.
type Directory interface {
	ResolvePrincipal(
		context.Context, directoryspec.ResolvePrincipalRequest,
	) (directoryclient.PrincipalRoute, *problem.Details, error)
}

// Checker checks one command, or one batch of events. It loads the table at
// most once, so every refusal comes from a table that is new for the message.
// Its methods may run concurrently.
type Checker struct {
	table     Table
	directory Directory

	mu      sync.Mutex
	loaded  bool
	loadErr error
}

func New(table Table, directory Directory) *Checker {
	return &Checker{table: table, directory: directory}
}

// Holds reports whether tenant holds number. It answers false only after it
// loaded the table; an error means that it cannot tell, and the receiver then
// records nothing.
func (c *Checker) Holds(
	ctx context.Context, number int32, tenant string,
) (bool, error) {
	if c.table == nil {
		return false, errors.New("no country_shards table to check a message")
	}
	if c.holds(number, tenant) {
		return true, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.loaded {
		c.loaded, c.loadErr = true, c.table.Refresh(ctx)
	}
	if c.loadErr != nil {
		return false, fmt.Errorf("load country_shards to check a message: %w",
			c.loadErr)
	}
	return c.holds(number, tenant), nil
}

func (c *Checker) holds(number int32, tenant string) bool {
	holder, known := c.table.Tenant(directoryspec.CountryShardID(number))
	return known && string(holder) == tenant
}

// HasNumber reports whether the account has number. A number never changes, so
// a stored entry proves a mismatch as well as the directory does. An account
// that the directory does not know has no number; an error means that the
// directory did not answer.
func (c *Checker) HasNumber(
	ctx context.Context, principalType directoryspec.PrincipalType,
	did pgtype.UUID, number int32,
) (bool, error) {
	if c.directory == nil {
		return false, errors.New("no directory to check the sending account")
	}
	resolved, details, err := c.directory.ResolvePrincipal(ctx,
		directoryspec.ResolvePrincipalRequest{
			PrincipalType: principalType,
			PrincipalDID:  directoryspec.PrincipalDID(dbvalue.FormatUUID(did)),
		})
	switch {
	case err != nil:
		return false, fmt.Errorf("resolve the sending account: %w", err)
	case details != nil &&
		details.Type == coordinatorproblem.DirectoryEntryNotFoundError.Type:
		return false, nil
	case details != nil:
		return false, fmt.Errorf("resolve the sending account: %s", details.Type)
	default:
		return int32(resolved.CountryShardID) == number, nil
	}
}
