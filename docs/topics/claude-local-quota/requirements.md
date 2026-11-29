---
status: active
created: 2026-11-27
---

# Claude 额度本地优先采集

本主题承接 Beads `ad-claude-local-quota`，是 v0.8.0 的第二个新增功能。用户于 2026-11-26 与主控讨论后统一了方案，2026-11-27 指示开始实施。现有 Claude 额度读取来自已交付的 [订阅额度探测](../subscription-quota/requirements.md) 和 [订阅账号与套餐辨识](../subscription-account-identity/requirements.md)。本主题改变 Claude 侧的数据来源、调用顺序以及由此可证明的展示；Codex 的采集与身份行为不变，展示只按「界面范围」中用户 2026-11-28、29 的统一决定改变。

## 现状与问题

| 路径 | 现行做法 | 问题 |
| --- | --- | --- |
| `claude -p /usage` | 后台按 `quota.interval`（默认 5 分钟）启动，严格解析两行文字 | 每次启动一个 Claude Code 进程并联网，实测约 9 秒，而超时只有 10 秒。文字已有第三行 `Current week (Fable)`，现有解析器把它丢弃 |
| `claude auth status --json` | 与 usage 按同一间隔运行，提供身份比较值和套餐 | 用户实际套餐为 Max 5x，该命令却报告 `planTier=pro`、`subscriptionType=pro` |
| StatusLine | 由 Claude Code 在交互会话刷新时被动触发，只取 `five_hour`、`seven_day` | 不含按模型的额度，也不带账号 |

Claude 卡片因此始终显示 `无法确认账号归属`。生产代码没有处理 `CLAUDE_CONFIG_DIR`。

## 已测事实

以下观测于 2026-11-26 在 Claude Code 2.1.332 上取得。只读取了字段结构和数值，没有读取或记录个人信息的值。

| 事实 | 观测 |
| --- | --- |
| 缓存结构 | `~/.claude.json` 的 `cachedUsageUtilization` 含 `accountUuid`、`fetchedAtMs`、`utilization`。`five_hour`、`seven_day` 为整数百分比，带 ISO 8601 格式的 `resets_at` |
| 按模型的额度 | 位于 `utilization.limits[]`，`kind` 取值为 `session`、`weekly_all`、`weekly_scoped`；`weekly_scoped` 的 `scope.model.display_name` 为 `Fable`。每一项的整数百分比字段名是 `percent`，与顶层窗口的 `utilization` 不同；`session` 与 `weekly_all` 的 `scope` 为 null（2026-11-28 读取真实文件补记，客户端自身也按 `percent` 读取）。`resets_at` 可能带微秒，也可能不带。`seven_day_opus`、`seven_day_sonnet` 为 null。另有约 30 个混淆命名的键 |
| 刷新节奏 | 一个活跃会话期间，10 分钟内每 5 秒采样一次：文件 mtime 变化 30 次，`fetchedAtMs` 只前进 2 次，间隔约 176 秒和 302 秒。两次自动刷新都写入了 Fable 项，其值始终为 0 |
| `/usage` 的副作用 | 运行后 `fetchedAtMs` 从 122 秒前变为 3 秒前，5 小时额度从 12% 变为 13%，说明该命令会回写缓存 |
| 身份字段 | `oauthAccount` 含 `accountUuid`、`emailAddress`、`organizationUuid`、`organizationName`、`organizationType`、`organizationRateLimitTier` 等。`auth status` 的 `email`、`orgId`、`orgName` 与之相同；缓存的 `accountUuid` 等于 `oauthAccount.accountUuid` |
| 套餐 | `organizationType=claude_max`、`organizationRateLimitTier=default_claude_max_5x`，与用户实际的 Max 5x 一致 |
| `auth status` | 耗时约 0.6 秒，输出含 `configDirectory` 和 `loginExpiresAt` |

这些字段属于 Claude Code 的内部结构，没有稳定性承诺。设计须按版本留存契约样本，并在结构变化时降级。

## 用户结果

