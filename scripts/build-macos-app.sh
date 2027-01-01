#!/usr/bin/env bash
set -euo pipefail

# Builds AgentDeck.app. The default is the unsigned Debug build the Swift test
# gate runs against; AGENTDECK_APP_CONFIGURATION=Release produces the universal
# candidate that scripts/package-macos-app.sh signs and packages.
#
# The Release helper is the exact artifact `make build-all` already produced, so
# the App, its embedded helper, and the standalone CLI archives carry one
# version and one commit rather than three independently stamped builds.

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
project="$repo_root/apps/macos/AgentDeck.xcodeproj"
build_root=${AGENTDECK_MACOS_BUILD_DIR:-"$repo_root/apps/macos/build"}
# The Embed AgentDeck Helper build phase reads $(PROJECT_DIR)/build/agentdeck, so
# the helper path is fixed by the Xcode project and does not follow
# AGENTDECK_MACOS_BUILD_DIR. Pointing it elsewhere would leave the phase copying
# a stale helper while this script reported building a fresh one.
helper="$repo_root/apps/macos/build/agentdeck"
derived_data="$build_root/DerivedData"
configuration=${AGENTDECK_APP_CONFIGURATION:-Debug}
go_tags=${AGENTDECK_GO_TAGS:-}
dist_dir=${AGENTDECK_DIST_DIR:-"$repo_root/dist"}
build_number=${AGENTDECK_APP_BUILD_NUMBER:-}

resident_evidence=
scheme=AgentDeck
go_package="$repo_root/cmd/agentdeck"
go_runner=(env GOCACHE="${GOCACHE:-/private/tmp/agent-deck-go-build}"
  GOMODCACHE="${GOMODCACHE:-/private/tmp/agent-deck-go-mod}" go)
