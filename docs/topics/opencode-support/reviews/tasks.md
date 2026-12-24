---
status: active
topic: opencode-support
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**OCS-R1-F4 · P1 · tasks.md 第 52–64、150、162 行**

- 风险：验证命令用裸 `mktemp -d` 生成 HOME，随机路径不保证有宿主允许的前缀，菜单栏 XCTest 宿主会判为 `unsafeHome`，预期用例不会执行。
- 依据：`apps/macos/AgentDeckApp/AgentDeckApp.swift` 第 47–60、149–153、311–320 行检查路径前缀并拒绝不安全的宿主测试。`scripts/test-macos-app.sh` 第 13–15、81 行是仓库已有的隔离写法。
- 💡 修复：改用 `mktemp -d /private/tmp/agentdeck-macos-xctest.XXXXXX`，保留 `TEST_RUNNER_AGENTDECK_TEST_HOME` 和定向 `-only-testing`，写明临时目录清理和实际执行用例数的检查。
- 处置：OPEN，Beads `ad-opencode-support-doc-tasks`。

以下发现同样约束本文档，完整内容见同批记录：

- **OCS-R1-F1 · P1**：第 112–131 行，任务 6 缺文件与三条路径的断言，见 [架构记录](architecture.md)。
- **OCS-R1-F2 · P1**：第 133–164 行，会话批次的文件归属与验收，见 [架构记录](architecture.md)。
- **OCS-R1-F3 · P1**：第 112–121 行，任务 5 漏两个定价文件与联合夹具，见 [架构记录](architecture.md)。
- **OCS-R1-F6 · P2**：第 66–68 行，标本先于分解批准，见 [菜单栏 UX 记录](ux-menubar.md)。

处置：四项均 OPEN，Beads `ad-opencode-support-doc-tasks`。

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

装配顺序与依赖符合契约，Go 测试经项目包装脚本。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，Codex `gpt-6.3-astra` medium，请求 `v0110-t3-design-review-01`，未参与起草。作者为 OpenCode `openai/gpt-6.2-sol`。同一份批量报告覆盖本专题六份文档，各文档结论分别记录，共用发现按编号互相引用。只读对照版本契约 T3 行与 A1、A3、三项用户决定、现行规格与源码。主控抽查 F1、F2、F3、F5 的证据属实后记录结论。UX 按框架草案评审，最终交互与标本尚未评审。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `c2de515ee181f83be6149c678636431e3595ea16`，architecture.md `78df3b18f9011d16bfc29130ea7214b70740eb27`，tasks.md `8bcf23c833409d152686aff75a046322459ed228`，ux/cli.md `95ce9c9bff87e8266e8ecc63bdcc84e35ec578f0`，ux/menubar.md `c4fb1d46373d8570d51877509696656d3a77b7cf`，ux/widget.md `df09a263b4ba13f8a8c929082259e74ada6b5abc`。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未运行 Go 或 XCTest，未构建 App，未读取本机 OpenCode 数据库，未验证新增原型渲染。

#### 下一步指令

修复：opencode-support / reviews/tasks.md / OCS-R1-F1、OCS-R1-F2、OCS-R1-F3、OCS-R1-F4、OCS-R1-F6

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**OCS-R2-F4 · P1 · 任务 5、6 漏掉调用计价结构和 CLI 二次联结**

- 位置为 `docs/topics/opencode-support/tasks.md:134-159`。分区和聚合键已列入，但原生 Provider 从调用进入折叠、再进入文本的两端没有落到文件范围。同一模型由两个 Provider 调用，甲有价、乙缺价时，摘要只会报裸模型名。若一端映射成功但缺费率，另一端只缺组件，还可能串用原因。
- 依据为 `internal/usage/request_pricing.go:159-180`、`internal/usage/catalog_pricing.go:403-409,456-462` 和 `internal/usage/pricing_report.go:171-172`。当前调用结构无原生 Provider，构造时未携带，折叠只接收调用对象。`cmd/agentdeck/pricing_text.go:242-252,267-288` 以 client/model 两项联结 missingRates，映射和缺价输出均省略原生 Provider。`cmd/agentdeck/usage_family_text.go:115-120` 与 `cmd/agentdeck/usage_stats_layout.go:393-401` 共用它。
- 建议任务 5 纳入调用结构与构造点或明确等价传参路径。任务 6 纳入共用价格文本格式化，按三元键联结和显示 OpenCode。让 summary、stats 的文本和 JSON 同测两端同名、一侧缺价及不同缺价原因，保持旧三端输出。
- 处置：OPEN

以下均须同步到分解，详见对应记录。

- **OCS-R2-F1 · P1**。第 90–120、208–216 行补齐库谱系和仅用量域的接口验证，见 [架构记录](architecture.md)。处置：OPEN
- **OCS-R2-F2 · P1**。第 161–171、184–201 行需反向验证旧 App、旧 Widget 消费新发布，见 [架构记录](architecture.md)。处置：OPEN
- **OCS-R2-F3 · P1**。第 139–143、155–159、168–182 行需验证有价部分的显示小计与实付分离，见 [架构记录](architecture.md)。处置：OPEN
- **OCS-R2-F5 · P2**。第 154–159 行加非 UTC 文本和 JSON 同一时刻的断言，见 [CLI 记录](ux-cli.md)。处置：OPEN
- **OCS-R2-F6 · P2**。第 175–182 行需落实有用量但无 origin 的会话页及其测试边界，见 [菜单栏记录](ux-menubar.md)。处置：OPEN

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

十项依赖可按 1→2→3→4/5→6/7→9→8→10 排列，6 等待 4、5，7 等待 5。共享 Swift 由 9 先交、8 再消费，T5 同窗文件串行。第 50–80 行明确测试名待新增、临时根清理和零执行拒收。Go 均走指定包装器。

#### 📝 总结

评审者为 Codex 同 harness 全新冷会话，GPT-6.3 Astra，high，与修复者 GPT-6.2 Sol 不同模型。采用只读源码对照、上轮发现追踪与定向反例分析。对照 `apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:37-58` 和三个用例类确认目标名。`apps/macos/AgentDeckApp/AgentDeckApp.swift:335-366` 以注入目录隔离 App Group。命令和隔离只作静态审查，未运行未来 Go/XCTest 方法、沙箱脚本、出图或全套回归。架构和最终 UX 仍有发现，分解不能据此批准。

Reviewed state 为 `t3/opencode-usage-design` 的 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加工作树 `docs/topics/opencode-support/tasks.md`，Git blob `034f15f2b7113b66b5e7f70ebc2200d7fc50418e`。原型 12 个文件按 Breakdown、ModelLabel、Popover、Readability、Widgets、i18n、main、OpenCodeSpecimens、opencodeSpecimens、opencodeUsage、opencodeUsage.test、出图工具的顺序，以 `git hash-object` 输出逐行再经 `git hash-object --stdin` 得 `f15a929006e139a3c14a81b3efd8a061478ad632`。标本逐图复核，内容标识见 `docs/topics/opencode-support/ux/cli.md:70-73`、`docs/topics/opencode-support/ux/menubar.md:58-65`、`docs/topics/opencode-support/ux/widget.md:53-60`。

