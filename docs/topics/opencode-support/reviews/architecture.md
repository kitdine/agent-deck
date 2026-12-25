---
status: active
topic: opencode-support
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**OCS-R1-F1 · P1 · architecture.md 第 186–189 行，ux/cli.md 第 16–24 行，tasks.md 第 112–131 行**

- 风险：综合统计能读取 OpenCode 后，普通 `usage stats --client opencode` 仍有两处拒绝：参数校验和后续的工作信号查询。交互模式提前返回，会出现交互通过而普通文本与 JSON 失败。
- 依据：`cmd/agentdeck/main.go` 第 4520–4522、4551–4565 行用 `sessionorigin.KnownClient` 校验并在非交互模式继续调用 `scopedSignals`。`internal/sessionorigin/sessionorigin.go` 第 474 行只登记 codex、claude、antigravity（主控已核对）。`internal/usage/signals_report.go` 第 95–108 行拒绝其他客户端。
- 💡 修复：把综合用量客户端与工作信号客户端的准入规则分开写明。OpenCode 单端返回有效统计和「信号不可用」状态，`usage signals` 边界不变。任务 6 补上所需文件和普通文本、JSON、交互三条路径的定向断言。
- 处置：OPEN，Beads `ad-opencode-support-doc-arch`。

**OCS-R1-F2 · P1 · architecture.md 第 177–189 行，ux/menubar.md 第 11–24 行，ux/widget.md 第 23–30 行，tasks.md 第 133–164 行**

- 风险：菜单栏筛选与 Widget 会话批次共用一份客户端名单。直接追加第五项会把会话摘要批次从 4 个客户端范围乘 3 个期间变成 15 项；Go 仍给 12 项时 Swift 拒绝整批并重试，其他三个客户端的会话摘要会一起失效。
- 依据：`apps/macos/AgentDeckShared/DesktopWire.swift` 第 1424 行的 `clients` 为 all、codex、claude、antigravity（主控已核对）。`apps/macos/AgentDeckApp/MenuBarViewModel.swift` 第 848 行直接遍历该名单。`apps/macos/AgentDeckShared/WidgetSessionScopeBatch.swift` 第 65–76、104–108、155–200 行要求全部组合齐备。`internal/desktop/session_scope.go` 第 44–52、165–170 行限制客户端与批次组合。
- 💡 修复：二选一并写明：用量筛选使用独立名单，或协调扩展 Go 与 Swift 的会话批次及兼容规则。分配相关文件的归属，补上旧 12 项发布、单端不可用、其他客户端继续可读、整批一致的验收。
- 处置：OPEN，Beads `ad-opencode-support-doc-arch`。

**OCS-R1-F3 · P1 · architecture.md 第 113–130、177–182 行，tasks.md 第 112–121 行**

- 风险：架构要求按客户端、Provider、模型分行，但任务 5 的文件范围漏了定价身份折叠与展示映射。两个 Provider 用同名模型且一方缺价时，Token 排行能分开，缺价次数、原因和定价覆盖却会合并或串行。
- 依据：`internal/usage/pricing_report.go` 第 157 行 `reportModelKey` 只有 client 和 model（主控已核对）。`internal/usage/presentation_pricing.go` 第 94–104、159 行用同样的双字段键。
- 💡 修复：写明 OpenCode 原生 Provider 如何贯穿模型维度、缺价折叠、投影和 Swift 身份，同时保留现有客户端的身份。任务 5 纳入这两个文件，加一组同名模型一端可定价、另一端缺价的联合夹具。
- 处置：OPEN，Beads `ad-opencode-support-doc-arch`。

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

未自行指定公共来源身份或迁移编号，T1 → T2 → T3 的装配顺序与契约一致。费用原则与现行契约（`docs/specs/cli-design.md` 第 1976 行）一致，OpenCode 无实付证据时不增加已知实付小计。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，Codex `gpt-6.3-astra` medium，请求 `v0110-t3-design-review-01`，未参与起草。作者为 OpenCode `openai/gpt-6.2-sol`。同一份批量报告覆盖本专题六份文档，各文档结论分别记录，共用发现按编号互相引用。只读对照版本契约 T3 行与 A1、A3、三项用户决定、现行规格与源码。主控抽查 F1、F2、F3、F5 的证据属实后记录结论。UX 按框架草案评审，最终交互与标本尚未评审。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `c2de515ee181f83be6149c678636431e3595ea16`，architecture.md `78df3b18f9011d16bfc29130ea7214b70740eb27`，tasks.md `8bcf23c833409d152686aff75a046322459ed228`，ux/cli.md `95ce9c9bff87e8266e8ecc63bdcc84e35ec578f0`，ux/menubar.md `c4fb1d46373d8570d51877509696656d3a77b7cf`，ux/widget.md `df09a263b4ba13f8a8c929082259e74ada6b5abc`。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未运行 Go 或 XCTest，未构建 App，未读取本机 OpenCode 数据库，未验证新增原型渲染。
- 三项 P1 均在本文档，并牵连 UX 与分解，修复后复评。

#### 下一步指令

修复：opencode-support / reviews/architecture.md / OCS-R1-F1、OCS-R1-F2、OCS-R1-F3

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**OCS-R2-F1 · P1 · 换库证明与数据库逻辑键没有落实到责任方**

- 位置及风险见 `docs/topics/opencode-support/architecture.md:51-59,157-169,182-185`。第 57–59 行交由 T1 区分恢复与替换，第 182 行又要求 T3 提交已证实的身份。只给了命名空间和稳定 ID，没有规定何种证据能复用谱系、如何构造来源和记录键。原库 A 被 B 替换后再恢复 A，若按路径复用可能把 B 的同号行更正到 A，按每次捕获建新谱系又会把 A 重计。仅靠“未知先隔离”也不能识别何时可恢复。
- 依据为 T1 `docs/topics/versioned-client-adapters/architecture.md:267-272,409-418` 和 T2 `docs/topics/incremental-ingest/architecture.md:21-32`。具体谱系证明、定位符、记录键归 T3。T1 还明确仅提供用量的数据库会话在会话域无来源行或检查点。本文第 185 行“各自事务内同时提交事实、游标及 logical 覆盖”未区分共享捕获和逐域实际成员。
- 建议由 T3 写清可取得的可信标识或连续性证据、谱系持久化与无法证明时的保守分支，给出含谱系的会话、消息键和规范投影规则。注明双域同轮核验，OpenCode 只在用量域提交成员。任务 1、3、10 加 A→B→A、未知替换、同源恢复及零会话域占位断言。复用 T1 契约和 T2 事务。
- 处置：OPEN

**OCS-R2-F2 · P1 · 新发布在旧版桌面产生重复行身份**

- 位置为 `docs/topics/opencode-support/architecture.md:119-126,200-224`。v1 直接向 All 写入两条同名 OpenCode 模型和计价行，区别仅在新增字段。旧消费者忽略 `provider_id`。当这两条进入前四，旧 Widget 的两行 ID 相同，旧 App 的计价行也相同，更新时可能串行或丢行。能解码及会话批次合法均不能证明展示安全。
- 依据为 `apps/macos/AgentDeckShared/DesktopWire.swift:819-860`、`apps/macos/AgentDeckWidget/WidgetSnapshot.swift:173-186`、`apps/macos/AgentDeckWidget/WidgetViews.swift:1924-1927`。旧 Widget 以客户端加模型识别行。`apps/macos/AgentDeckApp/MenuBarViewModel.swift:1179-1194,1214-1219` 的计价路径只拼接 client/key，仅回退分支有重复序号。`apps/macos/AgentDeckApp/MenuBarPanelViews.swift:217,298` 直接消费行 ID。`prototype/src/opencodeUsage.js:6-10,19-22,31-36` 的跨 Provider 同名形态已足以构造仅该端有用量的 All 窗口。
- 建议明确旧读者可安全消费的 v1 基础行与新读者专用明细的选择规则，或提供等价兼容编码。保证新旧读者各算一次、旧键唯一且标签可辨，加入冻结旧解码和行 ID 测试，覆盖 All、计价开关及 App Group 冷读。
- 处置：OPEN

**OCS-R2-F3 · P1 · 将无实付证据当作没有可显示的目录估算**

- 位置为 `docs/topics/opencode-support/architecture.md:140-153,200-207`、`docs/topics/opencode-support/ux/cli.md:20-24`、`docs/topics/opencode-support/ux/menubar.md:20-22`。两次有价、一次缺价且无实付证据时，CLI 标本显示 `Cost: —`，菜单栏单端为横线，All 仅含其他三端的 $0.60。对有正额的可计价调用，这会漏掉可计算的显示金额。模型目录覆盖、显示成本与真实支付的证据门槛不同。
- 依据为 `docs/specs/cli-manual.md:602-611`、`cmd/agentdeck/usage_stats_layout.go:94-103`、`cmd/agentdeck/pricing_text.go:366-375`，统计有 pricing 时显示 API 等价小计。`apps/macos/AgentDeckApp/MenuBarViewModel.swift:1016-1026,1180-1185` 同样优先读 apiEquivalent。`prototype/src/opencodeUsage.js:6-10,31-41,109-114` 却把 OpenCode 金额一律设空。XL 对比按 `apps/macos/AgentDeckShared/WidgetClientComparison.swift:54-59` 读 provider 金额，有独立语义。
- 建议按现行字段逐面列出取值。用明确正费率夹具验证显示成本为部分估算、All 含该小计一次、已知实付小计不变，单独保留仅展示实付位置的横线。同步 CLI 和菜单栏标本及任务 5–8 的断言，不增加订阅或支付采集。
- 处置：OPEN

另见 [任务记录](tasks.md) 的 **OCS-R2-F4 · P1**。第 119–126 行承诺的原生 Provider 尚缺完整的调用计价与文本输出接线。处置：OPEN

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

用量准入和 origin 准入分离。第 103–110 行的消息删除、恢复与更正示例数值守恒。第 120–126 行明确保留既有三端模型键，当前快照与留存账本的职责清楚。

#### 📝 总结

评审者为 Codex 同 harness 全新冷会话，GPT-6.3 Astra，high，与修复者 GPT-6.2 Sol 不同模型。采用只读源码对照、上轮发现追踪与定向反例分析。比对版本 T3、A1/A3 及 T1、T2 草案，对删除、换库、跨 Provider 同名、旧消费者和正额部分覆盖逐项构造反例。未打开真实源库、复验外部上游版本，也未在旧二进制上实测。

Reviewed state 为 `t3/opencode-usage-design` 的 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加工作树 `docs/topics/opencode-support/architecture.md`，Git blob `d14ea7edeba466ed24432fed1f18c49ddb326bfc`。原型 12 个文件按 Breakdown、ModelLabel、Popover、Readability、Widgets、i18n、main、OpenCodeSpecimens、opencodeSpecimens、opencodeUsage、opencodeUsage.test、出图工具的顺序，以 `git hash-object` 输出逐行再经 `git hash-object --stdin` 得 `f15a929006e139a3c14a81b3efd8a061478ad632`。标本逐图复核，内容标识见 `docs/topics/opencode-support/ux/cli.md:70-73`、`docs/topics/opencode-support/ux/menubar.md:58-65`、`docs/topics/opencode-support/ux/widget.md:53-60`。

