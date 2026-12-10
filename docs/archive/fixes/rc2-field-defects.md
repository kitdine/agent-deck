---
status: historical
created: 2026-12-07
retired: 2026-12-09
---

# 缺陷：v0.9.0-rc.2 实机暴露的七处缺陷

本记录承载 v0.9.0-rc.2 发布后定位的七处缺陷，随同一个 PR 交付。用户在 2026-12-07
指示把它们一起修复后发布 rc.3，因此共用一份记录。

## 现象

### 批量导入期间其他命令等待十几秒并失败

rc.2 发布说明把它列为已知限制。在真实规模状态库的隔离克隆上复现：核心库 5.6G，
会话库 5.8G，约 7,100 个来源，后台执行 `usage rebuild`，并发执行 4 个
`provider list`。一轮中 4 个命令各耗时 19 至 25 秒，其中 2 个以 `state_busy` 失败。
顺序执行同一命令 8 次全部在 0.4 秒内成功。

### 没有 Antigravity 额度

用户在已安装的 rc.2 上开启了额度读取、选中了 Antigravity、开启了 StatusLine 捕获，
界面始终没有读数。`quota_envelopes_v2` 的 Antigravity 行 `capture_gate=open`，
`observed_at`、`failure`、`failure_observed_at` 全空。

### Antigravity 用量显示为未归因

Antigravity 用量没有供应商，质量为未归因，账单通道恒为 `unknown`。
`usage summary monthly --format json` 的 `attribution_reasons` 还出现空串键，实测 353 条。

### Antigravity 会话没有正文

实机 89 份 Antigravity 日志的 10,628 条对话记录在会话库里没有任何文档，
会话搜索搜不到 Antigravity 的内容，用户消息的分类也没有文字可用。

### 残片行带走的步骤没有补回

rc.2 的残片行修复只丢弃残片行。它原本承载的步骤即使仍在同目录的
`transcript_full.jsonl` 里，也不会被读取。Beads
`ad-antigravity-torn-step-recover-from-full-log`。

### doctor 报告 8 个重复的扩展 ID

`agentdeck doctor` 显示 `extensions: warning (extension_duplicate_id; count=8)`，
8 个全部是 Antigravity 的条目：7 个插件和 1 个 MCP 服务器。

### Claude 额度小组件在两份数据间交替

用户在 2026-12-07 报告额度小组件的 Claude 一栏交替显示两份内容：一份标「5 天前更新」，
Fable 7 天窗 3%，账号未确认，没有套餐；另一份标「18 分钟前更新」，Fable 7 天窗 33%，
Max 5x，账号已识别。实测小组件快照文件里 Fable 窗在一分钟内 3、33、3 变化。
核心库 `quota_envelopes_v2` 与 `quota_identities` 的 Claude 行停在刷新周期 16102，
即 2026-12-01 09:24 本地时间，而 `quota_cycle` 已到 30732，Codex 行每轮更新。
Beads `ad-bug-claude-quota-widget-alternates`。

## 根因

### 批量导入期间其他命令等待十几秒并失败

持锁开库用 `cp -c` 克隆核心库主文件后读取 schema 版本。带计时的调试构建显示：
另一个进程向主文件写检查点时，克隆调用阻塞 18 至 25 秒，持锁进程在这段时间里一直
占着状态锁；等锁的进程 5 秒后超时，随后对主文件的 `stat` 同样被阻塞到克隆结束。
只有 `usage rebuild` 在运行、没有其他短命令时，连续克隆 256 次也出现两次 19 秒的阻塞，
说明阻塞来自克隆与检查点重叠，与短命令自身关闭时的检查点无关。

源文件变化判定是第二个原因：三次尝试之间只隔 20 至 40 毫秒，
更早打开的句柄持续向日志提交时，三次都可能判定为已变化。

### 没有 Antigravity 额度

