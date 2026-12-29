---
status: active
topic: quota-stability
subject: ux/widget.md
---

# ux/widget.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R1-F1 · P1 — 已知失效后，新 Widget 时间线仍可显示旧账号。** `docs/topics/quota-stability/ux/widget.md:26` 需区分新建 entry 重读仍有效的旧文件，和系统继续呈现已经交付的画面。见[架构记录](architecture.md)。
处置：OPEN

**QS-R1-F9 · P2 — Widget 四尺寸的新状态未获渲染覆盖。**
- 位置：`docs/topics/quota-stability/ux/widget.md:22`、`docs/topics/quota-stability/tasks.md:21`。
- 风险：Antigravity 支持同代局部写窗，端块标签没有说明如何标识其中单独过期的窗。既有 XL 混合图不能证明新文案可容纳；计划里的 `antigravity-specimens --check` 固定断言三个尺寸，并读取旧归档 manifest。
- 依据：`internal/quota/antigravity_capture.go:408`、`prototype/tools/antigravity-specimens.mjs:249`、`prototype/tools/antigravity-specimens.mjs:621`。
- 建议修复：补 Small 选窗、Medium 多窗、Large 双端与 XL 三端的新组合和逐窗状态，给 T7 场景提供定向检查入口。
处置：OPEN

**QS-R1-F11 · P2 — 草稿把系统辅助功能及 Tab 导航放进了验收。** `docs/topics/quota-stability/ux/widget.md:32` 将系统 VoiceOver 列入 A8/A9，超出本轮验收；可保留进程内语义断言。见[需求记录](requirements.md)。
处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- Antigravity 隔离日志证实身份到期后仍可有四窗，支持将归属与读数呈现分开判断；普通失败也可保留同代窗口的原年龄。
- 已核对真实读取失败可独立降级额度域；草稿区分了 App Group 数据、Widget 新时间线与系统实际交付，保留各 Widget 尺寸的既有语义。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，档位 `xhigh`（线程配置回读），请求 `v0110-t7-design-review-01`；作者为 Codex `gpt-6.2-sol`。按版本契约、两张原单、现行源码、原型和已有诊断日志做只读设计评审。
- Reviewed state：分支 `t3/quota-stability-design`；HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；`requirements.md` `b05272e4d492c70df1e41a7e4031f158dacec515`；`architecture.md` `a90f445f4fe058642f5ab721c82df949ea487fcb`；`ux/menubar.md` `1eb67d453243d448daf4c30f9f75175f61373dbe`；`ux/widget.md` `d9a7cb03b73ed75c3c501f1f1c9df734389f10fb`；`tasks.md` `41a8093fd94ce5d54ceb49e0ba75d881a4fd59bf`。版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。
- 证据：`git hash-object`（五个文件评审前后及版本契约）、`git status`、`git rev-parse HEAD`、`BEADS_ACTOR=opencode agentdeck-bd show`（I1、I2）、`BEADS_ACTOR=opencode agentdeck-bd comments ad-v0-11-0-contract-assemble`、`python3 scripts/check-docs.py` 及 PNG 尺寸核对均退出 `0`。其余为 `rg`、`nl`、`sed`、`cat` 的只读核对。文档检查只证明结构。
- 未覆盖：未重跑 Go／Swift／Xcode 测试，未生成原型、构建 App 或实测 WidgetKit、A8/A9；未读取真实客户端、账号、状态根或 App Group。评审未修改仓库文件，未写 Beads、CEv1 或 Git。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R2-F8 · P2 — XL 把同一来源两个窗口的跨度一起省掉了。**
- 位置及依据：`docs/topics/quota-stability/ux/widget.md:16-22,41`、`docs/topics/quota-stability/ux/prototype/widget-xl-zh-dark.png` 左列。数据见 `prototype/src/quotaStability.js:46-51`。现有 `prototype/src/Widgets.jsx:752-755` 将来源和跨度拼成一个标签，`prototype/src/Readability.jsx:258-266` 与 `prototype/src/readability.css:85-89` 整串省略。
- 风险：Claude and GPT 的五小时行显示「Claude and GPT … 已过期」，周窗显示「Claude and GP… 无百分比」，无法从画面判断分别是哪一窗。重置也都为横线或相对时间，不能替代跨度。允许缩短名称仍需保留分窗依据。现有检查器按状态集合及端槽检查，未验 XL 中状态与可见跨度对应。
- 建议修复：优先保留可辨的 5 小时、7 天短跨度，只缩短来源名，沿用现有三列。更新受影响标本及指纹，按窗口键断言其可见跨度和状态，避免只读 title 或状态集合。

