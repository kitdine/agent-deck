---
status: active
topic: opencode-support
subject: widget-usage
---

# 任务 9 小组件与共用解码评审

任务 9 分段交付。第一段是任务 8 消费的接缝：共用 Swift 解码与独立用量名单、`provider_id` 参与模型及计价行身份、App 模型与双语文案、对账说明与 Health 提示判断。Widget 用量分支、文件事件自动刷新和与既有客户端的对照属于后续分段。

本机不编译、不运行 Swift，各轮结论均为静态核对；原生编译与 XCTest 结果由托管 macOS CI 提供。

## Round 1 — 2026-12-31

### 📋 任务评审

📊 综合评分 88/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为接缝分段：`t3/opencode-usage-design` 的 HEAD `339dc77b98f0d7f94f24e2cf2a504daddc66faf5` 加 8 个已跟踪文件的未提交改动，范围指纹（`git diff HEAD | git hash-object --stdin`）`6aad54554b48fe2d1caa7a14f05eb07d65b2432a`，起止一致。文件为 `apps/macos/AgentDeckShared/{DesktopWire,WidgetClientComparison,AppGroupSnapshotStore}.swift`、`apps/macos/AgentDeckApp/{MenuBarViewModel,DesktopCopy}.swift`、`apps/macos/AgentDeckApp/Localizable.xcstrings`、`apps/macos/AgentDeckTests/DesktopWireTests.swift` 与 `apps/macos/AgentDeckAppTests/MenuBarViewModelTests.swift`。作者为 Codex 主账号的 Sol（xhigh 档），评审者为 Claude Opus 5.6（high 档）独立冷会话，只读。方法是在 `apps/macos` 全范围检索受影响符号的使用点，对照任务 7 的 Go 编码与三份公开夹具逐字段核对，并以「把实现改错后断言是否失败」的推演代替变异。

静态核对未发现编译错误：没有共享枚举新增 case，也没有受影响的初始化调用点。5 个新文案键中英文齐全。旧数据的行 ID 不变，旧发布缺 OpenCode 时只有该端不可用。12 项会话批合同、额度与重载条件未动，项目信息不进 App Group。对账说明只在详情展示时附加，仅有对账说明时不点亮 Health 提示。新用例写死的数字与夹具一致，评审者推演的 14 种错误实现都会被新用例发现。

#### 🔴 必须修复的问题

- `OCS-T9S-R1-F1`（P1）既有用例 `DesktopWireTests/testPresentationModelDisplayShowsUnknownClientsAsReported` 把 `opencode` 当作未知客户端的样例。本分段给它加了显示名 `OpenCode`，该用例必然失败。实现正确，处置为改期望并补一个仍然未知的客户端样例。

#### 未验证

Swift 6 原生编译、全部 XCTest 的运行结果、字符串目录工具对 5 个新模板的编译结果，以及 App、Widget 与沙箱的实际行为。

## Round 2 — 2026-12-31

### 🔄 修复复评

📊 综合评分 97/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为同一 HEAD 加同样 8 个文件，范围指纹 `41214a20b41a076af240bc0eeb4db491ec896d6e`，起止一致。评审者与作者同首轮。评审者在临时目录还原本轮改的三行后，指纹恰好回到首轮的值，本轮没有夹带其它改动。

`OCS-T9S-R1-F1` 关闭：两处期望改为 `OpenCode`，新增 `gemini-cli` 原样显示的断言，组合行里的未知客户端断言保留。评审者另用一组模式检索三个测试目标的 34 个 Swift 文件与用例 JSON，没有发现其它会受影响的既有用例。

无新增发现。

英文复数模板在变体里直接写 `%lld`。仓库两份既有字符串目录都没有复数替换的先例；Apple 文档给出的写法是变体里用 `%arg`，没有说明能否直接写格式说明符。评审者判断不构成缺陷：按该产物形式实测 Foundation 的格式化结果正确，且编译器若取错数字，新用例的复数断言会失败。这一点由托管 CI 的编译与用例结果确认。

#### 未验证

同首轮。原生结果须覆盖三个测试目标整体，只跑任务节点名的选择器看不到 `OCS-T9S-R1-F1` 这类问题。

## Round 3 — 2026-12-31

### 📋 任务评审

📊 综合评分 90/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象转为第二段：Widget 用量分支与五类卡的显示。评审者与作者不同 harness，静态核对。

