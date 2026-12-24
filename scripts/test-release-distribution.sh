#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
temporary=$(mktemp -d /private/tmp/agentdeck-release-distribution.XXXXXX)
trap 'rm -rf "$temporary"' EXIT

origin="$temporary/origin.git"
repository="$temporary/repository"
notes="$temporary/notes.md"
extracted="$temporary/extracted.md"
git init --bare --quiet "$origin"
git init --quiet "$repository"
git -C "$repository" config user.name "AgentDeck Test"
git -C "$repository" config user.email "agentdeck-test@example.invalid"
printf 'fixture\n' >"$repository/fixture"
git -C "$repository" add fixture
git -C "$repository" commit --quiet -m "fixture commit"
git -C "$repository" remote add origin "$origin"
printf '## Features\n\n- Preserve markdown headings.\n\n## Compatibility\n\n- Test only.\n' >"$notes"

(
  cd "$repository"
  "$root/scripts/create-release-tag.sh" v1.2.3 "$notes" >/dev/null
)
test "$(git -C "$repository" cat-file -t refs/tags/v1.2.3)" = tag
git -C "$repository" push --quiet origin refs/tags/v1.2.3
commit=$(git -C "$repository" rev-parse refs/tags/v1.2.3^{})

# Reproduce actions/checkout's tag-event behavior: the public tag ref points
# directly at the peeled commit even though the remote ref remains annotated.
git -C "$repository" update-ref refs/tags/v1.2.3 "$commit"
test "$(git -C "$repository" cat-file -t refs/tags/v1.2.3)" = commit
(
  cd "$repository"
  "$root/scripts/release-notes-from-tag.sh" origin v1.2.3 "$commit" "$extracted"
)
cmp "$notes" "$extracted"
test ! -e "$repository/.git/refs/agentdeck-release-tags/v1.2.3"

git -C "$repository" tag v1.2.4
git -C "$repository" push --quiet origin refs/tags/v1.2.4
if (
  cd "$repository"
  "$root/scripts/release-notes-from-tag.sh" origin v1.2.4 "$commit" "$temporary/lightweight.md" >/dev/null 2>&1
); then
  echo "release-note extraction accepted a lightweight tag" >&2
  exit 1
fi

arm64_sha=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
amd64_sha=bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
checksums="$temporary/checksums.txt"
formula="$temporary/agentdeck.rb"
printf '%s  %s\n%s  %s\n' \
  "$arm64_sha" agentdeck_v1.2.3_darwin_arm64.tar.gz \
  "$amd64_sha" agentdeck_v1.2.3_darwin_amd64.tar.gz >"$checksums"
"$root/scripts/render-homebrew-formula.sh" \
  "$root/packaging/homebrew/agentdeck.rb.tmpl" v1.2.3 "$checksums" "$formula"
ruby -c "$formula" >/dev/null
grep -F 'class Agentdeck < Formula' "$formula" >/dev/null
grep -F 'version "1.2.3"' "$formula" >/dev/null
if grep -F 'conflicts_with "agentdeck"' "$formula" >/dev/null; then
  echo "stable formula unexpectedly conflicts with itself" >&2
  exit 1
fi
grep -F "arm:   \"$arm64_sha\"" "$formula" >/dev/null
grep -F "intel: \"$amd64_sha\"" "$formula" >/dev/null
grep -F 'on_arch_conditional arm: "arm64", intel: "amd64"' "$formula" >/dev/null
grep -F 'shell_parameter_format: :cobra' "$formula" >/dev/null
grep -F 'def caveats' "$formula" >/dev/null
grep -F 'Project-attribution wrappers are optional and only act when a provider' "$formula" >/dev/null
grep -F '#{opt_bin}/agentdeck install claim' "$formula" >/dev/null
grep -F 'routes through a declared Headroom wrapper. With no eligibility marker,' "$formula" >/dev/null
grep -F 'wrappers invoke the real client without starting AgentDeck. When the' "$formula" >/dev/null
grep -F 'marker exists, each invocation starts one AgentDeck process and performs' "$formula" >/dev/null
grep -F 'one read-only database access. On the measured Intel macOS 26.6 host,' "$formula" >/dev/null
grep -F 'marker-present paths added roughly 0.1-0.2 seconds per invocation; this is' "$formula" >/dev/null
grep -F 'an environment-specific order of magnitude, not a performance guarantee.' "$formula" >/dev/null
grep -F 'To use this, configure every shell you use with:' "$formula" >/dev/null
grep -F 'agentdeck shell setup' "$formula" >/dev/null
grep -F 'agentdeck shell remove' "$formula" >/dev/null
grep -F 'Command completion is already installed and needs no further action.' "$formula" >/dev/null
grep -F 'Skipping shell setup leaves shell-based project attribution disabled' "$formula" >/dev/null
grep -F 'shells:                 [:bash, :zsh, :fish]' "$formula" >/dev/null
grep -F 'assert_path_exists bash_completion/"agentdeck"' "$formula" >/dev/null
grep -F 'assert_path_exists zsh_completion/"_agentdeck"' "$formula" >/dev/null
grep -F 'assert_path_exists fish_completion/"agentdeck.fish"' "$formula" >/dev/null
test "$(stat -f '%Lp' "$formula")" = 644

rc_tag=v1.2.3-rc.1
rc_checksums="$temporary/rc-checksums.txt"
rc_formula="$temporary/agentdeck-rc.rb"
printf '%s  %s\n%s  %s\n' \
  "$arm64_sha" "agentdeck_${rc_tag}_darwin_arm64.tar.gz" \
  "$amd64_sha" "agentdeck_${rc_tag}_darwin_amd64.tar.gz" >"$rc_checksums"
"$root/scripts/render-homebrew-formula.sh" \
  "$root/packaging/homebrew/agentdeck.rb.tmpl" "$rc_tag" "$rc_checksums" "$rc_formula"
