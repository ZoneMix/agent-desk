package acp

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An agent that ends by itself, even cleanly, leaves a chat the next message
// starts again. Only the person's own Stop is final.
func TestAgentThatEndsByItselfKeepsItsChat(t *testing.T) {
	const replies = `read a; echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}'
read b; echo '{"jsonrpc":"2.0","id":2,"result":{"sessionId":"sess-ends"}}'
`
	for _, c := range []struct{ name, ends, prompt, wantState string }{
		{"while idle", `until [ -f "$1" ]; do sleep 0.02; done; exit 0`, "", "idle"},
		{"in the middle of a turn", `read c; exit 0`, "build it", "error"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newTestManager(t, false, nil, nil)
			working := m.providers["fake"]
			leave := filepath.Join(t.TempDir(), "leave")
			m.providers["fake"] = Provider{Name: "fake", Argv: func(bool) []string {
				return []string{"/bin/sh", "-c", replies + c.ends, "sh", leave}
			}}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			snap, err := m.Create(ctx, "fake", t.TempDir(), false, "")
			if err != nil {
				t.Fatal(err)
			}
			sess, _ := m.Get(snap.Key)
			if c.prompt == "" {
				err = os.WriteFile(leave, nil, 0o600)
			} else {
				err = sess.Send(c.prompt)
			}
			if err != nil {
				t.Fatal(err)
			}
			<-sess.client.exited
			sess.wg.Wait()
			if got := sess.State(); got.State != c.wantState {
				t.Errorf("state = %q (%s), want %s", got.State, got.Error, c.wantState)
			}

			// A server that was killed, not shut down, has only what is on disk.
			if list := NewManagerWithProviders(m.providers, nil, nil).List(); len(list) != 1 || list[0].Key != snap.Key {
				t.Errorf("after a restart the chats are %+v, want this one", list)
			}

			m.providers["fake"] = working
			again, err := m.GetOrResume(ctx, snap.Key)
			if err != nil {
				t.Fatalf("the next message: %v", err)
			}
			if err := again.Send("hello"); err != nil {
				t.Fatal(err)
			}
			waitForState(t, again, "done")
		})
	}
}
