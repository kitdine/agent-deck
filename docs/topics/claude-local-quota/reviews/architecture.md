---
status: active
topic: claude-local-quota
subject: architecture.md
---

# Architecture Review

## Round 1 — 2026-11-28

### 📋 契约评审

📊 总分 5/10

✅ Verdict: FAIL

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，冷上下文只读，请求号 `v080-claude-local-quota-arch-review-e11-a1`。作者为 Claude Code 主控，部分内容依据 Codex 设计工作者的只读交接；评审方为不同 harness。
- **Reviewed state**：`architecture.md` blob `209da91c0fe5ff737e548d683c67c736972629c0`；代码基线 `main` `47973047c6d031f7b8803ebd76f6e3228e368333`。
- **Method**：逐条核对文中的文件与行号（12 处引用全部准确），并对照 `main` 上的存储、投影、采样、备份、wire 与原生代码检查契约是否完整。

#### 🔴 必须修复

- **CLQ-ARCH-R1-F1 (P1)** — `quota_identities` 没有来源列，套餐来源以三元位置数组持久化，桌面投影把 Claude 的来源写死为 `claude_auth_status`；新旧两种来源并存时无法区分，也无法选择正确的 `identity.source`、`plan_display.source` 与冲突规则。
- **CLQ-ARCH-R1-F2 (P1)** — 可移植备份导出（`preparePortableCore`）保留 v2 额度行、只按列清理；新增的 4 列不在清理列表中，会被导出，违反需求的隐私边界。
- **CLQ-ARCH-R1-F3 (P1)** — 显式采样的契约与现有代码冲突：来源不同会被 `Sampler.publish` 当作换号并删除样本；`session_uses_sampled_account` 只对 Codex 添加；端点摘要、观测时间与修剪沿用现有行为；没有定义按模型窗口的 Pool、Slot 与精度。
- **CLQ-ARCH-R1-F4 (P1)** — 没有定义本地文件写入对 `context_generation`、`confirmed_generation`、`invalidated_*`、`capture_gate` 与失败退避的状态转移；`/usage` 之后重读文件时，只看 `fetchedAtMs` 前进就置证据，没有校验缓存有效与当前身份；漏了 `alerts.go` 中重复的失败取代判断。
- **CLQ-ARCH-R1-F5 (P1)** — wire 兼容说明有误：App Group 的 `desktop-snapshot-v1.json` 不带核心 schema 版本，不会因 schema 升级重建；旧 Widget 读到新的来源值会整份解码失败。另漏了 `DesktopPlanDisplayV1.Source` 与 Swift 中三处 `client == "codex"` 的限制；CLI 手册中并没有「容忍未知值」的现行约定。

#### 🟡 建议改进

- **CLQ-ARCH-R1-F6 (P2)** — Claude `reset_allowance_reason` 的规则自相矛盾，也没有覆盖所有无窗口状态；原生菜单栏与 CLI 对无窗口卡片另有门控，只改原因值不能让界面与标本一致。
- **CLQ-ARCH-R1-F7 (P2)** — 两个原值的 `raw_only` 名称与短名约定与菜单栏 L4 不一致，也没有覆盖只有一个值或两个都为空的情形。
- **CLQ-ARCH-R1-F8 (P2)** — 窗口键 slug 规则不完整；`ClaudeWindowMinutes` 未覆盖新键；收窄后的修剪没有按观测时间防止误删，也没覆盖 `CommitClaudeUsage` 与采样路径；没写明单个窗口缺失是允许的。
- **CLQ-ARCH-R1-F9 (P2)** — CLI 内存投影中的身份构造没有定义；StatusLine 捕获缺少读取开关与同意门禁、只读加载密钥、事务内比对基线、字节上限与 `CaptureOpenInitial` 边界；FSEvents 应只触发本地读取，却触发了完整刷新。
- **CLQ-ARCH-R1-F10 (P3)** — schema 39 的连带修改漏列了若干现有测试与校验目标，没有写明 `(37, 39)` 的兼容取值；预算没有把 `/usage` 之后的重读计入 `usageBudget`。

#### 🟢 已满足的部分

文中 12 处代码引用全部准确；30 秒节拍与预算算术成立；等时刻 StatusLine 取代文件窗口时把证据置 0，属于失败时保守，方向正确。

#### 📝 总结

主控核对后发现均成立。修复由主控在本文档内完成。

完成门禁：NOT_VERIFIED

