---
status: historical
retired: 2026-12-19
topic: v0-10-0-contract
subject: tasks.md
---

# v0.10.0 版本契约评审

## Round 1 — 2026-12-08

### 📋 文档独立评审

📊 综合评分 6.5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

Antigravity 的冷上下文评审使用 `gemini-4-neon-high`，请求 `v0100-contract-review-01`。对象为 `t3/v0100-contract-design` 上的 `tasks.md`，HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，Git blob `a78853b8521c9f10571ff6fb575bb3ff49ef2428`，SHA-256 `52b99a49a0981260b7f97a53c35704efaa97ffcd274ce37fbd3d8610ab01d35c`。当时核对的产品基线为 `e36484927f09d91987567da8dd989fb3c533852d`。评审范围限版本成员和联合验收设计。

### 🔴 必须修复

- **V0100-CT-R1-F1 · P2 · open**。成员表第 32 行缺少节点自身、全部后代、合计三个口径及普通 fork 的独立性。“新记录”没有指明是请求级 `token_usage_record`。需恢复这几项已决定的边界，保留继承段排除及 19 个跨轮压缩请求去重的条件。
- **V0100-CT-R1-F2 · P2 · open**。联合验收第 44 行允许使用父节点自身用量为零的树，错误地把子用量记入父自身也可能通过。组合输入须包含父自有请求、后代请求、独立普通 fork 及有价与未计价调用。应能分别复核子归属、父的三项数值、独立 fork 和重扫后的全局合计。
- **V0100-CT-R1-F3 · P2 · open**。第 35 行要求活持有者始终独占，但第 43 行只观察初次竞争。验收还须覆盖持有期间的保护和正常释放后的交接，并明确旧空锁或残缺锁保留原文件，经人工确认后恢复。

### 🟡 其他待修复事项

- **V0100-CT-R1-F4 · P3 · open**。第 33 行把实际模型解析窄化为观察后端切换。应同时覆盖固定别名和已证实的变更，标明其他别名也需要证据，未证部分须可见。第 35 行摘要需要完整表述防止新版产生空锁或残缺锁。

### 🟢 已覆盖的行为

四个版本成员均可追溯。两个计价成员独立验收，Memories 是设计输入。本地候选验收、实际 Git 装配和发布各有边界。草案没有勾选尚未完成的实现或评审。

### 📝 证据与结论

`bash scripts/check-topic-docs.sh v0-10-0-contract` 与 `python3 scripts/check-docs.py` 均退出 0。评审还检查了未跟踪的 `tasks.md` 确实进入结构检查清单，三个本地引用和锚点有效。起草 HEAD 比当时的主线少 16 个提交。评分分项为前提有效性 9、当前契约一致性 8、场景覆盖 5、决策完备性 5.5、内部一致性 8、耦合 9、假设依赖 6、规则与实际 9.5，均以 10 分计。主控另用 CEv1 原生 gate 查询该 HEAD 和文档 blob，结果为 `missing_work_unit`。本轮只审文档，四项发现均在该文档内修复。

## Round 2 — 2026-12-08

### 📋 文档独立复评

📊 综合评分 9.4/10

Verdict: PASS

Completion gate: VERIFIED

Antigravity 的全新冷上下文复评使用 `gemini-4-neon-high`，请求 `v0100-contract-rereview-02`。审查对象为工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294` 的 `tasks.md`，Git blob `48e89ea005cc1d206f4bff3774fbe186d9ee4282`，SHA-256 `f17c7db0635eef20bb6e6a8c4df50824425756099edabb34296d0b7526a119a6`。范围为版本成员、本地联合验收条件和用户 12 月 8 日确定的 CLI 与菜单栏健康页警告。产品基线为 `e36484927f09d91987567da8dd989fb3c533852d`。

### 🔴 必须修复与其他待修复事项

本轮无新增发现。

### 🟢 上轮发现处置

- **V0100-CT-R1-F1 closed**。成员表明确了自身、全部后代和合计的关系。普通 fork 独立。请求级 `token_usage_record` 优先，旧格式回退，验收覆盖继承段排除和 19 个跨轮压缩请求。
- **V0100-CT-R1-F2 closed**。组合夹具分别赋予父节点、子节点、更深后代与独立 fork 可区分的非零用量，包含有价及未计价调用。可按请求预计算父节点三个数值，再核对全局及重扫结果。
- **V0100-CT-R1-F3 closed**。成员条款与联合验收均要求持有期间保护活跃持有者，正常释放后交接，旧版空锁或残缺锁保留原文件并由人工确认恢复。
- **V0100-CT-R1-F4 closed**。固定别名及后端变更均须有适用证据，其他已证实的别名可复用映射，缺证状态可见。修复边界覆盖新版空锁和残缺锁。

### 📝 证据与结论

复评读取修订后的成员表和联合验收条款，对照第一轮四项关闭条件及当前 CLI 核心规范。CLI 和菜单栏健康页以相同本地价目表核对过期及未过期状态。三端实际渲染计价依据和部分未计价的要求继续由计价成员验收。独立复评在该文档指纹上执行 `bash scripts/check-topic-docs.sh v0-10-0-contract` 与 `python3 scripts/check-docs.py`，两项均通过。第一轮的基线关系和未跟踪文档检查覆盖仍适用。评分分项为前提、契约一致性、场景、决策完整性、内部一致性、耦合、规则与实际各 9.5 分，假设依赖 9.0 分。通过范围限契约文档。主控据此将文档自身的 Review 格置为完成，成员实现与版本装配仍待各自验收。

终态 `tasks.md` blob `b316eb07c37f22885aa2e6e9d08ff3614d102c2d` 的 CEv1 门禁为 3/3。语义复用已核实的单格状态差异，终态的专题结构、链接和评审记录检查均退出 0。随后用户选择了父侧 Guardian 精确用量单列小计。此轮结果保留在上述内容状态，新合计规则在后续候选审查。

## Round 3 — 2026-12-08

### 📋 文档独立复评

📊 综合评分 9.4/10

Verdict: PASS

Completion gate: VERIFIED

Antigravity 的冷上下文复评使用 `gemini-4-neon-high`，请求 `v0100-contract-guardian-review-03`。原件为 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294` 的 `tasks.md`，Git blob `b34c7ff700ecc482a61df7ec9cc7a24e871fe6f5`，SHA-256 `952b24317fef9049668771d7113736f66284770e37a6e21f99f0ebfbe2bf5184`。

### 🟢 核对范围和历史处置

