---
status: active
created: 2026-12-19
updated: 2026-12-19
---

# 菜单栏 Popover 交互设计

## 基线与设计差量

最终 UX 供独立复评。复用共享原型中的品牌、顶部 Provider、返回按钮、反馈提示与 Health。历史基线为 `24b081e1ee789595abe661b077a5c3151a28bf27`，旧底栏和旧宽度仅用于理解改动来源。 [旧 Health 提示](../../../../prototype/specimens/v080-menubar/notice-combined.png) · [获选切换交互](../../../archive/topics/menubar-provider-switch-ux/ux/menubar.md#获选标本)

固定 420 pt 与去掉摘要后的布局以本轮渲染为准。原型复用菜单栏现有合成数据及交互，不另建原型。共享入口见 [产品原型](../../../../prototype/README.md)。

## 同一窗口内的布局

- 固定 420 pt，沿用 420 pt 顶栏，从品牌、数据时间、Provider 到刷新。保留原有字体、间距、刷新重试尺寸和全宽标签。数据面板保持客户与期间筛选、额度、用量、构成、归因和会话的原有层级和滚动。
- 主面板底部只留下既有右下心电图标。保留同一控件位置、命中范围、横向边界、注意点和选中态。移除摘要文字、提示和它与图标之间的竖线。左侧无占位或点击动作。用原 420 pt 的底部边界托住图标，沿用主面板和运行状况详情的布局；Provider 切换页仍占用同一窗口内的整个内容区。
- Provider 按钮打开原搜索页。保留按客户端查看当前服务商及连接方式、候选分组、原位展开、不可用原因、确认、取消、重试和读回。点击返回恢复原面板、客户端、期间、运行状况状态和滚动位置。长服务商与凭据在列表中按现有规则省略并保留悬停全文，确认与失败详情允许长无空格名称完整换行，动作按钮始终可见或可纵向滚动到达。
- 点击右下图标或现有运行状况提示打开详情，保留原因、影响、可用恢复动作及「返回」。详情回到原面板，不制造新状态。上线前核对健康、有事项需查看、旧版本提示、无数据和读失败时的入口；在首次加载中仍按现有可用性显示。
- 额度卡使用现有提示、剩余量、时间与名称省略规则。长计划名或窗口名优先让读数与时间可见，源信息仍能在既有提示内读到。不同账号、旧读数和整区不可用按额度专题给出的状态展示。清理底栏不删除额度卡底部的身份区或额度明细的飞出层。

## 文案与数据需求

| 元素 | 简中 / English | 需要的数据 |
| --- | --- | --- |
| 顶部服务商入口与选择页 | Provider / Provider，切换 Provider / Switch provider | 当前服务商、连接方式、候选与禁用理由、操作进度与最后已确认的结果 |
| 返回与运行状况 | 返回 / Back，运行状况 / Health，有可查看的项目 / items to review | 原面板上下文、警示标记、详情行和现有安全恢复动作 |
| 刷新与重试 | 手动刷新 / Manual Refresh，重试 / Retry。沿用「手动刷新。⌘R 仅读取 Antigravity 本地状态。」/ “Manual Refresh. ⌘R reads Antigravity locally.” | 最近成功数据的时间、当前操作和失败状态 |
| 额度与异常 | 沿用现有双语额度和读取提示、空态和错误文案 | 已发布的额度窗口、时间、来源、账号和可用性投影 |
| 旧服务商摘要 | 移除「服务商 / Providers」底栏行、其名称串及摘要专用的旧版本回退 | 该行无需任何展示数据 |

沿用同窗已有按钮、提示和错误行，用户看到的是可执行动作和可理解的状态，没有协议字段。现有字段的供给与责任见 [架构](../architecture.md)。

## 420 pt 标本

以下图片来自共享原型的 420 px 面板，以 2 倍像素出图。以 Git blob 标识绑定每张 PNG 的实际字节。四种中英文与浅深色组合均有标本，Provider 二次确认保留三组迁移后的双语文案。

| 标本 | 实际覆盖 | Git blob |
| --- | --- | --- |
| [中文深色主面板](prototype/t5-main-zh-dark.png) | 无宽度输入。实走 Health 与 Provider 返回并闭合重开，右下有警示点，底部仅剩 Health。 | `40b94792e58de025d85e2f16b87a7ecfd01ee5b0` |
| [英文浅色 Health](prototype/t5-health-en-light.png) | 从右下打开详情，原因、恢复动作、返回及下方选中入口可见。 | `743226657881510869c98ed6e5f30543d362321b` |
| [英文深色刷新失败](prototype/t5-refresh-en-dark.png) | 顶部 Retry、已有数据年龄和失败提示可读，底部无摘要。 | `f48cc2db9987e439af2258bd0ef828d11873b61f` |
| [英文浅色 Antigravity 额度](prototype/t5-agy-en-light.png) | 现有确认额度场景，滚动到卡片，窗口名与 82% 读数可见。 | `a1b09be5399ecbade6407d674c8bbba0cf4c7d54` |
| [中文浅色 Antigravity 保留读数](prototype/t5-agy-zh-light.png) | 旧 `width=280` 链接仍为 420，保留读数、过期提示及 82% 可见。 | `4b3ec87bcc9fcec241313803a65be132c23b60bc` |
| [英文深色 Provider 确认](prototype/t5-picker-en-dark.png) | Provider 和凭据全名在确认区完整换行，Current、Switch to、Confirm switch 可见。 | `893ab1e5594c3b940b5aab6178e303e892528590` |
| [中文浅色 Provider 确认](prototype/t5-picker-zh-light.png) | 同组长名，当前、切换到、确认切换均有译文。 | `5e4071f7414ed8716196ab868d667088b4d1459f` |

复现使用案例 ID。先构建单文件原型，再将同一候选渲染并逐张与本专题图片比较。Health 详情单独启动 Chrome 检查，避免批量捕获时该图的字节漂移。 [共享用例](../../../../prototype/src/menubarCases.js) · [出图工具](../../../../prototype/tools/menubar-specimens.mjs) · [定向断言](../../../../prototype/tools/t5-menubar-checks.mjs)

```sh
npm --prefix prototype run --offline build:single
node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-(?!health-en-light$)'
node prototype/tools/menubar-specimens.mjs --t5 --check --only '^t5-health-en-light$'
```

## 原生核对

| 场景 | 需要原生验证的结果 |
| --- | --- |
| 普通、告警、首次加载和刷新失败 | 现行状态对应的控件仍有正确的显示与禁用状态，全新与旧输入均为 420 pt。 |
| 切换与返回 | 长服务商和凭据在列表可省略，确认和失败详情可读全名，返回恢复上下文。 |
| Health | 入口、原提示、详情和返回可用；原因和恢复动作在同窗可读。 |
| 额度与刷新 | 与既有可用性和 T7 批准的账号状态一致，保留额度提示、请求权限及同周期 Widget 发布行为。 |

标本建立可见层级、位置、双语文案和换行的证据。原生几何、原生触发、隔离升级及发布结果进入 [任务验收](../tasks.md#顺序与文件交接)，与原型检查分别记录。
