---
status: active
topic: telemetry-settlement-contention
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

##### TSC-R1-F1

- 严重度 P1。位置 `docs/topics/telemetry-settlement-contention/requirements.md:24–39`。
- 风险。已获批准的性能和交付决策仍以提案和待批准项呈现。后续可能按不同门槛执行，或误停在已经完成的审批上。小规模行的「两个指标」也未明确写者等待在首次和重复时各如何判定。
- 依据。`docs/topics/v0-11-0-contract/tasks.md:55–56,72` 要求按预先批准的目标验收并串行整合迁移。主控委派确认 2026-12-19 批准推荐门槛，并确定先验证非唯一索引、T2 迁移后接 I3、复用等价索引、切换前冻结基线。`docs/topics/telemetry-settlement-contention/tasks.md:9,59` 仍写成未满足的前置条件。
- 建议修复。登记批准和交付决定。按首次及重复分别明确结算和第二写者等待，固化代表档及压力档中位数改善至少 20% 和现有 p90 守门线，写清小规模各项的回退护栏，以及迁移中位数 ≤500 ms、p90 ≤1,000 ms。明确前三步的落地顺序和等价索引复用，保留未达门槛时交版本契约处置的路径。
- 处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- `docs/topics/telemetry-settlement-contention/requirements.md:17–22` 把历史保留、同值接管和有证更正分别列为接受条件，也明确了用删减来源重建空库时所缺的原始输入。整文件缺失与文件内删记录分开处理，已明确将后者的生产修复交 T2。
- I3 核心事务与 A5 整轮、A7 切换的职责边界明确。原扫描单 `ad-bug-scan-round-full-batches-on-any-change` 仍 OPEN，记录至少一次 `scan_usage` 的 `SQLITE_BUSY`，竞争方未定位。

#### 📝 总结

