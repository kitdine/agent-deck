---
status: historical
created: 2026-12-02
retired: 2026-12-06
---

# 缺陷：Codex 同一账号始终显示与额度的账号关联未确认

Beads `ad-bug-codex-quota-association-unconfirmed`。v0.9.0，Lane A（用户 2026-12-02 确认）。
工作区 `agent-deck.fix.codex-quota-association-unconfirmed`，分支 `fix/codex-quota-association-unconfirmed`，基线 `3d30c73b1cc22a68beb75766323e74569bf1c711`。

## 现象

本机已安装的 AgentDeck 菜单栏额度页中，Codex 卡「当前登录」行带「?」标记，悬停提示「与额度的账号关联未确认」；Claude 卡同一邮箱显示绿勾。两侧实际是同一个 ChatGPT 账号，codex-cli 为 0.172.0。

只读查询本机核心库 `quota_identities`：Codex 行 `association` 为空、`association_cycle_seq = 0`，即从未确认过，不是后来丢失。同一行最近一次尝试记为 `probe_failed`，成功记录早于它约 5 分钟。

## 根因

1. **生产探测从未提供共同键。** `ProbeCodexCycle` 向 `probeCodexCycle` 传入 `keyReader = nil`，`proof.matched` 恒为 false，`CommitCodexCycle` 永远不会写 `association = 'confirmed'`。架构 A2.1 规定：schema 声明了能与 rateLimits `accountId` 比对的字段时就读入并做进程内逐字节比较；冻结 0.169.1 时没有该字段（`codex-identity-schema-0.169.1.json` 的 `certified_common_key: null`），文档把「恒为 unconfirmed」记为当前事实。
2. **codex-cli 0.172.0 已有共同键。** 在隔离 `CODEX_HOME` 下运行 `codex app-server generate-json-schema --experimental`，`GetAccountResponse` 声明了 `workspaceRouting`，其 `chatgptAccountId` 为必填字符串。不带 `--experimental` 的稳定 schema 与 0.169.1 逐字节相同，不含该字段。对本机已登录账号只读比对，`workspaceRouting.chatgptAccountId` 与 `account/rateLimits/read` 的 `accountId` 逐字节相等；`userId` 与之不等。原始值未输出、未记录。
3. **身份子超时过紧。** `codexIdentityTimeout = 2 s`。0.172.0 的 `account/read` 三次实测为 1.16 s、1.80 s、1.90 s，与本机最近一轮 `probe_failed` 吻合。只接共同键而不放宽超时，确认会间歇丢失。

## 修复边界

- `internal/quota/codex_identity.go`：新增 `codexWorkspaceAccountKey`，只读取 `workspaceRouting.chatgptAccountId` 的非空 JSON 字符串；`workspaceRouting` 缺失或为 null、其中的键缺失或为空串时返回无键，关联保持 `unconfirmed`。`ProbeCodexCycle` 改为传入它。`account/read` 的白名单解码结构按 schema 类型加入 `workspaceRouting.chatgptAccountId`，`workspaceRouting` 不是对象，或键已出现但为 null 或非字符串时，整次解码失败，身份侧记 `parse_failed`，额度侧不受影响（CQA-R1-F1）。只发额度的 `ProbeCodex` 路径不变。
- 同文件：`codexIdentityTimeout` 由 2 s 改为 5 s，与 `DefaultCodexTimeout` 一致。Codex 分支上限 `5 + 5 + 0.5 + 2 = 12.5 s`，现行探测阶段预算 `refreshProbes = 38 s` 由 Claude 分支决定，不变。
- 共同键沿用既有筛查：它进入 `newIdentityForbiddenSet`，不出 adapter、不落库、不进 wire 或日志。
- `internal/quota/testdata/codex-identity-schema-0.172.0.json`：按 0.169.1 的格式冻结三个相关 schema 及源文件 SHA-256，`certified_common_key` 写明两端字段与依据。
- `docs/topics/subscription-account-identity/architecture.md`：A1.3 截止、A2.1 证据说明及 Widget 一节中「当前样本没有共同键」的陈述同步为 0.172.0 事实；A1.5 的总截止、探测阶段式、锁等待余量和持锁周期，以及验收一节引用的合计与锁等待截止，对齐现行调度器（CQA-R1-F2）。
- 不改投影规则、关联降级矩阵、显示文案、wire 取值或 Swift 端。