- `OCS-T9W-R1-F1`（P2）特大号混合态没有几何断言，而它是四行里最高的一行。
- `OCS-T9W-R1-F2`（P3）新文案分支和「来源观测」一行缺少能失败的断言。

## Round 4 — 2026-12-31

### 🔄 修复复评

📊 综合评分 86/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

`OCS-T9W-R1-F2` 关闭；`OCS-T9W-R1-F1` 的断言已补，但按评审者计算会在默认字号失败。

- `OCS-T9W-R2-F1`（P1）特大号默认字号四行放不下，新几何断言会失败。
- `OCS-T9W-R2-F2`（P2）中号构成把占比条压到 2 pt，违反设计明文。

## Round 5 — 2026-12-31

### 🔄 修复复评

📊 综合评分 82/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

`OCS-T9W-R2-F2` 关闭；`OCS-T9W-R2-F1` 的日期折行与失效回退已消除，高度仍可能超出。

- `OCS-T9W-R3-F1`（P1）没有对账说明时，特大号四行放不下。
- `OCS-T9W-R3-F2`（P2）混合态高度预算少算了取整。
- `OCS-T9W-R3-F3`（P3）中号构成显示「来源观测」时不收紧间距。

三轮之后改变做法：先在托管 macOS 上量出各卡真实高度，再由设计文档、原型与登记图给出每种状态的画法，经用户看图确认后原生实现照图对齐。可见文案、布局和元素的取舍均由用户裁定，不由实现侧决定。

## Round 6 — 2026-12-31

### 📋 任务评审

📊 综合评分 76/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

原型与原生对齐后的候选，换两位冷评审分别评代码与用例（A）和设计一致性（B）。A 给 80 分，并因候选指纹在起止核对间不一致而中止；B 给 76 分。

- A：`OCS-T9W-R4A-F1`（P2）对账计数变化未触发量级与构成重载；`OCS-T9W-R4A-F2`（P2）有调用但无 Token、无价格时量级画出空走势图；`OCS-T9W-R4A-F3`（P3）特大紧凑分支把观测时间移到端名右侧；`OCS-T9W-R4A-F4`（P3）若干业务用例直接拼改 Swift 帧，绕过 Go 发布夹具。
- B：`OCS-T9W-R4B-F1`（P2）登记总览没有采用定稿的量级会话行；`OCS-T9W-R4B-F2`（P2）无估价与零 Token 同时出现时仍画走势；`OCS-T9W-R4B-F3`（P2）特大整块未读标本漏掉快照缺失提示；`OCS-T9W-R4B-F4`（P2）原型隐藏了应迁入辅助功能的文字；`OCS-T9W-R4B-F5`（P2）金额舍入没有对齐精确半舍；`OCS-T9W-R4B-F6`（P3）设计表的空态规则与登记图冲突；`OCS-T9W-R4B-F7`（P3）tasks.md 仍规定中号可见对账计数；`OCS-T9W-R4B-F8`（P3）稳定规格交接稿遗漏条件；`OCS-T9W-R4B-F9`（P3）发布说明未覆盖多处可见变化。

## Round 7 — 2026-12-31

### 🔄 修复复评

📊 综合评分 87/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

A 给 87 分，B 给 88 分。上一轮各项除下列外均关闭；`OCS-T9W-R4B-F7` 的替换文字经核验，待主控落笔。

- A：`OCS-T9W-R5A-F1`（P2）节律状态因零 Token 调用改变时，宿主漏发重载；`OCS-T9W-R5A-F2`（P3）会话行宽用例仍发布生产不会接受的单条摘要；`OCS-T9W-R5A-F3`（P3）.50 新用例未保护中号与大号短期间的可见金额。
- B：`OCS-T9W-R5B-F1`（P3）一张特大简中总览的登记内容不匹配；`OCS-T9W-R5B-F2`（P3）文案表把零 Token 专用读数扩大为所有无估价量级；`OCS-T9W-R4B-F4` 剩余部分降为 P3。

## Round 8 — 2027-01-01

### 🔄 修复复评

📊 综合评分 93/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

B 给 98 分、PASS，设计一致性各项全部关闭。A 给 93 分、FAIL：上一轮三项关闭，新增一项。

- `OCS-T9W-R6A-F1`（P2）连续两次发布都没有用量、且快照跨过 6 小时老化线时，宿主不重载量级、构成、可信度与节律卡。

