---
status: active
topic: helper-resident-service
subject: requirements.md
---

# requirements.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7.0/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- **`HRS-R1-F1` [P1] — D4 性能门槛与 2026-12-19 真实用户决定冲突，导致 `load-control` 依赖死锁**
  - **位置**：`docs/topics/helper-resident-service/requirements.md:7, 21-24, 30`（联动影响 `docs/topics/helper-resident-service/architecture.md:7, 72`、`docs/topics/helper-resident-service/tasks.md:27, 35, 51, 71, 75`）
  - **风险**：2026-12-19 真实用户明确裁定 D4 为「先测基线再定数值」（采样前不定数值，等 T2 与 I3 同负载基线实测后回报用户再定）。现稿仍将 D4 写为「采用架构预注册预算 / 须在采样前冻结」，把一组建议数值（空闲平均 CPU 增量 ≤0.2 个百分点、RSS 增量 ≤32 MiB、启动数与中位延迟各降 ≥10%、整轮刷新与写锁等待 p95 增量 ≤max(5%, 10 ms)）作为推荐门槛，并在 `tasks.md:35` 让 `1. load-control` 依赖「D4 预批」。这直接造成依赖死锁：`load-control` 须先产出基线供用户定 D4，却反被「D4 预批」阻挡；又因 `5. read-routing` 依赖 `1`，进而级联阻塞 `1 → 5 → 7 → 8 → 9 / 10 → 11`。
  - **依据**：Beads `ad-helper-resident-service` 2026-12-20 03:55 评论（记录 2026-12-19 19:56 PST 真实用户 D1–D4 决定）；`docs/topics/helper-resident-service/requirements.md:21-24`；`docs/topics/helper-resident-service/architecture.md:72`；`docs/topics/helper-resident-service/tasks.md:27, 35, 51, 71, 75`。
  - **建议修复**：
    1. 在 `requirements.md` 同步记录 2026-12-19 真实用户对 D1–D3 的既定决定，并将 D4 改为两步流程：采样前不冻结数值，待 T2 与 I3 优化基线落地后由 `load-control` 实测并汇报原始分布给用户，由用户冻结 D4 数值门槛后再执行 `load-comparison` 达标判定与默认切换。
    2. 在 `architecture.md:72` 将现有具体数值明确降格为「待基线后供用户定值时参考的候选指标/示例，非已批准门槛」，改写为「先测基线 → 报用户定 D4 数值 → 对比验收」流程。
    3. 在 `tasks.md` 移除 `1. load-control` 对「D4 预批」的前置依赖（改为仅依赖 T2-L/C/P 稳定与 I3 优化基线，产出基线报告送用户定 D4），明确因 D4 数值未冻结而受阻的任务为 `10. load-comparison` 的达标判定环节与 `11. resident-default`。
  - 处置：OPEN

#### 🟡 建议改进

无

#### 🟢 优点

- **版本契约与需求输入核对一致**：`docs/topics/helper-resident-service/requirements.md:7` 引用的 `v0-11-0-contract/tasks.md` 设计输入 blob 实测为 `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`，与版本契约一致，且完整对应 T4 要求的 A5、A6、A7、A10。
- **专题边界清晰且无越界**：明确排除系统服务、LaunchAgent、新增网络监听、登录项、凭据、数据库模式与公共命令；明确 T2 管写入口、I3 管结算、T6 管更新授权与安装、T7 独占账号/窗口/过期策略、T5 管外观、无 OpenCode 额度且无新增交互表面，与 `apps/macos/AgentDeckWidget/AgentDeckWidgets.swift:1-80`（Widget 只读 App Group 投影）及版本契约边界一致。
- **D1–D3 与 2026-12-19 用户决定一致**：托管方式（App 托管只读常驻进程）、停止与恢复（随 App 退出、故障后按需重建）及 CLI 契约边界（允许 App 从属读取进程、CLI 仍禁止守护化）方向正确。

#### 📝 总结