**请评审判断是否仍属 Lane A 的两点：** 超时由 2 s 改为 5 s，以及共同键只出现在 experimental schema 中。后者若被 Codex 移除，结果退回 `unconfirmed`，不会误报同一账号。

**流程偏差：** 实现先在 canonical `main` 工作区未提交完成，没有经过工作区进入和开发授权。随后按用户要求迁入本工作区，四个文件迁移后经 `cmp` 核对逐字节一致，`main` 已恢复干净。

## 验证

工作机为 Intel macOS、Go 1.27.4。测试只使用合成 `codex` 脚本和临时目录，不触碰真实状态。

- 新增 `internal/quota/codex_identity_association_test.go`：
  - `TestProbeCodexCycleConfirmsThroughWorkspaceAccountKey` 走生产入口，覆盖相等、不等、仅大小写不同、缺失、null、空串、非字符串七种情况。
  - `TestProbeCodexCycleScreensWorkspaceAccountKey`：显示字段携带共同键的值时被拒绝显示。
  - `TestProbeCodexCycleAllowsSlowAccountRead`：`account/read` 延迟 2.5 s 时仍识别成功并确认关联。
  - `TestCodexIdentitySchemaFixtureCertifiesWorkspaceAccountKey`：夹具声明的字段与提取器读取的字段一致。
- **修复前失败：** 把 `ProbeCodexCycle` 的提取器换回 `nil` 后，前三个测试都出现 `--- FAIL`（`equal` 子用例、筛查用例、慢应答用例），没有编译失败。只把超时改回 2 s 时，`TestProbeCodexCycleAllowsSlowAccountRead` 出现 `--- FAIL`。两次变异后源码均已恢复。
- `scripts/run-go-test.sh -race ./internal/quota/ -run '^(TestProbeCodex|TestCodexIdentity|TestRefreshCleanupBudget)'` 在本工作区通过，50 个用例。
- `go vet -mod=vendor ./internal/quota/` 通过。
- 未在 App 界面实测：需要安装含本修复的构建，才能看到 Codex 行变成「与额度同一账号」。
- 全量测试未运行，按项目约定在评审 PASS 后运行一次。

## Review — Round 1

### 📋 Codex 额度账号关联修复评审

📊 总分：7/10

✅ 结论：FAIL

#### 🔴 必须修复的问题

**CQA-R1-F1（P2）共同键类型错误后仍提交成功的身份观测。** `internal/quota/codex_identity.go:36` 的提取器遇到非字符串时返回空键，`internal/quota/codex_identity.go:255` 的身份解码则继续走 `identified`。A2 要求 schema 声明的身份字段类型不符时记 `parse_failed`。当前结果会刷新身份成功记录，并跳过身份失败退避。

- 固定 Go 1.27.4 运行 `scripts/run-go-test.sh ./internal/quota/ -run '^TestProbeCodexCycleConfirmsThroughWorkspaceAccountKey$/^not_a_string$'`，子用例通过。它送入数值 `chatgptAccountId`，并明确断言 `IdentityIdentified`。`internal/quota/codex_identity_association_test.go:25`
- 修复时为缺失的可选 `workspaceRouting` 保留 `unconfirmed`，为类型错误的标识记录 `parse_failed`。回归用例应断言错误类型触发身份失败，同时额度侧仍可成功。归属 `ad-bug-codex-quota-association-unconfirmed`，待修复。

#### 🟡 建议改进

**CQA-R1-F2（P3）A1.5 的更新写入了与现行实现冲突的阶段预算。** `docs/topics/subscription-account-identity/architecture.md:104` 把探测阶段写为 22 s，并在同节用它推导锁等待和周期总截止。调度器采用 `max(Codex 12.5 s, Claude 38 s) = 38 s`，Go 总截止为 50 s，Swift 为 55 s。按实际预算计算，打开 store 与等待锁的初始余量为 `50 − 3.1 − 38 − 2.5 = 6.4 s`。文档中的数值会误导后续超时准入和回归验收。`internal/quota/refresh_schedule.go:13`、`internal/quota/claude.go:13`、`apps/macos/AgentDeckShared/EmbeddedHelperRunner.swift:626`

