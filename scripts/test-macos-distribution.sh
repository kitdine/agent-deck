#!/usr/bin/env bash
set -euo pipefail

# Isolated coverage for the desktop distribution path: cask rendering, Homebrew's
# acceptance of the rendered cask, the inside-out signing order, the notarization
# and stapling invocations, artifact assembly, and every fail-closed branch.
#
# It reaches no Apple service, needs no Developer ID, installs nothing, and never
# touches /Applications or a published tap. Signing runs against the ad-hoc
# identity or a recording stub; notarization runs against a stub whose recorded
# invocation is the assertion.
#
# It does require Homebrew, and section 4 writes inside the local Homebrew
# prefix: it creates the throwaway tap
# `$(brew --repository)/Library/Taps/agentdeck-fixture`, loads the rendered casks
# out of it, and removes it again on the success path and through the `trap`. No
# other tap is read or written. That prerequisite reaches
# `make check-macos-distribution` and therefore `release-verify`; a missing
# `brew` fails the run rather than skipping section 4, because a silently
# skipped load check is indistinguishable from a passing one.

root=$(cd "$(dirname "$0")/.." && pwd)
temporary=$(mktemp -d "${TMPDIR:-/private/tmp}/agentdeck-macos-distribution.XXXXXX")
temporary=$(cd "$temporary" && pwd -P)
fixture_root=
stub_mount=
stub_dmg_attached=0
lsregister=${AGENTDECK_LSREGISTER:-/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister}

unregister_fixture_bundles() {
  local directory=$1 fixture failed=0
  local paths="$temporary/fixture-paths.list" error_log="$temporary/unregister-error.log"
  # Stay inside this run's directory, do not follow links, and unregister the
  # nested extensions before their hosts while their Info.plists still exist.
  if ! find "$directory" -depth -type d \( -name '*.app' -o -name '*.appex' \) -print0 >"$paths"; then
    echo "failed to enumerate distribution fixtures: $directory" >&2
    return 1
  fi
  while IFS= read -r -d '' fixture; do
    if ! "$lsregister" -u "$fixture" 2>"$error_log"; then
      # LaunchServices returns kLSApplicationNotFoundErr for copies it never
      # registered. Accept that result only after proving this exact path absent.
      if grep -F ': -10814' "$error_log" >/dev/null && \
         "$lsregister" -dump | AGENTDECK_FIXTURE_PATH="$fixture" awk '
           BEGIN { fixture=ENVIRON["AGENTDECK_FIXTURE_PATH"] }
           /^path:[[:space:]]/ {
             path=$0
             sub(/^path:[[:space:]]*/, "", path)
             sub(/ \(0x[[:xdigit:]]+\)$/, "", path)
             if (path == fixture) present=1
           }
           END { exit present ? 1 : 0 }
         '; then
        continue
      fi
      cat "$error_log" >&2
      echo "failed to unregister distribution fixture: $fixture" >&2
      failed=1
    fi
  done <"$paths"
  return "$failed"
}

cleanup_distribution_fixtures() {
  local run_status=$? cleanup_status=0
  trap - EXIT
  if [[ -d $temporary ]] && ! unregister_fixture_bundles "$temporary"; then
    cleanup_status=1
  fi
  if [[ $stub_dmg_attached -eq 1 ]]; then
    if ! hdiutil detach -quiet "$stub_mount"; then
      echo "failed to detach distribution fixture: $stub_mount" >&2
      cleanup_status=1
    fi
  fi
  if [[ -n $fixture_root ]] && ! rm -rf "$fixture_root"; then
    cleanup_status=1
  fi
  if [[ $cleanup_status -eq 0 ]]; then
    rm -rf "$temporary" || cleanup_status=1
  else
    echo "distribution fixtures retained for cleanup: $temporary" >&2
  fi
  if [[ $run_status -ne 0 ]]; then
    exit "$run_status"
  fi
  exit "$cleanup_status"
}

trap cleanup_distribution_fixtures EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

cask_load_warnings_are_expected() {
  python3 - "$1" <<'PY'
from pathlib import Path
import re
import sys

# The cask uses only step stanzas, so Homebrew has nothing to warn about.
allowed = set()
ansi = re.compile(r'\x1b\[[0-9;]*m')
for raw in Path(sys.argv[1]).read_text().splitlines():
    text = ansi.sub('', raw)
    annotation = re.match(r'^::(warning|error)(?: [^:]*)?::(.*)$', text)
    if annotation:
        # Homebrew emits escaped workflow annotations under GITHUB_ACTIONS.
        # Decode once so a second warning in the context cannot be hidden.
        level, body = annotation.groups()
        body = body.replace('%0D', '\r').replace('%0A', '\n').replace('%25', '%')
        text = level.title() + ': ' + body
    for line in text.splitlines():
        line = line.strip()
        if re.search(r'deprecat|^(warning|error|::warning|::error)', line, re.IGNORECASE) and line not in allowed:
            sys.exit(1)
PY
}

cask_template="$root/packaging/homebrew/agentdeck-app.rb.tmpl"
dmg_sha=cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
zip_sha=dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd

checksums_for() {
  local tag=$1 file=$2
  printf '%s  AgentDeck_%s_universal.dmg\n%s  AgentDeck_%s_universal.zip\n' \
    "$dmg_sha" "$tag" "$zip_sha" "$tag" >"$file"
}

