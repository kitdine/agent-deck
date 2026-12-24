---
status: active
topic: claude-compact-usage
subject: architecture.md
---

# architecture.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **CCU-R1-F1**（P1，引用）：`docs/topics/claude-compact-usage/architecture.md` L33、L145–L148、L152、L156、L161 仍保留 D1-B（升级时刻过滤与 `ignored_non_usage`）、D1-C 待选分支以及 D2–D4「推荐项」表述，未按 2026-12-19 已定决策收口；全文与修复见 [requirements.md](requirements.md) 中的 `CCU-R1-F1`。
  - 处置：OPEN

- **CCU-R1-F2**（P1）
  - **位置**：`docs/topics/claude-compact-usage/architecture.md` L117–L125、L141–L143（连带涉及 `requirements.md` L78、L120 与 `tasks.md` L69–L71）
  - **风险**：当会话的 Claude JSONL 尚未登记到 `usage_claude_request_sources` 时，架构将 `.record` 暂缓并推迟到「下一次扫描」再重判，会在升级首扫、单次 `usage rebuild` 及并行分批的全新建库中造成全部 compact 调用在首轮净增量为 0（漏计或需多轮重扫才能收敛），破坏 A1（四路径逐日一致）与 A4（首次计入净增量与预期逐项吻合）。
  - **依据**：
    1. `internal/usage/usage.go` L866 的 `usage rebuild` 按路径逆序遍历 `inventory.Entries`（`index = len-1` 至 `0`）。由于 `'/'`（ASCII 47）大于 `'.'`（ASCII 46），`<S>/subagents/model-calls/calls.jsonl.record` 恒排在 `<S>.jsonl` 之后，逆序遍历必然先处理 `.record`、后处理 `<S>.jsonl`，导致单次 `usage rebuild` 必将全部 `.record` 推入暂缓。
    2. 升级首扫中，现有 Claude JSONL 的 `parser_version=16` 因 `internal/usage/codex_signals.go` L15–L17 不被重读，且尚未进入 `usage_claude_request_sources`，首扫遇到 `.record` 全部暂缓，无法在首扫完成 D1=A 补扫；同时若暂缓 `.record` 已提交覆盖检查点或未设待重试，无文件变更时不会自动触发第二次扫描。
    3. 并行流水线与今日/历史分批（`.record` mtime 更新时进入优先批）也会让 `.record` 早于同会话的 JSONL 提交，使跨轮暂缓在第二轮仍可能再次发生。
  - **建议修复**：将覆盖证明依赖前移到**同一扫描轮次的规划阶段**——发现清单已包含全部 `.jsonl` 与 `.record`，对存在 `.record` 的会话 `S`，在进入执行前通过 T1 的 `ReplayStep.Select`（或同轮前置闭包）把 `S` 覆盖集中未完整索引的现存 JSONL 纳入本轮定向重放，并保证同一会话的 Claude JSONL 先于其 `.record` 提交（涵盖 `usage scan`、serving 分批与 `usage rebuild`），从而使升级首扫、全新建库与单次重建均在一轮内收敛。跨轮暂缓仅保留作某 JSONL 本轮读取/提交失败时的兜底，且未决暂缓不得将覆盖状态记为 `complete`。
  - 处置：OPEN

- **CCU-R1-F3**（P1）
  - **位置**：`docs/topics/claude-compact-usage/architecture.md` L121–L124、L139（连带涉及 `tasks.md` L56、L64）
  - **风险**：新落盘的迟到普通 Claude JSONL（或全新建库时晚于 `.record` 处理的普通 JSONL）走冷发布路径时不会检查 `usage_claude_requests` 或删除已入账的 compact 事件，导致同一请求同时保留 compact 与普通助手两条事件，发生双重计量，直接违反 A4「迟到助手接管同一用量后总量不变」。
  - **依据**：`internal/usage/usage.go` L1979 对未登记来源（`!found && entry.native == nil`）调用 `publishColdSource`；`internal/usage/cold_publish.go` L18–L41 仅校验待写 `eventKeys`（`claude:<S>:<message.id>`）在 `usage_events` 中不存在即走批量插入，而 compact 事件键为 `claude:<S>:call:<requestId>`，二者键名不同，`absentUsageKeys` 不会命中。`architecture.md` L139 仅写「冷发布路径同样写入 compact 事件」，遗漏普通 Claude JSONL 冷发布侧的索引写入与接管逻辑。
  - **建议修复**：明确规定普通 Claude JSONL 走 `publishColdSource` 时必须同步写入 `usage_claude_requests`（`owner='assistant'`），并在检测到待写请求号已存在 `owner='compact'`（或已存在对应 `claude:<S>:call:<requestId>` 事件）时回退至常规事务路径或在同一冷发布事务内原子删除对应 compact 事件并计入接管；同步补充 `tasks.md` Task 3/4 改动范围与新文件迟到接管测试。
  - 处置：OPEN

