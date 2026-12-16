---
status: historical
retired: 2026-12-16
topic: antigravity-t3-acp-source
subject: acp-root-admission
---

# acp-root-admission 评审记录

## Round 1 — 2026-12-09

### 📋 独立代码评审

📊 综合评分 7/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-acp-root-admission-review-r1`。Claude Code 在独立冷上下文评审，实际模型 Claude Opus 5.5，effort 为 xhigh。实现作者是 Antigravity 的 Gemini 4 Neon。工作树 HEAD `b0d33b5d`，候选为 `internal/platform/antigravity.go` blob `8e69067041498b9a03610043ce7cbf0cff341645` 与 `internal/platform/antigravity_test.go` blob `36472e629f8fd2106e882f56bd2af0bf130c8c1c`，评审结束时两个文件与开始时相同。

### 🔴 待修复发现

- **ARA-R1-F1 · P2 · open**。位置：`internal/platform/antigravity.go:261-272`。子项的 `fstatat` 返回 ENOENT 以外的错误时，每个合格子项都追加一条相同的容器级问题。探针：容器可读但不可进入、放 3 个合格实例，得到 3 条记录键、类别与稳定标记完全相同的问题，条数最多 256。处置表把它定为一项容器级问题。下游 `source_domain_checkpoints` 以来源路径为主键（`internal/store/serving_generation.go:75`）且接收时不去重，任务 2 按最自然的方式转换会主键冲突。关闭条件：对记录键、类别、稳定标记都相同的问题去重；在类型注释里写明同一记录键可有多个类别，以及 `ContainerPresent` 与 `EligibleEntries` 的语义；补「容器可读但不可进入」用例。
- **ARA-R1-F2 · P2 · open**。位置：`antigravity.go:623-657`，测试 `antigravity_test.go:824-858`。ACP 白名单在 `brain/` 与摘要库下的越界路径没有用例。三个放宽变异全部存活：不检查日志文件名、不检查 `.system_generated`、不检查摘要库深度。关闭条件：拒绝列表补入这几类路径与含控制字符的会话 id，三个变异各出现失败行。
- **ARA-R1-F3 · P2 · open**。位置：`antigravity.go:196-219`、`425-431`。处置表的「其他打开错误或列目录出错」与「实例目录其他错误」两行没有用例，把默认分支改成稳定问题后全部用例通过。稳定标记决定 `watch` 是否重试。任务要求处置表每一行各一例。关闭条件：补两例，可用 `RLIMIT_NOFILE` 制造真实的 EMFILE，断言记录键、非稳定、`unreadable` 类别与不带路径的错误。
- **ARA-R1-F4 · P3 · open**。位置：`antigravity.go:124-128`、`526-531`。摘要去掉 ACP 根目录的设备号与 inode、记录键去掉设备号，这两个变异都存活。关闭条件：补「只重建 `antigravity-acp`」一例，断言记录键不变而摘要改变；补一例用独立计算的 SHA-256 比对记录键。

### 已核对成立的部分

与架构第 2 节逐条对照：根的顺序、两个上限与截断语义、记录键的派生输入、哨兵错误到原因码的映射、处置表其余各行、形状白名单的现有行为都一致。每一级都不跟随符号链接，打开都带 `O_CLOEXEC|O_NONBLOCK`，错误分支都关闭描述符，问题的错误不带路径。新增的 `ContainerPresent` 与 `EligibleEntries` 对应架构第 7 节的指纹输入，没有超出契约。`Roots()` 与原有三个用例未变，包外没有调用方。

### 证据与未审范围

定向测试 13 个顶层用例通过，单包定向 race 通过，构建、vet、隐私检查退出 0。14 个抽查变异中 10 个被击杀，6 个存活并归入上述发现。没有运行全量套件，没有实测用 `RLIMIT_NOFILE` 覆盖 F3 的可行性。评审另提示任务 2：实现删除证明时保留对捕获路径下摘要库代次的复核。

## Round 2 — 2026-12-09

### 📋 独立复评

📊 综合评分 8/10

Verdict: FAIL

Completion gate: FAILED

请求 `v0100-acp-root-admission-review-r2`。Claude Code 在独立冷上下文复评，实际模型 Claude Opus 5.5，effort 为 xhigh。修复作者是 Antigravity 的 Gemini 4 Neon。工作树 HEAD `b0d33b5d`，候选为 `internal/platform/antigravity.go` blob `e1eb4d40754dafacf63fe511b1764ef70d4c4d36` 与 `internal/platform/antigravity_test.go` blob `5259abfb470ff47f538b1576f57c0f67acbf2e94`，评审结束时两个文件与开始时相同。生产代码没有发现缺陷，没有 P1 或 P2；因有三项范围内的 P3 未关闭而判 FAIL。

### 上一轮发现的处置

- **ARA-R1-F1 · P2 · closed**。循环内的问题追加都经过按记录键、类别、稳定标记去重的辅助函数，摘要基于去重后的列表。探针确认不同实例的同类问题不会被合并，容器键上不稳定的变化问题与稳定的根数上限问题可以并存。类型注释写明了多类别并存与两个新增字段的语义。
- **ARA-R1-F2 · P2 · closed**。作者把原生根与 ACP 根的根内形状判定抽成共用函数。评审写了独立的差分程序，把改动前后的 `AntigravityPathKind` 在约 1.8 亿条组合路径上对比，差异为 0；ACP 根准入的路径与原生 App 根完全相同，额度相关文件只对 CLI 根开放。拒绝列表覆盖了上一轮列出的全部类别，三个放宽变异都被击杀。
- **ARA-R1-F3 · P2 · closed**。两个子用例用文件描述符上限制造真实的 EMFILE，分别命中处置表的容器级与实例级「其他错误」两行，断言完整，上限恢复可靠。单独重复 10 次、连同其他用例重复 10 次、race 下重复 10 次与整包运行都通过。
- **ARA-R1-F4 · P3 · closed**。记录键用独立计算的 SHA-256 整串比对；只重建 `antigravity-acp` 时记录键不变而摘要改变。

### 🟡 待修复发现

- **ARA-R2-F1 · P3 · open**。位置：`antigravity.go:247-254`。去重键去掉记录键这一维后全部用例通过；探针里两个实例的同类问题被并成一条。任务 2 的失败隔离与任务 3 的指纹依赖每个实例各有一条记录。关闭条件：补一例，同一次枚举里放两个同类别的实例级问题，断言得到两条且记录键不同。
- **ARA-R2-F2 · P3 · open**。位置：共用形状函数的日志文件分支，拒绝列表 `antigravity_test.go:826-857`。去掉深度等于 5 的检查后全部用例通过，日志文件名之下的更深路径会被准入。关闭条件：拒绝列表加日志路径下再接一级的路径。
- **ARA-R2-F3 · P3 · open**。位置：共用形状函数的 `settings.json` 与 `cache` 分支。CLI 根的 `cache/onboarding.json` 改为拒绝后没有任何用例发现；CLI 根的 `settings.json` 改为拒绝只有 quota 包的用例能发现。当前行为与改动前等价，不是回归。关闭条件：在本包补正向断言，CLI 根的 `settings.json`、`cache`、`cache/onboarding.json` 准入，App 与 IDE 根的对应路径拒绝。

### 证据与未审范围

定向测试 16 个顶层用例通过，构建、vet、gofmt、隐私检查都通过。17 个抽查变异中 12 个被击杀，3 个存活并归入上述发现，另 2 个在可达状态下是等价变异。描述符数在连续枚举 51 次前后不变。列目录出错的分支没有用例，触发它需要新的测试钩子；读代码其处置与处置表一致，未列为发现。没有运行全量套件与 Swift 套件。

## Round 3 — 2026-12-09

### 📋 独立复评

📊 综合评分 9/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-acp-root-admission-review-r3`。Claude Code 在独立冷上下文复评，实际模型 Claude Sonnet 5.5，effort 为 high。修复作者是 Antigravity 的 Gemini 4 Neon。本轮范围限定为测试文件相对第 2 轮的差异与四个变异；生产文件自第 2 轮起未改，第 2 轮已由 Opus 5.5 xhigh 判定没有生产缺陷。工作树 HEAD `b0d33b5d`，候选为 `internal/platform/antigravity.go` blob `e1eb4d40754dafacf63fe511b1764ef70d4c4d36` 与 `internal/platform/antigravity_test.go` blob `c434d3acdbe0abfbf00ceb55fe56ca2dd7b27b59`，评审结束时两个文件与开始时相同。测试文件差异是 125 行新增、0 行删除，既有用例没有被改弱。

