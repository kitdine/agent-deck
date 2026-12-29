---
status: active
created: 2026-12-19
updated: 2026-12-20
---

# 自动更新 — 桌面界面

AgentDeck 只设计两处自己的界面：菜单栏图标右键菜单里的更新项，以及设置「通用」页的「应用更新」组。检查、首次询问、发现新版、下载进度、安装与重启、错误提示一律使用 Sparkle 2 的标准窗口和它内置的简中与英文本地化，原型不仿画，按原生实物验收。两处界面只在带 Sparkle feed 的官方发布构建中出现（见 [架构](../architecture.md#sparkle-集成)）。

## 菜单栏右键菜单

在现有菜单（显示内容 › / 设置… / 关于 AgentDeck / 退出）中，「设置…」之后、「关于 AgentDeck」之前插入一项。popover 不变，与 T5 精简后的底栏无关。

| 状态 | 简中 / English | 行为 |
| --- | --- | --- |
| 通常 | 检查更新… / Check for Updates… | 激活应用并执行 Sparkle 手动检查；`SPUUpdater.canCheckForUpdates` 为假（检查进行中）时禁用 |
| 后台已发现更新、尚未在前台显示 | 有可用更新… / Update Available… | 同上；Sparkle 此时 `canCheckForUpdates` 为真，点击把已找到的更新窗口带到前台。用户看到更新窗口或本次更新会话结束后，复原为「检查更新…」 |

第二行对应 Sparkle gentle reminder：定时检查发现更新时，若不在启动后的即时焦点窗口内，Sparkle 不抢焦点，由菜单项提示。不另加通知、Dock 图标或菜单栏角标。

「检查更新…」（菜单项与设置按钮）在自动检查关闭、首次询问尚未弹出或已被拒绝时也可用。此时点击就是对这一次检查的同意：只发起这一次检查，用户在随后的标准窗口中选择安装时才下载更新包。它不改变自动检查开关，也不算同意后续自动检查；首次询问若尚未弹出，第二次启动时照常出现（[需求 C1](../requirements.md#需要变更的现行规则与契约)）。若首次询问窗口或某个更新窗口已经显示，点击只按 Sparkle 标准行为把该窗口带到前台，不发起新的请求（[`SPUUpdater.m` 725–734 行](https://github.com/sparkle-project/Sparkle/blob/2.11.0/Sparkle/SPUUpdater.m#L725-L734)）。

## 设置「通用」页：应用更新

位于「菜单栏」组之后，沿用同页的分组标题、开关行与按钮样式。组名「应用更新」与现有的「自动更新本地数据」区分。

| 元素 | 简中 | English | 数据 |
| --- | --- | --- | --- |
| 组标题 | 应用更新 | App Updates | 无 |
| 开关 1 | 自动检查更新 | Automatically check for updates | Sparkle 的自动检查设置 |
| 开关 1 说明 | 每天向 GitHub 检查一次新的正式版。请求不含本机用量或账号数据。 | Checks GitHub for a new release once a day. Requests contain no usage or account data. | 无 |
| 开关 2 | 自动下载并安装 | Automatically download and install | Sparkle 的 `automaticallyDownloadsUpdates` 有效值；开关 1 关闭时显示为关且禁用，重开开关 1 时恢复 Sparkle 保留的原偏好（无需另存 AgentDeck 偏好） |
| 开关 2 说明 | 下载新版本，在退出 AgentDeck 时安装。 | Downloads new versions and installs them when AgentDeck quits. | 无 |
| 版本行 | 当前版本 0.11.0 | Version 0.11.0 | 应用的显示版本 |
| 上次检查 | 上次检查：今天 14:02；从未检查时为「尚未检查」 | Last checked: Today at 14:02; otherwise “Not checked yet” | Sparkle 记录的上次检查时间，按本地日期与时间格式显示 |
| 按钮 | 检查更新… | Check for Updates… | 与菜单项相同；`canCheckForUpdates` 为假（检查进行中）时禁用 |

开关的初值来自 Sparkle：首次安装时自动检查为关；若用户此前未在设置中作答，第二次启动时 Sparkle 标准窗口询问一次，用户的回答会反映到开关 1。两个开关直接绑定 Sparkle 的 `SPUUpdater` 属性，任何一边修改，另一边随即一致；关闭开关 1 时，Sparkle 将 `automaticallyDownloadsUpdates` 的有效值重算为关并保留底层 `SUAutomaticallyUpdate` 偏好，因此开关 2 显示为关且禁用，重新开启开关 1 时恢复原偏好。设置组不显示最新版本号、下载进度或错误，这些只在 Sparkle 窗口里出现。

## 标本

图片来自共享原型（`?appUpdate=on|off|auto|available|checking`，设置加 `settings=1&serving=disk`），以 2 倍像素出图。清单与参数见 [manifest.json](../../../../prototype/specimens/auto-update/manifest.json)。

| 标本 | 证明的内容 | Git blob |
| --- | --- | --- |
| [英文浅色菜单](../../../../prototype/specimens/auto-update/menu-check-en-light.png) | 更新项位于「设置…」与「关于」之间 | `4c741d0170d0c2c5e65db92f6ad35a88bb1677e8` |
| [中文深色菜单](../../../../prototype/specimens/auto-update/menu-check-zh-dark.png) | 同上，中文与深色 | `8820f9c7cd29d448965e7b0261c3659f0d6679f5` |
| [英文深色有可用更新](../../../../prototype/specimens/auto-update/menu-available-en-dark.png) | gentle reminder 下的标题且可点击 | `766840751265ff3f8c013d393835f8c851574462` |
| [中文浅色有可用更新](../../../../prototype/specimens/auto-update/menu-available-zh-light.png) | 同上，中文 | `d3010d0ad08fb637d87ddd6a161019dda097fe9f` |
| [英文浅色菜单检查中](../../../../prototype/specimens/auto-update/menu-checking-en-light.png) | `canCheckForUpdates` 为假时菜单项禁用 | `12651b158ac535cd2ba46baf519a54e8ce6ed6f0` |
| [中文深色菜单检查中](../../../../prototype/specimens/auto-update/menu-checking-zh-dark.png) | 同上，中文与深色 | `66123df17052fa5fe7c698f8f79a3ce86bd5f796` |
| [英文浅色设置](../../../../prototype/specimens/auto-update/settings-on-en-light.png) | 自动检查开、自动安装关、上次检查时间；组位于菜单栏组之后 | `3d2c9ad76e5bfe78ada62e0f8ba579f756f5a7a2` |
| [中文深色设置](../../../../prototype/specimens/auto-update/settings-on-zh-dark.png) | 同上，中文与深色 | `017618ccb4055bbc7fec9f23f4ad1b7e11b2a26d` |
| [英文深色检查关闭](../../../../prototype/specimens/auto-update/settings-off-en-dark.png) | 首次安装的默认：自动检查关，自动安装显示为关且禁用，尚未检查；检查按钮可用，用于单次手动检查 | `556f60cd363d561850da5f479e136fe2d92643a1` |
| [中文浅色检查关闭](../../../../prototype/specimens/auto-update/settings-off-zh-light.png) | 同上，中文 | `f8e7fc8ae33fc52037e8730401c86eb72bc5ab8e` |
| [英文浅色全自动](../../../../prototype/specimens/auto-update/settings-auto-en-light.png) | 两个开关都开（脚本另断言开→关→开切换下自动安装显示关并恢复原偏好） | `331c1f24d0158ff5c948a6db05e4da056259ce43` |
| [英文浅色设置检查中](../../../../prototype/specimens/auto-update/settings-checking-en-light.png) | `canCheckForUpdates` 为假时设置按钮禁用 | `a8f12eb315e74bb9727f7596618c0640ed6031a3` |
| [中文深色设置检查中](../../../../prototype/specimens/auto-update/settings-checking-zh-dark.png) | 同上，中文与深色 | `bb2f7f89f6d54b8c334a1110d55c5aa1ce741971` |

标本只证明层级、位置、双语文案、禁用关系和窄宽度下的换行。原生字体与几何、Sparkle 窗口、首次询问的时机、菜单项在真实 gentle reminder 回调下的切换，留待原生验收（[tasks.md](../tasks.md)）。

```sh
npm --prefix prototype run --offline build:single
node --test prototype/src/appUpdate.test.js
node prototype/tools/auto-update-specimens.mjs --check
```

标本脚本只收尾自己启动的 Chrome 进程组，各步都有时限。退出码：0 表示全部通过；1 表示渲染或比对失败；2 表示截图都已通过、只有浏览器收尾失败。