- **CCU-R1-F4**（P1）
  - **位置**：`docs/topics/claude-compact-usage/architecture.md` L61–L66、L129–L135、L168–L180（连带涉及 `requirements.md` L93–L99 与 `tasks.md` L49–L51）
  - **风险**：（1）`.record` 采用「变化即整读」但未阻断 `publishPrepared` 的 `reset` 按 `source_path` 删事件路径，也未对接 T1 的 `detached:` 脱离机制，导致 `.record` 被截断/改写/删行时已入账 compact 用量会被撤回，违反 2026-12-19 全版本不撤回规则，且普通追加重读会引发删旧插新破坏幂等计数；（2）来源种类命名与 T1 封闭集合冲突；（3）W1 退路允许接管退化为跨事务两步，违反原子接管不变量。
  - **依据**：
    1. `internal/usage/usage.go` L1954–L1956 在 `reset` 时执行 `DELETE FROM usage_events WHERE source_path=? AND event_key NOT GLOB 'codex:response:*'`，而 compact 键 `claude:<S>:call:<requestId>` 不在排除模式内；T1 上游架构（「不撤回与脱离」）规定内容变化重放中不再出现的已计入事件须改挂 `detached:<client>:<hex>` 保留。
    2. T1 上游架构（「来源种类」与「给 T8 `claude-compact-usage`」）已将 T8 归入 `sidecar` 种类并在 `claude` 下注册第二种格式，而本文 L61 与 H1 另设新种类名 `claude_model_calls`。
    3. 本文 L175（W1 退路）写「接管需改为跨事务两步」，与 T1「同一事务里完成」及 T2 评审要求的原子接管矛盾，且现行 `internal/usage/usage.go` 单来源写入本就在单个 SQLite 事务内。
  - **建议修复**：明确 `.record` 变化整读不执行按 `source_path` 删事件，仅按键幂等 upsert；当文件内容截断或改写导致既有 compact 事件不再出现时，按 T1 的 `detached:claude:<hex>` 规则脱离保留，仅迟到助手接管允许在同事务内按 `event_key` 删除。将来源种类改为对齐 T1 的 `sidecar` 并注册具体格式号（如 `claude-model-calls/v1`）。将 W1 退路改为「沿用现行单来源 SQLite 事务在同一事务内完成写入与接管删除，不得退回跨事务两步」。
  - 处置：OPEN