# 1. Stable cask.
stable_checksums="$temporary/stable-checksums.txt"
stable_cask="$temporary/agentdeck-app.rb"
checksums_for v1.2.3 "$stable_checksums"
bash "$root/scripts/render-homebrew-cask.sh" "$cask_template" v1.2.3 "$stable_checksums" "$stable_cask"
ruby -c "$stable_cask" >/dev/null
grep -F 'cask "agentdeck-app" do' "$stable_cask" >/dev/null
grep -F 'version "1.2.3"' "$stable_cask" >/dev/null
grep -F "sha256 \"$dmg_sha\"" "$stable_cask" >/dev/null
grep -F 'releases/download/v1.2.3/' "$stable_cask" >/dev/null
grep -F 'AgentDeck_v1.2.3_universal.dmg' "$stable_cask" >/dev/null
grep -Fx '  auto_updates true' "$stable_cask" >/dev/null
grep -F 'depends_on macos: :tahoe' "$stable_cask" >/dev/null
grep -F 'conflicts_with cask: ["agentdeck-app-rc"]' "$stable_cask" >/dev/null
# Homebrew accepts only casks in conflicts_with, so the formula exclusion is a
# preflight refusal and must name both CLI channels.
grep -F '["agentdeck", "agentdeck-rc"].each do |conflicting_formula|' "$stable_cask" >/dev/null
grep -F 'preflight_steps do' "$stable_cask" >/dev/null
grep -F 'if_path_exists "{{HOMEBREW_CELLAR}}/#{conflicting_formula}" do' "$stable_cask" >/dev/null
grep -F 'run "/bin/sh", args: ["-c", <<~SH]' "$stable_cask" >/dev/null
# Homebrew publishes and removes the App; the installed helper only records
# ownership afterwards, from a step that may write the installation records.
grep -Fx '  app "AgentDeck.app"' "$stable_cask" >/dev/null
grep -F 'postflight_steps do' "$stable_cask" >/dev/null
grep -F 'writable_paths: ["Library/Application Support/AgentDeck"],' "$stable_cask" >/dev/null
grep -F 'writable_base: :home,' "$stable_cask" >/dev/null
if grep -Eq '^[[:space:]]*(preflight|postflight|uninstall_preflight|uninstall_postflight) do' "$stable_cask"; then
  echo "cask must not use a classic flight block" >&2
  exit 1
fi
grep -F 'binary "#{appdir}/AgentDeck.app/Contents/Helpers/agentdeck"' "$stable_cask" >/dev/null
grep -F 'etc/bash_completion.d/agentdeck' "$stable_cask" >/dev/null
grep -F 'share/zsh/site-functions/_agentdeck' "$stable_cask" >/dev/null
grep -F 'share/fish/vendor_completions.d/agentdeck.fish' "$stable_cask" >/dev/null
grep -F 'brew uninstall agentdeck' "$stable_cask" >/dev/null
grep -F 'brew install --cask agentdeck-app' "$stable_cask" >/dev/null
grep -F 'Your AgentDeck state in ~/.agentdeck is untouched' "$stable_cask" >/dev/null
# The uninstall boundary is what the zap list must NOT contain.
if grep -F '.agentdeck"' "$stable_cask" | grep -F 'zap' >/dev/null; then
  echo "cask zap must not remove ~/.agentdeck" >&2
  exit 1
fi
if awk '/zap trash: \[/, /\]/' "$stable_cask" | grep -F '~/.agentdeck' >/dev/null; then
  echo "cask zap list must not contain ~/.agentdeck" >&2
  exit 1
fi
test "$(stat -f '%Lp' "$stable_cask")" = 644

# 2. RC cask is a separate token that excludes the stable one.
rc_checksums="$temporary/rc-checksums.txt"
rc_cask="$temporary/agentdeck-app-rc.rb"
checksums_for v1.2.3-rc.1 "$rc_checksums"
bash "$root/scripts/render-homebrew-cask.sh" "$cask_template" v1.2.3-rc.1 "$rc_checksums" "$rc_cask"
ruby -c "$rc_cask" >/dev/null
grep -F 'cask "agentdeck-app-rc" do' "$rc_cask" >/dev/null
grep -F 'version "1.2.3-rc.1"' "$rc_cask" >/dev/null
grep -Fx '  auto_updates true' "$rc_cask" >/dev/null
grep -F 'conflicts_with cask: ["agentdeck-app"]' "$rc_cask" >/dev/null
grep -F 'brew install --cask agentdeck-app-rc' "$rc_cask" >/dev/null

# 3. Rejected tags and checksum shapes.
if bash "$root/scripts/render-homebrew-cask.sh" \
     "$cask_template" v1.2.3-beta.1 "$rc_checksums" "$temporary/beta.rb" >/dev/null 2>&1; then
  echo "cask renderer accepted a non-RC prerelease tag" >&2
  exit 1
fi
printf '%s  AgentDeck_v1.2.3_universal.zip\n' "$zip_sha" >"$temporary/missing-dmg.txt"
if bash "$root/scripts/render-homebrew-cask.sh" \
     "$cask_template" v1.2.3 "$temporary/missing-dmg.txt" "$temporary/missing.rb" >/dev/null 2>&1; then
  echo "cask renderer accepted checksums without the DMG entry" >&2
  exit 1
