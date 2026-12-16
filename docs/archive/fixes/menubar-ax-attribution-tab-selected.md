---
status: historical
created: 2026-12-13
retired: 2026-12-13
---

# 缺陷：菜单栏页签条的「归因」页签在任何页签选中时都报告 AXSelected

载体 `ad-bug-menubar-ax-attribution-tab-selected`（P3），v0.10.0，Lane A。基准提交
`e3010025752fadf27a4737e8a31175682c61ecd5`（`origin/main`）。

## 现象

v0.10.0 第 13 项第二轮原生验收在隔离验收副本里读取菜单栏弹出面板的无障碍树，
凡是出现页签条的转储，第三个页签「归因」都报 `selected=1`，与当前选中哪个页签
无关：

- 启动后停在「用量」：「用量」与「归因」同时 `selected=1`。
- 切到「会话」：「会话」与「归因」同时 `selected=1`，「用量」未选中。
- 280 pt 英文失败态：「Usage」按钮的标识为选中图标 `chart.bar.fill` 并 `selected=1`；
  「Attribution」按钮的标识为未选中图标 `checkmark.shield`（选中时应为
  `checkmark.shield.fill`），却同样 `selected=1`。

界面视觉状态正确，模型状态也正确：错的只是无障碍层报告的选中状态。读屏用户会
听到两个页签同时处于选中状态。

契约依据是原型 `prototype/src/Popover.jsx` 的页签条：`role="tablist"` 下每个页签
`role="tab"`、`aria-selected={presentedTab === key}`，同一时刻恰好一个页签选中。
Swift 实现的意图与之相同（`selected ? [.isSelected, .isButton] : .isButton`），
本修复恢复这一既有行为，不决定新的可见行为。

## 根因

SwiftUI 会给名称以 `checkmark` 开头的 SF Symbol 图像默认加上 `.isSelected`
无障碍特征（裸 `checkmark` 的默认标签甚至就是 "Selected"），而 `Button` 会把
标签内子视图的特征合并到按钮元素上。「归因」页签的图标是 `checkmark.shield`
（选中时为 `checkmark.shield.fill`），所以无论 `selected` 是否为真，按钮都带着
图像传上来的 `.isSelected`。其他页签的图标（`chart.bar`、`chart.pie`、
`chevron.left.forwardslash.chevron.right`、额度的仪表图标）没有这个默认特征，
因此只有「归因」出错。之所以总是「第三个」，是因为验收数据里没有额度页签，
「归因」恰好排第三；有额度页签时它排第四，症状相同。

动态证据（在单测宿主中用 `NSHostingView` 渲染，读取 SwiftUI 实际导出的
`AccessibilityNode` 元素的 `isAccessibilitySelected`）：

| 被渲染的视图 | 读到的 AXSelected |
| --- | --- |
| `Image(systemName: "checkmark.shield")` | 1 |
| `Image(systemName: "checkmark.shield.fill")` | 1 |
| `Image(systemName: "checkmark")`（默认标签为 "Selected"） | 1 |
| `Image(systemName: "chart.pie")` | 0 |
| `.plain` 样式 `Button`，标签为 `checkmark.shield` 图像 | 1 |
| `.plain` 样式 `Button`，标签为 `chart.pie` 图像 | 0 |
| 与页签同形的按钮（`checkmark.shield` + 文字 + `.accessibilityLabel` + 仅 `.isButton`） | 1 |
| 同上，图像加 `.accessibilityHidden(true)` | 0 |
| 同上，图像加 `.accessibilityRemoveTraits(.isSelected)` | 0 |

完整面板中选中「构成」时，「构成」与「归因」两个按钮都读到 1，其余为 0，与验收
转储一致。诊断阶段怀疑的自定义 `PanelTabLayout` 与条件特征的写法都不是原因：
用最小的 `Button` 加 `checkmark.shield` 图像、不经过 `PanelTabLayout`，同样会复现。

## 修复边界

只改 `apps/macos/AgentDeckApp/MenuBarSurfaceView.swift` 的 `panelSwitcher`：给页签
图标的 `Image` 加 `.accessibilityRemoveTraits(.isSelected)`，让按钮的选中特征
只来自既有的 `selected ? [.isSelected, .isButton] : .isButton`。

