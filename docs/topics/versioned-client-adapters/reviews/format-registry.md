---
status: active
topic: versioned-client-adapters
subject: format-registry
---

# format-registry 任务评审

## Round 1 — 2026-12-20

## 📋 任务 2 `format-registry` 独立评审

📊 评分 7.0/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

### 🔴 必须修复

#### VCA-T2-R1-F1 · P2 · 已提交事实丢失已有执行证明

- 位置 `internal/ingest/record_family.go:215`、`internal/ingest/record_family.go:233`、`internal/usage/usage.go:1813`。
- 事实与影响。查询只从事件表取键、账单会话、计量等列，构造 `FactIdentity` 时不传执行线程、原生身份或范围，证明数组始终只有来源键的摘要。用实际 Codex 扫描产生检查点，先断言其中含已证线程，再按该会话和有限区间查询，返回记录的 `Locator.Thread` 为空。Codex 原生响应也已经有独立的表示与执行范围资料。架构第 171–173 行要求在可用时保留执行定位与类型化证明。下游按同一执行比较时，账单会话和实际执行线程可能不同，来源摘要无法恢复这个区别。任务 3、4、5 的新证据表可以承接后续别名和脱离证明，当前已经持久化的证据仍需在此处返回。
- 修复方向。读取当前 schema 已提交且有证的线程和记录证据，保持客户端、会话和有限范围约束。返回脱敏的定位与类型化引用。增加扫描后读回线程的测试，并覆盖执行线程与账单会话不同的已有 Codex 记录。

#### VCA-T2-R1-F2 · P2 · 无法解析的同会话来源使依赖闭包误报完整

- 位置 `internal/ingest/replay.go:243`、`internal/ingest/replay.go:260`、`internal/ingest/replay.go:174`。
- 事实与影响。已确权客户端的行可携带持久化格式号。若同一会话的伴随来源携带当前登记无法解释的格式号，例如来源由更新登记写入、当前版本仍可打开同 schema 的库，`Dependencies` 会略过该行并返回 `Complete:true`。隔离测试用这种 Claude 主日志及伴随行，在主日志修订升至 17 且选择器未选中时，得到 `MigrateRevision:true` 和 `SkipBody:true`。系统由此把未知域的潜在依赖当作已证无依赖，违背架构的「未齐或不可判不得跳过」。已成功解析为仅用量的格式仍可在会话域安全排除。
- 修复方向。对实际会话中的同客户端未解析格式保持闭包不完整。若调用方先做域过滤，也要保留不可判行的信息供闭包判断。补上已知域不适用与域无法判断的对照，让未证依赖不能推进修订。

#### VCA-T2-R1-F3 · P2 · 生产会话路径绕过按格式修订

- 位置 `internal/session/telemetry_projection.go:65`、`internal/session/telemetry_projection.go:70`、`internal/session/antigravity.go:114`、`internal/session/antigravity.go:191`。
- 事实与影响。`codex-otel/v1` 已登记会话修订 6，遥测投影入口仍用全局 `ParserVersion` 写两张表。只把该登记的会话修订升到 8 后调用现有 `ProjectTelemetrySessions`，两张表都继续存 6。Antigravity 会话准备入口也用全局值比较和写入检查点，见该文件第 114、134、191 行。四种格式的初值正确，现行结果与 HEAD 一致，单独提高这两种格式的会话修订时，真实入口无法落实 AC7 的按格式行为。`tasks.md` 没有把这两个现有路径的版本接线交给后续任务。
- 修复方向。让现有投影和 Antigravity 会话检查点直接消费各自登记的会话修订，避免用 Codex 客户端的默认 rollout 修订处理 OTel。以实际写入、复用及另一格式和域的读取计数验证单格式升版。用量发布与 Antigravity 用量复用也适合用独立升版覆盖，见 4e。

### 🟡 低严重度发现

#### VCA-T2-R1-F4 · P3 · 登记的可变集合跨越所有权边界

- 位置 `internal/ingest/format.go:141`、`internal/ingest/format.go:159`、`internal/ingest/format.go:180`、`internal/ingest/format.go:212`。
- 事实与影响。`Registry` 声明不可变，构造及返回的 `Format` 仍共享域切片、修订 map 和步骤切片。隔离测试分别改构造参数和 `DefaultFormat` 的返回值，随后读到的 Codex 修订被改成 100、101。通过 `DefaultRegistry` 使用同样的公开入口会影响进程中的其他调用方，若与扫描并发还会读写同一个 map。现有生产调用方只读，本轮复现使用独立登记。
- 修复方向。隔离构造和查询边界的嵌套可变数据，或将这些集合保持私有并只导出只读查询。补入口、出口别名测试，覆盖 `ClientRevision` 的步骤切片。

