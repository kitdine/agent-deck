---
status: active
topic: versioned-client-adapters
subject: format-recognition
---

# format-recognition 任务评审

## Round 1 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 7/10。识别、缓存、输出通道和词表符合合同；扣分在升级后的真实误报，以及会话域和压缩路径的测试缺口。
- 评审者：独立冷评审者，第 1 轮，只读；Claude `claude-opus-5-6`，medium。实现者为 Codex `gpt-6.3-astra`，medium。
- 候选：`t3/versioned-client-adapters`，HEAD `d76a3fb766b2d2e84862ae54e3ce56e35312e4de`，21 个文件；候选指纹 `b72656ba332ffc32b984186f2c1c473ce7a9d0e0`，开始与结束一致。系统自带的 Apple Git 2.50.1 算出的指纹不同，核对须用仓库日常使用的较新 git。
- 方法：对照条文读代码；在临时副本里跑定向测试、反例和 29 项变异；用冻结语料克隆复核；按隔离方式跑原生选择器。
- 未覆盖：没有用真实 CLI 对整份语料做端到端扫描，语料复核直接调用解码器和识别器；没有跑全仓；`VCA-T7-R1-F1` 的旧行是清空新列模拟的，没有用真实的 v0.10.0 状态库升级。

### 任务节逐项对照

| 条目 | 实现 | 用例保护 |
| --- | --- | --- |
| 三种格式的识别 | 有 | `TestRecognitionStructures` |
| 不发布、不前进游标、保留事实 | 有 | 有；用量域压缩来源与会话域 Antigravity 缺，见 `VCA-T7-R1-F2` |
| 旧的空格式行追加 | 误报，见 `VCA-T7-R1-F1` | 缺 |
| 作为被记住的失败保存，watch 不待重试 | 有 | `TestScanUnrecognizedWatchSettles` 等 |
| 同一代际第二轮不重读 | 两域都有 | 用量域有，会话域缺 |
| 修订、识别版本或文件变化后重读 | 有 | 有；缓存键的格式 ID 与优先级两项缺 |
| 之后被识别只计一次 | 有 | `TestUnrecognizedRetainsUsageAndResumesOnce` |
| 零字节与纯空白完成两域覆盖，不阻断 OTel 结算 | 有 | 两域的覆盖用例 |
| 前导 event_msg 后半行元数据续写 | 有 | `TestRecognitionCodexTailAndCompression` |
| 非空白半行保留原判定 | 有 | 只有半行的有；未知完整行加半行缺 |
| 越过首批预算、混合有效行、无 requestId、同 type 异构 | 有 | `TestUnrecognizedRetainsUsageAndResumesOnce` |
| 空压缩文件、压缩错误优先 | 有 | `TestRecognitionCodexTailAndCompression` |
| 文本、JSON 顶层 partial、NDJSON 终态 | 与 CLI 标本一致 | `TestScanUnrecognizedChannels` |
| doctor、Go 词表、JSON 夹具、Swift 原因集合 | 四处一致 | doctor 整包与两个原生用例 |
| `format_id` 识别后写入 | 有 | 有 |
| 语料零误报 | 整文件读取为 0 | 不覆盖 `VCA-T7-R1-F1` 的增量路径 |
| 范围 | 未越界 | 没有改 `internal/watch`、文档或任务 8 至 11 的内容 |

### 实现期间两项主控裁定的复核

- 强制重建先查无法识别的缓存：实现结论成立，符合架构「强制重放也先检查该判断」。可识别的 Antigravity 仍重读，其它失败原因仍重试。但「不冲突」的理由不完整：`cli-design.md` 关于压缩来源失败记忆的一段还写着 `usage rebuild` 与 `session rebuild` 重读每个来源，这与新规则字面冲突。任务 11 要同步的是这一段，不只是 Antigravity 强制重建那一句。
- 六处旧夹具改为可识别的最小内容：成立。三处改为 session_meta、两处改为 custom-title、一处改为空白，断言没有改动或放宽。

### 发现

#### VCA-T7-R1-F1 · P2 · 旧来源行追加纯元数据时被误报为无法识别，强制重建也清不掉

