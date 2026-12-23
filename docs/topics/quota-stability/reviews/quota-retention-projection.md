---
status: active
topic: quota-stability
subject: quota-retention-projection
---

# quota-retention-projection 任务评审

## Round 1 — 2026-12-23

### 评审信息

- **结论：FAIL，综合评分 5/10。** 四项发现需要修复：Claude 更换比较密钥后仍确认旧窗、已撤下的观察可回流、失败边界可被错误跨越，以及单窗成功后过早清除整卡的部分恢复提示。
- **评审者：** 独立冷评审者，第 1 轮；OpenCode 实际运行模型 `openai/gpt-6.2-sol`，推理档 `high`。作者为 Codex `gpt-6.3-astra`（medium）。
- **候选：** `t3/quota-stability-design`，HEAD `8555b3269f1a04a707235533926ed197610a615b`；28 个修改文件、4 个新增文件。
- **开始指纹：** `4e6e9117cb35dbc21e98c32dbff4d4cb2d6aed35`；**结束指纹：** 相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **方法：** 按任务 1、文件所有权表、需求、架构和两端 UX 合同追踪实际读写路径；在隔离 HOME、状态根和受限 PATH 下运行测试，反例和变异只在临时副本执行。仓库未修改，临时目录已清理。
- **未覆盖：** 原生端到端验收；本轮核验 Go 投影、SQLite 行为及 Go/Swift 静态兼容矩阵。未运行 race、全仓 Go 或 Swift 套件。

### 发现清单

#### QS-T1-R1-F1 · P1 · Claude 比较密钥已更换，桌面仍确认旧窗

- 位置：`internal/desktop/subscription.go:196-204,234-237`；`internal/quota/retention.go:65-86,267-269`。
- Claude 桌面入口检查路线和库内失效标记，随后用库内的旧比较引用验证旧窗，未检查当前状态根的比较密钥。
- 复现：给合成账号 A 建立可读窗；移走隔离根的旧密钥；让真实 `ProbeIdentity` 接点通过合成账号 B 的替身响应创建新密钥；在身份事务提交前读取桌面。评审者用例 `TestReviewerRetentionRequiresLiveClaudeKey` 证实 `BuildSubscription` 仍将 A 的旧窗标为已确认。
- 建议：桌面投影只读校验当前状态根的比较密钥；密钥缺失或已证更换时撤下依赖旧证明的窗。旧 CLI 继续使用现有读取合同。

#### QS-T1-R1-F2 · P1 · 墙钟校正或仅重读身份，可使同一已撤下观察重新可见

- 位置：`internal/quota/retention.go:24-35,253-286`。
- 两条序列均未写入新窗。第一条：留存截止为 `t+10m`，用墙钟与 mono `(t+11m, t+3m)` 读到零数，随后墙钟校正为 `(t+4m, t+4m)`，同一旧窗重新可见。第二条：正常直证窗到 `t+10m` 撤下，`t+11m` 只提交同账号身份，原观察重新可见，截止升到 `t+21m`。
- 复现用例：`TestReviewerRetentionDoesNotRevive`、`TestReviewerRetentionIdentityRereadDoesNotRevive`。
- 建议：让稳定的观察键与原已发截止随证据传递，按该键保留不可延长的上限与撤下状态，保持读事务只读。回归测试使用连续序列，覆盖前跳后回拨、仅续身份证明、同窗及另一端重发。

#### QS-T1-R1-F3 · P2 · 失败排序和共享窗基线均可越过失败边界

- 位置：`internal/quota/retention.go:211-219,261-266`；`internal/quota/identity_reconfirmation.go:105-116`；`internal/desktop/subscription.go:175-183`。
- 容差内回拨：匿名窗已经提交，随后额度失败；墙钟回拨 500 ms 使失败时间戳早于窗口。下一次投影仍显示该匿名旧窗，并标为 `Retained=false`。复现用例 `TestReviewerRetentionWallRollbackDoesNotSupersedeFailure`。
- 提交交错：失败观察时只有周窗；50 ms 后，StatusLine 抢先提交缺失的五小时窗，随后失败事务看到两窗。失败发生时没有完整共享窗基线，旧周窗本不应获得宽限。复现用例 `TestReviewerRetentionLateCommitDoesNotCompletePriorBaseline`。
- 建议：为失败保存可独立注入的同 boot/mono 顺序证据；只允许能证明严格晚于失败的合格新窗覆盖失败。按失败边界判断两条共享窗是否齐备，证据不足时不给旧窗宽限。让桌面真实入口也能独立注入 boot/mono。

#### QS-T1-R1-F4 · P2 · 单窗成功清除 envelope 失败后，整卡过早解除部分恢复

- 位置：`internal/quota/retention.go:261,348-364`；`internal/quota/claude_local_commit.go:88-95,119-125,178-186`。
- 复现：两条共享窗正常后提交失败，再通过真实 `CommitClaudeLocal` 的 `usage-success` 分支提交仅含五小时窗的缓存，并通过本任务的证据写入接点提交五小时新窗。`TestReviewerRetentionPartialAfterEnvelopeClearsFailure` 证实周窗仍为 `Retained=true`，整卡却已是 `Partial=false`。原因是部分恢复只在 envelope 仍带 `failure` 时计算。
- 建议：依据仍有效的失败边界、各窗的较新合格观察和明确裁剪事实判断整卡恢复。两条共享窗均恢复且仍列出的模型窗已更新或被合法裁剪后，再清除提示。

