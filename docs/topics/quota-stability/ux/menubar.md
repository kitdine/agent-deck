---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# 菜单栏额度状态

采用 [已批准规则 D1–D3](../requirements.md#已批准的产品规则)。T5 的 420 pt 顶部 Provider、刷新、返回与右下 Health 沿用，底部服务商摘要已从本专题标本移除。额度页的客户端卡继续使用现有标题和窗口行。

## 状态挂载与文案

| 状态 | 主文案（中 / EN） | 呈现 |
| --- | --- | --- |
| 整区读失败或该区撤销中 | 额度暂不可用 / Quota temporarily unavailable | 额度页 `QuotaPanelView` 在 `clients.isEmpty` 的首个 `PanelNote` 位置视 `available=false` 放单个整区提示。无客户端卡和旧值。`available=true` 的无窗口或关闭仍走既有原因。其余面板、数据与 Health 可用。 |
| 合格的新读数 | 沿用读取时间 / existing read time | 更新该窗的原观察时间、百分比、来源、重置和有效期限，未更新的同端其他窗各自保留旧状态。 |
| 同账号旧值仍合格 | 保留上次读数 / Showing last reading | 标记贴在该窗轨道下，并带该窗原读取时间。比如五小时窗更新后恢复正常，七天窗和未更新模型窗各自仍标上次读数。卡片保留最近部分失败提示，直至 [整卡恢复条件](../architecture.md#写入与读数资格f3f6) 达成。 |
| 旧读数过软期 | 读数已过期 / Quota reading expired | 仅该行显示过期，仍合格的数字和原观察时间可见，轨道不用实时告警色。到硬期撤数字与轨道，留该窗过期原因；明确 prune 或代际失效后移除旧窗行。 |
| 额度账号关联未确认 | 额度账号关联未确认 / Quota account unconfirmed | 合格无账号新读数可见，卡片不得跟随显示登录归属、借来的套餐或 Credits 归属。已证换号、退出或密钥更换的提示优先于此状态。 |
| 来源未报告百分比 | —，未报告百分比 / —, percentage not reported | 该行不补 0，实际零显示 `0%`，沿用空轨道。重置字段独立解释。 |
| 该端失效 | 沿用已切换账号、已退出、非订阅或比较密钥更换提示 / existing context change copy | 该端不带前代窗口、登录、套餐或 Credits。合格的新代登录可单独呈现为关联未确认。已验证其他端照常。 |

卡片标题的读时保留，但不替代逐窗读时。长名称先保证百分比、时间和短状态可见，名称允许省略，原全称仍通过现有提示和进程内语义提供。浅深色用文字确认状态。优先处理整区或客户端门禁，然后是失效、部分恢复和各窗状态。读取未确认与某窗百分比缺失可同时存在。

指针和 VoiceOver 激活顶栏按钮仍发送 `--manual`，独立的 ⌘R、Provider 切换仍发送 `--legacy-manual`。启动、唤醒等零标志周期仍依手册。只用合成按钮激活检验权限；系统辅助功能和 Tab 导航按项目规则不执行。 [刷新手册](../../../specs/cli-manual.md#antigravity-额度)

## 渲染标本与验证

共享 Popover 在 `?surface=quota-stability` 使用 T7 独立数据，并按 T5 保留右下 Health 和 420 pt。以下全部为本轮浏览器渲染，Git blob 与本专题 [SHA-256 manifest](prototype/manifest.json) 对应。

| 标本 | 整区挂载及逐窗证据 | Git blob |
| --- | --- | --- |
| [不可用 中文浅色](prototype/menubar-unavailable-zh-light-420.png) | 单占位、无旧账号卡，顶部控件与右下 Health | `17e10a87e2badfda41a44b73ae99c8f7750d1fea` |
| [不可用 中文深色](prototype/menubar-unavailable-zh-dark-420.png) | 单占位、深色对照 | `b1ea0eaf9fdc4c80764a12360f6d4c7d5e4d216a` |
| [不可用 英文浅色](prototype/menubar-unavailable-en-light-420.png) | 英文整区文案、无空客户端卡 | `109dccaf928780f14605ee6892d67d126a22ea13` |
| [不可用 英文深色](prototype/menubar-unavailable-en-dark-420.png) | 同一挂载在英文深色下可读 | `ee05e1f419c07ae23ca5d8f47b31c730c5a38eb9` |
| [新旧窗并存 中文浅色](prototype/menubar-mixed-zh-light-420.png) | 单端五小时已恢复，周窗及长模型窗分别保留原读时 | `8de04f68a64e99caea27e30dab0f1af163ec1e31` |
| [新旧窗并存 中文深色](prototype/menubar-mixed-zh-dark-420.png) | 深色下跟随对应行，标题不误报整卡恢复 | `8b2311b27c378209f71b1fc00f2b771288c76954` |
| [新旧窗并存 英文浅色](prototype/menubar-mixed-en-light-420.png) | 长名称不覆盖百分比、重置或保留标签 | `b1f30104d79f284dd4249e432a3dbc42d3347d9e` |
| [新旧窗并存 英文深色](prototype/menubar-mixed-en-dark-420.png) | 同卡新读与旧读，长名称保留全称语义 | `b6714812f4b67efa04ad70da70cf9c4a8b644a82` |

`cd prototype && npm run build:single && node tools/quota-stability-specimens.mjs --check` 定向检查状态挂载、逐窗状态、控件位置、尺寸、实测图面的几何与已登记文件指纹。截图表现原型阶段层级和文案，原生 A9 用候选 App 的真实尺寸、隔离状态、Provider 和 Health 交互验证。 [A8/A9 执行步骤](../tasks.md#a8-隔离实测步骤)
