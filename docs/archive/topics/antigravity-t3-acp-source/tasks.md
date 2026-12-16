---
status: historical
retired: 2026-12-16
created: 2026-12-08
updated: 2026-12-09
---

# Antigravity 的 T3 ACP 根纳入来源 — 任务

来源为 Beads `ad-antigravity-t3-acp-root-as-source` 和用户 2026-12-08 把它纳入 v0.10.0 的决定。设计基线为 `main` 的 `72bf95eaf228271392bf61d181b409753831aeee`，即已发布的 v0.9.0 的标签提交（Core Schema 40）。设计在 T3 创建的隔离工作树里完成，分支 `t3/9380ae2b`。本文件是本主题唯一的状态权威。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| architecture.md | [x] | [x] |
| UX | n/a | n/a |
| tasks.md | [x] | [x] |

本主题不新增界面、文案、状态或字段，ACP 会话以现有的 Antigravity 形态出现在各界面，所以界面文档不适用。契约只有来源这一个领域，用一份架构文档。用户 2026-12-09 在主控线程决定：本版不标示「经 T3 派发」，存量导入只写发布说明，不为 T3 派发的会话另设辅助会话规则。三项决定都不产生界面元素，文档集因此就是上表这四行。决定的记录和落点见 [需求](requirements.md)。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `acp-root-admission` | [x] | [x] |
| 2. `acp-source-discovery` | [x] | [x] |
| 3. `acp-watch-refresh` | [x] | [x] |
| 4. `acp-acceptance` | [x] | [x] |

任务 1 先行，它交付的枚举结果是任务 2 和任务 3 共用的契约。任务 2 和任务 3 都只依赖任务 1，彼此文件不重叠，可以并行。任务 4 在前三项通过评审后进行。

## 开始条件与验证

- 开发以三份文档通过评审后的内容为准，并以届时的 `main` 为基线。基线变化涉及下列文件时，先核对 [架构](architecture.md) 第 1 节的现状一栏是否仍成立。
- 全部自动化测试用合成夹具，在测试自己的临时 home 和临时状态根里运行。夹具的实例目录名是虚构的，只出现在夹具的目录名里，不写进合成的会话正文。测试不读真实的 `~/.t3`、`~/.gemini` 和 AgentDeck 状态目录，不运行已安装的 `agentdeck`，不执行真实的 `agy`。
- Go 测试统一用 `scripts/run-go-test.sh`。新增的 Go 用例名都以 `TestAntigravity` 开头，使下文的 `-run` 选择能命中；各任务的开发和评审只跑所列的定向命令，并核对 `-run` 实际命中了新增的用例。完整的 Go 套件、race 和原生套件在最后一个相关候选通过评审后跑一次，拉取请求的 CI 在同一提交上跑过就不在本地重复。[项目验证矩阵](../../../../.agent-instructions/project-rules.md)
- 变异的判定看测试日志里对应用例的失败行，不只看退出码；编译失败不算击杀。
- Swift 的定向测试在仓库根目录的 Bash 会话里定义下面的函数后运行。它用独立的临时 home 和临时 SwiftPM 构建目录，结束时删除：

```bash
agentdeck_slice_swift() (
  set -euo pipefail
  swift_action=$1
  shift
  slice_root=$(mktemp -d /private/tmp/agentdeck-macos-swift.XXXXXX)
  trap 'rm -rf "$slice_root"' EXIT
  mkdir -p "$slice_root/home"
  env HOME="$slice_root/home" CFFIXED_USER_HOME="$slice_root/home" \
    swift "$swift_action" --package-path apps/macos --scratch-path "$slice_root/swift" "$@"
)
```

- 每项需求的验收方式见需求文档的验收表。下面各任务列出自己负责的需求编号。

### 1. acp-root-admission

实现 [架构](architecture.md) 第 2 节：ACP 根的位置、枚举结果、两级目录的处置、两个上限、记录键、形状白名单和打开规则。负责需求 2、3、4 的准入部分，以及需求 16 中记录键的部分。