### 逐项核验

| 项目 | 判断 |
| --- | --- |
| 保留与过期 | 单次读的软硬等号、重置等号、60 分钟封顶、继承证明上限、真实 0% 与缺失百分比均有通过证据。连续读、匿名窗失败和部分恢复有上述反例。 |
| 时钟 | 纯投影分别注入墙钟和 boot/mono，覆盖同刻、回拨 1 秒、超两秒、前跳及重启后 mono 归零；缺锚点分支拒读。新增 SQL 路径无 `now`、`CURRENT_TIMESTAMP` 等业务读钟。桌面入口用 `Service.Now` 注入墙钟，boot/mono 仍固定取原生时钟。 |
| 账号与事务 | 同轮先写身份再失败仍受轮开始前证明的截止约束；重复失败未延长该上限。同密钥换号推进代际，迟到旧代失败被拒绝。证据随窗口获胜判定写入或清除；失败证据和 envelope 同事务，故障注入验证了回滚。未发现新增 deferred 读转写路径。 |
| 迁移与兼容 | 42→43 两列均可空；缺列旧库降级，旧行不推断证据。任务 1 明确要求登记 `claude_cache_baseline`，当前 NULL 保持原行为，任务 2 再读写。Go 与 Swift 兼容矩阵一致；42 发布升级后仍可读，并从 43 库重投影额度。Go 迁移号集中，装配时仍需同步 Swift 矩阵和金标。 |
| 既有读法 | 旧 CLI 文本与本地投影、采样、Credits、Codex 对应用例通过。 |
| 测试质量 | 现有定向用例保护等号边界、失败前证明、证据持久化、事务回滚和旧库降级；未覆盖上述连续时钟、密钥轮换和局部成功的反例。 |

### 命令与结果

以下均经 `bash scripts/run-go-test.sh` 执行，数量按顶层用例统计。

| 范围 | 结果 |
| --- | --- |
| 任务节规定的五个选择器（`./internal/desktop ./internal/quota`） | 5/5 通过 |
| `./internal/quota` 整包 | 422 项：417 通过、2 超时、3 跳过 |
| `./internal/desktop` 整包 | 138 项：136 通过、2 个按需性能剖析用例跳过、0 失败 |
| `./internal/store ./internal/backup` 迁移与备份相关选择器 | 15/15、5/5、5/5 通过 |
| `./cmd/agentdeck` 原生上限与额度命令相关选择器 | 1/1、5/5 通过 |

整包超时归因：`TestProbeClaudeProseKeepsHarmlessDarwinACLs` 的两个子例和 `TestProbeClaudeProsePATHWinsOverHomeFallback` 报 `deadline`；两个顶层用例在候选和 HEAD 基线各单独跑一次，4/4 通过，归为既有 5 秒探测时限波动，不列为候选发现。

### 变异

| 变异 | 观察到的 FAIL 行 |
| --- | --- |
| 硬期限等号仍显示窗口 | `--- FAIL: TestQuotaObservationDeadlines/hard-equal`；`--- FAIL: TestQuotaObservationDeadlines/rollback-one` |
| 失败绑定改用本轮刚写入的身份，而非轮开始前的证明 | `--- FAIL: TestQuotaRetentionProjection` |
| 令获胜窗口的证据 `UPDATE` 不命中 | `--- FAIL: TestQuotaRetentionProjection` |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审信息

- **结论：FAIL，综合评分 6/10。** `QS-T1-R1-F4` 关闭；`QS-T1-R1-F1`、`F2`、`F3` 在相邻路径上仍可复现，另有四项新发现。
- **评审者：** 独立冷复评者，新会话；OpenCode 实际运行模型 `openai/gpt-6.2-sol`，推理档 `high`。修复者为作者线程 Codex `gpt-6.3-astra`（medium）。
- **候选：** `t3/quota-stability-design`，HEAD `8555b3269f1a04a707235533926ed197610a615b`。
- **开始指纹：** `fe9998acd3adff4bab6750d4b2db8c20db6d56a5`；**结束指纹：** 相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **方法：** 逐项重放第 1 轮的复现序列，再沿修复新增的 `ObservationID`、`ObservationLimit`、`WindowPresentation.Constrain`、`SnapshotReader.DesktopRetention`、`Service.QuotaBootStamp`、`UsageFailure.FailureStamp` 追踪实际调用方；反例与变异只在隔离 HOME、状态根和临时副本中执行。仓库未修改。
- **未覆盖：** 原生端到端验收、race、全仓 Go 与 Swift 套件。

### 第 1 轮发现的关闭情况

| 发现 | 判断 |
| --- | --- |
| `QS-T1-R1-F1` | 未关闭。新写入的窗已随证据校验当前比较密钥；升级库中证据列为 NULL 的历史窗仍走旧判定，见 `QS-T1-R2-F1`。 |
| `QS-T1-R1-F2` | 未关闭。同一进程内的回流已堵住；撤下状态只在进程内保存，新进程重新显示，见 `QS-T1-R2-F2`。 |
| `QS-T1-R1-F3` | 未关闭。显式带戳的失败已按 boot/mono 排序；实际调度调用不带戳，且清除 envelope 后跨 boot 的局部窗口仍可越界，见 `QS-T1-R2-F3`、`F4`。 |
| `QS-T1-R1-F4` | 关闭。整卡恢复改按各窗较新合格观察与裁剪事实判断，原复现序列得到 `Partial=true`。 |

