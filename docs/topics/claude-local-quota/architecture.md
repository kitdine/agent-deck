---
status: active
created: 2026-11-28
---

# Claude 额度本地优先采集 — 架构

本文为 [requirements.md](requirements.md) 与三份界面文档（[菜单栏](ux/menubar.md)、[Widget](ux/widget.md)、[CLI](ux/cli.md)）规定契约，并逐项答复界面提出的数据需求。

**基线**：`main` 的 `4797304`，已含 v0.7.5 的额度身份迁移 36，以及 v0.8.0 第一批装配进来的计价迁移 37 与额度采样迁移 38。实现前须先把这一基线合入 `feature/claude-local-quota`。文中的行号以该提交为准。

## A1 本地文件读取

- **位置**：环境中设置了 `CLAUDE_CONFIG_DIR` 时为 `$CLAUDE_CONFIG_DIR/.claude.json`，否则为 `~/.claude.json`。`CLAUDE_CONFIG_DIR` 分支在开放门禁 G2 证实之前不启用：设置了该变量时，本地来源视为不可用，按 A10 降级。读取以当前进程实际的环境为准，不另设配置项。
- **上限**：文件大于 8 MiB 时不读取，视为本地来源不可用（实测文件约 186 KB）。
- **解码**：用流式 JSON 解码器只取顶层的 `oauthAccount` 与 `cachedUsageUtilization` 两个对象，其余键直接跳过，不进入业务对象，也不写日志。`utilization` 下只读 `five_hour`、`seven_day`、`limits[]`，其余键（包括混淆命名的键）忽略。`five_hour` 与 `seven_day` 的百分比取 `utilization`，`limits[]` 各项取 `percent`；两者实测为整数，带小数的数字同样接受，不因此作废缓存。
- **单个窗口可缺**：`five_hour`、`seven_day` 或 `limits[]` 任一缺失或为 null，只表示这次缓存没有该窗口，不是结构失败。
- **结构失败**：文件不存在、不可读、超出上限、JSON 无法解析，或 `oauthAccount` 与 `cachedUsageUtilization` 两段都不存在。结构失败记为本地来源不可用（A10）。
- **跳过重复解码**：每个进程保存上次的 `(size, mtime)` 与解析结果，两者都未变时复用结果。`claude -p /usage` 运行之后总是重新解码。`size` 与 `mtime` 只用于跳过解码，从不作为观测时间。
- **缓存有效性**：`cachedUsageUtilization.accountUuid` 与 `oauthAccount.accountUuid` 一致时缓存有效；否则整份缓存作废，`oauthAccount` 仍可用于身份。
- **契约样本**：新增 `internal/quota/testdata/claude-config-2.1.332.sample.json`（合成值，只含两段的结构）与 provenance 文件，沿用现有 `claude-auth-status-2.1.325` 样本的做法。新版本 Claude Code 的结构变化通过新增样本跟踪。

## A2 身份

- **比较值**：沿用 `deriveClaudeComparison(key, "claude.ai", email, "org:"+org)`（`internal/quota/identity_secret.go:28`），输入改为 `oauthAccount.emailAddress` 与 `oauthAccount.organizationUuid`。实测它们与 `auth status` 的 `email`、`orgId` 相同，因此已存的基线比较值保持有效，升级后不触发重新确认。
- **身份观测**：每次成功的本地读取都是一次身份观测，写入 `quota_identities` 的现有字段（脱敏邮箱、组织类型与名称、套餐来源、基线比较值），观测时间为读取时刻。`auth status` 的定时观测停止。
- **身份来源**：`quota_identities` 新增 `identity_source TEXT NOT NULL DEFAULT ''`。本地读取写入 `claude_local_config`；`auth status` 兜底写入 `claude_auth_status`；空字符串表示迁移前的行，Claude 按 `claude_auth_status`、Codex 按 `codex_account_read` 解释。桌面投影（`internal/desktop/subscription_identity.go:70`）改为按该列选择 `identity.source` 与套餐投影规则，不再按客户端写死。
- **新鲜度**：沿用现有规则，身份观测在两倍 `quota.interval` 内为 `current`（`subscription_identity.go:96`）。桌面每 30 秒读一次本地文件，活跃时身份始终为当前。
- **兜底**：`oauthAccount` 缺失或比较值无法派生时，运行一次 `claude auth status --json`，仍按现有 `classifyClaudeIdentity` 分类已退出、API key 与解析失败，沿用现有失败退避。开放门禁 G4 通过后，这条路径整体删除。
- **身份变化**：比较值与已确认的基线不同，即为身份变化，沿用现有 `context_changed` 失效流程（`identity_transition.go`）。
- **隐私**：原始邮箱、姓名、`accountUuid`、`organizationUuid` 只在内存中用于派生与脱敏，不落盘，不写日志。门禁实验与 `testdata` 只用合成或脱敏的标识。

## A3 套餐

新增套餐来源 `claude_local_config`（`internal/quota/plan_display.go`），字段为 `organizationType` 与 `organizationRateLimitTier`，两者都经现有的安全令牌检查。

**持久化**：`quota_identities.plan_sources_json` 现为三元位置数组（`identity_snapshot.go:85`）。本地来源改写为带版本的对象 `{"v":2,"source":"claude_local_config","fields":[{"field":"organizationType","value":…},{"field":"organizationRateLimitTier","value":…}]}`。读取时，数组按现有格式解释，对象按字段名解释。

**投影**：

