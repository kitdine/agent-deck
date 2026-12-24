---
status: active
topic: versioned-client-adapters
subject: tasks.md
---

# tasks.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [VCA-R1-F1](requirements.md) · P1　四项决定仍可被当成待选方案，任务执行者可取消格式提示或继续删除缩短文件的历史。处置：OPEN

- [VCA-R1-F4](architecture.md) · P1　只修直接 EXISTS 仍会串客户端。处置：OPEN

- [VCA-R1-F5](architecture.md) · P1　通用删除排除了 codex:response:*。处置：OPEN

- [VCA-R1-F6](architecture.md) · P1　旧式 Codex 键包含模型和累计快照。处置：OPEN

- [VCA-R1-F7](architecture.md) · P1　逻辑键能写入文本列，但缺少数据库上界、复验、提交完成条件与会话域游标落点。处置：OPEN

- [VCA-R1-F8](architecture.md) · P1　C5 无条件跳过未变容器，会吞掉强制、修订和迟到证据重放。处置：OPEN

- [VCA-R1-F9](architecture.md) · P1　第一条完整记录不等于首个有效 session_meta。处置：OPEN

- [VCA-R1-F10](ux-cli.md) · P2　标本把 partial 放在域内，并称有警告仍显示 Scan complete 且警告走标准错误。处置：OPEN

- [VCA-R1-F11](ux-menubar-health.md) · P1　只有文字示意，任务 8 开发后才补框架标本，造成分解依赖倒置。处置：OPEN

- **VCA-R1-F12 · P1**　位置 `tasks.md:94-109,154-170,181-186`。任务 3 未明确跨端兼容表与夹具的验证，命令漏跑 CLI 跨端测试。任务 3、7、8 每轮都启动整套 macOS 测试，还包含无关的设置重启验收。
  - 依据 `cmd/agentdeck/serving_schema_contract_test.go:16`、`scripts/test-macos-app.sh:87-95,111-120`、`Makefile:78-79`。
  - 建议修复　按 e385e969、bff3569f 列出旧库测试、serving_schema、DesktopWire、EmbeddedHelperRunner、验证器、v1 及 synthetic-snapshot 夹具。加入 scripts/run-go-test.sh ./cmd/agentdeck -run TestNativeServingReaderSupportsCurrentCoreSchema；沿用隔离宿主，按受影响类选择 AgentDeckSharedTests、AgentDeckAppTests 或 AgentDeckWidgetTests，整套留到通过后。
  - 处置：OPEN

- **VCA-R1-F13 · P1**　位置 `tasks.md:206-217`。从 v0.9.0 分别升级会混入原有解析重读，可能掩盖候选对 v0.10.0 的额外重读。步骤也没执行全新建库，verify 只校验语料。
  - 依据 `requirements.md:103-104`、`docs/topics/v0-11-0-contract/tasks.md:67`。
  - 建议修复　先制备同一 v0.10.0 起点再独立运行两构建，补全新库、追加及两轮重建的具体流程、重读集合与各维度差异判据。保留 v0.9.0 仅作制备来源。
  - 处置：OPEN

#### 🟡 建议改进

无额外建议。

#### 🟢 优点

任务 2、3、4、5、7 已按共享文件串行，额度描述独立，未要求系统辅助功能或 Tab 验收。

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

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [VCA-R2-F1](architecture.md) · P1　任务 4（`docs/topics/versioned-client-adapters/tasks.md:119-125`）承接逐笔遥测替代，须补齐旧式 `token_count` 无 `response_id` 路径及「已证独立」与「无法排除重叠」判据的测试。处置：OPEN

- [VCA-R2-F2](architecture.md) · P1　任务 5（`docs/topics/versioned-client-adapters/tasks.md:133-138`）承接原生响应账本保留，须补齐非最后执行候选消失致 `measured=false` 与历史执行遇迟到 Guardian 到达两项反例。处置：OPEN

