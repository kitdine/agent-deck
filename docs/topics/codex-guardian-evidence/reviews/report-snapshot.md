---
status: active
topic: codex-guardian-evidence
subject: report-snapshot
---

# Guardian 报告快照评审

## Round 1 — 2026-12-12

### 📋 全部期间的同秒工具调用

📊 综合评分 7/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**CGE-RS-R1-F1 · P2 · open**。候选的 `--period all` 按实际时刻选择最早发生，工具与信号查询却按 RFC3339Nano 字符串比较窗口。整秒的结尾 `Z` 排在小数点之后，同秒内较晚的记录可能被判在窗口之外。违反架构 §6 第 4 条的统一半开窗口约定。

在同一已提交快照，两笔事件均已分类，小数秒事件关联一次 `read_file`。完整日期范围和候选的全部期间都返回两笔事件、输入 30，但模型工具数和信号工具数分别从 1 降为 0。旧入口的全部期间返回一笔事件、一次模型工具调用。新适配器修正了事件起点，却遗漏了此前可见的工具调用。

涉及 `cmd/agentdeck/main.go:4522` 的选期、`internal/usage/usage.go:4509` 的工具查询及 `internal/usage/signals_report.go:299` 的已分类信号查询。

💡 依据实际时间统一起点包含、终点排除的判断，保留原始精度、时区、筛选范围和同一只读事务。复用现有同秒记录核对完整日期与全部期间的明细和汇总。

### 🟢 已核实的行为

上述两种选期在候选中返回的事件数和输入 token 一致。该反例涉及工具统计，未据此推断金额变化。

### 📝 证据与边界

基线 `7e3b8626e802b42f73c212f76212d5999302f054`，12 文件树 `90ab6b31b22ac957f469766fbe5b77d5c1f80464`，八位对象缩写二进制差异 SHA-256 为 `f5a94124f5fe97a687582de85e1924cfa4bcf4523c1c469be36c1b6a2be60d62`。主控核对选期和两处查询。CEv1 尚缺本项工作单元。

作者普通定向共 44 项、竞态共 17 项通过。独立 Codex 6.3 Astra max 冷评在私有离线归档运行 `TestReportSnapshotR1AllWithNativeActivity`，命中遗漏。使用 `TestAntigravityUsageSessionBoundsWithinASecond` 的整秒和小数秒时间样例及现有原生工具记录，经正常扫描入库，没有注入数据库状态或指定并发次序。取得决定性反例后停止扩验。未确认用户现场发生该组合，未裁定第 10 项生产接入。

### 后续安排

修复：codex-guardian-evidence / report-snapshot / CGE-RS-R1-F1

## Round 2 — 2026-12-12

### 📋 默认入口的整秒工具调用

📊 综合评分 7/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**CGE-RS-R2-F1 · P2 · open**。同一秒内有整秒及小数秒记录，整秒记录关联一次 `read_file`。普通扫描后，默认 `--period all` 在 R1 返回一次模型工具调用，R2 返回零次。文本从 `Read 1 call` 变成 `No tool call in the selected scope.`。R2 默认完整日期和投影适配器的全部期间都能返回两笔事件、输入 30 和一次工具调用。默认全部期间仍只返回一笔事件、输入 10。

`cmd/agentdeck/source_coverage.go:84` 通过现有服务选期。`internal/usage/usage.go:3400` 和 `internal/usage/signals_report.go:196` 分别用原始时间文本求最早事件和最早分类信号。小数秒的文本排在同秒整秒之前。共享工具查询在 `usage.go:4530` 已按实际时间比较，因此这个偏晚的起点会排除整秒工具。

💡 统一默认入口和投影适配器的实际时间边界。保留纳秒精度、半开窗口和原账本切换顺序。补充默认命令的文本与统计对照，避免把漏掉的调用移到另一个入口。

### 🟢 已核实的行为

**CGE-RS-R1-F1 · P2 · closed**。原反例中工具关联到小数秒记录。投影适配器的完整日期与全部期间均有两笔事件、输入 30，模型与信号工具数均恢复为 1。第 6 项修订号检查仍限于启用 Guardian 轮次的写事务。

### 📝 证据与边界