`AntigravityCaptureManaged`、预览和变更计划都用字节相等比较原生 `statusLine` 值与
安装记录。Antigravity 启动时用缩进格式重写 `settings.json`，键、值、顺序不变，
只有空白不同。比较失败后捕获返回 `WriteDropped`，调用方丢弃该结果，不留任何诊断。
同一比较也让关闭和重新开启得到 `config_changed`，用户无法在界面自愈。

### Antigravity 用量显示为未归因

`priceForEvent` 与 `evaluateCatalog` 对 Antigravity 事件固定使用
`unattributedPricingRoute()`，该结构也不带 `reason`。账单通道只取逐次调用的原生证据，
而读取端从不写入这类证据，实机 9,929 条事件带通道的为 0 条。
antigravity-support 的设计把「不做 Antigravity 的 API key 切换」写成了
「没有 provider、缺证据即 `unknown`」。用户在 2026-12-07 更正：预设的 `official`
代表订阅，Antigravity 与 Codex、Claude 对齐，历史数据同样按订阅确定归因。

### Antigravity 会话没有正文

`antigravityRecord` 只读记录的 `text` 字段。实机日志的可见文本全部在 `content` 字段，
没有一条带 `text`；用户输入的 `content` 以 `<USER_REQUEST>` 元素包住正文，
后面跟着 Antigravity 追加的元数据。测试夹具全部按 `text` 手写，与真实格式不一致。

### 残片行带走的步骤没有补回

主日志被选中时读取端不看备用日志。

### doctor 报告 8 个重复的扩展 ID

`scanLayer` 先读配置文件，再读 `plugins/` 与 `skills/` 目录，同一 ID 两次进入观察列表。
`inventory` 对同一 ID 的第二次观察一律标记 `duplicate_id`。实机的 7 个插件各有一条
`config.json` 的启用登记和一个安装目录；`claude-mem` 以相同内容出现在两个用户层
`mcp_config.json`。既有夹具里配置登记与目录的 ID 互不相同，没有覆盖这种情形。

### Claude 额度小组件在两份数据间交替

两份内容来自两条构建路径：`BuildSubscription` 只用库内记录，
`BuildQuotaCommandSubscription` 在库内记录上叠加 `~/.claude.json` 的本地缓存。
库内记录是新的时两者一致，交替来自库内记录停更。

停更的原因是投递守卫的绑定。守卫把锁文件的设备号与 inode 写进状态根目录的扩展属性，
对账时与锁文件当前的 `st_dev`、`st_ino` 比较。macOS 上同一个卷的设备号在重启后可能不同：
本机来源标识里出现过 16777222、16777223、16777225 三个值。实机属性里的设备号是
`0x01000007`，锁文件当前是 `0x01000006`，inode 相同。2026-12-01 09:33 重启后
`reconcileQuotaDelivery` 每轮返回 `ErrQuotaDeliveryUnavailable`，Claude 的身份与本地缓存
一次都没有提交；该错误不进入任何用户可见的诊断。Codex 不经过这个守卫。
带跟踪输出的构建在隔离副本上确认了失败出口是 `prepare` 的绑定比较。

`internal/usagehook` 的 Antigravity 登记记录同样保存 `设备号:inode` 形式的状态根标识，
下次设备号变化后会让捕获失效，属同一类问题。

## 修复边界

- Lane A；Beads `ad-bug-write-open-fails-during-active-scan`、
  `ad-bug-antigravity-statusline-fingerprint-bytes`、
  `ad-bug-antigravity-attribution-reason-empty`、
  `ad-bug-antigravity-extension-duplicate-false-positive`；CEv1 Task
  `fix:rc2-field-defects`，无 containing Topic gate。
- 分支 `fix/rc3-followups`，创建基线为 `main`
  `3f5530da178557eeaa29b5d0dc737b2efd21a294`，工作区 `.worktrees/rc3-followups`。
