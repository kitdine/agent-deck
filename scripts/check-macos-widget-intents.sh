#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 1 ]]; then
  echo "usage: check-macos-widget-intents.sh <app-path>" >&2
  exit 2
fi

# WidgetKit's serialized configuration identifies the containing app. Both
# executable bundles must advertise the same configuration intent identifiers.
for bundle in "$1" "$1/Contents/PlugIns/AgentDeckWidget.appex"; do
  metadata="$bundle/Contents/Resources/Metadata.appintents/extract.actionsdata"
  for intent in ClientPeriodWidgetIntent ClientWidgetIntent QuotaWidgetIntent ClientComparisonWidgetIntent; do
    identifier=$(/usr/bin/plutil -extract "actions.$intent.identifier" raw -o - "$metadata" 2>/dev/null) || {
      echo "missing Widget configuration intent $intent in $bundle" >&2
      exit 1
    }
    [[ $identifier == "$intent" ]] || exit 1
  done
  if ! /usr/bin/plutil -convert json -o - "$metadata" | jq -e '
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
  ' >/dev/null; then
    echo "unexpected Quota or client comparison configuration metadata in $bundle" >&2
    exit 1
  fi
  printf '%s\n' "Quota metadata verified in $bundle (Codex, Claude, Antigravity for each slot)"
  printf '%s\n' "Client comparison metadata verified in $bundle (today default, 7d, 30d)"
done
