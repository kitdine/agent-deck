---
status: historical
retired: 2026-12-16
created: 2026-12-08
updated: 2026-12-09
---

# CLI：计价依据与价目表时效

设计阶段为**终版阶段**，已与第 10 轮评审通过的定稿 [architecture.md](../architecture.md) 对齐；需求见 [requirements.md](../requirements.md)。
CLI 文案只有英文，与现有 `pricing_text.go` 一致。标本是逐字符的终端输出：

- 「改动前」部分是实际命令的输出；
- 「改动后」部分是设计稿，逐字符取自共享原型：映射与时效标本来自 `prototype/src/pricingCli.js`，
  `doctor` 检查行由 `prototype/src/priceFreshnessHealth.js` 的 `priceDoctorText` 生成，与健康页同一份行数据、同一套文案。
  原型入口为 `preview.html?surface=cli&pricingCli=1`（「计价」页签），健康行在「恢复」页签选择 `price*` 状态。
- 「改动后」的每段文本都由紧随其后的 JSON 经同一组渲染函数生成，`src/pricingCli.test.js` 逐项断言文本可以从 JSON 复算。

修订记录：回应需求评审 Round 1 的 CARP-R1-F2 至 F4、Round 2 的 CARP-R2-F1 至 F5、Round 3 的 CARP-R3-F1 至 F3 与 CARP-R2-F2，
本文框架评审 Round 1 的 CARP-CLI-R1-F1 至 F4，以及框架复评 Round 2 的 CARP-CLI-R2-F1（单笔响应事实缺价时，明细与汇总都写出
已证目标及其缺价，与未知标签区分）。架构评审 Round 1 的 CARP-ARCH-R1-F2（凭据只认明写证据）、F5（文件导入内置快照的相同字节）
与 F6（映射组三分计数、真实起点排序、「其余」原因只取没经映射的调用）在本文的可见部分也已同步。
本轮回应界面复评 Round 3 的 CARP-CLI-R3-F1（没有模型名的用量在两个报告中写 `(no model)`，`doctor --full` 的
`model_not_recorded` 仍独立成行），跨阈值的 `doctor` 标本区分跨日重建与同日行内重判。
本轮按兼容修复请求回应界面复评 Round 4 的 CARP-CLI-R4-F1 至 F4：`usage summary` 的标本命令用位置参数 `daily`；`doctor`
头部按主线 `renderDoctorText` 只写非零的 `count`；撤销上一稿为目录时刻无法解析新增的 `catalog_error`、
`price_catalog_invalid` 与 full 模式省略诊断，费率目录真损坏时保持基线（architecture.md §B2「四种情形」）；两个跨阈值例子
写明各自的输入。
本轮按用户 2026-12-08 的决定「保留现有报错（推荐）。调整两项原生验收和截图，用单元测试覆盖单独的"时效未知"文案。」修订：
目录损坏时写出 `price status` 文本与 JSON 的现有报错与退出码 1；只缺年龄依据的 `price status` 画面只是渲染器单元样板，
原型「计价」页签不再给它们加命令提示符；`doctor` 的两个时刻缺失例子写出随后的现有错误行。其余标本不变。
终版阶段按终版对齐评审 Round 8 的 CAP-UXCLI-FA-F1 至 F3 修订：声明终版阶段，文末写明「改动后」标本作为实现期的逐字符期望；
登记 `usage stats` 的 `--top` 帮助文本改动；写明成员 A 两个 JSON 字段的位置与省略条件。标本与原型不变。

## 「改动前」标本的来源

以下输出取自 2026-12-08 在工作区 HEAD `3f5530da` 上构建的开发版：

- 使用临时 `HOME` 和 `--state-dir`，均在会话临时目录中，不接触任何真实状态。
- 环境设置为 `TZ=UTC`、`NO_COLOR=1`、`COLUMNS=110`。
- 夹具为三条合成 Codex rollout：2026-04-25 的 guardian `codex-auto-review`、2026-08-10 的 guardian
  `codex-auto-review`、2026-04-25 的 `gpt-5.4`。每条输入 10,000（其中缓存 8,000），输出 500。
- 依次执行 `usage scan`、`session show <id> --tokens`、`usage stats --period all --no-scan`、
  `price status`、`price list gpt-5.4`。

```text
INVOCATION #1
  EVENT AT          2026-04-25 10:00:00 UTC
  MODEL             codex-auto-review
  PRIMARY TOKENS    input 10,000 · cached input 8,000 · output 500
  CACHE TOKENS      read 0 · create 0 · write 5m 0 · write 1h 0 · cache write 0
  COST              Unavailable
  UNPRICED          codex-auto-review
  OBSERVED MODEL    codex-auto-review
  EXECUTED TIER     Standard
  CONTEXT TIER      Standard
  BILLING PATH      Unverified · Unattributed attribution
  PLAN STATUS       Unknown
```

```text
codex-auto-review       ████████████████████████············  66.7%
TOKENS      21.0K  COST  unavailable  STATUS  UNPRICED  SESSIONS      2
...
UNPRICED codex-auto-review
```

```json
"unpriced_models": [{"client": "codex", "model": "codex-auto-review", "missing_components": ["model_unresolved"]}]
```

```text
+-----------+--------+------------+
| STATUS    | MODELS | COMPONENTS |
+-----------+--------+------------+
| available | 312    | 1302       |
+-----------+--------+------------+

bundled-models-dev-g26138d4ec2be · 80 tariff rules · f48c559e…
+----------------------------------+--------------------+---------------------------+--------+------------+
| VERSION                          | SOURCE             | EFFECTIVE (Asia/Shanghai) | MODELS | COMPONENTS |
+----------------------------------+--------------------+---------------------------+--------+------------+
| bundled-models-dev-g26138d4ec2be | bundled_models_dev | 2026-11-30 22:26:17       | 254    | 1114       |
+----------------------------------+--------------------+---------------------------+--------+------------+
```

`price status` 的 JSON 中 `retrieved_at` 等于 `effective_from`，值为 `2026-11-30T14:26:17Z`，没有时效字段。
`doctor` 没有价目表时效检查。

## 成员 A：计价依据与未计价原因（F-PRICING-1）

时钟 `2026-08-18T12:00:00Z`。只有夹具身份表含 `acme-route-alias`，其已证实区间为
`[2026-08-12T00:00:00Z, 2026-08-18T06:00:00Z)` → `gpt-5.4`，范围是「端点已证为官方、凭据为 API key」。
生产条目 `codex-auto-review` 没有已证实区间。判断顺序、可证路由与三种计价预期见 requirements.md R1。

### 调用明细（`session show <id> --tokens`、交互式会话查看器的 TOKENS 区）

新增 `MODEL MAPPING` 字段，放在 `OBSERVED MODEL` 与 `PRICED MODEL` 之后，只在 JSON 带 `model_resolution` 时出现。
已映射时写明适用路由与区间，`PRICE RULE` 行追加区间 ID 与来源。`client_named_model`（例如 E5 的 `gpt-5.4`）
的输出与现在逐字节相同。

`BILLING PATH` 是现有字段，本专题不改：`api_key` 渠道一律写 `Official API key`，其后的 `… attribution` 是路由归因质量。
凭据是 API key 不等于端点已证为官方；端点是否可证看 `MODEL MAPPING` 与 JSON 的 `route.endpoint`。反过来，
`BILLING PATH` 写 `Personal subscription` 也不等于凭据已证：现有计费会凭 ChatGPT 登录标记或官方精确路由推定个人订阅，
身份层只认请求事实里明写的凭据，写在 `route.channel`（architecture.md §A2）。

E1，区间内、端点已证官方、凭据为 API key，已映射：

```text
INVOCATION #1
  EVENT AT          2026-08-18 02:00:00 UTC
  MODEL             acme-route-alias
  PRIMARY TOKENS    input 10,000 · cached input 8,000 · output 500
  CACHE TOKENS      read 0 · create 0 · write 5m 0 · write 1h 0 · cache write 0
  COST              USD 0.01
  OBSERVED MODEL    acme-route-alias
  PRICED MODEL      gpt-5.4
  MODEL MAPPING     Confirmed alias · acme-route-alias → gpt-5.4 · official API key route · 2026-08-12 00:00:00 UTC to 2026-08-18 06:00:00 UTC
                    fixture.acme-route-alias.gpt-5.4 · https://example.invalid/fixture-vendor-statement
  EXECUTED TIER     Standard
  CONTEXT TIER      Standard
  BILLING PATH      Official API key · Exact attribution
  PLAN STATUS       Metered
  INPUT             2000 × 2.5 / 1M = <$0.01 · catalog.gpt-5.4 · https://models.dev/api.json
  CACHE READ        8000 × 0.25 / 1M = <$0.01 · catalog.gpt-5.4 · https://models.dev/api.json
  OUTPUT            500 × 15 / 1M = <$0.01 · catalog.gpt-5.4 · https://models.dev/api.json
  PRICE RULE        fixture.acme-route-alias.gpt-5.4 · https://example.invalid/fixture-vendor-statement
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": "gpt-5.4",
  "model_resolution": {
    "state": "confirmed_alias",
    "evidence_class": "scoped_vendor_identity",
    "observed_model": "acme-route-alias",
    "resolved_model": "gpt-5.4",
    "rate_missing": false,
    "rule_id": "fixture.acme-route-alias.gpt-5.4",
    "effective_from": "2026-08-12T00:00:00Z",
    "effective_until": "2026-08-18T06:00:00Z",
    "scope": {
      "endpoint": "official",
      "include_channels": [
        "api_key"
      ]
    },
    "sources": [
      {
        "url": "https://example.invalid/fixture-vendor-statement",
        "revision": "fixture",
        "verified_on": "2026-08-18",
        "kind": "vendor_dated"
      }
    ],
    "route": {
      "endpoint": "official",
      "channel": "api_key",
      "attribution": "exact"
    }
  }
}
```

精确金额 `0.014500000` 在 JSON 的计价字段中可见，文本的两位小数写法沿用现有 `costText`。上面的 JSON 只摘录身份相关字段。

