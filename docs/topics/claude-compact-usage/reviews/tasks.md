---
status: active
topic: claude-compact-usage
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **CCU-R1-F1**（P1，引用）：`docs/topics/claude-compact-usage/tasks.md` L9、L20、L36、L69 仍把 D1 列为待用户决定前置阻塞并在 Task 5 保留 D1-A/B 双分支、在 L20 保留 D4 改选条件，未按 2026-12-19 已定决策收口；全文与修复见 [requirements.md](requirements.md) 中的 `CCU-R1-F1`。
  - 处置：OPEN

- **CCU-R1-F2**（P1，引用）：`docs/topics/claude-compact-usage/tasks.md` L69–L71 假定 D1-A「无额外代码，只补升级测试」并依赖暂缓后「下一次扫描」收敛，但现行逆序 `usage rebuild` 与 `usageParserOutdated` 会导致升级首扫和单次重建漏计全部 compact 调用；Task 5 需承接同轮前置重放选择与排序接线；全文与修复见 [architecture.md](architecture.md) 中的 `CCU-R1-F2`。
  - 处置：OPEN

- **CCU-R1-F3**（P1，引用）：`docs/topics/claude-compact-usage/tasks.md` L56、L64 仅在 Task 4 将 `internal/usage/cold_publish.go` 用于写入 compact 事件，遗漏普通 Claude JSONL 走冷发布路径时的 `usage_claude_requests` 写入与迟到原子接管，存在重复计量漏洞；全文与修复见 [architecture.md](architecture.md) 中的 `CCU-R1-F3`。
  - 处置：OPEN

- **CCU-R1-F4**（P1，引用）：`docs/topics/claude-compact-usage/tasks.md` L49–L51 沿用自造种类名 `claude_model_calls` 而非 T1 的 `sidecar` 种类与格式登记，且 Task 4 未覆盖 `.record` 内容截断/改写时经 `detached:` 保留不撤回的实现与测试；全文与修复见 [architecture.md](architecture.md) 中的 `CCU-R1-F4`。
  - 处置：OPEN

- **CCU-R1-F5**（P1）
  - **位置**：`docs/topics/claude-compact-usage/tasks.md` L55–L59（Task 3 `claude-request-index`）
  - **风险**：核心 schema 版本升级涉及跨端硬编码契约、Swift 兼容表、桌面 v1 夹具及多包旧 schema/恢复测试；Task 3 遗漏这些连带文件与验证命令会导致跨端契约测试或原生桌面读取失败、旧版 serving 快照兼容性失步，且迁移编号仅提排在 T2 之后而未协调 T2→I3 串行链。
  - **依据**：对照仓库 40→41 实绩提交 `e385e969` 与 `bff3569f` 及基线源码：
    1. `cmd/agentdeck/serving_schema_contract_test.go` L24 硬编码 `const wantSchema = 41` 并断言 `store.CurrentSchemaVersion` 与 `apps/macos/AgentDeckShared/DesktopWire.swift` 的 `maximumSupportedCoreSchema` 一致，Task 3 文件清单与验证命令均未列出该文件及 `./cmd/agentdeck`。
    2. `apps/macos/AgentDeckShared/DesktopWire.swift` L1981–L2004 除 `maximumSupportedCoreSchema` 外还有 `compatibleCoreSchema(stored:current:)`，须与 `internal/desktop/serving_schema.go` 同步更新并由 `apps/macos/AgentDeckTests/DesktopWireTests.swift` 校验；Task 3 仅提「兼容上限」，且原生侧验收仅写「只跑 `DesktopWireTests` 中 schema 兼容相关用例」，缺少可执行命令并漏掉 `desktop/fixtures/v1/verify.swift`。
    3. 40→41 实绩还同步修改了 v1 夹具（`desktop/fixtures/v1/snapshot-complete.json`、`desktop/fixtures/v1/snapshot-empty-client.json`、`desktop/fixtures/v1/snapshot-schema-ahead.json`、`desktop/fixtures/v1/verify.swift`、`cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`）及多处旧 schema/恢复测试（`internal/store/serving_generation_test.go`、`internal/store/*_migration_test.go`、`internal/backup/backup_test.go`、`internal/doctor/doctor_test.go`、`cmd/agentdeck/main_test.go`、`cmd/agentdeck/source_coverage_test.go`），Task 3 仅笼统称「对应金标与 schema 测试」，且未在验收命令中覆盖 `./internal/backup` 与 `./internal/doctor`。
    4. `internal/backup/backup.go` L302 便携备份使用 `VACUUM INTO` 整库导出，默认携带两张新表；Task 3 不应把是否携带留到实施时再判，而应明确测试新表导出恢复及旧 schema 备份导入，并说明迁移版本号须与 T2 及 I3 串行协调。
  - **建议修复**：在 Task 3 明确列出上述全部连带文件（跨端契约测试、Swift `compatibleCoreSchema` 与 `DesktopWireTests.swift`、v1 夹具及 `verify.swift`、旧 schema 与恢复测试），补充可执行定向验收命令（加入 `scripts/run-go-test.sh ./cmd/agentdeck -run 'TestNativeServingReaderSupportsCurrentCoreSchema'` 及 `./internal/backup`、`./internal/doctor` 定向测试，给出 Swift `verify.swift` 或 `xcodebuild -only-testing` 命令），并明确备份恢复测试范围及与 T2/I3 的迁移编号协调要求。
  - 处置：OPEN

