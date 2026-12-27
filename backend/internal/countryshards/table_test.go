package countryshards_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	directoryspec "github.com/vetchium/src/typespec/directory"
	"github.com/vetchium/src/typespec/problem"

	"backend/internal/countryshards"
)

type source struct {
	shards []directoryspec.CountryShard
	err    error
	calls  atomic.Int32
	gate   chan struct{}
}

func (s *source) ListCountryShards(
	context.Context, directoryspec.ListCountryShardsRequest,
) (directoryspec.ListCountryShardsResponse, *problem.Details, error) {
	s.calls.Add(1)
	if s.gate != nil {
		<-s.gate
	}
	return directoryspec.ListCountryShardsResponse{CountryShards: s.shards},
		nil, s.err
}

func shard(id countryshards.ID, tenant string, version int64) directoryspec.CountryShard {
	return directoryspec.CountryShard{
		CountryShardID: id, DataCountry: "IN",
		TenantID: directoryspec.TenantID(tenant), Version: version,
	}
}

func expectTenant(t *testing.T, table *countryshards.Table, id countryshards.ID, want string) {
	t.Helper()
	got, known := table.Tenant(id)
	if !known || string(got) != want {
		t.Fatalf("Tenant(%d) = %q, %t; want %q", id, got, known, want)
	}
}

func TestObserveRefreshesForUnknownNumbersAndNewerVersions(t *testing.T) {
	directory := &source{shards: []directoryspec.CountryShard{shard(101, "sgp", 1)}}
	table := countryshards.NewTable(directory, nil, "sgp")
	if _, err := table.Observe(t.Context(), 101, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := table.Observe(t.Context(), 101, 1); err != nil {
		t.Fatal(err)
	}
	if calls := directory.calls.Load(); calls != 1 {
		t.Fatalf("calls for a known number = %d", calls)
	}
	directory.shards = []directoryspec.CountryShard{
		shard(101, "usa1", 2), shard(102, "deu", 1),
	}
	if _, err := table.Observe(t.Context(), 101, 2); err != nil {
		t.Fatal(err)
	}
	expectTenant(t, table, 101, "usa1")
	expectTenant(t, table, 102, "deu")
	if _, err := table.Observe(t.Context(), 103, 1); err == nil {
		t.Fatal("a number the directory does not list was accepted")
	}
}

func TestStaleVersionDoesNotReplaceANewerOne(t *testing.T) {
	directory := &source{shards: []directoryspec.CountryShard{shard(101, "usa1", 2)}}
	table := countryshards.NewTable(directory, nil, "sgp")
	if err := table.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	directory.shards = []directoryspec.CountryShard{shard(101, "sgp", 1)}
	if err := table.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	expectTenant(t, table, 101, "usa1")
}

func TestRefreshFailureKeepsTheTable(t *testing.T) {
	directory := &source{shards: []directoryspec.CountryShard{shard(101, "sgp", 1)}}
	table := countryshards.NewTable(directory, nil, "sgp")
	if table.Loaded() {
		t.Fatal("an empty table is loaded")
	}
	if err := table.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	directory.shards, directory.err = nil, errors.New("directory down")
	if err := table.Refresh(t.Context()); err == nil {
		t.Fatal("refresh of a down directory succeeded")
	}
	expectTenant(t, table, 101, "sgp")
	if id, found := table.ForCountry("IN"); !found || id != 101 {
		t.Fatalf("ForCountry = %d, %t", id, found)
	}
	if held := table.Held(); len(held) != 1 {
		t.Fatalf("Held = %v", held)
	}
}

func TestConcurrentRefreshesAreOneRequest(t *testing.T) {
	directory := &source{
		shards: []directoryspec.CountryShard{shard(101, "sgp", 1)},
		gate:   make(chan struct{}),
	}
	table := countryshards.NewTable(directory, nil, "sgp")
	var started, finished sync.WaitGroup
	for range 8 {
		started.Add(1)
		finished.Go(func() {
			started.Done()
			if _, err := table.Observe(context.Background(), 101, 1); err != nil {
				t.Error(err)
			}
		})
	}
	started.Wait()
	close(directory.gate)
	finished.Wait()
	// A caller scheduled after the shared request finished makes none, since
	// the number is then known.
	if calls := directory.calls.Load(); calls > 2 {
		t.Fatalf("calls = %d", calls)
	}
}

type recordingStore struct{ saved []directoryspec.CountryShard }

func (s *recordingStore) Load(context.Context) ([]directoryspec.CountryShard, error) {
	return nil, nil
}

func (s *recordingStore) Save(_ context.Context, shards []directoryspec.CountryShard) error {
	s.saved = shards
	return nil
}

// Every process locks the stored rows in the order saved.
func TestSaveIsInIDOrder(t *testing.T) {
	var shards []directoryspec.CountryShard
	for id := countryshards.ID(20); id > 0; id-- {
		shards = append(shards, shard(id, "usa1", 1))
	}
	store := &recordingStore{}
	table := countryshards.NewTable(&source{shards: shards}, store, "sgp")
	if err := table.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	for i, saved := range store.saved {
		if saved.CountryShardID != countryshards.ID(i+1) {
			t.Fatalf("saved[%d] = %d", i, saved.CountryShardID)
		}
	}
	if len(store.saved) != len(shards) {
		t.Fatalf("saved %d rows", len(store.saved))
	}
}
