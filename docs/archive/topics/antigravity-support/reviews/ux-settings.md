---
status: historical
topic: antigravity-support
subject: ux/settings.md
retired: 2026-12-09
---

# 评审记录：antigravity-support / ux/settings.md

## Round 1 — 2026-12-01

### 📋 评审报告：antigravity-support / ux/settings.md（framework）

📊 综合评分: 70/100

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

- **SET-R1-F1** `[P1]` [ux/settings.md:27](../ux/settings.md#L27)（关联 [ux/settings.md:54](../ux/settings.md#L54)、[Settings.jsx:359](../../../../../prototype/src/Settings.jsx#L359)、[settings-confirmed-en-dark.png](../ux/prototype/settings-confirmed-en-dark.png)、[settings-reading_off-zh-light.png](../ux/prototype/settings-reading_off-zh-light.png)） — **原型把 Antigravity 策略说明错误替换到「读取额度」主开关，删掉「官方 provider + 不读取凭证」承诺且直接违背 `ux/settings.md` §2**
  - **行为风险**：删除了既有设置页不可删减的「不读取任何凭证」和「官方路由」信任边界说明，且实际渲染位置与文档 §2 规定完全错位。
  - **证据**：`ux/settings.md:27` 明确规定：「**间隔辅助文案**说明 Antigravity 后台仅检查本地状态、被动观测及年龄。只有人员在菜单栏点「手动刷新」或亲自在终端执行显式 `--manual` 才可能触发主动查询。」已审定 [settings-quota.md:131-156](../../../../topics/subscription-quota/ux/settings-quota.md#L131-L156) 要求 `读取额度` 主开关保留「只对 provider 为 official 的客户端读取；调用本机已登录的客户端命令，**不读取任何凭证**」。但在 `Settings.jsx:359` 及全部实拍截图中，`读取额度` 的辅助说明被整句替换成了 `Antigravity 平时读取本地状态和已授权的状态栏读数。只有手动刷新会查询额度。`，既丢失了 Codex/Claude 的官方路由与「不读取任何凭证」声明，又让下方的 `读取间隔` 仍停留在旧文案。
  - 💡 **定向修复**：恢复 `读取额度` 主开关的「不读取任何凭证」与适用路由说明（覆盖三端而不丢 Codex/Claude 契约），将 Antigravity 的后台只读本地+手动刷新策略文案放入 `读取间隔` 辅助文案中，并同步更新 `Settings.jsx`、§4 文案表与全部 Settings 标本。
  - **处置**：`-> open`

- **SET-R1-F2** `[P1]` [settings-sessions-en-dark.png](../ux/prototype/settings-sessions-en-dark.png)（关联 [AuxiliarySettings.jsx:125](../../../../../prototype/src/AuxiliarySettings.jsx#L125)） — **会话分类弹窗实拍标本存在可见文本裁切，且 `AuxiliarySettings.jsx` 存在 Antigravity 会话匹配逻辑缺陷**
  - **行为风险**：460 pt 弹窗一行硬塞三段客户端选择器 + 输入框 + 按钮导致可见裁切；且原型覆盖列表对 Antigravity 会话的命中校验写死只查旧 `SETTING_SESSIONS`，无法真实验证 Antigravity 会话手动分类交互。
  - **证据**：实拍截图 `settings-sessions-en-dark.png` 中，「Find a session」行将 `[Codex | Claude | Antigravity]` 分段控件、文本输入框和 `Find` 按钮排在同一行，输入框占位符 `Complete session ID` 被硬裁切为 `Complete session I`；`AuxiliarySettings.jsx:125` 仍使用 `SETTING_SESSIONS.some(...)`（仅含 Codex/Claude）而非合并 Antigravity 后的 `sessions.some(...)`，导致 Antigravity 会话手动覆盖条目会被错误标记为 `No matching session; not applied`。
  - 💡 **定向修复**：调整会话查找行布局（如三端分段控件与输入框分行或调整宽度分配，保证中英文 placeholder 与完整 UUID 输入不被裁切），修复 `AuxiliarySettings.jsx:125` 使用 `sessions`，重生成并目视复核 `settings-sessions-en-dark.png`。
  - **处置**：`-> open`

#### 🟡 建议改进（推荐修复）

- **SET-R1-F3** `[P2]` [ux/settings.md:28](../ux/settings.md#L28)（关联 [ux/settings.md:56-68](../ux/settings.md#L56-L68)、[settings-confirmed-en-dark.png](../ux/prototype/settings-confirmed-en-dark.png)、[settings-reading_off-zh-light.png](../ux/prototype/settings-reading_off-zh-light.png)） — **Antigravity StatusLine 同意前缺少已有自定义命令的安全预览**
  - **行为风险**：用户在开启 Antigravity 状态栏前无法知道现有 `settings.json` 中是否已配置 `statusLine`、启用后是否会被串接，违背知情同意契约。
  - **证据**：`ux/settings.md:28` 规定：「诊断只提供既有命令是否存在及安全摘要……存在但无法安全概述时给出「将串接已有命令」。」既有 [settings-quota.md:98-103](../../../../topics/subscription-quota/ux/settings-quota.md#L98-L103) 亦要求同意前展示 `Will chain: ...` 或 `No statusLine is currently configured`。但实拍截图 `settings-confirmed-en-dark.png` 中上方 Claude 行显示 `· Will chain: python3 ~/.claude/statusline.py`，而下方 Antigravity 行完全缺失安全存在性/串接预览；§4 文案表亦遗漏对应中英文预览文案。
  - 💡 **定向修复**：在 `ux/settings.md` §4 补齐有/无已有命令的双语安全预览文案（严守不泄露命令原文/参数的脱敏边界），并在 `Settings.jsx` 与标本中呈现。
  - **处置**：`-> open`

- **SET-R1-F4** `[P2]` [ux/settings.md:53-55](../ux/settings.md#L53-L55)（关联 [SettingsWindowView.swift:21-35](../../../../../apps/macos/AgentDeckApp/SettingsWindowView.swift#L21-L35)、[DesktopCopy.swift:600](../../../../../apps/macos/AgentDeckApp/DesktopCopy.swift#L600)） — **§4 文案表与现行 v0.8.0 原生设置页存在未经说明的术语漂移**
  - **行为风险**：将已发货标签静默改名且与实拍页签不符，会在本地化与实现阶段引入无意文案回归或歧义。
  - **证据**：`ux/settings.md:53` 写 `组名 | 订阅额度 | Subscription quota`，但 v0.8.0 分页设置窗口（`SettingsWindowView.swift`、`Localizable.xcstrings` 及实拍 `settings-reading_off-zh-light.png`）实际页签名是 `额度` / `Quota` 且页内无「订阅额度」分组标题；`ux/settings.md:55` 及原型将已发货的 `客户端` / `Clients`（`DesktopCopy.swift:600`）静默改为 `读取客户端` / `Read for`，未作变更说明。
  - 💡 **定向修复**：将组名/页签名对齐为 `额度 / Quota`；恢复已发货的 `客户端 / Clients`（或若确有必要重命名，显式说明原因并将其列为既有文案变更）。
  - **处置**：`-> open`

- **SET-R1-F5** `[P2]` [ux/settings.md:45](../ux/settings.md#L45)（关联 [ux/settings.md:63-67](../ux/settings.md#L63-L67)、[Settings.jsx:393](../../../../../prototype/src/Settings.jsx#L393)） — **原型未覆盖「非个人/未知路线下仍允许安全停用已管理状态栏」及 `config_changed` / `disable_write_refused` 反馈态**
  - **行为风险**：当用户已托管 Antigravity 状态栏后切换到非个人/未知原生路由时，允许关闭以恢复原配置文件是核心安全逃生路径；若原型不验证，实现极易把停用通道和启用门禁一并锁死。
  - **证据**：`ux/settings.md:45` 明确规定「原生路由不适用或未知：捕获门禁阻断；既有可安全恢复的操作仍可停用」，§4 定义了 `停用写入被拒`、`配置发生变化`、`非个人或未知路线` 三个反馈状态；但 `Settings.jsx` 与 `antigravity-specimens.mjs` 未实现「已管理状态下非个人路线仍可安全停用」的交互验证，也无这三态的渲染标本。
  - 💡 **定向修复**：在 `Settings.jsx` 中区分禁用开启与保留安全停用通道，补齐 `config_changed` / `disable_write_refused` / 「非个人路线下安全停用」交互与标本验证。
  - **处置**：`-> open`

#### 🟢 优点

- 独立状态栏控制与 Claude 完全分轨，明确拒绝读取外部工具原始设置或覆盖用户后续改动；对 `write_refused`、`restore_incomplete`、`owner_mismatch` 三类高风险失败态给出了清晰的恢复指引与无删节中英文标本（[settings-write_refused-en-dark.png](../ux/prototype/settings-write_refused-en-dark.png)、[settings-restore_incomplete-zh-light.png](../ux/prototype/settings-restore_incomplete-zh-light.png)、[settings-owner_mismatch-en-dark.png](../ux/prototype/settings-owner_mismatch-en-dark.png)）。
- 严格遵守 Provider 切换延期原则，不在设置页伪造 Antigravity provider 配置项。

#### 📝 总结

- **Reviewed state**: `HEAD=28f6330e493136f52d5cc8a36d1f164f628c6254`, `docs/topics/antigravity-support/ux/settings.md` blob `2a7218f802d7af877e196e14f8d4c3ce02a1d66f`, `docs/topics/antigravity-support/tasks.md` blob `48ea70a666d31fc1e30a78143e2c8ad6e4a648c5`, `docs/topics/antigravity-support/ux/prototype/manifest.json` SHA-256 `fc8a6f33b4b3319dc2edd7ad1a646d997e832ecb01862d85d421bbf7fb0f1043`, CEv1 content SHA-256 `faaff440014840e95c80910fa5ecc7d1d65a961d02db7913ef9ae43e2c0d203f`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立评审（`antigravity` / `gemini-4-neon-xhigh`，Round 1，Stage 4 `framework`）；主控线程核验评审报告与机械校验后落盘记录；Target Class: `Design or Contract`，覆盖 [ux/settings.md](../ux/settings.md) 与全部 7 张 Settings 渲染标本。
- **Evidence**:
  - `git diff --check`、`make check-whitespace` 退出码 `0`；`(cd prototype && node --test src/*.test.js)` 193 pass / 0 fail；`(cd prototype && node tools/antigravity-specimens.mjs --check)` 152 项断言通过。
  - 源码核验覆盖 `apps/macos/AgentDeckApp/SettingsWindowView.swift`、`DesktopCopy.swift`、`prototype/src/Settings.jsx`、`AuxiliarySettings.jsx` 及 `docs/topics/subscription-quota/ux/settings-quota.md`，并逐图目视复核 7 张 Settings PNG 标本。
- **裁决说明**：存在 2 项 P1 严重信任文案错换/可见文本裁切与逻辑缺陷及 3 项 P2 预览/术语/安全停用缺口，依零延期规则判定 `FAIL`，须全部修复后进入 Round 2 复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 2 — 2026-12-01

### 📋 复评报告：antigravity-support / ux/settings.md（Round 2，framework）

📊 综合评分: 97/100

✅ 结论: PASS

#### Round 1 问题逐项复核（`SET-R1-F1`–`SET-R1-F5`）

| 编号 | 级别 | 复核结论 | 修复落点与独立核验证据 |
| --- | --- | --- | --- |
| **SET-R1-F1** | `P1` | **closed** | [ux/settings.md:28-29](../ux/settings.md#L28-L29)（及第 57、60 行）与 [Settings.jsx:355](../../../../../prototype/src/Settings.jsx#L355)（及第 378–379 行）恢复主开关「官方路由 + 不读取任何凭证」说明并将 Antigravity 后台只读本地/手动查询策略放回读取间隔辅助说明；[settings-confirmed-en-dark.png](../ux/prototype/settings-confirmed-en-dark.png) 与 [settings-reading_off-zh-light.png](../ux/prototype/settings-reading_off-zh-light.png) 实拍吻合。 |
| **SET-R1-F2** | `P1` | **closed** | [AuxiliarySettings.jsx:59-60](../../../../../prototype/src/AuxiliarySettings.jsx#L59-L60)（及第 110、170、236 行）统一使用合并后的 `sessions` 并分行排布三端分段控件与输入框；[settings-sessions-en-dark.png](../ux/prototype/settings-sessions-en-dark.png) 与 [settings-sessions-zh-light.png](../ux/prototype/settings-sessions-zh-light.png) 双语零裁切。 |
| **SET-R1-F3** | `P2` | **closed** | [ux/settings.md:63-64](../ux/settings.md#L63-L64) 与 [Settings.jsx:172](../../../../../prototype/src/Settings.jsx#L172) 补齐布尔存在性驱动的双语安全预览，不泄露命令原文；[settings-confirmed-en-dark.png](../ux/prototype/settings-confirmed-en-dark.png) 与 [settings-no_existing_statusline-en-dark.png](../ux/prototype/settings-no_existing_statusline-en-dark.png) 验证通过。 |
| **SET-R1-F4** | `P2` | **closed** | [ux/settings.md:55](../ux/settings.md#L55) 及原型对齐 v0.8.0 原生 [SettingsWindowView.swift:21](../../../../../apps/macos/AgentDeckApp/SettingsWindowView.swift#L21) 与 [DesktopCopy.swift:600](../../../../../apps/macos/AgentDeckApp/DesktopCopy.swift#L600) 的 `额度 / Quota` 与 `客户端 / Clients`。 |
| **SET-R1-F5** | `P2` | **closed** | [Settings.jsx:167-200](../../../../../prototype/src/Settings.jsx#L167-L200) 区分禁用开启与保留安全停用通道，[settings-safe_disable-en-dark.png](../ux/prototype/settings-safe_disable-en-dark.png)、[settings-safe_disable-after-en-dark.png](../ux/prototype/settings-safe_disable-after-en-dark.png)、[settings-route_unknown-en-dark.png](../ux/prototype/settings-route_unknown-en-dark.png)、[settings-config_changed-en-dark.png](../ux/prototype/settings-config_changed-en-dark.png)、[settings-disable_write_refused-en-dark.png](../ux/prototype/settings-disable_write_refused-en-dark.png) 及交互断言全部通过。 |

#### 🟢 复核结论

- Round 1 全部 5 项发现均已闭合，无新增或残留缺陷；14 张 Settings 标本均已索引于 §1、目视零裁切/零重叠，设置页继续支持同时启用三端（符合 Epoch 7 决策 2）。

#### 📝 总结

- **Reviewed state**: `HEAD=28f6330e493136f52d5cc8a36d1f164f628c6254`, `docs/topics/antigravity-support/ux/settings.md` blob `d8e5bb1d00d0fb26760c058c260eb5b8a9e6a588`, `docs/topics/antigravity-support/tasks.md` blob `48ea70a666d31fc1e30a78143e2c8ad6e4a648c5`, `docs/topics/antigravity-support/ux/prototype/manifest.json` SHA-256 `811af73e100636bf594c5f66cd8f5bb8c2a94e7a73c2f4afd20a84aeba83d964`, CEv1 content SHA-256 `a78ba316f60445012c9c60d7df7e1afee8ce8e0af8094486f25cf66bf9e5194a`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Round 2）；主控线程核验后落盘。Target Class: `Design or Contract`，覆盖 [ux/settings.md](../ux/settings.md) 与全部 14 张 Settings PNG。
- **Evidence**: `git diff --check`、`make check-whitespace` 退出码 `0`；`node --test src/*.test.js` 201 pass / 0 fail；`antigravity-specimens.mjs --check` 241 用例通过；逐图审阅全部 14 张 Settings PNG。
- **裁决说明**：裁决为 `PASS`；Round 3 最终清单 `caee239a7467263ad13ff95057d32bf1d634e937dbbb1fff99393b9866dc247d` 核验全部 14 张 Settings PNG 与正文零漂移，CEv1 门禁 `3/3 VERIFIED`（`dbf6b5c8a600ba1063502054790cf7b248e8df15ee95c5ef40bc870a7c44790c`）。
- **Completion gate**: `VERIFIED`

## Stage 7a Finalization — 2026-12-01

- **影响评估**：已审定的 [architecture.md](../architecture.md)（Round 2 PASS `96/100`，提交 `51a1acfabf8375830c8dd9aa52364cc0366acfef`）§8 对账矩阵完整供给本文 §5 全部数据与交互需求（含 `desktop.quota-settings` additive 按端预览与多端恢复契约、禁止 Swift 直读原生配置），零拒绝项；正文行为、文案、布局与 14 张 Settings PNG 均无实质变更，仅将阶段标记由 `framework` 升格为 `final`。
- **证据复用**：依 [documentation-workflow.md](../../../../documentation-workflow.md) Stage 7a 规则复用 Round 2 `PASS`（97/100）及 CEv1 门禁证据，无须重跑宽范围评审。

## Round 3 — 2026-12-03

### 官方 usage 修订独立评审

✅ 结论: FAIL

- 证据门禁：FAILED

Codex Sol `high` 冷评审读取当前专题修订。协调侧核对文档 blob `0e4955859b8958de0e75426e9677390b8c0bfe94`、原型清单（适用时）及 43 路径修订摘要 `a840dc3a2633d2896de8c95adfa4d185c9465e4dba03ccba7f4d28e59785670f`。本轮引用和发现绑定此内容状态。原评审历史继续保留。

- **AGYU-SET-R3-F1 · 读取关闭仍声称手动可查。** 双语说明和已重出的标本保留立即查询保证，与读取关闭时禁止查询及已登记形状门禁冲突。同步文案、标本及生成断言。

修订后的这部分契约需要重新独立评审。

## Round 4 — 2026-12-03

### 官方 usage 修订定向复评

✅ 结论: PASS

- 证据门禁：VERIFIED

Codex GPT-6.2 Astra `high` 独立复评，重算 43 路径摘要 `fc290ab1a25a0c0aaa77e0db611ddc40889f2d6ea2f99306bdfbb70be4520820`，与派发候选一致。本文档 blob 为 `e06e188286d7c1498a6ab2f21354661e12b67324`。复用已有文档结构和差异检查，实查原型清单。

- **AGYU-SET-R3-F1 已关闭。** 双语文案、生成器断言及读取关闭标本均说明查询取决于读取开关、选端、路由、版本和已登记形状。

本轮接受此文档的局部内容，范围契约证据随上游执行分流闭合。

### 证据补记 — 2026-12-03

沿用原复评通过的 Settings 正文、双语文案和标本。上游执行门禁闭合，范围契约证据已齐。 当前文档 blob 为 `e06e188286d7c1498a6ab2f21354661e12b67324`，证据门禁已由待范围契约证据推进为 `VERIFIED`。
