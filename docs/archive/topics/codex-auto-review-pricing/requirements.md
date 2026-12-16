---
status: historical
retired: 2026-12-16
created: 2026-12-08
updated: 2026-12-11
---

# Codex Auto-review 计价依据与价目表时效

## 来源与成员

本专题由用户 2026-12-08 安排的 v0.10.0 并行设计产生，包含两个可以分别验收的成员：

| 成员 | Beads | 目标 |
| --- | --- | --- |
| A. 模型身份层与 Auto-review 计价依据 | `ad-codex-auto-review-pricing`（含 2026-12-06 并入的灰度模型计价与展示要求） | 建立通用的模型身份层，区分「有价格」「确证别名」「显示名」「实验 ID」「未知」。只有逐响应事实或有范围的官方身份依据才能让日志标签按另一个模型计价；`codex-auto-review` 目前两者都没有，保持未计价，并在三端说明原因。 |
| B. 价目表时效提示 | `ad-price-catalog-staleness-hint` | 按「最近一次成功的在线确认」判断价目表是否过期，在 `price status`、费用报告和菜单栏健康页给出提示。只读本地记录，不自动联网。 |

**用户决定（2026-12-08）：** 价目表时效「CLI 提示，同时在菜单栏健康页显示一个警告」。这一决定取代上一稿中菜单栏 B0/B1/B2 的待定项，
本稿按 B1 设计。Widget 不显示时效警告；Widget 的计价依据可见性属于成员 A。

**修订记录：** 本稿先后回应 [需求评审](reviews/requirements.md) Round 1 的 CARP-R1-F1 至 F4、Round 2 的 CARP-R2-F1 至 F6
与 Round 3 的 CARP-R3-F1 至 F3（连同仍未关闭的 CARP-R2-F2、CARP-R2-F4），并把三份界面框架评审
（[CLI](reviews/ux-cli.md)、[菜单栏](reviews/ux-menubar.md)、[Widget](reviews/ux-widget.md) 的 Round 1）中涉及需求的规则合入正文。
上一稿提出过一条「2026-04-20 至 2026-04-29 的 `codex-auto-review` 按 `gpt-5.4` 计价」的生产规则，本稿已撤销。
理由见「证据核对」。

**设计基线：** 工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，已对照当前主线
`e36484927f09d91987567da8dd989fb3c533852d` 复核。两者之间与计价有关的差异只有 Antigravity 归到 official 路由，
位置在 `internal/usage/catalog_pricing.go` 的 `evaluateCatalog` 和 `catalogSubscription`，与 Codex guardian
和价目表来源记录无关。

## 现状（已在代码中核对）

- **Guardian 免费规则**（`internal/usage/catalog_pricing.go:383-401`）：同时满足以下条件的调用记为 $0。
  - 客户端是 Codex；
  - 带 `guardian_approval` 活动标记，或模型为 `codex-auto-review`；
  - 渠道不是 `api_key` 或 `third_party`；
  - 调用时刻不早于 `2026-10-06T07:13:00Z`，即 `price-rules-v2.json` 中 `codex.subscription.guardian-free`
    与 `codex.enterprise-usd.guardian-free` 的生效时刻。

  免费结果为 `free_activity`、`quota_eligibility=excluded`、`quota_reason=guardian_free`，计价方案
  `openai.codex.guardian.free.2026-10-06`。Enterprise USD 只在已证实为 metered 时才选用 Enterprise 规则。覆盖测试见
  `internal/usage/catalog_pricing_test.go:737-741`、`internal/usage/price_rules_test.go:315-316`。
  免费判断读取的模型变量在此之前已被 `RequestPricingEvidence.ActualModel` 覆盖（`catalog_pricing.go:367-370`、`383`）。
  Codex 解析器目前不填 `ActualModel`（E8），所以生产中它就是日志标签。
- **未计价路径：** 免费规则不适用时，`codex-auto-review` 查不到目录条目，记为 `model_unresolved`
  （`request_pricing.go:26`、`catalog_pricing.go:403-406`）。
- **已有的逐响应模型入口：** `evaluateCatalog` 优先使用 `RequestPricingEvidence.ActualModel`
  （`catalog_pricing.go:367-370`）。Codex 的解析器目前不会填写它，因为 rollout 中没有服务端回报的模型（E8）。
- **路由证据：**
  - 计费渠道由 `catalogSubscription`（`catalog_pricing.go:538-563`）给出：取 `RequestPricingEvidence.Channel`；
    路由归因为可信第三方时改为 `third_party`；渠道为空时，Codex 且（ChatGPT 登录，或路由归因为 `official` 且质量为 `exact`）
    推定为 `personal_subscription`，否则为 `unknown`。计费、免费政策与额度资格都用这个渠道；其中的推定不是这笔调用的凭据证据
    （R1「可证路由」）。
  - 端点由路由归因（`eventAttribution` 的 `provider` 与 `quality`）给出；`validThirdPartyRoute`（`request_pricing.go:370-372`）
    判定可信第三方。
  - 渠道 `api_key` 只说明凭据类型。路由归因不能证明端点时（例如未归因），渠道仍是 `api_key`，不能据此认定请求发往官方端点（E7）。
- **现有别名机制：** `price-rules-v2.json` 的 `alias_to` 只在找到目录模型之后作为费率别名生效
  （`catalog_pricing.go:441`）。它没有截止时刻，并禁止以公告为依据（`price_rules.go:288-306`）。
- **价目表来源记录：**
  - `price update` 联网下载和 `price update --file` 都写入同一个 `effective_from`（`price_update.go:42-66`、
    `125-150`），两者的 `source_url` 都是 models.dev，无法区分。
  - 目录版本由内容决定：重复导入相同内容时，`ON CONFLICT DO NOTHING` 保留**首次**的 `effective_from`，
    只更新激活时间 `active_models_dev_activated_at`（`price_update.go:132-150`、`186-250`）。
  - 更新失败不留下任何记录。
  - `PriceStatus` 把当前目录的 `effective_from` 原样当作 `retrieved_at` 输出（`usage.go:2659-2694`），
    没有时效判断。
  - 内置快照的获取时间来自 `model-prices.json` 的 `retrieved_at`，当前为 `2026-11-30T14:26:17Z`。
- **健康链路：**
  - `doctor` 在非 full 模式下也会产生 `prices` 检查（`internal/doctor/doctor.go:619-628`），
    其后的 `price_provenance`、`unpriced_models` 只在 full 模式下产生。
  - 桌面每次构建快照都会调用一次非 full 的 doctor（`internal/desktop/desktop.go:314`、`924-933`）。
  - 读取已发布快照时，只有锁和安装两行会重新判定（`serving_cache.go:175`、`desktop.go:966` 起）。
  - 检查名的英文文案在 `apps/macos/AgentDeckApp/DesktopCopy.swift:290-318`，取值词表在
    `desktop/fixtures/v1/health-vocabulary.json`。

## 证据核对（成员 A）

核对来源：

- 上游代码：公开仓库 `openai/codex`，无凭据克隆，HEAD `39d657f50782ac62b8c65734fd575ce28d92e23e`（2026-12-08T11:13:25Z）。
- 发布时刻：取自 GitHub Releases API 的 `published_at`。
- 官方页面与 oEmbed：均于 2026-12-08 抓取。

### 证据类别

