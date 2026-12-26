---
status: active
topic: versioned-client-adapters
subject: source-identity
---

# source-identity 任务评审

## Round 1 — 2026-12-20

### 📋 任务评审

📊 综合评分 7/10

Verdict: FAIL
Completion gate: NOT_VERIFIED

#### 🔴 必须修复的问题

**VCA-T1-R1-F1 · P2 · 未关闭**　`internal/sourceid/stored.go:126–146` 对 Antigravity 原生根本身的失败记录丢失客户端。

- 在临时 HOME 将 `.gemini/antigravity-cli` 建成普通文件。真实 `ingest.Discover` 返回根本身，客户端为 `antigravity`，身份为 `unreadable`。同一 HOME 下 `ingest.SourceClient` 仍返回 `antigravity`，而 `ParseStored(path, RowIdentity{Home: home, Identity: "unreadable"})` 返回零键和 false。新增临时对照用例出现 `--- FAIL: TestReviewRootIssue`。
- `internal/ingest/antigravity.go:202–211,490–491,1540–1562` 会记录原生根读取失败并识别根本身。`internal/scanruntime/serving.go:39–43,276–282` 将每个来源的路径、身份和长度交给两域，`internal/store/source_coverage.go:66–103` 可将其写入 `source_domain_checkpoints`。这是可持久化的失败检查点。候选仅匹配根加斜杠后的子路径，下游还原该键会把已知来源判为未知。普通会话和用量行未见这项偏差，当前尚无产品调用方。
- 💡 对明确 HOME 下的三个原生根，保留已验证根级失败键的精确匹配，继续区分子路径、相似前缀和不同 HOME。用真实发现输出的等价值补回归用例，断言客户端和原始拼写。不要把根级失败作为已确认的会话或可计量证据。

**VCA-T1-R1-F2 · P2 · 未关闭**　`internal/sourceid/sourceid_test.go:150–205` 缺少旧行真实身份与同向证据组合的正例。

- M62 把 Antigravity 身份收窄为仅接受 `agy:native:…` 仍全绿。基准副本的 120 条用量来源中，99 条为数字开头的日志身份，21 条为 `agy:summary:…`，分别有 6 和 21 条没有事件可辅助判断。生产构造见 `internal/ingest/antigravity.go:380,420`。这样的回归会使无 HOME 的迁移漏认这 27 条来源。
- M56 仅允许 Codex 事件作证也通过。副本有 5,476 条带 Claude 事件的来源。M54 拒绝已有客户端证据且有种类列的路径、M57 看到 Claude 根即锁定 transcript 也能通过，会影响 T8 伴随文件的列还原。架构「持久化」要求唯一一致的已知客户端可回填，路径本身不编码种类。
- 💡 补无 HOME 无事件的日志和摘要身份、仅有 Claude 一致事件、已验证 Claude 根加明确 sidecar 列及同端事件的正例，比较整个 Key 和 ok。保留冲突拒绝用例。补充断言实际击杀 M54、M56、M57、M62。

**VCA-T1-R1-F3 · P2 · 未关闭**　`internal/sourceid/sourceid_test.go:208–223` 的脱离测试仅使用 Codex transcript。

- M30 把脱离拼写中的客户端固定为 Codex，M31 把返回种类固定为 transcript，均通过原测试。Claude 伴随文件改写后要按原客户端和键保留历史。M30 会使拼写与客户端列冲突，M31 会丢失原种类。依据为架构「不撤回与脱离」和 T8 接口。
- 💡 加入 Claude sidecar 等非 Codex、非 transcript 的合法来源，断言精确客户端前缀、原 Stored 的 SHA-256、原种类及重复调用结果。临时同类断言击杀 M30、M31。

#### 🟡 测试改进

**VCA-T1-R1-F4 · P3 · 未关闭**　`internal/sourceid/sourceid_test.go:82–88` 的 Windows 路径同时含冒号和反斜杠，无法单独保护反斜杠禁令。