本轮为 FAIL，尚无 CEv1 证据。

#### 处置

- CLQ-ARCH-R1-F1 -> repaired in candidate: A2 新增 `quota_identities.identity_source`（空值按迁移前的来源解释），投影按该列选择来源；A3 规定带版本的 `plan_sources_json` 对象格式，读取时兼容现有三元数组。
- CLQ-ARCH-R1-F2 -> repaired in candidate: A12 写明 `preparePortableCore` 须清理全部新列，`validatePortableQuotaCore` 断言导出中为默认值，恢复路径补断言。
- CLQ-ARCH-R1-F3 -> repaired in candidate: A11 改写：Claude 端点摘要由身份比较值与密钥标识构成，与窗口的 `AccountID` 分开；采样窗口保留 `fetchedAtMs`，修剪按 A4；`Sampler.publish` 对 Claude 只在两端摘要不同时判为换号，仅来源不同时交由估值返回 `window_unverified`；扩展 `session_uses_sampled_account` 与 `account_changed` 到 Claude；定义共享窗口与按模型窗口的 Pool、Slot 与精度，按模型窗口按现有规则得到 `pool_unresolved`，不提供估值。
- CLQ-ARCH-R1-F4 -> repaired in candidate: 新增 A5，定义 `CommitClaudeLocal` 的代次检查、窗口与证据、只更新信封部分字段以保留失败与退避、确认与清除失效、重开捕获门禁的完整转移；A4 要求 `/usage` 后重读的窗口同样校验缓存有效与当前身份才置证据，`writeQuotaWindow` 冲突时替换证据；失败取代同时修改 `subscription.go` 与 `alerts.go`。
- CLQ-ARCH-R1-F5 -> repaired in candidate: A13 分开 serving 缓存与 App Group 快照；写明严格枚举导致整份解码失败，改为容忍解码；补上 `DesktopPlanDisplayV1.Source` 与三处只对 Codex 开放的限制；说明版本内与版本间的兼容；CLI 手册的未知取值约定改为由本主题新增。
- CLQ-ARCH-R1-F6 -> repaired in candidate: A9 给出所有无窗口情形下 `failure`、`quota_context`、`reset_allowance_reason`、`plan_reason` 的取值表，并说明 CLI 折叠条件与原生门控在这些情形下的行为。界面最终对齐阶段据此修正 `context-changed` 的 JSON 标本。
- CLQ-ARCH-R1-F7 -> repaired in candidate: A3 改为 `name`、`short_name` 都取第一个原值，原生在两个原值时以 ` · ` 连接可见行并给出带两个原值的提示，与 L4 一致；补上只有一个值与两个都为空的行。
- CLQ-ARCH-R1-F8 -> repaired in candidate: A4 给出完整的 slug 规则（连续字符合并、去首尾、空 slug 与冲突处理）；`ClaudeWindowMinutes` 覆盖新键；修剪改为按来源与观测时间的规则，同时用于本地写入、`CommitClaudeUsage` 与采样；A1 写明单个窗口缺失不是结构失败。
- CLQ-ARCH-R1-F9 -> repaired in candidate: A9 规定 CLI 规则 4 至 6 在内存中构造身份；A7 补上读取开关与同意门禁、只读加载密钥、事务内比对基线与密钥标识、8 MiB 上限与 `open_initial` 边界；A8 的文件事件只处理该文件路径，并调用只读本地文件的 `--local-only`。
- CLQ-ARCH-R1-F10 -> repaired in candidate: A12 列出 Go 与 Swift 的测试与校验目标，写明 `(37, 39)` 与 `(38, 39)` 兼容；A8 的预算推导包含 `usageBudget` 的重读。

修复候选：`architecture.md` blob `bcf670c54c6424987fe0e289b7d36ff64e03dbf5`。

## Round 2 — 2026-11-28

### 📋 契约复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文会话，请求号 `v080-claude-local-quota-arch-rereview-e11-a1`。
- **Reviewed state**：`architecture.md` blob `bcf670c54c6424987fe0e289b7d36ff64e03dbf5`；代码基线 `main` `47973047c6d031f7b8803ebd76f6e3228e368333`。

#### 🔴 必须修复

