---
status: historical
retired: 2026-12-16
topic: antigravity-t3-acp-source
subject: architecture.md
---

# architecture.md 评审记录

## Round 1 — 2026-12-09

### 📋 独立评审

📊 综合评分 5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-agy-acp-design-review-01`。Antigravity 在独立冷上下文只读评审，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Claude Code。工作区 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，即产品代码基线。 送审文档 blob `30bc99c9c9a77c95087b40acd631ad6497d9d7fd`。受需求两项 P2 阻塞，本文另有三项 P1、两项 P2、两项 P3。

### 已核实成立的结论

- 按「根的家族」解析 `app_data_dir` 成立。基线 `internal/ingest/antigravity.go:387`、`404-416` 只匹配三个原生根，不扩规则时 ACP 摘要整库不可读；原生三根一族、每个 ACP 实例独立一族，不放宽原生根的准入。
- 会话键、响应键与逻辑来源路径都与根无关，副本优先级把 ACP 实例排在原生根之后，不造成跨根重复计量或迁移。
- 文件白名单落在代码路径上：`AntigravityPaths.Open` 先查路径类别，`settings.json` 与 `cache/onboarding.json` 只对 CLI 根放行。
- 版本都不提升的结论成立。升级后首次扫描直接枚举 ACP 根并当作新来源读入；回退到旧版时会话索引移除、历史用量以墓碑保留，再升级按响应键幂等合并。
- doctor、额度门禁、状态栏、可执行文件查找与扩展扫描的声明与代码一致。

作者两个未运行验证的风险均已由代码证实。任一根的摘要读取失败时，`internal/ingest/antigravity.go:115`、`205` 会把全部会话的 `BrainUpdate` 置否，改变来源身份与游标键，用量与会话都会重读。实例目录名的落盘范围比作者列出的更大，见 F4。

### 🔴 待修复发现

- **AAS-ARCH-R1-F1 · P1 · open**。`architecture.md:20-21`、`37-40`、`91-97`。`antigravitySourceGone`（`internal/ingest/antigravity.go:1159-1170`）与 `CaptureAntigravityDeletion`（`1087-1112`）只遍历枚举到的根。容器目录暂时无权限或被换成符号链接、某个实例目录不可读、或有效实例超过 64 个时，这些路径不在根列表里，消失判定返回真且删除证明非空，对应的 ACP 会话会被移出会话索引并置用量墓碑。删除证明也不会发现在提交前重新出现的实例。`AntigravitySourceClient` 若按实时枚举匹配，不可读的 ACP 根路径无法归到 antigravity。关闭条件：枚举接口同时返回根列表、容器与实例级的不可读错误和截断标记；存在任何错误、截断或不可读的 Antigravity 路径时消失判定返回假、删除证明返回空；删除证明提交前复核容器目录或重新枚举；来源归属按路径形状匹配。
- **AAS-ARCH-R1-F2 · P1 · open**。`architecture.md:23`、`126-128`。`DesktopSourceChangeMonitor.receive`（`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:189-220`）只在路径以 `/.gemini` 开头时进入 Antigravity 判定。只加根和路由形状时，ACP 事件落入通用分支，任何 `.jsonl` 或目录事件都置位来源变化，绕过白名单并造成扫描风暴。接入该判定后，`:202-206` 对目录事件无条件置位额度变化，`:192-195` 对丢事件同样如此，ACP 每建一个会话目录都会直接触发本地额度重检。关闭条件：补齐 `receive` 的设计，ACP 容器路径显式进入 Antigravity 判定且带符号链接守卫；来源专用的目录事件与含额度文件的 `.gemini` 目录事件分开；ACP 路径永不触发直接额度重检；写明完整刷新沿用共享周期额度门禁。
- **AAS-ARCH-R1-F3 · P1 · open**。`architecture.md:85-89`、`199`。`discoverAntigravity` 把所有可读根的摘要库及侧车观测写进同一个表，并交给每个会话（`internal/ingest/antigravity.go:80-83`、`118-120`、`141-144`）；用量与会话对未变化的原生会话也会校验它。T3 运行时 ACP 根的 WAL 持续被写，扫描途中一变，所有原生会话与其他实例的会话都会因 `ErrSourceChanged` 被标为部分覆盖并反复重试。某个 ACP 根或其 `brain/` 不可读时，对原生会话在该根下的探测出错会置位未验证副本（`155-186`、`205`），隔离失效。设计也没有区分摘要失败时 `logsAbsent` 的边界。关闭条件：摘要观测按家族或实际贡献根收敛；ACP 根级与摘要级失败不向原生家族传播，只有该根下确有可读日志副本时才纳入保守处理，任一根不可读时 `logsAbsent` 保持假；删去 `:199` 里「若用例证明现有代码不翻转则不做隔离」的退路。
- **AAS-ARCH-R1-F4 · P2 · open**。`architecture.md:136`、`171`。与 AAS-REQ-R1-F1 同源：实例目录名还会进入两库的覆盖检查点，单域扫描后跨消费端残留，并随便携备份外泄。关闭条件：随需求收口。推荐在发现阶段为不可读 ACP 根构造不含原始实例目录名的摘要路径键，并与消失判定和来源归属保持一致；若保留原始路径键，则补齐检查点、双域清理与备份清洗的设计。
- **AAS-ARCH-R1-F5 · P2 · open**。`architecture.md:37-40`、`124`。枚举规则只写了普通文件、缺目录和符号链接，没有定义实例目录无权限、`antigravity-acp` 是普通文件或特殊文件等情形；落入忽略分支会违反需求 3。超过 64 个实例时报部分覆盖，但基线 `internal/ingest/source_failure.go:119-126` 与 `internal/watch/watch.go:119-133` 对这类错误一律重试，`watch` 会每轮清空指纹反复扫描。关闭条件：给出两级目录各错误码的处置表；写明超上限时的错误类型、doctor 的原因码，以及 `watch` 的有界重试方式。
- **AAS-ARCH-R1-F6 · P3 · open**。`architecture.md:190`。契约改动清单漏了 `docs/specs/cli-manual.md:1404` 关于 FSEvents 只监听三个原生根的表述；两份 README 里没有相关条目，清单却写了要改。关闭条件：列出手册的两处修改点，README 标为当前无对应条目。
- **AAS-ARCH-R1-F7 · P3 · open**。`architecture.md:38-42`。64 的上限只在确认有效根之后生效，容器目录混入大量无效子项时仍会逐项打开。关闭条件：对检查的目录项总数也设上限，或把该上限的目的改写准确。

### 证据与未审范围

只读核对了文档全文与 `internal/platform`、`internal/ingest`、`internal/scanruntime`、`internal/store`、`internal/usage`、`internal/session`、`internal/watch`、`internal/doctor`、`internal/backup`、`internal/extension`、`internal/quota`、`internal/usagehook` 的相关实现，以及 `apps/macos` 的刷新调度与宿主代码。未运行产品与测试，没有实测 T3 活跃写入时的冲突频率与事件合并次数。

### 下一步指令

修复：antigravity-t3-acp-source / requirements.md, architecture.md, tasks.md

## Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-agy-acp-design-rereview-02`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high。初稿作者是 Claude Code 的 Claude Fable 5.2，本轮修订作者是 Claude Code 的 Claude Opus 5.5。工作树 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，送审文档 blob `26e4bff6596eb9576101029e05b93a809eaa23d7`。

