---
status: historical
created: 2026-11-29
retired: 2026-11-30
---

# 缺陷：升级到 v0.8.0 后，历史请求缺少计价事实，直到手动重建

Beads：`ad-bug-request-facts-not-backfilled`。来源为 GitHub Codex 对 PR #91 的事后评审（P2，`internal/usage/usage.go:1926`）。

## 现象

2026-11-29 在隔离 HOME 中复现：先用 v0.7.5 扫描一个 Claude 会话与一个 Codex 会话，再用 `main` `faeb8ab8` 扫描两次。核心库升到 schema 39，`usage_request_facts` 仍为 0 行，`usage summary` 的计价原因保留 `invocation_boundary_unverified`。执行 `usage rebuild` 后该表为 2 行，这条原因消失。

## 根因

计价迁移新建空的 `usage_request_facts`，但 `ParserVersion` 仍是 8，且 Claude 的版本 7 仍视为当前。未变化的来源在清单阶段被跳过，追加的来源从已提交游标继续，较早的请求不再读取。`docs/topics/cost-transparency/architecture.md` 的发布段要求：现有来源可提供所需且唯一的补证时读取。

## 修复边界

1. 升级后的第一次普通扫描读取每个仍存在的来源一次，为已存请求补上计价事实；两个客户端、普通与压缩来源、版本 7 与 8 的检查点都适用。此后未变化的来源照常跳过。
2. 补证不改变请求的集合、次数、用量与归属：同一请求不重复计数，OTel 与 JSONL 的归属不变，来源已经消失的请求保留原样且没有新事实。
3. 中途取消、崩溃或失败后再次扫描能继续完成；已完成的来源不重读。
4. 只在解析结果会改变的来源上重读；会话索引的解析版本不变，不因此重建。
5. 重读期间读取端的行为沿用既有的解析器升级规则：不返回混合或重复的结果，进度沿用既有的 `re-reading after parser update` 文案。
6. 为 Claude 版本 7 保留的兼容例外随版本 9 失效，相关的覆盖判断（压缩会话修复第 36 条）一并更新。

7. 普通来源的检查点带完整前缀摘要时，补证前先核对整个已提交前缀，不一致按内容被替换处理。v0.7.5 写的检查点没有这个摘要，沿用既有的尾部锚点判断。

## 方案

`usage.ParserVersion` 由 8 升到 9，Claude 版本 7 的例外删除，清单与两处覆盖判断共用 `usageParserOutdated`。Codex 版本 8、Claude 版本 7 与 8 的检查点原位补证：已提交前缀只用来提取事实，游标之后的记录照常增量处理，事实与版本 9 在同一事务提交。只有来源拥有该事件，且时间、模型与全部用量与库中一致时才写入。没有走整源重放，因为主会话与子代理共用 `sessionId` 时，整源重放会改写轮次编号与工作信号。

## 验证

- 新用例覆盖普通、压缩、归档副本、子代理、消失来源、运行绑定、OTel 归属、取消、发布失败与续扫，以及 scan、共享轮次、serving 三种轮次。在未修改的 `115c7751` 上主要用例失败。
- 25 项变异全部由 `--- FAIL` 击杀，无编译失败；第 7 条另有一项变异被击杀。
- 在叠加到 `07c298185bbc649277e921ff80b50bbf15610d8a` 之前，全量 Go 的 30 个包通过；`usage`、`scanruntime` 的 race 通过。叠加并加入第 7 条后，全量 Go 再次通过。
- 隔离 HOME 中用真实 v0.7.5 二进制建库后升级：小语料 58 条事件的事实由 0 变 58，`invocation_boundary_unverified` 消失，事件、工具、工具文件、信号、会话五张表的摘要不变；大语料 107100 条事件全部得到事实，后台扫描首次 52 秒。
- 合成语料进程内实测：普通 2380 文件约 1.57 GB，升级后首扫 41.7 秒，第二次 0.18 秒，峰值内存约 64 MB；压缩 1700 文件约 1 GB，首扫 25.7 秒，第二次 0.08 秒，约 84 MB。
- 未运行 macOS/Swift 测试，本修复没有 Swift 改动。

## 残余风险

- 升级前后之间被压缩的来源解码两遍。
- `watch` 在文件指纹不变时不扫描，补证等下一次普通扫描。
- 库中用量与来源重新解析不一致的请求不补事实，可用 `usage rebuild`。

## Review — Round 1 — 2026-11-29

### 📋 首轮评审

📊 总分 8.5/10

✅ Verdict: FAIL

- **Reviewer**：Codex `gpt-6.2-sol`，reasoning effort medium，冷上下文只读，请求号 `v080-fix-request-facts-review-e11-r1`。作者 Claude Opus 5.5，effort medium。
- **Reviewed state**：`07c298185bbc649277e921ff80b50bbf15610d8a` 之上的 11 个未提交文件，SHA-256 清单摘要 `f86aa150ab7717eca1002942df39198b76a6316c7d65849d0a45bc97340d9bb3`。
- **Method**：源码检查压缩与共享读取、游标与状态续接、归属 SQL、原子提交与失败重放；隔离副本运行 `internal/usage` 的定向用例与一个复现用例。未实测共享与 serving 集成、压缩转普通的竞态与真实旧库升级。

#### 🔴 必须修复

- **FACTS-R1-F1（P2）**：普通 Codex 来源的已提交前缀被同长度改写、末尾 4 KiB 不变时，补证仍信任旧检查点，即使其中有完整前缀摘要（`internal/usage/usage.go:1501`）。

#### 🟡 建议改进

无。

#### 📝 总结

主控核实：v0.7.5 写的检查点没有完整前缀摘要，这一路径只影响 v0.8.0 开发期的版本 8 库。处理见修复边界第 7 条与 `TestUpgradeBackfillRejectsRewrittenPrefix`，由 PR 上的 GitHub Codex 评审确认。

完成门禁：NOT_VERIFIED

## Review — Round 2 — 2026-11-30

### 📋 PR #94 的终轮复评

📊 总分 9.5/10

✅ Verdict: PASS

- **Reviewer**：GitHub Codex（`chatgpt-codex-connector`），在 PR #94 上评审。Round 1 之后的增量作者为 Claude Code 主控。
- **Reviewed state**：`03f67dd7dbaa7b68359ffd342def3d083f4ac39a`（修复 `750999b20275c23ce7fba702b9e60724deb81676` 与 `5b76aeda` 的合并），没有发现主要问题。
- **Method**：对 PR 差异的静态评审，不执行测试。

#### 🔴 必须修复

无。FACTS-R1-F1 在 `750999b2` 中关闭。

#### 🟡 建议改进

无。

#### 📝 总结

主控核对：`750999b2` 的内容上全量 Go 通过；撤销前缀摘要核对，`TestUpgradeBackfillRejectsRewrittenPrefix` 失败。PR 的 9 项 CI 检查在 `03f67dd7` 上全部通过。合并提交 `8313192d7e6c8c8bc528fa31ee3077c920c9a056`，tree `85f14ddac7eb4d9c5f6bd45c44e80cecca9e1296`，等于 `03f67dd7` 的 tree。

完成门禁：VERIFIED（`fix:request-facts-not-backfilled`，3/3）
