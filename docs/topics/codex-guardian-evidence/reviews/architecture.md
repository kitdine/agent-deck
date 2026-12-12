---
status: active
topic: codex-guardian-evidence
subject: architecture.md
---

# Guardian 互证架构评审

## Round 1 — 2026-12-12

### 📋 存量证据、归组和结算一致性

📊 综合评分 5/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

- **CGE-ARCH-R1-F1 · P1 · open**。§2、§4.2、§5.3 要求区分完整向量的零和缺值，并在普通首扫复用未变来源。`internal/usage/codex_rollout.go` 的 `readCodexVector` 跳过缺失分量，零值数组不保留存在位。`RequestFacts` 也没有 reasoning 存在位。B100、B200 和 G200 同时有效时，旧 G 的 reasoning 缺失或显式为零可留下相同的相关字段，直接补签会误计。
  💡 逐格式说明能证明的分量、未知值与补证条件。对比未变首扫、正常增量和完整重建，不能从摘要或来源代号还原缺失位。
- **CGE-ARCH-R1-F2 · P1 · open**。§4.1–4.3 按发起线程和父回合匹配。`codexLedgerKey` 仅含摘要、作用域和线程，`usage_events.event_key` 是主键。相同摘要下，P 的 t1、t2 分别唯一匹配 B200、C42 时，两笔独立调用都要求使用同一 Guardian 键，第二笔可能被覆盖。
  💡 规定与读取顺序无关的唯一落键和证据承载方式。核对两笔保留、撤销换键、运行绑定及回退迁移、重建和计价 C3 全键集。
- **CGE-ARCH-R1-F3 · P2 · open**。§3.3 依赖 `FinalizeInventory` 收尾。`internal/scanruntime/serving.go` 的 `metadataOnly` 路径在此前结束覆盖并发布快照，随后跳过再次完成。改变事件可由 `serving_generation.go` 的触发器把已完成覆盖改回 `update_pending`，结算前中断则可能已发布过早的完成状态。
  💡 明确首次完成和结算顺序，限定可提前完成的充分条件。覆盖未变升级、旧写者回写及中断恢复。
- **CGE-ARCH-R1-F4 · P2 · open**。§6 复用普通事件读取，而 `requestEventSelect` 联接物理 `usage_sessions`。旧首笔 200 被投影为冲突，Provider 随后切换，同会话的普通 42 没有运行绑定或有效路由时，仍可能沿用过期跨度计价。`cmd/agentdeck/main.go` 在命令末尾还单独读取来源覆盖。
  💡 让受影响的普通事件也使用投影后的跨度。明确全部期间起点、冲突警告、来源覆盖与数据的快照一致性，对照正式重算、缓存和直读。

### 🟡 建议改进

无额外建议。

### 🟢 已核实的行为

同轮有效观察才能建立互证、首次迟到接管不补签、已撤销的运行依据不可迁移，以及旧证据歧义会影响计量时仅保留发生并报告原有冲突，均符合需求。保持现有表列。需求评审结论继续适用。

### 📝 证据与边界

OpenCode 独立冷评，主控复核。基线 `a69093220014da324a07006fcb93be9aaa11c6a0`，架构 `10a04d279fe468f6e59d11d922de0ad94ed6a925`，需求 `c16a5df60aab73a0131077d84b7b2cd96eb61888`，矩阵 `1b163ceafdee3adfeca21a5be25c55cffa6ed7a8`。用 `git hash-object` 核对内容，静态追踪解析、事件主键、共享扫描和只读查询。私有副本的文档结构、相对链接、专题集合、空白及差异检查通过。模拟勾选后矩阵为 `958f22a159f70b1714ab9b5c736c771e3ffbc2c1`，可逐字节还原，正式 Review 保持未勾选。

四项反例均为静态分析，未运行产品、原型或真实数据。CEv1 对此稿返回 `missing_work_unit`。容量、故障恢复、缓存失效和组合验证仍须在实施阶段取得证据。

### 后续安排

修复：codex-guardian-evidence / architecture.md / CGE-ARCH-R1-F1、CGE-ARCH-R1-F2、CGE-ARCH-R1-F3、CGE-ARCH-R1-F4

## Round 2 — 2026-12-12

### 📋 旧字段的存在性、键竞争和读取一致性复评

📊 综合评分 8/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**CGE-ARCH-R1-F1 · P1 · open**。架构 §2 第 51–60 行已区分新观察的缺项、零和未知，但把旧格式无法证明为显式零的其余零值一律列为未知。旧写者能为部分可选分量留下明确的缺项依据。