### 上一轮发现的处置

- **AAS-ARCH-R1-F1 · P1 · closed**。对照 `internal/ingest/antigravity.go:1059-1199`、`internal/ingest/ingest.go:255-286`、`internal/scanruntime/antigravity_cleanup.go:33-83`、`internal/usage/usage.go:892-929`、`2431-2446` 与 `internal/session/session.go:424-456`、`1260-1292`、`2302-2355`：`architecture.md:39-44`、`160-169` 的四条消失不变量覆盖了全部移除入口。枚举与捕获之间、捕获与提交之间目录变化时，删除证明重新枚举并比对枚举摘要与摘要代次，事务开始前与提交前各检一次，空证明使所有调用方拒绝删除。
- **AAS-ARCH-R1-F2 · P1 · closed**。对照 `apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift:51-229` 与 `apps/macos/AgentDeckApp/AgentDeckApp.swift:277-281`：`architecture.md:217-229` 把容器目录加入根列表，在 `.gemini` 分支前新增独立的 ACP 分支，不返回额度请求；丢事件按覆盖范围区分；带符号链接守卫；排入的刷新沿用共享周期额度门禁。
- **AAS-ARCH-R1-F3 · P1 · closed**。对照 `internal/ingest/antigravity.go:80-227`、`255-316`：贡献家族的定义自洽，原生三根同族，各 ACP 实例独立成族。`148-156` 的五条按会话规则没有矛盾，覆盖所有组合。`logsAbsent` 不进入来源身份和游标键，置假不引起重读。
- **AAS-ARCH-R1-F4 · P2 · closed**。`architecture.md:79-95`、`270-282` 引入不含实例目录名的记录键。
- **AAS-ARCH-R1-F5 · P2 · closed**。`architecture.md:54-73` 给出两级目录的处置表，`207-215` 给出有界重试设计。
- **AAS-ARCH-R1-F6 · P3 · closed**。`architecture.md:299-304` 补齐手册两处改动，并写明两份 README 没有对应条目。
- **AAS-ARCH-R1-F7 · P3 · closed**。`architecture.md:49`、`62`、`77` 新增 256 子项上限，与 64 根上限分开说明。