- **CLQ-ARCH-R2-F1 (P1)** — A5 与现有代码冲突：
  - 同一刷新周期内先本地写入再运行 `/usage`，按「序号不大于即放弃」的检查，后续写入会被静默丢弃；
  - 第 5 步在没有投递守卫的写入中做身份失效，绕过了 `ApplyClaudeIdentity`；
  - 没有窗口时会提前清除失效；信封行不存在时的插入、`observed_at` 的取值都没有写；
  - `open_initial` 下证据如何判定没有统一；
  - 换号时 `invalidateClaude` 不重置新增的调度列。
- **CLQ-ARCH-R2-F2 (P1)** — A11 与估值代码冲突：按模型窗口改用其他 Pool 实际得到的是 `no_reliable_delta`，不是 `pool_unresolved`；精度一句前后矛盾；`validMeasurementSource` 没有更新。

#### 🟡 建议改进

- **CLQ-ARCH-R2-F3 (P2)** — A4 的修剪规则在缓存缺少 `five_hour` 时会删除较早的 StatusLine 窗口，使已审定的菜单栏 L2、Widget W2、CLI C2 无法成立；各来源「应当报告的键」没有定义。
- **CLQ-ARCH-R2-F4 (P2)** — A13 漏了 `WidgetViews.swift:568` 对 Claude 写死的归属判断；「旧 Widget 可以降级显示」的说法不成立。
- **CLQ-ARCH-R2-F5 (P3)** — A8 把单飞写成进程内的 `quotaProbeInFlight`，实际跨进程与应用内另有机制；`--local-only` 可能吞掉完整刷新。

#### 🟢 已满足的部分

CLQ-ARCH-R1-F1、F2、F6、F7、F10 已关闭。CLQ-ARCH-R1-F3、F4、F5、F8、F9 部分修复，剩余问题分别归入上面的 R2 发现。

#### 📝 总结

主控核对后发现均成立。这是架构文档的第 2 次修复。

完成门禁：NOT_VERIFIED

本轮为 FAIL。

#### 处置

- CLQ-ARCH-R2-F1 -> repaired in candidate: A5 重写：
  - 身份持久化与失效仍由 `ApplyClaudeIdentity` 负责，本地读取的身份作为其输入，并写明一个周期内的调用顺序；
  - 三个写入者的序号检查改为只拒绝更早的周期；
  - `CommitClaudeLocal` 要求窗口非空，信封行不存在时插入，`observed_at` 取 `fetchedAtMs`，保留失败与退避；
  - 证据统一为按订阅基线与密钥标识判定，不看门禁状态，A4 与 A7 同步；
  - `invalidateClaude` 重置三个调度列。
- CLQ-ARCH-R2-F2 -> repaired in candidate: A11 规定 `EvaluateValuation` 对 Claude 按模型窗口显式返回 `pool_unresolved` 并填写 `ObservedDeltaPP`；精度与文字路径相同，`PrecisionPP` 为空、带 `reported_precision_unknown`；`validMeasurementSource` 接受 `claude_local_cache`。
- CLQ-ARCH-R2-F3 -> repaired in candidate: A4 按来源限定可修剪的键：本地缓存与文字只修剪按模型窗口，从不修剪 `five_hour` 与 `seven_day`；StatusLine 从不修剪；Codex 不变。
- CLQ-ARCH-R2-F4 -> repaired in candidate: A13 补上 `needsQuotaAttribution` 的改动；改正为旧 Widget 读到新取值会解码失败，容忍解码只保护 v0.8.0 及以后的版本。
- CLQ-ARCH-R2-F5 -> repaired in candidate: A8 写明跨进程锁与 `DesktopRefreshCoordinator` 两层单飞；正在进行 `--local-only` 时，完整刷新或手动刷新在其结束后再运行，不复用其结果；`--local-only` 与 `--manual` 同时给出为输入错误。

修复候选：`architecture.md` blob `9d0111728428338e25a16b350e1df38ebd24a670`。

## Round 3 — 2026-11-28

### 📋 契约复评

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文会话，请求号 `v080-claude-local-quota-arch-rereview-e11-a2`。
- **Reviewed state**：`architecture.md` blob `9d0111728428338e25a16b350e1df38ebd24a670`；代码基线 `main` `47973047c6d031f7b8803ebd76f6e3228e368333`。
- **Method**：核对第 2 轮的修复；专门检查了放宽后的周期序号检查（`cycleWrite` 仍校验 `quota_cycle.seq`，`ApplyClaudeIdentity` 保留原检查，没有现有测试依赖同周期丢弃）、与门禁无关的证据规则、按来源的修剪，以及 `DesktopRefreshCoordinator` 的改动，结论为安全。

