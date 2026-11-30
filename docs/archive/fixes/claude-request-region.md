---
status: historical
created: 2026-11-30
retired: 2026-11-30
---

# 缺陷：Claude 请求地区未读取，当前主力模型缺价卡，API 等价金额全部不可用

Beads：`ad-bug-claude-api-cost-unavailable`。v0.8.0-rc.1 预检前的隔离真实状态复验发现。

## 现象

在真实状态的只读快照副本上完成升级后，`usage summary`、`usage stats` 与全部会话的 `api_equivalent` 都是 `unavailable`，`known_amount` 也为空。最近 7 天的 Claude 用量：`claude-sonnet-5-5` 报 `pricing_selector_unverified`，`claude-opus-5-5` 与 `claude-fable-5-2` 报 `model_unresolved`。

## 根因

1. 公开 API 价卡按地区限定（`us` 另有 1.1 倍价）。Claude 会话每条回复的 `usage.inference_geo` 都写了地区（抽样 12450 条全部为 `global`），但 `claudeRequestFacts` 没有读取，地区始终未知，任何规则都只能算「待证」。
2. 内置规则没有 `claude-opus-5-5` 与 `claude-fable-5-2`。需求要求发布验收逐项核对价卡与历史数据覆盖，此前只用契约样本验收。

## 修复边界

1. `inference_geo` 为 `global` 或 `us` 时写入请求事实的地区；空值、`not_available`、缺失与其他值不推断地区。`us` 没有对应规则，仍不可用。
2. 新增两条官方价卡（美元/百万 token，2026-11-30 核对 [价格页](https://platform.claude.com/docs/en/about-claude/pricing)）：

   | 模型 | 输入 | 缓存读 | 写 5m | 写 1h | 输出 | 起始 |
   | --- | ---: | ---: | ---: | ---: | ---: | --- |
   | `claude-opus-5-5` | 4 | 0.20 | 5 | 8 | 20 | 2026-09-22（[发布公告](https://www.anthropic.com/news/claude-opus-5-5)） |
   | `claude-fable-5-2` | 8 | 0.20 | 10 | 16 | 40 | 2026-11-09（[发布说明](https://platform.claude.com/docs/en/release-notes/overview#november-9-2026)） |

   价格页说明 4.6 及以后的模型（Haiku 5.5 除外）1M 窗口按标准价，没有长上下文加价。Fast 价不在本次范围。
3. 价卡由 `make prices-regen` 以原固定 LiteLLM 提交重新生成，`make check-prices-reproducible` 一致。
4. 用量 Parser 9 未发布，升级时的事实回填会带上地区，不再升版本。已经由开发构建写成 9 的库不回填。
5. 不改 Codex 的计价口径：其会话没有服务档、地区与端点，仍按已批准的口径处理。

## 验证

- `TestRequestFactsPriceClaudeFromTheReportedRegion`：扫描带 `inference_geo` 的会话，四个模型得到完整金额；上线前、`us`、空值、`not_available` 与缺失都不可用，并核对存下的地区。不读 `global`、丢弃 `us`、把任意值当 `global` 三项变异被击杀。
- `TestBundledPriceRulesPreserveHistoricalCoverage` 核对两条新价卡的起始日与全部费率。改起始日（两条各一次）与改 5 分钟写价，三项变异被击杀。
- `price list` 的命令契约快照多出一种条目形状（没有长短档、没有截止日），字段都是已有的。
- 全量 `go test -p 1 ./...` 只有上述契约快照失败，更新后 `cmd/agentdeck`、`internal/usage`、`internal/backup`、`internal/desktop`、`internal/quota` 与 `tools/genprices` 通过；`go vet ./...` 通过。
- 隔离真实状态复验（含扫描预算修复，5064 个来源的全新只读快照）：升级后重复扫描零变化，留存事件数值变化 0，消失的 484 个键仍是由恢复的 JSONL 接管的 OTel 事件。最近 7 天 Claude 的 `claude-opus-5-5`、`claude-fable-5-2`、`claude-sonnet-5-5`、`claude-haiku-5-5` 全部为 `complete`，已知小计 1324.972086690 美元，与同范围旧目录合计相等；30 天为 2726.837157640 美元，同样相等。全部历史显示已知小计。其余 Claude 模型是经网关使用的 `gpt-6-luna`、`gemini-*`，Codex 仍不可用。

## Review — Round 1 — 2026-11-30

### 📋 Claude 地区与价卡评审

📊 总分 9.3/10

✅ Verdict: PASS

- **Reviewer**：Codex `gpt-6.2-sol`（`medium`），冷上下文只读，请求 `v080-fix-claude-region-review-r1`。作者为 Claude Code 主控。
- **Reviewed state**：`f89bd7da6b9d7db2a65d30d88d6d5984478c3152` 加全部未提交差异。
- **Method**：静态评审、公开官方页面核价、定向测试与私有副本变异。未跑全量与真实快照。

#### 🔴 必须修复

无。

#### 🟡 建议改进

- REGION-R1-F1（P3）：价卡测试会放过错一天的起始日与错误的 5 分钟写价。已改为核对起始日与全部费率，对应变异被击杀。
- REGION-R1-F2（P3）：地区测试会放过丢弃 `us`。已核对存下的地区，对应变异被击杀。

两项改动由 PR 上的 GitHub Codex 评审确认。

完成门禁：NOT_VERIFIED

## Review — Round 2 — 2026-11-30

### 📋 PR #96 的终轮复评

📊 总分 9.5/10

✅ Verdict: PASS

- **Reviewer**：GitHub Codex（`chatgpt-codex-connector`），在 PR #96 上评审。
- **Reviewed state**：`0ec1e04f5c915730837fcbab727e99e50088e944`，没有发现主要问题。
- **Method**：对 PR 差异的静态评审，不执行测试。

#### 🔴 必须修复

无。REGION-R1-F1、REGION-R1-F2 在该提交中关闭。

#### 🟡 建议改进

无。

#### 📝 总结

PR 的 9 项 CI 检查在该提交上全部通过。合并提交 `fce1f5205551ff64ba13e67cc4f7985496720ca3`，tree `1e05055a264493bd9149878d4ab55d1f544efa75`，等于 `0ec1e04f` 的 tree。

完成门禁：VERIFIED（`fix:claude-request-region`，3/3）
