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

## Round 6 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R6）

📊 总分 5/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，冷上下文只读，请求号 `v080-claude-local-quota-docs-review-e11-a6`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4a9181c2b05cc753ca08ea5986b24001249381b73cdf876f5cae5e2ffbddc3fb`。
- **Method**：同批评审六份文档与原型，每份单独给结论；六份文档评审前后内容一致；文档检查、原型单测 25/25、四态 CLI 标本逐字符比对。

#### 🔴 必须修复

- **CLQ-DOC-R6-F2（P2）**：A11 缺「缓存有效但账号比较值不可用」的写入规则。
- **CLQ-DOC-R6-F4（P2）**：不安全额度套餐值的回落规则与原型互斥。
- **CLQ-DOC-R6-F6（P3）**：A15 未答复 Widget 的套餐字段。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余内容与已审定状态一致。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R6-F2 -> repaired in candidate: 增加：本地来源可用但无法比对时只存端点。
- CLQ-DOC-R6-F4 -> repaired in candidate: 统一为不回落，保留提示。
- CLQ-DOC-R6-F6 -> repaired in candidate: A15 补齐。

## Round 7 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R7）

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a7`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4f7859f65d586248896062d6a79b46cb3dbd47dc7ced3d565a50e8bf12a9eca8`。
- **Method**：核对 R6 闭环；原型单测 33/33，浏览器契约页 190/190，另做身份关联、宽度切换、提示删除三项定向验证。

#### 🔴 必须修复

- **CLQ-DOC-R7-F8（P3）**：本地化来源名用小写 `claude`。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R7-F8 -> repaired in candidate: 统一为 `Claude`。

## Round 8 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R8）

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a8`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4f6919e7537ea719c19532c99d10b850e87b2359451cc65ca0f08c59837f1b3e`。
- **Method**：核对 R7 闭环；105 个原型文件 Git blob 匹配；文档检查与原型单测 33/33；直接调用百分比函数复现精确半位差异。

#### 🔴 必须修复

- **CLQ-DOC-R8-F5（P2）**：A9 只写对象为 null 时省略重置次数行。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R8-F5 -> repaired in candidate: 改为按计数字段。

## Round 9 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R9）

📊 总分 8/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a9`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`architecture.md` blob `d6608ddd55d5596f4638ff50c5d81a9d75fa8e3f`；原型 manifest `1523ccaf4f8ee8ddc706e7730bd7362f1c42de576bae72c8e2865a83167b3d2b`。
- **Method**：核对 R8 闭环；六份文档 SHA-256 与 105 个原型文件 Git blob 匹配；文档检查与原型单测 33/33。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED

## Round 10 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R10）

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a10`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`architecture.md` blob `d6608ddd55d5596f4638ff50c5d81a9d75fa8e3f`；原型 manifest `1523ccaf4f8ee8ddc706e7730bd7362f1c42de576bae72c8e2865a83167b3d2b`。
- **Method**：核对 R9 三项闭环与 Widget 实测行数表（与原生布局测试输出的中英文阈值逐项吻合）；六份文档 SHA-256 匹配；文档检查通过。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余内容与已审定状态一致。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED

## Round 11 — 2026-11-29

### 📋 套餐胶囊与关联共用窗口条件的复评（批次 R11）

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a11`；本轮作者为 Claude Code 主控。评审方执行过一次本地 Codex 记忆关键词搜索，没有命中，结论未使用。
- **Reviewed state**：`architecture.md` blob `5950cbe1784042ac2484b71f67c638b8fac7bd0b`；原型 manifest `55dc07c03e38d449e9646c662a2de36a514b93b97d1f01b61022e6da56ef589a`。
- **触发原因**：任务 7 第 3 轮评审发现没有窗口时身份侧套餐胶囊与关联文案矛盾；主控裁决两者共用同一条件。本文档：A3 套餐的位置增加「客户端投影至少有一个窗口」。
- **Method**：六份文档与 105 个原型文件哈希匹配；文档检查通过，原型单测 34/34；核对 Codex 与 Claude 对称、与 A6 及降级表一致。浏览器契约页由主控执行（菜单栏 111/111；小组件 56/64，8 项为既有参数失败）。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

规则在各文档与原型中表述一致。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED

## Round 12 — 2026-11-29

