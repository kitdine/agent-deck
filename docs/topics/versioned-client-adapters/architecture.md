---
status: active
created: 2026-12-19
updated: 2026-12-29
---

# 版本化客户端适配：架构

本文规定来源身份、格式登记、游标、重放和去重的契约，以及 T2、T3、T8 消费这些契约的接口。需求见 [requirements.md](requirements.md)。下文的 Go 片段是接口草图，名字和包位置是约定，签名细节由实现任务定稿。

## 现状核对

以下是基线 `main` `24b081e1` 上已读过的代码事实。

### 来源键和客户端

- 用量来源表 `usage_source_files` 以 `path` 为主键，没有客户端列（[migrations.go](../../../internal/store/migrations.go#L42)）。会话来源表 `session_sources` 以 `source_path` 为主键，同样没有客户端列（[store.go](../../../internal/store/store.go#L85)）。清单检查点 `source_domain_checkpoints` 以 `(inventory_id, source_path)` 为键（[serving_generation.go](../../../internal/store/serving_generation.go#L75)）。
- 客户端靠三种办法推断：路径落在哪个发现根下（[ingest.go](../../../internal/ingest/ingest.go#L215-L238) 的 `discoveryRoots` 与 `SourceClient`）；身份以 `agy:` 开头（`ingest.IsAntigravitySourceIdentity`）；路径以 `otel:` 开头（[telemetry.go](../../../internal/store/telemetry.go#L16)）。
- 已有四种键的拼写：绝对路径；Antigravity 会话在第一个原生根下的主日志路径，与实际所在的根无关（`antigravityLogicalPath`）；`otel:<observation_key>` 与 `otel:<client>/<session>`；会话库里的合成路径 `agentdeck://replace-documents`（[session.go](../../../internal/session/session.go#L34-L35)）。

### 只按会话号关联来源行的读取点

| 位置 | 用途 | 现状 |
| --- | --- | --- |
| [telemetry.go](../../../internal/store/telemetry.go#L484-L486) | 判断某 Codex 线程有没有 JSONL 证据 | 第二个子句查 `usage_source_files` 只比会话号和非 `otel:` 路径 |
| [usage.go](../../../internal/usage/usage.go#L2647) 与 [第 2653 行](../../../internal/usage/usage.go#L2653) | 取会话起始时间写入 `usage_sessions` | Codex 与 Claude 分支只比会话号。Antigravity 分支已用 `identity LIKE 'agy:%'` 限定 |

归属还有三条路径，必须一起改。直接查询未命中时还会查归一化集合，[telemetry_ownership.go](../../../internal/store/telemetry_ownership.go#L173-L201) 从非遥测行的 `thread_id` 和路径推断 UUID，另有无检查点事件的路径分支。写入端 [触发器](../../../internal/store/telemetry.go#L69-L83) 和 [显式调用](../../../internal/usage/usage.go#L1832) 可以整线程撤出，[retractTelemetryThread](../../../internal/store/telemetry_ownership.go#L120) 遍历 pending 与 otel_owned。旧行为可把仅有元数据的检查点当作替代证据，违反 D2。以下替代判据同时约束导入、扫描发布和周期结算。

`ingest.SourceClient`、`DiscoveredSourceGone` 按发现根处理文件。逻辑键必须在调用这些路径函数前按种类分派。

### 版本

- 用量域：`ParserVersion = 16`（[usage.go](../../../internal/usage/usage.go#L79)）。`usageParserOutdated` 判定过期的条件是「不等于当前，且客户端是 Codex，或版本小于 9，或版本不小于当前」（[codex_signals.go](../../../internal/usage/codex_signals.go#L15-L17)）。所以 Claude 和 Antigravity 的来源在 9 至 16 之间都算当前，只提高全局版本不会让它们重读。
- `factsOnlyUpgrade` 让非 Codex 的版本 8 和 Claude 的版本 7 走「只补事实」的升级（[codex_signals.go](../../../internal/usage/codex_signals.go#L19-L21)）。`replayParserVersion = -1` 标记「下次见到时整源重读」。
- 会话域：`ParserVersion = 6`，Codex 用 `CodexTreeParserVersion = 7`，由 `sourceParserVersion(client)` 选择（[session.go](../../../internal/session/session.go#L31-L43)）。
- Antigravity：`antigravityReaderVersion = 6` 是游标键的一部分，改它会让每个 Antigravity 来源重读一次。用量域复用旧游标还要求来源行的版本等于当前全局版本（[antigravity.go](../../../internal/usage/antigravity.go#L93)）。

### 记录键

| 客户端 | 记录键 | 位置 |
| --- | --- | --- |
| Claude | `claude:<session>:<message.id>` | [usage.go](../../../internal/usage/usage.go#L2439) |
| Codex 旧式 | `codex:<session>:<turn>:<hash>`，散列时间戳、模型和两份用量快照 | [usage.go](../../../internal/usage/usage.go#L2299-L2311) |
| Codex 原生响应 | `codex:response:…`，由响应账本管理 | [codex_response_ledger.go](../../../internal/usage/codex_response_ledger.go#L71) |
| Antigravity | `sha256("antigravity" \0 conversation \0 step)` | `ingest.AntigravityEventKey` |
| Codex OTel | `otel:<observation_key>` | [telemetry.go](../../../internal/store/telemetry.go#L601) |

### 内容重置时的删除

`publishPrepared` 在重置时执行 `DELETE FROM usage_events WHERE source_path=? AND event_key NOT GLOB 'codex:response:*'`，再写入重读得到的事件（[usage.go](../../../internal/usage/usage.go#L1954-L1957)）。来源被改写后不再出现的记录，其事件就此消失。[lookupUsageEventSQL](../../../internal/usage/ingestion_statements.go#L13) 把缺行或 changed_at 为负的持有者视为无主。原生响应另走 [publishCodexResponses](../../../internal/usage/codex_response_ledger.go#L356-L400)、`retireMissingCodexRepresentations` 和 [publishCodexLedger](../../../internal/usage/codex_response_ledger.go#L510-L519)，剔除表示后可删除无候选的旧行。

### 来源问题的词表

原因由 `readFailureReason` 产生，共七种文件类原因，另有 `source_proof_unverifiable`（[source_failure.go](../../../internal/ingest/source_failure.go#L103-L123)）。分类为 `codex_active`、`codex_archive`、`claude_project`，其余归 `transcript`。桌面端对分类和原因各有一个集合（[DesktopWire.swift](../../../apps/macos/AgentDeckShared/DesktopWire.swift#L1806-L1826)），由 Go 导出的 `desktop/fixtures/v1/health-vocabulary.json` 与之核对，新原因同步加入两端集合。文案在 [DesktopCopy.swift](../../../apps/macos/AgentDeckApp/DesktopCopy.swift#L425-L439)，没有专门文案的原因显示通用句「The file could not be read.」。

### 额度

Antigravity 已有按版本和响应结构的能力登记（`registeredAntigravityProfiles`，[antigravity_capability.go](../../../internal/quota/antigravity_capability.go#L52-L56)），准入看响应结构而不是版本号。Claude 的文本解析在形态不符时返回 `shape_invalid`。Codex 的额度读取有自己的失败分类。三者之间没有共用的登记。

## 身份层次

```text
客户端  ──┬── 容器（被观测的物理单位：一个文件，或一个数据库加它的边车文件）
          │       └── 逻辑来源（游标、重放和归属的单位，由来源键标识）
          │               └── 记录（去重的单位，由记录键标识）
          └── 会话（客户端 + 会话号）
```

### 客户端

新的叶子包 `internal/sourceid` 持有封闭的客户端集合。它不依赖项目内其他包，`ingest`、`store`、`usage`、`session`、`scanruntime`、`telemetry` 都可以引用。

```go
package sourceid

type Client string

const (
    Codex       Client = "codex"
    Claude      Client = "claude"
    Antigravity Client = "antigravity"
    OpenCode    Client = "opencode" // 常量由本专题保留，适配器由 T3 登记
)
```

客户端只有在登记了至少一种格式之后才算「已启用」。`--client` 之类的取值校验和展示名单由引入该客户端的专题负责，本专题不统一那些名单。

### 来源种类

| 种类 | 含义 | 现有或计划的使用者 |
| --- | --- | --- |
| `transcript` | 一个追加式记录文件，明文或压缩是同一来源的两种表示 | Codex rollout、Claude 项目 JSONL |
| `conversation` | 跨多个根的一个逻辑会话，由日志和摘要库共同决定 | Antigravity |
| `telemetry` | 遥测观测或由它投影出的会话 | Codex OTel |
| `db-session` | 客户端数据库里的一个逻辑会话 | OpenCode（T3） |
| `sidecar` | 绑定到某个会话的伴随记录文件 | Claude 模型调用记录（T8） |

### 来源键

来源键是持久化在现有键列里的字符串。现有行不改写。

```text
来源键   = 路径形 | 保留形 | 逻辑形
路径形   = 以 "/" 开头的绝对逻辑路径                 transcript、conversation、sidecar
保留形   = "otel:" …  |  "agentdeck://" …  |  "detached:" …
逻辑形   = 客户端 ":" 种类 ":" 定位符                 db-session 及以后没有独立文件的来源
定位符   = 段 { ":" 段 }，段只含 [A-Za-z0-9._~-]，整键不超过 512 字节
```

- 三种形互不相交：路径形以 `/` 开头；保留形的三个前缀不是客户端名；逻辑形以已登记的客户端名加冒号开头。
- 路径形不携带客户端和种类。它们来自来源行上的列，旧行按[回填规则](#持久化)推出。
- 逻辑形的定位符不得含用户目录、用户名或用户自取的目录名。客户端自己的会话号可以出现，它本来就存为会话号。容器用持久的库谱系 ID 表示，固定槽名和路径都不能单独标识一个库。OpenCode 的容器段改用槽内唯一的持久记账 `L`，它不含路径，也不表示是哪一份库，见 [OpenCode 的单槽登记与两条轴](#opencode-的单槽登记与两条轴)。这延续了现行契约对 ACP 实例目录名的处理。
- `detached:<client>:<hex>` 是脱离来源的事件所用的键，见[不撤回与脱离](#不撤回与脱离)。它没有对应的来源行。

不把现有行改成逻辑形，理由是代价和兼容性。基准库有 8,656 行来源和 201,973 条事件带路径，会话库的全文索引逐文档带 `source_path`，库文件 5.5 GB。`session list` 与 `session show` 的 JSON 还公开了 `source_path` 字段。改写这些行会拉长升级，与 T2 的目标相反，也会改动已发布的输出。

```go
type Kind string

type Key struct {
    Client Client
    Kind   Kind
    Stored string // 持久化的拼写
}

func PathKey(client Client, kind Kind, logicalPath string) Key
func LogicalKey(client Client, kind Kind, segments ...string) (Key, error)
func Detached(key Key) Key
// ParseStored 由持久化拼写和来源行上的列还原 Key。列为空时按回填规则推断，
// 推不出时返回 ok=false，调用方按「未知客户端」处理。
func ParseStored(stored string, row RowIdentity) (key Key, ok bool)
```

### 会话身份

业务会话按（客户端，会话号）区分。数据库会话号编码库谱系和本地号，OpenCode 编码的是槽内记账 `L` 和原生会话 ID，展示可用本地号。`usage_sessions`、`telemetry_sessions` 按客户端和会话号识别，`session_metadata` 的物理主键为 `(source_path, client, session_id)`。起始时间聚合同时限定客户端和会话号，未知旧行不参与。路径推断只用于已验证的发现根。

### 遥测替代判据

等待期、有限库存门槛、遥测准入和 Memories 独立计量沿用[主线](../../../internal/store/telemetry.go#L419-L437)。先用[现行 rollout 归约器](../../../internal/usage/codex_rollout.go#L584-L609) 排除继承、Guardian 请求投影、零量、旧式累计重复和原生双写。仅对归约后的计量事实与准入遥测比较。

1. 以规范**执行线程**为范围。活跃 JSONL 事实证据来自 `e.source_path = s.path`、`e.client='codex'`、`s.client='codex'`、`s.source_kind='transcript'`、规范 `s.thread_id` 和已计执行谓词。以父会话记账的子线程仍归自己的 `thread_id`；`e.session_id` 只用于记账。孤儿或脱离事实从已保存的执行证明取线程。未知客户端、文件名、元数据、零量和旧观测标志都不能提供已计执行证据。
2. 先按同一执行线程中唯一匹配的非空原生响应 ID 或已证一对一请求映射判同笔。模型、记账日与各计量列完整等价才原子接管，另证修订才更正。不同的完整执行身份，或下节已证明不相交的执行范围，可独立计入。身份空缺不能按金额、时间接近、写入顺序或下一个回合 ID 凑匹配。
3. 对其余可能重叠的无 ID 观测，若已有正量 JSONL 执行、OTel 尚无贡献，沿用主线抑制 OTel；同轮双方都尚未入账时先按现行规则提交 JSONL，再按同一判据处理 OTel。按 observation_key 条件写观测的 `state=jsonl_owned, reason=jsonl_overlap_suppressed`，无 OTel 事件或贡献，不写等价映射。该键达到防重终态，扫描覆盖可以完整。旧 `jsonl_owned` 原样保留。两类观测均跳过后续归属比较，仅作投递幂等，来源消失、重放、重启、解析修订及无关证据变化均不复开。只有针对该观测的直接更正证据才走逐笔更正，不能按线程批量复开。后来新观测单独判断，已证独立的观测仍走原准入。
4. OTel 已计且缺证时保留其贡献，应用下节的范围比较。能证明同笔的等价项或更正按第 2 条提交，有重叠可能的新增 JSONL 项进入[待核](#逐笔合并)。待核后仍用已计 OTel 证据比较后续行，直到有逐笔证明接管。未计候选和终态抑制观测均不形成新的覆盖边界。待核只影响计量未明项，已验证读取照常推进。
5. T1 移除整线程撤销触发器与直接撤出路径，导入、扫描发布和周期结算共用以上判据。按 observation_key 和 event_key 条件持久化，在一事务内换主并重算会话及报表。仅有元数据或分页缺口时，满足原等待期和库存条件且没有潜在重叠执行的 OTel 照常计量。

#### 无 ID 的续写边界

按每条已计而未被接管的无 ID OTel 观测比较。已验证本机 receiver 在 journal drain 写入的首次 `received_at` 是该次完成的因果上界，延迟投递只会把上界推迟。`record_at` 缺失可用这条上界；`observed_at`、导入时刻、文件 mtime 和扫描顺序不足以建立同一时间基准。用本机同一受信时间基准上的原生 `task_started.payload.started_at` 作为拥有回合开始的下界，沿用 [Codex 的秒精度](../../../internal/usage/codex_rollout.go#L446-L464)，按秒的起点作保守下界。格式登记的续写证明以接收器 `source=receiver` 与当前状态根下的本机发现证明确认本地来源。rollout 必须是当前已确认的本机原生来源，有原生回合号和同回合 `turn_context`，通过所有者、继承边界及已提交字节前缀校验，排除导入、重写、复制回放及同回合补写。时间证据取原生开始字段和首次本地接收上界，逐项保存来源定位、回合和已证范围，不能取观察时间或外层日志重新打的时间。此判据依赖本机生产者和 receiver 的同一 UTC 时基在该区间没有回拨或重置。存在时基冲突、同秒无法严格分开、时间缺失或本机来源无法确认时保持待核；异源导入不应用此时间判据。该规则用开始和接收的因果先后排除同一执行，不能从时间靠近证明同一执行。

- 对候选回合，开始下界须严格晚于仍可能覆盖它的每条已计无 ID 观测的接收上界。可以使用这些观测的最大有效上界，缺有效上界的观测仍列入疑义集合。若有别的逐笔执行身份或经验证的不交叠范围证明，按它排除对应观测，再对剩余集合比较。两种证据都不足的候选只关联未能排除的旧观测。
- 原生记录还须有归约器确认的执行线程、回合和本次响应向量。旧式只提交归约后可证落在该新回合的本次用量，或起止锚点均在已证独立范围的连续累计差。已有 `last_token_usage` 必须是合法本次向量并与主线归约出的该行计量一致，跨回合累计跳变、断点或继承不得整段当成新增。用量不明的第一行仍待核；后续行在获得独立的本次向量或连续的区间端点时正常提交。已读原始累计状态随游标推进，不把待核量加回后续差值。
- A 已由无 ID OTel 计入，随后 rollout 补 A 且写 B，再纯追加 C。A 的时间范围未排除重叠则保留 OTel、暂缓 JSONL A，只有补到逐笔证据才接管或证成独立。B、C 若有核实的新回合开始和各自可用的本次用量证据，首次各入账一次。无变化或重启不把 A 的部分覆盖转嫁到 B、C，也不重读 A。若 B 的用量跨越未知断点，则仅暂缓该段，C 仍可独立入账。无法取得时间或身份边界时保留旧量和不可判候选，不承诺凭完全相同输入推回执行笔数。

| 同线程夹具 | 预期 |
| --- | --- |
| 元数据或已知缺页，OTel A=10 | 无其他可能重叠用量时计 A=10 |
| A=6、B=4，身份完整且不同，仅有 A 的等价 JSONL | JSONL A=6，OTel B=4。补齐 B 后仍为 10 |
| A=10 对 A=12 | 先计值保留，另一候选待核；证明 12 为更正后收敛到 12 |
| JSONL A、B 已计，无 ID OTel A 到达，随后 JSONL 追加 C | 观测达抑制终态，覆盖可完整。C 独立入账，重启后无重复结算 |
| OTel A=10 先计，JSONL 补 A、写 B=4，再追加 C=3 | A 仍待核，若 B、C 的开始和本次向量已证，依次为 14、17；A 消歧后覆盖恢复。无变化和重启保持同一结果 |
| A=10 已按证据接管；删文件、重放、恢复 | 一笔 10，配对证明阻止再计 |

### 记录身份

- 记录键必须落在客户端的命名空间里。新适配器的记录键以 `<client>:` 开头，Claude 伴随记录的专用前缀见 T8。Antigravity 的散列键把客户端名散列在内，视为已在命名空间里。
- 相同内容、相同执行身份必须跨偏移和副本产生相同键。原生稳定键族包括 Claude message.id、Antigravity Step、已证谱系内的数据库主键；Codex 原生响应另带执行范围。OpenCode 用槽内稳定前缀 `L` 加原生消息主键，跨可读的替换库和恢复的备份去重，不要求证明是同一份库。同键异值只在可信修订时间严格较新时替换，水位不足的异值保留已计历史。旧式 Codex 累计散列标为可漂移键族，旧式记录没有稳定请求 ID。
- Claude 主日志的记录键保持（会话，消息号）。requestId 不进入键：9,055 行用量没有它，而在已测且有号的记录里未见一对多或多对一（见需求的测量表）。requestId 可以作为 T8 做跨来源配对的辅助证据，是否持久化由 T8 决定。

### 记录族与证明接口

`UsageFamily` 给每条记录返回族、StableKey/DriftingKey 及可规范化的执行定位（客户端、规范执行线程、记账会话、可证范围、原生身份若有）。`CompareUsage` 只用经过验证的有限输入证明，返回 `SameExecution`、`Independent` 或 `Unproven` 及结构化证据引用。空缺钩子对异键默认 `Unproven`。T1 提供类型、`FindCommittedUsage(ctx, scope)` 和对照规则。scope 必须含客户端、规范会话、记录族与已知锚点或有限范围，查询返回符合边界的已提交活跃与脱离事实、规范键、计量和类型化证明引用；适配器提供族与证明（T8 补请求配对与归档）。T1 的类型、`FindCommittedUsage` 与对照规则有直接测试：`internal/ingest/replay_test.go` 校验 `CompareUsage` 的默认结论，`internal/usage/format_registry_test.go` 在临时 SQLite 库上查询已提交的活跃与脱离事实，契约套件另以假适配器覆盖三种结论。只有数据库来源的快照与写入集成在任务 9、9a 用假结果和事务替身验收。本专题内文件来源仍走任务 4、5 在原写路上的比较，即逐笔合并、原生响应账本和待核，`FindCommittedUsage` 与 `CompareUsage` 在本专题没有生产调用方。数据库来源的持久逐笔写入口归 T2 `incremental-ingest` 任务 6a、6b 交付，按该专题的设计只接受带原生稳定主键的记录、异键之间不作比较；本句在版本装配时按 T2 的实际交付同步。任何入口都不能只按新旧键不同就推断独立。所有证明限制为脱敏身份、Token、记录摘要和已证范围，不保存原文。

## 格式登记

登记放在 `internal/ingest`，因为发现、读取和失败分类都在那里。

```go
package ingest

type Domain string // "usage" 或 "session"

type Format struct {
    ID        string            // 例如 "codex-rollout/v1"
    Client    sourceid.Client
    Kind      sourceid.Kind
    Recognize func(StructuralEvidence) Verdict // 增量归约结构证据
    RecognizerVersion int
    Domains []Domain
    FullOnChange bool
    UsageFamily func(FactIdentity) RecordFamily
    CompareUsage func(prior, next FactIdentity, proof UsageEvidence) UsageRelation
    Revisions map[Domain]Revision
    Category  func(sourceid.Key) string // 来源问题的分类
    Display   func(home string, key sourceid.Key) string
    Gone      func(Probe, sourceid.Key) bool // 来源是否确已消失
}

type Revision struct {
    Current         int
    CompatibleSince int          // 不低于它的已存修订无需重放
    Steps           []ReplayStep // 更早修订的升级办法
}

type Verdict int // Recognized、Empty、Unrecognized、Undecided
type UsageRelation struct {
    Kind RelationKind // SameExecution、Independent、Unproven
    EvidenceRef string
}
```

### 按结构识别

只按结构判定，客户端版本不作准入条件。多个格式并存时按已登记的明确优先级选最具体的匹配，禁止因一个格式失败就否决其他格式。空格式旧行用默认格式复用原检查点，首次实际读取才取证，不为补格式号全量扫库。

沿用解码器的单行和解压限制。首批最多检查 64 条完整记录或 256 KiB 解码字节，先到为止；跨界行交现有流式解码器。仍无结论时随正常读取分批归约到首个有效证据或稳定 EOF，只保存有界的类型标志、计数和身份摘要。预算用尽不能判错。中止、读错和超限各走原失败路径。未判定前暂存输出，不发布前导记录。已判定来源的未知单行走原解析计数，追加保持已证前缀的格式，改写重新取证。

| 判定 | 条件与处理 |
| --- | --- |
| `Recognized` | 任一有效结构证据成立。前后异构行、未知类型或无用量都不抹掉它。Codex 结构识别与执行身份分开，仍等首条有效元数据确权，不从前导行猜执行人。 |
| `Empty` | 明文 JSONL 已到稳定 EOF，全文件为零字节或 JSON 空白（空格、Tab、CR、LF）。不报格式错误。保留旧事实，未识别过的来源保持空格式号，认证已读取这个空代的覆盖。 |
| `Undecided` | 尾部仍有可能补足结构的非空白半行，或取证尚未到稳定结尾。未完成记录不认证消费，增长或识别登记变化后续判。 |
| `Unrecognized` | 稳定结束，有完整可解码记录，所有格式均无有效结构且无待续证据。整源异构才报告，损坏压缩流等读取错误保留原分类。 |

明文空代沿用 [ReadRollout](../../../internal/ingest/rollout.go#L398-L415) 可在零字节正常收尾的边界。稳定且仅含已结束空白行时提交 `cursor == size`。若整文件是空白而末尾未换行，按空代的已验证字节上界认证覆盖，沿用已有尾部续写状态保存未换行的空白，增长后用续写合并或从头识别。不能将有 JSON 内容的半行当成空。库存正常完成后 [遥测有限库存门槛](../../../internal/store/telemetry.go#L274) 可推进。无效或空的压缩流仍沿用既有压缩错误分支。

### 现有格式

| 格式号 | 客户端 | 种类 | 结构条件 | 用量修订 | 会话修订 |
| --- | --- | --- | --- | --- | --- |
| `codex-rollout/v1` | codex | transcript | 首个有效 `session_meta.payload.id`，空缺时仅记账身份回退 `payload.session_id`，不得用旧字段捏造遥测线程。带结构化 payload 的已知 event_msg、response_item 可前导，不抢归属。仅有完整前导记录时，稳定 EOF 按已有无身份规则收尾，半条元数据留待续写 | 当前 16，兼容下限 16 | 7 |
| `claude-project-jsonl/v1` | claude | transcript | 现有 assistant/user 消息对象有合法角色或内容、可解析旧用量对象，或已知元数据类型带对应字段（如 custom-title 与 customTitle）。不要求 requestId，只有字符串 type 不够 | 当前 16，兼容下限 9 | 6 |
| `antigravity-transcript/v1` | antigravity | conversation | 沿用现行的日志形态识别 | 当前 16，兼容下限 9，另有读取版本 6 进入游标键 | 6 |
| `codex-otel/v1` | codex | telemetry | 沿用现行按族和完成事件形态的准入 | 不适用 | 6 |

修订号的初值就是现在的有效值，所以升级不触发任何重读。`usageParserOutdated`、`factsOnlyUpgrade` 和 `sourceParserVersion` 改为查登记，对每个客户端和 -1 至 17 的每个已存版本，新旧判定必须逐一相同。Antigravity 的读取版本和用量域的复用条件原样保留。

结构条件的具体写法由实现任务在冻结语料上验证：2,305 个 Codex 来源、4,918 个 Claude 来源和 120 个 Antigravity 来源必须零误报。

测量的 831 个文件中有 829 个同时出现 `item_completed` 和 `response_item/message`，不能由此推断引入版本或逐条等价。AC10 用同笔双写夹具分别断言文档和用量只出现一次；不新增仅凭 `item_completed` 或 `world_state` 的第二份投影。

### 无法识别的来源

- 该来源本轮不发布任何事实，不前进游标，覆盖标记为部分。它以前已计入的事实保持不变。
- 报告一条来源问题，原因是 `source_format_unrecognized`，分类用发现根的现有分类，不依赖已选格式。
- [现有缓存](../../../internal/ingest/source_failure.go#L184-L200) 的解码器和物理指纹外，加客户端、种类、域及排序后的全部候选格式 ID、识别版本、优先级和域修订的规范摘要。失败时还没有选中格式，不能只记默认格式。新增、移除或修改格式都会解缓存。两域独立，旧缓存缺字段须重新判断一次。
- 同指纹重用失败并继续报告部分覆盖，不反复读正文，不自行触发 watch 待重试。强制重放也先检查该判断，不能把缓存命中当成已成功重放。变化后重新识别，从头按保留历史核对，成功提交才清缓存和对应重放标记。空文件与半行不写死为无法识别。

## 游标

| 游标 | 适用种类 | 内容 |
| --- | --- | --- |
| 偏移游标 | transcript、sidecar | 解码后的字节偏移、前缀证明、物理代际，加适配器的解析状态。现有列不变 |
| 逻辑游标 | conversation、db-session | 一个由适配器定义的游标键，加不透明的适配器状态 |

现有适配器的存放位置不动，包括 Antigravity 把游标键放在 `turn_id` 列的做法。新适配器使用新增的 `adapter_cursor` 列。

所有游标共用这些不变量：

| 编号 | 不变量 |
| --- | --- |
| C1 | 游标绑定（来源键，物理代际，格式号，修订号）。任何一项不符时由适配器决定是追加、整源重放还是不可读。前缀未被证明时不得前进 |
| C2 | 游标和它对应的事实在同一事务里提交，粒度是一个逻辑来源 |
| C3 | 读取或提交失败时，游标和事实都留在上一次提交的状态 |
| C4 | 在同一已提交历史（含脱离、配对、更正证据）和同一最终输入下，增量与从头重放收敛。全新空库无法恢复已删事实，只对照共同可见项并单列保留历史 |
| C5 | 先求分域重放计划和依赖闭包。仅代际已证未变、检查点有效且无强制、恢复、修订或新证据的项可跳过正文。否则逐项验证，缺少廉价证明时重算快照投影 |
| C6 | `adapter_cursor` 是带版本的 JSON，不超过 64 KiB，不含原文、路径明细或凭据 |
| C7 | 数据库型来源的汇总值和明细必须出自同一个只读快照 |

OpenCode 把历史用量和当前对账分成两条轴，上述不变量按下表适用。其他来源不变。

| 编号 | OpenCode 的适用方式 |
| --- | --- |
| C1 | 历史续读位置绑定扫描代、文件对象、格式与重放代，以及本次的有限上界。对象不符时从头核对，已计事实保留 |
| C2 | 粒度是一个历史页，页内事实和续读位置同事务提交 |
| C3 | 失败只回滚当前页，已提交的页和位置保留 |
| C4 | 固定同一已观察历史、修订证据和最终输入再比较收敛。早先读到、后来在源里撤销的事实保留在历史中，不算不收敛 |
| C5 | 会话头部只用于选择要读的会话，并作为复用确认的条件之一。令牌相等、格式未变或存在历史游标，都不单独证明可以跳过 |
| C6 | 不变 |
| C7 | 当前累计 `C` 和当前明细 `A` 取自同一个读视图。最后一次成功的旧快照另列并标旧，不与新值拼接 |

### 数据库快照与覆盖

现有 [acceptDomainInventory](../../../internal/scanruntime/serving.go#L26-L41) 用 Size 作上界，[CommitSourceCoverage](../../../internal/store/source_coverage.go#L202) 接受两个字节端点。T1 在 `internal/ingest` 定义以下契约和假适配器，T2 在两库落表并接入生产调度，T3 提供真实快照和身份凭据。

```go
type LogicalMark struct {
    Key sourceid.Key
    Domain Domain
    Lineage, Generation, Revision, CapturedToken string
}
type ContainerCapture struct {
    Client sourceid.Client
    ContainerKey, FormatID string
    FormatRevision int
    Generation, ProjectionDigest string
    State LineageState // ObservedEmpty, FirstAdmission, KnownLineage
    Lineage string
    RegistrationVersion uint64
    ObjectProof, AdapterProof []byte
}
type DomainManifest struct {
    Domain Domain
    MemberCount int
    MembersDigest string
}
type LogicalSnapshot interface {
    Enumerate(context.Context, Domain, func(LogicalMark) error) (DomainManifest, error)
    Read(context.Context, LogicalMark, Cursor) (Prepared, error)
    Revalidate(context.Context, LogicalMark, Prepared) error
    RevalidateContainer(context.Context, ContainerCapture, DomainManifest) error
    Close() error
}
type DatabaseAdapter interface {
    Capture(context.Context, Container, CommittedRegistration) (LogicalSnapshot, ContainerCapture, error)
}
```

1. `Lineage` 为持久库身份，`Generation` 为本次一致快照代际。T3 以受信库标识或已证连续性映射不含路径的谱系段；别名、移动、恢复只有证明同库才复用。已证不同的替换库换谱系，来源、会话和事件键均隔离同号 ID。仅槽名、路径、大小、mtime、跨连接 data_version 或最大序号均不足。无法分辨换库与恢复时隔离候选，保留旧账、报告部分，不能自动新建谱系把备份再计一次。OpenCode 不适用本条的谱系证明和隔离，`Lineage` 取槽内记账 `L`，可读的替换库照常准入。
2. `Capture` 接收核心库按客户端和容器槽读回的已提交登记版本及历史证明。独立返回容器证据，即使本轮没有成员。`ObservedEmpty` 仅用于没有已分配谱系且无旧账、待恢复或登记冲突的已初始化空库，`Lineage` 为空。`FirstAdmission` 提交前只有候选 L，必须随首批成员一起条件提交。`KnownLineage` 包含已证的 L，允许成员数为零。T3 提供从实际打开对象核对的卷标识、文件对象号、出生时间组成的 `ObjectProof`，另有结构、同谱系连续性或首次准入的 `AdapterProof`，均有界、不含路径和正文。仅对象三项相同不够延续一个已计谱系。跨进程首批准入使用 T2 已提交登记及 T3 证明，不能用陌生空库覆盖旧账。OpenCode 的 `ObjectProof` 只核对本轮和续读范围，已有 `L` 时一律返回 `KnownLineage`，成员数可以为零。首入不要求先见过空库，也不比对以前的对象。若首个提交是历史页，槽登记、`L`、页内事实及续读位置同事务提交，直到本轮成员完成确认才写覆盖。已登记的空替换不能走首次空观测。
3. 同一只读视图含 WAL，枚举同轮、同代的各域成员。域由格式声明，`Enumerate` 只产生该域可处理的逻辑键（仅当前存活项，含恢复的原键）。用量专用来源如 T8 或只提供用量的数据库会话，在会话域无来源行、游标、检查点，不能伪造空记录。T3 只交付用量，不新增搜索正文；双域清单共享轮次和容器代际，逐域核对预期集合而非要求行数相同。假适配器另测双域均启用。调用方 T2 在枚举完整成功、谱系与域已确认后，用本地同一（客户端、谱系、域）的活跃键减存活集合识别缺席。缺席处理与该轮提交绑定，只在首次缺席时标记原行并保留历史，不给缺席键建本轮检查点。部分枚举、换库未证或取消不推断缺席。`Enumerate` 完整成功后返回域、存活成员数和摘要。摘要取按 Stored 字节排序的各（Stored、CapturedToken）长度前缀编码的 SHA-256。零项返回 0 和空输入的摘要，不造假成员。仅用量的适配器不为会话域登记容器覆盖。OpenCode 的历史清单和当前名单各取自一个完整读视图，绑定各自的生成号，完成状态不能互相代用。只有完整的当前名单能确认缺席。
4. 单项上界编码为 `v1:` 加小写 SHA-256 十六进制串。摘要输入按顺序为长度前缀（uint32 大端字节数）的 UTF-8 字段：客户端、谱系、快照代际、域、Stored 键、格式号、域修订十进制、逻辑修订及完整成员与各白名单字段规范投影摘要。T3 对变化、迟到、等长更新、删除均须敏感；无可靠标记则在快照内遍历稳定排序后的投影。令牌只比相等，不比大小。游标另含版本、逻辑续读位置与内容证明，不能单独证明覆盖。OpenCode 的令牌只证明本轮的工作资格，绑定客户端、容器槽、`L`、格式修订、域、Stored 键、轮次和捕获代，不含内容摘要。内容变化由会话头部、历史范围和当前读视图分别判断。
5. T2 的 `AcceptInventory` 按域保存 `bound_kind=logical`、非空 `captured_token`、空 `committed_token`，两个字节端点为 NULL。旧行保持 bytes。逻辑项在非空文件 size、cursor 和事件 source_offset 列用 -1 表示不适用，不参与 seek、删除或范围绑定。用量游标写 `usage_source_files.adapter_cursor`，会话逻辑游标由 T2 在会话库建立独立 `session_logical_cursors` 表，按 `source_key` 主键保存客户端、种类、格式、修订、谱系、已提交代际及 `adapter_cursor`，与会话投影和会话域覆盖同事务。不复用 `session_sources` 文件行，不让逻辑项走文件清理。
6. `Read` 只在捕获快照上读取到该上界，返回事实、下一游标与已验证令牌。未变项也须由当前快照证明旧游标可复用。`Capture/Enumerate/Read/Revalidate` 都受 context 取消约束。`Revalidate` 在提交前验证所用对象仍属捕获谱系（OpenCode 验证仍是本轮打开的文件对象），捕获视图有效，Prepared 的依赖和令牌来自捕获代。换库、读视图失效或损坏、取消、轮次或令牌不匹配时失败。同一库中不破坏旧读视图的后续 WAL 提交（包括追加和更新）属下一轮。当前轮按捕获上界提交，不要求新读视图的摘要等于旧视图。T2/T3 在收尾探知待核的新代后排下轮，不能把新代声明为已覆盖。T2 在事实事务内校验轮次、epoch、域、键、身份、类型与捕获令牌，条件更新恰好一行，写相等的提交令牌和 complete。零行、取消或失败回滚，释放快照，保留旧事实、游标与待重放标记。OpenCode 的中间历史页只推进事实和续读位置，成员行到末页或复用确认时才写提交令牌。
7. 发布前总要调用 `RevalidateContainer`，与成员复验分开。T3 查验当前容器槽解析的对象和捕获时已打开对象仍一致，原视图有效且该域 manifest 来自这次捕获。已知谱系还须同一 L 的持续证明，空观测须仍满足未分配谱系的首入前提。对象替换、读视图失效、无法复证连续性、取消、轮次或证据冲突均拒绝。OpenCode 不要求跨轮的持续证明，只核对本轮对象、登记版本、轮次和清单，轮内换了文件仍拒绝，下一轮按可读库正常接纳。保留原视图的同库后续 WAL 写入放行本轮，安排下轮捕获。T2 在核心库事务里按客户端、槽位、登记版本、轮次、epoch 和捕获代条件提交，要求恰好命中预期登记（无前态时条件插入）。首入时容器证明、域 manifest、谱系分配和首批事实、游标与该批覆盖在同一事务提交，整轮保持未完成，直到已证成员齐备再复验并收尾。收尾按该轮已接受的登记版本和捕获证据更新，不接受外轮换代。拒绝时回滚当前事务，保留以前提交的历史、游标与发布。零成员时首次空登记或已证同库的缺席差集、容器证明及完整空用量覆盖在一事务完结，无成员检查点或占位游标。
8. `FinishInventory` 和 `ReadSourceCoverage` 都核对当前头、epoch、已复验并提交的容器证据与域 manifest、集合与计数、逐项 complete 和非空令牌相等。零成员时仍要求已提交的复验证明和空集合摘要。跨域发布核对同轮同代、累计、历史和明细提交版本，整组就绪才切换。单域提交后崩溃，重启从持久化状态重捕、复证或重放，禁止拼接旧代。库不可读不推断成员删除。所有退出路径取消未完成工作并 Close。OpenCode 的历史覆盖和当前对账分别收尾，任一条轴完成都不推进另一条。空清单也独立复验。

#### OpenCode 的单槽登记与两条轴

2026-12-23 用户决定：标准位置上可读且结构受支持的 OpenCode 库自动计入，按记录键去重；大库分段读取，不设条数上限。依据是 T3 `opencode-support` 架构 `1b9d50dbc05912d65e3e617d72475d10bf2fe1d8` 的「来源准入与记账键」「分段读取与两条发布轴」「分页写入口合同」。本节只适用于 OpenCode，其他数据库型来源和文件来源仍按上面各条。

- **单槽登记。** 每个状态根、客户端、容器槽只有一个随机的 `L`，随首批事实提交生效，之后不更换，也不分配第二个。它是来源键、会话号和记录键的前缀，也是缺席差集、游标和重放的范围。换库、清空或恢复备份都沿用同一个 `L`，不产生「谱系未证」结果。改过原生 ID 的旧备份可能重复计一次，用户已接受。
- **物理对象。** 卷标识、文件对象号和出生时间只证明本轮各次读取来自同一个文件，并决定历史续读位置和复用收据是否仍有效。跨轮对象不同不影响准入，也不使已计事实失效。
- **历史页。** 每个历史扫描代固定一份会话清单，每个成员有自己的有限上界，按页提交事实和位置。单页失败不影响已提交的页。追加到上界之后的内容归后继代。完整历史清单不能判当前缺席；只在完整当前名单与容器复验通过时确认缺席，同时冻结该次以前的已计历史为留存。
- **成员确认。** 一个历史代可以跨多个扫描轮。旧轮的完成行不能移到新轮，须用确认收据给本轮的库存行签发完成。同一历史代内按已完成的范围收据确认；跨历史代还必须用本轮新取得的完整头部核对原头部摘要、上界和续读资格，全部相符才能零正文复用。换文件、已知恢复、强制重放、格式或 fork 证明变化都使旧收据失效。
- **当前定稿。** 每个会话在一个读视图里取得项目、累计、全部当前成员和明细，暂存完整后一次切换。失败或让出时保留最后一次成功的结果并标旧。历史页不改当前结果，当前定稿也不补历史覆盖。
- **接口。** `LogicalSnapshot` 和 `DatabaseAdapter` 的整成员签名不变。T3 任务 3 先用整成员接口接入固定槽 `L` 准入；3a 提供 OpenCode 专用的历史页、历史成员完成和当前定稿，不把它们当通用 `Prepared` 整成员结果。历史页带本轮令牌、读视图、范围和预期位置；历史成员完成确认本轮令牌及范围，当前定稿绑定单次读视图、当前清单和旧版指针。T2 6a/6b 提供写入口与事务验收，T1 任务 9a 用替身验收类型契约，T3 3a 对真实接口做组合验收。
- **会话域。** OpenCode 只有用量域，会话域没有容器覆盖、成员、游标或占位行。

## 重放

重放是按当前修订重新从来源推导事实。

| 类别 | 含义 |
| --- | --- |
| `None` | 不重放 |
| `FactsOnly` | 只为该来源已持有的事件补充事实，不重写事件、工具记录、信号、会话、运行绑定和归属 |
| `Full` | 从逻辑起点整源核对。通用来源在一个事务里完成，失败保留原状；OpenCode 按下述页提交和独立定稿 |

**OpenCode 的 `Full`。** 首次进入强制重放代时使以前的正文复用收据失效，从逻辑起点开始。按固定历史清单和
成员上界逐页提交已验证事实与续读位置；中断后同一重放代从持久位置继续，失败只回滚未提交的页。页不因缺席
撤回历史，也不把同键恢复计作新事实；同号可信严格较新时仍允许逐笔更正。当前结果取自一个读视图，只在定稿
事务中切换。历史覆盖按清单和成员分别确认；未完成时留下待重放证据，不用其它轴或旧轮完成行提前清除。本例外
只适用于 OpenCode 用量域，不改变其它来源的整源事务和回滚规则。

| 原因 | 触发 |
| --- | --- |
| `revision` | 已存修订低于兼容下限，或高于当前修订 |
| `mutation` | 内容被重置：截断、替换、改写 |
| `forced` | `usage rebuild` 或 `session rebuild` |
| `recovery` | 来源行带待重放标记，或失败缓存要求重读 |
| `evidence` | 后到的证据改变了已读部分的解释，例如 Codex 的继承边界或 Antigravity 的副本变化 |
| `takeover` | 另一种表示到达，需要重新判定归属 |

```go
type ReplayPlan struct {
    Class ReplayClass
    Reasons []ReplayReason
    Epoch uint64
}
func ReplayFor(row SourceRow, domain Domain, inputs ReplayInputs) ReplayPlan
func MarkReplay(ctx context.Context, tx *sql.Tx, key sourceid.Key, domain Domain, reason ReplayReason) error
func MarkSessionReplay(ctx context.Context, tx *sql.Tx, client sourceid.Client, sessionID string, domain Domain, reason ReplayReason) error

type ReplayStep struct {
    FromMin, FromMax int
    Class            ReplayClass
    // Select 可选。为空表示该格式的全部来源。非空时只重放它选中的来源，
    // 其余已证明不受影响且没有依赖的来源直接记为当前修订。
    Select func(SourceRow, DependencySet) bool
}
```

`ReplayInputs` 包含强制位、历史待办、修订步骤、内容证明与本轮证据差异。先把旧 -1 翻译成 recovery，再求所有命中原因的并集，固定顺序 forced、recovery、mutation、revision、evidence、takeover。取 Full > FactsOnly > None 最大值，只有纯补事实升级可选 FactsOnly。内容证明独立于原因，强制或升级不能掩盖截断。`Select` 未命中且已证明无依赖的项才可直接迁移版本。未齐或不可判不得跳过。

T1 按（客户端、规范会话、域）给出依赖枚举和按域发现过滤。T8 从已提交归属及本轮发现补齐主日志、重复副本和伴随文件的关联，声明 `sidecar` 的格式 `claude_model_calls`、仅 usage、变化即整读；不得将其送入会话搜索、信号或工具处理。选择器用该集合找有伴随文件或未决证据的会话，不从文件数推导重放数。T2 调度前合并两份清单，包括首次发现、缺失和待恢复键；用量域的 `MarkSessionReplay` 在核心库事务中登记会话待办，并对闭包逐键调用 `MarkReplay`。空集合保留会话待办，后发现时展开。跨格式联动必须有明确依赖。

事务中按域和目标幂等合并标记，同一待办重复请求不增代，新证据升代。失败、取消、缺失、缓存命中保留标记；所有依赖完成后才按捕获代条件清除，较晚请求不能丢。只因等待改键而登记的重放例外：等待来源确认消失、其待核一并清除时，该标记同时清除。T1 的持久接口只接受 `DomainUsage` 和核心库事务。传入 `DomainSession` 返回不支持，T1 会话域只保留既有强制重建、解析修订和已存来源检查点失效路径。T2 随会话库迁移建立会话域待办表后，在该库单独启用两个接口及空集合、按代清标。调用方按域分开传事务，跨域请求可幂等重派，两域无原子清标承诺。验收以两个 Claude 会话为例，只有 A 的迟到证据变化，重放 A 的主日志和伴随文件，B 与会话域读正文次数均为零。失败重启仍选 A，成功后再扫不读。

| 编号 | 不变量 |
| --- | --- |
| R1 | 对未变化的内容按同一修订重放，新增、更新、替换均为零，总量不变 |
| R2 | 通用来源以逻辑来源为原子单位。OpenCode 历史事实与续读位置按页原子提交，失败保留已经提交的页；当前定稿按会话原子切换，失败保留最后成功定稿 |
| R3 | 修订只作用于选中格式、域和有显式证据的依赖闭包 |
| R4 | 重放遵守[不撤回与脱离](#不撤回与脱离)：逐笔证明更正；单凭缺失、重放或修订变化不得删除事件 |
| R5 | 重放前后，仍由字节范围证明的精确运行绑定保持不变 |

## 去重边界

| 层次 | 规则 | 现状 |
| --- | --- | --- |
| 同一来源内 | 记录键唯一，重复出现只计一次 | 已有 |
| 同一客户端的多份副本 | 同键只有一个持有者。持有者按登记的优先顺序确定，持有者消失后由其他副本按同键接手 | 已有：Codex 的归档与活跃副本、Antigravity 的多根副本 |
| 同一客户端的不同表示 | 接管。两种表示配对后只留一笔，在同一事务里完成，总量不变 | Codex 双写配对、Guardian。JSONL 与 OTel 改为逐笔替代，T8 新增 Claude compact |
| 不同客户端 | 永不去重、永不接管、永不撤销 | 本专题补上 |

接管有两种合规的做法，由持有来源的专题选择。

1. **同键换主。** 两种表示推出同一个记录键，后到者按优先顺序接手持有权。总量自然不变。
2. **异键配对。** 两种表示的键不同时，配对成立的那个事务里退掉其中一个键，并保留可核对的配对依据。无法排除重叠又无法证明唯一配对时，冻结旧量、暂缓新候选，不按比例分摊。

## 不撤回与脱离

这一节实现需求里的[不撤回规则](requirements.md#不撤回规则)。

### 逐笔合并

本节的脱离改键用于适用的通用来源。OpenCode 已计事件留在原键和来源，确认缺席时只更新当前可见性与留存。

重放先读到经复验的上界，归约同源重复及同客户端副本，然后与持有集合、脱离历史和更正映射做差。`sourceMutated` 只提示风险，不能证明某笔该删除。整源缺失保留原键和用量，最后副本确已消失才删除可检索会话。库不可访问或清单不完整不能当作确认缺失。

1. 同键同值恢复或副本换主不新增。确认同键原位修订才按新值更新；旧备份、低优先级副本或空字段不能覆盖已证实的新值。完整改写或截断后缺席的记录改存 `detached:<client>:<原 Stored 键 SHA-256>`，保留事件键、时间、Token、模型、项目、计价及归属证据。恢复时按键找回，无需恢复原路径。工具和信号仍按来源重建。
2. 有原生身份的记录族按唯一请求、响应和执行范围或适配器原生主键证明同一执行。另证为较新修订时才能改量，等量接管仍比较各列。旧式无 ID 的 `token_count` 不从变化后的累计散列、时间或同回合单项匹配推断异键更正。只有现有 Codex 原生双写、下述已验证的修订重读或后来收到的独立证据能证明别名。旧键恢复复用别名映射。更正时旧键映射到规范新键，校验无环、无一对多、无跨端，旧键恢复只查当前规范项。

   Codex 用量解析修订升高并触发整源重读时，只有旧检查点的完整前缀摘要与本次捕获匹配，或无摘要的旧锚覆盖并验证整个前缀，才可据此按同来源、同字节偏移证明同一条旧式记录。目标记录须完整位于已证前缀，且该偏移的新旧两侧各只有一个旧式派生。旧侧只使用仍属该来源的已计记录，且旧键在本次重读中不再产出。纯旧式派生要求时间为同一时刻、模型和各计量列相等。原生双写须已配对，旧式半边时间为同一时刻、Token 列相符、其余缓存列为零、已知模型无冲突。原生响应仍须另行通过账本的等价接管判定。

   新键已计，或新旧任一键已为别名时，不应用本条改键。改键、旧键映射、关联事实与受影响会话汇总在同一事务提交，已验证的等价接管继续把旧键直接指向有效的已计键。旁处坏行或未完成尾行不取消目标记录已证明的等价，也不认证未消费范围。未覆盖整段前缀的尾锚、重放标记、未经证明的改写、不同偏移和跨来源均不能提供本条改键证明。已计量继续保留，可能与它重叠的新增候选按逐笔待核规则处理，直到取得独立证据。

   首次读取或整源重读 Codex 来源时，本次派生的旧式记录（含原生双写的旧式半边）若同时满足下列条件，则转待核，不与旧事实相加，也不据此改键：另一来源仍计有一条旧式事实，两者同回合、同一时刻，并满足上文对纯旧式或原生双写规定的模型与计量条件；两者会话不同，且旧会话由本来源的某条 `session_meta` 点名。增量追加不做这项比较。完全相同的副本先于旧键来源发布，或会话文件在旧版最后一次扫描与升级后首次扫描之间被归档改名，满足这些条件时只计一次。旧键来源随后完成改键时，为仍在等待的来源登记一次重放，该来源仍存在时由下一次扫描重读并按同键并入。旧键来源已消失时，旧事实与待核并存，覆盖保持 partial，直到文件回到原路径或取得其他独立证据。

   以下情形超出本条的覆盖范围，是已接受的残余，现行实现可能重复计量：升级前的外部改写使同一用量记录改变字节偏移；待核记录随原样副本在另一扫描路径重新出现，而该副本不满足上一段的条件。后者已知有三种：同会话的原生双写待核记录；改写后回合号变化的待核记录；来源含坏行、旧事实尚未脱离的同会话待核记录。会话不同而回合未变的待核副本满足上一段条件，不在此列，检查点只有旧尾锚的来源也包括在内。
3. 旧内容和修订同时变化时先对已证未变输入应用新修订，再合并差异。证据只能覆盖实际已验证的范围。旧式可能换键的比较限同客户端、同会话、受改写回合内两侧已证不变锚点夹出的区间，无锚点时限该受影响回合；确权不到回合时仅暂缓该不可分配的区间。跨删行断点的累计差额没有独立本次用量或可证连续边界时不虚分。可证独立的新回合、新键或连续后缀立即提交，不能因为旧回合缺一项而冻结整源。Codex 外部原地截短后跨轮追加的例外见 [T2 任务 12 的已知限制](../incremental-ingest/tasks.md#12-upgrade-parity--l2)。
4. 同一可复核区间出现不能消歧的候选时保留已计量、待核新增项。复用 T1 更正证据表，记录 `usage_evidence_conflict`、最小待核字段、范围、捕获代、修订及相关证据摘要。同一证据只归约一次。语义待核表示读取已完成。已读游标、独立事实、脱离和待核在同一事务提交，计量覆盖仍为 partial。覆盖账本以既有 `failed` 表示该来源本轮计量欠证但读取已终结，不让它堵住无关线程的遥测结算；失败读取或取消仍保持旧游标。报表沿用 `source_coverage_partial`。`usage diagnose --format json` 按原因给出待核计数，不公布键、路径或正文，不增 `scan`、`doctor` 或桌面来源问题的原因取值。未变扫描直接用已存结果，不自动 MarkReplay 或触发 watch 重试。纯追加处理已证后缀；相关内容、修订或证明改变时只重判受影响项，成功提交时清除。未解差异阻断 A1。
5. 归属、映射、请求事实、可证明的运行绑定、受影响的新旧会话汇总与报表失效、游标和覆盖在同一事务提交。跨来源配对须一起复验。成功后的相同重放净变零。

### 原生响应账本

`publishPrepared` 的通用路径排除 `codex:response:*`。任务 5 在 `publishCodexResponses`、`retireMissingCodexRepresentations`、`settleCodexResponse` 和 `publishCodexLedger` 复用逐笔合并原则。归约前同时取活跃表示和旧已计事实。因删除、移走或截短失去测量依据时，只有有证的等价承接或独立的更正能改变该事实。即使仍有 Guardian 或 raw proof，也不能把原有 measured 标志翻为 false。欠证保留原计量与归属，诊断记 `usage_evidence_conflict`，复用通用脱离与待核规则。

转历史的响应事件保持原 event_key、measured、向量、执行归属和请求事实，`source_path` 改为 `Detached(originalKey)`。原表示的已证摘要和执行范围保留供逐笔排重。`codexDigestsForSource` 同查原键、它的脱离键及 facts 中的已知表示；使用响应摘要复查该组，恢复同键或已证等价副本时复用旧事件并原子换主。历史执行为该执行范围提供排重证据，不成为活跃投票或独立新增量。Guardian 的 `len(executions)==0` 单独计量条件还须排除同一响应、执行范围内已计历史；范围无法消歧则保持该组旧量，诊断同上。已证独立的范围不受影响。差集删除前保护历史已计行，原键及异键恢复都不能复计。

原始 Guardian 缺少合法输入或输出会被 [observeExact](../../../internal/usage/codex_rollout.go#L709-L715) 拒收，不能造出 `Usage == nil` 的活跃候选。本版不给这种非法输入另建处理分支。测试使用主线可接纳的 Guardian（合法零量、冲突或请求关联不足）和 raw proof，分别覆盖原执行缺席但还有其他表示、转历史后的迟到 Guardian、原键恢复和副本等价接手。

## 持久化

T1 在核心 schema 增加一步，包含来源列、历史关联、待办和整线程撤销触发器的替换。

| 表 | 新列 | 含义 |
| --- | --- | --- |
| `usage_source_files` | `client TEXT` | 客户端。空值表示未知的旧行 |
| `usage_source_files` | `source_kind TEXT NOT NULL DEFAULT ''` | 来源种类 |
| `usage_source_files` | `format_id TEXT NOT NULL DEFAULT ''` | 最近一次识别出的格式号。空值按默认格式处理 |
| `usage_source_files` | `adapter_cursor TEXT NOT NULL DEFAULT ''` | 逻辑游标的适配器状态 |

同一步新增用量更正与接管证据表及按客户端、域、目标种类和目标键唯一的用量重放待办（原因集、证据摘要、代号）。任务 3 建表，任务 4 在同一迁移步骤替换整线程触发器并接通逐笔结算。T2 复用这些表。证据表以 `(client, kind, evidence_key)` 为主键，保存验证必需的结构和范围证明，不含原文。

- `kind=alias` 用旧事件键作为 evidence_key，存唯一 canonical_key，只有已经证实的更正或接管可写。历史脱离表示的证明用 `kind=detached` 和原事件键，保留已计事实、范围与来源摘要。
- `kind=pending` 用来源 Stored、候选事件键、记录族和规范疑义区间的长度前缀摘要标识一个待核项，不包含代际或旧键。存执行线程、候选向量与最小来源证据、可能关联的旧键有序去重集合、已读代与证明修订。多个候选可以关联同一个旧键，每个待核项单列，写入时不占 alias 键。候选范围重新归约需要换身份时按原主键加版本条件替换，不遗留旧代重复项。
- 待核按客户端、规范执行线程和受影响区间读回，需要按旧键反查时在该范围匹配旧键集合并返回所有待核项及版本。续读直接用已提交的游标和待核项，无须重新打开已经处理的原文。消歧或证实未计候选已消失时只按 `(client, 'pending', evidence_key, expected_evidence_version)` 条件删除一行，与补计、接管、欠证状态和覆盖更新同事务。版本在候选、旧键集合或证明变更时递增。零行表示过期，回滚该项事务或所在发布批次后以新版本重试。禁止按 old_key 批量删待核。还有待核项的范围继续 partial。


`store.Open` 与迁移签名不变。迁移仅使用库内事件、保留键形和身份，不读来源文件或环境 HOME，也不从路径子串猜根。

1. 迁移按精确来源键收集所有不同事件客户端，核对保留键形和身份（含合法 `agy:` 或 `otel:`）及适用种类。只有唯一一致的已知客户端才补列，冲突或欠证留空。空值不能作 Codex 证据。
2. 根校验在本来就持有显式 `home` 与已验证发现结果的扫描入口做。依据发现根、路径段边界、当前身份与域判定，优先服从已存事件客户端的一致性检查。HOME 嵌套或别名不靠子串识别。无变化且旧检查点仍可复用时，走 `checkpointOnly` 或等价元数据分支，原子补 `client`、`source_kind` 并复用覆盖证明。不得打开正文、改解析版本或为了填写 `format_id` 重读。格式号只在实际识别成功时写。旧基准中的 494 个活跃无事件 Claude/Codex 行用于验算零额外读取，空值可能一直保留到成功发现。
3. T1 不迁移会话库。会话域从已验证发现和 `session_metadata` 获取身份。T2 负责两库覆盖迁移，以及会话库的独立游标与待办表。

**与其他专题的迁移顺序。** 本专题先于 T2 装配，它的 schema 步骤排在最前。T2 和 I3 的步骤在其后。I3 若为证据查询建索引，应建在带客户端的谓词上，是否建、怎么建由 I3 的实验决定，本专题不建 I3 性能索引。提高 `CurrentSchemaVersion` 的连带修改（Go 与 Swift 的兼容上限、金标文件、旧 schema 测试）由落这一步的任务承担。

**降级。** 旧版本不能打开新 schema。当前 schema 的既有发布读者不复用旧 schema 产出的报表快照。待核汇总使用既有用量诊断入口，内部键和证明保持私有。

**备份。** 保留已计事实、配对、脱离及未决更正，恢复时验证引用和客户端一致性，清除不可复用的本机证明，重新取证后才确认覆盖。旧备份缺少映射不得凭空推断配对。

## 额度登记

按 D4。在额度包里为三个已有客户端各登记一份只读描述，不改探测、调度、身份和展示。

| 客户端 | 探测来源 | 形态号 | 形态不符时的分类 |
| --- | --- | --- | --- |
| codex | 现行的额度读取 | 现行响应结构 | 现行的失败分类 |
| claude | 本地配置的额度缓存、`claude -p /usage` 的文本 | 现行行形态 | `shape_invalid`、`missing_line` |
| antigravity | `agy usage --json`、StatusLine | `usage-json/v1` 等现行登记 | `unsupported`、`unknown` |

契约测试核对：每个已启用额度的客户端都有描述；每种描述都声明了形态不符时的分类；OpenCode 没有描述，也没有任何额度入口。具体取值由实现任务从现有代码抄录，不新造词。

## 下游接口与责任

### 给 T2 `incremental-ingest`

本专题提供：

- 以逻辑来源为单位的变更范围：清单和检查点的键是来源键的持久化拼写。
- `ReplayFor`、`MarkReplay`、`MarkSessionReplay`、按域依赖枚举和 `LogicalSnapshot`，取代按全局版本的比较。升级时哪些来源要重读由登记回答。
- 容器与逻辑来源的跳过规则（C5）。
- 写入口必须保持的不变量：C1 至 C4、R1 至 R5、去重四层、不撤回与脱离、无法识别来源的处理、归属判断带客户端。

T2 负责批次、写入口和迁移顺序。消费独立容器证据和域 manifest，无成员也做 `RevalidateContainer` 并按登记版本、轮次与代际条件提交空覆盖或首入状态。T2 按已读终结与读取失败区分游标推进规则，复用待核主键及证据版本，按单项读回和清除，不按关联旧键清理其他候选。按捕获的各域存活集合比对缺席，持久化非文件覆盖令牌、独立会话逻辑游标表与会话域待办。按域使用可取消接口，放行同谱系的正常后续 WAL 写入。对 OpenCode，T2 用两个独立任务提供历史页、成员确认和当前定稿的写入口，按[单槽登记](#opencode-的单槽登记与两条轴)处理换库，不要求跨轮连续性证明，也不直接复用旧轮的完成行。消费记录族与证明钩子，逐项处理待核及独立事实。

T1 任务 4、5 在旧入口实现逐笔结算、脱离与更正。T2 任务 6 承接同一写路与映射、校验组合语义，并负责后续两库覆盖和会话游标落表。T1 假适配器验证接口，生产库接入和重启验证在 T2、T3 装配时复验。

### 给 T3 `opencode-support`

本专题提供：客户端常量 `opencode`、种类 `db-session`、逻辑形来源键的语法和约束、`adapter_cursor` 列、逻辑游标的不变量（含 C5 与 C7）、记录键命名空间 `opencode:`、会话身份、不撤回与脱离、`Category`、`Display` 与 `Gone` 三个钩子、契约测试套件。

T3 负责数据库准入、按会话的变更判据、只读快照及可取消读取。可读且结构受支持的库都准入，不做谱系证明。`Capture` 独立交付首次空观测、首入或已有 `L` 的容器证据，无成员时仍返回完整域 manifest。提交前 `RevalidateContainer` 复验本轮对象、登记版本、轮次和清单；不要求保留整个扫描期间的原读事务。空清单不调用成员复验。`L` 是[槽内唯一的持久记账标识](#opencode-的单槽登记与两条轴)，`E` 为非空原生 ID 的无填充 base64url，来源键用 `opencode:db-session:<L>:<E(session_id)>`，会话号用 `<L>:<E(session_id)>`，记录键用 `opencode:<L>:<E(message_id)>`。只提交用量域覆盖。T2 在核心库持久化 `L`、登记和两条轴的进度，T3 负责解析和记录键的具体定义、会话累计与可归属明细的对账、未归属差额的表示、记账日期（沿用现有客户端的规则）、`--client` 取值和报表、菜单栏、Widget 的名单与文案、来源问题的分类名与桌面词表。

对 OpenCode 的直接含义：

- 消息被原位修订，且可信修订时间严格较新，同键更新，是更正。时间相等、较旧或缺失的异值不改已计历史，当前明细仍按源库显示。
- 消息或会话被删且由完整当前证据确认缺席后，已计事件保留原记录键和来源，只改当前可见性并进入留存，不改写为 `detached:` 键。恢复后按原键只计一次。
- 累计与明细的正负差额都不是事件，不进入事件表的任何客户端、模型或日期。它怎么展示由 T3 定。

### 给 T8 `claude-compact-usage`

本专题提供：种类 `sidecar`（伴随文件用路径形来源键，有自己的游标）、Claude 下登记第二种格式的位置、按格式的修订与 `ReplayStep.Select` 的定向重放、`MarkReplay`、接管的两种合规做法及其不变量、记录键命名空间 `claude:` 与 `claude-call:`、契约测试套件。

H1–H4、H6 由按域发现、变化整读、会话闭包和历史保留满足。H5 对新键使用 `claude-call:<编码会话>:<编码请求>`，两段为非空 UTF-8 字节的无填充 base64url。将 `claude-call:` 专属登记给 Claude，作为新增记录键前缀的唯一例外，避免依赖旧消息号绝不含冒号的假设；不改变既有 `claude:` 键。

首次发现的归档以归档中已验证的原生会话身份或对应主日志的经验证身份绑定，绝不从目录名、mtime 或会话号相似推测。T1 枚举已确认归属与本轮发现的归档和当前文件，未确认身份不连边。源一旦脱离，T1 的已提交事实查询按客户端、规范会话、记录族和稳定锚点返回活跃及历史逐笔事实与保留的执行、请求、范围证据，不依赖原文件仍在。T8 必须用每笔对应证据证明等价，缺证沿用待核规则。

T8 负责：伴随文件的准入和结构识别、哪些调用应计、与主日志和其他来源的配对规则、迟到记录的接管、是否持久化 requestId、历史补扫选中哪些来源、顶层与迭代不重复相加。

### 给 I3 `telemetry-settlement-contention`

I3 按[遥测替代判据](#遥测替代判据)重锚生产查询、索引与等价验收。以规范执行线程为参数，不再查询含空客户端的 `usage_source_files` 存在性。候选集分三支，在同一事务内复用：

1. 以 `telemetry_observations o` 的规范 `thread_id` 和 `state IN ('pending','otel_owned')` 选本轮候选，沿用准入、等待期及有限库存守卫。按 `observation_key` 查 `telemetry_contributions` 和对应真实事件，取是否已计及首次本机接收上界。已终结的 `jsonl_owned` 退出这条查询。只有显式按键更正路径能重新读其证明。
2. 活跃分支从 `usage_events e JOIN usage_source_files s ON s.path=e.source_path` 取 `e.client='codex' AND s.client='codex' AND s.source_kind='transcript' AND s.thread_id=:thread`，过滤未计和非执行投影，只取正量已计 JSONL 执行。历史及孤儿分支按已验证执行证明的 `(client, thread)` 取候选，合并时按规范事件键排重。返回执行线程和账单会话、来源、原生响应或请求身份若有、记账日、模型、向量以及已证回合范围。账单会话不可作为线程匹配的退路，来源行只缩小候选及支撑未发布检查。
3. 按同样的执行范围读候选相关的逐笔别名、脱离证明和待核键及版本。终态抑制用 observation_key 幂等，不能充当新的已计执行或重叠时间窗口。仅有元数据不抑制；未发布来源的原有限库存守卫只约束其已验证的执行线程。不得恢复按线程整批撤出。

对照三类无 ID 结果：JSONL 先计可终结 OTel、OTel 先计保留贡献并局部待核、独立后续回合入账。对照执行线程被记入父账单的反例以及相同来源后续无变化零重读。索引选择据组合后的实际查询计划与负载判断。

### 契约测试套件

`internal/ingest/adaptertest` 提供黑盒检查。它只通过公开的扫描入口操作，用临时 HOME 和临时状态目录，不依赖写入口的内部结构，所以 T2 重写之后仍然有效。每个适配器提供自己的夹具，套件检查：

- 重复重放净变化为零（R1）。
- 同历史增量结果等于重放结果（C4）。
- 同键不同副本只计一次，持有者消失后接手。
- 来源缺失保留，恢复只计一次。
- 内容变了的重放保留未再出现的记录，同键更新数值。
- 与另一个客户端会话号相同时互不影响。
- 无法识别的来源被报告且不改动已有事实。

T1 另用事务替身验证令牌和复验接口，T2 接入真实持久层后复用。公开扫描套件覆盖三个已有客户端，并用只存在于测试里的 `db-session` 和 `sidecar` 适配器各跑一遍，证明核心不需要按客户端分支。

## 界面所需字段

| 界面元素 | 字段 | 处置 |
| --- | --- | --- |
| 扫描警告与 `source_issues` 的原因 | `reason = source_format_unrecognized` | 提供，沿用现有来源问题通道 |
| 分类 | 现有分类值 | 提供，由发现根给出，已识别格式的 `Category` 与之保持一致 |
| 路径 | 根内逻辑路径或回退文件名 | 提供，沿用现行脱敏规则 |
| 诊断里的计数 | 按分类和原因分组的数量 | 提供，沿用现行分组 |
| 无法识别的格式是哪个客户端版本写的 | — | 不提供。版本号只在记录里，报告它需要保留原文片段，与隐私边界冲突 |
| 建议的 AgentDeck 版本 | — | 不提供。应用不发起更新请求，无从得知 |

## 验证

- 登记替换版本比较的等价性用表驱动测试覆盖全部客户端与版本组合。
- schema 迁移属于 L3：迁移执行、旧库只读打开、回填结果、Go 与 Swift 的兼容上限。
- 归属带客户端、脱离、无法识别来源属于 L2：定向测试加受影响子系统的回归。
- 语料核对用冻结语料的隔离副本和同一 v0.10.0 稳定起点，按 [real-corpus.sh](../../../scripts/real-corpus.sh) 的隔离方式运行，不接触真实状态。AC1、AC2 和 AC4 的零误报在这里核对。
- 全量 Go 套件在评审通过后跑一次，或由拉取请求的 CI 承担。
