---
status: active
topic: claude-local-quota
subject: requirements.md
---

# Requirements Review

## Round 1 — 2026-11-27

### 📋 边界评审

📊 总分 5/10

✅ Verdict: FAIL

#### 🔴 必须修复

- **CLQ-REQ-R1-F1 (P1)** — 弱化了用户决策 1、3、6：丢了 size 与 mtime 快路径、「沿用现有过期判定」和空闲加倍的恢复条件。`/usage` 的门禁、桌面节拍和本地来源失败时的降级都没有写，而且与 `parse_failed` 语义冲突。
- **CLQ-REQ-R1-F2 (P1)** — 把额度级的 `attribution_confirmed` 与身份级的 `identity.quota_association` 混为一谈，并错误要求 CLI 和 Widget 显示确认文案；Codex 在确认时这两处都不显示任何文案。来源混合时的账号证明边界，以及 StatusLine 的合并门禁，都没有定义。
- **CLQ-REQ-R1-F3 (P1)** — 把普通观测去重与额度换算的显式采样端点（`quota_session_samples`）混为一谈，没有决定 Claude 的 `quota sample` 是否改用本地来源。
- **CLQ-REQ-R1-F4 (P1)** — 没有声明对 `docs/specs/cli-design.md`、订阅额度探测、订阅账号与套餐辨识的契约修订；没有决定 `agentdeck quota` 是否保持只读。按现有的两字段规则，未映射的套餐组合会判为冲突。

#### 🟡 建议改进

- **CLQ-REQ-R1-F5 (P2)** — 隐私边界把组织名与原始邮箱、姓名并列为不持久化，与现有分类矛盾；漏了原始 UUID、备份恢复和门禁实验记录的规则。
- **CLQ-REQ-R1-F6 (P2)** — 把 StatusLine 写成也按 `quota.interval` 在后台运行，与代码不符。
- **CLQ-REQ-R1-F7 (P3)** — Widget 是否纳入按模型窗口写成了一个开放问题，但决策 3 已经决定沿用 Codex 的规则。

#### 🟢 已满足的部分

已测事实与 Beads 记录一致，且没有记录个人值。现行代码事实全部核实：10 秒超时、只解析两行的文字解析器、`auth status` 的身份派生、StatusLine 字段、`CLAUDE_CONFIG_DIR` 只出现在测试中、Go 37 秒与 Swift 40 秒预算，以及默认 5 分钟间隔。三个界面的链接与 Documents 矩阵一致。

#### 📝 总结

评审对象为未跟踪的 `requirements.md`，blob `525d3a2879d6bee5ffee7a63238e94e9b171445e`，分支 `feature/claude-local-quota` 位于 `2408fc96f0fc575f3cb849f6842abbd2badf2ce8`。评审由 Antigravity Gemini 4 Neon 以 `thought_level` high 冷上下文只读完成，请求号 `v080-claude-local-quota-req-review-e11-a1`。作者为 Claude Code 主控，内容依据 Codex 设计工作者的只读交接。主控逐条核对：`agentdeck quota` 的只读声明、`quota-refresh` 命令、`quota_association` 只对 Codex 赋值、CLI 只在未确认时输出归属句，均与评审所述一致。七项发现全部成立。

完成门禁：NOT_VERIFIED

本轮为 FAIL，修订内容尚无 CEv1 证据。

#### 处置

