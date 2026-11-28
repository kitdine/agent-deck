---
status: active
topic: claude-local-quota
subject: ux/menubar.md
---

# ux/menubar.md Review

## Round 1 — 2026-11-28

### 📋 界面框架评审

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode GPT-6.2 Sol，variant high，冷上下文只读，请求号 `v080-claude-local-quota-ux-review-e11-a1`。三份界面文档合并评审，各自给出结论。作者为 Claude Code 主控，原型由 Claude Sonnet 5.5 实现，评审方为不同 harness。
- **Reviewed state**：分支 `feature/claude-local-quota` 位于 `2408fc96f0fc575f3cb849f6842abbd2badf2ce8`；`ux/menubar.md` blob `0b234ce9f0fae8f80ff72e041ed7ca5dc244475f`、`ux/widget.md` blob `083002787d16b855f9adf2dd615a0e5a530e4e80`、`ux/cli.md` blob `da3464ba295b8b7f3dda179447d3c07c4bb01247`；原型 46 个文件的 manifest SHA-256 `136616d0014a6619bf80f167297e3799ffa1734f566902d79c3535b07c4f3a82`，评审方独立复算一致。
- **Method**：打开了全部 37 张标本，并与既有 Codex 标本对照；对照原型源码、需求与既有界面契约；抽查既有夹具数据未变。

#### 🔴 必须修复

- **CLQ-UXM-R1-F1 (P2)** — L4 的可见行只显示 `claude_team`，第二个安全原值只在悬停提示与朗读名中；需求第 7 条要求显示两个安全原值。
- **CLQ-UXM-R1-F2 (P2)** — L2 的来源规则把 StatusLine 捕获时间与缓存的读取时间比较；需求第 2 条以缓存的 `fetchedAtMs` 为观测时间，卡头应取合并后最新窗口的观测时间与来源。
- **CLQ-UXM-R1-F3 (P2)** — 没有说明本地来源不可用回到旧路径、`/usage` 失败被较新有效缓存取代、零窗口、身份到期时的归属展示，也没有区分额度过期与身份到期。

#### 🟢 已满足的部分

Claude 卡片延续了 Codex 的窗口行、倒计时与百分比层级，产品元素均为复用；280 pt 下两条同名 7 天窗符合现有窄宽度规则。

#### 📝 总结

主控逐条核对了评审引用的原型代码与时间数据，发现均成立。处置在下一轮复评前补记。

完成门禁：NOT_VERIFIED

本轮为 FAIL，尚无 CEv1 证据。

#### 处置

- CLQ-UXM-R1-F1 -> repaired in candidate: 原型的登录套餐行同时显示 `claude_team · default_claude_team`，只在显示两个原值时允许换行，不新增组件；420 与 280 pt 测量无溢出；补了英文 280 pt 标本。文档 L4 随之改写。
- CLQ-UXM-R1-F2 -> repaired in candidate: 改为卡头取合并后观测时间最新的窗口的来源与时间，缓存窗口按 `fetchedAtMs`；补了获取、捕获、读取时间交错的例子，并写明 L2 标本数据的成因。
- CLQ-UXM-R1-F3 -> repaired in candidate: 新增「其他情形的归属」表，覆盖本地来源不可用、`/usage` 失败被更新缓存取代或未被取代、零窗口、身份到期与额度过期；区分了额度过期与身份到期；数据需求补上卡头来源与时间、过期、失败取代，以及失效后原因取值的统一。

另补了 L5 多模型状态 `claudeLocalManyModels` 的菜单栏标本。修复候选：`ux/menubar.md` blob `68b910e8448cc7ea35f5178fce4f633eee7b5237`，原型 manifest `68296265b17397d5fa521176a5d1169e9e4e0ff55407cc21e2fc5a1eef4f58d9`（60 个文件）。

## Round 2 — 2026-11-28

### 📋 界面框架复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode GPT-6.2 Sol，variant high，新的冷上下文会话，请求号 `v080-claude-local-quota-ux-rereview-e11-a1`。
- **Reviewed state**：`ux/menubar.md` blob `68b910e8448cc7ea35f5178fce4f633eee7b5237`、`ux/widget.md` blob `546347e52b1415c529e80a1df7a761c45fcd8bc9`、`ux/cli.md` blob `04b25b833a21b5443a51a41c66c74f4c634a669d`；原型 60 个文件的 manifest `68296265b17397d5fa521176a5d1169e9e4e0ff55407cc21e2fc5a1eef4f58d9`，评审方复算一致。
- **Method**：打开 25 张 PNG 与 3 段 JSON 标本；对照 HEAD 静态渲染 210 组既有用例，产品 HTML 逐字节一致；另行构造边界数据复现问题。

#### 🔴 必须修复

- **CLQ-UXM-R1-F3 (P2)** 仍未关闭：失败或本地来源中断后保留窗口的归属仍有误。
- **CLQ-UXM-R2-F1 (P2)** — 失败矩阵把「没有更新的缓存」写成必然未确认；现行投影区分解析失败（无窗口）与普通探测失败（保留旧窗口），超时或文件暂时不可读不会抹去已存窗口的同账号证据。需要分开两类失败、按实际窗口与身份计算归属，并补一个失败到替代的标本。

