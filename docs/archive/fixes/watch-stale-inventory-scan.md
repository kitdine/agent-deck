---
status: historical
retired: 2026-12-16
created: 2026-12-10
---

# 缺陷：watch 一轮用旧清单扫描，一次来源改变产生两次扫描

## 现象

`agentdeck watch` 的一轮轮询先构造清单（usage 的 `Inventory`、session 的
`discoverSessionInventory`），之后才计算 Antigravity 原生指纹，扫描用的是先构造的清单。
来源恰在这两步之间改变时，这一轮用旧清单扫描并发出 `scan_completed`
（本次复现中 `changes` 为 0，没有看到新来源），指纹却已包含改变后的原生状态；
下一轮清单部分与上一轮不同，又扫描一次才恢复干净。一次状况改变产生两次扫描，
其中一次的结果是过时的。更新不会丢失，只是多一次带过时结果的扫描。

既有契约是「状况改变扫描一次、状况不变零次」。该接线自 v0.9.0 起未变。

## 影响范围

- `cmd/agentdeck/main.go` 中 `newWatchCommand` 的 usage 与 session 两个域的 `Snapshot`
  有同一个结构：先取清单，再取 `AntigravityFingerprint`，两者拼成指纹。
- 清单部分对 Codex、Claude、Antigravity 等来源一视同仁，所以任何来源的改变落在这两步之间
  都会触发；只有「改变同时影响原生指纹」时指纹才与清单错位，Antigravity 原生文件是
  目前唯一的这类来源。
- extension 域只取一个 `FingerprintRoots`，扫描前没有第二个观察，不受影响。
- `session rebuild`、`session scan` 等一次性命令在持有锁的同一过程里构造清单并直接使用，
  不经过 watch 的轮询比较，不受影响。

## 根因

`Snapshot` 把两次先后发生的观察当成同一时刻：清单在前，原生指纹在后，中间没有任何
一致性检查。扫描使用的清单与持久化的指纹因此可能描述不同时刻的来源。

## 修复边界

新增 `observeStableInventory`（`cmd/agentdeck/main.go`），usage 与 session 的
`Snapshot` 都经由它取得指纹：

- 原生指纹在构造清单之前与之后各取一次。两次相同，说明清单构造期间原生来源没有变化，
  这一对（清单、指纹）描述同一状态。
- 两次不同，说明构造期间来源改变，丢弃这份清单重新构造，最多 3 次
  （`watchSnapshotAttempts`）。用尽后返回最后一份清单，并配上构造它之前那次的原生指纹，
  不报错也不阻塞 watch。来源在构造期间已变，这个指纹不再与来源相符，所以下一轮必定检测到
  差异并重扫。返回之后那次的指纹则会把清单可能没看到的原生状态记成已确认；摘要数据库、
  其侧车与设置文件只由原生指纹覆盖，那样只改摘要的改变可能要等到下一次别的改变才被扫描。
  代价至多是一次多余扫描。
- 指纹的拼接顺序（清单指纹在前、原生指纹在后）、事件形状、原因码、持久化设置、
  Core Schema 与 wire 协议均不变。

选择这种做法的理由：只动取快照这一步，不改 `internal/watch` 的轮询状态机，也不引入
新输出。被否决的做法：

- 把原生指纹移到清单之前：改变落在两步之间时，扫描虽用新清单，但指纹带旧原生值，
  下一轮仍会多扫一次，只是把错位挪了方向。
- 在 `Poll` 里于扫描前重新取一次快照并比较：要改变 `internal/watch` 的契约和所有来源的
  快照调用次数，超出这条缺陷的边界。
- 为清单与原生指纹引入共享快照对象：需要改 `ingest.Discover` 与 usage 清单的接口，
  对一个窄竞态而言改动过大。

清单构造之后、扫描之前改变的来源，仍由下一轮的轮询发现并扫描一次，这是既有语义，没有改变。

代价上界（未测量耗时，只陈述调用次数）：

- 每轮每个域多取一次原生指纹（构造清单前后各一次，修复前只有清单之后一次）。
  原生指纹只观察 Antigravity 的有限几个路径，不读文件内容。
- 清单构造期间原生指纹持续变化时，最多构造 3 次清单，usage 与 session 两个域在最坏情况下
  是修复前的 3 倍。触发条件是 Antigravity 对话活跃、其主日志在构造清单的时间内持续追加；
  来源安静时每轮仍只构造一次。
