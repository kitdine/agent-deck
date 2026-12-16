---
status: historical
retired: 2026-12-16
created: 2026-12-08
---

# Codex 会话树 TUI

用现有会话浏览器找到生成请求的节点，在现有查看器核对自身、后代、独立 Guardian 小计和合计。保留 `--interactive` 显式入口和终端英文文案。方案沿用共享原型 CLI 的 `browser`、`scopeMenu`、`loading`、`scopeFailed`、`nonTTY` 和 `tooSmall` 场景，会话树标本由同一共享 CLI 页签渲染。 [共享 CLI 原型](../../../../../prototype/README.md) · [会话原型场景](../../../../../prototype/src/auxiliaryCli.js)

## 列表与查看器

- 浏览器保留 CLASS、CLIENT、SESSION、MODEL、PROJECT、LAST ACTIVITY。会话单元格按缩进或深度、分支符、ID、角色排布。`[+]`、`[-]` 区分收起和展开，`Spawn`、`Guardian`、`Review` 标明边类型。根和同级按末次活动倒序，时间相同按完整 ID 升序。`> ` 表示当前选中行。
- 初始只展开到根列表。打开一组只显示下一层，允许多层展开。全量展开会把远离当前根的会话推到下一页。默认折叠便于找主会话，按层展开便于核对谁产生了请求。浏览器用既有预览行提示当前节点和去往 Tokens 页的路径，打开节点后才获取价格与逐笔详情。
- Scope 菜单选择整棵树，按根的工作或辅助类别显示。Guardian 角色文字与 Work 类别可以同现。已验证的普通 fork 是独立根。未知范围沿用现有 Work/All 处理，已知是子会话但尚未连到根的节点不进入这个列表。行号是展开后可见行的位置。浏览器范围摘要的会话数和未知数使用所选根集。 [计数与分页契约](../requirements.md#计数与分页契约)
- Enter 打开所选节点的现有查看器。OVERVIEW 在现有元数据区域显示角色、直接父 ID、根 ID。TOKENS 在现有摘要区依次显示 `SELF`、`DESCENDANTS`、有值时的 `GUARDIAN`、`TOTAL`。`GUARDIAN` 是本子树中执行线程未证实的已入账响应小计，保留已测 token 及金额三态。逐笔页只读取已归属所选节点的执行请求。发现可证执行节点后，该响应移到账本上的子节点，树合计保留一次。浏览器可选中真实子节点，也可用完整 ID 执行 `session show`。

| 状态 | 输入和恢复 |
| --- | --- |
| 浏览列表 | Up/Down/Home/End 移动，PgUp/PgDn 按当前可见行预算移动。Right 展开当前分支。Left 收起已展开分支，否则移至直接父行。叶节点 Right 和根上无法收起时 Left 保持当前选择。Enter 打开。 |
| Scope 菜单、切换中 | `s` 和现有菜单按键保持原行为。成功切换时保留仍可见的 canonical 选择和展开集，否则选择首个根。失败时保留旧范围与选择。取消时丢弃迟到结果。 |
| 浏览器打开详情 | Left/Right、Tab/Shift-Tab 仍切四页，Up/Down/Home/End 选择，PgUp/PgDn 只翻当前集合。Esc 回到原浏览行及展开状态。`q` 退出整个浏览器。直接打开的详情以 `q` 或 Esc 回到 shell。 |
| 空、失败、部分 | 真空索引沿用 `No indexed sessions.` 与 `Run: agentdeck session scan`。可信的 Work 范围为空时沿用 `No work sessions in this selection.` 与 `Press s to choose All.`。首读失败沿用无可信数据页。角色待重读而已证根为零时用 `PARTIAL: Session tree index needs a rescan.`、`Run: agentdeck session scan` 和现有范围、退出键。索引非空、All 范围没有已证根且存在关系缺口、无需重扫时，显示树覆盖提示和 `No session roots in this selection.`。缺父或角色证据局部不可用时用树覆盖提示。新小计的金额沿用 `USD …`、`≈USD …` 或 `Unavailable`。 |

[基线浏览态按键](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/session_browser.go#L107-L154) 的 Left/Right 留给树。已有查看器的 Left/Right 和 Tab 继续切换页签；Scope 菜单打开时保持其既有键位。

## 终端约束

macOS 终端、支持 TTY 的 SSH 和 tmux 使用同一键盘模型。最小 `48×10`，保留小窗口提示。`80` 与 `118` 列的既有分档继续决定普通和宽列表，分别为 SESSION 保留 18 与 34 列，`48–79` 列每项沿用两行。选择符位于列外。SESSION 为分支符、完整角色和 ID 的首字符与省略号预留空间，再放深度和其余 ID。浅层压缩缩进；深于三级用 `depth N`，SESSION 放不下时用 `dN`，选中行预览仍显示 `depth N`。从尾部裁剪 ID，不裁剪角色，完整 ID 可在 OVERVIEW 读取。ASCII 分支符、英文标签和无色状态携带语义。预览中的 CJK 标题按可见列截断并保留完整字符；安全过滤控制字符，计算 CJK、emoji、组合字符和 ANSI 的屏幕宽度。

布局仍保留标题、范围、现有预览与帮助。仅分类不全时沿用既有分类提示行及宽度择形，仅树关系不全时用 `PARTIAL: Some session links are unavailable.`。两种缺口并存时合为一行 `PARTIAL: classification and tree coverage`。分类原因仍可从 `agentdeck session origin-source status` 和选择输出查到，树细节见 `usage sessions`。旧索引零根时，提示行后放重扫指令；若同时有分类缺口，使用合并提示和同一重扫指令。

含选中项的 `48×10` 紧凑帧固定使用标题与范围两行、覆盖提示一行、列标题两行、选中记录两行、预览一行、位置一行和帮助一行。覆盖缺口无论一种或两种都只占一行。紧凑帮助保留 `←/→ tree`、Enter、`s`、退出。TOKENS 在 `48×10` 可用 `I`、`C`、`O` 显示 Input、Cached、Output 和成本。窄视口优先保留覆盖提示、用量分项、页码和退出键，调用预览使用剩余行。明细和额度观测仍可从现有详情与行模式取得。缺省独立小计时沿用三条摘要。缩放只重算可见窗口，保持选择 ID、展开集、页码和各页滚动状态。 [基线提示与紧凑预算](https://github.com/kitdine/agent-deck/blob/e36484927f09d91987567da8dd989fb3c533852d/cmd/agentdeck/session_browser.go#L157-L171) · [金额口径](usage-cli.md#json-合同)

`NO_COLOR`、`--no-color`、stdout 重定向和 `TERM=dumb` 维持现有处理。非 TTY 的交互命令沿用退出码和 stderr，可用 `agentdeck session list`、`agentdeck session show <id> --client codex --tokens` 或 `agentdeck usage sessions` 读取。沿用有界 Esc 解析、取消 stdin 读、SIGWINCH 和退出清理。浏览和查看只用已发布状态，用户停留期间不持有独占状态锁，不扫描来源。

## 逐字符标本

在 `prototype` 目录运行 `npm run build:single`。打开生成的 `preview.html?surface=cli`，在 CLI 页签选择 **session tree**，再用 **Scenario** 和 **Terminal size** 切换样例。表中查询参数可直接接在 `preview.html` 后。标本使用合成的 P、C、R、G、F，P 和普通 fork F 为根，C 和 G 分别是 P 的 Spawn 和 Guardian，R 是 C 的 Review。 [共享原型](../../../../../prototype/README.md) · [场景渲染](../../../../../prototype/src/SessionTreeCli.jsx) · [共用语料](../../../../../prototype/src/sessionTreeCli.js)

| 场景 | 查询参数 | 可核对的行为 |
| --- | --- | --- |
| 根列表 | `?surface=cli&sessionTree=roots&treeSize=80x24` | 只显示 P、F，P 可展开，计数是 2。 |
| 多层展开 | `?surface=cli&sessionTree=expanded&treeSize=120x24` | P 和 C 展开，R 缩进到 C 之下，根数仍为 2。长模型名仍留在模型列。 |
| 选中叶节点 | `?surface=cli&sessionTree=leaf&treeSize=48x10` | Guardian G 是选中行，窄窗还显示 Work 范围、角色、模型、行号和退出提示。 |
| 长 ID 和深层分支 | `?surface=cli&sessionTree=browser-partial&treeSize=80x24` 和 `120x24` | 用合成的 36 字符 ID。80 列的选中分支保留 `d4 [+] 8… Guardian`，120 列用 `depth 4` 展开更多 ID。两者预览完整显示 CJK 标题。 |
| 窄窗部分覆盖 | `?surface=cli&sessionTree=browser-partial&treeSize=48x10` | 范围摘要显示 3 个可证根、1 个未知分类的根。`PARTIAL` 提示占一行，深层 Guardian 仍保有 `> `、`[+]`、角色和 `row 5/8`，预览按列裁剪 CJK 标题。 |
| 分类与树同时部分覆盖 | `?surface=cli&sessionTree=browser-combined&treeSize=48x10` | 只出现一行 `PARTIAL: classification and tree coverage`，10 行内仍能看到选中的深层 Guardian、分支和位置。 |
| 零根待重扫和真范围空 | `?surface=cli&sessionTree=browser-reindex&treeSize=48x10` 与 `?surface=cli&sessionTree=browser-scope-empty&treeSize=48x10` | 待重扫给出局部覆盖说明与 `Run: agentdeck session scan`；可信范围空给出 `Press s to choose All.`。两者仍可切范围或退出。 |
| Review 元数据 | `?surface=cli&sessionTree=overview&treeSize=80x24` | R 的完整合成 ID、直接父 C 和树根 P 的 ID 分行显示，均为 36 字符。 |
| 根的用量 | `?surface=cli&sessionTree=tokens&treeSize=48x10` | SELF、DESCENDANTS、GUARDIAN、TOTAL 的 input 为 100、95、30、225，金额为 `USD 0.04`、`USD 0.05`、`≈USD 0.00`、`≈USD 0.09`。调用页只有 P 自己的一条记录。 |
| 关系不全 | `?surface=cli&sessionTree=partial&treeSize=48x10` | G 自身 `USD 0.00` 可核对，未知后代 token 为 `—`、成本为 `Unavailable`，已知合计显示 `≈USD 0.00`。同页 JSON 可验证空关系与部分覆盖。 |
| 过小终端 | `?surface=cli&sessionTree=roots&treeSize=40x8` | 保留尺寸提示与退出键，隐藏列表。 |

共享原型可核对布局、状态和文案。实际键盘状态机、数据读取和终端恢复由 PTY 及命令验收验证。

## 供数与验证

列表需要 `(client, session_id)`、父 ID、根 ID、角色、深度、范围和既有元数据。`has_children` 与根数由同一图快照派生。Viewer 读取同一节点、关系覆盖、自身、后代、可选 Guardian 小计和合计，只加载本节点当前页的执行调用。祖先路径和数量由索引算出，原始响应 ID、工具内容、日志路径与内部分类证据沿用既有私有边界。供数规则见 [架构](../architecture.md#快照与字段)。

以状态测试核对折叠、层级和根数，模拟 `40×8`、`48×10`、`80×24`、`120×40` 及 CJK 标题。macOS PTY 验证打开 C、回到 G、缩放、Scope 取消、非 TTY、standalone Esc、Ctrl-C、EOF、输入读取消及 raw/cursor 恢复。以读次数核对选集加载和逐笔分页，以存储快照核对查看不会写库。共享原型中的渲染帧用于列宽、状态与 copy 审查。
