---
status: historical
created: 2026-11-29
retired: 2026-11-30
---

# 缺陷：Codex 压缩旧会话后，AgentDeck 删除其用量与会话记录

Beads：`ad-bug-codex-zst-rollout-usage-lost`。用户 2026-11-29 要求在 v0.8.0 直接修复，并明确「为啥会存在删除，这个也不合理」。

## 现象

安装版 v0.7.5 的 Codex 用量只剩最近约十天。2026-11-29 在本机只读核对（只取计数，不记录会话内容）：

| 会话文件 | 数量 | 库中用量 |
| --- | --- | --- |
| `.jsonl` | 155 | 用量记录条数逐个文件相等 |
| `.jsonl.zst` | 1713（约 0.95 GB） | 0 |

库中 2026-11-18 之前的 Codex 事件只剩 OTel 记录的少量请求。压缩从 2026-10-17 开始（首日 1350 个）；被压缩的会话最后活动在 7 到 10 天之前。会话由 Codex TUI、桌面端或 T3 Code 创建都受影响；T3 Code 的会话格式本身可以解析。压缩文件都还在，历史可以恢复。

## 根因

1. 发现只接受 `.jsonl` 后缀（`internal/ingest/ingest.go` 的 `Discover`，`internal/usage/usage.go` 的清单），`.jsonl.zst` 不是来源。
2. Codex 压缩后删除原 `.jsonl`，来源从清单消失。`cleanupOrphanedEvents`（`internal/usage/usage.go`）把没有来源文件的用量事件与工具记录删除，会话索引删除对应文档。
3. OTel 归属在会话有 JSONL 证据时撤回 OTel 用量；JSONL 事件随后又被删除，这部分用量两边都没有。

删除来自 2026-07 的设计：数据库是现有文件的投影，来源消失即清理，用于避免归档副本重复计费（`docs/specs/cli-design.md` 的 orphan 与 removed-source 段落）。用量是已经发生的消费记录，来源文件消失不等于消费没有发生；事件按稳定键去重，保留并不会重复计费。

## 修复边界

1. **来源**：Codex 两个根目录接受 `.jsonl` 与 `.jsonl.zst`；Claude 不变。逻辑来源是去掉 `.zst` 的路径：同名两者并存时用 `.jsonl`。存储的 `source_path`、线程 ID 解析与优先级都用逻辑路径。
2. **压缩与解压是同一来源**：`.jsonl` 变 `.jsonl.zst`（或恢复会话时反向）而解码内容以已提交前缀为前缀时，不重读历史、不改写任何行；有新增尾部只解析尾部；前缀不符才按现有替换路径处理。游标、锚点、`source_offset` 都以解码后的字节计。
3. **解码**：流式、有上限（窗口、解码总量），截断、损坏、超限或并发替换视为该来源不可读：保留已有事实、报告并重试，不影响其他来源，不推进检查点。不解压到磁盘。
4. **不再删除用量**：来源消失不删除用量事件、工具记录、工作信号与会话聚合；同一事件的副本出现时仍按稳定键归位，不重复计费。来源仍在、内容被替换或截断时，照旧只保留新内容能产生的行。`usage rebuild` 同样保留来源已消失的事件。保留的行不得让每次扫描都进入恢复路径或重新打开无关文件。
5. **会话索引**：压缩文件是有效来源，文档保留并可搜索；文件真正被删除时，会话正文照旧从索引移除（正文跟随文件），用量保留。
6. **OTel 归属**：`rollout-….jsonl.zst` 是 JSONL 证据；恢复的 JSONL 事件与 OTel 不重复计费。
7. **OTel 来源**：发起方 `T3_Code` 按现有规则支持，只计没有会话文件的请求。
8. **历史恢复**：升级后的普通扫描把压缩会话作为新增来源分批导入，可中断、可继续，不要求用户操作；给出本机量级（约 1700 个文件）的耗时与内存测量。未变化的压缩文件在后续扫描不打开。
9. **契约**：同步 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 中的来源、removed-source 与 orphan 描述。解码库为 vendored `github.com/klauspost/compress/zstd`。

