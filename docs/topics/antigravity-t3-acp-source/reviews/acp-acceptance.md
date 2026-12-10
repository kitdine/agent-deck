---
status: active
topic: antigravity-t3-acp-source
subject: acp-acceptance
---

# acp-acceptance 评审记录

## Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 5.5/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-acp-acceptance-review-r1`。Claude Code 在全新冷上下文只读评审，实际模型 Claude Sonnet 5.5；派发时指定 effort 为 high，评审自报为低档。作者是 Antigravity 的 Gemini 4 Neon high，与评审不同 harness。范围是任务 4 的端到端用例、两份规范、发布说明条目与架构一句，不含真实副本对账。HEAD `18e068de`，候选未提交：`cmd/agentdeck/e2e_test.go` blob `e40e671980effee84f6382b58415fb40f85d92a8`、`cmd/agentdeck/antigravity_acp_test.go` blob `3d665ae01a6af5416ff6db8b043b7e973565f9eb`、`docs/specs/cli-design.md` blob `493bd7b880967b545e22a91d12b07777b607efdc`、`docs/specs/cli-manual.md` blob `41e552cac1fcff1736b1d7afa41b9304cdff3590`、本主题 `architecture.md` blob `4d4609529cc0c192b12910390c31f10171ed9d13`、`tasks.md` blob `f7ef7bcebfcdad05dcad35a9ffe961671bdf0dde`；评审开始与结束时相同，产品代码没有改动，`gui-json-contract.json` 未变。

### 🔴 必须修复

- **AAC-R1-F1 · P1 · open**。位置：`cmd/agentdeck/antigravity_acp_test.go:584`，`TestAntigravityACPWatchStableProblemBoundsRescans` 里问题消除之后的断言。评审连跑 10 次失败 8 次：消除问题后的第一个事件仍带 `source_unreadable` 或是 `scan_pending`，之后才来一轮干净的扫描；失败时扫描错误里出现枚举期间容器变化。把删除换成原子改名后仍有一半失败。65 个夹具实例使每轮轮询约 0.7 至 0.9 秒。根因没有查清，可能是用例没有与轮询节拍同步，也可能是产品在恢复后的第一轮短暂误报。关闭条件：查清根因；属产品行为就按需求「下一轮扫描一次」修，属用例问题就让用例与轮询同步；之后连跑 20 次通过，且不放宽「恢复后每域恰好一次干净扫描」的断言。
- **AAC-R1-F2 · P1 · open**。位置：同一用例 `:564` 一带的 250 毫秒静默窗口，末尾的 200 毫秒窗口同理。「稳定问题下每轮重新扫描」的变异里，下一个事件相隔 0.7 至 0.9 秒才到，窗口放行了它；变异最终失败靠的是后面一条无关的断言。关闭条件：改用确定判据，例如加一个控制域，每次改动它的指纹并等到它的事件，同时确认没有 usage 与 session 事件，至少观察两个完整轮询，或者用能数扫描次数的钩子；改后该变异因这条断言失败。

### 🟡 待修复发现

- **AAC-R1-F3 · P3 · open**。位置：`antigravity_acp_test.go:197-199` 与 `e2e_test.go` 的归档字节搜索。归档是加密的，在密文里搜明文标记永远搜不到；把标记追加进归档里核心库快照的变异存活。带会话库备份后默认恢复不恢复会话库，归档里的会话库快照没有被检查。关闭条件：解密后对每个条目搜标记与实例目录名，或恢复时带上会话库再搜恢复出的文件；删掉对密文的搜索或标明它不是证据。
- **AAC-R1-F4 · P3 · open**。位置：`docs/specs/cli-manual.md:1697`，仍写 Watch 覆盖 Antigravity 三个根，与 `cli-design.md` 已改成全部已准入根的同一规定矛盾。关闭条件：同口径改掉，并在架构第 12 节的清单补记这一处。
- **AAC-R1-F5 · P3 · open**。两处规范文字与代码不符。`cli-design.md` 的来源一段把容器级与实例级记录键都写成由设备号与 inode 求得，代码里只有实例级如此，容器级是固定键。本主题 `architecture.md:135` 的「原生家族」一句仍写「被列出或有日志」，而代码里贡献家族只由摘要行建立，日志探测只影响保守判定。关闭条件：前者把求法限定到实例级键；后者去掉「或有日志」。
- **AAC-R1-F6 · P3 · open**。位置：`tasks.md` 发布说明条目代码块里 `## Known Limitations` 下那句。它是写给发版者的指令，放在要原样并入发布说明的代码块里，照搬后已发布的说明会把内部指令当作已知局限。评审按字面判它满足专节第 4 步、没有单列；主控把它记为发现。关闭条件：把这句移出代码块，作为专节里给发版准备的说明保留，代码块内只留面向用户的文字。

