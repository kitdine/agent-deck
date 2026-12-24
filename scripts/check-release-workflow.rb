# frozen_string_literal: true

require "yaml"

abort "usage: check-release-workflow.rb <workflow>" unless ARGV.length == 1

workflow = YAML.safe_load(File.read(ARGV.fetch(0)), aliases: true)
jobs = workflow.fetch("jobs")
release = jobs.fetch("release")
homebrew = jobs.fetch("homebrew")
desktop = jobs.fetch("desktop")
cask = jobs.fetch("cask")

def step(job, name)
  job.fetch("steps").find { |candidate| candidate["name"] == name } ||
    raise("missing workflow step: #{name}")
end

def require_text(text, expected, context)
  raise("#{context} must contain #{expected.inspect}") unless text.include?(expected)
end

def reject_text(text, rejected, context)
  raise("#{context} must not contain #{rejected.inspect}") if text.include?(rejected)
end

def require_order(text, context, *fragments)
  next_offset = 0
  fragments.each do |fragment|
    found = text.index(fragment, next_offset)
    abort "#{context} must run #{fragment.inspect} in order" unless found
    next_offset = found + fragment.length
  end
end

def require_run(step, expected, context)
  abort "#{context} must use the approved command block" unless step.fetch("run").strip == expected.strip
end

def condition(value)
  value.to_s.strip.sub(/\A\$\{\{\s*(.*?)\s*\}\}\z/m, '\1').gsub(/\s+/, " ").strip
end

def require_strict_shell(step)
  if step.key?("shell") || step.key?("continue-on-error") ||
     !step.fetch("run").match?(/\A(?:set \+x\n)?set -euo pipefail\n/)
    abort "#{step.fetch('name')} must fail on errors with an explicit set -euo pipefail"
  end
end