- [VCA-R2-F3](architecture.md) · P1　任务 5（`docs/topics/versioned-client-adapters/tasks.md:133-138`）承接旧式 Codex 异键更正与冲突暂缓，须按修正后的证明条件、冲突范围与重试终止规则更新测试要点。处置：OPEN

- [VCA-R2-F4](architecture.md) · P1　任务 7（`docs/topics/versioned-client-adapters/tasks.md:160-163`）承接格式识别，须增加「0 字节/纯空白明文 `.jsonl` 在稳定 EOF 认证完成、不阻断覆盖与 OTel 结算」用例。处置：OPEN

#### 🟡 建议改进

- **VCA-R1-F12（续） · P2**　位置 `docs/topics/versioned-client-adapters/tasks.md:100-115`。
  - 风险：第 1 轮已要求参照 `e385e969` 与 `bff3569f` 列齐 schema 升级连带修改与验证器。任务 3 虽已补齐 `DesktopWire.swift`、`EmbeddedHelperRunner.swift`、`verify.swift`、v1/synthetic-snapshot 夹具、CLI 跨端测试与定向 XCTest 选择器，但仍遗漏了 `bff3569f` 中同样硬编码 schema 上限 `41` 与 `42` 兼容矩阵的第二个原生验证器 `apps/macos/AgentDeckVerification/main.swift`（`AgentDeckFoundationVerifier`，`scripts/test-macos-app.sh:135-154` 的 CLT 验证路径），以及同样硬编码 `CoreSchema = 41` 与把 `42` 作为 future 的 `internal/desktop/antigravity_proof_serving_test.go`。提高核心 schema 版本后若漏改该文件，SwiftPM 验证器将直接失败。
  - 依据：`apps/macos/AgentDeckVerification/main.swift:126-127,154-160`（硬编码 `supportedCount == 41`、`maximumSupportedCoreSchema == 41` 与 `stored: 42` 兼容矩阵）；`internal/desktop/antigravity_proof_serving_test.go:60,431,492,545`；提交 `bff3569f`。
  - 建议修复：在任务 3 文件清单补入 `apps/macos/AgentDeckVerification/main.swift` 与 `internal/desktop/antigravity_proof_serving_test.go`（及 `internal/store/antigravity_proof_schema_test.go`），在任务 3 命令中补充 `AgentDeckFoundationVerifier` 的对应验证步骤（与 `scripts/test-macos-app.sh:135-154` 一致，不触碰真实状态）。
  - 处置：OPEN

- [VCA-R2-F5](architecture.md) · P2　任务 2、9（`docs/topics/versioned-client-adapters/tasks.md:80,187`）须随 `LogicalSnapshot` 缺席检测与 `Revalidate` 放行 MVCC 并发 WAL 追加的修正同步测试要点。处置：OPEN

- [VCA-R2-F6](architecture.md) · P2　任务 2、3（`docs/topics/versioned-client-adapters/tasks.md:80,99-100`）须明确待办表仅覆盖 `DomainUsage` 或给出与 `sessions.sqlite3` 自洽的边界。处置：OPEN

- [VCA-R2-F7](architecture.md) · P2　任务 3（`docs/topics/versioned-client-adapters/tasks.md:100-105`）要求迁移测试「嵌套在 `.codex/sessions` 下的 HOME 仍正确识别 Claude」，但未列出传入受信 HOME 的 `store` 接口改动及无变化发现元数据补齐（不破坏 AC1）的用例。处置：OPEN

- [VCA-R2-F8](ux-menubar-health.md) · P2　任务 8（`docs/topics/versioned-client-adapters/tasks.md:176-180`）须按修复后的 12 张无竖线标本核对，并明确 T5 装配前后的页脚比对边界与临时兼容 CSS 的清理时机。处置：OPEN

#### 🟢 优点

