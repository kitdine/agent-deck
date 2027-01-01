# AgentDeck 产品原型

产品全部界面的唯一设计真相：菜单栏面板、小组件、设置窗口，以及 CLI 的逐字符输出。

菜单栏金额标本由 `?surface=pricing-menubar` 进入，一行四列：完整、一端部分、一端没有、没有；固定 420 pt，`theme`、`lang` 照常。普通 Popover 页用 `money=normal|complete|partial|split|none`（舞台「金额」轴）选同一组场景。

金额只有三种写法（`src/money.js`）：完整 `$19.58`、部分 `≈$19.58`、没有 `—`。菜单栏图标旁、客户端切换、主金额、排行、节律与趋势都只写金额，不带「已知 API 金额」「等价」「参考」「金额不可用」之类的名词；选中的客户端没有金额时，不拿另一端的数字代替。构成页按 Token 排列与占比，归因页按金额。

说明文字统一走 `src/Hint.jsx`：悬停或键盘聚焦停留 1 秒后出现，离开、Escape、点击或滚动立即消失，浮在面板上不移动布局。`hint=<id>` 让某一条直接展开，供截图：`money`、`sessions`、`duration`、`origin`、`project-N`、`session-N`、`rhythm`、`active`、`busiest`、`quietest`、`peak-window`、`bd-N`、`bd-client-codex|claude`、`bd-mix-write`、`at-N`、`at-provider-N`、`assoc-codex`、`assoc-claude`、`scan`、`serving`。主金额旁的图标点按进入归因页。

面板内的剩余时间、时长与倒计时统一为紧凑写法（`src/span.js`）：`12m`、`1h35m`、`12d8h`。

重置明细：`?tab=quota&quota=resetDetails&flyout=codex` 直接展开，覆盖未知标题、已用状态、临近到期（3 天内）与长列表；`anchor=left|right` 看两侧弹出，视口很窄时覆盖在面板上并与卡片左右对齐，会压到页脚时翻到触发行上方。

## 菜单栏本轮用量汇总

单文件打开 `preview.html?usageRound=partial&tab=usage&lang=zh&theme=dark`。
舞台选择器切换合成结果，面板刷新或 ⌘R 开始下一轮，「返回合计 3 条」结束本轮。
用「另一客户端触发更新」「上轮迟到」「仅 CLI 收到」检验撤下和忽略规则。
不与 `case`、`scan`、`serving` 或其他独立 `surface` 混用。状态、双语文案与截图见
[菜单栏框架](../docs/archive/topics/antigravity-torn-proof/ux/menubar.md)。

在本目录、依赖已就绪的离线环境下运行。使用系统 Chrome 或 `CHROME` 指定的浏览器，独立临时配置只读单文件页面。

```sh
npm run --offline build:single
node --test src/usageRound.test.js
node tools/menubar-specimens.mjs --usage-round --check
(cd specimens/usage-round && shasum -a 256 -c SHA256SUMS)
```

`--check` 在 420 px 面板上校验页面和交互，含旧宽度链接。归档图片继续用清单核对。
重新出图可用 `node tools/menubar-specimens.mjs --usage-round --out "$output_dir"`，其中 `output_dir` 指向新目录。

## 数据准备与可选引擎标本（scan-performance）

入口 `?serving=rebuilding`，可见舞台支持 memory、disk、rebuilding、partial、first、failed、
midnight、invalid；发布按钮只模拟准备好的 publication。已有数据在后台更新时保持可读，
首次/无效状态不制造数字，midnight 的 today 不复用昨日值。沿用双语、主题与 420 pt 宽度。
`?surface=cli&engine=app` 提供拟新增 engine/telemetry 命令的逐字符标本；旧 scan 标本不变。
额外常驻引擎是有条件的扩展，不是默认快开方案或已经证明的性能收益；第一阶段复用现有常驻 App 与有限 helper。
serving 与 scan 同时指定时 serving 优先。默认额度页和全部现有面板仍是原产品界面。

设计见 [menu-bar](../docs/archive/topics/scan-performance/ux/menubar.md)、
[CLI](../docs/archive/topics/scan-performance/ux/cli.md)，源码/图像身份与检查见
[manifest](../docs/archive/topics/scan-performance/ux/prototype/serving/manifest.json)。
合成标本不运行引擎、不修改配置、不接收 OTel、不证明 native 首帧速度或生命周期。

OTel 设置入口 `?serving=rebuilding&settings=1&telemetry=unconfigured`：默认关闭的采集开关、
连接状态、配置预览与保留已有数据。窗口外舞台支持 waiting/ready/capture_only/disconnected/paused。
scan-performance 中的本地自动更新按文件事件定义，不要求用户设定周期；额度探测独立。
真实日志隔离机制实验为 `tools/scan-performance-feasibility.mjs`，其数据仅在授权私有副本中处理；
它的浏览器 rAF 数字已从产品首屏性能证据中撤回；不据此计算 native 加速比。
原生隔离实验为 `tools/scan-performance-native-ab.py` 与 `tools/scan-performance-native-input.mjs`。
数据准备、真实首帧与 OTel 的不同验证边界记录在专题 performance-evaluation.md。
首次空库当天优先、已有库今天只读和历史待采集today的隔离对照见
首次加载评估（固定提交 `c6ea1ca` 中
`docs/topics/scan-performance/performance-evaluation.md` 的“首次加载与已有历史数据的对照”一节；
2026-10-22 重新设计后已从现行性能评估中删除）。
对应harness为 `tools/scan-performance-firstload.mjs` / `scan-performance-firstload-patch.py`、
`scan-performance-db-bootstrap.mjs`、`scan-performance-history-today.mjs`。
这是引擎数据准备证据，不是原型浏览器或真实popover的首帧证据。

它在 2026-08-20 从 `docs/topics/desktop-app/ux/prototype/interactive-v7/` 移到仓库根，
因为一份原型是整个产品表面的标本，不是某一个 topic 的资产。`work-signals` 需要同一份
标本，而在第二个 topic 下再放一份拷贝，等于制造第二个设计真相。

```bash
npm install
npm run dev -- --port 4175
```

| 页面 | 地址 |
| --- | --- |
| Popover | `http://127.0.0.1:4175/` |
| 12 个小组件 | `http://127.0.0.1:4175/?surface=widgets` |
| 状态一览 | `http://127.0.0.1:4175/?surface=states` |
| 菜单栏条件总览 | `http://127.0.0.1:4175/?surface=cases` |
| CLI 输出 | `http://127.0.0.1:4175/?surface=cli` |

## 只想看一眼：单文件导出

```bash
npm run build:single
open "file://$PWD/preview.html?surface=cli"
```

产出 `preview.html`，约 380 KB，JS、CSS 与图片全部内联，双击就能打开，不需要
dev server。它在 `.gitignore` 里，**不进仓库**：设计真相仍然是 `src/` 下的源码，
因为一个压缩成一行的产物没法 diff，也就没法评审。

两个约束值得知道，否则改了构建会得到一个只表现为白屏的文件：Chrome 会用 CORS
挡掉 `file://` 下的 `type="module"`，所以这条路径把 vite 打成 IIFE；而经典脚本
不再延迟执行，必须插在 `</body>` 之前，否则它会在 `<div id="root">` 存在之前跑。
`tools/build-single-file.mjs` 对这两点都有断言，破坏了就构建失败而不是产出白屏。

CLI 那一页渲染的是逐字符的真实输出，不是示意图。终端里能被设计的只有分节、对齐列，
以及一个数字读不出来时写什么，所以那三件事必须以最终形态出现才可评。它的文本不随
语言开关变化：AgentDeck 的 CLI 输出是单一英文的，与面板不同。

URL 参数：`lang=zh|en`、`theme=dark|light`、
`state=normal|empty|aged|partial|pending|unavailable|schema|schemaStacked`、
`tab=usage|breakdown|attribution|sessions|quota`、
`sessions=readable|unavailable`、`signal=activity|workflow|tooling`、
`quota=normal|unifiedReal|bothOfficial|codexPlus|prose|parseFailed|parseFailedMissingLine|parseFailedTimezone|stale|neverProbed|readingOff|identityUnconfirmed|identityConfirmed|identityUnknown|expiredMailbox|contextChanged|claudeApiKey|contextKeyReset|contextRecovered|signedOut|planConflict|longPlan|claudeLocalConfirmed|claudeLocalUnconfirmed|claudeLocalContextChanged|claudeLocalRawPlan|claudeLocalManyModels|claudeLocalUsageFailedRetained`、
`refresh=idle|refreshing|failed|storageFailed|wake|recovered|firstFailure`、
`health=baseline|stateLive|scanLive|legacy|ownerUnknown|extensionStale|discoveryFailed|syncIncomplete|combined|priceStale|priceStaleFailed|priceStaleUnconfirmed|priceStaleCrossed|priceCurrentFailed|priceUnverifiedFailed|priceTimeMissing|priceTimeFuture|priceCurrent|priceTimeMissingFailed|priceTimeFutureFailed|priceFailedNoTime|priceCurrentOneDayFailed`、
`widgetRefresh=fresh|aging|old|hostAbsent|unchanged|changed|missing|containerUnavailable|readFailed|unsupported|recovered`、
`widgetClient=codex|claude`、`anchor=left|center|right`、`settings=1`、
`client=all|codex|claude`、`period=today|7d|30d`、`bd=<构成与归因的条件>`（`src/breakdownCases.js`）、`bdExpanded=1`、
`projects=1`（展开按项目）、`case=<id>`（见「菜单栏条件总览」）。

claude-local-quota 的六支额度标本：