#### 🟢 已满足的部分

CLQ-UXM-R1-F1、F2 已关闭。

#### 📝 总结

主控核对了评审引用的投影代码与原型行为，发现均成立。处置在下一轮复评前补记。这是本文档的第 2 次修复。

完成门禁：NOT_VERIFIED

本轮为 FAIL，尚无 CEv1 证据。

#### 处置

- CLQ-UXM-R1-F3 / CLQ-UXM-R2-F1 -> repaired in candidate: 「其他情形的归属」改为分别列出本地来源暂时不可用、普通探测失败保留窗口、解析失败无窗口、失败后被更新数据取代四种情形；归属按实际显示的窗口与身份计算，保留的缓存窗口带其证据。原型新增 L6 `claudeLocalUsageFailedRetained`：失败行 `探测失败` / `probe failed` 与已确认的归属同时出现，并有中英文标本。

修复候选：`ux/menubar.md` blob `85f4e98c40f08dd510676de5b838a137ad3ce5f7`，原型 manifest `9741eb82376e737db52726548baaa29010f578e61fee45cb7ef0e4105fd35b62`（66 个文件）。

## Round 3 — 2026-11-28

### 📋 界面框架复评

📊 总分 9/10

✅ Verdict: FAIL

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，冷上下文只读，请求号 `v080-claude-local-quota-ux-rereview-e11-a3`。先前同一复评派给 OpenCode（请求号 `v080-claude-local-quota-ux-rereview-e11-a2`），在给出结论前遇到 ChatGPT 用量上限，没有结果，不计为评审轮次。
- **Reviewed state**：`ux/menubar.md` blob `85f4e98c40f08dd510676de5b838a137ad3ce5f7`、`ux/widget.md` blob `6b35668b214c174b9fabe29022db8de3228146a9`、`ux/cli.md` blob `5ed2325bc53d140763ccb7223384516b8bc58dd5`；原型 66 个文件的 manifest `9741eb82376e737db52726548baaa29010f578e61fee45cb7ef0e4105fd35b62`，评审方复算一致。
- **Method**：打开新增标本与 JSON/文本标本；独立用 0、1、5、9、15 个合成 Codex 窗口核对 Codex 取舍与 HEAD 一致；扫描 27 个原型状态，确认 21 个既有状态未受影响；核对主控的两项决定可接受。

#### 🔴 必须修复

无。

#### 🟡 建议改进

- **CLQ-UXM-R3-F1 (P3)** — 窄宽度一节的测量计数仍是 40，没有计入新增的 L6；L6 只有 420 pt 浅色标本，没有 280 pt 的测量结论。第 1 节表中 L6 排在 L5 之前。

#### 🟢 已满足的部分

CLQ-UXM-R1-F3 与 CLQ-UXM-R2-F1 已关闭：两类失败分开，保留窗口的归属按实际窗口与身份计算；L6 标本显示 `探测失败` 与已确认的归属同时出现。

#### 📝 总结

主控核对后发现成立。这是本文档的第 3 次修复，达到默认上限。

完成门禁：NOT_VERIFIED

本轮为 FAIL，尚无 CEv1 证据。

#### 处置

- CLQ-UXM-R3-F1 -> repaired in candidate: 原型对 L6 在中英文、浅深色、420 与 280 pt 的 8 个组合做了测量与严格几何检查，全部通过，并补了英文深色 280 pt 标本；窄宽度一节的计数改为 52，第 1 节表中 L6 移到 L5 之后。

修复候选：`ux/menubar.md` blob `394514fd7e2b684197cc03ac4dbb5bb9f886d2af`，原型 manifest `8c41ce93579a1b54efb71af62b68e6b76c8e4db6d27d32ee2608e1d0b3b5adb1`（67 个文件）。

## Round 4 — 2026-11-28

### 📋 界面框架复评

📊 总分 9/10

✅ Verdict: FAIL

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文会话，请求号 `v080-claude-local-quota-ux-rereview-e11-a4`。
- **Reviewed state**：`ux/menubar.md` blob `394514fd7e2b684197cc03ac4dbb5bb9f886d2af`、`ux/widget.md` blob `d8a43cb2912b6509f91b693ac09e8e96675753e4`、`ux/cli.md` blob `7bc8ad317307e07ccbf05ec882737781dac03ef3`；原型 67 个文件的 manifest `8c41ce93579a1b54efb71af62b68e6b76c8e4db6d27d32ee2608e1d0b3b5adb1`，评审方复算一致。
- **Method**：核对第 3 轮发现的修复；打开新增的英文深色 280 pt 标本；确认原型改动只涉及注释、检查名称与措辞。

#### 🔴 必须修复

无。

#### 🟡 建议改进