| 输入 | `state` | `name` | `short_name` | `raw[]` |
| --- | --- | --- | --- | --- |
| `claude_max` + `default_claude_max_5x` | `known`，`basis` 为 `mapping` | `Claude Max 5x` | `Max 5x` | 两个字段 |
| 两个其他安全值 | `raw_only`，`basis` 为 `raw` | 第一个原值 | 第一个原值 | 两个字段 |
| 只有一个安全值 | `raw_only`，`basis` 为 `raw` | 该值 | 该值 | 一个字段 |
| 两个都为空 | `missing`，原因 `not_reported` | 无 | 无 | 空 |
| 任一值不安全 | `missing`，原因 `unsafe_value` | 无 | 无 | 空 |

这两个字段描述不同的维度，所以不套用 `claude_auth_status` 来源的「两字段不等即冲突」规则。走 `auth status` 兜底时，沿用其现有投影。

**原生呈现**（`MenuBarPanelViews.swift` 的套餐呈现）：来源为 `claude_local_config` 且为 `raw_only`、`raw[]` 有两个值时，可见行显示两个原值，以 ` · ` 连接；悬停提示与无障碍名称为 `<name>（原值 <a> · <b>）` / `<name> (raw values <a> · <b>)`。其他情形沿用现有呈现。这与菜单栏 L4 一致。

**套餐的位置**：线格式不变，额度侧 `plan_display` 对 Claude 仍为 null。菜单栏与 Widget 在额度侧没有套餐、且 `identity.quota_association` 为 `confirmed`、客户端投影至少有一个窗口、身份为当前、身份侧套餐为单个可显示值时，把身份侧套餐放到与 Codex 相同的位置；规则以 [菜单栏 UX](ux/menubar.md) 为准。额度侧为 `conflict` 时视为额度侧有套餐，不回落；`missing` 且原因为 `unsafe_value` 时同样不回落，其提示保留；其余 `missing` 视为没有套餐。App Group 的存储身份增加可选的 `plan_display`（只含状态与短名，只在上述条件成立、客户端适用且读取未关闭时写入；存储不带原因与原值，额度侧 `unsafe_value` 与身份侧两个原值只在写入时排除；读取存储文件时复核存储字段能判断的其余资格条件，不判断到期，到期由发布时刻的复核与 Widget 的条目时间处理），旧 Widget 忽略；生产者线格式不变。写入 App Group 时按发布时刻复核 `current_until`：已到期的身份套餐不写入，延迟发布与保留快照的重发同样复核；Widget 时间线为每个已知到期时刻保留条目，不论早于、等于还是晚于下次刷新请求。`current_until` 随每次本地读取前移；只前移不触发 Widget 重载（桌面刷新架构 A6），但发布器按客户端记录最近一次额度重载请求所带的、Widget 会显示的登录或套餐的到期时刻（提交成功后发出请求时记录）：新值未到期且更晚，而记录的时刻已经到期，或距到期不超过 90 秒与请求时剩余时长三分之一中的较小者时，重载一次；某客户端没有记录（如重启后）而新值未到期时同样重载一次。这样已交付的时间线不提前隐藏登录与套餐。

## A4 窗口与来源

窗口继续存放在 `quota_windows_v2`（`internal/store/migrations.go:363`），每行已有 `source`、`observed_at`、`label`、`vendor_order`。

- **新来源**：内部值 `claude_local_cache`，线上名称也是 `claude_local_cache`，加入 `sourceText`（`internal/desktop/subscription.go:384`）与 Swift 的来源解码（A13）。
- **窗口键**：`five_hour` 与 `seven_day` 不变。按模型窗口来自 `limits[]` 中 `kind` 为 `weekly_scoped` 且带非空 `scope.model.display_name` 的项，以及 `/usage` 文字中的 `Current week (<model>)` 行。键为 `seven_day_model:<slug>`。
- **slug 规则**：先转小写；把每一段连续的非 `[a-z0-9]` 字符替换为一个 `-`；去掉首尾的 `-`。例：`Fable` → `fable`，`Opus 5.5 (1M context)` → `opus-5-5-1m-context`。slug 为空的项不生成窗口。两个项得出相同 slug 时，只保留 `limits[]` 中先出现的一个。
- **窗口长度**：`ClaudeWindowMinutes`（`internal/quota/model.go:93`）对 `seven_day_model:*` 返回 10080。`label` 为显示名。`vendor_order` 依次为 0、1，按模型窗口从 2 起按出现顺序编号。
- **观测时间**：文件窗口用 `fetchedAtMs`；StatusLine 用捕获时间；`/usage` 文字用执行时间。
- **合并**：沿用 `Accept`（`internal/quota/state.go:50`）：观测时间更新的值胜出；同一时间时只有 StatusLine 能取代其他来源。因此同一 `fetchedAtMs` 被重复读到时不会改写，也不会覆盖上一值或触发重置提示，满足需求第 9 条的普通观测去重。
- **修剪**：按来源限定可修剪的键，取代现有的无条件 `pruneWindows`。本地文件写入、`CommitClaudeUsage`（`identity_reconfirmation.go:26` 起）与采样写入（`sample.go:514`）都按此规则：
  - `claude_local_cache`：只在本次缓存带有 `limits[]` 时，修剪本次 `limits[]` 中没有的 `seven_day_model:*` 键，且已存窗口的观测时间不晚于本次的 `fetchedAtMs`。从不修剪 `five_hour` 与 `seven_day`，因此缓存缺少这两个窗口时，已存的 StatusLine 窗口保留（菜单栏 L2、Widget W2、CLI C2 的情形）。
  - `claude_prose`：只在文字解析成功时，修剪文字中没有的 `seven_day_model:*` 键，且已存窗口的观测时间不晚于本次执行时间。从不修剪 `five_hour` 与 `seven_day`。
  - `claude_status_line`：从不修剪。
  - Codex：不变，沿用现有修剪。