- CLQ-REQ-R1-F1 -> repaired in candidate: 恢复 size 与 mtime 快路径；补上「沿用现有过期判定」，并写明空闲加倍可能使卡片按现有规则显示过期；写明恢复条件；新增第 2 条「读取节拍」（30 秒节拍、1 秒防抖、与刷新共用门禁）；后台 `/usage` 改为同时满足四项条件；手动刷新仍受门禁；新增第 4 条降级规则，本地来源失败时回到 v0.7.5 行为，`/usage` 的 `parse_failed` 语义不变。
- CLQ-REQ-R1-F2 -> repaired in candidate: 第 5 条分开两个字段，并按 Codex 写明三个界面各自的取值效果；新增第 6 条账号证明边界，覆盖文件、`/usage`、StatusLine 三种来源。StatusLine 捕获在转发后读取本会话配置文件的账号比较值，只合并比较值一致、且晚于最近一次身份变化的捕获。
- CLQ-REQ-R1-F3 -> repaired in candidate: 新增第 9 条，分开普通观测去重与显式采样。决定 Claude 的显式采样端点改为 `/usage` 之后重读文件：文件前进时带同账号证据，否则保留文字路径与 `账号未验证`；不混配两种来源。该项列为对额度换算契约的限定修订。
- CLQ-REQ-R1-F4 -> repaired in candidate: 「新契约范围」列出对 `cli-design.md` 及三个既有专题的限定修订，并补上 wire 新值的兼容要求；第 2 条决定 `agentdeck quota` 保持只读，读取在 `desktop quota-refresh` 中进行；第 7 条给出映射表，未映射组合显示原值，不套用两字段冲突规则。映射表只收录实测见过的组合。
- CLQ-REQ-R1-F5 -> repaired in candidate: 隐私边界改为分类表，与订阅账号与套餐辨识一致；补上原始 UUID 不落盘、新增状态不进入可移植备份且恢复时清空、门禁实验只导出结构与数值三条规则。
- CLQ-REQ-R1-F6 -> repaired in candidate: 现状表改为 `/usage` 与 `auth status` 按间隔在后台运行，StatusLine 由 Claude Code 在交互会话中被动触发。
- CLQ-REQ-R1-F7 -> repaired in candidate: 第 5 条写明按模型窗口沿用 Codex 在各界面、各 Widget 尺寸下的取舍规则，界面表随之更新。

修复候选 blob `db7b9f5838755599de399b602c078df60489098f`。

## Round 2 — 2026-11-27

### 📋 边界复评

📊 总分 7/10

✅ Verdict: FAIL

#### 🔴 必须修复

- **CLQ-REQ-R1-F2 (P1)** 仍未关闭：Widget large 登录行的后缀写成了菜单栏行 d 的文案；StatusLine 的证明规则与降级路径矛盾。
- **CLQ-REQ-R2-F1 (P1)** — StatusLine 取不到比较值时不合并，打破了本地来源不可用时回到 v0.7.5 的降级；以捕获后读取的账号作为证据，放宽了现有的共同键证明边界，需要用户决定。
- **CLQ-REQ-R2-F2 (P1)** — `agentdeck quota` 保持只读已存状态，推翻了 Beads 输入中的「CLI 每次调用同样执行」，需要用户确认。
- **CLQ-REQ-R2-F3 (P1)** — 修订额度换算的显式采样属于跨专题的产品决定，需要用户确认；只看单个端点就去掉 `账号未验证`，与额度换算要求两端账号一致的规则不符。

#### 🟡 建议改进

- **CLQ-REQ-R2-F4 (P2)** — Widget large 的文案不准确；第 6 条把 `quota_association` 当作布尔值；零窗口时「每个窗口都有证据」会空真成立。
- **CLQ-REQ-R2-F5 (P2)** — 后台 `/usage` 的到期条件漏了缓存缺失或作废，也没用加倍后的有效间隔；没写 `/usage` 失败时文件读取与 StatusLine 照常进行，以及更新的文件数据能否取代失败显示。
- **CLQ-REQ-R2-F6 (P3)** — 门禁实验的隐私排除项漏了原始 UUID；没有说明 D2 捕获门禁是保留还是修订。

#### 🟢 已满足的部分

CLQ-REQ-R1-F1、F3、F4、F5、F6、F7 已关闭。套餐映射只收录实测组合、其他组合显示原值，评审认为属于范围内的决定。

#### 📝 总结

评审对象为未跟踪的 `requirements.md`，blob `db7b9f5838755599de399b602c078df60489098f`。复评由 Antigravity Gemini 4 Neon 以 `thought_level` high 冷上下文只读完成，请求号 `v080-claude-local-quota-req-rereview-e11-a1`。主控核对了评审引用的 Widget 文案、`quota_association` 的取值和额度换算的端点规则，均与评审所述一致。三项 P1 需要用户决定，主控于 2026-11-27 向用户提问并取得答复。

完成门禁：NOT_VERIFIED

本轮为 FAIL，修订内容尚无 CEv1 证据。

#### 处置

