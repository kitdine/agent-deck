---
status: historical
retired: 2026-12-19
topic: macos-widget-readability
subject: client-comparison
---

# XL 客户端用量对比卡评审

## Round 1 — 2026-12-11

Verdict: FAIL

Completion gate: FAILED

Claude Opus 5.5 high 独立冷评。基线 `3bce8407`，17 个已跟踪文件与一个新文件的综合差异 SHA-256 为 `532bdc9af5e6b8cc4f19500f90a27b9590901be4ba6d0c189e06752a14fb0924`。评审未给数值评分。两次隔离 Debug 运行的 55 个指定 XCTest 均执行并通过。注册与期间参数、同代发布、v1 兼容、读数状态、时间边界、刷新集合及现有五卡行为通过核对。

**MWR-COMPARE-R1-F1 · P3 · open**。用量数据族整体不可用时，`ClientComparisonText.reason` 对 `.usageUnavailable` 不返回原因，对比卡还沿用面向单客户端选择的中文标题。生产端在用量读取失败时确实可发布该状态。三端行均须显示并朗读「该端用量数据不可用」及「数据未读到」或相同含义的双语文案。测试用真实 XL 渲染路径检查三行，保留既有卡片共享文案。

上述通过项以代码与 Intel Debug 隔离验证为限。真实卡面、系统编辑器、单色呈现及 VoiceOver 留待 RC。

## Round 2 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷复评确认基线 `3bce8407b57f81d97a0d21125073243900357aae`，综合候选 SHA-256 为 `6acefc241b3b3e2f41f6bf2d7455ea6f64618bbf684c2dcb438a60e726319d6a`。F1 只修改对比卡行文案、双语键及新增渲染断言。判定的五项准则均通过。

**MWR-COMPARE-R1-F1 · closed**。用量数据族不可用时，三端各自显示标题和原因。中英文的末级视图与无障碍文本来自同一组值，其他不可用原因和旧卡文案继续沿用。隔离 Debug 构建及三项定向 XCTest 均成功，零失败、零跳过。仅在私有副本换回 R1 的视图后，运行退出 65，新增方法在中英文三端上各命中标题及原因断言，共 12 处失败；另外两个方法通过。该变异确认新增断言能区分旧行为。一次先前的启动因工作目录错误未进入构建，修正后的运行已验证并清理本次登记。

R1 的同代读数、v1 兼容、趋势边界及刷新结果按未受影响范围复用。新测试覆盖原生渲染的无障碍文本；系统卡面、编辑器、单色模式、原位升级和 VoiceOver 留到 RC。
