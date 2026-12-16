---
status: historical
retired: 2026-12-16
topic: antigravity-torn-proof
subject: publication-coordination
---

# publication-coordination 评审记录

## Round 1 — 2026-12-11

### 📋 取证连接和读租约独立评审

📊 综合评分 6/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

- **ATP-PC-R1-F1 · P2 · open**。`internal/store/antigravity_proof.go:146–178` 检查空闲数后才调用 `DB.Conn`。用确定性屏障取走最后一条空闲连接，默认池从一条扩为两条；单连接上限时等待计数增加一次。若此时移走会话库，取证虽失败却在原位置新建了不同 inode 的零字节文件。普通共享连接的 `busy_timeout` 也从 5000 改到 0 再恢复。
  💡 仅使用已有授权范围内可独占、不能建库的非等待读取能力。取不到就退回本端，不得调整共享连接的等待策略。
- **ATP-PC-R1-F2 · P2 · open**。`internal/store/antigravity_proof.go:84–108` 用池的总租户数判断单个句柄有效性。同根两次只读打开后关闭第一份，另一份仍占用连接池，第一份仍能创建轮次、取得目标和出借证明并独占提交。
  💡 逐一验证本次租约在绑定、观察和提交时仍有效。无法证明时拒绝使用，不能以其他租户的存活代替。

### 🟡 建议改进

无。固定驱动的内部句柄读取依赖当前布局。升级依赖时须重验，未认定本轮存在独立布局缺陷。

### 🟢 已核实的行为

作者隔离合成库执行 `scripts/run-go-test.sh -race ./internal/store -run '^TestAntigravityProofCoordination'`，8 个顶层用例和 3 个事务屏障子项通过。现有测试没有检出上述竞争窗口与双租户问题。

### 📝 证据与边界

独立 Codex 6.3 Astra xhigh 冷评。基线 `e385e969`，候选树 `e11354a6a8ddff70beb266a60829bfbb70a3fcd3`，标准二进制差异 SHA-256 为 `da85e959b6179d1230b8be2f3b665c7794aa7800a8f29ccb828eb9ecc5779b1b`。与第 5 项合成树 `3d445b7755d77843880cfa2e388189f4690f6779` 的隔离竞态反例中，`TestCold6Admission`、`TestCold6ClosedLease` 和 `TestCold6Timeout` 失败。没有操作真实库。第 7–8 项须区分失败方可作恢复目标和不可出借两种资格。

### 后续安排

修复：antigravity-torn-proof / publication-coordination / ATP-PC-R1-F1、ATP-PC-R1-F2

## Round 2 — 2026-12-12

### 📋 取证连接、租约与实际库身份复评

📊 综合评分 6/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-PC-R2-F1 · P2 · open**。`internal/store/store.go:689–697` 在打开已有库时将路径直接拼入 SQLite URI，`antigravity_proof.go:35–49` 以路径元数据记录租约，而私有读取连接对路径进行了转义。在两个合法状态根 `run%41`、`runA` 各建不同物理库，持有前者扫描锁时，协调器准入并完成空事务。实际只读连接指向前者，写连接却指向后者。未伪造证明或 inode，未声称已发生生产数据跨根写入。

💡 统一受影响入口的文件名编码。按真实连接核实所属库与许可身份，无法可靠核对则拒绝取证。保留两根回归及第 1 轮的禁等和租约对照。

### 🟡 建议改进

无。

### 🟢 已核实的行为

- **ATP-PC-R1-F1 · closed**。私有只读连接不再从共享池取连接，旧反例的排队、扩容、建空库和修改共享超时路径已移除。
- **ATP-PC-R1-F2 · closed**。逐份租约在关闭时撤销，另一租户的存在不能继续授权。移除对驱动内部字段布局的依赖。

### 📝 证据与边界

基线 `2fbce43c`，四文件树 `5d59cd461cf37c22e67c109ddadec01db42d94ec`，二进制补丁 SHA-256 为 `6b6439bd445d9680812debfcdfbb17120060756e3bcf34897bb7770b922ffea0`。作者隔离竞态验证通过 11 个顶层、10 个子项，另有 17 项关联回归通过。独立 Codex 6.3 Astra xhigh 冷会话执行 `scripts/run-go-test.sh -race ./internal/store -run '^TestColdR2ActualDatabase$'`，通过 `pragma_database_list` 对照并复现跨根误认。发现阻塞后未扩大验证。WAL 侧文件与其他并发场景仍待后续核对。

