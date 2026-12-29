# frozen_string_literal: true

require "yaml"

abort "usage: check-release-preflight-workflows.rb <preflight-workflow> <release-workflow>" unless ARGV.length == 2

preflight_path, release_path = ARGV
preflight = YAML.safe_load(File.read(preflight_path), aliases: true)
release = YAML.safe_load(File.read(release_path), aliases: true)

def workflow_trigger(workflow)
  workflow["on"] || workflow[true]
end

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

def condition(value)
  value.to_s.strip.sub(/\A\$\{\{\s*(.*?)\s*\}\}\z/m, '\1').gsub(/\s+/, " ").strip
end

def references_production_key?(value)
  case value
  when Hash
    value.any? { |key, entry| references_production_key?(key) || references_production_key?(entry) }
  when Array
    value.any? { |entry| references_production_key?(entry) }
  when String
    value.match?(/\bSPARKLE_ED_PRIVATE_KEY\b/i)
  end
end

def require_native_checks(job, name, required_steps)
  raise "#{name} must run on macos-26" unless job.fetch("runs-on") == "macos-26"
  %w[if continue-on-error defaults].each do |key|
    raise "#{name} must not override #{key}" if job.key?(key)
  end
  raise "#{name} required steps changed" unless job.fetch("steps").map { |entry| entry["name"] } == required_steps
  job.fetch("steps").each do |entry|
    %w[if continue-on-error shell].each do |key|
      raise "#{name} step #{entry['name']} must not override #{key}" if entry.key?(key)
    end
  end
  checkout = step(job, "Check out exact target")
  raise "#{name} checkout must use target_sha and discard credentials" unless
    checkout["uses"] == "actions/checkout@v4" &&
    checkout["with"] == {"ref" => "${{ inputs.target_sha }}", "fetch-depth" => 0, "persist-credentials" => false}
  setup = step(job, "Set up Go")
  raise "#{name} must use the pinned Go toolchain and cache" unless
    setup["uses"] == "actions/setup-go@v5" && setup["with"] == {"go-version-file" => "go.mod", "cache" => true}
end

def require_run(job, name, command)
  raise "#{name} must run the approved command" unless step(job, name).fetch("run").strip == command.strip
end

trigger = workflow_trigger(preflight)
raise "preflight must be manual workflow_dispatch only" unless trigger.is_a?(Hash) && trigger.keys == ["workflow_dispatch"]

inputs = trigger.fetch("workflow_dispatch").fetch("inputs")
%w[target_sha real_state_evidence_id].each do |name|
  input = inputs.fetch(name)
  raise "preflight input #{name} must be required" unless input["required"] == true
  raise "preflight input #{name} must be a string" unless input["type"] == "string"
end

raise "preflight default permissions must be contents: read" unless preflight.dig("permissions", "contents") == "read"
preflight_jobs = preflight.fetch("jobs").values
([preflight] + preflight_jobs).each do |scope|
  permissions = scope["permissions"]
  if permissions == "write-all" || (permissions.is_a?(Hash) && permissions.value?("write"))
    abort "preflight must not receive write permissions"
  end
end
steps = preflight_jobs.flat_map { |job| job.fetch("steps", []) }
([preflight] + preflight_jobs + steps).each do |scope|
  if %w[env with run].any? { |field| references_production_key?(scope[field]) }
    abort "preflight credential boundary must not contain SPARKLE_ED_PRIVATE_KEY"
  end
end
raise "preflight must not override workflow shell defaults" if preflight.key?("defaults")

desktop = preflight.fetch("jobs").fetch("desktop")
job = preflight.fetch("jobs").fetch("preflight")
swift_test_step = "Run Swift tests and the widget sandbox gate"
require_native_checks(job, "preflight", [
  "Check out exact target", "Require exact target SHA", "Require an arm64 runner", "Set up Go",
  "Install fish", "Run technical preflight"
])
require_native_checks(desktop, "desktop", [
  "Check out exact target", "Require exact target SHA", "Select the pinned Xcode", "Set up Go",
  swift_test_step, "Build and package the desktop candidate"
])
identity = <<~'SH'
  [[ "$TARGET_SHA" =~ ^[0-9a-f]{40}$ ]]
  test "$EVENT_SHA" = "$TARGET_SHA"
  test "$(git rev-parse HEAD)" = "$TARGET_SHA"
