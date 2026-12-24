---
status: active
topic: opencode-support
subject: ux/widget.md
---

# ux/widget.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

以下发现的完整内容见同批记录，编号相同：

- **OCS-R1-F2 · P1**：第 23–30 行，会话批次兼容，见 [架构记录](architecture.md)。
- **OCS-R1-F5 · P2**：第 46–48 行，原生 VoiceOver 验收违反项目规则，见 [菜单栏 UX 记录](ux-menubar.md)。
- **OCS-R1-F6 · P2**：第 39–50 行，新增状态缺渲染标本，见 [菜单栏 UX 记录](ux-menubar.md)。

处置：三项均 OPEN，Beads `ad-opencode-support-doc-ux-widget`。

#### 🟡 建议改进

- **OCS-R1-F7 · P3**：第 25–26 行，本地化文案与基线不符，见 [菜单栏 UX 记录](ux-menubar.md)。处置：OPEN，Beads `ad-opencode-support-doc-ux-widget`。

#### 🟢 优点

沿用既有用量卡与系统编辑器结构，不新增额度卡片。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，Codex `gpt-6.3-astra` medium，请求 `v0110-t3-design-review-01`，未参与起草。作者为 OpenCode `openai/gpt-6.2-sol`。同一份批量报告覆盖本专题六份文档，各文档结论分别记录，共用发现按编号互相引用。只读对照版本契约 T3 行与 A1、A3、三项用户决定、现行规格与源码。主控抽查 F1、F2、F3、F5 的证据属实后记录结论。UX 按框架草案评审，最终交互与标本尚未评审。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `c2de515ee181f83be6149c678636431e3595ea16`，architecture.md `78df3b18f9011d16bfc29130ea7214b70740eb27`，tasks.md `8bcf23c833409d152686aff75a046322459ed228`，ux/cli.md `95ce9c9bff87e8266e8ecc63bdcc84e35ec578f0`，ux/menubar.md `c4fb1d46373d8570d51877509696656d3a77b7cf`，ux/widget.md `df09a263b4ba13f8a8c929082259e74ada6b5abc`。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未运行 Go 或 XCTest，未构建 App，未读取本机 OpenCode 数据库，未验证新增原型渲染。

#### 下一步指令

修复：opencode-support / reviews/ux-widget.md / OCS-R1-F2、OCS-R1-F5、OCS-R1-F6、OCS-R1-F7

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**OCS-R2-F2 · P1**。第 14–18、23–31、37–39 行规定 All 接入且兼容旧配置，但旧 Widget 收到新 App Group 的同名模型会产生相同列表 ID。旧发布缺 OpenCode 的正向回退不能覆盖这一反向场景。见 [架构记录](architecture.md)。处置：OPEN

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

两张画廊均含 4 类共 12 张卡，小号 model-x 和 provider-a 完整。四张对比图的 XL 第四行与底部时效说明无遮挡。旧发布前三行仍见 350、300、260。当前第四行 230，目录覆盖 66.7%，Provider 金额为横线，符合 `apps/macos/AgentDeckShared/WidgetClientComparison.swift:54-59` 的取值。

#### 📝 总结

评审者为 Codex 同 harness 全新冷会话，GPT-6.3 Astra，high，与修复者 GPT-6.2 Sol 不同模型。采用只读源码对照、上轮发现追踪与定向反例分析。对照共享组件、真实旧解码器和 App Group 投影。`apps/macos/AgentDeckWidget/WidgetIntents.swift:3-14,66-93` 的用量与额度枚举分开，`apps/macos/AgentDeckShared/WidgetClientComparison.swift:131-143` 按客户端取行。对比只适用 XL。没有执行原生 WidgetKit、实际 App Group 或宿主冷启动。按项目规则不执行系统辅助功能和 Tab 导航。

Reviewed state 为 `t3/opencode-usage-design` 的 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加工作树 `docs/topics/opencode-support/ux/widget.md`，Git blob `284640ab971df6eccab1d2ac7618b29dd4b89067`。原型 12 个文件按 Breakdown、ModelLabel、Popover、Readability、Widgets、i18n、main、OpenCodeSpecimens、opencodeSpecimens、opencodeUsage、opencodeUsage.test、出图工具的顺序，以 `git hash-object` 输出逐行再经 `git hash-object --stdin` 得 `f15a929006e139a3c14a81b3efd8a061478ad632`。标本逐图复核，内容标识见本文登记表。