B 另指出大号构成四端小计的金额缺少 `≈`。用户看过前后对照图后裁定按修改后定稿：改原型与两张登记图，原生实现不动。

## Round 9 — 2027-01-01

### 🔄 修复复评

📊 综合评分 98/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为 HEAD `16c801f2dea8d4f33350db899eafaa3dd6f7d1b9` 加未提交改动，范围指纹 `d5dced7b5649f2508484f98d847db8ed278eeefc`，未跟踪文件 271 个，起止一致。A 与 B 各给 98 分，均无新增发现。

`OCS-T9W-R6A-F1` 关闭：老化档位变化时重载五张用量卡，同一档内每十分钟发布一次、连续八小时保持静默。作者列出的时间阈值逐项核对，新增的一分钟、会话批次超过六小时、额度窗口重置三类时间线条目只改变既有状态的显示时机。大号构成的 `≈` 与裁定一致，仅两张登记图变化，其余 262 张逐字节不变，264 张全部通过登记核验，原型测试 355 项通过。

原生结果来自托管 macOS 运行 53127347074：Widget 用例 153 项、共享用例 298 项全部通过。该次运行的内容与本轮候选只差 `internal/telemetry` 的两个 Go 测试文件。两条 telemetry 用例改为在每次清点返回后读取一次数据库，整包 58 项通过，两条用例各 10 次 race 通过。

#### 未验证

本机未运行 Swift。WidgetKit 的真实调度与送达时机没有实机验收。

## Round 10 — 2027-01-01

### 🔄 修复复评

📊 综合评分 93/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审后由另一 harness 做本机定向验证：telemetry 整包与定向 race、`internal/desktop` 整包、原型单测、文档与空白检查通过；`internal/desktop` 的 15 条改动用例在 `-race -count=3` 下 71 通过、7 失败，全部卡在夹具扫描的 20 秒时限。作者定因后做仅测试的修正：`PriceStates` 的日志只写 3 次调用，其余 4,997 次在入库后复制；扫描时限改为 2 分钟。A 复评确认改写逐字节保持原夹具输出、计价输入等价、少复制一次会失败，但同一条命令仍有失败：

- `OCS-T9W-R8A-F1`（P2）`ClaudeCoverageParity` 的两个子用例在扫描之后冷读发布时，撞上读取端 200 毫秒的身份校验窗口。该依赖在分支基线已有，不是候选引入。

A 同时查明：这 15 条用例在常规托管 CI 上不在 race 下执行（Linux 上按 Darwin 条件跳过，macOS 的 race 步骤只跑另外两个包），发布预检会在 macOS 上对全部包跑 race。

## Round 11 — 2027-01-01

### 🔄 修复复评

📊 综合评分 98/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为同一 HEAD 加未提交改动，范围指纹 `d65cb8a5fea0dff6e6fe6dfcb399b0a72a7d3d3d`，未跟踪文件 271 个，起止一致。相对第 9 轮只改了 `internal/desktop/opencode_usage_test.go`；Swift、原型与登记图未变，设计一致性结论沿用第 9 轮。

`OCS-T9W-R8A-F1` 关闭：冷读与发布使用一分钟的测试预算；OpenCode 历史读取写死的 200 毫秒在夹具内只对超时重试、总限一分钟，真实降级仍按原断言验证；生产的 200 毫秒语义与专测该预算的用例未动；新增断言保证产品默认读取器仍被覆盖。独立冷读变异触发预期的断言失败。

评审者（与作者不同 harness）重跑：原 15 条用例 race 三轮 81 项通过；同文件另外 7 条被一并修正的用例 race 三轮 360 项通过；`internal/desktop` 整包 486 项通过、2 项按条件跳过。三组均无失败、数据竞争或编译失败。

#### 证据收口

第二段以提交 `1fba3fbfd84c8337b7111ced87a6913f0603d901`（telemetry 用例）和 `9e089044b198c163d298ee7675b8e78b123444ae`（Widget 用量）落地，树与第 11 轮评审的内容一致。任务 9 还有文件事件自动刷新（`OCS-R8-F1`）与恢复一致性（`OCS-R7-F3`）一段未做，任务级证据门禁在该段通过后一并记录，本轮保持 NOT_VERIFIED。

未验证：WidgetKit 真实调度时机；常规托管 CI 不在 race 下运行 `internal/desktop` 的 OpenCode 用例，本段的 race 证据来自本机。
