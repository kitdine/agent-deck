---
status: active
topic: quota-stability
subject: quota-native-fixture
---

# 任务 13 quota-native-fixture 的评审

本记录覆盖任务 13 `quota-native-fixture`：A8 隔离实测的入口脚本、纯合成时间线、`cmd/agentdeck` 的 Debug-only 种子、专用 Debug 宿主、Widget 的隔离桥与采样，以及期望矩阵和证据判定脚本。

一项用户裁定约束本任务，评审不把它当作缺陷：

- 2027-01-01：「更新成功但没有可读窗口」的对照只在 Codex 上验。规则与产品代码不变；该状态在 Codex 上经显式空的 `rateLimitsByLimitId` 可达，在 Claude 与 Antigravity 当前的成功路径上不可达，两端记为不适用并写明理由。

作者为 Codex 主账号 gpt-6.2-sol（xhigh），六轮评审均为 codex-plus 账号 gpt-6.2-sol（high）的冷会话；不同账号按不同 harness 计。各轮评审只读，首尾指纹一致。本机不编译、不运行 Swift，Swift 结果来自托管 CI。

## Round 1 — 2027-01-01

### 📋 任务评审

📊 综合评分 58/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审对象是 `9f0d22999e564e2e23917d403faa14234f8d58d8` 之上的未提交候选，跟踪差异指纹 `df8e15f12fbe34ff8106860eacd0980c720a7499`。同一内容的托管探测运行 53150168616 全部作业通过。默认构建的入口隔离和 Swift 条件编译边界清楚，未发现正式界面的文案、布局或元素变更。

#### 🔴 必须修复

- `QS-T13-R1-F3`（P1）预期的撤回或到限事件缺失时，采集汇总可以漏报缺证。
- `QS-T13-R1-F1`（P2）Release 构建继承 Go 夹具标签，默认构建缺专门回归。
- `QS-T13-R1-F2`（P2）种子固定了根目录，但数据库叶路径的安全性留给了普通写入器。
- `QS-T13-R1-F4`（P2）交接暂停超时与十分钟期限没有形成可判定的证据。
- `QS-T13-R1-F5`（P2）每步强制重载会掩盖恢复首发与撤回的生产重取信号。
- `QS-T13-R1-F6`（P2）若干固定场景的名称没有对应的生产者状态转换。
- `QS-T13-R1-F7`（P2）Antigravity 夹具把不可比的官方 usage 与可比的来源混到同一个替身。
- `QS-T13-R1-F8`（P2）注册后失败与启动未获进程身份时，收尾无法回滚已完成的动作。
- `QS-T13-R1-F9`（P2）签包把 HEAD 写入两个 Swift 包，但独立校验只绑定了 Go helper 的源码版本。

#### 🟡 建议改进

- `QS-T13-R1-F10`（P3）仓库内的 A8 操作说明缺签包输入和升级前观察的交接。

## Round 2 — 2027-01-01

### 🔄 修复复评

📊 综合评分 66/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

候选指纹 `5b1ed5f273a3d2d1786e2d6df4273b5e83db4132`。第 1 轮的 10 项里 6 项关闭，其余并入下列新编号。

- `QS-T13-R2-F1`（P1）I1、I2 与 Codex 的脚本路径不会建立 App 首次发布基线。
- `QS-T13-R2-F2`（P1）采集对多个必要状态使用过宽的默认值，反例和空缺都能消失。
- `QS-T13-R2-F3`（P2）到限提前和继承旧预算都可被判成有效证据。
- `QS-T13-R2-F4`（P2）重载仍可能在目的组未接收稿时被记为已验证。
- `QS-T13-R2-F5`（P2）旧版证据导入无法证明文件来自隔离身份。
- `QS-T13-R2-F6`（P3）直接运行 Python 自测依赖调用方的 umask。

## Round 3 — 2027-01-01

### 🔄 修复复评

📊 综合评分 73/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

候选指纹 `9a4f4b66acb4f23e1adfa21bdfb54388e51491a2`。作者新增期望矩阵，14 个场景逐格声明必需证据；基线改由真实的全量刷新建立。第 2 轮的项已关闭或并入下列新编号。

- `QS-T13-R3-F1`（P1）合法的锁前撤回结果在同一份汇总内被判失败。
- `QS-T13-R3-F2`（P1）矩阵外的专项证据可以缺席，逐格测试覆盖不到采集组合。
- `QS-T13-R3-F3`（P2）首发推进与收集采用不同的证据窗口，冷态空稿缺可达的正向证据。
- `QS-T13-R3-F4`（P2）升级矩阵没有从已核验的旧稿建立比较起点。
- `QS-T13-R3-F5`（P2）路线切换矩阵把 Antigravity 故障判到 Claude，并拿整区可用性代替单端状态。

