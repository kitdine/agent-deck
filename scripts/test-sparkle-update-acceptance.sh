#!/usr/bin/env bash
set -euo pipefail
# Key material passes through this script; never trace it, even under bash -x.
set +x

# Runs the Sparkle update acceptance of docs/topics/auto-update (task 8).
#
#   build     packages two Developer ID signed candidates and the counterexample
#             ZIPs. The workflow deletes the certificate keychain afterwards.
#   run       replaces the installed App for real, one scenario after another.
#   rehearse  the ad-hoc controls and diagnostics on a disposable runner.
#   restore-rehearsal  removes an interrupted diagnostic job or copied App.
#   restore   puts back the authorization rights a stopped run left open. The
#             workflow always calls it when such a record exists.
#
# A real replacement needs a disposable machine, so every step runs only on a
# GitHub-hosted runner. There is no override.
if [[ ${GITHUB_ACTIONS:-} != true || ${RUNNER_ENVIRONMENT:-} != github-hosted ]]; then
  echo "refused: the update acceptance runs only on a GitHub-hosted runner" >&2
  echo "(GITHUB_ACTIONS=true and RUNNER_ENVIRONMENT=github-hosted); there is no override" >&2
  exit 3
fi

usage() {
  cat >&2 <<'USAGE'
usage: test-sparkle-update-acceptance.sh build --work-dir <dir> --sign-identity <Developer ID>
       test-sparkle-update-acceptance.sh run --work-dir <dir> [--scenario <name>]
       test-sparkle-update-acceptance.sh rehearse --work-dir <dir>
       test-sparkle-update-acceptance.sh restore --work-dir <dir>
       test-sparkle-update-acceptance.sh restore-rehearsal --work-dir <dir>
USAGE
  exit 2
}

[[ $# -ge 1 ]] || usage
mode=$1
shift
work_dir=
identity=
scenario=
while [[ $# -gt 0 ]]; do
  [[ $# -ge 2 && -n $2 ]] || usage
  case "$mode:$1" in
  build:--work-dir | run:--work-dir | rehearse:--work-dir | restore:--work-dir | restore-rehearsal:--work-dir) work_dir=$2 ;;
  build:--sign-identity) identity=$2 ;;
  run:--scenario) scenario=$2 ;;
  *) usage ;;
  esac
  shift 2
done
[[ -n $work_dir ]] || usage
case "$mode" in
build)
  # The ad-hoc identity cannot load Sparkle.framework under the hardened
  # runtime, so a build signed with it could never be accepted.
  [[ -n $identity && $identity != - ]] || usage
  ;;
rehearse) identity=- ;;
run | restore | restore-rehearsal) ;;
*) usage ;;
esac

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
helper="$root/scripts/sparkle_update_acceptance.py"
old_tag=v0.11.0
new_tag=v0.11.2

if [[ $mode == restore || $mode == restore-rehearsal ]]; then
  exec python3 -B "$helper" "$mode" --work-dir "$work_dir"
fi
if [[ $mode == run ]]; then
  [[ -f $work_dir/build.json ]] || { echo "run needs a completed build in $work_dir" >&2; exit 1; }
  arguments=(run --work-dir "$work_dir")
  if [[ -n $scenario ]]; then
    arguments+=(--scenario "$scenario")
  fi
  exec python3 -B "$helper" "${arguments[@]}"
fi

# Scan the candidate checkout before preparing the build or rehearsal.
python3 -B "$helper" check-foreground-sessions
[[ ! -e $work_dir ]] || { echo "the work directory must not exist yet: $work_dir" >&2; exit 1; }
umask 077
mkdir -p "$work_dir/candidates/old" "$work_dir/candidates/new" "$work_dir/feed" "$work_dir/evidence"
work_dir=$(cd "$work_dir" && pwd)
keys="$work_dir/keys"
mkdir "$keys"
trap 'rm -rf "$keys"' EXIT