- `internal/store/schema_probe.go`、`internal/store/store.go`：WAL 模式且没有带内容的
  回滚日志时，持锁探测在状态根下的私有目录里硬链接主文件、流式复制日志文件，
  由系统自带的 `/usr/bin/sqlite3` 在子进程中以只读、`unix-none` VFS、
  `locking_mode=EXCLUSIVE` 读取版本。子进程不取文件锁，日志索引在堆内存，
  不创建 `-shm`。读取后再次核对主文件的身份、大小和修改时间，变化则丢弃结果重试。
  日志文件要求仍是同一个文件，并且复制后源日志的 32 字节文件头与副本的文件头一致。
  文件头不变说明副本里的帧属于同一代、只追加；主文件未变时，这样的副本无论截到哪里，
  SQLite 只读取其中有效的帧，得到的是某个已提交状态。硬链接路径只在 darwin 启用。
  重试改为 8 次，间隔从 20 毫秒倍增到 320 毫秒，合计约一秒，之后仍然 fail closed。
  系统 shell 不存在、硬链接失败、或输出不是恰好 `exclusive` 与版本号两行时，
  由原有的私有副本路径决定结果。
- 读取放在子进程的原因：同一进程里 SQLite 按 inode 找到核心库已有的连接，
  会把它们的日志索引用在日志副本上，实测得到 `disk I/O error (522)`；
  改用不加锁的 VFS 在本进程读取，关闭描述符时会释放本进程其他连接在主文件上的
  POSIX 锁。
- `internal/usagehook/antigravity_statusline.go`：`sameStatusLine` 先比较字节，
  不等时比较解析后的内容，替换七处字节比较。写入后的即时读回校验仍按字节。
- `internal/usage`：Antigravity 事件一律归到内置 `official`，质量 `exact`，
  原因 `effective_route`，账单通道默认 `personal_subscription`；
  只有绑定到该次调用的原生证据证明 API key 时为 `api_key`。不写 provider 行。
  `projectedEventAlgorithmVersion` 升到 8，升级前缓存的当日分区不再带旧归因。
- `internal/ingest/antigravity.go`：`text` 为空时读 `content`；用户输入只取
  `USER_REQUEST` 元素的正文，不取其后的元数据。游标键加入读取版本，
  升级后每个 Antigravity 来源在会话与用量两侧各重读一次。
- 同一文件：主日志里的残片行按步骤号补回。残片行前后两条带步骤号的记录之间缺的步骤数
  恰好等于残片行数时，从 `transcript_full.jsonl` 读取这些步骤里
  仍然存在的 `USER_INPUT` 与 `PLANNER_RESPONSE`，补回的行不计入 `malformed`。
  数量对不上、残片行在日志末尾、步骤已读过、备用日志缺失、不可读、读取期间变化或超过
  256 MiB 时不补。增量读取时前一个步骤号从已提交的前缀里取。
- `internal/extension/antigravity.go`：观察记录带上所在层、是否为安装目录、
  配置条目的规范化内容。同一层内，安装目录不与配置条目冲突，内容相同的条目不冲突；
  两个用户层 MCP 文件算同一层。同层内容不同的条目、不同项目层的同一 ID 仍标记
  `duplicate_id`。
- `internal/usagehook` 的 `sameStatusLine` 与 `internal/extension` 的规范化比较
  用 `UseNumber` 解码，数字按文本比较。
- `internal/quota/quota_delivery_file.go`：读取绑定时用状态根目录当前的设备号替换记录里的
  设备号，绑定只按 inode 识别。属性所在的目录就是锁文件所在的目录，两者必然同卷。
  inode 不同仍然 fail closed。
- `internal/usagehook/antigravity_statusline.go`：状态根标识按 inode 比较。
- `apps/macos/AgentDeckApp/QuotaAlertNotifier.swift`：额度提醒核对同一个绑定，同样只按 inode。
  Go 侧不重写已有属性，所以两侧必须用同一规则。