- M60 在定位符字符集中单独放行反斜杠，原测试仍通过。传入仅含一个反斜杠的相对目录片段时，变异实现接受了违反语法的键。现实现正确拒绝。
- 💡 增加独立的 `folder\file` 段，断言零键和非空错误。该临时用例已击杀 M60。

#### 🟢 优点

- 四个 Client 常量、精确登记查询、五种 Kind 取值、Key 三字段及四个构造和解析入口与架构一致。OpenCode 名字保留与格式启用分离。生产文件只依赖标准库，仓内现有 Go 代码没有引入新包。
- PathKey 保留路径字节。LogicalKey 逐段检查字符集，整键计入前缀和分隔符，512 与 513 字节边界、用户目录、命名空间互斥都有具体值断言。无路径分隔符的用户名与普通标识符无法仅凭字符集区分，调用方仍须按契约供给已证谱系和编码 ID。
- T2 可使用 Stored 作为清单键，T3 可组合 `opencode:db-session:<L>:<E>`，T8 可显式提供 sidecar，I3 可区分 Codex 的 transcript 与 telemetry。未知或证据冲突返回零键和 false。合成路径无唯一客户端时不猜测。后续格式、迁移和结算接线不在本任务内。

#### 📝 总结

- 评审者为独立冷会话 Codex，模型 `gpt-6.3-astra`，档位 `high`。方法为契约逐项核对、定向源码追踪、基准副本差分、真实发现反例和外部测试 overlay 变异。该工作树无本地 CodeGraph 索引。
- 评审范围为 `versioned-client-adapters / source-identity` 的 `internal/sourceid/{key.go,stored.go,sourceid_test.go}`。分支 `t3/versioned-client-adapters`，HEAD `1efa2d1adc1b1f177bfcac63e5516bc877235014`，前后 `git diff HEAD -- internal | git hash-object --stdin` 均为 `6d1884ef10217e61b15f047f1b67d2569d315fb9`。两次状态检查都只有上述三个新增文件。
- 现有常规键兼容。根级失败检查点存在可复现的判定差异，另有三组测试缺口，四项均待修复。未写正式记录、Beads 或 CEv1，未执行全量测试、提交或推送。

##### 旧键核对与实测

`internal/ingest/ingest.go:215–239` 给出 Codex 活跃根、归档根及 Claude 项目根。`internal/usage/source_identity.go:74–91` 与 `internal/store/telemetry_ownership.go:301–305` 优先采用同键 Codex 事实。新接口按架构要求遇冲突留空。现行 OTel 观测由 `internal/telemetry/decode.go:59–62` 生成十六进制摘要，`internal/store/telemetry.go:601` 加前缀，投影由 `internal/session/telemetry_projection.go:33–36,65–67` 写为带客户端和会话号的键。共享合成路径见 `internal/session/session.go:34–35`。

用 `cp -c` 将已备基准 `20261210T042849-v0.9.0/stable` 两库及 WAL 克隆至临时目录，`sqlite3 -readonly` 按精确来源键聚合事件或会话元数据客户端，仅替换路径 HOME 前缀后对照。用量来源 8,656 条，含 Codex 活跃 2,051、归档 450、Claude 6,035、Antigravity 120。会话来源 7,465 条，含 OTel 投影 122。另核对 OTel 观测键 410 个。共 16,531 条输入，补充发现根后差异为 0。仅库内证据时 820 条用量行暂不能判定，符合欠证留空预期，未限定活跃状态。未在该副本观察到合成路径或根级失败键。此处仅验证键的还原，不证明迁移、重读或发布结果。

##### 变异清单与结果

每次只改一个位置，独立运行原测试。共 62 个，53 个退出 1 且日志实见 `--- FAIL:`，9 个退出 0，无编译失败计入。下列范围内按编号顺序列出变异。