- 共享 `internal/usage/usage.go` 的任务 2、3、4、5、7 保持严格串行，任务 6 与任务 8/9 并行关系无环、粒度单轮可完成。
- 全部 Go 验证命令均经 `scripts/run-go-test.sh` 且为定向运行；`原生定向验证` 明确复用了 `scripts/test-macos-app.sh` 的隔离宿主与私有 DerivedData 并仅运行受影响类/方法选择器，不再每轮跑整套 macOS 测试与无关的设置重启验收；经核对所有列出的 XCTest 类名与方法名（`DesktopWireTests`、`DesktopRefreshCoordinatorTests`、`MenuBarViewModelTests`、`WidgetTimelineTests`）及 `TestNativeServingReaderSupportsCurrentCoreSchema`、`internal/watch` 均真实存在。
- 任务 10（`corpus-reconciliation`）彻底修好了第 1 轮 F13：以统一核验的 v0.10.0 起点 S 对照基线与候选，补齐空库 `N0`/`N1`、可观测读正文插桩、增量追加与两轮 rebuild，隔离要求完整且不触碰真实状态。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker，Antigravity / Gemini 4 Neon（XHigh），未参与起草或修复。核对任务依赖图、共享文件串行性、全部 Go/Swift/脚本命令与测试选择器真实性、对照 `e385e969` 与 `bff3569f` 核查 schema 升级清单，并对照上游 4 份文档复核覆盖矩阵。
- Reviewed state：分支 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：
  - `docs/topics/versioned-client-adapters/requirements.md` `cd7a079e033d3026939dd4ffeafad96631e0d1c8`
  - `docs/topics/versioned-client-adapters/architecture.md` `735ac8718cbc1766b040a3aeaa4230997803b202`
  - `docs/topics/versioned-client-adapters/ux/cli.md` `b684c214fd0b2853d0c0f083a16573c30707c7c2`
  - `docs/topics/versioned-client-adapters/ux/menubar-health.md` `2b04b01eb6c88fdfc14cdadb53a1d0de42d4c4ca`
  - `docs/topics/versioned-client-adapters/tasks.md` `477dc479098b781cebc319287b729442c14e3635`
- 证据命令与退出码：`git hash-object` 核对 5 份文档均匹配（退出码 0）；`git diff --check`（退出码 0）；`python3 scripts/check-docs.py`（退出码 0）；`bash scripts/check-topic-docs.sh versioned-client-adapters`（退出码 0）；`git show --stat e385e969 bff3569f` 与源码核验全部测试目标和选择器名称（退出码 0）。
- 未覆盖范围：未执行 Go、SwiftPM 或 Xcode 测试套件，未执行语料克隆与扫描，未访问真实状态或客户端目录，未执行 CEv1 门禁。

#### 上轮发现处置

