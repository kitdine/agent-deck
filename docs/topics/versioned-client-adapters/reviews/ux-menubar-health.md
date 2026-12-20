---
status: active
topic: versioned-client-adapters
subject: ux/menubar-health.md
---

# ux/menubar-health.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [VCA-R1-F1](requirements.md) · P1　四项决定仍可被当成待选方案，任务执行者可取消格式提示或继续删除缩短文件的历史。处置：OPEN

- **VCA-R1-F11 · P1**　位置 `ux/menubar-health.md:8,35-60`。只有文字示意，任务 8 开发后才补框架标本，造成分解依赖倒置。420 pt 两行断言无渲染证据。
  - 依据 `docs/documentation-workflow.md:189-205,358-371`、`tasks.md:16-20,175-178`。
  - 建议修复　先在共享原型补来源问题状态，按 T5 移除底部服务商摘要、取消 280 pt 后的支持宽度给出中英文浅深色、混合分组及回退标本和内容标识。框架评审与最终核对先于分解，原生比对留在实施。
  - 处置：OPEN

#### 🟡 建议改进

无额外建议。

#### 🟢 优点

目录名与现有本地化键相符，原因句说明历史用量仍保留。

#### 📝 总结

独立评审者为 Codex GPT-6.3 Astra，medium。采用冷上下文静态对照、数据流追踪和反例推演。本轮只评估未完成的框架稿。上述问题修订后需复评。

Reviewed state 为 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，目录 `docs/topics/versioned-client-adapters/`。

- `requirements.md` 1c6e833f007134af648cb24868ad3d45aa11bc72
- `architecture.md` f3d6925917cfdf997eb1749aff8da51b6366eb0b
- `ux/cli.md` 4bddb25f7b61e3a101c110994e285f3af480b1db
- `ux/menubar-health.md` 6faa309959b2d6fbe856a35129b54c4226bff0ab
- `tasks.md` d5c72c6ac4662f7be3ea9061f2d4f6e89f5d9264

`git hash-object` 核对上述五份文件，退出码 0，全部匹配。`python3 scripts/check-docs.py` 退出码 0，仅证实结构。核对版本契约、下游草稿、仓库源码及作者脱敏测量汇总，未重跑采样、测试套件、原型或原生渲染，未访问真实状态及客户端数据，未执行 CEv1 门禁。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **VCA-R2-F8 · P2**　位置 `docs/topics/versioned-client-adapters/ux/menubar-health.md:7,26-41`、`prototype/src/styles.css:4035-4037`（连带 `docs/topics/versioned-client-adapters/tasks.md:176-180`）。
  - 风险：已登记的 12 张 420 pt 健康页标本与已通过评审的 T5 最终页脚布局存在可见视觉偏差，且文档与装配顺序存在缺口。（1）逐张查看 12 张标本可见，底部左侧留白与右下健康图标之间仍绘制着一条明显的竖向分隔线。这是因为 `prototype/src/styles.css:4036-4037` 仅隐藏了 `.provider-summary` 与调整 `.footer-main`，未覆盖 `.health-entry` 原有的 `border-left: 1px solid var(--line-soft)`（`prototype/src/styles.css:1703`）；而 T5 已批准的最终设计（分支 `t3/menubar-popover-simplification` 的 `docs/topics/menubar-popover-simplification/ux/menubar.md` 及 `prototype/src/styles.css` 改动）明确要求「移除摘要文字、提示和它与图标之间的竖线」。（2）第 7 行硬性假定「T5 先装配」，但版本契约 `docs/topics/v0-11-0-contract/tasks.md:53-55` 规定默认先装配 T1（T5 仅在各自门禁后「可提前装配」）。若按默认顺序 T1 先装配，任务 8「隔离原生渲染逐项比对 12 张标本」在原生页脚尚未移除旧摘要前会出现整组页脚不匹配；且文档未写明 T5 装配后何时清理 `prototype/src/styles.css:4036-4037` 的临时兼容选择器。
  - 依据：目视检查全部 12 张标本（`prototype/specimens/versioned-client-adapters/source{Format,Mixed,Fallback}-{zh,en}-{light,dark}.png`）；`prototype/src/styles.css:1703,4035-4037`；分支 `t3/menubar-popover-simplification` 中 `prototype/src/styles.css` 移除 `border-left: 1px solid var(--line-soft)` 的提交差量；`docs/topics/v0-11-0-contract/tasks.md:53-55`。
  - 建议修复：在 `prototype/src/styles.css` 的临时兼容规则中补齐 `.popover[data-health-scenario^="source"] .health-entry { border-left: 0; }`，按同命令重出并更新 12 张标本及其 `git hash-object` 清单，使标本视觉与 T5 获批页脚一致；同时在 `ux/menubar-health.md:7` 与 `tasks.md` 任务 8 明确：兼容样式仅用于 T5 合并前的共享原型预览、T5 合并后清理该兼容规则，若任务 8 在 T5 装配前执行则原生比对仅锁定健康详情卡片与页脚警示点、待 T5 合并后在版本装配时复核无竖线页脚。
  - 处置：OPEN