- `claudeLocalConfirmed`：Claude 卡带 5 小时、7 天与按模型（Fable）三个窗口，每个显示窗口都有同账号证据。
- `claudeLocalUnconfirmed`：窗口与百分比相同，5 小时窗来自没有账号比较值的 StatusLine 捕获。菜单栏与小组件
  与确认态的差别：没有标题胶囊，套餐在登录行；关联项为未确认；5 小时窗读取时间不同，其下显示自己的时间；
  小组件的 `账号未确认`、large 的套餐与登录行后缀。
- `claudeLocalContextChanged`：Claude 卡按 `contextChanged` 的样子失效，身份区域是新识别的登录且与额度未关联；
  小组件三个尺寸与 `contextChanged` 的渲染相同，large 不生成 Claude 块。`contextChanged` 的窗口、失效文案与小组件状态不变（卡片按统一规则呈现）。
- `claudeLocalRawPlan`：确认态加未收录的套餐组合；登录套餐行写出两个原值（长值可换行），悬停说明与朗读同样列出。
- `claudeLocalManyModels`：未确认态再加一个长名字的按模型周窗口，用来检验多行时的版式。
- `claudeLocalUsageFailedRetained`：`/usage` 普通探测失败而此前的缓存窗口保留；归属仍按保留窗口计算，
  菜单栏在窗口行之前多一行失败原因。小组件沿用原型既有规则，不为带失败的端生成块。

### 额度小组件版式（medium 与 large）

固定尺寸放下全部内容并居中，Codex 与 Claude 同一规则。算式在 `src/quotaLayout.js`（纯函数，
`node --test src/quotaLayout.test.js`），原生照它实现。画法按 `ux/widget.md`「用户选定的画法」。设计重点是
现实中的主要场景：Codex 只有 7 天窗、Codex Plus 的 5 小时窗与 7 天窗、Claude 的 2 个与 3 个窗口。更多窗口
只保证完整不裁切。

一个组自上而下是端块标题（large）、窗口行、归属短句（medium）、登录行（large）；整组垂直居中，同一端块的
窗口行等距。组高目标是 medium 内容区的 93%、large 双块时端块内可用高的 96%（端块上下内边距 5，两块等分、
间距 8）、单个端块 84%（内边距 12，底色贴着内容）。标题、短句、登录行与行的间距取行距的 0.7 倍，上限 26。

**medium**（`solveQuotaLayout`）

- 只有 1 个窗口：左侧窗口名与整句重置倒计时（如 `3h后重置`），右侧百分比 30–52，下方整宽进度条 5–8。
  某段文字放不下时回到窗口行。
- 其余是窗口行：名称与百分比 8.5–12。2 个窗口时条加到 7、行内间距到 8、行距到 22；3 个及以上进度条
  2.5–4.5。两行布局（名称与进度条分行）在最小尺寸也放不下时改单行（名称、进度条、倒计时、百分比一行，
  四列对齐，进度条至少 24）。

**large**（`solveQuotaBlocks`）

- 单独一个端块且只有 1 个窗口（例如 Claude 不可用、只剩 Codex 的 7 天窗）：与 medium 单窗口相同的大号
  百分比画法，上限同为 52；端块底色贴着内容、整体居中。放不下时回到窗口行。
- 其余单块与双块都是窗口行。名称 8.5–12，百分比比名称最多大 2（到 14），倒计时到 11。
- 双块的两个端块字号与条粗相同：先各自求能用的最大字号，取较小者，再各自解行距（上限 28）。
- 进度条 2.5–5；只有每个端块都不超过 2 行且有余量时加粗到 7.5。行内间距有余量时放大到 6，与条是否
  加粗无关。
- 登录行取全部端块都放得下的最大字号（8.5–10），不因此压小窗口行；超长套餐名、邮箱或额度名按原规则省略。

单行最小尺寸也放不下时才省略：通用窗口在前，再按已用比例从高到低（`src/quotaRows.js`）。原型画布上的
临界行数：medium 带归属短句 6、不带 7；large 双块每块 7；单个端块 18。

**颜色**（三个尺寸相同）：

- 进度条：低于 75% 用 `--model-a`（蓝），75% 起 `--model-b`（紫），90% 起 `--warn`。
- 百分比数字：正文色 `--text`，75% 起 `--quota-digit-high`，90% 起 `--quota-digit-warn`。只有数字上色，窗口名
  与倒计时不变。深色外观下两个数字颜色就是 `--model-b` 与 `--warn`；浅色外观下紫色数字加深为 `#8248b8`
  （进度条仍是 `--model-b`），告警色本身够深。原型实测对比度：浅色紫 4.92–5.89、告警 6.06–7.25；深色紫
  5.67–5.78、告警 7.04–7.17；正文色两种外观都在 15 以上。

版式标本用小组件页的附加参数生成，不带它们时载荷原样：`claudeRows=N`、`codexRows=N`（1 为 7 天窗，
2 为 Plus 的 5 小时窗与 7 天窗，都没有专属额度名）、`solo=claude` 或 `solo=codex`。标本索引见
[`specimens/claude-local-quota-widget-layout.md`](specimens/claude-local-quota-widget-layout.md)。

`claudeLocal*` 各状态里的 Codex 只有一个 7 天窗。其他主题状态里仍有按额度命名的行，名称是中性占位
`专属额度示例` / `Sample model limit`。

CLI 页只有在 `quota=` 取前两个值时才出现 `quota` 页签，页内同时给出两态的 `agentdeck quota` 字符标本。
`quota=` 取 `claudeLocalConfirmed`、`claudeLocalUnconfirmed`、`claudeLocalContextChanged` 时另有 `quota json`
页签（`&cliTab=json` 直接打开，且压过其他查询参数），给出 `agentdeck --format json quota` 的 Claude 对象。
`cliCase=fileIdentityChanged` 是只有 CLI 内存投影才有的情形：库里是账号 A，文件已换成账号 B 而内嵌缓存仍属
A；该页同时给出文本与 JSON。
`claudeLocalContextChanged` 的 JSON 页同样给出文本。菜单栏统一卡片（`ux/menubar.md` 第 2 节）：Codex 与
Claude 卡片顺序、文案与样式完全一致，只允许数据不同。标题右侧只显示读取时间（过期时加 `· 已过期`，失效时
为 `—`），来源名统一为 `Codex app-server`、`Claude 本地缓存`、`Claude /usage`、`Claude 状态栏`（en：`Codex
app-server`、`Claude local cache`、`Claude /usage`、`Claude status line`）并置于悬停与无障碍名称中；窗口进度条
下只在读取时间文字与标题不同时显示该窗口自己的读取时间（来源同样在悬停）。登录信息固定两行，第二行各项以
` · ` 连接并按项折行，两端统一写 `组织` / `Organization`，关联文案统一为 `与额度同一账号` /
`与额度的账号关联未确认`（en：`Same account as quota` / `Not confirmed as the quota account`），读取时间只在
身份不是「已识别且当前」时出现；顶部不再单独显示 `无法确认账号归属`，只在没有可显示的关联项且
`attribution_confirmed` 为 false 时位于第二行或卡片底部同一位置。`unifiedReal` 为两端均已确认的真实场景样例
（Codex Pro 100 单 7 天窗 + 剩 3 次，Claude Max 5x 三窗 + 本地观察到重置）。CLI 值仍为 `claude_local_cache`，
按模型窗口键 `seven_day_model:<slug>`，身份与套餐来源 `claude_local_config`，已失效与换号缓存滞后时 `failure`
为 null、重置次数原因为 `not_reported`。
菜单栏的 `claudeLocalContextChanged` 按原生门控呈现无窗口卡片；`contextChanged` 的窗口与失效文案不变，卡片按统一规则呈现。
`quotaEdgeCases` 为额度侧来源冲突、原值不可安全显示的提示，以及两个同跨度长名称截断时的序号。

`unifiedReal` 标本覆盖菜单栏 420 pt 的[浅色中文](specimens/claude-local-quota-real-popover-zh-light-420.png)、
[深色中文](specimens/claude-local-quota-real-popover-zh-dark-420.png)、
[浅色英文](specimens/claude-local-quota-real-popover-en-light-420.png)，历史 280 pt 的
[浅色中文](specimens/claude-local-quota-real-popover-zh-light-280.png)，以及
[浅色中文大型小组件](specimens/claude-local-quota-real-widget-large-zh-light-286.png)。

套餐的位置（`src/quotaPlan.js`，`node --test src/quotaPlan.test.js`；菜单栏与 large 小组件共用，两端同一
规则）：额度侧有套餐时放标题胶囊；额度侧没有、卡片有窗口、身份为当前且关联已确认、身份侧是单个可显示的值时，同一位置
显示身份侧套餐，身份区域不再重复它（菜单栏的悬停与朗读用身份侧的完整名与原值；小组件只有短名，截断时完整短名在朗读中，原型另有悬停）；其余情形没有胶囊，身份侧套餐留在
身份区域。没有套餐时不画「套餐 · 不可用」行，只保留额度侧的来源冲突与原值不可安全显示两种提示。小组件只在
large 端块标题显示套餐，放不下时截断套餐（尾部省略号），不改变版式。CLI 与 JSON 不变。

官方重置次数：没有次数时（菜单栏没有 `remaining`，CLI 文本 `remaining` 与 `total` 都没有，对象为 null 也算），菜单栏卡片与 `agentdeck quota` 文本都没有这一行（不留标签、原因、
占位或分隔线），Codex 与 Claude、任何状态都一样；有值时照常显示。CLI JSON 仍带 `reset_allowance` 与
`reset_allowance_reason`。本地观察到的重置不受影响。

