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
raise "preflight must not receive write permissions" if File.read(preflight_path).match?(/\bwrite\b/)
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
require_run(desktop, "Build and package the desktop candidate", <<~'SH')
  app_version=$(awk -F'=' '/^AGENTDECK_MARKETING_VERSION/ { gsub(/ /, "", $2); print $2 }' \
    apps/macos/Config/AgentDeck.xcconfig)
  test -n "$app_version"
  make build-macos-release \
    VERSION="v$app_version" \
    COMMIT="$TARGET_SHA" \
    BRANCH=preflight \
    APP_VERSION="$app_version" \
    APP_BUILD_NUMBER="$GITHUB_RUN_NUMBER"
  AGENTDECK_SKIP_NOTARIZATION=1 make package-macos-app VERSION="v$app_version"
SH

race = preflight.fetch("jobs").fetch("race")
raise "release race must use the shared race workflow" unless race["uses"] == "./.github/workflows/go-race.yml"
raise "release race must cover the same target in three macOS shards" unless
  race.dig("with", "target_sha") == "${{ inputs.target_sha }}" &&
  race.dig("with", "runner") == "macos-26" && race.dig("with", "shards") == 3

job = preflight.fetch("jobs").fetch("evidence")
raise "preflight evidence must wait for all checks" unless job["needs"] == %w[preflight desktop race]
raise "preflight evidence must check all results before building" unless
  job.fetch("steps").first == step(job, "Require complete preflight results")
artifact_run = step(job, "Build and verify candidate artifacts").fetch("run")
require_text(artifact_run, "make release-artifact-verify", "candidate artifact verification")
require_text(artifact_run, "preflight-$TARGET_SHA", "candidate artifact verification")

manifest_run = step(job, "Write preflight evidence manifest").fetch("run")
require_text(manifest_run, "scripts/release-preflight-manifest.rb create", "preflight manifest")
%w[TARGET_SHA GITHUB_RUN_ID GITHUB_RUN_NUMBER REAL_STATE_EVIDENCE_ID].each do |expected|
  require_text(manifest_run, expected, "preflight manifest")
end

upload = step(job, "Upload preflight evidence")
raise "preflight artifacts must use upload-artifact v4" unless upload.fetch("uses") == "actions/upload-artifact@v4"
raise "preflight artifact name must bind target_sha" unless upload.dig("with", "name") == "release-preflight-${{ inputs.target_sha }}"
raise "missing preflight artifacts must fail" unless upload.dig("with", "if-no-files-found") == "error"

raise "release default permissions must allow Actions reads" unless release.dig("permissions", "actions") == "read"
release_job = release.fetch("jobs").fetch("release")
raise "release job must allow Actions reads" unless release_job.dig("permissions", "actions") == "read"

gate = step(release_job, "Require successful release preflight")
raise "release preflight gate must expose a stable step ID" unless gate.fetch("id") == "preflight"
raise "release job must expose the verified macOS build number" unless
  release_job.dig("outputs", "macos_build_number") == "${{ steps.preflight.outputs.macos_build_number }}"
gate_run = gate.fetch("run")
[
  "release-preflight.yml",
  "head_sha=$GITHUB_SHA",
  "gh run download",
  "release-preflight-$GITHUB_SHA",
  "scripts/release-preflight-manifest.rb verify",
  "--build-number-only",
  "GITHUB_OUTPUT"
].each { |expected| require_text(gate_run, expected, "release preflight gate") }

final_run = step(release_job, "Verify version-specific release artifacts").fetch("run")
require_text(final_run, "make release-artifact-verify", "version-specific release verification")
reject_text(final_run, "release-verify", "version-specific release verification")
reject_text(File.read(release_path), "name: Verify release\n", "release workflow")

release_desktop = release.fetch("jobs").fetch("desktop")
release_desktop_run = step(release_desktop, "Build the universal desktop candidate").fetch("run")
require_text(
  release_desktop_run,
  'APP_BUILD_NUMBER="${{ needs.release.outputs.macos_build_number }}"',
  "released desktop candidate build"
)