xcode_runner=(xcodebuild)
private_args=()
build_action=build
if [[ ${1:-} == --resident-xctest || ${1:-} == --hosted-xctest ]]; then
  [[ $# == 2 && -n $2 ]] || { echo "The private resident build requires an evidence directory." >&2; exit 2; }
  resident_evidence=$2
  resident_root=${repo_root%/source}
  [[ $repo_root == "$resident_root/source" && $resident_root == /private/tmp/agentdeck-macos-xctest.* &&
     $build_root == "$resident_root/build" && $configuration == Debug && -z $go_tags && -z $build_number &&
     ${AGENTDECK_MACOS_LOCKED_HELPER_ROOT:-} == "$repo_root/apps/macos/build" &&
     ${AGENTDECK_MACOS_LOCKED_PRODUCT_ROOT:-} == "$build_root" ]] ||
    { echo "The resident App build requires the locked physical private source and product roots." >&2; exit 2; }
  cd -P "$repo_root"
  resident_python=$(command -v python3)
  resident_guard="$repo_root/scripts/resident-xcode-harness.py"
  if [[ $1 == --hosted-xctest ]]; then
    "$resident_python" -I -S -B "$resident_guard" hosted-builder "$resident_root" "$resident_evidence"
    build_action=build-for-testing
  fi
  "$resident_python" -I -S -B "$resident_guard" nested-ready "$resident_root" "$resident_evidence"
  developer=${DEVELOPER_DIR:?Select Xcode for the private resident build}
  clang="$developer/Toolchains/XcodeDefault.xctoolchain/usr/bin/clang"
  arch=$(/usr/bin/uname -m)
  isolated=(/usr/bin/env -i PATH=/usr/bin:/bin:/usr/sbin:/sbin LC_ALL=C
    "HOME=$resident_root/home" "CFFIXED_USER_HOME=$resident_root/home" "TMPDIR=$resident_root/tmp/"
    "XDG_CACHE_HOME=$resident_root/cache" "DEVELOPER_DIR=$developer" AGENTDECK_LSREGISTER=/usr/bin/false)
  go_package=./cmd/agentdeck
  go_runner=("${isolated[@]}" "GOROOT=$resident_root/goroot" "GOPATH=$resident_root/gopath"
    "GOCACHE=$resident_root/cache/go" "GOMODCACHE=$resident_root/cache/modules" "GOTMPDIR=$resident_root/tmp"
    "SDKROOT=$developer/Platforms/MacOSX.platform/Developer/SDKs/MacOSX.sdk" "CC=$clang" "CXX=${clang}++"
    GOENV=off GOFLAGS= GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off GOTELEMETRY=off
    /usr/bin/sandbox-exec -f "$resident_root/go.sb" "$resident_root/goroot/bin/go")
  xcode_runner=("${isolated[@]}" /usr/bin/sandbox-exec -f "$resident_root/build.sb" "$developer/usr/bin/xcodebuild")
  scheme=ResidentAppBuild
  private_args=(-jobs 4 -destination "platform=macOS,arch=$arch" -disableAutomaticPackageResolution -skipPackageUpdates
    "ARCHS=$arch" ONLY_ACTIVE_ARCH=YES REGISTER_WITH_LAUNCH_SERVICES=NO REGISTER_EXECUTION_POLICY_EXCEPTION=NO
    COMPILER_INDEX_STORE_ENABLE=NO "CLANG_MODULE_CACHE_PATH=$resident_root/cache/swift"
    "SWIFT_MODULE_CACHE_PATH=$resident_root/cache/swift" "SDK_STAT_CACHE_DIR=$derived_data/SDKStatCaches.noindex"
    'OTHER_SWIFT_FLAGS=$(inherited) -Xfrontend -disable-sandbox')
  if [[ $build_action == build-for-testing ]]; then
    # Only the admitted hosted desktop job uses its original standard scheme.
    scheme=AgentDeck
    # Swift Build schedules policy tasks even for XCTest bundles. Require
    # evidence that the action itself skipped registration on this runner.
    xcode_runner=("${isolated[@]}" DisableExecutionPolicyExceptionRegistration=YES "$developer/usr/bin/xcodebuild")
    private_args=(-jobs 4 -destination "platform=macOS,arch=$arch" -disableAutomaticPackageResolution
      -skipPackageUpdates "ARCHS=$arch" ONLY_ACTIVE_ARCH=YES COMPILER_INDEX_STORE_ENABLE=NO)
  fi
fi

# Perf is Release optimization plus the measurement driver; it embeds a locally
# built helper like Debug and is never packaged.
case "$configuration" in
Debug | Release | Perf) ;;
*)
  echo "AGENTDECK_APP_CONFIGURATION must be Debug, Release or Perf: $configuration" >&2
  exit 2
  ;;
esac
if [[ -n $go_tags && $configuration != Debug ]]; then
  echo "AGENTDECK_GO_TAGS requires a Debug app build" >&2
  exit 2
fi