subscription-quota 新增两个**可见**的舞台开关，不要求评审者手写参数：

- `额度状态 / Quota state` 与 `state=` 正交：一个描述用量数据，一个描述额度读取；
- 小组件页另有 `小号端 / Small client`，在 Codex 与 Claude 之间选择 small 与 medium 呈现的那一端；
- Popover 页另有 `锚点 / Anchor`，把面板推到屏幕左/中/右。真机上菜单栏图标可以贴在
  任意水平位置，而重置次数弹层朝左还是朝右正由可用空间决定；舞台默认居中时左右余量
  恒等，左侧分支永远走不到，那条规则就没有任何标本能证明它成立。

URL 参数只保留作自动化和稳定深链。默认额度状态（`normal`）里 Codex 走 `aigocode`，
所以它**不被探测**——不是数据缺失，是「非 official 不探测」这条门禁在默认标本上就
能看见。当前服务商与连接方式从顶部 Provider 入口查看。

`codexPlus` 是 Plus 套餐的形状：主限额同时有 5 小时窗与 7 天窗，加上每模型限额
共四个窗口。采样账号是 prolite，主限额只回了 7 天窗，照着它写死会得到一个「主限额
没有 5 小时窗」的错误契约，所以这一支必须单独存在。
页面顶部的控制条不是产品界面，是原型舞台自己的开关。

`schema` 与 `schemaStacked` 是 `schema-version-signal` 这一条件的两种排布：
库里的 schema 版本高于本二进制支持的版本时只有它一项问题，以及它叠加助手连不上
与另一项检查没过。设计见
[`docs/topics/schema-version-signal/ux/menubar-schema-signal.md`](../docs/topics/schema-version-signal/ux/menubar-schema-signal.md)。

仅在这两种 schema 状态下，`sessions=unavailable` 叠加独立会话库不可读的警告；
`sessions=readable`（省略参数时的默认值）不加该警告。它与选择会话面板的
`tab=sessions` 是不同参数。

菜单栏固定 420 pt。旧链接中的 `width=280` 和无效宽度均按 420 pt 打开，其余参数照常生效。

菜单栏图标：左键开关面板，**右键或双击**弹出菜单（菜单栏显示内容 / 设置… / 关于 / 退出），
`⌘,` 也能直接打开设置。设置是**独立窗口**，不是面板里的一页。

## 与 v6 的差别

**筛选作用域一致化。** v6 的四个卡片里，用量和构成随客户端与时段变，归因和节律不变，
筛选器管得着一半、管不着另一半，点了没反应也没有任何说明。v7 把 tab 收敛成
**用量 / 构成 / 归因 / 会话** 四个全联动的面板；**节律**移出 tab、放在筛选器下方
独立一块，标题右侧写"近 30 天"，"不受上方筛选影响"在悬停说明里，往下滚就能看到。

**会话成为一个 tab。** 会话本来就能被客户端和时段过滤，和另外三个是同一类。
原来挂在用量面板底部的活动 / 工作流 / 工具三块也移到这里——它们讲的都是"会话里发生了什么"。

**出口走菜单栏图标。** 设置、关于、退出放在图标的右键（或双击）菜单里。
设置窗口里的每一项都对应实现里真实存在的偏好键：开机启动（`SMAppService`，失败时就地显示错误）、
定时刷新、菜单栏显示内容（成本 / Token / 仅图标）、菜单栏统计范围（全部 / 跟随面板筛选）。
更新检查本期不做，界面上也就没有它。

**状态信息各归其位。** 更新时间挪到右上角与刷新按钮成一组；`≈` 的原因在主金额旁的悬停说明里。
内容区顶部的提示条只在有失败项、可执行的恢复动作、数据库版本问题、刷新或读取失败时出现；警告与进行中的检查
只在页脚的健康图标上点一个小点，点图标进入二级页面看全部检查项。扫描与快照准备是标题栏下的一条细线，
文字在悬停说明里，失败才展开成卡片。**页脚仅保留右侧健康入口。**

**tab 选择器去掉数值。** 那行数值与 hero 重复，去掉后这一条从 61px 收到 40px，内容区多出的高度还给面板。

**小组件 large 改成真机比例。** v6 的 large 是 `width:100%` 跨列的横条（约 518×330，还随窗口变），
真机上不存在这个比例。v7 改成与 medium 同宽、约两倍高的竖版（286×330，对齐真机 338×354）。
换成真实比例后立刻暴露了七处内容溢出，都已按真实尺寸重排。

**新增状态一览页。** 空数据 / 过期 / 部分不可用 / 完全不可用四种降级，以及小组件的占位骨架，
在 v6 里一种都没有。占位骨架不含任何真实数字。

**一份数据。** popover 与小组件共用 `data.js`：各期总额、峰值、活跃天、最忙星期、会话统计
全部由 90 天日序列与 7×24 网格派生。v6 里同一屏会出现"热图说周二最忙、柱状图说周三最高"、
"今日视图显示 30 天的客户端小计"、"每根柱子的模型占比都一样"这类互相打脸的地方，
根因是同一份事实被写死了好几遍。

**视觉。** 深色为基准（对齐当前实现的观感），浅色并行一套；颜色语义收敛到
橙=金额与选中、蓝=活动量与时间、绿=可信、琥珀=需要注意、红=失败，模型另用一套低饱和分类色；
popover 内字号下限 10px、小组件内 9px；分段控件改成 macOS 的凹槽+浮起，
客户端用主色、时段降一级，两组过滤器不再视觉同权。

**两套外观各有一套语义色取值。** 语义只有上面那五档，但取值不是一套。`:root` 里的
橙/蓝/绿/琥珀/红是深色外观的取值，同时充当图形填充；浅色外观在
`[data-theme="light"]` 里另给一组更深的取值——同一支橙放到白底上只有 3:1，`--warn`
坐到自己的 tint 上更掉到 2:1。另有 `--accent-strong` 专门做"白字压在橙底上"的填充
（选中的客户端分段、主按钮）：`--accent` 本身太亮，白字在它上面只有 3.16:1，两套外观
都不达标。正文字色一律按 WCAG AA 4.5:1 取值，弱化靠 `--dim` 而不是 `opacity`——
透明度会把一个已经达标的颜色重新混回不达标。

改动任何颜色 token 后，两套外观都要重跑一遍无障碍自检（见下），不要只看截图：
对比度不足在截图上常常"看着还行"。

**中英可切。** 数字、货币、日期、相对时间一律走 `Intl`，不在字符串里写死 `$` 或 `en-US`。

## 需要 Go 侧补的数据

界面上凡是当前投影拿不到的，都带"待采集"标记，没有装作已经有数据：

1. **活动 / 工作流 / 工具**（会话 tab 里的三块）——活动分类、工具调用计数、首次编辑与迭代深度，
   `internal/usage/presentation.go` 里没有对应字段，需要新增一条解析 session 日志的采集管线。
2. **归因按时段分组**——`quality` 与 `pricing` 现在只在客户端 scope 下分组，不带 period 维度。
   界面按"两个筛选器作用于所有数据域"设计，落地需要投影补 period。
3. **会话按时段分组**——`sessions` 现在是"最近 N 条"，不随 period 变。

## 自检工具

```bash
# 布局：列出所有被裁切的容器，以及所有被 ellipsis 吃掉的一行文字（正常输出 NO OVERFLOW）
open 'http://127.0.0.1:4175/?surface=widgets&measure=1'
open 'http://127.0.0.1:4175/?state=schema&measure=1'

# 交互：模拟真实事件走一遍关键路径并断言（正常输出 ALL PASS）
open 'http://127.0.0.1:4175/?probe=1'

# 尺寸合同：逐条数出 ux/widget.md 的 size-as-depth 规格（正常输出 ALL PASS）
open 'http://127.0.0.1:4175/?surface=widgets&contract=1'
```

两个都只在带参数时运行。截图只能证明界面长什么样，证明不了点下去会怎样，
`probe` 补的是后者：筛选联动、图表悬停/钉住/键盘、服务商菜单与确认、提示条与健康详情、
信号详情进出、刷新失败与重试、右键与双击菜单、设置窗口的开关与菜单栏显示模式，
以及设置窗口的无障碍合同——四项偏好的解释文字是否真的通过 `aria-describedby` 成为控件的
description，登录项被拒后开关是否留在真实状态、失败行是否出现且带图标、是否只落在一个
live region 里、其余控件是否仍可用、以及失败行是否在下一次成功修改时清除而不是定时消失。
共 49 项断言，中英各跑一轮。

`aria-describedby` 与 live region 这两条只有查真实 accessibility tree 才算验到，DOM 属性
对不对不等于 accessibility tree 里有没有。`probe` 查的是 DOM，跨过这条线要用 CDP 的
`Accessibility.getFullAXTree` 读 `description` 与 `live`——改动 `Settings.jsx` 的语义属性后
按这个方式复核，不要只看属性写上去了。

`contract` 查的是 specimen 有没有兑现 `ux/widget.md:133-135` 的 size-as-depth 表：small 的
7 桶、medium 三期各带 cost 与 tokens 且柱子正好 20 根、轴跟着这 20 天、large 的 90 桶填充线
与三个 stat chip 且 peak 带日期，共 13 项断言，中英各跑一轮。它还查 chip 有没有被
`text-overflow` 吃掉——peak 的日期第一版就是这样 DOM 里有、屏幕上没有。

溢出量具原本只看容器有没有被裁，同样看不见这一类截断，所以 `schema-version-signal`
给它补了第二段：面板与设置窗口里凡是 `text-overflow: ellipsis` 的元素都逐个量一遍，
报 `TRUNCATED @<宽度>pt … short by <n>px`。它与 `contract` 的区别是覆盖面——
`contract` 只查 widget 的 chip，量具查所有面板文字，且带宽度维度。