### 发现清单

#### QS-T1-R2-F1 · P1 · 升级库的历史窗在密钥轮换后仍确认旧账号

- 位置：`internal/quota/retention.go:372-385`；`internal/desktop/subscription.go:204-229,413-415`。
- 从 42 升级的库中，既有窗口的 `presentation_evidence` 为 NULL。这类窗不携带比较密钥证据，桌面入口对它们跳过当前密钥校验，轮换密钥后仍把旧账号的窗和身份标为已确认。每个升级用户都有这类行。
- 复现用例：`TestReviewerF1LegacyConfirmedAfterKeyReplacement`。
- 建议：桌面密钥失效检查独立于新证据列；当前密钥缺失或已更换时，撤下所有依赖旧基线的窗与身份，无证据的历史窗按不可确认处理。

#### QS-T1-R2-F2 · P1 · 新 helper 进程重新显示上一进程已撤下的观察

- 位置：`internal/quota/retention.go` 中包级 `issued` 表及其读写处。
- 观察上限与撤下状态只保存在进程内。上一 helper 进程已撤下的观察，在新进程里从头计时并重新可见；间隔读取同样成立。复现用例：`TestReviewerF2AcrossHelpers`、`TestReviewerF2IntervalAcrossHelpers`。
- 对修复者提出的三个设计选项，评审者裁定本任务必须补上交接接口：投影在整卡聚合前接收调用方带回的上次限制，并返回本次限制；持久化由后续的桌面缓存与 Widget 任务负责。
- 另：包级 `issued` 没有淘汰上限，长时间运行的进程会无限增长。

#### QS-T1-R2-F3 · P2 · 实际调度调用没有失败戳，晚到的窗补全失败前基线

- 位置：`internal/quota/refresh_schedule.go:514-529`。
- 生产调度路径构造 `UsageFailure` 时不带 `FailureStamp`，提交端在事务内补戳。失败观察与提交之间晚到的窗因此被算进失败前基线，旧周窗获得本不应有的宽限。复现用例：`TestReviewerF3MissingFailureStamp`。
- 建议：在观察到失败的时刻成对采样墙钟与 boot/mono；缺少原采集戳时不给宽限，不在提交端补戳。

#### QS-T1-R2-F4 · P2 · 清除 envelope 后跨 boot 的局部窗口绕过失败边界

- 位置：`internal/quota/retention.go:166-179,299-315`。
- 单窗成功清除 envelope 上的失败记录后，失败事实随之消失。重启后 boot 标识变化，另一条仍停在失败前的共享窗被判为不可比较并放行，显示为未保留的新数。复现用例：`TestReviewerF3BootChangeAfterEnvelopeClear`。
- 建议：按库代与账号代保留失败事实，直到各窗都有严格晚于失败的合格观察；把「不可比较」与「未发生失败」分开，前者不给宽限。

### 命令与结果

以下均经 `bash scripts/run-go-test.sh` 执行，数量按顶层用例统计。

| 范围 | 结果 |
| --- | --- |
| 任务节规定的五个选择器 | 5/5 通过 |
| `./internal/quota` 整包 | 419 通过、3 跳过、0 失败 |
| `./internal/desktop` 整包 | 136 通过、2 跳过、0 失败 |

### 变异

6 项变异全部击杀，每项均观察到具体的 `--- FAIL` 行，无编译失败计入。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-23

### 评审信息

- **结论：FAIL，综合评分 6/10。** 第 2 轮的七项全部关闭。本轮三项新发现都是偏保守过头，其中两项 P1：普通失败后重启，之后的成功新读数一直被隐藏；没有任何失败的健康账号约 10 分钟后额度被撤下。
- **评审者：** 独立冷复评者，新会话；Claude `claude-opus-5-6`，派发档位 `high`。修复者为作者线程 Codex `gpt-6.3-astra`（xhigh）。
- **候选：** `t3/quota-stability-design`，HEAD `8555b3269f1a04a707235533926ed197610a615b`，未提交。
- **开始指纹：** `2fc0ca44d0faa358dc52c430df8c1fb1b77f387e`；**结束指纹：** 相同（`git diff HEAD -- . ':!docs' | git hash-object --stdin`）。
- **方法：** 沿生产调用链核对每个新接口，并自写反例重放；反例与变异只在临时副本执行，HOME、状态根和 PATH 均已隔离。仓库未修改。
- **未覆盖：** 原生端到端、race、全仓 Go、Swift 套件，以及 Antigravity 生产者接线。
- **前提：** 目前六个生产写窗入口都不传证据，新证据只能经 `writeQuotaWindowWithEvidence` 写入，任务 2、3 将接入它。`QS-T1-R3-F1`、`F2` 因此在接线后对用户生效；它们属于任务 1 要冻结的投影规则，序列都是日常场景。

