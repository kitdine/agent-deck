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
- 同一个日志文件已有内容发布过、而它不再以那段已发布内容开头时，含残片的日志仍然不可读。
  这样被原地改写成损坏内容的日志不会替换掉已经入账的记录。判断依据是已发布游标处的前缀摘要，
  追加读取和对未变化文件的完整重读都算延续，照常跳过残片。
  这份证明只对存入它时选定的那个物理文件有效；之后改选了另一个文件（主备日志交接、换用另一个根下的副本）
  时按首次读取处理。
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
- 最终构建的复测：加入「已发布内容不被替换」的判定与文件绑定之后，在一份新的克隆上重复上面的测量。
  `usage scan` 报告 `malformed` 为 3，随后三轮 `scan` 都是 `Scan complete`，两份转录的 956 条事件入账、
  两个会话登记，Codex 与 Claude 的条数和 token 合计不变。
- 这两份转录由较早版本的 Antigravity 写出，`PLANNER_RESPONSE` 记录没有模型与 token 字段，
  所以入账的 956 条事件 token 合计为零，不改变用量金额。修复的效果是会话得以登记、扫描结果恢复完整。

## 未解决

- 被跳过的行如果承载模型调用，其用量不计入。实机的 3 行里无法判断原记录的类型。
- 被跳过的记录会让工作信号的归属偏移一步：丢失的是 `PLANNER_RESPONSE` 时，
  它之前那条用户输入的分类会记到下一步；丢失的是 `USER_INPUT` 时，下一步没有分类。
  token 数与事件键按步骤号记录，不受影响。
- 跳过的行只在读取它的那一轮 `usage scan` 输出里计数，桌面界面没有对应提示。
- 日志被新文件整体替换（文件身份改变）且新文件含残片时，按首次读取处理，已入账的记录会被新文件中可读的记录替换。
- `session rebuild` 先删除 `session_sources`，没有已发布内容的证明可用，所以原地改写成含残片内容的日志在重建时
  按首次读取处理，旧的会话文档被替换。增量扫描与 `usage rebuild` 仍然拒收，两个索引因此可能不一致。
  重建是用户的显式操作，本次未处理。
- 文件身份由设备号与 inode 组成。在会复用 inode 的文件系统上，被删除的备用日志与新建的主日志可能身份相同，
  这时新文件仍会被当作同一文件比较。APFS 不复用 inode。
- 会话层没有专门的主备交接用例，交接由 ingest 层与 usage 层的用例覆盖。
- usage 与 session 各自保存已发布内容的证明。日志先被干净地改写、只有其中一个索引扫描过、之后又追加了残片时，
  另一个索引会一直拒收这份日志，直到文件再次变化。条件很窄，未处理。
- 「已发布」的判定依据是存在游标大于零的检查点。之前的内容只有不认识的合法 JSON 行、没有产生任何记录时，
  之后被改写成含残片的日志同样会被拒收。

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

## Repair after CI — Round 3 候选

Round 2 通过后的候选 `b34920e3` 及其与 `main` 的合并提交 `33222a6c` 在 PR CI 中失败：
`internal/scanruntime` 的 `TestAntigravitySettledServingRejectsMalformedCompleteLine` 固定了一条既有行为，
已入账的转录被改写成含残片的内容时必须拒收，保留旧记录并报告不完整。原修复让这种改写被接受，
旧文档被替换。作者此前只运行了 `ingest`、`usage`、`session` 三个包，两轮评审也只检查了这三个包的使用方，
都没有覆盖 `scanruntime`。

修复：`AntigravityCheckpoint` 增加已发布游标与前缀摘要，`usage` 与 `session` 在来源已有检查点时传入。
读取时文件不再以已发布内容开头且含残片，就返回 `errAntigravityTranscript`。
新增 `TestAntigravityTornLineCannotReplacePublishedContent`。变异验证：去掉该判定后，
新用例与 `TestAntigravitySettledServingRejectsMalformedCompleteLine` 都失败；让延续判断恒为否后，
新用例失败，输出 `a replay that extends published content was rejected`。
`scripts/run-go-test.sh ./internal/ingest ./internal/usage ./internal/session ./internal/scanruntime ./internal/desktop -count=1` 通过。

## Review — Round 3

- Reviewed state: HEAD `33222a6cd9e35efc130b62db03369412ef57b2b2`，
  `git diff HEAD -- internal docs/specs | shasum -a 256` 为
  `115e0d125d6ba9f46303c299b74c58157ccca74f74319a3087505d2c06b29988`。
- Reviewer: Claude Code 新的冷上下文子代理，未参与前两轮。Method: 只读评审、定向测试，
  并用不写入仓库的覆盖测试复现了 R3-F1。