`contract.js` 里的 7 / 20 / 90 是从文档另抄的一份，**不要**改成从 `Widgets.jsx` import
常量：共用一个常量时，把它改错会同时挪动渲染和期望，断言就永远为真。断言要能失败，
期望值就必须独立于被测代码。

第四项自检不在页面里，需要一个能跑 axe-core 的浏览器。改过颜色 token 后按下面这样
逐组跑，`.popover` 是 scope，`theme` 必须两套都跑：

```bash
agent-browser open 'http://127.0.0.1:4175/?theme=dark&lang=zh&state=normal&tab=usage'
agent-browser a11y --tags wcag2a,wcag2aa --selector .popover --json
```

完整一轮是 `theme`（dark/light）× `lang`（zh/en）× `state`（normal/empty/aged/
partial/unavailable）× `tab`（usage/breakdown/attribution/sessions）共 80 组，
`color-contrast` 应为 0 个节点。面板扫不到的子界面另跑：健康详情（点提示条）、
服务商菜单（点 `[data-provider-switch-entry]`）、信号详情（`tab=sessions&signal=workflow`）、
设置窗口（`settings=1`，scope 用 `.settings-window`）、`surface=widgets` 与
`surface=states`（scope 用 `.stage-body`）。确认层 `.dialog` 渲染在 `.popover`
之外，scoped 运行覆盖不到它，靠 `probe` 与手算覆盖。


## Antigravity 框架标本

在共享界面使用合成 Antigravity 数据。菜单栏通过 `?agy=confirmed&tab=quota`，
也可选 `tab=usage|sessions&client=antigravity`。Settings 使用
`?agy=confirmed&settings=1&settingsPane=quota` 或 `settingsPane=sessions`。
Widget 使用 `?surface=widgets&agy=confirmed&widgetClient=antigravity&agyUsage=antigravity`。
`agyUsage` 同时配置四个用量家族，`agy=legacy_usage` 模拟旧用量快照缺少 Antigravity。
额度的两个下拉框分别使用 `widgetClient`（默认 `codex`）与 `widgetSecondClient`（默认 `claude`，可选 `none`）。
Small、Medium 使用主槽，Large 过滤 `none` 后按槽位顺序去重。`agySelected` 模拟 Settings 的额度读取名单，默认三端均可读。
已配置槽位保留各自的读取状态。双块先等分，紧凑行放不下时可借用另一块的余量，裁减次窗时以 `+N` 标示省略窗口数。CLI 用
`?surface=cli&agyCli=pending-start` 进入，可选择各逐字符终端标本。
舞台可切换语言与外观，菜单栏固定 420 pt。CLI 界面可切换语言，终端内容保持英文。

以下检查仅在归档清单对应的候选运行。现行菜单栏用下节 T5 检查覆盖 Antigravity 确认态和失败保留态。

```bash
npm run build:single
node --test src/*.test.js
node tools/antigravity-specimens.mjs --check
```

命令对共享组件做几何、文字对比度和状态检查，绑定所用源码和生成图的 SHA-256。
手动动作、捕获、配置和身份均使用合成状态，不调用 `agy`、SQLite 或 App Group。
入口、用例和导出文件逐项列于
[标本 manifest](../docs/archive/topics/antigravity-support/ux/prototype/manifest.json)。
菜单栏图可为展示状态而展开滚动内容，Widget 标本画布采用 155×155、338×155、338×354。

## 菜单栏条件总览（v0.8.0 菜单栏改版）

菜单栏面板固定 420 pt。入口 `?surface=cases`：左侧按页列出全部条件，右侧是可以直接操作的那一页；`#<id>` 直达某个条件，`?case=<id>` 加上对应参数单独打开。
条件定义在 `src/menubarCases.js`，数据全部合成。旧条件 id 仍可打开。`reset-overlay` 在 460 px 视口检查 420 px 面板内的重置明细。

从本目录运行 `npm run check:menubar`，构建单文件并用 `--catalog --check` 核对本表、现行目录的全部 ID 和浏览器场景。
直接运行脚本时，旧的 `--check` 等同于 `--catalog --check`，可用 `--only` 筛选浏览器场景。
下列命令另核对[本专题七张标本](../docs/topics/menubar-popover-simplification/ux/menubar.md)。Health 详情单独启动浏览器比对。

```bash
npm run --offline build:single
node --test src/i18n.test.js src/quotaLayout.test.js
node tools/menubar-specimens.mjs --catalog --check --only '^reset-overlay$'
node tools/menubar-specimens.mjs --t5 --check --only '^t5-(?!health-en-light$)'
node tools/menubar-specimens.mjs --t5 --check --only '^t5-health-en-light$'
```

只用系统 Chrome（`CHROME` 可改路径），没有其他依赖。`panel` 图为了看全整页，收起节律、不滚动；`window` 图是真实高度。
图是 256 色 PNG，动画静止。会话与项目的统计时长只计所选周期内的部分，最近会话行与详情显示该会话的完整时长。
运行 `npm run specimens:menubar` 出图。所有出图模式默认创建新的临时目录并打印路径，可用 `--out` 指定新目录。

原生实现在 `apps/macos/AgentDeckApp/`，下表「Swift」列写出文件与类型。`header-money-board` 是四个金额条件的拼图，没有单独的原生画面。

### 裁决对应表

用户裁决日期均为 2026-11-30。`{a,b}` 表示展开成多个 id，下表列出现行条件。旧图保存在 `specimens/v080-menubar/`，仅在原候选使用旧版全量检查。

<!-- menubar-cases:start -->