- 位置：`internal/usage/usage.go:1674`、`:1828`；`internal/session/session.go:1077`；`internal/session/rollout.go:91`。
- 原因：只有已存格式号非空时才承认已证前缀。从 v0.10.0 升级来的行格式号为空，两域修订号没变，不会从头重读，于是只凭追加的后缀判定。
- 条文：架构「空格式旧行用默认格式复用原检查点」「追加保持已证前缀的格式」；持久化表「空值按默认格式处理」；AC4 整源异构才报告、零误报。
- 复现：扫描一条正常的 Claude 用量记录；清空用量行的 `format_id`（会话域移除 `parser_context` 里的 `format_id`）；追加 `last-prompt` 与 `cost-state` 再扫描。两个域都报 `source_format_unrecognized`，游标停在旧位置；Codex 追加 `item_completed` 结果相同。用量域再执行 `usage rebuild` 仍报同一问题。格式号非空的对照组全部正常。
- 真实触发可能性：高。条件是 v0.10.0 已扫到最后一条可识别记录，升级后该文件第一次新增的只有元数据，例如升级时会话还开着、之后没有新对话就退出。语料里 4,918 个 Claude 文件有 4,861 个以识别规则不认的记录结尾，其中 4,859 个以 `cost-state` 收尾；有 52 个文件在最后一条可识别记录 60 秒之后仍被写入。
- 影响：正常文件被长期报为无法识别，直到再有新对话或登记变化。已计用量不丢。Codex 后缀若带用量记录会延迟计入，此点未单独验证。
- 建议：旧行格式号为空且后缀无法判定时，从文件开头取证后再下结论，或承认已提交的有效前缀；空白代留下的空格式行要区分开。两域都补「旧行加纯元数据追加」与「已识别行加纯元数据追加」的用例。

#### VCA-T7-R1-F2 · P3 · 任务节点名的若干行为没有用例保护

- 位置：`internal/session/recognition_test.go`、`internal/usage/recognition_test.go`、`internal/ingest/recognition_test.go`。
- 条文：任务 7 测试要点「每种格式的识别、未定和无法识别各有夹具」「同一代际第二轮不重读」「非空白半行保留原判定」「两个域各自报告」；架构关于缓存键组成的一条。
- 缺口，对应存活的变异：会话域缓存命中后不重读（普通扫描与强制重建）；会话域 Antigravity 无法识别时不发布；用量域压缩 Codex 无法识别时不发布；未知完整行加非空白半行应为未定；缓存键中的格式 ID 与优先级。
- 真实触发可能性：现在没有用户影响，前四类用黑盒反例核对过行为正确，缓存键两项由读代码确认。风险在后续改动：语料里 2,305 个 Codex 来源有 2,044 个是压缩文件，正落在未保护的路径上。
- 建议：逐项补用例，确认对应变异被击杀。

### 观察

- Claude 识别规则没有列 `ai-title`、`last-prompt`、`mode`、`session-owner` 等类型。语料里有 437 个文件以这类记录开头；能比对时间的 407 个里，首条可识别记录都不晚于文件创建时间，没有看到会误报的窗口。
- `usage rebuild` 只为这一个原因额外输出带路径的警告，其它原因仍只有 `usage_source_rebuild_failed`。
- 全部是损坏行的明文文件按「空」处理，不报格式问题；由读代码得出，未实测。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh` 执行，按顶层用例计数。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest/...` 整包 | 151 | 0 | 0 |
| usage 任务选择器 | 27 | 0 | 0 |
| usage 夹具与登记 | 9 | 0 | 0 |
| session 任务选择器 | 5 | 0 | 0 |
| session 夹具与登记 | 6 | 0 | 0 |
| doctor 与 watch 整包，首次 | 84 | 3 | 1 |
| doctor 整包复跑，`-p 1` | 62 | 0 | 1 |
| desktop | 4 | 0 | 0 |
| cmd/agentdeck | 49 | 0 | 0 |
| store | 4 | 0 | 0 |
| 原生两个选择器 | 2 | 0 | 0 |