E3，同一路由，恰在区间终点（不含），未计价：

```text
INVOCATION #3
  EVENT AT          2026-08-18 06:00:00 UTC
  MODEL             acme-route-alias
  PRIMARY TOKENS    input 10,000 · cached input 8,000 · output 500
  CACHE TOKENS      read 0 · create 0 · write 5m 0 · write 1h 0 · cache write 0
  COST              Unavailable
  UNPRICED          acme-route-alias
  OBSERVED MODEL    acme-route-alias
  MODEL MAPPING     Display name · no confirmed interval for acme-route-alias covers this time
  EXECUTED TIER     Standard
  CONTEXT TIER      Standard
  BILLING PATH      Official API key · Exact attribution
  PLAN STATUS       Metered
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": null,
  "model_resolution": {
    "state": "display_name",
    "evidence_class": "unverifiable",
    "observed_model": "acme-route-alias",
    "resolved_model": null,
    "rule_id": null,
    "effective_from": null,
    "effective_until": null,
    "unproven_detail": "outside_interval",
    "route": {
      "endpoint": "official",
      "channel": "api_key",
      "attribution": "exact"
    }
  }
}
```

E4，生产条目 `codex-auto-review`，没有任何已证实区间：

```text
INVOCATION #1
  EVENT AT          2026-08-18 08:00:00 UTC
  MODEL             codex-auto-review
  PRIMARY TOKENS    input 10,000 · cached input 8,000 · output 500
  CACHE TOKENS      read 0 · create 0 · write 5m 0 · write 1h 0 · cache write 0
  COST              Unavailable
  UNPRICED          codex-auto-review
  OBSERVED MODEL    codex-auto-review
  MODEL MAPPING     Display name · no source confirms the model behind codex-auto-review
  EXECUTED TIER     Standard
  CONTEXT TIER      Standard
  BILLING PATH      Official API key · Exact attribution
  PLAN STATUS       Metered
```

```json
{
  "observed_model": "codex-auto-review",
  "priced_model": null,
  "model_resolution": {
    "state": "display_name",
    "evidence_class": "unverifiable",
    "observed_model": "codex-auto-review",
    "resolved_model": null,
    "rule_id": null,
    "effective_from": null,
    "effective_until": null,
    "unproven_detail": "no_interval",
    "route": {
      "endpoint": "official",
      "channel": "api_key",
      "attribution": "exact"
    },
    "public_statements": [
      {
        "publisher": "OpenAI",
        "url": "https://openai.com/safety-alignment/auto-review/",
        "published_on": "2026-04-30",
        "verified_on": "2026-12-08",
        "quote": "Auto-review uses GPT-5.4 Thinking (low reasoning)."
      },
      {
        "publisher": "OpenAI",
        "url": "https://x.com/OpenAI/status/2082878180478910571",
        "published_on": "2026-07-30",
        "verified_on": "2026-12-08",
        "quote": "We’re also upgrading Auto-review in the ChatGPT app and Codex CLI from GPT-5.4 to GPT-5.6 Luna."
      }
    ]
  }
}
```

单元级补充（不进入汇总与三端渲染）。下面四笔调用都在 `2026-08-18T03:00:00Z`，时刻落在区间内，但路由都不在区间范围内，
所以都不映射、不计价；只有端点已证为官方、凭据为 API key 的路由（E1 那样）才命中：

凭据是 API key，但路由归因不能证明端点是官方（负例）：

```text
INVOCATION #1
  EVENT AT          2026-08-18 03:00:00 UTC
  MODEL             acme-route-alias
  COST              Unavailable
  UNPRICED          acme-route-alias
  OBSERVED MODEL    acme-route-alias
  MODEL MAPPING     Display name · the interval at this time covers the official API key route; this call: API key, route not proven official (unattributed)
                    fixture.acme-route-alias.gpt-5.4 · https://example.invalid/fixture-vendor-statement
  BILLING PATH      Official API key · Unattributed attribution
  PLAN STATUS       Metered
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": null,
  "model_resolution": {
    "state": "display_name",
    "evidence_class": "unverifiable",
    "observed_model": "acme-route-alias",
    "resolved_model": null,
    "rule_id": "fixture.acme-route-alias.gpt-5.4",
    "effective_from": null,
    "effective_until": null,
    "unproven_detail": "route_not_covered",
    "route": {
      "endpoint": null,
      "channel": "api_key",
      "attribution": "unattributed"
    },
    "scope": {
      "endpoint": "official",
      "include_channels": [
        "api_key"
      ]
    },
    "sources": [
      {
        "url": "https://example.invalid/fixture-vendor-statement",
        "revision": "fixture",
        "verified_on": "2026-08-18",
        "kind": "vendor_dated"
      }
    ]
  }
}
```

第三方路由（负例）：

```text
INVOCATION #1
  EVENT AT          2026-08-18 03:00:00 UTC
  MODEL             acme-route-alias
  COST              Unavailable
  UNPRICED          acme-route-alias
  OBSERVED MODEL    acme-route-alias
  MODEL MAPPING     Display name · the interval at this time covers the official API key route; this call: third-party route
                    fixture.acme-route-alias.gpt-5.4 · https://example.invalid/fixture-vendor-statement
  BILLING PATH      Third-party route · Exact attribution
  PLAN STATUS       Metered
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": null,
  "model_resolution": {
    "state": "display_name",
    "evidence_class": "unverifiable",
    "observed_model": "acme-route-alias",
    "resolved_model": null,
    "rule_id": "fixture.acme-route-alias.gpt-5.4",
    "effective_from": null,
    "effective_until": null,
    "unproven_detail": "route_not_covered",
    "route": {
      "endpoint": "third_party",
      "channel": "third_party",
      "attribution": "exact"
    },
    "scope": {
      "endpoint": "official",
      "include_channels": [
        "api_key"
      ]
    },
    "sources": [
      {
        "url": "https://example.invalid/fixture-vendor-statement",
        "revision": "fixture",
        "verified_on": "2026-08-18",
        "kind": "vendor_dated"
      }
    ]
  }
}
```

凭据与端点都不可证（负例）：

```text
INVOCATION #1
  EVENT AT          2026-08-18 03:00:00 UTC
  MODEL             acme-route-alias
  COST              Unavailable
  UNPRICED          acme-route-alias
  OBSERVED MODEL    acme-route-alias
  MODEL MAPPING     Display name · the interval at this time covers the official API key route; this call: route not proven official (unattributed)
                    fixture.acme-route-alias.gpt-5.4 · https://example.invalid/fixture-vendor-statement
  BILLING PATH      Unverified · Unattributed attribution
  PLAN STATUS       Unknown
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": null,
  "model_resolution": {
    "state": "display_name",
    "evidence_class": "unverifiable",
    "observed_model": "acme-route-alias",
    "resolved_model": null,
    "rule_id": "fixture.acme-route-alias.gpt-5.4",
    "effective_from": null,
    "effective_until": null,
    "unproven_detail": "route_not_covered",
    "route": {
      "endpoint": null,
      "channel": null,
      "attribution": "unattributed"
    },
    "scope": {
      "endpoint": "official",
      "include_channels": [
        "api_key"
      ]
    },
    "sources": [
      {
        "url": "https://example.invalid/fixture-vendor-statement",
        "revision": "fixture",
        "verified_on": "2026-08-18",
        "kind": "vendor_dated"
      }
    ]
  }
}
```

端点已证为官方，但凭据是个人订阅，不在区间范围内（负例）：

```text
INVOCATION #1
  EVENT AT          2026-08-18 03:00:00 UTC
  MODEL             acme-route-alias
  COST              Unavailable
  UNPRICED          acme-route-alias
  OBSERVED MODEL    acme-route-alias
  MODEL MAPPING     Display name · the interval at this time covers the official API key route; this call: official personal subscription route
                    fixture.acme-route-alias.gpt-5.4 · https://example.invalid/fixture-vendor-statement
  BILLING PATH      Personal subscription · Exact attribution
  PLAN STATUS       Included
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": null,
  "model_resolution": {
    "state": "display_name",
    "evidence_class": "unverifiable",
    "observed_model": "acme-route-alias",
    "resolved_model": null,
    "rule_id": "fixture.acme-route-alias.gpt-5.4",
    "effective_from": null,
    "effective_until": null,
    "unproven_detail": "route_not_covered",
    "route": {
      "endpoint": "official",
      "channel": "personal_subscription",
      "attribution": "exact"
    },
    "scope": {
      "endpoint": "official",
      "include_channels": [
        "api_key"
      ]
    },
    "sources": [
      {
        "url": "https://example.invalid/fixture-vendor-statement",
        "revision": "fixture",
        "verified_on": "2026-08-18",
        "kind": "vendor_dated"
      }
    ]
  }
}
```

端点已证为官方，但请求事实里没有凭据（负例）：计费照旧推定为个人订阅，`BILLING PATH` 与 `PLAN STATUS` 不变；身份层
不把推定当凭据，`route.channel` 为 `null`，区间不命中。与上一笔的结论相同，说明不同：

```text
INVOCATION #1
  EVENT AT          2026-08-18 03:00:00 UTC
  MODEL             acme-route-alias
  COST              Unavailable
  UNPRICED          acme-route-alias
  OBSERVED MODEL    acme-route-alias
  MODEL MAPPING     Display name · the interval at this time covers the official API key route; this call: official endpoint, credential not proven (exact)
                    fixture.acme-route-alias.gpt-5.4 · https://example.invalid/fixture-vendor-statement
  BILLING PATH      Personal subscription · Exact attribution
  PLAN STATUS       Included
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": null,
  "model_resolution": {
    "state": "display_name",
    "evidence_class": "unverifiable",
    "observed_model": "acme-route-alias",
    "resolved_model": null,
    "rule_id": "fixture.acme-route-alias.gpt-5.4",
    "effective_from": null,
    "effective_until": null,
    "unproven_detail": "route_not_covered",
    "route": {
      "endpoint": "official",
      "channel": null,
      "attribution": "exact"
    },
    "scope": {
      "endpoint": "official",
      "include_channels": [
        "api_key"
      ]
    },
    "sources": [
      {
        "url": "https://example.invalid/fixture-vendor-statement",
        "revision": "fixture",
        "verified_on": "2026-08-18",
        "kind": "vendor_dated"
      }
    ]
  }
}
```

