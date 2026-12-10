---
status: historical
created: 2026-12-01
retired: 2026-12-09
---

# Antigravity — Settings

Stage: final，2026-12-03 修订草案（未修订条款沿用 Stage 7a 与 [architecture.md](../architecture.md) §8 的对账及 Round 2 评审与原型证据。§2 第 2 项、§4「间隔辅助说明及查询策略」和 §5 的间隔与刷新模式两行按官方 `agy usage` 修订，待重新评审，不沿用旧评审结论）

在现有 Settings 的「额度」页选择 Antigravity、单独授权原生状态栏通路并在停用时恢复原配置。「会话」页扩展现有客户端选择。沿用既有写入结果组件。[订阅额度设置](../../../../topics/subscription-quota/ux/settings-quota.md) · [主题需求](../requirements.md)

## 1. 样例来源

共享[产品原型](../../../../../prototype/README.md#antigravity-框架标本)用现有 Settings 窗口及 tabs。以下入口均可附加 `lang=zh|en` 和 `theme=light|dark`。

| 场景 | 原型入口 | 渲染标本与证明点 |
| --- | --- | --- |
| 关闭与已选、未授权 | `?settings=1&settingsPane=quota&agy=reading_off`、`confirmed`、`no_existing_statusline` | 主开关与间隔分别说明读取和触发规则，选端独立于同意。[未读取](prototype/settings-reading_off-zh-light.png) · [有命令预览](prototype/settings-confirmed-en-dark.png) · [无命令预览](prototype/settings-no_existing_statusline-en-dark.png) |
| 管理与失败 | `agy=managed`、`write_refused`、`restore_incomplete`、`owner_mismatch` | 管理状态、拒绝、未恢复和所有权各有行内反馈。[管理](prototype/settings-managed-en-dark.png) · [启用拒绝](prototype/settings-write_refused-en-dark.png) · [恢复未完成](prototype/settings-restore_incomplete-zh-light.png) · [管理冲突](prototype/settings-owner_mismatch-en-dark.png) |
| 配置改变、停用写入被拒 | `agy=config_changed`、`disable_write_refused`，点击停用 | 失败保留上次确认状态。配置变化要求诊断，写入拒绝可重试。[配置变化](prototype/settings-config_changed-en-dark.png) · [停用拒绝](prototype/settings-disable_write_refused-en-dark.png) |
| 非个人或未知路线 | `agy=safe_disable`、`route_unknown` | 既有管理可安全停用，停用后新启用仍受门禁，未知路线上的未授权开关禁用。[可停用](prototype/settings-safe_disable-en-dark.png) · [已停用](prototype/settings-safe_disable-after-en-dark.png) · [未知路线](prototype/settings-route_unknown-en-dark.png) |
| 会话来源客户端 | `?settings=1&settingsPane=sessions&agy=confirmed` | 三端控件与完整 ID 输入分行，双语占位符完整。[en](prototype/settings-sessions-en-dark.png) · [zh](prototype/settings-sessions-zh-light.png) |

2026-12-03 修订已把共享原型的 `settingsPolicy` 文案改为 §4 的新说明，并用现有生成器重出上表额度页的 12 张标本，生成器断言同步改为新文案片段。复评修复后按 §4 资格文案再次重出同一组 12 张，断言同时拒绝无条件的「立即查询」承诺。这些标本待随修订复评，会话来源标本不受影响、保留原字节。[标本 manifest](prototype/manifest.json)绑定浏览器样本与共享源码，给出状态、语言、外观以及每份输出的 SHA-256。样本验证控件顺序、文字换行、依赖交互和语义提示。G2 验证真实用户自定义命令保留及恢复，G4 验证账号隔离。应用无障碍和原生控件尺寸在设备上复核。

## 2. 层级、操作与反馈

1. **读取与选择。** 「额度 / Quota」页先显示「读取额度」，再显示「客户端 / Clients」的三个复选框，顺序 Codex、Claude、Antigravity。主开关说明 Codex/Claude 的 official provider 与本机已登录命令、Antigravity 的原生个人订阅路由，以及「不读取任何凭证」。关闭或暂时无法读写时控件保留并显示上次确认值，禁用依赖写入。首次发现或升级时，Antigravity 等待选择和独立同意。沿用至少选一端的校验。第三格让说明列按词换行，复选框可完整显示客户端名。
2. **读取间隔与提醒。** 保留 5m、15m、30m 选择、默认 5m 及既有提醒层级，读取默认关闭且 Antigravity 不在默认选端。间隔辅助文案说明读取开启、已选 Antigravity、路由适用，且 `agy` 1.5.22 及以上的响应格式已登记时，会按此间隔用官方 `agy usage` 读取额度，已有足够新的读数时跳过，其他情况下后台只检查本地状态和状态栏读数。人员在菜单栏点「手动刷新」或亲自在终端执行显式 `--manual` 时同样需要读取开启、已选、路由适用及受支持的版本和已登记响应格式，文案不对读取关闭或不满足条件的状态承诺可查询。这里没有单独的 Antigravity 频率、抖动、工作时段、认证输入或 OTel 选项。现有提醒资格及节流沿用；未读取、无观测、失效和被门禁阻断的端不展示可提醒的伪状态。
3. **客户端状态栏。** 依次呈现 Claude 原开关和「启用 Antigravity 状态栏通路」开关。Antigravity 的说明包含 `~/.gemini/antigravity-cli/settings.json` 的 `statusLine`、保留默认栏与停用后的恢复承诺。授权前按已验证的命令存在性显示 §4 两种预览，Antigravity 夹具仅使用布尔值。原始命令、参数和内部回滚记录留在受保护的 Go 层。授权来自本行用户操作，Claude 有独立同意。启用、停用和恢复都提交给同一客户端控制入口。
4. **所有权与恢复。** 状态行显示「由此安装管理」「未启用」或「由另一安装管理」。本安装管理且拥有现行指纹时，关闭开关就是恢复动作，说明「关闭后恢复原配置」。读取关闭或取消勾选触发的撤回也走各自拥有且安全的恢复路径，并在此客户端行回应。拒绝写入时保持上次已确认的开关与父设置，下一次用户动作可重试。当前原生命令或安装所有权不匹配时拒绝接管或覆盖，显示行内提示及只读 `agentdeck doctor` 恢复入口。恢复未完成须明确说明已停止捕获且旧配置未恢复，请检查原生设置。该结果不能被报告为已恢复。恢复能力由当前管理所有权和写入条件决定，账号路由变化本身不赋予重写配置的能力。
5. **会话来源。** 会话页「客户端」增加 Antigravity。460 pt 弹窗中，三段客户端选择器占一行，完整会话 ID 与查找按钮占下一行，中英文占位符和 36 字符 UUID 在输入区内可读。查找、覆盖列表和未生效计数使用同一会话集合。客户端改变会清空旧目标及其 revision，待处理动作锁定原客户端和目标。无索引或缺少派生证据时使用既有不可用或 unknown，其他客户端及默认范围继续可用。

## 3. 状态矩阵

| 条件或结果 | 控件状态 | 行内反馈 |
| --- | --- | --- |
| 初次安装/发现/升级 | Antigravity 未主动授权，读取关闭仍看得见复选框与开关 | 「未启用」，保留作用和依赖说明 |
| 读取设置不可用、请求未完成 | 显示上次确认值或 unavailable；受影响动作忙时禁用 | 原有加载或不可用文案，不把未知解释成关 |
| 读取关闭或 Antigravity 未选 | 获取新授权的控件禁用；现有有效退出/恢复按守卫和所有权处理 | 先启用读取并选中 Antigravity |
| 选中且可授权 | 开关关闭直到成功，Claude 独立 | 写入范围、串接、可恢复说明 |
| 授权成功 | 开关打开；另一个端的授权不变 | 由此安装管理；关闭后恢复原配置 |
| 恢复成功 | 关闭，移除管理状态 | 未启用；此行旧提示清除 |
| `GuardClientWrite` 拒绝 | 请求未提交并保留上次确认的开关和父设置。`write_refused` 保持关闭，`disable_write_refused` 保持管理和重试资格 | `.error`，指出目标和结果，原动作可重试 |
| `restore_incomplete` | 管理捕获已停止，开关关闭，保存可追踪的恢复结果 | `.warning`，此前设置未恢复，请检查；不覆盖用户更改 |
| 所有权不匹配 / `config_changed` | 另一安装的管理保持只读。本安装尝试停用时若现行指纹不同，保留上次确认的管理状态并阻止写入或恢复 | `.warning`，按所有权或配置变化给出只读诊断提示 |
| 原生路由不适用或未知 | 阻断新启用与额度捕获。本安装已管理且仍有安全恢复资格时可停用，完成后保持关闭并禁用启用 | 路由提示与管理状态并列。停用成功后显示未启用，路由提示继续可见 |

错误复用现有状态行。空 live region 在首次操作前已存在，更新只读出一条可见文案。图标、文字与实际色调共同表达严重程度，下次此端成功才清空。行宽不足时说明完整换行，复选框与开关不压缩其文字。语言切换时按原因重算文本。

## 4. 文案

| 位置或结果 | zh-Hans | en |
| --- | --- | --- |
| 页签 | 额度 | Quota |
| 主开关 | 读取额度 | Read quota |
| 主开关辅助说明 | Codex 和 Claude 仅在 provider 为 official 时读取，使用本机已登录的客户端。Antigravity 仅适用于原生个人订阅路由。AgentDeck 不读取任何凭证。 | Codex and Claude use their signed-in local client when the provider is official. Antigravity requires the native personal subscription route. AgentDeck reads no credentials. |
| 客户端 | 客户端 · Codex · Claude · Antigravity | Clients · Codex · Claude · Antigravity |
| 间隔 | 读取间隔 | Read interval |
| 间隔辅助说明及查询策略 | 手动刷新时随快照一起读取；后台刷新按此间隔单独计时 · 读取开启、已选 Antigravity、路由适用，且 agy 1.5.22 及以上的响应格式已受支持时，按此间隔用官方 agy usage 读取额度，已有较新的读数时跳过。其他情况下后台只检查本地状态和状态栏读数。手动刷新同样需要读取开启、已选、路由适用，以及受支持的版本和响应格式。 | A manual refresh reads quota with the snapshot; background refresh keeps this separate, slower interval · When quota reading is on, Antigravity is selected, the route is eligible, and the response format of agy 1.5.22 or later is supported, quota is read with the official agy usage command at this interval, skipped when a recent reading exists. Otherwise the background only checks local state and status-line readings. Manual Refresh also requires reading on, Antigravity selected, an eligible route, and a supported version and response format. |
| 同意控件 | 启用 Antigravity 状态栏通路 | Enable Antigravity status-line capture |
| 说明 | 更新 `~/.gemini/antigravity-cli/settings.json` 中的 statusLine，保留默认栏。关闭后恢复原配置。 | Updates statusLine in `~/.gemini/antigravity-cli/settings.json` and keeps the default bar. Turn off to restore the previous setting. |
| 已有自定义命令 | 将串接已有命令。 | Will chain your existing command. |
| 尚无自定义命令 | 当前没有已配置的 statusLine 命令。 | No statusLine command is currently configured. |
| 所有权 | 未启用 / 由此安装管理 / 由另一安装管理 | Off / Managed by this installation / Managed by another installation |
| 依赖 | 先开启「读取额度」并选择 Antigravity。 | Turn on Read quota and select Antigravity. |
| 启用写入被拒 | 无法更新 Antigravity 状态栏设置，开关仍关闭。修改权限后可重新开启。 | Could not update Antigravity status-line settings. Capture stayed off. Try enabling it again after checking permissions. |
| 停用写入被拒 | 无法更新 Antigravity 状态栏设置，已保留原状态。 | Could not update Antigravity status-line settings. The previous state was kept. |
| 恢复未完成 | 已停止 Antigravity 状态栏捕获，未恢复此前设置。请检查 `~/.gemini/antigravity-cli/settings.json`。 | Antigravity status-line capture stopped. The previous setting could not be restored. Check `~/.gemini/antigravity-cli/settings.json`. |
| 所有权不匹配 | 另一安装管理此状态栏命令。请运行 `agentdeck doctor` 查看恢复步骤。 | Another installation manages this status-line command. Run `agentdeck doctor` for recovery steps. |
| 配置发生变化 | Antigravity 状态栏配置已变化。请运行 `agentdeck doctor` 查看恢复步骤。 | Antigravity status-line settings changed. Run `agentdeck doctor` for recovery steps. |
| 非个人或未知路线 | 当前路由无法采集个人订阅额度。 | Personal subscription quota cannot be captured for this route. |
| 分类 | 会话来源 · 客户端 · Antigravity | Session origin · Client · Antigravity |

分页中的额度页使用页签作为标题。

## 5. 数据需求

| 字段或行为 | 用途与约束 |
| --- | --- |
| quota settings 读取值、可写性和 busy、`clients` 的有效/存储枚举、迁移/默认规则 | 三端选择、最少一端、禁用依赖以及避免升级授予新授权。 |
| `quota.interval`、提醒开关、阈值、重置提醒、通知授权 | 维持当前校验、选择和提示。间隔同时驱动 Antigravity 1.5.22 及以上的计划 usage 读取，旧版后台只读本地。 |
| 每客户端可区分的 consent、effective capture、prior command 存在性 | 用存在性字段显示串接效果。安全预览由本地化模板生成，配置中的命令原文与参数留在 Go。 |
| `managed_command_owner` 的 `self\|other\|none\|unknown` 等语义、指纹是否匹配、管理项是否可恢复 | 所有权状态、开关资格与恢复。指纹、回滚记录和私有设置留在 Go。 |
| 按客户端 `desktop quota-statusline enable\|disable` 事务的终态、已提交 consent/管理状态和安全错误 | 区分成功、`write_refused`、`disable_write_refused`、`restore_incomplete`、`config_changed`、所有权不匹配及未确认结果。父依赖改变走同一恢复规则。 |
| 原生门禁原因、静态未知、读取与配置权限分离 | 表达 Capture 不适用并保留安全停用，互不影响其他客户端授权。 |
| 全局与按端刷新模式 | 真实人员手动、计划读取与本地路径的说明。设置打开、发现和升级不查询，定时检查只在计划读取到期时执行一次 `agy usage --json`。 |
| Session origin 已知客户端、索引可用性、目标标识/分类/override revision/回执与读回错误 | Antigravity 选择及既有冲突和重放语义；复用现有查找、应用和撤销。 |
