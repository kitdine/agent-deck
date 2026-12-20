---
status: active
topic: auto-update
subject: ux/cli-update.md
---

# ux/cli-update.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：5/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **AU-R1-F14**｜严重度：P1
  - **位置**：`docs/topics/auto-update/ux/cli-update.md` 第 25–121 行（同步涉及 `architecture.md` 第 346、350–360 行）
  - **风险**：CLI 表面契约存在三项缺口，无法作为实现金标与合同测试依据：(1) **错误提示文案错用中文**：`prototype/README.md:78` 明确规定 AgentDeck 的 CLI 输出为单一英文，但本文第 92–100 行 `update check` 四种失败的「下一步文案」全写成中文，与第 87–89 行英文示例自相矛盾；(2) **全渠道文本标本与 JSON 契约不完整**：`update status` 缺少 `homebrew_cask`、`make`、`local_app` 及 `direct_app` 不可自替换回退标本；`update check` 缺少 `self_replace`（`direct_app`）与 `notify_page` 场景的 `Next:` 输出形态；JSON 一节（第 104–121 行）仅给出 `update status` 的裸 `data` 片段，未写完整顶层信封（`schema_version`、`command: "update.status"` / `"update.check"`、`warnings`、`partial`），缺少 `update check` 的 JSON 样例与失败时的错误信封/`details` 结构；(3) **缺失更新前快照恢复命令界面**：`architecture.md:346` 规定更新前快照「恢复由显式命令完成，只恢复到空目录或在用户确认后替换」，且 A10 要求演练旧版加快照恢复，但本文未定义任何快照列表或恢复命令的参数、确认方式、退出码与输出格式。
  - **依据**：`prototype/README.md:76-79`；`cmd/agentdeck/main.go:698-714`（JSON `command` 命名规则）；`cmd/agentdeck/testdata/ownership-golden.json:64-77`（错误信封格式）；`docs/topics/auto-update/architecture.md:346`；`docs/topics/auto-update/ux/cli-update.md:25-121`。
  - **建议修复**：将第 92–100 行所有错误消息与 `next:` 文案改为精确英文；补齐全部五种渠道及未登记状态的 `update status` / `update check` 文本标本，以及完整顶层成功与失败 JSON 标本（供 `cmd/agentdeck/testdata/phase7/gui-json-contract.json` 对齐）；待架构定稿快照恢复契约后，在本文补充更新前快照恢复 CLI 命令界面。
  - 处置：OPEN

- **AU-R1-F1（引用，全文见需求评审记录）**｜严重度：P1：本文第 7–10 行仍写「是否提供这两个命令取决于 D11。若不提供，本文整体不适用」，须按 2026-12-19 真实用户采纳 D11 的决定改为已定范围。处置：OPEN
- **AU-R1-F7（引用，全文见架构评审记录）**｜严重度：P1：本文第 129 行把 cask 名来源写为「回执登记路径所在的 Homebrew 记录」，但 `homebrew_cask` 回执路径为 `/Applications/AgentDeck.app/Contents/Helpers/agentdeck` 而非 Caskroom，须与架构修订后的离线推导规则同步。处置：OPEN
- **AU-R1-F9（引用，全文见架构评审记录）**｜严重度：P1：更新前状态快照的显式恢复命令未定稿且未纳入本 CLI 界面文档，导致 A10「不兼容时的备份恢复」缺少命令行交互契约。处置：OPEN
- **AU-R1-F12（引用，全文见桌面界面评审记录）**｜严重度：P1：本文第 11–12、133–138 行的逐字符终端标本尚未合入共享原型 `prototype/` 的 CLI 页；按 `docs/documentation-workflow.md:235-249,405-410`，须在批准 `tasks.md` 分解前补入共享原型并通过最终界面评审。处置：OPEN

#### 🟡 建议改进