- **评审者与方法**：独立冷上下文 Worker，Antigravity `gemini-4-neon` high，请求 `v0110-t4-design-review-01`（作者为 Codex `gpt-6.3-astra`）。只读核对设计文档、版本契约、Beads 记录与仓库现行源码，并运行 `python3 scripts/check-docs.py`。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`
  - 基线 HEAD：`24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/helper-resident-service/requirements.md`：`89be837b64b72f4813ba9244f5c163644801de3d`
  - `docs/topics/helper-resident-service/architecture.md`：`96d400cc511f110d56701248a2661acd5da1c33b`
  - `docs/topics/helper-resident-service/tasks.md`：`df520faa3a0683a194026ebe96fe44f93a70c9a5`
- **证据命令与退出码**：
  - `git rev-parse`、`git status --short`、`git hash-object`（三份草稿）、`python3 scripts/check-docs.py`、`agentdeck-bd show ad-helper-resident-service`：退出码 `0`（`check-docs.py` 通过结构检查）。
  - `git hash-object` 核对 `v0-11-0-contract/tasks.md`：退出码 `0`（实测 `9f0ba4d8b6dfcbef1635c08146231cf3317c1534`）。
  - 只读代码检索（`rg` / 文件读取核对 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md`、`apps/macos`、`cmd/agentdeck`、`internal/`）：均退出码 `0`。
- **未覆盖范围**：按只读设计评审预算未运行 Go/Swift/Xcode 测试套件、未编译、未启动 App、未访问真实 `~/.agentdeck`；未核查 T2、I3、T6 独立工作树内尚未合入基线的草稿；不涉及系统辅助功能验收。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

无

#### 🟡 建议改进

无。本轮新发现 `HRS-R2-F1`、`HRS-R2-F2` 归属架构文档，`HRS-R2-F3` 归属任务文档，均不要求修改需求条文，见[架构记录](architecture.md)与[任务记录](tasks.md)。

#### 🟢 优点

