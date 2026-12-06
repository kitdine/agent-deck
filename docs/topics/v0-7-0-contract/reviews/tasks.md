---
status: active
topic: v0-7-0-contract
subject: tasks.md
---

## 当前修复移交 — 2026-10-08

### V070-PR-F1 — P2 — 已修复，待独立复评

- 来源：用户于 2026-10-08 明确要求移除提前 contract 文档 PR/合并，
  contract 整体 PR/合并须等待 assemble 和版本契约收尾任务通过评审及证据门禁。
- 确认：提交 `a170d5547a650fb7fd05231cfbd01fd15ca40906` 中
  `tasks.md:213`–`216` 明确允许文档通过后提前 PR 到 main；
  `assemble` 的 reviewed/delivered membership 与收尾的 authorized delivery
  还可能把提前合并误作前置条件。该安排不符合用户明确的交付边界。
- 风险：只完成文档评审即合并整个 contract 分支，绕过版本集成与契约收尾边界。
- 修复：文档可授权提交/推送到主题分支；整体 PR/合并等待两个实施任务的
  独立评审和 VERIFIED 门禁。同步去除 assemble/收尾对早期 contract 合并的
  隐含依赖；批次契约记录留在 contract 工作区，成员 PR 仍按 assemble 集成 main。
- 状态：修复候选已完成，Review 清空，等待独立复评；本阶段不签发新的 PASS。
  下方 Round 1、原始证据及授权提交/推送均为历史事实，不代表新候选已获批准。
- 范围：仅 `tasks.md` 与本评审记录；无产品代码、测试、配置或全局规范修改。
- 验证：`python3 scripts/check-docs.py`、`make check-whitespace`、
  `git diff --check` 均通过；仅两份主题文档改变。
  候选 HEAD 为 `a170d5547a650fb7fd05231cfbd01fd15ca40906`，document blob 为
  `7f7fb77d408b400972af61f08fa16721bf689284`，按既有 recipe 计算 fingerprint
  `f425236f4dd5af001b0751619c2297fb875e22834820ceb6cd3ddf1fc039658c`。
- CEv1 修复候选：`urn:cev1:github.com/kitdine/agent-deck:content-state:f425236f4dd5af001b0751619c2297fb875e22834820ceb6cd3ddf1fc039658c`。
  固定模板查询结果 NOT_VERIFIED；原证据 target_matches=false，未复用旧 PASS。
  缺少 scope、document_set、l0 的新目标证据；本节保存了可供复评核验的本地 L0
  结果，独立语义复评仍待执行。invalidated/unresolved 列表为空，不代表语义批准。
  允许范围仅本 finding 的两份文档与必要协调/证据；不授权 Git 交付。

## Round 1 — 2026-10-08

## 📋 版本契约任务计划评审

📊 综合评分：9/10

✅ 评审结论：PASS

- Reviewer: Codex，独立评审角色；本会话未参与候选设计，无子代理。
- Method: 冷上下文、单评审者，核对当前权威文档、实时任务记录、Git
  身份和必要源码；静态文档检查。历史诊断仅作为已明确标注的历史输入。
- Scope: `docs/topics/v0-7-0-contract/tasks.md` 的版本成员、文档集、依赖、
  验收、增量集成及版本闭环；不对尚未设计的功能实现作通过声明。
- Reviewed state: HEAD `32df0ae1223796f1e43bbd45a40f1efb9f7ff56e`；
  输入 document blob `9e9f3f919589ed5a3da2362c77c4092d6b08fd3b`；
  输入 fingerprint `2a604852927229863aa22e2a827f10d5d3816f025a2662d02b991fdf90a102d6`。
  评审同步仅勾选 Review、澄清历史 Design handoff 并添加本记录入口；最终
  document blob 和 ContentState 在下方证据中记录，未改变成员或任务语义。

### 🔴 严重问题 — 必须修复

无。没有未关闭的本轮 finding。

### 🟡 改进建议 — 建议处理

