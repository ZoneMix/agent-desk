package server

import (
	"agentdesk/internal/transcript"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Images you attach (pasted screenshots, browser snapshots) are saved here,
// and the message tells the agent the file's path so it can look at it.
const (
	maxUpload   = 15 << 20
	uploadsKeep = 14 * 24 * time.Hour
)

var (
	uploadTypes = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}
	uploadName  = regexp.MustCompile(`^[0-9a-f]{16}\.(png|jpg|gif|webp)$`)
)

func uploadsDir() string { return filepath.Join(StateDir(), "uploads") }

// upload saves one image from the request body; the type is sniffed from
// the bytes, not trusted from the header.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST an image"})
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxUpload+1))
	if err != nil || len(data) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "no image received"})
		return
	}
	if len(data) > maxUpload {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "images must be under 15 MB"})
		return
	}
	ext, ok := uploadTypes[http.DetectContentType(data)]
	if !ok {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "only PNG, JPEG, GIF and WebP images"})
		return
	}
	if err := os.MkdirAll(uploadsDir(), 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	buf := make([]byte, 8)
	_, _ = rand.Read(buf) // crypto/rand does not fail on macOS
	name := hex.EncodeToString(buf) + ext
	path := filepath.Join(uploadsDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "path": path})
}

// uploaded serves a saved image back, for thumbnails in the chat.
func (s *Server) uploaded(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/uploads/")
	if r.Method != http.MethodGet || !uploadName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	headers(w)
	http.ServeFile(w, r, filepath.Join(uploadsDir(), name))
}

// pruneUploads removes images older than two weeks.
func pruneUploads() {
	pruneOld(transcript.ToolImageDir(), transcript.ImageName.MatchString)
	entries, err := os.ReadDir(uploadsDir())
	if err != nil {
		return // no uploads yet
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && uploadName.MatchString(e.Name()) && time.Since(info.ModTime()) > uploadsKeep {
			_ = os.Remove(filepath.Join(uploadsDir(), e.Name())) // an old image left behind only takes space
		}
	}
}

// toolImage serves an image a tool returned (see transcript.ToolImageDir).
func (s *Server) toolImage(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/toolimages/")
	if r.Method != http.MethodGet || !transcript.ImageName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	headers(w)
	http.ServeFile(w, r, filepath.Join(transcript.ToolImageDir(), name))
}

// pruneOld removes files older than uploadsKeep whose names match.
func pruneOld(dir string, match func(string) bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return // nothing saved yet
	}
	for _, e := range entries {
		if info, err := e.Info(); err == nil && match(e.Name()) && time.Since(info.ModTime()) > uploadsKeep {
			_ = os.Remove(filepath.Join(dir, e.Name())) // an old image left behind only takes space; it is re-saved if a transcript needs it
		}
	}
}