| 裁决 | 理由 | 源码 | Swift | 条件 |
| --- | --- | --- | --- | --- |
| 菜单栏文字与全部金额只写 `$`、`≈$`、`—` 三种 | 菜单栏不放解释文字；原来的约等号已经够用 | `src/money.js`、`src/App.jsx` | `MenuBarMoney.swift`（PanelMoney）、`MenuBarViewModel.swift`（money、hero、menuBarText） | `header-money-{complete,partial,split,none,board}` |
| 顶栏按原型：两行客户端切换、只有图标的刷新、标题栏分隔线、主金额加 ⓘ、右侧 Token 与三个数 | 标签与金额固定两行，三格等高；刷新不需要写字 | `src/Popover.jsx` | `MenuBarSurfaceView.swift`（header、clientTabs、hero、PanelTabLayout） | `header-refresh-{refreshing,failed,storagefailed,recovered}` `header-{light,en,default,light-en}` |
| 说明文字一律悬停，停 1 秒出现（取代 0.8 秒） | 太快会在鼠标划过时乱跳 | `src/Hint.jsx` | `MenuBarHint.swift`（HintController、HintPlacement） | `header-hover-{money,scan}` |
| 失败才出警示横条；警告只在页脚健康图标上一个小点；扫描有标题栏下的细线，正常扫描与免告警的 LaunchServices 检查算通过 | 警示横条只留给要处理的事 | `src/Popover.jsx`、`src/ScanProgress.jsx` | `MenuBarViewModel.swift`（notices、healthAttention、showsScanLine）、`MenuBarSurfaceView.swift`（scanLine、footer） | `header-scan-line` `notice-{warning,scan-live,state-live,legacy,ownerunknown,extensionstale,discoveryfailed,syncincomplete,combined,schema,refresh-failed}` |
| 后台扫描且「全部」范围尚未发布 7 天或 30 天窗口时，细线下显示整理说明，计数同一行。待发布的历史窗口只显示周期。覆盖未完成而暂缓发布零值时，今日也显示中性等待提示与「—」金额，并保留日期 | 完整发布后，无数据的客户端沿用自身的不可用提示。两域都必须结束，计数取完成比例较低的一域 | `src/Popover.jsx`、`src/ScanProgress.jsx`、`src/ServingSnapshot.jsx`、`src/i18n.js` | `MenuBarViewModel.swift`（historyPreparationText、panelIsPreparingHistory、scanProgressFraction）、`MenuBarSurfaceView.swift` | `history-preparation-{zh,zh-30,en,unknown,independent,picker,failed,ready,ready-all-empty,narrow-client-empty,withheld-today}` |
| 额度页去掉与页签同名的标题，账号关联改图标加悬停 | 同一句话不说两遍 | `src/Popover.jsx` | `MenuBarPanelViews.swift`（QuotaPanelView、QuotaIdentityView、AssociationMark） | `quota-{unifiedreal,bothofficial,codexplus,claudelocalconfirmed,claudelocalunconfirmed,claudelocalmanymodels,longplan}` `quota-{stale,parsefailed,claudelocalusagefailedretained,contextchanged,contextkeyreset,signedout,claudeapikey,neverprobed,readingoff}` `quota-hover-{assoc-codex,assoc-claude}` `quota-{light,en,light-en,first-read,refreshing}` |
| 重置弹框用面板底色与卡片，一条一卡，到期倒计时为主，3 天内警示色 | 系统灰弹框与面板不协调 | `src/Popover.jsx`、`src/styles.css` | `QuotaCredits.swift`（CreditsPlacement、CreditsFlyoutController、CreditsFlyoutView） | `reset-{right,left,overlay,light,en}` |
| 用量页：峰值合成一格；「调用」统一指模型调用，工具调用写全称 | 同一个数不画两处；「事件」说不清是什么 | `src/Popover.jsx`、`src/i18n.js` | `MenuBarViewModel.swift`（usagePanel）、`MenuBarPanelViews.swift`（TrendChart、UsagePanelView）、`MenuBarRows.swift`（StatGrid） | `usage-{all,codex,claude}-{today,7d,30d}` `usage-money-{partial,split,none}` `usage-{empty,unavailable,aged,schema,first-read,refreshing}` `usage-{light,en,default,light-en}` |
| 节律改名「节律」「一周作息」「近 90 天活跃」，两张图各一层可折叠外框和自己的图例，四格小字移到悬停 | 旧名要读说明才懂；外框把两张不同时间范围的图分开 | `src/Popover.jsx`（RhythmCard） | `MenuBarPanelViews.swift`（RhythmBlockView）、`MenuBarViewModel.swift`（buildRhythmBlock、rhythmTotals） | `usage-rhythm` `usage-rhythm-{light,collapsed}` `usage-hover-{active,busiest,quietest,peak-window,rhythm}` |
| 构成只有 Token，任何地方不出现金额；没有执行档卡 | 同一列金额在两页各画一遍，占比含义还不同 | `src/Breakdown.jsx`、`src/breakdownCases.js` | `MenuBarViewModel.swift`（breakdownPanel）、`MenuBarPanelViews.swift`（BreakdownPanelView、PanelRows） | `breakdown-{all,codex,claude}-{today,7d,30d}` `breakdown-models-{1,3,4,14,14-open,long,same,unknown}` `breakdown-{hover-model,focus-model,empty,missing,first-read,refreshing}` `breakdown-{light,en,light-en,scroll-end}` |
| Token 构成不再写「缓存写入计费」；悬停只说明已知的 1 小时部分；非零类别至少 5pt | 那句话不随数据变，没有信息；缓存读占 98% 时其余颜色会看不见 | `src/Breakdown.jsx`（TokenMix） | `MenuBarPanelViews.swift`（tokenMix）、`MenuBarRows.swift`（StackedBar） | `breakdown-mix-{even,no-write,io,tiny}` `breakdown-hover-write` |
| 客户端小计与模型卡同款进度条，固定 Codex、Claude，只在「全部」出现 | 一行文字看不出比例；只选一端时没有可比的 | `src/Breakdown.jsx` | `MenuBarViewModel.swift`（breakdownPanel.clientRows）、`MenuBarRows.swift`（PanelRow） | `breakdown-clients-{both,zero,hidden}` `breakdown-hover-client` |
| 模型颜色只按当前列表名次循环 | 固定色与循环色混用会让相邻两行同色 | `src/Breakdown.jsx`（ModelRows） | `MenuBarViewModel.swift`（modelRow 的 series 名次） | `breakdown-models-14-open` `attribution-models-14-open` |
| 归因只有金额：质量、按服务商、按模型、执行档、计价覆盖 | 归因回答「钱归到谁、归得准不准」 | `src/Attribution.jsx` | `MenuBarViewModel.swift`（attributionPanel）、`MenuBarPanelViews.swift`（AttributionPanelView） | `attribution-{all,codex,claude}-{today,7d,30d}` `attribution-quality-{all,mixed,none}` `attribution-models-{1,4,14,statuses,zero,partial,unknown}` `attribution-{hover-model,hover-partial,hover-none,focus-model,empty,missing,first-read,refreshing}` `attribution-{light,en,light-en,scroll-end}` |
| 按服务商：真实服务商，金额与占总金额的比例，条长按金额、条内按质量分段，明细在悬停；未知服务商最后 | 原来写可确定占比，与按模型的占比含义不同；小行让一家占三行 | `src/Attribution.jsx`（Provider） | `MenuBarViewModel.swift`（attributionPanel.providers）、`MenuBarRows.swift`（RowBarView） | `attribution-providers-{1,2,4,tiers,unknown,none}` `attribution-hover-{provider,unknown}` |
| 执行档多于一种才出现，放在按模型之后 | 几乎总是 100% 标准，没有信息 | `src/Attribution.jsx`（Tiers） | `MenuBarViewModel.swift`（executionTiers） | `attribution-tiers-{standard,fast,ultra,unknown}` |
| 计价覆盖移到最后，只在缺价时列模型名，最多 6 个可展开 | 完整是常态，不占版面 | `src/Attribution.jsx`（Coverage） | `MenuBarPanelViews.swift`（coverageCard、ChipFlow）、`MenuBarMoney.swift`（coverage） | `attribution-coverage-{100,one,many,many-open,none,zero}` |
| 会话页：统计三格、三张信号卡、按项目、最近；默认「工作」；五段说明收进一个图标 | 原来一眼都是文字 | `src/AuxiliarySessions.jsx` | `MenuBarPanelViews.swift`（SessionsPanelView、scopeBar、signalCards）、`SessionScopeController.swift`（sessionScopePanel、scopeHint） | `sessions-{work,auxiliary,all}-{today,7d,30d}` `sessions-{codex,claude}` `sessions-{hover-scope,hover-duration,durations,durations-none}` `sessions-{light,en,default,light-en,en-all,scroll-end}` |
| 没有「无项目」：归入 ChatGPT Work、后台、临时目录、主目录或「客户端 对话」 | 按用途归拢才看得懂 | `src/sessionProjects.js` | `DesktopCopy.swift`（projectLabel）、`MenuBarPanelViews.swift`（projectsCard、SessionProjectLine） | `sessions-projects-{1,6,9,9-open,15-open}` `sessions-{auxiliary-kinds,all-tags,hover-project,hover-project-long}` |
| 有标题时标题在前，项目移到第二行；超长标题悬停看全文；右键复制会话 ID | 标题比项目名更能认出会话 | `src/AuxiliarySessions.jsx`（SessionRow） | `SessionScopeController.swift`（sessionScopeRow）、`MenuBarPanelViews.swift`（SessionLine、ClippedHint） | `sessions-{titles,hover-title,copy-menu,focus-row}` |
| 详情只留分类、时长、最近活动、会话 ID 和复制修正命令；自动分类、原因、规则版本、覆盖版本改为「分类」行悬停；人工改过写「已修正」 | 版本号与原因是内部信息，平时不看 | `src/AuxiliarySessions.jsx`（SessionDetail） | `MenuBarPanelViews.swift`（SessionDetailView）、`SessionScopeController.swift`（SessionDetailModel） | `sessions-detail-{work,hover,auxiliary,untitled,corrected,corrected-hover,long,copied-id,copied-command,light,en}` |
| 点开会话只换「最近」卡的内容，卡头「‹ 最近」返回；只补滚到整张卡可见，返回恢复滚动位置与焦点 | 整页隐去会丢上下文 | `src/AuxiliarySessions.jsx` | `MenuBarPanelViews.swift`（recentCard、openDetail、closeDetail、PanelScroll） | `sessions-detail-{list,scroll-before,scroll-after}` |
| 会话提示条一行，重试在条内右侧；时间写本地「M月D日 HH:mm」，不写 UTC | 按钮单占一行，UTC 要换算 | `src/AuxiliarySessions.jsx`、`src/auxiliaryMenuTime.js` | `SessionScopeController.swift`（SessionScopeNotice、acceptsChoices）、`MenuBarPanelViews.swift`（noticeLine） | `sessions-{loading,failed,stale}` |
| 会话页其余状态 | 空、不可用、旧版本都不猜数字 | `src/AuxiliarySessions.jsx` | `SessionScopeController.swift`（unavailableScopePanel）、`MenuBarPanelViews.swift`（emptyCard） | `sessions-{empty-work,empty-auxiliary,empty-all,unavailable,legacy,default-unknown,first-read,refreshing}` |
| Provider 切换：顶部入口、原位确认和回到原面板 | 搜索 Provider 或凭据，固定当前路由，按目标资格显示选项和原因 | `src/Popover.jsx`、`src/ProviderSwitchPicker.jsx`、`src/providerSwitchPicker.js` | `MenuBarSurfaceView.swift`、`ProviderSwitchPickerView.swift`、`MenuBarViewModel.swift` | `provider-switch-{catalog,claude-targets,all,keys,no-match,no-routes,no-candidates,only-unavailable,schema,no-snapshot}` `provider-switch-confirm-420-{light,dark}-{zh,en}` `provider-switch-{progress,pending-readback,failed,indeterminate,indeterminate-read,accepted,readback-failed}` |
| [计价依据](../docs/archive/topics/codex-auto-review-pricing/ux/menubar.md)已随 PR #148 合入。真实 WidgetKit 中计价说明的显示待 RC 验收。按日期映射的模型在悬停里写计价模型、依据日期与适用渠道（渠道词表与次序、跨年写法、映射组按真实起点排列，见 `src/pricingBasis.js`）；同一映射组内按已计价、目标缺价、缺其他价格组件三分计数；单笔响应事实组写已证目标、依据为响应自身记录；实际模型未确认写原因，「其余调用」的原因只取没经映射的调用；身份已证实但目标没有价格与身份表、目录都不认得的标签分开写。映射行用夹具 F-PRICING-1 的合成标签 acme-route-alias、F-PRICING-3 的 relay-pool-alias、steady-alias 与架构夹具 A3-SPLIT 的 split-alias，生产条目 codex-auto-review 没有已证实区间；Widget 可信度的计价依据见 `?surface=widgets&widgetPricing=fixture|multi|complete|split|unproven`，大号便签折行放不下时按同一预算减行重排（属性 `[data-basis-rows]`） | 映射金额要能核对，未计价要说清为什么 | `src/Attribution.jsx`（ModelRows 悬停，原因码取 `hoverReasonCodes`）、`src/breakdownCases.js`（mapped、mappedNone、mappedMulti、mappedNoRate、mappedSplit、mappedFact）、`src/pricingBasis.js`（orderedMappings、groupCounts、hoverReasonCodes）、`src/i18n.js`（hintMappings、hintReasons） | `MenuBarViewModel.swift`（reasonCopies、attributionPanel） | `attribution-models-{mapped,unproven,mapped-multi}` `attribution-hover-{mapped,unproven,mapped-en,mapped-multi-en,mapped-full,mapped-no-rate,unknown-label,mapped-split,mapped-split-en,mapped-response-fact}` |
| [价目表时效](../docs/archive/topics/codex-auto-review-pricing/ux/menubar.md)已随 PR #148 合入。按用户 2026-12-08 的选择，在 CLI 显示提示并在健康页显示警告。健康页「价目表时效」一行：时效决定状态（超过 30 天或时刻缺失、晚于本机为警告，页脚点小点，不出横条），依据决定天数措辞（确切或下限），最近一次更新失败单独成段、不改变状态（时刻缺失或晚于本机时照实追加；失败记录没有时刻时写明没有时刻）；已发布快照读取时按行内依据时刻重判，与同一时刻重建一致 | 更新只能在终端执行，横条留给必须处理的事 | `src/healthRecovery.js`（由 `src/priceFreshnessHealth.js` 统一生成的十三个 price* 状态、HEALTH_DOT_ONLY）、`src/Popover.jsx`（recoveryDetail、HealthCopyAction）、`src/i18n.js`（healthNamedDetails） | `DesktopCopy.swift`（healthCheckNameKeys 与原因文案）、`MenuBarViewModel.swift`（healthAttention） | `notice-price-stale` `health-price-{stale,stale-failed,stale-unconfirmed,stale-crossed,current-failed,unverified-failed,time-missing,time-future,current,stale-en,time-missing-failed,time-future-failed,failed-no-time,one-day-en}` |
| 2026-12-13 裁定：健康页把正常检查收进一行「N 项检查正常」，默认收起（未通过的检查在前；价目表时效带失败段时留在外面；价格目录与价目表时效相邻）；原生健康页按原型补齐卡片、标题前警告图标、带边框的复制按钮与页脚长句 | 契约 cli-design.md 已要求折叠，原型补齐；原生向原型看齐 | `src/Popover.jsx`（HealthDetail、healthListSections、HealthCheckRow）、`src/styles.css`（.health-fold）、`src/i18n.js`（healthPassed） | `MenuBarSurfaceView.swift`（HealthDetailView、HealthCopyButton）、`DesktopCopy.swift`（healthSource） | `health-price-{time-missing,current,stale-en}` |
| 2026-12-14 裁定：健康页标题的警告图标只在有检查未通过时显示（检查行与页脚小点同一规则，正在扫描两处都不算；原生的快照备注只点亮页脚小点，不显示标题图标） | 全部检查通过时，警告图标会让人以为还有没处理的事 | `src/Popover.jsx`（HealthDetail）、`src/probe.js` | `MenuBarSurfaceView.swift`（HealthDetailView）、`MenuBarViewModel.swift`（HealthDetailModel.hasProblem） | `health-price-{current,current-failed,unverified-failed}` |
| 2026-12-14 裁定：原生健康页的外观改成原型的样子（状态字取色、无行首图标、无行尾展开箭头、返回按钮蓝、说明与页脚次级灰、行间与折叠行上方分隔线、字号与缩进） | 第三次原生验收评审列出六处与原型不一致 | 原型不改（`styles.css` 的 `.list-row`、`.detail-head`、`.detail-note`） | `MenuBarSurfaceView.swift`（HealthDetailView、HealthCheckListView、HealthCheckRowView） | 健康页各标本 |
| 英文计数文案在数量为 1 时用单数，中文不变 | 原型与原生都出现过 `1 calls`、`1 checks passed` | `src/i18n.js` 及其调用处 | `DesktopCopy.swift`、`Localizable.xcstrings`（应用与小组件） | 数量为 1 的标本 |

