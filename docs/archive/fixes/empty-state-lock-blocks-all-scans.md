---
status: historical
retired: 2026-12-16
created: 2026-12-08
---

# 缺陷：新建状态锁时留下空文件会阻塞扫描

## 现象

来源记录为 `ad-empty-state-lock-blocks-all-scans`。现场记录了两小时内 257 次扫描在 `open_core` 返回 `state_busy`，菜单栏快照停在此前的时间点。用户确认旧文件无人持有并按现有流程处理后，扫描恢复。现有证据未能识别最初创建该文件的进程。

## 根因

在 `e36484927f09d91987567da8dd989fb3c533852d`，新锁的正式文件名可在完整持有者信息就绪前出现。恢复流程无法从空文件识别持有者。原版本按已公布的 `lock_legacy` 契约，提示人工核对。隔离调查确认同一数据库在旧锁处理后可以打开。

## 修复边界

用户在 2026-12-08 选定 Lane A。新版只发布准备完毕的完整锁，继续保护活跃持有者，旧空锁与残缺锁沿用人工确认。候选使用同目录暂存并原子发布。工作区 HEAD 为 `3f5530da178557eeaa29b5d0dc737b2efd21a294`。此轮候选的 `internal/store/store.go` blob 为 `41aca0922d08808082560de3686f3f80a9dac3f8`，`internal/store/lock_publication_test.go` blob 为 `5b0abe7ab0935eeff3401acd900cb6dddcdcfe4b`。

## 验证

开发 Worker 在隔离环境先观察到既有行为未通过定向回归，再在工作区候选上获得单项通过，`internal/store` 用时 1.127 秒。随后原执行被提供方风险检查中止。截至这一时点，精确 rc.3 加完整候选的验证、完整的定向用例组及独立实现评审还没有验收结果；这些后来都已取得，见下文 Round 1 与 Round 2 的证据。

### 候选静态检查

冷上下文 Codex Astra high 审查了上述生产文件的同一 blob。正常写入与关闭均成功后才发布最终名称；在支持同目录硬链接的文件系统上，已有最终名称会保留，争用错误仍可识别。目录描述符随成功的锁移交，并在创建失败时关闭。暂存文件取身份失败或清理失败时可能残留，当前检查没有建立这些文件的运行期清理保证。没有执行产品或测试，本项是静态意见。目标平台运行证据和完整验收仍待获得。

### rc.3 存储包离线编译

将候选生产差异应用到 `e36484927f09d91987567da8dd989fb3c533852d` 导出的源码后，`internal/store/store.go` 的 Git blob 为 `213b2d4bdc9c6067497056ff308d9fa2a01663e9`，SHA-256 为 `e2f5b690f13a9ad3faf61c47699790f4afa734df03f758c9efd21166635f9e53`。验证使用 Go 1.27.4 和仓库内的 vendor 依赖。

| 编译目标 | CGO_ENABLED | 命令 | 退出码 |
| --- | ---: | --- | ---: |
| darwin/amd64 | 1 | `go build -mod=vendor -trimpath ./internal/store` | 0 |
| darwin/arm64 | 0 | `go build -mod=vendor -trimpath ./internal/store` | 0 |

两个目标均未输出编译诊断。该项覆盖软件包编译，目标架构上的运行行为仍待验收。本节与 Round 1 的 rc.3 运行对应 Round 1 P3 修复之前的生产 blob `41aca0922d08808082560de3686f3f80a9dac3f8`；修复后的 `df08d6b145d7d9199f15fad4a7a8b1e5cfecb50d` 没有在 rc.3 基线上重新编译或运行。

### Round 1 P3 定向修复（v0100-empty-lock-p3-repair-02 / v0100-empty-lock-sync-removal-03）

在保留上述候选行为与边界的前提下完成 Round 1 P3 处置。最终状态 `internal/store/store.go` blob 为 `df08d6b145d7d9199f15fad4a7a8b1e5cfecb50d`，`internal/store/lock_publication_test.go` blob 为 `36450240d66fad6e5b83240397dcd4613759df48`：