- **AU-R1-F3（引用，全文见需求评审记录）**｜严重度：P2：本文第 32、74、113 行的 `brew update && brew upgrade kitdine/tap/agentdeck` 与 `requirements.md:77-78`（`brew upgrade <formula>` / `brew upgrade --cask <token>`）写法不统一，须全专题对齐（并给出 Cask 与 RC 样例）。处置：OPEN

#### 🟢 优点

- 命令职责边界干净：`update status` 严格离线、`update check` 显式联网且仅发一次请求，CLI 对所有渠道均不下载、不安装、不替换。
- 隐私与所有权处理得当：非所有者执行 `update check` 零请求直接返回 `update_unavailable`，`update status` 离线可用且不输出回执路径、安装标识或可执行文件路径（交由 `doctor` 承担）。
- 明确要求窄终端下 `Next` 命令行不得在命令中间插入换行或省略号，保证整行可复制。

#### 📝 总结

- **评审者与方法**：独立冷上下文评审 Worker（Antigravity harness，模型 Gemini 4 Neon，XHigh 档位）。对照 `docs/documentation-workflow.md`、`prototype/README.md`、`cmd/agentdeck/main.go`、`cmd/agentdeck/contract_test.go`、`cmd/agentdeck/testdata/ownership-golden.json`、`packaging/homebrew/agentdeck-app.rb.tmpl` 及本专题其他文档进行只读核对。
- **Reviewed state**：基线提交 `24b081e1ee789595abe661b077a5c3151a28bf27`（分支 `t3/auto-update-design`），全部五个未提交文档 blob 核对一致：
  - `docs/topics/auto-update/requirements.md`：`694fbc2a3b5c089400bce2286cd6dad14ab2a74c`
  - `docs/topics/auto-update/architecture.md`：`7c01bbe34ee3500e3e1730ca6806e1bd9c0213fa`
  - `docs/topics/auto-update/ux/desktop-update.md`：`79422054f9a38d19f35e21c4cf3c66b857ed51ec`
  - `docs/topics/auto-update/ux/cli-update.md`：`84b8a650ff161e8ffbf0420e10b7cfb59681ee16`
  - `docs/topics/auto-update/tasks.md`：`fb834f0b63bf65040dac069c42036ca6b6aeda98`
- **证据命令与退出码**：
  - `git hash-object` 核对 5 个文档 blob：退出码 `0`
  - `python3 scripts/check-docs.py`：退出码 `0`（`Document structural checks passed; no semantic PASS or CE gate is certified.`）
  - `bash scripts/check-topic-docs.sh auto-update`：退出码 `0`
- **未覆盖范围**：本轮未在共享原型 `prototype/` 中渲染或核验 CLI 标本，未运行 Go 合同测试。

## Round 2 — 2026-12-19

### 📋 文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 严重问题

- **AU-R1-F9（引用，P1）**。`docs/topics/auto-update/ux/cli-update.md:17-18,55-76` 允许旧版在独立目录列举和恢复，`docs/topics/auto-update/architecture.md:152-154` 把快照与密钥留在真实根。旧 helper 在另一目录时并非当前所有者。须给出通过所有权守卫的实际调用主体、操作顺序及拒绝输出，详见架构复评。处置：OPEN

#### 建议改进

- **AU-R2-F5（P2）**。位置：`docs/topics/auto-update/ux/cli-update.md:15-20,46-53,82`、`prototype/src/autoUpdate.js:108-126`。
  - 场景与风险：未登记用户直接在交互终端运行 `agentdeck update check`。默认预处理先写隔离根通知，实际 stderr 首行不再是约定的更新错误，`status` 成功的 stderr 也不为空。另外，漏传恢复参数的 JSON 语法错误走退出 2，不能直接套用所有失败均有 `details.reason` 和 `details.next` 的断言。按当前标本做逐字节验收会对同一命令给出两套预期。
  - 依据：`cmd/agentdeck/main.go:791-798,890-899` 默认调用所有权预处理，`cmd/agentdeck/ownership.go:26-30,47-60` 只对特定命令或非 TTY 等情形跳过提示。`docs/specs/cli-design.md:4462-4471` 规定该通知。`cmd/agentdeck/contract_test.go:246-266` 约束语法错误为 invalid_argument，`internal/output/output.go:25-37` 允许省略 details。
  - 建议修复：将现有无通知金标明确限定在非 TTY 或 quiet，补默认 TTY 的通知顺序，或在分层修约中明确更新命令的例外。区分更新业务失败、所有权拒绝与语法错误的信封和退出码。覆盖未登记 TTY、管道及缺参数 JSON。
  - 处置：OPEN
