# Agent Desk

One local control center for Claude Code, Codex, Antigravity (`agy`), and Grok agents running in Rex, three ways:

| | Open with | What it is |
|---|---|---|
| Mac app | ctrl+s then d, or `~/Applications/Agent Desk.app` | A native window (Swift + WebKit) |
| GUI in a Rex tab | ctrl+s then shift+d, or `agentdesk-gui` | The same interface, drawn in a Rex pane by terminal-browser |
| Terminal UI | ctrl+s then t, or `agentdesk-tui` | A text interface in a Rex tab (Bubble Tea) |

The Mac app and the Rex-tab GUI share one interface and one local engine (`agentdesk-server`); the terminal UI shares the engine's Go packages, and `adesk` manages project threads and request queues from the CLI.

## Prerequisites

- Go (see `go.mod`)
- Rex CLI running in kitty terminal
- Node.js (for running web UI tests)
- Optional on macOS: Xcode Command Line Tools (`swiftc`) for building `Agent Desk.app`

## Quick start and build

```bash
git clone https://github.com/ZoneMix/agent-desk.git
cd agent-desk
go build -o bin/agentdesk-server ./cmd/agentdesk-server
go build -o bin/agentdesk-tui ./cmd/agentdesk-tui
go build -o bin/adesk ./cmd/adesk
```

On macOS, build the native app shell:

```bash
sh mac/build.sh
```

Link or install `bin/agentdesk-server`, `bin/agentdesk-tui`, `bin/adesk`, and the scripts under `scripts/` (`agentdesk`, `agentdesk-gui`, `agentdesk-hook`) onto your `PATH` (for example `~/.local/bin/`), wire `agentdesk-hook` into your coding agents' lifecycle hooks, and load the Rex Lua bindings from `rex/agentdesk/`.

Verify the full test and hygiene suite locally:

```bash
sh scripts/check.sh
```

## The interface (Mac app and Rex tab)

- **Sidebar:** Front Desk, Needs you (with the question waiting), Working, Recent, Claude Desktop sessions, and an archived count. Hover a row for its menu: open beside, show in Rex, archive (with or without stopping the agent), stop.
- **Chat header:** title, then model, effort, and permission-mode dropdowns, the status pill, and a menu (show in Rex, terminal, open beside, archive).
- **Message box:** the same dropdowns along its bottom, a + menu for skills and commands (or type `/`), and send. While the agent works, Enter queues the message; the engine sends it when the agent is free, even with the app closed. Queued messages show one per line under a count; each can be sent now or removed, Combine merges them into one, and a click on one (or Up in the empty box) takes it back into the box to edit, after anything typed.
- **Questions and permission prompts** appear as cards; click an option or press 1 to 9. "Show terminal" shows the agent's screen.
- **Keys:** cmd+k (or ctrl+k) go to anything, cmd+n new session, esc stops a working agent, shift+tab cycles permission mode, alt-click opens beside.

## The engine and security model

`agentdesk-server` listens on `127.0.0.1:47321` only.

- **Live:** follows `rex events --json` (agent and pane events only) and watches the agent registry and transcript files.
- **State:** built from `agentdesk list` (written by `agentdesk-hook` on every agent turn and checked against Rex) plus agent transcripts.
- **Writes:** sends, keys, and stops go through the `agentdesk` CLI, which only types into a pane whose agent is at its prompt and allows a restricted key set.
- **Access:** every route requires the session cookie or the token in `~/.local/state/agentdesk/ui-token` (mode `600`). The `Host` header must match this server, and writes must come from its own origin. Agent text is rendered strictly as text under a strict Content Security Policy (no `innerHTML`).
- **Agent isolation:** agents hold the token, so over it they cannot answer prompts, switch modes, or type text starting with `/` or `!` into any chat except their own (verified from the calling process).
- **Model and effort:** changes from Agent Desk apply to that chat only. Claude chats use the `/model` picker's session-only choice; for Grok, `~/.grok/config.toml` is restored byte for byte after the switch.
- **Queue and drafts:** each chat's queued messages live in `~/.local/state/agentdesk/queue.json` (mode `600`, backup in `queue.json.bak`) with an append-only `queue.log` (`queue.log.1` rotation). Unsent drafts and image chips live in `drafts.json`. Messages dispatch one at a time after the agent picks up the previous one.

Commands: `agentdesk-server serve | ensure | url | token | stop`
Log: `~/.local/state/agentdesk/server.log`

## Documentation

- Human guide index: [docs/README.md](docs/README.md)
- Agent guide and architecture: [AGENTS.md](AGENTS.md) and [docs/agents/architecture.md](docs/agents/architecture.md)
- Code and UI review standards: [CODING_STANDARDS.md](CODING_STANDARDS.md)
- Third-party notices and license: [NOTICE](NOTICE) and [LICENSE](LICENSE)