| 类别 | 定义 | 计价效果 |
| --- | --- | --- |
| `response_fact` 逐响应事实 | 该次响应的日志记录了服务端报告的实际执行模型 | 只确定**这一笔**响应的身份，再按该模型查费率；不推广到同一标签的其他响应，也不生成身份表区间 |
| `client_named_model` 直接命名的客户端模型 | 日志里的模型名本身就是目录中的具体模型 ID | 按现有规则计价，即「有价格」。这是项目对所有模型的既有前提，本专题不改 |
| `scoped_vendor_identity` 有范围的官方身份依据 | 厂商一手记录，同时写明四项：①日志标签，或该标签所属的产品路由；②实际执行模型；③适用范围（产品、登录方式、路由）；④由厂商给出、对范围内每个请求都成立的生效区间，起止为瞬时或日期 | 只有这一类能进入身份表的「已证实区间」；区间只覆盖记录写明的时段与渠道 |
| `public_statement` 公开说明 | 厂商一手记录，但缺少上述任一项，例如「正在升级」「预计」、只描述发表时的状态、不说明范围 | 不计价。作为可审计的背景资料随条目展示 |
| `unverifiable` 无法证实 | 以上都不是 | 不计价，原因 `model_mapping_unproven` |

客户端版本的发布时刻只说明客户端何时**开始请求**某个标签，不说明服务端把它映射到什么模型。
客户端默认请求的 slug（`codex-auto-review`）也不是执行结果。两者都不能作为身份依据。

判定一笔调用时，一律以**该笔日志实际记录的模型 ID** 为准：记录的是目录中的具体 ID，就是 `client_named_model`；
记录的是 `codex-auto-review`，就走身份表。下表中客户端「首选」某个模型的描述，只说明未配置评审模型覆盖
（`auto_review_model_override`）、使用 OpenAI 提供方时的默认路径；配置了覆盖或其他提供方时以配置为准（E7）。

### 逐条核对

| # | 来源 | 可核对的事实 | 类别与结论 |
| --- | --- | --- | --- |
| E1 | openai/codex `e84ee33cc0`（#13692，2026-03-07；首个稳定版 rust-v0.113.0） | 默认路径下，Guardian MVP 在提供方提供 `gpt-5.4` 时优先使用它，否则用父回合模型 | `client_named_model`：按该笔日志实际记录的 ID 计价；默认路径下这一时期记录的是 `gpt-5.4` 或父回合模型 |
| E2 | openai/codex `65cc12d72e`（#18169，合并于 2026-04-16T22:43:51Z；首个稳定版 rust-v0.122.0，发布于 2026-04-20T18:38:40Z） | 默认路径下，客户端把首选评审模型从 `gpt-5.4` 改为 `codex-auto-review`，「依赖后端目录与 Statsig 映射，而不是写死 GPT-5.4」 | 只是发布事实：默认路径下从此日志记录这个标签，实际模型由服务端按目录和分组决定；配置了覆盖或其他提供方时，日志记录的是配置的模型 ID |
| E3 | OpenAI，《Auto-review of agent actions without synchronous human oversight》，<https://openai.com/safety-alignment/auto-review/>（原地址 alignment.openai.com/auto-review/），页面标注 Published: April 30, 2026 | 原文：「Auto-review uses GPT-5.4 Thinking (low reasoning).」「Last week, we released Auto-review in Codex.」 | `public_statement`：只描述发表时的产品状态，没有写起止，也没有写范围 |
| E4 | OpenAI 官方 X 帖 <https://x.com/OpenAI/status/2082878180478910571>，取自官方 oEmbed <https://publish.twitter.com/oembed?url=https%3A%2F%2Fx.com%2FOpenAI%2Fstatus%2F2082878180478910571>（作者 OpenAI，日期 July 30, 2026） | 原文：「We’re also upgrading Auto-review in the ChatGPT app and Codex CLI from GPT-5.4 to GPT-5.6 Luna. Combined with Luna’s new price, we expect Auto-review to cost about 10x less, making your agentic workflows more cost-efficient.」 | `public_statement`：公开宣布了产品级升级（适用 ChatGPT App 和 Codex CLI，从 GPT-5.4 到 GPT-5.6 Luna）。「正在升级」没有给出逐请求的生效时刻，也没有写 API key、第三方路由或其他 Codex 形态是否适用；「约 10 倍」是预期，不是费率。详见下文「时间精度」 |
| E5 | openai/codex 内置 `models.json` 中 `codex-auto-review` 条目的全部历史（2026-04-17 至今共 16 个版本） | 显示名始终是 "Codex Auto Review"，描述始终是 "Automatic approval review model for Codex."；`max_context_window` 在 2026-04-20 由 272000 改为 1000000，2026-08-20 改为 872000 | 目录从未写出后端模型。窗口变化只是间接线索，不作为证据 |
| E6 | openai/codex `c4f42d161a`（#37103，2026-08-05；rust-v0.147.0 发布于 2026-08-07T01:41:49Z） | 默认路径下，用 API key 登录时 guardian 首选 `gpt-5.6-luna`；用 ChatGPT 登录时仍是 `codex-auto-review` | `client_named_model`：日志实际记录 `gpt-5.6-luna` 的调用按该 ID 计价。0.147.0 之前的客户端、配置了覆盖或其他提供方时，同样以该笔日志实际记录的 ID 判定，可能仍是 `codex-auto-review` |
| E7 | openai/codex #22258（0.131.0）、#23767（0.137.0）、#57770（0.166.0，发布于 2026-10-29T19:47:53Z）、#62588（0.173.0） | 依次加入：由提供方选择评审模型（Bedrock 写死 `openai.gpt-5.4`）；`auto_review_model_override`；自定义网关只在提供方公布或显式配置时才使用评审模型；宿主可为 guardian 另选推理提供方 | 第三方或自定义网关上，`codex-auto-review` 由网关解释，任何公开说明都覆盖不到 |
| E8 | openai/codex `codex-rs/core/src/session/mod.rs` 的 `maybe_warn_on_server_model_mismatch`；`codex-rs/rollout/src/policy.rs` 的 `persisted_event_msg` | 服务端通过 `OpenAI-Model` 头回报实际模型；客户端只在不一致时发出 `ModelReroute`，而该事件属于不写入 rollout 的瞬时事件 | 目前不存在 `response_fact`：本地日志拿不到服务端回报的模型 |
| E9 | openai/codex #64804（0.174.0）、#65312（仅 0.175.0-alpha.11 起的预发布版） | `TokenUsageRecord.model` 与 `GuardianResponseAttribution.model` 都取自客户端请求时选定的 slug | 不是 `response_fact`：新记录里的 model 仍是 `codex-auto-review` |
| E10 | OpenAI Help <https://help.openai.com/en/articles/11369540-using-codex-with-your-chatgpt-plan>（2026-12-08 抓取，页面只显示相对更新时间） | 「When you’re signed in with a ChatGPT account, auto-review safety checks are free and don’t count toward your plan’s usage limits.」；「As of August 31, 2026, GPT-5.4 and GPT-5.4 mini are no longer available in Codex when you sign in with your ChatGPT account.」 | 前一句支持现行免费规则，生效时刻仍以已登记的 2026-10-06 07:13 UTC 公告为准；后一句只说明用户无法再选择 GPT-5.4，没有说明 Auto-review 的实际模型 |
| E11 | openai/codex `codex-rs/protocol/src/protocol.rs` 的 `ThreadSettingsSnapshot`、`SessionMeta`、`TokenCountEvent`；`codex-rs/core/src/session/mod.rs` 的 `send_token_count_event`（2026-12-08 再取 main `342ed2d7`，这三个结构不变） | 线程设置快照只记模型、提供方 ID、执行档、审批、权限等线程级设置，没有 `auth_mode`、`requires_openai_auth` 或其他凭据字段；`session_meta` 的 `creator_account_id` 是创建线程时选定的 ChatGPT 账户，恢复时不更新；`token_count` 的 `rate_limits`（含 `plan_type`）取自会话保存的最近一次额度快照，不是产生这次用量的那次响应 | 都不是与单次响应绑定的凭据证据。Codex 调用在可证路由中的凭据为未知（R1） |

