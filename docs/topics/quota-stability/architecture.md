---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# 额度状态、账号证据与发布

本设计执行 [D1–D3 已批准规则](requirements.md#已批准的产品规则)。额度读事务和现有生产者的代际防线继续作为权威。菜单栏与 Widget 消费同一规则，CLI 继续使用现有投影。

## 基线诊断

基线 `24b081e1ee789595abe661b077a5c3151a28bf27`，macOS。隔离运行使用临时 HOME 和 SQLite、仓库合成夹具或注入替身。原单中的生产时间来自 Beads，未在本轮访问本机客户端。定向日志保留在用户本机 `~/.local/state/agentdeck-controller/v0.11.0/quota-stability/`，不含账号信息或原始响应。这里记录断言及结果，供离开工作树后查阅。

### I1 Claude

| 场景 | 结论与层级 |
| --- | --- |
| 冷启动与已有缓存 | 已复现 Go 冷启未读状态。存储可以同时持有早期成功和后一笔失败，冷暖 App 对同一版本的安装另有判据。Desktop 的 `BuildSubscription` 用已入库窗口，独立 CLI 入口另经 `BuildQuotaCommandSubscription` 在读事务内调用 `ReadClaudeLocalProjection`。没有比较证明时，CLI 不把存储窗口合并到文件身份上。 |
| 成功后解析失败再恢复 | 已复现 Go 投影。后一笔 `parse_failed` 返回零窗、保留失败时刻；早期或同刻状态行和本地窗口不能覆盖失败，严格晚于失败的合格本地缓存可恢复窗口/归属。代码可证失败写不删窗口，含两条共享额度行的 `ParseClaudeProse` 是原子解析，`runGuardedClaude` 优先尝试前移的本地缓存，接着才用文本。曾报告 `missing_line` 的真实文本未取得，不能认定进度段或任何特定布局是根因。 |
| 身份过期 | 已复现 Go 身份到 `observed_at + 2 × interval` 为 current，后一瞬成为 last_read。新尝试失败另记 unknown。代码可证过期撤下确认资格，窗口去留另外取决于失败、代际和门禁。 |
| 切号、注销与迟到 | 合成验证包含失效原因、旧轮提交丢弃、不同文件账号不可替上一代主动探测确认。代码可证正向比较到不同 subscription 基线、已证注销、非订阅或有效密钥变更推进代际和失效，清除旧窗口，保护已封闭的捕获入口。旧轮失败、成功及旧 boot/mono 捕获均不能作为新代恢复。历史上是否有实际切号、注销或迟到重放，未定位。 |

对应路径为 [刷新与门禁](../../../internal/quota/refresh_schedule.go)、[Claude 解析](../../../internal/quota/claude.go)、[身份推进](../../../internal/quota/identity_transition.go)、[成功、失败与捕获写入](../../../internal/quota/identity_reconfirmation.go)、[CLI 文件叠加](../../../internal/quota/claude_local_projection.go)、[桌面失败判定](../../../internal/desktop/subscription.go)。隔离测试为 `TestBuildSubscriptionFailureStates`、`TestClaudeLocalWindowSupersedesFailureInProjectionAndAlerts`、`TestSubscriptionProjectionExpiryAndFailure`、`TestCommitClaudeLocalModesAndCycleOrdering`、`TestClaudeLocalUsageSuccessDoesNotConfirmDifferentFileAccount`，均通过。历史异常、窗口数波动和双端分歧是否同因仍未定位。

### I2 Antigravity

| 场景 | 结论与层级 |
| --- | --- |
| 冷启动与已有缓存 | 已复现 Go 投影从已选无窗进入有窗，未知百分比和实际零值独立编码。原生个人路线以本地配置确认读取资格。窗口来自已提交的 StatusLine 或主动作业。无账号的新读数可以有窗口，但不能从旧身份借用证据。 |
| 成功后解析失败再恢复 | 已复现调度及存储层的普通失败。合成主动成功四窗，`parse_failed` 保留四个同代旧窗及原观察时刻，之后的成功可更新。代码可证桌面普通失败带失败码继续投影同代窗口，路线与密钥条件另有提前返回。 |
| 身份过期 | 本轮用生产调度器、注入的合成探测响应和实际 `BuildSubscription` 复现。基准与身份截止点为 4 窗、current/confirmed；截止后 1 ns 仍为 4 窗、last_read/unconfirmed，读数未 stale，三个投影都带排序键。旧 StatusLine 身份与不含账号的主动响应可解释原单的归属状态，真实窗口消失仍未定位。 |
| 切号、注销与迟到 | 已复现合成账号轮换、注销及迟到结果淘汰。主动票据绑定当前路线、设置、密钥和账号代，重验迟到的成功与失败。已证切号、注销和密钥重置清除旧代窗口。既有用例包含路线变化、设置 ABA、人工恢复及新身份帧。实际原单发生切号、注销或整区清窗的时序未定位。 |

对应路径为 [主动票据与提交](../../../internal/quota/antigravity_refresh.go)、[采集与失效](../../../internal/quota/antigravity_capture.go)、[桌面投影](../../../internal/desktop/subscription_antigravity.go)、[公共归属](../../../internal/desktop/subscription_identity.go)。`TestAntigravitySubscriptionSelectedClientsAndNullableWindows`、`TestAntigravityRefreshSharedDeadlineCreditsEvidenceAndWindowAge`、`TestAntigravityRefreshRejectsLateSettingsAndRouteChanges`、`TestAntigravityRefreshSignedOutAndNewAccountDoNotCarryOldWindows`、`TestAntigravityScheduledUsageHonorsStatusLineFreshnessAndDropsLateAccount`、`TestAntigravityScheduledUsageAuthPausesUntilExplicitRecovery` 均通过。原单的真实数值交替和双端同步消失仍未定位。

### 整区与双端共用反例

- `buildSubscription` 在只读事务中取得设置、身份和窗口。设置、时间戳或客户端记录读失败会返回 `available=false`。缺 boot stamp 时可读取内容却没有投影排序键。Antigravity 路线/密钥的部分暂态也会令全区排序键为空。本轮 `TestAntigravityProofServingReprojectsSubscription` 复现已提交非法设置使整个额度区不可用，其他域不变。历史合成实验中普通 WAL 写者持有未提交事务时，读者仍能看到已提交数据。两项证据均未定位实际原单的整区掉线。 [Go 投影](../../../internal/desktop/subscription.go) · [服务快照](../../../internal/desktop/serving_cache.go)
- Swift `installSubscription` 按 core epoch、revision、boot/mono 接受候选。无键候选在暖态可能被已验证、有键的旧投影挡下，冷态可接收。相同 revision 下，新旧 boot 不可直接比较。Standalone 发布先安装菜单栏数据，再准备 Widget，错误和竞态可使两端暂时不同。App Group 发布器按本地单调 generation 提交字节，二次重验后按实际语义请求 WidgetKit reload。extension 另从 App Group 读字节，以时间线管理登录撤下。这些时序路径均需独立记录，文件写入成功与实际已绘制时间线分开验收。 [协调器](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift) · [Widget 发布](../../../apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift) · [时间线](../../../apps/macos/AgentDeckWidget/WidgetTimeline.swift)

## 每窗证据、时间与部分恢复

### 写入与读数资格（F3、F6）

保持生产者原有账号、密钥、当前路线、代际及开始轮次重验。候选结果必须来自当前状态根、当前客户端和代际。切号、注销、非订阅、比较密钥重置和状态根替换撤回前代窗口、标识、套餐和 Credits。读数、身份、失败、重置和百分比均为独立事实。

| 入库窗证据 | 判定与期限 |
| --- | --- |
| `direct` 本窗直接匹配 | 仅由本窗源帧的已准入账号值或 Claude 本地缓存的可比账号证明，且与提交时基线、密钥及代匹配。存证来源、观察版本及比较基线的代内引用。呈现归属还要求当前可比身份与该证明相同，并受该身份证明的 `current_until` 限制。已到时限或被撤销的显示版本须有更晚的合格窗口才能恢复。 |
| `inherited` 本窗无账号，继承当时有效证明 | 仅限官方 Antigravity usage 及没有可比邮箱的 Antigravity StatusLine。写入时须有同代同路线、仍 current 的已识别身份，窗口观察时刻位于证明起止内，且无签出恢复。将证明截止随窗保存，呈现时与当前身份证明截止取较早。后续无账号帧无法续证。 |
| `anonymous` 本帧无可用账号证据 | 合格且较新时可按本端规则显示为未确认，禁止借登录、套餐或 Credits 归属，失败时没有宽限资格。达到自身软期限即撤数。 |
| `legacy_unknown` 历史行缺证据来源 | `account_evidence=1` 单独不能区分两类来源。升级时不据旧位推定归属，也不把含旧归属的历史行改标匿名并重新展示。T7 两端等待新的合格窗口，其他端沿用现有读法。 |

Antigravity 在 `applyAntigravityFrame` 与 `applyAntigravityProbe` 形成证据分类。现有 `carriesProvenAccount` 仅检查代内密钥与基线，旧位仍可服务既有 CLI、采样和 Credits。新增仅供 T7 呈现的证据，在同一 quota 窗口写事务中使用可空私有字段保存证据种类、绑定引用、观察键与截止，按同一窗口写入排序接受、覆盖和清理，旧库缺字段降级。可用时复用 `context_generation` 与 `cycle_seq`，代内引用留在私有库，不变成账号标识字段。Schema 变更由版本迁移所有者串行整合。 [捕获继承位](../../../internal/quota/antigravity_capture.go#L289-L323) · [主动继承位](../../../internal/quota/antigravity_refresh.go#L569-L580)

| 来源 | T7 每窗准入 |
| --- | --- |
| Claude 本地缓存 | 本窗缓存与文件账号、当前已提交基线三者可比且相同，并满足 [代内文件版本准入](#claude-比较记录与展示隔离) 后为 `direct`。明确不符按撤回处理。文件未入库的预览无持久留存资格。 |
| Claude StatusLine | 捕获时本帧比较匹配才是 `direct`。可比不符丢弃。缺比较值的合格帧保持 `anonymous`，即便另一来源当时有 current 身份。 |
| Claude `/usage` 文本 | 现行提交为 `account_evidence=0`，保持 `anonymous`。同轮 `auth status` 或捕获门禁重开可确认代际，不能确认文本窗、借套餐或给失败旧值宽限。文件窗口替代文本时，仍按同一文件版本准入及账号规则判断。 |
| Antigravity StatusLine / 官方 usage / 获准旧版额度 | 有本帧可比证明并匹配则为 `direct`。官方 usage 和无可比邮箱的 StatusLine 在上述条件下可 `inherited`。其他合格无证读取为 `anonymous`，包括证明到期后新窗、签出后无证人工读取和无可比账号的旧版额度。Credits 与样本继续要求其自己的证明。 |
| 旧库缺来源证据 | `legacy_unknown`。不会从旧证据位补推任何客户端的归属。 |

这些规则对每个窗和整卡的账号确认均生效。按来源分别验证 Claude 的有／无比较 StatusLine、文本及账户匹配文件，和 AGY 的过期前后无邮箱响应。 [Claude 窗口写入](../../../internal/quota/identity_reconfirmation.go#L31-L35) · [Claude 捕获比较](../../../internal/quota/identity_reconfirmation.go#L199-L212) · [现行归属规则](../../specs/cli-design.md#subscription-quota)

Claude `/usage` 文本在两条共享额度行都成功时才能产生该轮结果。本地缓存和 StatusLine 可以只提报一个窗口。记录该次失败的排序和 `failure_observed_at`，仅严格更新且准入的获胜窗独立恢复 current。若五小时窗更新、周窗未变，前者显示新数，周窗和各模型窗各按其自身证据及截止显示 retained、expired 或撤数。失败时没有看到完整共享窗基线时，已有当前新窗仍可显示，旧窗没有宽限资格。只有两条共享窗都更新且可判定、其余仍列出的窗已更新或按有效来源规则明确移除后，才清除整卡的部分恢复提示。模型窗仍在基线、但缺新资料或已到期时保留对应缺失原因；从未存在的可选模型窗不阻碍恢复。解析失败响应从不供数，较早、同刻、失败时刻未知或另一代的窗不能盖掉失败。 [文件的局部窗口](../../../internal/quota/claude_local_commit.go#L18-L69) · [旧整卡覆盖判定](../../../internal/quota/model.go#L85-L98)

### D1 与 D3 时钟（F4）

- 每窗以获胜 observation 标识绑定客户端、窗键、当前库代／账号代、来源、观测时间和写入版本。只有通过来源与隔离准入的窗口才计算读龄。开始接收时同时取墙钟和同 boot 的单调锚；对墙钟来源，只按源时间与接收时间的差额分配剩余读龄并固定单调截止。源时间在未来或无法验真时拒绝留存。墙钟差不换算为采集起点，也不能证明跨过隔离边界。时长、读取间隔和重置在该观察版本固定，设置变化只允许缩短期限；失败时刻不替代观测时刻。
- 读数软期限为各窗观察时刻 + `AllowedAge = max(窗时长/10, 2 × 该窗配置间隔)`，未知时长用两倍间隔。失败留存的硬期限取观察时刻 + `min(AllowedAge + 一个配置间隔, 60 分钟)`、已报告的重置时刻、可用账号证明截止三者最早。首次进入留存绑定这一硬期限与本窗 observation，随后只减不增。展示按 `now >= soft` 标过期，`now >= hard` 撤数字。硬期先到时直接撤数并标明过期或失效。普通当前成功继续按准入与年龄规则，失去相关证明就撤下其归属数字，不补造未确认读数。
- 首次留存时用失败前独立轮已提交的、仍匹配的当前身份作为 direct 窗的身份证明，且不得晚于已给该 observation 的任一留存截止；inherited 额外受入库时绑定的期限约束。在失败窗口写事务中绑定获胜观察键并持久化此上限与失败前的证明版本。读投影、App 重启及重复发布只读取并缩短该上限。若同一 Claude 周期先提交身份再失败，以该轮开始时冻结的证明版本和期限作上限，让新身份提交不延期。没有可证明的前置记录或历史失败缺该上限，直接撤数。保留后的重复失败、局部恢复、同账号身份重读和其他端更新都不能延期。
- **健康态**沿用各窗正常的读龄、重置与身份证明期限。现有 30 秒额度检查通过本地资格与投影复核后，即使读数相同也提交按端 `verified_at`。新证明绑定当前根与代、读取开关及已允许的发布号，要求本轮受理且无失败或待撤回。纯本地核验不触发客户端命令、不刷新观察时刻；另一端更新、仅续身份或重打旧包不能代办。纯续证不取授权独占锁、不换快照、不发 `reloadTimelines`，沿用 [收据写入约定](#合并与独立撤回收据f1f5)。健康且未过原窗口期限的 5／15／30 分钟周期跨第十分钟仍可显示。
- **降级态**在已知同代失败发生时立即进入。若 App 无法传达状态转移，Widget 以健康证明逾 5 分钟、与仍可读的原发布号匹配时进入降级。新 entry 的保留截止取 `first_degraded_at + min(2 × 该窗配置间隔, 10 分钟)`、`last_verified_at + 10 分钟`、D1 读数上限和归属证明截止中的最早者。静默失联时用末次健康证明的时刻保守锚定，不能等首次 Widget 重读才开始计时。失败、重读、重启与其他端的新值不得推进本次降级截止。同代后续投影校验恢复，仅可对仍合格、未经过终止截止且未撤销的观察恢复健康证明；该观察进入新失败时沿用已发的同窗降级终点，只有实际新观测才能建立新的留存期限。已证切号、注销或整区不可读立即撤回，禁止使用降级许可。
- App 与 Widget 比较 boot 与持续单调日期，墙钟或单调截止先到即撤。以持久的 `lastSeenWall + elapsed` 检查最多 2 秒采集差，超差回拨、时间锚缺失或换 boot 拒读 T7。App 同 boot 重启复用已写期限和撤回状态，系统重启不接受旧 boot 许可。只有合法的新证明及观测能恢复。健康 entry 的预定撤数根据正常窗口或身份证明期限，降级 entry 按其固定截止安排不带数值的后继。下一次生成 entry 重新验证状态，WidgetKit 可能延迟交付。旧 T7 文件缺信号或时钟字段时暂不恢复该端。Codex 旧文件和读取路径照旧。

时间判据按用途核对。跨隔离边界的所有判定均先于期限和显示计算。

| 判据 | 同刻、时钟调整及重启 |
| --- | --- |
| 采集准入 | StatusLine 使用 stdin 前取得的原生 boot/mono，须同 boot 且严格大于新开门戳。同刻、旧 boot 或无戳拒绝。主动结果须由隔离提交后、已绑定后继代的实际调用产生，仍重验代及周期。回拨和前跳均不改变这些顺序。 |
| 文件缓存准入 | 先验证该代的已提交基线标识，再读文件并观察内容版本变化。相同标识拒绝。回拨、前跳、重启和重发均不改变同一标识的判定；跨 boot 不比较单调数值。 |
| 提交、合并及同代挑窗 | 根、epoch、generation、请求和提交版本先行。同版 tie-break 仅比较同 boot 的真实 mono；跨 boot 重验版本。现有同代来源优先级、失败与读数的时间比较只处理已准入窗口，不能让边界前的候选重新取得资格。 |
| 读龄、身份、重置、调度与降级截止 | 同刻到截止即过期。前跳可能提前过期，回拨不能延长既定单调截止；两秒差值检查只参与时钟可信性。系统重启后重验时间锚，不能用归零的 mono 复用旧许可。源墙钟仍用于读龄、重置和原节拍，不能证明新观测。 |

## 桌面额度传输与发布

### 只读桌面入口（F2）

新增内部 helper `agentdeck desktop quota-snapshot --format json`。沿用 Desktop wire 版本、已绑定状态根、请求 ID 和有限超时。它没有扫描、迁移、写入、抓取凭据或调用客户端的路径。用完整刷新与 serving overlay 共用的只读桌面构建器，产出兼容 v1 的 `presentation` 扩展，不再让新版 `fetchSubscription` 调用公开 `quota`。公开 CLI 仍使用现行 `BuildQuotaCommandSubscription`、文本、JSON 和退出行为。旧 helper 不识别内部命令时按“传输不支持”处理，T7 展示降级，其余额度和桌面数据继续使用已有兼容路径。

专项 Go 投影在同一已固定 SQLite 读事务中处理客户端设置、代际、Claude 窗口和来源。经官方路线及读取门禁后，使用安全 reader 从绑定 HOME 读取一次 `.claude.json` 限定字段，返回同账号、明确异号或不可判定的分类与库代。前两类可独立校验该文件的窗口。第三类仅可使用未被否决且仍合格的已存库代，不更新任何观测。当前只读投影对文件错误直接返回 nil，而投影随后使用已查出的库内窗口。库代只由写路径推进，因此“文件见 B → 文件不可读 → 同库代 A”是可达排序。 [文件返回 nil](../../../internal/quota/claude_local_projection.go#L22-L54) · [库窗口回退](../../../internal/desktop/subscription.go#L261-L297) · [代际写事务](../../../internal/quota/identity_transition.go#L111-L135)

完整刷新与独立刷新凡要执行文件比较，均先由 App 将本次预期的根实例、core epoch、Claude generation 和请求号写入 `pending`。helper 核对实际打开的库属于预期根，在固定的 SQLite 读事务内核对 epoch 与 generation，再用同一事务比较文件及读取基线和窗口。预期元组未知时只读元数据，不打开 Claude 文件。事务元组有分歧时返回带请求号的「未比较」及已验证的新元组，零 Claude 文件读取，也不返回可发布的 Claude 窗。「未比较」是终态，该请求随后不能进入比较。当前请求可在原有预算内持久化新元组和新请求号再比较。换事务或旧 helper 不支持这项预检时不得复用旧授权。

**R4 F2 的交错可达。** `--local-only` 可由独立刷新进程执行，在已有守卫下把新身份及新窗提交至 G+1。桌面 helper 随后才固定自己的读事务，仅对 App 请求排队无法约束这个写者。若 App 只记录 G、helper 却在 G+1 比较，崩溃会使持久记录漏掉实际被比较的 G+1。新前置条件使 G+1 上的比较只能在 `pending(G+1)` 已落盘后开始。 [独立刷新入口](../../../cmd/agentdeck/quota.go#L479-L508) · [身份提交守卫](../../../internal/quota/quota_delivery_guard.go#L119-L146) · [读事务入口](../../../internal/desktop/subscription.go#L163-L175)

### Claude 比较记录与展示隔离

**R5 F1 可达。** 交互会话可通过自己的 PATH 启动 Claude，即使桌面 helper 的 PATH 与两个固定回退目录都找不到它。本地配置超过 8 MiB 时，文件额度读取及捕获的可选账号比较均不可用。独立 StatusLine 仍可采集，满足既有读取、选端和同意时，初始开放门禁允许没有账号比较值的帧写入 G。App 退出会取消发出的请求。若残留使 G 不可见，按旧设计，这些持续供数的新帧也无法推进代，且之后的常规 `blocked` 门禁不会仅凭 StatusLine 重开。 [执行器准入](../../../internal/quota/claude_exec.go#L14-L57) · [配置及可选证据](../../../internal/quota/claude_local_config.go#L89-L106) · [独立捕获](../../../cmd/agentdeck/quota_capture.go#L118-L145) · [App 退出取消](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2981-L2989) · [捕获门禁](../../../internal/quota/identity_reconfirmation.go#L163-L215)

**R6 F1 可达。** Claude 可以单独关闭、再开启 StatusLine，同时保持额度读取和选端。控制入口保存同意，但不确认新代。若暂关同意时把原本开放的门禁写成真实 `blocked`，恢复同意并不能让无身份的新帧获准。 [独立控制入口](../../../cmd/agentdeck/quota_statusline_control.go#L288-L323) · [Claude 保存与回读](../../../cmd/agentdeck/quota_statusline_control.go#L388-L432) · [正常开门条件](../../../internal/quota/identity_reconfirmation.go#L163-L196)

**R6 F2 可达。** 文件缓存只提供 `fetchedAtMs`，清窗后旧行已无法参与新旧比较。NTP 等校正可小幅回拨墙钟而不回拨原生单调钟。用评审的注入时序，旧缓存实际 mono 为 900000 ms，隔离为 900300 ms，回拨 1 秒后由墙钟读龄反推却得到 901000 ms，仍在两秒容差内。该推算不能证明缓存跨过边界。 [缓存墙钟](../../../internal/quota/claude_local_commit.go#L16-L46) · [清除旧窗](../../../internal/quota/identity_transition.go#L198-L216) · [原生时钟](../../../internal/quota/refresh_stamp_darwin.go#L5-L14)

1. **比较只管理单次请求。** App 在受保护的每根私有目录独占 `quota-claude-veto-v1.json`，只保留 `settled` 或带根实例、epoch、generation 和请求号的 `pending`。首次启用／升级原子安装含 `settled` 的目录。每根至多一个待完成比较，事务必须匹配前节的持久绑定。仅本会话有证据表明请求未派发且入口已关闭、收到匹配的终态「未比较」，或收到完整同号／不可判定回复时，才可直接结清。不可判定只来自已读库事务并完成比较路径的明确分类。没有安全终态的记录，包括已判异、回复中断和崩溃残留，都保留同一个 `pending` 作为隔离输入，禁止被新请求覆盖。已初始化目录缺记录或记录不可信时拒读，以首个可信当前根代写入隔离输入后才能继续。持久化或回读失败维持拒读。之后只能凭同根同 epoch、受保护写入且已隔离的更高代结清；跨 epoch 先证明旧观察已隔离，否则重绑可信当前代。物理根更换独立验证，不清除旧根记录。
2. **受保护写者建立单调边界。** 有风险的 `pending` 立即停止展示其绑定代旧值，并沿用原撤回流程。下一次既有准入写周期把绑定的根、epoch 和 G 传到 Claude 守卫内，在事务中重验当前代与周期。匹配时原子推进 `context_generation`、清理旧窗及关联展示、告警和样本，并拒绝旧代晚到结果。这个隔离动作不要求先取得可比账号。保留需要拒绝错配的私有比较基线与原调度、退避，从当前已提交身份判断真实切号、注销及非订阅等既有门禁。没有绑定、错根、错 epoch、错代或写入失败均不以这条路径升代；已存在同根同 epoch 的受保护后继代，只回读并核验其隔离结果，不再次推进。 [既有隔离事务](../../../internal/quota/identity_transition.go#L198-L216)
3. **新展示统一查边界、来源和期限。** 核实受保护的后继代后才按以下来源判据准入。旧代结果、旧缓存与逾期窗不能回流。有可比身份的新窗仍走正常确认。

   **StatusLine。** 沿用 Claude `open/-1` 记住原门禁已合法开放且没有真实切号、签出、非订阅或换密钥阻断的匿名资格。隔离不因同意暂关抹掉资格，新代起初无开门戳。后继代的同意切换与清空旧戳同事务提交，开或关均不写新戳。捕获写事务重验同意、读取和选端。现有受保护周期在同意开启后重验根、代、开关、官方路线和身份阻断，再取当前 boot/mono 写入新戳。这条本地支路先于身份或用量不可用的早退；失败或跨 boot 可按原周期重试，零新增主动查询。只接受 stdin 前取得的同 boot 且严格晚于新戳的采集起点，可比错配仍拒绝。匿名窗保持未确认，不借旧登录、套餐或宽限。真实 `blocked` 保持原重确认门禁，仍须同轮证明与合格窗，随后换新戳，先前匿名窗的归属不升级。 [采集起点](../../../cmd/agentdeck/quota_capture.go#L71-L86) · [捕获校验](../../../internal/quota/identity_reconfirmation.go#L180-L212)

   同意切换与刷新周期持有同一状态根的 `quota-refresh.lock`。补戳必须在持锁期间完成重验、取戳和提交，防止同意切换插入。 [同意控制取锁](../../../cmd/agentdeck/quota_statusline_control.go#L57-L78) · [刷新周期持锁](../../../cmd/agentdeck/quota.go#L568-L594) · [锁文件定义](../../../internal/store/store.go#L1194-L1205) · [取戳与提交](../../../internal/quota/refresh_schedule.go#L315-L329)

   **文件缓存。** 私有 `quota_envelopes_v2` 的 Claude 代内基线为 NULL 时，该代按原规则准入。隔离推进代时同事务置 0，表示待登记。基线为 0 时，所有入口都拒绝该文件缓存成为额度证据，包括只读叠加、公开 CLI、菜单栏预览、被动提交及正常重确认。只读路径不登记。窗口时间、开门戳和代次不能识别未入库的原文件，因此基线须跨重启、结清和开门保留。

   持 `quota-refresh.lock` 的受保护写者第一次安全重读到完整、可比的额度缓存后，在登记事务内重验同根、同 epoch、当前代及基线仍为 0，才以其正值 `fetchedAtMs` 原样登记。该次只登记，不发布或确认这个缓存，也不覆盖其他写者已登记的正值。隔离后至首次采样出现的版本同样作为基线挡住。缺文件、无完整样本或落盘状态不明时继续等待。待登记不阻止合格的 StatusLine 匿名恢复。

   在已隔离的代中，只有基线为正值才进入版本比较。读者从同根、同 epoch、同代的已提交事务取得基线，再实际安全重读文件。观察到与固定基线不同的标识且现行来源、账号及期限均合格，才可作为本代版本。版本只比相等，不用数值大小、墙钟换算、`mtime` 或重发证明先后。与基线相同始终拦截，即使清窗、重启或重新确认；读入绑定已不是当前代也拦截。已接收版本的重复读取沿用原观测标识与截止。被动提交、`/usage` 后重读、只读叠加以及用文件窗口正常重确认共用这道检查。另一种来源是隔离提交后实际启动的获准 `/usage` 文本，只接纳起点和代均获证的结果。 [文件提交](../../../internal/quota/claude_local_commit.go#L88-L117) · [文本后重读](../../../internal/quota/refresh_schedule.go#L471-L500) · [只读叠加](../../../internal/quota/claude_local_projection.go#L73-L93)

   **已知限制。** 恢复备份，或另一个 Claude 进程写回含旧缓存的配置，可能让一个比基线更旧但标识不同的版本重新出现。尚未验证 Claude 是否这样写回额度缓存。该版本仍须通过缓存 `accountUuid`、文件 `oauthAccount` 与已提交账号基线的三方比对及现有来源规则。界面可能在原 `fetchedAtMs` 对应的 D1 读龄上限内显示同一账号的真实旧值，重读不会重新起算。 [缓存账号校验](../../../internal/quota/claude_local_config.go#L239-L241)

在 B 未入库时，菜单栏只可展示本轮文件独立证实的 B 读数或登录，沿用本地来源和关联未确认提示。已隔离的代中，文件预览同样遵守缓存基线。文件失读时该项撤下。尚未取得提交观察键和时钟锚时，Widget 该端只显示撤回或等待。公开 CLI 复用该文件准入检查，命令入口、输出形状、退出行为及只读权限维持现状。 [现有独立入口](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2161-L2165) · [公开 CLI](../../../cmd/agentdeck/quota.go#L61-L83)

| Desktop 返回 | 协调动作 |
| --- | --- |
| `snapshot` | 带同根事务版本、每端状态与时钟。比较服务 epoch、revision、同 boot mono 及操作开始次序。用窗口独立字段 `retained`、`stale_after`、`display_until`、`used_percent` 和端级 `display_state`、`failure_observed_at` 驱动 UI。 |
| `withdrawal` | 当前根、操作次序及受证影响端明确，即使原投影键为空，也可就该端撤回、拒绝旧的迟到结果。只读命令有根绑定而读状态库或公共设置失败时，返回当前全区 `unavailable`，不复用无法复核的 T7 数据，其他域照常。 |
| `transportFailure` | 启动失败、超时、解码失败、不支持与拒绝根绑定独立分类。已取消、过时或不可信结果不发布。请求记录统一按是否有可信终态处理，传输失败不提供未比较证明或身份事实。 |

### 合并与独立撤回收据（F1、F5）

- 现有合同回归单列。已证 Antigravity 密钥更换时，`subscriptionAntigravity` 返回零窗、`identity_key_reset` 并把全区排序键置空。暖态 `installSubscription` 可能因为已有键而拒绝，App Group 也可能继续给旧窗。为此给现行失效路径提供可信的按端撤回及新代次序，保留其他已验证端。该任务可单独验证现行行为，无需用到旧值宽限、新提示或新匿名分类。本例不能定位历史 I2。 [Go 撤回](../../../internal/desktop/subscription_antigravity.go#L44-L49) · [Swift 合并](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3476-L3495) · [现行契约](../../specs/cli-design.md#antigravity-quota)
- 新协议的 T7 Widget 读权限来自独立的 App Group 控制记录 `quota-visibility-v1.json`，采用现有安全路径白名单、最小模式与原子替换。记录含按端单调撤回序号、允许/拒绝态、允许时绑定的 `publication_id`、健康／降级时间锚及准入期限。只含不直接标识账号或状态路径的本地发布编号。读不到、格式不符、回退、存在拒绝、时钟不可信、允许编号不同或到期时，该 T7 端一律拒读。不能退回旧 quota section。旧扩展未知此协议，混装时新版生产者的旧格式槽不写 T7 旧值，其余域保持原规则。
- App 在已知失效时立即撤下菜单栏旧数据，同一协调步骤优先提交拒绝记录再尝试替换快照。写快照前重读当前状态根/epoch、各端代际或撤回证据及投影顺序，校验仍为当前操作，读时钟期限。暂存后、原子替换前在控制发布串行域内再验一次。继任确认时，先验证新快照的字节及 `publication_id`，再提交绑定它的新允许记录；缺该记录，即使有新快照也先拒读。仅当允许或拒绝记录可回读后，向 WidgetKit 请求刷新。准备中竞态导致旧稿写入时，撤回序号或 publication_id 不匹配仍拒读，旧操作没有权利写回允许记录。针对失效与恢复的控制记录和目标快照分别保留可检查结果。
- `WidgetSnapshotPublisher` actor 仍是 App Group 收据唯一写者。**纯续证**只原子替换同一文件的已允许记录，更新按端 `verified_at` 与配套时钟高水位，保留原授权、发布号、撤回序号与降级终止状态，全程不取得 Widget 授权独占锁。`verified_at` 取可信本地核验时刻，迟到写入不能推进时钟。从最后一次 await 到提交不让出 actor 执行权，替换前确认本次请求仍是受理的当前核验、权限和快照绑定未变化且无撤回或降级；缺当前记录或被后来结果替代即丢弃。快照身份或允许／拒绝状态有变化时，仍须取得独占授权锁；任务 5 从 `publishStandaloneQuota` 的同值健康分支及完整刷新接真实续证接口，既有失败重试继续走快照发布。 [同值提前返回](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3498-L3514) · [原子替换与持久化](../../../apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift#L606-L618)
- 收据读取从已验证的私有目录描述符以 `openat` 不跟随链接、非阻塞打开，在同一文件描述符上校验归属、私有普通文件、大小上限并读完整字节。末端共享锁仍覆盖授权校验。续证重命名前后读到的完整收据授权字段相同，允许读到仍有效的前一版。现有快照读取器以 `lstat` 对照后续 `open` 的 inode，用于收据会将合法的并发替换误报为不安全；仅收据采用打开后验证，不放宽现有快照读取。 [现有快照读取](../../../apps/macos/AgentDeckShared/AppGroupSnapshotBytes.swift#L386-L410) · [Widget 刷新策略](../../../apps/macos/AgentDeckWidget/WidgetTimeline.swift#L5-L16)

### Widget 授权与交付顺序（R2 F1）

现行 App 提交字节后调用 `reloadTimelines`，Widget extension 以独立进程组装 entry。macOS 26.4 SDK 的 `AppIntentTimelineProvider.snapshot` 与 `timeline` 都是 async 返回，`WidgetCenter.reloadTimelines(ofKind:)` 没有交付回执或取消在途返回的承诺。即使两次读到 A 的收据，extension 也可能在末次读取之后、返回前被挂起，而 App 已提交撤回。源码中没有跨进程共用的交付事务。 [发布及 reload](../../../apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift#L121-L146) · [WidgetKit provider](../../../apps/macos/AgentDeckWidget/WidgetTimeline.swift#L301-L317)

用 App Group 内不替换的专用锁文件对 T7 最终授权与撤回排序。仅授权变化的收据提交取独占锁，拒绝写入并回读成功时记为撤回线性点。Widget 在锁外准备候选，在 `snapshot` 与 `timeline` 共同的末端试取共享锁，持锁核对撤回序号、`publication_id` 及当前时钟，然后同步封装唯一可带数字的当前 entry 再释放。预制的未来 entry 只用于撤数。锁内不 await、调用 WidgetKit、等待其他锁或执行探测。授权变更持锁或验证失败时生成无该端旧值结果；单纯健康续证不会使共享锁忙。该锁独立于 T4 的探测标记和根锁。

**A8 按应用可控边界验收。** App 确认失效时立即撤下菜单栏旧值，停止为受影响代续写允许收据，并提交、回读撤回。通道可用时，回读须在确认失效后十分钟内成功，超过期限即失败；若更短的业务期限先到，旧值授权须已停止。撤回线性化后，Widget 进程每次收到请求都不得再封装受影响的旧值。无论撤回能否写入，降级期限到点及以后，新授权都不得带旧值。记录 App 检测、写入与回读、Widget 最终授权以及 provider 返回的单调时刻。

两个 provider 分别在**候选末读之后、最终共享锁前**暂停，提交撤回后恢复，必须得到零旧窗。另在同步封装完毕、解锁后、async 返回前暂停，再撤回并恢复。这一旧结果的封装发生在撤回前，即使返回发生在撤回后也符合该组预期；撤回后另发新请求，必须验证零旧窗。系统交付与重绘可能继续使用已封装或已交付的画面，WidgetKit 不提供确定回执或时长上界。实际可观察的滞留和无法观测的区间记录为发布限制，不计作应用在撤回后新封装。

| 故障与恢复 | 预期与 A8 判据 |
| --- | --- |
| **写快照失败，但拒绝记录已提交** | 从仍存在的 A 字节新建 entry，受影响端零窗、无 A 登录/套餐。验证确实留下 A 快照，并对照拒绝记录序号。失效范围为全区时两端额度均降级，其他域照常。 |
| **系统仍显示旧结果** | 先保持不重载观察，再请求新 entry。已授权后迟返与已交付画面分别记录；撤回后新封装才违反线性化判据。既有内容在系统下一次重绘前可能继续可见，重绘没有十分钟保证。 |
| **恢复成功** | 回读新快照并提交精确绑定的新允许收据后才显示新值。仅拒绝写失败但快照成功换稿时，旧允许号失配，拒读该端直到新收据成功。换稿前的残留按旧许可降级期限记录。反序、迟到 A 或同 ID 重试不能恢复旧代。 |
| **两写均失败，Widget 仍能读 A 的旧允许记录和快照** | App 立即清菜单栏、停续证、记录写失败并执行现有预算内的撤回重试。Widget 在无法获知撤回时可能在原期限前新封装 A，最长至末次可信校验后十分钟，并服从更短的读数或身份证明期限。测试到点及之后一律拒读，期限前出现 A 是注入故障的发布限制。若读不到控制记录则立即拒读。恢复可写后以实际写入回读为界，不得再新封装 A。 |

## 刷新权限及 T4、T5 交接（F7）

| 入口 | 本地读取 | Antigravity 版本 / 额度 / Credits |
| --- | --- | --- |
| 读取关闭，或未选、路线/守卫拒绝 | 每周期只做允许的设置及准入判断，不读或展示被禁用的窗口。 | 0 / 0 / 0。 |
| 周期，启动、唤醒、来源变化转入完整刷新、30 秒检查 | 按生产者周期先做一次门禁及本地重验，取已存行及年龄。需满足已选、个人路由、未签出、守卫、到期、退避结束、没有小于间隔的合格窗口。 | 未到期、忙或未准入为 0 / 0 / 0。到期且缓存缺失/失效，有能力形状和预算时最多一次 `--version`，缓存命中零次。至多一次官方 `usage --json`；无能力、未知、旧版零次。Credits、`-p` 及采样端点零次。 |
| 顶栏按钮或人员显式 `--manual` | 一次动作一个许可、一次本地重验；共享 50 秒预算，可对已签出的个人路线确认重新登录。已有查询则返回 busy。 | 条件版本检查 0 或 1。可查额度时，usage 能力执行一次 `usage --json`，已登记旧版可执行一次 `-p "/quota" --output-format json`，两者互斥，失败不回退。成功之后，有 Credits 登记且读数或当代同账号证明适用才允许一次 `-p "/credits" --output-format json`。当前生产无旧版及 Credits 登记，故两条 legacy 调用为零。 |
| ⌘R / Provider 切换 / 其他 `--legacy-manual`，或 `--local-only`、Watch、采样本地路径 | AGY 每次本地周期一次资格、已存窗口与年龄重验；独立读取投影为一次受控事务。Claude 和 Codex legacy 保持原手动策略。 | 0 / 0 / 0。来源事件可排入独立周期，权限仍来自该周期。 |

### Claude 调用计数（R2 F5）

固定预算充足、夹具可执行文件有效并已通过读取、选端、官方路线与守卫门禁。下表计数依次为 `初始本地 reader / 使用查询后的强制重读 / auth status / /usage`。本地计 reader 调用，不把命中元数据缓存算成再次打开文件。`auth status` 只允许官方 `claude auth status --json`，额度只允许原 `claude -p /usage`。执行到额度调用路径才有一次本地重读，包含该路径失败后回读。 [现行手册](../../specs/cli-manual.md#quota) · [初始读和身份回退](../../../internal/quota/refresh_schedule.go#L330-L367) · [额度调用及本地重读](../../../internal/quota/refresh_schedule.go#L434-L500)

| 入口与夹具 | 预期次数 |
| --- | --- |
| 禁用、门禁拒绝或 T4 已证 Claude 主动查询在途 | `0 / 0 / 0 / 0`，周期跳过、手动该端 busy，无等待后补探。本地任务持根锁不能单独判为忙，仍在预算内重验。 |
| 周期，本地可比、缓存新鲜且无重置补探，或额度退避未到 | `1 / 0 / 0 / 0`。 |
| 周期，本地可比并确认，缓存缺失／超有效间隔，尝试间隔已满且无退避，或达到获准重置补探窗口 | `1 / 1 / 0 / 1`。对照到期前与到期后、两轮无变化后的有效间隔、重置最小两分钟重试及十五分钟范围。 |
| 周期，文件不可用或账号不可比 | 初读一次，复用原 `fallbackDue` 与 envelope `due`。身份未到期且额度不应查询时为 `1 / 0 / 0 / 0`。仅身份到期为 `1 / 0 / 1 / 0`；仅额度到期为 `1 / 1 / 0 / 1`；两者到期为 `1 / 1 / 1 / 1`。切换或捕获门禁需要重验时按原判定，禁止用身份失败额外补探。 |
| 明确按钮 `--manual` 或 ⌘R、Provider 切换、普通 AppKit action 等 `--legacy-manual` | Claude 走相同的既有手动策略。可比且确认时 `1 / 1 / 0 / 1`，无可比资料且允许身份回退时 `1 / 1 / 1 / 1`。额度手动绕过间隔和额度退避，保留身份回退的独立门禁、预算及单飞。身份回退退避时不调用 auth；可比但无法确认且额度门禁拒绝时不得启动 usage。失败不重试。 |
| `.claude.json` 本地重验 `--local-only` 或内部只读投影 | 合格时 `1 / 0 / 0 / 0`。纯展示查读与调度分别记账，全程 0 外部命令。禁用时两者不读客户端文件。 |

T4 的已通过「刷新权限与发布」接管不可变动作 ID、关联端、周期／身份代、剩余 50 秒预算以及按物理根与客户端预检、实际探测范围内的查询标记。Claude 的身份与额度分别计数，调用归属同一合格动作；不得把同端在途的请求延到标记释放后补查。两个端独立，一个忙不得吞掉另一个合格动作。同类周期只共享结果。测试从隔离 helper 假客户端出口采集命令次数及动作 ID，Swift 模式替身补入口映射并校验本地持锁反例。T7 的只读复核与 Widget 授权锁不消耗探测权限。T5 沿用已通过的 420 pt、顶部 Provider 和右下 Health；普通 AppKit action 属旧手动，指针及 VoiceOver 按钮的现行权限仍以合成激活验证。按任务指定唯一写者整合共享文件。 [手册](../../specs/cli-manual.md#antigravity-额度) · [任务分工](tasks.md#共享文件顺序)
