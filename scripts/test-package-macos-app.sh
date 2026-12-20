#!/usr/bin/env bash
set -euo pipefail
# Do not trace fixture key handling, even if a caller runs this with bash -x.
set +x

# Isolated coverage for scripts/package-macos-app.sh: the Sparkle feed and key it
# writes before signing, the production and test-mode guards around them, where
# test-mode artifacts land, and the inside-out signing order of Sparkle's nested
# code.
#
# It needs no Homebrew, no signing identity, no keychain, and no network, and it
# neither registers nor launches an App. codesign, the notary tool, the stapler,
# spctl, and hdiutil are recording stubs, the identity is ad-hoc or a name only
# the stub sees, and the App is a synthetic bundle with a fake Sparkle.framework.
#
# The production key is read from packaging/sparkle/public-ed-key.txt next to the
# packaging script, and no variable can point production mode elsewhere. So each
# case runs a copy of the script inside a fixture repository root under this
# run's temporary directory, holding a key generated for this run (or none).

root=$(cd "$(dirname "$0")/.." && pwd)
# Only the tools macOS ships: no version-manager shim (several resolve their
# configuration through HOME, which this test replaces) and no Homebrew tool.
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
temporary=$(mktemp -d "${TMPDIR:-/tmp}/agentdeck-test-package.XXXXXX")
temporary=$(cd "$temporary" && pwd -P)
trap 'rm -rf "$temporary"' EXIT
mkdir -p "$temporary/home" "$temporary/tmp"
export HOME="$temporary/home" CFFIXED_USER_HOME="$temporary/home" TMPDIR="$temporary/tmp"
# Nothing from the caller's environment may choose a mode or a tool.
unset AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE AGENTDECK_SPARKLE_PUBLIC_KEY_FILE AGENTDECK_SPARKLE_FEED_URL
unset AGENTDECK_SIGN_IDENTITY AGENTDECK_ENTITLEMENTS_DIR AGENTDECK_CODESIGN AGENTDECK_NOTARY_TOOL
unset AGENTDECK_STAPLER AGENTDECK_SPCTL AGENTDECK_SKIP_NOTARIZATION AGENTDECK_NOTARY_PROFILE
unset AGENTDECK_NOTARY_KEYCHAIN AGENTDECK_APP_GROUP AGENTDECK_REQUIRE_GATEKEEPER

# The packaging script must run under the bash macOS ships.
packaging_bash=/bin/bash
production_feed=https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml
test_feed=http://127.0.0.1:9/appcast.xml
app_group=N2FZ2FNRTU.group.com.kitdine.agentdeck

test_fail() {
  echo "FAIL: $*" >&2
  exit 1
}

assert_equal() {
  [[ $2 == "$3" ]] || test_fail "$1 (expected $2, got $3)"
}

# A raw 32-byte value in base64 has the shape of a Sparkle Ed25519 public key.
# It is generated for this run and never leaves this run's temporary directory.
generate_public_key() {
  head -c 32 /dev/urandom | base64
}

# 1. Fixture repository roots: one copy of the packaging script per state of the
# production key file.
stage_repository() {
  local repository=$1
  mkdir -p "$repository/scripts" "$repository/apps/macos"
  cp "$root/scripts/package-macos-app.sh" "$repository/scripts/package-macos-app.sh"
  cp "$root/apps/macos/AgentDeck.entitlements" "$root/apps/macos/AgentDeckWidget.entitlements" \
    "$repository/apps/macos/"
}

with_key="$temporary/repo-with-key"
without_key="$temporary/repo-without-key"
empty_key="$temporary/repo-empty-key"
blank_key="$temporary/repo-blank-key"
malformed_key="$temporary/repo-malformed-key"
for repository in "$with_key" "$without_key" "$empty_key" "$blank_key" "$malformed_key"; do
  stage_repository "$repository"
done
for repository in "$with_key" "$empty_key" "$blank_key" "$malformed_key"; do
  mkdir -p "$repository/packaging/sparkle"