### 已核对成立的部分

可读根的用例覆盖 `scan`、`usage scan`、`session scan`、`doctor`、`backup` 的文本、JSON 与标准错误，以及 `scan`、`watch` 的 NDJSON；不可读根的用例检查了警告的分类、名字与原因码，`doctor` 检查字段按允许名单核对，`watch` 事件只带原因码。这两组各跑 8 次全过，带出实例目录名、缺原因码、缺分类、`doctor` 多带字段、问题消除后不扫描等变异都被击杀。`e2e_test.go` 的既有断言没有放松。两份规范对照架构第 12 节的清单逐条成立，数值与代码一致，版本行 47 紧接当前最新号；手册去掉「只读」的「只」字是必要的最小改动。发布说明条目逐点对应需求第 17 项六点，没有具体 Token 或金额，是英文，分组标题与已发布标签一致。

### 证据与未审范围

done-when 的 Go 命令因 F1 退出 1，其余用例通过；文档、空白、主题、隐私检查与 vet 退出 0，候选的两个 Go 文件 gofmt 无输出。没有做真实副本对账，没有运行全量套件、race 与 Swift 测试，降级行为没有在旧版上实测。F1 的根因是推断。

## Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: NOT_VERIFIED

请求 `v0100-acp-acceptance-review-r2`。同一评审线程，Claude Code 的 Claude Sonnet 5.5，只读；作者是 Antigravity 的 Gemini 4 Neon high，与评审不同 harness。范围同 Round 1，不含真实副本对账；对账尚未执行，所以本轮通过的是用例、两份规范、发布说明条目与架构修订，任务的完成门禁要等对账结果写入本记录后再判。HEAD `18e068de73e318ed2c363c9ffadfb02ecf03b82f`，候选未提交：`cmd/agentdeck/e2e_test.go` blob `ed756c1716005488dd7c6e2cf2d69d78e4f996e2`、`cmd/agentdeck/antigravity_acp_test.go` blob `b2bc8c7a720653a0cbd43d5c43b402523cc9073f`、`docs/specs/cli-design.md` blob `5d3a5930b1faf6c1fec54a8af4797b60abcd40d8`、`docs/specs/cli-manual.md` blob `bd86c3cf09d62af3f0b765528577d417b3f650ac`、本主题 `architecture.md` blob `8b345df3369f873ac5a4e889e22ac491971f85a0`、`tasks.md` blob `d865ef5f18a5b4c4227ee7cf5fb7e21c829ae484`；评审开始与结束时相同，主控提交前复核一致。产品代码相对 HEAD 没有改动，`gui-json-contract.json` 未变。

### Round 1 发现的处置

- **AAC-R1-F1 · closed**。根因在用例没有与轮询同步：评审在临时副本里把轮询停在清单构造与指纹计算之间再删实例目录，三次都复现了先带旧原因码扫一次、下一轮各域干净扫一次的序列。用例改用只在测试里定义的握手写手，在两轮之间改动状况。连跑 20 次通过，8 个空转进程的负载下再跑 10 次通过；恢复后每域恰好一次干净扫描的断言没有放宽。
- **AAC-R1-F2 · closed**。静默窗口换成控制域 `extension`：域的处理与事件顺序由接线固定，每次放行前先改控制源，控制事件必晚于同一轮的 usage、session 事件。稳定问题下每轮重扫、恢复后多扫、恢复后不扫、全部不扫四项变异都被控制断言击杀，失败行指向对应断言。
- **AAC-R1-F3 · closed**。归档先解密再逐条目检查名字与正文，并要求清单、核心库与会话库条目存在；对密文的搜索已删除。往核心库、会话库、凭据条目尾部追加标记的变异都被击杀。隔离端到端流程里的同一变异现在失败，失败行文本评审没有取到，来源是推断。
- **AAC-R1-F4 · closed**。手册 Watch 一句改为全部已准入的根，架构第 12 节的清单补记为三处。
- **AAC-R1-F5 · closed**。`cli-design.md` 把由设备号与 inode 求得限定到实例级键，容器级写成固定键，版本行同步；架构「原生家族」一句去掉「或有日志」。两处与代码一致。
- **AAC-R1-F6 · closed**。给发版者的指令移出代码块，作为专节里的发版准备注记保留；专节四步改后仍成立。

