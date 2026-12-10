---
status: historical
created: 2026-12-09
retired: 2026-12-10
---

# 缺陷：性能跟踪 scan.end 的 read_bytes 对 Antigravity 来源恒为 0

Beads `ad-0zhl`。用户决定纳入 v0.10.0；目标是恢复 `read_bytes` 的既有含义，不决定新的用户可见行为。

## 现象

开启测量记录时，`scan.end` 的 `read_bytes` 对 Antigravity 来源恒为 0。在真实规模的副本上，首次扫描读了约 90 MB 日志，`read_bytes` 仍是 0；同一次扫描里 Codex、Claude 来源的字节照常计入。这个缺口在 ACP 主题之前就存在。

## 影响范围

影响性能跟踪 `scan.end`（含服务批次）的 `read_bytes`、`read_calls`、`read_ns`，以及使用这些计数的 `agentdeck-perf` 报告。扫描结果、事件形状、Core Schema、wire 协议与版本常量都不受影响。ACP 主题的真实副本对账因此不能用 `read_bytes` 核对 Antigravity 的重读。

## 根因

`read_bytes` 由 `Coordinator.read` 里的 `measuredInput` 累计，只覆盖经协调器流式读取的 Codex、Claude 来源。Antigravity 来源由用量与会话两个消费者各自调用 `ResumeAntigravity`/`ReadAntigravity`，日志读取在 `readAntigravityLog` 里直接用 `io.NewSectionReader` 与 `paths.Open`，不经过 `measuredInput`。`internal/usage` 里的 `p.readBytes` 只用于内存预算，不输出。

首次接入时，`NewCoordinator` 浅拷贝来源切片后仍写入共享的 `Native.metrics`。同一来源供多个协调器使用时，后构造的协调器覆盖先前的计量器，并行构造与读取还会造成数据竞争。

服务批次结束后，`closingSessionScan` 另建的协调器没有轮次计量器。补全数据库私有复制失败时，会话检查点的 `!` 会触发同轮收尾重读。发布也可能在确认原生来源时重新准备。此前显式传空协调器，遗漏了该次原生记录流。

## 修复边界

用量和会话消费者发起读取时传入当前协调器。`Coordinator.ResumeAntigravity` 取该协调器的 Antigravity 计量器，把它传给本次记录读取、证据比对和备用日志恢复。常规批次使用 `Options.Metrics`。会话回退到全量读取时沿用同一协调器。独立消费者以及未启用计量的协调器直接读取原始流。

服务收尾只设置 `Options.AntigravityMetrics`，将此次原生读取累加到本轮 `scan.end`。`ingest.read` 的服务批次跨度在收尾前结束。Codex、Claude 的收尾共享流沿用原有的无计量范围。

会话发布重试统一交给 `sessionWriter.prepareAgain`。原生来源沿用本轮协调器。已消费共享流的其他来源仍直接读取。已复现的原生分支是 `confirmUnchanged` 释放写者后进入 `rebuildCaptured`。被捕获的日志短暂不可用，恢复后内容与文件代次仍然一致，但补全库代次已经变化，重新准备时会从头读取记录。检查点失效后重新准备也沿用这条按读取类型选择协调器的规则。

核对用量端的空协调器重试时，该分支以同一逻辑路径的用量检查点在准备与发布之间被改写为条件。生产扫描持有扫描锁，维护入口使用同一屏障，发现阶段按会话合并为一个逻辑来源。用量身份整理在当前发布结束后执行。此次证实的重读发生在会话端的记录流，修复范围据此限定在会话路径。

`readAntigravityLog` 与 `antigravityFullSteps` 的记录流经现有的 `measuredInput` 累计 `read_bytes`、`read_calls` 和 `read_ns`。

各读取点的判断，依据是 Codex、Claude 来源现在只计「协调器按计划范围流式读出的记录字节」，锚点与校验用的哈希读取不计：

| 读取点 | 计入 | 理由 |
| --- | --- | --- |
| 选中日志从检查点游标到末尾的记录流 | 是 | 等同 Codex、Claude 的计划范围读取 |
| 前缀证明（`io.CopyN(digest, f, cursor)`） | 否 | 等同锚点与校验哈希，Codex、Claude 不计 |
| 求前一步编号的回看（`antigravityPrefixTail`） | 否 | 仅为定位，不交付记录 |
| 跨根副本的比对读取 | 是 | 同样是流式读出的记录，是实际读取 |
| 为比对证据重读选中日志 | 是 | 同上 |
| 备用日志（`antigravityFullSteps`、恢复后的证据读取） | 是 | 同上 |
| 摘要库、补全库（`conversation` 的 SQLite 副本） | 否 | 数据库副本不是记录流，也不产生 `decoded_records`；Codex、Claude 没有对应物 |
| 发现阶段的 `checkAntigravityFallback` 探测与摘要快照拷贝 | 否 | 发现阶段，不在协调器计量范围，Codex、Claude 的发现阶段只读元数据 |

