package server

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"agentdesk/internal/acp"
	"agentdesk/internal/agents"
	"agentdesk/internal/desktop"
	"agentdesk/internal/doctor"
	"agentdesk/internal/live"
	"agentdesk/internal/projects"
	"agentdesk/internal/screen"
	"agentdesk/internal/store"
	"agentdesk/internal/transcript"
	"agentdesk/internal/usage"
)

const (
	refreshDebounce = 120 * time.Millisecond
	fallbackRefresh = 15 * time.Second
	desktopRefresh  = 30 * time.Second
	promptInterval  = time.Second
)

// Event is pushed to every connected page.
type Event struct {
	Name string
	Data []byte
}

// Engine keeps the live picture of agents, transcripts and prompts.
type Engine struct {
	mu           sync.Mutex
	acp          *acp.Manager
	rex          *rexBridge
	agents       []agents.Agent
	agentErr     string
	sessions     []desktop.Session
	scripts      map[string]transcript.Transcript
	paths        map[string]string
	prompts      map[string]*screen.Prompt
	suggests     map[string]suggestState // Claude's suggested next prompts
	closing      map[string]bool         // resolved threads being closed, by block
	shells       map[string]shellRef     // terminals opened beside a chat, by chat key
	openingShell map[string]bool         // shell keys currently launching (under mu)
	startingOrch map[string]bool         // project IDs whose orchestrator is currently launching (under mu)
	orchLaunches map[string]*orchLaunch  // pending/failed orchestrator startups by project ID (under mu)
	stopCh       chan struct{}           // closed in Shutdown to cancel background watchers
	stopOnce     sync.Once
	doctor       *doctor.Doctor          // looks into Agent Desk's own errors
	lastErr      string
	helpers      map[string][]transcript.Helper // subagents per chat
	helperReader *transcript.Helpers
	tasks        map[string][]transcript.Task // background shells, monitors and workflows per chat
	taskReader   *transcript.Tasks
	archive      store.Archive
	reader       *transcript.Reader
	hub          *live.Hub
	subs         map[chan Event]bool
	pubMu        sync.Mutex // one publish at a time (the loop, sends and requests all publish); guards lastJSON
	lastJSON     string
	queue        *outbox // messages waiting for their agents (queue.go)
	refresh      chan struct{}
	modes        map[string]modeOverride
	choices      map[string]choiceOverride
	// Usage: status line reports by Claude session ID, the plan, token totals.
	usage  map[string]usage.Session
	plan   usage.Plan
	tokens *transcript.Tokens
	// Titles: Claude Desktop's session titles, and each transcript's first prompt.
	desktopTitles map[string]string
	firstPrompts  *transcript.FirstPrompts
	titles        store.Titles  // names you gave chats in Agent Desk
	requests      *requestState // every request the person made, and its progress (todos_engine.go)
	// Projects: orchestrators and threads, with events for `adesk thread wait`.
	projects   []*projects.Project
	lastStates map[string]string
	events     []ThreadEvent
	seq        int
	eventCh    chan struct{}
	bg         sync.WaitGroup // tracks background goroutines so tests drain before restoring env
}

// spawn runs fn in a goroutine tracked by bg so WaitBackground can drain it.
func (e *Engine) spawn(fn func()) {
	e.bg.Add(1)
	go func() {
		defer e.bg.Done()
		fn()
	}()
}

// WaitBackground blocks until all goroutines spawned by Engine complete.
func (e *Engine) WaitBackground() { e.bg.Wait() }

// modeOverride is a mode read off the screen after a switch. The transcript
// only records the mode on the next turn; until it changes, this wins.
type modeOverride struct {
	mode, transcriptMode string
}

// choiceOverride is a model or effort chosen via API or read off an agy footer.
// Until the transcript records a newer model or effort, this wins.
type choiceOverride struct {
	model      string
	modelSeen  int
	effort     string
	effortSet  bool
	effortSeen int
}

