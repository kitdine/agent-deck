---
status: historical
created: 2026-12-29
retired: 2026-12-29
---

# 缺陷：其他程序执行 Claude 设置里的用量钩子时，AgentDeck 记成 Claude 会话事件

v0.11.0，Lane A，Beads `ad-bug-usage-hook-runs-under-non-claude-hosts`。基线为 `874a996397c062f744e17350b24e0d27d6cc1840`。

## 现象

`agentdeck usage hook setup` 写进 Claude 用户设置的事件命令是 `agentdeck usage hook event claude`。读取这份设置的其他程序也会执行它：2026-12-29 的进程采样看到 Cursor Agent SDK 在会话开始和结束各执行一次。

在临时 HOME 与状态根里，用修复前的代码投递带 Cursor 标记的合成事件，结果如下。载荷按公开文档构造，不是抓取的真实载荷。

| 事件 | 新增观察 | 新增路由 | 额度投影修订 | 派生快照 |
| --- | --- | --- | --- | --- |
| SessionEnd，只有会话标识和事件名 | 1 | 0 | +1 | 标脏 |
| ConfigChange，指向受管的 Claude 设置文件 | 1 | 0 | +1 | 标脏 |
| SessionStart，transcript 在 Claude 目录下 | 1 | 1 | +1 | 标脏 |

三类事件还会在状态根不存在时创建它，在核心库版本过新时写入 `hook-refusals.json`。Cursor 自己的 transcript 不在 Claude 目录下，这样的 SessionStart 原本就会被路径检查丢弃。

## 根因

`runUsageHookEvent` 只凭命令行参数认定客户端，没有检查是谁执行了命令。后面的检查只看载荷：SessionEnd 只要求会话标识和事件名，ConfigChange 只要求来源和设置文件路径，未知字段被忽略。其他程序的合法形状事件因此全部通过，并以 `client=claude` 写入。

`usage hook event codex` 的结构相同，但它只接受 transcript 已存在于 Codex 会话目录的 SessionStart，暴露面小得多。

## 修复边界

- `internal/usagehook/host.go` 新增 `AdmitsHost`，环境读取由参数传入。它按调用带有的标记判定，不能证明实际是哪个程序在调用。`runUsageHookEvent` 读完有界输入后立即调用它，早于载荷解析、锁等待、旧状态升级和开库。
- 两个客户端都拒绝带 Cursor 标记的调用：环境变量 `CURSOR_VERSION` 或 `CURSOR_PROJECT_DIR` 非空，或事件 JSON 顶层有 `cursor_version`，不论取值。这一步在前，因为从 Claude Code 终端启动的 Cursor 会继承 `CLAUDECODE=1`。
- Claude 事件还要求 `CLAUDECODE` 等于 `1`。Codex 没有公开的对应变量，不加正向要求。
- 拒绝时退出码为 0，没有输出，不打开、创建或升级状态，也不写 `hook-refusals.json`。
- 写进客户端设置的命令串不变，设置的生成、匹配、状态检查和 doctor 没有改动，已安装的钩子不需要重新 `setup`。
- CLI 设计第 57 版和 CLI 手册补充了这条准入规则和下面两个边界。

`CLAUDECODE` 的依据是 Claude Code 官方文档的环境变量页（`https://code.claude.com/docs/en/env-vars`，2026-12-29 核对）：Claude Code 在它派生的子进程里设置该变量为 `1`，并明确列出 hook 命令。两个 `CURSOR_*` 变量和 `cursor_version` 字段的依据是 Cursor 的 hooks 文档（`https://cursor.com/docs/hooks`，同日核对），两个变量都标为始终提供。

标记判定的两个边界：

- 真实的 Claude Hook 如果缺少 `CLAUDECODE=1`，事件会被静默丢弃，不产生 Hook 归属边界。归属沿用既有回退：exact run、已记录的有效路由或 session-start provider timeline，都没有覆盖时为未归属。常规文件扫描仍会读取用量。
- 继承了 `CLAUDECODE=1` 且没有 Cursor 标记的子进程可以通过。

不在范围内：

- 没有清理真实状态里可能已有的错误观察行，也没有读取真实状态确认数量。按代码推断，留下的主要是 provider 为空的 SessionEnd 观察。最近观测 provider 的查询和清空额度采样的触发器都只看非空 provider，所以这些行不影响归属门禁；它们当时只多触发了一次投影修订和快照重建。真实的 Claude 空会话也可能只有 SessionEnd 观察，不能凭形状删除。
- 状态栏命令 `quota capture` 没有改动，它另有状态库、用户同意和载荷字段的检查。