Antigravity 的用量和会话消费者各自读取，分别累计各自读到的字节。Codex、Claude 由协调器读取一次，再把记录交给两个消费者。

## 第二次扫描读取字节数的核对口径

将每个来源、每个消费者实际打开的计量记录流展开后相加，即 `read_bytes = Σ(实际计量的记录流) 本次流中 Read 返回的字节数`。选中日志的全读或后缀、实际读过的跨根副本、证据重读和备用日志读取都各自计入。同一文件每重读一次都贡献相应字节。失败和取消按已返回的字节累计。

冻结副本对账从空用量库和空会话库开始。下列简式适用于读完记录流、没有从备用日志恢复、没有由补全触发额外证据读取的来源。设 `S` 为选中日志的长度，`R` 为实际参与比对的其他根日志长度之和，`E` 为证据读取的长度。有跨根副本且执行比对时 `E = R + S`，含副本及选中日志的完整证据。无副本或选中日志超过 256 MiB 证据上限时 `E = 0`。

- 首次扫描两域各全读一次的来源贡献 `2 × (S + E)`。服务收尾和发布重试实际读到的记录流另加。副本是否一致只影响冲突判定与检查点。
- 第二次扫描用同一冻结副本。无冲突的来源若两域都命中检查点，则贡献 `0`。首轮写好会话检查点、尚无用量检查点的冲突来源，只由用量消费者全读，合计 `read_bytes = Σ(这类冲突来源) (S + E)`。单日志内冲突计 `S`，执行跨根比对的冲突计 `R + 2 × S`，超过证据上限而跳过比对时计 `S`。
- 追加场景若两域都从先前文件末尾续读，且各自只读后缀，则为 `2 × 新增字节`。有一致副本时，两域若都验证跨根证据并续读，设 `Δ` 为新增字节，合计 `2 × (R + S + Δ)`。例如旧副本 167 字节，选中日志追加后长 334 字节，两域各读 167 字节的副本、334 字节的选中证据和 167 字节的后缀，合计 1,336 字节。

其余分支按实际发生的记录流累加。备用日志可能在选中日志的证据读取和交付读取中分别用于恢复，恢复成功后还可能整份作为证据再读一次。若任一消费者回放、重试或读到不完整的流，按该消费者实际返回的字节核对。前缀证明、锚点回看及表中其他未计量的读取继续排除。

## 验证

回归用例在 `internal/scanruntime`，都在隔离的临时 home 与状态根里用合成夹具运行，由 `traced` 取 `scan.end`：

- `TestAntigravityReadBytesCountEachConsumerStream`：首次扫描 `2 × len(log)`；来源不变时 0；追加后 `2 × len(delta)`。
- `TestAntigravityReadBytesOfConflictingReplicasEveryRound`：一个有冲突、一个副本一致的会话；首次扫描等于上面的首次扫描等式，第二、三次扫描都等于冲突来源的 `size(replica) + 2 × size(selected)`，副本一致的来源不再计入。选中与副本的日志字节数不同，角色对调时等式不成立。

初次接入计量前的两个用例取得 RED。

```
first scan read_bytes = 0, want 668 (usage and session each stream 334)
--- FAIL: TestAntigravityReadBytesCountEachConsumerStream
first scan read_bytes = 0, want 3128
--- FAIL: TestAntigravityReadBytesOfConflictingReplicasEveryRound
```

初次接入的变异在工作树外的临时副本中完成。每项均有 `--- FAIL`，无 build failed，临时副本已删除。

- 撤销接入（去掉 `NewCoordinator` 里对 `Native.metrics` 的赋值）：两个用例都失败，首次扫描得 0。
- 证据重读不计（`readEvidence` 传 nil）：冲突用例失败，首次扫描得 1062（只剩两个消费者对选中日志的记录读取）。
- 把前缀证明也计入：追加用例失败，得 1002，期望 334。

初次接入的定向 `-count=20`、`-race`、`go vet`、`gofmt -l` 通过。

### R1 修复的回归

- `TestAntigravityReadBytesStayWithCoordinator` 让用量消费者用两个协调器准备同一来源。第二个未启用计量时，修复前读取 167 字节得到 A/B 为 `0/0`。第二个启用独立计量时得到 `0/167`。并发构造与读取在定向 `-race` 中报告 `DATA RACE`。修复后，两种配置均由发起读取的协调器独立计量。
- `TestAntigravityReadBytesAppendWithAgreeingReplica` 验证首次对齐副本后只向选中日志追加，第二轮读数为 1,336 字节。
- `TestAntigravityReadBytesCountRecoveryAndEvidenceStreams` 验证有跨根副本时恢复破损步骤。每域读副本一次、选中日志两次、备用日志三次，两域合计 5,364 字节和 24 次读取。

