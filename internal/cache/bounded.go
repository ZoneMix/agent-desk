// Package cache holds Bounded, a map that keeps at most a fixed number of
// entries, so caches keyed by file path or pane don't grow for as long as
// the engine runs.
package cache

// Bounded maps keys to values and forgets the least recently used entry
// once it holds more than its limit. It is not safe for concurrent use; its
// owner already holds a lock around it.
type Bounded[V any] struct {
	limit int
	tick  uint64
	items map[string]*item[V]
}

type item[V any] struct {
	v    V
	used uint64
}

// New makes a Bounded that keeps up to limit entries (at least one).
func New[V any](limit int) *Bounded[V] {
	return &Bounded[V]{limit: max(limit, 1), items: map[string]*item[V]{}}
}

// Get returns the value for key and marks it used.
func (b *Bounded[V]) Get(key string) (V, bool) {
	it, ok := b.items[key]
	if !ok {
		var zero V
		return zero, false
	}
	b.tick++
	it.used = b.tick
	return it.v, true
}

// Put stores v under key, forgetting the least recently used entry when
// that goes over the limit.
func (b *Bounded[V]) Put(key string, v V) {
	b.tick++
	b.items[key] = &item[V]{v: v, used: b.tick}
	if len(b.items) <= b.limit {
		return
	}
	oldest, at := "", b.tick
	for k, it := range b.items {
		if it.used < at {
			oldest, at = k, it.used
		}
	}
	delete(b.items, oldest)
}

// Delete forgets key.
func (b *Bounded[V]) Delete(key string) { delete(b.items, key) }

// Len is how many entries it holds.
func (b *Bounded[V]) Len() int { return len(b.items) }

// Keep forgets every entry keep rejects.
func (b *Bounded[V]) Keep(keep func(key string, v V) bool) {
	for k, it := range b.items {
		if !keep(k, it.v) {
			delete(b.items, k)
		}
	}
}