#### VCA-T2-R1-F5 · P3 · 两个下游登记钩子缺少任务承接

- 位置 `internal/ingest/format.go:22`、`docs/topics/versioned-client-adapters/architecture.md:195`、`docs/topics/versioned-client-adapters/architecture.md:464`、`docs/topics/versioned-client-adapters/tasks.md:167`。
- 事实与影响。架构承诺向 OpenCode 提供 `Category`、`Display`、`Gone` 三个登记钩子，当前只声明 `Gone`。任务 7 明确承接识别、失败分类及词表，未安排 `Category` 和 `Display` 这两个登记接口。无法识别时依架构仍由发现根提供分类，也无法据此推导已识别格式的两个钩子已获承接。下游接逻辑来源时缺少承诺的分类和显示扩展点。
- 修复方向。补齐登记的钩子契约，现有格式可复用既有分类和显示逻辑。若计划在识别阶段接入，由主控明确补任务承接和下游验收。

### 🟢 通过的检查

- 比较 HEAD 旧分支与候选实现。Codex 用量仅 16 兼容，无纯补事实。Claude 用量兼容 9 至 16，7、8 纯补事实。Antigravity 及其余全部客户端名用量兼容 9 至 16，只有 8 纯补事实。低于区间含 -1、高于 16 的值均判过期。会话的 `sourceParserVersion` 对 Codex 返回 7，其余一律 6。以上覆盖 -1 至 17 以及区间外整数。
- `SourceClient` 保持现有发现根和 Antigravity 优先顺序。Codex、Claude 按原 `SourceGone` 规则和注入的 stat 判定，Antigravity 保留原生复验，空客户端仍走通用文件策略。当前新增接口未增加对真实用户目录的读取。
- 任务 2 的四项登记、版本矩阵、域发现、已证会话闭包、用量事务标记及快照接口声明都在请求范围内。公开接口用现有数据库和来源身份边界。未发现本差异提前编写 schema 迁移、识别器或后续结算写路。
- 现有用量修订等价测试击杀了把 Codex 兼容下限从 16 改成 15 的变异。闭包、事务回滚和隔离测试均带结果断言。现有 `FindCommittedUsage` 用例覆盖客户端、会话、族及范围、活跃和脱离状态与 Token，但只检查证明摘要的形状，漏过 F1。现有依赖测试覆盖空客户端和另一客户端，漏过 F2。测试自建登记的升版隔离足以验证相应查表规则，实际写入和复用还需要 F3 的入口覆盖。

### 📝 范围、方法及证据

- 评审者为独立冷上下文评审子代理。实际运行于 T3 Code 的 Codex harness，模型 `gpt-6.2-sol`，推理档位 `xhigh`。
- 工作树分支 `t3/versioned-client-adapters`，HEAD `9d76b7129ab0aa77fd9d0ffbcc7f0e24ac8f4539`。命令 `git diff HEAD -- internal ':!internal/quota' | git hash-object --stdin` 得到 `1c5b169e88e5f4bb8706b3df9026d2396aefa35f`，与请求相符。差异为 13 个文件，新增 1949 行、删除 15 行。额度任务及其记录在评审范围外。
- 方法为对照 HEAD 的实际代码逐分支核查，按 `requirements.md`、`architecture.md`、`tasks.md` 的任务边界与 `docs/specs/cli-design.md` 核对，再用隔离状态库和 overlay 验证。指定工作树没有 CodeGraph 索引，因此采用限域源码检查。
- `scripts/run-go-test.sh ./internal/sourceid/... ./internal/ingest/... ./internal/session/...` 通过。397 个顶层用例，559 个子用例，0 个顶层跳过。
- `scripts/run-go-test.sh ./internal/usage/... -run 'Format|Replay|ParserVersion|Inventory'` 通过。31 个顶层用例，4 个子用例，0 个顶层跳过。
- `scripts/run-go-test.sh -overlay <review-fixtures.json> ./internal/ingest ./internal/usage -run '^TestReview'` 中，依赖闭包和登记别名两项出现 `--- FAIL`，无编译失败。首次 Codex 夹具用的是不构成已证线程的短会话号，未据此下发现。改用合法 UUID，并在查询前用 SQL 确认该线程已提交后，`scripts/run-go-test.sh -overlay <review-fixtures.json> ./internal/usage -run '^TestReviewCommittedUsagePreservesKnownCodexThread$'` 出现预期的 `--- FAIL`，定位中的线程为空，且无编译失败。
- `scripts/run-go-test.sh -overlay <otel-revision.json> ./internal/session -run '^TestReviewTelemetryProjectionWritesItsRegisteredRevision$'` 出现预期的 `--- FAIL`，两张表记录 6，预期 8，无编译失败。`scripts/run-go-test.sh -overlay <codex-floor-mutant.json> ./internal/usage -run '^TestFormatRegistryParserVersionEquivalence$'` 出现 `--- FAIL`，无编译失败，变异已击杀。
- `git diff --check HEAD -- internal ':!internal/quota'` 通过。评审验证使用临时 HOME、状态根与合成来源，overlay 和测试日志随测试退出清理。全量 Go、race、整仓 vet 与真实语料均未执行。Beads、CEv1 与 Git 交付状态无操作。

