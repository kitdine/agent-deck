#!/usr/bin/env ruby
# frozen_string_literal: true

# The mutations check-sparkle-update-acceptance-workflow.rb must reject, and the
# harmless edits it must keep accepting. Each one is applied to a private copy
# of the workflow; the file itself is never changed and nothing is dispatched.
#
#   test-sparkle-update-acceptance-workflow.rb [id ...]
#
# A01-A23 and B01 onwards are the implementer's own list. M1-M16 and W03-W23
# came from the independent review (Rounds 1 and 2), which also named the edits
# that must stay accepted: M6, M9, W03, W09, W12, W18, and W21. So must B30-B32.
# A mutation counts as rejected only with the message named here.
require "etc"
require "tempfile"
require_relative "check-sparkle-update-acceptance-workflow"

SOURCE = File.read(SparkleAcceptanceWorkflowCheck::DEFAULT, encoding: "UTF-8")

def cut(text, first, last)
  from = text.index(first)
  to = text.index(last, from)
  [text[from...to], text[0...from] + text[to..]]
end

# One occurrence unless `at` names another one, so a stale mutation is an error.
def swap(text, old, new, at: nil)
  count = text.scan(old).length
  raise "stale mutation: #{count} occurrences of #{old.inspect}" unless at ? count > at : count == 1

  position = -1
  (at.to_i + 1).times { position = text.index(old, position + 1) }
  text[0...position] + new + text[(position + old.length)..]
end

def swapping(old, new, at: nil)
  ->(text) { swap(text, old, new, at: at) }
end

ASSERTION = '          test "$(git rev-parse HEAD)" = "$TARGET_SHA"'
SCENARIOS = "      - name: Run the acceptance scenarios\n"
IMPORT = "      - name: Import the acceptance certificate\n"
DELETION = "      - name: Delete the certificate keychain before any scenario\n"
REACHABLE = "      - name: Require a candidate reachable from a branch of this repository\n"
CLEANUP = "      - name: Remove certificate material\n"
UPLOAD_PATH = "          path: ${{ runner.temp }}/sparkle-update-acceptance/evidence/\n"
UPLOAD = "        uses: actions/upload-artifact@v4\n"
UPLOAD_NAME = "          name: sparkle-update-acceptance-${{ inputs.target_sha }}-${{ github.run_attempt }}\n"
CANDIDATE_CHECKOUT = "          ref: ${{ inputs.target_sha }}\n"
RESTORE = "      - name: Restore authorization rights a stopped run left open\n        if: ${{ always() }}\n"

