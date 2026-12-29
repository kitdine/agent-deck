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

without_candidate_build="$temporary/preflight-without-candidate-build.yml"
sed 's/APP_BUILD_NUMBER="$GITHUB_RUN_NUMBER"/APP_BUILD_NUMBER="1"/' \
  "$preflight" >"$without_candidate_build"
if ruby "$checker" "$without_candidate_build" "$release" >/dev/null 2>&1; then
  echo "preflight checker accepted a desktop build not bound to the candidate count" >&2
  exit 1
fi

without_build_reuse="$temporary/release-without-build-reuse.yml"
sed 's/APP_BUILD_NUMBER="${{ needs.release.outputs.macos_build_number }}"/APP_BUILD_NUMBER="1"/' \
  "$release" >"$without_build_reuse"
if ruby "$checker" "$preflight" "$without_build_reuse" >/dev/null 2>&1; then
  echo "preflight checker accepted a release that discarded the candidate build" >&2
  exit 1
fi

target_sha=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
run_id=12345
build_number=37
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

ruby "$root/scripts/release-preflight-manifest.rb" create \
  "$artifact_dir/release-preflight.json" \
  kitdine/agent-deck "$target_sha" "$run_id" "$evidence_id" \
  "$build_number" \
  "$artifact_dir/agentdeck_${version}_checksums.txt"
test "$(ruby "$root/scripts/release-preflight-manifest.rb" verify \
  "$artifact_dir" kitdine/agent-deck "$target_sha" "$run_id" \
  --build-number-only)" = "$build_number"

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