#### 对 4a–4e 的逐条结论

- **4a。** 两处都在任务 2 的显式文件范围内。写入使用与过期判断相同的修订来源，Antigravity 复用条件保留原有等值比较。当前每个用量客户端返回 16，现有写入值和复用结果均与 HEAD 相同，原生读取版本 6 未被改动。
- **4b。** 与任务拆分一致。任务 2 在核心用量事务用 -1 与现有重读入口相容，会话域拒绝持久标记。`MarkSessionReplay` 根据持久键形及事件客户端证据只标已证行。独立会话待办、空集合保留、代际合并与清除由任务 3 及后续 incremental-ingest 接线。
- **4c。** (1) OTel 投影已有生产写入，没有在本专题后续任务找到版本接线，见 F3。(2) `Recognize`、`RecognizerVersion` 和 `Verdict` 由任务 7 的识别、修订失效与判定分支承接。`Category`、`Display` 无明确任务承接，见 F5。(3) 别名证据表及规范键更正由任务 3、4、5 承接，所以当前无别名时规范键等于事件键成立。可立即使用的执行证据仍须返回，见 F1。(4) `LogicalSnapshot` 和 `DatabaseAdapter` 在任务 2 交付接口，任务 9 明确用假适配器和事务替身验证，真实 SQL 快照及提交由下游 incremental-ingest 与 OpenCode 接线。
- **4d。** 一致。空值走 HEAD 的非 Codex 且非 Claude 分支，使用量区间 9 至 16、仅 8 纯补事实、会话修订 6，来源缺失保留通用文件判定。
- **4e。** D9b 去掉 `SourceClient` 的登记过滤，当前发现根只产出三个已登记客户端或空值，因此对当前默认登记等价。D26d、D26e 把发布版本和 Antigravity 用量复用换回全局 `ParserVersion`，当前所有用量版本都是 16，因此对固定候选等价。按 AC7 单独提高一项用量修订时，D26d 会继续写 16，D26e 会把已经以新版本保存的正确检查点判成不可复用。这两项在可独立升版的契约上有差异，当前存活无法证明生产接线已受保护。

## Round 2 — 2026-12-20

# 📋 任务 2 `format-registry` 独立复评

📊 评分 9.5/10

Verdict: PASS
Completion gate: VERIFIED

### 🧾 上轮发现处置（Round 1 -> Round 2）