- **每窗证据**：`quota_windows_v2` 新增 `account_evidence INTEGER NOT NULL DEFAULT 0`，`writeQuotaWindow` 冲突更新时一并替换该列。取值：
  - 文件窗口：缓存有效，且本次读取的比较值与密钥标识等于 `quota_identities` 中 Claude 行当前代次的订阅基线（`baseline_kind = 'subscription'`、`baseline_correlation`、`baseline_key_id`）时为 1。这一条不看捕获门禁处于 `open_initial`、`open` 还是 `blocked`，也不看 `confirmed_generation`。尚无订阅基线（`baseline_kind` 为空）时为 0。
  - `/usage` 之后重读文件写入的窗口：同样的条件，否则为 0（防止 25 秒运行期间换号造成串号）；
  - `/usage` 文字窗口：0；
  - StatusLine 窗口：按 A6。

## A5 本地写入的状态转移

**职责划分**：身份的持久化、与基线的比较，以及 `context_changed`、`identity_key_reset` 等失效，仍由现有的 `QuotaDeliveryGuard.applyClaudeIdentity` 与 `Store.ApplyClaudeIdentity`（`quota_delivery_guard.go:106`、`identity_transition.go:85`）负责：它们在投递守卫锁内推进 `quota-delivery.epoch`，再提交代次加一与 `invalidateClaude`。本地读取得到的身份观测作为这条路径的输入，取代原先 `auth status` 的定时观测。窗口由新的 `CommitClaudeLocal` 写入。

**一个刷新周期内的顺序**：守卫对账 → `ApplyClaudeIdentity`（本地读取的身份）→ 被动的 `CommitClaudeLocal` → 按需运行 `/usage`。`/usage` 返回后立即重读文件，按 A8 分三路之一：

- `/usage` 成功且 `fetchedAtMs` 前进：成功提交的 `CommitClaudeLocal`；
- `/usage` 成功但 `fetchedAtMs` 未前进：解析文字，成功则 `CommitClaudeUsage`，解析失败则 `CommitClaudeUsageFailure`；
- `/usage` 失败：`CommitClaudeUsageFailure`。

身份已在第二步写入新基线，因此新账号的有效窗口在同一周期就能确认，不必等到下一周期。

**周期序号**：同一周期内的后续写入必须能够通过检查。`CommitClaudeLocal`、`CommitClaudeUsage` 与 `CommitClaudeUsageFailure` 的检查由「`cycle.seq` 不大于已存序号即放弃」改为「`cycle.seq` 小于已存序号才放弃」，即只拒绝更早的周期，同一周期内的写入按调用顺序生效。跨进程的周期由 `AcquireQuotaRefreshLock`（`cmd/agentdeck/quota.go:441`）互斥，所以同一序号不会被两个进程同时使用。

**`CommitClaudeLocal(cycle, expected generation, windows, mode)`**，`mode` 为 `passive` 或 `usage_success`。`passive` 用于 `/usage` 之前的读取与 `--local-only`；`usage_success` 用于 `/usage` 成功且重读到前进的 `fetchedAtMs`。在同一事务内：

1. **前提**：`windows` 非空；`expected` 等于当前代次；通过上面的周期序号检查。任一不满足即放弃写入，不改变任何状态。没有窗口时（例如换号后缓存作废）不调用它，因此不会提前清除失效。
2. **窗口**：按 A4 写入窗口与证据，按 A4 的规则修剪。
3. **信封**：对 `quota_envelopes_v2` 的 Claude 行执行插入或更新（行不存在时插入），设置 `source = claude_local_cache`、`observed_at`（本次窗口中最大的观测时间，即 `fetchedAtMs`）、`applicable` 与 `cycle_seq`。
   - `passive`：保留 `failure`、`failure_detail`、`failure_at`、`failure_observed_at` 与 `backoff_until`。不调用会清空这些列的 `putEnvelope`（`store.go:458`）。
   - `usage_success`：这是一次成功的 `/usage`，与 `putEnvelope` 在成功时的语义相同，清空上述五列，结束连续失败的计数（`nextBackoff`，`scheduler.go:313`）；同时按 A8 更新 `usage_attempted_at`、`usage_unchanged_runs` 与 `usage_interval_seconds`。
4. **确认**：与 `CommitClaudeUsage` 的确认逻辑相同：捕获门禁为 `blocked`、身份在本周期成功写入且与基线一致时，设 `confirmed_generation = expected` 并清空 `invalidated_at` 与 `invalidated_reason`；之后照现有流程调用 `PublishClaudeCaptureGate` 重开捕获门禁（`identity_reconfirmation.go:111`）。

**换号时的调度状态**：`invalidateClaude`（`identity_transition.go:182`）在重置失败与退避列时，一并把 A8 的三个调度列重置为默认值，新账号不会继承旧账号加倍后的间隔与补探节流。

**失败取代**：`/usage` 失败之后，观测时间更晚的有效窗口取代失败的显示。桌面投影（`subscription.go:244`）与提醒评估（`alerts.go:203`）中重复的判断一起改为：取代来源从只有 `claude_status_line` 扩展为 `claude_status_line` 与 `claude_local_cache`。

## A6 归属

`quota.AttributionConfirmed(client)`（`internal/quota/model.go:66`）目前对 Claude 恒为 false，改为由桌面投影计算：