本批 `git hash-object`、`git status --short`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js` 退出码均为 0。六份文档及 14 张 PNG 匹配，原型测试 325/325。diff 检查仅覆盖已跟踪改动，未跟踪文件另行只读核对。未重出标本，未运行 Go、Xcode 或联合验收，未查询完成门禁。

#### 上轮发现处置

- OCS-R1-F1 CLOSED。第 147–159 行明确普通、JSON 与 PTY 路径和原三端回归，见 [架构记录](architecture.md)。
- OCS-R1-F2 CLOSED。第 163–171、178–182、186–201 行明确名单归属和 12 项正反例，见 [架构记录](architecture.md)。
- OCS-R1-F3 CLOSED。第 134–143 行补齐原指定的两个定价文件与联合夹具，见 [架构记录](architecture.md)。新增的跨层遗漏见 OCS-R2-F4。
- OCS-R1-F4 CLOSED。第 59–77 行规定受认可的临时前缀、宿主变量、清理与执行数。与 `apps/macos/AgentDeckApp/AgentDeckApp.swift:27-30,47-61,149-151` 及 `scripts/test-macos-app.sh:13-15` 一致。
- OCS-R1-F6 CLOSED。第 9–12、82–88 行已登记先评最终标本再批分解，见 [菜单栏记录](ux-menubar.md)。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

- **OCS-R3-F1 · P1**。见架构草稿。`docs/topics/opencode-support/tasks.md:95–102,120–127,237–245` 须分别验收同源 WAL 后续提交时当前轮可完成、下一轮可推进，以及替换或旧视图失效时回滚。当前“复验前换库和 WAL 变化”未区分这两种结果。处置：OPEN
- **OCS-R3-F2 · P1**。见架构草稿。`docs/topics/opencode-support/tasks.md:95–102,119–127,237–242` 的首次登记、跨重启换库及同源恢复未覆盖空库登记后进程退出、后续首次用量可见，再重放零净增。按确定的 T1/T2 接口补定向验收。处置：OPEN
- **OCS-R3-F3 · P2**。见架构草稿。`docs/topics/opencode-support/tasks.md:185–191,201–207,220–229` 中已有旧发布缺 OpenCode 和旧读者读含 OpenCode 的新发布。补从未登记 OpenCode 的新发布，冻结旧 App 的全局覆盖判定，并区分登记后缺源及当前真空。处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

分解为适配、持久化、报表、wire 和原生消费者。任务 9 拥有共享 Swift 解码，任务 8 依赖并消费该接缝。调用价格和共用 CLI 联结均已到具体文件。原生选择器要求读取结果包检查实际执行数量。

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷上下文独立会话，未参与起草或修复。评审者使用 `gpt-6.2-sol`（`xhigh`），与修复者 `gpt-6.3-astra` 分属不同模型。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob `19ffb9b322651f5fd55e8fe704958c7901b6e8eb`。
- 证据命令与退出码：`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。五份未跟踪草稿另经 `git diff --no-index --check /dev/null <文档>` 检查，每份退出 1（存在文件差异），均无空白错误输出。
- 静态核对 `scripts/run-go-test.sh:6`、`Makefile:164–165`、`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:34–61` 和三个 XCTest 类。现行工具、scheme、target 与类可定位，新增用例按草案需在实现时建立。定向 selector 尚无新方法可执行。
- 先以 T1/T2 定稿校准包名和接缝，尤其是复验上界、谱系持久化、用量域提交和同代恢复。已逐项对照 A1、A3；三处开放问题需落实到验收。
- 未覆盖范围：未运行 Go、XCTest 或原生 App/Widget 验收，未打开真实 OpenCode 库、真实 AgentDeck 状态或 App Group。

#### 上轮发现处置

- `OCS-R2-F1` CLOSED。`docs/topics/opencode-support/architecture.md:53–58,73–116,247–252` 将谱系证明和换库判定交给 T3，给出 A/B/A、未知替换、恢复和键编码，并规定双域同轮同代、只在用量域提交覆盖。T1 `docs/topics/versioned-client-adapters/architecture.md:267–274,411–419` 与 T2 `docs/topics/incremental-ingest/architecture.md:21–32` 的两处原责任冲突已收敛。新判据的并发、空库问题见 `OCS-R3-F1`、`OCS-R3-F2`。
- `OCS-R2-F2` CLOSED。`docs/topics/opencode-support/architecture.md:278–295` 把唯一限定名写入旧 `model` 与计价 `key`，同行可选扩展仅负责新显示，无额外可累加记录。`apps/macos/AgentDeckShared/DesktopWire.swift:632–648,819–838` 和 `apps/macos/AgentDeckApp/MenuBarViewModel.swift:1179–1195` 支持该读法。`docs/topics/opencode-support/tasks.md:188–191,206–207,227–229` 明列旧版、重编码丢扩展和计价开关测试。未登记来源的全局覆盖另见 `OCS-R3-F3`。
- `OCS-R2-F3` CLOSED。`docs/topics/opencode-support/architecture.md:194–220` 区分目录/API 等价显示成本与实付证据，`docs/topics/opencode-support/ux/cli.md:20–26,73–80` 和 `docs/topics/opencode-support/ux/menubar.md:20–23` 保留有价部分。样本核对 OpenCode ≈$0.23、All ≈$0.83，实付已知小计仍为 $0.60，匹配 `cmd/agentdeck/usage_stats_layout.go:94–105` 和 `apps/macos/AgentDeckShared/WidgetClientComparison.swift:54–61`。
- `OCS-R2-F4` CLOSED。`docs/topics/opencode-support/architecture.md:163–178` 和 `docs/topics/opencode-support/tasks.md:139–153,158–175` 明确调用对象、目录求值的早退和缺价、分区折叠、结构化映射与共用文本二次联结均携带 Provider；两侧不同缺价原因的测试能查到错配。对照 `internal/usage/request_pricing.go:161–180`、`internal/usage/catalog_pricing.go:403–410`、`cmd/agentdeck/pricing_text.go:242–288`。
- `OCS-R2-F5` CLOSED。`docs/topics/opencode-support/ux/cli.md:64–85,87–121` 恢复现行统计标题和 KPI，清楚标示节选。洛杉矶夏、冬时间分别为 07:01:00、06:00:00，JSON 保留对应 UTC，符合 `docs/specs/cli-design.md:4548–4563`，任务见 `docs/topics/opencode-support/tasks.md:175–176`。
- `OCS-R2-F6` CLOSED。`docs/topics/opencode-support/ux/menubar.md:22–45,66–80` 和四张会话标本区分当前有用量与旧发布缺范围。`docs/topics/opencode-support/architecture.md:299–319`、`docs/topics/opencode-support/tasks.md:195–207` 明确同期间计数、项目、无 origin 请求及旧请求晚到的断言。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R4-F1 · P2 · 旧读者定向验收缺少从首次真零到同日源失效的序列**

- **位置** `docs/topics/opencode-support/tasks.md:191-200`、`docs/topics/opencode-support/tasks.md:215-218`、`docs/topics/opencode-support/tasks.md:235-242`。
- **真实触发** OpenCode 已登记空库，随后同日缺库，另一端仍有用量。任务 7 的失败保留值与真零 fixture 可分别通过，旧 App 的 partial 断言只覆盖从未登记和注入全不可用范围，仍可能漏掉缓存零经新覆盖字段标记失败的情况。
- **风险** release 的兼容验收可放行旧 App「全部」构成中的误导零小计，或漏掉旧 Widget 需要的部分覆盖提示。
- **依据** `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2577-2595` 读取旧字段。`apps/macos/AgentDeckApp/MenuBarViewModel.swift:1230-1249` 直接呈现相应期间的客户端小计。`apps/macos/AgentDeckWidget/WidgetDomain.swift:405-414` 用 payload partial 显示提示。任务 8 第 217–218 行把登记后失败和真零的断言交给新 App。任务 9 第 239–240 行没有锁定旧 Widget 在这一转换中的可观察状态。
- **建议修复** 在任务 7 产出同日、旧端仍有数据的成功空与后续失败 fixture，锁定既有 partial、期间和小计的编码。任务 8、9 用冻结旧读者消费两份公开 v1 负载，检查成功空时可读零，随后失败有可见覆盖提示且不会当作当前零，原客户端用量仍可读。
- 处置：OPEN

#### 🟢 优点

任务 1、3、10 分别覆盖读视图、事务和跨进程，能检查追加及更正各自只应用一次。任务 7、8、9 共用新旧投影 fixture，并设有能使旧判定失败的全不可用范围反例。

#### 📝 总结