- 默认轮询间隔为 1 分钟，且每轮最多 3 次的上界与来源是否继续变化无关，不会累积；
  持续变化本身也意味着下一轮反正要扫描。因此在默认间隔下这个上界可以接受。
  间隔被调得很短时，最坏的额外清单构造按同一倍数增加。

## 验证

测试接缝：沿用已有的包级变量 `discoverSessionInventory`，没有新增接缝。用例在清单构造
刚返回的位置同步写入新的 Antigravity 原生会话，位置固定，没有睡眠或时间窗口；
用清单调用次数（8 次）而不是时间来决定观察多少轮。

新增用例（`cmd/agentdeck/antigravity_test.go`）：

- `TestWatchSessionSnapshotSurvivesSourceChangeBetweenInventoryAndFingerprint`：
  断言恰好一个 `scan_completed`、原因码为空、`changes` 为 1，且新会话可被检索到。
- `TestObserveStableInventoryReobservesAndStaysBounded`：共享函数改变一次后重新观察一次；
  持续改变时调用次数停在 `watchSnapshotAttempts`，且返回值是清单加构造前的指纹、不等于
  当前原生指纹。
- `TestWatchDomainsSnapshotThroughObserveStableInventory`：见「未做的事」，结构断言。

RED（修复前的代码上）：

```
antigravity_test.go:96: one source change must produce exactly one clean scan that sees it: [{... Type:scan_completed Domain:session ... Changes:0 ...} {... Type:scan_completed Domain:session ... Changes:1 ...}]
--- FAIL: TestWatchSessionSnapshotSurvivesSourceChangeBetweenInventoryAndFingerprint
```

变异（在仓库外的临时副本里做，完成后已删除；以出现 `--- FAIL` 且无 build failed 为击杀）：

| 变异 | 结果 |
| --- | --- |
| 撤销修复（`main.go` 回到基线，另补一个先清单后指纹的同名函数以便编译） | 击杀：`--- FAIL: TestWatchSessionSnapshotSurvivesSourceChangeBetweenInventoryAndFingerprint`、`--- FAIL: TestObserveStableInventoryReobservesAndStaysBounded`（两个子用例） |
| `watchSnapshotAttempts` 改为 1（不重试） | 击杀：`--- FAIL: TestWatchSessionSnapshotSurvivesSourceChangeBetweenInventoryAndFingerprint`、`--- FAIL: TestObserveStableInventoryReobservesAndStaysBounded/settles_after_one_change` |

第一轮评审后的追加变异（同样在仓库外的临时副本里做，已删除）：

| 变异 | 结果 |
| --- | --- |
| 用尽时返回清单加构造之后的指纹 | 击杀：`--- FAIL: TestObserveStableInventoryReobservesAndStaysBounded/bounded_when_never_stable` |
| usage 域不经由共享函数，直接取原生指纹 | 击杀：`--- FAIL: TestWatchDomainsSnapshotThroughObserveStableInventory` |

命令与退出码：

| 命令 | 退出码 |
| --- | --- |
| `scripts/run-go-test.sh ./cmd/agentdeck ./internal/watch -run 'Watch\|Antigravity'` | 0 |
| 三个新用例（含结构断言）`scripts/run-go-test.sh ./cmd/agentdeck -run '<三个新用例>' -count=20` | 0 |
| `scripts/run-go-test.sh -race ./cmd/agentdeck ./internal/watch -run 'Watch\|Antigravity'` | 0 |
| `go vet ./cmd/agentdeck ./internal/watch` | 0 |
| `gofmt -l`（改动的两个文件） | 0，无输出 |
| `bash scripts/check-whitespace.sh`、`bash scripts/check-privacy.sh` | 0、0 |
| `python3 scripts/check-docs.py` | 0（首次交付时因尚无评审章节为 1，评审章节追加后复跑为 0） |

未运行全量套件与全包 race（按任务边界留给评审通过之后）。

## 未做的事

- usage 域的接线没有端到端回归用例：`usage.Inventory` 没有可在测试里停住的接缝，且不为此
  新增产品接缝。该域由共享函数的单元用例和结构断言保护。
  `TestWatchDomainsSnapshotThroughObserveStableInventory` 解析 `newWatchCommand` 的源码，
  要求 usage 与 session 的 `Snapshot` 各恰好调用一次 `observeStableInventory`，且自己不直接
  取 `AntigravityFingerprint`。这只证明接线形状，不证明 usage 清单的运行时行为。
- 持续变化的来源在 3 次后不会被标为已稳定：返回的指纹与来源不符，下一轮重扫；
  代价至多是一次多余扫描。
