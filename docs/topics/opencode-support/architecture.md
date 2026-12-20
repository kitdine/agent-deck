---
status: active
created: 2026-12-19
updated: 2026-12-20
---

# OpenCode 本地用量：来源与对账架构

本设计按 [需求](requirements.md) 已确认的综合入口、删除与日期规则编写。T3 拥有源表解释和投影，
不定义跨客户端公共身份、新写入口或核心迁移编号。

## 现行实现与隔离证据

[现行用量契约](../../specs/cli-design.md#usage-collection-and-attribution)按文件或特定
原生来源扫描，已有来源移除后保留用量的先例，用户将其明确为跨客户端不变量。
[`ingest.Discover`](../../../internal/ingest/ingest.go)走文件枚举；
[`usage.Event`、`eventTokenTotal` 与 `Stats`](../../../internal/usage/usage.go)
有客户端特定 Token 折算、价格和运行时服务商语义，不能直接当作 OpenCode 五列。
[`newUsageCommand`](../../../cmd/agentdeck/main.go)是已有 CLI 家族入口；
[`session` 扫描](../../../internal/session/session.go)有独立索引和正文协议，本版不为它补
OpenCode 全文。公共写入也要防止仅凭同名 `session_id` 匹配现有
[Codex 遥测所有权](../../../internal/store/telemetry_ownership.go)。

2026-12-19 本机 macOS 样本：仅以文件系统只读方式冻结 DB 与 WAL，
复制前后校验文件身份、大小、mtime、ctime，确认同一观察窗没有变更且无回滚日志。
SQLite 只打开隔离副本，随后以 Backup API 生成独立备份并 `quick_check` 得 `ok`。
原库没有 SQLite 连接、锁或写入，不使用 `immutable=1` 打开活动源。样本标识 SHA-256
`e6a49d479c5f0175d98d3c4923bd36406eed2548b909f0dbd9854c2ae721b312`。
此冻结只用于取证，不能作为产品运行时只靠文件属性判定数据未变的依据。

| 结构 | 核实结果 |
| --- | --- |
| `project` / `session_v2` | 11 / 249 行。两表原生 `id` 是主键；`session_v2.project_id` 外键指向 `project.id`，有索引、声明级联删除；样本无孤立会话。累计列为 `tokens_input`, `tokens_output`, `tokens_reasoning`, `tokens_cache_read`, `tokens_cache_write`；样本无空累计列。会话 `model` 不是消息的执行模型证据。 |
| `session_message` | 11,811 行；`id` 为主键，`session_id` 外键指向 `session_v2.id` 并声明级联删除；`(session_id,seq)` 唯一。键不使用 `seq`、时间、标题、模型或 token 数。样本有创建/更新时间列；`data` 为 JSON，只投影用量所需键。 |
| `session_part` | 13,360 行，键 `(message_id,ordinal)`；本版不用，也不读取正文。 |
| `event` / `event_sequence` | 0 / 252 行；`event` 有 `id` 和唯一 `(aggregate_id,seq)`。序号表非用量范围证明，事件表既不参与兼容判定，也不参与用量计数。 |
| 格式 | `PRAGMA user_version=0`；会话 `version` 有 16 个不同值。两者均不能代替结构签名。样本无 fork；不能由此推断 fork 总量恰好代表新调用。 |

9,772 条带 Token 的助手记录都有消息内 `.model.providerID`、`.model.id`、
`.time.completed`，其中 10 条还有 error；16 条带 Token 的 `compaction` 有同样的模型
键和整数 `.time.created`、无 `.time.completed`。这两类 Token 均为 `.tokens.input`、
`.tokens.output`、`.tokens.reasoning`、`.tokens.cache.read`、`.tokens.cache.write`。
助手完成比创建晚超过 60 秒的有 1,091 条、超过 10 分钟有 32 条；
165 条带 Token 的助手消息比所属会话的更新时间晚。按两类投影比较，184 个会话五列
全相等、65 个有正差且无负差；五列差额和依次为 `1875179 / 30371 / 609 / 411392 / 0`。
本次仅一个 Provider、九个模型、无跨 Provider 同名；删除恢复、原位修订、
实际迟到写入的因果顺序以及负差形态需要另行验收，时间差只是观测。

## 来源与准入

- **发现与读视图。** 首版只读[标准位置](#标准读取位置) `$HOME/.local/share/opencode/opencode.db`。不能以配置、
  凭据或网络补找库；测试只传入隔离 HOME。运行时单连接只读查询、`query_only`、
  受限等待和一个 SQLite 读事务读取 DB/WAL，不能直接以 `immutable=1` 打开活动库，
  不改源业务数据、迁移或 checkpoint；WAL 共享读锁和读取协调是 SQLite 一致性机制。
  遇到无法读取 WAL 或无法安全取得读视图时返回来源不可用，不能裸读主库。限制
  事务时长/大小，取消后及时关连接；源读事务内不等待 AgentDeck 写锁。T1 提供公共快照和键契约，
  T3 在捕获和提交复验时按下节取证，T2 保存证明及事务状态。
- **结构分流。** 用 T1 格式派发校验必需表、主键、列形状和已支持的 JSON 投影；
  已知兼容的附加列忽略。此草案只承诺上述结构族。旧表布局不能当空库或套用新列，
  先保留事实并报 `opencode_unsupported_schema`；以后新增适配需独立的样本和验收。
  整库格式不支持和单个版本内消息形态不支持须分开回报。
- **记录与隐私。** 按原生行类型和稳定 ID 接纳已结算事实：完成的助手、有合格用量的
  终态失败、能证明独立执行的完成压缩。五列须为非负整数；缺失、格式不明及溢出不
  强转为真零。用 `project_id` 连接原生项目；同名项目分离，无可靠名称回退到 ID，
  缺关系不靠目录或当前 workspace 猜配。项目、会话键按来源限定。上游 v2.6.3 的
  [fork 投影](https://github.com/anomalyco/opencode/blob/af61279cc079a90a911258eea4d20790a4ad2ac7/packages/core/src/session/projector.ts#L220-L254)
  复制已结算行时改写 ID；用可信 fork 边界排除继承行，只计子会话实际新用量。边界
  不明隔离候选，不靠时间、Token 或模型相似度猜排重。`session_part`、独立 usage
  事件、会话累计不得作为第二笔明细。没有 `event` 表，也要能处理已支持的消息投影。
  参数化 SQL 只投影必需字段，不把原始 `data`、内容、凭据、账户或私有源路径供给应用层。

### 标准读取位置

**OCS-R10-F1、F2。** OpenCode 在 macOS 上的标准库为
`$HOME/.local/share/opencode/opencode.db`。给定客户端的 HOME，唯一来源目录为
其下的 `.local/share/opencode`，不读取 `XDG_DATA_HOME` 或其他改道变量。
沿用[Codex、Claude](../../../internal/ingest/ingest.go#L215-L221)及
[Antigravity](../../../internal/platform/antigravity.go#L102-L125)按 HOME 发现的规则。
测试传入隔离 HOME，真实用户目录不参与。

| 入口 | 读取规则 |
| --- | --- |
| [CLI](../../../cmd/agentdeck/main.go#L1829-L1838)、[App helper](../../../cmd/agentdeck/desktop.go#L280-L287)、[遥测接收端](../../../cmd/agentdeck/telemetry.go#L584-L590) | 沿用现有 Home，按[轮次发现](../../../internal/scanruntime/scanruntime.go#L1115-L1128)读取标准库。共享进程的启动环境不参与选择。 |
| [用量 watch](../../../cmd/agentdeck/main.go#L3540-L3541)、[独立扫描与重建](../../../internal/usage/usage.go#L1093-L1099) | 同一发现入口使用传入的 home 或服务的 Home，按相同相对路径读取。 |
| [桌面监视器](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L63-L80) | 以 App 的 sourceHome 拼接同一目录，见[来源事件与自动刷新](#来源事件与自动刷新)。 |

同一 HOME 的入口观察同一个标准位置。路径只用于发现，库替换仍按下节查证。
共享扫描与 T2 登记、覆盖、重放均沿用既有接口。

### 库谱系与捕获证明

本结构族未确认有不可变数据库 UUID。不得把版本号、项目号、用户目录、文件属性、
单个相同 ID 或内容差异当成这个 UUID。适配器只在以下条件下认领谱系。

**首次观测与首次记账。** 安装后可能先建表、后完成首条消息，期间两次 CLI 不共享
连接。每次 `Capture` 接收 T2 从本状态根按客户端和容器槽读回的 `CommittedRegistration`，
含登记版本、历史谱系与执行证据（包括
脱离、接管和更正）及待恢复状态。读取失败、迁移未完或历史缺损均不能当成从未记账。

- `Capture` 成功时独立返回只读 `LogicalSnapshot` 与 `ContainerCapture`，不从首个
  成员推断容器。后者绑定客户端、槽、格式与修订、捕获代、投影摘要、登记版本、
  状态与谱系。实际打开对象的卷标识、文件对象号和出生时间组成 `ObjectProof`；
  结构、连续性或首次准入证据组成 `AdapterProof`。二者有界，不含路径和正文。
- 从未登记且没有库时不登记。仅已初始化且完整读成功、存活会话集合为空、无已分配
  谱系、旧账、待恢复或登记冲突时返回 `ObservedEmpty`，`Lineage` 为空。T2 在核心库
  按客户端和槽条件持久化空观测、容器证明、观测时刻和完整空用量清单。
  此时可以报告已确认空范围，尚无用量谱系、执行键或逻辑来源检查点。连续空读仍
  保持该状态。仅缺完成消息但已有会话时照常枚举存活会话，不能声称库内无会话。
- 下一进程读回空观测，核对格式和对象三项后完整捕获。若只有这份空基线、没有任何
  历史用量、已分配谱系或待恢复映射，首次有成员就以 `FirstAdmission` 按下文第 1 条提出候选 L；首批
  已完成消息正常计入，不要求空库提供非空锚点。对象相符只关联两次观测，不证明
  复用了旧用量身份；即使对象不同，也只在确认没有任何旧账可重用时走首次准入，
  不沿用旧观测时间。首次有会话但仍待完成时，记录已捕获的原生会话号与创建时间
  摘要；在从未产生执行事实的该谱系内，同一对象且该独有会话证据延续、无其他
  谱系或冲突时，可跨进程接纳其首次完成并保存执行锚点。
- 首次准入的 L 仅随首批事实条件提交生效。已证谱系使用 `KnownLineage` 并携带 L，
  即使本轮成员数为零。重启先恢复未完轮再判定，不得并发分配两次。
  此后即使当前清单清空、库消失或历史全部脱离，均不得退回首次准入。已有历史后的
  空替换按第 2、3 条查证，无法证明就隔离，不能以空观测覆盖旧映射。

1. 首次有成员且满足以上首次准入条件时，分配随机 128 位小写十六进制
   `L`，随首次成功提交持久化。记录由已打开库核对的卷标识、文件对象号与出生时间、
   已接受的非空快照摘要，以及原生锚点集合。锚点为已确认独立执行的
   `(session_v2.id, session_message.id, 创建时间)`，只存规范摘要；不用可修订的
   数量、完成时间或项目名。T2 在核心库按客户端保存所有谱系和历史证明，不能只存
   当前槽位或随来源行删除；未提交分配不得对外可见。重建和迁移先装载这份基线。
2. 连续打开且能核实同一对象、无替换或回滚的 SQLite 写入序列可延续原谱系。
   跨次打开按全体历史表查证：对象三项一致且有未冲突的独有原生锚点延续、没有指向其他
   谱系的证据才复用。同对象移位仍按对象查证。复制恢复或对象已变时，要求完整非空规范投影命中唯一
   已接受快照，且包含该谱系独有的原生锚点；命中历史旧投影（包括同对象回退）
   只恢复原键，不用旧快照回滚已确认的更正。登记新对象关联，保留旧映射。
   原文件被移走再放回按同一查证规则处理。
3. 只有证实独立创建才分配另一个 L，例如观察到新文件对象从建库空表起，持有
   同一对象连续 WAL 提交链的写入证明，首批原生创建锚点独立且未继承任何旧执行；或受支持格式
   提供经验证、不随路径改变且可区分独立建库的原生库 ID。后者是条件分支，本版
   不假设存在。单次看到陌生的非空 B，甚至同号的数值全变，均不证明独立。对象被
   原位覆盖无法复证、所有锚点消失且无连续写入证明、空备份、多个谱系匹配或仅有部分副本时，
   隔离未决捕获、报部分不可用、保持旧账和游标。下轮重取证，直到命中上述判据。
   对同对象删除至无锚点的情况，可用仍持有的同一连接、文件对象和连续 WAL 提交链
   证明删行（核对 WAL 代、旧提交前缀和新提交边界，仅取头和帧校验元数据，不投影页正文，断链或重置即失效）；无此证明
   不宣称换库或清空。A → 已证 B → A 按历史映射回到 A；A、B 同号各一次。未知 B
   不建新谱系，恢复已知 A 后解除隔离。未决库既不能提供当期比较值，也不能推进旧库时效。
   已识别同库内删除、恢复会话沿用原会话键。切换至已证 B 后，当前累计和明细仅取 B，
   A 的历史照常进入综合报表，A 的当前值未知。回到 A 时对 B 作对称处理。
4. 编码 `E(x)` 为非空原生 ID 的 UTF-8 原字节无填充 base64url。数据库来源 Stored 为
   `opencode:db-session:<L>:<E(session_id)>`，业务会话号为 `<L>:<E(session_id)>`，
   项目按 `(L,project_id)`，记录键为 `opencode:<L>:<E(message_id)>`。消息主键在库内
   唯一，换会话须核实更正并同时失效旧归属，不能因更换归属再记一笔。空键、无效
   编码或来源超 T1 的 512 字节限制隔离，不截断。显示本地号；跨谱系重号时附可辨的
   谱系短标（碰撞延长），筛选用完整限定号，裸号仅在唯一匹配时接受。
5. 同一含 WAL 视图按原始 ID 字节升序排列项目、会话、消息，固定字段顺序为项目键与
   安全标签、会话键和项目关系及累计五列、消息键和会话关系、创建/终态时间、类型、
   fork/终态判据、Provider、模型及五列。编码含表界、行数、字段类型与长度，整数用
   十进制，字符串用原 UTF-8，缺失、空、零、非法各有标记；含空集合；缺席由调用方计算，不编码成存活成员。
   用 SHA-256 分别求整库和逐会话含依赖投影摘要。Generation 绑定本次捕获及整库摘要，
   不作 L。按 T1「数据库快照与覆盖」第 4 条以逐项摘要构造 `CapturedToken`，只比相等。
   `Enumerate` 只交付捕获时用量域的存活键（含恢复的原键），完整成功后返回
   `DomainManifest`（域、成员数、成员摘要）。按 Stored 字节排序，对每对 Stored、
   CapturedToken 作长度前缀编码后取 SHA-256；零项返回 0 和空输入的摘要。
   仅在枚举完整成功且
   谱系和域已确认后，T2 用相同客户端、谱系、域的本地活跃键减存活集合，首次缺席
   随本轮标记并保留历史，缺席键不建本轮检查点。换库未证、取消或枚举不全不作差。

### 按捕获上界提交

OpenCode 可在 AgentDeck 固定含 WAL 的读视图后、提交前完成新消息或原位更新。
T1「数据库快照与覆盖」第 6、7 条约束的是捕获代。即使持续写入，也不等最新库静止。

- `Read` 只在捕获视图内读至标记上界。提交前 `Revalidate` 复核源对象仍属捕获谱系、
  原视图有效且未损坏、`Prepared` 依赖和令牌来自同一捕获代。未变项同样复证。
  同谱系后续 WAL 提交未破坏该视图就放行；不要求最新摘要、最新代际等于捕获值。
  本轮仅提交原上界内的累计、明细、历史变更及相应游标和覆盖。发现后续写入时
  T3 通知 T2 收尾排下轮，不能提前覆盖新代或推进观测时间。下轮重新捕获，新增
  一次，同键更正仅替换旧贡献，再重放净增零。
- 成员复验之外，提交前调用 `RevalidateContainer(ctx, capture, manifest)`，核对当前
  槽解析对象与捕获时打开对象一致、原读视图有效、域清单属于本次捕获，复证同一 L
  的连续性或首次准入凭据。空观测复核未分配谱系及无旧账等前提。零成员也须复验
  容器，不调用成员复验。同库后续 WAL 写入仍按上述捕获上界处理。
- T2 在核心库按客户端、槽、登记版本、轮次、epoch 和捕获代条件提交，预期登记
  恰好命中一项，无前态时条件插入。首入将容器证明、域清单、谱系分配、首批事实、
  游标与该批覆盖同事务提交，整轮仍未完成。成员齐备后在发布前再次复验容器，
  按该轮已接受的登记版本和捕获证据收尾。零成员时将首次空登记或已证同库的缺席
  差集、容器证明、空域清单与完整空用量覆盖同事务完结，不建成员检查点或占位游标。
  `FinishInventory`、`ReadSourceCoverage` 均核对当前头、epoch、已复验并提交的容器
  证据、清单摘要和数量，以及实际成员的完成状态和令牌；零项也要验证空摘要。
- 换库、不连续恢复或无法证实谱系连续时拒绝该捕获。视图失效或损坏、取消、轮次、
  依赖或令牌不符同样失败；T2 回滚相应事务，不切换发布，保留已提交历史、游标和
  待重放标记。捕获、枚举、读取、成员与容器复验均响应取消，退出时取消未完工作
  并关闭快照。

## 记账时间与 Token 标准化

原生用量记录的事件时间是共同规则，而不是统一取会话开始、文件时间或扫描时刻：

| 客户端 | 现行输入 |
| --- | --- |
| Codex | 传统 `token_count` 和结构化 `token_usage_record` 取 rollout 顶层 `timestamp`；后者由响应账本用 `r.At` 发布。见 [传统解析](../../../internal/usage/usage.go#L2380-L2403)、[结构化观察](../../../internal/usage/codex_rollout.go#L663-L693)、[响应账本](../../../internal/usage/codex_response_ledger.go#L139-L146)。已有 OTel 归属保持原样。 |
| Claude | 带 `message.usage` 的助手行取该行顶层 `timestamp`，不取会话开始。见 [Claude 解析](../../../internal/usage/usage.go#L2420-L2446)。 |
| Antigravity | `PLANNER_RESPONSE.created_at` 经 `AntigravityTime`，用量投影取 `r.At`。见 [原生解析](../../../internal/ingest/antigravity.go#L748-L770)、[用量投影](../../../internal/usage/antigravity.go#L127-L145)。 |
| OpenCode | 已支持的助手投影 `.time.completed` 对应携带 Token 的 `Step.Ended`/`Step.Failed` 事件时刻，见 [v2.6.3 消息投影](https://github.com/anomalyco/opencode/blob/af61279cc079a90a911258eea4d20790a4ad2ac7/packages/core/src/session/message-updater.ts#L278-L306)。压缩有终态计量记录的等价时间证据才进入时间桶；同一源码的[压缩投影](https://github.com/anomalyco/opencode/blob/af61279cc079a90a911258eea4d20790a4ad2ac7/packages/core/src/session/message-updater.ts#L432-L467)可沿用 running 行的 `.time.created`，因此单有该字段不证明完成时刻。已确认独立的压缩可保留为无日期明细；不以 `time_updated`、会话时间或空/缺 `event` 补日期。 |

按 [当前日期契约](../../specs/cli-design.md#usage-collection-and-attribution)存 UTC
RFC3339Nano，再按机器本地时区和半开区间聚合，保留现有小时/日/周/月和 DST 行为。
迟到重读回填原生事件所在日期，不计到发现日；只有可信替代事件时间的更正才移桶。
v2.4.6 与 v2.6.3 的实现都符合上述助手/压缩边界，不证明库中所有历史版本。

已验证的 OpenCode 形态把 Input 写作 `nonCachedInputTokens`、Output 写作
`visibleOutputTokens`，另写 Reasoning、Cache read、Cache write，见
[v2.6.3 Token 归一](https://github.com/anomalyco/opencode/blob/af61279cc079a90a911258eea4d20790a4ad2ac7/packages/core/src/session/usage.ts#L29-L52)
及 [v2.4.6](https://github.com/anomalyco/opencode/blob/9f37636147b5426080bb14cac524cca7ca71f116/packages/core/src/session/usage.ts#L11-L34)。
只有证明此互斥关系的形态，综合用量才取 `Input + Output + Reasoning + CacheRead +
CacheWrite`；既有四片构成的 Output 含 Reasoning，一次入总量；不猜分缓存写入
5m/1h 或 TTL。原始五列独立用于对账。未知形态保留可核实原列及诊断，不推导综合
Token 或费用。

## 三种数字与消费口径

| 数字 | 定义与消费 |
| --- | --- |
| 当前累计 `C` | `session_v2.tokens_*` 的当前读视图值。只用于项目/会话 CLI 对账；会话行不在本次清单中时，当前 `C` 未知，不回填旧累计为当前。 |
| 当前明细 `A` 与 `C−A` | 同一快照内可归属到会话、项目及原生 Provider/模型的记录，五列独立。无可靠日期仍可作为全历史对账的明细。差额逐列出 `positive`、`negative`、`mixed`、`equal` 或 `unknown`，项目列明正/负/不可比较会话数，不能用净抵消掩盖差异。完整清单无合格记录可明确 `A=0`；会话行确认缺席时 `C−A` 仍未知。整库读失败仅展示最后成功同代的 `C/A` 和差额，加旧值提示；不跨代相减。 |
| 已计入历史 `L` | 逻辑执行键去重的持久用量，保留已删除事实和最后确认归属。有日期且口径已验证的部分进入 `usage summary/stats/sessions`、菜单栏和 Widget（包括「全部」），一次计量。无日期的已证实明细在独立对账展示，不进入综合总量、排名、价格或趋势。`retained` 是 `L` 中本次已确认不在源的子集，用于解释综合与对账不同，不加到 `C` 或 `C−A`。 |

例如只看一列：源累计 120、同键明细 100，已记历史也是 100。删除消息后如果源累计
仍为 120，则当前 `A=0`、差额 120、留存历史仍是 100；删除整个会话则 `C` 和
差额均未知。恢复原消息只使 `A` 回到 100，历史仍是 100。若来源之后提供同一事实的
可信终态更正 `100 → 90`，历史与旧/新分组按更正计为 90，不能累计为 190。
项目比较只汇总当前同一读视图中的会话；缺失会话保留历史分组，不混进当前累计。

分组键在公共命名空间保持来源隔离，OpenCode 模型为 `(client, provider_id, model_id)`。
同名模型分行，Swift 和汇总模型计数使用同一身份；现有客户端键不变。OpenCode
Provider 是原生 Provider ID，不是 AgentDeck 运行时路由。按
`--client opencode --provider <id>` 精确过滤；未指定 OpenCode 的现有运行时名称
匹配仍走原规则。相同本地会话 ID 仅在所属客户端及来源域内查找。

OpenCode 的原生 Provider 随事件进入统计键、分区投影和调用计价记录，不从已选
Provider 或显示名反推。具体在 [调用结构](../../../internal/usage/request_pricing.go#L159-L180)
增加可选原生 Provider，在 [目录求值入口](../../../internal/usage/catalog_pricing.go#L403-L410)
由事件初始化，早退和无价路径也保留；该值参与归组，不能单凭它选择目录或订阅。
[调用折叠](../../../internal/usage/pricing_report.go#L171-L185) 从调用对象取三元键。
`pricing_report.go` 的 `reportModelKey`、映射组子键和缺价折叠
携带它；`presentation_pricing.go` 用同一键联结用量模型、映射和缺价次数/原因，禁止
用 `(client,model)` 再聚合。同一身份进入分区缓存，旧结构不复用为 OpenCode 分区。
`mapped_models`、`unpriced_models`、桌面模型行及相应计价行都可选编码 `provider_id`；
桌面 v1 的兼容编码见下节。CLI 的 [共用价格文本](../../../cmd/agentdeck/pricing_text.go#L242-L288)
用同一三元键建、查 `missingRates`，MAPPED、UNPRICED 均带原生 Provider。
结构化映射与缺价对象保留分列；`pricing.unpriced_models` 原为字符串数组，
在 [setCost 和聚合](../../../internal/usage/pricing_report.go#L313-L318) 去重前即用可辨
限定名，不能以裸名丢失归属，也不从字符串反推结构化键。
Codex、Claude、Antigravity 的键仍为 `(client,model)`，不填此字段，排序和分类
不变。OpenCode 一条已知目录价、一条无价的同名模型不得互相传递映射、缺价或覆盖。

### 普通、JSON 与交互统计

**OCS-R10-F3 权威文档基线。** 两份现行规格按实施任务分别同步，具体条款和
检查点见[任务表](tasks.md)。仅扩展用量、计价和对账，避免将其他功能的三端或两端
名单一起替换。

| 任务 | 现行条款与变更边界 |
| --- | --- |
| 6 CLI | [命令表与读取根](../../specs/cli-manual.md#L521-L541)、[统计维度](../../specs/cli-manual.md#L727-L745)、[用量契约](../../specs/cli-design.md#usage-collection-and-attribution)补标准库、改道限制、对账、stats 与 signals 分流、原生 Provider 筛选及用量归属。 |
| 7 桌面发布 | [wire v1](../../specs/cli-design.md#L3121-L3152)和[手册投影名单](../../specs/cli-manual.md#L1480-L1494)将用量、计价与会话、工作信号、Widget 会话摘要的名单分开。 |
| 8 菜单栏 | [客户端筛选](../../specs/cli-design.md#L3325-L3330)虽写在额度段落，实际为[共用控件](../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L541-L543)，[额度面板](../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L714-L725)另取 quotaClients。按[面板契约](../../specs/cli-design.md#L3352-L3362)和[手册](../../specs/cli-manual.md#L1589-L1593)扩展适用面板的筛选，不增额度项。 |
| 9 自动更新与 Widget | [来源监视](../../specs/cli-design.md#L3342-L3351)、[用量枚举](../../specs/cli-design.md#L3496-L3499)、[比较卡](../../specs/cli-design.md#L3562-L3566)及[同代发布](../../specs/cli-design.md#L3586-L3592)补 OpenCode 和四行比较；同步手册中的监视、选择和比较说明。 |

综合 `usage stats` 使用独立的用量客户端准入，接受 OpenCode；它不扩展
`sessionorigin.KnownClient` 或 `usage signals` 的准入名单。`--client opencode`
不调用 `scopedSignals`/`Signals`，即使给出工作信号的 scope，也不以它筛用量。
[布局](../../../cmd/agentdeck/usage_stats_layout.go#L36-L60) 当前在无信号且有 pricing
时不会走映射输出。为该组合的 OpenCode 统计补调一次 `responsiveMappingLines`，
不造信号、不重复旧分支。普通文本保留统计，在现有 `WARNINGS` 区输出 `Work signals unavailable for OpenCode.`。
JSON 保留有效统计及价格，省略 `data.signals`，envelope `warnings` 包含稳定的
`work_signals_unavailable`。该固定功能缺口不单独置 `partial` 或报参数错误。
`--interactive` 保留现有统计布局，复用 `COVERAGE → WARNINGS` 详情显示同一句。
OpenCode 的 `--activity` 使用原有参数约束，模型工具明细标记为不可用。`usage signals --client opencode` 仍按现有参数错误协议拒绝；默认跨端的信号
仍只覆盖原三端，综合 Token/费用则可覆盖四端。

## 费用沿用现行规则

复用[模型识别与调用计价](../../specs/cli-design.md#model-identity-and-invocation-pricing)
与[现行目录](../../specs/cli-design.md#price-catalog)：目录费率以 models.dev 为准，
按调用时间应用现行有依据的官方订阅规则、历史费率、组件覆盖与回退。原生 Provider ID 不
单独证明 vendor 或付款渠道；不得据此赋予 Antigravity 的 `official`、
`personal_subscription` 或已确认的订阅倍率。已记账事实能独立证明价目表身份和所需组件时，沿用目录基准/API
等价估算；证据不足走 `unpriced_models`、缺价原因及覆盖，完整金额为 `null`，
可计算小计照旧。已确认模型沿用现行明文规定的缓存写档位和缺省规则；源未提供的
档位不记录为观测事实，无适用规则的缺失费用仍标为缺价。Provider 金额位在覆盖不完整又无已知正额时显示 `—`，
不伪造 `$0.00`。实付要求现行可确认归因证据，本版不为 OpenCode 采集此类凭据或
账单依据，故不增加 `known_provider_cost`，合计范围沿用部分覆盖标记。OpenCode
原生 `cost`、未计量差额、推定 Go 计划均不进入金额；目录基准不改贴为支付额。
显示成本沿用已确认路由倍率，路由不确定按现有回退 1；这不确认支付渠道。
各位置分别读取以下结果。

| 位置 | 取值 |
| --- | --- |
| CLI summary、stats、sessions | [既有成本](../../specs/cli-manual.md#L602-L611) 用 `pricing.cost`，与 `api_equivalent` 同值。完整用 amount，部分用 known_amount；[统计 KPI](../../../cmd/agentdeck/usage_stats_layout.go#L94-L105) 按 DisplayAPI 标约数，无计价调用沿用不可用文案。 |
| 菜单栏筛选、主金额及模型归因 | [范围](../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1016-L1026)及[模型](../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1179-L1195)有 v1 pricing 时读 apiEquivalent；无投影按旧 totals/模型回退。部分正额用 ≈，说明只在延迟悬停。 |
| Widget 量级及 XL 对比 | [用量](../../../apps/macos/AgentDeckWidget/WidgetViews.swift#L1802-L1814)和[对比](../../../apps/macos/AgentDeckShared/WidgetClientComparison.swift#L54-L59)依旧使用 providerCost 或 knownProviderCost。无已知正额的部分为横线；目录覆盖独立。 |

统一合成例：provider-a/model-x 的当前 76、留存 39 Token 独立证实映射到 catalog-x，
五列各按每百万 2,000 USD 测试费率，倍率回退 1，显示小计 0.23 USD；provider-b
同名的 115 Token 缺价。单端显示 ≈$0.23，All 加其余三端 $0.60 后为 ≈$0.83，
目录调用覆盖为 2/3、7/8。两范围完整实付未知，已知实付小计分别为 0 和 0.60，
Provider 金额位置分别为 — 和 ≈$0.60。合成费率不进入产品目录。

## 增量、留存与发布

1. 只有 T3 经 T1 接口证明源代际不变才允许跳过未变项重写。不能仅用 `max(seq)`、固定时间
   回看、会话更新时间、`PRAGMA data_version` 的跨连接值或 DB 主文件 mtime。没有
   可靠证明时，从同一稳定读视图遍历白名单字段和存活 ID，分批哈希规范投影，并与
   已提交的会话/消息成员及摘要比较。无需读取正文，不必在每次发现变化时重写全部行；
   这是保正确的扫描下界，性能据实测量，无增量 I/O 承诺。
2. 完整清单仅能改变当前源的成员和可见性，不能物理删除或级联删除已经记账的事实。
   项目/会话/消息消失后保留原键、历史归属、事件日期和已存计价证据；恢复同键
   同值只恢复可见性，净增零。整库缺失、不兼容、替换未证实、扫描中断只改可用性和
   重试状态，不确认逐行缺席。不完整读取不能推进完整清单游标。
3. 同一受信来源同键的充分终态证据是更正：确认内容变更后原子替换旧贡献，更新旧/
   新项目、Provider/模型、日期及价格派生。迟到终态只把未计项晋升一次；坏值、当前
   字段消失、不能证实为较新更正的恢复和无新证据的冲突保留上次已记账事实并诊断。
   独占来源接管用可验证逻辑键迁移一笔事实，不先删后重计。
4. 捕获结果按有界内存或私有临时工作清单交 T2，快照标识不来自机密或正文；
   暂存数据不得成为可见的半成品。写入、明细/累计、对账覆盖与游标作为同一次逻辑
   发布（可分批暂存、原子提交或切换）；失败保持前代可见，严禁旧批次晚到覆盖新代。
   对账一次只读一个已发布代际；`--no-scan` 只读该结果。强制重放重建派生索引，
   复用持久的已计入事实，再应用同一完整输入的确证更正。A1/A3 用相同的源快照、
   留存基线和解析版本比较；从删除后的源创建空账本，少的是从未观察过的消费，须
   逐项列差，不虚构补录，也不能以此判断重建不收敛。

## 与 T1 / T2 的待确认接口

| 所有者 | T3 依赖其提供或确认 |
| --- | --- |
| T1 来源与版本 | 沿用草稿中 `opencode` 客户端、`db-session` 逻辑源及 `opencode:` 记录键命名空间。T3 提供已证实的库身份、稳定原生会话/消息 ID 与只读捕获，将值绑定到 T1 键；别名、移动、恢复与替换只有被证明同源才复用原键。 |
| T1 游标与重放 | 分开源成员状态、来源可用性和历史执行身份；完整清单缺席只证明源可见性。游标随成功代提交；重放能发现同键更正和迟到，保留已计入键以支持恢复和来源接管排重。版本重读不能重新认领别的客户端或静默重计。无可信不变证据时允许读精简清单后只写变化。 |
| T2 写入与迁移 | 接收 T3 不透明的谱系证明并与对应清单、事实原子持久化；支持捕获前按客户端读回全体历史映射，保留不依附成员行的空观测与旧快照摘要，按版本有条件地首次登记谱系，失败恢复不丢历史。已计入事实的生命周期独立于源成员/会话索引，移除会话元数据不能级联清消费。保存五列（含未知）、时间证据、最后有效归属、价格覆盖、归属转移及有证据的更正。迁移保留 v0.10.0 已计入事实并建立重建基线；事务、编号、回退由 T2 负责。 |
| T2 调度与可见性 | 手工、watch、rebuild 和报表沿用既有调度。T3 只枚举用量逻辑成员。T2 对两域按同轮同代分别 `AcceptInventory`，会话域不登记 OpenCode 容器覆盖，无该端成员、来源行、游标或检查点，保留其他端真实集合。仅用量域逐成员在事实事务内 `CommitSourceCoverage`，按轮次、epoch、域、键、身份、类型及捕获令牌条件更新恰好一行，写游标与相等的提交令牌；错代或零行回滚。两域覆盖与历史代际经确认后切换可见发布。不完整或错代保留旧事实发布，但新生成负载须消费[来源可用性](#桌面-v1-范围准入)；其他端更新不能提升 OpenCode 观测时间。新投影复用[登记及最近已提交可用性的四态查询](#桌面-v1-范围准入)。 |

## CLI 与桌面字段供应

`source.state` 来自采集/发布状态；`as_of` 是成功捕获的墙钟时间（UTC），没有成功
代际则为 `null`；`cached` 表示本次未验证成功代际来自当前实时源；`source.reason`
仅提供稳定分类。它们与外层输出 `generated_at`（本次产生报告的时间）分开。
`group_by`、`filters`、`page`、`limit` 来自有效参数；`total_rows`、`rows` 和
`coverage` 取自同一个已发布代际。每行维度键来自以上来源规则；项目标签缺失回退到
ID，不暴露文件路径，模型行总带 `provider_id`，日组带报告分桶所用的 `timezone`。
`attributed`、`cumulative`、`difference`、`retained` 均复用五字段向量，当前累计、
差额与已删除留存子集只在项目/会话行供应，未知列 `null`。覆盖区分待完成、
不可归属、已归属但无日期，以及正/负/不可比较会话；不把差额方向写入 Provider/
模型/逐日行。无成功代际时覆盖未知。独立对账不供应金额；综合金额按上节。

[`Presentation`](../../../internal/usage/presentation.go) 的 Today/历史发布及价格
分区 oracle 同用已计入历史。Go wire/App Group v1 保留 `all` 和旧客户端；
仅已登记端增加可选的范围来源覆盖与最后成功观测时间，
不以整区刷新或额度合并更新 OpenCode 观测。期间、归一后 Token、缓存、模型、会话
计数及定价覆盖走现有字段；模型行加安全 `provider_id` 区分同名。缺同代 `today/7d/30d`
范围为 unavailable，已完成且为空才显示零。已知旧值遵循现有窗口/老化规则，今日
不挪用昨日发布；`all` 保留各端已计值并标示受影响的数据覆盖，未安装且从未登记的
OpenCode 不影响其余客户端。保留旧缺 scope 解码兼容、App Group 8 MiB 上限及白名单。

### 桌面 v1 范围准入

[Go 用量范围和小计](../../../internal/usage/presentation.go#L413-L427)及
[计价范围](../../../internal/usage/presentation_pricing.go#L117-L123)按名单生成，
[桌面服务](../../../internal/desktop/desktop.go#L638-L650)传递这两份投影。
[旧 App](../../../apps/macos/AgentDeckShared/DesktopWire.swift#L616-L650)按字符串读客户端，
[全局判定](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2577-L2595)
检查每个范围的 periods、daily、quality、pricing、rhythm，只有全不可用的 Antigravity
获豁免。因此仅使用旧端、读取新版 v1 发布时，多一条全不可用的 OpenCode 即会触发
全局部分覆盖。生产端按同代已提交登记决定输出，不能直接遍历新版 UI 筛选名单。

新生成的负载依赖 T2「OpenCode 登记及最近已提交可用性」四态查询。按物理状态根、
客户端和容器槽，在同一只读视图取得登记、可用性、覆盖修订和最后成功观测。
失效、覆盖终态和修订需同事务可见，另一进程无需打开源库即可读取。只在同槽成功
复证并提交后解除失效。此处规定新投影的输入，旧文件恢复沿用下表的共用路径。

| T2 查询结果 | 新生成的 v1 表示 |
| --- | --- |
| 未登记 | 省略 OpenCode 用量 scope、各期间小计、计价 scope 和附加覆盖字段。无库时不加告警，其他输入和时间相同时原 v1 字节不变。首次读取失败按实际错误报告，不凭失败登记。 |
| 有效覆盖 | 按已记事实供应范围和小计。复验并条件提交的空清单可确认零；未完成不能当零。 |
| 登记后缺库或不可读 | 按下述部分覆盖规则处理，保留登记、原观测时间和有依据的历史。 |
| 证据不可确认 | **OCS-R7-F1 沿用既有处理。** 可读替换库无法证明谱系时，按 T1 隔离候选；成功读回 T2 已提交的欠证终态，与缺库、不可读同走不可用分支。若查询本身超时、失败或修订冲突，也不能推断未登记或有效零，按既有无法确认路径降级，不虚构已提交终态或写回登记。 |

**同日确认空后失效。** 以主线 `24b081e1` 为准，[Codex、Claude](../../../internal/ingest/ingest.go#L314-L330)
可将目录正常缺席与遍历失败分开，[Antigravity](../../../internal/ingest/antigravity.go#L1519-L1537)
只有完整枚举且两种日志均缺才确认消失。正常移除不必然使清单部分失败。
[读取失败导致覆盖不全](../../../internal/scanruntime/serving.go#L46-L66)时，
[serving](../../../internal/desktop/serving_cache.go#L261-L268) 按覆盖状态调用
[warn](../../../internal/desktop/desktop.go#L472-L480)，公开 v1 负载带 `partial=true`，
部分覆盖告警为 `source_coverage_partial`。三端在读取窗口内均按
[已存事件投影](../../../internal/usage/presentation.go#L461-L502)，没有数据的具体端
各族不可用，但[小计](../../../internal/usage/presentation.go#L417-L427)仍逐端生成。
若 Codex 有事件，[整体零值保护](../../../internal/desktop/serving_cache.go#L143-L166)
直接返回；[旧 App 的 All](../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1243-L1249)
仍逐行显示小计，不检查该端覆盖。故不能照搬无事件时的占位小计。

- 已登记的整库移走、不可读或已提交谱系欠证，按覆盖不全处理。获知失效后的
  [直接 v1 构建](../../../internal/desktop/desktop.go#L306-L314)（含派生缓存命中）、
  Today 和完整 serving 的 v1 负载均按同一已提交状态设置上述 partial 和告警；
  不依赖新字段或只改外层 serving。旧 App 据此标部分覆盖，
  [App Group](../../../apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift#L22-L35)
  传递该位，[旧 Widget](../../../apps/macos/AgentDeckWidget/WidgetDomain.swift#L408-L414)
  在仍有数据的 All 上给出部分提示。
- 新构建时，失效后若该端窗口内无已记事件，沿用
  `unavailablePresentationScope` 的既有形状（各族不可用，集合为空数组），不发该端
  计价 scope 和任何零小计。若有留存，逐期间保留有事实的值、计价与小计，仅省略
  无事实且已失去零值依据的期间项、对应计价项和小计；例如今日无事件、近七日有量，
  今日不可用，近七日仍可读。按事件证据判断，不能按金额或 Token 是否为零过滤。
  保持健康端、All 及 `client_subtotals.available` 可用，留存只计一次。恢复后按新一轮
  完整证据恢复真零，并只解除该来源的缺口。空观测复验和登记版本、轮次提交以 T1、T2 定稿为准。

[宿主](../../../apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift#L369-L395)
传递该用量投影，不补缺省行。[Widget 单端](../../../apps/macos/AgentDeckWidget/WidgetDomain.swift#L332-L352)
按选择找范围，[XL](../../../apps/macos/AgentDeckShared/WidgetClientComparison.swift#L131-L143)
逐端匹配。新读者本地仍可选 OpenCode，缺范围仅该端不可用；旧读者的原范围和会话批不变。

### 来源事件与自动刷新

App 持续唤醒、其他端静止时，写入、移走或原子替换 OpenCode 库也应触发一次有限
刷新。现有 [sourceRoots](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L63-L80)
只登记原三端，[通用文件分类](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L142-L145)
只识别 JSONL 和 Codex 压缩日志。按[自动更新契约](../../specs/cli-design.md#L3448-L3459)
补齐以下入口，沿用同一个监视器和协调器。

- **监视根与读库根一致。** [默认 helper](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L1260-L1274)
  与[隔离环境](../../../apps/macos/AgentDeckApp/AgentDeckApp.swift#L340-L364)各自使用与
  监视器相同的 HOME。监视器只登记[标准目录](#标准读取位置)，已有父路径的物理化
  仅用于匹配 FSEvents。
- **目录生命周期。** 复用[最近已存在祖先](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L94-L139)
  订阅，缺目录时保留目标路径，不创建目录。订阅保持有效时，按路径组件匹配实际收到的
  目标目录创建、移走、改名、替换和直属文件事件，不要求回调时文件仍存在。过滤同前缀、
  兄弟及无关子目录。分类器能处理收到的丢事件标记，不能保证订阅路径被替换后恢复，
  见[共有限制第 5 项](#与既有客户端一致的已知限制)。
- **事件分类。** 仿照 [Antigravity 的精确匹配](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L284-L298)，
  仅匹配该目录直属的 `opencode.db`、`opencode.db-wal`、`opencode.db-shm`、
  `opencode.db-journal` 的创建、写入、移除及改名替换。冻结样本确认 DB 与 WAL；
  SHM 与回滚日志按[现有 SQLite 边车命名](../../../internal/store/store.go#L914-L921)
  在出现时识别，不要求它们常驻。忽略其他库、备份、设置和无关 JSONL。事件只提示
  重新发现，不能据此认领数据库、推断缺席或更改已计用量。
- **请求与开关。** 纯 OpenCode 变化只置 `sourceChanged`。在[丢事件恢复分支](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L209-L232)
  也须将该根排除在直接额度触发集合之外，不能仅以“非 ACP”判定。混合批次按
  [既有逻辑分别取或](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L260-L281)，
  不吞旧端的独立额度事件。经 [receive](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L316-L336)
  和 [App 来源回调](../../../apps/macos/AgentDeckApp/AgentDeckApp.swift#L497-L524)
  调用 `enqueueAutomaticRefresh(trigger: .sourceChange, fromWatcher: true)`。
  沿用[限频和退避](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L24-L45)
  及[入队合并](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3200-L3215)：
  来源刷新启动至少间隔 30 秒，运行中突发合并为一次后续刷新，失败按现行退避。
  [关闭](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L428-L467)后停止监视、
  取消待处理的监视请求；唤醒和重新开启沿用现有核对，启动和手工刷新不变。
  本地用量不增定时扫描，额度计时器不负责补扫；全刷中旧端已有额度规则不变。

### 来源失效如何传到读者

按主线 `24b081e1` 对照 Codex、Claude、Antigravity。事件入口先请求扫描；从核心库一行起，比较前提是已提交覆盖不全，
同时有健康端用量。正常确认文件删除未必触发覆盖不全。四端在相同阶段使用同一套
恢复、安装、发布和显示规则；新生成负载按[范围准入](#桌面-v1-范围准入)处理。

| 环节 | 现行判断与 OpenCode 处理 | 共有限制 |
| --- | --- | --- |
| 来源事件 → 扫描请求 | 开启自动更新时按[标准目录和 SQLite 事件](#来源事件与自动刷新)进入既有来源变更全刷。状态由扫描提交，单独的 OpenCode 事件不直接请求额度。 | 5、6 |
| 核心库 → 新投影 | [覆盖终态](../../../internal/store/source_coverage.go#L279-L293)即使零来源也推进修订。事件[分区](../../../internal/usage/projected_events.go#L178-L183)和[派生缓存](../../../internal/desktop/derived_cache.go#L231-L256)可复用事实。新构建消费 T2 四态，命中缓存也不把旧空值当有效覆盖。 | 无 |
| 新 v1、Today、完整 serving | [部分覆盖](../../../internal/desktop/serving_cache.go#L261-L268)沿用 partial 和告警。原三端有其他端事件时仍可能生成零占位小计；OpenCode 对已知失效的期间和小计执行上文省略规则。 | 旧文件另见下一行 |
| serving 文件 → helper | [Today 可保留完整文件](../../../internal/desktop/serving_cache.go#L312-L337)。身份、版本、epoch、当日窗口等校验通过时，[修订变化标 stale](../../../internal/desktop/serving_cache.go#L462-L508)，[可直接返回旧负载](../../../internal/desktop/serving_cache.go#L184-L208)。沿用原校验和回退。 | 1 |
| helper → App | [冷读 wire v2](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L864-L888)不经过流去重；[本地](../../../internal/scanruntime/serving.go#L623-L631)和[跨进程](../../../internal/scanruntime/scanruntime.go#L650-L654)流按发布 ID 去重，[新构建另有 ID](../../../internal/desktop/serving_cache.go#L276-L306)。沿用原协议。 | 无额外限制 |
| 启动、安装 → 菜单栏 | [启动外层](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2920-L2956)可在安装前舍弃迟到恢复。[安装器](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3021-L3073)可暂存，拒绝跨日和以窄结果覆盖当日完整发布。菜单栏读已接受的[期间](../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L921-L927)与小计，不跨发布合并。 | 2 |
| App → App Group | [安装时排写](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3074-L3081)取决于成功全刷后的暂存释放或有效额度投影变化。[全刷成功](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3565-L3576)正常发布，[失败或相等额度](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L3329-L3359)不补写。沿用原触发。 | 3 |
| 有序写入 → 重载 | [发布器](../../../apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift#L60-L146)拒绝旧序号，提交后按[语义差异](../../../apps/macos/AgentDeckShared/WidgetSemanticProjection.swift#L72-L94)请求重载。差异为空只省重载，未知基线沿用全种类请求。 | 3 |
| Widget 文件、时间线与图表 | [非占位条目](../../../apps/macos/AgentDeckWidget/WidgetTimeline.swift#L106-L142)从[现存文件](../../../apps/macos/AgentDeckWidget/WidgetSnapshot.swift#L245-L271)读取一次。期间与独立日序列分别消费，沿用连续日、小时桶和原有缺序列回退。 | 3、4 |
| CLI 文本、交互与 JSON | 独立读取核心库。[summary、stats](../../../cmd/agentdeck/main.go#L4437-L4512)沿用扫描错误和存储模式覆盖告警，[sessions](../../../cmd/agentdeck/main.go#L4636-L4645)沿用已存会话行及其告警。沿用 stderr、交互详情及 [JSON 信封](../../../cmd/agentdeck/main.go#L5156-L5193)。独立对账按四态和[旧结果](ux/cli.md#状态与英文终端标本)显示来源原因及原时间。 | 不经过桌面缓存 |

### 与既有客户端一致的已知限制

以下是四个客户端共用路径的既有行为。它们影响读者看到的时间和空值表达，不会
撤回或重记历史。删除或移走来源仍保留已计事实，同一用量接管排重、同键更正照旧。

1. **完整文件滞后。** 在覆盖终态提交后、新完整文件写出前退出，或仅有窄发布时，
   同日冷启动仍可能读出旧零和原来的 partial 值，菜单栏与随后转码的 Widget 均可能
   滞后。包括 OCS-R7-F1 的可读替换库。下次成功构建并接受反映该终态的完整发布后
   菜单栏更新；完整文件被替换或不再通过原窗口校验后，冷读不再复用它。
2. **OCS-R7-F3 启动顺序。** [750 ms 回退](../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2893)
   后若全刷先安装完整零值，迟到恢复只在当前为窄、恢复为完整且身份与版本相容时
   才能进入安装器。已有完整发布时，即使迟到结果含更新的失效信息也会被舍弃。
   菜单栏等待下一次成功接受相应发布；关闭自动刷新时可能需手动刷新，没有固定期限。
3. **宿主和时间线滞后。** 冷读安装后，额度不变、全刷阻塞或失败时可能没有写入。
   Widget 新读取仍取旧文件，直至宿主成功发布带新状态的快照。已生成的条目要等
   WidgetKit 实际重新读取；[建议刷新时间](../../../apps/macos/AgentDeckWidget/WidgetTimeline.swift#L5-L17)
   不是系统交付期限。仅有 CLI 提交不会直接写 App Group。
4. **OCS-R7-F2 连续序列。** 昨日有量、今日无事件时，[日与小时序列](../../../internal/usage/presentation.go#L525-L538)
   仍给空桶补零。即使新负载省略今日汇总和小计，[XL 七日趋势](../../../apps/macos/AgentDeckShared/WidgetClientComparison.swift#L131-L163)
   只要七日合计可用且[日期连续](../../../apps/macos/AgentDeckShared/WidgetClientComparison.swift#L192-L202)，
   就可包含今日零点；[量级趋势与节律日历](../../../apps/macos/AgentDeckWidget/WidgetDomain.swift#L540-L550)
   也独立取日序列。XL 今日项缺失时不会进入小时趋势。单纯刷新不能消除长周期的补零；
   该日事实补入并重新发布、复证确认为零或该日移出相应窗口后，歧义才消失。

5. **OCS-R9-F1 实际订阅路径失效。** [四端共用的流](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L108-L131)
   订阅目标父目录或其最近已存在祖先，仅启用 `UseCFTypes | FileEvents`。macOS SDK
   `FSEvents.h` 的 `kFSEventStreamEventFlagRootChanged` 要求创建流时启用
   `WatchRoot`。现有[回调与停止](../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift#L316-L345)
   不重新选择订阅路径。若被订阅的目录本身或其祖先改名、移走后原位重建，不能保证
   收到变更或继续看到新对象的写入。此时菜单栏和 Widget 可能沿用旧发布，直至其他
   来源变化、手动刷新、唤醒或重启触发成功的扫描与发布。一次补扫不保证重绑；
   重启或关闭后重新开启自动更新会重新建立监视。原三端同样受限，不单独为 OpenCode
   增加重绑、上级订阅或轮询。

6. **环境变量改道的位置不被发现。** 与[手册的既有读取根规则](../../specs/cli-manual.md#L529-L541)
   一致，客户端用环境变量将数据写到标准位置之外时，AgentDeck 不查找或监视改道位置。
   例如设置 `XDG_DATA_HOME` 后只有改道目录有 OpenCode 数据，标准库从未登记且不存在，
   该端显示未发现或无数据，不报错、不填真零、不影响其他端。两处都有库时只读标准库。
   若曾登记的标准库后来移走，仍按[已登记后缺库](#桌面-v1-范围准入)处理，
   不撤回已记用量，也不从改道位置补读。

### 桌面 v1 同名模型兼容

[旧 Widget](../../../apps/macos/AgentDeckWidget/WidgetViews.swift#L1924-L1927) 用
[client 和 model](../../../apps/macos/AgentDeckShared/DesktopWire.swift#L819-L838)
作为行 ID；[旧 App](../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1179-L1195)
有计价时使用 client/key。两处都不能靠新字段消除旧读者的冲突。

- 在 Go 桌面 wire 边界，All 和单端的 OpenCode 模型行均明确填 client。每个三元组只
  发一行，旧 `model` 及计价模型行 `key` 均为同一可读限定名 `provider-a/model-x`。
  两段分别将字面 `%`、`/` 转义为 `%25`、`%2F`，非 ASCII 按 UTF-8 逐字节百分号
  大写十六进制编码，避免 Swift 规范等价合并；拒绝控制字符和非安全标签，不截断成键。
  不按是否有同名动态换键。原三端保持原样，CLI 结构化字段、源键和计价键不改写。
- 同行附安全的 `provider_id`、`model_id`。新读者两项齐且重编码一致才用原始三元组
  做身份（按 UTF-8 字节区分）、显示原模型及 Provider 副标；缺失或不一致整行回退
  原 v1 标签和键，不拆字符串猜分组。没有第二组可累加的明细。App Group 透传兼容
  基础行与两可选字段；旧宿主重编码丢扩展仍可读。模型数、排行、缺价与计价状态均
  在截取前按同一组确定。若安全校验或大小限制不满足，沿用失败处理，不发布半组。
- 用仅 OpenCode 有量的 All 窗口冻结旧 App 计价开/关、旧 Widget 前四及新旧 App
  Group 冷读。两条同名各 115，旧 ID 唯一且标签可辨，新端保持分行，总量均为 230；
  调换顺序和跨刷新不串行。另测分隔符、转义字符、旧发布缺扩展与缺 scope。

### 用量筛选与会话批次分离

在 `DesktopWire.swift` 定义独立用量客户端名单（`all/codex/claude/antigravity/opencode`），
供 `MenuBarViewModel.swift` 的筛选和用量范围使用；`WidgetClient` 和 XL 对比用其
适用子集。`DesktopSessionScopeSelectionV1.clients`、`WidgetSessionScopeBatch.swift`
和 Go `internal/desktop/session_scope.go` 不扩名单：会话 origin 批次继续四范围 ×
三期间、固定 12 项，同一代际/时间的原校验保留。选择 OpenCode 时不发 origin scope
请求，不把新用量范围插进已有批次。这样旧发布可用、其他客户端继续可读，也不为没有
会话 origin 数据的一端改两个语言的批次兼容协议。

菜单栏现有用量/会话页只取用量发布里的会话去重数和可核实的安全项目标签；origin
范围选择、全文、Activity/Workflow/Tooling 对 OpenCode 使用不可用态。
[当前项目数](../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift#L1071-L1075) 来自
sessionStatistics。改为对 OpenCode 从同一期间用量 totals.sessions 和新增可选
`usage_projects`（仅 App 用量期间，去重数及有界安全标签，不入 App Group）取值。
按谱系和原生项目号去重，缺关系不补猜，不能证明总数则显示横线，能证明的标签仍可读。
[同步、重试和取视图](../../../apps/macos/AgentDeckApp/SessionScopeController.swift#L403-L447)
入口均前置排除 OpenCode，切入时隔离尚未返回的旧选择，切回复用合法批次；
面板就绪以该端用量为准，不能由 origin 缺席把整页置灰。Widget
用量计数同理，不以 origin 数或 All 范围回填。旧发布缺用量 OpenCode scope 只令
该端用量不可用；已有 12 项会话批仍可继续读。Go 任务验证 producer 12 项和同代
一致；Swift 任务验证旧/新用量发布均接受合法 12 项，缺项、错代或 15 项仍整体拒绝，
OpenCode 切换不触发批次失效或额外探测。Provider 切换/订阅枚举不变。Widget 仅读
宿主发布；Swift 不直读源、core SQLite 或用户配置。

T1 接口评审后可实现源适配和独立对账；接入共享写入口前须由 T2 接受列与事务约定。
数据装配顺序 T1 → T2 → T3；桌面集成以先装配的 T5 420 pt 窗口为基线，T7 独占
额度/账号投影，额度刷新不推进用量观测。任何与 T1/T2 已通过接口
不相容的地方返回设计评审，不在消费端另造一套公共身份或写入口。
