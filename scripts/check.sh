#!/bin/sh
# Mechanical checks for Agent Desk: Go vet/tests/build, web unit tests,
# Swift typecheck (on macOS), and open-source/CSP hygiene greps.
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT"

echo "==> go vet"
go vet ./...

echo "==> go test (-race)"
go test -race -timeout 30s ./...

echo "==> go build"
go build ./...

echo "==> web tests"
node --test internal/server/webtest/

if [ "$(uname -s)" = "Darwin" ] && command -v swiftc >/dev/null 2>&1; then
  echo "==> swiftc -typecheck"
  swiftc -typecheck mac/AgentDesk.swift mac/Diagnostics.swift mac/Notifications.swift mac/Browser.swift mac/BrowserGlue.swift mac/Picker.swift \
    -framework AppKit -framework WebKit -framework UserNotifications
fi

echo "==> hygiene checks"
if grep -rn '\.innerHTML\b' internal/server/web/; then
  echo "FAIL: innerHTML is forbidden in internal/server/web/ (use CSP-safe DOM helpers)" >&2
  exit 1
fi

# Reject hardcoded personal home paths (allow generic placeholders you/me/someone/user/developer).
if grep -rnE '/Users/[A-Za-z0-9._-]+/' cmd internal mac rex scripts README.md AGENTS.md CODING_STANDARDS.md 2>/dev/null \
  | grep -vE '/Users/(you|me|someone|user|developer)/'; then
  echo "FAIL: hardcoded personal /Users/<name>/ path found in repo" >&2
  exit 1
fi

echo "==> suppression ratchet"
bash scripts/suppression-ratchet.sh

echo "All checks passed."
