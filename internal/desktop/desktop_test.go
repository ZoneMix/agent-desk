package desktop

import "testing"

// Heads of files that dropped out of the recent list are forgotten.
func TestForgetHeads(t *testing.T) {
	headMu.Lock()
	heads["/gone.jsonl"], heads["/kept.jsonl"] = head{}, head{}
	headMu.Unlock()
	forgetHeads([]file{{path: "/kept.jsonl"}})
	headMu.Lock()
	defer headMu.Unlock()
	if _, ok := heads["/gone.jsonl"]; ok || len(heads) != 1 {
		t.Errorf("heads: %v", heads)
	}
}