def require_secret_scope(node, appcast)
  case node
  when Hash
    node.each do |key, value|
      next if node.equal?(appcast) && key == "run"
      next if node.equal?(appcast.fetch("env")) && key == "SPARKLE_ED_PRIVATE_KEY"

      abort "the Sparkle secret must belong to the stable appcast step only" if key == "SPARKLE_ED_PRIVATE_KEY"
      require_secret_scope(value, appcast)
    end
  when Array
    node.each { |value| require_secret_scope(value, appcast) }
  when String
    if node.match?(/\bsecrets\s*(?:\.\s*SPARKLE_ED_PRIVATE_KEY\b|\[\s*["']SPARKLE_ED_PRIVATE_KEY["']\s*\])/i)
      abort "the Sparkle secret must belong to the stable appcast step only"
    end
  end
end

def require_mode(step, mode)
  abort "#{step.fetch('name')} must run only in #{mode} mode" unless
    condition(step["if"]) == "steps.inventory.outputs.mode == '#{mode}'"
end

raise "default workflow permissions must be contents: read" unless workflow.dig("permissions", "contents") == "read"
raise "release job must have contents: write" unless release.dig("permissions", "contents") == "write"
raise "Homebrew job must have contents: read" unless homebrew.dig("permissions", "contents") == "read"

release_checkout = step(release, "Check out repository")
raise "release checkout must not persist credentials" unless release_checkout.dig("with", "persist-credentials") == false
homebrew_checkout = step(homebrew, "Check out AgentDeck")
raise "Homebrew checkout must not persist credentials" unless homebrew_checkout.dig("with", "persist-credentials") == false

notes_run = step(release, "Extract annotated release notes").fetch("run")
require_text(notes_run, "scripts/release-notes-from-tag.sh", "release-note extraction")
publish_step = step(release, "Publish GitHub Release")
require_strict_shell(publish_step)
publish_run = publish_step.fetch("run")
require_text(publish_run, "--notes-file", "release publication")
reject_text(File.read(ARGV.fetch(0)), "--notes-from-tag", "release workflow")
require_order(publish_run, "release latest selection",
              'if [[ "$GITHUB_REF_NAME" == *-rc.* ]]; then', "prerelease_flag=(--prerelease)",
              'gh api --paginate --slurp "/repos/$GITHUB_REPOSITORY/releases?per_page=100"',
              '!release.fetch("draft") && !release.fetch("prerelease") && release.fetch("published_at")',
              'prior && (prior <=> candidate) >= 0', "gh release create", '--latest="$latest"',
              'echo "latest=$latest" >>"$GITHUB_OUTPUT"')
require_text(publish_run, "latest=false", "release latest selection")
require_text(publish_run, 'Integer(part, 10)', "semantic version comparison")
reject_text(publish_run, "gh release list", "release latest selection")
reject_text(publish_run, "git tag", "release latest selection")
cli_publication = <<~'SH'
  gh release create "$GITHUB_REF_NAME" \
    "dist/agentdeck_${GITHUB_REF_NAME}_darwin_arm64.tar.gz" \
    "dist/agentdeck_${GITHUB_REF_NAME}_darwin_amd64.tar.gz" \
    "dist/agentdeck_${GITHUB_REF_NAME}_checksums.txt" \
    --verify-tag \
    --title "AgentDeck $GITHUB_REF_NAME" \
    --notes-file "$RUNNER_TEMP/release-notes.md" \
    --latest="$latest" ${prerelease_flag[@]+"${prerelease_flag[@]}"}
  echo "latest=$latest" >>"$GITHUB_OUTPUT"
SH
abort "CLI release publication must attach only its three CLI assets" unless
  publish_run.end_with?(cli_publication)
abort "release must expose its latest decision" unless
  release.dig("outputs", "latest") == "${{ steps.publish.outputs.latest }}"

tap_tag = "((!contains(github.ref_name, '-') && needs.release.outputs.latest == 'true') || " \
  "contains(github.ref_name, '-rc.'))"
expected_condition = "always() && " \
  "((github.event_name == 'push' && needs.release.result == 'success' && " \
  "#{tap_tag}) || " \
  "github.event_name == 'workflow_dispatch')"
raise "Homebrew job condition must allow only successful latest stable/RC pushes or manual dispatch" unless condition(homebrew["if"]) == expected_condition
raise "Homebrew job must depend on release" unless homebrew.fetch("needs") == "release"

select_formula = step(homebrew, "Select Homebrew formula")
raise "formula selection step must expose outputs" unless select_formula["id"] == "formula"
select_run = select_formula.fetch("run")
%w[formula_name=agentdeck formula_name=agentdeck-rc GITHUB_OUTPUT].each do |expected|
  require_text(select_run, expected, "formula selection")
end

render_run = step(homebrew, "Render Homebrew formula").fetch("run")
require_text(render_run, "scripts/render-homebrew-formula.sh", "formula rendering")
require_text(render_run, "steps.formula.outputs.name", "formula rendering")
verify_run = step(homebrew, "Verify Homebrew install and completions").fetch("run")
%w[formula_name brew\ install brew\ test bash\ --noprofile zsh\ -f fish\ --no-config].each do |expected|
  require_text(verify_run, expected, "Homebrew verification")
end

tap_checkout = step(homebrew, "Check out Homebrew tap")
raise "tap checkout must use HOMEBREW_TAP_TOKEN" unless tap_checkout.dig("with", "token") == "${{ secrets.HOMEBREW_TAP_TOKEN }}"
raise "tap checkout must fetch full history for safe branch reuse" unless tap_checkout.dig("with", "fetch-depth") == 0
guard_step = step(homebrew, "Reject manual stable formula downgrades")
steps = homebrew.fetch("steps")
abort "manual stable formula guard must run after checkout and before the PR" unless
  steps.index(tap_checkout) < steps.index(guard_step) && steps.index(guard_step) < steps.index(step(homebrew, "Open formula update pull request"))
abort "manual stable formula guard must cover manual stable dispatch" unless
  condition(guard_step["if"]) == "github.event_name == 'workflow_dispatch' && steps.formula.outputs.name == 'agentdeck'"
require_strict_shell(guard_step)
require_run(guard_step, <<~'SH', "manual stable formula guard")
  set -euo pipefail
  ruby -rrubygems -e '
    versions = File.read("homebrew-tap/Formula/agentdeck.rb").scan(/^\s*version "(\d+\.\d+\.\d+)"\s*$/).flatten
    abort "Cannot determine stable tap version" unless versions.one?
    target = ENV.fetch("RELEASE_TAG").delete_prefix("v")
    abort "Refusing stable formula downgrade" if Gem::Version.new(target) < Gem::Version.new(versions.first)
  '
SH
update_run = step(homebrew, "Open formula update pull request").fetch("run")
require_text(update_run, "scripts/update-homebrew-tap-pr.sh", "tap PR update")
require_text(update_run, "steps.formula.outputs.name", "tap PR update")

# The desktop channel: built from the same commit, signed with a run-scoped
# credential, notarized, and uploaded beside the CLI archives of the same tag.
raise "desktop job must have contents: write" unless desktop.dig("permissions", "contents") == "write"
raise "desktop job must depend on release" unless desktop.fetch("needs") == "release"
raise "desktop job needs the macOS 26 runner" unless desktop.fetch("runs-on") == "macos-26"
desktop_checkout = step(desktop, "Check out repository")
raise "desktop checkout must not persist credentials" unless desktop_checkout.dig("with", "persist-credentials") == false

build_step = step(desktop, "Build the universal desktop candidate")
require_mode(build_step, "upload")
build_run = build_step.fetch("run")
%w[make\ build-macos-release VERSION= COMMIT= APP_VERSION= APP_BUILD_NUMBER=].each do |expected|
  require_text(build_run, expected, "desktop candidate build")
end

certificate_step = step(desktop, "Import the Developer ID certificate")
certificate_run = certificate_step.fetch("run")
require_text(certificate_run, "security create-keychain", "certificate import")
require_text(certificate_run, "RUNNER_TEMP", "certificate import")
reject_text(certificate_run, "login.keychain", "certificate import")
raise "certificate import must read the certificate from secrets" unless
  certificate_step.dig("env", "MACOS_CERTIFICATE") == "${{ secrets.MACOS_CERTIFICATE }}"

notary_run = step(desktop, "Store the notarization credential").fetch("run")
require_text(notary_run, "xcrun notarytool store-credentials agentdeck-release", "notarization credential")
# Storing the profile into a run-scoped keychain and submitting without naming
# it is the failure this pairing check exists to make impossible: notarytool
# would read the login keychain and reject a credential this job just wrote.
signing_keychain = "$RUNNER_TEMP/agentdeck-signing.keychain-db"
require_text(notary_run, "--keychain \"#{signing_keychain}\"", "notarization credential")

package_step = step(desktop, "Sign, notarize, staple, and assess the desktop artifacts")
package_env = package_step.fetch("env")
raise "packaging must use the Developer ID identity from secrets" unless
  package_env.fetch("AGENTDECK_SIGN_IDENTITY") == "${{ secrets.MACOS_SIGN_IDENTITY }}"
raise "packaging must require a passing Gatekeeper assessment" unless
  package_env.fetch("AGENTDECK_REQUIRE_GATEKEEPER") == "1"
raise "a release must never skip notarization" if package_env.key?("AGENTDECK_SKIP_NOTARIZATION")
require_run(package_step, <<~'SH', "desktop packaging must check App and Widget build numbers before signing")
  set -euo pipefail
  expected_build=$(bash scripts/macos-build-number.sh "$RELEASE_TAG")
  app=apps/macos/build/DerivedData/Build/Products/Release/AgentDeck.app
  for plist in "$app/Contents/Info.plist" "$app/Contents/PlugIns/AgentDeckWidget.appex/Contents/Info.plist"; do
    if [[ $(plutil -extract CFBundleVersion raw -o - "$plist") != "$expected_build" ]]; then
      echo "Refusing to package $plist without CFBundleVersion $expected_build from $RELEASE_TAG." >&2
      exit 1
    fi
  done
  make package-macos-app VERSION="$RELEASE_TAG" MACOS_APP="$app"
SH
packaging_keychain = package_step.dig("env", "AGENTDECK_NOTARY_KEYCHAIN").to_s
unless packaging_keychain.end_with?("/agentdeck-signing.keychain-db")
  raise "desktop packaging must submit against the same run-scoped keychain the credential was stored in"
end

upload_step = step(desktop, "Upload desktop assets")
require_mode(upload_step, "upload")
abort "desktop upload must use the stable appcast decision" unless
  upload_step.dig("env", "PUBLISH_APPCAST") == "${{ steps.inventory.outputs.appcast }}"
jobs.each_value do |job|
  job.fetch("steps", []).each do |entry|
    commands = entry.fetch("run", "").gsub(/\\\n[ \t]*/, " ")
    reject_text(commands, "--clobber", "release workflow")
    if commands.match?(/["']?gh["']?\s+["']?release["']?\s+["']?delete-asset\b/)
      abort "release asset deletion belongs to the maintainer"
    end
    if !entry.equal?(upload_step) && commands.match?(/["']?gh["']?\s+["']?release["']?\s+["']?upload\b/)
      abort "only the desktop asset upload step may upload release assets"
    end
  end
end
require_run(upload_step, <<~'SH', "desktop asset upload")
  set -euo pipefail
  # The CLI checksum asset already uses the case-insensitive release name.
  mv "dist/AgentDeck_${RELEASE_TAG}_checksums.txt" \
     "dist/AgentDeck_${RELEASE_TAG}_desktop_checksums.txt"
  gh release upload "$RELEASE_TAG" \
    "dist/AgentDeck_${RELEASE_TAG}_universal.dmg" \
    "dist/AgentDeck_${RELEASE_TAG}_universal.zip" \
    "dist/AgentDeck_${RELEASE_TAG}_desktop_checksums.txt"
  if [[ $PUBLISH_APPCAST == true ]]; then
    gh release upload "$RELEASE_TAG" dist/appcast.xml
  fi
SH

inventory = step(desktop, "Classify desktop release assets")
abort "asset classification must expose inventory outputs" unless inventory["id"] == "inventory" && !inventory.key?("if")
inventory_run = inventory.fetch("run")
require_order(inventory_run, "desktop asset inventory",
              'if [[ "$RELEASE_TAG" == *-rc.* ]]; then', "appcast=false",
              'echo "appcast=$appcast" >>"$GITHUB_OUTPUT"',
              'gh api --paginate "/repos/$GITHUB_REPOSITORY/releases/$release_id/assets?per_page=100"',
              'if [[ $appcast == true ]]; then', "expected+=(appcast.xml)",
              'grep -Fxq -- "$asset" <<<"$listing"',
              'if [[ -z $existing_names ]]; then', 'echo "mode=upload" >>"$GITHUB_OUTPUT"',
              'elif [[ -z $missing_names ]]; then', 'echo "mode=reuse" >>"$GITHUB_OUTPUT"',
              'Existing: $existing_names; missing: $missing_names', "exit 1")
require_mode(package_step, "upload")
require_mode(certificate_step, "upload")
require_mode(step(desktop, "Store the notarization credential"), "upload")

existing = step(desktop, "Verify existing desktop checksums")
require_mode(existing, "reuse")
require_order(existing.fetch("run"), "existing desktop asset verification",
              'gh release download "$RELEASE_TAG"', 'shasum -a 256 "$dmg" "$zip"',
              'cmp -s "$checksums" expected-checksums.txt')

production = step(desktop, "Verify production Sparkle values")
abort "production values must be checked for stable and RC" if production.key?("if")
require_order(production.fetch("run"), "desktop production value verification",
              '${AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE+set}${AGENTDECK_SPARKLE_PUBLIC_KEY_FILE+set}${AGENTDECK_SPARKLE_FEED_URL+set}${AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX+set}',
              "https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml",
              'cat packaging/sparkle/public-ed-key.txt',
              'plutil -extract SUFeedURL raw -o - "$1") == "$production_feed"',
              'plutil -extract SUPublicEDKey raw -o - "$1") == "$production_key"',
              'verify_production_plist "$app_plist"',
              'unzip -p "$archive" AgentDeck.app/Contents/Info.plist',
              'verify_production_plist "$zip_plist"')
require_order(production.fetch("run"), "desktop production build number verification",
              'expected_build=$(bash scripts/macos-build-number.sh "$RELEASE_TAG")',
              'plutil -extract CFBundleVersion raw -o - "$1") == "$expected_build"',
              '! verify_release_build "$app_plist" || ! verify_release_build "$widget_plist"',
              '! verify_release_build "$zip_plist"',
              'unzip -p "$archive" AgentDeck.app/Contents/PlugIns/AgentDeckWidget.appex/Contents/Info.plist',
              '! verify_release_build "$zip_plist"')

appcast = step(desktop, "Generate or verify the stable appcast")
abort "appcast must run only for stable releases" unless condition(appcast["if"]) == "steps.inventory.outputs.appcast == 'true'"
expected_appcast_env = {
  "DESKTOP_MODE" => "${{ steps.inventory.outputs.mode }}",
  "EXISTING" => "${{ steps.inventory.outputs.existing }}",
  "SPARKLE_ED_PRIVATE_KEY" => "${{ secrets.SPARKLE_ED_PRIVATE_KEY }}"
}
abort "stable appcast must use only the approved inventory and credential inputs" unless appcast["env"] == expected_appcast_env
require_secret_scope(workflow, appcast)
# This allowlist is for the single credential-bearing step. Adding a shell
# statement, even with no key name on that line, changes the credential scope.
require_run(appcast, <<~'SH', "stable appcast with stdin-only signing")
  set +x
  set -euo pipefail
  if [[ -z ${SPARKLE_ED_PRIVATE_KEY:-} ]]; then
    echo "M1b requires SPARKLE_ED_PRIVATE_KEY for a stable release." >&2
    exit 1
  fi
  sparkle_key=$SPARKLE_ED_PRIVATE_KEY
  unset SPARKLE_ED_PRIVATE_KEY
  if [[ $DESKTOP_MODE == reuse ]]; then
    existing_dir="$RUNNER_TEMP/published-desktop"
    if ! printf '%s\n' "$sparkle_key" | bash scripts/render-appcast.sh --verify "$RELEASE_TAG" \
        "$existing_dir/AgentDeck_${RELEASE_TAG}_universal.zip" "$existing_dir/appcast.xml"; then
      echo "Cannot reuse desktop assets. Existing: $EXISTING; missing: none." >&2
      echo "Delete all desktop assets for this tag, then rerun only the desktop job." >&2
      exit 1
    fi
  else
    bash scripts/release-notes-from-tag.sh \
      origin "$RELEASE_TAG" "$GITHUB_SHA" "$RUNNER_TEMP/release-notes.md"
    printf '%s\n' "$sparkle_key" | bash scripts/render-appcast.sh "$RELEASE_TAG" \
      "dist/AgentDeck_${RELEASE_TAG}_universal.zip" "$RUNNER_TEMP/release-notes.md" dist
  fi
  unset sparkle_key
SH

desktop_steps = desktop.fetch("steps")
notary_step = step(desktop, "Store the notarization credential")
chain = [inventory, build_step, certificate_step, notary_step, package_step, existing, production, appcast, upload_step]
unless chain.map { |entry| desktop_steps.index(entry) }.each_cons(2).all? { |left, right| left < right }
  abort "desktop assets must be classified, verified and signed before upload"
end
[workflow, release, desktop].each do |scope|
  abort "protected release steps must not inherit a custom shell template" if scope.dig("defaults", "run", "shell")
end
chain.each { |entry| require_strict_shell(entry) }

keychain_step = step(desktop, "Remove the signing keychain")
raise "the signing keychain must be removed even when an upload job fails" unless
  condition(keychain_step["if"]) == "always() && steps.inventory.outputs.mode == 'upload'"

# The cask channel writes Casks/, never Formula/, and only after the DMG exists.
raise "cask job condition must require latest stable or RC after desktop success" unless
  condition(cask["if"]) == "always() && github.event_name == 'push' && needs.desktop.result == 'success' && #{tap_tag}"
raise "cask job must have contents: read" unless cask.dig("permissions", "contents") == "read"
raise "cask job must depend on release and desktop" unless cask.fetch("needs") == %w[release desktop]
select_cask = step(cask, "Select Homebrew cask")
raise "cask selection step must expose outputs" unless select_cask["id"] == "cask"
%w[cask_token=agentdeck-app cask_token=agentdeck-app-rc GITHUB_OUTPUT].each do |expected|
  require_text(select_cask.fetch("run"), expected, "cask selection")
end
render_cask_run = step(cask, "Render Homebrew cask").fetch("run")
require_text(render_cask_run, "scripts/render-homebrew-cask.sh", "cask rendering")
require_text(render_cask_run, "steps.cask.outputs.token", "cask rendering")
verify_cask_run = step(cask, "Verify cask install, completions, and uninstall").fetch("run")
["brew install --cask", "brew uninstall --cask", "spctl --assess", "AgentDeckWidget.appex"].each do |expected|
  require_text(verify_cask_run, expected, "cask verification")
end
cask_pr_run = step(cask, "Open cask update pull request").fetch("run")
require_text(cask_pr_run, "scripts/update-homebrew-tap-pr.sh", "cask tap PR")
require_text(cask_pr_run, "\"$RELEASE_TAG\" cask", "cask tap PR")