### 后续安排

修复：antigravity-torn-proof / publication-coordination / ATP-PC-R2-F1

## Round 3 — 2026-12-12

### 📋 路径恢复与池内连接身份复评

📊 综合评分 6/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-PC-R3-F1 · P2 · open**。`internal/store/antigravity_proof.go:40–52` 用 SQLite 报告的路径和该路径当前的文件身份核对租约。在两个独立 WAL 库中，保留 A 的第一条连接，暂时将 B 移至 A 的位置，从 A 池取得第二条连接并确认其读到 B。恢复两个目录及原 inode 后归还第二条连接。随后重新取得 A 的扫描锁并通过正常准备与事务入口写入标记。SQLite 报告 A 的路径，第一条连接仍读到 A，独占事务却读写了 B，提交成功。未伪造租约、回调或 inode。

💡 在允许写入前证明实际事务连接持有的库文件属于该租约。不能证明即拒绝，防止重复检查路径却仍放行池内旧连接。增加同池换根后恢复的回归，核对拒绝时两库内容和连接回收结果。

### 🟡 建议改进

无。

### 🟢 已核实的行为

**ATP-PC-R2-F1 · closed**。保留字符的六种打开路径已覆盖，原 `run%41` 与 `runA` 误认已修复。前轮的非等待读和逐份租约撤销未见直接回退。

### 📝 证据与边界

独立 Codex 6.3 Astra xhigh 冷复评。基线 `2fbce43c`，候选树 `1e0e6589dd947b0d32c6b2bd100d755d42d58870`，二进制补丁 SHA-256 为 `79b776d03c75266383522c168ebeed8427b7dfa30c1badc3ee1dcac9bb2ff675`。作者定向竞态测试通过 14 个顶层、16 个子项，另有 21 项关联竞态回归通过。评审在与第 3 项合成的 `23bed3b8` 上用 `scripts/run-go-test.sh -race ./internal/store -run '^TestColdR3SamePoolRestoredName$' -timeout=40s` 复现。已确认错误写入隔离合成库，未证明生产现场发生过。发现阻塞后停止扩大验证。

### 后续安排

修复：antigravity-torn-proof / publication-coordination / ATP-PC-R3-F1

## Round 4 — 2026-12-12

### 📋 物理连接与事务限定复评

📊 综合评分 6/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-PC-R4-F1 · P2 · open**。`internal/store/antigravity_proof_conn.go:67–82` 在驱动打开前后对根目录和文件采样。上级目录若在打开期间切换又复原，根和文件本身的 inode 及 ctime 仍可能相同。此时样本和 SQLite 报告的路径未必对应打开的物理库。该问题为静态判断，本轮没有复现错误写入。

💡 需要可核实的实际连接身份或等价保证，无法确认时拒绝取证。先核对驱动能力和允许的实现边界。

### 🟡 建议改进

无。

### 🟢 已核实的行为

**ATP-PC-R3-F1 · closed**。普通和独占事务在执行连接上核验，原同池换根场景通过。已关闭租约和非等待读取未见直接回退。私有读连接测试在目录恢复前核实读到对应 WAL，保留了恢复后的全部断言。

### 📝 证据与边界

基线 `bff3569f`，候选树 `67b667a99a90b50c2dbada9677f8b553fd5a5fa6`，二进制差异 SHA-256 为 `a96bd3eacc991a2f4cd725cf48aec74e8d7d97ce06bca7c266609c258f747a90`。原组合测试中 WAL 夹具首次读取报错 522，修订后单项及两组关联回归通过。独立 Codex 6.3 Astra xhigh 复评的竞态运行触发 120 秒包时限，余下 6 个顶层与 13 个子项单独通过。没有取得单次完整通过结果。第 11 项合成树未改变该连接路径。

### 后续安排

修复：antigravity-torn-proof / publication-coordination / ATP-PC-R4-F1

## Round 5 — 2026-12-12

### 📋 稳定目录前提与普通批次提交复评

