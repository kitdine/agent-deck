---
status: active
topic: auto-update
subject: cask-auto-updates
---

# cask-auto-updates 任务评审

## Round 1 — 2026-12-20

## 📋 auto-update / cask-auto-updates 独立评审

📊 综合评分 10/10

✅ 评审结论

Verdict: PASS
Completion gate: VERIFIED

### 🔴 严重问题（必须修复）

无。

### 🟡 改进建议

无。P0–P3 均无未关闭发现。

### 🟢 做得好的地方

- `packaging/homebrew/agentdeck-app.rb.tmpl:16` 在顶层 `homepage` 与 `depends_on` 之间声明一次布尔值 `auto_updates true`。两个渠道共用模板，单 App、互斥、登记和卸载逻辑未变。Sparkle 原位替换不会因此执行 Cask 的登记步骤。
- `scripts/cask-local-driver.rb:60–63,122–123` 只增加独立的读写方法和查询动作。以 nil 区分读取，显式 false 不会被吞掉。对渲染结果和临时变体实测分别输出 `true`、`nil`、`false`。原有步骤、产物及禁用旧式块的解析均保留。
- `scripts/cask_real_brew_fixture.py:35–46` 在复制后的宿主 plist 内更新短版本，保持 build、标识与 App Group 值。补全资源生成后依次签 helper、框架、Widget、宿主，再深度严格验签。`scripts/test-cask-real-brew.sh:68–73` 在返回后才用 ditto 封装 ZIP。既有发布包版本一致性检查仍由 `scripts/package-macos-app.sh:102–119` 独立执行。
- `scripts/test-cask-real-brew-fixture.py:172–209` 分别读取 Ruby DSL 的求值结果和模拟宿主签名瞬间的 plist。两次独立变异均被检出。`scripts/test-macos-distribution.sh:140,185` 只在各自成功渲染后新增整行断言，沿用现有变量和失败退出机制。未发现漏改的金标。tap 的 `cmp` 对比当次渲染和写入结果，Widget 检查按产物和指令判断，旧版卸载定义取自独立的历史样本。CI 内联渲染只替换 URL 两行，保留新声明。

### 📝 总结

**对象与方法**　评审者为 T3 Code 的 Codex harness，`gpt-6.3-astra`，推理档位 `high`。独立冷上下文，作者为 OpenCode `openai/gpt-6.2-sol`。依据任务 7 与架构中「Cask 模板与两条登记路径」，审查上述五个候选文件的差异、调用方、CI 夹具和上游源码，执行隔离的 L3 定向检查与临时副本变异。未发现越界改动。

**被评审状态**　分支 `t3/auto-update-design`，HEAD `b60117e4e20478efd50ea4d2e11a528eae482e6b`。开始与结束的 `git diff HEAD -- packaging scripts | git hash-object --stdin` 均为 `974e9ee565815f837e72f1a8da8da0e2964a4fe5`，五文件共新增 55 行。

**版本对齐的作用**　核对 Homebrew 7.0.21 的 [DSL](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/dsl.rb#L686-L692)、[指定 Cask 升级](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/upgrade.rb#L59-L76)、[过期判断入口](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/cask.rb#L499-L530)、[版本读取与比较](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/cask/cask.rb#L871-L1002) 和 [plist 字段](https://github.com/Homebrew/brew/blob/7.0.21/Library/Homebrew/bundle_version.rb#L13-L25)。

- CI 点名升级，Homebrew 传入 `greedy: true`，仍执行 bundle 判断。记录版本不同于 tap 时，有明确版本且仅一个 App 的自动更新 Cask 从已安装目标的 Info.plist 读取短版本和 build。精确匹配可跳过升级。本夹具的 tap 版本没有逗号 build，整数 build 为 1，三个数字分段的短版本可直接比较，旧于目标才升级。该结论限于这些输入。
- Debug 默认短版本为 `0.6.0`，build 为 `1`（`apps/macos/Config/AgentDeck.xcconfig:9,12`）。即使不对齐，当前 `0.6.0` 与对齐后的 `1.2.3` 均低于 `1.2.4`，按该版源码推演，现有场景没有一个必然因此改变结果。对齐让回归独立于 Debug 默认值。若默认值升到 `1.2.4` 或更高的同格式版本，未对齐时 `lifecycle` 和 `upgrade-during-session` 会跳过实际替换，无法验证新回执和占锁时保留回执两条路径。旧版首次升级两次尝试的起点均为真实 `0.6.5`，其他安装、冲突和 HOME 不匹配用例不依赖此升级判定。
- 修正仅针对合成归档的版本标识，原测试仍独立检查 Resources/version、Caskroom、登记输出、回执和会话存活。未绕过 Homebrew 的比较，未放宽断言，也未改动历史包或真实发行包。

**验证结果**

- 按任务 7 生成临时校验和文件，以 `bash scripts/render-homebrew-cask.sh packaging/homebrew/agentdeck-app.rb.tmpl <tag> <checksums> <output>` 分别渲染 `v0.11.0` 与 `v0.11.0-rc.1`。两个 token 和版本正确，`grep -Fx '  auto_updates true'` 均成功且各命中一次。
- `python3 -B scripts/test-cask-real-brew-fixture.py` 通过 36 项。临时副本删除模板声明后，两个渠道的 grep 均退出 1，新测试在 `1.2.3`、`1.2.4` 均读到 `nil` 并失败。恢复副本声明后单独删除短版本赋值，两例又均因签名时读到 `None` 失败。
- `bash scripts/test-cask-migration.sh --local-only` 通过，明确输出已跳过真实 Homebrew 冲突检查。已核对脚本第 779–783 行的调用条件。`scripts/run-go-test.sh ./internal/installation` 通过，使用隔离的临时 HOME、状态和临时文件目录。
- `ruby -c scripts/cask-local-driver.rb`、`bash -n scripts/test-macos-distribution.sh`、`make check-whitespace`、`git diff --check` 全部通过。

**未覆盖范围**　本机未运行真实 Homebrew、Xcode 构建、真实签名封装及完整的 `scripts/test-cask-real-brew.sh` 和 `scripts/test-macos-distribution.sh`。实际安装、升级、回滚与 Widget 行为仍待 CI。上游源码推演与模拟签名不构成实机验收。按既定范围不增加 Sparkle 后再升级的联合验收。

**Task checkpoint**　上述 HEAD 和指纹对应任务 7 的评审通过。完成门禁待主控核验，提交与推送建议均待门禁通过后再定。
