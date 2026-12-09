---
status: historical
created: 2026-12-07
retired: 2026-12-09
---

# 缺陷：v0.9.0-rc.3 本机验收暴露的缺陷

本记录承载 v0.9.0-rc.3 安装后本机验收定位的缺陷，随同一个 PR 交付。用户在 2026-12-07
指示先把它们修复后发布 rc.4，因此共用一份记录。

## 现象

### doctor 把应用登记冲突报成正常

升级 cask 后系统拉起了一份旧的开发构建。当时系统里同一应用标识有 55 条登记，
`doctor` 的宿主来源已经完整读到两条 `different_build`，但小组件来源读取结果为
`unknown_format`，检查结论是 `launchservices_unknown`、状态 ok。Beads
`ad-doctor-launchservices-unknown-hides-conflict`。

### doctor --full 报告 111 个不可读的会话来源

`session_source_unreadable` 计数 111，全部是 `otel:codex` 开头的遥测来源。它们不对应
任何文件，本来就没有可读的路径。Beads `ad-doctor-full-counts-otel-sources-unreadable`。

### 开启 StatusLine 捕获后写入的命令路径不是 App 内的路径

通过 `/usr/local/bin/agentdeck`（cask 建的链接）执行 `quota-statusline enable`，写进
Antigravity 设置的命令是链接路径。卸载或换安装方式后该路径失效，且与界面里开启时写入的
路径不一致，撤回时比对不上。Beads `ad-statusline-enable-records-invoked-path`。

### Antigravity 额度窗口没有名称、时长和套餐，未使用的窗口显示 1970 年重置

StatusLine 捕获的四个窗口全部显示为 “Quota window”，没有时长。从未使用的窗口带
`reset_time: 1970-01-01T00:00:00Z` 与 `reset_in_seconds: 0`，被当成一个已到期的重置时刻。
Beads `ad-antigravity-statusline-window-fields`。

### Antigravity 主动额度查询在发布构建里从不执行

手动刷新 Antigravity 额度返回 `probe_failed`，且没有执行任何 `agy` 命令。Beads
`ad-antigravity-quota-version-registry-gate`。

### doctor --full 把没有模型名的旧记录算作未计价模型

`unpriced_models` 计数 4，其中一项是空模型名，对应 Antigravity 的 8,512 条事件。另两项是
`gemini-flash-worker-agy`（255 条）与 `gemini-pro-orchestrator-g1-pro`（293 条）。Beads
`ad-antigravity-legacy-events-empty-model`。

### brew 升级后桌面上的小组件消失

用户在 2026-12-08 报告升级后已放置的小组件不见了，并要求必须修改“升级先卸载”的做法。

## 根因

### doctor 把应用登记冲突报成正常

`registrationCheck` 先判断整体是否完整，任一来源不完整就返回 unknown，已经在完整来源里
读到的冲突被盖住。

### doctor --full 报告 111 个不可读的会话来源

`CheckHealth` 只排除了 Antigravity 来源，对以 `otel:` 为前缀的遥测来源也执行了文件检查。

### 开启 StatusLine 捕获后写入的命令路径不是 App 内的路径

`quotaAgentDeckCommand` 直接使用进程被调用时的路径，没有解析指向 App 包内 helper 的链接。

### Antigravity 额度窗口没有名称、时长和套餐，未使用的窗口显示 1970 年重置

`antigravityBucketV1` 把桶名只用作窗口键，标签写死为 “Quota window”，时长写死为未报告；
重置时间只校验年份在 1 到 9999 之间，纪元零点被接受。

### Antigravity 主动额度查询在发布构建里从不执行

`registeredAntigravityProfiles` 按精确版本号登记响应形状，发布构建的登记表为空，
`permitsDiscovery` 因此恒为假。Codex 与 Claude 的额度读取没有按客户端版本逐个登记的
门槛。用户在 2026-12-07 判定这是过度设计，要求与 Codex、Claude 对齐。

### doctor --full 把没有模型名的旧记录算作未计价模型

只读统计本机 182 份 Antigravity 日志：2026-06 至 2026-11 中旬的 17,336 条应答记录没有
`model` 字段，日志里其他记录类型也不带模型，无法补推。`PriceDiagnostics` 把空模型名
当成一个缺价的模型。两个代理名在价目里没有条目。

### brew 升级后桌面上的小组件消失

Homebrew 的升级与重装就是先完整执行旧版本的卸载、再安装新版本；`uninstall` 里只有
`signal` 在升级时被跳过，`script` 照常执行，Homebrew 也不向脚本传递当前是升级还是卸载
（核对的是本机 Homebrew 源码 `cask/artifact/abstract_uninstall.rb` 与 `cask/upgrade.rb`）。
cask 的卸载脚本在其中执行 `pluginkit -r` 注销小组件扩展。当晚还叠加了另外两件事：升级后
系统拉起了别处的旧开发构建，以及随后对多余副本的注销与删除。三者各自的作用没有分离验证。

## 修复边界

- `internal/doctor/launchservices.go`：完整读取的来源里出现不同构建时报
  `launchservices_conflict`，即使另一来源不完整。不完整来源里的冲突仍按 unknown 处理，
  因为它可能是读了一半的结果。`cli-design.md` 与 `cli-manual.md` 的优先级说明同步修改。
- `internal/session/doctor.go`：`CheckHealth` 跳过 `otel:` 前缀的来源。
- `cmd/agentdeck/quota.go`：`bundledHelperPath` 仅当链接目标是
  `<X>.app/Contents/Helpers/agentdeck` 时解析链接。formula 与 Cellar 的链接保持被调用时的
  路径，因为它们的目标随版本变化。