处置：OPEN

[QS-R2-F1、QS-R2-F4](architecture.md) 同时影响 `docs/topics/quota-stability/ux/widget.md:26-30` 的交付边界和健康期撤数表述。处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

Small 选择 57% 周窗并显示上次读数，Medium 四行分开当前、保留、撤数和未报，Large 保留两个端块，XL 保留三端，撤回 Small 无旧数和旧登录。未见协议字段或重叠。

#### 📝 总结

五张图逐一对照。第 44 行写出了复渲容差。工具 `prototype/tools/quota-stability-specimens.mjs:142-160,213-222` 比较整图像素数和最大通道差，未检测差异是否真的落在边缘。交付 PNG 精确验哈希，复渲微小低对比度变化仍可能通过，不能替代逐行检查。

评审者与方法：同一 Codex harness 全新冷会话，GPT-6.3 Astra / high，作者为另一模型 GPT-6.2 Sol。只读对照首轮记录、版本契约、现行代码和修订稿，逐项推演反例并目视核验标本。产品决定采用主控转述，未操作 Beads。

Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/ux/widget.md` Git blob `4bf4f3a7a062458174b1fcf382c2db7829da6698`，版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。

标本身份：`docs/topics/quota-stability/ux/prototype/manifest.json` blob `80c918fa96e3944d5dfbeb2d96de818e24dd2298`，13 张 PNG 已逐一匹配两份 UX 文档列出的 Git blob 和清单 SHA-256。原型源码按 `prototype/src/` 下 main.jsx、Popover.jsx、Readability.jsx、QuotaStabilitySpecimens.jsx、quotaStability.js、quotaStability.css 和 `prototype/tools/quota-stability-specimens.mjs` 排列，blob 依次为 `f046ee3d08cf460b452307ae2a037e9affc0b4e9`、`234f229e8cd40e3d77d7de113270ea1b96fce26a`、`f1020391bb2760cd20cbd935d6b54580cfa6cc1b`、`9c7412244631fb7fa57aa3727a5ae463a7e73200`、`0fa04ee435a397feb2774caeed9ea0921c3ef804`、`98bd83d4ccaf86583ebba81b6797842d6abec4b4`、`4e2c0ffaa1b549b85b75362d386c183cf7deaf76`。

证据：`git hash-object`、`git status --short -uall`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js`（322/322）、`node prototype/tools/quota-stability-specimens.mjs --check`（13/13）均退出 0。检查复用已有单页产物（blob `8251889bfc4226bdfd04eb4ace0dacce26170a5e`），未重建。仅英文浅色不可用图复渲有 29 个像素最大通道差 1。

未覆盖：未运行 Go、Swift、Xcode、App、真实账号、真实状态目录及 App Group、系统 WidgetKit 或版本装配。未写仓库或查询完成门禁。

#### 上轮发现处置