### 前两轮发现的关闭情况

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| `QS-T1-R1-F1`、`QS-T1-R2-F1` | 关闭 | 证据为 NULL 的历史窗，在密钥未变、更换、缺失、恢复四种状态下，逐一核对了 serving 读取、两种 serving 构建和完整刷新；更换或缺失时均为零窗、无登录。旧 CLI 不变。 |
| `QS-T1-R1-F2`、`QS-T1-R2-F2` | 关闭 | 限制在整卡聚合前合并，JSON 往返后仍能撤下旧观察。持久化属范围外。 |
| `QS-T1-R1-F3`、`QS-T1-R2-F3` | 关闭 | 经真实调度器，在失败观察与提交之间插入晚到窗；注入探测与 `/usage` 文本解析两条分支下，旧周窗都没有获得宽限。`UsageFailure` 的 Claude 生产构造点只有调度器一处。 |
| `QS-T1-R2-F4` | 关闭，但引入回归 | 失败事实不再随 envelope 清除而丢失；边界无法跨重启解除，见 `QS-T1-R3-F1`。 |
| `QS-T1-R1-F4` | 保持关闭 | 对应用例通过。 |

新接口的生产调用方：`DesktopRetention` 仅由 `buildSubscription` 的桌面分支调用，完整刷新、serving 构建和 serving 读取都经过它；`Retention` 无生产调用方；`QuotaRetention` 尚无生产赋值，属后续任务；`BuildQuotaCommandSubscription` 按合同绕过新投影。未发现绕过密钥校验的桌面读路径。

### 发现清单

#### QS-T1-R3-F1 · P1 · 失败后重启，新的成功读数一直被隐藏

- 位置：`internal/quota/retention.go:216-250`（`pendingBoundary`）、`263-269`（`after`、`supersedes`）、`382-399`。
- 解除失败边界要求新窗与失败处于同一 boot。重启后的新窗永远不满足，又会继承旧边界；只有之后再失败一次，或换代、换库，才能解除。
- 序列一：两条共享窗正常，`+5m` 失败，随后重启；`+20m` 起每轮身份与 usage 都成功，envelope 失败已清除，两窗都有新的 direct 读数；从 `+20m` 到 `+22h20m` 共 12 次读取，可见窗始终为 0，桌面卡片为 0 窗且无失败原因，CLI 仍有 2 窗。三组对照（未重启、未失败、两者都无）始终为 2 窗。
- 序列二：失败后两窗已由 StatusLine 恢复，但 envelope 失败尚未清除；重启后的新帧同样为 0 窗，未重启时为 2 窗。
- 合同：architecture 写明系统重启后「只有合法的新证明及观测能恢复」，新观测应当能恢复显示。
- 建议：写入时若接收戳属于当前 boot，而已提交的失败戳属于另一 boot，即可证明新窗晚于失败，因为进程不能跨重启存活；仍须要求 `ObservedAt` 晚于失败时刻。重启前的旧窗仍由 `elapsed` 拒绝。现有用例 `bootChangeAfterEnvelopeClear` 断言重启后的新周窗必须隐藏，与合同相反，应一并改写。

#### QS-T1-R3-F2 · P1 · 健康账号在没有失败时约 10 分钟后丢失额度

- 位置：`internal/quota/retention.go:403`、`591`；`internal/desktop/subscription.go:273-310`。
- direct 窗被写入时的身份截止封顶，同账号身份持续续期也不生效；交接的 `Until` 又把首次读到的截止固定下来。
- 序列：间隔为默认 5 分钟，`t=0` 写入五小时窗，软期限 30 分钟；身份每 5 分钟成功续期，全程无失败；`+6m` 卡片为 1 窗已确认，`+11m`、`+16m`、`+21m`、`+26m` 均为 0 窗，身份仍为 current，失败为空。
- 真实性：账号空闲时，现有调度把 `/usage` 间隔逐步拉长到 10、20、40、60 分钟，额度会显示约 10 分钟后消失，直到下次读取。
- 同源问题：失败留存也被多截。窗在 `0`、身份在 `5m` 续期、`9m` 失败时，库内上限为 `+15m`，投影却在 `+10m` 撤下。
- 合同：只有 inherited 窗「额外受入库时绑定的期限约束」；健康态「跨第十分钟仍可显示」。
- 建议：只冻结撤下状态和留存截止，健康期限随连续有效的身份更新；403 行与 591 行都要改。须能区分「到期前续期」与「中断后重读」，否则 `QS-T1-R1-F2` 会回归，可在身份提交事务中判断旧证明是否仍有效。

#### QS-T1-R3-F3 · P3 · 一条窗撤下时，无证据的历史窗被一并移除

- 位置：`internal/desktop/subscription.go:276-300`。
- 序列：升级库中模型窗的证据为 NULL，五小时窗已有新证据。`+1m` 卡片 2 窗；`+31m` 五小时窗到期，卡片变为 0 窗；`+33m` 五小时窗更新，又回到 2 窗。与该函数注释「密钥未否决时可保留历史显示」相反。
- 建议：只移除被撤下的窗；密钥不可用时再清除全部。

### 是否过度保守

| 常见情况 | 结果 |
| --- | --- |
| 升级后首次读取，密钥未变 | 合理：窗口仍显示，标为未确认，登录保留。 |
| 密钥存在且未更换 | 合理。 |
| 无失败时重启 | 合理：重启后的新窗正常显示。 |
| 失败后重启 | 过头，见 `QS-T1-R3-F1`。 |
| 无失败的空闲账号 | 过头，见 `QS-T1-R3-F2`。 |

评审者另指出：任务 2 接线前所有 Claude 卡片都会显示「未确认」，任务 1 不宜单独进入发布。

### 交接接口与设计判断