### 观察

- **AAC-R2-O1 · 不计发现**。`watch` 在一轮轮询里先构造会话清单、后计算指纹，扫描用的是先构造的清单。根问题若恰在这两步之间消除，会先多出一个带旧原因码的 `scan_completed`，下一轮才干净。两次扫描都由指纹变化触发，没有丢失更新，不违反需求 2 与架构第 7 节的字面要求。该接线相对 v0.9.0 标签没有改动，对所有来源相同，不是本主题引入的。默认轮询间隔下窗口很小的判断是推断。载体见 Beads。

### 证据与未审范围

done-when 的 Go 命令退出 0；三组 ACP 用例各连跑 20 次通过；文档、空白、主题、隐私检查与 vet 退出 0，候选的两个 Go 文件 gofmt 无输出。没有做真实副本对账，没有运行全量套件、race 与 Swift 测试，降级行为没有在旧版上实测；变异只在 `./cmd/agentdeck` 的选定用例上做。

## Round 3 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: FAILED

真实副本对账第一次执行的独立评审，请求 `v0100-acp-real-copy-reconciliation-review-r1`。Claude Code 在全新冷上下文只读评审，实际模型 Claude Opus 5.5。执行者是 Claude Code 的 Claude Sonnet 5.5 冷会话，请求 `v0100-acp-real-copy-reconciliation-01`；同一 harness 的不同模型冷会话，采用这一独立依据是因为 Antigravity 的 Gemini 周额度只剩 5%。读取依据是用户 2026-12-09 对这一次读取的授权。候选程序由 HEAD `18e068de73e318ed2c363c9ffadfb02ecf03b82f` 加 Round 2 所列未提交候选构建，产品代码与 HEAD 相同。评审没有重跑对账，而是从执行者的会话记录取出实际运行的 61 条命令逐条核对，对屏幕输出只做计数式扫描。

### 对账结果

第一次执行的冻结副本上，产品与独立统计逐项相等：调用数 15,528，普通输入 127,370,619，缓存读取 1,616,497,640，输出 14,452,359；ACP 家族 5,270 条，原生家族 10,258 条，两个家族各自的三项合计相等，会话没有交集；18 个模型里 16 个完全一致。唯一差额是 1 条调用：日志里的内部代号被产品读作 `gemini-4-neon-medium`，两侧差额正好相等，与契约里已知枚举按其模型名读取的条文和代码一致。`malformed` 3 与独立统计的不可解析行 3 相等；`native_conflicts` 2 与独立统计里同一步骤给出不同数值的会话数 2 相等，这两个来源的 33 条事件已入库、检查点未写、每轮重读，与现行代码和架构第 3 节一致。三条执行守卫实质守住，没有发现会话 ID、实例目录名或来源路径上屏；隔离 home 已删除。

### 🟡 待修复发现

