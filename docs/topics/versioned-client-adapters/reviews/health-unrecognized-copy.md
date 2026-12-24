---
status: active
topic: versioned-client-adapters
subject: health-unrecognized-copy
---

# 任务 8 `health-unrecognized-copy` 评审

Beads `ad-versioned-client-adapters-health-unrecognized-copy`。任务 8 为健康页新增「格式无法识别」原因的双语文案与原因映射。

## Round 1 — 2026-12-23

### 评审信息

- 结论：PASS，综合评分 10/10，无发现。
- 评审者：独立冷评审，只读；Codex `gpt-6.3-astra` medium。实现者为 OpenCode `openai/gpt-6.2-sol` high。
- 候选：`t3/versioned-client-adapters`，3 个未提交文件，+146。指纹开始与结束均为 `849f60e36431f176195711e447507583da3c90f8`。评审期间 HEAD 由 `9f2bc656615ec2330a07eab09b3f826f121e6a6b` 推进到 `65461cca1af5e43f2c9298f17b84fc1452cba8d4`，新增提交不涉及 macOS、桌面协议、原型与健康分组代码。
- 方法：文案逐字对照 UX 与原型；隔离串行 XCTest；两项产品变异；12 张登记标本内容标识核对、420 pt 原生图逐张目视并独立重渲。
- 未覆盖：系统辅助功能与键盘导航；全量 macOS 与 Go 套件；T5 装配后的整页脚比对与三条 CSS 清理，按任务契约留待装配阶段。

### 逐项结果

| 项目 | 结果 | 核对内容 |
| --- | --- | --- |
| 文案 | 通过 | 中英文逐字匹配 UX 与原型，两种语言均为 `translated`，无协议字段或路径外露 |
| 行为 | 通过 | 沿用既有来源原因映射与分组；混合原因分别计数，两种回退独立，恢复后逐组移除并最后撤去警告点；无新增横条或操作按钮 |
| 测试 | 通过 | `MenuBarViewModelTests` 执行 94，通过 94，失败 0，跳过 0 |
| 渲染 | 通过 | 三个场景乘两种语言乘两种主题共 12 张，中文一行、英文两行，无截断、遮挡或组间重叠 |
| 静态检查 | 通过 | `make check-whitespace`、`git diff --check` |

独立重渲的 12 张原生图中 9 张与实现者证据逐字节一致；另 3 张的像素差异局限在图片顶部第 33–58 行，健康卡片与页脚警告点像素一致。

### 变异

两项产品变异均被预期断言击杀：把新原因映射为文件损坏，由原因文案断言捕获；令健康入口始终返回警告，由恢复后警告为空的断言捕获。

Verdict: PASS
Completion gate: VERIFIED