#### 🟡 建议改进

- **CCU-R1-F9**（P3）
  - **位置**：`docs/topics/claude-compact-usage/tasks.md` L75–L77（Task 6 `compact-acceptance`）
  - **风险**：将正式评审记录载体 `docs/topics/claude-compact-usage/reviews/compact-acceptance.md` 列为开发任务交付物，混淆开发产物与主控/评审者职责；同时 L77 的 A4 验收清单遗漏两项契约要求，易在实测验收时漏检。
  - **依据**：`AGENTS.md`（Delegation and Model Tier）与 `.agent-instructions/review-records.md` L10–L24 规定 `reviews/<task-anchor>.md` 由评审阶段按轮创建和维护，开发任务不得预建评审记录；v0.11.0 契约 A4 与 `docs/topics/claude-compact-usage/requirements.md` L124–L125 明确要求验证「同请求多条返回、重复归档」及「无法证明唯一归属不得逐条分摊」，但 `tasks.md` L77 未明确列出这两项。
  - **建议修复**：将 Task 6 开发交付物限定为测试文件与可复现的原始预期/实测对照命令，由评审者在 `reviews/compact-acceptance.md` 中独立核验记录；在 L77 补齐「同请求多条返回、重复归档」与「无法证明唯一归属不入账且残差不分摊」检查项。
  - 处置：OPEN

#### 🟢 优点