本批 `git hash-object`、`git status --short`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js` 退出码均为 0。六份文档及 14 张 PNG 匹配，原型测试 325/325。diff 检查仅覆盖已跟踪改动，未跟踪文件另行只读核对。未重出标本，未运行 Go、Xcode 或联合验收，未查询完成门禁。

#### 上轮发现处置

- OCS-R1-F1 CLOSED。第 130–138 行把三条统计路径与工作信号拆开。`cmd/agentdeck/main.go:4520-4522,4551-4572` 的两道限制均有处理，`internal/usage/signals_report.go:95-108` 维持原名单。
- OCS-R1-F2 CLOSED。第 211–224 行使用独立用量名单，保留 `internal/desktop/session_scope.go:165-170` 与 `apps/macos/AgentDeckShared/WidgetSessionScopeBatch.swift:74-76,155-190` 的 12 项同代校验。反向行身份兼容另见 OCS-R2-F2。
- OCS-R1-F3 CLOSED。第 113–126 行和 `docs/topics/opencode-support/tasks.md:134-143,186-191` 已覆盖上轮指定的 `internal/usage/pricing_report.go:157-172` 和 `internal/usage/presentation_pricing.go:94-104,156-159` 两处聚合及 Swift 身份、联合夹具。额外发现的调用结构与 CLI 二次联结另见 OCS-R2-F4。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

**OCS-R3-F1 · P1 · 同库并发提交被误作捕获失效**

- 位置：`docs/topics/opencode-support/architecture.md:109–116`。
- 真实触发：AgentDeck 正在捕获含 WAL 的一致视图，OpenCode 在提交前完成另一条消息。两次读快照的内容摘要不同，原捕获视图依然有效。
- 风险：按现稿比较新旧整库摘要和代际会取消有效轮次。持续写入时，已可读的用量和对账可能连续停留在旧发布。
- 依据：T1 `docs/topics/versioned-client-adapters/architecture.md:269,274–275` 明定本轮提交绑定捕获上界，未破坏旧视图的追加或更新留给下轮，无须最新摘要相等。T2 `docs/topics/incremental-ingest/architecture.md:30–32,51` 也将有证明的后续追加留到下轮。T3 同时要求另取最新一致视图复核代际和完整摘要，复证失败取消重捕。
- 建议修复：按定稿的 T1/T2 接口分开核验原捕获令牌、视图有效性和谱系连续性。观察到同源后续提交时，以原上界完成本轮并安排下一轮。定向覆盖提交前同库追加及更新、下轮推进一次、替换或视图失效回滚。
- 处置：OPEN

**OCS-R3-F2 · P1 · 空库登记后跨进程缺少接纳首批用量的判据**

- 位置：`docs/topics/opencode-support/architecture.md:78–99`。
- 真实触发：安装 OpenCode 后，首次执行 AgentDeck CLI 时库已经建表但还没有完成消息；本轮成功登记空库并退出。用户随后完成第一次调用，再执行另一条 AgentDeck CLI 命令，库仍是同一文件对象。
- 风险：登记时无原生锚点和非空摘要。第二次运行无持续连接，且不存在可命中的历史非空摘要。现稿允许先登记，但未给这一常规重启路径可满足的晋升条件，正常首批用量可反复被隔离。
- 依据：第 85–89 行要求跨次打开有独有锚点延续，或命中历史非空投影，同时仅允许持续观察的空库开始记账。第 91–99 行的新谱系条件也要求连续证明或原生库 ID。T1 `docs/topics/versioned-client-adapters/architecture.md:267,274` 要求无法证实的换库保守隔离，故单靠文件属性放行也不符合公共合同。
- 建议修复：明确无既有用量贡献的空库登记和首批执行的状态转换，采用可跨进程复核的证据，或将空库作为未分配用量谱系的观测状态，并在完全没有已记账历史时按首次非空捕获登记。保持有历史时的隔离和排重判据。用两个独立 CLI 进程覆盖空库、首批完成和再次重放，并对照已有历史后的空替换。
- 处置：OPEN

**OCS-R3-F3 · P2 · 未登记 OpenCode 的 v1 发布可能让旧 App 显示全局部分覆盖**

- 位置：`docs/topics/opencode-support/architecture.md:267–274`。
- 真实触发：用户仅使用 Codex 等旧端，升级 helper 后保留旧 App，旧客户端的有效用量全部就绪，OpenCode 从未安装或登记。若按当前的“附加 opencode”写一条各族不可用的 scope，旧 App 也会遍历到它。
- 风险：All 和原客户端仍有用量，但旧 App 把整份正常发布归为部分覆盖。若以可用的空范围回避，又会把从未观测过的 OpenCode 显示为已确认零。
- 依据：`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2577–2595` 枚举所有 scope 的 periods、daily、quality、pricing 和 rhythm，只对各族均不可用的 Antigravity 做例外。新字段无法改变旧读者的这个判断。第 273–274 行要求未安装且从未登记的 OpenCode 不影响旧端，但未落实这类源在 v1 的编码。
- 建议修复：明确该情形的兼容 v1 表示，例如省略 OpenCode scope 与其小计，让新读者仍可将本地筛选项表现为不可用。将未登记缺库、已登记源失败和已确认真空分别纳入冻结旧 App 与新 App 的验证。
- 处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

T3 明确承担库谱系、规范投影和键，T2 持久化证明及原子发布。当前累计、当前明细与永久留存分别定义，删除和恢复不重复计量。显示成本与实付按各界面已有字段供给，同名模型在新旧读者均有独立行身份。

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷上下文独立会话，未参与起草或修复。评审者使用 `gpt-6.2-sol`（`xhigh`），与修复者 `gpt-6.3-astra` 分属不同模型。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob `bf9eb4bbab70769b8b4d698ecdbd020046796e2e3`。
- 证据命令与退出码：`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。五份未跟踪草稿另经 `git diff --no-index --check /dev/null <文档>` 检查，每份退出 1（存在文件差异），均无空白错误输出。
- 对照版本契约 `docs/topics/v0-11-0-contract/tasks.md:33–35,54–56,67–69`，以及 T1 架构草稿 blob `29c1e05fcfed2f1dc8646436865729f131e381c1` 和 T2 架构草稿 blob `e3febb91839eb7a90ef9e022f6337854328f6dfa`。已核对 T3 提供谱系证明、OpenCode 仅提交用量域覆盖两处修订。T1 需定稿逻辑键、令牌、捕获上界与复验。T2 需确认全历史映射和空库状态持久化、原子提交、重启恢复及按域同轮同代发布。上游接口未定稿本身未列为缺陷。
- 冻结语料目录未发现 `opencode.db` 或同名前缀的伴随文件。本轮未复测草案引用的冻结样本计数。
- 未覆盖范围：未运行 Go、XCTest 或原生 App/Widget 验收，未打开真实 OpenCode 库、真实 AgentDeck 状态或 App Group。

#### 上轮发现处置

- `OCS-R2-F1` CLOSED。`docs/topics/opencode-support/architecture.md:53–58,73–116,247–252` 将谱系证明和换库判定交给 T3，给出 A/B/A、未知替换、恢复和键编码，并规定双域同轮同代、只在用量域提交覆盖。T1 `docs/topics/versioned-client-adapters/architecture.md:267–274,411–419` 与 T2 `docs/topics/incremental-ingest/architecture.md:21–32` 的两处原责任冲突已收敛。新判据的并发、空库问题见 `OCS-R3-F1`、`OCS-R3-F2`。
- `OCS-R2-F2` CLOSED。`docs/topics/opencode-support/architecture.md:278–295` 把唯一限定名写入旧 `model` 与计价 `key`，同行可选扩展仅负责新显示，无额外可累加记录。`apps/macos/AgentDeckShared/DesktopWire.swift:632–648,819–838` 和 `apps/macos/AgentDeckApp/MenuBarViewModel.swift:1179–1195` 支持该读法。`docs/topics/opencode-support/tasks.md:188–191,206–207,227–229` 明列旧版、重编码丢扩展和计价开关测试。未登记来源的全局覆盖另见 `OCS-R3-F3`。
- `OCS-R2-F3` CLOSED。`docs/topics/opencode-support/architecture.md:194–220` 区分目录/API 等价显示成本与实付证据，`docs/topics/opencode-support/ux/cli.md:20–26,73–80` 和 `docs/topics/opencode-support/ux/menubar.md:20–23` 保留有价部分。样本核对 OpenCode ≈$0.23、All ≈$0.83，实付已知小计仍为 $0.60，匹配 `cmd/agentdeck/usage_stats_layout.go:94–105` 和 `apps/macos/AgentDeckShared/WidgetClientComparison.swift:54–61`。
- `OCS-R2-F4` CLOSED。`docs/topics/opencode-support/architecture.md:163–178` 和 `docs/topics/opencode-support/tasks.md:139–153,158–175` 明确调用对象、目录求值的早退和缺价、分区折叠、结构化映射与共用文本二次联结均携带 Provider；两侧不同缺价原因的测试能查到错配。对照 `internal/usage/request_pricing.go:161–180`、`internal/usage/catalog_pricing.go:403–410`、`cmd/agentdeck/pricing_text.go:242–288`。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R4-F1 · P2 · 首次真零后源失效缺少旧读者可识别的 v1 表示**

- **位置** `docs/topics/opencode-support/architecture.md:304-311`、`docs/topics/opencode-support/architecture.md:324-333`。
- **真实触发** 用户当天成功扫描已建表的空 OpenCode 库，随后同一天移走该库，Codex 仍有有效用量。发布保留上次 OpenCode 的零小计和期间数据，并在新增来源覆盖字段中标记失败。
- **风险** 旧 App 的「全部」构成仍可把 OpenCode 零小计显示为当前值。旧 Widget 若只收到新增覆盖字段，仍可正常显示「全部」，缺少部分覆盖提示。旧读者因此可能给首次确认空与随后失效同样的解释。
- **依据** `apps/macos/AgentDeckShared/DesktopWire.swift:642-661` 的旧范围解码只读既有字段。`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2577-2595` 从 envelope、既有可用性和小计整体可用性判定部分覆盖。`apps/macos/AgentDeckApp/MenuBarViewModel.swift:1230-1249` 直接呈现对应期间的小计值。`apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift:21-31` 与 `apps/macos/AgentDeckWidget/WidgetDomain.swift:405-414` 表明旧 Widget 的部分覆盖提示依赖 envelope 传入的 partial。Codex 有有效事件时，`internal/desktop/serving_cache.go:143-155` 的整体空值保护会提前返回。现稿给出新覆盖、原观测时间和保留值语义，尚未绑定该分支的旧字段表示。
- **建议修复** 明确已登记源失效时由旧读者可见的 v1 partial 或等效既有字段承载缺口，并规定前次确认零失去当期有效性后如何编码期间和小计。以同日「确认零 → 源失效」、另一端有有效用量的两份公开 v1 fixture 验证旧 App 和旧 Widget 的读取。真零 fixture 仍须供应可读零，健康旧端与有效留存历史照常供应。
- 处置：OPEN

#### 🟢 优点

捕获令牌绑定原读视图。同库后续提交、换库和视图失效各有独立分支。首次空观测独立于来源行，首次谱系分配受无历史基线及提交复核约束。从未登记且无库的桌面输出按登记状态统一省略三个投影入口。

#### 📝 总结

