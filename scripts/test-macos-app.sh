#!/usr/bin/env bash
set -euo pipefail

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
# One suite or method, already admitted by test-resident-xcode.sh.
only=
if [[ $# != 0 ]]; then
  if [[ $# != 2 || $1 != --only-testing || -z $2 || -n ${AGENTDECK_HOSTED_DESKTOP:-} ]]; then
    echo "Usage: scripts/test-macos-app.sh [--only-testing target/suite[/testMethod]], never on the hosted route" >&2
    exit 2
  fi
  only=$2
fi
scratch_root=${AGENTDECK_MACOS_SWIFT_SCRATCH:-/private/tmp/agentdeck-macos-swift-build}
module_cache=${AGENTDECK_MACOS_SWIFT_MODULE_CACHE:-/private/tmp/agentdeck-swift-module-cache}

prepare_native_fixtures() {
  export GOCACHE=${GOCACHE:-/private/tmp/agent-deck-go-build}
  # Build a separate acceptance-only helper; never replace the product helper.
  mkdir -p "$test_root/account" "$test_root/AgentDeck.app/Contents/Helpers"
  (cd "$repo_root" && macos_child go build -mod=vendor -tags agentdeck_acceptance -o "$test_root/AgentDeck.app/Contents/Helpers/agentdeck" ./cmd/agentdeck)
  (cd "$repo_root" && macos_child bash scripts/run-go-test.sh ./internal/installation -c -o "$test_root/native-driver")
  # Build fixture-only peers for the Go and Swift quota delivery tests.
  (cd "$repo_root" && macos_child bash scripts/run-go-test.sh ./internal/quota -c -o "$quota_guard_peer")
  (cd "$repo_root" && macos_child bash scripts/run-go-test.sh ./cmd/agentdeck -c -o "$quota_command_peer")
  macos_child env AGENTDECK_NATIVE_FIXTURE_ROOT="$test_root" AGENTDECK_NATIVE_FIXTURE_ACTION=register \
    bash "$repo_root/scripts/run-go-test.sh" ./internal/installation -run '^TestNativeOwnershipFixture$'
}

# This route is selected only by the existing hosted desktop test steps. The
# environment selects a request, never authority. Verify the runner before
# creating a root or touching the installed developer tools.
hosted_guard() {
  "$python" -I -S -B "$guard" "$@"
}

remember_cleanup_failure() {
  if [[ $cleanup_status == 0 ]]; then cleanup_status=$1; fi
}

hosted_cleanup() {
  local code=$? cleanup_status=0
  trap - EXIT
  set +e
  cd -P "$evidence" || cleanup_status=1
  exec 2>>"$evidence/cleanup.log"
  if [[ -n $root_id && -n $fixture_id ]]; then
    hosted_guard hosted-clean "$root" "$evidence" "$test_root" || remember_cleanup_failure "$?"
  fi
  if [[ -n $fixture_id ]]; then
    hosted_guard cleanup "$test_root" "$fixture_id" || remember_cleanup_failure "$?"
  fi
  if [[ -n $root_id ]]; then
    hosted_guard hosted-cleanup "$root" "$root_id" || remember_cleanup_failure "$?"
  fi
  printf '%s\n' "$cleanup_status" > "$evidence/cleanup.exit"
  [[ $code != 0 ]] || code=$cleanup_status
  printf '%s\n' "$code" > "$evidence/invocation.exit"
  hosted_guard hosted-summary "$evidence" || {
    [[ $code != 0 ]] || code=1
    printf '%s\n' "$code" > "$evidence/invocation.exit"
  }
  exit "$code"
}

hosted_desktop() {
  umask 077
  repo_root=$(cd -P "$repo_root" && pwd -P)
  python=$(command -v python3)
  guard="$repo_root/scripts/resident-xcode-harness.py"
  hosted_guard hosted-admit "$repo_root"
  evidence=$(mktemp -d /private/tmp/agentdeck-resident-evidence.XXXXXXXX)
  root_id= fixture_id=
  trap hosted_cleanup EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
  trap 'exit 129' HUP
  root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXXXX)
  root_id=$(/usr/bin/stat -f '%d:%i' "$root")
  test_root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXXXX)
  fixture_id=$(/usr/bin/stat -f '%d:%i' "$test_root")
  test_home=$test_root/home
  quota_guard_peer=$test_root/quota-guard-peer
  quota_command_peer=$test_root/quota-command-peer
  mkdir "$test_home" "$test_root/restart" "$test_root/tmp"
  developer=$(/usr/bin/xcode-select -p)
  DEVELOPER_DIR=$(cd -P "$developer" && pwd -P)
  export DEVELOPER_DIR
  hosted_guard hosted-prepare "$repo_root" "$root" "$evidence" "$DEVELOPER_DIR" "$test_root" \
      >"$evidence/prepare.log" 2>&1 || {
    local prepare_status=$?
    echo "Hosted desktop preparation failed." >&2
    return "$prepare_status"
  }
  repo_root=$root/source
  cd -P "$repo_root"
  source scripts/macos-build-lock.sh
  unset AGENTDECK_MACOS_LOCKED_HELPER_ROOT AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT
  export AGENTDECK_MACOS_BUILD_DIR="$root/build"
  lock_macos_build "$repo_root" "$root/build"
  export AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper"
  export AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products"
  export HOME="$test_home" CFFIXED_USER_HOME="$test_home" TMPDIR="$test_root/tmp/"
  unset GO_TEST_BIN AGENTDECK_GO_TEST_LOG AGENTDECK_GO_TEST_LOG_DIR
  export GOENV=off GOFLAGS= GOTOOLCHAIN=local GOWORK=off GOPROXY=off GOSUMDB=off GOTELEMETRY=off
  export GOCACHE="$test_root/cache" GOMODCACHE="$test_root/modules"
  export AGENTDECK_APP_CONFIGURATION=Debug AGENTDECK_GO_TAGS= AGENTDECK_APP_BUILD_NUMBER=
  goroot=$(macos_child go env GOROOT)
  hosted_guard copy-go "$root" "$goroot"
  hosted_guard canaries "$root" "$evidence" 0
  # Do not use macos_child here: the nested builder must inherit 8 and 9.
  local code=0
  bash scripts/build-macos-app.sh --hosted-xctest "$evidence" >"$evidence/nested.log" 2>&1 || code=$?
  printf '%s\n' "$code" > "$evidence/nested.exit"
  [[ $code == 0 ]] || return "$code"
  hosted_guard hosted-resident "$root" "$evidence" "$test_root" >"$evidence/resident-stage.log" 2>&1 || code=$?
  printf '%s\n' "$code" > "$evidence/resident-stage.exit"
  [[ $code == 0 ]] || return "$code"
  # Keep the receipt, acceptance helper and quota peers out of the resident HOME.
  set +e
  ( set -e; export AGENTDECK_GO_TEST_LOG="$evidence/fixture-go.log"; prepare_native_fixtures ) >"$evidence/fixtures.log" 2>&1
  code=$?
  set -e
  printf '%s\n' "$code" > "$evidence/fixtures.exit"
  [[ $code == 0 ]] || return "$code"
  hosted_guard hosted-ordinary "$root" "$evidence" "$test_root" >"$evidence/ordinary-stage.log" 2>&1 || code=$?
  printf '%s\n' "$code" > "$evidence/ordinary-stage.exit"
  return "$code"
}

if [[ ${GITHUB_ACTIONS:-} == true && ${GITHUB_JOB:-} == desktop &&
      ${AGENTDECK_HOSTED_DESKTOP:-} != github-hosted ]]; then
  echo "Hosted desktop requires its combined resident test gate." >&2
  exit 2
fi
if [[ -n ${AGENTDECK_HOSTED_DESKTOP:-} ]]; then
  hosted_desktop
  exit 0
fi

if xcodebuild -version >/dev/null 2>&1; then
	build_root=${AGENTDECK_MACOS_BUILD_DIR:-"$repo_root/apps/macos/build"}
	source "$repo_root/scripts/macos-build-lock.sh"
	lock_macos_build "$repo_root" "$build_root"
	derived_data="$build_root/DerivedData"
	test_root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX)
	case "$test_root" in
		/private/tmp/agentdeck-macos-xctest.*) ;;
		*) echo "refusing unsafe XCTest root: $test_root" >&2; exit 1 ;;
	esac
	test_home="$test_root/home"
	# Bundles this run produced and launches.
	produced=()
	mkdir -p "$test_home"
	test_helper="$derived_data/Build/Products/Debug/AgentDeck.app/Contents/Helpers/agentdeck"

	quota_guard_peer="$test_root/quota-guard-peer"
	quota_command_peer="$test_root/quota-command-peer"

	isolation_pids() {
		ps -axo pid=,command= | awk -v helper="$test_helper" -v fixture="$test_root/AgentDeck.app/Contents/Helpers/agentdeck" -v driver="$test_root/native-driver" -v quota_guard="$quota_guard_peer" -v quota_command="$quota_command_peer" '$2 == helper || $2 == fixture || $2 == driver || $2 == quota_guard || $2 == quota_command { print $1 }'
	}
	baseline_pids=" $(isolation_pids | tr '\n' ' ') "
	new_isolation_pids() {
		local pid
		for pid in $(isolation_pids); do
			case "$baseline_pids" in
				*" $pid "*) ;;
				*) echo "$pid" ;;
			esac
		done
	}
	cleanup() {
		local pid
		for pid in $(new_isolation_pids); do
			kill "$pid" 2>/dev/null || true
		done
		for _ in {1..20}; do
			[[ -z "$(new_isolation_pids)" ]] && break
			sleep 0.1
		done
		for pid in $(new_isolation_pids); do
			kill -KILL "$pid" 2>/dev/null || true
		done
		[[ ${#produced[@]} -eq 0 ]] || macos_child bash "$repo_root/scripts/unregister-macos-bundles.sh" "${produced[@]}" || true
		macos_child bash "$repo_root/scripts/unregister-macos-bundles.sh" "$test_root" || true
		rm -rf "$test_root"
	}
	trap cleanup EXIT
	trap 'exit 130' INT
	trap 'exit 143' TERM
	trap 'exit 129' HUP

  prepare_native_fixtures
  AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper" \
    AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products" \
    AGENTDECK_APP_CONFIGURATION=Debug bash "$repo_root/scripts/build-macos-app.sh"
  # Everything except the suite that has its own route, or the one selected.
  selection=(
    -skip-testing:AgentDeckSharedTests/ResidentHelperSessionTests
  )
  [[ -z $only ]] || selection=("-only-testing:$only" -resultBundlePath "$test_root/Only.xcresult")
  products="$derived_data/Build/Products/Debug"
  produced=("$products/AgentDeck.app" "$products/AgentDeckWidget.appex")
	set +e
	macos_child env \
		HOME="$test_home" \
		CFFIXED_USER_HOME="$test_home" \
		AGENTDECK_TEST_HOME="$test_home" \
		TEST_RUNNER_AGENTDECK_TEST_HOME="$test_home" \
        AGENTDECK_NATIVE_FIXTURE_ROOT="$test_root" \
        TEST_RUNNER_AGENTDECK_NATIVE_FIXTURE_ROOT="$test_root" \
		TEST_RUNNER_AGENTDECK_TEST_REQUIRE_QUOTA_PEERS=1 \
		TEST_RUNNER_AGENTDECK_TEST_QUOTA_GUARD_PEER="$quota_guard_peer" \
		TEST_RUNNER_AGENTDECK_TEST_QUOTA_COMMAND_PEER="$quota_command_peer" \
		xcodebuild \
    -project "$repo_root/apps/macos/AgentDeck.xcodeproj" \
    -scheme AgentDeck \
    -configuration Debug \
    -derivedDataPath "$derived_data" \
    CODE_SIGNING_ALLOWED=NO \
    CODE_SIGNING_REQUIRED=NO \
    CODE_SIGN_IDENTITY= \
    "${selection[@]}" \
    test
	test_status=$?
	if [[ -n $only && $test_status -eq 0 ]]; then
		# A selection that ran nothing also ends with 0. Name every case.
		macos_child env TMPDIR="$test_root/" XPC_NULL_BOOTSTRAP=1 xcrun xcresulttool \
			get test-results tests --path "$test_root/Only.xcresult" > "$test_root/only.json" &&
			python3 -I -S -B "$repo_root/scripts/resident-xcode-harness.py" results "$repo_root" "$only" "$test_root/only.json"
		test_status=$?
	fi

	# Settings restart acceptance (task 6): two separate test-host launches over
	# one fresh temporary home, so the second phase reads back through the App's
	# real startup wiring in a new process. Nothing outside the test root.
	restart_home="$test_root/settings-restart-home"
	mkdir -p "$restart_home"
	for phase in 1 2; do
		[[ $test_status -eq 0 && -z $only ]] || break
		macos_child env \
			HOME="$restart_home" \
			CFFIXED_USER_HOME="$restart_home" \
			AGENTDECK_TEST_HOME="$restart_home" \
			TEST_RUNNER_AGENTDECK_TEST_HOME="$restart_home" \
			TEST_RUNNER_AGENTDECK_SETTINGS_RESTART_PHASE="$phase" \
			xcodebuild \
      -project "$repo_root/apps/macos/AgentDeck.xcodeproj" \
      -scheme AgentDeck \
      -configuration Debug \
      -derivedDataPath "$derived_data" \
      CODE_SIGNING_ALLOWED=NO \
      CODE_SIGNING_REQUIRED=NO \
      CODE_SIGN_IDENTITY= \
      -only-testing:"AgentDeckAppTests/SettingsRestartAcceptanceTests/testRestartPhase${phase}" \
      test-without-building
		test_status=$?
	done
	set -e

	for _ in {1..50}; do
		[[ -z "$(new_isolation_pids)" ]] && break
		sleep 0.1
	done
	leaked=$(new_isolation_pids)
	if [[ -n "$leaked" ]]; then
		echo "XCTest left AgentDeck helper processes from this worktree: $leaked" >&2
		test_status=1
	fi
	exit "$test_status"
fi

if [[ -n $only ]]; then
  echo "A selected App suite requires a full Xcode installation." >&2
  exit 1
fi

# Command Line Tools do not ship XCTest. The verifier executes the same
# synthetic-fixture contract checks without reading user or client state.
env \
  CLANG_MODULE_CACHE_PATH="$module_cache" \
  SWIFTPM_MODULECACHE_OVERRIDE="$module_cache" \
  SWIFTPM_CONFIG_DIR=/private/tmp/agentdeck-swiftpm-config \
  SWIFTPM_SECURITY_DIR=/private/tmp/agentdeck-swiftpm-security \
  SWIFTPM_CACHE_DIR=/private/tmp/agentdeck-swiftpm-cache \
  swift run \
    --disable-sandbox \
    --package-path "$repo_root/apps/macos" \
    --scratch-path "$scratch_root" \
    AgentDeckFoundationVerifier \
    "$repo_root/desktop/fixtures/v1/snapshot-complete.json" \
    "$repo_root/desktop/fixtures/v1/snapshot-partial.json" \
    "$repo_root/desktop/fixtures/v1/snapshot-empty-client.json" \
    "$repo_root/desktop/fixtures/v1/snapshot-legacy.json" \
    "$repo_root/desktop/fixtures/v1/snapshot-schema-ahead.json"