- **AU-R2-F1（引用，P2）**。`docs/topics/auto-update/ux/cli-update.md:24-36,82` 与 `prototype/src/autoUpdate.js:86-95,124-138` 对 RC 用户给出原 RC 包命令，未说明其不能取得展示的稳定版。详见需求复评。处置：OPEN

#### 优点

四种 Homebrew 命令与页面渠道的文本标本清晰。检查、状态、错误及恢复 JSON 图符合既有 v1 顶层结构，业务错误和成功输出分流，恢复提示说明快照之后的变化不包含在内。

#### 总结

- 评审者与方法：同一 Codex harness 的全新冷会话，GPT-6.3 Astra（xhigh），与修复者 GPT-6.2 Sol 不同模型。只读复评上轮发现与修订增量。指定工作树无 CodeGraph 索引，按契约、定向源码和标本核对。将 3 张文本图与 4 张 JSON 图逐项对照共享源码和 Go 信封，检查分轨、TTY 与所有权前处理。断言范围和实际恢复主体尚需明确。
- Reviewed state：`t3/auto-update-design`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27` 加未提交的 `docs/topics/auto-update/ux/cli-update.md` blob `b07560192f5ef939f2173db96eacafa79d36c8db`。标本清单 `prototype/specimens/auto-update/manifest.json` blob `28a026777fc9f0567e9d7bf6dcd0305a8fc5feef`，含 10 项源码与 21 张 PNG 的逐项 Git blob。
- 证据命令与退出码：`git hash-object` 核对五份文档与标本清单，均匹配，退出 0。`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`make check-whitespace`、`git diff --check` 均退出 0。`node --test prototype/src/autoUpdate.test.js` 退出 0（3/3）。`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（通过 Node 预加载仅把浏览器临时目录重定向到授权暂存区，使用现有离线单文件，21/21 复渲字节及清单一致）。已逐张目检 21 张标本，未重新构建单文件。
- 未覆盖范围：未跑 Go、Xcode、Homebrew 操作或外部下载，未访问真实安装、用户状态或 App Group。未实测签名票据、联网、替换和恢复，未执行 A7、A10 或 CEv1 门禁。

#### 上轮发现处置

- AU-R1-F1 CLOSED。`docs/topics/auto-update/ux/cli-update.md:9-20` 已确定命令范围。
- AU-R1-F3 CLOSED。`docs/topics/auto-update/ux/cli-update.md:24-36`、`prototype/src/autoUpdate.js:4-9,86-95` 统一四种命令，未再额外拼接 brew update。
- AU-R1-F7 CLOSED。`docs/topics/auto-update/ux/cli-update.md:24` 引用 `docs/topics/auto-update/architecture.md:56-57` 的离线归属规则，未知 token 不生成命令。
- AU-R1-F9 OPEN。`docs/topics/auto-update/ux/cli-update.md:55-78` 已补快照列表、恢复和拒绝标本，未解决旧版读取受保护源的问题。
- AU-R1-F12 CLOSED。`docs/topics/auto-update/ux/cli-update.md:26-27,78,137` 的七张图均在共享 CLI 页复渲匹配，已纳入设计期评审。
- AU-R1-F14 CLOSED。`docs/topics/auto-update/ux/cli-update.md:13-20,24-53,55-137` 和 `prototype/src/autoUpdate.js:86-171` 已有各渠道英文文案、完整业务成功及失败信封、恢复命令与退出码。新增的 TTY 与通用错误边界见 AU-R2-F5。

## Round 3 — 2026-12-19

### 📋 文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: NOT_VERIFIED

#### 🔴 严重问题

无。上轮指向本命令行界面的发现均已关闭。

#### 🟡 建议改进

无新增发现。实现时按已定的任务 6、13 验证真实终端和管道，保留业务失败、所有权拒绝与参数错误的区别。

#### 🟢 优点

- `docs/topics/auto-update/ux/cli-update.md:24-53,81` 与 `prototype/src/autoUpdate.js:155-180,202-221` 一致。RC 状态保留原轨提示，发现正式版只给发布页，JSON 中升级命令为空。
- `docs/topics/auto-update/ux/cli-update.md:55-77`、`prototype/src/autoUpdate.js:182-201,222-235` 区分当前所有者复制与独立旧程序读取。成功、拒绝、空列表、密钥不可用均有英文输出。标本长行可换行，未见重叠或字符截断。公开信封未混入私有确认元组或安装标识。

#### 📝 总结

本结论限于公共 CLI 设计与标本。`cmd/agentdeck/ownership.go:26-60,63-73` 的通用预处理及拒绝提示需按新命令约定处理，`cmd/agentdeck/main.go:791-799,866-898` 与 `cmd/agentdeck/contract_test.go:246-266` 提供现有语法错误边界。私有恢复助手的接线归任务分解。

- 评审者与方法：同一 Codex harness 全新冷会话，`gpt-6.3-astra`，`xhigh`，与修复者 `gpt-6.2-sol` 不同模型。独立只读复核，逐张查看全部 28 张标本，其中 CLI 为 4 张文本总览、6 张 JSON。对照命令、输出流、退出码、所有权守卫、参数错误及共享原型测试。
- Reviewed state：HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，`docs/topics/auto-update/ux/cli-update.md` blob `0d925b5400f4277d495bea55cb0735471eb30f05`，`prototype/specimens/auto-update/manifest.json` blob `24256e149a0bf7858b436e559d91f215307bb85d`。
- 证据：`git hash-object` 核对五份文档及清单、`python3 scripts/check-docs.py`、`bash scripts/check-topic-docs.sh auto-update`、`git diff --check` 均退出 0。后者仅覆盖已跟踪差异。`node --test prototype/src/autoUpdate.test.js` 退出 0（6/6），`node prototype/tools/auto-update-specimens.mjs --check` 退出 0（28/28，临时浏览器配置重定向至评审暂存目录，截图与源码清单一致）。
- 未覆盖：未运行 Go、Xcode、Homebrew、发布签名或公证流程，未接触真实安装、状态或 App Group。未执行原生 A7、A10，结构检查与网页标本均不证明系统行为。

#### 上轮发现处置

- AU-R1-F9 CLOSED。`docs/topics/auto-update/ux/cli-update.md:17-18,53-75`、`docs/topics/auto-update/architecture.md:156-157` 规定现任所有者访问受保护源，旧 helper 只能打开独立恢复根，越权返回退出 1。
- AU-R2-F1 CLOSED。`docs/topics/auto-update/ux/cli-update.md:24,36,81` 将 RC 原轨升级与发现正式版分开。`prototype/src/autoUpdate.test.js:23-43` 覆盖 Formula 和 Cask 两轨。
- AU-R2-F5 CLOSED。`docs/topics/auto-update/ux/cli-update.md:20,53,81,136`、`docs/topics/auto-update/architecture.md:29` 明示无状态入口免 TTY 隔离通知。`prototype/src/autoUpdate.js:183-201,216-221` 和 `prototype/src/autoUpdate.test.js:45-69,92-99` 区分 TTY、重定向、所有权拒绝和缺参数退出 2，缺参数 JSON 无强制 details。
