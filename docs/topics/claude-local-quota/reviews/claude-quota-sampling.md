---
status: active
topic: claude-local-quota
subject: claude-quota-sampling
---

# 采样与估值评审记录

## Round 1 — 2026-11-28

### 📋 代码评审

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoningEffort high，请求号 `v080-claude-local-quota-t6-review-e11-a1`。作者 Claude Opus 5.5（a1、a2）。
- **Reviewed state**：`f852e479` 之上的未提交候选。
- **Method**：隔离状态目录复现与定向测试。

#### 🔴 必须修复

- **CLQ-T6-R1-F1（P2）**：缺少 `HOME` 时无法取消 Codex 采样。
- **CLQ-T6-R1-F2（P3）**：纯文字采样清零后台节拍。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余范围未见缺陷。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T6-R1-F1 -> repaired in candidate: 主目录解析限定在读取 Claude 缓存的路径。
- CLQ-T6-R1-F2 -> repaired in candidate: 只有文件实质变化才复位。

## Round 2 — 2026-11-28

### 📋 修复复评

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，请求号 `v080-claude-local-quota-t6-rereview-e11-a2`。
- **Reviewed state**：`f852e479` 之上的未提交候选。
- **Method**：真实命令入口与计价夹具复现。

#### 🔴 必须修复

- **CLQ-T6-R2-F1（P2）**：文件结束端点把读数之后的调用计入估值。
- **CLQ-T6-R2-F2（P2）**：首个身份基线之前的密钥重置留下已验证样本。
- **CLQ-T6-R2-F3（P3）**：较新的信封挡住必须执行的文字端点修剪。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余范围未见缺陷。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T6-R2-F1 -> repaired in candidate: 按端点观测时间截止，A11 增补。
- CLQ-T6-R2-F2 -> repaired in candidate: 首次写基线时按密钥清理。
- CLQ-T6-R2-F3 -> repaired in candidate: 修剪不受信封新旧影响。

## Round 3 — 2026-11-28

### 📋 修复复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，请求号 `v080-claude-local-quota-t6-rereview-e11-a3`。
- **Reviewed state**：`dd66413e` 之上的未提交候选。
- **Method**：计价夹具与密钥轮换复现。

#### 🔴 必须修复

- **CLQ-T6-R3-F1（P2）**：结构化端点缺少 `observed_at` 仍估值。
- **CLQ-T6-R3-F2（P2）**：按密钥清理在普通刷新也执行。
- **CLQ-T6-R3-F3（P2）**：窗口校验把 `resets_at` 截断到整秒。
- **CLQ-T6-R3-F4（P2）**：结束读数之后的重置阻止估值。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余范围未见缺陷。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T6-R3-F1 -> repaired in candidate: 返回 `window_unverified`。
- CLQ-T6-R3-F2 -> repaired in candidate: 只在首次基线执行；已有基线的轮换沿用整体失效（A11 裁决）。
- CLQ-T6-R3-F3 -> repaired in candidate: 按原精度判断。
- CLQ-T6-R3-F4 -> repaired in candidate: 文件端点按观测时间限定。

## Round 4 — 2026-11-29

### 📋 修复复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，请求号 `v080-claude-local-quota-t6-rereview-e11-a4`。
- **Reviewed state**：`dd66413e` 之上的未提交候选。
- **Method**：毫秒边界、修剪与读数输出复现。

#### 🔴 必须修复

- **CLQ-T6-R4-F1（P2）**：与结束读数同一毫秒的重置被当作在其后。
- **CLQ-T6-R4-F2（P3）**：修剪丢失已记录的重置证据。
- **CLQ-T6-R4-F3（P3）**：缺观测时间的缓存端点输出探测时间为读数时间。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余范围未见缺陷。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T6-R4-F1 -> repaired in candidate: 同一毫秒视为阻止。
- CLQ-T6-R4-F2 -> repaired in candidate: 活动采样保留证据。
- CLQ-T6-R4-F3 -> repaired in candidate: 文本与 JSON 不输出该时间。

## Round 5 — 2026-11-29