- **评审者与方法** 同一 Codex harness 的全新冷会话。评审使用 `gpt-6.2-sol`（`high`），修复使用 `gpt-6.3-astra`。按 `docs/topics/opencode-support/reviews/tasks.md:118-120` 的第三轮定位，复核任务 1、3、7–10 的相关验收增量及直接牵连的 T1/T2 接缝。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`tasks.md` blob `0e95b5991bc4cceadc648ad887261c614e6a38ab`，关联 `architecture.md` blob `a0b05e71107df014eeae7dcabc3a74653ce99b4c`。Requirements 和三份 UX 的 blob 均与交接值相同。
- **证据命令与退出码** `git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均为 0。两份未跟踪草稿各经 `git diff --no-index --check /dev/null <文档>`，返回 1（存在内容差异），无空白诊断。隔离 Python SQLite 双连接 WAL 实验退出 0，原事务保持旧值，下一事务读取追加与更新。
- **上游接缝** T1 `docs/topics/versioned-client-adapters/architecture.md:272-288` 需确认零成员的容器复验。T2 `docs/topics/incremental-ingest/architecture.md:23-40`、`docs/topics/incremental-ingest/architecture.md:52-54` 已具备空观测、全历史谱系读回、首次提交原子性、崩溃恢复及后续 WAL 归下一轮的语义。`docs/topics/opencode-support/tasks.md:129-132` 要验证的登记版本并发更新与待核续排仍需和 T2 定稿对齐。
- **未覆盖范围** 上轮已通过正文、Go 和 Xcode 套件、原 App/Widget 实机验收、整链候选证据及真实数据。冻结旧读者和新旧输出字节测试属于待实现验收，旧私有 serving 迁移亦无本轮实测。

#### 上轮发现处置

- `OCS-R3-F1` CLOSED。`docs/topics/opencode-support/tasks.md:97-104`、`docs/topics/opencode-support/tasks.md:129-133`、`docs/topics/opencode-support/tasks.md:257-260` 分别检查原上界、排下一轮及失效回滚。
- `OCS-R3-F2` CLOSED。`docs/topics/opencode-support/tasks.md:103-104`、`docs/topics/opencode-support/tasks.md:131-132`、`docs/topics/opencode-support/tasks.md:257-258` 覆盖跨进程读回空基线、首笔一次、重放净增零、已有历史后换空库及并发恢复。
- `OCS-R3-F3` CLOSED。`docs/topics/opencode-support/tasks.md:194-196`、`docs/topics/opencode-support/tasks.md:215-218`、`docs/topics/opencode-support/tasks.md:235-240` 具备从未登记新发布与旧版输出等价、旧 partial 反例和 App Group 缺行的断言。登记后失效与真零的冻结旧读者断言由 `OCS-R4-F1` 跟踪。

## Round 5 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R5-F1 · P2 · 定向验收缺少旧完整 serving 文件的跨进程恢复断言**

- **位置** `docs/topics/opencode-support/tasks.md:197`、`docs/topics/opencode-support/tasks.md:227`、`docs/topics/opencode-support/tasks.md:253`、`docs/topics/opencode-support/architecture.md:289`。
- **真实场景** 用户同一天先完成空库完整发布、再移走库，Codex 始终有用量。覆盖失效已经提交，历史事实保持前代。此时结束进程并重新启动 App，旧完整 serving 文件还在。主线的启动流程先恢复文件，然后再刷新，见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2916`。
- **依据** 任务 7 检查新构建以及派生缓存命中、Today、完整发布。任务 8、9 消费由这一步生成的公开 JSON。即使两份 JSON 和冻结读者全部通过，`internal/desktop/serving_cache.go:312` 仍允许 Today 成功返回但保留此前的完整文件；`internal/desktop/serving_cache.go:488` 的恢复只把修订不匹配的 header 标为 stale，接着按 `internal/desktop/serving_cache.go:184` 返回原 v1 payload。
- **风险** 即时构建用例通过，实际冷读的 v1 仍可能缺少 partial 和告警，并继续含已失效的 OpenCode 零小计。现有 Widget 冷读验的是已经转码新 fixture 的数据，跨不过这一检测缺口。
- **建议修复** 在任务 7 或 10 增加定向序列。先持久化完整真零文件，再在同日提交缺库状态；在新完整文件写出前按现行 serving 恢复入口跨进程读取，检查实际返回的嵌套 v1。沿任务 8、9 的冻结链路核对旧 App/Widget，要求 partial 和告警到位、失效期间和零小计消失、有依据的历史、健康 Codex 与原会话批保持可读。测试需能在只修改外层 freshness 或只修正即时构建路径时失败。
- 处置：OPEN

#### 🟢 优点

任务 7 固定同日、同状态根的两次真实扫描，逐字节比对公开 v1 fixture。任务 8 冻结旧 App 的解码、partial 判定和 All 构成行，任务 9 冻结旧宿主与 Widget，保留真正的正向零对照。不带 partial、缺告警、保留失效零或丢失健康端数据，会分别触发生产者或读者验收。任务 10 对照相同留存事实基线，并断言源删除不减少已记账历史；同一来源接管仍计一次。

#### 📝 总结

- **评审者与方法** 独立冷会话，Codex harness，`gpt-6.2-sol`（`high`）。复核任务 7–9 的新增断言、主线恢复路径和任务 3、10 的留存边界。R4 候选 blob 不在当前 Git 对象库，差量范围依据第四轮记录中的定位与处置条件。
- **Reviewed state** HEAD 及工作树可见的 `origin/main` 均为 `24b081e1ee789595abe661b077a5c3151a28bf27`。本文 blob `00118876314b8248523fa4f3d4164cb4a18263f4`，关联架构 blob `0cddb6b187d6cebb55a17785964bffbd547a4b6f`。需求和三份 UX 的 blob 与其通过记录一致，只作参照。
- **契约对照** 任务 3 的失败不推进游标、完整清单缺席只改可见性，和任务 10 的四客户端删除留存、恢复排重，与 `docs/topics/opencode-support/requirements.md:55`、版本契约 `docs/topics/v0-11-0-contract/tasks.md:67` 及主线 `docs/specs/cli-design.md:2128` 一致。恢复路径的开放问题见 `OCS-R5-F1`。
- **核查结果** `git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。两份未跟踪文档逐份执行 `git diff --no-index --check /dev/null <文档>`，各退出 1（文件有内容），无空白诊断。Go、XCTest 的新断言与 fixture 均为待实施的验收设计，本轮未运行产品测试或原生验收。

#### 上轮发现处置

- `OCS-R4-F1` CLOSED。任务 7 第 197 行开始的生产者验收比对空库与随后缺库，要求成功空有期间零与零小计，缺库带既有 partial 与告警并省略失效零。任务 8 第 227 行用冻结旧 App 检查提示和构成行，任务 9 第 253 行用旧宿主转码并冷读临时 App Group，检查 partial 及读数。这样只给新增字段、保留错误小计或压掉可读真零均会被既定断言捕获。此前完整文件的恢复由新发现 `OCS-R5-F1` 跟踪。

## Round 6 — 2026-12-19

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R6-F1 · P2 · Widget 夹具绕过实际冷启动的 App Group 写入触发**

- **位置** `docs/topics/opencode-support/tasks.md:250–277`，关联架构 `:393–406`。
- **真实场景** 同日先发布两份存储快照，OpenCode 确认零、Codex 有量。CLI 提交缺库状态后退出。冷启动 App 可读到已修正的用量，但完整刷新延迟或失败、额度投影无变化。Widget 仍会读取此前写入的合法 App Group 文件。
- **依据** 任务 9 从任务 7 的 restored fixture 主动转码并写临时 App Group。实际启动经 `installServingPublication` 只在特定条件下安排写入，完整刷新失败路径也不经 `publishSuccess`。参见 `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2924–2938`、`:3074–3080`、`:3329–3343`、`:3565–3576` 及 `apps/macos/AgentDeckWidget/WidgetSnapshot.swift:245–270`。
- **风险** 只接修正过的 fixture 编解码，便可通过任务 9，遗漏生产宿主从真实恢复结果到发布触发的断点。Widget 此时可用旧文件新生成失效零或没有部分提示的 All。
- **建议修复** 将宿主冷恢复发布接缝、与 T5/T7 的装配边界及定向 XCTest 纳入任务 9。先在临时 App Group 留完整零值文件，通过实际启动协调器接收任务 7 的冷读结果，保持额度投影不变，完整刷新阻塞或失败。要求宿主完成写入并由 Widget 回读，检查部分提示、失效零消失、健康用量和已验证同批会话摘要保留、原数据时间不变。验证迟到的旧结果不能盖掉后续已接受的发布。冻结旧读者和转码验收继续用于 v1 兼容。
- 处置：OPEN

#### 🟢 优点

任务 7 用独立进程、同一状态根、实际旧文件和真实提交的来源失效固定时序。即使只改头部 stale、只修正常构建，或改成用即时构建替代恢复，原发布 ID、文件字节与嵌套 v1 的联合断言也会失败。任务 8、9 已要求使用恢复实际返回的负载做旧读者兼容核对。

#### 📝 总结

- **评审者与方法** 独立只读复评，Codex harness，`gpt-6.2-sol`，`high`。将任务 1、3 的装配断言和任务 7–9 的生产者、宿主、读者路径与 Round 5 记录逐项比对。R5 两个无提交 blob 不可读，差量依据记录及附件定位。
- **Reviewed state** HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。任务 `3da87bbb145056bda56523d795699c6a06015efc`，架构 `7815b52d38d3c57fc714523c3fe41bc6aa94a43e`。需求及三份 UX 的 blob 与通过记录一致。
- **T1 对齐** 任务 1 验证三态、完整零成员摘要及独立容器复验。任务 3 验证条件插入、登记版本与轮次、首批与收尾分离、错误容器证明拒绝以及会话域无该端占位。与 T1 blob `fdd2d34ead7b160aa70476b13e54ca37e13b9694` 的 `docs/topics/versioned-client-adapters/architecture.md:271–315`、`:458–472` 一致。
- **T2 跨专题待办** 在当前 `docs/topics/incremental-ingest/architecture.md:21–40`、`:50–54` 所述持久登记和全域覆盖之外，T2 须交付按客户端和槽的有界只读状态查询。失效与覆盖终态和修订同事务对外可见，不等待新发布，来源复证成功才解除该来源的缺口。任务 7 应把这项接口作为有名装配前置，冷恢复夹具从真实提交和新进程验证；T2 容器复验和空清单提交也需同步本轮 T1 基线。
- **版本契约** 任务 3、10 断言完整清单缺席只改可见性、删除后历史不减、恢复不重复、同键更正替换一个贡献。符合需求第 3–4 项、版本契约 A1/A3 及 `docs/specs/cli-design.md:2128–2138`。
- **核查结果** `git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。两份未跟踪候选逐份运行 `git diff --no-index --check /dev/null <文档>`，各退出 1 且无空白诊断。Go 与原生测试均未执行。