同一执行键下 B100 有普通 raw100 独立确认，B200 显式上报 `cache_write_input_tokens=0`。G200 的其余五项均为正且相等，唯独省略此项。若能核实 G 自身保留了原格式完整的 `last_usage_matches_admitted_counts`，其中 `CacheWriteTokens=nil` 可排除完整的 G200 票。放入显式零的假设会让已确认的 100 被错误降为冲突，还可能引起无必要的补读。

`internal/usage/codex_rollout.go:603–620` 允许这种缺项并从该表示的原始对象生成 Facts。`internal/usage/request_facts.go:56–92` 对显式零保留非空指针。主控核对 `a6b73a8e` 至送审基线，后者文件无变化。适用前提是格式、关联、原表示和字段保存完整性均可验证。

💡 补充可证缺项的判断和适用范围。对完整匹配的同表示 Facts，区分 cached、cache-write 的空指针和零值指针。事实缺失、裁剪、格式或关联不可信时保留未知。不能据此推断 reasoning 和 total。增加保留 100、显式零和事实不完整的对照，覆盖免扫描、普通首扫、重建及无关来源零读取。

### 🟡 建议改进

无其他发现。

### 🟢 已核实的行为

| 发现 | 处置 | 依据 |
| --- | --- | --- |
| CGE-ARCH-R1-F2 | closed | §4 按父回合分配扩展键，独立的 200 和 42 均保留。撤销后明确短键恢复、绑定与回退迁移，§7 保持计价全键集差异即停。 |
| CGE-ARCH-R1-F3 | closed | §3.4 把单批优化和完成资格分开，首次完整覆盖等待结算、身份准备及两域收尾。明确中断恢复和真正未变时的早发快照。 |
| CGE-ARCH-R1-F4 | closed | §6 根据全时域投影重算受影响的会话跨度，普通 42 使用相同结果。选期、计价、警告和来源覆盖共用读取快照，缓存依赖无法验证时回退直读。 |

### 📝 证据与边界

基线 `a69093220014da324a07006fcb93be9aaa11c6a0`，架构 `2ca8ff1547f1f746c0dfa0fee7f2146a0eb8f666`，需求 `c16a5df60aab73a0131077d84b7b2cd96eb61888`，矩阵 `1b163ceafdee3adfeca21a5be25c55cffa6ed7a8`，首轮记录 `e87a2fcd87cf4535506e360037a7ad72796c3bb1`。独立 Codex 6.3 Astra max 冷复评，主控核对内容、解析与字段保存路径。静态交叉核对 #139 `96c2a186` 和计价 C3 文档对象 `8114fcd0`。未运行产品、原型或真实数据。

精确私有副本的文档结构、链接、专题集合、评审结构、空白和差异检查均通过。模拟勾选矩阵单格得到 `958f22a159f70b1714ab9b5c736c771e3ffbc2c1`，可逐字节恢复。实际 Review 保持未勾选。CEv1 对此稿返回 `missing_work_unit`。

### 后续安排

修复：codex-guardian-evidence / architecture.md / CGE-ARCH-R1-F1

## Round 3 — 2026-12-12

### 📋 原生记录无法生成匹配事实时的旧库判定

📊 综合评分 8/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**CGE-ARCH-R1-F1 · P1 · open**。架构 §2 第 55–82 行和 §5.4 只在有完整匹配对象时识别计数指针。可信旧写者也可能保留完整的原生成员，却因某个可选字段为 JSON null 而无法生成匹配对象。把这种情况一律列为未知会错误地排除已确认的量。

沿用第 295 行对照。B100 有普通 raw100 独立佐证，B200 明写 cache-write 为零，G200 的相应原始值为 null，其余五项均为正且相同。旧 `readCodexVector` 跳过可选 null 并保留向量。`tokenUsage` 调用 `validTokenFields` 时拒绝显式 null，`codexRequestFacts` 返回 nil。按此输入，省略键或明写零都能生成匹配对象。可信原生成员的 `Facts: null` 因此能排除完整的 200 票。交换两端时，执行端的定价上下文还可能将 nil 转成 `rollout_settings`。

💡 对可核实的原始写入路径求所有与存储结果相容的输入，明确哪些情况下可以排除完整票。两项均归零且只能推出至少一项无值时，要保留这一共同约束，不指定缺失的是哪一项。排除裁剪、未知写者和人工存储 null 的干扰，分别处理旧式事件、旧尾及原生记录。补充免扫描保留 100、普通首扫无额外补读和重建一致的对照。