#### 🔴 必须修复

- **CLQ-ARCH-R3-F1 (P1)** — `/usage` 成功并重读到前进的 `fetchedAtMs` 时走 `CommitClaudeLocal`，而 A5 规定它总是保留失败与退避，使手动刷新成功后仍压制后台、下一次失败的退避继续加倍、失败显示可能不被取代；A5 的调用顺序与 A8 的分支不一致。

#### 🟡 建议改进

- **CLQ-ARCH-R3-F2 (P2)** — 按模型窗口的 `Pool` 取值没有写明；若为空，`valuation.go:357` 会先于 `ObservedDeltaPP` 返回，与「仍填写 `ObservedDeltaPP`」矛盾；新分支相对现有检查的位置未定。
- **CLQ-ARCH-R3-F3 (P3)** — 预算一句仍写「本地读取与身份写入并入三次写入之一」，与 A5 中两者为独立事务不符；数字本身成立。

#### 🟢 已满足的部分

CLQ-ARCH-R2-F1 至 F5 全部关闭。

#### 📝 总结

主控核对后发现均成立。这是架构文档的第 3 次修复，达到默认上限。

完成门禁：NOT_VERIFIED

本轮为 FAIL。

#### 处置

- CLQ-ARCH-R3-F1 -> repaired in candidate: A5 的调用顺序改为与 A8 一致的三路分支；`CommitClaudeLocal` 增加 `passive` 与 `usage_success` 两种模式：被动提交保留失败与退避，`/usage` 成功后的提交清空失败与退避五列并更新三个调度列，与 `putEnvelope` 的成功语义相同；A8 的执行一条同步。
- CLQ-ARCH-R3-F2 -> repaired in candidate: 按模型窗口的 `SampleWindow.Pool` 与 `WindowValuation.Pool` 为非空的 `claude:<slug>`，可通过配对检查、不吸收共享 Pool 的调用；显式分支放在 `valuation.go:380`，位于配对、有效性检查与 `ObservedDeltaPP` 填写条件之后。
- CLQ-ARCH-R3-F3 -> repaired in candidate: 预算说明改为两条互斥的最坏路径（`auth status` 兜底三次写入 38 秒，本地身份四次写入 35.5 秒），按 38 秒推导，数字不变。

修复候选：`architecture.md` blob `b4247e3451ef38769731bca0831d0cc0699d946d`。

## Round 4 — 2026-11-28

### 📋 契约复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文会话，请求号 `v080-claude-local-quota-arch-rereview-e11-a3`。
- **Reviewed state**：`architecture.md` blob `b4247e3451ef38769731bca0831d0cc0699d946d`；代码基线 `main` `47973047c6d031f7b8803ebd76f6e3228e368333`。

#### 🔴 必须修复

无开放发现。CLQ-ARCH-R3-F1、F2、F3 均已核实关闭：`CommitClaudeLocal` 的两种模式与 `putEnvelope` 的成功语义及 `nextBackoff` 一致；A5 与 A8 的三路分支一致；`claude:<slug>` 可通过配对检查且不吸收共享 Pool 的调用，显式分支的位置保留现有 `ObservedDeltaPP` 条件；两条预算路径的算术与常量吻合。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

对照需求与基线代码通读 A1 至 A16，没有新的契约矛盾。

#### 📝 总结

契约审定通过。界面最终对齐与任务分解以本版为准。

完成门禁：NOT_VERIFIED

格式检查证据与其他文档一起补记。

## Round 5 — 2026-11-28

### 📋 契约修订复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文只读会话，请求号 `v080-claude-local-quota-t4-rereview-e11-a3`；与文档作者（Claude Code 主控）为不同 harness。
- **Reviewed state**：`architecture.md` blob `59d98ea0f60d34d9c0c5b1d983c4cfd03fbc1057`。
- **Method**：任务 4 评审发现 A8 的文字漏写后台 `/usage` 的限速与补探上限，主控修订后只复评修订部分：限速、补探上限、`resets_at` 的 15 分钟容差、缓存前进的基线、时间差为负、无法匹配的模型行与监听启停；核对与 A4、A5、A10、验收及任务 4 代码的一致性。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

修订内部一致、可以实现，代码已按此实现；结构检查通过。

#### 📝 总结

修订部分审定通过，其余内容沿用先前结论。

完成门禁：NOT_VERIFIED

证据随文档提交后补记。
