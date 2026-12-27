---
status: active
topic: claude-compact-usage
subject: model-call-parser
---

# model-call-parser 任务评审

## Round 1 — 2026-12-20

### 📋 任务评审

📊 综合评分 8/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 必须修复的问题

**CCU-T1-R1-F1 · P2 · 待修复** — 现有断言未保护真实调用中显式为零的 5 分钟缓存写请求事实。

- 位置见 `internal/usage/claude_model_calls_test.go:191,212–220,226–264` 和 `internal/usage/testdata/claude-compact/facts.jsonl.record:2,4`。同请求测试只检查缺失与显式零是否导致歧义。请求事实测试覆盖 5m 正值、5m 缺失及 1h 零值，没有断言已报告的 5m 零值应为非空指针。
- 依据为架构「身份」第 112–113 行。拆分列与普通事件同义，复用 `claudeRequestFacts` 后仅覆盖来源和关联。共享的 `requestCount` 将缺失解释为未知，将显式零保留为已知值。
- 冻结语料 29/29 次 compact 都是 5m 为零且 1h 为正。仅变异 `internal/usage/claude_model_calls.go:214`，使 5m 为零时省略传给共享函数的该字段，仍保留事件 Token。原定向测试 61/61 通过。克隆对照触发 `--- FAIL: TestCCUCorpusR1`，29/29 条事实的 5m 均从已知零变成未知，事件数、Token 和偏移仍全部吻合。当前未变异解析器实测正确，缺口在回归保护。
- 💡 在现有测试或合成夹具加入缓存创建总量为正、5m 显式零、1h 等于总量的返回。断言事件两键均存在且数值精确，`Facts.CacheWrite5m` 非 nil 且指向零，`Facts.CacheWrite1h` 非 nil 且等于总量。保留缺失对照。复评应见该变异触发测试失败。

#### 🟡 建议改进

无其他确认的缺陷。下表两项未在真实样本复现的存活变异只记录测试边界。

#### 🟢 优点

- 逐行保留字节偏移，无法解析成对象的行计 malformed，非目标对象单独计数。按同文件 UUID 查送出，要求唯一、在前、双方为 compact 且同会话并匹配目录。未配对、未回答、空请求号、空或合成模型、时间缺失或非法均被逐条拒绝，同文件有效返回仍可入选。重复送出即使出现在返回之后也会使唯一性失效，符合整份文件唯一配对约束。
- 先判无用量，再分流带用量的非 compact。四列必填，提供的拆分同样校验。精确整数的十进制和指数形式可以通过，负数、非整数及溢出被拒绝。四列逐列判零避免求和溢出。迭代与顶层不等时保留顶层，拆分缺失和零值分别表示。
- 请求按首条有效返回排序，保留其 UTC 时间与偏移。模型、四列、拆分含键存在性及 UTC 日一致才合并。递增、递减、异模型含递增异模型、异拆分或跨日均按请求隔离一次，后续同值不能消除冲突。其余请求不受影响。
- 直接调用 `claudeRequestFacts`，仅覆盖来源与关联。fast、standard 优先，只有 speed 缺失且 service_tier 为 batch 时回退，空串、null、未知值均不回退。测试比较完整计数、候选值和请求事实。
- 纯函数没有调用方接线、数据库访问、移除指令或历史重置。解析不产生撤回动作。删除、移走后的历史保留及恢复幂等由后续写入任务验证。

#### 📝 总结

独立冷会话评审，Codex `gpt-6.3-astra`，档位 `high`。对照需求、架构「解析」「身份」与任务 1，采用源码审查、定向测试、独立结构解码与临时 Go overlay。工作树无本地 CodeGraph 索引，采用限定范围的源码核查。任务 1 解析行为与已见语料吻合，因 CCU-T1-R1-F1 未关闭，本轮不通过。未进行跨来源入账、成本区间重算、历史升级或全量验收。

