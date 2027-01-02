---
status: active
topic: helper-resident-service
subject: update-boundary
---

# 任务 9 更新边界与 App 交接验收评审

作者为 Claude，评审为 Codex 主账号的独立冷会话，八轮都在 2027-01-01 完成。评审对象始终是 `c7d8d89d8dd699dde6f24bbbeab4e464b6b0061d` 之上的未提交候选。Swift、Go 与 Xcode 入口在第 1 轮之后没有再改，托管探测运行 53129448901 覆盖这部分内容：`desktop` 作业 19 个阶段全部退出 0，普通阶段 1124 项通过、4 项跳过，常驻阶段 16 项、路由阶段 42 项、两个重启阶段各 1 项通过，Linux race 8 个分片通过。第 2 轮起的修改只落在 `scripts/test-resident.sh`、`scripts/test-resident-control.py` 和架构文档三个路径。

## Round 1 — 2027-01-01

### 📋 任务评审

📊 综合评分 90/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 结论

- `ResidentHandoffTests` 与 H4 各项断言通过托管 XCTest；替身安装的验收标签入口只在带标签构建中存在。
- `handoff` 脚本的裁决层有两处漏报。

#### 🔴 必须修复

- `HRS-T9-R1-F1`（P2）原子交换后的 `watch` 裁决忽略退出错误，并把未完成事件计作续跑。
- `HRS-T9-R1-F2`（P2）显式隔离命令已改写替身安装根时，缺少暂停证据仍能掩盖失败。

## Round 2 — 2027-01-01

### 🔄 修复复评

📊 综合评分 97/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

- `HRS-T9-R1-F1`、`HRS-T9-R1-F2` 关闭：命令最终状态与扫描证据分别裁决，四种错用根的组合都进入失败清单。
- 新增 `HRS-T9-R2-F1`（P3）：非原子移包的首轮 `watch` 超时后脚本继续移包，却没有记录「两轮之间」的位置证据缺失。

## Round 3 — 2027-01-01

### 🔄 修复复评

📊 综合评分 90/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

- `HRS-T9-R2-F1` 关闭：替换前最后一条会话事件必须是完整的 `scan_completed`。
- 新增 `HRS-T9-R3-F1`（P2）：`watch` 已输出扫描事件后被 SIGTERM 结束，仍按启动期豁免只列为缺失。
- 新增 `HRS-T9-R3-F2`（P2）：双扫描中旧命令已证实缺锁，新命令先退出时只列为缺失。

## Round 4 — 2027-01-01

### 🔄 修复复评

📊 综合评分 92/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

- 前三轮五项发现的原复现路径都已修复。
- 新增 `HRS-T9-R4-F1`（P2）：放行时进程已退出，会抹掉更早已看到的缺锁。
- 新增 `HRS-T9-R4-F2`（P3）：双扫描的旧包重试实际从新包启动。
- 用户在本轮后裁定：修完这两项后封顶，此后只有「失败判成通过」「触及真实账号数据」和同类已证实失败被抹掉的问题阻断，其余列入已知局限。

## Round 5 — 2027-01-01

### 🔄 修复复评

📊 综合评分 95/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审对象指纹 `386fe639`，全树 `9a6eed6f76ae48038515107262b1c5e084021551`。

- `HRS-T9-R4-F1`、`HRS-T9-R4-F2` 关闭：查锁与放行两次观察各自保存当时的进程、映像、存活与时点；重试按启动映像归属。
- 新增 `HRS-T9-R5-F1`（P2）：后续 CLI 或双扫描已超时，最终退出 0 可以清空失败结论。
- `HRS-T9-R5-L1`、`L2`、`L3` 列入已知局限：放行前观察与实际放行之间的 50 ms 并存盲区；等待期限从各次采集开始计；主命令超时标签优先于同条记录里的其他错误。

## Round 6 — 2027-01-01

### 🔄 修复复评

📊 综合评分 95/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审对象指纹 `177350d4`，全树 `5577a2e795e726d0359a37b111440ab6f4132ae2`。

