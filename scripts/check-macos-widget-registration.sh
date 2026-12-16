#!/usr/bin/env bash
set -euo pipefail

before=0
if [[ ${1:-} == --before-registration ]]; then
  before=1
  shift
fi
if [[ $# != 1 || $1 == -* ]]; then
  echo "usage: check-macos-widget-registration.sh [--before-registration] <installed-app-path>" >&2
  exit 2
fi

extension="$1/Contents/PlugIns/AgentDeckWidget.appex"
[[ -d $extension ]] || { echo "installed Widget extension is missing: $extension" >&2; exit 1; }
identifier=$(/usr/bin/plutil -extract CFBundleIdentifier raw -o - "$extension/Contents/Info.plist")
[[ -n $identifier ]] || exit 1
registration=$("${AGENTDECK_PLUGINKIT:-/usr/bin/pluginkit}" -m -A -D -vv -i "$identifier")
if ! awk -v expected="$extension" -v before="$before" '
  /[^[:space:]]/ && !/^[[:space:]]*[(]?0 plug-ins?[)]?[.]?[[:space:]]*$/ { nonempty=1 }
  /^[[:space:]]*Path[[:space:]]*=/ && !/^[[:space:]]*Path = / { malformed=1 }
  /^[[:space:]]*Path = / {
    path = $0
    sub(/^[[:space:]]*Path = /, "", path)
    paths++
    if (path == expected) matches++
  }
  END {
    if (before) exit (malformed || (paths ? paths != matches : nonempty))
    exit !(paths == 1 && matches == 1)
  }
' <<<"$registration"; then
  if (( before )); then
    echo "Unexpected Widget registration. Resolve it before registering $extension" >&2
  else
    echo "Widget must have exactly one registration at $extension" >&2
  fi
  printf '%s\n' "$registration" >&2
  exit 1
fi