fi
printf '%s  AgentDeck_v1.2.3_universal.dmg\n' "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC" >"$temporary/uppercase.txt"
if bash "$root/scripts/render-homebrew-cask.sh" \
     "$cask_template" v1.2.3 "$temporary/uppercase.txt" "$temporary/uppercase.rb" >/dev/null 2>&1; then
  echo "cask renderer accepted a non-lowercase checksum" >&2
  exit 1
fi

# 4. Homebrew's own verdict on the rendered cask. Every assertion above reads
# the file the renderer just wrote, so on its own section 1 restates the
# template; the defect it structurally cannot see is a stanza Homebrew rejects
# at load time, which makes the whole cask — app, binaries, caveats, zap —
# unreachable rather than merely wrong. Loading it through a throwaway tap is
# what turns that from an unknown into a result.
if ! command -v brew >/dev/null 2>&1; then
  echo "the cask load check requires Homebrew, which is a hard prerequisite of" >&2
  echo "make check-macos-distribution and therefore of release-verify; this check" >&2
  echo "fails rather than skipping, because Homebrew's verdict is the only thing" >&2
  echo "here that the rendered cask cannot restate about itself" >&2
  exit 1
fi
homebrew_fixture_config="$temporary/homebrew-config"
mkdir -p "$homebrew_fixture_config"
# The load check runs as an ordinary user does, without developer mode, and
# section 4 asserts that loading the cask produces no warning at all.
fixture_brew() {
  env -u HOMEBREW_DEVELOPER HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_ANALYTICS=1 \
    XDG_CONFIG_HOME="$homebrew_fixture_config" \
    HOMEBREW_USER_CONFIG_HOME="$homebrew_fixture_config/homebrew" brew "$@"
}
homebrew_taps="$(fixture_brew --repository)/Library/Taps"
candidate_fixture_root="$homebrew_taps/agentdeck-fixture"
if [[ -e $candidate_fixture_root ]]; then
  echo "a previous run left $candidate_fixture_root behind; remove it before retrying" >&2
  exit 1
fi
fixture_root=$candidate_fixture_root
fixture_tap="$fixture_root/homebrew-cask-fixture"
mkdir -p "$fixture_tap/Casks"