ruby -c "$rc_formula" >/dev/null
grep -F 'class AgentdeckRc < Formula' "$rc_formula" >/dev/null
grep -F 'version "1.2.3-rc.1"' "$rc_formula" >/dev/null
if grep -F 'conflicts_with "agentdeck"' "$rc_formula" >/dev/null; then
  echo "RC formula unexpectedly loads the stable formula through conflicts_with" >&2
  exit 1
fi
grep -F "releases/download/$rc_tag/" "$rc_formula" >/dev/null
grep -F 'assert_match "Release Version: v1.2.3-rc.1", output' "$rc_formula" >/dev/null
test "$(stat -f '%Lp' "$rc_formula")" = 644

if "$root/scripts/render-homebrew-formula.sh" \
     "$root/packaging/homebrew/agentdeck.rb.tmpl" \
     v1.2.3-beta.1 "$rc_checksums" "$temporary/agentdeck-beta.rb" >/dev/null 2>&1; then
  echo "formula renderer accepted a non-RC prerelease tag" >&2
  exit 1
fi

ruby "$root/scripts/check-release-workflow.rb" "$root/.github/workflows/release.yml"

workflow_without_notes_helper="$temporary/release-without-notes-helper.yml"
sed 's#scripts/release-notes-from-tag\.sh#scripts/missing-release-notes-helper.sh#' \
  "$root/.github/workflows/release.yml" >"$workflow_without_notes_helper"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_without_notes_helper" >/dev/null 2>&1; then
  echo "workflow check accepted a missing release-note helper" >&2
  exit 1
fi

workflow_with_notes_from_tag="$temporary/release-with-notes-from-tag.yml"
sed 's/--notes-file/--notes-from-tag/' \
  "$root/.github/workflows/release.yml" >"$workflow_with_notes_from_tag"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_with_notes_from_tag" >/dev/null 2>&1; then
  echo "workflow check accepted --notes-from-tag" >&2
  exit 1
fi

workflow_without_tap_helper="$temporary/release-without-tap-helper.yml"
sed 's#scripts/update-homebrew-tap-pr\.sh#scripts/missing-tap-helper.sh#' \
  "$root/.github/workflows/release.yml" >"$workflow_without_tap_helper"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_without_tap_helper" >/dev/null 2>&1; then
  echo "workflow check accepted a missing tap PR helper" >&2
  exit 1
fi

workflow_without_rc_filter="$temporary/release-without-rc-filter.yml"
sed "s/contains(github.ref_name, '-rc.')/false/" \
  "$root/.github/workflows/release.yml" >"$workflow_without_rc_filter"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_without_rc_filter" >/dev/null 2>&1; then
  echo "workflow check accepted a missing RC-release filter" >&2
  exit 1
fi

workflow_without_rc_formula="$temporary/release-without-rc-formula.yml"
sed 's/formula_name=agentdeck-rc/formula_name=agentdeck-preview/' \
  "$root/.github/workflows/release.yml" >"$workflow_without_rc_formula"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_without_rc_formula" >/dev/null 2>&1; then
  echo "workflow check accepted a missing RC formula selection" >&2
  exit 1
fi

workflow_without_desktop_gatekeeper="$temporary/release-without-desktop-gatekeeper.yml"
sed 's/AGENTDECK_REQUIRE_GATEKEEPER: "1"/AGENTDECK_REQUIRE_GATEKEEPER: "0"/' \
  "$root/.github/workflows/release.yml" >"$workflow_without_desktop_gatekeeper"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_without_desktop_gatekeeper" >/dev/null 2>&1; then
  echo "workflow check accepted a release that does not require Gatekeeper" >&2
  exit 1
fi

workflow_skipping_notarization="$temporary/release-skipping-notarization.yml"
sed 's/          AGENTDECK_NOTARY_PROFILE: agentdeck-release/          AGENTDECK_NOTARY_PROFILE: agentdeck-release\n          AGENTDECK_SKIP_NOTARIZATION: "1"/' \
  "$root/.github/workflows/release.yml" >"$workflow_skipping_notarization"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_skipping_notarization" >/dev/null 2>&1; then
  echo "workflow check accepted a release that skips notarization" >&2
  exit 1
fi

workflow_without_keychain_cleanup="$temporary/release-without-keychain-cleanup.yml"
sed 's/^      - name: Remove the signing keychain$/      - name: Remove the signing keychain later/' \
  "$root/.github/workflows/release.yml" >"$workflow_without_keychain_cleanup"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_without_keychain_cleanup" >/dev/null 2>&1; then
  echo "workflow check accepted a release that leaves the signing keychain behind" >&2
  exit 1
fi

workflow_cask_into_formula="$temporary/release-cask-into-formula.yml"
sed 's#"$RELEASE_TAG" cask#"$RELEASE_TAG" formula#' \
  "$root/.github/workflows/release.yml" >"$workflow_cask_into_formula"
if ruby "$root/scripts/check-release-workflow.rb" "$workflow_cask_into_formula" >/dev/null 2>&1; then
  echo "workflow check accepted a cask pull request opened against the formula channel" >&2
  exit 1
fi

fake_bin="$temporary/bin"
mkdir -p "$fake_bin"
printf '%s\n' \
  '#!/usr/bin/env bash' \
  'set -euo pipefail' \
  '' \
  'if [[ $1 == pr && $2 == list ]]; then' \
  '  printf '\''%s'\'' "${TEST_PR_NUMBER:-}"' \
  '  exit 0' \
  'fi' \
  'if [[ $1 == pr && $2 == create ]]; then' \
  '  printf '\''%s\n'\'' "$*" >>"$TEST_GH_LOG"' \
  '  exit 0' \
  'fi' \
  'echo "unexpected gh invocation: $*" >&2' \
  'exit 1' >"$fake_bin/gh"
chmod 0755 "$fake_bin/gh"