- **ARC-R1-F1 · P2 · open**。位置：`requirements.md` 验收表的真实副本一栏。归因一项只核对了提供方，渠道没有取数。有日志的会话数取自用量库而不是会话库；验收表写会话数与有日志的会话数一致，而只有摘要的会话也进会话索引，这句按字面不成立。关闭条件：经用户确认后做一次最小复跑补齐，或由用户接受为未实测项。用户 2026-12-09 选择授权复跑。
- **ARC-R1-F2 · P2 · open**。执行报告漏报了副本上缺 Token 字段的调用 3,944 条与缺模型名的调用 8,512 条，全部在原生家族，ACP 家族两项都是 0。原因是规程不复制原生的补全数据库，契约规定数据库缺失时响应保持不完整。所以副本上原生家族的 Token 合计只是下限，未定价占比不代表真实安装。关闭条件：记录写明这两个计数、所属家族与原因。
- **ARC-R1-F3 · P3 · open**。位置：`tasks.md` 真实副本对账第 5 步。规程要求记录第二次扫描读取的字节数并期望为零；性能跟踪的读取字节数对 Antigravity 来源恒为 0，读取器没有接入计量，而冲突来源按契约每轮重读，本来也不会是零。关闭条件：修订规程文字；读取器的计量缺口另有载体。
- **ARC-R1-F4 · P3 · open**。执行报告把采集进程已完成两个领域之后的那次会话扫描写成首次会话导入，并漏列了第二次扫描更高的采集进程峰值。关闭条件：按首次完整导入与第二次扫描两组数字改正。
- **ARC-R1-F5 · P3 · open**。独立统计的解析规则与产品同源，相等只能证明这些规则在真实规模上没有漏读与重读。备用日志里有而主日志里没有的步骤有 2 个会话 23 步、Token 合计 0，两侧都没有计入，产品不恢复是否符合契约没有独立验证。关闭条件：复跑时按契约规则复核，或在记录里写明未独立验证。
- **ARC-R1-F6 · P3 · open**。执行报告的命令清单不全，有几处形式偏离：整体输出而不是按固定字段提取、列出了隔离状态目录的文件名、聚合查询直接上屏、一条管道的标准错误没有重定向。关闭条件：复跑按形式守严，并给出完整清单。
- **ARC-R1-F7 · P3 · open**。位置：`cli-design.md` 与 `cli-manual.md` 的 `usage scan` 计数。`native_conflicts`、`replaced`、`removed`、`unsupported` 没有定义。这是本主题之前就有的缺口。用户 2026-12-09 决定本版补上。

### 未审范围

没有重跑对账。冲突步骤以先到者为准是现行代码的行为，评审没有在 `cli-design.md` 里找到明确条文。真实数据没有走到的路径只由合成夹具覆盖：跨根重复的会话 0 个，改用备用日志的会话 0 个，副本里只有 1 个 ACP 实例。

## Round 4 — 2026-12-09

### 📋 独立复评

📊 综合评分 8.5/10

Verdict: PASS

Completion gate: NOT_VERIFIED

真实副本对账复跑的独立复评，请求 `v0100-acp-real-copy-reconciliation-review-r2`。同一评审线程，Claude Code 的 Claude Opus 5.5，只读。执行者是同一个 Claude Sonnet 5.5 线程，请求 `v0100-acp-real-copy-reconciliation-02`；读取依据是用户 2026-12-09 对这一次复跑的授权。候选程序由 HEAD `18e068de73e318ed2c363c9ffadfb02ecf03b82f` 构建；相对 HEAD 只有两个测试文件不同，不进入构建，非测试 Go 源码、`go.mod` 与 `vendor` 没有变化。评审从执行者会话取出复跑实际运行的全部操作逐条核对，对全部输出做计数式扫描。本轮通过的是对账；规程与契约文档的修订（ARC-R1-F3、ARC-R1-F7）另行评审，完成门禁在那之后再判。

### Round 3 发现的处置

- **ARC-R1-F1 · closed**。会话库一侧这次直接取自会话库。提供方全部为 `official`。渠道不落库，计价时按代码由路由和 `pricing_evidence.channel` 决定：Antigravity 的路由固定为 official 与 exact，`pricing_evidence.channel` 在全部调用中非空 0 条，因此全部为 `personal_subscription`。守卫内没有能输出渠道的聚合命令，唯一输出它的命令是守卫禁止的会话详情，本项没有经命令输出直接读数。实例数按推断关闭：副本只有 1 个 ACP 实例，ACP 家族两侧相等，两个家族的会话没有重合。
- **ARC-R1-F2 · closed**。数字见下文计价一段。
- **ARC-R1-F3 · open**。规程修订另行评审。
- **ARC-R1-F4 · closed**。口径见下文时间与内存一段。
- **ARC-R1-F5 · closed**。独立统计按契约的规则分段复核了破损行，产品不恢复符合契约，见下文。规则同源的局限不变：相等证明的是这些规则在真实规模上没有漏读与重读。
- **ARC-R1-F6 · closed**。候选程序、数据库查询与统计程序的输出都先写进隔离 home 的文件，屏幕只显示提取出的字段。剩余的形式偏离只涉及聚合数据：显示了几个只含计数的聚合子树，查看了执行者自己写的计数文件，两条参数写错的命令看了错误文本的前 160 个字符，内容只有命令名、时间戳与错误码。
- **ARC-R1-F7 · open**。契约修订另行评审。

