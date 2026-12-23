---
status: active
topic: versioned-client-adapters
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **VCA-R1-F1 · P1**　位置 `requirements.md:46,63,87-95,142-151`。四项决定仍可被当成待选方案，任务执行者可取消格式提示或继续删除缩短文件的历史。
  - 依据 `requirements.md:14,54-63,106-107`。
  - 建议修复　按主控转达的决定锁定 D1、D2 为 A，标明 D3、D4 由主控定 A。清除 architecture.md:204,304,318、两份 UX 第 8 行及 tasks.md:20,50-57,129 的反向分支。
  - 处置：OPEN

- **VCA-R1-F2 · P1**　位置 `requirements.md:46,59-64,107`。把 rollout 写成唯一事实源并把同会话互斥一概视为等额接管。只有 OTel 已计 10 时，随后只有元数据、没有等价用量的同线程检查点也能命中证据；按旧行为退出会变成 0，无法满足 AC5。
  - 依据 `internal/store/telemetry.go:484-489`、`internal/store/telemetry_ownership.go:120-130`、`docs/specs/cli-design.md:1950-1951`。
  - 建议修复　区分会话互斥和同笔替代，明确缺失、部分、数值不同的替代证据如何保留、配对或更正，双向到达均验算，并给 I3 同一等价基线。
  - 处置：OPEN

#### 🟡 建议改进

- **VCA-R1-F3 · P3**　位置 `requirements.md:126,132`。总版本数和缺请求号记录的最大最小版本不能证明全部 15 版均缺号。文件级共现也不能证明逐条内容相同或首次引入版本。
  - 依据 `scripts/claude_stats.py:42,64（测量脚本）`、`scripts/codex_items.py:29-53（测量脚本）`、`architecture.md:200`。
  - 建议修复　限定为已测的版本范围、831 个文件中 829 个共现，保留 AC10 双写夹具。
  - 处置：OPEN

#### 🟢 优点

排除配置、扩展、Hook 和 Memories 自动关联。来源及事件分项与测量汇总相符。

#### 📝 总结

独立评审者为 Codex GPT-6.3 Astra，medium。采用冷上下文静态对照、数据流追踪和反例推演。上述问题修订后需复评。

Reviewed state 为 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，目录 `docs/topics/versioned-client-adapters/`。

- `requirements.md` 1c6e833f007134af648cb24868ad3d45aa11bc72
- `architecture.md` f3d6925917cfdf997eb1749aff8da51b6366eb0b
- `ux/cli.md` 4bddb25f7b61e3a101c110994e285f3af480b1db
- `ux/menubar-health.md` 6faa309959b2d6fbe856a35129b54c4226bff0ab
- `tasks.md` d5c72c6ac4662f7be3ea9061f2d4f6e89f5d9264

`git hash-object` 核对上述五份文件，退出码 0，全部匹配。`python3 scripts/check-docs.py` 退出码 0，仅证实结构。核对版本契约、下游草稿、仓库源码及作者脱敏测量汇总，未重跑采样、测试套件、原型或原生渲染，未访问真实状态及客户端数据，未执行 CEv1 门禁。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [VCA-R2-F1](architecture.md) · P1　位置 `docs/topics/versioned-client-adapters/requirements.md:65`。本文要求「对每笔已计量的 OTel 观测，只有同笔且完整等额的 JSONL 才能原子接管。未覆盖的继续计入」，但基准抽样中 193 个 Codex rollout 有 76 个仅含旧式 `token_count`（无 `response_id` 或 `request_id`），且现行 OTel 解码亦允许空 `response_id`。未界定同线程存在无法按笔配对的旧式 JSONL 用量时如何与「未覆盖继续计入」衔接，会与第 64 行禁止新旧相加产生冲突。处置：OPEN

#### 🟡 建议改进

无额外建议。

#### 🟢 优点

- D1–D4 四项决定已全部锁定，无反向分支或待选表述，范围边界与版本契约 T1 行及排除项一致。
- 「不撤回规则」明确区分撤回、接管与更正三类语义，并将其限定在用量域、保留会话搜索索引的现行移除规则。
- 测量表中的全部数字经逐项对照测量汇总核实吻合，Claude 缺 `requestId` 的版本范围与 Codex `item_completed` 文件级共现的表述均已收紧到证据边界内。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker，Antigravity / Gemini 4 Neon（XHigh），未参与起草或修复。采用逐条复核第 1 轮发现、代码与测量汇总交叉验证、数据流与反例推演以及下游接口对照。
- Reviewed state：分支 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：
  - `docs/topics/versioned-client-adapters/requirements.md` `cd7a079e033d3026939dd4ffeafad96631e0d1c8`
  - `docs/topics/versioned-client-adapters/architecture.md` `735ac8718cbc1766b040a3aeaa4230997803b202`
  - `docs/topics/versioned-client-adapters/ux/cli.md` `b684c214fd0b2853d0c0f083a16573c30707c7c2`
  - `docs/topics/versioned-client-adapters/ux/menubar-health.md` `2b04b01eb6c88fdfc14cdadb53a1d0de42d4c4ca`
  - `docs/topics/versioned-client-adapters/tasks.md` `477dc479098b781cebc319287b729442c14e3635`
