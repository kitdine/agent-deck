---
status: active
topic: claude-local-quota
subject: claude-local-windows
---

# 本地窗口、归属与捕获证据评审记录

## Round 1 — 2026-11-28

### 📋 本地窗口候选评审

📊 总分 7/10

✅ Verdict: FAIL

- **Author**：OpenCode `openai/gpt-6.2-sol` xhigh（OpenAI-Plus 账号），请求号 `v080-claude-local-quota-t3-windows-e11-a1`；Decisions 定档 T4。
- **Reviewer**：Claude Opus 5.5，effort high，冷上下文只读子代理，请求号 `v080-claude-local-quota-t3-review-e11-a1`；与作者为不同 harness。
- **Reviewed state**：`feature/claude-local-quota` 的 `50903c67` 上的未提交候选，18 个修改文件加 3 个新文件；候选摘要前缀 `a007169ba0ecbb26`。
- **Method**：按任务 3 的边界与架构 A4、A5、A6、A7、A9 逐项核对窗口键与修剪、本地提交的两种模式与周期序号、归属计算、失效投影与捕获证据；沿刷新周期推演被动提交与现行到期判断的交互；定向运行 quota、desktop 与 CLI 的相关测试。

#### 🔴 必须修复

- **CLQ-T3-R1-F1（P2）**：`internal/quota/claude_local_commit.go:136` 的 `putClaudeLocalEnvelope` 在冲突更新时无条件把信封的 `observed_at` 写成本次缓存的 `fetchedAtMs`，而 `refresh_schedule.go:278` 每个周期都做被动提交，现行 `scheduler.go:161` 的到期判断又按信封 `observed_at` 加间隔计算。缓存比 `quota.interval` 更旧时，被动提交把 `observed_at` 倒回，下一个 30 秒节拍即判定到期并运行 `/usage`，之后再被倒回，`claude -p /usage` 约每 60 秒运行一次。任务 4 落地前分支一直处于此状态，任务 4 的验收也没有条目防止这种回退。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

- A4：slug 与窗口键、10080 分钟、显示名与 `vendor_order`；同一 `fetchedAtMs` 不改写窗口也不触发重置提示；缓存与文字来源只在条件满足时修剪 `seven_day_model:*`，StatusLine 从不修剪，Codex 不变；`account_evidence` 不看捕获门禁与 `confirmed_generation`，无订阅基线时为 0。
- A5：三项前提、`passive` 与 `usage_success` 的信封语义、行不存在时插入、确认逻辑与 `PublishClaudeCaptureGate`；三个写入方的序号检查改为 `<`，有全局序号检查与跨进程锁保护；`invalidateClaude` 重置三个调度列；桌面投影与提醒共用失败取代判断。
- A6：四项条件与三态 `quota_association`；快照读取对 39 之前的 schema 取 0。
- A9：四种失效原因的无窗口取值；从未观测仍为 `never_probed`；金标中 Claude 已识别身份的 `quota_association` 由 null 变为 `unconfirmed`，依据 A6，只此一处。
- A7：先判 `ProbeEnabled && StatusLineConsent` 再读文件，只解码 `oauthAccount`，只读加载密钥且不创建，在事务内先查订阅基线再比对；D2 不变；捕获与身份失效事务的争用测试真实有效。
- 范围：`claude_local_config.go` 只拆出供捕获复用的打开与未变判断；采样路径归任务 6。

#### 门禁

G6 未执行，由操作者执行。

#### 📝 总结

一项 P2 使 `/usage` 的调用频率失控，须修复。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T3-R1-F1 -> repaired in candidate: 主控修复。`putClaudeLocalEnvelope` 先读出已存的 `observed_at` 并按 `timeLayout` 解析，已存时刻晚于本次时刻时保持 `source` 与 `observed_at` 不变，只更新 `applicable` 与 `cycle_seq`；否则照旧插入或更新。新增 `TestClaudeLocalPassiveCommitDoesNotRewindUsageSchedule`：缓存早于间隔 2 小时、间隔 15 分钟，第一个后台周期运行 `/usage`，之后相隔 30 秒的两个周期不得再调用，`observed_at` 不得倒退。去掉时刻比较的变异使该测试以 `calls=2` 失败。

## Round 2 — 2026-11-28

### 📋 P2 修复复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，新的冷上下文只读会话，请求号 `v080-claude-local-quota-t3-rereview-e11-a2`；与修复作者（Claude Code 主控）为不同 harness。
- **Reviewed state**：第 1 轮候选加上述修复；`internal`、`cmd` 范围的候选摘要前缀 `6672c835bbf39b4e`。
- **Method**：核对修复与 A5；确认 `usage_success` 在保留 `observed_at` 时仍清空失败列并写入调度值，行不存在、`observed_at` 为空与时刻相等时照旧写入，确认流程不受影响；定向运行 15 个顶层测试。

#### 🔴 必须修复

