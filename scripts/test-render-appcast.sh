#!/usr/bin/env bash
set -euo pipefail
# Do not trace fixture key handling, even if a caller runs this with bash -x.
set +x

# Keep mise shims out of the temporary HOME used by this test and Sparkle.
export PATH=/usr/bin:/bin:/usr/sbin:/sbin
root=$(cd "$(dirname "$0")/.." && pwd)
temporary=$(mktemp -d "${TMPDIR:-/tmp}/agentdeck-test-appcast.XXXXXX")
trap 'rm -rf "$temporary"' EXIT
umask 077
mkdir -p "$temporary/home/Library/Caches" "$temporary/swift-cache" "$temporary/tools"
export HOME="$temporary/home" CFFIXED_USER_HOME="$temporary/home" TMPDIR="$temporary"
source "$root/scripts/render-appcast.sh"

test_fail() {
  echo "FAIL: $*" >&2
  exit 1
}

assert_equal() {
  [[ $2 == "$3" ]] || test_fail "$1 (expected $2, got $3)"
}

assert_rejected() {
  local label=$1 expected=$2 status
  shift 2
  if "$@" >"$temporary/rejection.out" 2>"$temporary/rejection.err"; then
    test_fail "$label was accepted"
  else
    status=$?
  fi
  if [[ $status -gt 2 ]] || ! grep -Fq -- "$expected" "$temporary/rejection.err"; then
    cat "$temporary/rejection.err" >&2
    test_fail "$label did not report the expected rejection: $expected"
  fi
  printf 'ok - rejects %s\n' "$label"
}

build_number="$root/scripts/macos-build-number.sh"
renderer="$root/scripts/render-appcast.sh"
tags=(v0.11.0-rc.1 v0.11.0 v0.11.2 v0.12.0-rc.1 v0.99.99
      v1.0.0-rc.1 v1.0.0 v1.0.2 v1.2.3 v10.0.5-rc.8)
numbers=(110001 110099 110299 120001 999999
         1000001 1000099 1000299 1020399 10000508)
previous=0
for i in "${!tags[@]}"; do
  build=$(bash "$build_number" "${tags[i]}")
  assert_equal "${tags[i]} build number" "${numbers[i]}" "$build"
  [[ $build -gt $previous ]] || test_fail "build numbers are not strictly increasing"
  previous=$build
done
assert_equal "repeat build number" 110099 "$(bash "$build_number" v0.11.0)"
assert_equal "two-digit fields and RC upper bound" 1999998 "$(bash "$build_number" v1.99.99-rc.98)"
assert_equal "highest representable RC build number" 9223372036854775807 \
  "$(bash "$build_number" v9223372036854.77.58-rc.7)"
assert_rejected "minor above 99" "minor and patch" bash "$build_number" v0.100.0
assert_rejected "patch above 99" "minor and patch" bash "$build_number" v0.0.100
assert_rejected "RC below 1" "release candidate number" bash "$build_number" v0.1.0-rc.0
assert_rejected "RC above 98" "release candidate number" bash "$build_number" v0.1.0-rc.99
assert_rejected "Sparkle numeric overflow" "too large for Sparkle" \
  bash "$build_number" v9223372036854.77.58-rc.8
for malformed in 0.11.0 v00.11.0 v0.011.0 v0.11.00 v0.11.0-rc.01 v0.11.0-beta.1 v0.11.0+meta v0.11; do
  assert_rejected "malformed tag $malformed" "semantic version tag" bash "$build_number" "$malformed"
done
echo "ok - deterministic build numbers and release ordering"

prepare_sparkle_archive "$temporary"
export AGENTDECK_SPARKLE_TOOLS_ARCHIVE="$temporary/$sparkle_archive"
tar -xf "$AGENTDECK_SPARKLE_TOOLS_ARCHIVE" -C "$temporary/tools" ./bin/generate_appcast ./bin/sign_update

# Sparkle 2.11.0 accepts its current key format as a base64-encoded Ed25519
# seed. Generate it using macOS CryptoKit with no Keychain lookup or writes.
cat >"$temporary/fixture.swift" <<'SWIFT'
import CryptoKit
import Foundation