- **CCU-R1-F6**（P2）
  - **位置**：`docs/topics/claude-compact-usage/architecture.md` L79、L83、L106–L107、L117–L124、L156–L165（连带涉及 `requirements.md` L77–L78、L86–L88）
  - **风险**：覆盖集定义自相矛盾易导致实现误判「无法证明覆盖」；接管不一致诊断在架构和字段处置中缺失且流式多行助手消息未按最终值归并比较；`.record` 侧删除跨路径 compact 事件可能漏刷新 `usage_sessions`；非法 `timestamp` 会中止整份 `.record` 事务；同请求多返回四列相同分支遗漏模型一致性校验。
  - **依据**：
    1. `architecture.md` L106 将覆盖集定义为「现存（未消失）且属于 S 的 Claude JSONL 来源…」，L107 紧接又称「覆盖集中有来源已消失且从未完整索引时」，前后自相矛盾。
    2. `requirements.md` L88 要求四列不同时「计入接管不一致诊断」，但 `architecture.md` L122 仅写「`updated` 计入该变化」（且普通记录系新键，`upsertTx` 实际计 `imported`），L156–L165「字段处置」未定义该诊断的落点；Claude 普通 JSONL 对同一 `(message.id, requestId)` 常有多条流式 `assistant` 行（与作者 `reconcile.py` L97–L102 处理方式一致），若按单行比对会误报不一致。
    3. `architecture.md` L117 允许 `.record` 侧在 `owner='assistant'` 时删去已有 compact 事件；若该事件原属另一重复归档或 `detached:` 路径，`internal/usage/usage.go` L2623 `affectedSessions(ctx, tx, path)` 不会收集到 `(claude, S)`，可能漏调 `rebuildSessions`。
    4. `internal/usage/usage.go` L2445 `upsertTx` 会对非法 RFC3339 `EventAt` 返回错误中止整源事务，但 `architecture.md` L79 `unprovable` 未校验返回记录 `timestamp`。
    5. `architecture.md` L83 仅在「逐列不减」分支要求「且模型须一致」，而在「四列和拆分完全相同」分支遗漏模型一致约束。
  - **建议修复**：（1）明确覆盖集 = 现存 Claude JSONL ∪ 账本中持有 `S` 用量事件的已消失 Claude JSONL，且仅后者未在 `usage_claude_request_sources` 中时触发「无法证明覆盖」；（2）补齐接管不一致诊断的计数/诊断载体与 JSON 字段处置说明，明确按普通来源内同一请求的最终归并结果比对四列，且接管删除直接按确定键 `claude:<S>:call:<requestId>` 执行并把 `(claude, S)` 显式加入 `affected`；（3）在 `unprovable` 中加入返回记录 `timestamp` 合法性校验；（4）为同请求四列相同合并分支补上「且模型须一致」。
  - 处置：OPEN

- **CCU-R1-F8**（P2）
  - **位置**：`docs/topics/claude-compact-usage/architecture.md` L17–L18
  - **风险**：重复来源归属择优方向与源码实际行为相反，会误导多份 `.record` 重复归档的所有权设计与测试预期；Claude 执行档规则表述不完整，可能使 compact 请求事实与普通 Claude 请求事实在 `batch` 场景下口径分叉。
  - **依据**：
    1. L17 称「同键事件已有在索引中的来源时，保留路径字典序较小的一方」，但 `internal/usage/usage.go` L2463 为 `if exists && existingSourceIndexed == 1 && existingPath > e.SourcePath { return false, false, nil }`，实际保留路径字典序**较大**的一方（与 L862–L866 逆序重建高优先级路径一致）。
    2. L18 称「执行档只认 `usage.speed`」，但 `internal/usage/request_facts.go` L144–L150 在 `speed` 字段缺失且 `service_tier == "batch"` 时会将 `ExecutedTier` 置为 `"batch"`。
  - **建议修复**：将 L17 更正为「保留路径字典序较大的一方」，将 L18 补充「无 `speed` 字段且 `service_tier="batch"` 时取 `batch`」，并确保 `claude_model_call` 请求事实复用同一执行档判定函数。
  - 处置：OPEN

#### 🟡 建议改进

- 暂无独立 P3 项；关闭上述 P1/P2 发现后即可进入复评。

#### 🟢 优点