- `internal/platform/source_device.go` 与 `internal/ingest/ingest.go`：来源标识
  `设备号:inode` 里的设备号改用状态根上记录的值。用户在 2026-12-07 决定并入本次修复并保持
  兼容。状态根首次以可写方式准备时，把所在卷当时的设备号写入扩展属性
  `user.agentdeck.source-device`，之后不改写；该卷报告其他设备号时，标识仍按记录值生成，
  库里已有的明文标识与由它派生的哈希全部保持相等。此时报告记录值的其他卷改用状态根卷的
  当前值，两个卷不会共用一个号。只读命令使用已有记录，不创建。
  设备号变化时的实际后果比重新导入更重：明文 jsonl 的用量来源被判为已改写并先删后建，
  会话侧整文件重解析，Antigravity 两侧游标清零，会话来源令牌全部失配。
  Beads `ad-bug-source-identity-includes-device-number`。
- `internal/doctor` 与 `internal/quota`：新增 `claude_quota_delivery`、
  `antigravity_quota_delivery` 检查。守卫已建立而锁文件或绑定不再匹配时报告
  `quota_delivery_unavailable` 与手动刷新命令。用户在 2026-12-07 要求补上提示与恢复途径。
- `internal/quota/refresh_schedule.go`：用户发起的刷新遇到不可用的守卫时，删除该客户端的
  锁文件、暂存文件、代次文件与绑定后重新建立，代次取库内已提交的值。定时刷新仍然拒绝。
- `internal/doctor`：新增 `antigravity_capture` 检查。额度读取、Antigravity 客户端与其
  StatusLine 同意都开启，而 Antigravity 设置里已没有为本状态根登记的命令时，报告
  `antigravity_capture_inactive` 与重新开启的命令。
- `internal/desktop`：`derivedSnapshotCacheAlgorithmVersion` 升到 3；serving 文档外层新增
  只由 Go 校验的 `content_version`，值为 2。升级前缓存的归因不再被读取。头部的
  `projection_version` 由桌面 App 校验，保持为 1。
- `apps/macos/AgentDeckApp`：健康面板为 `antigravity_capture` 与
  `antigravity_capture_inactive` 增加中英文文案。
- `docs/specs/cli-design.md` 版本 45 记录上述行为。

## 验证

- 定向测试：`internal/store` 的 `SchemaProbe|LockedOpen|SchemaAhead`、
  `internal/usagehook` 的 `Antigravity`、`internal/usage` 与 `cmd/agentdeck` 的
  `Antigravity|Attribution|Summary|Presentation|Unattributed`、`internal/extension`
  与 `internal/doctor` 全包，均通过。
- 变异：把 `sameStatusLine` 的内容比较改为恒假，
  `TestAntigravityStatusLineSurvivesANativeRewrite` 失败。
- 真实规模复验，隔离克隆加内核只读沙箱，后台 `usage rebuild`：
  - 原型，子进程读取 1,024 次：最慢 0.29 秒，975 次读到版本 40，
    49 次因主文件变化被丢弃，没有读到其他值，私有目录里没有出现 `-shm`，
    主文件链接数回到 1。
  - 修复后的构建，15 轮每轮并发 4 个 `provider list`：60 次全部成功，
    最慢 2.3 秒，平均 0.66 秒，状态根没有探测目录残留。

- 第一轮评审后补充：五处守卫的变异全部被击杀，各有 `--- FAIL` 且无编译失败：
  去掉日志代际核对、去掉日志换文件核对、去掉链接条件里的回滚日志判断、
  去掉读取后的回滚日志复核、把输出解析放宽为至少两行。
- 归因与正文，真实状态的隔离副本：月度汇总的未归因事件从 353 降到 0，
  `attribution_reasons` 不再有空串键；一次扫描后 Antigravity 会话文档从 0 条变为
  1,633 条回复与 698 条提问，事件数保持 9,929。`doctor` 不再报告扩展 ID 重复。
- 残片补回在本机的实际收益为 0：全部日志共 3 条残片行，一条前后步骤连续没有缺失，
  一条缺的是不采集的 `GENERIC` 步骤，一条缺的两步已不在滚动的备用日志里。

## 未解决