- 交接接口输入输出足够，序列化往返无损；不传 `Previous` 时退回进程缓存，不报错，但新进程不记得上次的撤下。256 槽按库、客户端和窗键计数，真实使用远低于上限，未发现仍在显示的观察被淘汰。给后续任务的提醒：读取关闭或客户端被门禁拦下时不返回 `Limits`，调用方应按 `ObservationID` 合并，不能整体覆盖。
- 不需要重做设计，可在任务 1 内修复；但不建议继续逐点加条件。一个 `Until` 同时承担读龄、身份有效期和留存上限三种含义，是几轮反复的原因。修复前应先写明两条判据：跨 boot 如何证明「晚于失败」，以及身份「连续续期」与「中断后重读」如何区分。
- 现有用例能保护「该撤下时撤下」，缺少「该显示时显示」的断言；应补三条正向用例：失败后重启再成功、身份连续续期跨过 10 分钟、单窗撤下时历史窗保留。

### 命令与结果

均经 `bash scripts/run-go-test.sh` 执行，按顶层用例计数。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| 任务节五个选择器 | 5 | 0 | 0 |
| `./internal/quota` 整包 | 415 | 4 | 3 |
| `./internal/desktop` 整包 | 136 | 0 | 2 |
| store 与 backup 迁移相关 | 167 | 0 | 0 |

quota 整包的四个失败为 `TestProbeClaudeProseKeepsHarmlessDarwinACLs`、`TestClaudeIdentityProbeSharesResolvedContext`、`TestClaudeIdentityProbeRejectsInvalidProcessResults`、`TestProbeClaudeProseTrustsNormalRelativeLinks`，判断为既有时限波动：整包运行期间本机负载约 200 至 880；基线与候选各单独跑 2 次，16/16 通过，耗时区间重叠；候选未改动这些探测代码。`TestClaudeIdentityProbeSharesResolvedContext` 恰在 4.00 秒失败，与身份探测的 4 秒时限一致。

### 变异

11 项全部击杀，均有具体 FAIL 行，无编译失败。

| 变异 | 观察到的 FAIL 行 |
| --- | --- |
| 不比较密钥 ID | `--- FAIL: TestQuotaSectionUnavailable/replacedKey` |
| 密钥缺失视为可用 | `--- FAIL: TestQuotaSectionUnavailable/legacyMissingKey` |
| 密钥不可用时不清卡片 | `--- FAIL: TestQuotaSectionUnavailable/legacyConfirmedAfterKeyReplacement` |
| 忽略 `Previous` | `--- FAIL: TestQuotaRetentionProjection/acrossHelpers` |
| 忽略进程缓存 | `--- FAIL: TestQuotaRetentionProjection/forwardCorrection` |
| 不淘汰缓存 | `--- FAIL: TestQuotaObservationDeadlines/boundedCache` |
| 去掉写入时身份封顶 | `--- FAIL: TestQuotaRetentionProjection/identityAfterRestart` |
| 提交端补戳 | `--- FAIL: TestQuotaRetentionProjection/missingFailureStamp` |
| 提交前才采样 | `--- FAIL: TestQuotaRetentionProjection/scheduledFailureStamp` |
| 不保留失败边界 | `--- FAIL: TestQuotaRetentionProjection/bootChangeAfterEnvelopeClear` |
| 边界不作用于同卡其它窗 | `--- FAIL: TestQuotaRetentionProjection/bootChangeAfterEnvelopeClear` |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 4 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 7/10。Round 3 的三项发现主路径均已关闭；三条期限与两条判据的拆分清晰。本轮在真实可达路径上复现两项 P2 新发现，另有两处合同缺口需要决定。
- 评审者：独立冷复评者，第 4 轮，只读；Antigravity `gemini-4-neon`，high。本轮修复者为 Round 3 的评审者 Claude `claude-opus-5-6`，high。
- 候选：`t3/quota-stability-design`，HEAD `8555b3269f1a04a707235533926ed197610a615b`；候选指纹 `afddb62bbc6b3fbf35d3f01a4afddb6cf87b471f`，开始与结束一致。
- 方法：对照需求、架构、`ux/menubar.md`、`ux/widget.md`、任务表与 `cli-design.md`，逐行审查 `internal/quota/retention.go` 的规则表与实现，以及 `internal/desktop/subscription.go`、`internal/quota/identity_transition.go`。在隔离临时 HOME 与状态目录下执行定向选择器、迁移选择器与两个整包；在临时副本中编写反例、重放前序与日常序列，并做 19 项变异。
- 未覆盖：原生端到端验收、`-race`、全仓 Go 与 Swift 测试。持久化、Widget 发布、生产写窗入口接线与 Antigravity 接线属任务 2、3、5、6、12。

### 此前发现的关闭判断

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| `QS-T1-R1-F1` | 保持关闭 | 更换或缺失密钥后，`direct` 与 `inherited` 窗不再给出读数，登录与套餐清除。匿名窗的分支另见 `QS-T1-R4-F1`。 |
| `QS-T1-R1-F2` | 保持关闭 | 同一间隔下，时钟前跳后回拨与过期后同账号重读都不再复活已撤读数。缩短间隔的分支另见 `QS-T1-R4-F2`。 |
| `QS-T1-R1-F3`、`F4` | 保持关闭 | 容差内墙钟回拨不越过失败边界；单窗成功后整卡保持部分状态，直到共享窗都恢复且模型窗更新或裁剪。 |
| `QS-T1-R2-F1` 至 `F4` | 保持关闭 | 无证据的升级历史窗在密钥更换或缺失时清除；跨进程的显示上限在整卡聚合前合并，缓存有 256 槽上限；失败时刻在观测瞬间成对采样；失败边界随行持久化。 |
| `QS-T1-R3-F1` | 关闭 | 跨重启的已提交失败按「写入者在本次启动取戳且观测晚于失败」判定。重放 Round 3 的两条序列，从 +20m 到 +22h20m 共 12 次读数都稳定显示两窗且已确认；重启前的旧窗仍不显示。 |
| `QS-T1-R3-F2` | 关闭 | 健康的 `direct` 窗由身份提交在同一事务内续期，默认 5 分钟间隔下跨过 10、15、20、25 分钟持续显示。 |
| `QS-T1-R3-F3` | 关闭 | 只撤下没有读数的单窗，密钥有效时保留无证据的历史兄弟窗。 |