### 作者在评审要求之外增加的机制

- 可读根在摘要失败时也用记录键：正确且必要，否则 `internal/ingest/antigravity.go:114` 会把真实根路径写进检查点、失败缓存和备份。
- `watch` 把 ACP 读取错误折算进指纹：正确且必要，否则 `internal/watch/watch.go:80-83`、`343-345` 会让 `watch` 退出并把带路径的错误打印出来。
- 只被根级问题挡住的保留记录记为记忆失败：方向必要，但有遗漏，见 AAS-ARCH-R2-F2。
- 项目借用范围收敛到贡献家族：正确且必要。改动前只有原生三根，它们同属原生家族，纯原生会话的借用结果与现有测试期望（`internal/ingest/antigravity_test.go:202-242`）不变。
- 记录键只用于瞬态的根级不可读记录与单次删除证明，不进入持久的用量、会话键或游标键。目录重建、跨卷移动后键改变，只会在下一次扫描重新观测并回收旧键。

### 🔴 新发现

- **AAS-ARCH-R2-F1 · P2 · open**。位置：`architecture.md:93`、`236`、`278`。文档写 `doctor` 与 Desktop 健康显示末级名字 `antigravity-acp`，并把扫描警告、`watch` 事件、`doctor` 与 Desktop 健康写成同一种输出。源码中 `doctor` 清空路径只输出资源、原因码与计数（`internal/doctor/doctor.go:614-624`），`watch` 事件只输出原因码（`internal/watch/watch.go:115-156`），显示分类、末级名字与原因码的是扫描警告和 `store.SourceIssues`。关闭条件：在这三处区分三种渲染格式。
- **AAS-ARCH-R2-F2 · P2 · open**。位置：`architecture.md:211-212`。设计没有给「只被根级问题挡住的保留记录」规定与普通不可读会话不同的身份。基线 `internal/ingest/antigravity.go:318-320` 固定写入 `Identity: "unreadable"`，而 `internal/ingest/source_failure.go:174-191` 的失败代次只比对含 `Identity`、不含 `ReadError` 的指纹。最小反例：ACP 根 A 无权限，已入库会话 C 被保留并记为记忆失败；随后 A 恢复可读，但 C 处于日志尚在而摘要未写出的状态，本应重试；`internal/usage/source_pipeline.go:264` 与 `internal/session/source_pipeline.go:535` 先查已知失败，因身份未变命中旧条目，`watch` 不再重试 C。关闭条件：规定这类保留记录使用独立的身份，使它的失败代次与需要重试的保留记录隔离。
- **AAS-ARCH-R2-F3 · P3 · open**。位置：`architecture.md:82-84`、`92-95`。只写了目录重建时记录键的行为，没有写跨卷移动、备份恢复到另一卷或另一台机器后的后果，也没有写设备号是否经 `internal/platform/source_device.go:24-31` 的 `platform.SourceDevice` 归一。关闭条件：补明这三点。
- **AAS-ARCH-R2-F4 · P3 · open**。位置：`architecture.md:205`。没有写明容器及其祖先按 `os.ErrNotExist` 缺失、没有问题也没有 ACP 根时，不向指纹写入额外内容。无条件哈希空的枚举摘要会改变没有容器的环境下的指纹，与 `tasks.md:107` 矛盾。关闭条件：在该处写明这一点。

