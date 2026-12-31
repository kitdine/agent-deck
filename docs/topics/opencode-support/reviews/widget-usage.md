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