- Verdict: FAIL
- Completion gate: NOT_VERIFIED

- R3-F1，阻断，`internal/ingest/antigravity.go`：已发布内容的证明没有绑定到产生它的物理日志。
  检查点按逻辑路径保存，选定的日志从备用日志换成主日志或换成另一个根下的副本后，
  新文件被拿去和旧文件的字节比较，含残片就每一轮都被拒收。R3-F1 closed：
  `ResumeAntigravity` 只在检查点身份中的文件身份与当前选定日志相同时保留这份证明，
  新增 `TestAntigravityTornLineInANewlySelectedLogIsSkipped` 与
  `TestAntigravityUsageReadsATornMainLogAfterFallback`；去掉绑定后两者都失败。
- R3-F2，应修，usage 与 session 各自的证明可能长期不一致。R3-F2 closed：评审给出的处置之一是记入未解决项，已写入。
- R3-F3，细节，「已发布」实际指存在游标大于零的检查点。R3-F3 closed：已写入未解决项。
- R3-F4，细节，测试缺少短于已发布内容的改写、交接两种情形。R3-F4 closed：两种情形已补充。
  未变化的含残片日志在调用方层面经历完整重读的情形没有专门用例，由 ingest 层的延续用例覆盖同一判定。

## Review — Round 4

- Reviewed state: HEAD `33222a6cd9e35efc130b62db03369412ef57b2b2`，
  `git diff HEAD -- internal docs/specs | shasum -a 256` 为
  `8700c0d50277854692b224978b9e2bed3d61a95a2209304634b125761e67fcf0`。
- Reviewer: Claude Code 新的冷上下文子代理，未参与前三轮。Method: 只读复评、定向测试，
  并用不写入仓库的覆盖测试探测了增量扫描、重建、解析版本变化、游标键变化、副本出现与重叠追加。
- Verdict: FAIL
- Completion gate: NOT_VERIFIED

R3-F1 已关闭：文件身份是设备号与 inode 两个数字，前缀比较不会在不同文件之间误判；
原地改写含残片仍被拒收；未变化的已发布含残片日志在上述各条路径下都没有被拒收。
评审者认为新文件整体替换按首次读取处理可以接受。R3-F2、R3-F3、R3-F4 的处置充分。

- R4-F1，应修，`internal/session/antigravity.go`：`session rebuild` 没有证明可用，
  原地改写成含残片内容的日志在重建时替换旧文档，与契约条款不符。R4-F1 closed：
  评审给出的处置之一是限定契约条款并记入未解决项，两处均已写入。
- R4-F2，细节，文件身份依赖 inode。R4-F2 closed：已写入未解决项。
- R4-F3，细节，缺少会话层交接用例。R4-F3 closed：已写入未解决项。
- R4-F4，细节，真实规模测量早于新增判定。R4-F4 closed：已在最终构建上重新测量并写入「验证」。

## Review — Round 5

- Reviewed state: HEAD `33222a6cd9e35efc130b62db03369412ef57b2b2`，
  `git diff HEAD -- internal docs/specs | shasum -a 256` 为
  `43de2e5df5c40375b6de801cfa2298049048b36ed9d44caf1f6dc5f7b848a56a`；
  其中 `internal` 部分与 Round 4 评审的代码相同。
- Reviewer: Claude Code 新的冷上下文子代理，未参与前四轮。Method: 只读增量复评，范围是 Round 4 之后的文档改动。
- 独立性依据：五轮评审者与作者同属 Claude Code，各自是新的冷会话；本次未使用其他 harness。
- Verdict: PASS
- Completion gate: VERIFIED

R4-F1 至 R4-F4 全部关闭，没有新的发现。评审者核对了契约条款与 `session rebuild` 的代码路径一致，
以及记录中「增量扫描与 `usage rebuild` 仍然拒收」与 usage 侧代码一致。本轮未运行测试。

Evidence：作者在与本轮相同的代码上运行
`scripts/run-go-test.sh ./internal/ingest ./internal/usage ./internal/session ./internal/scanruntime ./internal/desktop -count=1` 并通过；
Round 4 评审者在同一代码上运行了四个包的 Antigravity 定向测试。
CEv1 Task `fix:antigravity-torn-transcript-lines` 的 `independent-review` 判据在内容状态
`fix:antigravity-torn-transcript-lines:state:43de2e5df5c40375b6de801cfa2298049048b36ed9d44caf1f6dc5f7b848a56a`
上有通过的证据。未解决项记在 Beads `ad-antigravity-torn-line-residual-cases`。
完整套件与 race 由该提交的 PR CI 执行。