<!-- menubar-cases:end -->

Provider 切换标本使用共享菜单栏的顶部入口、合成选项和分开的写入回执与路由读回。
在原型目录运行 `npm run build:single`，再运行
`node tools/menubar-specimens.mjs --only '^provider-switch' --out <输出目录>`。

**小组件不变。** 这些裁决只作用于菜单栏面板。小组件没有经用户裁决，内容与布局和 `fce1f520` 一致，
包括构成小组件的「写缓存计费」和归因小组件的「成本仍然可见地不完整」。会话数与模型分布的样本也沿用改前的
（`src/data.js` 的 `widgetScope`），因此原型里小组件与面板的这两组示例数字不同；产品读的是同一份数据。

标本里的时间固定用数据日的时钟（截图不随时区变），产品里是本地时间。

## 扫描进度标本（snapshot-performance）

沿用共享原型，无独立 topic 页面或第二份产品原型。菜单栏入口 `?scan=waiting`；
CLI 入口 `?surface=cli&scan=waiting`。`scan` 可为 waiting、checking、importing、
usage-complete、statistics、completed、partial、failed；`prior=0` 为无旧快照。
菜单栏在有旧快照时只画标题栏下的细线，阶段与计数在悬停说明（`hint=scan`）里；没有旧快照或失败时仍画卡片。
语言、主题、420 pt 宽度沿用原舞台。CLI 另有 `scope=usage|session`（省略为 all）、
`mode=tty|pipe|quiet|json`、`cols=40|80`，均有对应舞台控件。

状态选择/下一阶段/播放是原型舞台控制，非产品功能。菜单栏按钮关闭前台后，
继续推进阶段再重开，可观察后台独立生命周期；完成前不显示新快照。CLI 的
scoped receipt 在选定域完成后冻结，后台后续阶段不会追加已退出前台的输出。
这里是模拟数据与 UI 标本，不运行真实扫描或 IPC。

加 `scanProbe=1` 运行可复现的扫描交互检查；结果在 `window.scanProbeResult`，
失败列表必须为空。不要与原有 `probe=1` 同时运行。当前菜单栏中英各 15 项，
CLI 中英各 11 项；另有 128 组布局/状态组合、浏览器 AX 和 scoped axe 证据。

设计与图像证据见
[CLI scan](../docs/topics/snapshot-performance/ux/cli-scan.md)、
[menu-bar scan](../docs/topics/snapshot-performance/ux/menubar-scan.md) 和
[specimen manifest](../docs/topics/snapshot-performance/ux/prototype/scan/manifest.json)。
原生辅助功能、真实进程生存期和性能验收仍由实现承担。

## 菜单栏刷新可信性标本（desktop-refresh）

Popover 页新增可见的 `刷新状态 / Refresh state` 舞台轴；它与 `state=` 和
`quota=` 正交，分别描述刷新尝试、用量数据与额度读取。`refresh` 可为 idle、
refreshing、failed、storageFailed、wake、recovered、firstFailure。舞台控制不是产品
UI，URL 参数用于稳定深链与自动化。

这组标本保留成功数据年龄，不用刷新尝试时间替换它；失败后继续显示旧数据并给出
Retry，首次失败不制造零值，App Group 写失败明确说明菜单栏已更新但 Widget 可能仍旧。
刷新按钮沿用图标化规则，但完整无障碍名称保留。普通刷新使用一个 polite、
atomic live region；已有 scan live region 出现时不重复播报。

设计、六张截图、浏览器检查与内容哈希见
[`ux/menubar-refresh.md`](../docs/topics/desktop-refresh/ux/menubar-refresh.md) 和
[`menubar-refresh/manifest.json`](../docs/topics/desktop-refresh/ux/prototype/menubar-refresh/manifest.json)。
架构通过后的 final-surface reconciliation 另加入中英两张 Settings 标本，验证周期刷新
说明改为「运行时约每分钟；关闭后启动与手动仍更新」，控件与布局不变。
这些是浏览器标本，不替代原生 VoiceOver、Dynamic Type、AppKit focus、真实睡眠恢复或
WidgetKit 调度验收。

## 健康诊断与恢复标本（health-recovery）

Popover 与 CLI 共用 `src/healthRecovery.js` 中的一份 resource/reason/action
模型。Popover 页新增可见的 `健康恢复 / Health recovery` 舞台轴；CLI 页新增
`recovery` 页签。`health=` 可为 baseline、stateLive、scanLive、legacy、
ownerUnknown、extensionStale、discoveryFailed、syncIncomplete、combined。

健康页在检查名旁显示受影响数量，在展开说明首行显示本地化原因，例如「扩展库存 1」和「陈旧的扩展库存」。过期天数、数据库版本和 Hook 丢弃数已经写入说明。
菜单栏只复制同步命令、诊断命令或不含破坏命令的安全前置步骤，从不在原型中执行恢复。
CLI text 仍是单一英文逐字符输出；JSON 面板只展示设计已冻结的必需字段，最终容器仍由
architecture 决定。语言开关只改变原型舞台与菜单栏。两端由同一稳定 token
模型驱动，因此 `lock_live`、`extension_stale_inventory`、
`extension_fingerprint_update_failed` 与 `action_kind` 不得各自翻译或重命名。

加 `healthProbe=1` 运行健康恢复交互检查。Popover probe 逐态进入 Health、核对 reason、
数量角标、本地化说明、安全动作数量、复制反馈与返回路径；CLI probe 逐态核对 text、required JSON fields 与共享 reason。
结果写入 `window.healthRecoveryProbeResult`，失败列表必须为空。不要与 `probe=1` 或
`scanProbe=1` 同时运行。

设计、截图、浏览器检查和内容哈希见
[`ux/menubar-health-recovery.md`](../docs/topics/health-recovery/ux/menubar-health-recovery.md)。
这些浏览器 specimen 不证明原生 VoiceOver、Dynamic Type、AppKit pasteboard、真实锁生命周期
或 SQLite transaction 行为；后续实现验收必须分别覆盖。