#### 上轮发现处置

- `OCS-R5-F1` CLOSED。任务 7 第 211–220 行要求同日完整真零发布、失效单独提交和真正跨进程冷读，查嵌套 partial、告警及失效零缺席，还覆盖 Today 保留完整文件、留存和健康端不变、其他端修订的真零对照及证据冲突。任务 8 第 246–247 行与任务 9 第 275–277 行消费实际恢复负载。原冷读及编解码的验收缺口已补，实际宿主写入触发由 `OCS-R6-F1` 跟踪。

## Round 7 — 2026-12-20

### 📋 文档评审

📊 综合评分：8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R7-F1 · P2 · 任务 7 未覆盖成功读取的已提交欠证**

- **位置** `docs/topics/opencode-support/tasks.md:214–228`，关联架构 `:393–407`。
- **真实场景与风险** 已登记库曾确认当日零且有历史留存，随后被可读但谱系无法证实的备份替换。T2 提交欠证后，新进程可正常回读该状态。若实现只识别缺库、不可读或查询冲突，旧零仍会出现在冷恢复负载中。
- **依据与建议修复** T2 `docs/topics/incremental-ingest/architecture.md:42–51` 规定这是一项真实可提交的独立状态。现有任务 3 的换库回滚用例和任务 7 的读证据冲突用例无法覆盖成功读取该状态。增加已提交欠证的跨进程恢复用例，验证公开负载标部分、无失效零、保留有证历史。用实际恢复输出经任务 9 的宿主入口复核。
- 处置：OPEN

**OCS-R7-F2 · P2 · 今日失效的夹具未检查长周期趋势和日历**

- **位置** `docs/topics/opencode-support/tasks.md:214–215`、`:311–325`，关联架构 `:369–375`。
- **真实场景与风险** 昨日有 OpenCode 用量，今日确认零后移走库。实现可删除今日期间项与零小计并保留七日总额，同时让独立的日序列继续输出今天的零。Widget 新条目会在保留的七日趋势或日历里继续显示该零点。
- **依据与建议修复** 日序列按缺桶补零，Widget 不依赖今日期间项读取该序列。见 `internal/usage/presentation.go:525–537`、`apps/macos/AgentDeckShared/WidgetClientComparison.swift:151–163`、`apps/macos/AgentDeckWidget/WidgetDomain.swift:540–550`。让任务 7 的混合留存样本进真实宿主写入和 Widget 回读，断言长周期合计与历史保留，失效日和小时不能编码为已测零，并核对相应重载。
- 处置：OPEN

**OCS-R7-F3 · P2 · 启动验收漏掉完整零值先装、较新失效后到**

- **位置** `docs/topics/opencode-support/tasks.md:304–314`、`:322–327`，关联架构 `:422–435`。
- **真实场景与风险** 冷读超过启动回退时间，全刷先装旧完整零值。同日失效随后提交并由冷读返回。现有启动外层门控会因已安装完整发布而丢弃恢复。即使任务主序列通过，正常 App 和 Widget 仍可能挂着旧零。
- **依据与建议修复** `apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:2920–2956` 在安装前执行此判断。现有任务用例先安装修正，且只列迟到旧恢复。用已有的恢复屏障和回退接缝，验证先把完整零装进协调器，再放行同身份同日较新的失效。确保菜单栏、真实宿主文件和 Widget 新读都修正，同时保留原 schema、跨日、跨身份和迟到旧代的拒绝规则。
- 处置：OPEN

#### 🟢 优点

任务 7 输出真实冷读的整份 wire v2。任务 9 主序列只替换 helper stdout 与重载记录器，保留协调器、发布器和文件提交。两次 XCTest 共享临时目录并核对宿主实际文件摘要。任务明确要求旧转码例只验兼容，也规定每个 selector 至少执行相应方法，能拦住零用例通过。

#### 📝 总结

- **评审者与方法** Codex harness 独立只读复评，`gpt-6.2-sol`，`high`。以 Round 6 记录和当前源码检查任务 6–9 的生产者、宿主和真实读者边界，参照上一轮草稿。Round 6 两份未提交 blob 在对象库不可读。
- **Reviewed state** HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。任务 `1b2035cdbecf5eb04c5101fe5d3364ab01a7e171`，架构 `25440bbe4b6f46eff25f4cd85784f7e2180e9336`。需求和三份 UX 与最近 PASS 的 blob 一致。
- **跨专题与留存** T1 `fdd2d34ead7b160aa70476b13e54ca37e13b9694` 的容器和成员复验、空 manifest、首批与收尾、用量单域及键，与本计划一致。T2 `ab51289b07f10db9f1e16a719537195367c635a7` 的四态查询接口已明确为任务 7 前置，已提交欠证的消费断言仍需补齐。任务 3、10 的留存、排重及更正与版本 A1/A3 及 `docs/specs/cli-design.md:2128–2138` 一致。
- **旧端与 A8** 旧三端无 OpenCode 登记的 v1 字节对照、相等额度及原会话批可沿用。任务 9 只要求 App 实际提交、Widget 新读和宿主请求重载，符合 A8 对 App 控制边界及系统重绘延迟的口径。评审中未运行原生测试。
- **核查结果** `git hash-object`、`python3 scripts/check-docs.py`、`git diff --check` 退出 0。两份未跟踪候选的 `git diff --no-index --check /dev/null <候选>` 均退出 1 且无空白诊断。测试计划可实施性依据源码与测试定义，证据门禁未执行。

#### 上轮发现处置

- `OCS-R6-F1` CLOSED。主序列覆盖协调器启动、全刷阻塞与失败、相等额度、实际 App Group 写入、跨目标新时间线及重载请求。删除冷安装写入触发、只更新菜单栏或绕过真实宿主都将破坏主序列规定的断言。

## Round 8 — 2026-12-20

### 📋 文档评审

📊 综合评分：9/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R8-F1 · P2 · 对照从全刷开始，遗漏 OpenCode 的事件触发和验收**

- **位置** `docs/topics/opencode-support/tasks.md:193–224,253–300`，关联架构 `docs/topics/opencode-support/architecture.md:388–422`。
- **真实场景** 自动更新开启，App 已正常显示确认零。当天移走标准路径的 `opencode.db`，期间没有其他变更、唤醒或人工刷新。Claude 对照可用受监视的 JSONL 文件变化触发扫描，例如把原来可读的源改成扫描时不可读，令覆盖提交为部分。两侧均能在被显式启动的全刷中得到正确的新负载，但当前仅旧端文件事件能自动启动这项工作。
- **依据** 当前任务 7 从已经开始扫描或已经提交覆盖起验证，任务 9 的启动屏障、App Group 和后续全刷测试同样绕开事件入口。`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:63–80,142–145,201–257,316–336` 的根和普通文件分类均不会匹配 OpenCode DB。App 在 `apps/macos/AgentDeckApp/AgentDeckApp.swift:497–509` 只对监视器发出的来源事件入队全刷。`DesktopRefreshScheduler.swift:402–405` 明示无周期全扫，因此两个现有任务可通过而这一正常入口仍未接通。
- **风险** 手工回放全部通过仍可交付一个在正常开关状态下漏刷的客户端。用户需要其他事件才会看见新发布，Widget 的新读取也会继续从 App Group 拿到旧用量。
- **建议修复** 在任务中明确该接线的所有者，复用 `DesktopRefreshSchedulerTests` 的事件分类接缝对照 Claude 和 OpenCode，并覆盖标准根的文件、有效目录事件和无关事件。再经 App 自动更新回调验证来源事件排队，后续运行既有全刷新负载和临时 App Group 回读。确认纯 OpenCode 文件事件无直接额度回调，关闭自动更新时按原策略处理。不用改启动外层门控或发布器。
- 处置：OPEN

