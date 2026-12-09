---
status: historical
topic: antigravity-support
subject: agy-desktop-app
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-desktop-app

## Round 1 — 2026-12-03

### 独立评审结果

📊 综合评分 90/100

✅ 结论: FAIL

- 证据门禁：FAILED

- **T7-R1-F1** `[P2]` -> open `ad-antigravity-support-t7`。恢复个人订阅路由后，Go 可发布当前代 Credits，同时保留旧窗口的失效说明。独立 App 断言期望 `[discarded, credits, signIn]`，实际为 `[discarded, signIn]`。菜单栏要在旧窗失效时仍展示获准的当前 Credits。[菜单栏行](../../../../../apps/macos/AgentDeckApp/MenuBarPanelViews.swift) · [菜单栏约定](../ux/menubar.md)
- **T7-R1-F2** `[P2]` -> open `ad-antigravity-support-t7`。英文状态下触发 Antigravity 撤回失败，再切换简体中文，独立测试读取的反馈仍为英文。控制器保存了已翻译文本，需要按原失败原因和严重度以当前语言呈现。[设置控制器](../../../../../apps/macos/AgentDeckApp/QuotaSettingsController.swift) · [设置约定](../ux/settings.md)

绑定 `feature/antigravity-support-slice7`、HEAD `90cca0d4570e03e0765095e9faa5c5442db9841d`、47 路径 SHA-256 `f56d8e51a7c73c14934c5d854ab2139054f6655d2eec1524b9986563b2ffe983`，起止一致，暂存区为空。Codex Standard Sol `max` 冷启动只读评审。定向 Go 生产者及跨端证明 3 项、原生焦点、AX press 与通知 5 项通过；两条独立验收断言复现上述失败，退出 65。原生候选焦点用例零属性图循环，旧同步启停对照超时。作者初轮原生 289 通过、6 失败、1 跳过，失败选择器均有通过复跑；295 通过、1 跳过是跨运行覆盖统计。清单 51/54，历史 XCTest 输入逐项绑定及 G1/G2/G4 操作者验收仍待确认。

**Completion gate 为 `FAILED`。** 失败绑定上述候选。

#### 修复候选

菜单栏允许当前已获准 Credits 与旧窗口失效提示并列，继续核对 Antigravity 的报告标识和来源。额度设置行保存本地化键和严重度，渲染时读取当前语言。补充了当前代 Credits 与失效旧窗并存、英文拒绝切换简体中文的两个回归。按 Xcode 工程设置执行 Swift 6 语法检查和差异检查通过。[额度卡片](../../../../../apps/macos/AgentDeckApp/MenuBarPanelViews.swift) · [设置状态](../../../../../apps/macos/AgentDeckApp/QuotaSettingsController.swift)

修复候选为 `468b648d5418cf1cb61c840603be4d5293f5606ff02037fdd88a898fef53b58a`，47 个产品路径，相较 Round 1 改 4 个 Swift 文件。行为回归和独立门禁留待 Round 2。

## Round 2 — 2026-12-03

### 独立复评结果

📊 综合评分 95/100

✅ 结论: FAIL

- 证据门禁：FAILED

- **T7-R1-F1** 的生产行为已验证修复。独立诊断只补齐无窗口输入的最紧窗口键后，当前获准 Credits 与旧窗失效提示同时出现，移除来源时隐藏 Credits。仓库原样回归受 T7-R2-F1 阻断。
- **T7-R1-F2** 已关闭。原样 XCTest 确认英文失败反馈在切换简体中文后重新生成，错误严重度保留，且无再次写入。安全撤回和成功清除反馈的对照通过。
- **T7-R2-F1** `[P2]` -> open `ad-antigravity-support-t7`。新 Credits 回归清空了 `windows`，仍继承 `tightest_window_key=five_hour`。原样解码在进入行断言前拒绝两次，测试未能验证 Credits。无窗 Go 投影使用空最紧窗口键。在临时副本将该键设为 null 后，单用例原生诊断通过。[测试夹具](../../../../../apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift) · [线协议](../../../../../apps/macos/AgentDeckShared/DesktopWire.swift)

