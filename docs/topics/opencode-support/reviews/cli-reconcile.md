---
status: active
topic: opencode-support
subject: cli-reconcile
---

# 任务 6 cli-reconcile 评审

全量候选指纹包含新文件。按路径排序，对每个文件生成 `<blob 哈希> <路径>`，再对清单取 Git blob 哈希。下列位置以各轮候选为准。Go 命令中的 `heavy` 指控制器重任务槽，测试逐条串行。`<overlay/…>` 表示隔离副本中的复现或变异配置。

## Round 1 — 2026-12-30

### 📋 任务评审

📊 综合评分 70/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 评审元数据与范围

- **被评审状态**为 `t3/opencode-usage-design` 的未提交候选，HEAD `856ca64841c7b1ba3dbecc16121991de552a5fe8`，跟踪 diff `fb565482bfc9a3135b91a0809668f11ae76e2c67`，全量 `85178f73bd4bda36d98656abfcf4c4f76eb97f71`，34 个文件。起止核对一致。
- **作者与评审者**为 Claude（`claude-opus-5-6`，`high`）与 Codex 主账号（`gpt-6.2-sol`，`high`）。独立只读评审，后续由同一评审线程复评。
- **方法与范围**包括核对 Task 6 的验收、专题 CLI UX 与稳定契约，审查扫描回执、持久退避、默认注册、报表及健康输出，使用隔离合成库做 CLI 和 worker 复现、定向验证及单点变异。

#### 🔴 必须修复的问题

- **OCS-T6-R5-F1（P2，`cmd/agentdeck/usage_reconcile.go:372`、`:400`）**。先定稿再移走合成库。`--no-scan` 的来源标为 `cached/no_scan`，但累计输入 120 仍在当前字段，`last_snapshot` 为空。按 UX 将旧值和时间放进缓存快照，当前字段保持未知。**本轮 open。**
- **OCS-T6-R5-F2（P2，`internal/scanruntime/opencode_scan.go:608`、`:698`）**。定稿后追加、制造视图超时并重开 worker，时钟仍在持久期限之前。普通请求的头部读取先超时，于是尝试计数由 1 增至 2。记录失败前须遵守已有退避。**本轮 open。**
- **OCS-T6-R5-F3（P2，`internal/scanruntime/receipts.go:82`、`internal/scanruntime/scanruntime.go:840`）**。全局 `scan --scope session` 发出显式刷新，等待后台轮次结束后 OpenCode 仍为 `pending`。只等会话是在调整前台等待域，后台用量应获得独立的持久刷新意图。**本轮 open。**
- **OCS-T6-R5-F4（P2，`internal/scanruntime/scanruntime.go:1913`、`internal/scanruntime/serving.go:1054`、`internal/doctor/doctor.go:641`）**。坏格式合成库在 CLI 输出 `opencode_db / opencode_unsupported_schema`，持久来源问题计数为 0。接通两条扫描路径的健康输入并同步客户端词表。**本轮 open。**
- **OCS-T6-R5-F6（P2，`cmd/agentdeck/main.go:5246`、`internal/usage/usage.go:939`）**。可读 OpenCode 库已入账 11 个输入 Token，再追加 7 个。`usage rebuild` 成功且无警告，账本仍为 11。稳定契约及专题 A1 要求全源重读。需要把现有 OpenCode 分段全量重放接到 CLI，并保留历史事实。**本轮 open。**
- **OCS-T6-R5-F7（P2，`cmd/agentdeck/main.go:4147`、`:4315`）**。同一前台用量轮导入了 Codex 正对照，OpenCode 的新记录未入账。前台 CLI 尚未观察 OpenCode 槽或调用分段写入。**本轮 open。** 初评时前台 watch 的生产接线尚未归入原任务 6 清单，主控随后将 F6、F7 同时并入任务 6 修复。任务 9 仍负责 App 的 FSEvents。

#### 🟡 建议改进

- **OCS-T6-R5-F5（P3，`cmd/agentdeck/usage_stats_layout.go:46`）**。双 Provider 共用一个模型名，指定 `--model`、`--activity` 时缺少工具活动不可用提示。显示有效统计并补不可用提示，覆盖多模型行分支。**本轮 open，须关闭后通过。**

#### 🟢 核查通过的行为

默认 macOS 注册、原三端工作信号准入与 GUI JSON 清单、定价分组及五列对账的基本路径已验证。`usage.reconcile` 采用既有点分隔输出名。旧核心状态的 `--no-scan` 保持只读。Codex 会话树旧用例和未修改的 HEAD 都在过期阈值后遇到 `price_catalog_stale`，该现象不归因于本候选。

#### 📝 关闭判定与未验证项

F1–F7 未关闭。后续修复覆盖缓存与退避、显式级联刷新、健康、活动提示、全量重建和前台 watch。竞态、大包整包、原生 App/Widget、Linux 实机和真实来源未验证。

#### 验证命令、结果与变异

CLI 定向 22、ingest 整包 220、scanruntime 定向 71、usage 定向 26 项通过。ingest 投影探针与 scanruntime 规模探针按条件跳过。两组缺陷复现共七条都产生预期断言失败。未加标签的所有权命令退出 0 但未选到测试，随后带标签的叶清单和新增命令三个所有权场景通过。Codex 会话树报告因目录价过期在候选与原 HEAD 的同一断言失败。构建、vet 和文档检查通过。

