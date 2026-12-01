package server

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"agentdesk/internal/doctor"
)

// The doctor needs the source tree to investigate and patch. It is found, in
// order, at AGENTDESK_REPO, from where this engine was built (a source
// checkout's bin/), or in ~/.config/agentdesk/repo (a file holding the path).
// Without one, errors are still recorded but nothing is investigated.
func repoDir() string {
	if r := os.Getenv("AGENTDESK_REPO"); r != "" {
		return r
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			if dir := filepath.Dir(filepath.Dir(real)); fileExists(filepath.Join(dir, "go.mod")) {
				return dir
			}
		}
	}
	h, _ := os.UserHomeDir()
	if data, err := os.ReadFile(filepath.Join(h, ".config", "agentdesk", "repo")); err == nil {
		return strings.TrimSpace(string(data))
	}
	return ""
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// buildID names this engine build, so the page's error reports from an older
// build can be told apart and dropped.
func buildID() string {
	exe, err := os.Executable()
	if err != nil {
		return "unknown"
	}
	st, err := os.Stat(exe)
	if err != nil {
		return "unknown"
	}
	return fmt.Sprintf("%x-%x", st.ModTime().Unix(), st.Size())
}

func newDoctor() *doctor.Doctor {
	repo := repoDir()
	if repo == "" || !fileExists(filepath.Join(repo, "go.mod")) {
		repo = "" // no source tree: errors are still recorded, nothing is investigated
	}
	return doctor.New(StateDir(), repo, buildID())
}

// reportError records an error the page saw. Only the app may report: agents
// hold the bearer token, and error text reaches the investigator.
func (s *Server) reportError(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "errors are reported only by the Agent Desk app")
	}
	if q.Message == "" {
		return nil, fail(http.StatusBadRequest, "no error to report")
	}
	sig, investigating := s.engine.doctor.Record(doctor.Report{Source: "page", Message: q.Message, Stack: q.Stack,
		Route: q.Route, Detail: q.Detail, Build: q.Build})
	return map[string]any{"id": sig, "investigating": investigating}, nil
}

func (s *Server) listFixes(_ *http.Request, _ request) (any, error) {
	fixes := s.engine.doctor.Fixes()
	if fixes == nil {
		fixes = []doctor.Fix{}
	}
	return map[string]any{"fixes": fixes, "enabled": s.engine.doctor.IsEnabled()}, nil
}

func (s *Server) fixPatch(r *http.Request, _ request) (any, error) {
	p, err := s.engine.doctor.Patch(r.URL.Query().Get("id"))
	if err != nil {
		return nil, fail(http.StatusNotFound, "no such fix")
	}
	return map[string]string{"patch": p}, nil
}

// fixAction applies, undoes or dismisses a fix; only from the app.
func (s *Server) fixAction(act func(*doctor.Doctor, string) error) func(*http.Request, request) (any, error) {
	return func(r *http.Request, q request) (any, error) {
		if s.bearer(r) {
			return nil, fail(http.StatusForbidden, "fixes are applied only from the Agent Desk app")
		}
		logAction(r, "fix action", q.ID, r.URL.Path)
		return ok(act(s.engine.doctor, q.ID))
	}
}

func (s *Server) setDoctor(r *http.Request, q request) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, "the doctor is switched only from the Agent Desk app")
	}
	return ok(s.engine.doctor.SetEnabled(q.Enabled))
}

func (s *Server) doctorRoutes() map[string]func(*http.Request, request) (any, error) {
	return map[string]func(*http.Request, request) (any, error){
		"POST /api/errors":         s.reportError,
		"GET /api/fixes":           s.listFixes,
		"GET /api/fixes/patch":     s.fixPatch,
		"POST /api/fixes/apply":    s.fixAction((*doctor.Doctor).Apply),
		"POST /api/fixes/rollback": s.fixAction((*doctor.Doctor).Rollback),
		"POST /api/fixes/dismiss":  s.fixAction((*doctor.Doctor).Dismiss),
		"POST /api/doctor":         s.setDoctor,
	}
}