SH
require_run(desktop, "Require exact target SHA", identity)
require_run(job, "Require exact target SHA", identity + 'test "$(git cat-file -t "$TARGET_SHA")" = commit')
require_run(job, "Require an arm64 runner", 'test "$(uname -m)" = arm64')
require_run(job, "Install fish", "brew install fish")
require_run(job, "Run technical preflight", "make release-verify-without-race")
require_run(desktop, "Select the pinned Xcode", <<~'SH')
  xcode=$(ls -d /Applications/Xcode_26*.app 2>/dev/null | sort -V | tail -1)
  if [[ -z $xcode ]]; then
    echo "no Xcode 26 installation is available on this runner" >&2
    exit 1
  fi
  sudo xcode-select --switch "$xcode/Contents/Developer"
  xcodebuild -version
SH
require_run(desktop, swift_test_step, <<~'SH')
  make test-macos-app
  make check-widget-sandbox
SH
hosted_runner = "${{ runner.environment || 'unavailable' }}"
raise "#{swift_test_step} must bind step env AGENTDECK_HOSTED_DESKTOP to #{hosted_runner}" unless
  step(desktop, swift_test_step).dig("env", "AGENTDECK_HOSTED_DESKTOP") == hosted_runner
desktop_run = step(desktop, "Build and package the desktop candidate").fetch("run")
# Check the complete prefix that consumes the derived build number. An
# assignment, function or second build inserted in this prefix must fail.
desktop_build = <<~'SH'
  set +x
  set -euo pipefail
  app_version=$(awk -F'=' '/^AGENTDECK_MARKETING_VERSION/ { gsub(/ /, "", $2); print $2 }' \
    apps/macos/Config/AgentDeck.xcconfig)
  macos_build_number=$(bash scripts/macos-build-number.sh "v$app_version")
  tag="v$app_version"
  make build-macos-release \
    VERSION="$tag" \
    COMMIT="$TARGET_SHA" \
    BRANCH=preflight \
    APP_VERSION="$app_version" \
    APP_BUILD_NUMBER="$macos_build_number"
SH
abort "desktop build number must be derived from the tag and passed unchanged to make" unless desktop_run.start_with?(desktop_build)