**E4 的时间精度：**

- oEmbed 页面只显示日期 July 30, 2026。
- 帖子 ID 按 X 的 snowflake 规则解码为 `2026-07-30T17:17:10.888Z`，计算方法是 `(id >> 22) + 1288834974657` 毫秒。
  评审所引镜像中的 17:17:10 UTC 与之一致。
- 这一时刻是**发帖时刻**，不是任何账户或路由切换的时刻。帖子用的是进行时「we’re upgrading」，没有给出完成时刻；
  ChatGPT 登录路由由服务端的目录和 Statsig 分组决定（E2）。

**综合结论：**

- E3 与 E4 一起说明，产品层面 Auto-review 在 2026-04-30 使用 GPT-5.4，并在 2026-07-30 宣布升级到 GPT-5.6 Luna。
- 两条都不能确定某一笔 `codex-auto-review` 调用实际用了哪个模型，因此生产身份表**不设任何已证实区间**。
- **已有观察**（Beads `ad-codex-auto-review-pricing` 记录的真实数据隔离副本，快照 2026-12-06T04:47Z，本设计没有复测）：
  6355 条 guardian 事件的模型标签为 `codex-auto-review`，全部早于 2026-10-06，计价结果为 `model_unresolved`。
- **待测范围**：实现后在新的隔离副本上按类别重新计数并核对金额与额度资格，见验收成员 A 第 4 条。
  本文只给出预期，不预先断言测量结果。

**查过但不采信的说法：**

- 「2026-07-30 GPT-5.4 升级到 GPT-5.6 Luna」作为切换时刻：E4 证实了这次公告，但时间精度只到发帖时刻，不是切换时刻。
- 第三方博客转述的 Reddit 说法「reviewer 跑在 Luna，约 $0.20/M」（explainx.ai、cellcog.ai 等）：二手且未经证实。
- OpenAI 社区帖 1390124（2026-08-12）：楼主询问底层模型，没有官方回答。
- learn.chatgpt.com 的 Auto-review 与 approvals 页面：没有点名模型。

## 目标

### 成员 A

- **R1 模型身份层。** 一笔调用的计价按四层依次判断，每层只回答自己的问题：
  1. **免费政策**（既有，见 R3）：适用时记 $0、`free_activity`，排除出额度样本，不再看身份与费率。
     免费识别看这笔调用的**原始日志标签**是否为 `codex-auto-review`，或是否带 `guardian_approval` 活动标记；
     `response_fact` 给出的模型不参与这一判断。
  2. **身份**：这笔调用实际由哪个模型执行。依据按优先级：
     - `response_fact`：只确定这一笔响应；
     - `client_named_model`：日志实际记录的就是目录中的具体 ID；
     - 身份表的已证实区间：调用时刻落在区间内，**并且**这笔调用的可证路由在区间范围内（`confirmed_alias`，见下文「可证路由」）；
     - 都没有时：身份表认得这个标签就是 `display_name`（身份未证实）或 `experimental`；身份表也不认得就是 `unknown`。
  3. **费率**：身份已证实时，按该模型在目录中的价格计价。
  4. 身份未证实时不查费率，也不估算。

  | 结果 | 条件 | 计价 | 原因码 |
  | --- | --- | --- | --- |
  | 免费 | 免费政策适用 | $0，排除出额度样本 | — |
  | 已证身份且有费率 | 身份已证实，该模型在目录中有价格 | 按该模型计价 | — |
  | 已证身份但缺费率 | 身份已证实，该模型在目录中没有价格 | 不计价 | `model_unresolved` |
  | 身份未证实 | `display_name`，且没有区间同时覆盖这笔调用的时刻与可证路由 | 不计价 | `model_mapping_unproven` |
  | 实验 ID | `experimental` | 不计价 | `model_experimental` |
  | 未知 | 目录与身份表都不认得 | 不计价 | `model_unresolved`（不变） |

  **`model_unresolved` 的含义**是「用于查价的模型 ID 在目录中没有价格」。已证身份时这个 ID 是已证实的目标模型；
  未知时就是日志标签本身，并不表示模型已经确定。三端按身份结果使用不同文案，不把未知标签说成已确认：

  | 端 | 已证身份但缺费率 | 未知标签 |
  | --- | --- | --- |
  | CLI | `MODEL MAPPING … · no price for <目标>`；`UNPRICED` 短语 `confirmed model has no price` | 不显示 `MODEL MAPPING`；`UNPRICED` 短语 `no price for this model` |
  | 菜单栏悬停 | `N 次确认为 <目标>，目录中没有它的价格` / `N calls confirmed as <target>, which has no catalog price` | `没有这个模型的价格` / `No price for this model` |
  | Widget 大号 | `标签 → 目标 · 渠道 · N 次已确认，目标没有价格` | `标签 · 没有价格的模型` |

  **可证路由。**区间只按这笔调用可以证明的路由命中。路由分两部分，都读取现有证据，不新增持久字段：
  - 端点：路由归因为 `official` 且质量为 `exact` 时为 `official`；`validThirdPartyRoute` 成立时为 `third_party`；
    其他情况（未归因、估计、未知）为不可证。
  - 凭据渠道：只取这笔调用自身、与该响应绑定的凭据事实，即请求事实里明写的 `RequestPricingEvidence.Channel`
    （`api_key`、`personal_subscription`、`enterprise_usd`）。例如 Antigravity 扫描器只在事实按 `planner_response` 绑定到该响应时
    才带出原生渠道（`request_pricing.go:50-65`）。没有这种事实时凭据未证，记为未知。`catalogSubscription` 的结果是计费渠道：
    它可以由 `ChatGPT` 标记或单凭 `official`、`exact` 路由推定 `personal_subscription`。推定照常用于计费、免费政策与额度资格，
    但不作为凭据参与区间匹配；端点已证本身也不证明凭据。
  - 现有 Codex 来源证明不了单笔调用的凭据（E11）。解析器从不写 `Channel`。`ChatGPT` 标记合并了 `thread_settings` 的
    `auth_mode == "chatgpt"` 与「`requires_openai_auth` 且提供方为官方」两个条件，后者只说明提供方要求 OpenAI 登录。上游 rollout
    的线程设置快照、`session_meta` 与 `token_count` 都没有与单次响应绑定的凭据字段。因此生产中 Codex 调用的凭据为未知。生产表
    本来没有区间，这不改变任何结果；日后解析器能从某个来源写出绑定到单次响应的 `Channel` 时，按同一规则计入。

  区间范围写作 `scope: {endpoint: "official", include_channels: [...]}`，`include_channels` 只能取 `api_key`、
  `personal_subscription`、`enterprise_usd`。第三方路由与自定义网关由网关解释标签（E7），不能写进范围。
  命中要求三者同时成立：调用时刻在 `[effective_from, effective_until)` 内、端点为 `official`、凭据渠道属于 `include_channels`。
  不命中时为 `display_name`，并用 `unproven_detail` 细分：
  - `no_interval`：条目没有任何已证实区间；
  - `outside_interval`：时刻不在任何区间内；
  - `route_not_covered`：时刻在某个区间内，但端点不可证、是第三方，或凭据未证、不在范围内。

  区间只能由 `scoped_vendor_identity` 产生；`response_fact` 只作用于它所在的那一笔响应。

  身份表是内置、离线、可复现的数据。每个条目带来源 URL、版本、核对日期和原文摘录；`public_statement`
  作为背景资料附在条目上，不产生计价效果。新增同类标签或区间只需追加数据，不改代码。
  标签日后进入 models.dev，就直接按 `client_named_model` 用目录价。