10. **单个来源失败不阻塞整轮**：不可读来源（损坏、截断、空、超限、消失、读取中变化）只使自己本轮不提交：其他来源照常提交并发布快照，孤儿与归属、分类、收尾照常执行；`usage scan`、`doctor` 与桌面健康给出该来源的路径类别与原因（不含会话内容）；同一物理代际的不可读结果记住并不重复解码，代际变化才重试。`watch` 不因此退出。
11. **上限**（评审第 1 轮后裁决）：解码总量上限 4 GiB，只用于防解压炸弹；没有单条记录上限，与普通文件一致；窗口上限保持实现值并写入契约。超限来源为「不可读」终态，按第 10 条处理。
12. **压缩文件末尾残行**：压缩文件不会再变，末尾不完整的一行不计入未完成覆盖，覆盖率可为 complete；普通文件不变。
13. **受管运行绑定**：运行期间首次出现或重新出现的来源，只绑定运行开始及之后的事件，不因历史恢复或来源重现而绑定更早的事件。
14. **副本接管后被截断**：按第 4 条「来源仍在、内容被截断」处理，接受其边界。
15. **升级首次导入**：若现有「今日优先」分批发布机制可直接复用，则升级后的历史导入先发布今日数据再补历史；若需要新机制，接受一次性 5 到 10 分钟内快照显示导入中，不新建机制。
16. **原生**：`DesktopRefreshScheduler.swift` 的会话文件监听与 `cmd/agentdeck-perf` 的语料工具同样识别 `.jsonl.zst`。

17. **记忆的范围**（评审第 2 轮后裁决）：只记住与内容有关的确定性失败（解码无效、截断、空、超限），键含解码器与上限的版本；打开、读取、权限等瞬时错误不记住，每次扫描重试。显式 `usage rebuild` 与 `session rebuild` 不受记忆限制。记忆数据损坏时忽略并重建，不得使扫描、`doctor` 或服务轮次失败。
18. **失败来源与 OTel**：不可读来源只阻止该线程新计 OTel 用量，不撤回已计的用量；撤回只发生在 JSONL 事实实际发布的事务内。没有 checkpoint、来源两种形态都不存在的保留事实不阻塞归属就绪。
19. **重建**：`session rebuild` 与 `usage rebuild` 同样按来源容错：不可读来源保留其已有文档与事实，其余来源照常重建，并报告部分结果。
20. **移除前复核**：判定来源消失、移除正文或标记缺失之前，复核逻辑来源的 `.jsonl` 与 `.jsonl.zst`；目录枚举出错的范围不判定任何来源消失，并作为问题报告。
21. **呈现**：`scan`、`session scan` 与 `usage scan` 有不可读来源时报告部分结果与来源问题；桌面健康页显示路径类别与原因，沿用现有健康行与展开样式；`session show` 与会话查看器对压缩来源不得提示来源不可用。已记住的不可读代际不使 `watch` 在每次轮询重扫或发出 `scan_pending`。
22. **残行**：压缩文件的残行不持久化。

23. **受管运行的精确性**（评审第 3 轮后裁决）：收尾扫描时，该客户端任一来源不可读，且不能证明它自运行开始以来没有变化，运行不得记为 exact，沿用修复前的退出码与原因。运行开始时已不可读且代际未变的来源不影响运行。
24. **新计 OTel 的窗口**：规范命名的 rollout 在当前已接受的清单中、而其事实尚未发布（包括轮次进行中、已取消或读取失败）时，该线程不新计 OTel 用量。
25. **归属就绪**：有已保留事实、线程未评估的来源读取失败时，归属不就绪；只有第 18 条的情形放行。宁可暂不计，不重复计费。
26. **消失判定**：`.jsonl.zst` 只对 Codex 来源构成另一形态；路径的父级不是目录视为不存在。
27. **重建与归位**：`usage rebuild` 有来源读取失败时不得消耗消失来源的归位机会，失败恢复后的下一次扫描仍能归位。

28. **目录级失败**（评审第 4 轮后裁决）：第 27 条同样适用于扫描：本轮有目录不可列时不推进归位机会，恢复后的下一次扫描仍能归位。
29. **符号链接的根**：来源根目录本身是符号链接时照常遍历，记录的路径沿用原拼写；独立扫描、重建、`watch`、`run` 与共享轮次、桌面一致。根以下的规则不变。