身份已证实、但目标模型没有费率：

```text
INVOCATION #1
  EVENT AT          2026-08-18 04:00:00 UTC
  MODEL             acme-route-alias
  COST              Unavailable
  UNPRICED          acme-route-alias
  OBSERVED MODEL    acme-route-alias
  PRICED MODEL      fixture-unlisted-model
  MODEL MAPPING     Confirmed alias · acme-route-alias → fixture-unlisted-model · official API key route · 2026-08-12 00:00:00 UTC to 2026-08-18 06:00:00 UTC · no price for fixture-unlisted-model
                    fixture.acme-route-alias.fixture-unlisted-model · https://example.invalid/fixture-vendor-statement
  BILLING PATH      Official API key · Exact attribution
  PLAN STATUS       Metered
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": "fixture-unlisted-model",
  "model_resolution": {
    "state": "confirmed_alias",
    "evidence_class": "scoped_vendor_identity",
    "observed_model": "acme-route-alias",
    "resolved_model": "fixture-unlisted-model",
    "rate_missing": true,
    "rule_id": "fixture.acme-route-alias.fixture-unlisted-model",
    "effective_from": "2026-08-12T00:00:00Z",
    "effective_until": "2026-08-18T06:00:00Z",
    "scope": {
      "endpoint": "official",
      "include_channels": [
        "api_key"
      ]
    },
    "sources": [
      {
        "url": "https://example.invalid/fixture-vendor-statement",
        "revision": "fixture",
        "verified_on": "2026-08-18",
        "kind": "vendor_dated"
      }
    ],
    "route": {
      "endpoint": "official",
      "channel": "api_key",
      "attribution": "exact"
    }
  }
}
```

身份表与目录都不认得的标签（与现有未知模型相同，不显示 `MODEL MAPPING`，不说模型已确认）：

```text
INVOCATION #1
  EVENT AT          2026-08-18 04:30:00 UTC
  MODEL             fixture-mystery-model
  COST              Unavailable
  UNPRICED          fixture-mystery-model
  OBSERVED MODEL    fixture-mystery-model
  BILLING PATH      Official API key · Exact attribution
  PLAN STATUS       Metered
```

```json
{
  "observed_model": "fixture-mystery-model",
  "priced_model": null
}
```

单笔响应事实：

```text
INVOCATION #1
  EVENT AT          2026-08-18 10:00:00 UTC
  MODEL             acme-route-alias
  COST              USD 0.01
  OBSERVED MODEL    acme-route-alias
  PRICED MODEL      gpt-5.4
  MODEL MAPPING     Response fact · acme-route-alias → gpt-5.4 · this response only
  BILLING PATH      Official API key · Exact attribution
  PLAN STATUS       Metered
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": "gpt-5.4",
  "model_resolution": {
    "state": "response_fact",
    "evidence_class": "response_fact",
    "observed_model": "acme-route-alias",
    "resolved_model": "gpt-5.4",
    "rate_missing": false,
    "rule_id": null,
    "effective_from": null,
    "effective_until": null,
    "route": {
      "endpoint": "official",
      "channel": "api_key",
      "attribution": "exact"
    }
  }
}
```

单笔响应事实，目标在目录中没有价格（区间外、不涉及身份表）：明细写出已证目标与缺价，`PRICED MODEL` 是目标，
不写成未知模型；汇总见下文的 `summary-response-fact`。与上面「身份表与目录都不认得的标签」对照：

```text
INVOCATION #1
  EVENT AT          2026-08-18 10:30:00 UTC
  MODEL             acme-route-alias
  COST              Unavailable
  UNPRICED          acme-route-alias
  OBSERVED MODEL    acme-route-alias
  PRICED MODEL      fixture-unlisted-model
  MODEL MAPPING     Response fact · acme-route-alias → fixture-unlisted-model · this response only · no price for fixture-unlisted-model
  BILLING PATH      Official API key · Exact attribution
  PLAN STATUS       Metered
```

```json
{
  "observed_model": "acme-route-alias",
  "priced_model": "fixture-unlisted-model",
  "model_resolution": {
    "state": "response_fact",
    "evidence_class": "response_fact",
    "observed_model": "acme-route-alias",
    "resolved_model": "fixture-unlisted-model",
    "rate_missing": true,
    "rule_id": null,
    "effective_from": null,
    "effective_until": null,
    "route": {
      "endpoint": "official",
      "channel": "api_key",
      "attribution": "exact"
    }
  }
}
```

免费政策与响应事实交叉（时钟 `2026-10-07T00:00:00Z`，个人订阅，原始标签 `codex-auto-review`，没有活动标记，
带 `response_fact` 为 `gpt-5.4`）：免费识别看原始标签，所以仍是 $0、`free_activity`、排除出额度样本，不显示 `MODEL MAPPING`：

```text
INVOCATION #1
  EVENT AT          2026-10-07 00:00:00 UTC
  MODEL             codex-auto-review
  COST              USD 0.00
  OBSERVED MODEL    codex-auto-review
  PRICED MODEL      gpt-5.4
  BILLING PATH      Personal subscription · Exact attribution
  PLAN STATUS       Auto-review · No extra charge · No quota used · openai.codex.guardian.free.2026-10-06
```

```json
{
  "observed_model": "codex-auto-review",
  "priced_model": "gpt-5.4"
}
```

`MODEL MAPPING` 的全部句式（由 `modelMappingLines` 按 `model_resolution` 生成）：

| 情形 | `model_resolution` | 句子 | 原因码 |
| --- | --- | --- | --- |
| 已证身份且有费率 | `state=confirmed_alias`、`rate_missing=false` | `Confirmed alias · <label> → <model> · <scope route> · <from> to <until>`，续行为区间 ID 与来源 | — |
| 已证身份但缺费率 | `state=confirmed_alias`、`rate_missing=true` | 同上，末尾加 `· no price for <model>` | `model_unresolved` |
| 条目没有任何已证实区间 | `unproven_detail=no_interval` | `Display name · no source confirms the model behind <label>` | `model_mapping_unproven` |
| 时刻不在任何区间内 | `unproven_detail=outside_interval` | `Display name · no confirmed interval for <label> covers this time` | `model_mapping_unproven` |
| 时刻在区间内，但这笔调用的路由不在范围内 | `unproven_detail=route_not_covered` | `Display name · the interval at this time covers the <scope route>; this call: <call route>`，续行为区间 ID 与来源 | `model_mapping_unproven` |
| 单笔响应事实 | `state=response_fact`、`rate_missing=false` | `Response fact · <label> → <model> · this response only` | — |
| 单笔响应事实但缺费率 | `state=response_fact`、`rate_missing=true` | 同上，末尾加 `· no price for <model>` | `model_unresolved` |
| 实验 ID | `state=experimental` | `Experimental ID · the vendor publishes no price for <label>` | `model_experimental` |

`<call route>` 由 `route` 生成：端点已证官方且有凭据证据写 `official <credential> route`；端点已证官方但没有凭据证据写
`official endpoint, credential not proven (<attribution>)`；第三方写 `third-party route`；端点未证写
`<credential>, route not proven official (<attribution>)`，凭据也不可证时省略凭据。
`<scope route>` 与菜单栏同一词表：`official API key route`，多个渠道时按 `API key`、`personal subscription`、`Enterprise USD` 的次序列出并写 `routes`。

### `usage stats` 与 `usage summary`

两个报告用**同一份** DTO 和同一组渲染函数：

- `mapped_models[]`：每个映射组一项（architecture.md §A3）：`client`、`model`（观测名）、`evidence_class`、`resolved_model`、
  `rule_id`、`effective_from`、`effective_until`、`scope`（`endpoint`、`include_channels`）、`calls`、`priced_calls`、
  `rate_missing_calls`。单笔响应事实组的 `rule_id`、`effective_*`、`scope` 为 `null`。次序：按 `model`；同一 `model` 内区间组按
  `effective_from` 的 instant、再按 `resolved_model`，响应事实组排在区间组之后。没有映射时为空数组。
- `unpriced_models[]`：`client`、`model`、`missing_components`，沿用 `usage stats` 现有的类型与次序（`client`、`model` 升序）；
  新增 `unmapped_unpriced_calls` 与 `unmapped_reasons`，只统计该模型没经任何映射组解释、仍未计价的调用。`usage summary` 新增同名字段。
- 组内恒等式：`calls = priced_calls + rate_missing_calls + 其余`，「其余」是缺其他价格组件的调用。
- 文本次序固定：先逐项输出 `MAPPED`，每项一行；再输出一行 `UNPRICED`。`usage stats` 在覆盖区块末尾，
  `usage summary` 在 `COST` 之后。窄终端时按现有规则折到续行，不截断目标模型名。
