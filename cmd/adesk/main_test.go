package main

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// An engine that agentdesk-server says it started but that never answers
// is an error after one retry, not an endless loop.
func TestCallRetriesOnce(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil { // nothing answers on this port now
		t.Fatal(err)
	}
	t.Setenv("AGENTDESK_PORT", strconv.Itoa(port))
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	ensure := "#!/bin/sh\necho ensure >> \"$HOME/ensure.log\"\nexit 0\n"
	if err := os.WriteFile(filepath.Join(bin, "agentdesk-server"), []byte(ensure), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	done := make(chan error, 1)
	go func() { done <- call("GET", "/api/projects", nil, nil, time.Second) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("call succeeded with no engine")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("call kept retrying")
	}
	data, err := os.ReadFile(filepath.Join(home, "ensure.log"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), "ensure"); n != 1 {
		t.Errorf("started the engine %d times, want once", n)
	}
}
