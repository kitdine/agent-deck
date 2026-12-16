---
status: historical
retired: 2026-12-12
created: 2026-12-12
---

# 缺陷：Debug 验收副本共用偏好域，隔离失败时回落到标准偏好

Beads `ad-bug-debug-acceptance-preferences`，v0.10.0，Lane A。仅修复 Debug 验收路径的既有偏好隔离要求。

## 现象

验收脚本为每份 App 指定独立标识和临时 HOME。先前的启动逻辑仍会让不同副本使用同一偏好域，可能读到其他副本保存的菜单栏或自动更新选项。验收副本缺少 HOME 时也可能按普通 App 初始化。未访问用户实际偏好，未据此推断用户遇到过此问题。

## 根因

`apps/macos/AgentDeckApp/AgentDeckApp.swift` 为隔离运行固定打开 `com.kitdine.agentdeck.acceptance`，创建失败后使用 `.standard`。设置同名空易失域不能隔离已保存的值。使用本次新建的随机域验证，设置空易失域后另一个进程仍能读到已保存的值。

## 修复边界

仅在 Debug 且未启用性能驱动的验收路径中，校验 App 标识、测试 HOME 的原始路径及物理目录。允许系统的 `/tmp` 别名和末尾斜杠，拒绝链接重定向。避免用标准化后的路径代替启动参数验证。

偏好域使用 `com.kitdine.agentdeck.acceptance-prefs.` 加上 App 标识、换行符和 HOME 物理路径的 UTF-8 内容的 SHA-256 十六进制摘要。同一副本重启须使用同一标识与 HOME。标识或 HOME 不同即分域。验收身份无有效 HOME、路径不符或无法创建独立域时，在构建业务对象前停止。保持普通 Debug、常规 XCTest、Perf 和 Release 原有选择逻辑。跨界面测量脚本的 P06 走 Perf，不改其偏好。

验收结束后仅可清理通过本次唯一标识与物理路径确认归属的测试域。现有验收脚本的 `--cleanup` 不清理该域。不得清除或恢复先前的共享域、标准域或其他副本的偏好。

## 验证

基线 `e7cff5ae391bffa80d48bf7cf1ec3429f738d016`，两文件代码树 `c9466df8cb755728d02d0a3ad25698d0e652a20e`。相对基线的 `git diff --binary --no-ext-diff --abbrev=8` SHA-256 为 `d26175938f85d2bc4841ab08e7eccc81bd52239230287dca94fc49c7f0a08274`。

使用偏好存储替身观察旧启动选择，7 项中 6 项失败。初版修复对含上级目录和链接的路径仍错误接受，新增回归修订前失败。最终选择探针 22 项通过。无宿主 `xctest -XCTest` 定向运行 `DesktopPreferencesTests` 中的以下四项，均通过。

- `testDebugAcceptancePreferencesFollowTheCopyAcrossRelaunches`
- `testDebugAcceptanceFailsClosedBeforeOpeningPreferences`
- `testDebugXCTestHostDisablesAutomaticRefreshAndRejectsUnsafeAcceptanceHome`
- `testResolveDebugHomeNeverFallsBackToRealStateUnderAHostedXCTest`

独立进程写入、重启、交换 HOME 共 6 项通过，四个新建随机域清理完成。使用 `swiftc -swift-version 6 -parse-as-library -D DEBUG -enable-testing` 无宿主编译通过。`MenuBarViewModel.swift:1764` 有既有警告。最后一次改动限于 Debug 非 Perf 路径及其测试，复用此前 Perf 与 Release 无宿主编译。使用 `xcrun swift-format lint` 核对新增行，另验证 `git diff --check` 和 `make check-whitespace`。未启动签名验收 App 或操作真实桌面。第 13 项另核实际副本、签名及交互条件。

## Review — Round 1

### 📋 Debug 验收副本的偏好隔离

📊 综合评分 10/10

✅ 评审通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。

### 🟢 已核实的行为

验收脚本创建的独有标识与物理测试目录共同确定偏好域。在同一标识下换目录，或保留目录更换标识，都会使用另一域。同一副本在相同目录下重启可以读到自己的值。缺少验收根、目录被链接重定向、身份不符或独立域创建失败时，启动流程在构建业务对象前停止。

`AgentDeckApplicationDelegate` 将同一份 `DesktopPreferences` 传给配额、菜单栏和设置控制器。普通 Debug、常规测试宿主及发布版本沿用原选择方式。P06 通过独立性能驱动启动，原脚本的固定域不受本次修订影响。

### 📝 证据与边界

2026-12-12，独立 Codex 6.3 Astra max 冷评核对上述两文件代码树与含修复记录的待评树 `7677d5dcb2b7e0495833fc353449de04f8c71327`。方法为静态核对实际启动参数、条件编译、实例传递、脚本使用者和回归断言，复用上节红绿对照、独立进程及无宿主编译结果。主控核对前后差异及代码树，CEv1 四项通过。

本次仅验证应用自身的偏好域。未验证系统权限、登录项或其他系统偏好，也未启动签名 App。第 13 项的隔离预检与实际交互独立记录。

### 任务检查点

修复范围为两份 Swift 文件及本记录，和第 13 项验收分开交付。验收重启应复用原副本和临时根，退出后只清理明确属于本次验收的域。
