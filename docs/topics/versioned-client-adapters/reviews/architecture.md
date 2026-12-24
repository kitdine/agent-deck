---
status: active
topic: versioned-client-adapters
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [VCA-R1-F1](requirements.md) · P1　四项决定仍可被当成待选方案，任务执行者可取消格式提示或继续删除缩短文件的历史。处置：OPEN

- [VCA-R1-F2](requirements.md) · P1　把 rollout 写成唯一事实源并把同会话互斥一概视为等额接管。处置：OPEN

- **VCA-R1-F4 · P1**　位置 `architecture.md:20-27,134-138,337-345`。只修直接 EXISTS 仍会串客户端。Claude 的 UUID 与 Codex 线程相同会进归一化证据集合，直接查询为假后仍命中。路径子串优先于事件也会把 HOME 位于 .codex/sessions/ 下的 Claude 库错填为 Codex。
  - 依据 `internal/store/telemetry_ownership.go:173-194`、`internal/store/telemetry.go:484-489`、`internal/store/store.go:89`。
  - 建议修复　同时限定证据集合的会话号和路径推断。迁移核验实际根和唯一事件客户端，歧义不能冒充已证实的 Codex。补大小写、嵌套根、空客户端反例。修正 session_metadata 主键还含 source_path 的描述。
  - 处置：OPEN

- **VCA-R1-F5 · P1**　位置 `architecture.md:294-316`。通用删除排除了 codex:response:*。重写后唯一原生响应消失时，账本仍剔除旧表示并删除无候选事件，只改通用路径挡不住。
  - 依据 `internal/usage/usage.go:1954-1957`、`internal/usage/codex_response_ledger.go:360-400,511-519`。
  - 建议修复　把响应账本和表示证据纳入任务 5，区分删除、继承改判及双写接管。验证单表示删除、强制重放、原键恢复和另一副本接手后恰有一笔。
  - 处置：OPEN

- **VCA-R1-F6 · P1**　位置 `architecture.md:143,229,277,302-321`。旧式 Codex 键包含模型和累计快照。改写同一笔的累计值会产生新键，旧键脱离后两笔并存。改写恰逢解析升级时旧误计又会永久保留。空库重建也不可能恢复已删除记录，C4 缺少共同历史前提。
  - 依据 `internal/usage/usage.go:2299-2311`、`internal/usage/ingestion_statements.go:13-14`、`requirements.md:58-62,107`。
  - 建议修复　规定可证实的异键更正与无法配对时的冲突处理，保留可重审证据。以同一历史账本比较增量和重放，覆盖累计改变、修订与截断同轮、再次恢复，不得靠删除历史解冲突。
  - 处置：OPEN

- **VCA-R1-F7 · P1**　位置 `architecture.md:153-170,218-232,347,371-386`。逻辑键能写入文本列，但缺少数据库上界、复验、提交完成条件与会话域游标落点。仅写 adapter_cursor 无法证明覆盖完成。固定容器名也未界定库替换后同号会话的隔离。
  - 依据 `internal/scanruntime/serving.go:26-41`、`internal/store/source_coverage.go:208,272`、`internal/store/store.go:85`、`docs/topics/incremental-ingest/architecture.md:17-23,40`、`docs/topics/opencode-support/architecture.md:181-182`。
  - 建议修复　T1 定义容器身份、快照代际、分域枚举、上界编码、读取和提交前复验接口，明确哪些域不建行。T2 接入覆盖事务及后续迁移，T3 提供库证据。用同大小变化、换库同号、失败重启验证。
  - 处置：OPEN

- **VCA-R1-F8 · P1**　位置 `architecture.md:230,246-270,396-398`。C5 无条件跳过未变容器，会吞掉强制、修订和迟到证据重放。MarkReplay 只接受单键，未规定如何从会话选齐主日志与伴随文件，单个原因也没有合并顺序。
  - 依据 `docs/topics/claude-compact-usage/architecture.md:180-185`、`internal/usage/codex_signals.go:11-21`、`architecture.md:275-278`。
  - 建议修复　先判定强制、恢复、选择性修订及证据变化，再准许跳过。规定会话到来源集的责任、仅用量过滤、失败保留标记和成功清除，验证两个同客户端会话仅重放受影响者。
  - 处置：OPEN

- **VCA-R1-F9 · P1**　位置 `architecture.md:181-192,204-211`。第一条完整记录不等于首个有效 session_meta。已有夹具中完整 event_msg 后跟半条元数据，按表会被提前记为无法识别；Claude 任意字符串 type 又会放过整份异构日志。
  - 依据 `docs/specs/cli-design.md:1670-1676`、`internal/usage/source_identity_test.go:169-178`、`internal/ingest/source_failure.go:184-200`。
  - 建议修复　定义有界结构证据、未定到可判的条件与混合记录处理，区分未知记录和整源异构。缓存指纹纳入可识别格式集合与修订，补前导记录、半行续写、同 type 异构及新增格式解缓存用例。
  - 处置：OPEN

#### 🟡 建议改进

- [VCA-R1-F3](requirements.md) · P3　总版本数和缺请求号记录的最大最小版本不能证明全部 15 版均缺号。处置：OPEN

#### 🟢 优点

保留既有键拼写，区分用量 16、会话 6/7 与 Antigravity 读取版本 6。额度只登记三家，不侵入 T7。

#### 📝 总结

独立评审者为 Codex GPT-6.3 Astra，medium。采用冷上下文静态对照、数据流追踪和反例推演。上述问题修订后需复评。

