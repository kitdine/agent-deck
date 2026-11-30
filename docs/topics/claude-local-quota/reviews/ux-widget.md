---
status: active
topic: claude-local-quota
subject: ux/widget.md
---

# ux/widget.md Review

## Round 1 — 2026-11-28

### 📋 界面框架评审

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode GPT-6.2 Sol，variant high，冷上下文只读，请求号 `v080-claude-local-quota-ux-review-e11-a1`。三份界面文档合并评审，各自给出结论。作者为 Claude Code 主控，原型由 Claude Sonnet 5.5 实现，评审方为不同 harness。
- **Reviewed state**：分支 `feature/claude-local-quota` 位于 `2408fc96f0fc575f3cb849f6842abbd2badf2ce8`；`ux/menubar.md` blob `0b234ce9f0fae8f80ff72e041ed7ca5dc244475f`、`ux/widget.md` blob `083002787d16b855f9adf2dd615a0e5a530e4e80`、`ux/cli.md` blob `da3464ba295b8b7f3dda179447d3c07c4bb01247`；原型 46 个文件的 manifest SHA-256 `136616d0014a6619bf80f167297e3799ffa1734f566902d79c3535b07c4f3a82`，评审方独立复算一致。
- **Method**：打开了全部 37 张标本，并与既有 Codex 标本对照；对照原型源码、需求与既有界面契约；抽查既有夹具数据未变。

#### 🔴 必须修复

- **CLQ-UXW-R1-F1 (P2)** — W2 的 5 小时窗观测较早，medium 与 large 的页脚却显示客户端级时间，违反沿用的「页脚显示最旧已显示窗口」规则。
- **CLQ-UXW-R1-F2 (P2)** — medium 与 large 承诺显示全部窗口，但标本只验证了一个模型；多个模型、长模型名加未确认文案时，固定尺寸可能溢出，没有定义超出时的处置。
- **CLQ-UXW-R1-F3 (P2)** — 没有说明需求第 6 条的「每个显示的窗口」在哪一层判定；small 只显示有证据的 Fable，却显示 `账号未确认`。
- **CLQ-UXW-R1-F4 (P3)** — 短句位置写错：small 与 medium 在倒计时或窗口区之后，只有 large 在块标题；W3 的 large 保留 Codex 时页脚显示读取时间，只有没有可用块时才显示失效原因。

#### 🟢 已满足的部分

Claude 卡片延续了 Codex 的窗口行、倒计时与百分比层级，产品元素均为复用；280 pt 下两条同名 7 天窗符合现有窄宽度规则。

#### 📝 总结

主控逐条核对了评审引用的原型代码与时间数据，发现均成立。处置在下一轮复评前补记。

完成门禁：NOT_VERIFIED

本轮为 FAIL，尚无 CEv1 证据。

#### 处置

- CLQ-UXW-R1-F1 -> repaired in candidate: 原型页脚改为该尺寸实际显示窗口中最旧的观测时间，既有状态渲染不变；W2 的 small 为 `2m`，medium 与 large 为 `3m`；写明旧快照回退到客户端级时间，并重截了标本。
- CLQ-UXW-R1-F2 -> repaired in candidate: 新增 W4 多模型状态 `claudeLocalManyModels`，实测容量：medium 有归属句时上限 3 行、否则 4 行（与现有 `codexPlus` 一致），large 双块时每块 4 行；超出时先留共享窗口，再按用量从高到低选取按模型窗口，不新增提示元素。
- CLQ-UXW-R1-F3 -> repaired in candidate: 写明归属在客户端投影上计算一次、不按尺寸重判；small 消费客户端级的 `attribution_confirmed`，因此只省去的窗口缺证时仍显示 `账号未确认`，与 Codex 一致。
- CLQ-UXW-R1-F4 -> repaired in candidate: 按标本与既有 Widget 契约改正短句位置：small 在重置倒计时之下，medium 在窗口行之下，large 在 Claude 块标题行；W3 的 large 保留 Codex 块并显示读取时间，只有没有可用块时才说明失效原因。