# render-appcast.sh pins and verifies the Sparkle tool archive.
source "$root/scripts/render-appcast.sh"
prepare_sparkle_archive "$keys"
export AGENTDECK_SPARKLE_TOOLS_ARCHIVE="$keys/$sparkle_archive"
tar -xf "$AGENTDECK_SPARKLE_TOOLS_ARCHIVE" -C "$keys" ./bin/generate_keys ./bin/sign_update

# One throwaway EdDSA pair, as in the release preflight: generate_keys writes to
# the default keychain, so a disposable one takes its place for that moment.
generate_test_keys() (
  original_default=$(security default-keychain -d user | sed -E 's/^[[:space:]]*"([^"]+)"[[:space:]]*$/\1/')
  original_keychains=()
  while IFS= read -r entry; do
    entry=${entry#*\"}
    entry=${entry%\"}
    if [[ -n $entry ]]; then
      original_keychains+=("$entry")
    fi
  done < <(security list-keychains -d user)
  [[ -n $original_default && -f $original_default && ${#original_keychains[@]} -gt 0 ]]
  keychain="$keys/sparkle.keychain-db"
  password=$(openssl rand -hex 32)
  restore_keychains() {
    local status=$?
    trap - EXIT
    security default-keychain -d user -s "$original_default" || status=1
    security list-keychains -d user -s "${original_keychains[@]}" || status=1
    if [[ -f $keychain ]]; then
      security delete-keychain "$keychain" || status=1
    fi
    exit "$status"
  }
  trap restore_keychains EXIT
  security create-keychain -p "$password" "$keychain"
  security unlock-keychain -p "$password" "$keychain"
  security list-keychains -d user -s "$keychain"
  security default-keychain -d user -s "$keychain"
  account=agentdeck-update-acceptance
  "$keys/bin/generate_keys" --account "$account" >/dev/null
  "$keys/bin/generate_keys" --account "$account" -p >"$keys/public-ed-key.txt"
  "$keys/bin/generate_keys" --account "$account" -x "$keys/private-ed-key.txt" >/dev/null
)
generate_test_keys

port=$(python3 -B "$helper" port)
commit=$(git -C "$root" rev-parse HEAD)

# The same build and packaging path as a release, in its test mode. Only the
# version, the loopback feed, and the test key differ; it is not notarized.
package_candidate() (
  # A candidate will also run as a regular user after being assigned to root.
  # Keep the outer work and key directories private, not the bundle contents.
  umask 022
  local tag=$1 slot=$2 dist="$work_dir/dist-$2"
  make -C "$root" build-macos-release VERSION="$tag" COMMIT="$commit" BRANCH=update-acceptance \
    APP_VERSION="${tag#v}" APP_BUILD_NUMBER="$(bash "$root/scripts/macos-build-number.sh" "$tag")" DIST_DIR="$dist"
  AGENTDECK_SIGN_IDENTITY="$identity" AGENTDECK_SKIP_NOTARIZATION=1 \
    AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
    AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$keys/public-ed-key.txt" \
    AGENTDECK_SPARKLE_FEED_URL="http://localhost:$port/appcast.xml" \
    make -C "$root" package-macos-app VERSION="$tag" DIST_DIR="$dist"
  ditto -x -k "$dist/sparkle-test/AgentDeck_${tag}_universal.zip" "$work_dir/candidates/$slot"
  codesign --verify --deep --strict "$work_dir/candidates/$slot/AgentDeck.app"
)
package_candidate "$old_tag" old
package_candidate "$new_tag" new

zip_name="AgentDeck_${new_tag}_universal.zip"
new_zip="$work_dir/dist-new/sparkle-test/$zip_name"
export AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX="http://localhost:$port/"
printf '## Update acceptance\n\nIsolated Sparkle candidate %s.\n' "$new_tag" >"$keys/release-notes.md"
mkdir "$work_dir/feed/good" "$work_dir/feed/bad-signature" "$work_dir/feed/bad-code"
cp "$new_zip" "$work_dir/feed/good/$zip_name"
bash "$root/scripts/render-appcast.sh" "$new_tag" "$new_zip" "$keys/release-notes.md" "$work_dir/feed/good" \
  <"$keys/private-ed-key.txt"
bash "$root/scripts/render-appcast.sh" --verify "$new_tag" "$new_zip" "$work_dir/feed/good/appcast.xml" \
  <"$keys/private-ed-key.txt"

# Counterexample 1: the same ZIP and signing identity, an invalid signature.
cp "$new_zip" "$work_dir/feed/bad-signature/$zip_name"
python3 -B "$helper" counterexample signature "$work_dir/feed/good/appcast.xml" "$work_dir/feed/bad-signature/appcast.xml"

# Counterexample 2: a validly signed ZIP whose App no longer matches its seal.
mkdir "$keys/tampered"
ditto -x -k "$new_zip" "$keys/tampered"
printf '\ntampered\n' >>"$keys/tampered/AgentDeck.app/Contents/Resources/ThirdPartyNotices.txt"
if codesign --verify --deep --strict "$keys/tampered/AgentDeck.app" 2>/dev/null; then
  echo "the tampered App still verifies" >&2
  exit 1
fi
bad_zip="$work_dir/feed/bad-code/$zip_name"
ditto -c -k --keepParent "$keys/tampered/AgentDeck.app" "$bad_zip"
# Sparkle reads the key from stdin only when no file named "-" is in its cwd.
(cd "$keys" && ./bin/sign_update -p --ed-key-file - "$bad_zip" <"$keys/private-ed-key.txt") |
  python3 -B "$helper" counterexample code "$work_dir/feed/good/appcast.xml" "$work_dir/feed/bad-code/appcast.xml" \
    --archive "$bad_zip"
bash "$root/scripts/render-appcast.sh" --verify "$new_tag" "$bad_zip" "$work_dir/feed/bad-code/appcast.xml" \
  <"$keys/private-ed-key.txt"

# The private key has no further use; no scenario can reach it.
rm -rf "$keys"

# The runner writes unique markers into the same log as Sparkle and WidgetKit.
xcrun clang -Wall -Wextra -Werror "$root/scripts/sparkle-acceptance-log-boundary.c" -o "$work_dir/log-boundary"
xcrun swiftc -warnings-as-errors "$root/scripts/sparkle-acceptance-resolver.swift" -o "$work_dir/resolver-control"

# Ad-hoc is enough for the test runner: it is not a candidate.
xcodebuild build-for-testing -project "$root/apps/macos/AgentDeck.xcodeproj" -scheme AgentDeckUpdateAcceptance \
  -destination platform=macOS -derivedDataPath "$work_dir/ui-derived-data" CODE_SIGN_IDENTITY=-

team=$(codesign --display --verbose=4 "$work_dir/candidates/new/AgentDeck.app" 2>&1 | sed -n 's/^TeamIdentifier=//p')
digest() { shasum -a 256 "$1" | cut -d' ' -f1; }
jq -n --arg port "$port" --arg commit "$commit" --arg team "$team" \
  --arg xcode "$(xcodebuild -version | paste -sd ' ' -)" \
  --arg old_build "$(plutil -extract CFBundleVersion raw -o - "$work_dir/candidates/old/AgentDeck.app/Contents/Info.plist")" \
  --arg new_build "$(plutil -extract CFBundleVersion raw -o - "$work_dir/candidates/new/AgentDeck.app/Contents/Info.plist")" \
  --arg sparkle "$(plutil -extract CFBundleShortVersionString raw -o - \
    "$work_dir/candidates/new/AgentDeck.app/Contents/Frameworks/Sparkle.framework/Resources/Info.plist")" \
  --arg old_sha256 "$(digest "$work_dir/dist-old/sparkle-test/AgentDeck_${old_tag}_universal.zip")" \
  --arg new_sha256 "$(digest "$new_zip")" \
  '{port: $port, commit: $commit, team: $team, xcode: $xcode, sparkle: $sparkle,
    old_build: $old_build, new_build: $new_build, old_sha256: $old_sha256, new_sha256: $new_sha256}' \
  >"$work_dir/build.json"

if [[ $mode == rehearse ]]; then
  exec python3 -B "$helper" rehearse --work-dir "$work_dir"
fi
