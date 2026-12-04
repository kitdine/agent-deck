---
status: historical
retired: 2026-12-01
topic: v0-8-0-contract
subject: v0-8-0-contract
---

# 版本终止收尾评审记录

任务 2 的版本验收没有执行（见 [tasks.md](../tasks.md) 的「终止」）。本记录只覆盖 PR #102 的收尾文档：合约归档、状态与路线图、`cli-design.md` v42 的额度测量与估值契约。

## Round 1 — 2026-12-01

### 📋 收尾文档评审

✅ Verdict: FAIL

- **Reviewer**：Codex GPT-6.2 Sol，`reasoningEffort` low，冷上下文只读新会话。作者为 Claude。评审方未给出分数。
- **Reviewed state**：提交 `e446d741be8faa1d1f93697d850d8f0bd6dfba99`，tree `875e487a83790ef0011a9e01ed13ea17941d0f19`，父提交 `772b3c92`。
- **Scope**：该提交的文档改动，以及分支相对 `origin/main` 的 12 个文档路径。

#### 🔴 必须修复

- **V080-CL-R1-F1 (P2)** — v42 写成探测失败一律保留活动测量。认证失败会清除该客户端的样本，随后仍可返回 `probe_failed`；确认换号还会清除最近完成的样本。
- **V080-CL-R1-F2 (P2)** — 重复操作与 `measurement_conflict` 写得过宽：重复 `start` 只复用同会话的活动样本；重复 `finish` 可复用仍保留的完成样本，即使另一会话正在测量；`cancel` 没有匹配样本时直接成功。缺少 `session_not_found`（退出码 1）。
- **V080-CL-R1-F3 (P2)** — 归档记录含带用户名的本机绝对路径，以及两处个人周额度百分比。

#### 🟡 建议改进

- **V080-CL-R1-F4 (P3)** — 估值公式与输出字段不精确：分子范围、上下界条件、`before` / `after` 与 `observed_delta_pp` 的独立条件、`started_at` / `finished_at` / `currency`，以及「金额从不存储」的范围。
- **V080-CL-R1-F5 (P3)** — Claude 样本条：只有实际探测才运行 `/usage`，非解析类错误提前返回；覆盖率应使用枚举 `portion` 并保留 `unknown`。

#### 🟢 已满足的部分

PR #91 至 #98、#100 的归属与合并记录一致；四份修复记录的评审树与对应合并树相同；终止、版本验收未执行、Claude 额度的操作者门禁与 WidgetKit 验收未执行的边界一致。

#### 📝 总结

核对了 CLI 入口、采样读写、估值、SQLite 触发器、备份与恢复、专题架构和手册。`check-docs.py`、`check-topic-docs.sh --archive v0-8-0-contract` 与 `git diff --check` 通过。没有运行测试，没有查询 Beads 或发布门禁。

完成门禁：NOT_VERIFIED

#### 处置

- V080-CL-R1-F1 -> repaired in candidate: 区分普通探测失败与认证失败、确认换号、确认非官方路由。
- V080-CL-R1-F2 -> repaired in candidate: 按动作写明复用、冲突与取消条件，补 `session_not_found`。
- V080-CL-R1-F3 -> repaired in candidate: 删去路径与百分比，保留结果与独立性说明。
- V080-CL-R1-F4 -> repaired in candidate: 补全分子、上下界、可选字段与存储范围。
- V080-CL-R1-F5 -> repaired in candidate: 写明失败路径与覆盖率取值。

修复候选为提交 `02a2f7adf212f992647d10d5f7223a59957aed17`。

## Round 2 — 2026-12-01

### 📋 收尾文档复评

✅ Verdict: FAIL

- **Reviewer**：Codex GPT-6.2 Astra，`reasoningEffort` low，冷上下文只读新会话。作者为 Claude。评审方未给出分数。
- **Reviewed state**：提交 `02a2f7adf212f992647d10d5f7223a59957aed17`。
- **Scope**：Round 1 各项的关闭情况、三条额度契约与代码的逐句核对、分支相对 `origin/main` 的文档差异。

#### 🔴 必须修复

- **V080-CL-R2-F1 (P2)** — 重放前先检查认证和路由；检查可以删除测量并返回错误。同会话已有新一轮活动测量时，`finish` 会完成新一轮。契约缺少这些条件。

#### 🟡 建议改进

- **V080-CL-R2-F2 (P3)** — 覆盖率的「a call」范围过宽，只应看选中会话的调用。

#### 🟢 已满足的部分

V080-CL-R1-F1、F3、F4、F5 核实关闭；F2 除重放条件外关闭，余下部分由 V080-CL-R2-F1 承接。

#### 📝 总结

静态核对了错误映射、采样分派与失效、缓存重读、窗口估值、SQL 双槽与触发器、备份清理，以及变更文件中的 92 处仓内链接。没有运行测试或构建，外部发布页与安装状态未核验。

完成门禁：NOT_VERIFIED

#### 处置

- V080-CL-R2-F1 -> repaired in candidate: 采用评审给出的重放条件原文。
- V080-CL-R2-F2 -> repaired in candidate: 采用评审给出的覆盖率原文，补上「端点无法排序」一种情况，并保留原契约「无法与端点排序的调用被排除」。
- V080-CL-R1-F2 superseded by V080-CL-R2-F1。

修复候选为提交 `c9b232ebfb4790b75bda7746804ab06bcc5d51c7`。

## 终止处置 — 2026-12-01

用户指示 PR #102 不再做代码评审，文档相关 CI 通过后直接合并。因此 Round 2 的修复、其后的 Beads 引用更正与本记录没有再次独立评审，本记录没有 PASS 结论，也没有 CEv1 门禁结论。