- **Codex**：不变。
- **Claude 的 `attribution_confirmed`**：以下四项同时成立时为 true：身份 `state` 为 `identified`；`freshness` 为 `current`；投影中至少有一个窗口；投影中的每个窗口 `account_evidence` 都为 1。
- **Claude 的 `identity.quota_association`**：身份为 `identified` 时，上述条件成立为 `confirmed`，否则为 `unconfirmed`；身份不是 `identified` 或为 null 时为 null，与 Codex 现有的取值方式一致（`subscription_identity.go:106`）。
- **判定层级**：在客户端投影上按全部窗口计算一次，菜单栏、Widget 与 CLI 消费同一个值，不按尺寸或截断后的行重新判定。
- **卡头**：来源与观测时间取投影中观测时间最新的窗口，与现行规则一致。

## A7 StatusLine 捕获的账号证据

`quota capture`（`cmd/agentdeck/quota_capture.go`）在 `ChainStatusLine` 完成之后：

- **门禁**：只有在 `settings.ProbeEnabled && settings.StatusLineConsent`（`quota_capture.go:88`）成立时才读取本地文件，否则行为与现在相同。
- **读取**：按 A1 的位置与上限，在本进程环境中读取本会话的 `.claude.json`，只解码 `oauthAccount`。
- **密钥**：只读加载身份密钥，密钥不存在时不创建（不调用 `identity_secret.go:63` 的创建路径），视为取不到比较值。
- **比对**：在 `RecordStatusLineCapture`（`identity_reconfirmation.go:128`）的事务内，读取 `quota_identities` 中 Claude 行的 `baseline_kind`、`baseline_correlation`、`baseline_key_id`，与捕获时的比较值和密钥标识比对：
  - 基线为订阅、密钥标识相同、比较值相同：合并，`account_evidence` 为 1；
  - 比较值或密钥标识不同：属于别的账号或旧密钥，丢弃；
  - 取不到比较值（文件不可读、`oauthAccount` 缺失、密钥不存在），或尚无订阅基线（`baseline_kind` 为空）：照常合并，`account_evidence` 为 0，不丢弃。比较前先检查基线是否存在，所以没有基线时不会因「不一致」而丢弃。
  - 与 A4 一样，证据只看订阅基线与密钥标识，不看捕获门禁处于 `open_initial`、`open` 还是 `blocked`；门禁本身仍按 D2 决定捕获能否写入。
- **捕获门禁**：沿用订阅账号与套餐辨识的 D2，按启动标识与单调时钟判断捕获是否在门禁开放之后，不按挂钟排序。
- **竞态边界**：读取紧接在状态栏转发之后，窗口期为一次转发的耗时。比较值不等于当前身份的捕获一律丢弃；身份变化之前的捕获按 D2 丢弃。剩下的误归属只可能出现在「另一终端在这几十毫秒内切换账号，且切换后的账号随即成为已确认身份」的情形，作为已知边界记录。

## A8 刷新调度

- **节拍**：桌面端现有的 30 秒定时检查（`DesktopRefreshPeriodicDriver.evaluatorInterval`）每次都调用 `agentdeck desktop quota-refresh`，该命令先读本地文件（A1、A5），再按下面的规则决定是否运行 `/usage`。
- **文件事件**：额度读取开关打开时，桌面端用 FSEvents 监听 `.claude.json` 所在目录，随开关启停。FSEvents 是递归的，该目录通常是用户主目录，因此每个事件只做字符串比较，不逐个做文件系统查询；只处理路径恰为该文件的事件，防抖 1 秒后调用 `agentdeck desktop quota-refresh --local-only`。`--local-only` 只读本地文件并按 A5 写入，不运行 `/usage`、`auth status` 或任何 Codex 探测，与需求第 2 条「只触发本地读取」一致；与 `--manual` 同时给出时为输入错误。
- **单飞**：跨进程由 `AcquireQuotaRefreshLock`（`cmd/agentdeck/quota.go:441`）互斥，应用内由 `DesktopRefreshCoordinator` 的 `activeQuotaOperation`（`EmbeddedHelperRunner.swift:2873`）协调；进程内的 `quotaProbeInFlight` 只防止同一进程重复探测。`DesktopRefreshCoordinator` 现在会让新请求直接等待并复用正在进行的操作（`EmbeddedHelperRunner.swift:3119`）。本主题改为：正在进行的是 `--local-only` 时，定时的完整刷新或手动刷新不复用它的结果，而是在它结束后再运行一次；正在进行的是完整刷新时，新的 `--local-only` 请求复用其结果即可。
- **后台 `/usage` 到期**：同时满足四项：
  - 读取开关、客户端选择、官方服务商门禁都允许；
  - 身份已确认；
  - 不在失败退避期；
  - 下列情况之一成立：缓存缺失或作废，且距上次 `/usage` 尝试（无论成败）不少于有效间隔；缓存年龄（`now - fetchedAtMs`）超过有效间隔，且距上次尝试同样不少于有效间隔；某个窗口已过 `resets_at`，且距上次尝试不少于 2 分钟，并满足下列之一：该 `resets_at` 晚于上次尝试，或当前时刻距该 `resets_at` 不超过 15 分钟（`alertInstanceTolerance`）。因此每次重置后的补探有上限，长期得不到更新的过期窗口回到有效间隔，不会每 2 分钟运行一次。从未尝试过（`usage_attempted_at` 为空，包括换号后被清空），或上次尝试的时刻晚于当前时刻（时钟回拨）时，距上次尝试的条件视为满足。这样缓存不前进时（例如 `/usage` 只给出文字结果），`/usage` 仍按有效间隔运行，而不是每个节拍运行一次。