# Bind the temporary keychain scope to the exact parenthesized command
# group, including the installed EXIT trap before the first keychain change.
keychain_setup = <<~'SH'

  umask 077
  scratch=$(mktemp -d "$RUNNER_TEMP/agentdeck-sparkle-preflight.XXXXXX")
  trap 'rm -rf "$scratch"' EXIT
  source scripts/render-appcast.sh
  prepare_sparkle_archive "$scratch"
  export AGENTDECK_SPARKLE_TOOLS_ARCHIVE="$scratch/$sparkle_archive"
  tar -xf "$AGENTDECK_SPARKLE_TOOLS_ARCHIVE" -C "$scratch" ./bin/generate_keys

  # Sparkle 2.11.0 writes to the default keychain. Scope the search
  # list and default to this disposable keychain during generation.
  (
    original_default=$(security default-keychain -d user | sed -E 's/^[[:space:]]*"([^"]+)"[[:space:]]*$/\1/')
    original_listing=$(security list-keychains -d user)
    original_keychains=()
    while IFS= read -r entry; do
      entry=${entry#*\"}
      entry=${entry%\"}
      if [[ -n $entry ]]; then
        original_keychains+=("$entry")
      fi
    done <<<"$original_listing"
    [[ -n $original_default && -f $original_default && ${#original_keychains[@]} -gt 0 ]]
    keychain="$scratch/sparkle.keychain-db"
    password=$(openssl rand -hex 32)
    restore_preflight_keychains() {
      local cleanup_exit=$?
      trap - EXIT
      security default-keychain -d user -s "$original_default" || cleanup_exit=1
      security list-keychains -d user -s "${original_keychains[@]}" || cleanup_exit=1
      if [[ -f $keychain ]]; then
        security delete-keychain "$keychain" || cleanup_exit=1
      fi
      exit "$cleanup_exit"
    }
    trap restore_preflight_keychains EXIT
    security create-keychain -p "$password" "$keychain"
    security unlock-keychain -p "$password" "$keychain"
    security list-keychains -d user -s "$keychain"
    security default-keychain -d user -s "$keychain"
    account=agentdeck-preflight
    "$scratch/bin/generate_keys" --account "$account" >/dev/null
    "$scratch/bin/generate_keys" --account "$account" -p >"$scratch/public-ed-key.txt"
    "$scratch/bin/generate_keys" --account "$account" -x "$scratch/private-ed-key.txt" >/dev/null
  )
SH
prefix = desktop_build + keychain_setup
unless desktop_run.start_with?(prefix)
  abort "temporary preflight keychain must install its restore trap before changes and finish in a subshell"
end
# The packaging tail is straight-line: there is no track or opt-in guard
# between a successful package command and the two required Sparkle calls.
packaging_run = <<~'SH'

  AGENTDECK_SKIP_NOTARIZATION=1 \
    AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1 \
    AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$scratch/public-ed-key.txt" \
    AGENTDECK_SPARKLE_FEED_URL=http://127.0.0.1:9/appcast.xml \
    make package-macos-app VERSION="$tag"
  test_dir=dist/sparkle-test
  zip="$test_dir/AgentDeck_${tag}_universal.zip"
  printf '## Preflight\n\nIsolated Sparkle release candidate.\n' >"$scratch/release-notes.md"
  export AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX=http://127.0.0.1:9/
  bash scripts/render-appcast.sh "$tag" "$zip" "$scratch/release-notes.md" "$test_dir" \
    <"$scratch/private-ed-key.txt"
  bash scripts/render-appcast.sh --verify "$tag" "$zip" "$test_dir/appcast.xml" \
    <"$scratch/private-ed-key.txt"
SH
abort "isolated desktop packaging and appcast rehearsal must render and verify unconditionally with the temporary key on stdin" unless
  desktop_run.delete_prefix(prefix) == packaging_run

race = preflight.fetch("jobs").fetch("race")
raise "release race must use the shared race workflow" unless race["uses"] == "./.github/workflows/go-race.yml"
race_shards = 5
raise "release race must cover the same target in five macOS shards" unless
  race.dig("with", "target_sha") == "${{ inputs.target_sha }}" &&
  race.dig("with", "runner") == "macos-26" && race.dig("with", "shards") == race_shards

job = preflight.fetch("jobs").fetch("evidence")
raise "preflight evidence must wait for all checks" unless job["needs"] == %w[preflight desktop race]
required_results = step(job, "Require complete preflight results")
raise "preflight evidence must check all results before building" unless
  job.fetch("steps").first == required_results
results_env = {
  "PREFLIGHT_RESULT" => "${{ needs.preflight.result }}",
  "DESKTOP_RESULT" => "${{ needs.desktop.result }}",
  "RACE_RESULT" => "${{ needs.race.result }}"
}
race_shards.times do |index|
  results_env["RACE_SHARD_#{index}"] = "${{ needs.race.outputs.shard_#{index} }}"
end
raise "preflight evidence must bind each race shard output" unless required_results["env"] == results_env

results_run = <<~SH
  test "$PREFLIGHT_RESULT" = success
  test "$DESKTOP_RESULT" = success
  test "$RACE_RESULT" = success
  for shard in #{(0...race_shards).to_a.join(" ")}; do
    result="RACE_SHARD_$shard"
    if [[ "${!result}" != success ]]; then
      echo "Release race shard $shard did not report success." >&2
      exit 1
    fi
  done
SH
raise "preflight evidence must require success from all race shards" unless required_results["run"] == results_run
artifact_run = step(job, "Build and verify candidate artifacts").fetch("run")
require_text(artifact_run, "make release-artifact-verify", "candidate artifact verification")
require_text(artifact_run, "preflight-$TARGET_SHA", "candidate artifact verification")

manifest_run = step(job, "Write preflight evidence manifest").fetch("run")
manifest_command = <<~'SH'
  app_version=$(awk -F'=' '/^AGENTDECK_MARKETING_VERSION/ { gsub(/ /, "", $2); print $2 }' \
    apps/macos/Config/AgentDeck.xcconfig)
  macos_build_number=$(bash scripts/macos-build-number.sh "v$app_version")
  ARTIFACT_VERSION="preflight-$TARGET_SHA"
  ruby scripts/release-preflight-manifest.rb create \
    dist/release-preflight.json \
    "$GITHUB_REPOSITORY" \
    "$TARGET_SHA" \
    "$GITHUB_RUN_ID" \
    "$REAL_STATE_EVIDENCE_ID" \
    "$macos_build_number" \
    "dist/agentdeck_${ARTIFACT_VERSION}_checksums.txt"
SH
abort "preflight build number must be derived from the tag and passed unchanged to the manifest" unless
  manifest_run.strip == manifest_command.strip

upload = step(job, "Upload preflight evidence")
raise "preflight artifacts must use upload-artifact v4" unless upload.fetch("uses") == "actions/upload-artifact@v4"
raise "preflight artifact name must bind target_sha" unless upload.dig("with", "name") == "release-preflight-${{ inputs.target_sha }}"
raise "missing preflight artifacts must fail" unless upload.dig("with", "if-no-files-found") == "error"
expected_files = [
  "dist/release-preflight.json",
  "dist/agentdeck_preflight-${{ inputs.target_sha }}_darwin_arm64.tar.gz",
  "dist/agentdeck_preflight-${{ inputs.target_sha }}_darwin_amd64.tar.gz",
  "dist/agentdeck_preflight-${{ inputs.target_sha }}_checksums.txt"
]
abort "only the manifest and CLI evidence may be uploaded" unless upload.dig("with", "path").lines.map(&:strip) == expected_files

raise "release default permissions must allow Actions reads" unless release.dig("permissions", "actions") == "read"
release_job = release.fetch("jobs").fetch("release")
raise "release job must allow Actions reads" unless release_job.dig("permissions", "actions") == "read"

gate = step(release_job, "Require successful release preflight")
raise "release job must expose the tag-derived macOS build number" unless
  release_job.dig("outputs", "macos_build_number") == "${{ steps.build-number.outputs.macos_build_number }}"
build_number = step(release_job, "Resolve the desktop build number and require the production public key")
release_steps = release_job.fetch("steps")
publish = step(release_job, "Publish GitHub Release")
abort "release must resolve the desktop build after preflight and before publication" unless
  build_number["id"] == "build-number" &&
  release_steps.index(gate) < release_steps.index(build_number) &&
  release_steps.index(build_number) < release_steps.index(publish)
abort "release build number and M1a step must run unconditionally and fail on errors" if
  %w[if continue-on-error shell].any? { |key| build_number.key?(key) }
release_build = <<~'SH'
  set -euo pipefail
  macos_build_number=$(bash scripts/macos-build-number.sh "$GITHUB_REF_NAME")
  if [[ $GITHUB_REPOSITORY != kitdine/agent-deck ]]; then
    echo "Publishing requires kitdine/agent-deck, the repository named by the production Sparkle feed." >&2
    exit 1
  fi
  if [[ ! -s packaging/sparkle/public-ed-key.txt ]]; then
    echo "M1a requires the production Sparkle public key before release." >&2
    exit 1
  fi
  echo "macos_build_number=$macos_build_number" >>"$GITHUB_OUTPUT"
SH
abort "release build number, production repository and M1a must use the approved command block" unless
  build_number.fetch("run").strip == release_build.strip
gate_run = gate.fetch("run")
[
  "release-preflight.yml",
  "head_sha=$GITHUB_SHA",
  "gh run download",
  "release-preflight-$GITHUB_SHA",
  "scripts/release-preflight-manifest.rb verify"
].each { |expected| require_text(gate_run, expected, "release preflight gate") }
reject_text(gate_run, "--build-number-only", "release preflight gate")
reject_text(gate_run, "macos_build_number", "release preflight gate")

final_run = step(release_job, "Verify version-specific release artifacts").fetch("run")
require_text(final_run, "make release-artifact-verify", "version-specific release verification")
reject_text(final_run, "release-verify", "version-specific release verification")
abort "release workflow contains the obsolete Verify release step" if release_steps.any? { |entry| entry["name"] == "Verify release" }

release_desktop = release.fetch("jobs").fetch("desktop")
desktop_build_step = step(release_desktop, "Build the universal desktop candidate")
abort "release desktop build must run only in upload mode and fail on errors" unless
  condition(desktop_build_step["if"]) == "steps.inventory.outputs.mode == 'upload'" &&
  !desktop_build_step.key?("continue-on-error") && !desktop_build_step.key?("shell")
require_run(release_desktop, "Build the universal desktop candidate", <<~'SH')
  set -euo pipefail
  make build-macos-release \
    VERSION="$RELEASE_TAG" \
    COMMIT="$GITHUB_SHA" \
    BRANCH=release \
    APP_VERSION="${RELEASE_TAG#v}" \
    APP_BUILD_NUMBER="${{ needs.release.outputs.macos_build_number }}"
SH
