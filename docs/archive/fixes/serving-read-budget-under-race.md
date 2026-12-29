---
status: historical
created: 2026-12-23
retired: 2026-12-23
---

# 缺陷：Antigravity Serving 测试在高负载下出现代际校验超时

v0.11.0，Lane A。基线为 `24b081e1ee789595abe661b077a5c3151a28bf27`。

## 现象

本机高负载并启用 Go race 检测时，`internal/desktop` 的 `TestAntigravityProofServing…` 用例在首次代际读取收到 `context deadline exceeded`。先前的基线与候选四组对照在启用 race 时观察到首次读取耗时 193–222 ms。

## 根因

`internal/store/serving_generation.go` 为启动和快照发布的代际校验设置 200 ms 预算。该预算覆盖准备连接和查询身份。缓存回读的两次身份观察共用同一预算。Antigravity 夹具使用真实 SQLite，原先继承生产预算，主机调度和 race 插桩开销因此能使兼容性断言在取得代际之前失败。

缓存回读超时后，桌面服务尝试只从已提交的今日数据启动。发布准备阶段的代际读取失败会结束本轮发布。部分发布无法确认旧快照身份时，返回本轮部分结果并保留已有文件。

## 修复边界

通过调用上下文为启动身份读取注入预算。Antigravity 证明夹具显式使用 1 分钟，继续读取真实 SQLite。各测试请求独立设置预算。生产默认仍为 200 ms，调用方更早的期限与取消仍优先。部分发布测试通过虚拟时钟触发旧快照回读的超时。

## 验证

`TestServingGenerationReaderBudgetOverride` 断言默认读取器的实际期限为 200 ms。在同一虚拟时钟上推进 300 ms 后，默认读取器返回 `context deadline exceeded`，注入 1 秒预算的读取器成功查询真实夹具。测试还占用核心库身份池的唯一连接，确认 `ReadServingGeneration` 已经开始等待。推进 300 ms 虚拟时间再归还连接后，该入口也成功读回同一代际。

Go 验证使用 Go 1.27.5 和 macOS，临时 HOME、状态目录及系统 PATH。候选代码的 Git blob 如下。

| 文件 | Blob |
| --- | --- |
| `internal/store/serving_generation.go` | `0afc1a15634380845ff133aa178d17cbb88ca66d` |
| `internal/store/serving_generation_test.go` | `8392d6ab46beceea507573546c2abd2629ff1a50` |
| `internal/desktop/antigravity_proof_serving_test.go` | `ba21aa5f0b2a9b1ee929519b6ffdf0cd85a185c9` |

- 通过 Go overlay 固定基线源码后运行 `scripts/run-go-test.sh -race ./internal/desktop -run 'TestAntigravityProofServing'`。10 个顶层用例中有 6 个在发布 schema 40 快照时返回 `context deadline exceeded`，其余 4 个通过。起始负载为 `817.45 677.54 435.20`，包耗时 241.179 秒。
- 初次开发候选执行 `scripts/run-go-test.sh ./internal/store ./internal/desktop -p 1`，两个包均通过，分别耗时 118.503 秒和 90.513 秒。
- 使用 Go overlay 将默认值改为 250 ms。定向回归以测试失败退出，报 `default identity budget = 250ms, want 200ms`。
- 使用 Go overlay 使注入入口忽略传入预算。定向回归以测试失败退出，报 `injected budget did not permit the slow read` 和 `context deadline exceeded`。

初次开发候选连续三次执行 `scripts/run-go-test.sh -race ./internal/desktop -run 'TestAntigravityProofServing'`。负载来自每次起止时的 `uptime`。

| 次数 | 起始负载 | 结束负载 | 结果 |
| --- | --- | --- | --- |
| 1 | 251.13 454.27 423.31 | 749.07 496.88 438.48 | 10 个用例通过，384.252 秒 |
| 2 | 749.07 496.88 438.48 | 509.48 922.68 716.08 | 10 个用例通过，522.122 秒 |
| 3 | 509.48 922.68 716.08 | 276.47 467.82 568.91 | 10 个用例通过，400.081 秒 |

针对 `SRB-R1-F1`，先用 Go overlay 让 `ReadServingGeneration` 固定使用 200 ms。原回归仍通过。补足断言后，同一 overlay 触发 `--- FAIL: TestServingGenerationReaderBudgetOverride (0.26s)`，一次性读取返回 `context deadline exceeded`。默认值改为 250 ms 和注入入口忽略预算这两项变异仍触发同一测试的断言失败。

