---
status: historical
retired: 2026-12-02
created: 2026-12-02
---

# 缺陷：额度采集持久化测试在负载下偶发失败

Beads `ad-bug-quota-capture-200ms-test-flake`。v0.9.0，Lane A。
工作区 `agent-deck.fix.quota-capture-200ms-test-flake`，分支 `fix/quota-capture-200ms-test-flake`。

## 现象

`TestRunQuotaCaptureChainsAndPersists` 在服务端或本机负载较高时偶发得到空窗口。基线 `73e6f01dd1747cac714884ef89af1e7a70349282` 的五次定向竞态运行均在检查两个持久化窗口时失败。

## 根因

测试使用真实 SQLite，并要求生产入口在 200 ms 内完成打开和写入。进入生产期限后，打开热库超过该预算时，捕获仍交付先前命令的输出并返回成功，持久化按既有 fail-open 契约放弃。测试的持久化断言因此受机器负载影响。

## 修复边界

在成功持久化用例中使用 `testing/synctest` 的虚拟时钟。先前命令写 stdout 时释放真实 `state.lock`，可借两条窗口记录判断串接是否先于数据库打开。既有持锁用例继续通过生产入口检查期限和 fail-open。变更位于 `cmd/agentdeck/quota_capture_test.go`。

## 验证

当前候选以基线加二进制 diff SHA-256 `d53420b4f232b7e9f4d1a371ed76ecef96f87e25ffb6f0145d0048e9b577e812` 标识。测试文件 blob 为 `ca4a0aa3ab7fbad98569f28dc7dd0a7eda3719a4`。环境为 Go 1.27.1、Intel macOS、隔离 HOME 与状态目录。旧候选的验证记录见 Round 1。

- 基线运行 `scripts/run-go-test.sh -race -run '^TestRunQuotaCaptureChainsAndPersists$' -count=5 ./cmd/agentdeck`，五次均在持久化断言失败，退出码 1。
- 候选运行 `scripts/run-go-test.sh -race -run 'TestRunQuotaCapture' -timeout=3m ./cmd/agentdeck`，七个用例通过，退出码 0。
- 候选运行 `scripts/run-go-test.sh -race -run '^TestRunQuotaCaptureChainsAndPersists$' -count=5 -timeout=3m ./cmd/agentdeck`，五次通过，退出码 0。

## Review — Round 1

### 📋 额度采集测试竞态评审

📊 总体评分：6/10

✅ 评审结论：FAIL

#### 🔴 严重问题 — 必须修复

**QCF-R1-F1 — 两个用例仍会因 200 ms 期限丢失持久化结果。**
`cmd/agentdeck/quota_capture_test.go` 的 `TestQuotaCaptureCLIEntryBeforeStdinAndPublication` 和 `TestQuotaCaptureLocalAccountEvidence` 均要求生产调用在墙钟期限内完成持久化。隔离运行 `scripts/run-go-test.sh -race -run 'QuotaCapture' -count=3 -timeout=5m ./cmd/agentdeck` 退出 1，两例各失败三次，断言分别得到 0 行与空窗口。仅在临时 overlay 延长捕获期限时，两例均通过。测试应稳定验证 CLI 串接与发布顺序、实际账号证据和持久化，保留生产期限与 fail-open 断言。

#### 🟡 建议改进 — 推荐

**QCF-R1-F2 — 成功用例依赖在虚拟时钟外预热读取连接池。**
`cmd/agentdeck/quota_capture_test.go:181` 的预热与现有连接池后台任务行为耦合。虚拟时钟内写入使用合成观测时间。修复应让夹具的时钟和资源生命周期边界显式可查，并确认测试断言仍保护指定行为。

#### 🟢 已满足的部分

`TestRunQuotaCaptureChainsAndPersists` 在竞态验证中三次通过。临时变异将串接移到数据库打开后，导致 stdout 断言失败。原持锁用例继续验证真实 200 ms 期限和 fail-open，三次通过。

#### 📝 总结

评审候选为 `73e6f01dd1747cac714884ef89af1e7a70349282` 加生产相关范围 diff SHA-256 `4e442195330bb38ba58af951368e05efde0784d66ca45d4e3f775bdc7271c695`。Claude Code 的 `claude-opus-5-5` high 独立校验，实际环境 Go 1.27.4、Intel macOS。主控核对原始测试输出和文件身份。同文件的两个持久化用例复现已知缺陷，本轮返回修复。

完成门禁：FAILED

修复范围包含 QCF-R1-F1、QCF-R1-F2。

### R1 修复与定向验证

候选 `d53420b4f232b7e9f4d1a371ed76ecef96f87e25ffb6f0145d0048e9b577e812` 扩展到同文件中三个成功持久化用例。CLI 和本地账号测试继续保护真实串接、发布代次、账号证据和反例。SQLite 连接池的创建和关闭在同一个虚拟时钟内，单独的持锁场景保留真实时钟。

隔离运行 `scripts/run-go-test.sh -race -run 'QuotaCapture' -count=3 -timeout=5m ./cmd/agentdeck`。九项各通过三轮，退出 0。入口或墙钟采样挪到 stdin 后、移除匹配账号输入的三个临时对照，均触发相应断言并退出 1。

## Review — Round 2

### 📋 额度采集测试独立复评

📊 总体评分：9/10

✅ 复评结论：PASS

#### 🔴 严重问题 — 必须修复

无。QCF-R1-F1 已关闭。CLI 入口、账号证据与持久化在虚拟时钟下保留原语义。独立变异去掉采集同意检查时，CLI 用例报写入两行而预期零行，退出 1。

#### 🟡 建议改进 — 推荐

QCF-R1-F2 已关闭。测试将 SQLite 连接池的打开、预热和资源回收限制在同一个虚拟时钟内。独立变异去掉数据库关闭时，测试因遗留阻塞任务失败，退出 1。

#### 🟢 已满足的部分

CLI 测试分别约束入口墙钟采样、发布代次及 stdin 顺序。虚拟时钟中的实际身份读取覆盖缺密钥、账号匹配、账号不匹配与时间递增。生产期限和独立真实锁用例继续承担 fail-open 验证。

#### 📝 总结

冷上下文 Claude Code Opus 5.5 high 复评，Go 竞态九项各跑两次，18/18 通过。主控核对原始验证输出和精确候选 `73e6f01dd1747cac714884ef89af1e7a70349282` 加 scoped diff SHA-256 `d53420b4f232b7e9f4d1a371ed76ecef96f87e25ffb6f0145d0048e9b577e812`，测试 blob `ca4a0aa3ab7fbad98569f28dc7dd0a7eda3719a4`。R1 的旧候选与失败历史保留在对应轮次。

完成门禁：VERIFIED
