---
status: historical
retired: 2026-12-16
topic: antigravity-torn-proof
subject: scan-entrypoints
---

# 扫描入口与单域监视评审

## Round 1 — 2026-12-12

### 📋 普通追加时的双域调度

📊 综合评分 7/10

✅ 初评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-SE-R1-F1 · P2 · open**。`internal/usage/usage.go:1004` 与 `internal/session/session.go:565` 将原生日志交给各域自己的读取器，因此两端都跳过共享流。`internal/scanruntime/scanruntime.go:1452` 的 `nativePublicationOrder` 把没有共享流当成可以串行的条件。普通轮次和 `serving.go:339–363` 的启动分批都可能在整个用量扫描完成后才启动会话读取。这违反了架构 §2.2 与 §3 对普通追加独立读取及双域并行的约定。

复用已有 `TestAntigravityReadBytesCountEachConsumerStream`，按首次读取、无变化、正常追加顺序执行。读取量断言通过，但排序通道的建立、关闭和等待各命中两次，包含合法追加轮。该路径不需要特殊损坏内容、手填证明或人为指定竞争次序。没有证据表明产生等待环、数据丢失或某个具体时延。

💡 普通读取和合法追加须保持两端可并发。仅在确有跨端证据依赖时协调有关来源，不能让整轮或整批等待。保留正常单域结果、快照发布、取消、重试和既定文件读取预算。

### 🟡 建议改进

无额外发现。独占监视的 Go 文件操作日志不足以证明所有系统调用的行为。既有未变覆盖错误的诊断一致性风险仍按第 7、8 项的证据范围处理。

### 🟢 已核实的行为

独占监视保留非 nil 空清单。静态核查已有会话库时的路径，未发现新增的会话库打开或读池复用。共享轮次、两域缓存与单库写入资格已作静态核对。作者的七段监视日志记录到 182 次核心库观察和 68 次未变发现观察，会话库与侧文件路径记录为零。

### 📝 证据与边界

基线 `d5f385363d838fc45b7651cd123ffd99e4cf8e9f`，六文件树 `41eb524ba833a59cd1ee546aea5b4f426c0801b1`，标准差异 SHA-256 为 `d3a775869da525d138e76ddd77a3da0895258ad3470435ac127d1f1c2dc6db51`。独立 Codex 6.3 Astra max 冷评，主控核对实际规划及等待路径。私有 Go 1.27.4 离线副本使用 `scripts/run-go-test.sh` 对既有读取量用例增加 `-covermode=count` 观察。作者定向竞态 5 个顶层、8 个子例及相邻 7 个顶层、2 个子例通过。CEv1 尚缺本项工作单元。

独立 Codex 6.3 Astra xhigh 核对主线 `391f9d42` 合成基线 `83e3b8ab163fd91d4373c213356f4c75d51e33a9` 与合成候选 `0a4c3454a0100f76a2faf551746dc97b99af9082`，标准差异 SHA-256 为 `8b138f568c086ab54c0929263c04c5c2e24ba83ef65f69002e8f716f812e3649`。定向 16 个顶层、17 个子例通过，build 和 vet 通过。按 #139 已核对的复议写入顺序执行隔离 CLI 合成对照。解析器 15 到 16 的普通扫描将 4 笔 1100 修正为 3 笔 600，原样重扫无新增，重建仍为 600。非 Codex 检查点未因该版本变化重置。这些数字只说明组合兼容性，未验证用户历史或第 10 项整体结果。

### 后续安排

修复：antigravity-torn-proof / scan-entrypoints / ATP-SE-R1-F1

## Round 2 — 2026-12-12

### 📋 追加并行和分段提交进度

📊 综合评分 8/10

✅ 复评未通过

Verdict: FAIL

Completion gate: NOT_VERIFIED

### 🔴 必须修复

**ATP-SE-R2-F1 · P2 · open**。`internal/scanruntime/scanruntime.go:1556` 用首段清单长度作为下一段的进度偏移。首段的可恢复来源错误允许扫描继续，却没有相应的提交。按 `internal/usage/usage.go:359–369,748–760` 和 CLI 全局扫描契约，已提交数为已处理数减去跳过数。应累计首段实际报告的两项计数，保留全轮总数。

