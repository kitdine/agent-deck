---
status: active
created: 2026-11-27
updated: 2026-12-02
---

# Claude 额度本地优先采集 — 任务

来源为 Beads `ad-claude-local-quota`。工作区 `agent-deck.claude-local-quota` 使用 `feature/claude-local-quota`，创建基线为 `main` 的 `2408fc96f0fc575f3cb849f6842abbd2badf2ce8`（含已发布的 v0.7.5）。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/menubar.md | [x] | [x] |
| ux/widget.md | [x] | [x] |
| ux/cli.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

本主题有菜单栏、Widget 与 CLI 三个界面，各有一份 UX 文档；契约只有一个领域，用一份架构文档。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `claude-quota-schema` | [x] | [x] |
| 2. `claude-local-identity` | [x] | [x] |
| 3. `claude-local-windows` | [x] | [x] |
| 4. `claude-refresh-policy` | [x] | [x] |
| 5. `claude-quota-cli` | [x] | [x] |
| 6. `claude-quota-sampling` | [x] | [x] |
| 7. `claude-quota-native` | [x] | [x] |

## 开始条件

实现开始前，先把 `main` 的 `4797304`（含额度换算与计价的第一批装配）合入 `feature/claude-local-quota`，以它作为架构所述的基线。行号以该提交为准；合入后行号漂移时，以符号为准。

所有测试只用临时目录与合成夹具，不读取真实的 `~/.claude.json`、`~/.claude`、`~/.agentdeck` 或已安装应用的状态，不运行真实的 `claude` 命令，不调用账号接口，不读取凭据。需求「实机验收」一节的 G6 和 G7 由操作者执行，结果记入对应任务的评审记录。

## 实现边界

### 1. `claude-quota-schema`

- 负责架构 A12：核心 schema 由 38 升为 39 的迁移，只加列、全部带默认值：`quota_windows_v2.account_evidence`、`quota_envelopes_v2` 的 `usage_attempted_at`、`usage_unchanged_runs`、`usage_interval_seconds`、`quota_identities.identity_source`。新列在本任务中只建立读写管道并保持默认值，取值逻辑由后续任务填写。
- 文件：`internal/store/migrations.go` 与 `CurrentSchemaVersion`；`internal/quota/store.go` 中新列的读写管道（`writeQuotaWindow` 冲突更新包含 `account_evidence`）；`internal/desktop/serving_schema.go` 与 Swift 镜像的兼容矩阵（`(37, 39)`、`(38, 39)` 兼容并保留为过期，36 及以下强制重建，未来版本拒绝）；`apps/macos/AgentDeckShared/DesktopWire.swift` 的核心版本上限；`internal/backup/backup.go` 的可移植导出清理、`validatePortableQuotaCore` 断言与恢复断言；A12 列出的 Go 与 Swift 版本断言测试；`desktop/fixtures/v1/`、`gui-json-contract.json`、快照性能夹具由各自的生产者重新生成，不手改。
- 验收 L3：`scripts/run-go-test.sh ./...`；schema 12、34、36 的升级测试与 `quota_sample_migration_test.go`、`pricing_facts_test.go` 升到 39，已有数据不改写；schema-ahead 拒绝；`TestRestoreQuotaIdentityCompactsExternalEmptyTable` 同时去掉 39 的列；导出中新列为默认值、恢复后为空；Go 与 Swift 的兼容矩阵与版本断言测试；两个架构的 Swift 构建。

### 2. `claude-local-identity`