分支 `t3/claude-compact-usage-design`，HEAD `d48b5f1ac798962e86536a3bad3511c02af92c58`。初末均只有 `internal/usage/claude_model_calls.go`、`internal/usage/claude_model_calls_test.go` 及 `internal/usage/testdata/claude-compact/` 下的 `facts.jsonl.record` 和 `pairing.jsonl.record` 新增。初末 `git diff HEAD -- internal | git hash-object --stdin` 均为 `32b85dd1aad7a47b20231d50076983224b00c0c0`。

**语料与夹具核对**

按需求所列快照 `20261210T042849` 克隆，文档登记的清单 SHA-256 为 `9896ea95a19f687476c760c3b415d88dbabbc62a022943af77a5b467d9c44060`，未直接访问封存清单。10 份文件、82 行，全部为模型调用附件，41 送出、41 返回，全部唯一配到在前送出且会话与目录一致。29 次 compact、8 次 recap、另两类各 2 次。后 12 次无用量。

| 判定 | 数量 |
| --- | ---: |
| Candidate | 29 |
| NoUsage、ignored_non_usage | 各 12 |
| Malformed、NonModelCall、UnsupportedSource、Unprovable、Zero、Ambiguous | 各 0 |
| unsupported、unsupported_usage | 各 0 |

独立解码与被测函数逐笔比对，8 个会话、29 个不同请求，模型数量按需求表顺序为 17/10/2，版本数量 12/17。会话、请求、模型、UTC 时间、偏移与六列 Token 匹配 29/29，执行档、版本、观察时间、来源、关联及拆分事实匹配 29/29。输入 117744、输出 392829、缓存读 12918328、缓存创建 51912。单项迭代等于顶层、拆分之和等于总量均为 29/29。与设计的解析侧核账一致。两份夹具逐行检查可见人造标识、时间、模型和计数，与克隆整行及会话、送出、请求标识比对均为零命中，未发现真实记录文本。

**变异清单与结果**

每项独立替换解析器，仅运行候选原测试。击杀均见 `--- FAIL` 且退出 1，存活均退出 0 并通过 61 项。共击杀 15/18，编译失败 0。表中用例省略公共前缀 `TestClaudeModelCall`。

| 变异 | 结果 |
| --- | --- |
| 送出查找固定为空 | 击杀，PairingAndMalformed |
| 取消先送后返约束 | 击杀，Eligibility |
| 忽略重复送出 | 击杀，Eligibility |
| 忽略归日差异 | 击杀，Deduplication |
| 后续同值清除先前冲突 | 击杀，Deduplication |
| 改按父 UUID 分组 | 击杀，Deduplication |
| 去掉行尾后按单字节换行计算偏移 | 击杀，PairingAndMalformed |
| speed 空值也回退 | 击杀，RequestFacts |
| 仅在请求事实中丢失 5m 零值 | 存活，克隆对照失败，见 F1 |
| 仅凭缓存读和创建判零 | 存活，快照无双缓存列同时为零的 compact，未复现 |
| Token 映射长度相同时忽略数值差异 | 击杀，Deduplication |
| null 用量不再算无用量 | 击杀，Eligibility |
| 使用首条迭代替换顶层 | 击杀，RequestFacts |
| 放行非空非法时间 | 击杀，PairingAndMalformed |
| 取消有理数整数性检查 | 击杀，TokenValidation |
| 仅送返双方均非 compact 才记不支持 | 击杀，Eligibility |
| 跳过同请求同父送出的后续返回 | 存活，快照无此类冲突，未复现 |
| 同时在事件与事实中丢弃 5m 零值 | 击杀，Deduplication |

**命令与结果**

临时 HOME、状态目录和测试日志，Go 1.27.4。下列变量指向本轮临时文件与克隆。

