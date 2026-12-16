---
status: historical
retired: 2026-12-16
topic: antigravity-torn-proof
subject: round-observation
---

# round-observation 评审记录

## Round 1 — 2026-12-12

### 📋 两种扫描事件流与计数交付独立评审

📊 综合评分 7/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-RO-R1-F1 · P2 · open**。`DesktopWire.swift:2578` 会话错误码白名单遗漏 `unknown_schema`。会话单独失败时，即便同轮用量已完成，Swift 也会丢弃有效统计。私有异常列夹具令两种 Go 命令都发出用量完成、合计 3、会话失败、退出 1 和标准错误 `runtime_error`。回放后两条路径均得到 nil，仅替换为已识别的 `scan_failed` 时均得到 3。四次回放原失败状态均保留。

💡 按配套 Go 生产者实际可发出的独立会话错误核对准入。补齐两流和标准错误回放，保留取消、超时、归属拒绝、未知错误和退出不符的拒绝条件。

### 🟡 建议改进

无。

### 🟢 已核实的行为

没有新增公共 wire、额外扫描或 UI 改动。第 6 项合成增量没有改变这两种终态编码。

### 📝 证据与边界

基线 `bff3569f`，七文件树 `949673092068f1813c703f4e2f1a067e8da0c7cd`，二进制补丁 SHA-256 为 `e8078c67a718ac5abd801c9683820dd74ff3d2ae72fdaf1d22d84d311a9dcbb0`。独立 Codex 6.3 Astra xhigh 冷评。两项 Go 反例使用真实命令输出，Swift 无宿主回放两处断言失败。异常库是受控注入，未证明实际现场已有此故障。发现阻塞后未扩大验证。

### 后续安排

修复：antigravity-torn-proof / round-observation / ATP-RO-R1-F1

## Round 2 — 2026-12-12

### 📋 会话失败分类和轮次去重复评

📊 综合评分 7/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-RO-R2-F1 · P2 · open**。`EmbeddedHelperRunner.swift:3259–3261` 只比较最近接纳的 v2 轮号。已显示 A 的 3 和 B 的 1 后，原样重放 A 或仅重放 A 终态均再次显示 3。仅收到真正新轮 C 的终态时显示 3 是正确的。后两组只改变轮号，原快照和无发布时的错误状态均保留。

💡 保证已取代的轮次不能因中间接纳另一轮而重新提交计数。补上完整重放、仅终态重放和新轮正例，保留 v1 调用关联、失败、重试和隐私约束。

### 🟡 建议改进

无。

### 🟢 已核实的行为

**ATP-RO-R1-F1 · closed**。两流均接纳会话单独报 `unknown_schema`、退出 1 且标准错误为 `runtime_error` 的有效统计。`state_busy`、`schema_ahead` 的命令特定映射正确。配套能力、排队合并及结算前冲突对照均通过。

### 📝 证据与边界

独立 Codex 6.3 Astra xhigh 冷复评。基线 `bff3569f`，候选树 `75b7b95613e1db459141217b44c02c3ed809452a`，二进制补丁 SHA-256 为 `88ef731f0e07ef9c5aa40134e3612c2c701fb6e78e3a5a4ef3275f895381a846`。复用作者 Go 5 个顶层与 12 个子项、Swift 11 项证据。独立无宿主定向测试新增五项，三项通过，两项失败。架构明确要求受控终态重复和迟到验证。Go 支持请求回执重放，但正常桌面调用会产生新请求标识，未证明实机自然触发上述顺序。

### 后续安排

修复：antigravity-torn-proof / round-observation / ATP-RO-R2-F1

## Round 3 — 2026-12-12

### 📋 旧轮次重放与观察寿命独立复评

📊 综合评分 10/10

✅ 评审通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-RO-R2-F1 · closed**。A、B 轮之后完整重放 A 或仅收到 A 的旧终态，均不重新提交计数。真正的新轮 C 仅有终态时仍可提交 3，无发布时仍保留失败状态。中间穿插 v1、零值、缺字段、超时或失败均不会清除已有的 v2 去重依据。

### 🟡 建议改进

无。协调器仅在内存中保留接纳过的 v2 轮号，所需空间随不同有效轮号数量线性增长，停止 App 工作或释放协调器后清空。正常桌面调用生成新请求标识，受控重放不代表实机已出现该输入。

### 🟢 已核实的行为

迟到和取消的结果均不能覆盖已接纳的新轮或恢复旧数。会话失败保留原快照、退出码和重试，后续成功可清除失败。复用第二轮未改变的 Go 生产者和两流回放证据，未改公开 wire 或增加查询。

### 📝 证据与边界