修复候选：`ux/widget.md` blob `546347e52b1415c529e80a1df7a761c45fcd8bc9`，原型 manifest `68296265b17397d5fa521176a5d1169e9e4e0ff55407cc21e2fc5a1eef4f58d9`。

## Round 2 — 2026-11-28

### 📋 界面框架复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode GPT-6.2 Sol，variant high，新的冷上下文会话，请求号 `v080-claude-local-quota-ux-rereview-e11-a1`。
- **Reviewed state**：`ux/menubar.md` blob `68b910e8448cc7ea35f5178fce4f633eee7b5237`、`ux/widget.md` blob `546347e52b1415c529e80a1df7a761c45fcd8bc9`、`ux/cli.md` blob `04b25b833a21b5443a51a41c66c74f4c634a669d`；原型 60 个文件的 manifest `68296265b17397d5fa521176a5d1169e9e4e0ff55407cc21e2fc5a1eef4f58d9`，评审方复算一致。
- **Method**：打开 25 张 PNG 与 3 段 JSON 标本；对照 HEAD 静态渲染 210 组既有用例，产品 HTML 逐字节一致；另行构造边界数据复现问题。

#### 🔴 必须修复

- **CLQ-UXW-R1-F2 (P2)** 仍未关闭：对齐表写「全部窗口」，容量规则写截断；单块 large 只写「可放更多」而原型写死 11；没有验证双块第 5 行与单块越界。
- **CLQ-UXW-R2-F1 (P2)** — 新截断规则也作用于 Codex：给 `codexPlus` 加一个合成的第五窗口后，medium 由 5 行变 4 行，large 总行数由 7 变 6，属于回归。截断应限于 Claude。

#### 🟢 已满足的部分

CLQ-UXW-R1-F1、F3、F4 已关闭；medium 的 3 或 4 行方案，以及共享窗优先、再按用量选模型窗的方案可以接受。

#### 📝 总结

主控核对了评审引用的投影代码与原型行为，发现均成立。处置在下一轮复评前补记。这是本文档的第 2 次修复。

完成门禁：NOT_VERIFIED

本轮为 FAIL，尚无 CEv1 证据。

#### 处置

- CLQ-UXW-R2-F1 -> repaired in candidate: 容量上限与选取移到 `src/quotaRows.js`，只作用于 Claude。用测试专用数据给 `codexPlus` 加 1 个或 9 个窗口，medium 与 large 的 Codex 行与 HEAD 完全相同；同时比较 21 个既有状态的 168 个页面，产品 DOM 无差异。
- CLQ-UXW-R1-F2 -> repaired in candidate: 对齐表与容量规则统一为一条：medium 有归属句时 3 行、否则 4 行，large 双块时 Claude 每块 4 行、单块时 11 行，只作用于 Claude。合成数据实测：双块时 Claude 第 5 行被省去、单块 12 个窗口显示 11 行，均无裁切。
- 另记：探测失败时 Widget 对客户端的处理在原型与原生代码之间不一致，这在本专题之前就存在，已建 Beads `ad-c6cp`，文档写明本专题不改变该规则。

修复候选：`ux/widget.md` blob `6b35668b214c174b9fabe29022db8de3228146a9`，原型 manifest `9741eb82376e737db52726548baaa29010f578e61fee45cb7ef0e4105fd35b62`。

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

- **CLQ-UXW-R3-F1 (P3)** — 状态矩阵 W4 的 large 一格仍写「每个客户端块最多 4 行」，与上限只作用于 Claude 的规则矛盾；原型 README、注释与检查标签有同样措辞。

#### 🟢 已满足的部分

CLQ-UXW-R1-F2 与 CLQ-UXW-R2-F1 已关闭：容量规则统一，只作用于 Claude；Codex 取舍与 HEAD 一致。主控关于 Widget 失败规则保持不变、原有不一致由 `ad-c6cp` 承载的决定可以接受。

#### 📝 总结

主控核对后发现成立。这是本文档的第 3 次修复，达到默认上限。

完成门禁：NOT_VERIFIED

本轮为 FAIL，尚无 CEv1 证据。

#### 处置

