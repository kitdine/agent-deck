---
status: historical
created: 2026-12-06
retired: 2026-12-06
---

# 缺陷：schema 探测目录残留无人回收，未登记的 Antigravity 来源让每轮扫描遍历全文索引

本记录承载同一次 v0.9.0-rc.1 实机排查中定位的两处缺陷，随同一个 PR 交付。
用户在 2026-12-06 指示直接修复后发布候选版本，因此两处缺陷共用一份记录。

## 现象

### 探测目录残留

v0.9.0-rc.1 安装后约两个半小时内，`~/.agentdeck/` 下积累 35 个
`agentdeck-schema-probe-*` 目录，表观占用 42G；系统临时目录下另有 14 个同名目录，
其中 7 个含整库的部分副本，占用 12G。PR #117 之后新增残留基本停止，
但已有残留一直留在原地，需要人工删除。

### 全文索引遍历

实机的会话库为 5.8G。两份 Antigravity 转录的格式不被识别，每轮都报告
`source_unreadable`。调试输出显示每一轮会话扫描都带 `orphanCheck=true`，
对 `session_documents` 执行一次不带索引的全表查询。

## 根因

### 探测目录残留

持锁开库在状态根下克隆核心库后读取 schema 版本，清理依赖进程正常返回。
进程在探测中途被终止时目录不会删除，仓库中没有任何路径回收遗留目录。
rc.1 中桌面运行器会终止超时的 helper，这类终止在大库上频繁发生。

### 全文索引遍历

`scanMode` 把每个未登记在 `session_sources` 的来源都计入 `needsOrphanCheck`。
孤儿集合只被 `prepareSourceUpdate` 的 JSONL 路径和 `prepareRolloutUpdate` 读取，
用来判断新来源能否跳过按来源删除文档。`prepareAntigravity` 直接使用
`newSource: !found`，从不读取这个集合。转录不被识别的 Antigravity 来源永远不会登记，
于是每一轮都触发一次结果无人使用的全表遍历。

## 修复边界

- Lane A；Beads `ad-bug-schema-probe-residue-no-sweep` 与
  `ad-bug-scan-round-full-batches-on-any-change`；CEv1 Task
  `fix:schema-probe-residue-and-orphan-walk`，无 containing Topic gate。
- 分支 `fix/rc2-state-contention`，创建基线为 `origin/main`
  `347111acba7844932759c105c28c2575f14ec268`，工作区
  `.worktrees/rc2-state-contention`。串行 fix slot 被
  `fix/codex-quota-association-unconfirmed` 占用，未改动。
- `internal/store/schema_probe.go`、`internal/store/store.go`：持锁开库在创建自己的
  探测目录之前回收遗留目录。macOS 上常规探测克隆在状态根下，且只在状态锁内创建，
  因此持锁时在状态根看到的同名目录都是遗留物，不设年龄门槛。
  系统临时目录中的探测只回收超过一小时的目录：竞争探测不持锁，自身时限是一秒；
  其他平台的常规探测也放在系统临时目录，被终止后同样要等一小时才回收。
  系统临时目录与状态根是同一目录时，状态根也按一小时门槛处理。
  回收只处理当前用户拥有的真实目录，用 `Lstat` 判定，不跟随符号链接，
  不处理同名普通文件。目录列举、小目录的同步删除和删除进程的启动在状态锁内完成；
  16 MiB 以上目录的实际删除沿用既有的独立进程，不在锁内等待。
- 大目录的独立删除完成之前，后续每次持锁开库会再次列出它并再启动一个删除进程。
  对同一目录并发执行 `rm -rf` 是安全的，这种重复随删除完成而结束。
- 任何调用 `store.Open` 且未设置 `TMPDIR` 的测试，现在会回收开发机系统临时目录中
  当前用户拥有、超过一小时的同名目录。命中的只能是真实残留。
- `internal/session/session.go`：未登记的 Antigravity 来源不再触发孤儿检查。
  其余客户端的行为不变，`changedPaths` 的计算不变。
- 不改变探测的 fail-closed 语义、重试次数、错误分类和任何输出形状。
- 不在范围内：见「未解决」。

## 验证

L1 定向验证。本地 Go 为仓库 `go.mod` 所选版本，平台 darwin/amd64。