- `internal/quota/antigravity_statusline.go`：`gemini-5h`、`gemini-weekly`、`3p-5h`、
  `3p-weekly` 命名为 `Gemini` 与 `Claude and GPT`，时长 300 与 10080 分钟；其他桶名保留
  通用名称与未报告的时长。窗口键不变，已有读数不需要迁移。重置时间不晚于 Unix 纪元时
  按未报告处理，且不回退到旁边的秒数；秒数为零同样按未报告处理。
- `internal/quota/antigravity_capability.go`、`antigravity_exec.go`、
  `antigravity_refresh.go`：登记表新增一个不绑定版本的 usage 解码器。
  `agy --version` 仍读取一次并缓存，只用来判断 `usage` 子命令是否存在：早于 1.5.22 的
  `agy` 会把 `usage` 当成提问并启动会话，这一步不能省。输出须整体为
  `MAJOR.MINOR.PATCH`。`decodeAntigravityUsageJSON` 按结构准入：`status` 为 `SUCCESS`、
  命令为 `usage`、`num_turns` 为 0、桶 id 不重复、每个桶有 0 到 1 的
  `remaining_fraction`。窗口命名与窗口键复用 StatusLine 的同一函数，两个来源更新同一个
  窗口。未注入登记表的测试进程用空登记表，保证自动化测试不会执行 PATH 上的 `agy`。
  `cli-design.md` 与 `cli-manual.md` 的 “Current production profile” 一段重写。

- 签出后的恢复（Round 1 的 R1-F1）：usage 响应不带账号，原逻辑要求身份变化才结束签出
  状态，于是签出后再登录，手动读取永远返回 `signed_out`。现在处于签出状态时，返回至少
  一个可用窗口的人工读取会删除签出身份记录、清除签出失败标记，读数按未确认保存。计划
  读取仍不查询已签出的客户端。
- usage 解码的严格性（R1-F3、R1-F5）：任何对象里出现只差大小写的键即拒绝；桶按 id 排序，
  与 StatusLine 的顺序一致，两个来源交替时窗口不换位。
- `internal/usage/usage.go`、`internal/doctor/doctor.go`：`PriceDiagnostics` 把没有模型名
  的事件单独计数，不再计入未计价模型。`doctor --full` 在计数大于零时增加信息项
  `model_not_recorded`，状态 ok、无恢复命令。桌面词汇表
  `desktop/fixtures/v1/health-vocabulary.json`、`DesktopCopy.swift` 与本地化同步登记。
  用户在 2026-12-07 选定“如实标注为客户端未记录”。
- `internal/usage/models_dev.go`、`model-prices.json`：用户指定别名
  `gemini-flash-worker-agy` 对应 `gemini-flash-latest`、`gemini-pro-orchestrator-g1-pro`
  对应 `gemini-pro-latest`，内置价目版本随内容更新。用户在 2026-12-07 选定按名称对应。
- 套餐名：StatusLine 的 `plan_tier` 随帧确认的身份保存。`safePlanName` 允许词之间的单个
  空格，只用于 Antigravity 来源；其他来源的单词规则不变。与账号地址重复的名称被拒绝。
  用户在 2026-12-07 选定在 rc.4 放开。

- `packaging/homebrew/agentdeck-app.rb.tmpl`：卸载脚本先沿父进程链查找
  最近的 `brew.rb`，其命令为 `upgrade`、`reinstall` 或 `install`（命令前可带选项）时不查询
  也不注销，直接成功退出；判断不出时按原行为注销。真正的 `brew uninstall` 行为不变。

没有改动：`/quota` 与 `/credits` 形状仍未登记，早于 1.5.22 的 `agy` 不查询，Credits
不查询。usage 响应不带账号与套餐，所以主动查询不写套餐。任一输出流出现
`Authentication required.` 即判签出的既有做法没有改（R1-F4）；误判后可由下一次人工读取
恢复。`testing.Testing()` 守卫保留（R1-F8）。

## 验证

- `internal/doctor`：`TestRegistrationConflictSurvivesAnIncompleteSource` 与表驱动用例
  `conflict_survives_other_source_timeout`、`unknown_without_conflict`。
- `internal/session`：`TestFullCheckHealthSkipsTelemetrySessionsThatNameNoFile`。
- `cmd/agentdeck`：`TestBundledHelperPathResolvesOnlyLinksIntoAnAppBundle`。
- `internal/quota`：`TestAntigravityStatusLineNamesKnownBucketsAndDropsEpochResets`、
  `TestDecodeAntigravityUsageJSONAdmitsByStructure`、
  `TestShippedAntigravityRegistryNeedsNoPerVersionEntry`、
  `TestShippedAntigravityRegistryStoresAUsageReadingEndToEnd`。最后一条用替身可执行文件
  走完整刷新周期：读一次版本、执行 `usage --json`、四个窗口按名称与时长入库、第二次
  不再读版本、结构不符返回 `parse_failed`、1.5.21 只读版本不执行查询。
- `internal/quota`：`TestShippedAntigravityRegistryRecoversFromSignedOutOnAManualRead`，
  覆盖签出前有无读数两种情况：签出后窗口清空、仍签出时继续报 `signed_out`、计划读取不
  执行命令、重新登录后的人工读取写入四个未确认窗口且不留签出标记。
  `TestAntigravityStatusLinePlanNameAllowsSingleSpaces` 与被动捕获用例里的套餐断言。
- `internal/usage`：别名计价两例，`PriceDiagnostics` 对无模型名事件的单独计数。
  `internal/doctor`：`TestFullCheckReportsUsageWithoutAModelNameApartFromUnpricedModels`。
- `cmd/agentdeck`：路径解析补四个各缺一段的反例（R1-F7）。
- 夹具 `statusline-1.5.26.json` 与 `usage-1.5.26.json` 保留 `agy` 1.5.26 实测载荷的字段名
  与值类型，值全部为合成值。