- **评审者与方法** 同一 Codex harness 的全新冷会话。评审使用 `gpt-6.2-sol`（`high`），修复使用 `gpt-6.3-astra`。以 `docs/topics/opencode-support/reviews/architecture.md:130-155` 的第三轮定位和处置条件确定范围，核对本轮的首次观测、捕获上界、桌面 v1 范围准入，以及直接相连的 T1/T2 接口和旧读取路径。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`architecture.md` blob `a0b05e71107df014eeae7dcabc3a74653ce99b4c`。`tasks.md` blob `0e95b5991bc4cceadc648ad887261c614e6a38ab`。Requirements 和三份 UX 的 blob 均与交接值相同。
- **证据命令与退出码** `git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均为 0。两份未跟踪草稿分别运行 `git diff --no-index --check /dev/null <文档>`，各返回 1（存在内容差异），无空白诊断。隔离 Python SQLite 3.54.1 两连接实验退出 0。捕获 `[(1,10)]`，写者一次提交将首行改为 15 并插入 20，原读事务仍返回 `[(1,10)]`，下一捕获返回 `[(1,15),(2,20)]`。
- **上游接缝** T1 `docs/topics/versioned-client-adapters/architecture.md:272-288` 的逐项 `Revalidate` 仍需补零成员时的容器级复验入口。T2 `docs/topics/incremental-ingest/architecture.md:23-40`、`docs/topics/incremental-ingest/architecture.md:52-54` 已覆盖成员独立的空观测、全历史谱系和证明读回、首批事务及重启恢复、后续 WAL 留至下一轮的语义。仍需落实登记版本和轮次的条件更新与冲突结果，以及观察后续 WAL 后跨 CLI 退出的待核保存、续排和消费边界。T3 将接缝标为待确认，见 `docs/topics/opencode-support/architecture.md:144-153`、`docs/topics/opencode-support/architecture.md:282-289`。所核上游架构 blob 分别为 T1 `7c00e22b340ccba54bc3fa023e49dd9a0aa48016`、T2 `176a6fbfeee89fbb895403f9ffd7d303f35c5645`。
- **未覆盖范围** 上轮已通过正文、Go 和 Xcode 套件、原生桌面和整链验证。当前候选为设计文本，新旧 producer 字节等价为结构推导与待实现断言，尚无实际产物比较。旧读者结论限公开 v1 负载及 App Group 的字段语义，T2 私有 serving 迁移仍按其版本门槛执行。真实 OpenCode 数据、AgentDeck 状态和 App Group 未读取。

#### 上轮发现处置

- `OCS-R3-F1` CLOSED。`docs/topics/opencode-support/architecture.md:139-153` 允许有效原捕获按上界完成，后续写入另轮处理，换库或失效时回滚。T1 第 5 条和隔离 WAL 实验支持这一划分。
- `OCS-R3-F2` CLOSED。`docs/topics/opencode-support/architecture.md:78-104` 独立保留可重开的空基线，在无已分配谱系、历史贡献和待恢复映射时允许首个成员确立谱系，已有历史的空替换不重置首入。
- `OCS-R3-F3` CLOSED。`docs/topics/opencode-support/architecture.md:315-333` 对从未登记且无库的发布省略用量、计价和全部期间小计，外层已有字段与 All 保持原值，消除多一条 scope 被旧判定遍历的问题。成功登记之后的旧读者兼容见 `OCS-R4-F1`。

## Round 5 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R5-F1 · P2 · 已知缺库后，旧完整 serving 发布的恢复语义未闭合**

- **位置** `docs/topics/opencode-support/architecture.md:289`、`docs/topics/opencode-support/architecture.md:343`、`docs/topics/opencode-support/tasks.md:197`。
- **真实场景** 当天完整发布已确认 OpenCode 空库，Codex 有用量。用户移走库，扫描已提交覆盖不全，历史事实不变。App 可以在最终完整发布写出之前启动，也可以遇到按第 289 行的「不完整保留旧发布」继续保留该文件。
- **依据** `internal/store/source_coverage.go:279` 会在结束本轮覆盖时推进 serving 修订号，零来源也会推进。修订号变化时，`internal/desktop/serving_cache.go:488` 只将旧文件的 header 标成 stale，保留其中的 v1 partial、告警和小计。该文件仍可能由 `internal/desktop/serving_cache.go:184` 原样返回。已有 `internal/desktop/serving_cache_test.go:121` 固定了窄 Today 发布可成功返回且不替换完整文件的真实路径。App 启动先恢复，再启动完整刷新，见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2916`。
- **风险** 第 343 行约束了新构建的 v1 负载，第 289 行允许继续读旧发布。冷启动可恢复带 OpenCode 零小计、但没有部分覆盖提示的旧负载。宿主如果转码该负载，App Group 同样携带旧 partial 和旧小计。外层 stale 对旧 App 有时效提示，无法表达哪一次确认零已失去依据。
- **建议修复** 明确历史事实代际可以保留，而已提交的来源失效须使冷读中的 v1 partial、告警及受影响零值同步生效。约定覆盖状态提交与完整 serving 落盘之间怎样避免恢复旧零，同时保留健康端、会话数据、有事件依据的留存及其原观测时间。补上从完整真零发布出发、只提交覆盖失效、退出再冷读的定向验收。
- 处置：OPEN

#### 🟢 优点

新构建明确沿用 v1 的部分覆盖表示，且按期间的事件证据处理失效零。健康端和 All 小计仍可读，真实记账事件即使 Token 或金额为零也保留。来源失效只改变覆盖和可用性。完整清单确认删除、同键更正与同一用量来源接管在事实层有各自的规则。参见 `docs/topics/opencode-support/architecture.md:266`、`docs/topics/opencode-support/architecture.md:350`。

#### 📝 总结

- **评审者与方法** 独立冷会话，Codex harness，`gpt-6.2-sol`（`high`）。按第四轮记录核对 v1 差量、主线 Go 生产路径及旧 App、Widget 读者。R4 候选 blob 不在当前 Git 对象库，差量范围依据第四轮记录中的定位与处置条件。
- **Reviewed state** HEAD 及工作树可见的 `origin/main` 均为 `24b081e1ee789595abe661b077a5c3151a28bf27`。本文 blob `0cddb6b187d6cebb55a17785964bffbd547a4b6f`，关联任务 blob `00118876314b8248523fa4f3d4164cb4a18263f4`。需求和三份 UX 的 blob 与其通过记录一致，只作参照。
- **契约对照** 删除与移走保留已记账事实，符合 `docs/topics/opencode-support/requirements.md:30`、版本契约 `docs/topics/v0-11-0-contract/tasks.md:67` 与主线 `docs/specs/cli-design.md:1841`、`docs/specs/cli-design.md:2128`。Codex/Claude 的正常缺席与遍历失败分流，Antigravity 的完整枚举才确认日志消失，支持沿用 v1 失败表示；三端正常移除不必然报 partial。参见 `internal/ingest/ingest.go:314`、`internal/ingest/antigravity.go:1519`。
- **核查结果** `git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。两份未跟踪文档逐份执行 `git diff --no-index --check /dev/null <文档>`，各退出 1（文件有内容），无空白诊断。本轮以源码和现有测试定义确认路径，未运行产品测试、原生界面或真实状态。

#### 上轮发现处置

- `OCS-R4-F1` CLOSED。第 343、350 行补上新发布所需的既有字段和零值省略规则。主线 `Result.warn` 设置 `partial=true`，稳定告警为 `source_coverage_partial`。冻结旧 App 可从 envelope 识别部分覆盖，其 All 构成按已有小计逐行渲染，缺项即无零行。旧宿主把 partial 和用量投影带入 App Group，旧 Widget 在有效 All 上把 partial 转为 “Some data unavailable”。参见 `internal/desktop/desktop.go:472`、`internal/desktop/serving_cache.go:158`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2577`、`apps/macos/AgentDeckApp/MenuBarViewModel.swift:1243`、`apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift:22`、`apps/macos/AgentDeckWidget/WidgetDomain.swift:408`。此前完整文件的恢复由新发现 `OCS-R5-F1` 跟踪。

## Round 6 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R6-F1 · P2 · App 冷启动修正后，Widget 仍可读取旧的完整零值发布**