- `scripts/run-go-test.sh ./internal/usage -run 'TestClaudeModelCall'` 退出 0，5 个顶层用例，含子用例 61 项通过，0 跳过。
- `go vet ./internal/usage`、`gofmt -l internal/usage`、`git diff --check` 均退出 0，无输出。
- `scripts/real-corpus.sh clone 20261210T042849 "$HOME/clone"` 退出 0，使用封存根目录环境变量，无状态克隆。
- `scripts/run-go-test.sh ./internal/usage -overlay "$root/probe.json" -run '^TestCCUCorpusR1$'` 首次退出 1，包内 TestMain 重设 HOME 导致探针未找到文件。改由专用 CCU_CLONE_HOME 传入克隆后退出 0，1/1 通过。
- `scripts/run-go-test.sh ./internal/usage -overlay "$HOME/$id.json" -run 'TestClaudeModelCall'` 分别运行 18 个变异，退出码见表。
- `scripts/run-go-test.sh ./internal/usage -overlay "$root/contrast.json" -run '^TestCCUCorpusR1$'` 叠加事实字段变异与空指针安全检查，退出 1，1 项实际断言失败，5m 已知零缺失 29 次。

#### 下一步指令

修复：claude-compact-usage / model-call-parser

仅补齐 CCU-T1-R1-F1 的合成测试与断言。

## Round 2 — 2026-12-20

### 📋 任务评审

📊 综合评分 9/10

Verdict: PASS
Completion gate: NOT_VERIFIED

#### 🔴 必须修复的问题

无。上轮唯一 OPEN 的 CCU-T1-R1-F1 已关闭，本轮没有新的确认缺陷。

#### 🟡 建议改进（测试边界，不计缺陷）

下面三个存活变异涉及的数据形态在冻结快照 `20261210T042849` 里都没有出现：同一文件内同请求多条返回为 0，compact 返回的 `cache_creation` 29/29 为对象。按 Round 1 的同类口径，只记为测试边界，不编号，不影响结论。当前解析器在这三处的行为都正确，缺的只是回归保护。是否补测由主控决定。

1. **拆分数值差异只靠键集区分**（变异 D8 存活）。`internal/usage/claude_model_calls.go:110` 用 `maps.Equal` 比较整个 Token 映射，确实能把「四列相同、拆分键相同但拆分值不同」判为歧义。但 `TestClaudeModelCallDeduplication` 的拆分冲突用例（`DifferentSplit`、`AbsentVersusZeroSplit`、`AbsentVersusZero1hSplit`）都是键集不同。如果把比较改成「四列逐值加拆分键集」，测试仍然通过。架构「解析」要求缓存拆分一致才能合并。若补测：加一组首条 `{5m:0,1h:7}`、后续 `{5m:7,1h:0}`、四列相同的用例，期望 `Ambiguous:1`。
2. **歧义按请求计一次未受保护**（变异 D4 存活）。架构「字段处置」第 175 行规定 `unsupported`、`unsupported_usage` 按候选去重。现有用例每个请求最多只有一条冲突返回，所以把计数改成每条冲突返回各加一次，测试测不出来。若补测：在同请求下放两条互不相同的冲突返回，期望 `Ambiguous:1`、`unsupportedUsage()==1`。
3. **`cache_creation: null` 视同缺失未受保护**（变异 Z7 存活）。`internal/usage/claude_model_calls.go:195` 专门把 null 当作没有拆分，和普通 Claude 解析（`internal/usage/usage.go:2429`，非对象一律按缺失处理）同义。测试只覆盖了非对象 `[]` 判不可证明，没有覆盖 null 正常入选。去掉 null 分支后 null 会被判为不可证明，测试依然通过。若补测：在四列为正、`cache_creation` 为 null 的返回上，期望 `Candidate:1`，Token 映射里没有两个拆分键，`CacheWrite5m`、`CacheWrite1h` 为 nil。

#### 🟢 优点