Reviewed state 为 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，目录 `docs/topics/versioned-client-adapters/`。

- `requirements.md` 1c6e833f007134af648cb24868ad3d45aa11bc72
- `architecture.md` f3d6925917cfdf997eb1749aff8da51b6366eb0b
- `ux/cli.md` 4bddb25f7b61e3a101c110994e285f3af480b1db
- `ux/menubar-health.md` 6faa309959b2d6fbe856a35129b54c4226bff0ab
- `tasks.md` d5c72c6ac4662f7be3ea9061f2d4f6e89f5d9264

`git hash-object` 核对上述五份文件，退出码 0，全部匹配。`python3 scripts/check-docs.py` 退出码 0，仅证实结构。核对版本契约、下游草稿、仓库源码及作者脱敏测量汇总，未重跑采样、测试套件、原型或原生渲染，未访问真实状态及客户端数据，未执行 CEv1 门禁。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **VCA-R2-F1 · P1**　位置 `docs/topics/versioned-client-adapters/architecture.md:146-162`（连带 `docs/topics/versioned-client-adapters/requirements.md:65`、`docs/topics/versioned-client-adapters/tasks.md:119-125`）。
  - 风险：新增的逐笔遥测替代规则在旧式 `token_count` rollout 或无 `response_id` 的 OTel 观测上会产生永久双计或永久暂缓阻塞。规则同时要求（1）仅当观测非空 `response_id` 匹配原生响应摘要或存在一对一请求映射时才可配对，（2）元数据不再阻止等待期后的 OTel 入账，（3）「无法排除重叠的另一表示也暂缓，已证独立的笔数可正常入账」。但真实样本中近四成 Codex rollout 仅含旧式 `token_count`（无 `response_id`、`request_id`），且现行 OTel 解码允许空 `response_id`。一旦该类线程同时存在 OTel 与旧式 JSONL，无论谁先到达都无法建立逐笔配对，既缺乏区分「无法排除重叠」与「已证独立」的可判定条件，也会导致普通 Codex 会话被永久暂缓并持续部分覆盖，或在放行「未覆盖继续计入」时双计两倍用量。
  - 依据：`internal/telemetry/decode.go:40-41,163-164`（`response_id`、`request_id` 可为空）；`internal/usage/usage.go:2299-2311,2394-2403`（旧式 `token_count` 无 `response_id`/`request_id`）；`internal/store/telemetry_ownership_test.go:70` 与 `internal/telemetry/ownership_test.go:130-195`；测量汇总 `codex_stats.json`（193 个全读文件中 76 个仅有 `token_count`）与 `core_db_stats.txt`（26,638 条 `jsonl_owned` 观测横跨 542 线程）。
  - 建议修复：显式区分「具备响应/请求身份的可逐笔配对线程」与「存在无法按笔配对的旧式 `token_count` JSONL 事实或无 `response_id` OTel 观测的线程」：对已存在同线程旧式 JSONL 事实的情形明确防重退路（阻断同线程未配对 OTel 晋升而非静默双计，且不因纯元数据撤回已计 OTel），同时给出「已证独立（如分页缺口且无未配对旧式事件）」与「无法排除重叠（暂缓）」的可代码判定条件；同步修正 `requirements.md:65` 措辞与任务 4 夹具，并将结果通报 I3 统一查询谓词。
  - 处置：OPEN

- **VCA-R2-F2 · P1**　位置 `docs/topics/versioned-client-adapters/architecture.md:312`（连带 `docs/topics/versioned-client-adapters/tasks.md:133-138`）。
  - 风险：原生响应账本的「不撤回」设计存在两处具体数据正确性反例。（1）仅在「最后一个候选缺席时」转为历史，但当同一响应同时拥有执行表示（`codexExecution`）和无用量或未匹配请求的 `codexGuardian` / `codexRawProof` 表示时，改写删除唯一执行表示并不满足「最后一个候选缺席」；`settleCodexResponse` 仍会继续结算剩余候选，导致 `measured` 从 `true` 翻为 `false`，经 `codexMeasuredSQL` 将已计用量静默清零。（2）规则称「历史证据可排重、重审，不能充当新的活跃执行」，但 `settleCodexResponse` 对 Guardian 计量的前提是 `len(executions) == 0 && len(guardians) == 1`；若转为历史的执行表示不进入 `executions` 集合，迟到的 Guardian 会在保留的历史执行行之外新生成一条 `measured=true` 的 Guardian 行，造成双计，或触发 `publishCodexLedger` 清理差异键；同时未明确历史响应行的 `source_path` 是保留原路径还是改挂 `detached:`，以及其与 `codexDigestsForSource` 的交互。
  - 依据：`internal/usage/codex_response_ledger.go:19-20`（`codexMeasuredSQL`、`codexExecutionSQL`）、`internal/usage/codex_response_ledger.go:257-262`（`len(executions) == 0 && len(guardians) == 1`）、`internal/usage/codex_response_ledger.go:356-400`（`publishCodexResponses` 在 `p.reset` 下剥离同源表示）、`internal/usage/codex_response_ledger.go:514-519`（按 `events` 差集执行 `DELETE FROM usage_events`）。
  - 建议修复：明确触发历史保留的条件为「缺失导致原已计入的执行测量或归属无法由任何存续活跃表示等价承接」（而非仅最后一个候选缺席）；明确历史执行表示在 `settleCodexResponse` 中参与排重与阻止 Guardian 二次计量，并规定历史响应行的 `source_path` 归属（原路径或 `detached:`）及 `codexDigestsForSource` / 原键恢复的准确行为；在任务 5 补「执行表示被删但无用量 Guardian 仍存」和「执行转历史后迟到 Guardian 到达」两项反例。
  - 处置：OPEN

