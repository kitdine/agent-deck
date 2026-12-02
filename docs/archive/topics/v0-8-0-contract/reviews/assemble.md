---
status: historical
retired: 2026-12-01
topic: v0-8-0-contract
subject: assemble
---

# Assemble Review

## Round 1 — 2026-11-28

## 📋 第一批装配评审：计价与额度换算

📊 总体评分: 9/10

✅ 结论: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，冷上下文只读，请求号 `v080-assemble-integration-review-e11-a1`。开发者为 OpenCode GPT-6.2 Sol（variant xhigh，请求号 `v080-assemble-integration-dev-e11-a1`），二者为不同的 harness。
- **Method**：只读核对 Git 对象与暂存差异，逐项检查冲突解决与新增交互；评审方另行运行定向测试与 Swift 校验，不直接采信开发者日志。
- **Scope**：第一批装配候选与 `main` 之间的集成交互。不是整个 `assemble` 任务，也不是版本验收；第二批 `claude-local-quota` 另行装配。
- **Reviewed state**：
  - 工作区 `agent-deck.subscription-quota-conversion`，分支 `feature/subscription-quota-conversion`，合并尚未提交，结果在暂存区；
  - source（HEAD）`5fd65f53e5f5f138de5da2c66754de4acd3f0805`，经合并提交 `9053d1bf8569818f0a00eabc89084742cdfaed74` 包含计价分支的 `05612b69dee5bf647d07020d67846c6953ba5e43`；
  - target（MERGE_HEAD）`main` `2408fc96f0fc575f3cb849f6842abbd2badf2ce8`，即 tag `v0.7.5`；
  - 共同基线 `a224b0b824d2cad451d3bd83153832d65506f0fe`；
  - 候选为暂存区中相对 HEAD 的 208 个路径，按路径排序的 `blob TAB path` 清单 SHA-256 为 `572adcce5c7ecf74f131d81bc6cba9ab420da5fb8e0351b177b3ba2919a3813d`，评审方独立复算一致。
- **Operation**：三方合并，带冲突解决。22 个文件冲突，由开发者解决；主控另在三份专题文档中记录迁移号的最终值。
- 完成门禁: NOT_VERIFIED

### 🔴 严重问题 — 必须修复

无。

### 🟡 改进建议 — 推荐

无。

### 🟢 优点

- **迁移**：v0.7.5 已发布的额度身份迁移保持 36，计价迁移顺延为 37，额度采样迁移顺延为 38，核心上限为 38。36 号迁移体与 `main` 逐字节一致。各发布 tag 的 schema 上限为 v0.6.0 30、v0.6.5 30、v0.7.0 35、v0.7.5 36，没有任何已发布构建写过 37，因此未发布分支按旧编号建的库不在升级目标内是安全的。从 36、34、12 升级，以及回滚重试，都有测试覆盖并通过。
- **服务端 schema 兼容**：Go 的 `serving_schema.go` 与 Swift 的 `DesktopWire.swift` 在整个矩阵上一致：上限 38；未来版本拒绝；31–35 到 36 接受；31–36 到 37 或 38 拒绝并重建；37 到 38 保留为过期并实时重投影订阅；38 到 37 拒绝。`serving_cache.go` 同时保留了计价的有效期检查与 v0.7.5 的订阅实时重投影。
- **桌面 wire**：两侧字段全部保留，没有丢失或改名；`replacingSubscription` 保留 `pricing`。v1 夹具、`gui-json-contract.json`（`price.list` 固定在 `2026-11-27T12:00:00Z`）和 `synthetic-snapshot.json` 都与各自的 Go 生产者一致，并通过两种 Swift 校验。
- **额度**：显式采样先取得已发布的刷新锁，再开刷新周期、核对投递守卫、固定 Claude 代次，然后才探测。写缓存时保留 `confirmed_generation`，从不调用 `PublishClaudeCaptureGate`，因此采样不能重开已阻断的捕获门禁。身份变化、认证失败和 Codex 换号时，样本都会作废。
- **备份与恢复**：可移植备份清除 `quota_session_samples` 与 `quota_identities` 并压缩；恢复先迁移到 38，再清理额度状态并压缩。
- **文档**：三份专题文档对 36、37、38 的记录一致。

### 📝 总结

**评审方执行的验证**，退出码全部为 0：

