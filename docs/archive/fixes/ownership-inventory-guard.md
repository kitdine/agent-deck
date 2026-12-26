---
status: historical
created: 2026-12-24
retired: 2026-12-24
---

# 缺陷：所有权入口清单遗漏 13 个入口，其中一条预留路径未经守卫读取状态目录

v0.11.0，Lane A。基线为 `60c59d9518acd13548106f1e61ff1a6a8ab7c4ec`。来源是发版前排查。

## 现象

`cmd/agentdeck` 的 `TestOwnershipPackageEntrypointInventory` 在基线上失败，报出 13 个未登记的导出入口，均为 v0.7 至 v0.10 期间新增。该用例带 `agentdeck_acceptance` 构建标签，PR CI、预检和发版工作流都不运行它，所以遗漏一直没有暴露。

## 根因

清单用例要求 15 个包里每个能接触状态目录的导出入口要么带屏障探针，要么登记为不触盘。新增入口时没有同步登记。

逐项核对时发现其中一项是真实缺口。`internal/store/antigravity_proof.go` 的 `reserveProofRound` 只检查上下文和绝对路径，就读取状态目录下的 `scan.lock`，随后还会检查 `state.lock`。`store.ReserveLocalAntigravityProofRound` 直接进入这条路径；`scanruntime.BindScanPublications` 在只收到一个非空句柄时也会回退到它。两条路径都不需要已经通过守卫打开的 `Store`，因此非安装构建可以读到真实状态目录里的锁文件。同包的 `InspectScanLockContention` 在同样位置先调用 `platform.GuardStateRoot`。

## 修复边界

- `reserveProofRound` 在读取 `scan.lock` 之前调用 `platform.GuardStateRoot(root)`，被拒时返回空轮次。所有调用方原本就处理空轮次，按证明不可用报告。
- 清单登记 13 项。6 项带屏障探针：`store.OpenExistingCurrent`、`store.KnownSources`、`store.ReserveLocalAntigravityProofRound`、`scanruntime.BindScanPublications`、`sessionorigin.ObserverDataDir`、`desktop.Service.SampleQuota`。7 项登记为不触盘：`platform.AntigravityLogPath`、`platform.AntigravityConversationDB`、`doctor.Report.ScopeRecoveryCommands`、`sessionorigin.Reader.SelectAbsentCore`、`store.TryAntigravityProofRound`、`store.Store.BindAntigravityProof`、`store.NewAntigravityProofRound`。
- 清单的检查逻辑、扫描的包集合和既有登记项不变。不取消任何导出。

可观察的行为差别有一处：直接传入指向合法状态目录的符号链接时，单库轮次现在保存物理路径，`BindLocal` 能匹配上；此前别名字符串可能让绑定失败。所有权没有放宽。

## 验证

候选指纹 `b07596273e3949e3918460ef5ca286926d54c4b4`，算法是在临时索引上 `git add -N .` 后取 `git diff HEAD -- . ':!docs' | git hash-object --stdin`。3 个文件，+109/−17。

| 文件 | Blob |
| --- | --- |
| `cmd/agentdeck/ownership_packages_acceptance_test.go` | `5bf7d0f02213fef79e7cf0cb57fb696c906936ec` |
| `internal/store/antigravity_proof.go` | `4c96e98a60da62a05b92d9732f81e5219f7bf922` |
| `internal/store/antigravity_proof_local_test.go` | `cc03ea287475a20f8c05b0e7c97844b33c48f94f` |

所有测试只使用临时账户、临时 HOME 和屏障子进程，没有接触真实状态目录、App Group 或运行中的安装。

- 基线上 `scripts/run-go-test.sh -tags agentdeck_acceptance -run 'TestOwnershipPackageEntrypointInventory' ./cmd/agentdeck` 失败，报出上述 13 项。
- 候选上 `scripts/run-go-test.sh -timeout 60m -p 1 -tags agentdeck_acceptance -run 'TestOwnershipPackage' ./cmd/agentdeck`：顶层 2 个用例通过，76 个屏障子项通过，含 6 个新增探针。
- 候选上 `scripts/run-go-test.sh -timeout 60m -p 1 ./internal/store`：239 通过，0 失败，3 跳过。跳过的是既有的环境与子进程辅助用例。
- `make vet` 与 `git diff --check` 通过。

变异通过 Go overlay 执行，均为测试断言失败，没有编译失败。

| 变异 | 结果 |
| --- | --- |
| 去掉 `reserveProofRound` 的守卫 | `--- FAIL: TestReserveLocalAntigravityProofRoundGuardsStateRoot`；屏障用例里 `store.ReserveLocalAntigravityProofRound` 与 `scanruntime.BindScanPublications` 两个子项失败，子进程被屏障终止 |
| 调用守卫但忽略拒绝 | `--- FAIL: TestReserveLocalAntigravityProofRoundGuardsStateRoot` |
| 绕过 `quota.OpenRefreshCore` 的守卫 | 屏障用例里 `desktop.Service.SampleQuota` 子项失败，子进程被屏障终止 |

## 范围外

未运行全量与 race。清单用例仍不在 PR CI 内，版本装配时手动运行。

## Review — Round 1

2026-12-24。独立冷评审，只读；Codex `gpt-6.3-astra`，low 档，由 Decisions 路由选定。作者为 Antigravity `gemini-4-neon`，high 档。分支 `t3/ownership-inventory-guard`，HEAD `60c59d9518acd13548106f1e61ff1a6a8ab7c4ec`，开始与结束指纹均为 `b07596273e3949e3918460ef5ca286926d54c4b4`。

📊 综合评分：10/10

Verdict: PASS

Completion gate: VERIFIED

### 逐项判断

1. **守卫缺口真实，修法正确：通过。** 原路径没有 `Store` 也能读锁文件。新增守卫与 `InspectScanLockContention` 一致，拒绝时不读锁、不登记轮次。已安装构建和隔离目录的行为不变。
2. **调用方兼容：通过。** `ReserveLocalAntigravityProofRound` 透传空值；`TryAntigravityProofRound` 转为两侧的 `scan_lock` 绑定错误；`NewAntigravityProofRound` 透传；`scanruntime` 的单库回退和 `cmd/agentdeck/main.go` 的各使用处都检查空值或 `BindLocal` 的结果。
3. **13 项登记：通过。** 6 个探针的预期与真实行为一致，拒绝类要求退出 1 并含 `state_ownership_refused`，空值类先检验返回值。`desktop.Service.SampleQuota` 与 `scanruntime.BindScanPublications` 此前被建议登记为不触盘，评审确认两者都能在没有有效句柄时进入状态目录操作，带探针是对的。7 个不触盘项符合既有豁免口径。
4. **清单未被削弱：通过。** 扫描包集合、检查条件、既有条目和原有退出预期都没有改动。
5. **新单测：通过。** 只操作临时账户和临时别名，去掉守卫后必然失败。

### 发现

无。

### 评审者的验证

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh -timeout 60m -p 1 -tags agentdeck_acceptance -run 'TestOwnershipPackage' ./cmd/agentdeck` | 顶层 2/0/0，76 个屏障子项通过 |
| `scripts/run-go-test.sh -timeout 60m -p 1 -run 'AntigravityProof\|ReserveLocal' ./internal/store` | 38/0/0 |
| `git diff --check` | 通过 |

### 范围限制

评审者没有重做变异，核对的是作者日志里的失败行。没有运行全量、race 或真实安装验收。合法符号链接的行为差别来自源码推断，没有单独动态对比。