```text
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^Test(Usage(ReconcileOpenCode|StatsOpenCode|SummaryOpenCode)|OnlyWritingCommandsUpgradeOldState|GUIJSONContract|OwnershipGuard)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/ingest
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/scanruntime -run '^TestOpenCodeScan'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/usage -run '^Test(OpenCode|FormatRegistry)'
exit=0  heavy go build -p 1 ./...
exit=0  heavy go vet -p 1 ./cmd/agentdeck ./internal/ingest ./internal/scanruntime ./internal/usage
exit=0  /usr/local/bin/python3 scripts/check-docs.py
exit=0  git diff --check HEAD
exit=1  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/repro-cli.json>' ./cmd/agentdeck -run '^TestReviewOpenCode'
exit=1  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/repro-runtime.json>' ./internal/scanruntime -run '^TestReviewOpenCode'
exit=1  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^Test(UsageSummaryShortcutsAndStatsJSONContract|CodexSessionTreeUsageSessionsJSONKeepsFlatRowsAndAddsTheTree|UsageSignalsCommandUsesEnvelopeAndHasNoTopFlag)$'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^TestOwnershipLeafInventory$'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^TestOwnershipAllCommandSurfacesBehindBarrier$/^usage.reconcile$/^(default|explicit-isolated|explicit-real)$'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -tags agentdeck_acceptance ./cmd/agentdeck -run '^TestOwnership(LeafInventory$|AllCommandSurfacesBehindBarrier$/^usage.reconcile$/^(default|explicit-isolated|explicit-real)$)'
exit=1  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^TestCodexSessionTreeUsageSessionsJSONKeepsFlatRowsAndAddsTheTree$'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -tags agentdeck_acceptance ./cmd/agentdeck -run '^TestOwnershipAllCommandSurfacesBehindBarrier$/^usage.reconcile$/^(default|explicit-isolated|explicit-real)$'
```

- `m1-same-request`，`internal/usage/logical_current.go`，`return r.Next == nil || !at.Before(*r.Next)` → `return request != "" || r.Next == nil || !at.Before(*r.Next)`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/m1-same-request.json>' ./internal/scanruntime -run '^TestOpenCodeScanRefreshSurvivesARestart$'` 退出 `1`，`--- FAIL: TestOpenCodeScanRefreshSurvivesARestart`。
- `m2-report-bypasses`，`internal/scanruntime/opencode_scan.go`，`round.Object, h, a.source.schedule.refresh)` → `round.Object, h, "unsolicited-report")`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/m2-report-bypasses.json>' ./internal/scanruntime -run '^TestOpenCodeScanRefreshRetriesOnce$'` 退出 `0`，变异存活。
- `m3-default-format`，`internal/ingest/format.go`，删去 `openCodeFormat(),`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/m3-default-format.json>' ./internal/ingest -run '^TestOpenCodeSnapshotDiscoveryAndRegistration$'` 退出 `1`，`--- FAIL: TestOpenCodeSnapshotDiscoveryAndRegistration`。
- `m4-wrong-difference`，`cmd/agentdeck/usage_reconcile.go`，`Difference: newReconcileTokens(amounts.Difference)` → `Difference: newReconcileTokens(amounts.Attributed)`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/m4-wrong-difference.json>' ./cmd/agentdeck -run '^TestUsageReconcileOpenCodeText$'` 退出 `1`，`--- FAIL: TestUsageReconcileOpenCodeText`。
- `m5-json-history`，`cmd/agentdeck/usage_reconcile.go`，``json:"history_coverage"`` → ``json:"history_status"``。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/m5-json-history.json>' ./cmd/agentdeck -run '^TestUsageReconcileOpenCodeJSON$'` 退出 `1`，`--- FAIL: TestUsageReconcileOpenCodeJSON`。
- `m6-signals-admission`，`cmd/agentdeck/main.go`，`!sessionorigin.KnownClient(signalsClient)` → `!usage.KnownUsageClient(signalsClient)`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/m6-signals-admission.json>' ./cmd/agentdeck -run '^TestUsageStatsOpenCodeKeepsOtherClients$'` 退出 `1`，`--- FAIL: TestUsageStatsOpenCodeKeepsOtherClients`。
- `m7-no-cpu-proof`，`internal/scanruntime/serving.go`，`elapsed*exclusiveShare/100` → `elapsed*0`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/m7-no-cpu-proof.json>' ./internal/scanruntime -run '^TestOpenCodeScanExclusiveAttempt$'` 退出 `1`，`--- FAIL: TestOpenCodeScanExclusiveAttempt`。
- `m2b-cli-report-refresh`，`cmd/agentdeck/main.go`，`Refresh:    opts.explicitScan,` → `Refresh:    true,`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/m2b-cli-report-refresh.json>' ./cmd/agentdeck -run '^TestUsageReconcileOpenCodeRetryDelay$'` 退出 `1`，`--- FAIL: TestUsageReconcileOpenCodeRetryDelay`。

## Round 2 — 2026-12-30

### 🔄 第一轮修复独立复评

📊 综合评分 82/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 评审元数据与范围

- **被评审状态**为 `t3/opencode-usage-design` 的未提交候选，HEAD `856ca64841c7b1ba3dbecc16121991de552a5fe8`，跟踪 diff `2950b79aaf848602d3aaef8abcff08a9537a9eb2`，全量 `9abbbd02ee8e62deb20c91faf233a305b0fc6b81`，45 个文件。起止核对一致。
- **作者与评审者**为同一作者线程的 Claude（`claude-opus-5-6`，`high`）与同一独立只读评审线程的 Codex 主账号（`gpt-6.2-sol`，`high`）。
- **方法与范围**为原七个复现独立重跑、新增边界对照、逐项恢复旧行为的变异，以及 Go、共用健康词表和 Swift 声明的静态比较。按主控处置，OpenCode 全量重建和前台 watch 已纳入任务 6。