绑定 `feature/antigravity-support-slice7`、HEAD `90cca0d4570e03e0765095e9faa5c5442db9841d`、47 路径 SHA-256 `468b648d5418cf1cb61c840603be4d5293f5606ff02037fdd88a898fef53b58a`。起止核对一致，暂存区为空。Codex Standard Sol `max` 冷启动只读复评。11 个原生选择器退出 65，10 通过、1 失败、0 跳过；刷新控件和焦点对照通过，属性图循环 0 条。Go 定向 4 个顶层与 2 个子用例通过，隔离 helper 构建和差异检查通过。有效线协议输入的单原生诊断退出 0。清单 52/54，TRACE-4 与 VERIFY-5 受夹具阻断。G1/G2/G4 属操作者验收。

**Completion gate 为 `FAILED`。** 失败绑定上述候选。

#### 修复候选

无窗口 Credits 回归明确写入 `tightest_window_key: null`。仅 [测试夹具](../../../../../apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift) 增加一行，与独立诊断中通过的输入差异一致。Swift 6 语法及差异检查通过。HEAD 同前，47 路径候选 SHA-256 为 `544426cc21a69cbb218ecae8db28ebbffe60c202edde1a0854c0247d43c99bf5`。仓库原样用例待 Round 3 独立执行。

## Round 3 — 2026-12-03

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- 证据门禁：FAILED

- **T7-R2-F1** 已关闭。空窗与空最紧窗口键的组合符合 Go 投影。独立原生用例原样运行执行两条断言。
- **T7-R1-F1** 已关闭。当前 Credits 来源有效时行序为 `[discarded, credits, signIn]`，移除来源后为 `[discarded, signIn]`。
- **T7-R1-F2** 维持关闭。此前核对了切换语言后的失败反馈与错误级别。相同输入范围复用 Round 2 的另外 10 个原生选择器及 4 个 Go 顶层、2 个子用例。Round 2 退出 65 的历史记录继续绑定原候选。

起止为 `feature/antigravity-support-slice7`、HEAD `90cca0d4570e03e0765095e9faa5c5442db9841d`、47 路径 SHA-256 `544426cc21a69cbb218ecae8db28ebbffe60c202edde1a0854c0247d43c99bf5`，暂存区为空。回换唯一夹具行可重建 Round 2 摘要。Codex Sol `max` 冷启动复评，派发 Standard。Xcode 26.4 与 Go 1.27.4 的合成 HOME、独立 DerivedData 和隔离 App Group 下，复评报告原样原生选择器 1 通过、0 失败、0 跳过、属性图循环 0 条。临时构建和原生结果已清理。复评清单 54/54，G1/G2/G4 属操作者验收。

当前候选进入 L3 交付验证。交付需核实原生用例的复用边界，完成受影响 Go、Swift 与指定原生范围。

#### 交付验证

`544426cc21a69cbb218ecae8db28ebbffe60c202edde1a0854c0247d43c99bf5` 的 47 路径起止一致，暂存区为空。Xcode 26.4 原生批次退出 65，296 项通过、1 项预期跳过，布局矩阵因本轮的 120 秒限时超时。同一产物使用仓库默认限时复跑该项通过，两次共覆盖 297 项通过和 1 项预期跳过，AttributeGraph 循环均为 0。SwiftPM 187 项与两种 Swift verifier 均通过，覆盖五份快照。

Go 全量退出 1，28 包通过、2 包失败、2 包无测试，Task 7 的 25 个顶层选择器和 25 个子用例全部通过。定向 race 有两个顶层行为断言失败，数据竞争报告为 0。Antigravity 端到端在普通运行于设置会话范围时报 `probe source changed`，race 已到达额度断言，实测一个已确认归属的窗口，预期两个窗口且归属未确认。链接目录用例也报 `probe source changed`，快照性能夹具的内存字段一致性失败。

三份订阅金标缺少已批准的 additive `shared` 字段。Claude 两份金标各缺少三处，实测为 `true`、`true`、`false`。Desktop 金标缺少 `clients[1].windows[0].shared=true`。其余金标字段一致。定向 vet、构建、隐私、空白、gofmt 及差异检查通过。独立复评结果维持 PASS，L3 交付待处理 Go 夹具及复验证据。G1、G2、G4 仍由操作者验收。

#### Go 交付夹具修复

修复后保留原口径 48 路径 SHA-256 `e073d6e3e0de2770448743f96b0f58f5ac149b58347fd6cc79ac02c1c86e4b56`。纳入两份 Claude CLI 原型标本后，50 路径摘要为 `4192b6c4953effafea04b18c6f6be22be2aee60e67b1f138559c22cbf4498b36`。HEAD 同前，暂存区为空。复算重建了 Round 3 的 47 路径指纹。两轮差异仅涉及端到端测试、Desktop 订阅标本和两份 Claude CLI 标本。