- **R2 首批生产条目：** 只有一条 `codex-auto-review`（客户端 `codex`），状态为 `display_name`，没有已证实区间，
  附带 E3、E4 两条公开说明。不为 Daybreak 等其他标签建条目。`gpt-daybreak-blue-latest` 与
  `gpt-daybreak-red-latest` 已有 models.dev 价格，属于 `priced`。
- **R3 现行规则不变：** 2026-10-06 07:13 UTC 起的 guardian 免费规则、额度样本排除、API key 与第三方路由
  跳过免费规则，判断顺序与结果都保持不变；免费政策先于身份层判断。
  免费识别改为看原始日志标签或活动标记，不再看被 `ActualModel` 覆盖后的模型。这样即使日后出现 `response_fact`，
  原始标签为 `codex-auto-review` 的订阅调用仍按免费计。Codex 解析器目前不填 `ActualModel`（E8），这一改动在生产中不改变任何结果。
  生产表没有已证实区间，所以身份层在生产中只会改变一类调用：日志标签为 `codex-auto-review`、计价结果为
  `model_unresolved`、没有 `response_fact`、免费政策不适用。这类调用仍未计价，原因改为 `model_mapping_unproven`。
  其他调用的金额、计价状态与额度资格**预期**不变，由验收成员 A 第 4 条在隔离副本上实测核对，不以本条代替测量。
- **R4 三端都能看到计价依据与未计价原因。** 依据与原因可以通过以下入口找到：

  | 端 | 依据（已映射时） | 未计价原因 | 部分计价 |
  | --- | --- | --- | --- |
  | CLI 文本 | 调用明细的 `MODEL MAPPING`（目标、适用路由、区间）与 `PRICE RULE`；`usage stats` 与 `usage summary` 的 `MAPPED` 行 | `MODEL MAPPING` 说明句；`UNPRICED` 行中的原因短语 | `≈`、`PARTIAL` |
  | CLI JSON | `model_resolution`（含 `route`、`scope`、`unproven_detail`）；`usage stats` 与 `usage summary` 共用的 `mapped_models` | `missing_components`、`reasons`、`unpriced_models` | `status: partial` |
  | 菜单栏 | 归因页「按模型」悬停：每个区间的目标模型、适用渠道、日期与次数 | 同一悬停的原因行；主金额 `≈` 说明 | `≈$`、计价覆盖 |
  | Widget | 可信度大号「计价依据 · 按日期映射」：`标签 → 目标 · 适用渠道 · N 次` | 同一处：同一标签的其余调用写 `其余 N 次 · 原因`，其他标签写 `标签 · 原因`；中号「定价覆盖 · 映射 N · 未计价 M」 | `≈`、覆盖率、「成本仍明确标记为不完整」 |

  Widget 的依据放在现有可信度视图里，主版面的层级与金额写法不变，小号尺寸不显示依据（没有空间）。
  全部经映射且计价完整时，大号仍显示依据，用信息底色，不写「成本仍明确标记为不完整」；中号省略「未计价 0」。
  适用渠道在三端用同一词表与次序：API key、个人订阅、Enterprise USD。
- **R5 部分计价照常可见：** 沿用 `$`、`≈$`、`—` 三种写法和现有未计价标识列表，不新增金额写法。
- **R6 可复算：** 计价在读取时完成，不改写已存储的事件。身份表摘要参与计价规则摘要，表格更新后，
  桌面缓存与派生报表会重新计算。

### 成员 B

- **R7 判断依据是「最近一次成功的在线确认」：** 价目表的时效表示「当前内容最近一次被证明与上游一致」距今多久，
  而不是这份内容首次出现距今多久。成功的在线确认包括：
  - 一次成功的 `price update` 联网下载，并且下载内容与当前生效内容相同（按 `content_sha256` 判断）；
  - 内置快照的维护者下载时刻，即 `model-prices.json` 的 `retrieved_at`，只用于与它内容相同的目录。
- **R8 依据的五种情形：**

  | 情形 | 依据 | 天数性质 |
  | --- | --- | --- |
  | 内容曾被在线确认 | 最近一次确认时刻 | 确切 |
  | 同内容重新下载成功 | 更新为本次下载时刻；首次出现时刻仍保留在历史中 | 确切 |
  | 只经文件导入的内容 | 该内容在本机首次出现的时刻。文件导入**永不**算确认，反复导入也不会刷新依据 | 只是年龄下限 |
  | 升级前已导入、没有确认记录的旧数据 | 首次出现时刻 | 下限 |
  | 来源交替（下载后改用文件，或反过来；或内置快照与用户目录轮流成为当前目录） | 始终看**当前生效内容**的确认记录 | — |

  文件导入的内容如果与曾被在线确认过的内容字节相同，沿用那次确认，因为它们是同一份内容，导入本身不算确认。
- **R9 状态与阈值：**
  - 默认阈值 30 天，按经过的时间计算（720 小时），不受时区和夏令时影响。
  - 状态：
    - `current`：依据确切，未超过阈值；
    - `stale`：已超过阈值，依据确切或为下限都算；
    - `unverified`：依据是下限，且尚未超过阈值，表示「没有在线确认记录」；
    - `unknown`：依据时刻缺失（没有记录或无法解析），或晚于本机当前时间。JSON 用 `unknown_reason` 区分
      `time_missing` 与 `time_in_future`，两者都不输出天数；
    - `unavailable`：没有目录。
  - 阈值不提供配置项，JSON 输出 `stale_after_days` 和 `stale_at`。
  - **目录损坏（用户决定 2026-12-08：「保留现有报错」）：**
    - 依据时刻缺失只在当前目录自身的时刻损坏时出现。获准的损坏情形只有两项，即 F-PRICING-2 的「时刻缺失」与
      「时刻缺失且更新失败」：当前用户目录的 `effective_from` 无法解析，也没有确认记录；前者没有最近一次失败，后者最近一次尝试失败。
    - 当前目录可辨认（目录级记录能按现有规则选出它，且它至少有一行能联接的模型价格）而没有可用的年龄依据时，quick 与 full
      `doctor` 都给出这一行：`unknown`、`time_missing`，不写天数，失败另起一段；随后的基线错误行与退出码不变。
    - `price status` 的文本与 JSON 都保持现有的真实报错与非零退出码，不输出时效；`price list` 与三个费用报告同样保持现有报错。
    - 目录可以正常计价时，`price status` 的金额与全部字段、`doctor` 的完整诊断保持原有的成功合同。
    - 其他损坏不归为时刻缺失：历史目录或历史模型行损坏时，现有入口同样报错，时效按当前目录自己的记录计算；当前目录的费率或别名
      JSON 损坏时，时效按真实依据计算。激活设置指向一份没有模型价格的目录时，它不算当前目录，不能取代现有规则会选中的目录。
- **R10 更新失败：** 记录最近一次更新尝试的时刻、方式（下载或文件）、结果和错误类别。失败不改变时效状态，
  也不改动现有目录。`price status`、`doctor` 与健康页按同一条规则决定是否写明最近一次失败：
  - 依据时刻可用时，失败晚于依据时刻，或失败记录没有可用时刻，就写明；早于依据时刻的失败已被之后的确认取代，不再提示；
  - 依据时刻缺失或晚于本机（`unknown`）时无法比较，只要最近一次尝试失败就写明。状态仍是 `unknown`（健康页为警告），
    原因仍是时刻异常的那一个，不显示天数，失败只作为追加说明；
  - 失败记录没有可用时刻时写「时刻未记录」，不编造时刻。