- 不改视觉：该修饰器不影响布局与绘制，图标、颜色、选中背景都保持不变。
- 不改交互，也不改其他无障碍属性：按钮的标签、角色和动作不变；没有选用
  `.accessibilityHidden(true)`，因为它会连带去掉图像贡献的其他无障碍信息，
  超出本缺陷所需。
- 不改模型、文案、原型或其他视图。
- 仓库里还有几处 `checkmark…` 图标：菜单栏面板的复制状态图标与确认印章图标、
  设置页的状态图标、小组件的信任图标。经核查，它们都不在页签条的按钮里，也没有
  「恰好一个选中」的契约，不是本缺陷的同类问题，本修复不改动。刷新按钮是 AppKit
  的 `NSButton`，不经过这条 SwiftUI 路径。这些图标是否会被读屏报成选中，由载体
  Beads `ad-bug-macos-checkmark-symbol-implicit-selected`（P3）另行测量。

## 验证

新增回归 `MenuBarChromeTests.testPanelTabsReportExactlyThePresentedTabAsAccessibilitySelected`
（`apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift`）：用桩数据渲染完整的
`MenuBarSurfaceView`，在 420 pt 和 280 pt 两种宽度下，对每个可用页签（额度、用量、
构成、归因、会话）依次选中，遍历 `NSHostingView` 导出的无障碍元素，找出标签等于
各页签无障碍标签的按钮，读取 AXSelected，断言每个标签恰好对应一个按钮、选中映射
与当前页签完全一致，且恰好一个为真。

读取方式需要说明：SwiftUI 的 `AccessibilityNode` 只通过 `isAccessibilitySelected`
回答选中状态，`accessibilityAttributeValue(.selected)` 对所有节点都返回 nil
（连已选中的客户端按钮也是），也无法在 Swift 里转换为 `NSAccessibilityProtocol`。
测试因此通过键值读取该 getter。首版测试误用 `accessibilityAttributeValue`，
在修复前读到「全部为假」，没有反映真实 AX 状态；改为 getter 后才与验收转储一致。

测试经由 `scripts/test-macos-app.sh` 的 Xcode 分支运行（私有临时 HOME、同一套
构建锁和清理流程），只给 `xcodebuild test` 额外传入 `-only-testing` 与本次的
`-resultBundlePath`，并跳过设置重启的两段验收。

| 运行 | 结果 |
| --- | --- |
| 修复前，新测试 | 失败，16 处 XCTest 断言失败：除「选中归因」两种宽度外，其余 8 种组合的映射断言与恰好一个断言都失败，「归因」恒为真。 |
| 修复后，新测试 | 通过（1 test, 0 failures）。 |
| 变异 M1：注释掉修复行 | 失败，16 处 XCTest 断言失败，与修复前一致。 |
| 变异 M2：修复保持回退，断言放宽为「当前页签为真」 | 通过，说明「恰好一个、映射一致」这条严格断言才是捕获本缺陷的关键。 |
| 变异 M3：保留修复，按钮不再加 `.isSelected` | 失败，20 处 XCTest 断言失败（所有组合都没有选中项），说明测试也能发现「无一选中」。 |

各变异均以 XCTest 的失败行判定，没有出现编译失败；变异代码已全部移除。

定向回归：`MenuBarChromeTests`、`MenuBarPanelTests`、`MenuBarViewModelTests`、
`SessionScopeControllerTests`。结果见下方「定向回归结果」。

未做：没有在隔离验收副本里重新读取真实菜单栏的 AX 树，也没有运行完整的
`scripts/test-macos-app.sh` 或 CI。单测宿主读到的选中状态与验收转储同形，
但真实弹出面板的复验需要由验收另行完成。

### 定向回归结果

一次运行，含修复与新测试：

| 测试类 | 结果 |
| --- | --- |
| `MenuBarChromeTests` | 85 项，1 项失败（见下），含新测试在内其余通过 |
| `MenuBarPanelTests` | 52 项，0 失败，1 项跳过 |
| `MenuBarViewModelTests` | 74 项，0 失败 |
| `SessionScopeControllerTests` | 20 项，0 失败 |

