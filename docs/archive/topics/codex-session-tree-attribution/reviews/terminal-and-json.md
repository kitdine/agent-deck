---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: terminal-and-json
---

# terminal-and-json 评审记录

## Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 7.5/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-tree-terminal-and-json-review-r1`。Antigravity 在独立冷上下文评审，实际模型 Gemini 4 Neon，thought level 为 medium。实现作者是 Claude Code 的 Claude Sonnet 5.5。工作树 HEAD `a107285f239ede6924dd593fce416edf88af09f5`，候选是 `cmd/agentdeck/` 下 6 个修改文件与 7 个新文件，评审开始与结束时各文件的 blob 相同。主要文件 blob：`main.go` `673b9cc6`、`session_browser.go` `238e14d8`、`session_browser_tree.go` `98b5ec59`、`session_tree_output.go` `3acc9d50`、`session_viewer.go` `1dfde37e`、`session_tree_pty_darwin_test.go` `1dcae887`。

### 🔴 待修复发现

- **TAJ-R1-F1 · P2 · open**。位置：`session_tree_pty_darwin_test.go:136-160`、`172`，`session_tree_fixture_test.go:197-202`。评审首轮运行定向命令时 `TestCodexSessionTreePTYBrowserOpensNodesResizesAndRestores` 失败，核心库从 700416 字节变为 708608 字节。夹具连续执行 `usage scan` 与 `session scan`，后者返回后分离的扫描 worker 仍在后台收尾另一个域，并存活到 1 秒空闲超时（`internal/scanruntime/scanruntime.go:48-54`）。`settleState` 没有先排空这个 worker，也没有检查 checkpoint 返回的 busy。关闭条件：checkpoint 前用 `scanruntime.AcquireMaintenance` 排空后台 worker，并校验 busy 为 0。
- **TAJ-R1-F2 · P2 · open**。位置：`session_tree_viewer_test.go:58-93`。`tasks.md:111-114` 的定向命令是 `-run '^TestCodexSessionTreePrivacy$'`，现有用例名带后缀，命中不到。用例也没有注入和检查合成的账户标识，没有覆盖 `usage sessions` 的 JSON 与 `session show --tokens` 的文本。关闭条件：用例命名为 `TestCodexSessionTreePrivacy`，注入来源路径、响应 ID、账户标识与正文标记，对两条命令的文本与 JSON 以及诊断输出断言无泄露。
- **TAJ-R1-F3 · P2 · open**。位置：`session_tree_pty_darwin_test.go:165-302`。`tasks.md:65` 点名要求 PTY 覆盖 `48×10` 覆盖提示与 `80`、`120` 列的长 ID 和 CJK。现有 PTY 用例只用无缺口、全 ASCII 标题的夹具，这两项只在非 PTY 用例里覆盖。关闭条件：补 PTY 用例，并按 `ux/session-tui.md:60` 一并覆盖小于 `48×10` 的缩窗提示与 Ctrl-C、EOF 退出。
- **TAJ-R1-F4 · P3 · open**。位置：`session_browser_tree.go:60-66`。把第 62 行的未连接节点过滤改为恒假后，浏览器用例全部通过，变异存活。关闭条件：用含未连接节点与旧索引行的真实快照补用例。
- **TAJ-R1-F5 · P3 · open**。位置：`session_browser.go:141`、`538-547`、`659-660`。零个已证根但只有缺父的当前代子会话时，浏览器仍提示需要重扫，与 `ux/session-tui.md:22` 有偏差。关闭条件：只有存在需重建索引的缺口时才输出重扫文案。
- **TAJ-R1-F6 · P3 · open**。位置：`session_browser.go:832-842`。标题只含空白或控制字符时预览行退化为只显示 `SELECTED`。关闭条件：先规范化标题再判断分支。

### 作者自报事项的裁决

- 未连接节点在索引里有幽灵父行时 `parent_session_id` 输出声明的父 ID：不是缺陷。`ux/usage-cli.md:26-27` 规定有证据的父链接按可用性保留，该值来自已通过评审的数据层。
- `scope` 由命令层用只读快照补齐，索引不可读时为 `unknown`：不是缺陷。
- 夹具的 2 秒间隔：实为等待后台 worker 空闲退出，夹具应改为排空 worker。连续两次单域扫描、1 秒内新增的 rollout 可能被跳过这一现象属于数据层，不在本任务修，另行登记调查。
- checkpoint 只在命令启动前执行，不削弱只读断言，但实现不完整，见 TAJ-R1-F1。
- 文档未写的八项行为与文档及既有契约都不冲突。
- `session_viewer_data_test.go` 的断言修改是合理的契约变化，非 Codex 的旧摘要用例保持不变。

### 证据与未审范围

