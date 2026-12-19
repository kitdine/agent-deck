---
status: historical
retired: 2026-12-19
topic: macos-widget-readability
subject: contract-closure
---

# Widget 稳定契约评审

## Round 1 — 2026-12-11

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 独立评审。基线 `8db4f2fd`，两份 CLI 规格的完整差异 SHA-256 为 `b468bebf03c650139fda584aad31505ec566cdd3e8368d1fd1fe6da6e1994cbb`。评审未给数值评分。检查了规格、专题约束和实际入口；涉及卡片种类、额度与用量口径、v1 兼容和刷新语义的其余部分通过。

- **MWR-CLOSURE-R1-F1 · P2 · open**。两份规格漏掉脱敏登录的准入条件；手册还漏了失效无可读窗时显示符合准入的新代登录及关联提示。
- **MWR-CLOSURE-R1-F2 · P2 · open**。待 RC 项漏列同代真实读数、双语与单色及淡化显示，手册漏列注册与回调，G3 漏了部分原有对照条件。
- **MWR-CLOSURE-R1-F3 · P3 · open**。稳定规格引用了归档时会移动的专题文档。规格自述字号规则以及待 RC 的项目。
- **MWR-CLOSURE-R1-F4 · P3 · open**。稳定设计遗漏意外尺寸、辅助字号布局回退、对比卡峰值降级及逐端额度状态。
- **MWR-CLOSURE-R1-F5 · P3 · open**。任务表需注明 RC 前的文档收口范围，只在真实宿主验收以及据实复核后勾选完整任务状态。

本轮仅评审已验证行为的规格。真实宿主验收仍安排在 RC。

**R2 送审。** 基线 `8db4f2fdc9db56e8b83512bf5a51d3e025e10f0f`，两份规格与任务表的二进制差异 SHA-256 为 `1632681a0304fd68510d06a4a2c66a49d791f214b792cceadfcf37d953867c73`。修订补齐脱敏登录准入和失效规则、RC 验收和 G3、稳定规格内的字号规则、降级与状态说明，以及任务 5 的完整收口边界。四项 L0 检查通过。任务 4 实机验收和任务 5 完整收口仍开放。独立复评请求 `v0100-widget-contract-closure-rereview-02`，Claude Code Opus 5.5 high。Decisions 选择 `fresh_claude_opus55_high`（置信度 0.98）。

## Round 2 — 2026-12-11

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 独立复评。基线 `8db4f2fdc9db56e8b83512bf5a51d3e025e10f0f`，两份规格和任务表的差异摘要为 `1632681a0304fd68510d06a4a2c66a49d791f214b792cceadfcf37d953867c73`。评审未给数值评分。复用四项 L0 回执并对照额度、无障碍和意外尺寸的实际入口。

**MWR-CLOSURE-R1-F1 至 F5 · closed**。登录准入及失效分支、待 RC 验收与 G3、稳定规格独立引用、降级和状态、预 RC 与完整收口的任务边界均已核对。

- **MWR-CLOSURE-R2-F1 · P3 · open**。中、大、超大号额度卡保留完整可读窗口集合。当最紧布局仍超出容量，视图裁切溢出区域，并显示容量警告。两份规格均遗漏这个可见状态。
- **MWR-CLOSURE-R2-F2 · P3 · open**。任务表新增实质性的收口边界，`updated` 仍为 `2026-12-10`，应与修订日期一致。

预 RC 文档裁决适用于送审差异。真实 WidgetKit 宿主验收仍在 RC，最终合成 PR 的 CI 按确切提交核对。

**R3 送审。** 修订两份规格的容量提示和任务表日期，三文件差异 SHA-256 为 `ddc924492f77be5ada5e6ace6e0eb61e9da7cb4f738e58cabccb37600a11c13b`。独立冷复评请求 `v0100-widget-contract-closure-rereview-03`。Decisions gpt-6-luna 选择 `fresh_claude_opus55_high`（置信度 0.80），与原作者和修订者均独立。真实宿主验收和完整收口继续留到 RC。

## Round 3 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷复评；预 RC 已验证行为的规格增量。基线 `8db4f2fdc9db56e8b83512bf5a51d3e025e10f0f`，两份规格及任务表差异 SHA-256 为 `ddc924492f77be5ada5e6ace6e0eb61e9da7cb4f738e58cabccb37600a11c13b`。未给数值评分。

- **MWR-CLOSURE-R2-F1 · closed**。两份规格准确说明最紧布局仍放不下时裁切溢出区域并显示容量警告，对照实际中、大、超大号渲染入口及双语资源。布局继续纳入全量可读窗口。
- **MWR-CLOSURE-R2-F2 · closed**。任务表 `updated` 与本次实质修订日期 2026-12-11 一致。

上轮关闭的五项继续适用，增量未产生新发现。独立复评实跑 `bash scripts/check-topic-docs.sh macos-widget-readability`、`PYTHONDONTWRITEBYTECODE=1 python3 scripts/check-docs.py`、`make check-whitespace`、`git diff --check`，全部退出 0，前后候选身份一致。任务 4 实机验收、最终合成 PR 的 CI 和任务 5 完整收口保留在原门禁。CLI 设计暂列 v49，整合时检查历史顺序及主线 ACP 和会话树契约。

CEv1 工作单 `macos-widget-readability:contract-closure:pre-rc-20261211` 的精确预 RC 文档范围通过 3/3：规格与实现一致、RC 范围保留、四项 L0 校验。

## Round 4 — 2026-12-19

### 📋 稳定规格复评

📊 评分：10/10

✅ 结论：PASS

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已核实的内容

对照 CLI 设计第 3490 行起及使用手册第 1626 行起，六类小组件的 17 种组合、
旧卡配置迁移、三端额度窗口、零值与缺数、部分估价及数据时效口径一致。
历史配置以 WidgetKit 实际返回值为准。MWR-CLOSURE-R1-F1 至 F5、
MWR-CLOSURE-R2-F1 至 F2 均保持关闭，无新增发现。

#### 📝 总结

Codex GPT-6.2 Sol high 独立冷评审。核对提交 `83bd8c7a1e66d9ad7429c5f43349af8f4b1698e6`，
发布代码为 `c7a310e4`。复用预 RC 第 3 轮及发布记录的六项 L0 检查，
按任务 4 的观察核对规格，未将额外的配置与刷新行为记作实测。
用户于 2026-12-19 明确要求按已有真机结果关闭专题。未执行项保留原记录，不追加实机测试。

完成门禁：VERIFIED

#### 任务检查点

本任务三项证据均已核验。提交建议为随专题归档保留本轮结果。
推送建议为沿用发布记录分支及 PR #151。
