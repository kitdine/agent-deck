---
status: active
topic: incremental-ingest
subject: settlement-integration
---

# 任务 11 结算集成评审

## Round 1 — 2026-12-26

### 📋 任务评审

📊 综合评分 8/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，纳入新增文件并排除文档的指纹 `346a35f0402d55de5e6a786332cdd9a554143f0f`。Codex Astra high 实现主要路径，Codex Sol max 补充 CLI 测试。其余执行端额度不足或已停用，由另一独立冷会话的 Codex Sol max 复核十个路径、原始验证证据和事务间读取。起止指纹一致。

#### 🔴 必须修复的问题

**II-SI-R1-F1（P1，OPEN）身份待定的库存仍可被读为完整。** `FinishUsageForSettlement` 先提交完整覆盖，`SettleTelemetry` 另行提交后返回身份待定，最后才由 `ResolveUsageSettlement` 降级。隔离探针 `TestReviewSettlementCoverageAcrossPendingCommit` 通过仓库 Go 包装器运行，两个子例均因行为断言失败。独立只读连接在待定提交后、降级前读到 `complete`。不中断时最终变为 `partial`，取消降级再调用库存恢复入口并新开读连接时仍为 `complete`。

普通和分批路径都须防止外部读者及独立结算使用未决的完整边界。保留轮内必要输入、上一有效边界及已提交计量。复验事务间读取、迟到文件、降级写失败、取消、重开、修订一致、旧轮冲突及重试后恢复完整。

**II-SI-R1-F2（P2，OPEN）准备阶段可能把回滚行数算作已提交变化。** 静态核对发现 `SaveSourceThreadIdentities` 将尝试更新的行数与提交错误一同返回。`PrepareSourceIdentities` 在检查错误前累计变化，轮内 `prepared` 可能因此为真。当前未发现该标志单独触发错误计费或成功回执。验证首批失败时变化为零，前批成功后本批失败仍保留已确认前缀，错误原样可查。

#### 🟡 建议改进

无单列建议。

#### 🟢 优点

普通和分批轮的单次结算断言能检出重复调用。覆盖待定严格子例在默认、显式开关及 race 中均执行通过。CLI 首次与恢复导入的阶段计数、重复调用变异及相邻退出码和错误提示用例均有证据。11 项变异均触发对应断言。

#### 📝 总结

现有正常收尾验证未覆盖事务间窗口。修复后须独立复评，最终回归和组合 A6、跨端版本矩阵与原生验收另行核定。

## Round 2 — 2026-12-26

### 📋 结算与覆盖边界复评

📊 综合评分 8.5/10

✅ Verdict: FAIL
Completion gate: NOT_VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，含新增文件、排除文档的指纹 `5fd2a1b3263cfc6f545e39feacaf58c6ae10ce1f`。Antigravity Gemini 4 Neon xhigh 独立冷会话核对 Codex 联合修复、真实数据库及文件探针。首尾指纹一致。

#### 🔴 必须修复的问题

**II-SI-R2-F1（P1，OPEN）仅元数据分批轮在本轮写入完成前封存了修订。** `serving.go` 提前调用 `finishPair` 后，`FinalizeInventory` 和 `SaveSourceFailures` 仍可能更新设置，导致修订递增。`readBoundary` 随后拒绝本轮自己取得的凭据。隔离用例 `TestReviewTask11R2MetadataOnly/clearedTransientFailure` 移除先前不可读的临时文件后，第二轮只有一批，两个域均报扫描失败。用量库存仍待处理，会话库存却已完成，到期遥测未结算。须在保留迟到写入冲突保护的同时消除自身写入造成的冲突。

II-SI-R1-F1 的事务间完整状态泄漏和取消恢复反例已通过修复验证。仅元数据路径仍需跟随 II-SI-R2-F1 复验。

II-SI-R1-F2 closed: 首批提交遭拒时已保存计数与持久更新均为零，后批遭拒时保留先前提交的 64 行，准备结果与独立连接读回一致，原错误仍可追溯。

#### 🟡 建议改进

无单列建议。

#### 🟢 优点

待确认的库存不能被独立结算消费。真实子进程退出重开后保留上次有效边界，普通与分批的部分文件对照均通过。严格待定子例已实际运行且通过。

#### 📝 总结

同输入的五组小样本对照中，普通轮和分批轮均只提交一次，账本、游标一致，重复轮零新增。健康样本未覆盖上述失败清除场景。修复后再核对两条路径与修订顺序。

## Round 3 — 2026-12-26

### 🔄 结算与覆盖边界复评

