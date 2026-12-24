---
status: active
topic: opencode-support
subject: ux/cli.md
---

# ux/cli.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

以下发现的完整内容见同批记录，编号相同：

- **OCS-R1-F1 · P1**：第 16–24 行，非交互路径的客户端限制，见 [架构记录](architecture.md)。
- **OCS-R1-F6 · P2**：第 52–55 行，新增状态缺渲染标本，见 [菜单栏 UX 记录](ux-menubar.md)。

处置：两项均 OPEN，Beads `ad-opencode-support-doc-ux-cli`。

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

独立对账与综合报表的量分开呈现，差额只在对账入口可见。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，Codex `gpt-6.3-astra` medium，请求 `v0110-t3-design-review-01`，未参与起草。作者为 OpenCode `openai/gpt-6.2-sol`。同一份批量报告覆盖本专题六份文档，各文档结论分别记录，共用发现按编号互相引用。只读对照版本契约 T3 行与 A1、A3、三项用户决定、现行规格与源码。主控抽查 F1、F2、F3、F5 的证据属实后记录结论。UX 按框架草案评审，最终交互与标本尚未评审。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `c2de515ee181f83be6149c678636431e3595ea16`，architecture.md `78df3b18f9011d16bfc29130ea7214b70740eb27`，tasks.md `8bcf23c833409d152686aff75a046322459ed228`，ux/cli.md `95ce9c9bff87e8266e8ecc63bdcc84e35ec578f0`，ux/menubar.md `c4fb1d46373d8570d51877509696656d3a77b7cf`，ux/widget.md `df09a263b4ba13f8a8c929082259e74ada6b5abc`。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未运行 Go 或 XCTest，未构建 App，未读取本机 OpenCode 数据库，未验证新增原型渲染。

#### 下一步指令

修复：opencode-support / reviews/ux-cli.md / OCS-R1-F1、OCS-R1-F6

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **OCS-R2-F3 · P1**。第 20–24、60–73 行将有价部分的成本示为横线。见 [架构记录](architecture.md)。处置：OPEN
- **OCS-R2-F4 · P1**。第 17、145–146 行的同名模型分行必须延伸到共用的映射及缺价文本。见 [任务记录](tasks.md)。处置：OPEN

**OCS-R2-F5 · P2 · 英文 stdout 标本的时间和层级偏离现行契约**

- 位置为 `docs/topics/opencode-support/ux/cli.md:60-77,93-105,125-136` 及两张登记图。当前和缓存的文本时间都是 UTC 的 `T…Z` 形式，未注明机器时区。两张图的 stats 还以完整 stdout 名义展示简写标题和一行总数，省略既有范围、KPI、趋势等布局，容易把节选当新模板。非 UTC 主机上对账时刻可能落在读者理解的另一天。
- 依据为 `docs/specs/cli-design.md:2339-2358,4548-4563`、`cmd/agentdeck/usage_stats_layout.go:21-44` 和 `prototype/src/opencodeUsage.js:109-123`。例如在洛杉矶，2026 年 8 月 18 日 14:01 UTC 对应当日 07:01，当地时区名须随人读值给出。JSON 仍可保留 UTC。
- 建议正文和两张图采用现有本地时间渲染及显式时区，保留 JSON 原时刻。综合统计按已有布局呈现，若只展示有变化的区域，在输出外明确标示节选并保留原字段样式。补非 UTC 夹具检查。
- 处置：OPEN

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

两幅图均为英文，当前明细 191 加已留存 39 得 230，正负差额、来源累计和历史消费分别呈现。未把差额计入费用。

#### 📝 总结

评审者为 Codex 同 harness 全新冷会话，GPT-6.3 Astra，high，与修复者 GPT-6.2 Sol 不同模型。采用只读源码对照、上轮发现追踪与定向反例分析。沿命令解析、统计、序列化、文本和交互分支核查。`internal/usage/usage.go:304-323` 的 Signals 已为 JSON 忽略字段，`cmd/agentdeck/main.go:5156-5180` 允许独立输出告警。`cmd/agentdeck/usage_stats_layout.go:65-71` 与 `cmd/agentdeck/usage_stats_viewer.go:317,470-471` 均有文案入口。未运行实际 CLI、PTY、分栏与时区测试。

Reviewed state 为 `t3/opencode-usage-design` 的 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加工作树 `docs/topics/opencode-support/ux/cli.md`，Git blob `1e9195ec78c8e3c540ab33bfb9f89263b467130c`。原型 12 个文件按 Breakdown、ModelLabel、Popover、Readability、Widgets、i18n、main、OpenCodeSpecimens、opencodeSpecimens、opencodeUsage、opencodeUsage.test、出图工具的顺序，以 `git hash-object` 输出逐行再经 `git hash-object --stdin` 得 `f15a929006e139a3c14a81b3efd8a061478ad632`。标本逐图复核，内容标识见本文登记表。

