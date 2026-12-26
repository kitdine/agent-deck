---
status: active
topic: quota-stability
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R1-F5 · P2 — Lane B 包住了一条现行合同回归。**
- 位置：`docs/topics/quota-stability/requirements.md:16`、`docs/topics/quota-stability/architecture.md:39`。
- 风险：已证 Antigravity 比较密钥更换时，Go 返回无窗、有失效原因的无键候选；已有带键投影的暖态协调器拒收，旧账号可以继续留在双端。现行合同已要求发布失效并撤窗，这个修复无需决定 D1–D3。
- 依据：`internal/desktop/subscription_antigravity.go:44`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:3476`、`docs/specs/cli-design.md:3779`。
- 建议修复：单列现行合同回归，记录 Lane A 处置或与 T7 的交付边界；保留两张原单各自的 Lane B 验收。这条路径不能据此认定为历史 I2 根因。
处置：OPEN

**QS-R1-F11 · P2 — 草稿把系统辅助功能及 Tab 导航放进了验收。**
- 位置：`docs/topics/quota-stability/requirements.md:42`、`docs/topics/quota-stability/ux/menubar.md:36`、`docs/topics/quota-stability/ux/widget.md:32`、`docs/topics/quota-stability/tasks.md:74`。
- 风险：原生验收把永久排除的系统辅助功能验证和本轮排除的 Tab 导航当成必做步骤，也容易把这项排除误读为对现行按钮权限的修改。
- 依据：`.agent-instructions/project-rules.md:484` 和本轮评审边界。
- 建议修复：从原生验收删除这两类步骤；保留按钮的现行权限、进程内语义断言与合成触发，继续验收独立的 ⌘R。
处置：OPEN

#### 🟡 建议改进

**QS-R1-F12 · P3 — D1–D3 已批准，文档仍将其列为前置阻塞。**
- 位置：`docs/topics/quota-stability/requirements.md:27`。
- 风险：后续评审和任务派发可能继续将已定的产品规则视为待决，或者把产品批准误作车道批准。
- 依据：Beads `ad-v0-11-0-contract-assemble` 的产品决定评论确认 2026-12-19 已选三项推荐；I1、I2 原单的车道记载仍为待定。
- 建议修复：将“有界宽限、分别标识、Widget 旧值最多十分钟”写成有效契约并同步四份依赖文档，车道与原型就绪状态单列。
处置：OPEN

#### 🟢 优点

- 两张原单分别验收。Claude 原单有 `parse_failed/missing_line` 记录，缺原始响应及同期双端坏帧；Antigravity 合成时间线在身份截止后一瞬仍有四窗，只有归属从 `current/confirmed` 转为 `last_read/unconfirmed`。草稿没有把这些观察认定为两张原单的历史清窗根因。
- 把整区读失败用作两张原单的共用反例，符合版本契约。已提交的非法设置可使 Go 额度整区不可用而不改其他域，普通未提交 WAL 写者不能据此认作历史清窗根因。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，档位 `xhigh`（线程配置回读），请求 `v0110-t7-design-review-01`；作者为 Codex `gpt-6.2-sol`。按版本契约、两张原单、现行源码、原型和已有诊断日志做只读设计评审。
- Reviewed state：分支 `t3/quota-stability-design`；HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；`requirements.md` `b05272e4d492c70df1e41a7e4031f158dacec515`；`architecture.md` `a90f445f4fe058642f5ab721c82df949ea487fcb`；`ux/menubar.md` `1eb67d453243d448daf4c30f9f75175f61373dbe`；`ux/widget.md` `d9a7cb03b73ed75c3c501f1f1c9df734389f10fb`；`tasks.md` `41a8093fd94ce5d54ceb49e0ba75d881a4fd59bf`。版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。
- 证据：`git hash-object`（五个文件评审前后及版本契约）、`git status`、`git rev-parse HEAD`、`BEADS_ACTOR=opencode agentdeck-bd show`（I1、I2）、`BEADS_ACTOR=opencode agentdeck-bd comments ad-v0-11-0-contract-assemble`、`python3 scripts/check-docs.py` 及 PNG 尺寸核对均退出 `0`。其余为 `rg`、`nl`、`sed`、`cat` 的只读核对。文档检查只证明结构。
- 未覆盖：未重跑 Go／Swift／Xcode 测试，未生成原型、构建 App 或实测 WidgetKit、A8/A9；未读取真实客户端、账号、状态根或 App Group。评审未修改仓库文件，未写 Beads、CEv1 或 Git。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

I1、I2 分开验收，明确历史根因的证据边界。已证密钥变化的暖态撤回作为独立合同恢复，未误归到历史 I2。

#### 📝 总结

第 22–35 行给出同代保留、逐窗提示和降级上限。十分钟约束可授权的旧值，不能允许已知换号后跨账号复用。双写失败且旧允许记录仍可读已明确阻断 A8，符合 `docs/topics/v0-11-0-contract/tasks.md:39,49,74`。需求可通过，架构中的健康期撤数和发布顺序仍须修复，不能据此认定专题通过。

评审者与方法：同一 Codex harness 全新冷会话，GPT-6.3 Astra / high，作者为另一模型 GPT-6.2 Sol。只读对照首轮记录、版本契约、现行代码和修订稿，逐项推演反例并目视核验标本。产品决定采用主控转述，未操作 Beads。

Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/requirements.md` Git blob `43d9d254ed0958f0394ee9a616c33ecb148ff92a`，版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。

