#!/usr/bin/env bash
set -euo pipefail

# The part of the Sparkle update acceptance that is safe on any machine: the
# refusal path, the workflow (its structure, its deciding steps against
# stand-ins, and the mutations that check must reject), the acceptance's own
# logic against a simulation (and the mutations its tests must notice), and that
# the UI tests compile. It starts no App,
# replaces nothing, and touches no keychain, authorization policy, or real
# AgentDeck state.
#
#   check-sparkle-update-acceptance.sh                        everything
#   check-sparkle-update-acceptance.sh --workflow-only [yml]  one workflow file
#   ruby scripts/test-sparkle-update-acceptance-workflow.rb [id ...]       workflow mutations only
#   python3 scripts/test-sparkle-update-acceptance-mutations.py [id ...]  judgement mutations only

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
workflow="$root/.github/workflows/sparkle-update-acceptance.yml"
workflow_only=0
if [[ ${1:-} == --workflow-only ]]; then
  workflow_only=1
  workflow=${2:-$workflow}
elif [[ $# -ne 0 ]]; then
  echo "usage: check-sparkle-update-acceptance.sh [--workflow-only [workflow.yml]]" >&2
  exit 2
fi

# The macOS workflow stand-ins use tools from PATH under an empty environment.
# Use macOS's own tools so local shims or wrappers cannot affect the simulation.
workflow_path=/usr/bin:/bin:/usr/sbin:/sbin
PATH="$workflow_path" ruby "$root/scripts/check-sparkle-update-acceptance-workflow.rb" "$workflow"
if (( workflow_only )); then
  exit 0
fi

temporary=$(mktemp -d /private/tmp/agentdeck-update-acceptance-check.XXXXXX)
trap 'rm -rf "$temporary"' EXIT

# The refusal must win before argument parsing, and must leave nothing behind.
entry="$root/scripts/test-sparkle-update-acceptance.sh"
mkdir "$temporary/tmp"
expect_refusal() {
  local status=0
  env -u GITHUB_ACTIONS -u RUNNER_ENVIRONMENT TMPDIR="$temporary/tmp" "${hosted[@]}" bash "$entry" "$@" \
    >"$temporary/refusal" 2>&1 || status=$?
  if [[ $status -ne 3 ]] || ! grep -q '^refused:' "$temporary/refusal"; then
    echo "expected a refusal (exit 3), got $status: $*" >&2
    exit 1
  fi
  if [[ -e $temporary/work || -n $(find "$temporary/tmp" -mindepth 1) ]]; then
    echo "a refused run left files behind: $*" >&2
    exit 1
  fi
}
for environment in "" "GITHUB_ACTIONS=true" "RUNNER_ENVIRONMENT=github-hosted" "GITHUB_ACTIONS=true RUNNER_ENVIRONMENT=self-hosted"; do
  read -r -a pairs <<<"$environment"
  hosted=(AGENTDECK_CHECK=1 ${pairs[@]+"${pairs[@]}"})
  expect_refusal build --work-dir "$temporary/work" --sign-identity placeholder
  expect_refusal run --work-dir "$temporary/work"
  expect_refusal rehearse --work-dir "$temporary/work"
  expect_refusal restore --work-dir "$temporary/work"
  expect_refusal restore-rehearsal --work-dir "$temporary/work"
done
echo "ok - refuses outside a GitHub-hosted runner and leaves nothing behind"

python3 -B - "$root" <<'PY_CHECK'
import sys
from pathlib import Path
root = Path(sys.argv[1])
sys.path.insert(0, str(root / "scripts"))
from sparkle_update_acceptance import background_session_sources
if sources := background_session_sources(root):
    sys.exit("background URLSession invalidates pktap attribution: " + ", ".join(sources))
print("ok - App and Widget sources do not use background URLSession")
PY_CHECK

if grep -nE 'MACOS_(CERTIFICATE|SIGN|NOTARY|KEYCHAIN)|SPARKLE_ED_PRIVATE_KEY|UPDATE_ACCEPTANCE_CERTIFICATE' \
  "$entry" "$root/scripts/sparkle_update_acceptance.py" "$root/scripts/sparkle_rehearsal_probes.py" \
  "$root/scripts/sparkle-rehearsal-authorization.m" "$root/scripts/sparkle-acceptance-log-boundary.c" \
  "$root/scripts/sparkle_acceptance_log.py" "$root"/apps/macos/AgentDeckUpdateAcceptanceTests/*.swift; then
  echo "acceptance scripts must not read a certificate or a production key" >&2
  exit 1
fi

# make test-macos-app runs the AgentDeck scheme, so it must never hold these.
project="$root/apps/macos/AgentDeck.xcodeproj"
schemes="$project/xcshareddata/xcschemes"
if grep -q AgentDeckUpdateAcceptanceTests "$schemes/AgentDeck.xcscheme"; then
  echo "AgentDeckUpdateAcceptanceTests must not be part of the AgentDeck scheme" >&2
  exit 1
fi
grep -q AgentDeckUpdateAcceptanceTests "$schemes/AgentDeckUpdateAcceptance.xcscheme"
echo "ok - the UI tests are outside the AgentDeck scheme"

# The slow checks do not depend on each other. The UI tests are compiled
# only: unsigned products in a private directory cannot be launched.
PATH="$workflow_path" ruby "$root/scripts/test-sparkle-update-acceptance-workflow.rb" >"$temporary/mutations.log" 2>&1 &
mutations=$!
python3 -B "$root/scripts/test-sparkle-update-acceptance.py" >"$temporary/unit.log" 2>&1 &
unit=$!
python3 -B "$root/scripts/test-sparkle-update-acceptance-mutations.py" >"$temporary/judgement.log" 2>&1 &
judgement=$!
python3 -B "$root/scripts/test-sparkle-update-dialog-predicates.py" >"$temporary/dialog-predicates.log" 2>&1 &
dialogs=$!
xcrun clang -fobjc-arc -Wall -Wextra -Werror -framework Foundation -framework Security -framework ServiceManagement \
  "$root/scripts/sparkle-rehearsal-authorization.m" -o "$temporary/authorization-probe" >"$temporary/authorization.log" 2>&1 &
authorization=$!
xcrun clang -Wall -Wextra -Werror "$root/scripts/sparkle-acceptance-log-boundary.c" \
  -o "$temporary/log-boundary" >"$temporary/log-boundary.log" 2>&1 &
log_boundary=$!
xcrun swiftc -warnings-as-errors "$root/scripts/sparkle-acceptance-resolver.swift" \
  -o "$temporary/resolver-control" >"$temporary/resolver-control.log" 2>&1 &
resolver_control=$!
xcodebuild build-for-testing -project "$project" -scheme AgentDeckUpdateAcceptance -destination platform=macOS \
  -derivedDataPath "$temporary/DerivedData" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_IDENTITY= \
  >"$temporary/xcodebuild.log" 2>&1 &
compile=$!
status=0
wait "$mutations" || status=1
cat "$temporary/mutations.log"
wait "$unit" || status=1
cat "$temporary/unit.log"
wait "$judgement" || status=1
cat "$temporary/judgement.log"
wait "$dialogs" || status=1
cat "$temporary/dialog-predicates.log"
if wait "$authorization"; then
  echo "ok - authorization diagnostic compiles"
else
  status=1
  cat "$temporary/authorization.log" >&2
fi
if wait "$log_boundary"; then
  echo "ok - unified-log boundary helper compiles"
else
  status=1
  cat "$temporary/log-boundary.log" >&2
fi
if wait "$resolver_control"; then
  echo "ok - foreground URLSession resolver control compiles"
else
  status=1
  cat "$temporary/resolver-control.log" >&2
fi
if wait "$compile" && [[ -d $(find "$temporary/DerivedData/Build/Products" -name 'AgentDeckUpdateAcceptanceTests.xctest' -print -quit) ]]; then
  echo "ok - the UI tests compile"
else
  status=1
  tail -40 "$temporary/xcodebuild.log" >&2
fi
exit "$status"