- 清单构造期间改变、而不影响原生指纹的来源（例如只改 Codex 文件），不在这个函数的检测范围内；
  这类改变与扫描前后发生的改变等价，仍由下一轮发现。

## 与其他分支的交集核对

本修复相对 `fe82b2f9` 改动三个文件：`cmd/agentdeck/main.go`（`newWatchCommand` 的两个
`Snapshot` 与新增的 `observeStableInventory`）、`cmd/agentdeck/antigravity_test.go`、本记录。
下面的文件集合用 `git diff --name-only HEAD...<提交>`（对 merge-base 的差异）取得：ACP
与会话树两个分支并非从 `fe82b2f9` 分出（merge-base 分别是 `72bf95ea`、`3f5530da`），
直接对 `fe82b2f9` 做两点差异会把 main 上的其他变化算进来。合并结果用
`git merge-tree --write-tree <本修复 HEAD> <提交>`，退出码 0 表示没有冲突。

| 对方提交 | 文件级交集 | `merge-tree` |
| --- | --- | --- |
| ACP 成员分支 `c0ffcb2c`（相对 merge-base 改 30 个文件） | 无 | 退出 0，无冲突 |
| 会话树 `9245bb1c`，分支 `t3/codex-session-tree-attribution`（相对 merge-base 改 75 个文件） | `cmd/agentdeck/main.go` | 退出 0，无冲突 |
| 扫描修复 `f2219bab`（5 个文件，基于 `fe82b2f9`） | 无 | 退出 0，无冲突 |

- **ACP**：它改的是 `internal/watch/watch.go` 的 `AntigravityFingerprint`（把 T3 ACP 来源
  纳入原生指纹），不触碰 `cmd/agentdeck/main.go` 与 `cmd/agentdeck/antigravity_test.go`。
  两处改动分处不同文件，只读合并无冲突。本记录下方 Round 1、Round 2 两个评审小节里
  「两个分支都改了快照这几行、合并时会冲突」的预告，在上表这些提交上不成立；评审小节是
  当时的评审记录，原文保留，以本节为准。
- **会话树**：交集只有 `cmd/agentdeck/main.go`。它在该文件里的改动（`git diff -U0` 的 hunk）
  落在 `sessionShowPage`、`newSessionCommand`、`newUsageCommand`、`writeResult` 与
  `renderUsageTextWithOptions`，不在 `newWatchCommand`，与本修复在 `newWatchCommand` 的三处改动
  不重叠，所以合并无冲突。无冲突不等于语义无关，合并后仍要核对该文件能编译、watch
  相关用例通过。
- **扫描修复**：改的是 `internal/scanruntime` 与它自己的修复记录，与本修复无共同文件。

仍待装配后核对、**尚未执行**的语义问题：本修复的 `observeStableInventory` 在清单前后各调用
`watch.AntigravityFingerprint`，ACP 的覆盖在该函数内部，所以合并后应当自然覆盖 ACP 根；
这是读两边代码得出的推断。需要在合并后的代码上确认：快照没有在共享函数之外另行拼接原生
指纹，且 ACP 来源在清单构造期间改变时，`observeStableInventory` 会重新观察。
这一核对没有做，也没有合并后的运行验证。

结论只覆盖上表三个提交；合入前以届时的 main 重新核对。

## Review — Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 8.5/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-fix-watch-stale-inventory-scan-review-r1`。Claude Code 在全新冷上下文只读评审，实际模型 Claude Opus 5.5。作者是 Claude Code 的 Claude Sonnet 5.5 冷会话；同一 harness 的不同模型冷会话，采用这一独立依据是因为 Antigravity 的 Gemini 周额度只剩 5%。HEAD `fe82b2f9b695b54500d3da6d7ae34528e23ee5cd`，候选未提交：`cmd/agentdeck/main.go` blob `84049afb5be340ea960e262ddaa1c4866f4b0936`、`cmd/agentdeck/antigravity_test.go` blob `21f86607152922e9bddc714acaa6cbec50c5cfc6`、本记录在追加本节之前 blob `b05ace03cd3bdd130de399345f75213c222da956`；评审开始与结束时相同。

### 🟡 待修复发现