- `UNPRICED` 行不截断（按用户 2026-12-09 的决定）：始终列出 `unpriced_models[]` 的全部模型，为空时不输出这一行（沿用主线
  `usage_stats_layout.go:373-375` 与 `pricing_text.go:64`），按终端宽度折到续行，不受 `--top` 影响，与主线 `usage summary`
  在 `COST` 之后、由 `Summary.Pricing.UnpricedModels` 生成的 `UNPRICED` 行一样；`usage summary` 的那一行由新行取代。
  `usage summary` 没有 `Summary.Pricing` 的分支只有测试中的合成报告走到（主线 `internal/usage/usage.go:3044` 总会写入），
  不在本次范围：保持主线现状，不输出 `MAPPED` 与新的 `UNPRICED` 行。`usage stats` 的覆盖区块在主线 `782fbcbd` 的
  `usage_stats_layout.go:371-401` 有两个渲染分支：
  - 有 `Totals.Pricing`：生产输出总走这一支（主线 `internal/usage/usage.go:4180` 总会写入）。主线区块只有一行由
    `Totals.Pricing.UnpricedModels` 生成、同样不截断的 `UNPRICED`，没有 `UNPRICED MODELS` 列表；改动后区块是 `MAPPED` 行
    加新的 `UNPRICED` 行，新行取代主线那一行。
  - 没有 `Totals.Pricing`：目前只有测试中的合成报告走到。`COVERAGE` 标题、`PRICED`、`UNPRICED <N> events` 与
    `UNPRICED MODELS` 列表照旧，列表仍按默认 12 条和 `--top` 截断，页脚只计列表，例如省略一条时是 `+1 more unpriced model in JSON`，两条时是 `+2 more unpriced models in JSON`。
    `MAPPED` 行与新的 `UNPRICED` 行接在列表与页脚之后，位于区块末尾；被列表截掉的模型仍列在新的 `UNPRICED` 行里。
- `usage stats` 的 `--top` 帮助文本随之改写（tasks.md 任务 #3）：只指 `UNPRICED MODELS` 列表，并写明 `UNPRICED` 行不受它影响；
  其余标志的说明不变。帮助文本不是原型标本，改后全文以任务 #3 为准。主线 `782fbcbd` 的 `cmd/agentdeck/main.go:4344`：

  ```text
  Text-list cap for MODELS/PROVIDERS/UNPRICED/per-model CACHE/cache sessions: unset keeps each section's default cap, 0 shows every row, N overrides the cap to N. TREND and CLIENTS are unaffected; --format json always has every row.
  ```

  改后：

  ```text
  Text-list cap for MODELS/PROVIDERS/UNPRICED MODELS/per-model CACHE/cache sessions: unset keeps each section's default cap, 0 shows every row, N overrides the cap to N. TREND, CLIENTS and the UNPRICED line are unaffected; --format json always has every row.
  ```

- `MAPPED` 行：区间组写 `<model> → <resolved_model> · <N calls> · <scope route> · <from> to <until> · <rule_id>`，
  响应事实组写 `<model> → <resolved_model> · <N calls> · response fact, per response`。其后按组内计数追加：
  `rate_missing_calls` 等于 `calls` 时 `· no price for <resolved_model>`，介于 0 与 `calls` 之间时
  `· <m> without a price for <resolved_model>`；缺其他价格组件的调用数大于 0 时再加 `· <r> with other components unpriced`。
- 模型行仍按**观测名**排列，不拆行。同一标签部分调用已映射、部分未计价时，STATUS 为 `PARTIAL`，COST 为 `≈$x`，沿用现有写法。

```text
MODELS ─────────────────────────────────────────────────────────────
acme-route-alias        ██████████████████████··············  60.0%
TOKENS      31.5K  COST       ≈$0.03  STATUS   PARTIAL  SESSIONS      1
codex-auto-review       ███████·····························  20.0%
TOKENS      10.5K  COST  unavailable  STATUS  UNPRICED  SESSIONS      1
gpt-5.4                 ███████·····························  20.0%
TOKENS      10.5K  COST        $0.01  STATUS    PRICED  SESSIONS      1
…
MAPPED   acme-route-alias → gpt-5.4 · 2 calls · official API key route · 2026-08-12 00:00:00 UTC to 2026-08-18 06:00:00 UTC · fixture.acme-route-alias.gpt-5.4
UNPRICED acme-route-alias (model not confirmed), codex-auto-review (model not confirmed)
```

```text
📊 USAGE SUMMARY
COST                     ≈$0.04
MAPPED                   acme-route-alias → gpt-5.4 · 2 calls · official API key route · 2026-08-12 00:00:00 UTC to 2026-08-18 06:00:00 UTC · fixture.acme-route-alias.gpt-5.4
UNPRICED                 acme-route-alias (model not confirmed), codex-auto-review (model not confirmed)
EVENTS                   5
EXACT ATTRIBUTION        4
ESTIMATED ATTRIBUTION    0
UNATTRIBUTED ATTRIBUTION 1
WARNINGS                 -
…
```

两个报告的 JSON 摘录相同：

```json
{
  "mapped_models": [
    {
      "client": "codex",
      "model": "acme-route-alias",
      "evidence_class": "scoped_vendor_identity",
      "rate_missing_calls": 0,
      "resolved_model": "gpt-5.4",
      "rule_id": "fixture.acme-route-alias.gpt-5.4",
      "effective_from": "2026-08-12T00:00:00Z",
      "effective_until": "2026-08-18T06:00:00Z",
      "scope": {
        "endpoint": "official",
        "include_channels": [
          "api_key"
        ]
      },
      "calls": 2,
      "priced_calls": 2
    }
  ],
  "unpriced_models": [
    {
      "client": "codex",
      "model": "acme-route-alias",
      "missing_components": [
        "model_mapping_unproven"
      ],
      "unmapped_unpriced_calls": 1,
      "unmapped_reasons": [
        "model_mapping_unproven"
      ]
    },
    {
      "client": "codex",
      "model": "codex-auto-review",
      "missing_components": [
        "model_mapping_unproven"
      ],
      "unmapped_unpriced_calls": 1,
      "unmapped_reasons": [
        "model_mapping_unproven"
      ]
    }
  ]
}
```

架构夹具 A3-SPLIT（时钟 `2027-01-02T12:00:00Z`）：同一标签同一天相接的两段区间，第二段的目标在 10:00 才有价格，组内 1 次缺价、
1 次有价；另有 1 次路由未证。数据中第二段写在前面，DTO 与文本按真实起点排列；`UNPRICED` 的原因只来自没经映射的那 1 次，
组内缺价由 `MAPPED` 行说明。菜单栏与 Widget 用同一夹具，三端计数与次序相同（`src/pricingCli.test.js`）：

```text
MODELS ─────────────────────────────────────────────────────────────
split-alias             ████████████████████████████████████ 100.0%
TOKENS      42.0K  COST       ≈$0.02  STATUS   PARTIAL  SESSIONS      1
…
MAPPED   split-alias → gpt-5.4 · 1 call · official API key route · 2027-01-02 00:00:00 UTC to 2027-01-02 09:00:00 UTC · fixture.split-alias.gpt-5.4
MAPPED   split-alias → fixture-late-model · 2 calls · official API key route · 2027-01-02 09:00:00 UTC to 2027-01-09 00:00:00 UTC · fixture.split-alias.fixture-late-model · 1 without a price for fixture-late-model
UNPRICED split-alias (model not confirmed)
```

```json
{
  "mapped_models": [
    {
      "client": "codex",
      "model": "split-alias",
      "evidence_class": "scoped_vendor_identity",
      "rate_missing_calls": 0,
      "resolved_model": "gpt-5.4",
      "rule_id": "fixture.split-alias.gpt-5.4",
      "effective_from": "2027-01-02T00:00:00Z",
      "effective_until": "2027-01-02T09:00:00Z",
      "scope": {
        "endpoint": "official",
        "include_channels": [
          "api_key"
        ]
      },
      "calls": 1,
      "priced_calls": 1
    },
    {
      "client": "codex",
      "model": "split-alias",
      "evidence_class": "scoped_vendor_identity",
      "rate_missing_calls": 1,
      "resolved_model": "fixture-late-model",
      "rule_id": "fixture.split-alias.fixture-late-model",
      "effective_from": "2027-01-02T09:00:00Z",
      "effective_until": "2027-01-09T00:00:00Z",
      "scope": {
        "endpoint": "official",
        "include_channels": [
          "api_key"
        ]
      },
      "calls": 2,
      "priced_calls": 1
    }
  ],
  "unpriced_models": [
    {
      "client": "codex",
      "model": "split-alias",
      "missing_components": [
        "model_mapping_unproven",
        "model_unresolved"
      ],
      "unmapped_unpriced_calls": 1,
      "unmapped_reasons": [
        "model_mapping_unproven"
      ]
    }
  ]
}
```

单元级汇总（CARP-CLI-R2-F1）：同一时段只有一笔区间外的单笔响应事实 `acme-route-alias` → `fixture-unlisted-model`（目标缺价），
另有身份表与目录都不认得的 `fixture-mystery-model`。两者都写进 `UNPRICED`，短语不同：前者说已证目标缺价，后者说没有这个模型的价格。

```text
📊 USAGE SUMMARY
COST                     unavailable
MAPPED                   acme-route-alias → fixture-unlisted-model · 1 call · response fact, per response · no price for fixture-unlisted-model
UNPRICED                 acme-route-alias (confirmed model has no price), fixture-mystery-model (no price for this model)
EVENTS                   2
EXACT ATTRIBUTION        2
ESTIMATED ATTRIBUTION    0
UNATTRIBUTED ATTRIBUTION 0
WARNINGS                 -
…
```

```json
{
  "mapped_models": [
    {
      "client": "codex",
      "model": "acme-route-alias",
      "evidence_class": "response_fact",
      "resolved_model": "fixture-unlisted-model",
      "rule_id": null,
      "effective_from": null,
      "effective_until": null,
      "scope": null,
      "calls": 1,
      "priced_calls": 0,
      "rate_missing_calls": 1
    }
  ],
  "unpriced_models": [
    {
      "client": "codex",
      "model": "acme-route-alias",
      "missing_components": [
        "model_unresolved"
      ],
      "unmapped_unpriced_calls": 0,
      "unmapped_reasons": []
    },
    {
      "client": "codex",
      "model": "fixture-mystery-model",
      "missing_components": [
        "model_unresolved"
      ],
      "unmapped_unpriced_calls": 1,
      "unmapped_reasons": [
        "model_unresolved"
      ]
    }
  ]
}
```

没有模型名的用量（CARP-CLI-R3-F1，PR #122 的输入：`client=antigravity`、`model=""`、`missing_components=["output"]`）。
两个报告的 `UNPRICED` 行都沿用主线 `modelNotRecordedText` 写 `(no model)`，JSON 的 `model` 仍为空串；
PR122 已有的 `UNPRICED MODELS` 条目与 `usage summary` 模型行不变：