- 共享契约：`internal/platform` 新增一个枚举方法，返回架构第 2 节的枚举结果，即有序的根列表（每项带真实路径、记录键和家族）、问题列表（每项带记录键、不带路径的错误、稳定标记和问题类别）、截断标记和枚举摘要。任务 2 和任务 3 只通过这个方法取得 ACP 根，不自行列目录，也不自行拼实例路径。方法的签名和字段在本任务的交接里写明，任务 2、3 以它为准。
- 范围内：`internal/platform/antigravity.go` 及其测试。新增枚举方法和记录键；`AntigravityPathKind` 增加 ACP 形状；`OpenConversationDB` 接受 ACP 根下的会话库。`Roots` 的签名和结果不变。
- 范围外：`internal/ingest` 的发现语义，任何调用方的行为，额度、扩展和可执行文件查找。本任务结束时没有调用方使用新方法，产品行为没有变化。
- 用例：零个、一个、多个实例和排序；子项正好 256 个和 257 个；根正好 64 个和 65 个；架构第 2 节处置表的每一行各一例，包括通往容器的每一级分别为不存在、符号链接、普通文件、无权限，子项为普通文件、特殊文件、符号链接，实例目录无读权限和无进入权限，`antigravity-acp` 为不存在、符号链接、普通文件、特殊文件、无权限，列出后子项消失；每一例的原因码与稳定标记符合处置表；白名单内外的每一类路径，包括 ACP 根的 `settings.json`、`cache/`、`log/` 被拒绝，记录键被拒绝；硬链接数大于 1 的文件；设置 `T3CODE_HOME` 后结果不变；记录键对同一目录稳定、目录重建后改变、不含实例目录名；所有问题的错误文本里搜不到夹具的实例目录名；同样的目录得到同样的枚举摘要，增删一个实例或出现一个问题时摘要改变。
- 变异：名字规则放宽或收紧；两个上限各差一；记录键的输入换成实例目录名；某一级改为跟随符号链接；问题的错误改回带路径的 `os.PathError`；ACP 根不再按名字排序。各变异须让对应用例出现失败行。
- 级别 L3：这是隐私边界。除定向测试外运行隐私检查。
- done-when：

```bash
scripts/run-go-test.sh ./internal/platform -run 'Antigravity'
bash scripts/check-privacy.sh
```

### 2. acp-source-discovery

实现架构第 3、4、5、6 节，第 7 节「有界重试」里由 `ingest` 负责的记忆分类，以及第 11 节：把枚举结果接入发现、选择、去重、清理和来源归属，实现失败隔离和消失不变量，根级记录使用记录键。负责需求 1、4（扫描级的标记检验）、5、6、7、8、9、10、12、13、14、15、16，以及需求 2 中由扫描负责的部分。