用户决定「计入发起会话所在树的 Guardian 单独小计，并入树合计；找到子记录后归到子会话」。第 32、44 行把仅有父侧准确记录的请求放入该树的小计，以发起者和响应 ID 为依据，在树合计和全局各计一次。小计不占用父自身费用，也不增加会话数。匹配子记录到达时，同一请求从小计移入子自身，成为后代汇总的一部分。子先到、重复输入及重扫都应得到一致归属。同一计价依据下树与全局金额稳定，未知金额继续可见。

复评核对了修订与三端计价、作用域和版本契约职责的一致性。R2 对未变条款的证据继续适用，V0100-CT-R1-F1、V0100-CT-R1-F2、V0100-CT-R1-F3、V0100-CT-R1-F4 维持 closed。

### 📝 证据与结论

本轮没有新增发现或待修复事项。评审在原件上运行 `bash scripts/check-topic-docs.sh v0-10-0-contract` 及 `python3 scripts/check-docs.py`，退出码均为 0，并直接核对 HEAD、Git blob 与 SHA-256。评分为前提、当前契约一致性、场景、决策、内部一致性、耦合、规则与实际各 9.5 分，假设依赖 9 分。通过范围限版本契约的验收设计。

## Round 4 — 2026-12-09

### 📋 独立评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-contract-amend-review-r1`。Claude Code 在独立冷上下文只读评审，实际模型 Claude Sonnet 5.5，effort 为 high。本轮修订作者是 Antigravity 的 Gemini 4 Hydrogen。工作树 HEAD `08427e356b2f0919ebff364044f67f3fef37fbb0`，送审文档 blob `e667e5f50fd085ea7f32daca6a47e5dac930d7b1`。修订的起因是用户 2026-12-08 把 `codex-auto-review-pricing` 与 `antigravity-t3-acp-source` 纳入 v0.10.0，Round 3 的 PASS 针对旧内容。

### 🔴 待修复发现

- **VC-TASKS-R4-F1 · P2 · open**。位置：`tasks.md:36`。ACP 成员的来源写成 `ad-antigravity-t3-acp-source`，这个 ID 不存在，只是七个 bead 的公共前缀。正确的是 `ad-antigravity-t3-acp-root-as-source`。
- **VC-TASKS-R4-F2 · P2 · open**。位置：`tasks.md:43`。契约把计价的发布说明载体写成其「主题收尾：稳定契约回写」一节，但该节只列 `docs/specs/` 的目标章节，计价的三份文档里没有任何发布说明内容。关闭条件：如实写明这是尚未落地的前置要求，待计价成员文档补入后以其为载体。
- **VC-TASKS-R4-F3 · P2 · open**。位置：`tasks.md:56`，对照 `49`。契约称计价 #1、#2 不触及共享面、可先行开发，但它自己列出的共享文件含 `internal/usage/usage.go`、`request_pricing.go` 与 `cmd/agentdeck/main.go`，计价 #1、#2 都改前两个文件，#5、#6 改 `main.go`。会话树提交 `a6b73a8e` 改了 `readPriceResolver.priceForEvent`，计价 #2 的路由判定依赖它，属于语义交叉。关闭条件：按实际文件重叠重新分类，或写明已核对为只需文本层变基并给出依据。
- **VC-TASKS-R4-F4 · P3 · open**。位置：`tasks.md:49-51`。漏列的重叠：`internal/usage/catalog_pricing_test.go`；`cmd/agentdeck/e2e_test.go` 与 `gui-json-contract.json` 上 ACP 任务 4 的停止规则和计价合法重生成金标之间的相互作用；`internal/desktop/serving_cache_test.go`；`docs/specs/cli-design.md` 版本历史表的同类条目。
- **VC-TASKS-R4-F5 · P3 · open**。位置：`tasks.md:49`、`50`、`55`、`56`。指代不清与任务文件集合不准：会话树任务 3 的自指表述；计价 #4 不改 `main.go` 与 `usage.go`；`e2e_test.go` 的归属写错；会话树与 ACP 无重叠的陈述漏了任务 1、2；「共享面任务合入」与「按完整专题纳入」口径不一。
- **VC-TASKS-R4-F6 · P3 · open**。位置：`tasks.md:11`、`34-36`、`49`、`50`。易过期内容：转述的成员进度、不带日期的 `main` 位置、未通过评审的计价架构里的函数与符号名、计价内部的再生顺序。关闭条件：成员状态指向各自矩阵，`main` 位置带日期，删去这些名字与内部顺序。
- **VC-TASKS-R4-F7 · P3 · open**。位置：`tasks.md:34`、`35`。「界面文档已通过」比成员记录说得满。计价的 CLI 与菜单栏界面文档评审结论是 PASS，但门禁未核实，终版阶段在架构评审之后。
- **VC-TASKS-R4-F8 · P3 · open**。位置：`tasks.md:61`、`65`、`66`。联合验收导语没覆盖 ACP 来源；第 4 条误搬了会话树的「树」；第 3 条没说明注入夹具身份表的核对走带 `pricingacceptance` 标签的构建，其证据不代表发布构建。
- **VC-TASKS-R4-F9 · P3 · open**。位置：`tasks.md:33-36`。成员标识不一致：会话树缺分支与提交，计价缺分支名且设计文档尚未提交。

### 已核对属实的部分

两个 Lane A 修复的提交内容、文件清单与边界；计价与 ACP 成员的任务范围、内部依赖、非目标；会话树不改 Core Schema；`prototype/src/Cli.jsx` 三方合并无冲突；`main` 与各基线的祖先关系；契约 topic 的矩阵与文档结构。

### 证据与未审范围

评审用 `git show --stat` 核对四个修复提交，用脚本求三个成员任务矩阵与会话树实际改动的文件交集，并只读查询了 Beads。两项文档结构检查退出 0。没有通读计价架构全文，没有读会话树任务 3 的未提交实现细节，没有运行测试。

## Round 5 — 2026-12-09

### 📋 独立复评

📊 综合评分 8.6/10

Verdict: PASS

Completion gate: NOT_VERIFIED

请求 `v0100-contract-amend-review-r5`。Claude Code 在独立冷上下文只读复评，实际模型 Claude Sonnet 5.5，effort 为 high。本轮修订作者是 Antigravity 的 Gemini 4 Neon。工作树 HEAD `08427e356b2f0919ebff364044f67f3fef37fbb0`，送审文档 blob `12b02edad989fde04aac3b445ee41ba5812578b9`。门禁保持未核实，待下列 P3 关闭后对最终内容记录证据。

### 上一轮发现的处置

