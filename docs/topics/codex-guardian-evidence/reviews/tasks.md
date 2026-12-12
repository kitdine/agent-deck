---
status: active
topic: codex-guardian-evidence
subject: tasks.md
---

# Guardian 任务分解评审

## Round 1 — 2026-12-12

### 📋 报告读取边界与任务覆盖评审

📊 综合评分 8/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**CGE-TASKS-R1-F1 · P2 · open**。第 8 项未列入 `internal/usage/signals_metrics.go`。非交互统计在取得用量后调用 `scopedSignals`，默认包含工作流指标。`WorkflowMetrics` 的会话起点与工具调用查询分别在第 270、316 行通过 `s.Store.DB.QueryContext` 读取，不能复用报告事务。没有会话索引时，`scopedSignals` 直接调用读取回调，缺少跨库版本复核。如果其间提交新用量、已分类回合和编辑记录，报告可能同时给出旧用量和新工作流指标。

💡 第 8 项纳入这两处查询的事务传递及必要的筛选回调，保留原指标算法。增加无索引、有索引及并发提交对照，验证工作流、用量、覆盖与警告一致。第 10 项仅负责接通已经验证的路径。

### 🟡 建议改进

无其他发现。

### 🟢 已核实的行为

文档集合、UX 不适用、12 项依赖、统一切换、旧格式空事实约束、缓存失效、恢复与成本验证均有相应任务。核对 61 个既有测试名，#139 变基前后用量代码一致，C3 键集比较及允许的原因变化条件相符。

### 📝 证据与边界

基线 `395f5330213255a68f2ce58f53b764280b16f706`，需求 `c16a5df60aab73a0131077d84b7b2cd96eb61888`，架构 `d4b14d03195ccb39e410769ccabcf07435f698d3`，任务 `5779cd6a0a91315601fb7b35ee5d7252536062b5`。独立 Codex 6.3 Astra xhigh 冷评，主控核对 `cmd/agentdeck/main.go`、`session_origin.go`、`internal/usage/signals_report.go`、`signals_metrics.go` 和 `internal/sessionorigin/selection.go` 的调用顺序。反例基于静态路径，未运行产品。

私有候选树 `d3c8e4c669bb60db5affcf24b3b87fcc20b77a8c` 通过 Python 3.15.2 文档、专题集合、链接、空白和差异检查。模拟单格勾选得到 `96f5630c40bfe741b7d3349e67d1197578c6e64e`，已逐字节恢复。原 Review 保持未勾选。CEv1 对该稿返回 `missing_work_unit`。

### 后续安排

修复：codex-guardian-evidence / tasks.md / CGE-TASKS-R1-F1

## Round 2 — 2026-12-12

### 📋 工作流指标与同一报告快照复评

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**CGE-TASKS-R1-F1 · P2 · closed**。第 8 项已纳入 `signals_metrics.go` 的会话起点和工具调用查询，复用报告的核心库只读事务并保留原有指标算法。筛选范围仍只作用于信号。

### 🟡 建议改进

无。第 10 项只接通已验证的实现，第 8 项须先验证并发条件下的一致性。

### 🟢 已核实的行为

`Reader.Select` 调用回调前已提交自身的核心库读取。回调内可重取完整报告，窗口或版本变化时丢弃该次结果并有界重试。无会话索引、正常筛选及允许回退时都要求统一读取。新增对照分别在用量读取后及两次工作流查询之间提交变化，并覆盖单连接读池，能检查混用快照及重入等待。

### 📝 证据与边界

独立 Codex 6.3 Astra high 冷复评，基线 `395f5330213255a68f2ce58f53b764280b16f706`。任务 `1eba4fac25c82f53aa8ab895e97c7736b16a0989`，首轮记录 `a26253a0e6c6061b3562af57a0401567113ade00`。Python 3.15.2 私有候选树 `7f91127411b754f1b52eecf11a2a64c48177ed59` 通过文档、专题集合、指定评审记录、链接、差异及空白检查。模拟勾选单格后为 `7eb666ee041597fa033946f9d4c50d028d311aac`，还原后与候选完全一致。主控核对实际单格树相同，文档态 CEv1 四项通过。

本轮只复核修订和直接交互。首轮未勾选的旧稿对象在本地不可用，其余结论按第一轮记录复用。未运行产品或真实数据，未将旧草稿纳入交付。