- **VCA-R1-F1**：CLOSED。`docs/topics/versioned-client-adapters/tasks.md:20,48-51` 已锁定 D1–D4 交付映射并清除反向分支。
- **VCA-R1-F4**：CLOSED。任务 3、4 已补齐跨客户端同号、大小写 UUID、嵌套 `.codex/sessions` HOME 与空客户端反例；传入 HOME 的 `store` API 缺口另记为 `VCA-R2-F7`。
- **VCA-R1-F5**：CLOSED。任务 5 已纳入 `codex_response_ledger.go` 四个函数及原生响应删改/恢复用例；新反例另记为 `VCA-R2-F2`。
- **VCA-R1-F6**：CLOSED。任务 5 已纳入旧式累计改写、修订与截断同轮、旧键再现与冲突暂缓用例；新证明与冻结反例另记为 `VCA-R2-F3`。
- **VCA-R1-F7**：CLOSED。任务 2、9 已纳入假快照、令牌、提交复验、同大小更新、WAL 变化与换库同号用例；新接口反例另记为 `VCA-R2-F5`。
- **VCA-R1-F8**：CLOSED。任务 2、3 已纳入原因合并、优先于未变跳过、双会话定向重放与待办接线；会话域落表边界另记为 `VCA-R2-F6`。
- **VCA-R1-F9**：CLOSED。任务 7 已纳入前导记录后半行元数据续写、越过首批预算、无 `requestId`、同 `type` 异构、新增格式解缓存与冻结语料零误报核对；空明文文件覆盖阻塞另记为 `VCA-R2-F4`。
- **VCA-R1-F10**：CLOSED。任务 7 已要求按修正后的 CLI 标本断言文本通道、JSON 顶层 `partial` 与 `scan` 的 NDJSON 终态。
- **VCA-R1-F11**：CLOSED。`docs/topics/versioned-client-adapters/tasks.md:20,176-180` 已先置最终 UX 标本评审于分解批准之前，原生渲染比对留在任务 8；标本竖线与装配顺序缺口另记为 `VCA-R2-F8`。
- **VCA-R1-F12**：OPEN。虽已补齐 CLI 跨端测试、`DesktopWire`/`EmbeddedHelperRunner`、`verify.swift`、v1/synthetic 夹具与定向 XCTest 选择器，但任务 3 仍遗漏 `bff3569f` 中的 `apps/macos/AgentDeckVerification/main.swift`（`AgentDeckFoundationVerifier`）及 `internal/desktop/antigravity_proof_serving_test.go`。
- **VCA-R1-F13**：CLOSED。`docs/topics/versioned-client-adapters/tasks.md:199-227` 已改为以统一 v0.10.0 状态 S 作升级起点、补齐空库 `N0`/`N1`、可观测读正文插桩、追加增量与两轮 rebuild，v0.9.0 仅用于制备 S，步骤完整可执行且不碰真实状态。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **VCA-R2-F1 · P1**　`docs/topics/versioned-client-adapters/tasks.md:122-124` 的无 ID 双向单笔和独立项测试不足以证成正常防重终结。按本轮架构复评同号项增加多回合、纯追加、无变化和重启，断言已计量、待核范围及覆盖终态。纳入需求复评 **VCA-R3-F1** 的子线程反例，确保按执行线程判断。处置：OPEN
- **VCA-R3-F2 · P1**　`docs/topics/versioned-client-adapters/tasks.md:80,190-193` 的假快照和事务替身须随公共容器证明接口覆盖零成员复验、首批跨进程提交和全员缺席。详见本轮架构复评同号项。处置：OPEN

#### 🟡 建议改进

- **VCA-R3-F3 · P2**　`docs/topics/versioned-client-adapters/tasks.md:96-110,143` 的定向选择器跳过实际验证核心版本和金标的测试。
  - 真实触发场景。任务 3 将现行 41 升到下一版本，当前的首个超前值 42 将变成可用版本。按所列命令执行时，包内其他测试能正常运行，过期的 41/42 断言和两组旧金标仍可能未被核对。此项由仓库实际测试名称与本次必经迁移触发，与语料分布无关。
  - 依据。`internal/store/serving_generation_test.go:33-49` 的 `TestAntigravityProofServingGenerationBoundaries` 直接断言 41/42，不匹配第 105 行。`internal/desktop/fixtures_test.go:32-60` 的 `TestCanonicalFixturesAreReproducibleProducerOutput` 将 Go 产出与 v1 文件逐字比较，不匹配第 108 行。`cmd/agentdeck/snapshot_performance_contract_test.go:327-360,1305-1325` 的 `TestSnapshotPerformanceContractSyntheticCorpus` 校验 `synthetic-snapshot.json`，不匹配第 110 行的 `SyntheticSnapshot`。`cmd/agentdeck/source_coverage_test.go:17,93` 的两个现有测试以 `TestStoredOnlyCoverage` 开头，均不匹配第 110、143 行的 `SourceCoverage`。当前 CLI 包没有名称匹配第 143 行的测试，不能依靠退出码证明新增测试执行过。
  - 风险。Swift 解码有可能通过，但 Go 生产者与已登记 JSON 不一致，或读取端仍把可用版本当成未来版本。`scripts/run-go-test.sh:39-47` 原样传递过滤器，包退出 0 并不证明上述测试已运行。
  - 建议修复。给第 105 行加 `AntigravityProofServingGenerationBoundaries`，第 108 行加 `CanonicalFixtures`，第 110 行匹配 `SnapshotPerformanceContractSyntheticCorpus|StoredOnlyCoverage`。第 143 行明确新诊断用例名称并覆盖 `StoredOnlyCoverage`，从日志核实目标函数实际执行。保留定向验证范围。
  - 处置：OPEN