- 候选复算与 `git diff --cached --check`；
- `go build ./...` 与 `go vet ./...`；
- `scripts/run-go-test.sh -p 1 -count=1`，覆盖 `./internal/store`、`./internal/desktop`、`./internal/quota`、`./internal/backup`、`./internal/sessionorigin`；
- `./cmd/agentdeck` 的 schema 12 升级、端到端、快照性能、额度与桌面定向测试；
- `AgentDeckFoundationVerifier` 与 `desktop/fixtures/v1/verify.swift`。

**开发者的验证**：构建、vet、`make build-all` 和 Swift 检查都通过。全量 Go 首轮在三个包失败，修正后串行重跑通过；五个包的竞态测试以 `-p 1` 串行通过。主控核对过，首轮全量之后改动的文件都只落在这三个已重跑的包里。

**排除范围**：
- `main` 上未改动的运行时、Widget、应用生命周期、CI 与归档代码，由 v0.7.5 契约的装配记录和订阅账号与套餐辨识专题的评审覆盖；
- 两个成员专题内部未被合并触及的计价引擎与估值算法，由各自专题的评审覆盖；
- 完整 XCTest 未在本轮重跑。

**门禁**：完成门禁为 NOT_VERIFIED，因为 `assemble` 横跨两批，第二批尚未开始，任务边界的证据在两批都合入后统一记录。本轮 PASS 只认证上述候选的装配兼容性。

## Round 2 — 2026-11-29

## 📋 第二批装配评审：Claude 额度本地优先

📊 总体评分: 9/10

✅ 结论: PASS

- **Reviewer**：Claude Opus 5.5，effort medium，冷上下文只读新会话，请求号 `v080-assemble-integration-review-e11-b2`。成员任务的作者包括 Claude 与 Codex，各任务已由不同 harness 交替评审；本轮 Codex 额度不足，其他 harness 按用户要求不再派发，因此使用同 harness 的冷会话。
- **Method**：只读核对 Git 对象与两侧交互；评审方在隔离副本与临时状态中自行运行升级矩阵探针、只读覆盖探针与定向测试。
- **Scope**：`claude-local-quota` 与第一批合入后的 `main` 之间的集成交互。不是版本验收。
- **Reviewed state**：
  - target `main` `47973047c6d031f7b8803ebd76f6e3228e368333`，tree `5556a6147288010e707a89c458d972e2b6ebde7a`；
  - source `feature/claude-local-quota` `d4054b12701fa81e4da44b44ea3031bf0fc77a9d`，tree `cd38aa55c16d9bbfb426893849839a8f5c128fb2`；
  - `main` 是 source 的祖先，合并结果树等于 source 的树。
- **Operation**：按祖先关系为快进内容，没有冲突解决；经 PR 以合并提交进入 `main`，结果树不变。
- 完成门禁: NOT_VERIFIED

### 🔴 严重问题 — 必须修复

无。

### 🟡 改进建议 — 推荐

无。

### 🟢 优点

- **Schema 38 到 39**：从 12、30、35、36、37、38 升级都到 39，列定义、索引与触发器和全新库无差异；40 被拒绝。Go 与 Swift 的服务端兼容矩阵在 31 至 40 内一致。旧 schema 的只读库可直接运行 `agentdeck quota` 的本地覆盖，主库文件不变。导出清除新列，恢复后清空额度表并压缩。
- **样本与归属**：Codex 估值语义与第一批等价；Claude 的结构化、文字与混合端点和第一批的会话取数区间兼容；按模型窗口不进入共享池；换号或密钥变化时样本作废；39 之前的行不会被误判为已确认。
- **投影**：第一批的 pricing、conversion、subscription 字段没有删除或改名；新来源值与未知来源在各消费方都能解码；夹具与金标的生产者测试通过。
- **锁顺序**：捕获不取刷新锁，账号文件在写事务之前读取，没有锁顺序环。
- **规格**：`cli-design.md` v38 与手册和代码一致；规格评审的最后一项 CLQ-SPEC-R3-F1 在 `d4054b12` 中确认闭环。
- **隐私**：样本只存派生摘要与密钥标识；哨兵测试与探针输出中没有原始账号信息。

### 📝 总结

