#!/usr/bin/env bash
set -euo pipefail
umask 077

scripts=$(cd "$(dirname "$0")" && pwd -P)
root=$(mktemp -d /private/tmp/agentdeck-registration.XXXXXX)
trap 'rm -rf "$root"' EXIT
app="$root/Debug Copy.app"
extension="$app/Contents/PlugIns/AgentDeckWidget.appex"
mkdir -p "$extension/Contents"
cat >"$extension/Contents/Info.plist" <<'PLIST'
<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>test.widget</string></dict></plist>
PLIST
export AGENTDECK_PLUGINKIT="$root/pluginkit"
cat >"$AGENTDECK_PLUGINKIT" <<'STUB'
#!/bin/bash
[[ $* == "-m -A -D -vv -i test.widget" ]] || exit 2
cat "$0.list"
exit "${STUB_EXIT:-0}"
STUB
chmod 700 "$AGENTDECK_PLUGINKIT"

check_status() {
  local expected=$1 outcome=0
  shift
  bash "$scripts/check-macos-widget-registration.sh" "$@" "$app" >"$root/log" 2>&1 || outcome=$?
  if [[ $outcome != "$expected" ]]; then
    cat "$AGENTDECK_PLUGINKIT.list" "$root/log" >&2
    echo "expected $expected, got $outcome ($*)" >&2
    exit 1
  fi
}
check_list() {
  printf '%s\n' "$3" >"$AGENTDECK_PLUGINKIT.list"
  check_status "$1" --before-registration
  check_status "$2"
}
candidate="  Path = $extension"
other="  Path = $root/Other.appex"
check_list 0 1 ""
check_list 0 1 "(0 plug-ins)"
check_list 0 0 "$candidate"
check_list 1 1 "$other"
check_list 1 1 "$candidate"$'\n'"$other"
check_list 0 1 "$candidate"$'\n'"$candidate"
check_list 1 1 "unrecognized output"
check_list 1 0 "$candidate"$'\n'"  Path=unknown"
STUB_EXIT=3 check_list 3 3 ""
echo "Widget registration checks passed (stub only)"
