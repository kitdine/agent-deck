---
status: historical
retired: 2026-12-16
created: 2026-12-08
---

# Codex 会话树与用量归属任务

任务依赖为 `rollout-attribution` → `tree-projection` → `terminal-and-json` → `isolated-acceptance` → `contract-closure`。行为以 [需求](requirements.md)、[架构](architecture.md)、[会话 TUI](ux/session-tui.md) 与 [用量 CLI](ux/usage-cli.md) 为准。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/session-tui.md | [x] | [x] |
| ux/usage-cli.md | [x] | [x] |
| ux/menubar.md | n/a | n/a |
| ux/widget.md | n/a | n/a |
| ux/settings.md | n/a | n/a |
| architecture.md | [x] | [x] |
| tasks.md | [x] | [x] |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `rollout-attribution` | [x] | [x] |
| 2. `tree-projection` | [x] | [x] |
| 3. `terminal-and-json` | [x] | [x] |
| 4. `isolated-acceptance` | [x] | [x] |
| 5. `contract-closure` | [x] | [x] |

## 执行与验收

按下列名称实现定向用例。完成标准以实际运行命中的测试及退出码为证据，适用期望值来自 [需求验收边界](requirements.md#验收边界)。

### rollout-attribution

负责人为归属实现 Worker。范围限 `internal/ingest`、`internal/usage`、`internal/scanruntime` 的 Codex 来源捕获、归属、响应归并与来源发布及相关测试，另在 `cmd/agentdeck` 提供仅测试用的隔离对账入口。DDL、计价规则、其他客户端与终端 UI 由现有边界约束。

```bash
scripts/run-go-test.sh ./internal/ingest ./internal/usage ./internal/scanruntime -run '^TestCodexRolloutAttribution'
```

完成时能从入口证明旧单写、新单写、双写、19 个压缩配对、继承原件有无、旧缺 turn、源设备身份和普通 fork 各走正确路径。覆盖仅父侧 Guardian、仅子侧、父子双序、证据补全、同 ID 冲突和归位事务。每轮用同一合成输入核对 token、响应身份和 owner。捕获等价的明文与压缩源、追加中断、不可读来源、重写及恢复后重建，断言没有重复发布或半份替换，失败时仍可读取的上一代数据及覆盖标记符合契约。提供 `isolated-acceptance` 使用的对账入口。[样本与验收口径](requirements.md#验收边界)

### tree-projection

负责人为投影实现 Worker。范围限 `internal/session`、`internal/sessionorigin`、`internal/usage` 的读路径和 `internal/desktop` 的 Go 摘要投影及相关测试。沿用桌面 wire、Widget 数据布局和 Swift 消费界面。

```bash
scripts/run-go-test.sh ./internal/session ./internal/sessionorigin ./internal/usage ./internal/desktop -run '^TestCodexSessionTree'
```

完成时证明三层归属、Scope、Guardian 独立小计与已归位用量、执行分页、费用完整性、角色缺证及不可读旧代各自正确。合成迁移样例核对 `counts`、项目分组、`projects_more`、最近根、覆盖未知数、日期边界和每会话平均，并核对不同客户端同 ID、环与两库更新冲突。可搜索及直接查询的子会话仍保留。 [可计算的桌面验收值](requirements.md#桌面与-widget-的根投影)

### terminal-and-json

负责人为命令和 TUI 实现 Worker。范围为 `cmd/agentdeck` 的浏览、查看、用量文本、JSON DTO 及对应回归。读路径沿用前一任务交付的投影。

```bash
scripts/run-go-test.sh ./cmd/agentdeck -run '^TestCodexSessionTree'
```

完成时用命令入口断言 3 个列表会话、5 个文档、3 个命中会话、根数 1 相互兼容，每页的 `shown`、`has_more` 和 `next_page` 正确。核对未连接组、旧索引、零自身用量、价格部分覆盖、JSON 值和可选字段。PTY 覆盖键位、`48×10` 覆盖提示、`80` 和 `120` 列长 ID/CJK、缩放、退出、恢复、分页及只读路径。 [字符标本](ux/session-tui.md#逐字符标本) · [CLI 样例](ux/usage-cli.md#逐字符与-json-标本)

### isolated-acceptance

2026-12-10 调整交付排期。当前阶段核对隔离 App 的单根样本和同选择的 CLI 读数。App 的刷新验证作为非阻塞遗留由 Beads `ad-session-tree-app-refresh-data` 跟踪，先准备可重复的两阶段测试数据，再观察旧值到新值的变化。下列实际小组件卡面、配置与自动发布链路在 RC 候选上验收。两项各自保留实际完成状态，继续推进专题收口。

负责人为独立验收 Worker，主控核对候选身份与记录。三个实现任务定向验证及相应独立评审完成后，用同一候选做以下验收。基线和候选只读取获授权的隔离副本，各自在独立状态目录发布。清单记录输入内容身份、候选、基线、时区、作用域及批准的隔离目录，公开结论保留脱敏结果。

```bash
AGENTDECK_TREE_REPLAY_MANIFEST="$TREE_REPLAY_MANIFEST" \
  scripts/run-go-test.sh ./cmd/agentdeck -run '^TestCodexSessionTreeIsolatedReplay$'
```

这是归属任务提供的显式隔离对账入口。验收用清单指定的基线和候选执行首次扫描、增量、无变化重扫、重建以及旧版只读与回写后的新版重建。逐类对账响应数、input、cached input、output、已知金额、未计价差异和覆盖状态。对账包含旧/新单写、双写、继承排除、19 个压缩配对、仅父侧 Guardian、子侧、归位、计价补证和冲突，并记录 339、6、42 的边界。按只读公开摘要与合成覆盖分别出具结果。无可信隔离清单或测试未执行均不能满足验收。 [真实副本与合成源的要求](requirements.md#验收边界)

启动隔离 App 或读取首次登记基线前，在版本主控的 `ad-v0-10-0-contract-assemble` 记录中确认本机、本轮时段已签发给自己。与小组件任务 4、计价任务 5 跨账户共用整机时段。须等主控确认前轮收尾并记录释放；中断时按原轮记录接手清理。

原生验收使用已授权的签名隔离 App，其 bundle ID、App Group 与测试目录独立，保留隔离 Widget 扩展。`TREE_NATIVE_APP`、`TREE_TEST_HOME`、`TREE_NATIVE_CLI`、`TREE_NATIVE_STATE`、`TREE_AS_OF` 和 `TREE_APP_GROUP_SNAPSHOT` 由验收清单提供。App 启动和 Widget 注册查询面向同一个隔离 bundle，CLI 查询与 App Group 快照固定同一客户端、周期、范围和发布代。

```bash
codesign --verify --deep --strict "$TREE_NATIVE_APP"
open -n --env AGENTDECK_TEST_HOME="$TREE_TEST_HOME" "$TREE_NATIVE_APP"
bash scripts/check-macos-widget-registration.sh "$TREE_NATIVE_APP"
"$TREE_NATIVE_CLI" --state-dir "$TREE_NATIVE_STATE" --format json desktop session-scope --scope work --client codex --period today --as-of "$TREE_AS_OF" --recent-limit 20
jq -e '.session_scope_summary.items[] | select(.client == "codex" and .period == "today" and .scope == "work")' "$TREE_APP_GROUP_SNAPSHOT"
```

将原生桌面、实际 Widget 显示和同代 JSON 对照需求样例。Work/All 应显示 2 根、1 个未知根，项目各 1，最近根 `[U,P]`。覆盖缺口时实际 Widget 显示数值 2，未知数不可用。切换已确认的 Auxiliary 样例得到 0/0。另核对最近上限、项目溢出及只在后代发生活动的窗口。记录签名与身份、所见桌面与 Widget 状态、同代快照和逐项数值。注册、解码或预览证据各自记录，实际 Widget 显示缺证时该项待验收。 [桌面与 Widget 的公式和样例](requirements.md#桌面与-widget-的根投影)

### contract-closure

负责人为主控，必要时由授权 Worker 起草稳定规范。最后一个产品任务及隔离验收完成其适用评审和证据门禁后，在获授权的收尾边界同步 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md` 的用量选择、Guardian 分项、根计数及 CLI/JSON 用法。逐项对照最终行为和兼容说明。

```bash
bash scripts/check-topic-docs.sh codex-session-tree-attribution
python3 scripts/check-docs.py
```

完成标准是稳定规范和使用说明覆盖最终合同、相关引用及文档检查通过，主控核对适用的收尾状态。 [稳定规范同步](requirements.md#表面与边界) · [文档生命周期](../../../documentation-workflow.md#document-lifecycle)

## 验证分工

按项目 L0–L4 选取验证。当前文档和原型修订为 L0 范围内的结构、链接、空白及局部标本核对。终端与 JSON 入口、共享树投影按 L2。归属实现按 L3，因为它重发多来源事务、提高解析代触发重读，并引入包含发起方身份的内部请求事实。race 覆盖追加、重置与读者并发，隐私检查覆盖新字段、诊断与隔离对账输出，重读测试覆盖中断、不可读、旧版回写、同内容重复和新版收敛。 [项目验证矩阵](../../../../.agent-instructions/project-rules.md#testing-and-verification--测试与验证)

普通开发、修复和评审轮运行各任务的定向命令。相关实现独立评审通过后，`isolated-acceptance` 在同一候选上执行所需较广验证并记录内容身份。已有同候选的适用 CI 或同状态证据可复用。核心合同的 L2 回归与 L3 附加验证命令如下。

```bash
scripts/run-go-test.sh ./...
scripts/run-go-test.sh -race ./internal/ingest ./internal/usage ./internal/session ./internal/sessionorigin ./internal/scanruntime ./internal/desktop
make vet
scripts/run-go-test.sh ./cmd/agentdeck ./internal/usage -run '^TestCodexSessionTreePrivacy$'
```

隐私用例使用合成的来源路径、响应 ID、账户标识和正文标记，断言新增树 JSON、诊断及公开对账无这些内容，并核对既有安全字段。独立验收补充锁和来源发布的重读恢复证据。L4 `make release-verify` 属于另行授权的发布预检。 [项目验证路由](../../../../.agent-instructions/project-rules.md#verification-routing--验证路由)