- 证据命令与退出码：`git hash-object` 核对 5 份文档均匹配（退出码 0）；`git diff --check`（退出码 0）；`python3 scripts/check-docs.py`（退出码 0，仅结构校验）；`bash scripts/check-topic-docs.sh versioned-client-adapters`（退出码 0）。
- 未覆盖范围：未执行 Go 或 Xcode 测试套件，未重跑冻结语料测量脚本，未访问真实状态目录或客户端目录，未执行 CEv1 门禁。

#### 上轮发现处置

- **VCA-R1-F1**：CLOSED。`docs/topics/versioned-client-adapters/requirements.md:88-97` 已将 D1–D4 全部锁定为执行规则，并在 `architecture.md`、两份 UX 与 `tasks.md` 中清除了待选方案与反向分支。
- **VCA-R1-F2**：CLOSED。`docs/topics/versioned-client-adapters/requirements.md:65-69,108,149` 已不再将 rollout 视为唯一事实源或把纯元数据检查点视为等额接管，明确了缺失、部分、冲突与双向验算要求及 I3 等价基线。新引入的旧式无 `response_id` 配对盲区另记为 `VCA-R2-F1`。
- **VCA-R1-F3**：CLOSED。`docs/topics/versioned-client-adapters/requirements.md:130,136` 已按测量脚本结果精确限定为「缺号样本最小、最大版本为 2.1.322、2.1.341，全部样本共 15 版，未统计逐版缺号数」及「831 个文件中 829 个共现，仅证明文件级共现，不能推定逐条等价或首次出现版本」。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **VCA-R2-F1 · P1**　`docs/topics/versioned-client-adapters/requirements.md:62-64,107-111` 引用的替代判据仍未说明，正常的无 ID 重复观测何时可以结束防重处理，以及已有无 ID 遥测时同一执行线程的后续独立调用如何继续计入。详见本轮架构复评同号项。处置：OPEN

#### 🟡 建议改进

- **VCA-R3-F1 · P2**　`docs/topics/versioned-client-adapters/requirements.md:145` 的全量重叠统计按账单会话关联，漏掉归入其他会话的执行线程。
  - 真实触发场景。Codex 子线程执行、父会话记账。`internal/store/telemetry.go:428-431` 特别区分两者。冻结语料实际命中 172 个执行线程、1,398 条 `jsonl_owned` 观测。
  - 风险。把按 `usage_events.session_id` 算出的 370 个会话、25,238 条观测当成全部执行线程重叠，遗漏的恰好是可能错误放行第二份用量的子线程。该数值不能作为 T1 或 I3 的完整执行线程对照。
  - 依据。沿用同一 schema 40 旧式正用量键过滤，先按 `e.source_path=s.path` 关联 `usage_source_files`，分别按去重的小写 `e.session_id` 和 `s.thread_id` 匹配遥测线程。后者命中 542 个线程、26,636 条 `jsonl_owned`，前者是其中的 370 个。仅命中后者的 172 个线程全部存在不同的账单会话号。两种算法均命中 2 个线程的 2 条 `pending`，均未命中 `otel_owned`。这是结构共现，不能证明逐笔等价。纯旧式文件与这三种观测交集为零的结论仍成立。
  - 建议修复。保留原数并标为账单会话口径，补列按已验证来源执行线程关联的结果。任务 4 增加子线程归父账单的无 ID 对照，防止只按账单会话取证。
  - 处置：OPEN

#### 🟢 优点

- `docs/topics/versioned-client-adapters/requirements.md:52-65,87-90` 明确全客户端删除保留、接管与有证更正的边界，保留新增格式原因。
- `docs/topics/versioned-client-adapters/requirements.md:139-154` 区分结构行、执行笔数和单快照局限。按文件统计的 879、76,812 和 76,771 均可复现。

#### 📝 总结

