---
status: historical
retired: 2026-12-16
topic: codex-auto-review-pricing
subject: identity-table
---

# identity-table 评审记录

## Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 8/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-pricing-identity-table-review-r1`。Claude Code 在全新冷上下文评审，实际模型 Claude Opus 5.5；派发时指定 effort 为 high，评审自报按默认值运行。实现作者是 Claude Code 的 Claude Sonnet 5.5。评审与作者同属一个 harness：Antigravity 的周额度当时只剩 26%，按项目规则由不同模型的全新冷会话承担独立评审。工作树 HEAD `9daf12e3`，候选为 `internal/usage/model-identities.json` blob `77bdc78ee33a112f389e943840d37d951d0740a1`、`model_identity.go` blob `af0a217afaad654f935887a16927dd60e81bd2f7`、`model_identity_test.go` blob `f78e062666f4e77db208b73c176980a1c65d81ea`、`request_pricing.go` blob `cd38f0765083df27793fe5a4477f2a2bb0399452`、`usage.go` blob `fbc962d63238a7c85b08b84a24f1f62d2f3ea6b0`，评审开始与结束时相同。变异在独立副本里顺序执行。实现符合架构，没有 P1 或 P2；因四项 P3 未关闭而判 FAIL。

### 🟡 待修复发现

- **PIT-R1-F1 · P3 · open**。位置：`model_identity.go:47-51`、`237-242`。架构 §A1 写摘要「同 price-rules-v2 的规则」，后者规范化时省略 `sha256` 键；身份表保留了空的 `sha256` 键，类型注释却写该键被省略。按注释或架构复算的摘要与文件里盖的不同。关闭条件：给摘要字段加 `omitempty` 并重新盖生产表的摘要，或改注释与架构的说法；新增一例，用独立构造的不含该键的规范字节比对摘要。
- **PIT-R1-F2 · P3 · open**。位置：`model_identity.go:132`、`147-150`、`159-181`。身份表是进程级状态，在并行测试里注入会让其他测试读到别人的表，还原也可能乱序。后续任务会频繁使用这个入口，而它对并行误用不报错。关闭条件：让注入在并行测试中直接失败，并补一例证明。
- **PIT-R1-F3 · P3 · open**。位置：`model_identity.go:250`、`253`、`269-273`、`290`、`297`、`314`、`317-321`、`336`。八个校验分支被去掉后全部用例通过：公开说明的整体校验、公开说明的 `quote` 与日期、条目标签首尾空白、条目 `id` 与 `client` 与 `label` 必填、URL 主机名与 userinfo、revision 首尾空白、区间 `id` 必填。关闭条件：各补一条拒绝用例，八项变异各出现失败行。
- **PIT-R1-F4 · P3 · open**。位置：`model_identity_test.go:520`、`541-547`。扫描测试按文件名放行验收入口，不核对构建标签。评审在副本里新建不带构建标签的 `internal/usage/acceptance_pricing.go` 并导出 setter，扫描测试照样通过；任意目录下同名文件也会被放行。架构 §A1 要求默认构建不包含该入口。关闭条件：改为按仓库相对路径放行；验收文件存在时断言其构建约束，或先从白名单移除、由任务 #5 连同标签检查加回；用无标签文件复现时扫描测试失败。

### 已核对成立的部分

只改了任务清单的五个文件。身份表在生产代码里只被读取摘要，不影响计价结果，没有提前做任务 #2 的事。生产表只有 `codex-auto-review` 一个条目、状态 `display_name`、区间为空、附两条公开说明，除摘要外与架构样例逐字一致。版本串加上身份表摘要后，消费方只有 `internal/desktop` 的两处整串相等比较，Swift 与金标都不解析它；评审运行的 26 个桌面缓存与夹具测试、架构点名的 6 个兼容测试全部通过。测试注入入口经未导出、非测试二进制拒绝与全仓扫描三层保护，生产路径触达不到。作者自报的四项选择评审都判可接受：区间终点必填、来源 URL 不限定厂商域名、禁止从公开说明派生区间的两层实现、文档行号 `:312` 对应设计基线而当前为 `:320`。

### 证据与未审范围

定向测试、vet、gofmt、隐私检查退出 0。21 项变异被击杀，9 项存活并归入 F3 与 F4。没有运行全量套件、全包 race 与 Swift 测试。两类缓存的端到端复用回归属于任务 #4。评审没有联网复核公开说明引用的第三方页面。

### 后续安排

用户 2026-12-09 决定计价的实现任务在会话树主题完成并合入 `main` 之后才继续。四项发现的修复与复评在那之后进行。

## Round 2 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

Codex GPT-6.3 Astra high 独立复评 OpenCode Sol high 修订。会话树合入后的主线 `6355a28b1fab1dd8ca07c5d093ea32c8bcadce1b`，固定树 `313124918d6e34e88fe07e381e3e35bd7fa2824b`，五文件差异 SHA-256 `984d4e68f05aaaef7620672385de222a7e3f124c04eb09845cfab4e011beb316`。复评核对了候选整组 blob、文件模式、实现及消费路径。

- **PIT-R1-F1 · closed**。摘要规范字节省略 `sha256` 键，独立复算的生产摘要与盖章一致，原空键算法会触发失败。
- **PIT-R1-F2 · closed**。测试注入会拒绝直接并行、并行祖先和注入后再并行，移除保护的变异均被捕获。正常、嵌套和无效夹具均核对还原。
- **PIT-R1-F3 · closed**。八个原存活变异分别命中断言，单独去掉 URL 主机或 userinfo 条件也会失败。
- **PIT-R1-F4 · closed**。验收入口须同时符合精确路径及 `pricingacceptance` 构建约束。无标签、放宽、块注释伪标签及错目录被拒，合法 opt-in 在默认和显式加标签构建分别校验。

作者在精确候选运行五包 Go 定向测试，62 顶层与 143 子测试通过，定向 race 4 顶层与 5 子测试通过。复评核验回执和摘要，并通过差异空白检查。生产表仍为一个 `display_name` 条目、两个公开说明和零可证区间，金额决策保持原有行为。缓存消费者只使用身份表摘要，两类缓存的端到端验收归任务 #4。整包 race、全量和原生应用未在本轮运行。

CEv1 按精确五文件候选通过 5/5。交付时将源设计承诺作为同一签名合成提交的第二父，核对五文件差异与复评对象等价。旧 R1 未提交草稿留在原专题工作树，实际交付在 T3 复评工作树。
