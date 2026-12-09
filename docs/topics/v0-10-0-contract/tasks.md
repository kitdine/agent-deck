---
status: active
created: 2026-12-08
updated: 2026-12-09
---

# v0.10.0 版本契约（草案）

来源：`ad-v0100-iteration`。2026-12-08 用户指定「现在并行设计开发，到本地评审验收；Git 交付另定」，并于同日决定把 `codex-auto-review-pricing` 与 `antigravity-t3-acp-source` 纳入 v0.10.0。本契约选择版本成员并定义版本联合验收；各专题或缺陷记录拥有各自的需求、技术方案和验收细则。

契约草案所在分支为 `t3/v0100-contract-design`，起草基线 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`（首稿提交 `08427e35`）。首稿时核对的 GitHub `main` 为 `e36484927f09d91987567da8dd989fb3c533852d`；截至 2026-12-09 仓库 `main` 为 `fe82b2f9`（含 v0.9.0 与 PR122–125），本草案与各成员基线暂不统一刷新，各成员合入前以届时 `main` 为基线并由各自任务核对。该 HEAD 只标识草案的起草基线；实际装配时重新核对目标主线及成员内容。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| tasks.md | [x] | [x] |
| requirements.md | n/a | n/a |
| architecture.md | n/a | n/a |
| `ux/` | n/a | n/a |

## Tasks

| Task | Dev | Review |
| --- | --- | --- |
| 1. `assemble` | [ ] | [ ] |
| 2. `v0-10-0-contract` | [ ] | [ ] |

## 版本成员

| 来源 | 所属专题或处置 | 独立验收边界 |
| --- | --- | --- |
| `ad-bug-codex-subagent-rollout-attribution` | Lane B：`codex-session-tree-attribution`（分支 `t3/codex-session-tree-attribution`，已有提交 `fb9d152f`、`a6b73a8e`、`a107285f`；文档与任务进度见该专题 `tasks.md`） | 分别核对节点自身、通过引用聚合的全部后代和 Guardian 单独小计的用量及花费；树合计包含这三部分。发起者和响应 ID 均已确认、且仅在父侧观察到的 Guardian 请求，暂归发起会话所在树的 Guardian 小计，树和全局各计一次；不计入父自身，不创建虚构子会话，也不增加会话数。找到匹配子记录后，从 Guardian 小计移到子会话自身。普通 fork 独立归属，不计入父会话的后代。逐请求优先采用新格式 `token_usage_record`，仅该请求缺少新格式记录时回退旧格式；排除继承段，覆盖 19 个跨 turn 压缩对的去重，保持既有 schema 不变。 |
| `ad-codex-auto-review-pricing` | `codex-auto-review-pricing` 成员 A（任务 #1–#5；分支 `t3/codex-auto-review-pricing-design`，设计文档尚未提交；文档评审、界面终版阶段与任务进度见该专题 `tasks.md` 及 `reviews/`） | 建立分层模型身份判定（免费政策 → 身份 → 费率），依据可核验证据区分 `response_fact`、`client_named_model`、`scoped_vendor_identity`（须同时命中时刻、端点 `official/exact` 及逐响应明写的凭据渠道证据）、`display_name`、`experimental` 与未知。生产身份表当前仅收 `codex-auto-review` 为 `display_name`、不含已证实区间，无 `response_fact` 且免费政策不适用的调用记为 `model_mapping_unproven`；区间映射、切分与 `response_fact` 路径经注入夹具身份表核对，保持缺证部分可见且不把推断或推定渠道呈现为计价依据。CLI、菜单栏与 Widget 一致呈现映射依据、部分计价与未计价原因；编译期计价版本纳入身份表摘要触发缓存失效；在隔离原生宿主与 2,226 个历史来源文件副本上完成对账，不改核心 schema、请求计价版本与桌面计价呈现版本，以计价架构评审通过的内容为准。 |
| `ad-price-catalog-staleness-hint` | `codex-auto-review-pricing` 成员 B（任务 #6–#9；分支 `t3/codex-auto-review-pricing-design`，设计文档尚未提交；文档评审、界面终版阶段与任务进度见该专题 `tasks.md` 及 `reviews/`） | 在 `settings` 按 `content_sha256` 记录最近一次成功在线确认与最近一次更新尝试（文件导入永不算确认，内置快照沿用其 `retrieved_at`）。按 30 天（720 小时）界定 `current`、`stale`、`unverified`、`unknown`（区分 `time_missing` 与 `time_in_future`）、`unavailable`；`price status`、`usage summary|stats|sessions`（信封顶层价目表时效对象与 `stale` 时的 `price_catalog_stale` 警告）、`doctor` 与菜单栏健康页价目表时效检查项按统一时效规则判定（具体字段名与检查名以成员文档为准；`stale`/`unknown` 告警并点亮页脚点，正常带失败行仅展开不提示条）。目录损坏时 `price status` 与费用报告保留基线报错与退出码，桌面沿用现有恢复并在同日读取已有发布时按条件重投影；不自动联网，Widget 不显示时效，不改核心 schema，以计价架构评审通过的内容为准。 |
| `ad-antigravity-t3-acp-root-as-source` | `antigravity-t3-acp-source`（分支 `t3/9380ae2b`，已有提交 `b0d33b5d`；文档与任务进度见该专题 `tasks.md`） | 枚举 `<home>/.t3/userdata/providers/antigravity/<实例>/antigravity-acp`（安全字符集名、256 子项 / 64 根上限、逐级 `O_NOFOLLOW` 白名单，仅读摘要库及侧车、两种日志和补全用会话库，排除 `settings.json`/`cache/`/`log/` 与自定义 `T3CODE_HOME`）。与原生根按逻辑 CLI 路径和响应键去重（主日志优先，CLI → App → IDE → ACP 按实例名升序）；按家族隔离摘要复核、项目借用与失败，任一根失败或枚举不完整时阻止误删与摘要改写；归入 `official`、`exact`、`effective_route`、`personal_subscription`。`watch` 指纹与 Desktop FSEvents 只请求来源刷新而不触发直接本地额度重检；不可读记录使用不含实例目录名的记录键，两个数据库、输出及便携备份不落盘、不输出实例目录名；保持 Core Schema 40、解析器、读取器、wire 与 App Group 版本不变；完成合成夹具测试、隔离冻结真实副本对账及英文发布说明条目。 |
| `ad-empty-state-lock-blocks-all-scans` | Lane A，按 2026-12-08 用户决定防止新版产生空锁或残缺锁（分支 `t3/empty-state-lock-triage`，已有提交 `990278b0`、`a4011f28`；评审与状态见该分支修复记录） | 新版只在锁内容完整后发布。发布前进程中断时，后续扫描仍可取锁。旧版遗留的空锁或残缺锁保留原文件，经人工确认后恢复。活跃持有者在整个持有期间保有独占权，正常释放后才交给下一位持有者。 |
| `ad-bug-statusline-capture-identity-refresh-race-flake` | Lane A，test-only 修复（分支 `t3/statusline-capture-race-flake-fix`，已有提交 `988a1743`、`0e99729e`；评审与状态见该分支修复记录） | 仅修改 `internal/quota/claude_local_commit_test.go` 与其修复记录，不修改生产代码及 `200ms` 生产期限。在虚拟时钟气泡内隔离竞态等待并按气泡边界回收全局读池，保留首次争用 `WriteUnresolved`、刷新提交后旧身份 `WriteDropped` 与空 `capture.Windows` 断言，通过竞态重复及变异核对。 |

两个计价成员分别核对并记录结果，装配时按同一完整专题纳入。对计价结果检查 CLI、菜单栏和 Widget 的实际渲染：计价依据与部分未计价状态均可辨认。Memories 来源仅作为会话归属设计输入，仍 deferred，不纳入实现与版本验收。

**新成员范围、非目标与发布载体。**
- `codex-auto-review-pricing`：涵盖成员 A（#1 `identity-table`、#2 `identity-resolution`、#3 `identity-reporting`、#4 `identity-desktop`、#5 `identity-acceptance`）与成员 B（#6 `catalog-freshness`、#7 `freshness-reporting`、#8 `freshness-acceptance`、#9 `freshness-health`）。非目标：生产身份表不设未经证实的推断区间；不读取 `raw_response_completed.guardian`（由 `codex-session-tree-attribution` 承担）；不改核心 schema、请求计价版本与桌面计价呈现版本，以计价架构评审通过的内容为准；不在 Widget 显示价目表时效，不新增系统通知，不自动联网。稳定契约回写载体为其 `tasks.md`「主题收尾：稳定契约回写」（覆盖 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`）。发布说明条目目前尚未在计价成员文档中落地，属前置要求：主控已要求 `codex-auto-review-pricing` 在其 `tasks.md` 补入发布说明条目专节（比照 `antigravity-t3-acp-source` 的同名专节），补入并通过评审后以其为载体；本契约不写正文。
- `antigravity-t3-acp-source`：涵盖 4 个任务（1. `acp-root-admission`、2. `acp-source-discovery`、3. `acp-watch-refresh`、4. `acp-acceptance`）。非目标：本版不标示「经 T3 派发」；不做存量导入的应用内提示；不为经 T3 派发的会话另设辅助会话规则；不支持自定义 `T3CODE_HOME` 或其他 T3 提供方；不将 ACP 路径纳入扩展清点、额度门禁、StatusLine 或可执行文件查找；不修改 T3 文件；不提升 Core Schema 40 及任何解析器、读取器、wire 或 App Group 版本。发布说明载体为其 `tasks.md#发布说明条目`（英文，`## Features` 与 `## Upgrade and Compatibility`，覆盖需求第 17 项六点且不含具体 Token 或金额数字，并写明删去 v0.9.0 与 v0.9.0-rc.4 的已知局限条目）；稳定契约回写载体为其 `architecture.md#12-契约改动清单`。

