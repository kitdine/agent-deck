#!/usr/bin/env bash
set -euo pipefail

# Signs an already built AgentDeck.app inside-out, assembles the direct-download
# and Cask artifacts from it, and invokes notarization and stapling.
#
# It performs no release action of its own: it uploads nothing, publishes
# nothing, and reaches no Apple service unless a notarization credential is
# supplied deliberately. An isolated test drives the whole path with an ad-hoc
# identity and a stubbed notary tool, which is why every external command is an
# overridable variable rather than a hardcoded invocation.
#
# Every package carries the Sparkle update feed and public key, written into the
# App's Info.plist before anything is signed. By default (production mode) they
# are the fixed release feed and the key committed at
# packaging/sparkle/public-ed-key.txt, located relative to this script so no
# variable can substitute another production key. Test mode is only for isolated
# rehearsal: AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 together with a test key file
# (AGENTDECK_SPARKLE_PUBLIC_KEY_FILE) and a loopback feed
# (AGENTDECK_SPARKLE_FEED_URL), with every artifact under <dist-dir>/sparkle-test/.

usage() {
  echo "usage: package-macos-app.sh <app-path> <version-tag> <dist-dir>" >&2
  exit 2
}

if [[ $# -ne 3 ]]; then
  usage
fi

app=$1
tag=$2
dist_dir=$3
repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

if [[ ! -d $app ]]; then
  echo "app bundle does not exist: $app" >&2
  exit 1
fi
if [[ ! $tag =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.(0|[1-9][0-9]*))?$ ]]; then
  echo "desktop packaging requires a stable or rc.N semantic version tag: $tag" >&2
  exit 2
fi

version=${tag#v}
identity=${AGENTDECK_SIGN_IDENTITY:--}
entitlements_root=${AGENTDECK_ENTITLEMENTS_DIR:-"$repo_root/apps/macos"}
app_entitlements="$entitlements_root/AgentDeck.entitlements"
widget_entitlements="$entitlements_root/AgentDeckWidget.entitlements"
codesign_tool=${AGENTDECK_CODESIGN:-/usr/bin/codesign}
notary_tool=${AGENTDECK_NOTARY_TOOL:-}
stapler_tool=${AGENTDECK_STAPLER:-}
assess_tool=${AGENTDECK_SPCTL:-/usr/sbin/spctl}
skip_notarization=${AGENTDECK_SKIP_NOTARIZATION:-0}
notary_profile=${AGENTDECK_NOTARY_PROFILE:-}
notary_keychain=${AGENTDECK_NOTARY_KEYCHAIN:-}
app_group=${AGENTDECK_APP_GROUP:-N2FZ2FNRTU.group.com.kitdine.agentdeck}

for tool in ditto hdiutil lipo plutil shasum; do
  if ! command -v "$tool" >/dev/null 2>&1; then
    echo "required packaging tool not found: $tool" >&2
    exit 1
  fi
done

# Sparkle update feed and key. Both modes are resolved and validated here,
# before any output directory exists, so a refused run leaves nothing behind.
production_feed_url=https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml
production_key_file="$repo_root/packaging/sparkle/public-ed-key.txt"
# A Sparkle public key is a raw 32-byte Ed25519 key in base64.
ed_public_key_pattern='^[A-Za-z0-9+/]{43}=$'
loopback_feed_pattern='^https?://(127\.0\.0\.1|\[::1\]|localhost)(:[0-9]{1,5})?(/[^[:space:]]*)?$'

# Prints the key held in $2; refuses a missing, empty, or malformed file. The
# key itself is never echoed into a diagnostic.
read_sparkle_public_key() {
  local key_role=$1 key_path=$2 key_content
  if [[ ! -f $key_path ]]; then
    echo "$key_role Sparkle public key file does not exist: $key_path" >&2
    exit 1
  fi
  key_content=$(cat "$key_path")
  if [[ -z ${key_content//[[:space:]]/} ]]; then
    echo "$key_role Sparkle public key file is empty: $key_path" >&2
    exit 1
  fi
  if [[ ! $key_content =~ $ed_public_key_pattern ]]; then
    echo "$key_role Sparkle public key file does not hold one base64 Ed25519 public key: $key_path" >&2
    exit 1
  fi
  printf '%s' "$key_content"
}

if [[ ${AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE-} == 1 ]]; then
  sparkle_mode=test
  if [[ -z ${AGENTDECK_SPARKLE_PUBLIC_KEY_FILE-} || -z ${AGENTDECK_SPARKLE_FEED_URL-} ]]; then
    echo "Sparkle test mode requires both AGENTDECK_SPARKLE_PUBLIC_KEY_FILE and AGENTDECK_SPARKLE_FEED_URL" >&2
    exit 1
  fi
  sparkle_feed_url=$AGENTDECK_SPARKLE_FEED_URL
  if [[ $sparkle_feed_url == "$production_feed_url" ]]; then
    echo "Sparkle test mode refuses the production feed URL" >&2
    exit 1
  fi
  if [[ ! $sparkle_feed_url =~ $loopback_feed_pattern ]]; then
    echo "Sparkle test mode accepts only an http or https feed on 127.0.0.1, [::1], or localhost: $sparkle_feed_url" >&2
    exit 1
  fi
  sparkle_public_key=$(read_sparkle_public_key test "$AGENTDECK_SPARKLE_PUBLIC_KEY_FILE")
  # Before the production key is committed there is nothing to collide with.
  if [[ -f $production_key_file && $(cat "$production_key_file") == "$sparkle_public_key" ]]; then
    echo "Sparkle test mode refuses a test key equal to the production key" >&2
    exit 1
  fi
  # Test artifacts never take the release file names in the release directory.
  dist_dir="$dist_dir/sparkle-test"
else
  sparkle_mode=production
  present_test_variables=
  if [[ -n ${AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE+set} ]]; then
    present_test_variables="$present_test_variables AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE"
  fi
  if [[ -n ${AGENTDECK_SPARKLE_PUBLIC_KEY_FILE+set} ]]; then
    present_test_variables="$present_test_variables AGENTDECK_SPARKLE_PUBLIC_KEY_FILE"
  fi
  if [[ -n ${AGENTDECK_SPARKLE_FEED_URL+set} ]]; then
    present_test_variables="$present_test_variables AGENTDECK_SPARKLE_FEED_URL"
  fi
  if [[ -n $present_test_variables ]]; then
    echo "Sparkle production packaging refuses test variables:$present_test_variables" >&2
    exit 1
  fi
  sparkle_feed_url=$production_feed_url
  sparkle_public_key=$(read_sparkle_public_key production "$production_key_file")
fi

app=$(cd "$app" && pwd)

helper="$app/Contents/Helpers/agentdeck"
widget="$app/Contents/PlugIns/AgentDeckWidget.appex"
frameworks="$app/Contents/Frameworks"
info_plist="$app/Contents/Info.plist"
widget_info_plist="$widget/Contents/Info.plist"

for required in "$helper" "$widget" "$info_plist" "$widget_info_plist"; do
  if [[ ! -e $required ]]; then
    echo "app bundle is missing $required" >&2
    exit 1
  fi
done

resolve_sparkle_version_dir() {
  local sparkle_root=$1 sparkle_version sparkle_current sparkle_component
  if [[ ! -d $sparkle_root ]]; then
    echo "app bundle is missing Sparkle.framework: $sparkle_root" >&2
    exit 1
  fi
  if [[ ! -L $sparkle_root/Versions/Current ]]; then
    echo "Sparkle.framework has no Versions/Current link: $sparkle_root" >&2
    exit 1
  fi
  sparkle_version=$(readlink "$sparkle_root/Versions/Current")
  if [[ ! $sparkle_version =~ ^[A-Za-z0-9]+$ ]]; then
    echo "Sparkle.framework Versions/Current does not name a version directory: $sparkle_version" >&2
    exit 1
  fi
  sparkle_current="$sparkle_root/Versions/$sparkle_version"
  # XPC services are optional for the non-sandboxed host. The library and
  # both updater executables are required in every package.
  for sparkle_component in Sparkle Autoupdate Updater.app/Contents/MacOS/Updater; do
    if [[ ! -f $sparkle_current/$sparkle_component ]]; then
      echo "Sparkle.framework is missing $sparkle_component: $sparkle_current" >&2
      exit 1
    fi
  done
  printf '%s\n' "$sparkle_current"
}

# Check the complete required layout before changing the app or output directory.
sparkle_current=$(resolve_sparkle_version_dir "$frameworks/Sparkle.framework")

# 1. Preconditions. Notarization inputs are resolved before anything is signed
# or assembled, so a missing credential refuses the run instead of leaving an
# unnotarized DMG on disk that looks like a release artifact.
if [[ $skip_notarization != 1 ]]; then
  if [[ -z $notary_tool ]]; then
    notary_tool="xcrun notarytool"
  fi
  if [[ -z $stapler_tool ]]; then
    stapler_tool="xcrun stapler"
  fi
  if [[ -z $notary_profile ]]; then
    echo "notarization requires AGENTDECK_NOTARY_PROFILE, or an explicit AGENTDECK_SKIP_NOTARIZATION=1" >&2
    exit 1
  fi
  # A profile stored into a non-default keychain is only readable when the same
  # keychain is named on the submit side too. Resolving it here means a caller
  # that stored the credential somewhere that no longer exists is refused before
  # anything is signed, rather than at the upload.
  if [[ -n $notary_keychain && ! -f $notary_keychain ]]; then
    echo "notarization keychain does not exist: $notary_keychain" >&2
    exit 1
  fi
  if [[ $identity == - ]]; then
    echo "notarization requires a Developer ID identity, not the ad-hoc identity" >&2
    exit 1
  fi
fi

# 2. Version identity. The App, its embedded helper, and the tag must agree
# before any signature is applied, because a signed mismatch is a released
# mismatch.
bundle_version=$(plutil -extract CFBundleShortVersionString raw -o - "$info_plist")
if [[ $bundle_version != "$version" ]]; then
  echo "app bundle version $bundle_version does not match release tag $tag" >&2
  exit 1
fi
bundle_build=$(plutil -extract CFBundleVersion raw -o - "$info_plist")
widget_build=$(plutil -extract CFBundleVersion raw -o - "$widget_info_plist")
if [[ ! $bundle_build =~ ^[1-9][0-9]*$ ]]; then
  echo "app bundle build must be a positive integer: $bundle_build" >&2
  exit 1
fi
if [[ $widget_build != "$bundle_build" ]]; then
  echo "widget bundle build $widget_build does not match app build $bundle_build" >&2
  exit 1
fi
helper_identity=$("$helper" --format json version)
if ! grep -F "\"version\":\"$tag\"" <<<"$helper_identity" >/dev/null; then
  echo "embedded helper does not report release version $tag: $helper_identity" >&2
  exit 1
fi

mkdir -p "$dist_dir"
dist_dir=$(cd "$dist_dir" && pwd)

# The update keys are part of what the App signature seals, so they are written
# now and the plist is not touched again once signing starts. Stable and RC
# packages both carry them, so an RC install also receives the next release.
plutil -replace SUFeedURL -string "$sparkle_feed_url" "$info_plist"
plutil -replace SUPublicEDKey -string "$sparkle_public_key" "$info_plist"
printf 'Sparkle %s mode: feed %s\n' "$sparkle_mode" "$sparkle_feed_url"

# 3. Shell completions. The Cask exposes these from inside the bundle, so they
# are packaged rather than generated on the installing machine.
completions="$app/Contents/Resources/completions"
rm -rf "$completions"
mkdir -p "$completions"
"$helper" completion bash >"$completions/agentdeck.bash"
"$helper" completion zsh >"$completions/agentdeck.zsh"
"$helper" completion fish >"$completions/agentdeck.fish"
chmod 0644 "$completions"/agentdeck.*
for shell in bash zsh fish; do
  if [[ ! -s "$completions/agentdeck.$shell" ]]; then
    echo "packaged $shell completion is empty" >&2
    exit 1
  fi
done

# 4. Signing, strictly inside-out: nested code must already be sealed when the
# enclosing signature is computed, or the enclosing seal records nothing.
# Nothing is signed with --deep: each nested item is signed on its own.
sign() {
  local target=$1
  local entitlements=${2:-}
  local preserve_entitlements=${3:-0}
  local arguments=(--force --sign "$identity" --options runtime --generate-entitlement-der)
  if [[ $identity == - ]]; then
    # An ad-hoc signature cannot carry a secure timestamp; a real identity must.
    arguments+=(--timestamp=none)
  else
    arguments+=(--timestamp)
  fi
  if [[ -n $entitlements ]]; then
    arguments+=(--entitlements "$entitlements")
  fi
  if [[ $preserve_entitlements == 1 ]]; then
    arguments+=(--preserve-metadata=entitlements)
  fi
  "$codesign_tool" "${arguments[@]}" "$target"
}

# Sparkle's nested code is signed before the framework that contains it, as
# Sparkle's code-signing guide requires: the XPC services (Downloader.xpc keeps
# its own entitlements), Autoupdate, and Updater.app inside the current version.
sign_sparkle_components() {
  local sparkle_current=$1 sparkle_service
  if [[ -d $sparkle_current/XPCServices ]]; then
    while IFS= read -r sparkle_service; do
      if [[ $(basename "$sparkle_service") == Downloader.xpc ]]; then
        sign "$sparkle_service" "" 1
      else
        sign "$sparkle_service"
      fi
    done < <(find "$sparkle_current/XPCServices" -mindepth 1 -maxdepth 1 -name '*.xpc' -print | LC_ALL=C sort)
  fi
  sign "$sparkle_current/Autoupdate"
  sign "$sparkle_current/Updater.app"
}

resolved_widget_entitlements="$dist_dir/AgentDeckWidget.resolved.entitlements"
resolved_app_entitlements="$dist_dir/AgentDeck.resolved.entitlements"
for pair in "$widget_entitlements:$resolved_widget_entitlements" "$app_entitlements:$resolved_app_entitlements"; do
  source_file=${pair%%:*}
  target_file=${pair##*:}
  sed "s|\$(AGENTDECK_APP_GROUP)|$app_group|g" "$source_file" >"$target_file"
  plutil -lint "$target_file" >/dev/null
done

sign "$helper"
if [[ -d $frameworks ]]; then
  while IFS= read -r framework; do
    if [[ $(basename "$framework") == Sparkle.framework ]]; then
      sign_sparkle_components "$sparkle_current"
    fi
    sign "$framework"
  done < <(find "$frameworks" -mindepth 1 -maxdepth 1 -name '*.framework' -print | LC_ALL=C sort)
fi
sign "$widget" "$resolved_widget_entitlements"
sign "$app" "$resolved_app_entitlements"

"$codesign_tool" --verify --deep --strict --verbose=2 "$app"
"$codesign_tool" --display --entitlements - "$widget" |
  grep -F "$app_group" >/dev/null
# Read back, never rewrite: the sealed plist must carry what was resolved above.
if [[ $(plutil -extract SUFeedURL raw -o - "$info_plist") != "$sparkle_feed_url" ||
      $(plutil -extract SUPublicEDKey raw -o - "$info_plist") != "$sparkle_public_key" ]]; then
  echo "signed app bundle does not carry the resolved Sparkle feed and public key" >&2
  exit 1
fi

# 5. Direct-download and Cask artifacts. Both carry the same bundle, so a user
# who downloads the DMG and a user who installs the Cask run the same code.
dmg="$dist_dir/AgentDeck_${tag}_universal.dmg"
zip_archive="$dist_dir/AgentDeck_${tag}_universal.zip"
checksums="$dist_dir/AgentDeck_${tag}_checksums.txt"
package_root=$(mktemp -d "${TMPDIR:-/tmp}/agentdeck-macos-package.XXXXXX")
staging="$package_root/dmg"
bundle_notary_archive="$package_root/AgentDeck_${tag}_bundle-notarization.zip"
mkdir -p "$staging"
trap 'rm -rf "$package_root"' EXIT

rm -f "$dmg" "$zip_archive"

# 6. Bundle notarization and stapling. Missing credentials fail closed rather than
# silently producing an unnotarized artifact that looks released.
#
# A scratch ZIP is only a carrier for notarytool. Stapling the bundle before it
# enters the DMG makes the Cask-installed copy self-sufficient for first launch
# offline; the published ZIP is assembled from the same amended bundle later.
notary_keychain_argument=()
if [[ -n $notary_keychain ]]; then
  notary_keychain_argument=(--keychain "$notary_keychain")
fi
if [[ $skip_notarization == 1 ]]; then
  printf '%s\n' "notarization skipped by AGENTDECK_SKIP_NOTARIZATION=1"
else
  ditto -c -k --keepParent "$app" "$bundle_notary_archive"
  # shellcheck disable=SC2086
  $notary_tool submit "$bundle_notary_archive" --keychain-profile "$notary_profile" \
    ${notary_keychain_argument[@]+"${notary_keychain_argument[@]}"} --wait
  # shellcheck disable=SC2086
  $stapler_tool staple "$app"
  # shellcheck disable=SC2086
  $stapler_tool validate "$app"
fi

# 7. The DMG is built from the already-stapled bundle, then submitted and stapled
# independently because its ticket is keyed to the finished disk image.
ditto "$app" "$staging/AgentDeck.app"
hdiutil create -quiet -srcfolder "$staging" -volname "AgentDeck $version" \
  -fs HFS+ -format UDZO -ov "$dmg"
if [[ $skip_notarization != 1 ]]; then
  # shellcheck disable=SC2086
  $notary_tool submit "$dmg" --keychain-profile "$notary_profile" \
    ${notary_keychain_argument[@]+"${notary_keychain_argument[@]}"} --wait
  # shellcheck disable=SC2086
  $stapler_tool staple "$dmg"
  # shellcheck disable=SC2086
  $stapler_tool validate "$dmg"
fi

# 8. The ZIP is assembled last from the same stapled bundle copied into the DMG.
ditto -c -k --keepParent "$app" "$zip_archive"

# 9. Gatekeeper assessment. Its verdict is reported for every build; only a
# release run requires it to pass, because an ad-hoc or unnotarized bundle is
# correctly rejected and that rejection is itself the observable behavior.
assessment_status=0
assessment=$("$assess_tool" --assess --type execute --verbose=4 "$app" 2>&1) || assessment_status=$?
printf '%s\n' "$assessment"
if [[ ${AGENTDECK_REQUIRE_GATEKEEPER:-0} == 1 && $assessment_status -ne 0 ]]; then
  echo "Gatekeeper assessment failed for $app" >&2
  exit 1
fi

(
  cd "$dist_dir"
  shasum -a 256 "$(basename "$dmg")" "$(basename "$zip_archive")" >"$checksums"
)
rm -f "$resolved_widget_entitlements" "$resolved_app_entitlements"

printf 'packaged %s (%s, %s)\n' "$tag" "$(basename "$dmg")" "$(basename "$zip_archive")"