- **EL-R1-F1**：拆分 `newLockNonce()`，`createLockEntry` 每次尝试生成独立随机暂存后缀（正式锁 token 内容与 `v1:<pid>:<32hex>` 格式不变）；`statLockFile` 失败时关闭文件并通过 `unlinkLockNameAt` 解除暂存名。新增 `TestLockPublicationStatFailureUnlinksStagingFile` 与 `TestLockPublicationRetryUsesDistinctStagingSuffix`。
- **EL-R1-F2**：新增 `TestLockPublicationWriteFailureDoesNotPublish`，在不强杀子进程的前提下触发 `TestLockPublicationProcess` 的 `short write` 分支，断言正式锁未出现、目录无残留且可立即重新加锁；临时屏蔽 `writeErr` 检查的变异核对触发 `--- FAIL`（`state.lock` 与 `scan.lock` 均失败），非编译失败。
- **EL-R1-F3**：抽出 `linkLockEntryAt` 与 `unlinkLockNameAt`，为 `unix.Linkat` 和 `unix.Unlinkat` 补上与 `statLockEntryAt`/`openLockEntryAt` 一致的 `unix.EINTR` 重试。
- **EL-R1-F4**：在本机 `darwin/amd64` 隔离目录使用 `BenchmarkAcquireLock`（`-benchtime=200x`）实测：同步前 `3.35 ms`（`3348841 acquire-ns/op`，含释放 `4031850 ns/op`），同步后 `27.94 ms`（`27939216 acquire-ns/op`，含释放 `29175480 ns/op`）。用户 2026-12-09 决定不同步：已移除发布前的 `syncLockFile` 调用、注入钩子与同步失败用例，在 `createLockEntry` 发布处保留说明注释；主机断电留下的空锁继续走现有人工确认恢复流程，与 Lane A 边界一致。移除同步后复测 `BenchmarkAcquireLock`（`-benchtime=200x`）为 `2.32 ms`（`2324122 acquire-ns/op`，含释放 `2732524 ns/op`），回到 5 毫秒以内。

在隔离 `HOME`、`TMPDIR`（短路径以避免 macOS Unix socket `sun_path` 超长）和 `GOCACHE` 下运行：`gofmt -l internal/store` 无输出；`scripts/run-go-test.sh ./internal/store`（无 `-run` 筛选）退出 `0`，顶层用例 `182` 通过、`3` 跳过、`0` 失败，耗时 `105.655s`。

## Round 1 — 2026-12-09

### 📋 独立代码评审与定向运行验证

📊 综合评分 9.2/10

Verdict: PASS

Completion gate: NOT_VERIFIED

请求 `v0100-empty-lock-review-accept-01`。Antigravity 在独立冷上下文评审，实际模型 Gemini 4 Neon，thought level 为 high，作者为 Codex。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，`internal/store/store.go` blob `41aca0922d08808082560de3686f3f80a9dac3f8`，`internal/store/lock_publication_test.go` blob `5b0abe7ab0935eeff3401acd900cb6dddcdcfe4b`，均与送审值一致。没有 P1 或 P2 发现。四项 P3 按项目约定在关闭前修复，修复后另行复评。

### 已核对的行为

- 正式锁名只在暂存文件写入与关闭都成功后经 `linkat` 发布。写入或关闭失败、进程在发布前被强杀时，正式名称不会出现。
- 两个创建者争用时由内核裁决，落败者得到 `EEXIST` 并清理自己的暂存文件。已有的正式名称不会被覆盖，争用仍归类为 `ErrStateBusy`。
- 暂存文件名只匹配 `.agentdeck-lock-<nonce>.pending`，锁检查、回收、CLI、doctor 与桌面端都只认精确锁名，残留的暂存文件不会被当成锁。
- 目录描述符与文件描述符在所有错误路径上关闭。不支持硬链接的文件系统上发布失败并返回 `publish lock` 错误，不回退到非原子创建。

### 🟡 待修复发现

- **EL-R1-F1 · P3** `internal/store/store.go:1176-1192`、`1219-1258`：`file.Stat()` 失败时暂存名未解除；同一重试循环复用同一 nonce，若前一次清理失败，下一次会以 `staging entry already exists` 中止重试。关闭条件：`Stat` 失败时解除暂存名，每次尝试使用独立的暂存后缀。
- **EL-R1-F2 · P3** `internal/store/lock_publication_test.go:44-52`、`63-64`：子进程辅助里的 short write 分支没有用例触发，缺少「写入失败后不发布且清理暂存文件」的直接断言。关闭条件：补一个非强杀的写入失败用例，断言目录为空且可立即重新加锁。
- **EL-R1-F3 · P3** `internal/store/store.go:1197-1199`：`unix.Linkat` 与清理用的 `unix.Unlinkat` 没有像同文件的 `Fstatat`、`Openat` 那样对 `EINTR` 重试。关闭条件：补上重试。
- **EL-R1-F4 · P3** `internal/store/store.go:1193-1201`：发布前没有 `file.Sync()`。进程崩溃已被覆盖，主机突然断电时理论上仍可能留下零字节正式锁。关闭条件：发布前同步，或给出测得的延迟代价并写明不做的理由。

