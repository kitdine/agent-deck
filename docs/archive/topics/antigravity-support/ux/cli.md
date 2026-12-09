---
status: historical
created: 2026-12-01
retired: 2026-12-09
---

# Antigravity — CLI

Stage: final，2026-12-03 修订草案（未修订条款沿用 Stage 7a 与 [architecture.md](../architecture.md) §8 的对账及 Round 3 评审与原型证据。§1 的 `desktop quota-refresh` 两行、§2 第二项和 §6 的触发行按官方 `agy usage` 修订，待重新评审，不沿用旧评审结论）

在终端选择 Antigravity 用量、会话与扩展，读取已观察到的额度，显式登记会话采样的起点和终点。主题范围见[已批准需求](../requirements.md)，已有参数、输出和交互保留[CLI 手册](../../../../specs/cli-manual.md)及[会话额度估值](../../../../topics/subscription-quota-conversion/ux/cli.md)的契约。

## 1. 入口

| 精确调用示例 | 结果与边界 |
| --- | --- |
| `agentdeck usage stats --client antigravity --period 7d` | 用量、缓存命中、模型、价格覆盖、工作信号和时段。支持现有 `--no-scan`、`--interactive`、过滤和排序。指定历史 provider 过滤基于已有归因证据。 |
| `agentdeck usage signals --client antigravity --period 7d --session-scope work` | 默认扫描后返回 Activity、Workflow、Tooling，保留现有 `--kind`、`--sub`、`--activity`。失败用上次已提交数据及覆盖警告。 |
| `agentdeck session list --client antigravity --session-scope all` / `agentdeck session search "quota" --client antigravity --session-scope work` | 仅索引中的获准可见文本；既有默认范围、分页及空/部分/不可用语义。 |
| `agentdeck session show <id> --client antigravity --tokens` | 所选会话费用下增列额度估值；`--page` 只影响逐笔调用列表。交互查看器的 Tokens 页读取同一结果。跨客户端 ID 冲突时要求 `--client`。 |
| `agentdeck session exclude --kind client --value antigravity` | 保存现行索引排除规则；不删除原生文件或历史用量。 |
| `agentdeck session classify <id> --client antigravity` | 查看来源与有效覆盖。沿用 `--id`、`--set work\|auxiliary`、`--clear`、revision、request 回执与错误规则。无派生结果为 `unknown`，只有父子关系仍视为未确认子任务。 |
| `agentdeck extension list --client antigravity --kind skill` / `agentdeck extension scan` / `agentdeck extension show <id>` / `agentdeck extension doctor` | list 是客户端和类型过滤，scan 与 doctor 无客户端参数并纳入此端；show 用现有全限定 ID。类型为 `plugin\|skill\|mcp`，无指令或 Hook 类型。 |
| `agentdeck doctor` / `agentdeck doctor --format json` | 增加 Antigravity 原生来源、可用能力和按客户端的 `managed_command_owner`。失配按 `claude,codex,antigravity` 固定顺序列出实际受影响的端。`next` 说明忽略的管理命令，`recovery_command` 是操作者按守卫执行的首个恢复入口，详见 §4。只诊断，无探测、接管和配置写入。 |
| `agentdeck quota` / `agentdeck quota --format json` | 所有端只读投影，文本与 JSON 同一视图。仅在相应门禁允许时检查日常静态信息及已存捕获；无需客户端参数，既不写库也不执行 `agy`。 |
| `agentdeck desktop quota-statusline enable --client antigravity --format json` / `agentdeck desktop quota-statusline disable --client antigravity --format json` | 既有 JSON-only 管理入口。按端独立保存同意和恢复；省略 `--client` 仍解析为 Claude。enable 需读取打开/选中及写入守卫；disable 按所有权及指纹安全恢复，不能覆盖用户后续改动。 |
| `agentdeck quota capture --client antigravity` | 隐藏的已授权命令链入口，按客户端消费原生 StatusLine stdin。省略客户端保持已有 Claude 行为。stdout 仅逐字转发已有命令，即使存储失败也不加输出、进度、JSON 或查询。 |
| `agentdeck desktop quota-refresh --format json` / `agentdeck desktop quota-refresh --format json --local-only` | `--local-only` 时 Antigravity 仅读本地投影、静态门禁及已存捕获。无标志时，只有 `agy` 1.5.22 及以上、构建中存在已登记 usage 响应形状且计划读取到期，才执行一次 `agy usage --json`，否则同样只读本地。到期条件为读取开启、已选、门禁通过、满 `quota.interval` 且不在失败退避期，并且没有足够新的状态栏或已存读数。桌面启动、唤醒、来源变化和定时完整刷新及 30 秒检查都以无标志方式调用，共用同一到期判断，重复调用不会多查。`--local-only` 只读本地。JSON envelope 不变。 |
| `agentdeck desktop quota-refresh --format json --manual` | 只有人员亲自运行，或点菜单栏「手动刷新」，才允许进入人工查询。版本须由 `agy --version` 识别且对应响应形状已登记。1.5.22 及以上执行 `agy usage --json`，明确识别的受支持旧版回退 `agy -p "/quota" --output-format json`，版本未知、不受支持或缺少已登记形状时不查询。JSON-only，`--manual` 与 `--local-only` 互斥。 |
| `agentdeck quota sample start\|finish\|cancel --client antigravity --session <id>` | 对已知会话登记与读取测量状态，text 和 JSON；只读本地证据和管理测量，永不启动 `agy -p`。 |
| `agentdeck backup create` / `agentdeck backup restore <archive>` | 延用允许核心用量和显式 `--include-sessions` 的索引。恢复从目标机原生源重建本地状态，保留现行目标校验；不携带客户端原生文件、本地额度/测量、身份、投递密钥和状态栏管理。 |