### 📋 Widget 续期重载规则复评（批次 R12）

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-t7-rereview-e11-a5`；本轮作者为 Claude Code 主控。
- **Reviewed state**：`architecture.md` SHA-256 `6b34dcdfadf0bcc7bf09197e28e16e24944536f530501b9df515fbbbb13d2e04`；原型 manifest `cca7bfda7c310d8f2c14ce6a69f9d3779215cf00345b72f1c9bd8e2bc5644477`。
- **触发原因**：任务 7 第 4 轮评审发现连续前移的到期不重载；A3 增加重载规则。
- **Method**：六份文档与 105 个原型文件哈希匹配；文档检查与原型单测通过；与 Swift 及桌面刷新 A6 核对。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

续期阈值与 Swift 判断一致，桌面刷新 A6 没有冲突。

#### 📝 总结

本文档审定通过；本批原型有一项 P3，见 ux-menubar 记录。

完成门禁：NOT_VERIFIED

## Round 13 — 2026-11-29

### 📋 存储条件复评（批次 R13）

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-t7-rereview-e11-a6`；本轮作者为 Claude Code 主控。
- **Reviewed state**：`architecture.md` SHA-256 `9025df1b1a30f2b8107e6ae37cc1172daa842046378930ea3f3ac41b46029a06`；原型 manifest `ea22c8b849580f5c7c556b54ae74e72f0618849285971d8725cb6f4cf91b4d61`。
- **触发原因**：任务 7 第 5 轮评审的 CLQ-T7-R5-F2 补充存储条件。
- **Method**：哈希匹配，文档检查与原型单测 35/35 通过。

#### 🔴 必须修复

- **CLQ-DOC-R13-F1（P3）**：A3 把解码门禁与展示时的到期判定写成同一条件。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

存储的写入条件与代码一致。

#### 📝 总结

返工后复评。

完成门禁：NOT_VERIFIED

## Round 14 — 2026-11-29

### 📋 存储条件复评（批次 R14）

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort low，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a14`；本轮作者为 Claude Code 主控。
- **Reviewed state**：`architecture.md` SHA-256 `1ad68878ed6e141e85ed43b031eb974a9dd1b9e7c44789860d67d0d6087f28ba`；原型 manifest `ea22c8b849580f5c7c556b54ae74e72f0618849285971d8725cb6f4cf91b4d61`。
- **Method**：哈希匹配，文档检查通过，逐句核对。

#### 🔴 必须修复

- **CLQ-DOC-R14-F1（P3）**：读取无法复核 `unsafe_value` 与两个原值，A3 仍写成复核全部条件。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

CLQ-DOC-R13-F1 -> superseded by CLQ-DOC-R14-F1：到期的归属已写清。

#### 📝 总结

返工后复评。

完成门禁：NOT_VERIFIED

## Round 15 — 2026-11-29

### 📋 A3 套餐的位置整段复评（批次 R15）

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort low，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a15`；本轮作者为 Claude Code 主控。
- **Reviewed state**：`architecture.md` SHA-256 `ca08e2f912bfec1f66852268f353310d5b99fa6fcb7795fd5016e76868dabc95`；原型 manifest `ea22c8b849580f5c7c556b54ae74e72f0618849285971d8725cb6f4cf91b4d61`。
- **Method**：哈希匹配，文档检查通过，A3 套餐的位置整段与 Swift 核对。

#### 🔴 必须修复

- **CLQ-DOC-R15-F1（P3）**：重载规则遗漏没有交付记录的分支与记录时机。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

CLQ-DOC-R14-F1 closed：写入投影、解码复核与两处到期时钟各自写明。

#### 📝 总结

返工后复评。

完成门禁：NOT_VERIFIED

## Round 16 — 2026-11-29

### 📋 重载规则复评（批次 R16）

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort low，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a16`；本轮作者为 Claude Code 主控。
- **Reviewed state**：`architecture.md` blob `4a3d752ee7da0ca96048d047697d37f3b3b9aa80`；原型 manifest `ea22c8b849580f5c7c556b54ae74e72f0618849285971d8725cb6f4cf91b4d61`。
- **Method**：六份文档哈希匹配，文档检查通过，与 `WidgetSnapshotPublisher.swift`、`WidgetSemanticProjection.swift` 及桌面刷新 A6 核对。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

CLQ-DOC-R15-F1 closed：没有记录的分支、阈值与记录时机与代码一致。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED
