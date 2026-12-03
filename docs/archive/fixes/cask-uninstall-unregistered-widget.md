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
