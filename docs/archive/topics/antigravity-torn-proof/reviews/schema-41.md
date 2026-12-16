---
status: historical
retired: 2026-12-16
topic: antigravity-torn-proof
subject: schema-41
---

# schema-41 评审记录

## Round 1 — 2026-12-11

### 📋 双库证明列与旧库兼容性独立评审

📊 综合评分 7/10

✅ 结论为 FAIL

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 xhigh 在独立冷上下文核对 Codex 6.3 Astra 的 11 文件候选。基线 `91f0028a535315dc754d9b1f225aa76727d3e07a`，树 `a1a20bd9eac90f9d1ec5945b3fb3cc6ee24bb712`，相对基线的二进制补丁 SHA-256 为 `aea41cd389fbc2f27b4b597d843692a8e9c43d48a564285c440d405d67a77422`。

### 🔴 必须修复

**ATP-S41-R1-F1 · P2 · open**。配额的 `identity_storage_test.go`、用量的 `request_pricing_test.go` 和 `request_facts_test.go`、会话归属的 `selection_test.go` 通过降版本号构造旧库，却留下了 41 的证明列。四个用例在基线通过，在候选上报 `unknown_schema`，无法验证原来的只读兼容行为。

💡 在破坏旧表关系或降版前移除证明列，保留产品对非法列的拒绝。另一次隔离排查在五包 17 个定向用例中确认 12 个失败。第 2 项负责其中 8 个降版用例和 1 个备份清单及未来版本对照，第 3 项负责发布兼容矩阵、历史 40 发布和金标。

### 🟡 验证命令

**ATP-S41-R1-F2 · P3 · open**。任务 2 的选择器未命中 doctor 包。单独指定 `TestCheckOlderAndFutureSchemasAreSafeAndReadable` 和 `TestCheckUsageSchemaMatrixNeverLeaksSQL` 后均通过。将两者纳入任务命令，复评确认三包均有命中。

### 🟢 已核实的行为

核心 40→41 在状态锁内同事务增列和写版本。中断回滚后可重试，旧游标、事件和 epoch 保持。会话库并发增列一次，仍为 schema 1。缺列旧库只读投影 NULL。非法列、版本过高的错误优先级以及原先已调整的测试均符合约定。

### 📝 证据与边界

Go 1.27.4、Darwin amd64，私有导出、隔离 HOME 和离线 vendor。经 `scripts/run-go-test.sh` 按任务 2 原选择器通过 7 项，另验改动的 9 项通过，顺序探针 4 项通过。跨包失败后停止扩大验证。未复跑作者的两代 CLI，未运行全量、Swift 或真实迁移。第 2 项不能单独合入主线。

### 后续安排

修复：antigravity-torn-proof / schema-41 / ATP-S41-R1-F1、ATP-S41-R1-F2

## Round 2 — 2026-12-11

### 📋 跨包旧库夹具与测试入口独立复评

📊 综合评分 10/10

✅ 评审通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-S41-R1-F1 · closed**。七份测试文件的增量覆盖旧版本降级、当前清单与未来版本拒绝。降级移除新增列，保留旧行为断言和生产校验。恢复测试明确检查 42 高于支持值 41。

### 🟡 建议改进

无。**ATP-S41-R1-F2 · closed**。两个 doctor 用例已加入选择器且均实际命中。

### 🟢 已核实的行为

限额使异端评审暂不可用，按用户已选的 Codex 路线，由独立新冷会话使用 Codex 6.3 Astra high 复评。复用第一轮迁移、回滚、错误优先级及并发证据。Go 1.27.4、Darwin amd64 离线私有副本按任务 2 的两条 `scripts/run-go-test.sh` 命令验证，store、doctor、cmd 分别通过 5、2、2 项。usage、sessionorigin、quota、desktop、backup 分别通过 2、1、1、2、3 项。无零命中或跳过。增量格式、空白、文档及单格勾选检查通过。

### 📝 证据与边界

基线 `91f0028a535315dc754d9b1f225aa76727d3e07a`，18 文件树 `953c0d10b09dc45058cd80a4734120a84dfcc4e8`，二进制补丁 SHA-256 为 `5d38dbd9472257b647a0ded61646428d5029392e57c8febd5180f52a08a62c36`。第 1 项独立提交只增加 ingest 记录及其测试和文档。本项未改变已测的迁移代码。两代 CLI 在合成库上分别拒绝 41 和 42，均退出 1 并报告 `schema_ahead`。没有迁移真实用户数据。

### 任务检查点

四项证据通过。建议独立签名提交本项并推送专题分支。第 3 项仍须同步 Swift、发布矩阵及金标，不能将当前中间状态单独合入主线或用于安装。