quota_receipt=${AGENTDECK_QUOTA_FIXTURE_BUILD_RECEIPT:-}
if [[ -n $quota_receipt ]]; then
  if [[ $configuration != Debug || $go_tags != quotaacceptance || -n $resident_evidence ||
        $quota_receipt != /* || -e $quota_receipt || -L $quota_receipt ||
        -e $derived_data || -L $derived_data ]]; then
    echo "A quota fixture receipt requires a fresh Debug build directory, the quotaacceptance tag and a new receipt path." >&2
    exit 2
  fi
  quota_revision=$(git -C "$repo_root" rev-parse HEAD)
  if [[ -n $(git -C "$repo_root" status --porcelain) ]]; then
    echo "A quota fixture receipt requires a clean candidate before building." >&2
    exit 2
  fi
fi

if [[ -n $build_number && ! $build_number =~ ^[1-9][0-9]*$ ]]; then
  echo "AGENTDECK_APP_BUILD_NUMBER must be a positive integer: $build_number" >&2
  exit 2
fi

if [[ -z $resident_evidence ]] && ! xcodebuild -version >/dev/null 2>&1; then
  echo "A full Xcode installation must be selected to build AgentDeck.app." >&2
  exit 1
fi

source "$repo_root/scripts/macos-build-lock.sh"
lock_macos_build "$repo_root" "$build_root"

run_build_tool() {
  local name=$1 result=0
  shift
  if [[ -z $resident_evidence ]]; then
    macos_child "$@"
    return
  fi
  { printf 'cd %q && ' "$PWD"; printf '%q ' "$@"; printf '\n'; } > "$resident_evidence/$name.command"
  printf '%s\0' "$@" > "$resident_evidence/$name.argv"
  if [[ $build_action == build-for-testing && $name == app-build ]]; then
    # Ownership passes to the outer cleanup before Xcode can produce a bundle.
    printf '%s\n' "$app" > "$resident_evidence/app-build.started"
  fi
  macos_child "$@" > "$resident_evidence/$name.log" 2>&1 || result=$?
  printf '%s\n' "$result" > "$resident_evidence/$name.exit"
  return "$result"
}

app="$derived_data/Build/Products/$configuration/AgentDeck.app"
debug_staging=
# Bundles this run produced.
produced=()
cleanup() {
  [[ -z $debug_staging ]] || rm -rf "$debug_staging"
  [[ ${#produced[@]} -eq 0 ]] || macos_child bash "$repo_root/scripts/unregister-macos-bundles.sh" "${produced[@]}" || true
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

xcodebuild_arguments=(
  -project "$project"
  -scheme "$scheme"
  -configuration "$configuration"
  -derivedDataPath "$derived_data"
  CODE_SIGNING_ALLOWED=NO
  CODE_SIGNING_REQUIRED=NO
  CODE_SIGN_IDENTITY=
)
if [[ -n $resident_evidence ]]; then
  xcodebuild_arguments+=("${private_args[@]}")
fi

if [[ $configuration == Release ]]; then
  arm64_helper="$dist_dir/agentdeck_darwin_arm64"
  amd64_helper="$dist_dir/agentdeck_darwin_amd64"
  for source_binary in "$arm64_helper" "$amd64_helper"; do
    if [[ ! -f $source_binary ]]; then
      echo "missing release helper build: $source_binary (run \`make build-all\` first)" >&2
      exit 1
    fi
    helper_build=$("${go_runner[@]}" version -m "$source_binary")
    helper_tags=$(awk -F '\t' '$2 == "build" && $3 ~ /^-tags=/ { sub(/^-tags=/, "", $3); gsub(/ /, ",", $3); print $3 }' <<< "$helper_build")
    case ",$helper_tags," in
      *,quotaacceptance,*|*,pricingacceptance,*)
        echo "Release helper contains an acceptance build tag: $source_binary" >&2
        exit 1
        ;;
    esac
  done
  lipo -create -output "$helper" "$arm64_helper" "$amd64_helper"
  chmod 0755 "$helper"
  helper_architectures=$(lipo -archs "$helper")
  for architecture in arm64 x86_64; do
    if ! grep -Fw "$architecture" <<<"$helper_architectures" >/dev/null; then
      echo "universal helper is missing $architecture: $helper_architectures" >&2
      exit 1
    fi
  done
  xcodebuild_arguments+=(ARCHS="arm64 x86_64" ONLY_ACTIVE_ARCH=NO)
  if [[ -n ${AGENTDECK_APP_VERSION:-} ]]; then
    xcodebuild_arguments+=("AGENTDECK_MARKETING_VERSION=$AGENTDECK_APP_VERSION")
  fi
  if [[ -n $build_number ]]; then
    xcodebuild_arguments+=("AGENTDECK_PROJECT_VERSION=$build_number")
  fi
else
  # Go refuses to replace an existing universal Mach-O with a single-arch
  # debug executable. Build at a fresh same-directory path, then atomically
  # replace the generated helper so Release -> Debug verification is repeatable.
  debug_staging=$(mktemp -d "$(dirname "$helper")/.agentdeck-debug.XXXXXX")
  go_build_arguments=(-mod=vendor -trimpath)
  if [[ -n $go_tags ]]; then
    go_build_arguments+=(-tags "$go_tags")
  fi
  run_build_tool go-build "${go_runner[@]}" build "${go_build_arguments[@]}" -o "$debug_staging/agentdeck" "$go_package"
  mv -f "$debug_staging/agentdeck" "$helper"
  rmdir "$debug_staging"
fi

if [[ -n $resident_evidence ]]; then
  run_build_tool go-helper-buildinfo "${go_runner[@]}" version -m "$helper"
  "$resident_python" -I -S -B "$resident_guard" pin-helper "$resident_root" "$resident_evidence"
  printf '%s\0' "$developer/usr/bin/xcodebuild" "${xcodebuild_arguments[@]}" "$build_action" > "$resident_evidence/app-native.argv"
fi
run_build_tool app-build "${xcode_runner[@]}" "${xcodebuild_arguments[@]}" "$build_action"
# The outer resident harness verifies the private App-only output and owns
# its cleanup. The ordinary Widget validation and bundle cleanup never run.
if [[ -z $resident_evidence ]]; then
  produced=("$app" "${app%/*}/AgentDeckWidget.appex")
elif [[ $build_action != build-for-testing ]]; then
  exit 0
fi

embedded_helper="$app/Contents/Helpers/agentdeck"
if [[ ! -x "$embedded_helper" ]]; then
  echo "$configuration app build did not embed agentdeck helper: $embedded_helper" >&2
  exit 1
fi

app_binary="$app/Contents/MacOS/AgentDeck"
if ! otool -L "$app_binary" | grep -Fq '@rpath/AgentDeckShared.framework/Versions/A/AgentDeckShared'; then
  echo "Built app does not load its embedded AgentDeckShared framework through @rpath." >&2
  otool -L "$app_binary" >&2
  exit 1
fi

if [[ $configuration == Release ]]; then
  widget="$app/Contents/PlugIns/AgentDeckWidget.appex"
  framework_info="$app/Contents/Frameworks/AgentDeckShared.framework/Resources/Info.plist"
  if [[ ! -d $widget ]]; then
    echo "Release app build did not embed the widget extension: $widget" >&2
    exit 1
  fi
  if [[ ! -f $framework_info ]]; then
    echo "Release app build did not embed AgentDeckShared metadata: $framework_info" >&2
    exit 1
  fi
  if [[ -n $build_number ]]; then
    for plist in \
      "$app/Contents/Info.plist" \
      "$widget/Contents/Info.plist" \
      "$framework_info"; do
      actual_build=$(plutil -extract CFBundleVersion raw -o - "$plist")
      if [[ $actual_build != "$build_number" ]]; then
        echo "bundle build $actual_build in $plist does not match candidate build $build_number" >&2
        exit 1
      fi
    done
  fi
  # A universal App that ships a single-architecture binary is an Intel or
  # Apple silicon release that only reports itself as universal.
  for binary in "$app_binary" "$embedded_helper" "$widget/Contents/MacOS/AgentDeckWidget"; do
    binary_architectures=$(lipo -archs "$binary")
    for architecture in arm64 x86_64; do
      if ! grep -Fw "$architecture" <<<"$binary_architectures" >/dev/null; then
        echo "release binary $binary is missing $architecture: $binary_architectures" >&2
        exit 1
      fi
    done
  done
fi

macos_child bash "$repo_root/scripts/check-macos-widget-intents.sh" "$app"
if [[ -n $quota_receipt ]]; then
  bash "$repo_root/scripts/run-quota-stability-acceptance.sh" record-build \
    --candidate "$quota_revision" --debug-app "$app" --out "$quota_receipt"
fi
printf '%s\n' "Unsigned $configuration AgentDeck.app built at $app"