### 规则表对照

对照对象是 `internal/quota/retention.go` 顶部的规则表。

| 条目 | 判断 |
| --- | --- |
| 读数期限（`Soft`） | 合同未明确。合同只对匿名窗写了到软期限即撤数；对健康的 `direct` 与 `inherited` 窗只写沿用正常读龄、重置与证明期限，也没有与空闲退避到 40、60 分钟对齐。见需要决定的问题 1。 |
| 归属期限（`AccountUntil`） | 方向一致，实现有缺口，见 `QS-T1-R4-F2`。 |
| 留存上限（`RetainUntil`） | 一致。 |
| 匿名窗无归属期限、不留存 | 一致；密钥已更换时未撤下，见 `QS-T1-R4-F1`。 |
| 判据一，同一次启动 | 一致。 |
| 判据一，跨重启 | 一致。 |
| 判据一，缺失败戳 | 合同未细化，取更晚刷新周期或超过 2 秒容差，属合理的保守取舍。 |
| 判据二，连续续期与中断重读 | 2 秒余量属合同未细化的保守取舍；缩短间隔见 `QS-T1-R4-F2`；身份尝试失败期间隐藏留存窗见需要决定的问题 2。 |

### 日常序列

| 序列 | 结果 |
| --- | --- |
| 升级后首次读取 | 通过。兼容卡显示历史窗并标未确认，不推断新证据。 |
| 健康账号持续使用，5 分钟间隔 | 通过。+6m 到 +26m 都显示两窗且已确认。 |
| 健康账号空闲，间隔 10、20 分钟 | 通过。全程两窗。 |
| 健康账号空闲，间隔 40、60 分钟 | 五小时窗在 30 分钟撤下直到下次读取，周窗全程显示。符合规则表，属合同缺口。 |
| 失败后恢复 | 通过。 |
| 失败后重启、无失败重启 | 通过。 |
| 身份续期成功与失败交替 | 通过。 |
| 探测间隔由 15 分钟缩短到 5 分钟后过期重读 | 失败，见 `QS-T1-R4-F2`。 |
| 比较密钥更换时库内有匿名窗与 `direct` 窗 | 失败，见 `QS-T1-R4-F1`。 |

### 保留事项的裁定

- 空闲账号五小时窗 30 分钟撤下：合同未规定，不能由所引 Widget 条文推出。见需要决定的问题 1。
- 密钥不可用时带证据的匿名窗仍显示为未确认：密钥已更换时与合同相悖，记为 `QS-T1-R4-F1`；仅密钥文件缺失且无替换证据时属合同未禁止的取舍。
- 身份尝试失败期间留存的旧数暂不显示：合同两处条文有张力，不判违规。见需要决定的问题 2。
- 生产写窗入口未接证据：符合任务分解，属任务 2、3、12。

`internal/quota/identity_transition.go` 的 5 行改动：该文件列在任务 2，但任务 2 依赖任务 1 且串行执行，改动位于同账号无失效的提交事务内，与任务 2 要做的代际隔离不冲突，放在任务 1 合理。

### 新发现

#### QS-T1-R4-F1 · P2 · 比较密钥已更换时，旧代匿名窗仍显示，`direct` 与 `inherited` 窗未标为已撤下

- 位置：`internal/quota/retention.go:550-578,598-610,646-648`；`internal/desktop/subscription.go:281-291`。
- 问题：密钥缺失与密钥已更换被合并成一个布尔值。密钥不可用时只清空证明，匿名窗的投影不依赖证明，仍给出读数，并在撤回处理中被改回显示；`direct` 与 `inherited` 窗走临时隐藏而不是永久撤下，传给下游的显示上限也未标撤下。
- 真实触发：身份探测已建立新密钥、身份提交尚未写入失效记录之间的窗口。
- 复现：账号持有密钥 K1，库中有同代的 `/usage` 文本窗（匿名）与状态行窗（`direct`）；移除 K1 并装入 K2；构建订阅。结果是五小时窗仍在卡片与呈现中显示，两条显示上限都未标撤下。
- 条文：需求的用户可见要求第 3 条（观察到比较密钥轮换后两面撤下旧代窗口、登录名、套餐及 Credits，晚到的旧成功和旧失败都不能恢复）；架构的写入与读数资格；`ux/menubar.md` 与 `ux/widget.md` 的失效条款。
- 建议：区分已更换与缺失，或在密钥不可用时统一撤回当前代全部已分类窗口；三类窗都输出无读数并标撤下。补正反用例。

#### QS-T1-R4-F2 · P2 · 缩短探测间隔后，已过期的旧身份仍被续期并复活旧读数