- **有效间隔**：起始为 `quota.interval`。每次 `/usage` 之后比较窗口集合、各窗口用量与 `resets_at`，忽略观测时间本身的前进；两个 `resets_at` 相差不超过 15 分钟（`alertInstanceTolerance`）时视为同一次重置，来源之间的精度差与供应方的秒级漂移不算变化；连续两次都没有变化时，有效间隔翻倍，上限 60 分钟。文件或 StatusLine 带来实质变化，或跨过重置时间时，恢复为 `quota.interval`。
- **状态**：`quota_envelopes_v2` 新增 `usage_attempted_at TEXT NOT NULL DEFAULT ''`、`usage_unchanged_runs INTEGER NOT NULL DEFAULT 0`、`usage_interval_seconds INTEGER NOT NULL DEFAULT 0`（0 表示等于 `quota.interval`）。
- **手动刷新**：绕过间隔与退避，仍受门禁与单飞约束。
- **执行**：`claude -p /usage` 超时从 10 秒提高到 25 秒（`DefaultClaudeProseTimeout`）。返回后立即重读文件：`/usage` 成功且 `fetchedAtMs` 前进（与运行前的读取相比；运行前没有可用的读取时，要求不早于本次尝试开始的时刻），按 A5 以 `usage_success` 提交文件窗口；否则解析文字，按 A5 的三路分支提交。文字解析器在现有两行之外，接受任意 `Current week (<model>): …` 行，生成 A4 规则的按模型窗口；前两行之一缺失仍为 `parse_failed`。无法匹配的按模型行跳过，不影响前两行的结果；该行能得出窗口键时，不据此修剪对应的已存窗口；取模型名不依赖行内的冒号。
- **失败**：`/usage` 失败进入现有退避，文件读取与 StatusLine 照常进行；取代规则见 A5。
- **预算**：Claude 串行最坏路径为：本地读取 0.5 秒 + `auth status` 兜底 4 秒 + `/usage` 25 秒 + 两次进程退出 1 秒 + 守卫 1 秒 + 重读 0.5 秒 + 三次写入 6 秒，共 38 秒。两条最坏路径互斥：走 `auth status` 兜底时（`oauthAccount` 缺失，缓存不可用，没有被动的本地提交）为三次写入，合计 38 秒；走本地身份时不运行 `auth status`、省去 4.5 秒，但多一次被动的本地提交（2 秒），为四次写入，合计 35.5 秒。预算按较长的 38 秒推导。加上准备 3.1 秒与报告 2.5 秒为 43.6 秒，再留出锁等待：Go 的 `RefreshTimeout` 由 37 秒改为 50 秒，Swift 的 `quotaRefreshTimeout` 由 40 秒改为 55 秒。`refreshProbes`、`RefreshLockDeadline` 与 `usageBudget`（`refresh_schedule.go:283`，须计入 0.5 秒重读）按同一组保留量重新推导。

## A9 CLI 内存投影

`agentdeck quota` 打开现有核心库（只读），在门禁允许时按 A1 读取本地文件，在内存中与已存状态合并后，用同一份投影渲染文本与 JSON。它不运行 `claude`，不写库，也不创建身份密钥。判定顺序与窗口结果按 [CLI UX 第 4 节](ux/cli.md) 的六条规则。

**合并**：规则 6 按 A4 的修剪条件在内存中修剪，使结果与同一文件、同一库运行一次刷新后的结果一致；同账号且文件提供了窗口与证据时，按 A5 第 4 步的条件清除 `quota_context`。规则 5 丢弃已存的失败信封与失效对象，`quota_context` 为 null；规则 4 保留已存的失败信封与原因，不改写为 `never_probed`，但照 A5 的失败取代规则，观测时间晚于该失败的有效窗口取代其显示。已存状态为失效而文件已识别账号、且无法确认为同一账号时，不论有无密钥都按规则 5。窗口按 `(vendor_order, window_key)` 排序，`tightest` 的并列与一次刷新后相同。`oauthAccount` 的邮箱或组织为空时按规则 3。

**身份**：规则 4、5、6 用刚读到的文件在内存中构造 `identity`：`state` 为 `identified`，`freshness` 为 `current`，`observed_at` 为读取时刻，`current_until` 为读取时刻加两倍 `quota.interval`，`source` 为 `claude_local_config`；脱敏邮箱、组织与套餐按 A2、A3 生成。规则 2、3 沿用已存身份。归属按 A6 计算。

**无窗口时的取值**：

| 情形 | `failure` | `quota_context` | `reset_allowance_reason` | `plan_reason` |
| --- | --- | --- | --- | --- |
| 从未有过观测 | `never_probed` | null | `never_probed` | `not_reported` |
| 读取开关关闭等门禁 | 不变，沿用现有取值（如 `probe_disabled`） | null | 不变 | 不变 |
| `/usage` 探测失败或解析失败、无保留窗口 | 不变（`probe_failed` 或 `parse_failed`） | null | 不变 | 不变 |
| 已失效（`context_changed`、`signed_out`、`non_subscription`、`identity_key_reset`） | null | 失效对象 | `not_reported` | `not_reported` |
| 换号且缓存滞后（CLI 规则 5、缓存作废） | null | null | `not_reported` | `not_reported` |

已失效与换号两种情形中，`source`、`observed_at`、`tightest_window_key` 都为 null，`windows` 为 `[]`。CLI 文本的现行折叠条件（`cmd/agentdeck/quota.go:110`：有 `failure` 且没有窗口时只输出一行）在这两种情形下不触发，所以输出头行与归属句。

**重置次数的显示**（用户 2026-11-28 决定）：没有次数时 CLI 文本与菜单栏都不显示这一行，也不显示原因：菜单栏需要 `remaining`，CLI 文本需要 `remaining` 或 `total` 至少一个，`reset_allowance` 为 null 属于没有；两端同一规则。线格式的 `reset_allowance_reason` 照旧输出。Claude 的重置次数只在官方用量接口实时返回，`~/.claude.json` 不含次数与到期时间，按约束不读取凭证、不调用该接口，因此 Claude 恒为 null。