run_tap_case() (
  case_name=$1
  tag=$2
  formula_name=$3
  branch_formula=$4
  pr_number=$5
  expected_new_commits=$6
  expected_pr_creates=$7
  expected_result=${8:-success}
  case_root="$temporary/tap-$case_name"
  bare="$case_root/origin.git"
  seed="$case_root/seed"
  checkout="$case_root/checkout"
  desired="$case_root/desired.rb"
  gh_log="$case_root/gh.log"
  release_branch="$formula_name-$tag"
  branch="$release_branch"
  formula_path="Formula/$formula_name.rb"
  version=${tag#v}
  class_name=Agentdeck
  if [[ $formula_name == agentdeck-rc ]]; then
    class_name=AgentdeckRc
  fi

  mkdir -p "$case_root"
  git init --bare --quiet "$bare"
  git init --quiet "$seed"
  git -C "$seed" switch --create main >/dev/null
  git -C "$seed" config user.name "Tap Maintainer"
  git -C "$seed" config user.email "tap-maintainer@example.invalid"
  mkdir -p "$seed/Formula"
  printf 'class Agentdeck < Formula\n  version "1.0.0"\nend\n' >"$seed/Formula/agentdeck.rb"
  git -C "$seed" add Formula/agentdeck.rb
  git -C "$seed" commit --quiet -m "initial formula"
  git -C "$seed" remote add origin "$bare"
  git -C "$seed" push --quiet --set-upstream origin main
  git --git-dir="$bare" symbolic-ref HEAD refs/heads/main
  printf 'class %s < Formula\n  version "%s"\nend\n' \
    "$class_name" "$version" >"$desired"

  before_commits=0
  if [[ $branch_formula != none ]]; then
    git -C "$seed" switch --create "$branch" main >/dev/null
    git -C "$seed" config user.name "github-actions[bot]"
    git -C "$seed" config user.email "41898282+github-actions[bot]@users.noreply.github.com"
    if [[ $branch_formula == matching || $branch_formula == unsafe-matching ]]; then
      cp "$desired" "$seed/$formula_path"
    else
      printf 'class %s < Formula\n  version "0.0.0"\nend\n' \
        "$class_name" >"$seed/$formula_path"
    fi
    if [[ $branch_formula == unsafe || $branch_formula == unsafe-matching ]]; then
      printf 'unrelated branch content\n' >"$seed/README.md"
    fi
    git -C "$seed" add --all
    git -C "$seed" commit --quiet -m "$formula_name $tag"
    git -C "$seed" push --quiet --set-upstream origin "$branch"
    if [[ $branch_formula == merged ]]; then
      git -C "$seed" switch main >/dev/null
      git -C "$seed" merge --quiet --no-ff "$release_branch" -m "merge $release_branch"
      git -C "$seed" push --quiet origin main
      formula_hash=$(git -C "$seed" hash-object "$desired")
      branch="$release_branch-${formula_hash:0:12}"
    else
      before_commits=$(git --git-dir="$bare" rev-list --count "refs/heads/main..refs/heads/$branch")
    fi
  fi

  git clone --quiet "$bare" "$checkout"
  : >"$gh_log"
  if PATH="$fake_bin:$PATH" \
       TEST_PR_NUMBER="$pr_number" \
       TEST_GH_LOG="$gh_log" \
       HOMEBREW_TAP_REPOSITORY=kitdine/homebrew-tap \
       bash "$root/scripts/update-homebrew-tap-pr.sh" "$checkout" "$desired" "$tag" >/dev/null 2>&1; then
    actual_result=success
  else
    actual_result=failure
  fi
  test "$actual_result" = "$expected_result"

  if [[ $expected_result == failure ]]; then
    after_commits=0
    if git --git-dir="$bare" show-ref --verify --quiet "refs/heads/$branch"; then
      after_commits=$(git --git-dir="$bare" rev-list --count "refs/heads/main..refs/heads/$branch")
    fi
    test "$after_commits" -eq "$before_commits"
    test ! -s "$gh_log"
    exit 0
  fi

  git --git-dir="$bare" show "refs/heads/$branch:$formula_path" >"$case_root/remote.rb"
  cmp "$desired" "$case_root/remote.rb"
  after_commits=$(git --git-dir="$bare" rev-list --count "refs/heads/main..refs/heads/$branch")
  test "$((after_commits - before_commits))" -eq "$expected_new_commits"
  test "$(wc -l <"$gh_log" | tr -d ' ')" -eq "$expected_pr_creates"
  if [[ $expected_pr_creates -eq 1 ]]; then
    grep -F -- "--title $formula_name $tag" "$gh_log" >/dev/null
    grep -F -- "--head $branch" "$gh_log" >/dev/null
  fi
)

run_tap_case no-branch v1.2.3 agentdeck none "" 1 1
run_tap_case matching-branch v1.2.3 agentdeck matching "" 0 1
run_tap_case stale-branch v1.2.3 agentdeck stale "" 1 1
run_tap_case matching-open-pr v1.2.3 agentdeck matching 42 0 0
run_tap_case stale-open-pr v1.2.3 agentdeck stale 42 1 0
run_tap_case unsafe-stale-branch v1.2.3 agentdeck unsafe "" 0 0 failure
run_tap_case unsafe-matching-open-pr v1.2.3 agentdeck unsafe-matching 42 0 0 failure
run_tap_case rc-no-branch v1.2.3-rc.1 agentdeck-rc none "" 1 1
run_tap_case rc-stale-open-pr v1.2.3-rc.1 agentdeck-rc stale 84 1 0
run_tap_case rc-merged-branch v1.2.3-rc.1 agentdeck-rc merged "" 1 1
run_tap_case rc-unsafe-branch v1.2.3-rc.1 agentdeck-rc unsafe "" 0 0 failure
run_tap_case invalid-prerelease v1.2.3-beta.1 agentdeck-beta none "" 0 0 failure

# Exercise the release shell itself with a local GitHub CLI stand-in.
workflow="$root/.github/workflows/release.yml"
ruby -ryaml - "$workflow" "$temporary" <<'RUBY'
workflow, temporary = ARGV
jobs = YAML.safe_load(File.read(workflow), aliases: true).fetch("jobs")
{
  "publish-release" => ["release", "Publish GitHub Release"],
  "manual-stable" => ["homebrew", "Reject manual stable formula downgrades"],
  "asset-inventory" => ["desktop", "Classify desktop release assets"],
  "verify-checksums" => ["desktop", "Verify existing desktop checksums"],
  "upload-assets" => ["desktop", "Upload desktop assets"],
  "sign-appcast" => ["desktop", "Generate or verify the stable appcast"],
  "sign-desktop" => ["desktop", "Sign, notarize, staple, and assess the desktop artifacts"],
  "production-values" => ["desktop", "Verify production Sparkle values"],
  "require-m1a" => ["release", "Resolve the desktop build number and require the production public key"]
}.each do |file, (job, name)|
  step = jobs.fetch(job).fetch("steps").find { |entry| entry["name"] == name }
  File.write(File.join(temporary, "#{file}.sh"), step.fetch("run"))
end
RUBY

(
  cd "$temporary"
  mkdir -p homebrew-tap/Formula
  cp "$formula" homebrew-tap/Formula/agentdeck.rb
  RELEASE_TAG=v1.2.3 bash manual-stable.sh
  RELEASE_TAG=v1.10.0 bash manual-stable.sh
  if RELEASE_TAG=v1.2.2 bash manual-stable.sh >older.log 2>&1; then
    echo "FAIL: dispatch accepted a stable formula downgrade" >&2
    exit 1
  fi
  grep -Fq "Refusing stable formula downgrade" older.log
  echo 'version "unreadable"' >homebrew-tap/Formula/agentdeck.rb
  if RELEASE_TAG=v1.2.3 bash manual-stable.sh >unknown.log 2>&1; then
    echo "FAIL: dispatch accepted an unknown stable formula version" >&2
    exit 1
  fi
  grep -Fq "Cannot determine stable tap version" unknown.log
)
echo "ok - manual stable dispatch accepts equal or newer versions and rejects older or unknown versions"

release_bin="$temporary/release-bin"
mkdir "$release_bin"
cat >"$release_bin/gh" <<'STUB'
#!/bin/bash
set -euo pipefail
case "$1:$2" in
  api:--paginate)
    if [[ $3 == --slurp && $4 == */releases?per_page=100 ]]; then
      cat "$TEST_RELEASES"
    elif [[ $3 == */releases/42/assets?per_page=100 && $4 == --jq ]]; then
      cat "$TEST_ASSETS"
    else
      exit 64
    fi
    ;;
  api:*/releases/tags/*) printf '42\n' ;;
  release:create)
    printf '%s\n' "$*" >>"$TEST_CALLS"
    ;;
  release:upload)
    printf '%s\n' "$*" >>"$TEST_CALLS"
    if [[ ${FAIL_ARCHIVE_UPLOAD:-0} == 1 && $4 == *_universal.dmg ]]; then
      exit 41
    fi
    ;;
  release:download)
    shift 3
    while [[ $# -gt 0 ]]; do
      [[ $1 == --pattern ]]
      cp "$TEST_DOWNLOAD/$2" "$2"
      shift 2
    done
    ;;
  *) exit 64 ;;
esac
STUB
chmod 0755 "$release_bin/gh"
export PATH="$release_bin:$PATH"
export GITHUB_REPOSITORY=example/fixture RUNNER_TEMP="$temporary/workflow-runner"
export TEST_RELEASES="$temporary/releases.json" TEST_ASSETS="$temporary/assets"
export TEST_CALLS="$temporary/release-calls" GITHUB_OUTPUT="$temporary/outputs"
mkdir "$RUNNER_TEMP"
cat >"$TEST_RELEASES" <<'JSON'
[
  [
    {"tag_name":"v50.1.0","draft":true,"prerelease":false,"published_at":null},
    {"tag_name":"v60.1.0-rc.1","draft":false,"prerelease":true,"published_at":"now"},
    {"tag_name":"v70.1.0","draft":false,"prerelease":false,"published_at":null},
    {"tag_name":"v1.9.0","draft":false,"prerelease":false,"published_at":"now"}
  ],
  [
    {"tag_name":"v1.10.0","draft":false,"prerelease":false,"published_at":"now"}
  ]
]
JSON
# The locally pushed v1.2.4 has no fixture release and cannot influence latest.
run_latest_case() {
  local tag=$1 latest=$2
  : >"$GITHUB_OUTPUT"
  : >"$TEST_CALLS"
  GITHUB_REF_NAME="$tag" bash -e "$temporary/publish-release.sh"
  grep -Fxq "latest=$latest" "$GITHUB_OUTPUT"
  grep -Fq -- "--latest=$latest" "$TEST_CALLS"
  if [[ $tag == *-rc.* ]]; then
    grep -Fq -- --prerelease "$TEST_CALLS"
  fi
}
run_latest_case v1.11.0 true
run_latest_case v1.9.9 false
run_latest_case v1.10.0 false
run_latest_case v70.1.0-rc.2 false
# The tag fixture itself is higher than v1.2.3, but Git refs are not release records.
printf '[[]]\n' >"$TEST_RELEASES"
(cd "$repository" && run_latest_case v1.2.3 true)
echo "ok - latest uses all published stable release pages, not pushed tags"

asset_tag=v1.2.3
asset_stem="AgentDeck_${asset_tag}"
base_assets=("${asset_stem}_universal.dmg" "${asset_stem}_universal.zip" "${asset_stem}_desktop_checksums.txt")
: >"$TEST_ASSETS"
: >"$GITHUB_OUTPUT"
RELEASE_TAG="$asset_tag" /bin/bash -e "$temporary/asset-inventory.sh"
grep -Fxq mode=upload "$GITHUB_OUTPUT"
printf '%s\n' "${base_assets[@]}" appcast.xml >"$TEST_ASSETS"
: >"$GITHUB_OUTPUT"
RELEASE_TAG="$asset_tag" /bin/bash -e "$temporary/asset-inventory.sh"
grep -Fxq mode=reuse "$GITHUB_OUTPUT"
printf '%s\n' "${base_assets[0]}" >"$TEST_ASSETS"
if RELEASE_TAG="$asset_tag" /bin/bash -e "$temporary/asset-inventory.sh" >"$temporary/partial-assets.log" 2>&1; then
  echo "FAIL: partial desktop assets were accepted" >&2
  exit 1
fi
grep -F "Existing: ${base_assets[0]}; missing: ${base_assets[1]} ${base_assets[2]} appcast.xml." "$temporary/partial-assets.log" >/dev/null
printf '%s\n' "${base_assets[@]/$asset_tag/$asset_tag-rc.1}" >"$TEST_ASSETS"
RELEASE_TAG="$asset_tag-rc.1" /bin/bash -e "$temporary/asset-inventory.sh"
grep -Fxq appcast=false "$GITHUB_OUTPUT"
printf 'appcast.xml\n' >>"$TEST_ASSETS"
if RELEASE_TAG="$asset_tag-rc.1" /bin/bash -e "$temporary/asset-inventory.sh" >"$temporary/rc-assets.log" 2>&1; then
  echo "FAIL: RC with an unexpected appcast can be reused" >&2
  exit 1
fi
grep -Fq 'RC contains an unexpected appcast' "$temporary/rc-assets.log"

export TEST_DOWNLOAD="$temporary/published-assets"
mkdir "$TEST_DOWNLOAD"
(
  cd "$TEST_DOWNLOAD"
  printf 'DMG fixture\n' >"${base_assets[0]}"
  printf 'ZIP fixture\n' >"${base_assets[1]}"
  shasum -a 256 "${base_assets[0]}" "${base_assets[1]}" >"${base_assets[2]}"
  printf 'appcast fixture\n' >appcast.xml
)
RELEASE_TAG="$asset_tag" PUBLISH_APPCAST=true EXISTING="${base_assets[*]} appcast.xml" \
  bash -e "$temporary/verify-checksums.sh"
printf 'tampered\n' >>"$TEST_DOWNLOAD/${base_assets[1]}"
if RELEASE_TAG="$asset_tag" PUBLISH_APPCAST=true EXISTING="${base_assets[*]} appcast.xml" \
    bash -e "$temporary/verify-checksums.sh" >"$temporary/inconsistent-assets.log" 2>&1; then
  echo "FAIL: inconsistent desktop assets were reused" >&2
  exit 1
fi
grep -Fq "Existing: ${base_assets[*]} appcast.xml; missing: none." "$temporary/inconsistent-assets.log"
echo "ok - complete assets may be reused and partial or inconsistent assets fail closed"

for track in stable rc; do
  publish_appcast=true
  tag=$asset_tag
  if [[ $track == rc ]]; then
    publish_appcast=false
    tag="$tag-rc.1"
  fi
  (
    mkdir -p "$temporary/upload-$track/dist"
    cd "$temporary/upload-$track"
    : >"dist/AgentDeck_${tag}_checksums.txt"
    : >"$TEST_CALLS"
    RELEASE_TAG="$tag" PUBLISH_APPCAST="$publish_appcast" bash -e "$temporary/upload-assets.sh"
    printf '%s\n' "release upload $tag dist/AgentDeck_${tag}_universal.dmg dist/AgentDeck_${tag}_universal.zip dist/AgentDeck_${tag}_desktop_checksums.txt" >"$temporary/expected-uploads"
    if [[ $track == stable ]]; then
      printf '%s\n' "release upload $tag dist/appcast.xml" >>"$temporary/expected-uploads"
    fi
    cmp "$temporary/expected-uploads" "$TEST_CALLS"
  )
done
echo "ok - upload order and RC exclusion"

(
  mkdir -p "$temporary/failed-upload/dist"
  cd "$temporary/failed-upload"
  : >"dist/AgentDeck_${asset_tag}_checksums.txt"
  : >"$TEST_CALLS"
  if FAIL_ARCHIVE_UPLOAD=1 RELEASE_TAG="$asset_tag" PUBLISH_APPCAST=true \
      /bin/bash "$temporary/upload-assets.sh"; then
    echo "FAIL: archive upload failed but the upload step succeeded without inherited errexit" >&2
    exit 1
  else
    upload_status=$?
  fi
  if [[ $upload_status != 41 ]] ||
     ! grep -Fxq "release upload $asset_tag dist/${base_assets[0]} dist/${base_assets[1]} dist/${base_assets[2]}" "$TEST_CALLS" ||
     [[ $(wc -l <"$TEST_CALLS") -ne 1 ]]; then
    echo "FAIL: failed archive upload did not stop before the appcast request (exit=$upload_status)" >&2
    exit 1
  fi
  echo "ok - archive upload exit 41 stops before appcast under plain Bash"
)

if SPARKLE_ED_PRIVATE_KEY= DESKTOP_MODE=upload bash -e "$temporary/sign-appcast.sh" >"$temporary/missing-secret.log" 2>&1; then
  echo "FAIL: stable appcast was allowed without the production secret" >&2
  exit 1
fi
grep -Fq 'M1b requires SPARKLE_ED_PRIVATE_KEY' "$temporary/missing-secret.log"

# Exercise M1a and both production plist inputs without a signing identity.
(
  mkdir -p "$temporary/production-fixture/scripts"
  cd "$temporary/production-fixture"
  cp "$root/scripts/macos-build-number.sh" scripts/
  if GITHUB_REF_NAME="$asset_tag" bash -e "$temporary/require-m1a.sh" >"$temporary/fork.log" 2>&1; then
    echo "FAIL: a fork was allowed to publish the production Sparkle feed" >&2
    exit 1
  fi
  grep -Fq 'Publishing requires kitdine/agent-deck' "$temporary/fork.log"
  if GITHUB_REF_NAME="$asset_tag" GITHUB_REPOSITORY=kitdine/agent-deck \
      bash -e "$temporary/require-m1a.sh" >"$temporary/missing-m1a.log" 2>&1; then
    echo "FAIL: release build accepted without the production key file" >&2
    exit 1
  fi
  grep -Fq 'M1a requires the production Sparkle public key' "$temporary/missing-m1a.log"
  mkdir -p packaging/sparkle dist
  printf 'fixture-public-value\n' >packaging/sparkle/public-ed-key.txt
  for pair in v1.2.3=1020399 v0.11.2=110299 v0.11.0-rc.1=110001; do
    tag=${pair%=*}
    expected=${pair#*=}
    : >"$GITHUB_OUTPUT"
    GITHUB_REF_NAME="$tag" GITHUB_REPOSITORY=kitdine/agent-deck GITHUB_RUN_NUMBER=7 \
      /bin/bash -e "$temporary/require-m1a.sh"
    actual=$(cat "$GITHUB_OUTPUT")
    if [[ $actual != "macos_build_number=$expected" ]]; then
      echo "FAIL: release build number for $tag is $actual, expected macos_build_number=$expected" >&2
      exit 1
    fi
    echo "ok - release publishes $tag build number $expected"
  done
  app=apps/macos/build/DerivedData/Build/Products/Release/AgentDeck.app
  widget="$app/Contents/PlugIns/AgentDeckWidget.appex"
  mkdir -p "$widget/Contents"
  plist="$app/Contents/Info.plist"
  widget_plist="$widget/Contents/Info.plist"
  plutil -create xml1 "$plist"
  plutil -create xml1 "$widget_plist"
  plutil -insert SUFeedURL -string https://github.com/kitdine/agent-deck/releases/latest/download/appcast.xml "$plist"
  plutil -insert SUPublicEDKey -string fixture-public-value "$plist"
  mkdir -p "$temporary/sign-bin"
  cat >"$temporary/sign-bin/make" <<'STUB'
#!/bin/bash
set -euo pipefail
[[ $1 == package-macos-app && $2 == VERSION=v* && $3 == MACOS_APP=*/AgentDeck.app ]]
printf '%s\n' "$*" >>"$TEST_PACKAGE_CALLS"
STUB
  chmod 0755 "$temporary/sign-bin/make"
  export TEST_PACKAGE_CALLS="$temporary/sign-packaging-calls"
  export PATH="$temporary/sign-bin:$PATH"

  write_zip() {
    rm -f "$1"
    (cd "$(dirname "$app")" && zip -qr "$1" AgentDeck.app)
  }
  set_build() {
    plutil -replace CFBundleVersion -string "$1" "$plist"
    plutil -replace CFBundleVersion -string "$2" "$widget_plist"
  }
  for tag in "$asset_tag" "$asset_tag-rc.1"; do
    expected=$(bash scripts/macos-build-number.sh "$tag")
    set_build "$expected" "$expected"
    archive="$PWD/dist/AgentDeck_${tag}_universal.zip"
    write_zip "$archive"
    : >"$TEST_PACKAGE_CALLS"
    RELEASE_TAG="$tag" /bin/bash "$temporary/sign-desktop.sh"
    test -s "$TEST_PACKAGE_CALLS"
    RELEASE_TAG="$tag" DESKTOP_MODE=upload /bin/bash "$temporary/production-values.sh"

    # A second build can keep the correct short version while replacing
    # both build numbers with a run number. Stop before invoking packaging.
    : >"$TEST_PACKAGE_CALLS"
    set_build 7 7
    if RELEASE_TAG="$tag" /bin/bash "$temporary/sign-desktop.sh" >"$temporary/bad-build.log" 2>&1; then
      echo "FAIL: $tag reached packaging with build number 7" >&2
      exit 1
    fi
    grep -Fq "without CFBundleVersion $expected from $tag" "$temporary/bad-build.log"
    test ! -s "$TEST_PACKAGE_CALLS"

    # Check each archived plist independently from the on-disk product.
    for wrong in app widget; do
      if [[ $wrong == app ]]; then
        set_build 7 "$expected"
      else
        set_build "$expected" 7
      fi
      write_zip "$archive"
      set_build "$expected" "$expected"
      if RELEASE_TAG="$tag" DESKTOP_MODE=upload \
          /bin/bash "$temporary/production-values.sh" >"$temporary/bad-zip-build.log" 2>&1; then
        echo "FAIL: $tag accepted the wrong $wrong build number in the desktop ZIP" >&2
        exit 1
      fi
      grep -Fq "Desktop ZIP App and Widget must carry CFBundleVersion $expected from $tag" "$temporary/bad-zip-build.log"
    done
    write_zip "$archive"
    echo "ok - $tag rejects a wrong build before packaging and either incorrect build in the ZIP"
  done
  expected=$(bash scripts/macos-build-number.sh "$asset_tag")
  set_build "$expected" "$expected"
  if RELEASE_TAG="$asset_tag" DESKTOP_MODE=upload AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX= \
      bash -e "$temporary/production-values.sh" >"$temporary/test-override.log" 2>&1; then
    echo "FAIL: the production release accepted an appcast URL override" >&2
    exit 1
  fi
  grep -Fq 'require production Sparkle mode' "$temporary/test-override.log"
  plutil -replace SUPublicEDKey -string unrelated-fixture-value "$plist"
  if RELEASE_TAG="$asset_tag" DESKTOP_MODE=upload bash -e "$temporary/production-values.sh" >"$temporary/bad-app.log" 2>&1; then
    echo "FAIL: production accepted an App with the wrong Sparkle key" >&2
    exit 1
  fi
  grep -Fq 'Packaged App does not carry' "$temporary/bad-app.log"
  archive="$PWD/dist/AgentDeck_${asset_tag}_universal.zip"
  (cd "$(dirname "$app")" && zip -qr "$archive" AgentDeck.app)
  plutil -replace SUPublicEDKey -string fixture-public-value "$plist"
  if RELEASE_TAG="$asset_tag" DESKTOP_MODE=upload bash -e "$temporary/production-values.sh" >"$temporary/bad-zip.log" 2>&1; then
    echo "FAIL: production accepted a ZIP with the wrong Sparkle key" >&2
    exit 1
  fi
  grep -Fq 'Desktop ZIP does not carry' "$temporary/bad-zip.log"
)
echo "ok - missing production key and secret fail; stable and RC enforce production plist values"