无。性能预算、credits 来源、模型别名和辅助分类仍须专题设计，但文档已
明确其责任方、依赖及进入实现的条件，不将这些未执行工作误记为计划缺陷。

### 🟢 优点

- 四个成员逐项承接当前 Roadmap 和实时 Beads 载体，价格四项最低需求均保留；
  未固化旧费率、模型映射、工作包数量或未证明的长扫描根因。
- 默认辅助隔离与完整用量保留并存，unknown、覆盖规则和跨表面契约由专题裁定；
  canonical session 修复未被重新混入功能范围。
- 当前消息兼容、历史回填、扫描预算和组合验收有明确依赖；回填保留事件与
  token 身份，要求幂等与未受影响来源跳过。
- 增量批次直接集成 main，未完成成员不被静默剔除；文档交付、产品交付、
  集成评审、版本闭环和发布验收分别保留必要边界。

### 📝 总结

任务计划 PASS，文档集只需要 `tasks.md`，与版本契约主题的职责一致。
`assemble` 和 `v0-7-0-contract` 两个实施任务仍未开始；文档通过不代表
整个版本完成或已具备集成条件。本轮未修改产品代码、测试、配置或真实用户数据，
未执行提交、推送、PR、合并或发布。

#### Evidence

1. 当前工作区绑定为 `v0-7-0-contract`，分支 `feature/v0-7-0-contract`，
   common Git directory 与主仓库一致；HEAD 与设计移交一致。`git hash-object`
   证明输入文档与设计方移交 blob 相同。`git rev-parse 'v0.6.5^{commit}'`
   返回 `819bd4365aef59242a6a38034c379931548d4671`，与兼容基线一致。