| 本轮命令 | 结果 | 起始负载 | 结束负载 |
| --- | --- | --- | --- |
| `scripts/run-go-test.sh ./internal/store -run 'ServingGeneration'` | 10 个用例通过，10.168 秒 | — | — |
| `scripts/run-go-test.sh ./internal/desktop -run 'TestAntigravityProofServing'` | 含子测试 56 项通过，14.049 秒 | — | — |
| `scripts/run-go-test.sh -race ./internal/desktop -run 'TestAntigravityProofServing'` | 含子测试 56 项通过，205.955 秒 | 191.53 235.68 339.55 | 64.56 158.42 284.38 |

## 范围外

生产超时策略、SQLite 忙等待、快照降级和真实安装的界面验收均在本次范围之外。源码显示生产回读同样受该预算约束。本次隔离测试未观察真实安装的界面失败。

## Review — Round 1

2026-12-23。独立冷评审者，只读；Antigravity 上的 `gemini-4-neon`，medium 档。作者为 Codex `gpt-6.2-sol`（high）。分支 `t3/serving-read-budget-race-test`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。开始与结束指纹均为 `ca952bf350471baf3a260b3002026f69737d9f5f`（`git diff HEAD | git hash-object --stdin`）。

### 方法与验证结果

阅读候选 diff 与四个文件，全仓检索相关符号的调用方，核对 `internal/desktop/serving_cache.go` 的生产调用与降级逻辑，并经 `scripts/run-go-test.sh` 执行定向测试与隔离副本变异。

| 命令 | 结果 | 起始负载 | 结束负载 |
| --- | --- | --- | --- |
| `git diff --check` | 通过 | — | — |
| `scripts/run-go-test.sh -v ./internal/store -run 'ServingGeneration'` | 10/10 通过 | `203.32 326.04 476.98` | `206.97 322.90 474.11` |
| `scripts/run-go-test.sh -v ./internal/desktop -run 'TestAntigravityProofServing'` | 10 个顶层用例、含子测试 56 项全部通过 | `206.97 322.90 474.11` | `201.12 313.91 467.36` |
| `scripts/run-go-test.sh -race -v ./internal/desktop -run 'TestAntigravityProofServing'` | 56/56 通过，无数据竞争，307.186 秒 | `213.38 299.36 453.98` | `200.05 241.88 379.87` |

### 逐项判断

1. **生产行为不变：通过。** 默认预算 `servingIdentityBudget` 仍为 200 ms。`WithServingIdentityBudget` 只有两处测试调用方，生产代码、环境变量与配置均无法改变预算。`internal/desktop/serving_cache.go` 未改动，降级路径保持原样；调用方更早的期限与取消仍优先。
2. **注入方式干净：通过。** 上下文键为包内未导出类型，预算随请求上下文传递，无全局可变状态。
3. **原有断言保留：通过。** `antigravity_proof_serving_test.go` 仅把相关用例的上下文换成带 1 分钟预算的上下文；`TestAntigravityProofServingUncertainPredecessor` 改用虚拟时钟精确触发读取器超时，原有断言全部执行。
4. **新回归测试：部分通过。** 确定性地证明了 `OpenServingGenerationReader` 的默认预算为 200 ms 以及注入后慢读取成功，但未覆盖 `ReadServingGeneration`，见 `SRB-R1-F1`。
5. **修复记录如实：通过。** 三个 blob 哈希与工作树一致。源码显示生产路径（`internal/desktop/serving_cache.go:227,269,403`）共用同一 200 ms 预算，真实环境下建连加身份查询超过 200 ms 时同样会进入降级或结束本轮发布；记录的「范围外」已如实陈述。
6. **范围：通过。** 只有四个文件。

### 发现

- **SRB-R1-F1（P3）** `internal/store/serving_generation.go:237-239`、`internal/store/serving_generation_test.go:257-290`。本次同时修改了 `OpenServingGenerationReader` 与 `ReadServingGeneration` 两个入口读取注入预算，而原缺陷的失败经过 `prepareServingSnapshot` → `ReadServingGeneration`。新回归只验证前者；把 `ReadServingGeneration` 改回硬编码预算后回归仍通过。建议让 `ReadServingGeneration` 委托 `OpenServingGenerationReader`，或补一条 `ReadServingGeneration` 遵守注入预算的确定性断言。

### 变异

