---
status: active
topic: opencode-support
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9.5/10

✅ Verdict: PASS

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无针对本文档的发现。

#### 🟢 优点

边界符合版本契约与三项用户决定：用量进入综合报表与桌面，全部订阅额度排除；删除后已计入用量保留，累计、明细、带符号差额分开且不相加，差额不分配到日期、模型或费用；记账日期沿用现有客户端的原生事件时间，无可靠完成时刻的压缩明细不进日期桶。样本陈述与脱敏核实记录一致（249 个会话，184 个五列相等，65 个正差，16 条带 Token 的压缩消息），未覆盖的负差与跨 Provider 同名模型已如实说明。

#### 📝 总结

- 评审者与方法：独立冷上下文 Worker，Codex `gpt-6.3-astra` medium，请求 `v0110-t3-design-review-01`，未参与起草。作者为 OpenCode `openai/gpt-6.2-sol`。同一份批量报告覆盖本专题六份文档，各文档结论分别记录，共用发现按编号互相引用。只读对照版本契约 T3 行与 A1、A3、三项用户决定、现行规格与源码。主控抽查 F1、F2、F3、F5 的证据属实后记录结论。UX 按框架草案评审，最终交互与标本尚未评审。
- Reviewed state：分支 `t3/opencode-usage-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交草稿 blob：requirements.md `c2de515ee181f83be6149c678636431e3595ea16`，architecture.md `78df3b18f9011d16bfc29130ea7214b70740eb27`，tasks.md `8bcf23c833409d152686aff75a046322459ed228`，ux/cli.md `95ce9c9bff87e8266e8ecc63bdcc84e35ec578f0`，ux/menubar.md `c4fb1d46373d8570d51877509696656d3a77b7cf`，ux/widget.md `df09a263b4ba13f8a8c929082259e74ada6b5abc`。
- 证据：`python3 scripts/check-docs.py` 退出 0，仅为结构检查。未运行 Go 或 XCTest，未构建 App，未读取本机 OpenCode 数据库，未验证新增原型渲染。
- 完成门禁未查询：同专题其余文档仍在修复，文档集的证据登记待整体通过后核对。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无其他发现。

#### 🟢 优点

需求第 24–43、57–70 行保留同快照五列核对、删除不撤回、恢复去重、原位更正、综合报表和桌面同步接入，明确排除订阅额度。`docs/topics/opencode-support/architecture.md:99-111,162-176` 仍区分当前累计、当前明细和持久历史，未用删除后首次建库替代留存重建。

#### 📝 总结

评审者为 Codex 同 harness 全新冷会话，GPT-6.3 Astra，high，与修复者 GPT-6.2 Sol 不同模型。采用只读源码对照、上轮发现追踪与定向反例分析。仅确认上轮通过的内容未变，并回查下游设计有无移除其要求。下游接口和标本缺陷分别归入对应记录，需求本身继续成立。未重新采集样本或验收实现。

Reviewed state 为 `t3/opencode-usage-design` 的 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加工作树 `docs/topics/opencode-support/requirements.md`，Git blob `c2de515ee181f83be6149c678636431e3595ea16`。

本批 `git hash-object`、`git status --short`、`git diff`、`git diff --check`、`python3 scripts/check-docs.py`、`node --test prototype/src/*.test.js` 退出码均为 0。六份文档及 14 张 PNG 匹配，原型测试 325/325。diff 检查仅覆盖已跟踪改动，未跟踪文件另行只读核对。未重出标本，未运行 Go、Xcode 或联合验收，未查询完成门禁。

#### 上轮发现处置

上轮 `docs/topics/opencode-support/reviews/requirements.md:9-25` 为 PASS，无本文件名下的 OCS-R1 发现。

## Round 3 — 2026-12-24

### 📋 文档复评

📊 综合评分：9.5/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题

无。

#### 🟡 建议改进

无。

#### 📝 总结

本文档随 2026-12-23 的两项用户决定（可读的新库自动计入并去重；大库改成分段读取）一起修订，与另外五份文档作为一个整体经八次评审后通过。修订起因、每次评审的结论与发现、主控裁定和十条残余限制写在[架构记录](architecture.md)的 Round 12，这里不重复。

本文档的改动是准入与大库两条规则的需求表述，以及“用量不因删除撤回”的统一写法。

- **评审者与方法** 末轮评审者为 T3 Code 中的 Claude Opus 5.6（high）冷会话，与执笔的 Codex gpt-6.2-sol 分属不同 harness，只读。
- **Reviewed state** 分支 `t3/opencode-usage-design`，HEAD `66e5294c680e0ad37beab2cc68db603e9bcb1e17` 上的未提交文档修订。六份文档的 Git blob：`requirements.md` `b2074c6c8602f4e9ff45d87f020739e5e09a1475`、`architecture.md` `29c98a2606090664bbb53f503646f7f9ae418205`、`ux/cli.md` `2a0bcad5903f24e74879db292edbd59d448b9612`、`ux/menubar.md` `4a0785435594af5c299892060569972895b7cf59`、`ux/widget.md` `366ad541de8f0151d11465648f66793049489ba9`、`tasks.md` `faac8c71860baac7e81a411bf0337062c3236e30`。六份合并的补丁指纹（`git diff HEAD -- docs/topics/opencode-support` 的 `git hash-object`）为 `a8db42652d368514c9846c9c7f72fb8052e12016`。
- **未覆盖范围** 没有运行产品测试，没有渲染界面，没有打开真实的 OpenCode 数据库。