- 首次失败的 3 个都是 LaunchServices 登记用例超时，当时系统负载超过 200，复跑全过，与本次改动无关。
- 跳过的是 `TestNativeRegistrationReadOnlyAcceptance`。
- `make vet`、`make check-whitespace`、`git diff --check` 通过。

### 语料结果

| 来源 | 数量 | 判为无法识别 | 读取错误 |
| --- | ---: | ---: | ---: |
| Codex（明文 261，压缩 2,044） | 2,305 | 0 | 0 |
| Claude | 4,918 | 0 | 0 |
| Antigravity 原生日志 | 99 | 0 | 0 |
| Antigravity ACP 日志 | 183 | 0 | 0 |
| Antigravity 仅摘要 | 42 | 0 | 0 |

任务节写的 Antigravity 120 个来源是冻结状态库里的旧行数（库中共 8,656 行来源，其中 Antigravity 正好 120 行，全部在原生根下），不是当前来源数。仅摘要来源没有日志可供取证，不计入识别样本合理。

### 变异

29 项，击杀 19 项，存活 10 项，计入的击杀项均有 FAIL 行且正常编译。

| 变异 | 结果 |
| --- | --- |
| 未识别仍发布：用量明文、用量 Antigravity、会话明文、会话压缩 | 击杀 |
| 未识别仍发布：用量压缩、会话 Antigravity | 存活，`VCA-T7-R1-F2` |
| 未识别前进游标；识别后重复计；不写 `format_id`；失败不记住 | 击杀 |
| 缓存命中仍重读：用量 | 击杀 |
| 缓存命中仍重读：会话；强制重建不查缓存：会话 | 存活，`VCA-T7-R1-F2` |
| 缓存键少识别版本、少域、少物理指纹；修订变化不重读；忽略登记摘要 | 击杀 |
| 缓存键少格式 ID、少优先级 | 存活，`VCA-T7-R1-F2` |
| 空文件判为无法识别；空白尾部覆盖（两域） | 击杀 |
| 强制重建跳过可识别 Antigravity；强制重建不查缓存：用量 | 击杀 |
| 已识别行的追加不承认前缀（两域） | 存活，`VCA-T7-R1-F1` |
| 忽略待续半行（用量、全局） | 存活，`VCA-T7-R1-F2` |

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 2 — 2026-12-23

### 评审信息

- 结论：FAIL，综合评分 8/10。`VCA-T7-R1-F1` 已关闭，用真实旧版二进制升级复核没有误报。`VCA-T7-R1-F2` 还差「待续半行」的接线用例。另外，本任务让 3 个既有用例稳定失败，任务选择器没有选到它们。
- 评审者：独立冷复评，只读；Claude `claude-opus-5-6` medium。未参与实现、修复或第 1 轮评审。修复者为 Codex `gpt-6.3-astra` medium。
- 候选：`t3/versioned-client-adapters`，HEAD `d76a3fb766b2d2e84862ae54e3ce56e35312e4de`，未提交。指纹开始与结束均为 `6aed82e26a6d75bb11128edef917bea81f57e242`。
- 方法：对照条文读代码；在临时副本里跑定向测试、反例和变异；用真实 v0.9.0、v0.10.0 二进制建旧状态库，再由候选 CLI 升级扫描；用冻结语料克隆复核。发现选择器外的失败后，补跑受影响的包，并逐个与 HEAD 对照。
- 未覆盖：v0.9.0 全量状态库升级只跑到 7,547 个来源中的约 5,300 个；原生选择器没有重跑；没有跑全仓和 race。

### 第 1 轮发现的关闭判断

#### VCA-T7-R1-F1 · 已关闭

