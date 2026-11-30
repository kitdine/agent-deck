---
status: active
topic: claude-local-quota
subject: claude-local-identity
---

# 本地身份与套餐评审记录

## Round 1 — 2026-11-28

### 📋 本地身份候选评审

📊 总分 8/10

✅ Verdict: PASS

- **Author**：OpenCode `openai/gpt-6.2-sol` xhigh（OpenAI-Plus 账号），请求号 `v080-claude-local-quota-t2-identity-e11-a1`；Decisions 定档 T4。
- **Reviewer**：Claude Opus 5.5，effort high，冷上下文只读子代理，请求号 `v080-claude-local-quota-t2-review-e11-a1`；与作者为不同 harness。
- **Reviewed state**：`feature/claude-local-quota` 的 `723343f9` 上的未提交候选，11 个修改文件加 6 个新文件；候选摘要前缀 `9a3e5b6c35e5c05f`。
- **Method**：按任务 2 的边界与架构 A1、A2、A3、A10 核对读取、身份、套餐、降级与隐私；判断作者把本地身份的观测时间改为读取时刻是否符合 A2 与现有不变量；判断清单外的两处接线与未接线的调用方；定向运行读取、身份、桌面身份投影与隐私测试。

#### 🔴 必须修复

无。

#### 🟡 建议改进

- **CLQ-T2-R1-F1（P3）**：`internal/quota/claude_local_config.go:152` 把 `cachedUsageUtilization` 内已知字段的类型不符（例如 `utilization` 为 `13.5`、`fetchedAtMs` 为小数）升级为整份文件不可用，连 `oauthAccount` 也不能用于身份，与 A1 的封闭结构失败清单以及「缓存作废时 `oauthAccount` 仍可用于身份」不符。失败方向安全，但缓存的数值类型一变就会无谓地退回 `auth status`。

#### 🟢 已满足的部分

- 位置规则、`CLAUDE_CONFIG_DIR` 关闭分支、只读注入的 home、8 MiB 上限、只取两段的流式白名单解码、单窗缺失与结构失败的区分、`(size, mtime)` 跳过解码与强制重读、按 `accountUuid` 作废缓存。
- 比较值沿用 `deriveClaudeComparison`，与 `auth status` 路径逐字节相等，旧基线不触发重新确认；本地观测经现有守卫与 `ApplyClaudeIdentity` 写入，`identity_source` 正确；`auth status` 只作兜底并沿用分类与退避。
- 观测时间改为读取时刻符合 A2 原文；代次与捕获门禁按启动标识与单调时钟，新鲜度按投影时的 now，Codex 与兜底路径行为不变。
- A3 五行投影、安全令牌检查、v2 对象与旧数组的读取；桌面投影按 `identity_source` 选择来源。
- 隐私哨兵覆盖库文件字节、命令输出、日志、错误文本与解密后的可移植备份，且先断言库中确有脱敏身份。
- 清单外的 `desktop.go` 与 `scheduler.go` 只是让生产路径读到本地文件的必要接线；`RefreshQuota` 只有测试调用，采样路径归任务 6，未接线正确。

#### 门禁

G2 未执行，`CLAUDE_CONFIG_DIR` 分支保持关闭；G4 未执行，保留 `auth status` 兜底。两项由操作者执行。评审方另记设计层风险：只在 shell 中设置 `CLAUDE_CONFIG_DIR` 时，由图形界面启动的 helper 读不到该变量，可能读取过期的 `~/.claude.json`，归 G2、G3 跟踪。

#### 📝 总结

候选满足任务 2 的验收，一项 P3 须先修复或建立载体。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T2-R1-F1 -> repaired in candidate: 主控修复。`cachedUsageUtilization` 先整体读为 `json.RawMessage`（语法错误仍使整份文件失败），再在独立解码器上按同一白名单解析；形状、类型或重复键错误只作废缓存，`oauthAccount` 照常可用。`known-wrong-type` 改为断言账号可用、无缓存，新增小数用量、小数时间戳、用量非对象、缓存非对象、缓存内重复键与缓存语法错误六个用例；把闭包改回返回解析错误的变异得到 `--- FAIL`。

