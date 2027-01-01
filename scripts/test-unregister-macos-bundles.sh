#!/usr/bin/env bash
set -euo pipefail

# The registration tool is a recorder, so the LaunchServices database is never
# touched.

root=$(cd "$(dirname "$0")/.." && pwd)
temporary=$(mktemp -d "${TMPDIR:-/tmp}/agentdeck-unregister.XXXXXX")
first_build=
cleanup() {
  if [[ -n $first_build ]]; then
    touch "$temporary/release"
    wait "$first_build" || true
  fi
  rm -rf "$temporary"
}
trap cleanup EXIT
temporary=$(cd "$temporary" && pwd -P)
export AGENTDECK_LSREGISTER="$temporary/lsregister"
export RECORD="$temporary/record"
cat >"$AGENTDECK_LSREGISTER" <<'SH'
#!/bin/sh
printf '%s\n' "$*" >>"$RECORD"
exit 1
SH
chmod 0755 "$AGENTDECK_LSREGISTER"
: >"$RECORD"
unregister="$root/scripts/unregister-macos-bundles.sh"

products="$temporary/a b/DerivedData/Build/Products"
app="$products/Debug/AgentDeck.app"
mkdir -p "$app/Contents/PlugIns/AgentDeckWidget.appex" "$products/Debug/Other.framework" "$temporary/Applications/AgentDeck.app"
ln -s "$temporary/Applications/AgentDeck.app" "$products/Debug/Linked.app"
other="$products/Release/AgentDeck.app"
mkdir -p "$other/Contents/PlugIns/AgentDeckWidget.appex" "$products/Debug/Earlier.app"
bash "$unregister" "$app"
expected=$(printf -- '-u %s\n' "$app" "$app/Contents/PlugIns/AgentDeckWidget.appex" | sort)
if [[ $(sort "$RECORD") != "$expected" ]]; then
  echo "unexpected unregistrations:" >&2
  cat "$RECORD" >&2
  exit 1
fi

: >"$RECORD"
ln -s "$temporary/Applications" "$temporary/Products"
for refused in "$temporary/Applications" "$temporary/Applications/AgentDeck.app" "$products" "$products/Debug" "$products/.." "$app/Contents/PlugIns/AgentDeckWidget.appex" / Products; do
  if bash "$unregister" "$refused" 2>/dev/null; then
    echo "accepted $refused" >&2
    exit 1
  fi
done
bash "$unregister" "$temporary/missing/DerivedData/Build/Products/Debug/AgentDeck.app" "$products/Debug/Linked.app" "$temporary/Products"
bash "$unregister"
if [[ -s $RECORD ]]; then
  echo "unregistered outside the products directory:" >&2
  cat "$RECORD" >&2
  exit 1
fi
# The build script unregisters what its own run produced, and nothing when the
# run fails before that.
fixture="$temporary/repository"
mkdir -p "$fixture/scripts" "$fixture/bin"
cp "$root/scripts/"{build-macos-app,test-macos-app,macos-build-lock}.sh "$unregister" "$fixture/scripts/"
cat >"$fixture/scripts/check-macos-widget-intents.sh" <<'SH'
#!/bin/sh
[ -z "${BARRIER:-}" ] && exit 0
touch "$BARRIER/ready"
i=0
while [ ! -f "$BARRIER/release" ]; do
  [ "$i" -lt 200 ] || exit 9
  i=$((i + 1))
  sleep 0.05