- `internal/quota` 整包、`cmd/agentdeck` 与 `internal/desktop` 的 Antigravity、额度相关
  用例通过。把一个只记录调用的 `agy` 替身放在 PATH 首位并移除真实 `agy` 所在目录后重跑，
  替身被调用 0 次。
- 全量测试由 PR 的 CI 承担。

- `scripts/test-cask-migration.sh --local-only`：用替身进程表验证升级、重装（含带选项的
  五种写法）时 `pluginkit` 调用零次；真正卸载、名为 upgrade 的 cask、没有 Homebrew 祖先时
  照常注销。把判断改坏后该测试失败。

没有验证：升级时保留登记是否足以让已放置的小组件留在桌面，没有实测。升级使用的是已安装
版本保存的卸载定义，所以 rc.3 升到 rc.4 仍会注销，效果要到从 rc.4 起的下一次升级才能
看到。真实 Homebrew 下的行为由 CI 的真实 brew 测试承担。Swift 侧的词汇表与文案改动没有在本机编译或运行，由 CI 承担。新逻辑没有对真实
`agy` 运行过。规格规定自动化测试与代理不运行真实 `agy`，
实机验证在 rc.4 安装后由操作者门禁 G1 完成。

## 未解决

- **cask 升级后拉起别处的同标识副本。** Beads `ad-cask-upgrade-reopens-stray-bundle`。
  Homebrew 在重开前已经对正式安装执行 `lsregister -f`，然后用应用标识 `open -b`，
  系统仍选中了别处的副本。cask 的安装步骤在沙箱里执行，能否访问登记服务没有验证，
  本机也不能反复跑真实 brew 测试。本次只修了 doctor 的检出，没有改 cask。
- **构建留下的登记。** Beads `ad-macos-builds-leave-launchservices-registrations`。
  构建、测试、验收脚本自 2026-11-30 起在退出时注销自己的产物。本机那 55 条是此前的
  构建和手工 `xcodebuild` 留下的，已在 2026-12-07 清理。本次没有新增代码。

用户在 2026-12-07 决定 rc.4 对上面两项只依靠 doctor 检出。

## Review — Round 1

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为最初五项修复；评审期间新增的模型名、别名与套餐
改动不在本轮范围内。评审在工作树外的副本上做了 13 个变异，11 个被击杀。

- R1-F1（P1）签出状态无法被 usage 读取清除。已修复，见修复边界。
- R1-F2（P2）规格的版本准入、人工读取、重置时间与窗口命名段落仍是旧说法。已同步
  `cli-design.md` 与 `cli-manual.md`。
- R1-F3（P3）usage 解码对键名大小写不严格。已修复。
- R1-F4（P3）`Authentication required.` 出现在任意位置即判签出。既有做法，未改。
- R1-F5（P3）窗口顺序随最后写入的来源变化。已修复。
- R1-F6（P3）`registrationCheck` 有一个恒被蕴含的条件。已删除。
- R1-F7（P3）路径解析测试没有钉住每个条件。已补反例。
- R1-F8（P3）生产代码里的 `testing.Testing()`。保留。

## Review — Round 2

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为 Round 1 的处置与其后新增的模型名、别名、套餐改动。
评审判定 R1-F1 的恢复逻辑正确且安全，并在工作树外的副本上做了 25 个变异。

- R2-F1（P1）新增的两条别名计价用例失败。原因在用例：用了 Codex、Claude 的事件形状，
  缺少 Antigravity 计价路径需要的字段；产品行为正确。已改用 Antigravity 事件形状，并断言
  落到的计价模型。
- R2-F2（P3）键名大小写校验漏了 Unicode 折叠（如 U+017F）。已改为按简单折叠归一。
- R2-F3（P3）恢复分支有一个不可达条件。已删除。清除签出失败标记的语句保留，用于时钟
  回拨的情况；“没有可用窗口不恢复”的条件没有用例钉住，因为发布的解码器不会产生这种
  读数。
- R2-F4（P3）没有用例断言计数为零时不出现 `model_not_recorded`。已补。
- R2-F5（P3）套餐名逐词比对账号地址的逻辑没有用例钉住。已补短地址用例。
- R2-F6（P3）`cli-design.md` 没有递增版本与变更表。已记为 46。
- R2-F7（P3）antigravity-support 专题文档仍写旧的别名规则。已同步。
- R2-F8（P3）被拒绝的套餐名存成了缺失。已改为存成被拒绝，与其他客户端一致。

评审另指出、本次没有处理：`usage stats` 的 `unpriced_models` 仍可能列出空模型名一项；
`model-prices.json` 的别名列表与 `modelsDevAliases` 之间没有用例绑定，只有版本摘要校验。

## Review — Round 3

- Completion gate: NOT_VERIFIED

Verdict: PASS。冷上下文独立复评，范围为 Round 2 八项的处置与整份改动的再读。八项均判为
已关闭，没有 P1 或 P2。评审在工作树外的副本上做了 14 个变异，并对全部 2,906 个带大小写
折叠的字符做了与 `encoding/json` 的差分比对。七项 P3：

- R3-F1 别名表与内置价目之间没有用例绑定。已补
  `TestBundledCatalogCarriesEveryUserSpecifiedAlias`。
- R3-F2 恢复分支里清除签出失败标记的语句、以及仅限人工读取的条件没有用例钉住。前者只在
  时钟回拨时起作用，后者已被更早的门禁挡住。未处理。
- R3-F3 被拒绝的套餐名存成被拒绝这一行为没有用例。已在被动捕获用例里补断言。
- R3-F4 规格里操作者门禁一句仍说 G1 未通过会阻塞官方查询。已改为 G1 是安装后的验收检查。
- R3-F5 变更表行序与手册更新日期。已改。
- R3-F6 需要写明的行为：计划的 usage 读取每个间隔执行一次，写入的窗口不带账号证据，
  所以界面上的“已确认归属”与套餐标记会在每次 usage 读取后消失，直到下一帧带邮箱的
  StatusLine 到来。这符合规格“usage 响应单凭自身不确认身份”，但限制了套餐名修复的可见
  效果。未处理。