- **位置** `docs/topics/opencode-support/architecture.md:362`、`:393–406`，关联 `docs/topics/opencode-support/tasks.md:275–277`。
- **真实场景** 同日完整发布已将 OpenCode 的确认零、Codex 用量和会话投影写入 App Group。随后 CLI 探测到库被移走，提交失效并退出。App 冷启动成功安装 helper 修正的 v1，完整刷新尚未结束或遇到读失败，且无有效额度投影变化。此时 Widget 发起一次新读取。
- **依据** 启动恢复直接调用 `installServingPublication`，默认 `releasingHold=false`。该入口更新 `latestSnapshot`，仅释放已成功刷新所持发布，或有额度投影变化时安排 App Group 写入。启动后的成功全刷另走 `publishSuccess`，失败分支不写。Widget 新读取直接打开 App Group 文件并按存储的 `partial` 判定部分覆盖。参见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2920–2938`、`:3061–3080`、`:3329–3359`、`:3565–3576`，以及 `apps/macos/AgentDeckWidget/WidgetSnapshot.swift:245–270`、`WidgetDomain.swift:345–352`、`:408–414`。
- **风险** 同一已提交失效在菜单栏生效时，Widget 仍可从尚未过期的旧 App Group 新生成完整覆盖读数。旧 All 缺少部分提示，新 Widget 可继续显示 OpenCode 期间零。Go 冷读和冻结转码都通过时，实际宿主仍可能漏写。
- **建议修复** 为已安装的 OpenCode 冷读修正增加明确的宿主发布触发，复用 App Group 的有序发布及验证，保留健康用量、原时间和已验证关联的会话摘要。写入不等待完整刷新或额度变化，且旧结果迟到时不能盖过新代。任务 9 增加实际启动协调器的隔离验收，预先写入旧完整 App Group，阻塞或令完整刷新失败且保持额度不变，从同一临时目录回读实际宿主写入。
- 处置：OPEN

#### 🟢 优点

Go 冷读在原有文件和状态校验后复核已提交的客户端、槽位证据，并以身份、epoch 和修订夹住状态读。投影仅处理旧负载自身无事件证据的失效期间，同时保留有实际事件的零量记录、可用留存、健康端与原会话。不从新一轮混入历史事实或挪动观测时间。

#### 📝 总结

- **评审者与方法** 独立只读复评，Codex harness，`gpt-6.2-sol`，`high`。按 Round 5 记录重检原场景、Go 恢复、宿主发布、Widget 文件读者及 T1/T2 契约。R5 两个无提交 blob 在当前对象库不可读，差量依据 Round 5 记录及附件定位。
- **Reviewed state** HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。架构 `7815b52d38d3c57fc714523c3fe41bc6aa94a43e`，任务 `3da87bbb145056bda56523d795699c6a06015efc`。需求及三份 UX 的 blob 与通过记录一致。
- **T1 对齐** 对照 `docs/topics/versioned-client-adapters/architecture.md:271–315`、`:458–472`，blob `fdd2d34ead7b160aa70476b13e54ca37e13b9694`。独立容器证据、三态、空清单摘要、零成员不做成员复验、WAL 后写留给下轮、条件写入和首批后复验收尾均对齐。T3 特有的谱系取证属于 T1 划给 T3 的责任。会话域无 OpenCode 容器覆盖、来源行、游标或检查点。
- **T2 跨专题待办** `docs/topics/incremental-ingest/architecture.md:21–40`、`:50–54`，blob `4b252ef2214624263af9df71bcc5c462d12d8355`，已规定全域覆盖、持久登记和旧发布保留。仍需按状态根、客户端和槽持久化并提供有界只读的登记及最近已提交可用性查询，区分未登记、有效覆盖、登记后缺库或不可读及证据不可确认。失效与覆盖终态和修订在同一事务可见，跨进程可读且不依赖新文件、来源仍在或下一轮完成。只在该来源成功复证后解除失效并推进成功观测；全局修订和其他客户端更新不能替代该证据。另将现稿较早 T1 基线更新至本轮容器复验、空清单和条件收尾的正式接口。T3 将这些能力列为依赖。
- **留存与性能** 删除只改变来源可见性和覆盖，不撤回已记事实。恢复排重与同键充分证据更正符合需求第 3–4 项、版本契约 A1/A3 及 `docs/specs/cli-design.md:2128–2138`。冷读可复用现有只读连接及代际校验，对已登记槽做有界元数据查询和内存过滤，不扫描来源或重算历史，符合异步恢复边界。200 ms 的身份读取预算与 750 ms 的启动回退以实现后的隔离测试验证。参见 `internal/store/serving_generation.go:110–113`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2893`、`docs/specs/cli-design.md:1893–1909`。
- **核查结果** `git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。两份未跟踪候选逐份运行 `git diff --no-index --check /dev/null <文档>`，各退出 1 且无空白诊断。评审以源码和测试定义为证，产品和原生测试未执行。

#### 上轮发现处置

- `OCS-R5-F1` CLOSED。原路径确实可达。覆盖终态在同一事务推进修订，即使零来源，现行读取仍会在同日、身份和 epoch 有效时只置头部 stale 并返回旧嵌套 v1。候选明确在同一只读恢复边界复核 OpenCode 已提交的失效，给实际返回负载合并 partial 和告警，移除失效期间及零小计，保留原始发布。参见 `internal/store/source_coverage.go:279–293`、`internal/desktop/serving_cache.go:184–208`、`:462–508`、`docs/topics/opencode-support/architecture.md:382–406`。本轮 Widget 宿主的写入触发缺口见 `OCS-R6-F1`。

## Round 7 — 2026-12-20

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R7-F1 · P2 · 已提交的来源欠证没有明确进入冷读修正**

- **位置** `docs/topics/opencode-support/architecture.md:343–347`、`:393–407`、`:420–421`，关联任务 7。
- **真实场景** 已登记的库 A 有前几日留存，今天完整覆盖并确认零。用户用可正常打开的 SQLite 备份替换 A，备份的对象与锚点不足以证明同谱系或独立新库。扫描拒绝认领该库并提交该槽欠证，随后在写新完整 serving 文件前结束。新进程能稳定读到欠证终态，核心库读取、身份及前后修订复核都成功。
- **依据** T3 自身规定此类替换需要隔离并报部分不可用。T2 明确把可正常读回的已提交欠证与缺库、不可读分开，同时把读超时或前后代际冲突归入无法确认。T3 冷读的内存修正仅明确处理「已提交缺库或不可读」，回退条件仅明确列出证据读取失败或复核冲突。现行恢复对可读的旧文件在修订变化时仍返回旧嵌套负载。见 T3 架构 `:110–125`，T2 `docs/topics/incremental-ingest/architecture.md:42–51`，以及 `internal/desktop/serving_cache.go:478–508`。
- **风险** 实施若依照冷读的两条具体分支，成功读回的已提交欠证可落入旧负载直返路径。菜单栏与 Widget 继续看到确认零，CLI 则可能已报来源欠证。
- **建议修复** 把带匹配登记和覆盖修订的已提交欠证纳入失效投影，保留原时间和有证事实、去掉失效零，并传播到宿主发布和 CLI。保留证据读取本身失败或代际冲突的保守路径，避免把临时读失败当作已提交状态。用真实提交的欠证和旧文件跑跨进程恢复及宿主回读。
- 处置：OPEN

**OCS-R7-F2 · P2 · 保留有量期间时，独立日趋势仍会画出失效零**

- **位置** `docs/topics/opencode-support/architecture.md:369–375`、`:399–404`、`:423–426`、`:451–454`，关联任务 7、9。
- **真实场景** OpenCode 昨日有已记账用量，今天成功确认零。今天移走库并提交失效。修正后今日期间项和小计应消失，7 日及 30 日合计应保留。此时用户查看 OpenCode 的 7 日 XL 对比趋势或 Rhythm 日历。
- **依据** 现行构建对有历史的范围会生成连续日序列，缺事件的当日也有零桶。XL 在 7 日合计可读时独立消费 `daily`，读取连续七日并把当日零纳入横轴与柱形。Magnitude 和 Rhythm 也独立读取该日序列。本稿明确裁剪期间、计价和小计，仍可原样携带这份日序列。现有验收断言都可在保留零桶时通过。见 `internal/usage/presentation.go:496–537`、`apps/macos/AgentDeckShared/WidgetClientComparison.swift:131–163`、`:194–202`、`apps/macos/AgentDeckWidget/WidgetDomain.swift:540–550`、`WidgetViews.swift:716–725`、`:2208–2229`。
- **风险** 新生成的 Widget 条目虽有部分提示，也保留了正确历史合计，仍把失效当天编码为一个已测为零的日点。这比原有条目的系统迟返多了一条产品数据路径。
- **建议修复** 为 OpenCode 的独立日及小时序列定义同一覆盖规则，区分无证零、真实零及有事实的零。旧格式若不能表达缺口，沿用不可用序列或已有缺序列的回退，保留有证期间合计与原时间。给冷恢复及实际 Widget 回读增加「昨日有量、今日失效」的断言，核对序列和重载变化。
- 处置：OPEN

**OCS-R7-F3 · P2 · 冷读的启动外层门控可在归并前丢弃较新的失效**

- **位置** `docs/topics/opencode-support/architecture.md:422–424`、`:429–437`，关联任务 9 的 `:304–314`、`:322–327`。
- **真实场景** 冷读尚未完成，750 ms 回退启动全刷。全刷先安装同日、同身份的完整零值，之后 CLI 完成来源失效提交，晚到的启动只读结果带较新的失效证据。用户关闭自动更新时，当前轮完成后可没有下一次刷新。
- **依据** `startInitialRefresh` 在调用 `installServingPublication` 前另有门控。已有快照时，它只接受指定条件下由窄到完整的迟到恢复，已安装完整发布会直接返回。现行测试已有可控恢复与超时回退的接缝。架构列出安装内的暂存、日期和窄发布门槛，未指出失效证据先被启动外层过滤。任务夹具先安装修正，再阻塞全刷，另验迟到旧恢复，未覆盖反向顺序。见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2893`、`:2920–2956`，`apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift:435–451`、`:2426–2435`，`docs/specs/cli-design.md:1902–1906`。
- **风险** 即使安装器和发布器都按新规则实现，较新失效也可能从未到达它们，App 与 Widget 均保留旧零。刷新收尾可能先于这次独立回读，无法代替处理该结果。
- **建议修复** 在启动外层门控执行前，对已验证且身份、日期、代际相符的 OpenCode 覆盖证据做归并，保持现有完整性、schema 与旧事实替换门控。增加先接受完整零、后接收较新失效的宿主测试，与迟到旧证据的反向用例配对。
- 处置：OPEN

#### 🟢 优点

冷安装修正后按已验证的 App Group 基线决定额外写入，独立于全刷和额度。待发布状态可由最新包承接，同语义只省略重载。有效会话批复用以原会话代、默认范围和同批时间为证，避免误把 serving 发布号当会话代。

#### 📝 总结

- **评审者与方法** Codex harness 独立只读复评，`gpt-6.2-sol`，`high`。按 Round 6 记录和当前源码复走八环，核查变更面与跨专题接口。Round 6 两份未提交 blob 在对象库不可读，差量按上一轮记录、草稿及本轮候选定位。
- **Reviewed state** HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。架构 `25440bbe4b6f46eff25f4cd85784f7e2180e9336`，任务 `1b2035cdbecf5eb04c5101fe5d3364ab01a7e171`。需求、CLI、菜单栏与 Widget 四份参照的 blob 均与最近 PASS 一致。
- **八环核查** 核心覆盖终态递增修订，投影分区可与覆盖独立复用，派生快照还校验自身 epoch、修订和日窗口。窄 serving 可留下旧文件，冷读可返回原 ID。普通流本地和跨进程按发布 ID 去重，新构建另有 ID，独立冷读不走该去重。菜单栏期间与小计来自接受后的快照，全端节律 ID 缓存不供应单端期间零。宿主与 App Group 之间的内存相等和已验证文件基线是不同判断。发布器序号与重载判定可复用，Widget 重新读文件时无私有旧快照兜底。CLI 从 Core 读取，存储与扫描报表的覆盖来源以及文本、JSON、交互告警入口各自可达。表的主体正确，仍缺启动外层门控、已提交欠证的分支和独立日序列。
- **旧端与 A8** 可只以已登记 OpenCode 槽的有效语义变化触发归并和额外写入，旧端照用原来源判据和历史。保留没有 OpenCode 时的原 v1 字节断言。额度语义比较单列，受支持的额度卡实际使用只读额度窗口的独立脚注，OpenCode 的全局 partial 不会把该脚注变成用量提示。A8 面向额度，约定 App 可控提交与回读、系统已封装结果迟返及重绘延迟另记。任务 9 的宿主提交、Widget 新读与重载请求口径一致。
- **T1、T2 与留存** T1 `fdd2d34ead7b160aa70476b13e54ca37e13b9694` 的键、用量单域、空 manifest、独立容器复验和条件提交与 T3 对齐。T2 `ab51289b07f10db9f1e16a719537195367c635a7` 的四态查询、作用域、同事务可见性和复证规则均被 T3 引用，第四态的消费缺口见 OCS-R7-F1。历史保留、逐事实排重接管和同键更正符合版本 A1/A3 及 `docs/specs/cli-design.md:2128–2138`。
- **核查结果** `git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。两份候选未跟踪，分别用 `git diff --no-index --check /dev/null <候选>` 核查，均退出 1 且无空白诊断。使用源码和既有测试定义核对时序，产品测试与 CEv1 未执行。

#### 上轮发现处置

- `OCS-R6-F1` CLOSED。已安装的冷读修正可独立触发真实宿主写入。任务 9 的主序列经协调器、发布器和原子提交，再由另一目标从同一目录读回。阻塞或失败全刷且额度不变时，仍要求提交、回读与重载请求。其他同类入口见本轮发现。

## Round 8 — 2026-12-20

### 📋 文档评审

📊 综合评分：9/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R8-F1 · P2 · OpenCode 文件变更没有接入桌面自动刷新**

- **位置** `docs/topics/opencode-support/architecture.md:51–58,388–404,411–422`，关联 `docs/topics/opencode-support/tasks.md:253–300`。
- **真实场景** App 已启动且自动更新保持开启。用户当天已发布空库的确认零，随后移走或原子替换标准数据目录中的 `opencode.db`。机器持续唤醒、其他客户端没有文件变更。旧三端能用相应的来源文件事件请求全刷。候选要求的 OpenCode 四态投影要等扫描提交才能生效，但本设计没有让该文件事件请求扫描。
- **依据** `apps/macos/AgentDeckApp/AgentDeckApp.swift:497–509` 把本地来源回调接到 `.sourceChange`。监视器的 `sourceRoots` 只登记旧三端。Codex、Claude 的通用文件分支只接收受支持的 JSONL 扩展名，Antigravity 对本身的数据库及日志另设识别，因此单加目录也不会接收普通 SQLite 文件事件。见 `apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:63–80,142–145,173–197,224–257,316–336`。本地用量自动更新没有周期扫描，额度计时器不会补上该事件。见同文件 `:402–405,470–489` 与 `docs/specs/cli-design.md:3448–3452`。
- **风险** 在设计列出的后续全刷可以修正之前，OpenCode 独有的事件遗漏足以让菜单栏与 App Group 继续使用旧零，即使自动更新已开。唤醒、其他来源变化或手动刷新的情况下仍可进入正常全刷。这个缺口发生在覆盖提交前，与表中提交后可能发生的共用滞后分别成立，不影响已记账事实。
- **建议修复** 在同一张表补来源事件到扫描的入口，按实际读库的有效根登记该端并分类主库、关联边车和目录事件，接入现有来源变更刷新请求，沿用开关、限频及合并。OpenCode 单独的来源事件不走直接额度回调。由 T3 或明确接收此接口的桌面调度所有者纳入任务和对照用例。
- 处置：OPEN

#### 🟢 优点

四态查询与完整 serving 旧文件复用分别落在新投影和恢复两个边界。新投影对已经确认的来源欠证、缺库及不可读采用相同的 v1 部分覆盖形状，按事件证据裁剪零期间、对应计价及小计。健康端、可证实的历史及原成功观测时刻得到保留。Widget 的连续日序列与今日期间项分别说明，前者的补零不被用来证明今日汇总可用。

#### 📝 总结

- **评审者与方法** Codex harness 独立只读复评，`gpt-6.2-sol`，`high`。按主控给定的范围裁定复评。同日确认零后来源失效时，OpenCode 沿用原三端的共用规则，已记账事实继续保留。以候选文档、上轮记录、对应源码及既有测试接缝交叉核查。
- **Reviewed state** HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。架构 blob `81f98f8e24b18cca0e781bf919b9e536716042c3`，任务 blob `2caca7cae4eefed269f35663d6787d446cdaea4c`。需求、CLI、菜单栏、Widget 的 blob 依次为 `c2de515ee181f83be6149c678636431e3595ea16`、`2d7daf7213fc2cb4ff62d4da71594dbb1367af34`、`142b49c46604815dacf49d9798778f0e79cc9998`、`3f4d6ff4befc20961da90d6da53fc4b170da4f1b`，均与对应最近的 PASS 一致。

| 通路表环节 | 核实结果 |
| --- | --- |
| 核心库 → 新投影 | 完成或部分终态推进公共 serving 修订，零来源同样推进。用量分区校验自己的版本和修订，派生快照校验 epoch、修订、窗口等。OpenCode 投影在任务 5、7 扩展用量生成名单并消费 T2 四态，不能从分区复用推断来源可用。见 `internal/store/source_coverage.go:251–293`、`internal/usage/projected_events.go:163–190`、`internal/desktop/derived_cache.go:231–271`。 |
| 新 v1、Today、完整 serving | Today 和完整 serving 依据共用覆盖状态告警。健康端有事件时，全局防假零分支不删除旧三端的零占位小计。原直接 v1 构建没有独立的覆盖处理，本稿明确要求 OpenCode 的新直接 v1 在缓存命中时也消费已提交状态。新端省略失效零，不改旧端原字段。见 `internal/desktop/desktop.go:300–323,472–480`、`internal/desktop/serving_cache.go:125–166,247–268`、`internal/usage/presentation.go:413–426,477–502`。 |
| serving 文件 → helper | 同日窄发布可保留已验证完整文件。修订变化置头部 `stale`，嵌套用量和原发布 ID 可以原样返回。共有限制 1 的场景可达，完整文件替换或窗口校验拒绝后停止复用。见 `internal/desktop/serving_cache.go:184–208,312–337,462–508`。 |
| helper → App | 冷读独立执行 wire v2 命令，本地和跨进程普通流按发布 ID 去重。新构建另取 ID，去重不按客户端分派。见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:864–890`、`internal/scanruntime/serving.go:623–631`、`internal/scanruntime/scanruntime.go:643–655`、`internal/desktop/serving_cache.go:276–306`。 |
| 启动、安装 → 菜单栏 | 启动会先筛迟到恢复，随后安装器才检查暂存、身份、日期、完整性。菜单栏按被接受的范围及期间读值，All 小计按当前快照行读。用量筛选扩展已在架构指定，原会话批次按原枚举。迟到结果的共有限制 2 属实。见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2920–2956,3021–3081`、`apps/macos/AgentDeckApp/MenuBarViewModel.swift:908–927,1243–1249`。 |
| App → App Group | 成功全刷正常写，冷安装本身受暂存释放和有效额度变化的现有门控。全刷失败且额度无变化时可以保留文件。宿主透传 partial 和用量范围，现有告警码白名单仍独立。共有限制 3 属实。见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3074–3081,3330–3359,3565–3576`、`apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift:22–35,369–395,750–762`。 |
| 有序写入 → 重载 | 旧序号丢弃，提交成功后按语义差异请求重载，未知基线请求各 kind。常规用量语义遍历 scope，XL 比较由同一个 `WidgetClientComparison` 生成读者和重载投影，扩其客户端名单覆盖两侧。见 `apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift:60–146`、`apps/macos/AgentDeckShared/WidgetSemanticProjection.swift:43–79,126–166`。 |
| Widget 文件、时间线和图表 | 新条目从现有文件读取一次，既有条目的系统交付另计。单端按范围字符串选取，XL 固定名单已列入扩展。历史有效时按共用规则消费连续日桶，XL 今日缺期间项时不可用。共有限制 3、4 属实，恢复有证数据、证实该日为零或该日滑出窗口可结束相应歧义。见 `apps/macos/AgentDeckWidget/WidgetTimeline.swift:106–142`、`WidgetSnapshot.swift:245–274`、`WidgetDomain.swift:345–352,540–550`、`apps/macos/AgentDeckShared/WidgetClientComparison.swift:131–163,192–202`。 |
| CLI 文本、交互与 JSON | 综合 CLI 直接读 Core。默认扫描结果以扫描错误或来源问题进入 `scan_incomplete`，存储模式另读覆盖。JSON 编码 `partial` 和 `warnings`。`--no-scan` 文本走 stderr，默认扫描后的专门文本提示按现有 stats/signals 命令门槛生效，交互 stats 把告警交给查看器。`usage sessions` 传递已存行及行报告告警。独立对账取 T2 状态、原因和原时间。这条链路不依赖桌面文件。见 `cmd/agentdeck/main.go:1850–1876,4437–4490,4494–4512,4549–4572,4636–4645,5140–5193`。 |