- 范围内：`internal/ingest/antigravity.go`；`internal/ingest/ingest.go` 的 `PlanHidden`；`internal/ingest/source_failure.go` 的 `Remember`；`internal/ingest/antigravitytest/fixture.go` 增加构造 ACP 实例的入口；以及 `internal/ingest`、`internal/usage`、`internal/session`、`internal/scanruntime`、`internal/store`、`internal/doctor`、`internal/backup` 的测试。
- `internal/ingest/antigravity_generations.go` 不含根列表，会话库位置由选中日志的路径推出，预期不需要改产品代码，只补 ACP 会话走补全的回归用例。
- 范围外：`internal/platform` 的准入规则、监听、Swift 代码、`internal/quota`、`internal/usagehook`、`internal/extension` 的产品代码，价格目录，任何表结构和版本常量。用量和会话读取器的产品代码预期不需要改，若发现必须改，先说明原因。
- 顺序：先把枚举结果接入发现，同时保留现有的全局保守规则、跨根摘要观测表、跨根项目借用和只认原生根的消失判定。在这个中间状态上写出下列先失败用例，确认每一条都出现失败行，再按架构第 3、4 节实现。基线已由代码证实会翻转和误删，这些规则不是可选项，没有「用例通过就不改」的退路。
  - 隔离：某个 ACP 根整体不可读、摘要库不可读、摘要库在两次观测之间变化、`brain/` 不可读、单个日志不可读，分别一轮扫描；原生维护会话和另一实例的会话，其 `BRAIN_UPDATE` 判定、选中日志、游标键、借用到的项目和覆盖状态与该根正常时相同，用量和会话都没有重读字节，也没有被标为部分覆盖。夹具里有一个原生会话的摘要行没有工作区，同一 `project_id` 的工作区只写在 ACP 根的摘要行里；断言该原生会话在 ACP 根正常和失败的两轮里都不从 ACP 行借用项目。
  - 有副本的会话：失败的 ACP 根指摘要库不可读、仍在根列表里的根。原生会话在这样的根下有可读日志副本时，按保守规则处理。另做一例探测出错：让该根的 `brain/` 无权限，被探测的原生会话是带 `BRAIN_UPDATE` 标记的维护会话，日志在 CLI 根；断言它不被当作有副本，`BRAIN_UPDATE` 判定和游标键与该根正常时相同。只有 `brain/` 不可读而摘要库可读的根不是失败根，原生会话不会被探测到那里，这一例因此必须同时让摘要库不可读。
  - 误删：
    - 容器无权限、容器是符号链接、通往容器的某一级不是目录、某个实例或 `antigravity-acp` 不可读、子项或根数超上限、枚举期间实例消失，每种情形下只存在于 ACP 根的会话都不被 `PlanHidden`、`AntigravityGone` 移除，`CaptureAntigravityDeletion` 返回空。
    - 只有摘要没有日志的 ACP 会话，在其根的摘要库不可读、而枚举本身完整的一轮：`PlanHidden` 不把它列入移除，`AntigravityGone` 返回假。
    - 会话已入库后把它所在的实例目录移走，此时做一次发现；再把实例目录放回并设为无权限，然后用那次发现的来源调用 `PlanHidden` 和 `AntigravityGone`：`PlanHidden` 不把它列入移除，`AntigravityGone` 返回假。那次发现的来源里没有根级不可读记录，所以 `PlanHidden` 给它的保留记录身份是 `unreadable`，不是 `unreadable:held`；把这条记录的错误交给 `Remember` 后，`NeedsRetry` 为真，这一轮需要重试。
    - 捕获证明之后、提交之前新增或恢复一个实例，`Commit` 拒绝提交。
  - 摘要改写：原生会话曾有日志并已入库；把它的日志从全部根删去、摘要行保留。下列三种状态各扫描一轮，每一轮该会话都不被改写为只有摘要，用量和会话保留原事实，该会话标记部分覆盖；问题消除后，该会话本身不做任何改动，下一轮扫描把它改写为只有摘要。
    - 某个 ACP 根的摘要库无读权限，该根的 `brain/` 可读，枚举完整、没有截断。这是第 10 项变异的击杀夹具：该会话的贡献家族只有原生家族，摘要观测复核照常通过；判定当下的重新枚举完整，所有根下日志都不存在，`antigravityLogsGone` 返回真；只有 `logsAbsent` 能拦下改写。
    - 某个 ACP 实例无权限。这是稳定问题，该会话的扫描错误原因码是 `source_changed`，`NeedsRetry` 为假；它在失败缓存里的条目仍标为需要重试，下一轮 `Known` 对它不命中。
    - 根数超上限。
  - 归属：两种记录键和容器目录本身被 `SourceClient` 归到 Antigravity。
  - 落盘：某个 ACP 根不可读的一轮扫描之后，两个库的文件字节里搜不到夹具的实例目录名。
- 其余用例：需求验收表里第 1、4、5、6、7、8、9、10、12、13、14、15、16 行的合成夹具项。其中要有摘要时间为零值的行、只有摘要没有日志的会话、带 `BRAIN_UPDATE` 标记的会话、同一会话跨原生根与 ACP 根、跨两个 ACP 实例、实例删除后恢复、在已有原生检查点的状态上首次引入 ACP 根、ACP 会话缺模型名时走补全。另有：
  - 根顺序：同一会话在原生 CLI 根和 ACP 根都有主日志时，选中 CLI 根的那份，ACP 的那份记为重复副本；在两个 ACP 实例都有主日志时，选中实例名靠前的那份。
  - 扫描级标记：夹具在 ACP 根的 `settings.json`、`cache/`、`log/`、`installation_id`，实例目录的其他文件和 `~/.t3` 的其他位置放置各不相同的标记，经协调扫描完整跑一轮；两个库的数据库文件及侧车的字节、扫描结果和 doctor 输出里都搜不到任何标记。
  - 实例目录名与渲染面：在根不可读的一轮、失败消除后的一轮、之后只跑用量和只跑会话的各一轮，以及对每个状态做的便携备份归档里，搜不到夹具的实例目录名。根不可读的一轮里，扫描返回的 `SourceIssue` 和 `store.SourceIssues` 给出分类 `transcript`、路径 `antigravity-acp` 和需求第 12 项的原因码；doctor 报告里对应的是检查 `source`、资源 `transcript`、同一原因码和计数，没有路径字段的内容，整份报告里搜不到记录键和实例目录名。
  - 有界重试：夹具在该轮发现时已看到稳定问题，来源里有它的根级记录。稳定问题和只被它挡住的保留记录，扫描错误的 `NeedsRetry` 为假，再扫一轮时 `FailureCache.Known` 返回记住的失败；这类保留记录的身份是 `unreadable:held`，日志尚在而缺摘要的保留记录是 `unreadable`；问题类别改变时根级记录记住的失败不再命中；不稳定的问题和日志尚在的保留记录 `NeedsRetry` 仍为真。另做一例切换：会话先被稳定的根问题挡住并被记住，随后根恢复可读，而该会话的日志还在、摘要行尚未写出；下一轮 `Known` 对它不再命中，它的扫描错误 `NeedsRetry` 为真，`watch` 恢复重试。