1. **高频读取以 `.claude.json` 为主。**
   - 只解析 `oauthAccount` 和 `cachedUsageUtilization` 两段。文件 size 与 mtime 都未变时不重复解码；`/usage` 运行之后一定重读。
   - 额度数据的年龄按 `fetchedAtMs` 计算，从不按文件 mtime 计算。
   - 缓存的 `accountUuid` 与 `oauthAccount.accountUuid` 不一致时，整份缓存作废。
2. **读取节拍。**
   - 桌面端复用现有的 30 秒额度定时检查；另监听 `.claude.json` 所在目录，防抖 1 秒后只触发本地读取。
   - **持久读写**：写入数据库的读取，以及 `/usage` 的调度，都在 `agentdeck desktop quota-refresh` 及其手动刷新路径中进行。
   - **CLI 内存投影**：`agentdeck quota` 在显示前读一次 `.claude.json`，在内存中与已存状态合并后展示。它不运行任何 `claude` 命令，也不写入。用户于 2026-11-27 选定这一做法，让只用 CLI 的用户也能看到最新缓存。
     - 合并遵循下文的窗口合并规则，以及第 6 条的账号过滤与证明规则。
     - 读取前同样经过读取开关、客户端选择、官方服务商门禁；全新安装、尚无数据库时默认关闭，与现有门禁一致。
     - 内存中的身份比较使用已存的身份密钥。尚无密钥或已存身份时（例如从未运行过刷新），只展示文件本身的窗口，不与已存窗口合并，归属为未确认。
     - 文件的身份比较值与已存的当前身份不一致，或 `oauthAccount` 缺失时，不把文件窗口与已存窗口混合：不一致时只展示文件窗口并标为未确认，缺失时只展示已存状态。
   - 两条路径都受读取开关、客户端选择、官方服务商门禁约束。
   - **窗口合并规则**：每个窗口取观测时间最新的值。文件用 `fetchedAtMs`，StatusLine 用捕获时间，`/usage` 的文字结果用执行时间。按模型的窗口只来自文件或 `/usage`。
3. **命令行保留。** StatusLine 不提供按模型的额度，文件何时自动刷新也无法预知，因此 `claude -p /usage` 保留，作为强制刷新手段和按模型额度的兜底来源。
   - 后台运行须同时满足四项：
     - 读取开关、客户端选择、官方服务商均允许；
     - 身份已确认；
     - 不在失败退避期；
     - 下列三种情况之一成立：缓存缺失或已作废；缓存年龄超过当前的有效间隔（起始为 `quota.interval`，空闲时按下一条加倍）；某个窗口已过重置时间，且距上次运行不少于 2 分钟，其中只补探刚过的重置：该重置晚于上次运行，或刚过不超过 15 分钟。前两种还须距上次运行（无论成败）不少于当前的有效间隔；从未运行过时视为满足。
   - 连续两次结果无变化时，空闲间隔翻倍，上限 60 分钟；重置时间相差不超过 15 分钟视为未变。文件或 StatusLine 出现实质变化，或跨过重置时间，即恢复原间隔。
   - 超时从 10 秒提高到 25 秒。它不与其他 Claude 子进程同时运行。
   - `/usage` 失败时进入退避，文件读取和 StatusLine 照常进行。之后读到观测时间更新的有效文件数据，就以它取代该次失败在卡片上的显示。
   - 手动刷新不受间隔和退避限制，但仍受读取开关、客户端选择、官方服务商门禁与单飞约束。
   - 运行后重读缓存：`fetchedAtMs` 前进则使用结构化数据；未前进则解析文字，接受任意 `Current week (<model>)` 行，缺少前两行之一仍判为解析失败。