```text
…
UNPRICED MODELS
Antigravity/(no model) · output
…
UNPRICED (no model)
```

```text
📊 USAGE SUMMARY
…
UNPRICED                 (no model)
EVENTS                   1
…
```

两个报告的 JSON 摘录相同：

```json
{
  "mapped_models": [],
  "unpriced_models": [
    {
      "client": "antigravity",
      "model": "",
      "missing_components": [
        "output"
      ],
      "unmapped_unpriced_calls": 1,
      "unmapped_reasons": []
    }
  ]
}
```

同一状态下 `doctor --full` 的 `model_not_recorded` 仍是独立的 `ok` 信息行并带次数；没有模型名的调用不计入
`unpriced_models`。格式与现有 `renderDoctorText` 相同：

```text
…
price_provenance: ok
unpriced_models: ok
model_not_recorded: ok (model_not_recorded; count=1)
```

```json
{
  "checks": [
    {
      "name": "price_provenance",
      "status": "ok"
    },
    {
      "name": "unpriced_models",
      "status": "ok"
    },
    {
      "name": "model_not_recorded",
      "status": "ok",
      "code": "model_not_recorded",
      "count": 1
    }
  ]
}
```

`UNPRICED` 的原因短语只看两组字段，不看 `missing_components` 的总和：先看 `unmapped_reasons`（没经映射的调用），取其中优先级
最高的一个（`model_experimental` 高于 `model_mapping_unproven` 高于 `model_unresolved`）；它为空时，再看同一模型是否有
`rate_missing_calls > 0` 的映射组：

| 条件 | 短语 |
| --- | --- |
| `unmapped_reasons` 的主原因为 `model_experimental` | `experimental model` |
| `unmapped_reasons` 的主原因为 `model_mapping_unproven` | `model not confirmed` |
| `unmapped_reasons` 的主原因为 `model_unresolved` | `no price for this model` |
| `unmapped_reasons` 为空，同一模型有 `rate_missing_calls > 0` 的映射组（区间组或响应事实组） | `confirmed model has no price` |
| 其余（只缺其他价格组件） | 不附短语，保持现有输出 |

所以组内缺价与没经映射的原因并存时（A3-SPLIT），`UNPRICED` 写没经映射那部分的原因，组内缺价由 `MAPPED` 行说明。

### `price list` 与 `price status`

`price list <label>`：过滤条件等于身份表标签时，在表格之后说明这个标签的身份状态。
生产条目没有已证实区间，于是列出可审计的公开说明，并明说它们不参与计价：

```text
codex-auto-review · Display name · no confirmed model, not priced
  Public statements (not used for pricing):
    OpenAI 2026-04-30 · "Auto-review uses GPT-5.4 Thinking (low reasoning)." · https://openai.com/safety-alignment/auto-review/
    OpenAI 2026-07-30 · "We’re also upgrading Auto-review in the ChatGPT app and Codex CLI from GPT-5.4 to GPT-5.6 Luna." · https://x.com/OpenAI/status/2082878180478910571
  No price rows match codex-auto-review.
```

```json
{
  "identities": [
    {
      "id": "openai.codex.auto-review",
      "client": "codex",
      "label": "codex-auto-review",
      "state": "display_name",
      "used_for_pricing": false,
      "intervals": [],
      "public_statements": [
        {
          "publisher": "OpenAI",
          "url": "https://openai.com/safety-alignment/auto-review/",
          "published_on": "2026-04-30",
          "verified_on": "2026-12-08",
          "quote": "Auto-review uses GPT-5.4 Thinking (low reasoning)."
        },
        {
          "publisher": "OpenAI",
          "url": "https://x.com/OpenAI/status/2082878180478910571",
          "published_on": "2026-07-30",
          "verified_on": "2026-12-08",
          "quote": "We’re also upgrading Auto-review in the ChatGPT app and Codex CLI from GPT-5.4 to GPT-5.6 Luna."
        }
      ]
    }
  ]
}
```

有已证实区间的条目（只在夹具中）先列目标模型的费率表，再逐区间写一行：

```text
(gpt-5.4 rows, the same as agentdeck price list gpt-5.4)
acme-route-alias · Display name · 1 confirmed interval
  → gpt-5.4 · official API key route · 2026-08-12 00:00:00 UTC to 2026-08-18 06:00:00 UTC · fixture.acme-route-alias.gpt-5.4 · https://example.invalid/fixture-vendor-statement
```

```json
{
  "identities": [
    {
      "id": "fixture.acme-route-alias",
      "client": "codex",
      "label": "acme-route-alias",
      "state": "display_name",
      "used_for_pricing": true,
      "intervals": [
        {
          "id": "fixture.acme-route-alias.gpt-5.4",
          "resolves_to": "gpt-5.4",
          "target_priced": true,
          "effective_from": "2026-08-12T00:00:00Z",
          "effective_until": "2026-08-18T06:00:00Z",
          "scope": {
            "endpoint": "official",
            "include_channels": [
              "api_key"
            ]
          },
          "sources": [
            {
              "url": "https://example.invalid/fixture-vendor-statement",
              "revision": "fixture",
              "verified_on": "2026-08-18",
              "kind": "vendor_dated"
            }
          ]
        }
      ],
      "public_statements": []
    }
  ]
}
```

`price status` 在规则集摘要行之后新增身份表摘要行：

```text
bundled-models-dev-g26138d4ec2be · 80 tariff rules · f48c559e…
model identities · 1 entry · 0 confirmed intervals · 0 targets without a price · <sha256 of model-identities.json>
```

```json
{
  "model_identities": {
    "schema_version": 1,
    "sha256": "<sha256 of model-identities.json>",
    "entries": 1,
    "intervals": 0,
    "unpriced_targets": 0
  }
}
```

### JSON 字段

调用对象新增 `model_resolution`；观测名是 `client_named_model`、免费政策适用、或身份表与目录都不认得时省略：

- `state`：`confirmed_alias`、`display_name`、`response_fact`、`experimental`；`evidence_class` 与 requirements.md 证据类别一致。
- `route`：这笔调用可证的路由，端点与凭据各自取证。`endpoint` 为 `official`、`third_party` 或 `null`（不可证）；`channel`
  只取请求事实里明写的凭据（`api_key`、`personal_subscription`、`enterprise_usd`），由计费推定的个人订阅不算，没有时为 `null`；
  `attribution` 为路由归因质量。
- 涉及区间时（`confirmed_alias`、`route_not_covered`）带 `rule_id`、`scope`、`sources`；已证实时另带 `effective_from`、`effective_until`。
- `display_name` 带 `unproven_detail`：`no_interval`、`outside_interval`、`route_not_covered`；条目有公开说明时带 `public_statements`。
- `confirmed_alias` 与 `response_fact` 带 `rate_missing`，为 `true` 时调用的 `reasons` 含 `model_unresolved`，顶层
  `priced_model` 是已证目标。

`price list <label> --format json` 的 `identities[]` 在信封顶层，与 `data` 并列；`data` 仍是 `[]EffectivePrice` 数组，形状不变。
只在过滤条件等于身份表标签时输出，完整列表与过滤条件不是身份表标签时都没有这个字段（architecture.md §A4、§B3「JSON 位置」）。
每项：`id`、`client`、`label`、`state`、`used_for_pricing`、`intervals[]`（`id`、`resolves_to`、`target_priced`、`effective_from`、
`effective_until`、`scope`、`sources`）、`public_statements[]`（`publisher`、`url`、`published_on`、`verified_on`、`quote`）。
`price status --format json` 的 `model_identities` 是 `data` 对象内新增的键，与成员 B 的 `freshness` 并列：`schema_version`、`sha256`、
`entries`、`intervals`、`unpriced_targets`。`price status` 成功时总有这个键；目录损坏时它按基线报错、不输出 `data`（成员 B）。
上文的 JSON 示例只列出新增部分：两段 `identities` 示例是信封顶层的这个字段，`model_identities` 示例是 `data` 内的这个键。

## 成员 B：价目表时效（F-PRICING-2）

时钟 `2027-01-07T12:00:00Z`。各场景只改价目表来源记录。规则见 requirements.md R7–R12：
时效决定状态，依据性质决定天数措辞，最近一次更新尝试只追加信息。

### `price status` 文本

在 `STATUS` 表之后、规则集摘要之前新增四行（时刻缺失的单元样板为三行），必要时再加一句动作提示：

| 行 | 内容 |
| --- | --- |
| `CATALOG AGE` | 确切依据：`N days since last online confirmation`，1 天写 `1 day`，不满一天写 `less than a day`。下限依据：`at least N days`，不满一天写 `less than a day on this Mac`，未过期时后接 `NO ONLINE CONFIRMATION ON RECORD (file import, or recorded before AgentDeck kept confirmations)`，过期时写 `STALE (over 30 days) · NO ONLINE CONFIRMATION ON RECORD`、省略括注。状态词 `STALE (over 30 days)`；未过期时写 `stale after 30 days`。时刻异常写 `unknown` 与原因，晚于本机时点名是最近一次在线确认还是首次出现的时刻，不写天数 |
| `CONFIRMED ONLINE` | 当前内容最近一次在线确认的时刻与来源（`bundled snapshot` 或 `price update download`；确认晚于首次出现时注明 `(content unchanged)`）；没有记录时写 `none on record for this content` |
| `FIRST SEEN` | 当前内容在本机首次出现的时刻，不注明来源：现有记录不能稳定区分文件导入与升级前的下载 |
| `LAST UPDATE` | 最近一次更新尝试，原样报告记录：结果、时刻（没有可用时刻写 `(time not recorded)`）、方式、失败类别；文件导入注明 `(does not confirm)` |

动作提示由同一份 `freshness` 决定，最近一次失败按与健康页相同的规则计入（依据可比较时失败晚于依据或没有时刻；时刻异常时只要失败）：

