---
status: active
created: 2026-12-19
updated: 2026-12-23
---

# 菜单栏额度状态

按 [D1–D3](../requirements.md#已批准的产品规则) 在 Claude、Codex 和 Antigravity 卡片上使用同一逐窗规则。沿用 T5 的 420 pt、顶部 Provider、刷新、返回和右下 Health。客户端名称始终可辨，账号名只在已确认归属时与数字同列。

## 状态挂载与文案

| 状态 | 主文案（中 / EN） | 呈现 |
| --- | --- | --- |
| 正常、空闲、刚到预期时间或刷新中 | 8 分钟前 / 8 min ago | 最近成功百分比和原读时持续可见。刷新中可用已有忙碌指示，不换成空行。 |
| 失败后部分恢复 | 上次读数 / Last reading | 仅同端已有窗恢复而失败尚未解除时，标在未恢复行。健康的局部更新只标各自读时。 |
| 错过一整轮 | 读数已过期 / Reading expired | 从预期更新时刻再过一个有效间隔才标，保留百分比和读时，轨道不用实时告警色。无固定计划只显示读时。 |
| 超时、断网、解析或读取失败 | 更新失败 / Update failed | 卡片提示一次，受影响行保留最后成功值与原时间。失败响应不供数。没有历史时显示「尚无读数」。 |
| 身份复核未通过、比较中断、路线读不出、暂缺密钥或无直接证据 | 账号未确认 / Account unconfirmed | 保留客户端与数字，去掉账号名、依赖归属的套餐和 Credits。同号复核只恢复可证明的署名。 |
| 已到重置时刻，尚无本期读数 | 本期待更新 / Pending；上期 82% / Last period 82% | 首行右侧为「上期 82%」，次行为「本期待更新 · 12 分钟前 / Pending · 12 min ago」。不画本期轨道，不显示旧倒计时。未报上期百分比用「—」。 |
| 来源未报百分比或重置时间 | 未报告百分比 / No percentage；重置时间未知 / Reset unknown | 缺比例显示「—」与空轨道，实际零显示 `0%`。缺重置时间不推测周期。 |
| 新代无读数 | 尚无读数 / No reading yet | 可单列本代合格登录，说明额度未关联。不显示旧代资料。 |
| 已证失效或暂停 | 账号已切换 / Account changed；已退出 / Signed out；非订阅 / No subscription；等待重新确认 / Awaiting verification | 按清单选择原因。切回官方路线且无换号证据时恢复原数和原读时。 |
| 冷启无可信来源或暂时无法确认根实例 | 额度暂不可用 / Quota temporarily unavailable | 全区在 `QuotaPanelView` 首个 `PanelNote` 位置挂一个提示，单端只在原卡说明。原根重新核实后可恢复。运行中根已核实、库或设置暂时失读保留会话数字，去名标未确认。其他端及 Health 不受影响。 |

按[不显示清单](../requirements.md#不显示清单)先处理受影响范围。端块只报一次更新失败；全端失败时行内不再重复失败或过期。行内依次选本期待更新、部分恢复中的上次读数、整轮错过后的已过期、普通读时。账号未确认另列，缺值始终为「—」。每行显示原读时，状态与读时用「 · 」分开。优先省略长名称，保留百分比、读时和短状态，全称沿用现有提示。浅深色均须有文字。菜单栏仅在 App 运行时存在；恢复后先核验再更新。

顶栏按钮仍发送 `--manual`，独立的 ⌘R、Provider 切换仍发送 `--legacy-manual`。启动、唤醒等沿用[刷新手册](../../../specs/cli-manual.md#antigravity-额度)。用合成按钮激活检验权限。

## 渲染标本与验证

共享 Popover 在 `?surface=quota-stability` 渲染[标本与指纹](prototype/manifest.json)。不可用四图对应冷启无可信来源，混合四图在同一画面显示三端，数字与状态须位于页脚之上。

| 标本 | 整区挂载及逐窗证据 | Git blob |
| --- | --- | --- |
| [不可用 中文浅色](prototype/menubar-unavailable-zh-light-420.png) | 单占位、无旧账号卡，顶部控件与右下 Health | `17e10a87e2badfda41a44b73ae99c8f7750d1fea` |
| [不可用 中文深色](prototype/menubar-unavailable-zh-dark-420.png) | 单占位、深色对照 | `b1ea0eaf9fdc4c80764a12360f6d4c7d5e4d216a` |
| [不可用 英文浅色](prototype/menubar-unavailable-en-light-420.png) | 英文整区文案、无空客户端卡 | `109dccaf928780f14605ee6892d67d126a22ea13` |
| [不可用 英文深色](prototype/menubar-unavailable-en-dark-420.png) | 同一挂载在英文深色下可读 | `ee05e1f419c07ae23ca5d8f47b31c730c5a38eb9` |
| [混合 中文浅色](prototype/menubar-mixed-zh-light-420.png) | 部分恢复，逐窗原读时与长模型名称 | `18f3d423a622f452ac51e1bb0417acce07e84c1a` |
| [混合 中文深色](prototype/menubar-mixed-zh-dark-420.png) | 过期 43% 仍显示，账号未确认 | `fe0af1946ac28b6dcfbe2de1bede5ce012881176` |
| [混合 英文浅色](prototype/menubar-mixed-en-light-420.png) | Last reading · 5 min ago，长名称不遮数字 | `41a369eb5bd0ea059e7bd4c1be6f0ca273b0760c` |
| [混合 英文深色](prototype/menubar-mixed-en-dark-420.png) | Last period 82% 与 Pending · 12 min ago 分行，无旧轨道 | `785064b8d4710df1fb2e91ad4424bb978198f866` |

`cd prototype && npm run build:single && node tools/quota-stability-specimens.mjs --check` 定向检查状态挂载、逐窗状态、控件位置、尺寸、实测图面的几何与已登记文件指纹。截图表现原型阶段层级和文案，原生 A9 用候选 App 的真实尺寸、隔离状态、Provider 和 Health 交互验证。 [A8/A9 执行步骤](../tasks.md#a8-隔离实测步骤)