### 证据与未审范围

只读通读架构全文与 Round 1 记录，逐行核对了上文引用的 Go 与 Swift 源码及两份稳定规格。没有运行产品、测试或并发写入实测，没有读取真实本机状态或会话内容。

## Round 3 — 2026-12-09

### 📋 独立复评

📊 综合评分 9/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

请求 `v0100-agy-acp-design-rereview-03`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 high。本轮修订作者是 Claude Code 的 Claude Opus 5.5。工作树 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，即已发布的 v0.9.0 的标签提交，送审文档 blob `bd530dac0564a229ff09ed412213b282caf77276`。

### 上一轮发现的处置

- **AAS-ARCH-R2-F1 · P2 · closed**。`architecture.md:97-98`、`114`、`244`、`286` 把三种渲染面分开，没有旧说法残留。
- **AAS-ARCH-R2-F2 · P2 · closed**。`architecture.md:217-220` 为只因根级问题不能移除的保留记录规定独立身份 `unreadable:held`。四项核对都成立：
  1. 上一轮的反例已消除：根恢复后会话切回 `unreadable`，失败代次（`internal/ingest/source_failure.go:174-191`）改变，已知失败不再命中，恢复重试。
  2. 反方向与相邻状态成立：从 `unreadable` 切到 `unreadable:held` 会覆盖旧条目并停止空转；根问题在两种稳定类别间切换时根级记录换代；根在可读与不可读之间反复切换时每次变化触发一次扫描；同一会话被两个有问题的根挡住时，任一根不稳定就重试。
  3. 身份切换确实改变两域的库存指纹（`internal/usage/usage.go:1084-1090`、`internal/session/titles.go:99-105`），促使 `watch` 扫一次；那次扫描按每源检查点跳过未变化的来源，不触发全量重读。
  4. 全仓只按前缀判断 Antigravity 身份（`internal/ingest/antigravity.go:301`、`internal/usage/usage.go:865`），生产代码没有对 `unreadable` 的精确比较。
- **AAS-ARCH-R2-F3 · P3 · closed**。`architecture.md:82`、`84`、`86`、`88` 写明了 `platform.SourceDevice` 的归一行为，以及跨卷移动、备份恢复与摘要碰撞的后果。
- **AAS-ARCH-R2-F4 · P3 · closed**。`architecture.md:210` 写明容器及祖先缺失且没有问题、没有 ACP 根时不向指纹写入任何内容，与 `internal/watch/watch.go:310-318`、`369-372` 及 `tasks.md:130` 一致。

### 🔴 新发现

- **AAS-ARCH-R3-F1 · P3 · open**。位置：`architecture.md:217`，关联 `167-169` 与 `tasks.md:86`。设计对「在所有可读的根下两种日志都已不存在、只因根级问题不能移除」的会话一律赋予 `unreadable:held`，理由是重试与否由根级记录的类别决定。但在发现与隐藏判定之间存在竞态：发现时实例目录不在，来源与已观测集合里没有任何根级不可读记录；隐藏判定重新枚举时遇到枚举问题，可能还是不稳定的 `source_changed`。这时没有根级记录承载重试决策，保留记录若仍用 `unreadable:held`，整轮只剩记忆失败，`ingest.NeedsRetry` 为假，这个撕裂的轮次被跳过重试并落盘指纹（`internal/usage/usage.go:745-749`、`internal/scanruntime/scanruntime.go:1364-1369`、`internal/watch/watch.go:115-156`）。`watch` 下一轮会重新发现并改变指纹，不会永久不重试或误删，所以定为 P3。关闭条件：在 `217` 补明 `unreadable:held` 的前提是已观测集合里已有根级不可读记录；没有根级记录、只在隐藏判定重新枚举时受阻的情形沿用 `unreadable`。