**成员间重叠、Schema 版本与合入顺序。**
- **Core Schema 与版本常量**：所有入选成员均保持 Core Schema 40 不变，无表结构或迁移号冲突（`empty-state-lock` 仅改锁发布；`statusline-capture-race-flake-fix` 仅改测试；`codex-session-tree-attribution` 沿用 Core Schema 40，仅调整解析游标版本与派生缓存头 `TreeIndex`；`codex-auto-review-pricing` 不改核心 schema、请求计价版本与桌面计价呈现版本，以计价架构评审通过的内容为准；`antigravity-t3-acp-source` 不改 schema、解析器、读取器、wire 与 App Group 版本）。
- **文件、接口与金标/夹具交叉**：
  1. `codex-auto-review-pricing`（9 个任务）与 `codex-session-tree-attribution` 的逐任务交集与性质如下（两成员各自文档与任务进度见各自 `tasks.md`）。**依据与时点声明**：下表文件集合取自 2026-12-09 的成员任务矩阵（`codex-auto-review-pricing` 任务矩阵尚未通过评审）以及 `codex-session-tree-attribution` 已提交改动（`a6b73a8e`）与 `terminal-and-json`（任务 3）在 `cmd/agentdeck` 的在途改动；只覆盖任务矩阵明确点名的文件，矩阵未点名的测试文件不在交集统计内；各任务实现前须在届时基线重新计算交集。

     | 计价任务 | 与会话树重叠的文件／生成基线 | 性质（文本层或语义） |
     | --- | --- | --- |
     | #1 `identity-table` | `internal/usage/request_pricing.go`、`internal/usage/usage.go`（`a6b73a8e`）；另有派生缓存头耦合（`internal/desktop/derived_cache.go`） | **文本层**（同文件不同区域改动）；另：`internal/desktop/derived_cache.go` 的缓存头同时含计价编译版本与会话树新增的树索引标识（`TreeIndex`），#1 改变计价编译版本后，涉及该缓存头的端到端缓存失效与复用回归由 #4 在含后者的基线上验证 |
     | #2 `identity-resolution` | `internal/usage/usage.go`、`internal/usage/request_pricing.go`、`internal/usage/catalog_pricing_test.go`（`a6b73a8e`） | **语义交叉** + 文本层：`a6b73a8e` 在 `internal/usage/usage.go` 修改了 `readPriceResolver.priceForEvent`，对非执行作用域事件（如仅父侧观测到的 Guardian 转发响应）直接返回未归因路由，计价 #2 的路由取证与诊断路由判定均依赖该方法，这一交叉由计价 #2 在其包级验证里、于届时基线上核对，计价任务矩阵须在该任务开工前补入对应验证条目；`internal/usage/catalog_pricing_test.go` 亦不只是文本层，`a6b73a8e` 改写了其中涉及 Guardian 与懒回填用例的行为期望（旧版来源须先整体重放且内部继承 meta 不重置已证 owner 设置），属于计价 #2 须保持通过的基线变化；`request_pricing.go` 为文本层重叠 |
     | #3 `identity-reporting` | `internal/usage/usage.go`、`internal/usage/pricing_report.go`（`a6b73a8e`）；`cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）） | **语义交叉** + 文本层：`a6b73a8e` 改写了 `usage.go` 的树作用域汇总遍历并在 `pricing_report.go` 新增树计价折算合并，须与 #3 的映射与未计价汇总口径一致；`cmd/agentdeck/main.go` 为文本层重叠，且 #3 经 `pricing_text.go` 输出的调用明细由会话树 `terminal-and-json`（任务 3）改动的 `session show` 与交互式查看器路径（`session_show_text.go`、`session_viewer.go`、`session_viewer_data.go`）消费 |
     | #4 `identity-desktop` | `internal/usage/presentation.go`（`a6b73a8e`）；派生缓存头耦合（`internal/desktop/derived_cache.go`）；夹具生成器基线（`internal/desktop/fixtures_test.go`） | **语义耦合 + 夹具基线** + 文本层：`presentation.go` 为文本层重叠；`internal/desktop/derived_cache.go` 的缓存头同时含计价编译版本与会话树新增的树索引标识（`TreeIndex`），#4 负责的缓存失效与复用回归须在含后者的头部上验证；`a6b73a8e` 改动了夹具生成器 `internal/desktop/fixtures_test.go`，`desktop/fixtures/v1/snapshot-complete.json` 与 `snapshot-empty-client.json` 两份桌面夹具须由含该生成器的基线再生（#4 不改 `cmd/agentdeck/main.go` 与 `internal/usage/usage.go`） |
     | #5 `identity-acceptance` | `cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）；若 #6/#7 先实现则复用该处改动）；原生验收共用脚本与宿主（见第 4 点） | **文本层**（与 `terminal-and-json`（任务 3）改动位置分离）；但专题内依赖 #3、#4，历史副本对账须以含会话树任务 1 至 3 通过评审的产品代码为合并基，且与会话树 `isolated-acceptance` 共用注册检查脚本与本机 WidgetKit 宿主 |
     | #6 `catalog-freshness` | `internal/usage/usage.go`（`a6b73a8e`）；`cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）） | **文本层**（改动位于价格状态与时钟接入路径，与会话树改动位置分离；无上游计价任务依赖） |
     | #7 `freshness-reporting` | `internal/usage/usage.go`（`a6b73a8e`）；`cmd/agentdeck/main.go`（`terminal-and-json`（任务 3）） | **语义交叉** + 文本层：`a6b73a8e` 重构了会话列表与统计读取路径，会话树 `terminal-and-json`（任务 3）调整了 `cmd/agentdeck/main.go` 中的 `usage sessions` 调用、信封覆盖包装及文本渲染入口；计价任务矩阵对旧 `usage sessions` 调用与渲染形态的假定在含会话树任务 1 至 3 通过评审的产品代码基线上会过期，#7 须按该基线的实际形态接入信封顶层价目表时效字段、警告与文本提示（具体字段名以成员文档为准） |
     | #8 `freshness-acceptance` | 无直接文件重叠 | **零直接文件重叠**，但在 `codex-auto-review-pricing` 内部依赖 #7 与 #9，须待两者在含会话树任务 1 至 3 通过评审的产品代码基线上完成后推进 |
     | #9 `freshness-health` | `cmd/agentdeck/main.go`（`terminal-and-json`（任务 3））、`internal/desktop/serving_cache_test.go`（`a6b73a8e`）；夹具生成器基线（`internal/desktop/fixtures_test.go`） | **夹具基线** + 文本层：`main.go`（`doctor` 时钟传入）与 `serving_cache_test.go` 为文本层重叠；`a6b73a8e` 改动了夹具生成器 `internal/desktop/fixtures_test.go`，`desktop/fixtures/v1/snapshot-complete.json` 与 `snapshot-empty-client.json` 两份桌面夹具须由含该生成器的基线再生 |

     另：两成员设计阶段均触及共享原型 `prototype/src/Cli.jsx`（会话树提交 `fb9d152f` 与计价未提交设计稿修改位置隔行，三方合并无冲突）。
  2. `codex-auto-review-pricing` 内部共用文件：`cmd/agentdeck/main.go` 由 #3、#5、#6、#7、#9 共用（#4 不改此文件）；`internal/usage/usage.go` 由 #1、#2、#3、#6、#7 共用（#4 不改此文件）；`cmd/agentdeck/e2e_test.go` 由 #6、#7、#9 共用（#5 与 #8 不改此文件）；`cmd/agentdeck/testdata/phase7/gui-json-contract.json` 由 #3、#4、#6、#7、#9 共用；#4 与 #9 共用 `apps/macos/AgentDeckShared/DesktopWire.swift`、`apps/macos/AgentDeckApp/DesktopCopy.swift`、`MenuBarViewModel.swift`、`Localizable.xcstrings` 及三份桌面逐字节生成产物（`desktop/fixtures/v1/snapshot-complete.json`、`desktop/fixtures/v1/snapshot-empty-client.json`、`cmd/agentdeck/testdata/snapshot-performance/synthetic-snapshot.json`），#9 另改 `desktop/fixtures/v1/health-vocabulary.json`、`desktop/fixtures/v1/verify.swift` 与 `internal/doctor/doctor_test.go`。专题内部的任务依赖与金标再生次序以 `codex-auto-review-pricing` 通过评审后的 `tasks.md` 为准。
  3. `antigravity-t3-acp-source`（任务 1–4）与 `codex-session-tree-attribution`（任务 1–5，含 `a6b73a8e`）及其他在途成员均无生产代码文件重叠；任务 4 修改 `cmd/agentdeck/e2e_test.go`（与 `codex-auto-review-pricing` #6、#7、#9 共用该文件）。ACP 任务 4 设有 `cmd/agentdeck/testdata/phase7/gui-json-contract.json` 形状不变的停止规则（变化即停下来报告）；当 `codex-auto-review-pricing`（#3/#4/#6/#7/#9）合法改变并重生成该金标时，ACP 任务 4 的停止规则以届时 `main` 上的该金标为基线（仅校验 ACP 自身改动不引入形状变化，而非要求金标停留在计价合入前的旧形状）。
  4. 原生验收脚本与宿主共用：`codex-session-tree-attribution` 的 `isolated-acceptance`（任务 4）与 `codex-auto-review-pricing` #5 共用 `scripts/check-macos-widget-registration.sh`（#5 扩展该脚本的注册前检查选项并保持默认调用行为不变）与本机 WidgetKit 宿主。两个原生验收必须串行执行，并在脚本变更后的基线上运行。
  5. 规范文档与版本历史交叉：`antigravity-t3-acp-source` 任务 4、`codex-session-tree-attribution` 的 `contract-closure`（任务 5）与 `codex-auto-review-pricing` 主题收尾均修改 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`。其中 `antigravity-t3-acp-source` 任务 4 已明确在 `docs/specs/cli-design.md` 末尾版本历史表新增版本行，其余成员是否新增版本行视各自收尾而定；凡同时修改该表的成员，后合入者须基于届时最新 `main` 顺延版本号。
  6. `empty-state-lock-triage`（`internal/store/store.go`、`internal/store/lock_publication_test.go` 与修复记录）及 `statusline-capture-race-flake-fix`（`internal/quota/claude_local_commit_test.go` 与修复记录）与其他所有成员无文件或夹具重叠。
- **合入顺序与实现基线**（区分「整个专题的合入」与「任务的实现基线」，并按上表「性质」列决定实施次序）：
  - 两个独立 Lane A 修复（`empty-state-lock-triage` 提交 `990278b0`、`a4011f28`，`statusline-capture-race-flake-fix` 提交 `988a1743`、`0e99729e`）与其他成员无重叠，获交付授权后可优先合入 `main`。
  - `antigravity-t3-acp-source`（任务 1–4）与 `codex-session-tree-attribution`（任务 1–5，含 `a6b73a8e`）无生产文件重叠，可并行实施并各自按整专题合入 `main`；两者仅在收尾阶段共用 `docs/specs/cli-design.md` 与 `docs/specs/cli-manual.md`，后合入者基于届时最新 `main` 文本叠加修改（若同时更新版本历史表则顺延版本号）。
  - `codex-session-tree-attribution` 与 `codex-auto-review-pricing` 的基线与合入边界：
    - **整专题合入次序**：`codex-session-tree-attribution` 整个专题先于 `codex-auto-review-pricing` 整个专题合入 `main`。但会话树合入 `main` 属于需要用户另行授权的 Git 交付动作；按用户当前指令，v0.10.0 内容完成后再开 PR，主控已就「会话树 PR 先行合入 `main`」还是「计价以会话树分支上评审通过的提交为本地实现基线」请用户决定，尚未答复。
    - **按性质分两类推进计价任务**（计价架构、任务矩阵及发布说明条目专节通过评审后启动）：
      1. **文本层重叠且无上游第二类依赖的任务（#1、#6）**：可在当前 `main` 上先行实现，并入计价专题分支或版本装配时承担变基与重核责任（其中 #1 另有派生缓存头耦合，其端到端回归后移到 #4，在含 `TreeIndex` 的基线上复核；#6 的 `e2e_test.go` 与 `gui-json-contract.json` 在基线合流时重核并按需再生）。
      2. **语义交叉、派生缓存耦合或夹具生成器基线任务（#2、#3、#4、#7、#9），以及专题内依赖它们的验收任务（#5 依赖 #3/#4，#8 依赖 #7/#9）**：须以含 `codex-session-tree-attribution` 任务 1 至 3（`rollout-attribution`、`tree-projection`、`terminal-and-json`）通过评审的产品代码为实现基线（重点核对 `readPriceResolver.priceForEvent` 语义交叉、`catalog_pricing_test.go` 行为期望、`derived_cache.go` 缓存头耦合、会话树 `terminal-and-json`（任务 3）后的 `usage sessions`/`session show` 形态，并在该基线上再生桌面与端到端金标）；会话树任务 4、5 若再引入代码修复，由计价相应任务变基并重核。该基线的承载形式（合入后的 `main` 还是会话树分支上评审通过的提交），待用户决定后在本契约登记。
  - 各成员合入前均以届时 `main` 为基线并由各自任务核对（ACP 与计价在 `cmd/agentdeck/e2e_test.go`、`gui-json-contract.json` 与 `docs/specs/` 上的交叉按上文规则处理）；本契约草案与各成员设计基线暂不统一刷新。

## 联合验收

对组合了入选改动的同一候选，用可重复输入贯通锁发布与恢复、扫描、会话树、计价投影、Antigravity T3 ACP 来源及 statusline 竞态回归：

1. 两个进程竞争同一把锁时，只有一个能取得它。让持有者保持活跃并在持有期间再次发起竞争，确认锁未被替换、竞争者始终无法取锁或开始扫描；持有者正常释放后，确认下一位持有者能取锁并完成扫描。新版进程在发布前中断后，后续扫描应能完成。分别预置旧版空锁和残缺锁，确认系统提示人工处理且保留原文件，再在隔离夹具中完成人工确认与恢复，验证扫描恢复。
2. 同一组合夹具包含用量可区分且非零的父自有请求、子与更深层后代的自有请求、独立普通 fork 的自有请求，以及发起者和响应 ID 均已确认的 Guardian 请求，并同时包含有价与未计价调用。逐请求预先列出归属、用量、按已确认计价依据算出的金额及未知金额项；未知金额保持未计价，不按零元处理。分别核对父自身、全部后代、Guardian 小计、树合计、独立 fork 和全局合计。仅有父侧记录时，Guardian 请求只进发起会话所在树的 Guardian 小计，父自身与会话数不变；匹配子记录到达后，该请求从小计移至真实子会话，不再单计。重复输入、重扫及子记录先到时，每个请求在其所属树和全局各计一次，最终归属一致；同一计价依据下，迁移前后的树与全局计价总额稳定，未知金额仍可见。
3. 针对同一数据和相同汇总口径查看 CLI、菜单栏、Widget 实际输出；金额、计价依据及部分未计价状态在相应投影中一致：在默认构建下核对生产身份表（无 `response_fact` 且非免费的 `codex-auto-review` 呈现 `model_mapping_unproven`）；注入夹具身份表下的已证实区间、`response_fact` 与部分缺价状态核对走计价成员带验收标签的构建与验收宿主，该路径的证据不构成对发布构建的证明。单独用过期和未过期的本地价目表核对 CLI `price status`、费用报告、`doctor` 时效提示及菜单栏健康页价目表时效警告与同日重判（具体字段名与检查名以成员文档为准）。交叉核对 `usage sessions` 输出：同一结果中同时携带会话树字段与信封顶层的价目表时效字段（具体字段名以两成员文档为准），原有数组形状不变，既有警告码与 `partial` 语义保持，两个成员新增的警告并存。
4. 在隔离临时 home 中预置原生 Antigravity 根与多个合成 ACP 实例根（含跨根同 `conversation_id` 副本、主备日志、缺模型名需补全会话库、`app_data_dir` 合法与非法样本、白名单外 `settings.json`/`cache/`/`log/` 标记、零值时间摘要行及虚构实例目录名）。核对首次扫描、`usage`/`session`/`doctor`/`backup`/`watch` 与 Desktop 监视路由：同一次响应只计一次、按优先级去重并归入 `official`、`exact`、`effective_route`、`personal_subscription`；任一 ACP 根不可读或超上限时，原生会话与其他正常 ACP 实例不重读、不标部分覆盖且不误删或误改写为只有摘要；删除实例且完整重枚举后索引移除而历史用量保留；ACP 事件只请求来源刷新而不触发直接本地额度重检，`watch` 对稳定根级问题不反复重扫；两个数据库字节、扫描警告、JSON/NDJSON、`doctor`、Desktop 健康与便携备份归档均不含白名单外标记或实例目录名。另在隔离冻结副本上按执行守卫完成真实副本对账，并核对 `antigravity-t3-acp-source` 英文发布说明条目。
5. 核对 `statusline-capture-race-flake-fix` 在组合候选上的范围与稳定性：除 `internal/quota/claude_local_commit_test.go`（及其修复记录）外无该成员引入的生产代码差异，`200ms` 生产期限保持不变，并在组合候选上重复运行对应竞态用例全部通过。

## 装配与版本收口

- 本地候选：逐项核对成员自己的评审与验收输入，记录实际候选的基线、成员内容标识和联合验收结果。结果只覆盖该本地候选。
- `assemble`：另获 Git 交付授权后，依 [版本装配](../../../.agent-instructions/branching.md#merging-is-a-contract-topic-action) 核对实际 `main` 及成员提交，分类装配操作，在 `reviews/assemble.md` 记录源、目标与结果标识、独立集成评审和适用证据。评估与本地候选的差异，复核受影响的联合验收条件。
- `v0-10-0-contract`：以实际装配结果为准，核对各项入选成员验收与版本联合验收，统筹 `docs/specs/cli-design.md`、`docs/specs/cli-manual.md` 与版本发布说明的收口，按[文档工作流](../../documentation-workflow.md#status-ownership-across-worktrees)完成版本契约与集成状态的收口。其中，除 `antigravity-t3-acp-source` 与 `codex-auto-review-pricing` 各自的发布说明载体外，`codex-session-tree-attribution`（Codex 用量与会话解析版本升级导致的首次整体重读及旧版回退/混用影响）与 `empty-state-lock-triage`（新版原子发布锁及旧版或断电遗留空锁、残缺锁保留原文件并经人工确认后恢复的用户可见行为）两项的升级、回退与已知局限条目，由本任务在统筹发布说明时依据各成员架构文档与修复记录产出。发布以另行授权的确切候选和[发布门禁](../../../.agent-instructions/branching.md#releasing)为准。