let key = Curve25519.Signing.PrivateKey()
try key.rawRepresentation.base64EncodedString().write(
    toFile: CommandLine.arguments[1], atomically: true, encoding: .utf8
)
try key.publicKey.rawRepresentation.base64EncodedString().write(
    toFile: CommandLine.arguments[2], atomically: true, encoding: .utf8
)
SWIFT
xcrun swiftc -module-cache-path "$temporary/swift-cache" "$temporary/fixture.swift" -o "$temporary/keygen"
"$temporary/keygen" "$temporary/fixture-private" "$temporary/fixture-public"
"$temporary/keygen" "$temporary/other-private" "$temporary/other-public"

tag=v0.11.0
version=0.11.0
build=110099
minimum=14.0
zip_name="AgentDeck_${tag}_universal.zip"
plist="$temporary/AgentDeck.app/Contents/Info.plist"
mkdir -p "$temporary/AgentDeck.app/Contents/MacOS"
cp "$temporary/keygen" "$temporary/AgentDeck.app/Contents/MacOS/AgentDeck"

make_zip() {
  local directory=$1 version=$2 build=$3 signed_feed=${4:-NO}
  mkdir -p "$directory"
  plutil -create xml1 "$plist"
  plutil -insert CFBundlePackageType -string APPL "$plist"
  plutil -insert CFBundleIdentifier -string com.kitdine.agentdeck.fixture "$plist"
  plutil -insert CFBundleExecutable -string AgentDeck "$plist"
  plutil -insert CFBundleVersion -string "$build" "$plist"
  plutil -insert CFBundleShortVersionString -string "$version" "$plist"
  plutil -insert LSMinimumSystemVersion -string "$minimum" "$plist"
  plutil -insert SUPublicEDKey -string "$(cat "$temporary/fixture-public")" "$plist"
  plutil -insert SURequireSignedFeed -bool "$signed_feed" "$plist"
  codesign --force --sign - "$temporary/AgentDeck.app" >/dev/null 2>&1
  ditto -c -k --keepParent "$temporary/AgentDeck.app" "$directory/$zip_name"
}

make_zip "$temporary/valid" "$version" "$build"
zip="$temporary/valid/$zip_name"
bytes=$(stat -f %z "$zip")
production_url="https://github.com/kitdine/agent-deck/releases/download/$tag/$zip_name"
notes="$temporary/release notes.md"
cat >"$notes" <<'NOTES'
# 本次更新

- Literal **Markdown**, <angle brackets> & ampersand.
- SQLite 升级前请备份。
NOTES

unset AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX
bash "$renderer" "$tag" "$zip" "$notes" "$temporary/production" <"$temporary/fixture-private" ||
  test_fail "valid ZIP and key did not render an embedded appcast"
xml="$temporary/production/appcast.xml"
item='/rss/channel/item'
sparkle='http://www.andymatuschak.org/xml-namespaces/sparkle'

xpath() {
  xmllint --nonet --xpath "$1" "${2:-$xml}"
}

sparkle_field() {
  printf '%s/*[local-name()="%s" and namespace-uri()="%s"]' "$item" "$1" "$sparkle"
}

sparkle_attribute() {
  printf '@*[local-name()="%s" and namespace-uri()="%s"]' "$1" "$sparkle"
}

