---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# Claude compact 用量任务

来源为 Beads `ad-ingest-redesign` 的 I4，版本成员由 `v0-11-0-contract` 的 T8 承载。工作区为 T3 编排创建的隔离 worktree，分支 `t3/claude-compact-usage-design`，基线 `24b081e1ee789595abe661b077a5c3151a28bf27`。以下按[已定决策](requirements.md#已定决策)拆分实现，三份文档待独立复评。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| architecture.md | [x] | [x] |
| `ux/` | n/a | n/a |
| tasks.md | [x] | [x] |

`ux/` 不适用：本专题不新增 CLI、桌面 wire、菜单栏或 Widget 元素，用量变化经现有字段体现（[需求](requirements.md#影响面)、D4）。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `model-call-parser` | [x] | [x] |
| 2. `model-call-discovery` | [x] | [x] |
| 3. `claude-request-index` | [x] | [x] |
| 4. `compact-admission` | [x] | [x] |
| 5. `compact-history-upgrade` | [x] | [x] |
| 6. `compact-acceptance` | [x] | [x] |
| 7. `compact-spec-closure` | [ ] | [ ] |

## 依赖

- 全部任务依赖本专题需求、架构与本文评审通过。
- 任务 2 依赖 T1 来源种类与发现接口（H1、H2）通过评审并装配；任务 3、4 依赖 T2 的核心写入口与迁移编号（W1、W2）。按版本契约，T8 装配排在 T1、T2 之后。
- 任务 1 可提前准备隔离夹具，产品实施遵守版本契约的 T1 身份、游标与重放接口评审前置条件。
- 任务顺序：1 → 2、3（可并行）→ 4 → 5 → 6 → 7。共享文件同一时间只有一位写入者：`internal/usage/usage.go` 在任务 3、4、5 间串行。

## 实现边界

所有 Go 测试只经 `scripts/run-go-test.sh`。HOME、状态目录一律用临时目录，不读写真实 `~/.agentdeck`、`~/.claude` 或 App Group。只停自己启动的 PID。修复与评审轮只跑下列定向检查；评审 PASS 后的全量由 PR CI 承担。

### 1. `model-call-parser`

- 负责新文件 `internal/usage/claude_model_calls.go`、`internal/usage/claude_model_calls_test.go` 和合成夹具 `internal/usage/testdata/claude-compact/`。实现 [架构「解析」](architecture.md#解析) 的纯函数：输入一份 `.record` 的字节与所在会话目录名，输出候选调用和各判定结果的计数，不访问数据库。夹具只按字段结构合成，不拷贝真实记录。
- 覆盖：送出与返回配对、未配对、未回答、缺 `requestId`、空模型与 `<synthetic>`、`sessionId` 与目录不符、返回时间缺失或非法且同文件有效调用仍可计量、非 compact 带用量与不带用量、零用量、非法计数、同请求多条返回的同值合并、递增但无更正证据、其他冲突（含同值异模型与递增异模型）、`iterations` 与顶层不等、缓存写拆分、复用 `claudeRequestFacts`，覆盖 `speed` 为 fast/standard、缺失时 `service_tier=batch` 与空值不回退、无法解析的行。
- 验收 L1：`scripts/run-go-test.sh ./internal/usage -run 'TestClaudeModelCall'`，`go vet ./internal/usage`，`gofmt -l internal/usage` 无输出。

### 2. `model-call-discovery`

- 负责经 T1 适配器在 `claude` 下注册 `sidecar` 种类的 `claude_model_calls` 格式（仅 usage）：T1 落定的适配器文件（预计在 `internal/ingest/`），`internal/ingest/ingest.go` 的发现过滤，以及 `internal/session/session.go` 的会话侧排除（H1 不成立时由本任务按布局过滤）。只匹配 [架构「来源种类与发现」](architecture.md#来源种类与发现) 规定的布局，并声明变化即整读（H2）。
- 覆盖：正确布局被发现；其他位置的 `.record`、`.record` 目录、链接与不可读沿用 Claude JSONL 规则；会话列表、搜索与会话来源分类不出现该格式，分域覆盖不等候该格式的会话检查点；`.record` 不改变现有 Claude JSONL 的发现结果。
- 验收 L2：`scripts/run-go-test.sh ./internal/ingest`（整包），`scripts/run-go-test.sh ./internal/session -run 'Discover|Index|Scan'`，`go vet ./internal/ingest ./internal/session`。

### 3. `claude-request-index`

- 依赖 T1、T2 对接头。`internal/store/{migrations,store}.go` 在同一步建立[两张表](architecture.md#请求号索引与覆盖证明)，保留持有事件键，逐笔证据与待核复用 T1。迁移从 41 起按 T1 42 → T2 `checkpoint-upgrade` 43 → T8 两表 44 → T2 `logical-record-pages` 45 串行，I3 仅在需要新增 DDL 时占 46，否则不占号，T7 排最后（47 或 46）。以装配时主控核定的实号为准，每步完成兼容验证再交接，T2 核定组合头。
- `internal/usage/{usage,ingestion_statements,cold_publish,source_pipeline}.go` 和 `claude_request_index_test.go` 负责助手归并、按会话登记已计请求、T1 `claude-call:` 编码器接线与冷查。冲突退常规事务，可能重叠的来源不得提前分块提交。完整来源标记只证从头读完，部分追加不能补证。保留旧消息缺号路径，按实际事件键核对 T1 脱离及待核证据。提升普通 Claude 用量修订，保留选择性重放（H6）。
- 参照 `e385e969`、`bff3569f` 同步下列文件。T8 改变计量事实，Go 和 Swift 兼容表均要求新头同版发布，保留已明确的历史兼容对，拒绝超前版本。同步当前上限、前驱矩阵、快照失效与重建、当前和超前金标，不把历史样本批量改成新版本。
  - `internal/desktop/serving_schema.go`、`serving_cache.go`、同包 `{serving_schema,antigravity_proof_serving,subscription_identity}_test.go`，`cmd/agentdeck/serving_schema_contract_test.go` 的 `wantSchema` 和 `cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`。
  - `apps/macos/AgentDeckShared/DesktopWire.swift` 的 `maximumSupportedCoreSchema`、`compatibleCoreSchema(stored:current:)`，同目录 `EmbeddedHelperRunner.swift`，`apps/macos/AgentDeckVerification/main.swift`、`apps/macos/AgentDeckTests/{DesktopWireTests,DesktopRefreshCoordinatorTests,EmbeddedHelperRunnerTests}.swift`，`desktop/fixtures/v1/verify.swift` 和同目录 `snapshot-complete.json`、`snapshot-empty-client.json`、`snapshot-schema-ahead.json`。 `EmbeddedHelperRunnerTests.testUsageRoundUnknownSessionSchemaRetainsCountAndRetry` 的成功夹具从固定 41 改用当前受支持核心版本，保留 scan 和 bootstrap 的首次未知 schema 拒绝、计数保留及重试成功断言。
  - `internal/store/{serving_generation,antigravity_proof_schema,session_columns}_test.go`、`internal/store/*_migration_test.go`、`internal/backup/backup_test.go`、`internal/doctor/doctor_test.go`、`cmd/agentdeck/{main,source_coverage,quota_session_reporting}_test.go`、`internal/quota/identity_storage_test.go`、`internal/sessionorigin/selection_test.go`、`internal/usage/{request_facts,request_pricing}_test.go`。按实际头核对旧库、只读、迁移重入及超前拒绝。
- [便携备份](../../../internal/backup/backup.go#L304)经 `VACUUM INTO` 导出核心库，携带两表。新增测试核对导出恢复后请求归属、证明、混合代次脱离事件、逐笔证明与待核原因不丢，部分恢复只解除对应项，重扫不重计。导入 v0.10.0 及 T8 前一版备份应能迁移，初始不伪造完整证明，任务 5 验证首扫。
- 验收 L3。在隔离临时 HOME 中从仓库根执行，逐项确认用例命中。原生桌面完整回归留给 PASS 后的精确提交 CI。

```bash
set -eu
scripts/run-go-test.sh ./cmd/agentdeck -run 'TestNativeServingReaderSupportsCurrentCoreSchema'
scripts/run-go-test.sh ./internal/store ./internal/desktop ./internal/quota ./internal/sessionorigin ./cmd/agentdeck -run 'Test.*(Schema|Migration|Upgrade|ServingGeneration|SourceCoverage)'
scripts/run-go-test.sh ./internal/backup ./internal/doctor -run 'Test(ClaudeRequestIndexBackup|AntigravityBackupScrubsAndRestoresSchema39|RestoreRejectsUnsupportedSessionSchema|CheckOlderAndFutureSchemasAreSafeAndReadable|CheckUsageSchemaMatrixNeverLeaksSQL)'
scripts/run-go-test.sh ./internal/usage -run 'TestClaudeRequestIndex|TestRequestFacts|TestRequestPricing|TestIdentity'
go vet ./internal/store ./internal/usage ./internal/desktop ./internal/backup ./internal/doctor ./cmd/agentdeck
set -- desktop/fixtures/v1/snapshot-{complete,partial,empty-client,legacy,schema-ahead}.json
swift desktop/fixtures/v1/verify.swift "$@"
swift run --package-path apps/macos --scratch-path "$HOME/ccu-swift" AgentDeckFoundationVerifier "$@"
swift test --package-path apps/macos --scratch-path "$HOME/ccu-swift" --filter 'DesktopWireTests.testServingSchema'
swift test --package-path apps/macos --scratch-path "$HOME/ccu-swift" --filter 'EmbeddedHelperRunnerTests.testUsageRoundUnknownSessionSchemaRetainsCountAndRetry'
```

### 4. `compact-admission`

- 依赖任务 1–3。负责 `internal/usage/{claude_model_calls,usage,ingestion_statements,cold_publish,source_pipeline}.go`、对应 `*_test.go`。按[准入、暂缓与接管](architecture.md#准入暂缓与接管)接通两个方向的常规、冷写、重试与分批路径（W1、W3）。同事务完成持有者复核、写入、按键排重、诊断、显式刷新 `(claude, S)` 和覆盖提交。接管失败不得删除旧量。
- 用 T1 编码器核对写入、冷查、接管、脱离恢复、索引校验同键。覆盖非 ASCII、分隔符、跨会话同请求、跨端同会话、普通消息号含冒号。验证普通助手先到、追加及新文件冷写迟到、大文件跨块、同请求多消息、并发和回滚。跨路径两方向均刷新会话。
- 跨两次捕获，已计输出 20、迟到助手暂见 10，首次发布与重启仍为 20，补齐到 20 后等量接管。独立夹具用可复验原始范围证明旧解析错误，只更正一次。分别核对会话、归日、模型与四列。原件脱离后旧副本 10 不能覆盖 20，恢复与重建同验。
- 缺号普通消息与 compact 双向到达。已证独立照计，重叠未明只保留先计项、覆盖 partial，同代零重读。补齐请求号后分别验证同请求等量合并、不同请求独立计入。无关消息不被隔离。
- `.record` 变化整读绕开按路径删除，按键合并。验证追加不重计、整源移走保留、截短/删行/改写缺项改挂 `detached:claude:<hex>`、重复重建保留、恢复与定向重读净增为零。核对事件键、各列、归日、请求事实、`NULL` 轮次、计价和路由、[字段处置](architecture.md#字段处置)，工作信号与工具活动不变。缺失历史证明时保留原量，恢复后重判。
- 验收 L2，并发路径加定向 race：`scripts/run-go-test.sh ./internal/usage -run 'TestClaudeModelCall|TestClaudeCompact|TestClaudeRequestIndex|TestRequestFacts'`，`scripts/run-go-test.sh -race ./internal/usage -run 'TestClaudeCompact.*Concurrent'`，`go vet ./internal/usage`。

### 5. `compact-history-upgrade`

- 依赖任务 4。负责 `internal/usage/{usage,source_plan,source_pipeline}.go`、`internal/scanruntime/{change_set,scanruntime,serving}.go`、T1 Claude 格式选择器和两包对应 `*_test.go`。按[同轮计划](architecture.md#同轮计划与提交顺序)接入 `ReplayStep.Select`、依赖闭包和定向待办（H3、H6、W4、W5）。T1 需能表达首见归属未知，T2 需在批前补齐依赖、每次发布前检查放行条件。独立扫描、watch、serving 及 `Rebuild` 都先完成同会话普通日志，再提交伴随文件，保留各组内部优先序。
- D1 要求升级首扫补读全部现存记录。分别以旧版本 16 且元数据未变、只追加未完整、后到伴随文件、空库、路径逆序重建、并行乱序、今日伴随文件与历史日志分批为输入。首轮或单次重建即核对独立预期，至少一笔应计且净增非零，不允许用第二轮补齐。无依赖的会话不因 T8 重读。
- 首见异名归档置于历史批，今日批含同请求伴随文件。按记录会话核实归属前不发布完整结果。验证不可读恢复、取消及提交回滚保留待办，跨批恢复后同轮只计一次。
- 同一脱离路径分别保留旧代缺证 A 和新代已证独立 B，只恢复 A 并证实独立。前置提交后中断，重启应一次处理未变伴随文件，不要求 B 恢复。另验无证 B 仍须逐笔待核，独立项照计。核对来源迁移、旧及未知格式、跨端同名和 A1 四路径逐日、会话、模型归属。向 T2 提供定向读取量。
- 验收 L3：`scripts/run-go-test.sh ./internal/usage -run 'TestClaudeCompactUpgrade|TestClaudeCompactRebuild'`，`scripts/run-go-test.sh ./internal/scanruntime -run 'TestClaudeCompact|Upgrade|Coverage'`，`go vet ./internal/usage ./internal/scanruntime`。

### 6. `compact-acceptance`

- 依赖任务 5。开发交付物为 `internal/usage/claude_compact_acceptance_test.go` 的合成夹具测试和可复现的独立预期、实测对照命令。评审者独立核验，主控在评审阶段维护 `reviews/compact-acceptance.md`，开发不创建或改写评审记录。
- 按[核账方法](architecture.md#核账方法与四类样本)分别覆盖单次可归属、多次仅合计吻合、无前置累计、混有其他用量。每类至少一例，真实快照缺类时标注合成补足。用 `scripts/real-corpus.sh clone` 取得隔离输入，HOME 与 `--state-dir` 指向临时克隆。直接从原始记录独立列出满足独立、未覆盖、非零条件的会话、模型、日期和各 Token 列，不调用被测解析或计价代码生成预期。
- 对照独立建库的总基线和剔除目标调用全部副本的单项基线，逐项比较首次净增量。验证缺号重叠待核及消歧、异量无证不替换、有证更正、同量迟到助手接管总量不变，重复读取净增为零，顶层与 `iterations` 不重复相加。同请求多消息和多条返回、重复归档、来源移走再恢复与定向重读后只计一次。无法证明唯一归属时不新增、不分摊，组内与混合残差不得逐条归到模型、日期或费用。不按调研数量追补或推定收费。
- 验收 L2 加真实语料。运行 `scripts/run-go-test.sh ./internal/usage -run 'TestClaudeCompactAcceptance'`，交付隔离实测的复现命令和脱敏对照结果，同时核对 A1 四路径的 Claude 逐日、会话和模型归属。只保留快照 ID、清单摘要、分类计数及 Token 整数，清理临时克隆。

### 7. `compact-spec-closure`

- 依赖任务 6 通过。专题收口时同步 [`docs/specs/cli-design.md`](../../specs/cli-design.md) 的「Usage Collection and Attribution」来源清单、Claude compact 计量与保留规则、JSON 计数说明及版本历史行；必要时同步 [`docs/specs/cli-manual.md`](../../specs/cli-manual.md)。向版本收口提供发布说明要点：Claude 用量口径变化、历史补扫范围、回退限制。
- 验收 L0：`python3 scripts/check-docs.py`，`make check-whitespace`，`git diff --check`。
