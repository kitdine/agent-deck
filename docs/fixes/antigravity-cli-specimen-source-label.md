---
status: active
created: 2026-12-08
---

# 缺陷：Antigravity CLI 原型显示原始额度来源键

## 现象

原型的额度转录和截图显示 `antigravity_statusline` 和 `antigravity_quota`，
而已经发布在 main 的正式 CLI 文本使用 `Antigravity status line` 和
`Antigravity /quota`。这不是额度分类或产品逻辑的缺陷。

## 根因

`prototype/src/antigravityCli.js` 的额度文本直接拼接标题和窗口的来源键，
没有应用 `cmd/agentdeck/quota.go` 已有的显示映射。

## 修复边界

只在原型的标题和窗口文本套用相同的映射。JSON 中的来源键和 Credits 行
中的 `antigravity_credits` 保持不变。不修改产品代码或 API。

## 验证

新增回归测试覆盖四种额度原型，包括同时包含手动读取与 status line 的窗口。
该测试在未修复的原型上因 confirmed 标题仍显示原始键而失败，修复后通过。

Node 原型测试：214 项通过。浏览器生成器：241 个案例通过；保留 69 份
产物，只替换受影响的转录和两张 CLI 截图，其他 PNG 保留原字节。

## Review — Round 1

- Verdict: PASS
- Completion gate: NOT_VERIFIED
- 评审对象：提交 `d1fdcc96468f777c28b06bc99384b3258a518f9b` 中的原型、回归测试及生成产物。
- 评审方法：独立 Dot 子代理复核差异，主代理核对测试结果和产物。评审结论不代表 CI 或 CEv1 门禁通过。

独立 Dot 子代理对代码和测试无阻塞意见。与修复前逐项比较，39 个 JSON
示例逐字节不变；只有四个目标文本示例的来源标签变化。由 schumi /
ChatGPT Dot 完成实现及交付；未触发 Codex Bot。