ruby -ryaml -ropen3 - "$root/scripts/check-release-workflow.rb" "$workflow" "$temporary" <<'RUBY'
checker, workflow, temporary = ARGV
source = File.read(workflow)
mutations = [
  ["manual stable downgrade allowed", "Gem::Version.new(target) <", "Gem::Version.new(target) >", "manual stable formula guard"],
  ["manual guard skips stable", "steps.formula.outputs.name == 'agentdeck'", "steps.formula.outputs.name == 'agentdeck-rc'", "manual stable formula guard"],
  ["latest without pagination", "gh api --paginate --slurp", "gh api --slurp", "release latest selection"],
  ["latest includes draft releases", '!release.fetch("draft") && ', "", "release latest selection"],
  ["latest includes prereleases", '!release.fetch("prerelease") && ', "", "release latest selection"],
  ["latest includes unpublished releases", ' && release.fetch("published_at")', "", "release latest selection"],
  ["latest compares version strings", "Integer(part, 10)", "part", "semantic version comparison"],
  ["latest is implicit", '--latest="$latest"', "", "release latest selection"],
  ["CLI release creation attaches the appcast early", '            "dist/agentdeck_${GITHUB_REF_NAME}_checksums.txt"' + " \\\n",
    '            "dist/agentdeck_${GITHUB_REF_NAME}_checksums.txt"' + " \\\n            \"dist/appcast.xml\" \\\n",
    "CLI release publication must attach only its three CLI assets"],
  ["RC generates an appcast", "            appcast=false", "            appcast=true", "desktop asset inventory"],
  ["release uploads with clobber", 'gh release upload "$RELEASE_TAG" dist/appcast.xml', 'gh release upload "$RELEASE_TAG" --clobber dist/appcast.xml', "--clobber"],
  ["asset inventory skips pages", 'gh api --paginate "/repos/$GITHUB_REPOSITORY/releases/$release_id/assets?per_page=100"', 'gh api "/repos/$GITHUB_REPOSITORY/releases/$release_id/assets?per_page=100"', "desktop asset inventory"],
  ["upload ignores the asset mode", "      - name: Upload desktop assets\n        if: steps.inventory.outputs.mode == 'upload'", "      - name: Upload desktop assets", "only in upload mode"],
  ["reuse skips checksum verification", 'cmp -s "$checksums" expected-checksums.txt', "true", "existing desktop asset verification"],
  ["reuse skips signature verification", 'bash scripts/render-appcast.sh --verify', 'bash scripts/render-appcast.sh --skip-verify', "stable appcast with stdin-only signing"],
  ["release key on the command line", %q(printf '%s\n' "$sparkle_key" | bash scripts/render-appcast.sh "$RELEASE_TAG"), 'bash scripts/render-appcast.sh "$sparkle_key" "$RELEASE_TAG"', "stable appcast with stdin-only signing"],
  ["missing release key guard", 'if [[ -z ${SPARKLE_ED_PRIVATE_KEY:-} ]]; then', 'if false; then', "stable appcast with stdin-only signing"],
  ["production allows test mode", '${AGENTDECK_SPARKLE_DOWNLOAD_URL_PREFIX+set}', "", "desktop production value verification"],
  ["production skips app inspection", 'verify_production_plist "$app_plist"', "true", "desktop production value verification"],
  ["production skips ZIP inspection", 'verify_production_plist "$zip_plist"', "true", "desktop production value verification"]
]
appcast_upload = <<~SH.lines.map { |line| "          #{line}" }.join
  if [[ $PUBLISH_APPCAST == true ]]; then
    gh release upload "$RELEASE_TAG" dist/appcast.xml
  fi
