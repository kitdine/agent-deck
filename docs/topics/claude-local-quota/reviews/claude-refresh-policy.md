---
status: active
topic: claude-local-quota
subject: claude-refresh-policy
---

# 刷新策略评审记录

## Round 1 — 2026-11-28

### 📋 刷新策略候选评审

📊 总分 5/10

✅ Verdict: FAIL

- **Author**：OpenCode `openai/gpt-6.2-sol` xhigh（OpenAI-Plus 账号），请求号 `v080-claude-local-quota-t4-refresh-e11-a1`；Decisions 定档 T4。
- **Reviewer**：Claude Opus 5.5，effort high，冷上下文只读子代理，请求号 `v080-claude-local-quota-t4-review-e11-a1`；与作者为不同 harness。
- **Reviewed state**：`feature/claude-local-quota` 的 `e06709eb` 上任务 4 的未提交候选（Go 与三个 Swift 刷新文件及其测试）。
- **Method**：按架构 A5、A8、A10 与任务 4 的验收核对；用工作树外 overlay 按 30 秒节拍模拟 `/usage` 次数；用 scratch 微基准测量监听回调的单事件开销。

#### 🔴 必须修复

- **CLQ-T4-R1-F1（P1）**：`internal/quota/claude_schedule.go:62` 的缓存缺失、作废与年龄三种到期条件不看上次尝试，缓存不前进时 `/usage` 每个节拍运行一次（30 分钟间隔下 20 个节拍运行 20 次）。架构 A8 与需求第 3 条的文字本身没有这条限速。作者把第 3 任务的回归测试改名并改为预期再运行一次，且未在报告中说明。
- **CLQ-T4-R1-F2（P2）**：一条无法匹配的 `Current week (<model>)` 行使整次解析失败，连共享的两个窗口一并丢弃，并使降级路径与 v0.7.5 不同。
- **CLQ-T4-R1-F3（P2）**：文件监听递归覆盖主目录，在主线程对每个事件做文件系统查询（约 44 µs 一个），且不受额度读取开关约束。

#### 🟡 建议改进

- **CLQ-T4-R1-F4（P3）**：监听测试依赖真实时间；缺少排队中的定时刷新被手动升级、`stopAppWork` 取消排队操作的用例。

#### 🟢 已满足的部分

`--local-only`、降级路径、预算推导、协调器复用规则与加倍逻辑核对无误；任务 4 没有越出边界。

#### 📝 总结

调用风暴须修复，契约缺口由主控补上。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T4-R1-F1 -> repaired in candidate: 到期条件增加「距上次尝试不少于有效间隔」，主控在架构 A8 与需求第 3 条补上该限速；恢复 `TestClaudeLocalPassiveCommitDoesNotRewindUsageSchedule` 与其编号，覆盖延伸到整个间隔，并新增缓存缺失、失败退避、换号与重置补探的多节拍测试。
- CLQ-T4-R1-F2 -> repaired in candidate: 无法匹配的模型行跳过，保留前两行，能得出窗口键时不修剪。
- CLQ-T4-R1-F3 -> repaired in candidate: 精确文件模式只做字符串比较，启动时解析一次真实路径，监听随 `quotaProbeEnabled` 启停。
- CLQ-T4-R1-F4 -> repaired in candidate: 防抖用注入时钟，补两项协调器用例。

## Round 2 — 2026-11-28

### 📋 修复复评

📊 总分 6/10

✅ Verdict: FAIL

- **Reviewer**：Claude Opus 5.5，effort high，新的冷上下文只读子代理，请求号 `v080-claude-local-quota-t4-rereview-e11-a2`。
- **Method**：对第 1 轮各项做多节拍对抗模拟（每个节拍重新打开核心库）、六个 overlay 变异，并核对恢复的回归测试未被弱化。

#### 🔴 必须修复

- **CLQ-T4-R2-F1（P2）**：过期窗口得不到更新时，重置补探每 2 分钟运行一次且没有上限（6 小时 176 次）；契约文字没有上限。
- **CLQ-T4-R2-F2（P2）**：`resets_at` 用严格相等比较，来源精度差与秒级漂移被当作变化，空闲加倍失效（4 小时 43 次，应为 9 次）。

#### 🟡 建议改进

- **CLQ-T4-R2-F3（P3）**：没有冒号的模型行得不出窗口键，仍被修剪。
- **CLQ-T4-R2-F4（P3）**：运行前读取失败时，旧缓存被误判为已前进，丢弃新的文字结果。
- **CLQ-T4-R2-F5（P3）**：时钟回拨后，后台 `/usage` 被压制到原来的未来时刻。