- 本轮只改了测试和合成夹具。解析器文件的修改时间早于 Round 1 评审记录的写入时间。Round 1 引用的行号（第 214 行把拆分写进事实）与当前内容一致。Round 1 描述的各项判定（配对唯一性、先送后返、逐列判零、拆分缺失与零值的区分、`speed` 回退、首条有效返回排序与 UTC 归日合并）都能在当前文件中逐一对上。
- `TestClaudeModelCallRequestFacts` 新增 `5m-explicit-zero`（5m 显式为 0，1h 等于总量 7）和对照组 `5m-absent`。用 `reflect.DeepEqual` 对完整 `RequestFacts` 做精确比较，同时核对 Token 映射里两个拆分键都在、数值精确。上轮遗漏的请求事实因此有了直接保护。
- `TestClaudeModelCallTokenValidation` 新增四个「只有一列非零」的用例，同时断言值为零的列在事实中是已观察到的零，不是 nil。这既关闭了「仅凭缓存读和创建判零」的边界，也顺带保护了四列总量的显式零事实（补测变异 Z10 被击杀）。
- 新增 `TestClaudeModelCallSameParentReturns`，覆盖同一送出下的后续返回：同值、冲突、先同值后冲突、有效之后跟非法时间。同时断言无关请求不受影响，关闭了「跳过同请求同父的后续返回」边界。
- 夹具仍是按字段结构合成的：标识一律以 `fixture-` 或 `req-` 加用例名构成，时间在 2001 年，版本为 `1.0.0`、`9.8.7`，计数都是个位或两位小数。扫描结果中没有 UUID 形态、请求号或消息号形态、真实模型名、2020 年代日期、本机路径或正文内容。

#### 📝 总结

独立冷会话复评，与 Round 1 的 Codex 评审属于不同 harness。对照架构「来源形态」「解析」「身份」以及任务 1 的覆盖清单，采用源码审查、定向测试和临时 Go overlay 变异。Round 1 的三个存活变异都已被击杀，失败来自真实断言，不是编译错误。CCU-T1-R1-F1 和两个测试边界全部关闭。另外独立挑选的 36 个变异击杀了 32 个，存活的 4 个中：P10 在产品层面没有可观察差异，按等价处理；其余 3 个是上面列出的测试边界，对应的数据形态在快照中为 0。本轮没有进行语料核对、跨来源入账、计价或历史升级验证。

分支 `t3/claude-compact-usage-design`，HEAD `d48b5f1a`。候选文件为新增的 `internal/usage/claude_model_calls.go`、`internal/usage/claude_model_calls_test.go`、`internal/usage/testdata/claude-compact/facts.jsonl.record`、`pairing.jsonl.record`（intent-to-add）。评审开始和结束时 `git diff HEAD -- internal | git hash-object --stdin` 都是 `839ef3b78cec3f0145b339263d846e10284e9184`，工作区状态没有变化。工作区里未跟踪的评审记录不属于候选，也未改动。

#### 上轮发现处置

| 编号 | 上轮状态 | 本轮处置 | 依据 |
| --- | --- | --- | --- |
| CCU-T1-R1-F1（P2） | 待修复 | 已关闭 | 重做变异「仅在请求事实中丢失 5m 零值」，`TestClaudeModelCallRequestFacts/5m-explicit-zero` 在 `claude_model_calls_test.go:318` 断言失败，退出 1 |
| 测试边界：仅凭缓存读和创建判零 | 记录 | 已关闭 | 重做该变异，`TokenValidation/InputOnly`、`OutputOnly` 在第 167 行计数断言失败，退出 1 |
| 测试边界：跳过同请求同父的后续返回 | 记录 | 已关闭 | 重做该变异，`SameParentReturns/Conflict`、`ConflictAfterEqual` 在第 262 行计数断言失败，退出 1 |

#### 变异清单与结果

每项都通过 `go test -overlay` 替换解析器，候选文件保持原样，只运行 `TestClaudeModelCall` 定向用例。「击杀」表示日志中出现 `--- FAIL` 且退出 1，所有变异的编译失败数为 0。表中用例名省略公共前缀 `TestClaudeModelCall`。