- **接口与合同** T1 `1efa2d1a` 的独立容器复验、空清单、用量单域、条件提交和键一致。T2 `d09ef5b5` 的同一只读视图、四态、覆盖修订和最后成功观测与新构建一致。已提交欠证与读取失败的状态不能混写，旧文件可复用范围由 T3 明定。已通过的需求及 UX 的期间真零、旧值提示、留存与旧格式兼容能与此表示并存。未见引用指向已删除的 OpenCode 专属冷读修正、独立排写、修订归并或专属重载。历史轮记录里的原修复留作历史。
- **版本与现行规格** 版本 `docs/topics/v0-11-0-contract/tasks.md:35,67–74` 的 T3 联合验收 A1/A3 要求迁移、留存、可解释差额、重建收敛和无额度，未要求更强的同日撤零时限。A8 的十分钟条款仅适用于 Claude 与 Antigravity 额度。现行 CLI 规格 `:1841–1846,2128–2138,3186–3206,3562–3584` 的相关覆盖、留存、文件复用与 Widget 序列规则一致。当前规格的 XL 三行名单是本次明确扩展为四行的基线。现行来源变更自动更新契约的 OpenCode 接线缺口见 OCS-R8-F1。
- **核查结果** `git hash-object`、`git diff --check`、`python3 scripts/check-docs.py`、两份依赖设计的 `git show` 均退出 0。候选文件未跟踪，另各用 `git diff --no-index --check /dev/null <候选>`，退出 1 且无空白诊断。源码核实未运行产品测试、原生验收或 CEv1。

#### 上轮发现处置

- `OCS-R7-F1` CLOSED。T2 已提交谱系欠证属第四态。新投影同缺库或不可读降级，读取失败不改登记。有效旧文件在共用恢复路径仍可返回旧负载，架构限制 1 已写明存续及退出条件。
- `OCS-R7-F2` CLOSED。昨日有量时，旧端和 OpenCode 的长周期图表可独立读取补零日桶，属于共有限制 4。OpenCode 新负载仍省略无依据的今日汇总及小计。
- `OCS-R7-F3` CLOSED。先装完整、再收到含较新失效的迟到恢复时，共用启动门控可以丢弃该结果。限制 2、3 说明菜单栏和 Widget 各自等待的后续路径，未恢复专属安装或发布机制。

## Round 9 — 2026-12-20

### 📋 设计文档复评

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R9-F1 · P2 · 实际订阅的父目录被移走时，缺少可靠的恢复入口**

- **位置** `docs/topics/opencode-support/architecture.md:396–407,414–425`，关联 `docs/topics/opencode-support/tasks.md:297–312`。
- **真实场景** App 已监视标准布局的隔离副本，独立绝对 XDG 数据根为 `fixture/data`，HOME 在同级另一棵目录树。首次成功扫描发布确认零。此时实际订阅的是已存在的 `fixture/data`，目标目录为 `fixture/data/opencode`。App 保持唤醒且自动更新开启，用户把整个 `fixture/data` 改名移走，原位置暂时缺失，随后把预先准备好的数据目录移回原路径，再单独写入该库的 WAL。没有旧端文件变更、手工刷新或唤醒来补触发。
- **依据** `apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:108–131` 订阅最近已存在祖先，创建流只启用 `UseCFTypes | FileEvents`。macOS SDK 的 `FSEvents.h` 在 `kFSEventStreamCreateFlagWatchRoot` 和 `kFSEventStreamEventFlagRootChanged` 声明处规定，订阅路径或其祖先被改名、删除的 `RootChanged` 通知须启用 `WatchRoot`。现有分类接收该标记，但创建流未请求它，且 `:316–345` 只分发回调与停止流。候选规定匹配祖先事件，却未指定订阅路径本身消失时如何可靠收到通知，以及如何恢复监视新对象。目标目录及下属 SQLite 事件分类均无法补上这种通知，现有用量调度没有定时全扫。
- **风险** 移走阶段可漏掉失效扫描，后来恢复也缺少继续观察写入的保证。菜单栏与 Widget 可继续显示旧发布。这发生在扫描提交前，与既有客户端的发布后滞后是两个阶段。
- **建议修复** 明确何处持有对易被替换父目录的监视，以及订阅路径变更后如何重新选择并建立祖先监视。可使用能收到该变更的上级订阅，或显式处理 `WatchRoot` 通知后重新绑定。失效、替换和恢复仍走一次合并后的来源刷新，保留纯 OpenCode 事件的额度隔离。验收要单独移走实际订阅的目录，分开观察缺席、恢复及再写入。
- 处置：OPEN。

**OCS-R9-F2 · P2 · 监视根与共享扫描轮次缺少同一份请求身份**

- **位置** `docs/topics/opencode-support/architecture.md:51–58,303–308,396–402`，关联 `docs/topics/opencode-support/tasks.md:90–108,120–141,294–312`。
- **真实场景** 同一账号、HOME 与 AgentDeck 状态根下，App helper 使用默认数据根，终端以有效绝对 `XDG_DATA_HOME` 发起 OpenCode 扫描。两处各有可区分的有效库。终端已启动共享扫描进程，App 的默认根产生一条 WAL 事件，App 发出全刷请求。两个请求可以重叠，也可以先后复用同一已启动进程。
- **依据** `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:1260–1274` 的 App 默认 helper 环境未传 XDG。`internal/scanruntime/scanruntime.go:187–227,272,695–737,759–804` 的客户端、请求报文、收据与轮次选择均没有 OpenCode 根字段；相同 HOME、兼容范围的请求在清单捕获前可以合并，挂起轮次也只区分 HOME。候选在 402 行要求每次请求按自己的有效根发现，但没有定义该输入如何进入正常请求、恢复收据和轮次兼容性判定。T2 的单槽只读可用性查询提供已提交状态，不提供扫描请求的来源根。
- **风险** 若仅在新适配器中读进程环境，长存进程会沿用启动方的根。若只转交根而沿用现有轮次合并，后来的请求仍可加入另一根的轮次。App 能收到正确的文件事件，却拿到另一根的结果，或让错误的库参与登记、覆盖与谱系判断。
- **建议修复** 与共享扫描所有者定稿经请求固定的有效根、进程内和跨进程的传递、轮次合并键与收据重试兼容原则。不同有效根须有明定的分轮或拒绝行为，读库根仍由请求方与监视器共用。用同 HOME、同状态根和两份隔离库分别核对顺序复用、并发合并和重试。
- 处置：OPEN。

#### 🟢 优点