4. **本地来源不可用时降级。** 文件不存在、不可读或结构无法解析时，本地来源视为不可用，Claude 回到 v0.7.5 的行为：按间隔运行 `/usage` 加 StatusLine，由 `auth status` 提供身份。`/usage` 的解析失败沿用现有 `parse_failed` 语义。本地来源失败不另造卡片状态，已存数据按现有过期规则显示。
5. **界面与 Codex 对齐，不随意增删。** 两个既有字段分别对齐 Codex，不混用：
   - **`attribution_confirmed`**（额度级）：控制菜单栏登录信息中的 `无法确认账号归属`（只在没有可显示的关联项时出现，见 [ux/menubar.md](ux/menubar.md)「统一卡片」）、Widget 的 `账号未确认` 和 CLI 文本的 `account attribution cannot be confirmed`。为 true 时，三处都不显示这句，与 Codex 一致；为 false 时，照旧显示。
   - **`identity.quota_association`**（身份级，取值 `confirmed`、`unconfirmed` 或 null）：Claude 补上这个字段，界面沿用 Codex 现有的表现。
     - 菜单栏登录信息第二行的关联项，Codex 与 Claude 相同：`confirmed` 显示 `与额度同一账号`，`unconfirmed` 显示 `与额度的账号关联未确认`。
     - Widget large 登录行：`confirmed` 时不加后缀，`unconfirmed` 时加 `与额度关联未确认` / `quota unconfirmed`。
   - 邮箱沿用现有脱敏显示。不新增新鲜度标签，沿用现有过期判定，只把数据年龄改按 `fetchedAtMs` 计算。空闲间隔翻倍后，数据年龄可能超过现有的允许值，这时卡片按现有规则显示过期。
   - 按模型的额度作为额外窗口行，复用 Codex 多额度行的组件，并沿用 Codex 在各界面、各 Widget 尺寸下的窗口取舍规则。`quota.interval` 设置项不变。
6. **账号归属的证明边界。** `attribution_confirmed = true` 与 `identity.quota_association = confirmed` 须同时满足四个条件：
   - `identity.state` 为 `identified`；
   - `freshness` 为 `current`；
   - 客户端投影中至少有一个窗口；
   - 该客户端投影中的每个窗口都有同账号证据。这里的窗口是客户端投影的全部窗口，包括因尺寸或容量没有画出的窗口；归属判定一次，不随界面或尺寸改变。

   各来源的证据规则如下：
   - **文件读取**：缓存的 `accountUuid` 与当前身份一致，即有证据。
   - **`/usage`**：只有在运行后重读文件且 `fetchedAtMs` 前进时，才有证据；只解析到文字时没有证据。
   - **StatusLine**：用户于 2026-11-27 选定以捕获时读取的账号作为证据。
     - 捕获进程在转发完原有状态栏之后，从本会话环境的配置文件读取账号，并记下比较值。
     - 比较值与当前身份一致的捕获带同账号证据，较新的值照常胜出。
     - 比较值与当前身份不一致的捕获属于别的账号，不合并。
     - 取不到比较值的捕获照常合并，但不带证据，因此本地来源不可用时仍可按第 4 条降级。
     - 捕获门禁沿用订阅账号与套餐辨识的 D2：按单调时钟判断捕获是否在最近一次身份变化之后，不按挂钟时间排序。
     - 已知边界：读取发生在捕获之后，若另一终端恰在其间切换账号，可能误归属。架构须说明如何缩小这一窗口。
   - 上述条件不满足时，`attribution_confirmed` 为 false。`identity.quota_association` 在 `identity.state` 为 `identified` 时取 `unconfirmed`；在 `identity.state` 不是 `identified`（`signed_out`、`non_subscription`、`unknown`）或 `identity` 为 null 时取 null，与 Codex 的现有取值一致。身份变化时沿用现有的失效状态。