## Widget 刷新可信性标本（desktop-refresh）

Widgets 页新增 `小组件刷新 / Widget refresh` 舞台轴，与用量、额度和菜单栏刷新状态
独立。它覆盖新鲜、老化、过期、host 缺席、发布有/无变化、四类读取失败与恢复。
舞台标签不是产品 chip；host 缺席与无变化不会进入 Widget 卡片文案。

所有五种 kind × 三种 size 继续使用同一 frame。可读数据只更新真实 footer 年龄；
quota 保持最旧 observation 的独立时钟。missing、container unavailable、read/decode
failure、unsupported schema 在 15 张卡片上都替换数据，不显示零值或旧值。

设计、九张截图、浏览器检查与内容哈希见
[`ux/widget-refresh.md`](../docs/topics/desktop-refresh/ux/widget-refresh.md) 和
[`widget-refresh/manifest.json`](../docs/topics/desktop-refresh/ux/prototype/widget-refresh/manifest.json)。
浏览器标本不证明 WidgetKit 真实调度、原生 Dynamic Type/VoiceOver、App Group 故障注入
或真实睡眠恢复。

### Widget 成本说明对比度回归

该探针仅在开发服务器启用，不进入普通构建或单文件导出。开发服务器启动后，打开 `?surface=widgets&theme=light&lang=en&widgetContrast=1`
（再以 `theme=dark` 运行）。页面底部 `#widget-contrast-out` 输出固定
axe-core 4.12.1 的 scoped `color-contrast` 结果；缺失说明、未完成检查和
违规都返回 `FAIL`。测试仅覆盖 `.w-note > small`，不代表整个页面无障碍通过。
使用 `widgetRefresh=fresh|aging|old|hostAbsent|unchanged|changed|recovered`
逐个验证可读数据态。原生 Increase Contrast 另行验收，浏览器结果不替代它。

## 辅助会话 CLI 框架标本（auxiliary-session-classification）

共享 CLI surface 新增 `auxiliary` 页签：`?surface=cli&auxiliary=work`。
Scenario 控件包含三范围、空态、unknown、详情、覆盖/撤销、partial/stale、加载、
错误与只读浏览器；Columns 控件为 40/48/80/120。CLI 文本为英文，数据均为合成。
标本不执行命令，JSON 区为待架构供应的字段需求而非冻结 wire。
全屏场景增加 Rows（8/10/24/40）与 Selected row（1/8/12）舞台轴，URL 为 auxRows/auxSelected；
列数低于 48 或行数低于 10 自动显示尺寸拒绝；有效全屏固定行预算并保持选中行和退出帮助可见。
usage 扫描标本保留 stderr progress、signals scan_incomplete 和 stats --no-scan 的区别。
设计见 [ux/cli.md](../docs/archive/topics/auxiliary-session-classification/ux/cli.md)。

## 辅助会话菜单栏框架标本（auxiliary-session-classification）

会话页默认场景是 `everyday`（`?tab=sessions`，`auxDefault=work|auxiliary|all` 选默认范围，默认「工作」）：
统计三格、三张信号卡、「按项目」、「最近」。行有标题时标题在前、项目移到第二行；没有项目的归入「Codex 对话」「Claude 对话」等组
（`src/sessionProjects.js`）。辅助会话按来源自动归类，只在「全部」范围带小标签。点开一行只换「最近」卡的内容：卡头变「‹ 最近」，
点它或 Esc 返回；分类怎么来的在「分类」行的悬停里。会话 ID 在详情里，列表行右键可复制。
条件标本在 `src/sessionCases.js`，`auxMenu=<条件>`；`auxData=everyday` 让 loading、failed、stale 用日常那批会话。

契约标本入口 `?tab=sessions&auxMenu=normal`，舞台选择 normal、empty、unknown、
partial、stale、loading、failed、unavailable、override；沿用中英、深浅、420 pt、client/period。
`auxDefault=work|auxiliary|all` 模拟已保存默认；窗口内三范围为临时选择，重开恢复默认。
来源详情只读，复制修正命令不执行命令。failed 的重试仅模拟成功发布；全部数据为合成。
设计和标本证据见 [ux/menubar.md](../docs/archive/topics/auxiliary-session-classification/ux/menubar.md)。
构建/preview 后，独立 agent-browser 会话可使用
`agent-browser eval "$(cat prototype/tools/check-auxiliary-menubar.js)"` 检查范围与交互；
该脚本在初始 work、all clients、today、会话 tab 上运行，不证明真实查询/原生辅助功能。

## 辅助会话 Settings 标本（2026-11-07 重新设计）

入口 `?settings=1&settingsPane=sessions&auxSettings=normal&auxMenu=normal&tab=sessions`。设置窗口默认按工具栏分页
（通用、会话、实时用量、额度），「会话」是独立一页；窗口沿用 460 pt；「管理…」打开「手动分类」sheet。舞台控件排在窗口上方（不再浮盖窗口），
Settings scenario 可选 normal、loading、loadFailed、saving、saveFailed、saveUnknown、receiptMissing、
conflict、pending、replayed、permissionWarning、三种 source* 与三种 codex*。窗口关着时有 Open settings；
Complete pending 只模拟后台完成。该参数下不显示遥测舞台控件。
持久值和在途操作保存在页面的 App 模型里，窗口草稿可以丢弃；刷新页面会重置合成数据，不写真实设置。
查询样例为 codex/task-01、claude/old-01、claude/maint-1；codex/archived-1 是未匹配的覆盖。
设计见 [ux/settings.md](../docs/archive/topics/auxiliary-session-classification/ux/settings.md)。
检查脚本 `prototype/tools/check-auxiliary-settings.js` 从上述 normal 入口运行（分页窗口每组 121 项），
模型合同检查为 `node prototype/tools/check-auxiliary-settings-final.mjs`。

分页由用户 2026-11-07 提出，2026-11-08 定为默认。四页依次是通用、会话、实时用量、额度；`settingsPane`
指定初始页（缺省为通用），同一页面内关窗再开会回到上次停留的页。「会话」页只在带 `auxSettings` 参数时出现。
`settingsTabs=0` 只用于对照旧的单页长列表，不是产品状态；同一检查脚本在长列表下少跑 8 项分页检查（每组 113 项）。
scan-performance 的两个历史检查脚本（`scan-performance-repair-check.mjs`、`scan-performance-otel-linkage.mjs`）
验证的是长列表，因此固定带 `settingsTabs=0`。
切页只隐藏非当前页、不卸载，各组状态在切页往返后保留；`prototype/tools/check-settings-pane-lifecycle.js`
从 `?settings=1&settingsPane=live` 运行，分别加无参数、`codexWrite=refused`、`codexRestore=incomplete`、`codexExporter=other`
四种 Codex 标本（每组共 43 项）。

## 辅助会话 Widget 框架标本

Widgets surface 增加 `?surface=widgets&auxWidget=normal`，仅聚焦现有 Magnitude 三尺寸；
不传参数仍展示五种 Widget。State 支持 normal/empty/unknown/partial/legacy/defaultUnknown/pending/stale；
Published scope（`awScope`）与 Saved default（`awDefault`）独立，保存默认不会重标旧快照。
沿用 widgetRefresh 的 missing/containerUnavailable/readFailed/unsupported，全局读取失败优先。
设计见 [ux/widget.md](../docs/archive/topics/auxiliary-session-classification/ux/widget.md)；
`prototype/tools/check-auxiliary-widget.js` 校验三范围聚合、价格不变、尺寸边界及 7/20 桶结构。
所有新增数据仅为聚合合成值，不模拟真实 WidgetKit 调度或 App Group IO。

CLI auxiliary 的 final-surface 候选已按架构同步：新增 core 覆盖独立撤销、请求回执/冲突、
持久默认与来源管理；JSON 面板按所选场景展示实际 envelope 示例，未配置场景明确展示兼容默认示例。
clear 的分类为 not_queried，不伪造自动结果；saveUnknown 指向 --request 读回。
`node prototype/tools/check-auxiliary-cli-final.mjs` 核对 JSON/回执与未变的全屏帧合同。

菜单栏 auxiliary final-surface 新增 legacy/defaultUnknown/sourceUnavailable/inputMismatch 舞台状态。
前两态无分类数量；后两态保留 unknown 及有效用户覆盖。来源详情使用明确 --id 和逐参数引用的只读命令，
规则缺失显示 unavailable，全部时长缺失显示 —。成功时间直接格式化呈现模型 generated_at。
`prototype/tools/check-auxiliary-menubar.js` 包含最终状态和原框架生命周期检查；不代表真实请求竞态或 native 验收。

Settings auxiliary final-surface 使用独立目标 revision 与 request receipt：clear 先显示 not_queried，
独立 Find/Read current classification 才更新分类；receiptMissing 保持未知，replayed 保留较新覆盖。
新增来源三态与 permissionWarning；来源定位仍仅 CLI 管理，不在窗口展示数据根。
`node prototype/tools/check-auxiliary-settings-final.mjs` 检查内存模型合同；浏览器脚本覆盖最终窗口交互。
这不执行实际源访问、SQLite、请求发送或 Widget 发布。

### Auxiliary Widget final-surface candidate

`?surface=widgets&auxWidget=normal` 仍为唯一 Widget 标本入口。新增 malformed、selectionMismatch、
unknownScope 使用同一 unavailable 行；summary decoder 只验证合成聚合，不读真实 App Group。
`node prototype/tools/check-auxiliary-widget-final.mjs` 检查字段完整性、窗口匹配、计数边界和分区。
既有浏览器脚本扩展为 11 状态；最终设计与证据见 auxiliary-session-classification/ux/widget.md。