SH
variants = mutations.map do |name, before, after, diagnostic|
  abort "FAIL: #{name} has no mutation anchor" unless source.include?(before)
  [name, source.sub(before) { after }, diagnostic]
end
%w[homebrew cask].each do |channel|
  parsed = YAML.safe_load(source, aliases: true)
  job = parsed.fetch("jobs").fetch(channel)
  job["if"] = job.fetch("if").sub(" && needs.release.outputs.latest == 'true'", "")
  variants << ["#{channel} proposes an older stable release", YAML.dump(parsed), "job condition must"]
end
early_appcast = source.sub(appcast_upload, "").sub('          gh release upload "$RELEASE_TAG"') do |line|
  appcast_upload + line
end
variants << ["appcast uploaded before its ZIP", early_appcast, "desktop asset upload"]
secret_elsewhere = source.sub('      - name: Reuse verified desktop assets') do |line|
  line + "\n        env:\n          SPARKLE_ED_PRIVATE_KEY: ${{ secrets.SPARKLE_ED_PRIVATE_KEY }}"
end
variants << ["release secret exported to an unrelated step", secret_elsewhere, "Sparkle secret"]

[
  ["Upload desktop assets", "desktop asset upload"],
  ["Generate or verify the stable appcast", "stable appcast with stdin-only signing"],
  ["Sign, notarize, staple, and assess the desktop artifacts", "desktop packaging must check App and Widget"],
  ["Verify production Sparkle values", "must fail on errors with an explicit set -euo pipefail"]
].each do |name, diagnostic|
  parsed = YAML.safe_load(source, aliases: true)
  entry = parsed.fetch("jobs").fetch("desktop").fetch("steps").find { |candidate| candidate["name"] == name }
  entry["run"] = entry.fetch("run").sub("set -euo pipefail\n", "")
  variants << ["#{name} relies on inherited errexit", YAML.dump(parsed), diagnostic]
