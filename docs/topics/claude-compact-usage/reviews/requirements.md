---
status: active
topic: claude-compact-usage
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **CCU-R1-F1**（P1）
  - **位置**：`docs/topics/claude-compact-usage/requirements.md` L56、L104、L129–L139（连带涉及 `architecture.md` 与 `tasks.md`）
  - **风险**：2026-12-19 真实用户已就 D1 选定方案 A（补读现存全部记录文件）并定下沿用既有口径的通用规则，D2–D4 也已按推荐方案确定；草稿仍将 D1 标为待用户决定且写明「D1 未定前，需求评审不能通过」，并保留 D1-B/C 与 D2–D4 待选表述，导致需求范围不闭合、下游架构和任务拆解保留废弃分支。
  - **依据**：Beads `ad-v0-11-0-contract-assemble` 2026-12-19 产品决定记录与主控派发依据；`docs/topics/claude-compact-usage/requirements.md` L56（「其他带用量的 `model_call` 来源见『需用户决定』D2」）、L104（「处理范围由用户决定，见 D1」）、L129–L139（整节「需用户决定」及评审阻塞句）。
  - **建议修复**：将「需用户决定」改为「已定决策」并注明 2026-12-19 决定来源，移除评审阻塞句；在「历史补扫」节直接写定 D1=A 的可判定规则与上限（仅补读扫描时现存 `.record` 中逐条满足准入规则的调用，更早版本无逐次用量记录的压缩不推算、不补），同时把 D2–D4 写成固定需求条款，并同步清理 `architecture.md` 和 `tasks.md` 中的待定分支。
  - 处置：OPEN

- **CCU-R1-F2**（P1，引用）：`docs/topics/claude-compact-usage/requirements.md` L78、L120 规定的「未建索引时暂缓」与「首次计入净增量与预期逐项吻合」在现行跨轮暂缓设计下相互矛盾，会导致升级首扫与单次 `usage rebuild` 漏计全部 compact 调用；全文与修复见 [architecture.md](architecture.md) 中的 `CCU-R1-F2`。
  - 处置：OPEN

- **CCU-R1-F4**（P1，引用）：`docs/topics/claude-compact-usage/requirements.md` L93–L99 的「来源删除与恢复」仅覆盖 `.record` 或会话目录整体删除/移走，未写明 `.record` 文件内容被截断或删行时同样不得撤回已计入用量，需与 T1 的 `detached:` 规则闭合；全文与修复见 [architecture.md](architecture.md) 中的 `CCU-R1-F4`。
  - 处置：OPEN

- **CCU-R1-F6**（P2，引用）：`docs/topics/claude-compact-usage/requirements.md` L77–L78、L86–L88 准入条件未校验返回记录 `timestamp` 合法性，且要求「四列不同时计入接管不一致诊断」与架构字段处置脱节；全文与修复见 [architecture.md](architecture.md) 中的 `CCU-R1-F6`。
  - 处置：OPEN

- **CCU-R1-F7**（P2）
  - **位置**：`docs/topics/claude-compact-usage/requirements.md` L32、L35
  - **风险**：基线事实表中两处数字与字段枚举不准确，影响后续实现和验收对照基线的可信度。
  - **依据**：在冻结语料快照 `20261210T042849`（`MANIFEST.sha256` SHA-256 `9896ea95a19f687476c760c3b415d88dbabbc62a022943af77a5b467d9c44060`）上独立只读复核：
    1. L32 写「快照附带的 AgentDeck 状态中，29 个会话都已有 Claude 用量」，但同表 L26 已载明 29 次 compact 仅分属 **8 个会话**；独立查询快照状态库得 `unique_compact_sessions=8, sessions_in_db=8, calls_sess_in_db=29, vec_match=0, rid_match=0`，系将按调用逐条累加的计数误写为会话数。
    2. L35 写「`api-request` 共 39320 条，`querySource` 只有 `sdk` 和 `repl_main_thread`，没有 `usage`」；独立统计主/子代理全部 JSONL 得 `api-request` 共 39320 条且均无 `usage`，但 `querySource` 实际含四种取值：`sdk`（34041）、`repl_main_thread`（4218）、`agent:builtin:general-purpose`（1048）、`agent:builtin:web-fetch`（13），仅主会话前两项之和为 38259。
  - **建议修复**：将 L32 改为「29 次 compact 所属的 8 个会话在附带状态中均已有 Claude 用量」，将 L35 补全四种 `querySource` 取值（或明确区分主会话 38259 条与子代理 1061 条）。
  - 处置：OPEN

#### 🟡 建议改进

- 暂无独立 P3 项；关闭上述 P1/P2 发现后即可进入复评。

#### 🟢 优点