- 7 个任务粒度适中，一轮可完成；共享文件串行关系清晰（Task 1 先行、Task 2/3 并行、`internal/usage/usage.go` 在 Task 3→4→5 间严格串行），不存在未排序的并发写冲突。
- 所有 Go 验证命令均经 `scripts/run-go-test.sh` 并采用定向 `-run` 或单包检查，符合「评审与修复轮仅跑定向检查、全量交 PR CI」的纪律，且所引用的既有测试过滤正则在基线代码中均有对应测试匹配。
- Task 6 明确要求从原始 `.record` 独立列出预期并与剔除 `.record` 的基线比对净增量，而非用被测代码自算预期，并采用 `scripts/real-corpus.sh clone` 隔离运行真实验收。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（只读），逐项核对任务边界、依赖与并发写顺序、定向测试命令与正则匹配、40→41 schema 升级实绩提交（`e385e969`、`bff3569f`）及 A4 验收独立性。
- **Reviewed state**：分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`（未提交草稿）：
  - `docs/topics/claude-compact-usage/requirements.md`：`a216cf0c59f336128da5ab024d8864c352422c68`
  - `docs/topics/claude-compact-usage/architecture.md`：`c0125bb9abacca0aa24e6f783c10c663b543c36e`
  - `docs/topics/claude-compact-usage/tasks.md`：`668d891f892a92244f4e8abd5e8df9e5cc949f69`
- **证据命令与退出码**：
  - `git hash-object docs/topics/claude-compact-usage/{requirements,architecture,tasks}.md`（exit 0）
  - `python3 scripts/check-docs.py`（exit 0）
  - `bash scripts/check-topic-docs.sh claude-compact-usage`（exit 0）
  - `git show --name-only e385e969` 与 `git show --name-only bff3569f`（exit 0）
  - 目标文件存在性与定向 `-run` 正则源码检索（exit 0）
- **未覆盖范围**：本轮为设计文档只读评审，未执行任何 Go/Swift 测试命令，未写入 Beads 或 CEv1；Task 2/3/4 涉及的 T1/T2 具体文件落点仍需待 T1、T2 评审定稿后复核。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [CCU-R2-F1](architecture.md#ccu-r2-f1)（P1，引用，处置：OPEN）。任务 3–4 应明确使用 T1 专用键编码器，并对事件写入、冷路径查找、接管与恢复验证同一个键。
- [CCU-R2-F2](architecture.md#ccu-r2-f2)（P1，引用，处置：OPEN）。`docs/topics/claude-compact-usage/tasks.md:83–86`、`:98–100` 需要覆盖跨捕获端点的迟到助手、异量更正有证与无证两个分支，并逐次核对发布及重启结果。
- [CCU-R2-F3](architecture.md#ccu-r2-f3)（P1，引用，处置：OPEN）。`docs/topics/claude-compact-usage/tasks.md:59–65`、`:85–92` 应指定脱离后的混合代际证明、部分恢复、重启及备份恢复的责任与验收。
- [CCU-R2-F4](architecture.md#ccu-r2-f4)（P1，引用，处置：OPEN）。`docs/topics/claude-compact-usage/tasks.md:84–85` 的副本夹具须同时覆盖不同值的陈旧副本和有证的原位修订。
- [CCU-R2-F5](architecture.md#ccu-r2-f5)（P1，引用，处置：OPEN）。`docs/topics/claude-compact-usage/tasks.md:60`、`:84`、`:98–100` 须同时验证没有关联的兼容旧消息、存在重叠疑点的无请求号消息及证据解除，双向到达均按独立预期核对。
- [CCU-R2-F6](architecture.md#ccu-r2-f6)（P2，引用，处置：OPEN）。`docs/topics/claude-compact-usage/tasks.md:90–93` 应明确 T1 首见归档关联与 T2 跨批发布的接口前置条件，加入新归档无标准会话文件名和不可读恢复的用例。
- **CCU-R1-F5**（P1，续轮核查，处置：OPEN）。`docs/topics/claude-compact-usage/tasks.md:61–78` 仍漏列原生重试用例的当前 schema 固定值，同时相关验证过滤未覆盖它。
  - 风险。Task 3 切换核心兼容矩阵后，真实重试验收仍使用旧的 schema 41 成功夹具。该用例专门覆盖未知 schema 后重试，这个常量会使回归结果与当版契约脱节。
  - 依据。`apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:1227–1259` 的一轮失败后成功重试夹具把 `core_schema` 固定为 41；`docs/topics/incremental-ingest/tasks.md:52–58` 已将此文件列入每步迁移兼容集合。Task 3 的 Swift 过滤只有 `DesktopWireTests.testServingSchema`。Go 侧列出 `internal/usage/request_pricing_test.go`，但 `tasks.md:73` 的过滤不匹配 `internal/usage/request_pricing_test.go:71`、`:192`、`:225` 的 `TestRequestPricing*`。
  - 建议修复。把该重试用例纳入 T8 schema 连带范围，成功夹具跟随当前版本并保留历史拒绝断言。添加命中该用例的定向 Swift 检查，或用现有 `AgentDeck` scheme 的 `AgentDeckSharedTests` 精确选择此用例。Go 过滤加上 `TestRequestPricing`。`apps/macos/AgentDeck.xcodeproj/xcshareddata/xcschemes/AgentDeck.xcscheme:36–58` 的三项原生 target 是 `AgentDeckSharedTests`、`AgentDeckAppTests`、`AgentDeckWidgetTests`，全量仍按当前交付路径执行。

#### 🟡 建议改进

本轮其余任务编排没有独立发现。

#### 🟢 优点

- 任务依赖无环。任务 1 先行，2/3 的当前已列范围可并行，4→5→6→7 串行；使用或修改共用用量文件的任务已排好顺序。任务 3 与任务 5 以 T1/T2 对接头为前提。故障与回放用例可在现有任务 4/5 内补齐。
- Go 测试通过 `scripts/run-go-test.sh`，现有验证命令的目标与测试名经源码定位。Swift Package 中 `AgentDeckFoundationVerifier` 和 `AgentDeckSharedTests` 真实存在，`scripts/real-corpus.sh:229–263` 支持指定冻结 ID、临时目标及带状态克隆。
- Task 6 从原始记录生成独立期望，以总基线、单调用全副本剔除基线和首次净增量共同对账，明确四类、等量迟到接管、幂等重扫、同请求多消息、多条返回、重复归档与无法唯一归属的处理。

#### 📝 总结

- 评审者与方法。同一 Codex harness 的全新冷上下文只读复评，实际模型 GPT-6.2 Sol（high），与修复者 GPT-6.3 Astra 不同。按正式首轮记录逐项核对，通过版本 A1/A4、T1/T2 当前草稿、基线源码、冻结快照与脱敏核账表检查反例。
- Reviewed state。分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交候选。
  - `docs/topics/claude-compact-usage/requirements.md` `0553699093110ce72a50e6ce0ed486d6680d278b`
  - `docs/topics/claude-compact-usage/architecture.md` `36ac78abd3e9ad14b21928191ce9d9e0eac13c07`
  - `docs/topics/claude-compact-usage/tasks.md` `5863b34b05a99399d11a94b9a2b20e282305e346`
- 证据命令与退出码。`git hash-object docs/topics/claude-compact-usage/{requirements,architecture,tasks}.md` 与 `git rev-parse HEAD`、`git branch --show-current` 均退出 0，匹配派发值。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出 0，检查目标工作树的文档结构。`git show --format= --name-only e385e969 bff3569f` 及脱敏核账表 `jq` 读取均退出 0。冻结账本检查首次在 WAL 存在断言处退出 1，改用 `python3 -I` 聚合字段与 SQLite `mode=ro`、`PRAGMA query_only=ON` 检查，退出 0。另一轮 `python3 -I` 仅复核助手请求号及重复快照结构，退出 0。两轮均只输出计数；冻结清单 SHA-256 与候选记载相同。
- 未覆盖范围。未执行 Go、Swift/Xcode 或真实运行验收，未重测非冻结本机调研的 27 文件与 66 次，未访问实际客户端或 AgentDeck 状态，未写 Beads、CEv1 或仓库；本记录只评审设计，待实现后验证运行时行为。

#### 上轮发现处置

- **CCU-R1-F1 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:90–92` 固定全量现存记录补读，待定产品选项已移除。
- **CCU-R1-F2 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:90–93` 已给 Task 5 明确的依赖前移、逆序、旧修订、分批与失败重试验收，健康输入首轮须非零且符合独立预期。首见归档与混合代际证明用例见本轮发现。
- **CCU-R1-F3 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:60`、`:83–86` 已覆盖普通冷写的请求登记、禁用提前提交和新日志迟到接管。
- **CCU-R1-F4 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:53–55`、`:83–85` 已覆盖 `sidecar`、缺项脱离、旧事实保留和恢复幂等。旧副本的不同值用例见 CCU-R2-F4。
- **CCU-R1-F5 — OPEN**。`docs/topics/claude-compact-usage/tasks.md:59–78` 已补迁移串行、两表备份恢复、Go/Swift 上限、兼容矩阵和金标。当前 schema 重试夹具及其定向验证仍缺，见本轮「严重问题」。
- **CCU-R1-F9 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:97–100` 已把开发产物和主控评审记录分开，并补上同请求多表示、重复归档、唯一归属和禁止分摊的验收。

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