| 状态 | 没有计入的失败 | 有计入的失败 |
| --- | --- | --- |
| `stale` | `New models may be unpriced … Run \`agentdeck price update\` to download and confirm the current models.dev catalog.` | `New models may be unpriced … Run \`agentdeck price update\` to download and confirm the current models.dev catalog[ when the network is available].` |
| `unverified` | `No online confirmation is on record for this content. Run \`agentdeck price update\` to confirm it online.` | 保留前句，接 `Run \`agentdeck price update\` to download and confirm the current models.dev catalog[ when the network is available].` |
| `current` | 不输出 | `The catalog is still within 30 days. Run \`agentdeck price update\` to download and confirm the current models.dev catalog[ when the network is available].` |
| `unknown`，时刻缺失（只在单元样板中） | `Run \`agentdeck price update\` to download and confirm the current models.dev catalog.` | `Run \`agentdeck price update\` to download and confirm the current models.dev catalog[ when the network is available].` |
| `unknown`，晚于本机 | `Check the system clock, then run \`agentdeck price update\`.` | 先核对系统时间，再提示运行命令下载并确认当前 models.dev 目录；网络失败时追加 `when the network is available` |

`[ when the network is available]` 只在 `error_class=network` 时出现。下限的提示只说没有在线确认记录，不猜内容来自文件导入、
旧数据还是内置目录：一次之后的下载失败会覆盖最近一次尝试，最近一次尝试不能说明内容来源。

天数是经过时间的整日数（向下取整的 24 小时块），不是日历日。时刻按现有约定用本地时区书写，标本固定为 UTC。
`STALE` 只是普通文字，颜色沿用现有 TTY 约定，`--no-color` 时不输出任何 ANSI。以下各块只列新增行，`STATUS` 表见「改动前」。
每个场景的完整 `freshness` JSON 在原型「计价」页签与文本并列。

内置快照，过期：

```text
CATALOG AGE       37 days since last online confirmation · STALE (over 30 days)
CONFIRMED ONLINE  2026-11-30 14:26:17 UTC · bundled snapshot
FIRST SEEN        2026-11-30 14:26:17 UTC
LAST UPDATE       none recorded
New models may be unpriced and recent price changes are not reflected. Run `agentdeck price update` to download and confirm the current models.dev catalog.
```

联网下载，未过期：

```text
CATALOG AGE       18 days since last online confirmation · stale after 30 days
CONFIRMED ONLINE  2026-12-20 09:10:02 UTC · price update download
FIRST SEEN        2026-12-20 09:10:02 UTC
LAST UPDATE       succeeded 2026-12-20 09:10:02 UTC · download
```

同内容重新下载（恢复，不满一天）：首次出现时刻保留，确认时刻更新。

```text
CATALOG AGE       less than a day since last online confirmation · stale after 30 days
CONFIRMED ONLINE  2027-01-07 11:00:00 UTC · price update download (content unchanged)
FIRST SEEN        2026-11-01 08:00:00 UTC
LAST UPDATE       succeeded 2027-01-07 11:00:00 UTC · download
```

恰好 1 天：

```text
CATALOG AGE       1 day since last online confirmation · stale after 30 days
CONFIRMED ONLINE  2027-01-06 10:00:00 UTC · price update download
FIRST SEEN        2027-01-06 10:00:00 UTC
LAST UPDATE       succeeded 2027-01-06 10:00:00 UTC · download
```

只经文件导入：

```text
CATALOG AGE       at least 2 days · NO ONLINE CONFIRMATION ON RECORD (file import, or recorded before AgentDeck kept confirmations)
CONFIRMED ONLINE  none on record for this content
FIRST SEEN        2027-01-04 18:00:41 UTC
LAST UPDATE       succeeded 2027-01-04 18:00:41 UTC · file import (does not confirm)
No online confirmation is on record for this content. Run `agentdeck price update` to confirm it online.
```

同一份下限内容之后又有一次下载失败（最近一次尝试被覆盖）：提示不变，仍只说没有在线确认记录。

```text
CATALOG AGE       at least 2 days · NO ONLINE CONFIRMATION ON RECORD (file import, or recorded before AgentDeck kept confirmations)
CONFIRMED ONLINE  none on record for this content
FIRST SEEN        2027-01-04 18:00:41 UTC
LAST UPDATE       failed 2027-01-07 11:30:05 UTC · download · network unavailable · catalog unchanged
No online confirmation is on record for this content. Run `agentdeck price update` to download and confirm the current models.dev catalog when the network is available.
```

文件导入了已在线确认过的相同字节：沿用那次确认，导入本身不刷新。

```text
CATALOG AGE       18 days since last online confirmation · stale after 30 days
CONFIRMED ONLINE  2026-12-20 09:10:02 UTC · price update download
FIRST SEEN        2026-12-20 09:10:02 UTC
LAST UPDATE       succeeded 2027-01-06 10:00:00 UTC · file import (does not confirm)
```

文件导入了内置快照的相同原始字节：确认按内容摘要选取，沿用内置快照的确认时刻，不降为年龄下限（这份确认已过期，所以仍是
`STALE`；导入不同字节时见上文「只经文件导入」）：

```text
CATALOG AGE       37 days since last online confirmation · STALE (over 30 days)
CONFIRMED ONLINE  2026-11-30 14:26:17 UTC · bundled snapshot
FIRST SEEN        2026-11-30 14:26:17 UTC
LAST UPDATE       succeeded 2027-01-05 08:00:00 UTC · file import (does not confirm)
New models may be unpriced and recent price changes are not reflected. Run `agentdeck price update` to download and confirm the current models.dev catalog.
```

同一文件反复导入：依据仍是首次出现时刻，下限已过期。

```text
CATALOG AGE       at least 48 days · STALE (over 30 days) · NO ONLINE CONFIRMATION ON RECORD
CONFIRMED ONLINE  none on record for this content
FIRST SEEN        2026-11-20 07:00:00 UTC
LAST UPDATE       succeeded 2027-01-07 08:00:00 UTC · file import (does not confirm)
New models may be unpriced and recent price changes are not reflected. Run `agentdeck price update` to download and confirm the current models.dev catalog.
```

过期且上次更新失败：

```text
CATALOG AGE       37 days since last online confirmation · STALE (over 30 days)
CONFIRMED ONLINE  2026-11-30 14:26:17 UTC · bundled snapshot
FIRST SEEN        2026-11-30 14:26:17 UTC
LAST UPDATE       failed 2027-01-07 11:30:05 UTC · download · network unavailable · catalog unchanged
New models may be unpriced and recent price changes are not reflected. Run `agentdeck price update` to download and confirm the current models.dev catalog when the network is available.
```

未过期但上次更新失败：

```text
CATALOG AGE       18 days since last online confirmation · stale after 30 days
CONFIRMED ONLINE  2026-12-20 09:10:02 UTC · price update download
FIRST SEEN        2026-12-20 09:10:02 UTC
LAST UPDATE       failed 2027-01-07 11:30:05 UTC · download · network unavailable · catalog unchanged
The catalog is still within 30 days. Run `agentdeck price update` to download and confirm the current models.dev catalog when the network is available.
```

未过期，失败记录没有可用时刻：

```text
CATALOG AGE       less than a day since last online confirmation · stale after 30 days
CONFIRMED ONLINE  2027-01-07 02:00:00 UTC · price update download (content unchanged)
FIRST SEEN        2026-12-20 09:10:02 UTC
LAST UPDATE       failed (time not recorded) · download · server returned an error · catalog unchanged
The catalog is still within 30 days. Run `agentdeck price update` to download and confirm the current models.dev catalog.
```

升级前的旧记录：缺少在线确认记录，不说成从未在线更新。

```text
CATALOG AGE       at least 7 days · NO ONLINE CONFIRMATION ON RECORD (file import, or recorded before AgentDeck kept confirmations)
CONFIRMED ONLINE  none on record for this content
FIRST SEEN        2026-12-30 16:00:00 UTC
LAST UPDATE       none recorded
No online confirmation is on record for this content. Run `agentdeck price update` to confirm it online.
```

来源交替：先下载 A（2026-12-20T09:10:02Z），再导入文件 B（B 生效期间与「只经文件导入」相同），
最后在 2027-01-07T09:00:00Z 重新下载 A：

```text
CATALOG AGE       less than a day since last online confirmation · stale after 30 days
CONFIRMED ONLINE  2027-01-07 09:00:00 UTC · price update download (content unchanged)
FIRST SEEN        2026-12-20 09:10:02 UTC
LAST UPDATE       succeeded 2027-01-07 09:00:00 UTC · download
```

时刻缺失（F-PRICING-2「时刻缺失」「时刻缺失且更新失败」）：当前用户目录的 `effective_from` 损坏（夹具值 `not-a-time`），
没有确认记录（architecture.md §B2 情形 3）。按用户 2026-12-08 的决定保留现有报错：`price status` 不输出时效，两种格式的标准输出
都为空、退出码 1，有没有最近一次失败输出都相同。以下两段是主线 `782fbcbd` 的现有输出（architecture.md §B3），不由原型生成。

文本，写到标准错误：

```text
parsing time "not-a-time" as "2006-01-02T15:04:05.999999999Z07:00": cannot parse "not-a-time" as "2006"
```

`agentdeck --format json price status`，写到标准错误的一行错误信封：

```json
{"schema_version":1,"command":"price.status","generated_at":"2027-01-07T12:00:00Z","data":null,"warnings":[],"partial":false,"error":{"code":"runtime_error","message":"parsing time \"not-a-time\" as \"2006-01-02T15:04:05.999999999Z07:00\": cannot parse \"not-a-time\" as \"2006\""}}
```

`generated_at` 是主线 `execute` 写错误信封时读的墙钟，本专题不改，验收时不比较。`price list` 与三个费用报告同样按主线报错，
只有信封的 `command` 不同。时效只经 `doctor` 与健康页给出（见下文 `doctor` 检查行）。未被选中的历史目录或历史模型行损坏
（情形 4），以及当前目录的费率或别名 JSON 损坏时，这些命令同样报错，错误原文取首个无法解析的值；时效按当前目录的真实依据计算，
不写成时刻缺失。