- 评审者与方法为独立 Codex Worker（gpt-6.2-sol，xhigh）。从指定工作树只读核对版本契约、相关专题草稿、源码及已有测量记录。
- Reviewed state 为 `t3/telemetry-settlement-contention`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `6ce422bcd2d0da20e5b7f0623018f37b648d2f79`，`architecture.md` 为 `03334813f41658b610c20bb1948500b073246346`，`tasks.md` 为 `29eb03b034810b5d04b3b579a5d8160ffb1f4c98`。
- `git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md` 与 `git rev-parse HEAD --abbrev-ref HEAD` 退出码均为 0。`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py` 退出码为 0，仅验证文档结构。
- 未运行 Go 或 Swift 测试，未重做测量，未访问真实 `~/.agentdeck`，未验证装配候选运行时或 CEv1。已有日志仅作设计证据。
- Beads 只读查询 `agentdeck-bd show ad-bug-scan-round-full-batches-on-any-change` 与 `agentdeck-bd show ad-v0-11-0-contract-assemble` 均返回 0。装配单可见评论确认全客户端删除保留规则。性能与迁移决策依据主控此次委派的明确转达。本轮可读评论未核到性能批准评论编号。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [TSC-R2-F1](architecture.md#tsc-r2-f1) 适用于 `docs/topics/telemetry-settlement-contention/requirements.md:19`。「未知旧行按 Codex 证据防重」与 T1 现行接口草稿（`空值不能作 Codex 证据` / `未知旧行不作证据`）直接冲突，须改为遵循 T1/T2 批准的客户端归属与逐观测替代判据，不将未知旧行作为 Codex 证据。

#### 🟡 建议改进

无。

#### 🟢 优点

- `docs/topics/telemetry-settlement-contention/requirements.md:24-39` 已完整登记 2026-12-19 用户批准的性能门槛与交付顺序：首次与重复结算及第二写者等待四项分列判定，代表档与压力档及冻结语料均固化中位数 ≥20% 改善与 p90 守门线，小规模档明确四项回退护栏，原规模迁移固定中位数 ≤500 ms、p90 ≤1,000 ms（至少 11 份独立副本），同时明确非唯一索引优先、串行迁移顺序、等价索引复用与未达标交版本契约裁决。
- `docs/topics/telemetry-settlement-contention/requirements.md:17-22` 保持全客户端不撤回原则，将整文件删除/移走、同源删行重读、同值权威接管、有独立证据的更正清晰拆分，并明示缺证扣量、重复计入或未解释差额阻断组合 A6 与 A1。
- 范围边界克制，明确 I3 不改 OTel 接收、准入、计价或来源账本，不将片段查询加速外推为整轮收益或历史 `SQLITE_BUSY` 根因。

#### 📝 总结

- 评审者与方法：独立 Antigravity Worker（Gemini Neon，High），冷上下文只读核对 `docs/topics/telemetry-settlement-contention/` 三份草稿、第 1 轮正式评审记录、版本契约 `docs/topics/v0-11-0-contract/tasks.md`、相邻专题草稿（T1、T2、T4）、仓库源码与既有测量说明。
- Reviewed state：分支 `t3/telemetry-settlement-contention`，基线 `HEAD` `24b081e1ee789595abe661b077a5c3151a28bf27`；`docs/topics/telemetry-settlement-contention/requirements.md` 为 `b3494d107275d6f94ac38a32c945fd9ac0348217`，`docs/topics/telemetry-settlement-contention/architecture.md` 为 `651a6c0a27fe8c5edf393c83f678ccd6d0c8c54f`，`docs/topics/telemetry-settlement-contention/tasks.md` 为 `1380ef5582ada3c86b7443cb1b7553a115bff3f7`。
- 证据命令与退出码：`git branch --show-current && git rev-parse HEAD`（退出码 0）、`git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md`（退出码 0，三份 blob 与目标一致）、`python3 scripts/check-docs.py`（退出码 0，仅结构检查）、`git diff --check`（退出码 0）。
- 未覆盖范围：未执行 Go 或 Swift 测试套件，未重跑测量，未访问真实 `~/.agentdeck`，未查询或写入 Beads 与 CEv1，未验证尚未实施的装配候选。

#### 上轮发现处置

- `TSC-R1-F1`：`CLOSED`。`docs/topics/telemetry-settlement-contention/requirements.md:24-39` 已将 2026-12-19 用户批准的四项指标门槛（8,656/124、12,510/141、冻结语料、12,510/3、原规模迁移与空间、500 行增删改、写者约束）以及非唯一索引优先、T1 → T2 → T8 两表 → I3 迁移顺序、等价索引复用和版本契约裁决路径落为正式交付目标，不再以待批提案呈现。

## Round 3 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- `docs/topics/telemetry-settlement-contention/requirements.md:13`、`docs/topics/telemetry-settlement-contention/requirements.md:17` 至 `docs/topics/telemetry-settlement-contention/requirements.md:22` 保留 T1 逐观测替代边界。来源缺失不扣既有用量。有证同值接管逐列净变化为零，有证更正单列差额。
- `docs/topics/telemetry-settlement-contention/requirements.md:26` 至 `docs/topics/telemetry-settlement-contention/requirements.md:39` 保留按档、按首次及重复分别判定的 20% 中位数目标、p90 上限、小档回退线及 500 ms／1,000 ms 迁移预算。A5 整轮与 A6 事务分别验收。
- `docs/topics/telemetry-settlement-contention/requirements.md:18` 已允许已证变更提交后仍返回身份待定，覆盖本轮架构与任务需澄清的行为。

#### 📝 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.2 Sol（high）。据主控派工，修复者使用 GPT-6.3 Astra。只读核对指定候选、前两轮正式记录、版本契约、相邻专题接口及基线源码。
- Reviewed state：分支 `t3/telemetry-settlement-contention`，基线 `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `1cee7bb4d187a56b734aea0560a63b5c390d3460`，`architecture.md` 为 `4bab48dc8fd96984743595017096d91bd7b3ce63`，`tasks.md` 为 `7534f83fc20715a35b4ffc06c349039ea8c996b5`。
- 证据命令与退出码：`git hash-object docs/topics/telemetry-settlement-contention/{requirements,architecture,tasks}.md`、`git rev-parse HEAD`、`git branch --show-current`、`python3 scripts/check-docs.py` 均为 0。结构检查仅确认文档结构。
- 未覆盖范围：Go 与 Swift 测试、实际 Xcode 启动、装配候选查询计划、测量重跑、真实 AgentDeck 状态及完成证据查询。

#### 上轮发现处置

- `TSC-R2-F1`（连带项）`CLOSED`。`docs/topics/telemetry-settlement-contention/requirements.md:13` 将归属谓词交给 T1/T2。`docs/topics/telemetry-settlement-contention/requirements.md:19` 排除未知旧行和其他客户端同号证据，允许满足准入与等待期的独立观测入账，与 `docs/topics/versioned-client-adapters/architecture.md:142` 至 `docs/topics/versioned-client-adapters/architecture.md:144` 一致。

## Round 4 — 2026-12-24

- 范围：只同步核心库迁移排号与次序的表述，不改其它要求、依赖、验收条件或任务范围。起因是一次跨专题的只读核对，发现各专题文档在 T2 新增任务 6a 之后没有同步。
- 现行排号（主控裁定，装配时以主控核定为准）：T1 42 → T2 基础步 43 → T8 两表 44 → T2 6a 45 → I3 仅在需要新增 DDL 时取实际前驱加一，现行排 46，否则不占号 → T7 取最后一个号。T2 6b、T3、T4、T6 不占号。各分支的号是具名常量的暂号。
- 执笔：OpenCode `openai/gpt-6.2-sol`（high）。评审：Antigravity `gemini-4-neon`（high），独立冷会话，不同 harness。
- 候选：HEAD `aa835c0a941ad24b1bb121dee9e698cee7846058`，文档 blob `b67b413584a657d2012c7c386e78869d275fa1e0`。
- 评审结论：PASS，评分 96/100。排号与算术逐条一致，三个专题之间互不矛盾；逐个 hunk 对照改前原文，没有改变含义的句子；与各分支的 schema 常量和迁移注册相符；引用的任务锚点都存在；没有把暂号写成不可变事实，也没有让人误以为 I3 一定占号。
- 发现：本文档无。
- 检查：`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh telemetry-settlement-contention`、`git diff --check` 均退出 0。未运行产品测试，本轮只覆盖文档表述。

Verdict: PASS
Completion gate: VERIFIED