原基线 `7e3b8626` 对应树 `26bcaa39845e11625fd118a38df3d7aa2e02b575`。第 6 项修订基线 `6d804191871f62938bd58ccd0a87c9c62bccb293` 对应树 `79d5815092e46e066e3e41c8e28da53d75710948`。两组 12 文件八位对象缩写二进制差异 SHA-256 均为 `771edb105fa4bee4a2d4a63defc319809d86cfcdc1e21504f135393cff2621a2`。主控核实选期、原始时间文本和共享工具查询。CEv1 尚缺本项工作单元。

独立 Codex 6.3 Astra max 冷复评。私有归档的三项组合回归共 3 个顶层、14 个子例通过，零跳过。独立 `TestR2StoredAllNativeToolAtWholeSecond` 沿用已有 Antigravity 同秒记录及原生工具格式，正常扫描入库并核对实际命令输出。R1 通过，组合 R2 失败。作者定向 38 项、竞态 18 项通过。取得反例后停止扩验，未证明用户历史出现过该组合。

### 后续安排

修复：codex-guardian-evidence / report-snapshot / CGE-RS-R2-F1

## Round 3 — 2026-12-12

### 📋 默认命令与投影报告的同秒窗口

📊 综合评分 9/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**CGE-RS-R2-F1 · P2 · closed**。CGE-RS-R1-F1 保持关闭。

### 🟢 已核实的行为

默认入口的最早事件和两条路径的最早已分类信号先用索引确定最早一秒，再按完整时间精度排序，返回原始时间值。信号查询两步均排除待分类记录。投影入口按最早发生选期，包括仅贡献警告的发生。活动事件与工具、工作流查询使用相同的半开时间边界。

正常扫描写入整秒和后一纳秒的两条原生记录。工具分别关联到其中一条，交叉核对默认与投影入口、全部期间与完整日期，共八组。每组均有两笔事件、输入 30、一次模型工具调用，实际文本显示 `Read 1 call`。全部期间从整秒开始，无期间汇总仍有两笔事件和输入 30。

以后一个时刻为切点，两个窗口各包含一笔，输入分别为 20 和 10。工具在后一笔时，两个窗口的模型、信号及工作流调用分别为 0 和 1。批量及单次活动读取一致。SQLite 查询计划确认最早时间查询保留索引定位和范围查找。

投影报告在同一核心库读事务内确定窗口、读取用量、信号、工作流和来源覆盖。索引窗口或代际变化时重读完整报告，事务成功结束后统一输出。默认入口仍使用原账本的独立读取方式，第 10 项负责统一切换。

### 📝 证据与边界

基线 `6d804191871f62938bd58ccd0a87c9c62bccb293`，12 文件树 `65e8ca641590eb740d68c09a49fbb3c713c8f64a`，八位对象缩写二进制差异 SHA-256 为 `94c812264f18edd77d99cb3df91846d35abbca59fcf866e18ee13a65f4cfe7c0`。相对 R2 仅修改两份查询实现及对应测试。主控核对文件、查询和双入口断言，排除 R9。CEv1 五项通过。

两轮候选在同秒窗口的一致性上仍有遗漏，修订由 Codex 6.3 Astra max 提升至 ultra。OpenCode 使用独立上下文复评，派发 GPT-6.3 Astra max，核对精确候选及执行依据。作者在隔离归档使用离线 vendor 和 `scripts/run-go-test.sh`。普通定向 42 个顶层共 90 项，竞态 20 个顶层共 58 项，含未变存储包的已有结果，零跳过。CLI 构建、三包 vet、格式、差异空白和严格回放通过。

同秒记录有现有 Antigravity 格式及正常扫描入口依据，未认定用户现场发生该组合。受控双连接提交验证快照契约，未测自然并发频率。未执行全套、生产账本切换或桌面缓存验收。

## Round 4 — 2026-12-12

### 📋 端到端契约中的起始秒工具调用

📊 综合评分 8/10