本批 `git hash-object`、`git status --short`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js` 退出码均为 0。六份文档及 14 张 PNG 匹配，原型测试 325/325。diff 检查仅覆盖已跟踪改动，未跟踪文件另行只读核对。未重出标本，未运行 Go、Xcode 或联合验收，未查询完成门禁。

#### 上轮发现处置

- OCS-R1-F2 CLOSED。第 23–35 行明确旧 12 项继续可读，缺端不回填 All，见 [架构记录](architecture.md)。
- OCS-R1-F5 CLOSED。第 65–68 行排除系统辅助功能与 Tab 验收，见 [菜单栏记录](ux-menubar.md)。
- OCS-R1-F6 CLOSED。第 50–65 行登记两张三尺寸画廊及四张当前和旧发布对比图，原提状态均可见，见 [菜单栏记录](ux-menubar.md)。
- OCS-R1-F7 CLOSED。第 27–31 行符合 `apps/macos/AgentDeckWidget/Localizable.xcstrings:52-54`，见 [菜单栏记录](ux-menubar.md)。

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

逐张核对两张四种卡片的三尺寸图及四张 XL 对比图。小构成卡完整显示模型和 Provider，中、大尺寸同名分行。当前 XL 四行共用 Token 尺度，OpenCode 230 Token、66.7% 目录覆盖，实付金额横线。两张旧发布标本前三行有数值，第四行保留单端不可用与缺项原因。与现行卡片样式一致，未见重叠、截断或协议字段。

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷上下文独立会话，未参与起草或修复。评审者使用 `gpt-6.2-sol`（`xhigh`），与修复者 `gpt-6.3-astra` 分属不同模型。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob `3f4d6ff4befc20961da90d6da53fc4b170da4f1b`。本页标本登记行的 Git blob `adee6e1df7d9de3042e39720fcb8afeea5914b0f`，三页 18 行合并登记清单 blob `b4b699c4071ae22a0a55d84f7ebd90fdd4c7b22a`（按 CLI、菜单栏、Widget 页序连接原始 PNG 表格行，保留换行）。
- 证据命令与退出码：`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。五份未跟踪草稿另经 `git diff --no-index --check /dev/null <文档>` 检查，每份退出 1（存在文件差异），均无空白错误输出。 `node --test prototype/src/opencodeUsage.test.js` 退出 0（5/5）。用现存 `prototype/preview.html`（blob `f76972e63fa2d67ac3461a852d0bb2cd4bc02562`）执行 `node prototype/tools/opencode-specimens.mjs --check`，退出 0（20/20，写入 0 张图）。已用 `git hash-object` 对齐 18 张登记 PNG，逐张打开核对。
- 对照 `docs/topics/opencode-support/ux/widget.md:16–43,54–70` 和 `apps/macos/AgentDeckShared/WidgetClientComparison.swift:51–61`。新旧解码、宿主重编码、冷读以及 8 MiB 上限仍属后续原生候选的验证。
- 未覆盖范围：未运行 Go、XCTest 或原生 App/Widget 验收，未打开真实 OpenCode 库、真实 AgentDeck 状态或 App Group。 浏览器检查使用工作区已有的预览文件，未重新构建或写入标本。

#### 上轮发现处置

- `OCS-R2-F2` CLOSED。`docs/topics/opencode-support/architecture.md:278–295` 把唯一限定名写入旧 `model` 与计价 `key`，同行可选扩展仅负责新显示，无额外可累加记录。`apps/macos/AgentDeckShared/DesktopWire.swift:632–648,819–838` 和 `apps/macos/AgentDeckApp/MenuBarViewModel.swift:1179–1195` 支持该读法。`docs/topics/opencode-support/tasks.md:188–191,206–207,227–229` 明列旧版、重编码丢扩展和计价开关测试。未登记来源的全局覆盖另见 `OCS-R3-F3`。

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

本文档的改动：混合超限状态下的显示规则与文案。界面尚未渲染，由 `widget-usage` 验收。

- **评审者与方法** 末轮评审者为 T3 Code 中的 Claude Opus 5.6（high）冷会话，与执笔的 Codex gpt-6.2-sol 分属不同 harness，只读。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `66e5294c680e0ad37beab2cc68db603e9bcb1e17` 上的未提交文档修订。六份文档的 Git blob：`requirements.md` `b2074c6c8602f4e9ff45d87f020739e5e09a1475`、`architecture.md` `29c98a2606090664bbb53f503646f7f9ae418205`、`ux/cli.md` `2a0bcad5903f24e74879db292edbd59d448b9612`、`ux/menubar.md` `4a0785435594af5c299892060569972895b7cf59`、`ux/widget.md` `366ad541de8f0151d11465648f66793049489ba9`、`tasks.md` `faac8c71860baac7e81a411bf0337062c3236e30`。六份合并的补丁指纹（`git diff HEAD -- docs/topics/opencode-support` 的 `git hash-object`）为 `a8db42652d368514c9846c9c7f72fb8052e12016`。
- **未覆盖范围** 没有运行产品测试，没有渲染界面，没有打开真实的 OpenCode 数据库。
