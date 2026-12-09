---
status: historical
topic: antigravity-support
subject: agy-statusline
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-statusline

## Round 1 — 2026-12-02

### 📋 代码评审报告：Antigravity 被动 StatusLine（Slice 4）

📊 综合评分 70/100

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

- **T4-R1-F1** `[P1]` [antigravity_capture.go:222](../../../../../internal/quota/antigravity_capture.go#L222) — 暂停期间入场的帧最先返回时可以误判换号。隔离夹具先让账号 A 建立代次 0 和两个窗口，再切至 `route_unknown` 并记录账号 B 的入口。恢复个人路由后先处理这份 B 帧，实测提交成功，代次变为 1，失效原因为 `context_changed`，窗口清空。架构要求重新开放水位以前入场的帧保留原身份和额度数据。[架构 §4.2](../architecture.md#42-白名单窗口与账号代次)
  - **处置** `-> open`，由 `ad-antigravity-support-t4` 承接。先重验并建立开放水位，再由符合水位的新帧确认账户变化。回归覆盖暂停帧第一个返回、保留账号 A 及两窗、开放以后新 B 帧仍能换号。

#### 🟢 已核验范围

- 冷启动评审使用 Codex `gpt-6.2-astra`、`high`。单个隔离探针通过仓库 Go runner 复现上述失败。按规则早停，余项仍待独立核验。
- `OpenExisting` 保留双参数签名，被动捕获使用带截止时间的 `OpenExistingCurrent`。先前的六包实施验证通过 136 个顶层和 129 个子测试，兼容、隔离 E2E、JSON 合同、vet、构建和隐私检查均通过。
- 评审绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 个候选产品路径和 SHA-256 `b12b618ccebffc6cd8c3143af25a89410013dd42cb7893947bd0a2915310e114`。真实 G2/G4 由操作者验收。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 2 — 2026-12-02

### 独立复评结果

📊 综合评分 70/100

✅ 结论: FAIL

- **T4-R1-F1** 已关闭。已持久关闭门禁时，最先返回的暂停帧只重开门禁并保留原身份、代次和额度窗口。冷启动探针也验证了缺身份帧不提交，可比帧只重开，随后新帧可以正常推进代次。[回归](../../../../../internal/quota/antigravity_statusline_test.go#L127)
- **T4-R2-F1** `[P1]` -> open `ad-antigravity-support-t4`。持久门禁仍为 open 时，CLI 入场尚未核对原生路由。隔离探针先以 A 建立代次 0 和两窗，再让只读查询确认 `route_unknown`。B 帧在此时入场，stdin 读取期间恢复个人路线。原托管配置保持有效，实际捕获结果为代次 1、窗口 0、`context_changed`。需要在读取输入前绑定原生路由资格，发布前继续核对当前设置、路由、所有权、代次及水位。回归应在真实 CLI 入口验证暂停帧和恢复后的合格新帧。[CLI 入场](../../../../../cmd/agentdeck/quota_capture.go#L60) · [发布门禁](../../../../../internal/quota/antigravity_capture.go#L63) · [架构 §4.2](../architecture.md#42-白名单窗口与账号代次)

Codex `gpt-6.2-astra`、`high` 冷启动复评。指定回归与冷启动探针通过，CLI 入场探针退出 1。复现后早停，余项继续待独立核验。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`，38 个路径，SHA-256 为 `4032b53add9b89ffa16ee551bad891ac26eed2720384a0ed7ed2379302384218`。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 3 — 2026-12-02

### 独立复评结果

📊 综合评分 70/100

✅ 结论: FAIL

- **T4-R1-F1** 保持关闭。已关闭的门禁由先返回的暂停帧重新开放，A 的身份、代次和两窗保留。
- **T4-R2-F1** 已关闭。持久门禁仍开放而入场路由未知的 B 帧，在 stdin 读取期间恢复路由后仍保留 A 的完整状态。原命令逐字节透传一次。恢复后新入场的 B 进至代次 1，后续帧写入 B 的额度。
- **T4-R3-F1** `[P1]` -> open `ad-antigravity-support-t4`。合格 B 帧换号后窗口清空，但 B 的身份在原密钥仍匹配时有效。替换隔离夹具的密钥后，底层判定 `current=false, replaced=true`，实际只读 quota 仍返回 `identified/current`、旧遮罩登录和非空 `projection`。已有 `quota_context` 使投影在本机密钥核验前提前返回。应先核验密钥，再返回已失效的投影。已证实更换时复用 `identity_key_reset` 分支，撤下旧身份。保留同一密钥下已证实的 B 身份。[只读投影](../../../../../internal/desktop/subscription_antigravity.go#L43) · [架构 §4.2](../architecture.md#42-白名单窗口与账号代次)

Codex `gpt-6.2-astra`、`high` 冷启动复评。五包定向、隔离 SQLite 隐私哨兵和隐私脚本通过。独立只读投影探针退出 1，复现后早停。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 产品路径，SHA-256 `d78e92d6a8810f6af0a9cf205b91237544a8c9b81b1592d6e069fe32ea5562f6`。真实 G2/G4 仍属操作者验收。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 4 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1、T4-R2-F1** 保持关闭。
- **T4-R3-F1** 已关闭。匹配密钥下，换号后 B 的已确认身份仍可显示。有效替换密钥撤下身份和投影，原因为 `identity_key_reset`，SQLite 未变。密钥缺失时只降级为 `last_read`，不推断替换，原 `context_changed` 保留。[CLI 回归](../../../../../cmd/agentdeck/quota_antigravity_test.go#L302)
- **T4-R4-F1** `[P2]` -> open `ad-antigravity-support-t4`。隔离 CLI 先捕获原生顺序 `first=11, second=22`，再仅更新 `second=23`。JSON 实际返回 `[23, 11]`，预期 `[11, 23]`。缺席的 first 观测时间仍正确。帧内序号 0 覆盖 second 的持久序号 1，随后由哈希窗口键打破平局。应在同代窗口合并时保留未接纳窗口的相对位置与年龄，同时保存本帧接纳窗口的相对顺序。[写入](../../../../../internal/quota/store.go#L159) · [读取排序](../../../../../internal/quota/store.go#L350) · [架构 §4.2](../architecture.md#42-白名单窗口与账号代次)

Codex `gpt-6.2-astra`、`high` 冷启动复评。指定密钥回归退出 0，窗口顺序探针退出 1。复现后早停。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 产品路径和 SHA-256 `9d0980b6fc52e097a3cad8b26e0762d1b7f71c6c7e758759073e5b03b3f9ff48`。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 5 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1、T4-R2-F1、T4-R3-F1** 保持关闭。
- **T4-R4-F1** 已关闭。定向合并测试通过，缺席及拒收窗口保留原顺序和精确观测时间。真实 CLI 的隔离探针读回 `[11, 23]`，第一窗时间逐字相同。[合并回归](../../../../../internal/quota/antigravity_statusline_test.go#L333)
- **T4-R5-F1** `[P2]` -> open `ad-antigravity-support-t4`。先持久化 `route_unknown`，只读 quota 返回 0 窗及 revision 14。仅恢复原生个人路线后，第二次只读返回 2 窗及同一 revision 14。当前分支仅在本地受阻时比较持久原因，漏掉恢复方向。只读恢复输出应使用 `projection=null`，直到写路径提交恢复并推进版本。[投影比较](../../../../../internal/desktop/subscription_antigravity.go#L39) · [架构 §4.1](../architecture.md#41-静态门禁与投影)

Codex `gpt-6.2-astra`、`high` 冷启动复评。定向合并退出 0，独立 CLI 探针在新阻断退出 1，之后早停。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 产品路径和 SHA-256 `4a9fe8381d0c0a4e3d9b681abefac077bc24bff725a48a401d579afc32a3239c`。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 6 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R4-F1** 保持关闭。换号后确认密钥更换的 CLI 回归退出 0。
- **T4-R5-F1** 已关闭。持久暂停返回 revision 11、零窗。仅恢复配置时显示两窗且 `projection=null`，SQLite 仍为 revision 11、`route_unknown`、`blocked`。有效捕获提交后，SQLite 与 CLI 均为 revision 12。两条路由回归退出 0。
- **T4-R6-F1** `[P2]` -> open `ad-antigravity-support-t4`。隔离 CLI 在 revision 12 返回两窗、身份 `current`、归属已确认。仅移走夹具密钥后，身份正确降为 `last_read`、归属未确认，CLI 仍返回 revision 12，SQLite 未变。缺少本机密钥导致的临时投影变化应返回 `projection=null`，同时保留 `last_read` 和窗口。[只读实现](../../../../../internal/desktop/subscription_antigravity.go#L53) · [架构 §4.1](../architecture.md#41-静态门禁与投影) · [投影排序](../../../../topics/subscription-account-identity/architecture.md)

Codex `gpt-6.2-astra`、`high` 冷启动复评。独立缺失密钥探针退出 1，复现后早停。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 产品路径和 SHA-256 `cfb629270e3ef944398b89a9d8fadecd63019e9e629eba71911bffcd64566ebe`。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 7 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R5-F1** 保持关闭。
- **T4-R6-F1** 已关闭。缺失或不可用的密钥保留两窗与遮罩身份，降为 `last_read`，撤下归属和投影版本。复原密钥重新显示已确认 Credits 和持久版本。三次读取期间 SQLite 仍为 revision 11、代次 0、门禁 open 和两窗。三项指定回归和独立 CLI 探针通过。
- **T4-R7-F1** `[P2]` -> open `ad-antigravity-support-t4`。同账号 Credits 证据已存时，仅禁用所有普通窗口，SQLite 仍保留同代 Credits 证据和观测时间。只读 JSON 返回零窗却丢失 Credits 状态及来源，文本也跳过 Credits。零窗提前返回覆盖了独立摘要要求。修复范围限于读取和显示，保留缺钥、换钥及失效上下文的抑制。[只读投影](../../../../../internal/desktop/subscription_antigravity.go#L78) · [文本渲染](../../../../../cmd/agentdeck/quota.go#L116) · [CLI 契约](../ux/cli.md#2-额度访问和显示) · [架构 §4.4](../architecture.md#44-唯一主动入口)

Codex `gpt-6.2-astra`、`high` 冷启动复评。定向验证两次退出 0，零窗 Credits 探针退出 1，复现后早停。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 产品路径和 SHA-256 `a8ca03a64a4bd04590d8dedaa74099abf6604c49caa933fd0215187eb514efd7`。Credits 来自隔离 SQLite 夹具。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 8 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R6-F1** 保持关闭。缺钥、换钥、路由暂停及恢复定向回归均退出 0。
- **T4-R7-F1** 已关闭。禁用两个普通窗口后，JSON 与文本仍保留已证 Credits 的状态和来源。独立隔离探针还验证缺钥、换钥及阻断路由仍隐藏 Credits，连续读取未改 SQLite 或投影版本。
- **T4-R8-F1** `[P2]` -> open `ad-antigravity-support-t4`。全新隔离状态根仅启用读取并选中 Antigravity，StatusLine 同意为 false、身份行数为 0。只读 quota 正确返回 `never_probed` 和零窗，却生成带 `freshness=last_read` 与原生来源的身份对象。已审定标本要求 `identity=null`。应使用身份读取的存在标志，保留已有身份且缺钥时的 `last_read`。[JSON 标本](../ux/prototype/cli-transcripts.txt#L43) · [身份投影](../../../../../internal/desktop/subscription_identity.go#L91)

Codex `gpt-6.2-astra`、`high` 冷启动复评。零窗 Credits 定向及独立探针退出 0，首次读取断言退出 1，复现后早停。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 产品路径，SHA-256 `2d8aa4fa98206df0fd1916cd73a6b5c57fdc6dc8dcf06a8b0db1eab36c6ec628`。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 9 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R7-F1** 保持关闭。
- **T4-R8-F1** 已关闭。首次只读返回 `identity=null`。有身份记录时，缺钥回归仍保留 `last_read`。[CLI 回归](../../../../../cmd/agentdeck/quota_antigravity_test.go#L350)
- **T4-R9-F1** `[P2]` -> open `ad-antigravity-support-t4`。在 Gemini API key 路线下开启读取并选中 Antigravity，未同意 StatusLine。仅把原生配置改为 `{}`，首次个人路线只读正确返回空身份、`never_probed` 和零窗，却沿用 revision 3。SQLite 读取前后均为 revision 3、门禁 blocked、零窗和零身份，尚无提交的个人路线观测。当前代码把本地和持久原因都为空当成已提交的路线。须区分初始设置产生的版本和已有路线观测。[CLI 标本](../ux/prototype/cli-transcripts.txt#L46) · [架构 §4.1](../architecture.md#41-静态门禁与投影) · [投影比较](../../../../../internal/desktop/subscription_antigravity.go#L25)

Codex `gpt-6.2-astra`、`high` 冷启动复评。指定回归及三包定向通过，独立首次投影版本断言退出 1，复现后早停。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 产品路径，SHA-256 `7ccec7c39ae9fb258ce9dbcdc14a24d7c593f30a41762b1c94b377f6a17e990e`。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 10 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R8-F1** 保持关闭。
- **T4-R9-F1** 已关闭。首次只读识别个人路线返回空投影版本和空身份，SQLite 水位不变。确认个人路线后，即使零窗也有已提交版本，成功捕获随后推进版本。临时路由恢复、缺钥及零窗 Credits 回归同批通过。[CLI 回归](../../../../../cmd/agentdeck/quota_antigravity_test.go#L350)
- **T4-R10-F1** `[P2]` -> open `ad-antigravity-support-t4`。隔离夹具保留托管 `statusLine` 字节及指纹，仅恢复原生个人路线。SQLite 仍为 `blocked`、`confirmed_generation=-1`、revision 10，`desktop quota-settings` 已报告 `effective_capture=true`。首个恢复帧仅重开门禁并推进至 revision 11，保留 30% 窗口。下一帧才接受 50%。需在 Settings 的同一只读快照判断持久门禁及当前代确认，再结合现有路线、同意、所有权和指纹。预览更新不应写入数据库。[设置预览](../../../../../cmd/agentdeck/quota_statusline_control.go#L126) · [架构 §4.3](../architecture.md#43-控制面与被动捕获)

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。三条定向 CLI 回归及构建退出 0，保留托管原始字节的独立预览探针退出 1。复现后早停。绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`，38 产品路径，SHA-256 `59ed9a6831e4907a79b4f4d15206b6fe4b1b7a2a9b870910b145e9e9d91a669c`。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 11 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **T4-R1-F1 至 T4-R9-F1** 保持关闭。
- **T4-R10-F1** 已关闭。设置与持久门禁来自同一只读事务。隔离 CLI 保留托管原始字节，持久暂停和临时路线恢复时预览均为 false。当前代次及开机水位的实际重开使其变为 true。原 30% 窗口及观测时间保留到下一帧接纳 50%。
- 过期代次、过期开机标识、未达到单调水位及缺失门禁仍为 false，安全撤回可用。写保留锁期间，预览和额度查询成功且保持数据库和配置字节一致。原 StatusLine 值逐字节恢复，Claude 捕获预览保持有效。[设置快照](../../../../../cmd/agentdeck/quota_statusline_control.go#L93) · [持久门禁](../../../../../internal/quota/antigravity_gate.go#L17)

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。五包定向通过 88 个顶层、90 个子测试，无跳过。隔离 E2E、GUI JSON 契约、独立 CLI 探针、CLI 构建及隐私检查均退出 0。未发现新阻断。

候选绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、38 个产品路径和 SHA-256 `888f9d7579043e3851e6c2af61c568e3437942ed2a5461fc9029eeaf0d1b6f43`。真实 G2/G4 由操作者按后续验收执行。

- **Completion gate**: `NOT_VERIFIED`。本候选已有独立复评与契约证据，交付测试证据未通过。

#### 交付验证

以上述 38 个产品路径为准，交付 Worker 的全量 Go 与六包定向竞态运行均退出 1。全量结果为 26 包通过、4 包失败、2 包无测试。定向复现了桌面快照金标与 `selected_clients` 输出差异、固定时钟前订阅快照的断言失败，以及封闭原因集合由 7 项增至 11 项后的断言失败。`TestRefreshWriteCutoff` 三个子项在候选上失败，导出的 HEAD 对照五个子项通过，差异原因待确认。

四项竞态运行中的捕获测试在 `-p 1` 和原截止时间下通过。Go 未报告数据竞争。性能夹具的子扫描在候选和导出的 HEAD 均退出 1。修复范围为已批准契约下的夹具、原因集合、写入截止时间差异及隔离运行条件。修复后的候选需独立复评和交付验证。

## Round 12 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R10-F1** 维持关闭。已核对它们受本次写入修复影响的路径。
- **T4-R12-F1** `[P2]` -> open `ad-antigravity-support-t4`。限时写入只依赖 `ctx.Err()` 拦截迟到的提交。真实 SQLite WAL 探针使用虚拟单调时钟，在写入回调中将 20ms 截止推进至 21ms，且取消通知尚未送达。探针退出 1，观测到一次过期 `COMMIT` 和一条已持久化的探针记录。按原单调截止点在取得事务后及发出 `COMMIT` 前拒绝逾期写入。预期返回 `WriteUnresolved`、`context.DeadlineExceeded`、零次提交及零条探针记录。[限时写入](../../../../../internal/quota/identity_write.go#L25) · [被动捕获预算](../architecture.md#43-控制面与被动捕获)
- 关闭了旧刷新路径的清理回归。五个刷新截止子项通过，已取得或可能取得事务时回滚并恢复 `busy_timeout`，清理失败时丢弃连接。四份金标仅增加 `selected_clients`，保留原客户端记录和时钟前固定断言。11 项封闭原因值和顺序通过定向验证。

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。`scripts/run-go-test.sh -p 1` 三包定向运行退出 0，17 个顶层测试与 30 个子测试全部通过。独立限时提交探针退出 1，复现后早停。性能夹具需要本地 Unix socket。真实时钟的捕获竞态用例仍有超时，全量与竞态交付证据待结算。G2/G4 属于操作者验收。

候选绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、44 个产品路径和 SHA-256 `d1540e2ad8d6fb25f96960cc46cc2f6d9da67326956d728dfe9d0653a7b7fe70`。

- **Completion gate**: `NOT_VERIFIED`。独立复评发现限时提交阻断，交付验证待修复后执行。

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 13 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R10-F1** 保持关闭。影响范围及既有证据已核对，当前金标与 11 项原因词表仍符合契约。
- **T4-R12-F1** 已关闭。真实 WAL 夹具在 `BEGIN` 前、事务取得后、回调后和提交准备期间跨过截止点。四例均返回 `WriteUnresolved` 和 `context.DeadlineExceeded`，无 `COMMIT` 和持久化探针行，写锁可重新获取。旧刷新截止测试的五个子项通过。[截止回归](../../../../../internal/quota/refresh_write_test.go#L344)
- **T4-R13-F1** `[P2]` -> open `ad-antigravity-support-t4`。真实 WAL 探针在 40ms 限时事务的清理期间跨过单调截止 1ms，取消通知仍待送达。限时 PRAGMA 跨线后，`ROLLBACK` 在逾期 1.008ms 时发出。回滚跨线后，`PRAGMA busy_timeout=731` 在逾期 1.012ms 时发出。两例均成功执行并复用了物理连接，探针行均为 0。沿用原单调截止时间，在每条清理语句前后核验预算。到期时停止清理 SQL 并丢弃连接。[清理路径](../../../../../internal/quota/identity_write.go#L47) · [被动捕获预算](../architecture.md#43-控制面与被动捕获)

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。截止、清理共用 deadline、旧刷新及清理失败定向检查退出 0，4 个顶层及 13 个子测试通过。独立 `GODEBUG=asyncpreemptoff=1` 的 SQLite 清理探针退出 1，两个子项复现阻断，随后早停。全量和竞态仍是交付验证范围，G2/G4 属于操作者验收。

候选绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、44 个产品路径和 SHA-256 `60e14c62525230b1009f81aa96cdd40fde935a24f5d17bc344061a527f559ea7`。

- **Completion gate**: `NOT_VERIFIED`。清理跨越截止点的阻断待修复及独立复评。

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 14 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R10-F1、T4-R12-F1** 保持关闭。四个逾期写入用例均无 `COMMIT` 和持久化探针行，写锁可重新获取。
- **T4-R13-F1** 已关闭。缩短忙限、回滚及恢复忙限三个实际语句分别跨过单调截止时，清理均停止并丢弃连接，探针行不落库且写锁释放。预算内的回滚和恢复仍共用原截止并复用干净连接，旧刷新保留独立清理预算。[清理截止回归](../../../../../internal/quota/refresh_write_test.go)
- **T4-R14-F1** `[P2]` -> open `ad-antigravity-support-t4`。真实 SQLite WAL 探针在 40ms 预算内发出 `COMMIT`，在 SQLite 已提交后的原生 WAL 回调中越过截止并等到取消通知。原生驱动返回 `context deadline exceeded`，限时写入返回 `WriteUnresolved`，另一连接可取得写锁并读到 1 条已提交探针记录。清理阶段无额外 SQL。需区分已落库的提交与被截止或实际失败的提交，保留提交前的单调截止检查、原忙限和连接清理约束。[写入结果](../../../../../internal/quota/identity_write.go) · [驱动取消处理](../../../../../vendor/modernc.org/sqlite/stmt.go#L109) · [架构 §4.3](../architecture.md#43-控制面与被动捕获)

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。五条定向回归经项目测试包装器退出 0，5 个顶层测试、16 个子测试通过。真实 WAL 提交结果探针退出 1，复现后早停。全量与相关竞态仍待最终候选验证，G2/G4 属于操作者验收。

候选绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、44 个产品路径和 SHA-256 `fbeb48cdfc61183b7f9b5cb5545892d4ac1a1c95b763d1607855733637ed9994`。

- **Completion gate**: `NOT_VERIFIED`。限时提交结果的阻断待修复及独立复评。

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 15 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R1-F1 至 T4-R10-F1、T4-R12-F1、T4-R13-F1** 保持关闭。
- **T4-R14-F1** 已关闭。原生 WAL 回调在提交已落库后跨过截止，调用方报告 `WriteCommitted`，第二连接看到一行。原生 `SQLITE_INTERRUPT(9)` 报告 `WriteUnresolved`，第二连接看到零行。两种情形均可重新取得写锁。[提交结果回归](../../../../../internal/quota/refresh_write_test.go)
- **T4-R15-F1** `[P2]` -> open `ad-antigravity-support-t4`。真实 WAL 使用默认 1,000 帧自动检查点。检查点首个主库写入跨过原截止点且原写入上下文已超时后，仅恢复 COMMIT 取消信号的对照没有发出新的主库页写入，WAL 为 `1,111 / 0`。当前候选在截止后又启动 1,105 次主库页写入，WAL 为 `1,111 / 1,111`。两组均已持久化探针行并释放写锁，差异发生于 COMMIT 附带的 PASSIVE 检查点。需在保留原生提交结果的同时，约束限时捕获检查点使用原预算。[COMMIT 路径](../../../../../internal/quota/identity_write.go#L94) · [架构 §4.3](../architecture.md#43-控制面与被动捕获)

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。六条定向回归退出 0，6 个顶层测试和 19 个子测试通过。独立 WAL 对照退出 1，2 个顶层测试中 1 通过、1 失败，6 个子项中 5 通过、1 失败。失败项复现截止后回填，随后早停。全量与竞态、主机 IPC 性能、G2/G4 分别保留在各自验收范围。

候选绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、44 个产品路径和 SHA-256 `8b8518e78508af8652705dc1566f9ecc09974ace18520d4ecd815af1d185cb6e`。

- **Completion gate**: `NOT_VERIFIED`。自动检查点截止行为待修复和独立复评。

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 16 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **T4-R1-F1 至 T4-R10-F1、T4-R12-F1 至 T4-R14-F1** 保持关闭。提交回调触发后注入 WAL 写入错误，原生 `SQLITE_IOERR_WRITE(778)` 及被取消掩盖的结果均为 `WriteUnresolved`。独立连接读取零行并可重新取得写锁。
- **T4-R15-F1** 已关闭。默认 1,000 帧阈值下，在首次主库页写入后让原上下文到期。脱离取消的对照在截止后又启动 1,105 次页写入。当前普通与 perftrace 连接均启动 0 次，报告 `WriteCommitted`，独立连接均读取 1 条持久记录。预算内的对照在截止前完成 1,106 页回填，恢复忙限并复用连接。[限时提交与清理](../../../../../internal/quota/identity_write.go) · [追踪连接适配](../../../../../internal/store/perf_tx.go)
- 最后一个物理连接关闭时发生的回填独立于 `COMMIT` 内的自动检查点。当前候选与可取消对照关闭时均回填 1,106 页。perftrace 继续记录原生驱动的返回值，取消掩盖成功时样本保持 `rollback` 标签，额度层按提交证据报告成功。

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。`scripts/run-go-test.sh -p 1 ./internal/quota ./internal/store` 定向检查退出 0，14 个顶层与 34 个子用例通过。真实 WAL 的独立探针在修正隔离记录和追踪标签后通过，覆盖首个检查点页写入后截止、正常检查点、两类失败结果和最后连接关闭对照。G2/G4 属于操作者验收。

候选绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、45 个产品路径和 SHA-256 `b1c7495865a76d7e9dd3bd99e4bfa8ef1b43fe0c9994decab811cf0263432b7d`。

- **Completion gate**: `NOT_VERIFIED`。独立复评和契约两项证据有效，`implementation-tests` 待通过。

#### 交付验证

上述 45 路径候选的全量 Go 运行退出 1，29 包通过、1 包失败、2 包无测试。唯一失败 `TestUsageSignalsAndSessionShowReadTheSameSafeDerivation` 在 `session scan` 后调用 `usage signals`，SQLite schema 探针返回 `probe source changed`。本轮未确定变化的文件及写入者。

六包定向竞态在 `GOMAXPROCS=2 -race -p 1` 下退出 1，5 包通过。四条历史捕获时限用例均通过。唯一失败 `TestAntigravityQuotaShowsCreditsWithoutOrdinaryWindows` 首次捕获后得到 `never_probed` 和零窗口。保留原时限及断言的单用例竞态诊断退出 0。未检测到 `DATA RACE`。相关 vet、CLI 构建、格式、差异、空白与隐私检查通过。交付修复先定位扫描后的文件变化和捕获失败阶段，再复验受影响范围。

#### 交付夹具修复

隔离对照确认后台扫描仍持有 `scan.lock`，并把主库从 4,096 字节写至约 676 KB。schema 探针随后正确报告来源变化。复用已有的扫描检查点等待，覆盖 `usage signals` 派生对照、会话活动和压缩 rollout 三个曾在常规运行中失败的夹具。三个夹具保留原报告命令及断言。仅在注入延时下失败的其他测试另行保留原测试目的和范围。

Credits 夹具在竞态模式下的真实采集耗时为 134.8–195.5ms。人工延时使原 CLI 夹具按设计丢弃采集，复现空窗口。修复用受管捕获入口建立两次已提交的测试状态，给该夹具单独的有界上下文，然后通过实际 CLI 读取 JSON 和文本。初始两窗、Credits 及禁用后的零窗断言保留。生产捕获仍使用 200ms，原 CLI 捕获测试继续覆盖该路径。

## Round 17 — 2026-12-02

### 独立复评结果

📊 综合评分 85/100

✅ 结论: FAIL

- **T4-R17-F1** `[P2]` -> open `ad-antigravity-support-t4`。压缩 rollout 夹具在同一状态根顺序运行 `usage scan` 和 `session scan`。新增等待让前一轮同时完成会话索引，后续 `session scan` 返回 `sources: 0, documents: 0, skipped: 1`。首次会话扫描的 `documents: 1` 断言因此失败。为两个首次扫描使用各自的状态根，并在会话状态根完成检查点后进行原搜索和活动断言。[压缩 rollout 夹具](../../../../../cmd/agentdeck/rollout_test.go)
- `usage signals` 派生对照和会话活动夹具通过。两处扫描等待均发生在首个读命令之前。Credits 的两窗到零窗、JSON 和文本输出通过。真实 CLI 的路由恢复和 Claude 转发捕获回归通过，生产与 WAL 发现维持既有关闭处置。[同步屏障](../../../../../cmd/agentdeck/scanruntime_test_helper_test.go) · [Credits 夹具](../../../../../cmd/agentdeck/quota_antigravity_test.go)

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。定向 CLI 命令退出 1，5 个顶层通过、1 个顶层失败、1 个子项通过。范围限于四个测试文件。`agentdeck-perf` 绑定夹具语料和生产 CLI 构建，测试源码增量未改变其验证输入。

候选绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、48 个产品路径和 SHA-256 `fb6b214d0f5502db2aa2c78b809d24a5df30324549ed62d33f2c3bb6230c3ad8`。

- **Completion gate**: `NOT_VERIFIED`。压缩 rollout 夹具待独立复评，交付测试待验证。

#### 下一步指令

修复：antigravity-support / agy-statusline

## Round 18 — 2026-12-02

### 独立复评结果

📊 综合评分 100/100

✅ 结论: PASS

- **T4-R17-F1** 已关闭。独立状态根分别证实 `usage scan` 首次导入一项、`session scan` 首次索引一篇。同步等待完成后，会话搜索命中 `zipcliprompt`，活动输出包含 `shell_command`。两个状态根的清理等待均先于 HOME 恢复及临时目录删除。[压缩 rollout 夹具](../../../../../cmd/agentdeck/rollout_test.go)
- Round 17 已通过的其余三个夹具沿用逐文件一致性及定向证据。Round 16 的生产与 WAL 发现保持关闭。与 Round 16 候选相比，仅四个 `cmd/agentdeck` 测试文件有变化。性能夹具的语料绑定、生产 CLI 构建和其他包的测试输入均一致，之前通过的 29 个普通包和五个定向竞态包可复用其包级结果。

Codex `gpt-6.2-sol`、`xhigh` 冷启动复评。`scripts/run-go-test.sh -p 1 ./cmd/agentdeck -run '^TestCLICompressedRolloutUsageAndSessionIndex$'` 退出 0，1 项通过，无失败或跳过。验证使用隔离 HOME 和本地 IPC。G2/G4 属于操作者验收。

候选绑定 `HEAD=7a5a34fe996c03f31be4e2335d44079f3ed58575`、48 个产品路径和 SHA-256 `b31f856058a7a04834f4869af7b6d8785973e5c4eb7858a2d6f2b0603bfe9dae`。

- **Completion gate**: `VERIFIED`。上述 48 路径候选的独立复评、契约及实现测试三项证据均有效。

#### 交付验证

Go 1.27.4 和 Apple Clang 21.0.0 下，`scripts/run-go-test.sh -p 1 ./cmd/agentdeck` 退出 0，522 个顶层测试和 521 个子项通过，4 个既有跳过。`GOMAXPROCS=2` 的 CLI 定向竞态退出 0，42 个顶层测试和 34 个子项通过。四个捕获时限和三个扫描夹具均命中并通过，未检测到数据竞争。CLI vet、隐私、空白、格式及候选差异检查退出 0。

普通验证由上述 CLI 整包和 Round 16 的 29 个通过包组成，另有两个包无测试。定向竞态由上述 CLI 结果和 Round 16 的五个通过包组成。复用证据限定于内容和工具链匹配的范围。CLI 构建沿用生产字节一致的结果。G2/G4 属于操作者验收。
