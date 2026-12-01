package server

import (
	"context"
	"net"
	"net/http"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"agentdesk/internal/agents"
)

// The bearer token says only that the caller is some agent. Whether it is a
// particular agent is checked from the connection itself: the process at
// its client end (found with lsof) must run inside that agent's process
// (its pane's program, as Rex reports it), such as its own Bash tool. A
// header naming the caller would be a claim any agent could make.

const (
	peerTimeout  = 3 * time.Second
	maxAncestors = 16
)

// callerIsAgent is replaced in tests, whose requests have no real peer.
var callerIsAgent = func(r *http.Request, a agents.Agent) bool {
	port, name, ok := clientEnd(r)
	if !ok {
		return false
	}
	agentPID, err := agents.PanePID(a)
	if err != nil || agentPID <= 1 {
		return false
	}
	pids, err := clientPIDs(port, name)
	if err != nil {
		return false
	}
	table, err := quick("/bin/ps", "-axo", "pid=,ppid=")
	if err != nil {
		return false
	}
	parents := parentTable(table)
	for _, pid := range pids {
		if descends(parents, pid, agentPID) {
			return true
		}
	}
	return false
}

// clientEnd is the request's connection as lsof names it from the client's
// side ("127.0.0.1:52011->127.0.0.1:47321"), when the client is on loopback.
func clientEnd(r *http.Request) (port int, name string, ok bool) {
	port, ok = loopbackPort(r.RemoteAddr)
	local, isAddr := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || !isAddr {
		return 0, "", false
	}
	return port, r.RemoteAddr + "->" + local.String(), true
}

// clientPIDs are the processes holding the client end of the connection:
// lsof lists every loopback socket with that port, and only the one named
// name is the caller's.
func clientPIDs(port int, name string) ([]int, error) {
	out, err := quick("/usr/sbin/lsof", "-nP", "-iTCP@127.0.0.1:"+strconv.Itoa(port), "-sTCP:ESTABLISHED", "-Fpn")
	if err != nil {
		return nil, err
	}
	return pidsHolding(out, name), nil
}

func quick(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), peerTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

// loopbackPort is the client's port when it connected over 127.0.0.1.
func loopbackPort(remote string) (int, bool) {
	host, port, err := net.SplitHostPort(remote)
	if err != nil || host != "127.0.0.1" {
		return 0, false
	}
	n, err := strconv.Atoi(port)
	return n, err == nil && n > 0
}

// pidsHolding reads lsof -Fpn output, where a p line names a process and the
// n lines after it its sockets, and returns the processes holding name.
func pidsHolding(lsof, name string) []int {
	var out []int
	pid := 0
	for _, line := range strings.Split(lsof, "\n") {
		switch {
		case strings.HasPrefix(line, "p"):
			pid, _ = strconv.Atoi(line[1:]) // a malformed line leaves 0, which matches nothing
		case line == "n"+name && pid > 0 && !slices.Contains(out, pid):
			out = append(out, pid)
		}
	}
	return out
}

// parentTable reads ps -o pid=,ppid= output.
func parentTable(ps string) map[int]int {
	out := map[int]int{}
	for _, line := range strings.Split(ps, "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 == nil && err2 == nil {
			out[pid] = ppid
		}
	}
	return out
}

// descends reports whether pid is ancestor or runs under it.
func descends(parents map[int]int, pid, ancestor int) bool {
	for range maxAncestors {
		if pid == ancestor {
			return true
		}
		next, ok := parents[pid]
		if !ok || next <= 1 || next == pid {
			return false
		}
		pid = next
	}
	return false
}