- **VCA-R2-F3 · P1**　位置 `docs/topics/versioned-client-adapters/architecture.md:305-307`（连带 `docs/topics/versioned-client-adapters/tasks.md:133-138`）。
  - 风险：旧式 Codex 异键更正的证明条件在结构上无法满足，且冲突暂缓缺少范围边界与重试终止条件，会造成来源永久冻结或无限重读。（1）第 306 行针对「旧式 Codex 的模型或累计快照变化会产生新键」要求证明同一执行时「有相同的稳定请求标识且有明确修订证据」，但旧式 `event_msg/token_count` 既无 `response_id` 也无 `request_id`，该条件永假，导致所有旧式累计改写全部落入第 307 行的暂缓分支。（2）第 307 行未界定「缺项与新项可能是一次换键」的判定域（例如限定在受改写影响的回合/范围，而非整个文件的新增回合），若旧文件删掉一笔早期记录后又追加正常新回合，整个来源的写入与游标都会被冻结，阻断后续全部新用量。（3）对已改写且不再变化的旧式文件，第 307 行同时要求「暂缓该来源写入与游标」「部分覆盖、定向重试」，既未说明定向重试如何在文件未变时停止（防止每次扫描或 `watch` 反复重读同一文件），也未定义其部分覆盖对应的健康/诊断原因词表。
  - 依据：`internal/usage/usage.go:2299-2311,2394-2403`（旧式 `token_count` 仅含时间戳、回合、模型和两份用量快照，无稳定请求标识）；`internal/ingest/source_failure.go:184-224` 与 `apps/macos/AgentDeckShared/DesktopWire.swift:1814-1826`（现有来源失败词表不含「异键更正待核」原因）。
  - 建议修复：删除对旧式 `token_count` 不可能存在的「稳定请求标识」要求，将其限定在具备请求/响应 ID 的记录族（或明示旧式无 ID 记录不可自动异键更正、须按冲突隔离）；把「可能换键」的冲突范围收紧到受改写影响的回合/锚点区间，避免未冲突的新增回合被一并冻结；为待核来源定义按代际缓存的停止重读规则（文件代际或新证据变化前不反复重试、不触发 `watch` 循环）并明确对外上报的既有或新增原因码。
  - 处置：OPEN

- **VCA-R2-F4 · P1**　位置 `docs/topics/versioned-client-adapters/architecture.md:196,214`（连带 `docs/topics/versioned-client-adapters/tasks.md:160-163`）。
  - 风险：将空白文件（0 字节或纯空白的明文 `.jsonl`）一律归为 `Undecided` 并规定「不认证完成」，会永久破坏覆盖完成与 OTel 结算。现行实现仅对 0 字节压缩 `.jsonl.zst` 报 `rollout_truncated_or_empty`，而对 0 字节明文 `.jsonl` 正常提交 `cursor=0, size=0` 并认证覆盖 `complete`。若按第 196 行对稳定 EOF 的空明文文件「不认证完成」，则 `FinishInventory(..., "complete")` 必然返回 `ErrCoverageIncomplete`，使整个扫描永久处于 `partial`（`source_coverage_partial`），并因 `telemetryInventoryBoundary` 要求全部检查点为 `complete` 或 `failed` 而永久阻断所有 Codex OTel 观测晋升与完整桌面快照发布。
  - 依据：`internal/ingest/rollout.go:352-355,398-410`（明文 0 字节文件在 EOF 正常返回且 `end == src.Size`）；`internal/store/source_coverage.go:270-276`（任一检查点非 `complete` 时 `FinishInventory` 返回 `ErrCoverageIncomplete`）；`internal/store/telemetry.go:274-277`（`telemetryInventoryBoundary` 要求全员 `complete` 或 `failed`）。
  - 建议修复：区分「尾部存在未闭合半行（`cursor < size`，本就保持 `pending` 不认证完成）」与「稳定 EOF 的空或纯空白明文 `.jsonl`（`cursor == size`，无未闭合半行也无异构记录）」：后者不报 `source_format_unrecognized`、保留空 `format_id` 以便增长后重新识别，但按现行行为认证该空代际覆盖 `complete`，避免单个空文件永久锁死全库覆盖与遥测结算。
  - 处置：OPEN

#### 🟡 建议改进

- **VCA-R2-F5 · P2**　位置 `docs/topics/versioned-client-adapters/architecture.md:240-257`（连带 `docs/topics/versioned-client-adapters/tasks.md:80,187`）。
  - 风险：新增的 `LogicalSnapshot` 接口存在两处契约自相矛盾，且与 T2 落表位置未对齐。（1）`Enumerate(ctx, Domain, fn)` 仅封装外部只读数据库快照、不接收 AgentDeck 存量来源键，却在第 253 行要求其产出「经完整清单确认的缺席处理项」，在签名上无法实现，且若把永久删除的会话反复塞入清单检查点会导致 `source_domain_checkpoints` 膨胀。（2）第 256 行要求 `Revalidate`「无法排除换库、过期或晚变则失败」，但对 WAL 模式的活动 OpenCode 数据库，T3 的只读事务本身提供 MVCC 一致快照；并发追加到 WAL 的正常写入属于「晚变」却不破坏已捕获快照，若 `Revalidate` 对正常并发写入报错，活跃使用 OpenCode 期间扫描将持续失败。（3）第 255 行要求 T2 迁移新增 `session_sources.adapter_cursor` 列，但 T2 当前设计（`docs/topics/incremental-ingest/architecture.md:23`）改为在会话库新建独立逻辑游标表而非改 `session_sources`。
  - 依据：`docs/topics/versioned-client-adapters/architecture.md:240-257`；对比 `docs/topics/opencode-support/architecture.md:62-68` 与 `docs/topics/incremental-ingest/architecture.md:23`。
  - 建议修复：将缺席检测明确为调用方以完整 `Enumerate` 存活集合对照本地已存 `(client, lineage)` 来源键的差集（与文件来源缺失保留机制同构），不塞入 `Enumerate` 输出；将 `Revalidate` 的拒绝条件限定为库谱系替换、快照读视图失效/损坏、取消或轮次代际失配，明确放行不破坏 MVCC 快照的并发后续 WAL 追加；并与 T2 统一会话逻辑游标的落表位置。
  - 处置：OPEN

