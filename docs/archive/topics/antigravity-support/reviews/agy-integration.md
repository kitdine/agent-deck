---
status: historical
topic: antigravity-support
subject: agy-integration
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-integration

## Round 1 — 2026-12-03

### 独立评审结果

✅ 结论: PASS

- 证据门禁：NOT_VERIFIED

评审对象为 `feature/antigravity-support`，HEAD `dfeac7fb52c460a4d8d896e1ed4f2856ed7cd90b`，基线树 `58fcd4b3ee9872a52c4b4d970055c7a1ec107713`，暂存区为空。9 个实现路径的 SHA-256 在评审前后均为 `c182793f336e6efa5069039753d7944318135307e4481dd7db5663e94ea2f088`。独立工位为 Claude Code Opus 5.5，派发 `xhigh`，Fast 与 Ultracode 关闭。评审使用定向源码和夹具对照。

#### 回归保护

- 扫描、CLI、Desktop 和便携恢复共用三个 Antigravity 原生根。App 摘要行只在打开的 WAL 里，IDE 夹具仅提供备用日志。三端共享同一会话 ID，测试分别核对用量、索引、分类选择和修订，从恢复后的两个 SQLite 库排除敏感哨兵。[混合客户端集成测试](../../../../../cmd/agentdeck/antigravity_integration_test.go)
- 额度测试原先验证整卡归属随无账号证明的手动观测降级；自 2026-12-08 起改为验证这类观测沿用本代已证明的账号、整卡保持已确认。各窗口保留自己的时间和来源。正规额度金标由 Go 产出，菜单栏、App Group 和三尺寸 Widget 共用该输入。Credits 正向资格和账号证明由既有主动刷新用例补足。设置授权、旧 wire、迁移和采样失效沿用对应的既有用例。[金标生成测试](../../../../../internal/desktop/fixtures_test.go) · [Widget 时间线测试](../../../../../apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift)
- Darwin 真 PTY 核对三种尺寸、SIGWINCH、选中项、UTF-8 和可见宽度、禁色、非 TTY 退出及 Esc 后终端恢复。Ctrl-C 与 EOF 由既有用例覆盖。[终端测试](../../../../../cmd/agentdeck/session_viewer_pty_darwin_test.go)

#### 定向证据与后续

独立执行的四个 Go 顶层用例和五个金标子用例通过，`git diff --check HEAD` 与 Go 格式检查通过。开发工位的定向 Go 和 13 项隔离 XCTest 保留为历史证据。原生全套、Go 全量与竞态、隐私、vet 和构建绑定同一候选另行执行。独立评审使用直接源码对照，确认了断言与输出路径，未做变异测试。操作者 G1–G4 单独登记。

- **原型标本文案 → open，Beads `ad-antigravity-cli-specimen-source-label`。** 最终 CLI UX 文案表和实际文本输出使用 `Antigravity status line` 和 `Antigravity /quota`。生成器在四段额度文本转录和两张原型图中输出原始键。跟进校正生成器和受影响产物，保留 JSON 来源键及 Credits 行契约。当前集成评审没有阻断项。[最终 CLI 文案](../ux/cli.md) · [原型转录](../ux/prototype/cli-transcripts.txt)

### L3 交付验证失败

验证前后仍为上述 9 路径候选，暂存区为空。Go 1.27.1、macOS 26.7.4 x86_64、Xcode 26.4（17E192）。隐私检查及自测、Widget 沙箱、`make vet`、Darwin arm64 和 amd64 构建以及 arm64 大小检查均退出 0。arm64 为 18,241,922 字节，上限为 26,214,400 字节。

