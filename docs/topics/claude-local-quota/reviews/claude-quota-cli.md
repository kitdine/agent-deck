---
status: active
topic: claude-local-quota
subject: claude-quota-cli
---

# CLI 内存投影评审记录

## Round 1 — 2026-11-28

### 📋 CLI 投影候选评审

📊 总分 6/10

✅ Verdict: FAIL

- **Author**：OpenCode `openai/gpt-6.2-sol` medium（OpenAI-Plus 账号），请求号 `v080-claude-local-quota-t5-cli-e11-a1`；Decisions 定档 T2。
- **Reviewer**：Claude Opus 5.5，effort high，冷上下文只读子代理，请求号 `v080-claude-local-quota-t5-review-e11-a1`；与作者为不同 harness。
- **Reviewed state**：`f852e479` 上任务 5 的未提交候选。
- **Method**：按 A9 与 CLI UX 第 4 节六条规则核对；用工作树外 overlay 复现规则合并、失效投影与缺失身份的场景；11 项变异。

#### 🔴 必须修复

- **CLQ-T5-R1-F1（P2）**：规则 6 合并不按缓存 `limits[]` 修剪已下架的按模型窗口，CLI 与刷新一次后的结果矛盾。
- **CLQ-T5-R1-F2（P2）**：`oauthAccount` 缺邮箱或组织、比较值无法派生时，被当成已识别并隐藏全部已存状态。

#### 🟡 建议改进

- **CLQ-T5-R1-F3（P3）**：同账号且已确认时仍输出旧的 `quota_context`。
- **CLQ-T5-R1-F4（P3）**：规则 4 在缓存作废时把已存失败改写为 `never_probed`。
- **CLQ-T5-R1-F5（P3）**：四个关键分支的变异存活。

#### 🟢 已满足的部分

门禁先于读文件、只读打开核心库、不创建密钥、不运行 `claude`；四段标本逐字一致；共用代码的重构在桌面与捕获路径上行为不变。

#### 📝 总结

两项 P2 须修复。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T5-R1-F1 -> repaired in candidate: 规则 6 按 A4 在内存修剪。
- CLQ-T5-R1-F2 -> repaired in candidate: 比较值无法派生时按规则 3。
- CLQ-T5-R1-F3 -> repaired in candidate: 按 A5 第 4 步清除；失效而文件已识别另一账号按规则 5。
- CLQ-T5-R1-F4 -> repaired in candidate: 规则 4 保留失败信封。
- CLQ-T5-R1-F5 -> repaired in candidate: 补断言。

## Round 2 — 2026-11-28

### 📋 修复复评

📊 总分 7/10

✅ Verdict: FAIL

- **Reviewer**：Claude Opus 5.5，effort high，新的冷上下文只读子代理，请求号 `v080-claude-local-quota-t5-rereview-e11-a2`。派发前没有等待 Decisions 的结果（它选 Codex）；主控没有撤回重派。
- **Method**：200 个随机种子，比对 CLI 投影与 `quota-refresh --local-only` 之后的持久化投影；26 项变异。

#### 🔴 必须修复

无 P1 或 P2。

#### 🟡 建议改进

- **CLQ-T5-R2-F1（P3）**：`vendor_order` 相同时，窗口顺序与 `tightest` 和刷新不一致。
- **CLQ-T5-R2-F2（P3）**：已退出且没有密钥时，同时输出新身份与旧失效。
- **CLQ-T5-R2-F3（P3）**：四项有行为差异的变异存活。

#### 🟢 已满足的部分

F2、F4 与指名的断言关闭；忽略窗口顺序后 200 个种子全部一致。

#### 📝 总结

剩余均为 P3；评审方另指出规则 4 与 A5、规则 5 的契约冲突，由主控裁定。

完成门禁：NOT_VERIFIED

#### 处置

