---
status: active
created: 2026-12-16
---

# 缺陷：macOS race 检查拖长 CI 与发版预检

## 现象

CI 的两个 macOS race 作业各用约 97–106 分钟。一次发版预检的
`Run technical preflight` 步骤耗时 179 分 27 秒，同次桌面作业耗时
27 分 1 秒。[发版预检运行](https://github.com/kitdine/agent-deck/actions/runs/48152454947)

## 根因

CI 以整包为单位调度 race，Go 普通检查结束后才启动两个 macOS 分片。
大包集中在单片内，拉长最长分片的耗时。发版预检在同一台 runner 上
串行运行全部 race 和其余 L4 检查。

## 修复边界

CI 跑八个 Linux race 分片，独立于 macOS 普通 Go 作业。macOS 作业
保留普通全量 Go 测试，以及按文件约定自动选中的 Darwin PTY 测试和两项
LaunchServices race 测试。全量发版 race 在 arm64 macOS 26 上跑三片。
各分片验证同一目标 SHA。两个预检作业和三片 race 都通过后，才构建并上传
候选和原格式的证据清单。本地 `make test-race`、`make verify`、
`make release-verify` 继续运行全量 race。所有依赖保留 race 插桩。

Linux 分片要求整个 Go 模块能在 Linux 编译并通过测试。为此补齐独占改名、
扩展属性、文件变更时间和性能计量的 Linux 实现，把依赖 Darwin 系统行为的
测试移到 Darwin 专用文件。锁归属判断和项目挂载判断在 Linux 上保持原有的
保守行为，macOS 生产行为不变。Linux 命令行程序的发行另由
`ad-linux-cli-support` 跟踪。

公共清单作业用目标平台的 `go test -list` 枚举顶层用例。大包按测试名
哈希排序、轮转拆组，再按已测包权重将较重的组优先分配给负载最低的分片。
小包整包调度。发版预检不扣除 PTY 或 LaunchServices 用例。CI 单独核验
Mac 保留项，Linux 清单只扣除也能在 Linux 编译的两项保留用例。

每片按包成批运行，避免为每个测试单独启动 Go 进程。包级 `TestMain`
仍随该包的枚举或执行进程运行。示例和模糊测试的种子计入清单，基准测试
不计入。Linux 与发版分片每台 runner 使用两个进程，Go 仍以 `-p 1`
执行。并发批次结束后，telemetry 和 doctor 逐个独占运行。Mac 的
专用 race 步骤保持串行。每个进程单独写入结果日志，只有退出成功且
顶层测试的启动、终态和包结果全部对账成功时才写分片成功输出。
测试显式跳过也必须有启动和终态。

独立实测在合计 3 核下运行 8 包、23 项测试，1、2、3 个进程分别用
716、385、243 秒。前两档均通过，第三档出现 telemetry 的 5 秒
时间窗口失败，因此选择 2 个进程，并将有短期截止时间或本机系统调用
的两个包放到串行阶段。工作流保留 Go 自身的默认 `GOMAXPROCS`。

失败时先记录包名。并发批次与串行尾段都结束后，按批次依次从临时 JSON
日志还原完整输出，并在 Actions 控制台折叠显示。输出原文时使用随机令牌
暂时停用工作流命令解析，恢复解析后闭合折叠组。在命令暂停期间列出
失败测试、未完成测试和失败包，随后报告各包耗时及最慢的十个已完成
顶层测试。通过的批次只报告计时。临时日志随脚本
退出清理，回放与计时失败不改变原始测试结果。

## 验证

本机分别用 Darwin 和 `GOOS=linux` 枚举出 32 个包。真实 Darwin race
清单有 30 个含用例的包、3,102 个顶层用例。发版三片规划通过并集和
互斥校验。两路并行加串行批次的模型估算分别为 31.9、34.0 和 32.8 分钟；
用 Darwin 测试名近似 Linux 清单时，八片约 11.4–15.3 分钟。Mac 专用
清单选出 28 项 PTY 和 2 项
LaunchServices 测试。平台改动合入后，Linux 有 3,045 个顶层用例，扣除
两项 Mac 保留用例后为 3,043 个，线上清单作业的八片数量与本地计划逐片一致。

`make check-ci-docs-tools` 通过 138 项 CI 工具测试和 93 项 Hook 测试。
发版预检工作流与清单契约检查及 Go 测试包装器检查通过。以机内并发 2 实跑
`tools/genprices` 和 `internal/buildinfo` 的五项 race 用例并完成对账。
漏跑、重复启动、空匹配和真实 Go 编译失败均被拒绝。

真实诊断夹具验证了 race 报告在 160 行尾部输出后仍保留双方访问栈和源码
行号，也覆盖 panic、超时的栈以及编译错误。并发批次中一个失败时，
其余结果和耗时仍会记录，串行包在并发批次结束后独占执行，整片仍失败。
上一轮 22 项变异均触发断言失败。跳过技术预检、预检作业容错、重命名
清单步骤及重命名分片作业四项评审变异均被捕获。

本轮真实 Go 夹具将控制台折叠块逐行与原始 JSON 的 `Output` 比较。
普通断言、子测试、race、panic、超时、编译错误和包级退出都使用同一条
回放路径。同包已有断言失败再发生异常退出时，退出原因仍可见；夹在两段
各 250 行噪声之间的断言也保留。两个失败批次的完整输出在串行尾段结束后
才依次出现。回放或计时抛出异常时，调用方仍收到原始失败。

| 真实 Go 失败夹具 | 可见证据 |
| --- | --- |
| 普通断言，后续 120 项通过 | `TestAFirst` 名称和断言文本 |
| 子测试断言 | `TestNested/child` 名称和自己的断言文本 |
| race 后输出 160 行 | 双方访问栈、源码行号、结束分隔线 |
| race 后再出现普通断言 | race 报告、`TestLastAssert` 断言及全局尾部 |
| panic 和测试超时 | 各自的错误文本和 goroutine 栈 |
| 编译错误 | 失败文件、行号和未定义符号 |
| 测试清单编译失败 | 清单折叠组中的文件、行号和未定义符号 |
| 测试进程被信号终止 | 终止前的输出、信号原因和测试名 |
| Go 测试成功但对账失败 | 该批次的原始输出及对账失败原因 |
| `TestMain` 非零退出，含同包已有失败的情形 | 具体包名和包级诊断 |
| 同包断言失败后下一用例急退 | 先前断言、未完成用例名及其退出原因 |
| 普通断言夹在两段各 250 行噪声之间 | 中间断言和两侧的全部输出 |

本机对 usage 和 cmd/agentdeck 各六个 race 测试采样。此前带行前缀的
输出分别约 0.9 KB 与 0.8 KB，按各包约三分之一的较大批次比例外推约
25 KB 与 30 KB。这是普通测试输出的采样估算。成功用例的输出不回放。

此前回放改造的九项变异均触发断言失败，覆盖截断输出、移除当轮的行前缀、提前回放、
漏掉第二个失败批次、遗漏未完成用例、提前打印计时、诊断异常覆盖原错、
改写退出码，以及回放成功批次。

命令隔离用例覆盖现代 `::error::`、旧式 `##[endgroup]`、原文无结尾换行
和写入中途抛异常。恢复令牌始终独占一行，且在关闭折叠组前输出。
本轮九项变异均触发断言失败，覆盖暂停命令、随机令牌、恢复前换行、
异常恢复、原文回放、摘要隔离，以及三种新增真实失败路径。

## Review — Round 1 — 2026-12-16

- Verdict: FAIL
- Score: 8 / 10
- Completion gate: NOT_VERIFIED
- Reviewer: 独立冷会话，Codex gpt-6.3-astra，与作者模型不同
- Scope: 分片规划、对账、失败诊断、发版预检门禁

### 发现与处置

- **B1-F1 · P2**：race 报告的访问栈会在日志中丢失。B1-F1 closed: 失败批次
  改为回放完整输出。
- **B1-F2 · P3**：跳过技术预检时契约测试仍通过。B1-F2 closed: 契约检查已拒绝该变异。
- **B1-F3 · P3**：步骤 ID 与作业名的衔接没有断言。B1-F3 closed: 已补断言。

## Review — Round 2 — 2026-12-16

- Verdict: FAIL
- Score: 7.5 / 10
- Completion gate: NOT_VERIFIED
- Reviewer: 独立冷会话，Claude Sonnet 5.5，与作者使用不同 harness
- Scope: 首轮发现的修复与回归

### 发现与处置

首轮三项均已关闭。

- **B2-F1 · P2**：普通断言失败时日志看不到失败用例。B2-F1 closed: 失败批次完整回放。
- **B2-F2 · P3**：每台两个进程的设定没有测试锁定。B2-F2 closed: 契约检查锁定为 2。
- **B2-F3 · P3**：测试仍使用四个发版分片。B2-F3 closed: 已改为三片。
- **B2-F4 · P3**：旧记录仍写两个 race 分片。B2-F4 closed: 已更正。

## Review — Round 3 — 2026-12-16

- Verdict: FAIL
- Score: 8 / 10
- Completion gate: NOT_VERIFIED
- Reviewer: 独立冷会话，Codex gpt-6.3-astra
- Scope: 第二轮修复差异

### 发现与处置

第二轮四项均已关闭。

- **B3-F1 · P2**：同包先有断言失败再异常退出时，退出原因丢失。B3-F1 closed:
  取消筛选与截断，全部批次结束后统一打印失败批次的完整输出。
- **B3-F2 · P2**：夹在大量输出中间的断言被截断。B3-F2 closed: 同上。

## Review — Round 4 — 2026-12-16

- Verdict: FAIL
- Score: 9 / 10
- Completion gate: NOT_VERIFIED
- Reviewer: 独立冷会话，Codex gpt-6.3-astra
- Scope: 失败输出统一回放

### 发现与处置

第三轮两项均已关闭，各失败方式的回放与原始日志逐行一致。

- **B4-F1 · P2**：测试输出中的旧式 `##[...]` 命令仍会被 Actions 解析。
  B4-F1 closed: 回放期间用随机令牌暂停命令解析。

## Review — Round 5 — 2026-12-16

- Verdict: FAIL
- Score: 7 / 10
- Completion gate: NOT_VERIFIED
- Reviewer: 独立冷会话，Codex gpt-6.3-astra，与作者模型不同
- Scope: Go 模块的 Linux 平台代码与测试拆分

### 发现与处置

macOS 生产行为不变，改动前后的 Darwin 用例名一致。

- **B5-F1 · P1**：Linux 项目挂载判断漏掉部分网络挂载。B5-F1 closed: 撤回该实现，
  恢复基线的保守行为。
- **B5-F2 · P1**：Linux 锁回收跨 PID 命名空间时可能误判持有者已退出。B5-F2 closed:
  撤回该实现，争用时返回 `lock_owner_unknown`，不回收锁。
- **B5-F3 · P2**：一个用量信号测试在 macOS 上被削弱。B5-F3 closed: 预填夹具仅在
  Linux 使用，macOS 恢复原调用链；强制机器标识不可用时该测试会失败。

## Review — Round 6 — 2026-12-16

- Verdict: FAIL
- Score: 8 / 10
- Completion gate: NOT_VERIFIED
- Reviewer: 独立冷会话，Codex gpt-6.3-astra，未参与前五轮
- Reviewed state: `167afd26706a4ebfc018645d3e65f20a94c44ee1`，基线 `bb438fd6`
- Scope: CI 复用判断、race 分片与 Linux 平台代码的组合，以及第四、五轮修复
- Method: 对照 runner 源码核对命令隔离，用目标平台源文件重建分片清单并与线上
  清单作业比对，运行定向测试，只读核对线上作业名

### 发现与处置

第四、五轮发现均已关闭。命令隔离、Darwin 行为、分片清单、必需作业名与复用判断
均通过，没有新的代码发现。

- **B6-F1 · P2**：本记录缺少评审结论，文档检查失败。B6-F1 closed: 已补齐各轮记录。

## Review — Round 7 — 2026-12-16

- Verdict: PASS
- Score: 9 / 10
- Completion gate: NOT_VERIFIED（提交后按该提交记录证据）
- Reviewer: 主控，只核对 B6-F1 的关闭
- Scope: 本记录的评审轮次；代码与第六轮评审提交一致
- Method: 以 `bb438fd6` 为基线运行文档范围检查

### 结论

B6-F1 已关闭，各轮发现均有处置。Linux 分片的线上耗时与首次全部通过，由合并前的
PR 检查核实。