func NewEngine(hub *live.Hub) *Engine {
	a, err := store.LoadArchive()
	if err != nil {
		a = store.Archive{}
	}
	e := &Engine{
		scripts: map[string]transcript.Transcript{}, paths: map[string]string{}, prompts: map[string]*screen.Prompt{},
		archive: a, reader: transcript.NewReader(), hub: hub, subs: map[chan Event]bool{}, refresh: make(chan struct{}, 1),
		modes: map[string]modeOverride{}, choices: map[string]choiceOverride{}, suggests: map[string]suggestState{}, closing: map[string]bool{}, shells: map[string]shellRef{},
		openingShell: map[string]bool{}, startingOrch: map[string]bool{}, orchLaunches: map[string]*orchLaunch{}, stopCh: make(chan struct{}), lastStates: map[string]string{}, eventCh: make(chan struct{}),
	}
	e.tokens, e.usage = transcript.NewTokens(), map[string]usage.Session{}
	e.firstPrompts, e.desktopTitles = transcript.NewFirstPrompts(), map[string]string{}
	e.helperReader, e.helpers = transcript.NewHelpers(), map[string][]transcript.Helper{}
	e.taskReader, e.tasks = transcript.NewTasks(), map[string][]transcript.Task{}
	e.loadShells()
	e.queue = newOutbox(StateDir())
	e.doctor = newDoctor()
	if t, err := store.LoadTitles(); err == nil {
		e.titles = t
	} else {
		e.titles, e.agentErr = store.Titles{}, "Reading chat names: "+err.Error()
	}
	e.loadProjects()
	var reqErr string
	if e.requests, reqErr = newRequestState(); reqErr != "" {
		e.agentErr = reqErr
	}
	e.acp = acp.NewManager(e.onACPChange, buildACPMCPServers)
	e.rex = newRexBridge()
	return e
}

// afterChange runs project scheduling and wakes `adesk thread wait`.
func (e *Engine) afterChange() {
	e.schedule()
	e.settleInterrupted()
	e.drainQueues()
	problem := e.queue.takeProblem()
	e.mu.Lock()
	if problem != "" {
		e.agentErr = problem
	}
	if e.recordEventsLocked() {
		close(e.eventCh)
		e.eventCh = make(chan struct{})
	}
	newErr := ""
	if e.agentErr != "" && e.agentErr != e.lastErr {
		newErr = e.agentErr
	}
	e.lastErr = e.agentErr
	orphans := e.closeOrphanShellsLocked()
	e.mu.Unlock()
	if newErr != "" {
		e.doctor.Record(doctor.Report{Source: "engine", Message: newErr})
	}
	for _, ref := range orphans {
		ref := ref
		e.spawn(func() {
			_ = agents.CloseBlock(ref.session, ref.block) // already gone is fine: the chat it sat beside has closed
		})
	}
}

// SetMode records the mode an agent's footer showed after a switch.
func (e *Engine) SetMode(key, mode string) {
	if mode == "" {
		return
	}
	e.mu.Lock()
	e.modes[key] = modeOverride{mode: mode, transcriptMode: e.scripts[key].Meta.Mode}
	e.mu.Unlock()
	e.publish()
}

func (e *Engine) modeFor(key string, t transcript.Transcript) string {
	o, ok := e.modes[key]
	if !ok || o.transcriptMode != t.Meta.Mode {
		delete(e.modes, key)
		return t.Meta.Mode
	}
	return o.mode
}

func (e *Engine) setModeIfNotBypass(key, mode string) {
	if mode == "" {
		return
	}
	e.mu.Lock()
	changed := false
	if e.modes[key].mode != bypassMode {
		e.modes[key] = modeOverride{mode: mode, transcriptMode: e.scripts[key].Meta.Mode}
		changed = true
	}
	e.mu.Unlock()
	if changed {
		e.publish()
	}
}

// SetModel records a model override until the transcript records another turn.
func (e *Engine) SetModel(key, model string) {
	if model == "" {
		return
	}
	e.mu.Lock()
	o := e.choices[key]
	o.model = model
	o.modelSeen = e.scripts[key].Meta.ModelSeen
	e.choices[key] = o
	e.mu.Unlock()
	e.publish()
}

// SetEffort records an effort override until the transcript records another turn.
func (e *Engine) SetEffort(key, effort string) {
	if effort == "" {
		return
	}
	e.mu.Lock()
	o := e.choices[key]
	o.effort = effort
	o.effortSet = true
	o.effortSeen = e.scripts[key].Meta.EffortSeen
	e.choices[key] = o
	e.mu.Unlock()
	e.publish()
}

// SetChoice records model and optional effort overrides together.
func (e *Engine) SetChoice(key, model, effort string, hasEffort bool) {
	if model == "" && !hasEffort {
		return
	}
	e.mu.Lock()
	o := e.choices[key]
	meta := e.scripts[key].Meta
	if model != "" {
		o.model = model
		o.modelSeen = meta.ModelSeen
	}
	if hasEffort {
		o.effort = effort
		o.effortSet = true
		o.effortSeen = meta.EffortSeen
	}
	e.choices[key] = o
	e.mu.Unlock()
	e.publish()
}

