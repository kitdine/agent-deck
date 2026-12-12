---
status: active
topic: codex-guardian-evidence
subject: cache-guard
---

# Guardian 桌面缓存与只读回退评审

## Round 1 — 2026-12-12

### 📋 覆盖未知时保留已计量的历史

📊 综合评分 6/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**CGE-CG-R1-F1 · P1 · open**。完整桌面免扫描读取在来源覆盖未知、最近 30 天没有事件时，隐藏了 90 天日序列中已计量的历史和对应价格。需求要求独立有效的旧量继续可见，并分别保留来源和响应冲突警告。

`internal/desktop/desktop.go:474–484` 对覆盖不完整的结果调用 `withholdUnprovenZero`。`internal/desktop/serving_cache.go:148` 只检查今天、7 天和 30 天的事件数，随后将整个展示清空并置价格为空。`internal/usage/presentation.go` 的完整日序列覆盖 90 天，已有事件可以只落在日序列内。

独立复评复用现有 Guardian JSONL 夹具和正常用量、会话扫描。31 天后，已核对的投影仍有 10 月 12 日的一次调用，输入 42、输出 10，共 52 个 token，并有一条日价格。完整桌面直读却返回不可用，日序列消失，价格为空。`source_coverage_unknown` 与 `session_tree_response_conflict` 仍在。

💡 完整报告判空时检查日序列中实际计量的事件，保留已确认用量、价格和警告。覆盖不完整且确实没有可证数据时仍应显示不可用。仅今日的读取不能借用窗口外的历史。

### 🟢 已核实的行为

复现中的独立事件仍存在于已提交的投影内。未发现数据库记录被删除，也未据此断言真实用户已遇到展示缺失。

### 📝 证据与边界

作者基线 `476de2990cf0a359a923e4b109feb944da25afd3`、树 `9a66fae9fd51d8bbef86f533f4d1ac99ec2057c3`。第 8 项契约样本修订后基线 `b249227d4cd1c5ebb8e839dc7afa286be39ac5d3`、树 `207d3ee8526640a5580caea3ff7ae914b62f774d`。两次八文件差异 SHA-256 均为 `4fb8414ee295105d2f2f321950060723be56aea3f78b7a7b6d99e18de2ee3f3b`。主控核对两树、日序列范围及清空条件，排除 R9。CEv1 尚缺本项工作单元。

OpenCode 原作者完成部分代码后遇额度限制。Codex 接续原八文件，隔离定向 35 个顶层共 45 项、竞态 12 个顶层共 19 项通过。独立 Codex 6.3 Astra ultra 冷评运行 `TestReviewCommittedDailyHistory`，在完整报告的历史展示断言失败。使用受支持的扫描与读取入口，没有注入数据库状态或指定竞争时序。取得反例后停止扩验。第 10 项仍负责统一接入及私有缓存版本变更。

### 后续安排

修复：codex-guardian-evidence / cache-guard / CGE-CG-R1-F1

## Round 2 — 2026-12-12

### 📋 已核实的日序列与默认发布保护

📊 综合评分 6/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**CGE-CG-R2-F1 · P1 · open**。来源仅部分覆盖且最近 30 天没有事件时，默认完整 serving 发布开始展示未核实的旧赢家。相同发布 ID 回读从不可用变成两次调用、262 个 token，包含争议的 200 输入和 10 输出。来源部分覆盖警告仍在，缺少响应冲突警告。

`internal/desktop/serving_cache.go:148–166` 新增日序列事件判断。`preparePublication` 在第 264–270 行分别走核实读取与默认构建，在第 309 行共用判空。`internal/usage/projected_events.go:158` 的默认构建仍使用旧账本。日序列有事件这一条件无法证明旧账本中的赢家有效。

💡 将对历史日序列的保护限定到已核实的读取结果。核实路径的构建与发布都应保留独立用量、价格和适用警告。第 10 项切换前，默认发布须维持原有的空值保护。

### 🟢 已核实的行为

**CGE-CG-R1-F1 · P1 · closed**。31 天后，核实路径的完整直读、派生缓存和 serving 回读均保留独立的一次调用、42 输入和 10 输出、日价格及对应警告。真正没有计量的日历占位仍不可用，仅今日窗口不借用历史。

### 📝 证据与边界