无开放发现。CLQ-T3-R1-F1 已关闭，没有新发现。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

时刻比较使用解析后的时间，不比较文本；生产路径上 `fetchedAtMs` 必为正，本次时刻不会为零；回归测试经 `Scheduler.RunRefresh` 覆盖真实周期。

#### 验证

| 检查 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh -p 1 ./...`（主控，第 1 轮候选） | 通过 |
| `scripts/run-go-test.sh -race -p 1 -timeout=30m ./internal/quota ./internal/desktop ./internal/store ./cmd/agentdeck`（主控，第 1 轮候选） | 通过 |
| `go vet -mod=vendor ./...`（主控，第 1 轮候选） | 通过 |
| `scripts/run-go-test.sh -p 1 ./internal/quota ./internal/desktop`、`-run 'Quota\|Capture\|Subscription' ./cmd/agentdeck`、`-race -p 1 ./internal/quota` 与三包 vet（主控，最终候选 `6672c835`） | 通过 |
| 作者定向、竞争与三处变异（同周期写入、被动保留失败列、捕获比对） | 通过，变异各得 `--- FAIL` |

修复只改动 `internal/quota` 内的一个函数并新增一个测试，全量结果沿用第 1 轮候选，受影响的包在最终候选上重跑。工具链：Go 1.27.4 darwin/amd64。

#### 📝 总结

任务 3 通过，满足 L3 验收。

完成门禁：NOT_VERIFIED

提交后在提交状态上补记证据并查询门禁。

## Round 3 — 2026-11-29

### 📋 代码复评

📊 总分 8/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，`reasoningEffort` medium，冷上下文只读，请求号 `v080-claude-local-quota-percent-rereview-e11-a2`。作者为 Claude Code 主控。此前 OpenCode 的同一复评因额度用尽没有给出结论，其两条线索已在本轮候选中修复。
- **Reviewed state**：`dd66413e` 之上的增量，补丁 sha256 `f5574b5ae9f2a10ad305b4a40676878c0efba466497bf11cc2e15fd050dc0e5b`。
- **触发原因**：主控读取真实文件发现 `limits[]` 各项的百分比字段是 `percent`，已提交代码按 `utilization` 读取，按模型窗口从未从文件读出；用户同日决定读不到重置次数时不显示该行。
- **Method**：核对 10 个文件与补丁逐字节一致；隔离副本中 35 项定向测试；合成探针覆盖按模型窗口、告警、缺失与越界值、`null` scope、重复 slug 与重置时间；四处变异各得行为断言失败。

#### 🔴 必须修复

- **CLQ-PCT-R2-F1（P3）**：`limits[]` 或共享窗口出现超出 float64 范围的合法 JSON 数字（如 `1e309`）时，整份缓存作废，正常的 5 小时窗口一并消失；其他越界值只跳过该窗口。

#### 🟡 建议改进

无。

#### 📝 总结

解码与窗口映射需处理数值溢出。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-PCT-R2-F1 -> repaired in candidate: 新增 `claudePercent`，范围错误保留为无穷大并由窗口范围检查跳过，回归测试在去掉该处理后失败。

## Round 4 — 2026-11-29

### 📋 代码复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，`reasoningEffort` medium，新的冷上下文会话，只读，请求号 `v080-claude-local-quota-percent-rereview-e11-a3`。
- **Reviewed state**：`dd66413e` 之上的增量，补丁 sha256 `1ce7fb0eb280524457423f243d51249937ec69e4074d5cf704060741a3bc66a5`；`internal/quota/claude_local_config.go` blob `89ddc64ba73405e9b44dbfd1aa3475deabb6f2d6`、`internal/quota/claude_local_commit.go` blob `ccadb0d5e870e9296f7e98353138efb76ece37d8`、`cmd/agentdeck/quota.go` blob `82497068a11a3f10583dda7526e1084b7cd0459c`。
- **Method**：补丁与工作树逐字节核对；51 个用例覆盖三个字段位置；三个 SQLite 用例核对修剪与存储；隔离副本执行 `scripts/run-go-test.sh ./...`，29 个包通过，CLI 包首轮三项失败源于副本缺少未提交的 CLI 文档与两个文本标本、以及副本额外设置的 `XDG_CONFIG_HOME`，补齐后定向复跑通过。

#### 🔴 必须修复

无开放发现。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

数值溢出只跳过对应窗口；字符串、布尔、对象与数组仍使缓存作废而身份可用；存储与 CLI JSON 没有非有限值；两端都读不到次数时文本不输出重置次数行，JSON 不变。

#### 📝 总结

增量通过。真实文件（2026-11-29，主控只读核对）三个窗口都能读出。

完成门禁：NOT_VERIFIED

提交后在提交状态上补记证据并查询门禁。

## 2026-12-02 操作者实测

- G6 通过。同一账号下，本地文件与只读 `/usage` 的非零 Fable 窗口名称、百分比和重置分钟一致。
