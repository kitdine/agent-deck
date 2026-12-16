---
status: historical
retired: 2026-12-16
topic: antigravity-torn-proof
subject: menubar-notice
---

# 菜单栏本轮用量提示评审

## Round 1 — 2026-12-12

### 📋 计数、失败状态和辅助功能播报

📊 综合评分 10/10

✅ 初评通过

Verdict: PASS

Completion gate: VERIFIED

### 🔴 必须修复

无。

### 🟡 建议改进

无。第 13 项仍须核验实际 VoiceOver 朗读、键盘焦点恢复、动态字号和 280、420 两种宽度下的明暗布局。

### 🟢 已核实的行为

- `MenuBarViewModel` 直接读取本轮协调器观察。切换筛选、收起重开不改变计数。会话单独失败时，本轮新快照沿用自己的日期，仅有旧快照时保留旧日期，无快照时保留首次失败和重试。计数不改变刷新结果。
- `MenuBarSurfaceView` 在滚动区域外、客户端切换前放置提示。失败与重试仍在前，装饰图标对辅助功能隐藏。播报按已完成的刷新代去重，包含原状态、范围、数量和适用的来源限定，不拼接重试标题。
- `DesktopCopy` 按显示语言分组并保留完整数字，覆盖英文单复数、中文及 Int64 上界。独立测试剪贴板用后释放，产品复制仍默认使用系统剪贴板。

### 📝 证据与边界

基线 `307f3160a6dcc4109715ebfcd35026cb60a576ee`，送审树 `8ea848f3bbdc1c77a6848d58fa8015f1e8776611`。五份 Swift 文件的 `git diff --binary --no-ext-diff` SHA-256 为 `7677848ec44129214cd2db25c683df47d0f2ad88d9b76a44140f19bfbad59579`。主控核对工作区与送审树一致，CEv1 四项均通过，无缺项、失效证据或待定影响。

OpenCode Astra 6.3 xhigh 在 `2885d3f3` 上生成候选树 `a395c67ac092e83a8e05366476d3589f1912b9a4`。首次编译缺少 SPI 导入，补齐后按任务 12 的隔离条件和双锁执行 Debug 宿主测试。使用 `xcodebuild` 关闭签名，限定 `AgentDeckAppTests/MenuBarViewModelTests` 和 `AgentDeckAppTests/DesktopCopyTests`。主控核对日志，分别通过 76 和 14 项，合计 90 项，43.341 秒，无失败或跳过。

独立 Codex 6.3 Astra xhigh 冷评对照任务 12、菜单栏 UX、共享原型和实现。核对五文件与作者测试增量逐字节相同，基线增加的第 6 项没有改变该 Swift 路径。`git diff --check` 通过。复用宿主结果，未重复启动 App。受控事件与静态布局核对不覆盖第 13 项实机验收。
