---
status: active
topic: opencode-support
subject: reconcile-projection
---

# 任务 4 对账投影评审

## Round 1 — 2026-12-29

### 📋 任务评审

📊 综合评分 82/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

对象为 `t3/opencode-usage-design` 的 HEAD `2804fc63d48a56e9c4892968a117435211f0f208` 加两个未提交文件 `internal/usage/opencode_reconcile.go` 与 `internal/usage/opencode_reconcile_test.go`，范围指纹 `8727ed0eacb644ef7e4c9efe00d975872f73f8d9`，起止一致。同一工作树里任务 3a 的未提交候选不在本次范围。实现由 Codex 主账号的 Sol 完成，评审者为 Codex Plus 账号的 Sol 独立冷会话，只读；两个账号按用户 2026-12-29 的决定算作不同 harness。方法是逐条对照任务节与需求、架构条款，在临时 SQLite 库上经生产持久化入口复现，运行定向普通与 race，并用 overlay 做变异。

逐条验收除项目范围的覆盖声明外均通过：只读 T2 发布事实，同代取 C 与 A，待定稿差额为未知，五列手算、真零、缺列与溢出，正负混合与项目净抵消，同名项目与模型分组，较小旧值恢复与留存子集，累计、差额、留存不进入综合聚合，SQL 不读墙钟。定向普通与 race 各 8 个测试通过。候选原有测试击杀 10 个变异，1 个存活。`internal/usage` 整包达到 10 分钟上限未跑完。

#### 🔴 必须修复的问题

- `T3-T4-R1-F1`（P2）同一项目里有会话首次定稿超时时，按项目查询仍返回 `current` 与 `pending=0`，把部分小计显示为完整。项目筛选只看行的当前项目键，尚未首次定稿的在册会话没有这个键而被排除，随后项目状态却按全槽名册已知来判定。已用生产入口复现：两个在册会话经历史页写入同一项目证据，一个正常定稿，另一个发布首次超时，项目报告同时给出 current 与待处理 0。修法是在按项目过滤前保留未确认当前归属的在册成员形成的覆盖缺口，为项目范围单独计算完整性。

#### 🟡 建议改进

- `T3-T4-R1-F2`（P3）多会话范围应显示最早参与值的核对时刻，候选实现正确，但把早晚比较反转的变异没有被现有 8 个定向测试拦住。

#### 未验证

`internal/usage` 整包、与任务 3a 候选的联合运行、后续任务接入 CLI 后的展示。

## Round 2 — 2026-12-29

### 📋 第一轮修复独立复评

📊 综合评分 98/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

对象为 HEAD `2804fc63d48a56e9c4892968a117435211f0f208` 加同样两个未提交文件，范围指纹 `6f726055a5dbfeed8c75bed809da8b84c2349115`，起止一致。作者为 Codex 主账号的 Sol。上一轮评审所在的 Codex Plus 账号按用户 2026-12-29 的指示暂停派发，本轮由 Antigravity Gemini 4 Neon 的独立冷会话复评，只读。方法是经生产持久化入口在临时库上重新复现，核对作者引用的契约行号，运行定向普通与 race，并用 overlay 做变异。

`T3-T4-R1-F1` 关闭。实现为项目范围单独计算名册完整性：同一项目存在首次定稿超时、没有当前项目键的在册会话时，未筛选的项目列表、按项目筛选的合计与项目行，以及按项目筛选后的 Provider、模型、日分组都不再同时报告 current 与待处理 0，已核对小计保留，无法断言的计数为未知。边界对照确认全部定稿的项目、空库与只有缺席会话的项目没有被误降级。作者引用的需求、架构与 CLI 规格行号和语义属实。`T3-T4-R1-F2` 关闭：槽、项目、Provider、模型、日五层都断言取最早参与的核对时间，把早晚比较反转的变异在五层全部触发失败。上一轮存活的变异已被击杀。

定向普通与 race 各 9 个测试通过，抽查上一轮通过的 7 项验收均未回退。

#### 🟡 建议改进

- `T3-T4-R2-F1`（测试覆盖）去掉成员状态须为在场这一条件的变异在候选自有测试里存活。实现本身经独立对照用例验证正确。

#### 未验证

`internal/usage` 整包、与任务 3a 候选的联合运行、后续任务接入 CLI 后的展示。

## Round 3 — 2026-12-29

### 📋 收尾增量确认

📊 综合评分 99/100

Verdict: PASS
Completion gate: NOT_VERIFIED

对象为 `internal/usage/opencode_reconcile.go` 与 `internal/usage/opencode_reconcile_test.go` 的未提交改动，范围指纹 `f15a3609f78713806da85158a5c7ffbb53d1bca1`，HEAD `2804fc63d48a56e9c4892968a117435211f0f208`，起止一致。评审者为 Antigravity Gemini 4 Neon，作者为 Codex Sol。方法是定向用例与两个变异。

第二轮的测试覆盖观察关闭：新增 `TestOpenCodeReconcileProjectRemainsCurrentAfterUnassignedAbsence` 经生产持久化入口造数，移除 `MemberState == "present"` 条件的变异被它的项目列表与项目筛选两处断言击杀。生产文件与第二轮通过时逐字节一致。测试文件剥离新增部分后与第二轮逐字节一致。架构与 CLI 文档新增的 7 行与生产代码行为一致。

#### 🟡 建议改进

- `T3-T4-DC1-F1`（P3）移除同一行 `ProjectID == ""` 条件的变异在全部定向用例上存活。

该项已修复：作者判定变异不等价，新增 `TestOpenCodeReconcileAssignedPendingPreservesProjectCoverage`，验证一个已有项目归属的会话在后继轮定稿超时后仍保留精确的待处理计数，另一个项目的覆盖保持完整。修复只新增测试，范围指纹变为 `f0268ad0cb247233625e2b0f241717ec81114e5c`，生产文件字节不变。主控核对了测试差异为纯新增，两个变异的日志各有对应用例的失败行且没有构建失败，普通与 race 定向各 11 项通过。

任务 4 的两个文件在不含任务 3a 未提交改动的 HEAD 副本上可独立编译并通过定向测试。

#### 未验证

整包、全仓、生产扫描到 CLI 与桌面的组合验收、真实 OpenCode 数据库。