| 编号 | 变异 | 结果 |
| --- | --- | --- |
| M1 | 默认值改为 250 ms | 击杀：`--- FAIL: TestServingGenerationReaderBudgetOverride` |
| M2 | 注入入口忽略传入预算 | 击杀：`--- FAIL: TestServingGenerationReaderBudgetOverride` |
| M3 | `ReadServingGeneration` 改回硬编码预算 | 存活，对应 `SRB-R1-F1` |
| M4 | 夹具虚拟时钟推进量改为预算减 1 ms | 击杀：`--- FAIL: TestAntigravityProofServingUncertainPredecessor`（`session_failure`、`today_only`） |

评分 8.5/10。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Review — Round 2

2026-12-23。独立冷复评者，只读；Claude Code 上的 `claude-opus-5-6`，medium 档。作者为 Codex `gpt-6.2-sol`，第 1 轮评审者为 Antigravity 上的 `gemini-4-neon`。分支 `t3/serving-read-budget-race-test`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。开始与结束指纹均为 `c2a3916c361bab494f258a5d1269a054c1516fc2`（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。

### 范围与方法

本轮只判三件事：`SRB-R1-F1` 是否关闭、本轮测试改动是否引入问题、修复记录是否与代码一致。方法是阅读候选 diff、`internal/store/serving_generation.go` 与 `internal/store/read_pool.go` 的等待路径，运行定向测试，并用 Go overlay 做变异，工作树未改动。

### 验证结果

| 命令 | 结果 | 起始负载 | 结束负载 |
| --- | --- | --- | --- |
| `git diff --check` | 通过 | — | — |
| `scripts/run-go-test.sh ./internal/store -run 'ServingGeneration'` | 执行 10，通过 10 | `135.76 131.47 247.48` | `156.84 136.41 247.22` |
| `scripts/run-go-test.sh ./internal/store -run '^TestServingGenerationReaderBudgetOverride$' -count=20` | 执行 20，通过 20 | `156.84 136.41 247.22` | `238.87 156.05 251.66` |
| `scripts/run-go-test.sh ./internal/desktop -run 'TestAntigravityProofServing'` | 含子测试执行 56，通过 56 | `299.75 175.93 256.61` | `283.30 181.99 256.45` |

以上均无失败、无跳过。本轮按范围未运行 `-race`；带 `-race` 的结果来自作者（修复后一遍 56/56）与第 1 轮评审者（一遍 56/56）。

### 逐项判断

1. **`SRB-R1-F1`：关闭。** 把 `ReadServingGeneration` 改回硬编码 `servingIdentityBudget` 后，`TestServingGenerationReaderBudgetOverride` 在针对该入口的新断言处失败（见 M1）。预算期限和 300 ms 推进都走 `synctest` 的虚拟时钟，机器负载不会消耗预算。身份池上限为一个连接，测试先占住它，`synctest.Wait()` 返回后再检查 `WaitCount` 已增加，因此推进时间之前读取已经在排队。200 ms 期限在推进途中必然到期；1 秒期限在归还连接时还剩 700 ms 虚拟时间。`holdIdentityConnection` 通过 `t.Cleanup` 归还连接。
2. **本轮测试改动：通过。** 默认期限为 200 ms、默认读取器超时、注入预算后慢读取成功这三项断言仍然有效。新断言还要求 `ReadServingGeneration` 与慢读取器读到同一代际。生产文件 `internal/store/serving_generation.go` 的 blob 仍为 `0afc1a15634380845ff133aa178d17cbb88ca66d`，与第 1 轮评审时相同。
3. **修复记录：通过。** 「验证」节的三个 blob 哈希与工作树一致，对新断言的描述与代码一致。「Review — Round 1」节未被改动。

### 新发现

无。

### 变异

| 编号 | 变异 | 结果 |
| --- | --- | --- |
| M1 | `ReadServingGeneration` 改回硬编码预算 | 击杀：`--- FAIL: TestServingGenerationReaderBudgetOverride`，`serving_generation_test.go:308`，`injected budget did not permit ReadServingGeneration after 300ms` |
| M2 | 默认值改为 250 ms | 击杀：`--- FAIL: TestServingGenerationReaderBudgetOverride`，`serving_generation_test.go:269`，`default identity budget = 250ms, want 200ms` |
| M3 | `OpenServingGenerationReader` 改回硬编码预算 | 击杀：`--- FAIL: TestServingGenerationReaderBudgetOverride`，`serving_generation_test.go:287`，`injected budget did not permit the slow read` |

评分 9.5/10。

Verdict: PASS
Completion gate: VERIFIED