### 上一轮发现的处置

- **ARA-R2-F1 · P3 · closed**。新用例 `TestAntigravityACPMultipleInstancesSameCategoryIssuesNotMerged` 在同一次枚举里放两个同为符号链接类别的实例，断言得到 2 条问题、记录键互不相同且各自等于独立算出的实例级键，错误文本不含路径与实例名。去重键去掉记录键的变异被该用例击杀。
- **ARA-R2-F2 · P3 · closed**。ACP 拒绝列表新增主日志与完整日志路径之下再接一级的两条；原生一侧由新用例 `TestAntigravityNativeAndACPQuotaFileAdmission` 的拒绝列表覆盖同样两条。去掉深度等于 5 的检查的变异被两个用例击杀。
- **ARA-R2-F3 · P3 · closed**。新用例正向断言 CLI 根的 `settings.json`、`cache`、`cache/onboarding.json` 准入且种类正确、可打开；App、IDE、ACP 根的对应路径被拒，另有三条越界路径被拒。断言与改动前的 `AntigravityPathKind` 行为一致。两个把 CLI 路径改为拒绝的变异都被击杀。

### 证据与未审范围

本轮没有新发现，此前各轮没有未关闭的发现。定向测试、`./internal/platform` 整包、vet、gofmt、隐私检查都通过。四个变异各出现对应的失败行，没有编译失败。评审中第一次变异的还原因交互式 `cp` 包装未生效而作废，评审从对象库恢复生产文件后重做了全部四个变异，上述结果取自重做的一组。新增用例不并行，夹具都在测试临时目录下，实例名为虚构。没有运行全量套件、race 全量与 Swift 套件，留待 PR CI。