30. **归位待定的范围**（评审第 5 轮后裁决）：第 28 条只对同一会话生效：不可列目录下没有该会话的已入库来源时，归位照常结束；不相关会话的文件不因此重开。
31. **同名优先只看普通文件**：`.jsonl` 优先的前提是它是普通文件（或指向普通文件的链接）；同名目录或其他非普通文件不遮挡有效的 `.jsonl.zst`。
32. **悬空链接不是消失**：路径自身或任一上级是悬空或成环的链接时，不能证明来源消失：报告为不可读，保留正文与检查点，归属就绪与移除都按未消失处理。
33. （a6 后裁决）`agentdeck run` 开始与结束时都存在、身份与目标都没变、且两次都解析不了的链接（文件、来源根或 client 目录），不使该次运行降级；期间出现、消失、改变或恢复的仍按第 32 条处理。基线不因遗留的悬空链接使运行以退出码 1 结束。
34. （a6 后裁决）根以下的目录被悬空或成环链接替换时，其下已入库的来源保留并报告为不可读（瞬时）；没有已知来源的悬空目录链接不报告。第 28 条的「恢复后的下一次扫描归位」由被遮住来源的检查点携带，归位本身可以先推进。
35. （评审第 6 轮后裁决）第 33 条按整次运行的起止状态判断：运行开始时解析不了的链接在结束时被删除、恢复或改变，即使收尾扫描没有读取错误，也使运行降级。第 34 条的已知来源包括用量索引与会话索引两者，共享轮次、serving 与独立命令一致。第 28、30 条的重放标记按 client 与会话同时匹配。
36. （评审第 6 轮后裁决）判为可复用的 Claude 解析器版本 7 检查点，在两个 coverage 提交路径同样视为当前。这是基线已有的缺陷，随本修复一并收口。
37. （评审第 7 轮后裁决）一个逻辑会话的两个拼写（`.jsonl` 与 `.jsonl.zst`）判断是否解析得了时，与发现选中同一个来源：被发现忽略的同名目录或其他非普通文件不算已解析，起止两端的判断必须一致。已在运行的 `watch` 在已知来源被悬空目录链接遮住或恢复时也会触发扫描并报告。第 34 条的已知来源取自能打开的索引：用量库或会话库任一打不开时，另一个仍被使用，共享轮次、serving 与独立命令一致。
38. （a9 后裁决）以下残余不在本修复范围，数据不丢，按基线行为保留：macOS App 的文件事件只监听三个来源根，根外链接目标的变化等下一次刷新才报告；遮住与恢复都发生在两次轮询之间、且期间由另一进程扫描并记录失败时，运行中的 `watch` 等下一次扫描清除；指向无权限位置的目录链接下的已知来源保留但不单独报告；`doctor` 检查的是已入库的物理形式，换格式后、扫描前会短暂计为不可读；核心库损坏时 `session rebuild` 仍以失败结束。
39. （评审第 8 轮后裁决）不可列目录与同名有效的压缩来源并存时，两者都成立：压缩来源照常读取，目录照样报告为不可列，其下已入库的来源按第 27、28 条保留。
40. （PR #93 CI 后）`agentdeck run` 启动时遇到后台扫描提交，等待后继续，不报 `database is locked`。这是基线已有的缺陷（`StartRun` 在一个事务里先读后写），由第 33 条的用例在 CI 上触发，随本修复一并收口。
41. （PR #93 GitHub Codex 评审后）`usage rebuild` 与 `session rebuild` 没能读取的来源，即使元数据仍与检查点一致，下一次扫描也完整读取它，读成后清除失败记录；独立扫描与共享轮次一致。

## 验证

候选为 `47973047` 之上的 165 个文件（不含本记录），按路径排序的 SHA-256 清单摘要 `9e86df2bac3b799a8864044e3f2a6a94505c389f79d3ce8d22c957e3882dcdd1`。

- 作者执行：全量 Go `-p 2` 30 个包通过；`ingest`、`usage`、`session`、`store`、`watch`、`scanruntime`、`cmd/agentdeck` 整包 race 通过，没有数据竞争；vet、amd64 与 arm64 构建、空白、隐私与文档检查通过；各轮变异由断言击杀，a10 为 39 处击杀、2 处等价。
- 规模：1700 个压缩会话、89934 条事件的合成语料，首次扫描约 3 分钟，未变化的第二次扫描约 3 秒，峰值内存约 390 MB（a2 时测量；其后解码路径未变）。
- 各轮评审方另在隔离副本中执行定向用例与自编探针，见评审记录。
- 完整 macOS 测试由 PR 的 desktop 任务在合入 `main` 后的内容上执行，结果记在 PR 中；此处不作通过声明。

## 评审记录

## Review — Round 1 — 2026-11-29

### 📋 第 1 轮评审

📊 总分 5/10

✅ Verdict: FAIL

- **Reviewer**：Claude Opus 5.5，effort xhigh，冷上下文只读，请求号 `v080-fix-codex-zst-review-e11-a1`。作者为 Codex `gpt-6.2-sol`。
- **Reviewed state**：`47973047` 之上的未提交候选，121 个文件哈希在评审前后一致。
- **Method**：隔离副本中的探针与定向测试；28 处变异，11 处被杀、17 处存活；全包 ingest、activity、session、store、sessionorigin、scanruntime、usage 通过；v0.7.5 检查点升级、帧格式、保留、供应链与缩放性能实测。

#### 🔴 必须修复