- **WSI-R1-F1 · P3 · open**。位置：`observeStableInventory` 用尽重试后的返回值。把返回值改成清单加之前那次指纹的变异存活，返回值没有被用例锁住。本记录说剩余偏差由下一轮校正，这只在改变同时反映到清单指纹时成立：摘要数据库及其侧车与设置文件只由原生指纹覆盖，用尽时返回之后那次的指纹，等于声称已看到一个清单可能没看到的原生状态，只改摘要的改变在活动恰好停下时可能要等到下一次别的改变才被扫描；这一风险与修复前相同，是代码推断。返回之前那次的指纹则下一轮必定检测到差异并重扫，代价最多是一次多余扫描。关闭条件：用尽时返回清单加之前那次的指纹，或在记录中论证现在的取法及下一轮校正依赖的前提；在持续改变的子用例里断言返回值，使该变异被击杀；同步本记录的修复边界与未做的事。
- **WSI-R1-F2 · P3 · open**。位置：本记录的修复边界。没有写出代价的上界：每轮每个域多取一次原生指纹；清单构造期间原生指纹持续变化时最多构造 3 次清单，Antigravity 对话活跃、主日志持续追加时会触发，用量与会话两个域的清单构造在最坏情况下是修复前的 3 倍。倍数是结构推断，没有测量。关闭条件：写明这个上界、触发条件与在默认轮询间隔下可以接受的理由。

### 已核对成立的部分

根因诊断成立：只有同时影响原生指纹的改变才会错位，Antigravity 是唯一拼接了原生观察的来源，扩展域与一次性的会话扫描、重建不受影响。修法在 main 上实测消除了原始序列：撤销修复后端到端用例复现两次扫描，修复后只有一次且带上了改变。合入 ACP 根所在分支后是否同样成立是推断，前提是 ACP 根的覆盖仍在原生指纹函数里，且快照没有在共享函数之外另行拼接原生指纹；合并时这几行会冲突，届时核对。修复保证的是快照自洽：取完快照之后、扫描之前的改变仍会先扫一次再于下一轮重扫，这是修复前就有的语义。作者否决的三种做法理由成立。两个新用例靠调用次数驱动，各连跑 20 次通过，定向 race 通过。没有新的输出形状、原因码、优先级规则，没有改动 Core Schema、wire 协议与版本常量；本记录没有本地绝对路径。

### 证据与未审范围

撤销修复、不重试、把之前那次取指纹挪到清单之后、去掉稳定即停四项变异被击杀。存活两项：用尽时的返回值，归入 WSI-R1-F1；用量域不经由共享函数，评审没有找到不加产品接缝的端到端做法，判为本记录已写明的可接受残余，建议以结构断言补上。没有跑全量套件与全包 race。来源代际校验能否在用尽情形下兜住只改摘要的改变没有核实。清单构造的真实耗时没有测量。

## Review — Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-fix-watch-stale-inventory-scan-review-r2`。同一评审线程，Claude Code 的 Claude Opus 5.5，只读；作者是 Claude Code 的 Claude Sonnet 5.5，独立依据同 Round 1。HEAD `fe82b2f9b695b54500d3da6d7ae34528e23ee5cd`，候选未提交：`cmd/agentdeck/main.go` blob `d7dbe7846290c2cf98708ccf790f2398b0d974e0`、`cmd/agentdeck/antigravity_test.go` blob `0540e3507e0ac41968a25259809829eaeaa1bec8`、本记录在追加本节之前 blob `731b8721c1355a2a94badbfc94f24beec76658ac`；评审开始与结束时相同，主控提交前复核一致。CEv1 边界 `fix:watch-stale-inventory-scan`，候选状态摘要 `557de8a2ca996de471d959be6a4c0ca3ad5ecb7eb720cffe0a47aea7c81df9a6`，四项准则都有通过证据。

### 第一轮发现的处置

- **WSI-R1-F1 · closed**。重试用尽时返回最后一份清单加构造它之前那次的原生指纹。用尽时原生指纹已经变化，持久化的值里的原生部分与下一轮取到的必然不同，下一轮重扫；这是依据代码结构的推断，唯一的例外是原生状态回到完全相同的值。多出的那一次是普通的 `scan_completed`，没有新的形状或原因码。持续改变的子用例断言了返回值，把返回值换回之后那次指纹的变异被击杀。
- **WSI-R1-F2 · closed**。记录写明了每轮每个域多取一次原生指纹、最坏情况下清单构造到修复前的 3 倍、触发条件与在默认间隔下可以接受的理由，没有写未测量的耗时数字。

### 结构断言