for pair in "agentdeck-app:$stable_cask" "agentdeck-app-rc:$rc_cask"; do
  token=${pair%%:*}
  rendered=${pair##*:}
  cp "$rendered" "$fixture_tap/Casks/$token.rb"
  qualified_cask="agentdeck-fixture/cask-fixture/$token"
  # New Homebrew versions require explicit trust even for our generated local
  # fixture. Trust only this cask, in this run's disposable configuration.
  if fixture_brew command trust >/dev/null 2>&1; then
    fixture_brew trust --cask "$qualified_cask" >/dev/null
  fi
  fixture_brew ruby "$root/scripts/test-cask-widget-registration.rb" "$fixture_tap/Casks/$token.rb"
  load_log="$temporary/brew-info-$token.log"
  if ! fixture_brew info --cask "$qualified_cask" >"$load_log" 2>&1; then
    echo "Homebrew rejected the rendered $token cask:" >&2
    cat "$load_log" >&2
    exit 1
  fi
  # A deprecated stanza still loads, so its warning is the only signal it emits
  # and an unasserted warning is how a deprecation reaches a published tap.
  # The cask declares no classic flight block, so every warning is a failure.
  if ! cask_load_warnings_are_expected "$load_log"; then
    echo "Homebrew warned while loading the $token cask:" >&2
    cat "$load_log" >&2
    exit 1
  fi
  # Every artifact class the cask declares must survive the load, because the
  # rejection this section exists to catch takes all of them down together.
  # The artifacts are read from the JSON form: the human-readable listing has
  # changed layout between Homebrew versions ("AgentDeck.app (App)" under
  # Artifacts became a bare name under Apps, and binaries left it entirely).
  grep -F 'Required: macOS >= 26' "$load_log" >/dev/null
  grep -F 'brew install --cask ' "$load_log" >/dev/null
  load_json="$temporary/brew-info-$token.json"
  fixture_brew info --json=v2 --cask "$qualified_cask" >"$load_json" 2>/dev/null
  python3 - "$load_json" <<'PY'
import json
import sys

artifacts = json.load(open(sys.argv[1]))['casks'][0]['artifacts']
apps = [entry['app'] for entry in artifacts if 'app' in entry]
assert apps == [['AgentDeck.app']], f'the cask must declare exactly the AgentDeck app artifact: {apps}'
binaries = {}
for entry in artifacts:
    if 'binary' in entry:
        source = entry['binary'][0]
        options = next((item for item in entry['binary'][1:] if isinstance(item, dict)), {})
        binaries[source] = options.get('target', '')
expected = {
    'AgentDeck.app/Contents/Helpers/agentdeck': '',
    'AgentDeck.app/Contents/Resources/completions/agentdeck.fish': 'share/fish/vendor_completions.d/agentdeck.fish',
    'AgentDeck.app/Contents/Resources/completions/agentdeck.bash': 'etc/bash_completion.d/agentdeck',
    'AgentDeck.app/Contents/Resources/completions/agentdeck.zsh': 'share/zsh/site-functions/_agentdeck',
}
for source, target in expected.items():
    found = [declared for declared in binaries if declared.endswith('/' + source)]
    assert len(found) == 1, f'missing binary artifact {source}: {sorted(binaries)}'
    assert binaries[found[0]].endswith(target), f'{source} links to {binaries[found[0]]!r}, not {target}'
assert len(binaries) == len(expected), f'unexpected binary artifacts: {sorted(binaries)}'
PY
done
rm -rf "$fixture_root"
fixture_root=

# 5a. The Sparkle feed and key guards and Sparkle's nested signing order are
# asserted by the standalone packaging test, which needs no Homebrew.
bash "$root/scripts/test-package-macos-app.sh"
# Production mode reads its Sparkle key from packaging/sparkle/public-ed-key.txt
# beside the script, and no variable redirects it. The sections below package
# through a copy of the script in a fixture repository root holding a key made
# for this run, so they run in production mode whether or not the release key
# has been committed.
packaging_root="$temporary/packaging-root"
mkdir -p "$packaging_root/scripts" "$packaging_root/apps/macos" "$packaging_root/packaging/sparkle"
cp "$root/scripts/package-macos-app.sh" "$packaging_root/scripts/package-macos-app.sh"
cp "$root/apps/macos/AgentDeck.entitlements" "$root/apps/macos/AgentDeckWidget.entitlements" \
  "$packaging_root/apps/macos/"
/usr/bin/head -c 32 /dev/urandom | /usr/bin/base64 >"$packaging_root/packaging/sparkle/public-ed-key.txt"
package_script="$packaging_root/scripts/package-macos-app.sh"

# The fixtures below are real bundles that macOS registers. The packaging script
# writes them into a DMG and section 6 mounts it, and `hdiutil attach` registers
# whatever identifier the image carries: `-nobrowse` withholds the mount from
# Finder, not the registration. The EXIT cleanup unregisters this run's copies
# before deleting them. A fixture declaring the shipping identifier previously
# claimed the installed AgentDeck.app's LaunchServices record under a build
# number this script invented, WidgetKit validated its timeline archive against
# that wrong host version, and every widget on the machine stopped refreshing.
# The fixtures carry their own identifier so no run of this script can reach the
# shipping app's record.
fixture_bundle_id=com.kitdine.agentdeck.disttest
fixture_widget_bundle_id=com.kitdine.agentdeck.disttest.widget
shipping_bundle_id=com.kitdine.agentdeck
shipping_widget_bundle_id=com.kitdine.agentdeck.widget

# 5. A synthetic bundle drives the real packaging script. Its executables are
# real Mach-O binaries because entitlements only attach to real code.
make_bundle() {
  local bundle=$1 version=$2 build_number=${3:-1}
  local widget="$bundle/Contents/PlugIns/AgentDeckWidget.appex"
  local sparkle="$bundle/Contents/Frameworks/Sparkle.framework"
  local sparkle_current="$sparkle/Versions/B"
  local updater="$sparkle_current/Updater.app/Contents"
  rm -rf "$bundle"
  mkdir -p "$bundle/Contents/MacOS" "$bundle/Contents/Helpers" "$widget/Contents/MacOS" \
    "$sparkle_current/Resources" "$updater/MacOS"
  printf 'int main(void) { return 0; }\n' >"$temporary/stub.c"
  cc -o "$bundle/Contents/MacOS/AgentDeck" "$temporary/stub.c"
  cc -o "$widget/Contents/MacOS/AgentDeckWidget" "$temporary/stub.c"
  # The main packaging case really signs this fixture. Give the required
  # Sparkle components Mach-O code and the normal versioned framework layout.
  cc -dynamiclib -install_name @rpath/Sparkle.framework/Versions/B/Sparkle \
    -o "$sparkle_current/Sparkle" "$temporary/stub.c"
  cp "$bundle/Contents/MacOS/AgentDeck" "$sparkle_current/Autoupdate"
  cp "$bundle/Contents/MacOS/AgentDeck" "$updater/MacOS/Updater"
  ln -s B "$sparkle/Versions/Current"
  local component
  for component in Sparkle Resources Autoupdate Updater.app; do
    ln -s "Versions/Current/$component" "$sparkle/$component"
  done
  plutil -create xml1 "$sparkle_current/Resources/Info.plist"
  plutil -insert CFBundleIdentifier -string "$fixture_bundle_id.sparkle" "$sparkle_current/Resources/Info.plist"
  plutil -insert CFBundleExecutable -string Sparkle "$sparkle_current/Resources/Info.plist"
  plutil -insert CFBundlePackageType -string FMWK "$sparkle_current/Resources/Info.plist"
  plutil -insert CFBundleVersion -string 1 "$sparkle_current/Resources/Info.plist"
  plutil -create xml1 "$updater/Info.plist"
  plutil -insert CFBundleIdentifier -string "$fixture_bundle_id.sparkle.updater" "$updater/Info.plist"
  plutil -insert CFBundleExecutable -string Updater "$updater/Info.plist"
  plutil -insert CFBundlePackageType -string APPL "$updater/Info.plist"
  plutil -insert CFBundleVersion -string 1 "$updater/Info.plist"
  cat >"$bundle/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$fixture_bundle_id</string>
<key>CFBundleName</key><string>AgentDeck</string>
<key>CFBundleExecutable</key><string>AgentDeck</string>
<key>CFBundleShortVersionString</key><string>$version</string>
<key>CFBundleVersion</key><string>$build_number</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>
PLIST
  cat >"$widget/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>$fixture_widget_bundle_id</string>
<key>CFBundleName</key><string>AgentDeckWidget</string>
<key>CFBundleExecutable</key><string>AgentDeckWidget</string>
<key>CFBundleShortVersionString</key><string>$version</string>
<key>CFBundleVersion</key><string>$build_number</string>
<key>CFBundlePackageType</key><string>XPC!</string>
</dict></plist>
PLIST
  cat >"$bundle/Contents/Helpers/agentdeck" <<'HELPER'
#!/bin/sh
case "$*" in
"--format json version") printf '{"version":"@TAG@","commit":"0000000000000000000000000000000000000000"}\n' ;;
"completion bash") printf '# bash completion for agentdeck\n' ;;
"completion zsh") printf '#compdef agentdeck\n' ;;
"completion fish") printf '# fish completion for agentdeck\n' ;;
*) exit 64 ;;
esac
HELPER
  sed -i '' "s/@TAG@/v$version/" "$bundle/Contents/Helpers/agentdeck"
  chmod 0755 "$bundle/Contents/Helpers/agentdeck"
  # The isolation is the identifier, so read it back off every bundle this
  # function writes rather than trusting the heredocs above to stay as written.
  assert_fixture_identifier "$bundle/Contents/Info.plist" \
    "$fixture_bundle_id" "$shipping_bundle_id"
  assert_fixture_identifier "$widget/Contents/Info.plist" \
    "$fixture_widget_bundle_id" "$shipping_widget_bundle_id"
}

