#!/bin/sh
# Build "Agent Desk.app" into ~/Applications: the Swift window plus the Go
# engine (agentdesk-server) inside it, signed ad hoc for this Mac.
set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)
APP="$HOME/Applications/Agent Desk.app"
BUILD="$ROOT/bin"

mkdir -p "$BUILD"
(cd "$ROOT" && go build -o "$BUILD/agentdesk-server" ./cmd/agentdesk-server)
swiftc -O -o "$BUILD/AgentDesk" "$ROOT/mac/AgentDesk.swift" "$ROOT/mac/Diagnostics.swift" "$ROOT/mac/Notifications.swift" "$ROOT/mac/Browser.swift" "$ROOT/mac/BrowserGlue.swift" "$ROOT/mac/Picker.swift" -framework AppKit -framework WebKit -framework UserNotifications

# A running engine would keep serving the old page; stop it (the app or
# `agentdesk-server ensure` starts the new one).
"$BUILD/agentdesk-server" stop 2>/dev/null || true

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
cp "$BUILD/AgentDesk" "$APP/Contents/MacOS/Agent Desk"
cp "$BUILD/agentdesk-server" "$APP/Contents/Resources/agentdesk-server"
cp "$ROOT/mac/Info.plist" "$APP/Contents/Info.plist"
codesign --force --deep --sign - "$APP" >/dev/null
echo "Built $APP"