# id, what changes, the edit, and part of the message that must reject it (nil: accepted).
MUTATIONS = [
  ["R01", "验收场景调用演练探测", swapping("arguments=(run --work-dir ", "arguments=(rehearse --work-dir "),
   'acceptance step "Run the acceptance scenarios" must only call the acceptance script'],
  ["R02", "取消时不清理探测", swapping("Clean up interrupted rehearsal probes\n        if: ${{ always() }}",
                                  "Clean up interrupted rehearsal probes\n        if: ${{ success() }}"),
   "must run under always()"],
  ["R03", "不清理中断的 Widget 探测", swapping(" || -e $work/rehearsal/widget.json", ""),
   "rehearsal must clean up an interrupted widget probe"],
  ["R04", "上传诊断工作区而非证据", swapping(UPLOAD_PATH, "          path: ${{ runner.temp }}/sparkle-update-acceptance/\n", at: 0),
   "only the evidence directory may be uploaded"],
  ["R05", "不清理中断的授权探测", swapping("-e $work/rehearsal/job.json || ", ""),
   "rehearsal must clean up an interrupted job probe"],
  ["R06", "吞掉探测兜底清理失败",
   swapping('bash scripts/test-sparkle-update-acceptance.sh restore-rehearsal --work-dir "$work"',
            'bash scripts/test-sparkle-update-acceptance.sh restore-rehearsal --work-dir "$work" || true'),
   "a failed probe cleanup must fail the rehearsal job"],
  ["R07", "丢弃真实验收的诊断摘要",
   swapping('            cat "$summary" >>"$GITHUB_STEP_SUMMARY"', '            :', at: 1),
   "the acceptance summary must forward the scenario verdict and the informational Widget diagnostic unchanged"],
  ["R08", "以诊断产物存在与否决定真实验收",
   swapping('            cat "$summary" >>"$GITHUB_STEP_SUMMARY"',
            "            cat \"$summary\" >>\"$GITHUB_STEP_SUMMARY\"\n            test ! -f \"$RUNNER_TEMP/sparkle-update-acceptance/evidence/widget-reload.log\"", at: 1),
   "the acceptance summary must forward the scenario verdict and the informational Widget diagnostic unchanged"],
  ["A01", "演练引用 secret", swapping("          EXPECTED_SHA: ${{ github.sha }}\n",
                                  "          EXPECTED_SHA: ${{ github.sha }}\n          EXTRA: ${{ secrets.UPDATE_ACCEPTANCE_CERTIFICATE }}\n"),
   "the rehearsal must not reference a secret"],
  ["A02", "演练声明 environment", swapping("    if: ${{ inputs.mode == 'rehearsal' }}\n",
                                       "    if: ${{ inputs.mode == 'rehearsal' }}\n    environment: update-acceptance\n"),
   "only the acceptance job may declare an environment"],
  ["A03", "断言之前读取证书", lambda { |text|
    step, rest = cut(text, "      - name: Require the approved candidate commit\n", "      - name: Require an arm64 runner\n")
    swap(rest, DELETION, step + DELETION)
  }, 'step 2 is "Require an arm64 runner"'],
  ["A04", "environment 名写错", swapping("    environment: update-acceptance\n", "    environment: update-acceptence\n"),
   "the acceptance environment must be update-acceptance"],
  ["A05", "缺少检出后断言", swapping(ASSERTION, "          true"), "must stop when HEAD is not TARGET_SHA"],
  ["A06", "检出后断言被注释", swapping(ASSERTION, "          # test \"$(git rev-parse HEAD)\" = \"$TARGET_SHA\""),
   "must stop when HEAD is not TARGET_SHA"],
  ["A07", "引用 MACOS_CERTIFICATE", swapping("secrets.UPDATE_ACCEPTANCE_CERTIFICATE }}", "secrets.MACOS_CERTIFICATE }}"),
   "must not reference the release secret MACOS_"],
  ["A08", "引用生产 Sparkle 私钥", swapping("          SIGN_IDENTITY: ${{ steps.certificate.outputs.identity }}\n",
                                       "          SIGN_IDENTITY: ${{ steps.certificate.outputs.identity }}\n          KEY: ${{ secrets.SPARKLE_ED_PRIVATE_KEY }}\n"),
   "must not reference the release secret SPARKLE_ED_PRIVATE_KEY"],
  ["A09", "增加 PR 触发", swapping("on:\n", "on:\n  pull_request:\n"), "the only trigger must be workflow_dispatch"],
  ["A10", "不依赖身份作业", swapping("    needs: identity\n", ""), "the acceptance job must depend on the identity job"],
  ["A11", "验收不限 mode", swapping("    if: ${{ inputs.mode == 'acceptance' }}\n    needs: identity\n", "    needs: identity\n"),
   "the acceptance job must be limited to mode acceptance"],
  ["A12", "身份作业不核对工作流引用", swapping("          require \"workflow ref\" \"$WORKFLOW_REF\" \\\n", "          : \\\n"),
   "the identity job must check the full workflow ref"],
  ["A13", "身份作业不核对运行引用", swapping("          require \"run ref\" \"$RUN_REF\" refs/heads/main\n", ""),
   "the identity job must check the run ref"],
  ["A14", "身份作业接受短提交", swapping("^[0-9a-f]{40}$", "^[0-9a-f]{7,40}$"), "the identity job must check a full 40-character commit"],
  ["A15", "可达性改为抓取裸提交", swapping("          branches=$(git for-each-ref",
                                     "          git fetch origin \"$TARGET_SHA\"\n          branches=$(git for-each-ref"),
   "must not fetch pull refs or a bare commit"],
  ["A16", "导入后不删 .p12", lambda { |text|
    swap(swap(text, "          trap 'rm -f \"$certificate\"' EXIT\n", ""), "          rm -f \"$certificate\"\n", "")
  }, "the .p12 must be deleted after the import"],
  ["A17", "运行后才删钥匙串", lambda { |text|
    step, rest = cut(text, DELETION, SCENARIOS)
    swap(rest, CLEANUP, step + CLEANUP)
  }, 'step 8 is "Run the acceptance scenarios"'],
  ["A18", "证书清理不带 always", swapping("#{CLEANUP}        if: ${{ always() }}\n", "#{CLEANUP}        if: ${{ success() }}\n"),
   "must run under always()"],
  ["A19", "上传整个工作目录", swapping(UPLOAD_PATH, "          path: ${{ runner.temp }}/sparkle-update-acceptance/\n", at: 1),
   "only the evidence directory may be uploaded"],
  ["A20", "超时改为 240", swapping("    timeout-minutes: 120\n    environment:", "    timeout-minutes: 240\n    environment:"),
   "the acceptance timeout must be 120 minutes"],
  ["A21", "权限放宽", swapping("  contents: read\n", "  contents: read\n  pull-requests: read\n"), "every job must have only contents: read"],
  ["A22", "空 secret 不失败", swapping("            echo \"the update-acceptance environment does not provide both certificate secrets\" >&2\n            exit 1\n",
                                   "            exit 0\n"), "an empty certificate secret must fail"],
  ["A23", "取消进行中的运行", swapping("  cancel-in-progress: false\n", "  cancel-in-progress: true\n"), "cancel none in progress"],

  ["M1", "HEAD 断言放入不可达分支", swapping(ASSERTION, "          if false; then\n  #{ASSERTION}\n          fi"),
   "must stop when HEAD is not TARGET_SHA"],
  ["M2", "删除签名后、场景前的钥匙串清理", ->(text) { cut(text, DELETION, SCENARIOS).last }, 'step 8 is "Run the acceptance scenarios"'],
  ["M3", "候选检出指定其他仓库", swapping(CANDIDATE_CHECKOUT, "#{CANDIDATE_CHECKOUT}          repository: example/fork\n"),
   "must check out only ${{ inputs.target_sha }} of this repository"],
  ["M4", "候选检出启用递归子模块", swapping(CANDIDATE_CHECKOUT, "#{CANDIDATE_CHECKOUT}          submodules: recursive\n"),
   "must check out only ${{ inputs.target_sha }} of this repository"],
  ["M5", "删除 artifact 的 30 天保留期", swapping("          retention-days: 30\n", "", at: 1), "for 30 days"],
  ["M6", "对照：允许上传证据目录中的隐藏文件", swapping(UPLOAD_PATH, "#{UPLOAD_PATH}          include-hidden-files: true\n", at: 1), nil],
  ["M7", "并发组按运行 ID 隔离", swapping("  group: sparkle-update-acceptance-${{ inputs.mode }}\n",
                                      "  group: sparkle-update-acceptance-${{ inputs.mode }}-${{ github.run_id }}\n"),
   "concurrency must allow one run per mode"],
  ["M8", "身份候选检查失败后继续", swapping(REACHABLE, "#{REACHABLE}        continue-on-error: true\n"), "may continue after an error"],
  ["M9", "对照：增加无副作用的合成环境值", swapping("          SIGN_IDENTITY: ${{ steps.certificate.outputs.identity }}\n",
                                          "          SIGN_IDENTITY: ${{ steps.certificate.outputs.identity }}\n          SYNTHETIC_NOTE: harmless\n"), nil],
  ["M10", "上传路径改为候选包目录", swapping(UPLOAD_PATH, "          path: ${{ runner.temp }}/sparkle-update-acceptance/candidates/\n", at: 1),
   "only the evidence directory may be uploaded"],
  ["M11", "证书导入步骤永远跳过", swapping(IMPORT, "#{IMPORT}        if: ${{ false }}\n"), "must not have a condition"],
  ["M12", "身份步骤在可达性检查前成功退出", swapping("          # A fork shares the upstream object store", "          exit 0\n          # A fork shares the upstream object store"),
   "must check reachability from a branch"],
  ["M14", "场景前的钥匙串清理失败后继续", swapping(DELETION, "#{DELETION}        continue-on-error: true\n"), "may continue after an error"],
  ["M15", "场景无条件运行", swapping(SCENARIOS, "#{SCENARIOS}        if: ${{ always() }}\n"), "must not have a condition"],
  ["M16", "批准表移除候选提交行", swapping("            printf '| 候选提交 | `%s` |\\n' \"$TARGET_SHA\"\n", ""), "the approval table must show 候选提交"],

  ["B01", "等待中的运行可被顶替", swapping("  queue: max\n", ""), "keep every pending one"],
  ["B02", "接受带注释标签对象", swapping("git cat-file -t \"$TARGET_SHA\"", "git cat-file -t \"$TARGET_SHA^{commit}\""), "not an annotated tag"],
  ["B03", "身份断言提前成功退出", swapping("          require() {\n", "          exit 0\n          require() {\n"), "the identity job must check the event"],
  ["B04", "场景前的清理在脚本内忽略失败", swapping("          security delete-keychain \"$RUNNER_TEMP/update-acceptance.keychain-db\"\n",
                                      "          security delete-keychain \"$RUNNER_TEMP/update-acceptance.keychain-db\" || true\n          exit 0\n"),
   "could not be deleted must stop the job"],
  ["B05", "PR 查询失败仍继续", swapping("            echo \"If the token was refused, only this job may gain pull-requests: read.\" >&2\n            exit 1\n",
                                    "            pulls=\n"), "a failed pull request query must stop the identity job"],
  ["B06", "场景失败被忽略", swapping("          exec bash scripts/test-sparkle-update-acceptance.sh \"${arguments[@]}\"\n",
                                  "          bash scripts/test-sparkle-update-acceptance.sh \"${arguments[@]}\" || true\n"), "must fail with the script"],
  ["B07", "验收作业缺少授权兜底恢复", lambda { |text|
    from = text.rindex(RESTORE)
    text[0...from] + cut(text[from..], RESTORE, "      - name: Write the acceptance summary\n").last
  }, 'step 11 is "Write the acceptance summary"'],
  ["B08", "授权兜底恢复只在成功时运行", swapping(RESTORE, RESTORE.sub("always()", "success()"), at: 1), "must run under always()"],
  ["B09", "授权兜底恢复不调用脚本", swapping("            bash scripts/test-sparkle-update-acceptance.sh restore --work-dir \"$work\"\n", "            true\n", at: 1),
   "must restore rights a stopped run left open"],
  ["B10", "批准表的候选行填了别的值", swapping("            printf '| 候选提交 | `%s` |\\n' \"$TARGET_SHA\"\n", "            printf '| 候选提交 | `%s` |\\n' \"$RUN_SHA\"\n"),
   "the approval table must show 候选提交"],
  ["B11", "断言读取的不是输入的候选", swapping("          TARGET_SHA: ${{ inputs.target_sha }}\n        run: |\n          set -euo pipefail\n#{ASSERTION}",
                                       "          TARGET_SHA: ${{ github.sha }}\n        run: |\n          set -euo pipefail\n#{ASSERTION}"),
   "must read TARGET_SHA from ${{ inputs.target_sha }}"],
  ["B12", "改写命令查找路径", swapping("    environment: update-acceptance\n", "    environment: update-acceptance\n    env:\n      BASH_ENV: scripts/hook.sh\n"),
   "must not set BASH_ENV"],
  ["B13", "授权兜底恢复排在证书清理之前", lambda { |text|
    step, rest = cut(text, CLEANUP, RESTORE)
    swap(rest, "      - name: Write the acceptance summary\n", "#{step}      - name: Write the acceptance summary\n")
  }, 'step 10 is "Restore authorization rights a stopped run left open"'],
  ["B14", "失败后是否继续由表达式决定", swapping(SCENARIOS, "#{SCENARIOS}        continue-on-error: ${{ inputs.scenario != 'all' }}\n"),
   "may continue after an error"],
  ["B15", "上传动作换成另一个动作", swapping(UPLOAD, "        uses: actions/cache@v4\n", at: 1), "must use actions/upload-artifact@v4"],
  ["B16", "没有证据文件时静默", swapping("          if-no-files-found: warn\n", "          if-no-files-found: ignore\n", at: 1), "must not go unnoticed"],
  ["B17", "证书口令写成裸字符串", swapping("${{ secrets.UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD }}", "secrets.UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD"),
   "must read UPDATE_ACCEPTANCE_CERTIFICATE_PASSWORD from"],
  ["B18", "场景脚本文本内引用证书", swapping("          arguments=(run --work-dir", "          : \"${{ Secrets['UPDATE_ACCEPTANCE_CERTIFICATE'] }}\"\n          arguments=(run --work-dir"),
   "must reach only the import step"],
  ["B19", "上传全部 secret 的 JSON", swapping("          retention-days: 30\n", "          retention-days: 30\n          name: ${{ toJSON( secrets ) }}\n", at: 1),
   "must reach only the import step"],
  ["B20", "验收作业多出输出", swapping("    environment: update-acceptance\n", "    environment: update-acceptance\n    outputs:\n      identity: ${{ steps.certificate.outputs.identity }}\n"),
   "the acceptance job must have no outputs"],
  ["B21", "脚本步骤换成动作", swapping("        run: test \"$(uname -m)\" = arm64\n", "        uses: actions/checkout@v4\n", at: 1), "must run its own text and use no action"],
  ["B22", "两个步骤同用 certificate 作 id", swapping(DELETION, "#{DELETION}        id: certificate\n"),
   "the acceptance job has more than one step with the id certificate"],
  ["B23", "重复的 id 只差大小写", swapping("      - name: Write what the owner checks before approving\n",
                                     "      - name: Write what the owner checks before approving\n        id: Candidate\n"),
   "the identity job has more than one step with the id candidate"],
  ["B24", "运行标题总是显示工作流提交", swapping("inputs.mode == 'acceptance' && inputs.target_sha || github.sha", "github.sha || inputs.target_sha"),
   "run-name must show the mode and"],
  ["B25", "运行标题把两种模式接反", swapping("inputs.mode == 'acceptance' && inputs.target_sha", "inputs.mode == 'rehearsal' && inputs.target_sha"),
   "run-name must show the mode and"],
  ["B26", "artifact 名含斜杠", swapping(UPLOAD_NAME, "          name: sparkle/update-acceptance-${{ inputs.target_sha }}\n"), "the artifact name must be legal"],
  ["B27", "artifact 名取自带斜杠的引用", swapping(UPLOAD_NAME, "          name: sparkle-update-acceptance-${{ github.ref }}\n"), "the artifact name must be legal"],
  ["B28", "场景选项拼错", swapping("          - authorization\n", "          - authorisation\n"), "exactly the script's scenarios"],
  ["B29", "场景选项缺一个", swapping("          - schema\n", ""), "exactly the script's scenarios"],
  ["B33", "artifact 名只有空白", swapping(UPLOAD_NAME, "          name: '   '\n"), "the artifact name must be legal"],
  ["B30", "对照：改运行标题的固定文字", swapping('run-name: "Sparkle ', 'run-name: "Sparkle update '), nil],
  ["B31", "对照：artifact 名加运行编号", swapping(UPLOAD_NAME, UPLOAD_NAME.sub("${{ github.run_attempt }}", "${{ github.run_id }}-${{ github.run_attempt }}")), nil],
  ["B32", "对照：调换场景选项的次序", swapping("          - schema\n          - a7\n", "          - a7\n          - schema\n"), nil],

  ["W03", "对照：显式写出 continue-on-error: false", swapping(REACHABLE, "#{REACHABLE}        continue-on-error: false\n"), nil],
  ["W09", "对照：不打印 Xcode 版本", swapping("          xcodebuild -version\n", "          true\n", at: 1), nil],
  ["W10", "身份步骤的 id 改名", swapping("        id: candidate\n", "        id: candidate_commit\n"), "must have the id candidate"],
  ["W11", "证书步骤的 id 改名", swapping("        id: certificate\n", "        id: signing\n"), "must have the id certificate"],
  ["W12", "对照：验收开启 Go 缓存", swapping("          cache: false\n", "          cache: true\n"), nil],
  ["W13", "作业级环境用动态索引读证书", swapping("    environment: update-acceptance\n",
                                       "    environment: update-acceptance\n    env:\n      EXTRA: ${{ secrets[format('UPDATE_{0}', 'ACCEPTANCE_CERTIFICATE')] }}\n"),
   "found at jobs.acceptance.env.EXTRA"],
  ["W14", "导入之前用大小写变体读证书", swapping("        run: test \"$(uname -m)\" = arm64\n",
                                        "        env:\n          EXTRA: ${{ SECRETS.update_acceptance_certificate }}\n        run: test \"$(uname -m)\" = arm64\n", at: 1),
   "found at jobs.acceptance.steps.2.env.EXTRA"],
  ["W15", "候选分支输出接到 PR 列表", swapping("      branches: ${{ steps.candidate.outputs.branches }}\n", "      branches: ${{ steps.candidate.outputs.pulls }}\n"),
   "exactly the outputs branches from steps.candidate.outputs.branches"],
  ["W18", "对照：没有证据文件时报错", swapping("          if-no-files-found: warn\n", "          if-no-files-found: error\n", at: 1), nil],
  ["W19", "上传动作换成空操作", ->(text) { "#{text[0...text.rindex(UPLOAD)]}        run: 'true'\n" }, "must use actions/upload-artifact@v4"],
  ["W21", "对照：演练超时改为 240", swapping("    timeout-minutes: 120\n    steps:\n", "    timeout-minutes: 240\n    steps:\n"), nil],
  ["W22", "演练断言的提交写成裸字符串", swapping("          EXPECTED_SHA: ${{ github.sha }}\n", "          EXPECTED_SHA: github.sha\n"),
   "must read EXPECTED_SHA from ${{ github.sha }}"],
  ["W23", "批准表的运行提交写成裸字符串", swapping("          RUN_SHA: ${{ github.sha }}\n", "          RUN_SHA: github.sha\n"),
   "must read RUN_SHA from ${{ github.sha }}"],
].freeze