唯一失败的是 `testQuotaIdentityCardsRenderAtNativeWidthsInBothLanguagesAndThemes`：
在 `long-and-discarded`、简体中文、420 pt、浅色组合下，Vision OCR 把 Codex 卡片
标题读成小写的 `codex（www…`，因此 `contains("Codex")` 断言失败。该测试只渲染
独立的 `QuotaPanelView`，不包含页签条。在本机单独重跑同样失败；把
`MenuBarSurfaceView.swift` 换回基准提交的内容、只保留新测试后，单独运行仍以
同一断言、同一组合失败。这是基准上既有的本机失败，与本修复无关，本修复不改动；
载体为 Beads `ad-bug-quota-identity-card-ocr-zh-420-light`（P3）。

## Review — Round 1 — 2026-12-13

- Verdict: FAIL
- Score: 9 / 10
- Completion gate: NOT_VERIFIED（评审只做独立复验；证据门禁由主控按精确内容状态查询与记录）
- Reviewer: 独立冷会话评审（与作者不同模型）；只读评审，未改作者工作树
- Reviewed state: HEAD `e3010025752fadf27a4737e8a31175682c61ecd5` + 未提交改动，范围内 blob 哈希：
  `MenuBarSurfaceView.swift` `ae84c88d3851cc40ca0a12df5a9f4bca5c1a594e`、
  `MenuBarChromeTests.swift` `401a2a366314e782e494ce30991f165191993299`、
  修复记录草稿 `5cf3b3485251ab9f3ef11f77e7ad3deaa291c04e`（三文件拼接 sha256 前 16 位 `6481f3b2647a1248`）
- Scope: 菜单栏页签条图标的 `.accessibilityRemoveTraits(.isSelected)`、新增回归测试、修复记录草稿
- Method: 把基准提交导出到私有目录，覆盖三份改动文件；用仓库 `scripts/test-macos-app.sh` 的隔离流程（私有临时 HOME、构建锁）仅追加 `-only-testing` 并跳过设置重启两段，在私有副本里编译并运行；另写最小 `NSHostingView` 探针与变异。未启动 App、未用 osascript、未截屏、未读写真实状态。

### 结论

修复与测试正确，我独立复现了根因、修复前后差异和变异击杀；唯一未闭合的是修复记录的载体缺口（A1-F1，P3）。按「有未修发现不给 PASS」判 FAIL，修复范围仅限记录文字，代码与测试无需再动。

### 逐项结论

1. **根因独立验证：成立，且不是读取方式造成的假象。** 探针在 `NSHostingView` 中渲染同形 `Button`（`.plain`、图像加文字、`.accessibilityLabel`、仅 `.isButton`），读取 SwiftUI 导出的 `AccessibilityNode`：

   | 探针视图 | `isAccessibilitySelected` | `accessibilityAttributeValue(AXSelected)` |
   | --- | --- | --- |
   | 按钮，图像 `checkmark.shield` | 1 | nil |
   | 同上，图像加 `.accessibilityRemoveTraits(.isSelected)` | 0 | nil |
   | 按钮，图像 `chart.pie` | 0 | nil |
   | 按钮，图像 `chart.pie` 加 `.accessibilityRemoveTraits(.isSelected)`，按钮自身加 `[.isSelected, .isButton]` | 1 | nil |
   | 同 checkmark 形按钮，图像 `.accessibilityHidden(true)` | 0 | nil |
   | 独立 `Image("checkmark")` | 1（角色 AXImage） | nil |

   即：`checkmark…` 符号图像默认带选中特征并被 `Button` 合并；去掉图像上的特征后，按钮自己的 `selected` 特征仍然生效（第 4 行）；`AccessibilityNode` 只经 `isAccessibilitySelected` 回答选中，`accessibilityAttributeValue` 对所有节点恒为 nil，所以测试必须用键值读取 getter，作者的说明准确。未单独验证的只有记录里「裸 `checkmark` 默认标签为 Selected」这句和 `.fill` 变体行（探针里我给图像设了标签；`.fill` 与非 `.fill` 同属 `checkmark` 前缀，结论不受影响）。