- CLQ-REQ-R1-F2 -> repaired in candidate: 第 5 条分开菜单栏行 d 与 Widget large 后缀的文案，后者在 `confirmed` 时不加后缀，在 `unconfirmed` 时加 `与额度关联未确认`；StatusLine 规则改为取不到比较值时照常合并但不带证据，与降级路径一致。
- CLQ-REQ-R2-F1 CLOSED by explicit user decision: 2026-11-27 用户在本线程选择「捕获时读账号作证据」。第 6 条据此改写：比较值一致的捕获带证据；不一致的不合并；缺失的照常合并但不带证据。捕获门禁沿用 D2 的单调时钟。已知的捕获后读取窗口列为架构须处理的边界。
- CLQ-REQ-R2-F2 CLOSED by explicit user decision: 2026-11-27 用户选择「只读投影，不写库」。第 2 条改为 `agentdeck quota` 显示前读取本地文件、在内存合并，不运行 `claude`、不写入；「新契约范围」随之声明对订阅额度探测的修订。
- CLQ-REQ-R2-F3 CLOSED by explicit user decision: 2026-11-27 用户选择在本专题一并修订。第 9 条改为两个端点都取得结构化数据、且账号证据一致时才去掉 `账号未验证`，并保留「目标会话使用该账号」的前提；任一端点只有文字时保留该条件。
- CLQ-REQ-R2-F4 -> repaired in candidate: Widget 文案见上条；第 6 条改写为 `attribution_confirmed = true` 与 `identity.quota_association = confirmed`，并要求卡片至少显示一个窗口，零窗口时为未确认；验收与界面表同步更新。
- CLQ-REQ-R2-F5 -> repaired in candidate: 后台到期条件加入缓存缺失或作废，并改用有效间隔；新增 `/usage` 失败时进入退避、文件与 StatusLine 照常进行，之后更新的有效文件数据取代失败显示。
- CLQ-REQ-R2-F6 -> repaired in candidate: 门禁实验的排除项加入 `accountUuid` 与 `organizationUuid`，`testdata` 只用合成或脱敏的标识；「新契约范围」写明 D2 捕获门禁保留，并扩展为同时校验账号比较值。

修复候选 blob `7db27bd1b7a4d429743cf7c26f94c4da114585a1`。

## Round 3 — 2026-11-28

### 📋 边界复评

📊 总分 8/10

✅ Verdict: FAIL

#### 🔴 必须修复

- **CLQ-REQ-R3-F1 (P1)** — 第 2 条两处说法互相矛盾：一处说读取都在 `desktop quota-refresh` 中进行，另一处说 `agentdeck quota` 也读文件。`agentdeck quota` 读文件前没有写明要过门禁。内存中的身份比较在没有已存身份、身份不一致或 `oauthAccount` 缺失时怎么处理，也没有定义。

#### 🟡 建议改进

- **CLQ-REQ-R3-F2 (P2)** — 三种来源按窗口取最新值的合并规则，以及各来源所用的观测时间，没有写进用户结果；第 2 条引用的「第 6 条合并规则」实际不存在。
- **CLQ-REQ-R3-F3 (P2)** — 确认条件漏了 `identity.state = identified`；非 `identified` 状态下 `identity.quota_association` 应为 null，文中却写成 `unconfirmed`。
- **CLQ-REQ-R3-F4 (P2)** — 显式采样把「一端结构化、一端文字」当成保留 `账号未验证`，实际应按跨来源缺口阻止估值；两端结构化但账号不一致时，应按 `account_changed` 阻止估值，文中也没写。

#### 🟢 已满足的部分

CLQ-REQ-R1-F2、CLQ-REQ-R2-F1 至 F6 全部关闭。三项用户决定都已如实写进正文。

#### 📝 总结

评审对象为未跟踪的 `requirements.md`，blob `7db27bd1b7a4d429743cf7c26f94c4da114585a1`。复评由 Antigravity Gemini 4 Neon 以 `thought_level` high 冷上下文只读完成，请求号 `v080-claude-local-quota-req-rereview-e11-a2`。四项新发现都是上一轮修订时引入的。主控核对了 `quota_association` 的取值代码，以及额度换算的跨来源与 `account_changed` 规则，均与评审所述一致。

完成门禁：NOT_VERIFIED

本轮为 FAIL，修订内容尚无 CEv1 证据。

#### 处置