- **ZST-R1-F1（P1）**：`.jsonl.zst` 以 rename 移动（inode 不变，Codex 归档与取消归档的做法）后，会话域每轮返回 `shared ingestion source changed`，不自愈，无关会话也不导入（`internal/session/rollout.go:15`、`source_pipeline.go:154,254`）。
- **ZST-R1-F2（P1）**：一个坏压缩文件使每轮失败，桌面快照冻结、OTel 归属与分类停止、`watch` 退出；`usage scan` 不给路径，`doctor` 显示健康；坏文件每轮重新解码（`internal/scanruntime/serving.go:347`、`scanruntime.go:1202`、`internal/usage/usage.go:754`）。
- **ZST-R1-F3（P2）**：恢复为 `.jsonl` 且正在追加的会话首次扫描持续失败，违反「扫描期间增长时提交稳定前缀」（`internal/usage/usage.go:1223,1347`）。
- **ZST-R1-F4（P2）**：来源在清单之后、打开之前被压缩时整轮中断（`internal/usage/usage.go:1392`、`internal/session/session.go:681`）。
- **ZST-R1-F5（P2）**：`.jsonl` 在 stat 时消失即被跳过而不看 `.zst`，来源被误判为已删除，正文被移除（`internal/ingest/ingest.go:197`）。
- **ZST-R1-F6（P2）**：有不可读来源时保留行使每次扫描重开并重写无关文件（`internal/usage/usage.go:754`）。
- **ZST-R1-F7（P2）**：运行结束会把恢复或重现的历史事件绑到该运行（`internal/usage/usage.go:2735,2767`）。
- **ZST-R1-F8（P2）**：每次追加都改变会话来源输入令牌，核心 revision 持续增长（`internal/session/session.go:845`）。
- **ZST-R1-F9（P2）**：新增的 32 MiB 单记录上限使同内容的 `.jsonl` 与 `.zst` 结果不同（`internal/ingest/rollout.go:25,257`）。
- **ZST-R1-F10（P3）**：缺失、未评估且非规范命名的来源使 OTel 归属永久不就绪（`internal/store/telemetry_ownership.go:186`、`internal/usage/source_identity.go:108`）。
- **ZST-R1-F11（P3）**：`DesktopRefreshScheduler.swift:116` 与 `cmd/agentdeck-perf` 只认 `.jsonl`。
- **ZST-R1-F12（P3）**：`T3_Code` 会话归入 `codex-otel-tui-background-v1`，cli-design 未写。
- **ZST-R1-F13（P3）**：测试保护不足，17 处变异存活。

契约缺口五项（超大会话终态、压缩文件残行、副本接管后截断、升级首次发布、量级测量）已裁决为修复边界第 10 至 16 条；量级测量以约 1 GB 压缩的合成语料补做。

#### 📝 总结

读取与保留的主体成立，但单个来源的失败会冻结整轮，归档移动会使会话扫描失效。

完成门禁：NOT_VERIFIED

## Review — Round 2 — 2026-11-29

### 📋 第 2 轮复评

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：Claude Opus 5.5，effort high，冷上下文只读新会话，请求号 `v080-fix-codex-zst-rereview-e11-a2`。作者为 Codex `gpt-6.2-sol`（a1、a2；a2 因断线没有最终报告，代码、日志与哈希完整）。
- **Reviewed state**：`47973047` 之上的未提交候选，149 个文件哈希在评审前后一致，2 个删除文件仍为缺失。
- **Method**：第 1 轮的 18 个探针与新增探针在隔离副本编译运行；六个包定向基线通过；16 处变异，7 处击杀、9 处存活；vendor 与上游逐字节一致。未跑整包 race、全量 Go 与 macOS（主控另跑：全量 Go 30 个包通过；macOS 只有 1 条因其他应用占用焦点失败）。
- **第 1 轮关闭**：F1、F3、F4、F6、F7、F8、F9、F11、F12 关闭；F2、F5、F10 部分开放，F13 开放。

#### 🔴 必须修复