## A10 降级

本地来源不可用（A1 结构失败，或 `CLAUDE_CONFIG_DIR` 未经证实）时，Claude 回到 v0.7.5 的路径：

- 后台 `/usage` 按原规则运行：`quota.interval` 到期即运行，不看缓存年龄；
- StatusLine 照常，取不到比较值时不带证据；
- 身份由 `auth status` 提供，并恢复其定时观测。

已存的窗口保留各自的证据，后来的文字或无比较值的 StatusLine 窗口不带证据，归属按 A6 计算。本地来源失败不新增卡片状态，也不改变 CLI 的退出码。

## A11 显式采样

`agentdeck quota sample start|finish` 的 Claude 端点改为：运行 `/usage`，再按 A1 重读文件。

- **端点来源**：`fetchedAtMs` 前进且缓存有效时，端点取文件的结构化窗口，`ValuationEndpoint.Source`（`internal/quota/valuation.go:70`）为 `claude_local_cache`；否则按现有文字路径，`Source` 为 `claude_prose`。
- **端点摘要**：Claude 文件端点的 `AccountDigest` 为本次身份比较值的十六进制形式，连同密钥标识一起存入 `sampleEndpoint`；它与 `writeQuotaWindow` 中 Claude 恒为空的 `AccountID`（`store.go:115`）分开，不再从 `probe.envelope.AccountID` 派生（`sample.go:406`）。文字端点的 `AccountDigest` 为空。身份密钥重置时，沿用现有 `identity_key_reset` 失效流程作废样本。
- **观测时间**：采样写入的滚动窗口使用 `fetchedAtMs`，不再统一改写为 `probe.started`（`sample.go:498`）；修剪按 A4。
- **来源不同**：`Sampler.publish`（`sample.go:415`）目前把开始与结束端点来源不同当作换号，删除样本并返回 `SampleAccountChanged`。对 Claude，这一判断改为：只有两端都带摘要且摘要不同时才是换号；仅来源不同时保留样本，由 `EvaluateValuation` 按跨来源缺口返回 `window_unverified`（`valuation.go:352`）。Codex 不变。
- **估值组合**（`valuation.go`）：
  - 两端都是 `claude_local_cache` 且摘要相同：不加 `account_unverified`，并像 Codex 一样添加 `session_uses_sampled_account`（扩展 `valuation.go:405` 的 Codex 条件）；
  - 两端都是结构化数据但摘要不同：`account_changed`（扩展 `valuation.go:363` 的 Codex 条件）；
  - 两端都是 `claude_prose`：不变，仍为 `account_unverified`；
  - 一端结构化、一端文字：`window_unverified`；
  - 任一 `claude_local_cache` 端点摘要为空：按 `account_unverified` 处理，不当作已验证。
- **精度**：`claude_local_cache` 端点与 `claude_prose` 相同，`PrecisionPP` 为空（`sample.go:493`），给出点估计并带 `reported_precision_unknown`（`valuation_amount.go:148`、`valuation.go:409`）。
- **端点观测时间**：`claude_local_cache` 端点的观测时间是 `fetchedAtMs`，随端点一并持久化；计价区间以两端的观测时间为界，端点读取之后发生的调用不计入。观测时间不能界定区间时按 `window_unverified`，缺少观测时间的 `claude_local_cache` 端点同样如此。端点是否在窗口内、窗口的起止按 `resets_at` 的原始精度判断，不截断到整秒；15 分钟容差只用于判断两端是否为同一次重置。重置检查以端点的观测时间为界，结束读取之后观测到的重置不影响估值。已知边界：每个窗口只保存最近一次观测到的重置，若两端读取之间先发生一次重置、结束读取之后又观测到一次，后者覆盖前者，检查看不到前一次；真实重置会改变 `resets_at`，仍由计划重置比较发现，只有 `resets_at` 变化不超过 15 分钟的重置可能漏掉。
- **重置检查的毫秒边界**：`fetchedAtMs` 只有毫秒精度。重置时刻与结束端点的观测时间落在同一毫秒、先后无法确定时，按区间内的重置处理，阻止估值与差值；重置时刻晚于该毫秒末尾才忽略。开始端点同理按其毫秒的起点计入。
- **修剪前的重置证据**：进行中的样本里有某个按模型窗口时，修剪该窗口不得丢掉样本区间内已观测到的重置。结束时同键重现、`resets_at` 未变，也按发生过重置处理，不给出差值。不改 schema；没有进行中样本时修剪不变。保留的是任何来源已记录的重置；修剪后以更低读数重现、却没有被记录为重置的下降不在此列，因为修剪前的读数已不存在，差值照现有条件显示。
- **采样不混合账号**：采样写普通缓存（滚动窗口、信封、修剪、间隔、失败与失效状态、提醒）之前，用 `/usage` 之后重读文件得到的登录账号判断；文件与文字端点用同一规则，账号只在内存比较，文字端点仍不保存摘要、证据仍为 0：
  - 文件端点：认得出账号，且存在订阅基线并与之一致：照常写入（文件缓存自带账号，A1 已要求与 `oauthAccount` 一致）；
  - 文字端点：文字不带账号，因此 `/usage` 之前与之后两次读文件都认得出账号、两次相同、且与订阅基线一致，才照常写入；两次不同，或两次的认定情形不同，只保存端点；
  - 本地来源可用但比较值无法派生（邮箱或组织为空或无效、身份密钥缺失或不可读）：无法与基线比对，两种端点都只保存端点，普通缓存不写；
  - 认得出账号，但没有基线或与基线不一致：普通缓存一项都不写，留给下次刷新建立或转换身份；端点照常保存，不带普通缓存中旧账号的重置；
  - 本地来源不可用（按 A10 降级：文件缺失、不可读、超限、无法解析、设置了 `CLAUDE_CONFIG_DIR`，或没有 `oauthAccount`；此时没有文件端点，文字端点要求前后两次都如此）：沿用 v0.7.5 的行为照常写入，可能的混合是既有边界。
  采样从不为了区分账号而删除普通缓存的行或提醒，也不用已存样本的摘要推断普通缓存属于谁。普通刷新不受影响。已知边界：同一次 `/usage` 期间切走又切回同一账号（前后两次读文件相同）无法识别；「修剪前的重置证据」按窗口键保留，不区分账号；另一账号的样本进行中时，普通刷新修剪同名窗口可能把重置带进该样本，只会使估值与差值不给出，不会给出错误数值。