- 把 A1.5 直接受影响的公式、截止和锁等待余量对齐当前调度器。归属 `ad-bug-codex-quota-association-unconfirmed`，待修复。

#### 🟢 做得好的地方

- 用 0.172.0 在隔离 `CODEX_HOME` 重新生成两套 schema，三个相关文件的 SHA-256 分别与 0.169.1 稳定夹具及 0.172.0 实验夹具一致。使用该版本真实 app-server、合成 ChatGPT 登录及回环 `accounts/check` 响应时，普通握手和实验握手各自成功返回了与合成账号逐字节相等的 `workspaceRouting.chatgptAccountId`。[上游试验夹具](https://github.com/openai/codex/blob/rust-v0.172.0/codex-rs/app-server/tests/common/auth_fixtures.rs#L18)
- 共同键接入既有逐字节比较与显示值筛查。确认仍由联合周期的同一事务写入。5 s 身份截止使 Codex 分支预算为 12.5 s，仍在 Claude 决定的 38 s 探测阶段内。两项变更均可在既有 Lane A 契约内完成。样本的 1.16–1.90 s 说明原截止余量小，历史 `probe_failed` 的单次原因仍未定位。

#### 📝 总结

- 评审者 Codex，2026-12-03。与实现者 Claude Code 分离的只读交付评审。通过工作区 CodeGraph 跟踪调度、探测和原子提交，并核对源代码、定向 Go 用例、上游发布协议和隔离 app-server 应答。
- 评审范围为四个候选文件及本记录界定的修复契约。HEAD `3d30c73b1cc22a68beb75766323e74569bf1c711`，四个候选路径按 `path Git-blob\n` 排序后的 SHA-256 为 `38f7b7a67ddcef82fd9c9f31d765b4fd5da9ef5dfbd41dafd977c9b11d00f55f`。本记录的评审追加内容独立于候选指纹。
- 现有用例复现 CQA-R1-F1，A1.5 源码对照证实 CQA-R1-F2。本轮实际运行使用合成数据。在含本修复的已安装 App 中确认菜单栏投影仍待实测。
- CEv1 WorkUnit `fix:codex-quota-association-unconfirmed`。初次查询返回 `missing_work_unit`。登记候选与本轮证据后，精确候选查询返回 `FAILED`。`regression` 和 `independent-review` 均有本轮失败证据，`failure-first` 缺少可复用的候选绑定证据。

完成门禁：FAILED

#### 下一步指令

修复：fix / codex-quota-association-unconfirmed / CQA-R1-F1、CQA-R1-F2

WORKFLOW_WORKSPACE: agent-deck.fix.codex-quota-association-unconfirmed

## 修复 — Round 1

修复者 Claude Code，2026-12-03，工作区 `agent-deck.fix.codex-quota-association-unconfirmed`，HEAD `3d30c73b1cc22a68beb75766323e74569bf1c711`，改动未提交。

**CQA-R1-F1 -> repaired in candidate.** 先复现：修复前 `not_a_string` 子用例送入数值键并断言 `identified`，用例通过，与评审一致。`internal/quota/codex_identity.go` 的 `account/read` 解码结构加入带类型的 `WorkspaceRouting *struct{ ChatgptAccountID *string }`，只用于类型校验，取值仍由 `keyReader` 完成。类型不符使 `json.Unmarshal` 返回错误，身份侧走既有 `decodeErr` 分支记 `parse_failed`，不刷新成功记录，并进入身份失败退避。`workspaceRouting` 缺失或为 null、键缺失或为 null 时仍是无键，关联为 `unconfirmed`。`TestProbeCodexCycleConfirmsThroughWorkspaceAccountKey` 改为逐例断言身份结果：`not a string` 与新增的 `routing not an object` 断言 `parse_failed`，且额度侧成功、`proof.matched` 为 false；新增 `key absent`、`null key` 断言 `identified` 且未匹配。

**CQA-R1-F2 -> repaired in candidate.** `docs/topics/subscription-account-identity/architecture.md` A1.5 对齐现行实现：Swift 总预算 55 s，Go 截止 `D = 开始 + 50 s`（`quota.RefreshTimeout`），Swift 余量 5 s；探测阶段 `P = max(12.5 s, 38 s) = 38 s`，逐项列出与 `refreshProbes` 对应的组成；打开 store 与等待锁 `50 − 3.1 − 38 − 2.5 = 6.4 s`，持锁周期 43.6 s，合计 50 s。验收一节同步为合计 50 s、锁等待截止 6.4 s。锁等待公式本身不变。核对后全文不再出现 37 s、40 s、22 s、9.4 s、27.6 s。

### 验证

- `scripts/run-go-test.sh ./internal/quota/ -run '^(TestProbeCodexCycle|TestCodexIdentity)'`：退出码 0。
- 变异：删除新加的带类型字段后，`scripts/run-go-test.sh ./internal/quota/ -run '^TestProbeCodexCycleConfirmsThroughWorkspaceAccountKey$'` 退出码 1，`--- FAIL` 出现在 `not_a_string` 与 `routing_not_an_object`，无编译失败；源码恢复后经 `cmp` 核对一致。
- `scripts/run-go-test.sh -race ./internal/quota/ -run '^(TestProbeCodex|TestCodexIdentity|TestRefreshCleanupBudget)'`：退出码 0，53 个用例通过。
- `go vet -mod=vendor ./internal/quota/`：退出码 0；`gofmt -l internal/quota` 无输出。
- 全量测试未运行，按项目约定在评审 PASS 后运行一次。在含本修复的已安装 App 中实测菜单栏投影仍待进行。

## Re-review — Round 2

### 📋 Codex 额度账号关联修复复评

📊 总分：8/10

✅ 结论：FAIL

#### 🔴 必须修复的问题

**CQA-R1-F1（P2，仍开放）共同键显式为 `null` 时仍刷新身份成功观测。** 0.172.0 冻结夹具允许 `workspaceRouting` 对象本身为 `null`，其内的 `chatgptAccountId` 类型为字符串。A2 要求已声明字段类型不符时记 `parse_failed`。`internal/quota/codex_identity.go:257` 的 `*string` 将已出现的 `null` 解码为 nil 且返回成功，结果走 `identified`，刷新身份成功记录并跳过失败退避。

- 用 Go 1.27.4 运行 `scripts/run-go-test.sh -race ./internal/quota/ -run '^TestProbeCodexCycleConfirmsThroughWorkspaceAccountKey$'`。10 个子用例通过。`null_key` 明确要求 `IdentityIdentified` 与额度成功，`not_a_string`、`routing_not_an_object` 均已要求 `parse_failed` 与额度成功。`internal/quota/codex_identity_association_test.go:28`、`docs/topics/subscription-account-identity/architecture.md:113`
- 为缺失的键和可空的外层 `workspaceRouting` 保留未确认回退。标识显式为 `null` 时让身份侧走 `parse_failed`，保持额度侧独立成功，并更新 `null_key` 的回归断言及修复记录。归属 `ad-bug-codex-quota-association-unconfirmed`，待修复。

#### 🟡 建议改进

**CQA-R2-F1（P3，新增）A1.5 的 Claude 阶段公式说明漏记闸门发布的写入预留。** `docs/topics/subscription-account-identity/architecture.md:104` 将两个额外的 `W + C` 说明为身份与 usage 写入，随后又在 `/usage` 项内计入 usage 写入。调度器的 `claudeUsageBudget` 已计入一次额度写入，`canPublishGate` 另加 `W + C` 为闸门发布预留。按现有说明逐阶段验收会遗漏这项准入条件。`internal/quota/refresh_schedule.go:355`

- 说明两个额外的 `W + C` 对应身份提交和至多一次闸门发布，`/usage` 项里的 `W + C` 对应额度提交。归属 `ad-bug-codex-quota-association-unconfirmed`，待修复。

#### 🟢 已关闭的发现

- **CQA-R1-F2（已关闭）** 探测阶段为 38 s，Go 总截止为 50 s，Swift 总截止为 55 s，锁等待初始余量为 6.4 s。A1.5 的预算、衍生时长和验收阈值已对齐运行时常量。
- CQA-R1-F1 的数值键和非对象路由场景已修复。两例均把身份标为 `parse_failed`、继续取得额度并保持共同键未匹配。

#### 📝 总结

- 复评者 Codex，2026-12-03。与修复者 Claude Code 分离的只读复评。核对调度器、冻结 schema 和生产探测入口，并运行定向 race 测试。
- HEAD `3d30c73b1cc22a68beb75766323e74569bf1c711`，沿用 Round 1 的四候选路径指纹算法，本轮 SHA-256 为 `41cd708a695eea2e47e8d86ff7417385f8aa7b3483a57c5b497ca23358505846`。冻结夹具 blob 与 Round 1 一致，复用当轮真实 app-server 的握手验证。含修复构建的已安装 App 菜单栏表现仍待实测。
- CQA-R1-F1 的显式 `null` 分支仍开放，CQA-R1-F2 的预算数值已关闭，CQA-R2-F1 记录了本轮新引入的预算说明偏差。
- CEv1 WorkUnit `fix:codex-quota-association-unconfirmed`。登记当前候选及本轮证据后，精确候选查询返回 `FAILED`。`regression` 和 `independent-review` 各有一条当前候选的失败证据，`failure-first` 缺少可复用的候选绑定证据。

完成门禁：FAILED

#### 下一步指令

修复：fix / codex-quota-association-unconfirmed / CQA-R1-F1、CQA-R2-F1

WORKFLOW_WORKSPACE: agent-deck.fix.codex-quota-association-unconfirmed


## 修复 — Round 2

修复者 Claude Code，2026-12-03，工作区 `agent-deck.fix.codex-quota-association-unconfirmed`，HEAD `3d30c73b1cc22a68beb75766323e74569bf1c711`，改动未提交。

**CQA-R1-F1 -> repaired in candidate.** 先确认：Round 1 的 `*string` 把已出现的 `null` 静默解码为 nil，`null_key` 子用例因此要求并得到 `identified`，与复评一致。`internal/quota/codex_identity.go` 新增 `codexDeclaredString`，作为 `workspaceRouting.chatgptAccountId` 的解码类型：只有键出现时才会被调用，`null` 与任何非字符串都返回错误，取值丢弃，仍由 `keyReader` 读取。身份侧因此走既有 `decodeErr` 分支记 `parse_failed`，额度侧独立成功。`workspaceRouting` 缺失或为 null、键缺失或为空串时仍为无键，关联 `unconfirmed`。`null key` 子用例改为断言 `parse_failed`、额度成功且未匹配。

**CQA-R2-F1 -> repaired in candidate.** `docs/topics/subscription-account-identity/architecture.md` A1.5 Claude 阶段说明改为：外层两个 `W + C` 分别预留身份提交和至多一次闸门发布，并注明 `canPublishGate` 成立时 usage 准入额外加一个 `W + C`；括号内为 `claudeUsageBudget`，含 `/usage` 25 s、进程退出 0.5 s、本地补读 0.5 s 与额度提交的 `W + C`。公式与数值不变，仍为 38 s，与 `refreshProbes` 及 `internal/quota/refresh_schedule.go` 的准入一致。

### 验证

- `scripts/run-go-test.sh ./internal/quota/ -run '^(TestProbeCodexCycle|TestCodexIdentity)'`：退出码 0。
- 变异：把字段类型改回 `*string` 后，`scripts/run-go-test.sh ./internal/quota/ -run '^TestProbeCodexCycleConfirmsThroughWorkspaceAccountKey$'` 退出码 1，`--- FAIL` 出现在 `null_key`，无编译失败；源码恢复后经 `cmp` 核对一致。
- `scripts/run-go-test.sh -race ./internal/quota/ -run '^(TestProbeCodex|TestCodexIdentity|TestRefreshCleanupBudget)'`：退出码 0，53 个用例通过。
- `go vet -mod=vendor ./internal/quota/`：退出码 0；`gofmt -l internal/quota` 无输出。
- 全量测试按约定在评审 PASS 后运行一次。含本修复的已安装 App 菜单栏实测仍待进行。

## Re-review — Round 3

### 📋 Codex 额度账号关联修复复评

📊 总分：9/10

✅ 结论：PASS

#### 🔴 必须修复的问题

无。

#### 🟡 建议改进

无。

#### 🟢 已关闭的发现

- **CQA-R1-F1（已关闭）** `codexDeclaredString` 已接入 `account/read` 解码。子键显式为 `null` 或类型错误时，身份侧记 `parse_failed`，额度侧独立成功。外层 `workspaceRouting` 缺失、为 `null` 或其中的键缺失时，关联按既有规则保持 `unconfirmed`。`equal` 仍按逐字节比较确认关联。`internal/quota/codex_identity.go:37`、`internal/quota/codex_identity.go:275`
- **CQA-R1-F2（已关闭）** A1.5 与验收章节的探测阶段 38 s、Go 总截止 50 s、Swift 总截止 55 s 和锁等待初始余量 6.4 s 仍与调度器一致。
- **CQA-R2-F1（已关闭）** A1.5 已将两个额外的 `W + C` 分配给身份提交和至多一次闸门发布，额度提交计入 `claudeUsageBudget`。这与 `canPublishGate` 分支及对应的准入计算一致。`docs/topics/subscription-account-identity/architecture.md:104`、`internal/quota/refresh_schedule.go:355`

#### 📝 总结

- 复评者 Codex，2026-12-03。与修复者 Claude Code 分离的只读复评。核对了生产入口、解析失败分支、冻结 schema 及调度器的预算常量。
- HEAD `3d30c73b1cc22a68beb75766323e74569bf1c711`，沿用 Round 1 四路径算法，候选 SHA-256 为 `6a9b70b0f1b38bf742461e1495db1dfff7708b97e355ee9238a76c7a77a0ba49`。冻结 schema 的 blob 与 Round 1 一致，故沿用针对 Codex 0.172.0 实际握手的隔离观测。
- Go 1.27.4 下的 `scripts/run-go-test.sh -race ./internal/quota/ -run '^(TestProbeCodex|TestCodexIdentity|TestRefreshCleanupBudget)'` 通过，53 个用例通过、零跳过。`go vet -mod=vendor ./internal/quota/` 通过。
- 在临时 Go overlay 中关闭生产取键并恢复 `*string` 解码，只运行 `equal` 和 `null_key`。前者出现 `matched = false, want true`，后者仍标为 `identified` 并触发 `want failure parse_failed`，测试退出码为 1。正常候选两例均通过。overlay 使用合成数据，候选源码与测试保持只读。
- PASS 后执行一次 `scripts/run-go-test.sh ./...`，退出码为 1。用临时 Go overlay 恢复 HEAD 的 `codex_identity.go` 并屏蔽本任务新增测试文件，进行基线与候选对照。`TestIsolatedEndToEndFlow` 两侧均得到 `subscription.projection = null`。`internal/desktop` 的快照夹具与两个订阅投影测试同样失败。四项 Claude 投递闸门测试也在两侧保持 `blocked`。LaunchServices 的主机数上限测试在基线复现超时，候选在定向对照中通过。`TestClaudeProbeWaitDelayBoundsInheritedStdout` 在两侧的定向对照均通过。全量结果仍为失败，合并前需核对该提交的 CI 全量结果。
- 含本修复的已安装 App 菜单栏表现仍待实测。CEv1 WorkUnit `fix:codex-quota-association-unconfirmed` 对精确候选查询返回 `VERIFIED`。`regression`、`failure-first` 和 `independent-review` 共 3 项必需标准有有效证据。

完成门禁：VERIFIED

#### Task checkpoint

Task checkpoint：`ad-bug-codex-quota-association-unconfirmed`，候选 `6a9b70b0f1b38bf742461e1495db1dfff7708b97e355ee9238a76c7a77a0ba49`，CEv1 `VERIFIED`。

提交建议：将四个候选文件和本修复记录作为同一 Lane A 任务签名提交，按授权交付阶段核验范围和署名。

推送建议：取得推送授权并核验签名提交后，推送到 `origin/fix/codex-quota-association-unconfirmed`，PR 目标为 `main`。合并前核对该提交的 CI 全量结果。

#### 下一步指令

提交：fix / codex-quota-association-unconfirmed

WORKFLOW_WORKSPACE: agent-deck.fix.codex-quota-association-unconfirmed
