#!/usr/bin/env ruby
# frozen_string_literal: true

# Checks .github/workflows/sparkle-update-acceptance.yml in two ways.
#
# Structure: jobs, step order, conditions, checkout parameters, and secrets are
# compared with what is expected here, so an added condition or parameter is a
# difference and not something a text search has to anticipate.
#
# Behaviour: the shell steps that decide something are run exactly as written,
# with stand-ins for `security`, `gh`, and the acceptance script and with a
# throwaway Git repository. An assertion that no longer stops the job is found
# by its effect, whatever its text looks like.
#
#   check-sparkle-update-acceptance-workflow.rb [workflow.yml]
#
# scripts/test-sparkle-update-acceptance-workflow.rb holds the mutations this
# check must reject.
require "fileutils"
require "open3"
require "tmpdir"
require "yaml"

class SparkleAcceptanceWorkflowCheck
  ROOT = File.expand_path("..", __dir__)
  DEFAULT = File.join(ROOT, ".github/workflows/sparkle-update-acceptance.yml")
  CERTIFICATE_SECRETS = %w[UPDATE_ACCEPTANCE_CERTIFICATE UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD].freeze
  WORKFLOW_REF = "kitdine/agent-deck/.github/workflows/sparkle-update-acceptance.yml@refs/heads/main"
  ALWAYS = "always()"
  PROBE_CLEANUP = "Clean up interrupted rehearsal probes"
  RESTORE = "Restore authorization rights a stopped run left open"
  # Every step in order, with the condition it may have.
  STEPS = {
    "rehearsal" => {
      "Check out the dispatched commit" => nil,
      "Require the dispatched commit" => nil,
      "Require an arm64 runner" => nil,
      "Select the pinned Xcode" => nil,
      "Set up Go" => nil,
      "Rehearse without replacing anything" => nil,
      PROBE_CLEANUP => ALWAYS,
      RESTORE => ALWAYS,
      "Write the rehearsal summary" => ALWAYS,
      "Keep the rehearsal diagnostics" => ALWAYS,
    },
    "identity" => {
      "Require the main workflow definition and a full candidate commit" => nil,
      "Check out main with every branch of this repository" => nil,
      "Require a candidate reachable from a branch of this repository" => nil,
      "Write what the owner checks before approving" => nil,
    },
    "acceptance" => {
      "Check out the candidate" => nil,
      "Require the approved candidate commit" => nil,
      "Require an arm64 runner" => nil,
      "Select the pinned Xcode" => nil,
      "Set up Go" => nil,
      "Import the acceptance certificate" => nil,
      "Build and sign both candidates" => nil,
      "Delete the certificate keychain before any scenario" => nil,
      "Run the acceptance scenarios" => nil,
      # Before the restore, which runs a candidate script.
      "Remove certificate material" => ALWAYS,
      RESTORE => ALWAYS,
      "Write the acceptance summary" => ALWAYS,
      "Keep the acceptance evidence for transcription" => ALWAYS,
    },
  }.freeze
  # The steps that use an action; every other step runs its own text.
  USES = {
    ["rehearsal", "Check out the dispatched commit"] => "actions/checkout@v4",
    ["rehearsal", "Set up Go"] => "actions/setup-go@v5",
    ["rehearsal", "Keep the rehearsal diagnostics"] => "actions/upload-artifact@v4",
    ["identity", "Check out main with every branch of this repository"] => "actions/checkout@v4",
    ["acceptance", "Check out the candidate"] => "actions/checkout@v4",
    ["acceptance", "Set up Go"] => "actions/setup-go@v5",
    ["acceptance", "Keep the acceptance evidence for transcription"] => "actions/upload-artifact@v4",
  }.freeze
  # An expression that names a step or output nobody provides is empty, not an error.
  IDS = {
    ["identity", "Require a candidate reachable from a branch of this repository"] => "candidate",
    ["acceptance", "Import the acceptance certificate"] => "certificate",
  }.freeze
  OUTPUTS = {
    "identity" => { "branches" => "steps.candidate.outputs.branches", "pulls" => "steps.candidate.outputs.pulls" },
  }.freeze
  CHECKOUT_REFS = {
    ["rehearsal", "Check out the dispatched commit"] => "${{ github.sha }}",
    ["identity", "Check out main with every branch of this repository"] => "${{ github.sha }}",
    ["acceptance", "Check out the candidate"] => "${{ inputs.target_sha }}",
  }.freeze
  # Where each deciding variable must come from.
  SOURCES = {
    ["rehearsal", "Require the dispatched commit"] => { "EXPECTED_SHA" => "github.sha" },
    ["identity", "Require the main workflow definition and a full candidate commit"] => {
      "EVENT_NAME" => "github.event_name", "RUN_REF" => "github.ref",
      "WORKFLOW_REF" => "github.workflow_ref", "TARGET_SHA" => "inputs.target_sha",
    },
    ["identity", "Require a candidate reachable from a branch of this repository"] => {
      "GH_TOKEN" => "github.token", "TARGET_SHA" => "inputs.target_sha",
    },
    ["identity", "Write what the owner checks before approving"] => {
      "EVENT_NAME" => "github.event_name", "RUN_REF" => "github.ref", "RUN_SHA" => "github.sha",
      "WORKFLOW_REF" => "github.workflow_ref", "WORKFLOW_SHA" => "github.workflow_sha",
      "TARGET_SHA" => "inputs.target_sha", "SCENARIO" => "inputs.scenario",
      "BRANCHES" => "steps.candidate.outputs.branches", "PULLS" => "steps.candidate.outputs.pulls",
    },
    ["acceptance", "Require the approved candidate commit"] => { "TARGET_SHA" => "inputs.target_sha" },
    ["acceptance", "Import the acceptance certificate"] => {
      "UPDATE_ACCEPTANCE_CERTIFICATE" => "secrets.UPDATE_ACCEPTANCE_CERTIFICATE",
      "UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD" => "secrets.UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD",
    },
    ["acceptance", "Build and sign both candidates"] => { "SIGN_IDENTITY" => "steps.certificate.outputs.identity" },
    ["acceptance", "Run the acceptance scenarios"] => {
      "SCENARIO" => "inputs.scenario", "TARGET_SHA" => "inputs.target_sha",
      "CANDIDATE_BRANCHES" => "needs.identity.outputs.branches", "CANDIDATE_PULLS" => "needs.identity.outputs.pulls",
      "RUN_WORKFLOW_SHA" => "github.workflow_sha",
    },
  }.freeze
  # The acceptance shows its candidate; the rehearsal runs the dispatched commit.
  RUN_NAME = ["inputs.mode", "inputs.mode == 'acceptance' && inputs.target_sha || github.sha"].freeze
  # What an artifact name may be built from, with a value of the same form.
  # github.ref, for example, holds a slash.
  ARTIFACT_VALUES = {
    "inputs.target_sha" => "0" * 40, "inputs.mode" => "acceptance", "inputs.scenario" => "all", "github.sha" => "0" * 40,
    "github.run_id" => "1", "github.run_number" => "1", "github.run_attempt" => "1",
  }.freeze
  # An extra variable is harmless unless it changes what a command is or does.
  HIJACKING = /\A(PATH|HOME|BASH_ENV|ENV|SHELLOPTS|BASHOPTS|IFS|GIT_\w+|GH_\w+|GITHUB_\w+|RUNNER_\w+|DYLD_\w+|DEVELOPER_DIR)\z/.freeze

  # The names the script itself accepts, so the two lists cannot drift apart.
  def self.scenarios
    @scenarios ||= begin
      program = "import sys; sys.path.insert(0, sys.argv[1]); import sparkle_update_acceptance as a; print(*a.SCENARIOS)"
      output, status = Open3.capture2("python3", "-B", "-c", program, File.join(ROOT, "scripts"))
      raise "could not read the scenarios of the acceptance script" unless status.success? && !output.strip.empty?

      output.split
    end
  end

  attr_reader :problems

  def initialize(path)
    @text = File.read(path, encoding: "UTF-8")
    @workflow = YAML.safe_load(@text, aliases: true)
    @problems = []
  end

  def run
    check_structure
    # A file with a different shape has no step to run by name.
    check_behaviour if @problems.empty?
    @problems
  end

  private

  def require_that(condition, message)
    @problems << message unless condition
  end

  # The expression a value consists of. A bare string is text, not a reference.
  def reference(value)
    value.to_s.strip[/\A\$\{\{(.*)\}\}\z/m, 1]&.gsub(/\s+/, " ")&.strip
  end

  # `if` alone may leave the braces out.
  def condition(value)
    reference(value) || value.to_s.gsub(/\s+/, " ").strip
  end

  # Where any value below a node can read the secrets context. Expressions
  # ignore case and allow a computed index, so the context's name is enough.
  def secret_places(node, path = [])
    case node
    when Hash then node.flat_map { |key, value| secret_places(value, path + [key.to_s]) }
    when Array then node.each_with_index.flat_map { |value, index| secret_places(value, path + [index]) }
    else
      evaluated = path.last == "if" || node.to_s.include?("${{")
      evaluated && node.to_s.match?(/\bsecrets\b/i) ? [path] : []
    end
  end

  def step(job, name)
    @workflow["jobs"][job]["steps"].find { |candidate| candidate["name"] == name }
  end

  def check_structure
    jobs = @workflow["jobs"].to_h
    trigger = @workflow["on"] || @workflow[true]
    require_that(trigger.is_a?(Hash) && trigger.keys == ["workflow_dispatch"], "the only trigger must be workflow_dispatch")
    inputs = trigger.is_a?(Hash) ? trigger.dig("workflow_dispatch", "inputs").to_h : {}
    require_that(inputs.dig("mode", "default") == "rehearsal" && inputs.dig("mode", "options") == %w[rehearsal acceptance],
                 "mode must offer rehearsal (default) and acceptance")
    require_that(inputs.key?("target_sha") && inputs.dig("target_sha", "required") != true, "target_sha must be an optional input")
    require_that(inputs.dig("scenario", "type") == "choice" && inputs.dig("scenario", "default") == "all" &&
                 inputs.dig("scenario", "options").to_a.sort == ["all", *self.class.scenarios].sort,
                 "scenario must offer all (default) and exactly the script's scenarios: #{self.class.scenarios.join(', ')}")
    require_that(@workflow["permissions"] == { "contents" => "read" } && jobs.values.none? { |job| job.key?("permissions") },
                 "every job must have only contents: read")
    shown = @workflow["run-name"].to_s.scan(/\$\{\{(.*?)\}\}/m).flatten.map(&:strip)
    require_that(shown == RUN_NAME, "run-name must show the mode and, for an acceptance, the full candidate commit")
    # queue: max keeps a pending run; without it a later dispatch replaces it.
    require_that(@workflow["concurrency"] == {
                   "group" => "sparkle-update-acceptance-${{ inputs.mode }}", "cancel-in-progress" => false, "queue" => "max"
                 }, "concurrency must allow one run per mode, cancel none in progress, and keep every pending one")
    extra = @workflow.keys.map(&:to_s) - %w[name run-name on true permissions concurrency env jobs]
    require_that(extra.empty?, "unexpected workflow keys: #{extra.join(', ')}")
    # An explicit false is the default.
    require_that(values_of(@workflow, "continue-on-error").all?(false), "no job or step may continue after an error")

    # Release credentials are unreachable by name anywhere in the file, comments
    # included: the names differ so that a missing one cannot fall back.
    %w[MACOS_ SPARKLE_ED_PRIVATE_KEY HOMEBREW_TAP_TOKEN].each do |name|
      require_that(!@text.include?(name), "must not reference the release secret #{name}")
    end
    require_that(!@text.match?(/gh release|contents: write/), "the workflow must not publish anything")

    require_that(jobs.keys == STEPS.keys, "jobs must be rehearsal, identity, acceptance")
    return unless jobs.keys == STEPS.keys

    jobs.each { |name, job| check_job(name, job) }
    check_credentials(jobs)
  end

  def values_of(node, key)
    case node
    when Hash then node.flat_map { |name, value| name == key ? [value] : values_of(value, key) }
    when Array then node.flat_map { |value| values_of(value, key) }
    else []
    end
  end

  def check_job(name, job)
    mode = name == "rehearsal" ? "rehearsal" : "acceptance"
    require_that(condition(job["if"]) == "inputs.mode == '#{mode}'", "the #{name} job must be limited to mode #{mode}")
    extra = job.keys - %w[if needs runs-on timeout-minutes outputs environment env steps continue-on-error]
    require_that(extra.empty?, "the #{name} job has unexpected keys: #{extra.join(', ')}")
    require_that(job["runs-on"] == (name == "identity" ? "ubuntu-latest" : "macos-26"),
                 name == "identity" ? "the identity job must run on Linux" : "the #{name} job must run on macos-26")

    outputs = OUTPUTS.fetch(name, {})
    require_that(job["outputs"].to_h.transform_values { |value| reference(value) } == outputs,
                 "the #{name} job must have #{outputs.empty? ? 'no outputs' : "exactly the outputs #{outputs.map { |pair| pair.join(' from ') }.join(', ')}"}")

    steps = job["steps"].to_a
    names, expected_names = steps.map { |entry| entry["name"] }, STEPS[name].keys
    if names != expected_names
      index = (0..expected_names.length).find { |at| names[at] != expected_names[at] }
      require_that(false, "the #{name} job must keep its steps and their order: step #{index + 1} is " \
                          "\"#{names[index]}\", expected \"#{expected_names[index]}\"")
    end
    ids = steps.map { |entry| entry["id"].to_s.downcase }.reject(&:empty?)
    repeated = ids.select { |id| ids.count(id) > 1 }.uniq
    require_that(repeated.empty?, "the #{name} job has more than one step with the id #{repeated.join(', ')}")
    steps.each do |entry|
      label = "#{name} step \"#{entry['name']}\""
      extra = entry.keys - %w[name id if uses with env run continue-on-error]
      require_that(extra.empty?, "#{label} has unexpected keys: #{extra.join(', ')}")
      expected = STEPS[name][entry["name"]]
      require_that(entry.key?("if") ? condition(entry["if"]) == expected : expected.nil?,
                   expected ? "#{label} must run under always()" : "#{label} must not have a condition")
      place = [name, entry["name"]]
      action = USES[place]
      require_that(entry["uses"] == action && entry.key?("run") == action.nil?,
                   action ? "#{label} must use #{action}" : "#{label} must run its own text and use no action")
      require_that(IDS[place].nil? || entry["id"] == IDS[place], "#{label} must have the id #{IDS[place]}")
      CHECKOUT_REFS[place]&.then { |ref| check_checkout(label, entry, ref) }
      check_upload(entry) if action.to_s.include?("upload-artifact")
      SOURCES.fetch(place, {}).each do |variable, source|
        require_that(reference(entry["env"].to_h[variable]) == source, "#{label} must read #{variable} from ${{ #{source} }}")
      end
    end
    known = SOURCES.values.flat_map(&:keys)
    environments = [["the workflow", @workflow["env"]], ["the #{name} job", job["env"]]] +
                   steps.map { |entry| ["#{name} step \"#{entry['name']}\"", entry["env"]] }
    environments.each do |label, values|
      hijacked = values.to_h.keys.select { |key| key.match?(HIJACKING) && !known.include?(key) }
      require_that(hijacked.empty?, "#{label} must not set #{hijacked.join(', ')}")
    end
  end

  # Exact: a repository, submodules, or path parameter changes what is checked out.
  def check_checkout(label, entry, ref)
    require_that(entry["with"] == { "ref" => ref, "fetch-depth" => 0, "persist-credentials" => false },
                 "#{label} must check out only #{ref} of this repository, with full history and no kept credentials")
  end

  # The step table declares the evidence uploads; both use the same limits.
  def check_upload(entry)
    given = entry["with"].to_h
    require_that(given["path"].to_s.strip == "${{ runner.temp }}/sparkle-update-acceptance/evidence/" && given["retention-days"] == 30,
                 "only the evidence directory may be uploaded, for 30 days")
    require_that([nil, "warn", "error"].include?(given["if-no-files-found"]), "an upload without files must not go unnoticed")
    # Without a name the action uses "artifact". It trims its inputs, and these
    # characters are the ones it refuses.
    name = given.fetch("name", "artifact").to_s.gsub(/\$\{\{(.*?)\}\}/m) { ARTIFACT_VALUES.fetch($1.strip, "/") }.strip
    require_that(!name.empty? && !name.match?(%r{[":<>|*?\r\n\\/]}),
                 "the artifact name must be legal and built only from known values: #{given['name'].inspect}")
    extra = given.keys - %w[name path if-no-files-found retention-days include-hidden-files]
    require_that(extra.empty?, "the upload has unexpected parameters: #{extra.join(', ')}")
  end

  def check_credentials(jobs)
    rehearsal, identity, acceptance = jobs.values_at("rehearsal", "identity", "acceptance")
    environments = jobs.select { |_, job| job.key?("environment") }
    require_that(environments.keys == ["acceptance"], "only the acceptance job may declare an environment")
    name = acceptance["environment"]
    name = name["name"] if name.is_a?(Hash)
    require_that(name == "update-acceptance", "the acceptance environment must be update-acceptance")
    require_that(Array(acceptance["needs"]) == ["identity"], "the acceptance job must depend on the identity job")
    require_that(acceptance["timeout-minutes"] == 120, "the acceptance timeout must be 120 minutes")
    require_that(secret_places(rehearsal).empty?, "the rehearsal must not reference a secret")
    require_that(secret_places(identity).empty?, "the identity job must not reference a secret")
    identity_text = identity["steps"].map { |entry| entry["run"] }.join("\n")
    require_that(!identity_text.match?(%r{refs/pull/\S+:|git fetch|scripts/}),
                 "the identity job must not fetch pull refs or a bare commit, or run candidate code")

    # Both fields hold exactly their own secret (SOURCES). Nothing else may name the context.
    import = acceptance["steps"].index { |entry| entry["name"] == "Import the acceptance certificate" }
    fields = CERTIFICATE_SECRETS.map { |variable| ["jobs", "acceptance", "steps", import, "env", variable] }
    elsewhere = secret_places(@workflow) - fields
    require_that(elsewhere.empty?, "the certificate secrets must reach only the import step, through env: " \
                                   "found at #{elsewhere.map { |path| path.join('.') }.join(', ')}")
    jobs.each do |job, value|
      value["steps"].each do |entry|
        # Commands resolve to stand-ins below only when they are looked up by
        # name. codesign is an argument of the stand-in `security`.
        text = entry["run"].to_s.gsub("-T /usr/bin/codesign", "")
        require_that(!text.match?(%r{/s?bin/|\bPATH=|command\s+-p}), "#{job} step \"#{entry['name']}\" must call commands by name")
      end
    end
  end

  # --- Behaviour ---

  Outcome = Struct.new(:status, :output, :outputs, :summary, :log, :temporary)

  SECURITY = <<~'BASH'
    #!/bin/bash
    # Only create, import, and delete change anything: files in RUNNER_TEMP.
    echo "security $1" >>"$STAND_IN_LOG"
    last=${!#}
    if [[ ${STAND_IN_FAIL:-} == "$1" ]]; then exit 1; fi
    case "$1" in
    create-keychain) : >"$last" ;;
    import) [[ -s $2 ]] || exit 1 ;;
    delete-keychain) if [[ ${STAND_IN_FAIL:-} != silently ]]; then rm "$last"; fi ;;
    find-identity)
      for ((index = 1; index <= ${STAND_IN_IDENTITIES:-1}; index++)); do
        printf '  %d) %040d "Developer ID Application: Stand-in"\n' "$index" "$index"
      done ;;
    esac
  BASH
  GH = <<~'BASH'
    #!/bin/bash
    [[ ${STAND_IN_FAIL:-} != gh ]] || exit 1
    printf '%s' "${STAND_IN_PULLS:-}"
  BASH
  ENTRY = <<~'BASH'
    printf '%s\n' "entry $*" >>"$STAND_IN_LOG"
    exit "${STAND_IN_STATUS:-0}"
  BASH

  def check_behaviour
    Dir.mktmpdir("agentdeck-acceptance-workflow") do |directory|
      @directory = File.realpath(directory)
      prepare_stand_ins
      prepare_repository
      check_commit_assertions
      check_identity
      check_import
      check_keychain_removal
      check_scenarios
      check_acceptance_summary
    end
  end

  # The whole PATH of a step: harmless tools, and stand-ins for the rest. A
  # command that is not listed here fails instead of reaching the real one.
  def prepare_stand_ins
    @tools = File.join(@directory, "tools")
    FileUtils.mkdir_p([@tools, File.join(@directory, "home")])
    %w[bash cat paste rm sed tr base64 openssl git].each do |tool|
      source = ENV["PATH"].split(":").map { |entry| File.join(entry, tool) }.find { |path| File.executable?(path) && !File.directory?(path) }
      File.symlink(source, File.join(@tools, tool))
    end
    { "security" => SECURITY, "gh" => GH }.each do |name, body|
      File.write(File.join(@tools, name), body, perm: 0o755)
    end
  end

  def git(*arguments, chdir: @repository)
    environment = { "PATH" => ENV["PATH"], "HOME" => File.join(@directory, "home"), "GIT_CONFIG_GLOBAL" => "/dev/null",
                    "GIT_CONFIG_NOSYSTEM" => "1", "GIT_AUTHOR_NAME" => "stand-in", "GIT_AUTHOR_EMAIL" => "stand-in@invalid",
                    "GIT_COMMITTER_NAME" => "stand-in", "GIT_COMMITTER_EMAIL" => "stand-in@invalid" }
    output, status = Open3.capture2e(environment, "git", *arguments, chdir: chdir, unsetenv_others: true)
    raise "git #{arguments.first}: #{output}" unless status.success?

    output.strip
  end

  # HEAD is main. Another commit is on a second branch, one exists only under
  # refs/pull, one has no ref at all, and one annotated tag points at main.
  def prepare_repository
    @repository = File.join(@directory, "repository")
    FileUtils.mkdir_p(File.join(@repository, "scripts"))
    git("init", "-q", "-b", "main")
    File.write(File.join(@repository, "scripts/test-sparkle-update-acceptance.sh"), ENTRY)
    git("add", ".")
    git("commit", "-q", "-m", "main")
    @main = git("rev-parse", "HEAD")
    tree = git("rev-parse", "HEAD^{tree}")
    @candidate, @pull, @loose = %w[candidate pull loose].map { |name| git("commit-tree", tree, "-p", @main, "-m", name) }
    git("update-ref", "refs/remotes/origin/main", @main)
    git("update-ref", "refs/remotes/origin/feature/candidate", @candidate)
    git("update-ref", "refs/pull/1/head", @pull)
    git("tag", "-a", "v1", "-m", "tag", @main)
    @tag = git("rev-parse", "refs/tags/v1")
  end

  # Runs one step's own text the way a runner does: bash -e on a script file.
  def perform(job, name, environment = {}, files: [], directory: @repository)
    @runs = @runs.to_i + 1
    temporary = File.join(@directory, "run-#{@runs}")
    FileUtils.mkdir_p(temporary)
    files = files.to_h { |file| [file, "stand-in"] } if files.is_a?(Array)
    files.each do |file, body|
      path = File.join(temporary, file)
      FileUtils.mkdir_p(File.dirname(path))
      File.write(path, body)
    end
    script, outputs, summary, log = %w[step.sh outputs summary log].map { |file| File.join(temporary, ".#{file}") }
    File.write(script, step(job, name)["run"])
    [outputs, summary, log].each { |file| File.write(file, "") }
    base = { "PATH" => @tools, "HOME" => File.join(@directory, "home"), "RUNNER_TEMP" => temporary,
             "GIT_CONFIG_GLOBAL" => "/dev/null", "GIT_CONFIG_NOSYSTEM" => "1", "GITHUB_REPOSITORY" => "kitdine/agent-deck",
             "GITHUB_OUTPUT" => outputs, "GITHUB_STEP_SUMMARY" => summary, "STAND_IN_LOG" => log }
    output, status = Open3.capture2e(base.merge(environment), File.join(@tools, "bash"), "-e", script,
                                     chdir: directory, unsetenv_others: true)
    Outcome.new(status.success?, output, File.read(outputs), File.read(summary), File.read(log), temporary)
  end

  def check_commit_assertions
    { ["rehearsal", "Require the dispatched commit"] => "EXPECTED_SHA",
      ["acceptance", "Require the approved candidate commit"] => "TARGET_SHA" }.each do |(job, name), variable|
      require_that(perform(job, name, variable => @main).status, "the #{job} commit assertion must accept the commit it checked out")
      require_that([@candidate, "", @main[0, 12]].none? { |sha| perform(job, name, variable => sha).status },
                   "the #{job} job must stop when HEAD is not #{variable}")
    end
    empty = File.join(@directory, "without-scripts")
    FileUtils.mkdir_p(empty)
    git("clone", "-q", "--no-checkout", @repository, empty)
    require_that(!perform("rehearsal", "Require the dispatched commit", { "EXPECTED_SHA" => @main }, directory: empty).status,
                 "the rehearsal must stop on a branch without the acceptance scripts")
  end

  def check_identity
    name = "Require the main workflow definition and a full candidate commit"
    good = { "EVENT_NAME" => "workflow_dispatch", "RUN_REF" => "refs/heads/main", "WORKFLOW_REF" => WORKFLOW_REF, "TARGET_SHA" => @candidate }
    require_that(perform("identity", name, good).status, "the identity job must accept a correct dispatch")
    { "EVENT_NAME" => ["push", "the event"], "RUN_REF" => ["refs/heads/feature/x", "the run ref"],
      "WORKFLOW_REF" => [WORKFLOW_REF.sub("heads/main", "heads/x"), "the full workflow ref"],
      "TARGET_SHA" => [@candidate[0, 12], "a full 40-character commit"] }.each do |variable, (value, label)|
      require_that(!perform("identity", name, good.merge(variable => value)).status, "the identity job must check #{label}")
    end
    require_that(["", @candidate.upcase.sub(/\A./, "A"), "#{@candidate} "].none? { |sha| perform("identity", name, good.merge("TARGET_SHA" => sha)).status },
                 "the identity job must check a full 40-character commit")

    name = "Require a candidate reachable from a branch of this repository"
    found = perform("identity", name, "TARGET_SHA" => @candidate, "STAND_IN_PULLS" => "#7 #8")
    require_that(found.status && found.outputs == "branches=feature/candidate\npulls=#7 #8\n",
                 "the identity job must report the candidate's branches and pull requests")
    require_that(perform("identity", name, "TARGET_SHA" => @candidate).outputs.include?("pulls=无\n"),
                 "the identity job must say when the candidate has no pull request")
    { @loose => "a commit without a branch", @pull => "a commit only under refs/pull", "0" * 40 => "an unknown commit" }.each do |sha, label|
      outcome = perform("identity", name, "TARGET_SHA" => sha)
      require_that(!outcome.status && outcome.outputs.empty?, "the identity job must check reachability from a branch: it accepted #{label}")
    end
    require_that(!perform("identity", name, "TARGET_SHA" => @tag).status,
                 "the identity job must require a commit object, not an annotated tag")
    failed = perform("identity", name, "TARGET_SHA" => @candidate, "STAND_IN_FAIL" => "gh")
    require_that(!failed.status && failed.outputs.empty?, "a failed pull request query must stop the identity job")

    values = { "EVENT_NAME" => "v-event", "RUN_REF" => "v-ref", "RUN_SHA" => "v-run-sha", "WORKFLOW_REF" => "v-workflow",
               "WORKFLOW_SHA" => "v-workflow-sha", "TARGET_SHA" => "v-target", "SCENARIO" => "v-scenario",
               "BRANCHES" => "v-branches", "PULLS" => "v-pulls" }
    table = perform("identity", "Write what the owner checks before approving", values)
    rows = table.summary.scan(/^\| (.+?) \| (.+?) \|$/).to_h
    { "事件类型" => %w[v-event], "运行引用与提交" => %w[v-ref v-run-sha], "工作流路径与引用" => %w[v-workflow],
      "工作流提交" => %w[v-workflow-sha], "候选提交" => %w[v-target], "候选所在分支" => %w[v-branches],
      "候选关联的 PR" => %w[v-pulls], "场景" => %w[v-scenario] }.each do |label, expected|
      require_that(table.status && rows[label].to_s.delete("`").split == expected, "the approval table must show #{label}")
    end
  end

  def check_import
    name = "Import the acceptance certificate"
    secret, password = "stand-in-certificate", "stand-in-password"
    given = { "UPDATE_ACCEPTANCE_CERTIFICATE" => [secret].pack("m0"), "UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD" => password }
    imported = perform("acceptance", name, given)
    require_that(imported.status && imported.outputs == "identity=#{'0' * 39}1\n" && imported.log.include?("security import"),
                 "the import must yield the one signing identity and nothing else")
    given.each_key do |variable|
      outcome = perform("acceptance", name, given.merge(variable => ""))
      require_that(!outcome.status && outcome.log.empty?, "an empty certificate secret must fail")
    end
    broken = perform("acceptance", name, given.merge("STAND_IN_FAIL" => "import"))
    require_that(!broken.status, "a failed certificate import must fail the job")
    require_that([imported, broken].none? { |outcome| File.exist?(File.join(outcome.temporary, "update-acceptance.p12")) },
                 "the .p12 must be deleted after the import")
    require_that([imported, broken].none? { |outcome| [secret, password, *given.values].any? { |text| outcome.output.include?(text) } },
                 "the import must not print secret material")
    [0, 2].each do |count|
      require_that(!perform("acceptance", name, given.merge("STAND_IN_IDENTITIES" => count.to_s)).status,
                   "the certificate must hold exactly one Developer ID Application identity")
    end
  end

  def check_keychain_removal
    keychain, certificate = "update-acceptance.keychain-db", "update-acceptance.p12"
    gone = ->(outcome, *files) { files.none? { |file| File.exist?(File.join(outcome.temporary, file)) } }
    name = "Delete the certificate keychain before any scenario"
    deleted = perform("acceptance", name, {}, files: [keychain])
    require_that(deleted.status && gone.(deleted, keychain), "the keychain must be deleted after build and before run")
    require_that(%w[delete-keychain silently].none? { |fault| perform("acceptance", name, { "STAND_IN_FAIL" => fault }, files: [keychain]).status },
                 "a keychain that could not be deleted must stop the job before any scenario")
    require_that(!perform("acceptance", name, {}, files: [keychain, certificate]).status,
                 "a certificate file left behind must stop the job before any scenario")

    name = "Remove certificate material"
    [[], [keychain], [certificate], [keychain, certificate]].each do |files|
      outcome = perform("acceptance", name, {}, files: files)
      require_that(outcome.status && gone.(outcome, keychain, certificate), "the cleanup must always remove the keychain and the .p12")
    end
    require_that(!perform("acceptance", name, { "STAND_IN_FAIL" => "delete-keychain" }, files: [keychain]).status,
                 "a keychain left after the cleanup must fail the job")
  end

  def check_acceptance_summary
    evidence = "sparkle-update-acceptance/evidence"
    summary = "| flow | 通过 | — |\nWidget 刷新日志（诊断，不参与判定）：not_completed，日志查询失败\n"
    report = perform("acceptance", "Write the acceptance summary", {}, files: {
      "#{evidence}/summary.md" => summary,
      "#{evidence}/widget-reload.log" => "Widget 刷新日志（诊断，不参与判定）\n采集错误：日志查询失败\n",
    })
    require_that(report.status && report.summary == summary && report.log.empty?,
                 "the acceptance summary must forward the scenario verdict and the informational Widget diagnostic unchanged")
  end

  def check_scenarios
    work = ->(outcome) { "--work-dir #{outcome.temporary}/sparkle-update-acceptance" }
    {
      ["rehearsal", "Rehearse without replacing anything", {}] => ->(o) { "entry rehearse #{work.(o)}\n" },
      ["acceptance", "Build and sign both candidates", { "SIGN_IDENTITY" => "ID" }] => ->(o) { "entry build #{work.(o)} --sign-identity ID\n" },
      ["acceptance", "Run the acceptance scenarios", { "SCENARIO" => "all" }] => ->(o) { "entry run #{work.(o)}\n" },
      ["acceptance", "Run the acceptance scenarios", { "SCENARIO" => "flow" }] => ->(o) { "entry run #{work.(o)} --scenario flow\n" },
    }.each do |(job, name, environment), expected|
      outcome = perform(job, name, environment)
      require_that(outcome.status && outcome.log == expected.(outcome), "#{job} step \"#{name}\" must only call the acceptance script")
      require_that(!perform(job, name, environment.merge("STAND_IN_STATUS" => "1")).status, "#{job} step \"#{name}\" must fail with the script")
    end
    %w[job widget].each do |probe|
      marker = "sparkle-update-acceptance/rehearsal/#{probe}.json"
      partial = perform("rehearsal", PROBE_CLEANUP, {}, files: [marker])
      require_that(partial.status && partial.log == "entry restore-rehearsal #{work.(partial)}\n",
                   "rehearsal must clean up an interrupted #{probe} probe")
      failed = perform("rehearsal", PROBE_CLEANUP, { "STAND_IN_STATUS" => "1" }, files: [marker])
      require_that(!failed.status, "a failed probe cleanup must fail the rehearsal job")
    end
    clean_probes = perform("rehearsal", PROBE_CLEANUP)
    require_that(clean_probes.status && clean_probes.log.empty?, "rehearsal must leave untouched probes alone")
    %w[rehearsal acceptance].each do |job|
      state = "sparkle-update-acceptance/authorization/originals.json"
      open_rights = perform(job, RESTORE, {}, files: [state])
      require_that(open_rights.log == "entry restore #{work.(open_rights)}\n", "the #{job} job must restore rights a stopped run left open")
      require_that(!perform(job, RESTORE, { "STAND_IN_STATUS" => "1" }, files: [state]).status, "a failed restore must fail the #{job} job")
      clean = perform(job, RESTORE)
      require_that(clean.status && clean.log.empty?, "the #{job} job must restore nothing when nothing was opened")
    end
  end
end

if $PROGRAM_NAME == __FILE__
  abort "usage: check-sparkle-update-acceptance-workflow.rb [workflow.yml]" if ARGV.length > 1
  problems = SparkleAcceptanceWorkflowCheck.new(ARGV.fetch(0, SparkleAcceptanceWorkflowCheck::DEFAULT)).run
  abort problems.uniq.map { |problem| "sparkle-update-acceptance.yml: #{problem}" }.join("\n") unless problems.empty?
  puts "ok - workflow structure and deciding steps"
end