def verdict(mutation)
  id, title, edit, expected = mutation
  Tempfile.create(["mutant-#{id}-", ".yml"]) do |file|
    file.write(edit.call(SOURCE))
    file.close
    problems = SparkleAcceptanceWorkflowCheck.new(file.path).run.uniq
    match = expected && problems.find { |problem| problem.include?(expected) }
    correct = expected ? !match.nil? : problems.empty?
    shown = match || problems.first || "accepted"
    [correct, "#{correct ? 'ok  ' : 'FAIL'} #{id.ljust(3)} #{title} — #{expected ? '拒绝' : '接受'}：#{shown}"]
  end
rescue StandardError => error
  [false, "FAIL #{id.ljust(3)} #{title} — #{error.class}: #{error.message}"]
end

selected = ARGV.empty? ? MUTATIONS : MUTATIONS.select { |mutation| ARGV.include?(mutation.first) }
abort "unknown mutation id" if selected.empty? || (!ARGV.empty? && selected.length != ARGV.uniq.length)
# Without this control a check that rejects everything would look perfect.
original = SparkleAcceptanceWorkflowCheck.new(SparkleAcceptanceWorkflowCheck::DEFAULT).run
abort "FAIL the unmodified workflow is rejected: #{original.first}" unless original.empty?

results = {}
pending = Queue.new
selected.each { |mutation| pending << mutation }
# Each one waits mostly for the short processes it starts.
Array.new([Etc.nprocessors / 2, 4].max) do
  Thread.new do
    until pending.empty?
      mutation = begin
        pending.pop(true)
      rescue ThreadError
        break
      end
      results[mutation.first] = verdict(mutation)
    end
  end
end.each(&:join)
selected.each { |mutation| puts results.fetch(mutation.first).last }
failed = results.values.count { |correct, _| !correct }
abort "#{failed} of #{selected.length} mutations were not judged as expected" unless failed.zero?
puts "ok - #{selected.count(&:last)} mutations rejected, #{selected.count { |mutation| mutation.last.nil? }} controls accepted"
