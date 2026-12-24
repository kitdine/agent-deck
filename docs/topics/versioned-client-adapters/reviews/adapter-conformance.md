---
status: active
topic: versioned-client-adapters
subject: adapter-conformance
---

# 任务 9 `adapter-conformance` 评审

Beads `ad-versioned-client-adapters-adapter-conformance`。任务 9 交付适配器契约测试套件。主控范围裁定：三个内置客户端经公开扫描入口运行七项黑盒检查；`db-session` 与 `sidecar` 两个测试适配器在接口与事务替身层检验，二者经公开扫描的 14 个用例写好并跳过，等 `incremental-ingest` 的写入口接线后启用。

## Round 1 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 7.0/10。四项 P2，无 P1。指定验证全部通过，但存在可复现的契约测试缺口，其中一项暴露已有接口的清标缺陷。
- 评审者：独立冷评审，只读；Codex `gpt-6.3-astra` medium。实现者为 OpenCode `openai/gpt-6.2-sol` high。
- 候选：`t3/versioned-client-adapters-conformance`，HEAD `9f2bc656615ec2330a07eab09b3f826f121e6a6b`，7 个新增测试与测试支持文件，未改产品代码。指纹开始与结束均为 `f107a7b2a126907e8bc4034ff2d30c315264714d`。
- 方法：逐项对照任务 9 与架构的数据库快照、重放、记录族条文；临时 overlay 探针与 15 个产品变异；临时移除跳过标记核对 14 个待接入用例；源码路径、沙箱限制与打开文件抽查核对隔离。
- 验证：`internal/ingest/...` 157 个顶层用例、`internal/usage` 整包 538 个、`internal/session` 整包 252 个全部通过；`adaptertest` race 3 个通过；新套件五轮累计 315 个叶子用例通过、70 个计划跳过；vet、空白检查、diff 检查通过。
- 未覆盖：全仓、全量 race、带 `agentdeck_acceptance` 标签的用例。

### 发现

#### VCA-T9-R1-F1 · P2 · 未验证伴随文件会话闭包完成后的幂等清标

- 位置：`internal/ingest/adaptertest/contract_test.go` 的 `PersistedLateEvidenceMarksOnlySelectedClosure` 与 `PendingGenerationSurvivesRestartAndClearsIdempotently`；产品入口 `internal/ingest/replay_pending.go` 的 `CompleteUsageReplay`。
- 复现：用候选的自定义 Registry、Claude 主日志与 sidecar 来源行调用 `MarkSessionReplayWithEvidence`，分别捕获并完成两个成员后，会话待办仍残留 1 条，迟到成员继承旧代。原因是 `CompleteUsageReplay` 用默认登记计算依赖闭包，认不出调用方登记的格式。变异「跳过会话级清标」存活。
- 条文：任务 9 要求伴随文件证据迟到与幂等清标；架构要求所有依赖完成后按捕获代条件清除。
- 真实触发可能性：当前产品只有默认登记，生产中不触发；任何经自有 Registry 接入的格式会稳定触发，后果是旧会话标记残留、迟到来源继承已完成的旧请求。
- 修正要求：补齐闭包完成、部分完成、重复完成、旧代完成、新证据升代、重启及迟到成员的验证；不在测试替身中实现清标规则。

#### VCA-T9-R1-F2 · P2 · 用量域发现结果未断言完整集合

- 位置：`internal/ingest/adaptertest/contract_test.go` 的 `OnlyUsageAndLateEvidenceClosure`。
- 复现：变异「`Registry.Discover` 排除 sidecar」存活。依赖集合从原始全集计算，用量域漏掉 sidecar 后断言仍成立。
- 真实触发可能性：格式登记、域过滤或发现策略调整时出现，后果是用量域永久漏读伴随文件而测试保持通过。
- 修正要求：校验用量域完整来源集合，断言需要重读的集合精确等于目标会话的主日志与 sidecar，并验证其他会话、其他客户端与会话域不重读。

#### VCA-T9-R1-F3 · P2 · 数据库型测试适配器未验证已交付的分域发现与重放契约

- 位置：`internal/ingest/adaptertest/contract_test.go` 的 `TestDBSessionInterfaceConformance`；产品 `internal/ingest/replay.go`。
- 复现：变异「`ReplayFor` 忽略 `ContentMutated`」与「`Dependencies` 排除 `DBSession`」均存活。
- 真实触发可能性：后续登记数据库适配器时可能丢失逻辑来源依赖、在错误域生成工作或漏掉已证改写。
- 修正要求：用现有 Registry 接口分别登记单域与双域测试格式，检验域过滤、依赖闭包、重放计划与未变跳过。真实快照摘要、持久检查点与缺行判定仍由下游专题承接。

#### VCA-T9-R1-F4 · P2 · Codex 更正证据不足时只验证旧量保留

- 位置：`internal/ingest/adaptertest/suite.go` 的改写检查与 `fixtures.go` 的 Codex 夹具；产品 `internal/usage/codex_history.go`。
- 复现：变异「`putCodexHistoryConflict` 直接返回成功」存活；原产品改写后待核数为 1，变异后为 0，候选用例都通过。
- 真实触发可能性：同一响应出现冲突向量即触发，后果是新证据被静默忽略，旧总量仍正确。
- 修正要求：经公开扫描入口构造冲突、相同输入再扫与独立后续回合，检查待核持久、证据幂等与新回合入账；可用只读结果观察器，不复制合并算法。