- **覆盖标签**：覆盖率与计价用同一排序判断；与开始或结束读取无法排序的 Claude 缓存调用算作区间之外，标签为 `portion`，不报 `full`。文字端点与 Codex 不变。
- **缺少观测时间的端点**：除拒绝估值外，所有输出（文本与 JSON）也不得把探测完成时间当作读数时间展示；读数时间缺失就留空或写缺失。探测时刻作为采样操作时间时照旧。
- **密钥重置**：已有身份基线时，密钥轮换沿用现有的 `identity_key_reset` 失效流程，清空全部 Claude 样本，不区分来源与密钥。首次写入身份基线之前没有这条流程，因此在写入首个基线时按已存样本的密钥标识作废两个槽位里旧密钥的结构化样本，没有密钥标识的旧文字样本保留；此后的普通同基线刷新不执行这一清理。
- **修剪的独立性**：按模型窗口的修剪在同一事务内按每个键的观测时间独立判断，不因信封更新被拒绝而跳过；共享窗口与较新的行保留。
- **重置时刻**：两端都是 `claude_local_cache` 时，`resets_at` 相差不超过 15 分钟（`alertInstanceTolerance`）视为同一次重置，不产生 `reset_detected`；供应方的秒级漂移与精度差因此不丢失估值。其他来源组合不变。
- **来源校验**：`validMeasurementSource`（`valuation.go:418`）对 Claude 接受 `claude_local_cache`。
- **按模型窗口**：共享窗口（`five_hour`、`seven_day`）沿用 Pool `claude`，估值不变。`session_quota.go:96` 把所有 Claude 调用归入 Pool `claude`，现有的 `windowUsage`（`valuation_amount.go:28`）对其他 Pool 会跳过全部调用而得到 `no_reliable_delta`，不能表达「池未解析」。因此：
  - 按模型窗口的 `SampleWindow.Pool` 与 `WindowValuation.Pool` 为非空的 `claude:<slug>`，与共享窗口的 `claude` 不同。这样 `valuation.go:357` 的配对检查（两端 Pool 非空且相同）可以通过，`windowUsage` 也不会把归入 `claude` 的调用算进这个窗口。
  - `EvaluateValuation` 新增一个显式分支：对 Claude 的 `seven_day_model:*` 窗口返回 `pool_unresolved`、不计算金额。该分支放在 `valuation.go:380`，与现有 `usage.poolUnresolved` 的判断并列：位于配对与有效性检查（`measurement_missing`、`measurement_in_progress`、`window_missing`、`window_unverified`）之后，也在现有 `ObservedDeltaPP` 的填写条件（未换号、账号不缺失、未重置）之后，所以 `ObservedDeltaPP` 照现有条件填写。本主题不为按模型窗口提供估值，也不改变共享窗口的估值。
- **旧样本**：来源为文字、摘要为空，按文字端点处理，不补造。

## A12 schema 与连带修改

核心 schema 由 38 升为 39。迁移只增加列，全部有默认值，不改写已有数据：`quota_windows_v2.account_evidence`、`quota_envelopes_v2` 的三个调度列、`quota_identities.identity_source`。

- **版本上限**：Go 与 Swift 的核心版本上限都改为 39。
- **服务端兼容矩阵**（`internal/desktop/serving_schema.go` 与 Swift 镜像）：`(37, 39)` 与 `(38, 39)` 为兼容，保留为过期并实时重投影订阅，与现行 `(37, 38)` 相同；36 及以下到 39 为不兼容，强制重建；未来版本拒绝。
- **夹具与金标**：v1 桌面夹具、`gui-json-contract.json`、快照性能夹具，由各自的生产者重新生成。
- **测试与校验目标**：
  - Go：schema 12、34、36 的升级测试；`internal/store/quota_sample_migration_test.go`、`internal/store/pricing_facts_test.go`；`internal/backup/backup_test.go` 中模拟旧 schema 的 `TestRestoreQuotaIdentityCompactsExternalEmptyTable`（须同时去掉 39 的列）；schema-ahead 拒绝测试。
  - Swift：`desktop/fixtures/v1/verify.swift`、`apps/macos/AgentDeckVerification/main.swift`、`DesktopWireTests.swift`、`DesktopRefreshCoordinatorTests.swift` 中的版本断言。
- **备份**：可移植备份导出（`preparePortableCore`，`internal/backup/backup.go:247`）保留 v2 额度行、只按列清理，因此须把新列加入清理：`account_evidence = 0`；三个调度列置为默认值；`identity_source = ''`。`validatePortableQuotaCore` 断言这些列在导出中为默认值。恢复（`backup.go:894`）已删除全部 v2 额度行，新列随之清空；补一条断言。

## A13 wire 与兼容