assert_fixture_identifier() {
  local plist=$1 want=$2 shipping=$3 actual
  actual=$(plutil -extract CFBundleIdentifier raw -o - "$plist")
  if [[ $actual == "$shipping" ]]; then
    echo "a distribution fixture declares the shipping bundle identifier" >&2
    echo "$shipping ($plist); mounting a DMG built from it registers the fixture" >&2
    echo "over the installed app's LaunchServices record and stops every widget" >&2
    echo "on this machine from refreshing" >&2
    exit 1
  fi
  if [[ $actual != "$want" ]]; then
    echo "a distribution fixture declares $actual ($plist), want $want" >&2
    exit 1
  fi
}

bundle="$temporary/AgentDeck.app"
package_dist="$temporary/package-dist"
make_bundle "$bundle" 1.2.3 37
mkdir -p "$package_dist"
AGENTDECK_SKIP_NOTARIZATION=1 \
  bash "$package_script" "$bundle" v1.2.3 "$package_dist" \
  >"$temporary/package.log" 2>&1

dmg="$package_dist/AgentDeck_v1.2.3_universal.dmg"
zip_archive="$package_dist/AgentDeck_v1.2.3_universal.zip"
package_checksums="$package_dist/AgentDeck_v1.2.3_checksums.txt"
test -f "$dmg"
test -f "$zip_archive"
test "$(plutil -extract CFBundleVersion raw -o - "$bundle/Contents/Info.plist")" = 37
test "$(plutil -extract CFBundleVersion raw -o - "$bundle/Contents/PlugIns/AgentDeckWidget.appex/Contents/Info.plist")" = 37
test "$(plutil -extract SUFeedURL raw -o - "$bundle/Contents/Info.plist")" = \
  https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml
test "$(wc -l <"$package_checksums" | tr -d ' ')" -eq 2

mismatched_bundle="$temporary/AgentDeck-mismatched.app"
cp -R "$bundle" "$mismatched_bundle"
plutil -replace CFBundleVersion -string 38 \
  "$mismatched_bundle/Contents/PlugIns/AgentDeckWidget.appex/Contents/Info.plist"
if AGENTDECK_SKIP_NOTARIZATION=1 \
  bash "$package_script" \
    "$mismatched_bundle" v1.2.3 "$temporary/mismatched-dist" \
    >"$temporary/mismatched-build.log" 2>&1; then
  echo "packaging accepted mismatched App and Widget build numbers" >&2
  exit 1
fi
grep -F 'widget bundle build 38 does not match app build 37' \
  "$temporary/mismatched-build.log" >/dev/null
(
  cd "$package_dist"
  shasum -a 256 -c "$(basename "$package_checksums")" >/dev/null
)
test ! -e "$package_dist/AgentDeck.resolved.entitlements"
test ! -e "$package_dist/AgentDeckWidget.resolved.entitlements"

# The packaged bundle carries the completions the cask exposes.
for shell_file in agentdeck.bash agentdeck.zsh agentdeck.fish; do
  test -s "$bundle/Contents/Resources/completions/$shell_file"
  test "$(stat -f '%Lp' "$bundle/Contents/Resources/completions/$shell_file")" = 644
done

# The signature is real and the widget's entitlements carry the app group.
codesign --verify --deep --strict "$bundle"
codesign --display --entitlements - "$bundle/Contents/PlugIns/AgentDeckWidget.appex" 2>/dev/null |
  grep -F 'N2FZ2FNRTU.group.com.kitdine.agentdeck' >/dev/null