- **VCA-R2-F6 · P2**　位置 `docs/topics/versioned-client-adapters/architecture.md:281-290,323,331`（连带 `docs/topics/versioned-client-adapters/tasks.md:80,99-100`）。
  - 风险：`MarkReplay` 与 `MarkSessionReplay` 的会话域持久化和事务边界不自洽。两个函数均接受 `(ctx, tx *sql.Tx, ..., domain Domain, reason)` 并要求「空集合保留会话待办，后发现时展开」「事务中按域和目标幂等合并标记，所有依赖完成后才按捕获代条件清除」。但第 323 行仅在核心库（`agentdeck.sqlite3`）新建待办表，第 331 行明确「T1 不迁移会话库（`sessions.sqlite3`）」。单事务 `*sql.Tx` 无法跨两个 SQLite 库原子提交或清除，而既有 `session_sources` 既无会话级空集合占位行，也无原因集与代号列，导致 `DomainSession` 的接口契约在 T1 落地时无法满足。
  - 依据：`internal/store/store.go:85`（`session_sources` 仅以 `source_path` 为主键，无待办原因集与代号）；`docs/topics/versioned-client-adapters/architecture.md:281-290,323,331`。
  - 建议修复：明确将 T1 落地的持久待办表与 `MarkReplay`/`MarkSessionReplay` 的原子事务边界限定在 `DomainUsage`（或拆分为明确绑定目标库的接口），对 `DomainSession` 明确 T1 仅支持既有已存来源检查点失效、空集合会话待办与代际清标延至 T2 会话库迁移后启用，避免接口文档承诺跨库原子性或不存在的会话库表。
  - 处置：OPEN

- **VCA-R2-F7 · P2**　位置 `docs/topics/versioned-client-adapters/architecture.md:326-331`（连带 `docs/topics/versioned-client-adapters/tasks.md:98-105`）。
  - 风险：迁移回填依赖「可用的受信 HOME 根参数」并要求在任务 3 测试「嵌套在 `.codex/sessions` 下的 HOME 仍正确识别 Claude」，但现行 `store.Open(ctx, stateRoot)` 与 `migrations.go` 的 `migration.apply(context.Context, *sql.Tx)` 均无 `home` 参数。若未定义向迁移传入可选受信 HOME 的显式接口，实现者要么被迫在 `store` 内隐式调用 `os.UserHomeDir()`（破坏隔离测试与 `AGENTDECK_ACCEPTANCE_ACCOUNT_HOME` 边界），要么无法完成 625 个无事件旧行的路径根校验。此外，当迁移期间无 HOME 参数时，基准库中 494 个活跃无事件 Claude/Codex 来源会留下 `client IS NULL`；第 330 行仅写「后续已验证发现再补齐」，未明确无变化来源补齐 `client`/`source_kind` 必须走仅元数据更新而不重读正文，否则升级首扫将触发 494 次额外读正文并违反 AC1。
  - 依据：`internal/store/store.go:442`（`func Open(ctx context.Context, stateRoot string)`）；`internal/store/migrations.go:17,757`（`apply func(context.Context, *sql.Tx) error`）；测量汇总 `core_db_stats.txt`（活跃无事件行：Claude 429、Codex 65、Antigravity 27；退役无事件行：Claude 129、Codex 2）。
  - 建议修复：在架构与任务 3 中明确传入受信 HOME 的具体边界（例如新增可选的 `OpenWithOptions` / 显式回填函数，或明确 `store.Open` 迁移本身不读环境 HOME、仅用事件与保留形/身份回填，根路径回填由持明确 `home` 的扫描/迁移入口执行，并禁止 `store` 包直读 `os.UserHomeDir()`）；同时明确无变化发现补写 `client`/`source_kind` 走 `checkpointOnly` 路径，不触发正文重读且不破坏 AC1。
  - 处置：OPEN

#### 🟢 优点