| 编号 | 变异 | 结果 |
| --- | --- | --- |
| R1-F1 | 仅在请求事实中丢失 5m 显式零 | 击杀，RequestFacts/5m-explicit-zero |
| R1-B1 | 仅凭缓存读和缓存创建两列判零 | 击杀，TokenValidation/InputOnly、OutputOnly |
| R1-B2 | 跳过同请求同父送出的后续返回 | 击杀，SameParentReturns/Conflict、ConflictAfterEqual |
| Z1 | 仅在请求事实中丢失 1h 显式零 | 击杀，RequestFacts/standard |
| Z2 | 拆分显式零在 Token 与事实中同时丢弃 | 击杀，Deduplication/AbsentVersusZero*、RequestFacts |
| Z3 | 缺失拆分按零写入 Token 与事实 | 击杀，Deduplication/SameValueWithSplit、RequestFacts/5m-absent |
| Z4 | 仅事实中把缺失的 5m 当作零 | 击杀，RequestFacts/5m-absent、standard |
| Z5 | 忽略 `speed` 是否存在，一律写入 | 击杀，RequestFacts/batch |
| Z6 | `speed: null` 视同缺失（允许 batch 回退） | 击杀，RequestFacts/null |
| Z7 | `cache_creation: null` 判不可证明 | **存活**，测试边界 3 |
| Z8 | 丢弃 `service_tier` | 击杀，RequestFacts/batch |
| Z9 | 判零时忽略输出列 | 击杀，TokenValidation/OutputOnly |
| Z10 | 四列总量的显式零不写入事实 | 击杀，TokenValidation 四个单列用例 |
| D1 | 后续返回一律不比较 | 击杀，Deduplication 多项 |
| D2 | 后续同值返回替换首条（时间与偏移改用后者） | 击杀，Deduplication/SameValue*、SameParentReturns |
| D3 | 不比较模型 | 击杀，Deduplication/SameValueDifferentModel |
| D4 | 歧义按每条冲突返回计数，而非按请求 | **存活**，测试边界 2 |
| D5 | 歧义请求仍保留首条 | 击杀，Deduplication 多项 |
| D6 | 归日按原始本地时间而非 UTC | 击杀，Deduplication/DifferentUTCDay、SameValueSameUTCDay |
| D7 | 不比较归日 | 击杀，Deduplication/DifferentUTCDay |
| D8 | 拆分只比键集，不比数值（四列仍逐值） | **存活**，测试边界 1 |
| P1 | 允许空会话 | 击杀，Eligibility/EmptySession |
| P2 | 不校验送出会话 | 击杀，Eligibility/SentSessionMismatch |
| P3 | 不校验会话目录 | 击杀，Eligibility/ReturnSessionMismatch |
| P4 | 重复送出标记只沿用、不置位 | 击杀，Eligibility/DuplicateSend |
| P5 | `isAnswered` 仅在 false 时拒绝 | 击杀，Eligibility/MissingAnswered |
| P6 | 来源判定先于无用量判定 | 击杀，Eligibility/NonCompactWithoutUsage |
| P7 | 不校验送出来源 | 击杀，Eligibility/NonCompactSend |
| P8 | 放行 `<synthetic>` 模型 | 击杀，Eligibility/SyntheticModel |
| P9 | 空行跳过、不计 malformed | 击杀，PairingAndMalformed |
| P10 | 来源判定移到不可证明判定之后 | 存活，按等价处理：只在「非 compact、带用量且同时不可证明」时改变内部细分，两者都汇入 `unsupported`、`unsupported_usage`（架构第 92、93、175 行），产品输出无差异 |
| T1 | 事件时间不归一为 UTC | 击杀，PairingAndMalformed、Deduplication、RequestFacts |
| T2 | 事件时间截到秒 | 击杀，多项 |
| T3 | 事实观察时间使用原始时间串 | 击杀，RequestFacts 多项 |
| T4 | 放行非法时间 | 击杀，PairingAndMalformed、SameParentReturns/InvalidTimeAfterValid |
| F1 | 不传生产者版本 | 击杀，RequestFacts 全部 |
| F2 | 不覆盖 Association | 击杀，RequestFacts 全部 |
| N1 | 接受负数计数 | 击杀，TokenValidation/Negative、Negative5m |
| N2 | 拆分非法时不拒绝 | 击杀，TokenValidation/Negative5m、Fraction1h、NullSplitCount |

