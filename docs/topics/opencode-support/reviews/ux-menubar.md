---
status: active
topic: opencode-support
subject: ux/menubar.md
---

# ux/menubar.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**OCS-R1-F2 · P1** 同 [架构记录](architecture.md) 的同号发现：第 11–24 行追加第五个筛选项牵连会话批次兼容。处置：OPEN，Beads `ad-opencode-support-doc-ux-menubar`。

**OCS-R1-F5 · P2 · ux/menubar.md 第 43–44 行，ux/widget.md 第 46–48 行**

- 风险：两份草稿都要求原生 VoiceOver 验收，执行时会违反强制项目规则。
- 依据：`.agent-instructions/project-rules.md` 第 484–491 行永久禁止通过系统辅助功能做测试、验证或验收（主控已核对）。
- 💡 修复：删除这类原生验收要求，可保留不改系统配置的进程内视图树断言。系统辅助功能与 Tab 导航记为按规则不执行，不列为剩余工作。
- 处置：OPEN，Beads `ad-opencode-support-doc-ux-menubar`。

**OCS-R1-F6 · P2 · ux/cli.md 第 52–55 行，ux/menubar.md 第 35–45 行，ux/widget.md 第 39–50 行，tasks.md 第 66–68 行**

- 风险：既有标本没有证明第五项筛选、第四行对比、同名模型区分、旧发布缺 OpenCode、独立对账与综合报表共存，草稿也承认这些状态待渲染。据此无法批准最终 UX 和可实施的分解。
- 依据：`docs/documentation-workflow.md` 第 189–205、475–485 行要求适用阶段有渲染标本与内容标识。`prototype/README.md` 第 362–368 行现有对应舞台描述的是 Antigravity。
- 💡 修复：分清框架评审与最终评审的边界，在共享原型上补齐新增状态并登记标本内容标识，再批准最终 UX 与分解。不另建原型。
- 处置：OPEN，Beads `ad-opencode-support-doc-ux-menubar`。

#### 🟡 建议改进

**OCS-R1-F7 · P3 · ux/menubar.md 第 26–30 行，ux/widget.md 第 25–26 行**

- 风险：声称沿用的本地化文案与基线不符，实现和验收可能各用一套。
- 依据：`apps/macos/AgentDeckApp/DesktopCopy.swift` 第 51–53 行为 `Some data unavailable`、`No local activity today`、`No activity in this snapshot`；`MenuBarPanelViews.swift` 第 185–197 行不可用分支用 `DesktopCopy.partial`；Widget `Localizable.xcstrings` 第 52 行中文为「该端用量数据不可用」。
- 💡 修复：引用实际的共享键与中英文。确需新增独立状态时写明是新增及其出现条件。
- 处置：OPEN，Beads `ad-opencode-support-doc-ux-menubar`。

#### 🟢 优点

菜单栏筛选的等宽与两行回退、Widget 四种用量卡与 XL 对比都与现有结构吻合。未依赖 T5 将移除的底栏或窄窗，未新增额度查询或卡片。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，Codex `gpt-6.3-astra` medium，请求 `v0110-t3-design-review-01`，未参与起草。作者为 OpenCode `openai/gpt-6.2-sol`。同一份批量报告覆盖本专题六份文档，各文档结论分别记录，共用发现按编号互相引用。只读对照版本契约 T3 行与 A1、A3、三项用户决定、现行规格与源码。主控抽查 F1、F2、F3、F5 的证据属实后记录结论。UX 按框架草案评审，最终交互与标本尚未评审。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `c2de515ee181f83be6149c678636431e3595ea16`，architecture.md `78df3b18f9011d16bfc29130ea7214b70740eb27`，tasks.md `8bcf23c833409d152686aff75a046322459ed228`，ux/cli.md `95ce9c9bff87e8266e8ecc63bdcc84e35ec578f0`，ux/menubar.md `c4fb1d46373d8570d51877509696656d3a77b7cf`，ux/widget.md `df09a263b4ba13f8a8c929082259e74ada6b5abc`。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未运行 Go 或 XCTest，未构建 App，未读取本机 OpenCode 数据库，未验证新增原型渲染。

#### 下一步指令

修复：opencode-support / reviews/ux-menubar.md / OCS-R1-F2、OCS-R1-F5、OCS-R1-F6、OCS-R1-F7

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **OCS-R2-F2 · P1**。第 20–22 行的分行在旧 App 读取新 All 计价行时存在重复 ID，见 [架构记录](architecture.md)。处置：OPEN
- **OCS-R2-F3 · P1**。第 21、60–63 行与四张当前标本把目录估算和实付缺口混用，见 [架构记录](architecture.md)。处置：OPEN