done
production_key=$(generate_public_key)
test_key=$(generate_public_key)
[[ $production_key != "$test_key" ]] || test_fail "generated fixture keys collided"
printf '%s\n' "$production_key" >"$with_key/packaging/sparkle/public-ed-key.txt"
: >"$empty_key/packaging/sparkle/public-ed-key.txt"
printf ' \n\t\n' >"$blank_key/packaging/sparkle/public-ed-key.txt"
printf 'not-a-key\n' >"$malformed_key/packaging/sparkle/public-ed-key.txt"
mkdir -p "$temporary/keys"
test_key_file="$temporary/keys/test-public-ed-key.txt"
printf '%s\n' "$test_key" >"$test_key_file"
production_copy_file="$temporary/keys/production-copy.txt"
cp "$with_key/packaging/sparkle/public-ed-key.txt" "$production_copy_file"
empty_test_key_file="$temporary/keys/empty.txt"
: >"$empty_test_key_file"

# 2. Recording stubs. Only the stubs are reachable: codesign, the notary tool,
# the stapler, and spctl through the script's override variables, and hdiutil by
# leading PATH, so no disk image is created or attached.
stub_bin="$temporary/stub-bin"
stub_log="$temporary/stub.log"
mkdir -p "$stub_bin"
cat >"$stub_bin/codesign" <<'STUB'
#!/bin/bash
set -euo pipefail
printf 'codesign %s\n' "$*" >>"$STUB_LOG"
case ${1:-} in
--display) printf '%s\n' "$STUB_APP_GROUP"; exit 0 ;;
--verify) exit 0 ;;
esac
target=${!#}
printf 'signed %s\n' "$target" >>"$STUB_LOG"
{
  printf 'sign-args'
  printf '\t%s' "$@"
  printf '\n'
} >>"$STUB_LOG"
# What the App signature seals is the plist as it is at this moment.
if [[ $target == "$STUB_BUNDLE" ]]; then
  shasum -a 256 "$target/Contents/Info.plist" | cut -d' ' -f1 >"$STUB_SEALED_PLIST"
fi
STUB
cat >"$stub_bin/notarytool" <<'STUB'
#!/bin/bash
printf 'notarytool %s\n' "$*" >>"$STUB_LOG"
STUB
cat >"$stub_bin/stapler" <<'STUB'
#!/bin/bash
printf 'stapler %s\n' "$*" >>"$STUB_LOG"
STUB
cat >"$stub_bin/spctl" <<'STUB'
#!/bin/bash
printf 'spctl %s\n' "$*" >>"$STUB_LOG"
printf 'accepted\n'
STUB
cat >"$stub_bin/hdiutil" <<'STUB'
#!/bin/bash
set -euo pipefail
printf 'hdiutil %s\n' "$*" >>"$STUB_LOG"
[[ ${1:-} == create ]] || { echo "unexpected hdiutil invocation: $*" >&2; exit 1; }
printf 'disk image placeholder\n' >"${!#}"
STUB
cat >"$stub_bin/plutil" <<'STUB'
#!/bin/bash
if [[ ${1:-} == -replace && ${2:-} == "${STUB_DROP_PLIST_WRITE:-}" ]]; then
  exit 0
fi
exec /usr/bin/plutil "$@"
STUB
chmod 0755 "$stub_bin"/*

# 3. A synthetic App: shell-script executables, a helper that answers the two
# questions the script asks, a widget, and Sparkle.framework laid out as the
# 2.11.0 binary ships it. Its identifiers are not the shipping ones.
make_bundle() {
  local bundle=$1 version=$2
  local contents="$bundle/Contents"
  local widget="$contents/PlugIns/AgentDeckWidget.appex"
  local sparkle="$contents/Frameworks/Sparkle.framework"
  local current="$sparkle/Versions/B"
  local service
  mkdir -p "$contents/MacOS" "$contents/Helpers" "$widget/Contents/MacOS" \
    "$current/Resources" "$current/Updater.app/Contents/MacOS" \
    "$current/XPCServices/Downloader.xpc/Contents/MacOS" \
    "$current/XPCServices/Installer.xpc/Contents/MacOS"
  printf '#!/bin/sh\nexit 0\n' >"$contents/MacOS/AgentDeck"
  printf '#!/bin/sh\nexit 0\n' >"$widget/Contents/MacOS/AgentDeckWidget"
  plutil -create xml1 "$contents/Info.plist"
  plutil -insert CFBundleIdentifier -string com.kitdine.agentdeck.packagetest "$contents/Info.plist"
  plutil -insert CFBundleExecutable -string AgentDeck "$contents/Info.plist"
  plutil -insert CFBundlePackageType -string APPL "$contents/Info.plist"
  plutil -insert CFBundleShortVersionString -string "$version" "$contents/Info.plist"
  plutil -insert CFBundleVersion -string 110099 "$contents/Info.plist"
  plutil -create xml1 "$widget/Contents/Info.plist"
  plutil -insert CFBundleIdentifier -string com.kitdine.agentdeck.packagetest.widget "$widget/Contents/Info.plist"
  plutil -insert CFBundleShortVersionString -string "$version" "$widget/Contents/Info.plist"
  plutil -insert CFBundleVersion -string 110099 "$widget/Contents/Info.plist"
  cat >"$contents/Helpers/agentdeck" <<HELPER
#!/bin/sh
case "\$*" in
"--format json version") printf '{"version":"v$version","commit":"0000000000000000000000000000000000000000"}\n' ;;
"completion bash") printf '# bash completion for agentdeck\n' ;;
"completion zsh") printf '#compdef agentdeck\n' ;;
"completion fish") printf '# fish completion for agentdeck\n' ;;
*) exit 64 ;;
esac
HELPER
  printf 'sparkle\n' >"$current/Sparkle"
  printf 'autoupdate\n' >"$current/Autoupdate"
  printf 'updater\n' >"$current/Updater.app/Contents/MacOS/Updater"
  for service in Downloader Installer; do
    printf '%s\n' "$service" >"$current/XPCServices/$service.xpc/Contents/MacOS/$service"
  done
  chmod 0755 "$contents/MacOS/AgentDeck" "$widget/Contents/MacOS/AgentDeckWidget" \
    "$contents/Helpers/agentdeck" "$current/Sparkle" "$current/Autoupdate"
  ln -s B "$sparkle/Versions/Current"
  for service in Sparkle Autoupdate Updater.app XPCServices Resources; do
    ln -s "Versions/Current/$service" "$sparkle/$service"
  done
}

# 4. Running one case. Each case packages a fresh bundle into its own directory.
case_number=0
prepare_case() {
  # Case names may hold URLs; the directory takes a number and a safe spelling.
  case_number=$((case_number + 1))
  case_root="$temporary/cases/$case_number-$(printf '%s' "$1" | tr -c 'A-Za-z0-9._-' '-')"
  case_bundle="$case_root/AgentDeck.app"
  case_dist="$case_root/dist"
  case_log="$case_root/package.log"
  case_sealed="$case_root/sealed-plist.sha256"
  mkdir -p "$case_root"
  make_bundle "$case_bundle" "$2"
  : >"$stub_log"
}

# run_package <repository> <tag> [VARIABLE=value ...]
run_package() {
  local repository=$1 tag=$2
  shift 2
  env PATH="$stub_bin:$PATH" STUB_LOG="$stub_log" STUB_BUNDLE="$case_bundle" STUB_DROP_PLIST_WRITE= \
    STUB_SEALED_PLIST="$case_sealed" STUB_APP_GROUP="$app_group" \
    AGENTDECK_CODESIGN="$stub_bin/codesign" AGENTDECK_NOTARY_TOOL="$stub_bin/notarytool" \
    AGENTDECK_STAPLER="$stub_bin/stapler" AGENTDECK_SPCTL="$stub_bin/spctl" \
    "$@" "$packaging_bash" "$repository/scripts/package-macos-app.sh" \
    "$case_bundle" "$tag" "$case_dist" >"$case_log" 2>&1
}

expect_packaged() {
  local name=$1 repository=$2 tag=$3
  shift 3
  prepare_case "$name" "${tag#v}"
  if ! run_package "$repository" "$tag" "$@"; then
    cat "$case_log" >&2
    test_fail "$name was refused"
  fi
}

expect_refused() {
  prepare_case "$1" 1.2.3
  assert_preflight_refusal "$@"
}

assert_package_refusal() {
  local name=$1 expected=$2 repository=$3 status=0
  shift 3
  if run_package "$repository" v1.2.3 "$@"; then
    test_fail "$name was accepted"
  else
    status=$?
  fi
  if [[ $status -gt 2 ]] || ! grep -Fq -- "$expected" "$case_log"; then
    cat "$case_log" >&2
    test_fail "$name did not report the expected refusal: $expected"
  fi
}

assert_preflight_refusal() {
  local name=$1 plist="$case_bundle/Contents/Info.plist"
  assert_package_refusal "$@"
  # A refusal comes before any output directory, signature, or plist write.
  [[ ! -e $case_dist ]] || test_fail "$name created $case_dist before refusing"
  [[ ! -s $stub_log ]] || test_fail "$name invoked packaging tools before refusing"
  [[ ! -e $case_bundle/Contents/Resources/completions ]] ||
    test_fail "$name generated completions before refusing"
  assert_equal "$name feed before refusing" '<absent>' "$(plist_value "$plist" SUFeedURL)"
  [[ $(plist_value "$plist" SUPublicEDKey) == '<absent>' ]] ||
    test_fail "$name wrote SUPublicEDKey before refusing"
  printf 'ok - refuses %s\n' "$name"
}

plist_value() {
  plutil -extract "$2" raw -o - "$1" 2>/dev/null || printf '<absent>'
}

assert_update_keys() {
  local label=$1 plist=$2 feed=$3 key=$4
  assert_equal "$label SUFeedURL" "$feed" "$(plist_value "$plist" SUFeedURL)"
  # Compare without printing either key on a mismatch.
  [[ $(plist_value "$plist" SUPublicEDKey) == "$key" ]] || test_fail "$label SUPublicEDKey is not the expected key"
}

# The signing contract: helper, then Sparkle's nested code, then the framework,
# then the widget, then the App; every signature is separate and none is --deep.
assert_signing() {
  local label=$1 expected_timestamp=$2 signed expected target index last timestamp runtime
  local preserved expected_preserved
  local arguments
  signed=$(grep '^signed ' "$stub_log" | sed -e "s|^signed $case_bundle/||" -e "s|^signed $case_bundle\$|.|")
  expected="Contents/Helpers/agentdeck
Contents/Frameworks/Sparkle.framework/Versions/B/XPCServices/Downloader.xpc
Contents/Frameworks/Sparkle.framework/Versions/B/XPCServices/Installer.xpc
Contents/Frameworks/Sparkle.framework/Versions/B/Autoupdate
Contents/Frameworks/Sparkle.framework/Versions/B/Updater.app
Contents/Frameworks/Sparkle.framework
Contents/PlugIns/AgentDeckWidget.appex
."
  if [[ $signed != "$expected" ]]; then
    printf 'signed, in order:\n%s\n' "$signed" >&2
    test_fail "$label signing order is not inside-out"
  fi
  while IFS=$'\t' read -r -a arguments; do
    last=$((${#arguments[@]} - 1))
    target=${arguments[last]##*/}
    timestamp=
    runtime=
    preserved=
    for ((index = 1; index < last; index++)); do
      case ${arguments[index]} in
      --deep) test_fail "$label signed with --deep: $target" ;;
      --timestamp | --timestamp=*) timestamp="$timestamp ${arguments[index]}" ;;
      --options) runtime=${arguments[index+1]} ;;
      --preserve-metadata | --preserve-metadata=*) preserved="$preserved ${arguments[index]}" ;;
      esac
    done
    assert_equal "$label $target hardened runtime" runtime "$runtime"
    assert_equal "$label $target timestamp" " $expected_timestamp" "$timestamp"
    expected_preserved=
    if [[ ${arguments[last]} == */XPCServices/Downloader.xpc ]]; then
      expected_preserved=' --preserve-metadata=entitlements'
    fi
    assert_equal "$label $target preserve-metadata" "$expected_preserved" "$preserved"
  done < <(grep '^sign-args' "$stub_log")
  # The final verification stays deep and strict, after the App is signed.
  [[ $(grep -n '^codesign ' "$stub_log" | grep -- '--verify --deep --strict' | cut -d: -f1) -gt \
     $(grep -n "^codesign .*--entitlements .*AgentDeck.resolved.entitlements" "$stub_log" | cut -d: -f1) ]] ||
    test_fail "$label does not verify deep and strict after signing the App"
}