在临时副本中去掉 `antigravityFullSteps` 的计量，恢复用例报告 `3360/16, want 5364/24`。证据读取改为无计量时，追加用例报告 `334, want 1336`。两个变异都以 `--- FAIL` 退出，并成功编译。

定向回归使用 `scripts/run-go-test.sh`。隔离用例选 `./internal/usage -run '^TestAntigravityReadBytesStayWithCoordinator$'`，追加和恢复用例选 `./internal/scanruntime -run '^TestAntigravityReadBytes'`。

### R2 修复的回归

- `TestAntigravityReadBytesIncludeServingClosingRetry` 使用 136 字节无模型名的合成日志及空补全库。发现结束后将 `TMPDIR` 指向临时普通文件，稳定触发私有复制失败。两域完成、导入 1 笔，收尾重试消费了会话检查点的 `!`。批次 `ingest.read` 为 272 字节／4 次，`scan.end` 在修复前同为 272／4，修复后为 408／6。关闭跟踪时，同样完成收尾重试，轮次没有分配计量器。
- `TestServingClosingScanKeepsSharedReadsOutsideTrace` 让收尾实际读取合成 Codex 日志并提交完整游标，验证计量器保持为零。
- `TestAntigravityReadBytesMeasureNativePublicationRetry` 在发布取得 SQLite 写锁后短暂移走原生临时日志所在目录，释放写者时原样还原并清除合成补全库的 journal，触发已接受范围重新准备。136 字节原生重读与 167 字节新来源合计 303 字节／4 次。修复前只累计新来源的 167 字节。

隔离副本依次验证三项变异。移除收尾的 `AntigravityMetrics` 传递，`scan.end` 回到 272／4。移除发布重试对协调器的传递，合计从 303 降为 167 字节。收尾若设置通用 `Metrics`，则合成 Codex 日志会计入 305 字节、2 次读取及 3 条解码记录。三项均成功编译并以 `--- FAIL` 退出。

`scripts/run-go-test.sh` 的四包定向回归使用 `-p=1`。扫描计量、发布重试及协调器隔离分别按单包运行 `-race`，均通过。隔离用例运行 3 次，一致副本追加和恢复流继续满足 1,336 字节及 5,364 字节／24 次读取。

## 未做的事

- `decoded_records` 对 Antigravity 来源仍为 0，不在本记录范围。
- 前缀证明读取整个已提交前缀，追加扫描的真实 I/O 大于 `read_bytes`；这与 Codex、Claude 不计锚点读取一致，但对 Antigravity 差额随前缀增长。如需把它计为指标，是新的口径决定，不在本修复内。
- 摘要库与补全库的读取没有字节指标。

## Round 1 — 2026-12-10

### 📋 独立代码评审

📊 综合评分 6/10

Verdict: FAIL

Completion gate: FAILED

冷上下文 OpenCode 评审，派发模型 openai/gpt-6.2-sol、variant high，请求 `v0100-read-bytes-review-r1-1210`。候选基于 `c0ffcb2ccce1d7e558c1fcd00fd91e271296d21b`，六文件清单 SHA-256 为 `54183705221e7d477a1a9dbaba7e9d2c596b7f69a6b431383d073dc841292d9f`。此清单绑定评审前的修复记录 blob `5b43786cbf66bfa6aed40b0e2cb061a42ac8a47e`。

### 必须修复

**RB-R1-F1 · P1 · open**。NewCoordinator 复制 Source 切片后仍写入共享的 Native.metrics。同一来源先构造有计量的 A、再构造无计量的 B，随后 A 读取 167 字节，A 的计数为 0。若 B 也启用计量，结果为 A=0、B=167。并发构造与读流时，定向 race 也在 ingest.go 的写入和 antigravity.go 的读取间报错。把归属限定到本轮或本次读取；保留每个协调器内两域及副本/恢复流的实际字节计量。用顺序复用、无计量隔离及并发测试分别验证。仅对共享指针做原子读写仍会出现顺序串账。

**RB-R1-F2 · P2 · open**。一致副本初始相同，向选中日志追加 167 字节时，实测总读量为 1,336 字节，原公式预期 334。每个消费者实际读副本 167 字节、选中流证据 334 字节、选中后缀 167 字节。仅当两个域都从上次末尾续读且没有其他记录流时，追加简式才成立。其他情形按实际记录流累加。修订本记录与 ACP 对账的引用，并写清从空库开始、冲突来源尚无用量检查点等适用前提。

### 已核实的计量和验证范围