- **ZST-R2-F1（P2）**：瞬时读取错误被永久记住，`usage rebuild` 也不重试；`usage_test.go` 的「瞬时打开失败后下次恢复」保护被弱化（`internal/ingest/source_failure.go:157`、`internal/usage/usage.go:831`）。
- **ZST-R2-F2（P2）**：不可读 rollout 撤回已计入的 OTel 用量且不可恢复（`internal/store/telemetry_ownership.go:199`）。
- **ZST-R2-F3（P2）**：`session rebuild` 被一个损坏的压缩文件整体阻断（`internal/session/session.go:2011`）。
- **ZST-R2-F4（P2）**：桌面健康不显示路径类别与原因（`apps/macos/AgentDeckApp/DesktopCopy.swift:279`）。
- **ZST-R2-F5（P2）**：`session show` 与会话查看器把每个压缩会话报成来源不可用（`cmd/agentdeck/main.go:2991`、`cmd/agentdeck/session_viewer_data.go:33`）。
- **ZST-R2-F6（P3）**：`scan` 与 `session scan` 把部分结果报成完整（`cmd/agentdeck/main.go:3088`）。
- **ZST-R2-F7（P3）**：压缩期间发现仍会漏掉来源并移除正文（`internal/ingest/ingest.go:183`）。
- **ZST-R2-F8（P3）**：非规范命名且无 checkpoint 的保留事实使 OTel 归属永久不就绪（`internal/store/telemetry_ownership.go:218`）。
- **ZST-R2-F9（P3）**：失败记录损坏使整轮停止（`internal/store/source_failures.go:24`）。
- **ZST-R2-F10（P3）**：1 GiB 以上单行的压缩文件残行阻断整个会话域（`internal/session/rollout.go:119`）。
- **ZST-R2-F11（P3）**：9 处变异存活（移动时另一形态检查、`StartRun` 消失竞态、失败来源的 OTel 证据、重放标记跨代、OTel 清单边界计数、`PendingMissing`、压缩来源分块、失败 `retry` 判定、身份评估的兄弟检查）。
- **ZST-R2-F12（P3，主控由残余风险升级）**：坏文件常驻时 `watch` 每次轮询重扫并发 `scan_pending`；独立用量扫描改用 `Discover` 后，枚举错误由报错变为静默标记缺失。

裁决见修复边界第 17 至 22 条。

#### 📝 总结

第 1 轮的整轮冻结与归档问题已关闭；失败记忆的范围、OTel 撤回与呈现仍须修复。

完成门禁：NOT_VERIFIED

## Review — Round 3 — 2026-11-29

### 📋 第 3 轮复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Claude Opus 5.5，effort high，冷上下文只读新会话，请求号 `v080-fix-codex-zst-rereview-e11-a3`。作者为 Codex（a1、a2）与另一 Claude 会话（a3）；用户 2026-11-29 指定只用 Claude 与 Codex，Codex 额度不足以完成本轮评审，按「其他 harness 额度不足时新冷会话算独立评审」处理。
- **Reviewed state**：`47973047` 之上的未提交候选，160 个文件哈希在评审前后一致，2 个删除文件仍为缺失。
- **Method**：前两轮探针重跑，新增 5 组探针并与基线对照；19 处变异，6 处击杀，13 处存活，其中 7 处计入发现，其余等价、不可达或不单列。作者日志：全量 Go 30 个包、macOS 全套通过；1 GB 合成语料首扫 2 分 34 秒、二次 3.3 秒、峰值约 419 MB。
- **第 2 轮关闭**：除 F2 部分开放外全部关闭。

#### 🔴 必须修复

- **ZST-R3-F1（P2）**：收尾扫描忽略来源读取错误，`agentdeck run` 误报 exact（`cmd/agentdeck/main.go:4693`）；基线为退出码 1、`wrapper_cleanup_failed`。
- **ZST-R3-F2（P3）**：轮次进行中或取消后，不可读来源不再阻止新计 OTel（`internal/store/telemetry_ownership.go:205`）。
- **ZST-R3-F3（P3）**：失败且未评估的来源使归属就绪，可双计（`internal/store/telemetry_ownership.go:172`）。
- **ZST-R3-F4（P3）**：`SourceGone` 对 Claude 认 `.jsonl.zst`，且父级不是目录时永不移除（`internal/ingest/rollout.go:474`）。
- **ZST-R3-F5（P3）**：`usage rebuild` 中副本瞬时失败时丢失归位（`internal/usage/usage.go:840`）。
- **ZST-R3-F6（P3）**：六处变异存活（失败记录的 `Priority`、`session rebuild` 的 `NeedsRetry` 守卫与保存、会话域与 `watch` 的失败保存、`usage rebuild` 的失败记录）。

裁决见修复边界第 23 至 27 条。

#### 📝 总结

第 2 轮缺陷除一处窗口外已关闭；受管运行的精确性须修复。

完成门禁：NOT_VERIFIED

## Review — Round 4 — 2026-11-29

### 📋 第 4 轮复评

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Claude Opus 5.5，effort medium，冷上下文只读新会话，请求号 `v080-fix-codex-zst-rereview-e11-a4`。作者为 Codex（a1、a2）与另外两个 Claude 会话（a3、a4）；独立性依据同第 3 轮。
- **Reviewed state**：`47973047` 之上的未提交候选，163 个文件哈希在评审前后一致，2 个删除文件仍为缺失。
- **Method**：重跑第 3 轮探针；6 组新探针，其中符号链接两组与基线对照；8 处变异，3 处击杀；7 个包的定向测试通过。作者日志：全量 Go 30 个包、定向 race 通过，38 处变异击杀。
- **第 3 轮关闭**：F1 至 F6 全部关闭。

