package server

import (
	"errors"
	"net/http"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"agentdesk/internal/acp"
	"agentdesk/internal/agents"
	"agentdesk/internal/doctor"
	"agentdesk/internal/projects"
	"agentdesk/internal/screen"
	"agentdesk/internal/store"
	"agentdesk/internal/worktree"
)

const (
	maxBody    = 256 << 10
	maxMessage = 100000
)

var errBusy = errors.New("the agent is not at its prompt; try again when it is free")

// Agents hold the bearer token, so they cannot widen another agent's permissions.
const modesAppOnly = "permission modes are switched only from the Agent Desk app"

type request struct {
	Key      string        `json:"key"`
	Text     string        `json:"text"`
	N        int           `json:"n"`
	Name     string        `json:"name"`
	Value    string        `json:"value"`
	Stop     bool          `json:"stop"`
	Activate bool          `json:"activate"`
	Dir      string        `json:"dir"`
	Agent    string        `json:"agent"`
	Confirm  string        `json:"confirm"`
	Bypass   bool          `json:"bypass"`
	Title    string        `json:"title"`
	Shell    string        `json:"shell"`
	Cols     int           `json:"cols"`
	ID       string        `json:"id"`
	Message  string        `json:"message"`
	Stack    string        `json:"stack"`
	Route    string        `json:"route"`
	Detail   doctor.Detail `json:"detail"`
	Build    string        `json:"build"`
	Enabled   bool          `json:"enabled"`
	Rows      int           `json:"rows"`
	Transport string        `json:"transport"`
	Worktree  bool          `json:"worktree"`
	Label     string        `json:"label"`
	Target    string        `json:"target"`
	Body      string        `json:"body"`
	Base      string        `json:"base"`
	Force     bool          `json:"force"`
	Remove    bool          `json:"remove"`
	Own       bool          `json:"own"`
}

type httpError struct {
	status int
	msg    string
}

func (e httpError) Error() string { return e.msg }

func fail(status int, msg string) error { return httpError{status, msg} }

func (s *Server) agent(key string) (agents.Agent, error) {
	if !isAgentKey(key) {
		return agents.Agent{}, fail(http.StatusBadRequest, "not an agent")
	}
	a, ok := s.engine.Agent(key)
	if !ok {
		return a, fail(http.StatusNotFound, "that agent is not running any more")
	}
	return a, nil
}

func (s *Server) routes() map[string]func(*http.Request, request) (any, error) {
	all := s.baseRoutes()
	for k, v := range s.doctorRoutes() {
		all[k] = v
	}
	return all
}

func (s *Server) baseRoutes() map[string]func(*http.Request, request) (any, error) {
	return map[string]func(*http.Request, request) (any, error){
		"GET /api/messages":         s.messages,
		"GET /api/diff":             s.diffFor,
		"POST /api/worktree/commit": s.worktreeCommit,
		"POST /api/worktree/merge":  s.worktreeMerge,
		"POST /api/worktree/pr":     s.worktreePR,
		"POST /api/worktree/remove": s.worktreeRemove,
		"GET /api/slash":            s.slash,
		"GET /api/usage":        s.usage,
		"GET /api/context":      s.contextUse,
		"POST /api/bypass":      s.bypass,
		"POST /api/rename":      s.rename,
		"GET /api/helpers":      s.helpersFor,
		"GET /api/tasks":        s.tasksFor,
		"GET /api/term":         s.liveTerm,
		"POST /api/term/type":   s.termType,
		"GET /api/shell":        s.findShell,
		"POST /api/shell":       s.openShell,
		"POST /api/shell/close": s.closeShell,
		"POST /api/term/resize": s.termResize,
		"POST /api/term/disown": s.termDisown,
		"GET /api/folders":      func(*http.Request, request) (any, error) { return map[string]any{"folders": s.engine.Projects()}, nil },
		"POST /api/send":        s.send,
		"POST /api/answer":      s.answer,
		"POST /api/key":         s.key,
		"POST /api/model":       s.chatSetting("model", validModel, agents.SetModel),
		"POST /api/effort":      s.chatSetting("effort", validEffort, agents.SetEffort),
		"POST /api/mode":        s.mode,
		"POST /api/archive":     s.archive,
		"POST /api/stop":        s.stop,
		"POST /api/focus":       s.focus,
		"POST /api/continue":    s.continueDesktop,
		"POST /api/new":         s.newAgent,
	}
}

func (s *Server) messages(r *http.Request, _ request) (any, error) {
	key := r.URL.Query().Get("key")
	get := s.engine.Messages
	if r.URL.Query().Get("earlier") != "" {
		get = s.engine.Earlier // scrolled to the top: keep more history
	}
	out, ok := get(key)
	if !ok {
		out, ok = s.engine.closedMessages(key)
	}
	if !ok {
		return nil, fail(http.StatusNotFound, "no conversation yet")
	}
	return out, nil
}