独立 Codex 6.3 Astra xhigh 冷复评，基线 `7306e17c`，树 `b1aa66495486197bd8f7a2990f6973464cc87ca0`。同步任务矩阵后，基线 `4eb19000` 上的树 `de7e936b4d37b96c09312f3c7d8ee06ce4e36b05` 仅多两份文档变更，七文件增量 SHA-256 均为 `e27bb88ea98d632413194dae3c701105367ab4e5f6173270912bafe11c94490a`。

2026-12-12 更正：初次登记的树字段误含工具输出提示。重新核对 Git 树及补丁摘要后，按上述完整树标识登记的新证据已取代原四条记录。

开发者定向 Swift 13 项和相邻回归 6 项通过。独立无宿主 Swift 6.3 XCTest 的四项仓库用例及三项临时对照全部通过。摘要命令缺少 rg，已核对原始日志为 7 项、零失败。未启动产品或完成原生界面验收。

### 任务检查点

四项准则通过。建议单独签名提交本项七个文件、评审记录及矩阵行，核对提交后推送专题分支。界面和辅助功能按第 12、13 项继续核验。

## Round 4 — 2026-12-12

### 📋 隔离验收副本的配套 helper 判定

📊 综合评分 7/10

✅ 交互复核未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-RO-R4-F1 · P2 · open**。`scripts/run-macos-acceptance-app.sh` 为当前 Debug 构建创建 `AgentDeckAcceptance-<suffix>.app`，将主包标识改为 `com.kitdine.agentdeck.acceptance.<suffix>`，重新签名并校验。隔离 App 以主包 URL、临时 HOME 和默认进程创建 `EmbeddedHelperRunner`。

`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:659–663` 只接纳正式、Debug 和 Perf 三个精确标识。脚本允许的任何后缀都无法命中。第 3871–3875 行会在领取调用时丢弃未配套的观察。因此即使成功取得快照，合法验收副本也无法用真实刷新验证正数提示。

💡 在第 11 项现有配套判定内，限定识别经过核实的隔离 Debug 验收构建。保留主包和真实进程条件，核对脚本生成的完整标识、同后缀包名、构建身份及隔离来源根。不得仅凭标识前缀、路径或环境变量接纳未知生产者。保留原三类构建和两种事件流的原判据。

### 🟢 已核实的行为

现有测试可通过内部构造器注入配套能力，能核对解码和轮次处理。其结果不能证明脚本重签后的 App 会通过公开构造器的配套判定。前两项已关闭发现不变。

### 📝 证据与边界

独立 Codex 6.3 Astra xhigh 静态核查提交 `5367a70f609669fbd1df6f42f8109204990b4538`、树 `9c6abdd7a05a428e405fca2b8f28a265e52e9a12`。主控核对实际脚本的命名与签名步骤、App 初始化、共享框架构建条件及观察入口。当前提交未通过本项 CEv1 门禁。未运行原生副本，未读用户数据。结论限定于隔离验收身份，未观察到正式 App 有相同问题。偏好隔离、签名实测及交互验收仍由第 13 项分别核对。

### 后续安排

修复：antigravity-torn-proof / round-observation / ATP-RO-R4-F1

## Round 5 — 2026-12-12

### 📋 隔离副本与原有配套身份

📊 综合评分 9/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-RO-R4-F1 · P2 · closed**。前两项已关闭发现保持关闭。

### 🟢 已核实的行为

公开初始化和测试共用 `isPairedUsageHelper`。主包 URL、应用扩展名和默认真实进程仍为必要条件。原有正式、Debug、Perf 三种精确标识继续有效。新增的隔离验收路径同时检查完整标识、带相同后缀的包名、项目当前 Debug App Group、脚本创建的临时 HOME 格式和传给 helper 的标准化 HOME。未更改两个事件流的领取、丢弃和结算逻辑。

对照 `scripts/run-macos-acceptance-app.sh` 和项目构建配置，脚本改名、重签时保留主包内的 Debug App Group 字段。检查使用当前团队配置 `N2FZ2FNRTU`。团队或命名规则变化时须同步核对。原判据拒绝的两个合法后缀现已通过。非配套组、包名不符、错误或缺失的测试根、替代进程和外部包仍被拒绝。

### 📝 证据与边界

基线 `5367a70f609669fbd1df6f42f8109204990b4538`，两文件树 `1ff1cf531bc9447a026137af4cfec1945fbb5076`，八位对象缩写二进制差异 SHA-256 为 `840c625607301d8d1c57cb9b00fb4fc1562e101cbb4db92f61fd000ff96e288d`。主控核对源码、构建配置及验收脚本，排除第 13 项草稿。CEv1 四项通过。

独立 Codex 6.3 Astra max 冷复评核对精确树、真实初始化及对应断言。复用作者无宿主 Swift 15 项、Go 定向 5 项和两流回放通过的证据。本次未签名或启动验收 App。偏好隔离、真实刷新显示正数、焦点及 VoiceOver 仍须在第 13 项验证。