- 变异：至少做下表各项，每项须让表中的击杀用例出现失败行。

  | 变异 | 击杀用例 |
  | --- | --- |
  | 1. 根顺序改为 ACP 根在前 | 其余用例「根顺序」 |
  | 2. 去掉 `app_data_dir` 的家族限制 | 需求验收表第 6 行：另一实例的绝对路径、原生根名使 ACP 摘要库不可读，原生摘要行指向 ACP 根使原生摘要库不可读 |
  | 3. 消失判定不在判定当下重新枚举 | 误删第三条：实例移走后发现、放回并设为无权限后判定 |
  | 4. 消失判定只认原生根的不可读记录 | 误删第二条：只有摘要的 ACP 会话，其根摘要不可读 |
  | 5. 删除证明的 `Gone` 不重新枚举 | 误删第四条：捕获后、提交前新增或恢复实例 |
  | 6. 摘要复核集合改回全局一张表 | 隔离：摘要库在两次观测之间变化时，原生会话和另一实例会话不被标为部分覆盖 |
  | 7. 项目借用改回跨全部根 | 隔离：原生会话在两轮里都不从 ACP 行借用项目 |
  | 8. `BRAIN_UPDATE` 改回全局摘要失败条件 | 隔离：某个 ACP 根的摘要库不可读、其 `brain/` 可读的一轮，原生维护会话的 `BRAIN_UPDATE` 判定不变 |
  | 9. 失败根的探测出错改回记为未核实副本 | 有副本的会话：摘要库不可读的 ACP 根下 `brain/` 无权限，维护会话的 `BRAIN_UPDATE` 判定和游标键不变 |
  | 10. `logsAbsent` 在有问题时为真 | 摘要改写的第一种状态：某个 ACP 根的摘要库不可读，枚举完整 |
  | 11. 根级记录改用真实路径 | 落盘；实例目录名与渲染面中对两个库和备份归档的字节搜索。记录键和真实路径的末级名字都是 `antigravity-acp`，只断言路径不能击杀它 |
  | 12. `Remember` 不识别稳定问题 | 有界重试：`NeedsRetry` 为假、`Known` 命中 |
  | 13. `AntigravitySourceClient` 改回只认 `/.gemini` | 归属 |
  | 14. 只被根级问题挡住的保留记录改回身份 `unreadable` | 有界重试：切换后 `Known` 不再命中、`NeedsRetry` 为真 |
  | 15. 保留记录用 `unreadable:held` 时不要求本轮来源里已有根级记录 | 误删第三条：保留记录身份为 `unreadable`，`NeedsRetry` 为真 |
  | 16. 推迟改写的哨兵错误不标为 `Remembered` | 摘要改写的第二种状态：实例无权限的一轮，该会话的 `NeedsRetry` 为假 |
  | 17. 推迟改写在失败缓存里的条目标为不需要重试 | 摘要改写：问题消除后、会话本身不变的下一轮被改写 |
- 级别 L3：失败隔离与误删是数据安全，记录键是隐私边界。除定向测试外运行隐私检查。
- done-when：

```bash
scripts/run-go-test.sh ./internal/ingest ./internal/usage ./internal/session ./internal/scanruntime ./internal/store -run 'Antigravity'
scripts/run-go-test.sh ./internal/doctor ./internal/backup -run 'Antigravity'
bash scripts/check-privacy.sh
```

### 3. acp-watch-refresh

实现架构第 7 节的指纹与 Desktop 部分。负责需求 11，以及需求 2 中 `watch` 指纹的部分。