- **VCA-T2-R1-F1（P2）· CLOSED**：`internal/ingest/record_family.go` 的 `FindCommittedUsage` 已补充左连 `usage_source_files`（限定 `e.client='codex'`、非 `codex:response:*` 且 `0 <= e.source_offset < s.cursor`）与 `usage_request_facts`（限定 `e.client='codex'` 且 `codex:response:*`），通过 `codexCommittedEvidence` / `codexResponseProof` 在可用时填充 `ExecutionLocator` 的 `Thread`、`Range` 与 `NativeID`，并附加类型化摘要证明（`codex-source-thread`、`codex-response-execution`、`codex-response-guardian`、`codex-response-unplaced`）。对 `guardian` 与 `unplaced` 作用域保持 `Thread`/`Range` 为空而不误报执行线程，对脱离后的响应记录通过 `sourceid.Detached` 保持定位与证明，对游标外或失配偏移退回未定位事实。`TestFormatRegistryCommittedCodexUsageKeepsExecutionEvidence` 已覆盖真实扫描回读、账单会话与执行线程分离、脱离与越界退回，且通过两项 overlay 变异击杀验证。
- **VCA-T2-R1-F2（P2）· CLOSED**：`internal/ingest/replay.go` 的 `Dependencies` 在未过滤行上对同客户端同会话行调用 `r.Resolve`，无法解析（未知格式号或跨客户端格式号）时将 `Complete` 置为 `false`，使 `noOtherDependency` 返回 `false`，阻止 `ReplayFor` 跳过正文或直接迁移修订；已解析为不服务当前域的已知格式（如会话域中的仅用量 sidecar）仍可安全排除并保持 `Complete: true`。`TestReplayUnknownFormatBlocksRevisionMigration` 覆盖了三类对照，且通过 overlay 变异击杀验证。
- **VCA-T2-R1-F3（P2）· CLOSED**：`internal/session/telemetry_projection.go` 的 `ProjectTelemetrySessions` 改为读取 `FormatCodexOTel` 在登记中的会话修订并写入 `session_sources` 与 `session_metadata`；`internal/session/antigravity.go` 的 `prepareAntigravity` 改为使用 `sourceParserVersion(ingest.Antigravity)` 执行复用判断、追加条件与检查点写入。`TestFormatRegistryTelemetryProjectionWritesItsRevision`、`TestFormatRegistryAntigravitySessionWritesAndReusesItsRevision` 与 `TestFormatRegistryAntigravityUsageWritesAndReusesItsRevision` 已覆盖写入、复用与降版重读；复评通过单格式升版 overlay（OTel 会话 6→8、Antigravity 会话 6→8、Antigravity 用量 16→17）及对应回退 `ParserVersion` 的变异测试确认三条真实入口均实际消费各自登记修订。
- **VCA-T2-R1-F4（P3）· CLOSED**：`internal/ingest/format.go` 新增 `cloneFormat`，在 `NewRegistry`、`Formats`、`Format`、`DefaultFormat`、`Resolve` 边界深拷贝 `Domains` 切片、`Revisions` map 及各 `Revision.Steps` 切片，并在 `ClientRevision` 中克隆已登记与未登记用量修订的 `Steps`（未登记会话修订 `Steps` 为 `nil`）。`TestFormatRegistryOwnsNestedCollections` 覆盖全部 5 个边界 × 3 个可变字段及 `ClientRevision`，且通过 overlay 变异击杀验证。
- **VCA-T2-R1-F5（P3）· CLOSED**：`Format` 已补齐 `Category func(sourceid.Key) string` 与 `Display func(home string, key sourceid.Key) string` 两个钩子（签名与 `docs/topics/versioned-client-adapters/architecture.md` 一致），四种内建格式全部登记对应钩子；`internal/ingest/source_failure.go` 提取 `transcriptIssueRoots`、`transcriptIssueCategory`、`transcriptIssuePath` 供 `SourceReadError.Issue` 与登记钩子共用，既有错误分类与脱敏路径行为不变。`TestFormatRegistryBuiltinSourceIssueHooks` 覆盖全部四种格式及 `unlistedPath`，且通过 overlay 变异击杀验证。

### 🔍 本轮新发现

无。

### ✅ 通过的核查项

- **修复引入项与现行行为等价性**：
  - `internal/session/telemetry_projection.go`、`internal/session/antigravity.go`、`internal/usage/usage.go`、`internal/usage/antigravity.go` 在默认初始修订（用量 16、Codex rollout 会话 7、其余会话 6）下写入值与复用判断与 HEAD `9d76b712` 完全一致。
  - `internal/ingest/source_failure.go` 仅为等价重构，`SourceReadError.Issue(home)` 仍基于 `home` 与相同根表判定分类和展示路径。
  - 全部 16 个变更文件均严格落在任务 2 `format-registry` 范围内，未提前引入任务 3 schema 迁移、任务 4 归属触发器、任务 5 不撤回发布写路或任务 7 `Recognize` 识别器。
- **既有判定等价性**：
  - `usageParserOutdated`、`factsOnlyUpgrade`、`currentUsageRevision`、`sourceParserVersion`、`SourceClient`、`DiscoveredSourceGone` 覆盖 Codex、Claude、Antigravity、OpenCode 及空客户端在 `-1..17` 版本与多路径/观察集下的对照均与 HEAD 一致。
