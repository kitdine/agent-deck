---
status: historical
retired: 2026-12-16
topic: antigravity-torn-proof
subject: prefix-validation
---

# prefix-validation 评审记录

## Round 1 — 2026-12-11

### 📋 双前缀与主备交接独立评审

📊 综合评分 7/10

✅ 结论为 FAIL

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-PV-R1-F1 · P2 · open**。在 `internal/ingest/antigravity.go:862–868`，切换物理文件时只有提供共享证明才会清除恢复游标。备用日志读完步骤 1 后，新主日志含相同前缀、残片和步骤 3。直接调用无共享能力的 `ResumeAntigravity` 会恢复旧解析器并仅消费步骤 3。现有消费方的游标键检查能拦截该输入，未证实生产丢步。

💡 更换物理文件时同时清除已发布边界和恢复边界。用真实主备文件和读取所得检查点验证无共享能力时不恢复、不追加，从头读到步骤 1 和 3。

### 🟡 建议改进

无。

### 🟢 已核实的行为

跨 64 KiB 边界、准备后文件变动、相同字节的新发布及追加后拒绝过期取代证明的独立对照均通过。未发现其他阻塞项。

### 📝 证据与边界

由独立 Codex 6.3 Astra xhigh 冷会话评审。基线 `e385e96964fdd8e29bd551be4f8728a23fd70eeb`，两文件树 `6f037ab74466bddedcf11c22b1eea79b91866ff7`，二进制补丁 SHA-256 为 `5d83e5bfddc39c4906cf6c3a29004420aca739b8e1b2d11f6e89bb5fa8b4692a`。Go 1.27.4 隔离归档中，任务 5 的定向命令通过 14 个顶层、27 个子项。私有反例使用两个不同 inode，未伪造身份或证明。发现阻塞后停止扩大验证。未核对后续事务与装配。

### 后续安排

修复：antigravity-torn-proof / prefix-validation / ATP-PV-R1-F1

## Round 2 — 2026-12-11

### 📋 主备交接与恢复边界独立复评

📊 综合评分 10/10

✅ 评审通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-PV-R1-F1 · closed**。更换物理文件时清除恢复游标和前缀。新增主备交接用例在第一轮实现上触发错误恢复，在本轮通过。

### 🟡 建议改进

无。

### 🟢 已核实的行为

无论是否提供共享能力，切换到相同前缀的新物理文件均从头交付步骤 1、3，不恢复、不追加、不借证。同一 inode 改名后损坏仍拒收。同文件且身份有效时只恢复一次并交付步骤 3。空身份现在从头读，未发现必须支持空身份续读的现有约定。

### 📝 证据与边界

基线 `e385e96964fdd8e29bd551be4f8728a23fd70eeb`，树 `8777e062723489808d4b705ca35710a9b6ae2365`，二进制补丁 SHA-256 为 `9110f7f3f9b56fdfe510d0c87e93c075f0cca749ff8e1da833a75f66a3de069f`。Claude Code 与 OpenCode 额度受限，使用独立 Codex 6.3 Astra high 新冷会话。Go 1.27.4 离线隔离执行任务 5 的定向命令，15 个顶层、27 个子项通过，另有 5 个既有续读回归通过。沿用第一轮未失效证据。未验证 inode 复用、真实库提交或装配。

### 任务检查点

三项证据通过。建议单独签名提交本项两个 ingest 文件、矩阵行与本记录，核对提交树后推送专题分支。

## Round 3 — 2026-12-12

### 📋 完成证据从读取到发布的有效期复核

📊 综合评分 7/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-PV-R3-F1 · P2 · open**。架构 §3 要求发布前复核实际使用的完成证据。`internal/ingest/antigravity_generations.go` 在复制会话数据库及其侧文件前后核对观察，但 `antigravityCompletion.load` 未将成功快照的校验依据交给 `internal/ingest/antigravity.go` 的 `capture.Validate`。闭包只验证来源与实际补回日志。重试键不能证明快照持续有效。