- 第 1 轮的 F1–F9 均给出了实质性机制补齐：来源身份层次清晰、保留了既有键拼写以避免重写 5.5 GB 索引库、将 `session_metadata` 主键修正为 `(source_path, client, session_id)`、失败缓存纳入了候选格式集合与识别版本、重放原因合并顺序明确、并补齐了 C4 共同历史前提与额度只读登记。
- 明确了用量专用来源（如 T8 `sidecar` 与 T3 `db-session`）不在会话域伪造空行，防止污染会话搜索索引与覆盖检查点。
- 为 T2、T3、T8、I3 明确划分了边界与契约测试套件 `internal/ingest/adaptertest` 的黑盒验证方式。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker，Antigravity / Gemini 4 Neon（XHigh），未参与起草或修复。逐项核对第 1 轮发现、对照仓库源码与测量汇总、对新增遥测替代/原生账本/异键更正/数据库快照/重放/格式识别做反例推演，并逐一比对 T2、T3、T8、I3 当前草稿的接口。
- Reviewed state：分支 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：
  - `docs/topics/versioned-client-adapters/requirements.md` `cd7a079e033d3026939dd4ffeafad96631e0d1c8`
  - `docs/topics/versioned-client-adapters/architecture.md` `735ac8718cbc1766b040a3aeaa4230997803b202`
  - `docs/topics/versioned-client-adapters/ux/cli.md` `b684c214fd0b2853d0c0f083a16573c30707c7c2`
  - `docs/topics/versioned-client-adapters/ux/menubar-health.md` `2b04b01eb6c88fdfc14cdadb53a1d0de42d4c4ca`
  - `docs/topics/versioned-client-adapters/tasks.md` `477dc479098b781cebc319287b729442c14e3635`
- 证据命令与退出码：`git hash-object` 核对 5 份文档均匹配（退出码 0）；`git diff --check`（退出码 0）；`python3 scripts/check-docs.py`（退出码 0）；`bash scripts/check-topic-docs.sh versioned-client-adapters`（退出码 0）。
- 下游接口待对齐清单（非本专题独立缺陷但须跨专题同步）：（1）T8 仍用 `claude:<sessionId>:call:<requestId>`，需与 T1 的 `claude-call:<b64url(session)>:<b64url(request)>` 统一；（2）T2 仍对照 T1 R1 `f3d69259` 自建更正映射表且计划在会话库建独立游标表，需与 T1 R2 的建表归属与落表位置同步；（3）T2/T3 仍按双域提交 OpenCode 逻辑覆盖且 T3 第 67 行将库血缘区分指回 T1，需同步为仅用量域覆盖及由 T3 实现谱系证明；（4）I3 仍按 `(client='codex' OR client IS NULL)` 建 `usage_source_files` 查询索引，须在 `VCA-R2-F1` 敲定后重锚生产 SQL 与性能基准。
- 未覆盖范围：未执行 Go 或 Xcode 测试套件，未访问真实状态目录或客户端目录，未执行 CEv1 门禁。

#### 上轮发现处置

- **VCA-R1-F1**：CLOSED。已清除所有待选方案与反向分支，锁定 D1–D4。
- **VCA-R1-F2**：CLOSED。已区分会话互斥与逐笔替代、移除纯元数据撤回触发器并补充双向表驱动预期；新方案在旧式无 `response_id` 路径上的缺口另记为 `VCA-R2-F1`。
- **VCA-R1-F3**：CLOSED。`docs/topics/versioned-client-adapters/architecture.md:208` 已将 `item_completed` 限定为 831 中 829 的文件级共现，不再推断逐条等价或引入版本。
- **VCA-R1-F4**：CLOSED。`docs/topics/versioned-client-adapters/architecture.md:27,144,150,326-330` 已补齐归一化集合/孤儿/触发器等全部归属路径的客户端限定、修正 `session_metadata` 主键为 `(source_path, client, session_id)`、改用事件优先与严格根段边界回填并禁止空值充当 Codex 证据；迁移 HOME 参数接口与无变化回填规则缺口另记为 `VCA-R2-F7`。
- **VCA-R1-F5**：CLOSED。`docs/topics/versioned-client-adapters/architecture.md:312` 已将 `publishCodexResponses` 等四个原生账本入口纳入不撤回与任务 5；新设计中非最后候选消失与历史表示遇 Guardian 的反例另记为 `VCA-R2-F2`。
- **VCA-R1-F6**：CLOSED。`docs/topics/versioned-client-adapters/architecture.md:229,302-310` 已补齐 C4 共同历史前提、异键更正映射表、并发升级与冲突暂缓机制；新规则对旧式 `token_count` 要求不存在的稳定请求标识及重试/冻结边界问题另记为 `VCA-R2-F3`。
- **VCA-R1-F7**：CLOSED。`docs/topics/versioned-client-adapters/architecture.md:235-258` 已定义容器谱系、快照代际、分域枚举、令牌编码、读取、复验与覆盖提交条件；新接口 `Enumerate` 缺席项签名与 `Revalidate` 对 WAL 并发写的冲突另记为 `VCA-R2-F5`。
- **VCA-R1-F8**：CLOSED。`docs/topics/versioned-client-adapters/architecture.md:230,280-291` 已修正 C5 跳过前置顺序、增加 `MarkSessionReplay` 与依赖闭包、规定原因合并顺序与按代清标；`DomainSession` 跨库落表不一致另记为 `VCA-R2-F6`。
- **VCA-R1-F9**：CLOSED。`docs/topics/versioned-client-adapters/architecture.md:190-215` 已引入有界结构归约、前导记录与半行续写处理、严格 Claude 结构条件及含候选格式集合的失败缓存指纹；空明文文件判 `Undecided` 阻断完成覆盖的新问题另记为 `VCA-R2-F4`。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **VCA-R2-F1（续） · P1**　`docs/topics/versioned-client-adapters/architecture.md:140-146,153,164,367,454-458`，连带 `docs/topics/versioned-client-adapters/requirements.md:63-64,111` 和 `docs/topics/versioned-client-adapters/tasks.md:122-124`。
  - 真实触发场景。冻结库的两条 `pending` 均无响应、请求和尝试 ID，按执行线程各自已有 18、909 条旧键正用量事实，原文件均有带正用量的原生响应结构。另有 26,636 条 `jsonl_owned` 分属 542 个有正量来源事实的线程。旧状态不应回填为新冲突。正常新观测仍会出现相同的无 ID 形态。反向顺序可由先有元数据或缺页、OTel 满足等待期后已计、再补齐 rollout 并继续写入产生。冻结库未见这 410 条已计 OTel 与正量旧键重叠，反向顺序只认定为可达。
  - 风险。第 145 行给 JSONL 先到的未配对 OTel 记 `usage_evidence_conflict` 并共用待核规则。第 367 行要求 `failed`、`partial` 且未解差异阻断 A1。未区分仅抑制未计观测的终态与实际未决的计量冲突。照此执行，正常双写可以永久部分覆盖。若 OTel A 已计，随后写入 JSONL A、B，再追加 C，OTel 缺请求及响应身份，亦无可对照的回合或执行区间。第 144 行需要双方范围证据，第 145 行只说继续提交已证独立的回合。未给出该流可获得的边界，单个 A 因而可让 B、C 一直待核。若直接放行同线程异键，又无法排除把 A 计两遍。
  - 依据。`internal/telemetry/decode.go:39-62,163-169` 的观测键只识别投递，未提供与 rollout 共享的回合区间。`internal/usage/usage.go:2274-2311,2383-2402` 先归约累计差且跳过零量。`internal/usage/codex_rollout.go:584-609,834-835,902-906` 再消除双写。`internal/store/telemetry.go:268-275,477-515`、`internal/store/telemetry_ownership.go:120-130` 与 `internal/telemetry/ownership_test.go:137-190` 表明主线会终结 JSONL 已有时的遥测防重，并继续接收后续 JSONL。新规则必须保留已计 OTel，不可恢复整线程撤出。
  - 建议修复。把未计观测的兼容抑制与可能漏计的真实差异分开，明确条件、终态、覆盖和重新判定触发。按已提交执行证据给出可实际取得且能证明不重叠的范围和续写边界，证明不足只隔离对应的疑义集合。明确已核对或已抑制的候选是否继续参与后续比较。加测无 ID 观测对多回合原生及旧式 JSONL 的两种顺序、后续纯追加、重启和无变化扫描，逐次断言哪些计入、哪些仍待核及何时允许完整覆盖。不能把同额、到达先后或时间接近当成等价证据。
  - 处置：OPEN

