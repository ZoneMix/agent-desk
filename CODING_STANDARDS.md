# Coding Standards

Judgement-call standards for implementation and review. Mechanical checks live in `scripts/check.sh`.

## Architecture

- Prefer deep modules: small interfaces hiding concurrency, locking, and storage details behind clear seams.
- Keep `Engine` and `Server` domain state lock-owning: never pass raw mutable pointers (`*Project`, `*Thread`) across goroutine boundaries without snapshotting under the lock.
- Close tickers, observers, and event listeners on teardown (`defer ticker.Stop()`, `destroy()` in JS).
- Keep one source of truth for model, effort, and permission-mode catalogs across Go and JS (`internal/projects/store.go`, `internal/ui/menu.go`, `internal/server/web/choices.js`).
- Keep unit tests hermetic: never let tests hit a live `agentdesk-server` or real `$HOME` state (use `t.TempDir()`, `t.Setenv("HOME", ...)`, and `AGENTDESK_TODOS=off` for hook tests).

## Security

- Preserve the browser boundary: loopback bind (`127.0.0.1`), `Host` check, `Origin` check on browser cookie writes, strict CSP (`default-src 'none'`), and `ui-token` authentication.
- Never parse agent output as HTML: build DOM nodes with `h()` / `textContent`, never `innerHTML`, and link only `http:` / `https:`.
- Bypass permissions mode always requires explicit confirmation (`confirm: "bypass"`).
- Model and effort changes apply to the single chat only, never mutating the user's global CLI defaults.

## Web UI and Mac App

- Motion: use the shared variables in `internal/server/web/styles.css` (`--ease-out`, `--ease-spring`, `--dur-fast`, `--dur`, `--dur-slow`) and `disclose.js` (`smooth()`, `slideFrom()`, `sliding()`). Keep drags instant, honor `prefers-reduced-motion`, disable motion in `.tb`, and hold live redraws while sliding so chats never jump.
- Never let a chat column scroll sideways at any width.
- Never convey state by color alone: pair color with labels, shapes, or icons.
- Swift `WKWebView` code must handle transient cancellations (`NSURLErrorCancelled`) gracefully and recover on `webViewWebContentProcessDidTerminate`.

## Open-source hygiene

- No personal names, usernames, emails, hostnames, client names, or absolute personal home paths anywhere in source, comments, prompts, tests, or docs.
- In agent-facing text, refer to "the person" or "the user", never a proper name.
- No em-dashes in docs, comments, or user-facing prose.
