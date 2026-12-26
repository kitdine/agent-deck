---
status: active
topic: incremental-ingest
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6.5/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`II-R1-F1`** · **P1**（跨文档引用，全文见 [架构记录](architecture.md)）
  - **位置**：`docs/topics/incremental-ingest/requirements.md:17`、`docs/topics/incremental-ingest/requirements.md:59`
  - **说明**：第 17 行笼统保留“缺失来源既有冻结和撤回规则”，第 59 行正确性门槛缺少“来源删除或移走不撤回已计入用量、恢复后按原键只计一次”的全版本不变量，与 2026-12-19 真实用户决定冲突，详见 [架构记录](architecture.md) `II-R1-F1`。
  - 处置：OPEN

- **`II-R1-F6`** · **P2** · 2026-12-19 已批准性能目标仍标“待批准”，且 `tasks.md` 仍处于 `Draft: [ ]`
  - **位置**：`docs/topics/incremental-ingest/requirements.md:19`、`docs/topics/incremental-ingest/requirements.md:40-42`（联动 `docs/topics/incremental-ingest/tasks.md:12,14,40,44`）
  - **风险**：需求文档留有“待批准的验收提案”“待批准的 A5 目标”“备选方案”“批准前不跑候选优化实验”等未决边界表述，且 `tasks.md` 矩阵自身 `Draft` 未勾选并声明“以下为草案，不构成开发派发”，按文档流转规则无法进入 PASS 与后续派发。
  - **依据**：
    - Beads `ad-v0-11-0-contract-assemble` 2026-12-19 真实用户决定（已批准作者推荐的“要求实际提速”性能目标组：升级首扫完成 ≤ 0.85、CPU ≤ 0.90；未就绪单源完成 ≤ 0.85、CPU ≤ 0.95 且只跑一个正文批、最多两次发布；其余场景 ≤ 1.05）。
    - `docs/documentation-workflow.md:487-497`（`requirements.md` 不得保留 TBD 或未决边界，`tasks.md` 需 `Draft` 就绪并覆盖已批准边界）。
  - **建议修复**：在 `docs/topics/incremental-ingest/requirements.md:19,40-42` 定稿已获批的性能目标组，移除“待批准”“备选方案”“批准前不跑候选优化实验”表述并标注 2026-12-19 批准日期与来源 `ad-v0-11-0-contract-assemble`；在 `docs/topics/incremental-ingest/tasks.md:12,14,40,44` 同步移除性能目标待批前置条件，待本轮全部发现修复就绪后将 `tasks.md` 的 `Draft` 置为 `[x]` 并更新草案说明。
  - 处置：OPEN

- **`II-R1-F7`** · **P2** · A5“首次有效回调”提取脚本未校验预期今日数值或可用性，且就绪零变化口径存在歧义
  - **位置**：`docs/topics/incremental-ingest/requirements.md:25,29,34,42-50`
  - **风险**：
    1. `docs/topics/incremental-ingest/requirements.md:25` 声称“首次可见按订阅者首次收到预期今日数值计”，但基线汇总脚本 `summary.sh` 第 4 行仅执行 `awk '/^visible_us/&&!v++{print "first_us",$2}'`，只取首条 `visible_us` 回调而未校验 `Usage.Available` 或 `Usage.Tokens` 是否匹配预期值。本次 516 样本仅因合成哨兵恰在第 1 批且有正值而未暴露；若正式 A5（含完整语料、无今日用量或今日多批场景）沿用该提取法，候选版本发出一条未就绪或空值早期回调就会被误记为极快“首次可见”，破坏 A5 验收有效性。
    2. `docs/topics/incremental-ingest/requirements.md:29` 表格“就绪，零变化”的“今日首次回调秒”填 `1.001`，而 `docs/topics/incremental-ingest/requirements.md:34` 写“零变化已有数据显示时间为 0”，两处口径混用容易导致验收误读。
  - **依据**：
    - 基线脚本 `probe.go` 第 12 行（回调仅打印 `visible_us`、`SessionPrepared`、`UsageCoverage.Committed`、`Usage.Tokens`）与 `summary.sh` 第 4 行（`!v++` 无条件取第一条 `visible_us`）。
    - 基线记录 `warm0.txt`：`ready true` 读回已有快照即含 `input_tokens:40`、`output_tokens:2`，刷新回调 `visible_us 1000953`（1.001s），整轮结束 `done_us 1009618`（1.010s）。
  - **建议修复**：在 `docs/topics/incremental-ingest/requirements.md:25,34,52` 明确正式 A5 统计必须校验回调满足 `Usage.Available == true`（零值场景须先满足完整覆盖）且今日 Token 命中独立预期值后再计“首次有效回调”，不得仅取首条 `visible_us`；并在表注中明确区分“已有缓存读回显示时间（0）”与“本轮刷新后收到首个有效发布回调时间（`1.001`s）”。
  - 处置：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **基线版本与代码对照属实**：目标工作树 `HEAD`（`24b081e1ee789595abe661b077a5c3151a28bf27`）与标签 `v0.10.0`（`58d0134f4b620feb03554bea2406454cce8a712d`）在 `internal/`、`cmd/`、`go.mod`、`vendor/` 下无任何差异，与 `docs/topics/incremental-ingest/requirements.md:11` 一致。