| 字段 | 变化 |
| --- | --- |
| `source`、`windows[].source` | 新增 `claude_local_cache` |
| `windows[].key` | 新增 `seven_day_model:<slug>` |
| `attribution_confirmed` | Claude 可为 true |
| `identity.quota_association` | Claude 为三态 |
| `identity.source`、`identity.plan_display.source` | 新增 `claude_local_config` |
| `failure`、`reset_allowance_reason` | 无窗口时按 A9 的表 |

两条发布路径要分开看：

- **serving 缓存**（`serving-v2.json`）：带核心 schema 版本，按 A12 的兼容矩阵保留或重建。
- **App Group 快照**（`desktop-snapshot-v1.json`）：只带 `schema_version: 1`（`WidgetSnapshot.swift:205`），不带核心 schema 版本，不会因 schema 升级而重建。

**Swift 改动**：

- `DesktopQuotaSourceV1`（`DesktopWire.swift:2061`）现在是严格枚举，遇到未知取值会让整份快照解码失败（App Group 读取会报 `.unreadable(category: .decode)`，五种 Widget 都受影响）。本主题把它改为与 `DesktopPlanDisplayV1.Source` 相同的容忍解码，增加 `.unrecognized`，未知来源按无来源显示；同时增加 `claudeLocalCache`。
- `DesktopPlanDisplayV1.Source`（`DesktopWire.swift:1964`）增加 `claudeLocalConfig`。
- 放开三处只对 Codex 开放的限制，使 Claude 的 `quota_association` 写入和读出 App Group，并在界面上呈现：`AppGroupSnapshotBytes.swift:76`、`WidgetDomain.swift:336`、`MenuBarPanelViews.swift:2028`。
- Widget 的 `needsQuotaAttribution`（`WidgetViews.swift:568`）目前对 Claude 恒为真、不看 `attributionConfirmed`，改为同时检查 `!client.attributionConfirmed`，与菜单栏（`MenuBarPanelViews.swift:1596`）一致；否则 `attribution_confirmed` 为 true 时三个尺寸仍会显示 `账号未确认`。

**版本内与版本间**：桌面应用、内嵌 helper 与 Widget 随同一个包发布，正常升级时三者同时更新。升级前由旧应用写入、升级后由新 Widget 读取的 App Group 快照不含新取值，可以正常读出。v0.8.0 之前的 Widget 仍是严格枚举，读到 `claude_local_cache` 会以 `.unreadable(category: .decode)` 失败；这只会在包内组件版本不一致时出现。本主题引入的容忍解码无法改变已发布的旧二进制，只保证 v0.8.0 及以后的 Widget 不会因将来新增的来源值而整份失败。

**独立安装的 CLI**：新取值会出现在 `agentdeck --format json quota` 的输出中。`docs/specs/cli-manual.md` 目前没有关于未知取值的约定，本主题新增一条：JSON 消费者须容忍未知的来源值、窗口键与原因值。

## A14 契约修订

- **`docs/specs/cli-design.md`**：订阅额度一节增加「Claude 额度还可读取客户端本地配置文件中的非凭据缓存字段；不读取凭据，不调用账号接口」；`agentdeck quota` 的说明改为「只读已存状态与本地缓存文件，不探测，不写入」。
- **`docs/specs/cli-manual.md`**：新的来源值、窗口键、`quota_association` 的 Claude 取值、`agentdeck quota` 的本地读取，以及 A13 的未知取值约定。
- **订阅额度探测**、**订阅账号与套餐辨识**、**额度换算**三个既有专题的契约修订，按需求「新契约范围」一节在本主题的任务中落到 `docs/specs/`，不改写那些专题已有的文档。

## A15 界面数据需求的答复

| 需求 | 答复 |
| --- | --- |
| 两个归属字段（菜单栏、Widget、CLI） | A6；App Group 与原生的开放见 A13 |
| 每窗来源、观测时间与证据 | A4、A7 |
| 按模型窗口的键、显示名与跨度 | A4 |
| 本地缓存来源值与本地化名称 | A4、A13；名称 `Claude 本地缓存` / `Claude local cache` 加入现有本地化表，其余来源名按菜单栏 UX「统一卡片」规则 1 |
| 本地文件的套餐投影与两个原值 | A3 |
| Widget 的身份侧套餐与到期时刻 | A3「套餐的位置」：App Group 存储身份的可选 `plan_display` 与既有 `current_until` |
| 失效原因与新登录身份 | A2、A5（沿用 `context_changed`） |
| 卡头来源与时间、过期、失败被取代 | A5、A6 |
| 失效后重置次数的原因取值 | A9 的表 |
| Widget 每窗观测时间（页脚最旧窗口） | 窗口已带 `observed_at`；App Group 快照携带该字段 |
| CLI 内存投影的门禁、身份、合并与失败 | A9 |
| 换号且缓存滞后时的投影取值 | A9 的表 |

没有被拒绝的需求。

## A16 开放门禁与代码路径

| 门禁 | 影响的代码 | 未通过时 |
| --- | --- | --- |
| G1 无会话时的自动刷新 | A8 的到期规则 | 无改动；空闲刷新依赖 `/usage` |
| G2 `CLAUDE_CONFIG_DIR` | A1 的位置规则 | 保持该分支关闭 |
| G3 账号切换 | A1 的缓存有效性、A2、A5、A7 | 阻塞账号隔离验收 |
| G4 退出与 API key | A2 的兜底 | 保留 `auth status` 兜底 |
| G5 跨重置 | A8 的 2 分钟补探 | 保留补探 |
| G6 Fable 非零 | A4 的结构化按模型窗口 | 按模型窗口只取文字来源 |
| G7 Intel Mac 上的 `/usage` | A8 的预算 | 记为平台缺口，重新核算 |

门禁由操作者执行，结果记入对应任务的评审记录。