例如完整计数的步骤从该库补齐模型。私有快照读取后、事务提交前，同一步的模型发生变化，日志及摘要未变。此时调用方即使再次执行原闭包，仍可能提交过时的模型及证明。

💡 在现有读取边界内保留本次实际使用的有界观察，供提交前复核。覆盖模型、计数及一致性判断，不能因补回日志校验成功而省略完成证据。变化走已有来源变化处理。自足来源不得新增数据库访问，保留原失败和重试语义。

### 🟡 建议改进

无。

### 🟢 已核实的行为

主备交接和前缀验证原结论仍适用。私有复制前后的稳定性校验已有实现，问题在快照读取完成后的时间窗口。

### 📝 证据与边界

基线 `82f0a3dd45d00bb9741ffe7281a80ac347f21e34`。独立 Codex 6.3 Astra xhigh 静态核对共享接口，主控核实并裁定。核对 `antigravity_generations.go:306–382,519–565,618–663`、`antigravity.go:882–940` 与会话候选树 `4888fa9e2adbc80c9a43267a3ebdb1736a642385` 的提交前回调。未动态复现该交错。基线提交的 CEv1 未覆盖本次发现，不撤销前轮对旧提交已验证部分的历史记录。

### 后续安排

修复：antigravity-torn-proof / prefix-validation / ATP-PV-R3-F1

## Round 4 — 2026-12-12

### 📋 完成证据快照与提交前复核

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-PV-R3-F1 · P2 · closed**。实际读取成功后保留主库、WAL、SHM 和 journal 的有界观察。`capture.Validate` 依次验证来源、实际补回日志和完成证据，任一已用观察变化时拒绝旧发布。未捕获逐步骤映射。

### 🟡 建议改进

第 7 项另有 **ATP-UP-DEV-F1 · P2 · tracked**，已交 `ad-antigravity-torn-proof-usage-publication` 修复。自足的用量日志不依赖外部完成证据。组合对照中采集层校验通过，但用量端无条件比较 `SessionCursorKey(".")`，仍因无关 WAL 追加回滚。该依赖位于第 7 项候选的 `internal/usage/antigravity.go`，须在第 7 项放行前消除。

### 🟢 已核实的行为

补模型、补计数、重复及副本一致性判断共享同一观察。缺库、超限及失败重试处理保留。补回校验成功后仍检查完成证据。未使用完成数据库的自足日志在采集层不受其变化影响。

### 📝 证据与边界

基线 `82f0a3dd45d00bb9741ffe7281a80ac347f21e34`，三文件候选树 `2af1c061d11e7d529356db7f8382059a9b48752c`，标准二进制差异 SHA-256 为 `6ec30cf9f39e8860a447eca8280ce3121c2127002f26ede1ad4e15ef4225ebef`。作者六个变化场景在修订前漏检，修订后通过。`scripts/run-go-test.sh ./internal/ingest -run '^TestAntigravity(ProofPrefix|Torn|PrimaryFallback|SummaryHandoff)'` 通过 15 个顶层用例，关联选择器通过 23 个顶层用例。定向 build、vet、格式及空白检查通过。

独立 Codex 6.3 Astra max 冷复评。Go 1.27.4 离线私有组合树 `54bbde37979c12c95587c130449ed10283ec79c9` 的采集层与候选一致。`scripts/run-go-test.sh ./internal/usage ./internal/session -run '^TestR4(Usage|Session)GenerationsCommit$'` 执行两个顶层测试、三个场景，无跳过。实际事务暂存后追加合成 WAL，大小从 4152 变为 8272。用量补计数、会话补模型均返回 `ErrSourceChanged`，游标分别从 272、334 回到 168、183，保留旧数据、完整检查点与 P。重试读取 19 和 `gemini-gateway`。自足对照读到 12，消费端的独立问题见上。

主控核对 CEv1 四项通过。保证止于最后一次有效观察。未运行全套或原生测试，未实测内存峰值，未对第 7、8 项进行整项放行。
