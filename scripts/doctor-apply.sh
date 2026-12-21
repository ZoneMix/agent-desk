#!/bin/sh
# Applies or undoes one Agent Desk doctor fix, then rebuilds and relaunches.
#   doctor-apply.sh apply FIX_DIR REPO
#   doctor-apply.sh rollback FIX_DIR REPO
# Runs detached from the engine, because the rebuild stops the engine. Any
# failure restores the files the fix touched and records why in fix.json.
set -u
PATH="$HOME/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:$PATH"
mode=$1
fix=$2
repo=$3
lessons="$(dirname "$(dirname "$fix")")/lessons.md"

status() {
  tmp="$fix/fix.json.tmp"
  if jq --arg s "$1" --arg r "${2:-}" '.status = $s | .reason = $r' "$fix/fix.json" >"$tmp"; then
    mv "$tmp" "$fix/fix.json"
  else
    echo "could not record status $1" >&2
  fi
}

restore() {
  (cd "$repo" && tar -xf "$fix/backup.tar") || echo "restoring the backup failed" >&2
  while read -r f; do
    [ -n "$f" ] && rm -f "$repo/$f"
  done <"$fix/new-files"
}

relaunch() {
  [ "${DOCTOR_NO_RELAUNCH:-}" = 1 ] && return 0 # tests apply and undo without rebuilding the real app
  (cd "$repo" && sh mac/build.sh) || { echo "rebuild failed" >&2; return 1; }
  agentdesk-server ensure >/dev/null || echo "engine start failed" >&2
  osascript -e 'quit app "Agent Desk"' >/dev/null 2>&1
  sleep 2
  open "$HOME/Applications/Agent Desk.app" || echo "reopening the app failed" >&2
}

files=$(grep -E '^\+\+\+ work/' "$fix/fix.patch" | sed -E 's#^\+\+\+ work/([^[:space:]]+).*#\1#')
cd "$repo" || { status failed "the source folder is missing"; exit 1; }

case $mode in
apply)
  if ! patch -p1 --dry-run -s -i "$fix/fix.patch" >/dev/null; then
    status stale "the code changed since this fix was made"
    exit 1
  fi
  : >"$fix/new-files"
  existing=""
  for f in $files; do
    if [ -e "$f" ]; then existing="$existing $f"; else echo "$f" >>"$fix/new-files"; fi
  done
  if [ -n "$existing" ]; then
    # shellcheck disable=SC2086 # the file list is meant to split into arguments
    tar -cf "$fix/backup.tar" $existing || { status failed "could not back up the files it changes"; exit 1; }
  else
    tar -cf "$fix/backup.tar" -T /dev/null # only new files: an empty backup
  fi
  if ! patch -p1 -s -i "$fix/fix.patch"; then
    restore
    status failed "the patch failed to apply"
    exit 1
  fi
  if ! (go vet ./... && go test ./... && go build ./... && node --test internal/server/webtest/*.test.*); then
    restore
    status failed "the checks failed after applying, so it was undone"
    exit 1
  fi
  status applied ""
  jq -r '.summary' "$fix/fix.json" | grep -E '^LESSON:' >>"$lessons" || true # a fix without a lesson line is fine
  relaunch
  ;;
rollback)
  restore
  status rolled_back ""
  relaunch
  ;;
*)
  echo "usage: doctor-apply.sh apply|rollback FIX_DIR REPO" >&2
  exit 2
  ;;
esac
