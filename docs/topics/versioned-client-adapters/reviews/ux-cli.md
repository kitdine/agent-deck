---
status: active
topic: versioned-client-adapters
subject: ux/cli.md
---

# ux/cli.md 评审

## Round 1 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：7/10

Verdict: FAIL

Completion gate: NOT_VERIFIED

#### 🔴 严重问题（必须修复）

- [VCA-R1-F1](requirements.md) · P1　四项决定仍可被当成待选方案，任务执行者可取消格式提示或继续删除缩短文件的历史。处置：OPEN

- **VCA-R1-F10 · P2**　位置 `ux/cli.md:19,26-46`。标本把 partial 放在域内，并称有警告仍显示 Scan complete 且警告走标准错误。实际扫描在顶层置 partial，文本输出走同一写入器的 Scan partial 分支。
  - 依据 `cmd/agentdeck/main.go:2053-2077,2099-2115`、`internal/scanruntime/scanruntime.go:70-87`、`internal/doctor/doctor.go:654`。
  - 建议修复　按命令分别给出带警告的文本、JSON 和 NDJSON 终态，保留 doctor 分组。将无需重试和覆盖不完整分别说明，完成最终界面核对。
  - 处置：OPEN

#### 🟡 建议改进

无额外建议。

#### 🟢 优点

诊断分组和原因码沿用现有通道，路径示例为虚构数据。

#### 📝 总结

独立评审者为 Codex GPT-6.3 Astra，medium。采用冷上下文静态对照、数据流追踪和反例推演。上述问题修订后需复评。

Reviewed state 为 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，目录 `docs/topics/versioned-client-adapters/`。

- `requirements.md` 1c6e833f007134af648cb24868ad3d45aa11bc72
- `architecture.md` f3d6925917cfdf997eb1749aff8da51b6366eb0b
- `ux/cli.md` 4bddb25f7b61e3a101c110994e285f3af480b1db
- `ux/menubar-health.md` 6faa309959b2d6fbe856a35129b54c4226bff0ab
- `tasks.md` d5c72c6ac4662f7be3ea9061f2d4f6e89f5d9264

`git hash-object` 核对上述五份文件，退出码 0，全部匹配。`python3 scripts/check-docs.py` 退出码 0，仅证实结构。核对版本契约、下游草稿、仓库源码及作者脱敏测量汇总，未重跑采样、测试套件、原型或原生渲染，未访问真实状态及客户端数据，未执行 CEv1 门禁。

## Round 2 — 2026-12-19

### 📋 设计文档评审

📊 综合评分：9.5/10

✅ Verdict: PASS

Completion gate: VERIFIED

#### 🔴 严重问题（必须修复）

无。

#### 🟡 建议改进

无。

#### 🟢 优点

- 统一扫描（`agentdeck scan` 文本、JSON、NDJSON）、分域命令（`usage scan`、`session scan` 文本与 JSON）与 `agentdeck doctor` 文本/JSON 标本均已逐字对齐现行代码写入路径与通道划分，无多余或虚构字段。
- 准确区分隐式扫描未完成（`scan_incomplete`）、`--no-scan` 已存部分覆盖（`source_coverage_partial`，仅 `stats`/`summary` 支持）以及缓存内容失败不触发 `watch` 的 `scan_pending`，并清楚说明「覆盖不完整」与「是否自动重试」相互独立。
- 全部示例使用虚构相对路径，不暴露原文、版本猜测或无依据的升级提示，符合现行隐私边界。

#### 📝 总结

- 评审者与方法：独立冷上下文复评 Worker，Antigravity / Gemini 4 Neon（XHigh），未参与起草或修复。逐行对照 `cmd/agentdeck/main.go:1850-1888,2053-2115,3218-3228,3865-3930,4435-4633,5135-5215,6206-6228`、`cmd/agentdeck/source_coverage.go:1-13`、`internal/ingest/source_failure.go:18-48,128,233` 与 `internal/doctor/doctor.go:642-655` 核实全部命令的文本、JSON、NDJSON 与通道语义。
- Reviewed state：分支 `t3/versioned-client-adapters`，HEAD `24b081e1ee789595abe661b077a5c3151a28bf27`，未提交文档 blob：
  - `docs/topics/versioned-client-adapters/requirements.md` `cd7a079e033d3026939dd4ffeafad96631e0d1c8`
  - `docs/topics/versioned-client-adapters/architecture.md` `735ac8718cbc1766b040a3aeaa4230997803b202`
  - `docs/topics/versioned-client-adapters/ux/cli.md` `b684c214fd0b2853d0c0f083a16573c30707c7c2`
  - `docs/topics/versioned-client-adapters/ux/menubar-health.md` `2b04b01eb6c88fdfc14cdadb53a1d0de42d4c4ca`
  - `docs/topics/versioned-client-adapters/tasks.md` `477dc479098b781cebc319287b729442c14e3635`
- 证据命令与退出码：`git hash-object` 核对 5 份文档均匹配（退出码 0）；`git diff --check`（退出码 0）；`python3 scripts/check-docs.py`（退出码 0）；`bash scripts/check-topic-docs.sh versioned-client-adapters`（退出码 0）。
- 未覆盖范围：未执行 Go 端到端 CLI 运行测试，未访问真实状态或客户端目录，未执行 CEv1 门禁。注：若 `architecture.md` 后续修复 `VCA-R2-F3` 时为待核更正新增独立 CLI 原因码，本页需同步复核。

#### 上轮发现处置

- **VCA-R1-F1**：CLOSED。`docs/topics/versioned-client-adapters/ux/cli.md:7` 已锁定为 D1 最终设计稿，仅新增 `source_format_unrecognized`，无选项 B 分支。
- **VCA-R1-F10**：CLOSED。`docs/topics/versioned-client-adapters/ux/cli.md:15-67` 已修正 `partial` 为信封顶层字段，修正 `agentdeck scan` 文本为标准输出的 `Scan partial` + `warnings:`、补齐 JSON 与 NDJSON 终态，并分别给出 `usage scan`、`session scan`、`doctor` 及报表/监控的准确输出契约，经对照 `cmd/agentdeck/main.go` 逐项一致。
