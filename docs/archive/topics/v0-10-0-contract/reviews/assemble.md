---
status: historical
retired: 2026-12-19
topic: v0-10-0-contract
subject: assemble
---

# assemble 评审记录

## Round 1 — 2026-12-10

### 已完成分支对 main 的局部集成评审

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-completed-pr-integration-01`。OpenCode 独立评审，派发 openai/gpt-6.2-sol high。四项分别基于 main `fe82b2f9b695b54500d3da6d7ae34528e23ee5cd` 作无文本冲突的三方合成，非跨 PR 组合验收。本轮四项中三项合成交互通过，ACP 有文档断链。本轮状态不代表全部版本成员已完成装配。远端 CI、Dot 和 Codex 的逐提交结果另行核实。

| PR | 源提交 | 当次 PR 提交 | 合成树 | 合成交互 |
| --- | --- | --- | --- | --- |
| #128 空锁 | a4011f281de32b51bed3958f398e7df7dc655469 | d75d655153fd9dc79868b8062fab8550597d270b | a934eb39937d10ba70357251b52abe463648e87e | PASS |
| #129 statusline | 0e99729e2868317f35aef7ad99905d2f81383341 | 6dd80042cf6d91b9a74ed4e8a64bf9c07ce411c6 | 0c90540e1698afa1672dbeef409aa3dbf87c5103 | PASS |
| #130 契约草案原稿 | 2a2c44c80d98ca9c1c8420822eaa808c3983952d | 8716ac73d6b67d31ec2c2385ea4283f9d57cf38e | 39e71384bdfb6eacb2f887d9bb6709b28b258d01 | 原稿与此基线合成交互 PASS |
| #131 ACP | c0ffcb2ccce1d7e558c1fcd00fd91e271296d21b | 4f3b4ed11e9e104ec8869ea2993f72835403c423 | c41d93d3cee91641cdd1896f7c31607ea9df1908 | FAIL |

- #128 净改动三文件。store.go 同文件交叉保留了 main 的 schema 探测和锁发布变更。22 项定向 race、vet 和文档检查通过。#129 仅两文件，三次定向 race 通过，保留 200 ms 生产期限及三个争用断言。两个精确 head 的 CEv1 局部单元已记录范围与交互，远端双路评审和 CI 均须完整后才合入。
- #130 当次两文档保留源稿，链接、锚点及记录结构通过。该提交随后有两项 Dot 语义发现，已在新提交 2a295f39 修正。表中合成结论仅对应原提交。此契约 PR 的单独合入暂缓。
- **ACP-INT-R1-F1 · open**。#125 归档原生 Antigravity 专题后，ACP 的需求和架构正文仍有四条链接指向原活动目录，文档检查退出 1。修正指向归档树并在准确新候选上复验。该合成树的 13 项 Go 和 4 项 Swift 验证通过，包括 FSEvents 和 ACP 根的指纹覆盖。PR #131 的 Dot 另记录根路径迁移和失败根仅有备用日志两项 P2，须一并复核后放行。
- 四项与更新后的 main 或彼此合入时须重核实际交互。watch 时序、扫描选轮和 read_bytes 的组合语义、版本联合验收另有明确定义。

## Round 2 — 2026-12-10

### #130 文档修订与 #131 ACP 修复的局部复核

Verdict: PASS

Completion gate: NOT_VERIFIED

**ACP-INT-R1-F1 closed**。请求 `v0100-acp-pr131-rereview-02` 由 OpenCode 独立核对 #131 修订。精确提交 `ca928ea7e6a2b30b118a56e0b76e99d5d58192ff`，树 `be185ae757b8b4b2b684f927da90e7bc44b2b82a`，父提交 4f3b4ed1。该提交保留原合成基线与范围，另外修复两项 Dot P2。删除前复查根清单与物理路径，根改名的合成例保留检查点和可检索文档。选中健康主日志后，失败摘要 ACP 根只有可读备用日志的例子能识别未核实副本，健康来源与不可读副本的对照仍正确。四个归档目标均存在，文档检查通过。规范化后 ux/./ 路径与目标相同；直接省略中间点段会触发当前主题矩阵检查器对跨主题链接的误判。该机制不要求本 PR 更改检查器。33 项定向 Go 测试和独立探针通过，原有 4 项 Swift 结果可用于未改的调度和包文件。该合成修复已签名并推送。其 CEv1 局部门禁 2/3，最终 head 的远端 CI 和 Dot、Codex 双路结果仍需核对。

#130 新提交 `2a295f397fbe8584c1549e207cbbcda75d793361`，树 `588a6a00c17a3c1e5498b29067ae1e5bbb379118`，父提交 8716ac73。Dot 复核了脚本的默认／新增调用拆分，以及只约束计价的合入顺序，两项 P2 均已关闭。七项 CI 通过，手动触发的 Codex 对同一 SHA 返回完成、无发现。CEv1 对该文档合成候选返回 VERIFIED 3/3。契约草案单独合入仍暂停。此轮记录不勾选整版 assemble 或版本收口。

### #127 合入及其他产品分支更新（2026-12-10）

#127 的 `68d4abbdb0d112f2a9ce68aa1078eda24bf41b2c` 通过 9 项 CI。Dot 核对了两域共享清单与指纹的调用、重试耗尽时保留发现前指纹的行为，并给出无阻塞结论。CI 通过后请求的 Codex 评审在同一 SHA 完成，未提出发现。主控在正式 CEv1 查询中发现该提交的四组关系缺少协议和命名空间，按已存端点、类型和身份核对后登记了 12 条规范关系。再次查询 `fix:watch-stale-inventory-scan` 得 VERIFIED 4/4，无失效证据或待处理的变更影响。GitHub 合并提交为 `1453e3ebac4a9b8c7d4f5f93197c52399ec716ac`，第一父为 `fe82b2f9`，第二父为上述 PR 提交。

以下四个 PR 均已推送各自的签名合并提交，其第二父均为 `1453e3eb`。树与提交前的三方合并计算一致。请求 `v0100-watch-base-integration-r3` 核对此基线带入的 watch 行为与各 PR 的交互；结果及远端 CI、两路评审按新提交分别登记。

| PR | 原 PR 提交 | 新 PR 提交 | 新提交的树 |
| --- | --- | --- | --- |
| #126 | f2219bab | 9f05775cf8e12340be9d9e67dc047c3c60e1ef3a | 54e05d8dc5d51a0f914db0dc3b12114c8ec4b155 |
| #128 | d75d6551 | 306252ebbdefa6d03d4148a33f84e3485d62858a | 84808ff64350402378a2fb2a7120713b71a38dff |
| #129 | 6dd80042 | c62f503f5a0fe690532fbef9d22a747fdf36d777 | a53fadc0291c0b62ba8a623f258d9b450904de57 |
| #131 | ca928ea7 | 74a6cc0cb28cb04d9a5a64eb5325d6c8697bf7c2 | 352c55852abe9ba23d6cdabb9a69fbd9246036e4 |

## Round 3 — 2026-12-10

### 四个产品 PR 与已合入 watch 修复的交互

Verdict: FAIL

Completion gate: FAILED

独立复评请求 `v0100-watch-base-integration-r3` 使用 OpenCode。上表四个合并提交均有签名，两个父提交涉及的文件没有交集。复评按调用关系检查了 watch 已捕获的来源清单如何进入各 PR 的扫描和锁路径。四个裁决各自绑定上表的新提交和结果树。

| PR | 局部裁决 | 交互实测 |
| --- | --- | --- |
| #126 | PASS 9/10 | watch 遇到扫描锁占用会报告跳过，检查点不推进。定向用例覆盖重新观测、服务端待处理轮次提升、进程内续轮及轮次结束前持锁。 |
| #128 | PASS 9/10 | 状态锁串行化首次建库，扫描锁协调 watch 与服务。两种锁的中断、争用、schema 判断及部分恢复失败后的释放用例通过。未复测断电、人工恢复或不支持硬链接的卷。Dot 另要求在中英文自定义状态目录说明写清硬链接条件。 |
| #129 | PASS 9.5/10 | 争用、刷新后丢弃旧身份及空窗口断言仍在。目标用例及相邻基线用例在同一进程以 race 各通过三次；生产写入期限仍为 200 ms。 |
| #131 | FAIL 7/10 | 两域调用同一指纹函数，但它未区分同一已准入实例移动到另一相对位置的情形。 |

**ACP-INT-R3-F1 · P2 · open。** 来源清单返回后、第二次计算指纹前，将已准入的 ACP 实例目录原地改名。两次指纹相同，清单仍指向旧位置。会话首轮报告 `scan_pending/source_unreadable`，索引变化为 0，下一轮才可搜索。用量首轮只观测一次、导入 0，下一轮导入 1。两条探针证明延迟一轮，未观察到数据丢失。关闭条件为相对位置变化能触发同一轮重观测，两域均在首轮完成导入，逻辑来源键稳定，持久化指纹仅含摘要。根迁移时的删除证明与此处的清单观测时序分别核验。

定向验证使用项目 Go wrapper 和隔离环境。上一轮的真实 ACP 输入未参与本轮；四条产品线仍须在各自最终提交上完成远端 CI、Codex 和 Dot 核对。

在上表四个合并提交上查询 CEv1 局部集成单元，#126、#128、#129 均有范围与交互两项通过，待远端准则，返回 NOT_VERIFIED。#131 范围通过、交互失败，返回 FAILED。随后 #128 在签名提交 `89955716ab4320b2d83af2fa3005fe8741af8883` 补入中英文 README 的 `--state-dir` 硬链接说明，树为 `38de86c35bc21d805c85b3942b2de424bd709237`。锁代码与测试和本轮验证的父提交相同，修订后的文档和远端准则须按新提交核对。

## Round 4 — 2026-12-10

### #131 已准入 ACP 实例改名时的当轮导入

Verdict: PASS

Completion gate: NOT_VERIFIED

**ACP-INT-R3-F1 已关闭。** 独立评审 `v0100-acp-pr131-relocation-rereview-04`，Claude Code，实际 Claude Fable 5.2，评分 9/10。开发由 Codex 执行。评审参考了既有 PR 意见和主控近期消息，并独立通过正常候选、旧指纹变异及命令入口探针验证结论。

清单返回后、指纹第二次采集前改名时，候选对 usage 和 session 都能在同一轮重新取得清单并导入。新用例重复 8 次通过。session 用例走 watch 命令；usage 的仓库用例构造 watch 服务，评审另在临时副本从 watch 命令注入改名，实测首轮观察 2 次、完成并导入 1 条。还原旧指纹后两个域都推迟一轮。另测多根次序和准入名称边界，已导入来源改名后只补扫一次，用量行数和可检索文档数不变。含已准入 ACP 根时旧指纹升级触发一次扫描；仅原生根、空容器或全是不合格项时，新旧指纹一致。持久指纹只含摘要，泄漏变异触发四项回归失败。前两项根删除证明及备用日志回归仍通过。

签名提交 `7cce08255d47dfd52b9ac82568210f5932cb923b` 的父为 `74a6cc0cb28cb04d9a5a64eb5325d6c8697bf7c2`，树为 `e9ebd6b133c8a06a975ff74b45f8b3c3e5ab5177`。生产、CLI 回归及架构三个 blob 分别为 `917265e0e0c984f4bebeb715523cfaea1c992af1`、`c0b58ceb3a6ed84f6862619caa27580c1bde1d87` 和 `a2a9395a92c5a8702f056e492e89061f42b78175`。候选的五包 26 项定向验证通过。CEv1 范围和交互两项通过，远端准则待同一提交的 CI 和双路评审。独立评审范围止于第二次指纹采集，所用输入为隔离的竞态夹具。

### #126 合入后的基线

#126 的提交 `9f05775cf8e12340be9d9e67dc047c3c60e1ef3a` 通过全部九项 GitHub 检查。Dot 对同一提交复核无阻塞，CI 通过后请求的 Codex 评审完成且未提出发现。CEv1 的范围、集成交互、远端三项均通过。正式合并提交为 `dbf253e15bbc1ef4905d8a0b946d3bb4ab61ed9b`，树与送审提交相同。会话树专题同步此基线并应用已验证的无等待夹具补丁后，实际有效源码树与隔离验收树 `4403c40696da4028ee39ce6d23321e0170707ebe` 相同。

| PR | 同步前 | 同步后的签名提交 | 结果树 |
| --- | --- | --- | --- |
| #128 | 89955716 | 2f6662affb3ee94d7b62a6ba1a9fc86975352f36 | e297eabd4d5de4f2d062a158e207139865433db3 |
| #129 | c62f503f | 1182fdbbd941c51d8f6616d479facd7d22e73aba | 68b98e569e59c03cba02132a97f5e3cd30d0da63 |
| #131 | 7cce0825 | 011beca8f453acfc3356ec08fef2727272fdf7ab | 412e53af0b6d8e737af310342fd8dd852f323e0d |

三条分支均已推送；集成交互请求 `v0100-scanround-base-integration-05` 核对新增扫描选轮与锁、竞态回归、ACP 来源观察之间的调用关系。各分支的 CI 和双路远端评审按表中新提交核对。

## Round 5 — 2026-12-10

### #126 基线上三个 PR 的局部集成复评

Verdict: PASS

Completion gate: NOT_VERIFIED

OpenCode 独立复评 `v0100-scanround-base-integration-05` 对上表三个签名提交分别判定 PASS。三方结果保留两侧原有的文件内容和模式，未发现新增阻塞。

- **#128** 本地后续轮次等待前任完成并再次获取已发布的扫描锁；长期服务 worker 保持自己的扫描锁，开库状态锁仍独立。三个精确树上的锁与轮次交接定向用例通过。
- **#129** 两个 SQLite 连接池与刷新事务内同步点建立争用，用例不经过扫描选轮。生产超时、身份门禁及写事务路径未变，先前的 race 结果在此范围内可复用。随后依 Dot 意见，在签名提交 `f08bb7e901e9a5602f7ecdceaf8be7fdcef3e7a4` 更正一行修复记录，树为 `650cc575d1d980a65f0bcd706a9dcb4ac69c32eb`。用例断言首次返回未解决且错误非空；精确超时及随后重新建立连接属于 Darwin 故障诊断。
- **#131** CLI watch 在每个域内重新观测改名后的来源，获取维护锁后才写入，锁忙时保留待确认的指纹。常规与服务后续轮次均重新发现来源，并在删除提交前重验。根改名、稳定问题、失败根隔离及实例出现/消失的定向用例通过。两域分别采集快照。

局部单元的范围和交互准则均已通过；#129 的一行说明修订已另行绑定新树。三条 PR 的远端准则均待各自当前提交的 CI、Codex 与 Dot 结果。本轮不作版本总装配裁决。

## Round 6 — 2026-12-10

### 读取计量修复与 ACP 来源的预合并

Verdict: PASS

Completion gate: NOT_VERIFIED

OpenCode 独立复评 `v0100-read-bytes-acp-merge-interactions-01`。修复分支 `505c5d0549eda4ec005f85285b64b80ab06498e8` 和 #131 的 `011beca8f453acfc3356ec08fef2727272fdf7ab` 从共同基线 `c0ffcb2c` 三方合成，结果树为 `d02f26d1b0b2564c00e321dc20076f8c7d48b189`。两侧的净改动均保留。相对 #131，差异限于 9 个生产文件、3 个测试文件和 3 个文档文件。

两域按实际读取的字节计量；仅探测失败根中的备用日志不计流量，实际选中、用于恢复或作证据的流进入计量。根改名后逻辑键保持稳定，实际回读计入一次，随后稳定归零。单域回执可早于整轮结束；批次后的收尾重读计入 `scan.end`。一致副本追加为 1,336 字节，恢复与证据流为 5,364 字节 / 24 次。14 项定向用例、2 项 CLI 契约及窄范围 race 通过，归档后的任务链接与中文锚点有效。独立审计已通过的标准快照数值属于当时 runner-09 的精确候选。本轮未重跑真实快照。待 ACP 合入后按实际结果树核对适用性，再办理计量修复自己的 PR 与远端检查。

### 原子锁发布合入后的基线

#128 的 `2f6662af` 通过九项 CI，当前提交上的 Codex 与 Dot 评审均无待修项，局部集成三项准则已通过。合并提交为 `422494955a68dee799a1ccefab0a9df0fa826094`。#129 与 #131 均已将该提交作为第二父提交。#129 新 head 为 `2057565d223651f9e924ce4991f3bb4805a472a0`，树为 `54d6585676bf024f9b380953a9b9840e49fb179a`。#131 新 head 为 `3ff2dc5dcf1799e15f72567aad5e87a2870b747d`，树为 `81843fcd5c320d92d0b999c39f4cda4c177be97e`。读取计量修复与新 #131 的预合成树为 `fc0baf6854043e433aa67185a93f4b093d10b20d`。新增锁交互在这些树上另行复核，两条 PR 的远端准则按各自新 head 计。

### #131 的健康 ACP 来源与不可读原生根

**ACP-PR131-P2-4878758704 · 待独立复评。** 在 `3ff2dc5d` 的九项 CI 全部通过后，Codex 指出一次失败的原生根探测会提前结束日志选择。只有健康 ACP 摘要列出的两条合成会话分别使用主日志和备用日志；针对原版执行新增回归时，两条用量结果均为 `0 0`，会话均不可搜索，两域均标记失败。此前的用例未覆盖该组合。[远端发现](https://github.com/kitdine/agent-deck/pull/131#discussion_r4878758704)

修订候选仅涉及 `internal/ingest/antigravity.go`（blob `2ec29e8dc310912c17a00c18a6d82313bef5f655`）与 `internal/scanruntime/antigravity_acp_test.go`（blob `1ab8d622f35d01cf6147f9f73310187942074a95`）。同一用例在修订稿上通过，两条健康会话各导入一个事件并可搜索。已见原生摘要或确实打开了同 ID 原生日志的对照会话仍受保守处理，之前已发布的事实仍可读取；不可读根在两个域均有告警，整个清单的覆盖仍为部分。六包中的 17 个定向顶层用例通过 race。这些结果属于本次故障的合成夹具；锁发布交互复核与冻结快照的真实读取计量各有独立的证据范围。

## Round 7 — 2026-12-10

### #131 原生根不可读时的 ACP 来源选择

Verdict: PASS

Completion gate: NOT_VERIFIED

**ACP-PR131-P2-4878758704 已关闭。** 独立冷复评使用 Codex Astra high，10/10，限此项。评审者核对上一节的两个 blob，经 `ScopeBoth` 扫描后从两份已提交的数据库分别查询用量、搜索与覆盖。四项定向 race 测试通过。三个私有对照分别验证了回归断言能分辨哪种错误：

| 对照 | 检出的行为 |
| --- | --- |
| 还原修复前逻辑 | 健康 ACP 主、备用日志各自的一个事件与 7 个输入 token 都变为零；两条会话都不能搜索。 |
| 忽略可读原生摘要已列出该会话 | 带有已知原生贡献的对照会话被误导入。 |
| 忽略同 ID 的可读原生日志 | 后续原生根有证据时仍误导入了 ACP 副本。 |

当一次失败探测没有证明原生贡献时，选择继续考察其余根；已获准来源的错误及选中日志后的复核沿用既有规则。两域的根级告警、整体部分覆盖和先前已导入的事件及会话正文均保留。此次未采集新的真实读量。

签名提交 `87857cd52ee7d1b2d6fabfe098ef52f8a62a31a5` 的父提交为 `3ff2dc5d`，树为 `9e25d7b17093842b0763b24c440a20ab45590018`。已推送并在原 P2 讨论回复实测结果后关闭讨论。新 head 的 CEv1 集成范围准则已通过；同提交的远端检查与双路评审，以及 `42249495` 锁发布的组合复核仍待完成。与读取计量修复 `505c5d05` 无文本冲突的预合成树已更新为 `7602b4650ea73e9fb3f8716e443c12514916f3d5`，留给原 OpenCode 连接恢复后核对具体交互。

## Round 8 — 2026-12-10

### 当前 main 上的锁发布与来源交互

Verdict: PASS

Completion gate: NOT_VERIFIED

独立复评使用原 OpenCode 连接、Sol xhigh。核对清单 54/54，限本表三个组合。当前 main 为 `3589ca638c6cccd6f75569861c4b951bfe588d7f`；相对锁发布合入后的 `42249495`，仅新增封存语料脚本及其项目规则。复评使用私有合成 HOME、状态目录和项目 Go 测试入口，没有读取真实语料。

| 组合与实测树 | 独立结果 |
| --- | --- |
| #129 · `040523eebb3abb415a7d068bba24bbd52ca242d0` | 锁发布、互斥、开库迁移门禁、选轮 7/7；StatusLine 身份写入争用 race 1/1，均退出 0。两个连接池产生的争用、持锁时返回未解决及旧身份被丢弃均符合原契约。 |
| #131 · `375bc08d0065b830709dabda51e1b0dd2d44db5d` | 两域来源发现、后续轮次、watch 改名、会话重建及隐私用例 8/8。额外 CLI 探针 1/1，扫描锁被占用时两域 rebuild 均保留旧事实；释放后可从改名根读到新增记录。均退出 0。 |
| #131 修复头 `87857cd5` 与读取计量修复 `505c5d05` · `7602b4650ea73e9fb3f8716e443c12514916f3d5` | 读量、失败根隔离与发布重试 8/8。额外探针首次因夹具目录缺失退出 1，修好夹具后 1/1：原生根探测失败、两域使用所选 ACP 主日志及备用日志时共读 780 字节，稳定复扫为零。这些数值仅对应合成输入。 |

有效运行共通过 26 个顶层用例、15 个子用例，无跳过。锁的临时文件完整写入后才发布最终名称；失败与并发场景不暴露半写令牌。ACP 路径的探测与实际记录流的计量边界分别核对。原 runner-09 的真实快照数值保留原候选身份。

主控以同一 main 为第二父提交签名更新并推送两条 PR。#129 head `dbe2400c4abe4cfb8b45109499b0fbabefef7749`、#131 head `aece14f824be15126acf8107215bff124b26538f` 的树分别与上表对应的受测树相等。两者 CEv1 的范围与交互均通过，remote 待各自新提交的 CI、Codex 与 Dot 回执。读取计量修复与新 #131 的预合成树为 `b9a4cf1e16542a406ebfc88ee393aab8d82b3a87`；相对受测 `7602b465` 的增量逐项等于 #132 的两个路径。正式合入后还须核对实际结果。本轮不作整版装配结论。

### #129 合入与 #131 基线更新

#129 的九项 CI 通过。Dot 在 `dbe2400c4abe4cfb8b45109499b0fbabefef7749` 上复核无阻塞项，Codex 的手动评审在同一提交完成且无发现，GitHub 回执为 [7610738073](https://github.com/kitdine/agent-deck/pull/129#issuecomment-7610738073)，未解决讨论为零。CEv1 局部集成的范围、交互与远端验证三项均通过。合并提交 `67c9b93d8ae3a82eb790dcf2e4c493453df3a694` 的树等于已验树 `040523eebb3abb415a7d068bba24bbd52ca242d0`。

#131 以该合并提交为第二父提交更新至 `166f048efa43e6431d6e65dd2634fa6dcbb3d269`，树为 `8bd149e302b2a2e526c390879d10d6dda64cdd1d`。相对第一父提交仅引入 #129 的额度争用测试与修复记录，两份文件均与新 main 相同。此次组合的独立交互复核与当前 head 的远端检查另行记录。

## Round 9 — #131 合入 #129 基线后的交互

Verdict: PASS

Completion gate: VERIFIED

局部范围 PASS，集成交互 PASS。OpenCode 独立复核 `166f048efa43e6431d6e65dd2634fa6dcbb3d269`（树 `8bd149e302b2a2e526c390879d10d6dda64cdd1d`）。相对 ACP 父提交只引入两个与 main 相同的文件，重算三方合成结果吻合。额度包依赖本 PR 改过的 platform 包，因此在该树上以项目 wrapper 对订阅基线与 StatusLine 刷新争用两项执行 race，各跑三次。六次均通过，十五个子用例通过，无跳过，包耗时 68.247 秒。争用仍产生未解决写入，刷新提交后丢弃旧身份，窗口为空。

额度刷新锁与扫描维护锁各自独立。ACP 两域的生产路径、测试和输入与第 8 轮受测树相同，沿用八项用例与一项持锁重建 CLI 见证。`505c5d05` 叠加后的预合成树为 `6c36fc397b7bcfd4d197fac7b8f9037b6a4729d1`，本轮没有新实测语料读量。主控核对合并对象与定向执行回执后，CEv1 对当前候选给出范围和交互两项通过。Dot 在该提交上无新增阻塞发现；其余远端要求按本次提交完成后记录。

### 小组件实机验收排期 · 2026-12-10

用户决定「小组件留待rc 验收」。在实际 RC 候选上核对桌面与通知中心卡面、旧配置与编辑器、VoiceOver 及 App 发布至卡面的同代数值。开发期的 Swift 测试、App 本身的验收、会话树对账及其他成员按各自依赖推进。RC 前的实卡暂缓不计为通过。会话树的对照卡轮次已释放验收 Mac，本轮没有卡片变更。

#131 在 `166f048efa43e6431d6e65dd2634fa6dcbb3d269` 上通过 9 项检查，Codex 的手动评审无发现，Dot 无阻塞项，开放讨论为零。CEv1 局部集成返回 VERIFIED 3/3。合并提交 `0887b18ab6328f822761b0ed00cb5736fad8e076` 的树等于受测树 `8bd149e302b2a2e526c390879d10d6dda64cdd1d`。

读取计量分支基于该实际合并提交更新为 `ed179a5b793134fc394ee574e849260445c56a53`，树与第 9 轮预合成结果 `6c36fc397b7bcfd4d197fac7b8f9037b6a4729d1` 一致。其单独的修复门禁 3/3 通过，已开 [PR #133](https://github.com/kitdine/agent-deck/pull/133)。合成 780 字节和原 runner-09 的读量各自绑定当时的输入。

会话树任务 4 按用户批准的预 RC 范围通过并提交 `c733ad30`。单根真实输入的界面和 CLI 数值相符。两份合成输入及正常刷新也已有独立实际结果：同一 App 由 1 会话/1 项目变为 2 会话/2 项目。Beads `ad-session-tree-app-refresh-data` 继续跟踪代表性未知根与来源覆盖缺口的原生数据验证。小组件实卡仍留待 RC。

### 会话树专题的实际基线整合 · 待独立复核

任务 5 的内容及记录已用签名提交 `7c4f00158fedab7918d54e01f5ca2c945c5aeefc` 推送，提交态门禁 3/3。任务 1、2、3、调整后的预 RC 任务 4、任务 5 的证据分别在各自交付边界返回 VERIFIED。原实际 Widget 失败和非阻塞的原生数据覆盖记录保留。

将 main `0887b18ab6328f822761b0ed00cb5736fad8e076` 合入会话树候选时，共同基线为 `dbf253e15bbc1ef4905d8a0b946d3bb4ab61ed9b`。两个父边的文件交集只有稳定 CLI 设计和手册。实际冲突是设计的 frontmatter 和相邻版本行，以及手册更新日期。解决后暂存树为 `c97f66658b3bfee327404d2176b7a5fded108925`。设计取版本 48，两份文档的更新日期均取 2026-12-10。主控已逐字核对 48 行来自专题、47 行来自 main，顺序为 48、47、46。两条产品线的消费者交互和暂存树上的检查交独立集成评审。

## Round 10 — 2026-12-11 · 会话树专题与 main

Verdict: FAIL

Completion gate: FAILED

源专题裁决 PASS。受评提交 `7c4f00158fedab7918d54e01f5ca2c945c5aeefc`，树 `9f399a9ea547fad6e06a0c1ae7afc3ae4947155b`。五项任务的证据在当前预 RC 范围内适用，产品、测试与 golden 与完整验收树一致。App 数据覆盖工单和 RC 实卡验收沿用各自的边界。

集成裁决 FAIL。以 main `0887b18ab6328f822761b0ed00cb5736fad8e076` 为第二父的暂存树为 `c97f66658b3bfee327404d2176b7a5fded108925`。两份文档保留两侧正文、版本 48 和 47 原行及手册日期。相对于两个父提交的文档检查和差异空白检查均通过，四个 Go 包的十项定向用例通过。ACP 与 Codex 共存的合成 CLI 探针在普通扫描和两域重建后保留 Codex 单根 208 tokens、ACP 一笔和原有行结构。

**V0100-ASSEMBLE-R10-F1 · P2 · open**。Codex 新响应在首轮已计入，下一轮追加对应旧式记录后，仍是一笔 100 input tokens，证据形态变成 dual。合成探针返回 updated=1、replaced=0、source_resets=0、imported=0。已发布的扫描计数契约要求 replaced 包含 updated 所计的事件，故应为 1。定向断言退出 1。修复应按已发布口径统一事实补全、实际事件变化和整源重读的计数，保留跨扫描配对回归，不重复累加同一个事件。后续按新候选复核。

**R10 修订候选。** Claude Opus 5.5 在响应账本的事件更新分支同步增加 updated 和 replaced；整源重读仍按来源另计。新增 Service.Scan 回归先导入一条原生响应，再跨轮追加旧式配对，随后做无改动复扫及独立新增。旧树在追加时实得 0/1/0/0（imported/updated/replaced/source_resets），期望 0/1/1/0，退出 1。修订后使用私有合成环境，usage 包通过（380.549 秒），scanruntime 包通过（398.407 秒），CLI 控制链定向测试通过（12.944 秒）。旧 parser 重读和 tail-read 两项用例区分事件更新与整源重读，原有 token、读量、归属或游标断言按各自范围保留。相对旧暂存树仅两份 Go 文件变化，差异 SHA-256 为 `539d97c71f6fff253236a55061e50882a2e14776e12549a62c3a2c683dd2a36a`。主控冻结新合成树 `f4217dc99b5a0347ce5a7221b0d7ad0d5d3db0f9` 供独立复评。

## Round 11 — 2026-12-11 · 会话树跨轮配对计数

Verdict: PASS

Completion gate: NOT_VERIFIED

OpenCode（openai/gpt-6.2-sol，xhigh）独立复核实际合成树 `f4217dc99b5a0347ce5a7221b0d7ad0d5d3db0f9`。专题父提交 `7c4f00158fedab7918d54e01f5ca2c945c5aeefc`，main 父提交 `0887b18ab6328f822761b0ed00cb5736fad8e076`。集成范围和交互准则通过，远端准则留待该 PR 提交的 CI 和双路评审。

**V0100-ASSEMBLE-R10-F1 · closed**。同一事件的事实补全、行字段修改及归属迁移均只计一次 updated 和 replaced。跨轮 native/legacy 配对的二次扫描实得 imported=0、updated=1、replaced=1、source_resets=0，事件键和 100/10/5 tokens 保持一致，配对变为 dual。稳定复扫不计，独立新增只计 imported；符合条件的整源重读仍另计一次。回归用例在 R10 树配新断言时确实失败。R10 记录的修订候选整包和定向 CLI 结果可复用。版本历史 48、47 分别匹配两侧原文。当前结果不扩展真实语料对账范围，WidgetKit 实机仍在 RC。

签名合并提交 `7982c655c7f5acc9c8b1d3edeafdbd2c79ed8587` 的树、专题父提交、main 父提交均与 R11 核对值一致。提交态专题门禁 VERIFIED 3/3，局部整合的范围和交互均通过。已开 [PR #134](https://github.com/kitdine/agent-deck/pull/134)；合入前按该 head 的必需 CI、Codex 和 Dot 评审核对远端准则。

### 读取计量合入 main · 2026-12-11

[PR #133](https://github.com/kitdine/agent-deck/pull/133) 在 `ed179a5b793134fc394ee574e849260445c56a53` 上九项 CI 全部通过，Dot 未发现阻塞问题，手动请求的 Codex 评审无发现，未解决讨论为零。[Codex 回执](https://github.com/kitdine/agent-deck/pull/133#issuecomment-7615519689)

修复门禁与局部集成门禁各 3/3 通过。实际 main 合并提交 `1d5eb399b2e88005e3f13f761b1c083df6a2748f` 的树 `6c36fc397b7bcfd4d197fac7b8f9037b6a4729d1` 与受评提交相同，`ad-0zhl` 已关闭。会话树 PR #134 原 head `7982c655` 与此 main 试合无文本冲突，预合成树为 `c674dfacfb4e33fd7d52d41c0204ee7cbd8c3325`；双方均修改过 `internal/session/session.go` 和 `internal/usage/usage.go`。待用量概览告警修复交回，再对包含该修复的实际整合树核对交互及远端 CI、评审。

## Round 12 — 2026-12-11 · 会话树用量概览的覆盖告警

Verdict: FAIL

Completion gate: FAILED

Dot 在 PR #134 提交 `7982c655c7f5acc9c8b1d3edeafdbd2c79ed8587` 提出 P2。主控已核对 Claude 修复者的有效失败回执：不可计量的冲突占位被过滤后，概览未展示告警；可计量但归属不定或部分压缩配对的响应，在增量首轮或缓存命中时也会丢掉告警。

**V0100-ASSEMBLE-R12-F1 · P2 · open**。概览应在全量、增量首轮和缓存命中时给出一致的范围告警，不可计量的占位不增加事件、token、根数或金额。新增回归以另一条独立根作对照。原 head 加新测试在三种合成形态上均出现断言失败。修复后定向测试与 usage 整包通过（326.033 秒）；desktop 定向范围通过（62.132 秒）；CLI 定向范围通过（77.559 秒）。三个分别破坏完整读取、缓存告警传递及不可计量条目保留的变异均被测试捕获。

修复对原 head 的内容树为 `41339ebc52895406ca894eabc8020471725e323c`。与最新 main `1d5eb399b2e88005e3f13f761b1c083df6a2748f` 的预合成树为 `87ae743bd6ea14cbef0bb4cb68b41b59490e5757`；相对无此修复的合成结果 `c674dfacfb4e33fd7d52d41c0204ee7cbd8c3325` 仅修改四个 Go 文件。旧缓存升级、复用的测试范围及与主线读取量计数的交互须由独立复评确认。

## Round 13 — 2026-12-11 · 用量告警的桌面缓存升级

Verdict: FAIL

Completion gate: FAILED

OpenCode 独立复核 `7982c655` 上的修复树 `41339ebc52895406ca894eabc8020471725e323c` 和叠加 main `1d5eb399` 后的固定树 `87ae743bd6ea14cbef0bb4cb68b41b59490e5757`。补丁范围与 #133 读取计量交互通过。定向检查 16 项通过，无跳过。真实 v8 用量分区升级至 v9、稳定命中、事实变化后告警出现与消失、坏数据回退和时间窗筛选均有合成证据。

**V0100-ASSEMBLE-R12-F1 · P2 · open**。旧 head 实际生成用量分区与两层桌面缓存，在相同的合成库、索引和时点换用修复版，两个候选的跨版本探针均退出 1。旧 v1 派生缓存的算法版本仍为 3，旧 v2 serving 文件的内容版本仍为 2。它们在读取或发布重试时可绕过已修好的分区，返回没有冲突提示的概览。usage stats 与分区回退读取能正确报告冲突，只计入独立对照事件的 80 tokens。修复须让仍缺告警的旧桌面缓存失效，再验证两条正常读取和重发路径、新缓存稳定命中及原公开 wire 格式、计量口径。该候选未推送。

**R13 修订候选。** 在用量分区的修复之上，Claude 将 v1 派生缓存算法版本从 3 提至 4，v2 serving 文档的内容版本从 2 提至 3，并补充持久的桌面缓存升级回归。公开 wire 版本沿用原值。旧 head 生成的两层缓存均在、仅派生缓存和仅 serving 文件三个合成场景中，调整取样顺序的探针均退出 0，首次可用读取及重发含告警。持久回归在修复前失败，分别撤销两个版本提升时均命中对应失败。修订后 desktop 整包和相关 CLI 定向检查均退出 0。

原 R13 探针在本次修复上仍退出 1。四处告警检查均已得到 true，剩余失败出现在发布器执行后才取样的分区重建断言。新探针将取样移到首个桌面读取和发布之前，并检查只读路径未写缓存、发布时发生重建、后续命中不再重建。本项解释和最终整合树上的实际升级表现交独立复评。修复树 `bb04757e849dd78ce1915495664fca8eae766149`；叠加已合入 #133 的 main 后，送审树 `2b2cac3c6604177ad7ff62de46579d89467208eb`，相对上轮整合树仅三份桌面代码及测试文件变化。

## Round 14 — 2026-12-11 · 桌面缓存升级复评

Verdict: PASS

Completion gate: NOT_VERIFIED

**V0100-ASSEMBLE-R12-F1 · closed**。OpenCode 独立冷复评对会话树修复树 `bb04757e849dd78ce1915495664fca8eae766149` 和合成树 `2b2cac3c6604177ad7ff62de46579d89467208eb` 的范围与交互均判 PASS。用旧提交生成派生算法 3、serving 内容 2 的缓存；两层均在、各自单独存在三种组合的首次读取和只读 bootstrap 均报告冲突，不写回旧文件或分区。发布与重发后保持告警，v1 连续命中、v2 连续读到同一 current 发布，只计 1 笔和 80 input tokens。先运行 serving 发布器也得到正确的当日与后续全量快照。

原探针在修复后仍退出 1；同一条断言在两个模型分区上将发布后的 v9 与 v9 再比较。独立变体仅将基线 SELECT 前移，未改产品调用顺序，退出 0。分别撤销一个缓存版本提升均触发对应失败。最终合成树上的桌面、CLI、用量及扫描运行时检查共通过 38 个顶层测试，无跳过。本地两项集成准则通过，远端准则须由新 head 的 CI、Codex 和 Dot 补足。

修复提交 `83c6703905716306b6a1596fc723e4e89f18f4a4` 与 main 同步提交 `1908edb5659c7cfa59956d8a7e168df757fa5470` 均有有效 SSH 签名。PR head 的实际树为 `2b2cac3c6604177ad7ff62de46579d89467208eb`，与 R14 固定对象完全一致。已推送并在 [PR #134](https://github.com/kitdine/agent-deck/pull/134) 回复 Dot 的 P2。提交态预 RC 专题门禁通过 3/3，集成范围与交互通过，待新 head 的 CI 和两路远端评审。

### 会话树 PR #134 的 race 分片超时 · 2026-12-11

提交 `1908edb5659c7cfa59956d8a7e168df757fa5470` 的 Go race 分片 1 中，`internal/usage` 运行 1800.158 秒达到包级超时，`verify` 随之失败。Homebrew 检查重跑已通过。报警时正在运行投影矩阵的一个子用例；公开栈不足以证明该用例挂起。同一用例所在的定向矩阵在本地原代码上完成。

修复候选 `b6d1ff3e72ff88a2d4868475e47f6e1b3523f3de` 仅改三个用量测试文件，补丁 SHA-256 为 `5ec39f14856a64eb3a2ef3cb82d97c1c609144e5b7d946b2b6a2bf281d8a97fe`。当前 schema 的 Codex 测试夹具只迁移一次，随后从空库快照构造独占可写副本，每个副本生成新的数据库 epoch。保留原用例的断言与迁移覆盖。隔离 Darwin race 对照的四个子用例均通过，包耗时从 43.751 秒降至 23.712 秒。修复后的相关 race 检查通过六个顶层用例和八个子用例，非 race 通过 48 个顶层用例和 131 个子用例，两次均退出 0 且无跳过。提交前复核夹具隔离和覆盖，远端整包结果以修订提交的实际 CI 为准。

## Round 15 — 2026-12-11 · 会话树 CI 测试夹具

Verdict: PASS

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 独立冷复评测试补丁，基线提交 `1908edb5659c7cfa59956d8a7e168df757fa5470`，候选树 `b6d1ff3e72ff88a2d4868475e47f6e1b3523f3de`。三个文件的差异摘要与作者交回一致。只初始化一次迁移后的空 core 库，用 SQLite backup 取得模板。各测试仍通过正常的开库流程使用独立可写副本，生成新 epoch，sessions 库按原路径创建。既有用例的断言和输入保留，依赖真实迁移、恢复、缓存及来源身份的相关用例仍沿用各自夹具。

复评在候选树的私有导出中运行 race 探针。六个并行用例检查 schema、空事件表、WAL、权限、不同库路径和独立 epoch，并确认模板字节保持原样。该命令还覆盖解析器版本重读及会话树一致代际。退出 0，包耗时 76.129 秒。作者的同组 A/B 耗时为 43.751 与 23.712 秒，相关 race 和扩展普通用例均通过。旧提交的整包超时结果保留，改进后的整包和远端评审以新提交的 GitHub 回执为准。

签名提交 `2664d03036cc0e6eb3e50f31e423a3085e6cd83b` 已推送至 [PR #134](https://github.com/kitdine/agent-deck/pull/134)，其树与 R15 候选一致。提交态预 RC 专题准则通过 3/3，集成范围与交互通过。远端准则待同一 head 的整包 CI 及 Codex、Dot 评审。

### 小组件专题的隔离自动化回归 · 2026-12-11

已签名推送的主题候选 `8db4f2fdc9db56e8b83512bf5a51d3e025e10f0f`（树 `9bfdd41370500216195afbf27a01ace7f51d6652`）在 Intel macOS 26.7.4、Xcode 26.4 上验证。受锁构建、沙箱和 app/appex 配置元数据通过。同构建的定向 XCTest 共 117 项通过，零失败、零跳过，其中 WidgetTests 112 项，SharedTests 4 项，AppTests 1 项。22 项专题方法均有明确回执，覆盖同代发布、读数、刷新、种类和尺寸。

完整入口执行到 900 秒被终止（退出 137），主 xcresult 未封存。日志显示 SharedTests 256 项通过，AppTests 121 项通过、4 项失败、1 项未结束。两项同构建定向复现退出 65：Vision 将额度卡标识 Codex 识别为小写；会话焦点测试没有取得 key window，并记录系统 shield。另两项完整入口失败也依赖 key window。待用同一设置对照专题实现前的基线 `69cd417a`。完整运行不计通过；原生系统卡片、编辑器、旧卡原位升级与 VoiceOver 仍安排在 RC。

专题实现前的签名基线 `69cd417a287013bbffa96fee2d70143e0925ae0f` 在同一台 Intel Mac、macOS 26.7.4、Xcode 26.4 上完成四项精确对照，退出 65，0 通过、4 失败、0 跳过。原候选与基线的失败方法和断言文本归一化源路径及行号后相同。两代额度附件显示 Codex，Vision 均在中文浅色 420 pt 的场景识别为小写。另三项均在 key window 前置条件处失败，日志同时出现 shield(2001)。同机对照将四项失败归为专题前已存在的测试失败，尚未确定 shield 的具体系统成因。

原候选的 900 秒退出 137 和未封存 xcresult 保留为中断。日志中最后启动的 `MenuBarPanelTests/testEveryPageShowsItsTextUnclippedInEveryLanguageAppearanceAndWidth` 对 5 页、双语、明暗和两个宽度执行渲染与 OCR，只留下开始记录。单跑该方法以取得实际结果及耗时，其他完整测试的情况仍以原回执和后续适用的 CI 为准。

在同一签名候选上，单独执行先前中断的菜单栏页面矩阵。xcresult 只有该方法，1 通过、0 失败、0 跳过，退出 0。五种页面、双语、明暗和两种宽度共 40 组合完成。方法耗时 164.956 秒，独立测试执行 171.35 秒，App 和 XCTest 构建分别耗时 133.02 秒和 110.33 秒。原完整入口的 900 秒及退出 137 原样保留。现有 117 项定向和单方法 1 项无重复，是否覆盖受影响的自动化范围交独立评审。真实系统小组件验收留 RC。

### 小组件专题预 RC 自动化评审 · 2026-12-11

Claude 独立复核 `8db4f2fdc9db56e8b83512bf5a51d3e025e10f0f`（树 `9bfdd41370500216195afbf27a01ace7f51d6652`），预 RC 受影响自动化范围通过。Widget 目标完整 112 项通过。Shared 目标在完整入口中全部 256 项通过。App 的新 reload 列表断言通过，发布与同代读取、两包 Intent 元数据和沙箱结果足以证明此阶段的专题行为。签名候选的预 RC 自动化门禁通过 3/3。

完整入口仍为执行端 900 秒墙钟预算中断，退出 137，主 xcresult 未封存。被杀前的矩阵只运行约 128 秒，后续单跑约 165 秒完成。四项 App 失败在未包含专题实现的签名基线上同机复现，判定为既有本机测试问题。完整入口未启动的约 276 项 App 方法、两段设置重启及该入口的 Widget 阶段交合成 PR 的确切 CI。真实宿主在 RC 验收，任务 4 仍开放。任务 5 先按已验证行为收口稳定 CLI 设计和手册。

签名提交 `2664d03036cc0e6eb3e50f31e423a3085e6cd83b` 的新远端 `Go race (1)` 仍失败。[Actions 回执](https://github.com/kitdine/agent-deck/actions/runs/48784912054/job/149987493193)显示 macOS 15 arm64、Go 1.26.0，`internal/usage` 在 1800.133 秒命中包级超时。报警时运行的是刚开始约 3 秒的 `TestScanSourceMutationScenarios`。日志未报告数据竞争。该远端失败保留，上一轮测试夹具的局部节省与评审结果继续适用。需要结合两轮日志和精确的测试成本决定只针对 `internal/usage` 的修复。

同一提交 `2664d03036cc0e6eb3e50f31e423a3085e6cd83b` 的分片 0 也失败，属于另一项故障。[该 job](https://github.com/kitdine/agent-deck/actions/runs/48784912054/job/149987493200) 的 `cmd/agentdeck` 在 2563.447 秒退出失败。仅 `TestAntigravityACPUnreadableRootWarningsDoctorWatchAndPrivacy/permission_denied` 的 watch 输出为空，导致 NDJSON 解码失败。普通文件子用例与前一项 ACP 端到端用例通过。测试在空状态目录启动 watch，并用 5 秒 context 等待输出，需核实是首轮初始化所用时间还是产品漏发事件。当前两个分片失败，verify 汇总同步失败。

### PR #134 双分片修订送审 · 2026-12-11

OpenCode Sol high 在提交 `2664d03036cc0e6eb3e50f31e423a3085e6cd83b` 上交回三文件修订，固定树为 `242e55da042376ca03a70a6f2d98064245cf74b4`，二进制差异 SHA-256 为 `2ed913fb9b5bee438c780d24dab4cbebe0be0d80287c3dd0af0c7204818c950d`。两个远端失败仍归该原提交。

- 分片 1 的两次包级超时发生在不同测试。第二次报警点至包尾的定向 race 通过 30 个顶层用例和 12 个子用例，用时 175.109 秒。修订将 `internal/usage` 单独执行并给 40 分钟，其他包沿用现有预算。Darwin ARM64 调度核对覆盖全部 32 包，各执行一次，任一批次失败阻止该分片报告成功。整包耗时待新 head 的 GitHub CI。
- 分片 0 的空 NDJSON 已在原测试本地复现。空库首帧探针达到 5.80 秒，预建空库后为 0.88–1.05 秒。修订在 5 秒 watch 窗口之前创建空库，保留独立临时状态、真实首轮扫描、事件及隐私断言。两种不可读根在 race 下均通过，原失败的子用例另单跑通过。
- 作者的 CI 文档工具及 Go runner 测试分别通过 92 项和 93 项；调度定向、格式和空白检查通过。新 head 的完整 race 与 `verify` 仍待验证。

R16 独立复评请求 `v0100-tree-pr134-race-budget-rereview-16`，Claude Code Opus 5.5 high。Decisions 选择 `fresh_claude_opus55_high`（置信度 0.50）。复评核对精确树、包覆盖、失败传播及 ACP 首轮事件和隐私断言。

## Round 16 — 2026-12-11 · PR #134 双分片 CI 复评

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 在固定树 `242e55da042376ca03a70a6f2d98064245cf74b4` 完成独立复评。32 个实际包在两个分片各执行一次，usage 单独在分片 1，原 wrapper 与 race 参数保留。首次批次失败后 usage 仍执行，任一失败阻止 `verify` 放行。整类 13 项及包清单检查通过。取消分批、吞掉失败、首批失败便中止三个变异均被定向断言拦下。ACP 两个不可读根的独立定向 race 均通过（90.9 秒），预建无指纹的空 core 库仍走真实首轮 watch 扫描，事件和脱敏断言保持。这个用例当前覆盖的是已初始化空库上的首次扫描。

**V0100-ASSEMBLE-R16-F1 · P3 · open**。按第二次 30 分钟报警点和本地 175.109 秒包尾的量级，整包预计约 32–33 分钟。该估算尚无修订 head 整包支持。两次 Actions 同包耗时波动最高见约 24%；以此作敏感性对照，33 分钟可能达到约 41 分钟。40 分钟预算存在间歇性超时风险，限定 `internal/usage` 提至 45 分钟，整包耗时交确切 head 的 CI 实测。

**R17 送审。** 固定树 `e57426bbc8a199887f995a7dcb9d527f3a780060`，相对上轮固定树的两处差异分别是 workflow 预算和定向测试期望。相对基线 `2664d030` 的二进制差异 SHA-256 为 `3d6200458bb28a2f3a0991be3eea17dd0a94f74aac208d80ea82f27f3f19c6d8`。提交前独立复评请求 `v0100-tree-pr134-race-budget-rereview-17`，Claude Code Opus 5.5 high。Decisions gpt-6-luna 选择 `fresh_claude_opus55_high`（置信度 0.76）。

## Round 17 — 2026-12-11 · PR #134 usage 包预算复评

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷复评固定树 `e57426bbc8a199887f995a7dcb9d527f3a780060`，基线 `2664d03036cc0e6eb3e50f31e423a3085e6cd83b`，二进制差异 SHA-256 为 `3d6200458bb28a2f3a0991be3eea17dd0a94f74aac208d80ea82f27f3f19c6d8`。

**V0100-ASSEMBLE-R16-F1 · closed**。预算与测试期望同步到 45 分钟，较约 41 分钟的波动对照多约 4 分钟。相对 R16 仅两行修改。ACP 文件字节相同；R16 的真实包集合、失败传播、三项变异与两案定向 race 证据继续适用。R17 私有导出上的五项调度与 `verify` 定向断言退出 0。独立变异回到 40 分钟、恢复默认、合并批次、吞掉 usage 失败和改为 50 分钟均退出 1，并命中对应断言。

主控取回最新远端，head 仍为 `2664d030`，包含当前 `main` 的 `1d5eb399b2e88005e3f13f761b1c083df6a2748f`。远端两项 race、`verify` 及评审以修订提交为准。

签名提交 `2299c2d58cb1451480093ffb81adebce24c5d71b` 已推送至 [PR #134](https://github.com/kitdine/agent-deck/pull/134)。提交树 `e57426bbc8a199887f995a7dcb9d527f3a780060` 与 R17 相同，GitHub 确认当前 head 包含 main。提交态预 RC 专题门禁通过 3/3，集成的范围与交互通过，远端整包 CI、Codex 与 Dot 评审尚待确认。原提交 `2664d030` 的两个失败回执仍归各自的远端检查。

### 小组件预 RC 稳定契约交付 · 2026-12-11

小组件两份 CLI 规格及专题记录经 R3 独立复评和四项 L0 检查，已签名推送 `3d7a77d913c649f167072e787fec45452e947c74` 至 `t3/macos-widget-readability`。核对提交树 `dc6ca946fde0a988a18f7a95263aa7d0ecefb521` 和三文件差异 `ddc924492f77be5ada5e6ace6e0eb61e9da7cb4f738e58cabccb37600a11c13b`，预 RC 文档工作单的提交态门禁通过 3/3。CLI 设计暂列 v49，实际整合需保留 ACP v47 和会话树 v48 原行。任务 4 的真实 WidgetKit 宿主，任务 5 的完整实测复核，以及最后合成 PR 的 CI 继续按原准则验收。

### PR #134 的托管执行器排队取消 · 2026-12-11

提交 `2299c2d58cb1451480093ffb81adebce24c5d71b` 的 [cask-real-brew](https://github.com/kitdine/agent-deck/actions/runs/48807589496/job/150062044653) 和 [go_checks](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150062188724) 均未获分配 macOS arm64 执行器。GitHub 标注容量限制，两项均无执行日志。依赖 go_checks 的两个 race 分片被跳过。[verify](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150072173637) 读到 `GO_CHECKS_RESULT=abandoned`、`RACE_RESULT=skipped`，按门禁退出 1。当前提交的整包 race 耗时仍无观测。

GitHub 接受了 cask-real-brew 的定向重跑。同一 CI workflow 仍有 desktop 作业等待，GitHub 拒绝此时重跑 go_checks（workflow run 已在运行）。待该运行结束后重跑 go_checks 及其依赖的 race 和 verify。现有 PR 监控及远端门禁保持开放。

首轮 workflow 随 desktop 通过而结束。cask-real-brew 的定向重跑 [通过](https://github.com/kitdine/agent-deck/actions/runs/48807589496/job/150073227787)。已确认 PR head 仍为 `2299c2d58cb1451480093ffb81adebce24c5d71b`，包含当前 main。GitHub 此时接受 go_checks 的定向重跑，随后按依赖调度 race 分片和 verify。远端门禁待此次运行的实际结果。

第二次 CI attempt 的 go_checks 与其他五项均通过。提交 `2299c2d58cb1451480093ffb81adebce24c5d71b` 的 [race 分片 0](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150090862536) 和 [race 分片 1](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150090862537) 均因未获 macOS arm64 执行器而取消，测试未启动。[verify](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150100992919) 收到 `GO_CHECKS_RESULT=success`、`RACE_RESULT=abandoned`，退出 1。GitHub 已接受两个分片及 verify 的重跑。本次仍无 45 分钟预算的整包执行证据。

第三次 CI attempt 上，`2299c2d` 的 [race 分片 1](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150102330871) 通过。日志确认 `internal/usage` 单独使用 45 分钟预算，整包用时 1562.250 秒。[分片 0](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150102330519) 因未获 macOS arm64 执行器取消，[verify](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150156152241) 因此仍失败，日志明确记录 `RACE_SHARD_1=success`。工作流结束后，GitHub 已按用户指示接受仅重跑分片 0，`verify` 随依赖重新汇总。远端门禁继续等待其结果及所需评审。

### PR #134 的 CI 和远端复核 · 2026-12-11

新一轮检查在 `2299c2d58cb1451480093ffb81adebce24c5d71b` 上九项全绿。取回的 `origin/main` 仍为 `1d5eb399b2e88005e3f13f761b1c083df6a2748f`，已包含在 head。[分片 0](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150157588938) 的 `cmd/agentdeck` race 用时 2165.000 秒，[分片 1](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150157591500) 的 `internal/usage` 用时 1562.250 秒，45 分钟预算在日志中可见。[verify](https://github.com/kitdine/agent-deck/actions/runs/48807589472/job/150213147158) 通过。

Dot 的 `PRR_kwDOTe7lus8AAAABd49Qvg` 针对该精确 head，确认 CI/测试增量没有新增阻塞。GitHub 无未解决讨论。CI 转绿后于 18:43:33 UTC 发出 `@codex review`（`IC_kwDOTe7lus8AAAABxtgKXw`），机器人摘要 `IC_kwDOTe7lus8AAAABxtgiHA` 已将该 SHA 的代码评审标为 running。集成远端准则待其完成结果。

### 会话树合入 main · 2026-12-11

[手动 Codex 评审回执](https://github.com/kitdine/agent-deck/pull/134#issuecomment-7631084555)与[评审摘要](https://github.com/kitdine/agent-deck/pull/134#issuecomment-7631020572)均对应 `2299c2d58cb1451480093ffb81adebce24c5d71b`。摘要确认无发现和无未解决发现。该 head 九项 CI 全绿，Dot 精确 head 评审无新增阻塞，开放讨论为零。CEv1 集成准则 3/3 VERIFIED。

[PR #134](https://github.com/kitdine/agent-deck/pull/134) 使用 merge commit 合入。实际 `main` 提交为 `6355a28b1fab1dd8ca07c5d093ea32c8bcadce1b`，第一父 `1d5eb399b2e88005e3f13f761b1c083df6a2748f`，第二父为精确受审的 PR head。实际结果树 `e57426bbc8a199887f995a7dcb9d527f3a780060` 与 R17 逐字节一致。合并结果的独立 ContentState 通过范围、交互和远端准则 3/3，主工作区已快进同步。v0.10.0 已合入 7/10 个成员，计价实现的会话树基线依赖已满足；会话树 App 余项由 `ad-session-tree-app-refresh-data` 跟踪，WidgetKit 实机范围留在 RC。

### 小组件预 RC 组合候选 · 2026-12-11

主控以专题签名提交 `3d7a77d913c649f167072e787fec45452e947c74` 为第一父、会话树合入后的 main `6355a28b1fab1dd8ca07c5d093ea32c8bcadce1b` 为第二父，完成两份 CLI 稳定规格的三方冲突解决。源、目标路径交集仅 `cli-design.md` 与 `cli-manual.md`。设计历史中的 49、48、47 三行均与各自父提交逐字节相同。固定暂存树 `9a7fd914d44bf1b35a9befc4e0966584c128a34c`，相对 main 二进制差异 SHA-256 `130d26cae1f29b8d6b872303cb70045beef8f94002879eb4498418d56a064630`，两父差异空白检查通过。独立复评核范围、规格冲突及会话树用量发布和小组件读取交互。两项预 RC 专题证据按各自原提交保留，合成 PR CI 与 RC 真实宿主仍有各自准则。

送审 `v0100-widget-post-tree-integration-review-18`，独立 Claude Code Opus 5.5 high；Decisions gpt-6-luna `v0100_widget_pre_rc_integration_review=fresh_claude_opus55_high`（置信度 0.48），两处冲突限定在稳定规格，采用既有的一档原生设置。

### 计价在会话树合入后的基线 · 2026-12-11

任务 #1 的原未提交五文件保留，确切 R1 内容在 main `6355a28` 上合成至树 `443b0c482e445b94f7fb4622257fc90185c3ca67`。已派 `v0100-pricing-identity-r1-repair-after-tree-01` 由 OpenCode Sol high 在 T3 独立工作树修复。任务 #6 的现有候选固定树 `4a7fd02e4701678ef7523559df87f4fb9da00e79`，基线 `fe82b2f9`，差异 SHA-256 `e7b2f5df3948d8e55e088397c71ed6c5832ba6d2c26231cdab8cb19b2cfb64cd`。只读试合到 `6355a28` 通过，得到树 `98ebc64e8ffe3e2510f733fc628795fa0654708a`。两项都涉及 `internal/usage/usage.go`，先收敛 #1，再以届时实际基线接续 #6 的实现复评。R1 的原有处置逐项保留。

## Round 18 — 2026-12-11 · 小组件与会话树预 RC 合成评审

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 独立评审合成树 `9a7fd914d44bf1b35a9befc4e0966584c128a34c`。范围和实际交互通过：双方独有文件逐个比较均与对应父提交相同，交集只在两份稳定规格，49、48、47 历史条目和 RC 边界完整。Magnitude 从 `session_scope_summary` 读取根计数并按其变化请求刷新，XL 对比卡按同次发布读用量和计价；桌面缓存版本变化沿用该刷新机制。沙箱、原型 232 项、CI 工具、spec 读取定向用例通过。

**V0100-ASSEMBLE-R18-F1 · P2 · open**。小组件第一父已包含的 `usage-readability.md` Round 1 有失败裁决但缺门禁字段。固定候选相对实际 main 的 CI 文档检查退出 1，按旧合并基点核对第一父也复现。该 R1 精确内容状态 `18c5e99b…` 有历史 CEv1 fail 证据（Magnitude、Rhythm），Beads 回执明确为 FAILED，R2 仍为 VERIFIED。主控在原双亲的合成候选内补录这一行，单记录验证通过。

**R19 送审。** 新固定树 `6855f5db51cf1cdba12ea676e129da11b133be1b`，相对 main 的二进制差异 SHA-256 为 `cfb78238e9b0ff5a299e4844d1081d1aeb180709a7c59c2d02a1bc2c7e140ea0`，相对 R18 仅一行历史门禁声明。派 `v0100-widget-document-gate-rereview-19`。Decisions gpt-6-luna 倾向 Codex GPT-6.3 Astra high（0.46）；实际选 Claude Code Opus 5.5 high 的新冷会话，和小修作者 Codex 独立。复核仅限历史字段与实际 PR 基线的文档门禁，复用 R18 的合成范围与交互证据。

## Round 19 — 2026-12-11 · 小组件相对主线的文档门禁复评

Verdict: PASS

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 独立冷复评。待审树 `6855f5db51cf1cdba12ea676e129da11b133be1b`，两父 `3d7a77d913c649f167072e787fec45452e947c74` 与 `6355a28b1fab1dd8ca07c5d093ea32c8bcadce1b`。相对 main 的二进制差异 SHA-256 为 `cfb78238e9b0ff5a299e4844d1081d1aeb180709a7c59c2d02a1bc2c7e140ea0`。源暂存内容与固定树一致。

**V0100-ASSEMBLE-R18-F1 · closed**。只在原用量卡 Round 1 补 `Completion gate: FAILED`，符合当时 Magnitude 与 Rhythm 的原始 CEv1 fail 证据和 Beads 回执。Round 2 的通过结论保留。用私有副本构造同树同父的探针提交，相对 main 跑 `check-docs.py` 退出 0；原 R18 树按相同口径退出 1。单记录检查退出 0。评审过程刷新了源 index 缓存，随后核对暂存树未变。

R18 的范围和功能交互仍适用。两个临近版本的规格历史、6 种卡和 17 个组合、会话根数刷新与 XL 使用同代发布的规则均经本地评审。本轮准许签名合成提交并开确切 PR CI。远端结果与真实 WidgetKit RC 承诺维持各自边界，任务 4/5 的完整验收仍开放。

签名合成提交 `1210fc38bb7730ea67544d87ce2f3624a829efe6` 已推送并开 [PR #135](https://github.com/kitdine/agent-deck/pull/135)。GitHub 当前 head 是该提交且含 main `6355a28b1fab1dd8ca07c5d093ea32c8bcadce1b`，实际提交树 `6855f5db51cf1cdba12ea676e129da11b133be1b` 与 R19 一致。提交态集成的范围和交互两项已通过，唯一缺少远端准则。待该 head 的 CI、Codex 与 Dot，任务 4/5 的真实宿主及完整收口继续排在 RC。

### 计价身份表交付与价目表时效接续 · 2026-12-11

任务 #1 的 Codex GPT-6.3 Astra high 独立复评关闭 PIT-R1-F1 至 F4。五文件固定树 `313124918d6e34e88fe07e381e3e35bd7fa2824b`，在签名交付 `c0dde6e9da4e53417d104a2d7543e7838ce7410b` 中保持同一差异指纹。该提交以当前 main 和已发布计价设计为父，推送到 `t3/codex-auto-review-pricing-design`，提交态工作单通过 5/5。原 R1 草稿仍在其工作区。任务 #6 以交付提交为基线，原候选三方试合成功，固定树 `bcd3911d44302fa6c88a60176c2becc2c2fb6a69`，差异 SHA-256 `bdf5aca11db5d925765228ff0d1683a24eb8610d795c3cabd55e0e729a68d33f`。派 `v0100-pricing-catalog-freshness-r1-after-identity-01`，沿用已完成 #1 的 OpenCode Sol high 工作区、连接和上下文。Decisions `v0100_pricing_catalog_freshness_r1_repair=resume_opencode_sol_high`（1.00）。

### PR #135 首轮托管执行器排队中断 · 2026-12-11

提交 `1210fc38` 的 [go_checks](https://github.com/kitdine/agent-deck/actions/runs/48863292691/job/150259856375) 因 GitHub macOS arm64 托管执行器容量未分配执行器，启动前取消。文档、portable、classify 与独立 Cask 已通过。[verify](https://github.com/kitdine/agent-deck/actions/runs/48863292691/job/150269311457) 收到 `GO_CHECKS_RESULT=abandoned`、`RACE_RESULT=skipped` 并退出 1。两个分片尚无结果。同一工作流的 desktop 尚未完成，工作流结束后重跑 go_checks 及其依赖作业。精确 head 仍包含当前 main，继续观察远端门禁。

## Round 20 — 2026-12-11 · PR #135 的桌面静态门禁

Verdict: FAIL

Completion gate: FAILED

**V0100-ASSEMBLE-R20-F1 · P2 · open**。签名提交 `1210fc38bb7730ea67544d87ce2f3624a829efe6` 的 desktop 在 GitHub job `150260315160` 通过 Swift 测试、App 构建和沙箱检查，随后 `scripts/check-desktop-refresh-integration.sh:32` 失败。该脚本仍校验旧 15 种配置及旧原生验收措辞，当前两份已审规格写 6 种、17 个组合，且真实宿主仍留 RC。该确切提交的远端 CE 准则登记 FAILED。go_checks 因托管 macOS ARM64 未获分配即取消，两个 race 被跳过，verify 因上游 abandoned 失败。

**R21 送审。** 主控仅更新该静态脚本对稳定规格的 17 组合与双语 RC 门槛校验，保留越界声明的拒绝检查。固定树 `1027f00b298d90fda9945b5adb1a705d42573eac`，相对 `1210fc38` 的二进制差异 SHA-256 为 `c31c5dc0f71a97ac4278fc1ba886545a4904fbce0374ba3d56a54490c2e87503`。本地 `bash -n`、`make check-desktop-refresh-integration`、`git diff --check` 通过。派 `v0100-widget-desktop-guard-rereview-21`，新 Claude Code Opus 5.5 high 冷复评；Decisions gpt-6-luna `v0100_widget_desktop_guard_r21=fresh_claude_opus55_high`（0.72）。修订 head 将重新运行完整远端门禁。

## Round 21 — 2026-12-11 · PR #135 桌面脚本复评

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷复评固定树 `1027f00b298d90fda9945b5adb1a705d42573eac`，基线 `1210fc38bb7730ea67544d87ce2f3624a829efe6`，差异 SHA-256 `c31c5dc0f71a97ac4278fc1ba886545a4904fbce0374ba3d56a54490c2e87503`。唯一变化是静态门禁脚本。

**V0100-ASSEMBLE-R20-F1 · closed**。私有导出的旧脚本配当前规格在第 32 行失败，修订的 `bash -n` 与实际 `make check-desktop-refresh-integration` 退出 0。反向检查证明英文和中文错误数量、缺失任一 RC 句、设计文档提前宣称访问获准、手册提前宣称已渲染的七种写法均能被拦截。原静态拒绝覆盖与刷新、读限检查保留。审查观察到旧阿拉伯数字 15 的手册表述仍在原拒绝模式覆盖范围之外，未构成回归。

R19 历史文档及交互证据仍适用。合入前按修订提交实际 CI、Codex 与 Dot 核对；旧提交的远端失败保留。

签名提交 `c1fcda36a96b5de4f207a71009d4974ef6bd07d6` 已推送到 [PR #135](https://github.com/kitdine/agent-deck/pull/135)。GitHub 确认新 head 含当前 main；确切树 `1027f00b298d90fda9945b5adb1a705d42573eac`，提交态范围与交互均通过，唯一待验证的是新 head 的远端准则。原 `1210fc38` 的静态门禁失败保留在该提交。现有监控继续。

### 价目表时效 task #6 交付 · 2026-12-11

PCF-R1-F1–F4 独立复评关闭，签名提交 `3494b00ca5ee794dba8c72eda15228fee039caa7` 已推送 `t3/codex-auto-review-pricing-design`，候选及提交态门禁均通过 5/5，工单已关。身份解析 #2 接在该基线上，派 `v0100-pricing-identity-resolution-dev-01`，沿用已完成 #1/#6 的 OpenCode Sol high 和隔离工作区。Decisions gpt-6-luna `v0100_pricing_identity_resolution_dev=resume_opencode_sol_high`（1.00）。

PR #135 的新 head `c1fcda36` 上，[go_checks](https://github.com/kitdine/agent-deck/actions/runs/48870361184/job/150284960415) 再因 GitHub macOS ARM64 容量未获执行器即取消。[verify](https://github.com/kitdine/agent-deck/actions/runs/48870361184/job/150294146063) 收到 `abandoned` 和 `skipped`。文档、portable、Cask 已通过，同一 workflow 的 desktop 仍在进行；结束后重跑 go_checks，由其依赖触发 race 与 verify。候选已含当前 main。

### 计价身份解析 task #2 交付 · 2026-12-11

OpenCode 实现经 Codex GPT-6.3 Astra high 独立冷评通过；100 个顶层和 333 个子测试回执、两项独立定向补验、七项变异均按适用范围通过。签名提交 `8e07f5cbf56f304d76a350eecd745c0dd2ee2eb0` 已推送到 `t3/codex-auto-review-pricing-design`，父提交 `3494b00ca5ee794dba8c72eda15228fee039caa7`，实际树 `d6f5410d2ffdd271300d9a5460e5d4db8fb8bb64`。四份代码与复评固定差异一致。提交态 CEv1 5/5 VERIFIED，工单关闭。#9 在独立工作树继续写入，待完成后再处理与其同改 `cmd/agentdeck/main.go` 和 CLI 金标的 #3/#7。

同一 `c1fcda36` 的 [desktop](https://github.com/kitdine/agent-deck/actions/runs/48870361184/job/150285280951) 已通过，首轮工作流结束。GitHub 已接受 [go_checks](https://github.com/kitdine/agent-deck/actions/runs/48870361184/job/150284960415) 的单项重跑，按原依赖调度 race 与 verify。

`c1fcda36` 的 go_checks 重跑通过，desktop 同样通过。两个 race 作业 `150312477116`、`150312477092` 均在启动前因 GitHub macOS ARM64 托管执行器容量取消，verify 作业 `150321448188` 读到 race=abandoned。工作流已结束，GitHub 已接受同一 head 的两个分片与 verify 重跑。远端准则继续等待实际 race 和评审。

### 价目表时效健康提示 task #9 交付 · 2026-12-11

CARP9-R1-F1/F2 经 R2 独立复评关闭。签名交付 `59e10664dfb5780f888d0f576882f0dfee814ee0` 推送 `t3/codex-auto-review-pricing-design`；受审合成树 `a8dc1f493efebb4a33b06c5b7e1d1379a1f464ad` 的实现、测试与金标保持一致，另附评审记录及 Review 勾选。提交态 CEv1 五项全部通过，工单已关闭。R2 的 Swift 定向回执为隔离 x86 XCTest，helper 未被调用，使用桩；真实 WidgetKit RC 仍是原交付边界。#3 接在该基线上，派 `v0100-pricing-identity-reporting-dev-01`，沿用 OpenCode Sol high。Decisions gpt-6-luna `v0100_identity_reporting_dev=resume_opencode_sol_high`（1.00）。

### PR #135 的远端检查与评审 · 2026-12-11

精确 head `c1fcda36a96b5de4f207a71009d4974ef6bd07d6` 九项 CI 全部通过，[verify](https://github.com/kitdine/agent-deck/actions/runs/48870361184/job/150374316570) 与两个 race 分片均通过。取回 `origin/main` 为 `6355a28b1fab1dd8ca07c5d093ea32c8bcadce1b`，已包含在 head。Dot 独立复评 `PRR_kwDOTe7lus8AAAABd9-1LA` 对应当前 head，确认静态脚本增量无阻塞，未解决讨论为零。CI 通过后已手动发出 Codex 评审请求 `IC_kwDOTe7lus8AAAABx0fSoQ`（2026-12-11T23:14:25Z）。远端准则待其确切结果。

### 小组件预 RC 交付合入 main · 2026-12-11

[Codex 手动评审摘要](https://github.com/kitdine/agent-deck/pull/135#issuecomment-7638346342)与[回执](https://github.com/kitdine/agent-deck/pull/135#issuecomment-7638411902)确认 `c1fcda36a96b5de4f207a71009d4974ef6bd07d6` 无发现。九项 CI 与 Dot 同一 head 的评审通过，未解决讨论为零。PR head 集成门禁 3/3 VERIFIED。

[PR #135](https://github.com/kitdine/agent-deck/pull/135) 以 merge commit `159f1bdaeb268fabc98ccb9e02bec9288de14d28` 合入 main，两父为 `6355a28b1fab1dd8ca07c5d093ea32c8bcadce1b` 和精确 PR head；实际树 `1027f00b298d90fda9945b5adb1a705d42573eac` 与 R21 相同。合并提交态的范围、交互和远端准则 3/3 VERIFIED，主工作区已同步。按实际源码合并计，v0.10.0 十个成员已有八个进入 main。真实桌面与通知中心卡面、图库和编辑、旧卡原位升级、VoiceOver、同代实机读数，及任务 4/5 的完整收口均保留在 RC 准则。

### 计价分支与已合入小组件的原型交互 · 2026-12-11

计价已交付头部 `59e10664dfb5780f888d0f576882f0dfee814ee0` 与 main `159f1bdaeb268fabc98ccb9e02bec9288de14d28` 三方预合成仅冲突于 `prototype/src/Widgets.jsx`。Codex Sol max 交回最终 blob `f58a97ac140dd36c8ca9554ccfabe2add1ab6a50`，主控用私有 index 将其放入预合成树，得 `eba739aa000126fb4fe52a19925ca22433afb271`。Trust 显式可读性标本取自身期间输入；画廊仍使用计价标本。中号保持计价摘要与可读性轨道。两父差异空白检查通过。

叠加 #3 修订代码树 `f4e11b7bf29386771c8c69451cff901b382d2061` 后，固定树 `8dcbb91675f5f4bce0e1251ff35449354ab7e6aa`，相对 main 的规范二进制差异 SHA-256 `52f601a3146624a3f1a1db2bd9ef8cc600bd562e72034b1402b9b8a71d3715f7`。相对无 #3 的合成树，差异 SHA-256 与 #3 修订候选一致。#3 自身结论另由专题评审裁定，实际交付时再核任务记录差异。

派 `v0100-pricing-widget-trust-integration-review-22`，Claude Code Opus 5.5 high 独立冷评，Decisions gpt-6-luna `v0100_widget_pricing_sync_cold=fresh_claude_opus55_high`（1.00）。核对两侧原型、合成范围与调用交互，真实宿主在 RC。

### 身份报告 task #3 专题分支交付 · 2026-12-11

IR-R1-F1 已通过独立 R2。候选与签名提交态门禁各 5/5 VERIFIED，实际提交 `3da3635d667f2923f50f6eae15aaacc534d88505` 已推送计价专题分支。四项既有会话树统计用例在候选与基线同时间失败，固定日期窗口另由 Beads `ad-bug-session-tree-stats-fixture-clock` 跟踪。

与 main `159f1bdaeb268fabc98ccb9e02bec9288de14d28` 的实际三方试合只在 `prototype/src/Widgets.jsx` 冲突。替换为已送审 blob `f58a97ac140dd36c8ca9554ccfabe2add1ab6a50` 后得到 `0d15b8bcf9a220aad0c9c2c6dbe656e1ccabb9fd`，只比预送审树 `8dcbb916` 多出 task #3 的任务表勾选与评审记录；两父差异空白检查通过。最终合成的独立范围与交互裁决仍待 R22。

## Round 22 — 2026-12-11 · 计价专题同步小组件主线

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷评范围与交互通过。计价专题第一父 `3da3635d667f2923f50f6eae15aaacc534d88505`、main 第二父 `159f1bdaeb268fabc98ccb9e02bec9288de14d28`，共同基点 `6355a28b`。三方合并唯一冲突在 `prototype/src/Widgets.jsx`。计价与可读性入口各自选取标本，Trust 保留计价摘要与精细覆盖率读数。主控已在两父的实际合并中应用同一 blob `f58a97ac140dd36c8ca9554ccfabe2add1ab6a50`，暂存树 `0d15b8bcf9a220aad0c9c2c6dbe656e1ccabb9fd`。与预送审树 `8dcbb91675f5f4bce0e1251ff35449354ab7e6aa` 相比，仅增加身份报告的评审记录与任务状态，已逐项核对。双方差异空白检查通过。

目标原型 315 项 Node 检查通过，Vite 与单文件构建成功。可读性两树各渲染 95 页，72 张 PNG 逐字节相同，32 张入库存图匹配。五个计价标本的双语 DOM 与计价父侧一致。混合参数下的可读性样本仍能区分无分母、真实零和微量覆盖。桌面刷新静态检查通过。历史 manifest 按原核准状态保留；本次合成改变两份源码的摘要，渲染产物对照另按本轮记录。未在本轮运行 axe-core、Xcode 或真实 WidgetKit。#4 的原生身份投影另由其任务验收。

签名合成提交 `d2d688454a72be00e76d4fcb27ff29641beaeea4` 与受审树相符，已核对远端计价专题分支。局部基线同步的 CEv1 范围与交互通过 2/2。后续任务共用该基线，最终专题 PR CI 和版本联合验收独立执行。

### 报告时效 task #7 专题交付 · 2026-12-11

独立 R1 通过，签名提交 `28423cbd9abbd40b64b2fce9d2cdf7ae0f8e3389` 已推送计价专题分支，准确提交态 CEv1 5/5。四个会话树相对日期用例保留原查询及断言，固定本次命令时钟后通过，基线失败和时钟变异均已验证。已关闭 `ad-bug-session-tree-stats-fixture-clock`。summary 的事务外读取变异存活，评审以三个实际调用点及快照测试为依据。#4 原生身份投影与 #8 隔离验收准备由独立工作区推进，宿主操作协调执行。

## Round 23 — 2026-12-16 · 全部成员装配

Verdict: PASS

Completion gate: NOT_VERIFIED

### 装配结果

本版选入的成员已全部进入 main，装配终点为 `bb438fd6d7373df6de26a52f5e3f3e714b01b297`。各成员以各自 PR 的合并提交进入，没有额外的汇总合并。第 22 轮之后进入的合并点如下，此前各点见前文与[成员表](../tasks.md#版本成员)。

| PR | 合并提交 | 内容 |
| --- | --- | --- |
| #137 | `cd8dd626` | 会话树统计用例固定时钟，仅测试 |
| #140 | `15b437dd` | 首批服务用例夹具与索引保护，仅测试 |
| #136 | `2419a2dc` | Claude 用量进度段解析 |
| #139 | `391f9d42` | Codex 累计区间去重与原生用量行计数 |
| #141 | `cc2b72a5` | 小组件意图元数据的 CI 检查 |
| #142 | `e7cff5ae` | 备份读取含特殊字符的状态根 |
| #143 | `e3010025` | 隔离验收副本的偏好设置 |
| #145 | `e3e899ab` | 桌面扫描期间来源变化 |
| #144 | `73fac3c2` | 菜单栏所选标签页 |
| #146 | `2f866a95` | 项目规约，不验收系统辅助功能 |
| #147 | `8ade95c9` | Antigravity 残片处理，Core Schema 41 |
| #148 | `bb438fd6` | 计价身份与价目表时效 |

PR #138 按用户 2026-12-14 的决定放弃，没有合入。PR #148 的头部 `74a7ed71f09b885bb22c90ca5d04b871cbc908f5` 与合并后的 main 内容相同，其完整检查（运行 49797504435 第 5 次尝试）全部作业通过。

PR #130 承载版本契约、稳定规范收口、CI 改动与 Linux 构建测试适配，最后合入。它同时带有一项装配后发现的产品修复：目录暂时无法列出时，复用旧文件 inode 的新文件不再迁走或删除旧文件的会话搜索内容。

### 集成评审

Codex gpt-6.3-astra medium 先对 `5885ea5e2697b89ff02876f822bceea1518e466a` 相对 main 的组合做独立冷评审，结论 FAIL，8/10，发现同一会话索引缺陷在跨客户端时仍成立。修复后由另一冷会话评审 `86154cef24a0023f34fbe96aac9579c5e819837b`，结论 PASS，9/10，前轮发现全部关闭。两轮明细见 `docs/fixes/go-race-linux-shards.md` 第 8、9 轮。

### 联合验收

候选 `167afd26706a4ebfc018645d3e65f20a94c44ee1`，包含 main `bb438fd6` 的全部产品内容。之后的产品改动只有上述会话索引修复，由其回归用例和合并前的完整检查覆盖。

| 项 | 结果 |
| --- | --- |
| 1、5–9 | 通过，Go 与命令行 |
| 2、3、4、13 | 通过，含隔离的原生 App 读数与 Swift 投影。第 3 项的真实 WidgetKit 计价说明留待 RC |
| 10 | 未执行，按契约在 RC 上核对 |
| 11 | 累计区间去重部分通过。同轮记录的 Guardian 证据矛盾属于已移出本版的工单 |
| 12 | 已按用户决定停止诊断专题，实际下拉选项并入第 10 项 |

第 13 项在同一候选上另做了隔离的备份与恢复：对含会话的状态根，先向会话库提交一条只存在于 WAL 的合成记录，再执行 `backup create --include-sessions` 与 `backup restore`。恢复端读到了该记录；源核心库、源会话库及其 WAL 的 SHA-256 前后一致；会话库缺失的状态根备份后没有新建库文件或侧文件。旧程序拒绝新库由 v0.9.0 的库测试验证，没有启动旧版命令行，也没有核对由其他历史构建写出的证明。

真实语料对账覆盖 199,546 条用量事件，两侧合计相等。弹窗在非主显示屏上的表现和动态字号未实测。

装配任务至此完成。RC 上的小组件验收、发布说明定稿与发布由 `v0-10-0-contract` 任务承接，RC 与正式发布须另行授权。

2026-12-17 路径更正：上文所引 `docs/fixes/go-race-linux-shards.md` 已归档为
[Go 竞态分片修复记录](../../../fixes/go-race-linux-shards.md)，第 8、9 轮内容未改。
