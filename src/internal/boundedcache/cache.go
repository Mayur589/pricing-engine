// Package boundedcache provides a bounded, concurrent cache for immutable values.
package boundedcache

import "sync"

// Cache evicts entries in insertion order. Callers must treat cached values as read-only.
type Cache[K comparable, V any] struct {
	mu     sync.RWMutex
	values map[K]V
	keys   []K
	limit  int
	next   int
}

func New[K comparable, V any](limit int) *Cache[K, V] {
	return &Cache[K, V]{limit: limit, values: make(map[K]V)}
}

func (c *Cache[K, V]) Get(key K) (V, bool) {
	c.mu.RLock()
	value, found := c.values[key]
	c.mu.RUnlock()
	return value, found
}

// Store keeps a value already published for the key by a concurrent caller.
func (c *Cache[K, V]) Store(key K, value V) V {
	c.mu.Lock()
	defer c.mu.Unlock()
	if existing, found := c.values[key]; found {
		return existing
	}
	if c.limit <= 0 {
		return value
	}
	if len(c.keys) < c.limit {
		c.keys = append(c.keys, key)
	} else {
		delete(c.values, c.keys[c.next])
		c.keys[c.next] = key
		c.next = (c.next + 1) % c.limit
	}
	c.values[key] = value
	return value
}
