---
status: historical
retired: 2026-12-11
created: 2026-12-11
---

# 缺陷：Codex 响应账本沿用失效的来源证明

Beads `ad-bug-codex-ledger-stale-proof`，v0.10.0，Lane A。来源为会话树回归核对 AD134-RC-20261212 的第 3、4 项。

## 现象

原地改写来源后，原生响应可以保留相同的键和偏移。即使旧运行区间已经清除，响应仍可能指向旧 Provider，新的有效运行也无法接管。另一种情况是旧来源已标记为 `changed_at=-2`，随后到达的归档或 Guardian 请求端副本未能像同一轮到达时那样接管。受控回放与合成时序用于复现，未确认用户现场已发生错计。

## 根因

来源重置保留原生事件供后续对账，却同时留下了绑定表中的关系和事件的备用运行标识。旧来源消失时只在当轮检查替代证据，迟到的副本进入发布事务时未再次应用相同的接管条件。

## 修复边界

在重置事务内撤销该来源原生响应的运行绑定并清空对应的 `run_id`。发布新证据时，只有旧来源已标记为缺失且新证据满足现有替代条件，才移除相应的旧表示。无替代证据的历史和独立执行仍保留。累计快照配对、资格规则及数据库结构不变。

## 验证

基线 `159f1bdaeb268fabc98ccb9e02bec9288de14d28`，候选树 `f29305a109b0b02db08680e3ae7df14b1f1d9729`，三文件 binary diff SHA-256 为 `0eaaedf2e1f80e84a2fe7df7f92d18b9ddf16a043a67e01a2b545d6da17ab124`。生产改动位于 `internal/usage/usage.go` 和 `internal/usage/codex_response_ledger.go`，新增 `internal/usage/codex_ledger_stale_proof_test.go`。

使用 `scripts/run-go-test.sh ./internal/usage -run '^TestCodexLedger(SamePositionResetRevokesRun|MissingSourceReplacement|MissingSourceKeepsIndependentExecution)$'`。修复前同位改写保留了旧绑定，归档和 Guardian 的迟到对照保留旧表示。修复后三项通过，包括新 Provider 重绑、无关来源不变、同轮与迟到接管和独立历史保留。新增用例定向 race 和 22 项相关回归通过。测试使用离线合成状态。

### R1 修复的回归

当前候选树 `38d3ee4870c108c1766b38c2ecf3eb8422e19d06`，相对同一基线的三文件 binary diff SHA-256 为 `8f8f8e1f5e02b8c289738ea940d1a1518761a2321a3644daeacf84078b7923f2`。两份生产文件与首轮相同。用以下命令覆盖全部四项。

```sh
scripts/run-go-test.sh ./internal/usage -run '^TestCodexLedger(SamePositionResetRevokesRun|MissingSourceReplacement|MismatchedGuardianKeepsHistory|MissingSourceKeepsIndependentExecution)$'
```

未改写的重建须保留事件原来的回退运行 ID。对于响应键相同但父轮次不同的 Guardian，无论同轮出现还是旧源标记缺失后才到达，都须保留执行端和请求端两条事件。每条事件各自记录该组的两份来源证据，每个来源各一次。

## Review — Round 1

Verdict: FAIL

Completion gate: NOT_VERIFIED

2026-12-11，Claude Code Opus 5.5 high 独立冷评代码树 `f29305a1`。基线重现旧绑定残留及两种迟到副本未接管，候选通过新增回归及 79 项相关检查。生产修改限定在来源事务内，重置只撤销该来源的原生证明，替代沿用原有资格。两个测试缺口需要补齐。

- **F1 · P3 · open**。变异 M4 在非改写重读时也撤销绑定，原测试未发现。要求未改写重建后事件仍保留原回退运行。
- **F2 · P3 · open**。变异 M8 与 M11 放宽 Guardian 父轮次匹配后，错误移除旧表示。要求同批和迟到两种情形都保留各自来源的表示。

## Review — Round 2

Verdict: FAIL

Completion gate: NOT_VERIFIED

2026-12-11，Claude Code Opus 5.5 xhigh 独立冷复评代码树 `935c9101568d25aeb87a8bd4c0dc65a639205e1b`，三文件差异 SHA-256 为 `9b4bc000c88432e3966047b106acc4a57a40112546fb50439c7676284c77f280`。生产文件不变，格式、vet 和空白检查通过。

- **F1 · closed**。M4 在未改写的重建中清空回退运行时，新断言失败，撤销变异后通过。
- **F2 · P2 · open**。新用例把两条事件中的证据合并计数，未变异时每个来源得到两份，错误要求一份。同批和迟到均失败。应按事件分别核对，另验 M8 的迟到分支和 M11 的两个分支均能触发断言。
- **F3 · P3 · open**。验证段须列出新候选、第四项回归和判断依据。本轮修订已在上方补入，待复核。

## Review — Round 3

Verdict: PASS

Completion gate: VERIFIED

2026-12-11，Claude Code Opus 5.5 xhigh 独立冷复评代码树 `38d3ee4870c108c1766b38c2ecf3eb8422e19d06` 和记录 `1ab8aee68114f28fe72472d8a9045b2aa44cb1fc`。生产文件仍与首轮相同。F1 沿用第二轮结论，无新增发现。

- **F2 · closed**。四项测试及六个子用例全部通过。单独放宽发布路径的 M8 只使迟到分支失败，放宽共享判断的 M11 使同批和迟到均失败。两次恢复均转绿。临时去掉事件数断言后，逐事件、逐来源的断言仍能独立识别两种变异。
- **F3 · closed**。当前代码树、差异摘要、四项回归命令以及两事件分别保留两份来源证据的条件均已核实。

与累计区间修复合成的 `7fceefc5` 上，父轮次不匹配的两个分支均通过。此处仅复核该交互，未对合成树做全量验收。离线格式和空白检查通过。CEv1 `fix:codex-ledger-stale-proof` 在本轮三文件代码范围的四项准则均通过。