#### 🟢 优点

任务 7 用同日同根实扫、公开 v1 和固定夹具分开验证真零、已提交缺库、不可读、已提交谱系欠证和查询自身失败。混合历史夹具同时约束期间、省略的零小计及健康端。任务 9 的 XL 日序列、量级/节律和恢复屏障验收可沿真实读者与协调器实现，已有 XCTest 类编入 `AgentDeckSharedTests`，临时 App Group 可由构造参数注入。

#### 📝 总结

- **评审者与方法** Codex harness 独立只读复评，`gpt-6.2-sol`，`high`。按主控给定的裁定比较同日确认零后来源失效的等价路径，接受已有的共用滞后并核对复用是否遗漏客户端。测试计划采用现行代码与现有接缝核查。
- **Reviewed state** HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，任务 blob `2caca7cae4eefed269f35663d6787d446cdaea4c`，架构 blob `81f98f8e24b18cca0e781bf919b9e536716042c3`。需求、CLI、菜单栏和 Widget 均与各自最近的 PASS 内容一致。
- **对照可执行性** 任务 7 用有健康 Codex 的相同窗口对照两端的新发布，另验证旧文件才保留原发布 ID 和嵌套用量。混合历史夹具能使旧端先有可读的今日零和历史，任务 9 可复用该夹具验证长周期序列与今日项分别消费。启动晚到用例可以沿 `apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift:435–451,2426–2435` 的真实安装次序，分别检查新旧客户端是否受到同一门控。已接受的新负载通过 Go/Swift 同组夹具验证，冻结旧 App/Widget 验证兼容。加入 OpenCode 文件事件的实际入队是剩余覆盖缺口。
- **依赖、任务和合同** T1 `1efa2d1a` 的逻辑键、容器复验和空清单，以及 T2 `d09ef5b5` 的四态、同事务覆盖修订与原观测持续可用。任务 3、7、9、10 分别保留事实提交/恢复、生产负载、读者对照和联合验收，未发现依赖已删除专属机制的悬空任务。现行 CLI 规格的覆盖、原有恢复、保留事实和 Widget 序列与计划一致。计划仍需对接现行来源事件自动更新入口。版本 A1/A3 核对留存、重建和对账，A8 十分钟撤回针对额度，没有 OpenCode 本场景的额外时限。
- **核查结果** `git hash-object`、`git diff --check`、`python3 scripts/check-docs.py`、两份依赖设计的 `git show` 均退出 0。两份未跟踪候选的 `git diff --no-index --check /dev/null <候选>` 均退出 1 且无空白诊断。未执行产品测试、原生验收及 CEv1。

#### 上轮发现处置

- `OCS-R7-F1` CLOSED。任务 7 要求下一进程成功读回匹配登记、覆盖修订的欠证终态，新构建与缺库/不可读同类。旧文件仍可沿用原发布，用对照检查 ID、`stale` 和嵌套字段。
- `OCS-R7-F2` CLOSED。任务 9 将昨日有量、今日失效送入两端的七日合计、连续日序列、XL 和量级/节律验收。今日项与日桶分开，另有真零及有事实的零，历史必须保留。
- `OCS-R7-F3` CLOSED。任务 9 对照先安装完整再放行迟到恢复、先恢复再阻塞或令全刷失败的两个顺序，复用协调器门控并核对临时 App Group 和随后成功全刷。

## Round 9 — 2026-12-20

### 📋 任务文档复评

📊 综合评分：7.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R9-F1 · P2 · 真实 FSEvents 验收未移走流实际订阅的祖先**

- **位置** `docs/topics/opencode-support/tasks.md:297–312`，关联 [架构记录](architecture.md) 的同编号发现。
- **真实场景** 启动监视时，隔离 XDG 数据根 `fixture/data` 已存在，OpenCode 目录在它下面，隔离 HOME 则不覆盖这棵树。发布真零后改名移走 `fixture/data`，待缺库状态可观察后在原位重建，最后单独写入恢复后库的 WAL。
- **依据** 现有 L2 用例可把祖先恢复标记直接交给分类器。L3 的“整个目录移走和重建”可以只改动 `fixture/data/opencode`，而流实际监视的 `fixture/data` 始终存在。现行 `DesktopRefreshScheduler.swift:108–131,316–345` 没有为订阅路径自身的变更启用 `WatchRoot` 或重新绑定流程。已有真实例程 `DesktopRefreshSchedulerTests.swift:550–569` 只观测文件写入和停止，不覆盖这一情形。
- **风险** 所有现列用例可通过，同时保留“监视的父目录被移走时漏刷新”的缺口。
- **建议修复** 任务 9 增加使用 HOME 树外 XDG 目录的真实 FSEvents 选择器或子例，明确先改名流实际订阅的目录，再分步重建和单独写 WAL。观察真实轮次、失效后发布、恢复后继续收到事件与直接额度回调为零。排除其他监视根覆盖该目录的夹具配置。
- 处置：OPEN。

**OCS-R9-F2 · P2 · 按请求固定读库根的共享改动没有明确所有者或对照验收**

- **位置** `docs/topics/opencode-support/tasks.md:90–108,120–141,256–272,294–312`，关联 [架构记录](architecture.md) 的同编号发现。
- **真实场景** 同一 HOME 和状态根下，终端携带有效绝对 XDG 根发起扫描。App 同时因默认根的 SQLite 事件发起全刷。两份隔离库各有不同记录，两个请求先后复用一个 worker，或在首次清单捕获前相遇。
- **依据** 任务 1 检查独立根解析，任务 3 提到复用进程，却把生产范围限于 `opencode_scan.go`、T2 写入口及注册。任务 9 拥有 Swift 监视根与回调。`internal/scanruntime/scanruntime.go:187–227,272,695–737,759–804` 的共享客户端报文、收据和合并键没有该根，任务表未指定负责扩展这些接缝的任务。现列 L3 可以在一个根和一个请求方下全部完成。
- **风险** 监视侧和解析侧各自通过定向测试后，实际复用的轮次仍可能扫描另一处库，导致两个发起方对同一次请求的覆盖范围理解不同。
- **建议修复** 明确任务 3 和 T2 或共享调度所有者的交付边界，列出请求入口、报文、收据重试、同轮合并和旧请求兼容。用两个真实请求方和受控捕获屏障核对同根可合并、异根按定稿分轮或拒绝，及旧 worker 不得把错误根报告为正确覆盖。顺序复用和并发用例均断言独立输入与结果。
- 处置：OPEN。

**OCS-R9-F3 · P3 · 实施分解遗漏现行产品规格和使用手册的同步项**

- **位置** `docs/topics/opencode-support/tasks.md:170–193,256–312,331–353`。
- **真实场景** 任务 6 完成 `usage reconcile` 与 OpenCode 统计，任务 9 完成 XL 比较第四行，任务 10 通过联合验收。用户按项目正式手册查找统计参数或比较卡的客户端名单。
- **依据** `docs/specs/cli-manual.md:522–529` 的命令表没有 `usage reconcile`，仍将 stats/signals 的客户端准入写成同一个三端名单，Provider 仅解释为运行时名称。`docs/specs/cli-design.md:3562–3566,3586–3592` 将用量比较明确规定为三行。三项任务均未分配这些现行文档的更新。`.agent-instructions/project-rules.md:350–357` 要求批准的行为变化同步到最接近的现行权威文档。
- **风险** 交付后正式手册仍否定正常可用的参数和原生 Provider 筛选，产品规格仍与已经验收的第四行不符。主题归档后无法靠任务草案弥补。
- **建议修复** 分别给 CLI 与 Widget 实施任务登记受影响的现行条款和检查点，覆盖命令、统计与信号的准入差异、Provider 筛选、第四个用量行及同代发布。额度卡片和会话批名单沿既有范围。
- 处置：OPEN。