「时效未知」的单元样板：当前内容可辨认、费率可用，却既没有适用的确认，也没有可用的首次出现时刻（architecture.md §B2 情形 1）。
基线中没有正常入口能构造这种数据，下面两段只由纯函数与渲染器的单元测试（`src/pricingCli.test.js`）断言，不是任何命令的输出；
原型「计价」页签中这两段的首行写作 `# renderer unit sample`，不加命令提示符。STATUS 表照旧，只有时效行写 `unknown`，不写天数：

```text
CATALOG AGE       unknown · the catalog has no usable recorded time
CONFIRMED ONLINE  none on record for this content
LAST UPDATE       none recorded
Run `agentdeck price update` to download and confirm the current models.dev catalog.
```

时刻缺失且上次更新失败（单元样板）：

```text
CATALOG AGE       unknown · the catalog has no usable recorded time
CONFIRMED ONLINE  none on record for this content
LAST UPDATE       failed 2026-12-31 23:30:00 UTC · download · network unavailable · catalog unchanged
Run `agentdeck price update` to download and confirm the current models.dev catalog when the network is available.
```

```json
{
  "freshness": {
    "state": "unknown",
    "unknown_reason": "time_missing",
    "basis": "none",
    "basis_at": null,
    "confirmed_online_at": null,
    "confirmation_source": null,
    "first_seen_at": null,
    "stale_after_days": 30,
    "age_days": null,
    "age_is_lower_bound": false,
    "stale_at": null,
    "last_update": {
      "outcome": "failed",
      "at": "2026-12-31T23:30:00Z",
      "acquisition": "download",
      "error_class": "network"
    }
  }
}
```

最近一次在线确认晚于本机时间：

```text
CATALOG AGE       unknown · the last online confirmation (2027-02-01 00:00:00 UTC) is later than this Mac's clock
CONFIRMED ONLINE  2027-02-01 00:00:00 UTC · price update download
FIRST SEEN        2027-02-01 00:00:00 UTC
LAST UPDATE       succeeded 2027-02-01 00:00:00 UTC · download
Check the system clock, then run `agentdeck price update`.
```

首次出现时刻晚于本机时间，且上次更新失败：

```text
CATALOG AGE       unknown · the first-seen time (2027-02-01 00:00:00 UTC) is later than this Mac's clock
CONFIRMED ONLINE  none on record for this content
FIRST SEEN        2027-02-01 00:00:00 UTC
LAST UPDATE       failed 2027-01-07 11:30:05 UTC · download · network unavailable · catalog unchanged
Check the system clock, then run `agentdeck price update` to download and confirm the current models.dev catalog when the network is available.
```

没有目录时（`unavailable`）不输出这几行，沿用现有 `STATUS unavailable` 与 `price_catalog_missing`。

### 费用报告文本

`usage summary`、`usage stats`、`usage sessions` 只在 `stale` 时输出一行，位置在报告头部区：`usage stats`
的副标题行之后；`usage summary` 的 `WARNINGS` 行；`usage sessions` 的表格之前。文本由 `price_catalog` 生成：

```text
📊 USAGE STATS · TODAY
Jan 07, 2027 · UTC · hour · tokens · 5 events
Price catalog was last confirmed online 37 days ago (bundled snapshot). New models may be unpriced. Run `agentdeck price update`.
…
```

```json
{
  "warnings": [
    "price_catalog_stale"
  ],
  "price_catalog": {
    "state": "stale",
    "basis": "online_confirmation",
    "basis_at": "2026-11-30T14:26:17Z",
    "confirmed_online_at": "2026-11-30T14:26:17Z",
    "confirmation_source": "bundled_snapshot",
    "age_days": 37,
    "age_is_lower_bound": false,
    "stale_after_days": 30,
    "stale_at": "2026-12-30T14:26:17Z"
  }
}
```

依据只是下限时换用另一句，不说「最近一次在线确认」，也不猜内容来源：

```text
Price catalog has no online confirmation on record and is at least 48 days old. New models may be unpriced. Run `agentdeck price update`.
```

```json
{
  "warnings": [
    "price_catalog_stale"
  ],
  "price_catalog": {
    "state": "stale",
    "basis": "content_lower_bound",
    "basis_at": "2026-11-20T07:00:00Z",
    "confirmed_online_at": null,
    "confirmation_source": null,
    "age_days": 48,
    "age_is_lower_bound": true,
    "stale_after_days": 30,
    "stale_at": "2026-12-20T07:00:00Z"
  }
}
```

`current`、`unverified`、`unknown` 状态下报告文本不变；这些状态的说明（包括更新失败）留在 `price status` 与 `doctor`。

### `doctor` 检查行

非 full 模式与 full 模式都输出，位置紧跟现有 `prices` 行。状态、代码、原因、天数与健康页同一行数据，
规则见 architecture.md §B4。`failure` 行与时效的 `cause` 行分开；凡是展开的行都有 `effect` 只读说明；
时效正常、只有失败的行，`next` 说的是失败说明会消失，而不是检查恢复正常。

过期，确切依据：

```text
price_freshness: warning (price_catalog_stale; count=37)
  reason: price_catalog_stale
  cause: The price catalog was last confirmed online 37 days ago, which is over 30 days.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

过期且上次更新失败：

```text
price_freshness: warning (price_catalog_stale; count=37)
  reason: price_update_failed
  cause: The price catalog was last confirmed online 37 days ago, which is over 30 days.
  failure: The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

过期，只有年龄下限：

```text
price_freshness: warning (price_catalog_stale; count=48)
  reason: price_catalog_unconfirmed
  cause: This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and is at least 48 days old, which is over 30 days.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

未过期但上次更新失败（`ok` 行也给出原因与重试）：

```text
price_freshness: ok (count=18)
  reason: price_update_failed
  cause: The price catalog was last confirmed online 18 days ago, still within 30 days.
  failure: The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this failure note goes away after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

恰好 1 天且上次更新失败：

```text
price_freshness: ok (count=1)
  reason: price_update_failed
  cause: The price catalog was last confirmed online 1 day ago, still within 30 days.
  failure: The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this failure note goes away after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

不满 1 天，失败记录没有可用时刻：

```text
price_freshness: ok
  reason: price_update_failed
  cause: The price catalog was confirmed online within the last 24 hours, still within 30 days.
  failure: The last update failed, and the record has no time for it; the current catalog is unchanged.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this failure note goes away after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

只有年龄下限且上次更新失败：

```text
price_freshness: ok (count=2)
  reason: price_update_failed
  cause: This catalog has no online confirmation on record (a file import, or data from before AgentDeck kept confirmations) and is at least 2 days old, still within 30 days.
  failure: The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this failure note goes away after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

时刻缺失（获准的两项损坏情形之一，quick 与 full 相同）。这一行之后紧跟主线已有的错误行，下面一并列出，最后一行不由原型生成：

```text
price_freshness: warning (price_catalog_age_unknown)
  reason: price_catalog_time_missing
  cause: The price catalog has no usable recorded time, so its age cannot be computed.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
usage: error (schema_incompatible)
```

时刻缺失且上次更新失败（失败在上一年，写出年份），同样紧跟主线的错误行：

```text
price_freshness: warning (price_catalog_age_unknown)
  reason: price_catalog_time_missing
  cause: The price catalog has no usable recorded time, so its age cannot be computed.
  failure: The last update failed on Dec 31, 2026, 23:30 UTC; the current catalog is unchanged.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
usage: error (schema_incompatible)
```

费率可用时，`prices` 行与 full 模式的 `price_provenance`、`unpriced_models`、`model_not_recorded` 三行与主线相同。
费率目录真损坏时（情形 3、4），`price_freshness` 行仍在当前内容可辨认时给出（只有当前目录自身的时刻损坏、没有确认时才是
时刻缺失），随后 `checkUsage` 按基线返回错误，
`doctor` 追加主线已有的 `usage: error (schema_incompatible)`，没有 `prices` 行与 full 的三行，退出码与严重性都与主线相同
（architecture.md §B4）。成功的 `price update` 只写确认记录，不重写已损坏的目录行，这一行恢复不代表计价恢复。

时刻晚于本机：

```text
price_freshness: warning (price_catalog_age_unknown)
  reason: price_catalog_time_in_future
  cause: The price catalog's last online confirmation is later than this Mac's clock, so its age cannot be computed.
  next: Check the system clock, then run agentdeck price update to confirm the catalog again; this check clears after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

首次出现时刻晚于本机且上次更新失败：

```text
price_freshness: warning (price_catalog_age_unknown)
  reason: price_catalog_time_in_future
  cause: The time this catalog was first seen on this Mac is later than this Mac's clock, so its age cannot be computed.
  failure: The last update failed on Jan 7, 11:30 UTC; the current catalog is unchanged.
  next: Check the system clock, then run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

越过阈值之后：依据 2026-12-10T08:00:00Z、最近一次失败在 2027-01-06T09:00:00Z，2027-01-10T12:00:00Z 时为 31 天。`doctor`
每次都从数据库判定，不读已发布快照：

```text
price_freshness: warning (price_catalog_stale; count=31)
  reason: price_update_failed
  cause: The price catalog was last confirmed online 31 days ago, which is over 30 days.
  failure: The last update failed on Jan 6, 09:00 UTC; the current catalog is unchanged.
  next: Run agentdeck price update to download and confirm the current models.dev catalog; this check clears after it succeeds.
  recovery: agentdeck price update
  effect: Only that command contacts the network; doctor and the menu bar read local records only.