评审同时确认了三端的事实：「更新成功但没有可读窗口」只在 Codex 上可达。用户据此作出上文的裁定。

## Round 4 — 2027-01-01

### 🔄 修复复评

📊 综合评分 87/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

候选指纹 `bf9b82a5e6bcc6fd010e9830c23d5bb96a1c7ae3`。第 3 轮的 5 项全部关闭，裁定的落实得到确认；评审另造的两条全部正确的轨迹通过。

- `QS-T13-R4-F1`（P1）十分钟到限与二十分钟停运可由与物理时钟矛盾的日志证明：汇总接受声明的时长，不核对实测时间戳的差。
- `QS-T13-R4-F2`（P2）升级冷启缺少必需的启动回执时可以静默通过。

## Round 5 — 2027-01-01

### 🔄 修复复评

📊 综合评分 90/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

候选跟踪差异指纹 `6b7a45855ba4473c341720e37386b18206cbdefc`，全树 `df8e89c70a977c2fe920dd2d7e70c935b6749fb0`。同一内容的托管探测运行 53171794590：`desktop` 作业全部步骤成功，普通阶段 1138 项通过、4 项跳过，常驻阶段 16 项、路由阶段 42 项、两个重启阶段各 1 项通过；Linux race 各分片通过；`go_checks` 首次有一项与本任务无关的失败（`internal/scanruntime` 的 `TestWorkerCancelToRelease/cancel-trace`），重跑通过。

第 4 轮两项关闭：时长改由实测时钟差证明，缺启动回执单独记缺失。

- `QS-T13-R5-F1`（P2）`all-writes` 场景重启后，发布器沿用已写入的待撤回槽，只在状态升级时再次写槽；判定器却要求新进程重新写槽，把合法的 `restart-after-20m` 与 `after-restart` 两步误报为缺证据。

## Round 6 — 2027-01-01

### 🔄 修复复评

📊 综合评分 98/100

✅ Verdict: PASS
Completion gate: VERIFIED

候选全树 `a1d9be0a87d17743ee889bebdc797a2e715c1b21`。本轮只改两份 Python 脚本，Swift 与 Go 未变，上一轮的托管结果继续适用。

- `QS-T13-R5-F1` 关闭：重启后沿用旧槽时，判定改用与原发布号、撤回序号精确绑定的槽回读和新会话的按端重试日志；新进程回执、启动后的计数和实测计时仍然必需，全通道失效仍要求失败的写槽尝试。
- 评审按 Swift 的槽文件格式在临时目录构造三端槽文件，经现有字节桥实际读回后送入完整矩阵。槽绑定到错误的发布号或撤回序号、缺启动回执、时长不足、重试来自旧会话或别的端、全通道失效缺写槽尝试，都判为失败或缺失。
- 24 组正向轨迹零失败、零缺失；5 个抽查变异都有具名的失败行。前几轮已关闭的项没有回退。没有新增发现。

#### 证据收口

候选原样提交为 `fefea38639e6ea4190281b2b4e1401bf6429d623`，树 `a1d9be0a87d17743ee889bebdc797a2e715c1b21`。

- 本机定向验证：codex-plus 会话（与作者不同账号）在该提交上运行，起止身份一致。`bash scripts/run-quota-stability-acceptance.sh self-test` 在 umask 022 与 077 下各 64 项通过；`cmd/agentdeck` 带 `quotaacceptance` 标签的任务用例 24 项通过（9 个顶层、15 个子用例），`-race` 下再次通过；默认构建的夹具不可达用例通过，`-race` 下再次通过；`make check-macos-widget-acceptance` 12 项通过；`gofmt`、两组标签的 `go vet`、`git diff --check` 与隐私检查通过。文档检查首次在纯拷贝里因缺少 Git 索引上下文失败，给拷贝绑定自己的索引后的一次复跑通过。
- 托管 CI：见第 5 轮的运行 53171794590，其 Swift 与 Go 内容与本提交相同。

没有验证的：真实签名的隔离身份会话、原生合盖与停运、App Group 槽在进程退出后的留存、旧版混装、WidgetKit 交付与系统重绘，留给版本装配后的隔离实测和任务 10；`cmd/agentdeck` 整包的本机 race，只有托管 Linux race。

证据门禁查询结果为 `VERIFIED`，评审与 L2 两项各有一条通过记录，内容状态摘要 `7bab7c51a32ee8fb82c8a8248ea369d6cab1407fd099e153cd2557c07220e8c6`。