- **R11 输出：**
  - **`price status`：** 文本与 JSON 输出全部字段；依据为下限时明确写「没有在线确认记录」（`NO ONLINE CONFIRMATION ON RECORD`），
    时刻异常时写明是缺失还是晚于本机。时刻缺失只在目录损坏时出现，这时按 R9「目录损坏」报错，「时效未知」的画面只由
    单元测试覆盖。`FIRST SEEN` 只写时刻，不注明来源。JSON 的 `basis` 写依据性质
    （`online_confirmation`、`content_lower_bound`，时刻缺失时为 `none`；晚于本机时保留依据性质），`basis_at` 写依据时刻。
  - **费用报告**（`usage summary`、`usage stats`、`usage sessions`）：JSON 始终带同一个时效对象；
    只在 `stale` 时输出一行文字，`warnings` 中加入 `price_catalog_stale`。
  - **菜单栏健康页（用户决定 B1）：** 新增检查行「价目表时效」，规则如下：
    - **时效决定状态：** `stale`、`unknown` 为警告，页脚健康图标点小点，不出提示条；`current`、`unverified` 为正常。
    - **依据性质决定天数措辞：** 确切依据写「最近一次在线确认是 N 天前」，不满 1 天写「在 24 小时内做过在线确认」；
      下限依据写「没有在线确认记录（来自文件导入，或是 AgentDeck 开始记录确认之前的数据），至少已有 N 天」，
      不满 1 天写「在本机出现不到 1 天」，不写成「从未在线更新」。括注只列出这两种可能，不断定是哪一种：
      最近一次尝试会被之后的下载失败覆盖，不能说明内容来源。英文 1 天用单数。
    - **最近一次尝试只追加信息：** 按 R10 写明失败时，原因为 `price_update_failed`（时刻异常时原因不变）；
      失败说明与时效说明分开成段，写失败时刻；状态不因失败改变。正常状态下也展开这一行，但不点小点；
      这时下一步写「成功后不再显示这条失败说明」，警告行写「成功后此项恢复正常」。
    - **时刻异常：** 代码为 `price_catalog_age_unknown`，原因区分 `price_catalog_time_missing` 与
      `price_catalog_time_in_future`，文案各自说明，不显示天数；晚于本机时说明是最近一次在线确认还是首次出现的时刻。
    - **时刻显示：** 按本机时区写月日、时分与时区缩写，与当前时刻不同年时写出年份。
    - 展开的行写原因、下一步、「复制更新命令」和只读说明（只有 `price update` 联网）。没有目录时沿用现有的 `prices` 检查
      （`price_catalog_missing`），不重复报警。
  - `agentdeck doctor` 输出同一检查行，目录损坏时见 R9。Widget 不显示时效。
- **R12 恢复与运行时：**
  - 手动 `price update` 成功（包括下载到相同内容）后，状态立即恢复为 `current`，下一次桌面快照构建时健康页恢复正常。
  - 已发布的快照随行带出依据时刻、依据性质和最近一次尝试。桌面只读取与当前时刻同一当地日的已发布快照。同一当地日内、
    发布后本地记录没有变化时，读取用与重建**相同的判定**，只凭行内信息和当前时刻重新计算这一行，因此同一时刻、同一数据下，
    读取与重建得到的状态、代码、原因和天数完全相同。缺少依据时刻的行读取时保持不变。这个行级重判不读数据库；读取命令本身
    照常读取本地的 revision 与状态身份，发布后本地记录有变化时也读取变化后的记录，不要求整条命令零数据库访问。
  - 跨当地日时，前一日窗口的已发布快照失效，不跨日复用：读取改走当日引导构建（不带健康行），随后的正常刷新重建这一行，
    最终与同一候选在同一输入时刻的重建一致。
  - **目录损坏时的桌面（用户决定 2026-12-08：「沿用现有桌面恢复」）：**
    - 已有同一当地日的可用发布：应用恢复显示它，金额是上次的，并标记过期；这一行按变化后的记录重新判定，显示时刻缺失
      （有失败时另起一段）。之后的正常刷新因计价错误不产生新发布，应用按现有刷新失败处理，继续显示上次数据，发布不变。
    - 没有可用发布（首次，或发布属于前一当地日）：按现有冷启动错误处理，应用显示首次刷新失败，不承诺显示时效行；`doctor`
      照常给出这一行。
    - 新增的时效提示只按实际能取得的数据验收。同内容的成功更新只让这一行恢复正常，不修复已损坏的目录。
  - 以上读取与重建都不联网（R13）。
- **R13 纯本地：** 查看时效的所有路径只读本地记录，包括 `price status`、费用报告、`doctor` 和桌面快照。
  只有用户显式运行 `price update` 才联网。不自动刷新，不定时检查。自动更新留给 `ad-auto-update`。

## 非目标

- 不以公开说明（E3、E4）、模型上下文窗口、第三方传闻、社区帖或本地事件数量推断任何映射或估算金额。
  如果日后需要「推定估算」这类呈现，属于新的产品决定。
- 不解析 rust-v0.175.0-alpha 起写入父线程 rollout 的 `raw_response_completed.guardian` 用量记录（E9）。
  解析、归位到会话树和按响应去重属于既有缺陷 `ad-bug-codex-subagent-rollout-attribution` 及其设计专题
  `codex-session-tree-attribution`（Guardian 独立小计）。本专题对该专题交来的每笔响应按它携带的证据计价，
  免费政策与身份规则同样适用。
- 不处理 Guardian V2 异步打分（`gpt-5.6-luna`、`gpt-6-luna` 采样）的本地可见性。
- 不更改 2026-10-06 免费规则的生效时刻或来源。
- 不检查价目表内容里的模型级时间戳，不为文件导入推断内容年龄。
- 不检查官方规则集（`price-rules-v2.json`）的核对日期。规则集随版本发布，不能由用户刷新。
- 不增加阈值配置项、系统通知或自动更新。不在 Widget 显示时效。

## 影响面

| Surface | 成员 A | 成员 B |
| --- | --- | --- |
| CLI（[ux/cli.md](ux/cli.md)） | 调用明细、`usage stats` 与 `usage summary` 的映射和原因、`price list` 与 `price status` 的身份表说明 | `price status` 时效区块与 JSON；三个费用报告的警告行与 JSON；`doctor` 检查行 |
| 菜单栏（[ux/menubar.md](ux/menubar.md)） | 归因页「按模型」悬停与主金额说明 | 健康页「价目表时效」检查行与页脚小点 |
| Widget（[ux/widget.md](ux/widget.md)） | 可信度中号覆盖标签、可信度大号「计价依据」 | 不涉及 |

## 固定时钟验收夹具

三份夹具是 CLI、JSON、菜单栏、Widget 验收的共同输入。全部为合成数据，时区固定 UTC，状态与 HOME 均为临时目录。

共享原型标本与夹具的关系：

- CLI 标本与夹具逐项一致。
- 菜单栏与 Widget 标本把夹具中的标签行放进原型现有的基线数据：标签行的金额、次数、依据与原因与夹具一致，
  其他行属于原型基线，不是夹具的一部分。
- 原生验收只用夹具本身构建的快照。

### F-PRICING-1（成员 A）

- **时钟：** `2026-08-18T12:00:00Z`。
- **夹具身份表**（只在测试中加载，不进入生产）：
  - 条目 `fixture.acme-route-alias`：客户端 codex，标签 `acme-route-alias`，状态 `display_name`。
  - 已证实区间 `fixture.acme-route-alias.gpt-5.4`：
    - 范围：`[2026-08-12T00:00:00Z, 2026-08-18T06:00:00Z)`，`scope: {endpoint: "official", include_channels: ["api_key"]}`，
      即端点已证为官方、凭据为 API key，解析到 `gpt-5.4`；
    - 来源：`https://example.invalid/fixture-vendor-statement`，类别为 `scoped_vendor_identity`。
  - 生产条目 `codex-auto-review` 原样加载，没有已证实区间。