### 🟡 待修复发现

- **ARC-R2-F1 · P3 · closed**。执行脚本先运行状态目录核对、紧接着连跑四次扫描，核对结果在扫描之后才查看，规程第 3 步要求运行前确认。实际没有影响：程序与环境同第一次执行，那次是先确认再扫描，这次核对结果也在隔离 home 之内。处置：在此写明这处顺序偏离；规程补上先核对、不通过即退出的要求，随文档修订一起评审。
- **ARC-R2-F2 · P3 · closed**。首次扫描起的采集进程在复跑中承担了四次扫描，它的峰值是生命周期峰值，只是首次导入峰值的上界。处置：下文按此口径记录。
- **ARC-R2-F3 · P3 · closed**。执行报告为渠道引用了运行绑定与会话路由表，这两者不参与 Antigravity 的渠道计算。处置：上文 ARC-R1-F1 的表述只以固定路由与 `pricing_evidence.channel` 为依据。

### 复跑的对账数字

冻结副本：ACP 根 1 个；原生根目录 2 个，其中 1 个有白名单文件；摘要库各 1 个，没有侧车；`brain/` 下会话目录 ACP 190、原生 118；主日志 ACP 183、原生 98；备用日志 ACP 183、原生 98；复制 0 错误、0 个非常规文件，共 272,612,940 字节。摘要库 `quick_check` 均为 ok，行数 ACP 204、原生 119。

产品与独立统计逐项相等：调用数 15,539，普通输入 127,790,680，缓存读取 1,620,501,334，输出 14,458,045。ACP 家族 5,281 条，三项为 68,376,976、1,006,319,888、10,628,418；原生家族 10,258 条，三项为 59,413,704、614,181,446、3,829,627。产品 18 个模型名，独立统计 19 个，16 个完全相等；唯一差额是内部代号 `MODEL_PLACEHOLDER_M533` 的 1 条调用，三项 3,491、19,053、63，产品读作 `gemini-4-neon-medium`，两侧差额正好相等。

会话：列入摘要 323；会话库里从日志读取的 281，ACP 183、原生 98；只有摘要 42，两个家族各 21；有调用 274，ACP 182、原生 92；有日志但没有调用 7，ACP 1、原生 6；未被摘要列出的日志 0；跨根重复 0；两个家族重合 0；改用备用日志的会话 0。

扫描：首次 `usage scan` 的 `files` 323、`imported` 15,539、`malformed` 3、`native_conflicts` 2，结果为部分完成，告警 1 条，分类 `transcript`，原因码 `source_unreadable`。第二次 `usage scan` 与另加的第三次相同：`imported`、`updated`、`replaced`、`source_resets` 均为 0，`native_conflicts` 2。`usage_source_files` 在五个快照里都是 321 行，大小合计与游标合计都是 89,364,721。所选日志合计 89,936,032 字节，减去游标合计得 571,311，正好是 2 个冲突会话的日志字节；这 2 个来源不在检查点表里，对应 33 条事件。读取字节数对 Antigravity 来源没有计量，没有记录。

计价：缺 Token 字段的调用 3,944 条、缺模型名的调用 8,512 条，全部在原生家族；ACP 家族两项与未定价都是 0。未定价 8,512 条、500,059,206 Token，占全部 1,762,750,059 Token 的 28.37%，原因码 `model_unresolved`。原因是规程不复制原生的补全数据库，契约规定数据库缺失时响应保持不完整；副本上原生家族的 Token 合计因此只是下限，这个占比不代表真实安装，真实安装上能补全多少没有实测。