证据：`git hash-object`、`git status --short -uall`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js`（322/322）、`node prototype/tools/quota-stability-specimens.mjs --check`（13/13）均退出 0。

未覆盖：未运行 Go、Swift、Xcode、App、真实账号、真实状态目录及 App Group、系统 WidgetKit 或版本装配。未写仓库或查询完成门禁。

#### 上轮发现处置

- QS-R1-F5 CLOSED。第 15–18 行按 2026-12-19 用户决定（主控转述，文档引评论 `a058a7c9-0224-53bd-bbfd-2c79239fbfef`）保留两个 Lane B，`docs/topics/quota-stability/tasks.md:95-98` 单列合同恢复，不另开 Lane A。
- QS-R1-F11 CLOSED。第 42 行保留 ⌘R 和合成按钮，排除系统辅助功能及 Tab 导航。
- QS-R1-F12 CLOSED。第 27–35 行把 D1–D3 列为有效规则，引用主控转述的用户产品决定，独立于车道判定。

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

- `docs/topics/quota-stability/requirements.md:35,41` 以应用能验证的撤回、回读和新封装划分责任。双写失败时保留期限仍受更短的读数及归属证明约束，系统残留画面另记。
- 对照 `docs/topics/v0-11-0-contract/tasks.md:74` 和 `docs/topics/quota-stability/architecture.md:74-76,121-132`，十分钟从 App 确认失效起约束可写时的撤回回读，降级时限制旧值授权。健康且仍合格的 5、15、30 分钟周期沿原期限显示。菜单栏确认失效立即撤旧，来源分类与逐窗宽限不变。
- `docs/topics/quota-stability/tasks.md:134-143,158-161` 将期限前残留和已封装画面迟返、重绘分别交给发布说明，后者可能超过十分钟。

#### 📝 总结

- 本轮只因 A8 口径重评。与前次通过的 `43d9d254ed0958f0394ee9a616c33ecb148ff92a` 逐行比较，只有第 35 行 D3 改动。该处与版本契约一致。Claude 否决实现边界的发现归入架构与任务。
- 评审者与方法：Codex 同一 harness 全新冷会话，独立复评模型 `gpt-6.3-astra`，档位 `xhigh`，与修复者 `gpt-6.2-sol` 不同。使用 Git 旧对象差异、契约对照及故障时序推演。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/requirements.md` blob `df4bd7aa32d124d4ebce6eaf7bcf31ea5a5216bd`，版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `783fd0e48a7a84f0231b0d4aa15d1bdec1c5b305`。
- 证据：`git hash-object` 退出 0，`diff -U2` 对照旧 blob 退出 1（上述预期差异）。`python3 scripts/check-docs.py` 与 `git diff --check` 均退出 0。专题尚未跟踪，后者单独不覆盖新增文件，前者包含未跟踪文件的空白检查。
- 未覆盖范围：未重评其余需求、菜单栏设计或标本，未做原生验收、真实账号读取、Go 或 Xcode 测试。未查询或写入完成证据。

#### 上轮发现处置

本轮只因 A8 口径重评。该文档此前已通过，`QS-R3-F1`、`QS-R3-F2`、`QS-R3-F3` 均未指向本次变化的需求段落。

## Round 5 — 2026-12-26

### 📋 任务 8 配套文档评审

📊 综合评分 9/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

OpenCode Sol 独立核对任务 8 的文档变更、用户决定、代码复评和共享协议。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `ea5eae557823847fb9fd9be519d1fbc09db5f65f`。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

- **QS-WP-D1-F4（P3，OPEN）** 路线切回说明（需求第 33、38 行，Widget 第 22、39 行）会让人误以为已经拒绝的旧槽可以恢复。无合格观察时应等待，重新核验并获准发布才可再现原数。
- **QS-WP-D1-F5（P3，OPEN）** 首次发布说明（需求第 60 行，架构第 185 行，Widget 第 39 行）会使验收要求所有失败提示消失。首发只结束旧提示，新稿自身仍可能带有失败状态，须与无窗更新成功区分。

#### 🟢 优点

按端沿用、核验失败后保数去名、同号无窗不恢复及 A8 系统验收边界清楚。

#### 📝 总结

文档结构、专题检查、任务 8 评审记录校验、差异和空白检查均退出 0。上述语义或记录问题须修订后复核。代码第五轮 PASS 和两处用户关闭的回拨限制保持有效。

## Round 6 — 2026-12-26

### 📋 任务 8 配套文档复评

📊 综合评分 10/10

✅ Verdict: PASS
Completion gate: VERIFIED

Codex Sol max 独立只读复评。HEAD `3e00fe059458a6cf192a50010ad8df559b082a75`，文档 blob `6e9ebff48d38b98989fd6db2c57f9442cbf9cbad`。核对路线恢复条件和 A8 更新提示，复用同一候选的五项检查。

CEv1 文档摘要 `a3568b8e573b3cc8852b354fdd4136078ec7c1f9faca5bcc39311a837e8c1c76`，独立评审与结构检查两项均通过。

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 优点

QS-WP-D1-F4 CLOSED。路线切回不复活已拒绝旧槽，合格观察重新核验并获准发布后才恢复数字。QS-WP-D1-F5 CLOSED。无窗更新成功清除旧提示，首次获准发布由新稿自身结果接管。

#### 📝 总结

本次修订范围内无未决发现。文档结构与专题检查通过。此处不判定系统交付或重绘。
