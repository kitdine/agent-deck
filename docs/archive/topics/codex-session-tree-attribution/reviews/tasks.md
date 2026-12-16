---
status: historical
retired: 2026-12-16
topic: codex-session-tree-attribution
subject: tasks.md
---

# tasks.md 评审记录

## Round 1 — 2026-12-08

### 📋 独立设计评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

评审对象 blob `3fcbeb1f1dfcbab0eb87da13372187ce36120924`，SHA-256 `2f911ee9af9aa0fdc83ad0697ee341db04f169241584e701b22512c8858c2046`。任务范围和验证层级引用的是 `architecture.md#交接分解`（blob 同上节）。

### 🔴 必须修复

- **TSK-R1-F1 · P2 · open**。分解没有覆盖需求里已批准的三处范围。
  - 需求第 53 行的稳定规范同步和第 96 行的真实隔离副本对账，没有任务或收尾载体，矩阵只有三个实现任务。
  - 需求第 98 行的压缩与解压等价副本、更新中断、不可读来源，没有进入任何 done-when。
  - 需求第 85–94 行的桌面入口和 Widget 条目验收没有任务拥有：`tree-projection` 只跑 `internal/desktop` 并声明沿用 Swift，`terminal-and-json` 限于终端树和 JSON。
  - 关闭条件：让每条需求验收都能追到一个任务或一个明示的收尾项。

### 🟡 其他待修复事项

- **TSK-R1-F2 · P3 · open**。`rollout-attribution` 标为 L2，但它改写每来源发布事务、提升解析版本触发全量重读，并在请求事实里写入私有的发起方身份。Project Rules 的 L3 覆盖并发、隐私和迁移执行。写明 race 和隐私检查是否适用及理由。

### 🟢 已覆盖的行为

Documents 矩阵 8 行与磁盘文档集一致。menubar、widget、settings 三行标 n/a，与需求第 49 行相符。三个任务的依赖顺序与架构一致。定向命令遵循了"修复轮只跑定向、PASS 后跑一次全量"的规则。

### 📝 依赖

本文的任务范围取自架构的交接分解。架构和两份 UX 均未通过，任务矩阵须在它们修复后复评，本轮结论不能沿用到修复后的内容。

### 证据绑定

独立评审者为 Claude Code Fable 5.2 high，请求 `v0100-tree-design-reconcile-03`。工作区 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`，产品基线为 `e36484927f09d91987567da8dd989fb3c533852d`。`bash scripts/check-topic-docs.sh codex-session-tree-attribution` 和 `python3 scripts/check-docs.py` 均退出 0。 主控对该候选的 CEv1 查询返回 `missing_work_unit`。

## Round 2 — 2026-12-08

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

独立审查由 Claude Code Fable 5.2 high 冷上下文完成，请求 `v0100-tree-four-docs-rereview-02`。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，文档 blob `0f190c687f3f289dcd7dbf96ed57c0e31d3621b2`，产品基线 `e36484927f09d91987567da8dd989fb3c533852d`。

| 发现 | 状态 | 证据 |
| --- | --- | --- |
| TSK-R1-F1 · P2 | closed | 新增 `isolated-acceptance` 和 `contract-closure`。需求第 53 行由第 90–99 行承接；第 96 行的副本对账由第 76 行承接；第 98 行的压缩、中断、不可读进入第 45 行 done-when；第 85–94 行的桌面与 Widget 由第 55 行（Go 取值）和第 78–88 行（原生验收）承接，并写明实际 Widget 显示缺证时该项待验收。 |
| TSK-R1-F2 · P3 | closed | 第 103 行把归属实现定为 L3 并给出理由，race 和隐私检查各有命令；第 105 行区分了轮内定向验证与评审通过后的一次较广验证，与项目规则一致。 |

没有新发现。文中命令均已核实存在：

- `scripts/check-macos-widget-registration.sh` 接受一个 App 路径；`run-go-test.sh` 透传参数；`make vet`、`make release-verify` 都在 Makefile 里。
- `desktop session-scope` 的 `--scope`、`--client`、`--period`、`--as-of`、`--recent-limit` 均存在。
- App Group 摘要条目带 `client`、`period`、`scope`，`jq` 选择器可用。
- 项目规则的两个锚点存在。

沿用条件：本结论绑定 blob `0f190c68…`。上面三份文档的修复预计只动文案、标本和一条规则，不改任务边界；若修复改了交接分解或验收归属，需重看。

### 证据绑定

独立复评核对了冻结原件与基线，重新生成 14 个场景 × 4 个终端尺寸。56 个组合的行数和列宽均在范围内。专题结构与 Markdown 检查退出 0。此次未运行产品测试、浏览器渲染或历史样本复算。主控查询该文档精确状态的 CEv1 门禁，初始结果为 `missing_work_unit`。

## Round 3 — 2026-12-10

Verdict: PASS

Completion gate: VERIFIED

本轮仅核对任务 4 新增的同机调度入口。执行者在启动隔离 App 或读取首次登记基线前核对版本主控签发，跨账户与小组件、计价共用同一轮次记录；上轮中断时先收尾复查。原位隔离、同代观测和实际卡面的证据要求继续适用。

送审 blob `d7fb7baef2556fbd56a3e2ea0ebe33f7cbea6597`，CEv1 文件状态 `89bb0ef9f79040d2e24efb60f79fff2c7914ebbbf3548c9395eadbb0f1a1b1ac` 的三项准则通过。本裁决仅覆盖任务文档；已冻结的产品候选仍按自己的证据及实机结果判断。

OpenCode（openai/gpt-6.2-sol，xhigh）独立静态复核。四个专题结构、34 条本地链接及锚点、四份任务文档差异空白检查通过。未操作真实 WidgetKit 或运行原生构建。
