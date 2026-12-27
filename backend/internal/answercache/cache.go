// Package answercache keeps answers of other tenants in the memory of one
// process for a short time. It holds mechanism only: the caller decides what
// may be cached, and an entry is shared by every request of the process.
package answercache

import (
	"container/list"
	"sync"
	"time"
)

// MaxTTL is the longest time for which an answer may be kept. A signed link in
// a cached answer must stay valid for longer than twice this time.
const MaxTTL = 7 * time.Minute

type entry struct {
	key     string
	value   []byte
	expires time.Time
}

func (e *entry) size() int { return len(e.key) + len(e.value) }

// Cache is safe for concurrent use. A nil Cache keeps nothing.
type Cache struct {
	ttl      time.Duration
	maxBytes int
	now      func() time.Time

	mu      sync.Mutex
	entries map[string]*list.Element
	// oldest holds the entries in the order in which they were put, which is
	// also the order in which they expire.
	oldest *list.List
	bytes  int
}

// New returns a cache that keeps an entry for ttl and holds at most maxBytes
// of keys and values. now is the clock; nil means time.Now.
func New(ttl time.Duration, maxBytes int, now func() time.Time) *Cache {
	if now == nil {
		now = time.Now
	}
	return &Cache{
		ttl: ttl, maxBytes: maxBytes, now: now,
		entries: map[string]*list.Element{}, oldest: list.New(),
	}
}

// Get returns the value of key. The caller must not change it.
func (c *Cache) Get(key string) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire()
	element, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	return element.Value.(*entry).value, true
}

// Put keeps value under key and removes the oldest entries while the cache is
// over its size. An entry larger than the whole cache is not kept.
func (c *Cache) Put(key string, value []byte) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expire()
	if element, ok := c.entries[key]; ok {
		c.remove(element)
	}
	added := &entry{key: key, value: value, expires: c.now().Add(c.ttl)}
	if added.size() > c.maxBytes {
		return
	}
	c.entries[key] = c.oldest.PushBack(added)
	c.bytes += added.size()
	for c.bytes > c.maxBytes {
		c.remove(c.oldest.Front())
	}
}

func (c *Cache) expire() {
	now := c.now()
	for element := c.oldest.Front(); element != nil; element = c.oldest.Front() {
		if now.Before(element.Value.(*entry).expires) {
			return
		}
		c.remove(element)
	}
}

func (c *Cache) remove(element *list.Element) {
	removed := c.oldest.Remove(element).(*entry)
	delete(c.entries, removed.key)
	c.bytes -= removed.size()
}
