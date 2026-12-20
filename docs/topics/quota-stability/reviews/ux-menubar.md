---
status: active
topic: quota-stability
subject: ux/menubar.md
---

# ux/menubar.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：6/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

**QS-R1-F8 · P2 — 420 pt 缺少整区不可用和混合窗口的呈现依据。**
- 位置：`docs/topics/quota-stability/ux/menubar.md:21`。
- 风险：整区不可用时现行模型没有客户端卡，状态无法放在卡标题与窗口之间；同一客户端新旧窗并存时，整卡优先级也没说明哪一行过期。所引保留和未知比例图为 280 pt，420 pt 引用覆盖的是已确认及切号。
- 依据：`internal/desktop/subscription.go:122`、`apps/macos/AgentDeckApp/MenuBarPanelViews.swift:1671`、`docs/topics/quota-stability/ux/menubar.md:31`。
- 建议修复：明确整区状态的现有挂载点和逐窗标记，补 420 pt 的中英文、浅深色及长名称组合标本。
处置：OPEN

**QS-R1-F11 · P2 — 草稿把系统辅助功能及 Tab 导航放进了验收。** `docs/topics/quota-stability/ux/menubar.md:36` 的原生验证范围需排除系统辅助功能和 Tab 导航；保留现行触发权限及 ⌘R 验收。见[需求记录](requirements.md)。
处置：OPEN

#### 🟡 建议改进

无。

#### 🟢 优点

- 可以沿用现有额度卡和顶栏，不依赖 T5 移除的底部服务商摘要或 280 pt 模式。已有 420 pt 引用能作为已确认和账号切换两态的版式依据。
- Claude 的失败投影与较新读数恢复有源码依据；Antigravity 身份到期与窗口撤下是不同的判定，已见归属降级而四窗仍存的合成对照。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，OpenCode `openai/gpt-6.2-sol`，档位 `xhigh`（线程配置回读），请求 `v0110-t7-design-review-01`；作者为 Codex `gpt-6.2-sol`。按版本契约、两张原单、现行源码、原型和已有诊断日志做只读设计评审。
- Reviewed state：分支 `t3/quota-stability-design`；HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`；`requirements.md` `b05272e4d492c70df1e41a7e4031f158dacec515`；`architecture.md` `a90f445f4fe058642f5ab721c82df949ea487fcb`；`ux/menubar.md` `1eb67d453243d448daf4c30f9f75175f61373dbe`；`ux/widget.md` `d9a7cb03b73ed75c3c501f1f1c9df734389f10fb`；`tasks.md` `41a8093fd94ce5d54ceb49e0ba75d881a4fd59bf`。版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。
- 证据：`git hash-object`（五个文件评审前后及版本契约）、`git status`、`git rev-parse HEAD`、`BEADS_ACTOR=opencode agentdeck-bd show`（I1、I2）、`BEADS_ACTOR=opencode agentdeck-bd comments ad-v0-11-0-contract-assemble`、`python3 scripts/check-docs.py` 及 PNG 尺寸核对均退出 `0`。其余为 `rg`、`nl`、`sed`、`cat` 的只读核对。文档检查只证明结构。
- 未覆盖：未重跑 Go／Swift／Xcode 测试，未生成原型、构建 App 或实测 WidgetKit、A8/A9；未读取真实客户端、账号、状态根或 App Group。评审未修改仓库文件，未写 Beads、CEv1 或 Git。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

八张标本均为 420×760。整区失败只见一个占位，无旧卡，混合卡显示五小时 24% 和两个分别标记的旧窗 65%、38%，原读时为 11、15 分钟。中英文浅深色均保留顶部 Provider、刷新和右下 Health，底部无服务商摘要，未见重叠或协议字段。

#### 📝 总结

两张英文混合图的模型名出现省略号，未达到逐字全部可见。按本稿第 23 行及已通过的 T5 `docs/topics/menubar-popover-simplification/ux/menubar.md:21` 判为允许的名称省略。跨度、重置与数字完整，`prototype/src/Popover.jsx:477-510` 保留全称 title。复渲容差见 `docs/topics/quota-stability/ux/widget.md:44`，上限为 0.1% 像素且任一通道差不超过 16。工具没有边缘位置限制，可能放过微小低对比变化。本次实测最大差 1，目视未见状态回归。未把既有单页复渲当作 T5 合入后的回归证明。归档 AGY 工具按 `prototype/tools/antigravity-specimens.mjs:616-620,636-639` 比较全量原型源码，当前源码集与历史快照不同，未执行该历史检查。

评审者与方法：同一 Codex harness 全新冷会话，GPT-6.3 Astra / high，作者为另一模型 GPT-6.2 Sol。只读对照首轮记录、版本契约、现行代码和修订稿，逐项推演反例并目视核验标本。产品决定采用主控转述，未操作 Beads。

Reviewed state：分支 `t3/quota-stability-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交的 `docs/topics/quota-stability/ux/menubar.md` Git blob `63eb58a9ea6c0a8d9a9179a8ed7e81e79dced763`，版本契约 `docs/topics/v0-11-0-contract/tasks.md` blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。

标本身份：`docs/topics/quota-stability/ux/prototype/manifest.json` blob `80c918fa96e3944d5dfbeb2d96de818e24dd2298`，13 张 PNG 已逐一匹配两份 UX 文档列出的 Git blob 和清单 SHA-256。原型源码按 `prototype/src/` 下 main.jsx、Popover.jsx、Readability.jsx、QuotaStabilitySpecimens.jsx、quotaStability.js、quotaStability.css 和 `prototype/tools/quota-stability-specimens.mjs` 排列，blob 依次为 `f046ee3d08cf460b452307ae2a037e9affc0b4e9`、`234f229e8cd40e3d77d7de113270ea1b96fce26a`、`f1020391bb2760cd20cbd935d6b54580cfa6cc1b`、`9c7412244631fb7fa57aa3727a5ae463a7e73200`、`0fa04ee435a397feb2774caeed9ea0921c3ef804`、`98bd83d4ccaf86583ebba81b6797842d6abec4b4`、`4e2c0ffaa1b549b85b75362d386c183cf7deaf76`。

证据：`git hash-object`、`git status --short -uall`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js`（322/322）、`node prototype/tools/quota-stability-specimens.mjs --check`（13/13）均退出 0。检查复用已有单页产物（blob `8251889bfc4226bdfd04eb4ace0dacce26170a5e`），未重建。仅英文浅色不可用图复渲有 29 个像素最大通道差 1。

未覆盖：未运行 Go、Swift、Xcode、App、真实账号、真实状态目录及 App Group、系统 WidgetKit 或版本装配。未写仓库或查询完成门禁。

#### 上轮发现处置

- QS-R1-F8 CLOSED。第 15–23、33–40 行说明整区挂载和逐窗状态并提供双语明暗图。现行空区入口为 `apps/macos/AgentDeckApp/MenuBarPanelViews.swift:1671-1677`，Go 失败返回空客户端见 `internal/desktop/subscription.go:122-124`。
- QS-R1-F11 CLOSED。第 25 行保留入口权限和 ⌘R，系统辅助功能及 Tab 导航不验收。