#### 🟢 优点

任务 9 已把真实文件事件放在扫描之前，涵盖 Claude 对照、主库写入/移走/原子替换、仅 WAL、目标目录后建、自动更新关闭、直接额度隔离与 App Group 回读。L2 分类负例与 L3 生产接线分层合理。失败退避采用现有协调器路径，现行 `DesktopRefreshCoordinatorTests.swift:1095,1168–1257` 已有待排及间隔/退避对照，任务 9 在新入口核对实际入队、限频及合并。任务 7 对新负载同日真零转失效的验证，和任务 8、9 的旧读者复核继续采用同组夹具。

#### 📝 总结

- **评审者与方法** T3 Code 的 Codex harness，`gpt-6.2-sol`，`high`。独立只读核对依赖、文件归属、验收可执行性和保护范围。检查现有 Swift 目标与注入接缝、原生验收隔离命令及 Go 测试包装器。未执行产品测试、原生验收或 CEv1。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。任务 blob `3b06852a11b63b4a573012a184142d09e32212f9`，架构 blob `d85959cd0f4e934d0fccea9fa47f568526c6655e`。需求 `c2de515ee181f83be6149c678636431e3595ea16`、CLI UX `2d7daf7213fc2cb4ff62d4da71594dbb1367af34`、菜单栏 UX `142b49c46604815dacf49d9798778f0e79cc9998`、Widget UX `3f4d6ff4befc20961da90d6da53fc4b170da4f1b`，均与派单及相应 PASS 记录一致。
- **任务与接口** 任务 1–4 承接 T1 `1efa2d1adc1b1f177bfcac63e5516bc877235014` 的容器复验与源键，和 T2 `d09ef5b58cc3f940025fb06011c2578df3937e96` 的条件收尾与四态持久化。任务 5–9 分工覆盖综合口径、CLI、生产发布、菜单栏与 Widget，任务 8 先消费任务 9 的共用解码，任务 9 无反向依赖。任务 10 以相同留存事实基线验证 A1/A3，分别约束跨客户端身份、重建、累计及明细、差额和无额度。专项任务保留原定 L2/L3 层级和组合候选验收。
- **核查结果** 六项 `git hash-object` 均符合派单。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出 0，`bash scripts/check-topic-docs.sh opencode-support` 退出 0。已按本工作树的历史记录核对既有限制和处置，R8 未提交 blob 不在对象库中，未做逐字差异比较。

#### 上轮发现处置

- `OCS-R8-F1` 部分修复，尚未关闭。任务 7 从扫描提交验证新负载，任务 9 已负责前置文件事件到正常入队和后续发布。实际订阅祖先的断开与恢复，以及跨进程有效根绑定，分别由 `OCS-R9-F1`、`OCS-R9-F2` 跟踪。
- `OCS-R1-F1`、`OCS-R1-F2`、`OCS-R1-F3`、`OCS-R1-F4`、`OCS-R1-F6` 保持关闭。CLI 三路、名单和定价、宿主安全临时根与最终 UX 标本的审批依赖均保留。
- `OCS-R2-F1` 至 `OCS-R2-F6` 保持关闭。保留谱系、旧行身份、金额与实付、二次联结、非 UTC 文本时间及有用量无 origin 的验收。
- `OCS-R3-F1`、`OCS-R3-F2`、`OCS-R3-F3` 保持关闭。原捕获上界、重开后首次准入、旧 App 的未登记反向兼容均有夹具。
- `OCS-R4-F1` 保持关闭。定向矩阵仍有空库后缺库及旧读者的新发布断言。`OCS-R5-F1`、`OCS-R6-F1` 维持 Round 8 的范围处置，以共用冷读和发布门控作对照。
- `OCS-R7-F1`、`OCS-R7-F2`、`OCS-R7-F3` 保持关闭。交付验收继续分开已提交欠证与读失败，检查长周期桶和今日项，以及完整先装、失效迟到时的共同行为。

## Round 10 — 2026-12-20

### 📋 任务文档复评

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无 P0 或 P1。

#### 🟡 建议改进

**OCS-R10-F1 · P2 · 有效根验收只覆盖单个请求的绑定，没有覆盖两个根长期并存的稳态，也没有覆盖 scanruntime 之外的写入口**

- **位置** `docs/topics/opencode-support/tasks.md:90–100,121–145,279–282`，关联架构记录的同编号发现。
- **真实场景** 同一 HOME 与状态根下，App helper 固定读默认根 A，终端带绝对 `XDG_DATA_HOME` 读根 B。只有 B 有库。终端扫描完成首次登记后，App 因 Claude JSONL 变更全刷；之后终端与 App 交替扫描。或者终端运行 `agentdeck watch --domains usage`，同时 App 正常自动刷新。
- **依据** 任务 3 的 `TestOpenCodeScanRequestRoot` 验证每个请求读到指定库，顺序 A/B/A 欠证按谱系隔离，异根并发拒绝（`tasks.md:137–145`）。它没有断言交替扫描下共用槽对菜单栏、App Group 与 CLI 的可观察结果；按现设计，这个结果会在部分覆盖与有效之间来回切换，或者第二个根长期隔离。`agentdeck watch` 的直接发现（`cmd/agentdeck/main.go:3540–3541`）不属于任何任务的文件范围，任务 3 只认领了 `internal/usage/usage.go` 的重建接缝。遥测接收端的扫描请求（`cmd/agentdeck/telemetry.go:584–590`）也没有对照。冲突拒绝让 CLI 返回 `scan_incomplete`、让 App 进入失败退避，这两种降级都没有验收。
- **风险** 所有列出的用例都能通过，而 XDG 用户的桌面主界面长期误报部分覆盖，第二个根的用量不入账。
- **建议修复** 随架构 OCS-R10-F1 的决定调整。若改为只由 HOME 推导，从任务 1、3、9 撤下 XDG 选根、请求根传递、协议与收据升版、异根拒绝及相应用例，在任务 1 加一条“设置 `XDG_DATA_HOME` 时仍只读 `HOME/.local/share/opencode`”的负例，在任务 6 的手册同步中登记改道位置不被发现。若保留 XDG，补长期双根的稳态用例，覆盖交替扫描后的 v1 与 CLI 结果，并把 watch、重建与遥测入口的根来源及其异根处理列入具体任务的文件范围和验收。
- 处置：OPEN。

**OCS-R10-F2 · P3 · 任务 3 依赖的 T2 协同项没有对应的接口记录**

- **位置** `docs/topics/opencode-support/tasks.md:128–131`，关联架构记录的同编号发现。
- **真实场景** 任务 3 实施到收据版本化时，遇到旧版 worker 留下的未完成 CLI 轮次收据，按 T3 文本写“明确失败”。T2 的兼容表要求“禁止丢掉 CLI 义务”。
- **依据** 依赖行写了“与共享扫描所有者锁定私有协议与收据版本、升级排空及未完成旧收据的失败语义”，但架构的 T2 接口表没有这些条目，T2 已提交文档的收据兼容行与之字面冲突。
- **建议修复** 随架构 OCS-R10-F2 处理：只由 HOME 推导则撤销本依赖；否则在任务 3 依赖中引用接口表中的具体条目，并注明由 T3 修改语义还是由 T2 修改兼容表。
- 处置：OPEN。

**OCS-R10-F3 · P3 · 现行规格与手册的同步清单仍漏掉几处会因本专题失效的条款**

- **位置** `docs/topics/opencode-support/tasks.md:193–197,254–260,292–295`，以及架构 `:281–284` 的权威文档基线。
- **真实场景** 任务 6、8、9 按清单完成同步后，用户或后续设计者阅读正式规格和手册，仍会看到这些描述：用量 Widget 客户端枚举只有四值，自动更新监视的来源没有 OpenCode，`usage scan` 只扫三端，来源位置说明里没有 OpenCode 的读取根。
- **依据** 已列入的条款（手册 522–529 行、cli-design 用量契约、Provider 筛选 2293–2311 行、比较卡 3562–3566 行、发布条款 3586–3592 行）都正确，下列仍未列入：`docs/specs/cli-design.md:3496–3498` 规定四种原用量卡共用 `WidgetClient`（`all|codex|claude|antigravity`），任务 9 会扩展该枚举，文档项中“含用量选择”没有锚到这一条；`docs/specs/cli-design.md:3342–3346` 列举 FSEvents 监视的来源，任务 9 新增 OpenCode 目录与 SQLite 边车监视，这一条也没有列入；`docs/specs/cli-manual.md:521` 的 `usage scan` 写“Codex/Claude/Antigravity usage sources”，位于任务 6 锚定的 522–529 行之外；手册 529–541 行逐端说明来源根与改道政策，任务 6 只写了“客户端说明”，没有要求补 OpenCode 的读取根，也没有要求说明是否读取 `XDG_DATA_HOME`。另外，`docs/specs/cli-design.md:3329–3330` 写菜单栏客户端筛选为 All、Codex、Claude、Antigravity。任务 8 增加 OpenCode 筛选，却没有文档同步项；请核对这条属于额度面板专用还是共用筛选，共用则须同步。
- **风险** 主题归档后，规格与已交付的 Widget 配置、自动更新范围及扫描说明不一致，同类问题会重复出现。
- **建议修复** 把上述条款分别加入任务 6、8、9 的“文档”项与检查点，架构 281–284 行的基线同步补全。额度卡片、额度 intents 与 12 项会话批名单继续保持不变。
- 处置：OPEN。