- **测试保护力（overlay 变异抽查）**：
  - 9 项变异/回归探针（M1b、M2、M3、M4、M5、M6、M7a、M7b、M7c）全部产出 `--- FAIL` 且零编译错误；3 项单格式升版端到端探针（P1、P2、P3）全部通过。

### 📝 范围、方法及证据

- **评审者与环境**：独立冷上下文只读评审子代理；实际运行于 T3 Code 的 Antigravity harness，模型 Gemini Neon（High 档位）。未修改工作树文件，未执行 Git 提交/推送，未写 Beads 或 CEv1。
- **候选对象与指纹**：
  - 分支：`t3/versioned-client-adapters`，HEAD：`9d76b712`。
  - 范围：`internal/` 下除 `internal/quota` 外的 16 个未提交改动文件（+2442 / -33）。
  - 核对命令：`git diff HEAD -- internal ':!internal/quota' | git hash-object --stdin`
  - 实测指纹：`6dc727a130e373252f1575ba8d83e2343f41c974`（前后核对两次，均与预期一致）。
- **评审方法**：逐文件核对 16 个改动文件及 HEAD 差异，对照 `docs/topics/versioned-client-adapters/{requirements,architecture,tasks}.md`、Round 1 评审记录与 `internal/usage/codex_response_ledger.go` 等实际调用/存储契约；在隔离临时 `HOME`、`TMPDIR` 与 `AGENTDECK_STATE_DIR` 下运行定向 Go 测试、`go vet` 与 `-overlay` 变异/升版探针；所有临时文件已清理。
- **所跑命令与结果**：
  - `git diff --check HEAD -- internal ':!internal/quota'`：通过（退出码 0，无空白问题）。
  - `scripts/run-go-test.sh -v ./internal/sourceid/... ./internal/ingest/... ./internal/session/...`：通过（402 个顶层用例、584 个子用例、0 个跳过）。
  - `scripts/run-go-test.sh -v ./internal/usage/... -run 'Format|Replay|ParserVersion|Inventory'`：通过（33 个顶层用例、4 个子用例、0 个跳过）。
  - `go vet ./internal/sourceid/... ./internal/ingest/... ./internal/session/... ./internal/usage/...`：通过（退出码 0）。
  - Overlay 变异击杀（均经 `scripts/run-go-test.sh -overlay` 执行，0 编译错误，均记录 `--- FAIL`）：
    - M1b（`record_family.go` 跳过 legacy `thread_id` 填充）：`TestFormatRegistryCommittedCodexUsageKeepsExecutionEvidence` 击杀。
    - M2（`record_family.go` 去掉 `e.source_offset<s.cursor` 守卫）：`TestFormatRegistryCommittedCodexUsageKeepsExecutionEvidence` 击杀。
    - M3（`replay.go` 去掉未解析格式 `deps.Complete = false`）：`TestReplayUnknownFormatBlocksRevisionMigration` 击杀。
    - M4（`format.go` 去掉 `ClientRevision` 的 `Steps` 克隆）：`TestFormatRegistryOwnsNestedCollections` 击杀。
    - M5（`format.go` 破坏 `codex_archive` 分类匹配）：`TestFormatRegistryBuiltinSourceIssueHooks` 击杀。
    - M6（`format.go` 将 Codex 用量兼容下限 16 改为 15）：`TestFormatRegistryParserVersionEquivalence` 击杀。
    - P1 / M7a（`FormatCodexOTel` 会话修订 6→8）：原候选通过 `TestFormatRegistryTelemetryProjectionWritesItsRevision`；叠加 `telemetry_projection.go` 回退 `ParserVersion` 后击杀。
    - P2 / M7b（`FormatAntigravityTranscript` 会话修订 6→8）：原候选通过 `TestFormatRegistryAntigravitySessionWritesAndReusesItsRevision`；叠加 `session/antigravity.go` 回退 `ParserVersion` 后击杀。
    - P3 / M7c（`FormatAntigravityTranscript` 用量修订 16→17）：原候选通过 `TestFormatRegistryAntigravityUsageWritesAndReusesItsRevision`；叠加 `usage/antigravity.go` 复用回退 `ParserVersion` 后击杀。
- **边界与未跑项**：按验证约束未跑全量 Go 测试、未跑 `-race`、未接触真实用户目录或运行中的安装。