Provider/Credential、运行包装、shell 集成及运行时 attribution Hook 继续是 Codex 与 Claude 域。以下是未识别的客户端在其客户端参数位置的整行 stderr。JSON 保留同一 `error.message`，不为 Antigravity 新设 provider 值。

| 入口与位置 | stderr 原文 | JSON code / exit |
| --- | --- | --- |
| `provider add\|update`、`credential add\|update` 的 `--clients codex,antigravity`；`credential list --client antigravity` | `invalid client "antigravity"` | `invalid_argument` / 2 |
| `provider use <name> --client antigravity` | `invalid_provider: client` | `invalid_argument` / 2 |
| `run antigravity --` | `usage: agentdeck run <codex\|claude> -- <client arguments>` | `invalid_argument` / 2 |
| `shell env antigravity` | `unsupported client "antigravity"` | `invalid_argument` / 2 |
| `usage hook setup\|status\|remove --client antigravity`、`usage hook event antigravity`（text） | `usage hook client must be codex, claude, or all` | `invalid_argument` / 2（event 只支持 text） |

`provider status [name]` 只接收 provider 名，输出两端原矩阵。 `shell setup|status|remove` 选择 shell，`shell-init <bash|fish|zsh>` 输出包装；它们无客户端选择入口。`usage hook event` 的位置客户端只接受 Codex/Claude，显式 `all` 返回 `usage hook event requires codex or claude client`。三个 lifecycle 命令的 `--client all` 仍只管理 Codex 或 Claude，保持 Antigravity 的 `hooks.json`。所有拒绝发生在配置、凭据或客户端进程改变前。

## 2. 额度、访问和显示