- **原扫描单复现结论有数据与代码支持**：核对基线文件 `summary.txt`、`paired1.txt`、`cold0.txt`、`warm1.txt`，`paired1`（未就绪，追加 173 字节）为 `read_bytes=173`、10 批（`usage=11` 扣 1 次 `FinalizeInventory`）、11 次 `publication.commit`、127 个事务标记（回滚 2）、`imported=1`、`session.skipped=515`、完成 `2.449`s（`2449102` us）、CPU `1.707`s（`1707029000` ns）；`cold0`（未就绪，零变化）为 `read_bytes=0`、1 元数据批（`usage=2`）、2 次发布、72 个事务标记（回滚 1）、`imported=0`、`session.skipped=516`、完成 `1.511`s（`1511059` us）、CPU `1.436`s（`1436100000` ns），差值恰为 9 批、9 次发布、55 个事务标记；`warm1`（已就绪，追加 173 字节）仅 1 批 1 次发布、96 个事务标记、`imported=1`、`session.skipped=515`，排除全正文重读，与 `internal/scanruntime/scanruntime.go:1185`、`internal/scanruntime/serving.go:279-292` 代码行为吻合。
- **计时覆盖与局限披露诚实**：核查 `probe.go`（`ScopeBoth`）与 `internal/scanruntime/scanruntime.go:1126,1759`、`internal/scanruntime/serving.go:428-496`，`done_us` 完整覆盖清单收尾、遥测结算与最终发布；文档如实标注每格 `n=1`、启动 1 分钟负载 `26.74`–`34.17`（来自 `upgrade.load` `31.22`、`warm0.load`/`warm1.load`/`paired1.load` `26.74`、`cold0.load` `34.17`），以及 `sizes.txt` 中 256 个压缩文件 `13329529` 字节未计入 `scan.end` `read_bytes`（3 个普通 Codex 共 `435609` 字节加今日 `294` 字节恰为 `upgrade` 的 `435903` 字节），并安排了预热、至少 5 组交替配对、完整冻结语料及 v0.10.0 直升对照。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（只读），Antigravity `gemini-4-neon` high，请求 `v0110-t2-design-review-01`；文档作者为 Codex `gpt-6.3-astra`。对照版本契约、2026-12-19 真实用户两项决定、现行源码、基线脚本与原始输出及文档规范逐项核实。
- **Reviewed state**：
  - 分支：`t3/incremental-ingest-design`
  - 基线 HEAD：`24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/incremental-ingest/requirements.md`：`0e7460bb17df6134190481a3fecd2c33692143b6`
  - `docs/topics/incremental-ingest/architecture.md`：`3b3413280c0d5b21cc49ee3affca8676be3a3713`
  - `docs/topics/incremental-ingest/tasks.md`：`8cb5add398efad84e516683583c62b0e183d838e`
- **证据命令与退出码**（全部只读）：
  1. `git rev-parse`/`status`/`hash-object` 三文档核对 + `python3 scripts/check-docs.py`（输出 `Document structural checks passed; no semantic PASS or CE gate is certified.`）+ 只读 `agentdeck-bd show`（`ad-ingest-redesign`、`ad-bug-scan-round-full-batches-on-any-change`、`ad-v0-11-0-contract-assemble`）+ 基线目录列出 — 退出码 `0`。
  2. 基线 `sizes.txt`/`*.txt`/`*.load` 读取、`git diff --stat v0.10.0..HEAD -- internal cmd go.mod vendor`、`fd` 文件清单与 `rg` schema 41 引用检索 — 退出码 `0`。
  3. 跨仓 `compatibleCoreSchema`/`maximumSupportedCoreSchema`/`CurrentSchemaVersion` 检索 — 退出码 `0`。
  4. `internal/{usage,session,store,ingest,scanruntime,telemetry}` 关键符号与 `tasks.md` 既有测试名检索 — 退出码 `0`。
  5. `git show --stat e385e969 bff3569f` 与 `AcquireMaintenance`/`retainMissing`/`migrateSessionSchema` 检索 — 退出码 `0`。
  6. `source_domain_checkpoints` DDL 定位（首次查 `migrations.go`/`store.go` 无匹配退出码 `1`，随后在 `internal/store/` 命中 `internal/store/serving_generation.go:75` 退出码 `0`）。
  7. `ReadRollout` 调用点、`perftrace.PublicationCommit`/`ScanEnd` 埋点与 `tasks.md` 测试正则核验 — 退出码 `0`。
