---
status: historical
created: 2026-12-01
retired: 2026-12-09
---

# Antigravity 本地支持 — 架构

设计基线为 `51608645a9ffdf7f8e98415fa92a95d0c5447af0`（Core Schema 39）。以 [需求](requirements.md) 的 Epoch 7 边界和 [CLI](ux/cli.md)、[菜单栏](ux/menubar.md)、[Settings](ux/settings.md)、[Widget](ux/widget.md) 的框架为输入。下文标明基线缺口及其拟定契约。原生字段的证据范围为 `agy` 1.5.21，合成标本用于验证投影及交互。2026-12-03 用户修订以 [1.5.22 发布说明](https://github.com/google-antigravity/antigravity-cli/releases/tag/1.5.22) 作为官方 `agy usage` 能力证据，修订条款集中在 §4.4–4.6、§5.2、§8 和 §9，在重新评审前不属于已审定契约。

## 1. 客户端域与发现

| 客户端域 | Go 边界与入口 |
| --- | --- |
| 观测、用量与会话 | `internal/ingest` 发现原生来源，`internal/usage` 汇总与计价，`internal/session` 建立清单与全文索引，`internal/sessionorigin` 分类。用量、会话 CLI 接受 `antigravity`，包括 `session exclude --kind client --value antigravity` 与 `session classify --client antigravity`。保留各入口自己的缺省、跨端 ID 歧义、过滤和分页契约。 |
| 扩展与诊断 | `internal/extension` 接入 `antigravity` 的扫描和稳定 ID。显式 `--client` 用于 `extension list`，`scan\|doctor` 枚举所有支持端，`show` 使用全限定 ID。`internal/doctor` 汇报原生发现、能力和管理命令所有权。 |
| 额度、界面和便携数据 | `internal/quota.ClientAntigravity`、`internal/desktop` 的 usage/sessions/subscription 与 Swift/App Group 使用 ID `antigravity` 和显示名 `Antigravity`。备份保存已获准观测事实及显式索引，清理本机额度和管理状态。 |
| Provider、Credential 与运行时归因 | `provider add\|update` 和 `credential add\|update` 校验 `--clients` 每项，`provider use` 和 `credential list` 校验 `--client`。`provider status [name]` 保持双端矩阵。`run <client>`、`shell env <client>`、`shell setup\|status\|remove`、`shell-init` 和 `usage hook` 的客户端域仍为 Codex、Claude。`usage hook setup\|status\|remove --client all` 展开两端，`usage hook event <client>` 只接受两个具体端。所有拒绝先于配置、凭据和进程副作用。按 [CLI §1](ux/cli.md#1-入口) 保留精确 stderr、`invalid_argument` 和退出 2，包括 event 的既有纯文本限制。 |

`internal/platform` 持有原生路径准入，`internal/ingest` 在一次发现中为用量和索引共享来源代次。原生根为经确认用户 home 下的 `.gemini/antigravity-cli`、`.gemini/antigravity`、`.gemini/antigravity-ide`，分别标记 CLI、App 2.0、IDE。以物理 home 为锚，从目录描述符逐级检查，拒绝空组件、`..`、符号链接、非预期文件类型和越界目标。对假定不存在的项保留父目录锚，实际打开时重验。禁止从 `GEMINI_HOME`、`ANTIGRAVITY_*` 或 `AGY_*` 选择数据根。只枚举本文点名的文件和目录，跳过独立 Gemini CLI 的顶层设置、凭据、账号、状态、项目及信任文件，并拒绝解析到 `~/.t3/userdata/providers/antigravity/*/antigravity-acp` 的输入。生产写入还须独立通过 `GuardClientWrite`，隔离 `--state-dir` 只隔离 AgentDeck 自身的存储。[路径守卫](../../../../internal/platform/client_guard.go)

仅在主动查询需要执行时，按 `exec.LookPath("agy")` 解析可执行程序。仅 `exec.ErrNotFound` 可尝试 `~/.local/bin/agy`，`ErrDot`、拒绝的路径和其他错误直接返回。固定候选沿用 Claude 执行器按内核顺序解析链接与 `..` 的策略，校验目录所有权、组及其他用户写位、sticky 位、最终文件类型和权限，以及各部件允许改写或删除的 Darwin ACL。只执行校验后的真实绝对路径，拒绝 ACP 隔离根或 App Bundle 内路径，发现时不遍历 `/Applications/Antigravity.app`。诊断可用同一查找逻辑检查存在性，禁用试运行。[执行文件信任链](../../../../internal/quota/claude_exec.go)

## 2. 会话采集、工作信号与计价

### 2.1 原生来源与增量收敛

每个获准根仅在 `conversation_summaries.db` 的只读 SQLite 快照内以显式列名读取 `conversation_summaries`。适配器验证列的类型、大小及可选性，未知或损坏的 schema 发出当前覆盖警告。对主库和现存 `-wal`、`-shm` 使用 §1 的无链接准入。SQLite 的主库及侧车只读通过同一受限打开边界，禁止在原生目录创建 sidecar 或执行 checkpoint。无法以只读方式打开 WAL（包括活跃库缺可信侧车）时记为暂不可读并重试，禁止用 `immutable=1` 忽略 WAL。

| 摘要列 | 消费方式 |
| --- | --- |
| `conversation_id` | 以原字节串匹配会话及 StatusLine。检查其为单一安全文件名组件。逻辑会话键为 `(antigravity, conversation_id)`。 |
| `workspace_uris`、`project_id` | 解析本机文件 URI（空 authority 或 localhost，拒绝凭据、查询和片段），复用物理项目归属与稳定项目键。URI 仅作项目提示或已有项目扩展发现入口。原生 ID 只作同端项目关联。 |
| `app_data_dir` | 接受三个获准根的绝对路径或对应的固定目录名，两种形式均通过相同的物理校验。缺省且摘要来源自身合法时使用该摘要根，错误或越界值使该来源不可用。 |
| `last_modified_time`、`last_user_input_time`、`step_count`、`status` | 用于摘要代次、清单时间及有证据的会话状态，非法或缺失保留未知。摘要时间和文件时间均不代替调用时间，也不单独证明一笔用量已结算。 |
| `parent_conversation_id`、`nesting_depth`、`agent_name` | 同代父子关系的结构化提示，按 §2.2 与调用证据联合分类。 |
| 可选 `raw_summary` | 从 `agy` 1.5.21 的 `CascadeTrajectorySummary` 有界投影字段 22 的 `BRAIN_UPDATE`（16）。字段 17 内的 `root_conversation_id` 必须等于本行会话 ID，且父 ID 为空、深度为零或缺省。只保留类型判定，跳过其余 Protobuf 内容。 |
| `title`、`preview` | 经用户可见来源验证后用作显示。无法确认可见时使用已获准的日志文本或现有标题回退。原始摘要预览不进入 FTS。 |

日志限定 `<app-data-dir>/brain/<id>/.system_generated/logs/transcript.jsonl`。主日志确认不可用、且备用 `transcript_full.jsonl` 形状可识别时选备用。二进制 `conversations/<uuid>.db` 不是独立来源、不在监听范围内，只在读取对应日志时按需补全旧响应缺失的模型名与 Token 数（2026-12-08 用户决定，规则见 `cli-design.md`）。FSEvents 和 `agentdeck watch` 共享路径谓词，监听三个根的摘要库、侧车与两种日志，另监听 CLI 根的 `settings.json`、`cache/onboarding.json` 触发本地额度重验。可监听最近已存在的合格祖先以检测创建，目录恢复事件只重新枚举白名单。文件监听不启动额度命令。[发现](../../../../internal/ingest/ingest.go) · [FSEvents](../../../../apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift)

`internal/scanruntime` 复用共享发现、来源身份/代次、物理游标、前缀校验和事务发布。`internal/ingest` 提供摘要与日志解析，保留完整行边界。仅在同 inode、前缀一致且尾部完整时增量读；轮换、截断、权限恢复及 parser 版本变化从新快照重放。摘要、sidecar 或日志读期间代次变化时不推进游标，标为局部覆盖并重试。主/备切换及三个根的复制使用同一逻辑会话键。主日志优先于备用，同级按 CLI、App、IDE 再按规范路径稳定选源，保持已有已确认事件的所有权。跨根副本和实际提供恢复记录的同目录备用日志参与检查点身份，任一变化均触发用量与会话重读选定日志。暂时无法打开会话库时，检查点记住所见快照，快照变化后重放。主机创建或写入私有副本失败时，同一数据库观测还在下一轮重试一次。缺失或暂不可读的库不使会话重放丢失已证实前缀的模型，条件是恢复证据未变、扫描未报告冲突且后续记录未提供可识别模型。同一步不一致的副本不合加，保留可验证的既有值并标部分覆盖。选定日志超过 256 MiB 时停止补全，有获准跨根副本则以冲突标记无法核对一致性。没有既有值时使用获准主来源，无法确定其值时保留缺口。游标和该源的规范化用量/信号在同一 core 事务中发布，索引以自己的事务替换该会话的可见快照。Serving 只将共同完成的清单批次发布为全覆盖。[扫描与发布](../../../../internal/scanruntime/serving.go) · [用量 upsert](../../../../internal/usage/usage.go) · [索引管线](../../../../internal/session/source_pipeline.go)

已确认的 `clean\|compact` 或文件删除按现有缺失来源核验，在所有获准位置都确认消失时移除当前来源、会话清单及 FTS 索引。重放受支持的紧凑日志时按逻辑会话和步骤收敛，仍保留已确认的历史 `usage_events` 与计价证据。暂不可读或相邻 WAL 变化保留上次已确认记录，标记不完整。历史消耗仍进入 All 用量。全文索引只接收 `USER_INPUT`、`PLANNER_RESPONSE` 中明确为用户可见的文本，跳过 `thinking`、系统/临时消息、工具参数、调用结果和命令。会话正文专存 `sessions.sqlite3`，核心库只接收用量及安全元数据。

### 2.2 逻辑调用、工具与会话来源

- 每个有效 `PLANNER_RESPONSE` 为一个事件。`event_id` 为经校验的非负 `step_index` 十进制串，`event_key` 取 SHA-256 的十六进制，输入为 `antigravity\x00<conversation_id>\x00<event_id>`。这两个键不含根类型、日志名、offset 或 mtime。使用原始 `model`、实际 `created_at`（RFC3339Nano 归一到 UTC）和已验证的非负整数 Token。保留已知的普通输入、缓存读和输出，缺失或有冲突的数量以 V1 request facts 表示未验证，拒绝溢出和由时间/模型猜测产生的费用。`CHECKPOINT` 只作为扫描/结算线索，拒绝将累计 Token 写成调用或依据它补造模型和时间。
- `usage.Event` 保持现行组件口径，普通 input 为原生 `input_tokens`，cache read 为 `cache_read_tokens`，output 为 `output_tokens`，cache write 为 0。逻辑输入和计价上下文量为普通 input + cache read，价格只对各自组件数量计算一次。用量与 Session Tokens 消费相同的已去重事件。`usage_request_facts` 保存可验证的计价字段及缺口，重放保留与原调用绑定的兼容计价选择。
- 工具活动键由上述逻辑调用键加稳定的工具调用 ID 派生。仅在无 ID 的已知格式中回退到该步骤内的调用序号。用 `internal/activity` 的安全元数据和匿名文件摘要生成 `usage_tool_calls`、`usage_tool_files`、`usage_work_signals`。只从路径参数瞬时派生有盐摘要，状态只有观测到的完成/失败等值，未知留空。获准补名的调用按已存来源、会话、步骤和起始时刻为关联工具补名。即使模型来自同次扫描中另一条未带工具的记录，首次写入的无名工具也采用已接受的请求模型。允许的工具映射如下。[工作信号分类](../../../../internal/activity/classify.go)

| `tool_calls` 的工具名 | 类别、信号证据 |
| --- | --- |
| `read_file`、`view_file`、`grep_search`、`list_dir`、`find_by_name` | `read` |
| `write_file`、`edit_file`、`write_to_file`、`replace_file_content`、`multi_replace_file_content` | `edit` |
| `run_command` | `bash`，只存类别与可证状态 |
| `call_mcp_tool`、符合原生形状的 `mcp_<server>_<tool>` | `mcp`，仅保留合格安全的分组键 |
| `enter_plan_mode`、`exit_plan_mode`、`update_steps` | `other`，并提供 `planning` 证据 |
| `invoke_subagent` | `other`，并提供 `delegation` 证据 |
| `manage_task` 及其余值 | `other`。未知原值不参与新分类。 |

`sessionorigin.knownClients` 统一登记 `codex`、`claude`、`antigravity`。分类目标校验与 `sessionorigin/selection.go` 的 `Selection.Validate` 共享该白名单，Selection 的空客户端继续表示全端。原生适配层输出同代来源证据，分类器复用既有 override 优先级、revision、request 回执及重放。`work` 为可读根会话/未证实子任务的默认。父子关系且可关联父步骤的 `invoke_subagent` 与自动辅助用途，或明确的同代系统维护/后台证据，才推导 `auxiliary`。仅有父子关系、缺少用户文本、标题和 agent 名不构成辅助证据。缺派生为 `unknown`。索引排除与 `--session-scope work\|auxiliary\|all` 仅改变会话或该范围工作信号，All 消耗仍含辅助会话。[会话来源入口](../../../../internal/sessionorigin/sessionorigin.go) · [Selection 校验](../../../../internal/sessionorigin/selection.go)

`antigravity-brain-update-v1` 处理明确标记为 `BRAIN_UPDATE` 的独立维护会话。有效摘要需与本轮获准日志一同发布。缺日志、摘要损坏或副本未能确认同一用途时保留工作视图；同一日志出现用户输入时按用途冲突保留工作视图。摘要用途变化后，旧分类随来源代次失效。项目、标题与工具参数均不参与判定。[摘要投影](../../../../internal/ingest/antigravity_origin.go) · [归约](../../../../internal/sessionorigin/reconcile.go)

### 2.3 模型目录与账单证据

`internal/usage` 复用 V1 pricing facts、`price_catalogs`/`model_prices`/`price_rule_sets` 和本地 `models.dev` 分层回退。先按完整 slug 查 ID 与现有显式 alias，未命中时仅剥离一次末尾 `-low`、`-medium`、`-high`、`-xhigh`、`-max`、`-thinking`，用剩余 ID 重查。此后缀不设置输入/输出 speed tier。匹配须取得唯一、受支持的第一方厂商及对调用时间有效的费率（`google`、`anthropic`、`openai` 等）。内部 ID 只接受完整 ID 或显式别名；`gemini-flash-worker-agy` 与 `gemini-pro-orchestrator-g1-pro` 由用户在 2026-12-07 指定别名到 `gemini-flash-latest` 与 `gemini-pro-latest`。无可信模型、未知组件或同档冲突保留原始 slug、Token 和覆盖缺口，呈现在 `unpriced_models`。已知部分金额标为近似，零价仅来自显式费率或政策证据。[计价读端](../../../../internal/usage/request_pricing.go) · [价格目录](../../../specs/cli-design.md#price-catalog)

`RequestPricingEvidence.Channel` 仅从该次调用或已证实覆盖它的原生时间段派生。`subscription` → `personal_subscription`（合格、已含费用，显示 API 等价），证实 `modelProvider == "gemini"` → `api_key`（按用量计费、排除订阅估值），缺证据 → `unknown`（API 等价仍可计算）。当下的设置、文件 mtime、当前 HMAC、当前 Provider 选项均无历史证明效力。Antigravity 不写 AgentDeck Provider 选择、运行绑定或推断第三方 Provider 行。账单归因只发布已有证据和相应覆盖率。[通道线值](../../../../internal/usage/catalog_pricing.go)

`catalog_pricing.go` 仅在 `event.Client == "codex"` 且通道为 `personal_subscription` 时查询 `chatgpt_subscription` 政策。Antigravity 调用 OpenAI 模型按适用的 API 等价费率计价，禁止套用 ChatGPT 的长上下文免加价、倍速政策和 `PolicyID`。`session_quota.go` 只在版本登记能以本次调用证据确认共享池时填充 Antigravity 的 `call.Pool`。未证池保留空串，`windowUsage` 将该端合格的时段内空池调用归入 `pool_unresolved`，即使只报告一个窗口也禁止猜测调用归属。[计价政策](../../../../internal/usage/price-rules-v2.json) · [调用估值投影](../../../../internal/usage/session_quota.go)

## 3. 扩展、诊断与备份

`internal/extension` 在 `CanonicalID` 与默认 discoverer 加入 Antigravity 适配器。按 `(client, kind, scope, native_id)` 生成既有全限定 ID，采用既有去重、指纹和能力模型。路径消费使用 §1 约束。

| 作用域 | 具体来源及写入资格 |
| --- | --- |
| user | `~/.gemini/config/{plugins/,skills/,mcp_config.json,config.json,skills.json,plugins.json}` 及 `~/.gemini/antigravity/mcp_config.json`。仅读取各文件经验证的 plugin/skill/mcp 段。 |
| project | 在已准入项目根依次检查 `.agents/`、`.agent/`、`_agents/`、`_agent/`。每层限定 `plugins/`、`skills/`、`mcp_config.json`、`config.json`、`skills.json`、`plugins.json` 的原生可验证段。按首次匹配的层级去重，保留冲突诊断。 |
| 管理 | 缺少经验证的原生开关时能力为只读。仅明确支持的动作进入既有 adoption/指纹/所有权/写入守卫，拒绝其他路径和隐式管理。 |

库存只投影类型、作用域、原生 ID、版本、启用及能力等现有白名单元数据。过滤 `GEMINI.md`、`AGENTS.md`、`.agents/rules/*`、`hooks.json`，以及顶层 Gemini CLI 和 ACP 路径。扫描不启动扩展和 MCP。诊断输出安全原因码，隐藏配置内容、密文、账号、命令原文和原生响应。[扩展入口](../../../../internal/extension/extension.go)

### 3.1 管理命令所有权

`internal/usagehook.Manager.ManagedCommands` 扫原有两端 Hook、Claude StatusLine 及 Antigravity StatusLine，后者通过结构化 argv 验证 `quota capture --client antigravity` 与安装所有者。`internal/doctor/managed_command.go` 继续仅在安装身份已确认时执行 `managed_command_owner`，以真实可执行路径比较，只有 PATH 形式时保留 `path_resolved`。警告为 `managed_command_owner_mismatch`，`reason` 按 `claude,codex,antigravity` 去重排序。文本 `next` 按下表，JSON 原 `recovery_command` 及文本 `recovery:` 都只给首个命令。

| 失配 | `next` 与恢复 |
| --- | --- |
| 仅既有端 | 保持现行 `<Claude / Codex / Claude and Codex> hooks point to another AgentDeck program and are ignored.` 句式。两端 Hook 优先 `agentdeck usage hook setup --client all`，单端 Hook 优先 `agentdeck usage hook setup --client <client>`。仅 Claude StatusLine 用 `agentdeck desktop quota-statusline enable --format json`。 |
| 仅 Antigravity | `Antigravity status-line command points to another AgentDeck installation and is ignored.` 恢复为 `agentdeck desktop quota-statusline enable --client antigravity --format json`。 |
| 混合 | 先输出 `<Claude / Codex / Claude and Codex> managed commands point to another AgentDeck program and are ignored.`，接 Antigravity 单端句，再接 `For Antigravity, use agentdeck desktop quota-statusline enable --client antigravity --format json.`。首个恢复仍按旧端优先级。 |

本主题修复基线 Claude-only 恢复入口漏掉 `--format json` 的问题。旧入口的客户端缺省仍解析为 Claude。诊断保留只读，操作者分别执行各端恢复并受 §4.3 的所有权/授权门禁约束。[现行漏参](../../../../internal/doctor/managed_command.go#L73) · [JSON-only 要求](../../../../cmd/agentdeck/quota.go#L725)

Go 生产端按 `claude,codex,antigravity` 的固定顺序生成 `reason`。同步将 `antigravity`、`claude,antigravity`、`codex,antigravity`、`claude,codex,antigravity` 加入 `DesktopHealthCheckV1.validReasons`、`desktop/fixtures/v1/health-vocabulary.json` 和 Health 双语文案表。双语呈现使用相应客户端名及管理命令类型，单独 Antigravity 使用「状态栏命令」/ “status-line command”，混合端使用「管理命令」/ “managed commands”。合法组合保留原 `recoveryCommand` 和 action，恢复优先级按上表。[Swift Health 解码](../../../../apps/macos/AgentDeckShared/DesktopWire.swift#L1661) · [Health 词表](../../../../desktop/fixtures/v1/health-vocabulary.json) · [Health 文案](../../../../apps/macos/AgentDeckApp/DesktopCopy.swift)

### 3.2 便携性

`backup create` 与 `backup restore` 保留用户选择的 `origin_preferences` 和 `origin_overrides`。`validateOriginState` 的 override 客户端校验接受 `client IN ('codex','claude','antigravity')`，沿用会话 ID、绑定摘要、枚举、revision 和复合键唯一性校验。派生分类、证据及本机 mutation 回执继续清理。

`internal/backup` 在现有加密归档路径内携带允许的设置、历史用量与计价、显式 `--include-sessions` 的索引。对导出私有副本和恢复目标按版本执行同一清理规则。清空现有的 `quota_windows_v2`、`quota_envelopes_v2`、`quota_identities`、`quota_alert_notices_v2`、`quota_session_samples` 和 `quota_antigravity_samples`。旧 schema 对应的旧名额度表按存在性处理。重置周期与投递代次，删除 `quota.statusline` 和 `quota.statusline.antigravity`，保留允许便携的读取/选端等偏好。密钥、原始身份/探测或配置、原生命令/配置文件、管理记录、指纹、回滚备份、App Group、guard/epoch 文件和 `quota-capability-antigravity.json` 能力缓存禁止列入归档。副本启用 `secure_delete`，提交、checkpoint 并用现有 compact 步骤重建，拒绝未完成的清理。恢复在对外提供结果前清本机状态并 mint 新 snapshot epoch，拒绝未知或超前 schema，保持现有目标冲突与回滚规则。禁止复制原生会话文件和写入 Antigravity `settings.json`。目标端重新发现来源及由用户授权捕获。[导出清理](../../../../internal/backup/backup.go#L203) · [恢复清理](../../../../internal/backup/backup.go#L912)

## 4. Option B 额度采集

### 4.1 静态门禁与投影

`internal/quota` 的原生适用性判定由 `internal/desktop` 的只读/TUI/手动入口共享，Antigravity 跳过既有 `provider_selections` 检查。先检查全局读取开关和客户端选择。只在 CLI 根读取 `settings.json` 的 `types.CliSetting` 安全投影及 `cache/onboarding.json` 的经版本验证的非凭据路由证据。主动执行、捕获持久化、采样登记/重放/落定、提醒和界面发布均检查适用性。

| 优先条件 | 当前结果及失效 |
| --- | --- |
| 读取关闭 / 未选 | 禁止探测、采样和捕获持久化。清空显示资格，保留设置上次确认值及安全撤回能力。 |
| `modelProvider == "gemini"` | `non_subscription`，优先于 GCP/onboarding。若前代个人额度存在，走永久失效。 |
| `gcp.project` 或 `gcp.location` 有非空值，或已证企业/ADC 路由 | `route_conflict`，首次显示非个人路由。证实实际改道时作废前代，失效原因为 `non_subscription`。 |
| 未知非空 `modelProvider`、配置不完整/不可读/未能判别 | `route_unknown`，暂停主动及捕获/测量，隐藏当前不可发布读数。仅此状态不永久删除已有个人记录。管理撤回依所有权独立可用。 |
| `modelProvider` 缺键/空且无上述冲突 | 默认个人 OAuth 静态适用。可读的空配置按缺省处理，源本身无法确认时用 `route_unknown`。缺少可选 onboarding 文件仅代表没有辅助证据。无观测时为 `never_probed`。 |
| 当前代明确退出 | 仅真实手动结果的 `Authentication required.` 或经版本样本证明的 StatusLine 退出信号构成 `signed_out`。缺邮箱、onboarding 未完成、设置缺键和普通命令失败都不证明退出。 |

首次确认阻断时 `applicable=false`、`applicable_reason=<reason>`、`failure=null`、`quota_context=null`。有正向失效证据及前代个人额度时，发布 `applicable=true`、`applicable_reason=null`、`failure=null`、`quota_context={invalidated_at,reason}`、`windows=[]`。确认换号、明确退出、非订阅及密钥重置分别使用 `context_changed`、`signed_out`、`non_subscription`、`identity_key_reset`。无前代数据的明确退出用 `failure=signed_out`。暂不确定路线时仅隐藏数值并报告原因，已有失效标记须保留，不能回读前代。普通失败为 `probe_failed` 或 `parse_failed`（格式不支持/损坏，`failure_detail=shape_invalid`），合法结构暂没额度值使用 `not_reported`。同代保留合格旧窗口的原观测年龄，只有更新的有效观测可覆盖普通失败。原因映射与文本分支按 [CLI §2](ux/cli.md#2-额度访问和显示) 的对应语义，用量及会话的状态独立发布。

`agentdeck quota` 在同一 SQLite 只读事务取已存投影及允许的静态信息，`projection=null` 的结果只做本次显示；即时失效也只覆盖内存输出。`watch`、`--local-only` 和 `--legacy-manual` 只取本地信息。Swift 的 `DesktopFullRefreshTrigger` 中 `startup`、`periodic`、`wake`、`sourceChange` 的完整刷新和 30 秒检查都以无标志的 `periodic` 运行 `desktop quota-refresh`，共享 §4.6 的同一到期门禁和间隔，只在到期时启动一次官方 usage 查询，其余时候同样只取本地信息。`manual`、`providerSwitch`、`keyboardRefresh` 走 `legacyManual`，对 Antigravity 只读本地。[刷新触发](../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift)运行额度周期的入口可将确认的适用性/失效提交为新投影。适用性或代次变化走 SQLite 更新与 projection revision，禁止 mtime、重复相同状态或读取触发伪造观测。Swift 只安装同一状态根的单调投影，临时未知或失效状态不能被迟到的旧快照覆盖。[现行门禁](../../../../internal/desktop/subscription_identity.go) · [投影](../../../../internal/desktop/subscription.go)

### 4.2 白名单、窗口与账号代次

`internal/quota` 使用版本化 StatusLine 适配器。适配器 v1 以 `agy` 1.5.21 的 30 字段 `types.StatusLineData` 为参照，拒绝重复 JSON 键、损坏结构和超限捕获。除下表的字段外一律跳过，包括 `context_window.*`。消耗原始载荷只到当前调用内存。

| 原生字段 | 规范化处理 |
| --- | --- |
| `quota.<bucket>.disabled` | `true` 按 §6 写入同代同窗的禁用墓碑，排除该桶的投影、归属、采样和提醒，拦截同代较早的同键帧。格式错误的桶不发布。 |
| `remaining_fraction` | 显式存在、有限且在 `[0,1]` 的 JSON 数字换算 `(1 - fraction) * 100`。其余为未知，与余量及重置独立。 |
| `remaining_amount` | 合法非负 `int64` 直接保留至 JSON（含 0），缺失和无效为 `null`。无单位，不参与百分比、精度、估值和紧张度。 |
| `reset_time`、`reset_in_seconds` | 优先合法绝对时刻，归一 UTC。否则以入口观测时刻加合法可表示的非负秒数。两者都不可用则 `resets_at=null`、`resets_at_reason=not_reported`。 |
| 顶层 `email` | 仅在 Go 内校验与规范化，利用安装侧 32 字节密钥派生 `HMAC-SHA256`。复用 Claude 的受守卫 0700 根及 0600 密钥文件算法，为 Antigravity 使用独立文件 `quota-identity-antigravity.key` 和域 `agentdeck-quota-identity/v1\x00antigravity\x00`。保存比较摘要/本机 key ID 和安全遮罩。原值、原生账号 ID 和域外比较值拒绝持久化。 |
| `conversation_id` | 仅用于在捕获事务中精确匹配等待会话，禁止用作账号、计价或其它路由证据。 |
| `plan_tier` | 接收通过套餐名安全过滤（`sanitizeAntigravityPlan`）的非空值：允许单个空格、每段为字母数字开头的 `._-` 令牌、总长不超过 32 字节，拒绝重复账号地址或其本地部分的名称；不再要求版本样本验证（2026-12-07 用户决定放开显示套餐名）。被拒名称在身份侧为 `unsafe_value`，额度卡的 `plan_reason` 仍为 `not_reported`。身份侧套餐只在整卡归属已确认时进入额度卡的 `plan`/`plan_display`（标题胶囊与 CLI 卡头）；`identity.plan_display` 与登录明细行不受此限。 |
| `banked_resets.{total_remaining,claimable_count,soonest_expire_time}` | 版本化样本确认含义后解码非负计数及可信时间，`total_remaining` 才可用于官方剩余重置。无证据时 `reset_allowance=null`、`reset_allowance_reason=not_reported`。拒绝由 claimable count 推算总量，禁止合并入 Credits 或普通窗口。 |

原生 bucket ID 派生稳定窗口 key（安全的版本登记键，其他为 `agy:` 加原始 ID 的 SHA-256）。保存报告内原生顺序；部分帧未包含的合格窗口保留其原顺序和年龄。共享池、模型池、跨度、标签和精度须来自版本登记的结构证据。未知池不参与估值，标签使用安全通用回退，跨度与精度为 null。空百分比也可作为有效窗口承载重置/未知状态，紧张度和阈值只考虑已知占比。合并以 `client + generation + window_key` 为边界，按观测时间择新，同一时刻以 `antigravity_quota` 优先。`observed_reset_at` 沿用已知同池数值与重置锚的比较，未知值不生成重置或阈值提醒。窗龄沿用已知最短窗的规则；Antigravity 没有已知跨度时，取最早窗口观测与 `2 × quota.interval` 比较。卡头观测来自最新有效窗口。[现有窗口模型](../../../../internal/quota/model.go)

首次身份由授权的、通过静态门禁且具有有效顶层邮箱的 StatusLine 观测或同等的经版本验证的原生查询字段建立。仅保留单调的新鲜身份，沿用 `identity.state/freshness/current_until` 的既有时效规则。每窗 `account_evidence` 来自该次观测与当前同代 HMAC 的比较；观测不带可比账号（usage 读数、不带可比较邮箱的 StatusLine 帧）时，若本代身份为 `identified`、有可比较基线、基线密钥就是本机当前密钥，且客户端未处于签出状态、本次读数未触发失效，窗口沿用该账号、证据位为 1，否则为 0（2026-12-08 用户决定）。沿用的证据只作用于窗口，采样端点与 Credits 不使用。`attribution_confirmed` 仅在当前身份为 `identified`、未到 `current_until`、可发布窗非空且全窗有同号证据时为真，`quota_association` 同步派生。账号更换尚未被观测到时，下一帧 StatusLine 之前的无账号读数会显示在旧账号名下；换账号会开启新一代并清空窗口。

在 SQLite 同一短事务内，确认的新账号、退出、实际非个人路线或 key ID 变化推进 Antigravity 的 `context_generation` 并清前代窗口、套餐/Credits、身份关联、提醒和两条测量槽。保留失效原因和证实的新安全身份。发布使用当前 route、settings、root、generation、entry 水位及 cycle 序号，对迟到输入和与已证新账号矛盾的输入丢弃，拒绝旧观测复活。当前代有效个人读数才能清理失效标记。重验结果使用读取时的安全路由投影，配置指纹只证明路由。账号变化需正向原生证据和当前观测顺序。

首次安装捕获、变更选端/同意、门禁关闭及重新开放均更新持久的 `capture_gate` 与 `capture_open_boot/mono` 水位。入口单调戳须在有效开放水位之后。临时门禁重新开放时保留仍属同一账号上下文的旧数据，暂停期间或开放前已经开始的捕获不能提交。开机变更时先重新验证当前同意、路由及有效的可比身份，再发布新水位，下一次捕获可用。手动周期和 §4.6 计划读取在发起及发布使用同一 `RefreshCycle`，检查 `quota_cycle.revalidate_seq`、原生资格和账户代次以拒绝禁用后重启之间的迟到结果。静态个人路由已知且此前签出时，显式人手刷新仍可确认重新登录。已验证积极登录证据前，采样保持阻断。G4 验证实际身份信号及迟到观测。[既有身份比较](../../../../internal/quota/identity_secret.go) · [身份读法](../../../../internal/quota/identity_snapshot.go)

### 4.3 控制面与被动捕获

`desktop quota-statusline enable|disable --client antigravity --format json` 和隐藏的 `quota capture --client antigravity` 仅接受具体 StatusLine 客户端 `claude|antigravity`，两入口省略 `--client` 仍指 Claude。Handler 进入 `internal/usagehook.Manager` 的按客户端配置管理分支。Claude 保留 `quota.statusline` 和现有文件名。Antigravity 使用 `quota.statusline.antigravity`（缺省 off）、`usagehook-statusline-antigravity-prior.json` 和同端写入恢复记录。管理记录绑定当前物理状态根、经解析的安装可执行程序、原配置内容指纹和已装的 `statusLine` 值，原值只能从私有记录读取。

1. 授权和撤回是显式用户动作。启用须读取打开、选中且路由允许，递交写入前对配置、私有记录、备份和临时写入使用相应路径守卫。只替换 `statusLine` 的值，内容为 `{"type":"command","command":"<经验证并转义的 AgentDeck argv> quota capture --client antigravity","enabled":true,"stack_with_default":true}`，保留其他设置。原值按原始 JSON 字节保存，区分该键缺失。检查现行快照和管理所有权，变化时拒绝覆盖。发现、升级、读设置或 addon 枚举均无授权副作用。
2. `runDesktopQuotaSettings` 和 `runDesktopQuotaStatusLine` 在同一物理状态根取得 `quota-refresh.lock`，从读取当前设置及预览一直持有到写入、补偿和读回完成。只读预览也在该锁下核验，锁忙报告 `busy`，无变更的调用不回写。文件与 SQLite 跨资源提交复用写前记录、原子替换及指纹确认。先向本机私有恢复记录写入旧值、期望安装值和操作阶段，再改原生文件，最终提交 consent。数据库提交失败时仅在仍持有所安装值的条件下回滚文件。若写实际已提交而权限收紧失败，使用既有已提交结果。中断后的读回按实际所有权和 consent 判有效，重放先核对记录与现行值，再执行安全补偿或返回明确的未确认状态。Antigravity 启用在安装命令和提交同意前先按 §7.1 初始化或校准该端投递守卫。
3. 停用优先核对所有权、活动指纹和写入权限，独立于个人路线资格。匹配时恢复原值或删除原本缺失的键。拒绝写入给 `disable_write_refused`，保留已确认设置和恢复资格；启用拒绝为 `write_refused`。外部改动用 `config_changed`，其他安装用 `owner_mismatch`。已安全撤回 consent 但无法恢复时返回 `restore_incomplete` 并保留恢复记录，不把此状态记为已恢复。关总开关或取消选中走相同恢复规则，先检查所有受影响端，任一拒绝时不提交父变更；部分恢复时对已执行的写按指纹补偿，恢复结果按端返回。
4. `quota.Settings` 的 `StatusLineConsent` 继续映射 Claude，新增 `AntigravityStatusLineConsent` 映射 `quota.statusline.antigravity`，由 `LoadSettings` 和写入路径按端持久化。`Validate()` 要求客户端为三端的非空无重复子集，每个 consent=true 都要求总读取开启且该端已选。路线、所有权及权限在管理动作另行核验，允许仍有资格的撤回。总开关或选端提交前先完成受影响端的撤回和恢复判定，再校验并提交整组设置。

`desktop.quota-settings` 保持 `schema_version=1`，扩展以下 `data` 字段。预览由 Go 通过与管理动作相同的受限路径生成，Swift 禁止直读 `~/.gemini/antigravity-cli/settings.json`。

| 字段 | v1 契约 |
| --- | --- |
| `statusline_clients` | 数组，按 Claude、Antigravity 顺序各一条，即使读取关闭或该端未选。字段为 `client`、`consent`（已提交布尔值）、`effective_capture`（当前门禁、同意、所有权及指纹均成立时为 true）、`prior_command_present`（布尔或 null）、`owner`（`self\|other\|none\|unknown`）、`fingerprint_matches`（布尔或 null）、`can_restore`（布尔）、`route_reason`（安全原因码或 null）。未知存在性或指纹状态使用 null，恢复资格须经过正向核验。 |
| `statusline_restores` | 数组，每个本次有恢复结果的端包含 `client`、`outcome` 和安全的 `error` 原因码或 null，包含未完成和失败结果。无恢复动作返回 `[]`。 |
| `settings.statusline`、`statusline_restore` | 旧字段分别保留 Claude 的同意和单端恢复结果。无 Claude 结果时 `statusline_restore=null`。 |

`desktop.quota-statusline.enable/disable` 兼容现有 `data.consent/result`，`result.client` 为本次目标，Antigravity 仅可发布固定的 home 相对路径。原命令和指纹留在 Go。读取或写入失败保留上次确认值，以读回及安全错误驱动反馈。[Claude 现有链路](../../../../internal/usagehook/config.go#L936) · [现有 CLI 控制入口](../../../../cmd/agentdeck/quota.go#L714)

捕获在入口先取得墙钟观测时间和开机单调戳，读取原 stdin 一次。读取私有链路记录并拒绝链接、错误所有者和任何 AgentDeck 管理命令递归。以完全相同的 stdin 执行此前已授权的自定义命令，stdout 逐字节全部转发，AgentDeck 的捕获、失败与报告路径不追加字节。此前不打开 SQLite。读取失败或超过 `MaxStatusLinePayloadBytes` 时照旧链路传原数据并跳过捕获。转发完成后启动唯一的 200ms deadline，解析状态根并用 `store.OpenExisting` 打开已存在的 core，禁止经 `opts.openStore` 在已删除或未初始化的根重建库。检查 schema、同意及选端、管理指纹、当前 native route、代次与安全解析，再用同连接的 SQLite `BEGIN IMMEDIATE` 落库。事务把普通窗口发布和可接受的样本落定一起提交。进入写事务前及提交前重验绑定。任何状态根/迁移竞争、SQLite 锁或写错误、安全校验或时间预算失败均 fail-open 退出 0，放弃未提交数据，已转发的 stdout 保持原字节。

捕获不排队等待 `quota-refresh.lock`，也不在事务内调用外部进程。持有 refresh 锁的手动周期在原生命令执行期间不持 SQLite 写事务。跨路径共享的状态写锁是同一物理 core 的 SQLite 写锁。需要同步系统通知投递代次的捕获只尝试非阻塞获取已初始化的同端守卫，失败即放弃当轮。锁顺序为状态根所有权、控制面 refresh 锁（捕获跳过）、同端投递 guard（需变更时）、SQLite。所有资格和 endpoint 比较在写入事务按当前值进行，避免读后写竞态。

`writeImmediate` 的 `busy_timeout`、回滚与恢复连接 PRAGMA 都受上述同一 deadline 约束。清理可以脱离已取消的写 context，仍使用原截止时间，并将可能阻塞的 SQLite 等待缩至实际剩余预算。预算耗尽时立即经 `conn.Raw` 返回 `driver.ErrBadConn`，让连接池丢弃连接。清理失败也丢弃连接，禁止再追加一轮 200ms 等待。[捕获预算](../../../../cmd/agentdeck/quota_capture.go#L28-L33) · [现有库打开入口](../../../../internal/store/store.go#L369) · [连接与忙限](../../../../internal/quota/identity_write.go)

### 4.4 唯一主动入口

本节标题保留历史锚点。2026-12-03 修订后，本节定义人员显式手动入口，§4.6 另行定义到期的计划 usage 读取。人员亲自用指针或 VoiceOver 激活菜单栏顶栏「手动刷新」按钮，或亲自运行 `agentdeck desktop quota-refresh --format json --manual`，才可触发 Antigravity 的人工查询。`QuotaRequestPriority` 与 `DesktopQuotaRefreshing` 使用下表由低到高的四级优先级，传递至 helper 的对应标志。三个显式标志两两互斥，冲突为 `invalid_argument`、退出 2。

| 优先级 | CLI 标志 | 权限及调用来源 |
| --- | --- | --- |
| `localOnly` | `--local-only` | 只重验本地资格、已存读数及过期状态。 |
| `periodic` | 无 | 启动、30 秒检查、定时等走原定期策略。Antigravity 按 §4.6 判断计划读取是否到期，未到期或不具备能力时仅走本地。 |
| `legacyManual` | 隐藏的 `--legacy-manual` | `⌘R` 的 `keyboardRefresh`、`DesktopFullRefreshTrigger.providerSwitch` 和所有非按钮的旧 `manual: true` / `manualQuota: true` / `.manual` 入口。Codex/Claude 走现有手动策略，Antigravity 仅走本地。 |
| `explicitManual` | `--manual` | Swift 仅接收顶栏刷新按钮的指针/VoiceOver 激活。各已选端按手动策略执行，Antigravity 还需通过 §4.1 门禁。 |

`QuotaRequestPriority.merged` 只在前三级中合并普通请求，禁止自动将 `legacyManual` 升为 `explicitManual`。只有独立、尚未消费的按钮激活能在待执行动作中保留 `explicitManual` 权限，该权限随一次手动周期消耗。若非显式周期已在途，已接收的按钮请求等待自己的显式周期。非按钮事件可等待既有在途结果，禁止继承人工权限或绕过 §4.6 的到期判断生成查询。从 `StableRefreshNSButton` 移除 `keyEquivalent = "r"` 和相应修饰键设置，`⌘R` 由独立键盘命令绑定到 `keyboardRefresh` / `legacyManual`。通用按钮 action 不凭调用本身推定指针或 VoiceOver 来源。自动化和代理用注入的模拟执行器验证，禁止真实 `agy -p`。[刷新桥](../../../../apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift#L2513) · [顶栏按钮](../../../../apps/macos/AgentDeckApp/MenuBarSurfaceView.swift#L741)

- 复用 `store.AcquireQuotaRefreshLockBefore`、`quota.RefreshCycle`、进程内单飞与 `quota.RefreshTimeout=50s` 的总预算，保留已有锁获取、回收及报告保留区。重入同端手动请求复用在途动作，否则按锁截止返回现行 busy 错误。锁在已验证的物理根。发布前重新验证读取/选端、原生路由、环境归属、上下文代次、已绑定等待端点及时间。后台动作不创建人工票据，计划读取使用 §4.6 的独立计划票据，不绑定采样端点。
- 去除 `GEMINI_HOME` 以及全部 `ANTIGRAVITY_*` 与 `AGY_*`（包括 `AGY_ACCOUNT`、`AGY_ADC_AUTH`、`AGY_CA_CERT`、`AGY_DEV_UI_URL`、`AGY_LLM_GATEWAY_MODELS`、`AGY_BUSINESS_PAYGO_TIER`、`AGY_ACP_FORCE_FILE_STORAGE`）。从空环境构造 `HOME`（已确认原生用户目录）、系统提供的私有 `TMPDIR`（不可用则省略）、只含可信绝对目录的 `PATH`、`LANG`/`LC_CTYPE`（安全 locale 值）的白名单。拒绝继承 OAuth/ADC 凭据、代理、网关、动态加载器、证书覆盖和 routing 变量。查找和子进程使用同一 PATH，不经 shell，stdin 直接 EOF。
- 每个人工周期按 §4.6 的能力缓存运行至多一次额度查询。能力为 `usage` 且已登记对应 usage 响应形状时执行 `agy usage --json`。能力为 `legacy_quota`（版本已明确识别为低于 1.5.22 且属于已批准 `/quota` 形状登记的旧版）时回退执行 `agy -p "/quota" --output-format json`。两者发布同一来源 `antigravity_quota`。能力为 `unknown`、`unsupported` 或缺少所选命令的登记形状时，额度命令执行零次，`gate_reasons.antigravity` 使用现有 `probe_failed`，保留同代合格旧窗口。仅登记旧版形状时，人工周期可进行版本查询。识别到 1.5.22 时额度和 Credits 命令均执行零次，识别到已登记的支持旧版时可执行一次 `/quota`。额度命令普通执行失败为 `probe_failed`，已执行且取得的响应不匹配登记形状时为 `parse_failed`，`failure_detail=shape_invalid`。usage 失败后结束该额度查询，不走旧版回退。额度查询成功且该结果或当前同代同可比账号观测明确证明 Credits 适用时，才在相同截止时间内运行一次 `agy -p "/credits" --output-format json`。以前周期的成功结果只有在其版本形状能明确证明适用、比较证据为 1 且当前账号关联仍新鲜时才能复用该适用性。单独的额度百分比、套餐名和 banked reset 均不构成适用性。对 stdout/stderr 流式检测 `Authentication required.`（可跨读边界），立即取消、回收子进程组，确认当前代仍有效后提交 `signed_out`。限制两个流的缓冲，超时、命令失败和未识别形状只发布安全状态。摘要独立于窗口，用 `credits_reported=true` 和 `credits_source=antigravity_credits` 表达已获准成功结果。窗口估值不使用 Credits。响应和原始账单余额均不发布。
- 同一人工周期的版本查询、额度查询和条件 Credits 查询使用同一总 deadline，每次开始前重查证据和预算。预算耗尽、缺适用性证据或前次失败均跳过 Credits 查询。人工 refresh 的 `data.gate_reasons/alerts` 继续沿用现有 envelope。有完整周期结果时退出 0，`gate_reasons.antigravity` 给出门禁或失败原因（例如 `signed_out`），可用时为 null。全命令级状态库/锁错误沿用 CLI error envelope。候选窗口/身份随后的只读投影从已提交状态读取。失败的可重试动作保留同代合格窗口及其年龄。[刷新入口](../../../../cmd/agentdeck/quota.go#L395) · [既有预算](../../../../internal/quota/refresh_schedule.go)

### 4.5 原生证据不足时的确定行为

结构证据已经覆盖 StatusLine 桶字段及 `CliSetting` 静态配置。审批输入提供的终端和 UI 标本为合成数据，无法认证生产 `agy usage --json`、`/quota`、`/credits` 的 JSON 形状、额外 onboarding 字段、退出信号、套餐字面值、实际窗池/跨度或 banked reset 的业务含义。1.5.22 发布说明只证明 `agy usage` 存在、不启动会话并提供 `--json` 与 `--output-format text|json|stream-json`，没有给出字段、窗口语义、身份字段、Credits 是否包含或刷新频率。[1.5.22 发布说明](https://github.com/google-antigravity/antigravity-cli/releases/tag/1.5.22) 交互 `/usage` 文档描述打开面板时从本地和后端刷新、同组模型共享周限额和五小时限额，不能直接套用到无界面子命令的响应。[usage 命令](https://antigravity.google/docs/cli/commands/usage/) 解析器只接受经过 G1 的脱敏版本夹具登记的 JSON 形状和字段映射，`agy usage --json` 与旧版 `/quota` 各自按版本登记。输入不在登记集时返回 `parse_failed`，不得回退到自由文本、`stream-json` 或推断余额。实际窗口使用登记形状中原生报告的事实，会话日志继续只作为用量证据。配置中已证的 Gemini/GCP 判定可用，onboarding 只作正向、有样本的冲突补充。未确认退出信号、套餐、池、精度、重置额度及 Credits 适用性各自保持未知。G1/G2/G4 用真实操作者补充这些记录并执行相应验收。源字段欠缺的具体界面处置见 §8。

### 4.6 官方 usage 计划读取

本节为 2026-12-03 修订新增，在复评前属于草案契约。能力和响应结构分开验证。能力来自 [1.5.22 发布说明](https://github.com/google-antigravity/antigravity-cli/releases/tag/1.5.22) 的 `agy usage` 子命令，响应结构只来自 §4.5 的 G1 登记。Antigravity 服务条款第 6 节和 FAQ 允许通过受支持接口使用未经修改的官方 CLI，并说明滥用、凭据暴露、账号池化和原始代理等限制，因此计划读取只执行 §1 信任链得到的官方可执行文件，不读取凭据，不代理请求，不汇集账号。[服务条款](https://antigravity.google/terms) · [FAQ](https://antigravity.google/docs/faq?authuser=1) 官方来源没有给出轮询频率，频率只由下文复用的现有间隔和退避约束，不表示零风险。

| 判定 | 契约 |
| --- | --- |
| 版本证据 | 版本命令为官方安装教程给出的 `agy --version`。[CLI 教程](https://antigravity.google/docs/cli/tutorial) 人工周期只在构建中存在任一已登记形状（旧版 `/quota` 或 usage）时发现版本，只登记旧版形状时也能冷启动识别旧版。计划读取只在存在已登记 usage 形状时发现版本。不满足相应条件时不查询版本，也不启动额度查询。版本输出格式由 G1 登记，合成夹具按候选格式建模。版本查询沿用 §1 信任链、§4.4 的白名单环境、无 shell、stdin EOF、双流上限和本周期预算。规范化结果写入下述能力缓存，跨 helper 调用复用。 |
| 能力缓存 | 状态根内的本机私有文件 `quota-capability-antigravity.json`，沿用 `quota-identity-antigravity.key` 的 `platform.GuardStateRoot`、仅本人可访问目录和 0600 文件约束，在 `quota-refresh.lock` 内以临时文件加原子替换写入。[既有私有文件](../../../../internal/quota/identity_secret.go) 字段只有记录版本、可执行文件真实路径与 dev、inode、大小、mtime、ctime、mode、uid，规范化版本，`capability=usage\|legacy_quota\|unsupported\|unknown`，构建的登记形状集合摘要，检查时刻以及 `failure_at`、`backoff_until`。不含账号、凭据、命令输出或配置，不进入 Core 数据库、设置或便携备份，不新增设置项。 |
| 缓存校验 | 每次将要执行额度查询前先完成 §1 信任链，再比对真实路径和全部文件事实及形状集合摘要。任何不一致、文件缺失、损坏、链接、所有者或权限不符都视为缺失。`capability=unknown` 只在其 `backoff_until` 之前有效，到期后即使同一可执行文件未变也视为失效。`capability=unsupported` 是已确认结论，保持有效直到可执行文件身份或登记形状集合变化。启动额度子进程前再次比对，若可执行文件已被替换则放弃本次查询并作废缓存。读缓存失败从不当作可信能力。 |
| 版本查询时机 | 仅在缓存缺失或失效、存在相应的已登记形状（人工为旧版或 usage，计划为 usage）、当前不早于缓存的 `backoff_until`，且刷新预算足以完成版本查询与后续额度查询时执行。计划读取只在 §4.6 到期后才评估，人工周期在本周期内评估，每个周期至多一次。命中有效缓存时不启动版本查询。查询失败、超时或输出无法解析写入 `capability=unknown` 并用现有 `nextBackoff` 推进 `failure_at` / `backoff_until`。明确识别的版本按规则写入 `usage`、`legacy_quota` 或 `unsupported`，直到身份或形状集合变化。缓存写失败不阻断本周期已取得的结果，下一周期视为缺失，计划读取仍受 `usage_attempted_at` 间隔约束。 |
| 到期 | 仅 `periodic` 触发评估，启动、唤醒、来源变化与定时完整刷新及 30 秒检查共用同一判断，不按入口另设节奏。读取开启、`antigravity` 在选端内、§4.1 门禁通过且当前代未确认签出、`quota-refresh.lock` 已持有、同端投递守卫已校准。`DefaultSettings` 仍是读取关闭、默认选端 Codex 与 Claude、间隔 5 分钟，`quota.interval` 仍只接受 5、15、30 分钟。[默认设置](../../../../internal/quota/settings.go) 距 Antigravity 行 `quota_envelopes_v2.usage_attempted_at` 已满一个间隔，当前时刻不早于 `backoff_until`，且最新合格的未禁用窗口观测（StatusLine 或已存 usage）早于当前时刻减一个间隔。 |
| 执行 | 到期后先写 `usage_attempted_at`，再按能力缓存决定，缓存缺失或失效时按上行规则至多执行一次 `agy --version`。能力不是 `usage` 或没有登记形状时本次不再启动额度子进程，下一次评估等满一个间隔。合格时用 `quotaProbeInFlight` 单飞启动最多一个字面量 `agy usage --json`，与 Codex、Claude 分支共享 `quota.RefreshTimeout` 总预算。认证提示、取消回收、双流上限和发布前重验沿用 §4.4。 |
| 结果 | 缺少对应登记形状时只提交本地重验结果，额度命令执行零次。执行额度命令后取得的响应不匹配登记形状时为 `parse_failed`，`failure_detail=shape_invalid`。成功按登记形状发布 `antigravity_quota` 来源窗口，清除失败与退避。普通失败、超时和 `parse_failed` 保留同代合格旧窗口及年龄，并用现有 `failure_at`、`backoff_until` 和 `nextBackoff` 退避，从一个间隔起倍增，上限为 `quotaMaxBackoff` 的 1 小时。[退避](../../../../internal/quota/scheduler.go) · [上限](../../../../cmd/agentdeck/quota.go) `Authentication required.` 在当前代仍有效时提交 `signed_out`，之后计划读取暂停，直到 StatusLine 或人工刷新确认重新登录。 |
| 禁止 | 计划分支不执行 `agy -p`，不查询 Credits，不复用或推进 Credits 适用性证据，不绑定或落定 `quota_antigravity_samples` 端点，不创建人工票据。共享 `periodic` 的入口重复触发时只服从上述到期判断，`localOnly`、`legacyManual`、`watch`、会话日志和 `quota sample` 不能触发查询。不新增抖动、工作时段或按代理任务联网的设置。 |

上述列均是 Schema 39 已有的按客户端 envelope 字段，能力缓存是状态根内的本机私有文件，本修订不升级 Core Schema。公共 envelope、`gate_reasons`、来源 ID `antigravity_quota` 和 `quotaReadingSource` 标签保持不变，旧调用方的 `--local-only` 与 `--legacy-manual` 仍只读本地。版本不足时 `gate_reasons.antigravity` 保持本地路径的结果，不新增公共原因码。[调度分支](../../../../internal/quota/refresh_schedule.go) · [执行器](../../../../internal/quota/antigravity_exec.go)

## 5. 采样与估值

### 5.1 登记与重放

`cmd/agentdeck/quota_sample.go` 保留现行 envelope、text/stdout 与 JSON/stderr、参数错误退出 2。由 `internal/desktop.Service.SampleQuota` 将 Antigravity 分派给 `internal/quota` 的本机登记分支，沿用在 `usage_sessions` 按 client + session ID 验证已知会话，复用 `usage.QuotaSampleUsagePending`、最新已准入调用及已有未结算证据规则。抗重放键为状态根、当前上下文代次、采样 ID 和单次端点 token。随机生成采样 ID 及 token，每次登记新端点替换 token，保留 UTC 和开机单调登记时刻。同端最多一个活跃槽和一个最近完成槽。[现有采样](../../../../internal/quota/sample.go) · [结算判断](../../../../internal/usage/quota_sample.go)

| 请求与当前记录 | 原子操作 / 输出 |
| --- | --- |
| `start` 无活跃槽 | 保存 `pending_start` 及登记绑定。退出 0，stdout `Waiting for a start reading` 或 `data.status=pending_start`，省略未观测时间。 |
| `start` 同会话重放 | 返回已有 `pending_start\|active\|pending_finish` 及已知时间。保留槽、token、登记时间。 |
| `start` 其他会话活跃 | `measurement_conflict` / 1，`Another measurement is active`。 |
| `finish` 同会话 `pending_start`，或 `active` 但用量尚未结算 | `unsettled` / 1，`Usage is still settling`，槽及端点不变。 |
| `finish` 同会话 `active` 且用量已结算 | 保存 `pending_finish`，生成终点 token 和登记时间。退出 0，`Waiting for a finish reading`，保留已知 `started_at`。 |
| `finish` 同会话 `pending_finish` | 重放等待状态和起点，保留终点登记。 |
| `finish` 无同会话活跃记录，最近完成槽匹配 | 退出 0，重放该槽的 `complete`、起止时刻及 `quota_valuation`。优先于其他会话的活跃槽。 |
| `finish` 无可重放结果 | 其他会话活跃为 `measurement_conflict`，否则 `measurement_missing`，均退出 1。此动作确认采样账号改变而失效时，返回 `measurement_missing`、`The sampled account changed`。 |
| `cancel` | 清除匹配等待或活跃槽，保留最近完成。退出 0，`data.action=cancel`、`data.status=missing`，文本按是否实际清除取 `Measurement cleared` / `No active measurement for this session`。 |

不存在的会话仍为 `session_not_found`，沿用现行 not-found 退出。登记、重放和落定重验读取/选端及同代原生门禁。禁用读取或未选为 `probe_disabled` / 1。确认非个人、`route_unknown` 或明确退出为 `not_official` / 1。错误 `data=null`、`error.code/message` 对应 [CLI 状态矩阵](ux/cli.md#3-采样与估值状态)。已知目标的安全取消只移除本机活跃槽。采样从未启动子进程来等待端点，也不消费旧额度缓存。

### 5.2 观测绑定、竞争与失效

登记、重放、取消和主动周期复用 `quota-refresh.lock` 管理命令竞争。等待槽提交立即释放锁。与 StatusLine 共用 §4.3 的 `BEGIN IMMEDIATE` 写入边界，所有槽修改、失效及落定由此跨进程序列化。

| 来源 | 捕获前提与写时比较 |
| --- | --- |
| StatusLine | 入口 `conversation_id` 精确等于等待会话，入口观测时刻 `>= registered_at`。只有非空、可验证且相同的 boot ID 可以比较单调戳，入口须严格晚于登记水位。跨开机或任一 boot ID 为空时，须有独立证据证明采集在登记之后，且状态根/代次未变、墙钟严格可排序，否则保留等待。仅墙钟、空 boot 或占位 mono 不足以通过。事务读取并以当前 token、状态和 generation 条件更新等待槽。仅 `pending_start` 可写起点、`pending_finish` 可写终点。 |
| 人员手动查询 | 启动原生额度查询（`agy usage --json` 或旧版 `/quota`）前在短事务读取唯一等待槽并绑定其 `sample_id/endpoint_token/session_id/context_generation/registered_at`。执行生效时刻须晚于登记，结果的真实观测时间须 `>= registered_at`。回写仅接受同一绑定和仍等待的槽；换槽、取消或重登记后的响应禁止落定新槽。无等待槽时照常只更新普通投影。 |
| CLI 只读、启动、间隔、FSEvents、`⌘R`、§4.6 计划读取 | 允许更新资格或显示时效，计划读取还可更新普通投影。禁止消费缓存或将本地操作和计划读取作为采样观测。 |

源端点保存 `ValuationEndpoint` 的 source、观测边界和实际 `ObservedAt`。`SourceAntigravityStatusLine` 是精确点，`ProbeStartedAt == ProbeCompletedAt == ObservedAt == entryAt`。`SourceAntigravityQuota` 的 `ProbeStartedAt` 与 `ProbeCompletedAt` 分别为命令发起与完整接收时刻，观测区间为闭区间 `[ProbeStartedAt, ProbeCompletedAt]`，`ObservedAt` 保存实际观测时刻供展示。主动路径从绑定已提交登记后才发起命令的因果顺序及该次执行的单调时序证明先后，墙钟无法排序时拒绝落定。落定要求本次报告至少一项有稳定窗键、有限占比和可信观测时刻的非禁用窗口。端点同时保存窗键/池/跨度/占比/重置/精度和可得的同代 HMAC/key ID。原始账号、命令响应及 Credits 均排除。时钟无序、当前代不符、账号矛盾或无合格窗时跳过落定，缺账号值时保留未确认。

`pending_finish` 的终点须晚于起点。落定的同一个写事务重新读取目标会话和已准入调用，求出当前 `lastCallAt`，并同时要求 `QuotaSampleUsagePending == false` 和 `lastCallAt.Before(endpointStart)`。StatusLine 的 `endpointStart` 是 `entryAt`，主动查询是 `ProbeStartedAt`。复用现行的 `UsagePending` 注入，将用量查询接口收敛为 `*sql.Tx` 与 `BEGIN IMMEDIATE` 所用 `*sql.Conn` 都可满足的只读方法，保证调用和待结算信号都从同一写事务读取。任一条件不满足或无法验证时保留 `pending_finish` 和 token，由下一次合格观测重试，普通额度投影仍按其自己的门禁发布。

合格起点原子填入 `Before` 并置 `active`。活跃过程中的观测只走普通额度投影，保留对后续比较相关的最早已证中途重置。合格终点填入 `After`、删除旧 `latest`，以同事务把当前记录移动成 `latest/complete`。以实际 `observed_at` 输出 `started_at`、`finished_at`。失败回滚，重放按仍持有的记录回读。确认换号、退出、实际非个人路由及密钥重置对两槽与普通额度一并失效。没有明确失效证明的暂时门禁阻断只隐藏采样投影，保留后续核验机会。

### 5.3 估值供给

`internal/usage` 用同一只读 core 快照加载所选会话 V1 定价、观测窗与测量记录，由 `internal/quota` 计算，CLI 普通与交互 Tokens 共享结果。完整会话总金额和 `--page` 逐笔区分，估值只看所选会话与对应池的有资格调用。沿用 [当前估值规则](../../../topics/subscription-quota-conversion/architecture.md) 的重置、同池、跨时钟、账号、其他本地用量、混合付费、金额完整性和分母约束。

- `pending_start` → `status=pending_start,coverage=unknown,windows=[]`。已有起点的 `active` 和 `pending_finish` 只给 Before，窗口原因用 `measurement_in_progress`，等待终点 `coverage=unknown`。无记录为 `missing`。两端已落定为 `complete`，与逐窗是否可估值分开。
- `validMeasurementSource` 为 `ClientAntigravity` 接受 §5.2 的两个来源。估值的 `readingBounds`、`orderedReadings`、`readingUncertain` 与 `precedes` 分别使用 StatusLine 的精确点和主动查询的完整区间。StatusLine 只在与点相同的时间戳上有边界歧义，Claude cache 的 `fetched()` 和 1ms `fetchPrecision` 不适用于 Antigravity。`ordersCall` 用起点的最晚边界至终点的最早边界判断覆盖，落在观测边界、无法判断先后的调用不计入已覆盖。Antigravity 估值输出的端点 `observed_at`、`started_at` 和 `finished_at` 取相应端点的实际 `ObservedAt`。
- 按稳定窗键及实例配对。缺配对端点为 `window_missing`。异源有两个读数或 `validSample` 遇到未知 `WindowMinutes` / `ResetsAt`，均为 `window_unverified`、`assumptions=[]`、`estimate=null`。无已知池为 `pool_unresolved`。`digestsCompare` 纳入 `ClientAntigravity`，仅比较同代同 key ID 的可比摘要，确认换号时为 `account_changed`。`accountMissing` 的硬拒绝保持仅限 `ClientCodex`。Antigravity 缺可比账号时保留 `account_unverified` 条件假设。
- 只有同代可比窗、可解析的池、完整可定价并且可靠正变化才计算 `C/(d/100)`，`C` 为对应调用的 API 等价，`d` 为已用百分比差。精度已知按既有量化区间求估值范围；其余条件满足且有可用正变化时给有条件点估值，`reported_precision_unknown` 紧随 `reported_usage_settled`。跨源时不计算差量或估值假设。时间 coverage 由目标会话的所有调用时间对可排序端点计算（full/portion）。无调用、任意调用缺时间、端点不能排序均为 unknown。
- `data.usage.quota_valuation` 与完成动作的 `data.quota_valuation` 继续使用 `version=1` 和现行窗/金额/时间字段。新增等待状态允许未知枚举读端局部降级。`quotaReadingSource` 将前述两个 source 分别映射到 `Antigravity status line`、`Antigravity /quota`。后者标签同时用于 `agy usage --json` 与旧版 `/quota` 的人工结果，修订不改标签。在估值路径为 [通用 formatter](../../../../cmd/agentdeck/session_show_text.go#L509) 提供保持大小写的分支，保留 `Quota valuation` 及 `5-hour window` 等原标签，复用原安全清理、窄宽缩进和换行规则。两端已有其它 Tokens 字段不改格式。[估值计算](../../../../internal/quota/valuation.go) · [CLI 估值渲染](../../../../cmd/agentdeck/quota_valuation_text.go)

## 6. Core Schema 40 与升级

Schema 39 核对以 [迁移表](../../../../internal/store/migrations.go)、[版本常量](../../../../internal/store/store.go)、[采样 SQL](../../../../internal/store/quota_session_samples.sql) 和 [会话来源 SQL](../../../../internal/store/session_origin.go) 为准。现行表的客户端列为文本，准入收口在业务域。需要迁移的持久差异如下。

| Schema 39 表/表组 | Schema 40 决策 |
| --- | --- |
| `usage_source_files`、`usage_sessions`、`usage_events` | 路径游标、`(client,session_id)` 与全局事件键已可承载新端，沿用表和索引。新 parser 代次从原生清单重放。 |
| `usage_tool_calls`、`usage_tool_files`、`usage_work_signals` | 沿用已存在的 client、tool key、offset、类别及白名单事实。核对及保留 v39 的 `usage_tool_calls_turn`。 |
| `price_catalogs`、`model_prices`、`price_rule_sets`、`usage_request_facts` | 注册新厂商匹配和来源事实，沿用 fee/catalog 与 event facts 存储。 |
| `usage_runs`、`usage_run_sources`、`usage_run_bindings`、`usage_session_routes`、`usage_session_observations` | 保留旧归因路径，Antigravity 的历史计费写入调用事实，禁止伪造运行包装或 Hook 行。 |
| `providers`、`provider_clients`、`provider_selections`、`provider_credentials`、`provider_credential_clients`、`credential_secrets`、`operations` | 隔离原 Provider/Credential 域，静态门禁不依赖这些表。 |
| `extensions`、`extension_management`、`origin_preferences`、`origin_overrides`、`origin_mutations`、`session_origins`、`origin_evidence`、`origin_adapter_runs` | 复用客户端限定的业务键和既有管理/分类约束。备份恢复的 `validateOriginState` 对 `origin_overrides` 接受 `client IN ('codex','claude','antigravity')`，只迁入 §3.2 的便携选择。 |
| `settings` | 接受第三端读选择，已有缺省为 Codex/Claude。Claude 同意不迁移、不复制到 Antigravity。新增键缺省 off，由成功的人手授权创建。 |
| `quota_windows_v2` | v39 已有每窗 `account_evidence`，`used_percent` 仍 `REAL NOT NULL`。按下方 DDL 添加 known 位、余量、池、精度及禁用墓碑。旧行按默认可读。 |
| `quota_envelopes_v2`、`quota_identities` | 使用各自 per-client 键、已存在的 context/capture、身份、期限与失效字段。envelope 添加 Credits 成功时刻和证据。v39 Claude 调度字段照旧。 |
| `quota_alert_notices_v2`、`quota_cycle`、`quota_projection_revision` | 沿用提醒键、周期及版本水位。Antigravity 通过同端 generation 验证，现有 projection 触发器由窗口/身份/envelope 写入推进。 |
| `quota_session_samples` | v38 表的 active 要求非空起点及 start JSON。保留既有表和触发器，Antigravity 使用下方可持久等待的表。 |
| `derived_snapshot_generation`、`serving_generation`、`inventory_runs`、`source_domain_checkpoints`、`domain_coverage_heads` 及既有 derived partitions/telemetry 表 | 沿用核心/会话 epoch、清单提交及触发器。重建三端派生发布，不引入 Antigravity OTel 记录。 |
| `sessions.sqlite3` | 继续 Session Schema 1。在已有按端来源/元数据/FTS/排除及 session epoch 上接入，索引数据照 §2 收敛。 |

`AntigravitySchemaVersion = ClaudeLocalQuotaSchemaVersion + 1`，`CurrentSchemaVersion = AntigravitySchemaVersion`。在 Core 40 的现有 migration 事务执行如下 SQL。

```sql
ALTER TABLE quota_windows_v2 ADD COLUMN used_percent_known INTEGER NOT NULL DEFAULT 1
    CHECK (used_percent_known IN (0,1) AND
           (used_percent_known=1 OR (client='antigravity' AND used_percent=0)));
ALTER TABLE quota_windows_v2 ADD COLUMN remaining_amount INTEGER
    CHECK (remaining_amount IS NULL OR
           (client='antigravity' AND typeof(remaining_amount)='integer' AND remaining_amount>=0));
ALTER TABLE quota_windows_v2 ADD COLUMN pool_key TEXT
    CHECK (pool_key IS NULL OR (client='antigravity' AND length(pool_key)>0));
ALTER TABLE quota_windows_v2 ADD COLUMN precision_pp REAL
    CHECK (precision_pp IS NULL OR (client='antigravity' AND precision_pp>0 AND precision_pp<=100));
ALTER TABLE quota_windows_v2 ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0
    CHECK (disabled IN (0,1) AND (disabled=0 OR client='antigravity'));
ALTER TABLE quota_envelopes_v2 ADD COLUMN credits_observed_at TEXT NOT NULL DEFAULT ''
    CHECK (credits_observed_at='' OR client='antigravity');
ALTER TABLE quota_envelopes_v2 ADD COLUMN credits_account_evidence INTEGER NOT NULL DEFAULT 0
    CHECK (credits_account_evidence IN (0,1) AND
           (credits_account_evidence=0 OR (client='antigravity' AND credits_observed_at<>'')));

CREATE TABLE quota_antigravity_samples (
    slot TEXT PRIMARY KEY NOT NULL CHECK (slot IN ('active','latest')),
    sample_id TEXT NOT NULL UNIQUE CHECK (sample_id<>''),
    session_id TEXT NOT NULL CHECK (session_id<>''),
    status TEXT NOT NULL,
    context_generation INTEGER NOT NULL CHECK (context_generation>=0),
    endpoint_token TEXT NOT NULL UNIQUE CHECK (endpoint_token<>''),
    registered_at TEXT NOT NULL CHECK (registered_at<>''),
    registered_boot TEXT NOT NULL DEFAULT '',
    registered_mono INTEGER NOT NULL CHECK (registered_mono>=0),
    started_at TEXT,
    finished_at TEXT,
    start_json TEXT,
    finish_json TEXT,
    CHECK (
        (slot='active' AND status='pending_start' AND started_at IS NULL AND start_json IS NULL
            AND finished_at IS NULL AND finish_json IS NULL)
        OR (slot='active' AND status IN ('active','pending_finish') AND started_at IS NOT NULL
            AND start_json IS NOT NULL AND finished_at IS NULL AND finish_json IS NULL)
        OR (slot='latest' AND status='complete' AND started_at IS NOT NULL AND start_json IS NOT NULL
            AND finished_at IS NOT NULL AND finish_json IS NOT NULL)
    )
);

CREATE TRIGGER quota_antigravity_samples_on_session_delete AFTER DELETE ON usage_sessions
WHEN OLD.client='antigravity'
BEGIN
    DELETE FROM quota_antigravity_samples WHERE session_id=OLD.session_id;
END;
```

读写层将未知重置用 Go 零值 `time.Time` 表示。写 `quota_windows_v2.resets_at` 时将零值编码成空串 `''`，`queryStored` 和 `SnapshotReader.Windows` 将空串解为零值，非空值沿用现有时间解析及错误检查。投影为 `resets_at=null` 与 `resets_at_reason="not_reported"`。SQL 的数值占位 0 只为兼容 v39 的 NOT NULL 列。`used_percent_known=0` 解为 nil，禁止更新 `prior_used_percent`、`prior_observed_at` 或进入阈值、排序、估值与 `ApplyObservation` 差值重置比较。差值两侧均须为已知的合格读数，未知占比或禁用行不能作为下一次比较的基线。现行有效 Codex/Claude 数值保留全精度。未知池、精度及余量为 SQL NULL。

Antigravity 禁用帧按 §4.2 的 `observed_at` 和来源优先级覆盖同代同窗行，写 `disabled=1` 墓碑，保留已有的 `observed_reset_at` 和比较历史。首次收到禁用帧也写墓碑，用未知读数占位。合并查询须读到墓碑水位，迟到的更早有效帧无法复活窗口。接受有更新顺序的有效帧时才置 `disabled=0`。同一窗口写事务执行 Antigravity 版 `retainPrunedResets`，对同代 `active` / `pending_finish` 起点的同键窗口，将起点观测下界之后（含下界）最早的已证中途重置保留到 `quota_antigravity_samples.start_json`。发布、归属、采样和通知只消费 `disabled=0` 的窗口。代次清理一并删除墓碑。[基线写读路径](../../../../internal/quota/store.go) · [基线重置保留](../../../../internal/quota/sample_store.go#L114)

`registered_boot` 和 `quota_envelopes_v2.capture_open_boot` 均允许空串，表示 boot ID 不可用。此时登记单调戳 0 仅作占位，端点绑定按 §5.2 的跨开机可排序规则核验，缺证据时保留等待。样本字段由读写层验证 JSON 版本、UTC 和端点顺序。Credits 时刻为空表示没有可发布结果，来源为固定 `antigravity_credits`。同代才读取已存 Credits，普通失败不推进时刻，有已证另一个账号或资格不再成立时清除。最后在同事务记录 `schema_metadata.version=40`，状态根锁下失败回滚，重启按已提交版本重试。成功重跑迁移由版本栅栏跳过全部 DDL。

读端在同一快照按 schema 选 SQL。对 39 及更早的有效查询把新列替换为相应常量/NULL、缺测量分支，并沿用 39/38/36 的旧能力判断。可写入口从旧版逐级迁移，并保留旧观察、样本、配置以及隐私拒绝字段。打开或恢复 Core 时遇到超前 schema 须返回 `schema_ahead` 并引导升级，恢复须在改动目标前拒绝。v40+ 二进制在写库、创建侧车和可写打开前通过只读快照探测拒绝超前库，保持主库与侧车字节不变，而已分发的 v39 二进制打开 Schema 40 时会先执行 `PRAGMA journal_mode=WAL`，随后返回 `schema_ahead` 并拒绝迁移、业务写入、降级和空库覆盖，因此 DELETE 模式主库文件头字节不变的保证从 v40 起适用。

Core 40 的新增客户端 scope 要求重建两域同代 Serving publication。因此 current=40 仅接受 stored=40 的持久双域发布，Go `compatibleServingCoreSchema` 与 Swift `DesktopServingGenerationV2.compatibleCoreSchema` 同步，Swift 最大支持值为 40。旧的合法 v1 导出和 App Group 本地快照仍按 §7 局部读取，旧发布不能冒充 schema 40 的活跃清单。选端设置和现有的两端用量/会话继续可见。backup create/restore 增加新表的版本检测和清理，测试 schema 39、40、ahead 及刚恢复的本地状态。[Go serving 判定](../../../../internal/desktop/serving_schema.go) · [Swift serving 判定](../../../../apps/macos/AgentDeckShared/DesktopWire.swift#L1807)

## 7. Desktop、App Group 和 WidgetKit

### 7.1 发布与兼容

保持 Desktop wire v1 与 App Group schema v1。Go `UsageSnapshot`、`SessionsSnapshot` 和带时间范围、来源覆盖、价格、工作会话覆盖的相关投影使用 `all,codex,claude,antigravity`。现有 Provider 选择投影继续两个客户端。缺 `antigravity` scope 的旧 wire 局部为未知/不可用，返回的明确空 scope 才显示空，All/旧端继续消费原数据。未知新增 source/reason 按安全通用文案降级，禁止整页或整个 Widget 解码失败。Desktop 当前发布区分全局、section 与单客户端不可用，过期、部分覆盖和恢复仍使用现有 publication generation。[Go Desktop 投影](../../../../internal/desktop/desktop.go) · [Swift Desktop wire](../../../../apps/macos/AgentDeckShared/DesktopWire.swift)

| 字段 | Desktop v1 / CLI JSON | App Group v1 / Widget |
| --- | --- | --- |
| 客户端可用及配置 | `available`、`reading`、`clients` 和可选的 `selected_clients` 三端选集，卡片含 `applicable/applicable_reason/failure/failure_detail/quota_context`。 | 仅保留读资格、选端、可用性和安全原因。`selected_clients` 缺席的旧快照按 §7.3 区分已有端记录与缺失端。 |
| 窗口 | `SubscriptionWindow.UsedPercent` 从 `float64` 到 `*float64`，无 `omitempty`，只编码数值或 null。旧 Codex/Claude 有效观测仍为数值。Antigravity 提供 `remaining_amount: <int64 或 null>`，JSON 无单位。发布稳定键、标签、池/跨度/精度、顺序、来源、观测及重置时间。 | `AppGroupQuotaWindow` 只编码 `key`、安全 `label`、`window_minutes` 及原因、`used_percent`、`resets_at` 及原因、`observed_at`、安全 `source` 与 `shared`。数组保留原厂顺序，客户端保留最紧窗键。 |
| 身份 | `identity.state/freshness/current_until/quota_association/email_masked` 及安全套餐/读取原因，`attribution_confirmed` 按完整窗口计算。Antigravity 无验证过的组织字段时保持 nil。 | 只携带状态、新鲜期、关联、允许的套餐及已脱敏邮箱。禁止组织名、账号原值、HMAC/key、私有计划原值。 |
| 重置与 Credits | `reset_allowance`、独立 `observed_reset_at`。适用且读到时追加 `credits_reported`、`credits_source`，缺证据时省略，禁止余额数值。 | 额度窗口重置按已知有效时刻及缺失理由渲染，排除 Credits 及管理明细。 |
| 私有数据 | 管理结果使用布尔和安全原因，测量只发布命令/会话需要的脱敏估值。 | 拒绝指令、命令、指纹、路径、来源原文、会话文本/ID、Override 明细、身份原值/摘要、采样/估值/管理记录、Credits 及原始余量。 |

`DesktopSubscriptionClientV1` 与 `AppGroupQuotaClient` 的客户端准入都支持 `codex`、`claude`、`antigravity`。`DesktopQuotaReasonV1` 改为 `String, QuotaWireToken`，保留既有值并新增 `non_subscription`、`route_conflict`、`route_unknown`、`signed_out` 和 `.unrecognized`。`DesktopQuotaSourceV1` 与 `DesktopPlanDisplayV1.Source` 均新增 `antigravity_statusline`、`antigravity_quota`。未来词值按字段回退，未知来源不显示来源标签，未知门禁或失败原因使用安全不可用文案。Health 恢复动作按 §3.1 的独立词表校验。

`AppGroupQuotaClient.windows` 使用独立的 `[AppGroupQuotaWindow]`，由 Desktop 窗口逐字段构造。该类型的属性和 `CodingKeys` 均排除 `remaining_amount`、原始 pool/precision 与 Credits。任何旧形状的快照读入后也经该类型的白名单投影，禁止将 `DesktopSubscriptionWindowV1` 直接编码进 App Group。`shared` 从登记的共享窗证据单向生成，旧快照缺该字段时仅 Codex/Claude 可用各自既有共享窗键回退。Antigravity 缺标记按未证共享处理。Desktop 和 App Group 的百分比都用 `Double?` 解码，旧数值可读，null、非有限或越界为未知。[App Group 类型](../../../../apps/macos/AgentDeckShared/AppGroupSnapshotBytes.swift) · [现有窗口解码](../../../../apps/macos/AgentDeckShared/DesktopWire.swift#L2234)

**投递守卫。** Swift Desktop 同一投影的观测年龄与代次来自 Go。Antigravity 的四个独立物理对象为锁 `quota-delivery-antigravity.lock`、暂存 `.quota-delivery-antigravity.lock.pending`、状态根目录 xattr `user.agentdeck.quota-delivery-antigravity-lock` 和代次镜像 `quota-delivery-antigravity.epoch`。Claude 使用已有的四对象布局。两个守卫各自绑定物理根 dev:ino、锁文件身份与本端 core 代次，沿用现有权限、文件类型、pending、xattr 和镜像格式检查。

`desktop quota-statusline enable --client antigravity` 在 §4.3 的 `quota-refresh.lock` 内完成初始化或校准后才可安装并确认同意。任何选端含 Antigravity 的 `desktop quota-refresh` 都在 `quota-refresh.lock` 下初始化或校准同端守卫，含本地、周期和门禁阻断的周期。被动捕获只绑定已准备好的守卫，禁止调用 `prepare()` 或修补镜像。代次变化先持该端守卫，再进入 SQLite 写事务，镜像同步成功后才能 `COMMIT`。若进程在写入 `.epoch` 后、提交前崩溃，下一次刷新持有 `quota-refresh.lock` 和该端守卫，以 SQLite 已提交代次修复镜像。

通知端到端按客户端验证。每条提醒已有 `client` 与 `generation`，`desktopQuotaAlertEnvelope` 增加按客户端索引的 `data.state_root_ids`，分别在取 due 候选前后核验 Claude 和 Antigravity 的当次 `RefreshCycle`、状态根和同端守卫。兼容的单值 `data.state_root_id` 仅可作为旧 Claude 字段。新版响应缺某个守卫端的证明时，过滤该端，不用旧单值或其他端补齐。Swift helper 只向各提醒附加此次响应中对应客户端的 proof。若读取无新 map 的旧响应，单值只绑定 Claude；Antigravity 必须有对应 map 项。

`QuotaAlertNotifier` 分客户端取得相应守卫，核验物理根、锁身份、xattr、pending 和 epoch，提交前再比对 client、`stateRootID`、`generation`。仅 Codex 可无守卫直接发送。任一端证明缺失、忙或失效只过滤该端候选，其余端按自己的验证继续。Go `parseAlertID` 接受绑定 `ClientAntigravity` 和代次的现行 `qa2` 键，Antigravity 不接受缺代次的旧 ID。`DueAlerts`、`AcknowledgeAlerts` 分别按端比对守卫、当前门禁及代次，跳过 `disabled=1`、`used_percent_known=0` 或 `resets_at=''` 的窗口。ack 先完整校验 ID，再按端在同一物理根持对应守卫与写事务复核已提交代次，过滤失效的端并幂等记录其余已投递项。Claude 与 Antigravity 的证明从各自的守卫获得，即使物理根 ID 相同也禁止复用。[既有投递守卫](../../../../internal/quota/quota_delivery_guard.go) · [提醒账本](../../../../internal/quota/alerts.go) · [Swift 发送端](../../../../apps/macos/AgentDeckApp/QuotaAlertNotifier.swift)

App 以 `AppGroupDesktopSnapshotV1` 构造字段白名单，`WidgetSnapshotPublisher` 丢弃被新一代超越的写入，在提交前重验时效并按受影响家族 reload。门禁阻断或失效单独发布该端空窗口/安全新身份及原因，即使其他 section 仍在扫描。已获准的新代投影禁止从旧 App Group 回填额度或登录。文件写入失败按现有发布结果标为失效提交未证实，重试最新候选，不把旧 generation 重新标为当前。WidgetKit 已交付的 timeline 由系统选择更新时刻，G4 验证最新的已提交快照及新 timeline，登录在原有 expiry 以 entry 时间自行隐藏。快照不存在、容器不可用、读错误和不支持版本用全局现有文案。App Group 既有文件写/读和 Widget timeline 不启动查询。[App Group 数据](../../../../apps/macos/AgentDeckShared/AppGroupSnapshotStore.swift) · [发布器](../../../../apps/macos/AgentDeckShared/WidgetSnapshotPublisher.swift)

### 7.2 菜单栏与 Settings

菜单栏的全量/客户端选择依次为 All、Codex、Claude、Antigravity，消费 scope 同步金额、构成、归因、Sessions、Work Signals。区分覆盖、成本与活动的独立缺口。使用已审定的窄宽保留全名、行换位、菜单栏固定头尾与滚动规则。额度显示选择的各端，空百分比必须保留空轨道及 `—`，不填 0%、不输出原始余量。计划胶囊、登录、来源、重置和 Credits 采用 [菜单栏 §3](ux/menubar.md#3-统一额度卡) 独立行。Provider 页脚继续两端。[面板数据与交互](../../../../apps/macos/AgentDeckApp/MenuBarViewModel.swift)

刷新协调器按 §4.4 传递 `localOnly`（`--local-only`）、`periodic`（无标志）、`legacyManual`（`--legacy-manual`）、`explicitManual`（`--manual`）。移除 `StableRefreshNSButton.keyEquivalent` 的 `"r"` 绑定，独立的 `⌘R` 命令提交 `keyboardRefresh`。该命令、`.providerSwitch` 及非按钮的旧 `manual: true` 入口走 `legacyManual`，对 Codex/Claude 保留手动行为，对 Antigravity 只重验本地。顶栏按钮的指针及 VoiceOver 路径各自产生同一类 `explicitManual` 请求，每动作仅一次。`QuotaRequestPriority.merged` 和 follow-up 保留触发来源边界，非按钮动作无权升级。

Settings 通过 `DesktopQuotaSettingsResultV1` 消费 §4.3 在 `quota-refresh.lock` 下生成的 `statusline_clients` 预览和 `statusline_restores` 恢复结果，按 `client` 路由到同意/生效、原命令存在性、所有权、指纹状态、恢复资格和路由原因。旧响应继续用 `settings.statusline` 与 `statusline_restore` 恢复 Claude 状态，缺少的预览显示未知。Swift 不直接读取 `~/.gemini/antigravity-cli/settings.json`，只消费 helper 返回的安全值。捕获授权、忙状态、恢复及行内反馈分别跟踪 Claude 与 Antigravity，读取开关/取消勾选按 §4.3 处理。非个人或未知路由仍允许已验证所有权下安全停用，开关成功只在读回确认后呈现。

现有三个固定间隔 5/15/30 分钟、阈值 75/90、重置提醒与通知授权沿用。Codex/Claude 缺省选中，新增第三个独立复选框，至少保留一个端。会话来源弹窗用同一个三端列表查询、应用和撤销 override，保持 revision/request 回执。换端清除旧目标和 revision，在途动作固定原端/原目标。允许完整会话 ID，无索引或无证据时分别显示不可用或 unknown。[额度设置控制](../../../../apps/macos/AgentDeckApp/QuotaSettingsController.swift) · [会话来源控制](../../../../apps/macos/AgentDeckApp/SessionOriginSettingsController.swift)

### 7.3 WidgetKit 配置与布局

用量的 Magnitude、Composition、Trust、Rhythm 共用 `WidgetClient=all|codex|claude|antigravity`，默认 All。Magnitude 复用周期及 7/20/90 趋势桶、部分金额和 Token 回退。Composition 使用模型及各 Token 组分（Antigravity cacheWrite=0），All 才有跨端小计。Trust 用该端今日归因质量及定价覆盖，Antigravity 不生成 Provider 行。Rhythm 使用所选 scope 的 30 日活动、小时热力与 Large 的 90 日背景。缺 scope 按局部不可用降级并保留配置名和周期。

保留 `com.kitdine.agentdeck.widget.quota` 和 `QuotaWidgetIntent.client: QuotaWidgetClient?`，默认 Codex，枚举 Codex/Claude/Antigravity。追加 `@Parameter(title: "Second client (Large)", default: .claude) var secondClient: QuotaWidgetSecondaryClient?`，枚举 None/Codex/Claude/Antigravity。旧安装的有效主槽保持，缺第二槽解释为缺省 Claude，明确 None 为空。Small/Medium 只消费主槽。Large 按顺序取两槽并移除 None 和重复项，未知值按槽给出不可用结果并保留其余有效配置。读取关闭、未选或无值时保留配置槽与其真实原因。[现有 Intent](../../../../apps/macos/AgentDeckWidget/WidgetIntents.swift)

Swift 按以下接口实现配置与渲染。

1. `AgentDeckWidgetEntry` 携带已解析的额度主、副槽。槽可表示已知端、明确 None（仅副槽）或未识别值，和用量的 `WidgetClient` 范围分开。`QuotaTimelineProvider` 在 placeholder、snapshot、timeline 及身份到期 entry 均传递同一解析配置。有效缺省按上段应用，未知配置保留所在槽。
2. `presentedQuotaClients` 以 `[client, secondClient]` 解析呈现的 1–2 槽，先按尺寸取配置，再省略 None 及重复的已知端。每个槽携带客户端及其数据或状态。读取关闭、未选、旧 wire 缺该端、已失效或读数缺失分别保留该槽及其原因，未知配置给本槽不可用。显式 `selected_clients` 判定未选。旧 wire 没有选集时，使用实际同端记录，缺记录按旧 wire 不可用处理。失效槽只显示同代状态与获准身份，窗口为空，禁止其他客户端或旧代填补。
3. `quotaLogin` 与 `AppGroupQuotaClient.shownSignInDeadline` 允许在 `quotaContext != nil`、窗口为空时保留已识别、安全且当前的新代身份；仅 Large 在读取开启、该端仍有个人资格且 `entry.date < current_until` 时显示该遮罩邮箱，明确标为归属未确认。时间线在其 deadline 复制原槽配置并撤下该登录。身份安全检查和套餐替代资格独立，失效无窗仍无可归属套餐，也不回填旧身份。
4. 标头由呈现槽决定。单块显示已配置的客户端名，Large 双块使用独立的 `"Selected clients"`（「已选客户端」），每块标题显示本槽客户端或不可用状态。`quotaScopeClient` 不以用量的 All 表示双块。
5. `quotaNeedsAttribution` 覆盖 Claude 与 Antigravity，按该端全量合格窗的归属状态求值。`QuotaTone(usedPercent: Double?)` 对 nil 返回 `.neutral`，未知显示 `—` 和空轨道。`quotaWindows` 和 `QuotaWidgetFit.visible` 消费 `AppGroupQuotaWindow` 的 `Double?`。Small 选择最高已知占比，同值保持原厂顺序，全未知时取稳定首窗。Medium/Large 依次尝试两行、单行，完整容纳时维持原厂顺序。裁减 Antigravity 先留 Small 首要窗，再按原厂顺序留 `shared=true` 的其余窗，剩余位置按已知占比降序、未知置后、同值稳定的规则填充。Codex/Claude 沿用其共享窗优先策略。

Large 双块正文约 264 pt、间隔 8 pt，初始平分至约 128 pt，另一块可让出预留客户端标题、首要窗或状态及登录归属后的剩余高度。由最紧块求共同字号/条粗，每块独立对齐。单块用现有大号规则。Large 显示裁掉的 `+N` 及无障碍含义。紧张度和归属使用完整窗，脚注用实际显示窗的最早观测。[Widget 领域模型与求解器](../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift) · [时间线](../../../../apps/macos/AgentDeckWidget/WidgetTimeline.swift) · [Widget 规则](ux/widget.md)

## 8. UX 数据需求对账

下表逐行对照 CLI §6、菜单栏 §6、Settings §5（该文的数据需求节）和 Widget §6。原生证据不足项保留明确缺值，真实验收门禁见 §9。

| CLI §6 需求 | 供给或限制 |
| --- | --- |
| 客户端域、名称、stdout/stderr/exit | §1、§5.1。各原参数域和格式、旧端默认保留。 |
| 三个根、SQLite 侧车、主/备日志、游标 | §2.1。只读及边界校验，暂不可读与确认消失分开。 |
| 摘要/步骤键、时间、模型、Token、可见正文和安全工具 | §2.1–2.2。CHECKPOINT 无重复事件，用户可见文本进入 Session FTS。 |
| 价格/别名/尾档位、账单渠道、组件和覆盖 | §2.2–2.3。历史通道缺证时 unknown，保留 unpriced 和已知成本。 |
| Work Signals、来源和 override/回执 | §2.2。只以正向证据分类，保留选择、请求重放和局部覆盖。 |
| extension、诊断、`managed_command_owner` | §3。只读默认，单端/混合文案、原因排序和首恢复命令。 |
| quota v1 available/reading/clients 与端级原因/失效 | §4.1、§7.1。当前门禁和失效分别发布。 |
| `used_percent`、`remaining_amount` | §4.2、§6、§7.1。独立可空，仅 JSON 无单位余量，text 百分比空为 `—`。 |
| 套餐、窗口来源/键/池/跨度/精度、重置、年龄与 Credits | §4.2、§4.4–4.5。结构和已证数值供给。无原生事实时套餐/池/精度/重置次数/适用 Credits 保持未知。 |
| 身份、脱敏、新鲜度、关联、代次与失效 | §4.1–4.2。HMAC 本机，归属由全部窗口证明，旧代丢弃。 |
| 人手触发、计划读取、环境、执行器、共享预算、`gate_reasons/alerts` | §1、§4.4、§4.6、§7.1。真实 usage 与手动输出结构须 G1 确认，否则返回安全原因，计划读取不启动子进程。 |
| 每端同意、指纹、守卫、恢复、串接及捕获 | §3.1、§4.3。原命令 stdin/out 按字节，按客户端隔离且只读诊断。 |
| 测量状态、action、时间、结算、重放/取消/失效 | §5.1–5.2、§6。原子槽与代次条件，换号的专用 `measurement_missing`。 |
| `quota_valuation` 窗口、来源、coverage、原因与文本大小写 | §5.3。异源未核验，池未证时不估值，无条件金额或查不到样本时明确缺口。 |
| 备份、旧库、Schema 40、ahead | §3.2、§6。携带获准用量、用户会话分类选择及显式索引，恢复清理本机状态。 |

| 菜单栏 §6 需求 | 供给或限制 |
| --- | --- |
| scope、周期/时区、覆盖、发布及年龄 | §2.1、§7.1–7.2。旧 wire 缺 scope 与空范围分别降级。 |
| 金额/币种、模型、组件、价格覆盖、原生账单证据 | §2.2–2.3。映射至现行订阅/API/unknown，不倒推历史。 |
| 会话 ID/客户端、可见标题/预览、时间/项目/模型和来源/信号 | §2.1–2.2、§7.2。由已准入记录合成，缺信号为 unknown。 |
| Provider 数据与原生路线适用性 | §1、§4.1、§7.2。双端 Provider 与 Antigravity 原生门禁分开。 |
| 读选、applicable/failure 等、在途与终态 | §4.1、§4.4、§7.2。失效、从未观测、读选及安全失败分开。 |
| 窗口来源/年龄、键、池、跨度、空百分比及重置 | §4.2、§7.1–7.2。未知为空轨道，省略 `remaining_amount`。 |
| plan、reset allowance、observed reset、Credits | §4.2、§4.4–4.5、§7.1。实证不足的套餐/重置次数/Credits 省略。 |
| 身份、新鲜度、脱敏邮箱、安全组织/套餐、原因及归属 | §4.2、§7.1。当前只供应获准邮箱及相应关联。组织无证，保持空项。 |
| `quota_context` 原因、发布资格及投递代次 | §4.1–4.3、§7.1。旧代拒收，未知门禁临时隐藏，已证换路由等永久失效。 |
| 人手刷新、计划读取、完成与门禁 | §4.4、§4.6、§7.2。按钮指针/VoiceOver 激活开启人工查询，1.5.22 及以上的到期计划读取可更新卡片，快捷键、Provider 切换及其他旧手动入口对 Antigravity 仅本地，G1 验证实际结果。 |

| Settings §5 需求 | 供给或限制 |
| --- | --- |
| 设置值、读写、busy、客户端枚举、缺省/迁移 | §4.3、§6、§7.2。旧读选和同意不赋予 Antigravity 新授权。 |
| 间隔、提醒开关、阈值、重置与通知权限 | §4.1、§7.1–7.2。保持现行验证，已知且可发布的额度才可提醒。 |
| 每端 consent、effective capture、prior command 存在性 | §4.3。只供安全存在性，未知是 null。 |
| owner、指纹匹配、是否可恢复 | §3.1、§4.3。安全状态投影，真实字段留在 Go。 |
| 操作终态、已提交设置及安全错误 | §4.3。对失败保留已确认状态，对未恢复独立报告。 |
| 原生路线、静态未知、读资格与配置权限 | §4.1、§4.3。无个人资格仍可走安全停用。 |
| 全局和按端的刷新模式 | §4.1、§4.4、§4.6。设置、发现和升级不查询。读取间隔驱动 1.5.22 及以上版本的计划 usage 读取，旧版只读本地。 |
| Session origin 客户端、索引、ID、分类、revision 与回执 | §2.2、§7.2。原有查找、应用、撤销、冲突和重放。 |

| Widget §6 需求 | 供给或限制 |
| --- | --- |
| AppIntent 枚举、默认、旧值及双槽去重 | §7.3。保留 kind 与有效主槽，Large 第二槽 Claude/None/去重。 |
| 版本/时效/section、读选、可读及门禁状态 | §7.1、§7.3。各自配置，旧 wire 局部降级，失效禁止旧窗回填。 |
| scope/周期/组分/计数/模型、成本及覆盖、归因、Provider、活动、工作会话覆盖 | §2.2–2.3、§7.1–7.3。同源聚合，缺 scope 不当成空范围，新增端无 Provider 行。 |
| 客户端与显示窗口、可空百分比/重置、读时/紧张度/失败与失效 | §4.1–4.2、§7.1–7.3。窗优先级、脚注与 `+N` 由完整可显示窗推导。 |
| `attribution_confirmed`、安全套餐、身份/时效/关联和遮罩邮箱 | §4.2、§7.1–7.3。仅 Large 有条件显示邮件，基于 entry 日期再次验证。 |
| 隐私及投递版本 | §3.2、§7.1。白名单排除原始余量、Credits、组织名、本机路径/私有原文和测量/估值/管理。 |

需要 G1/G2/G4 补证的原生字段只影响对应能力。未取得已验证的原生响应形状以前，真实主动数字、Credits、具体套餐、banked reset、具名窗池/跨度和被动退出信号只有上述安全降级，合成标本不能填补这些前提。四个 UX 均有可用的缺值和不可用状态；后续表面定稿应继续以实际可供值和操作者门禁为准。

## 9. 验证与操作者门禁

| 范围 | 验证 |
| --- | --- |
| L2 Go 扫描和 CLI | 隔离 home/SQLite/JSONL 夹具验证三个根、WAL/SHM、合法/恶意来源、游标重放、摘要变化、同会话及步骤去重、CHECKPOINT、来源择优、compact/clean 与历史用量、FTS 可见文本、全部工具与三端 origin Selection。加多 vendor 费率、尾档、零/未知费率、缓存组件及历史账单证据，检查同一 OpenAI 模型的 Antigravity 订阅调用不触发 Codex 专属政策，以及未证池归入 `pool_unresolved`。精确检查 CLI 包装拒绝和输出。 |
| L2 Go 额度与采样 | 记录 argv/env/时序的注入执行器，覆盖无门禁/无手动触发零查询、`--legacy-manual` 的三端分流、标志互斥、50s 预算、认证提示跨块快败、进程回收、条件 Credits、账户切换、密钥重置。计划读取覆盖空登记表零子进程、只登记旧版形状时人工冷启动识别旧版而计划读取不查版本、同一可执行文件的 `unknown` 在退避到期后重查、`unsupported` 在身份和登记集合不变时保持、启动/唤醒/来源变化/定时完整刷新与 30 秒检查共用到期判断、`--local-only` 与 `--legacy-manual` 零查询、usage 在途时账号从 A 换到 B 后拒绝迟到的 A 窗口与归属、能力缓存命中时零版本查询、可执行文件替换或文件事实变化后重新查询、缓存损坏或权限不符视为缺失、版本查询失败的退避、明确旧版与未知版本的分流、usage 失败不改用 `/quota`、未到期、新鲜被动或已存窗口、退避增长与上限、重复 30 秒触发、单飞，以及零 `agy -p`、零 Credits、零采样落定。验证原命令 stdout 字节、所有权、独立授权、恢复、点/区间端点及异源估值。覆盖槽登记后新增未结算信号、最新调用处于终点区间内以及 boot 缺失无法证明顺序的情况，逐一检查等待和再次落定。 |
| L3 存储、安全与多进程 | 用 `scripts/run-go-test.sh -race` 跑受影响的 core/usage/session/scan/extension/desktop/CLI/quota/backup 包。双进程锁和 barrier 验证首次授权后可捕获失效、占用 refresh 锁仍有完整 StatusLine 输出、状态根移除时捕获不重建库、SQLite busy 及清理共用 200ms、登记/发布竞态和旧端点拒绝。验证两端投递守卫隔离、镜像先写崩溃校准、单端证明失败只过滤该端及新代通知拒收旧 ack。覆盖 39→40、fresh、失败回滚、重复迁移、schema-ahead、空重置和 boot、禁用墓碑抗迟到及中途重置保留、槽位约束和低权限/越界。执行 `make check-privacy`（含 `scripts/check-privacy.sh`），追加 App Group 白名单与敏感值哨兵。 |
| L3 便携归档 | 在隔离状态根为 Antigravity 已知会话写入 `origin_overrides`，执行 `backup create`、`backup restore` 往返。核对客户端、会话键、选择和 revision，验证原有 Codex/Claude 覆盖仍可恢复、越权客户端继续拒绝，以及本机额度、同意、守卫和采样状态被清理。 |
| L3 macOS SwiftPM/XCTest | 用现有 `make test-macos-app` 和 Xcode widget/host XCTest 路径验证 Desktop/App Group 新旧 wire、Health 词表和双语恢复动作、最小 280/420 pt、Settings 三端弹窗及按端恢复、按钮指针/VoiceOver 与 `⌘R`/Provider 切换分流及合并。覆盖空轨道、四个用量家族、旧/未知 Intent、Large 双槽状态保留/裁减/屏读、已失效后的安全新登录与到期撤下。Widget 沙箱只读共享快照。 |

| 门禁 | 真实操作者动作及阻断 |
| --- | --- |
| G1 | 操作者登记 `agy --version` 输出格式和 `agy usage --json` 的脱敏实测结构，确认无提示、不启动会话，重复刷新复用版本缓存，替换可执行文件后才重新查询版本。执行顶栏及终端显式手动刷新，核对额度查询与条件 `/credits` 的次数、卡片和认证快退。在读取开启、选中且门禁通过时观察至少两个间隔，每个到期周期最多一次 usage，30 秒、启动、`⌘R` 及 Provider 切换不额外查询。旧版 CLI 核对人工回退与计划降级。未通过则主动路径未获验收，按安全原因降级。 |
| G2 | 在自定义状态栏已经存在的真实 TUI 上授予并撤回，验证默认栏、原 stdout、写入失败不破坏输出及正确恢复。确认可用的脱敏 StatusLine 版本字段。未通过则被动集成未获验收，保留用户配置。 |
| G3 | 在 WidgetKit 添加/编辑三种尺寸，验证 Large 默认、交叉双端、None/去重及可用性，同时覆盖多窗让渡、字号、双语和无障碍。未通过则 Widget 原生界面未获验收。 |
| G4 | 真实换号、退出与 API key 路线，核对旧窗口/身份/测量失效、迟到观测拒绝、App Group/Widget 无回填。未通过则账号隔离和估值未获验收。 |

G1–G4 的证据仅保留版本、脱敏结构、状态和可复查条件。代理和自动化测试一律使用合成 fixture/mock，即使能构造 `--manual` 也禁止运行真实 `agy`，包括 `agy usage` 和 `agy --version`。本轮的文档校验按 L0，运行空白、diff、专题文档矩阵和 Markdown 链接检查。产品实现按 [项目验证矩阵](../../../../.agent-instructions/project-rules.md#testing-and-verification--测试与验证) 和已审定任务范围执行。