#### 🔴 必须修复的问题

- **OCS-T6-R5-RE1-F1（P2，`internal/scanruntime/serving.go:2726`、`internal/scanruntime/held_databases.go:135`）**。同一原生键从 11 更正成 18，`usage scan` 和 `usage rebuild` 均为 `updated=1/replaced=0`。现行契约要求被更新的事件也计入 `replaced`。需在分段写入及锁内汇总传递同一更正数。**本轮 open。**
- **OCS-T6-R5-RE1-F2（P2，`cmd/agentdeck/main.go:4149`、`internal/usage/claude_model_calls.go:706`）**。前台稳定后运行普通扫描，源文件未动但组合指纹由 128 字符变成 64。重启 watch 输出 `scan_completed/changes=0` 并写回检查点。应独立保存和恢复 OpenCode 片段。**本轮 open。**

#### 🟡 建议改进

- **OCS-T6-R5-RE1-F3（P3，`cmd/agentdeck/usage_reconcile.go:402`、`:659`）**。先确认为空，再加入真实形状的消息。`--no-scan` 同时打印缓存、当前不可用和当前空库文案。把“当前空库”限定到当次确认。它是 F1 的剩余边界。**本轮 open，须关闭后通过。**

#### 🟢 上轮发现处置

- **OCS-T6-R5-F1 仍 open。** 有数的旧快照已归入 `last_snapshot`，原复现通过。空库呈现仍须通过 RE1-F3。
- **OCS-T6-R5-F2 closed。** 冷启动头部超时没有提前消耗持久尝试。
- **OCS-T6-R5-F3 closed。** 会话 scope 携带配对的持久用量回执，后台刷新成功。
- **OCS-T6-R5-F4 closed。** 坏库问题进入持久健康输入并能在恢复后撤除。Go 词表、fixture 和 Swift 新增词对齐，Swift 保留基线原有的 `unknown` 资源值。已静态核对中英文案。
- **OCS-T6-R5-F5 closed。** 双 Provider 的模型活动不可用提示已显示。
- **OCS-T6-R5-F6 closed。** 可读库重建补入新记录，坏格式保持旧事实及 watch 检查点。RE1-F1 单列新的计数问题。
- **OCS-T6-R5-F7 closed。** 前台 watch 实际采集新的 OpenCode 消息。RE1-F2 单列新增的跨命令检查点问题。

#### 📝 关闭判定与未验证项

全部原始复现通过。F1 的缓存空库残余与 RE1-F1、RE1-F2、RE1-F3 阻塞本轮。上一轮存活的普通查询变异仍通过原选择器，新增的冷启动成功读头对照可击杀。竞态、大包整包、真实来源与 Linux 实机、托管 Swift/App 运行及四端组合验收未执行。

#### 验证命令、结果与变异

原复现共 7 项通过。CLI 27、scanruntime 12、usage 23、store 21 项定向，以及 ingest/doctor 整包无断言失败。构建、vet、文档检查及带标签的所有权验证通过。新增三条 CLI 边界复现以断言失败暴露 RE1-F1–F3。Swift 词表初次逐项相等比较找到基线已有的 unknown，经同 HEAD 对照后确认新旧差集一致。

```text
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/repro-cli.json>' ./cmd/agentdeck -run '^TestReviewOpenCode'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/repro-runtime.json>' ./internal/scanruntime -run '^TestReviewOpenCode'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^Test(Usage(ReconcileOpenCode|StatsOpenCode|SummaryOpenCode|Rebuild.*OpenCode)|OpenCodeSourceFailureReachesHealth|Watch.*OpenCode|GUIJSONContractFixture|UsageOnlyWatchNeverCreatesSessionStore)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/ingest
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/doctor
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/scanruntime -run '^Test(OpenCodeScan(Refresh|HeadTimeout|Held|FailureIsKeptForHealth|WorkerDefault|WorkerMaintenance)|ScanReceipt)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/usage -run '^Test(OpenCodeReconcile|OpenCodeCombinedUsage|FormatRegistry)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/store -run '^Test.*(Failure|ContainerCoverage)'
exit=0  heavy go build -p 1 ./...
exit=0  heavy go vet -p 1 ./cmd/agentdeck ./internal/doctor ./internal/ingest ./internal/scanruntime ./internal/store ./internal/usage
exit=0  /usr/local/bin/python3 -B scripts/check-docs.py
exit=0  git diff --check HEAD
exit=1  /usr/local/bin/python3 exact comparison before baseline exception
exit=0  /usr/local/bin/python3 baseline-normalized Swift sets and localized catalog comparison
exit=0  /usr/local/bin/python3 semantic fixture comparison against HEAD
exit=1  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/additional-cli.json>' ./cmd/agentdeck -run '^TestReviewOpenCode'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/additional-runtime.json>' ./internal/scanruntime -run '^TestReviewOpenCodeReadHeadRespectsPersistedDelay$'
```

