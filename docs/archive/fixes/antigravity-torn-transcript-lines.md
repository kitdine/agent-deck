---
status: historical
created: 2026-12-06
retired: 2026-12-06
---

# 缺陷：Antigravity 转录中一行残片让整份转录不可读

Beads：`ad-bug-antigravity-torn-transcript-lines`。CEv1 Task：`fix:antigravity-torn-transcript-lines`。
用户在 2026-12-06 选定「跳过残片，保留其余记录」并指示随 v0.9.0-rc.2 交付。

## 现象

实机有两份 Antigravity 转录每一轮扫描都报告 `source_unreadable`，扫描结果始终是不完整。
两份文件分别在 6 月 26 日和 7 月 9 日之后没有再变化。其中一份含 945 条 `PLANNER_RESPONSE`，
另一份含 11 条，全部没有入账，对应的两个会话也没有登记。

## 根因

两份主日志共有 3 行不是合法 JSON。每一行都以某条记录的中段开头，以完整的记录结尾收束，
对应的步骤号在序列中缺失，是 Antigravity 写入时丢了开头的记录。
`readAntigravityLog` 遇到非空且不是合法 JSON 的完整行就返回 `errAntigravityTranscript`，
于是整份转录被拒收。合法 JSON 但类型不认识的行原本就会跳过。

发现阶段只要主日志能打开就选定它，读取失败后不会回退到 `transcript_full.jsonl`。
回退也不能解决问题：较大的那份主日志有 1,871 步不在备用日志里。

## 修复边界

- 完整但不是合法 JSON 的行被跳过，它承载的内容不计入，前后的记录照常处理。
  游标与前缀摘要照常越过这一行，所以追加读取不受影响。
- 每次读取跳过的行数计入 `usage scan` 已有的 `malformed` 计数。它不产生警告，不影响扫描是否完整。
  来源未变化的后续轮次不重新读取，计数为零。
- 完整读取一份日志时，含有这样的行且没有任何可识别的记录，日志仍然不可读，避免把任意文本文件当成转录。
  追加读取不重新判断已入账的前缀，所以只追加了残片的日志继续被接受。
- 超过单条记录上限的行仍然让整份日志不可读，这一点没有改变。
- 备用日志的选择规则不变；备用日志整份不可识别时仍然拒收。
- 契约 `docs/specs/cli-design.md` 增加对应条款，版本 44。

## 验证

- RED：恢复原先的拒收后，`TestAntigravityTornRecordKeepsCompleteRecords` 与
  `TestAntigravityUsageKeepsStepsAroundATornLine` 都失败。
- 变异：让「含残片且无可识别记录」的判定失效后，前一个用例失败，输出
  `a file with no recognized record was accepted`。去掉 `malformed` 计数后，后一个用例失败，输出
  `turns = "2,4", malformed = 0, want 2,4 and 1`。
- `scripts/run-go-test.sh ./internal/ingest ./internal/usage ./internal/session -count=1` 通过。
- 真实规模：在只读沙箱中对 5.6G 核心库与 5.8G 会话库的隔离克隆运行最终构建。
  修复前连续三轮都是 `Scan partial` 与 `source_unreadable`。修复后 `usage scan` 报告
  `malformed` 为 3，随后两轮 `scan` 都是 `Scan complete`。
  12 月 6 日之前的 Antigravity 事件从 8,773 条增至 9,729 条，增加的 956 条正是两份转录的
  945 条与 11 条，两个会话均已登记。Codex 142,893 条与 Claude 35,154 条事件的条数和
  输入、输出 token 合计在修复前后相同。
- 这两份转录由较早版本的 Antigravity 写出，`PLANNER_RESPONSE` 记录没有模型与 token 字段，
  所以入账的 956 条事件 token 合计为零，不改变用量金额。修复的效果是会话得以登记、扫描结果恢复完整。

## 未解决

- 被跳过的行如果承载模型调用，其用量不计入。实机的 3 行里无法判断原记录的类型。
- 被跳过的记录会让工作信号的归属偏移一步：丢失的是 `PLANNER_RESPONSE` 时，
  它之前那条用户输入的分类会记到下一步；丢失的是 `USER_INPUT` 时，下一步没有分类。
  token 数与事件键按步骤号记录，不受影响。
- 跳过的行只在读取它的那一轮 `usage scan` 输出里计数，桌面界面没有对应提示。

## source_changed 的来源

