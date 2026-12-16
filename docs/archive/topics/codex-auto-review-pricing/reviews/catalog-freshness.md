---
status: historical
retired: 2026-12-16
topic: codex-auto-review-pricing
subject: catalog-freshness
---

# catalog-freshness 评审记录

## Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 8/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-pricing-catalog-freshness-review-r1`。Antigravity 在全新冷上下文评审，实际模型 Gemini 4 Neon，thought level 为 high。实现作者是 Claude Code 的 Claude Sonnet 5.5。候选在独立工作树的分支 `t3/pricing-catalog-freshness` 上，尚未提交，HEAD `fe82b2f9`。候选文件：`internal/usage/catalog_freshness.go` blob `e25ad2fdad30e0d992c2f4684521c68c96744133`、`catalog_freshness_test.go` blob `6303c9b5acb7fedaba6bc30cd3f58fe3e1a1f302`、`price_update.go` blob `75d29abc02b00f8b422d26b51fd6b13d9e581f02`、`catalog_rows.go` blob `a6bad76c14cf8be73a9faf68fdde6f4c5c10b67b`、`usage.go` blob `1f81ceb4c5ff8b2d37cce17879d6800082e2bce5`、`usage_test.go` blob `5aceb67a5d40569e5c4e39f1d772f4f411451c80`、`pricing_repair_test.go` blob `b244c7ab2dd5d922c0040b0cdfaa1317eb160dca`，`cmd/agentdeck/main.go` blob `20524a42388c58646fb003d944933efdcea92e9f`、`desktop.go` blob `9f6252528d903188f0d7063e125e84406d88866a`、`e2e_test.go` blob `fa7e5e8675255151539ddae67146a67b3ae49510`、`testdata/phase7/gui-json-contract.json` blob `2f1163d77aafb6729baef40c935046185bcf89b1`，以及 `cmd/agentdeck/testdata/price-status-freshness/` 下 36 个金标。评审开始与结束时全部 blob 相同，变异在独立副本里执行。生产实现符合架构 §B1、§B2、§B3 的 `price status` 部分、§B5 与 §B6，没有越界到任务 #7 与 #9；因一项 P2 与三项 P3 未关闭而判 FAIL，四项都在测试一侧。

### 🟡 待修复发现

- **PCF-R1-F1 · P2 · open**。位置：`internal/usage/catalog_freshness_test.go:72-102`、`cmd/agentdeck/e2e_test.go:991-1328`，对应实现 `cmd/agentdeck/main.go:5579-5581`。需求要求在 `America/Los_Angeles` 跨 2026-11-01 回拨的场景里按经过的小时数算天数，文本同时写出本地的绝对时刻。现有用例只测了 `America/New_York` 2027-03-14 的拨快，第 87 行注释写 719 小时而实际经过 720 小时；`cmd/agentdeck` 的时效用例全部固定在 UTC 显示时区，把 `priceInstantText` 改成强制 UTC 后全部通过。关闭条件：补 `America/Los_Angeles` 跨 2026-11-01 回拨的经过小时与 720 小时边界用例并修正第 87 行；在 `cmd/agentdeck` 补该时区下 `price status` 的文本与 JSON 用例，断言天数、三个时刻的本地绝对时间和 `PDT`、`PST` 缩写；强制 UTC 的变异出现失败行。
- **PCF-R1-F2 · P3 · open**。位置：`cmd/agentdeck/main.go:5552-5657`。三条渲染分支去掉或改错后用例全部通过：下限不满一天的文案 `less than a day on this Mac`、`unavailable` 状态不输出时效行、`storage` 类失败文案；`invalid_catalog` 的文案在命令行用例里也没有被渲染到。关闭条件：补针对 `renderPriceFreshness` 的定向用例覆盖这几条分支，三项变异各出现失败行。
- **PCF-R1-F3 · P3 · open**。位置：`internal/usage/catalog_freshness.go:377`、`price_update.go:67-69`、`379-382`。三条生产路径没有回归断言：内置字节已有早于内置时刻的确认时应取内置时刻；文件导入遇到损坏或超限文件应归类为 `invalid_catalog`；上下文取消后失败记录仍应落库。关闭条件：各补一条用例，三项变异各出现失败行。
- **PCF-R1-F4 · P3 · open**。位置：`internal/usage/pricing_repair_test.go:144-147`、`202-203`。该用例走的是文件导入，推进 `serving` revision 的是 `price_update_last_attempt`；注释与失败文案却写成在线确认的重新下载，与「文件导入永不算确认」相悖。关闭条件：改正两处注释与失败文案。

