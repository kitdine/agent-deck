---
status: active
topic: versioned-client-adapters
subject: suite-regressions
---

# 整包回归修复评审

Beads `ad-bug-adapters-suite-regressions`。任务 3、4、5 的任务级评审只跑了定向选择器，事后整包运行发现分支上 12 个顶层用例稳定失败。本记录评审其修复。

## Round 1 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 7/10。12 项加额外 1 项夹具问题的修复判断都有契约依据，六个受影响的包全部通过。但恢复 Antigravity 原生冲突计数时引入两项问题，另有一个改写后的用例失去了对会话索引刷新的保护。
- 评审者：独立冷评审，只读；OpenCode `openai/gpt-6.2-sol` high。修复者为 Codex `gpt-6.3-astra` medium。
- 候选：`t3/versioned-client-adapters-suite-repair`，HEAD `d76a3fb766b2d2e84862ae54e3ce56e35312e4de`，13 个未提交文件，+114/−66。指纹开始与结束均为 `fa670fc8b4fb351c131d6c843213dfbfbe6b4a96`。
- 方法：逐个对照不撤回规则、遥测替代判据、任务 3–5 与 CLI 计数契约判断每处被改的期望；整包运行六个包；overlay 变异与独立探针。
- 未覆盖：全仓、race、带 `agentdeck_acceptance` 标签的用例；真实语料中各情形的发生频率。

### 发现

#### VCA-SR-R1-F1 · P1 · 已读的 Antigravity 步骤冲突被标成读取失败，无变化也会重读

- 位置：`internal/usage/usage.go` 的原生冲突计数与 `internal/usage/source_pipeline.go` 用合计值触发 `source_unreadable` 并登记重放之处。
- 复现：已计步骤 1 为 11；重写日志让步骤 1 报 22 并加入独立步骤 3。首轮 `native_conflicts=1`、`imported=1`、游标推进，但标记需要重放；不改文件再扫，仍返回 `native_conflicts=1` 和读取错误。换回 HEAD 的 `usage.go` 后次轮无重报。
- 条文：任务 5 与架构要求语义待核保留旧量、提交游标、覆盖为 `partial`，不进入来源失败词表、不自动重试。
- 真实触发可能性：正常使用。客户端契约明载，从滚动副日志补齐的步骤后来可在主日志以不同时间、模型或计数出现。触发后每轮扫描都重读该来源，watch 持续把该域视为待扫描。
- 修正要求：保留原生冲突计数；只有捕获阶段的实质读失败进入来源失败与重试路径。已存步骤冲突保留逐项证据、独立步骤和已读游标，并覆盖无变化二扫。

#### VCA-SR-R1-F2 · P2 · 同一步骤在单轮内按日志行重复计数

- 位置：`internal/usage/usage.go` 对每个被拒绝事件递增 `native_conflicts` 之处。
- 复现：让同一个冲突步骤以相同内容出现在两个偏移，再加一个独立步骤。实测 `native_conflicts=2`，应为 1。
- 条文：CLI 契约规定副本证据冲突按来源计，已存调用冲突按步骤计；原生日志契约规定步骤键与偏移无关，并允许重复步骤。
- 真实触发可能性：契约允许的重复记录加一次证据分歧即可触发，未测真实发生频率。后果是上报的冲突数偏大，不影响用量。
- 修正要求：单轮计数按稳定步骤键去重，仍保留对各候选偏移的拒绝和待核证据。

#### VCA-SR-R1-F3 · P2 · 冲突导入用例不再验证会话索引确实刷新

- 位置：`cmd/agentdeck/telemetry_test.go` 的 `TestTelemetryImportRetractionReachesTheSessionIndex`。
- 复现：把导入路径的会话刷新改为不刷新，现有用例仍通过。独立探针让核心库保留已计贡献而索引缺一条投影：候选可恢复一条，关闭刷新后仍为零。
- 真实触发可能性：产品当前行为正确，是回归保护缺口。核心提交与索引投影分开，一次中断即可留下欠投影。
- 修正要求：更名以表达冲突后保留，并覆盖导入后核心贡献与索引收敛，直接核对对应的 `otel:` 索引行。

### 逐项判断

| 用例或改动 | 判断 |
| --- | --- |
| `TestLateRolloutRevokesCodexMaintenance` | 合理，保护增强。旧夹具用不同金额且绕过结算事务，不能证明接管 |
| `TestCodexSessionTreeTelemetryOwnershipPreservesScope` | 合理 |
| `TestIntegratedAcceptanceIncrementalEqualsFullRebuild` | 合理。旧值隐含用 77 替换已计的 1010；新值 `1582−1010+1010+22=1604` |
| `TestTelemetryImportRetractionReachesTheSessionIndex` | 期望方向正确，保护不足，见 F3 |
| `TestRoundsBackfillRequestFactsOnce` | 合理，无双计。事件更新与 Codex 来源重放单位不同 |
| `TestCodexSessionTreePrivacy` | 合理。`100+50+7+30+100=287`，隐私断言原样保留 |
| `TestServingSettledUpdatePlansOnceAndMatchesOrdinaryOracle` | 合理，对照仍独立有效 |
| 四个身份夹具与 schema 降级夹具 | 合理，只补列补表，断言不变 |
| 三项 Antigravity 用量用例 | 计数有依据；把语义待核绑定到读取错误不合任务 5，见 F1、F2 |
| `usage.go` | 捕获冲突的判断时机正确；合计值被用于调度重试、已存步骤按出现次数计数，见 F1、F2 |

