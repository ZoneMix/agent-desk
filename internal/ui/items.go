package ui

import (
	"sort"
	"time"

	"agentdesk/internal/agents"
	"agentdesk/internal/desktop"
	"agentdesk/internal/naming"
	"agentdesk/internal/transcript"
)

// Target is what a pane shows: an agent (by Rex block) or a Desktop session.
type Target struct {
	Kind, ID string
}

func (t Target) Key() string { return t.Kind + ":" + t.ID }

// Item is one row in the sidebar.
type Item struct {
	Target     Target
	ArchiveKey string
	Label, Tag string
	State      string
	Preview    string
	Activity   time.Time
	FrontDesk  bool
}

type Group struct {
	Label string
	Items []Item
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s) // unset or malformed is the zero time: unknown
	return t
}

func agentItem(a agents.Agent, t transcript.Transcript) Item {
	label := naming.Pick(t.Meta, naming.DesktopTitle(a.AgentSessionID), naming.FirstPrompt(a.TranscriptPath, a.Agent), a.Project)
	if n := naming.ProjectName(a.BlockID, a.AgentSessionID); n != "" {
		label = n
	}
	if n := naming.Renamed(a.ArchiveKey()); n != "" {
		label = n
	}
	if a.FrontDesk {
		label = "Front Desk"
	}
	_, act := agents.Activity(t.LastTS, a.UpdatedAt)
	preview := ""
	if a.State == "blocked" {
		preview = "Waiting for your answer"
	}
	return Item{
		Target: Target{"agent", a.BlockID}, ArchiveKey: a.ArchiveKey(), Label: label, Tag: a.Project,
		State: a.State, Preview: preview, Activity: act, FrontDesk: a.FrontDesk,
	}
}

func desktopItem(s desktop.Session, t transcript.Transcript) Item {
	label := naming.Pick(t.Meta, naming.DesktopTitle(s.ID), naming.FirstPrompt(s.Path, "claude"), s.Project)
	if n := naming.Renamed("desktop:" + s.ID); n != "" {
		label = n
	}
	return Item{Target: Target{"desktop", s.ID}, ArchiveKey: "desktop:" + s.ID, Label: label, Tag: s.Project, State: "desktop", Activity: s.Modified}
}

// groupsOf sorts items into the sidebar's sections.
func groupsOf(items []Item, archived map[string]string, showArchived bool) ([]Group, int) {
	sort.SliceStable(items, func(i, j int) bool { return items[i].Activity.After(items[j].Activity) })
	var front, needs, working, recent, desk, hidden []Item
	for _, it := range items {
		if _, ok := archived[it.ArchiveKey]; ok {
			hidden = append(hidden, it)
			continue
		}
		switch {
		case it.FrontDesk:
			front = append(front, it)
		case it.State == "desktop":
			desk = append(desk, it)
		case it.State == "blocked" || it.State == "error":
			needs = append(needs, it)
		case it.State == "working" || it.State == "waiting": // waiting on its helpers is still at work
			working = append(working, it)
		default:
			recent = append(recent, it)
		}
	}
	all := []Group{{"Front Desk", front}, {"Needs you", needs}, {"Working", working}, {"Recent", recent}, {"Claude Desktop", desk}}
	if showArchived {
		all = append(all, Group{"Archived", hidden})
	}
	var out []Group
	for _, g := range all {
		if len(g.Items) > 0 {
			out = append(out, g)
		}
	}
	return out, len(hidden)
}
