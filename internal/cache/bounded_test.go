package cache

import (
	"fmt"
	"testing"
)

func TestBoundedForgetsLeastRecentlyUsed(t *testing.T) {
	b := New[int](3)
	for i, k := range []string{"a", "b", "c"} {
		b.Put(k, i)
	}
	if _, ok := b.Get("a"); !ok { // a is now the most recent
		t.Fatal("a is missing")
	}
	b.Put("d", 3)
	if _, ok := b.Get("b"); ok {
		t.Error("b, the least recently used, was kept")
	}
	for _, k := range []string{"a", "c", "d"} {
		if _, ok := b.Get(k); !ok {
			t.Errorf("%s was forgotten", k)
		}
	}
	if b.Len() != 3 {
		t.Errorf("Len = %d, want 3", b.Len())
	}
}

func TestBoundedStaysBounded(t *testing.T) {
	b := New[string](10)
	for i := range 1000 {
		b.Put(fmt.Sprint(i), "x")
	}
	if b.Len() != 10 {
		t.Fatalf("Len = %d after 1000 puts, want 10", b.Len())
	}
	b.Keep(func(k, _ string) bool { return k == "999" })
	if _, ok := b.Get("999"); !ok || b.Len() != 1 {
		t.Errorf("Keep left %d entries", b.Len())
	}
	b.Delete("999")
	if b.Len() != 0 {
		t.Error("Delete kept the entry")
	}
}