- `usage_claude_requests` 以 `(session_id, sha256(requestId))` 为键且仅存摘要、不存正文与提示词，满足隐私边界并与 Codex 响应 ID 摘要处理保持一致。
- 识别出了现有 `internal/usage/usage.go` L2036 追加扫描无条件改写 `parser_version` 的陷阱，因此单设 `usage_claude_request_sources` 仅在从偏移 0 读完后登记完整索引状态，设计思路正确。
- 明确了 `turn_index=0` 写入 `NULL` 避免污染工作信号，复用 `claudeRequestFacts` 计价与会话路由归因，并列出清晰的 T1/T2 假设矩阵与四类核账方法。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（只读），逐项核查 `architecture.md` 引用的全部源码行、T1/T2 上游架构草稿、不撤回与原子接管约束以及冻结语料核账方法。
- **Reviewed state**：分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`（未提交草稿）：
  - `docs/topics/claude-compact-usage/requirements.md`：`a216cf0c59f336128da5ab024d8864c352422c68`
  - `docs/topics/claude-compact-usage/architecture.md`：`c0125bb9abacca0aa24e6f783c10c663b543c36e`
  - `docs/topics/claude-compact-usage/tasks.md`：`668d891f892a92244f4e8abd5e8df9e5cc949f69`
- **证据命令与退出码**：
  - `git hash-object docs/topics/claude-compact-usage/{requirements,architecture,tasks}.md`（exit 0）
  - `python3 scripts/check-docs.py`（exit 0）
  - `bash scripts/check-topic-docs.sh claude-compact-usage`（exit 0）
  - 基线源码只读核对（`internal/ingest/ingest.go`、`internal/usage/usage.go`、`internal/usage/cold_publish.go`、`internal/usage/codex_signals.go`、`internal/usage/request_facts.go`、`internal/usage/signals.go`、`internal/session/session.go`、`internal/scanruntime/scanruntime.go`、`internal/store/migrations.go`、`docs/specs/cli-design.md`）
- **未覆盖范围**：本轮为设计文档只读评审，未运行 Go/Swift 测试套件，未写入 Beads 或 CEv1；T1 与 T2 上游草稿本身尚未通过评审，其最终接口定稿后需复核本专题接口假设。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

##### CCU-R2-F1

- 严重度 P1。位置 `docs/topics/claude-compact-usage/architecture.md:94–95`、`:149`、`:195`。
- 风险。当前候选写入和冷发布查找仍使用 `claude:<S>:call:<requestId>`，T1 已固定 `claude-call:<编码会话>:<编码请求>`。如果写入、冷写回查和接管分别照各自文档实施，已入账的 compact 可能查无此键，回退至普通键继续入账。T8 的旧写法还把 compact 和已开放的普通消息 ID 放进同一个键空间。
- 依据。`docs/topics/versioned-client-adapters/architecture.md:155–157`、`:421–425` 保持普通 `claude:` 键并为伴随文件固定无填充 base64url 的两个编码段。`internal/usage/usage.go:2423–2439` 对普通消息号仅要求非空；`internal/usage/cold_publish.go:18–40` 对各事件键作精确查找。T8 的 H5 把已经落定的接口仍写成待解决的假设。
- 建议修复。以 T1 的键编码器作为生成、冷写预检、接管、脱离恢复和索引校验的共同入口。验证跨会话同请求号、跨客户端同会话，以及普通消息号含分隔符时键仍隔离。
- 处置：OPEN

##### CCU-R2-F2

- 严重度 P1。位置 `docs/topics/claude-compact-usage/architecture.md:121`、`:146–151`、`:224`。
- 风险。把「捕获端点最后一条有效记录」当作已完成用量，并将四列差异直接视为更正，会使一个尚缺充分证据的候选在原子事务里替换已经入账的完整量。按当前契约，compact 已计输出 20，迟到助手同请求的当前端点只证实输出 10，允许立即写入 10、删除 20 并发布。若后续才取得完整用量，整源事务也只能保证这次替换原子，无法保证中间快照的数值正确。即使两份记录都完整，仅请求号和不等的四列也没有证明哪条是正确更正。
- 依据。`docs/topics/versioned-client-adapters/architecture.md:330–349` 规定异键接管核验等额，不能把数值差当作接管。`docs/topics/incremental-ingest/architecture.md:46`、`:60–63` 允许稳定前缀后的追加留下一轮，差值只走已证明更正。`internal/usage/usage.go:2423–2439` 的现行助手准入不以流完成为条件。冻结快照有 26,352 组同文件、同会话、同请求、同消息的多行助手表示，所见各组四列一致；不同量是修订稿主动定义的分支，冻结快照未实证上述假设性端点反例。
- 建议修复。明确两条可验路径。等量且唯一配对时原子接管。异量时须取得完成或修订的独立证据再按 T1/T2 更正规则处理，未取得证据则保存旧量及可重判原因。验收要让两次捕获切开同一迟到请求，分别断言中间发布、重启和最终发布的会话、归日、模型及四列。四列不同的用例分别覆盖证据成立与证据不足。
- 处置：OPEN

##### CCU-R2-F3

- 严重度 P1。位置 `docs/topics/claude-compact-usage/architecture.md:116–126`、`:132–133`、`:155–158`。
- 风险。脱离证明以路径为单位，只保存所有保留项是否完整。一个脱离路径会累积多代事件。旧代的 A 无完整证明并因改写脱离，随后已完整核对的 B 在下一次改写也脱离到同一个键，A 使整键证明消失。之后仅 A 恢复并经验证按原键接手，B 仍在脱离键下；两表无法区分 B 当初已完整查验和 B 从未查验这两个历史。继续保守判定会使同会话独立 compact 无文件变化时持续漏计，恢复整键证明会把未证实的历史当作已证实。
- 依据。`docs/topics/claude-compact-usage/architecture.md:116–125` 只有 `path` 标记和带请求号的持有行，完整读过但无请求号的 B 不一定有持有行。`docs/topics/versioned-client-adapters/architecture.md:344–351` 明确脱离键由原 Stored 键生成，并要求保留旧修订与逐笔证据。
- 建议修复。为脱离事件保留可随原键迁移的证明归属，或复用 T1/T2 已有的逐笔证据。以当前持有集合重新计算会话是否存在未证实历史，不能把路径全集的一位结果当作唯一历史。补入两代混合、只恢复原缺证事件、依赖已提交后进程中断、重启后未变伴随文件一次完成的用例。
- 处置：OPEN

##### CCU-R2-F4

- 严重度 P1。位置 `docs/topics/claude-compact-usage/architecture.md:86`、`:144`、`:156–158`。
- 风险。跨文件只按同键与路径择优，没有把原位修订与旧版副本的数值差分开。按本文允许的逐列不减返回，同一请求先返回 10、后返回 20。早期归档只含 10，当前文件已计 20。当前文件截断使该事件脱离后，脱离键不参与路径竞争；重放早期归档按同键接手，若沿用常规 upsert 会把 20 改回 10。更高优先级路径也无法证明其内容更新。
- 依据。`internal/usage/ingestion_statements.go:13` 的归属查询对无来源行或已退役来源取消路径保护；`internal/usage/usage.go:2453–2471` 随后允许同键 upsert。`docs/topics/versioned-client-adapters/architecture.md:344–351` 要求同值换主，较旧备份不得覆盖已证实值，差异更新须证明为原位修订。
- 建议修复。路径只决定等值副本的持有者。不同值须保留已证事实并核对内容修订证据，再决定是否更正。补测当前文件截断或移走、含旧值副本恢复与重建时仍为 20，并测试可证明的新修订按预期更新。
- 处置：OPEN

##### CCU-R2-F5

- 严重度 P1。位置 `docs/topics/claude-compact-usage/architecture.md:121–126`、`:139–149`。
- 风险。普通日志完全读过只能证明已处理其可读行，无法证明所有已计助手事件都有可供比对的请求号。同一会话中含用量的迟到助手记录若缺请求号，例如只有该字段缺失的普通表示，现行准入仍会记它，T8 不登记关联。只要伴随调用保有请求号，完整路径证明与「无 assistant 持有」组合就允许再记 compact。助手先到与后到都会留下两份。金额或四列碰巧相同也无法单独证明两笔同一执行。
- 依据。`internal/usage/usage.go:2423–2439` 的普通助手用量无需请求号。`docs/topics/versioned-client-adapters/architecture.md:155–157` 保留该兼容路径，`:335–338` 要求对无法排除的重叠冻结旧量、暂缓新增。冻结快照独立复核得到 9,055 条有模型、会话、消息号和合法用量但缺请求号的助手行，其中 1,135 条标为 2.1.339 或 2.1.340。快照未发现这 29 个 compact 请求与普通记录实际重叠；缺字段确实出现在能产出伴随文件的版本范围内。
- 建议修复。区分读取完整性与逐笔可判定性。明确哪些无请求号的用量可凭来源、生产者版本或其他已证实的独立性排除重叠。对剩余有重叠疑点的项保留已计量、暂缓新候选，持久化可重判依据并保留部分覆盖；新证据到达时支持同轮重判。测试两种到达顺序、相邻但已证独立的旧记录和待核证据解除。不得只凭同额、相邻时间或记录缺字段推断为同一执行。
- 处置：OPEN

##### CCU-R2-F6

- 严重度 P2。位置 `docs/topics/claude-compact-usage/architecture.md:124`、`:130–133`、`:193`、`:200–201`。
- 风险。首次发现的普通归档可使用任意 `.jsonl` 文件名，且合法事件按记录中的会话标识归属。与标准本名不同、尚无已提交归属的新归档，在计划阶段可能无法归入伴随文件的覆盖集。例如一个新 `archive.jsonl` 含同一 S 和请求 R，而今日优先批只选到 S 的伴随文件。T8 可先把 compact 发布为完整结果，到历史批读出归档才发现覆盖。若归档读失败，前一批已在缺少覆盖证据时发布。副本启动时各自落入不同批次属于 A4 的受支持场景。
- 依据。`internal/ingest/ingest.go:332–336` 接受普通 `.jsonl` 后缀，无会话文件名约束；`internal/usage/usage.go:2404–2407`、`:2423–2439` 从记录内取会话。`docs/topics/versioned-client-adapters/architecture.md:299–316` 提供枚举与待办，未规定首次发现的非标准归档如何获得可验证的会话归属。`docs/topics/incremental-ingest/architecture.md:42–47` 允许分批和临时发布，`:63` 将选择条件只写为已存在 `.record`，范围窄于 T1/T8 的未决证据闭包。
- 建议修复。T1 明确首次发现普通归档的会话身份及未知状态的接口。T2 与 T8 约定在今日发布前如何处理已选待解析或失败的普通归档。归属未证实时依需求保留旧结果或部分覆盖，证据到达后在本轮重判；持久化未决会话待办并按捕获代清除。补测不同名新归档、当前和历史跨批、不可读恢复以及前置提交后取消。
- 处置：OPEN

#### 🟡 建议改进

本轮其余架构条款没有独立发现。

#### 🟢 优点

- 首扫、旧解析修订和逆序重建的主路径已经规定稳定输入下先提交普通日志，再判断伴随文件。冷发布新增请求登记、命中时回常规事务、禁用请求来源提前分块提交三个边界都有明确条款。
- 截断和删行绕开整源删除，跨路径接管显式刷新会话，复用普通请求事实的执行档与缓存拆分。四类核账可用独立基线检验净新增。

#### 📝 总结

- 评审者与方法。同一 Codex harness 的全新冷上下文只读复评，实际模型 GPT-6.2 Sol（high），与修复者 GPT-6.3 Astra 不同。按正式首轮记录逐项核对，通过版本 A1/A4、T1/T2 当前草稿、基线源码、冻结快照与脱敏核账表检查反例。
- Reviewed state。分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交候选。
  - `docs/topics/claude-compact-usage/requirements.md` `0553699093110ce72a50e6ce0ed486d6680d278b`
  - `docs/topics/claude-compact-usage/architecture.md` `36ac78abd3e9ad14b21928191ce9d9e0eac13c07`
  - `docs/topics/claude-compact-usage/tasks.md` `5863b34b05a99399d11a94b9a2b20e282305e346`
- 证据命令与退出码。`git hash-object docs/topics/claude-compact-usage/{requirements,architecture,tasks}.md` 与 `git rev-parse HEAD`、`git branch --show-current` 均退出 0，匹配派发值。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出 0，检查目标工作树的文档结构。`git show --format= --name-only e385e969 bff3569f` 及脱敏核账表 `jq` 读取均退出 0。冻结账本检查首次在 WAL 存在断言处退出 1，改用 `python3 -I` 聚合字段与 SQLite `mode=ro`、`PRAGMA query_only=ON` 检查，退出 0。另一轮 `python3 -I` 仅复核助手请求号及重复快照结构，退出 0。两轮均只输出计数；冻结清单 SHA-256 与候选记载相同。
- 未覆盖范围。未执行 Go、Swift/Xcode 或真实运行验收，未重测非冻结本机调研的 27 文件与 66 次，未访问实际客户端或 AgentDeck 状态，未写 Beads、CEv1 或仓库；本记录只评审设计，待实现后验证运行时行为。

- T8 直接采用 T1 已定专用键。T1 需补首次发现归档的会话依赖契约，并与 T8 确定等量接管与更正的证明及脱离事件证据的交接。T2 需在完整清单接受后、分批切片前纳入新发现归档和未决证据，对齐发布放行、取消后恢复的未决范围以及同一事务更正。迁移串行顺序已一致。T2 `architecture.md:36–38` 对 T1 能力的旧描述须按其 `architecture.md:314–316` 更新。T8 的 H1/H2/H3/H6 与 T1 的按域发现、整读和依赖重放相符，H4/W1 的安全退路可以沿用同一写事务。W4/W5 的退路仍依赖 T2 发布前依赖放行，T8 调整自己的排序无法约束 T2 已发出的中间结果。

#### 上轮发现处置

- **CCU-R1-F1 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:42`、`:162`、`:166–170` 已按固定 D1–D4 描述。
- **CCU-R1-F2 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:130–133` 已移除健康输入跨轮等待，覆盖旧版本未变、运行时补选、逆序重建、批前前移和失败待办。新增的历史证明与首次发现归档缺口见 CCU-R2-F3、F6。
- **CCU-R1-F3 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:146–151` 明确普通助手冷写也登记、冲突回退、禁用提前发布、原子接管；`internal/usage/source_pipeline.go:362–415` 与 `internal/usage/cold_publish.go:18–40` 证实修订命中的入口。
- **CCU-R1-F4 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:59–64`、`:155–158`、`:194–199` 使用 `sidecar`、保留或脱离、拒绝两次事务；修订已针对 `internal/usage/usage.go:1954–1956` 的按路径删除。后续差异见 CCU-R2-F3、F4。
- **CCU-R1-F6 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:81–86`、`:121–126`、`:148–151`、`:181` 已补非法时间隔离、同值异模型拒绝、现存与消失覆盖集合、流式归并、跨路径受影响会话与差异位。`internal/usage/usage.go:2442–2447`、`:2622–2640` 证实原有事务和路径边界。跨捕获端点的更正见 CCU-R2-F2。
- **CCU-R1-F8 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:21–22`、`:101` 与 `internal/usage/usage.go:2463–2464` 的较大路径优先及 `internal/usage/request_facts.go:143–149` 的无 `speed` 时 `batch` 回退一致。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

本轮无阻断发现。

#### 🟡 建议改进

本轮无新增发现。

#### 🟢 优点

- `docs/topics/claude-compact-usage/architecture.md:104–151` 用规范会话、原持有者和逐笔证据作准入。同键副本等值时只换归属，异键等量接管原子提交，旧值与新候选相冲突时保留已计值，记录原位更正证据或待核原因。
- `docs/topics/claude-compact-usage/architecture.md:125–135`、`:155` 区分来源读取证明与逐笔历史证明。已计项脱离后保留键和值，单笔恢复只解除该笔待核。首见归档按捕获范围内的记录归属，归属未明的候选等待，完整发布在批次边界复验。
- 复核候选测量脚本。它按会话和请求归组、分别统计跨路径和异值形态、保留 WAL 后查询旧账本，支持描述此快照。脚本的 compact 汇总未逐项核验回答标志、完整四列及目录会话一致性，且普通请求交集使用准入后的请求集合。本轮另从原始记录重新核验全部准入条件，并用所有助手行的原始请求号比较。29 个合法且唯一的 compact 键，助手原始请求号重叠 0，8 个会话内助手用量缺号 0，非标准路径归属 0；独立 SQL 核对显示旧账本 5,852 笔相关事件全部对应可读同值普通行，缺失来源 0，其他会话有 6,085 笔已标缺失。因此当前逐项隔离未挡掉任何冻结调用。单快照无法观察连续改写或迟到过程。

#### 📝 总结

- 评审者与方法。同一 Codex harness 的全新独立冷会话，GPT-6.2 Sol（high），修复者使用 GPT-6.3 Astra。对照正式发现、基线写入、版本 A1／A4、T1／T2 现稿与冻结快照，只按可验证触发路径判定。
- Reviewed state：分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/claude-compact-usage/architecture.md` blob `b28c27f5c190b453906f67617b5a82f37261167a`。
- 接口依赖见 `docs/topics/claude-compact-usage/architecture.md:184–192`。T1 定稿需提供仅用量格式、规范键、未知归属枚举、选择性重放、历史逐笔证明和待核表示。T2 定稿需提供事务与冷写回退、批前依赖闭包、逐项待核与部分发布、检查点原子性和迁移组合头。T1 的换键疑点整源暂缓与 T2 草稿的逐项收敛仍是两专题明确的联调点，T8 已注明按 T2 的组合方案衔接。
- 证据。`git hash-object`、`git diff --check`、`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 均退出 0。两项 `python3 -I -B -` 内联核验分别读取冻结 JSONL、隔离账本副本，最终均退出 0。账本探针首次在连接清理时退出 1，修正后取得计数。未执行 Go／Swift 套件或产品扫描，未访问实时客户端，未验证完成证据门禁。

#### 上轮发现处置

- **CCU-R2-F1 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:106`、`:149`、`:188` 使用 T1 固定前缀与无填充 base64url 编码，覆盖写入、冷查、接管、恢复和索引校验。助手键保持原样。
- **CCU-R2-F2 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:139–151` 把等量配对和有独立证据的更正分开。部分端点、最后一行及单调增加均无权覆盖旧量。跨端点及重启的用例见 `docs/topics/claude-compact-usage/tasks.md:85–86`。
- **CCU-R2-F3 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:125–128`、`:155` 删除路径级脱离标记，复用 T1 随事件保存的证据。缺失历史保留原值，单笔恢复仅重判对应项。混合代次与中断恢复由 `docs/topics/claude-compact-usage/tasks.md:65`、`:96` 验收。
- **CCU-R2-F4 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:98`、`:146`、`:155` 禁止异值副本按路径换主，原件脱离后仍保护已证值。
- **CCU-R2-F5 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:127–128`、`:143–149` 区分读完、已知缺号和未核历史。缺证时双方到达顺序均保留先计一方并持久化待核，已证独立继续入账，只有相关新证据才重判。冻结语料没有这一规则拦下的合法调用。
- **CCU-R2-F6 — CLOSED**。`docs/topics/claude-compact-usage/architecture.md:132–135`、`:189–192` 在分批前处理未知归属，按记录核实普通归档，读失败保留待办，发布前检查依赖，恢复后同轮重判。