合计 39 个变异：击杀 35 个，存活 4 个（1 个等价，3 个测试边界），编译失败 0 个。另外，`sent.offset >= r.offset` 改为 `>` 属于等价变异（不同行的偏移不可能相等），未单独运行。

#### 实际运行的命令与结果

HOME、状态目录和测试日志都使用临时目录，Go 1.27.4。没有读取任何真实会话数据或语料。

- `scripts/run-go-test.sh ./internal/usage -run 'TestClaudeModelCall'`：退出 0。6 个顶层用例加 65 个子用例，共 71 项通过，0 失败，0 跳过。
- `go vet ./internal/usage`：退出 0，无输出。
- `gofmt -l internal/usage`：退出 0，无输出。
- `git diff --check`：退出 0，无输出。
- `scripts/run-go-test.sh ./internal/usage -overlay "$mut/<id>.json" -run 'TestClaudeModelCall'`：39 个变异逐个运行，退出码和失败用例见上表。
- `git diff HEAD -- internal | git hash-object --stdin`：开始和结束时都是 `839ef3b78cec3f0145b339263d846e10284e9184`。

## Round 3 — 2026-12-20

### 📋 任务复评

📊 综合评分 9/10

Verdict: PASS
Completion gate: VERIFIED

#### 🔴 必须修复的问题

无。CCU-T1-R1-F1 维持关闭，Round 2 的三个测试边界均已补齐。未发现新的可复现缺陷。

#### 🟡 建议改进

无新增建议。评分保留一分，原因是缺少上一轮测试文件原文，无法逐行核验历史差异。当前断言和独立变异结果支持本轮结论。

#### 🟢 优点

- 三个新增用例分别隔离拆分数值、同请求冲突次数和空拆分对象的语义。三个变异各自只使对应子用例及其父用例失败。
- 新输入沿用 `fixture-session`、`fixture-model`、`fixture-split`、`fixture-sent` 和 `req-*` 等合成标识，时间在 2001 年，计数为小整数。只构造附件元数据与用量，没有真实标识、路径、提示词或正文。

#### 📝 总结

独立冷上下文复评，Codex `gpt-6.3-astra`，推理档位 `high`。依据架构「解析」「身份」「字段处置」及任务 1，对照前两轮评审记录，检查源码与断言，并逐个用 Go overlay 替换解析器回放变异。仅评估单文件解析和合成测试，未接触真实会话、运行中的安装、App Group 或真实状态目录，未验证跨来源入账与后续任务。

分支 `t3/claude-compact-usage-design`，HEAD `d48b5f1ac798962e86536a3bad3511c02af92c58`。评审对象为 `internal/usage/claude_model_calls.go`、`internal/usage/claude_model_calls_test.go` 和 `internal/usage/testdata/claude-compact/` 下的 `facts.jsonl.record`、`pairing.jsonl.record`。开始和结束时 `git diff HEAD -- internal | git hash-object --stdin` 均为 `a315037b6fe2fc996af561aeeec6459b8a9abd7b`。

**与 Round 2 的对照**

- 解析器当前 blob 为 `875507d655990488672c35b025e2e9e1763265a1`。第 66–91、143–146 行保留字节偏移、唯一送出、顺序和会话检查。第 95–128、170 行保留首次有效返回顺序、UTC 归日和按请求去重，第 110 行仍逐值比较完整 Token 映射。第 153–156、164–165、171–173 行保留 speed 存在性、四列判零和共享事实生成。第 195、205–214 行仍区分 null、拆分缺失和显式零。逐项与前轮记录一致，未见解析器行为变化。
- Round 2 指纹 `839ef3b78cec3f0145b339263d846e10284e9184` 对应未提交候选，没有取得该轮测试原文。委派说明所列 +28/−9 无法逐行复原。按已记录的断言核对，测试第 161–186 行仍比较完整计数、候选数、Token 映射和显式零事实，第 219–241、280–295 行仍检查独立请求、首条时间、偏移和用量，第 323–337 行仍精确比较完整事实及两个拆分键。前轮记录的 6 个顶层和 65 个子用例与本轮新增 3 个子用例后的总数相符。下列历史变异抽查未发现保护减弱。