VC-TASKS-R4-F1 至 F9 全部关闭。评审用只读 Beads 查询确认了六个成员 ID，核对了各成员的分支与提交。对计价任务与会话树重叠的对照表，评审独立用计价任务矩阵的文件清单与 `a6b73a8e` 及会话树任务 3 在途改动求交集，逐行文件归属一致，没有漏行；标为语义交叉的 #2、#3、#7 与标为文本层的 #1、#6 经读 diff 核对属实。

### 🟡 待修复发现

- **VC-TASKS-R5-F1 · P3 · open**。位置：`tasks.md:49-61`。对照表没有说明依据与时点：计价一侧取自未通过评审的矩阵，会话树一侧含任务 3 的在途改动，矩阵未点名的测试文件不在交集内。`price_freshness` 这个字段名只出现在评审未结束的计价文档里。关闭条件：补依据与时点声明，写明各任务实现前在届时基线重算交集。
- **VC-TASKS-R5-F2 · P3 · open**。三处性质刻画不准：`catalog_pricing_test.go` 里一条用例的行为期望被改写，不只是文本层；计价 #1、#4 与派生缓存头里会话树新增的 `TreeIndex` 有耦合；`fixtures_test.go` 改的是夹具生成器，夹具须由含该生成器的基线再生。
- **VC-TASKS-R5-F3 · P3 · open**。位置：`tasks.md:9`、`71`、`86`。「性质」列不影响次序，纯文本层重叠的任务同样被推迟；会话树合入 `main` 需要另行的交付授权，契约没有交代授权前计价如何取得实现基线。
- **VC-TASKS-R5-F4 · P3 · open**。会话树的隔离验收与计价 #5 共用 `scripts/check-macos-widget-registration.sh` 与本机 WidgetKit 宿主，未登记。
- **VC-TASKS-R5-F5 · P3 · open**。位置：`tasks.md:76-81`。联合验收没有 statusline 成员的对应项；对照表识别出的两个语义交叉点没有落到验收条款。
- **VC-TASKS-R5-F6 · P3 · open**。位置：`tasks.md:87`。发布说明收口只点名 ACP 与计价。会话树的解析版本由 10 升到 12 会整体重读 Codex 来源，空锁修复的人工确认后恢复是用户可见行为，契约没有说明这两项有无条目。
- **VC-TASKS-R5-F7 · P3 · open**。两处措辞：会话树的「任务 3」未写任务名，容易与计价 #3 混淆；`cli-design.md` 版本历史表新增条目目前只有 ACP 明写。

### 证据与未审范围

评审读了 `a6b73a8e` 在八个相关文件上的 diff 与会话树任务 3 在途改动的四个文件，核对了 `main` 位置与四个 Lane A 提交的文件清单。两项文档结构检查退出 0。没有通读计价与 ACP 的架构全文，没有运行测试。计价文档正在第 9 轮修订，结论针对评审当时的内容。

## Round 6 — 2026-12-09

### 📋 独立复评

📊 综合评分 8.8/10

Verdict: PASS

Completion gate: NOT_VERIFIED

请求 `v0100-contract-amend-review-r6`。Claude Code 在独立冷上下文只读复评，实际模型 Claude Sonnet 5.5，effort 为 high。本轮修订作者是 Antigravity 的 Gemini 4 Neon。送审文档 blob `5bc56f89ffbd58c2056c8454ffc84c649b2b17e0`。上一轮 blob 不在对象库，评审通读全文并逐处对照成员事实来源。

### 上一轮发现的处置

VC-TASKS-R5-F1 至 F7 全部关闭。评审读了 `a6b73a8e` 对 `catalog_pricing_test.go`、`derived_cache.go`、`fixtures_test.go` 的 diff，三处改写与之相符。计价任务按性质分成两类的划分与计价内部依赖自洽，#6 先行可行。共用 Widget 注册脚本、会话树解析版本升级与空锁人工确认恢复在成员文档与修复记录里都有出处。

### 🟡 待修复发现

- **VC-TASKS-R6-F1 · P3 · open**。位置：`tasks.md:84`。联合验收第 2 条的 Guardian 交叉断言没有成员文档出处，在 CLI 与 JSON 层也观察不到：父侧独有的请求不进入调用页，路由只在逐笔调用明细里出现。生产身份表没有区间，「不命中区间」在发布构建下恒真。关闭条件：删去，或改成可观察的结果并指明归属任务。
- **VC-TASKS-R6-F2 · P3 · open**。位置：`tasks.md:75`、`53`。第一类写「纯文本层重叠」，但 #1 行同时写有派生缓存头耦合。
- **VC-TASKS-R6-F3 · P3 · open**。位置：`tasks.md:75`、`76`。「合入时」的对象不明；第二类基线写「含会话树全部任务的代码」，按字面要等验收与文档收尾任务结束，比代码重叠要求的更严。
- **VC-TASKS-R6-F4 · P3 · open**。位置：`tasks.md:85`。「警告语义不变」有歧义，两个成员都会新增警告。
- **VC-TASKS-R6-F5 · P3 · open**。位置：`tasks.md:34`、`43`。计价「不改」的两个版本符号名只出自未通过评审的架构文档，「Core Schema 40」的数字在计价文档里没有。

### 证据与未审范围

评审核对了六个成员的分支与提交、`main` 的位置。没有重新核对 ACP 的各项上限数字，没有读 Beads，没有运行文档检查与测试。计价文档仍在第 9 轮修订，结论针对评审当时的内容。

## Round 7 — 2026-12-09

### 📋 独立复评