# Gatekeeper is assessed on every run; an ad-hoc bundle is correctly rejected,
# and the rejection being visible is the point.
grep -F ': rejected' "$temporary/package.log" >/dev/null

extracted="$temporary/extracted"
mkdir -p "$extracted"
ditto -x -k "$zip_archive" "$extracted"
test -x "$extracted/AgentDeck.app/Contents/Helpers/agentdeck"
test -s "$extracted/AgentDeck.app/Contents/Resources/completions/agentdeck.fish"
hdiutil imageinfo "$dmg" >"$temporary/imageinfo.txt"
grep -F 'Format: UDZO' "$temporary/imageinfo.txt" >/dev/null

# 6. Signing order, notarization, and stapling, observed through stubs. A real
# codesign cannot report the order it was called in; the order is the contract.
stub_bin="$temporary/stub-bin"
mkdir -p "$stub_bin"
cat >"$stub_bin/codesign" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
printf 'codesign %s\n' "$*" >>"$STUB_LOG"
if [[ ${1:-} == --display ]]; then
  printf 'N2FZ2FNRTU.group.com.kitdine.agentdeck\n'
fi
exit 0
STUB
cat >"$stub_bin/notarytool" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
printf 'notarytool %s\n' "$*" >>"$STUB_LOG"
exit 0
STUB
cat >"$stub_bin/stapler" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
printf 'stapler %s\n' "$*" >>"$STUB_LOG"
# A real staple amends the bundle. Recording that amendment is what lets the
# ZIP assertion below distinguish "stapled then archived" from the reverse,
# which no ordering claim about the log alone can establish.
if [[ ${1:-} == staple && ${2:-} == *.app ]]; then
  printf 'ticket\n' >"${2}/Contents/CodeResources.staple-marker"
fi
exit 0
STUB
cat >"$stub_bin/spctl" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
printf 'spctl %s\n' "$*" >>"$STUB_LOG"
printf 'accepted\n'
exit 0
STUB
chmod 0755 "$stub_bin"/*

stub_bundle="$temporary/StubAgentDeck.app"
stub_dist="$temporary/stub-dist"
make_bundle "$stub_bundle" 1.2.3
mkdir -p "$stub_dist"
stub_log="$temporary/stub.log"
stub_keychain="$temporary/agentdeck-signing.keychain-db"
: >"$stub_log"
: >"$stub_keychain"
STUB_LOG="$stub_log" \
  AGENTDECK_CODESIGN="$stub_bin/codesign" \
  AGENTDECK_NOTARY_TOOL="$stub_bin/notarytool" \
  AGENTDECK_STAPLER="$stub_bin/stapler" \
  AGENTDECK_SPCTL="$stub_bin/spctl" \
  AGENTDECK_SIGN_IDENTITY="Developer ID Application: Example (TEAMID)" \
  AGENTDECK_NOTARY_PROFILE=agentdeck-test \
  AGENTDECK_NOTARY_KEYCHAIN="$stub_keychain" \
  AGENTDECK_REQUIRE_GATEKEEPER=1 \
  bash "$package_script" "$stub_bundle" v1.2.3 "$stub_dist" >/dev/null 2>&1

signing_order=$(grep -c . "$stub_log")
test "$signing_order" -ge 6
helper_line=$(grep -n 'Helpers/agentdeck' "$stub_log" | head -1 | cut -d: -f1)
widget_line=$(grep -n 'AgentDeckWidget.appex' "$stub_log" | grep -v -- '--display' | head -1 | cut -d: -f1)
app_line=$(grep -n "codesign .*--entitlements .*AgentDeck.resolved.entitlements" "$stub_log" | head -1 | cut -d: -f1)
verify_line=$(grep -n -- '--verify --deep --strict' "$stub_log" | head -1 | cut -d: -f1)
test "$helper_line" -lt "$widget_line"
test "$widget_line" -lt "$app_line"
test "$app_line" -lt "$verify_line"
grep -F -- '--options runtime' "$stub_log" >/dev/null
grep -F -- '--timestamp' "$stub_log" >/dev/null
if grep -F -- '--timestamp=none' "$stub_log" >/dev/null; then
  echo "a real identity must not sign without a secure timestamp" >&2
  exit 1
fi
notary_submissions=$(grep -c '^notarytool submit ' "$stub_log")
if [[ $notary_submissions -ne 2 ]]; then
  echo "packaging made $notary_submissions notarization submissions, want bundle and DMG" >&2
  exit 1
fi
grep -E 'notarytool submit .*/AgentDeck_v1\.2\.3_bundle-notarization\.zip ' "$stub_log" >/dev/null
grep -E 'notarytool submit .*/AgentDeck_v1\.2\.3_universal\.dmg ' "$stub_log" >/dev/null
# A profile stored into a non-default keychain is unreadable unless submit names
# the same keychain, so the two must be asserted as a pair rather than singly.
grep -F -- "--keychain-profile agentdeck-test --keychain $stub_keychain --wait" "$stub_log" >/dev/null
# Both artifacts are stapled: the DMG the cask points at, and the bundle the
# direct-download ZIP carries.
grep -E 'stapler staple .*/AgentDeck_v1\.2\.3_universal\.dmg$' "$stub_log" >/dev/null
grep -E 'stapler validate .*/AgentDeck_v1\.2\.3_universal\.dmg$' "$stub_log" >/dev/null
grep -E 'stapler staple .*/StubAgentDeck\.app$' "$stub_log" >/dev/null
grep -E 'stapler validate .*/StubAgentDeck\.app$' "$stub_log" >/dev/null
bundle_submit_line=$(grep -nE 'notarytool submit .*/AgentDeck_v1\.2\.3_bundle-notarization\.zip ' "$stub_log" | cut -d: -f1)
bundle_staple_line=$(grep -nE 'stapler staple .*/StubAgentDeck\.app$' "$stub_log" | cut -d: -f1)
bundle_validate_line=$(grep -nE 'stapler validate .*/StubAgentDeck\.app$' "$stub_log" | cut -d: -f1)
dmg_submit_line=$(grep -nE 'notarytool submit .*/AgentDeck_v1\.2\.3_universal\.dmg ' "$stub_log" | cut -d: -f1)
dmg_staple_line=$(grep -nE 'stapler staple .*/AgentDeck_v1\.2\.3_universal\.dmg$' "$stub_log" | cut -d: -f1)
dmg_validate_line=$(grep -nE 'stapler validate .*/AgentDeck_v1\.2\.3_universal\.dmg$' "$stub_log" | cut -d: -f1)
test "$bundle_submit_line" -lt "$bundle_staple_line"
test "$bundle_staple_line" -lt "$bundle_validate_line"
test "$bundle_validate_line" -lt "$dmg_submit_line"
test "$dmg_submit_line" -lt "$dmg_staple_line"
test "$dmg_staple_line" -lt "$dmg_validate_line"
grep -F 'spctl --assess --type execute' "$stub_log" >/dev/null

