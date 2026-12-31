---
status: historical
created: 2026-12-30
retired: 2026-12-30
---

# 缺陷：托管 macOS 上 make test 在单包运行 10 分钟时超时

## 现象

通道 A，Beads `ad-fix-make-test-timeout`。在 `.github/workflows/ci.yml` 的
`go_checks` 作业（`macos-26`）中运行 `make test`，同一份 Go 代码有时通过，
有时触发 `panic: test timed out after 10m0s`。

| 托管运行 | 分支与提交 | 结果 |
| --- | --- | --- |
| 52800853584 | `t3/helper-resident-service-design`，`547fc0b6` | `cmd/agentdeck` 573.808s、`internal/scanruntime` 518.068s、`internal/usage` 360.060s，均通过 |
| 52828835148 | 同分支，`2ef69a1e`，仅改 CI 脚本 | `cmd/agentdeck` 在 600.102s 超时 |
| 52819909901 | `t3/opencode-usage-design`，`57e97bb7` | `cmd/agentdeck` 和 `internal/scanruntime` 均在 10 分钟超时 |

## 根因

在基线 `ff1106a58c1d03f15dbf02ea1623112fc6ae5737` 执行 `make -n test`，
命令以 `scripts/run-go-test.sh ./...` 结尾。脚本也未指定超时，Go 对每个包
使用默认的 600 秒上限。最长成功样本只剩 26.192 秒余量，托管环境的耗时波动
就足以触发整包超时。现有日志没有指向某个固定用例挂死。

## 修复边界

- `Makefile` 以 `GO_TEST_TIMEOUT ?= 20m` 设置普通全量测试的每包上限，
  通过 `-timeout=$(GO_TEST_TIMEOUT)` 传递。1200 秒约为最长成功样本的
  2.09 倍，留出约 626 秒余量，同时限制真正卡住的包的运行时间。
- `verify`、`release-verify` 及各自的 `-without-race` 目标复用 `test`，
  覆盖发布预检。直接无参数运行脚本或只传 `./...` 时也采用 20 分钟。
  其余参数组合原样转发，保留显式超时、定向测试及 race 分片行为。
- 不改变产品代码、用例内容、并发度、race 超时或工作流结构。

## 验证

先加入回归测试，在旧实现上用以下命令复现。第一条的默认值和覆盖值断言均失败
（退出码 1），第二条报告全量调用缺少默认超时（退出码 2）。

```sh
python3 -m unittest discover -s scripts/ci -p docs_tools_test.py -k test_make_test_sets_overridable_package_timeout
make check-go-test-runner
```

修复后，`make -n test` 展开为 `scripts/run-go-test.sh -timeout=20m ./...`
（省略环境变量）。Python 测试同时检查 `GO_TEST_TIMEOUT=25m` 的覆盖效果。
`make check-go-test-runner` 使用模拟 Go 命令检查两种直接全量调用。

## Review — Round 1

2026-12-30。冷上下文独立评审，只读。评审者为 Codex（主账号）`gpt-6.2-sol`，high 档。作者为 Codex（codex-plus 账号）`gpt-6.3-astra`，medium 档。按项目约定，两个账号视为不同 harness。

评审对象为 Beads `ad-fix-make-test-timeout` 在分支 `fix/make-test-timeout` 上的未提交候选。评审前后 HEAD 均为 `ff1106a58c1d03f15dbf02ea1623112fc6ae5737`，已跟踪文件的差异指纹（`git diff HEAD | git hash-object --stdin`）均为 `9eaff46cee669b006aaf0cda3473b295dd8088de`，本记录当时的 blob 为 `655fb93dbda659ba779eccaf09f144a93d1c5f0e`。差异含 `Makefile`、`scripts/run-go-test.sh`、`scripts/ci/docs_tools_test.py`、`scripts/test-run-go-test.sh` 与本记录。

📊 综合评分：95/100

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 已验证行为

普通全量测试应用每包 20 分钟。`GO_TEST_TIMEOUT=25m` 只传一次。模拟调用保留显式覆盖、定向测试和 race 参数。CI 的 `go_checks` 与发布预检经 `make test` 的调用链得到新超时。

### 发现与处置

- `MTT-R5-01-F1`（P3）：变异让包装器向已有显式超时的调用追加默认超时，包装器自测和 Make 干运行断言均退出 0，模拟调用实际记录 `-timeout=25m ./... -timeout=20m`。处置为补一条显式超时的精确参数断言。

### 评审者的验证

`make -n test`、两类聚合入口的干运行、`make check-go-test-runner`、发布工作流静态检查、脚本语法和 `git diff --check HEAD` 均退出 0。CI 路径与文档相关的 34 项 Python 测试通过。四项变异（删除 Make 的超时参数、Make 默认值改 19m、包装器默认值改 19m、给所有非默认调用前置 20m）分别以 1、1、2、2 触发断言，第五项（给已有显式超时的调用追加 20m）退出 0。追加本节前 `python3 scripts/check-docs.py` 退出 1，唯一诊断为本记录缺少可解析的评审轮次。

### 未验证事项

未执行产品全量 Go 测试、全量 race、托管复跑、发布预检或原生 App 构建。

## Review — Round 2

2026-12-30。同一评审线程的独立只读复评，评审者与作者同首轮。

评审对象为修复第 1 轮后的未提交候选。评审前后 HEAD 均为 `ff1106a58c1d03f15dbf02ea1623112fc6ae5737`，差异指纹均为 `da4f8a7eed6eae4df010aefec5de608a54e2e15c`，本记录 blob 未变。相对首轮只改了 `scripts/test-run-go-test.sh`，评审者在隔离副本里只换回首轮的自测内容后，差异准确回到首轮指纹。

📊 综合评分：100/100

Verdict: PASS

