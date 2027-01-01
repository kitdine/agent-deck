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

## Round 3 — 2026-12-31

### 🔄 修复复评

📊 综合评分 96/100

✅ Verdict: PASS
Completion gate: VERIFIED

定点复评托管构建修复。第 2 轮候选原样提交为 `3f0283e419b36741ddfe9cc3393efe3d808a6f06` 后，托管运行 53009205540 的 `desktop` 作业在 App 构建阶段退出 65，重跑一次仍失败，原生用例没有运行。作者改了两个文件共三行：Shared 测试补上缺失的 DesktopApp SPI 导入，一处 helper 退出错误显式写出枚举类型。候选指纹 `2020f88e0b5031035d85a7988a97ef9d004feadc`。

- 三行修改只影响编译与可见性。显式枚举类型没有改动条件、两个分支的值和参数，重载候选只有一个，错误分类与已核对的结算规则不变。
- `HRS-T7-R1-F1` 至 `F4` 维持关闭，没有新增发现。
- 公开日志不含编译诊断，不能断定两处修改中哪一处触发了此前的构建失败。

#### 证据收口

候选原样提交为 `620f56c68e116b1725e6570ac81ac349b1785d55`。提交前，同一内容先作为探测提交推到临时分支运行托管 CI；探测提交与本提交的树相同，都是 `f2c1cb98b36e9e0a62a7f2cf19ad1d825ef07c0d`，临时分支已删除。

- 托管 CI：运行 53066022876 全部作业通过，含 `go_checks`、`verify` 和 Linux race 各分片。`desktop` 作业 19 个阶段退出码都是 0。普通阶段 1101 项通过、4 项跳过；常驻阶段 16 项通过；路由阶段 42 项通过；两个重启阶段通过。相对上一次全部通过的运行 52964248264，普通阶段多出 7 项，即 `ResidentScanDrainTests` 的六项和一项 App 用例；跳过数不变。
- 本机 race：作者在相同的 Go 内容上运行 `scripts/run-go-test.sh -race ./internal/scanruntime -run '^TestResidentDrain'` 两次，各 6 项通过，没有数据竞争报告。

没有验证的：Swift 一侧的变异；逐条读取原生用例结果，公开日志只给出计数；装配候选上的联合验收。

证据门禁查询结果为 `VERIFIED`，评审与 L3 两项各有一条通过记录，内容状态摘要 `b14c6a5acb6ae8a6674aaff45afde27a80f76d08ab88dc52fd78056572ea7a7c`。
