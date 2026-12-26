---
status: active
topic: quota-stability
subject: quota-widget-presentation
---

# 任务 8 额度小组件展示评审

五轮均针对 `t3/quota-stability-design` 的 HEAD `3e00fe059458a6cf192a50010ad8df559b082a75` 加各轮非文档补丁。指纹为含新增文件的 `git diff HEAD -- . ':!docs'` 经 `git hash-object --stdin` 计算的值。路径相对 `apps/macos/`。评审包含显示、旧额度过渡及相应的共享快照读写，不改变任务 6 的文件格式和授权协议。系统交付由任务 10 验收。

## Round 1 — 2026-12-25

### 📋 任务评审

📊 综合评分 7.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

OpenCode Sol 独立评审，指纹 `51969aea7ca1465276e92815a04be999d9e2c46a`。检查两条授权读取路径、原生渲染和时间边界。

#### 🔴 必须修复的问题

- **QS-WP-R1-F1（P2，原 P2-1）** `AgentDeckWidget/WidgetTimeline.swift`。同次启动内回拨墙钟可使已经转为上期的窗口重显本期进度。要保证不可逆须补时间锚，交用户裁定。
- **QS-WP-R1-F2（P2，原 P2-2）** `AgentDeckWidget/WidgetViews.swift`。Small 的长来源名可挤掉完整跨度，须优先保留已知跨度。

#### 🟡 建议改进

- **QS-WP-R1-F3（P3）** 同一视图的英文 XL 同跨度上期行可只剩省略号，来源无法区分。须给来源独立可读空间。

#### 🟢 优点

合同三组 XCTest 138 项通过，独立变异 9 项均被断言捕获，448 张重生成图与原图一致。

#### 📝 总结

首轮不通过。用户决定 XL 来源移至第二行，并在新版首次发布前沿用升级前数字。异步回调解锁后的交付时序留给任务 10。

## Round 2 — 2026-12-26

### 📋 修复复评

📊 综合评分 7/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

Codex Sol 冷会话复评，指纹 `992ed93984d36e9774b528db4e7bd84d8aa31563`。核对四尺寸布局和升级过渡，独立探针复现以下问题。

#### 🔴 必须修复的问题

- **QS-WP-R2-F1（P2）** `AgentDeckShared/AppGroupSnapshotStore.swift`。Codex 首发清掉仍登录的 Claude 旧数。沿用应逐端截止。
- **QS-WP-R2-F2（P2）** 同一读取路径。只选 Codex 且其首稿写失败时，其他端的拒绝提前结束 Codex 沿用。拒绝只应影响相应端。
- **QS-WP-R2-F3（P2）** `AgentDeckShared/WidgetSnapshotPublisher.swift`。确认换号至主提交前仍可读旧账号额度。须在新身份可见前拒绝旧稿。

#### 🟡 建议改进

- **QS-WP-R2-F4（P3）** `AgentDeckWidget/WidgetDomain.swift`。旧归属未确认仍显示账号与套餐。须保数去名并明确未确认。

#### 🟢 优点

QS-WP-R1-F1 按用户决定关闭，不增时间锚，保留回拨限制。QS-WP-R1-F2、QS-WP-R1-F3 已关闭，Small 保留跨度，XL 来源置于第二行，原生宽度检查通过。

QS-WP-R1-F1 CLOSED。用户选择「不修，关闭」，见 Beads `ad-v0-11-0-contract-assemble` 评论 `f1f7671e-0cfb-5faf-b8c1-570410bada67`。

#### 📝 总结

XCTest 149 项、SwiftPM 266 项通过，四个新增反例仍须修复。

## Round 3 — 2026-12-26

### 📋 修复复评

📊 综合评分 8/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

Codex Sol 在冻结副本复评，指纹 `d22516434a58429bf7e1153b9759a64f2afdcc7c`。检查逐端首发、换号、拒绝及冷读。

#### 🔴 必须修复的问题

- **QS-WP-R3-F1（P2）** `AgentDeckShared/AppGroupSnapshotBytes.swift`。新版核验已失败但还没有新窗，旧数仍附旧账号和套餐。须将本次失败作用于沿用记录。

#### 🟡 建议改进

- **QS-WP-R3-F2（P3）** `AgentDeckShared/AppGroupSnapshotStore.swift`。拒绝收据写失败、待写拒绝已生效时，App 冷读仍带旧数。须按与小组件相同的已决定端集合过滤。

#### 🟢 优点

