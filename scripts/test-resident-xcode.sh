#!/usr/bin/env bash
set -euo pipefail
umask 077

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)
cd "$repo_root"
suite=AgentDeckSharedTests/ResidentHelperSessionTests
routing=AgentDeckSharedTests/ResidentReadRoutingTests
drain=AgentDeckAppTests/ResidentAppDrainTests
handoff=AgentDeckAppTests/ResidentHandoffTests
opt_in=0
if [[ ${1:-} == --allow-xcode-registration ]]; then
  opt_in=1
  shift
fi
if [[ $# != 1 || ( $opt_in == 1 && $1 != "$suite" ) ]]; then
  echo "Usage: scripts/test-resident-xcode.sh {$suite|$routing|$drain|$handoff}[/testMethod]" >&2
  echo "Only the full $suite can opt in with --allow-xcode-registration." >&2
  exit 2
fi
selector=$1
python=$(command -v python3)
guard="$repo_root/scripts/resident-xcode-harness.py"
# An App suite needs the App as its host, which the private route below never
# builds or launches. It runs in the isolated App of the plain route instead.
if [[ $selector == AgentDeckAppTests/* ]]; then
  "$python" -I -S -B "$guard" app-selector "$repo_root" "$selector" || exit 2
  exec bash "$repo_root/scripts/test-macos-app.sh" --only-testing "$selector"
fi
# The guard owns the closed class and method list. Reject before creating any workspace.
"$python" -I -S -B "$guard" selector "$repo_root" "$selector" "$opt_in" || exit 2

root=$(mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXXXX)
root_id=$(/usr/bin/stat -f '%d:%i' "$root")
test_started=0
cleanup() {
  local result=$?
  trap - EXIT
  if [[ $test_started == 1 && ! -f "$evidence/test-after-helper.json" ]]; then
    "$python" -I -S -B "$guard" finish "$repo_root" "$root" "$evidence" || {
      [[ $result != 0 ]] || result=1
    }
  fi
  if ! "$python" -I -S -B "$guard" cleanup "$root" "$root_id"; then
    echo "Private build root could not be cleaned safely: $root" >&2
    [[ $result != 0 ]] || result=1
  fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [[ -n ${AGENTDECK_RESIDENT_EVIDENCE_DIR:-} ]]; then
  mkdir -p "$AGENTDECK_RESIDENT_EVIDENCE_DIR"
  evidence=$(mktemp -d "$AGENTDECK_RESIDENT_EVIDENCE_DIR/resident-xctest.XXXXXXXX")
else
  evidence=$(mktemp -d /private/tmp/agentdeck-resident-evidence.XXXXXXXX)
fi

developer=${DEVELOPER_DIR:-$(/usr/bin/xcode-select -p)}
developer=$(cd "$developer" && pwd -P)
xcodebuild="$developer/usr/bin/xcodebuild"
xcresulttool="$developer/usr/bin/xcresulttool"
swiftc="$developer/Toolchains/XcodeDefault.xctoolchain/usr/bin/swiftc"
arch=$(/usr/bin/uname -m)
sdk="$developer/Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk"
go=$(command -v go)
for tool in "$xcodebuild" "$xcresulttool" "$swiftc"; do
  [[ -x $tool ]] || { echo "Missing Xcode tool: $tool" >&2; exit 1; }
done
[[ -d $sdk ]]
"$python" -I -S -B "$guard" prepare "$repo_root" "$root" "$evidence" "$developer" "$selector" "$opt_in"
printf 'Resident XCTest evidence: %s\n' "$evidence"

private_source="$root/source"
home="$root/home"
products="$root/build"
derived="$products/DerivedData"
helper="$private_source/apps/macos/build/agentdeck"
source "$private_source/scripts/macos-build-lock.sh"
lock_macos_build "$private_source" "$products"
[[ $macos_locked_helper == "$private_source/apps/macos/build" && $macos_locked_products == "$products" ]]
[[ ! -e $helper && ! -L $helper && ! -e $derived && ! -L $derived ]]
cd -P "$private_source"

isolated=(/usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin LC_ALL=C
  "HOME=$home" "CFFIXED_USER_HOME=$home" "TMPDIR=$root/tmp/" "XDG_CACHE_HOME=$root/cache"
  "DEVELOPER_DIR=$developer" AGENTDECK_LSREGISTER=/usr/bin/false)
goroot=$(macos_child "${isolated[@]}" GOENV=off GOFLAGS= GOTOOLCHAIN=local "$go" env GOROOT)
"$python" -I -S -B "$guard" copy-go "$root" "$goroot"

run_stage() {
  local name=$1 result=0
  shift
  { printf 'cd %q && ' "$PWD"; printf '%q ' "$@"; printf '\n'; } > "$evidence/$name.command"
  macos_child "$@" > "$evidence/$name.log" 2>&1 || result=$?
  printf '%s\n' "$result" > "$evidence/$name.exit"
  return "$result"
}

"$python" -I -S -B "$guard" canaries "$root" "$evidence" "$opt_in"
# The standard builder inherits both locks. It closes them only on compiler
# children and records the exact native App command for a possible sealed retry.
code=0
AGENTDECK_MACOS_LOCKED_HELPER_ROOT="$macos_locked_helper" \
AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT="$macos_locked_products" \
AGENTDECK_MACOS_BUILD_DIR="$products" AGENTDECK_APP_CONFIGURATION=Debug \
AGENTDECK_GO_TAGS= AGENTDECK_APP_BUILD_NUMBER= DEVELOPER_DIR="$developer" \
  bash scripts/build-macos-app.sh --resident-xctest "$evidence" > "$evidence/nested-build.log" 2>&1 || code=$?
printf '%s\n' "$code" > "$evidence/nested-build.exit"
if [[ $code != 0 && ( $opt_in != 1 || $code != 65 ) ]]; then
  tail -60 "$evidence/nested-build.log" >&2
  if [[ -f $evidence/app-build.log ]]; then tail -60 "$evidence/app-build.log" >&2; fi
  exit "$code"
fi
if [[ $opt_in == 1 && $code != 65 ]]; then
  echo "The opt-in requires an observed registration-denied build before opening the sealed retry." >&2
  exit 1
fi
if ! "$python" -I -S -B "$guard" seal "$root" "$evidence" "$code"; then
  [[ $code == 0 ]] || exit "$code"
  exit 1
fi
app_command=()
while IFS= read -r -d '' arg; do app_command+=("$arg"); done < "$evidence/app-native.argv"
run_stage peer-build "${isolated[@]}" /usr/bin/sandbox-exec -f "$root/build.sb" \
  "$swiftc" -sdk "$sdk" -swift-version 6 -module-cache-path "$root/cache/swift" \
  "$private_source/apps/macos/AgentDeckTests/Fixtures/ResidentPipePeer.swift" -o "$root/resident-pipe-peer"
if [[ $opt_in == 1 ]]; then
  "$python" -I -S -B "$guard" authorize-retry "$root" "$evidence"
  code=0
  run_stage app-registration "${isolated[@]}" /usr/bin/sandbox-exec -f "$root/registration.sb" \
    "${app_command[@]}" || code=$?
  if [[ $code != 0 ]]; then
    tail -60 "$evidence/app-registration.log" >&2
    exit "$code"
  fi
  "$python" -I -S -B "$guard" confirm-registration "$root" "$evidence"
fi

# Reuse the checked native App options, changing only its scheme and action.
xcode_args=()
for ((i = 0; i < ${#app_command[@]} - 1; i++)); do
  if [[ ${app_command[i]} == -scheme ]]; then
    i=$((i + 1))
  else
    xcode_args+=("${app_command[i]}")
  fi
done
# No App target, host App, registration privilege, or App tree writes in either test stage.
run_stage test-build "${isolated[@]}" /usr/bin/sandbox-exec -f "$root/test-build.sb" \
  "${xcode_args[@]}" -scheme ResidentSharedTests "CONFIGURATION_BUILD_DIR=$products/TestProducts" build-for-testing
"$python" -I -S -B "$guard" test-plan "$root" "$evidence"
IFS= read -r test_plan < "$evidence/test-plan.path"
IFS= read -r helper_sha < "$evidence/embedded.sha256"
runner_env=("${isolated[@]}" "AGENTDECK_TEST_HOME=$home"
  "AGENTDECK_RESIDENT_XCTEST_ROOT=$root" "AGENTDECK_RESIDENT_XCTEST_ROOT_ID=$root_id"
  "AGENTDECK_RESIDENT_EMBEDDED_SHA256=$helper_sha"
  "TEST_RUNNER_HOME=$home" "TEST_RUNNER_CFFIXED_USER_HOME=$home" "TEST_RUNNER_TMPDIR=$root/tmp/"
  "TEST_RUNNER_AGENTDECK_TEST_HOME=$home" "TEST_RUNNER_AGENTDECK_RESIDENT_XCTEST_ROOT=$root"
  "TEST_RUNNER_AGENTDECK_RESIDENT_XCTEST_ROOT_ID=$root_id" "TEST_RUNNER_AGENTDECK_RESIDENT_EMBEDDED_SHA256=$helper_sha")
"$python" -I -S -B "$guard" test-before "$root" "$evidence"
test_started=1
code=0
run_stage xctest "${runner_env[@]}" /usr/bin/sandbox-exec -f "$root/test-run.sb" \
  "$xcodebuild" -jobs 4 -xctestrun "$test_plan" -destination "platform=macOS,arch=$arch" \
  -parallel-testing-enabled NO -test-timeouts-enabled YES -maximum-test-execution-time-allowance 60 \
  -resultBundlePath "$root/Resident.xcresult" "-only-testing:$selector" test-without-building || code=$?
integrity=0
"$python" -I -S -B "$guard" finish "$repo_root" "$root" "$evidence" || integrity=$?
if [[ $code != 0 ]]; then
  tail -85 "$evidence/xctest.log" >&2
  exit "$code"
fi
[[ $integrity == 0 ]] || exit "$integrity"
# The first reader of a result bundle needs a temporary folder. Without a
# bootstrap it takes TMPDIR, in the root, and not the one of the system.
macos_child "${isolated[@]}" XPC_NULL_BOOTSTRAP=1 /usr/bin/sandbox-exec -f "$root/test-run.sb" "$xcresulttool" \
  get test-results tests --path "$root/Resident.xcresult" > "$evidence/test-results.json"
"$python" -I -S -B "$guard" results "$private_source" "$selector" "$evidence/test-results.json" \
  | tee "$evidence/test-results.summary"