- **调用：** 每笔输入 10,000（其中缓存读 8,000），输出 500。按固定内置快照中 `gpt-5.4` 的标准费率
  （输入 $2.5/M、缓存读 $0.25/M、输出 $15/M），每笔为 **$0.014500000**。

  「路由」列写这笔调用的路由归因与凭据证据；「官方 API key」指路由归因为 `official`、质量 `exact`，并带明写的 `api_key` 凭据事实
  （夹具写入请求事实的 `pricing.channel`）。本节与 F-PRICING-3 表中写作 API key 或个人订阅的凭据，都是这样明写的事实，不是推定。

  | # | 会话 | 时刻 | 模型名 | 路由 | 期望 |
  | --- | --- | --- | --- | --- | --- |
  | E1 | `019a0000-0000-7000-8000-00000000f001` | 2026-08-18T02:00:00Z | `acme-route-alias` | 官方 API key | `confirmed_alias` → `gpt-5.4`，$0.014500000 |
  | E2 | 同上 | 2026-08-18T05:59:59Z | `acme-route-alias` | 官方 API key | 同上 |
  | E3 | 同上 | 2026-08-18T06:00:00Z | `acme-route-alias` | 官方 API key | 时刻在区间外：`display_name`，未计价，`model_mapping_unproven`，`outside_interval` |
  | E4 | `019a0000-0000-7000-8000-00000000f002` | 2026-08-18T08:00:00Z | `codex-auto-review`（guardian） | 官方 API key | `display_name`，未计价，`no_interval`；免费规则不适用（日期早于 2026-10-06，且为 API key） |
  | E5 | `019a0000-0000-7000-8000-00000000f003` | 2026-08-18T09:00:00Z | `gpt-5.4` | 未归因，渠道未知 | `priced`，$0.014500000 |

- **期望汇总（今天、7 天、30 天相同）：**
  - 已计价 $0.043500000，状态 partial，计价覆盖 3/5 = 60%；
  - `acme-route-alias` 为 ≈$0.03（PARTIAL），`codex-auto-review` 为 —，`gpt-5.4` 为 $0.01；
  - `mapped_models` 有 1 项，共 2 次调用。
- **单元级补充**（不进入汇总与三端渲染，各自独立断言）：
  - 路由负例：下面四笔 `acme-route-alias` 调用都在 2026-08-18T03:00:00Z，时刻在区间内，但路由不在范围内，
    都是未计价、`model_mapping_unproven`、`route_not_covered`。与 E1 一起，同一区间同时检验已证官方路由与这四种路由：
    - 凭据为 API key，路由未归因（端点不可证）；
    - 可信第三方路由；
    - 路由未归因，凭据渠道未知；
    - 路由归因为 `official`、`exact`，凭据为个人订阅（端点已证，但凭据不在 `include_channels`）。
  - 已证身份但缺费率：2026-08-18T04:00:00Z，夹具区间改为解析到目录中没有的 `fixture-unlisted-model`，官方 API key 调用：
    未计价，`model_unresolved`；三端文案写出目标模型名并说明它没有价格。
  - 未知标签：2026-08-18T04:30:00Z，官方 API key 调用记录 `fixture-mystery-model`，目录与身份表都不认得：
    未计价，`model_unresolved`，没有 `model_resolution`；三端文案只说没有这个模型的价格，不说模型已确认。
  - 单笔响应事实：2026-08-18T10:00:00Z 的 `acme-route-alias` 调用带 `response_fact` 为 `gpt-5.4`，只有这一笔按 `gpt-5.4` 计价；
    紧随其后、没有 `response_fact` 的同标签调用仍为 `model_mapping_unproven`，区间也不因此延长；
  - 免费：时钟 2026-10-07T00:00:00Z，订阅或未知路由的 `codex-auto-review` guardian 调用：$0，`free_activity`，排除出额度样本；
  - 免费与响应事实交叉：时钟 2026-10-07T00:00:00Z，个人订阅（路由归因 `official`、`exact`），原始标签 `codex-auto-review`，
    **没有**活动标记，带 `response_fact` 为 `gpt-5.4`：仍为 $0、`free_activity`、`quota_eligibility=excluded`、
    `quota_reason=guardian_free`，计价方案 `openai.codex.guardian.free.2026-10-06`，不输出 `model_resolution`；
  - 夹具 `experimental` 条目：`model_experimental`；
  - 给 `acme-route-alias` 补一条夹具目录价后：按 `client_named_model` 用目录价，不经过身份表；
  - 同一条目出现重叠区间：加载失败。

### F-PRICING-3（成员 A，一个标签多段映射）

检验同一标签映射到多个目标、按不同标识计数、跨年日期和行数预算。菜单栏与 Widget 用同一组调用，原型测试核对两边的次数一致。

- **时钟：** `2027-01-02T12:00:00Z`。
- **夹具身份表**（只在测试中加载）：
  - `fixture.relay-pool-alias`，标签 `relay-pool-alias`，两段相接的已证实区间：
    - `fixture.relay-pool-alias.gpt-5.4`：`[2026-12-28T00:00:00Z, 2027-01-02T09:00:00Z)`，`include_channels: ["api_key"]`，解析到 `gpt-5.4`；
    - `fixture.relay-pool-alias.gpt-5.6-luna`：`[2027-01-02T09:00:00Z, 2027-01-09T00:00:00Z)`，
      `include_channels: ["personal_subscription", "api_key"]`（显示时仍按 API key、个人订阅的次序），解析到 `gpt-5.6-luna`。
  - `fixture.steady-alias`，标签 `steady-alias`：`fixture.steady-alias.gpt-5.4`，`[2026-12-01T00:00:00Z, 2027-02-01T00:00:00Z)`，
    `include_channels: ["api_key"]`，解析到 `gpt-5.4`。
  - 两个条目的端点都是 `official`；来源均为 `https://example.invalid/fixture-vendor-statement`，类别 `scoped_vendor_identity`。
  - 生产条目 `codex-auto-review` 原样加载，没有已证实区间。
- **调用：** 每笔用量与 F-PRICING-1 相同。`gpt-5.4` 每笔 $0.014500000；`gpt-5.6-luna` 按固定内置快照的标准费率
  （输入 $0.2/M、缓存读 $0.02/M、输出 $1.2/M），每笔 $0.001160000。

  | # | 时刻 | 模型名 | 路由 | 期望 |
  | --- | --- | --- | --- | --- |
  | P1 | 2027-01-02T01:00:00Z | `gpt-5.4` | 未归因，渠道未知 | `priced`，$0.014500000 |
  | P2 | 2027-01-02T02:00:00Z | `gpt-5.4` | 未归因，渠道未知 | 同上 |
  | P3 | 2027-01-02T03:00:00Z | `relay-pool-alias` | 官方 API key | `confirmed_alias` → `gpt-5.4`，$0.014500000 |
  | P4 | 2027-01-02T08:59:59Z | `relay-pool-alias` | 官方 API key | 同上（第一段终点之前） |
  | P5 | 2027-01-02T04:00:00Z | `steady-alias` | 官方 API key | `confirmed_alias` → `gpt-5.4`，$0.014500000 |
  | P6 | 2027-01-02T05:00:00Z | `steady-alias` | 官方 API key | 同上 |
  | P7 | 2027-01-02T06:00:00Z | `codex-auto-review` | 官方 API key | 未计价，`model_mapping_unproven`，`no_interval`；免费规则不适用（API key） |
  | P8 | 2027-01-02T07:00:00Z | `fixture-mystery-model` | 官方 API key | 未计价，`model_unresolved`，没有 `model_resolution` |
  | P9 | 2027-01-02T09:00:00Z | `relay-pool-alias` | 官方个人订阅（路由归因 `official`、`exact`） | `confirmed_alias` → `gpt-5.6-luna`，$0.001160000（第二段起点，含） |
  | P10 | 2027-01-02T10:00:00Z | `relay-pool-alias` | API key，路由未归因 | 未计价，`model_mapping_unproven`，`route_not_covered` |