- **未覆盖范围**：按验证预算未运行任何 Go/Swift 测试套件，未重做性能基线测量，未直接读取并行起草中的 T1/I3/T4 专题草稿文档，未访问真实 `~/.agentdeck`。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9.0/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

无

#### 🟡 建议改进

无

#### 🟢 优点

- **全版本不撤回规则与正确性门槛完整落位**：`docs/topics/incremental-ingest/requirements.md:19,62` 明确写入 2026-12-19 全版本产品决定（所有客户端整源删除、移走、库内会话/消息删除、文件内删行、截短、重写缺项均永久保留已计入用量，恢复后按原键只计一次，仅移除确认缺失的搜索投影，原子完成有证据的原位更正与跨来源接管排重），并将“删除前独立账本加已证明更正”的预期构造纳入 A1 正确性门槛。
- **A5 已批准目标与首次有效回调判定严谨**：`docs/topics/incremental-ingest/requirements.md:46-58` 定稿用户批准的“要求实际提速”目标组（升级首扫完成 ≤ 0.85、CPU ≤ 0.90；未就绪单源完成 ≤ 0.85、CPU ≤ 0.95、单正文批、最多两次发布、事务标记 ≤ 90%；其余场景 ≤ 1.05），移除全部待批与备选表述；同时明确正式 A5 必须校验单调时钟、轮次、代际、业务日、`Usage.Available == true` 及全天完整预期各 Token 列精确命中（全零需完整覆盖），严禁多批取首批小计或沿用旧 `summary.sh`，并分别以同一门槛独立验收 v0.9.0 跨级与 v0.10.0 直升。
- **基线数据与原扫描单复现事实经二次核对属实**：逐项核验隔离基线记录（`sample.txt`、`sizes.txt`、`summary.txt`、`probe.go`、`summary.sh` 及五场景 `*.txt`、`*.load`），样本清单 SHA-256 `f0f8a6a627303adbeb05cd07c62a3b9cacb556bc4defb5240566e3547ddadbbe`、五场景读字节/批数/发布/事务/回滚/CPU/首次回调/完成秒、负载 `26.74–34.17`、压缩存储字节 `13329529` 与 `upgrade` 的会话跳过 `256`、用量 `replaced 260` 均完全吻合；已清晰区分就绪零变化的已有缓存显示等待（0）与本轮刷新回调（`1.001`s）。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker（只读），Antigravity `Gemini Neon (XHigh)`。逐条复核第 1 轮发现 `II-R1-F1`、`II-R1-F6`、`II-R1-F7`，对照版本契约 `docs/topics/v0-11-0-contract/tasks.md`、2026-12-19 真实用户决定、现行源码、隔离基线数据及相邻专题草稿接口，独立评估 A5 测法与正确性门槛。
- **Reviewed state**：
  - 分支：`t3/incremental-ingest-design`
  - 基线 HEAD：`24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/incremental-ingest/requirements.md`：`1a78d3b35da933310a200c37708984d3b50e947a`
  - `docs/topics/incremental-ingest/architecture.md`：`46e93f207ba591cdc400d64ec35719671e52cd1b`
  - `docs/topics/incremental-ingest/tasks.md`：`e330699f26457ffac8af1913824576b728bd89b0`
- **证据命令与退出码**（全部只读）：
  1. `git branch --show-current`、`git rev-parse HEAD`、`git hash-object` 三文档核对、`git status --short`、`python3 scripts/check-docs.py`（输出 `Document structural checks passed; no semantic PASS or CE gate is certified.`）、`git show --stat --oneline e385e969 bff3569f` 及基线目录列举 — 退出码 `0`。
  2. 只读核验隔离基线 `README.md`、`sample.txt`、`sizes.txt`、`summary.txt`、`probe.go`、`summary.sh`、`{upgrade,warm0,warm1,cold0,paired1}.{txt,load}` 及 `internal/{usage,session,store,ingest,scanruntime,telemetry,desktop,backup}`、`apps/macos` 相关源码与测试文件 — 退出码 `0`。