#### 🔴 必须修复

无 P0、P1、P2。

#### 🟡 建议改进

- **ZST-R4-F1（P3）**：目录不可列时，随后的扫描消耗归位机会，恢复后不归位（`internal/usage/usage.go:779`、`:793`）。
- **ZST-R4-F2（P3）**：来源根目录是符号链接时独立扫描不再读取，`agentdeck run` 误报 exact；基线会跟随（`internal/ingest/ingest.go` 的 `Discover`）。
- **ZST-R4-F3（P3）**：`Discover` 中 stat 失败来源的客户端、包装器传入 `homeAtStart` 两处没有测试保护。

裁决见修复边界第 28、29 条。

#### 📝 总结

主要行为成立，剩两项边界偏差与一项保护缺口。

完成门禁：NOT_VERIFIED

## Review — Round 5 — 2026-11-29

### 📋 第 5 轮复评

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读新会话，请求号 `v080-fix-codex-zst-rereview-e11-a5`。本轮增量（a3 至 a5）作者为 Claude。
- **Reviewed state**：`47973047` 之上的未提交候选，163 个文件 SHA-256 匹配。
- **Method**：隔离副本执行五个包的相关定向用例与六个探针；核对作者变异与全量日志（全量 Go 30 个包、定向 race 通过，59 处变异击杀）。
- **第 4 轮关闭**：F1、F2、F3 全部关闭。

#### 🔴 必须修复

无 P0、P1、P2。

#### 🟡 建议改进

- **ZST-R5-F1（P3）**：不可列目录长期存在时，同会话的无关副本每轮被重新打开（`internal/usage/usage.go:947`、`:2275`）。
- **ZST-R5-F2（P3）**：同名目录 `copy.jsonl/` 挡住有效的 `copy.jsonl.zst`（`internal/ingest/rollout.go:482`）。
- **ZST-R5-F3（P3）**：文件链接悬空时静默移除正文（`internal/ingest/ingest.go:232`、`internal/session/session.go:1076`）。
- **ZST-R5-F4（P3）**：悬空根使无检查点保留事实的归属就绪（`internal/store/telemetry_ownership.go:212`）。

裁决见修复边界第 30 至 32 条。

#### 📝 总结

主要行为成立，剩链接与归位范围的边界。

完成门禁：NOT_VERIFIED

## Review — Round 6 — 2026-11-29

### 📋 第 6 轮复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读新会话，请求号 `v080-fix-codex-zst-rereview-e11-a6`。本轮增量（a6、a7）作者为 Claude。
- **Reviewed state**：`47973047` 之上的未提交候选，165 个文件 SHA-256 匹配。
- **Method**：隔离副本执行自编探针与定向回归；全量 Go 30 个包、定向 race、85 加 27 处变异为作者材料。
- **第 5 轮关闭**：F2、F3、F4 关闭；F1 部分关闭。

#### 🔴 必须修复

- **ZST-R6-F1（P2，基线已有）**：未变化的 Claude v7 检查点使整个共享用量轮次失败（`internal/usage/usage.go:1813`、`source_pipeline.go:305`）。

#### 🟡 建议改进

- **ZST-R6-F2（P3）**：`agentdeck run` 期间悬空链接消失或恢复仍报告 exact（`cmd/agentdeck/main.go:4705`）。
- **ZST-R6-F3（P3）**：共享扫描与 serving 漏报只在会话索引中的已知来源（`internal/scanruntime/scanruntime.go:1117`、`serving.go:175`）。
- **ZST-R6-F4（P3）**：重放标记丢掉客户端维度（`internal/usage/usage.go:2329`）。

裁决见修复边界第 35、36 条。

#### 📝 总结

链接边界的主要行为成立，剩运行精确性、会话索引与客户端维度。

完成门禁：NOT_VERIFIED

## Review — Round 7 — 2026-11-29

### 📋 第 7 轮复评

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读新会话，请求号 `v080-fix-codex-zst-rereview-e11-a7`。本轮增量（a8）作者为 Claude。
- **Reviewed state**：`47973047` 之上的未提交候选，165 个文件 SHA-256 匹配。
- **Method**：隔离副本执行五个定向测试与一个自编探针；全量 Go、race、静态检查与 26 处变异为作者材料。R7-F2、R7-F3 为源码判定。
- **第 6 轮关闭**：F1、F4 关闭；F2、F3 部分关闭。