| 编号 | 行为变化 | 原测试结果 |
| --- | --- | --- |
| M01–06 | 依次改四个客户端值、查询去空白、允许 otel 注册 | 全击杀 |
| M07–11 | 依次改 transcript、conversation、telemetry、db-session、sidecar 值 | 全击杀 |
| M12–15 | PathKey 放行未知客户端、接受非空相对键、允许所有已知种类、压缩双斜杠 | 全击杀 |
| M16–19 | LogicalKey 跳过客户端校验、放宽种类、允许无段、禁用波浪号 | 全击杀 |
| M20–24 | 分别放行斜杠、冒号、等号、空格、空段 | 全击杀 |
| M25–28 | 放宽一字节、收紧一字节、漏计分隔符、点号拼接段 | 全击杀 |
| M29–31 | 改为摘要客户端、固定 Codex 前缀、固定 transcript | M29 击杀，M30、M31 逃逸 |
| M32–37 | 反转 agy 后缀判定、改归 Codex、改观测归属、放宽投影、允许空观测、固定合成键归属 | 全击杀 |
| M38–43 | 放宽脱离摘要、反转逻辑解析、忽略种类冲突、忽略事件、允许客户端冲突、丢弃种类列 | 全击杀 |
| M44–51 | 不清理路径、取消根边界、依次错配归档根、活跃根、Claude 根、原生首根、ACP 根、未知归 Codex | 全击杀 |
| M52–58 | HOME 仅判非空、拒绝仅列路径、拒绝已识别且有种类列的路径、默认 sidecar、事件仅认 Codex、Claude 根强制 transcript、允许空客户端 | M53、M55、M58 击杀，其余逃逸 |
| M59–62 | 拒绝会话号含斜杠的投影、放行反斜杠、放行 é、仅认 agy 的 native 后缀 | M61 击杀，其余逃逸 |

单独加入临时正反例后，未变异候选全部通过。M30、M31、M54、M56、M57、M59、M60、M62 均出现 `--- FAIL: TestSupplement/…`。其中 M59 只有合成输入，未证实生产会话号带斜杠，不列缺陷。M52 仍通过，相对 HOME 拼接出的根不能匹配绝对 Stored，在有效输入内等价。补充结果不计入原测试击杀数。

##### 命令及退出码

