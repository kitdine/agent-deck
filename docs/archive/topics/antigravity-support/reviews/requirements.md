---
status: historical
topic: antigravity-support
subject: requirements.md
retired: 2026-12-09
---

# 评审记录：antigravity-support / requirements.md

## Round 1 — 2026-12-01

### 📋 评审报告：antigravity-support / requirements.md

📊 综合评分: 5/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

- **R1-F1** `[P1]` [requirements.md:54](../requirements.md#L54) — **StatusLine 标准输入 JSON 契约字段名与结构失实：将对话上下文窗口占用字段误作订阅额度，引用空内部结构体，且 `account` 字段不存在**
  - **行为风险**：下游架构与 Go 捕获器若按当前白名单实现，会将 LLM 对话上下文占用率（`context_window.used_percentage` / `remaining_percentage`）错误发布为订阅额度窗口，同时因找不到 `account` 字段导致 StatusLine 捕获永远无法提供账号归属证据（`attribution_confirmed` 始终无法由 StatusLine 确认）。
  - **证据**：对本机 `~/.local/bin/agy`（`1.5.21`）Mach-O `__TEXT,__go_type` 类型表的只读静态解析证实：(1) `types.statusLineDataInternal` 为 0 字段空结构体，标准输入 JSON 根类型为 `types.StatusLineData`（30 字段）；(2) `used_percentage` 与 `remaining_percentage` 位于 `context_window`（`types.StatusLineContext`），属对话上下文而非订阅额度；(3) 订阅额度位于 `quota`（`map[string]types.StatusLineQuotaBucket`，`json:"quota,omitempty"`），桶字段为 `remaining_fraction`（`float32`）、`remaining_amount`（`int64`）、`reset_time`（`time.Time`）、`reset_in_seconds`（`int64`）、`disabled`（`bool`），另有顶层 `plan_tier` 与 `banked_resets`（`total_remaining`、`claimable_count`、`soonest_expire_time`）；(4) `types.StatusLineData` 无 `account` 字段，身份字段为 `email`（`json:"email,omitempty"`），会话关联字段为 `conversation_id`。
  - 💡 **定向修复**：将第 54 行改为基于 `types.StatusLineData` 实证路径的白名单：从 `quota.<bucket>` 读取 `remaining_fraction`、`remaining_amount`、`reset_time`、`reset_in_seconds`、`disabled`（明确排除 `context_window.{used_percentage,remaining_percentage}`），将 `account` 修正为 `email`，明确 `remaining_fraction` 到已用百分比的换算边界以及 `plan_tier`/`banked_resets` 的处置。
  - **处置**：`-> open`

- **R1-F2** `[P1]` [requirements.md:51](../requirements.md#L51) — **原生静态适用性门禁要求 `settings.json` 含 `auth.type == "oauth-personal"` 并在「模式缺失」时阻断探测，导致 `agy` 1.5.21 默认个人 OAuth 登录用户全部被永久拒绝；同时误述 `gcp` 用途**
  - **行为风险**：标准个人 OAuth 登录的 `agy` 1.5.21 用户因 `settings.json` 不包含 `auth.type` 会命中「模式缺失时不启动探测」，导致手动刷新、被动捕获与会话采样在主路径完全不可用；将 `gcp` 视为个人 OAuth 佐证也会与企业/ADC 按项目计费路由混淆。
  - **证据**：(1) `~/.local/bin/agy`（`1.5.21`）`types.CliSetting`（43 字段，含 `modelProvider`、`gcp`、`useG1Credits`、`statusLine`）及嵌入的 `internalSettings`/`liveSettings` 中均不存在 `auth` 字段；(2) 本机已登录个人账号的实际 `~/.gemini/antigravity-cli/settings.json` 中 `auth`/`modelProvider`/`gcp` 全部缺省，`cache/onboarding.json` 含 `consumerOnboardingComplete`、`enterpriseOnboardingComplete`、`onboardingComplete`；(3) `agy` 1.5.21 内嵌提示明确移除 `modelProvider` 即使用默认登录后端，而 `gcp.project` 与 `gcp.location` 用于 Agent Platform / Gemini Enterprise 的 ADC 认证。
  - 💡 **定向修复**：移除不存在的 `auth.type == "oauth-personal"` 准入前提；按 `agy` 1.5.21 实测配置语义重写个人官方路由门禁（`modelProvider == "gemini"` 判为 `non_subscription`、`gcp.{project,location}` 或企业/ADC 路由判为非个人订阅冲突、缺省 `modelProvider` 且无企业/GCP 冲突配合 `onboarding.json` 构成默认个人官方路由适用边界；未登录态由手动刷新快败 `signed_out` 或 StatusLine 观测确认，不靠缺省配置误判登录态）。
  - **处置**：`-> open`

- **R1-F3** `[P1]` [requirements.md:57](../requirements.md#L57) — **Antigravity `quota sample start|finish` 的无探测「登记-等待-重放」状态机与现行 `unsettled` 语义冲突且缺失关键契约决策**
  - **行为风险**：采样命令无探测授权且不消费旧缓存，首次 `quota sample start --client antigravity --session <id>` 必然无合格新观测。沿用基线 `SampleUnsettled`（退出码 1 且不写库）会永久死锁无法落盘起始登记；若在 `unsettled` 时落盘待定测量，则违反失败不写库语义，且未定义待定态退出码、JSON `status`、`finish` 提前调用、`session show --tokens` 表现以及无 `--session` 参数手动刷新如何绑定到等待端点。
  - **证据**：[sample.go](../../../../../internal/quota/sample.go#L103-L239)、[quota_sample.go](../../../../../cmd/agentdeck/quota_sample.go#L75-L128) 与 [sample_test.go](../../../../../internal/quota/sample_test.go#L290) 证实 `quota sample start` 同步取得首端点后才写 `active`，`unsettled` 是 `finish` 专用退出码 1 错误且保持库不变；[valuation.go](../../../../../internal/quota/valuation.go#L189-L207) 与 [cli-design.md](../../../../specs/cli-design.md#L2657-L2694) 仅定义 `missing`/`active`/`complete` 三态，且 [valuation.go:436](../../../../../internal/quota/valuation.go#L436) 要求两端 `Source` 相同否则 `window_unverified`。
  - 💡 **定向修复**：在第 57 行明确 Antigravity 显式采样的完整产品状态机决策：(1) `start` 与 `finish` 登记等待时的持久状态、返回状态与退出码；(2) 后续 StatusLine 捕获或手动刷新到达时如何绑定及防止会话中途普通捕获误触发 `finish`；(3) `start` 未落定时调用 `finish` 与 `session show --tokens`（`data.usage.quota_valuation`）的明确结果；(4) StatusLine 与手动刷新跨端点混用时的不可估值规则（与第 58 行一致）。
  - **处置**：`-> open`

- **R1-F4** `[P1]` [requirements.md:25](../requirements.md#L25) — **第二候选路径 `/Applications/Antigravity.app/Contents/Resources/app/bin/agy` 与所引用的 `claude_exec.go` 逐部件写权限信任校验在标准 macOS 上互斥**
  - **行为风险**：直接复刻 `claude_exec.go` 的 `trustedDirectory` 检查会在标准 macOS 的 `/Applications`（`0775 root:admin`，有组写位且无 sticky 位）上恒返回 `false`，使第二候选成为死代码，或迫使实现方擅自放宽目录写权限检查破坏安全边界。
  - **证据**：本机 `stat`/`ls -led /Applications` 为 `drwxrwxr-x 0775 uid=0 gid=80 /Applications`；[claude_exec.go](../../../../../internal/quota/claude_exec.go#L180-L193) `trustedDirectory` 仅放行 `Perm()&0o022 == 0` 或 `os.ModeSticky` 目录；另本机未安装 `/Applications/Antigravity.app` 且 `agy` 1.5.21 二进制未含该路径字符串。
  - 💡 **定向修复**：二选一做出明确决策：(a) 仅保留已实测且符合家目录信任模型的 `~/.local/bin/agy` 作为固定候选，将 App Bundle 候选延后至实机验证；或 (b) 若保留 App Bundle 候选，显式区分 `/Applications` 根节点与用户家目录的受审信任模型（如所有权与签名边界），不再套用与之互斥的 `claude_exec.go` 逐目录无组写规则。
  - **处置**：`-> open`

#### 🟡 建议改进（推荐修复）

- **R1-F5** `[P2]` [requirements.md:35](../requirements.md#L35) — **`PLANNER_RESPONSE.tool_calls` 封闭工具映射遗漏实测占比最高的读写与规划工具，导致 `usage_work_signals` 严重失真**
  - **行为风险**：约 60% 读/搜索调用与 66% 文件编辑调用会被归为 `other`，导致 `TurnShape.Edited`/`Read`/`Planned`（`coding`/`debugging`/`planning` 及文件触达摘要）大面积漏判。
  - **证据**：扫描本机 `~/.gemini/antigravity-cli/brain/*/.system_generated/logs/transcript.jsonl` 全部 79 份日志：`run_command`（4953）、`view_file`（1366）、`read_file`（917）、`multi_replace_file_content`（336）、`manage_task`（253）、`replace_file_content`（241）、`edit_file`（236）、`grep_search`（231）、`write_to_file`（230）、`write_file`（186）、`list_dir`（99）、`call_mcp_tool`（72）、`exit_plan_mode`（16）、`update_steps`（9）、`enter_plan_mode`（7）；对照 [extraction.go](../../../../../internal/activity/extraction.go#L58-L63) 与 [classify.go](../../../../../internal/activity/classify.go#L60-L69)。
  - 💡 **定向修复**：在第 35 行补齐实测工具家族：`view_file`、`grep_search`、`list_dir` 与 `read_file` 同归 `read`；`replace_file_content`、`multi_replace_file_content`、`write_to_file` 与 `write_file`/`edit_file` 同归 `edit`；`enter_plan_mode`/`exit_plan_mode`/`update_steps` 供给 `planning` 信号；未识别工具保持 `other`。
  - **处置**：`-> open`

- **R1-F6** `[P2]` [requirements.md:53](../requirements.md#L53)（关联第 66、80 行） — **Antigravity `statusLine` 写入契约遗漏必填字段 `"type": "command"`，且未明确多客户端 StatusLine 命令与授权边界**
  - **行为风险**：省略 `"type": "command"` 会与 `agy` `StatusLineConfig` 及 AgentDeck `decodeStatusLineCommandEntry` 冲突，导致 `managed_command_owner` 与恢复失效；现行 `desktop quota-statusline` 与 `quota_capture` 均硬编码为 Claude，未在新契约范围明确按客户端隔离边界易导致与 Claude 耦合。
  - **证据**：`agy` 1.5.21 `types.StatusLineConfig` 中 `Type *string`（`json:"type"`，无 `omitempty`）；[config.go](../../../../../internal/usagehook/config.go#L953-L965) 强制校验 `entry.Type == "command"`；[quota.go:543](../../../../../cmd/agentdeck/quota.go#L543)、[quota_capture.go](../../../../../cmd/agentdeck/quota_capture.go#L14-L26) 与 [managed_command.go](../../../../../internal/doctor/managed_command.go#L54-L74) 均硬编码 `ClientClaude`。
  - 💡 **定向修复**：在第 53 行明确写入 `"type": "command"`、`command`、`enabled: true`、`stack_with_default: true`，并在第 80 行 `新契约范围` 中显式纳入按客户端隔离的 StatusLine 授权/捕获/恢复及 `managed_command_owner` 扩展。
  - **处置**：`-> open`

- **R1-F7** `[P2]` [requirements.md:56](../requirements.md#L56) — **手动执行 `agy -p` 的环境变量清洗清单遗漏 `agy` 1.5.21 实际读取的 `AGY_*` 路由与账号覆盖变量**
  - **行为风险**：终端中若存在 `AGY_ACCOUNT`、`AGY_ADC_AUTH`、`AGY_LLM_GATEWAY_MODELS`、`AGY_DEV_UI_URL`、`AGY_CA_CERT` 或 `AGY_BUSINESS_PAYGO_TIER`，仅清除 `GEMINI_HOME`、`AGY_ACP_FORCE_FILE_STORAGE` 与 `ANTIGRAVITY_*` 无法阻断其生效，破坏账号隔离与门禁 G4。
  - **证据**：`~/.local/bin/agy`（`1.5.21`）二进制字符串确认上述 `AGY_*` 环境变量均由 `agy` 直接读取。
  - 💡 **定向修复**：在第 56 行清洗清单中补充 `AGY_*` 前缀（至少覆盖会改变账号、认证模式、网关与证书的 `AGY_*` 变量，并说明若需保留的非路由变量白名单边界）。
  - **处置**：`-> open`

- **R1-F8** `[P2]` [requirements.md:26](../requirements.md#L26) — **Provider 非目标域的 CLI 命令与参数表述与现行代码不符，且遗漏 `usage hook` 归属钩子命令边界**
  - **行为风险**：误导下游 `ux/cli.md` 为无 `--client` 的 `provider status` 设计校验、遗漏 `--clients` 复数入口，且未裁决 `usage hook setup|status|remove|event`（含 `--client all`）对 Antigravity 的边界。
  - **证据**：[main.go:2199](../../../../../cmd/agentdeck/main.go#L2199) 证实 `provider status` 无客户端参数，`provider/credential add|update` 用 `--clients`，`provider use`/`credential list` 用 `--client`；[main.go](../../../../../cmd/agentdeck/main.go#L3773-L3839) 定义的 `usage hook` 全文未声明归属。
  - 💡 **定向修复**：在第 26 行按现行 CLI 精确列出 `provider`、`credential`、`run`、`shell`（`setup|status|remove|env`）、`shell-init` 与 `usage hook`（`setup|status|remove|event`）继续限于 `codex|claude` 域，所有客户端参数入口拒绝 `antigravity`，且 `usage hook --client all` 不写入 Antigravity `hooks.json`。
  - **处置**：`-> open`

- **R1-F9** `[P2]` [requirements.md:67](../requirements.md#L67) — **引用了代码库与现有契约中均不存在的符号名 `WidgetClientOption` 与 `WidgetQuotaClientOption`**
  - **行为风险**：误导下游 `ux/widget.md` 与 `architecture.md` 查找或引入无依据的类型重命名。
  - **证据**：全仓检索仅命中 `requirements.md:67`；[WidgetIntents.swift](../../../../../apps/macos/AgentDeckWidget/WidgetIntents.swift#L3-L14) 与 [WidgetIntents.swift](../../../../../apps/macos/AgentDeckWidget/WidgetIntents.swift#L61-L77) 实际枚举为 `WidgetClient` 与 `QuotaWidgetClient`。
  - 💡 **定向修复**：删去虚构的 `WidgetClientOption` 与 `WidgetQuotaClientOption`，直接使用 `WidgetClient`、`QuotaWidgetClient` 及 wire 值 `antigravity`。
  - **处置**：`-> open`

- **R1-F10** `[P2]` [requirements.md:33](../requirements.md#L33) — **末尾推理档位剥离清单遗漏 `agy` 1.5.21 已支持的 `-max` 档位**
  - **行为风险**：`--effort max` 产生的 `-max` 后缀模型 slug 会因被禁止剥离而落入 `unpriced_models`。
  - **证据**：`~/.local/bin/agy --help`（`1.5.21`）明确列出 `--effort (low|medium|high|xhigh|max)`。
  - 💡 **定向修复**：在第 33 行已识别末尾推理档位清单中补充 `-max`（`-low`、`-medium`、`-high`、`-xhigh`、`-max`）。
  - **处置**：`-> open`

#### 🟢 优点

- 方案 B / ToS 边界清晰且全篇一致，严格区分只读/本地路径与唯一人工手动刷新 `agy -p` 入口，不碰 Keychain/OAuth/内部 CCPA 接口，划清 `@google/gemini-cli` 与 T3 `antigravity-acp` 隔离目录边界。
- `conversation_summaries.db` 13 列、`transcript.jsonl` 消息类型、`agy conversations clean|compact`、`sessionorigin.knownClients`、`models.dev` 多厂商目录、Core Schema 39 基线与便携备份边界均与现行代码高度一致。
- `tasks.md` 正确声明 4 份 UX、架构和任务分解共 7 份文档，无 `TBD`；G1–G4 操作者门禁定义清晰。

#### 📝 总结

- **Reviewed state**: `HEAD=73e6f01dd1747cac714884ef89af1e7a70349282`, `docs/topics/antigravity-support/requirements.md` blob `23637f11c39646934582cd31995d5fe92eeaed24`, `docs/topics/antigravity-support/tasks.md` blob `afd935b9c5c1e9cad068509e1b870bb4e4ceb4ad`, CEv1 content SHA-256 `45ce206a911cedb88dd98ebf1e4ead4fe10fd374bf69ef7df09f5616670f4b16`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立评审（`antigravity` / `gemini-4-neon-xhigh`）；主控线程核验所有引用源码、二进制与机械检查结果后落盘记录；Target Class: `Design or Contract`，覆盖 [requirements.md](../requirements.md) 与初始 [tasks.md](../tasks.md) Documents 矩阵。局限：本机未安装 `/Applications/Antigravity.app` 与 `~/.gemini/antigravity-ide/`。
- **Evidence**:
  - `git hash-object` 确认候选 blob 与声明一致；`make check-whitespace` 与 `git diff --check` 退出码 `0`。
  - `bash scripts/check-topic-docs.sh antigravity-support` 与 `python3 scripts/check-docs.py` 退出码 `1`，仅报告 5 份预期尚未起草的 `[ ]` 文档，无断链或存根异常。
  - 只读实测核验 `agy 1.5.21` Mach-O `__TEXT,__go_type` 结构体、`~/.gemini/antigravity-cli/` 配置与 79 份日志工具统计、`/Applications` 权限及基线源码 `claude_exec.go`、`sample.go`、`valuation.go`、`usagehook/config.go`、`main.go`、`WidgetIntents.swift`。
- **裁决说明**：`requirements.md` 存在 4 项 P1 严重前提/契约矛盾与 6 项 P2 实证/代码一致性缺陷，依零延期规则裁决为 `FAIL`，须全部修复后进入 Round 2 复评。
- **Completion gate**: `NOT_VERIFIED`

## Round 2 — 2026-12-01

### 📋 复评报告：antigravity-support / requirements.md（Round 2）

📊 综合评分: 9/10

✅ 结论: PASS

#### Round 1 问题逐项复核（`R1-F1`–`R1-F10`）

| 编号 | 级别 | 复核结论 | 修复落点与独立核验证据 |
| --- | --- | --- | --- |
| **R1-F1** | `P1` | **closed** | [requirements.md:68-74](../requirements.md#L68-L74)。已改为基于 `agy 1.5.21` 根结构 `types.StatusLineData`（30 字段）的白名单：仅从 `quota.<bucket>` 读取 `remaining_fraction`、`remaining_amount`、`reset_time`、`reset_in_seconds`、`disabled`，明确排除 `context_window.{used_percentage,remaining_percentage}`；将身份字段修正为顶层 `email` 并限定 `conversation_id` 仅用于会话关联；明确 `disabled: true` 排除、`remaining_fraction` 为 `[0,1]` 有限数按 `(1 - remaining_fraction) * 100` 换算、`reset_time` 优先于 `reset_in_seconds`，以及 `plan_tier` 与 `banked_resets` 处置。 |
| **R1-F2** | `P1` | **closed** | [requirements.md:60-62](../requirements.md#L60-L62)、[requirements.md:33](../requirements.md#L33)。已移除不存在的 `auth.type == "oauth-personal"` 与「模式缺失阻断」前提；按 `agy 1.5.21` `types.CliSetting` 重写门禁：`modelProvider == "gemini"` 判为 `non_subscription`，`gcp.{project,location}` 或仅企业/ADC 证据视为个人订阅冲突，`modelProvider` 缺省且无冲突判为默认个人 OAuth 静态适用；`cache/onboarding.json` 仅作辅助信号，`signed_out` 仅由手动刷新快败或明确退出 StatusLine 观测确认。 |
| **R1-F3** | `P1` | **closed** | [requirements.md:78-88](../requirements.md#L78-L88)、[requirements.md:110](../requirements.md#L110)、[requirements.md:118](../requirements.md#L118)。已补全无探测采样完整状态机：活跃三态（`pending_start` / `active` / `pending_finish`）+ 最近完成记录，`start`/`finish` 登记等待退出 `0` 并释放锁；`finish` 遇未结算仍保持基线 `unsettled`（退出 `1`、不写库）；明确 StatusLine（`conversation_id` 精确匹配且须已登记 `pending_finish`）与人手 `--manual` 刷新绑定规则、`session show --tokens` 投影以及异源端点 `window_unverified` / `window_missing` 语义。 |
| **R1-F4** | `P1` | **closed** | [requirements.md:25](../requirements.md#L25)。仅保留 `~/.local/bin/agy` 为唯一固定候选，沿用 [claude_exec.go](../../../../../internal/quota/claude_exec.go#L41-L193) 的信任边界；`/Applications/Antigravity.app` 延后至实机验证后另行审定。 |
| **R1-F5** | `P2` | **closed** | [requirements.md:37-44](../requirements.md#L37-L44)。补齐 `view_file`/`grep_search`/`list_dir`/`find_by_name` -> `read`、`write_to_file`/`replace_file_content`/`multi_replace_file_content` -> `edit`、`enter_plan_mode`/`exit_plan_mode`/`update_steps` -> `planning`、`invoke_subagent` -> `delegation`，对照 [extraction.go](../../../../../internal/activity/extraction.go#L48-L70) 与 [classify.go](../../../../../internal/activity/classify.go#L60-L69) 匹配。 |
| **R1-F6** | `P2` | **closed** | [requirements.md:64-66](../requirements.md#L64-L66)、[requirements.md:96](../requirements.md#L96)、[requirements.md:110](../requirements.md#L110)。明确写入 `"type": "command"`、显式 `--client antigravity`、按客户端独立隔离同意/配置指纹/恢复记录及 `managed_command_owner` 扩展。 |
| **R1-F7** | `P2` | **closed** | [requirements.md:76](../requirements.md#L76)。环境清洗清单覆盖 `GEMINI_HOME`、全部 `ANTIGRAVITY_*` 与 `AGY_*`（点名 7 项实证变量）并叠加严格白名单边界。 |
| **R1-F8** | `P2` | **closed** | [requirements.md:26-28](../requirements.md#L26-L28)。精确对齐 `provider`/`credential`/`run`/`shell`/`shell-init`/`usage hook` 的 `--client`/`--clients`/位置参数及 `--client all` 排除 Antigravity `hooks.json`。 |
| **R1-F9** | `P2` | **closed** | [requirements.md:97-99](../requirements.md#L97-L99)。删除虚构符号，直接使用 [WidgetIntents.swift](../../../../../apps/macos/AgentDeckWidget/WidgetIntents.swift#L3-L14) 中的 `WidgetClient`、`QuotaWidgetClient` 与 wire 值 `antigravity`。 |
| **R1-F10** | `P2` | **closed** | [requirements.md:35](../requirements.md#L35)。末尾推理档位剥离清单补齐 `-max`（`-low`、`-medium`、`-high`、`-xhigh`、`-max`）。 |

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进（推荐修复）

无。

#### 🟢 优点

- Round 1 全部 10 项问题均精准闭环且无回归，全部对应 `agy 1.5.21` 实证结构与 `73e6f01d` 现行 Go/Swift 契约。
- `quota sample` 异步待定状态机与基线 [sample.go](../../../../../internal/quota/sample.go) / [valuation.go](../../../../../internal/quota/valuation.go) 高度一致。
- [requirements.md](../requirements.md) 全部 13 处文档与源码相对链接均通过验证。

#### 📝 总结

- **Reviewed state**: `HEAD=73e6f01dd1747cac714884ef89af1e7a70349282`, `docs/topics/antigravity-support/requirements.md` blob `7a474ec41e9c1b3ecc18d153b436b1772da4d955`, `docs/topics/antigravity-support/tasks.md` blob `afd935b9c5c1e9cad068509e1b870bb4e4ceb4ad`, CEv1 content SHA-256 `e9194280c53741a18c48e272642b51cd87d9d94d31bc2b8e0a59a45cffcf9b41`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Round 2）；主控核验并落盘记录；Target Class: `Design or Contract`，覆盖 [requirements.md](../requirements.md) 与 [tasks.md](../tasks.md) Documents 矩阵。供架构阶段参考（非缺陷）：采样落定原子提交须与 [quota_capture.go](../../../../../cmd/agentdeck/quota_capture.go#L28-L33) 及 [identity_reconfirmation.go](../../../../../internal/quota/identity_reconfirmation.go#L180-L222) 的 200ms 有界 SQLite `BEGIN IMMEDIATE` / fail-open 边界保持一致。
- **Evidence**:
  - `git hash-object` 与候选身份完全一致；`make check-whitespace`、`git diff --check`、`python3 scripts/check-review-records.py` 均退出 `0`。
  - `bash scripts/check-topic-docs.sh antigravity-support` 退出 `1`，仅报告 5 份预期尚未起草的 `[ ]` 文档。
  - `agy 1.5.21` Mach-O `__TEXT,__go_type` 与基线 Go/Swift 源码交叉核验全部吻合。
- **裁决说明**：Round 1 全部 10 项问题（`R1-F1`–`R1-F10`）均核实 `closed`，无新缺陷，裁决为 `PASS`。
- **Completion gate**: `VERIFIED`

## Round 3 — 2026-12-01

### 📋 增量复评报告：antigravity-support / requirements.md（Epoch 7 用户决策同步）

📊 综合评分: 98/100

✅ 结论: PASS

#### Epoch 7 用户决策增量核验

| 决策 | 复核结论 | 落点与独立核验证据 |
| --- | --- | --- |
| **决策 1（`remaining_amount`）** | **verified** | [requirements.md:70](../requirements.md#L70)。明确 `agy` 1.5.21 `types.StatusLineQuotaBucket.remaining_amount` 为无单位 `int64`，仅作为无单位原始整数保留于投影与 JSON、不可补算百分比；在版本化实测样本证实单位前，菜单栏、Widget 与 CLI 文本均省略该字段并禁止推断 `requests`/`次请求`；`remaining_fraction` 缺失或无效时仅显示 `—`。 |
| **决策 2（Large 额度 Widget 1–2 订阅方案 A）** | **verified** | [requirements.md:97](../requirements.md#L97)、[requirements.md:127](../requirements.md#L127)。保留现有 kind 与主槽 `client`（默认 Codex），Small/Medium 仅用主槽，Large 新增 `secondClient`（无/Codex/Claude/Antigravity，默认 Claude）去重呈现 1–2 块；读取关闭或设置未选保留原槽状态；设置页与菜单栏继续支持三端；G3 操作者验收条件同步更新。 |

#### 🟢 复核结论

- 全文与 4 份 UX 契约保持一致，无新增或残留缺陷，无自相矛盾。

#### 📝 总结

- **Reviewed state**: `HEAD=28f6330e493136f52d5cc8a36d1f164f628c6254`, `docs/topics/antigravity-support/requirements.md` blob `4e4abd0ac317424943e5fff84f75493dc9570c5a`, CEv1 content SHA-256 `660f6a43f7139bf97232c316e01fa2bc47c8a8102a92b91135f8050d9bd040f4`。
- **Reviewer / Method / Scope**: 冷上下文跨 Harness / 跨厂商独立复评（`antigravity` / `gemini-4-neon-xhigh`，Epoch 7 增量复核）；主控线程核验后落盘。Target Class: `Design or Contract`，覆盖 `git diff HEAD -- docs/topics/antigravity-support/requirements.md` 及其与 4 份 UX 文档的一致性。
- **Evidence**: `git diff --check`、`make check-whitespace` 退出码 `0`；`git hash-object` 与声明 blob 完全一致；与 4 份 UX 契约及原型标本交叉核验无冲突。
- **裁决说明**：Epoch 7 两项用户产品决策完整、准确落地，裁决为 `PASS`；CEv1 门禁 `3/3 VERIFIED`。
- **Completion gate**: `VERIFIED`

## Round 4 — 2026-12-03

### 官方 usage 修订独立评审

✅ 结论: FAIL

- 证据门禁：FAILED

Codex Sol `high` 冷评审读取当前专题修订。协调侧核对文档 blob `290f58e9351f92682f7b11d8fdd0c1d596f3f9a8`、原型清单（适用时）及 43 路径修订摘要 `a840dc3a2633d2896de8c95adfa4d185c9465e4dba03ccba7f4d28e59785670f`。本轮引用和发现绑定此内容状态。原评审历史继续保留。

- **AGYU-REQ-R4-F1 · 旧版冷启动条件缺失。** 人工路径的版本探测被 usage 形状门禁拦截，只有已登记旧版形状时无法建立版本证据。计划路径与人工路径需要各自按相关登记形状准入。

修订后的这部分契约需要重新独立评审。

## Round 5 — 2026-12-03

### 官方 usage 修订定向复评

✅ 结论: FAIL

- 证据门禁：FAILED

Codex GPT-6.2 Astra `high` 独立复评，重算 43 路径摘要 `fc290ab1a25a0c0aaa77e0db611ddc40889f2d6ea2f99306bdfbb70be4520820`，与派发候选一致。本文档 blob 为 `0148a22065e31d1263e379d39c0caad89d3a610b`。复用已有文档结构和差异检查，实查原型清单。

- **AGYU-REQ-R4-F1 已关闭。** 冷启动的版本探测条件已区分人工及计划路径。

- **AGYU-REQ-R5-F1 · 登记形状的执行门禁。** §5 人工额度命令的执行条件遗漏与命令对应的登记形状。只登记旧版形状时，识别出 1.5.22 仍应执行零次额度命令。

对应条款修订后定向复评。

## Round 6 — 2026-12-03

### 响应形状执行门禁复评

✅ 结论: PASS

- 证据门禁：VERIFIED

Claude Code Opus 5.5 `medium` 独立核对 HEAD 和各文档 SHA-256，沿用本候选的 L0 检查。**AGYU-REQ-R5-F1 已关闭。** 人工刷新只有在所选命令对应的响应格式已登记时才执行额度命令。只登记旧版形状、识别出 1.5.22 时，额度和 Credits 命令均为零次。

当前文档 blob 为 `9086952d65ec8f3ee2b2fae49526c34340260556`，CEv1 三项必需证据均适用。