- 修复后的 StatusLine 捕获在实机上是否产生读数尚未验证：不能对真实账号运行
  额度命令，需在 rc.3 安装后观察。若仍无窗口而 `failure` 变为 `not_reported` 或
  `parse_failed`，说明 agy 1.5.25 的载荷形状与解析器不符，属另一个缺陷。
- 被丢弃的捕获仍然不留诊断。
- 非 darwin 平台和没有系统 SQLite shell 的环境继续复制主文件，没有改善。
- 持锁探测不再因为日志在复制后增长而重试。已打开的句柄在探测之后提交更高的
  schema 版本，无论修复前后都不会被这次探测发现。
- 证明 API key 的原生证据仍未接入读取端，实际使用 API key 的 Antigravity 调用会被记为订阅。
  AgentDeck 不提供 Antigravity 的 API key 切换。
- 实机 9,929 条 Antigravity 事件中 8,512 条没有模型名，无法计价。
  已确认是 2026-11 之前的 Antigravity 日志本身不带 `model` 字段，不是解析遗漏。
- 残片补回是尽力而为。备用日志是滚动窗口：会话侧之后对该日志做全量重读时，
  已滚出窗口的补回文档不再出现；用量侧不删除事件，已入库的事件保留，两侧可能不一致。
  续读只统计本次读取范围内的残片行，补回的步骤可能少于全量读取。
  主日志之后以不同的时间、模型或 token 重写一个已补回的步骤时，按既有规则判为证据冲突。
- Claude 不在 `official` 供应商时手动刷新不刷新 Claude，它的守卫不会被重建；
  `claude_quota_delivery` 的警告与恢复命令会显示到切回 `official` 并手动刷新为止。
  此时本来就不读取 Claude 的额度，没有数据后果。
- 首次建立守卫的过程中 `doctor` 有极窄的瞬态误报窗口。
- 来源标识的设备号记录只覆盖状态根所在的卷。来源在其他卷上时，该卷设备号变化后仍会
  被当作新文件。升级前最后一次扫描与升级之间若恰好发生设备号变化的重启，仍会重新导入一次。
  状态根连同属性被复制到另一个卷而来源留在原卷，或来源卷恰好报告记录值而状态根卷报告
  其他值时，来源重新导入一次。变号之后新旧版本交替扫描同一状态根，会各自触发重新导入。
- `internal/store/serving_generation.go` 的状态标识与 Antigravity 能力缓存也含设备号。
  设备号变化后各自丢弃重建一次，没有数据后果，未改。

## Review — Round 1

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为当时的四项修复。

- R1-F1 [major] 日志副本跨越 WAL 重启时探测可读到偏低的版本并放行。已核实：
  原实现只核对日志是同一文件。已修复为核对日志文件头，回归用例
  `TestLinkedSchemaProbeRetriesWhenTheLogRestarts` 用真实的日志重启触发，
  并断言主文件的大小与修改时间未变。
- R1-F2 [minor] 四处守卫没有测试能击杀。已补用例，变异结果见验证一节。
- R1-F3 [minor] 记录称其他平台继续复制主文件，代码未限定平台。已给链接路径加 darwin 限定。
- R1-F4 [minor] 已缓存的当日投影分区在升级后仍带旧归因。已升 `projectedEventAlgorithmVersion`。
- R1-F5 [minor] 两处内容比较经 float64。已改用 `UseNumber`。


## Review — Round 2

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为 Round 1 的修复与其后新增的归因、正文、残片补回。
R1-F1 至 R1-F5 均判为已关闭。

- R2-F1 [major] 补回的会话文档在之后的全量重放中被删除，会话侧与用量侧分叉。已核实。
  处置：定为尽力而为并写入契约与本记录的未解决项，不持久化补回内容。
