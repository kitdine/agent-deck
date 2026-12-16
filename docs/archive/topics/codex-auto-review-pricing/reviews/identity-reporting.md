---
status: historical
retired: 2026-12-16
topic: codex-auto-review-pricing
subject: identity-reporting
---

# 计价身份报告评审

## Round 1 — 2026-12-11

Verdict: FAIL

Completion gate: NOT_VERIFIED

Claude Code Opus 5.5 high 独立评审，基线 `59e10664dfb5780f888d0f576882f0dfee814ee0`，16 文件树 `3e13d3503cbe33f5697ba425fce4de1c6e1c8e2e`，规范差异 SHA-256 `7effb312ab23b0de6512ae4db155b17a2296196378d602028036a3ac6794f1ac`。OpenCode 初稿由 Codex Sol max 接续。评审核对分组、未映射余项、单响应明细、TOKENS、无网络访问、空模型、价格命令信封与限制条数。十个宽度对照仅新增未计价说明，120 列和 160 列原断言通过。48 列的既有 scope 提示实际宽 82 列，旧模型名缩略同基线。

- **IR-R1-F1 · P3 · open**。移除 `mappingSummaryFields` 对 MAPPED 行的终端清洗后，原测试仍通过。独立探针给两个模型标识加入 ESC 和 BEL，原候选通过，去掉清洗后两条报告路径都泄漏控制字节。应在真实 stats 和 summary 文本入口保留该反例。
- **IR-R1-O1 · 既有测试问题 · open → ad-bug-session-tree-stats-fixture-clock**。2026-12-12 00:59 UTC 的额外回归选集中，四个 TestCodexSessionTree 方法在候选和基线同时失败。固定日期输入与 30 天过滤需单独核对，原隔离语料回放用例因缺授权 manifest 跳过。该问题与先前登记的账本静态发现分开追踪。

独立检查的 CLI 主选集通过 57 个顶层与 67 个子用例，usage/doctor 定向 60 项、desktop 13 项通过。三个分组变异均触发对应断言。未在本轮运行全量、整包 race、真实语料或原生宿主。

**R2 送审。** 主控仅在 `pricing_identity_reporting_test.go` 增加 `TestIdentityReportingMappedRowsSanitizeTerminalControls`。限定有计价报告的 stats 和 summary，核对保留 MAPPED 与两侧模型标识并拒绝 ESC、BEL。候选 `f4e11b7bf29386771c8c69451cff901b382d2061`，相对基线规范差异 SHA-256 `6a43fb2ed46af97ab2da05ab54b5d45be0c85ac991f99dec5e99a098d6ef3e5d`，格式及差异空白检查通过。

## Round 2 — 2026-12-11

Verdict: PASS

Completion gate: VERIFIED

Claude Code Opus 5.5 high 独立冷复评固定树 `f4e11b7bf29386771c8c69451cff901b382d2061`，基线 `59e10664dfb5780f888d0f576882f0dfee814ee0`，规范二进制差异 SHA-256 `6a43fb2ed46af97ab2da05ab54b5d45be0c85ac991f99dec5e99a098d6ef3e5d`。较 R1 仅增加一个 32 行测试方法。

**IR-R1-F1 · closed**。在实际 stats 与 summary 文本入口都带入计价报告，要求 MAPPED 和两侧模型名可见，且不含 ESC 与 BEL。私有导出经项目 Go wrapper 运行两个入口通过。仅去掉清洗时，两者均在控制字节断言失败；仅移除 MAPPED 时，两者均在存在性断言失败。两组变异退出 1，恢复后定向集退出 0，共 35 条 PASS（含子用例）。复用 R1 的分组、明细、离线、十宽度及金标证据，精确候选门禁 5/5 通过。

四项旧日期用例由 `ad-bug-session-tree-stats-fixture-clock` 跟踪。后续基线整合、报告时效、原生与全量 CI 另按各自范围核验。