基线 `b249227d4cd1c5ebb8e839dc7afa286be39ac5d3`，R2 八文件树 `dd56ab501fbdc30daa44801e4bf59cacc82619ca`，差异 SHA-256 `57031725cbbaa93fcf364e00571100203020b0c777b60fd3ac76e67d67058555`。相对 R1 树 `207d3ee8526640a5580caea3ff7ae914b62f774d` 仅增加 7 行实现和 106 行测试。主控核对差异、两次判空、读者选择和独立差分输出，排除 R9。作者的历史子例单独红绿验证，后续普通组排重，合计 13 个顶层共 19 项通过。竞态 4 个顶层共 10 项通过，包含历史子例。构建、vet、格式和空白检查通过。

独立 Codex 6.3 Astra max 冷复评在两树运行 `TestColdReviewDefaultDailyPublication`，沿用三份合成来源，增加一份末行未完成的来源。正常清单接收、扫描和结算得到部分覆盖 3/4，三个短周期的事件数均为零。`internal/scanruntime/serving.go:58–68,537` 允许未完成记录留下部分覆盖并继续发布。核实直读从不可用恢复为 52 个 token，默认直读与派生命中两版均为 262 个 token，新增可见变化限于默认完整 serving 发布。核实直读和 R2 默认发布的已知金额均为 `0.000232500`，未证明金额增加。未运行真实 App，未推断真实用户已遇到此问题。取得反例后停止扩验。

### 后续安排

修复：codex-guardian-evidence / cache-guard / CGE-CG-R2-F1

## Round 3 — 2026-12-12

### 📋 默认完整发布与核实后的历史日序列

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**CGE-CG-R2-F1 · P1 · closed**。CGE-CG-R1-F1 保持关闭。

### 🟢 已核实的行为

三个短周期均无事件时，只有核实后的日序列可凭实际事件保留用量和价格。`checkedDesktop.buildOnce` 与 `preparePublication` 两次判空使用一致的读取来源。默认今日读取保留原有判定。

第四份来源末行未完成时，正常扫描和结算得到部分覆盖 3/4。切换前的默认直读及派生命中仍有两次调用、262 个 token。默认完整 serving 发布及相同非空 ID 的回读均保持用量不可用，回读没有展示序列和价格，仍有部分覆盖警告。

在覆盖未知和部分覆盖两种情况下，核实路径的直读、派生命中和完整 serving 回读均保留 31 天前的一次调用、42 输入、10 输出、日价格 `0.000232500` 以及来源与响应冲突警告。仅今日窗口不会引入旧日用量、价格和冲突。空白且覆盖不完整时不可用，完整覆盖允许计量零值。

### 📝 证据与边界

基线 `b249227d4cd1c5ebb8e839dc7afa286be39ac5d3`，八文件代码树 `f4e924c1d2a7bf34ce2f59fe473558d1f39cc3c3`，八位对象缩写二进制差异 SHA-256 为 `e10247c876905a5022064e79d270319e3378ad74d3106667a249d9e9c67f845c`。主控核实补丁回放、三处判空和断言，排除 R9。独立 Codex 6.3 Astra ultra 冷复评核对相对 R2 的三份桌面文件、正常收尾与发布路径，复用同树执行结果。CEv1 六项通过。

作者通过 `scripts/run-go-test.sh ./internal/desktop -run '^TestGuardianCacheReadParity$/^partial_daily_publication$'` 在 R2 复现默认发布回读 262 个 token，R3 使用相同断言通过。普通定向去重 9 个顶层共 16 项，竞态 3 个顶层共 10 项通过。CLI 构建、桌面 vet、格式和空白检查通过。分区、跨日依赖、计价失效和只读缓存回退复用初评对应范围证据。两轮修复仅影响桌面判空及相关测试。

实测使用隔离合成输入和正常写者，未运行真实 App，未证明真实用户遇到该问题或金额增加。第 10 项接通全部读者和发布者时移除临时 `verifiedDaily` 参数与切换前断言，保留已核实历史回归，同步切换会话筛选信号和私有缓存版本。

## Round 4 — 2026-12-12

### 📋 完整命中后保留已经核实的投影快照

📊 综合评分 8/10

✅ CI 复核未通过

Verdict: FAIL

Completion gate: FAILED

### 🔴 必须修复

