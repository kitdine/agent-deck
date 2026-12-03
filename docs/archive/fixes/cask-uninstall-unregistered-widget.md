---
status: historical
created: 2026-12-03
retired: 2026-12-03
---

# 缺陷：未登记的旧 Widget 阻止 Cask 首次升级

Beads `ad-bug-cask-uninstall-unregistered-widget`，v0.9.0。工作区使用 `fix/cask-uninstall-unregistered-widget`，创建基线为 main `0fa765c450f73f861a7b29bc1de72161379daa17`。

## 现象

`v0.6.5` Cask 的历史卸载指令直接注销嵌入式 Widget。扩展未登记时 PlugInKit 返回 `remove: no plugin at …`，Homebrew 因此在替换 App 前停止。

## 根因

Homebrew 从安装记录里读取旧卸载定义，所以存量升级需要先满足历史指令的登记前提。

## 修复边界

正式版 App 正常启动时会登记自身签名包内的 Widget。手册记录先保留旧安装、正常启动并确认准确路径、退出再重试的步骤。处理范围是该旧 Cask 的首次升级。

## 验证

本地核对了公开 `v0.6.5` 磁盘映像的发布校验和、App 签名、版本、嵌入式扩展和旧 Cask 模板。托管 macOS 回归使用上述历史发布包和模板，检查未登记时保留旧 App 和 Homebrew 存储的 Cask 定义，旧 App 自身启动后登记，重试后新版本和安装回执可用。真实旧 App 与重试共用干净的临时 runner 账号。

## Review — Round 1

### 📋 旧 Cask 首次升级静态复评

📊 总体评分：9/10

✅ 复评结论：PASS

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

无。

#### 🟢 已满足的部分

- 正式发行包、发布校验和、带签名的 App、嵌入式 Widget 和旧 Cask 模板均已核对。未登记失败的断言同时检查已装 App 签名、版本、Homebrew 存储的旧 Cask 字节和 AgentDeck 回执。
- 旧 App 与升级操作共用干净的托管 runner 账号。正常启动由旧 App 自己登记扩展。重试按 Homebrew 安装结果、版本和回执判定。

#### 📝 总结

Reviewed state `0fa765c450f73f861a7b29bc1de72161379daa17`，三项候选 SHA-256 `bf9cf4ab922b1969691786c873222fcfb388899ed8708465b0059096255de4bb`。Claude Code Fable 5.2 原生独立评审 `ad3d97a96197a1936`、`ab5878749ab3cb9b5` 分别核对了历史正式包、旧 Cask 和同账号重试。主控复核工位、签名、模板和定向检查。

Shell 语法、内嵌 Python 编译、同会话升级夹具检查与当前 Homebrew 声明测试通过。旧 App 的登记等待和进程退出都有边界，单次 PlugInKit 查询可能延长等待。合并须由 PR 上的 `Cask real Homebrew` 验证真实安装、首次失败、旧 App 登记及普通升级重试。验证范围使用 v0.6.5 正式 Cask。

完成门禁：VERIFIED

## Review — Round 2

### 📋 旧 Cask 保存定义修复复评

📊 总体评分：7/10

✅ 复评结论：FAIL

#### 🔴 严重问题 — 必须修复

- **CASK-R2-F1（P2）。** Ruby 文件注释里的旧命令和 JSON 参数末尾的非执行命令都能满足当前断言。必须证明是实际卸载声明在调用预期的 shell 与旧脚本。
- **CASK-R2-F2（P2）。** Ruby 声明版本或 JSON 元数据版本与所选目录有冲突时仍可通过。版本声明和保存位置必须同时属于旧安装。

#### 🟡 建议改进 — 推荐

无。

#### 🟢 已满足的部分

按实际保存格式选择定义、回执回退、失败后旧定义与回执的字节比对都已覆盖。9 个定向夹具通过。旧 App 签名、Widget 登记及同账号重试断言保留。

#### 📝 总结

Reviewed state `ac4bef2a113ec883b174dfe3f136b85e2f9a4451`，两项候选 SHA-256 `d188cd49cc0a170993033f549cfaa4610af169241d2d4d4fd8bf38be405d3b1b`。Codex GPT-6.2 Sol high Standard 在独立冷上下文复核。主控核对了候选、探针输出和相应分支。PR #112 的旧提交 `c212ecbf` 在托管 runner 止于旧格式路径选择，新的候选先出现上述证明不足。托管首次升级仍须在后续最终提交验证。

完成门禁：FAILED

## Review — Round 3

### 📋 旧 Cask 卸载定义复评

📊 总体评分：9/10

✅ 复评结论：FAIL

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

- **CASK-R3-F1（P3）。** 已实现拒绝 `sudo: true`，但卸载命令回归缺少这一输入。补一条定向断言固定实际权限约束。
- **CASK-R3-F2（P3）。** `.internal.json` 必须先于同目录有效 Ruby 被选中并拒绝。补齐两份定义同存时的回归。

#### 🟢 已满足的部分

CASK-R2-F1/F2 已关闭。Ruby 定义绑定至受信的安装前渲染源码，JSON 与回执校验实际 shell、精确 argv、路径和版本。独立评审的 14 个定向夹具通过。真实回滚和重试仍需最终提交的托管验证。

#### 📝 总结

Reviewed state `ac4bef2a113ec883b174dfe3f136b85e2f9a4451`，候选 SHA-256 `ae511e305e8b8cb6aec421d04bee3e75b63a7418357ccb067d872c51bb3dc096`。Claude Opus 5.5 原生独立评审 `aa1bdce12d2e7c5aa` 在冷上下文确认两个主修复并指出两个聚焦测试缺口。主控复核运行结果、实际工位和门禁。按项目规则关闭仍在范围内的两条断言后复核。

完成门禁：NOT_VERIFIED

## Review — Round 4

### 📋 旧 Cask 夹具断言复评

📊 总体评分：10/10

✅ 复评结论：PASS

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

无。

#### 🟢 已满足的部分

- CASK-R2-F1/F2 已在上一轮确认关闭。当前卸载验证脚本与上一轮独立复评的脚本字节一致。
- CASK-R3-F1 已关闭。仅把有效卸载定义的 `sudo` 改成 `true` 时，夹具要求拒绝。移除脚本的权限检查会使这一子用例失败。
- CASK-R3-F2 已关闭。同目录同时有有效 Ruby 和 `.internal.json` 时，夹具要求选择并拒绝后者。移除拒绝检查或跳过该格式都会使此用例失败。

#### 📝 总结

Reviewed state `ac4bef2a113ec883b174dfe3f136b85e2f9a4451`，候选 SHA-256 `54507364035a1dfec3ff64e431b0841f5d6f90d1971d3b2c9b4d6cd00962dd5a`。Claude Opus 5.5 medium Standard 原生评审员 `a87fcb8076cb56ccb` 在独立冷上下文复核两个夹具断言。主控核对了候选指纹、脚本、断言及评审回执。

`python3 -B scripts/test-cask-real-brew-fixture.py -k test_saved_uninstall_script_requires_the_shell_and_exact_ordered_arguments -k test_full_api_definition_is_refused_instead_of_falling_back_to_ruby` 的两项测试通过。三个定向变异都触发了预期断言。真实 Homebrew 首次升级失败后的保留状态、旧 App 自行登记及同账号重试仍由 PR #112 的托管检查验证。

完成门禁：VERIFIED