- 范围内：`internal/watch/watch.go` 的 `AntigravityFingerprint` 及其测试；`apps/macos/AgentDeckShared/DesktopRefreshScheduler.swift` 中 `DesktopSourceChangeMonitor` 的根列表、新增的 ACP 路由函数、`receive` 及从中提取的单事件判定函数；`apps/macos/AgentDeckTests/DesktopRefreshSchedulerTests.swift`。
- 范围外：`DesktopRefreshCoordinator` 和 `DesktopRefreshTiming` 的合并策略、额度刷新路径、`AgentDeckApp.swift` 的接线、任何界面代码。合并策略不改，只用现有用例确认 ACP 事件走的是同一条合并路径。
- 用例：
  - Go 指纹在 ACP 日志追加、摘要库或侧车变化、新实例出现、新会话目录出现、实例从不可读变为可读、实例数越过上限时变化；在 `settings.json`、`cache/`、`log/`、`conversations/` 和实例目录其他内容变化时不变；容器不存在时与现状结果相同；ACP 根或其 `brain/` 不可读时不返回错误，连续两次计算结果相同；返回的错误和指纹里都没有实例目录名。
  - Swift 路由对容器、实例目录、`antigravity-acp` 和 `brain` 各层返回只请求来源的目录变化，对摘要库三个文件和两种日志返回来源变化，对 `settings.json`、`cache/`、`conversations/`、`log/`、实例目录其他内容、不合规的实例名返回空。Go 与 Swift 的形状用例成对。
  - 单事件判定：ACP 的文件事件、目录事件、ACP 目录层级上的丢事件、只覆盖容器的丢事件（路径为容器、`providers`、`~/.t3`）都只请求来源，请求额度为假；ACP 的符号链接事件、白名单外路径及其上的丢事件两者都为假；覆盖 home 的丢事件照旧两者都为真；现有 `.gemini` 用例不变。
  - 真实事件：在临时 home 里建 ACP 夹具并启动 `DesktopSourceChangeMonitor`，对同一日志连续追加多次、新建会话目录、改写 `settings.json`，记录 `request` 的调用次数，`quotaRequest` 的调用次数为零，改写 `settings.json` 不调用 `request`。
  - 合并：ACP 事件经 `request` 进入的是 `enqueueAutomaticRefresh` 的来源变化路径，高频追加的合并由现有的 `DesktopRefreshCoordinatorTests` 中 `testContinuousSourceWritesRefreshAtFixedIntervalsAndDeliverTheLastWrite` 和 `testSourceBurstDuringScanCreatesOneFollowUpAndRetainsPublishedValue` 覆盖，done-when 按名字运行这两条。记录真实事件用例里的 `request` 次数。
- 变异：ACP 目录事件请求额度；只覆盖容器的丢事件请求额度；去掉 ACP 分支使 ACP 路径落到通用分支；去掉 ACP 分支的符号链接守卫；Swift 的实例名规则与 Go 不一致；Go 指纹对 ACP 错误改回返回错误。各变异须让对应用例出现失败行。
- 级别 L2。
- done-when（Swift 命令使用上文的 `agentdeck_slice_swift`）：

```bash
scripts/run-go-test.sh ./internal/watch -run 'Antigravity'
agentdeck_slice_swift test --filter 'DesktopRefreshSchedulerTests|DesktopRefreshCoordinatorTests/(testContinuousSourceWritesRefreshAtFixedIntervalsAndDeliverTheLastWrite|testSourceBurstDuringScanCreatesOneFollowUpAndRetainsPublishedValue)'
```

### 4. acp-acceptance

端到端核对、真实副本对账、契约收口和发布说明条目。负责需求验收表的真实副本对账一栏、需求第 17 项、需求 2 中 `watch` 不反复重扫的端到端核对，以及架构第 12 节。