**评审方执行的验证**：`store`、`quota`、`desktop`、`backup`、`usage` 与 `cmd/agentdeck` 的定向测试；升级矩阵与旧 schema 只读覆盖两个探针；`desktop/fixtures/v1/verify.swift` 五份夹具；`AgentDeckFoundationVerifier`（在隔离副本中直接 `swift run`，未经 `scripts/test-macos-app.sh`，没有执行 XCTest）；`internal/quota` 的 race 子集 86 个顶层用例通过，没有数据竞争（首次运行在 600.8 秒处失败，与 Go 默认超时相符但日志已丢失，以 29 分钟上限重跑通过）。

**主控材料**：全量 Go 与 vet 在 `32320840` 上通过，`d4054b12` 与它只差两份规格文档。整包 race 中 `cmd/agentdeck` 只有 `TestRunQuotaCaptureChainsAndPersists` 失败，没有数据竞争；该用例有 200 ms 存储预算，main `47973047` 同条件下也失败（20 次中 1 次），本分支 20 次全部通过，载体为 Beads `ad-bug-quota-capture-200ms-test-flake`。

**排除范围**：成员任务内部未受影响的行为见 `docs/topics/claude-local-quota/reviews/`；第一批自身内容见第 1 轮；Claude 额度的操作者门禁与桌面 WidgetKit 验收尚未执行；压缩会话修复另行合入。完整 XCTest 与两个架构的 Swift 构建未在本轮重跑。

**门禁**：两批都合入后统一记录任务边界证据。本轮 PASS 只认证上述候选的装配兼容性。

**评审后的增量**：PR #92 的 desktop 任务在 `d4054b12` 上因测试中的 OCR 几何检查误判而失败。修复只改 `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift` 与 `claude-quota-native` 评审记录，经独立复评通过（请求号 `v080-claude-local-quota-t7-rereview-e11-ci1`，见该记录第 7 轮）。source 变为 `21aefa2e8a710957605793a482428025a1479d3d`，tree `ab0fbf77ce7a7a23b86271753b6465051c55ecbd`，仍以 `47973047` 为祖先；产品代码与上述评审对象一致，装配结论不变。

**合入**：PR #92 的 9 项 CI 检查在 `21aefa2e` 上全部通过（Go race 第 1 分片首次因 `internal/backup` 整包超过 20 分钟上限失败，没有用例失败或数据竞争，同一任务的 `store`、`usage` 也比 `main` 慢约 1.4 倍，重跑通过）。合并提交 `faeb8ab80d4cfbd8ba171eb430844953b51d01b6`，父提交 `47973047` 与 `21aefa2e`，tree `ab0fbf77ce7a7a23b86271753b6465051c55ecbd`，等于评审增量后的 source。两批都已进入 `main`：第一批 `47973047c6d031f7b8803ebd76f6e3228e368333`（PR #91）。

**随版本交付的缺陷修复**：四项 Lane A 修复在第二批之后进入 `main`，各有独立评审与门禁，不改变成员。

- 压缩的 Codex 会话：PR #93，合并提交 `2bdc8303e49278f5227c8184256b41b987290b97`，tree `decec36a81e6a2ea85e41b61c910ee9c1fed952f`。
- 历史请求的计价事实：PR #94，合并提交 `8313192d7e6c8c8bc528fa31ee3077c920c9a056`，tree `85f14ddac7eb4d9c5f6bd45c44e80cecca9e1296`。来自对 PR #91 的事后 GitHub Codex 评审；PR #92 的同类事后评审没有发现。
- 共享扫描卡死与分类过慢：PR #95，合并提交 `878a62b2c0a2755e4d1103d97afd38a5955c3997`，tree `3c23000f744ec9adff8ca0a2e2290e07667a6583`。卡死由 PR #93 引入，在 RC 前的隔离真实状态复验中发现。
- Claude 请求地区与两条价卡：PR #96，合并提交 `fce1f5205551ff64ba13e67cc4f7985496720ca3`，tree `1e05055a264493bd9149878d4ab55d1f544efa75`。同一复验发现真实数据上的 API 等价金额全部不可用。

## 任务门禁回写 — 2026-12-01

第 1、2 轮中的 `NOT_VERIFIED` 是当轮的状态。两批都合入后，CEv1 WorkUnit `v0-8-0-contract:assemble` 在 ContentState `v0-8-0-contract:assemble:state:faeb8ab80d4c-0551a0d4e787` 上记录了 membership、integration、records 三项证据，结果均为 pass。该结论只覆盖两批装配，不覆盖其后的四项缺陷修复、rc.2 内容和版本验收。