- **VCA-R3-F2 · P1**　`docs/topics/versioned-client-adapters/architecture.md:266-288,426,432-434`，连带 `docs/topics/versioned-client-adapters/tasks.md:80,190-193`。零成员时公共接口无法交付和复验容器证据。
  - 真实触发场景。OpenCode 安装后已建表，首次 CLI 扫描仍无会话，进程退出后才出现首批消息。另一个路径是同一已证库最后一个会话被删除。两者的用量域都可能枚举零项，会话域按设计也为空。冻结语料未含 OpenCode，场景来自 `docs/topics/opencode-support/architecture.md:78-98,135-153` 的首次空观测及清单处理。
  - 风险。`Capture` 只返回 `LogicalSnapshot`。谱系、代际只从逐成员 `LogicalMark` 对外传递，`Revalidate` 必须有标记和 `Prepared`。零回调时 T2 无法通过公共接口取得空观测、对象证据与捕获代，也无法在提交前复验。伪造成员违反第 284 行。略过复验会把未证换库当成已证空集合，无法安全区分首次空登记和原库全员缺席，或反复拒绝正常空轮。
  - 依据。`docs/topics/incremental-ingest/architecture.md:23-32` 要求在核心库持久化空观测和证明，并向下一进程提供首批准入依据。`docs/topics/opencode-support/architecture.md:78-98,144-153` 已提供由 T3 判断首入的方案，并明确零成员仍须复验。缺口位于 T1 的公共传递边界，与下游稿件更新进度无关。
  - 建议修复。让捕获返回独立于成员的容器证据，包括未分配谱系的首次空观测、已证谱系、代际、适配器证明和登记版本，提供无成员也能调用的复验入口。T2 同轮条件提交，T3 仍负责证明内容和准入。假适配器覆盖空库跨进程首批、最后成员消失、空枚举后换库回滚与同库 WAL 后续写入，验证不造检查点。
  - 处置：OPEN

#### 🟡 建议改进

- 执行线程重叠统计见需求复评 **VCA-R3-F1**。本稿第 456 行改用 `s.thread_id` 的方向正确，验算须覆盖账单会话不同的子线程。

#### 🟢 优点

- `docs/topics/versioned-client-adapters/architecture.md:283-288,330-332,391-395` 分清捕获视图、后续 WAL 写入、两库事务和迁移时可用证据。T2 可以据此独立实现非空集合与分域重放。
- `docs/topics/versioned-client-adapters/architecture.md:364-376` 保护原生响应已计事实，给出旧式换键的保守判据、受影响区间与停止重试条件，避免用不存在的旧式请求 ID 证明更正。

#### 📝 总结

