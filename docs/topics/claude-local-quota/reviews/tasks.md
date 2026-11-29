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

## Round 3 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R6）

📊 总分 5/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，冷上下文只读，请求号 `v080-claude-local-quota-docs-review-e11-a6`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4a9181c2b05cc753ca08ea5986b24001249381b73cdf876f5cae5e2ffbddc3fb`。
- **Method**：同批评审六份文档与原型，每份单独给结论；六份文档评审前后内容一致；文档检查、原型单测 25/25、四态 CLI 标本逐字符比对。

#### 🔴 必须修复

- **CLQ-DOC-R6-F7（P2）**：任务 6、7 验收未覆盖新增契约。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余内容与已审定状态一致。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R6-F7 -> repaired in candidate: 补齐采样账号组合、App Group 到期与时间线验收。

## Round 4 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R7）

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a7`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4f7859f65d586248896062d6a79b46cb3dbd47dc7ced3d565a50e8bf12a9eca8`。
- **Method**：核对 R6 闭环；原型单测 33/33，浏览器契约页 190/190，另做身份关联、宽度切换、提示删除三项定向验证。

#### 🔴 必须修复

- **CLQ-DOC-R7-F7（P3）**：缺五、六窗与超容量验收。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R7-F7 -> repaired in candidate: 补齐并要求记录临界行数。

## Round 5 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R8）

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a8`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4f6919e7537ea719c19532c99d10b850e87b2359451cc65ca0f08c59837f1b3e`。
- **Method**：核对 R7 闭环；105 个原型文件 Git blob 匹配；文档检查与原型单测 33/33；直接调用百分比函数复现精确半位差异。

#### 🔴 必须修复

- **CLQ-DOC-R8-F7（P3）**：未要求把实测值写回 Widget UX。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R8-F7 -> repaired in candidate: 补上。

## Round 6 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R9）

📊 总分 8/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a9`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`tasks.md` blob `a3524ec3e2901e6dc5bc72b243169c8e55ff53ed`（评审矩阵打勾之前）；原型 manifest `1523ccaf4f8ee8ddc706e7730bd7362f1c42de576bae72c8e2865a83167b3d2b`。
- **Method**：核对 R8 闭环；六份文档 SHA-256 与 105 个原型文件 Git blob 匹配；文档检查与原型单测 33/33。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED

## Round 7 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R10）

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a10`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`tasks.md` blob `a3524ec3e2901e6dc5bc72b243169c8e55ff53ed`（评审矩阵打勾之前）；原型 manifest `1523ccaf4f8ee8ddc706e7730bd7362f1c42de576bae72c8e2865a83167b3d2b`。
- **Method**：核对 R9 三项闭环与 Widget 实测行数表（与原生布局测试输出的中英文阈值逐项吻合）；六份文档 SHA-256 匹配；文档检查通过。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余内容与已审定状态一致。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED

## Round 8 — 2026-11-29

### 📋 套餐胶囊与关联共用窗口条件的复评（批次 R11）

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a11`；本轮作者为 Claude Code 主控。评审方执行过一次本地 Codex 记忆关键词搜索，没有命中，结论未使用。
- **Reviewed state**：`tasks.md` blob `09fbc0f9fa5f10ebdf9da6510d54a816f0f78b2e`；原型 manifest `55dc07c03e38d449e9646c662a2de36a514b93b97d1f01b61022e6da56ef589a`。
- **触发原因**：任务 7 第 3 轮评审发现没有窗口时身份侧套餐胶囊与关联文案矛盾；主控裁决两者共用同一条件。本文档：只有评审矩阵变化，任务 7 验收与新规则相容。
- **Method**：六份文档与 105 个原型文件哈希匹配；文档检查通过，原型单测 34/34；核对 Codex 与 Claude 对称、与 A6 及降级表一致。浏览器契约页由主控执行（菜单栏 111/111；小组件 56/64，8 项为既有参数失败）。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

规则在各文档与原型中表述一致。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED

## Round 9 — 2026-11-29

### 📋 批次 R15 复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort low，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a15`；本轮作者为 Claude Code 主控。
- **Reviewed state**：`tasks.md` blob `9f87286a31c0c3453deb3b56f295a883ecb72891`；原型 manifest `ea22c8b849580f5c7c556b54ae74e72f0618849285971d8725cb6f4cf91b4d61`。
- **Method**：哈希匹配，文档检查通过。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

状态矩阵任务 7 勾选，正文未变。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED
