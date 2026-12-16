---
status: historical
retired: 2026-12-16
topic: antigravity-t3-acp-source
subject: requirements.md
---

# requirements.md 评审记录

## Round 1 — 2026-12-09

### 📋 独立评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-agy-acp-design-review-01`。Antigravity 在独立冷上下文只读评审，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code。工作区 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，即产品代码基线。 送审文档 blob `bb566a7fb1fb3cd31566ca4e8a9c26a2127ae79c`。

需求覆盖了来源记录列出的全部受影响面，四项用户已定口径均已落实，没有把已决定的事写成待定。两项 P2 阻塞。

### 🔴 待修复发现

- **AAS-REQ-R1-F1 · P2 · open**。`requirements.md:65` 的需求 16 与 `:119` 的验收行称实例目录名只可能留在来源失败缓存里，且只在该根不可读期间。基线经 `internal/scanruntime/serving.go:39-43` 到 `internal/store/source_coverage.go:84-86`，会把不可读来源的路径写入核心库与会话库两处的 `source_domain_checkpoints.source_path`。`internal/store/source_failures.go:41-52` 按用量与会话两个消费端分别保存，只跑单域扫描时另一端的键会残留。`internal/backup/backup.go:272-325` 导出便携备份时不清理这两处，不可读期间的备份会带出实例目录名，与需求 14 冲突。关闭条件：二选一。推荐让不可读 ACP 根在进入来源路径、失败缓存和覆盖检查点之前就不携带原始实例目录名，使用不可逆的摘要路径键；或修订需求 16、需求 14 与验收条件，准确界定检查点、双域清理与备份清理的边界。
- **AAS-REQ-R1-F2 · P2 · open**。`requirements.md:60` 的需求 11 与 `:118` 的验收行写 ACP 根的变化「不触发额度相关动作」。现行契约 `docs/specs/cli-design.md:2790`、`2801-2802` 规定来源变化入队的完整刷新会经过共享的周期额度门禁，这与 Codex、Claude 和原生 Antigravity 一致；与之独立的是监听器直接回调的本地额度重检。验收行又把「对 ACP 路径给出目录」写成预期，而基线 `apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:202-206` 的目录事件会同时触发额度重检。关闭条件：写明 ACP 路径的文件、目录与丢事件恢复都不触发监听器的直接额度重检，不新增 ACP 额度读取；它触发的完整刷新沿用现有共享周期额度门禁。
- **AAS-REQ-R1-F3 · P3 · open**。`requirements.md:27` 同一句里总数 4,367 条与 11 月 3,643 条加 12 月 726 条之和 4,369 条相差 2 条。关闭条件：注明差异来源或统一为同一次快照。
- **AAS-REQ-R1-F4 · P3 · open**。`requirements.md:57` 的需求 8 写「摘要库或日志暂时不可读」，`:115` 的验收行只列摘要库不可读。关闭条件：验收行补上根目录与日志不可读时的隔离验证点。

### 证据与未审范围

只读核对了文档全文、`docs/specs/cli-design.md` 的相关条款、版本常量，以及上面引用的代码。只看了 T3 的 Antigravity 目录结构、文件名与大小，没有读会话正文，因此没有独立复算文档里 2026-12-08 的规模读数。未运行产品与测试。

### 下一步指令

修复：antigravity-t3-acp-source / requirements.md, architecture.md, tasks.md

## Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-agy-acp-design-rereview-02`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high。初稿作者是 Claude Code 的 Claude Fable 5.2，本轮修订作者是 Claude Code 的 Claude Opus 5.5。工作树 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，送审文档 blob `f50be342e70226d54ff145dbedd3ee8d18538cfe`。

### 上一轮发现的处置

- **AAS-REQ-R1-F1 · P2 · closed**。`requirements.md:45`、`70`、`72-78`、`133` 改用不可逆的记录键，写明实例目录名在任何时刻都不进入两库来源路径、覆盖检查点、失败缓存、指纹、设置、输出与归档，与 `internal/store/source_coverage.go:84-103`、`internal/store/source_failures.go:41-52`、`internal/backup/backup.go:272-325` 的行为对齐。第 16 项按用户 2026-12-09 的决定界定了范围：只约束从目录结构派生的数据，会话内容原样保存。
- **AAS-REQ-R1-F2 · P2 · closed**。`requirements.md:47`、`67`、`69`、`132` 写明 ACP 路径的文件事件、目录事件与丢事件恢复只请求来源变化，不触发直接的本地额度重检，与 `docs/specs/cli-design.md:2790`、`2798-2802` 及 `apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:189-220` 一致。
- **AAS-REQ-R1-F3 · P3 · closed**。`requirements.md:27` 只保留总数与大致比例，`34` 注明差额来源没有记录，读数不作为验收期望。
- **AAS-REQ-R1-F4 · P3 · closed**。`requirements.md:64` 与验收表 `129` 补齐了根整体不可读、摘要库不可读、摘要库扫描途中变化、`brain/` 不可读与单个日志不可读的隔离验证点。

### 🔴 新发现

- **AAS-REQ-R2-F1 · P2 · open**。位置：`requirements.md:68`、`78`、`133`。文档写不可读的 ACP 根在诊断的 `source` 分组里显示名字 `antigravity-acp`。源码 `internal/doctor/doctor.go:614-624` 在汇总前把路径清空，`doctor` 与 Desktop 健康只输出检查名 `source`、资源 `transcript`、原因码与计数，不显示任何路径或文件名，见 `docs/specs/cli-design.md:1410-1412` 与 `internal/doctor/rollout_test.go:42-50`。显示末级名字的是扫描警告（`cmd/agentdeck/main.go:1849-1856`）与 `store.SourceIssues`。关闭条件：在第 12、16 项与验收表对应行区分两处渲染面。

### 证据与未审范围

只读通读需求全文与 Round 1 记录，核对了上述源码与契约行。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh antigravity-t3-acp-source`、`bash scripts/check-whitespace.sh` 均退出 0。没有运行产品与测试，没有读取真实本机状态或会话内容，没有复算规模读数。

## Round 3 — 2026-12-09

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-agy-acp-design-rereview-03`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high。本轮修订作者是 Claude Code 的 Claude Opus 5.5。工作树 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，即已发布的 v0.9.0 的标签提交，送审文档 blob `167ece4222806ed3633bd7ce4e94d13eb104d176`。

### 上一轮发现的处置

- **AAS-REQ-R2-F1 · P2 · closed**。`requirements.md:68`、`78`、`133` 按三种渲染面分写，全文没有旧说法残留：
  1. 扫描类命令的警告与存下的 `store.SourceIssues` 给出分类 `transcript`、末级名字 `antigravity-acp` 与原因码，与 `cmd/agentdeck/main.go:1849-1856`、`3195` 及 `internal/ingest/source_failure.go:19-49`、`internal/store/source_failures.go:54-71` 一致。
  2. `doctor` 与 Desktop 健康只给出检查 `source`、资源 `transcript`、原因码与计数，不含路径，与 `internal/doctor/doctor.go:614-624`、`internal/desktop/desktop.go:924-945`、`1086-1112` 一致。
  3. `watch` 事件只带原因码，与 `internal/watch/watch.go:24-32`、`115-156` 一致。

`requirements.md:9` 的基线描述已同步为已发布的 v0.9.0 的标签提交。

### 新发现

无。

### 证据与未审范围

核对了上述文档行与源码行，三项文档检查均退出 0。未改动的章节沿用前两轮结论。没有运行产品或测试，没有读取真实本机状态或会话内容。CEv1 门禁待架构与任务矩阵通过后与整套设计文档一并登记。