```

桌面得到同一行的途径取决于是否跨当地日（architecture.md §B4「当地日窗口」）。两个例子的输入不同，各自与同一时刻的重建比较
（时区 UTC）：

- 跨日重建（上面这一行的输入）：依据为 2026-12-10T08:00:00Z 的下载确认，最近一次下载在 2027-01-06T09:00:00Z 失败。
  2027-01-07T12:00:00Z 发布时为 `ok`、28 天、带失败；2027-01-10T12:00:00Z 读取时前一日窗口的发布失效，读取经当日引导构建，
  不带健康行；随后的正常刷新重新运行 `doctor`，发布 `stale`、31 天、`price_update_failed`，与 01-10 12:00:00Z 的重建相同。
- 同日行内重判：依据为 2026-12-09T12:00:00Z 的下载确认（`stale_at` 为 2027-01-08T12:00:00Z），最近一次下载在
  2027-01-06T09:00:00Z 失败。2027-01-08T11:58:00Z 发布时为 `ok`、29 天、带失败；12:02:00Z 读取返回原发布，只用行内的依据时刻
  与最近一次尝试按读取时刻重判，得到 `stale`、30 天、`price_update_failed`，不沿用发布时的结论，与 12:02:00Z 的重建相同。

正常，不满 1 天：

```text
price_freshness: ok
```

头部与主线 `renderDoctorText` 相同，括号里依次是 `code` 与非零的 `count`，与有没有 `reason` 无关；JSON 的 `count` 是
`omitempty`，0 天时省略（CARP-CLI-R4-F2）。没有 `reason` 的 18 天正常行（F-PRICING-2「下载」的输入）：

```text
price_freshness: ok (count=18)
```

```json
{
  "name": "price_freshness",
  "status": "ok",
  "count": 18,
  "basis_at": "2026-12-20T09:10:02Z",
  "age_basis": "online_confirmation",
  "last_update_outcome": "succeeded",
  "last_update_at": "2026-12-20T09:10:02Z"
}
```

0 天且上次更新失败（上文「失败记录没有可用时刻」的同一行）：头部没有 `count=0`，失败仍在独立的 `failure` 段，JSON 没有 `count`：

```json
{
  "name": "price_freshness",
  "status": "ok",
  "reason": "price_update_failed",
  "resource": "price_catalog",
  "action_kind": "update_prices",
  "recovery_command": "agentdeck price update",
  "basis_at": "2027-01-07T02:00:00Z",
  "age_basis": "online_confirmation",
  "last_update_outcome": "failed"
}
```

没有目录时不输出这一行（由 `prices` 行报告）。

### JSON

`price status --format json` 的 `data` 新增 `freshness` 对象。`usage summary`、`usage stats`、`usage sessions`
的信封顶层新增 `price_catalog` 对象（`data` 形状不变），是 `freshness` 的子集：`state`、`unknown_reason`、`basis`、`basis_at`、
`confirmed_online_at`、`confirmation_source`、`age_days`、`age_is_lower_bound`、`stale_after_days`、`stale_at`。
`stale` 时各报告 `warnings[]` 另外追加 `price_catalog_stale`。`price status` 原有的 `retrieved_at` 保留原值，兼容现有消费方。

```json
"freshness": {
  "state": "stale",
  "basis": "online_confirmation",
  "basis_at": "2026-11-30T14:26:17Z",
  "confirmed_online_at": "2026-11-30T14:26:17Z",
  "confirmation_source": "bundled_snapshot",
  "first_seen_at": "2026-11-30T14:26:17Z",
  "stale_after_days": 30,
  "age_days": 37,
  "age_is_lower_bound": false,
  "stale_at": "2026-12-30T14:26:17Z",
  "last_update": {
    "outcome": "failed",
    "at": "2027-01-07T11:30:05Z",
    "acquisition": "download",
    "error_class": "network"
  }
}
```

取值范围：

- `state`：`current`、`stale`、`unverified`、`unknown`、`unavailable`。
- `unknown_reason`：只在 `unknown` 时出现，`time_missing` 或 `time_in_future`。
- `basis`：`online_confirmation`、`content_lower_bound`、`none`（只在时刻缺失的单元样板中；目录损坏时 `price status`
  报错，不输出 `freshness`）；晚于本机时保留依据性质。
- `basis_at`：依据时刻，时刻缺失时为 `null`。
- `confirmation_source`：`bundled_snapshot`、`download`、`null`。
- `last_update.outcome`：`none`、`succeeded`、`failed`；有尝试时另有 `at`（没有可用时刻时为 `null`）、`acquisition`
  （`download` 或 `file`），失败时另有 `error_class`（`network`、`http_status`、`invalid_catalog`、`storage`）。
- `unknown` 时 `age_days`、`stale_at` 为 `null`；`unavailable` 时除 `state`、`stale_after_days`、`last_update`
  外的字段都为 `null`。

## 标本

「计价」页签高 33,957 像素，超过单张截图上限，按 10,000 像素分成 4 张（1 倍像素）：

| 文件 | 内容 | SHA-256 |
| --- | --- | --- |
| `prototype/specimens/codex-auto-review-pricing-cli-pricing-1.png` | 第 1 段 | `e36b6cc1eaff9d7ded51463d5fb99a63e120c042566e29960e09b0554de1218a` |
| `prototype/specimens/codex-auto-review-pricing-cli-pricing-2.png` | 第 2 段 | `3a1bc591d840ee522c295c91ff5f74e00043ecbf362c0689a5f27a2799126087` |
| `prototype/specimens/codex-auto-review-pricing-cli-pricing-3.png` | 第 3 段 | `54b65199232aac1e2654c0a40b2d5418bbd5a00fa058733927cfd08e90d5d0d8` |
| `prototype/specimens/codex-auto-review-pricing-cli-pricing-4.png` | 第 4 段 | `19256338fc19f98ac634c431ea3fac84a63cd03256893def53b7ba6638b3cf91` |
| `prototype/src/pricingCli.js` | 映射与时效标本及其渲染函数的逐字符来源：成员 A 23 个标本、成员 B 18 个场景 | `a96bc2260f10a751dda6feea2b85c95fedfc8fe5263831418a6f6c4711f20531` |
| `prototype/src/pricingCli.test.js` | 文本可由 JSON 复算、负例与原因短语、`unpriced_models` 为空时不输出 `UNPRICED` 行、A3-SPLIT 三端一致、CLI 与健康页同一规则、缺年龄依据时 STATUS 表照旧且只作单元样板、`usage summary` 用位置参数 | `cf57a2807899deb206cd15dbbc52a13e9b276dff95103c182f86b4d2b3c560e0` |
| `prototype/src/PricingCli.jsx` | 「计价」页签组件 | `74a78167baf18ca02ebe58ca0544564558e2dd5ea6622844e6f7043486af27f7` |
| `prototype/src/priceFreshnessHealth.js` | 健康行判定与 `doctor` 文本、JSON（`count` 为 0 时省略）的唯一来源 | `f91d02a901752c809ab5c0d05e18c9e9b102bcbeda993d3921f644cdf3ad14ec` |
| `prototype/src/pricingBasis.js` | 适用范围的渠道词表与次序、映射组次序与三分计数（与菜单栏、Widget 共用） | `8b1ec7347f5f893b74605c748b06dc6076a7713ef13a0b9e41542a86602bf40c` |

原型的 `health-recovery-probe` 在 CLI 面上逐状态核对检查行；`src/priceFreshnessHealth.test.js` 断言各场景的行与
读取、重建一致，并断言 `doctor` 头部只写非零的 `count`（0 天且有失败、18 天没有原因）。

## 数据需求

| 元素 | 需要的数据 | 处置见 |
| --- | --- | --- |
| `MODEL MAPPING`、`PRICE RULE` 追加 | 每笔调用的解析状态、证据类别、可证路由（端点、凭据渠道、归因质量）、目标模型、区间 ID 与起止、范围、来源、未证实细分 | architecture.md §A2、§A3 |
| `MAPPED`、`UNPRICED (原因)` | `mapped_models[]`（映射组字段）与 `unpriced_models[]`（含 `unmapped_unpriced_calls`、`unmapped_reasons`），`usage stats` 与 `usage summary` 共用 | architecture.md §A3 |
| `price list` 身份说明、`price status` 摘要行 | 身份表条目、区间、公开说明、摘要 | architecture.md §A1、§A4 |
| 时效行、报告提示 | 当前内容摘要、按摘要选取的确认（确认键与内置原始摘要）、首次出现时刻、最近一次更新尝试、注入时钟 | architecture.md §B1、§B2、§B3 |
| `doctor` 检查行 | 同上，经 `price_freshness` 检查 | architecture.md §B4 |

## 状态覆盖

成员 A：`client_named_model`（不变）、已证身份且有费率、已证身份但缺费率、区间外时刻、条目没有区间、
区间内但路由不在范围（API key 端点未证、第三方、都不可证、官方但凭据不在范围、官方但没有凭据证据）、身份表与目录都不认得、
单笔响应事实（有价、缺价）、免费 × 响应事实、`experimental`（只有句式）、部分映射的汇总行、同日两段与组内部分缺价的汇总（A3-SPLIT）、
响应事实缺价与未知标签同在的汇总、没有模型名的用量（两个报告与 `doctor --full`）。

成员 B：`current`（下载、同内容重下载、恰好 1 天、文件导入已确认内容、来源交替、更新失败、失败没有时刻）、
文件导入内置快照的相同字节（沿用内置确认）、
`stale`（确切、下限、更新失败）、`unverified`（文件导入、旧数据、更新失败、下限之后的下载失败）、
`unknown`（时刻缺失、时刻缺失且失败，都是费率可用、只缺年龄依据的渲染器单元样板；确认晚于本机、首次出现晚于本机且失败）、
`unavailable`、恰在阈值上，以及跨夏令时的时刻显示。费率目录真损坏（architecture.md §B2 情形 3、4）的 CLI 出口保持基线，上文写出两个时刻缺失场景的现有报错；
`doctor` 头部的 `count` 按主线只在非零时写。

终版阶段：「改动后」标本已与定稿架构对齐，由共享原型从紧随其后的 JSON 复算（`src/pricingCli.test.js`、
`src/priceFreshnessHealth.test.js`），作为实现期的逐字符期望，断言归 tasks.md 各任务的验证；其中只缺年龄依据的两个
`price status` 画面是渲染器单元样板，由单元测试断言。