- 评审者与方法。同一 Codex harness 全新冷会话，`gpt-6.3-astra`、`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。静态复评需求、架构、任务与版本 A1/A2，审计计数脚本和 SQL，并以隔离克隆独立重算。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/versioned-client-adapters/requirements.md` blob `d8b7273ed3cfcb051fbfdac701295fe65628350c`。冻结快照 `20261210T042849` 清单 SHA-256 `9896ea95a19f687476c760c3b415d88dbabbc62a022943af77a5b467d9c44060`。
- 证据。`git hash-object`、`shasum -a 256`、`python3 -B -` 结构归约、`sqlite3 -readonly` 分组复核、`python3 scripts/check-docs.py` 和 `git diff --check` 最终均退出 0。一次辅助查询因两表同名列退出 1，去掉无关列后按执行线程和账单会话分组核实。读取核心库及匹配 WAL、2,305 个 rollout，仅输出计数。无 ID 三态观测合计 27,048 条。纯旧式 879 个线程中 854 个按来源线程命中旧账正用量键，全部 879 个均无三态遥测交集。
- 未覆盖范围。未执行 v0.10.0 升级、生产归约器、Go、Xcode、原生验收或 CEv1。未读取真实客户端或状态目录。schema 40 统计不代表版本联合验收。

#### 上轮发现处置

- **VCA-R2-F1：OPEN**。`docs/topics/versioned-client-adapters/requirements.md:64,111,145` 已规定无 ID 冲突保留与抑制，但交给 `docs/topics/versioned-client-adapters/architecture.md:142-146,367` 的判据仍会把普通防重与需要部分覆盖的未决冲突混用，亦未定义无 ID 遥测先入账后可证明独立的续写边界。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：9/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- `docs/topics/versioned-client-adapters/requirements.md:52-65,107-116` 把来源删除、同笔等额换主和有证更正分别验算。未计观测可以终结防重，已有贡献须保留。仅有元数据不能替代已计用量。
- 第 145–147 行把日志行、已计事实、执行线程和账单会话分开。以来源线程定位子线程，不用父会话的同号事实证明子线程已计。

#### 📝 总结

- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/versioned-client-adapters/requirements.md` blob `ae15f4c42fbdd2975c3468ab2284a36fc2eae22d`。
- 评审者与方法。Codex 独立冷会话，`gpt-6.3-astra`，`xhigh`。复评未提交的设计稿，核对本轮改动、前轮发现及相关代码。两份已通过的 UX 稿仅核对内容标识，未重评。
- 范围限制。指定工作树未含 v0.11.0 版本契约及 T2、T3、T8、I3 的专题正文。按本次给定的产品规则、T1 文档集及本树实现核对接口，未认证下游实现或联合验收。未运行产品测试、访问真实安装或查询 CEv1。
- 证据。用 `scripts/real-corpus.sh clone 20261210T042849 … --with-state` 克隆冻结库，另用 `cp -c` 复制配对的 v0.9.0 稳定基准。两份核心库均为 schema 40。用 `sqlite3 -readonly` 按 `e.source_path=s.path` 关联 Codex 正量旧键，排除 `codex:response:*`，分别以规范化的 `s.thread_id` 和 `e.session_id` 取去重集合，再按观测键核对两库。冻结原库共 27,048 条接收端观测，三种 ID 均空，均有接收时间、无原生事件时间。26,636 条已抑制，410 条有 OTel 实际贡献且没有对应的旧键正量执行，2 条待结算各命中 18、909 条正量事实。稳定库同键的两条待结算已转为已抑制，其余 27,046 条状态不变，不能以稳定库的 26,638 条替代原快照数。
- 独立流式统计配对来源克隆，按首个有效元数据取线程。2,305 个文件中 879 个纯旧式文件有 76,812 行无 ID 记录，其中 76,771 行有正量字段，41 行没有。与三态观测线程交集为零。相交的 542 个文件均有本线程正量原生记录。该结果只说明结构及候选范围，未将行数折算为执行笔数。
- 命令结果。`git hash-object`、`python3 scripts/check-docs.py`、`git diff --check`、克隆、Python 结构统计和最终只读 SQL 均退出 0。首次查询误用克隆根下的 `state`，退出 1，按脚本给出的 `home/.agentdeck` 改正后取得上述结果。临时克隆已清理。
- 结论。AC5 对应架构第 140–163 行和任务 4、5。正向抑制和反向待核的预期能分别判定。快照未出现 OTel 先计后重叠的实例，反向续写仍须定向夹具验证。设计复评通过。

#### 上轮发现处置

- **VCA-R2-F1：CLOSED**。第 64、111 行明确正常抑制可完整覆盖，已计 OTel 不能因文件出现而撤出。架构第 144–154 行给出按观测键终结、逐项隔离和新回合放行条件，任务 4 覆盖两种顺序。
- **VCA-R3-F1：CLOSED**。第 147 行的执行线程口径为 542 个、26,636 条，账单会话口径为 370 个、25,238 条。独立复算仅命中执行线程的 172 个均有异号账单，共 1,398 条。任务 4 明列父账单不得代替子线程证据的反例。
- **VCA-R1-F1、VCA-R1-F2、VCA-R1-F3：维持 CLOSED**。D1–D4、不撤回边界和测量范围未回退。