func (e *Engine) modelFor(key string, t transcript.Transcript) string {
	o, ok := e.choices[key]
	if !ok || o.model == "" {
		return t.Meta.Model
	}
	if o.modelSeen != t.Meta.ModelSeen {
		o.model = ""
		if !o.effortSet {
			delete(e.choices, key)
		} else {
			e.choices[key] = o
		}
		return t.Meta.Model
	}
	return o.model
}

func (e *Engine) effortFor(key string, t transcript.Transcript) string {
	o, ok := e.choices[key]
	if !ok || !o.effortSet {
		return t.Meta.Effort
	}
	if o.effortSeen != t.Meta.EffortSeen {
		o.effort, o.effortSet = "", false
		if o.model == "" {
			delete(e.choices, key)
		} else {
			e.choices[key] = o
		}
		return t.Meta.Effort
	}
	return o.effort
}

// Run follows events until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	defer e.shutdownACP()
	e.loadAgents()
	e.loadDesktop()
	fallback := time.NewTicker(fallbackRefresh)
	defer fallback.Stop()
	desk := time.NewTicker(desktopRefresh)
	defer desk.Stop()
	usageTick := time.NewTicker(usageRefresh)
	defer usageTick.Stop()
	e.loadUsage()
	prompts := time.NewTicker(promptInterval)
	defer prompts.Stop()
	var debounce <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-e.hub.C:
			if fc, ok := ev.(live.FileChanged); ok {
				e.onFile(fc.Path)
			} else if debounce == nil {
				debounce = time.After(refreshDebounce)
			}
		case <-e.refresh:
			if debounce == nil {
				debounce = time.After(refreshDebounce)
			}
		case <-debounce:
			debounce = nil
			e.loadAgents()
		case <-fallback.C:
			e.loadAgents()
		case <-usageTick.C:
			e.loadUsage()
			e.loadHelpers()
		case <-desk.C:
			e.loadDesktop()
		case <-prompts.C:
			e.capturePrompts()
			e.captureSuggestions()
		}
		e.afterChange()
	}
}

// Poke asks for a refresh soon (after a write).
func (e *Engine) Poke() {
	select {
	case e.refresh <- struct{}{}:
	default: // one is already pending
	}
}

func (e *Engine) loadAgents() {
	list, err := agents.List()
	e.mu.Lock()
	if err != nil {
		e.agentErr = err.Error()
	} else {
		e.agentErr, e.agents = "", list
	}
	e.reindexLocked()
	e.mu.Unlock()
	e.publish()
}

func (e *Engine) loadDesktop() {
	e.mu.Lock()
	live := map[string]bool{}
	for _, a := range e.agents {
		live[a.AgentSessionID] = true
	}
	e.mu.Unlock()
	sessions := desktop.Sessions(live)
	titles := desktop.Titles()
	e.mu.Lock()
	e.sessions, e.desktopTitles = sessions, titles
	e.reindexLocked()
	e.mu.Unlock()
	e.publish()
}

func (e *Engine) read(key, path, kind string) transcript.Transcript {
	if path == "" {
		return transcript.Transcript{}
	}
	t, err := e.reader.Read(path, kind)
	if err != nil {
		return e.scripts[key]
	}
	e.scripts[key] = t
	e.captureLocked(key, t)
	return t
}

// reindexLocked maps each live chat to its transcript and rereads it. Chats
// that have gone are dropped from every per-chat map, so none grows for as
// long as the engine runs.
func (e *Engine) reindexLocked() {
	var watch []string
	paths := map[string]string{}
	blocks := map[string]bool{}
	chats := map[string]bool{}
	for _, a := range e.agents {
		key := "agent:" + a.BlockID
		path := transcript.PathFor(a.Agent, a.Cwd, a.AgentSessionID, a.TranscriptPath)
		paths[key] = path
		blocks[a.BlockID] = true
		chats[a.ArchiveKey()] = true
		e.read(key, path, a.Agent)
		watch = append(watch, path)
	}
	for _, s := range e.sessions {
		key := "desktop:" + s.ID
		paths[key] = s.Path
		e.read(key, s.Path, "claude")
	}
	e.paths = paths
	pruneKeys(e.scripts, paths)
	pruneKeys(e.modes, paths)
	pruneKeys(e.choices, paths)
	pruneKeys(e.suggests, paths)
	pruneKeys(e.closing, blocks)
	if e.requests != nil {
		pruneKeys(e.requests.sizes, chats)
	}
	e.reindexTasksLocked()
	if e.hub != nil { // tests run the engine without one
		e.hub.Watch(watch)
	}
}