- 正向：v0.10.0 二进制扫描 440 个真实文件建库，追加纯元数据后由候选扫描。两域误报 0，格式号全部写入，游标全部到末尾，无来源重置，用量总数不变。v0.9.0 建库重复一次，误报同样为 0。
- 灵敏度：关掉完整复核的对照构建在同一批数据上输出 894 次 `source_format_unrecognized`。
- 不重复计：`usage rebuild` 与 `session rebuild` 后，用量事件数、输入和输出合计都不变。
- 反方向：整源异构的旧行，以及空白代后追加异构内容的行，共 5 个来源，两域都报告，旧行保留，强制重建也不改动。
- 代价：只有旧行无格式号且后缀无法判定时才整读，每域一次；识别成功后写入格式号，失败后进入缓存，之后都不再整读。最大文件单域耗时（高负载下）：Claude 302 MB 为 4.3 秒，Codex 明文 101 MB 为 2.3 秒，Codex 压缩 44 MB 为 3.7 秒。
- 并发改写：整读前后对来源做追加、截断或替换，两域共 34 种组合，游标都没有越过计划范围，没有误报，下一轮恢复正常，没有漏计或重复。
- 识别版本升级：版本号只进入「无法识别」失败的缓存键。v0.10.0 状态升级且来源不变时，440 个来源全部跳过，用量不变。

#### VCA-T7-R1-F2 · P3 · 未关闭，剩一项

- 已补齐并确认被击杀：会话域缓存命中、强制重建查缓存、会话域 Antigravity 不发布、用量域压缩来源不发布、缓存键的格式 ID 与优先级、`Finish` 本身的待续判断。
- 仍缺：两域把未完成尾部传给识别器的接线没有用例保护，位置是 `internal/usage/usage.go` 的 `publishFacts` 与 `internal/session/session.go` 的对应调用。把实参 `tail` 或 `partial` 改成 `nil` 后，usage 与 session 整包都没有新增失败。
- 条文：任务 7 测试要点「非空白半行保留原判定」「两个域各自报告」；架构判定表 `Undecided`。
- 真实触发可能性：现在没有用户影响。风险在后续改动：扫描恰好落在客户端写到一半，而此前只有识别规则不认的完整记录时，新会话会被短暂误报。第 1 轮统计有 437 个 Claude 文件以这类记录开头。
- 建议：两域各加一个用例，内容为「未知完整行加半条有效记录，不报告；补全后识别」。

### 新发现

#### VCA-T7-R2-F1 · P2 · 三个既有用例因夹具无法识别而稳定失败

| 用例 | 夹具内容 |
| --- | --- |
| `internal/session/tree_test.go` `TestCodexSessionTreeLegacyCopyAlreadyReadOrGone` | `{}` |
| `internal/session/fact_repair_test.go` `TestFactRepairRestartsAfterUnindexedSuffixChanges` | `{"type":"x",…}` |
| `internal/usage/usage_test.go` `TestScanCostScalesLinearlyNotQuadraticallyWithLineCount` | `{"type":"irrelevant",…}` |

- 证据：三个用例在 HEAD 都通过，在未变异候选上单独运行都失败，错误均为 `source_format_unrecognized`。
- 真实触发可能性：用户不受影响，产品行为符合合同。但全量测试和拉取请求的 CI 必然失败，会阻断交付。
- 建议：改为可识别的最小内容，不放宽断言，然后整包跑 `internal/session` 与 `internal/usage`。
- 连带：`TestSessionOnlyWatchClassifiesWhileIdentityIsPending` 在 HEAD 已失败（归整包回归修复线），候选的失败内容多了 `source_unreadable`，因为它也用 `{}` 夹具，同类用例应再查一遍。

### 观察

- 「已识别行不承认前缀」的两个变异仍存活。有完整复核兜底，结果与原实现相同，只是每次追加元数据都会多整读一次；行为有保护，多余读取没有保护。
- 完整复核命中有效结构后仍读到文件末尾，可以提前结束。代价每个旧来源每域只有一次。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh`，按顶层用例计数。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/ingest/...` 整包 | 154 | 0 | 0 |
| usage、session、cmd、desktop、store 任务选择器 | 93 | 0 | 0 |
| 7 个新用例各跑 5 次 | 35 | 0 | 0 |
| session 整包 | 248 | 2 | 0 |
| usage 整包 | 535 | 1 | 0 |
| scanruntime 整包 | 131 | 5 | 1 |
| cmd/agentdeck 整包 | 643 | 5 | 5 |
| desktop 整包 | 135 | 0 | 2 |

