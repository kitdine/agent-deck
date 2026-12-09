---
status: historical
created: 2026-12-01
retired: 2026-12-09
---

# Antigravity 本地支持

本主题承接 Beads `ad-antigravity-support` 和用户 2026-12-01 的开工指令。工作区为 `agent-deck.topic.antigravity-support`，分支为 `feature/antigravity-support`，创建基线为 `main` 的 `73e6f01dd1747cac714884ef89af1e7a70349282`（Core Schema 39）。用户要求 Antigravity 对齐 Codex 和 Claude 的用量、会话、扩展、诊断、备份和额度体验，暂缓 Provider 切换。额度采用方案 B，日常读本地状态和用户授权的被动捕获。用户 2026-12-03 修订主动查询：`agy` 1.5.22 及以上的官方 `agy usage --json` 可用于人员手动刷新和到期的计划读取，`agy -p` 只保留给旧版人工回退和人工手动周期内的条件 Credits 查询，见[主动查询入口](#订阅身份额度与会话估值)第 5 项。[现行产品契约](../../../specs/cli-design.md)

## 现状与已测事实

AgentDeck 基线的客户端选择和额度采集只覆盖 Codex 与 Claude。以下来源结构来自 macOS 上 `~/.local/bin/agy` 的 1.5.15 和 1.5.21 本机调研。字段是客户端内部结构，须按已知版本的脱敏夹具验证，未知或破损结构须安全降级。

| 事实 | 观测 |
| --- | --- |
| 本机会话 | CLI、App 2.0 和 IDE 使用各自的 Antigravity 数据目录，含会话摘要库和可读 JSONL。`agy` 是内嵌 Jetski `LanguageServerService` 和 ACP stdio 服务的 Go 程序。 |
| 用量 | `PLANNER_RESPONSE` 记录每步模型和 Token，`cache_read_tokens` 与 `input_tokens` 相加才是逻辑输入。`CHECKPOINT` 也有汇总计数。 |
| 额度 | 本地静态配置可提供认证和路由线索，未发现剩余额度、重置时间、Credits 或付费套餐的磁盘缓存。交互式 `agy` 可推送 StatusLine，原生命令提供 `/quota` 和 `/credits`。1.5.22 新增不启动会话的 `agy usage` 子命令，带 `--json` 和 `--output-format text\|json\|stream-json`，本机调研版本早于 1.5.22，尚无实测输出。[1.5.22 发布说明](https://github.com/google-antigravity/antigravity-cli/releases/tag/1.5.22) |
| 隔离环境 | T3 ACP 使用独立目录。继承其环境可将原生命令导向隔离状态，出现 `Authentication required.` 后等待输入。 |
| 遥测 | 两个测得版本均无 `OTEL_EXPORTER_*`、`otlptrace` 或 `otlpmetric` 导出器。`--disable-telemetry` 只控制 Clearcut/CCPA。 |

## 客户端身份与范围

- SQLite、Go、CLI `--client`、Desktop JSON 和 Widget/App Group 的客户端 ID 均为 `antigravity`，界面名称为 `Antigravity`，可执行文件名为 `agy`。
- 需要执行时优先 `exec.LookPath("agy")`。只有 `exec.ErrNotFound` 可检查唯一固定候选 `~/.local/bin/agy`，`exec.ErrDot` 和其他查找错误直接返回。固定候选按内核遍历次序解析符号链接和 `..`，对目录沿用 `trustedDirectory` 的所有权、组与其他用户写权限及 sticky 位规则，对最终可执行文件沿用所有权和写权限校验。路径部件及最终文件均校验允许改写或删除的 Darwin ACL。固定候选只执行校验后得到的真实绝对路径。`/Applications/Antigravity.app` 内的候选留待真实 macOS App 安装验证后另行审定。[Claude 查找契约](../../../../internal/quota/claude_exec.go)
- Provider 管理和运行时归因使用 `codex|claude` 域。`provider add|update` 使用 `--clients`，`provider use` 使用 `--client`。`provider status [name]` 保持 Codex、Claude 两客户端状态矩阵，无客户端参数。`credential add|update` 使用 `--clients`，`credential list` 使用 `--client`。
- `run <client> -- <client arguments>` 与 `shell env <client>` 接受位置客户端参数。`shell setup|status|remove` 按 shell 管理现有归因集成，`shell-init <bash|fish|zsh>` 生成现有包装，两者均只覆盖 Codex 和 Claude，菜单栏的 Provider 切换也只覆盖这两个客户端。
- `usage hook setup|status|remove` 使用 `--client`。这些子命令的 `--client all` 只覆盖 Codex 和 Claude，且不写入 Antigravity `hooks.json`。`usage hook event <client>` 接受位置客户端参数，只允许 Codex 和 Claude。上述各处接受客户端的入口均拒绝 `antigravity`，包括 `--clients` 列表成员，且在修改配置、写入凭据或启动命令前拒绝。

## 用量、计价与工作信号

1. **原生来源。** 扫描 `~/.gemini/antigravity-cli/`、`~/.gemini/antigravity/`（App 2.0）和 `~/.gemini/antigravity-ide/`（IDE）。每个原生目录的 `conversation_summaries.db` 用只读连接读取 `conversation_summaries`。用 `conversation_id`、`workspace_uris`（本地 `file://` URI）、`project_id`、`app_data_dir`、`last_modified_time`、`last_user_input_time`、`step_count`、`status`、`parent_conversation_id`、`nesting_depth`、`agent_name`、`title` 和 `preview` 识别会话及其关系。`app_data_dir` 只能指向获准的原生数据位置，`workspace_uris` 只用于项目归属和现行项目扩展发现。消息来源为 `<app-data-dir>/brain/<conversation_id>/.system_generated/logs/transcript.jsonl`，主文件不可用且备用格式可识别时使用同目录 `transcript_full.jsonl`，也可从该备用日志恢复主日志的破损行。二进制 `conversations/<id>.db` 仅用于补全对应日志中的响应。只通过私有副本读取普通 `gen_metadata` 表中实际保存的 `data` BLOB 列，复制前后核对主库、`-wal`、`-shm` 和 `-journal` 的设备、inode、大小、修改时间和缺失状态，发现差异或存在回滚日志即跳过补全。
2. **增量刷新。** Desktop 的 FSEvents 监视三个原生根下的 `conversation_summaries.db` 及 SQLite 侧车、`brain/` 里的两个获准日志文件，并监视 CLI 根的 `settings.json` 与 `cache/onboarding.json` 以重新判断本地额度状态。缺少子目录时可监视最近的现有父目录来检测创建，事件须过滤至上述路径。日志追加、轮换、替换和暂不可读沿用扫描器的游标、重试与原子发布语义。会话库不在监听范围，快照或读取暂时失败时保留检查点，失败快照变化后用量和会话从日志开头重读。主机创建或写入私有副本失败时，同一数据库观测还在下一轮重试一次。跨根副本和实际提供恢复记录的同目录备用日志变化均触发两端重读。库缺失、过大或形状不识别时继续正常增量扫描。若库缺失或暂不可读并触发重放，已证实前缀的会话模型在恢复证据未变、扫描未报告冲突且后续记录未提供可识别模型时保留。`agentdeck watch` 使用相同的原生来源范围。对同一会话来自多个合法位置的复制或切换，保持逻辑用量身份稳定。
3. **Token 口径。** 每个有效 `PLANNER_RESPONSE` 使用 `step_index`、RFC3339 `created_at`、`model`、`input_tokens`、`output_tokens` 和 `cache_read_tokens`。同一 `conversation_id`、`step_index` 的同一逻辑响应只计一次，包括主文件与备用文件交接、扫描重放和重复副本。`CHECKPOINT` 的累计或摘要 Token 不进入 `usage_events`，防止重复计费。以 `input_tokens + cache_read_tokens` 作为逻辑输入总量和确定计价上下文档位的输入量，计价组件保留普通输入与缓存读取各自的数量。日志缺模型名或缺 Token 数的旧响应，按步骤号从 `conversations/<id>.db` 的生成记录补全（2026-12-08 用户决定）。只缺模型时对照该响应的三项可用数值，并核对全日志同一步的明示名字。完全省略三项数值字段时须先核对整份日志，包括游标前、重复步骤及实际供应至少一条恢复记录的备用日志。带数响应缺少生成记录不阻止核对，部分、无效、溢出、有争议或不一致的数值则阻止补数。损坏或重复事实互相矛盾的生成记录不可用于补全。选定日志、实际用于恢复的备用日志和获准跨根副本的明示证据冲突时跳过该步补全，跨根冲突同时报告部分覆盖。选定日志超过 256 MiB 时跳过补全，存在获准跨根副本时以冲突报告无法核对一致性。重放保留与调用绑定的兼容计价选择。已接受的请求模型也补齐关联无名工具，包括同一次扫描中由另一条未带工具的记录提供模型的情形。仍然缺失或无法验证的数量、时间与模型按现有未知数据语义处理。
4. **模型归一化。** 保留原始后端 slug 用于用量、诊断和未定价展示。已知内部代号解析为模型名并建立模型身份，未知代号在通过补全核对且生成记录提供名字时才被替换。计价先查完整模型 ID 和现行显式别名，其次只移除已识别的末尾推理档位 `-low`、`-medium`、`-high`、`-xhigh`、`-max`、`-thinking` 后再查 ID 和别名。例如 `gemini-4-carbon-high`、`gemini-4-neon-xhigh`、`gemini-3.8-flash-medium`、`claude-opus-5-5-high` 的第二次查找在去掉档位的 ID 上执行。推理档位不充当 Speed tier。内部 ID 只有在完整 ID 或显式别名命中时才有价格。禁止任意删后缀或按另一模型的费率兜底。用户在 2026-12-07 指定两个别名：`gemini-flash-worker-agy` 对应 `gemini-flash-latest`，`gemini-pro-orchestrator-g1-pro` 对应 `gemini-pro-latest`。`gemini-3.1-pro` 对应价目表中的 `gemini-3.1-pro-preview`。模型映射遵循显式别名。
5. **计价与归因。** 复用 v0.8.0 本地 `models.dev` 目录和分层回退，按模型匹配 Google (`google`，Gemini)、`anthropic`、`openai` 等已支持的第一方厂商。已证实的原生官方订阅调用使用订阅通道，美元按 API 等价成本展示。可证明 `modelProvider == "gemini"` 的调用按 API key 通道计价。原生路由证据须绑定至调用或可证明覆盖该调用的时间区间，当前登录设置不回填历史调用。缺少账单通道证据时保留 `unknown`，仍可展示可定价的 API 等价金额。没有可信 API 费率的模型保留用量，进入 `unpriced_models` 和计价覆盖缺口。零费率须有明确价格或政策证据。实时路由和历史计价均不以 AgentDeck 的 `provider_selections` 创建或推断 Antigravity 的选择记录。[价格目录](../../../specs/cli-design.md#price-catalog) · [成本透明度](../../../topics/cost-transparency/requirements.md)
6. **工具与工作信号。** 从 `PLANNER_RESPONSE.tool_calls` 派生工具类别和现有 `usage_work_signals`。

   - `read_file`、`view_file`、`grep_search`、`list_dir` 以及出现时的 `find_by_name` 归为 `read`。
   - `write_file`、`edit_file`、`write_to_file`、`replace_file_content`、`multi_replace_file_content` 归为 `edit`。
   - `run_command` 归为 `bash`。`call_mcp_tool` 与 `mcp_<server>_<tool>` 归为 `mcp`。
   - `enter_plan_mode`、`exit_plan_mode`、`update_steps` 归为 `other` 并提供 `planning` 证据，`invoke_subagent` 归为 `other` 并提供 `delegation` 证据。`manage_task` 等白名单外工具归为 `other` 并计数。

   按已有分类规则结合读写、命令、规划与委派证据生成工作信号。文件参数仅供临时规范化和派生有盐文件摘要，保留工具类别、计数与有证据的结果状态，丢弃原始参数、命令、路径、正文和结果。

## 会话与来源分类

- `session list|search|show|exclude` 支持 Antigravity 的项目、时间、详情和 Token 查询。仅将 `USER_INPUT` 与 `PLANNER_RESPONSE` 的用户可见文本纳入 `sessions.sqlite3` 的 FTS5，摘要可用于结构化元数据，预览文本也须遵守可见文本白名单。`thinking`、`SYSTEM_MESSAGE`、`EPHEMERAL_MESSAGE`、工具参数和结果均排除。会话正文不进入核心数据库。
- `agy` 1.5.21 的 `conversations clean|compact` 或手工清理导致来源消失时，更新当前会话清单和全文索引，保留 `agentdeck.sqlite3` 中已确认的历史 `usage_events`。受支持的紧凑日志仍按会话和步骤对齐，重复扫描不会累加已保留用量。读失败按现有部分覆盖规则处理，与已证实的来源消失区分。
- 在 `sessionorigin.knownClients` 中登记 `antigravity`，支持 `session classify --client antigravity` 及 `--session-scope work|auxiliary|all`。可读的根会话默认 `work`。`parent_conversation_id` 与 `nesting_depth` 用于确认子会话关系，能与父会话的 `invoke_subagent` 和自动辅助用途明确关联时才归 `auxiliary`。有同代原生证据的系统维护或后台运行也归 `auxiliary`。只有父子关系、缺少用户文本、标题或代理名称时，按基线的未证实子任务规则保留 `work`。缺少派生结果时沿用 `unknown`，人工覆盖和冲突诊断沿用现有优先级，消费总量计入全部会话。[辅助会话分类](../auxiliary-session-classification/requirements.md)

## 扩展与诊断

- `extension list|scan|show|doctor` 的类型为 `plugin`、`skill`、`mcp`。用户层检查 `~/.gemini/config/` 下的 `plugins/`、`skills/`、`mcp_config.json`、`config.json`、`skills.json`、`plugins.json`，以及 `~/.gemini/antigravity/mcp_config.json`。项目层按原生层级发现 `.agents/`、`.agent/`、`_agents/`、`_agent/` 下的支持项，沿用作用域、稳定原生 ID、能力校验和重复项处理。仅在原生适配器有明确开关且满足现有管理授权、配置指纹和所有权门禁时才支持对应的管理动作。
- `GEMINI.md`、`AGENTS.md`、`.agents/rules/*` 属于原生指令，`hooks.json` 属于生命周期配置。它们沿用 Codex 和 Claude 的扩展分类边界，无独立的 `extension` 类型。库存只保留白名单元数据，不执行 MCP 或扩展，也不复制配置密文或内容。
- `doctor` 报告 Antigravity 的原生来源、适用能力和 StatusLine 管理状态，用 `managed_command_owner` 识别旧安装的管理命令，并复用现有的修复提示。诊断不得启动额度探测或自动接管客户端配置。[扩展契约](../../../specs/cli-design.md#extension-management) · [安装状态所有权](../installed-state-ownership/requirements.md)

## 订阅身份、额度与会话估值

1. **适用性与静态状态。** 额度仍需打开读取并选中 `antigravity`，读取开关和选择迁移沿用现有设置。按 `agy` 1.5.21 的 `types.CliSetting` 检查 `~/.gemini/antigravity-cli/settings.json` 的 `modelProvider`、`gcp.project` 和 `gcp.location`。`modelProvider == "gemini"` 优先判为直连 Gemini API key 模式（`non_subscription`）。`gcp.project` 或 `gcp.location` 任一有配置，或 `cache/onboarding.json` 中经版本样本确认的仅企业或 ADC Agent Platform 路由证据，均与个人官方订阅冲突。`modelProvider` 缺省或为空且没有这些冲突时，按默认个人 OAuth 路由判为静态适用。未知的非空 `modelProvider`、不可判定的配置及已确认的非个人路由均阻断个人额度探测。

   `cache/onboarding.json` 的非凭据字段仅作为辅助信号。缺省键与 onboarding 标记均不足以证明当前已登录或有付费套餐。只有官方额度查询（人员手动或第 5 项的计划读取）快速返回的明确认证失败，或明确表明退出的原生 StatusLine 观测，才可确认 `signed_out`。StatusLine 或手动输出没有安全的套餐名时为 `not_reported`。桌面投影、刷新、被动捕获和采样使用同一原生门禁，适用性独立于 AgentDeck 的 `provider_selections`。[当前额度门禁](../../../../internal/desktop/subscription_identity.go)
2. **本地路径与共享周期入口。** `desktop quota-refresh --local-only` 和隐藏的 `--legacy-manual`（`⌘R`、Provider 切换及其他非按钮旧手动入口）对 Antigravity 只读本地。桌面启动、唤醒、来源变化及定时触发的完整刷新，以及 30 秒检查，都以无标志的 periodic 优先级运行，共享第 5 项计划读取的同一到期门禁和 `quota.interval`。未到期、门禁未通过或不具备能力时，这些入口仅读取已存捕获及获准的静态字段，更新适用性、年龄和已知重置信号，重复触发不会引起额外的额度查询。`agentdeck quota` 文本和 JSON 仅读取已存投影及门禁允许的静态信息，既不写库也不执行 `agy`。无观测时使用现有缺失状态，有旧读数时按其观测时间处理过期。文件 mtime 不是额度观测时间。
3. **被动 StatusLine。** 用户单独授权 Antigravity 后，才可在原生 CLI 的 `settings.json` 写入 `statusLine`，其中包括 `"type": "command"`、`command`、`"enabled": true` 和 `"stack_with_default": true`。设置开关与 `desktop quota-statusline` 按客户端管理授权和恢复，注册的命令通过 `quota capture` 按客户端捕获。Antigravity 两个命令入口都显式使用 `--client antigravity`，现有省略客户端的 Claude 调用按原契约解析。

   各客户端独立保存同意状态、配置指纹和恢复记录，`managed_command_owner` 按客户端识别所有权。保留默认栏和用户已有命令，原命令 stdout 逐字节转发完才打开 AgentDeck SQLite。存储失败不能影响已转发的输出。关闭后按该客户端的所有权及指纹恢复原配置。配置及备份写入受 `GuardClientWrite` 保护，捕获重验管理命令所有权与当前投递代次。

4. **窗口与归属。** 按 `agy` 1.5.21 标准输入根结构 `types.StatusLineData` 的版本化白名单，仅从 `quota.<bucket>` 读取 `remaining_fraction`、`remaining_amount`、`reset_time`、`reset_in_seconds`、`disabled`。禁止把对话上下文的 `context_window.used_percentage` 或 `context_window.remaining_percentage` 用于订阅额度。

   - `disabled: true` 的桶从额度窗口、归属判定和采样中排除。`remaining_fraction` 须显式存在且为 `[0, 1]` 内的有限数，换算为已用百分比 `(1 - remaining_fraction) * 100`。拒绝越界、NaN、无穷及无效类型，缺失或无效时百分比位置只显示 `—`。`agy` 1.5.21 的 `types.StatusLineQuotaBucket` 将 `remaining_amount` 定义为 `int64`，没有单位字段。合法非负值仅作为无单位的原始整数保留在投影和 JSON 中，无法用于补算百分比。在版本化实测样本证实单位之前，菜单栏、小组件及 CLI 文本均省略此字段，禁止推断 `requests`、`次请求` 等单位。重置优先使用有效的 `reset_time`，仅在其不可用时以实际观测时间加上合法、可表示的非负 `reset_in_seconds`。两者均无效时保留未知重置。
   - 顶层 `plan_tier` 非空且通过套餐名安全过滤（允许单个空格、每段为字母数字开头的 `._-` 令牌、总长不超过 32 字节，拒绝重复账号地址或其本地部分的名称）时按现有套餐显示规则处理，不再要求版本化样本验证（2026-12-07 用户决定放开显示套餐名）。缺失时为 `not_reported`；被拒名称在身份侧为 `unsafe_value`，额度卡的 `plan_reason` 仍为 `not_reported`。顶层 `banked_resets` 的 `total_remaining`、`claimable_count`、`soonest_expire_time` 仅在版本化样本确认语义后作为重置额度证据。缺失、无效或未验证时重置额度为 `not_reported`，核心窗口照常处理。重置额度不进入普通窗口或作为 Credits 适用性的证据。
   - 从顶层 `email`（`json:"email,omitempty"`）用安装侧密钥派生 HMAC 比较摘要，原始邮箱和账号 ID 不落盘。`conversation_id` 只用于关联已选会话。捕获携带的摘要是对应窗口的账号证据，登录关联还须与当前身份同一代且可比较。官方 usage 输出不带账号。本代身份为 `identified`、有可比较基线且基线密钥就是本机当前密钥时，usage 读到的窗口与不带可比较邮箱的 StatusLine 帧的窗口沿用该账号（2026-12-08 用户决定，取代此前“禁止借用旧捕获的账号证明”）：换账号会开启新一代并清空窗口，否则每次读取后归属与套餐都会消失到下一帧 StatusLine 才恢复。代价是账号更换尚未被观测到时，下一帧之前的 usage 读数会显示在旧账号名下。没有这样的身份、或读数结束了签出状态时保持未确认；采样与 Credits 不使用沿用的证据。

   窗口按实际观测时间和原生窗口标识去重、合并，未知池、精度、套餐和重置保持未知。只有身份是 `identified` 且新鲜、投影至少一项、全部窗口都有同账号证据时才设 `attribution_confirmed` 和 `identity.quota_association=confirmed`，判断包含因容量省略的窗口。明确退出、确认账号变化或实际切换到非个人官方路由时使已有身份、窗口和测量失效。发布时拒绝迟到的旧代或与当前账号矛盾的捕获。[统一额度规则](../../../topics/claude-local-quota/requirements.md)
5. **主动查询入口。** 主动查询只执行通过上文信任链校验、未经修改的官方 `agy`，并按版本区分能力与响应结构。

   - **官方 usage 读取（`agy` 1.5.22 及以上）。** 1.5.22 的 `agy usage` 不启动会话即可查询账号额度，提供 `--json` 和 `--output-format text|json|stream-json`。[1.5.22 发布说明](https://github.com/google-antigravity/antigravity-cli/releases/tag/1.5.22) AgentDeck 只执行字面量 `agy usage --json`，用于人员显式手动刷新和下述计划读取。官方文档说明交互 `/usage` 面板打开时从本地和后端刷新模型额度，同组模型共享周限额和五小时限额。[usage 命令](https://antigravity.google/docs/cli/commands/usage/) 官方来源未说明 `agy usage` 的 JSON 字段、刷新频率、是否包含 Credits 或其后端刷新方式。因此版本门槛只证明能力，响应结构另行验证。版本以官方安装教程给出的 `agy --version` 确定。[CLI 教程](https://antigravity.google/docs/cli/tutorial) AgentDeck 按重新校验过的可信可执行文件身份，在本机状态根缓存规范化版本与能力，跨短生命周期的 helper 调用复用。只有缓存缺失或失效（真实路径或文件事实变化、登记形状集合变化、记录损坏），且现有失败退避与刷新预算允许时才再查。输出格式由 G1 核实登记。查询失败或无法解析时版本记为暂时未知，退避到期后可对同一可执行文件重查。已明确识别但不受支持的版本保持缓存，直到可执行文件身份或登记形状集合变化。解析器只接受 G1 登记的脱敏实测 JSON 形状，其他输入为 `parse_failed`。人员手动刷新只在构建中存在任一已登记形状（旧版 `/quota` 或 usage）时才可发现版本，因此只登记了旧版形状时也能在冷启动后识别旧版。计划读取只在存在已登记 usage 形状时发现版本，否则不查询版本，也不启动 usage。实际响应不匹配已登记形状时为 `parse_failed`，按本地状态与 StatusLine 降级并进入现有失败退避。额度窗口只取登记形状中原生报告的事实，会话日志继续只作为用量证据。
   - **旧版人工回退与安全降级。** 只有版本被明确识别为低于 1.5.22，且属于已批准 `/quota` 形状所登记的旧版时，人员显式手动刷新才可沿用 `agy -p "/quota" --output-format json`，计划读取对这些旧版降级为本地状态和 StatusLine。版本未知、不受支持，或 usage 响应不是已登记形状时，人工和计划读取都按本地状态与 StatusLine 降级。`agy usage --json` 失败后不改用 `agy -p` 重试。
   - **人员显式手动入口。** 人员亲自点击菜单栏「手动刷新」，或亲自在终端执行 `agentdeck desktop quota-refresh --format json --manual`，且读取开关、客户端选择和原生官方路由门禁通过时，只有所选版本能力对应的响应形状已登记才执行一次额度查询。缺少对应形状时，版本发现仍按前述门禁处理，额度命令执行零次，人工入口返回 `probe_failed` 并沿用本地状态与 StatusLine。额度命令已执行且其响应不匹配已登记形状时返回 `parse_failed`。额度查询成功且原生结果或当前同代同账号观测明确证明 Credits 适用时，才在同一次手动刷新内执行 `agy -p "/credits" --output-format json`。`--manual` 与 `--local-only` 互斥。
   - **计划读取。** 只有无标志的 periodic `desktop quota-refresh` 可在到期时启动最多一个 `agy usage --json` 子进程。到期须同时满足以下条件。读取已开启并选中 Antigravity，读取默认关闭且 Antigravity 不在默认选端。原生官方路由门禁和当前代次通过，当前代不是已确认签出。缓存的可信能力为 usage（版本不低于 1.5.22）且构建中存在已登记的 usage 形状，缓存缺失或失效时本次到期可先执行一次 `agy --version`。距上次尝试已满 `quota.interval`（现有 5、15、30 分钟，默认 5 分钟），且不在现有失败退避期内。现有退避从一个间隔起倍增，上限 1 小时。[现行退避](../../../../internal/quota/scheduler.go) 没有比一个间隔更新的合格 StatusLine 或已存窗口。到期判断只依据持久化的尝试时间、退避和观测年龄，30 秒检查及第 2 项的其他触发无论重复多少次都不会额外查询。计划读取不执行 `agy -p`、不另查 Credits、不提示认证、不启动会话、不落定采样端点，也不随代理任务、会话日志变化或采样命令触发网络查询。本主题不新增抖动或工作时段设置。
   - **条款边界。** Antigravity 服务条款第 6 节和 FAQ 允许通过受支持接口使用未经修改的官方 CLI，并说明滥用、凭据暴露、账号池化和原始代理等限制。[服务条款](https://antigravity.google/terms) · [FAQ](https://antigravity.google/docs/faq?authuser=1) AgentDeck 只调用官方可执行文件的文档化子命令，不读取或转发凭据，不代理请求，不汇集多个账号，查询频率受上述间隔与退避约束。官方来源未给出具体轮询频率，这些约束也不表示零风险，实际版本、无提示、门禁和调用频率由 G1 核实。
   - 自动化测试、AI 代理和普通 `quota sample` 不得调用真实 `agy`，即使可以构造 `--manual` 参数。`agentdeck quota` 保持只读。AgentDeck 不直接访问服务端，官方 CLI 可能自行联网。

6. **命令约束。** 运行前从子进程环境移除 `GEMINI_HOME` 和全部 `ANTIGRAVITY_*`、`AGY_*` 变量，包括 `AGY_ACCOUNT`、`AGY_ADC_AUTH`、`AGY_CA_CERT`、`AGY_DEV_UI_URL`、`AGY_LLM_GATEWAY_MODELS`、`AGY_BUSINESS_PAYGO_TIER`、`AGY_ACP_FORCE_FILE_STORAGE`。使用已确认的本机原生用户环境，仅按白名单保留执行所需且不改变账号、认证、数据根、路由、网关或证书的变量。复用额度刷新的跨进程锁、客户端单飞和有界总超时，同一周期的版本查询、额度查询和手动周期内的条件 Credits 查询共用一次刷新的预算。stdin 直接 EOF，stdout 或 stderr 一出现 `Authentication required.` 就取消并回收进程、快速返回 `signed_out`，无需等待交互或超时。发布前再验门禁和投递代次。同代格式错误、超时和无结果按现有的解析失败、探测失败或无数据语义处理。不输出原始命令响应。

7. **会话采样。** `quota sample start|finish|cancel --client antigravity --session <id>` 沿用已知会话校验。Antigravity 保留一条活跃记录（`pending_start`、`active` 或 `pending_finish`）和一条最近完成记录。采样命令不执行 `agy -p`，端点不会消费登记前的额度缓存。登记、落定、取消及失效在同一状态根的额度锁下原子提交，等待期间释放锁，捕获与独立手动刷新可以继续。

   - `start` 在无活跃记录时登记起点并持久化 `pending_start`。无即时合格读数时退出 `0`，JSON 返回 `data.status=pending_start`。后续合格观测自动写入 `Before` 并转为 `active`。同会话重放 `start` 返回当前活跃记录的状态和已知时间，沿用原登记时间。其他会话已有活跃记录时返回 `measurement_conflict`。
   - `finish` 在该会话为 `active` 且用量按现有规则结算后登记终点并持久化 `pending_finish`。无即时合格读数时退出 `0`，JSON 返回 `data.status=pending_finish`。后续合格观测自动写入 `After`，转为 `complete` 并替换最近完成记录。重放 `finish` 返回已有等待状态，或在该会话没有活跃记录时返回其保留的最近完成结果，均不重新登记。无可重放记录时，其他会话活跃则返回 `measurement_conflict`，否则返回 `measurement_missing`。
   - `finish` 遇到同会话 `pending_start`，或从 `active` 登记终点前用量尚未结算时，返回 `unsettled`，退出 `1` 且不改变数据库。`cancel` 只清除所选会话的等待或活跃记录，保留最近完成记录。有无匹配都退出 `0`，JSON `data.status=missing` 表示所选会话没有活跃记录。登记、重放和观测落定均重验额度开关、客户端选择及原生门禁。明确退出、确认账号变化或实际切换到非个人官方路由会使该客户端的等待、活跃及已完成测量失效。
   - StatusLine 在捕获入口记录该次观测时间，早于原命令转发或写库。仅当 `conversation_id` 与登记的会话 ID 完全相等、观测时间不早于当前端点登记时间且该端点仍在等待时，才可落定该端点。没有显式登记 `pending_finish` 的会话中途捕获只走普通投影。人亲自发起的 `desktop quota-refresh --manual` 不需要会话参数，在发起原生查询（`agy usage --json` 或旧版 `/quota`）时绑定 Antigravity 唯一等待的端点。只有在登记后发起、观测时间不早于登记时间且发布时仍为原等待端点，才可自动落定。计划读取、后台与只读路径不参与落定，计划读取的结果只更新普通投影。
   - 两种来源都须在发布时确认登记记录和投递代次仍有效，并提供至少一个符合采样规则的窗口。可比较的账号须与当前身份和既有端点一致，账号不可比较时保留未确认归属。拒绝旧代或矛盾观测，若当前原生身份明确证实账号改变，则按上述失效规则处理。每个端点记录实际观测时间、来源、窗口与可得的同代账号证据，落定后按实际观测时间提供 `started_at` 或 `finished_at`。取消或重登记后的旧观测不可归入新端点。

8. **估值。** `session show --tokens` 和交互 Tokens 页只读所选会话的测量。`Before` 等待时显示正在等待起点，`data.usage.quota_valuation` 返回 `status=pending_start`、`coverage=unknown`、`windows=[]`，没有估值。`After` 等待时显示正在等待终点，返回 `status=pending_finish`、`coverage=unknown`，已有窗口仅展示起点并给出 `measurement_in_progress`。两端均落定时测量为 `complete`。StatusLine 和官方额度查询使用不同的来源标识，官方查询沿用 `antigravity_quota`，同时覆盖 `agy usage --json` 与旧版 `/quota`。异源端点仍保存为完整测量，可配对窗口返回 `window_unverified`，缺少对应读数的窗口沿用 `window_missing`，均无估值。

   沿用来源、账号、重置、额度池、混合计费、其他本地用量、精度和计价覆盖的现有规则及原因码。账号未证实须保留条件说明。只有可解析同一额度池、完整可定价且可靠变化的用量才计算有条件的 API 等价估值。`coverage` 只按所选会话的调用时间判断，两端不可排序、无调用或该会话任一调用无时间时为 `unknown`。[会话额度换算](../../../topics/subscription-quota-conversion/requirements.md)

## 界面范围

| 界面 | 用户结果 | 设计文档 |
| --- | --- | --- |
| CLI | 用量、计价、会话、扩展、诊断和额度的文本与 JSON 支持 `antigravity`。保留只读显示、显式采样和独立手动刷新各自的入口及状态语义。 | `ux/cli.md` |
| 菜单栏 | 用量与会话视图可选 Antigravity。额度页沿用统一卡片、窗口及来源、新鲜度、套餐与账号关联的现行显示规则。「手动刷新」发起人工查询，1.5.22 及以上版本还可由到期的计划读取更新。 | `ux/menubar.md` |
| 设置 | 现有额度读取与客户端选项中可选择 Antigravity。按客户端展示独立的 StatusLine 授权开关、管理所有权和恢复动作。读取间隔说明 Antigravity 计划读取的版本条件与本地降级。发现安装或升级时仍须由用户主动授权才能启用捕获。 | `ux/settings.md` |
| Widget | 用量的 `WidgetClient` 与额度的 `QuotaWidgetClient` 都增加 Antigravity 选项，wire 和 App Group 的客户端值均为 `antigravity`。用量仍支持 `All clients` 汇总。额度 Widget 保留现有 kind 和 `client` 配置，默认 Codex。Small、Medium 仅使用 `client`。Large 可另选 `secondClient`，选项为无、Codex、Claude、Antigravity，默认 Claude。按主槽、第二槽顺序省略「无」并去重，呈现 1–2 个客户端块。读取关闭或客户端未在设置中选中时，原槽显示对应状态。每块保留标识和首要窗口或状态，必要时裁减次窗并标出省略数。此上限只作用于单个 Large 额度 Widget。设置页仍可同时启用三端，菜单栏可显示三端。 | `ux/widget.md` |

Go 持有衍生数据和脱敏语义，Desktop 与 Widget 消费同一 `antigravity` 投影。对新客户端、未知来源和旧版本的兼容须保持局部降级，现有客户端的有效选项和数据继续可读。各界面的文案、版式、尺寸状态及渲染样本由相应 UX 文档定义。[Widget 当前选项](../../../../apps/macos/AgentDeckWidget/WidgetIntents.swift)

## 非目标与隐私边界

- AgentDeck 不调用 `cloudcode-pa.googleapis.com` 的 `v1internal:*` 或其他厂商账号接口，不读取 `ANTIGRAVITY_LS_ADDRESS`、`ANTIGRAVITY_CSRF_TOKEN`、macOS Keychain（`credential-user-scope`）或 `antigravity-oauth-token`。本主题不为 Antigravity 新增 OTel receiver 接入。后台只允许第 5 项的计划 `agy usage --json` 读取，不在后台运行 `agy -p`、单独查询 Credits 或绕过官方 CLI 读取额度。
- 独立安装的 `@google/gemini-cli` 共享 `~/.gemini/`，其顶层 `settings.json`、`oauth_creds.json`、`google_accounts.json`、`state.json`、`projects.json` 和 `trustedFolders.json` 不属于来源。`agy` 不读其中的 `oauth_creds.json` 或 `google_accounts.json`，AgentDeck 也不得读取。`~/.t3/userdata/providers/antigravity/*/antigravity-acp` 及借助环境变量或符号链接指向的隔离/越界路径不进入原生扫描、额度和扩展读取。
- 账号密钥和摘要、原始身份与探测数据、本机额度状态与测量、可执行文件版本与能力缓存、StatusLine 管理记录、命令及内部回滚备份不进入日志、一般导出或便携备份。`backup create|restore` 可携带现行规则允许的核心用量及显式 `--include-sessions` 的索引，须清除不可迁移的状态。恢复不复制原生会话文件或登录配置，不写 Antigravity `settings.json`；目标机从自身原生来源重建本地状态。App Group 只发布界面需要的已脱敏投影。[备份契约](../../../specs/cli-design.md#backup-and-device-migration)
- 真实用户状态读写沿用安装所有权、状态根保护及客户端写入守卫，隔离 `--state-dir` 不授予真实用户目录的配置写权限。自动化验证使用隔离用户目录、SQLite/JSONL 夹具和模拟命令，不读真实账号或 Token。

## 新契约范围

架构应具体写明客户端枚举和准入兼容、原生发现及扫描所有权、会话来源和可见内容、事件规范化与计价证据、原生额度门禁、锁及投递代次、Desktop/Widget wire、迁移和备份清理。StatusLine 契约涵盖 `desktop quota-statusline`、`quota capture` 和设置开关按客户端隔离的授权、捕获及恢复，以及 `managed_command_owner` 的客户端扩展。采样与估值契约涵盖 Antigravity 两端的持久等待、观测时序和绑定、自动落定、重放、取消、失效及待定与异源估值语义。Core Schema 的基线是 39，新增持久字段或约束如果需要迁移，须从 40 起步并覆盖 Go、Swift、旧数据、schema-ahead 和恢复契约。现行产品契约在各项能力评审完成后按专题闭合流程归并。[文档工作流](../../../documentation-workflow.md)

## 验收

隔离夹具与 mock 执行器须证明以下行为，真实账号和原生界面由下表单独验收。

- 三个原生根、SQLite 侧车与日志变更可增量收敛，合并重复源与 `CHECKPOINT` 时 Token 总量准确，清理或压缩后会话索引与历史用量各按契约保留或更新。凭据文件和 T3 ACP 源不被读取，搜索没有隐藏文本，来源分类不会漏计消费总量。
- 多厂商模型匹配、缓存组件、未知模型、零费率、历史账单证据与当前路由切换均有用例。Provider 管理入口拒绝 Antigravity；在无 AgentDeck Provider 选择但原生官方门禁通过时仍可读额度；Gemini API key 与不明路由不可探测。
- 以记录调用的模拟执行器检查所有后台、只读、采样、手动路径和门禁组合，包括环境清洗、单飞、超时、认证提示立即退出、读取期间账号变化和迟到的捕获。计划读取须覆盖读取关闭与默认选端、版本低于 1.5.22 或未证实、无登记形状、只登记旧版形状时的人工冷启动、同一可执行文件在版本退避到期后恢复、不受支持版本的缓存保持、未到期、新鲜被动或已存数据、失败退避、启动与 30 秒等共享周期入口的重复触发，以及 `--local-only` 和 `--legacy-manual` 零查询，还须覆盖查询在途时账号从 A 换到 B 后拒绝迟到的 A 窗口与归属，证明每个到期周期最多一个 `agy usage --json`，且计划路径零 `agy -p`、零 Credits 查询、零采样落定。夹具全部为合成数据。夹具须覆盖 StatusLine 的既有 stdout 字节顺序、按客户端授权和恢复、窗口归属及便携备份清理。采样夹具须覆盖两端登记等待、过早结束、登记前和其他会话的输入、中途捕获、手动绑定、自动落定、重放、取消及异源不可估值。
- CLI、菜单栏、Settings 和 Widget 共享有效的客户端与额度投影。尺寸裁减不影响归属判定，旧数据、未知模型或来源、未选、未开启、失效和不可用状态按各界面规则得到可辨识结果。

### 操作者门禁

| 门禁 | 人工操作与通过条件 | 未通过时 |
| --- | --- | --- |
| G1 官方额度查询 | 操作者在已登录的官方账号核实 `agy --version` 的输出格式，以及 `agy usage --json` 无提示、不启动会话，并登记脱敏的实测 usage JSON 形状。确认同一可执行文件的重复刷新复用版本缓存，替换可执行文件后才重新查询版本。用菜单栏「手动刷新」和终端显式 `--manual` 各执行一次，每次用户动作只触发一次额度查询，适用时加一次 `/credits`，卡片值与原生结果一致。在读取开启、选中且门禁通过时观察至少两个 `quota.interval`，每个到期周期最多一次 `agy usage --json`，30 秒检查、重开界面和 `⌘R` 不额外查询，读取关闭或取消选中后不再查询。命令报告 `Authentication required.` 时快速返回 `signed_out`。旧版 CLI 只验证人工回退和计划降级。 | 阻塞主动额度路径验收，纯本地和被动来源按其证据继续降级。 |
| G2 原生 StatusLine | 操作者在已有自定义 StatusLine 的 `agy` TUI 中授权、使用、停用。默认栏与自定义输出保留，故障时仍原样转发，启用时能捕获有效账号和窗口，停用后恢复此前配置。 | 阻塞 StatusLine 集成验收，保留用户原有配置。 |
| G3 WidgetKit 实机呈现 | 操作者在 macOS 添加或编辑额度 Widget，验证 Small、Medium 仅使用主槽，Large 默认 Codex + Claude，并按槽位顺序呈现 Codex + Antigravity、Claude + Antigravity。验证第二槽为「无」或与主槽重复时只呈现一端，读取关闭或任一端在设置中未选时保留槽位和对应状态。覆盖 Antigravity 有读数、无读数及归属未确认、两端多窗裁减，以及原生尺寸、语言和无障碍读序下的辨识度。 | 阻塞 Widget 界面验收，不能以 mock 或静态图代替。 |
| G4 登录隔离 | 操作者验证切换账号、退出与 API key 模式，旧窗口和测量失效且迟到抓取不会混入。验收只保留版本、脱敏结构、状态和通过条件，不保留账号原值。 | 阻塞账号隔离和会话估值验收。 |