#### 上轮发现处置

| 编号或边界 | 本轮处置 | 证据 |
| --- | --- | --- |
| CCU-T1-R1-F1（P2） | 维持关闭 | 仅丢弃事实中的 5m 显式零，`RequestFacts/5m-explicit-zero` 在第 337 行失败 |
| D8 | 已补齐 | 第 245–256 行保持同模型、同 UTC 日、四列和拆分键不变，5m/1h 由 0/7 改为 7/0。要求歧义及不支持各 1，候选 0 |
| D4 | 已补齐 | 第 260–287 行同一请求输出依次为 3、4、5。要求歧义和 `unsupportedUsage()` 各 1，唯一保留的候选为无关请求 |
| Z7 | 已补齐 | 第 149、168–178 行要求 `cache_creation: null` 产生 1 个候选，Token 仅含原四列，两个拆分事实均为 nil |

#### 变异清单与结果

每个变异独立应用于原解析器。12/12 均退出 1，日志包含对应的 `--- FAIL` 和断言差异，编译失败、panic 均为 0。下表省略用例公共前缀 `TestClaudeModelCall`，行号指向本轮测试文件。

| 来源 | 变异 | 失败用例与观察 |
| --- | --- | --- |
| D8 | 四列逐值比较，两个拆分仅比键集 | `Deduplication/DifferentSplitValues` 第 252 行，误得歧义 0、候选 1 |
| D4 | 每条冲突返回都累加歧义 | `SameParentReturns/MultipleConflictsCountOnce` 第 281 行，歧义及不支持均误得 2 |
| Z7 | 去掉 null 视同缺失的分支 | `TokenValidation/NullCacheCreation` 第 168 行，误得不可证明 1、候选 0 |
| Round 1 | 取消先送后返 | `Eligibility/ReturnBeforeSend` 第 117 行 |
| Round 1 | 忽略归日差异 | `Deduplication/DifferentUTCDay` 第 224 行 |
| Round 1 | 去掉有理数整数性检查 | `TokenValidation/Fraction` 第 162 行 |
| Round 2 · R1-F1 | 仅在事实里丢弃 5m 显式零 | `RequestFacts/5m-explicit-zero` |
| Round 2 · R1-B1 | 仅凭两列缓存用量判零 | `TokenValidation/InputOnly`、`OutputOnly` |
| Round 2 · R1-B2 | 跳过同请求同父后续返回 | `SameParentReturns/Conflict`、`ConflictAfterEqual` |
| Round 2 · Z10 | 四列显式零均不写入事实 | `TokenValidation/OutputOnly` 等四个单列用例 |
| Round 2 · D2 | 后续同值返回覆盖首条 | `SameParentReturns/Equal`、`Deduplication/SameValueSameUTCDay` |
| Round 2 · Z4 | 仅在事实里把缺失的 5m 填零 | `RequestFacts/5m-absent` 及第 177 行拆分缺失断言 |

#### 实际运行的命令与结果

Go 1.27.4，临时 HOME、状态目录和日志。未跑全量。

- `scripts/run-go-test.sh ./internal/usage -run 'TestClaudeModelCall'` 退出 0，6 个顶层、68 个子用例，共 74 项通过，0 失败、0 跳过。
- `go vet ./internal/usage`、`gofmt -l internal/usage`、`git diff --check` 均退出 0，无输出。
- `scripts/run-go-test.sh ./internal/usage -overlay "$R/$id.json" -run 'TestClaudeModelCall'` 分别运行 12 次，结果见上表。未修改工作树中的候选文件。
