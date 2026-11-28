---
status: active
topic: claude-local-quota
subject: claude-quota-schema
---

# 核心 schema 39 评审记录

## Round 1 — 2026-11-28

### 📋 schema 39 候选评审

📊 总分 9/10

✅ Verdict: PASS

- **Author**：OpenCode `openai/gpt-6.2-sol` xhigh（OpenAI-Plus 账号），请求号 `v080-claude-local-quota-t1-schema-e11-a1`；Decisions 定档 T4。
- **Reviewer**：Claude Opus 5.5，effort high，冷上下文只读子代理，请求号 `v080-claude-local-quota-t1-review-e11-a1`；与作者为不同 harness。
- **Reviewed state**：`feature/claude-local-quota` 的 `b44c178c` 上的未提交候选，23 个修改文件加新文件 `internal/store/claude_local_quota_migration_test.go`；`git diff` 的 sha256 前缀 `adc45601668317c1`，评审与验证期间未变。
- **Method**：按任务 1 的边界与架构 A12 逐项核对迁移、Go 与 Swift 兼容矩阵、`writeQuotaWindow` 管道、备份清理与校验、金标和测试；全仓搜索版本号的固定位置；以非更新模式重跑金标再现性测试，定向运行 14 个测试。

#### 🔴 必须修复

无。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

- 迁移只增加五列，类型与默认值与 A2、A4、A8 一致，不改写已有数据；37、38 升级保留五张额度表的旧行，schema 12、34、36 升级与 schema-ahead 拒绝通过。
- Go `compatibleServingCoreSchema` 与 Swift `compatibleCoreSchema` 逐条一致：(37,39)、(38,39) 兼容并按过期保留，36 及以下强制重建，未来版本拒绝；Go 矩阵测试遍历 30–40。
- `writeQuotaWindow` 的插入与冲突更新都带 `account_evidence`，没有生产调用方写非默认值。
- 可移植导出把四个新列清回默认值，身份行整表删除覆盖 `identity_source`；`validatePortableQuotaCore` 拒绝非默认值；恢复后表为空且列存在。
- 四份金标只有 schema 数字 38→39，由生产者重新生成且可逐字节再现；`gui-json-contract.json` 不含该数字，无需改动。
- 作者的三处变异（缺少备份清理、接受 schema 36、冲突更新漏列）各自得到 `--- FAIL`，恢复后源码一致。

#### 验证

| 检查 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh -p 1 ./...`（主控） | 通过，30 个包，无 `--- FAIL` |
| `scripts/run-go-test.sh -race -p 1 -timeout=20m ./internal/store ./internal/backup ./internal/desktop ./internal/quota`（主控） | 通过 |
| `go vet -mod=vendor ./...`（主控） | 通过，无输出 |
| `scripts/test-macos-app.sh`（主控，Xcode 26.4 托管 XCTest，隔离 home、bundle、App Group 与 DerivedData） | `TEST EXECUTE SUCCEEDED`，0 失败 |
| `make build-all` 与双架构通用构建（作者） | 通过 |
| 定向 14 个测试（评审方） | 通过 |

工具链：Go 1.27.4 darwin/amd64，Xcode 26.4。

作者第一轮 desktop 测试的 PATH 哨兵没有覆盖以绝对路径调用的 osascript 与 pluginkit，那一轮可能只读查询过已安装应用的元数据；该轮结果未作为证据，加防护后的重跑通过。托管 XCTest 由主控按项目规定的隔离脚本执行。

#### 📝 总结

schema 39 候选通过，满足任务 1 的 L3 验收。

完成门禁：NOT_VERIFIED

提交后在提交状态上补记证据并查询门禁。