时间与内存：首次完整导入两个领域 48.35 秒；之后的会话扫描 9.77 秒，没有导入；第二次用量扫描 7.23 秒，第二次会话扫描 6.10 秒，第三次用量扫描 7.15 秒。命令进程峰值约 15 MB。采集进程生命周期峰值 138,915,840 字节，该进程承担了四次扫描，是首次导入峰值的上界；新采集进程下的增量扫描峰值 124,596,224 字节。

破损行与备用日志：备用日志里有而主日志里没有的响应步骤，原生 5 个会话 1,239 步、Token 合计 0，ACP 为 0；按契约备用日志只在主日志不可用时整份使用，这些步骤两侧都不读。3 条破损行分在 2 个会话的 3 段：1 段的缺失步数等于破损行数，但备用日志里没有那一步；2 段的缺失步数不等于破损行数；没有落在末尾的段。按契约可恢复 0 条，产品的 `malformed` 3 表明它恢复了 0 条，两侧一致。

### 实际运行的命令

下文 `ISO` 是控制器验收目录下为这次复跑新建的 `0700` 隔离目录，`S` 是隔离 home 内的状态目录，工作树指本主题的工作树。

1. 只读代码：`rg` 与 `sed -n` 读 `internal/ingest/antigravity.go`、`internal/usage` 下的归因与计价代码、`internal/store/migrations.go`、`cmd/agentdeck/main.go`。
2. 建目录：`mkdir -m 0700` 建 `ISO` 及其 `home`、`out`、`bin`、`tools`、`perf`、`tmp`；`stat -f '%Lp'` 核对权限。
3. 构建：`GOCACHE=<共用构建缓存> GOFLAGS= go build -mod=vendor -tags agentdeck_acceptance -o $ISO/bin/agentdeck ./cmd/agentdeck`，输出写入 `$ISO/out`。
4. 记录工作树状态：`git rev-parse --short HEAD`、`git status --short`，输出写入 `$ISO/out`。
5. 写入四个脚本 `copy_whitelist.py`、`independent_stats.py`、`family_cross.py`、`scan_all.sh`，另以 heredoc 生成 `scan_extra.sh` 与 `product_queries.sh`。
6. 复制：`python3 -I $ISO/tools/copy_whitelist.py $HOME $ISO/home`，输出写入文件，用 `jq -r` 取计数字段。
7. 摘要库校验：`find` 列出副本里的摘要库到文件；对每个库 `sqlite3 -readonly "file:…?mode=ro&immutable=1" 'PRAGMA quick_check;'` 与 `'SELECT count(*) FROM conversation_summaries;'`；`find` 统计侧车。
8. 独立统计：`python3 -I $ISO/tools/independent_stats.py $ISO/home`，输出写入文件。
9. 候选程序，统一前缀 `env -i HOME=$ISO/home AGENTDECK_ACCEPTANCE_ACCOUNT_HOME=$ISO/home PATH=/usr/bin:/bin TMPDIR=$ISO/tmp`，按需加 `AGENTDECK_PERF_OUT` 与 `/usr/bin/time -l`，全部 `--format json`，输出与标准错误写入 `$ISO/out`：`desktop state-location`；`usage scan`、`session scan`、`usage scan`、`session scan`；每轮之后 `sqlite3 -readonly "file:$S/agentdeck.sqlite3?mode=ro" "select count(*),coalesce(sum(size),0),coalesce(sum(cursor),0) from usage_source_files"`。
10. 提取：`jq -r` 取状态根做前缀比较、取扫描计数；`awk` 取耗时与峰值；`jq` 取性能跟踪里的角色、峰值与 `scan.end` 计数；`pgrep -f … | wc -l` 数候选进程。
11. 第三次用量扫描：`bash $ISO/tools/scan_extra.sh`，在新采集进程下运行并取同样的聚合快照；以 `pgrep` 循环等候选进程全部退出。
12. 产品侧聚合：`bash $ISO/tools/product_queries.sh`，对用量库与会话库做 `count`、`sum` 加 `GROUP BY` 的查询，输出写入文件。
13. 跨家族核对：`python3 -I $ISO/tools/family_cross.py $ISO/home $S`。
14. `usage stats --client antigravity --period all --format json`、`usage summary --no-scan --format json`、`usage diagnose`，只取字段路径与归因、提供方的固定字段；其中两条因参数拼接出错退出 2，改正后重跑。
15. 用 `jq` 比较各模型与各家族聚合。
16. 就地给 `independent_stats.py` 增加破损行分段的计数并重跑，用 `cmp` 确认其余聚合与修改前相同。
17. 清理：一条含 `rm -f` 通配的命令被删除安全检查拒绝、没有执行；改为把六个脚本复制到执行者的暂存目录，比较运行前后的 `git status`，`/bin/rm -rf "${ISO:?}"`，再以 `[ -e $ISO ]` 确认不存在。