新增的结构断言解析 `newWatchCommand` 的源码，要求用量与会话两个域的快照各恰好调用一次共享函数，且不直接取原生指纹；统计时进入嵌套闭包。快照被抽成具名函数或域的写法改变时它会以找不到接线而失败，不会静默通过。它不做跨函数的传递分析，只证明接线形状。用量域不经由共享函数的变异现在被击杀。

### 证据与未审范围

五项变异全部出现失败行、没有编译失败：上一轮存活的两项，加上不重试、把之前那次取指纹挪到清单之后、撤销修复三项。返回之前那次指纹之后，端到端用例不再能区分有没有重试，重试的作用由共享函数的单元用例覆盖，不重试的变异正是被它击杀。定向用例退出 0，三个新用例各连跑 20 次通过，文档检查退出 0，gofmt 无输出。作者在同一组 blob 上跑过定向 race 与 vet，退出 0。没有跑全量套件与全包 race，留给提交后同一提交上的 CI。合入 ACP 根所在分支后同样成立仍是推断；两个分支都改了快照这几行，合并时会冲突，届时核对 ACP 根的覆盖仍在原生指纹函数里、快照没有在共享函数之外另行拼接原生指纹。

## Review — Round 3 — 2026-12-09

### 📋 独立文档评审

📊 综合评分 8.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-contract-amend-fix-lines-review-r1` 线程内的单独一项。Claude Code 的 Claude Opus 5.5，只读，评审自报档位 low；本节评审的对象是提交 `a0fbf6067b3f768626345ab99d9d1efc51fbfa89` 之后新增的「与其他分支的交集核对」一节，作者是 Claude Code 的 Claude Sonnet 5.5 的另一会话。独立依据：评审与作者模型不同，评审线程不是作者线程，也没有参与本修复的实现；Antigravity 的 Gemini 周额度只剩 2%，没有其他可用 harness。评审对象为本记录 blob `f7fabc2632317794f3d0ec697252b14920475bd1`，代码与测试相对该提交没有变化，Round 2 对代码的结论不受影响。

### 发现

- **WSI-R3-F1 · P3 · open**。新节描述会话树在 `cmd/agentdeck/main.go` 的改动位置时多写了 run 命令；实际改动落在 `sessionShowPage`、`newSessionCommand`、`newUsageCommand`、`writeResult` 与 `renderUsageTextWithOptions`。「不在 `newWatchCommand`、与本修复不重叠」的结论成立。
- **WSI-R3-F2 · P3 · open**。新节更正了「合并时会冲突」的预告，但没有点明被更正的是 Round 1、Round 2 两个评审小节里的句子，从评审小节读起的人对不上。

### 已核实

评审重跑了新节的每条事实：本修复改动三个文件；以三点差异取各分支自身改动，与 ACP `c0ffcb2c`、扫描修复 `f2219bab` 没有同文件，与会话树 `9245bb1c` 只共用 `cmd/agentdeck/main.go`；三组 `git merge-tree --write-tree` 退出 0。装配后的语义核对在新节里如实写成未执行。文档检查退出 0。

## Review — Round 4 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

同一评审线程，Claude Code 的 Claude Opus 5.5，只读，评审自报档位 low；独立依据同 Round 3。评审对象为本记录在追加 Round 3、Round 4 两节之前的 blob `fa137690d5b9a1e97b67e43d6e17b68f42ae871c`，HEAD `a0fbf6067b3f768626345ab99d9d1efc51fbfa89`，相对该提交只新增「与其他分支的交集核对」一节，没有删除行，评审小节、代码与测试未动。本轮是纯文档修订，CEv1 边界 `fix:watch-stale-inventory-scan` 的四项准则沿用 Round 2 在代码候选上的通过证据，代码 blob 未变。

### 上一轮发现的处置

- **WSI-R3-F1 · closed**。改动位置按实际的五个符号改写，去掉了 run。
- **WSI-R3-F2 · closed**。更正点明是 Round 1、Round 2 两个评审小节里的预告在所列提交上不成立，并写明评审原文保留、以该节为准。

### 更正与未审范围

Round 1、Round 2 末尾「两个分支都改了快照这几行，合并时会冲突」的预告不成立：ACP 分支改的是 `internal/watch/watch.go`，没有改本修复的两个代码文件，只读合并无冲突。那两节是历史记录，原文不改，以「与其他分支的交集核对」一节与本节为准。没有新发现。装配后核对合并结果里原生指纹函数仍覆盖 ACP 根、快照没有在共享函数之外另行拼接原生指纹，仍未执行，留到合并之后；全量套件与全包 race 仍留给提交后同一提交上的 CI。