assert_equal "one item" 1 "$(xpath 'count(//item)')"
assert_equal "build number" "$build" "$(xpath "string($(sparkle_field version))")"
assert_equal "short version" "$version" "$(xpath "string($(sparkle_field shortVersionString))")"
assert_equal "minimum OS" "$minimum" "$(xpath "string($(sparkle_field minimumSystemVersion))")"
assert_equal "Markdown format" markdown "$(xpath "string($item/description/$(sparkle_attribute format))")"
assert_equal "Markdown body" "$(cat "$notes")" "$(xpath "string($item/description)")"
assert_equal "no external notes link" 0 \
  "$(xpath "count(//*[local-name()='releaseNotesLink' and namespace-uri()='$sparkle'])")"
assert_equal "enclosure URL" "$production_url" "$(xpath "string($item/enclosure/@url)")"
assert_equal "enclosure byte count" "$bytes" "$(xpath "string($item/enclosure/@length)")"
signature=$(xpath "string($item/enclosure/$(sparkle_attribute edSignature))")
[[ -n $signature ]] || test_fail "missing appcast signature"
"$temporary/tools/bin/sign_update" --verify --ed-key-file - "$zip" "$signature" \
  <"$temporary/fixture-private" >/dev/null 2>&1 || test_fail "signature does not verify against the ZIP"
bash "$renderer" --verify "$tag" "$zip" "$xml" <"$temporary/fixture-private" ||
  test_fail "the workflow verifier did not accept the signed ZIP"
assert_rejected "existing appcast with the wrong verification key" "could not verify the appcast signature" \
  bash "$renderer" --verify "$tag" "$zip" "$xml" <"$temporary/other-private"
echo "ok - Sparkle generated and signed the expected single-item production appcast"

export AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX=http://127.0.0.1:9/updates/
bash "$renderer" "$tag" "$zip" "$notes" "$temporary/loopback" <"$temporary/fixture-private" ||
  test_fail "loopback URL did not render"
assert_equal "loopback enclosure URL" "$AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX$zip_name" \
  "$(xpath "string($item/enclosure/@url)" "$temporary/loopback/appcast.xml")"

reject_out="$temporary/rejected"
unset AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX
assert_rejected "public RC appcast" "stable release tag" \
  bash "$renderer" v0.11.0-rc.1 "$zip" "$notes" "$reject_out" <"$temporary/fixture-private"
AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX=https://example.invalid/ \
  assert_rejected "non-loopback override" "loopback prefix" \
  bash "$renderer" "$tag" "$zip" "$notes" "$reject_out" <"$temporary/fixture-private"
unset AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX

# Preflight also exercises RC bundles, but only with a loopback enclosure.
(
  rc_tag=v0.11.0-rc.1
  zip_name="AgentDeck_${rc_tag}_universal.zip"
  make_zip "$temporary/rc" "${rc_tag#v}" 110001
  rc_zip="$temporary/rc/$zip_name"
  export AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX=http://127.0.0.1:9/
  bash "$renderer" "$rc_tag" "$rc_zip" "$notes" "$temporary/rc" <"$temporary/fixture-private" ||
    test_fail "RC preflight ZIP did not render on loopback"
  bash "$renderer" --verify "$rc_tag" "$rc_zip" "$temporary/rc/appcast.xml" <"$temporary/fixture-private" ||
    test_fail "RC preflight ZIP did not verify on loopback"
)

# A nonempty file may still normalize to an empty Markdown body.
empty_notes="$temporary/empty.md"
blank_notes="$temporary/blank.md"
: >"$empty_notes"
printf ' \t\n\n' >"$blank_notes"
cp "$xml" "$temporary/original-appcast.xml"
for invalid_notes in "$empty_notes" "$blank_notes"; do
  note_case=${invalid_notes##*/}
  expected="embedded Markdown does not contain the release notes"
  if [[ ! -s $invalid_notes ]]; then
    expected="release notes must be a nonempty Markdown file"
  fi
  assert_rejected "$note_case release notes for a fresh appcast" "$expected" \
    bash "$renderer" "$tag" "$zip" "$invalid_notes" "$reject_out" <"$temporary/fixture-private"
  [[ ! -e $reject_out/appcast.xml ]] || test_fail "$note_case release notes created an appcast"
  assert_rejected "$note_case release notes for an existing appcast" "$expected" \
    bash "$renderer" "$tag" "$zip" "$invalid_notes" "$temporary/production" <"$temporary/fixture-private"
  cmp -s "$xml" "$temporary/original-appcast.xml" || test_fail "$note_case release notes changed the existing appcast"
done

assert_rejected "mismatched ZIP public key" "missing enclosure sparkle:edSignature" \
  bash "$renderer" "$tag" "$zip" "$notes" "$reject_out" <"$temporary/other-private"
assert_rejected "missing private key" "Sparkle generation failed" \
  bash "$renderer" "$tag" "$zip" "$notes" "$reject_out" </dev/null

make_zip "$temporary/wrong-version" 0.12.0 "$build"
assert_rejected "bundle short version mismatch" "unexpected sparkle:shortVersionString" \
  bash "$renderer" "$tag" "$temporary/wrong-version/$zip_name" "$notes" "$reject_out" <"$temporary/fixture-private"
make_zip "$temporary/wrong-build" "$version" 110098
assert_rejected "bundle build number inconsistent with tag" "unexpected sparkle:version" \
  bash "$renderer" "$tag" "$temporary/wrong-build/$zip_name" "$notes" "$reject_out" <"$temporary/fixture-private"
make_zip "$temporary/signed-feed" "$version" "$build" YES
assert_rejected "bundle requiring signed feed" "must not require a signed appcast" \
  bash "$renderer" "$tag" "$temporary/signed-feed/$zip_name" "$notes" "$reject_out" <"$temporary/fixture-private"
cp "$AGENTDECK_SPARKLE_TOOLS_ARCHIVE" "$temporary/altered.tar.xz"
# XZ permits four zero bytes as stream padding. The tarball is still usable,
# so this fixture distinguishes digest rejection from extraction failure.
printf '\000\000\000\000' >>"$temporary/altered.tar.xz"
tar -tf "$temporary/altered.tar.xz" >/dev/null
AGENTDECK_SPARKLE_TOOLS_ARCHIVE="$temporary/altered.tar.xz" \
  assert_rejected "altered Sparkle tarball" "could not obtain the verified Sparkle tools" \
  bash "$renderer" "$tag" "$zip" "$notes" "$reject_out" <"$temporary/fixture-private"
[[ ! -e $reject_out/appcast.xml ]] || test_fail "an invalid feed reached the output directory"

# Prove upstream actually emits a notes link without the explicit embed flag.
external="$temporary/external"
mkdir "$external"
cp "$zip" "$external/$zip_name"
cp "$notes" "$external/${zip_name%.zip}.md"
(
  cd "$external"
  "$temporary/tools/bin/generate_appcast" --ed-key-file - --maximum-deltas 0 \
    --download-url-prefix "${production_url%$zip_name}" "$external" <"$temporary/fixture-private"
) >/dev/null 2>&1 || test_fail "Sparkle could not generate the external-notes fixture"
assert_equal "upstream emits a notes link without --embed-release-notes" 1 \
  "$(xpath "count(//*[local-name()='releaseNotesLink' and namespace-uri()='$sparkle'])" "$external/appcast.xml")"
# Sparkle and the ZIP would otherwise agree on these fields. Tamper with the
# generated feed so each validation must reject a well-formed wrong value.
tampered_feed="$temporary/tampered.xml"
reject_xml() {
  local label=$1 expected=$2 expression=$3
  sed "$expression" "$xml" >"$tampered_feed"
  if cmp -s "$xml" "$tampered_feed" || ! xmllint --nonet --noout "$tampered_feed"; then
    test_fail "$label did not produce a changed, well-formed fixture"
  fi
  assert_rejected "$label" "$expected" validate_appcast "$tampered_feed" \
    "$build" "$build" "$version" "$minimum" "$notes" "$production_url" "$bytes"
}

reject_xml "embedded notes with an extra external link" "external releaseNotesLink" \
  's|</item>|<sparkle:releaseNotesLink>https://example.invalid/notes.md</sparkle:releaseNotesLink></item>|'
assert_rejected "external notes from missing --embed-release-notes" "external releaseNotesLink" \
  validate_appcast "$external/appcast.xml" "$build" "$build" "$version" "$minimum" "$notes" "$production_url" "$bytes"
reject_xml "extra appcast item" "exactly one appcast item" 's|</item>|</item><item/>|'
reject_xml "XML build number" "unexpected sparkle:version" \
  's|<sparkle:version>110099</sparkle:version>|<sparkle:version>1</sparkle:version>|'
assert_rejected "XML build number inconsistent with bundle" "unexpected sparkle:version" \
  validate_appcast "$xml" "$build" 110098 "$version" "$minimum" "$notes" "$production_url" "$bytes"
reject_xml "minimum system version" "unexpected sparkle:minimumSystemVersion" \
  's|<sparkle:minimumSystemVersion>14\.0</sparkle:minimumSystemVersion>|<sparkle:minimumSystemVersion>15.0</sparkle:minimumSystemVersion>|'
reject_xml "release notes format" "embedded Markdown description" 's|sparkle:format="markdown"|sparkle:format="html"|'
reject_xml "release notes body" "does not contain the release notes" 's|SQLite|other|'
reject_xml "unrelated enclosure URL" "unexpected enclosure url" "s|url=\"$production_url\"|url=\"https://example.invalid/other.zip\"|"
reject_xml "incorrect ZIP byte count" "unexpected enclosure length" "s|length=\"$bytes\"|length=\"$((bytes + 1))\"|"
reject_xml "extra enclosure" "exactly one enclosure" 's|</item>|<enclosure/></item>|'
reject_xml "whitespace-only enclosure signature" "missing enclosure sparkle:edSignature" \
  's|sparkle:edSignature="[^"]*"|sparkle:edSignature="   "|'
echo "render-appcast tests passed"