- R3-F7 `bundledHelperPath` 对直接调用的 helper 也返回完全解析后的路径；App 位于带符号
  链接的父目录下时，登记的字符串会与未解析的路径不同。`/Applications` 下无影响。未处理。

## Review — Round 4

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为 cask 卸载脚本在升级时保留 Widget 登记的改动。
评审对照本机 Homebrew 源码确认：升级与重装确实执行已安装版本的卸载脚本，且没有官方方式
区分；脚本的 shell 写法正确，判断不出时按原行为注销。

- R4-F1（P2）对已安装的旧版本执行 `brew install` 也是升级，脚本没有识别。已把 `install`
  加入；全新安装不会执行卸载步骤。
- R4-F2（P3）没有在最近的 `brew.rb` 处停下，位于某个升级之下的卸载会被误判。已改为只看
  最近的一个，并补两个方向的用例。
- R4-F3（P3）第一跳是脚本自身的命令行，且展开时会做文件名匹配。已改为从父进程开始，并
  关闭文件名匹配。
- R4-F4（P3）`brew reinstall` 中途失败时，App 已被移除而登记仍在。未处理：此时没有 App，
  登记指向不存在的路径，下一次安装会重新登记。
- R4-F5（P3）没有任何测试或实测证明保留登记能让已放置的小组件留在桌面。未处理，见验证
  一节的说明。

## 第四轮评审之后的改动（2026-12-08，用户决定全部修）

以下改动在第四轮评审之后做出。

- R3-F6：usage 读数的窗口沿用本代已证明的账号（`applyAntigravityProbe` 的 `windowEvidence`）。
  条件是读数不带账号、没有失效、未签出、身份为 `identified` 且基线可比较。采样与 Credits
  不使用沿用的证据。这取代了规格与需求里“不带可比较账号的读数不得借用旧证明”的规定，
  代价是账号更换尚未被观测到时，下一帧 StatusLine 之前的读数会显示在旧账号名下。受影响的
  既有用例 `TestAntigravityIntegrationScansAndRestoresMixedClients` 的断言随之反转。新增
  `TestShippedAntigravityRegistryKeepsTheProvenAccountAcrossAUsageRead`。
- `usage stats` 文本里没有模型名的未定价条目写成 `(no model)`（最初为 `(model not recorded)`）；JSON 仍是空字符串。
- R3-F2：新增 `TestShippedAntigravityRegistryClearsASignedOutFailureOfTheSameInstant`，删掉
  清除语句后该用例失败。“仅限人工读取”的条件仍没有用例，它被更早的门禁挡住。
- R3-F7：`bundledHelperPath` 只跟随符号链接本身，直接调用的 helper 保留调用时的写法。
- 窗口名 `Claude and GPT` 在界面、通知与小组件里按语言显示，中文为“Claude 与 GPT”；厂商给
  的名称不翻译。命令行输出仍是英文。Swift 改动只做了语法解析，没有在本机编译或运行。
- cask 卸载脚本关闭文件名匹配的那一行没有测试守着：把它去掉后现有用例仍通过。

## Review — Round 5

- Completion gate: NOT_VERIFIED

Verdict: PASS。冷上下文独立评审，范围为第四轮之后的全部改动（cask、usage 读数沿用账号、
文本与 helper 路径、窗口名翻译、文档）。没有 P1 或 P2，12 项 P3。评审对沿用账号的条件
做了 11 个变异，并只读核对了 Swift 改动。Swift 没有编译或运行。

已处理：

- R5-F4 不带邮箱的 StatusLine 帧仍把窗口写成未确认，与 usage 读数相反。已改为同样沿用
  本代账号。这一处没有新增用例。
- R5-F5 `ux/menubar.md` 与 `ux/cli.md` 仍写着旧规则。已改。
- R5-F6 另外两处文本仍把没有模型名的条目印成空名。`unpricedModelText` 曾加入同样的替换，后经核实该路径不会收到空名，已撤回。`usage_family_text.go` 的模型行未改，会话视图仍写 `unknown`。
- R5-F9 菜单栏放不下时的截断标签没有翻译。已改。
- R5-F12 手册段落位置与日期、规格变更表日期。已改。

随后按用户 2026-12-08 的要求（评审发现全部修完，不得只修一部分）补齐其余各项：

- R5-F1、R5-F3 沿用条件抽成 `carriesProvenAccount`，并要求基线密钥等于本机当前密钥。
  `TestAntigravityCarriesTheProvenAccountOnlyForACurrentIdentifiedIdentity` 逐项钉住。
- R5-F2 `TestAntigravityCarriedAccountStaysOutOfSamplesAndCredits` 用带邮箱的帧建立账号，
  再用不带邮箱的帧和不带账号的读数验证：窗口保持已确认，采样端点不带账号摘要，Credits
  证据为 0。这也覆盖了 R5-F4 的改动。
- R5-F7 `bundledHelperPath` 只逐级跟随链接本身，不解析父目录，两种调用方式得到同一写法。
  补了相对链接、链式链接、经符号链接父目录的用例。
- R5-F8 同一时刻的用例改为真实的连续两次读取，不再改库。
- “仅人工读取才结束签出状态”补了 `TestAntigravityPlannedReadingNeverEndsASignedOutState`，
  去掉该条件后用例失败。
- R5-F10 `TestAntigravityOwnWindowLabelIsKnownToTheDesktopTranslations` 把 Go 标签与
  `QuotaWindowName.ownLabels` 及两份翻译表绑定。
