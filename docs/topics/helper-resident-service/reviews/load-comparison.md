---
status: active
topic: helper-resident-service
subject: load-comparison
---

# 任务 10 常驻与按次路径对照评审

作者为 Codex 主账号，评审为 Antigravity（gemini-4-neon）的独立冷会话。评审对象是 `0feade974434c5e1b3782a0b5901366fe7ce9706` 之上的未提交候选，7 个文件：`scripts/test-resident.sh` 的 `compare` 模式、`scripts/test-resident-control.py` 的替身自测、架构文档，以及 `internal/perftrace`、`internal/scanruntime`、`internal/store` 里增加测量计数的四处 Go 改动。没有 Swift 改动。

本任务只交付脚本与替身自测。判定门数值尚未由用户填写，`compare` 在未填写时只报告分布、不给达标结论；真实对照与正式测量留到装配阶段。

## Round 1 — 2027-01-01

### 📋 任务评审

📊 综合评分 79/100

Verdict: FAIL
Completion gate: NOT_VERIFIED

评审对象指纹 `01269973534fa8dc3f8d1173c05758c2940d65cf`，起止一致。

#### 🔴 必须修复

- `HRS-T10-R1-F1`（P2）`compare_fixture` 拒绝空的当日 Token 对象，而真实 Go 产品在当日零事件时正是输出空对象，会挡住这类真实封存语料。
- `HRS-T10-R1-F2`（P2）`comparison_round` 读行与判断进程结束之间有先查后用的竞态，健康运行也可能漏读已落盘的终止事件或误报截断。
- `HRS-T10-R1-F3`（P2）常驻进程提前退出，以及数据库损坏或模式错误，被降级成缺失而不是失败。

#### 🟡 建议改进

- `HRS-T10-R1-F4`（P3）评审补做的 14 项针对核心保护分支的变异全部存活。
- `HRS-T10-R1-L1` 至 `L5`：五条判读精度方面的已知局限建议。

## Round 2 — 2027-01-02

### 🔄 修复复评

📊 综合评分 97/100

✅ Verdict: PASS
Completion gate: NOT_VERIFIED

评审对象指纹 `4db9290d13aa730000fb4d699abea5c331883f6f`，起止一致；四个 Go 文件相对第 1 轮没有变化。

- `HRS-T10-R1-F1` 关闭：空对象按真实 Go 输出放行，缺失与 `null` 仍被拒绝。
- `HRS-T10-R1-F2` 关闭：读取前先采样退出状态，结束后读完已落盘的尾部，不重开超时。
- `HRS-T10-R1-F3` 关闭：常驻进程提前退出与数据库损坏、缺表都记为失败并以失败退出。
- `HRS-T10-R1-F4` 关闭：第 1 轮的 14 项变异与本轮抽查的 9 项共 23 项，全部由具名失败行击杀。
- `HRS-T10-R1-L1` 至 `L5` 全部落实：两条直接修掉，其余如实写入[架构](../architecture.md)已知局限。
- 对照公平性、隔离保护与未填判定门时不判达标三条没有回退。无新发现。
- 评审在仓库外纯拷贝里运行：`test-resident-control.py` 在 umask 022 与 077 下各 250 项通过，`test-resident-hosted.py` 168 项通过，`./internal/perftrace` 8 项、`./internal/store` 323 项通过 8 项跳过，`./internal/scanruntime` 定向 6 项通过。

#### 证据收口

候选原样提交为 `b9ec9e4d62219bedeae9aa13b56a96288e1e5261`，树 `44f8cca4c525c6e1ac0f7806d7ac0bcc8a5cb9a3`。

- 托管 CI：在该提交上的运行 53272171896 中 15 个作业通过、1 个跳过，含 `go_checks`、`verify`、`desktop` 和 Linux race 8 个分片。
- 本机验证：Antigravity 的会话用 `git archive` 导出该提交后在仓库外运行，起止提交树一致。`./internal/perftrace` 整包 `-race` 8 项通过；`./internal/store` 整包 `-race` 323 项通过、8 项跳过；`./internal/scanruntime` 普通整包 314 项通过、1 项跳过，`-race` 只跑本任务改到的用例，17 项通过；`gofmt`、`go vet`、`git diff --check` 与隐私检查通过。

没有做的：

- 真实的 `bash scripts/test-resident.sh compare` 没有运行，任务 1 的正式测量也还没有做。两者都要在装配候选上、机器安静的时段进行。
- 判定门数值尚未由用户填写。填写前 `compare` 只报告分布，不能据此判定达标。
- `./internal/scanruntime` 整包 `-race` 只在托管 Linux 上运行。

任务 10 的交付物是脚本和对照结论两部分。脚本部分已通过评审和验证；对照结论要等实测和判定门数值。因此任务表里本任务保持未完成，证据门禁没有写入，仍为 `NOT_VERIFIED`。