- **D1–D4 与真实用户 2026-12-19 决定逐条一致**：`docs/topics/helper-resident-service/requirements.md:19-23` 记录 App 托管只读常驻子进程、随 App 退出且故障后按需重建、空闲不轮询、契约只放开 App 从属读取进程而 CLI 仍禁止守护化；D4 写成「load-control 在 T2 与 I3 整合后测同负载基线 → 主控报原始分布 → 用户定数值」，并明确数值只约束对比达标与默认切换，不阻塞设计批准或基线采样。全文已无任何预设门限数值（`rg '≤|≥|MiB|%|预批|预注册|冻结'` 在需求中零命中）。
- **全版本用量规则已落入需求**：`requirements.md:23` 写明已计入用量不因来源删除或移走而撤回，重现与迁移排重，只有另有证据的更正或替代事实接管才改变原贡献。
- **边界与版本契约对齐**：`requirements.md:25` 排除服务、LaunchAgent、监听、登录项、凭据、模式与公共命令，并划清 T2/I3/T6/T7/T5 的所有权；`requirements.md:29-31` 的 A5、A6、A7、A10 与版本契约 `docs/topics/v0-11-0-contract/tasks.md:36, 71-76`（契约工作树，blob `9f0ba4d8b6dfcbef1635c08146231cf3317c1534` 已核对）一致，A7 的六种生命周期与契约 A7 的「未启动、已启动、退出、崩溃、睡眠唤醒及升级交接」对应。
- **未把系统辅助功能或 Tab 键盘导航列为验收项**。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker，Claude Code `claude-opus-5-5`，未参与起草或修复。逐条对照第 1 轮记录 `docs/topics/helper-resident-service/reviews/requirements.md` 的风险与建议阅读修订稿，核对版本契约 T4 行、装配顺序与 A5–A10，并抽查 T2、T6 草稿的接口。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/helper-resident-service/requirements.md`：`05efd7d85518cd654ba15f8f6e4eda5b7574544b`
  - `docs/topics/helper-resident-service/architecture.md`：`98bcb1c845d11671af20504baabb10a198574cef`
  - `docs/topics/helper-resident-service/tasks.md`：`8507deb8b98abde9aed428bb8cfb3cc914d897a8`
- **证据命令与退出码**：
  - `git hash-object docs/topics/helper-resident-service/{requirements,architecture,tasks}.md`：退出码 0，与派发 blob 一致。
  - `git -C <契约工作树> hash-object docs/topics/v0-11-0-contract/tasks.md`：退出码 0，`9f0ba4d8b6dfcbef1635c08146231cf3317c1534`。
  - `rg -n '≤|≥|MiB|%|预批|预注册|冻结'`（三份草稿）：退出码 0，需求零命中，架构仅命中既有协议上限 `16 KiB`/`8 MiB` 与「睡眠冻结新投递」，均非 D4 数值。
  - `python3 scripts/check-docs.py`：退出码 0（仅结构检查）。
- **未覆盖范围**：未运行任何测试套件、未构建或启动 App、未读写真实 `~/.agentdeck` 或真实 App Group；未读 Beads 原评论，用户决定以派发说明转述为准；相邻草稿只用于接口核对，不评审其本身。

#### 上轮发现处置

- `HRS-R1-F1`：CLOSED。`requirements.md:22` 已改为先测基线、用户定数值的两步流程，且声明不阻塞设计批准与基线采样；架构 `architecture.md:93-95` 删除全部候选数值，改为「数值栏待基线后填入」；任务 `tasks.md:64` 的 `load-control` 写明不依赖 D4 数值，`tasks.md:100, 104` 只让 `load-comparison` 的达标判定与 `resident-default` 受 D4 数值约束，依赖链无环。

## Round 3 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无

#### 🟡 建议改进

无

#### 🟢 优点

- **需求定稿未被后续修订破坏**：`docs/topics/helper-resident-service/requirements.md` 的 blob 保持为 `05efd7d85518cd654ba15f8f6e4eda5b7574544b`，与第 2 轮 PASS 状态一致。第 3 轮对架构与任务的两项设计补强（按端查询标记与 H1/H9 匿名单向管道交接）均未新增系统服务、LaunchAgent、网络监听、登录项、数据库模式、公共命令或交互表面，与 `requirements.md:19-25` 的 D1–D4 及边界约束保持一致。
- **既有保证与刷新权限未被架空**：架构 `docs/topics/helper-resident-service/architecture.md:59-66` 将在途判定收束到真实外部查询而非泛化锁冲突，避免本地重验或非探测持锁丢弃显式按钮刷新；`architecture.md:87-99` 以父子匿名管道与统一连续时钟起点约束停机交接，维护了 `requirements.md:13-15, 29-31` 中关于刷新权限、CLI 独立性、维护取锁、旧版未退净不得替换以及 A5/A6/A7/A10 的验收要求。
- **D4 两步基线口径持续保持清洁**：三份文档均未引入预设的 D4 数值门槛，仍由 `load-control` 产出基线分布后交用户定值，不阻塞设计批准与基线采样。

#### 📝 总结

- **评审者与方法**：独立冷上下文复评 Worker（Antigravity harness，Gemini 4 Neon，High 档位），未参与起草与修复。核对三份文档 blob 与基线 HEAD，交叉验证第 3 轮对架构和任务的修订是否架空 `requirements.md` 的目标、D1–D4、边界及 A5/A6/A7/A10，并核对版本契约 `docs/topics/v0-11-0-contract/tasks.md`（契约工作树只读）与 `python3 scripts/check-docs.py`。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`
  - `docs/topics/helper-resident-service/requirements.md`：`05efd7d85518cd654ba15f8f6e4eda5b7574544b`
  - `docs/topics/helper-resident-service/architecture.md`：`8915015aec072b4e519ff00934c92e0480bfc7e1`
  - `docs/topics/helper-resident-service/tasks.md`：`80c3f9c126d6f73ac2ca102594324fcc63346669`
- **证据命令与退出码**：
  - `git rev-parse --abbrev-ref HEAD`、`git rev-parse HEAD`、`git hash-object docs/topics/helper-resident-service/{requirements,architecture,tasks}.md`、`git status --short`：退出码 0，blob 与派发一致。
  - `python3 scripts/check-docs.py`：退出码 0（仅文档结构检查，不代表语义通过或完成门禁）。
  - `rg -n '≤|≥|MiB|%|预批|预注册|冻结|DesktopRefreshScheduler\b' docs/topics/helper-resident-service/{requirements,architecture,tasks}.md`：退出码 0，无预设 D4 数值或违禁符号引入。
- **未覆盖范围**：按只读复评预算未运行 Go/Xcode 测试套件，未构建或启动 App，未触碰真实状态目录或真实 App Group，未写 Beads 或 CEv1；不验收系统辅助功能与 Tab 键盘导航。