- R5-F11 cask 测试的进程表替身只认脚本的真实父进程，其他未知进程一律答“升级”；运行目录
  里放了一个名为 `upgrade` 的文件。把起点改成 `$$`、去掉 `set -f`、去掉 `instal` 三个
  变异都被发现。卸载脚本同时识别 Homebrew 的别名 `instal`。
- R5-F6 余下部分：按模型族的文本行、App 的未定价标识与小组件的未定价提示，遇到没有模型名
  的条目都写成文字；命令行里写作 `(no model)`，以便在 80 列的名称栏内放得下。会话视图里的 `unknown` 是通用的缺值写法，不专指模型名，未改。

仍未验证：Swift 改动只做了语法解析，没有在本机编译或运行。

## Review — Round 6

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为第五轮之后的两次提交。两项 P2 与 CI 在同一提交上
的两处失败一致，另有 7 项 P3。全部处理：

- R6-F1（P2）端到端用例仍按旧规则断言不带邮箱的帧为未确认。已改为已确认。归属确认后套餐
  名随之显示，这是 2026-12-07 用户决定的结果，用例的保密清单不再包含套餐名。
- R6-F2（P2）cask 测试在系统自带的 bash 3.2 下失败：子 shell 让脚本的父进程不同于记录值。
  已改为不经子 shell 运行；在 bash 3.2 与 5.3 下都通过，起点改错、去掉 `set -f`、去掉
  `instal` 三个变异在 bash 3.2 下都被发现。
- R6-F3 补了“本机密钥文件不在时不沿用”的用例。
- R6-F4 `TestAntigravityUsageReadEndpointNeverTakesTheCarriedAccount` 让 usage 读数经采样
  路径结算端点；另一用例里的条件判断改为硬性要求。
- R6-F5 改了注释，说明提交步骤已先行拒绝；补了“窗口全部不可用时不结束签出状态”。
- R6-F6 补了链接成环与悬空链接的用例。
- R6-F7 撤回走不到的分支，补了按模型族文本的用例。
- R6-F8 手册、需求与界面文档补上密钥条件、不带可比较邮箱的帧与 `instal`。
- R6-F9 补了 `UnpricedIdentifierName` 的用例。文案常量与健康词汇共用同一个键，已在清单内。

另外，契约金标 `gui-json-contract.json` 因新增的两条模型别名价格行多出一种 `price.list`
条目形状，已重新生成。此前各次提交的 CI 都被后续推送取消，这是第一次跑完。

## Review — Round 7

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为第六轮修复的一次提交。第六轮各项均确认关闭，
变异逐项被发现，没有发现为通过而削弱用例。一项 P2 与三项 P3，全部处理：

- R7-F1（P2）第六轮把文案常量加进清单，与健康词汇里的同一个键重复，清单唯一性用例会失败。
  已从清单移除并加注释。
- R7-F2 `architecture.md` 仍写着“禁止用已缓存邮箱证明新的无账号读数”。已改为沿用规则。
- R7-F3 `requirements.md` 与 `architecture.md` 仍写着套餐名须经版本样本验证。已改为现行的
  安全过滤规则。
- R7-F4 `ux/cli.md` 的沿用条件缺密钥条件。已补。

评审另指出：去掉链接跟随的跳数上限时，成环用例表现为超时而不是断言失败。

## Review — Round 8

- Completion gate: NOT_VERIFIED

Verdict: PASS。冷上下文独立评审，范围为第七轮修复的一次提交。R7-F1 至 R7-F4 均确认关闭；
文案清单 673 项无重复。没有 P1 或 P2，四项 P3 都是文档措辞，全部处理：

- R8-F1 `architecture.md` 说套餐只在归属确认时显示，实际只有额度卡受此限，登录明细行与
  `identity.plan_display` 不受限。已改。
- R8-F2 套餐名过滤规则的描述与代码不符（令牌、32 字节上限、被拒名称为 `unsafe_value`）。
  已改。
- R8-F3 沿用条件漏了“未签出、未触发失效”。已补。
- R8-F4 `ux/menubar.md`、`requirements.md`、`tasks.md` 仍有“经验证”的旧措辞。已改。

评审另指出规格与手册只说套餐名随 StatusLine 帧确认的身份保存，实际带可比较邮箱的读数也
会保存。已补。

完成门禁仍为 NOT_VERIFIED：CI 尚未在最终提交上跑完，CEv1 门禁尚未写入。

## 第八轮评审之后的改动

CI 在 5c571c52 上的桌面端检查失败，失败的是
`ProviderSwitchPopoverTests.testPendingReopenAndAcceptedReadbackKeepExactClaudeTarget`
第 78 行。该用例与本修复无关：2026-12-06 在 `main` 的 74f8e1f5 与 347111ac 上已因同一行
失败过。切换成功后读回先到达选择器，控制器再过一步才从 `succeeded` 回到 `idle`，用例在同
一瞬间读取状态。8f809cd6 改为等待 `idle`，产品代码未动。

本机用 `make test-macos-app` 跑了一次完整的 Swift 构建与测试：构建通过，该用例通过；404
个用例中另有 `SettingsWindowPaneTests.testAToolbarSwitchAnimatesTheHeightInTheActiveWindow`
失败，窗口高度 650 对 648。该用例在 CI 的同一次运行中通过，本分支未改动 Settings，按本机
显示环境差异记录，未作修改。

## 合并后回放发现的问题（2026-12-08）

PR #122 合并为 782fbcbd 后，按发版顺序在真实状态的副本上做了回放：只读沙箱、APFS 克隆
的 Core 与会话库、连续三次扫描。扫描本身无告警，但暴露出两个问题，用户决定都放进 rc.4。

### 1. 未记录模型的行名字仍是空白