- 评审者与方法。同一 Codex harness 全新冷会话，`gpt-6.3-astra`、`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。独立静态复评上轮七项、增量、实际读取与结算路径、冻结语料结构及下游接口。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/versioned-client-adapters/architecture.md` blob `7c00e22b340ccba54bc3fa023e49dd9a0aa48016`。对照版本任务 blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`，T2、T3、T8、I3 架构 blob 依次为 `176a6fbfeee89fbb895403f9ffd7d303f35c5645`、`a0b05e71107df014eeae7dcabc3a74653ce99b4c`、`b28c27f5c190b453906f67617b5a82f37261167a`、`da858c30cb3a4ac58f424b864b5057e12b5cc76c`。
- 证据。`git hash-object`、`rg` 定位、`python3 -B -` 结构复算、`sqlite3 -readonly` 最终关联查询、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。冻结快照 `20261210T042849` 的 879 个纯旧式文件含 76,812 条无 ID 原始行，76,771 行有正值，文件内 1,556 次正累计向量此前已出现。不能将所有原始行直接分成执行笔数。该组没有三态遥测交集，故归约后可计的独立事实不需跨表示配对；实测重叠出现在另有原生记录的线程。脚本的 Guardian 计数只证明结构分组，前缀吻合只证明本次已提交范围，均未外推为历史不可能发生。
- 下游。`docs/topics/versioned-client-adapters/architecture.md:442-450` 与 `docs/topics/claude-compact-usage/architecture.md:106,127,133-147,188-190` 的 `claude-call:`、逐笔历史证明、定向重放相容。`docs/topics/telemetry-settlement-contention/architecture.md:61-74` 已按 T1 重定基线，迁移顺序为 T1、T2、T8、I3。I3 仍需等无 ID 终态明确。T3 的同库 WAL 问题有解，空库证明还缺公共入口。
- 未覆盖范围。未运行 Go、Xcode、真实客户端、OpenCode 数据库、生产写入或 CEv1。未复评下游专题本身，未将结构共现当作逐笔执行等价。

#### 上轮发现处置

- **VCA-R2-F1：OPEN**。`docs/topics/versioned-client-adapters/architecture.md:142-146,153,367` 已有优先顺序和单笔夹具，尚未解决无 ID 正常抑制的终态及先计 OTel 后多回合续写。
- **VCA-R2-F2：CLOSED**。`docs/topics/versioned-client-adapters/architecture.md:372-376` 明确失去测量证据即保护 measured、执行归属与事实，原键和脱离键均能复查，历史执行排除迟到 Guardian 再计。`internal/usage/codex_rollout.go:696-716` 拒收缺向量的 Guardian，`internal/usage/codex_response_ledger.go:250-257,300-311` 对应剩余合法反例。
- **VCA-R2-F3：CLOSED**。`docs/topics/versioned-client-adapters/architecture.md:365-368` 禁止靠旧式散列或同回合推断更正，按锚点与回合缩小冲突，提交独立项和游标，同证据不重读、不自动重试，诊断可见。
- **VCA-R2-F4：CLOSED**。`docs/topics/versioned-client-adapters/architecture.md:213-217` 将空明文与非空白半行分开，按验证上界认证空代，未换行纯空白保留续写，符合 `internal/store/source_coverage.go:208,270-276` 和 `internal/store/telemetry.go:268-275` 的有限库存条件。
- **VCA-R2-F5：CLOSED**。`docs/topics/versioned-client-adapters/architecture.md:273-287,426` 只枚举存活键，完整成功后由调用方差集识别首次缺席。同库有效旧视图放行后续 WAL 提交，会话游标由 T2 独立建表。零成员证据另见 VCA-R3-F2。
- **VCA-R2-F6：CLOSED**。`docs/topics/versioned-client-adapters/architecture.md:330-332,389,395` 限定 T1 核心库只支持用量域，会话域显式拒绝，T2 在会话库建表后按库分事务和清标。
- **VCA-R2-F7：CLOSED**。`docs/topics/versioned-client-adapters/architecture.md:391-395` 迁移只用库内证据，根校验延后到持有显式 HOME 的发现入口，未变来源走元数据补列且不要求补格式号。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：9/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- `docs/topics/versioned-client-adapters/architecture.md:140-163,484-492` 区分已计 JSONL、已计 OTel 和未计候选。覆盖是否完整取决于是否还有计量疑义，不再把正常抑制变成永久部分覆盖。
- 第 281–315、449–472 行把容器身份、域清单和成员令牌分开。零项也能验证同库和原读视图，既能接续首次空观测，又能保护已有账目。
- 第 389–403、416–420 行把待核项与旧键别名分开记录。读取失败、验证失败或提交回滚都保留旧游标。读取成功但计量欠证时，已读游标、待核及独立事实原子提交，计量覆盖仍为部分。

#### 📝 总结

- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/versioned-client-adapters/architecture.md` blob `fdd2d34ead7b160aa70476b13e54ca37e13b9694`。
- 评审者与方法。Codex 独立冷会话，`gpt-6.3-astra`，`xhigh`。复评未提交的设计稿，核对本轮改动、前轮发现及相关代码。两份已通过的 UX 稿仅核对内容标识，未重评。
- 范围限制。指定工作树未含 v0.11.0 版本契约及 T2、T3、T8、I3 的专题正文。按本次给定的产品规则、T1 文档集及本树实现核对接口，未认证下游实现或联合验收。未运行产品测试、访问真实安装或查询 CEv1。
- 无 ID 证据。`internal/telemetry/decode.go:39-62,163-169` 的投递键不提供共享回合身份。`internal/telemetry/reconcile.go:79-96,149-169` 在日志读取后写本机接收时间，`internal/store/telemetry.go:179-184` 对重复键跳过插入，首次接收时间可作为完成上界。`internal/usage/codex_rollout.go:434-464,553-609,676-693` 与 `internal/usage/usage.go:2274-2297,2358-2366,2383-2402` 支持核对原生开始秒、回合上下文、本次向量和累计差。现有 `internal/store/telemetry.go:477-515` 与 `internal/store/telemetry_ownership.go:120-130` 整线程撤出是任务 4 要替换的行为。
- 判据推演。已有正量执行时，未计且仍可能重叠的观测按键写 `jsonl_owned/jsonl_overlap_suppressed`，无贡献、无别名，不参与下次比较。已计 OTel A=10 时，疑似 JSONL A 不再入账，仍用已计 A 比较后续候选。B、C 的开始秒起点须严格晚于所有未排除观测的有效接收上界，且各自有本次向量或已证独立范围的连续差。B=4、C=3 满足条件时总额依次为 14、17。若 B 跨未知断点，B 待核，独立的 C 可使总额为 13。旧累计随读取推进，不能将 B 补入 C。缺时间、同秒、继承、来源或时基不可信时，不能仅靠先后放行。该推演依赖受信本机时基，不能从相近时刻反推同笔。
- T2 与 T3。首次空库不分配谱系，已证库空清单只对同谱系、同域活跃键做差。两者均先复验对象、捕获视图和凭据，再按槽、登记版本、轮次、epoch 和捕获代提交。首批分配与首批事实同事务，收尾复验。空清单无成员检查点。换库拒绝，保留原视图的同库 WAL 新写留给下轮。第 419–420、458 行允许同一旧键关联多个候选，按待核主键和期望证据版本逐条删除，零命中回滚，余项维持部分覆盖。与 `internal/store/source_coverage.go:200-208,230-247,270-276,348-362` 的事务与完整覆盖约束、`internal/store/telemetry.go:268-275` 的有限库存条件可衔接。
- T8 与 I3。第 357–359、474–482 行保留用量域闭包、专属键和历史逐笔配对。第 486–492 行规定 I3 以规范执行线程取观测、活跃和历史执行、别名及待核版本。账单号不作回退，终态观测不提供新边界。缺失、移走、截断只改变来源关联，等额接管和有证更正另走逐笔事务。
- 验证。`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check`、克隆来源结构统计、最终 `sqlite3 -readonly` 均退出 0。冻结库 410 条已计 OTel 与正量旧键执行交集为零。三态观测相交的 542 个 rollout 中，240 个有多个不同开始秒的本线程正量原生记录及对应上下文，说明输入形态可得。未证明实际续写时序或同源可信性。首轮 SQL 路径更正及两库差异见同轮需求复评。
- 结论。所审接口可作为下游设计与实现依据。真实跨进程提交、争用、重启与反向续写留在任务 4、5、9 和组合验收验证。

