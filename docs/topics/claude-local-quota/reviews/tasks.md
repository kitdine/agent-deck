---
status: active
topic: claude-local-quota
subject: tasks.md
---

# Tasks Review

## Round 1 — 2026-11-28

### 📋 任务拆分评审

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，冷上下文只读，请求号 `v080-claude-local-quota-tasks-review-e11-a1`；与三份界面文档的最终复核同批评审，各自给出结论。作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`tasks.md` blob `bdf7e740f6ff7ffffab347d537597b07e34e8040`；依据 `requirements.md` blob `a12bad27a978ca7dedec282bde565d11748e4f21`、`architecture.md` blob `b4247e3451ef38769731bca0831d0cc0699d946d` 与三份界面文档；代码基线 `main` `47973047c6d031f7b8803ebd76f6e3228e368333`。
- **Method**：逐项核对架构 A1–A14、需求验收条目与 G1–G7 的覆盖；在基线上核对各任务列出的文件与符号；按 L0–L4 矩阵核对验收等级；核对文档集；运行 `bash scripts/check-topic-docs.sh claude-local-quota` 与 `python3 scripts/check-docs.py`，均通过。

#### 🔴 必须修复

- **CLQ-TASKS-R1-F1（P2）**：任务 3 列出的 `internal/desktop/alerts.go` 在基线上不存在，提醒中的失败取代位于 `internal/quota/alerts.go:203`。
- **CLQ-TASKS-R1-F2（P2）**：基线 `internal/desktop/subscription.go:253` 对无窗口、未失败的客户端一律输出 `never_probed`，包括已失效（`QuotaContext` 非空）的情形；A9 要求已失效时 `failure` 为 null、`reset_allowance_reason` 与 `plan_reason` 为 `not_reported`，这一投影桌面与 CLI 共用。任务 3 拥有该文件却没有列出这项，任务 5 声称负责 A9 取值表但只改 `cmd/agentdeck/quota.go`，而任务 7 与任务 5 并行。
- **CLQ-TASKS-R1-F3（P2）**：Widget UX 规定的 Claude 专属容量上限需要修改 `WidgetDomain.swift` 的 `quotaWindows(for:family:)`（基线对 medium 与 large 返回全部窗口），任务 7 只在验收中提到上限，文件边界没有它；来源名称的本地化位于 `DesktopCopy.swift` 与 `Localizable.xcstrings`，也未列出。
- **CLQ-TASKS-R1-F4（P2）**：任务 2 改身份观测与 `auth status` 兜底，却没有列出 `refresh_schedule.go` 的 `runGuardedClaude`、`claude_identity.go` 与 `identity_transition.go` 的 `ApplyClaudeIdentity`，且写成修改 `identity_secret.go`，实际 `deriveClaudeComparison` 已接受通用参数、只需调用方改传输入。任务 6 没有列出 `sampleEndpoint` 所在的 `sample_store.go`、`sample_read.go`，以及现在传空 `home` 的 `cmd/agentdeck/quota_sample.go` 与 `internal/desktop/quota_sample.go`。
- **CLQ-TASKS-R1-F5（P2）**：任务 6 改动带跨进程锁的 `Sampler.publish`，并持久化派生的账号摘要与密钥标识，属于并发与隐私边界，按矩阵应为 L3，现为 L2，且缺少 `-race` 与隐私断言。
- **CLQ-TASKS-R1-F6（P3）**：按文档流程，最终界面对齐改动了已审定的内容时，不得沿用框架阶段的 Review 勾选；`ux/cli.md` 本批未通过最终复核，矩阵仍为 `[x]`。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

文档集与矩阵格式正确；A1–A14 与 G1–G7 均有归属（G2、G4 归任务 2，G3、G6 归任务 3，G1、G5、G7 归任务 4，A14 归专题收尾）；没有超出需求、架构与界面的范围；其余引用的文件与符号在基线上都存在。

#### 📝 总结

覆盖完整，但文件边界有缺口与一处错位，一个任务的验收等级偏低。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-TASKS-R1-F1 -> repaired in candidate: 任务 3 改为 `internal/quota/alerts.go`。
- CLQ-TASKS-R1-F2 -> repaired in candidate: 已失效状态的无窗口取值归任务 3，写在 `internal/desktop/subscription.go` 的共用投影中并补验收条目；任务 5 只负责 CLI 规则 5 的内存投影取值。
- CLQ-TASKS-R1-F3 -> repaired in candidate: 任务 7 增加 `WidgetDomain.swift` 的 `quotaWindows` 容量上限与选取顺序（Codex 照旧），以及 `DesktopCopy.swift` 与 `Localizable.xcstrings`。
- CLQ-TASKS-R1-F4 -> repaired in candidate: 任务 2 增加 `runGuardedClaude`、`ApplyClaudeIdentity`、`ProbeIdentity` 与 `classifyClaudeIdentity`，比较值写明沿用 `deriveClaudeComparison`；任务 6 增加 `sample_store.go`、`sample_read.go`、`cmd/agentdeck/quota_sample.go` 与 `internal/desktop/quota_sample.go`。
- CLQ-TASKS-R1-F5 -> repaired in candidate: 任务 6 改为 L3，增加三个包的 `-race` 与样本中无原始标识的隐私断言。
- CLQ-TASKS-R1-F6 -> repaired in candidate: `ux/cli.md` 的 Review 取消勾选，待其最终复核通过；菜单栏与 Widget 本批最终复核通过，保留勾选。

修复候选：`tasks.md` blob `42e55d214f5ed8c7f6fc064eea67d5fa023172fd`，`ux/cli.md` blob `d288188b75c009464fed01e1bfe7abdb2d541172`。

## Round 2 — 2026-11-28

### 📋 任务拆分复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文会话，只读，请求号 `v080-claude-local-quota-tasks-rereview-e11-a2`；与 `ux/cli.md` 的复评同批，各自给出结论。
- **Reviewed state**：`tasks.md` blob `42e55d214f5ed8c7f6fc064eea67d5fa023172fd`；依据与代码基线同第 1 轮。
- **Method**：逐项核对第 1 轮六项发现的修复与基线代码；复核 42 处引用的路径与符号在基线上都存在；检查修复后任务之间的文件归属、依赖与并行顺序；运行 `check-topic-docs.sh`、`check-docs.py` 与 `check-review-records.py`，均通过。

#### 🔴 必须修复

无开放发现。CLQ-TASKS-R1-F1 至 F6 均已关闭，没有新发现。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

已失效状态的无窗口取值归任务 3 后，任务 5 与任务 7 的依赖成立；Go 文件按任务 2、3、4、5/6 顺序归属，Swift 文件在任务 4 与任务 7 之间不重叠。

#### 📝 总结

任务拆分与文档集审定通过。

完成门禁：NOT_VERIFIED

格式检查与独立评审证据随设计文档提交后补记。
