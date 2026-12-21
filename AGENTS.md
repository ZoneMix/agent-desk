# Agent Desk

Local engine (`agentdesk-server`), web/Mac UI (`internal/server/web`, `mac/`), terminal UI (`internal/ui`), Rex Lua scripts (`rex/agentdesk/`), and CLIs (`cmd/adesk`, `scripts/agentdesk*`).

## Layout

- `cmd/agentdesk-server`: local HTTP + SSE engine on `127.0.0.1:47321`
- `cmd/agentdesk-tui`: Bubble Tea terminal UI (`internal/ui/`)
- `cmd/adesk`: project thread and request tracker CLI
- `internal/server/`: HTTP routes, SSE engine, queue/drafts, projects, request tracker, embedded `web/` + `webtest/`
- `internal/agents/`: Rex pane discovery, sends, keys, model/effort switching
- `internal/transcript/`, `internal/screen/`, `internal/rexstream/`: transcript parsing, terminal screen parsing, streaming Rex client
- `internal/todos/`, `internal/projects/`, `internal/doctor/`, `internal/store/`: domain stores
- `mac/`: Swift + WKWebView Mac shell (`~/Applications/Agent Desk.app`)
- `rex/agentdesk/`, `scripts/`: Rex Lua actions/CLI and shell hooks

## Build and checks

Run `sh scripts/check.sh` before committing. It runs:

- `go vet ./...`
- `go test -race -timeout 30s ./...`
- `go build ./...`
- `node --test internal/server/webtest/*.test.*`
- `swiftc -typecheck` on `mac/*.swift` (macOS)
- Mechanical checks (open-source path leaks, `innerHTML` in web JS)

Build binaries:

- `go build -o bin/agentdesk-server ./cmd/agentdesk-server`
- `go build -o bin/agentdesk-tui ./cmd/agentdesk-tui`
- `go build -o bin/adesk ./cmd/adesk`
- `sh mac/build.sh`

## Conventions

- Review standards live in `CODING_STANDARDS.md` (read during review and UI/API work).
- Open-source repo: never commit personal names, usernames, emails, hostnames, client names, or absolute personal paths. Put machine-specific config in `~/.config/agentdesk/` or `~/.local/state/agentdesk/`.
- Commits use `<type>: <description>` with specific files staged and no AI co-author or session trailers.
- Never relaunch or reload the running Mac app, GUI tab, or TUI without asking the user first.
- Close throwaway Rex panes/sessions created during manual testing when done.

## Agent skills

### Issue tracker

Local markdown under `.scratch/<feature>/`. See `docs/agents/issue-tracker.md`.

### Domain docs

Single-context (`GLOSSARY.md` and `docs/adr/` at the repo root). See `docs/agents/domain.md`.