📊 综合评分 8.9/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-contract-amend-verify-r7`。Claude Code 在独立冷上下文只读复评，实际模型 Claude Sonnet 5.5，effort 为 high，范围限定为上一轮五项发现的关闭与本轮差异。本轮修订作者是 Antigravity 的 Gemini 4 Neon。送审文档 blob `92eaba501aed78f0db72e70f7a7f340e13fca05c`。

### 上一轮发现的处置

VC-TASKS-R6-F1 至 F5 全部关闭：

- F1：联合验收第 2 条已删去 Guardian 与计价身份判定的交叉断言，重叠对照表 #2 行写明由计价 #2 在包级验证里于届时基线上核对。计价任务矩阵的开始条件已有对应核对项。
- F2：第一类定义去掉「纯」，注明 #1 的派生缓存头耦合及其端到端回归后移到 #4。
- F3：「合入时」改为并入计价专题分支或版本装配时；第二类基线门槛改为含会话树任务 1 至 3 通过评审的产品代码，任务 4、5 再引入代码修复由计价变基并重核。
- F4：警告语义改为既有警告码与 `partial` 语义保持、两个成员新增的警告并存。
- F5：计价「不改」承诺不再带版本符号名与数字。

### 新发现

无。全文没有未关闭的发现。

### 遗留事项

- 计价第二类任务实现基线的承载形式待用户决定后在契约登记。
- 计价任务矩阵的开始条件目前比契约的两类划分更严，没有 #1、#6 先行的安排，待计价文档修订时对齐。这两项都不是评审发现。

### 证据与未审范围

评审没有重新核对 ACP 的上限数字，没有读 Beads，没有运行文档检查与测试。作者在该 blob 上运行四项文档检查均退出 0。证据门禁针对内容状态 `ebdcf27fecacba00c69c863135102cb1ed18c651897b3cbb210531af8d3a3d88`，`scope`、`document_set`、`l0` 三项准则均有通过证据。提交时 `tasks.md` 只多一处 Review 勾选。

## Round 8 — 2026-12-09

### 📋 独立复评

📊 综合评分 7/10

Verdict: FAIL

Completion gate: FAILED

增量修订的独立评审，请求 `v0100-contract-serial-order-review-01`。Antigravity 在全新冷上下文只读评审，实际模型 Gemini 4 Neon high。修订作者是 Claude Code 的 Claude Sonnet 5.5，请求 `v0100-contract-serial-order-delta-01`。工作树 HEAD `277f6c50`，文档 blob `051049584277553cc02ce568d4e855cbb513eaac`，修订前为 `c9a962fc929a3c70783e9f3d73d1ca5c2a5686d6`，评审开始与结束时相同。修订写入三件事：用户 2026-12-09 决定会话树与计价串行，重叠表的三处事实更正，`ad-iw8e` 的缺陷修复线纳入本版。评审只看差异及其对全文一致性的影响。

### 🔴 必须修复

- **VC-SO-R1-F1 · P2 · open**。位置：重叠表更正 (b)。写会话树把事件键改为 `codex:response:<响应摘要>`、执行线程不进入响应键，与代码不符：`internal/usage/codex_response_ledger.go` 的 `codexLedgerKey` 生成 `codex:response:<响应摘要>:<scope>:<thread>`，归并范围与执行线程或发起线程进入事件键，只有物理路径不进入。计价 #5 以 `client` 与 `event_key` 的摘要为对账身份键，这处错误会影响后续核对。关闭条件：改正键格式，删去执行线程不进入响应键的说法，写明 `session_id` 在执行记录与仅父侧 Guardian、未定归属记录里的取值，以及只有响应账本事件使用该命名空间。
- **VC-SO-R1-F2 · P2 · open**。位置：重叠表 #5、#7、#8 三行与「合入顺序与实现基线」的导语。仍写按性质分两类决定实施次序、以含会话树任务 1 至 3 的产品代码为基线，与串行决定矛盾。关闭条件：导语去掉分两类的说法，三行的实现基线统一为含会话树的 `main`。
- **VC-SO-R1-F3 · P2 · open**。位置：成员表会话树与两个计价成员行、发布说明条目一段、时点声明一段、共享原型一句。修订引用了计价分支提交 `0b2bc702` 与会话树提交 `9245bb1c`，同文仍写计价设计文档尚未提交、发布说明条目尚未落地、任务矩阵尚未通过评审、`terminal-and-json` 是在途改动。关闭条件：这几处与两个提交的事实对齐，并注明计价 `tasks.md` 的开始条件仍待按串行决定对齐。

### 🟡 待修复发现

- **VC-SO-R1-F4 · P3 · open**。位置：`ad-iw8e` 成员行、Core Schema 一段、合入顺序、联合验收。来源列不应加「调查记录」的标注；分支 `t3/fix-scan-runtime-stale-round` 已建立，不是待建立；交集核对结果写入修复记录的意思要写清。Core Schema 一段漏列该成员；合入顺序没有它的规则；另两条 Lane A 都有联合验收条目，它没有。关闭条件：四处补齐，联合验收新增一条，指向修复记录而不复述缺陷内容。
- **VC-SO-R1-F5 · P3 · open**。位置：文档矩阵。实质修订未通过复评前，`tasks.md` 的 Review 格不应保持勾选。关闭条件：取消勾选，复评通过后再勾。

### 已核对成立的部分

串行决定与「两个都纳入本版」的原话逐字准确，没有夹带用户未决定的内容，没有改动其他成员的验收边界。计价 #4、#9 降为文本层加验证依赖，评审逐项查证属实：会话树在 `presentation.go` 只追加一行，改了夹具生成器而没改三份夹具产物与 `gui-json-contract.json`，#9 只在 `doctor` 传入 `Now`。`ParserVersion` 由 10 升为 12、#5 的身份键、依赖单向、两个提交双向 `merge-tree` 0 冲突、未提交的 #1 改动与会话树改动行区间不相交，都属实。四项 L0 检查退出 0。

### 未审范围

没有重评差异之外的既有条款，没有通读缺陷修复工作树里的代码，没有运行测试。成员表 ACP 行只列 `b0d33b5d` 而该分支已有后续提交，本轮差异未引用，未列为发现。

## Round 9 — 2026-12-09

### 📋 独立复评

📊 综合评分 8.8/10

Verdict: FAIL

Completion gate: FAILED

差异复评，请求 `v0100-contract-serial-order-review-02`，由 Round 8 的评审 Antigravity Gemini 4 Neon high 在原评审线程进行；修复作者是 Claude Code 的 Claude Sonnet 5.5，请求 `v0100-contract-serial-order-delta-02`。HEAD `277f6c50`，文档 blob `279f012b0af94fc05fabb455e7e60e2f263504da`，评审开始与结束时相同。

### 发现处置

**VC-SO-R1-F1 至 F5 closed**。F1：评审逐句对照 `codex_response_ledger.go` 的 `codexLedgerKey` 与 `settleCodexResponse`、`usage.go` 的重置删除语句和会话树架构，键格式 `codex:response:<响应摘要>:<scope>:<thread>`、`scope` 只取 `execution` 与 `guardian`、四种记录的 `session_id` 与键锚点、只有响应账本事件使用该命名空间，均属实。F2：导语与 #5、#7、#8 三行统一为含会话树的 `main`。F3：成员表、发布说明条目、时点声明与共享原型一句已与两个分支的提交对齐。F4：`ad-iw8e` 在成员行、Core Schema、合入顺序、联合验收四处口径一致，新增的联合验收第 6 条与另两条 Lane A 写法一致，没有复述缺陷内容。F5：Review 格已取消勾选。ACP 行三个提交的含义、缺陷分支状态、计价 #1 与 #6 首轮 FAIL 且代码未提交，评审核实属实。

### 🟡 待修复发现

- **VC-SO-R2-F1 · P3 · open**。位置：两个计价成员行。把合并 `origin/main` 的提交 `9daf12e3` 归入了设计文档集与原型提交；成员 B 一行没有说明 #6 的未提交实现在独立分支 `t3/pricing-catalog-freshness`。关闭条件：把 `9daf12e3` 移出或单独注明是合并提交；注明 #6 实现所在分支。
- **VC-SO-R2-F2 · P3 · open**。位置：会话树成员行。新写的「任务 4 在途，任务 5 未开始」是易过期的进度转述，与「成员状态指向各自矩阵」的原则不符，行末已有指向该专题 `tasks.md` 的句子。关闭条件：删去这句，保留提交列表与指向句。

全文没有残留与串行决定矛盾的句子。四项 L0 检查退出 0。没有重评本轮未改动的条款，没有运行测试。

## Round 10 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.3/10

Verdict: FAIL

Completion gate: FAILED

差异复评，请求 `v0100-contract-serial-order-review-03`，评审同 Round 8，Antigravity Gemini 4 Neon high；修复作者 Claude Code Claude Sonnet 5.5，请求 `v0100-contract-serial-order-delta-03`。HEAD `277f6c50`，文档 blob `411542d47412714dad98441d770dd42a1d6b9ab7`，评审开始与结束时相同。相对上一轮的改动只有版本成员表的三行。

### 发现处置

**VC-SO-R2-F1、VC-SO-R2-F2 closed**。`9daf12e3` 已移出设计文档提交并单独注明是合并 `origin/main` 的提交，成员 B 行写明 #6 的未提交实现在分支 `t3/pricing-catalog-freshness`；会话树行删去了任务 4、5 的进度转述。`ad-iw8e` 成员行的「尚无提交、实现在途；修复记录待落地」评审判定保留：该缺陷线没有可指向的成员矩阵，修复记录尚未落地，这句是交代为何没有提交与记录链接的基线说明，且可从仓库核实；修复记录提交后改为登记提交并指向记录。

### 🟡 待修复发现

- **VC-SO-R3-F1 · P3 · open**。位置：计价成员 B 行。写入了本机临时工作树的绝对路径，含用户名且随清理失效，正式文档不得引用；表内其余各行只写分支名与基线提交。关闭条件：删去该路径，只保留分支名与基线提交。该路径出自主控给修复作者的说明。

四项 L0 检查退出 0。

## Round 11 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.6/10

Verdict: PASS

Completion gate: VERIFIED

差异复评，请求 `v0100-contract-serial-order-review-04`，评审同 Round 8，Antigravity Gemini 4 Neon high。HEAD `277f6c50`，文档 blob `2a0b17c2aed38ab3d2270ee9524e26042f78bc59`，评审开始与结束时相同。相对上一轮只删去计价成员 B 行里的本机工作树路径；这处删除由主控按 Round 10 的关闭条件直接完成。

**VC-SO-R3-F1 closed**。全文不再含本机绝对路径。Round 8 至 10 的八项发现全部关闭，本轮没有新发现。四项 L0 检查退出 0。没有重评本轮未改动的章节，没有运行测试。

CEv1 对内容状态 `13b992a00b57ab7ec8e40bf001c4dc97a7c1961f0a96308924967d96cb668a7b` 返回 VERIFIED，三项准则全部通过。评审通过后主控勾选文档矩阵的 Review 格，除此之外提交内容与评审的 blob 相同。

## Round 12 — 2026-12-09

### 📋 独立文档评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-contract-amend-fix-lines-review-r1`，冷会话，Claude Code 的 Claude Opus 5.5，只读，评审自报档位 low。作者是 Claude Code 的 Claude Sonnet 5.5，请求 `v0100-contract-amend-fix-lines-02`。独立依据：评审与作者模型不同、会话不同，评审没有参与修订；Antigravity 的 Gemini 周额度只剩 2%，没有其他可用 harness。HEAD `22bca8d9`，候选未提交，只改本契约 `tasks.md`。修订内容：纳入 Lane A 修复线 `ad-eu0w` 与 `ad-0zhl`，补记 `ad-iw8e` 与 ACP 任务 4 的交付提交，按实际文件交集改写「无重叠」表述，联合验收新增第 7、8 点。

