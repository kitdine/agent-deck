#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 1 ]]; then
  echo "usage: check-macos-widget-intents.sh <app-path>" >&2
  exit 2
fi

# WidgetKit's serialized configuration identifies the containing app. Both
# executable bundles must advertise the same configuration intent identifiers.
widget="$1/Contents/PlugIns/AgentDeckWidget.appex"
actions=Contents/Resources/Metadata.appintents/extract.actionsdata
for role in host widget; do
  bundle=$1
  if [[ $role == widget ]]; then
    bundle=$widget
  fi
  metadata="$bundle/$actions"
  for intent in ClientPeriodWidgetIntent ClientWidgetIntent QuotaWidgetIntent ClientComparisonWidgetIntent; do
    identifier=$(/usr/bin/plutil -extract "actions.$intent.identifier" raw -o - "$metadata" 2>/dev/null) || {
      echo "$role: missing Widget configuration intent $intent" >&2
      exit 1
    }
    if [[ $identifier != "$intent" ]]; then
      echo "$role: unexpected Widget configuration identifier for $intent" >&2
      exit 1
    fi
  done
  if ! /usr/bin/plutil -convert json -o - "$metadata" 2>/dev/null | jq -e '
    def values:
      ["codex", "claude", "antigravity"];
    def titles:
      ["Codex", "Claude", "Antigravity"];
    def parameter_metadata($key):
      .typeSpecificMetadata as $entries
      | ($entries | index($key)) as $index
      | if $index == null then null else $entries[$index + 1] end;
    def quota_parameter($name; $enum; $default; $title):
      [.actions.QuotaWidgetIntent.parameters[] | select(.name == $name)] as $parameters
      | ($parameters | length == 1) and ($parameters[0] |
        .valueType.linkEnumeration.wrapper.identifier == $enum and
        .isOptional == true and .title.key == $title and
        (parameter_metadata("LNValueTypeSpecificMetadataKeyDefaultValue").string.wrapper == $default) and
        (parameter_metadata("LNValueTypeMetadataKeyLinkEnumerationSupportedValues")
          | [.array.elements[].string.wrapper] == values));
    def quota_enum($type):
      [.enums[] | select(.identifier == $type)] as $enums
      | ($enums | length > 0) and all($enums[];
        [.cases[].identifier] == values and [.cases[].displayRepresentation.title.key] == titles);
    def comparison_period:
      (.actions.ClientComparisonWidgetIntent.systemProtocols
        | index("com.apple.link.systemProtocol.WidgetConfiguration") != null) and
      (.actions.ClientComparisonWidgetIntent.parameters | length == 1) and
      (.actions.ClientComparisonWidgetIntent.parameters[0] |
        .name == "period" and .title.key == "Period" and .isOptional == false and
        .valueType.linkEnumeration.wrapper.identifier == "WidgetPeriod" and
        parameter_metadata("LNValueTypeSpecificMetadataKeyDefaultValue").string.wrapper == "today");
    quota_parameter("client"; "QuotaWidgetClient"; "codex"; "Client") and
    quota_parameter("secondClient"; "QuotaWidgetSecondaryClient"; "claude"; "Second client") and
    quota_enum("QuotaWidgetClient") and quota_enum("QuotaWidgetSecondaryClient") and
    comparison_period and
    ([.enums[] | select(.identifier == "WidgetPeriod")] as $periods |
      ($periods | length > 0) and all($periods[];
        [.cases[].identifier] == ["today", "7d", "30d"] and
        [.cases[].displayRepresentation.title.key] == ["Today", "7 days", "30 days"]))
  ' >/dev/null 2>&1; then
    echo "$role: unexpected Quota or client comparison configuration metadata" >&2
    exit 1
  fi
done

# Keep the additional sample collection out of local and release checks.
if [[ ${GITHUB_ACTIONS:-} != true || ${GITHUB_EVENT_NAME:-} != pull_request ]]; then
  exit 0
fi

# Inspect the original bytes only after both validations. Conversion to JSON
# loses the container format and can change the numeric type of a version.
if ! python3 -I -S -B - "$1" "$widget" "$actions" 2>/dev/null <<'PY'
import json
from pathlib import Path
import plistlib
import sys


def structure(root):
    # Count values including the root (depth zero), never keys. A binary plist
    # can share or cycle containers; omit tree statistics in that case.
    stack = [(root, 0)]
    seen = set()
    nodes = depth = 0
    while stack:
        value, level = stack.pop()
        nodes += 1
        depth = max(depth, level)
        if isinstance(value, (dict, list)):
            if id(value) in seen:
                return {}
            seen.add(id(value))
            children = value.values() if isinstance(value, dict) else value
            stack.extend((child, level + 1) for child in children)
    return {"nodes": nodes, "depth": depth}


def measure(role, kind, path):
    data = path.read_bytes()
    row = {"role": role, "kind": kind, "bytes": len(data), "format": "unknown"}
    try:
        value = json.loads(data)
        row["format"] = "json"
    except (ValueError, RecursionError):
        try:
            value = plistlib.loads(data)
        except Exception:
            return row
        row["format"] = "binary_plist" if data.startswith(b"bplist00") else "xml_plist"
    row.update(structure(value))
    if kind == "actions" and isinstance(value, dict):
        version = value.get("formatVersion", value.get("version"))
        if type(version) is int and 0 <= version <= 2**31 - 1:
            row["format_version"] = version
    return row


rows = []
for role, bundle in (("host", sys.argv[1]), ("widget", sys.argv[2])):
    for kind, relative in (("info", "Contents/Info.plist"), ("actions", sys.argv[3])):
        rows.append(measure(role, kind, Path(bundle) / relative))
print("\n".join(json.dumps(row, separators=(",", ":")) for row in rows))
PY
then
  echo "unable to measure Widget build metadata" >&2
  exit 1
fi