2. **修复最小且正确：是。** 只在页签图标 `Image` 上加一个只改无障碍特征的修饰器，不影响布局、绘制、手势和按钮标签；按钮角色与名称仍来自按钮层的 `.accessibilityLabel`、`.isButton`；选中状态现在只由 `selected ? [.isSelected, .isButton] : .isButton` 决定（探针第 4 行与完整面板测试都证明选中页签仍为真）。不用 `.accessibilityHidden(true)` 合理：它是移除整个图像节点，作用面比所需大，而本缺陷只需去掉一个特征。刷新按钮是 AppKit `NSButton`，不受该 SwiftUI 默认特征影响。
3. **测试保护力：足够。** 新测试渲染完整 `MenuBarSurfaceView`，420/280 pt 两种宽度 × 五个页签（额度「数据不可用」标记态、用量、构成、归因、会话）逐个选中，读取 AX 按钮选中映射，同时断言每个页签标签恰好对应一个按钮、映射与当前页签一致、恰好一个为真。我做的运行与变异（均以 XCTest 失败行判定，无编译失败）：

   | 运行 | 结果 |
   | --- | --- |
   | 基准源码 + 新测试（修复前） | 失败，16 处断言（8 个组合 × 映射/恰好一个；选中「归因」的 2 个组合本来就对，不失败），与作者一致 |
   | 修复后，新测试 | 通过 |
   | 变异 A：保留修复，按钮不再加 `.isSelected` | 失败，20 处（10 个组合全部无选中项） |
   | 变异 D：保留修复，仅 280 pt 不加选中特征 | 失败，10 处，且全部在 `width 280`、420 pt 不失败，证明两种宽度都被覆盖 |
   | 变异 E：回退修复 + 把断言削弱为「当前页签为真」 | 通过（未击杀），说明「映射一致且恰好一个」才是捕获本缺陷的断言；现测试用的正是这条严格断言 |

   修复后 `MenuBarChromeTests` 整类 85 项，1 项失败（见第 5 条），其余通过。
4. **修复记录草稿：结构与内容准确，有一处载体缺口。** 符合 Fix records 骨架（frontmatter、现象、根因、修复边界、验证、待补 `## Review — Round N`）；无本机绝对路径，不引用临时产物；`scripts/check-review-records.py` 对草稿通过。草稿中的数字我逐一核对：16 处、变异 20 处、变异后放宽断言通过、`MenuBarChromeTests` 85 项 1 失败、OCR 误读 `codex（www…`，均与我的运行一致。缺口见 A1-F1。草稿里的 `MenuBarPanelTests` 52 项、`MenuBarViewModelTests` 74 项、`SessionScopeControllerTests` 20 项我未重跑（任务只要求新测试与 `MenuBarChromeTests`），按作者数据引用。
5. **基准失败核对：** `testQuotaIdentityCardsRenderAtNativeWidthsInBothLanguagesAndThemes` 在基准源码（仅 `MenuBarChromeTests.swift` 为新版）上同样失败，断言行与组合相同（`long-and-discarded`、简体中文、420 pt、浅色，OCR 把标题读成小写 `codex…`）。该测试只渲染独立的额度面板，与本修复无关，不算本修复缺陷。
6. **仅基于真实可能出现的情况：** 页签数量随额度读数增减，测试用 `model.panelTabs` 动态取标签并断言至少 4 个、包含归因，不依赖固定顺序；`AXEnhancedUserInterface` 的开关用 `defer` 还原、环境变量宽度也还原，未发现测试残留全局状态。没有为伪造数据成立的情形立项。

### 发现