#### 上轮发现处置

- **VCA-R2-F1：CLOSED**。第 144–154、161–163、394、488–492 行给出终态、可重开的唯一证据范围、全体相关观测的排除条件、跨断点限制及已读游标规则。无 ID 情况无需猜测执行配对。
- **VCA-R3-F2：CLOSED**。第 281–315、458、466 行补足独立 `ContainerCapture`、完整空 `DomainManifest` 和无成员也必经的 `RevalidateContainer`，并规定首次空登记、首批条件提交与末员缺席。
- **VCA-R3-F1：关联项 CLOSED**。第 142、489 行明确使用执行线程，需求第 147 行已复算子线程差额。
- **VCA-R2-F2、VCA-R2-F3、VCA-R2-F4：维持 CLOSED**。原生执行历史、旧式改写范围、稳定空明文与半行边界仍分别受第 399–403、391–394、221–226 行约束。
- **VCA-R2-F5、VCA-R2-F6、VCA-R2-F7：维持 CLOSED**。仅存活键枚举与同库 WAL 放行、分库待办、迁移与受信发现分离均保留。
- **VCA-R1-F1 至 VCA-R1-F9：维持 CLOSED**。本轮无决定回退、跨端串账、删除历史、跳过必要重放或前导记录抢占身份的新增路径。

## Round 5 — 2026-12-24

### 📋 文档评审

📊 综合评分：9/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 📝 总结

- Reviewed state：HEAD `ca21ddf8b1e5038febd121524aec3de21dfc3f14`，`docs/topics/versioned-client-adapters/architecture.md` blob `d214aad44bfb17968d809c0cf5a44dc05a970180`。
- 起因。`opencode-support` 的设计修订定稿后，本文档需要同步三处：逻辑容器的历史与当前可见性分离、确认缺席后的留存表述、以及由新任务 9a 承接的 OpenCode 一致性交付。Round 4 通过的其余内容未改。
- 评审者与方法。执笔为 Codex `gpt-6.2-sol`，`high`。评审为 Claude `claude-opus-5-6`，`high`，与执笔不同 harness；该评审者此前评过 `opencode-support` 的设计修订，本轮分两次核对同步差异，第一次 FAIL 8/10，第二次本文档通过。只读，未运行产品测试。
- 第一次发现及处置。
  - **SYNC-R1-F3（P3）：CLOSED**。原文仍写事件「脱离并保留」，与已通过的设计冲突。现第 420、504 行写明保留原键和来源，确认缺席只改当前可见性并进入留存。
  - **SYNC-R1-F2（P2）：CLOSED**，见同轮任务记录。
  - **SYNC-R1-F1（P2）** 属于 `incremental-ingest` 的回执义务，不在本文档范围。
- 一致性。本文档与 `incremental-ingest` 的 OpenCode 段和任务 6a、6b 对留存的表述一致；架构里的任务号、依赖图与任务文档一致。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh versioned-client-adapters`、`git diff --check` 均退出 0。
- 范围限制。未核对 `claude-compact-usage`、I3、`quota-stability` 的文档是否需要同步；未评审任何实现候选。