- 位置：`internal/quota/retention.go:463-485`；`internal/quota/identity_transition.go:116-147`。
- 问题：身份提交先用新时刻覆写上次成功时间，再续期。续期只把新时刻与旧行保存的归属期限比较，而该期限仍按旧的较长间隔算出，没有检查旧身份按缩短后的间隔是否已过期。
- 复现：间隔 15 分钟；0 分登录并写入 `direct` 窗（有效到 30 分）；4 分把间隔改为 5 分（身份于 10 分到期）；5 分桌面读取一次；12 分刷新并提交同一账号。提交后归属期限被改写到 22 分，13 分仍显示两窗且已确认。
- 条文：需求的用户可见要求第 2 条（过期的身份不能给旧读数续期）；架构的时钟第 1 条（设置变化只允许缩短期限）。
- 建议：身份提交在写入前读取上次成功时间并传给续期；旧身份的截止取既有期限与「上次成功时间加两倍较短间隔」中较早者。补缩短后过期不续期、未过期仍续期两个用例。

### 观察

- 续期的容差边界在恰好等于期限减 2 秒时允许续期，现有用例固定了这个口径；2 秒是实现自选的余量，不是合同值。
- `internal/quota/refresh_schedule.go` 在共享文件顺序表中要与 T4 任务 6、T7 任务 12 串行交接，任务 1 已在该文件加入失败观测，装配时留意合并边界。

### 需要决定的问题

1. 健康的 `direct` 与 `inherited` 窗到达读数期限（五小时窗为 30 分钟）时的去留。
   - 保持现状：到期即撤数。空闲账号在 40、60 分钟节拍下，五小时窗每轮空白 10 到 30 分钟；健康态 30 分钟消失，反而早于失败留存的 35 分钟。
   - 改为到期后标「读数已过期」继续显示，直到重置、归属到期或更长上限。空闲账号全程可见五小时窗；界面可能显示 30 到 60 分钟前、已标过期的旧读数。