**OCS-R2-F6 · P2 · 会话页把已有的用量会话信息一并隐藏**

- 位置为 `docs/topics/opencode-support/ux/menubar.md:20-23,49-56`。当前场景已有 230 Token、1 个会话和 1 个项目，切到会话页仍固定显示整卡“部分数据不可用”。文档承诺的用量会话计数与已证项目槽位没有对应状态，读者无法分辨仅 origin 不可用和用量也不可用。
- 依据为 `prototype/src/Popover.jsx:2183-2188` 的无条件分支和 `prototype/src/opencodeUsage.js:55,77-83`。`prototype/tools/opencode-specimens.mjs:20-21,55-60` 仅核查构成和旧发布用量页。原生同步入口 `apps/macos/AgentDeckApp/SessionScopeController.swift:403-410,442-447` 以所选客户端查询和取视图。
- 建议在已有会话页展示可证的用量计数和有证据的项目，只有 origin、正文及信号区域降级。明确在入口或调用处阻止 OpenCode 请求，旧发布缺 scope 单列不可用。更新共享原型、登记对应状态，任务 8 核对页面切换及请求数为零。
- 处置：OPEN

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

逐图确认四张当前图和两张旧发布图都是 420 像素宽。五筛选同排、五面板标签和状态点完整，保留顶部 Provider 和右下 Health，无底部服务商摘要。两条同名模型各 115，四片合计 230。

#### 📝 总结

评审者为 Codex 同 harness 全新冷会话，GPT-6.3 Astra，high，与修复者 GPT-6.2 Sol 不同模型。采用只读源码对照、上轮发现追踪与定向反例分析。核对 T5 `docs/topics/menubar-popover-simplification/ux/menubar.md:13-18`、T7 `docs/topics/quota-stability/requirements.md:22-25`、本地化和原型分支。没有执行浏览器切换、原生布局或动态刷新。按项目规则不执行系统辅助功能和 Tab 导航。

Reviewed state 为 `t3/opencode-usage-design` 的 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加工作树 `docs/topics/opencode-support/ux/menubar.md`，Git blob `d1ab00b6483ad272775c2e65c9079a9754978166`。原型 12 个文件按 Breakdown、ModelLabel、Popover、Readability、Widgets、i18n、main、OpenCodeSpecimens、opencodeSpecimens、opencodeUsage、opencodeUsage.test、出图工具的顺序，以 `git hash-object` 输出逐行再经 `git hash-object --stdin` 得 `f15a929006e139a3c14a81b3efd8a061478ad632`。标本逐图复核，内容标识见本文登记表。

本批 `git hash-object`、`git status --short`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js` 退出码均为 0。六份文档及 14 张 PNG 匹配，原型测试 325/325。diff 检查仅覆盖已跟踪改动，未跟踪文件另行只读核对。未重出标本，未运行 Go、Xcode 或联合验收，未查询完成门禁。

#### 上轮发现处置

- OCS-R1-F2 CLOSED。第 13–16、22 行将用量筛选与固定批次分开，见 [架构记录](architecture.md)。
- OCS-R1-F5 CLOSED。第 67–70 行排除系统辅助功能和 Tab 验收，符合 `.agent-instructions/project-rules.md:484-492`。
- OCS-R1-F6 CLOSED。第 49–65 行、`docs/topics/opencode-support/ux/cli.md:60-73`、`docs/topics/opencode-support/ux/widget.md:50-65` 已登记 14 张共享原型标本，覆盖上轮点名的五项、四行、同名模型、缺范围及两种报表。逐张核对通过身份检查，新增语义问题单列。
- OCS-R1-F7 CLOSED。第 25–35 行与 `apps/macos/AgentDeckApp/DesktopCopy.swift:51-54,106`、`apps/macos/AgentDeckApp/Localizable.xcstrings:919-934,1771-1786,3968-3983,4225-4240,5146-5161` 的实际键值一致。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

逐张核对四张构成、两张旧用量和四张会话标本。420 pt 内五个客户端和五个面板标签均可读。当前构成两条同名模型各 115 Token，四片用量为 125、31、74、0。当前会话页保留 1 个会话、1 个项目及 Project Alpha，旧发布缺范围时无假零。中英文及浅深样式与既有窗口组件一致，未见重叠、截断或协议字段。

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷上下文独立会话，未参与起草或修复。评审者使用 `gpt-6.2-sol`（`xhigh`），与修复者 `gpt-6.3-astra` 分属不同模型。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob `142b49c46604815dacf49d9798778f0e79cc9998`。本页标本登记行的 Git blob `88c31e4cf31f12577441277258c996bf3f01c6ec`，三页 18 行合并登记清单 blob `b4b699c4071ae22a0a55d84f7ebd90fdd4c7b22a`（按 CLI、菜单栏、Widget 页序连接原始 PNG 表格行，保留换行）。
- 证据命令与退出码：`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。五份未跟踪草稿另经 `git diff --no-index --check /dev/null <文档>` 检查，每份退出 1（存在文件差异），均无空白错误输出。 `node --test prototype/src/opencodeUsage.test.js` 退出 0（5/5）。用现存 `prototype/preview.html`（blob `f76972e63fa2d67ac3461a852d0bb2cd4bc02562`）执行 `node prototype/tools/opencode-specimens.mjs --check`，退出 0（20/20，写入 0 张图）。已用 `git hash-object` 对齐 18 张登记 PNG，逐张打开核对。
- 定向浏览器检查覆盖会话往返及旧发布切回 Codex 的 350 Token。旧 App 遇到从未登记 OpenCode 的新发布时的全局覆盖标志见架构 `OCS-R3-F3`。本页要求单端不可用不影响其他端，修订落点在 v1 供应与冻结原生测试。
- 未覆盖范围：未运行 Go、XCTest 或原生 App/Widget 验收，未打开真实 OpenCode 库、真实 AgentDeck 状态或 App Group。 浏览器检查使用工作区已有的预览文件，未重新构建或写入标本。