#### 🟡 建议改进

无额外建议。

#### 🟢 优点

- 12 张标本（`sourceFormat`、`sourceMixed`、`sourceFallback` × 中英文 × 浅深色）像素尺寸均为 896×1576（2x 下对应 420 pt 窗口宽度与 14 pt 外边距），全部 `git hash-object` 与文档登记一致。
- 目视核对全部 12 张标本的卡片内容区：标题、数量角标、警告态、目录与原因层级清晰，中文新原因占一行、英文占两行，与文档描述一致，无重叠、无截断、无复制按钮、无顶部横条，不暴露协议字段或文件路径，既有文案与 `apps/macos/AgentDeckApp/DesktopCopy.swift`、`Localizable.xcstrings` 完全吻合。
- 原型改动隔离良好：`node --test prototype/src/sourceHealth.test.js prototype/src/i18n.test.js` 13/13 通过；全目录 `prototype/src/*.test.js` 除因干净工作树未装 `node_modules` 缺少 `esbuild` 导致既有 `providerSwitchPicker.test.js` 模块未找到外，其余 313 项用例全部通过，且与 `prototype/src/health-recovery-probe.js` 兼容。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker，Antigravity / Gemini 4 Neon（XHigh），未参与起草或修复。逐张高分辨率目视检查 12 张 PNG 标本，核对 `git hash-object` 与像素尺寸，审查全部原型代码 diff（`Popover.jsx`、`healthRecovery.js`、`i18n.js`、`styles.css`、`menubar-specimens.mjs`、`sourceHealth.test.js`、`source-health-specimens.mjs`），对照 T5 已通过设计及原生 Swift 视图与本地化文件，并运行原型单元测试。
- Reviewed state：分支 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：
  - `docs/topics/versioned-client-adapters/requirements.md` `cd7a079e033d3026939dd4ffeafad96631e0d1c8`
  - `docs/topics/versioned-client-adapters/architecture.md` `735ac8718cbc1766b040a3aeaa4230997803b202`
  - `docs/topics/versioned-client-adapters/ux/cli.md` `b684c214fd0b2853d0c0f083a16573c30707c7c2`
  - `docs/topics/versioned-client-adapters/ux/menubar-health.md` `2b04b01eb6c88fdfc14cdadb53a1d0de42d4c4ca`
  - `docs/topics/versioned-client-adapters/tasks.md` `477dc479098b781cebc319287b729442c14e3635`
  - 已核对 12 张标本 PNG 与 `docs/topics/versioned-client-adapters/ux/menubar-health.md:30-41` 所列 `git hash-object` 全部一致，另含上述 7 个已改/新增原型文件。
