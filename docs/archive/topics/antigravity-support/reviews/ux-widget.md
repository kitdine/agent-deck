---
status: historical
topic: antigravity-support
subject: ux/widget.md
retired: 2026-12-09
---

# 评审记录：antigravity-support / ux/widget.md

## Round 1 — 2026-12-01

### 📋 评审报告：antigravity-support / ux/widget.md（framework）

📊 综合评分: 67/100

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

- **WID-R1-F1** `[P1]` [ux/widget.md:28-32](../ux/widget.md#L28-L32)（关联 [Widgets.jsx:1010](../../../../../prototype/src/Widgets.jsx#L1010)） — **遗漏 `WidgetClient` 驱动的其余 3 个用量 Widget 家族（Composition、Trust、Rhythm）**
  - **行为风险**：向 `WidgetClient` 添加 `antigravity` 选项后，WidgetKit 会同步向 Composition（构成）、Trust（归因）、Rhythm（节律）暴露该选项；若 UX 契约完全未覆盖这三者，Antigravity 特有语义（如 `cacheWrite` 恒为 0、无 AgentDeck Provider 归因、旧 wire 缺 `antigravity` scope）将在实现期失去规范。
  - **证据**：现行 [WidgetIntents.swift](../../../../../apps/macos/AgentDeckWidget/WidgetIntents.swift) 中，`WidgetClient` 同时供 Magnitude、Composition、Trust、Rhythm 四个 Widget 消费；[requirements.md:97](../requirements.md#L97) 要求「用量的 `WidgetClient` 与额度的 `QuotaWidgetClient` 都增加 Antigravity 选项」。但 `ux/widget.md:28-32` 的 Usage 列只描述了 Magnitude（今日金额/Token、7/20/90 日桶），对 Composition、Trust、Rhythm 只字未提；`Widgets.jsx:1010` 在 `?agy=` 模式下亦直接过滤掉了其余 3 个家族。
  - 💡 **定向修复**：在 `ux/widget.md` §2/§4 中明确覆盖全部 4 个消费 `WidgetClient` 的用量 Widget 家族（清晰列出继承部分及 Antigravity 特有的无 Provider 归因、部分定价、缺 scope 退化规则），并在原型中补齐验证。
  - **处置**：`-> open`

- **WID-R1-F2** `[P1]` [Widgets.jsx:193](../../../../../prototype/src/Widgets.jsx#L193)（关联 [widget-usage-en-dark.png](../ux/prototype/widget-usage-en-dark.png)） — **用量 Widget 原型丢失周期标签，导致三尺寸实拍标本无法辨识 `Today` / `30 Days`**
  - **行为风险**：直接破坏已发布的用量 Widget 页头契约；Large 卡片主数字 `$25.76` 没有任何 `30 Days` 标示，用户无法判断主数字统计周期。
  - **证据**：现行原生 [WidgetViews.swift:198-201](../../../../../apps/macos/AgentDeckWidget/WidgetViews.swift#L198-L201) 规定 Medium/Large 页头显示 `<Client> · <Period>`（如 `Antigravity · Today` / `Antigravity · 30 Days`），Small 亦保留周期语义。但 `Widgets.jsx:193` 写成 `scopeText = usageClient !== "all" ? dict.clients[usageClient] : ...`，直接丢掉周期；实拍截图 `widget-usage-en-dark.png` 中 Small、Medium、Large 三个卡片右上角全部仅显示 `Antigravity`，Large 卡片主数字下方仅标 `Today $1.54` / `7 Days $6.76`，找不到 `30 Days` 标题。
  - 💡 **定向修复**：按原生 `WidgetViews.swift` 规则修复 `Widgets.jsx` 的页头范围/周期拼接（如 Medium/Large 保留 `Antigravity · Today` / `Antigravity · 30 Days`，Small 保持范围与周期可读），在 `ux/widget.md` §2 写明页头格式并重生成 `widget-usage-en-dark.png`。
  - **处置**：`-> open`

- **WID-R1-F3** `[P1]` [ux/widget.md:40](../ux/widget.md#L40)（关联 [antigravity.js:59-66](../../../../../prototype/src/antigravity.js#L59-L66)、[widget-confirmed-zh-light.png](../ux/prototype/widget-confirmed-zh-light.png)、[widget-solo-en-light.png](../ux/prototype/widget-solo-en-light.png)） — **`agyWidgetWindows` 无条件按已用占比重排窗口顺序，破坏 Codex/Claude 完整容纳时的既定原厂顺序契约**
  - **行为风险**：改变既有 Codex/Claude 在 Medium/Large 完整容纳窗口时的显示顺序，并使同一份 Antigravity 数据在菜单栏（`5h -> 7d -> Gemini Flash`）与 Widget（`Gemini Flash -> 5h -> 7d`）中呈现矛盾行序。
  - **证据**：现行原生 [WidgetDomain.swift:695-701](../../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift#L695-L701) 与已审定 [claude-local-quota/ux/widget.md:33](../../../../topics/claude-local-quota/ux/widget.md#L33)（及第 75 行）规定：Medium 和 Large **能完整容纳全部窗口时保持原厂顺序**，仅在**超出容量需要裁减时**才按「共享窗口优先 + 用量降序」挑选保留子集。而 `antigravity.js:59-66`（`agyWidgetWindows`）与 `Widgets.jsx:876, 906` 在开启 `?agy=` 后对所有客户端都无条件把最高已用占比的窗口置顶；实拍截图 `widget-confirmed-zh-light.png`、`widget-solo-en-light.png`、`widget-dual-zh-dark.png` 中，即使 3 个窗口完全放得下，模型窗 `Gemini Flash · 7 天窗 82%` 仍被提前到 `5 小时窗` 与 `7 天窗` 之上。
  - 💡 **定向修复**：在 `ux/widget.md` §3 及 `antigravity.js` / `Widgets.jsx` 恢复「全部窗口可容纳时保持原厂稳定顺序；仅在需要裁减时选入首要窗口/共享窗口/高占比窗口」的既有契约，确保不破坏 Codex/Claude 现有排序行为并与菜单栏行序一致。
  - **处置**：`-> open`

#### 🟡 建议改进（推荐修复）

- **WID-R1-F4** `[P2]` [ux/widget.md:53](../ux/widget.md#L53)（关联 [ux/widget.md:70](../ux/widget.md#L70)、[Widgets.jsx:202-207](../../../../../prototype/src/Widgets.jsx#L202-L207)、[widget-non_subscription-en-dark.png](../ux/prototype/widget-non_subscription-en-dark.png)） — **`non_subscription` 标本硬渲染为 `Discarded` 且英文页脚在 Small 尺寸折成三行，与 §5 文案表矛盾**
  - **行为风险**：把「首次非订阅不适用」错误显示成「旧额度已失效（`Discarded`）」，且长句在 148/155 pt Small 卡片底部折三行，压迫状态区留白。
  - **证据**：`ux/widget.md:53, 70` 规定非订阅不适用应呈现 `非订阅登录 / Not a subscription sign-in`，仅在已有旧额度失效时显示 `已失效 / Discarded`；但实拍截图 `widget-non_subscription-en-dark.png` 在 Small/Medium/Large 三尺寸全部显示 `Discarded`，且 Small 页脚渲染了长达三行的 `Subscription quota unavailable in Gemini API key mode`，与 §5 第 70 行脱节。
  - 💡 **定向修复**：区分「非订阅不适用」与「切换非订阅导致旧额度失效（`Discarded`）」两态；收紧 Small 卡片状态/页脚短文案（≤ 2 行），对齐 §5 文案表并重生成标本。
  - **处置**：`-> open`

- **WID-R1-F5** `[P2]` [ux/widget.md:66-72](../ux/widget.md#L66-L72)（关联 [WidgetCopy.swift:9-22](../../../../../apps/macos/AgentDeckWidget/WidgetCopy.swift#L9-L22)） — **§5 双语文案表与原生 `WidgetCopy.swift` / `Localizable.xcstrings` 及自身标本多处不一致**
  - **行为风险**：文案表与已发货本地化键存在多处字面差异却未标注是否为故意修改，导致实现期中英文字符串漂移。
  - **证据**：`ux/widget.md:66` 将 Widget Gallery 展示名（`AgentDeck 用量 / AgentDeck usage`）直接列作「名称」，未区分卡片框头实际显示的 `用量 / Usage` 与 `额度 / Quota`（`WidgetCopy.swift:9-10`）；第 67 行写 `account unconfirmed`，原生 [WidgetCopy.swift:22](../../../../../apps/macos/AgentDeckWidget/WidgetCopy.swift#L22) 为 `Account attribution unconfirmed`；第 71 行写 `刚刚读取 / just read`，原生 `WidgetCopy.swift:21` 为 `刚刚更新 / Updated now`，实拍图渲染为 `2m读取` / `read 2m`；第 72 行写 `3h 后重置`（带空格）与 `正在重置`，而原生 `Localizable.xcstrings` 及实拍截图为无空格 `4d后重置`（`%@后重置`）和 `即将重置`。
  - 💡 **定向修复**：逐行校对 §5 双语文案表，明确区分 Gallery 名称与框头标题，将所有既定中英文文案精确对齐 `WidgetCopy.swift` / `Localizable.xcstrings`（若确需修改既定文案须显式注明）。
  - **处置**：`-> open`

- **WID-R1-F6** `[P2]` [ux/widget.md:16-20](../ux/widget.md#L16-L20)（关联 [ux/widget.md:38-40](../ux/widget.md#L38-L40)、[widget-overflow_windows-en-dark.png](../ux/prototype/widget-overflow_windows-en-dark.png)） — **缺失 `unknown_percent`（未知百分比与未知重置）的三尺寸 Widget 标本，且 §1 漏链关键多窗裁减证明图 `widget-overflow_windows-en-dark.png`**
  - **行为风险**：无法通过标本验证 `—` 在 Small 大字区、无填充进度条及缺失重置时间在三尺寸下的排版表现；同时用于证明 3 端多窗溢出裁减（`+3`）的最核心截图未被文档 §1 索引。
  - **证据**：`ux/widget.md:40, 72` 定义了未知百分比选稳定首窗并显示 `—`，但 `docs/topics/antigravity-support/ux/prototype/` 中不存在任何 `widget-unknown_percent-*.png` 标本；[manifest.json](../ux/prototype/manifest.json) 包含已生成的 `widget-overflow_windows-en-dark.png`，但 `ux/widget.md:16-20` 标本表完全漏掉了对它的链接和证明点说明；此外 §3 规定的 `((H-8(N-1))/N)` 均分在 1 窗（Codex）与 3+ 窗（Claude/Antigravity）共存时留白差异明显，需在 §3 显式记录等高块配额与统一字号求解器的权衡。
  - 💡 **定向修复**：补充 `widget-unknown_percent` 三尺寸渲染标本，在 §1 补链 `widget-overflow_windows-en-dark.png` 及新标本的证明点，并在 §3 说明跨端等高块在单窗/多窗混排下的留白预期。
  - **处置**：`-> open`

#### 🟢 优点

- 严格遵循 [requirements.md](../requirements.md) 的 Large 1–3 客户端等块保留策略：从 [widget-overflow_windows-en-dark.png](../ux/prototype/widget-overflow_windows-en-dark.png) 实拍可见，3 端高密度多窗下 Codex、Claude、Antigravity 均保留完整客户端头 + 首窗，多余窗口稳妥折叠为 `+3`，零溢出、零裁切。
- Widget 扩展只读共享快照、绝不触发外部进程或登录查询的架构边界表述清晰，旧 wire 缺 `antigravity` 时的安全退化原则明确。

#### 📝 总结

- **Reviewed state**: `HEAD=28f6330e493136f52d5cc8a36d1f164f628c6254`, `docs/topics/antigravity-support/ux/widget.md` blob `87d6543fbca927f4389edb1b6f55b3a08c6ad650`, `docs/topics/antigravity-support/tasks.md` blob `48ea70a666d31fc1e30a78143e2c8ad6e4a648c5`, `docs/topics/antigravity-support/ux/prototype/manifest.json` SHA-256 `fc8a6f33b4b3319dc2edd7ad1a646d997e832ecb01862d85d421bbf7fb0f1043`, CEv1 content SHA-256 `d335fa094dd9a94fdcdf6229ee2f91fa98628a1d89c5dabf2bb2bc325a105a87`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立评审（`antigravity` / `gemini-4-neon-xhigh`，Round 1，Stage 4 `framework`）；主控线程核验评审报告与机械校验后落盘记录；Target Class: `Design or Contract`，覆盖 [ux/widget.md](../ux/widget.md) 与 9 张 Widget 渲染标本。
- **Evidence**:
  - `git diff --check`、`make check-whitespace` 退出码 `0`；`(cd prototype && node --test src/*.test.js)` 193 pass / 0 fail；`(cd prototype && node tools/antigravity-specimens.mjs --check)` 152 项断言通过。
  - 源码核验覆盖 `apps/macos/AgentDeckWidget/WidgetIntents.swift`、`WidgetViews.swift`、`WidgetDomain.swift`、`WidgetCopy.swift`、`prototype/src/Widgets.jsx`、`antigravity.js` 及 `docs/topics/claude-local-quota/ux/widget.md`，并逐图目视复核 9 张 Widget PNG 标本。
- **裁决说明**：存在 3 项 P1 严重家族遗漏/周期丢失/排序破坏缺陷与 3 项 P2 状态/文案/标本缺口，依零延期规则判定 `FAIL`，须全部修复后进入 Round 2 复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 2 — 2026-12-01

### 📋 复评报告：antigravity-support / ux/widget.md（Round 2，framework）

📊 综合评分: 97/100

✅ 结论: PASS

#### Round 1 问题逐项复核（`WID-R1-F1`–`WID-R1-F6`）

| 编号 | 级别 | 复核结论 | 修复落点与独立核验证据 |
| --- | --- | --- | --- |
| **WID-R1-F1** | `P1` | **closed** | [ux/widget.md:33-42](../ux/widget.md#L33-L42) 完整覆盖 Magnitude、Composition、Trust、Rhythm 四家族及旧 wire 局部降级；[widget-usage-en-dark.png](../ux/prototype/widget-usage-en-dark.png)、[widget-composition-en-dark.png](../ux/prototype/widget-composition-en-dark.png)、[widget-trust-en-dark.png](../ux/prototype/widget-trust-en-dark.png)、[widget-rhythm-en-dark.png](../ux/prototype/widget-rhythm-en-dark.png)、[widget-usage-legacy-en-dark.png](../ux/prototype/widget-usage-legacy-en-dark.png) 实拍无误。 |
| **WID-R1-F2** | `P1` | **closed** | [Widgets.jsx:186-192](../../../../../prototype/src/Widgets.jsx#L186-L192) 与 [ux/widget.md:42](../ux/widget.md#L42) 恢复 Medium/Large `Antigravity · Today` / `Antigravity · 30 Days` 页头与 Small 周期+范围标签，对齐 [WidgetViews.swift:198-205](../../../../../apps/macos/AgentDeckWidget/WidgetViews.swift#L198-L205)。 |
| **WID-R1-F3** | `P1` | **closed** | [antigravity.js:87-96](../../../../../prototype/src/antigravity.js#L87-L96) 与 [quotaLayout.js:191-214](../../../../../prototype/src/quotaLayout.js#L191-L214) 完整容纳保持原厂顺序、仅溢出裁减时按优先级选窗，对齐 [WidgetDomain.swift:695-701](../../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift#L695-L701)。 |
| **WID-R1-F4** | `P2` | **closed** | [Widgets.jsx:818-832](../../../../../prototype/src/Widgets.jsx#L818-L832) 清晰拆分 [widget-non_subscription-en-dark.png](../ux/prototype/widget-non_subscription-en-dark.png)（首次非订阅，Small ≤ 2 行）与 [widget-non_subscription_discarded-en-dark.png](../ux/prototype/widget-non_subscription_discarded-en-dark.png)（旧额度失效）。 |
| **WID-R1-F5** | `P2` | **closed** | [ux/widget.md:81-100](../ux/widget.md#L81-L100) 清晰区分 Gallery、配置意图与卡片框头，逐项对齐 [WidgetCopy.swift](../../../../../apps/macos/AgentDeckWidget/WidgetCopy.swift) 与 [Localizable.xcstrings](../../../../../apps/macos/AgentDeckWidget/Localizable.xcstrings)。 |
| **WID-R1-F6** | `P2` | **closed** | 新增并索引双语 [widget-unknown_percent-en-dark.png](../ux/prototype/widget-unknown_percent-en-dark.png) / [widget-unknown_percent-zh-light.png](../ux/prototype/widget-unknown_percent-zh-light.png)（三尺寸 `—` 与清晰空轨道）；§1 索引全部 22 张 Widget PNG；§3 对齐 Epoch 7 决策 2 并复用 v0.8.0 [WidgetDomain.swift:540-542](../../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift#L540-L542) 双块弹性高度让渡。 |

#### 🟢 复核结论（含 Epoch 7 两项决策核验）

- **决策 1（`remaining_amount`）**：[ux/widget.md:59](../ux/widget.md#L59)、[ux/widget.md:111](../ux/widget.md#L111) 明确省略原始余量与单位，双语 `widget-unknown_percent-*.png` 仅显示 `—` 与空轨道。
- **决策 2（Large 1–2 订阅方案 A）**：保留 `com.kitdine.agentdeck.widget.quota` 与 `client`（默认 Codex），新增 `secondClient: QuotaWidgetSecondaryClient?`（默认 Claude，选项 `none|codex|claude|antigravity`），实拍 [widget-default-en-light.png](../ux/prototype/widget-default-en-light.png)、[widget-confirmed-zh-light.png](../ux/prototype/widget-confirmed-zh-light.png)、[widget-dual-zh-dark.png](../ux/prototype/widget-dual-zh-dark.png)、[widget-solo-en-light.png](../ux/prototype/widget-solo-en-light.png)、[widget-duplicate-en-dark.png](../ux/prototype/widget-duplicate-en-dark.png)、[widget-not-selected-en-light.png](../ux/prototype/widget-not-selected-en-light.png)、[widget-reading_off-en-dark.png](../ux/prototype/widget-reading_off-en-dark.png) 与 [widget-overflow_windows-en-dark.png](../ux/prototype/widget-overflow_windows-en-dark.png) 均宽敞清晰、零裁切、零重叠。无新增或残留缺陷。

#### 📝 总结

- **Reviewed state**: `HEAD=28f6330e493136f52d5cc8a36d1f164f628c6254`, `docs/topics/antigravity-support/ux/widget.md` blob `7a16de8ed63743eef1bc4d6b150b1c4768137f3c`, `docs/topics/antigravity-support/tasks.md` blob `48ea70a666d31fc1e30a78143e2c8ad6e4a648c5`, `docs/topics/antigravity-support/ux/prototype/manifest.json` SHA-256 `811af73e100636bf594c5f66cd8f5bb8c2a94e7a73c2f4afd20a84aeba83d964`, CEv1 content SHA-256 `1f74ce84d08b69f157232f3cb09efb81b598e4c66f248f6da25f031bd7487fe6`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Round 2）；主控线程核验后落盘。Target Class: `Design or Contract`，覆盖 [ux/widget.md](../ux/widget.md) 与全部 22 张 Widget PNG。
- **Evidence**: `git diff --check`、`make check-whitespace` 退出码 `0`；`node --test src/*.test.js` 201 pass / 0 fail；`antigravity-specimens.mjs --check` 241 用例通过；逐图审阅全部 22 张 Widget PNG。
- **裁决说明**：裁决为 `PASS`；Round 3 最终清单 `caee239a7467263ad13ff95057d32bf1d634e937dbbb1fff99393b9866dc247d` 核验全部 22 张 Widget PNG 与正文零漂移，CEv1 门禁 `3/3 VERIFIED`（`cd360bcdf0f64d6b2faa4dfa24c3afc8682cd36cf4608d02ce4561d7c5d4d055`）。
- **Completion gate**: `VERIFIED`

## Stage 7a Finalization — 2026-12-01

- **影响评估**：已审定的 [architecture.md](../architecture.md)（Round 2 PASS `96/100`，提交 `51a1acfabf8375830c8dd9aa52364cc0366acfef`）§8 对账矩阵完整供给本文 §6 全部数据与交互需求（含独立 `AppGroupQuotaWindow`、`shared` 标记、双槽 `QuotaWidgetIntent` 方案 A 与 5 处 Swift 改造），零拒绝项；正文行为、文案、布局与 22 张 Widget PNG 均无实质变更，仅将阶段标记由 `framework` 升格为 `final`。
- **证据复用**：依 [documentation-workflow.md](../../../../documentation-workflow.md) Stage 7a 规则复用 Round 2 `PASS`（97/100）及 CEv1 门禁证据，无须重跑宽范围评审。
