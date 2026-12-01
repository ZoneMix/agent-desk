// Package naming decides what a chat is called, the same way in the GUI
// engine and the terminal UI.
package naming

import (
	"sync"
	"time"

	"agentdesk/internal/desktop"
	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
)

const desktopRefresh = 30 * time.Second

// Pick names a chat, best source first: the name given to the session
// (/rename, or -n when it started), the title Claude Desktop wrote for it,
// a short form of its first prompt, then the fallback (its folder).
func Pick(meta transcript.Meta, desktopTitle, firstPrompt, fallback string) string {
	switch {
	case meta.CustomTitle != "":
		return meta.CustomTitle
	case meta.AgentName != "":
		return meta.AgentName
	case desktopTitle != "":
		return desktopTitle
	}
	if s := transcript.ShortTitle(firstPrompt); s != "" {
		return s
	}
	return fallback
}

// Shared caches for processes that don't keep their own (the terminal UI).
var (
	prompts = transcript.NewFirstPrompts()
	mu      sync.Mutex
	titles  map[string]string
	loaded  time.Time
)

// DesktopTitle is Claude Desktop's title for a session, reread every 30 s.
func DesktopTitle(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	mu.Lock()
	defer mu.Unlock()
	if titles == nil || time.Since(loaded) > desktopRefresh {
		titles, loaded = desktop.Titles(), time.Now()
	}
	return titles[sessionID]
}

// FirstPrompt is the first real prompt in the transcript at path.
func FirstPrompt(path, agent string) string { return prompts.Get(path, agent) }

// Names you gave chats in the Agent Desk app, reread at most every 5 s.
var (
	renameMu  sync.Mutex
	renames   store.Titles
	renamesAt time.Time
)

const renamesRefresh = 5 * time.Second

// Forget drops the cached names, so the next Renamed rereads them (as right
// after a rename).
func Forget() {
	renameMu.Lock()
	defer renameMu.Unlock()
	renames, renamesAt = nil, time.Time{}
	forgetMembers()
}

// Renamed is the name you gave a chat (key: agent:<session id> or
// desktop:<id>), or "".
func Renamed(key string) string {
	renameMu.Lock()
	defer renameMu.Unlock()
	if renames == nil || time.Since(renamesAt) > renamesRefresh {
		t, err := store.LoadTitles()
		if err != nil {
			t = renames // keep the last good copy; an unreadable file just means no new names
		}
		renames, renamesAt = t, time.Now()
	}
	return renames[key]
}
