#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
temporary=$(mktemp -d "${TMPDIR:-/tmp}/agentdeck-release-preflight.XXXXXX")
trap 'rm -rf "$temporary"' EXIT

checker="$root/scripts/check-release-preflight-workflows.rb"
preflight="$root/.github/workflows/release-preflight.yml"
release="$root/.github/workflows/release.yml"

ruby "$checker" "$preflight" "$release"

automatic="$temporary/automatic.yml"
sed 's/^  workflow_dispatch:/  push:/' "$preflight" >"$automatic"
if ruby "$checker" "$automatic" "$release" >/dev/null 2>&1; then
  echo "preflight checker accepted an automatic trigger" >&2
  exit 1
fi

without_l4="$temporary/without-l4.yml"
sed 's/make release-verify/make verify/' "$preflight" >"$without_l4"
if ruby "$checker" "$without_l4" "$release" >/dev/null 2>&1; then
  echo "preflight checker accepted a workflow without L4" >&2
  exit 1
fi

# Required native jobs and their steps must preserve ordinary failure propagation.
mutations=(
  '      - name: Run technical preflight|        if: false'
  '  preflight:|    continue-on-error: true'
  '  desktop:|    continue-on-error: true'
  '      - name: Run Swift tests and the widget sandbox gate|        if: false'
  '      - name: Run technical preflight|        continue-on-error: true'
  '      - name: Run technical preflight|        shell: bash {0}'
)
for mutation in "${mutations[@]}"; do
  target=${mutation%|*}
  addition=${mutation#*|}
  malformed="$temporary/relaxed-preflight.yml"
  awk -v target="$target" -v addition="$addition" '
    {print; if ($0 == target) {print addition; replaced++}}
    END {if (replaced != 1) exit 1}
  ' \
    "$preflight" >"$malformed"
  if ruby "$checker" "$malformed" "$release" >/dev/null 2>&1; then
    echo "preflight checker accepted $addition after $target" >&2
    exit 1
  fi
done

without_swift="$temporary/without-swift.yml"
sed 's/make test-macos-app/echo skipped/' "$preflight" >"$without_swift"
if ruby "$checker" "$without_swift" "$release" >/dev/null 2>&1; then
  echo "preflight checker accepted a missing Swift test command" >&2
  exit 1
fi

ruby -ryaml - "$preflight" "$temporary" <<'RUBY'
  path, directory = ARGV
  workflow = YAML.safe_load(File.read(path), aliases: true)
  steps = workflow.fetch("jobs").fetch("desktop").fetch("steps")
  swift_tests = steps.find { |step| step["name"] == "Run Swift tests and the widget sandbox gate" }
  swift_env = swift_tests.fetch("env")
  key = "AGENTDECK_HOSTED_DESKTOP"
  binding = swift_env.fetch(key)

  swift_env[key] = "github-hosted"
  File.write(File.join(directory, "hosted-constant.yml"), YAML.dump(workflow))

  swift_env.delete(key)
  swift_tests.delete("env") if swift_env.empty?
  File.write(File.join(directory, "hosted-missing.yml"), YAML.dump(workflow))

  package = steps.find { |step| step["name"] == "Build and package the desktop candidate" }
  package.fetch("env")[key] = binding
  File.write(File.join(directory, "hosted-moved.yml"), YAML.dump(workflow))
RUBY
for mutation in missing constant moved; do
  if checked=$(ruby "$checker" "$temporary/hosted-$mutation.yml" "$release" 2>&1); then
    echo "preflight checker accepted the $mutation hosted desktop binding" >&2
    exit 1
  fi
  if [[ "$checked" != *"Run Swift tests and the widget sandbox gate must bind step env AGENTDECK_HOSTED_DESKTOP"* ]]; then
    printf 'Unexpected rejection of the %s hosted desktop binding\n%s\n' "$mutation" "$checked" >&2
    exit 1
  fi
done

without_artifacts="$temporary/without-artifacts.yml"
sed 's/actions\/upload-artifact@v4/actions\/upload-artifact@v3/' "$preflight" >"$without_artifacts"
if ruby "$checker" "$without_artifacts" "$release" >/dev/null 2>&1; then
  echo "preflight checker accepted an obsolete artifact upload" >&2
  exit 1
fi

without_gate="$temporary/release-without-gate.yml"
sed 's/release-preflight.yml/missing-preflight.yml/' "$release" >"$without_gate"
if ruby "$checker" "$preflight" "$without_gate" >/dev/null 2>&1; then
  echo "preflight checker accepted a release without the exact workflow gate" >&2
  exit 1
fi

with_duplicate_l4="$temporary/release-with-duplicate-l4.yml"
sed 's/make release-artifact-verify/make release-verify/' "$release" >"$with_duplicate_l4"
if ruby "$checker" "$preflight" "$with_duplicate_l4" >/dev/null 2>&1; then
  echo "preflight checker accepted duplicate L4 in the release stage" >&2
  exit 1
fi

ruby -ryaml -ropen3 - "$checker" "$preflight" "$release" "$temporary" <<'RUBY'
checker, preflight, release, temporary = ARGV
mutations = [
  ["preflight with fewer race shards", "      shards: 6", "      shards: 5", "six macOS shards"],
  ["preflight with an incorrect race shard output", 'needs.race.outputs.shard_5', 'needs.race.outputs.shard_4', "bind each race shard output"],
  ["preflight skips the final race shard result", "for shard in 0 1 2 3 4 5; do", "for shard in 0 1 2 3 4; do", "require success from all race shards"],
  ["preflight desktop build number", "APP_BUILD_NUMBER=\"$macos_build_number\"", 'APP_BUILD_NUMBER="$GITHUB_RUN_NUMBER"', "desktop build number"],
  ["preflight evidence build number", '            "$macos_build_number"', '            "$GITHUB_RUN_NUMBER"', "preflight build number"],
  ["preflight production mode", "AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=1", "AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE=0", "isolated desktop packaging"],
  ["preflight without a temporary keychain", 'security default-keychain -d user -s "$keychain"', "true", "temporary preflight keychain"],
  ["preflight without keychain restoration", 'security default-keychain -d user -s "$original_default"', "true", "temporary preflight keychain"],
  ["preflight without a public key input", 'AGENTDECK_SPARKLE_PUBLIC_KEY_FILE="$scratch/public-ed-key.txt"', "AGENTDECK_SPARKLE_PUBLIC_KEY_FILE=", "isolated desktop packaging"],
  ["preflight non-loopback feed", "AGENTDECK_SPARKLE_FEED_URL=http://127.0.0.1:9/appcast.xml", "AGENTDECK_SPARKLE_FEED_URL=https://example.invalid/appcast.xml", "isolated desktop packaging"],
  ["preflight destination", "test_dir=dist/sparkle-test", "test_dir=dist", "appcast rehearsal"],
  ["preflight signing key on the command line", '<"$scratch/private-ed-key.txt"', '"$scratch/private-ed-key.txt"', "stdin"],
  ["preflight without signing verification", "bash scripts/render-appcast.sh --verify", "bash scripts/render-appcast.sh --skip-verify", "appcast rehearsal"],
  ["preflight upload of test artifacts", "            dist/release-preflight.json\n", "            dist/release-preflight.json\n            dist/sparkle-test/**\n", "only the manifest and CLI evidence"],
  ["release build number from evidence", 'macos_build_number=$(bash scripts/macos-build-number.sh "$GITHUB_REF_NAME")',
    'macos_build_number=$(cat evidence-build-number.txt)', "release build number"],
  ["release preflight extracts build number", '            "$preflight_run_id"'.concat("\n      - name: Resolve"), '            "$preflight_run_id" --build-number-only'.concat("\n      - name: Resolve"), "release preflight gate"],
  ["release without M1a", "if [[ ! -s packaging/sparkle/public-ed-key.txt ]]; then", "if false; then", "M1a"],
  ["release from a fork", "if [[ $GITHUB_REPOSITORY != kitdine/agent-deck ]]; then", "if false; then", "production repository"]
]
variants = mutations.map do |name, before, after, diagnostic|
  source_path = name.start_with?("preflight ") ? preflight : release
  source = File.read(source_path)
  abort "FAIL: #{name} has no mutation anchor" unless source.include?(before)
  [name, source_path, source.sub(before) { after }, diagnostic]
end

def step_mutation(workflow, job, step, name, diagnostic)
  parsed = YAML.safe_load(File.read(workflow), aliases: true)
  target = parsed.fetch("jobs").fetch(job).fetch("steps").find { |entry| entry["name"] == step }
  original = target.fetch("run")
  mutated = yield original
  abort "FAIL: #{name} left the run block unchanged" if original == mutated
  _, errors, syntax = Open3.capture3("/bin/bash", "-n", stdin_data: mutated)
  abort "FAIL: #{name} produced shell syntax errors\n#{errors}" unless syntax.success?
  target["run"] = mutated
  [name, workflow, YAML.dump(parsed), diagnostic]
end

resolve = "Resolve the desktop build number and require the production public key"
manifest = "Write preflight evidence manifest"
candidate = "Build and package the desktop candidate"
[
  [release, "release", resolve, "release build number"],
  [preflight, "evidence", manifest, "preflight build number"],
  [preflight, "desktop", candidate, "desktop build number"]
].each do |workflow, job, step, diagnostic|
  variants << step_mutation(workflow, job, step, "#{job} overrides the derived build number", diagnostic) do |run|
    run.sub(/^macos_build_number=.*\n/) { |line| line + "macos_build_number=$GITHUB_RUN_NUMBER\n" }
  end
end

variants << step_mutation(preflight, "desktop", candidate, "preflight restore trap after generation", "temporary preflight keychain") do |run|
  trap_line = "  trap restore_preflight_keychains EXIT\n"
  run.sub(trap_line, "").sub(/^  .*generate_keys.* -x .*\n/) { |line| line + trap_line }
end
variants << step_mutation(preflight, "desktop", candidate, "preflight uses braces instead of a keychain subshell", "temporary preflight keychain") do |run|
  run.sub(/^\($/, "{").sub(/^\)$/, "}")
end
variants << step_mutation(preflight, "desktop", candidate, "preflight changes keychain before installing the restore trap", "temporary preflight keychain") do |run|
  run.sub(/^  trap restore_preflight_keychains EXIT\n(  security create-keychain.*\n)/) do
    Regexp.last_match(1) + "  trap restore_preflight_keychains EXIT\n"
  end
end
variants << step_mutation(release, "desktop", "Build the universal desktop candidate", "release desktop overrides the job output", "Build the universal desktop candidate") do |run|
  run.sub(/^  APP_BUILD_NUMBER=.*\n/) { |line| line.chomp + " APP_BUILD_NUMBER=7\n" }
end
{
  "optional preflight appcast rehearsal" => '[[ ${RUN_APPCAST_REHEARSAL:-0} == 1 ]]',
  "preflight skips the RC appcast rehearsal" => '[[ "$tag" != *-rc.* ]]'
}.each do |name, predicate|
  variants << step_mutation(preflight, "desktop", candidate, name, "render and verify unconditionally") do |run|
    run.sub(/^bash scripts\/render-appcast\.sh.*\z/m) do |commands|
      "if #{predicate}; then\n" + commands.lines.map { |line| "  #{line}" }.join + "fi\n"
    end
  end
end

[
  ["release", resolve, "if", false, "release build number and M1a step must run unconditionally"],
  ["release", resolve, "continue-on-error", true, "release build number and M1a step must run unconditionally"],
  ["desktop", "Build the universal desktop candidate", "if", false, "release desktop build must run only in upload mode"],
  ["desktop", "Build the universal desktop candidate", "continue-on-error", true, "release desktop build must run only in upload mode"]
].each do |job, name, field, value, diagnostic|
  parsed = YAML.safe_load(File.read(release), aliases: true)
  entry = parsed.fetch("jobs").fetch(job).fetch("steps").find { |item| item["name"] == name }
  entry[field] = value
  variants << ["#{job} #{name} overrides #{field}", release, YAML.dump(parsed), diagnostic]
end

%w[env with run].each do |field|
  parsed = YAML.safe_load(File.read(preflight), aliases: true)
  probe = {"name" => "Preflight credential probe"}
  reference = "${{ secrets['SPARKLE_ED_PRIVATE_KEY'] }}"
  probe[field] = field == "run" ? "echo '#{reference}'" : {"aliased_input" => reference}
  parsed.fetch("jobs").fetch("evidence").fetch("steps") << probe
  variants << ["preflight production credential in #{field}", preflight, YAML.dump(parsed), "preflight credential boundary"]
end

variants.each_with_index do |(name, source_path, mutated, diagnostic), index|
  path = File.join(temporary, "contract-mutation-#{index}.yml")
  YAML.safe_load(mutated, aliases: true)
  File.write(path, mutated)
  argv = source_path == preflight ? [path, release] : [preflight, path]
  output, status = Open3.capture2e("ruby", checker, *argv)
  abort "FAIL: #{name} did not trigger #{diagnostic.inspect}" unless status.exitstatus == 1 && output.include?(diagnostic)
  puts "ok - rejects #{name} (#{diagnostic})"
ensure
  File.delete(path) if path && File.exist?(path)
end

commented = File.join(temporary, "preflight-with-description.yml")
File.write(commented, "# This preflight does not use SPARKLE_ED_PRIVATE_KEY or request write permissions.\n" + File.read(preflight))
output, status = Open3.capture2e("ruby", checker, commented, release)
abort "FAIL: a YAML comment changed the credential check: #{output}" unless status.success?
puts "ok - a top-level YAML credential and write-permissions comment is accepted"
RUBY

without_build_reuse="$temporary/release-without-build-reuse.yml"
sed 's/APP_BUILD_NUMBER="${{ needs.release.outputs.macos_build_number }}"/APP_BUILD_NUMBER="1"/' \
  "$release" >"$without_build_reuse"
if ruby "$checker" "$preflight" "$without_build_reuse" >/dev/null 2>&1; then
  echo "preflight checker accepted a release that discarded the candidate build" >&2
  exit 1
fi

target_sha=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
run_id=12345
build_number=$(bash "$root/scripts/macos-build-number.sh" v0.11.2)
test "$build_number" = 110299
evidence_id=urn:ce:agent-deck:evidence:v0-4-0-release-candidate:l4:test
artifact_dir="$temporary/artifacts"
version="preflight-$target_sha"
mkdir -p "$artifact_dir"
printf 'arm64 artifact\n' >"$artifact_dir/agentdeck_${version}_darwin_arm64.tar.gz"
printf 'amd64 artifact\n' >"$artifact_dir/agentdeck_${version}_darwin_amd64.tar.gz"
(
  cd "$artifact_dir"
  shasum -a 256 \
    "agentdeck_${version}_darwin_arm64.tar.gz" \
    "agentdeck_${version}_darwin_amd64.tar.gz" \
    >"agentdeck_${version}_checksums.txt"
)

# Execute the manifest step as written and the desktop step up through make.
# The desktop boundary excludes the tool download and all keychain commands.
ruby -ryaml - "$preflight" "$temporary" <<'RUBY'
workflow, temporary = ARGV
jobs = YAML.safe_load(File.read(workflow), aliases: true).fetch("jobs")
{
  "write-manifest.sh" => ["evidence", "Write preflight evidence manifest"],
  "build-desktop.sh" => ["desktop", "Build and package the desktop candidate"]
}.each do |file, (job, name)|
  step = jobs.fetch(job).fetch("steps").find { |entry| entry["name"] == name }
  run = step.fetch("run")
  if job == "desktop"
    setup, marker, tail = run.partition("\n)\n\n")
    abort "FAIL: could not isolate the keychain-free desktop tail" if marker.empty? ||
      !tail.start_with?("AGENTDECK_SKIP_NOTARIZATION=") || tail.match?(/\bsecurity\b|generate_keys|xcodebuild/)
    flags = setup.lines.first(2).join
    File.write(File.join(temporary, "rehearse-appcast.sh"), flags + tail)
    run, boundary = run.partition(/^umask 077$/)
    abort "FAIL: no isolated desktop build prefix" if boundary.empty? || run.match?(/\bsecurity\b|generate_keys/)
  end
  File.write(File.join(temporary, file), run)
end
RUBY
fixture="$temporary/preflight-build"
mkdir -p "$fixture/scripts" "$fixture/apps/macos/Config" "$fixture/bin"
ln -s "$artifact_dir" "$fixture/dist"
cp "$root/scripts/macos-build-number.sh" "$root/scripts/release-preflight-manifest.rb" "$fixture/scripts/"
cat >"$fixture/bin/make" <<'STUB'
#!/bin/bash
set -euo pipefail
[[ $1 == build-macos-release ]]
printf '%s\n' "$@" >"$MAKE_ARGUMENTS"
STUB
chmod +x "$fixture/bin/make"

(
  cd "$fixture"
  export GITHUB_RUN_NUMBER=7 GITHUB_REPOSITORY=kitdine/agent-deck TARGET_SHA="$target_sha"
  export GITHUB_RUN_ID="$run_id" REAL_STATE_EVIDENCE_ID="$evidence_id"
  for pair in v0.11.0-rc.1=110001 v0.11.2=110299 v1.2.3=1020399; do
    tag=${pair%=*}
    expected=${pair#*=}
    printf 'AGENTDECK_MARKETING_VERSION = %s\n' "${tag#v}" >apps/macos/Config/AgentDeck.xcconfig
    /bin/bash -e "$temporary/write-manifest.sh"
    actual=$(ruby scripts/release-preflight-manifest.rb verify \
      dist "$GITHUB_REPOSITORY" "$TARGET_SHA" "$GITHUB_RUN_ID" --build-number-only)
    if [[ $actual != "$expected" ]]; then
      echo "FAIL: manifest build number for $tag is $actual, expected $expected" >&2
      exit 1
    fi
    PATH="$fixture/bin:$PATH" MAKE_ARGUMENTS="$temporary/make-arguments" /bin/bash -e "$temporary/build-desktop.sh"
    actual=$(sed -n 's/^APP_BUILD_NUMBER=//p' "$temporary/make-arguments")
    if [[ $actual != "$expected" ]]; then
      echo "FAIL: desktop make build number for $tag is $actual, expected $expected" >&2
      exit 1
    fi
    echo "ok - preflight manifest and desktop receive $tag build number $expected"
  done
)

# The extracted tail has the real package/render/verify commands and original
# failure flags. Only its external commands are replaced; no key is needed.
(
  mkdir -p "$temporary/rehearsal/scripts" "$temporary/rehearsal/bin" "$temporary/rehearsal/scratch"
  cd "$temporary/rehearsal"
  export scratch="$PWD/scratch" REHEARSAL_CALLS="$PWD/calls"
  export PATH="$PWD/bin:$PATH"
  : >"$scratch/private-ed-key.txt"
  cat >bin/make <<'STUB'
#!/bin/bash
set -eu
[[ $1 == package-macos-app && $2 == VERSION=v* ]]
[[ $AGENTDECK_SPARKLE_ALLOW_TEST_OVERRIDE == 1 ]]
printf '%s\n' package >>"$REHEARSAL_CALLS"
STUB
  chmod 0755 bin/make
  cat >scripts/render-appcast.sh <<'STUB'
#!/bin/bash
set -eu
phase=render
if [[ $1 == --verify ]]; then
  phase=verify
  shift
fi
[[ $1 == "$EXPECTED_TAG" && $2 == "dist/sparkle-test/AgentDeck_${EXPECTED_TAG}_universal.zip" ]]
printf '%s\n' "$phase" >>"$REHEARSAL_CALLS"
case "${FAIL_AT:-}:$phase" in
  render:render) exit 41 ;;
  verify:verify) exit 42 ;;
esac
STUB
  for tag in v0.11.2 v0.11.2-rc.1; do
    for phase in success render verify; do
      : >"$REHEARSAL_CALLS"
      expected_calls=$'package\nrender\nverify'
      expected_status=0
      case $phase in
        render) expected_status=41; expected_calls=$'package\nrender' ;;
        verify) expected_status=42 ;;
      esac
      if EXPECTED_TAG="$tag" FAIL_AT="$phase" /bin/bash -c \
          'tag=$1; source "$2"' _ "$tag" "$temporary/rehearse-appcast.sh"; then
        actual_status=0
      else
        actual_status=$?
      fi
      if [[ $actual_status != "$expected_status" || $(cat "$REHEARSAL_CALLS") != "$expected_calls" ]]; then
        echo "FAIL: $tag preflight rehearsal $phase exited $actual_status with unexpected calls" >&2
        cat "$REHEARSAL_CALLS" >&2
        exit 1
      fi
      echo "ok - $tag preflight rehearsal $phase returned $actual_status with the expected call order"
    done
  done
)

