---
status: active
created: 2026-11-18
---

# 逐调用价格解析与历史重算

## 2026-11-30 用户决定

当前方案用 models.dev 作为主目录，以官方的已核验历史区间和订阅规则补充。取代原方案中的地区和端点选择器、无历史价即缺价、三类金额并行展示、LiteLLM 与 gap-fill 生成目录，以及 Widget 独立提供商金额。

## 输入与存储

继续使用 `usage_events` 的稳定键、准入计数和去重结果。逐调用旁表 `usage_request_facts` 保存执行档、TTL 和最少的订阅或 Guardian 证据。旧 JSON 可解码地区和端点字段。读路径忽略它们，采集停止写入。Codex 的 `thread_settings_applied` 更新后续调用的执行档，Guardian 从 `session_meta` 的类型化来源标记取得。已知官方路线或直接 ChatGPT 认证可以确认订阅。目录和计价采用既有表和 JSON 结构，核心 schema 保持 39。

Parser 10 在新来源和正常回放时写入新 facts。未变动的 v9 来源保留检查点并按现有 facts 计价，缺执行档按标准价。v9 的 Codex 来源追加时读取该来源既有前缀，使用既有 facts-only 路径匹配事件键、所有者、时间、模型和计数，只回填旁表。压缩 rollout 走既有顺序读取及前缀校验。用户显式 rebuild 时可立即重读所选扫描范围。

## 价卡和规则版本

`price update` 默认获取 models.dev，`--file` 从本地 JSON 或 gzip 重放。目录记录来源 URL、获取时间和原文 SHA-256。解析并验证价格后，单个数据库事务导入全部模型。旧 LiteLLM 和旧内置价格只补当前 models.dev 缺失的模型。显式官方覆盖在生效日期内优先。内置产物携带同样范围的旧价补充。导入事务原子激活快照，首次获取时间保持不变。旧 models.dev 快照留存供追溯。报表使用一个当前快照。

`tools/genprices` 从仓库固定的 gzip 快照和 `price-rules-v2.json` 生成内置目录。生成物带快照时间、原文摘要和本身的版本摘要。使用 `make check-prices-reproducible` 离线比较生成结果。[源码](../../../tools/genprices/main.go)

## 统一解释器

1. 在同一个数据库读取快照内加载目录、历史规则、路由和事件。
2. 按模型名选择原厂记录和执行档，再按阈值整笔换档。确定适用的历史区间可替换其中经确证的费率。
3. 按采集客户端的 token 语义分离普通输入、缓存读取、缓存写入和输出。Anthropic 1h 写入采用对应输入价的 2 倍。[官方定价](https://platform.claude.com/docs/en/about-claude/pricing)
4. 应用免费审批、订阅上下文豁免和订阅速度规则。返回统一金额、覆盖状态、来源和缺项。
5. 用同一结果累加报表、会话、额度样本、桌面及 Widget。缺价调用保留计数，已计价金额继续累计。

## JSON 与原生 wire

`pricing.cost` 含 `currency`、`status`、`amount` 与 `known_amount`。完整时两金额相同。部分时有 `known_amount`。全部缺价时两金额均为 `null`。空事件范围和已定价的零费率返回完整零。 `reasons` 保存枚举，`unpriced_models` 提供有缺项的模型。旧 `api_equivalent` 是同值兼容字段，`provider_estimate` 和 `reference` 在新目录路径保留空值。 `provider_cost` 和 `known_provider_cost` 保留可计费归因和倍率语义。新显示金额在路线确定时乘以该倍率，其余调用仍可按基准价计价。

持久化刷新以目录和规则摘要及派生版本识别变更。快照与 Widget 按相同代次读取。原生交互说明见独立的菜单栏设计。