- **CLQ-UXM-R4-F1 (P3)** — 窄宽度一节写「全部 52 个新状态用例」。按文档的 6 个菜单栏状态各 8 个组合应为 48，文档没有说明另外 4 个用例从何而来。

#### 🟢 已满足的部分

CLQ-UXM-R3-F1 已关闭：L6 的位置与标本清单一致；新增的英文深色 280 pt 标本没有裁切、重叠或溢出；L6 的 8 个组合有测量与严格几何检查结论。

#### 📝 总结

主控核对：原型工作者的报告中，52 是菜单栏与 Widget 两个界面新状态用例的合计，主控误写成了菜单栏的计数，发现成立。本文档已用完三次修复的默认上限，主控停止自行修复，把剩余发现交给用户决定。

完成门禁：NOT_VERIFIED

本轮为 FAIL。

#### 处置

- CLQ-UXM-R4-F1 -> repaired in candidate: 2026-11-28 用户在本线程允许第 4 次修复。窄宽度一节改为「菜单栏的 48 个新状态用例（L1 至 L6 共 6 个状态，各 8 个组合）」，并注明连同 Widget 的新状态用例，原型共测 52 个。

修复候选：`ux/menubar.md` blob `1d6fe53131e78c4b9fcd349d129ce8724aa84a3b`，原型 manifest `8c41ce93579a1b54efb71af62b68e6b76c8e4db6d27d32ee2608e1d0b3b5adb1` 不变。

## Round 5 — 2026-11-28

### 📋 界面框架复评

📊 总分 9/10

✅ Verdict: FAIL

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文会话，请求号 `v080-claude-local-quota-ux-menubar-rereview-e11-a5`。
- **Reviewed state**：`ux/menubar.md` blob `1d6fe53131e78c4b9fcd349d129ce8724aa84a3b`，原型 manifest `8c41ce93579a1b54efb71af62b68e6b76c8e4db6d27d32ee2608e1d0b3b5adb1`，评审方复算一致。

#### 🔴 必须修复

无。

#### 🟡 建议改进

- **CLQ-UXM-R4-F1 (P3)** 仍未关闭：菜单栏计数已核实为 48；但同一句保留的合计 52 意味着 4 个 Widget 用例，无法从仓库中对上。

#### 🟢 已满足的部分

菜单栏的 48 个用例（6 个状态，各 8 个组合）可以核实；除该句之外，文档自第 4 轮以来没有其他变化。

#### 📝 总结

发现成立：52 来自原型工作者的临时报告，不是仓库内可核实的事实。

完成门禁：NOT_VERIFIED

本轮为 FAIL。

#### 处置

- CLQ-UXM-R4-F1 -> repaired in candidate: 按评审给出的修法删去「连同 Widget 的新状态用例，原型共测 52 个」，只保留可核实的 48 个菜单栏用例。这是用户 2026-11-28 允许的第 4 次修复针对的同一发现，未另起修复轮次。

修复候选：`ux/menubar.md` blob `4b3939af2e4ca7829f15352f4c15887aecb623ed`。

## Round 6 — 2026-11-28

### 📋 界面框架复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，冷上下文只读，请求号 `v080-claude-local-quota-arch-review-e11-a1`（与架构评审合并派发，本文档单独给出结论）。
- **Reviewed state**：`ux/menubar.md` blob `4b3939af2e4ca7829f15352f4c15887aecb623ed`，原型 manifest `8c41ce93579a1b54efb71af62b68e6b76c8e4db6d27d32ee2608e1d0b3b5adb1`。

#### 🔴 必须修复

无开放发现。CLQ-UXM-R4-F1 已关闭：窄宽度一节只报告可核实的 48 个菜单栏用例。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

文档其余部分与第 4、5 轮的审定状态一致。

#### 📝 总结

框架阶段的菜单栏界面审定通过。

完成门禁：NOT_VERIFIED

格式检查证据与其他文档一起补记。

## Round 7 — 2026-11-28

### 📋 最终界面复核

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，冷上下文只读，请求号 `v080-claude-local-quota-tasks-review-e11-a1`；与 `tasks.md` 同批评审，各自给出结论。作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`ux/menubar.md` blob `066d83df9bbd1de0df35e3bc01f46d70e924cc7b`；原型 68 个文件的 manifest `23c220c8c7ede94e2b51044432d4c49b2e316f08085d0ccc99b392d1fb9e69f7`；架构 `architecture.md` blob `b4247e3451ef38769731bca0831d0cc0699d946d`。
- **Method**：只核对最终界面对齐带来的改动：第 10 行改为 surface final；L3 行与原生门控一致、行 d 依赖 A13；失效后重置次数原因按 A9 统一为 `not_reported`。对照 A9、A13 与更新后的 L3 中英文标本。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

L3 标本不显示额度侧套餐行与官方重置次数行，显示新登录与行 d；没有残留的占位或框架阶段的请求；没有超出对齐范围的增删。

#### 📝 总结

最终界面审定通过。

完成门禁：NOT_VERIFIED

格式检查与独立评审证据随设计文档一起补记。