#### 🔴 必须修复

无。

#### 🟡 建议改进

- **ZST-R7-F1（P3）**：同名普通目录与稳定的悬空压缩链接并存时，`agentdeck run` 误降级（`internal/ingest/rollout.go:505`、`source_failure.go:128`）。
- **ZST-R7-F2（P3）**：已在运行的会话 `watch` 漏报新悬空的目录链接（`cmd/agentdeck/main.go:3494`、`internal/watch/watch.go:76`）。
- **ZST-R7-F3（P3）**：用量库打不开时，共享轮次跳过可读会话库的已知来源（`internal/scanruntime/scanruntime.go:1111`）。

裁决见修复边界第 37 条。

#### 📝 总结

主要行为成立，剩三处边角状态下的一致性缺口。

完成门禁：NOT_VERIFIED

## Review — Round 8 — 2026-11-29

### 📋 第 8 轮复评

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读新会话，请求号 `v080-fix-codex-zst-rereview-e11-a8`。本轮增量（a9）作者为 Claude。
- **Reviewed state**：`47973047` 之上的未提交候选，165 个文件 SHA-256 匹配。
- **Method**：隔离副本执行 run、watch、双索引降级、循环根链接与 OTel 定向用例，并以探针复现 F1；全量 Go、race、静态检查与 23 处变异为作者材料。
- **第 7 轮关闭**：F1、F2、F3 关闭。

#### 🔴 必须修复

无。

#### 🟡 建议改进

- **ZST-R8-F1（P3）**：有效的 `x.jsonl.zst` 掩盖同名目录 `x.jsonl` 的枚举失败，目录下已入库的来源被当作消失（`internal/ingest/ingest.go:269`）。
- **ZST-R8-F2（P3）**：`TestUnreadableRolloutRoundKeepsOwnedOTelUsage` 的普通轮次不再覆盖清单接纳之后的取消（`internal/scanruntime/rollout_failure_test.go:133`）。

裁决见修复边界第 39 条。

#### 📝 总结

剩一处同名边角与一处测试缺口。

完成门禁：NOT_VERIFIED

## Review — Round 9 — 2026-11-29

### 📋 第 9 轮复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Claude Opus 5.5，effort medium，冷上下文只读新会话，请求号 `v080-fix-codex-zst-rereview-e11-a9`。本轮增量（a10）作者为另一个 Claude 会话；Codex 周额度只剩 3%，其他 harness 按用户要求不再派发，因此使用同 harness 的冷会话。第 5 至 8 轮由 Codex 评审。
- **Reviewed state**：`47973047` 之上的未提交候选，165 个文件 SHA-256 匹配，清单摘要 `9e86df2bac3b799a8864044e3f2a6a94505c389f79d3ce8d22c957e3882dcdd1`。
- **Method**：隔离副本执行 `internal/ingest`、`internal/store` 整包，`internal/scanruntime` 与 `cmd/agentdeck` 定向用例，20 组自编探针与 5 处自编变异（2 处击杀、2 处等价、1 处无效不计）；全量 Go、race、静态检查与作者变异为作者材料。
- **第 8 轮关闭**：F1、F2 关闭。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

不可列目录有独立标识，各消费者不受影响；恢复可列后正确移除；旧失败记录一次扫描即清除；取消用例断言清单已接纳。

#### 📝 总结

修复审定通过。

完成门禁：NOT_VERIFIED

## Review — Round 10 — 2026-11-29

### 📋 合入 main 的集成评审

📊 总分 9.5/10

✅ Verdict: PASS

- **Reviewer**：Claude Opus 5.5，effort low，冷上下文只读新会话，请求号 `v080-fix-codex-zst-integration-review-e11-a1`。冲突由 Claude Code 主控解决。
- **Reviewed state**：未提交的合并，source `58cee8a73f2dccd6afd02c0b2f0cabb31e25e67e`，target `main` `faeb8ab80d4cfbd8ba171eb430844953b51d01b6`，共同基线 `47973047`，候选 tree `a045d59a3ecb8819863be901099ec3018a1ef065`。
- **Operation**：三方合并，一处冲突（`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift`），两侧行为都保留。
- **Method**：重做自动合并并与候选逐行比较；隔离副本运行 vet、`backup`、`doctor`、`store`、`watch`、`ingest` 整包与 `desktop`、`scanruntime`、`cmd/agentdeck` 筛选用例（直接调用 `go test`，未经 `scripts/run-go-test.sh`）；Swift 只读。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

schema 39 与失败缓存设置、备份恢复、额度采样与会话估值对保留事件的读取、桌面健康与订阅字段、扫描发布与本地额度触发互不冲突；7 个重叠文件没有丢失任一侧内容。