Completion gate: VERIFIED

### 发现关闭判定

- `MTT-R5-01-F1` closed：新增以 NUL 分隔的实参记录和精确字节比较，覆盖显式 `-timeout=25m ./...`、带显式超时的 race 组合和含空格的 `-run` 选择器，比较参数数量、边界、顺序和单次调用。同一份变异在首轮自测上退出 0，在新自测上由 `scripts/test-run-go-test.sh` 的精确参数断言捕获，`make check-go-test-runner` 退出 2 并报告 `runner changed arguments for -timeout=25m ./...`。

无新增发现。

### 评审者的验证

`make -n test` 仍展开为 `scripts/run-go-test.sh -timeout=20m ./...`。`make check-go-test-runner`、`bash -n scripts/test-run-go-test.sh` 和 `git diff --check HEAD` 均退出 0。`python3 -m unittest discover -s scripts/ci -p '*_test.py'` 153 项通过。五项变异分别以 1、1、2、2、2 触发断言。

### 未验证事项

未执行产品全量 Go 测试、全量 race、托管复跑、发布预检或原生 App 构建。本修复不改 Go 代码与用例；新超时在托管 macOS 上的效果由本修复 PR 的 `go_checks` 证实。

### 证据收口

复评通过后，候选原样提交为 `8ba8e2cc83d2aaf7034472a8e0737b7c4314b850`，四个代码文件与复评时逐字节一致，该提交相对候选只多出两轮评审记录。本修复不改 Go 代码与用例，判据为评审与 L2 两项；L2 取评审者在第 2 轮候选上执行的检查：`make -n test` 的展开结果、`make check-go-test-runner`、`scripts/ci` 的 153 项 Python 测试、脚本语法与空白检查，以及五项变异。产品全量 Go 测试未在本机执行，新超时在托管 macOS 上的效果由本修复 PR 的 `go_checks` 证实。

完成证据记在 CEv1 工作单元 `fix:make-test-timeout` 下，内容状态为提交 `8ba8e2cc` 上四个代码文件与本记录的树哈希，评审与 L2 两项判据各有一条通过证据，门禁查询结果为 VERIFIED。本记录随修复在同一 PR 中归档。

## Review — Round 3

2026-12-30。同一评审线程的独立只读复评，评审者与作者同首轮。

第 2 轮通过的候选提交为 `8ba8e2cc83d2aaf7034472a8e0737b7c4314b850`，本记录在 `91c6f22718a233e2905102d418d9fa13495974fb` 归档，随后开出修复 PR。PR 的 `documentation` 作业在 Linux 上经 `make check-ci-docs-tools` 运行 `scripts/ci` 的 Python 测试时失败：`test_make_test_sets_overridable_package_timeout` 的两个子用例取到的末三词是 `Leaving directory <路径>`。该用例由外层 make 启动，内层 `make -n test` 多打印了目录提示行；作者与评审者此前都是直接用 Python 运行，没有经过外层 make。

评审对象为 HEAD `91c6f227` 上的未提交候选，差异指纹 `be6afd94a0369219016efc977a8f93e0f95cf653`，只改 `scripts/ci/docs_tools_test.py`：从输出中筛出含包装器名的行再做断言。

📊 综合评分：95/100

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 发现与处置

- `MTT-R5-02-F1`（P3）：若 `test` 配方只打印预期命令、实际另执行一条不带显式超时的 `go test`，新断言仍通过。处置为让断言钉住配方的全部命令行。

### 评审者的验证

外层 make 的目录输出误报已修复。`scripts/ci` 的 153 项与 Hook 的 93 项 Python 测试通过。删除超时参数和修改默认值的变异在直接运行与外层 make 两条路径下均被断言拦截。实现文件与归档记录相对 `91c6f227` 未变。

### 未验证事项

未在 Linux 上独立复跑，未执行托管 CI、产品全量 Go 测试或全量 race。

## Review — Round 4

2026-12-30。同一评审线程的独立只读复评，评审者与作者同首轮。

评审对象为 HEAD `91c6f227` 上的未提交候选，差异指纹 `271e82fab18f8df7fae4a8ebda5c8ef29fae4208`，仍只改 `scripts/ci/docs_tools_test.py`：去掉 make 自己的目录提示行后，断言 `make -n test` 恰好输出一条命令，并精确校验整条配方及其参数。

📊 综合评分：100/100

Verdict: PASS

Completion gate: VERIFIED

### 发现关闭判定

- `MTT-R5-02-F1` closed：“打印预期命令后执行无超时 Go 测试”的变异在直接运行与外层 make 两条路径下均触发断言。删除超时、修改默认值和丢失覆盖值的变异也被拦截。

无新增发现。

### 评审者的验证

`scripts/ci` 的 153 项与 Hook 的 93 项 Python 测试通过。实现文件与归档记录相对 `91c6f227` 未变，候选起止指纹一致。

### 未验证事项

未在 Linux 上独立复跑，未执行托管 CI、产品全量 Go 测试或全量 race。Linux 上的结果由修复 PR 的 `documentation` 作业证实。

### 证据收口

复评通过后，候选原样提交为 `2f64efd6514580ce9f2fbebad217cce5d389f031`，`scripts/ci/docs_tools_test.py` 与复评时逐字节一致，其余三个代码文件自 `8ba8e2cc` 起未变，该提交另含第 3、4 轮评审记录。第 2 轮“证据收口”一节记录的是 `8ba8e2cc` 上的状态，本节取代它作为当前状态。

完成证据仍记在 CEv1 工作单元 `fix:make-test-timeout` 下，新增内容状态为提交 `2f64efd6` 上四个代码文件与本记录的树哈希，评审与 L2 两项判据在该状态上各有一条通过证据，门禁查询结果为 VERIFIED。
