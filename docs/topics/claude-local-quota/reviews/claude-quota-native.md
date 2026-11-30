---
status: active
topic: claude-local-quota
subject: claude-quota-native
---

# 原生额度界面评审记录

## Round 1 — 2026-11-28

### 📋 代码评审

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoningEffort high，请求号 `v080-claude-local-quota-t7-review-e11-a1`。作者 Claude Opus 5.5（a1–a7）。
- **Reviewed state**：`dd66413e` 之上的未提交 Swift 候选（统一卡片之前）。
- **Method**：只读核对代码、测试与作者日志。

#### 🔴 必须修复

- **CLQ-T7-R1-F1（P2）**：Widget 页脚使用已隐藏窗口的时间，旧快照缺少每窗时间时没有回退。
- **CLQ-T7-R1-F2（P2）**：默认边距下 medium 单窗口的大号百分比越出内容区，测试只记录不断言。
- **CLQ-T7-R1-F3（P2）**：窗口行在最小字号仍超宽时截断或溢出。
- **CLQ-T7-R1-F4（P3）**：裁减顺序把显示名当作共享窗口标志。
- **CLQ-T7-R1-F5（P3）**：未知来源使菜单栏卡头丢失读取时间与过期标记。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

线上取值的容忍解码、关联与来源名称符合契约。

#### 📝 总结

返工 a8；随后按用户 2026-11-29 决定改为统一卡片（a9–a13）。

完成门禁：NOT_VERIFIED

## Round 2 — 2026-11-29

### 📋 统一卡片复评

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，冷上下文只读，请求号 `v080-claude-local-quota-t7-rereview-e11-a2`。作者 Claude Opus 5.5（a8–a10）与 Codex `gpt-6.2-sol`（a11–a13）。
- **Reviewed state**：`dd66413e` 之上的未提交候选，15 个文件的 SHA-256 清单摘要 `cee61c2a89fcf9511e82ced7fb9a7b90feefefe334828d792c71d82801f3e6ae`。
- **Method**：候选哈希在复评前后一致；只读核对代码、测试、渲染与作者日志；没有运行测试。

#### 🔴 必须修复

- **CLQ-T7-R2-F1（P2）**：App Group 可以发布已过期的登录套餐。
- **CLQ-T7-R2-F2（P2）**：刷新请求时刻及之后的套餐到期没有时间线条目。
- **CLQ-T7-R2-F3（P3）**：280 pt 登录区的分隔点盖在组织首字上。
- **CLQ-T7-R2-F4（P3）**：单值登录套餐在窄卡内换行。
- **CLQ-T7-R2-F5（P2）**：未知额度原因使整份快照解码失败。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

CLQ-T7-R1-F1 至 F5 closed：页脚取实际绘制的窗口；按可用尺寸约束大号百分比并断言边距；长名让位于倒计时、百分比与进度条；按稳定键保留共享窗口；未知来源保留时间与过期标记。

#### 📝 总结

返工 a14。

完成门禁：NOT_VERIFIED

## Round 3 — 2026-11-29

### 📋 第三轮复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Claude `claude-opus-5-5`，effort high，冷会话只读，请求号 `v080-claude-local-quota-t7-rereview-e11-a3`。增量作者 Codex `gpt-6.2-sol`（a14）。
- **Reviewed state**：`dd66413e` 之上的未提交候选，17 个文件的 SHA-256 清单摘要 `a1edf1fbdf9783a63f12ca5f51cffe903870057129c80bdc1c72b99d2a2e82e6`。
- **Method**：候选哈希一致；逐像素核对渲染，只读核对代码与测试；完整 macOS 测试由主控运行（exit 0）。

#### 🔴 必须修复

- **CLQ-T7-R3-F1（P2）**：语义比较包含 `current_until`，每 30 秒重载一次额度 Widget。
- **CLQ-T7-R3-F2（P3）**：倒计时文案与契约不符。
- **CLQ-T7-R3-F3（P3）**：刚刚读取的文案与契约不符。
- **CLQ-T7-R3-F4（P3）**：身份侧套餐胶囊与关联的条件不一致（无窗口时）、套餐提示行的次序、`—` 占位的情形。
- **CLQ-T7-R3-F5（P3）**：分隔点像素测试余量不足。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

CLQ-T7-R2-F1 至 F5 closed：发布时刻复核到期，包括提交前等待与保留快照重发；时间线保留全部已知到期条目；折行处不再绘制分隔点；单值套餐单行截断；未知原因退化为通用状态。

#### 📝 总结

裁决：胶囊与关联共用同一条件（含至少一个窗口）；只前移的到期不触发重载。返工 a15–a17，并与原型逐项对齐。

完成门禁：NOT_VERIFIED

## Round 4 — 2026-11-29

### 📋 第四轮复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoningEffort medium，冷上下文只读，请求号 `v080-claude-local-quota-t7-rereview-e11-a4`。增量作者 Claude Opus 5.5（a15–a17）。
- **Reviewed state**：`dd66413e` 之上的未提交候选，20 个文件的 SHA-256 清单摘要 `7ab3e839205dfa03b9242365d04ac1a0eb1a3ad0b55e5b0169ce969eba7f7657`。
- **Method**：候选哈希一致；只读核对代码、测试、变异与渲染；完整 macOS 测试与双架构 Release 为作者日志。

#### 🔴 必须修复