- CLQ-T5-R2-F1 -> repaired in candidate: 投影与 `Windows()` 按 `(vendor_order, window_key)` 排序。
- CLQ-T5-R2-F2 -> repaired in candidate: 失效判断不再依赖密钥是否存在。
- CLQ-T5-R2-F3 -> repaired in candidate: 补四类断言；契约冲突在 `ux/cli.md` 第 4 节与架构 A9 中裁定。修复由 Codex `gpt-6.2-sol` medium 接手，因为原作者 OpenCode 撞到用量上限且未留下改动。

## Round 3 — 2026-11-28

### 📋 修复复评

📊 总分 9/10

✅ Verdict: PASS

- **Reviewer**：Claude Opus 5.5，effort high，新的冷上下文只读子代理，请求号 `v080-claude-local-quota-t5-rereview-e11-a3`；与 OpenCode、Codex 两位作者都是不同 harness。
- **Reviewed state**：九个对象文件在评审前后 sha256 一致，HEAD `f852e479`。
- **Method**：240 个种子的差分、35 个可编译变异（33 击杀、2 等价）、定向与包测试。

#### 🔴 必须修复

无开放发现。R2-F1、F2、F3 与规则 4 的失败取代均已关闭，没有新发现。

#### 🟡 建议改进

无。评审方建议补上「且无法确认为同一账号」的措辞，主控已补入 `ux/cli.md` 与架构 A9。

#### 🟢 已满足的部分

差分 240/240 一致；修改的一条已有测试预期符合契约；`ORDER BY` 的改动不影响其他调用方；桌面投影不变。

#### 验证

| 检查 | 结果 |
| --- | --- |
| 评审方：定向测试 48 项、`./internal/desktop ./internal/quota` 包测试、三个包 `go vet` | 通过 |
| 作者：定向、构建、九项变异 | 通过，变异各得 `--- FAIL` |
| 主控：`scripts/run-go-test.sh -p 1 ./...` 与 `go vet -mod=vendor ./...`，与任务 6 的候选合并运行（合并候选摘要前缀 `b6a503da7344193f`） | 通过，0 失败，运行期间内容未变 |
| 主控：竞争测试 | 未单独运行，任务 5 没有新增并发写入；专题收尾在安静机器上重跑 `cmd/agentdeck` 整包 |

Codex 作者交代开始时搜索过真实 `~/.codex` 下的记忆索引，未命中；主控没有独立核实。

#### 📝 总结

任务 5 通过。

完成门禁：NOT_VERIFIED

提交后在提交状态上补记证据并查询门禁。

## Round 4 — 2026-11-29

### 📋 代码复评

📊 总分 8/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`，`reasoningEffort` medium，冷上下文只读，请求号 `v080-claude-local-quota-percent-rereview-e11-a2`。作者为 Claude Code 主控。此前 OpenCode 的同一复评因额度用尽没有给出结论，其两条线索已在本轮候选中修复。
- **Reviewed state**：`dd66413e` 之上的增量，补丁 sha256 `f5574b5ae9f2a10ad305b4a40676878c0efba466497bf11cc2e15fd050dc0e5b`。
- **触发原因**：主控读取真实文件发现 `limits[]` 各项的百分比字段是 `percent`，已提交代码按 `utilization` 读取，按模型窗口从未从文件读出；用户同日决定读不到重置次数时不显示该行。
- **Method**：核对 10 个文件与补丁逐字节一致；隔离副本中 35 项定向测试；合成探针覆盖按模型窗口、告警、缺失与越界值、`null` scope、重复 slug 与重置时间；四处变异各得行为断言失败。

#### 🔴 必须修复

本锚点无开放发现（同批的 CLQ-PCT-R2-F1 属于 `claude-local-identity` 与 `claude-local-windows`）。

#### 🟡 建议改进

无。

#### 📝 总结

CLI 文案通过；同批两个锚点未通过，增量整体须再评。

完成门禁：NOT_VERIFIED

#### 处置

- 无本锚点发现；CLI 代码未再改动。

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