### 证据

环境 go1.27.4 darwin/amd64、Darwin 25.6.0，HOME、TMPDIR、GOCACHE 均为隔离目录。

| 对象 | 命令 | 结果 |
| --- | --- | --- |
| 工作区候选的导出副本 | `scripts/run-go-test.sh ./internal/store` | 退出 0，顶层 179 通过、3 跳过、0 失败 |
| 变异：改回先建正式名再写内容 | `scripts/run-go-test.sh ./internal/store -run '^TestLockPublication'` | 退出 1，无编译错误，6 个子用例全部 `--- FAIL` |
| `e36484927f09d91987567da8dd989fb3c533852d` 加候选，`store.go` blob `213b2d4bdc9c6067497056ff308d9fa2a01663e9` | `scripts/run-go-test.sh ./internal/store` | 退出 0，顶层 187 通过、3 跳过、0 失败 |

未审范围：race、其他 Go 包、Swift 与桌面集成未运行；未在 darwin/arm64 硬件、Linux 或不支持硬链接的文件系统上实测；遗留空锁的人工确认链路按 Lane A 边界未评审。

## Round 2 — 2026-12-09

### 📋 独立复评与定向运行验证

📊 综合评分 9.4/10

Verdict: PASS

Completion gate: VERIFIED

请求 `v0100-empty-lock-rereview-02`。Claude Code 在独立冷上下文复评，实际模型 Claude Opus 5.5，effort 按派发配置为 high。作者是 Codex（原始修复）与 Antigravity Gemini 4 Hydrogen（P3 修复）。工作区 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`，`internal/store/store.go` blob `df08d6b145d7d9199f15fad4a7a8b1e5cfecb50d`，`internal/store/lock_publication_test.go` blob `36450240d66fad6e5b83240397dcd4613759df48`，送审时修复记录 blob `6a8e31acf96932a5ab923f89d9b92279cd756a15`，均与送审值一致。Round 1 的两个 blob 不在对象库中，因此按相对 HEAD 的完整差异审查，并与 Round 1 的描述对照。没有 P1 或 P2 发现。Round 1 的四项 P3 全部关闭。新增一项只涉及文档的 P3，已在登记本轮时关闭。

### Round 1 发现的处置

- **EL-R1-F1 · 已关闭**：`store.go:1193-1196` 在 `statLockFile` 失败时关闭文件并用 `unlinkLockNameAt` 解除暂存名，三处错误合并返回。`store.go:1180-1184` 每次调用 `createLockEntry` 都用 `newLockNonce()` 重新生成 128 位暂存后缀，前一次残留的暂存名挡不住下一次重试。正式 token 仍由 `newLockToken()` 生成，格式 `v1:<pid>:<32hex>` 不变，同一次加锁在各轮重试里复用同一个 token。变异 M1、M2 都被对应用例拦下。
- **EL-R1-F2 · 已关闭**：`TestLockPublicationWriteFailureDoesNotPublish`（`lock_publication_test.go:214-246`）覆盖 `state.lock` 和 `scan.lock`，让子进程走 short write 分支并正常退出，依次断言正式名称不存在、目录为空、可立即重新加锁并释放。变异 M3 让两个子用例都出现 `--- FAIL`。
- **EL-R1-F3 · 已关闭**：`linkLockEntryAt`（`store.go:1528-1537`）与 `unlinkLockNameAt`（`1541-1554`）只在 `unix.EINTR` 时重试，其他错误原样返回，写法与 `statLockEntryAt`、`openLockEntryAt` 一致。`unlinkLockNameAt` 把 `ENOENT` 当作已删除，与原先 `unlinkLockEntry` 的处理等价。EINTR 无法在用例里注入，这一项只做了静态核对。
- **EL-R1-F4 · 已按用户决定落实**：`createLockEntry` 里没有任何 `Sync` 调用，`syncLockFile`、它的注入钩子和同步失败用例都已移除。发布处 `store.go:1204-1206` 有说明取舍的注释。修复记录写明了用户 2026-12-09 的决定，以及 3.35 毫秒、27.94 毫秒、移除后 2.32 毫秒三个数字。

### 未回归的既有行为

- 正式锁名仍然只在暂存文件写入并关闭成功后经 `linkat` 发布（`store.go:1200-1209`）。发布前的 `statLockEntryAt` 只是优化，裁决仍由 `linkat` 的 `EEXIST` 决定。
- 他人持有的锁不会被覆盖，争用仍归为 `ErrStateBusy`。`TestLockPublicationNeverReplacesCompetingOwner` 在两种锁名下都通过。
- 描述符不泄漏：失败路径上目录描述符由带名返回值的 `defer` 关闭；暂存文件的清理 `defer` 执行时目录描述符仍然打开；文件描述符在 Stat 失败和写入失败两条路径上都会关闭。
- 不支持硬链接时，`Linkat` 的错误被包成 `publish lock` 的 `PathError` 返回，不属于 `fs.ErrExist`，不会回退到非原子创建。这一项只做了静态核对。
- 发布成功后，清理的 `defer` 按 inode 核对暂存名后才删除，清理出错不影响已经拿到的锁（`store.go:1197-1199`）。
- `statLockFile` 和 `writeLockToken` 的生产默认值是 `(*os.File).Stat` 和 `(*os.File).WriteString`。只有 `lock_publication_test.go` 改写它们，并自行复位或在 `t.Cleanup` 复位。`internal/store` 里没有 `t.Parallel()`。`BenchmarkAcquireLock` 只在加 `-bench` 时运行，使用 `b.TempDir()`。

### 🟡 新发现

- **EL-R2-F1 · P3 · 只涉及文档 · 已关闭**：本记录「验证」首段仍写着独立评审与完整定向验证「还没有验收结果」，与 Round 1 的证据矛盾；「rc.3 存储包离线编译」一节和 Round 1 的 rc.3 运行对应 P3 修复之前的 blob，文中没有注明。主控在登记本轮时把首段改为带时点的表述并指向 Round 1、Round 2 的证据，在 rc.3 一节标明它对应修复前的 blob `41aca0922d08808082560de3686f3f80a9dac3f8`。这两处只改说明文字，生产文件与测试文件的 blob 不变。

### 证据

环境：go1.27.4 darwin/amd64，Darwin 25.6.0。把工作树内容复制到短路径的临时目录后再核对，`store.go` 与测试文件的 blob 都和送审值一致。HOME、TMPDIR、GOCACHE 都指向这个新建目录。没有接触真实的 AgentDeck 状态、App Group 或已安装的 agentdeck。

| 对象 | 命令 | 结果 |
| --- | --- | --- |
| 候选副本 | `scripts/run-go-test.sh ./internal/store`，不加名称筛选 | 退出 0；顶层 182 通过、3 跳过、0 失败；用时 136.341 秒 |
| 候选副本 | `gofmt -l internal/store` | 无输出，退出 0 |
| 候选副本 | `go vet -mod=vendor ./internal/store` | 退出 0 |
| M1：Stat 失败时不再解除暂存名 | `scripts/run-go-test.sh ./internal/store -run '^TestLockPublication'` | 退出 1，没有 `build failed`；`--- FAIL: TestLockPublicationStatFailureUnlinksStagingFile` |
| M2：暂存后缀改用同一次加锁的 token nonce | 同上 | 退出 1，没有 `build failed`；`--- FAIL: TestLockPublicationRetryUsesDistinctStagingSuffix` |
| M3：写入失败后仍然发布 | 同上 | 退出 1，没有 `build failed`；`--- FAIL: TestLockPublicationWriteFailureDoesNotPublish/state.lock` 与 `/scan.lock` |

每次变异后都恢复了 `store.go` 并再次核对 blob。测试结束后删除了临时副本。候选工作树没有改动。

### 未审范围

- 没有运行 race、其他 Go 包、全仓测试、Swift 与桌面集成。
- `EINTR` 重试、不支持硬链接的文件系统只做了静态核对。
- 没有在 darwin/arm64 硬件或 Linux 上运行。
- P3 修复后的 blob 没有在 rc.3 基线上编译或运行。
- 没有复测 `BenchmarkAcquireLock` 的耗时数字，只核对了记录与代码注释一致。
- 遗留空锁的人工确认链路按 Lane A 边界不在本轮范围内。

### 门禁

主控在本轮 PASS 后登记 CEv1：WorkUnit `fix:empty-state-lock-blocks-all-scans`，必需判据 `independent-review`，内容状态 `fix:empty-state-lock-blocks-all-scans:state:bd386fa28d24269cc71b07c504e8faecee84546535132c401c14fc31c6aabf34`。该摘要是按路径排序的两行「路径 blob」文本的 SHA-256，覆盖 `internal/store/lock_publication_test.go` 与 `internal/store/store.go` 的上述 blob，基于 HEAD `3f5530da178557eeaa29b5d0dc737b2efd21a294`。写入后查询门禁，唯一的必需判据有绑定该状态的通过证据，结果为 VERIFIED。全量套件尚未在这一内容上运行，留给提交后的 CI。