- **期望汇总（今天、7 天、30 天相同）：**
  - 已计价 $0.088160000，状态 partial，计价覆盖 7/10 = 70%；
  - `relay-pool-alias` 为 ≈$0.03（$0.030160000，PARTIAL），`steady-alias` 为 $0.03（$0.029000000），`gpt-5.4` 为 $0.03，
    `codex-auto-review` 与 `fixture-mystery-model` 为 —；
  - `mapped_models` 有 3 项（`relay-pool-alias` 两段、`steady-alias` 一段），按标签、区间起点排列；
    `unpriced_models` 为 `codex-auto-review`、`fixture-mystery-model`、`relay-pool-alias`；
  - 菜单栏悬停：`relay-pool-alias` 两段按起点日期排列，日期跨年时写出年份；
  - Widget：中号「定价覆盖 · 映射 2 · 未计价 3」（标签只算一次）；大号在 4 行预算内整组显示 `relay-pool-alias` 的第一个目标
    与它的其余 1 次，另起一行「另有 2 条映射依据、2 项未计价」，以「成本仍明确标记为不完整」结尾。
- **完整变体：** 去掉 P7、P8、P10，7 笔全部有价，覆盖 100%，状态 complete。Widget 中号「定价覆盖 · 映射 2」，
  大号用信息底色列出三条映射（`relay-pool-alias` 两个目标各自成行、`steady-alias` 一行），不写「成本仍明确标记为不完整」。

### F-PRICING-2（成员 B）

时钟 `2027-01-07T12:00:00Z`。内置快照内容的确认时刻为 `2026-11-30T14:26:17Z`。各场景只改变价目表来源记录：

| 场景 | 记录 | 期望 |
| --- | --- | --- |
| 内置快照 | 无用户目录 | `stale`，37 天，确切 |
| 下载 | 2026-12-20T09:10:02Z 下载成功 | `current`，18 天 |
| 同内容重下载 | 首次 2026-11-01T08:00:00Z，最近一次下载相同内容 2027-01-07T11:00:00Z | `current`，不满 1 天；首次出现时刻保留为 2026-11-01 |
| 文件导入 | 2027-01-04T18:00:41Z 首次导入，从未下载 | `unverified`，至少 2 天 |
| 文件导入已确认内容 | 2026-12-20 下载确认后，2027-01-06T10:00:00Z 导入相同字节的文件 | `current`，18 天；文件导入不刷新确认 |
| 反复文件导入 | 首次 2026-11-20T07:00:00Z，最近一次导入 2027-01-07T08:00:00Z | `stale`，至少 48 天 |
| 更新失败 | 内置快照，2027-01-07T11:30:05Z 下载因网络失败 | `stale`，37 天，原因 `price_update_failed`；目录不变 |
| 未过期时更新失败 | 2026-12-20T09:10:02Z 下载确认；2027-01-07T11:30:05Z 下载因网络失败 | `current`，18 天；健康页正常、不点小点，原因 `price_update_failed`，行内写失败时刻 |
| 只有下限时更新失败 | 2027-01-04T18:00:41Z 首次导入文件；2027-01-07T11:30:05Z 下载因网络失败 | `unverified`，至少 2 天；健康页正常、不点小点，原因 `price_update_failed`，措辞为「没有在线确认记录」；最近一次尝试已被这次失败覆盖，提示仍不断定内容来源 |
| 恰好 1 天 | 2027-01-06T10:00:00Z 下载成功 | `current`，1 天（英文单数 `1 day`） |
| 恰好 1 天时更新失败 | 2027-01-06T10:00:00Z 下载确认；2027-01-07T11:30:05Z 下载因网络失败 | `current`，1 天；健康页正常、不点小点，原因 `price_update_failed`，下一步说成功后不再显示失败说明 |
| 失败没有时刻 | 2026-12-20T09:10:02Z 首次下载；2027-01-07T02:00:00Z 同内容重新下载确认；之后一次下载因服务器错误失败，记录没有可用时刻 | `current`，不满 1 天；失败照样写明，时刻写「时刻未记录」，原因 `price_update_failed` |
| 已发布快照跨阈值 | 2026-12-10T08:00:00Z 下载确认；2027-01-06T09:00:00Z 下载失败；快照在 2027-01-07T12:00:00Z 构建，2027-01-10T12:00:00Z 读取 | 构建时 `current`，28 天，原因 `price_update_failed`。读取时与构建不在同一当地日，已发布快照失效：先走当日引导构建（不带健康行），随后的正常刷新得到 `stale`，31 天，原因 `price_update_failed`，与同一候选在 2027-01-10T12:00:00Z 重建的结果完全相同。行级重判样本：同一行内数据在 2027-01-10T12:00:00Z 重新计算，得到同一结果。只涉及桌面已发布快照；CLI 每次都按当前时刻实时计算 |
| 旧数据 | 升级前的用户目录，`effective_from` 为 2026-12-30T16:00:00Z，没有确认记录 | `unverified`，至少 7 天；措辞为「没有在线确认记录」，不说「从未在线更新」 |
| 时刻缺失 | 当前用户目录的 `effective_from` 损坏（无法解析），没有确认记录，没有最近一次失败（获准的损坏情形，R9） | `unknown`，`time_missing`；quick 与 full `doctor`、健康页为 `price_catalog_age_unknown` / `price_catalog_time_missing`，不显示天数；`price status` 文本与 JSON 保持现有报错、非零退出码；桌面按 R12「目录损坏时的桌面」 |
| 时刻缺失且更新失败 | 同上；2026-12-31T23:30:00Z 下载因网络失败 | `unknown`，`time_missing`，警告；原因仍为 `price_catalog_time_missing`，不显示天数；追加失败说明，失败时刻不在今年，写出年份；`price status` 与桌面同上一行 |
| 时刻晚于本机 | 确认时刻 2027-02-01T00:00:00Z | `unknown`，`time_in_future`；健康页 `price_catalog_age_unknown` / `price_catalog_time_in_future`，不显示天数 |
| 首次出现晚于本机且更新失败 | 文件导入内容的首次出现时刻 2027-02-01T00:00:00Z，没有确认记录；2027-01-07T11:30:05Z 下载因网络失败 | `unknown`，`time_in_future`，JSON `basis` 仍为 `content_lower_bound`；警告，原因仍为 `price_catalog_time_in_future`，说明晚于本机的是首次出现时刻，不显示天数；追加失败说明 |
| 来源交替 | 2026-12-20T09:10:02Z 下载 A；2027-01-05T12:00:00Z 导入文件 B（成为当前）；2027-01-07T09:00:00Z 重新下载 A | B 生效时为 `unverified`；重新下载 A 后为 `current`，不满 1 天，A 的首次出现时刻仍为 2026-12-20 |

**同日读取跨阈值**（验证真实快照读取的用例，不计入健康页的十三个场景）：时区写明为 UTC，构建、发布与读取都在这个时区下进行。
2026-12-09T12:00:00Z 下载确认（`stale_at` 为 2027-01-08T12:00:00Z）；2027-01-06T09:00:00Z 下载因网络失败；快照在
2027-01-08T11:58:00Z 构建并发布，2027-01-08T12:02:00Z 读取，其间本地记录不变。两个时刻同属当地日 2027-01-08，且选在正午前后，
不靠近日界。构建时 `current`，29 天，原因 `price_update_failed`；读取返回这份已发布快照，行级重判只用行内信息，得到 `stale`，
30 天，原因 `price_update_failed`，与 2027-01-08T12:02:00Z 重建的结果完全相同。

## 验收边界

### 成员 A

