---
status: active
topic: antigravity-torn-proof
subject: serving-compatibility
---

# serving-compatibility 评审记录

## Round 1 — 2026-12-12

### 📋 旧全量发布与升级兼容独立评审

📊 综合评分 7/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-SC-R1-F1 · P2 · open**。`internal/desktop/serving_cache.go:301–318` 仅在 `todayOnly` 为真时保留已有全量。请求全量但会话投影失败时也会得到 `SessionPrepared=false`。私有库通过只读连接的列数限制注入查询错误，移除限制后，实际 helper 入口读到标为 current 的部分 41 发布，原 40 全量的会话数从 1 变为 0。两库 epoch、两域 revision 与根均未变。成功重试后会话数恢复为 1。

💡 核实可达的会话查询失败路径，以实际会话准备状态保护仍合格的全量。覆盖失败后重新读取、无有效旧发布和正常重试。不得将旧全量冒充本轮成功。

### 🟡 建议改进

无。

### 🟢 已核实的行为

预审发现的迟到恢复覆盖失败状态问题已修复。原生定向测试确认 40 全量迟到时保留失败原因、日期与覆盖，手动重试经过刷新态，41 全量成功后清除旧失败。Swift 三组选集分别通过 9、3、6 项，两种校验器均使用相同五份输入。双端兼容方向一致，四份金标各只更新指定版本值。

### 📝 证据与边界

独立 Codex 6.3 Astra xhigh 冷会话评审。基线 `2fbce43c1d5f8175a1d4d49bd5ecd268bf87f72b`，候选树 `f65225a56e3fc08f3a2a67289b56511536bb845c`，16 路径二进制补丁 SHA-256 为 `7db88c452dac2991760d06d05f837abdfde6500d46e19bf9269f6cc5cc4e3c16`。与原生验证树 `19ede764` 的任务增量完全相同。私有归档通过 `scripts/run-go-test.sh` 运行 `TestReviewServing40SessionProjectionError` 复现。未证实实际客户端发生该故障。发现阻塞后停止广测，复用此前原生与 Go 定向收据。

### 后续安排

修复：antigravity-torn-proof / serving-compatibility / ATP-SC-R1-F1

## Round 2 — 2026-12-12

### 📋 会话投影失败与旧发布保护复评

📊 综合评分 7/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-SC-R2-F1 · P2 · open**。`internal/desktop/serving_cache.go:314–321` 只有在成功读出旧发布时才保护已有全量。真实合成库从 40 升级到 41，令会话列表查询失败但覆盖查询成功，再仅对旧发布的读取注入 300 ms 延迟，使其 200 ms 身份校验预算耗尽。外层请求仍有效，磁盘被部分 41 发布覆盖。

解除故障后首次重读得到新 ID、current、会话未准备且会话数为 0。恢复原文件后相同入口立即读出 40、stale、会话数为 1。根、两库 epoch 和两域 revision 均未变。

💡 区分旧发布确定缺失、确定无效和暂时无法验证。暂时无法确认时不得用部分发布覆盖可能有效的全量，仍应如实返回本次部分结果。用实际重读和完整重试验证。

### 🟡 建议改进

无。

### 🟢 已核实的行为

**ATP-SC-R1-F1 · closed**。读取正常时，失败后仍可读取原全量，日期、覆盖、ID、摘要和内容保持，标记为 stale。无缓存、无效 40 和同版 41 对照符合原语义，正常重试能持久化完整 41。新增测试配第一轮代码时，只有合格 40 全量组失败。

### 📝 证据与边界

独立 Codex 6.3 Astra xhigh 冷复评。基线 `2fbce43c`，候选树 `8f3a616116257c3124007f91170051d987ee6689`，二进制补丁 SHA-256 为 `08251122316cc757b9c3737b7f0009da4d007e6dc1fae110a71ee02e78d73add`。相对第一轮仅修改两份 Go 文件。隔离副本经 `scripts/run-go-test.sh` 定向通过 16 个顶层用例，含子项共 62 项。独立故障注入复现超时覆盖后停止广测，未证实真实客户端发生过该故障。Swift 与金标证据沿用。

### 后续安排

修复：antigravity-torn-proof / serving-compatibility / ATP-SC-R2-F1

## Round 3 — 2026-12-12

### 📋 部分发布与读取失败独立复评

📊 综合评分 10/10

✅ 评审通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-SC-R2-F1 · closed**。读取旧发布的结论分为缺失、明确无效、验证通过和暂时无法确认。内部身份校验超时或查询失败时不覆盖原文件，返回本轮真实的部分结果，不会借用旧 ID。外层取消或 `schema_ahead` 继续报错。确认缺失或无效的旧发布仍可替换。

### 🟡 建议改进

无。

### 🟢 已核实的行为

**ATP-SC-R1-F1 · closed**。首读和末读查询失败、版本 42、修订号变化和 200 ms 身份校验超时均有独立对照。解除故障后重读保留 40 全量原 ID、原摘要、1 个会话及 stale 状态。成功重试后持久化 41 全量，状态为 current。未延长预算或新增重试。

### 📝 证据与边界

基线 `2fbce43c1d5f8175a1d4d49bd5ecd268bf87f72b`，16 路径树 `a58dab197a18bffe06899cec27b1a7088f88efc6`，二进制补丁 SHA-256 为 `519bdcae50c96866d3a438908da426f82c52e4490beb154d936c42ae32b7c0eb`。异端额度受限，由全新 Codex 6.3 Astra xhigh 冷会话独立复评。Go 1.27.4 私有归档经 `scripts/run-go-test.sh` 运行第 3 项定向用例及独立故障注入，分别通过 4 个顶层共 11 项和 1 个顶层共 7 项。与第 6 项合成树 `23bed3b8` 分别通过 7 个顶层共 45 项和 1 个顶层共 6 项，含 URI 保留字符路径。无跳过。

本轮相对第二轮仅修改 Go 发布缓存和对应测试，沿用第一轮 Swift 和金标收据。未运行全套或真实客户端。合成对照只核第 3 项交互，不解除第 6 项独立的连接身份阻塞。

### 任务检查点

四项证据通过。建议单独签名提交本项实现、测试、四份金标、评审记录及矩阵，核实提交后推送专题分支。
