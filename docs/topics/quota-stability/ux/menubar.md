---
status: active
created: 2026-12-19
updated: 2027-01-01
---

# 菜单栏额度状态

按 [D1–D3](../requirements.md#已批准的产品规则) 在 Claude、Codex 和 Antigravity 卡片上使用同一逐窗规则。沿用 T5 的 420 pt、顶部 Provider、刷新、返回和右下 Health。客户端名称始终可辨，账号名只在已确认归属时与数字同列。

## 与现有界面一致的外观

用户 2027-01-01 裁定以下外观以现有原生界面为准，标本随之修改。

| 项目 | 规则 |
| --- | --- |
| 卡片顺序 | Codex、Claude、Antigravity |
| 卡片间距 | 上下内边距 12 pt，标题与首行相距 9 pt，「上期 N%」与进度轨道同一右边界 |
| 全区「额度暂不可用」 | 沿用 `PanelNote`：卡片内 12 pt 居中次要文字，上下各留 22 pt |
| 额度页签 | 全区不可用时保留警告点，单端不可用时不加点 |
| 已确认账号 | 卡片底部显示现有登录区。账号未确认的卡片不显示 |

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

## 没有窗口的卡片

用户 2027-01-01 选定以下版式。已撤回、尚无读数、从未探测、单客户端不可用共用这一版式，只换状态词，文字取自上表。

- 状态词放在标题行右侧，即有读数时原读时的位置，12 pt 中等字重、次级文字色。不写「—」，不另起「订阅额度」一行。
- 「更新失败」写在标题下方，与有读数的卡片同位。其余状态词下面没有说明句。
- 更新失败只写「更新失败」这一句，有没有数字都不附解析细节。
- 已知的本代登录照常接在下方，关联记号为未确认。这类卡片的登录区只留账号一行，不显示组织，也不显示登录套餐。没有登录时卡片只有标题行。
- 从未探测（一次也没读到过额度）写「尚无读数 / No reading yet」，没有第二行。它不是失败，不写「更新失败」。
- Antigravity 从未探测时保留手动更新提示：在标题行下 9 pt，卡片内嵌一张 `PanelNote`，文字沿用现有 `quotaAntigravityManualHint`。
- 不显示旧数字、进度条、套餐或 Credits，不改变相邻卡片。
- 「非订阅」同样只显示状态词，不显示路线原因句。

只有两种卡片仍沿用既有缺失行（标题下一行是标签与状态词，再下一行是原因）：读取已关闭，标题右侧为「—」；来源成功返回但没有窗口，标题右侧为读取时间，目前只有 Codex 会出现。这是已知的样式差异，本任务不改。

顶栏按钮仍发送 `--manual`，独立的 ⌘R、Provider 切换仍发送 `--legacy-manual`。启动、唤醒等沿用[刷新手册](../../../specs/cli-manual.md#antigravity-额度)。用合成按钮激活检验权限。

## 渲染标本与验证

共享 Popover 在 `?surface=quota-stability` 渲染[标本与指纹](prototype/manifest.json)。不可用四图对应冷启无可信来源，混合四图在同一画面显示三端，数字与状态须位于页脚之上。加上登录区后，中文三张卡比可见区高 12 px，两张中文混合图因此下滚了内容区；英文图未滚动。

| 标本 | 整区挂载及逐窗证据 | Git blob |
| --- | --- | --- |
| [不可用 中文浅色](prototype/menubar-unavailable-zh-light-420.png) | 居中单占位、页签警告点、无旧账号卡，顶部控件与右下 Health | `5017f9a8ee727131bae400ab80103e01070ba963` |
| [不可用 中文深色](prototype/menubar-unavailable-zh-dark-420.png) | 单占位与警告点、深色对照 | `8b960eb7011a356cd591ed52d9d7059f1ed3c8d4` |
| [不可用 英文浅色](prototype/menubar-unavailable-en-light-420.png) | 英文整区文案、无空客户端卡 | `00fc54756d2b2188e6cdc4f0ee2b102b09601dcb` |
| [不可用 英文深色](prototype/menubar-unavailable-en-dark-420.png) | 同一挂载在英文深色下可读 | `40f53a6c2c92203d3737ccdbc3c6fbb7ee170cc2` |
| [混合 中文浅色](prototype/menubar-mixed-zh-light-420.png) | 部分恢复，逐窗原读时与长模型名称，已确认两端有登录区。内容高出可见区，已下滚 16 px，首卡上边框不在画面内 | `53166442f9134385a1cffb7e3deb9f118d0aec0d` |
| [混合 中文深色](prototype/menubar-mixed-zh-dark-420.png) | 过期 43% 仍显示，账号未确认且无登录区。内容高出可见区，已下滚 16 px，首卡上边框不在画面内 | `10e50ac471a22668b122e7047c6c1ac6af4dc558` |
| [混合 英文浅色](prototype/menubar-mixed-en-light-420.png) | Last reading · 5 min ago，长名称不遮数字 | `c1461d6eb159c2b4d4ee355fcb08f301d32170c8` |
| [混合 英文深色](prototype/menubar-mixed-en-dark-420.png) | Last period 82% 贴右，与 Pending · 12 min ago 分行，无旧轨道 | `27a392865c69cfecaf3365a255346453292c5efc` |

没有窗口的卡片，均已由用户看图定稿。每张都有一张正常的 Codex 卡片作对照。

| 标本 | 画面 | Git blob |
| --- | --- | --- |
| [已撤回 中文浅色](prototype/menubar-card-withdrawn-zh-light-420.png) | Claude 账号已切换，Antigravity 等待重新确认 | `ff7ce9bc9bcfc59a69ed246c82f068eb803ae9a5` |
| [已撤回 英文深色](prototype/menubar-card-withdrawn-en-dark-420.png) | Claude 账号已切换，Antigravity 等待重新确认 | `bc03ae6cc4b4e829ed954a4b4a9e77a5013d41e2` |
| [尚无读数 中文浅色](prototype/menubar-card-no-reading-zh-light-420.png) | Claude 有本代登录但关联未确认，Antigravity 更新失败且没有历史 | `47edbc700a06000c5ed97f77c08b02c31af28683` |
| [尚无读数 英文深色](prototype/menubar-card-no-reading-en-dark-420.png) | Claude 有本代登录但关联未确认，Antigravity 更新失败且没有历史 | `edcc07cb0a9bee66b735974807445cae6a622783` |
| [单客户端不可用 中文浅色](prototype/menubar-card-client-unavailable-zh-light-420.png) | 只有 Claude 不可用，Antigravity 正常 | `59ce353ff012dd56a6394738deee037848498f31` |
| [单客户端不可用 英文深色](prototype/menubar-card-client-unavailable-en-dark-420.png) | 只有 Claude 不可用，Antigravity 正常 | `5136802f4a5d2e4caea78ac8c04f07240caea4c4` |
| [非订阅 中文浅色](prototype/menubar-card-non-subscription-zh-light-420.png) | 只有 Claude 非订阅且无原因句，Antigravity 正常 | `a02c07f68909af201f34123b9bf871335d4a833f` |
| [非订阅 英文深色](prototype/menubar-card-non-subscription-en-dark-420.png) | 只有 Claude 非订阅且无原因句，Antigravity 正常 | `cf1803fe12b5d74cecce10ae398ed65e8e934c22` |
| [从未探测 中文浅色](prototype/menubar-card-never-probed-zh-light-420.png) | 只有 Claude 从未探测，Antigravity 正常 | `8951e41006ac3ff5057bc52cd3f847d776bbe346` |
| [从未探测 英文深色](prototype/menubar-card-never-probed-en-dark-420.png) | 只有 Claude 从未探测，Antigravity 正常 | `f30a8f666514c6b6ea97f8629a4dd8b86250dd8a` |
| [Antigravity 从未探测 中文浅色](prototype/menubar-card-never-probed-antigravity-zh-light-420.png) | 只选 Codex 与 Antigravity 两端，Antigravity 带手动更新提示 | `64fe3ffd80af190de509be5226b38e26b0e8380d` |
| [Antigravity 从未探测 英文深色](prototype/menubar-card-never-probed-antigravity-en-dark-420.png) | 只选 Codex 与 Antigravity 两端，Antigravity 带手动更新提示 | `b1879d2126b264150fa7a048f4f02ea4ee3d25e5` |

`cd prototype && npm run build:single && node tools/quota-stability-specimens.mjs --check` 定向检查状态挂载、逐窗状态、卡片顺序与内边距、页签警告点、登录区、控件位置、尺寸、实测图面的几何与已登记文件指纹。六个状态词在中英文下均逐一检查不截断。截图表现原型阶段层级和文案，原生 A9 用候选 App 的真实尺寸、隔离状态、Provider 和 Health 交互验证。 [A8/A9 执行步骤](../tasks.md#a8-隔离实测步骤)