## 验证

全部使用临时 HOME、TMPDIR、XDG 目录和状态根，事件是合成的。

| 检查 | 结果 |
| --- | --- |
| `internal/usagehook` 整包，普通与 `-race` 各一次 | 通过 |
| `cmd/agentdeck` 中事件命令、设置重载、拒绝记录、旧状态升级和 doctor 金标的定向用例 | 通过 |
| `internal/doctor` 中受管命令归属、拒绝记录和诊断词表的定向用例 | 通过 |
| 去掉 `CLAUDECODE` 并设置两个 `CURSOR_*` 变量后，重跑事件命令的定向用例 | 通过，结果不依赖运行测试的宿主 |
| 带 `agentdeck_acceptance` 标签的两个钩子用例 | 通过 |
| 带 Cursor 标记或缺少 `CLAUDECODE` 的合法事件投递到可升级的旧状态 | 两个数据库的版本与文件内容、状态目录的文件列表都不变；不带标记的同一事件会升级旧状态 |
| 上述宿主、边界与旧状态升级用例的 `-race` | 通过 |
| 11 个变异，覆盖每条规则、检查顺序和判定位置 | 全部有具体用例失败，没有编译失败 |
| 撤掉生产修复，保留 `cmd/agentdeck` 的测试 | `TestUsageHookEventIgnoresOtherHosts` 的 28 个子用例和 `TestUsageHookEventFromOtherHostsLeavesOldState` 的 7 个拒绝子用例全部失败；正向用例 `TestUsageHookEventStoresEventsOfItsClient` 仍通过，说明对应客户端的行为没有变化 |
| `go vet` 相关包，含带标签的构建 | 无输出 |

没有在真实的 Claude Code 各入口上逐一确认 `CLAUDECODE`，也没有用真实 Cursor 会话复测。没有运行全仓测试。

## Review — Round 1

2026-12-29。独立冷评审，只读；Codex `gpt-6.2-sol`，high 档。作者为 Claude `claude-opus-5-6`，high 档。分支 `t3/usage-hook-host-admission`，HEAD `874a996397c062f744e17350b24e0d27d6cc1840`，开始与结束范围指纹均为 `fcbe722006438fb1fe2883f2c73e196773e3bc5b`（13 条路径相对 HEAD 的差异字节的 Git blob 哈希，在索引副本上计算）。

📊 综合评分：90/100

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 逐项判断

1. **状态访问前拒绝：实现正确，保护不足。** 事件命令读完至多 64 KiB 输入后即判定宿主，拒绝时直接返回。HOME 解析、所有权等待、旧状态升级、开库和拒绝记录都在它之后。测试对这个顺序的保护有缺口，见 UHA-R3-F1。
2. **边界输入：实现符合约定。** 顶层 `cursor_version` 按键是否存在判断，嵌套键与字符串值不算标记；`CURSOR_*` 空串等同未设置；`CLAUDECODE` 只接受字面值 `1`。用例只覆盖了字符串形式的 JSON 标记。
3. **原缺陷可检出：通过。** 撤掉生产修复后，28 个拒绝子用例全部失败，4 个正向子用例仍通过，没有编译失败。
4. **不依赖测试宿主：通过。** 外部环境分别为无标记、`CLAUDECODE=1`、`CLAUDECODE=1` 加 `CURSOR_VERSION` 时，同一组定向用例都是 116 条通过、0 条跳过。
5. **既有测试的修改：通过。** 6 个既有测试文件的改动都只是为调用补上宿主环境，没有删改断言，没有全局默认。
6. **设置与诊断：通过。** 命令生成、所有权匹配、setup、status、remove 和 doctor 没有改动。

### 发现