测试使用临时 HOME、状态目录和日志，所有 overlay 及克隆已清理。

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh ./internal/sourceid/...` | 0，7 个顶层，含子测试共 80 项通过，0 跳过 |
| `make vet`、`make check-whitespace`、`git diff --check`、`gofmt -l internal/sourceid` | 分别为 0、0、0、0，格式检查无文件输出 |
| `scripts/run-go-test.sh -overlay="$R/o.json" ./internal/sourceid/...` | 62 次，53 次退出 1 且断言失败，9 次退出 0 |
| `scripts/run-go-test.sh -overlay="$R/d.json" -run '^TestReview' ./internal/sourceid/...` | 1，语料差分 1 项通过，根级失败键 1 项失败 |
| `scripts/run-go-test.sh -overlay="$R/extra.json" -run '^TestSupplement$' ./internal/sourceid/...` | 对照退出 0，1 个顶层含子测试 8 项通过。逃逸变异复核 8 次退出 1 且断言失败，1 次退出 0 |

##### 下一步指令

修复：versioned-client-adapters / source-identity

仅处理 VCA-T1-R1-F1、VCA-T1-R1-F2、VCA-T1-R1-F3、VCA-T1-R1-F4，保持叶子包边界和既有调用方不变。

## Round 2 — 2026-12-20

### 📋 任务复评

📊 综合评分 9/10

Verdict: PASS
Completion gate: VERIFIED

#### ✅ Round 1 发现的关闭判定

**VCA-T1-R1-F1 closed: 已在候选中修复。**　`internal/sourceid/stored.go:126–150` 给三个 Antigravity 原生根加了 `allowRoot`，只在 `stored == rootPath` 时精确匹配根本身，子路径仍按「根 + `/`」判定。

- 复现方法沿用 R1：在临时物理 HOME 中把 `.gemini/antigravity-cli` 建成普通文件，再调用真实的 `ingest.Discover`。发现结果是根本身，客户端 `antigravity`，身份 `unreadable`，`ingest.SourceClient` 返回 `antigravity`。`ParseStored(path, RowIdentity{Home: home, Identity: "unreadable"})` 现在返回 `(antigravity, conversation, true)`，原始拼写不变。
- 再把 ACP 容器建成普通文件，发现给出容器键 `.t3/userdata/providers/antigravity/.agentdeck-acp/antigravity-acp`，身份 `unreadable:not_directory`。`ParseStored` 同样还原为 Antigravity，与 `SourceClient` 一致。
- `TestParseStoredNativeRootFailures` 覆盖三个原生根的正例，以及相似前缀、其他 HOME、缺 HOME、`/.` 非精确拼写、Codex 根、Claude 根和 ACP 容器的反例。变异 S33、S35、S40、S41、S42 都被击杀。根级失败只恢复客户端和默认种类，不当作会话或可计量证据，符合 R1 的建议。

**VCA-T1-R1-F2 closed: 已在候选中修复。**　`internal/sourceid/sourceid_test.go:180–191` 补了 R1 点名的四组正例。

- `agy-log-identity`、`agy-summary-identity` 不带 HOME 也不带事件，分别使用 `agy:<dev>:<ino>:<digest>` 和 `agy:summary:<digest>` 两种生产形状。`claude-events` 只有一致的 Claude 事件。`claude-sidecar` 由已验证的 Claude 根、明确的 sidecar 种类列和同客户端事件组成。每条都比较整个 Key 和 ok。
- 按 R1 的定义重做了四个对应变异：只认 `agy:native:` 前缀（R62）、事件只认 Codex（R56）、Claude 根强制 transcript（R57）、已有客户端证据且带种类列的路径一律拒绝（R54b）。四个都被击杀，失败分别落在 `agy-log-identity`、`claude-events`、`claude-sidecar`、`claude-sidecar`。冲突拒绝用例都还在。

**VCA-T1-R1-F3 closed: 已在候选中修复。**　`internal/sourceid/sourceid_test.go:262–293` 的 `TestDetached` 加入了 Claude sidecar 来源，断言精确的客户端前缀、种类和重复调用结果。

- 三个期望值用 `shasum -a 256` 独立核算，确为原 Stored 字节的 SHA-256。
- 固定 Codex 前缀（K24）、改写种类为 transcript（K25）、摘要混入客户端（K23）、改用大写十六进制（K26）四个变异都被击杀。另外断言了未知客户端和空 Stored 返回零键（K21、K22 击杀）。

**VCA-T1-R1-F4 closed: 已在候选中修复。**　`internal/sourceid/sourceid_test.go:89` 加入了单独的 `folder\file` 段。定位符字符集放行反斜杠的变异 K13 被该用例击杀。

#### 🔴 必须修复的问题

无。

#### 🟡 测试改进

无。8 个存活变异逐个分析如下，结论都是等价，或者只在不可能存在的数据下才能观察到差异，所以不列为发现。

| 编号 | 变异 | 判定 |
| --- | --- | --- |
| S23 | 去掉解析前的整键长度检查 | 等价。`LogicalKey` 逐段累计剩余字节，同样拒绝超过 512 字节的键。`logical-oversize` 仍然失败 |
| S24 | 逻辑形最少段数从 3 降到 2 | 等价。两段时定位符为空，`LogicalKey` 报错 |
| S18 | 未知客户端的 `otel:<client>/<session>` 只看会话非空 | 只有同时带客户端列时才有差异。投影键由 AgentDeck 用封闭集合内的客户端写入，不存在未知拼写 |
| S21 | 脱离键不检查客户端是否已知 | 同上。脱离键只由 `Detached` 生成，客户端经过校验 |
| S26 | `mergeClient` 不检查登记 | 只在事件或客户端列出现封闭集合以外的值时有差异。现有写入方都来自已知客户端，R1 的基准副本里事件客户端也只有 codex、claude、antigravity |
| S29 | 脱离摘要不检查长度 | 只有偶数位短摘要才能观察到差异。脱离键尚无存量，且只由 `Detached` 生成 64 位摘要 |
| S05 | `agy:` 身份不再锁定 conversation 种类 | 只在 `agy:` 身份配上非 conversation 种类列时有差异。两列由同一个 Antigravity 适配器写入，矛盾只可能来自损坏数据 |
| R54 | 种类列非空、客户端列为空、客户端由路径或事件推出时拒绝 | 架构要求 `client` 与 `source_kind` 同时补写，不存在只有种类没有客户端的路径行 |

#### 🟢 优点

- 范围符合任务 1：只新增叶子包 `internal/sourceid` 的三个文件，`go list` 显示只依赖标准库（`crypto/sha256 encoding/hex errors fmt path regexp strings`）。仓内没有其他代码引用它，现有行为不变。
- 架构列出的四个 Client 常量、五种 Kind、Key 三个字段，以及 `PathKey`、`LogicalKey`、`Detached`、`ParseStored` 四个签名都与设计一致。
- 任务 1 的测试要点都有具体值断言：三种拼写互不相交（含形似保留前缀的路径和逻辑键）、字符集和 512/513 字节边界、含用户目录的定位符被拒绝、`agy:`、`otel:`、`agentdeck://`、各发现根下的路径和推不出的路径，以及 `Detached` 对同一键稳定、对不同键不同。
- 修复没有放宽其他判定。根级精确匹配仅限三个原生根，Codex 根、Claude 根和 ACP 容器本身仍然返回未知。