`usage stats` 的模型排行、缓存行、紧凑版未定价行、模型活动标题和交互查看器都直接打印模
型名，空名字的行显示为空白。此前的修复只覆盖了模型覆盖率行和宽版未定价列表，而真实数
据走的是紧凑版。df01bca5 让这些位置都使用同一个说明文字。

### 2. Antigravity 旧会话没有模型名，最早的连 Token 数都没有

测量结果（副本，10,118 个 Antigravity 事件）：

- 8,512 个事件没有模型名，时间在 2026-06-16 至 2026-11-14，占 Antigravity 全部 Token
  的 74.7%，全部无法计价。
- 其中 3,778 个（6、7、9 月）在日志里连 Token 数都没有，库里记为 0。

原因在客户端：2026 年 11 月中旬之前的版本写 `transcript.jsonl` 时不带 `model`，更早的不
带 Token 字段。信息并未丢失，客户端在 `conversations/<id>.db` 的 `gen_metadata` 里为每次
响应存了一条生成记录，含内部代号、网关名、显示名和三项 Token 数；其
`last_step_index + 1` 就是日志里该响应的 `step_index`。逐条核对：4,568 个带数值的事件
三项数值与生成记录全部相等，没有一条不符；3,778 个无数值的事件中 3,612 个有对应的生成
记录，合计约 4.65 亿 Token。

用户的两个决定：修复放进 rc.4；无数值事件的 Token 一并补回。

5eb90d07 引入的补全机制，经第十轮评审修复后按以下规则工作。

- 带齐数值的响应先核对该步的三项数值，再核对整份日志的同一步明示名字。只在日志完全
  省略数值字段时补数，并核对游标前、重复步骤及实际恢复记录的备用日志。无对应生成记录
  的带数响应不阻止补全，部分、无效、溢出、有争议或不一致的数值阻止补数。
- 按需复制会话主库和现存的 WAL、共享内存侧车，前后校验三个文件和回滚日志的身份与缺失
  状态。存在回滚日志或快照发生变化则跳过补全，保留检查点到失败快照变化再重放。
- 名字以内部代号为准。同一个代号在数据里出现过多个网关名（`MODEL_PLACEHOLDER_M318` 有
  `gemini-3.8-flash-n` 和 `gemini-3.8-flash`），角色类代号还有多个显示名，只有代号稳定。
  已知代号查表，未知代号用显示名转成日志里的写法，再不行用网关名。
- 日志已知代号按同一张表读成名字，未知代号保留到有通过核对的生成记录提供名字为止。
- 明示名字与生成记录冲突时跳过补全。获准跨根副本按步汇总，冲突时跳过补全并报告，
  副本变化时两端重放。重放保留已有名字、数值及与调用绑定的兼容计价选择，补名时同时
  更新该调用已存的无名工具，已知内部代号解析后参与冲突比较。
- 计价接受 `-thinking` 后缀；`gemini-3.1-pro` 作为 `gemini-3.1-pro-preview` 的别名，因为
  价目表里这个型号只以带后缀的名字发布。

这推翻了专题架构里“二进制 `conversations/<uuid>.db` 排除”的旧决定，文档已随之改写。

第九轮修复前的副本结果（升级后首次扫描 257 秒）：事件数不变，仍为 10,118；没有模型名的事件降到
168 个、24.4 万 Token，它们的会话库里没有对应的生成记录；Antigravity 的 Token 从 6.70 亿
升到 11.34 亿，可计价金额从约 71.54 美元升到约 385.38 美元；工具调用里没有模型名的从
8,174 条降到 33 条。Codex 与 Claude 的数量只随回放期间仍在写入的会话增长。两个库的
`quick_check` 均为 ok。

仍未解决、未在本次处理：

- `gpt-oss-120b-medium`（92 个事件、467 万 Token）在价目表里没有价格，保持未定价。
- 168 个事件确实找不回模型名，显示为 `(no model)`。
- 持续写入或有回滚日志的会话库可能暂时无法取得可验证的快照，后续普通扫描在失败快照变化时重试。

## Review — Round 9

- Completion gate: NOT_VERIFIED

Verdict: FAIL。独立评审提出 R9-F1 至 R9-F11，路径准入测试补充 R9-F12，以下记录本轮修复并等待独立复评。

- R9-F1 核对失败曾被当成一致，现仅在明确核对成功后补数，成功核对的零条带数响应仍符合条件。
- R9-F2 原核对漏掉重复步骤和备用日志，现逐条核对选定日志及用于恢复破损行的备用日志。
- R9-F3 异名生成记录曾可提供 Token，现拒绝异名补全并将存量已知代号解析为名字后比较重放冲突。
- R9-F4 逐文件校验曾允许不同代际或未提交页混入，现比较主库及三个侧车复制前后的完整身份并拒绝现存回滚日志。
- R9-F5 错误线型或损坏的嵌套消息曾可能变成零值，现整条拒绝并保留合法省略字段的默认零值。
- R9-F6 单项上限曾遗漏总和溢出，现校验三项 Token 数之和可用 `int64` 表示。
- R9-F7 暂时读库失败曾留下可复用的游标，现使用用量检查点和会话解析上下文的不匹配键让下次重读日志。
- R9-F8 跨根比较曾遗漏补全证据，现遇到副本明示的异名时阻止该步补全并报告冲突。
- R9-F9 生成查询曾接受视图和计算列，现只读普通表中实际保存的 `data` BLOB 列。
- R9-F10 只补模型也曾重读日志，现首次需要补缺失数值时才流式核对，核对不保留正文或工具载荷。
- R9-F11 规格与要求仍排除会话库且未知代号规则有误，现同步四份文档中的来源、代号、核对、快照、重试与冲突行为。
- R9-F12 路径检查曾先后剥除多个侧车后缀，现只接纳 `<id>.db`、`<id>.db-wal`、`<id>.db-shm` 和 `<id>.db-journal`。