- 原生 XCTest 退出 65。共享测试 `testColdHostRetentionAndRepublicationKeepTheEightWellFormedSummaries` 得到 11，预期 8。`testWellFormedDuplicateIsKeptSoItsSelectionStaysAmbiguous` 两轮均得到 13，预期 10。两项共享失败也在 SwiftPM 中出现。App 的 `testFailedAlertWriteDoesNotPromptOnTheStaleOptimisticValue` 得到 nil，预期为 true。101 项 Widget 测试通过。原生 wrapper 失败后未执行 Settings 的两个 restart 阶段。
- Go 全量退出 1。CLI 达到 10 分钟包级时限，doctor 一项和 quota 四项失败在后来的串行 race 中通过。Go race 退出 1。`TestServingJoinedRoundPublishesBeforeHistory` 七项子用例报告期限耗尽，usage、quota 与 CLI 达到各自 30 分钟包级时限。日志中的竞态报告为 0 条。Task 9 的混合客户端集成用例在两轮中通过。

由于交付验证失败，本任务回到修复阶段。Round 1 保留原独立评审事实。先对原生断言和 Go 失败范围做定向定位，根据影响重新评审与验收。操作者门禁继续分开登记。

#### Go 定向诊断

当前候选与签名 HEAD 的 `internal/scanruntime/serving_test.go` 逐字节一致。隔离执行 `TestServingJoinedRoundPublishesBeforeHistory/local=false/appFirst=false/hour=00`，原始 10 秒 watchdog 在 10.40 秒等待首个 checkpoint 时失败。仅在临时诊断中放宽 watchdog，checkpoint 于 12.04 秒发布，CLI 于 15.74 秒完成，发布顺序与最终覆盖断言均通过。该诊断说明此用例可以在原期限后推进。专题分支与 main 的 serving 和 ingest 实现存在差异，另以同一宿主上的本地 main 核对。包级时限中断的 CLI 单例独立通过，耗时 12.47 秒。尚需完整 Go 和 race 覆盖。

本地 `main` 的 `abd5cb3260289200c6529a9bdf3fa9ffcfdd057f` 具有相同的测试 blob，以同一宿主和 Go／race 参数执行单例，在 6.27 秒通过原始期限。不同运行的宿主负载存在变化，分支行为和调度的影响仍待区分。

同机顺序 A/B 使用相同的临时计时覆盖。main 为 5.94 秒，专题为 7.81 秒，两侧都在原有 10 秒范围内完成原断言。首个 checkpoint 分别为 3.469 秒和 5.307 秒，其中 1.27 秒差异发生在首批处理开始之前。夹具只含 Codex JSONL，专题的 Antigravity 发现只检查缺失路径，没有实际导入。负载和初始化耗时尚无法分离，当前保留生产代码及测试期限。临时覆盖用于诊断，完整验收继续以原测试文件为准。

#### 原生测试修复候选

只改动共享 Widget 摘要测试和 App 告警权限测试。共享用例按客户端及周期的身份集合核对 Antigravity 的 today、7d、30d，并检查两轮冷进程重发时的原始时间、畸形标记、重复值及选择歧义。告警用例在修复前复现 nil 与 true 的差异。修复先加载确认设置，再覆盖启用与停用两个写入失败方向，检查在途和失败后的设置、错误状态及权限请求次数。

隔离 Xcode 执行上述共享两项和 App 一项，3/3 通过，`git diff --check` 退出 0。基线同前，11 路径候选指纹为 `ff10b8177a2163f078a1a50793d5859de01542ca99d1df1d65420cef2beb565c`，原九路径指纹保持 `c182793f336e6efa5069039753d7944318135307e4481dd7db5663e94ea2f088`。原生修复待独立复评，Go 诊断与全量证据沿原任务门禁处理。

## Round 2 — 2026-12-03

### 独立复评结果

✅ 结论: PASS

- 证据门禁：NOT_VERIFIED

Claude Code Opus 5.5 在新的只读工位复评，派发 `high`，Fast 和 Ultracode 关闭。专题 HEAD、空暂存区和 11 路径指纹在复评前后相同。原九路径内容保持一致，复用 Round 1 对这些路径的评审结论。