标本逐字节逆转验证确认只增加批准的 `shared` 值。端到端测试在设置会话范围前等待现有检查点，在持有投递锁时断言 CLI 逐字节转发，再用生产捕获入口分别提交同一两帧，保留窗口、归属、剩余额度、私密数据与金标断言。定向普通和 race 各通过 3 个顶层及 4 个子用例，无跳过或竞态报告。Swift 订阅标本消费者通过 1 项。

链接目录用例在允许本地 IPC 的隔离环境中通过。快照性能用例在候选及签名 HEAD 的 Go 生产字节对照中均失败，JSON 等值通过，内存 `RequestPricing` 在暖读时缺失。保留该全量失败和任务 9 的集成全量要求。当前候选等待独立 Round 4 与适用的交付证据，G1、G2、G4 仍由操作者验收。

## Round 4 — 2026-12-03

### 独立复评结果

✅ 结论: PASS

- 证据门禁：VERIFIED

起止均绑定 `feature/antigravity-support-slice7`、HEAD `90cca0d4570e03e0765095e9faa5c5442db9841d`、50 路径 SHA-256 `4192b6c4953effafea04b18c6f6be22be2aee60e67b1f138559c22cbf4498b36`，暂存区为空。48 路径旧口径为 `e073d6e3e0de2770448743f96b0f58f5ac149b58347fd6cc79ac02c1c86e4b56`。Round 3 的 46 个文件逐字节一致，差异仅在端到端夹具和三份订阅标本。T7-R1-F1、T7-R1-F2、T7-R2-F1 维持关闭，无新增发现。

三份标本仅增加约定的 `shared`，保留旧形状回退的独立输入。端到端用例在会话范围设置前等待扫描检查点，真实 CLI 持锁逐字节转发，经同一生产捕获入口按序提交两帧，再读回双窗、归属、可空百分比、余量及非共享形状。5 秒合成上下文用于夹具提交，CLI 的实际捕获契约仍用 200 ms。

Go race 通过两个包、3 个顶层及 4 个子用例，0 跳过、0 数据竞争报告。Swift 可空订阅标本消费者通过 1 项。另 4 个使用改版 Desktop 标本的 Swift 用例留待交付验证。复评使用独立 Codex Sol `max`、派发 Standard、隔离 Go 1.27.4 和 Xcode 26.4。运行时自动附带历史摘要，裁定依据为当前源码、独立执行与逐路径比对。

保留原 Go 全量失败、快照 `RequestPricing` 签名基线对照、链接根扫描检查点对照及原生批次退出 65。Task 9 仍负责完整集成验证，G1/G2/G4 由操作者分别验收。Task 7 按改版标本的实际消费者和未受影响输入完成交付证据绑定。

CEv1 已登记 Round 4 独立评审及经范围核实的契约证据。当前 50 路径候选为 2/3，待改版标本消费者与适用实现测试的交付验证。

#### L3 交付验证

同一 50 路径候选通过任务 7 的 L3 验证。改版订阅标本的四个 Swift 消费者退出 0，另一个复用独立复评的当前候选通过结果。182 项未受影响的 SwiftPM 测试可复用，合计覆盖 187 项。原生 App 和 Widget 在同一编译产物的原批次及布局用例单项结果中覆盖 297 个通过项，保留一个导出夹具跳过、原批次退出 65 和布局诊断退出 0。两种 Swift verifier 依已核对的 15 项输入复用，均通过五份快照。

任务 7 的普通 Go 选择器在原日志覆盖 25 个顶层、25 个子用例通过。当前候选的定向普通和两轮独立 race 各通过 3 个顶层、4 个子用例，逐帧验证两帧转发和提交。原 race 的 33 个顶层、24 个子用例通过结果按不变输入复用。普通与 race 每种编译清单核对 312 个依赖包及 737 个本地生产输入，四项修复差异仅进入测试或标本。CLI vet、隐私、空白、gofmt 和差异检查均退出 0。

原 Go 全量及原定向 race 的失败保留。快照热读取丢失内存 `RequestPricing` 的签名基线对照、链接根的 WAL 检查点对照与任务 9 的完整集成验证义务均保留。G1、G2、G4 仍归操作者验收。精确候选的独立复评、契约合规和实现测试三项 CEv1 准则均已验证。