- **UHA-R3-F1 · P2 · 阻断。** `cmd/agentdeck/hook_host_test.go` 的拒绝用例。把宿主守卫移到旧状态升级之后、普通开库之前，现有用例仍全部通过：夹具里没有可升级的旧状态，观察不到版本探查和迁移。用户有可升级的旧状态时，这样的退化会让被拒的事件先升级数据库。当前生产顺序正确，缺的是回归保护。修法：用真实的旧版本夹具投递带标记的合法事件，断言版本与文件内容不变。处置：Round 2 修复。
- **UHA-R3-F2 · P3 · 阻断。** `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 与本记录。文档把准入写成确认了实际运行的程序，实现只按标记判定；也没有把「真实 Claude Hook 缺少 `CLAUDECODE=1` 时事件被静默丢弃」与本次新增的要求直接关联。修法：按标记判定描述，写明检查时机和缺标记时的归属回退。处置：Round 2 修复。
- **未单列的边界缺口。** 只认字符串形式 `cursor_version` 的变异存活。公开文档里该字段是字符串，评审未把它列为缺陷。处置：主控要求在 Round 2 一并补上用例。

### 评审者的验证

| 检查 | 结果 |
| --- | --- |
| `internal/usagehook` 普通整包 | 109 条通过 |
| `cmd/agentdeck` 与 `internal/doctor` 的定向用例，三种外部宿主环境各一次 | 各 116 条通过，0 条跳过 |
| 旧状态矩阵里的钩子子项 | 11 条通过 |
| 撤掉生产修复 | 28 个拒绝子用例失败 |
| 5 个变异：拒绝时返回错误、写 stderr、写 stdout、两个环境标记由「或」改「且」、ConfigChange 跳过守卫 | 全部有具体用例失败，没有编译失败 |
| 2 个变异：守卫移到升级之后、只认字符串标记 | 存活，分别对应 UHA-R3-F1 与边界缺口 |

### 范围限制

没有运行真实的 Claude、Cursor、Codex 客户端，没有读取真实状态。没有运行全仓、`-race` 和带标签的原生验收。

## Review — Round 2

2026-12-29。增量复评，只读；Codex `gpt-6.2-sol`，high 档，与 Round 1 同一评审线程。修复作者为 Claude `claude-opus-5-6`，high 档。HEAD `874a996397c062f744e17350b24e0d27d6cc1840`，开始与结束范围指纹均为 `81d9fa38f9bfc2413abb3bc8360a2a3ee34cc808`（13 条路径，+441/−6）。评审者重建了 Round 1 的指纹并逐文件比对：增量只有两个测试文件和三份文档，`main.go`、`host.go` 与其余既有测试文件逐字节相同。

📊 综合评分：98/100

Verdict: PASS

Completion gate: VERIFIED

候选原样提交为 `1351f8b3` 与 `9bbfc1e8`，PR #168 在 `9bbfc1e8` 上的 18 项检查全部通过，其中包含全量 Go 套件与原生 App 测试。

### 逐项处置

1. **UHA-R3-F1：关闭。** 新用例 `TestUsageHookEventFromOtherHostsLeavesOldState` 给每个子用例一份独立的可升级旧状态。7 个拒绝子用例比较两个数据库主文件的 SHA-256、三项 schema 版本和状态根的目录项；新增 `hook-refusals.json` 会让目录项断言失败。对应客户端投递同一事件的 2 个正向对照断言旧状态确实升级，排除夹具不可升级造成的假通过。
2. **Codex 用例选型：确认。** Codex 的旧状态用例用 `SessionStart`。解析器只接受 Codex 的 `SessionStart`，`SessionEnd` 在解析处返回，到不了升级，所以这是 Codex 唯一能触发升级的事件类型。
3. **边界缺口：关闭。** `TestAdmitsHost` 新增顶层 `cursor_version` 为 null、数字、布尔、对象、数组的拒绝用例，并保留空字符串拒绝、嵌套键与字符串值通过。
4. **UHA-R3-F2：关闭。** 三份文档都按环境与载荷标记描述，写明读完有界输入后、接触状态前检查；写明真实 Claude Hook 缺少 `CLAUDECODE=1` 时的归属回退，以及继承该标记且无 Cursor 标记的进程可以通过。CLI 设计仍为第 57 版，只改写了该版本行。
5. **范围：通过。** 没有改动生产代码与既有断言。

### 发现

无。

### 评审者的验证

| 检查 | 结果 |
| --- | --- |
| `internal/usagehook` 普通整包 | 115 条通过 |
| `cmd/agentdeck` 中 `TestUsageHookEvent.*` 与 `TestHookEvent.*` | 82 条通过 |
| 变异：守卫移到升级之后，补丁与 Round 1 相同 | 7 个拒绝子用例失败，日志显示版本由 `[42 1 1]` 变为 `[44 2 2]` |
| 变异：只认字符串标记，补丁与 Round 1 相同 | 5 种非字符串取值的用例失败 |
| 变异：拒绝分支写入拒绝记录 | 7 个拒绝子用例因目录多出 `hook-refusals.json` 失败 |
| `scripts/check-docs.py` | 唯一诊断是本记录当时还没有评审轮次 |

三个变异都没有编译失败。

### 范围限制

没有运行真实客户端、全仓、`-race` 和带标签的原生验收。新回归比较数据库主文件摘要、目录项和版本，没有单独比较 WAL 与 SHM 的内容。「拒绝发生在任何状态访问之前」由未改动的源码顺序确认，没有做文件访问跟踪。