1. 用 F-PRICING-1 与 F-PRICING-3 逐笔断言状态、原因码、`unproven_detail` 和金额。
   - E2 与 E3 的边界是区间终点（不含）；P4 与 P9 是两段相接区间的边界，P9 落在第二段；
   - 同一区间同时断言已证官方路由（E1）与四个路由负例，每个负例的 `route` 与 `unproven_detail` 各自断言；
   - 单元级补充的其余各项各自断言；
   - 现有 guardian 测试（`catalog_pricing_test.go:737-741`、`price_rules_test.go:315-316`）全部保持通过。
2. 三种计价预期分别断言，互不替代：
   - 免费：2026-10-06 07:13 UTC 起订阅或未知路由的 guardian 调用为 $0、`free_activity`，并从额度样本中排除；
     另断言免费与响应事实的交叉用例：金额 $0、`free_activity`、额度样本排除与计价方案都与没有 `response_fact` 时相同；
   - 已证身份且有费率：F-PRICING-1 的 E1、E2，F-PRICING-3 的 P3–P6、P9，以及单元级的单笔 `response_fact`；
   - 已证身份但缺费率：单元级的 `fixture-unlisted-model`，原因 `model_unresolved`。

   生产身份表下，没有 `response_fact` 且免费政策不适用的 `codex-auto-review` 调用为 `model_mapping_unproven`。
   已证身份但缺费率与未知标签（`fixture-mystery-model`）原因码相同，三端文案按 R1 的表分别断言：前者写出目标模型名，后者不说模型已确认。
3. 用同一份 F-PRICING-1 渲染并核对以下四处，每处都要能看到已映射调用的依据（含适用渠道），以及未计价部分和原因：
   - CLI 文本：调用明细的 `MODEL MAPPING`，`usage stats` 与 `usage summary` 的 `MAPPED`、`UNPRICED` 行；
   - CLI JSON：`model_resolution`，两个报告相同的 `mapped_models` 与 `unpriced_models`；
   - 菜单栏：归因页悬停和主金额说明；
   - Widget：
     - 大号便签同时读出 `acme-route-alias` 的映射依据（含「官方 API key」）与它其余 1 次的原因，以及 `codex-auto-review` 的原因；
     - 中号覆盖 60%，标签为「映射 1 · 未计价 2」；
     - 小号保持现有范围，不显示覆盖与依据。

   再用 F-PRICING-3 核对：菜单栏悬停的两段映射与跨年日期；Widget 中号「映射 2 · 未计价 3」、大号的行数预算与「另有」行；
   完整变体的 Widget 信息底色、两个目标各自成行、中号省略「未计价 0」。
   菜单栏与 Widget 用固定时钟的夹具快照，在原生隔离宿主上检查。
4. 在真实数据的新隔离副本上（不接触真实状态目录），改动前后各算一次 `codex-auto-review` 事件，按以下维度分类计数：
   - 调用时刻相对 2026-10-06 07:13 UTC；
   - 可证路由（端点与凭据渠道）；
   - 免费政策是否适用；
   - 有无 `response_fact`；
   - 改动前的计价结果与原因。

   核对：
   - 只有「`model_unresolved`、没有身份依据、免费政策不适用」这一类的原因改为 `model_mapping_unproven`；
   - 每一类的已计价数量、金额与额度样本资格都与改动前相同；
   - 出现任何其他差异都作为缺陷报告，不以预期代替测量；
   - 测量结果写入验收记录，并与上文 2026-12-06 的已有观察对照。

### 成员 B

1. 用 F-PRICING-2 逐场景断言 `price status` 的文本与 JSON、报告的警告行与 JSON，以及 doctor 检查行。
   最近一次失败是否写明，在 `price status`、`doctor` 与健康页按 R10 的同一条规则断言，包括时刻异常与失败没有时刻两种情形。
   两个时刻缺失场景的 `price status`（文本与 JSON）断言现有报错与非零退出码，时效在 quick 与 full `doctor` 的检查行上断言。
   只缺年龄依据而可以正常计价的「时效未知」画面、文案与失败附段只作纯函数与渲染器的单元样板，不作为任何正常命令或应用的
   输出证据。
2. 阈值边界：距最近一次确认经过 720 小时整为 `current`，720 小时加 1 纳秒为 `stale`。
3. 时区与夏令时：在 `America/Los_Angeles` 时区跨越 2026-11-01 回拨的场景里，天数按经过的小时数计算；
   文本同时写出本地的绝对时刻。
4. 使用替身 HTTP：
   - 下载成功、内容相同时，确认时刻更新；
   - 下载失败时，目录不变，最近一次尝试记为失败；
   - 文件导入不调用 HTTP 客户端。
5. 只读：查看路径注入的 HTTP 客户端一旦被调用就测试失败。这些路径包括 `price status`、三个报告、
   `doctor` 和桌面快照的构建与读取。
6. 健康页（在原生隔离宿主上检查）：
   - 十三个场景的状态、代码、原因、天数与文案都与 F-PRICING-2 一致：
     - 过期（确切、更新失败、下限）；
     - 未过期时更新失败、恰好 1 天时更新失败、失败没有时刻、只有下限时更新失败；
     - 已发布快照跨阈值；
     - 时刻缺失、时刻缺失且更新失败、时刻晚于本机、首次出现晚于本机且更新失败；
     - 恢复正常；
   - 只有 `stale`、`unknown` 点小点，所有场景都不出提示条；
   - 时刻缺失与时刻晚于本机各有专用原因与文案，都不显示天数；同时有更新失败时，原因不变，失败说明另起一段；
     下限措辞是「没有在线确认记录」；
   - 失败时刻按本机时区写出时区缩写，不同年时写出年份；没有可用时刻时写「时刻未记录」；
   - 不满 1 天、恰好 1 天的措辞；正常但有失败说明的行，下一步说成功后失败说明消失；每个展开的行都有只读说明；
   - 下载成功后，下一次快照构建恢复正常；
   - 同一当地日内的已发布快照越过阈值（同日读取跨阈值）：读取返回这份快照，行级重判只用行内信息，结果与同一时刻重建相同；
     跨当地日（已发布快照跨阈值）：旧窗口的快照失效，经当日引导构建与随后的正常刷新，最终与同一候选、同一输入时刻的重建相同；
   - 两个时刻缺失场景按 R12「目录损坏时的桌面」验收：已有发布时核对发布不变、过期标记、上次金额、健康页的时效行与刷新失败
     提示；没有发布时核对首次刷新失败；之后再刷新仍失败时发布不变。原型标本只是这一状态的设计参照，真实截图在原生验收中取得；
   - 中英文的检查名与原因都已本地化。
7. 目录损坏用真实可达的损坏验收（原生验收与命令验收）：
   - 当前目录损坏：R9 获准的两项情形，即当前用户目录的 `effective_from` 无法解析、没有确认记录，最近一次失败没有或有；
   - 历史目录损坏、历史模型行损坏：当前目录 A 可以确认时，时效按 A 计算，不是时刻缺失；现有入口照旧报错；
   - 自动化测试另断言：激活设置指向没有模型价格的目录 A 时，A 不取代现有规则会选中的目录 B，时效按 B 计算；当前目录的费率或
     别名 JSON 损坏时，时效按真实依据计算，不归为单纯的时刻缺失。

## 交接

- Guardian 父侧 `raw_response_completed.guardian` 记录的解析、归位与按响应去重由既有缺陷
  `ad-bug-codex-subagent-rollout-attribution` 及会话树专题 `codex-session-tree-attribution` 承担（非目标第 2 条），本专题不另建任务。
- `codex-auto-review` 的已证实区间只能在出现覆盖时段与渠道的 `scoped_vendor_identity` 时追加，只改数据，不改代码。
  `response_fact` 只作用于它所在的单笔响应，不追加区间。