稳定祖先下的常规主库写入、移走和原子替换已设计到正常入口。精确的本端目录和四类 SQLite 文件与现有 Antigravity 定向分类相容。方案保留目录路径，允许在仍被监视的祖先下后建目录。纯 OpenCode 事件只置来源位，批次分开聚合来源与额度，丢事件分支排除了单独的 OpenCode 根。App 继续使用 `.sourceChange`，由现有队列处理 30 秒最小间隔、失败退避、运行中合并、关闭时停止监视及取消待排通知。对应依据为 `DesktopRefreshScheduler.swift:24–45,201–281,316–345,428–467`、`AgentDeckApp.swift:497–524`、`EmbeddedHelperRunner.swift:3200–3255` 和 `docs/specs/cli-design.md:3448–3459`。

#### 📝 总结

- **评审者与方法** T3 Code 的 Codex harness，`gpt-6.2-sol`，`high`。独立只读核对候选、Round 1–8 的处置、现行 Swift/Go 源码、macOS SDK 事件契约、版本合同及已提交的 T1/T2 设计。未执行产品测试、原生验收和 CEv1。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。候选架构 blob `d85959cd0f4e934d0fccea9fa47f568526c6655e`，任务 blob `3b06852a11b63b4a573012a184142d09e32212f9`。需求 `c2de515ee181f83be6149c678636431e3595ea16`、CLI UX `2d7daf7213fc2cb4ff62d4da71594dbb1367af34`、菜单栏 UX `142b49c46604815dacf49d9798778f0e79cc9998`、Widget UX `3f4d6ff4befc20961da90d6da53fc4b170da4f1b`，均与派单及相应 PASS 记录一致。
- **端到端与依赖** T1 `1efa2d1adc1b1f177bfcac63e5516bc877235014` 的来源键、快照上界、独立容器复验和空清单一致。T2 `d09ef5b58cc3f940025fb06011c2578df3937e96` 的同槽四态、覆盖修订与原成功观测供应一致。A1/A3 的已记历史保留、复现基线、累计与明细分离、无日期处理、同名模型三元键和无额度边界仍有对应合同。除两处来源到扫描入口外，未发现新投影、CLI 文本/交互/JSON、菜单栏、App Group 和 Widget 之间的新增合同冲突。
- **既有限制复核** 旧完整 serving 文件继续通过原身份和时间窗口检查，较新的失效可受启动顺序阻挡，冷安装和 Widget 时间线仍有各自的发布条件，连续日桶可按原规则补零。已对照 Round 8 记录与 `internal/desktop/serving_cache.go:184–208,314–337`、`EmbeddedHelperRunner.swift:2920–2956,3074–3081,3565–3576`、`internal/usage/presentation.go:525–538`、`WidgetClientComparison.swift:131–163`。四项清单语义维持，未恢复专属冷读修补、写入或重载。R8 两个未提交 blob 不在本工作树对象库中，本轮以历史记录及现行源码核对，没有逐字比较 R8 候选。
- **核查结果** 六项 `git hash-object` 均符合派单。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出 0，`bash scripts/check-topic-docs.sh opencode-support` 退出 0。结果支持文档结构与集合，原生 FSEvents 行为仍需在后续隔离验收实测。

#### 上轮发现处置

- `OCS-R8-F1` 部分修复，尚未关闭。标准根在稳定祖先下的注册、SQLite 事件分类、队列接线与直接额度隔离均已落实。剩余的订阅祖先替换和共享进程根身份分别由 `OCS-R9-F1`、`OCS-R9-F2` 跟踪。
- `OCS-R1-F1`、`OCS-R1-F2`、`OCS-R1-F3` 保持关闭。三条统计路径独立处理工作信号，12 项会话批与用量名单分离，定价联结保留原生 Provider。
- `OCS-R2-F1`、`OCS-R2-F2`、`OCS-R2-F3`、`OCS-R2-F4` 保持关闭。谱系边界、旧读者限定行键、目录估算与实付分离、调用计价到视图的三元组均保留。
- `OCS-R3-F1`、`OCS-R3-F2`、`OCS-R3-F3` 保持关闭。保留原上界复验、跨进程首次空观测及未登记端不进入新投影。
- `OCS-R4-F1` 保持关闭。新负载按事实证据省略失效零并供应已有部分覆盖位。`OCS-R5-F1`、`OCS-R6-F1` 维持 Round 8 采纳的共用恢复与发布范围，旧文件可按原规则暂时可读。
- `OCS-R7-F1`、`OCS-R7-F2`、`OCS-R7-F3` 保持关闭。已提交欠证进入新投影，长周期桶与今日期间分读，启动与发布采用原有门控。

## Round 10 — 2026-12-20

### 📋 设计文档复评

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R10-F1 · P2 · App 与终端的有效数据根长期不同时，共用登记槽随最后一次扫描来回切换；范围超出与既有三端一致所需**

- **位置** `docs/topics/opencode-support/architecture.md:73–114,445–452`，关联 `docs/topics/opencode-support/tasks.md:121–145`。
- **真实场景** 用户在 shell 配置里设了绝对路径的 `XDG_DATA_HOME`，从终端启动 OpenCode，库位于 `$XDG_DATA_HOME/opencode/opencode.db`，`HOME/.local/share/opencode` 不存在。按候选设计，App helper 的环境不含 XDG（`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:1260–1274`），所以 App 的根固定为 A=`HOME/.local/share/opencode`；终端 CLI 的根为 B=`$XDG_DATA_HOME/opencode`。两者共用同一状态根、同一个客户端与容器槽（架构 95–96 行明确保持 T2 原槽语义）。事件序列如下：
  1. 终端执行 `agentdeck usage summary`，请求根 B，首次准入，登记谱系 L_B，并记入用量。
  2. 用户随后使用 Claude Code，JSONL 写入触发 App 来源变更全刷。请求根 A，A 缺库；槽已登记，于是提交“登记后缺库”。新 v1 带 `partial=true`、`source_coverage_partial`，OpenCode 范围不可用，旧 App 也按全局部分覆盖显示（架构 383–390 行）。
  3. 下次终端扫描读 B，对象三项与锚点延续，解除失效。再下一次 App 全刷又提交缺库。

  菜单栏与 Widget 对这类用户长期在“部分覆盖”和“有效”之间摇摆，结果取决于最后谁扫描。若 A 和 B 都有库（例如 GUI 启动的 OpenCode 写默认根、终端写 XDG 根），先登记的一方生效。另一方的库按“陌生非空替换”隔离（架构 159–168 行），几乎无法满足“从建库空表起连续观察”的独立创建证明，其用量一直不入账，而每次轮到它扫描都会把共用状态标为欠证。
  此外，异根冲突拒绝（架构 97–103 行）只覆盖 `scanruntime` 轮次。`agentdeck watch` 用自己启动时的 HOME 直接发现（`cmd/agentdeck/main.go:3540–3541`），独立重建走 `internal/usage/usage.go:1094–1095`，遥测接收端也自行发起扫描请求（`cmd/agentdeck/telemetry.go:584–590`）。这些都可能以另一个根写同一个槽。冲突拒绝还会把常见情形变成可见降级：App 来源刷新正在运行时，终端请求得到 `scan_incomplete` 和 `partial`（`cmd/agentdeck/main.go:4453–4458,4497–4512`）；终端轮次运行期间到达的 App 请求按失败处理，进入 30 秒起、倍增至 15 分钟的自动更新退避（`docs/specs/cli-design.md:3451–3456`）。现行 Home 冲突几乎不会触发，XDG 用户却会经常遇到。
- **依据** 作者在 75–82 行已核实：旧三端的来源根都只由 HOME 推导，不读 `CODEX_HOME`、`CLAUDE_CONFIG_DIR`。现行使用手册对 Antigravity 进一步明文规定拒绝由 `GEMINI_HOME`、`ANTIGRAVITY_*`、`AGY_*` 改道的根，也不读 `T3CODE_HOME`（`docs/specs/cli-manual.md:529–541`）。需求与版本契约（v0.11.0 契约 tasks 第 35、69 行）都没有要求支持 XDG 改道。按主控裁定，与旧三端同情形一致即可：旧三端的“客户端环境变量改道后数据未被发现”是共有缺口。OpenCode 读 `XDG_DATA_HOME` 正是本轮新增问题的来源，候选为此引入私有协议升版、收据版本化、异根拒绝和 T2 协同，但仍没有定义上述稳态。
- **风险** 对 XDG 用户，桌面主界面长期误报 OpenCode 部分覆盖，第二个根的真实用量不入账。共享扫描协议、收据格式与恢复路径为一个契约外的能力增加了跨专题改动面。
- **建议修复** 推荐方案：与旧三端及手册现行改道政策对齐，OpenCode 只从 HOME 推导 `HOME/.local/share/opencode`，不读 `XDG_DATA_HOME`，在共有限制中按 `CODEX_HOME`、`GEMINI_HOME` 的同类条目登记“改道位置不被发现”，并撤下请求根字段、协议与收据升版、异根拒绝及相关 T2 协同。这样 App、CLI、watch、重建与遥测天然使用同一根，F2 原问题随之消失。若主控或用户决定保留 XDG 支持，必须另行定义同一状态根下有效根长期不同的稳态：例如把根身份纳入登记、按状态根固定唯一有效根并拒绝异根写入，或其他不会让共用槽来回切换的方案。同时覆盖 watch、重建与遥测入口，写明对用户可见的结果，并有对应验收。去掉 XDG 支持属于缩减范围，建议由主控确认后再改。
- 处置：OPEN。

**OCS-R10-F2 · P3 · 对 T2 的新增要求未进入接口表，遗留旧收据的处理与 T2 兼容表字面冲突**

- **位置** `docs/topics/opencode-support/architecture.md:104–114,350–357`；关联 T2 `docs/topics/incremental-ingest/architecture.md:143,165–166`（T2 工作树 HEAD `d09ef5b5`）。
- **真实场景** 实施者按 T3 设计升级 `ProtocolVersion` 与收据日志版本。新 worker 启动时，日志里留有旧版 worker 崩溃前接受、仍未结束的 CLI 轮次收据。T3 设计要求将它“记录明确失败并要求新请求”（112–113 行）。T2 已提交的兼容表对 `receiptJournalVersion` 写的是“先用兼容进程排空或验证迁移，禁止丢掉 CLI 义务”。
- **依据** “与 T1 / T2 的待确认接口”表的 T2 两行没有列出 T3 在 73–114 行提出的协同项：请求根字段进入私有报文与收据、异根冲突拒绝、协议与收据升版、升级排空，以及遗留无根收据的失败语义。`tasks.md:130–131` 只写了“与共享扫描所有者锁定”。T2 兼容表的协议一行“变更准入语义时同步升版，旧新双向拒绝”与 T3 一致，收据一行则与“明确失败”存在字面冲突。触发需要旧 worker 中途崩溃后直接升级，比较罕见，结果是明确失败，不会显示错误数据。但这属于跨专题的接口约定，须由收据生命周期所有者明确接受。
- **建议修复** 若 OCS-R10-F1 采用只由 HOME 推导的方案，本项随之撤销。若保留请求根，在接口表 T2 行登记上述协同项；遗留未完成 CLI 收据，或由 T3 改用不丢义务的处理（例如按收据原 Home 恢复不含 OpenCode 的旧轮），或由 T2 在兼容表中登记这一例外。前者只改 T3 文档，后者需要 T2 所有者修改 incremental-ingest 架构的收据兼容行。
- 处置：OPEN。

#### 🟢 优点

R9-F1 的处理符合现行机制。四端共用的流只启用 `UseCFTypes | FileEvents`（`DesktopRefreshScheduler.swift:129–131`），没有 `WatchRoot`；`receive` 与 `stop`（`:316–345`）不会重新选择订阅路径。仓库内只有分类器和 L2 测试引用 `RootChanged`，见 `:210` 与 `DesktopRefreshSchedulerTests.swift:325`。`start()` 每次重新计算最近已存在祖先（`:108–118`），所以“关闭后重新开启或重启会重新建立监视”属实。架构 453–457 行与共有限制第 5 项不再承诺祖先替换后自动恢复，保留的目标目录内写入、移走、原子替换与仅 WAL 事件都发生在稳定存在的被订阅目录之内，现行 FSEvents 能交付。R9-F2 的请求方固定根在单个请求范围内设计完整：本地与跨进程分流前固定，worker 只取轮次值而不读自身继承的环境（`scanruntime.go:381–385` 的 worker 会继承启动方环境，所以这条约束必要），RequestID 查重、重启恢复与同轮一致性检查都纳入了根。