## Review — Round 10

- Completion gate: NOT_VERIFIED

Verdict: FAIL。独立复评提出 R10-F1 至 R10-F13，以下登记对应修复，等待对修复状态的独立复评。

- R10-F1 同一步早到的推断名字曾压过明确名字，现补全前检查选定日志及实际用于恢复的备用日志中该步的全部明示名字。
- R10-F2 有争议的生成记录曾等同于缺失且溢出数值曾算作一致，现单独保留争议状态并在核对时拒绝不可用数值。
- R10-F3 解析失败曾使已存在的 Token 字段看似缺失，现单独记录字段是否存在且只为全部省略的响应补数。
- R10-F4 跨根比较曾只取主日志首次出现的事实，现用同一步全部主日志证据比较并保留冲突。
- R10-F5 重放曾丢弃存量调用的计价选择，现保留已绑定到同一调用的兼容计价证据。
- R10-F6 只修改冲突副本曾无法触发会话模型补全，现将获准副本代次写入两个域共用的游标键。
- R10-F7 持续回滚日志曾导致每轮全量重放并丢失会话模型，现按失败快照保留检查点与已证明前缀的模型。
- R10-F8 空恢复曾让备用日志阻止补全，现只有实际供应恢复记录的备用日志参与全量核对。
- R10-F9 本地对象曾可遮蔽 SQLite 表清单，现通过 `main.sqlite_schema` 与 `PRAGMA main.table_xinfo` 检查普通表和实际存储列。
- R10-F10 合法但互相矛盾的 protobuf 重复事实曾被接受，现拒绝相异的重复正文、用量、步骤号和模型代号。
- R10-F11 稀疏重放曾遗漏已存工具的模型，现仅为已接受请求的关联工具补名。
- R10-F12 重复步骤曾导致跨根比较反复遍历同一步骤，现每步只保存一份有界证据并作固定次数的字段比较。
- R10-F13 两处计价说明漏列推理后缀，现规格与专题架构均列出 `-thinking`。

第九轮发现处置（第十轮独立复评的原判定）

| 条目 | 状态 | 依据 |
| --- | --- | --- |
| R9-F1 | CLOSED | 补数需要核对成功，已覆盖无带数响应的有效情形。 |
| R9-F2 | OPEN | 争议、溢出与空恢复仍可影响整日志核对，见 R10-F2、R10-F3 与 R10-F8。 |
| R9-F3 | CLOSED | 单次异名冲突阻止补数且已知代号在重放中按名字比较。 |
| R9-F4 | CLOSED | 主库与侧车以同一观察集校验，回滚日志和快照变化均阻止读库。 |
| R9-F5 | CLOSED | 畸形线型及嵌套内容有拒绝测试，合法但互斥的重复内容另见 R10-F10。 |
| R9-F6 | CLOSED | 生成记录接受恰好达到 `MaxInt64` 的总和并拒绝溢出。 |
| R9-F7 | OPEN | 回滚日志不变仍会重复重放，见 R10-F7。 |
| R9-F8 | OPEN | 首次出现以后才建立的事实与仅修改副本均缺少保护，见 R10-F4、R10-F6 与 R10-F12。 |
| R9-F9 | OPEN | 原测试只验证常规元数据查询，未覆盖名称遮蔽，见 R10-F9。 |
| R9-F10 | CLOSED | 已知响应无需读库，旧测试仍覆盖模型与数值核对的惰性入口。 |
| R9-F11 | OPEN | 两处计价说明仍漏列 `-thinking`，见 R10-F13。 |
| R9-F12 | CLOSED | 路径测试已覆盖组合侧车后缀及链接拒绝。 |

## Review — Round 11

- Completion gate: NOT_VERIFIED

Verdict: FAIL。独立复评检查了 `origin/main..2a5e98b1` 的 Antigravity 补全实现与测试断言，未运行测试、构建、二进制或读取原生客户端。本轮按用户指定范围登记修复，等待独立复评。

- R11-F1 已入库的推断模型会压过后来明示的异名，需同一步同一时刻先被数据库补名再被相异日志改名，正常客户端记录不改写既成响应的模型身份（用户 2026-12-08 决定：伪造或损坏数据才有的场景，现实中不存在，不修）。
- R11-F2 无对应生成的步骤可能把争议 Token 数或副本的无效 Token 字段带过核对，需日志为同一步记录互斥数值或写入损坏的计数字段（用户 2026-12-08 决定：伪造或损坏数据才有的场景，现实中不存在，不修）。
- R11-F3 续读可能给从备用日志恢复的明示模型填入另一模型的数值，需已读主日志先出现倒序步骤且破损行与备用内容再度矛盾，正常客户端按步骤顺序写入（用户 2026-12-08 决定：伪造或损坏数据才有的场景，现实中不存在，不修）。
- R11-F4 已参与恢复的同目录备用日志曾漏出游标键，现将其文件观测写入用量和会话共用的键，单独修改会触发一次重读。
- R11-F5 会话库缺失时重放曾丢失已证实前缀的模型，现于恢复证据保持一致、扫描未报告冲突且后续记录未提供模型时保留该模型，与用量一致。
- R11-F6 同一次扫描中先出现无名工具、后出现仅含模型的同一步同时刻记录时，现首次写入工具即可采用已接受的请求模型。
- R11-F7 创建或写入私有副本的主机故障曾压掉后续尝试，现同一数据库观测在下一轮额外重试一次，持续存在的回滚日志仍只在快照改变时重读。
- R11-F8 矛盾的跨根副本可令用量反复重读，需独立副本持续提供互斥的同一步事实，单次原生写入及一致副本不会触发（用户 2026-12-08 决定：伪造或损坏数据才有的场景，现实中不存在，不修）。
- R11-F9 超过 256 MiB 的选定日志继续拒绝补全，存在获准跨根副本时现通过冲突信号标记无法核对一致性。
- R11-F10 重试指纹可能经符号链接祖先读取外部文件元数据，需手工链接或损坏的原生目录层级，正常客户端创建普通会话目录（用户 2026-12-08 决定：伪造或损坏数据才有的场景，现实中不存在，不修）。

