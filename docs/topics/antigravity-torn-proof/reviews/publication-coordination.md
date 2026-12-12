---
status: active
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