assert_sealed_plist_unchanged() {
  local label=$1
  [[ -s $case_sealed ]] || test_fail "$label never signed the App"
  assert_equal "$label Info.plist after signing" "$(cat "$case_sealed")" \
    "$(shasum -a 256 "$case_bundle/Contents/Info.plist" | cut -d' ' -f1)"
}

assert_artifacts_in() {
  local label=$1 directory=$2 tag=$3 extracted
  for artifact in "AgentDeck_${tag}_universal.dmg" "AgentDeck_${tag}_universal.zip" "AgentDeck_${tag}_checksums.txt"; do
    [[ -s $directory/$artifact ]] || test_fail "$label did not write $artifact into $directory"
  done
  extracted="$case_root/extracted"
  mkdir -p "$extracted"
  ditto -x -k "$directory/AgentDeck_${tag}_universal.zip" "$extracted"
  printf '%s\n' "$extracted/AgentDeck.app/Contents/Info.plist"
}

assert_no_release_artifacts_in() {
  local label=$1 directory=$2 found
  found=$(find "$directory" -mindepth 1 -maxdepth 1 \( -name '*.dmg' -o -name '*.zip' -o -name '*checksums*' -o -name '*.entitlements' \) -print)
  [[ -z $found ]] || test_fail "$label wrote release-named files into $directory: $found"
}