#### 上轮发现处置

- `OCS-R2-F2` CLOSED。`docs/topics/opencode-support/architecture.md:278–295` 把唯一限定名写入旧 `model` 与计价 `key`，同行可选扩展仅负责新显示，无额外可累加记录。`apps/macos/AgentDeckShared/DesktopWire.swift:632–648,819–838` 和 `apps/macos/AgentDeckApp/MenuBarViewModel.swift:1179–1195` 支持该读法。`docs/topics/opencode-support/tasks.md:188–191,206–207,227–229` 明列旧版、重编码丢扩展和计价开关测试。未登记来源的全局覆盖另见 `OCS-R3-F3`。
- `OCS-R2-F3` CLOSED。`docs/topics/opencode-support/architecture.md:194–220` 区分目录/API 等价显示成本与实付证据，`docs/topics/opencode-support/ux/cli.md:20–26,73–80` 和 `docs/topics/opencode-support/ux/menubar.md:20–23` 保留有价部分。样本核对 OpenCode ≈$0.23、All ≈$0.83，实付已知小计仍为 $0.60，匹配 `cmd/agentdeck/usage_stats_layout.go:94–105` 和 `apps/macos/AgentDeckShared/WidgetClientComparison.swift:54–61`。
- `OCS-R2-F6` CLOSED。`docs/topics/opencode-support/ux/menubar.md:22–45,66–80` 和四张会话标本区分当前有用量与旧发布缺范围。`docs/topics/opencode-support/architecture.md:299–319`、`docs/topics/opencode-support/tasks.md:195–207` 明确同期间计数、项目、无 origin 请求及旧请求晚到的断言。

## Round 4 — 2026-12-24

### 📋 文档复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无。

#### 📝 总结

本文档随 2026-12-23 的两项用户决定（可读的新库自动计入并去重；大库改成分段读取）一起修订，与另外五份文档作为一个整体经八次评审后通过。修订起因、每次评审的结论与发现、主控裁定和十条残余限制写在[架构记录](architecture.md)的 Round 12，这里不重复。

本文档的改动：OpenCode 对账说明放进现有 Health 详情说明区，单独出现时不点亮底栏提示点，不改变按钮的可访问名称；五种条件的中英文成品文案与标本条目。界面尚未渲染，由 `menubar-usage` 验收。

- **评审者与方法** 末轮评审者为 T3 Code 中的 Claude Opus 5.6（high）冷会话，与执笔的 Codex gpt-6.2-sol 分属不同 harness，只读。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `66e5294c680e0ad37beab2cc68db603e9bcb1e17` 上的未提交文档修订。六份文档的 Git blob：`requirements.md` `b2074c6c8602f4e9ff45d87f020739e5e09a1475`、`architecture.md` `29c98a2606090664bbb53f503646f7f9ae418205`、`ux/cli.md` `2a0bcad5903f24e74879db292edbd59d448b9612`、`ux/menubar.md` `4a0785435594af5c299892060569972895b7cf59`、`ux/widget.md` `366ad541de8f0151d11465648f66793049489ba9`、`tasks.md` `faac8c71860baac7e81a411bf0337062c3236e30`。六份合并的补丁指纹（`git diff HEAD -- docs/topics/opencode-support` 的 `git hash-object`）为 `a8db42652d368514c9846c9c7f72fb8052e12016`。
- **未覆盖范围** 没有运行产品测试，没有渲染界面，没有打开真实的 OpenCode 数据库。
