---
status: active
created: 2026-12-10
updated: 2026-12-10
---

# macOS 小组件可读性与超大号布局

来源为 `ad-macos-widget-readability`。用户将字体、进度条和超大号布局选为 v0.10.0 的同一功能。现有五类卡片的小、中、大号均纳入可读性核对。额度超大号始终显示三端，额度编辑器只列真实客户端；中号保留全部窗口。超大号还须覆盖非额度用途，优先设计独立的客户端用量对比，并评估项目与会话活动、重置日程、模型构成和活动节律。

## Documents

| Document | Draft | Review |
| --- | --- | --- |
| requirements.md | [x] | [x] |
| ux/widget.md | [x] | [x] |
| architecture.md | [x] | [x] |
| tasks.md | [ ] | [ ] |

需求、架构与[最终界面](reviews/ux-widget.md)均已通过独立评审。原生实现以实际报告的窗口、可见窗口的读取时间、可信费用及公开配置为输入；系统卡面、编辑器原位升级和 VoiceOver 在隔离宿主上另验。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |

任务拆分以已通过的需求、架构和最终界面为依据。