本批 `git hash-object`、`git status --short`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js` 退出码均为 0。六份文档及 14 张 PNG 匹配，原型测试 325/325。diff 检查仅覆盖已跟踪改动，未跟踪文件另行只读核对。未重出标本，未运行 Go、Xcode 或联合验收，未查询完成门禁。

#### 上轮发现处置

- OCS-R1-F1 CLOSED。第 26–32 行和 `docs/topics/opencode-support/architecture.md:130-138` 对三条路径及独立 signals 拒绝均有规定，见 [架构记录](architecture.md)。
- OCS-R1-F6 CLOSED。第 60–73 行及两图补齐综合统计、信号告警与单独对账的并列展示，见 [菜单栏记录](ux-menubar.md)。标本中的金额和时间另按本轮发现处理。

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

浅、深两张英文标本均呈现既有抬头和两列 KPI，并在标题栏标明节选。核对了 230 已记账 Token、≈$0.23、66.67% 覆盖，同名模型映射和缺价分开。对账标本把 +20、−5 和留存 39 Token 独立显示。两张图均无可见重叠、截断或协议字段。

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷上下文独立会话，未参与起草或修复。评审者使用 `gpt-6.2-sol`（`xhigh`），与修复者 `gpt-6.3-astra` 分属不同模型。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob `2d7daf7213fc2cb4ff62d4da71594dbb1367af34`。本页标本登记行的 Git blob `b9a4015c9c6730b3bfd2a1b43423dd6f2913432b`，三页 18 行合并登记清单 blob `b4b699c4071ae22a0a55d84f7ebd90fdd4c7b22a`（按 CLI、菜单栏、Widget 页序连接原始 PNG 表格行，保留换行）。
- 证据命令与退出码：`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。五份未跟踪草稿另经 `git diff --no-index --check /dev/null <文档>` 检查，每份退出 1（存在文件差异），均无空白错误输出。 `node --test prototype/src/opencodeUsage.test.js` 退出 0（5/5）。用现存 `prototype/preview.html`（blob `f76972e63fa2d67ac3461a852d0bb2cd4bc02562`）执行 `node prototype/tools/opencode-specimens.mjs --check`，退出 0（20/20，写入 0 张图）。已用 `git hash-object` 对齐 18 张登记 PNG，逐张打开核对。
- 两张图与 `docs/topics/opencode-support/ux/cli.md:64–121` 一致。对照 `cmd/agentdeck/usage_stats_layout.go:21–73,83–153` 和 `docs/specs/cli-design.md:4548–4563`。原型用例核对夏时与冬时的文本和 UTC 时刻。
- 未覆盖范围：未运行 Go、XCTest 或原生 App/Widget 验收，未打开真实 OpenCode 库、真实 AgentDeck 状态或 App Group。 浏览器检查使用工作区已有的预览文件，未重新构建或写入标本。

#### 上轮发现处置

- `OCS-R2-F3` CLOSED。`docs/topics/opencode-support/architecture.md:194–220` 区分目录/API 等价显示成本与实付证据，`docs/topics/opencode-support/ux/cli.md:20–26,73–80` 和 `docs/topics/opencode-support/ux/menubar.md:20–23` 保留有价部分。样本核对 OpenCode ≈$0.23、All ≈$0.83，实付已知小计仍为 $0.60，匹配 `cmd/agentdeck/usage_stats_layout.go:94–105` 和 `apps/macos/AgentDeckShared/WidgetClientComparison.swift:54–61`。
- `OCS-R2-F4` CLOSED。`docs/topics/opencode-support/architecture.md:163–178` 和 `docs/topics/opencode-support/tasks.md:139–153,158–175` 明确调用对象、目录求值的早退和缺价、分区折叠、结构化映射与共用文本二次联结均携带 Provider；两侧不同缺价原因的测试能查到错配。对照 `internal/usage/request_pricing.go:161–180`、`internal/usage/catalog_pricing.go:403–410`、`cmd/agentdeck/pricing_text.go:242–288`。
- `OCS-R2-F5` CLOSED。`docs/topics/opencode-support/ux/cli.md:64–85,87–121` 恢复现行统计标题和 KPI，清楚标示节选。洛杉矶夏、冬时间分别为 07:01:00、06:00:00，JSON 保留对应 UTC，符合 `docs/specs/cli-design.md:4548–4563`，任务见 `docs/topics/opencode-support/tasks.md:175–176`。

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

本文档的改动：历史与当前分开呈现；最近核对时间与实际定稿时间分开显示；旧定稿数值只出现在 `last_snapshot`；项目里有会话待处理时显示可比较会话的小计与不可比较数；整会话删除后的留存定义与架构一致。

- **评审者与方法** 末轮评审者为 T3 Code 中的 Claude Opus 5.6（high）冷会话，与执笔的 Codex gpt-6.2-sol 分属不同 harness，只读。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `66e5294c680e0ad37beab2cc68db603e9bcb1e17` 上的未提交文档修订。六份文档的 Git blob：`requirements.md` `b2074c6c8602f4e9ff45d87f020739e5e09a1475`、`architecture.md` `29c98a2606090664bbb53f503646f7f9ae418205`、`ux/cli.md` `2a0bcad5903f24e74879db292edbd59d448b9612`、`ux/menubar.md` `4a0785435594af5c299892060569972895b7cf59`、`ux/widget.md` `366ad541de8f0151d11465648f66793049489ba9`、`tasks.md` `faac8c71860baac7e81a411bf0337062c3236e30`。六份合并的补丁指纹（`git diff HEAD -- docs/topics/opencode-support` 的 `git hash-object`）为 `a8db42652d368514c9846c9c7f72fb8052e12016`。
- **未覆盖范围** 没有运行产品测试，没有渲染界面，没有打开真实的 OpenCode 数据库。