- 共享测试用独立列明的十二个客户端和周期键验证生产顺序，只接纳辅助会话范围。两次冷启动保留完整内容和原时间。畸形标记仍限于原白名单；两个匹配相同选择但读数不同的 Codex 7d 条目都保留，仍形成歧义。[共享摘要测试](../../../../../apps/macos/AgentDeckTests/DesktopRefreshCoordinatorTests.swift)
- 告警测试先加载确认设置，分别观察启用、停用失败时的在途和结束状态。任何乐观覆盖确认值、消失的写入错误或额外通知权限请求都会使相应断言失败。[告警权限测试](../../../../../apps/macos/AgentDeckAppTests/QuotaSettingsControllerTests.swift)

复评读取隔离 XCTest 原始输出，Shared 两项和 App 一项均通过；`git diff --check` 退出 0。没有新增阻断发现。Go 全量、race 和修复后的完整原生验证仍待取得。

### 修复后原生验证

以 `bash -x scripts/test-macos-app.sh` 执行原生 wrapper，退出 0。macOS 26.7.4 x86_64、Xcode 26.4（17E192）、macOS SDK 26.4、Swift 6.3，使用合成 HOME、私有夹具和隔离 DerivedData。主轮通过 Shared 253 项、App 379 项、Widget 101 项，0 失败。App 主轮有 4 个跳过。两个 Settings 重启用例在同一隔离 HOME 的两个独立进程中各执行一次，均通过。另两个 opt-in 用例为原型渲染与 Schema 信号矩阵。

验证前后的 11 路径候选指纹一致，原九路径指纹一致，暂存区为空。原有 Debug helper 按 inode、元数据和内容复核已恢复，隔离夹具路径下没有残留进程。主轮计数取自完整 XCTest 日志，重启阶段取自各自独立结果。操作者 G1–G4 仍待登记。

原始 Go 普通日志有 27 个通过包与 2 个无测试包，race 有 12 个通过包。Go 相关输入在这两份 Swift 测试修复中保持一致。普通仍缺 CLI、doctor、quota 完整结果，race 仍缺 scanruntime、usage、quota、CLI 完整结果。继续按模式补齐缺失包。

### Go 补跑与剩余阻断

串行补跑覆盖所有七个包级缺口。普通 doctor 与 quota 通过；race scanruntime 整包通过，原先超时的八个组合全部通过。race usage、quota 在包级时限后按完整顶层清单补齐，分别覆盖 333 项及 377 项，所有中断项完成。CLI race 的 537 个顶层选择器也已完整执行。补齐时按互不重叠的选择器运行，重新执行各包的 `TestMain`。普通结果为 29 包通过、2 包无测试、1 包失败，race 结果为 15 包通过、1 包失败、0 条竞态报告。候选指纹与 Go 输入前后一致。

剩余失败均在 `cmd/agentdeck`。两种模式的 Shell 状态测试多报 Fish，路径来自本轮固定 `XDG_CONFIG_HOME`。Provider 切换测试同时报告未修改各自测试 HOME 下的 Fish 文件。普通模式的用量摘要报告 `probe source changed`，race 的快照性能夹具在预期缺失结果时达到 5,005 毫秒测量期限。分别按失败模式运行原用例，确认隔离变量、用例内部期限及已有证据的适用范围。

移除进程级固定 `XDG_CONFIG_HOME` 后，用新的合成 HOME、TMPDIR 和同一 Go 工具链复跑，普通三项、race 三项全部通过。共享 Fish 文件中保留了前序用例的临时状态，说明旧隔离设置跨用例共享路径，连带影响了用该状态生成建议的其他成功用例。普通用量探针的源变更未能确定具体写入者，race 测量在原内部期限下通过定向复测。

完整 CLI 验收采用修正隔离环境分别执行普通和 race，两种模式均按现有期限运行。旧候选的其他通过包与原生验收继续复用。当前待确认 CLI 在整包用例顺序下的表现。

### 修正隔离环境后的 CLI 验证