func (s *Server) slash(r *http.Request, _ request) (any, error) {
	key := r.URL.Query().Get("key")
	if isACPKey(key) {
		return s.slashACP(key)
	}
	a, err := s.agent(key)
	if err != nil {
		return nil, err
	}
	items := store.SlashItems(a.Agent, a.Cwd)
	if a.Agent == "claude" && a.Cwd != "" {
		items = withContextSkills(items, a.Cwd, s.engine.modelOf("agent:"+a.BlockID))
	}
	return map[string]any{"items": items}, nil
}

// withContextSkills adds the skills Claude itself reports for the folder (its
// /context list, which includes built-in skills no folder holds), once a
// reading is cached; the first call starts one in the background.
func withContextSkills(items []store.Slash, dir, model string) []store.Slash {
	o, ok := overheads.Cached(dir, model)
	if !ok {
		go func() { _, _ = overheads.Get(dir, model) }() // a failed reading only means the extra skills stay out
		return items
	}
	for _, sk := range o.Skills {
		items = append(items, store.Slash{Command: "/" + sk.Name, Description: sk.Source + " skill", Kind: "skill"})
	}
	return store.Unique(items)
}

func (s *Server) send(r *http.Request, q request) (any, error) {
	if isACPKey(q.Key) {
		return s.sendACP(r, q)
	}
	a, err := s.agent(q.Key)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(q.Text) == "" || len(q.Text) > maxMessage {
		return nil, fail(http.StatusBadRequest, "type a message first")
	}
	if err := s.refuseCommand(r, &a, q.Key, q.Text); err != nil {
		return nil, err
	}
	if !a.Sendable() {
		return nil, fail(http.StatusConflict, errBusy.Error())
	}
	defer s.engine.Poke()
	return ok(s.engine.sendDirect(q.Key, a, q.Text, pickupWait))
}

// answer presses option n after checking the prompt is still on screen. Only
// the person answers: a permission prompt's options grant permissions.
func (s *Server) answer(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "prompts are answered only from the Agent Desk app")
	}
	if isACPKey(q.Key) {
		return s.answerACP(r, q)
	}
	a, err := s.agent(q.Key)
	if err != nil {
		return nil, err
	}
	text, err := agents.Capture(a)
	if err != nil {
		return nil, err
	}
	p := screen.ParsePrompt(text)
	if p == nil || q.N < 1 || q.N > len(p.Options) {
		return nil, fail(http.StatusConflict, "that prompt is no longer on screen")
	}
	defer s.engine.Poke()
	if q.Text != "" {
		return s.answerText(r, a, p, q)
	}
	logAction(r, "answered", q.Key, p.Question+" -> "+p.Options[q.N-1].Label)
	return ok(agents.Key(a, strconv.Itoa(q.N)))
}

// key presses escape (anyone may interrupt) or shift+tab, which cycles the
// permission mode, so only from the app.
func (s *Server) key(r *http.Request, q request) (any, error) {
	if q.Name != "escape" && q.Name != "shift+tab" {
		return nil, fail(http.StatusBadRequest, "key not allowed")
	}
	if q.Name == "shift+tab" && s.bearer(r) {
		return nil, fail(http.StatusForbidden, modesAppOnly)
	}
	if isACPKey(q.Key) {
		return s.keyACP(r, q)
	}
	a, err := s.agent(q.Key)
	if err != nil {
		return nil, err
	}
	logAction(r, "pressed "+q.Name, q.Key, "")
	defer s.engine.Poke()
	return ok(agents.Key(a, q.Name))
}

// chatSetting changes one chat's model or effort for that chat only (see
// agents.SetModel): a typed /model X would save X as the person's default.
func (s *Server) chatSetting(what string, valid func(string) bool, set func(agents.Agent, string) error) func(*http.Request, request) (any, error) {
	return func(r *http.Request, q request) (any, error) {
		if isACPKey(q.Key) {
			return s.chatSettingACP(r, q, what)
		}
		a, err := s.agent(q.Key)
		if err != nil {
			return nil, err
		}
		if !a.Sendable() {
			return nil, fail(http.StatusConflict, errBusy.Error())
		}
		if !valid(q.Value) {
			return nil, fail(http.StatusBadRequest, "bad value")
		}
		// It types /model or /effort into the pane: like any command, an
		// agent may do that only to its own chat.
		if s.bearer(r) && !callerIsAgent(r, a) {
			logAction(r, "refused "+what+" change", q.Key, q.Value)
			return nil, fail(http.StatusForbidden, "agents may change the model or effort only of their own chat")
		}
		logAction(r, "set "+what, q.Key, q.Value)
		defer s.engine.Poke()
		if err := s.engine.withQueueHeld(q.Key, func() error { return set(a, q.Value) }); err != nil {
			return ok(err)
		}
		s.recordChatSetting(a, q.Key, what, q.Value)
		return ok(nil)
	}
}

func (s *Server) recordChatSetting(a agents.Agent, key, what, value string) {
	if a.Agent == "agy" {
		if text, err := agents.Capture(a); err == nil {
			if f := screen.ParseAgyFooter(text); f.Model != "" {
				s.engine.SetChoice(key, f.Model, f.Effort, true)
				s.engine.setModeIfNotBypass(key, f.Mode)
				return
			}
		}
	}
	switch what {
	case "model":
		s.engine.SetModel(key, value)
	case "effort":
		s.engine.SetEffort(key, value)
	}
}