2. 核对 [Roadmap](../../../archive/roadmap.md#v070--scan-performance-pricing-redesign-and-work-sessions-proposed)、
   [文档工作流](../../../documentation-workflow.md#topic-structure)、
   [分支与集成规则](../../../../.agent-instructions/branching.md#merging-is-a-contract-topic-action)
   及 [版本语义](../../../specs/cli-design.md#version-number-semantics)。
   v0.7.0 的新默认值、价格语义和可能的迁移符合 MINOR 版本边界；未继承 v0.6.5
   的狭窄例外为通用豁免。当前 Price Catalog 仍使用 LiteLLM，models.dev 是待设计变更。
3. 实时读取 `ad-v070-iteration` 及四个选定 carrier；扫描/价格/辅助分类仍为
   deferred，工作信号 Bug 为 open，Lane A 仍待确认。已交付 canonical 元数据
   修复的相关载体为 closed；本轮不变更这些记录。
4. CodeGraph 的一次定位未返回目标解析分支，转为一次精确搜索和聚焦读取。
   `internal/usage/usage.go:1520` 的 `parse` 在 `event_msg/user_message`
   分支调用 `state.note`，随后拒绝非 `event_msg`，支持计划中缺口的源码前提。
   未将此源码检查当作运行时回归证明；历史一事件/一编辑诊断仍为原 Bug 的
   历史观察，本轮不依赖临时诊断产物可访问。
5. `python3 scripts/check-docs.py` 在输入候选通过，包含受影响文档集、链接及
   L0 检查；这是项目提供的可否证文档集检查，不是语义 PASS。设计移交同一
   blob 的 `make check-whitespace` 和 `git diff --check` 为 PASS，可复用。
   最终同步后的检查结果和内容身份见下方 Completion evidence。

#### Completion evidence

Completion gate: VERIFIED

文档 WorkUnit：`urn:cev1:github.com/kitdine/agent-deck:work-unit:v0-7-0-contract:tasks.md`。
三项 required criterion 为 scope、document_set、l0；依据项目评审契约、
文档集要求和 L0 矩阵建立。初次固定模板查询为 NOT_VERIFIED，三项均缺证据，
无 invalidated evidence 或 unresolved candidate impact。

最终 document blob：`2a2fbecfa038710e3fc27732d51211a0e060553b`。
最终 fingerprint：`8cee496e3cfaaeec41ce41849b283bf9c2da07e991f12c2aad68a0877d1a9d27`，
按 `sha256(head=<HEAD>;document=<Git-blob-ID>)` 计算。
ContentState：`urn:cev1:github.com/kitdine/agent-deck:content-state:8cee496e3cfaaeec41ce41849b283bf9c2da07e991f12c2aad68a0877d1a9d27`。
最终同步后的 `python3 scripts/check-docs.py`、`make check-whitespace`、
`git diff --check` 均通过；固定 `gate-status.cypher` 返回 VERIFIED，
三个 criterion 各有一条 exact-target pass observation，missing、invalidated、
unresolved 列表均为空。节点写入的 MCP 返回 mutation counters，读回确认
预期节点数；关系预检全部 ok，门禁回读确认三项 requires 和六项证据关系有效。
仅回写本记录的门禁事实不改变被评审的 `tasks.md` 内容身份。

Task checkpoint：`ad-v0-7-0-contract-doc-tasks-design`；上述最终 fingerprint；VERIFIED。

提交建议：显式授权后，将本主题的 `tasks.md` 与 `reviews/tasks.md` 作为一项
文档任务提交，保留设计和评审贡献归因；不包含产品变更或其他主题。

推送建议：显式授权后推送 `feature/v0-7-0-contract`，交付目标为 main；
提交对象、签名、远端及必要 CI/PR 条件在交付阶段核验。

下一实施任务为 `assemble`，当前尚缺契约文档授权交付及至少一个完整成员的
集成就绪结果。两个实施任务均未完成，不声明版本或 containing-unit gate 通过。

## Round 2 — 2026-10-09

## 📋 交付边界修复复评

📊 综合评分：9/10

✅ 复评结论：PASS

- Reviewer: Codex，独立复评角色；本会话未参与候选设计或修复，无子代理。
- Method: 冷上下文单评审者，逐项核对修复移交、实际差异、项目权威和实时
  Beads 交接；仅同步评审记录和文档状态，不修复产品或计划语义。
- Scope: V070-PR-F1，文档交付、成员集成、整体 PR/合并及两个实施任务的依赖。
- Reviewed state: HEAD `a170d5547a650fb7fd05231cfbd01fd15ca40906`；输入
  document blob `7f7fb77d408b400972af61f08fa16721bf689284`，fingerprint
  `f425236f4dd5af001b0751619c2297fb875e22834820ceb6cd3ddf1fc039658c`，
  与修复移交一致。最终状态仅同步 Documents Review 和本轮状态入口。

### 🔴 严重问题 — 必须修复

无。

### 🟡 改进建议 — 建议处理

无。

### 🟢 优点

- V070-PR-F1 — CLOSED：`tasks.md` 的 Entry conditions 明确文档只可授权
  提交/推送主题分支，整体 PR/合并等待 `assemble` 和 `v0-7-0-contract`
  两个实施任务独立评审与 VERIFIED 门禁，并保留单独的交付授权。
- `assemble` 前置条件要求主题分支上的已评审契约提交，收尾要求成员集成
  main 和主题分支上的聚合记录提交；两处均排除提前 contract 合并依赖。
- 成员 PR 直接进入 main，批次与集成评审记录留在 contract 工作区；不以
  成员 PR 偷渡提前 contract 交付。历史 Round 1 和已交付提交保持原样。

### 📝 总结

唯一历史 finding V070-PR-F1 已关闭；无仍开放、回归或新增阻断问题。
版本成员、专题边界及产品验收要求未变。结论只覆盖本次文档修复，两个实施
任务尚未开始，不证明功能、集成或版本完成。未执行 Git 交付。

#### Evidence

- 实际文档 blob 与修复移交一致；差异仅涉及交付边界、相关前置条件和状态。
- 当前 Beads 任务为 `ad-v0-7-0-contract-doc-tasks-design`，修复评论
  `bfbdb11b-1a1e-5bc9-8d36-d92741de325f` 已释放所有权；复评领取后为
  `in_review/codex`。文档任务与两个实施任务不同，不跨越整个主题门禁。
- 初次固定模板查询为 NOT_VERIFIED：scope、document_set、l0 缺少新目标
  证据；旧证据 target_matches=false，invalidated/unresolved 均为空。
- 最终状态的 L0 结果与 CEv1 身份在下方完成证据记录；Review 状态同步不改变
  被评审的交付政策。原修复检查不冒充最终文档的验证结果。

#### Completion evidence

Completion gate: VERIFIED

最终 document blob：`6453f7177f9d6fa1be09978f509bf75e8133e6ed`。
最终 fingerprint：`5607b238d4a89ac5ef49fe61d36ec71b892615e8d3b6f8cd76dbd658a36f52a4`，
采用既有 `sha256(head=<HEAD>;document=<Git-blob-ID>)` recipe。
ContentState：`urn:cev1:github.com/kitdine/agent-deck:content-state:5607b238d4a89ac5ef49fe61d36ec71b892615e8d3b6f8cd76dbd658a36f52a4`。
最终文档状态的 `python3 scripts/check-docs.py`、`make check-whitespace` 和
`git diff --check` 全部通过。四个新节点写入并逐项读回，六条关系预检均为 ok，
写入计数与提交数量一致；固定 `gate-status.cypher` 回读 VERIFIED，三个 required
criterion 均有 exact-target pass，missing/invalidated/unresolved 列表为空。
历史交付 WorkUnit 元数据保留原提交事实，本轮不声称新候选已交付；图中无直接
父子边，文档任务也不等于尚未开始的两个实施任务，不查询或声明整个版本完成。

Task checkpoint：`ad-v0-7-0-contract-doc-tasks-design`；上述最终 fingerprint；VERIFIED。

提交建议：显式授权后，仅提交本主题 `tasks.md` 和 `reviews/tasks.md` 的修复及
复评记录，保留应有贡献归因。

推送建议：显式授权并完成提交对象、签名和远端检查后，推送
`feature/v0-7-0-contract`；此边界不创建整体 PR 或合并 main。

下一实施任务为 `assemble`；须先授权交付本次契约文档，并具备至少一个完整
成员的集成就绪结果。整体 PR/合并仍等待两个实施任务通过独立评审及适用门禁。

## Round 3 — 2026-10-09

## 📋 版本候选登记与当前契约计划独立复评

📊 综合评分：9/10

✅ 复评结论：PASS

- Reviewer: OpenCode 独立子代理，模型 `openai/gpt-6.1-sol`，与主会话同模型；
  冷上下文 session `ses_ede6bff4bffeFLzW5XlLLAo8F6`。
- Method: 一轮只读独立复评；主代理参与过候选登记的位置纠正，不冒充独立
  reviewer。独立子代理只收集材料，主代理对原文、历史 finding、固定 Git
  元数据和验证结果直接核验后签发本记录，并负责 CEv1 与 Beads。
- Scope: 当前完整 `tasks.md`、`V070-PR-F1` 的闭合/回归情况、OpenCode 版本
  feature 登记、四成员与部分集成、依赖/验收及整体交付边界；不审未启动的
  功能设计/实现，不授权修复或 Git 交付。
- Reviewed input: HEAD `9a000b39244c2fc61708bf6f8aee9eed592b876c`；
  document blob `8941ef59ad0745bc566b0e9494cc82b712c6d9e9`；
  正文 SHA-256 `a0866441b44b4a30fc2ba21bd0ba865ca0750f04b9179763399922c66f49f612`；
  fingerprint `9f41a32a8418fdf1b09a953f43f0e2064cff6efaf1a560c2a1b397eae3630884`。
  起止身份匹配；冻结材料只用于此次只读检查，不作为持久引用。

### 🔴 严重问题 — 必须修复

无。没有仍开放、回归或新增的 in-scope finding。

### 🟡 改进建议 — 建议处理

无。未将尚未授权的功能架构、预算、账户接入或实现分解当作本版本登记的
缺陷，也未把候选登记误认成第五个已批准的实施成员。

### 🟢 优点

- `V070-PR-F1` — CLOSED，无回归、无替代项。输入 `tasks.md:249–257`
  保留文档只可授权提交/推送主题分支、整体 PR/合并等待两个 aggregate Task
  独立评审及 VERIFIED 的边界；`:316–320`、`:347–350` 没有恢复提前
  contract 合并依赖，`:266–273` 区分成员集成与 contract 最终交付。
- 输入 `tasks.md:66–92` 只登记 `opencode-support` 的 v0.7.0 意向，明确
  不创建功能目录、分支/工作树、设计文档或实施派工；环境工具链迁移不冒充
  OpenCode 产品支持。实际没有 `docs/topics/opencode-support/`。
- 四个既有选定成员、价格最低输入、辅助隔离和扫描/恢复联合验收要求均保留；
  输入 `:205–239` 把具体功能预算及实现契约留给 owning feature。
- 输入 `:277–308` 的 Codex 部分集成有明确 source/target/result 身份和剩余
  验收限制，两个 aggregate Task 仍未勾选；发布仍须另行授权和 L4 证据。

### 📝 总结

| Finding | 本轮处置 | 当前依据 |
| --- | --- | --- |
| V070-PR-F1 | CLOSED；无回归 | 文档交付、成员集成、整体交付和两个实施任务前置条件仍符合用户既有边界 |

没有新增 finding。主代理核对了独立材料中的关键原文；本轮 PASS 仅评价
版本计划与登记边界，不能证明任何未设计的功能、整体版本或实际账户额度
已经可用。输入中的 Version 7 来源恢复和 Version 8 parser/replay 机制不是
同一语义，未构成可证实矛盾。

用户另行选择保留主工作区 Codex PR #58 的 roadmap/status 同步；主工作区
仍有这两份其他任务的未提交更新，但没有 OpenCode 登记目录或引用残留。
其他操作在复评期间将 main 快进到 PR #58 并撤下这两处原有文字；主代理
按用户明确的保留选择恢复原有 Codex 状态文字，不引入 OpenCode 登记，
不修改产品或版本计划语义。没有继续维护环境准备记录，没有进行 Git 交付。

#### Evidence

- 复用已完整加载的工作区、Branching、Documentation Workflow、Project Rules、
  Review Records 和既有 Round 1/2；不改写历史记录或重新签发旧状态的结论。
- 主代理以固定 SHA 查询 GitHub merge `b450704bc43807487a51a777a90dc4f8793d30dc`：
  tree `f31e51805a2c4fe83bc921035ce1579f6afc75f6`，两父提交分别为
  `ecd2bd1076498db042df32ab7f9d6c8f88ae1c06` 与
  `b07848fe920dcaa2d93f9d11e4e92188f6ee6261`，与计划的集成记录一致。
  没有为本计划重复生产回归、安装或实时 CI 认证。
- 实时 document carrier 为 `ad-v0-7-0-contract-doc-tasks-design`。历史闭合
  和 `9a000b3` 交付评论明确排除后来的未提交 OpenCode 登记；本轮复用同一
  carrier，从 closed/unassigned 受保护地恢复到 in_review/opencode，不创建
  新 Task。评论首次只读查询超时，扩大执行窗口后成功；没有重启服务或
  重放写入来掩盖错误。
- 最终 task 状态转为 awaiting_commit、清空 reviewer assignment 的写入已获
  DB 响应；交接评论 `409fd24d-5498-51b2-8b38-36d5ec3e8635` 已确认写入。
  随后的实时回读先超时，扩大一次窗口后返回 Dolt Unix socket i/o timeout /
  invalid connection。仅最后回读受限；没有重复状态/评论写入，没有重启服务。
  该故障未否定 CEv1；当时尚未核验数据库恢复后的 live 状态。
  后续用户授权文档提交/推送时，既有 wrapper 回读成功，确认该载体为
  awaiting_commit、未指派；没有重放任何状态或评论写入。
- scope、document_set、l0 三项 required criterion 与既有命名和 requires
  关系一致。初次固定 gate 查询为 NOT_VERIFIED / missing_target_state；三项
  都缺当前目标证据，旧 observations 的 target_matches=false。invalidated 与
  unresolved 列表为空，不把这当作新目标通过。
- 独立子代理检查了输入状态的主题文档集、文档结构和 diff；主代理的最终状态
  检查和 status-only 同步后的内容身份将在完成证据处记录。
- 复评期间其他操作将目标分支 HEAD 推进到
  `251c4d76ba8f3f8b9291ec8361a8c7a142951bbc`（合入 main）。主代理没有
  执行该 merge。与独立冻结输入逐字对比，当前 `tasks.md` 只改变 Documents
  Review 及登记段落的复评状态/记录链接，没有改变成员、候选意向、任务、
  验收或交付边界。两 HEAD 之间的 Branching、Documentation Workflow、
  Review Records、Evidence、主产品契约和文档检查脚本未改变；新增运行时
  wiring 与已记录的 Codex 修复不改变本计划判断。采用显式 preserves 与
  target-bound roll-up，不因为 HEAD 变化重开独立复评或把旧观察直接改绑。
- 主代理以固定 SHA 读取归档修复记录，blob
  `c8b48d8fa1272a2e23b05abb0202ed8d1e31eab4`：正文明确 parser version
  提升至 8、Version 7 的 Codex 来源定向恢复、其他来源不受影响；支持本轮
  对两种版本语义的核验。仍不重复证明原生/真实规模的未完成验收。

#### Completion evidence

Completion gate: VERIFIED

WorkUnit: `urn:cev1:github.com/kitdine/agent-deck:work-unit:v0-7-0-contract:tasks.md`。
当前 PASS 已成立；最终状态 HEAD
`251c4d76ba8f3f8b9291ec8361a8c7a142951bbc`，document blob
`2c7de9282d78a59ea36e7fde7b1ae43b888d8c9f`，fingerprint
`ac404374b1c1783f1a52586a9ba4e55b5d5771aafad76c37978d054745b19aea`，
ContentState
`urn:cev1:github.com/kitdine/agent-deck:content-state:ac404374b1c1783f1a52586a9ba4e55b5d5771aafad76c37978d054745b19aea`。
采用既有 `sha256(head=<HEAD>;document=<blob>)` recipe。最终 HEAD 上的
`python3 scripts/check-docs.py` 通过（包括 whitespace、diff、主题文档集和链接），
`python3 scripts/check-review-records.py --base HEAD docs/topics/v0-7-0-contract/reviews/tasks.md`
通过。状态同步只影响复评标记和入口文字；独立输入 scope observation 仍绑定原
输入，通过显式 change/preserves 和 final-state roll-up 复用。document_set 与
l0 为当前目标的直接证据，没有重标旧 observation。

八个新节点写入后逐项读回确认八个身份/属性；十一条关系预检全部 ok，MCP
报告十一条关系创建。固定 `gate-status.cypher` 回读当前 exact target 为
VERIFIED，scope、document_set、l0 三项各有一条有效当前目标证据，missing、
invalidated 和 unresolved 均为空。旧 WorkUnit 的历史交付元数据不被改写成
新候选已交付，不查询或声明版本 aggregate completion。

#### Task checkpoint

Task: `ad-v0-7-0-contract-doc-tasks-design`；内容只包括本主题 `tasks.md` 的
候选登记/复评状态和 `reviews/tasks.md` Round 3；不包含 main 的其他更新。
当前 required gate VERIFIED 3/3，待显式授权的文档交付；本轮不自动提交。

提交建议：最终 required gate VERIFIED 后，经显式授权提交本主题两份文档；
历史贡献与本轮主代理/独立 reviewer 的角色需按项目规则分别核对。

推送建议：显式授权并核对提交对象、签名及必要检查后，仅推送
`feature/v0-7-0-contract`；不创建整体 PR，不合并 main。

后续仍由既有 `assemble` 与版本收尾任务承接四个选定成员。OpenCode 仍只是
登记项，本次文档复评不授予其设计/开发，不声称 aggregate Task 或版本完成。


## Round 4 — 2026-11-15

Verdict: FAIL
Completion gate: NOT_VERIFIED

- 对象：本轮 v0.7.0 成员调整；移除价格体系/订阅估算与 OpenCode V2 产品支持，
  加入 installed-state-ownership 与 otel-version-tolerant-metering。
- 授权：用户显式编排请求；随后明确只保留合同工作树修改，main 的规划修改已撤回。
  工作区 v0-7-0-contract，分支 feature/v0-7-0-contract；不含产品实现或 Git 交付。
- 方法：Claude Agent / claude-fable-5-2 冷上下文只读独立评审，T3 返回实际模型
  claude-fable-5-2、配置 effort=medium；主代理 Codex 核对源文档并记录正式结论。
  提案由另一个 Claude Opus 5.5 上下文提供；本轮评审未参与提案或写入。
- 内容态：HEAD `aee4067f650add968477cbbd8d75c40084635634`；文档 blob
  `356142a790b6c0003b79c091ffc200431437192f`；fingerprint
  `d1d45e2200f865acfd72106e7b65cb2946924de3881e28b702c8004fc247cf3d`。
- L0：主代理运行 `python3 scripts/check-docs.py`、`git diff --check` 均通过。
  文档 WorkUnit 的 scope/document_set/l0 三项 required 已核对；固定 gate 查询
  对本轮目标返回 missing_target_state / NOT_VERIFIED，旧观察 target_matches=false。
  不复用旧 Round 3 PASS；未认证成员产品或 aggregate completion。

### Findings

- V070-R4-F1 — P2：Task 8 句子把 requirements 文本修订包含进组合验收产出，
  与源主题“由它自己的设计/评审处理、仅阻塞最终验收结论”不符。修复明确文档流程
  的所有权及 Task 8 的前置条件，未增加开工阻塞。
- V070-R4-F2 — P2：schema/spec 兼容条件只挂在第二个新成员批次，而较旧的
  installed-state 基线即使先集成也必须核对当时 main。修复为每个新增成员批次。
- V070-R4-F3 — P2：承诺未来 roadmap 同步但两个 Task 的文件边界均未承接。
  修复在 Task 2 中声明受限的撤回/版本方向同步；不在本次修改 main。
- V070-R4-F4 — P3：installed release state、ownership 和 pricing/classification
  的措辞可能混淆构建类型、安装归属及计量归属。修复为 real installed state、
  JSONL/OTel metering ownership 及各实际集成关注点。

上述均已形成修复候选，待独立复评关闭。另在成员处置段记录 aggregate 旧
combined-acceptance 准则的显式替代前提，不修改历史节点，不伪造已完成验收。
当前 roadmap 保留旧基线是用户明确边界；新成员决定以用户指令及版本契约为准，
不宣称现有 main roadmap 已与新契约一致。Round 1–3 及批次证据保持原身份。


## Round 5 — 2026-11-15

Verdict: PASS
Completion gate: VERIFIED

- 范围：本主题 tasks.md 的五成员范围、依赖、验收与未来对账；只修改合同工作树。
  不认证任何成员产品、集成批次、aggregate 或发布完成，不修改 main。
- 角色/方法：新建冷上下文 Claude Agent / claude-fable-5-2 独立只读复评，
  T3 actual model=claude-fable-5-2，配置 effort=medium；主代理 Codex 核对
  精确候选与发现处置并记录正式结论。订阅余量未知；未切换计费渠道。
- 复评输入：HEAD `aee4067f650add968477cbbd8d75c40084635634`，tasks.md blob
  `b77ca4bb8f49473c52c39ae4c5b084bf444df6ee`。主代理重新核对该 blob 一致。
  候选仅 tasks.md 与本评审记录变化。复评不重复未变 L0，不运行产品测试。
- V070-R4-F1 closed：需求文本修订与独立评审属于成员的文档流程，Task 8
  仅消费该前提形成最终组合验收结论，不新增开工阻塞。
- V070-R4-F2 closed：每个新成员批次均须检查当时 main 的 schema/spec 兼容。
- V070-R4-F3 closed：Task 2 承接受限 roadmap 撤回/版本方向对账，仍不在本次
  修改 main，也不增设成员清单。
- V070-R4-F4 closed：安装状态归属、JSONL/OTel 计量归属及实际构建类型边界已区分。
- 无新阻塞发现。辅助会话行的 classification/ownership 在上下文中指计量归属；
  不引入另一项保证。aggregate 准则处置的实际提供方机制仍须在该边界解析，
  本次不制造新机制或改写旧节点。
- 判定依据为用户当前成员决定与 Branching 的版本契约成员权威；main roadmap
  仍是旧提案基线，按用户明确决定留待授权集成/收尾处理，不能声称其已同步。
- 复评后同步仅勾选 Documents Review 并把当前评审入口指向本轮；五成员、任务
  边界和验收语义未改变。完成证据须以显式 preserves 与 target-bound roll-up
  复用输入语义评审，document_set/l0 在最终文档态核对，不重标旧观察。

### Orchestration checkpoint

authority_epoch=2；已消费请求 `v070-scope-e1-research-20261116`、
`v070-scope-e2-review-r4-20261116`、`v070-scope-e2-review-r5-20261116`。
提案 Claude Opus 5.5 / medium；两次独立评审为不同冷上下文的 Claude Fable 5.2 /
medium。只进行一轮修复/复评。作者与评审使用同一 Claude harness 的不同上下文，
由 Codex 主代理负责全部权威写入；独立性来自冷上下文与只读角色，不声称跨厂商评审。
文档 carrier 沿用 `ad-v0-7-0-contract-doc-tasks-design`；assemble 保持开放。
已完成本轮最终态文档 gate；当前仅待授权提交，不包含任何 Git 交付。


### Final evidence and handoff

- 最终 HEAD：`aee4067f650add968477cbbd8d75c40084635634`；tasks.md blob：
  `fb2a914ae41cac4eea7d7c8ad9ccf2330894a9f4`；recipe 为
  `sha256(head=<HEAD>;document=<blob>)`，fingerprint：
  `64bcc148fb02aa494d8d12c8f7429a3fdcd3c86e7a99906568902e6225d384bd`。
- WorkUnit：`urn:cev1:github.com/kitdine/agent-deck:work-unit:v0-7-0-contract:tasks.md`。
  ContentState：`urn:cev1:github.com/kitdine/agent-deck:content-state:64bcc148fb02aa494d8d12c8f7429a3fdcd3c86e7a99906568902e6225d384bd`。
- 输入评审态：`urn:cev1:github.com/kitdine/agent-deck:content-state:81493210dcefc5374cee3dddbba557b7a80bba1f5aaf58b879ed121f06194b20`。
  最终 scope 通过显式 preserves 和 target-bound rolls_up 复用其独立评审，
  document_set 与 l0 是最终态直接观察。8 个新节点回读一致；11 条关系预检
  全部 ok，写入 11 条。固定 gate-status 查询最终态 VERIFIED 3/3，missing、
  invalidated、unresolved 均为空。旧观察及历史交付元数据未改写。
- 最终 tasks.md 状态下 `python3 scripts/check-docs.py`、
  `python3 scripts/check-review-records.py --base HEAD docs/topics/v0-7-0-contract/reviews/tasks.md`、
  `git diff --check` 均通过。仅本记录随后同步 gate 结果，并再次检查记录结构。
- Beads 两个移出成员的 candidate-v0.7.0 标签已移除，保留各自原生命周期；
  版本规划与 assemble 已记下新的成员决定，未接管两个新增主题的任务。
  文档任务移交 awaiting_commit；aggregate、成员集成和版本收尾保持开放。
- 本次无 commit、push、PR、merge、安装或发布。main 的两份规划文档修改
  已按用户决定撤回；后续全局投影仅由授权的集成/Task 2 承接。