- RED，孤儿检查：去掉 `session.go` 的修改后，
  `scripts/run-go-test.sh ./internal/session -run TestUnregisteredAntigravitySourceSkipsOrphanWalk -count=1`
  失败，输出 `antigravity: orphan checks = 1, want 0`。
- RED，残留回收：去掉 `store.go` 的调用后，
  `scripts/run-go-test.sh ./internal/store -run TestLockedOpenSweeps -count=1`
  失败，输出 `abandoned probe ... agentdeck-schema-probe-111 was not removed`。
- GREEN：恢复修改后上述两条命令通过；
  `scripts/run-go-test.sh ./internal/store ./internal/session -count=1` 通过。
- 修复轮新增用例的 RED：把 `session.go` 的累加改成只取最后一项后，
  `TestUnregisteredAntigravitySourceSkipsOrphanWalk` 失败，输出
  `[codex antigravity]: orphan checks = 0, want 1`。
  去掉 `sweepAbandonedSchemaProbes` 中的 `os.SameFile` 判断后，
  `TestLockedOpenKeepsRecentProbesWhenTempIsTheStateRoot` 失败，输出 `recent probe was removed`。
  两处恢复后均通过。
- 真实规模：在内核只读沙箱中运行候选构建，真实主目录只读，状态库为实机
  核心库 5.6G 与会话库 5.8G 的隔离克隆，约 7,100 个来源。
  在隔离状态根植入 3 个各含 5.6G 克隆的遗留目录后执行 `provider list`，
  命令 1.85 秒返回，6 秒后 3 个目录全部消失；随后的完整扫描不留新目录。
- 稳态开销：同一沙箱中交替运行修复前后的构建各 4 轮，每轮有少量真实来源变化。
  修复前每轮扫描进程约 10.6 秒 CPU，修复后约 10.2 秒。
  孤儿检查的收益在页缓存已热时约为 4%。

## 未解决

- 稳态下一轮扫描仍消耗约 10 秒 CPU，桌面端在有来源变化时最多每 30 秒启动一轮。
  CPU 剖析显示开销分散在会话发布、用量覆盖提交、Antigravity 校验、遥测结算等阶段，
  没有单一热点。降低它需要重新设计未变化来源的处理方式，不属于本记录。
  Beads `ad-bug-scan-round-full-batches-on-any-change` 保持打开。
- 全量重导期间并发的写打开会等待约 30 秒，并可能以 `probe source changed` 失败。
  稳态下 12 次并发 `provider list` 均在 0.1 秒内成功。
  放宽探测判定会改变现有测试固定的 fail-closed 行为，需要单独的设计决定。
  Beads `ad-bug-write-open-fails-during-active-scan` 保持打开。
- 非 Antigravity 的来源如果持续无法登记，仍会每轮触发孤儿检查。本次未观察到这种来源。

## Review — Round 1

- Reviewed state: HEAD `347111acba7844932759c105c28c2575f14ec268` 加未提交候选；该轮未记录内容指纹。
- Reviewer: Claude Code 冷上下文子代理，与作者不同会话。Method: 只读代码评审加定向测试。
  Scope: 上述五个源码文件与本记录。
- Verdict: FAIL
- Completion gate: NOT_VERIFIED

评审者自身的结论是 PASS，未发现阻断问题。按本项目规则，范围内的发现未关闭时不能记为 PASS，
因此本轮记为 FAIL 并进入修复。

- R1-F1，应修，`internal/session/ingestion_sql_test.go`：新用例只覆盖纯 Antigravity 与纯 codex 两种扫描。
  把累加写成只取最后一项的变异能通过全部用例，而它会让同一次扫描里的新 codex 来源跳过按来源删除，
  留下重复文档。R1-F1 closed：补充两种顺序的混合扫描用例，变异验证见「验证」。
- R1-F2，细节，`internal/store/schema_probe.go`：系统临时目录就是状态根，或经符号链接指向状态根时，
  不持锁的竞争探测也落在状态根，按零年龄回收会删掉别的进程正在使用的探测。
  R1-F2 closed：改用 `os.SameFile` 比较，相同时状态根按一小时门槛处理，并增加回归用例。
- R1-F3，细节，`internal/store/schema_probe.go`：大目录的独立删除完成之前，每次持锁开库都会再启动一个删除进程。
  R1-F3 closed：评审给出的处置之一是接受并注明，已写入「修复边界」。