### 📋 修复复评

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoningEffort high，请求号 `v080-claude-local-quota-t6-rereview-e11-a6`。此前 OpenCode 的同一复评（`…-a5`）因额度用尽没有结论，其两条线索由作者复现并修复。
- **Reviewed state**：`dd66413e` 之上的未提交候选。
- **Method**：无基线与有基线的账号切换复现。

#### 🔴 必须修复

- **CLQ-T6-R5-F1（P2）**：较旧的文件端点覆盖较新的普通缓存。
- **CLQ-T6-R5-F2（P2）**：A11 未区分只保存的端点与写入普通缓存的端点。
- **CLQ-T6-R5-F3（P1）**：切回 A 后普通缓存混入 B 的窗口。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余范围未见缺陷。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T6-R5-F1 -> repaired in candidate: A11 改为「采样不混合账号」：不属于当前基线的端点只保存样本。
- CLQ-T6-R5-F2 -> repaired in candidate: 同上，采样不删除普通缓存行。
- CLQ-T6-R5-F3 -> repaired in candidate: 同上。

## Round 6 — 2026-11-29

### 📋 修复复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，请求号 `v080-claude-local-quota-t6-rereview-e11-a7`。作者 Claude Opus 5.5（a1 至 a7）与 Codex（a8）。
- **Reviewed state**：`dd66413e` 之上的未提交候选。
- **Method**：账号在 `/usage` 前后切换的复现与夹具变异。

#### 🔴 必须修复

- **CLQ-T6-R6-F1（P1）**：文字读数取自 B、重读时已切回 A，B 的窗口写入 A 的普通缓存。
- **CLQ-T6-R6-F2（P3）**：无基线用例没有建立待保护的信封。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余范围未见缺陷。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T6-R6-F1 -> repaired in candidate: 文字端点要求前后两次读取都认出账号、相等且等于基线。
- CLQ-T6-R6-F2 -> repaired in candidate: 夹具先写入信封并断言。

## Round 7 — 2026-11-29

### 📋 修复复评

📊 总分 9/10

✅ Verdict: FAIL

- **Reviewer**：Claude Opus 5.5，effort high，冷上下文只读新会话，请求号 `v080-claude-local-quota-t6-rereview-e11-a9`。用户 2026-11-29 指定后续只用 Claude 与 Codex；本轮代码作者为 Codex（a8、a9），更早的代码由 Claude 编写，按「其他 harness 额度不足时新冷会话算独立评审」处理。此前 OpenCode 的同一复评（`…-a8`）断线无结论。
- **Reviewed state**：`dd66413e` 之上的未提交候选。
- **Method**：26 个候选哈希前后一致；21 种登录状态的前后组合矩阵 485 条通过；10 处变异，8 处击杀、2 处存活；定向包测试与 `go vet`。

#### 🔴 必须修复

- **CLQ-T6-R7-F1（P3）**：写入门禁的测试没有覆盖只有一次读取失败的组合，两个会造成串号写入的变异存活；生产代码无缺陷。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余范围未见缺陷。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T6-R7-F1 -> repaired in candidate: 矩阵增加文件缺失与无法解析的前、后、两侧五行；主控在隔离副本验证 M5 击杀 8 条、M10 击杀 4 条。另把 CLI 来源名 `claude local cache` 改为 `Claude local cache`。

## Round 8 — 2026-11-29

### 📋 修复复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoningEffort medium，冷上下文只读，请求号 `v080-claude-local-quota-t6-rereview-e11-a10`；本轮增量作者为 Claude Code 主控。
- **Reviewed state**：`dd66413e` 之上的未提交候选，26 个文件的 SHA-256 清单摘要 `fc6d0015e27d616aa15bb3d0ff89f104d703020d1fc5ed36b43f8f2688af6ceb`。
- **Method**：26 个候选哈希匹配；核对读取失败两条分支与各行预期；`TestSampleClaudeAccountWriteGate` 独立通过。

#### 🔴 必须修复

无开放发现。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

R7-F1 已闭环；生产代码与第 7 轮审定状态一致（仅 CLI 来源名大小写改动）。

#### 📝 总结

任务 6 审定通过。

完成门禁：NOT_VERIFIED