# 5. Production mode: the fixed feed and the repository key, notarized through
# the stubs with a named identity, for a stable tag.
expect_packaged production-stable "$with_key" v1.2.3 \
  AGENTDECK_SIGN_IDENTITY="Developer ID Application: Example (TEAMID)" \
  AGENTDECK_NOTARY_PROFILE=agentdeck-test
assert_update_keys "production stable bundle" "$case_bundle/Contents/Info.plist" "$production_feed" "$production_key"
zipped_plist=$(assert_artifacts_in "production stable" "$case_dist" v1.2.3)
assert_update_keys "production stable ZIP" "$zipped_plist" "$production_feed" "$production_key"
[[ ! -e $case_dist/sparkle-test ]] || test_fail "production mode created a sparkle-test directory"
assert_signing "production stable" --timestamp
assert_sealed_plist_unchanged "production stable"
grep -q '^notarytool submit ' "$stub_log" || test_fail "production stable did not reach the notary stub"
if grep -q '^hdiutil attach' "$stub_log"; then
  test_fail "packaging attached a disk image"
fi
grep -q '^Sparkle production mode: feed ' "$case_log" || test_fail "production stable did not report its mode"
if grep -Fq -- "$production_key" "$case_log"; then
  test_fail "packaging printed the public key"
fi
echo "ok - production stable writes the release feed and repository key before signing"