- 读取/选择和原生路线依次判定。已知 `modelProvider == "gemini"` 优先返回 `non_subscription`。存在 GCP 项目/区域、已验证企业或 ADC 证据返回非个人路线；未知的非空 provider 或不可判断配置也阻止探测。缺省或空 provider 且无冲突为静态适用；onboarding 和缺省键不证明已登录或付费。现行 Provider 选择与这个门禁无关。
- 符合门禁的人员手动动作按可信版本及所选命令的登记形状执行最多一次额度查询。`agy` 1.5.22 及以上且已登记对应 usage 形状时执行不启动会话的 `agy usage --json`。只有版本经 `agy --version` 明确识别为已登记 `/quota` 形状的受支持旧版时才回退 `agy -p "/quota" --output-format json`，版本未知、不受支持或缺少所选命令的登记形状时，额度命令执行零次，人工入口返回现有 `probe_failed`，usage 失败也不改用 `/quota`。版本与能力按可信可执行文件身份在本机缓存。可执行文件被替换或文件事实变化、构建的登记形状集合变化、缓存记录损坏或权限不符时缓存失效并重新识别版本。版本查询暂时失败记为未知，退避到期后对同一可执行文件重查。已确认不受支持的版本保持缓存，直到可执行文件身份或登记形状集合变化。人工版本识别需要存在任一已登记形状（旧版 `/quota` 或 usage），计划读取需要已登记的 usage 形状。[1.5.22 发布说明](https://github.com/google-antigravity/antigravity-cli/releases/tag/1.5.22) 额度查询成功且已证实同周期或当前同代同账号适用时才加一次 `agy -p "/credits" --output-format json`。无标志的 `desktop quota-refresh` 只在计划读取到期时执行一次 `agy usage --json`，不运行 `agy -p`、不查 Credits、不落定采样端点。计划读取缺少对应登记形状时，额度命令执行零次，继续读取本地投影。人工版本查询仍按独立门禁判断。只有实际执行额度命令并取得不匹配 G1 登记形状的响应，两种入口才返回 `parse_failed`（`failure_detail=shape_invalid`）。两种查询都沿用 `antigravity_quota` 来源和 `Antigravity /quota` 标签。只在真正的 `exec.ErrNotFound` 时检查唯一固定备用 `~/.local/bin/agy`；`exec.ErrDot` 等错误终止。备用按真实路径、所有权、模式、sticky 和 Darwin ACL 校验，从经验证绝对路径执行。App Bundle 候选等真实安装后审定。执行环境使用白名单，丢弃 `GEMINI_HOME`、所有 `ANTIGRAVITY_*` 和 `AGY_*`。用跨进程锁/单飞及有界共同预算，stdout 或 stderr 一出现 `Authentication required.` 就取消回收并将状态转为 `signed_out`，不等待认证输入。刷新结果仍使用 `gate_reasons`、`alerts` 的现有命令 envelope，后续 `quota` 才展示投影。对 Antigravity 的签出/门禁结果可读且结构化。无报告、解析失败和同代探测失败按现有原因。AgentDeck 无直接厂商请求，手动客户端可能联网。
- 捕获配置是类型为 `command` 的 `statusLine`，`enabled: true`、`stack_with_default: true`，保留全部原设置及先前命令。进入命令时记实际观测时间。原命令接收原始 stdin，stdout 完成转发后才能打开 SQLite；捕获其后重验门禁、管理所有权和代次。输入无效或竞争时保留原输出，不能把凭据、原始命令响应或私有调试给 stdout/stderr。
- 版本化输入只取 `quota.<bucket>` 中已获准的字段，跳过 `disabled` 桶。有效的 `remaining_fraction` 变为已用百分比，缺失、越界、非有限或类型错误显示未知。合法非负整数 `remaining_amount` 仅作为原始值进入 JSON 窗口对象，省略单位字段。重置优先有效的 `reset_time`，才用实际观测时刻加可表示的非负 `reset_in_seconds`。上下文窗口的百分比永远不进入额度。安全的 `plan_tier` 和经过验证的 `banked_resets` 才可发布，后者独立于可支出 Credits 和额度窗口。静态文件没有额度数字。
- `quota` 文本沿用头行、归属句、最小 32 列窗口名、各窗口的实际观测时间和来源、重置次数和本地观察重置。`used_percent` 为空时百分比位置只显示 `—`，未知重置输出 `reset time not reported`，窗口行省略原始余量。无计数时省略 `reset allowance`。当同周期的适用 Credits 已安全投影时另列 `Credits: reported  (via antigravity_credits)`。CLI text 维持无登录行。
- 首次读到 Gemini API key 或其他阻断路线，且没有前代个人额度可失效时，`applicable: false`，`applicable_reason` 记录门禁，`failure` 和 `quota_context` 均为 `null`。文本为 `Antigravity: not applicable, <reason>`。有前代额度因退出、换号、确认换到非个人路线或身份密钥重置而失效时，`applicable: true`，`applicable_reason: null`，`failure: null`，`quota_context` 含 `invalidated_at` 和 `reason`，窗口为空。按 `renderQuotaText` 的头行分支输出 `Antigravity, plan not reported` 及归属提示，失效原因由 JSON 承载。只有 `failure != null`、`quota_context == null` 且窗口为空时使用 `Antigravity: no figures, <reason>`，例如无前代额度时的签出。
- 计算归属需要当前新鲜已识别身份、至少一窗及全部窗口相同可比账号。顶层 `email` 只在 Go 派生安装侧 HMAC，原值不落盘，`conversation_id` 只用于绑定。手动窗口缺比较值时不使用已有捕获的邮箱。旧代不会再次发布。

## 3. 采样与估值状态

同一状态根和锁下，Antigravity 只保留一条活跃记录及一条最近完成记录。记录绑定当前投递代次和已选会话。保存、落定、取消、失效及重放按原子状态处理，等待时释放锁。

| 命令与先前状态 | 文本 stdout 或 stderr | JSON 关键值 / exit |
| --- | --- | --- |
| `start` 无活跃记录，或同会话重放仍等起点 | `Waiting for a start reading`（stdout） | `data.status=pending_start` / 0 |
| `start` 回读已落定起点 | `Measurement started (2026-08-18 14:28:00 UTC)`（stdout，时间为实际观测） | `data.status=active` + `started_at` / 0 |
| `start` 重放同会话已等终点 | `Waiting for a finish reading`（stdout） | `data.status=pending_finish` + `started_at` / 0 |
| `finish` 已有起点且用量结算，或同等待终点重放 | `Waiting for a finish reading`（stdout） | `data.status=pending_finish` + `started_at` / 0 |
| `finish` 回读最近完成且没有同会话活跃记录 | `Measurement completed (2026-08-18 14:29:00 UTC)` 加估值报告（stdout） | `data.status=complete`、两时刻和 `quota_valuation` / 0 |
| `cancel` 有匹配、或缺少匹配 | `Measurement cleared` 或 `No active measurement for this session`（stdout） | `data.action=cancel`、`data.status=missing` / 0 |
| `finish` 仍等起点、或起点已有但用量未结算 | `Usage is still settling`（stderr） | `error.code=unsettled` / 1 |
| `start` 其他会话活跃；`finish` 无可重放结果且其他会话活跃 | `Another measurement is active`（stderr） | `error.code=measurement_conflict` / 1 |
| `finish` 无匹配的记录且无可重放结果 | `Start a measurement first`（stderr） | `error.code=measurement_missing` / 1 |
| `finish` 发现采样账号已改变并确认失效 | `The sampled account changed`（stderr） | `error.code=measurement_missing` / 1 |
| 读取关闭或未选 Antigravity | `Quota reading is off` / `Antigravity is not selected for quota reading`（stderr） | `error.code=probe_disabled` / 1 |
| 已确认非个人、未知路线或已明确签出 | `A verified personal subscription route is required for quota sampling`（stderr） | `error.code=not_official` / 1 |

`start` 重放保留登记时间，`finish` 在同会话无活跃记录时可回读最近完成，`cancel` 仅清除匹配等待/活跃记录并保留完成记录。不存在的会话仍返回 `session_not_found`，语法和格式错误退出 2。读取、选端、路由和代次门禁在登记、重放或落定前验证。错误在 text 模式走 stderr，在 JSON 模式以 `data: null`、`error.code` 和同文案的 `error.message` 输出到 stderr。

后续合格输入自动落定 `Before`、`After`。StatusLine 入口的 `conversation_id` 必须完全等于登记会话。独立人员手动刷新在发起查询时绑定唯一等待端点。二者的实际观测时间均不能早于登记；手动查询还必须在登记之后发起。发布时要求原等待端点和投递代次不变、至少一项合格窗口、可比较账号相符。缺比较值保留未确认；已确认换号使测量失效。不同会话、登记前缓存、尚未登记终点时来的中途观测、后台检查和取消后迟到的旧输入均不落定该端点。可用输入仍可按门禁更新普通投影。

| `data.usage.quota_valuation` | Tokens 文本摘要 | 每窗 |
| --- | --- | --- |
| `pending_start`、`coverage=unknown`、`windows=[]` | `Quota valuation` 显示 `Waiting for a start reading` | 无估值 |
| `active` | `Measurement in progress · finish to see window changes` | 现行已读起点 |
| `pending_finish`、`coverage=unknown` | `Waiting for a finish reading` | 仅 `before`，`measurement_in_progress`，无估值 |
| `complete`、可比 | 完整测量/局部片段及条件估值 | 只有同池、可靠变化、精度、可定价与用量归属满足现行规则才有 `estimate`，保留账号条件 |
| `complete`、StatusLine 与手动异源 | `Measurement complete`，`5-hour window` 等原窗口标签旁显示 `Window or account could not be verified` | 可配对窗口 `reason=window_unverified`、`assumptions: []`、无估值。找不到端点的窗口为 `window_missing` |
| `missing` | `No saved measurement` | 无窗，无估值 |

`data.quota_valuation` 在采样完成结果沿用同模型。`coverage=full|portion|unknown` 只按所选会话调用时间与端点判断；两端不可排序、没有调用，或任一调用无时间时为 unknown。端点 `source` 区分 StatusLine 和手动 `/quota`；缺账号证据保留条件说明。重置、混合账单、其他本地用量、金额、型号和精度按现行原因码保真；`window_unverified` 是逐窗原因，整体仍是 `complete`。

## 4. 逐字符样本和双语文案

共享产品原型的 `?surface=cli&agyCli=<case>` 展示 text、JSON、stdout、stderr 和退出码。UTC 时间、会话和用量单位均为夹具。架构逐项审定新增原因值和缺值字段。[产品原型](../../../../../prototype/README.md#antigravity-框架标本) · [完整终端转录](prototype/cli-transcripts.txt) · [标本 manifest](prototype/manifest.json)

| 原型 case | 入口及差异 |
| --- | --- |
| `quota-confirmed`、`quota-manual` | `quota` 中 Antigravity 段的同号 StatusLine 读数和手动读数（本代身份已识别、有可比较基线且基线密钥就是本机当前密钥时手动读数沿用该账号，否则为未确认账号），逐窗来源与观测时间可辨 |
| `quota-never-probed`、`quota-signed-out`、`quota-api-key`、`quota-route-conflict`、`quota-route-unknown` | 首次无观测、签出和三类路线门禁。`quota-signed-out-discarded`、`quota-api-key-discarded` 证明失效上下文独立保留 |
| `quota-unknown-percent`、`quota-credits` | 百分比及重置时间未知、无单位的原始余量只出现在 JSON，以及独立 Credits 状态及来源 |
| `manual`、`manual-signed-out`、`manual-conflict` | 手动刷新 JSON-only 与成功/快退/参数冲突的输出位置 |
| `statusline-enable`、`statusline-disable`、`capture` | 授权/恢复 JSON 与原 stdout 透传 |
| `doctor-owner`、`doctor-owner-codex`、`doctor-owner-claude`、`doctor-owner-claude-hook`、`doctor-owner-mixed` | Antigravity 单端及混合失配的 `reason` 顺序、`next` 和首个恢复命令 |
| `pending-start`、`active`、`pending-finish`、`complete`、`missing`、`cancel`、`unsettled`、`measurement-conflict`、`measurement-missing` | 采样 stdout / stderr、状态、可用时间、完成报告、退出码和 JSON |
| `account-changed`、`sample-reading-off`、`sample-not-selected`、`sample-route-gate` | 换号失效以及读取关闭、未选、路线拒绝的 text/JSON stderr，全部退出 1 |
| `tokens-pending-start`、`tokens-pending-finish`、`tokens-complete`、`tokens-window-unverified` | `session show --tokens` 估值节的文本和 `data.usage.quota_valuation` 字段。转录只截取 Tokens 估值节，保留其余调用数据现行结构 |

2026-12-03 修订不改变上述 case 的文本、JSON、输出流或退出码。`manual*` 转录只展示与命令无关的刷新 envelope，`quota-manual` 的来源标签保持 `Antigravity /quota`，因此现有转录仍可复用。无标志周期的计划读取没有单独转录，复评时确认是否需要补充 case。

`managed_command_owner` 使用一条警告 `managed_command_owner_mismatch`，`reason` 按 `claude,codex,antigravity` 去重排列，以逗号连接。单端 Antigravity 的 `next` 为 `Antigravity status-line command points to another AgentDeck installation and is ignored.`，恢复入口为 `agentdeck desktop quota-statusline enable --client antigravity --format json`。混合失配时，`next` 先输出 `<Claude / Codex / Claude and Codex> managed commands point to another AgentDeck program and are ignored.`，再输出 Antigravity 句及 `For Antigravity, use <Antigravity 恢复入口>.`。文本 `recovery:` 与 JSON `recovery_command` 都只给首个命令。混合时保留现有恢复优先级，双 Hook 用 `agentdeck usage hook setup --client all`，单 Hook 用对应端，仅有 Claude 状态栏则用 `agentdeck desktop quota-statusline enable --format json`，保留省略 `--client` 解析为 Claude 的行为。操作者分别处理各端，Antigravity 状态栏恢复仍要求独立同意及所有权和写入守卫。

| 渲染标本 | 证明点 |
| --- | --- |
| [等待起点](prototype/cli-pending-start-en-dark.png) | 成功登记，stdout 无估值 |
| [等待终点](prototype/cli-pending-finish-en-dark.png) | 已知起点与等待状态同屏 |
| [测量冲突](prototype/cli-measurement-conflict-en-dark.png) | text/JSON 错误在 stderr，退出 1 |
| [测量完成](prototype/cli-complete-en-dark.png) | 条件金额、估值与窗口标签大小写 |
| [异源不可比](prototype/cli-tokens-window-unverified-en-dark.png) | 窗口原因、两个来源及空 assumptions |
| [未知占比与重置](prototype/cli-quota-unknown-percent-en-dark.png) | 文本 `—` 和 `reset time not reported`，JSON 同时保留两个 null |
| [Credits](prototype/cli-quota-credits-en-dark.png) | Credits 与官方重置次数各自成行 |

下表中的 en 是产品 CLI 的原文。zh-Hans 对照供中文帮助和评审阅读。菜单栏、设置、Widget 和原型控制界面同时发布 zh-Hans/en 文案，产品 CLI 输出继续与 locale 无关。

| 条件 | zh-Hans | en |
| --- | --- | --- |
| 从未观测 | Antigravity · 尚未读到额度 | Antigravity: no figures, not yet observed |
| Gemini API key | Antigravity · Gemini API key 模式不适用 | Antigravity: not applicable, Gemini API key mode |
| GCP、组织或 ADC | Antigravity · 非个人订阅路线不适用 | Antigravity: not applicable, non-personal subscription route |
| 未知路线 | Antigravity · 无法确认个人订阅路线 | Antigravity: not applicable, personal subscription route could not be verified |
| 快速签出 | Antigravity · 未登录订阅账号 | Antigravity: no figures, not signed in |
| 状态栏及手动来源 | Antigravity 状态栏 / Antigravity /quota | Antigravity status line / Antigravity /quota |
| 归属未确认 | 无法确认账号归属 | account attribution cannot be confirmed |
| 创建至落定 | 等待起点读数 / 已开始测量 / 等待终点读数 / 测量完成 | Waiting for a start reading / Measurement started / Waiting for a finish reading / Measurement completed |
| 缺失、取消 | 此会话无活跃测量 / 已清除测量 | No active measurement for this session / Measurement cleared |
| 拒绝 | 用量仍在结算 / 另有活跃测量 / 请先开始测量 | Usage is still settling / Another measurement is active / Start a measurement first |
| 异源不可比 | 无法核实窗口或账号 | Window or account could not be verified |
| 重置缺失 | 未报告重置时间 | reset time not reported |
| 触发冲突 | 手动刷新与仅本地不能同时使用 | desktop quota-refresh: --local-only and --manual cannot be combined |

## 5. 终端矩阵、无障碍与验证

macOS 本机为主。默认 line-oriented 输出、显式 `--interactive` 才进入现有只读 TUI，继续要求 text、TTY stdin/stdout、支持的 `TERM` 和对应入口最小尺寸。新增动作无确认提示和后台输入等待。管道、重定向、`NO_COLOR`、`--no-color`、`TERM=dumb` 使用现有纯行输出，stdio 不因 locale 改变，JSON envelope v1 单条 UTF-8 LF 结尾。stdout 放数据，进度或错误走 stderr，`quota capture` 保持命令链原字节；非法参数 2，动作拒绝/运行失败 1，成功/幂等 0。JSON 消费者容忍新增来源、窗键及原因。

现有普通输出按可见字符单元对齐，宽终端按列，60–79 列下现有 reducer 收紧附属列，窄宽时将元数据接续到后续行，`quota` 窗口保持 32 列最小宽并允许终端自然换行。未知值和结果不靠色彩。会话文本清理行内控制字，保证 CJK、组合字及 emoji 可读。交互 Tokens 保留已选会话、页、区块和滚动状态。Esc、Ctrl-C、EOF、SIGWINCH、关闭或错误仍由现有 UI 负责退出、重排与资源释放，不新增按键或暂停读库。手动刷新被取消或失败后释放锁回到已有提示；取消采样用独立显式 `cancel`。

原型检查逐字符格式、流、退出、状态和几何。后续需用隔离用户目录、只读数据库/日志夹具和记录调用的 mock 测试器验证输出、flags、准入、默认迁移、stdout 字节、取消/冲突/重放/延迟输入、账号隔离和异源估值；无真实令牌或探测。48×10、80×24、120×40 及短/宽切换用 PTY 验证显式交互及原清理、无颜色和非 TTY fallback。只有 G1/G2/G4 的真实操作者验收能验证两条原生入口、真实 StatusLine 和隔离；原型可用性由 G3 单独在真实 WidgetKit 验证。

## 6. 数据需求

| 字段、枚举或行为 | 用途与约束 |
| --- | --- |
| 分用途客户端准入、`antigravity` 名称与旧 stdout/stderr/exit 契约 | 用量/会话/扩展/额度新增，Provider/Credential/Run/Shell/Hook 排除，留住各原参数域及默认。 |
| 三个获准原生根、SQLite summaries 与侧车、日志主/备用及游标 | 只读稳定会话身份、时间、原生关系、项目等可见元数据；不可读和确认消失分开。不得读二进制 conversations、Gemini CLI 凭据、T3 ACP 或越界路径。 |
| 原生汇总/步骤 key、`PLANNER_RESPONSE` 时间、原始模型、普通输入/缓存读取/输出、allowed text 和安全 tool 元数据 | 原子增量与跨文件幂等。CHECKPOINT 不重复计数。仅 USER_INPUT、PLANNER_RESPONSE 可见文本进入索引；不含思维、系统/临时消息、参数/路径、命令和结果。 |
| 价格状态、费率目录/已验证别名、模型尾档位、账单渠道证据、Token 与时间及覆盖 | 先完整 slug/alias，再已识别 `-low\|-medium\|-high\|-xhigh\|-max`。每调用或经证实区间绑定原生计费，逻辑输入含缓存读但组件分别定价，未知与 unpriced 保留。 |
| Work Signals 类、原生起源及人工 override 状态、session ID/client、revision/request 回执、只读/局部覆盖 | `read\|edit\|bash\|mcp\|other`、planning/delegation 等派生、会话管理和 `work\|auxiliary\|all`，不从关系/标题单独推出辅助。 |
| extension 的 kind/client/native ID/scope/capability、诊断名和安全错误、`managed_command_owner` | `reason` 顺序 `claude,codex,antigravity`，`next` 按单端/混合句式，`recovery_command` 单字符串保存首个恢复入口。管理受已知原生能力、同意及守卫约束。 |
| quota v1 投影 `available/reading/clients`，每端 `applicable`、`applicable_reason`、`failure`、`failure_detail`、`quota_context` | `applicable: false` 带门禁原因且 `failure`/`quota_context` 为空。`quota_context` 非空时 `applicable: true`、`failure: null`，保留失效时刻及原因。文本沿用现有头行、无数字失败行及不适用分支。 |
| 窗口 `used_percent`、`remaining_amount` | `used_percent` 现行 Go 类型为非空 `float64`。Antigravity v1 JSON 始终给出有限 `[0,100]` 数字或 `null`，旧消费者只接收数字时需要兼容 `null`，Codex/Claude 已有读数仍为数字。`remaining_amount` 是合法非负整数或 `null`，如 `"remaining_amount": 120`。两字段独立解析，JSON 省略单位字段，余量无法换算百分比。 |
| `plan/plan_reason/plan_display`、source、窗口 key/label/pool/跨度/精度、可空重置及原因、实际观测时间、陈旧与紧张度、reset allowance/原因、`credits_reported`/`credits_source` | 窗口来自捕获和独立手动刷新。仅安全且适用时发布 Credits 状态及 `antigravity_credits` 来源，与重置次数及百分比分离。 |
| `identity` 状态、脱敏投影与新鲜度、`quota_association`、`attribution_confirmed`、投递代次、失效理由 | StatusLine HMAC 留在本机；比较仅有效当前同号，识别与窗口归属分开，旧数据和测量不可重用。 |
| 人手触发身份、计划读取到期、版本证据、子进程环境、exec 路径与安全、共享超时/单飞、刷新 `gate_reasons/alerts` | 人手入口可运行版本对应的额度查询及条件 Credits。periodic 只在到期时运行一次 `agy usage --json`，样本脚本或智能代理不触发，真签出立即回收。 |
| 每端 consent、受守卫写入/备份、管理/恢复结果、配置 eligibility、指纹、完整旧 stdin/逐字节 stdout、按代捕获 | 启用/禁用可独立恢复；捕获不破坏原链路；只读诊断。私有原值不上线。 |
| 等待/活跃/完成记录、命令 action/状态、会话绑定、登记与观测时刻、端点代次、已结算判断、重放/取消/失效 | `pending_start\|active\|pending_finish\|complete\|missing` 与 `unsettled\|measurement_conflict\|measurement_missing` 等结果。`account_changed` 投影为 `measurement_missing`，保留专用文案。Antigravity 选端与路线拒绝沿用 `probe_disabled`、`not_official` 代码和 §3 的专用文案。 |
| `quota_valuation` 的 version、status、coverage、窗键、显示标签、池、跨度、Before/After 可用时间/来源/数值、原因、假设、差量和条件性金额 | 异源可比条件失败返回 `window_unverified` 与 `assumptions: []`。`quotaReadingSource` 注册 `antigravity_statusline` → `Antigravity status line`，`antigravity_quota` → `Antigravity /quota`。共用终端 formatter 当前将短标签转大写，估值路径须保留 `Quota valuation` 与原窗口标签的大小写，继续使用现行宽度和换行规则。 |
| 便携备份允许范围与恢复清理、Core Schema 39 兼容及需迁移时从 40 起 | 排除身份/摘要、额度/测量、记录和客户端原生文件，旧数据、schema-ahead 和恢复都由架构覆盖。 |