#### 📝 总结

- 评审者：独立冷会话，Claude Code（T3 Code 派发），模型 `claude-opus-5-5`，不是作者线程。方法：对照设计逐项核对，复核 R1 四项，用真实 `ingest.Discover` 在临时 HOME 下做根级失败和符号链接 HOME 的探针，并用 overlay 在不改工作树的前提下做变异测试。
- 评审范围：`versioned-client-adapters / source-identity` 的 `internal/sourceid/{key.go,stored.go,sourceid_test.go}`。分支 `t3/versioned-client-adapters`，HEAD `1efa2d1adc1b1f177bfcac63e5516bc877235014`。评审前后 `git diff HEAD -- internal | git hash-object --stdin` 都是 `9ea3b754e19d53bc662e8a982038434b105e7e66`，`git status` 只有这三个新增文件，以及主控放在 reviews 目录下的未跟踪记录。
- R1 四项全部关闭，本轮没有新发现。完成证据门禁不归本次评审负责，所以仍是 NOT_VERIFIED。没有写 Beads、CEv1 或正式记录，也没有跑全量测试、提交或推送。

##### 给后续任务的观察（不是本任务的发现）

以下两点都是安全失败：返回 `ok=false`，从不误归属。架构接受「推不出时按未知客户端处理，空值可以保留到下次成功发现」。现有 `ingest.SourceClient` 在第 1 点上的行为与候选相同，所以不构成本任务的缺陷。记在这里，供任务 3 设计扫描入口回填时参考。

1. **Codex/Claude 根级失败。** 把 `.codex/sessions` 设为 `chmod 000`、把 `.claude/projects` 设为悬空链接后，真实发现会给出以根本身为路径的 `unreadable` 来源，客户端分别是 codex 和 claude。`ingest.SourceClient` 与 `ParseStored(Home)` 对这两个路径都返回未知，候选的 `codex-root`、`claude-root` 用例固定了这一行为。任务 3 在扫描入口补身份时，应该直接用本轮发现给出的 `Source.Client` 作为客户端列，不要依赖路径推断。
2. **HOME 是符号链接。** Antigravity 的键在物理 HOME 下（`platform.NewAntigravityPaths` 会解析链接），Codex/Claude 的键沿用传入的 HOME 拼写。探针显示，用链接 HOME 时 Claude 键能还原、Antigravity 根级失败键不能；用物理 HOME 时正好相反。现有 `SourceClient(linkHome, path)` 两者都能识别。受影响的只有没有 `agy:` 身份的 Antigravity 失败记录。真实用户的 HOME 是物理路径，没有发现实际出现的数据。任务 3 如果用 `t.TempDir()`（位于链接目录 `/var/folders` 之下）构造夹具，需要先解析物理路径，或者改为传入 `Source.Client`。