#### 🟢 优点

- `docs/topics/versioned-client-adapters/tasks.md:38-63,95-101,122-125` 区分并行与串行写入，任务 3 和 4 共用一次迁移并要求组合检验，避免半步 schema。定向原生验证与设置重启验收已分开。
- `docs/topics/versioned-client-adapters/tasks.md:204-224,226-230` 明确以同一 v0.10.0 稳定状态对照首扫、空库、追加和重复重建，要求实际正文读集。收尾依赖全部实现评审和证据。

#### 📝 总结

- 评审者与方法。同一 Codex harness 全新冷会话，`gpt-6.3-astra`、`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。静态核对文档集、11 项任务、依赖、文件范围、命令、Go 测试函数与 XCTest 目标。独立用 `rg` 扫描当前核心常量、兼容上限及 41/42 字面值，区分历史迁移、固定数据和随版本滚动项。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/versioned-client-adapters/tasks.md` blob `685b429e18b5ed0e141126beb5a51889ce4c9568`。`docs/topics/versioned-client-adapters/ux/cli.md` blob `b684c214fd0b2853d0c0f083a16573c30707c7c2` 与上轮一致，仅核身份。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh versioned-client-adapters`、`git diff --check` 均退出 0。`rg` 名称定位和 `awk` 按函数匹配最终退出 0，验证了 VCA-R3-F3 所列漏选。`Makefile:113,181` 目标、Go 包、Swift 验证器与五份输入存在。`apps/macos/AgentDeckTests/DesktopWireTests.swift:6,22,409,1083,1104` 的五个方法及所列测试类与工程目标可定位，`cmd/agentdeck/serving_schema_contract_test.go:16-27` 的跨端测试选择器命中。任务 1、9 新包和新用例属于待实现内容，当前零匹配未单独判缺陷。
- 未覆盖范围。未运行 Go、Swift、Xcode、原生界面、升级和版本组合验收，未查询 CEv1。静态核查不推定新增用例可通过。文档结构通过不代替上游设计通过。
- 结论。任务分解可保留，但任务 2、4、9 依赖的两项架构判据尚未闭合，任务 3 及 5 的定向命令仍需修正。

#### 上轮发现处置

- **VCA-R1-F12：CLOSED**。`docs/topics/versioned-client-adapters/tasks.md:96-116` 已补 `apps/macos/AgentDeckVerification/main.swift:126-127,154-160`、`internal/desktop/antigravity_proof_serving_test.go:60,431,492,545` 与 `internal/store/antigravity_proof_schema_test.go:11-19`，包含 FoundationVerifier 命令。未发现另一个必须滚动的 41/42 上限文件。实际函数漏选另记 VCA-R3-F3。
- **VCA-R2-F1：OPEN**。`docs/topics/versioned-client-adapters/tasks.md:124` 双向用例尚缺正常无 ID 抑制终态及同线程多回合续写证明。
- **VCA-R2-F2：CLOSED**。`docs/topics/versioned-client-adapters/tasks.md:136-138` 覆盖合法剩余表示、历史执行、迟到 Guardian、原键及脱离摘要恢复。
- **VCA-R2-F3：CLOSED**。`docs/topics/versioned-client-adapters/tasks.md:136-143` 明确旧式无 ID、冲突限定、独立新回合、重启、追加、待核原因和停止重试的预期。命令漏选另见 VCA-R3-F3。
- **VCA-R2-F4：CLOSED**。`docs/topics/versioned-client-adapters/tasks.md:163-166` 已要求空明文两域认证、后续增长识别及无关遥测正常结算。
- **VCA-R2-F5：CLOSED**。`docs/topics/versioned-client-adapters/tasks.md:80,190-193` 覆盖仅存活枚举、缺席差集、正常并发 WAL 和 T2 独立会话游标表。零成员复验另见 VCA-R3-F2。
- **VCA-R2-F6：CLOSED**。`docs/topics/versioned-client-adapters/tasks.md:80,95,193` 将 T1 用量事务与 T2 会话库待办拆开，并验证误入核心事务被拒绝。
- **VCA-R2-F7：CLOSED**。`docs/topics/versioned-client-adapters/tasks.md:95,100,219-220` 明确迁移不依赖 HOME、受信发现入口补列、嵌套根与不额外读取的验算。
- **VCA-R2-F8：CLOSED**。`docs/topics/versioned-client-adapters/tasks.md:182-185` 规定装配前后比对范围及临时样式移除，12 张标本复核见本轮健康页记录。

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

- `docs/topics/versioned-client-adapters/tasks.md:95-126,138-150` 把迁移联动、逐笔结算和历史保留分解到连续任务，并要求任务 3、4 在最终组合上核对同一迁移。选择器与日志验收指向具体顶层函数。
- 第 80、197 行把容器复验安排在接口定义和契约测试两处。零成员不造游标，区分首次空登记、旧谱系全员缺席、同库 WAL 与换库回滚。
- 第 126、138–140 行覆盖子线程归父账单、无 ID 双向到达、同秒与缺证、重启、无变化、仅后缀增长和共享旧键。第 10 项按相同历史比较增量与重建，能单列空库不可恢复的历史。

#### 📝 总结

- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/versioned-client-adapters/tasks.md` blob `052024199b9be82aeb3b93441a2d6f06ccdfe548`。
- 评审者与方法。Codex 独立冷会话，`gpt-6.3-astra`，`xhigh`。复评未提交的设计稿，核对本轮改动、前轮发现及相关代码。两份已通过的 UX 稿仅核对内容标识，未重评。
- 范围限制。指定工作树未含 v0.11.0 版本契约及 T2、T3、T8、I3 的专题正文。按本次给定的产品规则、T1 文档集及本树实现核对接口，未认证下游实现或联合验收。未运行产品测试、访问真实安装或查询 CEv1。
- 选择器核查。`scripts/run-go-test.sh:37-48` 以 `-count=1 -v` 透传参数并保留日志。第 105、108、109、110 行分别匹配 `internal/store/serving_generation_test.go:33` 的 `TestAntigravityProofServingGenerationBoundaries`、`internal/desktop/fixtures_test.go:32` 的 `TestCanonicalFixturesAreReproducibleProducerOutput`、`cmd/agentdeck/serving_schema_contract_test.go:16` 的 `TestNativeServingReaderSupportsCurrentCoreSchema`、`cmd/agentdeck/snapshot_performance_contract_test.go:327` 的 `TestSnapshotPerformanceContractSyntheticCorpus` 和 `cmd/agentdeck/source_coverage_test.go:17,93` 的两个 `TestStoredOnlyCoverage` 用例。第 145 行也匹配后两项只读覆盖测试，第 140、150 行明确新增诊断测试的名称及实际执行要求。
- 一致性。任务 4 的抑制终态、逐项保留和 10→14→17 验算对应需求 AC5、架构第 140–163 行。任务 5 的已读推进与失败回滚对应架构第 394、419–420 行。任务 2、9 的容器证据、空清单与提交前复验对应架构第 281–315、458、466 行。任务 11 负责在实现后修订 `docs/specs/cli-design.md:1950-1951,2874-2889` 的旧互斥规则。
- 证据。`git hash-object`、现有测试函数名定向 `rg`、`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。两份 UX 标识分别为 `b684c214fd0b2853d0c0f083a16573c30707c7c2` 和 `0da037d02f0e52a01ee183fefb39471bae9e32f7`。冻结原库和稳定基准对照、来源统计见同轮需求复评。已计 OTel 先到且与正量旧键重叠的样本为零，任务 4 单列定向夹具有必要。
- 结论。任务分解与本轮需求及架构一致。这里只核查命令与测试目标对应关系，新增的 `TestUsageDiagnoseEvidenceConflictAndStoredCoverage` 是实施交付项。实际用例、升级、重启与组合验证尚未执行。

#### 上轮发现处置

- **VCA-R2-F1：CLOSED**。第 124–126 行覆盖正常抑制后完整覆盖、已计 OTel 后多回合续写及不可信时间边界，第 138–140 行覆盖未决项和游标的持久化。
- **VCA-R3-F1：关联项 CLOSED**。第 126 行要求子线程执行、父会话记账的正反例，另测未知客户端和去掉谓词的失败。
- **VCA-R3-F2：CLOSED**。第 80、197 行覆盖零成员公共接口、跨进程首批、最后成员消失、换库及同库后续 WAL，并要求登记版本和代际条件提交。
- **VCA-R3-F3：CLOSED**。第 105、108、110、120、145、150 行命中原漏选函数，并要求逐项查阅实际运行日志，禁止验证时改写金标。
- **VCA-R2-F2、VCA-R2-F3、VCA-R2-F4：维持 CLOSED**。任务 5、7 保留合法剩余表示、旧式改写冲突、空文件与半行的验算。
- **VCA-R2-F5、VCA-R2-F6、VCA-R2-F7、VCA-R2-F8：维持 CLOSED**。任务 2、3、8、9 保留存活差集、分库事务、嵌套根补列和原生装配顺序。
- **VCA-R1-F1、VCA-R1-F4 至 VCA-R1-F13：维持 CLOSED**。原决定、身份及去重、重放与识别、两端验证、核心版本联动和同起点语料对照未回退。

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

- Reviewed state：HEAD `ca21ddf8b1e5038febd121524aec3de21dfc3f14`，`docs/topics/versioned-client-adapters/tasks.md` blob `01bf5299e922aaf488515e8c355987578e878517`。
- 起因。同步 `opencode-support` 的设计修订：新增未勾选任务 `9a opencode-conformance`（L2，依赖 9，与 10 并行，11 前完成），任务 11 的依赖与覆盖表随之更新。
- 评审者与方法。执笔为 Codex `gpt-6.2-sol`，`high`。评审为 Claude `claude-opus-5-6`，`high`，与执笔不同 harness。两次核对，第一次 FAIL 8/10，第二次本文档通过。只读，未运行产品测试。
- 第一次发现及处置。
  - **SYNC-R1-F2（P2）：CLOSED**。第一稿把新交付写进已完成并勾选的任务 9。现任务 9 正文与 HEAD 逐字相同，两个勾选保留，新交付全部移入 9a。
- 9a 的可执行性。范围、依赖、命令可执行；命令里的 `LogicalKey`、`DBSessionInterfaceConformance` 能匹配现有测试。新用例名须含 `OpenCodeContract`，否则命令选不中，实施时照此命名。
- 证据口径，主控裁定。9a 会改两个生产文件的注释，与任务 10 并行时任务 10 记录的构建不含 9a。交付 9a 时由评审确认这两个生产文件的差异只有注释；确认后任务 10 的对账证据继续有效，否则任务 10 在含 9a 的候选上重跑。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh versioned-client-adapters`、`git diff --check` 均退出 0。
- 范围限制。未评审任务 9a 的实现，它尚未开始；未核对 `claude-compact-usage`、I3、`quota-stability` 的文档。