修复前的一次复验中，第二轮扫描报告的是 `source_changed` 而不是 `source_unreadable`。
这不是缺陷。那两轮扫描在 08:06 至 08:08 运行，同一时段有一个 Antigravity CLI 会话在运行
（08:03 启动，其会话库与 `conversation_summaries.db` 最后写入于 08:11），
扫描在读取期间观察到摘要库变化，按既有契约放弃本轮并在下一轮重试。
Antigravity 停止写入后，用同一构建在新的克隆上连续扫描三轮，只报告 `source_unreadable`，
没有再出现 `source_changed`。

## Review — Round 1

- Reviewed state: HEAD `9a3c8bca75122ce226b95375b0e371f3d3cb9628`，
  `git diff 9a3c8bca -- internal docs/specs | shasum -a 256` 为
  `415d5cd6c3b6eb91d26eba329ce51b4236d6f50e4fac7ba965ed243a6f14cacd`。
- Reviewer: Claude Code 冷上下文子代理，与作者不同会话。Method: 只读代码评审加定向测试。
  Scope: `internal/ingest/antigravity.go` 及其测试、契约条款与本记录。
- Verdict: FAIL
- Completion gate: NOT_VERIFIED

评审者未发现重复计数、跳过行之后丢记录、游标或前缀错误，也未发现追加续读被破坏。

- R1-F1，应修，`internal/ingest/antigravity.go`：「没有可识别记录就拒收」的判定只在完整读取时成立，
  追加读取以已入账的前缀为准，而契约写成了无条件。R1-F1 closed：契约与本记录改为「完整读取时」，
  并用测试固定只追加残片的情形。
- R1-F2，应修，`internal/ingest/antigravity_test.go`：缺少只追加残片、首行即残片、
  副本或备用日志含残片、以及 usage 层的用例。R1-F2 closed：补充前两种与 usage 层用例。
  副本与备用日志的情形未加用例，Round 2 评审者判定可以接受，理由是三条读取路径共用同一函数。
- R1-F3，细节，`docs/specs/cli-design.md`：代码跳过的是任何完整的非 JSON 行，
  且超过单条记录上限的行仍然拒收整份日志。R1-F3 closed：已改写条款与变更行。
- R1-F4，细节，`internal/usage/antigravity.go`：被跳过的记录会让工作信号归属偏移一步。
  R1-F4 closed：写入「未解决」。
- R1-F5，细节，`internal/ingest/antigravity.go`：跳过的行没有留痕。
  R1-F5 closed：计入 `usage scan` 的 `malformed` 计数。

## Review — Round 2

- Reviewed state: HEAD `9a3c8bca75122ce226b95375b0e371f3d3cb9628`，
  `git diff 9a3c8bca -- internal docs/specs | shasum -a 256` 为
  `7c6056b6d3f936689e15ec2ce5d38f59c1b69a2251b501767f4a9acea3fb0d3f`。
- Reviewer: Claude Code 新的冷上下文子代理，未参与 Round 1。Method: 只读复评加定向测试。
- 独立性依据：两轮评审者与作者同属 Claude Code，各自是新的冷会话；本次未使用其他 harness。
- Verdict: PASS
- Completion gate: VERIFIED

R1-F1 至 R1-F5 全部关闭，没有新的发现。评审者核对了 `malformed` 在一次扫描内不会重复计数：
副本比对丢弃自己的读取结果，同一来源的重试整体替换已准备的数据，发布失败的来源不计入统计。
会话侧的读取不使用新增字段，行为变化只有残片日志变为可读。

评审者记录的两点观察，不要求改动：副本日志中的残片被容忍但不计入 `malformed`；
来源在之后某一轮被完整重读时，残片会在那一轮再计一次，与其他客户端的 `malformed` 计数行为一致。

Evidence：`scripts/run-go-test.sh ./internal/ingest -run Antigravity -count=1` 与
`scripts/run-go-test.sh ./internal/usage -run Antigravity -count=1` 在上述指纹上通过。
CEv1 Task `fix:antigravity-torn-transcript-lines` 的 `independent-review` 判据在内容状态
`fix:antigravity-torn-transcript-lines:state:7c6056b6d3f936689e15ec2ce5d38f59c1b69a2251b501767f4a9acea3fb0d3f`
上有通过的证据。完整套件与 race 由该提交的 PR CI 执行。
未在本轮运行：`./internal/session` 的测试由作者在同一指纹上运行并通过。