- 依赖 `claude-quota-schema`。负责架构 A1、A2、A3 的 Go 部分与 A10 的身份降级，覆盖需求第 1、4、7、8 条中的身份与套餐。
- 文件：新增 `internal/quota/` 下的本地配置读取（位置规则与 `CLAUDE_CONFIG_DIR` 关闭分支、8 MiB 上限、只取两段的流式解码、单个窗口可缺、结构失败分类、按 `(size, mtime)` 跳过重复解码、缓存有效性）；`internal/quota/testdata/claude-config-2.1.332.sample.json` 与 provenance 文件；比较值沿用 `identity_secret.go` 的 `deriveClaudeComparison`，调用方改传 `oauthAccount` 的邮箱与组织；`internal/quota/refresh_schedule.go` 的 `runGuardedClaude` 与 `internal/quota/identity_transition.go` 的 `ApplyClaudeIdentity` 改以本地读取的身份观测作输入，取代 `auth status` 定时观测，`identity_source` 写入 `claude_local_config` 或 `claude_auth_status`；`internal/quota/claude_identity.go` 的 `ProbeIdentity` 与 `classifyClaudeIdentity` 只作兜底，沿用失败退避；`plan_display.go` 新来源与 A3 投影表；`identity_snapshot.go` 中 `plan_sources_json` 的 v2 对象读写，旧数组照旧读取；`internal/desktop/subscription_identity.go` 按 `identity_source` 选择 `identity.source` 与套餐投影规则。
- 不负责窗口写入（任务 3）与刷新调度（任务 4），也不改原生呈现（任务 7）。
- 验收 L3：隔离夹具证明位置规则、上限、两段缺失与单窗缺失的区别、缓存账号不一致时整份作废、size 与 mtime 未变时不重复解码；比较值与 `auth status` 派生的值相同，升级后已存基线不触发重新确认；A3 投影表五行逐行覆盖，`claude_max` + `default_claude_max_5x` 为 `Claude Max 5x`；`oauthAccount` 缺失时走兜底并沿用 `classifyClaudeIdentity`；本地来源不可用时身份回到 v0.7.5 行为；隐私哨兵：原始邮箱、姓名、`accountUuid`、`organizationUuid` 不出现在库、日志、备份与错误文本中。

### 3. `claude-local-windows`

- 依赖 `claude-local-identity`。负责架构 A4、A5、A6、A7，覆盖需求第 5、6、9 条中的窗口、归属与普通观测去重。
- 文件：`internal/quota/model.go`（`seven_day_model:*` 的 `ClaudeWindowMinutes`、`AttributionConfirmed` 对 Claude 改由投影计算）；按模型窗口的键与 slug 规则、`vendor_order`；`internal/quota/store.go` 中按来源限定的修剪取代无条件 `pruneWindows`，`account_evidence` 的取值；`CommitClaudeLocal`（`passive` 与 `usage_success`，`usage_success` 中的三个调度列更新由任务 4 调用时传入）；`CommitClaudeLocal`、`CommitClaudeUsage`、`CommitClaudeUsageFailure` 的周期序号检查改为 `<`；`identity_transition.go` 的 `invalidateClaude` 同时重置三个调度列；`identity_reconfirmation.go` 中 `CommitClaudeUsage` 的修剪改用新规则；`internal/desktop/subscription.go` 的 `sourceText`、失败取代、归属投影，以及 A9 表中已失效状态的无窗口取值（`QuotaContext` 非空时 `failure` 为 null、`reset_allowance_reason` 与 `plan_reason` 为 `not_reported`，桌面与 CLI 共用）；`internal/quota/alerts.go` 的失败取代；`internal/desktop/subscription_identity.go` 中 Claude 的 `quota_association`；`cmd/agentdeck/quota_capture.go` 与 `RecordStatusLineCapture` 的捕获门禁、只读密钥与事务内基线比对。
- 不负责 `/usage` 之后的三路分支与调度（任务 4），也不改采样写入（任务 6）。
- 验收 L3：同一 `fetchedAtMs` 重复读入不改写窗口、不触发重置提示；`claude_local_cache` 与 `claude_prose` 只修剪 `seven_day_model:*` 且遵守观测时间条件，StatusLine 从不修剪，缓存缺少共享窗口时已存 StatusLine 窗口保留；`CommitClaudeLocal` 在窗口为空、代次不符或周期更早时不改变任何状态；`passive` 保留五个失败列，`usage_success` 清空它们；同一周期内后续写入通过序号检查，更早周期被拒绝；换号时三个调度列重置；`/usage` 失败后更新的文件窗口在桌面投影与提醒中都取代失败；归属两个字段按 A6 覆盖来源混合、零窗口、StatusLine 比较值一致、不一致与缺失、尚无订阅基线，非 `identified` 时 `quota_association` 为 null；四种已失效原因下无窗口客户端的 `failure`、`reset_allowance_reason` 与 `plan_reason` 按 A9 取值，从未观测时仍为 `never_probed`；捕获门禁关闭时不读文件，密钥不存在时不创建。竞争测试覆盖捕获与刷新同时写入，`-race` 运行 `internal/quota` 与 `cmd/agentdeck` 的相关包。评审记录引用门禁 G6 的结果。

### 4. `claude-refresh-policy`