- **A1-F1 · P3 · 修复记录 · `## 验证` 末段与 `## 修复边界` 末条**
  - 现象：记录把两处范围外内容写成「本修复不处理」「如需处理，另立载体」，没有任何 Beads 载体编号：(a) 基准即失败的 `testQuotaIdentityCardsRenderAtNativeWidthsInBothLanguagesAndThemes`；(b) 其他 `checkmark…` 图标是否会被读成选中，记录写明「没有排查也没有修改」。
  - 风险：按 Review Records 的规则，范围外问题 PASS 需要具体载体（Beads issue ID），「如需处理，另立」不是去向；修复记录归档后无人会再读到它。已有载体的 (a) 只是没把编号写进记录。
  - 复现/证据：(b) 我顺带核查了现有代码，只用于给记录补事实：`StableRefreshNSButton` 是 `NSButton`，不走该 SwiftUI 路径；其余 `checkmark…` 使用点是 `MenuBarPanelViews` 的复制状态图标与确认印章图标、设置页状态图标、小组件信任图标，都不是页签条里的按钮，且没有「恰好一个选中」的契约，不构成本缺陷的同类实例。
  - 建议：在记录里写出 (a) 的 Beads ID；(b) 把「没有排查」改成上述已核查的结论，必要时再写明为什么不另立载体；记录补完后由复评确认即可，无需再动代码与测试。

### 复评要点

下一轮只需核对 A1-F1 的记录文字（载体编号与 (b) 的结论），并确认代码与测试内容状态未变（上述三个 blob 哈希）。其余各项我已关闭，无遗留。

## Review — Round 2 — 2026-12-13

- Verdict: PASS
- Score: 10 / 10
- Completion gate: VERIFIED（主控按精确内容状态记录并复查：工作单元 `fix:menubar-ax-attribution-tab-selected`，内容状态为 `e3010025..97e0dde7` 的范围差异摘要 `7a55b4a2cc3785df91106aa8f345bd1d50a08b7357830294bae38f6349c907fe`，三项必需条件均 pass）
- Reviewer: 独立冷会话复评（只读；未改作者工作树，未做 Git 写，未启动 GUI 或 xcodebuild，未读写真实状态）
- Reviewed state: HEAD `e3010025752fadf27a4737e8a31175682c61ecd5` + 未提交改动，范围内 blob 哈希：
  `MenuBarSurfaceView.swift` `ae84c88d3851cc40ca0a12df5a9f4bca5c1a594e`、
  `MenuBarChromeTests.swift` `401a2a366314e782e494ce30991f165191993299`、
  修复记录 `1ad304a6be90814ed1784a9299cf7b81c41c073c`
- Scope: 复核 A1-F1 的关闭、代码与测试内容状态是否未变、修复记录通读与结构检查

### 结论

A1-F1 关闭。代码与测试 blob 与第 1 轮评审对象逐字节相同，本轮只有修复记录变化，且变化只落在 A1-F1 指出的两处。没有新发现，没有遗留的未修项，给 PASS。

### blob 核对

`git hash-object` 实测：

| 文件 | 实测 blob | 第 1 轮 | 结论 |
| --- | --- | --- | --- |
| `apps/macos/AgentDeckApp/MenuBarSurfaceView.swift` | `ae84c88d3851cc40ca0a12df5a9f4bca5c1a594e` | 同 | 未变 |
| `apps/macos/AgentDeckAppTests/MenuBarChromeTests.swift` | `401a2a366314e782e494ce30991f165191993299` | 同 | 未变 |
| `docs/fixes/menubar-ax-attribution-tab-selected.md` | `1ad304a6be90814ed1784a9299cf7b81c41c073c` | `5cf3b348…` | 已变，与作者自报一致 |

HEAD 仍是 `e3010025`；`git diff --stat` 对源码仍是两个文件、共 +70；工作树状态仅有这两处修改与新增的修复记录。第 1 步没有发现代码变化，所以按要求不重跑 Swift 测试，第 1 轮的复现、变异击杀与结论继续成立。

### A1-F1 关闭判定

A1-F1 的要求是：两处范围外内容都有 Beads 载体编号，表述准确，不留「另立载体」一类无载体说法。

1. **额度身份卡片失败测试（修复记录第 125–131 行）：关闭。**
   - 写明载体 `ad-bug-quota-identity-card-ocr-zh-420-light`。用 Beads 读命令（`claude-code` 身份，只读）实测该 issue 存在：状态 open，P3，类型 bug，标题为额度身份卡片渲染测试在中文 420 浅色组合下 OCR 读错标题。
   - 记录里的事实与载体、第 1 轮核查一致：基准上同样失败，同一断言与同一组合（`long-and-discarded`、简体中文、420 pt、浅色），OCR 把标题读成小写 `codex（www…`，该测试只渲染独立的 `QuotaPanelView`、不含页签条。