// modelID is a model id or alias as the CLIs name them (claude-sonnet-5-5,
// grok-4.7, opus[1m]). Grok's is typed after /model, so nothing else passes.
var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]{0,63}$`)

func validModel(v string) bool  { return modelID.MatchString(v) }
func validEffort(v string) bool { return projects.Efforts[v] }

// mode presses shift+tab until Claude Code's footer shows the mode. Modes are
// the person's to choose, and bypass goes through its confirmed flow.
func (s *Server) mode(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, modesAppOnly)
	}
	if isACPKey(q.Key) {
		return s.modeACP(r, q)
	}
	if q.Value == bypassMode {
		return s.bypass(r, q)
	}
	a, err := s.agent(q.Key)
	if err != nil {
		return nil, err
	}
	if a.Agent == "grok" {
		if q.Value != "plan" || !a.Sendable() {
			return nil, fail(http.StatusConflict, "Grok can only toggle plan mode, at its prompt")
		}
		return ok(s.engine.sendDirect(q.Key, a, "/plan", commandWait))
	}
	mode, err := agents.SetMode(a, q.Value)
	s.engine.SetMode(q.Key, mode)
	if err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	return map[string]any{"mode": mode}, nil
}

func (s *Server) archive(_ *http.Request, q request) (any, error) {
	if q.Stop {
		if isACPKey(q.Key) {
			if m := s.engine.acpManager(); m != nil {
				if err := m.Stop(q.Key); err != nil && !errors.Is(err, acp.ErrNotFound) {
					return nil, err
				}
			}
		} else if isAgentKey(q.Key) {
			if a, err := s.agent(q.Key); err == nil {
				if err := agents.Stop(a); err != nil {
					return nil, err
				}
			}
		}
	}
	defer s.engine.Poke()
	return ok(s.engine.ToggleArchive(q.Key))
}

func (s *Server) stop(_ *http.Request, q request) (any, error) {
	if isACPKey(q.Key) {
		return s.stopACP(q.Key)
	}
	a, err := s.agent(q.Key)
	if err != nil {
		return nil, err
	}
	defer s.engine.Poke()
	return ok(agents.Stop(a))
}

func (s *Server) focus(_ *http.Request, q request) (any, error) {
	a, err := s.agent(q.Key)
	if err != nil {
		return nil, err
	}
	shown, err := agents.Focus(a)
	if q.Activate {
		// From the Mac app, bring Rex itself to the front too.
		if aerr := exec.Command("/usr/bin/open", "-a", "Rex").Run(); aerr != nil && err == nil {
			err = aerr
		}
	}
	return map[string]any{"shown": shown}, err
}

func (s *Server) newAgent(r *http.Request, q request) (any, error) {
	if q.Transport != "" && q.Transport != "rex" && q.Transport != "acp" {
		return nil, fail(http.StatusBadRequest, "transport must be rex or acp")
	}
	if q.Transport == "acp" {
		if m := s.engine.acpManager(); m == nil || !m.Supports(q.Agent) {
			return nil, fail(http.StatusBadRequest, "agent does not support ACP: "+q.Agent)
		}
	} else if !newAgents[q.Agent] {
		return nil, fail(http.StatusBadRequest, "agent must be claude, grok or agy")
	}
	if q.Bypass && (q.Confirm != bypassConfirm || s.bearer(r)) {
		return nil, fail(http.StatusForbidden, "bypass mode starts only from the Agent Desk app, confirmed")
	}
	dir, err := insideHome(q.Dir)
	if err != nil {
		return nil, fail(http.StatusBadRequest, err.Error())
	}
	wtBranch := ""
	if q.Worktree {
		label := strings.TrimSpace(q.Label)
		if label == "" {
			label = q.Agent
		}
		wt, err := worktree.Create(dir, label)
		if err != nil {
			return nil, fail(http.StatusBadRequest, err.Error())
		}
		dir, wtBranch = wt.Path, wt.Branch
	}
	if q.Transport == "acp" {
		return s.newACP(r, q, dir, wtBranch)
	}
	return s.newRexAgent(q, dir, wtBranch)
}

func (s *Server) newRexAgent(q request, dir, wtBranch string) (any, error) {
	defer s.engine.Poke()
	var err error
	if q.Bypass {
		_, err = agents.Launch(filepath.Base(dir), q.Agent, dir, newArgv(q.Agent, true))
	} else {
		err = agents.Open(dir, q.Agent, "")
	}
	if err != nil {
		if wtBranch != "" {
			_ = worktree.Remove(dir)
		}
		return nil, fail(http.StatusConflict, err.Error())
	}
	if wtBranch != "" {
		return map[string]any{"ok": true, "worktree": wtBranch}, nil
	}
	return map[string]bool{"ok": true}, nil
}

func ok(err error) (any, error) {
	if err != nil {
		return nil, fail(http.StatusConflict, err.Error())
	}
	return map[string]bool{"ok": true}, nil
}