### 发现

- **VCA-R1-F1 · P2 · open**。`ad-iw8e` 成员行仍写修复记录待落地，与同文「已落地」矛盾。
- **VCA-R1-F2 · P2 · open**。Core Schema 段落的全称句无据覆盖了尚未提交的 `ad-0zhl`，也没有收录 `ad-iw8e`、`ad-eu0w` 修复记录里已有的不变声明。
- **VCA-R1-F3 · P3 · open**。「合并时会冲突」预告的出处写成两份修复记录，实际只出现在 `watch-stale-inventory-scan` 记录的两轮评审小节与 Beads `ad-eu0w` 的评论里。
- **VCA-R1-F4 · P3 · open**。联合验收第 7 点比第 6 点少一句交集复核。
- **VCA-R1-F5 · P3 · open**。两条新成员行复述了缺陷机制。
- **VCA-R1-F6 · P3 · open**。一句话把提交 `c0ffcb2c` 的写入动作说成用户决定；`ad-0zhl` 的用户原话在 Beads 里只有转述。

### 已核实

各提交存在且与分支头一致；ACP 任务 1 至 4 与提交的对应、各修复的改动文件属实；六组 `git merge-tree --write-tree` 全部无冲突，文件级交集只有 `a0fbf606` 与会话树 `9245bb1c` 共用的 `cmd/agentdeck/main.go`。成员范围、串行顺序、用户原话与授权边界未被改动。三项文档检查退出 0。

## Round 13 — 2026-12-09

### 📋 独立复评

📊 综合评分 9/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

同一评审线程与模型，只读，评审自报档位 low；独立依据同 Round 12。HEAD `22bca8d9`，候选 blob `940316c69a26404eda58fb6fa6e54a45185efa7b`。

### 上一轮发现的处置

VCA-R1-F1 至 F6 全部 closed：成员行与 Core Schema 段落按现状改写并逐成员给出依据，预告出处改正，第 7 点补上交集复核，成员行压缩为标题级标识。`ad-0zhl` 的用户原话「都纳入本版」与出处已由主控补记到 Beads。

### 新发现

- **VCA-R2-F1 · P3 · open**。差异区间写法前后不一致：一处仍是两点区间，另一处把三点差异说成相对 `fe82b2f9`，实际比较的是各自的 merge-base。结论成立，但按字面重核会得出并不存在的共同文件。

