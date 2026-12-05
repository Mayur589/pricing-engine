package boundedcache

import "testing"

func TestCacheKeepsItsEntryLimit(t *testing.T) {
	cache := New[string, int](2)
	cache.Store("first", 1)
	cache.Store("second", 2)
	if kept := cache.Store("second", 9); kept != 2 {
		t.Fatalf("duplicate store returned %d, want the published value 2", kept)
	}
	cache.Store("third", 3)
	cache.Store("fourth", 4)
	for _, key := range []string{"first", "second"} {
		if _, found := cache.Get(key); found {
			t.Errorf("evicted key %q remained in the cache", key)
		}
	}
	for key, expected := range map[string]int{"third": 3, "fourth": 4} {
		if value, found := cache.Get(key); !found || value != expected {
			t.Errorf("Get(%q) = %d, %t, want %d and present", key, value, found, expected)
		}
	}
}