#### 🟢 优点

R9 的两项 P2 在任务层面落实到位，边界清楚。任务 9 的 L3 用例明确保持被订阅路径、其祖先与目标目录稳定存在，只验证现行流能交付的写入、移走、原子替换和仅 WAL 写入，订阅祖先替换按共有限制第 5 项处理，没有再要求自动重绑。L2 也说明分类测试不证明系统会通知祖先替换。任务 3 明确认领 `scanruntime.go`、`serving.go`、`receipts.go` 的请求身份改动，与 T2 的公共调度、收据生命周期和 `internal/store/` 事务边界分开。用例覆盖两个真实请求方、ForceLocal、发现前与清单捕获后屏障、待排阶段、持久重连与重放、跨环境重启恢复、旧协议、无根报文与矛盾收据，并检查错误不泄露路径。任务 6、9 新增“文档”项及检查点，任务 10 在联合验收前复核两份正式文档。

#### 📝 总结

- **评审者与方法** T3 Code 中的 Claude Code harness，`claude-opus-5-5`，派单未指定档位，按会话默认。冷上下文独立只读复评。核对依赖顺序、文件归属、验收可执行性、验证级别及与架构、UX、T1/T2、契约的一致性，并与现行源码、手册和规格逐条对照。未运行产品测试、原生验收或 CEv1，没有派子代理。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。任务 blob `75cc155be031eaceb137631d99310871d3050a1a`、架构 blob `739d8ec4ef71f298d3fb57d050290052af795368`，与派单一致。需求 `c2de515ee181f83be6149c678636431e3595ea16`、CLI UX `2d7daf7213fc2cb4ff62d4da71594dbb1367af34`、菜单栏 UX `142b49c46604815dacf49d9798778f0e79cc9998`、Widget UX `3f4d6ff4befc20961da90d6da53fc4b170da4f1b`，未变。
- **任务与接口** 依赖链为 1→2→3→4/5→6/7→9→8→10。任务 8 只消费任务 9 的共用 Swift 解码接缝，没有反向依赖；任务 3 与任务 5 在 `usage.go` 上串行；任务 6 与任务 9 串行修改 cli-design，各改各的条款。L2/L3 分层与项目矩阵一致，全套回归只在独立评审通过后运行一次。A1/A3 的留存基线、累计与明细分离、无日期压缩、同名模型三元键和无额度边界都有对应验收。
- **核查结果** 六项 `git hash-object` 全部符合。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出 0，`bash scripts/check-topic-docs.sh opencode-support` 退出 0。

#### 上轮发现处置

- `OCS-R9-F1` 关闭。真实 FSEvents 验收已收窄到现行机制能保证的范围，祖先替换作为共有限制处理，源码核实属实，见架构记录。
- `OCS-R9-F2` 关闭原问题。所有者（任务 3 与 T2 的分界）和单请求绑定的对照验收已补齐；长期双根稳态与非 scanruntime 入口转由 `OCS-R10-F1` 跟踪，T2 协同记录转由 `OCS-R10-F2` 跟踪。
- `OCS-R9-F3` 部分修复后关闭。CLI 与 Widget 的同步项和检查点已加入，剩余漏项转由 `OCS-R10-F3` 跟踪。
- `OCS-R1-F1` 至 `OCS-R1-F4`、`OCS-R1-F6`、`OCS-R2-F1` 至 `OCS-R2-F6`、`OCS-R3-F1` 至 `OCS-R3-F3`、`OCS-R4-F1` 保持关闭。CLI 三路、名单与定价、宿主安全临时根、最终 UX 标本依赖、谱系、旧行身份、金额与实付、非 UTC 文本时间、原上界、重开首入、未登记旧 App 兼容，以及空库后缺库的新发布断言，都仍在任务中。
- `OCS-R5-F1`、`OCS-R6-F1` 维持共用冷读与发布门控对照；`OCS-R7-F1`、`OCS-R7-F2`、`OCS-R7-F3` 保持关闭，已提交欠证与读失败分开，长周期桶与今日项分读，完整先装、失效迟到按共同行为验收。

## Round 11 — 2026-12-20

