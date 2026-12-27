package answercache

import (
	"fmt"
	"sync"
	"testing"
	"time"
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func held(c *Cache, key string) bool {
	_, ok := c.Get(key)
	return ok
}

func TestAnEntryExpiresAfterItsTime(t *testing.T) {
	clock := &clock{now: time.Unix(1_000_000, 0)}
	cache := New(5*time.Minute, 100, clock.Now)
	cache.Put("a", []byte("first"))
	clock.now = clock.now.Add(5*time.Minute - time.Nanosecond)
	if value, ok := cache.Get("a"); !ok || string(value) != "first" {
		t.Fatalf("before its time: %q, %t", value, ok)
	}
	// Reading does not extend an entry.
	clock.now = clock.now.Add(time.Nanosecond)
	if held(cache, "a") || cache.bytes != 0 {
		t.Fatalf("expired entry is held, %d bytes", cache.bytes)
	}
}

func TestTheOldestEntriesGoFirstWhenTheCacheIsFull(t *testing.T) {
	cache := New(time.Minute, 12, nil)
	for _, key := range []string{"a", "b", "c"} {
		cache.Put(key, []byte("xyz")) // 4 bytes each
	}
	held(cache, "a") // Use does not make an entry younger.
	cache.Put("d", []byte("xyz"))
	if held(cache, "a") || !held(cache, "b") || !held(cache, "d") || cache.bytes != 12 {
		t.Fatalf("after one more entry: %d bytes", cache.bytes)
	}
	// Replacing an entry counts it once and makes it the youngest.
	cache.Put("b", []byte("new"))
	cache.Put("e", []byte("xyz"))
	if held(cache, "c") || !held(cache, "b") || cache.bytes != 12 {
		t.Fatalf("after a replacement: %d bytes", cache.bytes)
	}
	cache.Put("large", make([]byte, 100))
	if held(cache, "large") || !held(cache, "b") {
		t.Fatal("an entry larger than the cache was kept or emptied it")
	}
}

func TestANilCacheKeepsNothing(t *testing.T) {
	var cache *Cache
	cache.Put("a", []byte("x"))
	if held(cache, "a") {
		t.Fatal("a nil cache held an entry")
	}
}

func TestConcurrentUseStaysWithinTheSize(t *testing.T) {
	cache := New(time.Millisecond, 200, nil)
	var group sync.WaitGroup
	for worker := range 8 {
		group.Go(func() {
			for i := range 500 {
				key := fmt.Sprintf("%d-%d", worker%3, i%40)
				cache.Put(key, []byte("value"))
				cache.Get(key)
			}
		})
	}
	group.Wait()
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.bytes > 200 || len(cache.entries) != cache.oldest.Len() {
		t.Fatalf("%d bytes, %d entries, %d listed",
			cache.bytes, len(cache.entries), cache.oldest.Len())
	}
}