7. **套餐正确。**
   - 套餐来自 `organizationType` 与 `organizationRateLimitTier`，按下表映射。这两个字段描述不同维度，不套用现有的「两字段不等即冲突」规则。
   - 未列入下表的组合不判为冲突：两个值都安全时显示两个原值，只有一个非空安全值时显示该值（`raw_only`）；都为空或任一不安全时不显示（`missing`），见架构 A3。
   - 显示位置与 Codex 相同（用户 2026-11-29 决定）：有窗口、关联已确认且为单个可显示值时在卡片标题的套餐标签；关联未确认、身份过期、来源冲突或两个原值时仍在身份区域的登录套餐处，完整规则见 [ux/menubar.md](ux/menubar.md)「套餐的位置」。没有套餐时不显示「不可用」一行。降级到 `auth status` 时沿用其现有的套餐投影。

   | `organizationType` | `organizationRateLimitTier` | 完整名 / 短名 |
   | --- | --- | --- |
   | `claude_max` | `default_claude_max_5x` | `Claude Max 5x` / `Max 5x` |

   映射表只收录实测见过的组合。其他套餐在取得样本前按上面的规则显示安全原值或不显示，不按推测补映射。

8. **`claude auth status` 移出常规路径。**
   - 不再定时运行，也不再作为常规的套餐来源。
   - 身份比较值保持现有的派生算法，输入改为 `oauthAccount.emailAddress` 与 `organizationUuid`；实测它们与 `auth status` 的 `email`、`orgId` 相同，因此升级后不会触发一次重新确认。
   - `auth status` 只在 `oauthAccount` 缺失或无法判定时作为兜底，用来区分已退出、API key 登录与解析失败。能否彻底删除，由下文的退出登录与 API key 门禁决定。
9. **观测去重与额度换算。**
   - **普通额度观测**：同一 `fetchedAtMs` 被重复读到时，不改写窗口状态，不覆盖上一值，也不触发重置提示。
   - **额度换算的显式采样**（`agentdeck quota sample start|finish`）：Claude 端点改为执行上述 `/usage` 后重读文件。
     - 用户于 2026-11-27 选定在本专题一并修订。
     - 每个端点在 `fetchedAtMs` 前进时取结构化数据并带账号证据；未前进时按现有文字路径取得。
     - 每个端点只取本次探测得到的结果。两端组合按下表处理：

       | 开始端点 | 结束端点 | 估值 |
       | --- | --- | --- |
       | 结构化，账号证据一致 | 结构化，账号证据一致 | 去掉 `账号未验证`，仍保留「目标会话使用该账号」的前提 |
       | 结构化 | 结构化，账号证据不一致 | 按额度换算现有的 `account_changed` 阻止估值 |
       | 文字 | 文字 | 沿用现有文字估值，保留 `账号未验证` |
       | 一端结构化 | 另一端文字 | 来源不同，按额度换算现有的跨来源缺口阻止估值 |

     - 缺少模型项时，沿用额度换算现有的估值缺口语义。
     - 这是对额度换算专题契约的限定修订，见下文「新契约范围」。

## 界面范围

| 界面 | 变化 | 文档 |
| --- | --- | --- |
| 菜单栏「额度」页 | 两端统一为同一张卡片（用户 2026-11-29 决定）；归属由登录信息的关联项表达，没有可显示的关联项且未确认时显示 `无法确认账号归属`；按模型窗口行；套餐位置与来源 | [ux/menubar.md](ux/menubar.md) |
| Widget | `账号未确认` 按 `attribution_confirmed` 显示或隐藏；large 登录行在 `unconfirmed` 时加 `与额度关联未确认`，`confirmed` 时不加；按模型窗口沿用 Codex 的各尺寸规则；两端按同一规则放满、居中、配色，large 的套餐位置相同（用户 2026-11-28、29 决定） | [ux/widget.md](ux/widget.md) |
| CLI `agentdeck quota` 文本与 JSON | 显示前读取本地缓存并在内存合并；`attribution_confirmed` 为 true 时不输出归属句；按模型窗口行；JSON 中 Claude 的 `attribution_confirmed` 可为 true | [ux/cli.md](ux/cli.md) |

三个界面不新增元素种类。菜单栏卡片与 Widget 的版式、配色与文案按用户 2026-11-28 与 11-29 的决定在两端统一，Codex 的展示随之改变；额度百分比在三个界面写法一致（整数（与最近整数相差不到 0.05）不带小数，否则一位，按二进制值舍入、恰好一半时取偶（与 Go 的 `%.1f`、C 的 `printf` 相同，例如 0.25 为 0.2%），用户 2026-11-29 决定，取代各界面此前的写法）。设置页不变。