- `HRS-T9-R5-F1` 关闭：已记录的命令超时都进入失败清单。三条已知局限已如实写入架构文档。
- 新增 `HRS-T9-R6-F1`（P2）：等待暂停时，迟到的暂停标记可以覆写已观测到的超时，得到 `incomplete` 和空失败清单。
- `HRS-T9-R6-L1` 列入已知局限：命令是否结束以脚本观察到的退出为准。
- 同一类「后读覆写先前观察」的问题已连续出现四轮，主控要求改为结构性修法：每次等待的观察结果一经记录不再改写。

## Round 7 — 2027-01-01

### 🔄 修复复评

📊 综合评分 95/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

- `HRS-T9-R6-F1` 关闭。
- 新增 `HRS-T9-R7-F1`（P2）：App 在首次退出判定前已超期，窗口内 CLI 尚未返回时这条证据被跳过，App 后来退出即漏报。
- `HRS-T9-R7-L1`、`L2` 列入已知局限：关闭自动更新步骤的 worker 名单含停止观察之后的样本；`watch` 期限超限偏严地算作验收失败。
- 用户在本轮后裁定：修完 `HRS-T9-R7-F1` 后收窄例外。已证实的失败得到 `incomplete` 且失败清单为空不再阻断，前提是这种结果不会被当作通过；仍须修复的只有「失败判成通过」和「触及真实账号数据」。

## Round 8 — 2027-01-01

### 🔄 修复复评

📊 综合评分 98/100

✅ Verdict: PASS
Completion gate: VERIFIED

评审对象指纹 `ef940737`，全树 `4402134a6894e889bdeb9bd85921ef08fb3250ea`，起止一致。

- `HRS-T9-R7-F1` 关闭：退出判定改为独立的连续存活采样，不再依赖窗口内 CLI 的返回时机。原反例在两种替换方式下都得到退出码 1 与 `app_did_not_exit`；进程号被复用的对照判定正确。
- 评审运行：`scripts/test-resident-control.py` 在 umask 022 与 077 下各 201 项通过，`scripts/test-resident-hosted.py` 168 项通过，`bash -n`、`check-docs.py`、`git diff --check` 通过。作者一侧 512 个变异全部由具名失败行击杀。
- 无阻断项。三条扣分项都是文档与判据精度，已在评审通过后由主控写入[架构](../architecture.md)：
  - `HRS-T9-R8-L1`：退出通知晚到时，旧退出判据偏严。
  - `HRS-T9-R8-L2`：已知局限总则漏掉「只剩固定缺失项」的例外。已改写。
  - `HRS-T9-R8-L3`：结果判读的重跑指令应区分固定缺失项，并说明环境污染时的提前拒绝。已改写，同时写入用户 2027-01-01 裁定的通过标准。

#### 证据收口

候选原样提交为 `7b02406e5633c06b66569c4823bd78aa959aed9e`，树 `4402134a6894e889bdeb9bd85921ef08fb3250ea`。

- 托管 CI：在该提交上的运行 53240301842 中 15 个作业通过、1 个跳过，含 `go_checks`、`verify` 和 Linux race 8 个分片。`desktop` 作业退出码 0：普通阶段 1124 项通过、4 项跳过，常驻阶段 16 项通过，路由阶段 42 项通过，两个重启阶段各 1 项通过。
- 本机验证：Codex 主账号的会话用 `git archive` 导出该提交后在仓库外运行，起止提交树一致。`internal/installation` 整包在普通与 `-race` 下各跑一遍：无标签各 24 项通过、1 项跳过，`agentdeck_acceptance` 标签各 26 项通过、2 项跳过。`scripts/test-resident-control.py` 在 umask 022 与 077 下各 201 项通过，`scripts/test-resident-hosted.py` 168 项通过，其余离线自测与静态检查通过。

没有做的：

- 隔离实机的 `scripts/test-resident.sh handoff` 没有运行。按用户裁定，它并入装配候选上与 A8、`lifecycle` 同一次本机隔离身份会话，用户在场，结束即注销登记；结果按[架构](../architecture.md)「结果判读」的通过标准判定。
- 真实的 Sparkle 替换与 App 所有权锁是 `handoff` 的固定缺失项，须由同一候选的独立证据补齐。
- Swift 一侧的变异，以及装配候选上的联合验收。

证据门禁查询结果为 `VERIFIED`，评审与 L3 两项各有一条通过记录，内容状态摘要 `b2fe2ccaa936c50b1fd702948cb01f69220e438a6a470aca1ec3e2ad2925cd22`。
