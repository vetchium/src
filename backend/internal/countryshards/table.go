// Package countryshards holds a tenant's copy of the directory's
// country_shards table and of the numbers of accounts it looked up
// (country-shards.md CS-CPY).
package countryshards

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/vetchium/src/typespec/common"
	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"
	"golang.org/x/sync/singleflight"
)

// ID is the number of a country_shard.
type ID = directoryspec.CountryShardID

// Source is the directory.
type Source interface {
	ListCountryShards(
		context.Context, directoryspec.ListCountryShardsRequest,
	) (directoryspec.ListCountryShardsResponse, *problem.Details, error)
}

// Store keeps the copy across restarts.
type Store interface {
	Load(context.Context) ([]directoryspec.CountryShard, error)
	Save(context.Context, []directoryspec.CountryShard) error
}

// Table is the in-memory copy. It is safe for concurrent use. A row is never
// removed and its version never goes back.
type Table struct {
	source   Source
	store    Store
	tenantID directoryspec.TenantID

	mu     sync.RWMutex
	rows   map[ID]directoryspec.CountryShard
	flight singleflight.Group

	afterUpdate []func(context.Context)
}

// AfterUpdate runs work after each load and refresh of the table. Call it
// before the table is used.
func (t *Table) AfterUpdate(work func(context.Context)) {
	t.afterUpdate = append(t.afterUpdate, work)
}

func (t *Table) updated(ctx context.Context) {
	for _, work := range t.afterUpdate {
		work(ctx)
	}
}

// NewTable makes an empty table. Without a store the copy lasts as long as the
// process.
func NewTable(
	source Source, store Store, tenantID directoryspec.TenantID,
) *Table {
	return &Table{
		source: source, store: store, tenantID: tenantID,
		rows: map[ID]directoryspec.CountryShard{},
	}
}

// Info returns the row of a number.
func (t *Table) Info(id ID) (directoryspec.CountryShard, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	shard, known := t.rows[id]
	return shard, known
}

// Tenant returns the tenant that holds a number.
func (t *Table) Tenant(id ID) (directoryspec.TenantID, bool) {
	shard, known := t.Info(id)
	return shard.TenantID, known
}

// Held returns the country_shards of this tenant, by number.
func (t *Table) Held() []directoryspec.CountryShard {
	return t.matching(func(shard directoryspec.CountryShard) bool {
		return shard.TenantID == t.tenantID
	})
}

// ForCountry returns this tenant's country_shard of a data country.
func (t *Table) ForCountry(country common.CountryCode) (ID, bool) {
	return t.Find(country, t.tenantID)
}

// Find returns the number of a data country's accounts in a tenant.
func (t *Table) Find(
	country common.CountryCode, tenantID directoryspec.TenantID,
) (ID, bool) {
	found := t.matching(func(shard directoryspec.CountryShard) bool {
		return shard.DataCountry == country && shard.TenantID == tenantID
	})
	if len(found) == 0 {
		return 0, false
	}
	return found[0].CountryShardID, true
}

func (t *Table) matching(
	match func(directoryspec.CountryShard) bool,
) []directoryspec.CountryShard {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var found []directoryspec.CountryShard
	for _, shard := range t.rows {
		if match(shard) {
			found = append(found, shard)
		}
	}
	slices.SortFunc(found, func(a, b directoryspec.CountryShard) int {
		return cmp.Compare(a.CountryShardID, b.CountryShardID)
	})
	return found
}

// Loaded reports whether the table has any row.
func (t *Table) Loaded() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.rows) > 0
}

// Observe makes sure the copy is at least as new as an answer that named a
// number and version, refreshing from the directory if it is not, and returns
// the row.
func (t *Table) Observe(
	ctx context.Context, id ID, version int64,
) (directoryspec.CountryShard, error) {
	shard, known := t.Info(id)
	if known && shard.Version >= version {
		return shard, nil
	}
	refreshErr := t.Refresh(ctx)
	shard, known = t.Info(id)
	if known && shard.Version >= version {
		return shard, nil
	}
	if refreshErr != nil {
		return directoryspec.CountryShard{}, refreshErr
	}
	return directoryspec.CountryShard{}, fmt.Errorf(
		"country_shard %d version %d is not in the directory's table",
		id, version,
	)
}

// Refresh reads the table from the directory and stores it. Concurrent calls
// make one request. A failure keeps the copy as it was.
func (t *Table) Refresh(ctx context.Context) error {
	done := t.flight.DoChan("refresh", func() (any, error) {
		// Every waiter shares the result, so one caller that gives up must
		// not cancel it. The directory client bounds the request.
		return nil, t.refresh(context.WithoutCancel(ctx))
	})
	select {
	case result := <-done:
		return result.Err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (t *Table) refresh(ctx context.Context) error {
	response, details, err := t.source.ListCountryShards(
		ctx, directoryspec.ListCountryShardsRequest{},
	)
	if err != nil {
		return fmt.Errorf("load country_shards: %w", err)
	}
	if details != nil {
		return fmt.Errorf("load country_shards: %s", details.Type)
	}
	t.merge(response.CountryShards)
	if t.store != nil {
		if err := t.store.Save(ctx, t.all()); err != nil {
			return fmt.Errorf("store country_shards: %w", err)
		}
	}
	t.updated(ctx)
	return nil
}

// Load adds the stored copy to the table.
func (t *Table) Load(ctx context.Context) error {
	if t.store == nil {
		return nil
	}
	shards, err := t.store.Load(ctx)
	if err != nil {
		return fmt.Errorf("load stored country_shards: %w", err)
	}
	t.merge(shards)
	t.updated(ctx)
	return nil
}

func (t *Table) merge(shards []directoryspec.CountryShard) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, shard := range shards {
		current, known := t.rows[shard.CountryShardID]
		if !known || current.Version < shard.Version {
			t.rows[shard.CountryShardID] = shard
		}
	}
}

// all returns the rows in ID order: every process locks the stored rows in the
// order given, so two concurrent saves cannot deadlock.
func (t *Table) all() []directoryspec.CountryShard {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return slices.SortedFunc(maps.Values(t.rows),
		func(a, b directoryspec.CountryShard) int {
			return cmp.Compare(a.CountryShardID, b.CountryShardID)
		})
}

const emptyRetry = 2 * time.Second

// Start loads the stored copy, refreshes it, and then calls onTimer (Load or
// Refresh) every interval. While the table is empty it retries sooner.
func (t *Table) Start(
	ctx context.Context, log *slog.Logger, interval time.Duration,
	onTimer func(context.Context) error,
) {
	report := func(err error) {
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Warn("country_shards copy not updated", "error", err)
		}
	}
	report(t.Load(ctx))
	report(t.Refresh(ctx))
	go func() {
		for {
			wait := interval
			if !t.Loaded() {
				wait = min(emptyRetry, interval)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			if t.Loaded() {
				report(onTimer(ctx))
				continue
			}
			report(t.Load(ctx))
			report(t.Refresh(ctx))
		}
	}()
}

// HealthGate fails GET /healthz while the process has no copy at all.
func (t *Table) HealthGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && !t.Loaded() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		next.ServeHTTP(w, r)
	})
}
