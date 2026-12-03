---
status: historical
retired: 2026-12-02
created: 2026-12-02
---

# 缺陷：重置次数详情浮层无法显示

Beads `ad-bug-reset-flyout-zero-height`。v0.9.0，Lane A。
工作区 `agent-deck.fix.reset-flyout-zero-height`，分支 `fix/reset-flyout-zero-height`。

## 现象

在菜单栏额度卡片上悬停或点击重置次数行，详情子窗口可能高度为零。指针先悬停再点击触发行时，鼠标按下也可能关闭刚打开的详情。

## 根因

`CreditsFlyoutController` 先清空 `NSHostingView.sizingOptions`，再查询 `fittingSize`。基线隔离 AppKit 测试中，子窗和内容高度都是 0 pt。事件监视器把父窗中属于触发锚点的鼠标按下误归入外部点击。

## 修复边界

在移除自动尺寸选项前获取实际内容尺寸。父窗收到落在当前锚点内的左键按下时，将事件留给 SwiftUI 行，保留同一个详情子窗。详情窗口、走廊、父窗其它区域、其它窗口及 Escape 的行为由原契约和定向用例核对。

## 验证

基线 `73e6f01dd1747cac714884ef89af1e7a70349282`，两文件候选 diff SHA-256 `35696dea4c2dc457b8f83eea37ef80cf243e73bee4860be4c37dc9365c113ae0`。修复前两条新 XCTest 均失败，`xcodebuild test-without-building` 退出 65。高度期望由实际 SwiftUI 内容测得约 267 pt，基线值为 0 pt。原浮层在触发行鼠标按下时关闭。

候选隔离 helper 构建与 `xcodebuild build-for-testing` 通过。候选 `xcodebuild test-without-building` 的 9 项定向原生测试均通过，退出 0。覆盖实际子窗与 hosted view 尺寸、指针移入走廊和详情、触发行点击保留同窗、父窗 key 状态、外部点击及 Escape。Tab 和 Option-Tab 在上一轮独立夹具中未建立该行焦点。两种候选均使用隔离 App 和测试数据，结果按具体窗口和交互记录。

## Review — Round 1

### 📋 重置详情浮层原生评审

📊 总体评分：9/10

✅ 评审结论：PASS

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

无。点击触发行保留同个详情子窗符合 Beads 所记的修复范围。原型的通用外部按下处理在已聚焦后再次点击时行为不同，本次按触发行保留子窗的约定核对。

#### 🟢 已满足的部分

独立评审核对真实 AppKit 的子窗口和视图尺寸、窗口层级、锚点失效和位置选择。鼠标左键在当前锚点与父窗均匹配时交给原有 SwiftUI 处理，详情内和外部事件依原约定分流。基线 2 项新 XCTest 均失败，现候选原生定向 9 项均通过。

#### 📝 总结

Claude Code Opus 5.5 high 冷上下文评审，基线 `73e6f01dd1747cac714884ef89af1e7a70349282`，两文件 diff SHA-256 `35696dea4c2dc457b8f83eea37ef80cf243e73bee4860be4c37dc9365c113ae0`。主控核对两文件的 Git blob，工作区复制进隔离源目录后，两条 `cmp` 在同一命令中通过，随后构建和定向执行成功。Escape 和父窗 key 状态有原生实测。左侧放置经源码核对，完整 Tab 聚焦路径仍无本轮实测。

完成门禁：VERIFIED

## Review — Round 2

### 📋 浮层点击测试夹具独立复评

📊 总体评分：9/10

✅ 复评结论：PASS

#### 🔴 严重问题 — 必须修复

无。

#### 🟡 建议改进 — 推荐

RF-R2-F1 已关闭。夹具在按最终布局手工开窗前清掉初期获焦可能打开的旧详情子窗，并立即断言控制器已无旧窗。开窗仍使用已测量的当前锚点。

#### 🟢 已满足的部分

GitHub macOS 原生运行在焦点后保留同一子窗的断言失败。隔离 AppKit 对照复现旧锚点和等待期导致的关闭再打开，清理旧窗的两个修补对照均通过。鼠标按下、获焦后同窗、父窗 key、详情内与窗外点击、其他窗口和 Escape 的原断言保留。

#### 📝 总结

独立 Claude Code Opus 5.5 high 只读复评的候选为 `2bd981fe322043576f9d45c1d5a0e1b22335b258` 加 diff SHA-256 `646fd2541b9806e22eaf2f7c7e581a75b74c04877bd25caa57197d1e166d7b51`。主控核对局部 RF-R2-F1 断言闭合后，最终测试候选 diff SHA-256 为 `2492125ec61a3713655c0a741bc566c96d61d13d635f485e551b5e773f032d1d`、blob 为 `0b67fc74678c39b6ad3463e4fb7ba1691de4bc7f`，Swift 语法与差异检查通过。现有 AppKit 对照支持本地夹具修复，CI 的实际关闭路径仍由最新 ARM64 CI 核验。先前失败保留在其对应提交的证据中。

完成门禁：VERIFIED