- R1-F4，细节，本记录：「状态根下的同名目录都是遗留物」只在 macOS 成立，
  「不占用状态锁」的说法过头。R1-F4 closed：已改写「修复边界」。
- R1-F5，细节，`internal/store/store.go`：未设置 `TMPDIR` 的测试现在会回收开发机系统临时目录中超过一小时的同名目录。
  R1-F5 closed：评审未要求改动，已写入「修复边界」。

评审者核对并确认：回收目标必须同时满足名称前缀、位于状态根或系统临时目录的顶层、`Lstat` 判定为真实目录、
属于当前用户；`OpenWithLockHeld` 的四个调用点都持有同一状态根的 `state.lock`；
所有 Antigravity 来源都在读取孤儿集合之前返回；`GOOS=linux go build` 通过。
未核对：本记录的 RED 运行与真实规模测量、Linux 实机行为、16 MiB 以上目录的独立删除路径。

## Review — Round 2

- Reviewed state: HEAD `347111acba7844932759c105c28c2575f14ec268`，
  `git diff 347111acb -- internal | shasum -a 256` 为
  `7301e6f117754bbe343900e28d52e608b0804d725e9c08b9beac314412325952`。
- Reviewer: Claude Code 新的冷上下文子代理，未参与 Round 1。Method: 只读复评加定向测试。
- Verdict: FAIL
- Completion gate: NOT_VERIFIED

评审者自身的结论是 PASS：R1-F1 至 R1-F5 全部关闭，没有新的阻断或应修问题。
它另提出三个细节发现，按本项目规则关闭前不能记为 PASS。

- R2-F1，细节，`internal/session/session.go`：判定依据是客户端名称，而真正决定不读孤儿集合的是
  `native != nil` 或读取错误，两者目前等价。R2-F1 closed：在判定处加注释写明这一前提。
- R2-F2，细节，`internal/store/schema_probe.go`：`os.Stat` 失败时走了零年龄的分支。
  R2-F2 closed：任一 `Stat` 失败时状态根同样按一小时门槛处理。
- R2-F3，细节，本记录：「验证」缺少修复轮新增用例的 RED 记录。R2-F3 closed：已补充。

## Review — Round 3

- Reviewed state: HEAD `347111acba7844932759c105c28c2575f14ec268`，
  `git diff 347111acb -- internal | shasum -a 256` 为
  `20b0db436d75fbf18ba8c7183386f53311bbf5396f79fd5f7a3137947ad7a929`。
- Reviewer: Claude Code 新的冷上下文子代理，未参与前两轮。Method: 只读复评加定向测试。
  Scope: Round 2 之后的改动，即 R2-F1 的注释与 R2-F2 的判定调整。
- 独立性依据：三轮评审者与作者同属 Claude Code，各自是新的冷会话；本次未使用其他 harness。
- Verdict: PASS
- Completion gate: VERIFIED

R2-F1 closed：注释位于判定上方，与 `prepareSourceUpdate` 在 JSONL 路径之前处理读取错误和
`native` 两种情况一致；所有产生 Antigravity 来源的构造点都设置了其中之一。
R2-F2 closed：任一 `Stat` 失败或两者为同一目录时，只按一小时门槛回收状态根并返回；
`||` 的短路顺序保证不会对空的 `FileInfo` 调用 `os.SameFile`。
本轮没有新的发现。评审者指出 `Stat` 失败分支没有专门的测试，与它同一条件、同一处理的
`os.SameFile` 分支由 `TestLockedOpenKeepsRecentProbesWhenTempIsTheStateRoot` 覆盖。

Evidence：`scripts/run-go-test.sh ./internal/store -run 'SchemaProbe|TestLockedOpen' -count=1`、
`scripts/run-go-test.sh ./internal/session -run 'Orphan|TestNewSourceAvoids' -count=1` 与
`GOOS=linux go build ./internal/store ./internal/session` 在上述指纹上通过。
CEv1 Task `fix:schema-probe-residue-and-orphan-walk` 的 `independent-review` 判据在内容状态
`fix:schema-probe-residue-and-orphan-walk:state:20b0db436d75fbf18ba8c7183386f53311bbf5396f79fd5f7a3137947ad7a929`
上有通过的证据。完整套件与 race 由该提交的 PR CI 执行。