先前发现处置（第十一轮独立复评的原判定）

| 条目 | 状态 | 依据 |
| --- | --- | --- |
| R10-F1 | OPEN | 既有测试未在异名追加前入库推断结果，见 R11-F1。 |
| R10-F2 | CLOSED | 已区分缺失与争议生成，验证两处溢出边界。 |
| R10-F3 | CLOSED | 字段存在与数值解析分开，覆盖空值、类型错误、超范围和溢出。 |
| R10-F4 | OPEN | 已比较主日志后续出现的事实，超长主日志仍跳过比较，见 R11-F9。 |
| R10-F5 | CLOSED | 同来源、关联及时刻的重放保留 API key 通道和请求档位。 |
| R10-F6 | CLOSED | 仅改跨根副本可触发两域重读，同目录备用另见 R11-F4。 |
| R10-F7 | CLOSED | 不变的回滚日志可复用检查点并保留前缀模型，其他失败情形见 R11-F5、R11-F7。 |
| R10-F8 | CLOSED | 未供应恢复记录的备用日志不会否决补全，续读实际使用的备用日志另见 R11-F3。 |
| R10-F9 | CLOSED | 定向查询主库元数据，覆盖同名普通表和伪造表清单的视图。 |
| R10-F10 | CLOSED | 相同的重复 protobuf 事实可用，四类矛盾重复均被拒绝。 |
| R10-F11 | OPEN | 已存工具可补名且相邻步骤不受影响，同次扫描首次插入另见 R11-F6。 |
| R10-F12 | CLOSED | 每个不同步骤仅保留一份固定字段摘要，测试约束重复观测分配。 |
| R10-F13 | CLOSED | 文档列出 `-thinking`，计价测试覆盖 Claude 后缀和 Gemini 别名。 |
| R9-F2 | OPEN | 反复计数、前缀与恢复已有覆盖，部分矛盾或实际恢复证据仍可漏核，见 R11-F2、R11-F3。 |
| R9-F7 | OPEN | 原生回滚日志移除可重试，主机临时空间恢复未获覆盖，见 R11-F7。 |
| R9-F8 | OPEN | 可用字段冲突已有覆盖，副本无效和超长主日志另见 R11-F2、R11-F9。 |
| R9-F9 | CLOSED | 普通表和实际存储列校验覆盖视图、生成列及查询遮蔽。 |
| R9-F11 | CLOSED | 会话库、模型代号与推理档位后缀已写入指定文档，前缀承诺另见 R11-F5。 |

独立复评未验证真实客户端模型代号覆盖、大型目录实际扫描耗时或峰值内存、macOS 并发 SQLite 行为及 Desktop 缓存端到端刷新。

## Review — Round 12

- Reviewer: Codex gpt-6.2-astra，冷会话，只读，范围 `origin/main..e4f72e48`
- Completion gate: NOT_VERIFIED

Verdict: FAIL

评审范围按用户 2026-12-08 的决定限定为未经改动的真实客户端在正常使用中写出的数据。
R11-F4、F5、F6、F7、F9 均判为已关闭。新发现三项：

- R12-F1（P1）会话库超过 256 MiB 且另一个根下出现相同日志副本时，会话域重读会丢掉已补全
  的模型名，用量域保留。
- R12-F2（P2）日志超过 256 MiB 且存在跨根副本时，用量域每次扫描都整份重读。
- R12-F3（P3）手册把没有通道证据的 Antigravity 调用写成 `unknown`，实现与主规格是
  `personal_subscription`；这句话早于本分支。

## 第十二轮评审之后的处理

- R12-F3 已改：手册与主规格、实现一致。
- R12-F1、R12-F2 不修。两者都要求单个文件超过 256 MiB 并同时存在跨根副本。在用户的真实
  目录里量过：115 个会话库中最大的 44.8 MB，日志最大 41.8 MB，都不到上限的五分之一。按用
  户 2026-12-08 的决定，现实中不存在的场景不修，也不延后记账。
- 本轮之后只改了手册的一句话，没有再派复评。

## 退役

2026-12-09 按用户决定退役。修复经 PR #122 与 PR #123 合入 `main`，随 `v0.9.0-rc.4`
与 `v0.9.0` 正式版发布，发布提交为 `72bf95eaf228271392bf61d181b409753831aeee`。

退役时的评审状态如实保留，没有补做复评：

- 最后一轮评审是第十二轮，结论 FAIL。之后只改了手册的一句话（R12-F3），没有再派复评。
- R12-F1、R12-F2 未修。按用户 2026-12-08 的决定，只在单个文件超过 256 MiB 且存在跨根
  副本时出现，用户真实目录中最大的会话库与日志都不到上限的五分之一，不修也不延后记账。
- 第十一轮处置表中标为 OPEN 的 R10-F1、R10-F4、R10-F11、R9-F2、R9-F7、R9-F8 都指向
  R11 的条目。其中 R11-F4、F5、F6、F7、F9 在第十二轮判为关闭；R11-F1、F2、F3、F8、F10
  按用户 2026-12-08 的决定不修，理由是只在伪造或损坏的数据下出现。表中状态未逐项改写。
- 完成门禁仍为 NOT_VERIFIED，CEv1 `fix:rc3-field-defects` 没有写入通过证据。
- 用户 2026-12-09 报告全部人工验收在已安装的发布版本上通过。