expect_packaged production-rc "$with_key" v1.2.3-rc.1 AGENTDECK_SKIP_NOTARIZATION=1
assert_update_keys "production RC bundle" "$case_bundle/Contents/Info.plist" "$production_feed" "$production_key"
zipped_plist=$(assert_artifacts_in "production RC" "$case_dist" v1.2.3-rc.1)
assert_update_keys "production RC ZIP" "$zipped_plist" "$production_feed" "$production_key"
assert_signing "production RC" --timestamp=none
assert_sealed_plist_unchanged "production RC"
echo "ok - production RC carries the same feed and key"

# 6. Production refuses any test variable, set to anything, even empty.
expect_refused "production with override 0" \
  "refuses test variables: AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE" "$with_key" \
  AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=0
expect_refused "production with an empty override" \
  "refuses test variables: AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE" "$with_key" \
  AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=
expect_refused "production with a test key file" \
  "refuses test variables: AGENTDECK_SPARKLE_PUBLIC_KEY_FILE" "$with_key" \
  AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file"
expect_refused "production with an empty test key path" \
  "refuses test variables: AGENTDECK_SPARKLE_PUBLIC_KEY_FILE" "$with_key" \
  AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_PUBLIC_KEY_FILE=
expect_refused "production with a test feed" \
  "refuses test variables: AGENTDECK_SPARKLE_FEED_URL" "$with_key" \
  AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_FEED_URL="$test_feed"