评审另提醒：契约里 `ad-eu0w` 修复记录「尚未提交」是过渡状态，记录提交后要同步改写。

## Round 14 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

同一评审线程与模型，只读，评审自报档位 low；独立依据同 Round 12。HEAD `22bca8d9`，候选 blob `2351f2093cccc3c4a78c805db0fad9380974d47e`，评审开始与结束时相同，主控提交前复核一致。

**VCA-R2-F1 closed**。两处差异区间统一为三点写法，并注明 ACP 与会话树的 merge-base 分别是 `72bf95ea`、`3f5530da`，评审用 `git merge-base` 核对一致。过渡句已换成事实：`ad-eu0w` 修复记录的交集核对一节以 `68d4abbd` 提交并推送，只改修复记录，代码与测试仍是 `a0fbf606` 的内容；评审逐行核对了该记录对 ACP、会话树与扫描修复的交集转述。装配后的语义核对仍写作未执行。本轮没有新发现，三项文档检查退出 0。

`ad-0zhl` 的改动文件与 Core Schema 结论仍待其修复记录落地，契约如实写作不作结论。CEv1 对内容状态 `0f3d2b638f62e4914dc1c353f53db8fa8f45c32e09f37b557926786b6cc8d02a` 三项准则全部通过。

## Round 15 — 2026-12-10

### 新增 macOS 小组件可读性与超大号布局成员

Verdict: FAIL

Completion gate: NOT_VERIFIED

独立局部评审 `v0100-contract-widget-membership-review-01`，OpenCode，评分 8.5/10。基线 `2a2c44c80d98ca9c1c8420822eaa808c3983952d`，送审 tasks.md blob `bc5d1d68e8725b318fdcfb1eef3f1aa6195731ee`。成员由九项增至十项、字号及进度条与 XL 合并为一项均符合用户要求。专题结构、空白及三个文档链接通过定向检查。

- **MWR-VC-R15-F1** 需将 XL 三端同显限定为显示各端实际可用字段，并在其中一端缺数或失效时保留另两端。
- **MWR-VC-R15-F2** 需写明额度以外的 XL 选择以可验证的新信息用途为准。首稿没有明确约束其他尺寸与新类别的选择。
- **MWR-VC-R15-F3** 需将旧成员的 schema 和无文件交集结论限定于已核对的成员，新专题的快照、配置及视图交集另行核对。

随后用户明确中号保留全部窗口、必要时缩字，XL 始终三端且主副选择只决定顺序，又要求额度编辑器移除「无」、超大号覆盖更多用途并允许新增种类。修订稿把一项非额度 XL 信息任务纳入交付边界，并将独立的客户端用量对比列为首选新增类别。以上项目在修订稿接受独立复评前保持开放。

## Round 16 — 2026-12-10

### 小组件成员条款与联合验收

Verdict: FAIL

Completion gate: NOT_VERIFIED

OpenCode 独立局部复评，9/10。基线为 `2a295f397fbe8584c1549e207cbbcda75d793361`，送审文档 blob 为 `9dd722fce5e787a75bafcdc1ff8c54e7a4d5182c`。定向空白、专题结构以及三个文档链接与锚点检查通过。

- **MWR-VC-R15-F1 关闭。** 三端额度卡按端保留缺数或失效状态，联合验收包括一端降级而另两端正常的情形。中号保留全部窗口和状态，编辑器只列真实客户端。
- **MWR-VC-R15-F2 关闭。** 新成员包含现有尺寸可读性与额度以外的超大号信息用途，允许新增独立类目。优先设计客户端用量对比。
- **MWR-VC-R15-F3 仍开放。** Schema 和文件交集段已限定旧结论；合入顺序首条仍将「与其他成员无重叠」写成普遍结论。主控随后将该句限定到当时已核对的成员，并指向文件与夹具交集第 6 点。待独立复核的文档 blob 为 `fd89bd9c532f38dcabec08ce0579104da2de1d65`。

## Round 17 — 2026-12-10

### 第十个版本成员的最终增量复评

Verdict: PASS

Completion gate: VERIFIED

OpenCode 独立冷复评，10/10。基线 `2a295f397fbe8584c1549e207cbbcda75d793361`，送审文档 `fd89bd9c532f38dcabec08ce0579104da2de1d65`。复原第 83 行的旧措辞即得到 Round 16 的送审 blob。合入顺序、文件交集与 Core Schema 三处都限定了旧结论的适用范围，新增小组件的视图、配置、快照兼容、原型与夹具另行核对。MWR-VC-R15-F3 关闭，F1、F2 维持关闭。中号全窗、超大号三端、选择器仅列真实客户端，以及超大号至少一项非额度用途都进入了联合验收。计价实现仍须等会话树合入。

定向专题结构、三个本地链接及锚点、空白检查均通过。随后只勾选文档矩阵的 Review 格，得到 blob `8f280bf198d943895ea3aa4c0808b5348c24d15f`；反向替换该格逐字恢复送审稿。CEv1 对最终内容状态 `0b7e0a947980ec3218c4869060469a562a197743ba38292c7e5cdb196521a35a` 返回 VERIFIED，三项准则通过。这一轮只验收版本契约的文档增量，小组件实现和原生验收归专题负责。

交付前还去掉了正文中与复评结果相矛盾的「新增范围待独立复评」。复原这一句即得到上述已验 blob；交付文档为 `88e0809be16e8e7010c5ea0c33f880fe78260d10`，内容状态 `ee0b7e0c67781f8d990cde40003ff8736ae473d320ce9515edb36ebbafd52136` 的三个准则均为 VERIFIED。

## Round 18 — 2026-12-10

### 实报额度窗口与旧大号回退

Verdict: PASS

Completion gate: VERIFIED

OpenCode Sol xhigh 冷复评，版本契约增量 9.5/10。HEAD `0cf96554`，送审 blob `562def16a3cc9adebea32b1e4d7ee4813bf5f2b0`。联合验收采用有来源依据的窗口组合。旧大号公开返回空副端且无法区分旧来源时保留主端单列；只有主动保存不同的真实副端才增加第二列，并对照未编辑重启的结果。中号全窗、XL 三端、明确保存的配置和非额度 XL 用途均保留。会话树先合入后实施计价的顺序仍适用。

上述裁决限该段及其版本成员范围。最终界面另有三项修补，整版装配尚未完成。勾选矩阵 Review 后文档为 `cecec9196eb64cdd04b96d5257576f7074f580d7`，仅逆转该格即可恢复送审稿。CEv1 对最终状态 `fb8a29a7b86df39e5b7f06fe7bbcd6106837fac8aef525bc785e9ee93597be9f` 返回 VERIFIED，三项准则通过。