- 依赖 `claude-local-windows`。负责架构 A8 与 A10 的调度降级，覆盖需求第 2、3、4、8 条中的节拍与命令行。
- Go 文件：`cmd/agentdeck/quota.go` 中 `desktop quota-refresh` 先读本地文件再决定是否运行 `/usage`，新增 `--local-only`（与 `--manual` 同时给出为输入错误）；`internal/quota/scheduler.go` 的到期规则、2 分钟补探节流、空闲加倍与恢复、三个调度列的读写、本地来源不可用时回到按间隔运行；`internal/quota/claude.go` 的 `DefaultClaudeProseTimeout` 改为 25 秒，文字解析器接受任意 `Current week (<model>)` 行并按 A4 生成按模型窗口，前两行之一缺失仍为 `parse_failed`；`/usage` 之后重读文件的三路分支；`internal/quota/refresh_schedule.go` 的 `RefreshTimeout` 50 秒，`refreshProbes`、`RefreshLockDeadline` 与 `usageBudget` 按 A8 的保留量重新推导。
- Swift 文件：`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift` 与 `AgentDeckApp.swift` 的 30 秒节拍调用；只处理 `.claude.json` 本身、防抖 1 秒的 FSEvents 监听；`EmbeddedHelperRunner.swift` 的 `--local-only` 调用、`DesktopRefreshCoordinator` 的复用规则（进行中的是 `--local-only` 时完整或手动刷新在其后再运行一次，反之复用），`quotaRefreshTimeout` 55 秒。
- 验收 L3：虚拟时钟证明后台 `/usage` 四项到期条件、2 分钟限速、连续两次无变化才加倍且上限 60 分钟、实质变化或跨重置时恢复、手动刷新绕过间隔与退避但仍受门禁与单飞约束；`--local-only` 不运行任何探测；`fetchedAtMs` 前进与未前进两条路径、解析失败与探测失败；跨进程锁竞争与协调器复用规则的测试；缓存缺失与缓存不前进两种情形下，连续多个 30 秒节拍内 `/usage` 的次数受有效间隔约束；无法匹配的按模型行不影响前两行；Go 与 Swift 预算断言；两个架构的 Swift 构建。评审记录引用 G7 的实测结果。

### 5. `claude-quota-cli`

- 依赖 `claude-local-windows`；与任务 4 共用 `cmd/agentdeck/quota.go`，在任务 4 之后进行。负责架构 A9 与 [CLI UX](ux/cli.md)。
- 文件：`cmd/agentdeck/quota.go` 的 `agentdeck quota`：只读打开核心库，门禁允许时读取本地文件，按 CLI UX 第 4 节六条规则在内存中合并，规则 4–6 构造内存身份，规则 5（换号且缓存滞后）的无窗口取值（已失效状态的取值由任务 3 的共用投影提供），文本折叠条件，命令说明改为读取本地缓存文件且仍不探测、不写入；对应的文本与 JSON 渲染测试。
- 验收 L2：以隔离夹具运行真实命令，输出与 CLI UX 的 C1、C2、context-changed、换号缓存滞后四段标本逐项比对；门禁关闭时不读文件；没有已存身份或身份不一致时不混合文件与已存窗口；`identity.quota_association` 三态；测试中显式断言命令不运行 `claude`、不写库（核心库文件内容与 WAL 不变）、不创建身份密钥。

### 6. `claude-quota-sampling`

- 依赖 `claude-refresh-policy`（使用其 `/usage` 与重读）。负责架构 A11，覆盖需求第 9 条中的显式采样与额度换算。
- 文件：`cmd/agentdeck/quota_sample.go` 与 `internal/desktop/quota_sample.go` 为采样传入本地配置的位置（现为空 `home`）；`internal/quota/sample_store.go` 与 `sample_read.go` 的 `sampleEndpoint` 增加密钥标识并读写 `AccountDigest`，旧样本照旧读取；`internal/quota/sample.go`（端点来源选择、`AccountDigest` 与密钥标识、滚动窗口使用 `fetchedAtMs`、修剪按任务 3 的规则、`Sampler.publish` 对 Claude 只在两端摘要都存在且不同时判为换号）；`internal/quota/valuation.go` 与 `valuation_amount.go`（来源校验接受 `claude_local_cache`、四种端点组合、`session_uses_sampled_account` 与 `account_changed` 的 Claude 扩展、`PrecisionPP` 为空与 `reported_precision_unknown`、按模型窗口的 Pool `claude:<slug>` 与 `pool_unresolved` 显式分支）。
- 验收 L3：A11「采样不混合账号」按端点种类、基线有无与是否一致、比较值无法派生、本地来源不可用，以及 `/usage` 前后账号不同的组合逐项断言，不写入时窗口、信封、修剪、间隔、失败与失效状态和提醒都不变，下次刷新能建立或转换身份；同一毫秒的重置与窗口边界、修剪前的重置证据、缺失观测时间的文本与 JSON、`full` 与 `portion` 标签各有断言；四种端点组合与摘要为空的情形逐项断言；仅来源不同时保留样本并得到 `window_unverified`；共享窗口估值与现有额度换算回归一致；按模型窗口为 `pool_unresolved` 且 `ObservedDeltaPP` 照现有条件填写；旧样本按文字端点处理；`scripts/run-go-test.sh -race` 运行 `internal/quota`、`internal/desktop` 与 `cmd/agentdeck`，包括现有采样与刷新同锁的竞争测试；隐私断言：持久化的样本中没有原始邮箱、`accountUuid` 与 `organizationUuid`，只有派生摘要与密钥标识。