- 范围内：`cmd/agentdeck/e2e_test.go` 的隔离流程增加 ACP 夹具，核对 `usage`、`session`、`doctor`、`backup`、`watch` 的输出；`cmd/agentdeck` 下新增 `TestAntigravityACP` 开头的用例；`docs/specs/cli-design.md` 按架构第 12 节的清单修改并新增版本行；`docs/specs/cli-manual.md` 按架构第 12 节的清单修改；本文件的 [发布说明条目](#发布说明条目) 专节。
- 范围外：JSON 契约夹具的字段。本主题不新增字段，`cmd/agentdeck/testdata/phase7/gui-json-contract.json` 的形状不应变化；若发生变化，说明这是设计外的改动，停下来报告。`README.md` 和 `README_zh.md` 当前没有描述 Antigravity 来源范围的条目，不修改。
- 用例：
  - 隔离流程里，带标记和虚构实例目录名的 ACP 夹具经 `scan`、`usage scan`、`session scan`、`doctor`、`backup` 各命令的文本、JSON 和 NDJSON 输出，以及标准错误，都搜不到任何标记和实例目录名；归档文件的字节里也搜不到。根不可读时，扫描类命令的警告给出分类 `transcript`、名字 `antigravity-acp` 和原因码，`doctor` 的 JSON 里对应检查只有检查名 `source`、资源 `transcript`、原因码和计数，`watch` 事件只带原因码。
  - `watch --format ndjson` 在一个稳定的 ACP 问题（例如根数超上限）下连续两轮：第一轮扫描并报告 `source_unreadable`，第二轮没有扫描；随后消除问题，下一轮扫描一次。
- 真实副本对账按下文进行，结果写入本任务的评审记录。
- 发布说明条目：按 [发布说明条目](#发布说明条目) 专节的要求，把条目文本写进该专节，随本任务一起送评审。
- 最终候选通过评审后，按项目验证矩阵跑一次完整套件，或以同一提交上的 CI 结果代替。
- 级别 L2，契约文档、手册和发布说明条目部分为 L0。
- done-when：

```bash
scripts/run-go-test.sh ./cmd/agentdeck -run '^Test(IsolatedEndToEndFlow|GUIJSONContractFixture|AntigravityACP.*)$'
python3 scripts/check-docs.py
bash scripts/check-whitespace.sh
```

## 真实副本对账

目的是在真实规模和真实字段上核对最终数字，合成夹具测不出这两样。对账读取用户的真实会话日志，执行前要有操作者对这一次读取的确认。下面每一步都受同一组执行守卫约束，守卫的检验方式是执行者在评审记录里列出实际运行的命令，评审逐条核对。

**执行守卫。**

1. 不读正文。任何步骤都不用会显示文件内容的命令查看来源或副本，例如 `cat`、`head`、`less`、不带字段过滤的 `jq`、`SELECT *`；不运行 `session list`、`session search`、`session show`、`usage sessions` 等会列出会话、标题或正文的命令。
2. 不输出敏感字段。每条命令的标准输出和标准错误都重定向到隔离 home 内的文件，不直接显示在终端或对话里。屏幕上只显示从这些文件里按固定字段提取出的数字、模型名和原因码。会话 ID、标题、项目、工作区路径、实例目录名和任何文件路径都不显示、不记录。
3. 不留副本。隔离 home 在对账结束时删除，并确认目录已不存在；对账的任何中间文件都不进入仓库。

**步骤。**

1. 建一个权限 `0700` 的全新临时目录，作为隔离 home。按原相对路径只复制白名单内的文件：各 ACP 根的 `conversation_summaries.db` 及侧车、`brain/<id>/.system_generated/logs/` 下的两种日志。不复制 `settings.json`、`cache/`、`log/`、`conversations/` 和实例目录里的其他内容。需要对照原生根时，同样只复制三个原生根的白名单文件。复制命令不带显示路径的选项，复制完成后只按文件名统计每类文件的个数并显示个数。
2. 复制时来源目录可能正在被写入。先复制摘要库三个文件，再复制日志，随后在副本上以只读方式打开摘要库，只运行 `PRAGMA quick_check` 和 `SELECT count(*)`，只显示结果；打不开就重新复制。副本一经确认即冻结，后续所有数字都以它为准，不再与活动目录比较。
3. 用工作树里构建出的候选程序运行 `usage scan` 和 `session scan`，格式为 JSON，环境变量 `HOME` 指向隔离 home，状态目录随之落在隔离 home 之内。运行前用候选程序的诊断输出确认状态目录解析到隔离 home 内，只提取这一个字段核对。这项核对必须先于任何扫描，包括第 5 步的第二次扫描；执行脚本在核对结果不是位于隔离 home 之内、或取不到这个字段时立即退出，不运行任何后续命令。不运行已安装的 `agentdeck`，不读写真实的 AgentDeck 状态目录，不执行 `agy`。
4. 独立统计副本。统计程序写在仓库之外，与产品代码无关，以 `python3 -I` 运行。它逐行解析日志，只取记录类型、步骤号、模型名和三项 Token 字段；会话 ID 只在内存里用于按步骤去重，不输出。日志选择与契约一致：有主日志用主日志，没有才用备用日志。输出只有汇总：`PLANNER_RESPONSE` 的条数、三项 Token 的合计、按模型分组的条数与合计、不可解析的行数、同一步给出不同数值的次数。它捕获所有异常并只计数，不打印异常内容、行内容或路径。
5. 逐项比较：调用数、普通输入、缓存读取、输出、各模型的调用数与 Token、有日志的会话数。产品一侧只用聚合查询取得这些数字：扫描结果 JSON 里的计数字段、按模型分组的用量统计，以及对隔离状态库的 `count`、`sum` 加 `GROUP BY` 查询。有日志的会话数两侧的口径如下，只有摘要的会话也进会话索引，所以不拿会话索引的总数与它比较：
   - 产品一侧：会话库 `session_sources` 里 `identity` 以 `agy:` 开头、但不以 `agy:summary:` 开头的行数，即从日志读取的 Antigravity 会话。以 `agy:summary:` 开头的行是只有摘要的会话，另记一个数；两者之和是会话索引里的 Antigravity 会话数。
   - 独立统计一侧：冻结副本里被某个摘要库列出、且在按 `app_data_dir` 解析出的数据根下有主日志或备用日志的会话，按会话 ID 去重计数。摘要列出而没有日志的会话、有日志而没有任何摘要列出的会话各另记一个数；后者不是来源，不进入比较。会话 ID 只在内存里使用。

   再记录首次扫描的耗时与峰值内存、未定价模型及其 Token 占比、`malformed` 和 `native_conflicts` 的计数。随后对同一隔离 home 再运行一次第 3 步的两条扫描，按下列各项核对第二次扫描：
   - 第二次 `usage scan` 结果的 `imported`、`updated`、`replaced`、`source_resets` 均为 0。
   - 两次扫描之后各对用量库 `usage_source_files` 求一次行数、`size` 合计与 `cursor` 合计，三个数不变。
   - 有冲突的来源按契约不写用量检查点，每轮从头重读。记录这类来源的个数：产品一侧取会话库从日志读取的 Antigravity 会话数，减去 `usage_source_files` 里 `identity` 以 `agy:` 开头、但不以 `agy:summary:` 开头的行数；独立统计一侧取存在同一步给出不同数值的会话数，并给出这些会话在副本里的日志字节合计。产品一侧的差值把所有没有用量检查点的日志来源都算进去，第二次扫描还有其他不可读来源时会偏大，而它们与冲突来源的原因码同为 `source_unreadable`，无法区分；这时以独立统计的冲突会话数为准，并在评审记录里注明差值偏大及其原因。独立统计只读每个会话选中的那一份日志，只看得到同一日志内对同一步给出不同数值的分歧；另有两类来源级冲突也计入 `native_conflicts`，独立统计看不到：一是选中日志与另一个列出该会话的根下的同名日志（跨根副本）对同一步的时间、模型或三项 Token 不一致，包括任一方自身对这一步给出过不同数值；二是选中日志超过 256 MiB 证据上限而存在跨根副本，此时一致性无法核对，直接计为冲突。（副本与补全所用 generation 记录不一致也是来源级冲突，但副本不含会话库，对账中不会出现。）所以副本里有跨根副本或超过 256 MiB 的日志时，两侧的冲突来源个数不要求相等，上一句「以独立统计为准」也不适用；独立统计另输出同一日志内有分歧的会话数、有跨根副本的会话数和超过 256 MiB 且有跨根副本的选中日志数，差额按各类的数量解释并写进评审记录。
   - 读取字节数以空库首扫后的同一冻结副本为准，按[修复记录的核对口径](../../fixes/antigravity-read-bytes-untraced.md#第二次扫描读取字节数的核对口径)合计第二次扫描中用量和会话实际读取的计量记录流，并核对 `read_bytes`。
6. 通过条件是产品结果与第 4 步对冻结副本的独立统计逐项相等。差额必须能由契约里的规则解释，解释只依据两侧的聚合计数，例如不可解析的行数、按步骤去重的条数、冲突步骤数，并写明每一类的数量；不为解释差额去查看任何行或会话。需求文档里 2026-12-08 的读数不是期望值，来源目录此后一直在增长，不拿它们作比较。
7. 评审记录只写合计数字、模型名和上述计数，以及实际运行的命令。对账结束后删除隔离 home 并确认已删除。

## 发布说明条目

本节是需求第 17 项条目的持久载体。任务 4 把条目原文写进本节末尾的代码块，随任务 4 送评审，评审只以本节文本为准。发版时由发版准备把这段文本并入版本的发布说明；本主题不创建标签，也不发布，条目进入实际发布说明是发版时的核对项。

- 语言：英文，与已发布标签的发布说明相同。
- 分组：按 [项目规则](../../../../.agent-instructions/project-rules.md) 发布说明一节的规范分组。新来源写在 `## Features`；需求第 17 项列出的升级影响和降级行为写在 `## Upgrade and Compatibility`，这是已发布标签一直用来写兼容与回退要求的分组。已发布的 v0.9.0 及其候选版 v0.9.0-rc.4 的 `## Known Limitations` 都有一条「Antigravity sessions started by T3 Code are not read」，条目文本要写明首个包含本功能的版本删去这一条。
- 内容：逐点覆盖需求第 17 项的六点；不写具体的 Token 或金额数字；按规范附上相关的拉取请求或提交标识，合并前无法确定的编号由发版准备补上。

评审按下列步骤核对：

1. 逐点对照需求第 17 项的六点，每一点都能在文本里指出对应的句子。
2. 文本里没有具体的 Token 数或金额。
3. 语言是英文，分组标题符合上面的约定。
4. 写明了删去 v0.9.0 与 v0.9.0-rc.4 里的那条已知局限。

条目文本（任务 4 写入）：

```text
## Features

- Read Antigravity sessions started by T3 Code from `~/.t3/userdata/providers/antigravity/<instance>/antigravity-acp` alongside the three native Antigravity roots, bringing their usage, API-equivalent cost, work signals, session search, diagnostics, and watch/Desktop refresh into AgentDeck under the existing `official` / `personal_subscription` attribution and bounded file allowlist. (<PR/commit reference to be filled during release preparation>)

## Upgrade and Compatibility

- After upgrading, Antigravity historical usage and API-equivalent cost increase in a single step once the first scan completes.
- This increase occurs because Antigravity sessions dispatched through T3 Code were not read by earlier versions and are now included as sources.
- The added totals reflect past calls that already happened and were previously uncounted, not duplicate counting or new consumption after the upgrade.
- Each newly imported call is placed on its own historical timestamp, so every reporting period covering those dates grows while Codex and Claude totals remain unchanged.
- There is no dedicated in-app notice for this import; the menu bar and Widgets update directly once the first scan publishes.
- If you downgrade to an earlier version that does not recognize T3 ACP roots, those sessions are removed from the session list and search index while their recorded historical usage stays preserved.
```

发版准备注记（面向发版者，不直接并入面向用户的发布说明正文）：首个包含本功能的版本在拼装发布说明时，删去 v0.9.0 与 v0.9.0-rc.4 `## Known Limitations` 中的 “Antigravity sessions started by T3 Code are not read.” 一条，并补填 `## Features` 条目末尾的 PR/提交标识。

## 设计中已作的常规决定

下列各项不改变目标、对外契约或不可逆状态，由设计直接决定，理由见架构文档对应小节。

- 主题名沿用派发时给出的 `antigravity-t3-acp-source`，符合小写连字符、无日期和版本前缀的命名规则。
- 实例目录名按安全字符集校验，不限定为 64 位十六进制；子项上限 256，根数上限 64。
- 副本优先级在 IDE 之后按实例目录名升序。
- 逻辑来源路径保持为 CLI 根下的路径。
- `Roots` 保持只含原生根，另设来源根枚举，使额度和 StatusLine 的调用方拿不到 ACP 根。
- ACP 根不准入 `settings.json` 和 `cache/onboarding.json`。
- 不加所有者和权限位检查，与原生根一致。
- 不提升任何版本常量。
- 根级不可读记录用记录键，键由实例子项的设备号和 inode 求得，不以实例目录名为输入；设备号经 `platform.SourceDevice` 归一。
- `PlanHidden` 的保留记录按原因分两种身份：本轮来源里已有根级记录、且只被根级问题挡住的用 `unreadable:held` 并记为记忆失败，其余沿用 `unreadable` 和现有重试，包括只在判定当下重新枚举才遇到问题的竞态。
- 失败按家族收敛：摘要复核集合和项目借用都限于会话的贡献家族。
- 稳定的根级问题和只被它挡住的保留记录记为记忆失败，`watch` 只在指纹变化时重扫。
- 只因本轮有失败根而推迟的摘要改写返回专用哨兵错误，扫描错误记为记忆失败，失败缓存条目仍标为需要重试，问题消除后的下一轮照常复核并改写。
- Desktop 的 ACP 目录事件只请求来源，与 `.gemini` 下含额度文件的目录事件分开。
- 需求 16 的范围是 AgentDeck 从目录结构派生的数据；会话正文、标题、预览和工作区地址是会话内容，不改写。