- 证据命令与退出码：`git hash-object` 核对 5 份文档与 12 张标本 PNG（退出码 0，全部匹配）；`sips -g pixelWidth -g pixelHeight` 核对标本尺寸 896×1576（退出码 0）；`git diff --check`（退出码 0）；`python3 scripts/check-docs.py`（退出码 0）；`node --test prototype/src/sourceHealth.test.js prototype/src/i18n.test.js`（13/13 通过，退出码 0）；`node --test prototype/src/*.test.js`（313/314 通过，仅 `providerSwitchPicker.test.js` 因未安装 `esbuild` 失败，与本专题改动无关，退出码 1）。
- 未覆盖范围：未重新出图或运行无头浏览器，未构建或运行 macOS App 与 XCTest，未执行 CEv1 门禁。系统辅助功能与 Tab 键盘导航按项目规则不验收。

#### 上轮发现处置

- **VCA-R1-F1**：CLOSED。`docs/topics/versioned-client-adapters/ux/menubar-health.md:7` 已锁定为 D1 最终设计稿，无选项 B 分支。
- **VCA-R1-F11**：CLOSED。已在共享原型补齐 `sourceFormat`、`sourceMixed`、`sourceFallback` 三组状态并产出登记 12 张 420 pt 中英文浅深色渲染标本，消除了框架标本后置到任务 8 的依赖倒置；12 张标本页脚遗留 T5 已删竖线与装配顺序缺口另记为 `VCA-R2-F8`。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：10/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无未关闭项。

#### 🟢 优点

- `docs/topics/versioned-client-adapters/ux/menubar-health.md:14-28,32-43` 登记的 12 张 420 pt 标本均逐张目视核对，简体中文与英文各含浅色、深色。三组页脚均只有右侧健康入口和警告点，未见分隔竖线、服务商摘要、横条、截断或文字重叠。
- `sourceFormat` 的 Codex 会话目录为 3，`sourceMixed` 的归档目录按原因拆成 2 和 1，`sourceFallback` 的其他目录和 Claude 项目目录分别为 1 和 2。新原因中文一行、英文两行，通用读取失败与损坏文案各自正确，计数和警告可见。
- `prototype/src/styles.css:4035-4038` 的三条兼容规则仅匹配来源场景。`prototype/tools/source-health-specimens.mjs:13-48` 覆盖入口、分组和文字边界。目视检查补足工具未直接断言的竖线与现存图片内容。

#### 📝 总结

- 评审者与方法。同一 Codex harness 全新冷会话，`gpt-6.3-astra`、`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。核对原型差量、逐图比对全部中英文浅深色标本，检查架构字段、任务 8 和版本装配顺序。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/versioned-client-adapters/ux/menubar-health.md` blob `0da037d02f0e52a01ee183fefb39471bae9e32f7`（含逐图登记），`prototype/tools/source-health-specimens.mjs` blob `8ea623355d1b4003c9f0b5c6f1574f8b098f37ee`，`prototype/tools/menubar-specimens.mjs` blob `98f6c8f9314ebdf4a5619b153113455c82487878`，12 张标本 Git blob 清单的 blob `8775f90b2b0d016536fd8a72f0b1829d265273e7`。
- 证据。`git hash-object` 与登记逐项 `diff -u` 退出 0。`node --test prototype/src/sourceHealth.test.js prototype/src/i18n.test.js` 退出 0，13/13 通过。在暂存副本复用清单和锁文件相同的本地依赖，`npm run build:single` 退出 0，仅有包体积提示。`node tools/menubar-specimens.mjs --source-health --check` 退出 0，12 项、0 问题。`python3 scripts/check-docs.py`、`git diff --check` 均退出 0。
- 未覆盖范围。此次为设计标本复评，未运行 T5 合并后组合构建、Swift 原生渲染、真实恢复操作或 CEv1。CLI 文档按委托仅比对 blob，未复评。

#### 上轮发现处置

- **VCA-R2-F8：CLOSED**。`docs/topics/versioned-client-adapters/ux/menubar-health.md:8-10,24-43` 与 `docs/topics/versioned-client-adapters/tasks.md:182-185` 已分开 T1 自身装配和 T5 共享原型顺序。T5 前比健康卡、警告点和交互，旧页脚按当时契约。装配 T5 时移除三条兼容样式，重查标本，在组合原生界面复核无摘要、无竖线的完整页脚。与 `docs/topics/v0-11-0-contract/tasks.md:54-58` 相容。