## Round 19 — 2026-12-10

Verdict: PASS

Completion gate: VERIFIED

本轮核对版本调度规则及会话树任务 4、计价任务 5、小组件任务 4 的实际入口。版本主控按 Mac 和轮次签发唯一执行者，跨账户串行，异常保留占用。首次启用或交接排班时先纳入已有轮次。清理与正式登记复查完成后才释放。会话树先合入 main、计价随后实现的顺序已核对。

送审 blob `2d398e5ea72bf0ae86432448c57411122feb8e09`，CEv1 文件状态 `175808c65cffaefb777a67ffa57ef372d9204b5b020df90b7abe6caee5b24996` 的三项准则通过。

OpenCode（openai/gpt-6.2-sol，xhigh）独立静态复核。四个专题结构、34 条本地链接及锚点、四份任务文档差异空白检查通过。未操作真实 WidgetKit 或运行原生构建。

## Round 20 — 2026-12-11

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 冷评八单增量，基线 `b18824813a8649036e5c39c8b6f68c137fa5abae`，文档 blob `df2eaae6d39bf8bab0078b20f225565477518a6f`。已选 Claude 修复、Widget RC、Antigravity 六项与已交付的标本范围可追溯。结构检查通过，三处要求待补。

- **V0100-CONTRACT-R20-F1 · P2 · open**。联合验收第 11 点需明确拒绝冲突绑定、迟到证据完整恢复以及无关追加的增量读量和归属预期。
- **V0100-CONTRACT-R20-F2 · P3 · open**。引导句未覆盖新增的 Claude 和账本验收，也未区分 RC 升级实测。
- **V0100-CONTRACT-R20-F3 · P3 · open**。补链接至 Antigravity CLI 标本修复记录的归档地址。

独立核对归档修复记录 `f60e440e157d68e62db24b1412d3aba1bb8ef8aa` 通过。原 R1 内容原样保留，39 个标本、38 个 JSON、34 个文本区块的更正与产物清单一致。该记录本身的验收由独立的 fix 工作单承载。

**R21 送审。** 文档 `ff77e264f3e974a9854108a341940665027476de` 已补齐逐场景结果和归档链接；对溢出重读保留探针预期与已发布准则的边界，针对生产可达性另立证据。

## Round 21 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷复评，基线 `b18824813a8649036e5c39c8b6f68c137fa5abae`，送审稿 `ff77e264f3e974a9854108a341940665027476de`。无新增发现。

- **V0100-CONTRACT-R20-F1 · closed**。第 11 点要求全读与续读都拒绝冲突绑定，完整恢复迟到的轮次归属，并明确无关追加的增量读取、计量及归属预期。溢出回退的既有规则与探针的期望分开核证。
- **V0100-CONTRACT-R20-F2 · closed**。第 1 至 8 项保留，补入 Claude 新旧格式对照，单列 RC 升级实测及账本回归。
- **V0100-CONTRACT-R20-F3 · closed**。归档链接可解析，修复记录与 PR #124 的合入和产物证据相符。

仅勾选 Documents 表的 Review 后，文件为 `fd3840b3a8f78aa7ad64dcb4273bc3b04e84a518`。送审稿与勾选副本的文档结构、专题结构及差异空白检查均通过。最终文档状态 `914e6af056875ebf819f872645b5648bef7afc6951425ea1632c4ba2a6c5b529` 的 CEv1 三项准则均通过。本轮只核对版本契约，装配与 RC 实测仍待执行。

## Round 22 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

OpenCode 独立冷评基线 `b9e5290d` 的版本增量，送审文件 `44a2d294636f26c6d1d5da622238ac82db04b8c5`。无新增发现。复用第 21 轮未改动范围。用户选择的共享证明和 Core Schema 41、兼容快照复用、四条隔离升级路径、另行授权的规范安装核验与四项账本修复均已核对。同批和分批到达的争议副本采用相同接管条件，两项 CI 修复保留原计量及发布断言。

勾选 Review 后的 `66662b60e8692f8d1e92e763f3f0435cc1d0296b` 仅差该格，逆转后与送审文件一致。两份文档的结构、专题及空白检查通过。CEv1 文档状态 `e9b2598a15c48009a71a7dc097e99156c9d22c648bace29a26bbe745f75d96d6` 三项准则通过。本轮只覆盖契约，未实施数据库迁移、版本装配或实机操作。

## Round 23 — 2026-12-11

Verdict: FAIL

Completion gate: NOT_VERIFIED