2. **其他 `checkmark…` 图标（第 72–76 行）：关闭。**
   - 写明载体 `ad-bug-macos-checkmark-symbol-implicit-selected`（P3）。实测存在：状态 open，P3，类型 bug，描述写明要逐处用 `NSHostingView` 读 `isAccessibilitySelected` 测量。
   - 原来的「没有排查、如需处理另立载体」已改成第 1 轮的核查结论：这些图标都不在页签条按钮里，没有「恰好一个选中」的契约，不是本缺陷的同类问题，本修复不改动；刷新按钮是 AppKit `NSButton`，不经过 SwiftUI 的这条路径。这与第 1 轮的结论一致，也与我对源码的复核一致（`StableRefreshNSButton` 是 `NSButton`；其余 `checkmark…` 使用点都不在 `panelSwitcher` 内）。
   - 「它们是否会被读屏报成选中」没有被说成已排除，而是交给载体测量，措辞没有越过证据。
3. **无载体措辞：** 对修复记录全文做 `另立|不处理|如需处理|没有排查|待定|TODO` 检索，零命中。
4. 记录里还有一处「真实弹出面板的复验需要由验收另行完成」（第 110–112 行）。它属于验收流程里的未执行验证步骤，并且被明确写成「未做」，不是需要立项的缺陷或范围外问题，所以不算 A1-F1 的同类遗留。母 issue `ad-bug-menubar-ax-attribution-tab-selected` 仍是 open，实测与此一致。

### 修复记录通读

- 结构：frontmatter（`status: active`、`created: 2026-12-13`）、`# 缺陷`、`## 现象`、`## 根因`、`## 修复边界`、`## 验证`（含 `### 定向回归结果`）。与 Fix records 的载体示例一致，并支持复现、定位原因、划定边界、提供修复前失败的回归（16 处失败，修复后通过，三个变异）。`## Review — Round N` 小节尚未写入，是预期状态。
- 载体与基准：载体 `ad-bug-menubar-ax-attribution-tab-selected`（P3）实测存在；基准提交写的是完整 40 位哈希，与 HEAD 一致。
- 引用卫生：对本机绝对路径、临时目录、家目录路径、`xcresult` 检索，唯一命中是第 95 行的命令行参数名 `-resultBundlePath`，不是路径或产物引用，没有问题。其余路径都是仓库内相对路径。
- 内容准确性：现象、根因、动态证据表与第 1 轮探针结果一致；数字（16 处、变异 20 处、`MenuBarChromeTests` 85 项 1 失败、OCR 误读）与第 1 轮实测一致。`MenuBarPanelTests`、`MenuBarViewModelTests`、`SessionScopeControllerTests` 三个类的数字沿用作者数据，两轮评审都没有重跑，属于作者自报，没有反证。
- 观察（非发现）：第 72–76 行列举「还有几处 `checkmark…` 图标」时没有列出 `MenuBarSurfaceView.swift` 里健康检查视图的两处 `checkmark.circle`（其中一处是「通过项」折叠按钮的图标）。这两处同样不在页签条、同样没有「恰好一个选中」的契约，所以记录里的断言仍然成立；载体的描述里已经列出它们，枚举也没有声称穷尽。因此不构成错误，也不阻塞 PASS；这两处恰是载体最值得先测的实例，之后修载体时顺带覆盖即可。

### 脚本检查

- `python3 scripts/check-docs.py`：只有一条报告，`docs/fixes/menubar-ax-attribution-tab-selected.md: round section 1: review state is incomplete or unparseable`。原因是记录里还没有任何 `## Review — Round N` 小节，整篇被当作一个未声明结论与门禁的轮次，属于预期的「缺评审轮次」项，补写后消失。
- `python3 scripts/check-review-records.py <记录>`：同一条且仅这一条，结论相同。
- 没有其他告警，没有越界检查项。

### 新发现

无（P1 0 / P2 0 / P3 0）。上文的「观察」不是发现，不需要修。

### 可直接放入修复记录的 `## Review — Round 2` 英文摘要

