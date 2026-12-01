# Agent Desk Security and Runtime Boundaries (Agent Reference)

- `agentdesk-server` binds strictly to `127.0.0.1:47321` and enforces Host + same-origin + session cookie or `~/.local/state/agentdesk/ui-token` (mode 600). Never print or paste `ui-token`.
- Agent tokens cannot answer permission prompts, switch modes, or type slash (`/`) or shell (`!`) commands into any chat other than their own verified calling process.
- Render all agent text safely as text under strict CSP (`scripts/check.sh` guards against `innerHTML` and open-source path leaks).
- Keep all machine-specific data under `~/.config/agentdesk/` or `~/.local/state/agentdesk/`.
- Never relaunch or reload the running Mac app, GUI tab, or TUI without explicit user approval.