[PR #130](https://github.com/kitdine/agent-deck/pull/130) 上的 Dot 评审 `PRR_kwDOTe7lus8AAAABeCfrTw`，提交 `f4c4244d331cd3f5978ce7838bd2042fb96dc229`。本轮没有对 schema 41 或接管判据提出新问题。

**V0100-CONTRACT-R23-F1 · P2 · open**。成员行、交集说明和联合验收第 8 项仍称 `ad-0zhl` 未落地。主控核实 `fc0eb426` 已随 PR #133 合入且记录已归档。须引用归档依据，区分当前基线验证与实际组合候选仍须执行的回归。

## Round 24 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

OpenCode 独立冷复评，基线 `f4c4244d331cd3f5978ce7838bd2042fb96dc229`，送审稿 `a3493e89383fca1528fac00ae7d79e96d9b86dc7`。**V0100-CONTRACT-R23-F1 · closed**。三处已按归档修复及真实交集修订。第 8 项仍须以届时完整组合候选重算交集并复跑。

在含 #133、#134、#135 的中间基线上，用隔离 HOME 和合成夹具运行以下两组命令。

```sh
scripts/run-go-test.sh -p=1 ./internal/ingest ./internal/usage ./internal/session ./internal/scanruntime -run 'TestAntigravityReadBytes|TestServingClosingScanKeepsSharedReadsOutsideTrace'
scripts/run-go-test.sh -p=1 ./internal/ingest -run '^TestAntigravity(Round11OversizedPrimaryReportsUnverifiedReplica|PrimaryFallbackRequiresConfirmedAbsence)$'
```

第一组通过 8 个顶层用例和 5 个子用例，ingest 无匹配。第二组补验 ingest 两项通过。无失败或跳过。文档结构、专题、链接和空白检查通过。勾选 Review 得到 `dc3ea370fce88c82b5f6ab2cea5ee61a34c193a7`，逆转后与送审稿一致。CEv1 状态 `a31fea84d84fff03abd946db4b06f491757fdb10b93c86e2eaac45e9439373a3` 三项通过。

## Round 25 — 2026-12-12

Verdict: PASS

Completion gate: VERIFIED

Claude Code 与 OpenCode 额度受限，按用户指定的接续方式，由新的 Codex 6.3 Astra high 冷会话独立复评。基线 `c00a52f5127e478f9d2272ff782fa8583b7cfa85`，送审稿 `2943e631d5a58b7b740ad0a9da82ea46656d797f`。只复核两项用户决定及直接交互，沿用此前未失效的结论。无新增发现。

- 保留全部原工单。Guardian 互证转入 Lane B，新增独立的会话备份路径修复，成员表由 15 行增至 16 行。核心 41 仍仅由 Antigravity 双库证明专题承担。
- 第 11 项覆盖真实互证、缺证歧义处理与防止同一请求重复计量。核对会话树已进入基线，以及累计区间变更、解析版本 16 和计价 C3 的同集合前提。未以早期对账代替组合验证。
- 第 14 项与第 13 项共同覆盖双根及单根、已提交的 WAL、无会话对照、隔离恢复、证明清除和检查点保留。后合入者须按实际内容重新检查路径编码与备份链路。

隔离副本的文档结构、专题、相对链接及空白检查通过。仅勾选文档 Review 后得到 `efa7e4deac969d0788f20d67eefcc62d368fee5d`，反向还原与送审稿逐字节相同。状态 `adfebac7e1773b33f9b6353cc6bdf81ba47a307fcd1c4d4a47a70e79c39ef8d2` 三项准则通过。本轮没有执行产品或版本组合验收，没有纳入组装评审草稿。

## Round 26 — 2026-12-15

Verdict: PASS

Completion gate: VERIFIED

本轮评审 2026-12-14 的两项用户决定在契约中的落实：摘除原联合验收第 14 项，Codex 账本失效佐证成员移出本版。作者为 Claude 主控。首评由 Codex 6.2 Sol high 冷会话完成，对象 `f1b0a1dae1249224c7a3536d5a7bc161dc4b9ad6`，结论 FAIL，8/10，共 4 条发现。

- P2：关联验收仍写四张账本工单，与第 11 项实际的三张冲突。已改为仍纳入本版的三张，退出项移出核对清单。
- P2：第 13 项未写出依赖说明指派给它的组合备份检查。已补入在获支持的隔离状态根上核对所选来源、源库及 WAL 不被改写，来源缺失时不创建源库或侧文件。
- P3：备份成员行把字面含百分号的状态根写成实际使用中不存在。已改为由 PR #142 回归覆盖，归档记录尚无实际用户受影响的证据。
- P3：Review 格仍对应第 25 轮的旧候选。修订期间撤勾，本轮通过后重新勾选。

修复提交 `763a4ce3c1c9c22e01c3e71abe1f3a5191983ce1`，送审稿 `9db95d2ea2a6fb8605038d3cde060841e8502aa5`。复评由新的 Codex 6.3 Astra low 冷会话完成，结论 PASS，10/10，4 条全部关闭，无新增发现。联合验收一级编号连续为 1–13，最终 Core Schema 41 仍仅由 Antigravity 双库证明专题承担，相对链接与规约锚点存在，累计空白检查通过，未见本机绝对路径或临时产物引用。

仅勾选文档 Review 后得到 `9fe1908143a7d3722f0e64522b349eb0b05a2c49`。状态 `a63929290653394b39b63cb9126fe86e79e44a762e20e96c08b8e4d9f773a1b8` 三项准则通过。两轮评审均未重算冻结语料的计数、金额与耗时，未运行专题文档检查器，未执行产品或版本组合验收。

## Round 27 — 2026-12-16

Verdict: FAIL

Completion gate: NOT_VERIFIED

本轮评审契约按装配现状的修订、稳定规范补充、发布说明草稿与归档。作者为 Codex 6.3 Astra medium，由 Codex 6.2 Sol high 冷会话独立评审，对象 `53f0caca633649dba42d45fe1bffa286e7742778`，结论 FAIL，7.5/10。成员合并点、用户决定、联合验收编号及归档内容均核对无误，共 6 条发现。

- **V0100-CONTRACT-R27-F1 · P2**：旧版备份步骤未说明状态目录名含百分号转义时可能读到相邻目录的会话库。
- **V0100-CONTRACT-R27-F2 · P2**：契约内容改变后仍保留旧候选的 Review 勾选。
- **V0100-CONTRACT-R27-F3 · P3**：旧版对 Schema 41 归档的拒绝范围写得过宽，旧版仍可检查归档。
- **V0100-CONTRACT-R27-F4 · P3**：发布说明未写旧大号额度小组件升级后可能只显示主端。
- **V0100-CONTRACT-R27-F5 · P3**：发布说明误写 Antigravity 缺少模型的条件。
- **V0100-CONTRACT-R27-F6 · P3**：项目状态页的更新日期未同步。

## Round 28 — 2026-12-16

Verdict: FAIL

Completion gate: NOT_VERIFIED

由新的 Codex 6.1 Terra high 冷会话复评第 27 轮修复，对象 `93055af8473595fcfc6d4324c6885a6514351897`，结论 FAIL，8/10。第 27 轮六条全部关闭：V0100-CONTRACT-R27-F1 closed，V0100-CONTRACT-R27-F2 closed（已撤下勾选，待通过后更新），V0100-CONTRACT-R27-F3 closed，V0100-CONTRACT-R27-F4 closed，V0100-CONTRACT-R27-F5 closed，V0100-CONTRACT-R27-F6 closed。移出两张 Codex 账本工单后，成员表与联合验收第 11 项一致，没有误删仍有效的要求。

- **V0100-CONTRACT-R28-F1 · P2**：修复 F1 时要求用户升级后原地执行 `session rebuild`，会丢失原始日志已不存在的索引内容。已改为说明原地升级保留索引、无需重建，重建只用于恢复仅含核心库的备份之后。

## Round 29 — 2026-12-16

Verdict: PASS

Completion gate: NOT_VERIFIED

由新的 Codex 6.3 Astra medium 冷会话复评，对象 `86154cef24a0023f34fbe96aac9579c5e819837b`，结论 PASS，10/10，无新发现。V0100-CONTRACT-R28-F1 closed：CLI 设计与手册写明原地升级保留会话索引，只有恢复仅含核心库的备份后才需要重建。同轮核对了计价专题归档后的链接，以及联合验收第 3 项保留的真实 WidgetKit 计价说明待 RC 验收。文档检查通过。

本轮通过后勾选文档 Review。完成证据在交付提交上登记。