#### 📝 总结

- **评审者与方法** T3 Code 中的 Claude Code harness，`claude-opus-5-5`，派单未指定档位，按会话默认。冷上下文独立只读复评。核对两份候选、R1–R9 记录、本工作树现行 Swift/Go 源码（`DesktopRefreshScheduler.swift`、`EmbeddedHelperRunner.swift`、`AgentDeckApp.swift`、`internal/scanruntime/{scanruntime,receipts}.go`、`internal/ingest/ingest.go`、`internal/platform/antigravity.go`、`cmd/agentdeck/{main,telemetry}.go`）、现行手册与规格、v0.11.0 契约 T3 与 A1/A3、已提交的 T1/T2 设计。未运行产品测试、原生验收或 CEv1，没有派子代理。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。架构 blob `739d8ec4ef71f298d3fb57d050290052af795368`、任务 blob `75cc155be031eaceb137631d99310871d3050a1a`，与派单一致。需求 `c2de515ee181f83be6149c678636431e3595ea16`、CLI UX `2d7daf7213fc2cb4ff62d4da71594dbb1367af34`、菜单栏 UX `142b49c46604815dacf49d9798778f0e79cc9998`、Widget UX `3f4d6ff4befc20961da90d6da53fc4b170da4f1b`，与派单及相应 PASS 一致，未变。R9 候选 blob 不在对象库中，本轮没有做逐字差异比较。
- **端到端与依赖** 谱系、捕获上界、容器复验、四态查询、新 v1 范围准入、同名模型兼容键、用量名单与 12 项会话批分离，以及 CLI 工作信号分流，都与 T1、T2、三份 UX 和契约一致，未见新冲突。T2 已有协议升版规则，与 T3 的升版方向一致；收据一行见 OCS-R10-F2。
- **核查结果** 六项 `git hash-object` 全部符合。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出 0，`bash scripts/check-topic-docs.sh opencode-support` 退出 0。评审前后工作树状态一致。

#### 上轮发现处置

- `OCS-R9-F1` 关闭。依据见优点一节：共有限制第 5 项属实，四端共用同一个流，均未启用 `WatchRoot`，也都不会自动重绑。超出现行能力的承诺与验收已撤下。
- `OCS-R9-F2` 关闭原问题。单个请求内，监视根、请求、轮次、收据与恢复已绑定同一个根，同一 worker 不会再把另一根的轮次结果交给请求方。有效根长期不同的稳态与范围问题转由 `OCS-R10-F1` 跟踪，T2 接口记录转由 `OCS-R10-F2` 跟踪。
- `OCS-R9-F3` 架构侧已增加权威文档基线（281–284 行），列入范围的同步项不全，见任务记录 `OCS-R10-F3`。
- `OCS-R1-F1` 至 `OCS-R1-F3`、`OCS-R2-F1` 至 `OCS-R2-F4`、`OCS-R3-F1` 至 `OCS-R3-F3`、`OCS-R4-F1` 保持关闭。工作信号分流、名单分离、三元计价键、谱系边界、旧读者限定行键、目录估算与实付分离、原上界复验、跨进程首次空观测、未登记端不进入新投影，以及失效零按事实省略，都保留在现文中。
- `OCS-R5-F1`、`OCS-R6-F1` 维持 Round 8 的共用恢复与发布范围；`OCS-R7-F1`、`OCS-R7-F2`、`OCS-R7-F3` 保持关闭。共有限制 1–4 与前轮核实一致，没有恢复专属冷读修补、写入或重载机制。`OCS-R8-F1` 已在 R9 拆为两项，本轮随其关闭。

## Round 11 — 2026-12-20

### 📋 设计文档复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- **撤除 XDG 改道与跨进程选根干净彻底。** 全文已不再保留 XDG 选根、请求根字段、协议或收据升版、异根拒绝、升级排空、遗留收据处理及对 T2 的额外协同。`docs/topics/opencode-support/architecture.md:47,72-89` 明确 OpenCode 数据根唯一由 HOME 推导（`$HOME/.local/share/opencode/opencode.db`），与既有三端保持一致。
- **六处入口的根推导表述与现行源码一致。** CLI（`cmd/agentdeck/main.go:1829-1838`）、App helper（`cmd/agentdeck/desktop.go:280-287`）、遥测接收端（`cmd/agentdeck/telemetry.go:584-590`）沿用轮次 `Home` 走 `internal/scanruntime/scanruntime.go:1115-1128` 的统一发现，共享进程启动环境不参与选根；用量 watch（`cmd/agentdeck/main.go:3540-3541`）与独立扫描/重建（`internal/usage/usage.go:1093-1099`）使用同一发现入口；桌面监视器（`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:63-80`）以 `sourceHome` 拼接同一相对目录，并与默认 helper（`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:1260-1274`）及隔离环境（`apps/macos/AgentDeckApp/AgentDeckApp.swift:340-364`）共用同一 HOME。
- **T1/T2 依赖边界完全收敛。** `architecture.md:329-354` 所列 T3 对 T1 与 T2 的接口依赖全部落入已提交 T1、T2 架构承诺范围，不再存在未登记或与 T2 兼容表冲突的跨专题要求。
- **共有限制第 6 项事实准确且全文自洽。** `architecture.md:505-511` 对照 `docs/specs/cli-manual.md:529-541`（Antigravity 拒绝 `GEMINI_HOME`/`ANTIGRAVITY_*`/`AGY_*`/`T3CODE_HOME`）与 `internal/ingest/ingest.go:215-221`（Codex/Claude 仅由 HOME 推导），清楚区分从未登记缺库（未发现、不报错、不填真零、不影响其他端）、两处并存（只读标准库）与曾登记标准库移走（按已登记后缺库处理、不撤回历史、不从改道位置补读），与范围准入和 CLI 表现一致。
- **权威文档基线核实到位。** `architecture.md:283-292` 已补充并校准 CLI、桌面发布、菜单栏与自动更新/Widget 的现行规格基线，其中菜单栏客户端筛选经源码核实为共用控件（`apps/macos/AgentDeckApp/MenuBarSurfaceView.swift:541-544,714-725`、`MenuBarViewModel.swift:847-851`），额度面板另取 `quotaClients`，扩展适用面板筛选且不增加额度项。

#### 📝 总结

