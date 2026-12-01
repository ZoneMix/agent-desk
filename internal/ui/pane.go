package ui

import (
	"strconv"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	"charm.land/lipgloss/v2"

	"agentdesk/internal/agents"
	"agentdesk/internal/screen"
	"agentdesk/internal/transcript"
)

const (
	headerLines   = 3
	chatMaxWidth  = 100
	inputMaxLines = 6
	spinnerFrames = "·✢✳✶✻✽"
)

// Pane is one chat: a conversation view and a message box.
type Pane struct {
	target     *Target
	agentKind  string
	messages   []transcript.Message
	pending    []transcript.Message
	meta       transcript.Meta
	truncated  bool
	size       int64
	queue      []string
	screenText string
	prompt     *screen.Prompt
	optionIdx  int
	answering  bool     // focus is on the prompt card, not the composer
	browsing   bool     // up has recalled an earlier prompt into the composer
	histList   []string // the history being browsed, newest first
	histIdx    int      // which entry is shown, while browsing
	histDraft  string   // the composer's text from before browsing
	terminal   bool
	modeNow    string
	vp         viewport.Model
	input      textarea.Model
	renderKey  string
	fresh      bool // just opened: the next draw lands at the end
	hits       []paneHit
	headH      int // lines the header takes; set when the pane is drawn
	w, h       int
}

// paneHit is a clickable spot in a pane: x is relative to the pane's left
// edge, y to the top of the screen.
type paneHit struct {
	kind   string // title, model, effort, mode, slash, send, option
	n      int    // option number, for kind option
	x0, x1 int
	y      int
}

func newPane(t Theme) *Pane {
	in := textarea.New()
	in.Prompt = ""
	in.Placeholder = "Message"
	in.ShowLineNumbers = false
	in.DynamicHeight = true
	in.MaxHeight = inputMaxLines
	in.SetHeight(1)
	in.SetVirtualCursor(false)
	in.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("shift+enter", "ctrl+j", "alt+enter"))
	// Every part of the text area sits on the box's background, the
	// terminal's own.
	in.EndOfBufferCharacter = ' '
	st := textarea.DefaultStyles(t.Dark)
	on := t.on(t.Surface)
	for _, s := range []*textarea.StyleState{&st.Focused, &st.Blurred} {
		s.Base, s.Text, s.CursorLine = on, on.Foreground(t.Fg), on.Foreground(t.Fg)
		s.Placeholder, s.EndOfBuffer, s.Prompt = on.Foreground(t.Faint), on, on
	}
	in.SetStyles(st)
	return &Pane{vp: viewport.New(), input: in}
}

func (p *Pane) show(t Target) {
	p.target = &t
	p.messages, p.pending, p.queue = nil, nil, nil
	p.meta, p.truncated, p.size = transcript.Meta{}, false, 0
	p.screenText, p.prompt, p.optionIdx, p.terminal, p.modeNow = "", nil, 0, false, ""
	p.answering = false
	p.browsing, p.histList, p.histIdx, p.histDraft = false, nil, -1, ""
	p.renderKey, p.fresh = "", true
	p.input.Reset()
}

func (p *Pane) setTranscript(t transcript.Transcript, kind string) {
	p.agentKind = kind
	p.messages, p.meta, p.truncated, p.size = t.Messages, t.Meta, t.Truncated, t.Size
	seen := map[string]bool{}
	for i := max(0, len(t.Messages)-10); i < len(t.Messages); i++ {
		if t.Messages[i].Kind == transcript.KindUser {
			seen[strings.TrimSpace(t.Messages[i].Text)] = true
		}
	}
	var keep []transcript.Message
	for _, m := range p.pending {
		if !seen[strings.TrimSpace(m.Text)] {
			keep = append(keep, m)
		}
	}
	p.pending = keep
	p.renderKey = ""
}

// refresh re-renders the conversation when anything it depends on changed.
func (p *Pane) refresh(r *Renderer, expanded bool) {
	screen := "" // only the terminal view shows the screen
	if p.terminal {
		screen = p.screenText
	}
	key := strings.Join([]string{itoa(int(p.size)), itoa(p.w), itoa(len(p.pending)), boolStr(expanded), boolStr(p.terminal), screen}, "|")
	if key == p.renderKey {
		return
	}
	// Only a chat just opened, or one already at its end, goes to the end: a
	// new line or a resize while reading earlier keeps the place.
	stick := p.vp.AtBottom() || p.fresh
	p.renderKey, p.fresh = key, false
	offset := p.vp.YOffset()
	if p.terminal {
		p.vp.SetContent(printable(screen))
	} else {
		// A readable column, centered, rather than text running edge to edge.
		cw := min(p.w, chatMaxWidth)
		content := r.Conversation(p, cw, expanded)
		if margin := (p.w - cw) / 2; margin > 0 {
			content = lipgloss.NewStyle().PaddingLeft(margin).Render(content)
		}
		p.vp.SetContent(content)
	}
	if stick {
		p.vp.GotoBottom()
	} else {
		p.vp.SetYOffset(offset)
	}
}

func (p *Pane) resize(w, h int) {
	p.w, p.h = max(10, w), max(6, h)
	p.input.SetWidth(p.w - 4)
	p.renderKey = ""
}

// layout sets the viewport height from what sits below it.
func (p *Pane) layout(below int) {
	head := p.headH
	if head == 0 {
		head = headerLines
	}
	p.vp.SetWidth(p.w)
	p.vp.SetHeight(max(1, p.h-head-below))
}

func (p *Pane) agent(list []agents.Agent) *agents.Agent {
	if p.target == nil || p.target.Kind != "agent" {
		return nil
	}
	for i := range list {
		if list[i].BlockID == p.target.ID {
			return &list[i]
		}
	}
	return nil
}

func itoa(n int) string { return strconv.Itoa(n) }

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