- 问题界定与非目标边界清晰，明确禁止从 `cost-state` 差额或 `compact_boundary` 推算、禁止将组内或混合残差分摊至单次调用/模型/日期/费用、禁止把调研计数当作补扫承诺或收费依据，严格贴合版本契约 A4。
- 冻结语料的核心结构与核账计数经独立复核完全吻合：10 个 `.record` 文件、82 行、41/41 同文件配对、29 次 compact（模型 17/10/2、版本 12/17、四列合计 117744/392829/12918328/51912、与普通/子代理 JSONL 0 重叠）、105 条压缩边界（89/16，旧版 76/新版 29）及四类分布 17/6/3/3 与对照 61/6/0 均准确无误。
- 验收章节要求从原始 `.record` 独立列出预期并与剔除 `.record` 的基线比对净增量，从口径上防范了「全部 compact 被丢弃仍通过」的漏洞。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（只读），逐条对照 v0.11.0 版本契约（T8、A1、A4）、2026-12-19 用户决策记录、基线 `24b081e1ee789595abe661b077a5c3151a28bf27` 源码、冻结语料 `20261210T042849` 独立脚本复核及 T1/T2 上游草稿。
- **Reviewed state**：分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`（未提交草稿）：
  - `docs/topics/claude-compact-usage/requirements.md`：`a216cf0c59f336128da5ab024d8864c352422c68`
  - `docs/topics/claude-compact-usage/architecture.md`：`c0125bb9abacca0aa24e6f783c10c663b543c36e`
  - `docs/topics/claude-compact-usage/tasks.md`：`668d891f892a92244f4e8abd5e8df9e5cc949f69`
- **证据命令与退出码**：
  - `git hash-object docs/topics/claude-compact-usage/{requirements,architecture,tasks}.md`（exit 0，三项 blob 一致）
  - `python3 scripts/check-docs.py`（exit 0，结构检查通过，不代表语义 PASS 或 CE 认证）
  - `bash scripts/check-topic-docs.sh claude-compact-usage`（exit 0）
  - 冻结语料 `20261210T042849` 独立只读计数与四类核账复核脚本（exit 0）
- **未覆盖范围**：本轮为设计文档只读评审，未运行 Go/Swift 测试套件，未接触真实 `~/.claude` 或 `~/.agentdeck`，未写入 Beads 或 CEv1；R2–R4 本机分时调研数据（27 文件 / 66 次）非冻结快照，未复测。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [CCU-R2-F2](architecture.md#ccu-r2-f2)（P1，引用，处置：OPEN）。`docs/topics/claude-compact-usage/requirements.md:51`、`:99`、`:127` 应区分等量接管与有独立证据的更正。直接以端点内最后可见且四列不同的助手记录替换，会降低已证计量。
- [CCU-R2-F5](architecture.md#ccu-r2-f5)（P1，引用，处置：OPEN）。`docs/topics/claude-compact-usage/requirements.md:83`、`:99`、`:131` 需明确现存普通来源完整读过但仍有无法排除的缺请求号重叠时如何暂缓和重判。

#### 🟡 建议改进

本轮其余要求没有独立发现。

#### 🟢 优点

- D1–D4 已落为固定规则，补读范围、数据保留、计价和报表口径有明确边界。
- A4 要求以原始记录生成独立预期，并在独立账本中剔除目标请求的全部副本。冻结快照四类分布为 17/6/3/3，且 29 次 compact 有非零用量记录。每类实际选入可计样本并逐项核对，全部丢弃、重复计量和顶层与迭代相加都会导致差异。

#### 📝 总结

- 评审者与方法。同一 Codex harness 的全新冷上下文只读复评，实际模型 GPT-6.2 Sol（high），与修复者 GPT-6.3 Astra 不同。按正式首轮记录逐项核对，通过版本 A1/A4、T1/T2 当前草稿、基线源码、冻结快照与脱敏核账表检查反例。
- Reviewed state。分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交候选。
  - `docs/topics/claude-compact-usage/requirements.md` `0553699093110ce72a50e6ce0ed486d6680d278b`
  - `docs/topics/claude-compact-usage/architecture.md` `36ac78abd3e9ad14b21928191ce9d9e0eac13c07`
  - `docs/topics/claude-compact-usage/tasks.md` `5863b34b05a99399d11a94b9a2b20e282305e346`
- 证据命令与退出码。`git hash-object docs/topics/claude-compact-usage/{requirements,architecture,tasks}.md` 与 `git rev-parse HEAD`、`git branch --show-current` 均退出 0，匹配派发值。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出 0，检查目标工作树的文档结构。`git show --format= --name-only e385e969 bff3569f` 及脱敏核账表 `jq` 读取均退出 0。冻结账本检查首次在 WAL 存在断言处退出 1，改用 `python3 -I` 聚合字段与 SQLite `mode=ro`、`PRAGMA query_only=ON` 检查，退出 0。另一轮 `python3 -I` 仅复核助手请求号及重复快照结构，退出 0。两轮均只输出计数；冻结清单 SHA-256 与候选记载相同。
- 未覆盖范围。未执行 Go、Swift/Xcode 或真实运行验收，未重测非冻结本机调研的 27 文件与 66 次，未访问实际客户端或 AgentDeck 状态，未写 Beads、CEv1 或仓库；本记录只评审设计，待实现后验证运行时行为。

#### 上轮发现处置

- **CCU-R1-F1 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:112`、`:134–143` 固定 D1–D4，并把 2026-12-19 用户决策的主控转述写入出处；原先的备选分支和等待条件已移除。
- **CCU-R1-F2 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:83`、`:112` 要求首扫、新建和单次重建在稳定可读时同轮完成；`docs/topics/claude-compact-usage/architecture.md:130–133` 明确前置重放与失败重试。历史混合证明和新路径的边界分别见 [CCU-R2-F3](architecture.md#ccu-r2-f3) 和 [CCU-R2-F6](architecture.md#ccu-r2-f6)。
- **CCU-R1-F4 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:104–108` 已把删除、移走、截断、删行、改写和原键恢复纳入保留规则。不同值的旧副本风险见 [CCU-R2-F4](architecture.md#ccu-r2-f4)。
- **CCU-R1-F6 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:82`、`:97–99` 明确 RFC3339Nano 拒绝、同模型合并、按普通助手归并后比较及差异诊断；跨捕获端点的证据边界见 [CCU-R2-F2](architecture.md#ccu-r2-f2)。
- **CCU-R1-F7 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:32–36` 与只读复核一致。29 次调用属于 8 个已有 Claude 用量的会话，未发现重叠账本事件。API 记录共 39,320 条，四种来源分别为 34,041、4,218、1,048、13 条，无 `usage`。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

本轮无阻断发现。

#### 🟡 建议改进

本轮无新增发现。

#### 🟢 优点

- `docs/topics/claude-compact-usage/requirements.md:80–99` 以原始调用证据逐笔准入。唯一等量接管、独立证据更正和未决隔离分别定义，四类累计核账结果仅用于验收。
- `docs/topics/claude-compact-usage/requirements.md:104–112` 要求首扫补读全部现存伴随文件，并在来源移走、截断与恢复时保留既有贡献及原键排重。
- 冻结快照 `20261210T042849` 中，10 份文件的 29 次带用量调用全部通过结构准入，分属 8 个会话。扫描 4,918 份普通日志，8 个会话的 11,631 条助手用量行均有请求号，且与 compact 请求交集为 0。旧账本中这 8 个会话的 5,852 笔事件均有可见且同值的普通表示，缺失来源与 compact 请求号或四列命中均为 0。按文档规则，全部 29 次均可计，四列独立预期为 117,744／392,829／12,918,328／51,912。

#### 📝 总结

- 评审者与方法。同一 Codex harness 的全新独立冷会话，GPT-6.2 Sol（high），修复者使用 GPT-6.3 Astra。按版本 A1、A4、候选规则、正式上轮记录和独立语料计数逐项复评。
- Reviewed state：分支 `t3/claude-compact-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/claude-compact-usage/requirements.md` blob `8bab286cf87a5ef732f0cbcebb338f99036ec941`。
- 证据。`git hash-object`、`git diff --check`、`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 均退出 0。两项 `python3 -I -B -` 内联只读核验分别检查原始 JSONL 与带 WAL 的隔离账本副本，最终均退出 0。账本探针首次在连接清理时退出 1，修正后取得计数，以上使用修正后结果。
- 覆盖范围为文档和冻结样本的静态推导。产品实际入账、Go／Swift 套件、真实客户端状态和完成证据门禁均未验证。

#### 上轮发现处置

- **CCU-R2-F2 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:51`、`:97–99`、`:127` 规定异量或部分回复保留旧量，只有可复验的独立证据允许更正，并要求逐次核对迟到、重启、补齐。
- **CCU-R2-F4 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:97`、`:128–130` 将路径择优限定于等值副本，旧副本无法覆盖已证新值。
- **CCU-R2-F5 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:82–86`、`:99`、`:131` 区分已证独立与未决重叠。双向到达都保留先计项，证据变化才重判。冻结样本没有同会话缺号或历史缺证阻挡 29 次调用。
- **CCU-R2-F6 — CLOSED**。`docs/topics/claude-compact-usage/requirements.md:83`、`:130` 要求同轮核实首见归档，归属不明的结果不能发布为完整。