end

["workflow", "desktop"].each do |scope|
  parsed = YAML.safe_load(source, aliases: true)
  target = scope == "workflow" ? parsed : parsed.fetch("jobs").fetch("desktop")
  target["defaults"] = {"run" => {"shell" => "bash {0}"}}
  variants << ["#{scope} inherits a shell without errexit", YAML.dump(parsed), "must not inherit a custom shell template"]
end

[
  ["Sign, notarize, staple, and assess the desktop artifacts",
    '$(plutil -extract CFBundleVersion raw -o - "$plist")',
    "$expected_build", "desktop packaging must check App and Widget"],
  ["Verify production Sparkle values", '! verify_release_build "$app_plist" || ! verify_release_build "$widget_plist"',
    "false", "desktop production build number verification"],
  ["Verify production Sparkle values", 'AgentDeck.app/Contents/PlugIns/AgentDeckWidget.appex/Contents/Info.plist >"$zip_plist"',
    'AgentDeck.app/Contents/Info.plist >"$zip_plist"', "desktop production build number verification"]
].each do |step, before, after, diagnostic|
  parsed = YAML.safe_load(source, aliases: true)
  entry = parsed.fetch("jobs").fetch("desktop").fetch("steps").find { |candidate| candidate["name"] == step }
  entry["run"] = entry.fetch("run").sub(before) { after }
  variants << ["#{step} bypasses build verification (#{before})", YAML.dump(parsed), diagnostic]
