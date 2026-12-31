---
status: active
topic: helper-resident-service
subject: scan-drain
---

# 任务 7 扫描排空评审

## Round 1 — 2026-12-31

### 📋 任务评审

📊 综合评分 74/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审对象是 `07c6ba33364cb95ca65f6d0e4c8b297c4e256f82` 之上的未提交候选，指纹 `5060c02ca3db51280c3687d5b188b28293f4507e`，另有三项未跟踪内容。作者为 Codex 主账号，评审为 Claude 的独立冷会话。

#### 结论

- 产品代码的结算规则逐格核对正确：终态发布结果为 `succeeded` 且发布 ID 与已验证快照匹配时才确认刷新成功；`failed`、`not_attempted`、字段缺失、重放回执、取消、失联和回收都没有被当成成功的路径。
- 没有新增用户可见的文案、布局或元素。新 helper 接入仍存活的旧协议 worker 且没有可用快照的冷态，复用既有首读失败与重试入口。
- 作者的 13 项 Go 变异在日志中都有 `--- FAIL` 行和对应断言，没有以编译失败充数。Swift 结算没有变异证据。

#### 🔴 必须修复

- `HRS-T7-R1-F1`（P1）：`EmbeddedHelperRunnerTests.swift` 的既有用例没有随新语义更新，终态不带发布结果，新代码结算为空闲而断言要求成功，托管原生作业必然失败。
- `HRS-T7-R1-F2`（P2）：`resident_test.go` 两处直接回读快照，受产品默认 200 ms 身份读取预算约束，没有使用同包的 `budgeted`；8、10、15 秒的等待上限余量不足。本任务的验收命令带 `-race`。

#### 🟡 建议改进

- `HRS-T7-R1-F3`（P3）：`MenuBarViewModelTests.swift` 的夹具在会话域失败时写 `not_attempted`，真实终态是 `succeeded` 加匹配的发布 ID，使「域未完成不得算成功」的条件没有用例保护。
- `HRS-T7-R1-F4`（P3）：`architecture.md` 有实质修改而 `updated` 未更新。

#### 验证与未验证

`^TestResident` 顶层 4 项、子用例 2 项通过，`check-docs.py` 通过。本轮没有运行 race；本机没有编译或运行 Swift。

评审同时指出，T2 的 App 私有终态语义此时只写在 `incremental-ingest/architecture.md`，稳定契约中没有。这不是本候选的缺陷，已并入修复轮处理。

## Round 2 — 2026-12-31

### 🔄 修复复评

📊 综合评分 94/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

候选指纹 `468a241a8694831c33a46ffe69e7c77ecec79c44`，HEAD 不变。

- `HRS-T7-R1-F1` closed：四个正向调用都传入与前置帧相同的发布 ID，原有断言没有放宽。没有发现其他遗漏的既有用例或夹具。
- `HRS-T7-R1-F2` closed：两处回读都使用 `budgeted`，等待上限统一为 45 秒。作者两轮 `-race ./internal/scanruntime -run '^TestResidentDrain'` 各 6 项通过，没有数据竞争报告；其中一项在 race 下用时约 20 秒，说明原 15 秒上限确实不足。
- `HRS-T7-R1-F3` closed：夹具改为真实 Go 形状。静态推导，去掉结算处的域完成条件后两条用例的新断言都会失败。
- `HRS-T7-R1-F4` closed：`architecture.md` 的 `updated` 为 2026-12-31。
- 稳定契约升为版本 60，写入 App 私有终态、回执重放和首读失败重试规则。新文本与 T2 的实现、`incremental-ingest/architecture.md` 以及本任务的结算规则一致，没有多余承诺或与其他条款的冲突；版本号、日期和变更记录同步，CLI v1 流字节不变。
- 没有新增发现。

#### 验证与未验证

`^TestResident` 6 项、CLI 契约相关用例 16 项、`check-docs.py` 和 `check-desktop-refresh-integration.sh` 通过。评审没有自行运行 race，只核对了作者的日志。Swift 的类型检查、原生用例和 Swift 侧变异都没有本机结果，依赖托管 `desktop` 作业。