QS-WP-R2-F1、QS-WP-R2-F2 已关闭，首发和拒绝分别按端生效。QS-WP-R2-F3 已关闭，异号先拒绝再写主文件。QS-WP-R2-F4 已关闭，旧记录自身已有未确认事实时保数去名。逐项由原探针与仓库回归对照。

#### 📝 总结

两项新发现开放。用户另要求沿用期间的更新失败提示与首发后保持一致。

## Round 4 — 2026-12-26

### 📋 修复复评

📊 综合评分 7.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

Codex Sol 在冻结副本复评，指纹 `36083466144a4056da8bbcdfb858b6e233e14941`。定向 XCTest 165 项、SwiftPM 273 项通过。独立探针另复现三项。

#### 🔴 必须修复的问题

- **QS-WP-R4-F1（P2）** `AgentDeckShared/WidgetSnapshotPublisher.swift`。另一写者占用租约时收到的核验失败丢失，同号无窗后继续署名。须暂存证据并限定旧记录和有效发表位置。

#### 🟡 建议改进

- **QS-WP-R4-F2（P3）** `AgentDeckShared/AppGroupSnapshotBytes.swift`。历史身份 Pro 误撤额度侧 Plus。须区分当前有效变化和历史观察。
- **QS-WP-R4-F3（P3）** 同处旧身份截止判定。主文件时间回拨到截止点前可使旧署名与套餐再现。用户决定关闭，不加时间锚，列为已知限制。

#### 🟢 优点

QS-WP-R3-F1 已关闭，实际失败后旧读数保留并去名。QS-WP-R3-F2 已关闭，冷读同样排除待拒绝端。更新失败提示按端生效，重启后保留，成功后清除。

#### 📝 总结

按用户决定只修 F1、F2。第五轮限定为本次修复及直接回归，新发现仅单一故障可触发的 P1 或 P2 阻塞。

## Round 5 — 2026-12-26

### 📋 修复复评

📊 综合评分 9.5/10

✅ Verdict: PASS
Completion gate: VERIFIED

CEv1 `quota-stability:quota-widget-presentation` 的独立评审与 L2 定向验证均通过，内容摘要 `cfb6f83b3b8dff1527fbe61bf65567d9b081534f336b49abf4e179cf9f70a21f`。文档与真实交付另验。

Codex GPT-6.3 Astra medium 独立冷会话复评。原实现及修复由 Claude Code 完成，OpenCode 接续核对证据，未再改代码。评审起止指纹均为 `e23ec0d8c2ea04b35435885ec5f84423fa4b31d1`。只读核对源码、正式回归断言及同候选探针与测试日志。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- **QS-WP-R4-F1 已关闭。** `AgentDeckShared/WidgetSnapshotPublisher.swift:110–120,302–329` 在争用时检查发表位置并暂存逐端修订。重取租约后仅修改匹配旧窗与掩码的记录。实持租约后同号无窗，两入口均保留 82、57，去掉账号及套餐，提示未确认。收据 80 拒绝报告 79、接受 81。正常同号、异窗、异号和后继授权稿均有对照。
- **QS-WP-R4-F2 已关闭。** `AgentDeckShared/AppGroupSnapshotBytes.swift:244–288` 优先使用额度侧套餐。身份回退要求当前有效，原额度套餐存在时还须晚于其观察时刻。历史 Pro 保留 Plus，当前有效变化清掉旧套餐，账号和数字不受影响。
- **QS-WP-R4-F3 按用户决定关闭。** 回拨导致旧署名再现仍可复现。原探针混合批次退出 1，六条失败断言均属这一用例。其余三个 R4 探针通过，包括沿用期间更新失败、重启保留及按端清除。

QS-WP-R4-F3 CLOSED。用户选择「修①②，③关闭」，见 Beads `ad-quota-stability-quota-widget-presentation` 评论 `3061bd12-f07d-521c-8d3b-79a31b01e0b5`。

#### 📝 总结

复用本轮候选的 `t7_xctest` 三组 WidgetTimelineTests、WidgetPresentationTests、WidgetCopyTests 共 166 项及 `t7_swift` 274 项，均零失败。23 项变异均由行为断言捕获，变异日志借副本对照关联候选，仅作辅助证据。复评没有重跑套件。未发现新增单一故障 P1/P2，未改变任务 6 共享格式、授权、撤回或故障槽协议。争用时暂存仅限同一发布器进程，下一次写成前退出可丢失；不据此推断真实安装、App Group、系统交付和重绘结果。
