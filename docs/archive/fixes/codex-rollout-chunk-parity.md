---
status: historical
retired: 2026-12-11
created: 2026-12-11
---

# 缺陷：Codex 原生用量与旧累计快照重复计量

Beads `ad-bug-codex-rollout-chunk-parity`，v0.10.0，Lane A。范围为 AD134-RC-20261212 的完整累计区间及原生行忽略计数。

## 现象

Guardian 拒绝复议时，两次响应可能各写一条原生记录，循环结束才发一次旧快照。合成对照的旧基线输入为 100，后两次响应输入分别为 200、300，最后旧快照的最近输入为 300、累计为 600。旧实现把两次原生输入和累计差额 500 同时入账，结果为 1,100。另一个单行对照同时得到 `imported=1` 和 `ignored_non_usage=1`。

写入顺序依据为上游 [采样及复议](https://github.com/openai/codex/blob/4a7cc49a2350e06aed1fcda8125a043bc18ed36b/codex-rs/core/src/session/turn.rs#L3863-L3917)及[循环后的快照](https://github.com/openai/codex/blob/4a7cc49a2350e06aed1fcda8125a043bc18ed36b/codex-rs/core/src/session/turn.rs#L4096-L4102)。具体数字用于离线复现，不能据此判定用户历史出现过该笔错计。

## 根因

逐请求配对不能识别横跨多条响应的旧快照。累计差额大于最近一笔时，旧事件与原生记录一起保留。行级诊断只采用旧解析器的接纳结果，遗漏了原生解析器的成功结果。

## 修复边界

仅在同一累计区间内核对来源与轮次身份、各响应身份及六项分量的逐步累计端点。完整覆盖时保留各原生响应，去掉重复的旧差额。证据不足或相互矛盾时不推算残差。跨检查点缺少证明时可重读来源。接纳原生用量的行不再计入忽略数，未接纳行保留原诊断。

已接纳的执行记录与父侧 Guardian 用量都参与行级诊断。普通 raw 仅作佐证，沿用忽略计数。父侧 Guardian 与普通 raw 均中断当前执行线程的累计区间。

用量解析版本由 15 升至 16。原路径仍可读取的 Codex 来源会重读一次，压缩来源需要完整解压。重读能纠正这些来源中有完整证明的重复差额。已删除的来源保留冻结历史。若首次升级扫描前已将文件移至归档目录，新路径按新规则读取，原路径冻结的旧差额仍可能使合计偏高。本次不跨路径删除历史或推断缺失证据。数据库结构不变。连续两次等量旧记录先写的形态尚未确认生产路径，本次不改变配对优先级。

## 验证

基线 `159f1bdaeb268fabc98ccb9e02bec9288de14d28`，首轮代码树 `5b7d33591debd6dae46ea1efe425f62b2dc8f612`，常规 binary diff SHA-256 `c55c6eadecc35da4abb1b71142b781210cf045f8373704336716082f0dcb0626`。涉及 `internal/usage/codex_rollout.go`、`internal/usage/usage.go` 与 `internal/usage/codex_chunk_parity_test.go`。最终候选与定向结果见第三轮。

使用 `scripts/run-go-test.sh ./internal/usage -run '^TestCodexChunk'` 核对单行诊断、完整与不完整区间、相邻独立请求和旧游标重读。修复前单行诊断和完整区间断言均失败。候选在全读、切分、逐行追加、重建与重扫下均保留输入 100、200、300 的三笔请求。包含 15 个反例的定向选集通过 53 个顶层用例和 92 个子用例。离线 CLI 构建、受影响包 vet、格式及空白检查通过，未运行真实语料或整包竞态测试。

## Review — Round 1

Verdict: FAIL

Completion gate: NOT_VERIFIED

2026-12-11，Claude Code Opus 5.5 xhigh 独立冷评代码树 `5b7d3359`。合成完整区间从 1,100 修正为 600，分段、重建和重扫结果一致。未证明的差额仍保留。跨游标重读后再次扫描未反复重读。旧版同路径重读后保留 Provider，来源撤销修复的合成交互仍须在修订候选复核。

- **F1 · open**。父侧单条 Guardian 用量已导入却同时增加忽略数。需在追加与重建时核对，保留纯佐证记录的诊断及累计区间边界。
- **F2 · P3 · open**。版本升级效果仅适用于可原地重读的来源。需限定版本注释和修复说明，列出删除与迁移后仍保留冻结差额的限制。

## Review — Round 2

Verdict: FAIL

Completion gate: NOT_VERIFIED

2026-12-11，Claude Code Opus 5.5 xhigh 独立冷复评，代码树 `501b219ea9b186cffd305a135765f7b293aced83`，相对原基线的 binary diff SHA-256 为 `e7df32a6312746a32f9281c3ff127556a8f80fb285b9636b59d6da67bf5d785b`。

- **F1 · closed**。首轮代码在追加父侧 Guardian 时同时报告导入 1 和忽略 1。第二轮的七个顶层用例、十五个子用例均通过。Guardian 计入用量，普通 raw 仍只作佐证。
- **F2 · closed**。以旧版代码播种的合成库显示，原路径和逻辑路径不变的压缩来源在升级后均为 600，保留 Provider。升级前删除或移到归档目录的旧来源仍保留冻结差额，已在上文说明。
- **R2-F3 · P3 · open**。同时取消非执行记录中断和累计区间内的执行记录限制后，原有测试没有识别错误去重。需验证夹在两条执行记录之间的 Guardian 和普通 raw 均使旧差额完整保留。

送复评树 `233e8da31b8127d493c4a3fda4a91db650d02bbf`，相对原基线的 binary diff SHA-256 为 `3f65fb06ffdd54992529ef100d52d91a887a5ac1aaacc644a5efc87a8185df13`。仅在 `TestCodexChunkUnprovenInterval` 新增两个反例，沿用输入 500、缓存 50、输出 100 的完整差额断言和重建对照。生产代码与第二轮相同。

## Review — Round 3

Verdict: PASS

Completion gate: VERIFIED

2026-12-11，Claude Code Opus 5.5 xhigh 独立冷复评最终代码树 `233e8da31b8127d493c4a3fda4a91db650d02bbf`。**R2-F3 · closed**。七个顶层用例和十七个子用例全部通过。同时取消两道区间保护后，恰好新增的两个反例丢失 500 的输入差额并触发断言。恢复后全部通过。生产文件未变，沿用第二轮的升级、构建和静态检查结果。

合成树 `16fcdf52` 包含 PR #138 的 `38d3ee48` 代码，两个账本选集共 34 项通过。未覆盖该 PR 随后的争议副本修订。离线复评未使用真实语料。评审误在源目录执行一次 `git write-tree`，返回已有的基线树 `1027f00b`，未改变源文件或暂存内容。CEv1 `fix:codex-rollout-chunk-parity` 四项准则全部通过。