- `docs/topics/claude-compact-usage/tasks.md:59–79` 明确 T8 迁移顺序、两表、备份恢复、Go 和 Swift 兼容面。单独过滤原生未知 schema 重试，Go 过滤包含现行计价用例。
- `docs/topics/claude-compact-usage/tasks.md:85–97` 给出跨捕获端点、陈旧副本、缺号双向、混合代次与首见异名归档的定向检查。验收端点覆盖首轮、部分发布、恢复和重建。
- `docs/topics/claude-compact-usage/tasks.md:101–104` 以原始记录为独立预期，分别对全量基线及剔除单调用全部副本的基线逐项比较。冻结输入的 29 次结构准入均通过，8 个会话中的普通日志和旧账本覆盖核对没有待排除重叠。

#### 📝 总结

- 评审者与方法。同一 Codex harness 的全新独立冷会话，GPT-6.2 Sol（high），修复者使用 GPT-6.3 Astra。逐条对照正式记录、基线测试函数、Swift Package 目标、冻结语料和 T1／T2 依赖。
- Reviewed state：分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/claude-compact-usage/tasks.md` blob `23908f1c95c8fbf00019b3645d3dd6c9d5a636cd`。
- 证据。`git hash-object`、`git diff --check`、`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 均退出 0。两项 `python3 -I -B -` 内联核验分别统计冻结 JSONL、隔离账本副本，最终均退出 0。账本探针首次在连接清理时退出 1，修正后取得计数。Swift 重试的函数和测试目标及 Go 计价测试名已静态核对。Go／Swift 套件、产品集成与完成证据门禁未验证。

