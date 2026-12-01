package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"agentdesk/internal/memory"
)

// Agents hold the bearer token. What they read in a project's settings they
// could read on disk anyway, but changing the instructions every agent
// follows, or the memory every session reads, is the person's to do.
const settingsAppOnly = "project settings and memory are changed only from the Agent Desk app"

// memoryErr gives a memory error the status that fits it.
func memoryErr(err error) error {
	switch {
	case errors.Is(err, memory.ErrNotFound):
		return fail(http.StatusNotFound, err.Error())
	case errors.Is(err, memory.ErrNotFile):
		return fail(http.StatusConflict, err.Error())
	case errors.Is(err, memory.ErrBadName), errors.Is(err, memory.ErrTooBig), errors.Is(err, memory.ErrIndex), errors.Is(err, memory.ErrEmpty):
		return fail(http.StatusBadRequest, err.Error())
	}
	return err
}

func projectKey(id string) string { return "project:" + id }

func (s *Server) projectSettings(r *http.Request, _ projectRequest) (any, error) {
	return s.engine.settingsView(r.URL.Query().Get("project"))
}

func (s *Server) saveProjectSettings(r *http.Request, q projectRequest) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, settingsAppOnly)
	}
	if q.Settings == nil {
		return nil, fail(http.StatusBadRequest, "nothing to change")
	}
	changed, err := s.engine.UpdateSettings(q.Project, *q.Settings)
	logAction(r, "changed project settings", projectKey(q.Project), strings.Join(changed, ",")) // field names, never their text
	if err != nil {
		return nil, err
	}
	return s.engine.settingsView(q.Project)
}

func (s *Server) projectMemory(r *http.Request, _ projectRequest) (any, error) {
	return s.engine.memoryView(r.URL.Query().Get("project"))
}

func (s *Server) memoryFile(r *http.Request, _ projectRequest) (any, error) {
	loc, err := s.engine.memoryDir(r.URL.Query().Get("project"))
	if err != nil {
		return nil, err
	}
	name := r.URL.Query().Get("file")
	text, updated, err := memory.Read(loc.Dir, name)
	if err != nil {
		return nil, memoryErr(err)
	}
	return map[string]any{"file": name, "content": text, "updated": updated.Format(time.RFC3339)}, nil
}

// memoryWrite runs a change to a project's memory folder from the app,
// and logs what it was (the file and size, not the text).
func (s *Server) memoryWrite(r *http.Request, q projectRequest, what string, fn func(dir string) (any, string, error)) (any, error) {
	if s.bearer(r) {
		return nil, fail(http.StatusForbidden, settingsAppOnly)
	}
	loc, err := s.engine.memoryDir(q.Project)
	if err != nil {
		return nil, err
	}
	out, detail, err := fn(loc.Dir)
	if err != nil {
		return nil, memoryErr(err)
	}
	logAction(r, what, projectKey(q.Project), detail)
	return out, nil
}

func (s *Server) saveMemoryFile(r *http.Request, q projectRequest) (any, error) {
	return s.memoryWrite(r, q, "edited memory", func(dir string) (any, string, error) {
		err := memory.Write(dir, q.File, q.Content)
		return map[string]bool{"ok": true}, fmt.Sprintf("%s, %d bytes", q.File, len(q.Content)), err
	})
}

func (s *Server) deleteMemoryFile(r *http.Request, q projectRequest) (any, error) {
	return s.memoryWrite(r, q, "deleted memory", func(dir string) (any, string, error) {
		return map[string]bool{"ok": true}, q.File, memory.Delete(dir, q.File)
	})
}

func (s *Server) addMemoryNote(r *http.Request, q projectRequest) (any, error) {
	return s.memoryWrite(r, q, "added memory", func(dir string) (any, string, error) {
		name, err := memory.AddNote(dir, q.Text, time.Now())
		return map[string]string{"file": name}, fmt.Sprintf("%s, %d bytes", name, len(q.Text)), err
	})
}