**CGE-CG-R4-F1 · P2 · open**。[PR #138 的 Go 检查](https://github.com/kitdine/agent-deck/actions/runs/49036749396/job/150833504312)在 `TestCodexSessionTreeUsageReadsKeepTheVerifiedGeneration/ProjectedPresentation/core` 失败。当前读事务已核实会话树及核心快照，随后另一连接提交核心变化。原契约要求本次读取一次返回先前的已核实结果，下次读取才能看见新提交。实际尝试一次、提交一次，返回 `usage partition changed during derivation`。

`internal/usage/projected_events.go:150–176,235–259` 在读取事务结束后调用分区发布逻辑。分区全部命中且没有待写内容时，仍向实时数据库查询 `CheckUsagePartitions`。后续提交已使分区修订号或脏标记变化，当前读取因而失败。原断言见 `internal/usage/session_tree_reread_test.go:153–187`。

💡 在读取快照内确认预取计划仍有效。完整命中时保持已核实代际，不能无条件信任固定快照之前取得的计划。确有写入时保留实时校验、依赖身份检查及逐分区条件发布。保留验证前变化的重读、取消与数据库错误语义。

### 🟢 已核实的行为

CGE-CG-R1-F1、CGE-CG-R2-F1 保持关闭。CI 同一顶层测试的其余 15 个子例通过，包括投影读取的索引提交分支。[汇总检查](https://github.com/kitdine/agent-deck/actions/runs/49036749396/job/150836217146)因 Go 检查失败而退出，竞态任务跳过。

### 📝 证据与边界

CI 合并对象 `682fdbb3`。独立 Codex 6.3 Astra xhigh 诊断在隔离归档使用 Go 1.27.4、darwin/amd64、离线 vendor，执行 `scripts/run-go-test.sh ./internal/usage -run '^TestCodexSessionTreeUsageReadsKeepTheVerifiedGeneration$/^ProjectedPresentation$/^core$'`。父提交 `b249227d4cd1c5ebb8e839dc7afa286be39ac5d3` 通过，头提交 `ec54229a0d0e075ecd14474111027208e476e8c5` 在第 172 行复现同一错误。测试文件 blob 均为 `476662783a97d72df7cdf2a3119d976cfb337eb9`。

独立观测中预热重建并写入一个分区，失败读取命中一个分区、零重建、零待写，在分区检查时退出。主控核对 CI 日志、测试身份、断言和当前发布顺序。原六项定向证据未覆盖本次组合，提交态 CEv1 增补已核实读取准则后返回 FAILED。既有测试回调只证明受控快照契约，未测自然发生率，未证明用户出现错计。第 10 项接通需基于修复后的分区边界复核。

### 后续安排

修复：codex-guardian-evidence / cache-guard / CGE-CG-R4-F1

## Round 5 — 2026-12-12

### 📋 固定读取快照与分区发布的校验时点

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**CGE-CG-R4-F1 · P2 · closed**。CGE-CG-R1-F1、CGE-CG-R2-F1 保持关闭。

### 🟢 已核实的行为

获取分区列表前记录元数据修订号。使用定价读取的同一事务核对待处理失效、元数据、完整有序分区键、脏标记和修订号。独立读取完整命中且没有待写内容时，读事务成功提交即可返回已核实的结果。此后发生的提交由下一次读取看到。

真实写入仍复核实时分区、元数据和 Guardian 依赖，逐分区执行条件写入。共享报告即使没有待写分区也保留发布检查。桌面发布前后的代际复核不变。

### 📝 证据与边界

基线 `ec54229a0d0e075ecd14474111027208e476e8c5`，两文件树 `77003593705cc59998e65056a69abaea00d7ffdf`，八位对象缩写二进制差异 SHA-256 为 `add8b58ae17779ed9917cf0e0cde9ec2727da8ea2a27318d969bca4403044dc8`。主控核对严格回放及共享报告调用。独立 Codex 6.3 Astra max 冷复评核对读事务、发布条件和回归断言。CEv1 七项通过，包含已核实读取准则。

原测试 blob 保持 `476662783a97d72df7cdf2a3119d976cfb337eb9`。作者执行 `scripts/run-go-test.sh ./internal/usage -run '^TestCodexSessionTreeUsageReadsKeepTheVerifiedGeneration$/^ProjectedPresentation$/^core$'` 通过。全部八个投影重读子例在普通及竞态模式通过，覆盖验证前后变化、持续变化的重试上限、取消及读取错误。

新增 `TestProjectedPresentationRejectsSupersededPlan` 通过正常渠道选择使预取计划过期，物理分区仍匹配。修复前错误接受，修复后拒绝。该例同时触发元数据变化和待处理失效，两项分别由源码核对。离线定向去重 18 个顶层共 35 项、竞态 12 个顶层共 26 项通过，构建、vet、格式和空白检查通过。复评复用同树执行结果。未推断真实用户事故，未覆盖第 6 项全缺失修订、第 10 项接通或远端 CI 重跑。