```
Round 2 re-review of the Round 1 finding A1-F1 (P3): the fix record named no carrier for two out-of-scope items.

- A1-F1 is closed. The record now names Beads `ad-bug-quota-identity-card-ocr-zh-420-light` (P3, open) for the baseline-failing quota identity card test, and `ad-bug-macos-checkmark-symbol-implicit-selected` (P3, open) for measuring whether the other `checkmark…` symbols make their button report as selected. Both identifiers resolve to live Beads issues. The wording matches the Round 1 check: those icons are not inside the tab strip buttons, there is no "exactly one selected" contract for them, the refresh button is an AppKit `NSButton` and bypasses this SwiftUI path, so they are not the same defect and are left unchanged. No wording without a carrier ("file a carrier if needed", "not handled") remains.
- Content state: `MenuBarSurfaceView.swift` (`ae84c88d3851cc40ca0a12df5a9f4bca5c1a594e`) and `MenuBarChromeTests.swift` (`401a2a366314e782e494ce30991f165191993299`) are byte-identical to the Round 1 reviewed objects, so the Round 1 root-cause reproduction, the before/after test results and the mutation kills still hold and were not re-run. Only the fix record changed (`5cf3b348…` -> `1ad304a6be90814ed1784a9299cf7b81c41c073c`), and only at the two places named by A1-F1.
- The record was read in full against the Fix records layout and Review Records rules: it holds the observation, verified cause, repair boundary and verification; it contains no local absolute paths and no temporary-artifact references. `scripts/check-docs.py` and `scripts/check-review-records.py` report only the expected missing-review-round item.
- Observation, not a finding: the list of other `checkmark…` icons does not name the two `checkmark.circle` icons in the health detail view of `MenuBarSurfaceView.swift`. Both are outside the tab strip, so the record's claim still holds, and the carrier already lists them.
- New findings: none.

Verdict: PASS, 10/10.
```

## Review — Round 3 — 2026-12-13

- Verdict: PASS
- Score: 9.5 / 10
- Completion gate: VERIFIED（主控按精确内容状态记录并复查：工作单元 `fix:menubar-ax-attribution-tab-selected`，内容状态为 `503287ae` 上测试加固的差异摘要 `5f95f68986bec343bf08e8da4ac218784a8f20195ffd38c448ed314d43f59c6d`，三项必需条件均 pass）
- Reviewer: 独立冷会话复评，Claude Opus；作者为 Claude Sonnet（只读；未改作者工作树，未做 Git 写）
- Reviewed state: HEAD `503287ae51496b3802fd4e4d389389c5958a090e` + 未提交改动 `MenuBarChromeTests.swift` blob `22a09698772f0defc2c371c60d427ea043f18328`（+14/−2）
- Scope: PR 自动评审的非阻塞建议：读取页签 `AXSelected` 前先确认节点响应 getter

### 结论

`panelTabAccessibilitySelection` 现在先检查节点是否响应 `isAccessibilitySelected`，再用 KVC 读取；缺少 getter 或返回值不是 `NSNumber` 时都 `XCTFail`，不再用 `?? false` 静默当成未选中。选择子与 SDK 声明 `getter = isAccessibilitySelected` 一致，守卫成立时 KVC 必然命中 `is<Key>`，不会再抛出未定义键异常。产品代码未变。

### 复跑

冷评审在 `git archive` 导出的私有副本上，用只加了 `-only-testing` 的隔离脚本复跑：

| 运行 | 改动 | 结果 |
| --- | --- | --- |
| 基线 | 被评审版本 | 定向用例通过 |
| M1 | 选择子改错 | 80 条定向 XCTest 失败，没有崩溃或未定义键异常 |
| M2 | M1 基础上删掉两条 `XCTFail` | 仍有 30 条失败，来自“每个页签都是按钮”、字典相等、“恰好一个选中”三条断言 |

整类 `MenuBarChromeTests` 回归（85 项、1 项已知基准失败，载体 `ad-bug-quota-identity-card-ocr-zh-420-light`）和回退产品修复的变异（16 处失败）依据作者自报。没有 LaunchServices 登记残留。

### 新发现

无（P1 0 / P2 0 / P3 0）。观察：返回值不是 `NSNumber` 的分支在当前 SDK 下走不到，留作防御。
