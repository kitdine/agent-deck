---
status: historical
topic: antigravity-support
subject: agy-widgets
retired: 2026-12-09
---

# 评审记录：antigravity-support / agy-widgets

## Round 1 — 2026-12-03

### 独立评审结果

✅ 结论: FAIL

- 证据门禁：FAILED

起止均在 `feature/antigravity-support`，基线 HEAD `f8eb9bd00d7b57c8e6cd246a18ce65ec45cd47ef`，树 `a848c55ece083dff6e7a87243ff67df39980a92e`，暂存区为空，15 路径 SHA-256 `cbb0812477134626e37dea86f8493f28e8aa20c8b8d22d1844f76c2d9d8584fc`。独立执行使用 Claude Code Opus 5.5，派发 `max`、Fast 关闭，与 Codex 开发工位分离。运行时附带历史索引，判断依据为当前代码、批准的契约和可查执行。

#### 阻断发现

- **T8-R1-F1 · P2 · 额度原因文案失去回归保护。** 签名 HEAD 的失效测试用逐原因预期检查页脚文字。候选保留了失效枚举、窗口、登录和观测时间断言，但删除了文字检查。路由不可用的文字测试只覆盖旧的四个无窗原因，无法区分当前路由不适用、非订阅登录和签出。将实际状态替换为通用文字或错误的失效短句，可以避开现有断言。此判断来自测试源码对照，未运行针对这些文字的变异。[时间线测试](../../../../../apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift) · [原因映射](../../../../../apps/macos/AgentDeckWidget/WidgetDomain.swift) · [文案契约](../ux/widget.md#5-文案)
- 修复范围为恢复原夹具的逐原因保护，以审定中英文断言覆盖失效、Small 和 Medium 页脚及路由不可用。保留原窗口、剩余账号、失效和恢复断言，产品源码按评审范围保持。

#### 操作者跟进与非阻断观察

- **T8-R1-F2 · P3 · G3 确认。** Small 有窗同时带局部与过期脚注时，中文实际脚注可能比占位多一行。隔离画布未重现裁切，需用实际 WidgetKit 内容边距核对第一窗、归属和重置行。同一 G3 记录核对长路由状态是否截断及 Codex/Claude 的 Trust/Rhythm 标题显示。[WidgetKit G3](../tasks.md#操作者门禁)
- 单端测试的标题仍暗示双槽原因优先规则，12 行夹具的部分诊断文字仍写八行，Antigravity 的读序测试只核对部分元素存在。原布局包含性用例仍有效。评审将这些列为维护观察，R1 修复仅处理逐原因文字覆盖。

#### 定向证据

独立原生检查通过 2 项，覆盖 Large 双槽平衡和逐时间点撤下可见登录。复用开发验证的 100 项 Widget XCTest 和 6 项 App Group 测试作为原候选历史，记录支持范围分别为原生呈现和发布行为。独立运行的差异、隐私和 Widget sandbox 检查退出 0。G3/G4 和任务 9 全量集成仍为对应各自的验收项。

#### 修复候选

T8-R1-F1 修复仅改变 `WidgetTimelineTests.swift`。基线同前，15 路径 SHA-256 为 `263b94033c09edcd062c3b78a2048db2a28029d5e88109c959b05220f11c891f`，其余 14 路径逐字节一致，暂存区为空。按现有 UX 增加五种失效状态及 Small、Medium 页脚的中英文逐字断言，另用四种 Antigravity 不可用路线验证实际槽状态及对应文案。保留配置槽、健康另一端、窗口和登录抑制、恢复等既有保护。

Xcode 26.4 在合成 HOME、App Group 与隔离 DerivedData 中编译并运行两个指定时间线用例，2 项通过、0 失败、0 跳过。差异检查退出 0。错误映射能否被拒绝的判断来自断言对照。本轮待独立复评确定 T8-R1-F1 闭合；T8-R1-F2 继续由 G3 实机确认。

## Round 2 — 2026-12-03

### 独立复评结果

✅ 结论: PASS

- **Completion gate**: `VERIFIED`

复评前后均在 `feature/antigravity-support` 的 `f8eb9bd00d7b57c8e6cd246a18ce65ec45cd47ef`，基线树为 `a848c55ece083dff6e7a87243ff67df39980a92e`，暂存区为空。15 个产品路径的 SHA-256 为 `263b94033c09edcd062c3b78a2048db2a28029d5e88109c959b05220f11c891f`。Claude Code 达到用量上限后，由 Codex Standard GPT‑6.2 Astra `medium` 在新的只读工位复评，与 Sol 开发工位独立。交付证据继续绑定本候选。

- **T8-R1-F1 已关闭。** 两个时间线测试用独立的中英文预期覆盖五种失效原因及四种不可用路由。Small 和 Medium 逐项核对主槽状态与失效页脚，Large 覆盖两种槽顺序。源码对照确认通用文案替换、签出和非订阅文案互换会使断言失败。既有窗口、登录、健康同伴及恢复断言仍有效。[时间线测试](../../../../../apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift)
- **T8-R1-F2 → open，Beads `ad-antigravity-support-t9` 的操作者 G3。** 实机核对 Small 中文脚注、较长路由文字与默认内容边距。该验收同样记录长状态和各客户端窗口标题的显示。[WidgetKit G3](../tasks.md#操作者门禁)

复评直接读取 XCTest 结果束，`testContextInvalidationKeepsSelectionAndHealthyPeerAndClearsOnRecovery` 与 `testAntigravityInapplicableRoutesUseReviewedQuotaCopy` 均通过。`git diff --check HEAD -- apps/macos/AgentDeckWidgetTests/WidgetTimelineTests.swift` 退出 0，候选和单文件指纹与交接记录一致。评审范围内未发现新增阻断项。

### L3 交付验证

在 macOS 26.7.4、Xcode 26.4（17E192）上使用隔离 XCTest 宿主和 App Group 运行四个套件。`WidgetTimelineTests` 28 项、`WidgetPresentationTests` 67 项、`WidgetCopyTests` 6 项及 `AgentDeckSharedTests/AppGroupSnapshotStoreTests` 32 项全部通过，合计 133 项，0 失败、0 跳过。三项独立检查 `bash scripts/check-privacy.sh`、`bash scripts/check-widget-sandbox.sh` 和 `git diff --check HEAD -- apps/macos` 均退出 0。验证前后 15 路径的候选指纹一致，暂存区为空。

首次验证遇到 Xcode 嵌套沙箱限制及 XCTest 目标名错误，后续在宿主隔离环境按实际目标重跑通过。执行使用合成用户目录和本地夹具，G1–G4 继续按专题契约由操作者分别执行。

WorkUnit `antigravity-support:agy-widgets` 在本轮候选上为 `VERIFIED`，独立复评、契约合规、实现测试三项均有适用证据（3/3）。