- CLQ-UXW-R3-F1 -> repaired in candidate: W4 的 large 一格改为「双块时 Claude 块最多 4 行……Codex 块不受此上限影响」；原型 README、`quotaRows.js` 注释与 `contract.js` 检查名称改为只针对 Claude 块的措辞，行为不变。

修复候选：`ux/widget.md` blob `d8a43cb2912b6509f91b693ac09e8e96675753e4`，原型 manifest `8c41ce93579a1b54efb71af62b68e6b76c8e4db6d27d32ee2608e1d0b3b5adb1`。

## Round 4 — 2026-11-28

### 📋 界面框架复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文会话，请求号 `v080-claude-local-quota-ux-rereview-e11-a4`。
- **Reviewed state**：`ux/menubar.md` blob `394514fd7e2b684197cc03ac4dbb5bb9f886d2af`、`ux/widget.md` blob `d8a43cb2912b6509f91b693ac09e8e96675753e4`、`ux/cli.md` blob `7bc8ad317307e07ccbf05ec882737781dac03ef3`；原型 67 个文件的 manifest `8c41ce93579a1b54efb71af62b68e6b76c8e4db6d27d32ee2608e1d0b3b5adb1`，评审方复算一致。
- **Method**：核对第 3 轮发现的修复；打开新增的英文深色 280 pt 标本；确认原型改动只涉及注释、检查名称与措辞。

#### 🔴 必须修复

无开放发现。CLQ-UXW-R3-F1 已关闭，没有新发现。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

W4 的 large 一格改为只针对 Claude 块的上限，与对齐表和容量规则一致；原型的说明、注释与检查名称同样只针对 Claude，取舍行为不变，Codex 照旧返回全部窗口。

#### 📝 总结

框架阶段的界面审定通过。

完成门禁：NOT_VERIFIED

格式检查要等 `architecture.md` 写出、本文指向它的链接可以解析后才能补记；审定的界面内容不受影响。

## Round 5 — 2026-11-28

### 📋 最终界面复核

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，冷上下文只读，请求号 `v080-claude-local-quota-tasks-review-e11-a1`；与 `tasks.md` 同批评审，各自给出结论。作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`ux/widget.md` blob `5bec7d8152df3472c59d14851fccf6f065b36af4`；原型 68 个文件的 manifest `23c220c8c7ede94e2b51044432d4c49b2e316f08085d0ccc99b392d1fb9e69f7`；架构 blob `b4247e3451ef38769731bca0831d0cc0699d946d`。
- **Method**：本文唯一的改动是第 10 行改为 surface final。核对其余内容与 A4、A6、A13、A15 及原型 `src/quotaRows.js` 的 Claude 容量上限一致。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

Claude 专属的 medium 3/4 行、large 4/11 行上限与先共享窗口、再按用量取按模型窗口的选取顺序与原型一致；数据需求均由架构供给。

#### 📝 总结

最终界面审定通过。

完成门禁：NOT_VERIFIED

格式检查与独立评审证据随设计文档一起补记。

## Round 6 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R6）

📊 总分 5/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，冷上下文只读，请求号 `v080-claude-local-quota-docs-review-e11-a6`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4a9181c2b05cc753ca08ea5986b24001249381b73cdf876f5cae5e2ffbddc3fb`。
- **Method**：同批评审六份文档与原型，每份单独给结论；六份文档评审前后内容一致；文档检查、原型单测 25/25、四态 CLI 标本逐字符比对。

#### 🔴 必须修复

- **CLQ-DOC-R6-F1（P2）**：仍将范围限定为 Claude。
- **CLQ-DOC-R6-F6（P3）**：状态矩阵与数据表缺套餐字段。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

其余内容与已审定状态一致。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R6-F1 -> repaired in candidate: 改为两端同一规则。
- CLQ-DOC-R6-F6 -> repaired in candidate: W1、W2 与数据表补齐 `identity.plan_display`、`current_until`。

## Round 7 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R7）

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：OpenCode `openai/gpt-6.2-sol`，variant high，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a7`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4f7859f65d586248896062d6a79b46cb3dbd47dc7ced3d565a50e8bf12a9eca8`。
- **Method**：核对 R6 闭环；原型单测 33/33，浏览器契约页 190/190，另做身份关联、宽度切换、提示删除三项定向验证。

#### 🔴 必须修复

- **CLQ-DOC-R7-F6（P3）**：套餐空间不足时「截断」与 README 的「省略」不一致。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R7-F6 -> repaired in candidate: 统一为尾部截断。

## Round 8 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R8）

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a8`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `4f6919e7537ea719c19532c99d10b850e87b2359451cc65ca0f08c59837f1b3e`。
- **Method**：核对 R7 闭环；105 个原型文件 Git blob 匹配；文档检查与原型单测 33/33；直接调用百分比函数复现精确半位差异。

