---
status: historical
retired: 2026-12-02
created: 2026-12-02
---

# 缺陷：Claude 样本写入门测试的预置受生产存储期限影响

Beads `ad-bug-sample-write-gate-ci-flake`。v0.9.0，Lane A。
工作区 `agent-deck.fix.sample-write-gate-ci-flake`，分支 `fix/sample-write-gate-ci-flake`。

## 现象

CI `46371742195` 的 race shard 0 中，`TestSampleClaudeAccountWriteGate/A_to_B/baseline_false/start/claude_local_cache` 失败。保留的 CI 日志只有失败摘要，无法还原当时的断言。

## 根因

该用例用生产 StatusLine 写入路径初始化夹具，继承 200 ms 存储期限。合成 SQLite 写锁复现了夹具初始化超时，此时真实采样门禁尚未执行。这是一个独立证实的失败路径，历史 CI 的具体失败位置未确定。

## 修复边界

直接预置测试需要的三个 StatusLine 窗口，沿用信封、提醒和订阅基线夹具。实际采样、写门禁、投递守卫、重置和断言继续经过生产路径。范围限 `internal/quota/sample_local_test.go`。

## 验证

候选为基线 `73e6f01dd1747cac714884ef89af1e7a70349282` 加该文件的二进制 diff SHA-256 `ecffa56dffca165f4769938afdc7f5d0bbbf782c07006035a704bbffca00adb8`。文件 blob 为 `60bfeb5b37d7d966f78777f65f79bce35e01da93`。验证在 Intel macOS 和隔离 SQLite 中执行。

- 同一 450 ms 写锁下，旧预置在采样前报 `context deadline exceeded`，退出 1。候选等锁释放后完成预置及原断言，退出 0。
- 旧夹具和候选的八组 `A_to_B` 初始窗口、信封、提醒和订阅上下文一致。临时变异绕过门禁，原断言报 `ordinary cache changed`，退出 1。
- `scripts/run-go-test.sh -p 1 -run '^TestSampleClaudeAccountWriteGate$' ./internal/quota` 通过 208/208，退出 0。
- 完整竞态运行触发默认 10 分钟超时。四个补充分片中两个共 96 例通过，两个在临时 SQLite 初始化阶段超时，完整竞态仍待 CI。

## Review — Round 1

### 📋 Claude 样本写入门测试评审

📊 总体评分：9/10

✅ 评审结论：PASS

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

**SWG-R1-F1 已关闭。** 夹具等价范围是窗口、信封和提醒。新预置的初始 `quota_projection_revision` 比旧预置少 1，因为少走了一次会增加修订号的生产提交。目标用例从各自预置后开始比较窗口与缓存状态，继续经过实际的采样、写门禁、投递守卫和端点断言。

#### 🟢 已满足的部分

受控 450 ms 写锁能区分旧夹具初始化失败和修复后成功。独立评审核对四种启停与订阅基线组合。用于暴露差异的对照仅报告预期的随机值和初始投影修订号差异。独立运行 `scripts/run-go-test.sh -race -run '^TestSampleClaudeAccountWriteGate$/^A_to_B$' ./internal/quota`，八例通过，退出 0。

#### 📝 总结

基线 `73e6f01dd1747cac714884ef89af1e7a70349282`。代码相关候选 SHA-256 为 `ecffa56dffca165f4769938afdc7f5d0bbbf782c07006035a704bbffca00adb8`。独立评审由 Claude Code Opus 5.5 high 完成，主控核对工作区内容身份和直接证据。完整非竞态目标测试 208/208，通过。全矩阵竞态留待 PR CI。原 CI 失败的具体路径仍未确认。

完成门禁：VERIFIED