- QS-R1-F1 CLOSED。第 26–30 行分开新 entry、已交付画面和撤回也无法传达的 A8 阻断，末次读后竞态另见 [QS-R2-F1](architecture.md)。
- QS-R1-F9 CLOSED。第 38–42 行四尺寸和撤回图均存在，检查器已实际执行。已出图的 XL 暴露了 QS-R2-F8。
- QS-R1-F11 CLOSED。第 44 行排除系统辅助功能和 Tab 导航。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- 目视核验重出的 XL 标本 `docs/topics/quota-stability/ux/prototype/widget-xl-zh-dark.png`：左列 Antigravity 两个 Claude and GPT 窗口分别以不可压缩的「5 小时」与「7 天」前置短跨度明确区分（`5 小时 Claude an... 已过期 —` 与 `7 天 Claude an... 无百分比 —`），仅省略来源名，与两个 Gemini 窗口及中列 Claude、右列 Codex 均无重叠或跨度截断，页脚「最旧读数 6m前」一致。
- `prototype/tools/quota-stability-specimens.mjs:103-127` 已按 `[data-window-key]` 对 XL 四个 Antigravity 窗口分别校验 `[data-quota-span]` 可见文本、`[data-window-status]` 与文字几何边界，13 张标本全量通过校验且 SHA-256 与 Git blob 与 `docs/topics/quota-stability/ux/widget.md:36-42` 及 `docs/topics/quota-stability/ux/prototype/manifest.json` 完全一致。
- `docs/topics/quota-stability/ux/widget.md:26-30` 已准确同步主控对健康态与降级态的裁定（正常 15／30 分钟周期跨第十分钟不撤数，仅降级旧值受最多十分钟上限约束），并清晰区分新授权、已授权未交付的异步尾段与既有画面重绘滞留。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，不同 harness 的冷会话（Antigravity harness，`Gemini Neon (High)`；作者为 Codex harness `gpt-6.2-sol`）。只读对照前两轮正式评审记录、需求文档、架构修订、原型脚本与目视检查重出的 XL 标本及抽查未变更标本。
- Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/ux/widget.md` Git blob `7fb6cef2ec9c6d072620691f480897e5b7776a43`；标本清单 `docs/topics/quota-stability/ux/prototype/manifest.json` Git blob `da147b411021a9a826b28fe71d4ae9e0a0e94b84`；重出标本 `docs/topics/quota-stability/ux/prototype/widget-xl-zh-dark.png` Git blob `8a62a713759fa80f0440e7e7d8c7780a815191ec`（SHA-256 `b65a142eaf4cfa4e2aa352706cf8fd19aede90c08b01673f5c361d597990bb6a`）。
- 证据命令与退出码：`git rev-parse HEAD`、`git branch --show-current`、`git hash-object`（`ux/widget.md`、`manifest.json` 及全部 5 张 Widget PNG）、`git diff --check`（退出码 `0`）、`python3 scripts/check-docs.py`（退出码 `0`）、manifest 全量 13 图 SHA-256 核对（退出码 `0`，0 不匹配）、`node --test prototype/src/*.test.js`（322/322，退出码 `0`）、`node prototype/tools/quota-stability-specimens.mjs --check`（13/13，退出码 `0`）；另以图片查看能力核验 `widget-xl-zh-dark.png`（高分辨率）及抽查 `widget-medium-zh-light.png`、`widget-small-withdrawn-zh-dark.png`。
- 未覆盖范围：未执行原生 WidgetKit 构建与 Xcode 测试，原生尺寸与系统重绘滞留留待隔离 A8 实测；未修改仓库文件，未写 Beads、CEv1 或 Git。`ux/widget.md:29-30` 所引用的「阻断 A8」验收判据是否需要用户调整，已在主控汇报中单列说明。

#### 上轮发现处置

- `QS-R2-F8` CLOSED。`docs/topics/quota-stability/ux/widget.md:22,41,44` 已改为在 XL 三列为已知跨度保留独立不可压缩文字位（`5 小时`／`7 天`），仅省略来源长名称；重出的 `docs/topics/quota-stability/ux/prototype/widget-xl-zh-dark.png`（blob `8a62a713759fa80f0440e7e7d8c7780a815191ec`）目视确认两行 Claude and GPT 窗口可清晰区分、无重叠与截断，且 `prototype/tools/quota-stability-specimens.mjs:103-127` 按窗键校验可见跨度、状态与几何并通过 13/13 复核。
- `QS-R2-F1` 同步影响 CLOSED。`docs/topics/quota-stability/ux/widget.md:26,28-30` 已与 `docs/topics/quota-stability/architecture.md:93-106` 对齐共享授权锁边界，区分新授权零窗、已授权未交付的异步尾段与已交付画面滞留。
- `QS-R2-F4` 同步影响 CLOSED。`docs/topics/quota-stability/ux/widget.md:26` 已明确健康态沿用正常窗口与证明期限、15／30 分钟周期在第十分钟不撤数，仅失去验证后的同代降级旧值受十分钟上限约束。

## Round 4 — 2026-12-19

### 📋 文档评审

📊 综合评分：10/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- `docs/topics/quota-stability/ux/widget.md:26-30` 将撤回前已封装的旧结果、已交付画面和撤回后新封装分开。撤回成功后，即使旧快照字节仍在，新的授权也必须拒绝该端旧值。恢复必须有绑定新快照的允许收据。
- `docs/topics/quota-stability/tasks.md:134-143` 的两处暂停点能区别上述情况。锁前暂停跨过回读后封装必须零旧窗。解锁后才暂停允许旧结果迟返，随后的新请求仍须零旧窗。双写失败可在原许可到期前见到旧数，到点及之后须拒绝新封装。
- `docs/topics/quota-stability/tasks.md:158-161` 保留两类用户可见后果。双写失败时可能暂见旧值，最长至末次可信校验后十分钟或更早的业务期限。已封装结果可能更晚交付，系统旧画面可能超过十分钟才重绘。系统交付时刻无法确定可以记录观测区间。

#### 📝 总结

- 本轮只因 A8 口径重评。与前次通过的 `7fb6cef2ec9c6d072620691f480897e5b7776a43` 逐行比较，只有第 29–30 行变化。与 `docs/topics/v0-11-0-contract/tasks.md:74`、`docs/topics/quota-stability/architecture.md:74-76,121-132` 一致。健康周期不因第十分钟到来而撤数，系统侧迟返、重绘和取证不足均未被列作应用侧失败。
- 评审者与方法：Codex 同一 harness 全新冷会话，独立复评模型 `gpt-6.3-astra`，档位 `xhigh`，与修复者 `gpt-6.2-sol` 不同。按旧对象差异对照合同、故障矩阵和 `apps/macos/AgentDeckWidget/WidgetTimeline.swift:301-317` 的两条实际入口。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/ux/widget.md` blob `e64bdb773b356c5a31d090fe45e80994063b0137`，`docs/topics/quota-stability/ux/prototype/manifest.json` blob `da147b411021a9a826b28fe71d4ae9e0a0e94b84`，标本清单未变。
- 证据：`git hash-object` 退出 0，`diff -U2` 对照旧 blob 退出 1（上述预期差异）。`python3 scripts/check-docs.py` 与 `git diff --check` 均退出 0。专题尚未跟踪，后者单独不覆盖新增文件，前者包含未跟踪文件的空白检查。
- 未覆盖范围：未重出或重评标本，未运行 WidgetKit、Go 或 Xcode 测试，未接触真实 App Group 或账号。系统辅助功能与 Tab 导航不在验收范围。未查询或写入完成证据。

#### 上轮发现处置

本轮只因 A8 口径重评。该文档此前已通过，第三轮无归属于本文件的开放发现。`QS-R3-F2` CLOSED（关联项）。`docs/topics/quota-stability/architecture.md:114-115,121` 与 `docs/topics/quota-stability/tasks.md:86,97` 已将纯续证从授权独占锁中移出并要求两入口重叠时保留健康读数。

## Round 5 — 2026-12-26

### 📋 任务 8 配套文档评审

📊 综合评分 9/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

OpenCode Sol 独立核对任务 8 的文档变更、用户决定、代码复评和共享协议。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `b720cb6e3caf0020c5327ab8ebf92d0009ddcd8e`。标本清单 SHA-256 为 `1ea053ecaa1ebfe611f6cafec3f2387e27c2ca64acc40600f45d7c4245b4d4a4`。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

- **QS-WP-D1-F4（P3，OPEN）** 路线切回说明（需求第 33、38 行，Widget 第 22、39 行）会让人误以为已经拒绝的旧槽可以恢复。无合格观察时应等待，重新核验并获准发布才可再现原数。
- **QS-WP-D1-F5（P3，OPEN）** 首次发布说明（需求第 60 行，架构第 185 行，Widget 第 39 行）会使验收要求所有失败提示消失。首发只结束旧提示，新稿自身仍可能带有失败状态，须与无窗更新成功区分。

#### 🟢 优点

四尺寸提示位置与同跨度上期来源分行符合原生断言，九张 Widget 标本与批准清单逐张一致。

#### 📝 总结

文档结构、专题检查、任务 8 评审记录校验、差异和空白检查均退出 0。上述语义或记录问题须修订后复核。代码第五轮 PASS 和两处用户关闭的回拨限制保持有效。

## Round 6 — 2026-12-26

### 📋 任务 8 配套文档复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: VERIFIED

Codex Sol max 独立只读复评。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `fb444d358033078c7a59e268cc6bab535d97530a`。核对卡片恢复、提示和等待条件。沿用九张批准标本，清单 SHA-256 为 `1ea053ecaa1ebfe611f6cafec3f2387e27c2ca64acc40600f45d7c4245b4d4a4`。

CEv1 文档摘要 `200324b3ea0711d3937c6e7c141d79eb6461cd7fae0c8620a16842d0e211264a`，独立评审与结构检查两项均通过。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

QS-WP-D1-F4 CLOSED。已拒绝端无合格窗口时继续等待，新允许发布后才可恢复。QS-WP-D1-F5 CLOSED。旧提示随旧数字结束，新稿带有独立失败状态时仍显示更新失败。

#### 📝 总结

本次修订范围内无未决发现。文档结构与专题检查通过。此处不判定系统交付或重绘。