普通模式覆盖全部 537 个顶层测试，531 通过、2 失败、4 跳过。race 首次达到外层 30 分钟时限，剩余 266 项以无重叠的选择器补齐，合计 532 通过、1 失败、4 跳过、0 条数据竞态报告。两种模式均命中同一顶层清单。race 跨两个测试进程，单进程整包结果未取得。两次 Fish 配置、普通用量摘要及 race 快照测量在对应模式均通过。

`TestUsageSelectionMetadataFollowsTheReportWindow` 在普通和 race 均由 `usage.signals` 返回 `probe source changed`。普通 `TestUsageTextDisclosesAnIncompleteScan` 的初始化后文本基线也收到该错误。当前代码将错误定位在 macOS `Store.Open` 持状态锁时，克隆后比较主库或侧车文件元数据。日志无法区分变化文件和写入者。Go 与 11 路径指纹前后一致。用同一插桩观察比较阶段与文件类别，并以现有扫描 checkpoint 等待作为唯一时序变量。

#### T9-L3-F1 · Core schema 前置探测遇到瞬时主库变化

单对对照实际执行。控制组的 `baseline-signals:clone` 观测到主库 mtime 变化并返回 `probe source changed`，退出 1。等待扫描 checkpoint 的组通过同一用例，退出 0，并在 `baseline-stats:clone` 仍观测到一次主库 mtime 变化。两组使用相同事件记录，候选前后一致。对照支持时序重叠，尚无证据识别写入者。