done
SH
build="$fixture/apps/macos/build"
built="$build/DerivedData/Build/Products"
mkdir -p "$built/Release/AgentDeck.app" "$built/Debug/AgentDeck.app" "$built/Debug/Earlier.app"
cat >"$fixture/bin/xcodebuild" <<'SH'
#!/bin/sh
[ "$1" = -version ] && exit 0
[ -n "${XCODE_ARGUMENTS:-}" ] && printf '%s\n' "$*" >>"$XCODE_ARGUMENTS"
[ "$XCODEBUILD_FAILS" = 1 ] && exit 65
mkdir -p "$BUILT/Debug/AgentDeck.app/Contents/Helpers" "$BUILT/Debug/AgentDeckWidget.appex"
printf '#!/bin/sh\n' >"$BUILT/Debug/AgentDeck.app/Contents/Helpers/agentdeck"
chmod 0755 "$BUILT/Debug/AgentDeck.app/Contents/Helpers/agentdeck"
SH
cat >"$fixture/bin/go" <<'SH'
#!/bin/sh
while [ $# -gt 0 ]; do [ "$1" = -o ] && : >"$2"; shift; done
SH
printf '#!/bin/sh\necho @rpath/AgentDeckShared.framework/Versions/A/AgentDeckShared\n' >"$fixture/bin/otool"
chmod 0755 "$fixture/bin/"*
run_build() { env PATH="$fixture/bin:$PATH" BUILT="$built" XCODEBUILD_FAILS="$1" bash "$fixture/scripts/build-macos-app.sh" >/dev/null 2>&1; }
: >"$RECORD"
if run_build 1 || [[ -s $RECORD ]]; then
  echo "a failed build unregistered earlier bundles:" >&2
  cat "$RECORD" >&2
  exit 1
fi
run_build 0
expected=$(printf -- '-u %s\n' "$built/Debug/AgentDeck.app" "$built/Debug/AgentDeckWidget.appex" | sort)
if [[ $(sort "$RECORD") != "$expected" ]]; then
  echo "unexpected unregistrations after a build:" >&2
  cat "$RECORD" >&2
  exit 1
fi
# Hold the first build immediately before its EXIT cleanup. Both a second
# build and the test entry point must fail before touching the live bundles.
: >"$RECORD"
env PATH="$fixture/bin:$PATH" BUILT="$built" XCODEBUILD_FAILS=0 BARRIER="$temporary" \
  bash "$fixture/scripts/build-macos-app.sh" >"$temporary/first" 2>&1 &
first_build=$!
for _ in {1..200}; do
  [[ -f "$temporary/ready" ]] && break
  sleep 0.05
done
[[ -f "$temporary/ready" ]] || { cat "$temporary/first" >&2; exit 1; }
for entry in build-macos-app test-macos-app; do
  status=0
  env PATH="$fixture/bin:$PATH" BUILT="$built" XCODEBUILD_FAILS=0 \
    bash "$fixture/scripts/$entry.sh" >"$temporary/second" 2>&1 || status=$?
  if [[ $status -ne 75 || -s $RECORD || $(wc -l <"$temporary/second") -ne 1 ]] ||
     ! grep -Fxq "Another AgentDeck macOS build or test holds the worktree lock for $build. Retry after it finishes." "$temporary/second"; then
    echo "--- FAIL: concurrent $entry reached the active build (exit $status)" >&2
    cat "$temporary/second" "$RECORD" >&2
    exit 1
  fi
done
other_fixture="$temporary/other-checkout"
mkdir -p "$other_fixture/scripts"
cp "$fixture/scripts/"*.sh "$other_fixture/scripts/"
assert_conflict() {
  local label=$1 status=0
  shift
  env PATH="$fixture/bin:$PATH" BUILT="$built" XCODEBUILD_FAILS=0 "$@" >"$temporary/conflict" 2>&1 || status=$?
  if [[ $status -ne 75 || -s $RECORD || $(wc -l <"$temporary/conflict") -ne 1 ]] ||
     ! grep -Fxq "Another AgentDeck macOS build or test holds the $label lock for $build. Retry after it finishes." "$temporary/conflict"; then
    echo "--- FAIL: missing $label contention (exit $status)" >&2
    cat "$temporary/conflict" >&2
    exit 1
  fi
}
assert_conflict worktree AGENTDECK_MACOS_BUILD_DIR="$temporary/other-products" bash "$fixture/scripts/build-macos-app.sh"
assert_conflict "product root" AGENTDECK_MACOS_BUILD_DIR="$build" bash "$other_fixture/scripts/build-macos-app.sh"
assert_conflict worktree AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$build" AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$build" \
  bash "$fixture/scripts/build-macos-app.sh" 8>&- 9>&-
touch "$temporary/release"
wait "$first_build"
first_build=
[[ $(sort "$RECORD") == "$expected" ]] || { cat "$RECORD" >&2; exit 1; }
: >"$RECORD"
run_build 0
[[ $(sort "$RECORD") == "$expected" ]] || { cat "$RECORD" >&2; exit 1; }
# The test entry point calls the real build wrapper while already holding
# the locks. Its fixture commands never launch XCTest or real helpers.
printf '#!/bin/sh\nexit 0\n' >"$fixture/scripts/run-go-test.sh"
: >"$RECORD"
env PATH="$fixture/bin:$PATH" BUILT="$built" XCODEBUILD_FAILS=0 \
  bash "$fixture/scripts/test-macos-app.sh" >"$temporary/nested" 2>&1 || {
  echo "--- FAIL: nested test-to-build tried to reacquire its locks" >&2
  cat "$temporary/nested" >&2
  exit 1
}
grep -Fq -- "-u $built/Debug/AgentDeck.app" "$RECORD"

# One selected App suite: a single test run of exactly that suite, which
# passes only when the result names every selected case.
cp "$root/scripts/resident-xcode-harness.py" "$fixture/scripts/"
mkdir -p "$fixture/apps/macos/AgentDeckAppTests"
cp "$root/apps/macos/AgentDeckAppTests/ResidentAppDrainTests.swift" "$fixture/apps/macos/AgentDeckAppTests/"
selected=AgentDeckAppTests/ResidentAppDrainTests
method=testTheRunningAppCatchesSIGTERM
cat >"$fixture/bin/xcrun" <<'SH'
#!/bin/sh
printf '{"testNodes":[{"name":"AgentDeckAppTests","children":[{"name":"ResidentAppDrainTests","children":[%s]}]}]}' "$XCTEST_CASES"
SH
chmod 0755 "$fixture/bin/xcrun"
select_only() {
  : >"$temporary/arguments"
  env PATH="$fixture/bin:$PATH" BUILT="$built" XCODEBUILD_FAILS=0 XCODE_ARGUMENTS="$temporary/arguments" XCTEST_CASES="$1" \
    bash "$fixture/scripts/test-macos-app.sh" --only-testing "$selected/$method" >"$temporary/only" 2>&1
}
passed="{\"name\":\"$method()\",\"nodeType\":\"Test Case\",\"result\":\"Passed\"}"
select_only "$passed" || { echo "--- FAIL: a selected App suite did not run" >&2; cat "$temporary/only" >&2; exit 1; }
grep -Fxq "1 selected XCTest cases passed" "$temporary/only"
if [[ $(grep -c -- ' test$' "$temporary/arguments") != 1 ]] || grep -Eq -- '-skip-testing|test-without-building' "$temporary/arguments" ||
   ! grep -Fq -- "-only-testing:$selected/$method " "$temporary/arguments"; then
  echo "--- FAIL: unexpected test runs for one selected App suite" >&2
  cat "$temporary/arguments" >&2
  exit 1
fi
for cases in "" "${passed/Passed/Failed}"; do
  if select_only "$cases"; then
    echo "--- FAIL: a selected App suite passed without its cases" >&2
    exit 1
  fi
done

# Give each build its own process group. Hold the EXIT cleanup open after
# delivering the group signal, and assert both that it still owns the lock
# and that other commands cannot inherit ownership via the cleanup tool.
cat >"$AGENTDECK_LSREGISTER" <<'SH'
#!/bin/sh
if ( : >&8 ) 2>/dev/null || ( : >&9 ) 2>/dev/null; then
  touch "$SIGNAL_BARRIER/descriptor-leaked"
fi
touch "$SIGNAL_BARRIER/cleaning"
i=0
while [ ! -f "$SIGNAL_BARRIER/finish" ]; do
  [ "$i" -lt 200 ] || exit 9
  i=$((i + 1))
  sleep 0.05
done
SH
python3 - "$temporary" "$fixture" "$built" <<'PYTEST'
from pathlib import Path
import os
import signal
import subprocess
import sys
import time

temp, fixture, built = map(Path, sys.argv[1:])
build = ["bash", str(fixture / "scripts/build-macos-app.sh")]
env = dict(os.environ, PATH=f"{fixture / 'bin'}:{os.environ['PATH']}", BUILT=str(built), XCODEBUILD_FAILS="0")

def wait_until(path, child):
    deadline = time.monotonic() + 8
    while not path.exists():
        if child.poll() is not None or time.monotonic() >= deadline:
            raise AssertionError(f"{path.name} not reached; build exit {child.poll()}")
        time.sleep(0.02)

for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
    gate = temp / sig.name
    gate.mkdir()
    competitor_gate = gate / "competitor"
    competitor_gate.mkdir()
    (competitor_gate / "finish").touch()
    with (gate / "log").open("w") as log:
        process = subprocess.Popen(build, start_new_session=True,
                                   env=dict(env, BARRIER=str(gate), SIGNAL_BARRIER=str(gate)),
                                   stdout=log, stderr=log)
        try:
            wait_until(gate / "ready", process)
            os.killpg(process.pid, sig)
            wait_until(gate / "cleaning", process)
            competing = subprocess.run(build, env=dict(env, SIGNAL_BARRIER=str(competitor_gate)), capture_output=True, timeout=12)
            if competing.returncode != 75:
                raise AssertionError(f"--- FAIL: {sig.name} released lock before EXIT cleanup, exit {competing.returncode}")
            if (gate / "descriptor-leaked").exists():
                raise AssertionError(f"--- FAIL: {sig.name} passed lock descriptors to the cleanup tool")
            (gate / "finish").touch()
            if process.wait(timeout=8) != 128 + sig:
                raise AssertionError(f"--- FAIL: {sig.name} build returned {process.returncode}")
            successor = subprocess.run(build, env=dict(env, SIGNAL_BARRIER=str(gate)), capture_output=True, timeout=12)
            if successor.returncode != 0:
                raise AssertionError(f"--- FAIL: {sig.name} left a lock behind, exit {successor.returncode}")
        finally:
            (gate / "finish").touch()
            if process.poll() is None:
                os.killpg(process.pid, signal.SIGKILL)
                process.wait(timeout=4)
PYTEST
echo "unregister-macos-bundles ok"