构建与 vet 退出 0。定向命令失败于 TAJ-R1-F1，关联回归命令通过。四个抽查变异中三个被击杀，一个存活并记为 TAJ-R1-F4。没有运行全量套件、全包 race 与隔离验收。

## Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 9.5/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-tree-terminal-and-json-review-r2`。Antigravity 在独立冷上下文复评，实际模型 Gemini 4 Neon，thought level 为 high。修复作者是 Claude Code 的 Claude Sonnet 5.5。工作树 HEAD `a107285f239ede6924dd593fce416edf88af09f5`，候选是 `cmd/agentdeck/` 下 6 个修改文件与 7 个新文件，评审开始与结束时各文件的 blob 相同。相对第 1 轮，生产文件只有 `session_browser.go` 变化（`238e14d8` 变为 `83a2f4c4`），改动限于 TAJ-R1-F5 与 TAJ-R1-F6。主要文件 blob：`main.go` `673b9cc6`、`session_browser.go` `83a2f4c4`、`session_browser_tree.go` `98b5ec59`、`session_tree_output.go` `3acc9d50`、`session_viewer.go` `1dfde37e`、`session_tree_browser_test.go` `406a460a`、`session_tree_command_test.go` `15f1dd46`、`session_tree_fixture_test.go` `7883640e`、`session_tree_pty_darwin_test.go` `afa58b88`、`session_tree_viewer_test.go` `f35238d6`。

### 上一轮发现的处置

- **TAJ-R1-F1 · P2 · closed**。夹具在扫描结束时用 `scanruntime.AcquireMaintenance` 排空后台 worker；`settleState` 先取维护屏障，再对两个库做截断式 checkpoint 并断言 busy 为 0。排空与 checkpoint 只发生在交互命令启动前，命令退出后直接比对状态文件字节。原失败用例重复 10 次全过，6 个 PTY 用例重复 3 轮全过。
- **TAJ-R1-F2 · P2 · closed**。用例命名为 `TestCodexSessionTreePrivacy`，定向命令精确命中。注入了合成的来源路径、响应 ID、账户标识、正文标记与 turn ID，检查面覆盖 `usage sessions` 的文本与 JSON、`session show --tokens` 的根与子节点文本与 JSON、`usage diagnose`、各命令的标准错误与扫描输出。`session show` 的检查限于 TOKENS 部分与 `data.session_tree`，评审裁决成立：既有契约 `docs/specs/cli-design.md` 本来就让该命令输出已批准的文档正文与本地 JSON 的来源路径，本任务新增的字段全部落在被检查的区域内。
- **TAJ-R1-F3 · P2 · closed**。新增 4 个 PTY 用例，覆盖 `48×10` 的单行覆盖提示、`80` 与 `120` 列的长 ID 与 CJK 标题、小于 `48×10` 的缩窗提示及恢复位置、Ctrl-C 与 EOF 退出。读取都有 3 秒截止时间。与 `ux/session-tui.md` 和原型逐项一致。
- **TAJ-R1-F4 · P3 · closed**。新用例以真实扫描的快照同时包含未连接节点与旧索引行，覆盖两个范围；上一轮存活的变异被击杀。
- **TAJ-R1-F5 · P3 · closed**。只有零个已证根且存在需重建索引的节点时才输出重扫文案；只缺父时只显示树覆盖提示。
- **TAJ-R1-F6 · P3 · closed**。标题先做安全过滤与去空白再判断分支。

### 作者披露事项的裁决

- 新增空态文案 `No session roots in this selection.`：保留。索引非空、零个已证根、不需重扫而树关系有缺口时可达，例如父 rollout 已归档或被排除而子会话仍在索引。它沿用既有的 `No <noun> in this selection.` 句式；改回 `No indexed sessions.` 加重扫指令会与非空索引矛盾，并让 TAJ-R1-F5 重新打开。`ux/session-tui.md` 的空态表尚未写这一分支，由 `contract-closure` 回写，不属于本任务的 `cmd/agentdeck` 范围。
- 夹具保留 2 秒间隔：不影响本任务断言。它只在上一次扫描后写入新一波 rollout 前生效，没有替代排空，也没有放宽任何断言，注释如实。间隔背后的现象已另行诊断，见 Beads `ad-iw8e`。

### 证据与未审范围

本轮没有新发现，此前各轮没有未关闭的发现。构建与 vet 退出 0；任务定向命令 `-run '^TestCodexSessionTree'` 通过；关联回归 186 项通过、1 项按设计跳过。6 个变异全部出现失败行，没有编译失败。没有运行全量套件与全包 race，留待 PR CI；`TestCodexSessionTreeIsolatedReplay` 属于 `isolated-acceptance`，本轮跳过。