end

# Change this parsed step directly so the mutations cannot accidentally hit
# another set +x, unset or upload command.
def appcast_mutation(source, name, diagnostic)
  parsed = YAML.safe_load(source, aliases: true)
  step = parsed.fetch("jobs").fetch("desktop").fetch("steps").find do |entry|
    entry["name"] == "Generate or verify the stable appcast"
  end
  original = step.fetch("run")
  mutated = yield original
  abort "FAIL: #{name} left the appcast run block unchanged" if mutated == original
  _, errors, syntax = Open3.capture3("/bin/bash", "-n", stdin_data: mutated)
  abort "FAIL: #{name} produced shell syntax errors\n#{errors}" unless syntax.success?
  step["run"] = mutated
  [name, YAML.dump(parsed), diagnostic]
end

{
  "release key auto-exported by set -a" => "set -a",
  "release key auto-exported by allexport" => "set -o allexport",
  "release key exported by name" => "export SPARKLE_ED_PRIVATE_KEY",
  "release key exported by declare" => 'declare -x staged_key="$SPARKLE_ED_PRIVATE_KEY"'
}.each do |name, command|
  variants << appcast_mutation(source, name, "stable appcast with stdin-only signing") do |run|
    run.sub("set +x\n") { |line| line + command + "\n" }
  end