两个消费者各自读取就分别计入。副本证据重读及备用日志恢复所用的记录流也计入；前缀证明、锚点回看、发现阶段探测及 SQLite 拷贝属于原有计量边界之外。独立回归复现旧代码首扫读数为 0，新用例分别预期 668 和 3,128。两项命名用例连跑 20 次通过，另核对服务批次、失败和取消、256 MiB 边界及已有客户端计数。独立恢复探针得到 1,682 字节、8 次读取，移除恢复流的计量后降为 680 字节、4 次；原有两个新增测试在该变异下仍通过，宜将恢复断言留在修复候选中。

CEv1 对送审内容状态 `5e107392f546c2530dd3a4a7fad792273e76a3b0fbad453e712dd6774a071cf8` 返回 FAILED，单协调器流计量有通过证据，协调器隔离和对账口径有直接失败证据。真实冻结副本的后续验收、整套测试或同提交 CI 仍属各自交付阶段。

## Round 2 — 2026-12-10

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-read-bytes-rereview-02`，OpenCode 冷复评，派发 openai/gpt-6.2-sol high。基线 `c0ffcb2ccce1d7e558c1fcd00fd91e271296d21b`，10 个文件的 path、TAB、blob、LF 清单 SHA-256 为 `41f646e9b877da275f7dd27ca13fbae9917cde153f9944a506d55fd2a0fd734b`。

**RB-R2-F1 · P2 · open**。服务轮次收尾的 closingSessionScan 新建协调器，未传入本轮计量器。一个 136 字节的合成日志在发现结束后遇到补全数据库私有复制失败，会话游标标记使同轮收尾再次读取日志。实际两域完成、用量导入 1 笔，计数 272 字节／4 次；将计量器沿收尾调用链传入的独立对照得到 408 字节／6 次。修复须计入这第三次实际 Antigravity 记录流，保持未开启计量及其他客户端的既有边界，并用能区分两组结果的定向回归覆盖。

RB-R1-F1 closed。复用同一 Native 来源，A 单独读 167，B 根据开关独立计入 167 或 0，定向 race 通过；还原旧实现的变异同时复现顺序串账和竞争。RB-R1-F2 closed。一致副本追加 167 字节实测 1,336 字节。恢复路径为 5,364/24，遗漏恢复流时降到 3,360/16；去掉证据流后追加只计 334。对账正文已写明各简式的前提。

混合四包 -race -count=5 时两个 serving 用例超时，另一个缺 trace。单包串行定向 race 重跑这三例及相关读量用例均通过。取消后保留已缓冲的 65,536 字节／一次读取。超限与备用日志准入证据按 R1 复用。未证实发布重试的特殊分支会实际读取 Native，真实冻结副本和全套/同提交 CI 留在后续验收。CEv1 对当前候选返回 FAILED，协调器隔离与验收口径两项通过，收尾缺失的实读归 stream_accounting。

## Round 3 — 2026-12-10

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-read-bytes-finalization-rereview-03`，OpenCode 冷复评，派发 openai/gpt-6.2-sol high。基线 `c0ffcb2ccce1d7e558c1fcd00fd91e271296d21b`，送审 14 文件 path、TAB、Git blob、LF 清单 SHA-256 为 `e91d1bb3111b00883d6deb4978b8072bcd0964de6ae18db7a366e0b272f377b1`，本记录追加 R3 以前的 blob 为 `064a85dd81a4e3281242b265cc57ffe26a510147`。

**RB-R2-F1 closed**。136 字节日志在发现后遇到补全库私有复制失败时，两域均完成，收尾重读清除会话检查点重试标记。批次 ingest.read 为 272 字节／4 次，整轮 scan.end 为 408 字节／6 次。撤去收尾透传，会回到 272／4。关闭追踪时不分配本轮计量器；Codex 收尾仍为 0／0，误传通用计量器的变异则计入 305 字节、2 次读取及 3 条解码记录。会话发布重试使用同轮 Native 计量，覆盖 136＋167＝303 字节／4 次；另一个检查点失效探针重读 136 字节／2 次并提交正确游标。

**RB-R1-F1、RB-R1-F2 维持 closed**。两个协调器复用同一来源时各自计量，定向 race 连续三次通过。一致副本追加计量 1,336 字节，恢复与证据流计量 5,364 字节／24 次。取消后只保留已缓冲的 65,536 字节／1 次。未在合法单 writer 的用量发布路径发现会遗漏的实际重读。

四包定向 16 项通过，两项独立探针通过，三项反向变异均在编译成功后被断言检出。一次 scanruntime 的三次 race 重复运行在第二轮 SQLite 初始化时耗尽整包 90 秒，未报数据竞争；缩窄后的 scanruntime、session、usage 定向 race 均通过。文档结构、gofmt、git diff --check 通过。CEv1 对当前送审内容状态返回 VERIFIED 3/3，覆盖记录流计量、协调器隔离和对账定义。真实冻结副本的首扫／复扫实测、最终组合候选的 CI 及 GitHub 双路评审另行记录。
