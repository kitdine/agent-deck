---
status: historical
retired: 2026-12-17
created: 2026-12-16
---

# 缺陷：main 重复运行 PR 已通过的 macOS 检查

## 现象

观察的 40 次合并中，37 次合并树与 PR head 树相同。同期抽查的 40 次
main 推送中有 8 次 CI 失败，其中 5 次未取得 macOS runner，3 次在相同
代码上遇到偶发失败。每次完整运行约占用 3 小时 macOS runner 时间。

## 根因

`ci.yml` 和 `cask-real-brew.yml` 分别处理 PR 和 main 推送。main 推送
原先仍会运行适用的 macOS 检查，即使同一棵 Git 树上的对应 PR 检查已通过。
GitHub 的 PR 运行元数据使用 head SHA，默认 checkout 使用 PR 合成合并提交，
因此还需确认实际测试树。

## 修复边界

仅当以下条件全部成立，main 推送才复用对应工作流的 macOS 结果。

1. 事件是推送到 `refs/heads/main`，且工作流为首次运行。提交恰有两个父
   提交，推送前 SHA 等于第一父提交。
2. 第一父提交是第二父提交的祖先，且合并树与第二父提交树一致。
3. 同时查询本仓库针对第二父提交的两个工作流的最新 PR 运行。CI 运行
   必须存在且其最新 attempt 成功，Go（含 Mac race 步骤）、八个 Linux
   race 分片及桌面作业均须成功并检出同一棵树。Cask 有 PR 运行时，
   同样要求最新 attempt 和安装作业成功且检出同一棵树。Cask 查询
   返回空时，仅 CI 可以复用。
   Cask 的 PR 与 main 路径过滤相同，若它仍在 main 上触发，则完整
   运行安装检查。

Ubuntu 判断作业将所有引用的运行写入日志与 job summary。作业失败时
工作流继续执行，只有判断作业和步骤成功且步骤明确输出 `true` 才可复用。
checkout 步骤限时 1 分钟，判断步骤限时 2 分钟，作业总限时 5 分钟。
必要证据缺失、检查未成功或查询出错时，运行适用的完整检查。
文档分类仍决定纯文档快速路径，
Linux 文档和适用的 portable 检查继续运行。PR、release 分支和手动触发
沿用现有检查路径。

依赖或 Go 版本变化形成新缓存键后，如果该次 main 推送复用了 PR 检查，
main 不会保存新键的缓存。后续 PR 首次使用该键时各自冷编译，直到一次
完整的 main 运行写入共享缓存。可在 main 工作流运行上选择
**Re-run all jobs** 补齐缓存。冷编译增加的耗时未实测。

## 验证

`make check-ci-docs-tools` 的 CI 工具测试 119 项和 Hooks 测试 93 项通过。
覆盖判断作业的 checkout 失败、判断步骤写出结果后失败、超时和空输出，
以及跨工作流的最新运行、重跑、缺失运行、分页、查询错误和实际测试树。
上一轮 50 项变异捕获了判断失败与输出门禁、跨工作流和产品失败传播问题。
本轮 8 项变异也均触发断言失败，包含 6 项超时边界和 2 项重跑条件。
隐私与空白检查通过。

以只读 GitHub 数据回放历史运行。两个判断在 `8ade95c9` 和 `e3010025`
均引用 CI 与 Cask 的 attempt 1。 `73fac3c2` 的合并树不同，且第一父
提交并非第二父提交的祖先，保留完整检查。 `fdca44bd` 和 `52d56e33`
没有触发 Cask，CI 仅复用各自的 CI attempt 1。

## Review — Round 1 — 2026-12-16

- Verdict: FAIL
- Score: 7 / 10
- Completion gate: NOT_VERIFIED
- Reviewer: 独立冷会话，Codex gpt-6.3-astra，与作者模型不同
- Reviewed state: 基线 `74a7ed71f09b885bb22c90ca5d04b871cbc908f5` 加首版候选改动
- Method: 静态核对工作流求值与判断脚本，运行 `make check-ci-docs-tools`，
  在隔离副本中做变异，只读回放历史运行

### 发现与处置

- **A1-F1 · P2**：判断作业在 checkout 失败、崩溃或超时时留下失败作业，
  完整检查全过也会让 main 工作流变红。A1-F1 closed: 两个判断作业改为允许
  失败后继续，下游只认判断步骤成功后明确输出的 `true`。
- **A1-F2 · P2**：两个工作流各自只查自己的 PR 运行，一方未通过时另一方
  仍会复用，没有落实“PR 检查全部通过”。A1-F2 closed: 两个判断都核对 CI
  与 Cask 的 PR 运行；没有 Cask 运行时只有 CI 可以复用。
- **A1-F3 · P3**：给产品步骤加 `continue-on-error` 后相关测试仍通过。
  A1-F3 closed: 测试禁止四类产品作业及其步骤忽略失败，并锁定关键命令。

## Review — Round 2 — 2026-12-16

- Verdict: PASS
- Score: 9 / 10
- Completion gate: NOT_VERIFIED（提交后按该提交记录证据）
- Reviewer: 独立冷会话，Claude Sonnet 5.5，与作者使用不同 harness，未参与首轮
- Reviewed state: 同一基线加修复后的候选改动
- Method: 对照 GitHub 文档与 runner 源码核对 outputs、`job.status`、
  `needs` 和 `!cancelled()` 的语义；隔离副本内运行 118 加 93 项测试与
  20 项自选变异，均以断言失败捕获；只读回放五次历史合并

### 结论

首轮三项发现均已关闭，没有发现误复用或假通过路径。PR、release、手动触发
和纯文档推送未见退化，原有断言没有实质放宽。改动后的工作流尚未在 GitHub
上实际运行。

### 发现与处置

以下四项均不阻塞，已在本轮之后修复，由主控逐行核对差异并确认测试结果。

- **A2-F1 · P3**：判断作业只有作业级超时，checkout 挂住时整体结论不确定。
  A2-F1 closed: checkout 与判断步骤分别限时，作业总限时放宽到 5 分钟。
- **A2-F2 · P3**：新依赖键的 Go 缓存可能不再由 main 写入。A2-F2 closed:
  接受该代价，修复边界已写明影响和补齐方式。
- **A2-F3 · P3**：稳定文档索引指向会被归档的修复记录。A2-F3 closed:
  已删除该索引行，契约保留在文档工作流中。
- **A2-F4 · P3**：在 main 上全部重跑仍会复用，无法强制完整复验。
  A2-F4 closed: 只有首次运行可以复用，重跑执行完整检查。

## 证据收尾 — 2026-12-17

- 完成门禁查询结果为 `VERIFIED`。
- 交付状态：`ed90cb4a0a51e21c135b00c452ac59a32c0f279b`，经 PR #130 合入 `main`，随 v0.10.0-rc.1 与 v0.10.0 发布，
  两个标签均指向 `c7a310e4636169c55389940b7aa070daa67fdb96`。
- 依据：CEv1 边界 `fix:main-push-ci-reuse` 的评审与 CI 两项准则在交付状态上均有通过证据。
  各轮记录的门禁值是当轮评审时的状态，未改写。