### 📋 任务文档复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- **撤除 XDG 与共享扫描协议改动干净，并补齐了定向负例。** 任务 1、3、9 已完全撤下 XDG 选根、请求根字段、协议与收据升版、异根拒绝、升级排空及遗留收据用例；任务 3 文件范围收敛回 `internal/scanruntime/opencode_scan.go` 与同名测试，依赖仅指向 T1 清单/键与 T2 已提交的迁移及持久历史能力。任务 1（`docs/topics/opencode-support/tasks.md:98-100`）新增隔离 HOME 下设置 `XDG_DATA_HOME` 的双库与单改道库负例，验证仅打开标准库且改道库打开次数为零、不报错、不影响健康端。
- **两份现行权威文档的同步清单完整、归属清晰且有串行整合顺序。** 逐项通读 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md` 中所有客户端名单、来源根、监视来源、菜单栏筛选及 Widget 枚举位置，任务 6、7、8、9、10 已全面覆盖：
  - 任务 6 同步 `cli-manual.md:521-541,693-719,727-745,769-784`（含 `usage scan` 增列 OpenCode、仅读 `$HOME/.local/share/opencode/opencode.db` 且不读 `XDG_DATA_HOME`、`usage reconcile`、stats/signals 分流与原生 Provider 筛选）及 `cli-design.md:19-42,193,1334-1339,1381-1387,1611-1612,1832-1846,2226-2311,2371`。
  - 任务 7 同步 `cli-design.md:3121-3152` 与 `cli-manual.md:1480-1494`，将用量/计价名单与会话、工作信号及 12 项会话批名单分开。
  - 任务 8 同步 `cli-design.md:3329-3330,3352-3362,3378-3405` 与 `cli-manual.md:1589-1593`，覆盖五项共用客户端筛选、420 pt 窗口和独立额度名单。
  - 任务 9 同步 `cli-design.md:3342-3351,3448-3459,3496-3499,3562-3584,3586-3592` 与 `cli-manual.md:1597-1610,1637-1640,1668-1679`，覆盖 FSEvents 来源列表、`WidgetClient` 枚举、四种用量卡及 XL 四行比较与同代发布。
  - 任务 10 规定按 `6 → 7 → 9 → 8` 串行整合两份现行文档，并在联合验收前逐项复核及运行 `python3 scripts/check-docs.py`，保持原三端信号、额度、12 项会话批、全文索引、扩展与备份边界不变。
- **分解依赖无环、验证分级合理、保留项完整。** 十项任务依赖链 `1 → 2 → 3 → {4, 5}`、`{4, 5} → 6`、`5 → 7`、`{1, 3, 7} → 9`、`{7, 9} → 8`、`{1..9} → 10` 清晰无环，任务 4 与任务 5 生产文件不相交，任务 9 先交共用 Swift 解码接缝、任务 8 仅消费。六个 Swift 测试文件均已在仓库定位，隔离 XCTest 命令、Go 包装脚本、L2/L3 分层、文件事件 L2/L3 验收（`OCS-R8-F1`）、共有限制对照（`OCS-R7-F2`/`OCS-R7-F3`）及联合验收 A1/A3 均完整保留。

#### 📝 总结

- **评审者与方法** T3 Code 中的 Antigravity harness，模型 Gemini Neon（High 档位）。冷上下文独立只读复评，未派子代理，未修改工作树。核对两份候选文档、Round 1–10 评审记录、已通过的需求与三份 UX、v0.11.0 契约 T3 及 A1/A3、已提交 T1/T2 设计、现行 Go/Swift 源码及 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 全文相关条款。未运行产品测试、原生验收或 CEv1，未访问真实用户状态或真实 OpenCode 数据目录。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。候选任务 blob `2cc3b79931c00eb4553d4d89beeabdff590d816a`，关联架构 blob `5d12d30d2d4a26c16b8b39d762542d1bf80c6eb9`，均与派单一致。参照文档未变且无矛盾：`requirements.md` `c2de515ee181f83be6149c678636431e3595ea16`、`ux/cli.md` `2d7daf7213fc2cb4ff62d4da71594dbb1367af34`、`ux/menubar.md` `142b49c46604815dacf49d9798778f0e79cc9998`、`ux/widget.md` `3f4d6ff4befc20961da90d6da53fc4b170da4f1b`。依赖设计：T1 `9d76b712`（架构 blob `fdd2d34e`）、T2 `d09ef5b5`（架构 blob `ab51289b`）。
- **一致性与可执行性**
  - 文件归属与测试目标：`internal/ingest`、`internal/scanruntime`、`internal/usage`、`internal/desktop`、`cmd/agentdeck` 及六个 macOS 测试文件（`DesktopRefreshSchedulerTests.swift`、`DesktopRefreshCoordinatorTests.swift`、`DesktopWireTests.swift`、`DesktopPreferencesTests.swift`、`MenuBarPanelTests.swift`、`WidgetPresentationTests.swift`）路径与目标分配一致。
  - A1/A3 验收：任务 10 完整覆盖 v0.10.0 升级与同留存基线新建对比、跨进程空库到首笔准入、并发 WAL 上界提交、五列及全部反例（含空/缺 `event`、跨 Provider 同名模型、正负混合差、无日期压缩）、三端数值对照与无额度/无订阅验证，且明确合成与真实冻结语料边界、评审通过后仅运行一次全套回归。
  - 注：`cli-design.md:1768-1770` 进度输出段落列举隐式扫描命令时写有既有 `usage stats`/`usage summary`/`usage signals`，不属于客户端名单、来源根或 Widget 枚举，任务 6 已同步相邻的 `cli-design.md:1832-1846` 与 `cli-manual.md:693-719` 扫描与进度条款，实施时可顺带补充 `usage reconcile`，不构成缺陷。
- **核查结果** 六项 `git hash-object` 全部匹配；`python3 scripts/check-docs.py` 退出 0（仅结构检查，未认证语义或完成门禁）；`bash scripts/check-topic-docs.sh opencode-support` 退出 0；工作树只读无变更。

#### 上轮发现处置

- `OCS-R10-F1` CLOSED。任务 1、3、9 已彻底撤下 XDG 选根、请求根字段、协议/收据升版与异根拒绝及相应用例；任务 1 补上 `XDG_DATA_HOME` 改道负例，任务 6 在手册同步中明确只读 `$HOME/.local/share/opencode/opencode.db` 且不读改道变量。
- `OCS-R10-F2` CLOSED。任务 3 已移除对 T2 协议/收据升版、升级排空及旧收据失败语义的额外依赖，剩余依赖与 T2 已提交设计 `ab51289b` 完全匹配。
- `OCS-R10-F3` CLOSED。经通读 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md` 全部受影响位置，上轮指出的 `WidgetClient` 枚举（`cli-design.md:3496-3499`）、FSEvents 监视来源（`cli-design.md:3342-3351`）、`usage scan` 与读取根/改道规则（`cli-manual.md:521-541`）及菜单栏共用客户端筛选（`cli-design.md:3329-3330,3352-3362`、`cli-manual.md:1589-1593`）均已落实到任务 6、7、8、9 的文档同步清单与检查点，任务 10 明确了串行整合与复核；额度卡片、额度 intents 与 12 项会话批名单保持不变，未见其他遗漏。
- `OCS-R1-F1` 至 `OCS-R1-F4`、`OCS-R1-F6`、`OCS-R2-F1` 至 `OCS-R2-F6`、`OCS-R3-F1` 至 `OCS-R3-F3`、`OCS-R4-F1`、`OCS-R5-F1`、`OCS-R6-F1`、`OCS-R7-F1` 至 `OCS-R7-F3`、`OCS-R8-F1`、`OCS-R9-F1` 至 `OCS-R9-F3` 保持关闭，未见回退。文件监视接线（L2 分类与 L3 真实 FSEvents 验收）、四态查询消费及共有限制 1–5 对照验收均保留，未恢复已撤下的专属冷读修补、独立排写或重载机制。

## Round 12 — 2026-12-24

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

本文档的改动：任务 3 按新准入规则收口；新增任务 3a `segmented-capture`；任务 6 改为核对交给任务 10 的条款稿；任务 7 只管 Go 编码与公开金标，任务 9 独占 Swift 与 Widget 解码、App 模型和 Health 提示判断，任务 8 验收菜单栏呈现；任务 8 的断言引用 `DesktopCopy.healthAttention` 的本地化文本。评审之后主控只改了本文档开头的状态说明，没有改任何任务条文。

- **评审者与方法** 末轮评审者为 T3 Code 中的 Claude Opus 5.6（high）冷会话，与执笔的 Codex gpt-6.2-sol 分属不同 harness，只读。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `66e5294c680e0ad37beab2cc68db603e9bcb1e17` 上的未提交文档修订。六份文档的 Git blob：`requirements.md` `b2074c6c8602f4e9ff45d87f020739e5e09a1475`、`architecture.md` `29c98a2606090664bbb53f503646f7f9ae418205`、`ux/cli.md` `2a0bcad5903f24e74879db292edbd59d448b9612`、`ux/menubar.md` `4a0785435594af5c299892060569972895b7cf59`、`ux/widget.md` `366ad541de8f0151d11465648f66793049489ba9`、`tasks.md` `faac8c71860baac7e81a411bf0337062c3236e30`。六份合并的补丁指纹（`git diff HEAD -- docs/topics/opencode-support` 的 `git hash-object`）为 `a8db42652d368514c9846c9c7f72fb8052e12016`。
- **未覆盖范围** 没有运行产品测试，没有渲染界面，没有打开真实的 OpenCode 数据库。

## Round 13 — 2026-12-24

### 📋 文档复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无。

#### 📝 总结

- Reviewed state：HEAD `1b9d50dbc05912d65e3e617d72475d10bf2fe1d8`，`docs/topics/opencode-support/tasks.md` blob `2a76e21f66760c329eb975e65b8803e1d765588d`。
- 两层改动。第一层是同步 `versioned-client-adapters` 与 `incremental-ingest` 的已评审补丁，给任务 3、3a 增加跨专题验收句，单独应用后的 blob 为 `1b45d8b7b079d7609c4c2e0a33e6326e55a2f006`。第二层是任务 3 的验收边界裁定，见同轮架构记录。补丁的新增行在当前文件里逐行都在。
- 评审者与方法。执笔为 Codex `gpt-6.2-sol`，`high`。评审为 Claude `claude-opus-5-6`，`high`，与执笔不同 harness。只读，未运行产品测试。
- 任务 3。以事实账本和历史归属替身，加真实登记、库存和覆盖事务验收。任务 3 的 PASS 不证明真实持久记账；任务表只有勾选、不带边界，所以这句写在这里：3a 通过前，不得据任务 3 宣称 OpenCode 用量可用或可以发布。
- 任务 3a 的新门槛。`TestOpenCodeScanProductionLedger` 用合成库和生产写入口核对首计、重放、替换、更正、缺席和失败回滚，逐键验证五列贡献，不接受替身或总量代替。`TestOpenCodeScanChangesBetweenPages` 承接历史归属、日期和聚合。任务 3 的准入和定序用例在新链路复验。任务节的现有命令能选中这些用例。
- OCS-T3-R6-F1 的处置。在原合同下成立，因验收边界修改而关闭，不是代码修复关闭；所列项目转到 `TestOpenCodeScanProductionLedger`。同一评审的 OCS-T3-R6-F2 与两项 P3 不受影响，仍须修复并复评。
- 未受影响。任务 1、2、4 至 10 没有改动。接口表、依赖说明、任务 3 与 3a 相互一致，没有任务只凭任务 3 就去读真实账本。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh opencode-support`、`git diff --check` 均退出 0。
- 范围限制。未评审任务 3 的代码候选。未核对 Beads 里任务 3 与 `incremental-ingest` 任务 6 的依赖。
