---
status: historical
topic: antigravity-support
subject: agy-observation-views
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-observation-views

## Round 1 — 2026-12-02

### 📋 代码评审报告：Antigravity 观测视图（Slice 3）

📊 综合评分 6/10

✅ 结论: FAIL

#### 🔴 严重问题（必须修复）

- **T3-R1-F1** `[P1]` [antigravity.go:133](../../../../../internal/extension/antigravity.go#L133) — 配置暂不可读会删除已提交的扩展库存。隔离执行先登记一个原生 MCP 扩展，只让 `mcp_config.json` 不可读，doctor 同时报告 `discovery_status=ok`、陈旧库存及来源不可用。后续扫描退出 0 并报告 `removed=1`，已提交库存从一项变为零。[库存替换](../../../../../internal/extension/extension.go#L186)
  - **处置** `-> open`，由 `ad-antigravity-support-t3` 承接。区分确证缺失和读取失败，暂不可读保护上次已验证库存。doctor 的发现状态和 stale 判定须符合实际证据。覆盖失败和恢复。
- **T3-R1-F2** `[P1]` [catalog_pricing.go:244](../../../../../internal/usage/catalog_pricing.go#L244) — 旧目录层声明的显式别名会套用旧基础费率。隔离目录同一 Google 规范模型的当前费率为每百万 input token 4 美元，旧层为 1 美元。两种 slug 同时同量都解析为 `gemini-example`，规范 ID 得 4 美元，旧层别名得 1 美元。
  - **处置** `-> open`，由 `ad-antigravity-support-t3` 承接。别名用于确认厂商与规范 ID，基础及官方组件费率按规范 ID 和该次调用时间选取。保留别名冲突、原始 slug、一次尾档剥离和适用范围规则。

#### 🟡 建议改进（必须关闭才能通过）

- **T3-R1-F3** `[P2]` [reconcile.go:137](../../../../../internal/sessionorigin/reconcile.go#L137) — 原生自动辅助分类没有已批准的正向入口。当前读取只设置父子关系或冲突，随后跳过原生索引证据路径。人工 override 的测试证明了覆盖和回执重放。范围要求还包括能绑定父步骤的委派辅助用途，以及明确的同代维护证据。[父子关系](../../../../../internal/sessionorigin/reconcile.go#L262) · [分类契约](../architecture.md)
  - **处置** `-> open`，由 `ad-antigravity-support-t3` 承接。从可核验、版本约束且绑定当前代次的原生证据接入 reducer。用真实支持的证据形状作隔离正反例。父子关系单独保持 `work/task_child_unconfirmed`，缺失证据的支持边界据实报告。

#### 🟢 优点

- 未知账单通道仍保留可计算的 API 等价金额，普通与缓存输入分别计价，Antigravity 不套用 ChatGPT 政策。历史通道正例由夹具直接提供，当前原生构造器缺少该证据。
- 会话过滤、override 回执重放和 All 消耗通过。合格配置的扩展读取与旧双端 CLI 的拒绝行为通过。
- Go Serving 四个客户端、三个周期的 12 项同代批次、单项对照和金标均通过。

#### 📝 总结

- 候选绑定到 `HEAD=bc1219b834946528198c5a93121d62b83259ed56`，38 个产品文件 SHA-256 为 `4f5ef3e3731732acbf2dde1c96101a8d24a139160743a5f3fe862dc63152a280`，起止及主控核对一致。
- 冷启动独立 Codex `gpt-6.2-astra` 使用 `high` 和 `priority`。六包指定过滤器退出 0，命中 52 个顶层与 47 个子测试。隔离 E2E 与 GUI JSON 两项通过。两个额外 Go overlay 分别复现库存丢失与错误费率。辅助正向链路经源代码核对存在缺口。
- 裁决为 `FAIL`，两项 P1 与一项 P2 仍需闭合。Swift 消费及真实客户端验收由对应后续范围负责。
- **Completion gate**: `NOT_VERIFIED`

#### Round 1 修复核验

- `T3-R1-F1` 和 `T3-R1-F2` 已通过独立定向核验，待正式复评确认。暂不可读或无效的扩展配置保留已验证库存，确认删除后才移除。旧层别名按调用时间使用规范模型费率，历史调用仍使用当时费率。[扩展回归](../../../../../cmd/agentdeck/antigravity_extension_test.go#L16) · [计价回归](../../../../../internal/usage/antigravity_pricing_test.go#L24)
- `T3-R1-F3` -> open `ad-antigravity-support-t3`。隔离运行确认已安装 `agy` 1.5.21 并读取其生成的摘要库结构。本机留存记录可把模型调用 `invoke_subagent` 和下一步成功结果关联到具体子会话，记录本身缺少版本标签。普通工作会话也含 `SYSTEM_SDK`，一份包含 101 行的摘要快照中 `source` 均为空。现有证据不足以确认维护用途。新增 CLI 回归确认，带真实结构的委派回执和系统启动消息仍保留 `work/task_child_unconfirmed`，可见正文仍可从工作视图搜索。[分类回归](../../../../../cmd/agentdeck/antigravity_observation_test.go#L165)
- 独立核验使用冷启动 Codex `gpt-6.2-astra`、`high`。三个顶层测试和 14 个计价子测试通过。核验绑定 `HEAD=bc1219b834946528198c5a93121d62b83259ed56`，39 个产品文件的 SHA-256 为 `656935b60732da524f1d566ff7bd20d77bf30f37304f890ef55d201503f0dc6a`。主控另验证了 CLI 隔离端到端、JSON 金标、相关包的 `go vet` 和构建。正式复评仍待补齐原生用途证据。

#### Round 1 后续修复

- `T3-R1-F3` 候选接入已安装 `agy` 1.5.21 的编译描述符中的 `CascadeTrajectorySummary.trajectory_type`（字段 22）。`BRAIN_UPDATE`（16）是独立维护类型，描述符未标记为弃用。字段 17 的 `CortexTrajectoryMetadata.root_conversation_id`（字段 6）用于绑定本行。对本机摘要快照的只读形状核验中，97 个根会话有 92 个满足该根绑定，4 个子会话的父标记均与摘要行相符。101 行的已存类型均为普通 `CASCADE`。维护正例使用同一描述符构造隔离夹具。[原生摘要投影](../../../../../internal/ingest/antigravity_origin.go) · [归约回归](../../../../../internal/sessionorigin/antigravity_test.go)
- 本轮接入维护类型的正向路径，保留正常委派任务。在同一 SQLite/WAL 夹具验证自动辅助、All 保留、来源摘要丢失用途时撤回旧分类、错配 ID、重复类型、仅有摘要和后续用户输入。候选由新冷启动评审确认最终处置。

#### 下一步指令

修复：antigravity-support / agy-observation-views

## Round 2 — 2026-12-02

### 独立复评结果

📊 综合评分 8/10

✅ 结论: FAIL

- `T3-R1-F1` 和 `T3-R1-F2` 已关闭。不可读或损坏的扩展配置保留库存，恢复后更新，确证删除后移除。旧目录别名在费率变更前后与规范 ID 分别得到 1 和 4 美元。
- `T3-R1-F3` 保持开放。已核实 `BRAIN_UPDATE` 的根绑定和代次更新，普通委派仍归工作。正例来自安装版本描述符派生的 wire 夹具。复评新增 `T3-R2-F1`，修复后共同结算。
- **T3-R2-F1** `[P2]` -> open `ad-antigravity-support-t3`。同一会话的两个获准根提供维护摘要与主日志，其中次选包含用户输入。次选日志有读权限时可从 Work 查询。仅撤掉其读权限后，首选继续扫描，会话却被改为辅助，Work 命中降为 0。已获准的同级副本暂不可读时应停用维护判定，并保留首选读取。恢复读取后，含用户输入的会话仍应在 Work。[选源](../../../../../internal/ingest/antigravity.go#L153)

复评绑定 `HEAD=bc1219b834946528198c5a93121d62b83259ed56`、46 个产品文件和 SHA-256 `4d7f2ea20884a7f98ca918b69244b4be70b09ae4495fe10501091fa18484f9c6`。冷启动 Codex `gpt-6.2-astra` 使用 `high`。独立隔离探针退出 1，F1、F2 定向通过。按阻塞早停规则结束。

- **Completion gate**: `NOT_VERIFIED`

#### 下一步指令

修复：antigravity-support / agy-observation-views

## Round 3 — 2026-12-02

### 独立复评结果

📊 综合评分 10/10

✅ 结论: PASS

- `T3-R2-F1` 已关闭。回归实际撤销并恢复次选日志的读取权限，会话在各阶段均留在 Work。确认删除次选日志后，首选日志与摘要成为有效的维护证据。独立探针还验证了格式无法识别的同级备用日志会阻止维护分类，另一个来源的分类保持正确。[权限回归](../../../../../internal/sessionorigin/antigravity_test.go#L140)
- `T3-R1-F3` 已关闭。已核实版本结构的维护摘要和获准日志可推导辅助。同代用户输入触发用途冲突，缺日志、根错配、类型重复及普通委派均保留 Work。仅改变摘要用途即使旧分类失效，重新归约推进证据 revision。[同代回归](../../../../../internal/sessionorigin/antigravity_test.go#L74) · [委派回归](../../../../../cmd/agentdeck/antigravity_observation_test.go#L165)
- `T3-R1-F1` 与 `T3-R1-F2` 沿用 Round 2 的关闭结论。

独立复评的五包定向测试和隔离探针通过。主控八包定向通过 72 个顶层测试与 59 个子测试，相关 Go vet 和隐私检查通过。候选绑定 `HEAD=bc1219b834946528198c5a93121d62b83259ed56`、46 个产品文件和 SHA-256 `90c340e6688d965e4a588e3fec209580d00a3ae608779882a470a14b9718705c`。评审前后内容一致。真实客户端后台维护会话仍由集成验收采样。

- **Completion gate**: `NOT_VERIFIED`。首次全量 Go 运行 27 个包通过，3 个包的测试夹具失败。

#### 交付核验修复

- CLI 夹具在下一次读取前等待分离扫描工作进程完成提交。`waitForBackgroundScan` 原先在该测试中只登记清理，调用后的 schema 探针可与后台写入重叠。GUI 合同夹具同样在禁用来源前等到扫描提交。原断言和金标继续核对既有行为。
- 更新内建规则顺序的 CLI 与 reducer 断言。桌面日界用例增加 Antigravity 边界内外的输入，同时核对 All 聚合。Schema 34 兼容夹具先剔除 Schema 40 的对象和列，再以真实旧结构验证正常升级。
- 上述变化仅涉及测试。随后在新候选上独立核对七个测试文件，重跑三个受影响包，复用其余未变包的全量结果。

## Round 4 — 2026-12-02

### 交付夹具复评结果

✅ 结论: PASS

与 Round 3 的已暂存版本逐字节对照，七个差异路径均为 Go 测试文件，生产文件全部一致。原来的四项发现保持关闭。独立复评通过三个包的定向测试，覆盖 CLI 合同与完成时序、日界计数、规则顺序和 Schema 34 旧结构升级。完整的失败用例定向复跑通过 7 个顶层测试和 39 个子测试。

HEAD 为 `bc1219b834946528198c5a93121d62b83259ed56`。50 个候选文件的聚合 SHA-256 为 `c16a2d4d7a0409c132a8a9ffc73e75b9bc7fb1b19164cdde4cca29f46a7dc503`。独立复评使用冷启动 Codex `gpt-6.2-sol`、`xhigh`。

- **Completion gate**: `VERIFIED 3/3`。三个受影响包全包重跑通过，复用 27 个未变包的全量结果。两个包无测试。精确对象为 `content_state:antigravity-support:agy-observation-views:bc1219b834946528198c5a93121d62b83259ed56:c16a2d4d7a0409c132a8a9ffc73e75b9bc7fb1b19164cdde4cca29f46a7dc503`。