修复范围为专题既有 Core 40 开库契约内的前置探测。仅在可验证的新私有副本上接受 schema 结果，持续变化继续安全失败。保留原主库和侧车字节、超前 schema 写前拒绝和私有副本回滚日志恢复。定向回归覆盖本次实际瞬态及失败边界。[Core Schema 40 与升级](../architecture.md#6-core-schema-40-与升级)

## Round 3 — 2026-12-03

### Core schema 探针独立复评

✅ 结论: FAIL

- 证据门禁：FAILED

Codex GPT-6.2 Astra `high` 在独立只读工位检查候选 `99a2f06542f8a4da8eebc2ca636543a30b35fcb999e59b1852c2bcb5d052e08a`。核对了新副本生成、重试次数、取消、争用和超前库写前拒绝，复用已有 Store 和 CLI 定向测试。

- **T9-R3-F1 · 重试回归未验证新副本。** 瞬态写入用例从原库读取新增记录。超前库用例在第一次复制前已使用超前版本。两处均无法区分误用第一份副本的行为。[Store 探针测试](../../../../../internal/store/schema_probe_test.go)

### 修复交接

`TestLockedSchemaProbeRetryReadsNewerSchema` 在首次复制后向 WAL 提交超前版本，直接核对探针读取该版本后拒绝打开，并断言两次尝试与临时副本清理。修复仅增加这一项测试，原有 Store 实现与其他实现路径的字节一致。新 13 路径摘要为 `ef91c6017288f0b664efb88b8d60b1f43dabf8a0036326c82b11bd063aaf1635`，暂存区为空。格式和差异检查通过，定向执行和闭合判断待独立复评。

## Round 4 — 2026-12-03

### Store 快照新鲜度复评

✅ 结论: PASS

- 证据门禁：NOT_VERIFIED

Claude Code Opus 5.5 `medium` 独立核对 `TestLockedSchemaProbeRetryReadsNewerSchema`。首次复制完成后才提交更高版本的 WAL，探针返回该超前版本，断言两次尝试及临时快照清理。复评从源码确认，复用第一次副本会读取旧版本并使超前版本断言失败。

T9-R3-F1 已关闭。隔离执行该选择器，Go 普通和 race 各通过一项，退出均为 0。协调侧独立核对 13 路径摘要 `ef91c6017288f0b664efb88b8d60b1f43dabf8a0036326c82b11bd063aaf1635`、原始命令结果、旧 11 路径及生产探针内容。完整实现验证和额度计划修订继续按各自证据推进。

## Round 5 — 2026-12-03

### 官方 usage 增量独立评审

✅ 结论: FAIL

- 证据门禁：FAILED

Claude Code Opus 5.5 `xhigh` 以 HEAD `8a61cea54e0232f48f070dccd42d1d1c57380e6f` 和 30 路径摘要 `2748d9be31c2d14fcb367679d84f23f685cc4f892e58f815f77df2e17b378d6f` 完成独立源码核对。评审未发现 P0–P2，协调侧复核并保留一项本任务契约发现。已有 13 路径逐字节匹配，Store R4 证据仍适用。

- **T9-R5-F1 · P3 · 计划读取遗漏活跃样本的重置保留。** 计划读取传入 `measure=false`，绕过了活跃样本的最早重置保留。连续两次重置时，后续合格端点可能只带入较晚的重置。修复须让已接纳的窗口走现有重置保留逻辑，计划读取继续使用空端点观测，回归用例须检查起点记录、待结算绑定和完成槽。 [架构 §5.2](../architecture.md#52-观测绑定竞争与失效) · [窗口写入](../../../../../internal/quota/antigravity_capture.go)

独立评审记录定向 Go 额度 17 项、CLI 9 项、额度 race 11 项通过且无竞态报告。Go 格式、空白与 `go vet ./internal/quota` 检查通过。原生文案以中英文源码和已签名 UX 对照。本轮的证据适用于上述候选，完整 L3 及操作者 G1–G4 仍待各自验收。

## Round 6 — 2026-12-03

### 计划读取重置保留定向复评

✅ 结论: FAIL

- 证据门禁：FAILED

Claude Code Opus 5.5 `medium` 独立核对 HEAD `8a61cea54e0232f48f070dccd42d1d1c57380e6f` 与 30 路径摘要 `d2aff3c60473b2a8b684037c22ce09bdc9b29e928e79c513d5f02f4484c93689`。**T9-R5-F1 已修复。** 已接纳窗口通过现有逻辑保留最早重置，计划读取没有可落定的端点观测。

- **T9-R6-F1 · P2 · 回归断言对空结束时间调用 `IsZero`。** 待结算记录的 `finishedAt` 类型是 `*time.Time`，此时值为 nil。定向普通和 race 均以 exit 1 结束，新增用例在检查重置前 panic。将断言改为检查指针是否为空，然后在实际候选重验。 [回归断言](../../../../../internal/quota/antigravity_schedule_test.go#L210)

只调整该断言的临时 Go overlay 使普通和 race 两项均通过。在同一诊断中恢复旧的计划读取旁路，新用例到达最早重置断言并失败。正式证据以工作树实修后的候选复核为准。

## Round 7 — 2026-12-03

### 空结束时间断言定向复评

✅ 结论: PASS

- 证据门禁：FAILED

Claude Code Opus 5.5 `low` 独立核对 HEAD `8a61cea54e0232f48f070dccd42d1d1c57380e6f`、30 路径摘要 `bda23efcded53a4ad18a9883097f8fbb2d1fdc444850eaef9ccb4a42f4a1c21f` 与单行测试变更。**T9-R6-F1 已关闭。** 断言直接检查空结束时间，同时验证待结算绑定、完成槽和最早重置。

实际工作树的两个定向测试在普通和 race 模式各通过两项，退出均为 0。包耗时分别为 2.361s 和 15.918s，未见竞态报告。沿用 R6 的旧逻辑变异转红和生产源码结论。协调侧核对测试日志和候选摘要。CEv1 已接纳独立评审，L3 实现测试和契约证据仍待补齐。G1–G4 由各自操作者门禁登记。

### 冻结候选 L3 验证 · 2026-12-04

Codex Sol `high` Standard 在合成 HOME 和独立构建路径上执行验证。前后 HEAD、30 路径内容摘要和空暂存区吻合。现有独立评审结论适用，完整 Go 验收未通过。

- 普通 Go 全量 exit 1，23 包通过、7 包失败、2 包无测试。已观察到沙箱拒绝内核查询、进程检查和本地监听。改用隔离宿主权限后，Antigravity 混合集成定向用例通过。仍缺完整宿主普通运行。
- 宿主内部 race exit 1，15 包中 12 包通过。`scanruntime` 有三个用例超过测试自身的时限。`usage` 的取消用例和 `quota` 的进程退出用例各有失败，两个包随后达到 30 分钟包级时限。R7 两项额度回归均通过。
- 宿主 CLI race exit 1，单进程完整覆盖 538 个顶层用例，用时 3198.771s。532 通过、4 跳过、2 失败。`TestQuotaCaptureLocalAccountEvidence` 未得到 Claude 额度窗口。`TestSnapshotPerformanceContractSyntheticCorpus` 的序列化结果相同，未序列化字段不一致。两次宿主 race 均无竞态检测报告。准备先定向复现两项 CLI 断言及内部代表失败。
- macOS XCTest exit 0，主套件 734 通过、4 跳过，共 738 项。两轮独立重启通过，原嵌入 helper 已复位。隐私、Widget sandbox、vet 与双架构构建均 exit 0。arm64 为 18,292,226 字节，amd64 为 19,875,824 字节。arm64 通过 26,214,400 字节上限。

CEv1 在该候选记录实现测试未通过。契约证据及 G1–G4 操作者验收仍待补齐。

### L3 定向诊断

同一 30 路径候选在 Go 1.27.1 和隔离宿主环境下复现两项失败。UTC 使快照发布和读取时区一致，热读命中时顶层价格存在，`Usage.Presentation.RequestPricing` 为空。`DerivedCacheHit` 是冷、热读之间独立的运行指标。扫描 `remove` 子用例再次在 oracle 准备时耗尽共用的 15 秒预算，当时尚未执行删除。

取消用例原先从扫描启动计时。观测复跑约在 748ms 发出取消，约 0.56ms 后返回。进程死亡用例原先已确认退出码 73，后续最终恢复耗尽共用预算。两项各自通过定向复跑。修复范围为快照内部字段恢复和三处测试阶段的计时。保留现有逻辑行、序列化、取消、恢复与发布断言。

Claude 额度首次捕获在精确和邻近用例复跑中通过，原始丢失仍未定位。两个达到包级 watchdog 的执行点在隔离复跑中通过，剩余 `usage` 与 `quota` 覆盖仍缺。以上均不替代完整宿主普通验证或修复后受影响的竞态验证。

## Round 8 — 2026-12-04

### L3 限界修复冷评审

✅ 结论: PASS

- 证据门禁：VERIFIED

Claude Code Opus 5.5 `medium` 独立核对 HEAD `8a61cea54e0232f48f070dccd42d1d1c57380e6f` 和 35 路径摘要 `df4af206fa07692fd6683189bb6804b31c216b178361fca1d355f18889db20f4`。R7 的 30 个路径逐字节匹配，评审结论继续适用。

热缓存从已存价格恢复内部字段，冷热读分别核对命中状态，并比较完整序列化、其余内部字段和逻辑行。取消从真实发出时刻计时，oracle 准备与最终恢复分别使用独立的 15 秒和 8 秒上下文。原行为与故障断言经过核对。五个定向选择器的普通和 race 各五条命令均成功。两个额外时区的快照测试通过。临时去掉恢复赋值时，快照测试在内部字段断言处按预期失败。

快照修复只恢复不序列化字段，既有 macOS XCTest、重启、隐私及 Widget 沙箱证据仍适用。当前编译内容已变，双架构产物和大小将重新核对。补齐宿主普通全量，沿用仍适用的 race 结果，重验原失败和受影响的路径，并补齐两个 watchdog 截断的用例。完整 CLI race 重新验证进程内的偶发采集路径。CEv1 已接纳独立评审，实现测试和契约仍待验收。

### L3 补验通过

Codex Sol `high` Standard 在 Go 1.27.1、`GOMAXPROCS=2`、UTC 和隔离宿主环境完成 12 步，退出均为 0。验收前后均精确匹配本轮 35 路径摘要。普通 Go 全量 30 包通过，2 包无测试，顶层 2462 通过、16 跳过。单进程 CLI race 534 通过、4 跳过，原失败的两项均通过。完整 desktop race 116 通过、2 跳过。未见竞态检测报告。

与已适用的通过和跳过记录合并核对，scanruntime 85/85，usage 333/333，quota 389/389，共 807 项顶层覆盖，重复计入为 0。quota 完整写入门禁矩阵 208 项通过。另沿用 11 个未受影响的内部 race 包，及原生 XCTest 734 项通过、4 项跳过、两轮重启、隐私与 Widget 沙箱。

当前候选的 vet 及 Darwin arm64/amd64 双架构构建通过。arm64 为 18,292,226 字节，低于 26,214,400 字节上限。amd64 为 19,875,824 字节。CEv1 明确绑定复用及当前观察，独立评审、实现测试和契约符合三项全部通过。G1–G4 保留各自操作者验收条件。

## Round 9 — 2026-12-04

### 两份稳定 CLI 规格冷评审

✅ 结论: FAIL

- 证据门禁：FAILED

Codex Sol `high` Standard 对照签名专题契约和实现，核对英文 blob `e767dec5929fad0e14ee4b46adcb98ab4366f102`、中文 blob `aa6e89d9075e7792e87c031897fee3267ef9ca3e`。两份均 FAIL。包含 35 个产品路径和两份规格的 37 路径摘要是 `5df200fef7fb1f8e2eb100ca2df244e4b4847962c5807c8987e81ebfbf0c7a8c`，产品范围仍是 R8 的 `df4af206`，其 L3 和三项完成证据继续适用。两个旧规格 blob 的格式与链接检查通过。 [CLI 设计](../../../../specs/cli-design.md) · [CLI 手册](../../../../specs/cli-manual.md)

- **T9-R9-F1 · P2**。会话与 Tokens 入口须统一为三端。任意两端的同一 ID 需指定 `--client`，Credential 保留两端。
- **T9-R9-F2 · P2**。已证账号冲突拒绝采样端点。缺少可比账号证据的合格端点仍可落定，估值保留 `account_unverified`。
- **T9-R9-F3 · P2**。事件处理走本地监听，后续来源变化完整刷新可进入周期到期判断。明确本地入口的边界。
- **T9-R9-F4 · P2**。中文对齐 Core 40、39→40、超前拒绝与三端便携覆盖，保留 v0.7.0 的历史版本。
- **T9-R9-F5 · P2**。Credits 以本次额度成功为前置。发布前重验读取、选端、路线和账号代次，丢弃旧代响应。
- **T9-R9-F6 · P3**。Widget 脚注以实际显示的窗口观测时间为准，明确 Large 的当前脱敏登录、到期撤下和失效后新代未确认状态。

G1–G4 依用户决定留到 RC，保持原验收条件。

## Round 10 — 2026-12-04

### 稳定 CLI 规格六项定向复评

✅ 结论: PASS

- 证据门禁：VERIFIED

Claude Code Opus 5.5 `medium` 在 epoch 18 独立核对 37 路径摘要 `79edc29a783a8805032d67ddf211abe52c7bc5992b49280f81d66a40a8b33fb0`。英文 `7d4bc3aa924facfde5919fd30e47aa08d98b1e74` 和中文 `29e74003a543c30ebc339e229a12c5d7ae5b7e87` 分别通过。T9-R9-F1、T9-R9-F2、T9-R9-F3、T9-R9-F4、T9-R9-F5、T9-R9-F6 均已关闭。

当前两份规格的空白、diff、专题文档和文档结构四项检查退出均为 0。35 个产品路径逐字节吻合 R8 通过的 `df4af206fa07692fd6683189bb6804b31c216b178361fca1d355f18889db20f4`。CEv1 在 37 路径候选复用该产品验收，并绑定两份规格的独立复评。三项必需准则全部通过。