隔离目录已删除，评审复核其上级目录为空。没有运行已安装的 `agentdeck`，没有读写真实状态目录与 App Group，没有执行 `agy`。

### 未审范围

评审没有重跑对账。用户对读取的授权按主控的记录接受。真实数据没有走到的路径只由合成夹具覆盖：多个 ACP 实例、跨根重复的会话、改用备用日志的会话。

## Round 5 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 8/10

Verdict: FAIL

Completion gate: FAILED

任务 4 文档修订的独立评审，请求 `v0100-acp-acceptance-review-r3`。Round 1、2 的同一评审线程，Claude Code 的 Claude Sonnet 5.5，只读。文档作者是 Claude Code 的 Claude Opus 5.5 冷会话，请求 `v0100-acp-acceptance-docs-amend-01` 与 `-02`；同一 harness 的不同模型，采用这一独立依据是因为 Antigravity 的 Gemini 周额度只剩 5%。范围是对账评审提出的 ARC-R1-F3、ARC-R1-F7、ARC-R2-F1 的修订，以及用户 2026-12-09 决定的 `unsupported` 计数按现行代码改条文。HEAD `18e068de73e318ed2c363c9ffadfb02ecf03b82f`，候选未提交：`docs/specs/cli-design.md` blob `7111a947701bb7e2f8f464a44b1eede59f5d994f`、`docs/specs/cli-manual.md` blob `3daee02679766b2def66a2678ad93c48b0e9293a`、本主题 `architecture.md` blob `21c55b9f0e3620449dc3950b1e257328a0e1527a`、`tasks.md` blob `0109beb2697d42c19bdcf147cfb91fa2b0978228`、`requirements.md` blob `78a26ec6a758b99a2942e0ca4f74c70645496c70`；两个 Go 测试文件与 Round 2 相同；评审开始与结束时相同。

### 🟡 待修复发现

- **AAC-R3-F1 · P3 · open**。位置：`docs/specs/cli-manual.md` 的 `usage scan` 目标计数表与 JSON 兼容条目。`cli-design.md` 写明 `replaced`、`removed`、`unsupported`、`native_conflicts` 四项 text 输出都不显示，手册只在 `unsupported` 一项写了这句，表里它们与 text 可见的字段混排。关闭条件：手册表前后加一句，写明这四项只出现在 JSON。
- **AAC-R3-F2 · P3 · open**。位置：`tasks.md` 真实副本对账第 5 步冲突来源一条。独立统计只读选中日志，只看得到同一日志内的步骤分歧；跨根副本与选中日志不一致、选中日志超过 256 MiB 而有副本这两类来源级冲突它看不到。规程只写了产品一侧的差值可能偏大，没有写独立一侧可能偏小。关闭条件：补写这一点，并规定有跨根副本或超限日志时两侧不要求相等、按各类数量解释差额。

### 已核对成立的部分