- session 与 usage 的 3 个失败即 `VCA-T7-R2-F1`。
- scanruntime 5 个、cmd/agentdeck 5 个失败在 HEAD 上同样失败，归整包回归修复线，不归本任务。
- `make vet`、`make check-whitespace`、`git diff --check` 通过。

### 升级模拟与语料结果

| 升级样本（真实旧二进制建库） | 数量 | 误报 |
| --- | ---: | ---: |
| Claude 追加 `last-prompt`、`cost-state` | 160 | 0 |
| Codex 明文追加 `item_completed` | 140 | 0 |
| Codex 压缩，追加后重新压缩 | 105 | 0 |
| Codex 压缩，还原为明文后追加 | 35 | 0 |

语料识别（两域）：Codex 明文 261、Codex 压缩 2,044、Claude 4,918、Antigravity 日志 282，无法识别与读取错误均为 0。

### 变异

首轮 10 项存活变异重做，击杀 7 项，存活 3 项（用量接线忽略待续半行，见 `VCA-T7-R1-F2`；两域「已识别行不承认前缀」，结果等价）。本轮新增 7 项，击杀 6 项，存活 1 项（会话接线忽略待续半行，见 `VCA-T7-R1-F2`）。击杀项均有 `--- FAIL` 行且正常编译。

Verdict: FAIL
Completion gate: NOT_VERIFIED

## Round 3 — 2026-12-23

### 评审信息

- 结论：PASS，综合评分 10/10。两项遗留发现均已关闭，无新发现。
- 评审者：独立冷复评，只读；OpenCode `openai/gpt-6.2-sol` high。修复者为 Codex `gpt-6.3-astra` medium；第 1、2 轮评审者为 Claude。
- 候选：`t3/versioned-client-adapters`，HEAD `d76a3fb766b2d2e84862ae54e3ce56e35312e4de`，未提交。指纹开始与结束均为 `e14c60c23944d1faebbf7edf170667439d0f5f39`。在临时副本中逆向还原五个测试文件后复得第 2 轮指纹 `6aed82e26a6d75bb11128edef917bea81f57e242`；本轮增量 +94/−3，无产品改动。
- 范围边界：只核对第 2 轮两项发现的关闭与本轮修复引入的问题；产品逻辑沿用第 2 轮的核对结论。

### 发现的关闭判断

- `VCA-T7-R2-F1` 已关闭。三个既有用例只调整夹具，原断言逐字保留。线性扫描成本用例仍为 2,000 与 8,000 行、每行 100 字符填充、每档采样 3 次取最小值、上限 8 倍；首行只增加固定大小的非用量事件，每次扫描仍新建状态库并完整逐行读取解码，没有绕过被测路径。
- `VCA-T7-R1-F2` 已关闭。两域新增的接线用例各覆盖 Codex 与 Claude，未变异时各稳定通过 5 次；分别把用量域的 `tail`、会话域的 `partial` 实参改为 `nil` 后，两域均正常编译并因 `source_format_unrecognized` 失败（`--- FAIL: TestRecognitionUsageUnknownThenPartial`、`--- FAIL: TestRecognitionSessionUnknownThenPartial`）。
- `VCA-T7-R1-F1` 沿用第 2 轮的关闭结论。

### 新发现

无。

### 命令与结果

Go 测试均经 `bash scripts/run-go-test.sh -timeout 60m -p 1`，按顶层用例计数。

| 范围 | 通过 | 失败 | 跳过 |
| --- | ---: | ---: | ---: |
| `./internal/usage/` 整包 | 537 | 0 | 0 |
| `./internal/session/` 整包 | 251 | 0 | 0 |
| `./internal/ingest/...` 整包 | 154 | 0 | 0 |
| cmd/agentdeck 任务选择器 | 49 | 0 | 0 |
| desktop 任务选择器 | 4 | 0 | 0 |
| store 任务选择器 | 4 | 0 | 0 |

`make vet`、`make check-whitespace`、`git diff --check` 通过。scanruntime、cmd/agentdeck、sessionorigin 在 HEAD 上既有的失败归整包回归修复线，本轮选择器未命中。

Verdict: PASS
Completion gate: VERIFIED