- **评审者与方法** T3 Code 中的 Antigravity harness，模型 Gemini Neon（High 档位）。冷上下文独立只读复评，未派子代理，未修改工作树。核对两份候选文档、Round 1–10 评审记录、已通过的需求与三份 UX、v0.11.0 版本契约 T3 及 A1/A3、已提交 T1/T2 架构文档，以及本工作树现行 Go/Swift 源码和 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md`。未运行产品测试、原生验收或 CEv1，未访问真实用户状态或真实 OpenCode 数据目录。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。候选架构 blob `5d12d30d2d4a26c16b8b39d762542d1bf80c6eb9`，关联任务 blob `2cc3b79931c00eb4553d4d89beeabdff590d816a`，均与派单一致。参照文档未变且无矛盾：`requirements.md` `c2de515ee181f83be6149c678636431e3595ea16`、`ux/cli.md` `2d7daf7213fc2cb4ff62d4da71594dbb1367af34`、`ux/menubar.md` `142b49c46604815dacf49d9798778f0e79cc9998`、`ux/widget.md` `3f4d6ff4befc20961da90d6da53fc4b170da4f1b`。依赖设计已核对：T1 HEAD `9d76b7129ab0aa77fd9d0ffbcc7f0e24ac8f4539`（`docs/topics/versioned-client-adapters/architecture.md` blob `fdd2d34ead7b160aa70476b13e54ca37e13b9694`），T2 HEAD `d09ef5b58cc3f940025fb06011c2578df3937e96`（`docs/topics/incremental-ingest/architecture.md` blob `ab51289b07f10db9f1e16a719537195367c635a7`）。
- **端到端与依赖核查**
  - 来源与准入、谱系取证、按捕获上界提交、容器级 `RevalidateContainer` 与空清单摘要、仅用量域提交与零会话域占位，与 T1 `fdd2d34e` 和 T2 `ab51289b` 逐项一致。
  - T2 四态查询（未登记、有效覆盖、登记后缺库或不可读、证据不可确认）在新投影与派生缓存命中时的消费规则、同日真零后失效的 v1 partial 与零小计省略规则，以及旧完整 serving 文件和既有启动/发布/日序列限制的分界，均清晰且未恢复已撤下的 OpenCode 专属机制。
  - 记账时间、五列 Token 标准化、三元计价键（`client`/`provider_id`/`model_id`）、目录估算与实付分离、桌面 v1 同名模型兼容编码、用量名单与 12 项会话批次分离、CLI `usage stats` 与 `usage signals` 工作信号分流，均与 `requirements.md`、三份 UX 及版本契约 A1/A3 保持一致。
- **核查结果** 六项 `git hash-object` 全部匹配；`python3 scripts/check-docs.py` 退出 0（仅结构检查，未认证语义或完成门禁）；`bash scripts/check-topic-docs.sh opencode-support` 退出 0；工作树只读无变更。

#### 上轮发现处置

- `OCS-R10-F1` CLOSED。按主控裁定撤除 XDG 选根、请求根字段、协议/收据升版与异根拒绝；`architecture.md:47,72-89` 统一按 HOME 推导 `$HOME/.local/share/opencode/opencode.db`，覆盖 CLI、App helper、遥测接收端、watch、独立重建与桌面监视器六处入口；`architecture.md:505-511` 将改道位置不被发现列为共有限制第 6 项，与现行手册和源码一致且全文自洽。
- `OCS-R10-F2` CLOSED。对 T2 的额外协议/收据协同与遗留收据处理已全部撤除；`architecture.md:329-354` 所列 T2 接口逐项核对均存在于 T2 已提交设计 `ab51289b` 中，无兼容表冲突。
- `OCS-R10-F3` CLOSED（架构侧）。`architecture.md:283-292` 的权威文档基线已补齐 `cli-manual.md` 命令表与读取根、`cli-design.md` 的 FSEvents 来源监视、`WidgetClient` 枚举、菜单栏共用客户端筛选与桌面投影分离边界；任务分解同步清单复核见 `reviews/tasks.md`。
- `OCS-R1-F1` 至 `OCS-R1-F3`、`OCS-R2-F1` 至 `OCS-R2-F4`、`OCS-R3-F1` 至 `OCS-R3-F3`、`OCS-R4-F1`、`OCS-R5-F1`、`OCS-R6-F1`、`OCS-R7-F1` 至 `OCS-R7-F3`、`OCS-R8-F1`、`OCS-R9-F1`、`OCS-R9-F2` 保持关闭，未见回退。共有限制 1–5 均保留并与现行源码一致，四态查询与文件监视接线保留，未恢复已撤下的专属冷读修补、独立排写或重载机制。

## Round 12 — 2026-12-24

### 📋 设计文档复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

本轮记录的是一次设计修订的完整评审周期。Round 11 通过的设计在实现阶段被两项用户决定改动，六份文档一起修订，经八次评审后通过。六份文档共用这一份经过，其余五份记录只写各自的结论并指向这里。

#### 修订起因

`retained-scan-and-replay` 的代码复评查出两项真实缺陷：换库后非空的新库被永久隔离，以及扫描把整库装进内存并带条数上限。用户于 2026-12-23 决定：

- 可读、结构受支持的新库自动计入，同一记录键只计一次。代价是旧备份里的记录被改过号时可能重复计一次，已接受。
- 大库上限在本版修掉：分段读取，不把整库装进内存，去掉条数上限。
- 此前已定的规则不变：用量一经计入不因删除而撤回；两次扫描之间删光已计会话后继续使用，照常计入。

主控另作四项裁定，用户可以推翻：

- A：单个极端大的会话，历史用量照常入账，当前对账长期不可用。这是本版的明确限制，CLI、菜单栏、Widget 都要如实显示，不能显示成缺库或无数据。
- B：同一时间戳下项目不同时，保持已确认的历史归属，当前明细按源库。
- C：对账保持原定义，证明不了当前值就记未知，不拿历史值顶替。
- D：分页写入口是 incremental-ingest 的独立任务，不并入它的 `usage-coverage`。
- 第六轮追加：OpenCode 对账说明只进现有 Health 详情说明区，单独出现时不点亮底栏的提示点。

#### 八次评审的经过

| 次 | 执笔 | 评审 | 结论 | 主要发现 |
| --- | --- | --- | --- | --- |
| 1 | Claude Opus 5.6 | Codex gpt-6.2-sol（high）冷会话 | FAIL 6.0 | 1 项 P1、5 项 P2 |
| 2 | 同上 | 同一评审者 | FAIL 6.5 | 6 项 P2 |
| 3 | 同上 | 同一评审者 | FAIL 6.5 | 5 项 P2：恢复旧备份后当前差额混入历史值；预读期间当前明细变零；缓存装满后未变会话反复重读；同时间戳的项目被改回；已定稿会话暴涨时不让路 |
| 4 | Codex gpt-6.2-sol（high） | Claude Opus 5.6（high）新冷会话 | FAIL 7.0 | 7 项 P2、2 项 P3：缺按会话的变更判据致全库重读；首次导入未完成时与 incremental-ingest 现行查询相反；分页合同缺跨轮收尾规则；留存把仍在源库的消息算成已删除；一次超时永久判为过大；混合超限状态的界面呈现未定义；新任务缺迁移同步清单且偏大 |
| 5 | 同上 | 同一评审者 | FAIL 8.0 | 2 项 P2、4 项 P3：跨扫描代未变会话仍被要求重读正文；整会话删除后留存的定义三处不一致 |
| 6 | 同上 | 同一评审者 | FAIL 9.0 | 2 项 P3：桌面解码在两个任务间重复归属；菜单栏说明的提示点与文案未定 |
| 7 | 同上 | 同一评审者 | FAIL 9.0 | 2 项 P3，都在 `tasks.md`：两个任务的验收互相等待；一条断言引用了不存在的文案 |
| 8 | 同上 | 同一评审者 | PASS 9.5 | 无 |

前三次分数不升：每次作者都关掉报出的问题并换一套机制，评审又找出数量相近的新问题。第三次之后角色互换，由原评审者执笔，再交给另一个 harness 的新冷会话评审；第四次起以“历史用量”和“当前对账”分成两条轴为基础，分数逐次上升。第五次起续用同一评审者，新发现限定在当次改动及其直接影响。

#### 🔴 严重问题

无。八次评审记录的发现全部关闭。

#### 🟡 建议改进

无待修项。扣的 0.5 分对应下面的残余限制 2：大库和大会话的耗时、内存在设计阶段无法证明。

#### 🟢 优点

- **两条轴互不污染。** 历史用量按记录键逐页入账，只增不减；当前的 C、A 与差额只来自同一个 SQLite 定稿视图。恢复旧备份后当前值与源库逐条一致，已确认的历史保留。历史入账不依赖定稿成功。
- **读取代价随变化的会话而不是随全库增长。** 评审用 12 万条的合成库复测：追加 1 条后核对 120,001 条消息头部，正文读取与当前行写入各 51 条，无变化时两项都是 0。核对头部在 12 万条时约 0.8 秒 CPU，50 万条约 3.2 秒，这是 Python 探针的结果。原位恢复旧备份、换库、删会话都能识别，不会把变了的会话当成没变。
- **留存的定义三处一致。** 确认会话缺席时，原子固化此前全部已计历史为本次留存；读取不完整或库不可读不会误判缺席。
- **界面如实呈现。** 单次超时只算待重试；三次独占确认且至少 50 万条才判为超限，之后仍定期复核。混合状态在 CLI、菜单栏、Widget 各有位置、会话计数与中英文文案。
- **任务边界清楚。** 分页写入口拆成 incremental-ingest 的两个 L3 任务 `logical-record-pages` 与 `logical-current-projection`，迁移联动文件与以往三次升版提交对得上；本专题任务 7、8、9 的文件、用例与依赖没有交叉或循环。

#### 残余限制

1. 设计通过不等于实现通过。产品 Go、Swift、迁移和原生联调都没有运行，探针只是合同模型。
2. 单会话 6 万条、均摊 21 万条、2 万个短会话的读取、内存和写入耗时未证明，由 `segmented-capture` 实测。
3. 无法在一次 15 秒读取内定稿的会话，历史照计，当前对账长期不可用，三端如实显示（裁定 A）。
4. 持续追加的大会话，每个历史扫描代都从头核对正文。
5. 改过 ID 的旧备份可能重复计一次；从未观察到就已删除的用量无法补计（用户已接受）。
6. 同一毫秒内等长改写，或改后又精确改回，不保证被发现。
7. 时间相同但项目不同时，历史保留已确认归属，当前按数据库显示，两者可能不同（裁定 B）。
8. versioned-client-adapters 与 incremental-ingest 的合同同步、迁移排号和版本装配由主控安排，评审没有核对是否已执行。
9. 菜单栏和 Widget 的混合态还没有渲染，由 `menubar-usage`、`widget-usage` 验收。
10. 评审没有查看真实数据，不知道超大会话的数量。

#### 📝 总结

- **评审者与方法** 末轮评审者为 T3 Code 中的 Claude Opus 5.6（high），第四次起的冷会话，与执笔的 Codex gpt-6.2-sol 分属不同 harness。只读。末轮在临时拷贝里反向应用当次补丁，得到的文档指纹等于上一轮的 `ca179ba63ecde5b36ee199b44376e211c110cbfb`，确认只改了 `tasks.md` 的两处。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `66e5294c680e0ad37beab2cc68db603e9bcb1e17` 上的未提交文档修订。六份文档的 Git blob：`requirements.md` `b2074c6c8602f4e9ff45d87f020739e5e09a1475`、`architecture.md` `29c98a2606090664bbb53f503646f7f9ae418205`、`ux/cli.md` `2a0bcad5903f24e74879db292edbd59d448b9612`、`ux/menubar.md` `4a0785435594af5c299892060569972895b7cf59`、`ux/widget.md` `366ad541de8f0151d11465648f66793049489ba9`、`tasks.md` `faac8c71860baac7e81a411bf0337062c3236e30`。六份合并的补丁指纹（`git diff HEAD -- docs/topics/opencode-support` 的 `git hash-object`）为 `a8db42652d368514c9846c9c7f72fb8052e12016`。`retained-scan-and-replay` 的未提交代码候选指纹 `14959afb26bd1c0adc5ac3b1ab3c96ad9476d719` 在八次评审期间没有变化，不在本评审范围内。
- **证据命令与退出码** `python3 scripts/check-docs.py`、`scripts/check-topic-docs.sh opencode-support`、`git diff --check` 退出 0。第四至第七次的合同模型探针合计 23 项通过，3 项故障变异被捕获；评审自写的合成库探针 13 项通过。
- **未覆盖范围** 没有运行产品测试，没有渲染界面，没有打开真实的 OpenCode 数据库，没有复审未提交的代码。

## Round 13 — 2026-12-24

### 📋 文档复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

- 第 595 行的「整成员入口」宜写成「整成员写入口」，与任务文档一致；第 530 行仍允许缺席时调用现行 `MarkAbsent`。不影响结论，下次修改本文档时一并收紧。

#### 📝 总结

- Reviewed state：HEAD `1b9d50dbc05912d65e3e617d72475d10bf2fe1d8`，`docs/topics/opencode-support/architecture.md` blob `3ae63eefc483e51fa26966bcbc25af55b7fa3ab8`。
- 起因。任务 3 实现候选的第六轮冷评审报告 OCS-T3-R6-F1：任务节与本文档的接口表要求使用 `incremental-ingest` 任务 6 的整成员写入口，候选的事实账本只有测试替身。该入口在另一分支评审中，尚未并入本分支；任务 3a 之后历史改走 6a 的分页入口，当前改走 6b 的定稿入口。
- 裁定。执笔者选定：任务 3 以事实账本和历史归属替身，加真实登记、库存和覆盖事务验收，不等任务 6 的生产整成员写入口。真实持久记账首次由 3a 经 6a、6b 接入并验收。主控事先的倾向相同。这是任务边界的调整，不是产品决定。
- 评审者与方法。执笔为 Codex `gpt-6.2-sol`，`high`。评审为 Claude `claude-opus-5-6`，`high`，与执笔不同 harness，评过本专题此前的设计修订。只读，未运行产品测试。
- 判断。3a 之后没有 OpenCode 路径再使用整成员写桥；`incremental-ingest` 的任务 8、9 以替身验收，依赖里没有本专题任务 3；原属任务 3 的验收没有在 3 与 3a 之间落空。另一种做法要等另一分支合入，再写一座随后要拆的桥，验证的也不是产品最终使用的写入路径。
- 任务 3 通过的含义。任务 3 的 PASS 不证明真实持久记账。3a 通过前，不得据任务 3 宣称 OpenCode 用量可用或可以发布。
- 一处更正。任务 3「任何路径不出现 `unproven`」改为只禁止谱系未证的隔离终态。首批提交后、覆盖完成前的登记占位本来就存在，这是更正，不是放宽。
- 未受影响。Round 12 的十条残余限制、设计裁定 A 至 D 继续有效。其中第 8 条的合同同步已完成，迁移排号和版本装配仍待主控。
- 新增残余限制。替身与真实写入口的行为差异要到 3a 才能发现，届时可能返工。
- 对其他专题。执笔者提出的两处澄清经评审判断都不必改：`versioned-client-adapters` 那句讲的是读取接口，任务 3 确实在用；`incremental-ingest` 那句的「两项」指 6a、6b，仍然正确。两个专题的已交付文档不重开。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh opencode-support`、`git diff --check` 均退出 0。
- 范围限制。未评审任务 3 的代码候选。6a、6b、3a 尚未实现，3a 门槛的可执行性只按文字和命令选择器判断。

## Round 14 — 2026-12-24

### 📋 文档评审

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 📝 总结

- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `a5ffe535981ecbc1cdea5033da7cbf1a4ace9d68`，`docs/topics/opencode-support/architecture.md` blob `a7d2ca1d7e6e48b7354a1937b549e3b590272869`。
- 起因。让文档与已通过评审的 `usage-coverage` 实现一致：逐笔入口只接受带原生稳定主键的记录，完整键清单必填。
- 评审者与方法。执笔为 Claude `claude-opus-5-6`，`low`，发现后的措辞由主控按评审给出的替换原文改入。评审为 Codex `gpt-6.2-sol`，`low`，独立会话，与执笔不同 harness。只读，对照实现源码核对，未运行产品测试。首次核对未通过，修订后窄复核全部通过。
- 发现及处置。
  - **COV-R1-F4（P2）：CLOSED**。引用了实现里已不存在的 `correct`。改为描述事务行为。
  - **COV-R1-F5（P3）：CLOSED**。把 `LogicalRecord` 的字段描述得过宽。已写明同键更正字段与历史页的专用写入口。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh opencode-support`、`git diff --check` 均退出 0。
- 范围限制。只评审本次改动的语句，此前通过的其余内容未改。