- `f1-cached-is-current`，`cmd/agentdeck/usage_reconcile.go`，`r.fill(*stored, source.State == reconcileCurrent, reason)` → `r.fill(*stored, readable, reason)`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f1-cached-is-current.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeNoScanMovesOldValuesToSnapshot$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeNoScanMovesOldValuesToSnapshot`。
- `f2-head-consumes-backoff`，`internal/scanruntime/opencode_scan.go`，`if waits && !containerFailure(err)` → `if waits && retry.Next == nil && !containerFailure(err)`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f2-head-consumes-backoff.json>' ./internal/scanruntime -run '^TestReviewOpenCodeHeadTimeoutRespectsPersistedDelay$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeHeadTimeoutRespectsPersistedDelay`。
- `f3-session-refresh-dropped`，`internal/scanruntime/receipts.go`，`if !r.Refresh || r.Scope != ScopeSession || r.AppOwned {` → `if r.Refresh || r.Scope != ScopeSession || r.AppOwned {`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f3-session-refresh-dropped.json>' ./internal/scanruntime -run '^TestReviewOpenCodeGlobalSessionScopeStillRefreshesUsage$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeGlobalSessionScopeStillRefreshesUsage`。
- `f4-health-save-skipped`，`internal/scanruntime/scanruntime.go`，`if err := databases.saveFailures(ctx, core); err != nil {` → `if err := (*roundDatabases)(nil).saveFailures(ctx, core); err != nil {`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f4-health-save-skipped.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeUnsupportedSourceReachesHealth$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeUnsupportedSourceReachesHealth`。
- `f5-multiple-models-no-activity`，`cmd/agentdeck/usage_stats_layout.go`，`return model.Client == openCodeClient })` → `return model.Client == openCodeClient && len(r.report.Models) == 1 })`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f5-multiple-models-no-activity.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeActivityDisclosesUnavailableForSharedModelName$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeActivityDisclosesUnavailableForSharedModelName`。
- `f6-rebuild-skips-db`，`internal/scanruntime/held_databases.go`，`if len(h.databases) == 0 || ingest.OpenCodeFingerprint(h.home) == "" {` → `if len(h.databases) != 0 || ingest.OpenCodeFingerprint(h.home) == "" {`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f6-rebuild-skips-db.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeRebuildReadsPresentSource$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeRebuildReadsPresentSource`。
- `f7-watch-skips-db`，`internal/scanruntime/held_databases.go`，`if h.observed == h.settled {` → `if h.observed != "" || h.observed == h.settled {`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f7-watch-skips-db.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeForegroundWatchReadsPresentSource$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeForegroundWatchReadsPresentSource`。
- `prior-cold-bypass`，`internal/scanruntime/opencode_scan.go`，`round.Object, h, a.source.schedule.refresh)` → `round.Object, h, "unsolicited-report")`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/prior-cold-bypass.json>' ./internal/scanruntime -run '^Test(OpenCodeScanRefreshRetriesOnce|ReviewOpenCodeReadHeadRespectsPersistedDelay)$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeReadHeadRespectsPersistedDelay`。

## Round 3 — 2026-12-30

### 🔄 第二轮修复独立复评

📊 综合评分 92/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 评审元数据与范围

- **被评审状态**为 `t3/opencode-usage-design` 的未提交候选，HEAD `856ca64841c7b1ba3dbecc16121991de552a5fe8`，跟踪 diff `9032f52e44ddc0d4559b52661c65a8356dd38ee7`，全量 `0ac34c55918641792adba1135d5d60086512fe11`，46 个文件。起止核对一致。
- **作者与评审者**为同一作者线程的 Claude（`claude-opus-5-6`，`high`）与同一独立只读评审线程的 Codex 主账号（`gpt-6.2-sol`，`high`）。
- **方法与范围**为重跑两轮原复现，测试纯文件来源变化、旧检查点、部分重建失败、当次确认空库及复制上一轮存活变异。对两项旧问题直接读取指定 `origin/main` 提交。

#### 🔴 必须修复的问题

- **OCS-T6-R5-RE2-F1（P2，`cmd/agentdeck/main.go:4149`、`:4182`、`internal/scanruntime/held_databases.go:39`、`:71`）**。watch 确认两端后退出，仅新增有效 Codex 日志并重启。Codex 正对照计入一条，OpenCode 主库/WAL 指纹相同，但 `current_verified_at` 仍推进。冷启动只恢复整域组合，未恢复数据库层的独立确认。应恢复可用的 OpenCode 检查点，同时保留可重试失败的重读门控。**本轮 open。**

#### 🟡 建议改进

无新增项。

#### 🟢 上轮发现处置与主控决定

- **OCS-T6-R5-RE1-F1 closed。** 相同更正的 `updated`、`replaced` 在两个命令中各为 1。首次新增、未变重放及删除留存计数边界保持。
- **OCS-T6-R5-RE1-F2 closed。** 普通 scan 不再覆盖单存的 OpenCode 片段。无变化重启不运行扫描，真实新记录、旧文件单键、新旧组合键及双向的部分重建失败均有对照。混合来源冷启动的额外读写由 RE2-F1 记录。
- **OCS-T6-R5-RE1-F3 closed，OCS-T6-R5-F1 closed。** 完成空库确认后才显示当前空库。旧空库及失败后只得到缓存和无匹配行。原有数旧快照复现也继续通过。
- **OCS-T6-R5-F2、F3、F4、F5、F6、F7** 维持 closed。持久冷启动退避的新仓库用例已能检测此前存活的变异。
- **并入任务 6 的两处主线既有缺陷。** 在 `origin/main` `ff1106a58c1d03f15dbf02ea1623112fc6ae5737` 读取代码核实。`cmd/agentdeck/main.go:4303`、`:4321` 拼接 Antigravity 元数据，`internal/usage/claude_model_calls.go:706` 的普通扫描保存却只含文件指纹。`internal/usage/usage.go:985–989` 调用强制重建，`:1742` 与 `:1846` 的既有来源计数漏掉只有强制重读的情形。这两项按派发排除本轮评分。主控核对后并入任务 6 就地修复，分别按 `cli-design.md:4411–4418` 和 `:2301–2307` 验证，不作为其余任务的待办。

#### 📝 关闭判定与未验证项

RE2-F1 仍阻塞通过。独立空库尝试先落到只列清单的 pending 阶段，按已完成确认的轮次重测通过。竞态、大包整包、真实来源、Linux 实机、托管原生和正式四端组合未验证。两个主线问题本轮以提交源码核实，修复验证见下一轮。

#### 验证命令、结果与变异

两轮原复现及独立成功读头共 11 项通过。CLI 29、scanruntime 15、usage 29 项定向通过，ingest 整包 221、doctor 整包 62 项通过，各有一项条件跳过。旧文件单键及旧组合键均通过。新增混合来源复现产生 RE2-F1 的断言失败。初次空库对照落在清单待处理阶段，完成轮重测通过。vet 和文档检查通过。

```text
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/prior-cli.json>' ./cmd/agentdeck -run '^TestReviewOpenCode'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/prior-runtime.json>' ./internal/scanruntime -run '^TestReviewOpenCode'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^Test(Usage(ReconcileOpenCode|StatsOpenCode|SummaryOpenCode|Rebuild.*OpenCode|CountsOpenCode|OnlyWatchNeverCreatesSessionStore)|OpenCodeSourceFailureReachesHealth|Watch.*(OpenCode|Checkpoint|Usage)|GUIJSONContractFixture)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/scanruntime -run '^TestOpenCodeScan(Refresh|HeadTimeout|ReadHead|Held|FailureIsKeptForHealth|SettlesWatch|ResumeAndColdRead|WorkerDefault|WorkerMaintenance)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/usage -run '^Test(OpenCodeReconcile|OpenCodeCombinedUsage|Claude.*(History|Call)|UsageRebuild)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/ingest
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/doctor
exit=0  heavy go vet -p 1 ./cmd/agentdeck ./internal/scanruntime ./internal/usage
exit=0  git rev-parse / show / grep at ff1106a58c1d03f15dbf02ea1623112fc6ae5737
exit=0  /usr/local/bin/python3 -B scripts/check-docs.py
exit=0  git diff --check HEAD
exit=1  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/boundaries.json>' ./cmd/agentdeck -run '^TestReviewOpenCode'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/empty-completed.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeFreshAndFailedEmptyTextsAreDistinct$'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/legacy-composite.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeSplitAcceptsPreviousCompositeCheckpoint$'
```

- `f1-counts`，`internal/scanruntime/serving.go`，删去 `s.databaseChanges["replaced"] += result.Corrected`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f1-counts.json>' ./cmd/agentdeck -run '^TestUsageCountsOpenCodeCorrections$'` 退出 `1`，`--- FAIL: TestUsageCountsOpenCodeCorrections`。
- `f2-load-file-only`，`cmd/agentdeck/main.go`，`fingerprints[domain] += databases` → `fingerprints[domain] += databases[:0]`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f2-load-file-only.json>' ./cmd/agentdeck -run '^TestWatchCheckpointOutlivesScans$'` 退出 `1`，`--- FAIL: TestWatchCheckpointOutlivesScans`。
- `f3-cached-empty`，`cmd/agentdeck/usage_reconcile.go`，`r.empty = source.State == reconcileCurrent && stored.RosterKnown && stored.CurrentEmpty` → `r.empty = readable && stored.RosterKnown && stored.CurrentEmpty`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/f3-cached-empty.json>' ./cmd/agentdeck -run '^TestUsageReconcileOpenCodeSourceStates$/^empty$'` 退出 `1`，`--- FAIL: TestUsageReconcileOpenCodeSourceStates`。
- `cold-bypass`，`internal/scanruntime/opencode_scan.go`，`round.Object, h, a.source.schedule.refresh)` → `round.Object, h, "unsolicited-report")`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/cold-bypass.json>' ./internal/scanruntime -run '^Test(OpenCodeScanRefreshRetriesOnce|OpenCodeScanReadHeadKeepsPersistedDelay)$'` 退出 `1`，`--- FAIL: TestOpenCodeScanReadHeadKeepsPersistedDelay`。

## Round 4 — 2026-12-30

### 🔄 第三轮修复独立复评

📊 综合评分 97/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

#### 评审元数据与范围

- **被评审状态**为 `t3/opencode-usage-design` 的未提交候选，HEAD `71152316ee15443c39e78a5fe633f86e42338679`，跟踪 diff `17ecdd02f20e30d320be37718b5e2642b775bef0`，全量 `e0df916047fe780956af536b468cd773912f04c1`，54 个文件。起止核对一致。该候选随后由主控原样提交为 `c5a2e9d74a48ad2180793ac226db88e1e1fc96a6`，提交内容与本轮评审指纹一致。
- **作者与评审者**为同一作者线程的 Claude（`claude-opus-5-6`，`high`）与同一独立只读评审线程的 Codex 主账号（`gpt-6.2-sol`，`high`）。
- **方法与范围**为独立重跑混合来源冷启动、以生产状态 API 注入可重试故障、核对 Antigravity 双域与旧检查点、逐条核对重建计数条件和旧夹具，复跑历史复现、定向用例、改到的小包整包及七项单点变异。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无新增发现。

#### 🟢 最终关闭判定

- **OCS-T6-R5-RE2-F1 closed。** `internal/scanruntime/held_databases.go:66`、`:92` 在持锁冷启动首次扫描时恢复独立 OpenCode 检查点，已有可重试故障则不恢复。只新增 Codex 日志，OpenCode 指纹与 `current_verified_at` 不变。另保持相同指纹并记录可重试超时，watch 确实重读、推进核对时间并清除持久故障。移除恢复或故障例外分别被捕获。
- **Antigravity 前台检查点修复关闭。** 默认 watch 对用量及会话两域都独立保存 Antigravity 片段。普通扫描、各域扫描及重建完成后测试稳定重启无扫描事件、无库存新增、检查点不动。完整旧单键直接比较，既有 native 片段丢失时补确认一轮。规则版本、epoch 和 pending 边界保持。`session` 域是同一重复扫描问题的必要范围，`--domains usage` 保留首轮前升级例外。见 `cmd/agentdeck/main.go:4199`、`:4420`、`internal/sessionorigin/reducer.go:148`。
- **Codex/Claude 强制重建计数修复关闭。** `internal/usage/usage.go:1772`、`:1876` 仅调整计数条件。已有检查点后从头读取的普通 Codex、压缩 Codex 和普通 Claude 来源计一次，新的来源首次读取不计来源替换。`internal/usage/no_withdrawal_test.go:234`、`:258`、`:441` 三处仍要求事件不重复新增或更新，只把来源计数改为 1。`internal/ingest/adaptertest/fixtures.go:17` 两个夹具与契约同步，Claude compact 与 Antigravity 维持各自既定口径。
- **Adaptertest 夹具已校正。** `internal/ingest/adaptertest/contract_test.go:514`、`:519` 为没有 format ID 的伪会话来源指定假适配器为优先默认项。原顺序变异得到 1 个待办，修正后验证 3→2→0。生产 OpenCode 只服务用量域，测试调整不改变生产注册或准入。
- **OCS-T6-R5-F1 至 F7、OCS-T6-R5-RE1-F1 至 RE1-F3** 的关闭结论维持。两轮的原始 CLI 与 worker 复现均通过；旧格式、缓存真空、部分重建失败、健康、活动、明确刷新和退避均有本候选证据。两处并入的主线问题也通过独立变异与正对照。

#### 📝 评审结论、边界与任务检查点

本轮所有发现关闭。新增范围与[任务 6 条款稿](../tasks.md#任务-6-公共契约条款稿)交由任务 10 核对并写回正式规格。T1 冻结语料验收关于第二轮 `replaced` 的当时记录保留，未来复跑以现行 `cli-design.md` 的来源重读计数为准。

竞态、大 Go 包整包、托管 Swift/App 健康解码与双语显示、原生 Widget、Linux 实机、真实来源和任务 10 四端联合验收本轮未执行。前台稳定对照验证无事件、检查点与库存不动，未做 SQLite VFS 级追踪。通过结论绑定本节未提交候选。正式完成证据留给主控，评审后的 L3 本机扩大验证与托管原生验证通过前，提交和推送建议均以完成门禁为条件。

#### 验证命令、结果与变异

独立原 CLI 复现 12、worker 复现 3 项，CLI 定向 32、运行时定向 14、usage 定向 31 项均通过。ingest 整包 221、adaptertest 12、doctor 62、sessionorigin 82 项通过，投影和本机登记探针各条件跳过一项。新增冷启动重试对照与两个原有 Antigravity 清单接缝验证通过。vet、文档检查和 diff 空白检查通过。

```text
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/prior-agentdeck.json>' ./cmd/agentdeck -run '^TestReviewOpenCode'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/prior-scanruntime.json>' ./internal/scanruntime -run '^TestReviewOpenCode'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^Test(Usage(ReconcileOpenCode|StatsOpenCode|SummaryOpenCode|Rebuild.*OpenCode|CountsOpenCode|OnlyWatch)|OpenCodeSourceFailureReachesHealth|Watch.*(OpenCode|Checkpoint)|GUIJSONContractFixture)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/scanruntime -run '^TestOpenCodeScan(Refresh|HeadTimeout|ReadHead|Held|FailureIsKeptForHealth|SettlesWatch|ResumeAndColdRead|WorkerMaintenance)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/usage -run '^Test(RebuildCounts|Claude(NoWithdrawalReplay|Replay)|OpenCodeReconcile|OpenCodeCombinedUsage|.*Conformance)'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/ingest
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/ingest/adaptertest
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/doctor
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./internal/sessionorigin
exit=0  heavy go vet -p 1 ./cmd/agentdeck ./internal/scanruntime ./internal/usage ./internal/sessionorigin ./internal/ingest/adaptertest
exit=0  /usr/local/bin/python3 -B scripts/check-docs.py
exit=0  git diff --check HEAD
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/retry.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeColdWatchRetriesRecordedFailure$'
exit=0  heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^Test(ObserveStableInventoryReobservesAndStaysBounded|AntigravityACPWatchReobservesRelocatedRoot)$'
```

- `oc-ignores-checkpoint`，`internal/scanruntime/held_databases.go`，`h.settled = settled` → `h.settled = settled[:0]`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/oc-ignores-checkpoint.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeColdWatchDoesNotReadUnchangedDatabaseOnCodexChange$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeColdWatchDoesNotReadUnchangedDatabaseOnCodexChange`。
- `oc-ignores-retry`，`internal/scanruntime/held_databases.go`，`found && !failures.NeedsRetry()` → `found && (!failures.NeedsRetry() || found)`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/oc-ignores-retry.json>' ./cmd/agentdeck -run '^TestReviewOpenCodeColdWatchRetriesRecordedFailure$'` 退出 `1`，`--- FAIL: TestReviewOpenCodeColdWatchRetriesRecordedFailure`。
- `ag-usage-compare`，`cmd/agentdeck/main.go`，`value += part(usage.AntigravityWatchFingerprint) + part(usage.OpenCodeWatchFingerprint)` → `value += part(usage.AntigravityWatchFingerprint)[:0] + part(usage.OpenCodeWatchFingerprint)`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/ag-usage-compare.json>' ./cmd/agentdeck -run '^TestWatchCheckpointKeepsAntigravity$'` 退出 `1`，`--- FAIL: TestWatchCheckpointKeepsAntigravity`。
- `ag-session-compare`，`cmd/agentdeck/main.go`，`sessionorigin.JoinWatchFingerprint(value, part(sessionorigin.AntigravityWatchFingerprint))` → `sessionorigin.JoinWatchFingerprint(value, part(sessionorigin.AntigravityWatchFingerprint)[:0])`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/ag-session-compare.json>' ./cmd/agentdeck -run '^TestWatchCheckpointKeepsAntigravity$'` 退出 `1`，`--- FAIL: TestWatchCheckpointKeepsAntigravity`。
- `replaced-ordinary`，`internal/usage/usage.go`，`if reparse || sourceMutated || p.codexReread || entry.commandRebuild {` → `if reparse || sourceMutated || p.codexReread {`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/replaced-ordinary.json>' ./internal/usage -run '^TestRebuildCountsCheckpointedSourcesAsReplaced$'` 退出 `1`，`--- FAIL: TestRebuildCountsCheckpointedSourcesAsReplaced`。
- `replaced-compressed`，`internal/usage/usage.go`，`if reset && (reparse || sourceMutated || p.codexReread || entry.commandRebuild) {` → `if reset && (reparse || sourceMutated || p.codexReread) {`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/replaced-compressed.json>' ./internal/usage -run '^TestRebuildCountsCheckpointedSourcesAsReplaced$/^compressed_codex_rollout$'` 退出 `1`，`--- FAIL: TestRebuildCountsCheckpointedSourcesAsReplaced`。
- `adapter-default-first`，`internal/ingest/adaptertest/contract_test.go`，`ingest.MustRegistry(append([]ingest.Format{format}, ingest.DefaultRegistry().Formats()...)...)` → `ingest.MustRegistry(append(ingest.DefaultRegistry().Formats(), format)...)`。`heavy scripts/run-go-test.sh -p 1 -timeout 60m -overlay '<overlay/adapter-default-first.json>' ./internal/ingest/adaptertest -run '^TestSessionReplayCompletesThroughItsRegistry$'` 退出 `1`，`--- FAIL: TestSessionReplayCompletesThroughItsRegistry`。

## Round 5 — 2026-12-30

### 🔄 托管 CI 修复第一轮独立复评

📊 综合评分 94/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 评审元数据与范围

- **被评审状态**为 `t3/opencode-usage-design` 上的未提交候选。HEAD `57e97bb74f3e3cd5c1e0fb4514188d41957e7e9c`，跟踪 diff `2ba8209c80a2a140b184e71b7315d3980c8da77b`，全量 `a70df2d4d01b019eab8bc45e2880717e259dc7ce`，16 个文件。`internal/store/watch_checkpoint_test.go` 的 blob 为 `ad8ebe003d3e65473c635c3e9c0979911bfb2a2c`。起止一致。
- **作者与评审者**为同一作者线程的 Claude（`claude-opus-5-6`）及独立只读评审的 Codex 主账号（`gpt-6.2-sol`，`high`）。对照托管失败、兄弟分支锁行为与快照字节合约，使用隔离合成输入做定向测试和变异。

#### 🔴 必须修复的问题

无新增 P1/P2。

#### 🟡 建议改进

- **OCS-T6-R5-CI-RE1-F1（P3，`cmd/agentdeck/main.go:4171`、`:4305`、`internal/store/migrations.go:529`）**。合成 HOME 没有 Antigravity。普通扫描未创建空 native 片段，仅新增 Codex 日志再运行 usage watch，正对照成功入账，但 settings 表多了一个 `watch.fingerprint.usage.antigravity=''`，额外推进订阅投影修订。该片段的缺键与空值在读取时等价。需让前台用量按同一事务保存有值的片段，并保留在 OpenCode 已确认消失时有意义的空哨兵。**本轮 open，须关闭后通过。**

#### 🟢 核查通过的行为

普通扫描快照用原参考文件通过。恢复空项写入的变异精确使字节 78819 从 2 变为 4，根因是两条空 Antigravity 设置，不涉及 `replaced`。上一轮的定向选择器未覆盖快照字节契约。非 Darwin 的 OpenCode 用例在父进程启动子进程前跳过，保留 macOS 的实际 WAL 与 fork 条件。崩溃锁修正沿用兄弟分支在 `d198759e` 的测试逻辑，八个 Linux race 分片已在该分支的托管运行通过。本候选的 macOS 父子恢复用例通过，生产锁回收策略未改。所有权清单和测试探针的范围已验证。历史关闭项定向复现通过。

#### 📝 验证与未验证项

- `heavy scripts/run-go-test.sh -p 1 -timeout 60m ./cmd/agentdeck -run '^TestSnapshotPerformanceContractSyntheticCorpus$'` 退出 0。相关 CLI、运行时、所有权、usage 定向及 store 整包通过。
- 隔离变异恢复空项、禁用旧片段清空、绕过测试缺省探针，三项均退出 1 并有 `--- FAIL`，无构建失败。doctor 经限制真实探针的夹具补跑验证，真实登记分支、Linux 当前候选、托管重跑、原生 App、race 及新的普通整包耗时未验证。Makefile 超时单独处理。

## Round 6 — 2026-12-30

### 🔄 托管 CI 修复第二轮独立复评

📊 综合评分 97/100

✅ Verdict: PASS
Completion gate: VERIFIED

#### 评审元数据与范围

- **被评审状态**为 `t3/opencode-usage-design` 上的未提交候选。HEAD `57e97bb74f3e3cd5c1e0fb4514188d41957e7e9c`，跟踪 diff `ee8f93b8324c5fef075acc6604681656af961c8a`，全量 `a6ce5edf10d45173eeb7ef320b3a21f58d02665d`，17 个文件。`internal/store/watch_checkpoint_test.go` 的 blob 为 `baf1ade2c9f9ee808cf6951546c408190430fdd1`。起止一致。提交 SHA 待主控补录。
- **作者与评审者**为同一作者线程的 Claude（`claude-opus-5-6`）及同一独立只读评审线程的 Codex 主账号（`gpt-6.2-sol`，`high`）。方法包括重跑原始复现、从指定主线提交验证扩展标记行为、定向与小包验证、隔离事务和判定变异。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无本轮目标内新增发现。`docs/topics/health-recovery/architecture.md:56` 的旧 helper 名可在文档对账时改为“一次数据库事务”，持续准确描述保存指纹与清除已有标记的窄边界。公开事务与健康契约保持，历史验收不改写。

#### 🟢 关闭判定

- **OCS-T6-R5-CI-RE1-F1 closed。** 纯 Codex 活动继续入账，usage watch 不创建空 Antigravity 项。旧 native 值在来源消失时清空。已有计量的 OpenCode 库消失时，在有或没有旧 checkpoint 的两种起始状态都只报告一次，保留有意义的空哨兵。真实变化、冷启动失败重试、其他来源变化、旧组合键与稳定重启边界均通过。
- **并入的扩展检查点修复关闭。** 在指定的 `origin/main ff1106a58c1d03f15dbf02ea1623112fc6ae5737` 的合成运行中，首个成功扫描会写出一条空 `extension.sync_incomplete`。候选不创建该行，失败仍设置 `true`，成功与指纹写入在同一事务中清除已有标记。先提交指纹再清除的变异在手工与 watch 两个事务断言上失败。此项与 Task 6 使用同一检查点机制，无公开契约变更。
- 整合前各轮的 F1–F7、RE1-F1–F3、RE2-F1 保持关闭。`TestSnapshotPerformanceContractSyntheticCorpus` 使用原参考文件通过。

#### 📝 验证、边界与任务检查点

使用 `heavy scripts/run-go-test.sh -p 1 -timeout 60m` 逐条串行运行，相关 CLI、运行时、usage、所有权定向及 extension 整包通过。store 分段加补跑覆盖整包，共 317 项通过、8 项条件跳过。首次分段一次遥测取消路径 panic，候选和干净 HEAD 各单独复跑 12 次均通过，未确认根因或与本轮改动的关联。doctor 仅执行可安全隔离的用例。独立变异覆盖空 Antigravity 插入、丢失旧值清空、拆分事务、遗漏 OpenCode 消失哨兵和扩展空标记，均由实际 `--- FAIL` 捕获。指定的主线合成行为对照产生预期断言失败。文档与 diff 空白检查通过。

未运行本候选 Linux race、真实来源、原生登记和 App 构建，没有触发托管 CI，也未验证普通大包整包超时。任务的提交、推送建议以主控完成所需门禁为条件。

#### 提交与后续验证

第 4 轮通过的候选提交为 `c5a2e9d74a48ad2180793ac226db88e1e1fc96a6`，在其上的托管 CI 失败引出第 5、6 轮。第 6 轮通过的候选由主控原样提交为 `bc445781f8ac25ba5c981de1a11e09513006fb04`，提交内容与该轮评审指纹一致。评审后的本机整包与 `-race` 验证、托管 Linux race 与原生测试在该提交上进行。

#### 证据收口

- **本机任务级验证通过。** 在 `bc445781` 上逐条串行（`-p 1 -timeout 60m`）：`cmd/agentdeck` 整包 705 通过、5 条件跳过，`internal/scanruntime` 整包 367 通过、3 条件跳过，`internal/usage` 整包 726 通过、2 条件跳过；`internal/ingest`、`internal/ingest/adaptertest`、`internal/doctor`、`internal/sessionorigin`、`internal/store`、`internal/extension`、`internal/sourceid` 整包普通与 `-race` 均通过，无 `DATA RACE`，此前 `internal/store` 的一次 panic 未复现。`internal/scanruntime` 的定向 `-race` 首次在 60 分钟上限处中断（80 通过、25 项无结束记录、无失败），这 25 项 `TestSweep*` 在合入 main 后的 `49f35b6e` 上分两条命令补跑，14 项与 11 项全部通过。验收标签的所有权清单用例、`go vet` 与 Linux 交叉构建通过。
- **托管 CI 通过。** `49f35b6e8f253d74b07de3e01aa0ffd3bcfaa868`（`bc445781` 加记录提交并合入 main，任务范围 64 个文件与 `bc445781` 逐字节相同）上手动触发的 CI 运行 52904342298 全部 16 项成功，含 `desktop` 原生测试、`go_checks` 与 Linux race 分片 0–7。第 4 轮候选上失败的 `TestSnapshotPerformanceContractSyntheticCorpus`、两个整包超时与 Linux race 分片 4、5 的用例在该运行中通过。
- **完成门禁 `VERIFIED`。** 完成证据记录的内容状态为该 head 上任务范围的 `git ls-tree` 指纹 `a0af02bc3ed608639a002c9e9e6d05b0b0fc9e7b`，评审与 L3 两项判据各有一条通过证据。
- **未验证。** 真实来源数据、本机 App 构建与登记未执行；`gofmt -l` 列出的 `cmd/agentdeck/usage_stats_viewer_test.go` 本任务未改动，主线上同样未格式化。
