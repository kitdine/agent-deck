---
status: active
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