## scan-performance Round 1 修复标本

`?serving=mixed&tab=usage`：today usage已准备、会话/项目未知、7d未准备、30d仅部分；
舞台发布保留client/period/panel。`?serving=rebuilding&settings=1&telemetry=unknown`：
接收开关默认off，启用后状态未知，不从静默推出未配置/断连。
`?surface=cli&engine=stored_partial` / `engine=telemetry_unknown`：覆盖stored-only部分来源与未知producer。
CLI标本公共envelope及JSON错误stderr已修正。合成检查为`tools/scan-performance-repair-check.mjs`，
只做文案/状态/交互，不测浏览器性能，不代表native/provider运行验收。

## 安装状态所有权标本（installed-state-ownership）

CLI 页新增 `ownership` 页签，入口为 `?surface=cli&ownership=<state>`。数据来自 `src/ownership.js`，共 13 个状态：

- 未安装提示：`notice`；
- 普通拒绝：`refused_state`、`refused_client_config`、`revoked`；
- doctor：`doctor_installed`、`doctor_not_installed`、`doctor_formula_unclaimed`、`doctor_refused`、`doctor_command_owner`；
- 认领：`claim_ok`、`claim_owned_by_other`、`claim_owner_running`、`claim_not_current_keg`。

每个状态都分开展示 stderr、stdout、退出码和 `--format json`。text 是单一英文的逐字符输出，doctor 部分沿用 `renderDoctorText` 的 `status/mode/warnings/errors` 头部和 `name: status (code)` 行格式；与本主题无关的现有检查做了省略。JSON 中不出现任何路径。

结构检查为 `node tools/installed-state-ownership-check.mjs`，检查内容包括：

- 状态集合完整；
- envelope 字段齐全，JSON 中没有路径；
- 退出码与 error 的有无一致，错误首行的格式正确；
- doctor 文本中包含每个检查对应的行，`installation` 排在第一个；
- doctor 报告是否为部分报告，由 `state` 检查的短路原因决定：`state_missing`（现有的缺失目录短路）和 `state_ownership_refused` 两种是部分报告，各自以对应的 `checks_skipped:` 行结尾；其余是完整报告，不出现 `checks_skipped`。

这些标本只证明文案、行序、字段、退出码以及输出位置（stdout 或 stderr），不证明守卫、所有权锁、回执或任何运行时行为。设计说明见 [`ux/cli.md`](../docs/archive/topics/installed-state-ownership/ux/cli.md)。

## 小组件可读性对照（macos-widget-readability）

`?surface=widget-readability`（导航里的「小组件对照 / Widget compare」）把现行与候选画法
放在同一份合成发布、范围、时段与画布上逐对对照。左侧调用现行组件，候选样式在
`.rd` 之内。超大号、模拟配置和独立状态标本标成「仅候选标本」。

| 参数 | 取值 |
| --- | --- |
| `rdCase` | `all`（默认）、`quota-daily`、`quota-counts`、`quota-states`、`quota-identity`、`quota-freshness`、`quota-tiny`、`quota-xl`、`quota-config`、`compare`、`compare-vs-large`、`usage`、`usage-partial`、`usage-edge`、`usage-unavailable` |
| `rdMono=1` | 单色呈现的网页模拟（只去色相） |
| `rdQuota` | 超大号额度样本含 `daily`、`codexTwo`、`codexReported`、`claudeTwo`、`agyNoSource`、`readingTimes`、`readingTimeFallback`、`readingTimeUnknown`、`healthy`、`mixed`、`owner`、`assoc`、`both`、`worst`、`single`、`tiny`、`ladder` |
| `rdPreset`、`rdPrimary`、`rdSecondary` | 模拟编辑器的起始配置含 `fresh`、`missingSecondary`、`xlMissingPrimary`、`xlMissingSecondary`、`savedPair`、`legacyNone`、`nonePrimary`、`duplicate`、`unknownPrimary`、`unknownPrimaryClaude`、`unknownSecondary`。可用后两个参数覆盖起始值 |
| `rdCompare` | 客户端对比样本含 `full`、`oneUnavailable`、`trueZero`、`money`、`publishedAmounts`、`pricingUnavailable`、`oldSnapshot`、`mixedToday`、`tinyCoverage`、`stale`、`readFailed` |
| `rdAudit=1` | 页面底部输出量测结果（字号、出框、条的像素与对比度） |

`lang`、`theme` 沿用舞台参数。对照页就地选择含 Antigravity 的三端发布，显式
`agy=legacy_usage` 使用两端发布。离开对照页时，导航保留普通 Widgets 参数并移除
`rd*` 实验参数。

`rdPreset=missingSecondary` 表示旧大号实返空副端。打开、关闭或重载时仍显示原主端。模拟编辑器点「保存」才将改选写入对照页地址，之后重载可复核。新卡 `fresh` 使用 Codex/Claude 默认值。

在 `rdCase=quota-config` 下可用 `rdPreset=xlMissingPrimary` 或 `rdPreset=xlMissingSecondary` 分别观察 XL 的空主槽和空副槽。`fresh` 和 `savedPair` 显示新卡默认与明确保存的配置。各标本共用编辑器的打开、保存和重载方式。

```sh
npm run specimens:widget-readability   # 构建、出图、写 checks.json 与 manifest.json
npm run check:widget-readability       # 构建、跑纯逻辑测试、只检查不写文件
node tools/widget-readability.mjs --only '^xl-' --out /tmp/shots   # 只跑匹配条目并保存其全部截图
```

默认生成文件写入仓库根目录下的 `output/widget-readability/`。使用 `--out <目录>` 可指定输出位置并保存所选条目的全部截图。

版式的数字在 `src/readability.js` 的 `METRICS`，CSS 用同一组数，检查工具会核对端块的
计划高度与实际渲染高度。设计与量测结论见
[`ux/widget.md`](../docs/archive/topics/macos-widget-readability/ux/widget.md)。
用[归档校验清单](../docs/archive/topics/macos-widget-readability/ux/prototype/widget.sha256)核对现存的截图和检查结果。
[原始清单](https://github.com/kitdine/agent-deck/blob/5cc9a67d42442e6abfc4de8d15ca383028a0759e/docs/topics/macos-widget-readability/ux/prototype/widget/manifest.json)
的源码和标本路径均以提交 `5cc9a67d` 为准。

这是 Chrome 对网页原型的渲染。它不证明 macOS 原生字体度量、WidgetKit 画布与系统边距、
真实系统编辑器、已放置小组件的升级、VoiceOver 或系统的单色与淡化呈现；超大号画布
（584 × 330）是按两个中号加间距估出的近似值。

## OpenCode 小组件用量卡标本

`?surface=widgets&oc=current` 和 `?surface=widget-readability&oc=current` 画 OpenCode 的十二张用量卡与特大对比；
`oc=legacy|zero` 切换旧发布与真零。`?surface=widget-cards&oc=current` 逐卡列出页脚时间、缺失、计价缺口、
观测时间、对账计数和会话行等状态，`card=<id>` 只画一张。状态清单在 `src/opencodeWidgetCases.js`，
页脚与附加行文案在 `src/widgetUsageCopy.js`。清单里的画法用户 2026-12-31 已定稿，未采用的画法已从原型移除。

这些标本使用 CI 测量用的画布（155 / 338，四周 16），不是对照板的 148 / 286。

```sh
npm run build:single
node tools/opencode-registry.mjs                             # 核对登记图的哈希，不开浏览器
node tools/opencode-specimens.mjs --check                    # 全部 OpenCode 标本，只检查
node tools/opencode-specimens.mjs --only '^(widgets|compare)$'   # 只重写匹配的登记图
node tools/opencode-widget-cards.mjs --check                 # 量每张卡的余量和文字宽度
node tools/opencode-widget-cards.mjs --out <目录>            # 每张卡一个 PNG，另写 fit.json
node tools/opencode-widget-cards.mjs --images-only --out ../docs/topics/opencode-support/ux/prototype/widget-cards   # 重写登记图
```

`opencode-widget-cards` 要求余量不小于 3、没有文字超宽、内容不出卡片，并核对不画出来、只读出的内容：
小、中号在读数或读不到的原因后面读出的对账计数，以及大号可信度合成一行的服务商金额；另按数据核对量级该不该画走势。
它量的是 Chrome 排版，不证明原生字体度量、WidgetKit 画布或系统边距。两个工具的 `--check` 和重写总览图之后都会核对登记图：
设计文档里每张图登记一次，登记的 blob 与文件相同。总览图连续截图会有一两个描边像素来回变，与已有的图相同一次就保留原图。
版式与文案见
[`ux/widget.md`](../docs/topics/opencode-support/ux/widget.md#用量卡的版式与文案)。

## 应用更新标本

自动更新（v0.11.0 T6）采用 Sparkle 的标准窗口，原型只画 AgentDeck 自己的两处：菜单栏右键菜单的更新项（右键菜单栏图标，`?appUpdate=on|available|checking`），以及设置「通用」页的「应用更新」组（`?settings=1&appUpdate=on|off|auto|checking&serving=disk`）。不带 `appUpdate` 参数时两处都不出现，对应没有更新器的本地构建。

```sh
npm --prefix prototype run --offline build:single
node --test prototype/src/appUpdate.test.js
node prototype/tools/auto-update-specimens.mjs --check
```

省略 `--check` 只更新 `specimens/auto-update/`。查询参数及每张 PNG 的 Git blob 见 [manifest.json](specimens/auto-update/manifest.json)。