##### 变异清单与结果

工作树不做改动。每个变异只改一处，作为替换文件通过 `go test -overlay` 注入，再经 `scripts/run-go-test.sh` 整包运行 `./internal/sourceid/...`。判定击杀需要退出码非零、日志里有 `--- FAIL` 行，并且没有编译失败标记。首轮有 6 个变异编译失败（未使用变量），改写成语义相同的可编译形式后重跑，不计入结果。

共 98 个：90 个击杀，8 个存活（见上表），最终没有编译失败。

| 范围 | 编号 | 内容 | 结果 |
| --- | --- | --- | --- |
| `key.go` | K01–K03 | 登记集合缺 OpenCode、默认放行、去空白查询 | 全部击杀 |
| `key.go` | K04–K06 | PathKey 不校验客户端、接受相对路径、允许全部已知种类 | 全部击杀 |
| `key.go` | K07–K12 | LogicalKey 不校验客户端、放宽种类、允许无段、边界放宽或收紧一字节、漏计分隔符 | 全部击杀 |
| `key.go` | K13–K20 | 字符集放行反斜杠、空段、斜杠、冒号、等号或空格，禁用波浪号，去掉末尾锚点，换段分隔符 | 全部击杀 |
| `key.go` | K21–K26 | Detached 不校验客户端或空键、摘要混入客户端、固定 Codex、改种类、大写十六进制 | 全部击杀 |
| `key.go` | K27–K38 | isPath 去 NUL 检查或改为非空、路径种类增删、已知种类缺项、512 改 511/513、改常量拼写、前缀多冒号 | 全部击杀 |
| `stored.go` | S01–S16 | 种类列校验、agy 分支四处、种类冲突、事件三处、客户端列两处、种类列覆盖、默认种类两处、PathKey 结果、otel 默认客户端或种类 | S05 存活，其余击杀 |
| `stored.go` | S17–S30 | otel 投影或观测、合成键、脱离键客户端或摘要、逻辑形长度或段数、mergeClient 三处、摘要大小写、长度或解码 | S18、S21、S23、S24、S26、S29 存活，其余击杀 |
| `stored.go` | S31–S55 | HOME 校验、路径清理、allowRoot 关闭、全开或改用清理后路径、根边界、各根客户端错配、根名拼写偏移、未知路径归 Codex、忽略 HOME、`agy` 前缀放宽、默认种类强制、路径客户端为空即拒 | 全部击杀 |
| R1 对照 | R54、R54b、R56、R57、R62 | 见 R1-F2 判定 | R54 存活，其余击杀 |

##### 命令及结果

所有测试都用临时 HOME，GOCACHE 和日志放在临时目录。探针文件和变异副本都通过 overlay 注入，没有写入工作树。

| 命令 | 结果 |
| --- | --- |
| `scripts/run-go-test.sh ./internal/sourceid/...` | 退出 0。8 个顶层测试，含子测试共 115 项通过，0 项跳过 |
| `make vet` | 0 |
| `make check-whitespace` | 0 |
| `git diff --check` | 0 |
| `gofmt -l internal/sourceid` | 0，无输出 |
| `scripts/run-go-test.sh -overlay=<mutant>/overlay.json ./internal/sourceid/...` | 98 次：90 次退出 1 且有 `--- FAIL`，8 次退出 0 |
| `scripts/run-go-test.sh -overlay=<probe>/overlay.json -run '^TestReviewProbe' ./internal/sourceid/...` | 退出 0。4 个探针记录了上文的发现输出和 `ParseStored` 结果 |