- CLQ-REQ-R3-F1 -> repaired in candidate: 第 2 条拆为「持久读写」与「CLI 内存投影」两条路径，两条都受同一套门禁约束；全新安装时默认关闭。内存身份比较使用已存的身份密钥：没有密钥或已存身份时，只展示文件窗口并标为未确认；身份不一致时不混合，只展示文件窗口并标为未确认；`oauthAccount` 缺失时只展示已存状态。验收同步补上。
- CLQ-REQ-R3-F2 -> repaired in candidate: 第 2 条新增窗口合并规则：每个窗口取观测时间最新的值，文件用 `fetchedAtMs`，StatusLine 用捕获时间，`/usage` 文字用执行时间；按模型窗口只来自文件或 `/usage`。内存投影改为同时引用该规则与第 6 条。
- CLQ-REQ-R3-F3 -> repaired in candidate: 第 6 条的确认条件改为 `identified`、`current`、至少一个窗口、每个窗口都有证据，四项同时满足；不满足时 `attribution_confirmed` 为 false，`quota_association` 在 `identified` 时为 `unconfirmed`，否则为 null，与 Codex 一致。
- CLQ-REQ-R3-F4 -> repaired in candidate: 第 9 条改为四种端点组合的表：两端结构化且账号一致时去掉 `账号未验证`；两端结构化但账号不一致时按 `account_changed` 阻止估值；两端文字时沿用现有估值；一端结构化、一端文字时按跨来源缺口阻止估值。

修复候选 blob `a12bad27a978ca7dedec282bde565d11748e4f21`。这是本文档的第 3 次修复，达到默认上限；下一轮若仍有未关闭发现，主控将停止修复并向用户报告。

## Round 4 — 2026-11-28

### 📋 边界复评

📊 总分 9/10

✅ Verdict: PASS

#### 🔴 必须修复

无开放发现。CLQ-REQ-R3-F1 至 F4 均在候选 `a12bad27a978ca7dedec282bde565d11748e4f21` 中核实关闭，且没有新发现。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

第 2 条把持久读写与 CLI 内存投影分开，两条路径都受同一门禁约束，并定义了内存中的身份比较；第 2 条写明了窗口合并规则；确认条件按 `identified`、`current`、至少一个窗口、每窗有证据四项判定，非 `identified` 时 `quota_association` 为 null；显式采样的四种端点组合与额度换算的 `account_changed` 及跨来源缺口规则一致。评审对照了用户的三项决定、Beads 输入、`cli-design.md`、订阅额度探测与订阅账号与套餐辨识两个专题、额度换算契约，以及菜单栏与 Widget 的现有文案，没有发现边界层面的矛盾或未决的产品要求。

#### 📝 总结

评审对象为未跟踪的 `requirements.md`，blob `a12bad27a978ca7dedec282bde565d11748e4f21`，分支 `feature/claude-local-quota` 位于 `2408fc96f0fc575f3cb849f6842abbd2badf2ce8`。复评由 Antigravity Gemini 4 Neon 以 `thought_level` high 冷上下文只读完成，请求号 `v080-claude-local-quota-req-rereview-e11-a3`。主控确认评审后文件没有变化。

完成门禁：NOT_VERIFIED

CEv1 WorkUnit `claude-local-quota:requirements.md`，ContentState `claude-local-quota:requirements.md:state:6eff9b96c05e1752623a258c42b701872650d814aed8fbc68a4df6ed356953be`。scope-contract 与 independent-review 已有通过的证据；format-checks 缺证据，因为本文引用的三份界面文档尚未写出，`check-docs.py` 会报告缺失的本地链接。这三份文档写出、链接检查通过后，补记 format-checks 并重新查询门禁。审定的需求内容不受影响。

## Round 5 — 2026-11-28

### 📋 契约修订复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文只读会话，请求号 `v080-claude-local-quota-t4-rereview-e11-a3`；与文档作者（Claude Code 主控）为不同 harness。
- **Reviewed state**：`requirements.md` blob `364289886f009c98a43419f1dc617e699543652f`。
- **Method**：任务 4 评审发现 需求第 3 条 的文字漏写后台 `/usage` 的限速与补探上限，主控修订后只复评修订部分：限速、补探上限、`resets_at` 的 15 分钟容差、缓存前进的基线、时间差为负、无法匹配的模型行与监听启停；核对与 A4、A5、A10、验收及任务 4 代码的一致性。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

修订内部一致、可以实现，代码已按此实现；结构检查通过。

#### 📝 总结

修订部分审定通过，其余内容沿用先前结论。

完成门禁：NOT_VERIFIED

证据随文档提交后补记。