end
{
  "release key copied and exported under an alias" => "staged_key=$sparkle_key\nexport staged_key",
  "release key passed in another command environment" => 'env STAGED_KEY="$sparkle_key" bash scripts/release-notes-from-tag.sh'
}.each do |name, command|
  variants << appcast_mutation(source, name, "stable appcast with stdin-only signing") do |run|
    run.sub("unset SPARKLE_ED_PRIVATE_KEY\n") { |line| line + command + "\n" }
  end
end
variants << appcast_mutation(source, "appcast uploaded from its generation step", "only the desktop asset upload step") do |run|
  run.sub("\nfi\nunset sparkle_key", "\n  gh release upload \"$RELEASE_TAG\" dist/appcast.xml\nfi\nunset sparkle_key")
end

variants.each_with_index do |(name, mutated, diagnostic), index|
  abort "FAIL: #{name} left the workflow unchanged" if mutated == source
  YAML.safe_load(mutated, aliases: true)
  path = File.join(temporary, "release-mutation-#{index}.yml")
  File.write(path, mutated)
  output, status = Open3.capture2e("ruby", checker, path)
  abort "FAIL: #{name} did not trigger #{diagnostic.inspect}" unless status.exitstatus == 1 && output.include?(diagnostic)
  puts "ok - rejects #{name} (#{diagnostic})"
ensure
  File.delete(path) if path && File.exist?(path)
end

wrapped = YAML.safe_load(source, aliases: true)
job = wrapped.fetch("jobs").fetch("desktop")
job.fetch("steps").each do |entry|
  value = entry["if"]
  entry["if"] = "${{ #{value} }}" if value && !value.start_with?("${{")
end
path = File.join(temporary, "release-wrapped-conditions.yml")
File.write(path, YAML.dump(wrapped))
output, status = Open3.capture2e("ruby", checker, path)
abort "FAIL: optional GitHub expression wrappers changed the release check: #{output}" unless status.success?
preflight_checker = File.join(File.dirname(checker), "check-release-preflight-workflows.rb")
preflight_workflow = File.join(File.dirname(workflow), "release-preflight.yml")
output, status = Open3.capture2e("ruby", preflight_checker, preflight_workflow, path)
abort "FAIL: optional GitHub expression wrappers changed the preflight check: #{output}" unless status.success?
puts "ok - optional GitHub expression wrappers preserve the release build and appcast checks"
RUBY