### 🟡 建议改进

无其他发现。

### 🟢 已核实的行为

完整匹配对象内的省略键与显式零已有正确区分。旧式 last 与累计端点也已分开。CGE-ARCH-R1-F2、CGE-ARCH-R1-F3、CGE-ARCH-R1-F4 未发现回归，沿用第 2 轮关闭依据。

### 📝 证据与边界

独立 Codex 6.3 Astra max 冷复评。基线 `a69093220014da324a07006fcb93be9aaa11c6a0`，架构 `7e4a0eb482850053d98a8f360eaefc27cde1b0d4`，需求 `c16a5df60aab73a0131077d84b7b2cd96eb61888`，矩阵 `1b163ceafdee3adfeca21a5be25c55cffa6ed7a8`，前轮记录 `577ca1ff1c1a096b44832a148b06d0e1e764c957`。核对 `internal/usage` 中 `codex_rollout.go:22–42,603–620`、`usage.go:2101–2111,2161–2173`、`request_facts.go:56–93,114–129` 及基线 `codex_response_ledger.go:36–51,147–161`。原生成员的 Facts 没有省略空指针的编码条件。该推演仅适用于可确认完整来源的对应成员。

Python 3.15.2 私有候选树 `d8440f213705e6dd0abd1b219459be526e34afde` 的文档、指定评审记录、链接、专题集合、空白及差异检查通过。模拟单格勾选为 `958f22a159f70b1714ab9b5c736c771e3ffbc2c1`，可逐字节还原。CEv1 对送审稿返回 `missing_work_unit`。反例来自静态路径分析，未运行产品、原型或真实数据。

### 后续安排

修复：codex-guardian-evidence / architecture.md / CGE-ARCH-R1-F1

## Round 4 — 2026-12-12

### 📋 可信旧写者的空事实与联合约束复评

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。四项发现均已关闭。

### 🟡 建议改进

无。容量、故障恢复、实际读写成本和组合对账仍须按架构在实施阶段验证。

### 🟢 已核实的行为

**CGE-ARCH-R1-F1 · P1 · closed**。已核对原生日志准入、计数校验和成员编码。可信匹配对象能区分省略字段与显式零。四项入账分量中有正量时，可信原生成员的空事实或执行端可达的设置对象表明归零的可选项中至少一项原始值为 null。两个分量同时归零时只保留共同约束，不指定哪一项缺失。四项全零也可产生空事实，此时不推定缺项。裁剪、来源不明、人工置空及不一致对象不能用来排除完整向量。

在第三轮的反例中，真实缺项排除完整的 200 票，保留独立佐证的 100，无须补读。双方显式为零而旧关联未知，若历史会改变结论则报告冲突。共同有效后仍有两份异量独立证明也保留冲突。撤下 raw100 且只有 200 获证时计一笔 200。旧式 last、累计差分和尾游标分别判定。

**CGE-ARCH-R1-F2、CGE-ARCH-R1-F3、CGE-ARCH-R1-F4 · closed**。沿用第二轮的键分配、覆盖收尾与读取快照结论。#139 的完整累计区间检查不改变原生成员的事实生成条件。没有新增 SQLite 表或列。

### 📝 证据与边界

基线 `a69093220014da324a07006fcb93be9aaa11c6a0`，架构 `d4b14d03195ccb39e410769ccabcf07435f698d3`，需求 `c16a5df60aab73a0131077d84b7b2cd96eb61888`，矩阵 `1b163ceafdee3adfeca21a5be25c55cffa6ed7a8`，前三轮记录 `84c59552503c7f3db01676393172913ad25a2f6e`。独立 Codex 6.3 Astra ultra 冷复评核对 `a6b73a8e`、基线和 `96c2a186`，三个版本的 `request_facts.go` 均为 `97e2555e`。复核 §2、§5、§6 及验收矩阵。主控核实送审内容，文档 CEv1 四项通过。

私有候选树 `208992a6a518fd52e3b06c27133080befc05e22f` 通过 Python 3.15.2 文档、指定评审记录、链接、专题集合、空白与差异检查。模拟勾选矩阵单格得到 `958f22a159f70b1714ab9b5c736c771e3ffbc2c1`，可逐字节恢复。仅评审架构设计，未运行产品、原型或真实数据。