### 7. `claude-quota-native`

- 依赖 `claude-local-windows`（线上取值）与 `claude-local-identity`（套餐投影）；Swift 文件与任务 4 不重叠，可与任务 4、5 并行。负责架构 A13 与 A3 的原生呈现，以及 [菜单栏 UX](ux/menubar.md) 与 [Widget UX](ux/widget.md)。
- 文件：`apps/macos/AgentDeckShared/DesktopWire.swift`（`DesktopQuotaSourceV1` 改为容忍解码并增加 `claudeLocalCache` 与 `.unrecognized`，`DesktopPlanDisplayV1.Source` 增加 `claudeLocalConfig`）；`AppGroupSnapshotBytes.swift`、`WidgetDomain.swift`、`MenuBarPanelViews.swift` 中只对 Codex 开放的 `quota_association` 限制；`WidgetDomain.swift` 的 `quotaWindows(for:family:)` 对两个客户端都返回全部窗口，`WidgetViews.swift` 按 Widget UX 的规则放下全部内容、居中并填满，两个客户端用同一规则；`WidgetViews.swift` 的 `needsQuotaAttribution` 检查 `attributionConfirmed`；`MenuBarPanelViews.swift` 中 `claude_local_config` 的 `raw_only` 双原值呈现；来源名称 `Claude 本地缓存` / `Claude local cache` 加入 `apps/macos/AgentDeckApp/DesktopCopy.swift` 与 `Localizable.xcstrings`；`DesktopWireTests.swift` 与相关 Widget、菜单栏测试。
- 不改变 Widget 对失败客户端的现行规则（Beads `ad-c6cp`）。
- 验收 L3：菜单栏 UX「统一卡片」七条与「套餐的位置」四条在两端逐条断言（中英文、420 与 280 pt），两端平行数据得到相同的行序与样式；身份套餐写入 App Group 时按发布时刻复核，覆盖延迟发布、保留快照重发，以及到期早于、等于、晚于下次刷新请求的时间线条目；未知来源值不会让整份快照解码失败；新取值的解码与旧快照读取；两个架构的构建；按原生 WidgetKit 验收方法以隔离宿主核对菜单栏 L1–L6 与 Widget W1–W4 的中英文渲染，与原型标本对照，包括 medium 与 large 放下全部内容、垂直居中、占比达标，五、六个窗口完整不裁切，超出画布容量时按共享窗口在前、用量从高到低取舍且不遮挡归属句、登录行与页脚（有测试；实测的最大行数与临界行数写入评审记录并写回 Widget UX 第 3 节「实测要求」）。原型未运行的 `widgetContrast` 对比度检查在此补做或记为未执行。

## 专题收尾

最后一个任务评审通过后、专题关闭前完成：

- 按架构 A14 修订 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`，包括新的来源值、窗口键、Claude 的 `quota_association`、`agentdeck quota` 的本地读取与 JSON 消费者须容忍未知取值的约定；订阅额度探测、订阅账号与套餐辨识、额度换算三项契约修订落到 `docs/specs/`，不改写那些专题已有的文档。
- 实机结果见 [G6 窗口对账](reviews/claude-local-windows.md) 和 [G7 Intel 时限](reviews/claude-refresh-policy.md)。安装版大号 Quota 桌面验证记在 Beads `ad-claude-quota-real-acceptance`。
- 查询专题完成门禁。专题由版本契约 `v0-8-0-contract` 的第二批装配并入 `main`。