## 非目标

- 不读取 `~/.claude/.credentials.json` 或钥匙串，不调用 OAuth usage API，不使用 SDK `get_usage`。
- 不改变 Codex 的采集和身份行为；Codex 的展示只按上文统一决定改变。
- 不新增设置项，不新增新鲜度状态标签。
- 不在后台按固定间隔无条件运行 `claude -p /usage`，也不定时运行 `claude auth status`。
- 不为旧样本补造来源、观测时间或账号证据。
- 不在 v0.8.0 中同时展示多个 Claude 配置目录。

## 数据与隐私边界

数据分类沿用 [订阅账号与套餐辨识](../subscription-account-identity/requirements.md) 的规则：

| 数据 | 处理 |
| --- | --- |
| 原始邮箱、用户姓名、`accountUuid`、`organizationUuid` | 只在进程内存中用于派生比较值和脱敏结果，不以明文持久化，不写日志 |
| 脱敏邮箱、经清理的 `organizationName` | 按现有规则在本地持久化，只供已批准的界面显示；不进入日志、提醒、一般导出与可移植备份 |
| 新增的本地调度与额度状态 | 可移植备份不携带；恢复时清空，由下一次读取重建 |
| `.claude.json` 的其余内容 | 不解码进业务对象，不记录 |

- 测试一律使用隔离的临时目录和夹具，不读取真实的用户状态。
- 操作者执行门禁实验时，只导出两段白名单字段的结构与数值。邮箱、姓名、`accountUuid`、`organizationUuid` 都不出现在任何记录里，`testdata` 只用合成或脱敏的标识。
- `CLAUDE_CONFIG_DIR` 下的文件位置须经门禁证实后才启用；未证实时，自定义目录视为本地来源不可用，按第 4 条降级。

## 新契约范围

本主题限定修订以下既有契约，并在架构中逐项写明：

- **`docs/specs/cli-design.md`**：订阅额度现在的定义是调用用户自己已登录的客户端命令，并读取命令输出。新增一条：Claude 额度还可读取客户端本地配置文件中的非凭据缓存字段。仍不读取凭据，也不调用账号接口。
- **订阅额度探测**（`subscription-quota`）：Claude 的来源、后台调度与 prose 解析规则；文件、`/usage`、StatusLine 三种来源的窗口合并；`agentdeck quota` 由「只读已存状态」改为「只读已存状态与本地缓存文件」，仍不探测、不写入。
- **订阅账号与套餐辨识**（`subscription-account-identity`）：Claude 身份观测改为来自本地文件；补上 Claude 的 `quota_association`；Claude 套餐的映射；D2 捕获门禁保留，并扩展为同时校验捕获时读到的账号比较值。
- **额度换算**（`subscription-quota-conversion`）：Claude 显式采样端点的来源与账号条件，见上文第 9 条。

本主题还需要以下新契约：

- **窗口键与来源**：按模型窗口的窗口键规则；每个窗口的来源与观测时间。
- **调度状态**：后台 `/usage` 的到期判定、连续无变化计数和空闲加倍需要持久状态。核心 schema 版本在额度换算集成进 `main` 后的基线上递增，并带上 Go 与 Swift 兼容层、原生版本上限和金标的连带修改。
- **wire 与 JSON**：新的来源值和套餐来源值；较旧的 Swift 解码器须能安全忽略或拒绝这些值。
- **刷新预算**：25 秒超时使 Claude 串行路径的最坏耗时超出现有的 Go 37 秒与 Swift 40 秒预算，须由各阶段的保留量重新推导。

## 开放门禁

下列实验需要操作者执行，或需要真实账号状态，不由开发者在本机代做。每项写明通过条件和未通过时的处理。