#### 📝 总结

合入后的内容审定通过；本节是候选 tree 之外唯一的后续改动。

完成门禁：NOT_VERIFIED

## Review — Round 11 — 2026-11-29

### 📋 CI 修复复评

📊 总分 9/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort low，冷上下文只读，请求号 `v080-fix-codex-zst-ci1-review-e11`。增量作者为 Claude Code 主控。
- **Reviewed state**：`115c775162f82255e2b4c4acd372da5253ea90c4` 之上的未提交增量，`git diff` 输出 SHA-256 `ef9eccaa1805b661b45b4616c96d9c6a12ab35f5243502b0617366bb2df53225`。
- **触发**：PR #93 的 go_checks 中 `TestRunWithUnreadableSourceIsExactOnlyWhenProvenUnchanged/claude_existing` 失败；本机复现为 `exact run overlap: database is locked`（修复边界第 40 条）。
- **Method**：只读核对 `StartRun` 的语句顺序、写锁时机、启动路径的其他读取与测试。

#### 🔴 必须修复

无。产品改动的归属语义与原实现等价，启动路径没有其他先读后写。

#### 🟡 建议改进

- **ZST-CI1-F1（P3）**：新用例靠定时器制造竞争，启动被暂停超过 300 ms 时旧实现也能通过。

#### 📝 总结

处理：用例改为先由不提交的持锁事务断言第一条语句就遇到锁，不依赖时间；再断言提交后能继续。旧实现 5 次全部失败，修复后 10 次全部通过。改动只在测试，由 PR 上的 GitHub Codex 评审确认。

完成门禁：NOT_VERIFIED

## Review — Round 12 — 2026-11-29

### 📋 PR #93 的 GitHub Codex 评审

📊 总分 9/10

✅ Verdict: FAIL

- **Reviewer**：GitHub Codex（`chatgpt-codex-connector`），在 PR #93 上评审。增量作者为 Claude Code 主控。
- **Reviewed state**：`8f2aaab2adfb019a7f4ea807a4a69e57b35a99a9`（Round 11 的处理已提交）。

#### 🔴 必须修复

- **ZST-PR93-F1（P2）**：重建时瞬时读取失败的未变化来源，后续扫描判为未变化而跳过，失败记录与健康警告一直保留，库存仍被确认（`internal/usage/usage.go:738`）。

#### 🟡 建议改进

无。Round 11 的 ZST-CI1-F1 不再提出。

#### 📝 总结

主控复现成立：用量与会话索引各 4 个子用例（普通与压缩来源、独立扫描与共享轮次）在原实现全部失败。处理见修复边界第 41 条：用量重建记录待重放，会话重建在保留的检查点上标记待完整读取。撤销任一侧改动，对应用例失败；把会话侧的标记扩大到内容失败，既有用例失败。对修复后提交的评审由 PR 上的 GitHub Codex 给出。

完成门禁：NOT_VERIFIED

## Review — Round 13 — 2026-11-30

### 📋 PR #93 的终轮复评

📊 总分 9.5/10

✅ Verdict: PASS

- **Reviewer**：GitHub Codex（`chatgpt-codex-connector`），在 PR #93 上评审。Round 11 与 12 之后的增量作者为 Claude Code 主控。
- **Reviewed state**：`07c298185bbc649277e921ff80b50bbf15610d8a` 与其后的 `5b76aeda34bd84e6d44cf7e095b045d99b297de4`，两次都没有发现主要问题。
- **Method**：对 PR 全部差异的静态评审，不执行测试。

#### 🔴 必须修复

无。ZST-PR93-F1 在 `07c29818` 中关闭；Round 11 的 ZST-CI1-F1 在 `8f2aaab2` 中关闭。

#### 🟡 建议改进

无。

#### 📝 总结

主控核对：`07c29818` 上 `ingest`、`usage`、`session`、`store`、`scanruntime`、`watch`、`doctor`、`cmd/agentdeck` 整包与 vet 通过。PR 的 CI 在 `07c29818` 上只有 Go race 分片 0 失败，原因是 `cmd/agentdeck` 整包超过 20 分钟上限而仍在前进（`main` 上该包为 1103 秒），没有用例失败或数据竞争。`5b76aeda` 只把 race 的单包上限改为 30 分钟，9 项检查全部通过。合并提交 `2bdc8303e49278f5227c8184256b41b987290b97`，tree `decec36a81e6a2ea85e41b61c910ee9c1fed952f`，等于 `5b76aeda` 的 tree。

完成门禁：VERIFIED（`fix:codex-compressed-rollouts`，4/4）