## Round 2 — 2026-11-28

### 📋 P3 修复复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Claude Opus 5.5，effort high，新的冷上下文只读子代理，请求号 `v080-claude-local-quota-t2-rereview-e11-a2`。
- **Reviewed state**：第 1 轮候选加上述修复；候选摘要前缀 `295b634e70bdea7e`。
- **Method**：核对修复与 A1 其余规则；推演去掉 `err == nil` 与改回返回错误两种变异，确认都会被现有测试抓到；判断缓存子树整体缓冲是否与 A1 或隐私边界冲突；用 scratchpad 程序确认在流中读取 `RawMessage` 后可以继续读取后续键。

#### 🔴 必须修复

无开放发现。CLQ-T2-R1-F1 已关闭，没有新发现。

#### 🟡 建议改进

无。评审方记录两条不编号的观察：缺 `oauthAccount` 时缓存形状正确与否得到的结果分别为「可用但无账号」与「不可用」，现有调用方对两者处理相同；没有「缓存段之后还有其他顶层键」的用例，评审方已确认该情形可正常解析。

#### 🟢 已满足的部分

语法错误、两段都缺、`accountUuid` 有效性与未知键跳过的规则不变；解析到一半的结果不会泄漏；缓冲的字节只在闭包内存在，受 8 MiB 上限约束，不进入缓存、日志或磁盘。

#### 验证

| 检查 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh -p 1 ./...`（主控，第 1 轮候选） | 通过 |
| `scripts/run-go-test.sh -race -p 1 -timeout=20m ./internal/quota ./internal/desktop ./internal/store`（主控，第 1 轮候选） | 通过 |
| `go vet -mod=vendor ./...`（主控，第 1 轮候选） | 通过 |
| `scripts/run-go-test.sh -p 1 ./internal/quota` 与 `-race -p 1`（主控，最终候选 `295b634e`） | 通过 |
| `go vet -mod=vendor ./internal/quota`（主控，最终候选） | 通过 |
| 作者定向与变异（缓存账号、Max 5x 映射、隐私） | 通过，变异各得 `--- FAIL` |

修复只改动 `internal/quota` 内的一个函数与它的测试，因此全量结果沿用第 1 轮候选，受影响的包在最终候选上重跑。工具链：Go 1.27.4 darwin/amd64。

#### 📝 总结

任务 2 通过，满足 L3 验收。

完成门禁：NOT_VERIFIED

提交后在提交状态上补记证据并查询门禁。

## Round 3 — 2026-11-28

### 📋 P3 修复的跨 harness 复核

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Antigravity Gemini 4 Neon，`thought_level` high，冷上下文只读会话，请求号 `v080-claude-local-quota-t3-rereview-e11-a2`（与任务 3 的修复同批，各自给出结论）。
- **Reviewed state**：已提交的 `50903c67` 中的 `decodeClaudeLocalConfig` 与 `TestClaudeLocalConfigStructureAndCacheAccount`；评审方确认工作区中两者与该提交一致。
- **Method**：第 2 轮复评与修复作者同为 Claude，不满足复评须由不同 harness 进行的要求，因此由不同 harness 补做复核：核对修复与 A1 其余规则、缓冲的边界与生命周期，定向运行相关测试。

#### 🔴 必须修复

无开放发现。CLQ-T2-R1-F1 已关闭，没有新发现。

#### 🟡 建议改进

无。

#### 🟢 已满足的部分

缓存段内的形状、类型与重复键错误只作废缓存；语法错误、末尾多余内容、两段都缺、顶层重复键与 `accountUuid` 有效性的规则不变；缓冲受 8 MiB 上限约束，只在闭包内存在。

#### 📝 总结

任务 2 的 P3 修复经不同 harness 复核通过。

完成门禁：VERIFIED

`claude-local-quota:claude-local-identity` 已在 `50903c67` 的状态上查询为 VERIFIED。

## Round 4 — 2026-11-29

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

## Round 5 — 2026-11-29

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