📊 综合评分 7/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-PC-R5-F1 · P2 · open**。`internal/store/antigravity_proof.go:521–550` 只在独占事务中锁住租约。普通批次经 `local.current()` 验证后，本端 `Store.Close` 仍可在实际提交前撤销租约。事务持有已取出的连接，扫描锁仍有效，关闭连接池不保证该事务无法提交。这个窗口与目录稳定前提无关。

💡 普通批次只保护本端租约，使撤销和实际提交有确定顺序。持事务时不得等待加锁。验证本端关闭与提交的两个顺序及对端独立性。

### 🟡 建议改进

无。后续接线仍须核实独立本端写入资格，不能用对端不可用作为绕过身份验证的理由。

### 🟢 已核实的行为

**ATP-PC-R4-F1 · closed**。按用户确认的稳定目录前提及架构 `7306e17c`，无可观察痕迹的短暂切换不在保证范围内。已有错绑、失效租约和共享池竞争的拒绝要求仍生效。原反例、正常连接复用、两域并发和提交失败测试通过。

### 📝 证据与边界

独立 Codex 6.3 Astra max 冷评。矩阵提交 `4eb19000` 的树为 `0b368e5b`。复评合成树 `deb21bac1fdd3007df028bb9b406873da94de900` 与第四轮的九个 Go 文件相同。隔离环境执行 `scripts/run-go-test.sh -race ./internal/store -run '^TestAntigravityProofCoordination'`，17 个顶层、18 个子项单次通过，无跳过或竞态报告。新增发现来自静态控制流核对，尚未动态复现。检查点后侧文件轮换再取证仍须补充验证。

### 后续安排

修复：antigravity-torn-proof / publication-coordination / ATP-PC-R5-F1

## Round 6 — 2026-12-12

### 📋 普通事务提交、租约撤销和正常 WAL 轮转复评

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。前五轮发现均已关闭。

### 🟡 建议改进

无。第 7–9 项仍须按各自范围验证生产接线和单域回退时的本端写入资格。

### 🟢 已核实的行为

**ATP-PC-R5-F1 · P2 · closed**。修复前，SQLite 提交屏障能让本端租约先撤销，恢复提交后仍写入 `modified_at=99`。修复后，`AntigravityPublication.Commit` 在最终检查前用 `TryRLock` 取得本端保护，持有至实际提交结束。撤销先行时拒绝并回滚，提交先行时关闭等待提交结束。普通事务不锁对端，独占事务仍按用量、会话的固定顺序保护两端。竞争、取消和提交否决路径均释放连接与协调标记。

检查点截断、最后连接关闭、WAL 和 SHM 消失后，重新读取仍取得原证明。侧文件重建后能取得新证明并独占提交。第 11 项只改 Swift 观察逻辑、测试和文档，不改变 Go 事务接口或驱动。沿用 R1–R4 的处置，保证范围遵循已评审的受管目录稳定前提，不承诺识别两次观察间无痕切换。

### 📝 证据与边界

基线 `2885d3f3f3d1fdbfbba857f9b34c53d5e8187298`，九文件树 `73751bb3ee1d48115ec035e32833688a48d57dbe`。`git diff --binary --no-ext-diff` 的 SHA-256 为 `6523a7acb75b0f77005279e18e84e252f9a030eda71d5ef125e2d3bdb8691eeb`。主控核对九个文件与送审树一致，CEv1 五项准则全部通过，无缺项、失效证据或待定影响。

OpenCode 在 `deb21bac` 的隔离副本应用两文件修订，`scripts/run-go-test.sh -race ./internal/store -run '^TestAntigravityProofCoordination'` 通过 20 个顶层用例和 24 个子项，定向 build、vet、格式及空白检查通过。独立 Codex 6.3 Astra max 冷复评在精确送审树的私有副本用 Go 1.27.4 和离线 vendor 执行 `scripts/run-go-test.sh -race ./internal/store -cpu=1 -run '^TestAntigravityProofCoordination(OrdinaryRevocation|OrdinaryCommit|TransactionEnd|WALRotation)$'`。4 个顶层用例、9 个子项全部通过，耗时 37.669 秒，无跳过或竞态报告。未运行全套、原生验收或额外路径置换实验。

## Round 7 — 2026-12-12

### 📋 已授权单库起步时的事务保护复核

