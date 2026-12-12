---
status: historical
retired: 2026-12-11
created: 2026-12-11
---

# 缺陷：首批发布测试在午夜首分钟访问空的用量投影

Beads `ad-bug-serving-first-batch-empty-index`，v0.10.0，Lane A，仅修测试。

## 现象

主线 `159f1bdaeb268fabc98ccb9e02bec9288de14d28` 的 [Go race (1)](https://github.com/kitdine/agent-deck/actions/runs/48896775994/job/150380206235) 在 `internal/scanruntime/serving_test.go:103` 访问空切片。工作流于 00:09 UTC 集中打印失败日志，未记录该用例实际取样时刻。以下复现解释一种确定可达的失败路径，不能据此认定该次 CI 只有这个原因。

## 根因

测试按运行时刻减一分钟生成首批事件。在本地午夜第一分钟，这个事件属于昨天。首批只覆盖两个来源之一，无法证明今天用量为零，因此展示不可用，`Scopes` 为空。测试尚未访问周期条目就已越界。UTC 00:00:59 的普通运行与竞态运行都能复现，00:01:00 的对照通过。

## 修复边界

仅修改 `TestServingFirstBatchPublishesBeforeHistoryAndRetainsFullInventory`。首批事件及文件修改时间固定在本地中午，扫描和读取快照共用 30 秒后的时钟。索引前检查用量可用性、范围及周期条目，失败时释放阻塞的历史批次并报告具体缺项。保留既有超时和同步条件。生产逻辑未改动。

## 验证

单文件代码树 `06f94d5dc27059e812e2392a247679d5a0c0bbae`，相对基线的常规 binary diff SHA-256 为 `ca8e55e0185325008ca5037dfe2dfc66ca7f397734c5ff03e83d2656ce34db3d`。

使用隔离 HOME 和合成来源运行 `scripts/run-go-test.sh ./internal/scanruntime -run '^TestServingFirstBatchPublishesBeforeHistoryAndRetainsFullInventory$'`，普通及定向 `-race` 均通过。历史阻塞期间，首批覆盖为 partial 1/2，用量为 28 tokens，会话不可用。释放后两域均完成，最终覆盖完整且已提交两个来源。

私有对照覆盖 UTC+14 的 23:59:59 以及 UTC 的 00:00:59、00:01:00。同日样本均通过。前一日事件、空范围和空周期条目分别触发明确断言，无越界。定向 vet、格式与空白检查通过。

## Review — Round 1

Verdict: PASS

Completion gate: VERIFIED

2026-12-11，Codex GPT-6.3 Astra high 对 OpenCode 的单文件候选 `06f94d5d` 独立冷评。保留历史批次阻塞和释放、原有超时、首批 28 tokens、会话不可用和最终完整覆盖断言。UTC+14 及本地午夜首分钟的同日样本通过，前一日对照明确报告用量不可用、范围数为零，无越界。空周期保护经代码核实，沿用作者定向竞态检查结果。未发现阻塞问题。CEv1 `fix:serving-first-batch-empty-index` 在上述测试候选上四项通过。未运行全套测试。