// pruneKeys deletes the entries of m whose key live lacks.
func pruneKeys[V, L any](m map[string]V, live map[string]L) {
	for k := range m {
		if _, ok := live[k]; !ok {
			delete(m, k)
		}
	}
}

func (e *Engine) onFile(path string) {
	e.mu.Lock()
	var changed []string
	for key, p := range e.paths {
		if p != path {
			continue
		}
		kind := "claude"
		if a := e.agentLocked(key); a != nil {
			kind = a.Agent
		}
		before := e.scripts[key].Size
		if e.read(key, path, kind).Size != before {
			changed = append(changed, key)
			if kind == "claude" && isAgentKey(key) {
				e.tasks[key] = e.readTasksLocked(key)
			}
		}
	}
	e.mu.Unlock()
	for _, key := range changed {
		e.broadcastChat(key)
	}
	if len(changed) > 0 {
		e.publish()
	}
}

func (e *Engine) broadcastChat(key string) {
	e.broadcast("chat", map[string]string{"key": key})
}

func (e *Engine) agentLocked(key string) *agents.Agent {
	for i := range e.agents {
		if "agent:"+e.agents[i].BlockID == key {
			return &e.agents[i]
		}
	}
	return nil
}

// Agent returns a copy of the agent behind key.
func (e *Engine) Agent(key string) (agents.Agent, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if a := e.agentLocked(key); a != nil {
		return *a, true
	}
	return agents.Agent{}, false
}

func (e *Engine) Desktop(key string) (desktop.Session, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, s := range e.sessions {
		if "desktop:"+s.ID == key {
			return s, true
		}
	}
	return desktop.Session{}, false
}

// capturePrompts reads the screens of agents that may be asking something,
// and agy panes for footer mode, model, and effort, while someone is watching.
func (e *Engine) capturePrompts() {
	e.mu.Lock()
	if len(e.subs) == 0 {
		e.mu.Unlock()
		return
	}
	var watch []agents.Agent
	for _, a := range e.agents {
		if !a.InPane {
			continue
		}
		if a.State == "blocked" || a.State == "working" || a.Agent == "agy" {
			watch = append(watch, a)
		}
	}
	e.mu.Unlock()
	next := map[string]*screen.Prompt{}
	agyFooters := map[string]screen.AgyFooter{}
	for _, a := range watch {
		text, err := agents.Capture(a)
		if err != nil {
			continue
		}
		key := "agent:" + a.BlockID
		if a.State == "blocked" || a.State == "working" {
			if p := screen.ParsePrompt(text); p != nil {
				next[key] = p
			}
		}
		if a.Agent == "agy" {
			if f := screen.ParseAgyFooter(text); f.Mode != "" || f.Model != "" {
				agyFooters[key] = f
			}
		}
	}
	e.mu.Lock()
	e.prompts = next
	for key, f := range agyFooters {
		e.applyAgyFooterLocked(key, f)
	}
	e.mu.Unlock()
	e.publish()
}

func (e *Engine) applyAgyFooterLocked(key string, f screen.AgyFooter) {
	t := e.scripts[key]
	if f.Mode != "" && e.modes[key].mode != bypassMode {
		e.modes[key] = modeOverride{mode: f.Mode, transcriptMode: t.Meta.Mode}
	}
	if f.Model != "" && (e.modelFor(key, t) != f.Model || e.effortFor(key, t) != f.Effort) {
		e.choices[key] = choiceOverride{
			model:      f.Model,
			modelSeen:  t.Meta.ModelSeen,
			effort:     f.Effort,
			effortSet:  true,
			effortSeen: t.Meta.EffortSeen,
		}
	}
}