📊 综合评分 7/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-PC-R7-F1 · P2 · open**。架构 §2.1、§3 要求合格的独立发布建立本端 P，显式会话重建成功须换新 P。用量独占监视又不得访问会话库。`internal/store/antigravity_proof.go` 的 `BindAntigravityProof` 可绑定单库，但 `NewAntigravityProofRound` 强制两库、两份失败缓存，`held` 依赖用量端的根。仅持已授权本库时没有等价的受保护事务入口。空轮次退回原事务不能完成本端 P 发布。

💡 补充明确授权的单库轮次，复用普通事务连接核对、提交保护和来源协调。验证扫描锁先于状态锁、令牌唯一、提交期间关闭的顺序及两种单库起步。不得默认寻找对端、借证或向对端签发 E，不放宽双库准入。第 9 项另行验证入口锁序和用量监视的清单发现路径。

### 🟡 建议改进

无。

### 🟢 已核实的行为

既有双库轮次中只调用一端，以及建立轮次后对端失效时的独立提交，均有可复用机制。保留 R1–R6 的关闭依据和受管目录稳定前提。裸服务不自动取得授权。

### 📝 证据与边界

基线 `82f0a3dd45d00bb9741ffe7281a80ac347f21e34`。独立 Codex 6.3 Astra xhigh 静态核对共享接口，主控核实并裁定。检查 `antigravity_proof.go:66–111,214–263,417–460,514–554`、会话候选树 `4888fa9e2adbc80c9a43267a3ebdb1736a642385` 的轮次注入和事务分支，以及 `cmd/agentdeck/main.go:3186–3205,3529–3542` 的锁序及清单入口。双库服务联调不覆盖单库起步。未运行单库实验。基线提交的 CEv1 未覆盖该条件，前轮验证过的双库结论仍保留。

### 后续安排

修复：antigravity-torn-proof / publication-coordination / ATP-PC-R7-F1

## Round 8 — 2026-12-12

### 📋 本端轮次与独立发布复评

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-PC-R7-F1 · P2 · closed**。在扫描锁内、状态锁之前预留本端轮次，再绑定已授权且可写的本库。两种轮次共用令牌唯一性约束，单库只允许一次有效绑定，沿用普通事务的实际连接校验和提交保护。绑定失败不得绕过保护写入。本端轮次不能取得对端候选或发借 E。

### 🟡 建议改进

用量服务未传入已发现来源时，两轮各探测一次缺失的会话库，来自 `Service.Sources` 调用 `KnownSources` 的清单发现路径。第 9 项 `ad-antigravity-torn-proof-scan-entrypoints` 已登记，必须核对用量独占监视的未变轮询、空清单、重试及跨轮复用。此轮未验证整个监视入口。

### 🟢 已核实的行为

仅持用量库且传入已发现来源时，首次发布与干净改写均为 159 字节 P，改写更换 ID。仅持会话库时，首次发布与同内容显式重建都仅有 P，重建更换发布 ID，文档可检索。两端对照均无对端打开或文件探测，无占用连接残留。保留既有双库准入、普通写并行、提交保护及受管目录稳定前提。

### 📝 证据与边界

独立 Codex 6.3 Astra max 冷复评。基线 `82f0a3dd`，送审树 `03a881ae4ae7accbb41fcaf7eae51c26a138008d`。交付基线 `5176971cfbe30c721fd369251eb84e9f43bc8964` 只增加第 5 项变更，代码候选 `3b30e74801c83975c0b0d23699eb2c61fc10d610` 与原稿的三文件二进制差异 SHA-256 均为 `8976a52765b74194afe83f670ce616c57257b85518f17d2f3644a0645589f708`。主控核对采集和存储两包与实际服务对照树 `1461dabfaf7f63acebfbdd0f822e3294cb3df4a9` 一致，CEv1 六项通过。

离线合成库执行 `scripts/run-go-test.sh ./internal/store -run '^TestR8LocalPublication$' -timeout=60s` 和用量子项，用 Go 文件操作日志和驱动打开计数核对访问。复用作者 7 组竞态验证，25 个顶层、含子项共 51 项通过，无跳过。定向 build、vet、格式和空白检查通过。第 7、8 项仍须各自评审。

## Round 9 — 2026-12-12

### 📋 借证提交与对端失败登记的顺序

📊 综合评分 6/10

✅ 复评未通过

Verdict: FAIL

Completion gate: FAILED

### 🔴 必须修复

