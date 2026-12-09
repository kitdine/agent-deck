---
status: historical
topic: antigravity-support
subject: ux/menubar.md
retired: 2026-12-09
---

# 评审记录：antigravity-support / ux/menubar.md

## Round 1 — 2026-12-01

### 📋 评审报告：antigravity-support / ux/menubar.md（framework）

📊 综合评分: 68/100

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

- **MB-R1-F1** `[P1]` [Popover.jsx:447-450](../../../../../prototype/src/Popover.jsx#L447-L450)（关联 [menubar-unknown_percent-en-dark-280.png](../ux/prototype/menubar-unknown_percent-en-dark-280.png)、[ux/menubar.md:40](../ux/menubar.md#L40)） — **原型未处理 `resets_at: null`，导致未知重置标本错误渲染为 `resetting now`**
  - **行为风险**：把「未报告重置时间」谎报为「正在重置」，直接违背 [requirements.md](../requirements.md) 与 `ux/menubar.md:40`「未知重置保留未知、不得伪造时间」的原则。
  - **证据**：`Popover.jsx:447-450` 在 `resetEta` 中直接判断 `if (resetsAt - now <= 0) return dict.quota.resetsNow;`；在 `unknown_percent` 场景中 `resets_at: null, resets_at_reason: "not_reported"`，`null - now < 0` 触发 `resetsNow`，实拍截图 `menubar-unknown_percent-en-dark-280.png` 显示 `5h window   resetting now   —`。现行原生 [MenuBarPanelViews.swift:1763-1772](../../../../../apps/macos/AgentDeckApp/MenuBarPanelViews.swift#L1763-L1772) 对 `resetsAt == nil` 返回 `reasonLabel` 或 `nil`，绝不返回 `resetting now`；且 `ux/menubar.md` §5 文案表未定义菜单栏未知重置文案。
  - 💡 **定向修复**：修复 `Popover.jsx` 对 `resetsAt == null` 的分支（按原生 `resets_at_reason` 或 `—` 显示），在 `ux/menubar.md` §3/§5 补齐未知重置双语文案，并重生成 `menubar-unknown_percent-*` 标本。
  - **处置**：`-> open`

- **MB-R1-F2** `[P1]` [antigravity.js:103-105](../../../../../prototype/src/antigravity.js#L103-L105)（关联 [Popover.jsx:940-942](../../../../../prototype/src/Popover.jsx#L940-L942)、[menubar-non_subscription-en-dark-280.png](../ux/prototype/menubar-non_subscription-en-dark-280.png)） — **`non_subscription` 标本数据模型与现行原生逻辑冲突，渲染出三层重复且对齐割裂的提示**
  - **行为风险**：原型标本呈现的组合状态在原生 `MenuBarPanelViews.swift` 中不可能同时触发，且卡片内混排左对齐与居中文字，导致视觉与契约双重失真。
  - **证据**：现行原生 [MenuBarPanelViews.swift:1895](../../../../../apps/macos/AgentDeckApp/MenuBarPanelViews.swift#L1895) 中 `quotaDiscardedLabel` 守卫条件为 `guard client.applicable, client.failure != .probeDisabled, let context = client.quotaContext.value else { return nil }`——`applicable == false` 时只走「不适用」，不走「已失效」。原型在 `non_subscription` 场景同时设置了 `applicable: false`、`failure: "non_subscription"`、`quota_context: {reason: "non_subscription"}`，且 `Popover.jsx:940-942` 额外插入居中 `<p className="quota-alerts-note">`，使实拍截图堆叠三条语义重复且对齐割裂的文字：`Discarded / Switched to a non-subscription sign-in; earlier quota discarded`（左对齐）+ `Subscription quota unavailable in Gemini API key mode`（居中）+ `Not a subscription sign-in / account attribution unconfirmed`（左对齐）。
  - 💡 **定向修复**：按 `ux/menubar.md:54` 自身区分的两态拆分「首次非订阅不适用（`applicable: false, quota_context: null`）」与「前代个人额度切换非订阅失效（`applicable: true, quota_context: {reason: "non_subscription"}, failure: null`）」，移除 `Popover.jsx:940-942` 重复居中行，确保模型与 `MenuBarPanelViews.swift` 一致。
  - **处置**：`-> open`

- **MB-R1-F3** `[P1]` [ux/menubar.md:42](../ux/menubar.md#L42) — **`ux/menubar.md` §3 登录区两行规则过时，与 v0.8.0 原生实现及自身实拍标本直接矛盾**
  - **行为风险**：文档把已废弃的布局规则当成现行契约，会误导架构或客户端改动回退 v0.8.0 统一卡片的登录区视觉设计。
  - **证据**：`ux/menubar.md:42` 声称「第二行依次组织、登录套餐、关联和上次读取，按项换行」。而现行 v0.8.0 [MenuBarPanelViews.swift:2259-2266](../../../../../apps/macos/AgentDeckApp/MenuBarPanelViews.swift#L2259-L2266)（及 `2418-2421`）以及本批全部实拍标本（[menubar-confirmed-zh-light-420.png](../ux/prototype/menubar-confirmed-zh-light-420.png)、[menubar-confirmed-en-dark-280.png](../ux/prototype/menubar-confirmed-en-dark-280.png)、[menubar-unconfirmed-en-dark-280.png](../ux/prototype/menubar-unconfirmed-en-dark-280.png)）中，「关联」状态展示为**第一行脱敏邮箱右侧的关联图标**（悬停及无障碍语义带关联说明），第二行不放关联文字（仅在无安全身份图标时回退到底部归属句）。
  - 💡 **定向修复**：更正 `ux/menubar.md:42`，准确描述 v0.8.0 统一卡片的第一行邮箱+关联图标（含悬停/无障碍）及第二行元数据规则。
  - **处置**：`-> open`

#### 🟡 建议改进（推荐修复）

- **MB-R1-F4** `[P2]` [ux/menubar.md:48-51](../ux/menubar.md#L48-L51)（关联 [ux/menubar.md:69](../ux/menubar.md#L69)、[Popover.jsx:284-288](../../../../../prototype/src/Popover.jsx#L284-L288)、[antigravity-specimens.mjs:197-205](../../../../../prototype/tools/antigravity-specimens.mjs#L197-L205)） — **「手动刷新」入口与现行顶栏全局刷新按钮及 `⌘R` 的交互边界不清且文档与原型分歧**
  - **行为风险**：Option B 严格规定仅限明确的人手动作才触发 `agy -p "/quota"`；若不明确顶栏按钮、`⌘R` 与页签切换时的行为，原生 `AppKit`/`SwiftUI` 绑定很容易无意间偏离契约。
  - **证据**：现行原生 [MenuBarSurfaceView.swift:740-785](../../../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L740-L785) 与 [MenuBarViewModel.swift:1789-1790](../../../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1789-L1790) 仅有一个顶栏全局刷新图标按钮，其 `keyEquivalent` 直接绑定 `⌘R` 并走同一 `requestFullRefresh(trigger: .manual)`，且在所有 5 个页签都可用。本次原型将按钮 `aria-label` 改为 `"Manual Refresh"` / `"手动刷新"` 并在测试中让 `⌘R` 不触发 Antigravity `/quota`、仅点击按钮才触发；而 `ux/menubar.md` 既未指出该入口就是顶栏全局图标按钮，也未明文裁定非额度页签点击刷新以及 `⌘R` 是否触发 Antigravity `/quota`。
  - 💡 **定向修复**：在 `ux/menubar.md` §4/§5 明确「手动刷新」与现行顶栏刷新图标按钮的绑定关系、无障碍标签/tooltip，并显式规定非额度页签手动刷新与 `⌘R` 的触发策略（确保文档、原型与 `requirements.md` 一致）。
  - **处置**：`-> open`

- **MB-R1-F5** `[P2]` [menubar-credits-en-dark-280.png](../ux/prototype/menubar-credits-en-dark-280.png)（关联 [ux/menubar.md:40](../ux/menubar.md#L40)、[ux/menubar.md:73](../ux/menubar.md#L73)） — **`credits` 场景复用了居中页脚提示样式破坏统一卡片结构，且 `remaining_amount` 缺少文案与标本证明**
  - **行为风险**：Credits 提示行漂浮居中，打断卡片信息流；而文档 §3 承诺的 `remaining_amount` 独立呈现完全没有排版规范和标本，留给后续实现自行猜测。
  - **证据**：实拍截图 `menubar-credits-en-dark-280.png` 中，`Credits reported` 套用 `.quota-alerts-note` 居中显示在左对齐的 `read 2 minutes ago` 和 `Official resets   2 left` 之间；`ux/menubar.md:40` 声明「已知余量按获准单位独立呈现」，但 §5 文案表与全部 15 张菜单栏标本均未出现任何 `remaining_amount` 示例或文案。
  - 💡 **定向修复**：为 `Credits` 信息定义符合统一卡片双栏/左对齐规范的独立行样式（不复用 `.quota-alerts-note`），并补齐 `remaining_amount` 的菜单栏排版、双语文案与标本（或在框架阶段明文裁定其仅在 CLI/JSON 展示而不入菜单栏，消除与 §3 的自相矛盾）。
  - **处置**：`-> open`

#### ⚪ 轻微问题

- **MB-R1-F6** `[P3]` [ux/menubar.md:14-20](../ux/menubar.md#L14-L20)（关联 [ux/menubar.md:66](../ux/menubar.md#L66)、[ux/menubar.md:72](../ux/menubar.md#L72)） — **§5 文案表漏列两个现行页签、英文大小写漂移，且 §1 标本表漏链多张关键状态截图**
  - **行为风险**：文案表不完整且与实拍/原生大小写不符，标本表漏链导致关键失败/特殊状态未被文档索引到其证明意图。
  - **证据**：`ux/menubar.md:66` 仅列出 `用量 · 会话 · 额度 / Usage · Sessions · Quota`，遗漏了实拍截图与 §2 第 27 行提及的 `构成 / Breakdown` 与 `归因 / Attribution`（共 5 页签）；`ux/menubar.md:72` 写 `Probe failed / Output shape not recognized`，而原生 [DesktopCopy.swift](../../../../../apps/macos/AgentDeckApp/DesktopCopy.swift) 与实拍截图 [menubar-retained-en-dark-280.png](../ux/prototype/menubar-retained-en-dark-280.png)、[menubar-parse_failed-en-dark-280.png](../ux/prototype/menubar-parse_failed-en-dark-280.png) 为小写 `probe failed`、`output shape not recognized`；§1 标本表漏链已生成的 `menubar-unknown_percent-en-dark-280.png`、`menubar-parse_failed-en-dark-280.png`、`menubar-route_unknown-en-dark-280.png`、`menubar-credits-en-dark-280.png`。
  - 💡 **定向修复**：补全 5 个页签及精确大小写，并在 §1 补全全部关键状态标本的链接和证明点说明。
  - **处置**：`-> open`

#### 🟢 优点

- 在 280 pt 窄面板上对 4 端筛选药丸（All / Codex / Claude / Antigravity）与中英文双主题均完成了视觉防溢验证（[menubar-usage-en-dark-280.png](../ux/prototype/menubar-usage-en-dark-280.png)、[menubar-sessions-zh-light-280.png](../ux/prototype/menubar-sessions-zh-light-280.png) 排版紧凑且无裁切）。
- 对已确认/未确认归属图标、换号失效（`context_changed`）、路径冲突（`route_conflict`）、未登录（`signed_out`）和保留旧读数（`retained`）的覆盖度良好。

#### 📝 总结

- **Reviewed state**: `HEAD=28f6330e493136f52d5cc8a36d1f164f628c6254`, `docs/topics/antigravity-support/ux/menubar.md` blob `82fd7ee4b8441014a58cc85f2eb32cb1bbcb1070`, `docs/topics/antigravity-support/tasks.md` blob `48ea70a666d31fc1e30a78143e2c8ad6e4a648c5`, `docs/topics/antigravity-support/ux/prototype/manifest.json` SHA-256 `fc8a6f33b4b3319dc2edd7ad1a646d997e832ecb01862d85d421bbf7fb0f1043`, CEv1 content SHA-256 `b05dcdadc03632515dbd743f2c94f5211f2a6f6e24991de80e74219e71bba125`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立评审（`antigravity` / `gemini-4-neon-xhigh`，Round 1，Stage 4 `framework`）；主控线程核验评审报告与机械校验后落盘记录；Target Class: `Design or Contract`，覆盖 [ux/menubar.md](../ux/menubar.md) 与 15 张 Menu Bar 渲染标本。
- **Evidence**:
  - `git diff --check`、`make check-whitespace` 退出码 `0`；`(cd prototype && node --test src/*.test.js)` 193 pass / 0 fail；`(cd prototype && node tools/antigravity-specimens.mjs --check)` 152 项断言通过。
  - 源码核验覆盖 `apps/macos/AgentDeckApp/MenuBarPanelViews.swift`、`MenuBarSurfaceView.swift`、`MenuBarViewModel.swift`、`DesktopCopy.swift` 及 `prototype/src/Popover.jsx`、`antigravity.js`，并逐图目视复核 15 张 Menu Bar PNG 标本。
- **裁决说明**：存在 3 项 P1 严重渲染/数据模型/文档过时冲突、2 项 P2 交互与排版缺口及 1 项 P3 文案/索引遗漏，依零延期规则判定 `FAIL`，须全部修复后进入 Round 2 复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 2 — 2026-12-01

### 📋 复评报告：antigravity-support / ux/menubar.md（Round 2，framework）

📊 综合评分: 80/100

✅ 结论: FAIL

#### Round 1 问题逐项复核（`MB-R1-F1`–`MB-R1-F6`）

| 编号 | 级别 | 复核结论 | 修复落点与独立核验证据 |
| --- | --- | --- | --- |
| **MB-R1-F1** | `P1` | **closed** | [Popover.jsx:447-450](../../../../../prototype/src/Popover.jsx#L447-L450) 与 [ux/menubar.md:45](../ux/menubar.md#L45)（及第 82 行）修复空重置分支，双语 [menubar-unknown_percent-en-dark-280.png](../ux/prototype/menubar-unknown_percent-en-dark-280.png) / [menubar-unknown_percent-zh-light-280.png](../ux/prototype/menubar-unknown_percent-zh-light-280.png) 显示 `this client does not report it` / `该客户端不提供此字段`。 |
| **MB-R1-F2** | `P1` | **closed** | [antigravity.js:128-139](../../../../../prototype/src/antigravity.js#L128-L139) 与 [Popover.jsx:896-904](../../../../../prototype/src/Popover.jsx#L896-L904) 彻底拆分 [menubar-non_subscription-en-dark-280.png](../ux/prototype/menubar-non_subscription-en-dark-280.png) 与 [menubar-non_subscription_discarded-en-dark-280.png](../ux/prototype/menubar-non_subscription_discarded-en-dark-280.png)，对齐 [MenuBarPanelViews.swift:1895](../../../../../apps/macos/AgentDeckApp/MenuBarPanelViews.swift#L1895)。 |
| **MB-R1-F3** | `P1` | **closed** | [ux/menubar.md:48](../ux/menubar.md#L48) 已更正为 v0.8.0 第一行脱敏邮箱+关联图标及第二行元数据规则，对齐 [MenuBarPanelViews.swift:2259-2266](../../../../../apps/macos/AgentDeckApp/MenuBarPanelViews.swift#L2259-L2266)。 |
| **MB-R1-F4** | `P2` | **closed** | [ux/menubar.md:56-57](../ux/menubar.md#L56-L57)（及第 76–77 行）明确顶栏全局按钮跨 5 页签手动触发与 `⌘R` 对 Antigravity 仅本地刷新边界，交互断言通过。 |
| **MB-R1-F5** | `P2` | **partial -> MB-R2-F1** | `Credits` 独立左对齐双栏行（[menubar-credits-en-dark-280.png](../ux/prototype/menubar-credits-en-dark-280.png)、[menubar-credits-zh-light-280.png](../ux/prototype/menubar-credits-zh-light-280.png)）与 §3 已落实 Epoch 7 决策 1，但 §6 [ux/menubar.md:105](../ux/menubar.md#L105) 仍残留「可显示余量与单位」（转入 `MB-R2-F1`）。 |
| **MB-R1-F6** | `P3` | **closed** | [ux/menubar.md:73](../ux/menubar.md#L73) 补全 5 页签，§1 补齐全部关键状态标本链接。 |

#### 🔴 严重问题（必须修复）

- **MB-R2-F1** `[P1]` [ux/menubar.md:105](../ux/menubar.md#L105) — **§6 数据需求仍要求供给「可显示余量与单位」，直接违反 Epoch 7 决策 1 并与正文 §3 自相矛盾**
  - **行为风险**：§6 是 Stage 5 架构的直接数据需求契约；保留「可显示余量与单位」会直接诱导架构向菜单栏消费面透出无证据单位或原始余量，违反用户已拍板的 Epoch 7 决策 1。
  - **证据**：[requirements.md:70](../requirements.md#L70) 与本文 [ux/menubar.md:46](../ux/menubar.md#L46) 均规定 `remaining_amount` 无单位、仅留于 JSON 投影、菜单栏省略余量行和单位；但 [ux/menubar.md:105](../ux/menubar.md#L105) 仍写 `可显示余量与单位`。
  - 💡 **定向修复**：删除 [ux/menubar.md:105](../ux/menubar.md#L105) 中的「可显示余量与单位」，明确注明菜单栏展示省略 `remaining_amount`（与 [ux/widget.md:111](../ux/widget.md#L111) 对齐）。
  - **处置**：`-> open`

#### 🟡 建议改进（推荐修复）

- **MB-R2-F2** `[P2]` [ux/menubar.md:25](../ux/menubar.md#L25)（关联 [ux/menubar.md:45](../ux/menubar.md#L45)、[Popover.jsx:932](../../../../../prototype/src/Popover.jsx#L932)、[antigravity-specimens.mjs:159](../../../../../prototype/tools/antigravity-specimens.mjs#L159)、[menubar-unknown_percent-en-dark-280.png](../ux/prototype/menubar-unknown_percent-en-dark-280.png)、[menubar-unknown_percent-zh-light-280.png](../ux/prototype/menubar-unknown_percent-zh-light-280.png)） — **文档承诺未知百分比呈现「轨道无填充」，但原型和实拍截图把整条轨道完全隐藏**
  - **行为风险**：文档描述与实拍截图矛盾，且与 Widget 实拍标本（[widget-unknown_percent-en-dark.png](../ux/prototype/widget-unknown_percent-en-dark.png) 渲染了清晰的空轨道）不一致，实现阶段会产生歧义。
  - **证据**：[ux/menubar.md:25](../ux/menubar.md#L25) 写「百分比仍为 `—`，轨道无填充」，第 45 行写「未知百分比显示 `—` 和无填充」；但 [Popover.jsx:932](../../../../../prototype/src/Popover.jsx#L932) 用 `{window.used_percent != null && <Bar ... />}` 在 `used_percent == null` 时移除了整个 `.bar-track`，实拍 `menubar-unknown_percent-*.png` 中 `5h window / 5 小时窗` 下方无任何轨道。`antigravity-specimens.mjs:159` 未校验 `.bar-track` 存在。
  - 💡 **定向修复**：在 `Popover.jsx:932` 于 `used_percent == null` 时渲染无填充空 `<div className="bar-track" />`（与 [Widgets.jsx:723-728](../../../../../prototype/src/Widgets.jsx#L723-L728) 一致），在 `antigravity-specimens.mjs:159` 补充 `.bar-track` 存在性断言并重生成 `menubar-unknown_percent-*.png` 与 `manifest.json`。
  - **处置**：`-> open`

#### 📝 总结

- **Reviewed state**: `HEAD=28f6330e493136f52d5cc8a36d1f164f628c6254`, `docs/topics/antigravity-support/ux/menubar.md` blob `eb25414ec793ab0c9d70bcf19d289af4204b9ca1`, `docs/topics/antigravity-support/tasks.md` blob `48ea70a666d31fc1e30a78143e2c8ad6e4a648c5`, `docs/topics/antigravity-support/ux/prototype/manifest.json` SHA-256 `811af73e100636bf594c5f66cd8f5bb8c2a94e7a73c2f4afd20a84aeba83d964`, CEv1 content SHA-256 `38086ce23f4b9c6a3b65c0075e50ff009cebda330e92e3847a47af061167c32e`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Round 2）；主控线程核验后落盘。Target Class: `Design or Contract`，覆盖 [ux/menubar.md](../ux/menubar.md) 与 19 张关键 Menu Bar PNG。
- **Evidence**: `git diff --check`、`make check-whitespace` 退出码 `0`；`node --test src/*.test.js` 201 pass / 0 fail；`antigravity-specimens.mjs --check` 241 用例通过；`menubar-specimens.mjs --check` 249 用例通过；逐图审阅 19 张关键 Menu Bar PNG。
- **非阻塞备注**：现行原生 [DesktopCopy.swift:661](../../../../../apps/macos/AgentDeckApp/DesktopCopy.swift#L661) 使用首字母大写英文短语，实现阶段继续沿用原生 `DesktopCopy` 键。
- **裁决说明**：存在 1 项 P1 Epoch 7 决策残留矛盾（`MB-R2-F1`）与 1 项 P2 轨道渲染不一致（`MB-R2-F2`），依零延期规则裁决为 `FAIL`，升级至 `codex / gpt-6.2-astra @ high` 定向修复后进入 Round 3 复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 3 — 2026-12-01

### 📋 复评报告：antigravity-support / ux/menubar.md（Round 3，framework）

📊 综合评分: 97/100

✅ 结论: PASS

#### Round 2 问题逐项复核（`MB-R2-F1`–`MB-R2-F2`）

| 编号 | 级别 | 复核结论 | 修复落点与独立核验证据 |
| --- | --- | --- | --- |
| **MB-R2-F1** | `P1` | **closed** | [ux/menubar.md:105](../ux/menubar.md#L105) 已彻底删除「可显示余量与单位」，改为「菜单栏省略 `remaining_amount`，不渲染上下文使用量，拒绝未知转 0」，与 [ux/menubar.md:25](../ux/menubar.md#L25)、[ux/menubar.md:46](../ux/menubar.md#L46)、Epoch 7 决策 1（[requirements.md:70](../requirements.md#L70)）及 [ux/widget.md:111](../ux/widget.md#L111) 完全一致。 |
| **MB-R2-F2** | `P2` | **closed** | [Popover.jsx:932-934](../../../../../prototype/src/Popover.jsx#L932-L934) 在 `used_percent == null` 时渲染空 `<div className="bar-track" />`（与 [Widgets.jsx:725-730](../../../../../prototype/src/Widgets.jsx#L725-L730) 一致）；[antigravity-specimens.mjs:156-162](../../../../../prototype/tools/antigravity-specimens.mjs#L156-L162) 锁定 `.bar-track` 存在且无 `<i>`；目视审阅 [menubar-unknown_percent-en-dark-280.png](../ux/prototype/menubar-unknown_percent-en-dark-280.png) 与 [menubar-unknown_percent-zh-light-280.png](../ux/prototype/menubar-unknown_percent-zh-light-280.png) 均显示清晰灰色空轨道、`—` 与本地化未知重置文案，零裁切。 |

#### 🟢 复核结论

- Round 1 与 Round 2 全部发现均已闭合，无新增缺陷或无关漂移，`menubar-specimens.mjs --check` 249/249 零问题通过。

#### 📝 总结

- **Reviewed state**: `HEAD=28f6330e493136f52d5cc8a36d1f164f628c6254`, `docs/topics/antigravity-support/ux/menubar.md` blob `5a806484879af79dbee987991cb7380a04c98a6e`, `docs/topics/antigravity-support/ux/prototype/manifest.json` SHA-256 `caee239a7467263ad13ff95057d32bf1d634e937dbbb1fff99393b9866dc247d`, CEv1 content SHA-256 `36053cd83e475a4d0eb93dedd8ea95f3ab78ec8244b518bcb7017c8e74def0d8`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Round 3，针对 `MB-R2-F1..F2` 升级修复）；主控线程核验并完成 CEv1 门禁后落盘。
- **Evidence**: `git diff --check`、`make check-whitespace` 退出码 `0`；`node --test src/*.test.js` 202/202 通过；`antigravity-specimens.mjs --check` 241 用例 / 69 产物一致；`menubar-specimens.mjs --check` 249/249 通过；目视核验双语 `menubar-unknown_percent-*-280.png`。
- **裁决说明**：裁决为 `PASS`，CEv1 门禁 `3/3 VERIFIED`，可进入 Stage 5 架构设计阶段。
- **Completion gate**: `VERIFIED`

## Stage 7a Finalization — 2026-12-01

- **影响评估**：已审定的 [architecture.md](../architecture.md)（Round 2 PASS `96/100`，提交 `51a1acfabf8375830c8dd9aa52364cc0366acfef`）§8 对账矩阵完整供给本文 §6 全部数据与交互需求（含四级刷新优先级、按端投递守卫及 `remaining_amount` 省略），零拒绝项；正文行为、文案、布局与菜单栏标本均无实质变更，仅将阶段标记由 `framework` 升格为 `final`。
- **证据复用**：依 [documentation-workflow.md](../../../../documentation-workflow.md) Stage 7a 规则复用 Round 3 `PASS`（97/100）及 CEv1 门禁证据，无须重跑宽范围评审。

## Round 4 — 2026-12-03

### 官方 usage 修订独立评审

✅ 结论: FAIL

- 证据门禁：FAILED

Codex Sol `high` 冷评审读取当前专题修订。协调侧核对文档 blob `88c0d745ac61e0582bc6f7864ef02cb4a65fd539`、原型清单（适用时）及 43 路径修订摘要 `a840dc3a2633d2896de8c95adfa4d185c9465e4dba03ccba7f4d28e59785670f`。本轮引用和发现绑定此内容状态。原评审历史继续保留。

- **AGYU-MENU-R4-F1 · 菜单栏文案遗漏实际资格。** 只按版本保证按间隔查询和旧版回退，未覆盖读取开关、选端、已登记形状及新鲜观测抑制。依赖架构确定 periodic 分流。

修订后的这部分契约需要重新独立评审。

## Round 5 — 2026-12-03

### 官方 usage 修订定向复评

✅ 结论: PASS

- 证据门禁：VERIFIED

Codex GPT-6.2 Astra `high` 独立复评，重算 43 路径摘要 `fc290ab1a25a0c0aaa77e0db611ddc40889f2d6ea2f99306bdfbb70be4520820`，与派发候选一致。本文档 blob 为 `7af1ee3bb1f71c1f624e94e5216c8b9ba43a65b1`。复用已有文档结构和差异检查，实查原型清单。

- **AGYU-MENU-R4-F1 已关闭。** 手动与周期入口的资格、较新读数抑制与双语说明一致，复用已核对的标本清单。

本轮接受此文档的局部内容，范围契约证据随上游执行分流闭合。

### 证据补记 — 2026-12-03

沿用原复评通过的菜单栏正文、双语文案和标本。上游执行门禁闭合，范围契约证据已齐。 当前文档 blob 为 `7af1ee3bb1f71c1f624e94e5216c8b9ba43a65b1`，证据门禁已由待范围契约证据推进为 `VERIFIED`。