## Round 4 — 2026-12-24

### 📋 文档评审

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 📝 总结

- Reviewed state：分支 `t3/claude-compact-usage-design`，HEAD `c5558d0dfe50b2e01e00af06d3d44312d9882798`，`docs/topics/claude-compact-usage/architecture.md` blob `b0c01aedefae2f993a72115b896f0a00e6b70cd1`。
- 起因。同步迁移排号，只改一行。此前各轮通过的其余内容未改。
- 评审者与方法。执笔为 Claude `claude-opus-5-6`，`low`。评审为 OpenCode `openai/gpt-6.2-sol`，`low`，独立冷会话，与执笔不同 harness。只读核对差异、同文件其余排号或顺序说法，以及 Go 与 Swift 当前的核心版本号。
- 核对结论。主控裁定的核心迁移次序为 `versioned-client-adapters` 42、`incremental-ingest` 43、本专题请求和来源两表 44、`logical-record-pages` 45，I3 仅在需要新增 DDL 时占 46，`quota-stability` 最后装配，取 47 或 46。改动与裁定一致，也与本分支 Go 和 Swift 当前的 44 一致。没有漏改的旧排号，夹具条款里固定的 41 是历史值。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh claude-compact-usage`、`git diff --check` 均退出 0。未运行产品测试。
- 范围限制。排号以最终装配时主控核定为准。