✅ CI 复核未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**CGE-RS-R4-F1 · P2 · open**。[PR #138 的 Go 检查](https://github.com/kitdine/agent-deck/actions/runs/49027376542/job/150803218366)在 `TestIsolatedEndToEndFlow` 比较 `usage.stats` 时失败。现有样本将 `data.models[0].activity.tools` 记录为空数组。修正时间筛选后，该数组包含一个已有的工具计数对象，字段为 `name` 和 `calls`。

原夹具通过真实扫描写入一次发生在 UTC 2026 年 7 月 14 日零时后 0.5 秒的 MCP 工具调用 `explore`。查询包含当日，父提交按时间字符串比较时漏掉了该调用。两次查询分别为普通统计与按 `phase7` 筛选的统计，后者覆盖前者的契约采样。两次都应保留一次工具调用，活动从零时后 0.5 秒开始，在零时后 1 秒结束。

💡 保留当前时间比较、原有日期和筛选条件，按生成流程刷新唯一变化的工具数组元素形状。分别断言两次查询的工具名称、次数和活动时间。保持全部命令契约比较和隐私断言。

### 🟢 已核实的行为

两份数据库均有同一条状态为 `started` 的工具记录。每次统计仍有一笔事件、12 个 token 和一个会话，完成与失败工具数均为零。82 个命令契约和叶命令清单中未发现其他形状差异。没有新增公开字段。

### 📝 证据与边界

失败头 `7ea3d3fc0132313654b162c6d585779f91793591`，父提交 `6d804191871f62938bd58ccd0a87c9c62bccb293`。独立 OpenCode 诊断使用 Go 1.27.4、darwin/amd64、私有归档及离线 vendor，在两个提交分别执行 `scripts/run-go-test.sh ./cmd/agentdeck -run '^TestIsolatedEndToEndFlow$'`。父提交通过，失败头原样运行和仅观察字段的运行均在同一契约处失败。主控核对作业日志、原夹具和金标。汇总任务 `verify` 因 Go 检查失败及竞态任务跳过而失败。

原提交的定向证据仍适用于已测范围，没有覆盖本次端到端样本差异。更新主线至 `e7cff5ae` 后，16 笔补丁逐一核对一致，修订基线为 `476de2990cf0a359a923e4b109feb944da25afd3`。本轮仅核对仓库现有隔离输入，未使用用户数据。

### 后续安排

修复：codex-guardian-evidence / report-snapshot / CGE-RS-R4-F1

## Round 5 — 2026-12-12

### 📋 工具数组样本和实际调用断言

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**CGE-RS-R4-F1 · P2 · closed**。两个同秒窗口问题保持关闭。

### 🟢 已核实的行为

保留原始扫描输入、日期范围和 Provider 筛选。普通统计及 `--provider phase7` 各自核对一笔事件、12 个 token、一个会话和正确的模型。两次活动均从 UTC 零时后 0.5 秒到零时后 1 秒，只有一次 `explore` 调用，完成数与失败数均为零。筛选结果也纳入隐私检查。

82 个命令契约和 81 个叶命令中，只有 `usage.stats.success_schema.data.models[0].activity.tools` 从空数组变为包含已有 `calls` 数字和 `name` 字符串的对象数组。完整契约比较保留。没有修改生产代码。

### 📝 证据与边界

基线 `476de2990cf0a359a923e4b109feb944da25afd3`，两文件树 `44ac20961cb588a77a1a56bace5aecd198a59cca`，八位对象缩写二进制差异 SHA-256 为 `5742226948858ef29b969532525f195d6016dffd2062ca8bab0ed2abb9b925e6`。独立 Codex 6.3 Astra xhigh 冷复评核对原始输入、断言和全部样本差异。主控核对两文件和主线交集，CEv1 五项通过。

作者在隔离归档复现失败后执行 `UPDATE_AGENTDECK_GOLDEN=1 scripts/run-go-test.sh ./cmd/agentdeck -run '^TestIsolatedEndToEndFlow$'`。清除更新变量后执行 `scripts/run-go-test.sh ./cmd/agentdeck -run '^Test(IsolatedEndToEndFlow|GUIJSONContractFixture)$'`，两项均通过，零跳过。定向 vet、格式、差异及空白检查通过。

变基前后 16 笔提交的累计正向差异 SHA-256 均为 `024627c44d09312adae2cad05d6507606afb15fcac34781c6c016b4bd199feb8`，逆向均为 `b5417951bdad2f16d790da77db18d12bf9b5d77d82f08782832e74c26708d5ec`。#141 仅影响 Widget CI 脚本与测试。#142 的可选会话备份路径没有被本例调用。原报告实现、窗口及快照证据在对应范围内继续适用。检查排除第 9 项及 R9，未代替新提交的远端 CI 或最终组合验收。
