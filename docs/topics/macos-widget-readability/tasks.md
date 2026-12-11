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

界面 Review 当前对应 [Round 3 的框架评审](reviews/ux-widget.md)。架构答复后还须核对最终界面；字段、状态、文案或标本有实质变化时，重新评审受影响的内容。

## Tasks

| Task | Dev | Review |
| --- | --- | --- |

需求边界评审后，界面设计在仓库共享原型中对照相同数据与尺寸，确定字体层级、额度轨道、重置时间和不同窗口数量的排布。架构设计逐项确认现有快照、配置 Intent 与宿主是否支持所选方案。实现任务以两者通过评审后的范围为准。