**ATP-PC-R9-F1 · P1 · open**。第 7 项复评的 ATP-UP-R2-F1 暴露共享接口缺口。`AntigravityProofCandidate.Lender` 只读取准备时的 `observed.failed`。`Begin` 在启动事务之前第二次核对对端状态，但 `AntigravityPublication.Commit` 仅核对租约和写入资格。来源独占不覆盖 `FailureCache.Remember`。新失败在第二次观察与实际提交之间已生效时，依赖该来源的借证事务仍能提交。

💡 区分借证与仅需替代目标的独立发布。使同来源失败登记和实际借证提交有确定顺序，不能只在提交前再读一次布尔值。保持至多两次点查、持事务不等待对端、普通两域独立和单库模式。核对两个方向、两种先后、失败后重试及释放，不扩大对端数据库访问。

### 🟡 建议改进

无。第 7、8 项分别验证消费端接入和返回结果。

### 🟢 已核实的行为

前八轮已核实的本端发布、连接归属、事务关闭保护及双库点查上限继续按原范围使用。已失败来源的旧 P 仍可作为恢复目标，不得因此出借 E。

### 📝 证据与边界

独立用量复评与主控交叉核对。基线提交 `f01a0a9f5f95c897ead5dfbd111d4a27c07908f3` 的 `internal/store/antigravity_proof.go:402–408,538–604` 与 `internal/ingest/source_failure.go:194–209` 缺少该顺序保证。实际反例来自相同共享层的组合树 `cc7b6043db316b2acc961cca8b7ba87c762282de`。独立合成回归 `TestReviewUsageLoanLosesPeerAtCommit` 中会话先登记失败，用量仍将游标从 183 推进至 370。调用端由第 7 项 ATP-UP-R2-F1 跟踪。未在基线单独运行两端服务。追加的 CEv1 出借资格准则失败，已有六项观察未被覆盖。

### 后续安排

修复：antigravity-torn-proof / publication-coordination / ATP-PC-R9-F1

## Round 10 — 2026-12-12

### 📋 同来源失败登记与借证提交的先后顺序

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-PC-R9-F1 · P1 · closed**。共享层提供 `BeginBorrow` 和 `RememberFailure`，按出借方失败缓存实例和逻辑来源路径协调。失败先登记或登记进行中时，借证事务放弃提交。实际提交先行时，保护覆盖最后一次内存复核到 SQLite 提交返回，事务外的同来源失败随后登记。其他来源独立进行。

### 🟡 建议改进

消费端接入由第 7、8 项分别完成。只有实际借证才走 `BeginBorrow`。所有相关失败应在结束写事务后用本轮对应的缓存登记，包括准备、保存点、回滚、冲突与重试路径。借证提交被拒时，即便目标仍在也必须放弃原结果。用量端的 ATP-UP-R2-F1 及相反方向的服务级验证仍待完成。

### 🟢 已核实的行为

独立改写沿用 `Begin`，失败来源的旧 P 仍可作为替代目标。普通与单库事务没有新增对端访问。每次准备最多两次点查，提交只用内存检查，锁忙时保守拒绝。按在途来源保留的保护对象在引用归零后释放，覆盖启动失败、取消、回滚和实际提交。

### 📝 证据与边界

独立 Codex 6.3 Astra max 冷复评。基线 `f01a0a9f5f95c897ead5dfbd111d4a27c07908f3`，五文件树 `8cddc315611e6f56a00b218c3bbcfcc9087938fd`，标准二进制差异 SHA-256 为 `065b11999e267b63614a576cc2ed2e8f22754a9bfd6cac05c30afdc67781cead`。主控核实五个文件及差异，CEv1 包含出借资格在内的七项全部通过，旧基线的失败观察保留。

作者在 Go 1.27.4、darwin/amd64 离线隔离环境下通过 `scripts/run-go-test.sh` 执行定向竞态测试。修订前两个方向均在先登记失败后写入标记 71，修订后保持原值 0。新增 3 个顶层及 11 个关联用例，含子项共 31 项通过，零跳过。定向 build、vet、格式及差异检查通过。独立复评核对实现、SQLite 交错和断言，复用未变测试结果。合成树 `f81d61924c404921b1b53af1d9a9ce399dec403c` 仅用于定位接入点，未用作服务级通过证据。

## Round 11 — 2026-12-13