- R2-F2 [minor] 末尾补回没有数量校验，两份日志不一致时来源永久冲突。已去掉末尾补回。
- R2-F3 [minor] 续读与全量读取的补回结果可能不同。写入契约与未解决项。
- R2-F4 [minor] 用户输入不以请求元素开头时整段进入可见文本。元素出现在其他位置时改为返回空。
- R2-F5 [minor] 桌面两层缓存的键不含归因算法。已升两处版本。
- R2-F6 [minor] `sameStatusLine` 的解码依赖未规定的求值顺序。已拆成两条语句。
- R2-F7 [minor] 文档与代码的出入。已改契约的平台限定与 Widget 的 provider 行描述、
  本记录的输出行数。同一偏移的补回步骤一并被剔除一项未改，随 R2-F1 的处置保留。

## Review — Round 3

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为 Round 2 的处置与其后新增的设备号修复、
`antigravity_capture` 检查。R2-F1 至 R2-F4、R2-F6、R2-F7 判为已关闭，R2-F5 未关闭。
Go 侧只按 inode 的放宽经核对自洽，未打开新的接受路径。

- R3-F1 [blocker] `servingProjectionVersion` 是桌面 App 写死校验为 1 的线上字段，
  升到 2 后 App 拒收全部 serving 快照。已核实 `DesktopWire.swift` 的校验。
  已把该字段恢复为 1，改用只由 Go 读取的 `content_version` 使旧文档失效，并补测试。
- R3-F2 [major] 设备号修复只改了 Go，`QuotaAlertNotifier.swift` 仍比较属性里的设备号，
  额度提醒在设备号变化后继续被静默丢弃。已核实。已改为只按 inode 并补 Swift 测试。
- R3-F3 [minor] 新检查在桌面健康面板没有文案。已补。
- R3-F4 [minor] 契约变更行与正文缺新检查和 inode 规则，手册缺新检查，
  补回步骤的冲突规则未入契约。已补。

## Review — Round 4

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为 Round 3 四项发现的修复。R3-F1、R3-F2 判为已关闭；
新加的 Swift 测试经仓库外桩文件类型检查与逐行核对，未在 App 测试目标里实跑。

- R4-F1 [major] 新检查名没有进入 `desktop/fixtures/v1/health-vocabulary.json`，
  `TestHealthVocabularyMatchesTheDesktopFixture` 必然失败。已核实并重新生成夹具。
- R4-F2 [minor] 手册把新检查写在 `--full` 的说明格里。已移到含义列并写明两种模式都报告。

## Review — Round 5

- Completion gate: NOT_VERIFIED

Verdict: PASS。冷上下文独立评审，范围为 Round 4 两项的处置与来源标识的设备号记录。
R4-F1、R4-F2 判为已关闭。入口顺序、多状态根、写入失败、反向映射、非 darwin 构建经核对
无问题；六个变异中五个被击杀。真实数据隔离副本上的对照由作者执行：库内明文标识改为另一
设备号并记录该号时，6,969 个来源中 6,879 个跳过；不记录时 6,857 个被重新导入。

- R5-F1 [minor] 没有测试钉住守卫不创建记录。已补断言。
- R5-F2 [minor] 跨卷场景的两个副作用未入契约。已写入契约与未解决项。
- R5-F3 [minor] 设备号高位为 1 时标识文本会变。已改回按有符号数打印，与旧文本一致。

## Review — Round 6

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为守卫不可用的只读报告。评审时手动刷新的重建尚未
写完，不在该轮范围内。

- R6-F1 [major] 暂存文件存在即报可用，篡改表里四种被拒绝的状态被漏报。已核实。
  判断已改为与 `prepare` 的条件同构，并在篡改表测试里对每一种被拒绝的状态断言报告为不可用。
- R6-F2 [minor] 函数注释比实际覆盖面宽。已收窄：只核对锁文件、暂存文件、代次文件与绑定。
- R6-F3 [minor] 不支持扩展属性的文件系统上，从未建立过守卫的根也报不可用。已调整判断顺序。
- R6-F4 [minor] 首次建立过程中 `doctor` 有极窄的瞬态误报窗口。未改；重建只在持有刷新锁、
  且对账已返回不可用之后进行，不受这个窗口影响。

## Review — Round 7