📊 综合评分 9.5/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

HEAD `f84ec74c46df41235e6f6852e89c850b75e7b5c4`，含新增文件、排除文档的差异指纹 `8a1f74850349eb85345e68e14f2a63ec277c05fe`。Codex GPT-6.2 Sol max 独立冷会话对照 15 个路径和绑定此候选的普通、race 与变异日志。相对第二轮仅 `serving.go` 和 `serving_telemetry_coverage_test.go` 发生变化。复用已执行的探针，未重复启动测试。

#### 🔴 发现状态

- II-SI-R2-F1 closed: 仅元数据轮先完成库存收尾、会话检查点及两域失败缓存处理，随后签发用量凭据。原 `TestReviewTask11R2MetadataOnly/clearedTransientFailure` 一批完成，两域库存同头且均为 `complete`。失败缓存消失，指纹存在，到期贡献一次，重扫零新增。关闭扫描拒写时两域失败，未签发凭据。封存后外部写入仍触发 `ErrCoverageConflict`，保留上次有效边界。
- II-SI-R1-F1 closed: 确认前独立读者不能将本轮当作有效完整边界。结算后、确认前发生写入时拒绝确认，保留已提交贡献，重试零新增。取消、重开和身份待定沿用未完成语义。仅元数据轮在确认后发布今日快照，分类后再做最终发布，实测零正文、一个确认批，两次发布各一次。
- II-SI-R1-F2 closed: 保持第二轮结论。提交拒绝只报告已保存的前缀，首批拒绝为零，后批拒绝保留先前 64 行。相关实现和回归未变。

#### 🟡 新发现

无。定向 race 的 `TestServingMetadataOnlyReconcilesOriginsAndRestoredOverrides` 首轮达到 15 秒时限，原时限下独占复验 12.00 秒通过，没有竞态报告。超时原因未单独证实。

#### 🟢 点名验证

`scripts/run-go-test.sh` 定向普通 29 项通过，race 首轮 10/11 通过，余项如上复验。显式 `AGENTDECK_I3_STRICT_PARTIAL=1` 的 `TestI3Entry/settlementPendingCoverageIsPartial` 实际执行并通过。六个隔离变异均命中预期行为断言，无构建失败。

#### 📝 总结

本轮关闭代码复评发现。整包回归、命令入口、同负载结算与 A6、双库版本矩阵仍需逐项核定。版本语料验收与 T4 汇合按各自契约执行。

## Round 4 — 2026-12-29

### 🔄 托管 CI 失败修复的测试差量复评

📊 综合评分 9.7/10

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

HEAD `e50f568e3df769e037ee3b37d5106066ca9b06c3`，18 个任务路径含新增文件的差异指纹 `3660d081d73bf1c74c574514121230e77695d3dc`，评审起止一致。评审期间 HEAD 由 `f84ec74c` 前进到 `e50f568e`，新提交只改 `scripts/ci/` 下两个文件，不触及任务路径。Claude Opus 5.6 medium 独立冷会话复评，作者为 Codex GPT-6.3 Astra high。相对第三轮评审的树，产品代码与其余 14 个路径未变，差量限于四个测试文件，共 +103/−8。

#### 🔴 发现状态

无 P1–P3 发现。第三轮关闭的三项保持关闭。

#### 🟢 点名验证

- `internal/ingest/metrics_test.go`: 取消替身改用原子计数，保持前 N 次成功、其后一直取消。断言不依赖哪个 worker 先遇到取消，未变弱。PR #165 上 `TestDiscoveryStopsWithItsContext` 的数据竞争来自该替身。
- `round_recovery_test.go`、`sweep_requests_test.go`、`settlement_visibility_test.go`: Darwin 仍要求在 1 秒内回收已死进程的锁。非 Darwin 断言所有者未知时保留锁，符合契约。夹具改名锁文件前确认锁属于已回收的子进程。
- `internal/scanruntime` 与 `internal/store` 横查没有同类遗漏。
- ingest 定向 race 连续 20 次通过。Darwin 三个崩溃用例及九个子项通过。本机模拟所有者无法判定时走非 Darwin 分支通过。Linux 测试二进制编译和 `go vet` 通过。四个变异均以具体断言失败被击杀，无构建失败。

#### 📝 总结

本轮只覆盖测试差量。Linux 上的真实运行、整包 race 与原生 XCTest 由托管 CI 证明。A6 的 16 项竞争测量因负载污染没有有效结论，12,510 来源发布和代表性规模整轮基线尚未测量，需在安静窗口补测。上述各项完成前门禁保持 NOT_VERIFIED。