#### 上轮发现处置

- **CCU-R1-F5 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:63`、`:73`、`:79` 纳入 `apps/macos/AgentDeckTests/EmbeddedHelperRunnerTests.swift:1227` 的成功夹具随当前 schema 更新，并保留两次拒绝与成功重试断言。该文件由 `apps/macos/Package.swift:23–27` 纳入测试目标。Go 过滤匹配 `internal/usage/request_pricing_test.go:71`、`:192`、`:225` 的用例。
- **CCU-R2-F1 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:59–60`、`:84–85` 接线 T1 编码器，用写入、冷查、接管和恢复的同键夹具核对。
- **CCU-R2-F2 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:85–86` 验证先计 20、部分助手只见 10、重启仍为 20、补齐后才接管。另以原始范围验证有证更正只发生一次。
- **CCU-R2-F3 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:65`、`:88`、`:96` 覆盖备份与部分恢复、混合代次、前置提交后中断、重启处理未变伴随文件。
- **CCU-R2-F4 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:86`、`:88` 明确已计 20 脱离后恢复陈旧 10 时仍为 20，并覆盖独立证据允许更正的分支。
- **CCU-R2-F5 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:87`、`:103` 验证缺号双向到达、只保留先计项、独立项照计及补齐同请求或不同请求后的两种结果。
- **CCU-R2-F6 — CLOSED**。`docs/topics/claude-compact-usage/tasks.md:93–96` 明确未知归属与发布前检查的接口责任，验收今日与历史跨批、异名归档、不可读恢复、取消和提交回滚。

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

- Reviewed state：分支 `t3/claude-compact-usage-design`，HEAD `c5558d0dfe50b2e01e00af06d3d44312d9882798`，`docs/topics/claude-compact-usage/tasks.md` blob `5e6e8385664cb6b615f7bb5e1c3d645439aef7ab`。
- 起因。同步迁移排号，只改一行。此前各轮通过的其余内容未改。
- 评审者与方法。执笔为 Claude `claude-opus-5-6`，`low`。评审为 OpenCode `openai/gpt-6.2-sol`，`low`，独立冷会话，与执笔不同 harness。只读核对差异、同文件其余排号或顺序说法，以及 Go 与 Swift 当前的核心版本号。
- 核对结论。主控裁定的核心迁移次序为 `versioned-client-adapters` 42、`incremental-ingest` 43、本专题请求和来源两表 44、`logical-record-pages` 45，I3 仅在需要新增 DDL 时占 46，`quota-stability` 最后装配，取 47 或 46。改动与裁定一致，也与本分支 Go 和 Swift 当前的 44 一致。没有漏改的旧排号，夹具条款里固定的 41 是历史值。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh claude-compact-usage`、`git diff --check` 均退出 0。未运行产品测试。
- 范围限制。排号以最终装配时主控核定为准。