- Completion gate: NOT_VERIFIED

Verdict: FAIL。冷上下文独立评审，范围为守卫不可用的报告与手动刷新的重建。R6-F1 至 R6-F3
判为已关闭。重建不破坏守卫与代次的保证：代次取库内已提交值，提醒的去重与确认按提醒 ID
记在库里，旧锁的持有者在重建后一律 fail-closed；没有非用户发起却使用手动触发的路径。

- R7-F1 [major] 该客户端本轮不参与刷新时恢复命令是空操作，警告无法消除。已核实。
  检查改为只在读数读取开启且该客户端被选中时出现；Claude 不在 `official` 供应商时
  手动刷新不重建，已写入契约。
- R7-F2 [minor] 重建按路径重新打开目录，会在被替换的状态根里删文件。
  已在删除前复核本周期打开的状态根。
- R7-F3 [minor] 重建前没有复核刷新周期仍然有效。已在删除前复核。
- R7-F4 [minor] 删除闸门的测试强度不足。已补三条：守卫自身文件一致而因其他原因被拒时
  不删除；带暂存文件的不可用状态可重建；崩溃中间态逐个断言报告为可用。
- R7-F5 [minor] 文档出入。已改 subscription-account-identity 架构文档的限定、契约里
  触发重建的范围、手册的恢复方式。

CI 在首批提交上暴露两处：本记录缺文件末尾换行；端到端契约夹具
`cmd/agentdeck/testdata/phase7/gui-json-contract.json` 未随 Antigravity 归因变化更新。
两处已修。

Codex 在首批提交上的评审有一条 P2：连续多行残片补回的步骤共用同一个来源偏移，其中一个与
已入库事件冲突时，其余步骤的工具与工作信号也被连带拒绝。已核实，与 R2-F7 留下的那一项相同。
每个补回的步骤现在使用自己那一行的偏移，并有断言。

## Review — Round 8

- Completion gate: NOT_VERIFIED

Verdict: PASS。冷上下文独立评审，范围为 Round 7 的处置、CI 暴露的两处与 Codex 的 P2。
R7-F1 至 R7-F5 判为已关闭。契约夹具的五类差异全部由 Antigravity 归到 `official` 订阅解释。
补回步骤的偏移下标不越界，偏移不进入事件身份。

- R8-F1 [minor] Claude 本轮不参与刷新时警告仍出现而恢复命令无效。已写入未解决项与契约。
- R8-F2 [minor] 少删暂存文件的变异未被击杀。测试里的暂存文件改为不可被收编的形态。
- R8-F3 [minor] 删除前的两处复核没有回归测试。已补失锁的用例。
- R8-F4 [minor] 复核之后仍按路径重新打开目录。删除改用本周期已打开的目录描述符。
- R8-F5 [minor] subscription-account-identity 架构文档另一处与新行为不一致。已加限定。

Round 8 之后的两处，均在已推送的提交上暴露：

- 文档门禁要求每轮评审各有一个完成门禁声明，本记录八轮都缺。已逐轮补上
  `Completion gate: NOT_VERIFIED`。
- Codex 的第二条 P2：一次读取恰好停在残缺行之后时，游标越过该行而待补状态丢失，
  下一条带编号的记录稍后追加也补不回来，结果取决于扫描时刻。已核实。续读现在从已读部分
  取回上一步的编号与其后的残缺行位置，再与新读到的合并判断；早先那次读取已计过数的
  残缺行不重复计入本次的补回数。有用例覆盖跨两次读取的三行残片。

## 退役

2026-12-09 退役。修复经 PR #120 合入 `main`，合并提交为
`3f5530da178557eeaa29b5d0dc737b2efd21a294`。随 `v0.9.0-rc.2` 首次发布，随 `v0.9.0`
正式版发布。第八轮独立评审为 PASS；PR #120 的全部 CI 检查与合并提交上的 main CI 通过。
CEv1 `fix:rc2-field-defects` 以合并提交为目标记录这两项。