# The ZIP is the direct-download artifact and carries the bundle unwrapped, so
# it must be assembled from the stapled bundle; one made first ships a ticketless
# app that fails first launch offline.
stub_extracted="$temporary/stub-extracted"
mkdir -p "$stub_extracted"
ditto -x -k "$stub_dist/AgentDeck_v1.2.3_universal.zip" "$stub_extracted"
if [[ ! -f "$stub_extracted/StubAgentDeck.app/Contents/CodeResources.staple-marker" ]]; then
  echo "the direct-download ZIP was assembled before the bundle was stapled" >&2
  exit 1
fi

# The Cask installs the bundle from inside the DMG, so that copy must carry the
# same staple amendment as the direct-download ZIP. Read the image contents,
# then detach before reporting a missing marker so a RED run leaves no mount.
stub_mount="$temporary/stub-dmg-mount"
mkdir -p "$stub_mount"
hdiutil attach -quiet -readonly -nobrowse -mountpoint "$stub_mount" \
  "$stub_dist/AgentDeck_v1.2.3_universal.dmg"
stub_dmg_attached=1
stub_dmg_has_ticket=0
if [[ -f "$stub_mount/AgentDeck.app/Contents/CodeResources.staple-marker" ]]; then
  stub_dmg_has_ticket=1
fi
unregister_fixture_bundles "$stub_mount"
hdiutil detach -quiet "$stub_mount"
stub_dmg_attached=0
if [[ $stub_dmg_has_ticket -ne 1 ]]; then
  echo "the Cask DMG was assembled before the bundle was stapled" >&2
  exit 1
fi

# The notarization keychain is resolved before anything is signed, so a path
# that does not exist refuses the run instead of failing at the upload.
missing_keychain_bundle="$temporary/MissingKeychain.app"
make_bundle "$missing_keychain_bundle" 1.2.3
if AGENTDECK_CODESIGN="$stub_bin/codesign" \
     AGENTDECK_NOTARY_TOOL="$stub_bin/notarytool" \
     AGENTDECK_STAPLER="$stub_bin/stapler" \
     AGENTDECK_SPCTL="$stub_bin/spctl" \
     AGENTDECK_SIGN_IDENTITY="Developer ID Application: Example (TEAMID)" \
     AGENTDECK_NOTARY_PROFILE=agentdeck-test \
     AGENTDECK_NOTARY_KEYCHAIN="$temporary/absent.keychain-db" \
     STUB_LOG="$temporary/unused-stub.log" \
     bash "$package_script" \
     "$missing_keychain_bundle" v1.2.3 "$temporary/fail-keychain" >/dev/null 2>&1; then
  echo "packaging accepted a notarization keychain that does not exist" >&2
  exit 1
fi

# 7. Fail-closed branches. Each must refuse before producing an artifact.
fail_closed() {
  local name=$1
  shift
  local case_dist="$temporary/fail-$name"
  local case_bundle="$temporary/Fail$name.app"
  mkdir -p "$case_dist"
  make_bundle "$case_bundle" 1.2.3
  if env "$@" bash "$package_script" "$case_bundle" "${FAIL_TAG:-v1.2.3}" "$case_dist" >/dev/null 2>&1; then
    echo "packaging accepted $name" >&2
    exit 1
  fi
  if compgen -G "$case_dist/*.dmg" >/dev/null; then
    echo "packaging produced a DMG while failing $name" >&2
    exit 1
  fi
}

