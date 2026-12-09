---
status: historical
topic: antigravity-support
subject: architecture.md
retired: 2026-12-09
---

# 评审记录：antigravity-support / architecture.md

## Round 1 — 2026-12-01

### 📋 评审报告：antigravity-support / architecture.md

📊 综合评分: 68/100

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

- **ARCH-R1-F1** `[P1]` [architecture.md:153](../architecture.md#L153)（关联 [architecture.md:303](../architecture.md#L303)） — **`DesktopFullRefreshTrigger.providerSwitch` 与顶栏按钮 `keyEquivalent` 会突破 Option B ToS 硬边界并意外执行 `agy -p`**
  - **行为风险**：§4.4 仅分流顶栏按钮与 `⌘R`，遗漏现行 Swift 协调器中 `.providerSwitch` 也走 `--manual` 链路，且顶栏 `StableRefreshNSButton` 本身将 `keyEquivalent = "r"` 绑定在同一 action。实现后会造成切换 Codex/Claude Provider 时自动触发 `--manual` 并执行 `agy -p "/quota"`（及 `/credits`），直接违背 [requirements.md:75](../requirements.md#L75) 与 [ux/menubar.md:56-57](../ux/menubar.md#L56-L57)。
  - **证据**：[EmbeddedHelperRunner.swift:2513-2538](../../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2513-L2538)（`quotaIsManual` 包含 `.providerSwitch`）、[EmbeddedHelperRunner.swift:1965-1966](../../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L1965-L1966)、[EmbeddedHelperRunner.swift:2889-2920](../../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2889-L2920)、[EmbeddedHelperRunner.swift:3068-3193](../../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3068-L3193)；[MenuBarSurfaceView.swift:741-747](../../../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L741-L747) 将 `button.keyEquivalent = "r"` 挂在同一 `#selector(Coordinator.activate)`。
  - 💡 **定向修复**：在 §4.4 与 §7.2 将 `QuotaRequestPriority` 与 `DesktopQuotaRefreshing` 细分为四级（`localOnly`、`periodic`、`legacyManual`、`explicitManual`），使 `⌘R`、`.providerSwitch` 及非按钮旧 `manual: true` 调用走 `legacyManual`（`--legacy-manual`，Antigravity 仅本地刷新且 `merged` 禁止自动升格为 `explicitManual`），仅顶栏按钮指针/VoiceOver 激活走 `explicitManual`（`--manual`）；从 `StableRefreshNSButton` 移除 `keyEquivalent = "r"` 并将 `⌘R` 独立绑定至 `.legacyManual`。
  - **处置**：`-> open`

- **ARCH-R1-F2** `[P1]` [architecture.md:134](../architecture.md#L134)（关联 [architecture.md:147-149](../architecture.md#L147-L149)、[architecture.md:297](../architecture.md#L297)） — **Antigravity 通知投递守卫（Delivery Guard）缺少 xattr/pending 隔离、首次捕获未初始化死角与多端 `state_root_id` 证明缺失**
  - **行为风险**：(1) §7.1 遗漏 `.pending` 暂存文件与目录 xattr 名，复用 `user.agentdeck.quota-delivery-lock` 会与 Claude 冲突；(2) StatusLine 捕获先于首次刷新时若守卫未初始化，不初始化会持续丢弃换号/签出失效，无锁 `prepare()` 则引发竞态；(3) `desktopQuotaRefreshResult` 单一 `state_root_id` 与 `QuotaAlertNotifier` 仅守卫 Claude 会把 Claude 证明误授给 Antigravity 或绕过代次守卫发送过期账号通知。
  - **证据**：[quota_delivery_file.go:15-17](../../../../../internal/quota/quota_delivery_file.go#L15-L17)、[quota_delivery_guard.go:30-158](../../../../../internal/quota/quota_delivery_guard.go#L30-L158)、[cmd/agentdeck/quota.go:310-371](../../../../../cmd/agentdeck/quota.go#L310-L371)、[alerts.go:84-256](../../../../../internal/quota/alerts.go#L84-L256)、[QuotaAlertNotifier.swift:70-149](../../../../../apps/macos/AgentDeckApp/QuotaAlertNotifier.swift#L70-L149)、[EmbeddedHelperRunner.swift:1979-1983](../../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L1979-L1983)。
  - 💡 **定向修复**：在 §7.1 显式声明 Antigravity 全套 4 个物理对象名（`quota-delivery-antigravity.lock`、`.quota-delivery-antigravity.lock.pending`、`user.agentdeck.quota-delivery-antigravity-lock`、`quota-delivery-antigravity.epoch`）；规定 `desktop quota-statusline enable --client antigravity` 与含 Antigravity 的 `desktop quota-refresh` 在 `quota-refresh.lock` 下初始化和校准守卫，捕获路径绝不无锁 `prepare()`；明确 `desktopQuotaAlertEnvelope`、`QuotaAlertNotifier` 与 `internal/quota/alerts.go` 按端独立校验（跳过 `used_percent_known=0` 或空 `resets_at` 窗口）。
  - **处置**：`-> open`

- **ARCH-R1-F3** `[P1]` [architecture.md:94](../architecture.md#L94)（关联 [architecture.md:60](../architecture.md#L60)、[architecture.md:218](../architecture.md#L218)、[architecture.md:281](../architecture.md#L281)） — **便携备份恢复 `validateOriginState` 硬编码双端白名单，会直接拒绝含 Antigravity 会话覆盖的归档**
  - **行为风险**：用户对 Antigravity 会话执行 `session classify` 后，`backup create` 导出成功，但 `backup restore` 将因 `validateOriginState` 永久报错 `ErrInvalidArchive: origin override`；同时 `sessionorigin.Selection` 独立硬编码 `codex|claude`。
  - **证据**：[backup.go:196-198](../../../../../internal/backup/backup.go#L196-L198)（及第 361 行）检查 `client NOT IN ('codex','claude')`；[selection.go:50](../../../../../internal/sessionorigin/selection.go#L50) 独立于 [sessionorigin.go:473](../../../../../internal/sessionorigin/sessionorigin.go#L473) 的 `knownClients`。
  - 💡 **定向修复**：在 §3.2、§6 明确扩展 `validateOriginState` 接受 `('codex','claude','antigravity')` 并在 §9 补往返测试；在 §2.2 明确 `sessionorigin/selection.go` 与 `knownClients` 共享三端白名单。
  - **处置**：`-> open`

- **ARCH-R1-F4** `[P1]` [architecture.md:121](../architecture.md#L121)（关联 [architecture.md:190-196](../architecture.md#L190-L196)、[architecture.md:220-277](../architecture.md#L220-L277)） — **Core Schema 40 持久化契约存在三处硬缺口（未知 `resets_at` 读写崩坏、`registered_boot<>''` 约束冲突、`disabled: true` 迟到复活与中途重置丢失）**
  - **行为风险**：(1) `quota_windows_v2.resets_at` 读写均无空串分支，零值会写入 `"0001-01-01T00:00:00Z"` 或解析报错，且 `used_percent_known=0` 的占位 0 会污染 `ApplyObservation` 触发假重置；(2) `CHECK (registered_boot<>'')` 在无法读取 boot ID 时触发 SQLite CHECK 失败；(3) `disabled: true` 直接删行会让同代较早非禁用迟到帧复活，且未向 `quota_antigravity_samples.start_json` 保留已观测中途重置。
  - **证据**：[migrations.go:384-423](../../../../../internal/store/migrations.go#L384-L423)、[internal/quota/store.go:166-341](../../../../../internal/quota/store.go#L166-L341)、[state.go:84-99](../../../../../internal/quota/state.go#L84-L99)、[refresh_stamp_other.go:5-6](../../../../../internal/quota/refresh_stamp_other.go#L5-L6)、[capture_entry.go:18-27](../../../../../internal/quota/capture_entry.go#L18-L27)、[sample_store.go:114-152](../../../../../internal/quota/sample_store.go#L114-L152)。
  - 💡 **定向修复**：在 §6 明确未知 `resets_at` 存空串 `''` 且读写映射零值/`null`+`not_reported`，`used_percent_known=0` 不更新 `prior_*` 不参与差值重置判定；为 `quota_windows_v2` 增加 `disabled` 墓碑列（按 `observed_at` 覆写并保留中途重置，或同步执行 Antigravity `retainPrunedResets`，读投影/归属/采样/提醒统一过滤 `disabled=0`）；统一 `registered_boot` 允许 `''`（按跨开机可排序/fail-closed 规则）或明确 boot ID 缺失时的安全错误码。
  - **处置**：`-> open`

- **ARCH-R1-F5** `[P1]` [architecture.md:82-89](../architecture.md#L82-L89)（关联 [architecture.md:287-299](../architecture.md#L287-L299)） — **Swift Wire/App Group 解码与隐私边界冲突（`remaining_amount` 直泄 App Group、严格枚举解码崩盘、Health 词表剥离恢复动作）**
  - **行为风险**：(1) `AppGroupQuotaClient.windows` 直接复用 `[DesktopSubscriptionWindowV1]`，新增 `remaining_amount` 会直接写入 `desktop-snapshot-v1.json` 违背 Epoch 7 决策 1；(2) `DesktopQuotaReasonV1` 为严格枚举且缺 4 个新值、`DesktopSubscriptionClientV1`/`AppGroupQuotaClient` 硬编码 `codex|claude`、`DesktopQuotaSourceV1`/`DesktopPlanDisplayV1.Source` 缺新来源，将致解码崩溃；(3) `DesktopHealthCheckV1.validReasons` 与 `health-vocabulary.json` 缺失 4 个含 `antigravity` 的 reason 组合，导致桌面端静默剥离 `recoveryCommand` 且词表一致性测试失败。
  - **证据**：[AppGroupSnapshotBytes.swift:51-208](../../../../../apps/macos/AgentDeckShared/AppGroupSnapshotBytes.swift#L51-L208)、[DesktopWire.swift:1661-1769](../../../../../apps/macos/AgentDeckShared/DesktopWire.swift#L1661-L1769)、[DesktopWire.swift:2034-2209](../../../../../apps/macos/AgentDeckShared/DesktopWire.swift#L2034-L2209)、[health-vocabulary.json:32-36](../../../../../desktop/fixtures/v1/health-vocabulary.json#L32-L36)。
  - 💡 **定向修复**：拆出独立 `AppGroupQuotaWindow` 彻底排除 `remaining_amount`/原始 pool/precision/Credits，明确共享窗标识传递机制；扩展 `DesktopQuotaReasonV1` 为 `QuotaWireToken` 并补齐客户端与来源枚举；同步更新 `DesktopHealthCheckV1.validReasons`、`health-vocabulary.json` 与双语文案表。
  - **处置**：`-> open`

#### 🟡 建议改进（推荐修复）

- **ARCH-R1-F6** `[P2]` [architecture.md:64-66](../architecture.md#L64-L66) — **Antigravity `personal_subscription` 调用 OpenAI 模型时会误套用 ChatGPT 订阅长上下文免加价与倍速政策**
  - **行为风险**：现行 `catalog_pricing.go` 仅按 `Channel == "personal_subscription"` 查询 OpenAI `chatgpt_subscription` 政策而未限 `event.Client == "codex"`，会导致 Antigravity 订阅调用 OpenAI 模型时错误免除长上下文加价并套用 ChatGPT `PolicyID`。
  - **证据**：[catalog_pricing.go:325-338](../../../../../internal/usage/catalog_pricing.go#L325-L338)、[price-rules-v2.json:632-642](../../../../../internal/usage/price-rules-v2.json#L632-L642)、[session_quota.go:96](../../../../../internal/usage/session_quota.go#L96)。
  - 💡 **定向修复**：在 §2.3 明确将 `chatgpt_subscription` 政策查询限定于 `event.Client == "codex"`，并注明 `session_quota.go` 仅对版本登记已证共享池填充 Antigravity `call.Pool`。
  - **处置**：`-> open`

- **ARCH-R1-F7** `[P2]` [architecture.md:140-145](../architecture.md#L140-L145)（关联 [architecture.md:305](../architecture.md#L305)） — **`desktop quota-settings` 控制面缺少按端 StatusLine 预览/多端恢复的 Additive Wire 契约，且未切断 Swift 直读原生配置文件路径**
  - **行为风险**：现行 `desktop quota-settings` 仅有 Claude 单端布尔 `settings.statusline` 与单对象 `statusline_restore`；Swift `QuotaSettingsController` 直读 `~/.claude/settings.json`；且 `runDesktopQuotaSettings`/`runDesktopQuotaStatusLine` 现未持 `quota-refresh.lock`。
  - **证据**：[quota-settings 评审基线](https://github.com/kitdine/agent-deck/blob/73e6f01dd1747cac714884ef89af1e7a70349282/cmd/agentdeck/quota.go#L553)、[quota-statusline 评审基线](https://github.com/kitdine/agent-deck/blob/73e6f01dd1747cac714884ef89af1e7a70349282/cmd/agentdeck/quota.go#L742)、[EmbeddedHelperRunner.swift:1802-1895](../../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L1802-L1895)、[QuotaSettingsController.swift:49-224](../../../../../apps/macos/AgentDeckApp/QuotaSettingsController.swift#L49-L224)、[internal/quota/settings.go:34-99](../../../../../internal/quota/settings.go#L34-L99)。
  - 💡 **定向修复**：在 §4.3 与 §7.2 定义 `desktop.quota-settings` 的 additive v1 字段（`statusline_clients`、`statusline_restores`，同时保留旧单端字段兼容 Claude），明确禁止 Swift 直读 Antigravity `settings.json`，并指明控制面接入 `quota-refresh.lock` 与 `quota.Settings` 扩展。
  - **处置**：`-> open`

- **ARCH-R1-F8** `[P2]` [architecture.md:307-313](../architecture.md#L307-L313) — **WidgetKit `WidgetDomain.swift` / `WidgetTimeline.swift` 既有逻辑与双槽位、失效槽保留、失效后新登录及未知百分比规则直接冲突**
  - **行为风险**：现行 `presentedQuotaClients` 会丢弃失效端与无窗端，`quotaLogin` 禁止失效后展示新登录，`AgentDeckWidgetEntry` 仅有单 `client`，且 `quotaScopeClient`/`quotaNeedsAttribution`/`quotaWindows`/`isShared`/`QuotaTone` 多处硬编码双端和非空 `Double`。
  - **证据**：[WidgetDomain.swift:284-427](../../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift#L284-L427)（及 `689-700`）、[WidgetTimeline.swift:163-189](../../../../../apps/macos/AgentDeckWidget/WidgetTimeline.swift#L163-L189)、[DesktopWire.swift:2144-2150](../../../../../apps/macos/AgentDeckShared/DesktopWire.swift#L2144-L2150)。
  - 💡 **定向修复**：在 §7.3 显式列出上述 5 处 Swift 改造契约（双槽 Entry/Timeline、保留槽位态的 `presentedQuotaClients`、放宽 `quotaLogin`/`shownSignInDeadline`、Large 双块 `"Selected clients"` 标头、`quotaNeedsAttribution`/`QuotaTone(Double?)`/显式共享窗与 `Double?` 选窗求解）。
  - **处置**：`-> open`

- **ARCH-R1-F9** `[P2]` [architecture.md:194-205](../architecture.md#L194-L205) — **采样估值中点观测与区间观测的 `ValuationEndpoint` 语义及异步 `pending_finish` 落定结算复核条件未完全闭合**
  - **行为风险**：`valuation.go` 从 `ProbeStartedAt`/`ProbeCompletedAt` 派生端点时间且 `fetched()` 硬编码匹配 `SourceClaudeLocalCache`（1ms 精度），笼统按 `observed_at` 描述会破坏区间覆盖判定；同时异步 `pending_finish` 落定缺 `lastCallAt.Before(endpointStart)` 复核条件。
  - **证据**：[valuation.go:194-510](../../../../../internal/quota/valuation.go#L194-L510)、[sample.go:230-555](../../../../../internal/quota/sample.go#L230-L555)、[internal/usage/quota_sample.go:27-55](../../../../../internal/usage/quota_sample.go#L27-L55)。
  - 💡 **定向修复**：在 §5.2–§5.3 精确区分 `SourceAntigravityStatusLine`（精确点观测，独立于 Claude 1ms `fetchPrecision`）与 `SourceAntigravityQuota`（区间观测）；明确 `validSample`/`digestsCompare`/`accountMissing` 规则；明确 `pending_finish` 落定事务内复核 `QuotaSampleUsagePending == false` 且 `lastCallAt.Before(endpointStart)`。
  - **处置**：`-> open`

#### ⚪ 轻微问题

- **ARCH-R1-F10** `[P3]` [architecture.md:147-149](../architecture.md#L147-L149) — **StatusLine 捕获的 200ms 共享预算与现行 `opts.openStore` 创建库及 `writeImmediate` 清理双倍预算不自洽**
  - **行为风险**：`quota_capture.go:79` 调用 `store.Open` 会在状态目录被删除后新建库，`identity_write.go:48` 在 `defer` 清理追加完整 200ms 超时（最坏 400ms），与 §4.3 承诺的单段 200ms 预算及不建库冲突。
  - **证据**：[quota_capture.go:77-100](../../../../../cmd/agentdeck/quota_capture.go#L77-L100)、[store.go:364-396](../../../../../internal/store/store.go#L364-L396)、[identity_write.go:25-58](../../../../../internal/quota/identity_write.go#L25-L58)。
  - 💡 **定向修复**：在 §4.3 明确被动捕获路径改用 `store.OpenExisting`，并收紧 `writeImmediate` 清理超时不超出剩余总预算（预算耗尽直接 `driver.ErrBadConn` 丢弃连接）。
  - **处置**：`-> open`

#### 🟢 优点

- 47 处仓库路径引用全部真实存在，无虚构包名；准确承接 Epoch 7 两项决策及全部 39 项 UX 对账，并对未经实测的 `agy` 1.5.21 字段坚持零猜测降级与 G1–G4 绑定。
- 精准识别既有基线缺陷（`managed_command.go:73` 漏 `--format json`、`session_show_text.go:509` 强转大写）与 Serving Core Schema 40 协同重建要求。
- 三原生根隔离、SQLite WAL 禁 `immutable=1`、白名单环境构造与独立 HMAC 域分隔边界严密。

#### 📝 总结

- **Reviewed state**: `HEAD=51608645a9ffdf7f8e98415fa92a95d0c5447af0`, `docs/topics/antigravity-support/architecture.md` blob `f4fa039d333fbc1b464fdf6fb8d642e73810d8d4`, `docs/topics/antigravity-support/tasks.md` blob `bab8926ec01e037873943060dc1049cd202ec1f2`, CEv1 content SHA-256 `665163e5eec8a56bc75f41b8d3d46811473d4158a2c5f630cc210c0d02833a13`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立评审（`antigravity` / `gemini-4-neon-xhigh`，Round 1）；主控线程核验后落盘。Target Class: `Design or Contract`，覆盖 [architecture.md](../architecture.md) 与基线 Go/Swift/SQLite Schema 39 源码。
- **Evidence**: `make check-whitespace`、`git diff --check`、`bash scripts/check-topic-docs.sh antigravity-support`、`python3 scripts/check-docs.py` 全部退出码 `0`；0 处 `TBD`、47/47 路径有效；逐一核对 Go/Swift/SQLite 真实源码定位 10 项接口冲突。
- **裁决说明**：存在 5 项 P1、4 项 P2、1 项 P3 源码接口冲突，依零延期规则裁决为 `FAIL`，交 `codex / gpt-6.2-sol @ max + priority` 逐项定点修复后进入 Round 2 复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 2 — 2026-12-01

### 📋 复评报告：antigravity-support / architecture.md（Round 2）

📊 综合评分: 96/100

✅ 结论: PASS

#### Round 1 问题逐项复核（`ARCH-R1-F1`–`ARCH-R1-F10`）

| 编号 | 级别 | 复核结论 | 修复落点与独立核验证据 |
| --- | --- | --- | --- |
| **ARCH-R1-F1** | `P1` | **closed** | [architecture.md:171-180](../architecture.md#L171-L180)、[architecture.md:351](../architecture.md#L351)、[architecture.md:406](../architecture.md#L406)：四级刷新优先级（`localOnly` / `periodic` / `legacyManual` / `explicitManual`）与互斥三标志覆盖 `.providerSwitch`、`⌘R` 与非按钮旧 `manual` 入口，`merged` 禁升格，`StableRefreshNSButton` 移除 `keyEquivalent = "r"`。 |
| **ARCH-R1-F2** | `P1` | **closed** | [architecture.md:149](../architecture.md#L149)、[architecture.md:165](../architecture.md#L165)、[architecture.md:337-343](../architecture.md#L337-L343)：显式声明 Antigravity 4 个物理守卫对象，锁内初始化与崩溃后 `.epoch` 校准，捕获路径绝不无锁 `prepare()`；`data.state_root_ids` 与 `QuotaAlertNotifier`/`alerts.go` 按端独立校验并跳过 `disabled=1`/`used_percent_known=0`/`resets_at=''`。 |
| **ARCH-R1-F3** | `P1` | **closed** | [architecture.md:60](../architecture.md#L60)、[architecture.md:98](../architecture.md#L98)、[architecture.md:248](../architecture.md#L248)、[architecture.md:434](../architecture.md#L434)：`backup.go` `validateOriginState` 与 `sessionorigin/selection.go` 扩展至三端白名单，§9 增设 L3 往返测试。 |
| **ARCH-R1-F4** | `P1` | **closed** | [architecture.md:260-314](../architecture.md#L260-L314)、[architecture.md:217](../architecture.md#L217)：Schema 40 DDL 经 `sqlite3 :memory:` 复验通过；未知 `resets_at` 存 `''` 双向映射零值/`null`+`not_reported`；`used_percent_known=0` 不污染 `ApplyObservation`；`disabled` 墓碑 + `retainPrunedResets` 抗迟到复活并保留中途重置；`registered_boot` 允许 `''` 按 fail-closed 规则处理。 |
| **ARCH-R1-F5** | `P1` | **closed** | [architecture.md:94](../architecture.md#L94)、[architecture.md:328](../architecture.md#L328)、[architecture.md:333-335](../architecture.md#L333-L335)：拆出独立 `AppGroupQuotaWindow` 彻底排除 `remaining_amount`/原始 pool/precision/Credits 并单向传递 `shared`；`DesktopQuotaReasonV1` 升为 `QuotaWireToken` 并补齐客户端/来源枚举与 `health-vocabulary.json`。 |
| **ARCH-R1-F6** | `P2` | **closed** | [architecture.md:68](../architecture.md#L68)、[architecture.md:434](../architecture.md#L434)：ChatGPT 政策限定 `event.Client == "codex"`，Antigravity 未证池留空并归入 `pool_unresolved`。 |
| **ARCH-R1-F7** | `P2` | **closed** | [architecture.md:149-161](../architecture.md#L149-L161)、[architecture.md:353](../architecture.md#L353)：定义 `desktop.quota-settings` additive `statusline_clients`/`statusline_restores` 兼容旧字段，禁止 Swift 直读 Antigravity `settings.json`，控制面接 `quota-refresh.lock` 并扩展 `quota.Settings`。 |
| **ARCH-R1-F8** | `P2` | **closed** | [architecture.md:361-371](../architecture.md#L361-L371)：逐项补齐 WidgetKit 5 处改造（双槽 Entry/Timeline、保留槽位态的 `presentedQuotaClients` + `selected_clients`、失效后 Large 新登录与 deadline、Large 双块 `"Selected clients"` 标头、`quotaNeedsAttribution`/`QuotaTone(Double?)`/`Double?` + `shared` 选窗）。 |
| **ARCH-R1-F9** | `P2` | **closed** | [architecture.md:221-235](../architecture.md#L221-L235)：区分 `SourceAntigravityStatusLine` 精确点观测与 `SourceAntigravityQuota` 闭区间观测，补齐 `ordersCall`/`validSample`/`digestsCompare`/`accountMissing` 及 `pending_finish` 同事务 `QuotaSampleUsagePending == false` 且 `lastCallAt.Before(endpointStart)` 复核。 |
| **ARCH-R1-F10** | `P3` | **closed** | [architecture.md:163-167](../architecture.md#L163-L167)、[architecture.md:436](../architecture.md#L436)：被动捕获改用 `store.OpenExisting`，`writeImmediate` 写入/清理共用同一 200ms 截止时间、超时立即标记 `driver.ErrBadConn` 丢弃连接。 |

#### 🟢 复核结论（含实现阶段衔接提示）

- Round 1 全部 10 项发现均已闭环，无新增缺陷。
- **Stage 6/7 实现衔接提示（非阻塞）**：(1) Desktop v1 `SubscriptionWindow` / `DesktopSubscriptionWindowV1` 同步携带 additive `shared` 布尔字段供 Swift 单向投影至 `AppGroupQuotaWindow`；(2) [QuotaAlertNotifier.swift:180-186](../../../../../apps/macos/AgentDeckApp/QuotaAlertNotifier.swift#L180-L186) 显式映射 `"antigravity" -> "Antigravity"`；(3) 同步更新 [backup_test.go:1197-1208](../../../../../internal/backup/backup_test.go#L1197-L1208) 旧导出断言。

#### 📝 总结

- **Reviewed state**: `HEAD=51608645a9ffdf7f8e98415fa92a95d0c5447af0`, `docs/topics/antigravity-support/architecture.md` blob `f27dc581cca8eee6fe7cc08d13baf9271dacaa5e`, `docs/topics/antigravity-support/tasks.md` blob `bab8926ec01e037873943060dc1049cd202ec1f2`, CEv1 content SHA-256 `33213b79e2e4ab4fb407c63f00e032f118899c187dc44a41ae0762b373850ea4`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Round 2）；主控线程核验并完成 CEv1 门禁后落盘。Target Class: `Design or Contract`，覆盖 [architecture.md](../architecture.md) 与 Schema 40 DDL 内存复验。
- **Evidence**: `make check-whitespace`、`git diff --check`、`bash scripts/check-topic-docs.sh antigravity-support`、`python3 scripts/check-docs.py` 全退出码 `0`；79/79 仓库链接有效、0 处 `TBD`；`sqlite3 :memory:` 实测 7 条 `ALTER TABLE`、`quota_antigravity_samples` 建表、约束与删除触发器全部通过。
- **裁决说明**：裁决为 `PASS`，CEv1 门禁 `3/3 VERIFIED`，可进入 Wave D3（`tasks.md` 实施任务分解）。
- **Completion gate**: `VERIFIED`

## Round 3 — 2026-12-03

### 官方 usage 修订独立评审

✅ 结论: FAIL

- 证据门禁：FAILED

Codex Sol `high` 冷评审读取当前专题修订。协调侧核对文档 blob `8e8deaf4d3959850c5455a893e5f0463ccc45317`、原型清单（适用时）及 43 路径修订摘要 `a840dc3a2633d2896de8c95adfa4d185c9465e4dba03ccba7f4d28e59785670f`。本轮引用和发现绑定此内容状态。原评审历史继续保留。

- **AGYU-ARCH-R3-F1 · 瞬时未知能力没有到期恢复。** 稳定文件上的 unknown 缓存既不是缺失也不是失效，退避到期后仍会一直命中。区分暂时 unknown 和已确认 unsupported，明确到期可恢复。
- **AGYU-ARCH-R3-F2 · 共享周期入口契约冲突。** §4.1 把启动和 30 秒检查限定为本地，§4.4 允许这些入口走到期判断。当前 Swift 的普通完整刷新使用相同 periodic 优先级，两个条款会产生不同的子进程行为。

修订后的这部分契约需要重新独立评审。

## Round 4 — 2026-12-03

### 官方 usage 修订定向复评

✅ 结论: FAIL

- 证据门禁：FAILED

Codex GPT-6.2 Astra `high` 独立复评，重算 43 路径摘要 `fc290ab1a25a0c0aaa77e0db611ddc40889f2d6ea2f99306bdfbb70be4520820`，与派发候选一致。本文档 blob 为 `7d4d6ff73de1e650cabe64794f458c78bce5d3cf`。复用已有文档结构和差异检查，实查原型清单。

- **AGYU-ARCH-R3-F1、AGYU-ARCH-R3-F2 已关闭。** 稳定二进制的临时 unknown 到期重探、unsupported 缓存和共享周期入口均已闭合。

- **AGYU-ARCH-R4-F1 · 登记形状的执行门禁。** §4.4 人工分支只写 capability=usage 即执行，尚未与 §4.5–4.6 的响应形状执行门禁对齐。

对应条款修订后定向复评。

## Round 5 — 2026-12-03

### 响应形状执行门禁复评

✅ 结论: PASS

- 证据门禁：VERIFIED

Claude Code Opus 5.5 `medium` 独立核对 HEAD 和各文档 SHA-256，沿用本候选的 L0 检查。**AGYU-ARCH-R4-F1 已关闭。** 版本识别与额度命令准入分开，确认缺少对应形状时执行零次。实际返回结构不匹配才记录 `parse_failed`。

当前文档 blob 为 `fca93bcffc816ddc4d75fb38dcdcf30d193db449`，CEv1 三项必需证据均适用。