四个计数的定义逐句对照代码成立：`replaced` 随 `updated` 同步增加，另加 Codex、Claude 从头重读的已有检查点来源；`removed` 在用量扫描里恒为 0；`unsupported` 对 Codex、Claude 与 `unsupported_usage` 同步增加，对 Antigravity 统计缺有效时间或步骤号的响应；`native_conflicts` 的来源级与步骤级两类计法、先入库的调用保留、冲突来源不写用量检查点并每轮重读、`usage rebuild` 下记为重建失败。text 输出不显示这四项经读码核实。冲突来源以 `source_unreadable` 报告并每轮重试是读码推断，没有另跑用例。并入版本行 47 而不另开版本号成立：版本 47 尚未合入 main，补充的全部是对已有行为的定义。手册 JSON 兼容一节的新表述与代码一致，别处没有把 `unsupported` 当总和的残留。架构第 12 节的清单与两份规范的改动逐条对得上。对账规程第 3 步先核对再扫描、第 5 步的会话数口径与四条核对表述准确可执行，用 Round 4 的数字验算相容；`requirements.md` 只改了验收表那一格。发布说明专节没有被连带改动。ARC-R1-F3、ARC-R1-F7 与 ARC-R2-F1 的规程补充随本轮两条发现修毕后关闭。

### 证据与未审范围

文档、空白、主题、隐私四项检查与 done-when 的 Go 命令退出 0。没有重跑对账，没有做变异，没有跑全量套件。

## Round 6 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-acp-acceptance-review-r4`。Round 1、2、5 的同一评审线程，Claude Code 的 Claude Sonnet 5.5，只读；文档作者是 Claude Code 的 Claude Opus 5.5，请求 `v0100-acp-acceptance-docs-amend-03`。HEAD `18e068de73e318ed2c363c9ffadfb02ecf03b82f`，候选未提交：`cmd/agentdeck/antigravity_acp_test.go` blob `b2bc8c7a720653a0cbd43d5c43b402523cc9073f`、`cmd/agentdeck/e2e_test.go` blob `ed756c1716005488dd7c6e2cf2d69d78e4f996e2`、`docs/specs/cli-design.md` blob `7111a947701bb7e2f8f464a44b1eede59f5d994f`、`docs/specs/cli-manual.md` blob `b697bb164464a20cf1713d84b179ed9f3954104c`、本主题 `architecture.md` blob `eb4a297db68694137bc36e7b20b2258d5a0a33de`、`requirements.md` blob `78a26ec6a758b99a2942e0ca4f74c70645496c70`、`tasks.md` blob `82dc5e3571b248ed547da1a7fda3171096861feb`；评审开始与结束时相同，主控提交前复核一致。产品代码相对 HEAD 没有改动，`gui-json-contract.json` 未变。CEv1 边界 `antigravity-t3-acp-source:acp-acceptance`，候选状态摘要 `84c289315147c0c01eb061139b8c4b5acbcadee50a5adc8610658a541167cfc4`，四项准则都有通过证据：端到端用例取自 Round 2，真实副本对账取自 Round 4，契约文档与定向检查取自 Round 5 与本轮。

### 上一轮发现的处置

- **AAC-R3-F1 · closed**。手册在计数表后写明 `replaced`、`unsupported`、`removed`、`native_conflicts` 四项只出现在 JSON、text 输出只显示表中其余各项，与 `cli-design.md` 和 text 渲染代码一致；架构第 12 节的手册清单同步。
- **AAC-R3-F2 · closed**。规程写明独立统计看不到的两类来源级冲突：选中日志与跨根副本对同一步的时间、模型或三项 Token 不一致，以及选中日志超过 256 MiB 而存在跨根副本；并规定有跨根副本或超限日志时两侧的冲突来源个数不要求相等，差额按各类数量解释，独立统计另输出三个分类计数。比较的字段、副本的取法、超限分支及其调用条件逐点对照代码成立。副本与补全记录不一致那一类在对账中不会出现，因为规程不复制补全数据库。新增文字与同一条前面的句子条件互斥，没有矛盾；与 Round 4 的对账相容，那次跨根重复为 0。
- **ARC-R1-F3、ARC-R1-F7 · closed**。规程第 5 步与四个计数定义的修订经 Round 5 核对准确，余下两条发现本轮关闭。读取器的计量缺口不在本任务内，由读取器接入性能跟踪的修复承接。

### 证据与未审范围

文档、空白、主题、隐私四项检查退出 0。本轮没有重跑 Go 测试，测试文件与 Round 5 通过时相同。没有重跑对账，没有跑全量套件、race 与 Swift 测试，降级行为没有在旧版上实测；全量套件留给本主题收尾时同一提交上的 CI。