// State is everything the sidebar and headers need.
func (e *Engine) State() map[string]any {
	var acpSnaps []acp.Snapshot
	if m := e.acpManager(); m != nil {
		acpSnaps = m.List()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var chats []ChatView
	members := e.membershipsLocked()
	for _, a := range e.agents {
		key := "agent:" + a.BlockID
		_, archived := e.archive[a.ArchiveKey()]
		t := e.scripts[key]
		v := agentView(a, t, archived, e.prompts[key])
		if !a.FrontDesk {
			v.Title = e.titleForLocked(a.Agent, a.AgentSessionID, key, t, a.Project)
		}
		v.Mode = e.modeFor(key, t)
		v.Model = e.modelFor(key, t)
		v.Effort = e.effortFor(key, t)
		if m, ok := members[key]; ok {
			v.ProjectID, v.ThreadID, v.Role = m[0], m[1], m[2]
			v.Title = e.memberTitleLocked(m[0], m[1], v.Title)
		}
		v.ContextPct = e.contextPctLocked(a.AgentSessionID)
		v.Suggestion = e.suggests[key].text
		v.Helpers = e.runningHelpersLocked(key)
		v.Queue = e.queue.items(key)
		v.Tasks = e.runningTasksLocked(key)
		v.Requests = e.requestCountLocked(a)
		if n := e.titles[a.ArchiveKey()]; n != "" {
			v.Title = n
		}
		chats = append(chats, v)
	}
	for _, s := range e.sessions {
		key := "desktop:" + s.ID
		_, archived := e.archive["desktop:"+s.ID]
		dv := desktopView(s, e.scripts[key], archived)
		dv.Title = e.titleForLocked("claude", s.ID, key, e.scripts[key], s.Project)
		if n := e.titles[key]; n != "" {
			dv.Title = n
		}
		chats = append(chats, dv)
	}
	for _, snap := range acpSnaps {
		_, archived := e.archive[snap.Key]
		chats = append(chats, acpView(snap, archived, e.titles[snap.Key], e.queue.items(snap.Key), e.acpRequestCountLocked(snap.Key)))
	}
	sort.SliceStable(chats, func(i, j int) bool { return chats[i].LastActivity > chats[j].LastActivity })
	return map[string]any{"chats": chats, "projects": e.projectViewsLocked(), "error": e.agentErr, "build": e.doctor.Build()}
}

func (e *Engine) Messages(key string) (map[string]any, bool) {
	if isACPKey(key) {
		return e.acpMessages(key)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	t, ok := e.scripts[key]
	if !ok {
		return nil, false
	}
	views := messagesView(t.Messages)
	names := e.peerNamesLocked()
	for i := range views {
		if n, found := names[views[i].From]; found {
			views[i].From = n
		}
	}
	return map[string]any{"messages": views, "size": t.Size, "more": t.Truncated}, true
}

// historyStep is how many more messages one "earlier" request adds.
const historyStep = 400

// Earlier keeps more of a chat's history from now on and returns its
// messages with the earlier ones in front.
func (e *Engine) Earlier(key string) (map[string]any, bool) {
	if isACPKey(key) {
		return e.acpMessages(key)
	}
	e.mu.Lock()
	path := e.paths[key]
	kind := "claude"
	if a := e.agentLocked(key); a != nil {
		kind = a.Agent
	}
	_, known := e.scripts[key]
	e.mu.Unlock()
	if path == "" || !known {
		return nil, false
	}
	t, err := e.reader.Expand(path, kind, historyStep)
	if err == nil {
		e.mu.Lock()
		e.scripts[key] = t
		e.mu.Unlock()
	}
	return e.Messages(key)
}

// ToggleArchive archives or restores the chat behind key.
func (e *Engine) ToggleArchive(key string) error {
	e.mu.Lock()
	archiveKey := key
	if a := e.agentLocked(key); a != nil {
		archiveKey = a.ArchiveKey()
	}
	e.archive = e.archive.Toggled(archiveKey)
	err := e.archive.Save()
	e.mu.Unlock()
	e.publish()
	return err
}

// publish sends the state to every page when it changed. Publishes run one
// at a time (they come from the run loop and from handlers), so an older
// state never overwrites a newer one.
func (e *Engine) publish() {
	e.pubMu.Lock()
	defer e.pubMu.Unlock()
	data, err := json.Marshal(e.State())
	if err != nil || string(data) == e.lastJSON {
		return
	}
	e.lastJSON = string(data)
	e.broadcastRaw(Event{Name: "state", Data: data})
}

func (e *Engine) broadcast(name string, v any) {
	data, err := json.Marshal(v)
	if err == nil {
		e.broadcastRaw(Event{Name: name, Data: data})
	}
}

func (e *Engine) broadcastRaw(ev Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for ch := range e.subs {
		select {
		case ch <- ev:
		default: // a slow page catches up on the next state event
		}
	}
}

// Subscribe returns a channel of events and a function to stop.
func (e *Engine) Subscribe() (chan Event, func()) {
	ch := make(chan Event, 32)
	e.mu.Lock()
	e.subs[ch] = true
	e.mu.Unlock()
	return ch, func() {
		e.mu.Lock()
		delete(e.subs, ch)
		e.mu.Unlock()
	}
}

func (e *Engine) Projects() []string {
	e.mu.Lock()
	var first []string
	for _, a := range e.agents {
		first = append(first, a.Cwd)
	}
	e.mu.Unlock()
	return desktop.Projects(first)
}

func isAgentKey(k string) bool { return strings.HasPrefix(k, "agent:block:") }