expect_refused "production with an empty test feed" \
  "refuses test variables: AGENTDECK_SPARKLE_FEED_URL" "$with_key" \
  AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_FEED_URL=
expect_refused "production with a test pair but no override" \
  "refuses test variables: AGENTDECK_SPARKLE_PUBLIC_KEY_FILE AGENTDECK_SPARKLE_FEED_URL" "$with_key" \
  AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file" \
  AGENTDECK_SPARKLE_FEED_URL="$test_feed"

# 7. Production refuses a missing, empty, blank, or malformed repository key.
expect_refused "production without a key file" \
  "production Sparkle public key file does not exist" "$without_key" AGENTDECK_SKIP_NOTARIZATION=1
expect_refused "production with an empty key file" \
  "production Sparkle public key file is empty" "$empty_key" AGENTDECK_SKIP_NOTARIZATION=1
expect_refused "production with a blank key file" \
  "production Sparkle public key file is empty" "$blank_key" AGENTDECK_SKIP_NOTARIZATION=1
expect_refused "production with a malformed key file" \
  "production Sparkle public key file does not hold one base64 Ed25519 public key" \
  "$malformed_key" AGENTDECK_SKIP_NOTARIZATION=1

# 8. Test mode: the paired test key and loopback feed, ad-hoc, unnotarized, and
# only under <dist-dir>/sparkle-test/.
expect_packaged test-mode "$with_key" v1.2.3 AGENTDECK_SKIP_NOTARIZATION=1 \
  AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file" \
  AGENTDECK_SPARKLE_FEED_URL="$test_feed"
assert_update_keys "test-mode bundle" "$case_bundle/Contents/Info.plist" "$test_feed" "$test_key"
zipped_plist=$(assert_artifacts_in "test mode" "$case_dist/sparkle-test" v1.2.3)
assert_update_keys "test-mode ZIP" "$zipped_plist" "$test_feed" "$test_key"
assert_no_release_artifacts_in "test mode" "$case_dist"
assert_equal "test-mode output directory" "sparkle-test" "$(find "$case_dist" -mindepth 1 -maxdepth 1 -print | sed 's|.*/||')"
assert_signing "test mode" --timestamp=none
assert_sealed_plist_unchanged "test mode"
grep -q '^Sparkle test mode: feed ' "$case_log" || test_fail "test mode did not report its mode"
echo "ok - test mode writes the paired test key and loopback feed under sparkle-test/"

for accepted in https://localhost:8443/feed/appcast.xml 'http://[::1]:9/appcast.xml' http://127.0.0.1/appcast.xml; do
  expect_packaged "test mode with feed $accepted" "$with_key" v1.2.3 \
    AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
    AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file" AGENTDECK_SPARKLE_FEED_URL="$accepted"
  assert_equal "test-mode feed $accepted" "$accepted" "$(plist_value "$case_bundle/Contents/Info.plist" SUFeedURL)"
  [[ -s $case_dist/sparkle-test/AgentDeck_v1.2.3_universal.zip ]] || test_fail "test mode with $accepted wrote no ZIP"
done
echo "ok - test mode accepts http and https on 127.0.0.1, [::1], and localhost"

# Before the production key is committed, test mode has nothing to collide with.
expect_packaged test-mode-before-production-key "$without_key" v1.2.3 AGENTDECK_SKIP_NOTARIZATION=1 \
  AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file" \
  AGENTDECK_SPARKLE_FEED_URL="$test_feed"
assert_update_keys "test mode without a production key" "$case_bundle/Contents/Info.plist" "$test_feed" "$test_key"
[[ -s $case_dist/sparkle-test/AgentDeck_v1.2.3_universal.zip ]] || test_fail "test mode without a production key wrote no ZIP"
echo "ok - test mode works before the production key exists"