Codex 同响应金额不一致的路径仍有覆盖：先计的一方保留，后到的一方待核，由 `TestSourceRowTelemetrySameResponseWithDifferentVectorOrDateStaysPending` 保护。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh`，按顶层用例计数。

| 包 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/sessionorigin/` | 82 | 0 | 0 |
| `./internal/scanruntime/` | 136 | 0 | 1 |
| `./internal/usage/` | 530 | 0 | 0 |
| `./internal/store/` | 243 | 0 | 3 |
| `./internal/session/` | 245 | 0 | 0 |
| `./cmd/agentdeck/` | 645 | 0 | 5 |

`make vet`、`git diff --check` 通过。评审者主动排除了一个在测试内构建 acceptance 标签二进制的用例。

### 变异

六项变异中五项被正式用例击杀（去掉已存步骤计数、已存步骤走捕获失败分支、去掉来源级 `replaced`、改写时撤回旧用量、拒绝等额接管），均有 `--- FAIL` 且正常编译。关闭冲突导入时的索引刷新在现有用例下存活，由独立探针检出，见 F3。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审信息

- 结论：PASS，综合评分 9/10。Round 1 三项全部关闭，无新发现。
- 评审者：独立冷复评，只读；Claude `claude-opus-5-6` medium。修复者为 Codex `gpt-6.3-astra`。
- 候选：`t3/versioned-client-adapters-suite-repair`，HEAD `d76a3fb766b2d2e84862ae54e3ce56e35312e4de`，17 个未提交文件。指纹开始与结束均为 `a4ec95b9b1e00f4b1dd326790fc53fdc2ef21671`。
- 未覆盖：全仓、race、带 `agentdeck_acceptance` 标签的用例；真实语料中的发生频率。

### 关闭判断

- **VCA-SR-R1-F1 · closed**。副本读取冲突与已存步骤冲突已分开。复现原场景：首轮计 1、独立步骤入账、游标推进、无来源错误；未变化的后续轮不重读、不计数，待核保留。副本冲突仍按来源计数、报错、重试且不推进游标。待核由 `usage diagnose` 和 `--no-scan` 报表显示；默认扫描报表不显示，符合现有契约。
- **VCA-SR-R1-F2 · closed**。单轮按稳定步骤键去重，各偏移的拒绝与待核证据都保留。待核替换限定相同偏移，只影响 Antigravity，为保留多偏移证据所必需。
- **VCA-SR-R1-F3 · closed**。用例先移除 `otel:` 投影再导入冲突记录，直接核对索引恢复与核心贡献；关闭刷新即失败。
- `TestAntigravitySettledServingSharesNativeFailures` 的改写符合任务 5。跨域保护完整保留，serving 与普通路径各跑一遍，语义待核在两条路径均有断言。

### 范围外观察

- O1：日志改写、冲突偏移移动且末行未写完三者同时成立时，旧偏移的待核证据会残留，只使诊断计数偏大，下一次完整重读清除。主控处置：多重条件叠加且不影响用量，不修，关闭。
- O2：没有用例断言副本冲突时游标不推进，对应变异存活；探针确认产品行为正确。主控处置：在任务 10 中给 `TestAntigravityACPUsageCountsEachStepOnce` 补游标断言，载体为任务 10 的 Beads 评论。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh`，按顶层用例计数。

| 包 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/usage/` | 531 | 0 | 0 |
| `./internal/scanruntime/` | 136 | 0 | 1 |
| `./internal/sessionorigin/` | 82 | 0 | 0 |
| `./internal/store/` | 243 | 0 | 3 |
| `./internal/session/` | 245 | 0 | 0 |
| `./internal/watch/` | 25 | 0 | 0 |
| `./cmd/agentdeck/` | 644 | 1 | 5 |

`TestAntigravityACPWatchStableProblemBoundsRescans` 在高负载下等待事件超时，单独重跑 3 次全部通过，且不经过本轮改动的分支。排除一个在测试内构建 acceptance 标签二进制的用例。`make vet`、`make check-whitespace`、`git diff --check` 通过。

### 变异

七项中六项被击杀，均有 `--- FAIL` 且正常编译：语义冲突重新登记重放、副本冲突不再重试、去掉步骤键去重、待核证据不区分偏移、关闭导入后的会话刷新、语义冲突不推进游标。副本冲突仍推进游标一项存活，见 O2。

Verdict: PASS
Completion gate: VERIFIED
