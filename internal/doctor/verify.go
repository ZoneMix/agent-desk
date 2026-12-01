package doctor

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Files whose changes a person must apply by hand: the security surface.
var protected = map[string]bool{
	"internal/server/server.go": true, "internal/server/bypass.go": true, "internal/server/audit.go": true,
	"internal/server/answertext.go": true, "internal/server/shells.go": true, "internal/server/term.go": true,
	"internal/server/uploads.go": true, "internal/server/palette.go": true, "cmd/agentdesk-server/main.go": true,
	"internal/doctor/journal.go": true, "internal/doctor/investigate.go": true, "internal/doctor/verify.go": true,
	"internal/doctor/apply.go": true, "scripts/doctor-apply.sh": true,
	// Bearer-token refusals, the caller check, and what may be typed into a pane.
	"internal/server/api.go": true, "internal/server/projects_api.go": true, "internal/server/doctor_api.go": true,
	"internal/server/guard.go": true, "internal/server/peer.go": true, "rex/agentdesk/core.lua": true, "scripts/agentdesk": true,
	// Session-only model and effort changes, which keep the person's defaults.
	"internal/agents/session.go": true, "internal/agents/picker.go": true, "internal/agents/pickernav.go": true,
	"internal/agents/grokconfig.go": true, "internal/keyword/keyword.go": true, "internal/screen/picker.go": true,
	"internal/agents/agents.go": true, "internal/agents/term.go": true,
}

// In pane.js, only hunks that touch prompt answering are protected.
var answerCode = regexp.MustCompile(`onKey|/api/answer|/api/key`)
var patchFile = regexp.MustCompile(`(?m)^\+\+\+ work/(\S+)`)

type Fix struct {
	ID      string    `json:"id"`
	Sig     string    `json:"sig"`
	Title   string    `json:"title"`
	Summary string    `json:"summary"`
	Status  string    `json:"status"` // investigating, ready, manual, no_fix, failed, applying, applied, rolling_back, rolled_back, dismissed, stale
	Reason  string    `json:"reason,omitempty"`
	Files   []string  `json:"files,omitempty"`
	Checks  string    `json:"checks,omitempty"`
	Created time.Time `json:"created"`
}

func (f Fix) save(dir string) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return // the fix can't be recorded; the error stays in the journal
	}
	if data, err := json.MarshalIndent(f, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(dir, "fix.json"), data, 0o600) // as above
	}
}

func loadFix(dir string) (Fix, bool) {
	data, err := os.ReadFile(filepath.Join(dir, "fix.json"))
	if err != nil {
		return Fix{}, false
	}
	var f Fix
	return f, json.Unmarshal(data, &f) == nil
}

// verify turns the investigator's edits into a patch, and the engine (not
// the investigator) checks it on a fresh copy of the live code.
func (d *Doctor) verify(f Fix, dir string) {
	patch, _ := runIn(dir, checkTimeout, "diff", "-ruN", "base", "work") // diff exits 1 when files differ
	if strings.TrimSpace(patch) == "" {
		f.Status, f.Reason = "no_fix", "the investigator changed nothing"
		f.save(dir)
		d.finish(f.Sig, "done", f.ID, f.Reason)
		return
	}
	if err := os.WriteFile(filepath.Join(dir, "fix.patch"), []byte(patch), 0o600); err != nil {
		d.fail(f, dir, "could not save the patch: "+err.Error())
		return
	}
	for _, m := range patchFile.FindAllStringSubmatch(patch, -1) {
		f.Files = append(f.Files, m[1])
	}
	sort.Strings(f.Files)
	check := filepath.Join(dir, "check")
	if err := copyTree(d.repo, check); err != nil {
		d.fail(f, dir, "could not copy the code to check the fix: "+err.Error())
		return
	}
	if out, err := runIn(check, checkTimeout, "patch", "-p1", "-i", filepath.Join(dir, "fix.patch")); err != nil {
		f.Checks = out
		d.fail(f, dir, "the patch doesn't apply to the current code")
		return
	}
	out, err := checks(check)
	f.Checks = out
	if err != nil {
		d.fail(f, dir, "the patched code fails its checks: "+err.Error())
		return
	}
	_ = os.RemoveAll(check) // only a scratch copy
	f.Status = "ready"
	if why := protectedChange(f.Files, patch, addedFiles(f.Files, filepath.Join(dir, "base"))); why != "" {
		f.Status, f.Reason = "manual", why
	}
	f.save(dir)
	d.finish(f.Sig, "done", f.ID, "")
}

// addedFiles are the files a patch creates (those missing from base), less
// tests and their data, which never reach the built program.
func addedFiles(files []string, base string) []string {
	var out []string
	for _, f := range files {
		if testOnly(f) {
			continue
		}
		if _, err := os.Stat(filepath.Join(base, f)); errors.Is(err, fs.ErrNotExist) {
			out = append(out, f)
		}
	}
	return out
}

func testOnly(f string) bool {
	return strings.HasSuffix(f, "_test.go") || strings.HasSuffix(f, ".test.mjs") || strings.Contains("/"+f, "/testdata/")
}

// protectedChange says why a fix must be applied by hand, or "". A new file
// counts as protected: in a package with security code it can change that
// code's behaviour (an init function, a method) without touching a listed file.
func protectedChange(files []string, patch string, added []string) string {
	if len(added) > 0 {
		return "it adds " + added[0] + ", and new files are reviewed and applied by hand"
	}
	for _, file := range files {
		if protected[file] || strings.HasPrefix(file, "mac/") {
			return "it changes " + file + ", which a person must review and apply by hand"
		}
	}
	if strings.Contains(patch, "work/internal/server/web/pane.js") && answerCode.MatchString(patch) {
		return "it touches how prompts are answered, which a person must review and apply by hand"
	}
	return ""
}

// Fixes lists proposals, newest first.
func (d *Doctor) Fixes() []Fix {
	dirs, err := filepath.Glob(filepath.Join(d.dir, "fixes", "*"))
	if err != nil {
		return nil
	}
	var out []Fix
	for _, dir := range dirs {
		if f, ok := loadFix(dir); ok {
			f.Checks = "" // long; read the patch from disk when needed
			out = append(out, f)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// Patch returns a fix's diff, for review.
func (d *Doctor) Patch(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", os.ErrNotExist
	}
	data, err := os.ReadFile(filepath.Join(d.fixDir(id), "fix.patch"))
	return string(data), err
}

var validID = regexp.MustCompile(`^\d{8}-\d{6}$`)