### 证据与未审范围

核对了本轮改动区段与上文引用的源码行，并检索了全仓的 `unreadable` 与 `IsAntigravitySourceIdentity`。三项文档检查均退出 0。未改动的章节沿用前两轮结论。没有运行产品、测试或并发写入实测。

## Round 4 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-agy-acp-design-review-r4`。Antigravity 在独立冷上下文只读复评，实际模型 Gemini 4 Neon，thought level 为 medium。本轮修订作者是 Claude Code 的 Claude Opus 5.5。工作树 HEAD `72bf95eaf228271392bf61d181b409753831aeee`，送审文档 blob `2c47d68bd6c4b4675a3a1583c0a75e1d104e374c`。

### 上一轮发现的处置

- **AAS-ARCH-R3-F1 · P3 · closed**。`architecture.md:22`、`217-221` 规定 `unreadable:held` 必须同时满足两个前提：本轮发现得到的来源里已有至少一条根级不可读记录，且判定当下重新枚举得到的所有根下该会话的两种日志都已不存在。发现时没有根级记录、只在隐藏判定重新枚举时受阻的竞态沿用 `unreadable` 与现有重试。`tasks.md:86` 同步断言该竞态下身份为 `unreadable` 且 `NeedsRetry` 为真。

### 作者自行增加的改动

- **推迟摘要改写的专用哨兵错误**（`architecture.md:24`、`214`、`222-226`）。必要性成立：不区分时，某个 ACP 实例存在稳定问题且有待改写为仅摘要的原生会话，`validateSummaryReplacement` 返回普通的 `ErrSourceChanged`，`Remember` 不标记 `Remembered`，`watch` 每轮清空指纹并重扫。正确性对照源码成立：
  1. 哨兵错误包裹 `ErrSourceChanged`，经 `internal/ingest/source_failure.go:108-109` 映射为 `source_changed`。
  2. `FailureCache.Remember`（`source_failure.go:193-203`）置 `Remembered`，用量与会话两条管线及 `watch` 不再因它触发重试；整轮是否重试由同轮必定存在的根级记录决定。
  3. 持久化条目保留 `Retry: true`，`FailureCache.Known`（`source_failure.go:187`）不以它短路。该会话在问题消除前后身份与失败代次不变，若置假则改写永远不执行。
  4. 副作用是 CLI 启动 `watch` 时不载入已存指纹（`cmd/agentdeck/main.go:3681-3687`），进程重启时多扫一次，文档已如实说明。
- **`unreadable:held` 的双重前提**。第一前提保证凡出现该身份，同轮必有根级记录承载重试决策。第二前提区分「只被不可读或截断的根挡住」与「在可读根下日志尚在但缺摘要」。两条管线原样传递身份与读取错误，与 `inventoryFingerprint` 和 `IsAntigravitySourceIdentity` 兼容。

### 新发现

无。

### 证据与未审范围

核对了全文与 11 处源码行号引用，均与 HEAD 的实际源码行吻合。读了 `internal/ingest`、`internal/usage`、`internal/session`、`internal/scanruntime`、`internal/store`、`internal/watch`、`internal/platform`、`internal/doctor` 与 `cmd/agentdeck/main.go` 的相关实现。没有运行产品或测试。没有重复核对本轮未改动的 Swift 与 Desktop 源码。证据门禁针对 `requirements.md`、`architecture.md`、`tasks.md` 三份文档的内容状态 `e46c9450e9766dbcd528e344b19ed94b90a66b4592e440ad9d8d14108374edb1`，三项评审准则均有通过证据。