2. 身份尝试临时失败期间，仍在失败前证明有效期内的留存窗是否继续显示。
   - 保持现状：隐藏。避免身份未知时卡片仍显示已确认旧数；没有 `.claude.json` 的用户断网时失败留存立即失效。
   - 改为凭失败前已持久化的证明继续显示到留存上限，除非出现明确的切号、注销或换密钥。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh` 执行。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| 任务 1 的五个选择器（`./internal/desktop ./internal/quota`） | 5 | 0 | 0 |
| store 与 backup 迁移选择器，按最终内容重跑 | 83 | 0 | 0 |
| `./internal/quota` 整包 | 419 | 0 | 3 |
| `./internal/desktop` 整包 | 136 | 0 | 2 |

`internal/quota` 整包没有用例撞时限。`TestAntigravityExecutorAuthPromptAndDeadlineReapProcessGroup` 在 HEAD 与候选各跑两次都通过，耗时区间重叠。

### 变异

19 项，全部击杀，均正常编译，规则表每一行的撤下与显示两个方向都有覆盖。涉及的 FAIL 行来自 `TestQuotaObservationDeadlines`（含 `soft-before`）、`TestQuotaRetentionProjection` 的 `idleCadence`、`accountRenewal`（四个子用例）、`retainedLimit`、`intervalAcrossHelpers`、`laterThanFailure`（七个子用例），以及 `TestQuotaSectionUnavailable` 的 `siblings`、`legacyConfirmedAfterKeyReplacement`、`legacyMissingKey`。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 5 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 7.5/10。按修订后设计重做的主体规则正确，Round 4 两项发现关闭；新增一项 P2、三项 P3。
- 评审者：独立冷评审，只读；Claude `claude-opus-5-6` high。实现者为 Codex `gpt-6.3-astra` medium。
- 候选：`t3/quota-stability-design`，HEAD `6c3ad7488f84a84a06cc5c19849bd46997056274`；候选指纹 `ad0a070e84963d3faeefa2406625a02559e203e4`，开始与结束一致。
- 未覆盖：`MenuBarViewModelTests`、原生验收、全仓、race。

### 此前发现的关闭判断

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| `QS-T1-R4-F1` | 关闭 | 密钥分三态，已证更换时直接、匿名、旧版窗整端撤回，缺钥保数去名。 |
| `QS-T1-R4-F2` | 关闭 | 续期机制已删；15 改 5 分钟后数字与原读时不变，复核只恢复合格署名。 |

### 新发现

- `QS-T1-R5-F1` · P2 · `internal/backup/backup.go` 的本机额度表清单未含 `quota_display_state`，便携归档与恢复目标保留密钥标识、账号比较摘要与读取时间。Claude 换号或退出后备份即触发。违反 cli-design 额度状态只留本机的条文与架构「不对外传」。
- `QS-T1-R5-F2` · P3 · `internal/quota/identity_reconfirmation.go`、`internal/quota/retention.go`。序号为 0 的 Codex 旧行在证实换号后否决值仍为 0，旧数继续无署名显示。限核心库 35 及更早直接升级、期间换号且首轮未读到新额度。
- `QS-T1-R5-F3` · P3 · `internal/desktop/subscription.go`。Antigravity 明确为非个人路线而失效尚未写入时，投影仍输出旧窗，HEAD 为零窗。现有界面因 `quota_context` 不显示，后续新界面会受影响。
- `QS-T1-R5-F4` · P3 · 缺钥去名、路线读不出去名、Codex 退出后同号重登不恢复、错过整轮后改间隔四处无测试保护，对应变异存活。

### 观察

- 任务 2 接入逐窗证据前，Claude 失败后的成功读取不能解除「更新失败」，任务 1 不得单独合入；列为任务 2 的关闭条件。
- 任务 1 的迁移选择器在 backup 与 cmd 两包命中零个用例。
- Codex 读数缺单调时钟戳，系统时间回拨越过重置点时会暂时恢复本期显示。

### 命令与结果

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| quota | 422 | 1 | 3 |
| desktop | 137 | 0 | 2 |
| store | 244 | 0 | 3 |
| backup | 48 | 0 | 0 |
| scanruntime | 134 | 2 | 1 |
| cmd/agentdeck | 640 | 5 | 5 |
| Swift 定向 | 77 | 0 | 0 |

scanruntime 2 项与 cmd 4 项为基线已知失败。quota 的 `TestAntigravityExecutorUsesVersionedShapesAndSanitizedProcess` 与 cmd 的 `TestDesktopQuotaRefreshClaudeFixtureExecutable` 为负载下固定时限失败，HEAD 同样复现，负载下降后候选与 HEAD 均通过。vet、空白检查、`git diff --check` 与两个桌面夹具校验通过。迁移中断后回到 42 且无残留，升级库与新建库结构一致。

### 变异

21 项：击杀 15，存活 5（1 项等价，其余见 `QS-T1-R5-F4`），编译失败 1 项不计。

### 主控处置

四项全部修，改动面都小。F2 的触发条件少见，但修法只是让「已否决到 0」可以表达，随同处理。迁移选择器命中零个用例一项由修复者给出正确选择器，主控更新任务节。系统时间回拨一项需人为改系统时间，不处理。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 6 — 2026-12-23

### 评审信息

- 结论：PASS，综合评分 9/10。Round 5 四项发现全部关闭，无新发现。
- 评审者：独立冷复评，新会话，只读；Claude `claude-opus-5-6` high。实现与修复者为 Codex `gpt-6.3-astra` medium。
- 候选：`t3/quota-stability-design`，HEAD `6c3ad7488f84a84a06cc5c19849bd46997056274`；候选指纹 `e87241c0c394d0b410f60ed3edc5971aea2c08e4`，开始与结束一致。
- 方法：逐项重放 Round 5 场景，核对 `rejected_through_seq` 全部读写点，自写探针并以临时 overlay 做变异；HOME 与状态目录均隔离。
- 未覆盖：Swift 测试、原生验收、race、全仓，以及 `cmd/agentdeck` 选择器以外的用例。

### 此前发现的关闭判断

| 发现 | 判断 | 依据 |
| --- | --- | --- |
| `QS-T1-R5-F1` | 关闭 | 归档与恢复目标除计数表外的额度表均为空，字节无残留，源库不变；对照全部迁移无漏列的表、列或设置键。 |
| `QS-T1-R5-F2` | 关闭 | 序号 0 旧行在换号后立即撤下，同轮额度失败时也是；`-1` 在比较、推进、旧写者入口、迁移与备份中处理一致，不进入线格式。 |
| `QS-T1-R5-F3` | 关闭 | 三种非个人配置均暂停且不带出旧窗，切回后输出与暂停前一致；路线未知仍保数去名；换钥撤回优先于暂停。 |
| `QS-T1-R5-F4` | 关闭 | 四处断言有效，对应变异均被击杀。 |

### 回归

换钥撤回、15 改 5 分钟、D 与 D+E 边界、Codex 同轮矛盾及公开 CLI 输出未见改变。

### 观察

- 两处正确行为缺仓库内断言：已记 `-1` 后再次换号须推进否决序号；暂停期间换钥须报换钥。临时探针证明现行代码正确。主控处置：在任务 2 中补这两条断言，载体为任务 2 的 Beads 评论。
- `cli-design.md` 关于转到非个人路线时 `applicable: true` 的文字需与桌面新输出同步，连同额度表清理清单补 `quota_display_state`，归入本专题发版前的规格同步。
- 任务 1 仍不得单独合入，沿用任务 2 的关闭条件。

### 命令与结果

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| quota 整包 | 418 | 6 | 3 |
| desktop 整包 | 138 | 0 | 2 |
| backup 整包 | 48 | 0 | 0 |
| store 整包 | 244 | 0 | 3 |
| cmd/agentdeck 选择器与额度用例 | 85 | 1 | 1 |

quota 的 6 项为高负载下的探测超时：5 项 `TestProbeClaudeProse*` 与 `TestProbeCodexFindsStandaloneInstallUnderRestrictedPATH`。候选单独复跑 6/6 通过，HEAD 同法复跑有 4 项以同样时限失败。cmd 的 1 项为已知的 `TestDesktopQuotaRefreshClaudeFixtureExecutable`，单独复跑候选与 HEAD 均通过。vet、空白检查、`git diff --check` 与两个桌面夹具校验通过。迁移选择器在 store、backup、cmd 分别命中 16、2、2 个用例，全部通过。

### 变异

18 项：击杀 14，存活 4，无编译失败。作者的 7 项全部击杀。存活项为旧写者围栏只认正数、`-1` 后不再推进、写入新额度后丢失 `-1`、暂停盖过换钥撤回；四项均被临时探针击杀，其中第一项的入口无生产调用方，第三项显示等价。

Verdict: PASS
Completion gate: VERIFIED