### 📋 状态根或主库 ctime 变化时的证明连接身份

📊 综合评分 8/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-PC-R11-F1 · P3 · open**。第 13 项原生验收测量发现，状态根内任何条目的创建或删除、一次 WAL 检查点都会推进根目录或主库的 ctime。`openProofConn` 要求打开前后两次观察的 ctime 不变，否则连接不带证明身份。随后 `bind_usage` 或 `bind_session` 以 `ErrAntigravityProofUnavailable` 失败，日志里没有登记的哨兵错误；在零来源变动的隔离测量中，50 轮里用量失败 13 次、会话失败 7 次，下一轮自愈。修订在打开前后观察 dev/ino 一致、只有 ctime 变化时关闭这条物理连接并重开，至多 4 次；替换、符号链接、观察缺失和次数用尽都不重试，并把该错误登记为诊断哨兵。被丢弃连接的 `Close` 没有测试保护，去掉它的变异存活，每次重试会漏一个句柄。

💡 由测试驱动统计被丢弃连接的关闭次数，按重试成功、次数用尽、移走又改回和不重试四类路径断言。

### 🟢 已核实的行为

重开的是新连接，须重新通过同样的前后核对，被丢弃的连接从未用于读写，所以「移走又改回」不会因此放行，残余面与修订前相同。没有遗漏同类的严格 ctime 核对：证明租约续期、读池比对和桌面缓存只比 dev/ino，其余 ctime 比较针对来源文件或外部 Antigravity 来源。`store.Open` 在证明不可用时不报错，符合设计。

### 📝 证据与边界

独立 Claude Sonnet 冷评审，作者为 Claude Opus。基线 `d8c2075479ca1a5fcacb96167209ec923c3b667f`，四文件树 `9b48cdc7`。后台每 2 毫秒在状态根创建并删除临时文件时，基线的用量与会话绑定各失败 83/150，修订后 0/150。重试多开一次、重试沿用旧观察、次数用尽仍发证明、只看主库 ctime 四个变异被杀死。基线与修订两棵树共有的七个既有失败与本修订无关，分别记入 Beads `ad-bug-proof-round-fixture-scan-lock`、`ad-bug-serving-round-double-publication`、`ad-bug-antigravity-catchup-unrecognized-transcript`；未解析 `t.TempDir()` 造成的 26 个 store 失败记入 `ad-bug-store-tests-unresolved-tempdir`。未做端到端 `D-state-dir-ctime` 复测，以 store 层同款扰动代替。

### 后续安排

修复：antigravity-torn-proof / publication-coordination / ATP-PC-R11-F1

## Round 12 — 2026-12-13

### 📋 被丢弃证明连接的关闭

📊 综合评分 9.5/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-PC-R11-F1 · P3 · closed**。测试驱动为每条物理连接加计数包装，各路径的关闭次数均被断言：重试成功打开 2 次、关闭 1 次；次数用尽关闭 `proofOpenAttempts-1` 次，最后一条交给调用方；移走又改回的文件与根目录两例关闭数为打开数减 1；替换和符号链接打开 1 次、关闭 0 次。

### 🟢 已核实的行为

本轮只改 `internal/store/antigravity_proof_conn_test.go`，生产代码与第 11 轮评审版本逐字相同。计数包装仍满足 `sqliteDriverConn`，只在锁内计数后转调，不改变被测行为。`SetMaxOpenConns(1)` 下只有一条物理连接，读数时序可靠。

### 📝 证据与边界

独立 Claude Sonnet 冷复评，作者为 Claude Opus。基线 `d8c2075479ca1a5fcacb96167209ec923c3b667f`，四文件树 `0d51d09a06ce4900f14072282c5274e69c5fb6bf`，八位对象缩写二进制差异 SHA-256 为 `f2d69421bb0db6ea0bbabef3379d8a696d1c718f90fe3077ea5cbec9ec738a33`。去掉丢弃连接 `Close` 的变异现被 5 个子项杀死，前四个变异及丢弃时关闭两次的变异仍被杀死。`-race -count=3` 30 项、`-count=20` 180 项通过，`go vet` 与格式检查通过。生产代码未变，第 11 轮的 store 全包与 usage、session Antigravity 用例结论沿用。主控核对四个文件及差异，CEv1 七项全部通过。