### 已核对成立的部分

确认键只在下载成功时写入，失败在独立小事务里只存错误类别。时效判定是纯函数，不依赖 `doctor`。改动与新增的生产文件里没有读墙钟的调用，也没有 SQL 里的当前时间；`price status` 的时钟经 `commandNow` 注入。`price status` 不联网：静态上不引入网络包，运行时守卫同时替换了价目表客户端与默认传输并断言调用次数为零。时效事实与计价读取共用同一个目录选择，孤立目录被排除；目录或费率损坏时原样返回基线错误，不输出时效。36 个金标与原型 `prototype/src/pricingCli.js` 逐个比对没有差异，含 JSON 字段顺序。两个清单外既有测试文件的放宽都是 §B1 的必然结果，其余断言没有放松。`gui-json-contract.json` 只新增 `price.status` 的 `data.freshness` 结构。作者自报的六项选择评审都同意：确认时刻不做单调保护、同内容重新下载推进 `serving` revision、失败记录写不进去时照常返回原错误、错误只存类别、STATUS 表与时效行之间按原型留空行、`usage` 命令的时钟接线留给任务 #7。

### 设计文档的缺口

这两项不是实现缺陷，待回写文档。`architecture.md` §D 第 9 行写没有产物需要更新，实际有 7 个既有测试因 §B1 必然受影响：`internal/usage/usage_test.go` 里经 `capturePriceState` 比对的 6 个 `TestUpdateModelsDev…` 用例，和 `pricing_repair_test.go` 的 `TestModelsDevActivationPrecedenceAndCompiledFallback`。`tasks.md` 任务 #6 的文件清单缺 `cmd/agentdeck/desktop.go`、`internal/usage/usage_test.go` 与 `internal/usage/pricing_repair_test.go`，正文已把 `desktopNow` 转调 `commandNow` 归在该任务。

### 证据与未审范围

`internal/usage` 整包、`cmd/agentdeck` 的定向用例、vet、隐私检查退出 0。22 项变异里 14 项被击杀，1 项等价变异换成有效形式后被击杀，7 项存活并归入 F1 至 F3。没有运行全量套件、race 与 Swift 测试，没有审任务 #7、#9 与成员 A 的内容，没有跨分支联测。

### 后续安排

用户 2026-12-09 决定计价的实现任务在会话树主题完成并合入 `main` 之后才继续。四项发现的修复、设计文档回写与复评在那之后进行。

## Round 2 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立复评。基线为已签名交付身份表的 `c0dde6e9da4e53417d104a2d7543e7838ce7410b`，包含会话树 main。最终候选 `9c45db313c242d9fe33d933ae96d3762b3115604`，49 路径差异 SHA-256 为 `ed8e0024fa8915a2f94582f8b9f50d472845b6c87d967f839a244409fbf2dc12`。代码与夹具子树 `618b10be33c6c35b19e0f0e68accd2c9d5a7e920`。相对原实现移植只改三份测试源码，另补架构产物清单、任务文件清单及已经批准的统一基线。

- **PCF-R1-F1 · closed**。实际经过 25、47、720 小时、720 小时加 1 ns 和 721 小时均受断言。洛杉矶回拨后的重复本地时间区分 PDT/PST，JSON 输出对应 UTC，强制 UTC 或日历日阈值的变异报错。
- **PCF-R1-F2 · closed**。不足一天、不可用、存储失败、目录不可用的渲染各有判别测试，对应变异出现断言失败。
- **PCF-R1-F3 · closed**。较晚的内置确认优先，损坏或超限文件分类正确，取消后保留失败更新记录与原确认时刻。
- **PCF-R1-F4 · closed**。文件重导入经 `price_update_last_attempt` 推进 serving revision，回归描述与实际入口一致。

五个包定向共 89 顶层与 264 子测试通过；复评核对了对应固定代码的变异与调用证据。价目表状态零 HTTP，36 个既有标本原样，运行时金标仅增加 `price.status.data.freshness`。#1 的身份摘要、会话树与 ACP 既有字段保留，CI 口径文档检查通过。CEv1 确切候选 5/5 VERIFIED。全量、整包 race、Swift/原生实测及任务 #7/#9 属后续范围。