- **CLQ-T7-R4-F1（P2）**：连续前移到期不重载，已交付的时间线按旧到期时刻提前隐藏登录与套餐。
- **CLQ-T7-R4-F2（P3）**：App Group 写入、读取与 Widget 回落的套餐条件不一致。
- **CLQ-T7-R4-F3（P3）**：非正分钟数显示为 `0d window`、`-1h window`。
- **CLQ-T7-R4-F4（P3）**：未知重置凭据状态原样显示。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

CLQ-T7-R3-F2、F3、F5 closed；F4 的次序与占位 closed。CLQ-T7-R3-F1 -> superseded by CLQ-T7-R4-F1。CLQ-T7-R3-F4 的存储条件 -> superseded by CLQ-T7-R4-F2。

#### 📝 总结

裁决：已交付的到期临近或已过、而新值更晚时重载一次；未知凭据状态不显示也不朗读。返工 a18。

完成门禁：NOT_VERIFIED

## Round 5 — 2026-11-29

### 📋 第五轮复评

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoningEffort medium，冷上下文只读，请求号 `v080-claude-local-quota-t7-rereview-e11-a5`。增量作者 Claude Opus 5.5（a18）。
- **Reviewed state**：`dd66413e` 之上的未提交候选，20 个文件的 SHA-256 清单摘要 `3512aa2f0974359ec4947d44d95b0951837f0174d08beaf588b2144522c34005`。
- **Method**：候选哈希一致；只读核对代码与测试；完整 macOS 测试（exit 0）、15 条变异与双架构 Release 为作者日志。

#### 🔴 必须修复

- **CLQ-T7-R5-F1（P3）**：双客户端同时续期没有发布器回归。
- **CLQ-T7-R5-F2（P3）**：客户端不适用或读取关闭时，App Group 仍保留身份侧套餐。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

CLQ-T7-R4-F1 closed：按客户端记录已交付的到期时刻，提前量取 90 秒与交付时剩余时长三分之一中的较小者。CLQ-T7-R4-F3 closed：非正分钟数按缺失处理，菜单栏、Widget 与通知共用一条规则。CLQ-T7-R4-F4 closed：未知状态不显示也不朗读，行高不变。CLQ-T7-R4-F2 -> superseded by CLQ-T7-R5-F2。

#### 📝 总结

主控直接修复两项（a19）。

完成门禁：NOT_VERIFIED

## Round 6 — 2026-11-29

### 📋 第六轮复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoningEffort medium，冷上下文只读，请求号 `v080-claude-local-quota-t7-rereview-e11-a6`。增量作者为 Claude Code 主控（a19）。
- **Reviewed state**：`dd66413e` 之上的未提交候选，20 个文件的 SHA-256 清单摘要 `b7afd2c05cfcf772ad18f90903254c11cac276a739adf6d2cda90685a6805cc2`。
- **Method**：20 个候选哈希匹配；只读核对增量、`eligibleIdentityPlan` 的全部调用方、到期时刻进入发布器的路径与菜单栏回落条件。完整 macOS 测试 exit 0（App 319、Shared 241、Widget 96，3 个跳过）、6 条变异全部由断言击杀、双架构 Release 构建由主控运行。

#### 🔴 必须修复

无开放发现。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

CLQ-T7-R5-F1 closed：两端互换期限长短，各在短的一端到期前只重载一次额度，且写入的期限为最新。CLQ-T7-R5-F2 closed：写入与读取都要求客户端适用且读取未关闭。

#### 📝 总结

任务 7 审定通过。

- **实测行数**：Widget 各尺寸的最大行数与临界行数已写回 Widget UX 第 3 节。
- **未执行**：真实 WidgetKit 桌面验收（需用户同意后进行，列为专题收尾项）；VoiceOver 按常设授权跳过；原型的 `widgetContrast` 因 `axe-core` 未安装未执行，色调对比度由原生测试断言覆盖的部分以测试为准。

完成门禁：NOT_VERIFIED

## Round 7 — 2026-11-29

### 📋 CI 修复复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoningEffort low，冷上下文只读，请求号 `v080-claude-local-quota-t7-rereview-e11-ci1`。增量作者为 Claude Code 主控。
- **Reviewed state**：`d4054b12` 之上的未提交单文件测试增量 `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift`，`git diff` 输出 SHA-256 `cdec1f79e0c276f7c07e0e4e20264c1dbc033326d6ff88326574d164ddef6944`。
- **Method**：只读核对 OCR 辅助函数、唯一调用点、夹具与渲染分支。运行与变异由主控执行：修复后用例通过；重叠上限收紧到 4% 仍通过（原检查的本机比例为 4.87%）；产品代码把身份信息上移 9 pt 时重叠断言失败。
- **触发**：PR #92 的 desktop 任务中 `testUnifiedQuotaCardsRenderConfirmedCodexAndClaude` 失败。Vision 把 5% 的短进度条识别成「-」，与其上方「7d window」的识别框重叠 6.9%，超过 5% 上限；八张渲染中只有这一对重叠，文字本身没有相互遮挡。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

几何检查只统计含字母或数字的识别结果，边距与两两重叠的断言保留，并要求至少有一个文字框；内容断言仍使用全部识别结果。

#### 📝 总结

只改测试，产品代码与第 6 轮一致。

完成门禁：NOT_VERIFIED