if ruby "$root/scripts/release-preflight-manifest.rb" create \
  "$temporary/invalid-build.json" \
  kitdine/agent-deck "$target_sha" "$run_id" "$evidence_id" 0 \
  "$artifact_dir/agentdeck_${version}_checksums.txt" >/dev/null 2>&1; then
  echo "preflight manifest accepted a non-positive macOS build number" >&2
  exit 1
fi

cp "$artifact_dir/release-preflight.json" "$temporary/valid-manifest.json"
ruby -rjson -e '
  path = ARGV.fetch(0)
  manifest = JSON.parse(File.read(path))
  manifest["macos_build_number"] = 0
  File.write(path, JSON.pretty_generate(manifest) + "\n")
' "$artifact_dir/release-preflight.json"
if ruby "$root/scripts/release-preflight-manifest.rb" verify \
  "$artifact_dir" kitdine/agent-deck "$target_sha" "$run_id" >/dev/null 2>&1; then
  echo "preflight verifier accepted a non-positive macOS build number" >&2
  exit 1
fi
cp "$temporary/valid-manifest.json" "$artifact_dir/release-preflight.json"

printf 'tampered\n' >>"$artifact_dir/agentdeck_${version}_darwin_arm64.tar.gz"
if ruby "$root/scripts/release-preflight-manifest.rb" verify \
  "$artifact_dir" kitdine/agent-deck "$target_sha" "$run_id" >/dev/null 2>&1; then
  echo "preflight manifest accepted a tampered artifact" >&2
  exit 1
fi