| 门禁 | 通过条件 | 未通过时 |
| --- | --- | --- |
| 无会话时的自动刷新 | 没有 Claude 会话运行时，观察 `fetchedAtMs` 是否前进 | 若不前进，空闲时的刷新仍由已批准的 `/usage` 调度保证，验收按此记录 |
| `CLAUDE_CONFIG_DIR` | 证实自定义目录下 `.claude.json` 的实际位置，以及它与同环境 `/usage` 的一致性 | 自定义目录视为本地来源不可用，按第 4 条降级 |
| 账号切换 | 切换后，旧缓存滞后期间两处 `accountUuid` 不一致；旧卡片先失效；迟到的数据不进入新账号 | 任一反例都阻塞账号隔离验收 |
| 退出登录与 API key 登录 | 两种操作都能从文件可靠识别，并与现有状态分类一致 | 保留 `auth status` 兜底，不删除该路径 |
| 跨重置 | 记录文件与文字在真实重置前后的时序 | 若本地信号滞后，保留 2 分钟限速的补探，以及现有的未知与过期处理 |
| Fable 非零 | 同一账号下，文件与 `/usage` 给出的模型名、百分比和重置时间一致 | 不一致未解释前，按模型窗口的结构化来源不通过验收 |
| Intel Mac 上的 `/usage` | 记录真实耗时，确认 25 秒超时与重算后的总预算足够 | 记为该平台的验收缺口，并重新核算预算 |

## 依赖与顺序

实现须在额度换算专题（提交 `5fd65f53e5f5f138de5da2c66754de4acd3f0805`）与 `main` 的集成合入 `main` 之后开始，以那时的 schema 为基线。设计文档可以先行评审。

## 验收

- 隔离夹具证明：
  - 缓存账号不一致时整份作废；数据年龄按 `fetchedAtMs` 计算；size 与 mtime 未变时不重复解码；
  - 按模型窗口从 `limits[]` 读出；
  - 本地来源不可用时回到 v0.7.5 行为。
- 虚拟时钟证明：后台 `/usage` 的四项到期条件、2 分钟限速、空闲加倍与恢复、单飞互斥、手动刷新仍受门禁约束，以及 25 秒超时下的预算。
- `/usage` 之后：`fetchedAtMs` 前进时使用结构化数据，未前进时解析文字；文字接受任意 `Current week (<model>)` 行，缺少前两行之一仍判为解析失败。
- 账号归属：
  - 两个字段按第 6 条取值，覆盖来源混合、零窗口、StatusLine 比较值一致、不一致或缺失等情况；
  - 三个界面在 `attribution_confirmed` 为 true 时都不显示归属句；
  - 菜单栏关联项按 `identity.quota_association` 显示，两端文案相同；Widget large 在 `confirmed` 时不加后缀，在 `unconfirmed` 时加 `与额度关联未确认`；
  - `agentdeck quota` 读取本地文件后在内存合并，不写库，不运行 `claude`；门禁关闭时不读文件；没有已存身份或身份不一致时不混合文件与已存窗口；
  - 窗口按观测时间合并，按模型窗口只来自文件或 `/usage`；
  - `identity.quota_association` 在非 `identified` 状态下为 null；
  - `/usage` 失败时文件读取与 StatusLine 照常进行，之后更新的有效文件数据会取代失败显示；
  - 身份变化时沿用现有的失效状态。
- 没有官方重置次数时（菜单栏为没有剩余次数，CLI 文本为剩余与总数都没有，包括对象为 null），不显示这一行，也不写「不可用」之类的说明（用户 2026-11-28 决定，Codex 与 Claude 相同）。Claude 的次数只在官方用量接口实时返回，本机文件没有，本专题不读取凭证、不调用该接口。
- 套餐按映射表显示，未列入的组合按第 7 条显示安全原值或不显示。升级后不触发身份重新确认。
- 同一 `fetchedAtMs` 不改写窗口状态。显式采样按第 9 条的四种端点组合处理；额度换算的估值在新来源下保持成立。
- 隐私：原始标识不落盘、不写日志；新增状态不进入可移植备份。
- 上文的开放门禁逐项记录结果，或记录未执行的原因。