# 9. Test mode refuses an unpaired override, a non-loopback or production feed,
# a missing or empty test key, and a test key equal to the production key.
expect_refused "test mode without a feed" "requires both" "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 \
  AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file"
expect_refused "test mode without a key" "requires both" "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 \
  AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 AGENTDECK_SPARKLE_FEED_URL="$test_feed"
expect_refused "test mode with an empty key path" "requires both" "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 \
  AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 AGENTDECK_SPARKLE_PUBLIC_KEY_FILE= \
  AGENTDECK_SPARKLE_FEED_URL="$test_feed"
expect_refused "test mode with an empty feed" "requires both" "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 \
  AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file" \
  AGENTDECK_SPARKLE_FEED_URL=
expect_refused "test mode with the production feed" "refuses the production feed URL" "$with_key" \
  AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
  AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file" AGENTDECK_SPARKLE_FEED_URL="$production_feed"
for rejected in \
  https://example.com/appcast.xml \
  http://127.0.0.2/appcast.xml \
  http://localhost.example.com/appcast.xml \
  http://127.0.0.1@example.com/appcast.xml \
  http://localhost:80@example.com/appcast.xml \
  'http://[::2]/appcast.xml' \
  ftp://127.0.0.1/appcast.xml \
  file:///private/tmp/appcast.xml \
  'http://127.0.0.1/appcast xml'; do
  expect_refused "test mode with feed $rejected" "accepts only an http or https feed" "$with_key" \
    AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
    AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file" AGENTDECK_SPARKLE_FEED_URL="$rejected"
done
expect_refused "test mode with the production key" "refuses a test key equal to the production key" \
  "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
  AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$production_copy_file" AGENTDECK_SPARKLE_FEED_URL="$test_feed"
expect_refused "test mode with a missing test key" "test Sparkle public key file does not exist" \
  "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
  AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$temporary/keys/absent.txt" AGENTDECK_SPARKLE_FEED_URL="$test_feed"
expect_refused "test mode with an empty test key" "test Sparkle public key file is empty" \
  "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
  AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$empty_test_key_file" AGENTDECK_SPARKLE_FEED_URL="$test_feed"

# 10. Both modes require the updater before changing the bundle or output path.
prepare_case production-without-framework 1.2.3
rm -rf "$case_bundle/Contents/Frameworks/Sparkle.framework"
assert_preflight_refusal "production without Sparkle.framework" "app bundle is missing Sparkle.framework" \
  "$with_key" AGENTDECK_SKIP_NOTARIZATION=1
prepare_case test-without-framework 1.2.3
rm -rf "$case_bundle/Contents/Frameworks/Sparkle.framework"
assert_preflight_refusal "test mode without Sparkle.framework" "app bundle is missing Sparkle.framework" \
  "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
  AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$test_key_file" AGENTDECK_SPARKLE_FEED_URL="$test_feed"
for component in Sparkle Autoupdate Updater.app/Contents/MacOS/Updater; do
  prepare_case "missing $component" 1.2.3
  rm "$case_bundle/Contents/Frameworks/Sparkle.framework/Versions/B/$component"
  assert_preflight_refusal "Sparkle.framework without $component" "Sparkle.framework is missing $component" \
    "$with_key" AGENTDECK_SKIP_NOTARIZATION=1
done

# 11. Catch a nominally successful write that left the signed plist incomplete.
for key in SUFeedURL SUPublicEDKey; do
  prepare_case "silent $key write" 1.2.3
  assert_package_refusal "silent $key write" "signed app bundle does not carry the resolved Sparkle feed and public key" \
    "$with_key" AGENTDECK_SKIP_NOTARIZATION=1 STUB_DROP_PLIST_WRITE="$key"
  grep -Fxq "signed $case_bundle" "$stub_log" || test_fail "silent $key write was refused before signing"
  [[ ! -e $case_dist/AgentDeck_v1.2.3_universal.zip ]] || test_fail "silent $key write produced a ZIP"
  printf 'ok - refuses silent %s write after signing\n' "$key"
done

printf 'macOS app packaging: PASS\n'