- **未覆盖范围**：按验证预算未运行 Go/Swift 测试套件，未重做性能测量，未访问真实 `~/.agentdeck` 或真实客户端目录，未修改仓库内任何文件。

#### 上轮发现处置

- **`II-R1-F1`** · **CLOSED**：`docs/topics/incremental-ingest/requirements.md:19,62` 已删除“缺失来源既有冻结和撤回规则”的笼统保留表述，明确写入 2026-12-19 全版本所有客户端已计入用量永久保留、仅移除确认缺失的搜索投影、恢复按原键只计一次、有证据原位更正与跨来源接管原子完成等规则，并在正确性门槛中补齐删除账本预期与全场景覆盖；关联架构新增机制引入的新问题另记于 [架构记录](architecture.md) `II-R2-F2`。
- **`II-R1-F6`** · **CLOSED**：`docs/topics/incremental-ingest/requirements.md:46-58` 已定稿 2026-12-19 用户批准的“要求实际提速”目标组并标注来源评论 `19da1a2b-2578-5853-8168-85ed1864b5d9`，移除全部“待批准”“备选方案”及未定边界表述，与 `docs/topics/incremental-ingest/tasks.md:12,38` 同步收敛。
- **`II-R1-F7`** · **CLOSED**：`docs/topics/incremental-ingest/requirements.md:26,36,48` 已明确历史基线表仅取首条 `visible_us` 且未采集 `Usage.Available` 不能作正式判定，明确区分就绪零变化的已有缓存显示等待（0）与本轮首个刷新回调（`1.001`s），并规定正式 A5 必须按完整预期值、`Usage.Available == true`、代际与业务日（预期全零需完整覆盖）严格判定首次有效回调，禁用旧 `summary.sh`。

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

- 指定 blob 与上轮通过版本一致。`docs/topics/incremental-ingest/requirements.md:19` 与 `:62` 继续要求全端保留已计用量、按原键恢复、仅以证据更正或接管。架构的待核终态保持旧量，待核项仍阻断 A1，未放宽逐笔核对。
- `docs/topics/incremental-ingest/requirements.md:46-58` 的五场景目标、首个有效回调、零值完整覆盖及固定起点配对仍适用。本轮发现指向实现或验收计划，需求门槛维持上轮裁定。

#### 📝 总结

- 评审者与方法：T3 Code 的 Codex harness 全新冷会话，`gpt-6.2-sol`（`xhigh`），与作者同 harness、不同模型（作者为 `gpt-6.3-astra`）。只读核对候选、上轮正式记录、基线源码及相邻接口。
- Reviewed state：基线 `24b081e1ee789595abe661b077a5c3151a28bf27`。`requirements.md` 为 `1a78d3b35da933310a200c37708984d3b50e947a`，`architecture.md` 为 `3fff2a1a7e23efb80f1b45a256756896c57611cc`，`tasks.md` 为 `0fdc92468c8893b73ff40ea054b65ec50adcf2c3`。
- 证据命令：在指定工作树执行 `git hash-object docs/topics/incremental-ingest/{requirements,architecture,tasks}.md`、`git rev-parse HEAD`、`git branch --show-current`，退出码均为 0。`python3 scripts/check-docs.py` 退出 0，仅验证现有仓库文档结构。
- 未覆盖范围：Go、Swift 与原生 XCTest、实际双库迁移及混版部署、双库锁竞争计时、语料重放与性能复测均未执行。未访问真实状态或客户端目录，未写仓库、Beads 或 CEv1。

#### 上轮发现处置

第 2 轮本文件无开放发现。`II-R1-F1`、`II-R1-F6`、`II-R1-F7` 沿用第 2 轮 CLOSED。

## Round 4 — 2026-12-24

### 📋 文档评审

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 📝 总结

- Reviewed state：HEAD `549acab9435c53408e6fe5cda08ead7bcbaf87b2`，`docs/topics/incremental-ingest/requirements.md` blob `9543f9d371e175ca1483d67d2781cfed8f038a09`。
- 起因。同步 `opencode-support` 的设计修订，新增三行，Round 3 通过的其余内容未改。
- 评审者与方法。执笔为 Codex `gpt-6.2-sol`，`high`。评审为 Claude `claude-opus-5-6`，`high`，与执笔不同 harness。三次核对同步差异，本文档每次都通过，第一次之后未再改动。只读，未运行产品测试。
- 发现。本文档无发现。同轮架构与任务文档的发现及处置见各自记录。
- 证据。`git hash-object`、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh incremental-ingest`、`git diff --check` 均退出 0。
- 范围限制。未核对 `claude-compact-usage`、I3、`quota-stability` 的文档。
