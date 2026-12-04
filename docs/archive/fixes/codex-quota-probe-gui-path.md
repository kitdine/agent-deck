---
status: historical
retired: 2026-12-02
created: 2026-12-02
---

# 缺陷：GUI 启动的额度探测找不到 Codex CLI

Beads `ad-bug-codex-quota-probe-gui-path`。v0.9.0，Lane A。
工作区 `agent-deck.fix.codex-quota-probe-gui-path`，分支 `fix/codex-quota-probe-gui-path`。

## 现象

原生安装的 Codex 仅由 `$HOME/.local/bin/codex` 暴露时，GUI helper 的固定 PATH 无法启动 `codex app-server`。额度探测返回 spawn 失败，联合身份和额度探测同样在启动前失败。隔离测试镜像 GUI PATH 的目录顺序，以避免调用本机真实 Codex。

## 根因

额度和 `account/read` 共用的 `newCodexCommand` 以裸名调用 `exec.CommandContext`。该入口此前没有用户目录中的受信回退。

## 修复边界

复用既有可信执行路径校验。仅在 `exec.ErrNotFound` 时尝试固定的 `$HOME/.local/bin/codex`，执行校验后解析出的目标。保留显式路径、PATH 优先级、`ErrDot`、Darwin ACL、失败分类和原超时。改动只涉及 Codex 启动、原校验代码的共享入口及对应测试。

## 验证

基线 `73e6f01dd1747cac714884ef89af1e7a70349282`。主控按 HEAD 与相关源码、测试及依赖锁定文件的 SHA-256 列表计算候选 `7a76e594cea56d3e9b8c1e41b2cab26bd6a2ae8faa22e7bcc1508c90a963cb34`，含两个新增测试文件。工作机为 Intel macOS、Go 1.27.1，使用隔离 HOME、GUI PATH 镜像与合成 Codex。

- `scripts/run-go-test.sh ./internal/quota -run '^TestProbeCodexFindsStandaloneInstallUnderRestrictedPATH$'` 在基线捕获两条探测的 spawn 失败，候选下通过。
- `scripts/run-go-test.sh -race -count=1 ./internal/quota -run '^(TestProbeCodex|TestCodexIdentity|TestNewCodexCommand|TestProbeClaudeProse)'` 通过。覆盖额度、身份、路径优先、执行目标、可写祖先、Darwin ACL 和超时。
- CLI 隔离构建、`TestDesktopQuotaRefresh`、三个受影响 Go 包的 vet 通过。
- 全 quota 和 desktop 竞态运行在两包各触发 10 分钟超时。桌面 `TestServingReadClearsStaleStatusWithZeroSummary` 的失败在基线上也出现，`TestServingReadSaturatesSummaryCountsNearTheIntLimit` 在基线和候选的定向运行均通过。整包竞态结果仍待后续检查。

## Review — Round 1

### 📋 Codex GUI 额度与身份探测评审

📊 总体评分：8/10

✅ 评审结论：FAIL

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

**CGP-R1-F1 — 补充回退启动后的超时回归。** 两条受限 PATH 探测证明会正常使用受信安装。现有期限测试为 PATH 入口，补一条受信主目录回退探测在子进程等待回复时按期返回 deadline。

**CGP-R1-F2 — 统一复用函数命名。** `resolveTrustedClaudeCandidate` 和 `claudeACLGrantsNoMutation` 都成为 Codex 与 Claude 共用的校验。改用反映受信可执行文件的私有函数名。

#### 🟢 已满足的部分

独立评审核对基线、回退后的真实路径、PATH 优先、`ErrDot`、显式路径和 Darwin ACL。隔离基线和新测试一起运行时，额度和联合探测均按预期在启动时报错。六种临时路径解析变异均触发对应回归。

#### 📝 总结

候选 `73e6f01dd1747cac714884ef89af1e7a70349282` 加 scoped SHA-256 `7a76e594cea56d3e9b8c1e41b2cab26bd6a2ae8faa22e7bcc1508c90a963cb34`。Claude Code Opus 5.5 high 只读独立评审推荐 PASS。主控按仓库要求将两个范围内的轻量发现送修复。候选定向竞态的包装脚本输出通过，评审端未单独捕获它的退出码。Windows vet 在既有平台包边界失败，完整本机 race 尚未通过。

完成门禁：NOT_VERIFIED

修复范围包含 CGP-R1-F1、CGP-R1-F2。

## Review — Round 2

### 📋 Codex GUI 启动路径独立复评

📊 总体评分：9/10

✅ 复评结论：PASS

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

**CGP-R1-F1 已关闭。** 新用例从固定 PATH 外的受信 HOME 安装启动合成 Codex，验证子进程等待响应时仍按约定期限返回。临时取消 HOME 回退、取消命令 context 或延长期限均导致相应验证失败。

**CGP-R1-F2 已关闭。** 两处共用函数及 Darwin/non-Darwin 调用方改用受信可执行文件命名，复评核对函数逻辑一致。

#### 🟢 已满足的部分

额度和身份探测维持同一回退入口。现有显式路径、PATH 优先、相对 PATH 错误、可信链及 ACL 规则均有保护。独立定向竞态退出 0，50 个顶层用例通过。额外两项 ACL 竞态测试和 Darwin、Linux vet 均退出 0。

#### 📝 总结

当前基线 `73e6f01dd1747cac714884ef89af1e7a70349282`。全作用域 SHA-256 为 `3295f1b269722aec2a5d1a07a113d7029cddd6779124083573fea8399351acd5`，包括新测试和三项 Go 依赖文件。Claude Code Opus 5.5 high 冷上下文复评，主控核对实际命令和文件身份。先前的本机整包超时保留在验证历史，远端 CI 将校验签名提交。

完成门禁：VERIFIED
