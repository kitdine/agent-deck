---
status: historical
topic: antigravity-support
subject: agy-manual-refresh
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-manual-refresh

## Round 1 — 2026-12-02

### 独立评审结果

📊 综合评分 8/10

✅ 结论: FAIL

- **T5-R1-F1** `[P2]` -> open `ad-antigravity-support-t5`。在隔离 HOME 中，当前用户拥有固定候选 `~/.local/bin/agy`，权限为 `0601`，PATH 为空目录。内核拒绝该用户的执行权限查询，但 `FindAntigravityExecutable` 返回候选路径且无错误。路径校验只确认至少一类用户具有执行位。返回可信真实路径前，需通过当前有效身份的内核执行权限查询。整个探针仅查询权限。[固定候选](../../../../../internal/quota/antigravity_exec.go) · [批准任务](../tasks.md#5-agy-manual-refresh)

Codex `gpt-6.2-astra`、`high` 冷启动评审。Go 1.27.1 Darwin amd64、隔离 HOME 和状态目录的三包 Antigravity 定向检查退出 0，40 个顶层用例通过，零跳过。CLI JSON、失败可见性、非法 ACK 拒绝三项通过。独立权限探针退出 1，随后早停。其余契约尚待完整复评，G1/G4 属于操作者验收。

候选绑定签名 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、24 个产品路径和 SHA-256 `3a97577e6d7f72f16f744ba07371ec60e74fbdd96a9f58c6da427a747b3d646d`。

- **Completion gate**: `NOT_VERIFIED`。可执行文件查找阻断待修复，交付验证待独立复评后执行。

#### 下一步指令

修复：antigravity-support / agy-manual-refresh

## Round 2 — 2026-12-02

### 独立复评结果

📊 综合评分 8/10

✅ 结论: FAIL

- **T5-R1-F1** 已关闭。Darwin UID 501 固定候选在 `0700` 时返回真实路径，改成 `0601` 后被拒绝。执行标记确认查找阶段无进程启动。PATH 优先、`ErrDot` 及链接后 `..` 顺序通过。[权限查询](../../../../../internal/quota/antigravity_exec.go)
- **T5-R2-F1** `[P2]` -> open `ad-antigravity-support-t5`。隔离夹具经有效合成配额响应确认 Credits 适用并成功读取，未产生普通窗或可比账号。`--local-only` 确认非订阅路线后，SQLite 保留旧 Credits 时刻。恢复个人路线后，卡片重新显示旧 Credits。原生探针始终只有首次 `/quota` 和 `/credits` 两次。路线失效条件需计入独立的 Credits 观测，恢复后必须取得新的成功读取才能显示。[路线失效](../../../../../internal/quota/antigravity_capture.go) · [投影](../../../../../internal/desktop/subscription_antigravity.go#L72) · [架构 §6](../architecture.md)

Codex `gpt-6.2-astra`、`high` 冷启动复评。三包 Antigravity 检查退出 0，41 个顶层用例通过且零跳过。JSON 金标、失败可见性和非法 ACK 零写入各通过。独立路线探针退出 1，随后早停。仅使用隔离 HOME、状态根和合成探针，G1/G4 属于操作者验收。

候选绑定 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、24 个产品路径和 SHA-256 `3ac9bef3f0a951ecf58972f39746fb8cf41b0e3351b568ca632e6f06b0f9f8e8`。

- **Completion gate**: `NOT_VERIFIED`。独立 Credits 失效阻断待修复及复评。

#### 下一步指令

修复：antigravity-support / agy-manual-refresh

## Round 3 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T5-R1-F1** 维持关闭。上一轮有效身份下的权限及正常回退证据可复用。
- **T5-R2-F1** 已关闭。`non_subscription` 和 `route_conflict` 两项直接证明，只有 Credits 的旧状态从代次 0 升至 1，清空旧时间戳并阻止个人路线恢复时重现。再次手动读取才产生新值。临时 `route_unknown` 隐藏读数且保留代次及原时间戳，本地转换均无额外探测。
- **T5-R3-F1** `[P2]` -> open `ad-antigravity-support-t5`。旧普通窗口与 Credits 在确认非订阅路线后已清除。回到个人路线并显式刷新，合成探针为可比账号报告零窗及明确 Credits 适用性，两次查询都成功。SQLite 在代次 1 保存了新 Credits 及账号证据位 1。CLI JSON 仍缺两项 Credits 字段，原因是普通窗口失效标记触发了提前返回。应在路线和密钥核验后独立投影本代 Credits，再按旧窗口失效标记抑制普通窗。[独立发布契约](../architecture.md#71-发布与兼容) · [投影](../../../../../internal/desktop/subscription_antigravity.go)

Codex `gpt-6.2-astra`、`high` 冷启动复评。独立的指定回归 1 项通过，三包定向检查 21 个顶层用例通过。额外 SQLite/CLI 夹具 2 个子项通过、1 个子项失败，直接复现新阻断后早停。G1/G4 属于操作者验收。

候选绑定 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、24 个产品路径和 SHA-256 `d3d841ade3e6d4279eb5c137cfbedb616fd2978c15fb5b6e88bf14b73273467d`。

- **Completion gate**: `NOT_VERIFIED`。本代 Credits 投影阻断待修复及独立复评。

#### 下一步指令

修复：antigravity-support / agy-manual-refresh

## Round 4 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T5-R1-F1、T5-R2-F1** 维持关闭。固定候选执行权限及独立 Credits 路线清除用例通过。
- **T5-R3-F1** 已关闭。恢复个人路线后，本代 Credits 在 JSON 和文本中显示，普通窗口为零且其失效标记仍为 `non_subscription`。缺密钥或有效替换密钥时均省略 Credits，密钥替换报告 `identity_key_reset`。[独立投影](../../../../../internal/desktop/subscription_antigravity.go)
- **T5-R4-F1** `[P2]` -> open `ad-antigravity-support-t5`。合成 `/quota` 返回有效窗口及 Credits 适用证据，模拟 `/credits` 返回 `parse_failed`。CLI 依次调用两次探针并退出 0，保留三个普通窗口且省略 Credits，`gate_reasons.antigravity` 却为 null。应把第二次查询的失败原因随本周期返回，同时提交已验证的 `/quota` 结果。[主动刷新结果](../../../../../internal/quota/antigravity_refresh.go) · [架构 §4.4–4.5](../architecture.md#44-唯一主动入口)

Codex `gpt-6.2-astra`、`high` 冷启动复评。两项 Credits 路线回归通过，三包兼容与契约控制 18 个顶层及 9 个子项通过。独立 Credits 失败探针退出 1。更正替换密钥夹具后独立验证退出 0。仅使用合成、隔离夹具，G1/G4 属于操作者验收。

候选绑定 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、24 个产品路径和 SHA-256 `cdd261584b1d52730b375426a36947bb89c8b6c484ea81fc584d72f61e44b3ca`。

- **Completion gate**: `NOT_VERIFIED`。Credits 保留普通窗口及失败可见性待修复和复评。

#### 下一步指令

修复：antigravity-support / agy-manual-refresh

## Round 5 — 2026-12-02

### 独立复评结果

📊 综合评分 8/10

✅ 结论: FAIL

- **T5-R1-F1 至 T5-R3-F1** 维持关闭，权限、路线清除及独立展示回归通过。
- **T5-R4-F1** 已关闭。第二次查询的 `parse_failed` 和 `probe_failed` 均随完整周期返回，普通窗口提交，既有同代 Credits 的观测时刻保留。`signed_out` 推进代次清除旧窗，进行中改道的迟到结果未入库。[结果状态](../../../../../internal/quota/antigravity_refresh.go)
- **T5-R5-F1** `[P2]` -> open `ad-antigravity-support-t5`。隔离 CLI 中 `/quota` 已提交使用率 88% 的合格窗口，提醒阈值为 75%。`/credits` 返回 `parse_failed`。手动刷新退出 0，正确报告失败原因，却返回零条提醒并缺本端 proof。紧接的本地刷新返回该窗提醒及有效 proof，探测次数未增加。当前筛选把整个周期原因当成主窗口门禁。应将主窗口提交结果传至提醒入口，再经同端 proof、代次和阈值检查决定是否输出提醒。[提醒入口](../../../../../cmd/agentdeck/quota.go) · [任务范围](../tasks.md#5-agy-manual-refresh)

Codex `gpt-6.2-astra`、`high` 冷启动复评。指定 Credits 失败回归一项及两个子例通过，兼容和安全控制 20 个顶层及 9 个子项通过。独立 CLI 对照复现提醒缺失。年龄探针修正类型后通过。仅使用隔离合成夹具，G1/G4 属于操作者验收。

候选绑定 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、24 个产品路径和 SHA-256 `765d5dc20f8c593de021cb58e95e653d04f7c52309b293acfed254fda74a98c6`。

- **Completion gate**: `NOT_VERIFIED`。本周期提醒投递阻断待修复及独立复评。

#### 下一步指令

修复：antigravity-support / agy-manual-refresh

## Round 6 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T5-R1-F1 至 T5-R4-F1** 沿用关闭证据。
- **T5-R5-F1** 原始场景已通过。成功入库的 88% 窗口达到阈值 75%。Credits 的两种失败原因均保留，且同周期返回一条提醒和本端 proof。相同错误由主查询返回时，没有提醒或 proof。[CLI 回归](../../../../../cmd/agentdeck/quota_antigravity_refresh_test.go)
- **T5-R6-F1** `[P2]` -> open `ad-antigravity-support-t5`。首轮提交 88% 普通窗且无可比身份。次轮合成时钟回拨一秒，同窗报告 12%，身份首次可比，Credits 返回 `parse_failed`。旧窗的 88% 和 `observed_at` 保留，身份提交成功。CLI 却把旧窗作为本轮提醒并附上 proof。需单独使用窗口写入层已接受普通窗口的结果，且事务成功后才放行部分失败周期的提醒。[提交路径](../../../../../internal/quota/antigravity_refresh.go) · [窗口接受](../../../../../internal/quota/antigravity_capture.go)

Codex `gpt-6.2-astra`、`high` 冷启动复评。五个指定顶层和两个子用例通过，零跳过。独立隔离 overlay 在旧窗提醒断言退出 1，随后早停。G1/G4 属于操作者验收。

候选绑定 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、24 个产品路径和 SHA-256 `250442c32b87ecd43c38f13d065550c95aaa1008fb293ef7b8b9a63c271a7612`。

- **Completion gate**: `NOT_VERIFIED`。旧窗口在部分失败周期的提醒阻断待修复及独立复评。

#### 下一步指令

修复：antigravity-support / agy-manual-refresh

## Round 7 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **T5-R1-F1 至 T5-R5-F1** 维持关闭。确实发布的 88% 窗口在阈值 75% 时仍能随 Credits 失败返回提醒及本端 proof。主查询失败时跳过 Credits，提醒和 proof 均为空。
- **T5-R6-F1** 已关闭。时钟回拨后，独立 SQLite 只读连接看到可比身份已提交，88% 窗口、观测时刻和代次均保留。CLI 正确报告 `parse_failed`，零提醒且无 proof。只接受禁用窗口和零窗结果也均无提醒或 proof。正常发布窗口的 proof 与本端状态根设备号及 inode 一致。[CLI 回归](../../../../../cmd/agentdeck/quota_antigravity_refresh_test.go) · [事务结果](../../../../../internal/quota/antigravity_refresh.go)

Codex `gpt-6.2-astra`、`high` 冷启动复评。三个项目测试包装器命令均退出 0，分别为 6 个顶层和 2 个子用例、12 个顶层和 6 个子用例、1 个顶层和 5 个子用例，零跳过。独立 SQLite/CLI 探针覆盖旧窗拒绝、正常窗提交、禁用窗提交、零窗和主查询失败。G1/G4 属于操作者验收。

候选绑定 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、24 个产品路径和 SHA-256 `fdf56e4ad2ab1f0e5a799f07eb86936f5228464f33b17a8e07ebf7d0ac1bce32`。

- **Completion gate**: `NOT_VERIFIED`。独立复评和契约两项通过，交付测试证据待修复。

#### 交付验证

上述候选的全量 Go 运行退出 1，29 个包通过，CLI 失败，两个包无测试。去除外层 XDG 后，两个 Shell 用例均恢复通过。两项交付证明断言仍独立复现。`TestDesktopQuotaIndependentGuardPartialWarning/held-during-usage` 返回 `quota_alerts_failed` 且缺证明。`TestDesktopQuotaRefreshLossDuringCollection` 在 `sequence` 与 `lock` 中均触发 `lost proof`，结果含 Codex 提醒且 `partial=false`。

`GOMAXPROCS=2` 的定向竞态退出 1，quota 和 desktop 通过。CLI 另有一路线恢复用例报空 SQLite 结果。在原生产时限下，隔离单用例竞态通过。两次运行均无 `DATA RACE` 报告。vet、构建、隐私、空白、格式和差异检查通过。交付修复需确定 proof 行为与该采集用例的失败阶段，保持 Round 7 对上述产品候选的复评结论。

#### 交付修复

Claude 的证明读取恢复签名基线的只读守卫核验。收集期间丢失刷新锁或周期序号时，CLI 保留 Codex 提醒、剔除失效证明，并返回 `quota_alerts_failed` 和 `partial=true`。两组 CLI 证明的定向与独立竞态验证通过。Antigravity 继续用自身守卫。路线恢复夹具直接准备 A 的合成基线，B 通过真实 CLI 校验路线恢复、原输出和新代提交，采集时限为 200ms。

独立运行路线恢复用例的三轮竞态均通过。合并三轮中的一轮在新鲜 B 提交断言处失败，未确定具体丢弃原因。该用例仍纳入交付竞态验证，可分进程独立运行并合并覆盖范围。更新候选需复评守卫与测试增量。

## Round 8 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **T5-R1-F1 至 T5-R6-F1** 维持关闭，无新增发现。
- 通知端持有有效 Claude 守卫时，CLI 只读核验物理根、锁身份、绑定、pending、epoch、资格和周期。Claude 与 Codex 提醒均返回，无告警。收集期间改变周期序号或移除刷新锁时，均返回 `quota_alerts_failed` 和 `partial=true`，过滤失效的 Claude proof 并保留原 Codex 提醒。[证明读取](../../../../../internal/quota/alerts.go) · [告警收集](../../../../../cmd/agentdeck/quota.go)
- 分端守卫的替换、忙状态、Claude 资格变化和旧代 ACK 均按端过滤。有效的其他端仍可确认。合成 A 基线与生产密钥格式、HMAC 域和 key ID 一致。未知路线中的 B 原样输出且保留 A，恢复后的新 B 在 200ms 采集时限下推进至新代并可发布新窗。[路线恢复夹具](../../../../../cmd/agentdeck/quota_antigravity_test.go)

Codex `gpt-6.2-astra`、`high` 冷启动复评。两条定向命令均退出 0。CLI 命中 6 个顶层及 7 个子用例，跨包控制命中 4 个顶层用例，零跳过。仅使用合成隔离夹具。本轮未替代交付竞态验证，G1/G4 属于操作者验收。

候选绑定 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、25 个产品路径和 SHA-256 `6343f0b6de07cc7f6bd89e494b8be9964a8c0bd3d375b8fce7d21d05a47bcec9`。

- **Completion gate**: `NOT_VERIFIED`。复评通过，交付测试待验证。路线恢复继续纳入竞态覆盖并单独运行。

#### 交付验证

上述候选的全量 Go 运行退出 0，30 个包通过，2 个包无测试，2,433 个顶层用例和 2,653 个子用例通过，15 个顶层用例跳过。Desktop 及两组 CLI 竞态通过，CLI 两组合计覆盖原选择器的 53 个顶层用例和 39 个子用例。Vet、CLI 构建、隐私、空白、Go 格式和差异检查均通过。

Quota 定向竞态退出 1。唯一失败为 `TestAntigravityPassiveCaptureGenerationsAndWatermarks`，删除合成身份密钥后首次调用返回 `context deadline exceeded`。保留 200 ms 时限和断言在独立进程复现，超时发生在更早的采集步骤。两次均无 `DATA RACE` 报告。运行使用 Go 1.27.4、隔离 HOME、短临时路径、离线 vendored 依赖，竞态配置为 `GOMAXPROCS=2 -race -p 1`。

Round 8 复评结论继续绑定该候选。完成门禁为 `NOT_VERIFIED 2/3`，缺少 `implementation-tests`。下一步定位采集超时并验证修复，G1/G4 保留为操作者验收。

#### 交付修复

仅切换测试时钟的对照执行了全部 13 次采集。首次提交和密钥重置后的提交各自实耗 219.519 ms 和 221.593 ms，超出原墙钟预算。所有采集结果、SQLite 状态和守卫镜像断言通过。

修复将状态转换置于 `testing/synctest` 中，每次新采集入口推进虚拟墙钟 1 ms。内核 boot ID 和单调戳、200 ms 上下文、SQLite 事务、投递守卫与原断言均保留。共享读取池仍在虚拟时钟外初始化。定向非竞态通过，定向竞态 `-count=5` 五次通过，无跳过和 `DATA RACE`。

新候选绑定 `HEAD=27e3b0f2fc440bc28f564a420775a2c22e627a67`、26 个产品路径及 SHA-256 `a2067bc5b0d0cb4c112fe6d46013b2c54fe9de015b271125c34e30f1acb1fb6b`。新增差异仅涉及 [被动采集夹具](../../../../../internal/quota/antigravity_statusline_test.go)，原 25 路径哈希均相同。该增量进入独立复评。

## Round 9 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **Completion gate**: `NOT_VERIFIED`

- **T5-R1-F1 至 T5-R6-F1** 维持关闭，无新增发现。起止候选均为上述 HEAD、26 路径及摘要。排除唯一变动的测试文件可重建 Round 8 候选的 25 路径摘要。
- 逐字节核对确认全部 13 次采集及原断言保留。虚拟墙钟按入口递增，内核 boot ID、单调戳、SQLite 事务、守卫镜像和 200 ms 预算路径仍参与测试。共享读取池在 `synctest` 外初始化，采集写连接在调用结束前关闭。
- Codex `gpt-6.2-sol`、`max` 冷启动复评。原失败用例在独立竞态中通过 3/3。同一 `quotaWrite` 路径的 `TestQuotaWriteCleanupSharesWriteDeadline` 通过 1 个顶层及 2 个子用例，验证剩余时限限制清理等待、超预算丢弃连接和未提交数据消失。两组均退出 0，无跳过或 `DATA RACE`。[采集夹具](../../../../../internal/quota/antigravity_statusline_test.go) · [截止对照](../../../../../internal/quota/refresh_write_test.go)

最终验证覆盖受影响的 quota 包及其原竞态选择器。Round 8 的其他包结果按未变的测试输入、工具链及环境核对后复用。G1/G4 仍属操作者验收。

#### 交付验证

上述候选的 quota 整包退出 0，366 个顶层和 763 个子用例通过。三个顶层跳过均要求专用子进程夹具。结合 Round 8 的可复用常规结果，共 30 包通过，2 包无测试。编译输入核对确认该测试文件只进入 quota 测试二进制。Desktop 和 CLI 的原竞态覆盖、生产构建及其他包 vet 可复用。本轮 quota vet、隐私、空白、Go 格式和差异检查均通过。

quota 原竞态组退出 1，35 个顶层与 20 个子用例通过。被动采集生命周期用例已通过。唯一失败为 `TestAntigravityCaptureRequiresPreparedNonblockingDeliveryGuard`。首次采集应返回 `ErrQuotaDeliveryUnavailable`，实际返回 `context deadline exceeded`。保留 200 ms 时限的独立单例在相同断言复现。两次均无跳过或 `DATA RACE` 报告。运行使用 Go 1.27.4、`GOMAXPROCS=2 -race -p 1`、合成 HOME 和离线 vendored 依赖。

Round 9 独立复评结论仍适用于上述摘要。候选完成门禁为 `NOT_VERIFIED 2/3`，缺 `implementation-tests`。需定位守卫夹具超时，保留未准备、争用和零写入断言。

#### 交付修复

真实时钟对照的数据库打开及设置读取耗时 143.218 ms 和 133.522 ms，两次完整调用耗时 155.249 ms 和 142.563 ms。该对照显示两次采集的大部分预算消耗在守卫检查前。历史失败日志未记录具体超时操作。仅替换测试时钟后，两次虚拟耗时均为零，分别取得 `ErrQuotaDeliveryUnavailable` 和 `ErrQuotaDeliveryBusy`。

修复只在目标测试的 `attempt` 内将采集调用置于 `synctest`。入口时钟、200 ms 上下文、真实 SQLite、文件锁及原断言保留。通过 Git 外对照移除争用分支的立即返回后，采集用尽 200 ms 虚拟预算，原 `Busy` 断言如期失败。目标非竞态通过，两项采集按原顺序同跑三轮竞态共 6 项通过，截止清理对照 1 个顶层及 2 个子用例通过。无跳过或 `DATA RACE`。[守卫夹具](../../../../../internal/quota/antigravity_statusline_test.go)

HEAD 保持 `27e3b0f2fc440bc28f564a420775a2c22e627a67`。26 路径候选 SHA-256 为 `482f9a2317efc98473ecfc0bb3fff63fbe7b82b01c1571dac687d1a49ff3358f`。唯一增量为上述闭包，回退它即可逐字节重建 Round 9 夹具。该增量进入独立复评。

## Round 10 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **Completion gate**: `NOT_VERIFIED`

- **T5-R1-F1 至 T5-R6-F1** 维持关闭，无新增发现。起止候选为上述 HEAD、26 路径及摘要。按闭包差异重建 Round 9 摘要，排除该测试文件重建 Round 8 摘要。原生命周期用例字节一致。
- `synctest` 的范围限于采集及其 200 ms 上下文。入口墙钟和单调戳仍在外部采样，boot ID 仍从 Darwin 内核读取。真实文件锁和 SQLite 断言保留，包括未准备返回 `Unavailable` 且未创建锁、争用返回 `Busy` 和零窗口。模拟争用后等待重试时，现有 `Busy` 断言在 200 ms 虚拟截止处拒绝结果。[守卫夹具](../../../../../internal/quota/antigravity_statusline_test.go) · [立即返回分支](../../../../../internal/quota/quota_delivery_guard.go)
- Codex `gpt-6.2-sol`、`max` 冷启动复评。两项采集在 `GOMAXPROCS=2 -race -p 1 -count=3` 中共 6/6 通过，截止清理对照 1 个顶层和 2 个子用例通过。两条命令退出 0，无跳过或 `DATA RACE`。截止对照确认剩余预算限制清理、耗尽后丢弃连接、未提交行消失且写锁可重新取得。[截止对照](../../../../../internal/quota/refresh_write_test.go)

候选进入 quota 整包及其原竞态选择器的交付验证。其他包沿用输入未变的 Round 8 证据。G1/G4 仍由操作者验收。

#### 交付验证

上述候选的 quota 整包退出 1。365 个顶层、762 个子用例通过，1 个顶层及其 1 个子用例失败，3 个顶层为专用夹具入口跳过。唯一失败为 `TestAntigravityExecutorAuthPromptAndDeadlineReapProcessGroup/timeout`。测试已确认 `probe_failed` 和返回时限，取子进程启动见证时缺少 `fixture-child` 文件。同一子用例在竞态运行中通过。

quota 原竞态选择器也退出 1，35 个顶层及 20 个子用例通过。唯一失败为 `TestScheduledCodexLegacyProbeSkipsIdentityOnly` 首次刷新返回 `state_busy`。保留竞态参数的单例诊断退出 0。两项旧采集夹具在普通及竞态运行均通过，竞态无 `DATA RACE`。运行使用 Go 1.27.4、合成 HOME、离线 vendored 依赖，竞态为 `GOMAXPROCS=2 -race -p 1`。

quota vet、隐私、空白、格式和差异检查通过。Round 8 的 29 个普通通过包、2 个无测试包、Desktop 和 CLI 的竞态结果及生产构建按输入核对后可复用。Round 10 复评结论保留，CEv1 为 `NOT_VERIFIED 2/3`。两项新失败需要受控诊断后补齐交付测试。

#### 交付修复

合成启动延迟 1.25 秒时，旧子进程夹具在 1.001 秒返回 `probe_failed`，尚无子进程 PID。修复后在 1.919 秒确认完整 PID 和子进程存活，再启动真实 1 秒截止并将 `DeadlineExceeded` 转交在途探测。对照在截止后约 0.938 ms 返回，通过回收断言。启动和清理有独立上限，stdout/stderr 认证提示保留原断言。

Codex 对照在同一数据库、锁和探针下，将预算剩余量设为 42.6 秒，低于 43.6 秒准入门槛，返回 `state_busy`，周期和探针调用均为零。新预算下首轮调用一次，后续仅身份到期时仍跳过。夹具为两次 `RunRefresh` 分别开启预算。

Worker 的 27 路径候选 `8048e66216b2b2e962ecbed1a4f2ce2b82b61bd71745ef0f62027597aea97ce4` 通过普通定向 3 个顶层及 3 个子用例、三轮竞态 9 个顶层及 9 个子用例，无跳过或 `DATA RACE`。主控随后调整了同一测试的计时器分支。探测结果和清理计时器同时就绪时，仍先按结果记录的返回时间判定截止。增量格式和差异检查通过。

送审候选绑定同一 HEAD 和 27 路径，SHA-256 为 `ab0de9a45c98dc0e26a732b802cc88189beb219451894b57c97845c6fea670d4`。与 Round 10 相比只改了 [子进程超时夹具](../../../../../internal/quota/antigravity_exec_test.go) 和 [Codex 旧探测夹具](../../../../../internal/quota/refresh_codex_schedule_test.go)。两项采集修复及生产字节一致。新摘要需独立复评和交付验证。

## Round 11 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **Completion gate**: `NOT_VERIFIED`

- **T5-R1-F1 至 T5-R6-F1** 维持关闭，无新增发现。起止清单一致，绑定上述 HEAD、27 路径及摘要。独立重建了 Round 10 与 Worker 候选，确认相较 Round 10 的另外 25 路径逐字节一致。
- 真实文件见证及存活检查先于一秒截止。取消原因和实际返回时间决定结果，提前、迟到、缺失或原因错误都会失败。同时就绪情形按时间戳判断，启动、回收和错误清理均有界。原认证及后代存活断言保留。两次 Codex 刷新独立计时，首轮用量节奏和后续仅身份到期跳过断言保持。
- Codex `gpt-6.2-sol`、`max` 冷启动复评。两项目标测试与 Codex 预算退役对照在 `GOMAXPROCS=2 -race -p 1 -count=3` 下通过 9 个顶层及 9 个子用例。共享截止与 Credits 证据对照通过 1 个顶层用例。两条项目包装器命令均退出 0，无跳过或 `DATA RACE`。[执行器夹具](../../../../../internal/quota/antigravity_exec_test.go) · [Codex 夹具](../../../../../internal/quota/refresh_codex_schedule_test.go) · [共享截止对照](../../../../../internal/quota/antigravity_refresh_test.go)

受影响的 quota 整包及原竞态选择器进入交付验证。未变包、生产构建及静态结果按实际输入核对后复用。G1/G4 仍属操作者验收。

#### 交付验证

上述候选的 quota 整包退出 0，366 个顶层和 763 个子用例通过，3 个顶层仅作子进程夹具入口而跳过。两项采集、执行器回收及 Codex 旧探测均通过。原竞态组退出 1，35 个顶层及 20 个子用例通过，唯一失败为 `TestScheduledCodexIndependentCadence` 首轮返回 `state_busy`。独立单例在同一断言复现，两组均无 `DATA RACE`。该测试的刷新预算从夹具建库前开始，原失败只记录了合并错误，需测量准入前的剩余量来定位具体返回路径。

Quota vet、隐私、空白、三个夹具的 gofmt、差异及编译输入检查均通过。编译输入核对确认三份变动文件只进入 quota 测试，复用 Round 8 的 29 个普通通过包、2 个无测试包、Desktop 与 CLI 完整原竞态范围及生产构建。Round 11 复评 100/100 保留，CEv1 为 `NOT_VERIFIED 2/3`，缺完整交付测试证据。

#### 交付修复

合成对照复用同一 SQLite core、刷新锁和探针。有效上下文剩余 42.600 秒低于 43.6 秒准入要求，返回 `state_busy`，周期及探针调用保持为零。新预算约 50 秒时首轮进入周期 1 和一次探针，后续节拍断言均通过。该次对照在夹具建库后实测剩余 45.884 秒。历史失败未记录准入前的实际剩余量。

仅调整 `TestScheduledCodexIndependentCadence` 的上下文，使用现有 `refreshContext(t)` 为每轮刷新单独计时，读回使用测试生命周期上下文。既有节拍、退避、身份及用量关联断言保留。独立节拍、旧探测跳过和预算退役三项普通测试通过，同组选项三轮竞态共 9 个顶层用例通过，零跳过或 `DATA RACE`。格式及差异检查通过。[节拍夹具](../../../../../internal/quota/refresh_codex_schedule_test.go)

起止为同一签名 HEAD `27e3b0f2fc440bc28f564a420775a2c22e627a67`，均为 27 个产品路径。替换目标函数可逐字节重建 Round 11。新候选摘要为 `5674c358f6cc70432249082dc5e33dde2062a18fec917f859a1c93aa4af7c928`，进入独立复评。

## Round 12 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **Completion gate**: `VERIFIED`

- **T5-R1-F1 至 T5-R6-F1** 维持关闭，无新增发现。起止均匹配上述 HEAD、27 路径及摘要。回换独立节拍测试函数重建 Round 11 摘要，确认唯一增量为该函数内三行增加、两行删除。
- 准入对照在相同且有效的 SQLite core、锁、门禁及探针下确认 42.6 秒被拒，周期和探针次数为零，约 50 秒的新预算首轮通过。历史失败无调用前的实测。现逐轮计时，原模拟时钟、到期掩码、探针次数、独立退避、退出登录、配对关联及 11 秒预算退役对照均保留。[调度夹具](../../../../../internal/quota/refresh_codex_schedule_test.go) · [准入](../../../../../internal/quota/refresh_schedule.go)
- Codex `gpt-6.2-sol`、`max` 冷启动复评。独立节拍、旧探测跳过及预算退役在 `GOMAXPROCS=2 -race -p 1 -count=3` 各通过三次，退出 0。共 9 个顶层通过，无子用例、跳过或 `DATA RACE`。使用 Go 1.27.4、Apple Clang、合成 HOME 与离线 vendored 依赖。

当前候选进入 quota 整包及原竞态选择器的交付验证。未变范围复用已核对的证据，G1/G4 仍属操作者验收。

#### 交付验证

27 路径候选 `5674c358f6cc70432249082dc5e33dde2062a18fec917f859a1c93aa4af7c928` 的起止摘要、签名基线和 Git 索引一致。当前候选使用 Go 1.27.4、Apple Clang 21.0.0、Darwin amd64、合成 HOME、短临时目录、白名单 PATH 和离线 vendored 依赖运行。quota 普通和竞态命令分别退出 0，选择集合与 Round 11 一致。

| 新执行检查 | 命令 | 顶层通过 / 失败 / 跳过 | 子用例通过 / 失败 / 跳过 |
| --- | --- | --- | --- |
| quota 整包 | `scripts/run-go-test.sh -p 1 ./internal/quota` | 366 / 0 / 3 | 763 / 0 / 0 |
| quota 原竞态范围 | `GOMAXPROCS=2`，项目包装器 `-race -p 1 ./internal/quota` | 36 / 0 / 0 | 20 / 0 / 0 |

竞态选择器为 `Antigravity|^Test(ScheduledCodex|ClaudeSchedule|DesktopQuota(Refresh|Alert|Settings)|RunQuotaCapture|ResolveClaudeExecutable|AcknowledgeAlert|AlertGenerationSnapshotAndACK|RefreshQuota)`。无 `DATA RACE`。三项普通测试跳过为 Claude identity、Swift delivery peer 和 quota delivery 的专用子进程入口。Quota vet、隐私、空白、三个测试夹具的 gofmt、差异和编译输入检查均退出 0。

文件身份、编译输入、工具链和隔离环境核对支持复用 Round 8 的 29 个普通通过包及 2 个无测试包。Desktop race 12 个顶层通过。CLI 两组共 53 个顶层和 39 个子用例通过，选择器并集完整。CLI 生产构建和未受影响包的 vet 通过。新旧证据合计为普通测试 30 包通过、2 包无测试，2,433 个顶层和 2,653 个子用例通过，15 个顶层跳过。原定向竞态在 3 个包的 4 次隔离运行中共 101 个顶层和 59 个子用例通过，零失败、跳过和数据竞争报告。历史 quota 失败归属各自旧摘要。

**交付验证为 PASS。** G1/G4 仍属操作者验收。

当前候选的 CEv1 WorkUnit `antigravity-support:agy-manual-refresh` 已核对 `VERIFIED 3/3`，包括独立复评、实现测试及契约符合。测试证据保留新 quota 运行与 Round 8 未受影响范围的来源和复用关系。下一步为同一范围的本地 SSH 签名提交。