#### 上轮发现处置

无归属 `docs/topics/helper-resident-service/requirements.md` 的第 2 轮发现（`HRS-R2-F1`、`HRS-R2-F2` 归属 `architecture.md` 与 `tasks.md`，`HRS-R2-F3` 归属 `tasks.md`；第 1 轮 `HRS-R1-F1` 已于第 2 轮 CLOSED 且无回退）。

## Round 4 — 2026-12-20

### 📋 设计文档复评

📊 综合评分：9/10

Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无

#### 🟡 建议改进

无。本轮新发现 `HRS-R4-F1`、`HRS-R4-F2` 均归属 `docs/topics/helper-resident-service/architecture.md`，不要求修改 `requirements.md` 条文（`requirements.md:29` 仅按条款引用 H1 与 H4）。

#### 🟢 优点

- **A10 修订完整且无旧更新器残留**：`docs/topics/helper-resident-service/requirements.md:29` 将 A10 更新为隔离装配候选上的 Sparkle 联验——Sparkle 安装代理请求退出时，宿主经 H1 统一排空并完全退出后 Sparkle 才替换应用包，并按 H4 验证原子交换与非原子移包窗口内的 CLI 行为。全文无对已撤销条款（H3、H9、结果管道、30/35 秒截止、维护保持、共用选根前守卫）的引用。
- **既有保证与 D1–D4 边界未被削弱**：`requirements.md:11–23` 完整保留 App 托管私有只读常驻子进程、随 App 退出与按需重建、空闲不轮询、不安装系统服务或 LaunchAgent、无新增监听/权限/数据库模式/公共命令/交互表面、CLI 独立可用、维护取锁、双端分别核对与 D4 先测基线再定数值的两步流程。
- **与 T6 新设计一致**：`requirements.md:23, 29` 与 T6（`docs/topics/auto-update/requirements.md`、`docs/topics/auto-update/architecture.md`）对 T4 的实际依赖范围（H1 统一退出排空、H6–H8 性质、H10 重载及 H4 窗口边界）一致，未把系统辅助功能或 Tab 键盘导航列入验收。

#### 📝 总结

- **评审者与方法**：独立冷上下文只读复评 Worker（Antigravity harness，Gemini Neon，High 档位），未参与起草与修复。逐行核对 `git diff HEAD -- docs/topics/helper-resident-service`、三份历史评审记录（Round 1–3）、T6 Sparkle 2 新设计文档及版本契约相关条款，并运行结构检查脚本。
- **Reviewed state**：
  - 分支：`t3/helper-resident-service-design`，基线 HEAD `c55b80c3`
  - `docs/topics/helper-resident-service/requirements.md`：`8e48e58f1b1eeb0a6797705a59d8673dfadd683a`
  - `docs/topics/helper-resident-service/architecture.md`：`558a38bbed695e119c9b0fb27337b32708c0033f`
  - `docs/topics/helper-resident-service/tasks.md`：`1d347dd27792b942e713fc6d5a9b81b1f546557d`
- **证据命令与结果**：
  - `git rev-parse`、`git hash-object`、`git status -s`、`git diff HEAD -- docs/topics/helper-resident-service`、`git diff --check -- docs/topics/helper-resident-service`：退出码 0，三份文档 blob 与派发期望一致，无空白问题。
  - `python3.14 scripts/check-docs.py`：退出码 0（`Document structural checks passed; no semantic PASS or CE gate is certified.`）。
  - `bash scripts/check-topic-docs.sh helper-resident-service`：退出码 0，文档集合完整无缺失链接。
  - 全文关键字检索（`H3`、`H9`、结果管道、30/35 秒、维护保持、选根前守卫等）：`requirements.md` 零残留命中。
- **未覆盖范围**：只读复评未运行 Go/Xcode 测试套件、未构建或启动 App、未触碰真实状态目录或 App Group、未写 Beads 或 CEv1；不重新评审 Round 3 已通过且未改动的设计决定；不验收系统辅助功能与 Tab 键盘导航。

#### 上轮发现处置

Round 3 已 `PASS` 且无遗留开放发现；本次针对引入 Sparkle 2 后的 A10 修订未引入回退或新缺陷。
