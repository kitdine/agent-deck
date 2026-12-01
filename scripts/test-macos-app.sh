#!/usr/bin/env bash
set -euo pipefail

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
scratch_root=${AGENTDECK_MACOS_SWIFT_SCRATCH:-/private/tmp/agentdeck-macos-swift-build}
module_cache=${AGENTDECK_MACOS_SWIFT_MODULE_CACHE:-/private/tmp/agentdeck-swift-module-cache}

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
  AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper" \
    AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products" \
    AGENTDECK_APP_CONFIGURATION=Debug bash "$repo_root/scripts/build-macos-app.sh"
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
    test
	test_status=$?

	# Settings restart acceptance (task 6): two separate test-host launches over
	# one fresh temporary home, so the second phase reads back through the App's
	# real startup wiring in a new process. Nothing outside the test root.
	restart_home="$test_root/settings-restart-home"
	mkdir -p "$restart_home"
	for phase in 1 2; do
		[[ $test_status -eq 0 ]] || break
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