#### 🔴 必须修复

- **CLQ-DOC-R8-F6（P3）**：套餐悬停与朗读规格不明。
- **CLQ-DOC-R8-F7（P3）**：实测最大行数要求与任务 7 不一致。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R8-F6 -> repaired in candidate: 写明截断与辅助文本。
- CLQ-DOC-R8-F7 -> repaired in candidate: 任务 7 要求写回。

## Round 9 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R9）

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a9`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`dd66413e` 之上的未提交工作树版本；原型 manifest `1523ccaf4f8ee8ddc706e7730bd7362f1c42de576bae72c8e2865a83167b3d2b`。
- **Method**：核对 R8 闭环；六份文档 SHA-256 与 105 个原型文件 Git blob 匹配；文档检查与原型单测 33/33。

#### 🔴 必须修复

- **CLQ-DOC-R9-F3（P3）**：套餐取值缺完整优先级。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

修复后再评。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-DOC-R9-F3 -> repaired in candidate: 写出规则 1 至 3。

## Round 10 — 2026-11-29

### 📋 统一额度卡契约批量复评（批次 R10）

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a10`；本轮作者为 Claude Code 主控，评审方为不同 harness。
- **Reviewed state**：`ux/widget.md` blob `48b779e036187382ea3204e823c33a9e73a6be1d`；原型 manifest `1523ccaf4f8ee8ddc706e7730bd7362f1c42de576bae72c8e2865a83167b3d2b`。
- **Method**：核对 R9 三项闭环与 Widget 实测行数表（与原生布局测试输出的中英文阈值逐项吻合）；六份文档 SHA-256 匹配；文档检查通过。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

上一批次涉及本文档的发现已按处置逐项核对。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED

## Round 11 — 2026-11-29

### 📋 套餐胶囊与关联共用窗口条件的复评（批次 R11）

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a11`；本轮作者为 Claude Code 主控。评审方执行过一次本地 Codex 记忆关键词搜索，没有命中，结论未使用。
- **Reviewed state**：`ux/widget.md` blob `d5eb4af40cc3dac9f22fb06d235c15d600436437`；原型 manifest `55dc07c03e38d449e9646c662a2de36a514b93b97d1f01b61022e6da56ef589a`。
- **触发原因**：任务 7 第 3 轮评审发现没有窗口时身份侧套餐胶囊与关联文案矛盾；主控裁决两者共用同一条件。本文档：套餐规则 2、3 增加窗口条件；原生小组件没有悬停提示。
- **Method**：六份文档与 105 个原型文件哈希匹配；文档检查通过，原型单测 34/34；核对 Codex 与 Claude 对称、与 A6 及降级表一致。浏览器契约页由主控执行（菜单栏 111/111；小组件 56/64，8 项为既有参数失败）。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

规则在各文档与原型中表述一致。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED

## Round 12 — 2026-11-29

### 📋 批次 R15 复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort low，冷上下文只读，请求号 `v080-claude-local-quota-docs-rereview-e11-a15`；本轮作者为 Claude Code 主控。
- **Reviewed state**：`ux/widget.md` blob `d5eb4af40cc3dac9f22fb06d235c15d600436437`；原型 manifest `ea22c8b849580f5c7c556b54ae74e72f0618849285971d8725cb6f4cf91b4d61`。
- **Method**：哈希匹配，文档检查通过。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

内容与 R11 审定状态相同；同批原型与架构的改动不与本文档冲突。

#### 📝 总结

审定通过。

完成门禁：NOT_VERIFIED