fail_closed missing-notary-credential AGENTDECK_SKIP_NOTARIZATION=0
fail_closed adhoc-notarization AGENTDECK_SKIP_NOTARIZATION=0 AGENTDECK_NOTARY_PROFILE=agentdeck-test
FAIL_TAG=v1.2.4 fail_closed version-mismatch AGENTDECK_SKIP_NOTARIZATION=1
FAIL_TAG=v1.2.3-beta.1 fail_closed invalid-tag AGENTDECK_SKIP_NOTARIZATION=1
unset FAIL_TAG

missing_widget="$temporary/MissingWidget.app"
make_bundle "$missing_widget" 1.2.3
rm -rf "$missing_widget/Contents/PlugIns"
if AGENTDECK_SKIP_NOTARIZATION=1 \
     bash "$package_script" "$missing_widget" v1.2.3 "$temporary/fail-widget" >/dev/null 2>&1; then
  echo "packaging accepted an app bundle without the widget extension" >&2
  exit 1
fi

# 8. The Cask tap pull request is a second, independent channel: it writes
# Casks/, never Formula/, and opens its own pull request.
tap_bin="$temporary/tap-bin"
mkdir -p "$tap_bin"
cat >"$tap_bin/gh" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
if [[ $1 == pr && $2 == list ]]; then
  printf '%s' "${TEST_PR_NUMBER:-}"
  exit 0
fi
if [[ $1 == pr && $2 == create ]]; then
  printf '%s\n' "$*" >>"$TEST_GH_LOG"
  exit 0
fi
echo "unexpected gh invocation: $*" >&2
exit 1
STUB
chmod 0755 "$tap_bin/gh"

run_cask_tap_case() (
  case_name=$1
  tag=$2
  expected_token=$3
  case_root="$temporary/cask-tap-$case_name"
  bare="$case_root/origin.git"
  seed="$case_root/seed"
  checkout="$case_root/checkout"
  rendered="$case_root/cask.rb"
  gh_log="$case_root/gh.log"

  mkdir -p "$case_root"
  git init --bare --quiet "$bare"
  git init --quiet "$seed"
  git -C "$seed" switch --create main >/dev/null
  git -C "$seed" config user.name "Tap Maintainer"
  git -C "$seed" config user.email "tap-maintainer@example.invalid"
  mkdir -p "$seed/Formula" "$seed/Casks"
  printf 'class Agentdeck < Formula\n  version "1.0.0"\nend\n' >"$seed/Formula/agentdeck.rb"
  git -C "$seed" add Formula/agentdeck.rb
  git -C "$seed" commit --quiet -m "initial formula"
  git -C "$seed" remote add origin "$bare"
  git -C "$seed" push --quiet --set-upstream origin main
  git --git-dir="$bare" symbolic-ref HEAD refs/heads/main

  case_checksums="$case_root/checksums.txt"
  checksums_for "$tag" "$case_checksums"
  bash "$root/scripts/render-homebrew-cask.sh" "$cask_template" "$tag" "$case_checksums" "$rendered"

  git clone --quiet "$bare" "$checkout"
  : >"$gh_log"
  PATH="$tap_bin:$PATH" TEST_GH_LOG="$gh_log" HOMEBREW_TAP_REPOSITORY=kitdine/homebrew-tap \
    bash "$root/scripts/update-homebrew-tap-pr.sh" "$checkout" "$rendered" "$tag" cask >/dev/null 2>&1

  branch="$expected_token-$tag"
  git --git-dir="$bare" show "refs/heads/$branch:Casks/$expected_token.rb" >"$case_root/remote.rb"
  cmp "$rendered" "$case_root/remote.rb"
  changed=$(git --git-dir="$bare" diff --name-only "refs/heads/main..refs/heads/$branch")
  test "$changed" = "Casks/$expected_token.rb"
  grep -F -- "--title $expected_token $tag" "$gh_log" >/dev/null
  grep -F -- "--head $branch" "$gh_log" >/dev/null
  grep -F 'CLI-only formula is unchanged' "$gh_log" >/dev/null || \
    grep -F 'stable cask and the CLI-only formula are unchanged' "$gh_log" >/dev/null
)

run_cask_tap_case stable v1.2.3 agentdeck-app
run_cask_tap_case rc v1.2.3-rc.1 agentdeck-app-rc

if PATH="$tap_bin:$PATH" TEST_GH_LOG="$temporary/unused.log" \
     bash "$root/scripts/update-homebrew-tap-pr.sh" \
     "$temporary/cask-tap-stable/checkout" "$stable_cask" v1.2.3 formulaish >/dev/null 2>&1; then
  echo "tap update accepted an unknown artifact kind" >&2
  exit 1
fi

# 9. The aggregate gate actually reaches these checks. A gate that is not in the
# command that runs it does not run, and that is indistinguishable from passing.
gate_plan="$temporary/release-verify-plan.txt"
make -n -C "$root" release-verify >"$gate_plan" 2>/dev/null
for expected in \
  scripts/check-widget-sandbox.sh \
  scripts/test-macos-widget-registration.sh \
  scripts/test-macos-widget-acceptance.py \
  scripts/test-macos-distribution.sh \
  scripts/test-cask-migration.sh; do
  if ! grep -F "$expected" "$gate_plan" >/dev/null; then
    echo "release-verify does not reach $expected" >&2
    exit 1
  fi
done

printf 'macOS distribution packaging: PASS\n'