独立复评复用既有 `TestAntigravityProofRoundAppendScheduling` 的扫描与失败登记流程及 `TestCompressedRolloutRoundCoverageAndRetry` 的截断压缩来源。在同一清单中，两个原生来源正常发布，压缩来源报告 `rollout_truncated_or_empty`，跳过数为零。用量进度却报 3/3 已提交，SQLite 覆盖为部分完成，实际仅提交 2/3。

### 🟢 已核实的行为

**ATP-SE-R1-F1 · P2 · closed**。普通追加和启动分批已移除整段用量等待。作者对普通读取和启动追加的覆盖计数均未命中追赶等待。混合清单先消费独立来源和共享流，再处理需要追赶的来源。复评核对了消费者结束通知的幂等性、首段移除和普通及启动轮的收尾责任。未发现重复导入或提前写指纹。

### 📝 证据与边界

独立 Codex 6.3 Astra xhigh 冷复评。基线 `d5f385363d838fc45b7651cd123ffd99e4cf8e9f`，六文件树 `1a14514b45044cfa8f27756d7e7b5a11b2de32c4`，标准差异 SHA-256 为 `b7e2c86cb8bbf77ded02750c7f30ebca909c2a46d645fd930b3b3898899cff2d`。主控核对三文件增量、进度定义和分段偏移。作者定向竞态 5 个顶层及 6 个子例通过。独立隔离归档通过 `scripts/run-go-test.sh` 运行临时覆盖用例 `TestReviewR2CatchupCommitted`，命中上述进度偏差。该合成清单走正常扫描入口，不注入证明或强制并发次序。未确认用户现场出现过该组合，未发现数据丢失。

主线组合树 `76263823a603415d5cd4feb1ffdad1743ea5b91b` 的差异已核对。获得阻塞证据后停止扩验，未运行组合树双域监视、重建或第 10 项验收。独占监视证据仍限 Go 层观察。

### 后续安排

修复：antigravity-torn-proof / scan-entrypoints / ATP-SE-R2-F1

## Round 3 — 2026-12-12

### 📋 分段扫描的提交计数

📊 综合评分 10/10

✅ 复评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。**ATP-SE-R2-F1 · P2 · closed**。ATP-SE-R1-F1 保持关闭。

### 🟢 已核实的行为

`catchupProgress.Update` 分别记录首段实际报告的已处理数和跳过数，后段按这两个数累计，保留全轮清单总数。首段读取失败仍会报告来源问题，继续处理后段时不会把失败项计为已提交。普通追加的双域并行、选择追赶来源、消费者释放和启动分批调度保持不变。

`TestAntigravityProofRoundPartialProgress` 修订前报告 3/3，修订后报告 2/3，与同一清单的 SQLite 覆盖结果 `partial` 一致。截断来源仍报告 `rollout_truncated_or_empty`。正常追加和追赶保持 `complete` 2/2。两例都核对清单标识、来源总数、提交数、跳过数和实际发布内容。两例跳过数均为零，非零跳过的累计仅由源码核对。

### 📝 证据与边界

基线 `d5f385363d838fc45b7651cd123ffd99e4cf8e9f`，六文件树 `269925f098c17bcf1e1851eebc0dbb45a6db12c5`，八位对象缩写二进制差异 SHA-256 为 `1993962c2bdb9fe0f9e8399ddaf93c36c09cf72859f60f876c92e8143ec292b9`。独立 Codex 6.3 Astra xhigh 冷复评核对实际进度回调和回归断言。主控核对两文件增量、交付范围与主线组合，CEv1 五项通过。

作者通过 `scripts/run-go-test.sh -race` 执行部分进度红绿对照。专题树及与主线 `391f9d42` 的组合树 `147e1e421b2c599f7024ebcb57d60d88d1aafae9` 分别通过部分进度、追加调度、双域监视与重建、已提交会话监视共 4 个顶层测试和 2 个子例，零跳过。定向 build、vet、格式及空白检查通过。复评复用同一候选的执行证据。

验证沿用已有截断压缩来源和正常扫描流程，未注入证明或安排强制交错。未确认用户现场出现过这一组合。独占监视的文件观察限于 Go 层。没有执行缺乏实际来源依据的故障时序、全套测试、原生验收或第 10 项整体验收。