### 逐项核对

| 项目 | 判断 |
| --- | --- |
| 公开扫描七项检查，三个内置客户端 | 通过；Codex 改写一项断言不足，见 F4 |
| 夹具 | 齐备。Codex 四类双写、明文与压缩与归档副本；Claude 带与不带 requestId；Antigravity 原生根与 ACP 根 |
| 接口层用例 | manifest 摘要、谱系键、记录族、证明关系分派有效；发现与闭包见 F1–F3 |
| 测试替身 | 未发现替身实现产品合并、令牌提交或谱系决策 |
| 14 个跳过用例 | 统一原因跳过；临时移除跳过后全部实际执行并在扫描结果断言处失败，无空壳 |
| 隔离 | 通过。临时 HOME 与账号解析器注入，数据库夹具不使用实际 OpenCode 路径 |
| 变异 | 14 个有效变异击杀 9 个、存活 5 个；另 1 个编译无效不计 |

### 未由本任务覆盖

逻辑快照、容器复验与数据库适配器目前只有接口声明与 manifest 摘要函数，现行覆盖提交仍以字节端点为准。未发现无人承接的数据库场景。

- `incremental-ingest`：启用 14 个跳过用例；逻辑来源枚举与差集；覆盖令牌持久化与比较；零成员容器登记与条件提交；会话逻辑游标与待办；事务回滚、取消与提交失败；消费记录族与证明关系；用调用方实际 Registry 完成会话闭包清标。
- `opencode-support`：真实数据库准入与谱系证明；只读快照、WAL 视图与规范投影摘要；首次空观测与独立容器证据；成员与容器复验；原生会话与事件键编码。
- `claude-compact-usage`：sidecar 真实识别、准入与关联；迟到请求证明与跨来源配对；仅用量域发现与定向补扫；联合验证闭包完成与清标后不重读。

AC9 的公开扫描验收保留到下游接线完成，本任务不据此宣称 AC9 通过。

### 主控处置

四项全部修。F1 的产品缺陷在本任务内做最小修正：让完成入口按调用方的 Registry 计算依赖闭包，默认登记的现有行为不变；除此之外不改产品代码。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审信息

- 结论：PASS，综合评分 9.4/10。无新增发现，Round 1 四项全部关闭，产品最小改动符合既定范围且默认行为等价。
- 评审者：独立冷复评，只读；Antigravity `gemini-4-neon` high。修复者为 Codex `gpt-6.2-sol` high。
- 候选：`t3/versioned-client-adapters-conformance`，HEAD `9f2bc656615ec2330a07eab09b3f826f121e6a6b`，7 个新增测试与测试支持文件及一处产品改动 `internal/ingest/replay_pending.go`（+7/−1），合计 +1437/−1。指纹开始与结束均为 `d3de3712bfdfbbdfb2f89528f1ceeda2ba9c479d`。
- 方法：逐项核验四项关闭、产品改动等价性与调用方一致性、新增断言有效性与隔离；临时 overlay 重做 Round 1 存活的 5 项变异并追加 7 项。
- 未覆盖：全仓、全量 race、带 `agentdeck_acceptance` 标签的用例；下游专题承接范围同 Round 1。

### 关闭判断

| 编号 | 状态 | 依据 |
| --- | --- | --- |
| `VCA-T9-R1-F1` | 关闭 | 完成入口抽为登记上的方法，包级入口委托默认登记，现有调用方不受影响。两个闭包用例在真实 SQLite 事务上经产品接口验证部分完成不清、重启保留、同证幂等、新证升代、旧代不清新代、闭包清标与迟到成员不继承旧代 |
| `VCA-T9-R1-F2` | 关闭 | 断言用量域完整发现集合，并按发现结果校验重读集合精确为目标会话的主日志与 sidecar；其他会话、其他客户端与会话域不重读 |
| `VCA-T9-R1-F3` | 关闭 | 单域与双域数据库型格式登记，覆盖发现的域过滤、依赖闭包，以及重放计划对未变、改写、待办、迟到证据的处理 |
| `VCA-T9-R1-F4` | 关闭 | 经公开扫描入口与只读观察器验证冲突待核跨重开持久、相同输入重扫零变更且版本不变、后续独立回合正常入账。冲突改写后旧账转为脱离事实符合不撤回与原生响应账本契约，修复中改掉的是一处与契约不符的期望，没有放宽断言 |

### 观察

- 更正冲突用例没有在本用例内断言旧账的来源为脱离键；该行为已由同套件的改写用例断言，对应变异被击杀。不处理。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh`，带 `-timeout 60m -p 1`，按顶层用例计。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest/...` | 158 | 0 | 0 |
| `./internal/usage/` | 538 | 0 | 0 |
| `./internal/session/` | 252 | 0 | 0 |
| `-race ./internal/ingest/adaptertest/...` | 4 | 0 | 0 |

用量整包中 14 个叶子用例按计划跳过。新套件三轮累计 207 个叶子用例通过、42 个计划跳过、0 失败。`make vet`、`make check-whitespace`、`git diff --check` 通过。

### 变异

12 项全部被击杀，均有 `--- FAIL` 且正常编译：Round 1 存活的 5 项，以及完成入口回退默认登记、部分完成误清会话待办、来源待办删除去掉代际条件、证明比较去掉跨客户端独立判断、清单摘要漏捕获令牌、合并历史跳过脱离、识别结束时忽略未识别格式。

Verdict: PASS
Completion gate: VERIFIED