#### 🟢 已满足的部分

第 1 轮四项全部关闭；恢复的测试断言未弱化，变异均被击杀。`EmbeddedHelperRunnerTests.testFoundationProcessStreamsPastLegacyTotalCaptureLimit` 的超时与任务 4 的改动无关。

#### 📝 总结

两项 P2 使空闲降频失效，须先修订契约。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T4-R2-F1 -> repaired in candidate: 补探限于晚于上次尝试的重置，或刚过不超过 15 分钟的重置（复用 `alertInstanceTolerance`）；契约补上上限。
- CLQ-T4-R2-F2 -> repaired in candidate: 相差不超过 15 分钟的 `resets_at` 视为同一次重置。
- CLQ-T4-R2-F3 -> repaired in candidate: 取模型名不依赖冒号，保留嵌套括号。
- CLQ-T4-R2-F4 -> repaired in candidate: 没有可用的运行前读取时，`fetchedAtMs` 不得早于本次尝试开始。
- CLQ-T4-R2-F5 -> repaired in candidate: 时间差为负视为满足，退避仍然适用。

## Round 3 — 2026-11-28

### 📋 修复复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文只读会话，请求号 `v080-claude-local-quota-t4-rereview-e11-a3`；与代码作者（OpenCode）和契约文档作者（Claude Code）都是不同 harness。契约文档同批复评，结论记入各自的记录。
- **Reviewed state**：第 2 轮修复后的候选，`internal` 与 `cmd` 范围的候选摘要前缀 `985d13f05fa1f325`。
- **Method**：逐项核对五项发现；用工作树外 overlay 运行七个多节拍场景（睡眠后跨重置、从未尝试且窗口早已过期、窗口移除再加回、StatusLine 新于缓存、时钟回拨等）；核对两处被修改的已有测试预期。

#### 🔴 必须修复

无开放发现。CLQ-T4-R2-F1 至 F5 均已关闭，没有新发现。

#### 🟡 建议改进

无。评审方记录三条不编号的观察：空闲时已加倍的间隔在调低 `quota.interval` 后保留到下次变化；成对比较的 15 分钟容差不识别人为的连续小步漂移；没有运行前读取时，同一毫秒的 `fetchedAtMs` 会回退到文字结果，子进程耗时使其在实际运行中不可达。

#### 🟢 已满足的部分

两处测试预期的修改与契约一致，不是弱化；较早的保证仍成立。

#### 验证

| 检查 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh -p 1 ./...`（主控，候选 `985d13f0`） | 通过 |
| `scripts/run-go-test.sh -race -p 1 -timeout=30m ./internal/quota ./internal/desktop ./internal/store ./cmd/agentdeck`（主控，候选 `985d13f0`） | 三个包通过；`cmd/agentdeck` 只有 `TestSnapshotPerformanceFailuresAreBoundedAndReportable` 失败，它有固定 5 秒测量时限，当时系统负载约 19 且任务 7 的构建在运行；同一命令单独重跑该测试三次全部通过，任务 4 没有改动该测试文件。整包在安静机器上的竞争测试没有重跑 |
| `go vet -mod=vendor ./...`（主控，候选 `985d13f0`） | 通过，无输出 |
| 作者 `-race` 定向、`internal/quota` 全量、双架构构建、`make check-desktop-refresh-integration` | 通过 |
| `scripts/test-macos-app.sh` 全套（任务 7 作者在合并工作区运行，日志 19:11 结束，晚于任务 4 的四个 Swift 文件最后修改的 17:24；主控核对了日志与退出结果） | 通过，`TEST SUCCEEDED`，0 失败，包括此前超时的 `testFoundationProcessStreamsPastLegacyTotalCaptureLimit` |

本轮未执行 G7。

#### 📝 总结

任务 4 通过，满足任务 4 的 L3 验收。

完成门禁：NOT_VERIFIED

提交后在提交状态上补记证据并查询门禁。

## 2026-12-02 操作者实测

- G7 通过。Intel Mac 上一次获授权的只读 `/usage` 成功，耗时 7.698 秒，低于 25 秒超时。按架构 A8，以实测值计算这一阶段并保留其他阶段的最坏耗时，准备、Claude 串行路径和报告合计约 26.3 秒，满足 Go 50 秒和 Swift 55 秒的总预算。
